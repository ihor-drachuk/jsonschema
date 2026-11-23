package jsonschema_test

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestCompileDeepSchemaAllocs(t *testing.T) {
	allocs := func(depth int) float64 {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(strings.Repeat(`{"properties":{"a":`, depth) + `{}` + strings.Repeat(`}}`, depth)))
		if err != nil {
			t.Fatal(err)
		}
		return testing.AllocsPerRun(1, func() {
			c := jsonschema.NewCompiler()
			if err := c.AddResource("http://test/schema.json", doc); err != nil {
				t.Fatal(err)
			}
			if _, err := c.Compile("http://test/schema.json"); err != nil {
				t.Fatal(err)
			}
		})
	}
	small, large := allocs(250), allocs(500)
	if ratio := large / small; ratio > 3 {
		t.Errorf("twice as deep a schema allocates %.1f times as much (%.0f against %.0f), want linear growth", ratio, large, small)
	}
}
