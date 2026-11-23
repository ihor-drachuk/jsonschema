# internal/regexp

Copy of the Go standard library package `regexp` from Go 1.27.4 (`src/regexp`), under the Go license in `LICENSE`.

Edits to the copied files:

- `regexp.go`: `//go:build go1.23`, because its iterators need Go 1.23 and the module's `go` line is 1.21.
- `exec_test.go`: `testenv.Builder()` replaced with `false`, because `internal/testenv` is not importable here.
- `example_test.go`: imports this package instead of `regexp`.
- Files not copied: `testdata/testregex.c`.
- `exec.go`: `find` calls the new `findMeter`, which charges a `steps.Meter`: 1 per call plus 1 per 64 bytes of input, and in the NFA 1 per thread run at each input position. `machine` has a `meter` field. `doOnePass` charges 1 per instruction. The new `MatchStringMeter` is `MatchString` with a meter.
- `backtrack.go`: `bitState` has a `meter` field. `backtrack` charges 1 per 2048 bits of the visited vector it clears and 1 per start position, and `tryBacktrack` 1 per instruction run.
- `meter_test.go` is new.
