# Const-bound function nodes: measurements (2026-12-22, internal)

Baseline = the product code of `bd1524e` (main before this change). Loaded Mac (load 14 to 32): CPU time, not wall-clock.

## Const-bound nodes, fallback (nodes only)

| gather | CPU s, best of 3 (old / new) | store MB | nodes | calls edges, all confidences |
|---|---|---|---|---|
| ts-typescript | 88.71 / 89.80 | 133.0 / 135.7 | 144231 / 147342 | identical |
| ts-hono | 1.61 / 1.68 | 1.5 / 1.7 | 2119 / 2498 | identical |

- Judged (golden harness): linux-block 16.5, newtonsoft 13.5. Corpus tier fails only its wall-clock gather ceiling, as on the untouched tree.
- Sessions, relate cold / warm: gin 3/3 5/6, flask 3/3 5/6, hono 1/3 2/6, kubernetes 2/3 3/6.
  flask warm was 6/6 before the const-bound nodes (bare-name resolve alone): R3 asks a name the session had renamed, and was credited only because the old candidate list contained the expected word (**inferred**).
- ts-typescript: 2 ids changed kind (an `interface Printable` and a `class SomeClass` sharing a name with a bound function). Fixed: the type keeps the id.

## Call edges that tripped (not shipped)

First try, unique-name binding: 5 of 20 and 3 of 20 wrong on ts-hono.

With the evidence rule, 40 pairs, seed 2026, ts-hono, 584 gained and 95 lost against baseline: **6 wrong**:

| caller | bound to | the call really is |
|---|---|---|
| `Context.res` | `Context.set` | `_res.headers.set` |
| `context.test.ts` | `makeResponseHeaderImmutable.set` | `Reflect.set` |
| `handle-event/index.js::fn` | logger `log` | `console.log` |
| `Context.header` | `Context.set` | `this.res.headers.set` |
| `forwardRef` | jsx-renderer `Component` (a type) | its parameter `Component` |
| `middleware/cache::cache` | logger `log` | `console.log` |

Cost of that try: ts-typescript INFERRED 31844 to 32257 (109 lost, 522 gained). The lost edges were not judged by hand.

The same rule applied to existing functions (scratch build, not shipped): ts-typescript INFERRED 32257 to 22978, ts-hono 684 to 651.
