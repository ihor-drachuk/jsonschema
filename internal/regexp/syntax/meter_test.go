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
		{`abc`, 71, 1, 116},
		{`(?i)k`, 35, 1, 69},
		{`(?i)[a-z]`, 150, 1, 60},
		{`\pL`, 11825, 1, 60}, // the steps of Unicode tables change with the tables of the Go release
		{`(?i)\pL`, 22016, 1, 60},
		{`\PL`, 11746, 1, 60},
		{`[^a]`, 42, 1, 60},
		{`[[:alpha:]]`, 53, 1, 60},
		{`[[:a]`, 56, 1, 60},
		{`(?i)[[:upper:]]`, 181, 1, 60},
		{`a|b|c`, 82, 1, 70},
		{`abc|abd`, 201, 7, 118},
		{`[ab]x|[ab]y`, 235, 7, 90},
		{`.|\n`, 74, 1, 60},
		{`x{3,5}`, 61, 79, 250},
		{`x{2,}`, 60, 38, 128},
		{`x{0}`, 57, 17, 60},
		{`(a)*`, 84, 6, 135},
		{`(?:(?:a.)b.)c.`, 282, 15, 173},
		{`a(?:b(?:c))`, 123, 1, 116},
		{`\p{Greek}`, 461, 1, 60},
		{`(?:ab){2}(?:ab){2}`, 201, 65, 267},
		// beyond 1000 nodes the parser keeps the height of each node
		{strings.Repeat("(a)", 1100), 106202, 6603, 105012},
	} {
		parse, simplify, compile := stageSteps(t, tt.pattern)
		if parse != tt.parse || simplify != tt.simplify || compile != tt.compile {
			t.Errorf("%.40q: steps %d, %d, %d; want %d, %d, %d",
				tt.pattern, parse, simplify, compile, tt.parse, tt.simplify, tt.compile)
		}
	}
}

func TestLiteralStepsPinned(t *testing.T) {
	for _, tt := range []struct {
		pattern string
		steps   int64
	}{
		{"a", 25},
		{strings.Repeat("a", 1000), 1524},
	} {
		m := steps.New(1 << 62)
		if _, err := (Budget{Meter: m}).Parse(tt.pattern, Literal); err != nil {
			t.Fatal(err)
		}
		if m.Spent() != tt.steps {
			t.Errorf("literal of %d runes: %d steps, want %d", len(tt.pattern), m.Spent(), tt.steps)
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
		// 8 per instruction and at least 5 for the 40 bytes it takes in the
		// array of the program
		{"instruction", func(n int) string { return fmt.Sprintf(`a{%d}`, n) }, 100, 13},
		{"pattern byte", func(n int) string { return strings.Repeat("a", n) }, 100, 17},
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
