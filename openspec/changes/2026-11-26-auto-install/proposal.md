# ADR 42 — automatic install by client detection (amends ADR 2026-08-15 D1)

Status: owner-agreed 2026-11-26 (via CEO). Issue #28. Spike: docs/spikes/28-auto-install.md.

## Decision
1. **One skill copy per detected client.** `~/.claude/skills` for Claude Code, Devin and Copilot (all read it); `~/.agents/skills` only for a client that reads `.agents` and not `.claude` (Codex). Never both just for Devin: verified with a throwaway `$HOME` per case that Devin reads both dirs and lists a skill present in both twice.
2. **Detection** is PATH-based (`claude`, `devin`, `copilot`, `codex`), plus an existing `~/.claude` for Claude Code launched from an IDE. Nothing detected: first run writes nothing and leaves no stamp. An explicit machine-global `skills` setting (CLAUDE/AGENTS/ALL) wins over detection. A client with no binary on PATH is repaired with `ctx-optimize install --claude|--codex`.
3. **First run may register a SessionStart hook** (`ctx-optimize hook session-start`) in `~/.claude/settings.json` when Claude Code or Devin is present (Devin reads that file). Constraints: fixed text only (a varying value re-writes the cached prefix, #35); written only if the file parses (otherwise abort and leave it untouched); follows a symlinked settings.json and keeps its mode; merged without touching any user entry; removed by `uninstall`; named in the announcement and recorded in the stamp. **No Codex hook on first run** (Codex needs a one-time trust step first run cannot perform). Hooks that change tool output (compression) and anything that spends money stay opt-in.
4. **Devin compaction** (verified, 2026.8.18): SessionStart does not re-fire after `/compact`, PostCompaction's own `additionalContext` is ignored, and `preserve_on_compaction` rules do not survive. Verified path: a PostCompaction hook (`hook post-compaction`) writes a flag; the next UserPromptSubmit (`hook pointer`) injects the fixed pointer once and clears it. **Owner go 2026-11-26:** first run (when `devin` is on PATH) and `install` register both in Devin's `~/.config/devin/config.json` (XDG_CONFIG_HOME aware) under the settings.json rules: only if it parses, user entries kept, symlink followed, mode kept, named in the announcement and stamp, removed by `uninstall`. The announcement also tells users that a client installed later needs `ctx-optimize install`.
5. Explicit `install` uses the same client-to-directory map.

## Not changed
Skill install stays idempotent, atomic and uninstallable; prompt hooks, CI/TTY/opt-out gates and the `CTX_OPTIMIZE_NO_AUTO_INSTALL` switch are as before. The stamp is still once-only: a client installed later needs `ctx-optimize install` (documented limitation; a top-up is a possible follow-up).

## Tests
`internal/app/firstrun_detect_test.go` (per-client matrix, no-client, explicit-setting-wins, SessionStart once/user entries kept/mode/announcement/stamp, unparseable settings untouched, symlink, no Codex hook, uninstall), `hook_test.go` (Devin one-shot pointer).
