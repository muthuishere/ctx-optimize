## 1. Gate (done 2026-09-14)

- [x] 1.1 Clone repowise-bench into the arena; django at pinned `3b161e60964a`
- [x] 1.2 `cli:` arm type patch (coaching, index, exercised, judge home) — REVERTED per owner, `b7b8e69`
- [x] 1.3 `configs/arms.d/ctx-optimize.yaml` under the allowlist rule, exclusions named
- [x] 1.4 Arm page `head-to-head/arms/ctx-optimize.md`
- [x] 1.5 Codex smoke gate 2×2 on gpt-5.6-sol: alive, exercised, 0 errors
- [x] 1.6 Cold index timing from an empty store, best of 3, load average recorded

## 2. Owner decisions

- [ ] 2.1 Accept D1–D5
- [ ] 2.2 ADR 35 closed (or explicitly accepted as a disclosed open item) before any scored run

## 3. Scored Codex run

- [ ] 3.1 Commit the pre-registration (n=48, sign test, arm-order randomisation, invalidation rules) as its own commit before spend
- [ ] 3.2 Run c0-bare + ctx-optimize, 48 django questions, gpt-5.6-sol, max_workers 1
- [ ] 3.3 Hand-read 3 random ctx-optimize cells; confirm exercised + no empty tool output
- [ ] 3.4 Update the arm page with the full table, median beside mean, losses included

## 4. Their benchmark in our arena (no change to repowise-bench)

- [ ] 4.1 Add repowise-bench to `benchmarks/suite/tools.json` as an external protocol we reproduce
- [ ] 4.2 `benchmarks/repowise/`: runner reproducing their Codex SWE-QA protocol (questions, pinned commit, neutral wording, output tokens, sign test) reading their data read-only
- [ ] 4.3 Reproduce their bare-agent baseline on this machine before any ctx-optimize row (their 1,828 mean output tokens)
- [ ] 4.4 ~~Upstream PR / issue~~ — dropped per owner direction

## 5. Claude Code arm (separate pre-registration)

- [ ] 5.1 Harness patch: CLI arm `client_tools` → `--allowed-tools` (`Bash(ctx-optimize:*)`)
- [ ] 5.2 Solve Claude auth under an isolated `CLAUDE_CONFIG_DIR` on macOS
- [ ] 5.3 Gate 2×2, then pre-registered n=15 to match their Claude Code table
