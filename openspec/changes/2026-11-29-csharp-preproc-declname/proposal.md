# ADR: a directive between a name and its body must not name the declaration (issue #16)

## Problem
`public abstract partial class JsonReader\n#if HAVE_ASYNC_DISPOSABLE\n : IAsyncDisposable\n#endif\n{` is emitted as
`Newtonsoft.HAVE_ASYNC_DISPOSABLE`; 48 `JsonReader` members hang off a class that does not exist.

## Measured evidence
Dumping the tree-sitter C# parse of the declaration shows the class name is NOT an `identifier`:
the grammar lexes `JsonReader\n#if` as one anonymous (empty-typed) token whose only child is the `#if` token.
The next named `identifier` is the directive's symbol, so `declName` (shallowest name-typed child) picked it.
A "skip preproc_* kinds" fix would not work: there is no preproc_* node here, and the real name is inside the mangled token.

C and C++ (fixture in `internal/extract/code/preproc_decl_test.go`): the name trap does NOT reproduce.
`struct point\n#ifdef X ... #endif\n{` keeps `point`; `class Shape\n#if..#endif\n{` keeps `Shape`.
Separate, unfixed grammar limit: tree-sitter-cpp cannot parse a directive in a class header, yields a bare
`class Shape` and loses the body's methods. Not in scope; needs a grammar pack, not a declName change.

## Decision
In `declName`'s default branch, a depth+1 anonymous token whose first child is a `#…` directive token supplies the
name from the byte range before that child (trimmed). Structural (node shape + byte offsets), no name-shape heuristic.

## Tests
- `TestPreprocBetweenNameAndBody` (hermetic): C# class and member qualify under `JsonReader`; no node carries a directive symbol; C/C++ names stay correct.
- Corpus tier on pinned Newtonsoft.Json 13.0.3 and linux v6.9: counts and judged score before/after in the commit message.
