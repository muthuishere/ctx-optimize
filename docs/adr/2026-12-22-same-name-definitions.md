# A bare name with several definitions is refused

Status: built 2026-12-22 on the coordinator's instruction (the bug and both options specified there).

## Problem

`card`, `change-plan` and `affected` answered a bare `Parse`, defined in packages `a` and `b`, with the smallest id and
said nothing: an agent could edit the wrong function.

## Decision

The member-name rule now applies to exact labels too: several definitions (distinct label and file) refuse with the
list and exit 1; `--fuzzy` takes the first; a non-test definition hides test ones; the asked letter case hides others.
The index path declines a bare name defined in several files, so the full path decides. Refusing was chosen over
"answer with 'also defined at'": the hermetic golden passes with it, and it matches the member-name case.

## Not covered

- A qualified label (`Client.get` in two files) keeps the deterministic pick (ADR 2026-12-22-bare-member-name-resolve).
- `verify` still reports `ok` with the first match.
- `path` refuses too, but has no `--fuzzy` although the message offers it: pass the id.
