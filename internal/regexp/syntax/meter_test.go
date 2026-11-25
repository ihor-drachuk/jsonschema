package syntax

import (
	"fmt"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// stageSteps returns the steps that parsing, simplifying and compiling
// pattern charge, each stage on its own.
func stageSteps(t *testing.T, pattern string) (parse, simplify, compile int64) {
	t.Helper()
	m := steps.New(1 << 62)
	b := Budget{Meter: m}
	re, err := b.Parse(pattern, Perl)
	if err != nil {
		t.Fatalf("%q: %v", pattern, err)
	}
	parse = m.Spent()
	re = b.Simplify(re)
	simplify = m.Spent() - parse
	b.Compile(re)
	return parse, simplify, m.Spent() - parse - simplify
}

func totalSteps(t *testing.T, pattern string) int64 {
	t.Helper()
	p, s, c := stageSteps(t, pattern)
	return p + s + c
}

// TestStepsPinned pins the steps of patterns that each reach one place that
// charges. When a cost is changed on purpose, update the numbers here and the
// costs in README.md and in FORK.md of the module.
func TestStepsPinned(t *testing.T) {
	for _, tt := range []struct {
		pattern                  string
		parse, simplify, compile int64
	}{
		{`abc`, 19, 1, 41},
		{`(?i)k`, 15, 1, 25},
		{`(?i)[a-z]`, 116, 1, 25},
		{`\pL`, 8399, 1, 25}, // the steps of Unicode tables change with the tables of the Go release
		{`(?i)\pL`, 15951, 1, 25},
		{`\PL`, 8320, 1, 25},
		{`[^a]`, 20, 1, 25},
		{`[[:alpha:]]`, 31, 1, 25},
		{`[[:a]`, 30, 1, 25},
		{`(?i)[[:upper:]]`, 140, 1, 25},
		{`a|b|c`, 28, 1, 25},
		{`abc|abd`, 84, 7, 43},
		{`[ab]x|[ab]y`, 91, 7, 35},
		{`.|\n`, 20, 1, 25},
		{`x{3,5}`, 22, 15, 81},
		{`x{2,}`, 21, 8, 44},
		{`x{0}`, 18, 3, 25},
		{`(a)*`, 24, 6, 51},
		{`(?:(?:a.)b.)c.`, 80, 15, 71},
		{`a(?:b(?:c))`, 31, 1, 41},
		{`\p{Greek}`, 315, 1, 25},
		{`(?:ab){2}(?:ab){2}`, 69, 17, 87},
	} {
		parse, simplify, compile := stageSteps(t, tt.pattern)
		if parse != tt.parse || simplify != tt.simplify || compile != tt.compile {
			t.Errorf("%q: steps %d, %d, %d; want %d, %d, %d",
				tt.pattern, parse, simplify, compile, tt.parse, tt.simplify, tt.compile)
		}
	}
}

// TestChargesPerUnit checks that each main cost grows with its unit at least
// as much as README.md says, so that a lost charge fails here even when no
// pinned pattern reaches it.
func TestChargesPerUnit(t *testing.T) {
	growth := func(build func(n int) string, n int) (int64, int64) {
		return totalSteps(t, build(n)), totalSteps(t, build(2*n))
	}
	for _, tt := range []struct {
		name    string
		build   func(n int) string
		n       int
		perUnit int64 // at least these steps per unit added
	}{
		// each rune of a range under (?i) appends itself and the rune it folds to
		{"rune of folded range", func(n int) string { return fmt.Sprintf(`(?i)[\x{400}-\x{%x}]`, 0x400+n-1) }, 32, 2},
		{"unicode table", func(n int) string { return strings.Repeat(`\pL`, n) }, 8, 1000},
		{"instruction", func(n int) string { return fmt.Sprintf(`a{%d}`, n) }, 100, 8},
		{"pattern byte", func(n int) string { return strings.Repeat("a", n) }, 100, 12},
	} {
		small, large := growth(tt.build, tt.n)
		if got := (large - small) / int64(tt.n); got < tt.perUnit {
			t.Errorf("%s: %d steps per unit, want at least %d", tt.name, got, tt.perUnit)
		}
	}
	for _, tt := range []struct {
		name  string
		build func(n int) string
	}{
		{"nested hoist", func(n int) string { return strings.Repeat("(?:a.", n) + strings.Repeat(")", n) }},
		{"nested literal", func(n int) string { return "a" + strings.Repeat("(?:b", n) + strings.Repeat(")", n) }},
		{"named class miss", func(n int) string { return "[" + strings.Repeat("[:a", n) + "]" }},
		{"factor", func(n int) string { return strings.Repeat("[ab]", n) + "x|" + strings.Repeat("[ab]", n) + "y" }},
	} {
		// the work grows with the square of n, and so must the steps
		small, large := growth(tt.build, 400)
		if large < 3*small {
			t.Errorf("%s: %d steps for n=400, %d for n=800; want at least 3 times more", tt.name, small, large)
		}
	}
}

// TestExhaustionPanics checks that a meter that runs out anywhere in
// parsing, simplifying or compiling stops it with its panic, never with an
// error, so that an exhausted budget cannot pass for an invalid expression.
func TestExhaustionPanics(t *testing.T) {
	for _, pattern := range []string{`(?i)[a-z]+\pL{2,5}|x`, strings.Repeat(`\pL`, 20), `(?:a|b){100}`, `abc|abd|[ab]x|[ab]y`} {
		parse, simplify, compile := stageSteps(t, pattern)
		full := parse + simplify + compile
		stages := map[string]bool{}
		for budget := int64(0); budget < full; budget += max(full/200, 1) {
			m := steps.New(budget)
			b := Budget{Meter: m}
			stage := "parse"
			var err error
			if m.Run(func() {
				var re *Regexp
				if re, err = b.Parse(pattern, Perl); err != nil {
					return
				}
				stage = "simplify"
				re = b.Simplify(re)
				stage = "compile"
				b.Compile(re)
			}) {
				t.Errorf("%q, budget %d of %d: finished, error %v", pattern, budget, full, err)
				continue
			}
			if err != nil {
				t.Errorf("%q, budget %d: %s returned %v before the meter ran out", pattern, budget, stage, err)
			}
			if m.Spent() <= budget {
				t.Errorf("%q, budget %d: spent %d, want more than the budget", pattern, budget, m.Spent())
			}
			stages[stage] = true
		}
		for _, stage := range []string{"parse", "simplify", "compile"} {
			if !stages[stage] && (stage != "simplify" || simplify > full/200) {
				t.Errorf("%q: no budget ran out in %s", pattern, stage)
			}
		}
	}
}
