package jsonschema_test

import (
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// leaves returns the leaf errors of verr, the ErrorsTruncated one apart, and
// whether that one is there.
func leaves(verr *jsonschema.ValidationError) (list []*jsonschema.ValidationError, truncated bool) {
	if len(verr.Causes) == 0 {
		if _, ok := verr.ErrorKind.(*kind.ErrorsTruncated); ok {
			return nil, true
		}
		return []*jsonschema.ValidationError{verr}, false
	}
	for _, c := range verr.Causes {
		l, tr := leaves(c)
		list = append(list, l...)
		truncated = truncated || tr
	}
	return list, truncated
}

func TestValidateLimitsErrors(t *testing.T) {
	sch := compileTest(t, `{"items":{"type":"string"}}`)
	v, err := jsonschema.UnmarshalJSON(strings.NewReader("[" + joinN(1000, "1") + "]"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		maxLeaves int
		leaves    int
		truncated bool
	}{
		{0, 1000, false},
		{-1, 1000, false},
		{1000, 1000, false},
		{32, 32, true},
		{1, 1, true},
	}
	for _, c := range cases {
		verr, err := sch.ValidateLimits(v, jsonschema.NewMeter(1<<30), jsonschema.Limits{MaxLeaves: c.maxLeaves})
		if err != nil || verr == nil {
			t.Fatalf("MaxLeaves %d: got %v, %v", c.maxLeaves, verr, err)
		}
		list, truncated := leaves(verr)
		if len(list) != c.leaves || truncated != c.truncated {
			t.Errorf("MaxLeaves %d: %d leaves, truncated=%v; want %d, %v", c.maxLeaves, len(list), truncated, c.leaves, c.truncated)
		}
	}
	verr, err := sch.ValidateLimits([]any{"a"}, jsonschema.NewMeter(1<<30), jsonschema.Limits{MaxLeaves: 32})
	if verr != nil || err != nil {
		t.Errorf("valid value: got %v, %v", verr, err)
	}
}

func TestValidateLimitsTruncatedLeafIsLast(t *testing.T) {
	sch := compileTest(t, `{"items":{"type":"string"}}`)
	verr, err := sch.ValidateLimits([]any{1, 2, 3}, jsonschema.NewMeter(1<<30), jsonschema.Limits{MaxLeaves: 1})
	if err != nil || verr == nil || len(verr.Causes) == 0 {
		t.Fatalf("got %v, %v", verr, err)
	}
	if _, ok := verr.Causes[len(verr.Causes)-1].ErrorKind.(*kind.ErrorsTruncated); !ok {
		t.Errorf("last cause is %T, want *kind.ErrorsTruncated", verr.Causes[len(verr.Causes)-1].ErrorKind)
	}
}

func TestValidateLimitsRoundsHugeGot(t *testing.T) {
	sch := compileTest(t, `{"maximum":0}`)
	verr, err := sch.ValidateLimits(json.Number("1e999999"), jsonschema.NewMeter(1<<30), jsonschema.Limits{MaxLeaves: 32})
	if err != nil || verr == nil {
		t.Fatalf("got %v, %v", verr, err)
	}
	list, _ := leaves(verr)
	if len(list) != 1 {
		t.Fatalf("%d leaves", len(list))
	}
	k, ok := list[0].ErrorKind.(*kind.Maximum)
	if !ok {
		t.Fatalf("got %T, want *kind.Maximum", list[0].ErrorKind)
	}
	// 0.1e400: one digit at the largest rounded exponent
	if want, _ := new(big.Rat).SetString("1e399"); k.Got == nil || k.Got.Cmp(want) != 0 {
		t.Errorf("Got is %v, want 1e399", k.Got)
	}
}

// TestValidateLimitsLeavesWithoutCauses covers errors that are built with a
// list of causes, when the list is empty.
func TestValidateLimitsLeavesWithoutCauses(t *testing.T) {
	cases := []struct{ schema, item string }{
		{`{"additionalProperties":{"contains":{"type":"string"}}}`, `[]`},
		{`{"additionalProperties":{"contains":{"type":"string"},"minContains":2}}`, `["a"]`},
	}
	for _, c := range cases {
		sch := compileTest(t, c.schema)
		members := make([]string, 100)
		for i := range members {
			members[i] = `"k` + strings.Repeat("x", i) + `":` + c.item
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader("{" + strings.Join(members, ",") + "}"))
		if err != nil {
			t.Fatal(err)
		}
		verr, err := sch.ValidateLimits(v, jsonschema.NewMeter(1<<30), jsonschema.Limits{MaxLeaves: 1})
		if err != nil || verr == nil {
			t.Fatalf("%s: got %v, %v", c.schema, verr, err)
		}
		if list, truncated := leaves(verr); len(list) != 1 || !truncated {
			t.Errorf("%s: %d leaves, truncated=%v; want 1, true", c.schema, len(list), truncated)
		}
	}
}

// TestValidateLimitsVerdicts covers the places where a subschema's errors
// decide a verdict, with one leaf allowed.
func TestValidateLimitsVerdicts(t *testing.T) {
	cases := []verdictCase{
		{`{"not":{"items":{"type":"string"}}}`, `[1,2,3]`, true},
		{`{"items":{"not":{"type":"string"}}}`, `[1,2,"x"]`, false},
		{`{"if":{"items":{"type":"string"}},"then":false,"else":{"minItems":3}}`, `[1,2,3]`, true},
		{`{"if":{"items":{"type":"string"}},"then":false,"else":{"minItems":4}}`, `[1,2,3]`, false},
		{`{"anyOf":[{"items":{"type":"string"}},{"items":{"type":"number"}}]}`, `[1,2,3]`, true},
		{`{"anyOf":[{"items":{"type":"string"}},{"items":{"type":"boolean"}}]}`, `[1,2,3]`, false},
		{`{"oneOf":[{"items":{"type":"string"}},{"items":{"type":"number"}}]}`, `[1,2,3]`, true},
		{`{"contains":{"type":"string"},"minContains":2}`, `[1,"a",2,"b"]`, true},
		{`{"contains":{"type":"string"},"minContains":3}`, `[1,"a",2,"b"]`, false},
		{`{"allOf":[{"items":{"type":"string"}},{"minItems":10}]}`, `[1,2]`, false},
		{`{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"unevaluatedProperties":false}`, `{"a":1,"b":1,"c":1}`, false},
		{`{"items":{"type":"string"},"unevaluatedItems":false}`, `[1,2,3]`, false},
		{`{"propertyNames":{"maxLength":1},"properties":{"a":{"type":"string"}}}`, `{"a":1,"bb":1,"cc":1}`, false},
		// propertyNames starts a validation of its own, which must not count
		// errors of an if keyword checked in boolean mode
		{`{"if":{"propertyNames":{"pattern":"^[a-m]"}},"else":{"properties":{"n":{"type":"integer"}}}}`, `{"n":1.5}`, false},
		{`{"not":{"propertyNames":{"pattern":"^[a-m]"}},"properties":{"n":{"type":"integer"}}}`, `{"n":1.5}`, false},
	}
	for _, c := range cases {
		sch := compileTest(t, c.schema)
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		verr, err := sch.ValidateLimits(v, jsonschema.NewMeter(1<<30), jsonschema.Limits{MaxLeaves: 1})
		if err != nil {
			t.Fatalf("%s: %v", c.schema, err)
		}
		if got := verr == nil; got != c.valid {
			t.Errorf("%s with %s: valid=%v", c.schema, c.data, got)
		}
	}
}

func TestValidateLimitsBudget(t *testing.T) {
	sch := compileTest(t, refChain(24))
	for _, budget := range []int64{64 << 20, 0, -1} {
		verr, err := sch.ValidateLimits(0, jsonschema.NewMeter(budget), jsonschema.Limits{MaxLeaves: 32})
		var be *jsonschema.BudgetError
		if verr != nil || !errors.Is(err, jsonschema.ErrBudgetExhausted) || !errors.As(err, &be) || be.Budget != budget {
			t.Errorf("budget %d: got %v, %v", budget, verr, err)
		}
	}
}
