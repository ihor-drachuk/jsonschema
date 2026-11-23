package jsonschema_test

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

type verdictCase struct {
	schema, data string
	valid        bool
}

// checkVerdicts validates each case directly and through not-not, which runs
// the schema in boolean mode.
func checkVerdicts(t *testing.T, cases []verdictCase) {
	t.Helper()
	for _, c := range cases {
		schema, err := jsonschema.UnmarshalJSON(strings.NewReader(c.schema))
		if err != nil {
			t.Fatal(err)
		}
		data, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		comp := jsonschema.NewCompiler()
		if err := comp.AddResource("http://test/schema.json", schema); err != nil {
			t.Fatal(err)
		}
		notNot := map[string]any{"not": map[string]any{"not": map[string]any{"$ref": "http://test/schema.json"}}}
		if err := comp.AddResource("http://test/bool.json", notNot); err != nil {
			t.Fatal(err)
		}
		for _, url := range []string{"http://test/schema.json", "http://test/bool.json"} {
			sch, err := comp.Compile(url)
			if err != nil {
				t.Fatal(err)
			}
			if got := sch.Validate(data) == nil; got != c.valid {
				t.Errorf("%s with %s, %s: valid=%v", c.schema, c.data, url, got)
			}
		}
	}
}

func TestUnevaluatedAnnotations(t *testing.T) {
	checkVerdicts(t, []verdictCase{
		// a failed branch evaluates nothing
		{`{"anyOf":[{"properties":{"k":true},"required":["missing"]},true],"unevaluatedProperties":false}`, `{"k":1}`, false},
		{`{"anyOf":[{"properties":{"k":true}},true],"unevaluatedProperties":false}`, `{"k":1}`, true},
		{`{"oneOf":[{"properties":{"k":true},"required":["x"]},{"properties":{"x":true}}],"unevaluatedProperties":false}`,
			`{"k":1}`, false},
		{`{"anyOf":[{"prefixItems":[true],"minItems":5},true],"unevaluatedItems":false}`, `[1]`, false},
		{`{"anyOf":[{"prefixItems":[true]},true],"unevaluatedItems":false}`, `[1]`, true},
		{`{"anyOf":[{"additionalProperties":true,"required":["x"]},true],"unevaluatedProperties":false}`, `{"k":1}`, false},
		// annotations of a failed branch nested in a passing one are dropped too
		{`{"allOf":[{"anyOf":[{"allOf":[{"properties":{"k":true}}],"required":["x"]},true]}],"unevaluatedProperties":false}`,
			`{"k":1}`, false},
		// every passing branch of anyOf counts
		{`{"anyOf":[{"properties":{"a":true}},{"properties":{"b":true}}],"unevaluatedProperties":false}`, `{"a":1,"b":1}`, true},
		// a nested unevaluatedProperties sees only its own subtree
		{`{"allOf":[{"properties":{"a":true},"unevaluatedProperties":false}],"properties":{"b":true}}`, `{"a":1,"b":1}`, false},
		{`{"allOf":[{"properties":{"a":true},"unevaluatedProperties":false}],"unevaluatedProperties":false}`, `{"a":1}`, true},
		// and evaluates every property for its parent
		{`{"allOf":[{"unevaluatedProperties":true}],"unevaluatedProperties":false}`, `{"a":1}`, true},
		// if: annotations of a failed if are dropped, then adds its own
		{`{"if":{"properties":{"a":{"const":1}}},"then":{"properties":{"b":true}},"unevaluatedProperties":false}`, `{"a":1,"b":1}`, true},
		{`{"if":{"properties":{"a":{"const":1}}},"then":{"properties":{"b":true}},"unevaluatedProperties":false}`, `{"a":2,"b":1}`, false},
		// contains
		{`{"contains":{"type":"string"},"unevaluatedItems":false}`, `["x","y"]`, true},
		{`{"contains":{"type":"string"},"unevaluatedItems":false}`, `["x",1]`, false},
		{`{"prefixItems":[true],"contains":{"type":"string"},"unevaluatedItems":false}`, `[1,"x"]`, true},
		{`{"anyOf":[{"contains":{"type":"string"},"minContains":3},true],"unevaluatedItems":false}`, `["x"]`, false},
		// $ref
		{`{"$defs":{"d":{"properties":{"a":true}}},"$ref":"#/$defs/d","unevaluatedProperties":false}`, `{"a":1}`, true},
		{`{"$defs":{"d":{"properties":{"a":true},"required":["x"]}},"anyOf":[{"$ref":"#/$defs/d"},true],"unevaluatedProperties":false}`,
			`{"a":1}`, false},
		// patternProperties and dependentSchemas
		{`{"patternProperties":{"^a":true},"dependentSchemas":{"a":{"properties":{"b":true}}},"unevaluatedProperties":false}`,
			`{"a1":1}`, true},
		{`{"patternProperties":{"^a":true},"dependentSchemas":{"a1":{"properties":{"b":true}}},"unevaluatedProperties":false}`,
			`{"a1":1,"b":1}`, true},
		{`{"patternProperties":{"^a":true},"dependentSchemas":{"a1":{"properties":{"b":true}}},"unevaluatedProperties":false}`,
			`{"a2":1,"b":1}`, false},
	})
}
