package jsonschema_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// schemaGen builds random schemas and instances over a small vocabulary, so
// that keywords meet each other often.
type schemaGen struct{ r *rand.Rand }

func (g schemaGen) value(depth int) any {
	switch n := g.r.Intn(9); {
	case n == 0 || depth == 0 && n >= 6:
		return []any{nil, true, false}[g.r.Intn(3)]
	case n <= 2:
		return json.Number([]string{"0", "1", "-1", "2.5", "3", "1e2", "0.1", "7"}[g.r.Intn(8)])
	case n <= 4:
		return []string{"a", "b", "ab", "ba", "abc", ""}[g.r.Intn(6)]
	case n <= 6:
		arr := make([]any, g.r.Intn(4))
		for i := range arr {
			arr[i] = g.value(depth - 1)
		}
		return arr
	default:
		obj := map[string]any{}
		for i := g.r.Intn(4); i > 0; i-- {
			obj[[]string{"a", "b", "c", "d"}[g.r.Intn(4)]] = g.value(depth - 1)
		}
		return obj
	}
}

func (g schemaGen) schemas(depth, n int) []any {
	list := make([]any, n)
	for i := range list {
		list[i] = g.schema(depth - 1)
	}
	return list
}

func (g schemaGen) schema(depth int) any {
	if depth <= 0 || g.r.Intn(6) == 0 {
		return []any{true, false, map[string]any{"type": "string"}, map[string]any{"minimum": json.Number("1")},
			map[string]any{"pattern": "^a"}, map[string]any{"enum": []any{json.Number("1"), "a", nil}}}[g.r.Intn(6)]
	}
	s := map[string]any{}
	for i := 1 + g.r.Intn(3); i > 0; i-- {
		switch g.r.Intn(16) {
		case 0:
			s["anyOf"] = g.schemas(depth, 1+g.r.Intn(3))
		case 1:
			s["oneOf"] = g.schemas(depth, 1+g.r.Intn(3))
		case 2:
			s["allOf"] = g.schemas(depth, 1+g.r.Intn(3))
		case 3:
			s["not"] = g.schema(depth - 1)
		case 4:
			s["if"], s["then"], s["else"] = g.schema(depth-1), g.schema(depth-1), g.schema(depth-1)
		case 5:
			s["properties"] = map[string]any{"a": g.schema(depth - 1), "b": g.schema(depth - 1)}
		case 6:
			s["patternProperties"] = map[string]any{"^[cd]": g.schema(depth - 1)}
		case 7:
			s["additionalProperties"] = g.schema(depth - 1)
		case 8:
			s["unevaluatedProperties"] = g.schema(depth - 1)
		case 9:
			s["prefixItems"] = g.schemas(depth, 1+g.r.Intn(2))
		case 10:
			s["items"] = g.schema(depth - 1)
		case 11:
			s["contains"] = g.schema(depth - 1)
			if g.r.Intn(2) == 0 {
				s["minContains"] = json.Number(fmt.Sprint(g.r.Intn(3)))
			}
		case 12:
			s["unevaluatedItems"] = g.schema(depth - 1)
		case 13:
			s["required"] = []any{"a"}
			s["dependentSchemas"] = map[string]any{"b": g.schema(depth - 1)}
		case 14:
			s["uniqueItems"] = true
			s["propertyNames"] = map[string]any{"maxLength": json.Number("1")}
		default:
			s["type"] = []any{"object", "array", "string", "number", "integer", "null"}[g.r.Intn(6)]
		}
	}
	return s
}

func TestModesAgree(t *testing.T) {
	g := schemaGen{rand.New(rand.NewSource(7))}
	limits := []jsonschema.Limits{{MaxLeaves: 32}, {MaxLeaves: 1}}
	n := 3000
	if testing.Short() {
		n = 300
	}
	for i := 0; i < n; i++ {
		schema := g.schema(4)
		c := jsonschema.NewCompiler()
		if err := c.AddResource("http://test/schema.json", schema); err != nil {
			t.Fatal(err)
		}
		notNot := map[string]any{"not": map[string]any{"not": map[string]any{"$ref": "http://test/schema.json"}}}
		if err := c.AddResource("http://test/bool.json", notNot); err != nil {
			t.Fatal(err)
		}
		sch, err := c.Compile("http://test/schema.json")
		if err != nil {
			t.Fatal(err)
		}
		boolSch, err := c.Compile("http://test/bool.json")
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 10; j++ {
			v := g.value(3)
			want := sch.Validate(v) == nil
			got := map[string]bool{
				"not-not":        boolSch.Validate(v) == nil,
				"ValidateMax(1)": sch.ValidateMax(v, 1) == nil,
			}
			if ok, err := sch.ValidBudget(v, jsonschema.NewMeter(1<<40)); err == nil {
				got["ValidBudget"] = ok
			} else {
				t.Fatal(err)
			}
			for _, lim := range limits {
				verr, err := sch.ValidateLimits(v, jsonschema.NewMeter(1<<40), lim)
				if err != nil {
					t.Fatal(err)
				}
				got[fmt.Sprintf("ValidateLimits(%d)", lim.MaxLeaves)] = verr == nil
			}
			for mode, valid := range got {
				if valid != want {
					s, _ := json.Marshal(schema)
					d, _ := json.Marshal(v)
					t.Fatalf("%s: valid=%v, Validate: %v\nschema: %s\ndata: %s", mode, valid, want, s, d)
				}
			}
			if !want {
				verr, err := sch.ValidateLimits(v, jsonschema.NewMeter(1<<40), limits[0])
				if err != nil || verr == nil {
					t.Fatalf("ValidateLimits gave %v, %v", verr, err)
				}
				if list, _ := leaves(verr); len(list) == 0 || len(list) > 32 {
					t.Fatalf("%d leaves: %s", len(list), strings.TrimSpace(verr.Error()))
				}
			}
		}
	}
}
