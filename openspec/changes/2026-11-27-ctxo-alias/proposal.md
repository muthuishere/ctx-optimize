# ADR — `ctxo`, the short alias

Status: ACCEPTED (owner approved the idea 2026-11-27), implemented on feat/ctxo-alias.

## Problem
`ctx-optimize` is long to type and long in every agent transcript. The brand and canonical name stay `ctx-optimize`; we want `ctxo` to run the exact same binary on macOS, Linux and Windows.

## Decision
One binary, one behaviour; `ctxo` is only another name on PATH. Nothing branches on `os.Args[0]` (verified: the only executable lookups are `os.Executable()` for update, autosync and the companion sibling — all keep working through the alias, see below). Help text keeps saying `ctx-optimize`.

Per channel:
- **npm**: a second `bin` entry `ctxo` → the same `bin/ctx-optimize.js` launcher. npm makes the symlink on unix and `ctxo.cmd`/`ctxo.ps1` shims on Windows. No admin, no postinstall.
- **Release archives / standalone**: archives stay unchanged (no second 40 MB copy). `ctx-optimize install` creates the alias beside the resolved binary: a relative symlink `ctxo → ctx-optimize` on unix, a `ctxo.cmd` shim (`@"%~dp0ctx-optimize.exe" %*`) on Windows (symlinks there need admin/developer mode; a .cmd needs neither). An existing `ctxo` that is not ours is never overwritten. Skipped for npm installs (npm owns the shim). Best effort: an unwritable dir prints a hint, never fails install.
- **update**: the swap renames a new file onto `ctx-optimize`; a relative symlink / %~dp0 shim follows it. `update` already resolves symlinks of `os.Executable()`, so running `ctxo update` swaps the real binary, never the link. After the swap `update` re-ensures the alias.
- **go install**: documented: `ln -s ctx-optimize "$(go env GOPATH)/bin/ctxo"` or just run `ctx-optimize install`.

Compression: `BypassCommand` recognises `ctxo` (bare, path-qualified, `.exe`/`.cmd`, via env/npx wrappers) so our own output is never compressed. Hook commands we write keep the canonical `ctx-optimize hook …` text.

## Rejected
Hardlinks (break on cross-device, and the atomic swap replaces only one name — the alias would keep the old version); a second copy in archives (size, and update would have to swap both).
