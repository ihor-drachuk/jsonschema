package regexp

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

func TestMatchStringMeterSameAsMatchString(t *testing.T) {
	for _, test := range findTests {
		re := MustCompile(test.pat)
		m := steps.New(1 << 40)
		if got, want := re.MatchStringMeter(test.text, m), re.MatchString(test.text); got != want {
			t.Errorf("%q on %q: MatchStringMeter=%v, MatchString=%v", test.pat, test.text, got, want)
		}
		if m.Spent() == 0 {
			t.Errorf("%q on %q: nothing charged", test.pat, test.text)
		}
	}
}

func TestMatchStringMeterEngines(t *testing.T) {
	long := strings.Repeat("ab", 1<<19) // 1 MiB
	cases := []struct {
		name, pat, text string
		engine          func(re *Regexp, text string) bool
	}{
		{"onepass", `^(?:ab)*$`, long, func(re *Regexp, _ string) bool { return re.onepass != nil }},
		{"backtrack", `(a|b)*c`, long[:1000], func(re *Regexp, text string) bool {
			return re.onepass == nil && len(text) < re.maxBitStateLen
		}},
		{"nfa", `(a|b)*c`, long, func(re *Regexp, text string) bool {
			return re.onepass == nil && len(text) >= re.maxBitStateLen
		}},
	}
	for _, c := range cases {
		re := MustCompile(c.pat)
		if !c.engine(re, c.text) {
			t.Fatalf("%s: %q on %d bytes runs another engine", c.name, c.pat, len(c.text))
		}
		full := steps.New(1 << 40)
		want := re.MatchStringMeter(c.text, full)
		if want != re.MatchString(c.text) {
			t.Fatalf("%s: verdict differs from MatchString", c.name)
		}
		again := steps.New(1 << 40)
		re.MatchStringMeter(c.text, again)
		if again.Spent() != full.Spent() {
			t.Errorf("%s: spent %d, then %d", c.name, full.Spent(), again.Spent())
		}
		if full.Spent() < int64(len(c.text))/2 {
			t.Errorf("%s: %d steps for %d bytes", c.name, full.Spent(), len(c.text))
		}

		budget := full.Spent() / 2
		short := steps.New(budget)
		if short.Run(func() { re.MatchStringMeter(c.text, short) }) {
			t.Errorf("%s: half the budget is enough", c.name)
		}
		// the charges at the start of a match take less than half the steps, so
		// the charge that runs out is one of an input position, at most a step
		// per instruction
		if over := short.Spent() - budget; over > int64(len(re.prog.Inst))+1 {
			t.Errorf("%s: spent %d over budget %d", c.name, over, budget)
		}
	}
}

func TestMatchStringMeterNil(t *testing.T) {
	re := MustCompile(`a+b`)
	if !re.MatchStringMeter("xaaab", nil) || re.MatchStringMeter("xaaa", nil) {
		t.Error("nil meter changes the verdict")
	}
}
