# internal/regexp/syntax

Copy of the Go standard library package `regexp/syntax` from Go 1.27.4 (`src/regexp/syntax`), under the Go license in `../LICENSE`.

Edits to the copied files:

- `parse.go` and `parse_test.go`: `//go:build go1.25`, because `unicode.CategoryAliases` and `unicode.Cn` need Go 1.25 and the module's `go` line is 1.21.

Later edits are listed in commits of this directory.
