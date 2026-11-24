package jsonschema_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// findKind returns the first error in the tree of err whose kind has the type of k.
func findKind(err *jsonschema.ValidationError, k jsonschema.ErrorKind) *jsonschema.ValidationError {
	if reflect.TypeOf(err.ErrorKind) == reflect.TypeOf(k) {
		return err
	}
	for _, c := range err.Causes {
		if found := findKind(c, k); found != nil {
			return found
		}
	}
	return nil
}

func TestNestedValidationErrorLocation(t *testing.T) {
	cases := []struct {
		name, schema, value string
		kind                jsonschema.ErrorKind
	}{
		{"propertyNames", `{"items":{"propertyNames":{"maxLength":1}}}`, `[{"aa":1},{"b":1},{"c":1}]`, &kind.PropertyNames{}},
		{"contentSchema", `{"items":{"contentMediaType":"application/json","contentSchema":{"type":"number"}}}`, `["\"a\"","1","2"]`, &kind.ContentSchema{}},
	}
	for _, c := range cases {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(c.schema))
		if err != nil {
			t.Fatal(err)
		}
		comp := jsonschema.NewCompiler()
		comp.AssertContent()
		if err := comp.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		sch, err := comp.Compile("http://test/schema.json")
		if err != nil {
			t.Fatal(err)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.value))
		if err != nil {
			t.Fatal(err)
		}
		verr, ok := sch.Validate(v).(*jsonschema.ValidationError)
		if !ok {
			t.Fatalf("%s: value is valid", c.name)
		}
		found := findKind(verr, c.kind)
		if found == nil {
			t.Fatalf("%s: no error of kind %T", c.name, c.kind)
		}
		if want := []string{"0"}; !reflect.DeepEqual(found.InstanceLocation, want) {
			t.Errorf("%s: instance location %q, want %q", c.name, found.InstanceLocation, want)
		}
	}
}
