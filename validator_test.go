package jsonschema_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestInvalidFloats(t *testing.T) {
	c := jsonschema.NewCompiler()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"minimum": 0}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddResource("schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}

	values := []float64{math.NaN(), math.Inf(1), math.Inf(-1)}
	for _, v := range values {
		err := sch.Validate(v)
		if err == nil {
			t.Errorf("Validate(%v) = nil, want error", v)
		}
	}
}

func compileMax(t *testing.T, schema string) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("http://test/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func countCauses(verr *jsonschema.ValidationError) (total, widest int) {
	total, widest = 1, len(verr.Causes)
	for _, c := range verr.Causes {
		t, w := countCauses(c)
		total += t
		widest = max(widest, w)
	}
	return total, widest
}

func TestValidateMax(t *testing.T) {
	sch := compileMax(t, `{"items":{"type":"string"}}`)
	items := make([]any, 1000)
	for i := range items {
		items[i] = json.Number("1")
	}
	for _, c := range []struct{ maxErrors, causes int }{{0, 1000}, {-1, 1000}, {1, 1}, {3, 3}, {2000, 1000}} {
		verr, ok := sch.ValidateMax(items, c.maxErrors).(*jsonschema.ValidationError)
		if !ok {
			t.Fatalf("ValidateMax(%d) gave no ValidationError", c.maxErrors)
		}
		if got := len(verr.Causes); got != c.causes {
			t.Errorf("ValidateMax(%d): %d causes, want %d", c.maxErrors, got, c.causes)
		}
	}
}

// TestValidateMaxPerList checks that every list of causes in the tree, the
// lists built by allOf, anyOf, oneOf and contains included, holds at most
// maxErrors errors.
func TestValidateMaxPerList(t *testing.T) {
	cases := []struct{ schema, data string }{
		{`{"items":{"properties":{"a":{"type":"string"},"b":{"type":"string"},"c":{"type":"string"}}}}`,
			`[{"a":1,"b":1,"c":1},{"a":1,"b":1,"c":1},{"a":1,"b":1,"c":1}]`},
		{`{"allOf":[{"type":"string"},{"minimum":5},{"maximum":0},{"multipleOf":7}]}`, `3`},
		{`{"anyOf":[{"type":"string"},{"minimum":5},{"maximum":0},{"multipleOf":7}]}`, `3`},
		{`{"oneOf":[{"type":"string"},{"minimum":5},{"maximum":0},{"multipleOf":7}]}`, `3`},
		{`{"contains":{"type":"string"}}`, `[1,2,3,4,5]`},
		{`{"contains":{"type":"string"},"minContains":2}`, `["a",2,3,4,5]`},
		{`{"required":["x"],"minProperties":5,"properties":{"a":false,"b":false}}`, `{"a":1,"b":1}`},
	}
	for _, c := range cases {
		sch := compileMax(t, c.schema)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		full, ok := sch.Validate(v).(*jsonschema.ValidationError)
		if !ok {
			t.Fatalf("%s with %s: valid", c.schema, c.data)
		}
		fullTotal, _ := countCauses(full)
		verr, ok := sch.ValidateMax(v, 2).(*jsonschema.ValidationError)
		if !ok {
			t.Fatalf("%s with %s: ValidateMax(2) gave no ValidationError", c.schema, c.data)
		}
		total, widest := countCauses(verr)
		if widest > 2 {
			t.Errorf("%s with %s: a list of %d causes", c.schema, c.data, widest)
		}
		if total >= fullTotal {
			t.Errorf("%s with %s: %d errors, Validate gives %d", c.schema, c.data, total, fullTotal)
		}
	}
}

func TestValidateMaxVerdicts(t *testing.T) {
	cases := []struct {
		schema, data string
		valid        bool
	}{
		{`{"not":{"items":{"type":"string"}}}`, `[1,2,3]`, true},
		{`{"if":{"items":{"type":"string"}},"then":false,"else":{"minItems":3}}`, `[1,2,3]`, true},
		{`{"anyOf":[{"items":{"type":"string"}},{"items":{"type":"number"}}]}`, `[1,2,3]`, true},
		{`{"oneOf":[{"items":{"type":"string"}},{"items":{"type":"number"}}]}`, `[1,2,3]`, true},
		{`{"contains":{"type":"string"},"maxContains":1}`, `[1,"a",2,"b"]`, false},
		{`{"contains":{"type":"string"},"minContains":2}`, `[1,"a",2,"b"]`, true},
		{`{"items":{"type":"string"},"unevaluatedItems":false}`, `[1,2,3]`, false},
		{`{"$defs":{"s":{"items":{"type":"string"}}},"not":{"$ref":"#/$defs/s"}}`, `[1,2]`, true},
	}
	for _, c := range cases {
		sch := compileMax(t, c.schema)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		for _, maxErrors := range []int{1, 2} {
			if got := sch.ValidateMax(v, maxErrors) == nil; got != c.valid {
				t.Errorf("%s with %s: ValidateMax(%d) valid=%v", c.schema, c.data, maxErrors, got)
			}
		}
	}
}

func TestDepthLimit(t *testing.T) {
	c := jsonschema.NewCompiler()
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"items": { "$ref": "#"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddResource("schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("schema.json")
	if err != nil {
		t.Fatal(err)
	}

	v := []any{}
	for i := 0; i < 200000; i++ {
		v = []any{v}
	}
	err = sch.Validate(v)
	if err == nil {
		t.Errorf("Validate(%v) = nil, want error", v)
	}
}
