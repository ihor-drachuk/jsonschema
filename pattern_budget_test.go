package jsonschema_test

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// worstPattern returns a pattern of at most 512 bytes: prefix, unit repeated,
// suffix and tail.
func worstPattern(prefix, unit, suffix, tail string) string {
	n := (512 - len(prefix) - len(suffix) - len(tail)) / len(unit)
	return prefix + strings.Repeat(unit, n) + suffix + tail
}

// worstPatternFamilies are the patterns that cost the most to compile per
// byte: case folding of wide ranges, Unicode classes, and counted repeats.
var worstPatternFamilies = []struct {
	name, prefix, unit, suffix string
	overLimits                 bool // the parser rejects it under the limits of TestWorstPatternSchemas
}{
	{"fold", "(?i)[", "B-\U0001E942", "]", false},
	{"unicode classes", "[", `\pC\pL`, "]", false},
	{"repeat", "(?:", "()*", "){1000}", true},
}

// worstSchema returns a schema of 64 KiB of distinct patterns of a family, in
// an array, so that they are compiled in their order.
func worstSchema(prefix, unit, suffix string) string {
	var items []string
	size := len(`{"allOf":[]}`)
	for i := 0; ; i++ {
		item := `{"pattern":` + strconv.Quote(worstPattern(prefix, unit, suffix, fmt.Sprintf("%03d", i))) + `}`
		if size+len(item)+1 > 64<<10 {
			break
		}
		size += len(item) + 1
		items = append(items, item)
	}
	return `{"allOf":[` + strings.Join(items, ",") + `]}`
}

// TestWorstPatternSchemas compiles 64 KiB of the costliest patterns as a
// service does, with pattern limits and a meter of 16M steps. A budget stops
// the check against the metaschema within one charge, and the repeats are
// rejected by the parser before they are built.
func TestWorstPatternSchemas(t *testing.T) {
	const budget = 16 << 20
	// the largest single charge is the sort of a folded class, n·log₂ n for
	// n ranges
	const maxCharge = 1 << 20
	lim := jsonschema.PatternLimits{MaxInst: 1 << 16, MaxRunes: 1 << 20, MaxSchemaBytes: 4 << 20}
	for _, f := range worstPatternFamilies {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(worstSchema(f.prefix, f.unit, f.suffix)))
		if err != nil {
			t.Fatal(err)
		}
		c := jsonschema.NewCompiler()
		c.DefaultDraft(jsonschema.Draft2020)
		c.UsePatternLimits(lim)
		if err := c.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		m := jsonschema.NewMeter(budget)
		_, err = c.CompileBudget("http://test/schema.json", m)
		var be *jsonschema.BudgetError
		var lerr *jsonschema.PatternLimitError
		if f.overLimits {
			if !errors.As(err, &lerr) || lerr.Location != "http://test/schema.json#/allOf/0/pattern" {
				t.Errorf("%s: got %v, want *PatternLimitError at the first pattern", f.name, err)
			}
			if m.Spent() != worstRepeatSchemaSteps {
				t.Errorf("%s: spent %d steps, want %d", f.name, m.Spent(), worstRepeatSchemaSteps)
			}
		} else if !errors.As(err, &be) || be.Spent <= budget || be.Spent > budget+maxCharge {
			t.Errorf("%s: got %v, want *BudgetError within one charge over %d", f.name, err, budget)
		}
	}
}

// worstRepeatSchemaSteps are the steps of the worst schema of repeats until
// the first pattern is rejected. When a cost changes on purpose, update it
// and the costs of FORK.md.
const worstRepeatSchemaSteps = 16308

// The steps of Unicode tables change with the tables of the Go release.
func TestWorstPatternSteps(t *testing.T) {
	for _, f := range worstPatternFamilies {
		m := jsonschema.NewMeter(1 << 40)
		if err := jsonschema.CompilePattern(worstPattern(f.prefix, f.unit, f.suffix, ""), m); err != nil {
			t.Fatalf("%s: %v", f.name, err)
		}
		if want := worstPatternSteps[f.name]; m.Spent() != want {
			t.Errorf("%s: %d steps, want %d", f.name, m.Spent(), want)
		}
	}
}

var worstPatternSteps = map[string]int64{
	"fold":            10788094,
	"unicode classes": 2199714,
	"repeat":          45426156,
}
