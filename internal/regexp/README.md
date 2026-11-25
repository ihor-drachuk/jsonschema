# internal/regexp

Copy of the Go standard library package `regexp` from Go 1.27.4 (`src/regexp`), under the Go license in `LICENSE`.

Edits to the copied files:

- `regexp.go`: `//go:build go1.23`, because its iterators need Go 1.23 and the module's `go` line is 1.21.
- `exec_test.go`: `testenv.Builder()` replaced with `false`, because `internal/testenv` is not importable here.
- `example_test.go`: imports this package instead of `regexp`.
- Files not copied: `testdata/testregex.c`.
- `exec.go`: `find` calls the new `findMeter`, which charges a `steps.Meter`: 1 per call plus 1 per 64 bytes of input, and in the NFA 1 per thread run at each input position. `machine` has a `meter` field. The new `MatchStringMeter` is `MatchString` with a meter.
- `backtrack.go`: `bitState` has a `meter` field. `backtrack` charges 1 per 2048 bits of the visited vector it clears and 1 per start position, and `tryBacktrack` 1 per instruction run.
- `meter_test.go` and `memory_test.go` are new.
- `regexp.go`: the new `CompileBudget` compiles within a `syntax.Budget`: a meter for the steps of parsing, simplifying and compiling, and limits of the size of the program. `compile` calls the new `compileBudget` with the zero `Budget`. When the meter runs out, `CompileBudget` panics as the meter does. Compiling charges 16 steps more for the `Regexp`.
- `size.go` is new: `Regexp.Size` returns the memory that a compiled `Regexp` keeps, counted as the Go allocator rounds each block. It counts the rune arrays that the instructions point into by the union of their address ranges, because the instructions of a literal slice one array. `memory_test.go` checks it against the heap.
- `regexp.go`, `exec.go`, `backtrack.go`, `all_test.go`, `exec_test.go` and `memory_test.go` import the copy of `regexp/syntax` in `syntax/` instead of the standard library package, so the package needs Go 1.25 to build, as that copy does.
- The one-pass matcher is removed: `onepass.go` and `onepass_test.go` are not copied, `Regexp` has no `onepass` and `prefixEnd` fields, `compile` does not build a one-pass program, and `find` does not run one. For an anchored regexp the one-pass program copies the table of a character class into every instruction that uses it, so that `^\pL{990}`, a pattern of 9 bytes, kept about 9 MB. Without it, anchored regexps run on the backtracker or the NFA, which keep one table per class. So `LiteralPrefix` of an anchored regexp is empty, as `TestLiteralPrefix` expects. `TestOnePassCutoff`, the one-pass check of `BenchmarkMatch_onepass_regex` and the mention of one-pass in the header of `backtrack.go` are removed.
