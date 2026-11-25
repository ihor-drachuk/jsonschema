package jsonschema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/regexp"
	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// ErrBudgetExhausted is matched by errors.Is for every *BudgetError.
var ErrBudgetExhausted = errors.New("jsonschema: step budget exhausted")

// BudgetError reports that a call stopped because its Meter ran out. The
// verdict or the result of that call is unknown.
type BudgetError struct {
	Budget int64 // steps that the Meter allows
	Spent  int64 // steps charged to the Meter by all calls given it, when the call stopped
}

func (e *BudgetError) Error() string {
	return fmt.Sprintf("jsonschema: step budget exhausted: %d steps allowed, %d charged", e.Budget, e.Spent)
}

// Is reports whether target is ErrBudgetExhausted.
func (e *BudgetError) Is(target error) bool {
	return target == ErrBudgetExhausted
}

// Meter counts the steps of one request against one budget. Every call
// given the same Meter adds its steps to Spent: compiling the schema,
// validating the value and repeating a validation spend from the same
// budget. A call that finds the Meter exhausted returns a *BudgetError at
// once. A Meter is never reset, and it is not safe for concurrent use.
// Passing a nil *Meter panics.
type Meter struct {
	steps steps.Meter
}

// NewMeter returns a Meter that allows budget steps. With budget <= 0 it is
// exhausted from the start, and so is the zero Meter.
func NewMeter(budget int64) *Meter {
	return &Meter{steps: *steps.New(budget)}
}

// Spent returns the steps charged to m by all calls so far. After a call ran
// out on m, it is above the budget by the part of the charge that did not
// fit, and more when extension code recovered the panic and went on.
func (m *Meter) Spent() int64 {
	return m.steps.Spent()
}

// exhausted reports whether nothing is left of the budget of m.
func (m *Meter) exhausted() bool {
	return m.steps.Spent() >= m.steps.Budget()
}

// run calls f, which charges m, and returns a *BudgetError when m is
// exhausted on entry, when it runs out in f, or when code in f recovered
// its panic; f is not called at all in the first case. It returns the
// *PatternLimitError of a string that f found over the pattern limits.
func (m *Meter) run(f func()) (err error) {
	if m.exhausted() {
		return m.budgetError()
	}
	defer recoverPatternLimit(&err, nil)
	// an exhausted meter panics where it runs out, so that no more work is done
	if !m.steps.Run(f) {
		return m.budgetError()
	}
	return nil
}

func (m *Meter) budgetError() *BudgetError {
	return &BudgetError{Budget: m.steps.Budget(), Spent: m.Spent()}
}

// ValidBudget reports whether v is valid against sch, without building
// errors, charging m for the work. The work of validation is charged in
// steps: 8 per subschema visit, 1 per regexp step, and the work proportional
// to the size of v or of the schema (members and items iterated, bytes
// compared, hashed, parsed or decoded). When m runs out, or is exhausted
// already, it returns false and a *BudgetError. For a string of the format
// regex over the pattern limits it returns false and a *PatternLimitError.
// The verdict is unknown in both cases.
func (sch *Schema) ValidBudget(v any, m *Meter) (bool, error) {
	var err error
	if berr := m.run(func() {
		err = sch.validate(v, nil, nil, nil, false, nil, runOpts{boolResult: true, meter: &m.steps})
	}); berr != nil {
		return false, berr
	}
	return err == nil, nil
}

// Limits bounds the errors of one detailed validation.
type Limits struct {
	// MaxLeaves is the number of leaf errors kept, when it is above 0.
	// With 0 or less, every leaf error is kept.
	MaxLeaves int
}

// ValidateLimits validates v against sch like Validate, charging m as
// ValidBudget does, and keeps the errors within lim. It returns (nil, nil)
// for a valid value and (*ValidationError, nil) for an invalid one. When m
// runs out, or is exhausted already, the verdict is unknown, and it returns
// (nil, *BudgetError). For a string of the format regex over the pattern
// limits it returns (nil, *PatternLimitError), and the verdict is unknown
// too.
//
// The *ValidationError has at most lim.MaxLeaves leaf errors, and then one
// more leaf of kind kind.ErrorsTruncated when errors were left out. Errors
// that extensions add with AddError, or with AddErrors and no causes, count
// as leaves; errors they add with AddErr, or with AddErrors and causes, are
// not counted.
//
// Under a step budget the Got value of a number error is cut to its first 40
// significant digits, with the exponent clamped to +-400, when the exact
// value has more than 4096 digits or a larger exponent.
//
// Leaving errors out never makes an invalid value valid, unless an
// extension drops the errors of a subschema it validated.
func (sch *Schema) ValidateLimits(v any, m *Meter, lim Limits) (*ValidationError, error) {
	limit := &errorLimit{maxLeaves: max(lim.MaxLeaves, 0)}
	var err error
	if berr := m.run(func() {
		err = sch.validate(v, nil, nil, nil, false, nil, runOpts{meter: &m.steps, limit: limit})
	}); berr != nil {
		return nil, berr
	}
	verr, ok := err.(*ValidationError)
	if !ok {
		return nil, nil
	}
	if limit.truncated {
		verr.Causes = append(verr.Causes, &ValidationError{
			SchemaURL:        sch.Location,
			InstanceLocation: []string{},
			ErrorKind:        &kind.ErrorsTruncated{},
		})
	}
	return verr, nil
}

// errorLimit counts the leaf errors of one detailed validation. Only
// detailed validators count, because errors of boolean mode are dropped.
type errorLimit struct {
	maxLeaves, leaves int
	truncated         bool // a leaf was left out
}

func (l *errorLimit) isTruncated() bool {
	return l != nil && l.truncated
}

// leaf returns the error of a failed keyword check, or nil when it is left
// out to keep the limits.
func (vd *validator) leaf(k ErrorKind) *ValidationError {
	lim := vd.limit
	if vd.boolResult || lim == nil {
		return vd.error(k)
	}
	if lim.truncated {
		return nil
	}
	if lim.maxLeaves > 0 && lim.leaves >= lim.maxLeaves {
		lim.truncated = true
		return nil
	}
	lim.leaves++
	return vd.error(k)
}

// fail is leaf for a check whose error is returned: nil means that the
// error was left out, and the subschema passes.
func (vd *validator) fail(k ErrorKind) error {
	if verr := vd.leaf(k); verr != nil {
		return verr
	}
	return nil
}

// --

// visitSteps is the cost of one subschema visit.
const visitSteps = 8

// rootSteps is the cost of starting a validation. propertyNames and
// contentSchema start one per value, and each allocates a validator, its
// stacks and the error that wraps its result.
const rootSteps = 16

// memberSteps is the cost of one object member in a loop over the members,
// which reads the map and looks the name up in the schema.
const memberSteps = 2

// hashInsertSteps is the cost of one item in the hash index of uniqueItems.
const hashInsertSteps = 8

// bytesSteps is the cost of reading n bytes once.
func bytesSteps(n int) int64 {
	return int64(n)/64 + 1
}

// numberSteps is the cost of parsing the number v.
func numberSteps(v any) int64 {
	if n, ok := v.(json.Number); ok {
		return bytesSteps(len(n))
	}
	return 1
}

// formatSteps is the cost of checking format on v. Compiling a string of the
// regex format charges its own steps besides.
func formatSteps(v any) int64 {
	s, ok := v.(string)
	if !ok {
		return 1
	}
	// We charge 1 step per byte, because json-pointer, ipv4, semver and others
	// split the string and parse each part, up to ~500 ns per 64 bytes, and
	// custom formats are not measured at all.
	return int64(len(s)) + 1
}

// encodingSteps is the cost of decoding n bytes of contentEncoding.
func encodingSteps(n int) int64 {
	return int64(n) + 1
}

// contentSteps is the cost of checking n bytes of content against its
// contentMediaType, which costs more per byte than reading them.
func contentSteps(n int) int64 {
	// json.Decoder takes ~47 ns per byte of small tokens, so we charge 8 steps
	// per byte.
	return 8*int64(n) + 1
}

// ratSteps is the cost of building the exact value of x, which grows with
// its exponent.
func (x number) ratSteps() int64 {
	if x.r != nil {
		return 1
	}
	k := x.d.exp - int64(len(x.d.digits))
	return max(k, -k) + int64(len(x.d.digits)) + 1
}

func (x number) cmpSteps(o number) int64 {
	if x.r == nil && o.r == nil {
		return int64(min(len(x.d.digits), len(o.d.digits)))/64 + 1
	}
	return x.ratSteps() + o.ratSteps()
}

func (x number) cmpBoundSteps(bound *big.Rat, bd decBound) int64 {
	if x.r == nil && bd.ok && bd.rat == bound {
		return int64(min(len(x.d.digits), len(bd.d.digits)))/64 + 1
	}
	return x.ratSteps() + int64(bound.Num().BitLen()+bound.Denom().BitLen())/64 + 1
}

// multipleOfSteps is the cost of x.multipleOf(q): a big.Int remainder per 18
// digits, with a modulus of at most q's numerator times
// 10^(bits of q's denominator).
func (x number) multipleOfSteps(q *big.Rat) int64 {
	qWords := int64(q.Num().BitLen()+4*q.Denom().BitLen())/64 + 1
	if x.r == nil && q.Sign() > 0 {
		// each remainder allocates a big.Int, so it costs 4 steps per word,
		// and the power of 10 it builds has at most as many digits as q has bits
		k := x.d.exp - int64(len(x.d.digits))
		power := min(max(k, -k), int64(q.Num().BitLen()+q.Denom().BitLen()))
		return visitSteps + 4*(int64(len(x.d.digits))/18+1)*qWords + power
	}
	return x.ratSteps() + qWords
}

// hashSteps is the cost of x.writeHash beyond reading its digits.
func (x number) hashSteps() int64 {
	if x.r != nil {
		return int64(x.r.Num().BitLen()+x.r.Denom().BitLen())/64 + 1
	}
	return 0
}

// roundedRat gives the value for an error kind under a step budget: exact
// while it has at most 4096 digits and |exp| <= 4096, otherwise cut to its
// first 40 significant digits with |exp| clamped to 400, which is still
// beyond the float64 range the error text prints.
func (x number) roundedRat() *big.Rat {
	if x.r != nil {
		return x.r
	}
	d := x.d
	if len(d.digits) <= 4096 && d.exp >= -4096 && d.exp <= 4096 {
		return d.rat()
	}
	if len(d.digits) > 40 {
		d.digits = d.digits[:40]
	}
	d.exp = max(-400, min(400, d.exp))
	return d.rat()
}

// roundedRatSteps is the cost of x.roundedRat.
func (x number) roundedRatSteps() int64 {
	return min(x.ratSteps(), 8192)
}

// matchString matches s with re, charging the meter. Only the default
// engine can be stopped inside a match; another engine is charged by the
// length of s before the match.
func (vd *validator) matchString(re Regexp, s string) bool {
	if vd.meter == nil {
		return re.MatchString(s)
	}
	if goRe, ok := re.(*regexp.Regexp); ok {
		return goRe.MatchStringMeter(s, vd.meter)
	}
	vd.meter.Charge(int64(len(s)) + 1)
	return re.MatchString(s)
}
