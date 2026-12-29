# Kuda (`δ&`) Public Roadmap

High-level milestone plan from `v0.5.0` through `v0.16.0` toward `v1.0.0`. For the canonical language specification, see [`docs/SPEC.md`](docs/SPEC.md); for shipped release details, see [`CHANGELOG.md`](CHANGELOG.md); for verified numbers, see [`BENCHMARKS.md`](BENCHMARKS.md).

## Milestones

| Version | Focus | Status |
| --- | --- | --- |
| `v0.5.0` | Zero-GC core, multi-platform backends, verified `.kdm`, 3D & scientific stacks, single-file self-hosting | Shipped |
| `v0.6.0` | Systems, safety, and verification (`traits`, `linear`, `T ! E`, `audit`, `.kdmod`, `miri`, `--sim`, `freestanding`, `netplay`, `media`, `collections`) | Shipped |
| `v0.7.0` | Stage-1 pure-Kuda `kudac` CLI (5-way parity), PQC/crypto/math3d stdlib, default-on safe MIR opt, soundness hardening | Shipped |
| `v0.8.0` | Swift/Go clean-break syntax, default M:N work-stealing fibers, `par for` + `guard` elision, Stage-2 fixed point, 3-way Zero-Go DDC, cached scripting, `k8s emit` | Shipped |
| `v0.9.0` | Semantic consistency & adoption: checker/build parity, target parity, everyday stdlib, composable `.kdm`, GoSX app, comparison corpus, native pure-Kuda CLI/LSP/MCP | Shipped |
| `v0.10.0` | Pure Go capitalization (zero `pub`), Swift `"""..."""`, grouped decls, flat Go-style packages + `internal/`, fiber `net.*`/durable `fs.*` (`epoll` netpoller in `v0.10.2`), `33/33` `kudac` parity, zero-Go tarball, 8-lang `96/96` corpus | Shipped |
| `v0.11.0` | `i128`/`u128`, `const` generics, portable SIMD `Vec<T, N>`, closures/iterators/tuples, rich error sets, disjoint borrows, typed `capability`/`Grant`, `@realtime`, `pprof`, zero-JS-file `emit/js`, PTX compute, `x.scene3d` | Shipped |
| `v0.12.0` | Spartan pure-Kuda pivot (~74k net Go lines cut), hard No-New-Go / zero-Makefile / zero-shell policy, `--target=bin` & `--target=native`, `kuda api` + cross-file `kuda doc`, `@mdpp`/`kuda md`, `@stream component`, `kudac` host absorption | Shipped |
| `v0.13.0` | Pure-Kuda tooling (`build.kd`, `scripts/*.kd`), `kudac/entity.kd` CRDT merge, Linux native host I/O + v0.11 features, Go-style + smart private module deps (`scripts/kuda_get.kd`, `[replace]`, `$KUDA_PRIVATE`), PTX attention/projection kernels, README + `docs/` sweep | Shipped |
| `v0.14.0` | `std/http` stdlib (17th `std.*` module), Go-style module-path imports (`[package].module`, `"std/..."`, `"github.com/..."`), grouped `kuda fmt` imports, C23 niche optional `??` & struct `*out = next` fixes, `kudac` `some(A.{...})` ASI & comment fmt parity | Shipped |
| `v0.15.0`–`v0.15.1` | Final Stage-0 Go baseline (archived at immutable tag `bootstrap-go-archive`) | Shipped (archived) |
| `v0.16.0` | Zero-Go pure-Kuda self-hosted standalone compiler (`kudac/standalone/`), Stage-2 == Stage-3 fixed point, zero `.go`/Makefiles/`.sh` | Shipped |
| `v0.17.0` | Post-`v0.16.0` frontier convergence (native `pprof`, `cell-run`, `libSystem` Darwin ABI, TLS client, imported-only `KD4202`, `PT_GNU_STACK`, soundness fixes) | In progress |
| `v1.0.0` | Stability guarantee — **held** until external users, battle-tested production workloads, and explicit maintainer sign-off | Gated |

## `v0.5.0` — Shipped Foundation

- `GLR=0` grammar (`grammar/kuda.bin`), `[CONST]T` arrays, inherent receiver methods (`&T` / `&mut T` / `T`), `alt timeout(dur)`, `@fsm`/`@transition`, `@grad` reverse-mode autodiff, `@wire` byte layouts, physical units, and Plan 9 `uses` capability rows.
- Pure Typed MIR optimizer (`ir/opt.go`), 6 native C23 targets (`ftlc`, `zig cc`, `clang`, `gcc`), 9 zero-C portable targets, dual-mode `CGO_ENABLED=0` `gopkg` AVX2, freestanding `wasm32+simd128`, and hardened ES2022 `Fid` bridges.
- Formally verified zero-VDOM `.kdm` markup, SLSA v1.0 / CycloneDX 1.5 attestations, LSP 3.17, MCP server, `kuda lint`, `[workspace]` + `kuda.lock`, and a single-file Stage-3 self-hosted compiler (`selfhost/compiler.kd`).

## `v0.6.0` — Shipped Systems, Safety & Verification

- **Proof-guided optimization (`--proof-opt`)**: Static contract/interval proofs feed directly into Typed MIR bounds-, div0-, and overflow-check elimination, stamped into `.kdreceipt.json`.
- **Supply-chain capability firewall (`kuda audit`, `kuda mod pack|verify`)**: `kuda.lock` v2 pins effective `uses`, `/unsafe:{raw,ffi,mmio,asm}`, `@budget`, and `@shareable` ceilings (`KD4305`/`KD4306`); Ed25519-signed build-script-free `.kdmod` archives reject `build.rs` and ambient init.
- **Stronger types without lifetimes**: Static `trait`s + bounded generics + coherent `@specialize`, `linear` types with deterministic idempotent LIFO `drop`, typestate `@fsm` handles, unboxed `T ! (A | B)` error unions with `?` widening, `@no_panic` proofs, `const` generics, dimensional `@unit` algebra, and `@wire @bits(N)` bitfields with synthesized `validate_view`.
- **Verification, debugging & repair**: Deterministic simulation testing (`kuda test --sim`, `kdv1_` replay tokens, `KD8004`), Typed MIR UB interpreter (`kuda miri`, `KD8001`/`KD8002`), cancellation-safe `alt` checks (`KD3105`), loop-fuel WCET bounds (`KD8005`/`KD8006`), and structured `kuda fix` AutoFix guidance.
- **Freestanding runtime, fibers, ABI, CAS & stdlib**: `--profile freestanding` zero-libc ELFs (`704 B` `ftlc` / `dt_needed=0`), uncolored budgeted M:N cooperative fibers (`10,000` fibers in `8,704 B` zero-alloc), sealed polyglot ABI headers (`--emit-abi=c,ts,py,lean`), function-level content-addressed caching (`pkg/cas.go`), and 3 new pure-Kuda modules (`collections`, `netplay`, `media`).

## `v0.7.0` — Shipped Stage-1 Pure-Kuda Compiler, PQC Stdlib & Soundness Hardening

- **Stage-1 Pure-Kuda Compiler (`kudac/`)**: Expanded to a standalone CLI (`selfhost/kudac_stage1_main.kd`, `emit_{c23,wasm32,abi,gopkg}.kd`) supporting `struct`s, `enum`/`@fsm`, guarded and or-pattern `match`, `for ..`/`..=`, `[N]T` arrays, `[]u8` slices, `len()`, LIFO `defer`, `const` folding, globals, O(F+L) local indexing, and `-2.23 MB` `.bss` compaction with 5-way parity.
- **Cryptography, Proofs & Local AI**: Added `std.crypto`, `std.math3d`, and `std.pqc` (`10/10` `@constant_time` core crypto funcs pass `KD4401`), crypto-agile `ed25519+wots-sha256` hybrid signatures (`pkg/hybrid_sig.go`), `@law` Lean 4 trait obligations + `@equiv_to` proof-carrying kernel verifier (`frontend/laws.go`), and `x.turboquant` vector packing.
- **Default-On Safe MIR Opt, Live `CheckElided` & Soundness**: Enabled safe `ir.OptimizeModule` + pre-/post-opt `KD4401` gating by default (`--no-mir-opt` opt-out), fail-closed `--proof-opt` & `--diff-opt`, live `CheckElided` bounds/div-zero elision in C23 and WASM32, tightened `KD7001`–`KD7004` guards, and `emit/gopkg` Plan 9 AVX2 fixes.

## `v0.8.0` — Shipped Swift/Go Syntax, Default M:N Fibers, Stage-2 Fixed Point & 3-Way Zero-Go DDC

- **Clean-Break Swift/Go Language**: `func`, unified `.` paths/calls, `let`/`var` auto-zero-initialization, Go-style ASI, `@soa struct` columns, `guard ... else` check elision, `for b in` / `for i, b in` / `par for`, `??`, `.Variant`, `"{expr}"` interpolation, `str`/`[]u8` dot methods, `func main() !`, and `KD2050` unused imports.
- **Default Zero-Alloc M:N Work-Stealing Fibers**: `--runtime=fibers` default (`--runtime=pthread` opt-in) with Chase-Lev work stealing (`10,000` fibers across `4/4` OS workers in `41,216 B`) and chunked `par for`.
- **Stage-2 Fixed Point & 3-Way Zero-Go DDC**: `kudac --unit` compiles core modules to a fixed point, pure-Kuda `kudac/{lint,fmt,verify}.kd`, and `bootstrap/ddc/` + `scripts/bootstrap_zero_go.kd` proving 9/9 bit-exact SHA-256 across `ftlc`, `gcc`, and `clang` with Go blocked on `PATH`.
- **Scripting & K8s**: `#!/usr/bin/env -S kuda run` cached scripting, capability-validated `kuda eval`/`-e`, `kuda new --script`, and `kuda k8s emit`.

## `v0.9.0` — Shipped Semantic Consistency & Adoption Release

- **Checker/build parity**: Eliminated 9 silent `ir.TyAny`/`Host*` fallbacks in `frontend/` and verified differential parity across valid and negative fixtures.
- **Cross-target behavioral parity**: Shipped `parity/target_parity_test.go` (`98/98` bit-exact across C23, WASM32, GoPkg, and Typed MIR interpreter).
- **Everyday stdlib & composable `.kdm`**: Added `std.text`, `std.json`, and `std.path`, typed `.kdm` prop checking (`KD6010`), scoped CSS merging, and `examples/kuda_board/`.
- **Corpus, ARM64 fibers & native toolchain**: Shipped `corpus/` multi-language CST parity, ARM64 BTI / Apple Silicon fiber audits, unified native `kudac` CLI, `kudac/{doc,test_runner}.kd`, and zero-alloc `kudac/lsp.kd` + `kudac/mcp.kd`.

## `v0.10.0`–`v0.10.2` — Shipped Pure Go Capitalization, Native `net`/`fs` & `epoll` Netpoller

- Removed `pub` completely in favor of Go capitalization (`unicode.IsUpper`), added Swift `"""..."""` dedented strings and grouped declarations.
- Flat Go-style packages with symlink-proof `internal/` enforcement (`KD5004`/`KD5005`).
- 22 capability-gated fiber-aware `net.*` TCP socket and durable `fs.*` primitives (`KD4201`, `KD7012`), upgraded in `v0.10.2` with a zero-alloc Linux `epoll` + `eventfd` netpoller.
- Exhaustive `.kdm` linker with typed Lean 4 axioms, `33/33` `kudac` CLI parity, deterministic zero-Go `stage0` tarball, and 8-language `96/96` CST corpus.

## `v0.11.0` — Shipped Language Power, Zero-JS-File Browser Runtime & PTX Compute

- Native `i128`/`u128` + `mul_hi`/`mul_wide`, `const` generics with arithmetic dimensions, portable SIMD `Vec<T, N>`/`Mask<N>`, zero-alloc closures/iterators/tuples, rich typed error sets with `errdefer` and `.context()`, disjoint mutable borrows, and typed Plan 9 `capability` interfaces + linear generational `Grant` handles.
- Full `@deterministic` zero-libm `stdlib/math.kd`, `@realtime` call-graph verification, `kuda test --bench` + `kuda pprof`, `verify/fusion.go` loop-fusion verifier, and strict pre-/post-opt interpreter parity.
- Clean `16` `stdlib/` + `7` `x/` module split, deleted all hand-written `.js` files from `emit/js/`, expanded CUDA PTX kernels (`emit/ptx`), and freestanding `x.scene3d`.

## `v0.12.0` — Shipped Spartan Pure-Kuda Pivot

- Cut ~74k net Go lines by retiring hosted DSL/server mirrors in favor of companion repos ([Shimu](https://github.com/odvcencio/shimu) for full-stack web/HTTP/WS/SSE/KDB/DeltaDB/WebGPU Scene3D and [DeltaDB](https://github.com/odvcencio/deltadb) for ACID SQL/RESP3/vector storage).
- Enforced hard No-New-Go, zero-Makefile, and zero-shell-script rules via `build.kd` and `scripts/check_policy.kd` (all repo automation in pure KudaScript).
- Added direct machine-code `--target=native` (`emit/native/` and `kudac/emit_native.kd`), renamed `--target=c23` to `--target=bin`, shipped `kuda api`, cross-file GoDoc `kuda doc`, `kuda highlight`, Markdown++ (`@mdpp`, `@mdpp_file`, `kuda md`), `proc.run` (`/proc:exec`), compile-time `log.*`, `@stream component` SSR, and `@embed_bytes`/`@embed_str`.
- Current grammar: `grammar/kuda.bin` (`32,572 B`, `1,343` states, `359` symbols, `0` external tokens, `glr_conflicts=0`) with `155` documented `KDxxxx` codes.

## `v0.13.0` — Shipped Pure-Kuda Tooling, Entity CRDT Merge & Go-Style Modules

- Zero Makefiles and zero shell scripts across the repository (`build.kd` and `scripts/*.kd` enforce the pure-Kuda policy).
- Go-style versioned module dependencies in `kuda.toml`, `[replace]` / `$KUDA_REPLACE`, smart private module resolution (`[modules].private`, `$KUDA_PRIVATE`, `$GOPRIVATE`), `0700` `private/` cache, and pure-Kuda `scripts/kuda_get.kd`.
- Pure-Kuda `kudac/entity.kd` entity-native CRDT merge (`entity list`, `entity diff`, `merge`, `merge-driver`), `kudac mll-dir`, Linux native ELF64 host I/O, triple-quoted strings, and all five v0.11 feature groups (`i128`/`u128`, tuples/errors, scalar SIMD, closures/iterators, `Grant` handles).
- Expanded pure-Kuda PTX generators (`scripts/ptx_*.kd`) for decode, prefill, batched KV rows, projection, and Q8 quantization, plus deterministic float remainders in `stdlib/sci.kd`.
- Complete `README.md`, root governance docs, and `docs/*.md` accuracy sweep (`#158`).

## `v0.16.0` — Shipped Zero-Go Self-Hosted Compiler

- Retired `*.go`, `go.mod`, `go.sum`, and Stage-0 release scripts from `main` (preserved at immutable tag `bootstrap-go-archive` / `v0.15.1`).
- Shipped the standalone pure-Kuda native compiler (`kudac/standalone/`) targeting `linux/amd64`, `linux/arm64`, and `darwin/arm64` with cryptographic `stage2 == stage3` fixed-point reproducibility.
- Automated builds, checks, packaging, and policy enforcement entirely in pure Kuda (`build.kd`, `scripts/*.kd`).

## `v0.17.0` — In Progress

- Native opt-in Go-style `pprof`, `cell-run` sandboxing, imported-only `KD4202` capability checks, default `ppoll` `net.read` wake-on-close fix, `libSystem` macOS ABI, pure-Kuda TLS client, and soundness hardening.

## `v1.0.0` — Held Stability Guarantee

- **`v1.0.0` is intentionally held** until Kuda has real external users, battle-tested production applications running reliably across target platforms, and explicit maintainer sign-off.
- Freeze the `v1.0` `docs/SPEC.md` language contract, `.kdreceipt.json` / `kuda.lock` schemas, and signed multi-platform releases once that bar is met.

## Guiding Principles

- **Zero ambient authority**: Every external effect is an explicit Plan 9 capability path in `uses`.
- **Deterministic memory without GC or lifetime annotations**: Value semantics, lexical arenas, second-class borrows, and `linear` handles.
- **Zero `node_modules` and zero CGo**: Lean, offline-verifiable toolchains and tiny freestanding artifacts.
- **One Typed MIR**: Consistency across native C23 (`bin`), direct machine code (`native`), portable targets, Go packages, `wasm32`, JS bridges, PTX, and formal verification.
