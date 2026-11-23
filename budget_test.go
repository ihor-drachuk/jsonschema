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
		ok, err := sch.ValidBudget(v, budget)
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
		ok, err := sch.ValidBudget(v, 1<<20)
		if err != nil || ok != c.valid {
			t.Errorf("%s with %s: got %v, %v, want %v", c.schema, c.data, ok, err, c.valid)
		}
	}
}

func TestValidBudgetNotPositive(t *testing.T) {
	sch := compileTest(t, `true`)
	for _, budget := range []int64{0, -1} {
		ok, err := sch.ValidBudget(1, budget)
		var be *jsonschema.BudgetError
		if ok || !errors.As(err, &be) || be.Budget != budget || be.Spent != 0 {
			t.Errorf("budget %d: got %v, %v", budget, ok, err)
		}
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
	spent := func(v any, budget int64) (int64, error) {
		_, err := sch.ValidBudget(v, budget)
		var be *jsonschema.BudgetError
		if errors.As(err, &be) {
			return be.Spent, nil
		}
		return 0, err
	}
	if _, err := spent(small, 100); err != nil {
		t.Fatal(err)
	}
	// 10002 members are 10002 steps at least
	if s, _ := spent(large, 10000); s == 0 {
		t.Error("10002 members fit in 10000 steps")
	}
	first, _ := spent(large, 1<<20)
	if first != 0 {
		t.Fatalf("large value exhausted 1M steps: %d", first)
	}
	// exhaust at the end to read the spent steps of a full run
	var runs [3]int64
	for i := range runs {
		lo, hi := int64(10002), int64(1<<20)
		for lo < hi {
			mid := (lo + hi) / 2
			if s, _ := spent(large, mid); s == 0 {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		runs[i] = lo
	}
	if runs[0] != runs[1] || runs[1] != runs[2] {
		t.Errorf("steps of a valid value differ between runs: %v", runs)
	}
}
