package jsonschema

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"math/big"
	"strconv"
)

// dec is a number in canonical decimal form:
// value = (neg ? -1 : 1) * 0.digits * 10^exp.
// digits has no leading or trailing zeros, and zero is digits == "".
// Comparing and hashing cost O(len(digits)) and never build 10^exp, so
// 1e999999 costs as much as 1e9. rat builds the exact value, and its cost
// grows with |exp|.
type dec struct {
	neg    bool
	digits string
	exp    int64
}

type decStatus int

const (
	decOK      decStatus = iota
	decRange             // JSON number syntax, but big.Rat.SetString rejects its exponent
	decNotJSON           // not JSON number syntax; only big.Rat.SetString can tell its value
)

// maxRatExp5 is the largest |exponent - digits after '.'| that
// big.Rat.SetString accepts for a non-zero value.
const maxRatExp5 = 1_000_000

// parseDec parses JSON number text. It accepts exactly the JSON numbers that
// big.Rat.SetString accepts, so that the two give the same verdicts.
func parseDec(s string) (dec, decStatus) {
	var d dec
	i := 0
	if i < len(s) && s[i] == '-' {
		d.neg = true
		i++
	}
	intStart := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	intPart := s[intStart:i]
	if intPart == "" {
		return dec{}, decNotJSON
	}
	var fracPart string
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		fracPart = s[fracStart:i]
		if fracPart == "" {
			return dec{}, decNotJSON
		}
	}
	var e int64
	expFits := true
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		expNeg := false
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			expNeg = s[i] == '-'
			i++
		}
		expStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == expStart {
			return dec{}, decNotJSON
		}
		var err error
		lit := s[expStart:i]
		if expNeg {
			lit = "-" + lit
		}
		if e, err = strconv.ParseInt(lit, 10, 64); err != nil {
			expFits = false
		}
	}
	if i != len(s) {
		return dec{}, decNotJSON
	}
	if !expFits {
		return dec{}, decRange
	}

	// value = 0.(intPart fracPart) * 10^(len(intPart)+e)
	nfrac := int64(len(fracPart))
	for len(intPart) > 0 && intPart[0] == '0' {
		intPart = intPart[1:]
	}
	exp := int64(len(intPart))
	if intPart == "" {
		for len(fracPart) > 0 && fracPart[0] == '0' {
			fracPart = fracPart[1:]
			exp--
		}
	}
	for len(fracPart) > 0 && fracPart[len(fracPart)-1] == '0' {
		fracPart = fracPart[:len(fracPart)-1]
	}
	digits := intPart
	if fracPart == "" {
		for len(digits) > 0 && digits[len(digits)-1] == '0' {
			digits = digits[:len(digits)-1]
		}
	} else {
		digits = intPart + fracPart
	}
	if digits == "" {
		// big.Rat.SetString returns zero before it checks the range of the
		// exponent
		return dec{}, decOK
	}
	if e < -1<<62 || e > 1<<62 || e-nfrac < -maxRatExp5 || e-nfrac > maxRatExp5 {
		return dec{}, decRange
	}
	d.digits, d.exp = digits, exp+e
	return d, decOK
}

func (d dec) isZero() bool { return d.digits == "" }

func (d dec) isInt() bool { return d.isZero() || d.exp >= int64(len(d.digits)) }

func cmpMag(a, b dec) int {
	switch {
	case a.isZero() && b.isZero():
		return 0
	case a.isZero():
		return -1
	case b.isZero():
		return 1
	case a.exp != b.exp:
		if a.exp < b.exp {
			return -1
		}
		return 1
	case a.digits < b.digits:
		return -1
	case a.digits > b.digits:
		return 1
	}
	return 0
}

func (d dec) cmp(o dec) int {
	dn := d.neg && !d.isZero()
	on := o.neg && !o.isZero()
	switch {
	case dn && !on:
		return -1
	case !dn && on:
		return 1
	case dn:
		return -cmpMag(d, o)
	}
	return cmpMag(d, o)
}

func (d dec) writeHash(h *maphash.Hash) {
	if d.isZero() {
		_ = h.WriteByte(0)
		return
	}
	if d.neg {
		_ = h.WriteByte(2)
	} else {
		_ = h.WriteByte(1)
	}
	var buf [binary.MaxVarintLen64]byte
	_, _ = h.Write(buf[:binary.PutVarint(buf[:], d.exp)])
	writeLen(h, len(d.digits))
	_, _ = h.WriteString(d.digits)
}

// rat builds the exact value. Its cost grows with |exp|.
func (d dec) rat() *big.Rat {
	if d.isZero() {
		return new(big.Rat)
	}
	m, _ := new(big.Int).SetString(d.digits, 10)
	if d.neg {
		m.Neg(m)
	}
	k := d.exp - int64(len(d.digits))
	p := new(big.Int).Exp(big.NewInt(10), big.NewInt(max(k, -k)), nil)
	if k >= 0 {
		return new(big.Rat).SetInt(m.Mul(m, p))
	}
	return new(big.Rat).SetFrac(m, p)
}

// modDigits returns (integer value of digits) mod m, reading 18 digits at a time.
func modDigits(digits string, m *big.Int) *big.Int {
	r := new(big.Int)
	chunk := new(big.Int)
	p18 := big.NewInt(1_000_000_000_000_000_000)
	for len(digits) > 0 {
		n := min(18, len(digits))
		c, _ := strconv.ParseUint(digits[:n], 10, 64)
		mul := p18
		if n < 18 {
			mul = new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
		}
		r.Mul(r, mul)
		r.Add(r, chunk.SetUint64(c))
		r.Mod(r, m)
		digits = digits[n:]
	}
	return r
}

// factorOut returns how many times p divides n, n > 0.
func factorOut(n *big.Int, p int64) int64 {
	var k int64
	q, r := new(big.Int), new(big.Int)
	bp := big.NewInt(p)
	x := new(big.Int).Set(n)
	for {
		q.QuoRem(x, bp, r)
		if r.Sign() != 0 {
			return k
		}
		x.Set(q)
		k++
	}
}

// multipleOf reports whether d / q is an integer, q > 0.
// It costs O(len(digits) * size(q)) and never builds 10^|exp|.
func (d dec) multipleOf(q *big.Rat) bool {
	if d.isZero() {
		return true
	}
	n, den := q.Num(), q.Denom() // q = n/den, gcd(n,den) = 1
	// d = m * 10^k, m = integer(digits)
	k := d.exp - int64(len(d.digits))
	// d/q = m * den * 10^k / n
	ten := big.NewInt(10)
	if k >= 0 {
		// n | m*den*10^k  <=>  n | m*den*10^min(k, K)
		// for any K >= max(v2(n), v5(n)), and the bit length of n is such a K
		// that costs nothing to find
		k = min(k, int64(n.BitLen()))
		mod := modDigits(d.digits, n)
		mod.Mul(mod, den)
		mod.Mul(mod, new(big.Int).Exp(ten, big.NewInt(k), nil))
		return mod.Mod(mod, n).Sign() == 0
	}
	// n*10^|k| must divide m*den. m does not end with 0, so min(v2(m), v5(m)) == 0,
	// and |k| > max(v2(den), v5(den)) can never divide; the bit length of den
	// bounds both, so the modulus is bounded by the size of q.
	ak := -k
	if ak > int64(den.BitLen()) {
		return false
	}
	m := new(big.Int).Mul(n, new(big.Int).Exp(ten, big.NewInt(ak), nil))
	mod := modDigits(d.digits, m)
	mod.Mul(mod, den)
	return mod.Mod(mod, m).Sign() == 0
}

// --

// number is a number value of an instance or a schema, ready for comparison.
// It holds a dec for JSON number text, and a big.Rat only for other text,
// which a caller can put in a json.Number by hand.
type number struct {
	d dec
	r *big.Rat // non-nil: the text is not JSON number syntax
}

func numberText(v any) string {
	switch n := v.(type) {
	case json.Number:
		return string(n)
	case float64:
		return strconv.FormatFloat(n, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(n), 'g', -1, 32)
	case int:
		return strconv.FormatInt(int64(n), 10)
	case int64:
		return strconv.FormatInt(n, 10)
	case uint64:
		return strconv.FormatUint(n, 10)
	}
	return fmt.Sprint(v)
}

// parseNumber gives the value of v, a number of any type the library accepts.
// ok is false exactly when big.Rat.SetString(fmt.Sprint(v)) fails.
func parseNumber(v any) (number, bool) {
	s := numberText(v)
	d, st := parseDec(s)
	switch st {
	case decOK:
		return number{d: d}, true
	case decRange:
		return number{}, false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return number{}, false
	}
	return number{r: r}, true
}

func (x number) isInt() bool {
	if x.r != nil {
		return x.r.IsInt()
	}
	return x.d.isInt()
}

// rat builds the exact value. Its cost grows with |exp|.
func (x number) rat() *big.Rat {
	if x.r != nil {
		return x.r
	}
	return x.d.rat()
}

func (x number) cmp(o number) int {
	if x.r == nil && o.r == nil {
		return x.d.cmp(o.d)
	}
	return x.rat().Cmp(o.rat())
}

// cmpBound compares x with the value of a number keyword.
func (x number) cmpBound(bound *big.Rat, bd decBound) int {
	if x.r == nil && bd.ok && bd.rat == bound {
		return x.d.cmp(bd.d)
	}
	return x.rat().Cmp(bound)
}

// multipleOf reports whether x / q is an integer.
func (x number) multipleOf(q *big.Rat) bool {
	if x.r == nil && q.Sign() > 0 {
		return x.d.multipleOf(q)
	}
	return new(big.Rat).Quo(x.rat(), q).IsInt()
}

func (x number) writeHash(h *maphash.Hash) {
	d := x.d
	if x.r != nil {
		var ok bool
		if d, ok = ratToDec(x.r); !ok {
			// not a finite decimal, so no JSON number text is equal to it
			_ = h.WriteByte(3)
			_ = h.WriteByte(byte(x.r.Sign() + 1))
			numBytes, denomBytes := x.r.Num().Bytes(), x.r.Denom().Bytes()
			writeLen(h, len(numBytes))
			_, _ = h.Write(numBytes)
			writeLen(h, len(denomBytes))
			_, _ = h.Write(denomBytes)
			return
		}
	}
	d.writeHash(h)
}

// ratToDec converts r when it is a finite decimal. Only used for text that is
// not JSON number syntax, so its cost does not matter.
func ratToDec(r *big.Rat) (dec, bool) {
	if r.Sign() == 0 {
		return dec{}, true
	}
	den := r.Denom()
	twos, fives := factorOut(den, 2), factorOut(den, 5)
	rest := new(big.Int).Rsh(den, uint(twos))
	rest.Quo(rest, new(big.Int).Exp(big.NewInt(5), big.NewInt(fives), nil))
	if rest.Cmp(big.NewInt(1)) != 0 {
		return dec{}, false
	}
	k := max(twos, fives)
	mant := new(big.Int).Abs(r.Num())
	mant.Lsh(mant, uint(k-twos))
	mant.Mul(mant, new(big.Int).Exp(big.NewInt(5), big.NewInt(k-fives), nil))
	digits := mant.String()
	exp := int64(len(digits)) - k
	for digits[len(digits)-1] == '0' {
		digits = digits[:len(digits)-1]
	}
	return dec{neg: r.Sign() < 0, digits: digits, exp: exp}, true
}

// --

// decBound is a number keyword in decimal form, made at compile time from the
// keyword's JSON text. It is used only while the keyword still holds the
// big.Rat it was made with, so that a bound replaced after compiling is
// still honoured. A big.Rat changed in place is not detected.
type decBound struct {
	rat *big.Rat
	d   dec
	ok  bool
}

func newDecBound(rat *big.Rat, text any) decBound {
	if rat == nil {
		return decBound{}
	}
	x, ok := parseNumber(text)
	if !ok || x.r != nil {
		return decBound{}
	}
	return decBound{rat: rat, d: x.d, ok: true}
}

// setDecBounds fills the decimal forms of the number bounds from obj, the
// schema's JSON object, after the bounds were compiled from it.
func (s *Schema) setDecBounds(obj map[string]any) {
	s.minD = newDecBound(s.Minimum, obj["minimum"])
	s.maxD = newDecBound(s.Maximum, obj["maximum"])
	// in draft4, a boolean exclusiveMinimum makes minimum exclusive
	if _, ok := obj["exclusiveMinimum"].(bool); ok {
		s.exMinD = newDecBound(s.ExclusiveMinimum, obj["minimum"])
	} else {
		s.exMinD = newDecBound(s.ExclusiveMinimum, obj["exclusiveMinimum"])
	}
	if _, ok := obj["exclusiveMaximum"].(bool); ok {
		s.exMaxD = newDecBound(s.ExclusiveMaximum, obj["maximum"])
	} else {
		s.exMaxD = newDecBound(s.ExclusiveMaximum, obj["exclusiveMaximum"])
	}
}
