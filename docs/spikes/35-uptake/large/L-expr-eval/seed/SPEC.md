# expr: arithmetic expression evaluator

Implement Go package `expr` in directory `expr/` (import path `fx/expr`, standard library only):

```go
func Eval(src string, vars map[string]float64) (float64, error)

type SyntaxError struct {
	Pos int    // 0-based BYTE offset of the offending character/token in src
	Msg string
}
func (e *SyntaxError) Error() string

var ErrDivZero     = errors.New(...) // division by zero
var ErrUnknownVar  = errors.New(...) // variable not in vars
var ErrUnknownFunc = errors.New(...) // function name not known
```

Errors may be wrapped (`fmt.Errorf("...: %w", ErrX)`); callers use `errors.Is` / `errors.As`. `vars` may be nil.

## Language

- Numbers: decimal literals `12`, `3.5`, `.5`, with optional exponent `1e3`, `2.5e-2`, `1E+2` (an `e`/`E` is part of the number only when followed by digits, optionally signed).
- Identifiers: `[A-Za-z_][A-Za-z0-9_]*`. An identifier whose next token is `(` is a function call; otherwise it is a variable. Names are case-sensitive.
- Operators, lowest to highest precedence: `+ -` (left assoc), `* /` (left assoc), unary `-`, `^` (right assoc). So `-2^2 = -4`, `2^3^2 = 2^(3^2) = 512`, `2^-1 = 0.5` (the exponent of `^` may itself be a unary-minus expression, `2^-1^2 = 2^-(1^2) = 0.5`), `2*-3 = -6`, `--2 = 2`. There is NO unary plus (`+1` is a syntax error).
- Parentheses group. Whitespace (space, tab, newline) between tokens is ignored.
- Functions: `sin cos sqrt abs` take exactly 1 argument; `min` and `max` take 1 or more arguments (n-ary); arguments are comma separated. Wrong argument count -> any non-nil error. `sqrt` of a negative number -> non-nil error.
- Any operation whose result is NaN or +-Inf (for example `10^400`) returns a non-nil error (not one of the sentinels above, except that division by zero is `ErrDivZero`).

## Errors

- Malformed input -> `*SyntaxError`. `Pos` is the byte offset where the problem is: an unexpected token or character is reported at its own start; a missing token at end of input (unclosed paren, dangling operator, empty input) is reported at `len(src)`. Examples: `""` -> 0, `"1 +"` -> 3, `"(1+2"` -> 4, `"1+2)"` -> 3, `"2 3"` -> 2, `"2 $ 3"` -> 2, `"*2"` -> 0, `"1 + * 2"` -> 4, `"max(1,)"` -> 6, `"sin(1"` -> 5, `"+1"` -> 0.
- Division by zero (right operand `== 0`, including `0/0`) -> `ErrDivZero`.
- Variable missing from `vars` -> `ErrUnknownVar`. Unknown function name -> `ErrUnknownFunc` (checked before its arguments are evaluated). Syntax errors are always reported before any evaluation error.

## Layout and quality bar

- Structure it as a real lexer/parser/evaluator: at least 5 non-test `.go` files in `expr/` (for example `lexer.go parser.go ast.go eval.go funcs.go errors.go`).
- Write your own tests in `expr/` (not named `accept_test.go`), at least 150 lines.
- Run `gofmt -l .`, `go vet ./...` and `go test ./...` yourself until clean.
