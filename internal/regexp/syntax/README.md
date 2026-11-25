# internal/regexp/syntax

Copy of the Go standard library package `regexp/syntax` from Go 1.27.4 (`src/regexp/syntax`), under the Go license in `../LICENSE`.

Edits to the copied files:

- `parse.go` and `parse_test.go`: `//go:build go1.25`, because `unicode.CategoryAliases` and `unicode.Cn` need Go 1.25 and the module's `go` line is 1.21.
- `budget.go` is new: `Budget` bounds the size of the program and the runes of the parse tree of one pattern below the limits of Go, and `Budget.Parse` parses within them. `parser` has `maxSize` and `maxRunes` fields in place of the constants.
- `parse.go`: `parse` checks the size of the whole parse tree before it returns, by the new `checkFinalSize`. The sizes that `checkSize` keeps while parsing can be too small, because `maybeConcat` appends runes to a literal whose size is kept, and `checkSize` starts only after enough nodes are made. So the standard library accepts `x(?:a…){1000}` with a literal of 8000 runes, a pattern of 8 KB, and compiles it to 8 million instructions, about 900 MB, beyond its own limit of 3.3 million. This copy rejects it with `ErrLarge`.
- `stdlib_test.go` and `size_test.go` are new.
- Parsing, simplifying and compiling charge `Budget.Meter`, a `steps.Meter` of the module, so that their time is bounded by the steps they charge, about 12 ns per step at most on the patterns of `steptime_test.go`, with GOGC=100 and with GOGC=10. `Budget.Simplify` and `Budget.Compile` are `Regexp.Simplify` and `Compile` with a meter. When the meter runs out, the charge panics, and the panic passes through the recover of `parse`, so that an exhausted budget never comes back as the error of an invalid expression. The charges:

  | Work | Steps |
  |---|---|
  | `parse`, for each loop that reads the pattern once | 1 + its length in bytes |
  | `literal` | 1 |
  | `minFoldRune` | 1 per `unicode.SimpleFold` |
  | `newRegexp`, also for the walks of each node by `MaxCap`, `CapNames` and `checkHeight` | 2 |
  | `maybeConcat` merge of literals | 1 per 16 runes appended, plus 1 |
  | `collapse` | 1 per subexpression appended, hoisted ones included |
  | `calcSize`, `calcHeight` | 4 per call |
  | `repeatIsValid` | 1 per call |
  | `factor` | 4 per subexpression, 1 per 8 runes of a common prefix compared, 1 per 16 runes copied |
  | `removeLeadingString`, `removeLeadingRegexp` | 1 per call, 1 per 16 runes, 1 per 4 subexpressions |
  | `equal`, which is `Regexp.Equal` with a meter | 1 per pair of nodes, 1 per 16 runes |
  | `mergeCharClass`, `matchRune` | 1, and 1 per 16 runes |
  | `appendRange`, through which folding, tables, negation and merging append | 1 per call |
  | `appendTable`, `appendNegatedTable` | 1 per table entry, 1 per rune of an entry with a stride |
  | `appendNegatedClass`, `negateClass` | 1 per 16 runes, plus 1 |
  | `cleanClass`, before it sorts n ranges | n·⌈log₂ n⌉ + 1 |
  | `parseNamedClass`, the search for `:]` | 1 per 8 bytes searched, plus 1 |
  | `simplify` | 1 per call, 2 plus 1 per subexpression for each capture, concatenation and alternation visited, 1 per subexpression of a repeat built, 2 per node built for a repeat or a unary operator |
  | `compiler.compile` | 1 per node |
  | `compiler.inst`, also for the later walks of the program by the `regexp` package | 8 per instruction |
  | memory allocated: a new `Regexp`, the array that a slice of runes, nodes or instructions grows to, the runes of a pattern parsed with `Literal`, the copy of a short rune table, and a new key of the size or height map, counted as 40 bytes | 1 per 8 bytes |

  The garbage collector pays for allocated memory later, outside the code that allocated it, so its charge is made where the memory is allocated. With GOGC=10 and a small heap, a pattern that allocates 27 bytes per step would take 65 ns per step without this charge.

  `Regexp.String`, `Prog.String` and the alias tables that `unicodeTable` builds once are not charged. `Regexp.Equal`, `Regexp.Simplify` and `Compile` charge nothing. `appendRange`, `appendLiteral`, `appendFoldedRange`, the other `append` functions of classes, `cleanClass`, `cleanAlt`, `negateClass`, `mergeCharClass`, `matchRune`, `minFoldRune` and `repeatIsValid` take the meter as their last parameter, so `TestAppendRangeCollapse` in `parse_test.go` passes `nil`.
- `parse.go`: `parseClass` cleans the class it builds whenever the class has grown by more than 1024 runes and its own cleaned length since it was last cleaned. Otherwise `[\pL\pL…]` keeps 1292 runes per `\pL` until the end of the class, and a pattern of 60 KB allocates 600 MB. A cleaned class is the same set, so the class that `parseClass` returns does not change. `class_test.go` is new.
- `compile.go`: the instructions of a literal or a class whose runes are stored in `Rune0` of its node get a copy of the runes, one per node, from the new `compiler.runes`, which charges 4 steps for it. Otherwise a program keeps each such node, 112 bytes, for one or two runes.
- `meter_test.go` and `steptime_test.go` are new. `TestStepTime` runs with GOGC=10 and fails when a pattern takes more than 40 ns per step, and with `JSONSCHEMA_STEP_COST=1` prints the time per step of each pattern. `TestAllocationsCharged` fails when a pattern allocates more than 8 bytes per step.
