package syntax

import (
	"runtime"
	"strings"
	"testing"
)

func TestClassTransientAlloc(t *testing.T) {
	pattern := "[" + strings.Repeat(`\pL`, 20000) + "]"
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	re, err := Parse(pattern, Perl)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	// one table of \pL is 1292 runes, 5 KB, so 20000 of them uncleaned would
	// take 100 MB and more
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 4<<20 {
		t.Errorf("parsing [\\pL×20000] allocates %d bytes, want at most 4 MiB", alloc)
	}
	want, err := Parse(`\pL`, Perl)
	if err != nil {
		t.Fatal(err)
	}
	if !re.Equal(want) {
		t.Errorf("[\\pL×20000] = %v, want %v", re, want)
	}
}
