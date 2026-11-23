package jsonschema_test

import (
	"encoding/json"
	"os"
	"path"
	"regexp"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestStdRegexpSameVerdicts(t *testing.T) {
	stdEngine := func(s string) (jsonschema.Regexp, error) { return regexp.Compile(s) }
	dir := "./testdata/JSON-Schema-Test-Suite/tests/draft2020-12"
	files := []string{"pattern.json", "patternProperties.json", "optional/ecmascript-regex.json", "optional/format/regex.json"}
	for _, file := range files {
		f, err := os.Open(path.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		var groups []struct {
			Schema any
			Tests  []struct{ Data any }
		}
		dec := json.NewDecoder(f)
		dec.UseNumber()
		err = dec.Decode(&groups)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			var schemas [2]*jsonschema.Schema
			for i, engine := range []jsonschema.RegexpEngine{nil, stdEngine} {
				c := jsonschema.NewCompiler()
				c.AssertFormat()
				c.UseRegexpEngine(engine)
				if err := c.AddResource("http://test/schema.json", g.Schema); err != nil {
					t.Fatal(err)
				}
				// a pattern that neither engine compiles fails both compiles alike
				schemas[i], _ = c.Compile("http://test/schema.json")
			}
			if (schemas[0] == nil) != (schemas[1] == nil) {
				t.Errorf("%s: %v compiles with one engine only", file, g.Schema)
			}
			if schemas[0] == nil || schemas[1] == nil {
				continue
			}
			for _, test := range g.Tests {
				got, want := schemas[0].Validate(test.Data) == nil, schemas[1].Validate(test.Data) == nil
				if got != want {
					t.Errorf("%s: %v: valid=%v, standard regexp: %v", file, test.Data, got, want)
				}
			}
		}
	}
}
