# Build native programs with the Kuda distribution

From an unpacked Linux distribution, run the compiler directly.

```sh
sha256sum -c SHA256SUMS
./bin/kuda version
./bin/kuda run --target=native examples/hello_cell.kd
./bin/kuda run --target=native --no-cache examples/workspace_demo
```

The first program prints `HELLO_KUDA_TIER1_CELL` and `15069632`. The second
uses sibling files, generics, derived JSON serialization and an embedded
standard library import. Add the absolute path of `bin` to your `PATH` to run
`kuda` from another directory. You can also copy the single compiler executable.

## Cross-compile from one compiler

```sh
./bin/kuda build --target=native --platform=all --attest -o apps/ examples/hello_cell.kd
(cd apps && sha256sum -c SHA256SUMS)
app=apps/hello_cell-linux-amd64
./bin/kuda verify-receipt "$app" "$app.slsa.json" --sbom "$app.cdx.json"
```

Omit `--platform` to select the host. Use a comma-separated list such as
`--platform=linux/arm64,darwin/arm64,windows/amd64` to select a subset.
`--cc=native` also selects the direct backend for `kuda build`.

| System | CPUs | Format | System services |
| --- | --- | --- | --- |
| Linux | amd64, arm64 | ELF64 | Linux system calls |
| FreeBSD | amd64, arm64 | ELF64 | FreeBSD system calls |
| macOS | amd64, arm64 | Mach-O 64 | dyld, libSystem and Darwin system calls |
| Windows | amd64, arm64 | PE32+ console | Kernel32 |

The compiler lowers typed MIR to machine code and writes the executable
in memory. It runs the binary audit before saving or launching the result.
It needs no Go, C, JavaScript, assembler, linker or SDK installation for this
path. The macOS signature is ad hoc. Distribution through an app store
can require additional signing.

Each image has a `.kdreceipt.json` file with the target platform, SHA-256
digest, wire layouts and per-function code and stack measurements. A
cross-build writes `SHA256SUMS` alongside the executables. Use
`--proof-opt` to record proven check eliminations. The usual manifest
capability checks and `build --locked` checks apply to projects.

## Choose a backend

The direct backend is experimental. It supports single-threaded programs
with integer and floating-point arithmetic, function calls, branches,
loops, arrays, slices, records, enum matches, borrowing, bounded arenas,
error propagation, cleanup and standard stream I/O. A checked `par for`
runs as one contiguous chunk on one worker. The receipt records this
schedule. The compiler reports unsupported operations. For example,
programs using channels, durable tasks, arbitrary external calls or the full Plan 9 service
runtime currently need a different target. Direct builds never retry with
a different compiler. Test executables on the target operating system before
deploying them.

`--target=c23` remains the default. Older commands that used `native` as an
alias for C23 should specify `c23` to keep the previous behavior.
`--cc=portable` uses the Go toolchain. The `gopkg`, `wasm32`, `js` and
`ptx` emitters remain individually selectable. Their execution environments
and dependency requirements differ.

## Reproduce a Linux release

Run `make release` in a clean Git checkout on Linux with the Go version in
`go.mod`, Git, Bash, GNU tar, gzip, coreutils and readelf installed. The
builder packages both `linux-amd64` and `linux-arm64` under `dist/`. Check
the downloaded archive against its matching `.tar.gz.sha256` file with
`sha256sum -c` before extraction. Compare the digest with a trusted release
source. A checksum alone does not authenticate the publisher.

Each archive includes a static, revision-stamped compiler ELF, library and
compiler sources in `share/kuda`, examples, the license, build information
and a manifest of file hashes. The release compiler is built from the Go
implementation of Kuda. The included pure Kuda `kudac` sources implement a
separate bootstrap compiler. The static CLI uses the software renderer.
For native Vulkan on Linux amd64, build the regular CLI with `make build`.
