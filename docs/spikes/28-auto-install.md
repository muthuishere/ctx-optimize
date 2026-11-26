# Spike #28 — automatic skill install and global hook reconcile

Status: spike evidence, for independent review. No production code changed.
Date: 2026-11-26. Host: macOS arm64; Claude Code 2.1.332; Devin 2026.8.18 (Free plan); Klark 0.11.9; ctx-optimize main at 5c2559f plus unpushed #24/#26 (a4409db, aae74ad).

Labels: **V** verified at runtime on this machine, **C** read from code, **L** limitation or not tested.

## 1. Install entry points (C, V)

| Channel | What runs | Can it write `$HOME`? |
|---|---|---|
| `npm i -g @muthuishere/ctx-optimize` | optionalDependencies wrapper, **no postinstall by design** (`.goreleaser.yaml` header; ADR 2026-08-15 D0: postinstall is skipped by `--ignore-scripts` and is the shape teams block) | no |
| `go install …/cmd/ctx-optimize@latest` | Go copies a binary; there is **no package post-install hook** | no |
| GitHub Release archive / bare binary | nothing | no |
| First normal CLI invocation | `internal/app/firstrun.go` (ADR 2026-08-15 D1): installs skill + prompt hooks once, announces paths on one stderr line, off switch `CTX_OPTIMIZE_NO_AUTO_INSTALL`, skipped in CI, when stdout is not a TTY, and for `install/uninstall/update/hook/compress/read-lines/version/help` | yes, bounded |
| Explicit `ctx-optimize install` | skills, prompt hook, global rule, and (opt-in flags) `--compress`, `--session-check` | yes |

Windows: there is no root `install.cmd`/`install.ps1` in the repo (V: `ls`). The npm wrapper and first-run path are the same on Windows; `~` resolves through `os.UserHomeDir`.

**Conclusion:** the "automatic, no extra command" goal is already met by first-run for skills and the prompt hook, on every channel that runs the binary. It is *not* met by a package postinstall and must not claim to be. Raw `go install` has no hook of any kind, so the bootstrap is first run.

## 2. Where each client reads skills (V unless stated)

`devin skills paths` (V): global `~/.config/devin/skills/` and `~/.agents/skills/`; project `.devin/skills/` and `.agents/skills/`.
Claude Code: `~/.claude/skills/` and project `.claude/skills/` (C: existing installer, documented host behaviour).
Klark 0.11.9: **has no skill directory of its own.** `klark --install-skill` installs "for Claude Code and ~/.agents" (V, `klark --help`). `~/.klark` holds only `worktrees/`. There is no `~/.clark`, and no singular `~/.agent` (V: `ls`). The plural `~/.agents/skills` is the shared directory.

| Client | `~/.claude/skills` | `~/.agents/skills` | `~/.config/devin/skills` |
|---|---|---|---|
| Claude Code | reads | not read (L, host doc) | no |
| Devin | **reads** | **reads** | reads |
| Klark pane agents | whatever agent runs in the pane | same | same |
| Codex | n/a | reads | n/a |

**Duplicate discovery is real (V).** With the skill in both `~/.claude/skills` and `~/.agents/skills`, `devin skills list` prints `/ctx-optimize` **twice**. Today's installer default (ALL) writes both. Claude does not read `.agents`, so dropping `.claude` is not an option; for Devin-only machines the duplicate costs one extra description in the skills block each turn (~35 words). Options for review: (a) accept, (b) write `.agents` only when a non-Claude client is detected and `.claude` only when Claude is detected, (c) symlink one to the other (still listed twice; Devin lists by path). Recommendation: (b), because it is detection the installer half does already.

## 3. Hook configuration paths (V)

| Host | Global hook file | Written by the installer today |
|---|---|---|
| Claude Code | `~/.claude/settings.json` (here `~/.claude` is a symlink to `~/.claude-cys`) | yes: prompt hook always; `--compress` PostToolUse; `--session-check` SessionStart |
| Codex | `~/.codex/hooks.json` | prompt hook |
| Devin | `~/.config/devin/config.json` `hooks` key (V: six events present, written by Klark/herdr state scripts) | **no**. Devin also reads Claude-format settings (#26 evidence: SessionStart/PostToolUse fired from `~/.claude/settings.json`-style config), so Claude registration reaches Devin without a second file; a Devin-native write is a choice, not a requirement |
| Klark | none: Klark is a multiplexer, not an agent; it launches Claude/Devin/Codex, so their configs apply | n/a |

Replacement of tool output works on Claude Code only (#26). On Devin a compression hook would fire but its output is ignored (V, #26), so installing it there is harmless but useless.

## 4. Gap list against the issue

1. **Delegation skill does not exist yet** → #33. The installer embeds one skill; adding a second means a second embedded directory and a second `skillName` in `internal/skills/install.go`.
2. **First run does not register lifecycle hooks.** By the #26 decision, hooks that change tool output stay opt-in. The issue says "safe hook configuration itself should be automatic" while "behavior that changes tool outputs stays opt-in". Proposed split: first run may register the **SessionStart pointer** (adds a short stable line, changes no output); compression and anything paid stay behind flags. Needs the owner's yes, because it widens the first-run write set that ADR 2026-08-15 deliberately kept to skill + prompt hook.
3. **Reconcile command**: `ctx-optimize install` is already idempotent and uses managed markers (`dropOurs`, #26 fix keeps user hooks sharing a group). A separate `hook create` verb would duplicate it. Recommendation: no new verb; `install` is the repair/reconcile command, documented as such.
4. **Version tracking**: SKILL.md has the managed-block version stamp; unchanged files are not rewritten (existing test). Verify the same for the second skill.
5. **Not yet verified:** fresh-session recognition of a second skill in Klark/Claude/Devin (needs #33's skill to exist); Windows path behaviour (code uses `os.UserHomeDir` + `filepath`, no Windows host available here: L); unwritable-directory behaviour of first run (existing test covers skill dir; hooks file not).

## 5. Proposed implementation (after review), smallest first

1. Embed `ctx-optimize-delegate` as a second bundled skill; install/uninstall both; loop over skills in `install.go`.
2. Detection-based target selection to avoid the Devin duplicate (or accept it).
3. First run also registers the SessionStart pointer only if the owner agrees (gap 2).
4. Docs: README install section states plainly that `go install` has no hook and the first run is the bootstrap.

## 6. Acceptance mapping

- Automatic skills on fresh install: met for first run (V from ADR 2026-08-15 tests); extend to skill #2 after #33.
- Real Klark/Claude/Devin paths documented: this file.
- Go-install constraint: documented, no postinstall claim.
- Update/repeat/opt-out/uninstall/permissions tests: exist for skill #1 and the hooks; need parameterising for skill #2.
- Hook registration firing on Claude and Devin: verified in #26; Klark needs no hook of its own.

## 7. Owner decisions (2026-11-26, via CEO) — binding for implementation

**(a) First run may register the SessionStart pointer.** Conditions: fixed short text with no changing values (a timestamp or counter costs about 14k re-written cache tokens per session, #35); merged idempotently into the existing hooks without overwriting any user entry; removed by `uninstall`; listed in the install output. Compression and anything that changes tool output or spends money stay opt-in.

**(b) Skill directory rule, by client detection:**
- write `~/.claude/skills` when Claude Code **or Devin** is present (Devin reads it);
- write `~/.agents/skills` only when a client that reads `.agents` and does **not** read `.claude` is detected (Codex and similar);
- never write both just for Devin.
Consequence: Devin-only and Claude-only machines get exactly one copy, so `devin skills list` shows the skill once. Unknown clients get nothing automatically; the explicit `install` verb keeps its `--claude/--codex/--agents` overrides for repair.
Open for the reviewer: Klark's own `--install-skill` writes `~/.agents`, so a Klark-installed copy plus ours can still duplicate on Devin; document, do not fight it.
