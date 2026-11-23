package jsonschema_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// TestErrorOutputOfBranches pins the error text and detailed output of failed
// anyOf, oneOf and contains, which build their errors after a boolean pass.
func TestErrorOutputOfBranches(t *testing.T) {
	cases := []struct{ schema, data, text, detailed string }{
		{"{\"anyOf\":[{\"type\":\"string\"},{\"minimum\":10},{\"type\":\"object\"}]}", "5",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '': 'anyOf' failed\n  - at '': got number, want string\n  - at '': minimum: got 5, want 10\n  - at '': got number, want object",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf/0/type\",\"instanceLocation\":\"\",\"error\":\"got number, want string\"},{\"valid\":false,\"keywordLocation\":\"/anyOf/1/minimum\",\"instanceLocation\":\"\",\"error\":\"minimum: got 5, want 10\"},{\"valid\":false,\"keywordLocation\":\"/anyOf/2/type\",\"instanceLocation\":\"\",\"error\":\"got number, want object\"}]}]}"},
		{"{\"oneOf\":[{\"type\":\"string\"},{\"anyOf\":[{\"maximum\":1},{\"multipleOf\":2}]}]}", "3",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '': 'oneOf' failed, none matched\n  - at '': got number, want string\n  - at '': 'anyOf' failed\n    - at '': maximum: got 3, want 1\n    - at '': multipleOf: got 3, want 2",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/oneOf\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/oneOf/0/type\",\"instanceLocation\":\"\",\"error\":\"got number, want string\"},{\"valid\":false,\"keywordLocation\":\"/oneOf/1/anyOf\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/oneOf/1/anyOf/0/maximum\",\"instanceLocation\":\"\",\"error\":\"maximum: got 3, want 1\"},{\"valid\":false,\"keywordLocation\":\"/oneOf/1/anyOf/1/multipleOf\",\"instanceLocation\":\"\",\"error\":\"multipleOf: got 3, want 2\"}]}]}]}"},
		{"{\"contains\":{\"type\":\"string\",\"minLength\":2}}", "[1,\"a\",null]",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '': no items match contains schema\n  - at '/0': got number, want string\n  - at '/1': minLength: got 1, want 2\n  - at '/2': got null, want string",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/contains\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/contains/type\",\"instanceLocation\":\"/0\",\"error\":\"got number, want string\"},{\"valid\":false,\"keywordLocation\":\"/contains/minLength\",\"instanceLocation\":\"/1\",\"error\":\"minLength: got 1, want 2\"},{\"valid\":false,\"keywordLocation\":\"/contains/type\",\"instanceLocation\":\"/2\",\"error\":\"got null, want string\"}]}]}"},
		{"{\"contains\":{\"const\":1},\"minContains\":2}", "[1,2,3]",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '': min 2 items required to match contains schema, but matched 1 items at 0\n  - at '/1': value must be 1\n  - at '/2': value must be 1",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/minContains\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/contains/const\",\"instanceLocation\":\"/1\",\"error\":\"value must be 1\"},{\"valid\":false,\"keywordLocation\":\"/contains/const\",\"instanceLocation\":\"/2\",\"error\":\"value must be 1\"}]}]}"},
		{"{\"items\":{\"anyOf\":[{\"type\":\"string\"},{\"enum\":[1,2]}]}}", "[\"x\",5]",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '/1': 'anyOf' failed\n  - at '/1': got number, want string\n  - at '/1': value must be one of 1, 2",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/items/anyOf\",\"instanceLocation\":\"/1\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/items/anyOf/0/type\",\"instanceLocation\":\"/1\",\"error\":\"got number, want string\"},{\"valid\":false,\"keywordLocation\":\"/items/anyOf/1/enum\",\"instanceLocation\":\"/1\",\"error\":\"value must be one of 1, 2\"}]}]}"},
		{"{\"$defs\":{\"s\":{\"type\":\"string\"}},\"anyOf\":[{\"$ref\":\"#/$defs/s\"},{\"not\":{\"type\":\"number\"}}]}", "1",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '': 'anyOf' failed\n  - at '': got number, want string\n  - at '': 'not' failed",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf/0/$ref/type\",\"AbsoluteKeywordLocation\":\"http://test/schema.json#/$defs/s/type\",\"instanceLocation\":\"\",\"error\":\"got number, want string\"},{\"valid\":false,\"keywordLocation\":\"/anyOf/1\",\"instanceLocation\":\"\",\"error\":\"'not' failed\"}]}]}"},
		{"{\"properties\":{\"a\":{\"oneOf\":[{\"required\":[\"x\"]},{\"required\":[\"y\"]}]}}}", "{\"a\":{}}",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '/a': 'oneOf' failed, none matched\n  - at '/a': missing property 'x'\n  - at '/a': missing property 'y'",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/properties/a/oneOf\",\"instanceLocation\":\"/a\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/properties/a/oneOf/0/required\",\"instanceLocation\":\"/a\",\"error\":\"missing property 'x'\"},{\"valid\":false,\"keywordLocation\":\"/properties/a/oneOf/1/required\",\"instanceLocation\":\"/a\",\"error\":\"missing property 'y'\"}]}]}"},
		{"{\"anyOf\":[{\"contains\":{\"type\":\"string\"}},{\"minItems\":5}]}", "[1,2]",
			"jsonschema validation failed with 'http://test/schema.json#'\n- at '': 'anyOf' failed\n  - at '': no items match contains schema\n    - at '/0': got number, want string\n    - at '/1': got number, want string\n  - at '': minItems: got 2, want 5",
			"{\"valid\":false,\"keywordLocation\":\"\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf/0/contains\",\"instanceLocation\":\"\",\"errors\":[{\"valid\":false,\"keywordLocation\":\"/anyOf/0/contains/type\",\"instanceLocation\":\"/0\",\"error\":\"got number, want string\"},{\"valid\":false,\"keywordLocation\":\"/anyOf/0/contains/type\",\"instanceLocation\":\"/1\",\"error\":\"got number, want string\"}]},{\"valid\":false,\"keywordLocation\":\"/anyOf/1/minItems\",\"instanceLocation\":\"\",\"error\":\"minItems: got 2, want 5\"}]}]}"},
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
		sch, err := comp.Compile("http://test/schema.json")
		if err != nil {
			t.Fatal(err)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(c.data))
		if err != nil {
			t.Fatal(err)
		}
		verr, ok := sch.Validate(v).(*jsonschema.ValidationError)
		if !ok {
			t.Fatalf("%s with %s: no ValidationError", c.schema, c.data)
		}
		if got := verr.Error(); got != c.text {
			t.Errorf("%s with %s:\ngot  %q\nwant %q", c.schema, c.data, got, c.text)
		}
		detailed, err := json.Marshal(verr.DetailedOutput())
		if err != nil {
			t.Fatal(err)
		}
		if got := string(detailed); got != c.detailed {
			t.Errorf("%s with %s:\ngot  %s\nwant %s", c.schema, c.data, got, c.detailed)
		}
	}
}
