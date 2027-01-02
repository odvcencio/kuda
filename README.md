<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/kuda-m31-lockup-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/brand/kuda-m31-lockup-light.svg" />
    <img alt="Kuda — M31 Labs" src="assets/brand/kuda-m31-lockup-dark.svg" width="640" />
  </picture>
</p>

# Kuda (`δ&` — *Delta Andromedae*)

Kuda is a systems language with no garbage collector and no external toolchain. Every non-hidden function (exported or private) and callback declares minimal `uses` rows, such as `uses /fs:ro`, listing everything it may touch, and the compiler refuses any function that touches more (`KD4201`, `#715`). One self-hosted pure-Kuda binary of about 18 MB (`18,020,850` bytes on `v0.26.0` Linux/amd64) bundles the compiler, formatter, strict linter, test runner, formal verifier (`--strict`), fact checker, warm CoW `kuda daemon`, LSP/MCP servers, Selena shader compiler, and 64 embedded `std.*` modules (61 named `std.*=` entries plus compiler-linked `std.text`, `std.crypto`, and `std.sort`, split into 26 Tier-1 core and 38 Tier-2 frontier modules; see `kuda api tiers`, alongside 8 `--browser=` WebGPU modules including `std.gpu.pprof` in `v0.26.1+`). It builds programs for Linux, macOS, Windows, iOS, WebAssembly, the browser, and GPUs (`ptx|wgsl|metal|spirv`) with zero external dependencies.

The documentation site is [kuda.m31labs.dev](https://kuda.m31labs.dev).

## What it looks like

This program counts the lines of a file. Save it as `count.kd`:

```kuda
pkg main

const Newline: u8 = 10

enum CountErr {
    NotFound,
    Empty,
}

// It reads files.
func Lines(path: str) -> usize ! CountErr uses /fs:ro {
    guard fs.exists(path) else {
        fail CountErr.NotFound
    }
    let text = fs.mmap_ro(path)
    guard text.err == 0 && text.val.len > 0 else {
        fail CountErr.Empty
    }
    defer fs.munmap(text.val)
    var n: usize = 0
    for b in text.val {
        if b == Newline {
            n += 1
        }
    }
    return n
}

func main() uses /fs:ro, /io/stdout:wo {
    let path = os.argv(1)
    match Lines(path) {
        Result.Ok(n) => println("{path}: {n} lines"),
        CountErr.NotFound => println("{path}: no such file"),
        CountErr.Empty => println("{path}: nothing to count"),
    }
}
```

```text
$ printf 'one\ntwo\nthree\n' > notes.txt
$ kuda run count.kd -- notes.txt
notes.txt: 3 lines
$ kuda run count.kd -- nope
nope: no such file
```

Three things to notice:

- **Capabilities.** `uses /fs:ro` says that a function reads files. Take it out of `main` or `Lines` (or any helper that reaches it) and `kuda check` stops with `KD4201 … required capability is missing from uses`. Capability rows are enforced on every function, not only `main`: see [the specification](docs/SPEC.md#41-paths-and-modes).
- **Typed errors.** `usize ! CountErr` is a count or one of two errors. Leave out an arm of the `match` and `kuda check` stops with `KD3201 … match does not cover every error case`.
- **No garbage collector.** The file is mapped into memory, and `defer` unmaps it when the function returns. `kuda build -o count count.kd` makes a static program of about 5 KB.

## Install

You need a Linux machine. The steps below are for amd64. On arm64, write `arm64` in place of `amd64`.

**From a release archive.** Take `kuda-selfhost-linux-amd64.tar.gz` and the `.sha256` file beside it from the [releases page](https://github.com/odvcencio/kuda/releases), then:

```sh
sha256sum -c kuda-selfhost-linux-amd64.tar.gz.sha256
tar -xzf kuda-selfhost-linux-amd64.tar.gz
cd kuda-selfhost-linux-amd64
sha256sum -c SHA256SUMS
install -D -m 755 bin/kuda "$HOME/.local/bin/kuda"
```

`bin/kuda` is all you need: the standard library is inside it. Put `~/.local/bin` on your `PATH` and check:

```text
$ kuda version
kuda 0.26.1 (pure-Kuda native compiler, linux/amd64)
```

**From source.** Kuda is written in Kuda, so you need a working `kuda` first. In a checkout of this repository:

```sh
export KUDA_BIN="$(command -v kuda)"
"$KUDA_BIN" run build.kd -- install
```

`install` compiles the compiler with your `kuda`, compiles it again with the result, and checks that both results are the same. If your `kuda` is another version, such as the newest release, it compiles a third time and compares the last two; if it cannot load the full `native.libs` bundle directly (such as `v0.20.0`'s 8 MiB limit), `build.kd` automatically bootstraps a slim stage-0 compiler from `kudac/standalone/bootstrap.libs` first. Then it writes `dist/kuda` and copies it to `~/.local/bin`; set `PREFIX` for another place. `build` in place of `install` stops after `dist/kuda`.

## First steps

```text
$ kuda new hello
created kuda project "hello" in hello
$ cd hello
$ kuda run .
hello from kuda
$ kuda check .
check passed (1 declarations)
```

The folder holds `main.kd` and `kuda.toml`, the project file with its name, version and allowed capabilities. `kuda init` makes the same project in the current folder.

Tests live beside the code. Add a function and a test to `main.kd`:

```kuda
func Greeting(polite: bool) -> str {
    if polite {
        return "good morning"
    }
    return "hey"
}

test "greets politely" {
    assert(Greeting(true) == "good morning")
}
```

```text
$ kuda test .
PASS greets politely
tests=1 passed=1 failed=0
```

`kuda check --json` prints the errors as JSON. `kuda fmt main.kd` prints the file in the standard format, and `kuda fmt --check main.kd` fails if the file differs from it. `kuda fix main.kd` proposes missing `uses` entries for `main` plus conservative `KD7015`/`KD7019` rewrites. `kuda verify --strict` exits `1` on any `UNPROVEN` obligation (`#712`). `kuda test --cell` isolates each test in a fresh Linux cell, `--embed name=path` passes embedded assets directly, and `--changed` skips unchanged tests. `kuda build --jobs=<N>` runs parallel MIR codegen with a 4-target bit-exact `.kfc` cache (`#669`, `#718`, `#726`), and `kuda daemon start` enables warm CoW fork-server builds on Linux (`#720`, `#725`). `kuda build -o hello .` writes the program, and `scripts/package_selfhost_native.kd --all-platforms` archives all four native host targets (including `kuda-selfhost-windows-amd64.zip`) with header checks and `SHA256SUMS` (`110/110` release suites, 5/5 green multi-OS CI on `v0.26.0`). `kuda help` lists every command, and `kuda help build` explains one.

## What ships with zero dependencies — and when to add a layer

Kuda stands alone out of the box: a single `kuda` executable covers systems programming, networking, post-quantum cryptography, scientific kernels, shader compilation, desktop windows, and markup without installing a C toolchain, package ecosystem, or runtime VM.

| Domain | Included in `std.*` and the `kuda` binary (64 embedded modules) |
| --- | --- |
| Systems & network | `std.fs`, `std.env`, `std.path`, `std.tar`, `std.flate`, `std.http`, `std.https`, `std.url`, `std.tls` (TLS 1.3 + ALPN + mTLS), `std.x509`, `std.mesh` (PQ UDP), `std.plan9` (9P2000.L), `std.cell` (Linux sealed cells + pinned macOS/Windows workers), `std.evdev` |
| Crypto & proofs | `std.crypto`, `std.sha512`, `std.aead`, `std.x25519`, `std.ec` (constant-time P-256 signing), `std.rsa`, `std.bigmod`, `std.pqc` (ML-KEM-768, SHA-3/SHAKE), `std.mldsa` (ML-DSA-65), `std.factotum`, `--seal` ML-DSA-65 receipts, `--facts`/`verify-receipt --require-facts`, proof-carrying `--proof`/`--require-proof` 4-file receipts, `kuda verify --strict` + static `@requires`/`@ensures`, LRAT proof checking (`--stats`), `C2SP/wycheproof` (`1,977/1,977`) & OpenSSL 3.0.13 differential oracle (`168/168`) |
| Science & SIMD | 3-way SIMD (`amd64` SSE2/AVX2, `arm64` NEON, `wasm32` `simd128` incl. explicit `Vec<f32, 4>`/`Vec<f64, 2>`/`Vec<i32, 4>`/`Vec<u32, 4>`), `std.math`, `std.math3d`, `std.decimal`, `std.sci` (certified outward-rounded IEEE-754 intervals & transcendentals, strided views, `GradTape64` reverse-mode AD, FFT, TurboQuant) on native and zero-import `wasm32`, MIR `@grad_of`/`@value_and_grad` (`KD2602`) |
| Graphics, shaders & desktop | `std.window` (static X11 + live resize/gamepad / Win32 GDI), `std.gpu` (`KFG4` coarse frame graphs), `std.selena`, `std.render` (OpenPBR/spectral path tracing, ReSTIR, SVGF, NanoVDB), `std.color` (ACES 2.0/spectral), `std.camera`, `std.mtlx`, `std.usda`, `std.scene`, `std.stage`, `std.studio`, `std.keyframes`, `std.imageqa`, `std.media`, `std.scene3d`, `std.textlayout` (i18n/BiDi/TTF/WOFF2), `--wayland-display` (pure-GPU Wayland Vulkan WSI), `--direct-display` (Linux Vulkan `VK_KHR_display` / headless), browser WebGPU modules (`stdlib/browser/*`, including `std.gpu.pprof` in `v0.26.1+`) |
| Web & markup | `std.web` (HTTP/1.1 framing, WebSocket, SSE, signed sessions/CSRF, 24-byte `GSXM` patches), `std.mdpp` (Markdown++ with MathML), `std.json`, `std.toml`, `std.csv`, `std.cbor`, `std.xml`, `std.base64`, `std.hex`, `std.uuid`, `std.wire`, browser `std.scene` / `std.water` |

### Kuda `std.*` vs. Shimu (and DeltaDB)

Set a high bar for external dependencies: add one only when it contributes a substantial, concrete architectural layer on top of `std.*`.

| Need | Use | Why |
| --- | --- | --- |
| CLIs, daemons, parsers, crypto, protocols, numerical kernels, `wasm32` modules, desktop tools, and all 3D rendering (Selena shaders, path tracing, OpenPBR/MaterialX/OpenUSD, browser WebGPU scenes) | **Kuda `std.*` alone** | Zero external dependencies, one static binary, minimal capability surface. |
| File-based routing, zero-alloc chunked SSR, single-file reactive `.kdm` (`shimu split` into 7 capability-gated SMT-verified artifacts), CSRF/OAuth/session actions (`web/auth`, `web/action`, `web/oauth`), KDB v1 binary DOM patches + `optimistic.js`, reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2 + ALPN + PQ mesh hub, `shimu verify --app`/`plan`/`release`/`replay`, or web utilities (SEO/feeds, assetpipe/imagepipe, content, rate limiting, traps, syntax highlighting, API reference, telemetry, WebMCP, UI components) | **[Shimu](https://github.com/odvcencio/shimu)** | Web framework and reactive UI layer built on top of Kuda's `std.http` and `std.web`. Kuda owns 3D rendering entirely. |
| Multimodel persistent or distributed state (SQL transactions, KV/RESP3, vector search, full-text, PGWire v3, Raft) | **[DeltaDB](https://github.com/odvcencio/deltadb)** | Full database engine when embedded files and caller-owned in-memory slices are not enough. |

## What it builds for

| Build with | You get |
| --- | --- |
| `kuda build -o app .` | A static Linux/amd64 program |
| `--platform=linux/arm64` | A static Linux/arm64 program |
| `--platform=darwin/arm64` | A macOS program for Apple silicon (including Metal graphs and pinned desktop cells) |
| `--platform=windows/amd64` | A Windows program (including Win32 GDI windows, triangle overlays, and AppContainer desktop cells) |
| `--platform=ios/arm64` | The program inside an iOS app. `ios-simulator/arm64` is for the simulator. |
| `--wayland-display` | A Linux/amd64 window program presenting through pure-GPU Wayland Vulkan WSI (`#722`) |
| `--direct-display` | A Linux/amd64 window program presenting through Vulkan `VK_KHR_display` or headless surface with no desktop display server |
| `--target=wasm32` | A WebAssembly module with `simd128` explicit vectors & elementwise `[M]f32` loops and zero-import `std.sci` |
| `--target=browser` | A JavaScript ES module that links local packages, embeds assets, and compiles `std.scene` / `std.water` OpenPBR WebGPU scenes |
| `--target=gopkg` | A Go source file of numeric functions. In `main`, `-o <folder>` writes a package with assembly for amd64 and arm64. |
| `--target=ptx\|wgsl\|metal\|spirv` | Portable `@kernel` compute kernels (`#668`, `#714`) or CUDA `par for` kernels (`--target=ptx`) |
| `--target=webgpu` | One HTML page that runs a [Selena pass graph](docs/SELENA_GRAPHS.md) with WebGPU. |

[Platforms and concurrency](docs/MULTIPLATFORM_AND_CONCURRENCY.md) says what each platform leaves out.

## Compile a shader and render a scene

Run these commands in a checkout of this repository. The output names must be new.

```sh
kuda check examples/selena/transport/path.sel
kuda build -o studio-shader examples/selena/transport/path.sel
kuda run examples/selena/limits -- porcelain.glb --preview --texture 512
kuda run examples/selena/transport -- render studio --draft --size 160 200 --samples 8
```

1. The first command checks a [path tracer](examples/selena/transport/path.sel) and writes nothing.
2. The second writes the shader as WGSL and Metal, and a plan of its bindings, to `studio-shader/`.
3. The third writes a vessel as a [GLB model with textures](docs/SELENA_GLB.md).
4. The last draws the scene on the CPU and writes `studio/image.png` and `studio/linear.exr`. On Apple Silicon, write `gpu` in place of `render` to run the [shader on Metal](docs/SELENA_TRANSPORT.md).

| Command | Result |
| --- | --- |
| `kuda check <file.sel>` | The errors of a shader or a pass graph |
| `kuda build -o <new-directory> <file.sel>` | WGSL, Metal and the bindings |
| `kuda selena [--material <name>] [--compute] --wgsl <file.sel>` | One stage on the terminal. `--metal` prints Metal. |
| `kuda selena --plan <file.sel>` | The bindings of a shader, or the order of the passes of a graph, as JSON |

`examples/selena/graph/scene.sel` is a [pass graph](docs/SELENA_GRAPHS.md) with a compute shader, an indirect mesh draw and HDR effects. With `import std.selena`, a program can also [compile a shader in memory](docs/PACKAGES_AND_STDLIB.md#compile-a-shader-with-stdselena) or [shape a subdivision surface](docs/SELENA_LIMITS.md).

## Run a WebGPU scene at 1440p

[Open all five 1440p WebGPU benchmarks](https://kuda.m31labs.dev/benchmarks) (`Dock 07`, `High Pass`, `Whitecaps`, `Cut Glass`, and `Tidal Lock`) in your browser. Choose **Watch scene**, time a run, or download GPU pass profiles (`pprof` `.pb.gz`, `#733`, `#734`) and inspect them with `kuda pprof top`. All scenes render at 2560 × 1440.

To run [Dock 07](bench/scene3d/live/README.md) locally, start the preview from the Kuda source root with `kuda` on your path.

```sh
KUDA_BIN="$(command -v kuda)" kuda run bench/scene3d/live/preview
```

Open [localhost:3131](http://localhost:3131/) in a browser with WebGPU. Follow the courier or press **G** to explore the station. Press **H** for frame statistics.

For a two-million-triangle mountain flight, follow the [High Pass setup](bench/scene3d/live/README.md#fly-over-high-pass). It uses a compiler built from this checkout.

## Where to read next

Learn:

- [Why Kuda](docs/WHY_KUDA.md): what the language is for, with a sample for each claim.
- [Idiomatic Kuda](docs/IDIOMATIC_KUDA.md): how to write code that reads well. `kuda idioms` prints it.
- [Kuda Style Guide](docs/KUDA_STYLE_GUIDE.md): package layout, testing, verification, capabilities, and release checks. `kuda style` prints it.
- [Packages and the standard library](docs/PACKAGES_AND_STDLIB.md): projects, imports and dependencies.
- [Platforms and concurrency](docs/MULTIPLATFORM_AND_CONCURRENCY.md): cross-builds, `par` and channels.
- [Web pages and 3D graphics](docs/WEB_AND_GFX3D.md), [browser OpenPBR scenes](docs/BROWSER_SCENE.md), [cameras and thin-lens focus](docs/CAMERA.md), and [Kuda markup](docs/KUDA_MARKUP.md).

Look up:

- [Language specification](docs/SPEC.md).
- [The compiler manual](kudac/standalone/README.md): every command in detail.
- [Standard library map](stdlib/README.md). `kuda api <topic or word>` searches the reference offline, for example `kuda api tiers`, `kuda api std.hex`, or `kuda api std.selena`. `--json` prints JSON. Tier-1 core (26 modules) and Tier-2 frontier (38 modules) are generated into `internal/apidoc/modules.json` by `scripts/gen_apidoc.kd` and match [`SPEC.md` §9](docs/SPEC.md#9-release-candidate-contract-baseline-targeting-v0300).
- [Tools around the compiler](docs/TOOLING_AND_ENTERPRISE.md): editors, agents, merge and CI.
- [Verification](docs/VERIFICATION.md): what `kuda verify` proves, and what it does not.
- [Profiling](docs/PROFILING.md), [the sandbox](docs/CELLS_RUNTIME.md) and [Kuda from Go](docs/GO_INTEROP.md).
- [Model inference](docs/EOS_AND_TURBOQUANT.md): packed vectors and GPU kernels.
- [Fonts](docs/TYPEFACES_AND_FONTS.md), and shaders in Selena: [rays](docs/SELENA_RAYS.md), [volumes](docs/SELENA_VOLUME.md), [fibers](docs/SELENA_FIBERS.md), [patches](docs/SELENA_PATCHES.md), [fractals](docs/SELENA_FRACTALS.md), [micropolygons](docs/SELENA_MICROPOLYGONS.md), [BVH](docs/SELENA_BVH.md), [ray origins](docs/SELENA_RAY_FRAMES.md), [materials](docs/SELENA_PBR.md), [brushed metal](docs/SELENA_GGX.md), [color spaces and tone mapping](docs/SELENA_COLOR.md), [sampling](docs/SELENA_SAMPLING.md), [subdivision surfaces](docs/SELENA_LIMITS.md), [pass graphs](docs/SELENA_GRAPHS.md), [path tracing](docs/SELENA_TRANSPORT.md), [PNG images](docs/SELENA_FILM.md) and [GLB models](docs/SELENA_GLB.md).
- [Move a GoSX app to Kuda](docs/GOSX_MIGRATION.md).
- [Effects on a finished image](docs/SELENA_POST.md) in Selena: bloom, color grading, dithering and edge smoothing.
- [Benchmarks](BENCHMARKS.md), [flagship showcase](bench/flagship/README.md) (`kuda run bench/flagship -- /abs/path/to/kuda`), [changelog](CHANGELOG.md) and [roadmap](ROADMAP.md).

Internals:

- [How the compiler builds itself](docs/SELF_HOSTING.md) and [native code](docs/NATIVE.md).
- [Design rules](docs/ARCHITECTURE_INVARIANTS.md).

## Built with Kuda

- [Shimu](https://github.com/odvcencio/shimu): a web framework and reactive `.kdm` layer built on top of Kuda's `std.http` and `std.web` (routing, zero-alloc chunked SSR, CSRF/OAuth/session actions, KDB v1 live patches, HTTP/2 + ALPN + PQ mesh hub, verification/release tooling, and web utilities). Its site is [shimu.m31labs.dev](https://shimu.m31labs.dev).
- [DeltaDB](https://github.com/odvcencio/deltadb): a multimodel database engine with SQL transactions, KV/RESP3, vector storage, full-text search, PGWire v3, and Raft.

`kuda.m31labs.dev` itself uses Shimu for its web-framework layer (routing, SSR, SEO, syntax highlighting, auth/CSRF, rate limiting, API search, and static files), while Kuda renders the 3D scenes (Parallax, Knight, and classic WebGPU).

## Repository layout

| Folder | What it holds |
| --- | --- |
| `kudac/` | The compiler. The program is in `kudac/standalone/`, the library that it uses is in `kudac/`. |
| `stdlib/`, `x/` | The `std` and `x` modules that the compiler embeds |
| `emit/` | The Linux part of the runtime library |
| `grammar/` | The grammar, its parser table, and highlighting queries |
| `scripts/` | Test suites, release scripts and GPU kernel generators. `build.kd` in the root runs the common tasks. |
| `docs/` | The documents listed above |
| `examples/` | Sample programs. Start with `hello_cell.kd`, `wc_script.kd` and `kdgrep/`. |
| `editors/` | Support for VS Code, Neovim, Zed and Helix |
| `site/` | The documentation site, written in Kuda |
| `bench/`, `selfhost/`, `corpus/` | The [native and WebAssembly scene benchmark](bench/scene3d/RESULTS.md), the bootstrap record and test inputs for parsers |
| `internal/` | The text and generated `modules.json` (Tier-1 core / Tier-2 frontier) behind `kuda api` |
| `testdata/` | Shared `.kdm` and cryptographic test fixtures |
| `assets/` | Logos |

The source of the earlier compiler is at the Git tag `bootstrap-go-archive`. The standalone compiler implements `acid`, `fix`, `miri`, `mod`, `pprof`, `sim` and `verify-receipt` in Kuda. See [the tooling guide](docs/TOOLING_AND_ENTERPRISE.md#inspect-a-program).

## Contributing, security and licence

Read [CONTRIBUTING.md](CONTRIBUTING.md) before you open a pull request, and [SECURITY.md](SECURITY.md) to report a vulnerability. Kuda is under the [MIT licence](LICENSE).
