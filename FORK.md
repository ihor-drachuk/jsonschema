# Fork notes: branch `http-memory`

This branch is upstream `boon` plus fixes meant for upstream and a step budget for compiling untrusted schemas and validating untrusted values. Module path and requirements are unchanged.

## Commits meant for upstream

They keep every verdict and error text of `boon` and only make validation correct and fast.

- `writeHash` hashes the number sign and the lengths of strings, arrays and objects, so that `uniqueItems` no longer compares most items with each other.
- Numbers are compared in decimal form, so that `1e999999` costs as much as `1e9`. Text that `big.Rat` rejects is still rejected.
- `unevaluatedProperties` and `unevaluatedItems` record only what was evaluated, instead of copying every key of the value per visit.
- `anyOf`, `oneOf` and `contains` decide their verdict in boolean mode first and build errors only when the keyword fails.
- A visit allocates nothing in most cases.
- A long `enum` is indexed by hash.
- `Schema.ValidateMax(v, n)` stops collecting errors when a list of causes holds `n` of them.
- Checking a deep schema against its metaschema no longer builds a JSON pointer per value, which took seconds for a schema nested 1000 levels deep.

## API of this branch

```go
type Meter struct{ /* unexported */ }

func NewMeter(budget int64) *Meter
func (m *Meter) Spent() int64

func (c *Compiler) CompileBudget(loc string, m *Meter) (*Schema, error)
func (sch *Schema) ValidBudget(v any, m *Meter) (bool, error)
func (sch *Schema) ValidateLimits(v any, m *Meter, lim Limits) (*ValidationError, error)

type Limits struct {
	MaxLeaves int // leaf errors kept when above 0; all of them with 0 or less
}

type BudgetError struct {
	Budget int64 // budget of the Meter
	Spent  int64 // Spent() of the Meter when the call stopped
}

var ErrBudgetExhausted error // errors.Is(err, ErrBudgetExhausted) for every *BudgetError

func (c *Compiler) UsePatternLimits(lim PatternLimits)
func (sch *Schema) PatternBytes() int64

type PatternLimits struct {
	MaxInst        int   // instructions of the program of one pattern
	MaxRunes       int   // runes in the parse tree of one pattern, as Go counts them: up to 3 per rune of a literal
	MaxSchemaBytes int64 // memory of the patterns compiled by one call of Compile or CompileBudget
}

type PatternLimitError struct {
	Location string
	// unexported: the limits, which the text of the error prints
}

var ErrPatternTooLarge error // errors.Is(err, ErrPatternTooLarge) for every *PatternLimitError
```

One `Meter` is meant for one request: every call given it spends from its budget, and `Spent` is the sum of their steps. `NewMeter` with a budget of 0 or less, and the zero `Meter`, are exhausted from the start. A call given an exhausted `Meter` returns a `*BudgetError` at once and charges nothing, so that its `Spent` is that of the `Meter`. A `Meter` is never reset and is not safe for concurrent use. A nil `*Meter` panics.

`ValidateLimits` returns `(nil, nil)` for a valid value, `(*ValidationError, nil)` for an invalid one, and `(nil, err)` when the verdict is unknown: a `*BudgetError`, or a `*PatternLimitError` for a value of the format `regex` over the pattern limits. `kind.ErrorsTruncated` is the last leaf of a `ValidateLimits` error when errors were left out.

`UsePatternLimits` bounds the patterns that the Compiler compiles with the internal copy of `regexp`: `pattern`, `patternProperties`, the format `regex` of a schema against its metaschema, and the format `regex` of values under `ValidBudget` and `ValidateLimits`, but not under `Validate`. A schema with a pattern over the limits makes `Compile` and `CompileBudget` return a `*PatternLimitError`, whose text holds the location of the pattern but not the pattern. The location can hold the names of `patternProperties` above the pattern, which are patterns too. One call of `Compile` compiles each distinct pattern once, for the check against the metaschema and for the keyword, and `Schema.PatternBytes` returns the memory of the patterns that the call compiled, each counted once. `MaxSchemaBytes` bounds that sum, and the parser rejects a pattern that cannot fit in what is left before it builds its program. Patterns of a `RegexpEngine` given to `UseRegexpEngine` are charged 1024 steps per byte, and no limits or sizes apply to them.

## Step costs

Validation charges a step budget for all work proportional to the size of the value or the schema:

| Work | Steps |
|---|---|
| subschema visit | 8 |
| object member in a loop over members | 2, plus 1 per `patternProperties` entry |
| `dependencies`, `dependentSchemas`, `dependentRequired` entry, `required` name | 1 |
| scope walked by the cycle check and by `$dynamicRef`, `$recursiveRef` | 1 |
| annotation merged or rolled back by `unevaluated*` | 1 |
| regexp match (internal copy of `regexp`) | 1 per thread per input position, or per instruction in the backtracker |
| regexp of another engine | length of the string |
| `enum`, `const`, `uniqueItems` | 1 per value, 1 per 64 bytes, 8 per item hashed for `uniqueItems` |
| number parse, compare, `multipleOf` | 1 per 64 digits, and for `multipleOf` 4 per word of the divisor per 18 digits |
| validation run, and each validation that `propertyNames` or `contentSchema` starts | 16 |
| instance location that is full when a child is visited | 1 per token |
| string length | 1 per 64 bytes |
| format, content encoding | 1 per byte |
| content media type | 8 per byte |
| compiling a regular expression of `format: regex` or a pattern, internal copy | the steps of `internal/regexp/syntax` (its `README.md`): 1 per byte read, 1 per range appended to a class, n·⌈log₂ n⌉ to sort n ranges, 8 per instruction, 1 per 8 bytes allocated, and the loops of parsing and simplifying. At least 1 per byte, and 26 to 34 per byte of a plain literal of about 1 KB, up to 42 of 64 KiB |
| the same with another `RegexpEngine` | 1024 per byte |
| memory of a compiled pattern under `CompileBudget` | n·⌈log₂ n⌉ for n instructions |
| error built in detailed mode | 8 plus its location length |
| `$ref` cycle error in detailed mode | 8 per scope of the chain, plus 1 per 64 bytes of its locations times the chain length |

`CompileBudget` charges the same work while it checks the schema against its metaschema, and also 8 per compiled subschema plus 1 per 8 bytes of its location, the compiling of each pattern once, and the cost of building the exact value of a number keyword.

The charge that exhausts the budget panics, and the entry point recovers it into a `*BudgetError`, so that no more work is done. The panic crosses the frames of extensions, when they call `ValidatorContext` methods. When extension code recovers the panic itself, the entry point still returns a `*BudgetError`. A custom `RegexpEngine`, formats and extension code cannot be stopped inside a call.

Garbage collection is charged only in `internal/regexp/syntax`, 1 step per 8 bytes allocated, because its time grows when the heap is small or `GOGC` is low: compiling patterns would take up to 65 ns per step at `GOGC=10` without that charge. The rest of validation allocates little, but its time per step is measured at `GOGC=100` only. So a service should not run with `GOGC` below 100, or with a `GOMEMLIMIT` close to its live heap, which makes the collector run as often.

The costs are measured on the probes of `TestStepCost`: draft 2020-12 with format and content assertions on, the internal `regexp` copy, and no extensions. A cost that is not measured on a probe is set high, so that a check of unknown cost is charged too much rather than too little; this is why every format and content encoding costs 1 step per byte. The probes include 64 KiB of the patterns that cost the most to compile, as values of `format: regex` and as schemas under `CompileBudget` with the pattern limits of the service, and `TestStepTime` of `internal/regexp/syntax` checks their families on their own. On a Core Ultra 9 275HX a run of 1M steps or more takes at most 12.3 ns per step. The slowest probe, 64 KiB of patterns with case folding of wide ranges, spends a budget of 64M steps in 0.86 s. Run it with `JSONSCHEMA_STEP_COST=1 go test -run TestStepCost`.

The regular expressions of schemas are compiled by an internal copy of `regexp` and of `regexp/syntax` that charge their work. See `internal/regexp/README.md` and `internal/regexp/syntax/README.md`. The copy of `regexp` has no one-pass matcher, because for an anchored pattern it copies the table of a character class into every instruction: `^\pL{990}` keeps about 9 MB. `PatternBytes` counts what a compiled pattern keeps, as the Go allocator rounds each block: the array of its instructions, the rune arrays they point into, each array once, and the rest of the compiled pattern, about 550 bytes for `^a$`. `TestRetainedMemoryOfCompiledPattern` checks it against the heap. The copy of `regexp/syntax` rejects a program larger than the limit of Go, 3.3M instructions, which the standard library compiles for a pattern such as `x(?:a…){1000}` with a literal of 8000 runes, about 900 MB.

The checks of a schema against its metaschema under `CompileBudget` keep at most 32 leaf errors, and unlike `ValidateLimits` they add no `kind.ErrorsTruncated` leaf for the errors left out.

The budget counts steps and never reads a clock, so that the verdict depends on the schema and the value, not on the load of the machine. So the bound on time holds only as far as the costs are right: work that is charged less than it costs, at a place that no probe covers, takes more than 12.3 ns per step, and a budget of 64M steps then takes 64M times its real time per step. `TestStepsPerUnit` fails when one of the main costs of the table is lowered, and `minProbeSteps` when a probe loses about half of its steps; neither checks that a cost matches its time.

## Code style

The fork keeps the style of upstream, line length included, so that its commits can go upstream unchanged.

## Known limits

- Steps can differ between runs, because a loop over the members of an object stops at its first error and map order is random. This holds for a valid value too, when a branch of `anyOf`, `oneOf`, `not`, `if` or `contains` fails on it. So near the limit the same value can get a verdict on one run and a `*BudgetError` on another.
- Under a step budget, the `Got` value of a number error is cut to its first 40 digits, with the exponent clamped to ±400, when the exact value would have more than 4096 digits or a larger exponent.
- The index of a long `enum` is built at compile time. It is not rebuilt when an element of `Enum.Values` is changed in place.
- `ValidateLimits` counts only leaf errors of detailed validation. An extension that drops the errors of a subschema it validated can make it return nil for an invalid value.
- An extension that keeps its `ValidatorContext` after a budgeted run, and calls it later, can get the panic of the spent budget outside any recovery.
- The internal copies of `regexp` and `regexp/syntax` need Go 1.25 or later to build.
- The steps of a pattern with Unicode classes or case folding depend on the Unicode tables of the Go release that builds the module, and the bytes of `PatternBytes` on its allocator.
- The parser estimates the size of a program from its parse tree, so that a pattern near `MaxInst` can be rejected although its program would fit.
- A pattern of a property name over the limits is reported at the location of its object, not of its name.
- A value of `format: regex` over the pattern limits stops validation with a panic that `ValidBudget` and `ValidateLimits` recover into a `*PatternLimitError`. Unlike the panic of the budget, an extension that recovers it gets a verdict in place of the error.
- `CompileBudget` does not charge the parsing of `$id` and `$schema` URLs and the split of a JSON pointer into its tokens, and charges two loops over the resources of a schema as one. So a schema with a 1 MiB `$id`, or a schema nested thousands of levels deep, costs up to about 180 ns per step.
- In boolean mode a branch that fails on `type`, `const`, `enum` or a `false` schema allocates nothing, but a branch that fails on another keyword allocates at least once: its error kind and its list of errors, and more for keywords such as `propertyNames` that start a validation of their own.
- Compiling looks a subschema up in its queue by a linear search. So the steps of `CompileBudget` grow with the square of the number of subschemas: a schema with 50,000 `properties` needs about 2.5G steps.
