# internal/regexp

Copy of the Go standard library package `regexp` from Go 1.27.4 (`src/regexp`), under the Go license in `LICENSE`.

Edits to the copied files:

- `regexp.go`: `//go:build go1.23`, because its iterators need Go 1.23 and the module's `go` line is 1.21.
- `exec_test.go`: `testenv.Builder()` replaced with `false`, because `internal/testenv` is not importable here.
- `example_test.go`: imports this package instead of `regexp`.
- Files not copied: `testdata/testregex.c`.

Later edits are listed in commits of this directory.
