<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/kuda-m31-lockup-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/brand/kuda-m31-lockup-light.svg" />
    <img alt="Kuda — M31 Labs" src="assets/brand/kuda-m31-lockup-dark.svg" width="640" />
  </picture>
</p>

# Kuda (`δ&` — *Delta Andromedae*)

Kuda is a Plan 9-flavoured, zero-GC systems, web, 3D, scientific, and formal-verification language. Source files use the `.kd` extension, multi-file projects use `kuda.toml` (with content-addressed `.kuda/cache/`), and **one Typed MIR (`ir/`)** feeds five execution backends (plus CUDA PTX) and a **Stage-3 self-hosted compiler written in Kuda itself (`selfhost/compiler.kd`)**:

| Target | Package | Output |
| --- | --- | --- |
| `c23` | `emit/c23` | Portable GNU23 C across **`ftlc`, `zig cc`, `clang`, `gcc`** (`6` native targets: `linux`/`darwin`/`windows` × `amd64`/`arm64`), tiny static ELFs (`1,280 B` `hello_cell.kd`), opt-in zero-alloc Alef concurrency + lock-free atomics/cancel/deadline `alt`/`mmap_ro`/disk budget, and Tier-1 `cells` sandboxing (`cellrun/`). |
| `portable` | `emit/portable` | Zero-C `CGO_ENABLED=0` cross-platform builder (**`9/9` targets**: Linux, macOS, Windows, `freebsd/amd64`, `plan9/amd64`, `wasip1/wasm`, `~100 ms` each, byte-for-byte reproducible). |
| `gopkg` | `emit/gopkg` | `CGO_ENABLED=0` dual-mode Go package: `NOSPLIT` Plan 9 `.s` wrapping `ftlc -O3` AVX2 code for pure leaves + pure-Go MIR twin (including native goroutine/`sync.WaitGroup`/`select` Alef concurrency) for `-race` and universal cross-builds. |
| `wasm32` | `emit/wasm32` | Freestanding `wasm32` + `simd128` module with no WASI, TinyGo, or libc (`1,089 B` island, `1,212 B`–`2,261 B` Arbiter policies). |
| `js` | `emit/js` | Zero hand-written `.js` files — minified `@target(js)` MIR ES2022 split runtime: core `boot.js` (`8,161 B` raw / `3,787 B` gz-9) + lazy-loaded KGPU v2 `gpu.js` (`10,989 B` raw / `4,607 B` gz-9), Plan 9 `Fid` capability bridge (`/nav`, `/dom`, `/gpu`) with runtime sink guards and attenuation. |
| `ptx` | `emit/ptx` | CUDA PTX compute kernel emitter (`sm_90`/`sm_120`) for parallel loops, reductions, `bfloat16`, `argmax`, fast `exp2`/`exp`, and warp `top-k`. |

## Core Pillars

- **Language Primitives, Types Without Lifetimes & Packages (`grammar/`, `frontend/`, `ir/`, `verify/`, `emit/c23`, `pkg/`, `stdlib/`, `x/`)**: Strictly `GLR=0` grammar (`30,880 B`, `1,295` states, `350` symbols, `0` conflicts) with **clean-break Swift/Go syntax** (`func`, unified `.` paths & enums, pure Go capitalization visibility with uppercase exports & zero visibility keyword, Swift `"""..."""` multi-line dedented strings, Go grouped `import/const/var/let (...)`, `let`/`var` auto-zero-init with Go-style ASI newlines, `guard ... else`, `??`, `.Variant`, `@soa struct`, `for i, b in data`, `par for`, zero-alloc `"{expr}"` string interpolation, `str`/`[]u8` dot methods, `func main() !`, `#!/usr/bin/env -S kuda run` scripting, and `KD2050` unused-import hygiene), static **`trait`s + bounded generics + coherent `@specialize` + `@law` Lean 4 trait obligations + `@equiv_to` kernel equivalence verifier (`frontend/laws.go`)**, **`linear` resource handles with deterministic LIFO `drop`** (zero `'a` lifetimes), **unboxed `T ! (A | B)` error unions with `?` widening**, **`const` generics**, **`@unit` SI dimensional algebra**, **`@wire @bits(N)` bitfields** + `validate_view`, **`@step(hz, rollback)`**, **`[CONST]T` arrays**, **receiver methods** (`&T` / `&mut T` / `T`), **native `alt timeout(dur)`**, `@fsm`/`@transition` (`KD2701`–`KD2703`), `@grad` autodiff, `@requires`/`@ensures`, `cap` schemas, `vec4f`/`vec4i` SIMD, OS/FS/IO/clock/rand/str-slice, **default-on safe Typed MIR optimization (`--no-mir-opt` opt-out, `--opt-dce`, `--proof-opt`) with live `CheckElided` bounds/div-zero elision in C23 & WASM32**, **`--profile freestanding` zero-libc ELFs (`704 B` `ftlc`) + `--runtime=fibers` uncolored 10k-fiber scheduler (`8,704 B` zero-alloc)**, **polyglot ABI headers (`--emit-abi=c,ts,py,lean`)**, **`kuda.lock` v2 capability firewall (`kuda audit`, `KD4305`/`KD4306`) + Ed25519 and hybrid `ed25519+wots-sha256` `.kdmod` archives (`kuda mod pack|verify`, `pkg/hybrid_sig.go`)**, proof-aware function-level CAS (`pkg/cas.go`), `[workspace]` builds, flat Go-style packages (`internal/` `KD5004`, `KD5005`), and [16 core `std.*` modules and 7 application `x.*` modules](docs/PACKAGES_AND_STDLIB.md).
- **Eos-over-Kuda & TurboQuant (`dsl/eos/`, `std/turboquant/`, `x/turboquant.kd`)**: `19/19` real `.eos` corpus compiled from ONE `ir.Module` to **6 targets** (CUDA PTX `sm_90`/`sm_120`, Metal 4 MSL, Vulkan 1.3 SPIR-V `spirv-val`, WebGPU WGSL `naga` + Elio Gather, `ftlc -O3` `4,416 B` `zero_alloc`, `CGO_ENABLED=0` GoPkg AVX2 `613 ns` Q8 / `575 ns` Q4, `2,364 B` WASM32) with explicit `PlacementStrictDevice` vs `PlacementAllowHostFallback`, analytic `8/16/24 GiB` consumer-GPU KV budgets, VRAM proofs, `@grad` LoRA (`1.74e-11`), `13` CST-valid Lean 4 theorems, and `.mll.receipt.json`; first-class TurboQuant (`arXiv 2504.19874`) `1..8`-bit Lloyd-Max + FWHT + 1-bit QJL (`2.5-bit` `1.88x` lower RMSE, `KVCachePage` `7.31x` compression / `0.9959` cosine, `94.6 ns/op` `0` allocs) with zero-alloc **`22 B` `TQ\x00\x01` wire header** (`std/turboquant/wire_tq.go`).
- **Kuda Markup (`.kdm`, `kdm/`, `devserver/`)**: Sleek, zero-VDOM, compile-time-safe successor to JSX/TSX with file-based multi-route sites (`layout.kdm`, `index.kdm`, `products/[id].kdm`, `404.kdm`), progressive CSRF `@action` + `<Form>`, `<Slot />`, `<Link prefetch transition>`, `<CanvasBoard />`, `@if`/`@for key`/`@match`, typed `@click`/`@input`/`@submit`, hash-scoped `@layer` `<style>`, compile-time OWASP/A11y checks (`KD6000`–`KD6008`), `0 B` client JS/WASM on static pages (`4.839 ns/op`), and `866–1,297 B` freestanding WASM32 `@island` components hydrated by `kdm_hydrate.min.js` (`1,391 B` raw / `897 B` gz, zero `innerHTML`, `AuditJS` `0` findings) — **mathematically verifiable** via `@invariant`, `@eventually`, `@fair`, and `@requires`/`@ensures(old(...))` (reactive DAG `KD6007`, exhaustive BFS safety `KD6008`, Tarjan-SCC liveness, TLC-ready TLA+, CST-validated Lean 4, and `.kdmproof.json` bound to `sha384-` WASM SRI).
- **Concurrency, Atomics & Host Resource Budgets (`frontend/`, `verify/`, `emit/{c23,portable,gopkg}`)**: Compile-time `par` data-race freedom (`KD3007`), `@budget(arena, threads, disk_write)` (`KD3006` + fail-closed `err=28` `ENOSPC` disk-write cap), hardware lock-free `atomic.*`, `cancel.token()`, `alt` `timeout(dur)` (`15.09 ms`), zero-copy `fs.mmap_ro`/`munmap`, `os.cpu_count()`, `mem.rss_bytes()`, and static deadlock-freedom + call-graph peak arena/thread/leak verification (`verify/concurrency.go`).
- **Multi-Platform Builds & Multi-Arch Auditing (`emit/c23/cross.go`, `emit/portable/`, `attest/`)**: Two-tier builds — native C23 (`--platform=all`, 6 targets via `ftlc`/`zig cc`/`clang`/`gcc`) and zero-C `portable-go` (`--cc=portable`, 9 targets incl. `freebsd/amd64`, `plan9/amd64`, `wasip1/wasm`) — emitting `SHA256SUMS` + SLSA v1.0 / CycloneDX 1.5 verified by `AuditBinaryAuto` (ELF64, Mach-O 64, PE32+ DEP/ASLR, WASM32).
- **Self-Hosting (`selfhost/`, `kudac/`)**: `4,974`-LOC Kuda compiler written in Kuda (`selfhost/compiler.kd`) natively compiling `@fsm` enums, OS/FS/string CLI apps, `defer`, `arena`, units/`const` folding, and `@requires` guards — Stage-2 == Stage-3 cryptographic fixed point (`stage2.c == stage3.c` `308,458 B`, `stage2 == stage3` `140,096 B` static ELF, `82/82` zero-alloc), compiling a real `@fsm` + grep CLI to a `5,952 B` zero-alloc static ELF! Plus the modular **Stage-1 pure-Kuda compiler CLI in `kudac/`** (`gtsv3`, `ast`, `sema`, `ir`, `lower`, `pkg`, `emit_c23`, `emit_wasm32`, `emit_abi`, `emit_gopkg`, `main` — `213,440 B` CLI ELF with mandatory `kd_trap` safety guards, `152/152` zero-alloc, `133/133` pure passes zero ambient syscalls, `126/126` CST parity, O(F+L) local indexing, `-2.23 MB` `.bss` compaction, **5-way parity** `kudac->{c23,wasm32,gopkg} == go_kuda` plus `_Static_assert` C23 `.h`).
- **Standalone 3D Engine (`scene3d/`)**: Retained 3D scene engine with **zero `std/web` dependency** — renders directly on **native GPU** (`CGO_ENABLED=0` Vulkan 1.3 SPIR-V on Linux with zero browser/WebView, Apple Metal MSL on macOS) **and in the browser** (WebGPU WGSL / WebGL2 GLSL 300 es + Elio gather over freestanding `wasm32+simd128` Plan 9 `/gpu` streams).
- **Web, GPU HAL & Scientific/ML (`std/web`, `std/gfx3d`, `std/sci`)**: Zero-`node_modules` XSS-safe SSR + Signals + `@island` + `/webmcp.json`; Selena/Elio `std140`/`std430`/Metal shaders, 6-rule WebGL2 Gather, and `FrameGraph` buffer aliasing; zero-GC `ViewND` tensors, AVX2 `SGEMM`/`DGEMM`/`Q8_0`/FFT/Cholesky/`Philox4x32`, compile-time **`@grad` MIR reverse-mode autodiff** (`0` allocs, `< 1e-7` vs FD across `ftlc` and `wasm32`), and unified `/gpu` ML compute.
- **Arbiter-over-Kuda DSL (`dsl/arbiter/`)**: Compiles real `.arb` governance policies directly to Kuda `ir.Module` (`3.37 ns/op` `gopkg` AVX2, `7.68 ns/eval` native `2,688 B`, `1.2–2.3 KiB` `wasm32`, `256/256` bit-identical parity) with TLA+ quiescence & Lean 4 contradiction-freedom proofs — zero bespoke bytecode VM.
- **Enterprise Tooling, Verification, `kuda lint`, LSP 3.17 & MCP (`lint/`, `lsp/`, `editors/`, `mcp/`, `attest/`, `verify/`, `frontend/diag_catalog.go`)**: Deterministic simulation testing (`kuda test --sim`, `kdv1_` replay, `KD8004`), Typed MIR UB interpreter (`kuda miri`, `KD8001`/`KD8002`, fail-closed `MemStore`), static constant-time verifier (auto-gated in `build`/`run` and `kuda verify --constant-time`, interprocedural/global/memory `KD4401`), structured `kuda fix` AutoFix guidance, code-quality linter (`KD7010`–`KD7014`) + **4 mechanical Watch-Out guards (`KD7001`–`KD7004`, `kuda lint --arch`, `130+` files clean)**; LSP 3.17 server with Swift/Go `func`/`.`/`guard`/`??`/`.Variant`/`trait`/`impl`/`linear`/`T ! E`/`[CONST]T`/methods/`alt timeout`/`.kdm` proof hover + VS Code/Neovim/Zed configs; zero-dep MCP `2025-03-26` stdio server (**`22` tools** incl. `kuda_audit`, `kuda_miri`, `kuda_abi`, `kuda_fix`, `kuda_lint`, `kuda_kdm_verify`, `kuda_k8s_emit`, `kuda_eos_verify`, **`25` resources** including `16` `kuda://stdlib/*` and `7` `kuda://x/*`, `4` prompts); SLSA v1.0 + CycloneDX 1.5 + reproducible builds; **`155` `KDxxxx` diagnostic catalog** (incl. `KD2050` unused import) + `473k+` zero-crash native Go fuzz execs.
- **Enterprise Legacy Porting & Formal Verification (`std/decimal`, `legacy/`, `verify/`)**: Exact `Dec128`/IBM `COMP-3`/EBCDIC records, COBOL (`EVALUATE`, `PERFORM THRU/VARYING`, `OCCURS`, `ROUNDED ON SIZE ERROR`) & Fortran 90/95 (`MODULE`, assumed-shape slices, strided `DO`, `WHERE`) porting with `1,000+` differential oracle verification and Lean 4 monetary/bounds theorems sealed into `.port-receipt.json`; static interval/diff-logic discharger + TLA+ BFS/Tarjan-SCC + Lean 4 `.lean` export.

## Quickstart (Multi-Platform CLI + Concurrency + Full-Stack Live Web)

The [Linux distribution](docs/NATIVE.md) ships two static executables for
amd64 or arm64. Use `kuda` for full builds and `kudac` for the smaller
Kuda-written compiler. Rebuild `kudac` with the included CLI and no external
toolchain.

```sh
./bin/kuda run --target=native examples/hello_cell.kd
./bin/kuda build --target=native --platform=all --attest -o apps/ examples/hello_cell.kd
./bin/kuda bootstrap --emit-kudac | ./bin/kuda build --target=native -o ./rebuilt-kudac -
cmp bin/kudac ./rebuilt-kudac
```

Use the following commands for a source installation and the hosted targets.

```bash
go install github.com/odvcencio/kuda/cmd/kuda@latest

# Build & run a real zero-alloc grep CLI or shebang script written in pure Kuda
kuda build --no-cache examples/kdgrep -o kdgrep
./kdgrep "Checkout" examples/verified_checkout.kdm
kuda run examples/wc_script.kd examples/wc_script.kd    # #!/usr/bin/env -S kuda run + func main() !
kuda run --runtime=fibers examples/concurrent_pipeline.kd

# Cross-compile to 6 native platforms (ftlc + zig cc) with SHA256SUMS, SLSA v1.0 & CycloneDX SBOM
kuda build examples/kdgrep --platform=all --attest -o dist/kdgrep
# Or zero-C portable builds to 9 targets (incl. freebsd/amd64, plan9/amd64, wasip1/wasm)
kuda build examples/kdgrep --cc=portable --platform=darwin/arm64,plan9/amd64,wasip1/wasm -o dist/p

# Check, formally verify (deadlock-freedom + budgets + @fsm), and run lock-free concurrent Kuda
kuda verify examples/concurrent_pipeline.kd && kuda run examples/concurrent_pipeline.kd
kuda verify examples/fsm_tx.kd --mermaid-out dist/mmd && kuda run examples/fsm_tx.kd
kuda run examples/phase14_maturity.kd                  # [CONST]T, &T/&mut T methods, alt timeout(15ms)
kuda run examples/systems_showcase.kd                  # traits, linear LIFO drop, T!E, const generics, @bits, @step
kuda lint --arch . && kuda audit examples/kdgrep       # Watch-Out guards + capability-diff firewall

# Verify VRAM/Lean 4 proofs & 6-target compile an Eos inference pipeline (PTX/MSL/SPIR-V/WGSL/C23/GoPkg/WASM32)
kuda eos verify examples/score.eos --lean-out dist/score.lean
kuda eos compile examples/score.eos --out-dir dist/score_out

# Launch the zero-node_modules multi-route full-stack .kdm dev server (CSRF @action, SSE, Nonce CSP L3)
kuda dev examples/fullstack_kdm
```

## CLI Subcommands

[Run a benchmark and inspect a Kuda source profile](docs/PROFILING.md) with `kuda test --bench` and `kuda pprof`.

```bash
make build                                                   # builds dist/kuda (CGO_ENABLED=0)
./dist/kuda doctor                                           # probe go, ftlc, cells, Vulkan, naga, node, hypha, stdlib
./dist/kuda new my_app --template=web                        # scaffold verified .kdm web app (or cli|cell|sci|scene3d)
./dist/kuda init --template=cli                              # initialize kuda.toml in current directory
./dist/kuda check examples/kdgrep                            # check multi-file project (uses .kuda/cache/)
./dist/kuda run examples/workspace_demo                      # compile & execute multi-file project natively
./dist/kuda doc examples/workspace_demo/math.kd              # render Markdown or --format=json API docs
./dist/kuda cell-run examples/hello_cell.kd --cap9p --diff-opt
./dist/kuda scene-render --backend=vulkan -o dist/out.ppm    # direct CGO_ENABLED=0 native Vulkan 1.3 render
./dist/kuda run examples/primitives_showcase.kd             # @grad, contracts, rfork/p9, SIMD, units, ?T, arena
./dist/kuda check examples/app.kdm                           # .kdm zero-XSS, A11y & capability check (diags=0)
./dist/kuda fmt --check examples/app.kdm                     # canonical .kdm formatter check
./dist/kuda web-build examples/app.kdm -o dist/kdm_web       # 0 B client JS + 866 B Counter.wasm + CSP/SRI
./dist/kuda verify examples/verified_checkout.kdm            # DAG + BFS + Tarjan liveness + TLA+/Lean 4 + .kdmproof.json
./dist/kuda web-build examples/verified_checkout.kdm --verify -o dist/checkout_web
./dist/kuda dev examples/verified_checkout.kdm               # live SSE hot-reload dev server + KD6008 overlay
./dist/kuda serve examples/verified_checkout.kdm             # fail-closed production HTTP server
./dist/kuda web-build examples/web_3d_app.kd -o dist/web3d   # HTML + nav_loader + bridge + wasm + WGSL/GLSL/MSL
./dist/kuda build --target=gopkg -o dist/gopkg_kernel examples/gopkg_kernel.kd
./dist/kuda verify --emit-tla dist/tla --emit-lean dist/lean examples/verify_wal.kd
./dist/kuda arb verify policy.arb --emit-tla dist/tla --emit-lean dist/lean
./dist/kuda arb compile policy.arb --out-dir dist/arb
./dist/kuda bootstrap                                        # Stage-1->2->3 self-hosting fixed-point verification
./dist/kuda port cobol --verify ledger.cob -o dist/ledger
./dist/kuda build --target=c23 --attest -o dist/hello examples/hello_cell.kd
./dist/kuda verify-receipt dist/hello dist/hello.slsa.json --sbom dist/hello.cdx.json
./dist/kuda explain-error KD3001                             # or --all / --json
./dist/kuda lsp --root .                                     # LSP 3.17 server (editors/{vscode,neovim,zed})
./dist/kuda mcp --workspace .                                # zero-dep MCP 2025-03-26 stdio server
./dist/kuda emit-c23-parser -o dist/c23parser
./dist/kuda help
```

Flags are accepted before or after positional paths. Guest program arguments follow `--`.

## Layout

- `grammar/`: GLR=0 `grammargen` grammar, embedded `kuda.bin` (`24,885 B`, `1,084` states, `292` symbols), and queries.
- `ir/`, `frontend/`, `pkg/`, `stdlib/`, `x/`: frozen Typed MIR, parser/checker/generics/`@derive`/lowering, flat Go-style packages + `kuda.toml` + `.kuda/cache/` + hybrid `ed25519+wots-sha256` signatures, and 16 embedded `std.*` modules plus 7 `x.*` modules.
- `emit/{c23,gopkg,wasm32,js,portable,c23parser}`, `cellrun/`, `selfhost/`, `kudac/`: 4 primary backends + zero-C 9-target portable builder, Stage-2 C23 batch parser, Tier-1 `cells` runner, Stage-3 self-hosted compiler, and Stage-1 pure-Kuda compiler CLI (`emit_{c23,wasm32,abi,gopkg}.kd`, `main.kd`).
- `scene3d/`, `kdm/`, `devserver/`, `std/{web,gfx3d,decimal,sci}/`, `dsl/arbiter/`, `legacy/`, `verify/`, `check/`, `lsp/`, `mcp/`, `attest/`, `editors/`, `bench/scene3d/`, `cmd/kuda/`.
- `docs/`: [SPEC](docs/SPEC.md), [ARCHITECTURE_INVARIANTS](docs/ARCHITECTURE_INVARIANTS.md), [MULTIPLATFORM_AND_CONCURRENCY](docs/MULTIPLATFORM_AND_CONCURRENCY.md), [EOS_AND_TURBOQUANT](docs/EOS_AND_TURBOQUANT.md), [KUDA_MARKUP](docs/KUDA_MARKUP.md), [TOOLING_AND_ENTERPRISE](docs/TOOLING_AND_ENTERPRISE.md), [WHY_KUDA](docs/WHY_KUDA.md), [WEB_AND_GFX3D](docs/WEB_AND_GFX3D.md), [GO_INTEROP](docs/GO_INTEROP.md), [GOSX_MIGRATION](docs/GOSX_MIGRATION.md), [CELLS_RUNTIME](docs/CELLS_RUNTIME.md), [VERIFICATION](docs/VERIFICATION.md), [SELF_HOSTING](docs/SELF_HOSTING.md), [ARBITER_DSL](docs/ARBITER_DSL.md), [PACKAGES_AND_STDLIB](docs/PACKAGES_AND_STDLIB.md).
- Governance: [AGENTS.md](AGENTS.md), [ROADMAP.md](ROADMAP.md), [LICENSE](LICENSE), [SECURITY.md](SECURITY.md), [CONTRIBUTING.md](CONTRIBUTING.md), [CHANGELOG.md](CHANGELOG.md).

## Standalone Install

Run `make release` from a clean Linux checkout to package the compiler,
Kuda libraries and runnable examples. See [direct native builds](docs/NATIVE.md)
for platform support, verification and current language coverage.

Zero `replace` directives — both `github.com/odvcencio/gotreesitter v1.0.0-rc.4` and `github.com/odvcencio/cells v0.5.0` resolve directly from GitHub:

```bash
go install github.com/odvcencio/kuda/cmd/kuda@latest
```

Optional corpus tests in `dsl/arbiter` look for `ARBITER_DIR` or `../arbiter`.

## Checks

```bash
GOWORK=off go vet ./...
GOWORK=off go test -race ./... -count=1
```
