package regexp

import (
	"errors"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/regexp/syntax"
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
		{"backtrack", `(a|b)*c`, long[:1000], func(re *Regexp, text string) bool { return len(text) < re.maxBitStateLen }},
		{"nfa", `(a|b)*c`, long, func(re *Regexp, text string) bool { return len(text) >= re.maxBitStateLen }},
		{"anchored nfa", `^(?:ab)*$`, long, func(re *Regexp, text string) bool { return len(text) >= re.maxBitStateLen }},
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

func TestCompileBudgetSameAsCompile(t *testing.T) {
	for _, test := range findTests {
		want := MustCompile(test.pat)
		m := steps.New(1 << 40)
		got, err := CompileBudget(test.pat, syntax.Budget{Meter: m})
		if err != nil {
			t.Fatalf("%q: %v", test.pat, err)
		}
		if got.prog.String() != want.prog.String() || got.prefix != want.prefix || got.cond != want.cond ||
			got.minInputLen != want.minInputLen || got.numSubexp != want.numSubexp {
			t.Errorf("%q: CompileBudget differs from Compile", test.pat)
		}
		if m.Spent() == 0 {
			t.Errorf("%q: nothing charged", test.pat)
		}
	}
}

func TestCompileBudgetStopsOnExhaustion(t *testing.T) {
	pattern := `(?i)[a-z]{2,20}\pL+`
	full := steps.New(1 << 40)
	if _, err := CompileBudget(pattern, syntax.Budget{Meter: full}); err != nil {
		t.Fatal(err)
	}
	for _, budget := range []int64{1, full.Spent() / 2, full.Spent() - 1} {
		m := steps.New(budget)
		var err error
		if m.Run(func() { _, err = CompileBudget(pattern, syntax.Budget{Meter: m}) }) {
			t.Errorf("budget %d of %d: compiled, error %v", budget, full.Spent(), err)
		}
	}
	m := steps.New(full.Spent())
	if !m.Run(func() { CompileBudget(pattern, syntax.Budget{Meter: m}) }) {
		t.Errorf("budget %d: stopped, though it is what compiling spends", full.Spent())
	}
}

func TestCompileBudgetSizeLimit(t *testing.T) {
	var e *syntax.Error
	if _, err := CompileBudget(`a{100}`, syntax.Budget{MaxSize: 99}); !errors.As(err, &e) || e.Code != syntax.ErrLarge {
		t.Errorf("a{100} under MaxSize 99: %v, want ErrLarge", err)
	}
	if _, err := CompileBudget(`a{100}`, syntax.Budget{MaxSize: 100}); err != nil {
		t.Errorf("a{100} within MaxSize 100: %v", err)
	}
}

func TestMatchStringMeterNil(t *testing.T) {
	re := MustCompile(`a+b`)
	if !re.MatchStringMeter("xaaab", nil) || re.MatchStringMeter("xaaa", nil) {
		t.Error("nil meter changes the verdict")
	}
}
