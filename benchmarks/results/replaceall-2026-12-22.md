# store.ReplaceAll: parallel encode + one ownership index (2026-12-22)

Internal measurement, not for publication. go-kubernetes `39683505b6`, `add .`,
one function appended to `pkg/kubelet/kubelet.go` per pair, old and new binary
alternating, M5 Pro 18 cores, load 20 to 47. Old = without the change, new = with it.
**The change was not adopted** (see the ADR); these numbers are kept as the record.

Each cell: wall s / CPU s / peak RSS GB.

| set | pairs (old → new) |
|---|---|
| 1 (RSS from the script output; CPU from its logs) | 30.35/51.1/4.99→26.09/49.9/5.13; 28.93/51.7/4.92→29.40/49.9/5.06; 29.87/51.5/4.49→26.53/51.0/4.85; 24.82/51.3/5.07→22.38/50.1/5.00; 26.50/51.1/4.84→25.04/50.1/4.50 |
| 2 | 27.69/51.2/4.60→25.45/51.0/5.28; 29.99/53.2/4.51→24.18/50.6/4.79; 30.71/52.6/4.50→27.22/51.5/5.07; 27.85/51.9/5.38→23.28/49.7/5.39; 31.05/52.4/4.43→25.70/53.4/4.84 |
| 3 (rotated with a 4-worker variant) | 31.52/52.2/5.13→24.64/49.8/5.05; 22.41/49.2/5.23→21.65/48.8/4.93; 35.94/55.0/4.15→20.53/49.4/4.65; 26.41/53.0/3.56→35.78/58.3/2.89; 23.85/53.1/3.87→23.58/52.2/4.04; 32.76/54.0/4.22→28.92/51.6/5.03 |
| store-phase RSS, `GOMAXPROCS=2` (4 of 5 pairs; stopped for disk and load) | 55.65/45.3/2.87→47.70/40.9/2.77; 55.19/45.6/2.87→56.70/46.4/2.66; 58.68/47.2/2.50→66.98/45.6/2.63; 64.10/46.6/2.86→62.75/45.9/2.68 |
| cold build, one run each | 34.17/53.4/4.27→28.58/51.9/4.21 |

Graph files were identical after every edit and on the cold build.

- CPU, 16 default pairs: old minus new median 1.15s (14 of 16 positive).
- Wall, 16 default pairs: median 3.4s of about 29s (14 of 16 faster).
- RSS, default settings: median +3.6%, but 7 of 16 pairs are above +5%.
- RSS, `GOMAXPROCS=2`: median -4.8% (range -7.3% to +5.5%).
