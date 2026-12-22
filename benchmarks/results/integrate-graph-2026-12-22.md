# integrate/graph-2026-12-22: gates and numbers (internal)

main = `650b541`. Runner: `../graph/compare.py`. Apple M5 Pro, 18 cores, 48 GB. Loaded box (load 10 to 32): trust CPU and RSS over wall.
RSS is the worst run; CPU and wall are the best of 3 interleaved cold builds.

## Gates

- `task ci`: pass.
- `task golden` with both corpora: judged linux-block 16.5, newtonsoft 13.5. First run failed only the Newtonsoft wall ceiling (950 ms vs 641, load 16 to 22); the corpus tier rerun passed (757 ms).
- Determinism: 3 cold builds of each corpus below are identical; on kubernetes the store after five edits equals a cold build.
- Upgrade: a store built by main is re-gathered once by this branch, then skipped.

## main against this branch

| corpus | peak RSS MB | CPU s | wall s | store | calls edges |
|---|---|---|---|---|---|
| go-gin | 2563 / 397 | 1.10 / 0.60 | 0.58 / 0.42 | identical | identical |
| go-kubernetes | 4800 / 1884 | 35.5 / 39.5 (median 43.0 / 40.5) | 11.3 / 10.6 | identical | identical |
| csharp-newtonsoft | 2806 / 510 | 3.41 / 3.45 | 1.20 / 1.15 | identical | identical |
| ts-hono | 2631 / 431 | 1.52 / 1.07 | 0.67 / 0.55 | +379 nodes | identical |
| ts-typescript | 4475 / 1028 | 94.0 / 87.2 (median 96.0 / 96.4) | 14.3 / 16.1 | +3111 nodes, +2% size | identical |

No node id from main is missing or changed kind.

## One-file edit on kubernetes, 5 alternating pairs

| | main | branch | median pair difference |
|---|---|---|---|
| wall s | 9.87 | 9.82 | -0.05 |
| CPU s | 36.4 | 37.4 | +0.19 |
| peak RSS MB | 4848 | 2691 | -2154 |

The branch as a whole (worker cap, store commit change and graph changes together) is level with main on a one-file edit.
The store commit change was in that build and is not adopted: its bar was a 1 s saving.
`integrate/graph-final` is this branch without it, plus the unattributed-callers change; the numbers above were not re-taken for it.
