package regexp

import (
	"runtime"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/regexp/syntax"
)

// programBytes is the memory that a caller can compute for a pattern from
// regexp/syntax: 40 bytes per instruction the program has room for and 4 per
// rune of each distinct rune table that the instructions share.
func programBytes(t *testing.T, pattern string) uint64 {
	t.Helper()
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := syntax.Compile(re.Simplify())
	if err != nil {
		t.Fatal(err)
	}
	tables := map[*rune]int{}
	for _, inst := range prog.Inst {
		if cap(inst.Rune) > 0 {
			tables[&inst.Rune[:1][0]] = cap(inst.Rune)
		}
	}
	n := uint64(40 * cap(prog.Inst))
	for _, c := range tables {
		n += uint64(4 * c)
	}
	return n
}

func heapInUse() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestRetainedMemoryOfCompiledPattern(t *testing.T) {
	// the fields of Regexp and its prefix beside the program, and what the runtime allocates meanwhile
	const slack = 16 << 10
	for _, pattern := range []string{
		`^\pL{990}`,
		`^\pL{0,400}1$`,
		`^[\pL\pN ._-]{1,64}$`,
		`^[a-z]+$`,
		`(a|b)*c`,
		`^\d{3}-\d{4}$`,
		`\p{Greek}+`,
		`^(?:[A-Za-z0-9+/]{4})*$`,
	} {
		want := int64(programBytes(t, pattern))
		before := int64(heapInUse())
		re := MustCompile(pattern)
		retained := int64(heapInUse()) - before
		runtime.KeepAlive(re)
		if retained > want+slack {
			t.Errorf("%q keeps %d bytes, the program needs %d", pattern, retained, want)
		}
	}
}
