package syntax

import (
	"bufio"
	"os"
	stdsyntax "regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/steps"
)

// fillPattern returns a pattern of at most 512 bytes: prefix, unit repeated
// as often as it fits, and suffix.
func fillPattern(prefix, unit, suffix string) string {
	n := (512 - len(prefix) - len(suffix)) / len(unit)
	return prefix + strings.Repeat(unit, n) + suffix
}

// nestPattern returns a pattern of at most 512 bytes: prefix, then open
// nested in itself as often as it fits.
func nestPattern(prefix, open string) string {
	n := (512 - len(prefix)) / (len(open) + 1)
	return prefix + strings.Repeat(open, n) + strings.Repeat(")", n)
}

// hostilePatterns are patterns of at most 512 bytes that cost much to parse,
// simplify or compile.
func hostilePatterns() []string {
	fill := fillPattern
	return []string{
		fill("(?i)[", "B-\U0001E942", "]"),
		fill("(?i)", "[B-\U0001E942]", ""),
		fill("(?i)[^", "B-\U0001E942", "]"),
		fill("", `\pL`, ""),
		fill("[", `\pL`, "]"),
		fill("[", `\pC\pL`, "]"),
		fill("(?i)[", `\pC\pL`, "]"),
		fill("(?i)", `\pL`, ""),
		fill("", `\pL|`, "a"),
		fill("(?i)[", `\W`, "]"),
		fill("(?:", "()*", "){1000}"),
		fill("(?:", "a", "){1000}"),
		fill("", "a{0,1000}", ""),
		fill("(?:", `\pL`, "){100}"),
		strings.Repeat("(", 170) + "a" + strings.Repeat(")", 170),
		strings.Repeat("(?:", 120) + "a" + strings.Repeat(")", 120),
		fill("", "a|", "b"),
		fill("", "ab|", "ac"),
		fill("", "[ab]", "x|") + fill("", "[ab]", "y"),
		fill("[", "[:a", "]"),
		fill("[", "[:alpha:]", "]"),
		nestPattern("", "(?:a."),
		nestPattern("a", "(?:b"),
		fill("x(?:", "a", "){1000}"),
		fill("", "a{2,1000}", ""),
	}
}

// differentialCorpus returns the patterns of the tests of this package and of
// ../testdata/re2-search.txt, and every Unicode class name in several forms.
func differentialCorpus(t *testing.T) []string {
	var corpus []string
	for _, tests := range [][]parseTest{parseTests, foldcaseTests, literalTests, matchnlTests, nomatchnlTests} {
		for _, tt := range tests {
			corpus = append(corpus, tt.Regexp)
		}
	}
	corpus = append(corpus, invalidRegexps...)
	corpus = append(corpus, onlyPerl...)
	corpus = append(corpus, onlyPOSIX...)
	for _, tt := range simplifyTests {
		corpus = append(corpus, tt.Regexp)
	}
	for _, tt := range compileTests {
		corpus = append(corpus, tt.Regexp)
	}

	f, err := os.Open("../testdata/re2-search.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	inRegexps := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "regexps":
			inRegexps = true
		case line == "strings":
			inRegexps = false
		case inRegexps && strings.HasPrefix(line, `"`):
			re, err := strconv.Unquote(line)
			if err != nil {
				t.Fatalf("re2-search.txt: %q: %v", line, err)
			}
			corpus = append(corpus, re)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}

	var names []string
	for name := range unicode.Categories {
		names = append(names, name)
	}
	for name := range unicode.Scripts {
		names = append(names, name)
	}
	names = append(names, "Any", "Assigned", "ASCII", "LC", "letter", "Cased_Letter", "greek")
	for _, name := range names {
		corpus = append(corpus, `\p{`+name+`}`, `\P{`+name+`}`, `\p{^`+name+`}`, `[\p{`+name+`}x\P{`+name+`}]`)
	}
	return corpus
}

var differentialFlags = []Flags{Perl, POSIX, Perl | FoldCase, Literal, MatchNL | PerlX | UnicodeGroups}

// TestStdlibDifferential checks that the copy parses, simplifies and compiles
// as the standard library does, with a meter or without, except that it
// rejects a program above the limit of Go, which the standard library can accept.
func TestStdlibDifferential(t *testing.T) {
	for _, b := range []Budget{{}, {Meter: steps.New(1 << 62)}} {
		for _, pattern := range differentialCorpus(t) {
			for _, flags := range differentialFlags {
				compareWithStdlib(t, pattern, flags, b)
			}
		}
		for _, pattern := range hostilePatterns() {
			compareWithStdlib(t, pattern, Perl, b)
		}
	}
}

func compareWithStdlib(t *testing.T, pattern string, flags Flags, b Budget) {
	t.Helper()
	want, wantErr := stdsyntax.Parse(pattern, stdsyntax.Flags(flags))
	got, err := b.Parse(pattern, flags)
	if wantErr != nil {
		if err == nil || err.Error() != wantErr.Error() {
			t.Errorf("Parse(%q, %#x): error %v, want %v", pattern, flags, err, wantErr)
		}
		return
	}
	wantProg, _ := stdsyntax.Compile(want.Simplify())
	if err != nil {
		if e, ok := err.(*Error); !ok || e.Code != ErrLarge || int64(len(wantProg.Inst)) <= maxSize {
			t.Errorf("Parse(%q, %#x): error %v, the standard library compiles %d instructions",
				pattern, flags, err, len(wantProg.Inst))
		}
		return
	}
	if got.String() != want.String() {
		t.Errorf("Parse(%q, %#x) = %q, want %q", pattern, flags, got, want)
		return
	}
	if got.MaxCap() != want.MaxCap() || strings.Join(got.CapNames(), ",") != strings.Join(want.CapNames(), ",") {
		t.Errorf("Parse(%q, %#x): captures %d %q, want %d %q",
			pattern, flags, got.MaxCap(), got.CapNames(), want.MaxCap(), want.CapNames())
	}
	// the program shows what Simplify returned: the String of a simplified
	// (?i)(?:\pL…){100} takes 30 s
	if !sameProg(b.Compile(b.Simplify(got)), wantProg) {
		t.Errorf("Compile of %q, %#x differs from the standard library", pattern, flags)
	}
}

func TestSameProgFindsDifference(t *testing.T) {
	prog := func(pattern string) (*Prog, *stdsyntax.Prog) {
		re, err := Parse(pattern, Perl)
		if err != nil {
			t.Fatal(err)
		}
		p, _ := Compile(re.Simplify())
		stdRe, err := stdsyntax.Parse(pattern, stdsyntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		q, err := stdsyntax.Compile(stdRe.Simplify())
		if err != nil {
			t.Fatal(err)
		}
		return p, q
	}
	a, stdA := prog("a")
	_, stdB := prog("b")
	_, stdAB := prog("ab")
	if !sameProg(a, stdA) || sameProg(a, stdB) || sameProg(a, stdAB) {
		t.Errorf("sameProg: a~a %v, a~b %v, a~ab %v; want true, false, false", sameProg(a, stdA), sameProg(a, stdB), sameProg(a, stdAB))
	}
}

// sameProg reports whether p and q have the same instructions, which is what
// their String methods would print, without building strings of programs
// with a million instructions.
func sameProg(p *Prog, q *stdsyntax.Prog) bool {
	if p.Start != q.Start || p.NumCap != q.NumCap || len(p.Inst) != len(q.Inst) {
		return false
	}
	for i := range p.Inst {
		a, b := &p.Inst[i], &q.Inst[i]
		if InstOp(a.Op) != InstOp(b.Op) || a.Out != b.Out || a.Arg != b.Arg || !slices.Equal(a.Rune, b.Rune) {
			return false
		}
	}
	return true
}
