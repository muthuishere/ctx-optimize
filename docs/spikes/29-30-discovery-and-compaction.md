# Spikes #29/#30 — delegation discovery, SessionStart and compaction (evidence so far)

Reuses `ctx-image-research` FINDINGS (hook payloads, Devin config) and its post-compaction run (2026-11-26). Nothing new was spent here. V = verified, L = limitation.

## Claude Code 2.1.332
- Hook payload and output schema: verified in #26 and ctx-image-research (V). SessionStart `additionalContext` lands as a system message after the system prompt; it is cache-safe if fixed text (#35).
- Compaction (from 114 existing transcripts, $0): SessionStart re-runs as `SessionStart:compact` and its `additionalContext` is **re-injected**; the skill listing is re-emitted in full (V). A fixed short pointer therefore survives compaction without extra work.
- Not tested: whether Claude rediscovers a skill added mid-session (costs premium calls).

## Devin 2026.8.18 (Free plan)
- SessionStart does **not** fire again after `/compact`. The pointer survives only if the compaction summary happens to quote it (V).
- A `PostCompaction` hook exists, payload `summary`, but its `additionalContext` is **not injected** (V).
- Skills are re-listed after compaction but a skill added mid-session was **not rediscovered**, although `devin skills list` showed it (V).
- Skills are listed on both `~/.claude/skills` and `~/.agents/skills` (V, #28 section 8).

## Implication for the minimal integration
1. Claude Code: skill + fixed SessionStart pointer; nothing else needed for compaction.
2. Devin: the pointer cannot be restored by a hook. The skill description itself is the durable discovery surface (it is in the system prompt skill block each turn, #35), so the skill-only path is the baseline. Candidate restore paths, untested: a UserPromptSubmit hook that injects the pointer once after a PostCompaction flag file is set; a rule file marked preserve-on-compaction. Both need a small free-plan test run by ctx-image-research; recommend that as the next measurement.
3. Invocation rates (skill-only vs hook+skill, small vs multi-file tasks) are **not measured**: they require model calls. Free-plan Devin runs are possible; Claude runs need approved spend.
