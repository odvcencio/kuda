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
A write that exceeds the remaining budget returns error 28. Whole-file
writes check this limit before opening the file. Descriptor writes check
before transferring any bytes.

### Publish a file on Linux

The direct Linux backend supports `fs.open_rw`, `fs.open_append`, `fs.pwrite`,
`fs.append`, `fs.truncate`, `fs.fsync`, `fs.rename`, `fs.mkdir_all` and
`fs.sync_dir`. Both writable opens create missing files with mode `0600`
and keep existing contents. Use `open_rw` for positional writes and
`open_append` for appends. New directories use mode `0700`.

Use a private working directory. The example creates or replaces
`data/state` using a temporary file on the same filesystem. It syncs the
file before renaming it, then syncs the containing directory.

```kuda
pkg publish

func main() ! uses /fs:rw {
    fs.mkdir_all("data")?
    let fd = fs.open_rw("data/pending")?
    defer fs.close(fd)
    fs.truncate(fd, 0)?
    let n = fs.pwrite(fd, 0, b"ready")?
    if n != 5 { fail 5 }
    fs.fsync(fd)?
    fs.rename("data/pending", "data/state")?
    fs.sync_dir("data")?
}
```

For a log, open the descriptor with `fs.open_append`, call `fs.append`
and check `fs.fsync` before acknowledging the write. A failed transfer
reports the completed byte count in `val`. A budget rejection transfers
zero bytes. Other direct targets report an unsupported operation when
a program uses these Linux file operations.

## Run a network service on Linux

Use the full `kuda` executable. Start a listener on an ephemeral loopback
port and wait for a client. The example exits successfully after 100 ms
without a connection.

```kuda
pkg listener

func main() ! uses /net/tcp:rw, /io/stdout:wo {
    let listener = net.listen("127.0.0.1:0")?
    defer net.close(listener)
    let port = net.local_port(listener)?
    println("listening on {port}")
    let client = net.accept_timeout(listener, 100)
    if client.err == 110 { return }
    if client.err != 0 { fail client.err }
    defer net.close(client.val)
    let sent = net.write_timeout(client.val, b"hello\n", 1000)?
    assert(sent == 6)
}
```

Put `enabled = ["native", "wasm32"]` under `[targets]` in `kuda.toml` to
select native by default for both `kuda build` and `kuda run`. An explicit
`--target` still takes precedence. A native run lasts until the process
exits or you interrupt it. For deployment, build once and start the
resulting ELF directly.

Linux amd64 and arm64 use direct system calls for TCP, UDP, `net.poll`,
`clock.mono_ns` and `clock.wall_ns`. Use numeric IPv4 or bracketed IPv6
addresses. Socket timeouts are in milliseconds. A timed-out operation
returns error 110. A poll timeout returns zero ready descriptors. A write
can time out after sending part of its buffer. Keep a descriptor open
until every fiber using it has finished. `os.env` borrows a value from
the environment at program startup, including a present empty string.

### Schedule concurrent work

Linux runs each `par` branch on a cooperative fiber. The parent waits
for all branches. Programs with parallel work use four OS threads by
default, including the initial thread. Put `@budget(threads = 1)` on
`main` for one worker or choose up to 64. Programs without parallel
work start no additional threads. `os.cpu_count()` reports the CPUs
in the Linux affinity mask, up to 1,024, with a fallback of one.

Idle workers can steal branches before they start. A running fiber
stays on the same worker, even after a socket or channel wait. Each
worker sleeps in `ppoll` until a socket, deadline or `eventfd` wakes
it. CPU-bound loops and synchronous file operations can delay other
fibers on the same worker.

A checked `par for` evaluates both bounds once and splits the range into
contiguous chunks. A lower thread budget on the enclosing function limits
the chunk count. A range nested directly inside a parallel branch runs on
that branch. Look for `multicore` or `single-worker` in the build receipt.

The native backend supports `atomic.load_i64`, `atomic.store_i64`,
`atomic.add_i64`, `atomic.sub_i64`, `atomic.xchg_i64`, `atomic.cas_i64`
and `atomic.fence`. Add, subtract and exchange return the previous value.
Compare-and-swap returns a Boolean. Use `cancel.token()` to create a
cancellation token, `cancel.trigger(token)` to signal it and
`cancel.is_cancelled(token)` to check it. Linux retains the latest
4,096 tokens. Older tokens report cancellation and cannot cancel a newer
token that reused their slot.

- Up to 128 fibers can be live, including the original thread and parents
  waiting for children. Each child has a 1 MiB stack with a 16 KiB safety
  margin. The loader reserves virtual address space for the stack pool
  only for parallel work. Pages become resident on use.
- Declare channels as locals with constant capacities. Zero capacity
  requires a rendezvous. Buffered channels keep values in FIFO order.
  Keep channels within the lifetime of their declaring function.
- If no fiber can run and no timer or descriptor can wake one, the process
  exits with code 35. Exhausting the fiber pool or a child stack traps
  with code 70. Handle fallible calls inside a branch or in a function it
  calls. Returning out of a `par` branch is unsupported.

## Index typed storage

The direct backend accepts a pointer derived from the address of a
typed object, including an immutable copy of that pointer. For example,
`let p = (&value) as *u8` gives access to the object's bytes. Use
`(&mut value) as *mut u8` to write them. The compiler computes the
number of complete elements that fit in the original object. An
out-of-range index traps with exit code 70.

A reference parameter such as `&mut u8` guarantees one byte. Casting it
to `*mut u8` permits index zero. Index one traps, even if the caller
passed the first byte of a larger array.

For buffers passed into a function, use a slice. A raw pointer parameter
carries no byte length, so the direct backend rejects indexing it.

## Choose a backend

The direct backend is experimental. It supports programs
with integer and floating-point arithmetic, function calls, branches,
loops, arrays, slices, records, enum matches, borrowing, bounded arenas,
error propagation, cleanup and standard stream I/O. The compiler reports
unsupported operations. For example,
programs using durable tasks, arbitrary external calls or the full
Plan 9 service runtime currently need a different target. Direct builds never retry
with a different compiler. Test executables on the target operating system before
deploying them.

Without a project target, `--target=bin` remains the default. Older commands
that used `native` as an
alias for C23 should specify `c23` to keep the previous behavior.
`--cc=portable` uses the Go toolchain. The `gopkg`, `wasm32`, `js` and
`ptx` emitters remain individually selectable. Their execution environments
and dependency requirements differ.

## Rebuild the standalone Linux compiler

The separate [Linux/amd64 preview](../kudac/standalone/README.md) includes
a Kuda-written `bin/kuda` that can rebuild itself and compile the DeltaDB
server directly. It supports `build` and `version`. Its language coverage
and checks are narrower than those in the standard distribution.

From a clean Kuda checkout, use a trusted standalone ELF to verify and
package the preview. Choose a fresh destination. The script records the
Git revision and compares a rebuild from the packaged sources.

```sh
scripts/package_selfhost_native.sh ../standalone/bin/kuda dist
```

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

This path supports single-file numeric programs with a parameterless
`func main()` or `func main() -> i32`. They can use calls, recursion,
loops, arrays, slices and records. Use the full `kuda` CLI for
projects, standard streams, files, fallible functions and attestations.
An unsupported target or operation returns an error.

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
