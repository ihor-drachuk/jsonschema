package syntax

import "github.com/santhosh-tekuri/jsonschema/v6/internal/steps"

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
