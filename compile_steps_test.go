package jsonschema

import (
	stdregexp "regexp"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// compileSpent returns the steps that CompileBudget charges for schema, with
// engine as the RegexpEngine when it is not nil.
func compileSpent(t *testing.T, schema string, engine RegexpEngine) int64 {
	t.Helper()
	doc, err := UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := NewCompiler()
	c.DefaultDraft(Draft2020)
	if engine != nil {
		c.UseRegexpEngine(engine)
	}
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
	// at least 17 for one compile, which the format regex of the metaschema
	// and the keyword share, and 1 for the format check of the string
	if got := compileSpent(t, pattern(2*n), nil) - compileSpent(t, pattern(n), nil); got < n*18 {
		t.Errorf("pattern: %d more steps for %d more bytes, want at least 18 per byte", got, n)
	}
	// another engine is charged 1024 per byte for the compile, which the
	// keyword shares with the metaschema
	other := func(s string) (Regexp, error) { return stdregexp.Compile(s) }
	if got := compileSpent(t, pattern(2*n), other) - compileSpent(t, pattern(n), other); got < n*1024 || got >= n*2048 {
		t.Errorf("pattern of another engine: %d more steps for %d more bytes, want 1024 to 2048 per byte", got, n)
	}
}
