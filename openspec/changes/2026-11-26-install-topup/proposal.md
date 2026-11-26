# ADR 46 — install top-up for clients installed later (ADR 42 follow-up)

Status: owner-directed via CEO 2026-11-26 (overnight $0 queue, item 2).
Review round 1: NO-GO on install-then-uninstall (fixed: install and uninstall record detected clients in seen), empty stamp (ignored), unreadable global config (skip).

## Decision
After first run, a verb that passes the first-run gates (terminal, not CI, opt-out env unset, known verb) detects clients again. A skill dir for a detected client that the stamp has not seen, and that holds no SKILL.md, gets the skill written; the stamp records it in `seen`. Hooks are NOT written (they edit user config; the notice points at `ctx-optimize install`). A dir in `seen` or `paths` is never re-added, so `uninstall` still sticks (the stamp survives uninstall by design). Legacy stamps without `seen` use `paths`. An explicit machine-global `skills` setting disables top-up. No write when nothing changed.
## Tests
TestTopUpAddsLaterClientButRespectsUninstall, TestTopUpSuppressedWithoutTerminalOrWithOptOut; existing first-run tests unchanged.
