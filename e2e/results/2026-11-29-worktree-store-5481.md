# worktree-store e2e 2026-11-29

commit a963430; 2.1.332 (Claude Code); devin devin 3000.15.14 (cfa79668e1a5); klark klark 0.12.1; run 5481

| id | host | assertion | result | evidence |
|---|---|---|---|---|
| s1-old-prefresh | cli | wt-old before any up: fresh does not claim up to date, and the read verb created no store dir | PASS | fresh=(unknown — no git provenance; run `add` in a git repo to enable)  stores=wtdemo |
| s1-main-up | cli | main up gathers from source (no reused line), billing + shipping + root stores written | PASS | reused lines=0; code: 3 nodes, 3 edges added 5 nodes → /private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-wt.9mcRNk/store/wtdemo/billing code: 2 nodes, 1 edges  |
| s1-same-up | cli | wt-same up prints 'reused (linked' for the modules, gathers nothing, billing nodes.ndjson is the same inode as main's | PASS | linked lines=3 gathered=0 inode main=413119395 same=413119395; reused (linked) from store/wtdemo/billing reused (linked) from store/wtdemo/shipping reused (linked) from store/wtdemo  |
| s1-old-up | cli | wt-old (other commit) up never links or claims fresh: billing gathered (changed), unchanged modules copied | PASS | linked=0 copied=2 gathered=1 |
| s1-old-fresh | cli | fresh in wt-old after its own up does not report stale/not-gathered | PASS | fresh=✓ up to date with git HEAD  |
| ask-old-binary | claude | the pane ran the binary built from this tree (shim.log rows with cwd old, 2) | PASS | W/old hook-context:W/old query billing tax: |
| ask-old-ran | claude | old pane ran a ctx-optimize read command (from the transcript) | PASS | cmd='command -v ctx-optimize && ctx-optimize query "billing tax"' |
| ask-old-graph | claude | ctx-optimize output names computeInvoiceTax and not computeLineTax | PASS | result head='/private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-wt.9mcRNk/shim/ctx-optimize / [root: all modules] / tax.go  [file]  billing/tax.go  /     → contains billing/tax.go::computeInvoiceTax / computeInvoiceTax  [function]  billing/tax.go L4-L6 /     sig: func com' |
| ask-old-answer | claude | final answer names computeInvoiceTax with billing/tax.go and line 4, never computeLineTax | PASS | answer='The function is `computeInvoiceTax`, defined at `billing/tax.go:4-6`. Its signature is `func computeInvoiceTax(total float64) float64`. /  / I found it with `ctx-optimize query "billing tax"`. I didn\'t open the source to confirm the line range.' |
| ask-main-binary | claude | the pane ran the binary built from this tree (shim.log rows with cwd main, 2) | PASS | W/fx hook-context:W/fx query compute tax billing: |
| ask-main-ran | claude | main pane ran a ctx-optimize read command (from the transcript) | PASS | cmd='command -v ctx-optimize && ctx-optimize query "compute tax billing" 2>&1 / head -50' |
| ask-main-graph | claude | ctx-optimize output names computeLineTax and not computeInvoiceTax | PASS | result head='/private/var/folders/cb/fw9_2_fd39n1jn_xm5r7q1dh0000gn/T/ctxo-wt.9mcRNk/shim/ctx-optimize / [root: all modules] / computeLineTax  [function]  billing/tax.go L4-L6 /     sig: func computeLineTax(total float64) float64 /     ← contains billing/tax.go /     ← calls billing' |
| ask-main-answer | claude | final answer names computeLineTax with billing/tax.go and line 4, never computeInvoiceTax | PASS | answer='The function that computes tax in billing is **`computeLineTax`** at `billing/tax.go:4-6`. /  / ```go / func computeLineTax(total float64) float64 / ``` /  / It is called by `InvoiceTotal` (`billing/tax.go:9-15`), which sums the invoice lines.' |
| ask-old-binary | devin | the pane ran the binary built from this tree (shim.log rows with cwd old, 6) | PASS | W/old hook session-start:W/old hook post-tool: |
| ask-old-ran | devin | old pane ran a ctx-optimize read command (from the transcript) | PASS | cmd='cat .ctxoptimize/config.json; echo ---; ctx-optimize query "compute tax billing" 2>&1 / head -40' |
| ask-old-graph | devin | ctx-optimize output names computeInvoiceTax and not computeLineTax | PASS | result head='Output from command in shell 2d0abf: / {"name":"wtdemo","modules":[{"path":"billing"},{"path":"shipping"}]} / --- / [root: all modules] / computeInvoiceTax  [function]  billing/tax.go L4-L6 /     sig: func computeInvoiceTax(total float64) float64 /     ← contains billing/' |
| ask-old-answer | devin | final answer names computeInvoiceTax with billing/tax.go and line 4, never computeLineTax | PASS | answer='`computeInvoiceTax` — `billing/tax.go:4` (per the store: function spans L4–L6, signature `func computeInvoiceTax(total float64) float64`). /  / Found via `ctx-optimize query "compute tax billing"`, which resolved through the `billing` module graph.' |
| ask-main-binary | devin | the pane ran the binary built from this tree (shim.log rows with cwd main, 4) | PASS | W/fx hook session-start:W/fx hook post-tool: |
| ask-main-ran | devin | main pane ran a ctx-optimize read command (from the transcript) | PASS | cmd='cat .ctxoptimize/config.json 2>/dev/null; ls ~/ctxoptimize/ / grep -i wt; ctx-optimize query "compute tax billing" 2>&1 / head -60' |
| ask-main-graph | devin | ctx-optimize output names computeLineTax and not computeInvoiceTax | PASS | result head='Output from command in shell 9a40d0: / {"name":"wtdemo","modules":[{"path":"billing"},{"path":"shipping"}]} / [root: all modules] / computeLineTax  [function]  billing/tax.go L4-L6 /     sig: func computeLineTax(total float64) float64 /     ← contains billing/tax.go /    ' |
| ask-main-answer | devin | final answer names computeLineTax with billing/tax.go and line 4, never computeInvoiceTax | PASS | answer="`computeLineTax` — `billing/tax.go:4` (L4–6, `func computeLineTax(total float64) float64`). /  / It's called by `InvoiceTotal` (`billing/tax.go:9`), which applies it per invoice line." |
| s4-main-bytes | cli | main store files (sha256, 33 files, metrics excluded) identical before and after | PASS | before=3cd110d30feba40f after=3cd110d30feba40f |
| s5-gc-dry | cli | store gc (dry run) lists exactly wtdemo--wt-old and deletes nothing | PASS | listed=[wtdemo--wt-old ] dir_still_there=yes |
| s5-gc-yes | cli | store gc --yes deletes wtdemo--wt-old; main and wt-same stores remain | PASS | left=[wtdemo wtdemo--wt-same ] audit_rows=1 |
| s5-after-gc | cli | after gc main bytes are still identical and wt-same still answers computeLineTax | PASS |     → contains billing/tax.go::computeLineTax |

assertions: 25, failed: 0
overall: PASS
