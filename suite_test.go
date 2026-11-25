package jsonschema_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// corePatternLimits are the limits of the service that vendors this fork.
var corePatternLimits = jsonschema.PatternLimits{MaxInst: 1 << 16, MaxRunes: 1 << 20, MaxSchemaBytes: 4 << 20}

var skip = []string{
	"ecmascript-regex.json",
	"zeroTerminatedFloats.json",
	"idn-email.json", "idn-hostname.json",
}

func testFile(t *testing.T, suite, fpath string, draft *jsonschema.Draft) {
	optional := strings.Contains(fpath, "/optional/")
	fpath = path.Join(suite, "tests", fpath)
	t.Log("FILE:", fpath)
	file, err := os.Open(fpath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	url := "http://testsuites.com/schema.json"
	var groups []struct {
		Description string
		Schema      any
		Tests       []struct {
			Description string
			Data        any
			Valid       bool
			Errors      []string
		}
	}
	dec := json.NewDecoder(file)
	dec.UseNumber()
	if err := dec.Decode(&groups); err != nil {
		t.Fatal(err)
	}

	for _, group := range groups {
		t.Log(group.Description)

		newCompiler := func() *jsonschema.Compiler {
			c := jsonschema.NewCompiler()
			c.DefaultDraft(draft)
			if optional {
				c.AssertFormat()
				c.AssertContent()
			}
			c.UseLoader(jsonschema.SchemeURLLoader{
				"file": jsonschema.FileLoader{},
				"http": suiteRemotes(suite),
			})
			if err := c.AddResource(url, group.Schema); err != nil {
				t.Fatalf("add resource failed: %v", err)
			}
			return c
		}
		c := newCompiler()
		sch, err := c.Compile(url)
		if err != nil {
			t.Fatalf("schema compilation failed: %v", err)
		}
		// as a service compiles an untrusted schema: pattern limits and one
		// meter for the schema
		coreC := newCompiler()
		coreC.UsePatternLimits(corePatternLimits)
		coreSch, err := coreC.CompileBudget(url, jsonschema.NewMeter(128<<20))
		if err != nil {
			t.Fatalf("schema compilation under limits failed: %v", err)
		}
		// not-not runs the schema in boolean mode, where keyword checks build
		// no errors
		boolURL := "http://testsuites.com/bool.json"
		if err := c.AddResource(boolURL, map[string]any{"not": map[string]any{"not": map[string]any{"$ref": url}}}); err != nil {
			t.Fatalf("add resource failed: %v", err)
		}
		boolSch, err := c.Compile(boolURL)
		if err != nil {
			t.Fatalf("schema compilation failed: %v", err)
		}
		for _, test := range group.Tests {
			t.Logf("    %s", test.Description)
			err := sch.Validate(test.Data)
			if err != nil {
				for _, line := range strings.Split(fmt.Sprintf("%v", err), "\n") {
					t.Logf("        %s", line)
				}
				for _, line := range strings.Split(fmt.Sprintf("%#v", err), "\n") {
					t.Logf("        %s", line)
				}
				if verr, ok := err.(*jsonschema.ValidationError); ok {
					detailed, err := json.MarshalIndent(verr.DetailedOutput(), "", "    ")
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("detailed: %s", string(detailed))
					basic, err := json.MarshalIndent(verr.BasicOutput(), "", "    ")
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("basic: %s", string(basic))
				}
			}
			if got := err == nil; got != test.Valid {
				t.Errorf("        valid: got %v, want %v", got, test.Valid)
				gsch, _ := json.Marshal(group.Schema)
				t.Log("schema:", string(gsch))
				data, _ := json.Marshal(test.Data)
				t.Log("data:", string(data))
				t.FailNow()
			}
			if got := boolSch.Validate(test.Data) == nil; got != test.Valid {
				t.Fatalf("        boolean mode: valid: got %v, want %v", got, test.Valid)
			}
			if got, err := sch.ValidBudget(test.Data, jsonschema.NewMeter(1<<40)); err != nil || got != test.Valid {
				t.Fatalf("        ValidBudget: valid: got %v, %v, want %v", got, err, test.Valid)
			}
			for _, lim := range []jsonschema.Limits{{MaxLeaves: 32}, {MaxLeaves: 1}} {
				verr, err := sch.ValidateLimits(test.Data, jsonschema.NewMeter(1<<40), lim)
				if err != nil {
					t.Fatalf("        ValidateLimits(%+v): %v", lim, err)
				}
				if got := verr == nil; got != test.Valid {
					t.Fatalf("        ValidateLimits(%+v): valid: got %v, want %v", lim, got, test.Valid)
				}
			}
			// one meter for both passes of a value
			m := jsonschema.NewMeter(128 << 20)
			if got, err := coreSch.ValidBudget(test.Data, m); err != nil || got != test.Valid {
				t.Fatalf("        under limits, ValidBudget: valid: got %v, %v, want %v", got, err, test.Valid)
			}
			if verr, err := coreSch.ValidateLimits(test.Data, m, jsonschema.Limits{MaxLeaves: 32}); err != nil || (verr == nil) != test.Valid {
				t.Fatalf("        under limits, ValidateLimits: got %v, %v, want valid %v", verr, err, test.Valid)
			}
			for _, maxErrors := range []int{1, 2, 3, 10} {
				if got := sch.ValidateMax(test.Data, maxErrors) == nil; got != test.Valid {
					t.Fatalf("        ValidateMax(%d): valid: got %v, want %v", maxErrors, got, test.Valid)
				}
			}
			if err != nil && !test.Valid && len(test.Errors) > 0 {
				got := fmt.Sprintf("%#v", err)
				for _, want := range test.Errors {
					if !strings.Contains(got, want) {
						t.Errorf(" got %s", got)
						t.Fatalf("want %s", want)
					}
				}
			}
		}
	}
}

func testDir(t *testing.T, suite, dpath string, draft *jsonschema.Draft) {
	dir := path.Join(suite, "tests", dpath)
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatal(err)
	}
	ee, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ee {
		if e.IsDir() {
			testDir(t, suite, path.Join(dpath, e.Name()), draft)
			continue
		}
		if path.Ext(e.Name()) != ".json" {
			continue
		}
		if slices.Contains(skip, e.Name()) {
			continue
		}
		testFile(t, suite, path.Join(dpath, e.Name()), draft)
	}
}

func testSuite(t *testing.T, suite string) {
	if _, err := os.Stat(path.Join(suite, "tests")); err != nil {
		if os.IsNotExist(err) && testing.Short() {
			t.Skipf("%s is missing", suite)
		}
		t.Fatalf("%v; run git submodule update --init", err)
	}
	testDir(t, suite, "draft4", jsonschema.Draft4)
	testDir(t, suite, "draft6", jsonschema.Draft6)
	testDir(t, suite, "draft7", jsonschema.Draft7)
	testDir(t, suite, "draft2019-09", jsonschema.Draft2019)
	testDir(t, suite, "draft2020-12", jsonschema.Draft2020)
}

func TestSuites(t *testing.T) {
	testSuite(t, "./testdata/JSON-Schema-Test-Suite")
	testSuite(t, "./testdata/Extra-Test-Suite")
}

// --

type suiteRemotes string

func (rl suiteRemotes) Load(url string) (any, error) {
	if rem, ok := strings.CutPrefix(url, "http://localhost:1234/"); ok {
		f, err := os.Open(path.Join(string(rl), "remotes", rem))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return jsonschema.UnmarshalJSON(f)
	}
	return nil, errors.New("no internet")
}
