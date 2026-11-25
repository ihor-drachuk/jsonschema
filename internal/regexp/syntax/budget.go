package syntax

// Budget bounds the program of one regular expression. The zero Budget
// keeps the limits of Go.
type Budget struct {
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

// Parse is like the package function Parse within the limits of b.
func (b Budget) Parse(s string, flags Flags) (*Regexp, error) {
	return parse(s, flags, b)
}
