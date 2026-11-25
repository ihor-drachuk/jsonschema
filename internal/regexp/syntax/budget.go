package syntax

import (
	"unsafe"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// Budget bounds the work and the program of one regular expression. The
// zero Budget charges nothing and keeps the limits of Go.
type Budget struct {
	// Meter is charged for the work of parsing, simplifying and compiling,
	// in steps that are proportional to its time. nil: nothing is charged.
	Meter *steps.Meter

	// MaxSize is the most instructions of the program besides its first and
	// last one, as the parser counts them from the parse tree: Parse returns
	// ErrLarge when there would be more. 0, or a value above the limit of Go,
	// means the limit of Go.
	MaxSize int64

	// MaxRunes is the most runes in all nodes of the parse tree, as the
	// parser counts them. 0, or a value above the limit of Go, means the
	// limit of Go.
	MaxRunes int64
}

// Within returns b narrowed to programs whose instructions take at most n
// bytes, 40 per instruction, and whose parse tree has at most n/4 runes as
// the parser counts them. A program at both limits keeps about 2n. With n of
// 0 or less only the smallest programs fit.
func (b Budget) Within(n int64) Budget {
	b.MaxSize = narrowLimit(b.MaxSize, max(n/instSize, 1))
	b.MaxRunes = narrowLimit(b.MaxRunes, max(n/runeSize, 1))
	return b
}

// narrowLimit returns the smaller of limit and n, where a limit of 0 or less
// is the limit of Go.
func narrowLimit(limit, n int64) int64 {
	if limit <= 0 || n < limit {
		return n
	}
	return limit
}

// allocSteps is the cost of allocating n bytes, which the garbage collector
// pays for later. Without it, parsing that allocates 27 bytes per step would
// take 65 ns per step under GOGC=10 and a small heap, against 15 at GOGC=100.
func allocSteps(n int64) int64 {
	return n / 8
}

// chargeGrowth charges m for the array that append allocated, when a slice
// of elements of size bytes grew from oldCap to newCap.
func chargeGrowth(m *steps.Meter, oldCap, newCap int, size uintptr) {
	if newCap != oldCap {
		m.Charge(allocSteps(int64(newCap) * int64(size)))
	}
}

// regexpSteps is the cost of allocating a Regexp.
var regexpSteps = allocSteps(int64(unsafe.Sizeof(Regexp{})))

// mapEntrySteps is the cost of a new key in a map from pointers to 8-byte
// values, which grows by doubling groups of 8 slots of 17 bytes filled to
// 7/8: about 40 bytes per key.
var mapEntrySteps = allocSteps(40)

// Parse is like the package function Parse within the limits of b. When
// b.Meter runs out, Parse panics as steps.Meter.Charge does, and so do
// Simplify and Compile, so that no caller can take an exhausted budget for
// an invalid expression.
func (b Budget) Parse(s string, flags Flags) (*Regexp, error) {
	return parse(s, flags, b)
}

// Simplify is like Regexp.Simplify, charging b.Meter.
func (b Budget) Simplify(re *Regexp) *Regexp {
	return simplify(re, b.Meter)
}

// Compile is like the package function Compile, charging b.Meter.
func (b Budget) Compile(re *Regexp) *Prog {
	return compile(re, b.Meter)
}
