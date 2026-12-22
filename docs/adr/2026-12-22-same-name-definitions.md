# A bare name with several definitions is refused

Status: ACCEPTED 2026-12-22, owner go-ahead 2026-12-22 (relayed by the coordinator).

## Problem

`card`, `change-plan` and `affected` answered a bare `Parse`, defined in packages `a` and `b`, with the smallest id and
said nothing: an agent could edit the wrong function.

## Decision

The member-name rule now applies to exact labels too: several definitions (distinct label and file) refuse with the
list and exit 1; `--fuzzy` takes the first; a non-test definition hides test ones; the asked letter case hides others.
The index path declines a bare name defined in several files, so the full path decides. Refusing was chosen over
"answer with 'also defined at'": the hermetic golden passes with it, and it matches the member-name case.

## Same rule elsewhere (added the same day, same go-ahead)

- A qualified label (`Client.get` in two files, a C# partial class) is refused the same way. This replaces the
  "deterministic pick" of ADR 2026-12-22-bare-member-name-resolve for labels defined in several files.
- `verify` reports `ambiguous` (listing the ids) and exits 1, as for any claim that does not hold.
- `path` refuses without offering `--fuzzy`, which it does not take: pass the id.
