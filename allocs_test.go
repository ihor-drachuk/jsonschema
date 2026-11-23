package jsonschema_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestAllocsPerVisit(t *testing.T) {
	// number keywords are left out, because comparing numbers allocates on its own
	sch := compileTest(t, `{"items":{"allOf":[`+strings.TrimSuffix(strings.Repeat(`{"type":"number"},`, 64), ",")+`]}}`)
	const n = 1000
	items := make([]any, n)
	for i := range items {
		items[i] = json.Number(strconv.Itoa(i))
	}
	allocs := testing.AllocsPerRun(5, func() {
		if err := sch.Validate(items); err != nil {
			t.Fatal(err)
		}
	})
	visits := float64(n * 65)
	if perVisit := allocs / visits; perVisit > 0.1 {
		t.Errorf("%.0f allocs for %.0f visits, %.2f per visit", allocs, visits, perVisit)
	}
}

func TestAllocsOfFailedBranches(t *testing.T) {
	plain := compileTest(t, `{"items":{"type":"integer"}}`)
	const n = 1000
	items := make([]any, n)
	for i := range items {
		items[i] = json.Number("0")
	}
	allocs := func(sch *jsonschema.Schema) float64 {
		return testing.AllocsPerRun(5, func() {
			if err := sch.Validate(items); err != nil {
				t.Fatal(err)
			}
		})
	}
	base := allocs(plain)
	// false fails through the error of boolean mode, the others through
	// shortcuts of their own
	for _, failing := range []string{`false`, `{"type":"string"}`, `{"const":"a"}`, `{"enum":["a","b"]}`} {
		branches := strings.TrimSuffix(strings.Repeat(failing+",", 63), ",") + `,{"type":"integer"}`
		for _, schema := range []string{`{"anyOf":[` + branches + `]}`, `{"oneOf":[` + branches + `]}`, `{"not":` + failing + `}`} {
			sch := compileTest(t, `{"items":`+schema+`}`)
			if extra := allocs(sch) - base; extra > 2 {
				t.Errorf("%s: %.0f more allocs than without it, for %d items", schema, extra, n)
			}
		}
	}
}

func TestAllocsPerItemAtAnyDepth(t *testing.T) {
	sch := compileTest(t, `{"items":{"$ref":"#"}}`)
	nested := func(depth, n int) any {
		items := make([]any, n)
		for i := range items {
			items[i] = json.Number("0")
		}
		v := any(items)
		for i := 0; i < depth; i++ {
			v = []any{v}
		}
		return v
	}
	allocs := func(v any) float64 {
		return testing.AllocsPerRun(2, func() {
			if err := sch.Validate(v); err != nil {
				t.Fatal(err)
			}
		})
	}
	const n = 100
	for depth := 1; depth <= 700; depth++ {
		if extra := allocs(nested(depth, n)) - allocs(nested(depth, 1)); extra > 2 {
			t.Fatalf("depth %d: %.0f more allocs for %d items than for 1", depth, extra, n)
		}
	}
}

func compileTest(t *testing.T, schema string) *jsonschema.Schema {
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
