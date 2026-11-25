package regexp

import (
	"runtime"
	"strings"
	"testing"
)

func heapInUse() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// retainedPerRegexp compiles n copies of pattern and returns the heap bytes
// that one copy keeps.
func retainedPerRegexp(t *testing.T, pattern string, n int) (int64, *Regexp) {
	t.Helper()
	keep := make([]*Regexp, n)
	before := int64(heapInUse())
	for i := range keep {
		re, err := Compile(pattern)
		if err != nil {
			t.Fatal(err)
		}
		keep[i] = re
	}
	retained := (int64(heapInUse()) - before) / int64(n)
	runtime.KeepAlive(keep)
	return retained, keep[0]
}

// TestRetainedMemoryOfCompiledPattern checks Size against the heap that
// compiled patterns keep: at most 2% and 64 bytes less, and less than twice
// as much plus 64 bytes, so that a sum of the capacities of instructions that
// slice one rune array fails.
func TestRetainedMemoryOfCompiledPattern(t *testing.T) {
	for _, tt := range []struct {
		pattern string
		copies  int
	}{
		{`^a$`, 2000},
		{`a`, 2000},
		{`(a)(b)(c)`, 2000},
		{`^[a-z]+$`, 2000},
		{`(a|b)*c`, 2000},
		{`^\d{3}-\d{4}$`, 1000},
		{`\p{Greek}+`, 1000},
		{`^(?:[A-Za-z0-9+/]{4})*$`, 1000},
		{strings.Repeat("[ab][ac]", 250), 50},
		{`(?i)` + strings.Repeat("abc", 100), 100},
		{strings.Repeat("a", 4000), 20},
		{`^\pL{990}`, 4},
		{`^\pL{0,400}1$`, 4},
		{`^[\pL\pN ._-]{1,64}$`, 20},
	} {
		retained, re := retainedPerRegexp(t, tt.pattern, tt.copies)
		s := re.Size()
		size := s.InstBytes + s.RuneBytes + s.FixedBytes
		name := tt.pattern
		if len(name) > 40 {
			name = name[:40] + "…"
		}
		t.Logf("%q keeps %d bytes, Size counts %d", name, retained, size)
		// a few bytes per copy are what the runtime allocates meanwhile
		if retained > size+size/50+64 {
			t.Errorf("%q keeps %d bytes, Size counts %d", name, retained, size)
		}
		if size > 2*retained+64 {
			t.Errorf("%q: Size counts %d bytes, it keeps %d", name, size, retained)
		}
	}
}

func TestSizeCountsSharedRuneArrayOnce(t *testing.T) {
	re := MustCompile(strings.Repeat("a", 4000))
	if got := re.Size().RuneBytes; got != allocSize(4000*4) && got != allocSize(4096*4) {
		t.Errorf("literal of 4000 runes: RuneBytes %d, want one array of 4000 runes", got)
	}
}
