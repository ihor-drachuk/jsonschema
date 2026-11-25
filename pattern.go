package jsonschema

import (
	"errors"
	"fmt"
	"math/bits"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/regexp"
	"github.com/santhosh-tekuri/jsonschema/v6/internal/regexp/syntax"
	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// PatternLimits bound the regular expressions that a Compiler compiles with
// the internal copy of the regexp package: pattern and patternProperties,
// the format regex of a schema against its metaschema, and the format regex
// of values under ValidBudget and ValidateLimits. A field of 0 or less means
// no limit of its own; the limits of Go apply anyway.
type PatternLimits struct {
	// MaxInst is the most instructions of the program of one pattern. The
	// parser rejects a pattern by an estimate of its program, which can be
	// larger than the program, before it builds the program. Below 3 it is 3.
	MaxInst int

	// MaxRunes is the most runes in the parse tree of one pattern, as the
	// parser of Go counts them: each time a node is pushed on its stack, so
	// that a pattern that is one literal of n runes counts 3n, and a literal
	// among other nodes counts less.
	MaxRunes int

	// MaxSchemaBytes is the most memory, as Schema.PatternBytes counts it, that
	// the patterns of the schemas compiled by one call of Compile or
	// CompileBudget may keep. A pattern that would take more is rejected,
	// before it is built when the parser can tell.
	MaxSchemaBytes int64
}

func (lim PatternLimits) isZero() bool {
	return lim.MaxInst <= 0 && lim.MaxRunes <= 0 && lim.MaxSchemaBytes <= 0
}

// ErrPatternTooLarge is matched by errors.Is for every *PatternLimitError.
var ErrPatternTooLarge = errors.New("jsonschema: pattern too large")

// PatternLimitError reports a regular expression that needs more than the
// PatternLimits of the Compiler allow. When it comes from validation, the
// verdict is unknown.
type PatternLimitError struct {
	// Location is where the pattern is: the keyword location of a pattern or
	// patternProperties keyword, or the instance location of a string
	// checked by the format regex. The instance location is a JSON pointer,
	// after the URL of the schema when the string is in a schema checked
	// against its metaschema. For a property name it is the location of its
	// object.
	Location string

	limits PatternLimits
}

func (e *PatternLimitError) Error() string {
	return fmt.Sprintf("jsonschema: pattern at %q exceeds the limits %+v", e.Location, e.limits)
}

// Is reports whether target is ErrPatternTooLarge.
func (e *PatternLimitError) Is(target error) bool {
	return target == ErrPatternTooLarge
}

// patternSize is the memory that compiled patterns keep, as the Go allocator
// rounds each block. Patterns of a RegexpEngine given to UseRegexpEngine
// are not counted.
type patternSize struct {
	Patterns   int   // patterns compiled
	Inst       int   // instructions of their programs
	InstBytes  int64 // the arrays of the instructions
	RuneBytes  int64 // the rune arrays that the instructions point into
	FixedBytes int64 // the rest of each compiled pattern, its expression included
}

func (s patternSize) bytes() int64 {
	return s.InstBytes + s.RuneBytes + s.FixedBytes
}

func (s *patternSize) add(r regexp.Size) {
	s.Patterns++
	s.Inst += r.Inst
	s.InstBytes += r.InstBytes
	s.RuneBytes += r.RuneBytes
	s.FixedBytes += r.FixedBytes
}

// PatternBytes returns the memory that the patterns compiled by the call of
// Compile or CompileBudget that compiled sch keep, for all the schemas that
// the call compiled, as the Go allocator rounds each block. A pattern that is
// in several places is compiled once by a call, and counted once. Patterns of
// a RegexpEngine given to UseRegexpEngine are not counted.
func (sch *Schema) PatternBytes() int64 {
	if sch.patternSize == nil {
		return 0
	}
	return sch.patternSize.bytes()
}

// --

// patterns compiles regular expressions with the engine of a Compiler, or
// with the internal copy of regexp within the limits of the Compiler. A
// Compiler replaces it, and does not change it, so that compiled schemas
// keep the one they were compiled with.
type patterns struct {
	engine RegexpEngine // nil: the internal copy
	limits PatternLimits
}

// patternRun is what the patterns of one call of Compile share.
type patternRun struct {
	compiled map[string]compiledPattern
	size     patternSize
}

type compiledPattern struct {
	re  Regexp
	err error
}

// otherEngineSteps is the cost of compiling pat with a RegexpEngine, whose
// work cannot be counted, so we charge it far more than the time that Go's
// regexp takes for counted repeats of Unicode classes: about 150 ns per byte,
// the time of 12 steps.
func otherEngineSteps(pat string) int64 {
	return 1024*int64(len(pat)) + 1
}

// compile compiles pat for a schema, charging meter. Within run, pat is
// compiled once, and the internal copy charges its memory to run. The
// error of a pattern over the limits is a *PatternLimitError without a
// location.
func (p *patterns) compile(pat string, meter *steps.Meter, run *patternRun) (Regexp, error) {
	if run != nil {
		meter.Charge(bytesSteps(len(pat)))
		if c, ok := run.compiled[pat]; ok {
			return c.re, c.err
		}
	}
	var c compiledPattern
	if p.engine != nil {
		meter.Charge(otherEngineSteps(pat))
		c.re, c.err = p.engine(pat)
	} else {
		c = p.compileInternal(pat, meter, run)
	}
	if run != nil {
		run.compiled[pat] = c
	}
	return c.re, c.err
}

func (p *patterns) compileInternal(pat string, meter *steps.Meter, run *patternRun) compiledPattern {
	re, err := regexp.CompileBudget(pat, p.syntaxBudget(meter, run))
	if err != nil {
		var serr *syntax.Error
		if errors.As(err, &serr) && serr.Code == syntax.ErrLarge && !p.limits.isZero() {
			err = &PatternLimitError{limits: p.limits}
		}
		return compiledPattern{nil, err}
	}
	if run != nil {
		run.size.add(sizeOf(re, meter))
		if p.limits.MaxSchemaBytes > 0 && run.size.bytes() > p.limits.MaxSchemaBytes {
			return compiledPattern{nil, &PatternLimitError{limits: p.limits}}
		}
	}
	return compiledPattern{re, nil}
}

// sizeOf returns the memory that re keeps, charging meter for the sort of
// the rune arrays of its instructions.
func sizeOf(re *regexp.Regexp, meter *steps.Meter) regexp.Size {
	size := re.Size()
	meter.Charge(int64(size.Inst)*int64(bits.Len(uint(size.Inst))) + 1)
	return size
}

// syntaxBudget returns the limits of the program of the next pattern: those
// of p, and within run those that keep its instructions and its runes each
// within what is left of MaxSchemaBytes. The memory of the whole program is
// checked after it is built.
func (p *patterns) syntaxBudget(meter *steps.Meter, run *patternRun) syntax.Budget {
	b := syntax.Budget{Meter: meter, MaxRunes: int64(max(p.limits.MaxRunes, 0))}
	if p.limits.MaxInst > 0 {
		// a program has a fail and a match instruction besides the size that
		// the parser counts
		b.MaxSize = int64(max(p.limits.MaxInst-2, 1))
	}
	if p.limits.MaxSchemaBytes > 0 && run != nil {
		b = b.Within(p.limits.MaxSchemaBytes - run.size.bytes())
	}
	return b
}

// regexChecker is the format regex.
type regexChecker struct {
	patterns *patterns
	run      *patternRun // the call of Compile that checks schemas, or nil for values
}

// check returns the error of v when it is a string that does not compile,
// charging meter. The limits apply when a schema is checked or meter is set,
// and a string over them panics with a *PatternLimitError, because its
// verdict is unknown.
func (rc *regexChecker) check(v any, meter *steps.Meter, location []string) error {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	var err error
	if rc.run == nil && meter == nil {
		err = rc.unlimited(s)
	} else {
		_, err = rc.patterns.compile(s, meter, rc.run)
	}
	var lerr *PatternLimitError
	if errors.As(err, &lerr) {
		panic(&PatternLimitError{Location: pointerOf(location), limits: lerr.limits})
	}
	return err
}

func (rc *regexChecker) unlimited(s string) error {
	if rc.patterns.engine != nil {
		_, err := rc.patterns.engine(s)
		return err
	}
	_, err := regexp.Compile(s)
	return err
}

// pointerOf returns the JSON pointer of the tokens of an instance location.
func pointerOf(tokens []string) string {
	var b strings.Builder
	for _, tok := range tokens {
		b.WriteByte('/')
		b.WriteString(escape(tok))
	}
	return b.String()
}

// recoverPatternLimit, deferred, turns the panic of a string over the
// pattern limits into *err. locate, when not nil, turns the JSON pointer of
// the string into its location.
func recoverPatternLimit(err *error, locate func(pointer string) string) {
	if r := recover(); r != nil {
		lerr, ok := r.(*PatternLimitError)
		if !ok {
			panic(r)
		}
		if locate != nil {
			lerr.Location = locate(lerr.Location)
		}
		*err = lerr
	}
}

// UsePatternLimits sets the limits of the regular expressions that c
// compiles with the internal copy of regexp after the call; schemas compiled
// before keep theirs. A pattern over the limits makes Compile and
// CompileBudget return a *PatternLimitError.
func (c *Compiler) UsePatternLimits(lim PatternLimits) {
	c.roots.patterns = &patterns{engine: c.roots.patterns.engine, limits: lim}
}
