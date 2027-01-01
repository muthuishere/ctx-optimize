# Blood as an embedded language

Status: built on `feat/blood-grammar`; merge is the owner's call.

## Grammar

The official [tree-sitter-blood](https://github.com/anomalyco/tree-sitter-blood) (MIT, copyright Anomaly), a generated
mirror of `editors/tree-sitter` in the compiler repo. Pinned at `5386830` in `scripts/wasm/grammars.lock`, the first
commit that carries the licence file. It is compiled into `treesitter.wasm` as language 12.

## What is extracted

| Blood | Node kind |
|---|---|
| `fn`, `fn Type.method` | function |
| `test "..."`, `prop "..."` | function, named by the string |
| `struct` | struct |
| `enum` | enum |
| `trait`, `service` | trait, interface |
| `layer` | class |
| `type`, `bundle` | type |

Members of `trait`, `service`, `layer` and `impl` blocks are named `Owner.member`. Calls are read from call
expressions. `const` items are not nodes, as in the other languages. Blood has no import statement, so there are no
import edges. `package.blood` and `workspace.blood` dependencies are read by the manifest extractor.

## Calls: what is refused

A dot call may name a free function only when the qualifier is that file's `namespace` (its last segment). Otherwise
`x.len()` would be attributed to any repo function called `len`. A refused call is an AMBIGUOUS shortlist, as for
methods. In Blood the receiver rule also holds inside one file. Tests are callers only, never call targets. A
`*_tests.blood` file counts as a test file for `change-plan` and ranking.

## How other languages stay the same

The rules Blood needs (dotted names, string names, `impl` owners, reading the callee from the tree shape) are fields
on `Lang`. Their zero value is the behaviour before this change. No shared limit was changed.

## Cost (measured 2027-01-01, Apple silicon, 18 cores, load average 45 to 52)

- Binary: 56.49 MB to 59.07 MB (+2.58 MB). The wasm grows 31.82 MB to 34.36 MB.
- `version`: 0.01 s before and after.
- First build of `linux/block`, 14 alternating runs: wall unchanged (median 0.39 to 0.45 s), CPU median 1.08 to
  1.15 s, peak memory 437 to 462 MB. Every worker holds a copy of every embedded parse table, so repos with no
  Blood pay this too.

## Rebuild check

With the other grammars at their locked commits, the graphs of eight corpora copies are byte identical before and
after. The rebuilt wasm is not byte identical to the committed one even without Blood (110 bytes).
`tree-sitter-sql` needs its parser generated with tree-sitter CLI 0.25.10; `npx` failed to run it here, so the
release binary of that version was used.

## Known limits

- A trailing block without parentheses (`xs.filter { x => x }`) parses as a member access followed by a block, so the
  call is not seen.
- `self` parameters without a type are a parse error in the grammar; Blood requires the type.
- The grammar follows the compiler's development branch; Blood is pre-alpha and may move ahead of the pinned commit.
