package jsonschema_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func countLeaves(verr *jsonschema.ValidationError) int {
	if len(verr.Causes) == 0 {
		return 1
	}
	n := 0
	for _, c := range verr.Causes {
		n += countLeaves(c)
	}
	return n
}

func TestCompileBudgetLimitsMetaschemaErrors(t *testing.T) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"type":[` + joinN(30000, `1`) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	comp := jsonschema.NewCompiler()
	if err := comp.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	_, err = comp.CompileBudget("http://test/schema.json", jsonschema.NewMeter(1<<30))
	var serr *jsonschema.SchemaValidationError
	if !errors.As(err, &serr) {
		t.Fatalf("got %v", err)
	}
	verr, ok := serr.Err.(*jsonschema.ValidationError)
	if !ok {
		t.Fatalf("got %T", serr.Err)
	}
	if n := countLeaves(verr); n != 32 {
		t.Errorf("%d leaf errors, want 32", n)
	}
}

func TestCompileBudget(t *testing.T) {
	deep := strings.Repeat(`{"properties":{"a":`, 1000) + `{}` + strings.Repeat(`}}`, 1000)
	cases := []struct {
		name, schema string
		budget       int64
		exhausted    bool
		invalid      string // a value the compiled schema rejects; empty: none
	}{
		{"small", `{"properties":{"a":{"type":"string","pattern":"^a+$"}},"enum":[1,2]}`, 1 << 20, false, `{"a":"b"}`},
		{"small, no budget", `{"type":"string"}`, 0, true, `1`},
		// checking it against the metaschema walks the dynamic scope to the
		// root at every level, about 3.2M steps
		{"nested 1000 deep", deep, 1 << 20, true, ""},
		{"nested 1000 deep, enough steps", deep, 8 << 20, false, ""},
		// only the last subschema rejects the value, so that a schema compiled
		// in part accepts it
		{"large exponent bounds", `{"prefixItems":[` + joinN(20, `{"minimum":1e999999}`) + `]}`, 1 << 20, true, `[` + joinN(19, `1e999999`) + `,1]`},
		{"long patterns", `{"properties":{` + strings.TrimPrefix(strings.Repeat(`,"p":{"pattern":"`+strings.Repeat("(a|b)", 100)+`"}`, 1), ",") + `}}`, 1000, true, `{"p":"c"}`},
	}
	rejects := func(name string, sch *jsonschema.Schema, invalid string) {
		if invalid == "" {
			return
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(invalid))
		if err != nil {
			t.Fatal(err)
		}
		if sch.Validate(v) == nil {
			t.Errorf("%s: compiled schema accepts %s", name, invalid)
		}
	}
	for _, c := range cases {
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(c.schema))
		if err != nil {
			t.Fatal(err)
		}
		comp := jsonschema.NewCompiler()
		if err := comp.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		sch, err := comp.CompileBudget("http://test/schema.json", jsonschema.NewMeter(c.budget))
		var be *jsonschema.BudgetError
		if got := errors.As(err, &be); got != c.exhausted {
			t.Errorf("%s: got %v", c.name, err)
			continue
		}
		if c.exhausted {
			if !errors.Is(err, jsonschema.ErrBudgetExhausted) || be.Budget != c.budget {
				t.Errorf("%s: got %v", c.name, err)
			}
			// the Compiler drops what it was compiling, so that it can compile
			// again
			sch, err = comp.Compile("http://test/schema.json")
			if err != nil {
				t.Errorf("%s: Compile after the budget ran out: %v", c.name, err)
				continue
			}
		}
		rejects(c.name, sch, c.invalid)
	}
}
