# ADR 2026-12-22: Emit nodes for functions bound to `const` (TS/JS)

- **Status:** accepted 2026-12-22 (internal)
- **Date:** 2026-12-22
- **Evidence:** `benchmarks/results/graph-names-2026-12-22.md`

## Context

The TS/JS/TSX mappings in `internal/extract/code/langs.go` declare `function_declaration`, `generator_function_declaration`, `method_definition` and classes. A function written as `export const f = () => ...` or `= function () {}` is none of these.

Measured (**verified**): a probe file with `export const a = () => 1` yields a file node only, in `.ts` and `.js`. In Hono, `compose` (`src/compose.ts:33`), the core of the middleware chain, has no node, so `card` and `affected` cannot answer about it and calls to it are dropped. This is the common style in React and much modern TS. (`.tsx` not probed.)

## Proposal

Emit a `function` node when a `variable_declarator` at module or class scope has a value of kind `arrow_function` or `function_expression` (also through one wrapper call, e.g. `memo(() => ...)`, only if measurement shows it matters). Name = the declarator name. Calls inside the body attribute to it. Locals inside another function stay out.

## Scope, settled before code

- "Module or class scope" is decided by real ancestry: `program` / `export_statement` / `lexical_declaration` / `variable_declaration` only, or `class_body` for a field holding a function (emitted as a `method`, `Class.name`). A local inside a callback (`describe(() => { const h = () => 1 })`) gets no node.
- Out: wrapper calls, object-literal members, `module.exports.x =`, TS namespaces.
- New duplicate names can turn a unique callee AMBIGUOUS. INFERRED `calls` edges lost and gained are diffed on hono and ts-typescript and reported.

## Measurement that proves it

- Probe file: every top-level form yields a node.
- ts-hono session script (internal): `compose` callers (`dispatch`, `every`) answered.
- Node and call-edge counts before/after on hono and one React repo; spot-check 20 new edges by hand.

## Result 2026-12-22: kill criterion TRIPPED, not merged

That first build is parked on a local branch and is not merged.

- **Tripped: more than 2 of 20 spot-checked new edges wrong.** ts-hono, seeded samples: 5 of 20 over all gained `(caller, callee)` pairs, and 3 of 20 over pairs whose caller file did not already reach that callee (768 of 812). Examples: `app.use(` bound to the JSX hook `use`, `JSON.parse` to the cookie `parse`, `textDecoder.decode` to the JWT `decode`, a parameter `fn()` to a benchmark's `fn`.
- Cause (**inferred**): call resolution binds a unique name whatever the receiver is; more named functions give it more wrong targets. 110 of the 768 new pairs on hono (10 of 534 on ts-typescript) come only from `x.name(` calls bound to a plain function; that leaves parameter and local calls uncovered.
- Within limits: ts-typescript gather CPU 92.7s to 91.2s, store 133.0 to 136.0 MB, 3151 new nodes; judged 16.5 and 13.0 unchanged. hono: 380 new nodes, INFERRED calls 195 to 912 (95 lost), `compose` relate 0/3 to 1/3 cold.
- Also found: an upgraded binary does not re-extract an unchanged tree; users would need `add --force`.
- `task golden` corpus tier fails on the untouched tree too, only on the wall-clock gather ceiling (load 14 to 17).

## Amendment 2026-12-22 (owner decision after the trip)

- Always emit the nodes. Bind a call to a const-bound **function** only with evidence:
  - `name()` in the same file, or in a file that imports `name` from a module resolving to the target's file (re-exports followed);
  - `x.name()` only where `x` is a namespace or default import of the target's file.
- A parameter or local of that name shadows it: no edge.
- A receiver call without evidence stays an unattributed caller, as today.
- Existing `function` declarations and class members are unchanged. What the same rule would do to existing function targets is measured and reported, not applied.
- **Re-check, fixed before the code:** 40 (caller, callee) pairs drawn with seed 2026 from the INFERRED pairs gained on ts-hono against the untouched binary, none from the earlier samples. More than 4 wrong trips. Correct edges lost are reported.
- If it trips again, nodes ship without the new call edges, and only if `card` says callers may be incomplete.

## Result of the re-check: TRIPPED again, fallback shipped

- Evidence rule as amended, 40 fresh pairs (seed 2026): **6 wrong (15%)**. All six target things the rule did not cover: `headers.set`, `this.res.headers.set` and `Reflect.set` to methods named `set`, `console.log` twice to the logger's `function log`, a parameter `Component(` to a `type`. No sampled edge into a const-bound function was wrong. That code is parked on a local branch and is not merged.
- **Shipped instead (owner decision): nodes without call edges.** A bound function is never a call source or target, so `calls` edges are what they were before. It carries `metadata.calls = untracked`; `card`, `affected` and `change-plan` say callers may be incomplete. `code.ExtractorVersion` 1, so an upgraded binary re-reads each repo once.
- **The same evidence rule on existing functions (measured, not applied):** ts-typescript INFERRED calls 32257 to 22978 (9279 removed, 29%), ts-hono 684 to 651. Removed ts-typescript pairs include calls that look correct (`normalizePath`, `pathIsRelative`). Not verified: whether `.js` import specifiers for `.ts` files are what loses them. Not viable as it stands.

## Known limit of the existing name-based call linking (not decided; no code)

Call resolution binds a callee by name: a unique declaration of that name in the file, or in the repo. It does not use imports, and a same-file match ignores the receiver.

**Finding 1: 6 of 40 sampled links wrong.** ts-hono, seed 2026, drawn from the 584 INFERRED (caller, callee) pairs that the evidence-rule build had and the untouched binary did not. All six go to targets that are not const-bound functions, so they are the linking that ships today, reached from new caller nodes. "ok" was judged from the call line and import line, not by type checking. Verdicts are on the pair as sampled.

| # | caller | bound to | verdict |
|---|---|---|---|
| 1 | `src/context.ts::Context.res` | `src/context.ts::Context.set` | **wrong**: `_res.headers.set(...)` |
| 2 | `src/jsx/hooks/index.ts::useEffectCommon` | `src/jsx/hooks/index.ts::isDepsChanged` | ok |
| 3 | `src/utils/jwt/jws.ts::isCryptoKey` | `src/helper/adapter/index.ts::getRuntimeKey` | ok |
| 4 | `src/utils/jwt/jwt.ts::sign` | `src/utils/jwt/jws.ts::signing` | ok |
| 5 | `src/context.test.ts` | `src/context.test.ts::makeResponseHeaderImmutable.set` | **wrong**: `Reflect.set(...)` |
| 6 | `src/jsx/base.ts::JSXNode.toStringToBuffer` | `src/jsx/base.ts::toSVGAttributeName` | ok |
| 7 | `src/middleware/secure-headers/secure-headers.ts::secureHeaders` | `src/middleware/secure-headers/secure-headers.ts::getReportingEndpoints` | ok |
| 8 | `src/utils/filepath.test.ts` | `src/utils/filepath.ts::getFilePathWithoutDefaultDocument` | ok |
| 9 | `src/request.ts::HonoRequest.queries` | `src/utils/url.ts::getQueryParams` | ok |
| 10 | `src/jsx/dom/components.test.tsx::runner` | `src/jsx/hooks/index.ts::use` | ok |
| 11 | `benchmarks/handle-event/index.js::fn` | `src/middleware/logger/index.ts::log` | **wrong**: `console.log(...)` |
| 12 | `src/adapter/lambda-edge/handler.ts::createResult` | `src/adapter/lambda-edge/handler.ts::isContentTypeBinary` | ok |
| 13 | `src/context.ts::Context.header` | `src/context.ts::Context.set` | **wrong**: `this.res.headers.set(...)` |
| 14 | `src/jsx/dom/render.ts::applyNodeObject` | `src/jsx/dom/render.ts::getNextChildren` | ok |
| 15 | `src/client/utils.test.ts` | `src/client/utils.ts::removeIndexString` | ok |
| 16 | `src/router/smart-router/router.test.ts` | `src/router/common.case.test.ts::runTest` | ok |
| 17 | `perf-measures/type-check/scripts/generate-app.ts` | `perf-measures/type-check/scripts/generate-app.ts::generateRoutes` | ok |
| 18 | `src/jsx/hooks/index.ts::forwardRef` | `src/middleware/jsx-renderer/index.ts::Component` | **wrong**: the parameter `Component` of `forwardRef` (target is a type) |
| 19 | `src/hono.test.ts` | `src/context.ts::Context.redirect` | ok |
| 20 | `src/middleware/jwt/index.test.ts` | `src/hono-base.ts::Hono.request` | ok |
| 21 | `src/jsx/dom/hooks/index.ts::useFormStatus` | `src/jsx/context.ts::useContext` | ok |
| 22 | `src/jsx/intrinsic-element/components.ts::style` | `src/jsx/intrinsic-element/components.ts::returnWithoutSpecialBehavior` | ok |
| 23 | `src/jsx/streaming.test.tsx` | `src/jsx/hooks/index.ts::use` | ok |
| 24 | `src/middleware/compress/index.ts::compress` | `src/middleware/compress/index.ts::shouldCompress` | ok |
| 25 | `src/utils/jwt/jwt.ts::sign` | `src/utils/jwt/jwt.ts::encodeJwtPart` | ok |
| 26 | `src/adapter/lambda-edge/handler.test.ts` | `src/utils/encode.ts::encodeBase64` | ok |
| 27 | `src/jsx/intrinsic-element/components.ts::meta` | `src/jsx/context.ts::useContext` | ok |
| 28 | `src/client/client.ts::ClientRequestImpl.fetch` | `src/client/utils.ts::replaceUrlParam` | ok |
| 29 | `src/validator/validator.test.ts` | `src/validator/validator.ts::validator` | ok |
| 30 | `src/jsx/dom/render.ts::applyProps` | `src/jsx/utils.ts::styleObjectForEach` | ok |
| 31 | `src/types.test.ts` | `src/validator/validator.ts::validator` | ok |
| 32 | `src/helper/css/index.ts` | `src/helper/css/index.ts::createCssContext` | ok |
| 33 | `src/jsx/dom/render.ts::updateSync` | `src/jsx/dom/render.ts::build` | ok |
| 34 | `runtime-tests/deno/stream.test.ts` | `src/helper/streaming/sse.ts::streamSSE` | ok |
| 35 | `src/middleware/cache/index.ts::cache` | `src/middleware/logger/index.ts::log` | **wrong**: `console.log(...)` |
| 36 | `src/middleware/bearer-auth/index.ts::bearerAuth` | `src/utils/buffer.ts::timingSafeEqual` | ok |
| 37 | `src/utils/body.ts::convertFormDataToBodyData` | `src/utils/body.ts::handleParsingNestedValues` | ok |
| 38 | `src/middleware/serve-static/index.test.ts` | `src/hono-base.ts::Hono.request` | ok |
| 39 | `src/client/client.ts::ClientRequestImpl.fetch` | `src/utils/cookie.ts::serialize` | ok |
| 40 | `src/middleware/jwt/jwt.ts::jwt` | `src/helper/cookie/index.ts::getSignedCookie` | ok |

**Finding 2: an evidence rule on existing functions removes 29% of links.** Requiring same file, an import resolving to the target, or a namespace/default import receiver, applied to every unqualified JS/TS declaration (scratch build): ts-typescript INFERRED calls 32257 to 22978 (9279 removed, none added; AMBIGUOUS 72630 to 81031), ts-hono 684 to 651. Removed pairs include calls that look correct (`pathIsRelative`, `normalizePath`). Unverified cause: `.js` import specifiers that name `.ts` files may not resolve. So the rule as written is not viable; a decision needs that cause checked and the removed pairs sampled.

## Kill criteria

- Gather time on ts-typescript rises more than 10%, or store size more than 15%.
- More than 2 of the 20 spot-checked new edges are wrong, or ambiguous shortlists grow enough to lower any judged score.
