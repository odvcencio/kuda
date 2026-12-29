<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/kuda-m31-lockup-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/brand/kuda-m31-lockup-light.svg" />
    <img alt="Kuda — M31 Labs" src="assets/brand/kuda-m31-lockup-dark.svg" width="640" />
  </picture>
</p>

# Kuda (`δ&` — *Delta Andromedae*)

Kuda is a Plan 9-flavoured, zero-GC systems language with explicit capabilities, deterministic memory, formal verification, and direct native compilation. Source files use `.kd` (and `.kdm` for zero-VDOM markup), projects use `kuda.toml`, and as of **`v0.16.0`** the repository is **100% pure Kuda (zero `.go` files, zero Makefiles, zero shell scripts)** powered by the self-hosting native compiler in [`kudac/standalone/`](kudac/standalone/README.md). The retired Go-based Stage-0 compiler is archived at the git tag `bootstrap-go-archive` (last release `v0.15.1`).

> **Docs, live playground & WebGPU Scene3D:** **[kuda.m31labs.dev](https://kuda.m31labs.dev)** (built in pure Kuda + Shimu — source in [`site/`](site/)).
>
> Companion stack: for full-stack web apps, HTTP/WebSocket/SSE servers, KDB, DeltaDB integration, and WebGPU Scene3D, see **[Shimu](https://github.com/odvcencio/shimu)** ([shimu.m31labs.dev](https://shimu.m31labs.dev)). For ACID SQL, RESP3, and vector storage, see **[DeltaDB](https://github.com/odvcencio/deltadb)**.

## Compilation Targets

As of `v0.16.0` (current line **`v0.17.0`**), the active compiler on `main` is the self-hosted pure-Kuda native compiler in [`kudac/standalone/`](kudac/standalone/README.md) and [`kudac/`](kudac/README.md) — zero Go, zero C, zero assembler, and zero linker required:

| Target | Backend | Output |
| --- | --- | --- |
| `native` (default) | `kudac/standalone/` + `kudac/emit_native.kd` | Direct in-memory machine code: ELF64 (`linux/amd64`, `linux/arm64`, static self-hosting) and Mach-O 64 (`darwin/arm64`, ad-hoc signed, `libSystem` chained fixups). |
| `wasm32` | `kudac/emit_wasm32.kd` | Freestanding `wasm32` + `simd128` module with no WASI, TinyGo, or libc required. |
| `gopkg` | `kudac/emit_gopkg.kd` | `CGO_ENABLED=0` dual-mode Go package: `NOSPLIT` Plan 9 `.s` plus a pure-Go twin for `-race` and cross-builds. |
| `bin` (C23) | `kudac/emit_c23.kd` | Portable GNU23 C emission for `ftlc`/`zig cc`/`clang`/`gcc` (also supported via `bootstrap-go-archive` `v0.15.1`). |
| `ptx` | `scripts/ptx_*.kd` | Pure-Kuda CUDA PTX compute kernel generators (`sm_75`/`sm_80`/`sm_86`/`sm_90`/`sm_120`). |

The retired Go-based Stage-0 compiler (including the earlier `emit/js` and `emit/portable` packages) is preserved in git history at immutable tag `bootstrap-go-archive` (`v0.15.1`).

## Architecture & Highlights

- **Self-Hosted Pure-Kuda Compiler (`kudac/standalone/`, `kudac/`, `selfhost/`)**: `v0.17.0` ships a standalone zero-Go, zero-C native compiler for `linux/amd64`, `linux/arm64`, and `darwin/arm64` that passes Stage-2 == Stage-3 cryptographic fixed-point self-hosting. It includes the pure-Kuda CLI (`check`, `verify`, `build`, `run`, `test`, `facts`, `fmt`, `lint`, `doc`, `lsp`, `mcp`, `pkg`, `grammar`, `entity`, `merge`, `tape`), direct machine-code emission (`kudac/standalone/` and `kudac/emit_native.kd`), and **entity-native CRDT merge** (`kudac/entity.kd`). The retired Go-based frontend and MIR are preserved in git history under tag `bootstrap-go-archive` (`v0.15.1`).
- **Pure-Kuda Syntax & Type System**: Strictly `GLR=0` grammar (`grammar/kuda.rules` / `grammar/kuda.bin`, `0` external tokens, `glr_conflicts=0`). Features `func`, Go capitalization exports (no visibility keyword), Swift `"""..."""` dedented multiline strings, grouped `import`/`const`/`var`/`let (...)`, Go-style ASI, `guard ... else`, `errdefer`, `??`, `.Variant`, `@soa struct`, `for i, b in data`, `par for`, zero-alloc `"{expr}"` interpolation, `i128`/`u128` + `mul_hi`/`mul_wide`, `const` generics with arithmetic array dimensions, portable SIMD `Vec<T, N>`/`Mask<N>`, zero-alloc closures, fused iterators, tuple destructuring, static `trait`s + `@law` / `@equiv_to`, `linear` handles with LIFO `drop`, typed `T ! E` error unions, `@unit` dimensional algebra, `@wire @bits(N)` bitfields, `@fsm`/`@transition`, `@grad` autodiff, `@realtime` call-graph verification, and typed Plan 9 `capability` interfaces with linear generational `Grant` handles.
- **Pure-Kuda Repo Tooling (`build.kd`, `scripts/*.kd`)**: Zero `.go` files, zero Makefiles, and zero shell scripts anywhere in the repository. Task running (`build.kd`), policy gating (`scripts/check_policy.kd`), release packaging (`scripts/release_native.kd`, `scripts/release_zero_go_tarball.kd`), PTX generators, and native verification suites are all written in pure KudaScript.
- **Packages, Embedded Libraries & Go-Style / Smart Private Dependencies (`stdlib/`, `x/`)**: Flat Go-style packages with symlink-proof `internal/` enforcement (`KD5004`/`KD5005`), capability allowlists (`KD4202`), and `[workspace]` builds. Includes **`18` embedded `std.*` modules** (`collections`, `core`, `crypto`, `decimal`, `http`, `json`, `math`, `math3d`, `path`, `plan9`, `pqc`, `sci`, `sort`, `space`, `task`, `text`, `time`, `wire`) and **`7` embedded `x.*` modules** (`media`, `netplay`, `scene3d`, `slides`, `textlayout`, `turboquant`, `web`). For external packages, Kuda adopts Go-style versioned dependencies in `kuda.toml` (e.g. `shimu = "github.com/odvcencio/shimu@v0.6.0"`), `[replace]` / `$KUDA_REPLACE` local overrides, and smart private module handling (`private = true`, `[modules].private`, `$KUDA_PRIVATE` / `$GOPRIVATE`, SSH or ephemeral HTTPS bearer tokens, `0700` isolated `private/` storage under `$KUDA_MOD_CACHE`, fail-closed `KD5014`), fetched with [`scripts/kuda_get.kd`](scripts/kuda_get.kd) (see [`docs/PACKAGES_AND_STDLIB.md`](docs/PACKAGES_AND_STDLIB.md)).
- **Kuda Markup (`.kdm`, `kdm/`)**: Zero-VDOM, compile-time-safe UI markup with composable `.kdm`/`.kd` imports, typed prop checks (`KD6010`), scoped CSS, opt-in `@stream component` zero-alloc 2 KiB coalescing chunked SSR, `@embed_bytes` / `@embed_str`, OWASP/A11y checks (`KD6000`–`KD6010`), `0 B` client JS on static pages, freestanding WASM32 `@island` components, and formal verification (`@invariant`, `@eventually`, `@fair`, Tarjan-SCC liveness, TLA+/Lean 4 export, `.kdmproof.json`).
- **Concurrency, Safety, Verification & Supply Chain (`verify/`, `lint/`, `attest/`, `cellrun/`, `k8s/`)**: Default M:N work-stealing fibers (`--runtime=fibers`) with opt-in Linux `epoll` + `eventfd` netpoller, `par for` data-race freedom (`KD3007`), `@budget` resource caps (`KD3006`), deterministic simulation (`kuda test --sim`), Typed MIR UB interpreter (`kuda miri`), static constant-time verification (`KD4401`), loop-fusion verification (`verify/fusion.go`), `kuda.lock` capability-diff firewall (`kuda audit`), Ed25519/hybrid `.kdmod` archives (`kuda mod pack|verify`), `kuda k8s emit`, Tier-1 `cells v0.5.0` sandboxing (`kuda cell-run`), SLSA v1.0 / CycloneDX 1.5 attestation (`kuda verify-receipt`), and `155` documented `KDxxxx` diagnostics.
- **Self-Documenting CLI, LSP & MCP (`kudac/standalone/tools.kd`, `kudac/lsp.kd`, `kudac/mcp.kd`, `editors/`)**: Offline embedded `kuda idioms` ([`docs/IDIOMATIC_KUDA.md`](docs/IDIOMATIC_KUDA.md)), `kuda api` reference (including `api idioms`/`api style`), `kuda doc`, `kuda explain-error`, LSP 3.17 (`editors/{vscode,neovim,zed}`), and pure-Kuda MCP `2025-03-26` stdio server (`kuda_api` with `idioms`/`sugar`/`fmt`/`syntax`/`capabilities`/`errors`/`modules`, `kuda_fmt`, and diagnostics).

## Ecosystem

- **[Shimu](https://github.com/odvcencio/shimu)** — Full-stack web framework built on Kuda: HTTP/1.1, WebSocket, SSE, KDB, DeltaDB integration, and WebGPU Scene3D.
- **[DeltaDB](https://github.com/odvcencio/deltadb)** — ACID SQL, RESP3, and vector storage engine.

## Quickstart

From a Linux release archive ([`docs/NATIVE.md`](docs/NATIVE.md)), run directly with no Go or C toolchain installed:

```sh
sha256sum -c SHA256SUMS
./bin/kuda run --target=native examples/hello_cell.kd
./bin/kuda build --target=native --platform=all --attest -o apps/ examples/hello_cell.kd
./bin/kuda bootstrap --emit-kudac | ./bin/kuda build --target=native -o ./rebuilt-kudac -
cmp bin/kudac ./rebuilt-kudac
```

For the [standalone Linux compiler for amd64 and arm64](kudac/standalone/README.md), start
with a trusted Kuda ELF in `KUDA_BIN` and a fresh output name. Run these
commands from a source checkout. The first build supplies the current
runtime and grammar to the seed.

```sh
"$KUDA_BIN" build --bundle kudac/standalone/native.libs -o ./rebuilt-kuda kudac/standalone
KUDA_BIN="$PWD/rebuilt-kuda" ./rebuilt-kuda run build.kd -- build
./dist/kuda run examples/hello_cell.kd
./dist/kuda run examples/wc_script.kd -- README.md
```

The standalone driver runs all `v0.17.0` commands locally with zero Go required. Commands that existed only in the retired Go-based compiler (archived at git tag `bootstrap-go-archive`, last release `v0.15.1`) exit with status 2 and explain how to invoke the archived binary explicitly.

### Compile a shader and render a scene

Selena ships with Kuda. From the root of this checkout, choose fresh output
names and run these commands.

```sh
kuda check examples/selena/transport/path.sel
kuda build -o studio-shader examples/selena/transport/path.sel
kuda run examples/selena/limits -- porcelain.glb --preview --texture 512
kuda run examples/selena/transport -- render studio --draft --size 160 200 --samples 8
```

The first two commands check the [path tracer](examples/selena/transport/path.sel)
and write WGSL, Metal and a binding plan to `studio-shader/`. The third
exports the vessel as a [textured GLB](docs/SELENA_GLB.md). The last runs
the Kuda CPU renderer and saves `studio/image.png` and `studio/linear.exr`.
On Apple Silicon, replace `render` with `gpu` to run the [Selena compute
shader on Metal](docs/SELENA_TRANSPORT.md).

Use `kuda check examples/selena/graph/scene.sel` to check a
[pass graph](docs/SELENA_GRAPHS.md) with compute, an indirect mesh draw
and HDR post-processing. Use `import std.selena` to
[compile a shader in memory](docs/PACKAGES_AND_STDLIB.md#compile-a-shader-with-stdselena)
or [shape a subdivision surface](docs/SELENA_LIMITS.md). Run
`kuda api std.selena` for the offline reference.

## CLI Subcommands

Run `kuda help` for all flags. Flags are accepted before or after positional paths; guest arguments follow `--`.

```sh
kuda new my_app --template=cli                 # cli | cell | web | sci | scene3d (or --script)
kuda init --template=cli                       # initialize kuda.toml in current directory
kuda doctor [--json]                           # probe toolchains, cells, Vulkan, naga, node, stdlib, x
kuda api [topic|query] [--json]               # offline reference, e.g. kuda api std.selena
kuda doc [--format=md|mdpp|html|json] <path>   # GoDoc-style cross-file API docs
kuda build [--target=bin|native|gopkg|wasm32|js|ptx] [--platform=all] [--attest] -o out <path>
kuda build -o <new-directory> <file.sel>      # WGSL, Metal and shader bindings
kuda selena [--material <name>] [--compute] --wgsl|--metal <file.sel>
kuda selena --plan <file.sel>                 # shader reflection or a scheduled pass graph
kuda run [--target=bin|native] [--durable] [--no-cache] <file.kd|-|dir> [-- args...]
kuda eval -e [--uses /io/stdout:wo] '<expr>'   # cached capability-safe one-liner
kuda resume [--journal dir] [--inspect] <id>   # replay or inspect a durable run journal
kuda cell-run [--ro dir] [--rw dir] <program>  # run a sealed program inside a sandbox
kuda check [--json] [--no-cache] <file|dir>  # check a program or package
kuda check <file.sel>                         # check a shader without writing output
kuda lint [--strict] [--arch] [path...]        # KD7010-KD7014 + Watch-Out guards KD7001-KD7004
kuda lock [dir|kuda.toml]                      # generate deterministic kuda.lock
kuda audit [--strict] [dir]                    # capability-diff supply-chain firewall (KD4305/KD4306)
kuda mod <pack|verify> <dir|file.kdmod>        # Ed25519-signed build-script-free .kdmod archives
kuda k8s emit <file.kd|dir>                    # least-privilege Kubernetes/CellPool YAML manifests
kuda miri [--fn name] <file.kd>                # Typed MIR UB interpreter (KD8001/KD8002)
kuda fix [--json] <file.kd>                    # structured AutoFix suggestions
kuda test [--sim|--bench RE|--cover|--race]    # reverse-DAG tests, DST (KD8004), benchmarks
kuda pprof [--top|--web|--list RE] FILE        # inspect CPU/memory Kuda source profiles
kuda verify [--emit-tla dir] [--emit-lean dir] <file.kd|file.kdm>
kuda web-build [--verify|--scene3d] -o dir <file.kdm|file.kd>
kuda fmt [-w] [-l] [--check] [--stdout] [path|dir|./...|-]  # canonical formatter (defaults to . in-place)
kuda highlight [--html|--json] [file.kd|-]     # tree-sitter syntax highlighting
kuda md <render|fmt|lint|parse|check-examples> [file.md|-]
kuda explain [--line N] <file.kd>              # expand @derive, @wire, uses, sandbox policy
kuda explain-error [--all] <KDxxxx>            # diagnostic catalog docs & examples
kuda verify-receipt <artifact> <file.slsa.json> [--sbom file.cdx.json]
kuda bootstrap [--emit-kudac|--json]           # Stage-1->2->3 fixed-point bootstrap / emit kudac
kuda emit-c23-parser -o dir                    # Stage-2 C23 batch parser & CST parity
kuda lsp --root .                              # LSP 3.17 server (editors/{vscode,neovim,zed})
kuda mcp --workspace .                         # MCP 2025-03-26 stdio server (kuda_api sugar/fmt, kuda_fmt)
kuda acid <file.kd:line>                       # inferred signature, uses, digest, callers
```

## Repository Layout

- `kudac/standalone/` — Self-hosted zero-Go native compiler for `linux/amd64`, `linux/arm64`, and `darwin/arm64` (see [`kudac/standalone/README.md`](kudac/standalone/README.md)).
- `kudac/` — Pure-Kuda compiler library, direct native backend (`emit_native.kd`, `native_*.kd`), entity-native CRDT merge (`entity.kd`), and CLI (`cli_main.kd`, `doc`, `fmt`, `lint`, `verify`, `test_runner`, `lsp`, `mcp`, `pkg`).
- `build.kd`, `scripts/` — Pure-KudaScript task runner, policy check (`check_policy.kd`), release packagers, PTX generators, and native verification suites.
- `grammar/` — Canonical `GLR=0` grammar (`kuda.rules`, `kuda.gtsv3raw`, `kuda.bin`) and tree-sitter queries.
- `stdlib/`, `x/` — Embedded pure-Kuda standard and extended modules (`std.*` and `x.*`).
- `emit/` — Pure-Kuda native Linux runtime helper (`emit/native/linux.kd`).
- `kdm/`, `mcp/`, `editors/`, `slides/` — Markup assets, MCP metadata, editor integrations, and slides.
- `internal/`, `cmd/` — Remaining non-Go assets and scaffolding.
- `selfhost/`, `corpus/`, `bench/`, `examples/` — Stage-1/Stage-3 self-host archives (`selfhost/kudac_stage1_main.kd`, `selfhost/compiler.kd`), multi-language CST corpus, benchmarks, and examples.
- `docs/`: [SPEC](docs/SPEC.md), [IDIOMATIC_KUDA](docs/IDIOMATIC_KUDA.md), [NATIVE](docs/NATIVE.md), [PACKAGES_AND_STDLIB](docs/PACKAGES_AND_STDLIB.md), [ARCHITECTURE_INVARIANTS](docs/ARCHITECTURE_INVARIANTS.md), [MULTIPLATFORM_AND_CONCURRENCY](docs/MULTIPLATFORM_AND_CONCURRENCY.md), [KUDA_MARKUP](docs/KUDA_MARKUP.md), [TOOLING_AND_ENTERPRISE](docs/TOOLING_AND_ENTERPRISE.md), [PROFILING](docs/PROFILING.md), [VERIFICATION](docs/VERIFICATION.md), [SELF_HOSTING](docs/SELF_HOSTING.md), [GO_INTEROP](docs/GO_INTEROP.md), [CELLS_RUNTIME](docs/CELLS_RUNTIME.md), [WHY_KUDA](docs/WHY_KUDA.md).
- Governance: [AGENTS.md](AGENTS.md), [CLAUDE.md](CLAUDE.md), [CONTRIBUTING.md](CONTRIBUTING.md), [ROADMAP.md](ROADMAP.md), [BENCHMARKS.md](BENCHMARKS.md), [CHANGELOG.md](CHANGELOG.md), [SECURITY.md](SECURITY.md), [LICENSE](LICENSE).

## Standalone Install & Checks

Set `KUDA_BIN` to an absolute path to a trusted standalone compiler. From a clean Linux/amd64 checkout, run `"$KUDA_BIN" run build.kd -- release`. The two archives in `dist/standalone` contain the standalone `bin/kuda`, library sources, grammar, and runnable examples. [Release prerequisites and checks](docs/NATIVE.md#reproduce-a-linux-release) include running the ARM64 compiler under QEMU.

The retired Go-based compiler and its `go.mod` are archived at git tag `bootstrap-go-archive` (`v0.15.1`). In `v0.17.0`, all builds and checks run in pure Kuda:

```sh
KUDA_BIN=/path/to/kuda /path/to/kuda run scripts/check_policy.kd -- origin/main
KUDA_BIN=/path/to/kuda /path/to/kuda run build.kd -- build
```
