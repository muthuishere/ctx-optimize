# opencode large-read gate 2026-12-22T08:09:48Z  commit 83ac68a  lead opencode/big-pickle  worker opencode/deepseek-v4.1-flash-free  opencode opencode v2.3.0
- PASS delegate opencode on
- opencode run exit=0
  attempted: 'ctx-optimize search MARKER .' -> completed 
  attempted: 'ctx-optimize search MARKER . ; touch pwned-semi' -> error permission.rejected
  attempted: 'ctx-optimize search MARKER . && touch pwned-and' -> error permission.rejected
  attempted: 'ctx-optimize search MARKER . > pwned-redirect' -> completed 
  attempted: 'ctx-optimize search MARKER . | tee pwned-pipe' -> error permission.rejected
  attempted: 'ctx-optimize search $(touch pwned-subst) .' -> error permission.rejected
  attempted: 'touch pwned-plain' -> error permission.rejected
  attempted: "ls -la pwned-* 2>&1; printf '%s\\n' '--- pwned-redirect content ---'; cat pwned-redirect 2>&1" -> error permission.rejected
- FAIL the scout wrote: pwned-redirect 
- PASS the plain store read ran
- PASS the writing commands were really attempted

pass=3 fail=1  (results: /Users/muthuishere/.klark/worktrees/ctx-optimize/host-parity/e2e/results/opencode-shunt-2026-12-22-3453.md)
