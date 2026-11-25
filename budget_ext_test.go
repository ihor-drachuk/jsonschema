package jsonschema_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// testExt marks every member of an object as evaluated, or validates the
// value against inner and recovers any panic of that validation.
type testExt struct {
	evaluateAll bool
	inner       *jsonschema.Schema
}

func (e *testExt) Validate(ctx *jsonschema.ValidatorContext, v any) {
	if obj, ok := v.(map[string]any); ok && e.evaluateAll {
		for pname := range obj {
			ctx.EvaluatedProp(pname)
		}
	}
	if e.inner != nil {
		func() {
			defer func() { _ = recover() }()
			_ = ctx.Validate(e.inner, v, nil)
		}()
	}
}

func compileWithExt(t *testing.T, schema string, inner *jsonschema.Schema) *jsonschema.Schema {
	t.Helper()
	meta := compileTest(t, `{}`)
	vocab := &jsonschema.Vocabulary{
		URL:    "http://test/meta/ext",
		Schema: meta,
		Compile: func(_ *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
			_, evaluateAll := obj["evaluateAll"]
			_, recoverIn := obj["recoverInner"]
			if !evaluateAll && !recoverIn {
				return nil, nil
			}
			ext := &testExt{evaluateAll: evaluateAll}
			if recoverIn {
				ext.inner = inner
			}
			return ext, nil
		},
	}
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.AssertVocabs()
	c.RegisterVocabulary(vocab)
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("http://test/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func TestExtensionEvaluatedPropUnderBudget(t *testing.T) {
	v := map[string]any{"a": 1, "b": 2}
	for _, c := range []struct {
		schema string
		valid  bool
	}{
		{`{"evaluateAll":true,"unevaluatedProperties":false}`, true},
		{`{"unevaluatedProperties":false}`, false},
	} {
		sch := compileWithExt(t, c.schema, nil)
		if got := sch.Validate(v) == nil; got != c.valid {
			t.Errorf("%s: Validate valid=%v", c.schema, got)
		}
		if ok, err := sch.ValidBudget(v, jsonschema.NewMeter(1<<20)); ok != c.valid || err != nil {
			t.Errorf("%s: ValidBudget gave %v, %v", c.schema, ok, err)
		}
		if verr, err := sch.ValidateLimits(v, jsonschema.NewMeter(1<<20), jsonschema.Limits{MaxLeaves: 32}); (verr == nil) != c.valid || err != nil {
			t.Errorf("%s: ValidateLimits gave %v, %v", c.schema, verr, err)
		}
	}
}

func TestExtensionRecoveringExhaustion(t *testing.T) {
	sch := compileWithExt(t, `{"recoverInner":true}`, compileTest(t, refChain(24)))
	if ok, err := sch.ValidBudget(0, jsonschema.NewMeter(100000)); ok || !errors.Is(err, jsonschema.ErrBudgetExhausted) {
		t.Errorf("ValidBudget gave %v, %v", ok, err)
	}
	if verr, err := sch.ValidateLimits(0, jsonschema.NewMeter(100000), jsonschema.Limits{MaxLeaves: 32}); verr != nil || !errors.Is(err, jsonschema.ErrBudgetExhausted) {
		t.Errorf("ValidateLimits gave %v, %v", verr, err)
	}
}

func TestValidBudgetWithOtherRegexpEngine(t *testing.T) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"pattern":"a$"}`))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.UseRegexpEngine(func(s string) (jsonschema.Regexp, error) { return regexp.Compile(s) })
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("http://test/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("b", 1<<20) + "a"
	if ok, err := sch.ValidBudget(long, jsonschema.NewMeter(1<<20)); ok || !errors.Is(err, jsonschema.ErrBudgetExhausted) {
		t.Errorf("1 MiB string under a budget of 1M steps: got %v, %v", ok, err)
	}
	if ok, err := sch.ValidBudget(long, jsonschema.NewMeter(1<<21)); !ok || err != nil {
		t.Errorf("1 MiB string under a budget of 2M steps: got %v, %v", ok, err)
	}
}
