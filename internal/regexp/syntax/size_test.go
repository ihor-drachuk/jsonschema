package syntax

import (
	"errors"
	stdsyntax "regexp/syntax"
	"strings"
	"testing"
)

// treeSize is the size that the parser checks for the whole tree re.
func treeSize(re *Regexp) int64 {
	p := parser{size: map[*Regexp]int64{}}
	return p.calcSize(re, true)
}

func isErrLarge(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == ErrLarge
}

func TestSizeLimit(t *testing.T) {
	re, err := Budget{MaxSize: 100}.Parse("a{100}", Perl)
	if err != nil {
		t.Fatalf("a{100} within MaxSize 100: %v", err)
	}
	prog, err := Compile(re.Simplify())
	if err != nil || len(prog.Inst) != 102 {
		t.Fatalf("a{100} compiles to %d instructions, %v; want 102", len(prog.Inst), err)
	}
	if _, err := (Budget{MaxSize: 99}).Parse("a{100}", Perl); !isErrLarge(err) {
		t.Fatalf("a{100} over MaxSize 99: %v, want ErrLarge", err)
	}
	if _, err := (Budget{MaxSize: 99}).Parse(strings.Repeat("a", 100), Literal); !isErrLarge(err) {
		t.Fatalf("literal of 100 runes over MaxSize 99: %v, want ErrLarge", err)
	}
	if _, err := (Budget{MaxRunes: 99}).Parse(strings.Repeat("a", 100), Literal); !isErrLarge(err) {
		t.Fatalf("literal of 100 runes over MaxRunes 99: %v, want ErrLarge", err)
	}

	// x(?:aaaa…){1000}: the sizes that the parser keeps while it parses count
	// the literal as one rune
	limited := "x(?:" + strings.Repeat("a", 500) + "){1000}"
	if _, err := (Budget{MaxSize: 1 << 16}).Parse(limited, Perl); !isErrLarge(err) {
		t.Fatalf("x(?:a×500){1000} under MaxSize 1<<16: %v, want ErrLarge", err)
	}
	std, err := stdsyntax.Parse(limited, stdsyntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	if stdProg, _ := stdsyntax.Compile(std.Simplify()); len(stdProg.Inst) != 500003 {
		t.Fatalf("standard library compiles x(?:a×500){1000} to %d instructions, want 500003", len(stdProg.Inst))
	}

	// the same hole with the limit of Go, which the standard library accepts
	huge := "x(?:" + strings.Repeat("a", 4000) + "){1000}"
	if _, err := Parse(huge, Perl); !isErrLarge(err) {
		t.Fatalf("x(?:a×4000){1000}: %v, want ErrLarge", err)
	}
	if _, err := stdsyntax.Parse(huge, stdsyntax.Perl); err != nil {
		t.Fatalf("standard library rejects x(?:a×4000){1000}: %v", err)
	}

	alternation := strings.Repeat(`\pL|`, 100) + "a"
	if _, err := (Budget{MaxRunes: 1 << 12}).Parse(alternation, Perl); !isErrLarge(err) {
		t.Fatalf(`\pL|×100 over MaxRunes 1<<12: %v, want ErrLarge`, err)
	}
	if _, err := (Budget{}).Parse(alternation, Perl); err != nil {
		t.Fatalf(`\pL|×100 within the limit of Go: %v`, err)
	}
}

func TestWithin(t *testing.T) {
	for _, tt := range []struct {
		b                 Budget
		n                 int64
		maxSize, maxRunes int64
	}{
		{Budget{}, 4000, 100, 1000},
		{Budget{MaxSize: 50, MaxRunes: 5000}, 4000, 50, 1000},
		{Budget{MaxSize: 500, MaxRunes: 500}, 4000, 100, 500},
		{Budget{}, 0, 1, 1},
		{Budget{}, -10, 1, 1},
	} {
		got := tt.b.Within(tt.n)
		if got.MaxSize != tt.maxSize || got.MaxRunes != tt.maxRunes {
			t.Errorf("%+v.Within(%d) = %+v, want MaxSize %d, MaxRunes %d", tt.b, tt.n, got, tt.maxSize, tt.maxRunes)
		}
	}
}

func FuzzProgSize(f *testing.F) {
	for _, pattern := range []string{
		`a`, `a{2,5}`, `(a|b)*c`, `x(?:aaaa){10}`, `(?:a*)*`, `(?i)k{3}`, `[a-z]+?$`, `(?:(?:a{2}){3}){4}`,
		`a|b|c|d`, `abc|abd|aef`, `(?:)`, `x{0}`, `(?:a?){2,}`, `^(?:[ab][ab]x|[ab][ab]y)$`, `\pL{3,}`,
	} {
		f.Add(pattern, false)
		f.Add(pattern, true)
	}
	f.Fuzz(func(t *testing.T, pattern string, foldCase bool) {
		flags := Perl
		if foldCase {
			flags |= FoldCase
		}
		re, err := Parse(pattern, flags)
		if err != nil {
			return
		}
		size := treeSize(re)
		prog, err := Compile(re.Simplify())
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(prog.Inst)) > size+2 {
			t.Fatalf("%q compiles to %d instructions, the parser counts %d", pattern, len(prog.Inst), size)
		}
		if size > 1 {
			if _, err := (Budget{MaxSize: size - 1}).Parse(pattern, flags); !isErrLarge(err) {
				t.Fatalf("%q of size %d under MaxSize %d: %v, want ErrLarge", pattern, size, size-1, err)
			}
		}
	})
}
