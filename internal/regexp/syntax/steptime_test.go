//go:build !race

package syntax

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// stepFamily is a pattern whose parse, simplify and compile spend their
// time at one place of the code that charges steps.
type stepFamily struct {
	name    string
	pattern string
	budget  Budget // limits only; the meter is set by the test
}

var stepFamilies = []stepFamily{
	{name: "fold class", pattern: fillPattern("(?i)[", "B-\U0001E942", "]")},
	{name: "fold classes", pattern: fillPattern("(?i)", "[B-\U0001E942]", "")},
	{name: "fold negated class", pattern: fillPattern("(?i)[^", "B-\U0001E942", "]")},
	{name: "unicode", pattern: fillPattern("", `\pL`, "")},
	{name: "unicode class", pattern: fillPattern("[", `\pL`, "]")},
	{name: "unicode classes", pattern: fillPattern("[", `\pC\pL`, "]")},
	{name: "fold unicode class", pattern: fillPattern("(?i)[", `\pC\pL`, "]")},
	{name: "fold unicode", pattern: fillPattern("(?i)", `\pL`, "")},
	{name: "unicode alternation", pattern: fillPattern("", `\pL|`, "a")},
	{name: "negated unicode", pattern: fillPattern("", `\PL`, "")},
	{name: "fold perl class", pattern: fillPattern("(?i)[", `\W`, "]")},
	{name: "repeat empty star", pattern: fillPattern("(?:", "()*", "){1000}")},
	{name: "repeat literal", pattern: fillPattern("(?:", "a", "){1000}")},
	{name: "repeat counted", pattern: fillPattern("", "a{0,1000}", "")},
	{name: "repeat counted min", pattern: fillPattern("", "a{2,1000}", "")},
	{name: "repeat unicode", pattern: fillPattern("(?:", `\pL`, "){100}")},
	{name: "nested captures", pattern: strings.Repeat("(", 170) + "a" + strings.Repeat(")", 170)},
	{name: "nested groups", pattern: strings.Repeat("(?:", 120) + "a" + strings.Repeat(")", 120)},
	{name: "alternation", pattern: fillPattern("", "a|", "b")},
	{name: "alternation prefixes", pattern: fillPattern("", "ab|", "ac")},
	{name: "factor classes", pattern: fillPattern("", "[ab]", "x|") + fillPattern("", "[ab]", "y")},
	{name: "named class miss", pattern: fillPattern("[", "[:a", "]")},
	{name: "named class", pattern: fillPattern("[", "[:alpha:]", "]")},
	{name: "hoist", pattern: strings.Repeat("(?:a.", 100) + strings.Repeat(")", 100)},
	{name: "nested literal", pattern: "a" + strings.Repeat("(?:b", 120) + strings.Repeat(")", 120)},
	{name: "literal prefix repeat", pattern: fillPattern("x(?:", "a", "){1000}")},
	{name: "literal", pattern: strings.Repeat("a", 512)},
	{name: "fold literal", pattern: "(?i)" + strings.Repeat("k", 508)},
	{name: "size tracking", pattern: fillPattern("", "(?:ab){4}", ""), budget: Budget{MaxSize: 1 << 12}},
	{name: "typical", pattern: `^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`},
}

// runFamily parses, simplifies and compiles f.pattern until 4M steps are
// spent, and returns the steps and the time.
func runFamily(t *testing.T, f stepFamily) (int64, time.Duration) {
	m := steps.New(1 << 62)
	b := f.budget
	b.Meter = m
	start := time.Now()
	for m.Spent() < 1<<22 {
		re, err := b.Parse(f.pattern, Perl)
		if err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		b.Compile(b.Simplify(re))
	}
	return m.Spent(), time.Since(start)
}

// TestStepTime checks that no family takes more than 100 ns per step, which
// is several times the time per step that the step budget assumes. With
// JSONSCHEMA_STEP_COST=1 it prints the time per step of every family.
func TestStepTime(t *testing.T) {
	if testing.Short() {
		t.Skip("measures time")
	}
	print := os.Getenv("JSONSCHEMA_STEP_COST") == "1"
	if _, err := Parse(`\p{Greek}`, Perl); err != nil { // the alias tables are built once, outside any budget
		t.Fatal(err)
	}
	for _, f := range stepFamilies {
		best := 0.0
		var spent int64
		for i := 0; i < 3; i++ {
			n, d := runFamily(t, f)
			if perStep := float64(d.Nanoseconds()) / float64(n); i == 0 || perStep < best {
				best, spent = perStep, n
			}
		}
		if print {
			t.Logf("%-24s %6.1f ns/step over %d steps", f.name, best, spent)
		}
		if best > 100 {
			t.Errorf("%s: %.1f ns per step, more than 100", f.name, best)
		}
	}
}
