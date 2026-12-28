<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/kuda-m31-lockup-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/brand/kuda-m31-lockup-light.svg" />
    <img alt="Kuda — M31 Labs" src="assets/brand/kuda-m31-lockup-dark.svg" width="640" />
  </picture>
</p>

# Kuda (`δ&` — *Delta Andromedae*)

Kuda is a Plan 9-flavoured, zero-GC systems language with explicit capabilities, deterministic memory, formal verification, and direct native compilation. Source files use `.kd` (and `.kdm` for zero-VDOM markup), projects use `kuda.toml`, and **one Typed MIR (`ir/`)** drives every execution backend alongside a **pure-Kuda compiler and native toolchain in `kudac/`**.

> **Docs, live playground & WebGPU Scene3D:** **[kuda.m31labs.dev](https://kuda.m31labs.dev)** (built in pure Kuda + Shimu — source in [`site/`](site/)).
>
> Companion stack: for full-stack web apps, HTTP/WebSocket/SSE servers, KDB, DeltaDB integration, and WebGPU Scene3D, see **[Shimu](https://github.com/odvcencio/shimu)** ([shimu.m31labs.dev](https://shimu.m31labs.dev)). For ACID SQL, RESP3, and vector storage, see **[DeltaDB](https://github.com/odvcencio/deltadb)**.

## One Typed MIR, Six Backends

| Target | Package | Output |
| --- | --- | --- |
| `bin` | `emit/c23` | Portable GNU23 C across **`ftlc`, `zig cc`, `clang`, `gcc`** (Linux, macOS, Windows × `amd64`/`arm64`). Tiny static ELFs (`1,280 B` `hello_cell.kd`), `--profile freestanding` zero-libc ELFs (`704 B` `ftlc`), default zero-alloc M:N work-stealing fibers (`--runtime=fibers`, Linux `epoll` + `eventfd` netpoller), and Tier-1 `cells` sandboxing (`cellrun/`). |
| `native` | `emit/native` | Direct in-memory machine code emitter — **zero Go, C, assembler, linker, or SDK required**. Emits ELF64 (Linux, FreeBSD), Mach-O 64 (macOS, ad-hoc signed), and PE32+ console (Windows) for `amd64` and `arm64`, audited before saving or running. |
| `gopkg` | `emit/gopkg` | `CGO_ENABLED=0` dual-mode Go package: `NOSPLIT` Plan 9 `.s` wrapping AVX2 native leaves plus a pure-Go MIR twin (including goroutine/`sync.WaitGroup`/`select` concurrency) for `-race` and universal cross-builds. |
| `wasm32` | `emit/wasm32` | Freestanding `wasm32` + `simd128` module with no WASI, TinyGo, or libc required. |
| `js` | `emit/js` | Zero hand-written `.js` files — minified `@target(js)` MIR ES2022 runtime (`boot.js` + lazy-loaded KGPU v2 `gpu.js`) with Plan 9 `Fid` capability bridges (`/nav`, `/dom`, `/gpu`), sink guards, and attenuation. |
| `ptx` | `emit/ptx` | CUDA PTX compute kernel emitter (`--march=sm_80` / `sm_90` / `sm_120`) for parallel loops, reductions, `bfloat16`, `argmax`, fast `exp2`/`exp`, and warp `top-k`. |

For zero-C Go-only cross-builds, `kuda build --cc=portable` (`emit/portable`) also targets 9 OS/arch pairs including `freebsd/amd64`, `plan9/amd64`, and `wasip1/wasm`.

## Architecture & Highlights

- **Clean-Break Swift/Go Syntax & Types Without Lifetimes (`grammar/`, `frontend/`, `ir/`)**: Strictly `GLR=0` grammar (`grammar/kuda.bin`: `32,572 B`, `1,343` states, `359` symbols, `0` external tokens, `glr_conflicts=0`). Features `func`, Go capitalization exports (no visibility keyword), Swift `"""..."""` dedented multiline strings, grouped `import`/`const`/`var`/`let (...)`, Go-style ASI, `guard ... else`, `errdefer`, `??`, `.Variant`, `@soa struct`, `for i, b in data`, `par for`, zero-alloc `"{expr}"` interpolation, `i128`/`u128` + `mul_hi`/`mul_wide`, `const` generics with arithmetic array dimensions, portable SIMD `Vec<T, N>`/`Mask<N>`, zero-alloc closures, fused iterators, tuple destructuring, static `trait`s + `@law` / `@equiv_to`, `linear` handles with LIFO `drop`, typed `T ! E` error unions, `@unit` dimensional algebra, `@wire @bits(N)` bitfields, `@fsm`/`@transition`, `@grad` autodiff, `@realtime` call-graph verification, and typed Plan 9 `capability` interfaces with linear generational `Grant` handles.
- **Pure-Kuda Compiler, Direct Native & Entity-Native CRDT Merge (`kudac/`, `selfhost/`)**: `24` pure-Kuda units (`24,401` LOC) in `kudac/` provide a self-hosting compiler and native CLI (`doc`, `fmt`, `lint`, `verify`, `test_runner`, `lsp`, `mcp`, `pkg`, `mll-dir`), direct machine-code emission (`emit_native.kd`, `native_{image,machine,number}.kd` supporting Linux ELF64 host I/O and v0.11 native features including wide integers, tuples, typed errors, SIMD, closures, iterators, and grants), and **entity-native CRDT merge** (`kudac/entity.kd`: `entity list`, `entity diff`, `merge`, `merge-driver` with `--allow-cap-widening`). Alongside it, `selfhost/compiler.kd` (`4,997` LOC) demonstrates Stage-2 == Stage-3 cryptographic fixed-point self-hosting.
- **Pure-Kuda Repo Tooling (`build.kd`, `scripts/*.kd`)**: Zero Makefiles and zero shell scripts anywhere in the repository. Task running (`build.kd`), policy gating (`scripts/check_policy.kd`), zero-Go DDC bootstrapping (`scripts/bootstrap_zero_go.kd`), release packaging (`scripts/release_native.kd`, `scripts/release_zero_go_tarball.kd`), PTX generators, and native verification suites are all written in pure KudaScript. New Go code is frozen (zero new `.go` files, `go_added <= go_deleted`; see [`AGENTS.md`](AGENTS.md)).
- **Packages, Embedded Libraries & Go-Style / Smart Private Dependencies (`pkg/`, `stdlib/`, `x/`)**: Flat Go-style packages with symlink-proof `internal/` enforcement (`KD5004`/`KD5005`), content-addressed `.kuda/cache/`, capability allowlists (`KD4202`), and `[workspace]` builds. Includes **`17` embedded `std.*` modules** (`collections`, `core`, `crypto`, `decimal`, `http`, `json`, `math`, `math3d`, `path`, `plan9`, `pqc`, `sci`, `sort`, `task`, `text`, `time`, `wire`) and **`7` embedded `x.*` modules** (`media`, `netplay`, `scene3d`, `slides`, `textlayout`, `turboquant`, `web`). For external packages, Kuda adopts Go-style versioned dependencies in `kuda.toml` (e.g. `shimu = "github.com/odvcencio/shimu@v0.4.0"`), `[replace]` / `$KUDA_REPLACE` local overrides, and smart private module handling (`private = true`, `[modules].private`, `$KUDA_PRIVATE` / `$GOPRIVATE`, SSH or ephemeral HTTPS bearer tokens, `0700` isolated `private/` storage under `$KUDA_MOD_CACHE`, fail-closed `KD5014`), fetched with [`scripts/kuda_get.kd`](scripts/kuda_get.kd) (see [`docs/PACKAGES_AND_STDLIB.md`](docs/PACKAGES_AND_STDLIB.md)).
- **Kuda Markup (`.kdm`, `kdm/`)**: Zero-VDOM, compile-time-safe UI markup with composable `.kdm`/`.kd` imports, typed prop checks (`KD6010`), scoped CSS, opt-in `@stream component` zero-alloc 2 KiB coalescing chunked SSR, `@embed_bytes` / `@embed_str`, OWASP/A11y checks (`KD6000`–`KD6010`), `0 B` client JS on static pages, freestanding WASM32 `@island` components, and formal verification (`@invariant`, `@eventually`, `@fair`, Tarjan-SCC liveness, TLA+/Lean 4 export, `.kdmproof.json`).
- **Concurrency, Safety, Verification & Supply Chain (`verify/`, `lint/`, `attest/`, `cellrun/`, `k8s/`)**: Default M:N work-stealing fibers (`--runtime=fibers`) with opt-in Linux `epoll` + `eventfd` netpoller, `par for` data-race freedom (`KD3007`), `@budget` resource caps (`KD3006`), deterministic simulation (`kuda test --sim`), Typed MIR UB interpreter (`kuda miri`), static constant-time verification (`KD4401`), loop-fusion verification (`verify/fusion.go`), `kuda.lock` capability-diff firewall (`kuda audit`), Ed25519/hybrid `.kdmod` archives (`kuda mod pack|verify`), `kuda k8s emit`, Tier-1 `cells v0.5.0` sandboxing (`kuda cell-run`), SLSA v1.0 / CycloneDX 1.5 attestation (`kuda verify-receipt`), and `155` documented `KDxxxx` diagnostics.
- **API Docs, Markdown++, Profiling, LSP & MCP (`internal/apidoc`, `internal/mdppdoc`, `lsp/`, `mcp/`, `editors/`)**: Offline embedded `kuda api` reference, GoDoc-style cross-file `kuda doc` (`--short`, `[Symbol]` links), `kuda highlight` tree-sitter HTML/JSON spans, first-class Markdown++ (`@mdpp`, `@mdpp_file`, `kuda md`), `kuda test --bench` + `kuda pprof`, `kuda lint` (`KD7001`–`KD7014`), `kuda fix`, LSP 3.17 (`editors/{vscode,neovim,zed}`), and zero-dependency MCP `2025-03-26` stdio server (`21` tools, `26` resources, `3` prompts).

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

The standalone driver runs supported commands locally. Unsupported
commands return an error. The wider CLI described below still needs
the legacy toolchain (Go `1.26.11+`).

```sh
go install github.com/odvcencio/kuda/cmd/kuda@latest
kuda doctor
kuda api std.collections
kuda doc examples/workspace_demo
kuda verify examples/concurrent_pipeline.kd
kuda lint --arch . && kuda audit examples/kdgrep

# Pure-Kuda native compiler tools (MLL inspection & entity-native CRDT merge)
./bin/kudac mll-dir < model.mll
./bin/kudac entity list examples/hello_cell.kd
./bin/kudac merge --base base.kd ours.kd theirs.kd -o merged.kd
```

## CLI Subcommands

Run `kuda help` for all flags. Flags are accepted before or after positional paths; guest arguments follow `--`.

```sh
kuda new my_app --template=cli                 # cli | cell | web | sci | scene3d (or --script)
kuda init --template=cli                       # initialize kuda.toml in current directory
kuda doctor [--json]                           # probe toolchains, cells, Vulkan, naga, node, stdlib, x
kuda api [topic|std.mod|x.mod|search <q>]      # offline embedded API & language reference
kuda doc [--format=md|mdpp|html|json] <path>   # GoDoc-style cross-file API docs
kuda build [--target=bin|native|gopkg|wasm32|js|ptx] [--platform=all] [--attest] -o out <path>
kuda run [--target=bin|native] [--durable] [--no-cache] <file.kd|-|dir> [-- args...]
kuda eval -e [--uses /io/stdout:wo] '<expr>'   # cached capability-safe one-liner
kuda resume [--journal dir] [--inspect] <id>   # replay or inspect a durable run journal
kuda cell-run <file.kd>                        # run inside Tier-1 cells sandbox
kuda check [--locked] [--opt] <file|dir>       # incremental check for .kd, .kdm, or [workspace]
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

- `kudac/` — Pure-Kuda self-hosted compiler, direct native backend (`emit_native.kd`, `native_*.kd`), entity-native CRDT merge (`entity.kd`), and native CLI (`doc`, `fmt`, `lint`, `verify`, `test_runner`, `lsp`, `mcp`, `pkg`).
- `build.kd`, `scripts/` — Pure-KudaScript task runner, policy check (`check_policy.kd`), zero-Go bootstrap/DDC, release packagers, PTX generators, and native verification suites.
- `grammar/` — Canonical `GLR=0` `grammargen` grammar, embedded `kuda.bin` (`32,572 B`, `1,343` states, `359` symbols), and tree-sitter queries.
- `ir/`, `frontend/`, `pkg/`, `stdlib/`, `x/` — Frozen Stage-0 Typed MIR, parser/checker/lowering, `kuda.toml` + `.kuda/cache/` + `kuda.lock`, `16` embedded `std.*` modules, and `7` embedded `x.*` modules.
- `emit/` — Backends: `c23/`, `native/`, `portable/`, `gopkg/`, `wasm32/`, `js/`, `ptx/`, `abi/`, `c23parser/`.
- `kdm/`, `verify/`, `lint/`, `check/`, `attest/`, `cellrun/`, `k8s/`, `lsp/`, `mcp/`, `editors/`, `slides/` — Markup compiler & verifier, formal verification, architectural guards, attestation, sandboxing, K8s manifests, editor/agent tooling.
- `internal/` — Internal runtime/doc support (`apidoc/`, `embedded/`, `mathcall/`, `mdppdoc/`, `measure/`, `taskwire/`).
- `selfhost/`, `bootstrap/`, `corpus/`, `parity/`, `bench/`, `examples/`, `cmd/kuda/` — Stage-3 self-host compiler, DDC helpers, multi-language CST corpus, cross-target parity tests, benchmarks, examples, and Stage-0 CLI.
- `docs/`: [SPEC](docs/SPEC.md), [NATIVE](docs/NATIVE.md), [PACKAGES_AND_STDLIB](docs/PACKAGES_AND_STDLIB.md), [ARCHITECTURE_INVARIANTS](docs/ARCHITECTURE_INVARIANTS.md), [MULTIPLATFORM_AND_CONCURRENCY](docs/MULTIPLATFORM_AND_CONCURRENCY.md), [KUDA_MARKUP](docs/KUDA_MARKUP.md), [TOOLING_AND_ENTERPRISE](docs/TOOLING_AND_ENTERPRISE.md), [PROFILING](docs/PROFILING.md), [VERIFICATION](docs/VERIFICATION.md), [SELF_HOSTING](docs/SELF_HOSTING.md), [GO_INTEROP](docs/GO_INTEROP.md), [CELLS_RUNTIME](docs/CELLS_RUNTIME.md), [WHY_KUDA](docs/WHY_KUDA.md).
- Governance: [AGENTS.md](AGENTS.md), [CLAUDE.md](CLAUDE.md), [CONTRIBUTING.md](CONTRIBUTING.md), [ROADMAP.md](ROADMAP.md), [BENCHMARKS.md](BENCHMARKS.md), [CHANGELOG.md](CHANGELOG.md), [SECURITY.md](SECURITY.md), [LICENSE](LICENSE).

## Standalone Install & Checks

Set `KUDA_BIN` to an absolute path to a trusted standalone compiler. From a clean Linux/amd64 checkout, run `"$KUDA_BIN" run build.kd -- release`. The two archives in `dist/standalone` contain the standalone `bin/kuda`, library sources, grammar, and runnable examples. [Release prerequisites and checks](docs/NATIVE.md#reproduce-a-linux-release) include running the ARM64 compiler under QEMU.

Zero `replace` directives in `go.mod` — dependencies (`github.com/odvcencio/gotreesitter v1.0.0-rc.4`, `github.com/odvcencio/cells v0.5.0`, `m31labs.dev/mdpp v0.6.3`) resolve directly from their published versions.

```sh
kuda run scripts/check_policy.kd -- origin/main
kuda run build.kd -- vet
kuda run build.kd -- test-race
```
