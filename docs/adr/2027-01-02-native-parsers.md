# ADR 2027-01-02: native parsers in the released binary

- **Status:** the owner asked for the design and the build together (2027-01-02). Built on `feat/native-parsers`, for the release after v0.26.0. Measured in `spike/native-go` (never merged).

## Why

Today the C parsers run as WebAssembly inside the binary. Linked as machine code they give the same graphs on every system we ship, and a first build should take roughly half the time. The spike's timings were taken on a busy Mac, so they are measured again before any claim.

The WebAssembly version has one thing native lacks: a ceiling. Each parser instance stops at 1 GB, the file is skipped and the update goes on. Native kept allocating: one hostile file took about 5 GB, and under a 2 GB limit the system killed the program.

## Decisions

1. **The ceiling stays.** Every allocation of one parse goes through our allocator: tree-sitter's, by its allocator hook; the scanners' own `malloc` calls, by renaming them where we include the source; and our own record buffer. Every scanner that allocates needs the renaming, not only those that call `malloc` by name (python, sql): the grammars' own `ts_malloc` is the C library's too (c#, cpp, rust). A test fails if a compiled scanner refers to the C allocator.
   - At the limit the parse is abandoned: a jump back to our entry point, all in C, then every block of that parse is freed. Returning "no memory" is not an option, because tree-sitter does not check for it.
   - The file is then reported as `skip <file>: needs more than N MB to parse` and the update goes on, as today.
2. **The limit is fixed per machine, never what happens to be free.** 1 GB per file, as today; a quarter of the machine's or container's memory when that is less, so a small container is not killed. The same repo on the same machine always gives the same graph. `CTX_OPTIMIZE_PARSE_MAX_MB` overrides it. The limit and the engine are part of the tree signature and of the parse cache's key, so a skipped file is read again when either changes. A bad value stops the run in both builds; the WebAssembly build takes no other notice of it. Native pointers are twice WebAssembly's, so a file near the ceiling can be skipped by one engine and not by the other.
3. **One big file at a time.** A parse that passes 64 MB waits for a single process-wide turn before it may grow. With ten workers the C parsers hold at most the limit plus 9 x 64 MB, about 1.6 GB, not 10 GB. It waits, it never skips because others are busy. Outside that sum: the Go copy of a finished parse's records, and, with several modules gathered at once, one more worker per module. On a small machine or container the 9 x 64 MB can be more than the quarter: the limit bounds one hostile file, not ten at once.
4. **Same trees everywhere.** The spike's fixes stay: musl's character functions compiled in, 32-bit `wchar_t`, signed `char`.
5. **The normal build does not change.** `go build`, `go install` and `task ci` need no C compiler and use WebAssembly. Native is the build tag `nativets`, used by the release. A user's own grammar packs (`.wasm`) work in both.
6. **Parser sources are fetched, not committed** (158 MB would stay in git history forever): exact commits from `scripts/wasm/grammars.lock`, and a checksum over what was fetched and generated. A mismatch stops the release.
7. **Release.** A C compiler per target: Apple's for macOS, zig for Linux (static) and Windows. The macOS binaries are built on a GitHub macOS runner: if none comes, that job times out after 24 hours and nothing is published. Same archives, same npm packages. The release stops if any target's graph differs from the WebAssembly build's.
8. **The way back** is to drop the tag from the release. Nothing in the store depends on the engine, but the per-file parse cache must know which engine wrote it.

## Accepted when

- The hostile C++ file, in a container with a 2 GB limit and again with 512 MB: exit 0, that file listed as skipped, every other node and edge the same as without it.
- The jump is safe: AddressSanitizer and a fuzz run with a small limit, no leak after 10,000 abandoned parses, on Windows too.
- Graphs are identical on the spike's repos and the golden corpora; `task golden` and the corpus tier pass.
- Peak memory on Kubernetes is no higher than the WebAssembly build's.
- A release dry run makes every archive and npm package, and each binary starts on its system.

## Not decided

Windows on arm64 is not shipped today and stays out. Signing and notarising do not change.
