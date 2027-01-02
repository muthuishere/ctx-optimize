# Spike: ctx-optimize in Blood (issue #57)

Not product code. It asks if Blood 0.0.30 can give the same results as the Go version, on every platform we ship.
The Go version is the reference; outputs are compared byte for byte.

## What works

| Question | Result |
|---|---|
| Same syntax trees as Go, all 13 built-in languages | Yes: 165,050 files identical, 20,632 of them deliberately damaged |
| `card` for a name defined once, read from a store Go wrote | Yes: 6,495 names in 5 repos identical. Other names are refused by the spike, not answered |
| macOS arm64, Linux x64 and arm64 | Built and run on real machines in `.github/workflows/spike-blood.yml` |
| macOS x64 | Cross-built on an arm64 Mac, run on a real Intel Mac (trees and files; not `card`) |
| Windows x64 | Built and run there. Blood calls its Windows support experimental |
| Old Linux, Alpine | Only as a static (musl) build: Alpine 3.21, Ubuntu 20.04, Debian 10, Amazon Linux 2, and an emulated 2008 CPU. It parses more slowly than a normal build, probably from its memory allocator. A normal build needs a system as new as the build machine |

## How the parsers work

Blood's own `tree_sitter` package does not fit yet: 9 of our 13 languages need a scanner written in C, and it has only
JavaScript's. The spike links the C parsers we already ship, at the commits in `scripts/wasm/grammars.lock`.

`gonative/` is Go with the same C parsers linked natively instead of run as WebAssembly. It separates what the
native parsers give from what Blood gives. It builds for all five platforms too (`zig cc` for Linux and Windows,
Apple's compiler for both Macs). Its Windows and Linux x64 builds were not run.

## No answer yet

- **User-built grammar packs** (`grammar build`, `.wasm` files): Blood has no WebAssembly runtime. This blocks a full replacement.
- **Database connectors:** no Blood package for MySQL, SQL Server, MongoDB, Kafka or NATS. `ctx-optimize-adapters` would stay in Go.
- **Text in images:** the library we use is Go.
- **`go install`** would stop working; npm and release archives need a new build pipeline with a machine per system.
- **Blood is pre-alpha:** code may need changes with each compiler version.

## Not tested

Writing a store, markdown, ranking in `query`, git history, the dashboard, the team server, hooks, self-update,
Windows on arm64, and the credential mask in `card`.

## Run it

```sh
bash fetch.sh                                  # parser sources
(cd app && blood build -o /tmp/spike)
go build -o /tmp/gospike ./go
bash gonative/build.sh /tmp/gonative
python3 list.py /tmp/list.txt /tmp/broken REPO...
/tmp/gospike /tmp/list.txt > go.txt; /tmp/spike trees /tmp/list.txt > blood.txt; cmp go.txt blood.txt
python3 card.py CTX_OPTIMIZE /tmp/spike /tmp/cards NAME=REPO...
python3 bench.py /tmp/gospike /tmp/gonative /tmp/spike CTX_OPTIMIZE /tmp/bench NAME=REPO...
```
