# shunt gate benchmark 2026-12-06T07:04:50Z  worktree 8d55ee0  work /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-shunt.KKeiGx
uptime: 12:34  up 1 day,  2:51, 8 users, load averages: 2.85 2.45 2.41
claude 2.1.337 (Claude Code) · reps=3 arms=off gate · prices per MTok in=1.0 out=5.0 cw=1.25*in cr=0.1*in (assumptions, check against the current list)
- fixture internal/app/hook.go: 575 lines, 20517 bytes
- fixture internal/app/config_switches.go: 562 lines, 22131 bytes
- fixture internal/app/app.go: 4223 lines, 167188 bytes
- arm off: ctx-scout installed, gate hook in settings=no, shunt-mode=0
- arm gate: ctx-scout installed, gate hook in settings=yes, shunt-mode=route
- off/rep1: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 24963 104602 1348 13 0 0 0 0 0 0.04841 ok] answer_ok=yes gate_denied=0 gate_rows=0 wall=11s
- gate/rep1: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [10 16506 115355 1187 15 0 0 0 0 0 0.03811 ok] answer_ok=yes gate_denied=3 gate_rows=3 wall=11s
- off/rep2: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 17083 88746 1241 12 0 0 0 0 0 0.03644 ok] answer_ok=yes gate_denied=0 gate_rows=0 wall=9s
- gate/rep2: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 36395 126493 1516 13 0 0 0 0 0 0.06573 ok] answer_ok=yes gate_denied=3 gate_rows=3 wall=12s
- off/rep3: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [8 16205 89106 947 11 0 0 0 0 0 0.03391 ok] answer_ok=yes gate_denied=0 gate_rows=0 wall=9s
- gate/rep3: p_in p_cw p_cr p_out p_msgs | w_in w_cw w_cr w_out w_msgs | cost | src = [10 26603 145161 1765 18 0 0 0 0 0 0.0566 ok] answer_ok=yes gate_denied=1 gate_rows=1 wall=13s

## Summary: best of reps (lowest total cost among verified reps), then the median of the verified reps

| arm | verified | primary prompt tokens (in+cache) | primary output | worker prompt tokens | worker output | worker runs | total cost USD | wall s | gate denials |
|---|---|---|---|---|---|---|---|---|---|
| gate (best) | 3/3 | 131871 | 1187 | 0 | 0 | 0 | 0.0381 | 11 | 3 |
| gate (median) | | 162896 | 1516 | 0 | 0 | 0 | 0.0566 | 12 | |
| off (best) | 3/3 | 105319 | 947 | 0 | 0 | 0 | 0.0339 | 9 | 0 |
| off (median) | | 105837 | 1241 | 0 | 0 | 0 | 0.0364 | 9 | |

gate vs off (best of reps): primary tokens +25.2%, total cost +12.4%, wall +22.2%

## agent_id probe: tool calls seen by a PreToolUse hook, by whether agent_id was on the input

- 30 tool=Bash agent_id=no agent_type=-
- 21 tool=REPL agent_id=no agent_type=-
- 19 tool=Read agent_id=no agent_type=-
- 11 tool=Poll agent_id=no agent_type=-
- 6 tool=Write agent_id=no agent_type=-

agent_id was NEVER sent in this run: either no subagent ran (check worker runs above) or Claude Code does not send it for this subagent kind. If a subagent ran and this is 0, the ADR must say the gate relies on deny-once alone.

results: /Users/muthuishere/.klark/worktrees/ctx-optimize/ctx-shunt/e2e/results/shunt-2026-12-06-63219.md   work dir kept: /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-shunt.KKeiGx
