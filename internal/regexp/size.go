package regexp

import (
	"slices"
	"unsafe"

	"github.com/santhosh-tekuri/jsonschema/v6/internal/regexp/syntax"
)

// Size is the memory that a compiled Regexp keeps, counted as the Go
// allocator rounds each block.
type Size struct {
	Inst       int   // instructions of the program
	InstBytes  int64 // the array of the instructions, by its capacity
	RuneBytes  int64 // the rune arrays that the instructions point into, each once, by capacity
	FixedBytes int64 // the Regexp, the header of its program, its capture names, its prefix and its expression
}

// Size returns the memory that re keeps. The expression is counted, though
// the caller may keep it anyway, and so are the two rune tables of the
// package syntax that the instructions of . and (?s). share.
func (re *Regexp) Size() Size {
	prog := re.prog
	return Size{
		Inst:      len(prog.Inst),
		InstBytes: allocSize(uintptr(cap(prog.Inst)) * unsafe.Sizeof(syntax.Inst{})),
		RuneBytes: runeBytes(prog.Inst),
		FixedBytes: allocSize(unsafe.Sizeof(*re)) + allocSize(unsafe.Sizeof(*prog)) +
			allocSize(uintptr(cap(re.subexpNames))*unsafe.Sizeof("")) +
			allocSize(uintptr(len(re.prefix))) + allocSize(uintptr(cap(re.prefixBytes))) + allocSize(uintptr(len(re.expr))),
	}
}

// runeBytes returns the bytes of the union of the address ranges
// [start, start+cap) of the Rune slices of insts. The instructions of a
// literal slice one array, each from its own rune to the end, so a sum of
// their capacities would count the array once per rune.
func runeBytes(insts []syntax.Inst) int64 {
	type span struct{ start, end uintptr }
	var spans []span
	for _, inst := range insts {
		if c := cap(inst.Rune); c > 0 {
			start := uintptr(unsafe.Pointer(unsafe.SliceData(inst.Rune)))
			spans = append(spans, span{start, start + uintptr(c)*unsafe.Sizeof(rune(0))})
		}
	}
	slices.SortFunc(spans, func(a, b span) int {
		switch {
		case a.start < b.start:
			return -1
		case a.start > b.start:
			return 1
		}
		return 0
	})
	var n int64
	for i := 0; i < len(spans); {
		cur := spans[i]
		for i++; i < len(spans) && spans[i].start < cur.end; i++ {
			cur.end = max(cur.end, spans[i].end)
		}
		n += allocSize(cur.end - cur.start)
	}
	return n
}

// sizeClasses are the block sizes of the Go allocator up to 32 KiB, from
// SizeClassToSize in internal/runtime/gc/sizeclasses.go of Go 1.27.4.
var sizeClasses = [...]uintptr{
	8, 16, 24, 32, 48, 64, 80, 96, 112, 128, 144, 160, 176, 192, 208, 224, 240, 256, 288, 320, 352, 384, 416, 448,
	480, 512, 576, 640, 704, 768, 896, 1024, 1152, 1280, 1408, 1536, 1792, 2048, 2304, 2688, 3072, 3200, 3456,
	4096, 4864, 5376, 6144, 6528, 6784, 6912, 8192, 9472, 9728, 10240, 10880, 12288, 13568, 14336, 16384, 18432,
	19072, 20480, 21760, 24576, 27264, 28672, 32768,
}

// allocSize returns the bytes that the Go allocator takes for a block of n bytes.
func allocSize(n uintptr) int64 {
	if n == 0 {
		return 0
	}
	if n > sizeClasses[len(sizeClasses)-1] {
		const page = 8192
		return int64((n + page - 1) / page * page)
	}
	i, _ := slices.BinarySearch(sizeClasses[:], n)
	return int64(sizeClasses[i])
}
