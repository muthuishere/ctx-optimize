# ADR 36 — the architecture explainer is a SECOND skill, not more ctx-optimize

Status: **PARKED 2026-10-01 by the owner** — "it's LLM cost and I feel
unnecessary, no one wants it." Not rejected on quality; rejected on demand
and on running cost. Do NOT resurrect without evidence that users are asking
for generated architecture, and without a cost story: every answer here is
model tokens, repeated per question, where `query`/`card` are ~50ms of
deterministic CPU and free.

Branch `spike/architecture-explainer`, kept unmerged for the record.
Owner asked: "explain architectural flow of X" should analyse the graph,
name exact nodes, render a diagram in `serve`, and read well to a
semi-technical person. Then: "can we create a new skill, as the existing one
is predominantly knowledge graph while we focus on architecture?"

## 1. Yes — a second skill. Three reasons, in order of weight

**a. The description budget is already spent.** ADR 35 measured it: a host
cuts a skill description at 1,535 chars, the spec limit is 1,024, and
ctx-optimize now sits at 858 covering 13 lanes. "Draw me the order flow" has
its own vocabulary (architecture, flow, diagram, how does X work end to end,
onboarding a new hire) that shares almost no tokens with "who calls Z". Those
triggers cannot be bought without evicting lanes that work.

**b. The two skills have OPPOSITE contracts.** ctx-optimize's contract is
*never synthesise* — emit parsed fact with file:line, abstain out loud. The
explainer's job is the opposite: group, name, narrate, simplify. Putting a
licence-to-narrate inside the skill whose whole discipline is "do not narrate"
is how the citation discipline rots.

**c. Body cost.** The method here is a multi-pass loop (decompose, retrieve,
assemble, judge, render, publish). That is body text, and ctx-optimize's body
is already ~30 KB loaded on every invoke.

Name: `arch-explain`. Ships as a second bundled skill
(`internal/skills/bundled/arch-explain`) so `install --skills` fans it out
with the first — it is a product feature, not a personal skill.

## 2. The one rule that makes this a product and not a toy

**Every box and every arrow is a store node or a store edge. The model picks
the GROUPING and the WORDS; it never picks the MEMBERSHIP.**

An LLM that draws a plausible architecture diagram is a commodity and is
wrong in ways nobody can check. The claim we can make that nobody else can is:
*every element on this diagram is a real symbol at a real file:line, and you
can verify any of them in one command.* So:

- boxes come from `nodes` / subsystem detection, never invented;
- arrows come from `edges --relation calls|imports`, with the real count;
- any statement the store cannot source is marked `UNVERIFIED` or dropped;
- the artifact carries a `verify` line per box, so a reader can challenge it.

## 3. The loop (and the honest risk)

1. **Decompose** — turn a 3-word question into 4-8 sub-questions naming
   candidate entry points, data stores, and the outer world.
2. **Retrieve** — one store verb per sub-question (`query`, `card`,
   `path`, `affected`, `boundaries`, `edges`). Record every hit with id +
   file:line.
3. **Assemble** — group hits into 5-9 subsystems; give each a CODE name and a
   FUNCTIONAL name ("where an order becomes money"). Draw only edges the
   store holds.
4. **Judge** — a cheap second model scores two axes: (a) could a
   semi-technical reader follow this, (b) is every cited node real. Fail on
   either ⇒ one more pass, max 2.
5. **Render + publish** — write `architectures/<slug>.json` into the store
   and surface it in the dashboard's VIEW dropdown beside
   "Flow — derived architecture".

**The risk, stated up front: steps 1 and 4 can become slow theatre.** The
spike must measure wall-clock time to answer, and whether the judge pass ever
changes the output. If pass 2 never changes anything, the loop is ceremony
and gets cut to decompose → retrieve → assemble.

## 4. Layman layer

The owner's bar is "any layman with a little technical knowledge should
understand; understanding the domain in the code is a child's play". So each
subsystem carries, in this order: the functional sentence, then the code
location, then the evidence. Functional names are derived from doc nodes and
declaration names in that subsystem — cited, not imagined.

## 5. Spike scope (no product code yet)

Under `spikes/arch-explain-2026-10-01/`: the skill draft, the artifact schema,
a standalone renderer, and transcripts for 3 questions on 2 repos. Wiring
`serve` + the viewer dropdown is a SECOND change, after the owner sees output
quality.

## 6. Success check (declared before building)

- a 3-word question yields 5-9 subsystems, each with a functional sentence;
- 100% of boxes resolve via `ctx-optimize verify`;
- a judge pass scores "followable by a semi-technical reader" >= 4/5;
- end to end under ~60s;
- the same question on an UNFAMILIAR repo (not ctx-optimize) still holds.
