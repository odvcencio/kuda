# Why Kuda

[[toc]]

Kuda is built for programs that should ship as one small, predictable, auditable static binary with zero third-party dependencies: servers, command-line tools, scientific kernels, games, and 3D renderers. This chapter shows what Kuda gives you out of the box, what it costs you, when to add higher layers such as Shimu or DeltaDB, and when another language is the better choice.

## Zero dependencies first — when to add Shimu or DeltaDB

The bundled standard library ships 59 registered `std.*` modules (plus compiler-linked `std.text`, `std.sort`, and `std.crypto`, and 7 `--browser=` WebGPU modules) covering far more than a minimal C runtime: HTTP/1.1 and HTTPS with TLS 1.3, JSON/CSV/TOML/XML/CBOR, SQL-free wire framing, post-quantum cryptography (`std.pqc`, `std.mldsa`) checked by internal RFC/NIST/FIPS/Wycheproof-derived vector suites, `std.mdpp` Markdown++ rendering, `std.textlayout` font authoring and i18n/BiDi shaping, `std.sci` intervals/AD/TurboQuant, `std.window` desktop surfaces, `std.gpu` render graphs, `std.selena` shaders, `std.render` path tracing, `std.camera`, `std.color`, `std.mtlx`, `std.usda`, and `std.stage`. Before pulling in an external package, check `/docs/stdlib` and `/api` — most tools and services need nothing beyond `std.*`.

Add an external layer only when you need what a single compiler and stdlib intentionally do not own:

| Layer | Add it when you need |
| --- | --- |
| Kuda `std.*` (zero deps) | Static CLIs, HTTP/HTTPS APIs, binary codecs, crypto/PQC, math/SIMD, desktop windows, Selena/WebGPU shaders, path tracing, and USD/MaterialX interchange |
| [Shimu](https://github.com/odvcencio/shimu) | Web framework utilities on top of `std.http` and `std.web`: file-based routing, chunked SSR, reactive `.kdm` / `shimu split`, CSRF/OAuth/sessions, KDB v1 + `optimistic.js`, reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2/ALPN/PQ mesh hub, `shimu verify --app`/`plan`/`release`/`replay`, SEO/feeds/assetpipe/imagepipe/content/ratelimit/highlight/apiref/telemetry/WebMCP/UI components |
| [DeltaDB](https://github.com/odvcencio/deltadb) | Persistent, replicated, multi-model storage (KV/relational/vector/graph) accessed over RESP or PGWire v3 with atomic group-commit |

Kuda owns the entire compiler, standard library, and 3D rendering stack (Selena shaders, WebGPU/Vulkan/Metal render graphs, path tracing, OpenPBR, MaterialX, USD, and desktop windows) with zero external dependencies. You keep one language from server to browser to WebAssembly, without Node, npm, or Go anywhere in the build.

## You can see what a function may do

This program reads the first four bytes of its own file:

```kuda
pkg main

func read_header(path: str, buf: []mut u8) -> !usize uses /fs:ro {
    let fd = fs.open_ro(path)?
    defer fs.close(fd)
    return fs.pread(fd, 0, buf)
}

func main() -> !i32 uses /fs:ro, /io/stdout:wo {
    var buf: [4]u8
    let n = read_header("/proc/self/exe", buf)?
    println("{} bytes, second byte is {}", n, buf[1])
    return 0
}
```

```text
4 bytes, second byte is 69
```

`uses /fs:ro` says that `read_header` may read files. The row of `main` must cover everything that the program reaches, in your code and in the libraries. If it does not name the files, the network, the clock or other programs, and the program touches one of them, the build fails with `KD4201`. So one line tells you what a program can touch.

The rows of the other functions help a reader, but the compiler does not find every missing entry in them. In a project, the list `allow` in `kuda.toml` sets a limit for the whole program. [Capabilities](/docs/capabilities) explains the rules and their limits.

## There is no garbage collector, and you write no lifetimes

Data lives in one of these places:

- **Values.** Numbers, structs and fixed arrays live on the stack, and a copy is a new value.
- **Arenas.** `arena scratch(64KiB) { ... }` gives you a block of memory. Kuda frees all of it at the end of the block.
- **Linear structs.** A value of a `linear struct` must be used up exactly once. Put a connection or a key in one, and the build fails with `KD3101` when you forget it.

A slice borrows memory from one of them. The compiler refuses to let a slice outlive the array that it points into (`KD3002`), also when it leaves through a variable, a struct or a call. It does not find every such mistake, so [Memory and borrows](/docs/memory-and-borrows) lists the cases to check yourself.

## Errors are part of the signature

`-> u8 ! ParseError` returns a byte or a `ParseError`. You pass an error on with `?` or handle it with `match`. A `match` that misses an error does not build. There are no exceptions.

## The result is small, and you can look inside

`kuda build` writes the executable itself. It needs no C compiler, assembler or linker. The program that prints `hello, kuda` in [Getting started](/docs/getting-started) has 754 bytes on Linux for amd64, because a feature that you do not use adds nothing.

`kuda facts` shows the cost of each function: its code size and its stack use in bytes, and the system calls it can reach.

```sh
kuda facts hello.kd
```

```text
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
    234     112        152      2       0      1     no  system.printText  [write]
     82      48        208      1       0      0     no  main.main  [write]
     58      16         32      0       0      0     no  system.sys  [write]
     31      16         32      0       0      0     no  system.readWord  []
functions=4 code=405 file=754 data=578904 stack=208
```

`file` is the size of the program on the disk. `data` is memory that the program reserves when it starts, and it takes no room in the file.

## Checks that go further than types

| You write | You get |
| --- | --- |
| `@realtime(alloc = 0)` | The build refuses memory from an arena, channels, `par` and system calls that can wait, in that function and in all it calls |
| `@budget(stack = 4KiB)` | The build refuses a function that can use more stack |
| `@wire(size = 24)` | The build refuses a struct that does not have exactly that size |
| `@deterministic` | The build refuses the shortcuts of `@fastmath`, in that function and in those it calls |
| `@constant_time` | The build checks branches, indexing, mutable-memory aliases, and variable-latency division on secret arguments |
| `kuda verify` | A search for indexes out of range, zero divisors, and broken `verify` invariants |
| `--seal --facts --proof` + `verify-receipt` | Kernel syscall/Landlock sealing, ML-DSA-65 signed receipts, SHA-256-bound `.facts.json` and `.proof.json` verification |
| Release & flagship verification | 103-suite release runner (`scripts/run_suites.kd`, including `test_kudac_crypto_vectors`), stage-2/3/4 self-host fixed-point gate (`scripts/package_selfhost_native.kd`), and the one-command `bench/flagship` showcase (`kuda run bench/flagship -- /abs/path/to/kuda`) |

[Verification](/docs/verification) shows each of them in a program.

## One language, several places to run

The same compiler builds static native executables for Linux, Windows, macOS, and iOS; WebAssembly modules with `simd128` elementwise float loops; JavaScript modules for browser pages via `x.browser`; Go packages; NVIDIA PTX kernels; and standalone WebGPU HTML graphs. Native programs can use desktop Vulkan/Metal/direct Linux display (`--direct-display`) and pinned desktop worker cells (`std.cell`). [Compilation targets](/docs/targets) says what fits where.

## What you give up

- **Explicit memory sizing.** There is no general garbage-collected heap. You choose a size for arrays and arenas before filling them, and fixed buffers fail closed when full.
- **Target subsets.** Native programs support closures, enums with data, and explicit `Vec<T, N>` types. `wasm32` supports `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` (`v128`/`simd128`) operations, elementwise `simd128` loops, and zero-import `std.sci`, but not other vector shapes (`KD2410`), vector masks, integer vector division, shuffle, `str` values, or tuples yet. Unsupported constructs stop the build at the exact line (typically `KD2415`, or `KD2410` for unsupported vector shapes).
- **Young ecosystem & independent review.** The standard library is self-contained and broad, while third-party packages are still growing. Kuda runs automated RFC/NIST/FIPS/Wycheproof-derived known-answer suites, but nobody outside the project has performed a third-party human cryptographic audit of `std.tls` or the other crypto modules; install `git` so `kuda get` uses your system TLS stack.
- **Strict verification caveats.** `kuda verify` counterexamples are real bugs; `verify passed` means the search found none under its model. Runtime bounds checks stay in place unless elided.

## When Kuda fits

Choose Kuda for a small tool, server, renderer, or numeric kernel that you want to copy as one static file, for code whose permissions and signed build receipts somebody will audit, or for real-time math that must run without GC pauses.

Choose something else when you need a massive third-party package registry, a mature interactive GUI debugger, or a frozen ecosystem ABI.
