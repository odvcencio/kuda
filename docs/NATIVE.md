# Build native programs with the Kuda distribution

From an unpacked Linux distribution, run the compiler directly.

```sh
sha256sum -c SHA256SUMS
./bin/kuda version
./bin/kuda run --target=native examples/hello_cell.kd
./bin/kuda run --target=native --no-cache examples/workspace_demo
./bin/kuda run --target=native examples/wc_script.kd -- README.md
./bin/kuda run --target=native --no-cache examples/kdgrep -- revision BUILD
```

The first program prints `HELLO_KUDA_TIER1_CELL` and `15069632`. The second
uses sibling files, generics, derived JSON serialization and an embedded
standard library import. The last two programs count lines and bytes and
find the exact compiler revision in the distribution. Arguments after
`--` go to the program. Add the absolute path of `bin` to your `PATH` to run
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

## Read arguments and files

Use `os.argc()` and `os.argv(i)` for command-line arguments. The first
argument is the program name. Windows converts its wide command line to
UTF-8. An out-of-range index returns an empty string. A successful
`main() -> !i32` supplies the process exit code. A failure returns its
error code.

`fs.read_file` reads a file into a caller-owned arena. A regular file
larger than the available aligned space returns error 12. Both sample
tools reserve 64 KiB. Use `str.split_line` for a borrowed line without
the CR or LF terminator. `fs.exists`, `fs.open_ro`, `fs.read_file` and `fs.write_file`
accept paths of 1 to 4,095 bytes without embedded NULs. The host may
impose a shorter limit. Windows expects UTF-8 paths.

Use `fs.open_ro` and `fs.pread` to read part of a file into existing
storage. `fs.fsize(fd)?` returns the file length in bytes. A read may
return fewer bytes than requested. With a nonempty destination, zero
bytes means end of file.

```kuda
pkg header
func main() ! uses /fs:ro, /io/stdout:wo {
    let fd = fs.open_ro(os.argv(1))?
    defer fs.close(fd)
    var header: [16]u8
    let n = fs.pread(fd, 0, header[..])?
    print(header[0..n])
}
```

Offsets run from zero through `0x7fffffffffffffff`. Each call performs
one read at that offset. A Windows executable supports 1,024 simultaneous
file descriptors and reads up to 1 GiB per call. Unix uses the process
descriptor limit. Close each descriptor once and discard its number.

In an infallible function, a failed `?` runs pending cleanup and traps
with exit code 70. Use a fallible entry point to return the error code.

Use `@budget(disk_write = 4KiB)` to cap writes during a call, including
nested calls and deferred cleanup. The strictest active ceiling applies.
`@budget(disk_write = 0B)` denies every nonempty write.

`disk.set_write_budget` sets a separate process-wide limit. Passing
`0B` clears that limit and leaves function ceilings in effect.
`disk.bytes_written()` counts actual bytes written across calls, including
partial writes. Entering a function or changing a limit keeps the count.
A write that exceeds the remaining budget returns error 28 before opening
the file, preserving its contents.

## Index typed storage

The direct backend accepts a pointer derived from the address of a
typed object, including an immutable copy of that pointer. For example,
`let p = (&value) as *u8` gives access to the object's bytes. Use
`(&mut value) as *mut u8` to write them. The compiler computes the
number of complete elements that fit in the original object. An
out-of-range index traps with exit code 70.

For buffers passed into a function, use a slice. A raw pointer parameter
carries no byte length, so the direct backend rejects indexing it.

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

`--target=bin` remains the default. Older commands that used `native` as an
alias for C23 should specify `c23` to keep the previous behavior.
`--cc=portable` uses the Go toolchain. The `gopkg`, `wasm32`, `js` and
`ptx` emitters remain individually selectable. Their execution environments
and dependency requirements differ.

### Generate CUDA decode kernels

Generate PTX for a single query token with a dense float32 KV cache.
This standalone KudaScript program specializes register use and unrolls
the head dimensions. It accepts `64`, `128` or `both`.

```sh
kuda run scripts/ptx_decode.kd -- both > decode.ptx
kuda build --target=native -o ./emit-decode scripts/ptx_decode.kd
kuda run scripts/test_ptx_decode.kd -- ./emit-decode "$(command -v ptxas)"
```

Omit the final argument to test the generator without the CUDA toolkit.
The PTX targets SM 7.5 and later. Launch the following two entries in
order on the same stream. Use one-dimensional grids and blocks, with
`grid.y = grid.z = block.y = block.z = 1` for both launches. Substitute
the head width for `D`. Pointers
are 64-bit device addresses. All arrays use contiguous row-major storage.
Pass counts as unsigned 32-bit values. Use the same device pointer to a
zero-based 32-bit position for both launches, including during graph replay.

1. Launch `kd_rope_cache_D` with 128 threads and `ceil((nq + nk) / 4)`
   blocks. Pass Q, K, V, key cache, value cache, Q weights, K weights,
   cosine table, sine table, position, `nq`, `nk`, cache capacity and
   a positive float32 RMS epsilon in that order. Q has `nq` heads and
   K and V have `nk` heads. Each head spans D floats. A null weight
   pointer skips that normalization. Otherwise provide D weights shared
   across heads. Both rotary tables have D/2 floats per position and
   use split-half rotation. The kernel rotates Q in place and stores
   rotated K and original V at the current position.
2. Launch `kd_attention_D` with 256 threads and exactly `nq` blocks.
   Pass Q, key cache, value cache, output, position, `nq / nk`, `nk`,
   cache capacity, float32 attention scale and window length. Output
   has Q's shape. Zero window means full history. A positive window
   counts the current token. Eight warps accumulate partial softmax
   results and combine them without allocating a score buffer. Each warp
   loads eight visible key and value rows together, then consumes them
   in order. The warp reads any remaining rows one at a time. This uses
   the same cache layout and needs no extra device allocation.

Use disjoint buffers. Each cache holds `capacity × nk × D` floats, with
all earlier visible positions initialized. Require positive `nq` and
`nk`, `nq` divisible by `nk`, `nq + nk` and capacity at most 2³¹−1,
and `nk × D × 4` bytes fitting in 32 bits. Both entries skip positions
outside the capacity. The caller advances the position. Follow the same
stream ordering when updating it.

Keep inputs, dot products, scaled scores, RMS sums of squares and
unnormalized weighted value sums within the finite float32 range.
Check intermediate magnitudes as well as the final result. For example,
two values of `2e38` with equal scores overflow their sum before division.
The parallel reductions, approximate reciprocal square root and
exponential can produce small differences from a serial reference.

### Generate CUDA prefill attention

For a prompt or a chunk of an existing sequence, generate both head
widths in one module. On Linux AMD64, use the Kuda-written compiler to
build the generator. The test compares its output with `kuda run`.
Omit the last argument to skip the assembler check.

```sh
./bin/kudac build --target=native --platform=linux/amd64 scripts/ptx_prefill.kd ./emit-prefill
./emit-prefill > prefill.ptx
kuda run scripts/test_ptx_prefill.kd -- "$(command -v kuda)" ./emit-prefill "$(command -v ptxas)"
```

Launch `kd_prefill_64` or `kd_prefill_128` on SM 7.5 or later with
128 threads and `ceil(T / 4) × nq` blocks. Use one-dimensional grids
and blocks. Each block shares key and value loads across four adjacent
queries of one head, applying the causal mask and window for each query.

1. Prepare rotated queries in `[T, nq, D]` order. Append the rotated keys
   and the values to the dense caches before launching attention on the
   same stream. Both caches use `[capacity, nk, D]` order.
2. Pass the four 64-bit device addresses for queries, key cache, value
   cache and output, then `start`, `T`, `nq`, `nk`, `capacity`, the float32
   scale and the window length. All counts and positions are unsigned
   32-bit integers. The output is a separate buffer with the query shape.
3. Set `start` to the number of cached tokens before this chunk. A zero
   window includes all visible history. A positive window includes the
   current token. If the chunk exceeds capacity, no output is written.

Use the same contiguous, disjoint float32 buffers, head grouping and
finite arithmetic limits as for decode. Both `nq × D × 4` and `nk × D × 4`
must fit in 32 bits. Keep the block count and cache capacity at or below
2³¹−1. Initialize every visible cache row.

## Use the Kuda-written compiler

The distribution includes two static Linux executables. Use `bin/kuda`
for full builds. It contains the Go implementation, including the direct
machine code backend. The smaller `bin/kudac` is written in Kuda and
compiled by that backend. It contains its grammar and can run by itself.

The following example builds a program that sums four samples through a
slice. It exits with status zero if the result is correct. Use
`--platform=linux/arm64` to run the example on an ARM64 Linux machine.

```sh
./bin/kudac build --target=native --platform=linux/amd64 examples/native_kernel/main.kd ./sum
./sum
```

Always choose a platform for a native build with `kudac`. It supports
the same eight OS and CPU pairs listed above. It creates the output
exclusively. Choose a fresh path for each build. The compiler emits
instructions, links calls and writes ELF, Mach-O or PE directly. The
macOS output includes an ad-hoc signature.

All eight platforms support single-file numeric programs with a parameterless
`func main()` or `func main() -> i32`. They can use calls, recursion,
loops, arrays, slices and records. Use the full `kuda` CLI for projects
and attestations.

On Linux AMD64 and ARM64, the generated ELF executable can also read
arguments with `os.argc()` and `os.argv(i)`, print to standard output or
standard error, and read and write files. It calls the kernel directly
and needs no C library. Try the line counter on Linux AMD64.

```sh
./bin/kudac build --target=native --platform=linux/amd64 examples/wc_script.kd ./wc
./wc examples/wc_script.kd
```

`print`, `println` and `eprintln` accept `{}` placeholders for strings,
booleans and integers. String lengths and indices count bytes. An argument
past the end of the argument list yields an empty string. An invalid
index or slice exits with status 70.

Triple-quoted strings take their indentation from the closing line.
Each nonblank line must begin with the same spaces and tabs. The compiler
removes that prefix, preserves extra indentation and converts CRLF to LF.
For example, the decode generator uses multiline strings for PTX blocks.
Build it with the Kuda-written compiler on Linux AMD64.

```sh
./bin/kudac build --target=native --platform=linux/amd64 scripts/ptx_decode.kd ./emit-decode
./emit-decode both > decode.ptx
```

Use `fs.exists(path)` to check a path. `fs.read_file(arena, path)` consumes
space in a stack arena until the scope ends. `fs.write_file(path, data)`
truncates the destination. `fs.create_executable(path, data)` requests mode
`0700` and fails if the path exists. Paths must contain fewer than 1024
bytes and no embedded NUL. Inspect `.val` and `.err` or propagate errors
with `?` from a fallible function. An error that reaches `main` becomes
the exit status. The other native platforms, WebAssembly and Go package
targets reject programs that require these host operations.

Use `math.round(x)` for ties away from zero and `math.round_even(x)` for
ties to an even integer. For example, `math.round(-2.5)` returns `-3.0`
and `math.round_even(-2.5)` returns `-2.0`. The Kuda-written compiler
also emits `ceil`, `floor`, `trunc`, `min`, `max` and `copysign` directly
for both `f32` and `f64`. The output needs no math library.

Both native and WebAssembly programs can keep numeric state in global
variables. For example, `var history: [4096]f32` starts with zeroes and
keeps writes between calls. Global arrays and records own their data.
Assigning one record to another copies its fields, including fixed arrays.
They cannot contain a slice into a function's storage. The Kuda-written
compiler reserves up to 1 MiB for globals in these targets, rounding each
variable's size up to a multiple of eight bytes.

### Use wide integers, tuples and iterators on Linux

With `kudac build --target=native` on `linux/amd64` or `linux/arm64`, you
can combine two arrays in a single loop. This program prints `43`. The
shorter array ends the zip, and the filter keeps only `2 * 20 + 3`.

```kuda
pkg pairs
func main() {
    let xs: [3]i32 = [1,2,3]
    let ys: [2]i32 = [10,20]
    let k: i32 = 3
    let n = xs.iter().zip(ys).map(|pair| {
        let (x,y) = pair;
        x * y + k
    }).filter(|x| x > 20).sum()
    println(n)
}
```

The compiler inlines local closures and keeps captured variables on the
stack. Closures cannot escape their scope. The iterator chain uses no heap
storage. Use `enumerate()` after a filter to number only the items that
pass. Functions can return tuples of up to 16 fields. Destructure a tuple
with `let (x,y) = pair` or read individual fields with `pair.f0` and `pair.f1`.

For typed failures, declare a return type such as `u8 ! Bad`. Use `fail`
with a unit, tuple or record variant. The `?` operator preserves the
payload when propagating into a wider error set such as `i64 ! (Bad | Other)`.
Use `match` to handle `Result.Ok(v)` and individual error variants.

`i128` and `u128` use two 64-bit words, including in arguments and return
values. Use the `i128` or `u128` suffix on large literals. Ordinary addition,
subtraction and multiplication wrap. The `saturating_*` methods clamp the
result. Overflow in `checked_*`, division by zero and out-of-range
floating-point conversions to wide integers exit with status 70.

Portable vectors such as `Vec<f32,4>` and `Vec<i32,4>` use scalar operations.
Choose a power of two from 2 to 64 lanes, with at most 64 bytes per vector.
Reductions such as `simd.reduce_add(v)` visit lanes in increasing index
order, preserving the rounding order for floating-point sums. Stores
require writable storage. Use constant lane indices for `simd.shuffle`.
An active lane outside a slice exits with status 70.

### Use typed stream grants on Linux

Bind a capability interface to a schema entry with `@entry`. The opener
checks the caller's `uses` permissions during lowering. For example,
`Streams_open_stdout_as_Writer()?` requires write access to `/io/stdout`.
Use `let child: Grant<Streams, Writer> = delegate(&parent)?` to delegate
access. The child cannot expand the path, mode or set of verbs.

A grant for `/io/stdin` can read into a mutable byte slice. Grants for
`/io/stdout` and `/io/stderr` can write byte slices. Each call returns the
number of bytes transferred. Invoking an authorized operation without a
stream adapter returns error 13. Delegation beyond eight levels also
returns 13.

Revoking or closing a parent invalidates descendants, even if another
grant reuses its slot. Using a stale handle returns error 9. Call `clunk`
on each handle, including revoked handles, to release its slot. Lowering
rejects named handles that are neither moved nor closed. The table holds
256 handles. Opening or delegating when full returns error 28.

The Linux native build supplies the built-in types for these features.
The standalone `kudac check` command does not supply them. Run
`kuda run scripts/test_kudac_native_v011.kd` and
`kuda run scripts/test_kudac_native_io.kd` from the repository root.
Both suites passed on Linux AMD64 with an empty `PATH` for the native
compiler and its programs. The feature suite also verified ARM64 ELF64
output. ARM64 execution was skipped because QEMU was unavailable.

### Inspect a model directory

Use the native compiler to list sections before loading a model.

```sh
./bin/kudac mll-dir < model.mll
```

The JSON lists the profile, declared file size and each section's tag,
byte offset, size, flags and schema version. For example, an Eos language
model can store its decoder in `XPLM`. A BERT package can have `XPBT`
and `XPBW` sections. Use the Eos loader to validate and run the model.

The native command reads up to 65,560 bytes from standard input, enough
for a 24-byte header and 1,024 entries. It accepts a directory prefix
without the model body. `payload_verified` is always false. The command
checks directory bounds against the declared size, so it cannot detect
missing model bytes, bad digests or invalid tensor data.

The reader accepts MLL v1 files compatible with reader 1.0 and profiles
1 through 3. It checks for 1 to 1,024 unique tags, non-overlapping ranges
and inline, uncompressed sections. Tags must contain printable ASCII
without double quotes or backslashes. An invalid directory produces an
error on standard error and exits with status 1.

### Rebuild the Kuda-written compiler

```sh
./bin/kudac check --json examples/hello_cell.kd
./bin/kudac fmt examples/hello_cell.kd
./bin/kuda verify-receipt bin/kudac bin/kudac.slsa.json --sbom bin/kudac.cdx.json
./bin/kuda bootstrap --emit-kudac --source share/kuda/kudac |
    ./bin/kuda build --target=native -o ./rebuilt-kudac -
cmp bin/kudac ./rebuilt-kudac
```

Omit `--source` to use the identical sources embedded in `bin/kuda`.
The command sends one Kuda source file, including the grammar tables, to
standard output. Use `--platform` on the build command to cross-compile it.
The normal `kuda bootstrap --json` fixed-point test remains separate.

### Select an output from the Kuda-written compiler

```sh
printf 'pkg example\nfunc Twice(n: i64) -> i64 { return 2 * n }\n' > twice.kd
./bin/kudac targets
./bin/kudac build --target=wasm32 twice.kd twice.wasm
./bin/kudac build --target=gopkg twice.kd twice.go
./bin/kudac build twice.kd twice.c
```

The WebAssembly module exports `Twice` under its source name. It has no
host imports. The other two commands emit Go and C23 source respectively.
C23 is the default. None of these steps invokes an external toolchain.

`kudac` has its own version and supports `check`, `lint`, `verify`, `fmt`
and `pkg`. Its backends accept a subset of the single files that pass
`kudac check`. Use WebAssembly and Go output for numeric kernels, including
loops, local arrays and records. The WebAssembly backend exports linear
memory as `memory` when needed. A slice parameter takes two i32 values
for the byte offset and element count. This backend rejects slice returns.

## Reproduce a Linux release

Run `make release` in a clean Git checkout on Linux with the Go version in
`go.mod`, Git, Bash, GNU tar, gzip, coreutils and readelf installed. The
builder packages both `linux-amd64` and `linux-arm64` under `dist/`. Check
the downloaded archive against its matching `.tar.gz.sha256` file with
`sha256sum -c` before extraction. Compare the digest with a trusted release
source. A checksum alone does not authenticate the publisher.

Each archive includes both compiler executables, a native receipt and
provenance for `kudac`, library and compiler sources in `share/kuda`,
examples, the license, build information and a manifest of file hashes.
The revision-stamped static CLI uses the software renderer.
For native Vulkan on Linux amd64, build the regular CLI with `make build`.
