# Spike: native tree-sitter parsers in the Go binary (issue #57)

Experiment only. This branch is never merged. It asks whether the C parsers that today run as
WebAssembly (wazero) can be linked into the real product and its release.

## Run it

```sh
bash spikes/blood/fetch.sh                       # parser sources (not committed)
go build -tags nativets ./cmd/ctx-optimize       # needs a C compiler
go test  -tags nativets ./internal/extract/code  # compares native and wasm trees
CTX_NATIVE_UNICODE=1 CTX_NATIVE_TREES=dir1:dir2 go test -tags nativets -run 'TestNative' ./internal/extract/code
go test -tags nativets -run '^$' -fuzz FuzzNative ./internal/extract/code   # CTX_NATIVE_FUZZ_DIFF=1 to compare
bash spikes/native-go/build.sh /tmp/out linux-amd64-musl windows-amd64 ...  # release-style, from a Mac with zig 0.16
bash spikes/native-go/compare.sh OLD NATIVE REPO  # same graph files?
```

`CTX_TS_TRACE=1` prints `parser engine: native` when the linked parsers run.
`CTX_TS_ALLOC_CACHE=1` turns on the trial allocator.

## The seam

- `internal/extract/code/nativets/`: the C sources (one file per unit, `#include`d from
  `spikes/blood/app/vendor`) and a thread-safe copy of the shim.
- `engine_native.go` (`nativets && cgo`) and `engine_default.go` (everything else). `wasm.go` only
  routes to the native parsers when the engine has them. Grammar packs always use wazero.
- The default build is the same engine as before.

## Findings

- **Graphs:** identical node and edge files on gin, flask, postgres, spring, efcore and kubernetes.
- **Trees can depend on the operating system.** Scanners ask the C library which characters are spaces
  or letters. macOS, old glibc and Windows answer differently from the musl code inside the wasm
  bundle, so some non-ASCII input parsed differently. Fuzzing found it; ordinary repositories did not.
  Fixed here by compiling musl's four functions in (`co_wctype.h`), making `wchar_t` 32-bit (it is
  16-bit on Windows and the C++ scanner uses it) and building with `-fsigned-char`.
- **No memory ceiling.** The wasm guest has one: on a hostile file it fails, the file is skipped and the
  gather goes on. Native keeps allocating. Under a container memory limit the whole process is killed.
  This is the main thing to solve before adopting it.
- **Crashes:** none seen, from fuzzing, AddressSanitizer with UBSan, or large deeply nested files.
- **Packs:** load through wazero in the native binary.
- **The wasm bundle drops out by itself:** nothing in a native build refers to it, so the linker removes it.
- **`go install`** builds the wasm engine, with or without a C compiler. With `-tags nativets` it fails,
  because the parser sources are not in the module.
- **Static musl** runs on Alpine, Ubuntu 20.04 and Debian 10, and its trees matched wasm even before the
  fix. The build against glibc 2.17 does not run on Alpine.
- **macOS:** without `-mmacosx-version-min` a cgo build asks for the build machine's macOS.

## If adopted

1. Put the parser sources where the module has them, or keep `go install` on the wasm engine.
2. Release with cgo: a C compiler per target (zig for Linux and Windows, Apple clang for macOS, so the
   release runs on a Mac), static musl on Linux, the flags in `build.sh`.
3. Bound memory per file, which today the wasm engine does for free.
4. Keep the native-against-wasm tests in CI; a grammar update can call something new from the C library.

## Limits

Not tested: Windows on arm64, grammar updates, the golden corpus tier (linux, Newtonsoft), a real
release through goreleaser, code signing and notarising. The Linux x64 container runs on the Mac were
emulated. CI runs files cross-built on a GitHub macOS runner with `build.sh`, not files from the
developer's Mac.
