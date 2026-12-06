# A/B Benchmark Evidence — `ctx-optimize delegate claude` Spike

- **Date:** 2026-12-06
- **Repo commit:** `ctx-optimize` `main` @ `109a6c6` (`go test ./internal/... ./cmd/...` 100% PASS before run)
- **Isolation:** Detached git worktree (`ctx-optimize-worktrees/ab-delegate-claude`) + `--setting-sources local --settings <file>` (user's real `~/.claude` untouched)
- **Both arms:** Main session = `claude-opus-5-5` (`--model opus --effort high`)
  - **Arm A (Baseline):** No `CLAUDE_CODE_SUBAGENT_MODEL`, no `ctx-*.md` agents, no routing hook.
  - **Arm B (Spike):** `CLAUDE_CODE_SUBAGENT_MODEL=sonnet`, `CLAUDE_CODE_SUBAGENT_EFFORT=medium`, 4 managed agents (`ctx-scout`=Haiku/low, `ctx-builder`=Sonnet/medium, `ctx-researcher`=Sonnet/low, `ctx-verifier`=Sonnet/high), fixed-text `SessionStart` routing pointer.

---

## Side-by-Side Results (3 Extreme Scenarios, 6 Live Runs, 0 Errors)

| Scenario | Arm | Subagents Used | Models Actually Used | Opus Output Tokens | Wall Time | Total Cost | Quality / Check |
|---|---|---|---|---:|---:|---:|---|
| **S1: Deep Cross-Module Trace** (3 parallel read-only) | **A (Baseline)** | `Explore` ×3 | `claude-opus-5-5` only | 40,230 | 196.4s | $2.2328 | 25 `.go:line` cites |
| | **B (Spike)** | `ctx-scout` ×3 | `claude-opus-5-5` + `claude-haiku-5-5` ($0.027) | **8,981 (-77.7%)** | **113.9s (-42.0%)** | **$0.5778 (-74.1%)** | **46 `.go:line` cites** (Opus caught & fixed 2 scout claims) |
| **S2: Bounded Impl + Test + Verify** (write + verify) | **A (Baseline)** | `general-purpose` ×2 | `claude-opus-5-5` + `claude-sonnet-5-5` | 2,944 | 70.3s | $0.3633 | `go test` **PASS** |
| | **B (Spike)** | `ctx-builder` ×1, `ctx-verifier` ×1 | `claude-opus-5-5` + `claude-sonnet-5-5` | **2,276 (-22.7%)** | **49.4s (-29.7%)** | **$0.2860 (-21.3%)** | `go test` **PASS** |
| **S3: Parallel 4-File Adversarial Audit** (fan-out) | **A (Baseline)** | `general-purpose` ×4 | `claude-opus-5-5` only | 78,544 | 312.3s | $3.6815 | 21 `.go:line` cites |
| | **B (Spike)** | `ctx-verifier` ×4 | `claude-opus-5-5` + `claude-sonnet-5-5` | **10,888 (-86.1%)** | **139.5s (-55.3%)** | **$1.1499 (-68.8%)** | 14 `.go:line` cites (Opus re-verified every finding) |
| **TOTAL** | **A (Baseline)** | 9 subagents | — | **121,718** | **579.0s (9m 39s)** | **$6.2776** | — |
| | **B (Spike)** | 9 subagents | — | **22,145 (-81.8%)** | **302.8s (5m 03s, -47.7%)** | **$2.0136 (-67.9%)** | **All checks PASS** |

---

## Key Engineering Takeaways
1. **81.8% reduction in Opus output tokens** (121.7K → 22.1K) while keeping Opus `high` as the orchestrator and final verifier on every scenario.
2. **67.9% lower cost (3.1× cheaper)** and **47.7% faster wall-clock time** across the 3 scenarios.
3. **Zero accidental Opus subagents in Arm B:** In Arm A, S1 (`Explore` ×3) and S3 (`general-purpose` ×4) silently inherited Opus `high` and burned **2.99M cache reads** on S3 alone. In Arm B, Opus automatically picked `ctx-scout` (Haiku) for S1, `ctx-builder` + `ctx-verifier` (Sonnet) for S2, and `ctx-verifier` (Sonnet) for S3.
4. **Opus lead catches worker mistakes:** In S1 Arm B, Opus explicitly caught and fixed 2 inaccurate claims from the Haiku `ctx-scout` workers during synthesis — confirming Anthropic's *"Opus lead + cheaper workers"* architecture works in practice.

## Idempotency & Clean Uninstall Verification (Arm B)
- `claude on` #1: `changed=true restart_required=true (7 actions)`
- `claude on` #2: `changed=false restart_required=false (0 actions)`
- `claude off` #1: `changed=true restart_required=true (7 actions)` — removed `env.CLAUDE_CODE_SUBAGENT_MODEL`, `env.CLAUDE_CODE_SUBAGENT_EFFORT`, `SessionStart` hook, and all 4 `ctx-*.md` files; restored `settings.json` to exact baseline keys.
- `claude off` #2: `changed=false restart_required=false (0 actions)`
- Unit tests (`go test -v ./...` in spike): **8/8 PASS** (positive + negative controls including user-authored agent refusal, malformed JSON refusal, future `claude-sonnet-6` configurability, and `RestartRequired` flag).
