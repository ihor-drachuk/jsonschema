package jsonschema_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

func longEnum(extra ...string) string {
	items := []string{`1`, `-1`, `2.5`, `"a"`, `"b"`, `null`, `true`, `[1,2]`, `[2,1]`, `{"x":1,"y":[1]}`, `{"x":-1}`}
	for i := 0; i < 20; i++ {
		items = append(items, fmt.Sprintf(`"s%d"`, i))
	}
	items = append(items, extra...)
	return `{"enum":[` + strings.Join(items, ",") + `]}`
}

func compileEnum(t *testing.T, schema string) *jsonschema.Schema {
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

func TestLongEnum(t *testing.T) {
	cases := []struct {
		schema, data string
		valid        bool
	}{
		{longEnum(), `1.0`, true},
		{longEnum(), `-1e0`, true},
		{longEnum(), `25e-1`, true},
		{longEnum(), `"s19"`, true},
		{longEnum(), `[1,2.0]`, true},
		{longEnum(), `{"y":[1.0],"x":1}`, true},
		{longEnum(), `false`, false},
		{longEnum(), `-2.5`, false},
		{longEnum(), `[1]`, false},
		{longEnum(), `{"x":1}`, false},
		{longEnum(), `"s20"`, false},
		{longEnum(), `1e9999999`, false},
		// an item that cannot be hashed leaves the enum unindexed
		{longEnum(`1e9999999`), `"s3"`, true},
		{longEnum(`1e9999999`), `"zz"`, false},
	}
	for _, c := range cases {
		sch := compileEnum(t, c.schema)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		if got := sch.Validate(v) == nil; got != c.valid {
			t.Errorf("%s with %s: valid=%v", c.schema, c.data, got)
		}
	}
}

// TestLongEnumErrorKind checks that a value which cannot be hashed gets the
// error of a linear scan: Enum when an item differs before the large number.
func TestLongEnumErrorKind(t *testing.T) {
	sch := compileEnum(t, longEnum())
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(`["a",1e9999999]`))
	if err != nil {
		t.Fatal(err)
	}
	verr, ok := sch.Validate(v).(*jsonschema.ValidationError)
	if !ok || len(verr.Causes) != 1 {
		t.Fatalf("got %v", verr)
	}
	if _, ok := verr.Causes[0].ErrorKind.(*kind.Enum); !ok {
		t.Errorf("got %T, want *kind.Enum", verr.Causes[0].ErrorKind)
	}
}

func TestLongEnumLargeNumberKind(t *testing.T) {
	sch := compileEnum(t, longEnum())
	verr, ok := sch.Validate(json.Number("1e9999999")).(*jsonschema.ValidationError)
	if !ok || len(verr.Causes) != 1 {
		t.Fatalf("got %v", verr)
	}
	if _, ok := verr.Causes[0].ErrorKind.(*kind.LargeNumber); !ok {
		t.Errorf("got %T, want *kind.LargeNumber", verr.Causes[0].ErrorKind)
	}
}

func TestLongEnumValuesReplacedAfterCompile(t *testing.T) {
	sch := compileEnum(t, longEnum())
	sch.Enum.Values = []any{json.Number("7")}
	if err := sch.Validate(json.Number("7")); err != nil {
		t.Errorf("7 failed enum [7]: %v", err)
	}
	if err := sch.Validate(json.Number("1")); err == nil {
		t.Error("1 passed enum [7]")
	}
}
