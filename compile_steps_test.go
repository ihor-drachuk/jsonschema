package jsonschema

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// compileSpent returns the steps that CompileBudget charges for schema.
func compileSpent(t *testing.T, schema string) int64 {
	t.Helper()
	doc, err := UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := NewCompiler()
	c.DefaultDraft(Draft2020)
	if err := c.AddResource("http://probe/s.json", doc); err != nil {
		t.Fatal(err)
	}
	meter := steps.New(1 << 60)
	c.roots.meter = meter
	if _, err := c.Compile("http://probe/s.json"); err != nil {
		t.Fatal(err)
	}
	return meter.Spent()
}

func TestCompileStepsPerUnit(t *testing.T) {
	const n = 1000
	pattern := func(k int) string { return `{"pattern":"` + strings.Repeat("a", k) + `"}` }
	// 1024 for compiling it, and 1024 for checking it against the format regex of the metaschema
	if got := compileSpent(t, pattern(2*n)) - compileSpent(t, pattern(n)); got < n*2048 {
		t.Errorf("pattern: %d more steps for %d more bytes, want at least 2048 per byte", got, n)
	}
}
