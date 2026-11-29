# Port Python's textwrap to Go

Package `textwrap` (import path `fx/textwrap`, directory `textwrap/`) is a faithful port of the
`wrap`, `fill`, `dedent`, `indent` and `shorten` functions of `python/textwrap.py` (CPython stdlib
copy, read it: it is the specification). Behaviour must match Python **exactly** for the default
options: `expand_tabs=True` (tabsize 8), `replace_whitespace=True`, `drop_whitespace=True`,
`break_long_words=True`, `break_on_hyphens=True`, `fix_sentence_endings=False`, empty indents,
`max_lines=None` (Shorten uses `max_lines=1`).

## API

```go
func Wrap(text string, width int) []string
func Fill(text string, width int) string          // strings.Join(Wrap(...), "\n")
func Dedent(text string) string
func Indent(text, prefix string) string           // prefix added to lines that are not whitespace-only
func Shorten(text string, width int, placeholder string) string
```

`Shorten` collapses all whitespace runs to one space (after trimming), then wraps with `max_lines=1`
and the given placeholder (Python's default placeholder is `" [...]"`; the caller passes it).

## Rules that matter

- Lengths are in code points (runes), not bytes. `expandtabs` columns also count code points and reset
  after `\n` and `\r`.
- Recognised whitespace is only ASCII: `\t \n \v \f \r` and space. Python's `wordsep_re` hyphen/em-dash
  splitting uses lookbehind/lookahead, which Go's `regexp` lacks: hand-roll it (a tokenizer is fine).
- Wrap with an empty/whitespace-only text returns an empty slice; Fill returns `""`.
- Wrap/Fill with `width <= 0`, or Shorten with a placeholder too large for the width: Python raises
  `ValueError`; a Go panic is acceptable (the tests never exercise it).
- `Indent` splits lines like `str.splitlines(True)` for `\n`, `\r\n` and `\r` only.
- `Dedent`: common margin is computed over non-blank lines on spaces and tabs only (a tab never equals
  spaces); whitespace-only lines become empty lines.

## Scope restriction (test vectors)

The hidden test vectors were produced by running the real Python functions on 120+ inputs (tabs,
hyphens, em-dashes, long words, unicode letters, indented blocks, empty strings). They are restricted to
what a faithful port can reproduce with plain code: text uses ASCII whitespace only (no ` `,
` `, `\x1c`-`\x1f`, `\x85`), `\w` means Unicode letters, decimal digits and `_` (no combining
marks or other-numeric characters), and no error cases.
