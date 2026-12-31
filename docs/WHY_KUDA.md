# Why Kuda

This page is for people who wonder whether Kuda is worth their time. Kuda is designed to stand alone with zero external dependencies—one self-hosted binary that compiles, verifies, renders, serves, and seals without pulling in a C toolchain, runtime VM, or sprawling package tree. Each section makes one claim and shows a program or a message that you can reproduce. The last section says where Kuda is not ready.

## A signature says what a function may touch

A function that reads files says `uses /fs:ro`. The row of `main` must cover everything that the program reaches, in your code and in the libraries. So you can read one line, the first line of `main`, and know what the program can touch.

This function claims to work on text, but it also writes a file:

```kuda
pkg main

func Title(name: str) -> str {
    // The next line needs `uses /fs:rw`, so this program does not build.
    let log = fs.write_file("title.log", name.bytes())
    return name
}
```

```text
$ kuda check title.kd
title.kd:5:15: KD4201 at byte 129: required capability is missing from uses
```

The check of `main` is complete. The check of other functions is not: such a row can miss an entry, for example one for the clock. [The language specification](SPEC.md#41-paths-and-modes) has the exact rule.

The same rows work after the build. `kuda build --seal` makes the kernel stop a program that does more, and `--sign-key` attaches an ML-DSA-65 signature to the `.kuda.seal` receipt so `kuda verify-receipt --require-signed --require-facts` binds the binary and its measured facts to a trusted key. `kuda cell-run` starts Linux programs with only the folders you name, and `std.cell.SpawnPinned` runs pinned desktop workers inside macOS `sandbox-exec` or Windows AppContainer sandboxes. [The sandbox](CELLS_RUNTIME.md) shows both.

## An error has a name, and you cannot forget it

A function returns `T ! E`: a value, or one of the errors in the enum `E`. A `match` that leaves one out does not build (`KD3201`). `?` passes an error to the caller. There are no exceptions, so every place where a function can end early is visible. The [README](../README.md) has a complete example.

## A value holds only the data of its case

A shape is a dot, a circle or a rectangle, and only the circle has a radius. An enum says that, so nobody can read the radius of a rectangle:

```kuda
pkg main

enum Shape {
    Dot,
    Circle(f64),
    Rect { w: f64, h: f64 },
}

func Area(s: Shape) -> f64 {
    return match s {
        .Dot => 0.0,
        .Circle(r) => 3.14159 * r * r,
        .Rect { w, h } => w * h,
    }
}

func main() uses /io/stdout:wo {
    println("{:.2}", Area(.Circle(2.0)))
}
```

This prints `12.57`. Add a case to `Shape`, and every `match` that misses it stops the build (`KD2301 … no arm for`). The compiler manual has more on [enums with data](../kudac/standalone/README.md#enums-with-data-and-match).

## No garbage collector, and no lifetimes to write

Memory comes from the stack, from static variables, or from an arena: a block of memory that is freed as a whole at the end of its scope. You write no lifetime annotations.

```kuda
pkg main

func Size(path: str) -> !usize uses /fs:ro {
    var n: usize = 0
    arena space(64KiB) {
        let text = fs.read_file(space, path)?
        n = text.len
    }
    return n
}

func main() ! uses /fs:ro, /io/stdout:wo {
    println("{} bytes", Size("notes.txt")?)
}
```

If `Size` returned `text` itself, the slice would outlive its memory, and the compiler refuses that with `KD3002 … escaping or overlapping borrow`. It follows the slice through other names, structs and calls. The manual lists [the mistakes that it still misses](../kudac/standalone/README.md#still-accepted-although-wrong).

An index outside a slice and a division by zero do not read wrong memory either. They end the program with a message and status 70.

## Two tasks cannot write one variable by accident

The branches of `par` run at the same time, and the block ends when all of them have ended. The compiler looks for a variable that two branches touch:

```kuda
pkg main

func main() uses /io/stdout:wo {
    let results = chan<i64>(2)
    par {
        {
            results <- 3 * 3
        }
        {
            results <- 4 * 4
        }
    }
    println("{}", <-results + <-results)
}
```

This prints `25`. If both branches added to a shared `total` instead, `kuda check` would stop with `KD3007 … data race: a par branch writes a variable that another branch uses`. [Platforms and concurrency](MULTIPLATFORM_AND_CONCURRENCY.md) says what this check does not see.

## You can state a rule and have it proved

A `verify` block holds conditions about your functions. `kuda verify` proves each one for all inputs, or prints inputs that break it. This function decides whether a voter gives a candidate its vote:

```kuda
pkg main

func Accepts(term: u64, vote: u64, newTerm: u64, candidate: u64) -> bool {
    return newTerm > term || (newTerm == term && (vote == 0 || vote == candidate))
}

verify "one vote per term"(term: u64, vote: u64, newTerm: u64, candidate: u64) {
    verify.invariant(!Accepts(term, vote, newTerm, candidate) || newTerm != term || vote == 0 || vote == candidate, "a second candidate gets no vote")
}
```

```text
$ kuda verify vote.kd
vote.kd:7:1: verify block 1 PROVED (1 invariants)
verify passed
```

Replace `vote == 0 || vote == candidate` in the function with `true`, and the answer is `COUNTEREXAMPLE … inputs [0,18446744073709551615,0,0]`.

For proofs produced outside Kuda, [`examples/lrat`](../examples/lrat/README.md) checks SAT solver LRAT certificates in a zero-allocation streaming verifier. Build with `--seal=strict --facts --sign-key=<key>` and run `kuda verify-receipt --require-signed --pubkey "$PK" --require-facts` to bind the executable to its `.facts.json` (verified via `/proc/self/fd` device/inode identity) and ML-DSA-65 receipt signature.

[Verification](VERIFICATION.md) says which conditions it can decide.

## One source, several targets

The same function can run in a native program, in a web page, and in a Go program—with 3-way SIMD across `amd64` (SSE2/AVX2), `arm64` (NEON), and `wasm32` (`simd128`):

```kuda
pkg dot

func Dot(a: []f32, b: []f32) -> f32 {
    var sum: f32 = 0.0
    for i in 0..a.len {
        sum += a[i] * b[i]
    }
    return sum
}
```

```sh
kuda build --target=wasm32 dot.kd dot.wasm
kuda build --target=gopkg dot.kd dot.go
```

The WebAssembly module has 289 bytes and imports nothing. On `wasm32`, elementwise `[M]f32` loops lower to `simd128` instructions and zero-import `std.sci` brings outward-rounded IEEE-754 intervals (`Interval64`/`Interval32`), checked strided views, and fixed-capacity `GradTape64` reverse-mode AD directly to the browser. The Go file has 628 bytes and needs only the package `math`.

Native programs go further without external toolchains: `std.window` (static X11 on Linux, Win32 GDI on Windows), `std.gpu` (`KFG4` coarse frame graphs), Vulkan XCB / `--direct-display` (`VK_KHR_display` or headless surface), Metal graphs on Apple silicon, and pinned desktop cells (`std.cell.SpawnPinned`). Browser targets (`--target=browser`) link local packages, embed binary assets, and compile `std.scene` / `std.water` OpenPBR WebGPU scenes. The manual lists [the few forms that the native compiler does not support](../kudac/standalone/README.md#forms-that-the-native-compiler-does-not-support).

## The toolchain is one file

`kuda` is a static pure-Kuda program for Linux/amd64 of about 15 MB (`15.7 MB` / `~15.0 MiB` on `stage3` builds from this branch). It holds the compiler, 58 embedded `std.*` modules, the formatter, the strict linter, the test runner, the verifier, the fact checker, the Selena shader compiler, and the servers for editors and agents. It needs no C compiler, no assembler, and no linker—also when it builds for another platform.

The compiler is written in Kuda and compiles itself. The second and the third generation are the same byte for byte, and [you can check that](SELF_HOSTING.md).

Programs are small because they hold only what they use. A program that prints `hello` has 746 bytes on Linux/amd64. [Benchmarks](../BENCHMARKS.md) has more sizes and the commands to measure them.

## When to stay on `std.*` vs. pull in Shimu or DeltaDB

Zero dependencies is the default, not a dogma. Stay on Kuda's built-in `std.*` modules unless an external package delivers a concrete architectural layer you would otherwise rebuild from scratch:

- **Stay on `std.*` alone** for CLIs, daemons, parsers (`json`/`toml`/`csv`/`cbor`/`xml`), TLS 1.3/mTLS/PQ UDP networking, Plan 9 9P, ML-DSA-65/ML-KEM-768/P-256 cryptography, scientific kernels (`std.sci` intervals, views, `GradTape64`, TurboQuant), `std.textlayout` typography, `std.window`/`std.gpu` desktop apps, and all 3D rendering (`std.selena` shaders and pass graphs, `std.render` path tracing/ReSTIR/SVGF, `std.mtlx`, `std.usda`, `std.camera`, `std.scene`, `std.scene3d`, `std.stage`, `std.studio`, `std.keyframes`, `std.color`, and browser WebGPU scene modules in `stdlib/browser/*`).
- **Pull in [Shimu](https://github.com/odvcencio/shimu)** when you want its web framework utilities layered on top of `std.http` and `std.web`: file-based routing, zero-alloc chunked SSR, single-file reactive `.kdm` (`shimu split` into 7 capability-gated SMT-verified artifacts for `@query`/`@derive`/`@action`/`@live`/`@optimistic`), CSRF/OAuth/session actions (`web/auth`, `web/action`, `web/oauth`), KDB v1 binary DOM patches with `optimistic.js` (2.5 KiB), reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2 + ALPN + PQ mesh hub, `shimu verify --app`/`plan`/`release`/`replay`, and web utilities (SEO/feeds, assetpipe/imagepipe, content, rate limiting, traps, syntax highlighting, API reference, telemetry, WebMCP, and UI components).
- **Pull in [DeltaDB](https://github.com/odvcencio/deltadb)** when embedded files and caller-owned in-memory slices are not enough and you need a multimodel persistent or distributed state engine (SQL transactions, KV/RESP3, vector search, full-text, PGWire v3, Raft).

For example, `kuda.m31labs.dev` uses Shimu for its web-framework layer (routing, SSR, SEO, syntax highlighting, auth/CSRF, rate limiting, API search, and static files), while Kuda renders the 3D scenes (Parallax, Knight, and classic WebGPU).

## Where Kuda is not ready

- The language is at `v0.x`. A new version can change it.
- The compiler is packaged for Linux only, on amd64 and arm64. To get one for macOS on Apple silicon or for Windows, [build it](SELF_HOSTING.md) with the Linux one.
- For Windows programs, the build refuses `--seal`, `--tape`, `--facts`, `--instrument`, `--pprof` and `--io=uring`.
- Direct Vulkan display (`--direct-display`) and pinned desktop cells (`std.cell.SpawnPinned`) are implemented for Linux/macOS/Windows targets; hardware display validation and native macOS/Windows host runs remain ongoing.
- A rename in the editor changes one package. It does not change other packages that use the name.
- Nobody outside the project has reviewed the TLS client (`std.tls`) or the post-quantum mesh (`std.mesh`).
- Proofs cover the conditions that you write in `verify` blocks. `@requires` and `@ensures` on a function are not proved and not checked at run time.
- No command measures that `@constant_time` code runs in the same wall-clock time for every secret; the compiler checks structural rules (no secret branch, variable division, secret index, or indirect call).

## The name

Kuda's symbol is `δ&`, read "Delta And". It stands for Delta Andromedae, a star in the constellation Andromeda. The project comes from M31 Labs, and M31 is the Andromeda galaxy.

Two ideas in the language are older than it. Capabilities are paths because Plan 9 showed every resource as a path. `par`, `chan` and `alt` follow the languages Alef and Limbo.
