package jsonschema_test

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// compileLimited compiles schema as draft 2020-12 with format assertions on
// and the pattern limits lim, under a meter of 1G steps.
func compileLimited(t *testing.T, schema string, lim jsonschema.PatternLimits) (*jsonschema.Schema, error) {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.UsePatternLimits(lim)
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	return c.CompileBudget("http://test/schema.json", jsonschema.NewMeter(1<<30))
}

func TestPatternCompiledOncePerCall(t *testing.T) {
	sch, err := compileLimited(t, `{"properties":{"a":{"pattern":"^\\pL+$"},"b":{"pattern":"^\\pL+$"}},`+
		`"patternProperties":{"^\\pL+$":{}}}`, jsonschema.PatternLimits{})
	if err != nil {
		t.Fatal(err)
	}
	size := jsonschema.PatternSizeOf(sch)
	// the metaschema checks each of the three, and the keywords compile them
	if size.Patterns != 1 || size.Inst == 0 || size.RuneBytes < 1292*4 || size.FixedBytes == 0 {
		t.Errorf("pattern size = %+v, want one pattern of \\pL", size)
	}
	if want := size.InstBytes + size.RuneBytes + size.FixedBytes; sch.PatternBytes() != want || sch.Properties["a"].PatternBytes() != want {
		t.Errorf("PatternBytes = %d, of subschema %d, want %d", sch.PatternBytes(), sch.Properties["a"].PatternBytes(), want)
	}
	if sch.Properties["a"].Pattern != sch.Properties["b"].Pattern {
		t.Error("the same pattern is compiled twice")
	}
}

func TestPatternLimitsAtCompile(t *testing.T) {
	lim := jsonschema.PatternLimits{MaxInst: 100}
	for _, c := range []struct {
		name, schema, location string
		lim                    jsonschema.PatternLimits
	}{
		// the check against the metaschema finds them
		{"pattern", `{"properties":{"p":{"pattern":"a{200}"}}}`, "http://test/schema.json#/properties/p/pattern", lim},
		// encoded as keyword locations are
		{"pattern of property with space", `{"properties":{"a b":{"pattern":"a{200}"}}}`,
			"http://test/schema.json#/properties/a%20b/pattern", lim},
		// propertyNames of the metaschema checks the names in a validation of
		// its own
		{"patternProperties name", `{"patternProperties":{"a{200}":{}}}`, "http://test/schema.json#/patternProperties", lim},
		{"nested patternProperties name", `{"items":{"patternProperties":{"a{200}":{}}}}`,
			"http://test/schema.json#/items/patternProperties", lim},
		{"over limit of schema bytes", `{"pattern":"` + strings.Repeat("a", 2000) + `"}`, "http://test/schema.json#/pattern",
			jsonschema.PatternLimits{MaxSchemaBytes: 32 << 10}},
	} {
		lim := c.lim
		_, err := compileLimited(t, c.schema, lim)
		var lerr *jsonschema.PatternLimitError
		if !errors.As(err, &lerr) || !errors.Is(err, jsonschema.ErrPatternTooLarge) || lerr.Location != c.location || jsonschema.LimitsOf(lerr) != lim {
			t.Errorf("%s: got %v, want *PatternLimitError at %s", c.name, err, c.location)
			continue
		}
		if strings.Contains(err.Error(), "a{200}") || strings.Contains(err.Error(), "aaaa") {
			t.Errorf("%s: error text %q has the pattern", c.name, err)
		}
		if !strings.Contains(err.Error(), fmt.Sprintf("%+v", lim)) {
			t.Errorf("%s: error text %q does not have the limits %+v", c.name, err, lim)
		}
	}

	// draft 4 checks no patternProperties names against its metaschema, so
	// that the keyword finds it
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"patternProperties":{"a{200}":{}}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft4)
	c.UsePatternLimits(lim)
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	_, err = c.Compile("http://test/schema.json")
	var lerr *jsonschema.PatternLimitError
	if !errors.As(err, &lerr) || lerr.Location != "http://test/schema.json#/patternProperties" {
		t.Errorf("draft 4 patternProperties: got %v", err)
	}

	if _, err := compileLimited(t, `{"pattern":"a{98}"}`, lim); err != nil {
		t.Errorf("a{98}, 100 instructions with the fail and the match: %v", err)
	}
	if _, err := compileLimited(t, `{"pattern":"a{99}"}`, lim); !errors.Is(err, jsonschema.ErrPatternTooLarge) {
		t.Errorf("a{99}, 101 instructions: got %v", err)
	}
	// below 3, MaxInst is 3: the fail, one rune and the match
	if _, err := compileLimited(t, `{"pattern":"a"}`, jsonschema.PatternLimits{MaxInst: 1}); err != nil {
		t.Errorf("a under MaxInst 1: %v", err)
	}
	if _, err := compileLimited(t, `{"pattern":"ab"}`, jsonschema.PatternLimits{MaxInst: 1}); !errors.Is(err, jsonschema.ErrPatternTooLarge) {
		t.Errorf("ab under MaxInst 1: got %v", err)
	}
}

func TestPatternLimitOfRunes(t *testing.T) {
	// a pattern that is one literal of n runes counts 3n: as runes, as the
	// merged literal, and as the alternation of one
	lim := jsonschema.PatternLimits{MaxRunes: 100}
	if _, err := compileLimited(t, `{"pattern":"`+strings.Repeat("a", 33)+`"}`, lim); err != nil {
		t.Errorf("33 runes under MaxRunes 100: %v", err)
	}
	_, err := compileLimited(t, `{"pattern":"`+strings.Repeat("a", 34)+`"}`, lim)
	var lerr *jsonschema.PatternLimitError
	if !errors.As(err, &lerr) || lerr.Location != "http://test/schema.json#/pattern" {
		t.Errorf("34 runes under MaxRunes 100: got %v", err)
	}
}

func TestOtherEngineCalledOncePerPattern(t *testing.T) {
	calls := map[string]int{}
	engine := func(s string) (jsonschema.Regexp, error) {
		calls[s]++
		return regexp.Compile(s)
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"properties":{"a":{"pattern":"x+"},"b":{"pattern":"x+"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.UseRegexpEngine(engine)
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CompileBudget("http://test/schema.json", jsonschema.NewMeter(1<<30)); err != nil {
		t.Fatal(err)
	}
	// two keywords and the check of both against the metaschema
	if calls["x+"] != 1 {
		t.Errorf("engine called %d times for x+, want 1", calls["x+"])
	}
}

// TestPatternLimitsWithOtherEngine checks that UseRegexpEngine and
// UsePatternLimits keep the setting of each other, in either order: the
// limits apply to the internal copy only, and the patterns of another engine
// are not measured.
func TestPatternLimitsWithOtherEngine(t *testing.T) {
	lim := jsonschema.PatternLimits{MaxInst: 100}
	other := func(s string) (jsonschema.Regexp, error) { return regexp.Compile(s) }
	for _, tt := range []struct {
		order string
		setup func(c *jsonschema.Compiler)
	}{
		{"engine first", func(c *jsonschema.Compiler) { c.UseRegexpEngine(other); c.UsePatternLimits(lim) }},
		{"limits first", func(c *jsonschema.Compiler) { c.UsePatternLimits(lim); c.UseRegexpEngine(other) }},
	} {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"pattern":"a{200}"}`))
		if err != nil {
			t.Fatal(err)
		}
		c := jsonschema.NewCompiler()
		tt.setup(c)
		if err := c.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		sch, err := c.CompileBudget("http://test/schema.json", jsonschema.NewMeter(1<<30))
		if err != nil {
			t.Fatalf("%s: %v", tt.order, err)
		}
		if _, ok := sch.Pattern.(*regexp.Regexp); !ok || sch.PatternBytes() != 0 {
			t.Errorf("%s: pattern %T, PatternBytes %d; want the other engine, nothing measured", tt.order, sch.Pattern, sch.PatternBytes())
		}
		// the internal copy, back in use, keeps the limits
		c.UseRegexpEngine(nil)
		if err := c.AddResource("http://test/internal.json", doc); err != nil {
			t.Fatal(err)
		}
		if _, err := c.CompileBudget("http://test/internal.json", jsonschema.NewMeter(1<<30)); !errors.Is(err, jsonschema.ErrPatternTooLarge) {
			t.Errorf("%s: internal copy gave %v, want the limits", tt.order, err)
		}
	}
}

func TestPatternLimitsOfCompiledSchemaStay(t *testing.T) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"format":"regex"}`))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.UsePatternLimits(jsonschema.PatternLimits{MaxInst: 1000})
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("http://test/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	c.UsePatternLimits(jsonschema.PatternLimits{MaxInst: 10})
	if ok, err := sch.ValidBudget("a{200}", jsonschema.NewMeter(1<<20)); !ok || err != nil {
		t.Errorf("a{200} under the limits of the schema: got %v, %v", ok, err)
	}
	if ok, err := sch.ValidBudget("a{1000}b{1000}", jsonschema.NewMeter(1<<20)); ok || !errors.Is(err, jsonschema.ErrPatternTooLarge) {
		t.Errorf("a{1000}b{1000} over the limits of the schema: got %v, %v", ok, err)
	}
}

func TestPatternLimitOfGo(t *testing.T) {
	// 4 million instructions, beyond the limit of Go, which the standard
	// library compiles
	huge := "x(?:" + strings.Repeat("a", 4000) + "){1000}"
	if _, err := regexp.Compile(huge); err != nil {
		t.Fatalf("standard library: %v", err)
	}
	_, err := compileLimited(t, `{"pattern":"`+huge+`"}`, jsonschema.PatternLimits{})
	var serr *jsonschema.SchemaValidationError
	if !errors.As(err, &serr) || !strings.Contains(err.Error(), "expression too large") {
		t.Errorf("got %v, want the metaschema to reject the pattern as too large", err)
	}
}

func TestPatternLimitOfSchemaBytes(t *testing.T) {
	patterns := func(n int) string {
		var props []string
		for i := 0; i < n; i++ {
			props = append(props, fmt.Sprintf(`"p%d":{"pattern":"^\\pL+%d$"}`, i, i))
		}
		return `{"properties":{` + strings.Join(props, ",") + `}}`
	}
	lim := jsonschema.PatternLimits{MaxSchemaBytes: 64 << 10}
	// a pattern of \pL keeps about 9 KB
	sch, err := compileLimited(t, patterns(4), lim)
	if err != nil {
		t.Fatal(err)
	}
	one := sch.PatternBytes() / 4
	if size := jsonschema.PatternSizeOf(sch); size.Patterns != 4 || sch.PatternBytes() > lim.MaxSchemaBytes {
		t.Fatalf("4 patterns: %+v", size)
	}
	n := int(lim.MaxSchemaBytes/one) + 1
	if _, err := compileLimited(t, patterns(n), lim); !errors.Is(err, jsonschema.ErrPatternTooLarge) {
		t.Errorf("%d patterns of %d bytes under %d: got %v", n, one, lim.MaxSchemaBytes, err)
	}
	if _, err := compileLimited(t, patterns(n-1), lim); err != nil {
		t.Errorf("%d patterns of %d bytes under %d: %v", n-1, one, lim.MaxSchemaBytes, err)
	}
	// the parser rejects a pattern that cannot fit in what is left, before
	// it builds the program
	spent := func(lim jsonschema.PatternLimits) (int64, error) {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"pattern":"a{1000}"}`))
		if err != nil {
			t.Fatal(err)
		}
		c := jsonschema.NewCompiler()
		c.UsePatternLimits(lim)
		if err := c.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		m := jsonschema.NewMeter(1 << 30)
		_, err = c.CompileBudget("http://test/schema.json", m)
		return m.Spent(), err
	}
	built, err := spent(jsonschema.PatternLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if rejected, err := spent(jsonschema.PatternLimits{MaxSchemaBytes: 4 << 10}); !errors.Is(err, jsonschema.ErrPatternTooLarge) || rejected > built/4 {
		t.Errorf("a{1000} under 4 KiB: got %v after %d steps, building it takes %d", err, rejected, built)
	}

	// the limit holds the memory of the patterns exactly
	single, err := compileLimited(t, `{"pattern":"^a$"}`, jsonschema.PatternLimits{})
	if err != nil {
		t.Fatal(err)
	}
	b := single.PatternBytes()
	if _, err := compileLimited(t, `{"pattern":"^a$"}`, jsonschema.PatternLimits{MaxSchemaBytes: b}); err != nil {
		t.Errorf("^a$ of %d bytes under %d: %v", b, b, err)
	}
	if _, err := compileLimited(t, `{"pattern":"^a$"}`, jsonschema.PatternLimits{MaxSchemaBytes: b - 1}); !errors.Is(err, jsonschema.ErrPatternTooLarge) {
		t.Errorf("^a$ of %d bytes under %d: got %v", b, b-1, err)
	}
}

func TestPatternExhaustionIsBudgetError(t *testing.T) {
	const pattern = `(?i)^[a-z]{2,8}\pL+(?:x|y|[ab]z|[ab]w)$`
	schema := `{"properties":{"p":{"pattern":` + fmt.Sprintf("%q", pattern) + `}}}`
	full := jsonschema.NewMeter(1 << 30)
	compile := func(m *jsonschema.Meter) error {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
		if err != nil {
			t.Fatal(err)
		}
		c := jsonschema.NewCompiler()
		if err := c.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		_, err = c.CompileBudget("http://test/schema.json", m)
		return err
	}
	if err := compile(full); err != nil {
		t.Fatal(err)
	}
	for budget := int64(1); budget < full.Spent(); budget += full.Spent()/100 + 1 {
		var be *jsonschema.BudgetError
		if err := compile(jsonschema.NewMeter(budget)); !errors.As(err, &be) {
			t.Errorf("schema under %d of %d steps: got %v, want *BudgetError", budget, full.Spent(), err)
		}
	}

	sch, err := compileLimited(t, `{"format":"regex"}`, jsonschema.PatternLimits{})
	if err != nil {
		t.Fatal(err)
	}
	full = jsonschema.NewMeter(1 << 30)
	if ok, err := sch.ValidBudget(pattern, full); !ok || err != nil {
		t.Fatalf("got %v, %v", ok, err)
	}
	for budget := int64(1); budget < full.Spent(); budget += full.Spent()/100 + 1 {
		var be *jsonschema.BudgetError
		if ok, err := sch.ValidBudget(pattern, jsonschema.NewMeter(budget)); ok || !errors.As(err, &be) {
			t.Errorf("value under %d of %d steps: got %v, %v, want *BudgetError", budget, full.Spent(), ok, err)
		}
	}
}

func TestFormatRegexOfValues(t *testing.T) {
	lim := jsonschema.PatternLimits{MaxInst: 100}
	sch, err := compileLimited(t, `{"items":{"format":"regex"}}`, lim)
	if err != nil {
		t.Fatal(err)
	}
	over := []any{"a", "a{200}"}
	// without a meter the limits do not apply: a{200} is a valid regular expression
	if err := sch.Validate(over); err != nil {
		t.Errorf("Validate: %v", err)
	}
	var lerr *jsonschema.PatternLimitError
	if ok, err := sch.ValidBudget(over, jsonschema.NewMeter(1<<20)); ok || !errors.As(err, &lerr) || lerr.Location != "/1" {
		t.Errorf("ValidBudget: got %v, %v, want *PatternLimitError at /1", ok, err)
	}
	if verr, err := sch.ValidateLimits(over, jsonschema.NewMeter(1<<20), jsonschema.Limits{}); verr != nil || !errors.As(err, &lerr) {
		t.Errorf("ValidateLimits: got %v, %v, want *PatternLimitError", verr, err)
	}
	names, err := compileLimited(t, `{"items":{"propertyNames":{"format":"regex"}}}`, lim)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := names.ValidBudget([]any{map[string]any{}, map[string]any{"a{200}": 1}}, jsonschema.NewMeter(1<<20)); ok ||
		!errors.As(err, &lerr) || lerr.Location != "/1" {
		t.Errorf("property name: got %v, %v, want *PatternLimitError at /1", ok, err)
	}
	// a subschema of propertyNames keeps the location of the object
	nested, err := compileLimited(t, `{"items":{"propertyNames":{"allOf":[{"format":"regex"}]}}}`, lim)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := nested.ValidBudget([]any{map[string]any{}, map[string]any{"a{200}": 1}}, jsonschema.NewMeter(1<<20)); ok ||
		!errors.As(err, &lerr) || lerr.Location != "/1" {
		t.Errorf("property name in allOf: got %v, %v, want *PatternLimitError at /1", ok, err)
	}
	// a string in the content of a string has the location of that string
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"items":{"contentMediaType":"application/json","contentSchema":{"format":"regex"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.AssertContent()
	c.UsePatternLimits(lim)
	if err := c.AddResource("http://test/content.json", doc); err != nil {
		t.Fatal(err)
	}
	content, err := c.CompileBudget("http://test/content.json", jsonschema.NewMeter(1<<30))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := content.ValidBudget([]any{`"a"`, `"a{200}"`}, jsonschema.NewMeter(1<<20)); ok || !errors.As(err, &lerr) || lerr.Location != "/1" {
		t.Errorf("string in content: got %v, %v, want *PatternLimitError at /1", ok, err)
	}
	if ok, err := sch.ValidBudget([]any{"a{98}", "("}, jsonschema.NewMeter(1<<20)); ok || err != nil {
		t.Errorf("ValidBudget of an invalid regex: got %v, %v, want false", ok, err)
	}

	// compiling a value stops on the budget, whose verdict is unknown, not
	// on an invalid regex
	fold := "(?i)[" + strings.Repeat("B-\U0001E942", 50) + "]"
	m := jsonschema.NewMeter(1 << 20)
	var be *jsonschema.BudgetError
	if ok, err := sch.ValidBudget([]any{fold}, m); ok || !errors.As(err, &be) {
		t.Errorf("folded class under 1M steps: got %v, %v, want *BudgetError", ok, err)
	}
	if ok, err := sch.ValidBudget([]any{fold}, jsonschema.NewMeter(1<<30)); !ok || err != nil {
		t.Errorf("folded class under 1G steps: got %v, %v", ok, err)
	}
}
