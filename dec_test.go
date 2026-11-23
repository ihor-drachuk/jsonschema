package jsonschema

import (
	"encoding/json"
	"fmt"
	"hash/maphash"
	"math/big"
	"math/rand"
	"runtime"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

func randNumText(r *rand.Rand) string {
	var sb strings.Builder
	if r.Intn(2) == 0 {
		sb.WriteString("-")
	}
	switch r.Intn(4) {
	case 0:
		sb.WriteString(strings.Repeat("0", 1+r.Intn(2)))
	case 1:
		sb.WriteString(fmt.Sprint(r.Intn(10)))
	default:
		sb.WriteString(fmt.Sprint(r.Intn(100000)))
	}
	if r.Intn(2) == 0 {
		sb.WriteString("." + fmt.Sprintf("%0*d", 1+r.Intn(5), r.Intn(10000)))
		if r.Intn(4) == 0 {
			sb.WriteString(strings.Repeat("0", r.Intn(3)))
		}
	}
	if r.Intn(2) == 0 {
		e := []string{"e", "E", "e+", "e-", "E-"}[r.Intn(5)]
		sb.WriteString(fmt.Sprintf("%s%0*d", e, 1+r.Intn(2), r.Intn(25)))
	}
	return sb.String()
}

func ratOf(t *testing.T, s string) *big.Rat {
	t.Helper()
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		t.Fatalf("big.Rat rejects %q", s)
	}
	return r
}

func numOf(t *testing.T, s string) number {
	t.Helper()
	x, ok := parseNumber(json.Number(s))
	if !ok {
		t.Fatalf("parseNumber rejects %q", s)
	}
	return x
}

func hashOf(seed maphash.Seed, x number) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	x.writeHash(&h)
	return h.Sum64()
}

// TestNumberAgainstRat compares rat, cmp, isInt, the hash and multipleOf of
// numbers in decimal form with big.Rat.
func TestNumberAgainstRat(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	seed := maphash.MakeSeed()
	divisors := []string{"1", "2", "0.5", "0.01", "3", "1.5", "0.0001", "7e-3", "25", "1e3", "0.3", "-2", "1/3"}
	for i := 0; i < 300000; i++ {
		a, b := randNumText(r), randNumText(r)
		xa, xb := numOf(t, a), numOf(t, b)
		ra, rb := ratOf(t, a), ratOf(t, b)
		if xa.r != nil || xb.r != nil {
			t.Fatalf("%q or %q took big.Rat path", a, b)
		}
		if xa.rat().Cmp(ra) != 0 {
			t.Fatalf("rat(%s)=%v want %v", a, xa.rat(), ra)
		}
		if got, want := xa.cmp(xb), ra.Cmp(rb); got != want {
			t.Fatalf("cmp(%s,%s)=%d want %d", a, b, got, want)
		}
		if xa.isInt() != ra.IsInt() {
			t.Fatalf("isInt(%s)=%v", a, xa.isInt())
		}
		if (hashOf(seed, xa) == hashOf(seed, xb)) != (ra.Cmp(rb) == 0) {
			t.Fatalf("hash(%s) vs hash(%s)", a, b)
		}
		q := ratOf(t, divisors[r.Intn(len(divisors))])
		if got, want := xa.multipleOf(q), new(big.Rat).Quo(ra, q).IsInt(); got != want {
			t.Fatalf("multipleOf(%s, %s)=%v want %v", a, q.RatString(), got, want)
		}
	}
}

// TestNumberAcceptsSameAsRat checks that parseNumber rejects exactly the text
// big.Rat rejects, at the exponent limits of big.Rat and for text that is not
// JSON number syntax.
func TestNumberAcceptsSameAsRat(t *testing.T) {
	texts := []string{
		"1e1000000", "1e1000001", "1e-1000000", "1e-1000001",
		"1.0e1000001", "1.000e1000003", "10e1000000", "1000e999998", "15e999999", "1.50e1000002",
		"0.1e-999999", "0.1e-1000000", "12.5e-999999",
		"0e2000000", "0.000e2000000", "-0e-9223372036854775808", "0e9223372036854775807", "0e9223372036854775808",
		"1e9223372036854775807", "1e-9223372036854775808", "1e99999999999999999999",
		"+1", "1.", ".5", "0x10", "0x1p3", "1/3", "-2/4", "1e1_0", "1_000", "0b101", "0o7", "", "-", "e5", "1e", "1e+",
		"NaN", "Inf", "007", "-00.0100", "1E5", "1e+05",
	}
	for _, s := range texts {
		x, ok := parseNumber(json.Number(s))
		r, want := new(big.Rat).SetString(s)
		if ok != want {
			t.Errorf("%q: ok=%v, big.Rat ok=%v", s, ok, want)
			continue
		}
		if !ok {
			continue
		}
		if x.isInt() != r.IsInt() {
			t.Errorf("%q: isInt=%v", s, x.isInt())
		}
		if r.Num().BitLen() < 4000 && r.Denom().BitLen() < 4000 {
			if x.rat().Cmp(r) != 0 {
				t.Errorf("%q: rat=%v want %v", s, x.rat(), r)
			}
		}
	}
}

func TestNumberHugeExponent(t *testing.T) {
	two, half := big.NewRat(2, 1), big.NewRat(1, 2)
	for _, c := range []struct {
		s                    string
		isInt, mul2, mulHalf bool
	}{
		{"1e999999", true, true, true},
		{"3e999999", true, true, true},
		{"1e-999999", false, false, false},
		{"5e-1", false, false, true},
		{"1.5e-999999", false, false, false},
		{"123456789012345678901234567890e-29", false, false, false},
		{"1234567890123456789012345678901234567891e0", true, false, true},
	} {
		x := numOf(t, c.s)
		if x.isInt() != c.isInt || x.multipleOf(two) != c.mul2 || x.multipleOf(half) != c.mulHalf {
			t.Errorf("%s: isInt=%v mul2=%v mulHalf=%v", c.s, x.isInt(), x.multipleOf(two), x.multipleOf(half))
		}
	}
	// divisors with large exponents
	for _, q := range []string{"1e-99999", "1e99999", "3e-50000", "2.5e-30000"} {
		for _, s := range []string{"1.5", "5", "1e99999", "3e49999", "75e-30001", "-6e-50000"} {
			want := new(big.Rat).Quo(ratOf(t, s), ratOf(t, q)).IsInt()
			if got := numOf(t, s).multipleOf(ratOf(t, q)); got != want {
				t.Errorf("multipleOf(%s, %s)=%v want %v", s, q, got, want)
			}
		}
	}
	a, b, c := numOf(t, "1e999999"), numOf(t, "-1e999999"), numOf(t, "1e1000000")
	if a.cmp(b) != 1 || a.cmp(c) != -1 || b.cmp(c) != -1 {
		t.Error("cmp of huge exponents")
	}
}

// TestNumberHashAcrossTypes checks that equal values hash the same whatever
// their Go type and text, the big.Rat path included.
func TestNumberHashAcrossTypes(t *testing.T) {
	seed := maphash.MakeSeed()
	hash := func(v any) uint64 {
		x, ok := parseNumber(v)
		if !ok {
			t.Fatalf("parseNumber(%v) failed", v)
		}
		return hashOf(seed, x)
	}
	groups := [][]any{
		{1, int64(1), uint64(1), int8(1), 1.0, float32(1), json.Number("1"), json.Number("1.00"), json.Number("+1"), json.Number("2/2"), json.Number("0x1")},
		{-2.5, float32(-2.5), json.Number("-25e-1"), json.Number("-5/2")},
		{0, -0.0, json.Number("-0"), json.Number("0e2000000"), json.Number("0/7")},
		{json.Number("1e999999"), json.Number("10e999998")},
	}
	for _, g := range groups {
		for _, v := range g[1:] {
			if hash(v) != hash(g[0]) {
				t.Errorf("hash(%T %v) != hash(%T %v)", v, v, g[0], g[0])
			}
		}
	}
	if hash(json.Number("1/3")) == hash(json.Number("0.3333333333")) {
		t.Error("hash(1/3) == hash(0.3333333333)")
	}
	if hash(json.Number("1/3")) == hash(json.Number("-1/3")) {
		t.Error("hash(1/3) == hash(-1/3)")
	}
}

func compileString(t *testing.T, schema string) *Schema {
	t.Helper()
	doc, err := UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		t.Fatal(err)
	}
	c := NewCompiler()
	if err := c.AddResource("http://test/schema.json", doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile("http://test/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// TestBoundReplacedAfterCompile checks that a number bound replaced after compiling
// is honoured instead of its compiled decimal form.
func TestBoundReplacedAfterCompile(t *testing.T) {
	sch := compileString(t, `{"minimum": 10, "maximum": 20}`)
	if err := sch.Validate(json.Number("5")); err == nil {
		t.Fatal("5 passed minimum 10")
	}
	sch.Minimum = big.NewRat(1, 1)
	sch.Maximum = big.NewRat(4, 1)
	if err := sch.Validate(json.Number("3")); err != nil {
		t.Fatalf("3 failed minimum 1, maximum 4: %v", err)
	}
	if err := sch.Validate(json.Number("15")); err == nil {
		t.Fatal("15 passed maximum 4")
	}
}

func TestExclusiveBoundReplacedAfterCompile(t *testing.T) {
	sch := compileString(t, `{"exclusiveMinimum": 10, "exclusiveMaximum": 20}`)
	sch.ExclusiveMinimum = big.NewRat(1, 1)
	sch.ExclusiveMaximum = big.NewRat(4, 1)
	for _, c := range []struct {
		v     string
		valid bool
	}{{"1", false}, {"3", true}, {"4", false}, {"15", false}} {
		if got := sch.Validate(json.Number(c.v)) == nil; got != c.valid {
			t.Errorf("%s: valid=%v", c.v, got)
		}
	}
}

func TestMaximumErrorOfHugeNumber(t *testing.T) {
	sch := compileString(t, `{"maximum": 0}`)
	verr, ok := sch.Validate(json.Number("1000e999998")).(*ValidationError)
	if !ok || len(verr.Causes) != 1 {
		t.Fatalf("got %v", verr)
	}
	k, ok := verr.Causes[0].ErrorKind.(*kind.Maximum)
	if !ok {
		t.Fatalf("got %T, want *kind.Maximum", verr.Causes[0].ErrorKind)
	}
	if k.Got == nil || k.Got.Cmp(ratOf(t, "1000e999998")) != 0 {
		t.Errorf("Got is not 1000e999998")
	}
}

// allocBytes returns the bytes that f allocates.
func allocBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestHugeExponentAllocs(t *testing.T) {
	q := ratOf(t, "1e-99999")
	x := numOf(t, "1.5")
	mult := allocBytes(func() { x.multipleOf(q) })
	// about 100 KB, against 295 KB on the big.Rat path
	if mult > 200<<10 {
		t.Errorf("multipleOf with divisor 1e-99999: %d bytes", mult)
	}
}

func TestDraft4ExclusiveBounds(t *testing.T) {
	sch := compileString(t, `{"$schema": "http://json-schema.org/draft-04/schema#",
		"minimum": 1, "exclusiveMinimum": true, "maximum": 3, "exclusiveMaximum": true}`)
	for _, c := range []struct {
		v     string
		valid bool
	}{{"1", false}, {"1.5", true}, {"3", false}, {"2.999", true}} {
		if got := sch.Validate(json.Number(c.v)) == nil; got != c.valid {
			t.Errorf("%s: valid=%v", c.v, got)
		}
	}
}
