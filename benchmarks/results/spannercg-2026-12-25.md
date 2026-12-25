# ctx-optimize 0.25.0 and SpannerCG 0.1.19, 2026-12-25

Runner: `benchmarks/session/spannercg/run.sh` (raw rows: `spannercg-2026-12-25.json`). Apple M5 Pro, 18 cores, 48 GB, load average 5 to 15.
One tool at a time, fresh copy per run, three runs, medians. ctx-optimize is a local build of the release commit's code.
SpannerCG `0be8aa4`, local SQLite mode, no shared Cloud Spanner graph, no background server.

Corpora: gin `75ccf94` (120 files), Flask `c12a5d8` (249), Hono `c34e602` (433), Kubernetes `39683505` (24,381).

| corpus | tool | first build s | update, one symbol renamed s | update, one file touched s | index MB | peak GB | find code ms | callers ms | find | callers |
|---|---|---|---|---|---|---|---|---|---|---|
| gin | ctx-optimize | 0.21 | 0.17 | 0.10 | 2.1 | 0.42 | 11 | 8 | 3/3 | 3/3 |
| | SpannerCG | 0.53 | 0.28 | 0.15 | 6.5 | 0.38 | 113 | 112 | 2/3 | 3/3 |
| Flask | ctx-optimize | 0.21 | 0.18 | 0.11 | 2.6 | 0.42 | 11 | 9 | 3/3 | 3/3 |
| | SpannerCG | 0.47 | 0.31 | 0.15 | 5.1 | 0.37 | 112 | 111 | 3/3 | 3/3 |
| Hono | ctx-optimize | 0.30 | 0.19 | 0.12 | 2.4 | 0.45 | 11 | 8 | 3/3 | 1/3 |
| | SpannerCG | 0.82 | 0.35 | 0.16 | 17.1 | 0.50 | 117 | 115 | 2/3 | 3/3 |
| Kubernetes | ctx-optimize | 4.4 | 2.45 | 2.00 | 445 | 1.99 | 19 | 9 | 2/3 | 2/3 |
| | ctx-optimize, 32 modules | 12.6 (8.3 to 12.7) | 1.60 | 1.44 | 375 | 1.72 | 27 | 14 | 2/3 | 2/3 |
| | SpannerCG | 31.1 | 2.48 | 0.59 | 797 | 5.76 | 240 | 186 | 1/3 | 3/3 |

SpannerCG `explore` (its agent-facing command, one run): find code 3/3, 3/3, 3/3, 1/3; callers 1/3, 2/3, 2/3, 3/3; Kubernetes 1314 ms and 1080 ms.
Totals on the first build, 12 questions each: find code 11 against 8 (`query`) or 10 (`explore`); callers 9 against 12 (`impact`) or 8 (`explore`).
After the rename, neither tool returned the old name and both found the new one.

## Notes
- A lookup is one new process for each tool. An MCP session keeps SpannerCG running, which removes its start-up cost; we did not measure that.
- One Kubernetes callers question names a function that no longer exists after the rename. We load the whole graph to suggest near names: about 310 ms.
- The first Kubernetes build in modules is slower than as one store: modules share one budget of parser workers. 0.24.0 takes the same time.
- The first gather after a new binary parses every file again.

## Elasticsearch
SpannerCG's own 12 retrieval cases, `benchmarks/session/spannercg/elastic.py`. Commit `3e8a8bd`, 54,410 files, one build each, SpannerCG first; load average 8 at the start and 22 at the end.
The grading is ours: a case passes when half of its expected symbols are in the output.

| | ctx-optimize | SpannerCG |
|---|---|---|
| cases passed | 8 of 12 | 10 of 12 |
| expected symbols found | 60% | 76% |
| median time | 29 ms | 7.8 s |
| a name (6 cases) | 24 to 63 ms | 0.5 to 1.0 s |
| a plain-English question (6 cases) | 22 to 70 ms | 14.5 to 17.7 s |
| output for all 12 | 76 KB | 148 KB |
| first build | 24 s | 373 s |

SpannerCG's plain-English answers include source text; ours do not. Both missed bulk indexing. On an older checkout with 31,900 files, run earlier the same day,
SpannerCG passed 9 of 12, built in 109 s and took about 6 s per plain-English question.
