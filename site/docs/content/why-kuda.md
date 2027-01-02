# Why Kuda

[[toc]]

Kuda is built for programs that should ship as one small, predictable, auditable static binary with zero third-party dependencies: servers, command-line tools, scientific kernels, games, and 3D renderers. This chapter shows what Kuda gives you out of the box, what it costs you, when to add higher layers such as Shimu or DeltaDB, and when another language is the better choice.

## Zero dependencies first — when to add Shimu or DeltaDB

The bundled standard library ships **62** embedded `std.*` modules (59 registered plus compiler-linked `std.text`, `std.sort`, and `std.crypto`, alongside 7 `--browser=` WebGPU modules in `v0.26.0`, plus `std.gpu.pprof` added post-release in `fb025dea`; `x.browser` is only linked under `--target=browser`) covering far more than a minimal C runtime: HTTP/1.1 and HTTPS with TLS 1.3, JSON/CSV/TOML/XML/CBOR, SQL-free wire framing, classical cryptography checked by the official `C2SP/wycheproof` corpus (`1,977/1,977`) and OpenSSL 3.0.13 differential oracle (`168/168`), post-quantum cryptography (`std.pqc`, `std.mldsa`) checked by FIPS 203/204 ACVP `tcId=26` and companion suites, `std.mdpp` Markdown++ rendering, `std.textlayout` font authoring and i18n/BiDi shaping, `std.sci` certified `Interval64` transcendentals/AD/TurboQuant, `std.window` desktop surfaces, `std.gpu` render graphs, `std.selena` shaders, `std.render` path tracing, `std.camera`, `std.color`, `std.mtlx`, `std.usda`, and `std.stage`. Before pulling in an external package, check `/docs/stdlib` and `/api` — most tools and services need nothing beyond `std.*`.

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

As of `v0.26.0` (`#715`), **every non-hidden function (exported or private) and callback** must declare its minimal `uses` row (`KD4201`), `@audited_unsafe` encapsulates `/unsafe/*`, and `allow` in `kuda.toml` sets a project-wide upper bound (`KD4202`). [Capabilities](/docs/capabilities) explains the rules.

## There is no garbage collector, and you write no lifetimes

Data lives in one of these places:

- **Values.** Numbers, structs and fixed arrays live on the stack, and a copy is a new value.
- **Arenas.** `arena scratch(64KiB) { ... }` gives you a block of memory. Kuda frees all of it at the end of the block.
- **Linear structs.** A value of a `linear struct` must be used up exactly once. Put a connection or a key in one, and the build fails with `KD3101` when you forget it.

A slice borrows memory from one of them. The compiler refuses to let a slice outlive the array that it points into (`KD3002`), also when it leaves through a variable, a struct or a call. It does not find every such mistake, so [Memory and borrows](/docs/memory-and-borrows) lists the cases to check yourself.

## Errors are part of the signature

`-> u8 ! ParseError` returns a byte or a `ParseError`. You pass an error on with `?` or handle it with `match`. A `match` that misses an error does not build. There are no exceptions.

## The result is small, and you can look inside

`kuda build` writes the executable itself. It needs no C compiler, assembler or linker. The program that prints `hello, kuda` in [Getting started](/docs/getting-started) has **730 bytes** on Linux for amd64 (and `bench/flagship`'s `println("hello")` also measures `730 B`, `159.86 us` median warm launch), because a feature that you do not use adds nothing.

`kuda facts` shows the cost of each function: its code size and its stack use in bytes, and the system calls it can reach.

```sh
kuda facts hello.kd
```

```text
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
    208     112        152      2       0      1     no  system.printText  [write]
     82      48        208      1       0      0     no  main.main  [write]
     58      16         32      0       0      0     no  system.sys  [write]
     31      16         32      0       0      0     no  system.readWord  []
functions=4 code=379 file=730 data=578936 stack=208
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
| `kuda verify --strict` | Fail closed (exit `1`) on any `COUNTEREXAMPLE` or `UNPROVEN` obligation, including `@requires`/`@ensures` scalar fragment and `verify` blocks |
| `--seal --facts --proof` + `verify-receipt` | Kernel syscall/Landlock sealing, ML-DSA-65 signed receipts, SHA-256-bound `.facts.json` and `.proof.json` verification (binary-last 4-file staging with rollback on detected errors) |
| Crypto verification (`v0.26.0`) | Official `C2SP/wycheproof` **`1,977 / 1,977`**, OpenSSL 3.0.13 differential oracle **`168 / 168`**, RFC/NIST/FIPS KATs ([Crypto verification](/docs/crypto-verification)) |
| Release & flagship verification | **110/110** release suites (`scripts/run_suites.kd`), **5/5** live multi-OS CI, stage-2/3/4 self-host fixed-point gate (`scripts/package_selfhost_native.kd`), and `bench/flagship` (`kuda run bench/flagship -- /abs/path/to/kuda`) |

[Verification](/docs/verification) shows each of them in a program.

## One language, several places to run

The same compiler builds static native executables for Linux, Windows (**97.6%** MIR codegen, `#726`), macOS, and iOS; WebAssembly modules with explicit `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` `simd128` (`#631`); portable cross-GPU `@kernel` (`ptx|wgsl|metal|spirv`, `#668`, `#714`); compile-time MIR `@grad` autodiff (`#670`); JavaScript modules via `x.browser`; Go packages; and standalone WebGPU HTML graphs. Native programs can use desktop Vulkan/Metal, pure-GPU Wayland Vulkan WSI (`--wayland-display`, `#722`), direct Linux display (`--direct-display`), and pinned desktop worker cells (`std.cell`). [Compilation targets](/docs/targets) says what fits where.

## What you give up

- **Explicit memory sizing.** There is no general garbage-collected heap. You choose a size for arrays and arenas before filling them, and fixed buffers fail closed when full.
- **Target subsets.** Native programs support closures, enums with data, and explicit `Vec<T, N>` types. `wasm32` supports `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` (`v128`/`simd128`) operations, elementwise `simd128` loops, and zero-import `std.sci`, but not other vector shapes (`KD2410`), vector masks, integer vector division, shuffle, `str` values, or tuples yet. Unsupported constructs stop the build at the exact line (typically `KD2415`, or `KD2410` for unsupported vector shapes).
- **Young ecosystem & honest verification gaps.** Kuda passes **1,977 / 1,977** official `C2SP/wycheproof` vectors and **168 / 168** OpenSSL 3.0.13 differential checks, **but** no independent third-party human cryptographic audit has been performed, `std.ec` lacks an ECDH `Shared` API, physical GPU silicon dispatch parity for `@kernel` is not yet tested in CI, and external Homebrew/WinGet tap submissions plus commercial OS code signing remain pending. Install `git` so `kuda get` uses your system TLS stack.
- **Strict verification caveats.** `kuda verify --strict` fails closed on `UNPROVEN` obligations; `verify passed` means no counterexample was found under the verifier's model. Runtime bounds checks stay in place unless elided.

## When Kuda fits

Choose Kuda for a small tool, server, renderer, or numeric kernel that you want to copy as one static file, for code whose permissions and signed build receipts somebody will audit, or for real-time math that must run without GC pauses.

Choose something else when you need a massive third-party package registry, a mature interactive GUI debugger, or a frozen ecosystem ABI.
