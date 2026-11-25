package jsonschema_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// budgetProbe is a schema and a value whose validation costs much more than
// the size of either.
type budgetProbe struct {
	name, schema, data string
}

func joinN(n int, s string) string {
	return strings.TrimSuffix(strings.Repeat(s+",", n), ",")
}

func objectOfKeys(n int) string {
	var sb strings.Builder
	sb.WriteString("{")
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `"k%06d":0`, i)
	}
	sb.WriteString("}")
	return sb.String()
}

func refChain(n int) string {
	var defs []string
	for i := 0; i < n; i++ {
		defs = append(defs, fmt.Sprintf(`"d%d":{"allOf":[{"$ref":"#/$defs/d%d"},{"$ref":"#/$defs/d%d"}]}`, i, i+1, i+1))
	}
	defs = append(defs, fmt.Sprintf(`"d%d":{"minimum":0}`, n))
	return `{"$ref":"#/$defs/d0","$defs":{` + strings.Join(defs, ",") + `}}`
}

func exhaustingProbes() []budgetProbe {
	leaf := `{"properties":{"zz":{}}}`
	ref := `{"$ref":"#/$defs/d"}`
	return []budgetProbe{
		// every leaf visit iterates all members of the object
		{"objloop", `{"$defs":{"d":{"allOf":[` + joinN(64, leaf) + `]}},"allOf":[` + joinN(64, ref) + `]}`, objectOfKeys(130000)},
		// 2^24 in-place visits of one value
		{"refexp-24", refChain(24), `0`},
		// regexp time = length x instructions
		{"pattern32", `{"allOf":[` + joinN(32, `{"pattern":"^(a|b|ab|ba)*[a-z]{1,8}c$"}`) + `]}`, `"` + strings.Repeat("a", 1<<20) + `c"`},
	}
}

func TestValidBudgetExhausted(t *testing.T) {
	const budget = 64 << 20
	for _, p := range exhaustingProbes() {
		sch := compileTest(t, p.schema)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(p.data))
		if err != nil {
			t.Fatal(err)
		}
		ok, err := sch.ValidBudget(v, jsonschema.NewMeter(budget))
		var be *jsonschema.BudgetError
		if ok || !errors.Is(err, jsonschema.ErrBudgetExhausted) || !errors.As(err, &be) {
			t.Errorf("%s: got %v, %v, want *BudgetError", p.name, ok, err)
			continue
		}
		if be.Budget != budget || be.Spent <= budget {
			t.Errorf("%s: %+v", p.name, be)
		}
	}
}

func TestValidBudgetVerdicts(t *testing.T) {
	cases := []verdictCase{
		{`{"properties":{"a":{"type":"integer"}},"required":["a"]}`, `{"a":1}`, true},
		{`{"properties":{"a":{"type":"integer"}},"required":["a"]}`, `{"a":"x"}`, false},
		{`{"not":{"type":"string"}}`, `"x"`, false},
		{`{"not":{"type":"string"}}`, `1`, true},
		{`{"anyOf":[{"pattern":"^a"},{"minLength":3}]}`, `"bcd"`, true},
		{`{"uniqueItems":true}`, `[1,-1,1.0]`, false},
		{`{"enum":[` + joinN(30, `"x"`) + `,1]}`, `1.0`, true},
	}
	for _, c := range cases {
		sch := compileTest(t, c.schema)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		ok, err := sch.ValidBudget(v, jsonschema.NewMeter(1<<20))
		if err != nil || ok != c.valid {
			t.Errorf("%s with %s: got %v, %v, want %v", c.schema, c.data, ok, err, c.valid)
		}
	}
}

func TestValidBudgetNotPositive(t *testing.T) {
	sch := compileTest(t, `true`)
	for _, c := range []struct {
		budget int64
		m      *jsonschema.Meter
	}{{0, jsonschema.NewMeter(0)}, {-1, jsonschema.NewMeter(-1)}, {0, &jsonschema.Meter{}}} {
		ok, err := sch.ValidBudget(1, c.m)
		var be *jsonschema.BudgetError
		if ok || !errors.As(err, &be) || be.Budget != c.budget || be.Spent != 0 || c.m.Spent() != 0 {
			t.Errorf("budget %d: got %v, %v", c.budget, ok, err)
		}
	}
}

// TestMeterIsShared checks that calls given one Meter spend from one budget,
// as the separate calls would spend in total, and that a Meter they have
// exhausted stops the next call at once.
func TestMeterIsShared(t *testing.T) {
	const schema = `{"properties":{"a":{"pattern":"^[a-z]+$"}},"required":["a"]}`
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"a":"xyz","b":1}`))
	if err != nil {
		t.Fatal(err)
	}
	calls := func(meter func() *jsonschema.Meter) (int64, error) {
		comp := jsonschema.NewCompiler()
		if err := comp.AddResource("http://test/schema.json", doc); err != nil {
			t.Fatal(err)
		}
		m := meter()
		sch, err := comp.CompileBudget("http://test/schema.json", m)
		if err != nil {
			return 0, err
		}
		spent := m.Spent()
		m = meter()
		if _, err := sch.ValidBudget(v, m); err != nil {
			return 0, err
		}
		spent += m.Spent()
		m = meter()
		if _, err := sch.ValidateLimits(v, m, jsonschema.Limits{MaxLeaves: 32}); err != nil {
			return 0, err
		}
		return spent + m.Spent(), nil
	}
	separate, err := calls(func() *jsonschema.Meter { return jsonschema.NewMeter(1 << 30) })
	if err != nil {
		t.Fatal(err)
	}
	shared := jsonschema.NewMeter(1 << 30)
	if _, err := calls(func() *jsonschema.Meter { return shared }); err != nil {
		t.Fatal(err)
	}
	if shared.Spent() != separate {
		t.Errorf("one meter spent %d, the three calls on their own %d", shared.Spent(), separate)
	}

	short := jsonschema.NewMeter(separate - 1)
	_, err = calls(func() *jsonschema.Meter { return short })
	var be *jsonschema.BudgetError
	if !errors.As(err, &be) || be.Budget != separate-1 || be.Spent <= be.Budget {
		t.Fatalf("calls on a meter one step short: %v", err)
	}
	spent := short.Spent()
	sch := compileTest(t, schema)
	if ok, err := sch.ValidBudget(v, short); ok || !errors.As(err, &be) || be.Spent != spent || short.Spent() != spent {
		t.Errorf("exhausted meter: got %v, %v; spent %d, want %d", ok, err, short.Spent(), spent)
	}

	// a meter spent to its budget exactly finishes the calls, and stops the
	// next one at once
	exact := jsonschema.NewMeter(separate)
	if _, err := calls(func() *jsonschema.Meter { return exact }); err != nil || exact.Spent() != separate {
		t.Fatalf("calls on a meter of their steps exactly: %v, spent %d of %d", err, exact.Spent(), separate)
	}
	if ok, err := sch.ValidBudget(v, exact); ok || !errors.As(err, &be) || be.Spent != separate || exact.Spent() != separate {
		t.Errorf("meter spent to its budget: got %v, %v; spent %d, want %d", ok, err, exact.Spent(), separate)
	}
}

// TestValidBudgetCountsWork checks that work proportional to the value is
// charged even when it visits no subschema, and that a valid value spends
// the same steps on every run.
func TestValidBudgetCountsWork(t *testing.T) {
	sch := compileTest(t, `{"properties":{"zz":{}},"required":["a","b"]}`)
	small, err := jsonschema.UnmarshalJSON(strings.NewReader(`{"a":0,"b":0}`))
	if err != nil {
		t.Fatal(err)
	}
	large, err := jsonschema.UnmarshalJSON(strings.NewReader(objectOfKeys(10000)[:len(objectOfKeys(10000))-1] + `,"a":0,"b":0}`))
	if err != nil {
		t.Fatal(err)
	}
	spent := func(v any) int64 {
		m := jsonschema.NewMeter(1 << 20)
		if _, err := sch.ValidBudget(v, m); err != nil {
			t.Fatal(err)
		}
		return m.Spent()
	}
	// 10002 members are 10002 steps at least
	if s := spent(large); s < 10002 || s < 100*spent(small) {
		t.Errorf("10002 members cost %d steps, 2 members %d", s, spent(small))
	}
	var runs [3]int64
	for i := range runs {
		runs[i] = spent(large)
	}
	if runs[0] != runs[1] || runs[1] != runs[2] {
		t.Errorf("steps of a valid value differ between runs: %v", runs)
	}
}
