package jsonschema

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// costProbe is a schema and a value whose validation costs much more than
// the size of either.
type costProbe struct {
	name, schema string
	value        func() string
}

func joinN(n int, s string) string {
	return strings.TrimSuffix(strings.Repeat(s+",", n), ",")
}

func arrayOf(item string, n int) string { return "[" + joinN(n, item) + "]" }

func keysObject(n int) string {
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"k%06d":0`, i)
	}
	b.WriteString("}")
	return b.String()
}

// requiredList returns the names of keysObject(n) as a JSON array.
func requiredList(n int) string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf(`"k%06d"`, i)
	}
	return "[" + strings.Join(names, ",") + "]"
}

func intsArray(n int) string {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "%d", i)
	}
	b.WriteString("]")
	return b.String()
}

func signArraysText(n, k int) string {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("[")
		for j := 0; j < k; j++ {
			if j > 0 {
				b.WriteString(",")
			}
			if i>>(k-1-j)&1 == 1 {
				b.WriteString("-1")
			} else {
				b.WriteString("1")
			}
		}
		b.WriteString("]")
	}
	b.WriteString("]")
	return b.String()
}

func refChainSchema(n int) string {
	var d []string
	for i := 0; i < n; i++ {
		d = append(d, fmt.Sprintf(`"d%d":{"allOf":[{"$ref":"#/$defs/d%d"},{"$ref":"#/$defs/d%d"}]}`, i, i+1, i+1))
	}
	d = append(d, fmt.Sprintf(`"d%d":{"minimum":0}`, n))
	return `{"$ref":"#/$defs/d0","$defs":{` + strings.Join(d, ",") + `}}`
}

func recordSchema() (string, string) {
	var props, rec []string
	for i := 0; i < 30; i++ {
		k := fmt.Sprintf("field%02d", i)
		switch i % 3 {
		case 0:
			props = append(props, fmt.Sprintf(`"%s":{"type":"string","pattern":"^[A-Za-z0-9 _.-]{0,200}$","maxLength":200}`, k))
			rec = append(rec, fmt.Sprintf(`"%s":"%s"`, k, strings.Repeat("x", 120)))
		case 1:
			props = append(props, fmt.Sprintf(`"%s":{"type":"integer","minimum":0}`, k))
			rec = append(rec, fmt.Sprintf(`"%s":%d`, k, 123456))
		default:
			props = append(props, fmt.Sprintf(`"%s":{"enum":["a","b","c","d"]}`, k))
			rec = append(rec, fmt.Sprintf(`"%s":"c"`, k))
		}
	}
	return `{"type":"object","properties":{` + strings.Join(props, ",") + `},"required":["field00","field01"],"additionalProperties":false}`,
		"{" + strings.Join(rec, ",") + "}"
}

// stringsOf returns a JSON array of 64 strings of 16 KiB, each prefix followed
// by unit repeated.
func stringsOf(prefix, unit string) func() string {
	return func() string {
		s := prefix + strings.Repeat(unit, (16<<10-len(prefix))/len(unit))
		return arrayOf(`"`+s+`"`, 64)
	}
}

// formatProbes returns a probe per built-in string format, each on strings
// that the format's check splits or parses in many parts.
func formatProbes() []costProbe {
	units := []struct{ format, prefix, unit string }{
		{"json-pointer", "", "/"},
		{"relative-json-pointer", "0", "/"},
		{"uuid", "", "a"},
		{"duration", "P", "1"},
		{"period", "", "1"},
		{"ipv4", "", "."},
		{"ipv6", "", ":"},
		{"hostname", "", "a."},
		{"email", "a@", "a."},
		{"date", "", "1"},
		{"time", "", "1"},
		{"date-time", "", "1"},
		{"uri", "http://a/", "a/"},
		{"iri", "http://a/", "a/"},
		{"uri-reference", "", "a/"},
		{"iri-reference", "", "a/"},
		{"uri-template", "", "{a}"},
		{"semver", "1.0.0-", "a."},
	}
	var probes []costProbe
	for _, u := range units {
		probes = append(probes, costProbe{"format-" + u.format, `{"items":{"format":"` + u.format + `"}}`, stringsOf(u.prefix, u.unit)})
	}
	return probes
}

// patternOf returns a pattern of at most 512 bytes: prefix, unit repeated,
// suffix and tail.
func patternOf(prefix, unit, suffix, tail string) string {
	n := (512 - len(prefix) - len(suffix) - len(tail)) / len(unit)
	return prefix + strings.Repeat(unit, n) + suffix + tail
}

// nestedPattern returns a pattern of at most 512 bytes: prefix, then open
// nested in itself as often as it fits, then tail.
func nestedPattern(prefix, open, tail string) string {
	n := (512 - len(prefix) - len(tail)) / (len(open) + 1)
	return prefix + strings.Repeat(open, n) + strings.Repeat(")", n) + tail
}

// patternsOf returns 64 KiB of distinct patterns of patternOf, as JSON strings.
func patternsOf(prefix, unit, suffix string) []string {
	return quotedPatterns(func(tail string) string { return patternOf(prefix, unit, suffix, tail) })
}

// quotedPatterns returns 64 KiB of distinct patterns of build, as JSON strings.
func quotedPatterns(build func(tail string) string) []string {
	var quoted []string
	size := 0
	for i := 0; ; i++ {
		q := strconv.Quote(build(fmt.Sprintf("%03d", i)))
		if size+len(q)+16 > 64<<10 {
			return quoted
		}
		size += len(q) + 16
		quoted = append(quoted, q)
	}
}

// regexProbes returns probes of values of the format regex that cost the most
// to compile, 64 KiB of patterns each.
func regexProbes() []costProbe {
	families := []struct {
		name  string
		build func(tail string) string
	}{
		{"fold", func(tail string) string { return patternOf("(?i)[", "B-\U0001E942", "]", tail) }},
		{"unicode", func(tail string) string { return patternOf("[", `\pC\pL`, "]", tail) }},
		{"repeat", func(tail string) string { return patternOf("(?:", "()*", "){1000}", tail) }},
		{"hoist", func(tail string) string { return nestedPattern("", "(?:a.", tail) }},
		{"nested-literal", func(tail string) string { return nestedPattern("a", "(?:b", tail) }},
		{"namedclass", func(tail string) string { return patternOf("[", "[:a", "]", tail) }},
		{"factor", func(tail string) string { return patternOf("", "[ab]", "x|[ab][ab][ab]y", tail) }},
	}
	var probes []costProbe
	for _, f := range families {
		value := "[" + strings.Join(quotedPatterns(f.build), ",") + "]"
		probes = append(probes, costProbe{"regex-" + f.name + "-64k", `{"items":{"format":"regex"}}`, func() string { return value }})
	}
	return probes
}

// worstPatternSchemas returns schemas of 64 KiB of patterns that cost the
// most to compile.
func worstPatternSchemas() map[string]string {
	schemas := map[string]string{}
	for _, f := range []struct{ name, prefix, unit, suffix string }{
		{"fold", "(?i)[", "B-\U0001E942", "]"},
		{"unicode", "[", `\pC\pL`, "]"},
		{"repeat", "(?:", "()*", "){29}"},
	} {
		var items []string
		for _, q := range patternsOf(f.prefix, f.unit, f.suffix) {
			items = append(items, `{"pattern":`+q+`}`)
		}
		schemas["schema-"+f.name+"-64k"] = `{"allOf":[` + strings.Join(items, ",") + `]}`
	}
	recS, _ := recordSchema()
	schemas["schema-records"] = recS
	return schemas
}

func costProbes() []costProbe {
	const MiB = 1 << 20
	zeros := func() string { return arrayOf("0", MiB/2) }
	aaa := func() string { return `"` + strings.Repeat("a", MiB-2) + `"` }
	inner := `{"allOf":[` + joinN(64, `true`) + `]}`
	recS, recV := recordSchema()
	records := func() string { return arrayOf(recV, MiB/(len(recV)+1)) }
	leaf := `{"properties":{"zz":{}}}`
	ref := `{"$ref":"#/$defs/d"}`
	var pats []string
	for i := 0; i < 16; i++ {
		pats = append(pats, fmt.Sprintf(`"^(k|x)[0-9]*%d$":{"minimum":0}`, i))
	}
	big := strings.Repeat("7", 990) + "e-999"
	cycle := `{"$ref":"#/$defs/d","$defs":{"d":{"items":{"$ref":"#/$defs/d"},"anyOf":[{"$ref":"#/$defs/c"},true]},` +
		`"c":{"allOf":[{"$ref":"#/$defs/c"}]}}}`
	return append(append(formatProbes(), regexProbes()...), []costProbe{
		{"uniq-sign-8000", `{"uniqueItems":true}`, func() string { return signArraysText(8000, 16) }},
		{"uniq-ints-100k", `{"uniqueItems":true}`, func() string { return intsArray(100000) }},
		{"uneval-50k", `{"unevaluatedProperties":true,"allOf":[` + joinN(63, inner) + `]}`, func() string { return keysObject(50000) }},
		{"uneval-props-50k", `{"unevaluatedProperties":false,"allOf":[` + joinN(63, `{"properties":{"k1":true}}`) + `]}`,
			func() string { return keysObject(50000) }},
		{"enum256-512k", `{"items":{"enum":[` + joinN(255, "1.5") + `,0]}}`, zeros},
		{"const-num-512k", `{"items":{"const":0}}`, zeros},
		{"anyof64-512k", `{"items":{"anyOf":[` + joinN(64, `{"type":"string"}`) + `]}}`, zeros},
		{"anyof64-valid-512k", `{"items":{"anyOf":[` + joinN(63, `{"type":"string"}`) + `,{"type":"number"}]}}`, zeros},
		{"oneof64-valid-512k", `{"items":{"oneOf":[` + joinN(63, `{"type":"string"}`) + `,{"type":"number"}]}}`, zeros},
		{"allof64min-512k", `{"items":{"allOf":[` + joinN(64, `{"minimum":0}`) + `]}}`, zeros},
		{"pattern32-1m", `{"allOf":[` + joinN(32, `{"pattern":"^(a|b|ab|ba)*[a-z]{1,8}c$"}`) + `]}`, func() string { return aaa()[:MiB-1] + `c"` }},
		{"pattern1-1m", `{"pattern":"^(a|b|ab|ba)*[a-z]{1,8}c$"}`, aaa},
		{"records-1m", `{"type":"array","items":` + recS + `}`, records},
		{"records-uneval-1m", `{"type":"array","items":{"allOf":[` + recS + `],"unevaluatedProperties":false}}`, records},
		{"bigexp-min-100k", `{"items":{"minimum":0}}`, func() string { return arrayOf("1e999999", 100000) }},
		{"bigexp-mult-175k", `{"items":{"multipleOf":0.01}}`, func() string { return arrayOf("1e999", MiB/6) }},
		{"bignum-int-1000", `{"items":{"type":"integer"}}`, func() string { return arrayOf(big, 1000) }},
		{"bignum-enum-1000", `{"items":{"enum":[` + joinN(255, "1.5") + `,2]}}`, func() string { return arrayOf(big, 1000) }},
		{"refexp-24", refChainSchema(24), func() string { return "0" }},
		{"objloop-130k", `{"$defs":{"d":{"allOf":[` + joinN(64, leaf) + `]}},"allOf":[` + joinN(64, ref) + `]}`, func() string { return keysObject(130000) }},
		{"patternprops-60k", `{"patternProperties":{` + strings.Join(pats, ",") + `}}`, func() string { return keysObject(60000) }},
		{"required-1k-x-64", `{"allOf":[` + joinN(64, `{"required":`+requiredList(1000)+`}`) + `]}`,
			func() string { return keysObject(1000) }},
		{"const-big-200", `{"items":{"const":` + arrayOf("1", 2000) + `}}`, func() string { return arrayOf(arrayOf("1", 2000), 200) }},
		{"contains-anyof64-30k", `{"contains":{"anyOf":[` + joinN(64, `{"type":"string"}`) + `]}}`, func() string { return arrayOf("0", 30000) }},
		// every level fails contains, so the detailed pass builds errors for
		// all levels below
		{"nested-contains-3000", `{"items":{"$ref":"#"},"contains":{"type":"string"}}`,
			func() string { return strings.Repeat("[", 3000) + joinN(30000, "0") + strings.Repeat("]", 3000) }},
		// a location slice that is full at this depth would be copied once per item
		{"deep-items-200k", `{"items":{"$ref":"#"}}`,
			func() string { return strings.Repeat("[", 8705) + joinN(200000, "0") + strings.Repeat("]", 8705) }},
		// anchored patterns of Unicode classes, which the copy runs on the
		// backtracker or the NFA instead of a one-pass matcher
		{"pattern-pL990-1000", `{"items":{"pattern":"^\\pL{990}"}}`, func() string { return arrayOf(`"`+strings.Repeat("a", 1000)+`"`, 1000) }},
		{"pattern-pL0-400-1000", `{"items":{"pattern":"^\\pL{0,400}1$"}}`, func() string { return arrayOf(`"`+strings.Repeat("a", 400)+`1"`, 1000) }},
		{"pattern-i18n-16k", `{"items":{"pattern":"^[\\pL\\pN ._-]{1,64}$"}}`, func() string { return arrayOf(`"`+strings.Repeat("a", 64)+`"`, 16000) }},
		// a class of thousands of ranges, which a match searches per rune
		{"pattern-bigclass-1m", `{"pattern":"^[\\pL\\pN\\pM\\pS\\pP]*$"}`, func() string { return `"` + strings.Repeat("ж", MiB/2-1) + `"` }},
		{"propertynames-130k", `{"propertyNames":{"maxLength":20}}`, func() string { return keysObject(130000) }},
		// every item fails c with a $ref cycle, and anyOf passes on true
		{"refcycle-100k", cycle, func() string { return strings.Repeat("[", 100) + joinN(100000, "0") + strings.Repeat("]", 100) }},
		{"content-base64-1m", `{"items":{"contentEncoding":"base64"}}`, stringsOf("", "QUFB")},
		{"content-json-1m", `{"items":{"contentMediaType":"application/json"}}`, stringsOf("[0", ",0")},
	}...)
}

// compileProbe compiles the schema of p as draft 2020-12, with format and
// content assertions on, so that the probes of formats and content measure
// their checks.
func compileProbe(t *testing.T, p costProbe) *Schema {
	t.Helper()
	doc, err := UnmarshalJSON(strings.NewReader(p.schema))
	if err != nil {
		t.Fatal(err)
	}
	c := NewCompiler()
	c.DefaultDraft(Draft2020)
	c.AssertFormat()
	c.AssertContent()
	if err := c.AddResource("http://probe/s.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("http://probe/s.json")
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// spentOn returns the steps that validating v against sch charges, in
// boolean or in detailed mode without an error limit.
func spentOn(t *testing.T, sch *Schema, v any, detailed bool) int64 {
	t.Helper()
	meter := steps.New(1 << 60)
	opts := runOpts{boolResult: !detailed, meter: meter}
	if !meter.Run(func() { _ = sch.validate(v, nil, nil, nil, false, nil, opts) }) {
		t.Fatal("budget of 2^60 steps ran out")
	}
	return meter.Spent()
}

// TestStepsPerUnit checks the costs of the FORK.md table that make up most of
// the work they are charged for: doubling the work adds at least the
// documented steps per unit, so that such a cost that is lowered or lost makes
// the test fail.
func TestStepsPerUnit(t *testing.T) {
	const n = 1000
	str := func(unit string) func(int) string {
		return func(k int) string { return `"` + strings.Repeat(unit, k) + `"` }
	}
	names := func(k int) string { return requiredList(k) }
	cases := []struct {
		name     string
		schema   func(k int) string
		value    func(k int) string
		detailed bool
		perUnit  int64
	}{
		{"object member", func(int) string { return `{"properties":{"x":{}}}` }, keysObject, false, 2},
		// each entry costs 1 and its match at least 1
		{"patternProperties entry", func(int) string { return `{"patternProperties":{"^v":{},"^w":{},"^y":{},"^z":{}}}` }, keysObject, false, 2 + 4 + 4},
		// the name, and the member of the value
		{"required name", func(k int) string { return `{"required":` + names(k) + `}` }, keysObject, false, 1 + 2},
		// hashing the item, its value and its number
		{"uniqueItems item", func(int) string { return `{"uniqueItems":true}` }, intsArray, false, 8 + 1 + 1},
		{"const per 64 bytes", func(k int) string { return `{"const":` + str(strings.Repeat("a", 64))(k) + `}` }, str(strings.Repeat("a", 64)), false, 1},
		{"multipleOf per 18 digits", func(int) string { return `{"multipleOf":0.01}` }, func(k int) string { return strings.Repeat("123456789012345678", k) }, false, 4},
		{"string length per 64 bytes", func(int) string { return `{"maxLength":1000000000}` }, str(strings.Repeat("a", 64)), false, 1},
		{"format per byte", func(int) string { return `{"format":"json-pointer"}` }, str("/"), false, 1},
		// reading it, and compiling it in internal/regexp/syntax
		{"format regex per byte", func(int) string { return `{"format":"regex"}` }, str("a"), false, 1 + 17},
		{"content encoding per byte", func(int) string { return `{"contentEncoding":"base64"}` }, str("QUFB"), false, 4},
		{"content media type per byte", func(int) string { return `{"contentMediaType":"application/json"}` }, str("0 "), false, 16},
		// the member in two loops, the validation it starts, and its visit
		{"propertyNames validation", func(int) string { return `{"propertyNames":{}}` }, keysObject, false, 2 + 2 + 16 + 8},
		// the visit of the item, its error, and the error's location
		{"error in detailed mode", func(int) string { return `{"items":{"type":"string"}}` }, func(k int) string { return arrayOf("0", k) }, true, 8 + 8 + 1 + 1},
	}
	for _, c := range cases {
		spent := func(k int) int64 {
			v, err := UnmarshalJSON(strings.NewReader(c.value(k)))
			if err != nil {
				t.Fatal(err)
			}
			return spentOn(t, compileProbe(t, costProbe{c.name, c.schema(k), nil}), v, c.detailed)
		}
		got := spent(2*n) - spent(n)
		t.Logf("%s: %.2f steps per unit", c.name, float64(got)/n)
		if got < n*c.perUnit {
			t.Errorf("%s: %d more steps for %d more units, want at least %d per unit", c.name, got, n, c.perUnit)
		}
	}
	// a chain of $ref that ends in a cycle costs 8 per scope of the chain
	// more than the same chain ending in false
	chain := func(last string) string {
		var d []string
		for i := 0; i < 10; i++ {
			d = append(d, fmt.Sprintf(`"c%d":{"allOf":[{"$ref":"#/$defs/c%d"}]}`, i, i+1))
		}
		return `{"items":{"$ref":"#/$defs/c0"},"$defs":{` + strings.Join(append(d, `"c10":`+last), ",") + `}}`
	}
	items := arrayOf("0", n)
	v, err := UnmarshalJSON(strings.NewReader(items))
	if err != nil {
		t.Fatal(err)
	}
	cycle := spentOn(t, compileProbe(t, costProbe{"cycle", chain(`{"allOf":[{"$ref":"#/$defs/c0"}]}`), nil}), v, true)
	noCycle := spentOn(t, compileProbe(t, costProbe{"no cycle", chain(`{"allOf":[false]}`), nil}), v, true)
	if got := cycle - noCycle; got < n*20*8 {
		t.Errorf("$ref cycle: %d more steps than a chain ending in false for %d items, want at least %d per item", got, n, 20*8)
	}
}

// TestBudgetStopsAtOnce checks that an exhausted budget is overrun by one
// charge at most, and that each probe is still charged at least
// minProbeSteps.
func TestBudgetStopsAtOnce(t *testing.T) {
	// the largest single charge of the probes checks the media type of a
	// 16 KiB string, 8 steps per byte
	const maxCharge = 8<<14 + 1
	for _, p := range costProbes() {
		v, err := UnmarshalJSON(strings.NewReader(p.value()))
		if err != nil {
			t.Fatal(err)
		}
		sch := compileProbe(t, p)
		for _, budget := range []int64{1000, 100000} {
			for _, err := range []error{
				func() error { _, err := sch.ValidBudget(v, NewMeter(budget)); return err }(),
				func() error { _, err := sch.ValidateLimits(v, NewMeter(budget), Limits{MaxLeaves: 32}); return err }(),
			} {
				be, ok := err.(*BudgetError)
				if !ok {
					// a cheap probe ends within the budget
					continue
				}
				if be.Spent-be.Budget > maxCharge {
					t.Errorf("%s: spent %d of %d", p.name, be.Spent, be.Budget)
				}
			}
		}
		// a charge that is lost makes the probe fit in fewer steps
		if min, ok := minProbeSteps[p.name]; ok {
			if _, err := sch.ValidBudget(v, NewMeter(min)); !errors.As(err, new(*BudgetError)) {
				t.Errorf("%s: fits in %d steps; update minProbeSteps if a cost changed on purpose", p.name, min)
			}
		}
	}
}

// minProbeSteps is about half of the steps ValidBudget charges for each probe,
// capped at 4M to keep the test fast.
var minProbeSteps = map[string]int64{
	"uniq-sign-8000":       164000,
	"uniq-ints-100k":       500000,
	"uneval-50k":           3400000,
	"uneval-props-50k":     3200000,
	"enum256-512k":         3900000,
	"const-num-512k":       3400000,
	"anyof64-valid-512k":   4000000,
	"oneof64-valid-512k":   4000000,
	"allof64min-512k":      4000000,
	"pattern32-1m":         4000000,
	"pattern1-1m":          4000000,
	"records-1m":           900000,
	"records-uneval-1m":    900000,
	"bigexp-min-100k":      550000,
	"bigexp-mult-175k":     1900000,
	"refexp-24":            4000000,
	"objloop-130k":         4000000,
	"patternprops-60k":     4000000,
	"required-1k-x-64":     97000,
	"const-big-200":        800000,
	"contains-anyof64-30k": 4000000,
	"anyof64-512k":         330,
	"nested-contains-3000": 449000,

	"format-json-pointer":          524000,
	"format-relative-json-pointer": 524000,
	"format-uuid":                  8000,
	"format-duration":              8000,
	"format-period":                8000,
	"format-ipv4":                  8000,
	"format-ipv6":                  8000,
	"format-hostname":              8000,
	"format-email":                 8000,
	"format-date":                  8000,
	"format-time":                  8000,
	"format-date-time":             8000,
	"format-uri":                   524000,
	"format-iri":                   524000,
	"format-uri-reference":         524000,
	"format-iri-reference":         524000,
	"format-uri-template":          524000,
	"format-semver":                8000,
	"deep-items-200k":              1980000,
	"pattern-pL990-1000":           1490000,
	"pattern-pL0-400-1000":         1010000,
	"pattern-i18n-16k":             1160000,
	"propertynames-130k":           1880000,
	"refcycle-100k":                3650000,
	"content-base64-1m":            524000,
	"content-json-1m":              65000,
	"regex-fold-64k":               4000000,
	"regex-unicode-64k":            4000000,
	"regex-repeat-64k":             4000000,
	"regex-hoist-64k":              1750000,
	"regex-nested-literal-64k":     650000,
	"regex-namedclass-64k":         830000,
	"regex-factor-64k":             610000,
	"pattern-bigclass-1m":          1310000,
}

// TestStepCost prints, for every probe, the time per charged step in both
// modes and the time to the verdict or to an exhausted budget of 64M steps.
// It runs only with JSONSCHEMA_STEP_COST=1, because it takes about a minute.
func TestStepCost(t *testing.T) {
	if os.Getenv("JSONSCHEMA_STEP_COST") == "" {
		t.Skip("set JSONSCHEMA_STEP_COST=1 to measure")
	}
	const budget = 64 << 20
	run := func(sch *Schema, v any, budget int64, detailed bool) (spent int64, exhausted bool, d time.Duration) {
		meter := steps.New(budget)
		start := time.Now()
		opts := runOpts{boolResult: true, meter: meter}
		if detailed {
			opts = runOpts{meter: meter, limit: &errorLimit{maxLeaves: 32}}
		}
		ok := meter.Run(func() { _ = sch.validate(v, nil, nil, nil, false, nil, opts) })
		return meter.Spent(), !ok, time.Since(start)
	}
	worst := 0.0
	fmt.Printf("%-22s %8s | %12s %9s | %12s %9s | %10s %10s\n", "probe", "bytes",
		"bool steps", "ns/step", "detail steps", "ns/step", "64M bool", "64M detail")
	for _, p := range costProbes() {
		value := p.value()
		v, err := UnmarshalJSON(strings.NewReader(value))
		if err != nil {
			t.Fatal(err)
		}
		sch := compileProbe(t, p)
		// a budget of 4G steps lets every probe finish, so that steps and time
		// cover the whole run
		var row [2]float64
		var spentRow [2]int64
		for i, detailed := range []bool{false, true} {
			spent, _, d := run(sch, v, 4<<30, detailed)
			spentRow[i] = spent
			row[i] = float64(d.Nanoseconds()) / float64(max(spent, 1))
			// a run of fewer steps measures the fixed cost of a call, not the
			// cost of a step
			if spent >= 1<<20 {
				worst = max(worst, row[i])
			}
		}
		_, exB, dB := run(sch, v, budget, false)
		_, exD, dD := run(sch, v, budget, true)
		mark := func(ex bool) string {
			if ex {
				return "*"
			}
			return ""
		}
		fmt.Printf("%-22s %8d | %12d %9.2f | %12d %9.2f | %9.0fms%s %9.0fms%s\n", p.name, len(value),
			spentRow[0], row[0], spentRow[1], row[1], float64(dB.Microseconds())/1000, mark(exB), float64(dD.Microseconds())/1000, mark(exD))
	}

	// compiling schemas as a service does, with its pattern limits
	compile := func(schema string, budget int64) (spent int64, stop string, d time.Duration) {
		doc, err := UnmarshalJSON(strings.NewReader(schema))
		if err != nil {
			t.Fatal(err)
		}
		c := NewCompiler()
		c.DefaultDraft(Draft2020)
		c.UsePatternLimits(PatternLimits{MaxInst: 1 << 16, MaxRunes: 1 << 20, MaxSchemaBytes: 4 << 20})
		if err := c.AddResource("http://probe/s.json", doc); err != nil {
			t.Fatal(err)
		}
		m := NewMeter(budget)
		start := time.Now()
		_, err = c.CompileBudget("http://probe/s.json", m)
		d = time.Since(start)
		switch {
		case errors.As(err, new(*BudgetError)):
			stop = "*"
		case errors.As(err, new(*PatternLimitError)):
			stop = "L"
		case err != nil:
			t.Fatalf("%v", err)
		}
		return m.Spent(), stop, d
	}
	fmt.Printf("%-22s %8s | %12s %9s | %10s\n", "CompileBudget", "bytes", "steps", "ns/step", "64M")
	schemas := worstPatternSchemas()
	var names []string
	for name := range schemas {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		spent, stop, d := compile(schemas[name], 4<<30)
		perStep := float64(d.Nanoseconds()) / float64(max(spent, 1))
		if spent >= 1<<20 {
			worst = max(worst, perStep)
		}
		_, stop64, d64 := compile(schemas[name], budget)
		fmt.Printf("%-22s %8d | %12d %9.2f%s | %9.0fms%s\n", name, len(schemas[name]), spent, perStep, stop,
			float64(d64.Microseconds())/1000, stop64)
	}
	fmt.Printf("k (worst ns per step over runs of 1M steps or more) = %.2f; * = budget of 64M steps exhausted; "+
		"L = pattern limits reached\n", worst)
}
