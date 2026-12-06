# ADR 52 (DRAFT): compression as its own install, global or per project, with clean removal

Status: DRAFT. Waiting for the owner's agreement before any code (CLAUDE.md change flow). Builds on ADR 39 (recoverable compression), ADR 40 (hooks), ADR 42 (auto install), ADR 49 (Claude persistedOutputPath), ADR 50 S1 (Devin PostToolUse), ADR 51 (smart preview), and session-stats.

## Problem
Output compression works in any directory, whether or not there is a repo or a graph. The hooks are user-level (`~/.claude/settings.json` Bash PostToolUse, `internal/skills/hooks.go:205`; `~/.config/devin/config.json` exec PostToolUse, `hooks.go:196`). Artifacts live under the store root, not in a repo (`internal/compress/artifact.go:14`). The packaging, however, ties compression to the knowledge-graph product:
- `install --compress` exists, but `uninstall` has no `--compress`. The only way to remove compression is to remove skills, the graph pointer hooks and the global rule along with it.
- There is no per-project scope.
- First-run auto install bundles the skill with the hook, so a user who wants compression alone gets the graph skill as well.
- Nothing lists every file compression touched, so removal can't be checked.

## Scope
Claude Code and Devin only: they are the two hosts verified to honour a PostToolUse output replacement. Codex and Copilot get no compression until a replaceability spike proves they can take it. Input compression (file reads, search and MCP results) joins this same command set later, per host, after its own spike (ADR 50).

## Decision (proposed, revised 2026-11-27 after owner feedback: no new "compress" verb, the answer can come from config)
1. **No new top-level verb.** Keep `install` / `uninstall` and give them parts named as plain words, the same way `--skills` / `--hooks` narrow scope today:
   - `ctxo install` installs everything detected (asks first, see 3).
   - `ctxo install compress` / `ctxo uninstall compress` handles output compression only.
   - `ctxo install skills`, `ctxo install rule` (the global CLAUDE.md/AGENTS.md rule) and `ctxo install graph-hooks` handle the others.
   - `--skills` / `--hooks` / `--compress` stay as aliases.
   - `ctxo status` (new, read-only) lists every part, host and scope, with paths. `status --json` is the machine form.
2. **Scope**: `--global` (user-level files: `~/.claude/settings.json` Bash, `~/.config/devin/config.json` exec) or `--project` (Claude `.claude/settings.local.json`, uncommitted; Devin only after a spike shows a project config honours PostToolUse). Host flags `--claude` / `--devin`. Compression is for Claude Code and Devin only.
3. **Where the answer comes from, first match wins**:
   1. Flags.
   2. Config, so nothing is asked again:
      - repo `.ctxoptimize/config.json`: `"install": {"compress": "project"|"global"|"off"}`
      - global `~/.config/ctx-optimize/config.json`: same key (machine-wide default)
      - set by `ctxo config install.compress global`, which is audited like every config set
   3. A question, only at a terminal: "Compress command output for Claude Code: [g]lobal, [p]roject, [s]kip?" It shows the exact file before writing, and saves the answer to the global config so it isn't asked twice.
   4. No terminal (CI, a script, an agent's shell) and nothing above: no change. It prints the one command to run, and the exit code is non-zero only when the part was asked for by name.
4. **Clean removal**: `uninstall compress` removes only hook entries whose command is exactly ours. It leaves no empty event, group or file we didn't create, keeps user entries, file mode and symlinks, and is idempotent. `--purge` also deletes `<store-root>/artifacts/` and `compress.ndjson`, after listing them. It never touches the graph store.
5. **Both scopes installed**: install warns, and the hook passes an already-compressed output through unchanged, so nothing compresses twice.
6. **Auto install (ADR 42)**: compression is never silent. It follows rule 3 (config, else ask at a terminal, else skip).
7. **Audit**: every install and uninstall writes audit.ndjson (actor, action, path, before/after sha256).

## Open questions for the owner
1. Should `--purge` be its own flag (proposed), or the default?
2. Part names: `compress`, `skills`, `rule`, `graph-hooks`. Good enough, or better words?
3. Devin `--project`: spike first (proposed), or global-only for Devin now?

## Tests (planned)
- Install and uninstall round-trip, global and project, for both hosts: the settings files are byte-identical to before when we created nothing, and our file is removed when we created it.
- User hooks and groups survive, symlinked settings stay a symlink, file mode is preserved.
- `--purge` removes only artifacts and compress.ndjson, never the graph store.
- `status --json` is golden-pinned before and after.
- The double-install warning fires, and the hook passes an already-compressed output through unchanged.
- E2E (ctx-optimize0test): install --project, check a Claude session compresses, uninstall, check it no longer does, and check the files are clean.
