# shunt gate benchmark 2026-12-06T07:21:37Z  worktree 8d55ee0  work /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-shunt.HLK6Fs
uptime: 12:51  up 1 day,  3:08, 8 users, load averages: 4.69 4.95 4.11
claude 2.1.337 (Claude Code) · reps=3 arms=off gate · prices per MTok in=1.0 out=5.0 cw=1.25*in cr=0.1*in (assumptions, check against the current list)
- fixture internal/app/hook.go: 575 lines, 20517 bytes
- fixture internal/app/config_switches.go: 562 lines, 22131 bytes
- fixture internal/app/app.go: 4223 lines, 167188 bytes
- arm off: ctx-scout installed, gate hook in settings=no, shunt-mode=0
- arm gate: ctx-scout installed, gate hook in settings=yes, shunt-mode=route
- off/rep1: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [6 18204 120061 990 3 0 0 0 0 0 0.03972 ok] answer_ok=yes gate_denied=0 gate_rows=0 wall=6s
- gate/rep1: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 18776 159900 1238 4 0 0 0 0 0 0.04566 ok] answer_ok=yes gate_denied=1 gate_rows=1 wall=8s
- off/rep2: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [6 18045 120033 831 3 0 0 0 0 0 0.03872 ok] answer_ok=yes gate_denied=0 gate_rows=0 wall=6s
- gate/rep2: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 18789 159926 1263 4 0 0 0 0 0 0.0458 ok] answer_ok=yes gate_denied=1 gate_rows=1 wall=8s
- off/rep3: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [6 17879 119973 665 3 0 0 0 0 0 0.03768 ok] answer_ok=yes gate_denied=0 gate_rows=0 wall=6s
- gate/rep3: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 18797 159931 1249 4 0 0 0 0 0 0.04574 ok] answer_ok=yes gate_denied=1 gate_rows=1 wall=8s

## Summary: best of reps (lowest total cost among verified reps), then the median of the verified reps

| arm | verified | primary prompt tokens (in+cache) | primary output | worker prompt tokens | worker output | worker runs | total cost USD | wall s | gate denials |
|---|---|---|---|---|---|---|---|---|---|
| gate (best) | 3/3 | 178684 | 1238 | 0 | 0 | 0 | 0.0457 | 8 | 1 |
| gate (median) | | 178723 | 1249 | 0 | 0 | 0 | 0.0457 | 8 | |
| off (best) | 3/3 | 137858 | 665 | 0 | 0 | 0 | 0.0377 | 6 | 0 |
| off (median) | | 138084 | 831 | 0 | 0 | 0 | 0.0387 | 6 | |

gate vs off (best of reps): primary tokens +29.6%, total cost +21.2%, wall +33.3%

## agent_id probe: tool calls seen by a PreToolUse hook, by whether agent_id was on the input

- 12 tool=Read agent_id=no agent_type=-
- 6 tool=Write agent_id=no agent_type=-

agent_id was NEVER sent in this run: either no subagent ran (check worker runs above) or Claude Code does not send it for this subagent kind. If a subagent ran and this is 0, the ADR must say the gate relies on deny-once alone.

results: /Users/muthuishere/.klark/worktrees/ctx-optimize/ctx-shunt/e2e/results/shunt-enumerate-2026-12-06-67698.md   work dir kept: /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-shunt.HLK6Fs
