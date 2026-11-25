# internal/regexp/syntax

Copy of the Go standard library package `regexp/syntax` from Go 1.27.4 (`src/regexp/syntax`), under the Go license in `../LICENSE`.

Edits to the copied files:

- `parse.go` and `parse_test.go`: `//go:build go1.25`, because `unicode.CategoryAliases` and `unicode.Cn` need Go 1.25 and the module's `go` line is 1.21.
- `budget.go` is new: `Budget` bounds the size of the program and the runes of the parse tree of one pattern below the limits of Go, and `Budget.Parse` parses within them. `parser` has `maxSize` and `maxRunes` fields in place of the constants.
- `parse.go`: `parse` checks the size of the whole parse tree before it returns, by the new `checkFinalSize`. The sizes that `checkSize` keeps while parsing can be too small, because `maybeConcat` appends runes to a literal whose size is kept, and `checkSize` starts only after enough nodes are made. So the standard library accepts `x(?:a…){1000}` with a literal of 8000 runes, a pattern of 8 KB, and compiles it to 8 million instructions, about 900 MB, beyond its own limit of 3.3 million. This copy rejects it with `ErrLarge`.
- `stdlib_test.go` and `size_test.go` are new.
