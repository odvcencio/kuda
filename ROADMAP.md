# Kuda (`δ&`) Public Roadmap

High-level milestone plan from `v0.5.0` through `v0.10.0+` toward `v1.0.0`. For the canonical language specification, see [`docs/SPEC.md`](docs/SPEC.md); for shipped release details, see [`CHANGELOG.md`](CHANGELOG.md); for verified numbers, see [`BENCHMARKS.md`](BENCHMARKS.md).

## Milestones

| Version | Focus | Status |
| --- | --- | --- |
| `v0.5.0` | Zero-GC core, multi-platform backends, verified `.kdm`, `scene3d`, Eos & TurboQuant, single-file self-hosting | Shipped |
| `v0.6.0` | Systems, safety, and verification (`traits`, `linear`, `T ! E`, `audit`, `.kdmod`, `miri`, `--sim`, `freestanding`, `netplay`, `media`, `collections`) | Shipped |
| `v0.7.0` | Stage-1 pure-Kuda `kudac` CLI (5-way parity), PQC/crypto/math3d stdlib (`14/14`), default-on safe MIR opt, soundness hardening | Shipped |
| `v0.8.0` | Swift/Go clean-break syntax, default M:N work-stealing fibers, `par for` + `guard` elision, Stage-2 fixed point, 3-way Zero-Go DDC, cached scripting, `k8s emit`, `vmbridge` | Shipped |
| `v0.9.0` | Semantic consistency & adoption: checker/build parity, target parity, everyday stdlib, composable `.kdm`, GoSX app, comparison corpus, native pure-Kuda CLI/LSP/MCP | Shipped |
| `v0.10.0` | Pure Go capitalization (zero `pub`), Swift `"""..."""`, grouped decls, flat Go-style packages + `internal/`, fiber `net.*`/durable `fs.*`, `33/33` `kudac` parity, zero-Go tarball, 8-lang `96/96` corpus | Shipped |
| `v0.11.0+` | Durable execution over capability boundaries, structured `par fold`, `@wire` attenuated task closures, and remaining native subcommands/installers | Planned |
| `v1.0.0` | Stability guarantee — **held** until external users, battle-tested production workloads, and explicit maintainer sign-off | Gated |

## `v0.5.0` — Shipped Foundation

- `GLR=0` grammar (`grammar/kuda.bin`), `[CONST]T` arrays, inherent receiver methods (`&T` / `&mut T` / `T`), `alt timeout(dur)`, `@fsm`/`@transition`, `@grad` reverse-mode autodiff, `@wire` byte layouts, physical units, and Plan 9 `uses` capability rows.
- Pure Typed MIR optimizer (`ir/opt.go`), 6 native C23 targets (`ftlc`, `zig cc`, `clang`, `gcc`), 9 zero-C portable targets, dual-mode `CGO_ENABLED=0` `gopkg` AVX2, freestanding `wasm32+simd128`, and hardened ES2022 `Fid` bridges.
- Formally verified zero-VDOM `.kdm` markup, multi-route `dev`/`serve`, standalone `scene3d` (Vulkan 1.3 / Metal / WebGPU), Eos-over-Kuda (6 targets) + TurboQuant, Arbiter DSL, SLSA v1.0 / CycloneDX 1.5 attestations, LSP 3.17, MCP server, `kuda lint`, `[workspace]` + `kuda.lock`, and a single-file Stage-3 self-hosted compiler (`selfhost/compiler.kd`).

## `v0.6.0` — Shipped Systems, Safety & Verification

- **Proof-guided optimization (`--proof-opt`)**: Static contract/interval proofs feed directly into Typed MIR bounds-, div0-, and overflow-check elimination, stamped into `.kdreceipt.json`.
- **Supply-chain capability firewall (`kuda audit`, `kuda mod pack|verify`)**: `kuda.lock` v2 pins effective `uses`, `/unsafe:{raw,ffi,mmio,asm}`, `@budget`, and `@shareable` ceilings (`KD4305`/`KD4306`); Ed25519-signed build-script-free `.kdmod` archives reject `build.rs` and ambient init.
- **Stronger types without lifetimes**: Static `trait`s + bounded generics + coherent `@specialize`, `linear` types with deterministic idempotent LIFO `drop`, typestate `@fsm` handles, unboxed `T ! (A | B)` error unions with `?` widening, `@no_panic` proofs, `const` generics, dimensional `@unit` algebra, and `@wire @bits(N)` bitfields with synthesized `validate_view`.
- **Verification, debugging & repair**: Deterministic simulation testing (`kuda test --sim`, `kdv1_` replay tokens, `KD8004`), Typed MIR UB interpreter (`kuda miri`, `KD8001`/`KD8002`), cancellation-safe `alt` checks (`KD3105`), loop-fuel WCET bounds (`KD8005`/`KD8006`), and structured `kuda fix` AutoFix guidance.
- **Freestanding runtime, fibers, ABI, CAS & stdlib**: `--profile freestanding` zero-libc ELFs (`704 B` `ftlc` / `dt_needed=0`), uncolored budgeted M:N cooperative fibers (`10,000` fibers in `8,704 B` zero-alloc), sealed polyglot ABI headers (`--emit-abi=c,ts,py,lean`), function-level content-addressed caching (`pkg/cas.go`), and 3 new pure-Kuda stdlib modules (`collections`, `netplay` + WebRTC bridge, `media` + WebCodecs bridge) — **`11` embedded stdlib modules**, **`98/98` diagnostic docs**, **`21` MCP tools**.

## `v0.7.0` — Shipped Stage-1 Pure-Kuda Compiler, PQC Stdlib & Soundness Hardening

- **Stage-1 Pure-Kuda Compiler (`kudac/`)**: Expanded from initial 7-module pipeline to a standalone CLI (`kudac/main.kd`, `emit_{c23,wasm32,abi,gopkg}.kd`) supporting `struct`s, `enum`/`@fsm`, guarded and or-pattern `match`, `for ..`/`..=`, `[N]T` arrays, `[]u8` slices, `len()`, LIFO `defer`, `const` folding, globals, O(F+L) local indexing, and `-2.23 MB` `.bss` compaction (`15.64 MB -> 13.41 MB`) with 5-way parity (`kudac->{c23,wasm32,gopkg} == go_kuda` plus `_Static_assert` C23 `.h`), `152/152` zero-alloc, and `133/133` pure passes zero ambient syscalls.
- **Cryptography, Proofs & Local AI**: Added `std::crypto`, `std::math3d`, and `std::pqc` (`14/14` stdlib; `10/10` `@constant_time` core crypto funcs pass `KD4401`), crypto-agile `ed25519+wots-sha256` hybrid signatures (`pkg/hybrid_sig.go`), `@law` Lean 4 trait obligations + `@equiv_to` proof-carrying kernel verifier (`frontend/laws.go`), `PlacementStrictDevice` + `8/16/24 GiB` consumer-GPU KV budgets (`dsl/eos/`), `22 B` `TQ\x00\x01` wire header (`std/turboquant/wire_tq.go`), and 60-frame bit-exact Q16.16 3D rollback (`examples/studio_3d_netplay.kd`).
- **Default-On Safe MIR Opt, Live `CheckElided` & Full-Stack Soundness**: Enabled safe `ir.OptimizeModule` + pre-/post-opt `KD4401` gating by default in `kuda build`/`run` (`--no-mir-opt` opt-out), fail-closed `--proof-opt` & `--diff-opt`, live `CheckElided` bounds/div-zero elision in C23 and WASM32, arena underflow/swap/mul-UB/error-tag fixes, frontend deref/escape/guard/linear/budget fixes, interprocedural constant-time & fail-closed MIRI/receipt checks, single-pass lockfile + proof-aware CAS keys, tightened `KD7001`–`KD7004` guards (`130` files clean), and `emit/gopkg` Plan 9 AVX2 fixes (31 kernels on real 2,315-LOC projects).

## `v0.8.0` — Shipped Swift/Go Syntax, Default M:N Fibers, Stage-2 Fixed Point & 3-Way Zero-Go DDC

- **Clean-Break Swift/Go Language**: `func`, unified `.` paths/calls, `let`/`var` auto-zero-initialization, Go-style ASI (1-to-1 diagnostic lines), `@soa struct` columns, `guard ... else` automatic proof-guided check elision (`-64 B` C23 / `-24 B` WASM32), `for b in` / `for i, b in` / inferred `for i in 0..n` / `par for`, `??`, `.Variant`, `"{expr}"` interpolation, `str`/`[]u8` dot methods, `func main() !`, and `KD2050` unused imports (`100/100` catalog, `grammar/kuda.bin` `24,522 B` `glr_conflicts=0`).
- **Default Zero-Alloc M:N Work-Stealing Fibers**: `--runtime=fibers` default (`--runtime=pthread` opt-in) with Chase-Lev work stealing (`10,000` fibers across `4/4` OS workers in `41,216 B` / `allocates:null=72/72`), single-worker zero-pthread fast path (`10,880 B`), and chunked multi-core/fiber `par for` across C23, GoPkg, and MIRI.
- **Stage-2 Fixed Point & 3-Way Zero-Go DDC**: `kudac --unit` compiles all 7 core modules (`6,811` LOC) to `kudac2 == kudac3` (`174,912 B`, `129/129` zero-alloc, `8/8` SHA-256), pure-Kuda `kudac/{lint,fmt,verify}.kd`, and `bootstrap/ddc/` + `scripts/bootstrap_zero_go.sh` proving **9/9 bit-exact SHA-256** across `ftlc 0.4.23` (`562 ms`), `gcc 13.3.0` (`9.63 s`), and `clang 18.1.3` (`5.99 s`) with Go blocked on `PATH`.
- **Scripting, K8s & VM Migration Kit**: `#!/usr/bin/env -S kuda run` (`0700` ELF cache `cold 15 ms -> warm 3.7 ms`), capability-validated `kuda eval`/`-e`, `kuda new --script`, `kuda k8s emit` (CLI + MCP tool #22), and `dsl/vmbridge/` (`1.14 ns/op` Plan 9 `.s`).

## `v0.9.0` — Shipped Semantic Consistency & Adoption Release

- **Eliminate silent fallbacks & checker/build disagreements**: Eliminated 9 silent `ir.TyAny`/`Host*` fallbacks in `frontend/` and verified differential parity across `29/29` valid corpus files and `30/30` negative fixtures (`102/102` diagnostic docs, `151` arch-lint files clean).
- **Cross-target behavioral parity**: Shipped `parity/target_parity_test.go` (`98/98` bit-exact across C23 `-O3`/`-O0`/`--proof-opt`, WASM32, GoPkg Plan 9 `.s`/pure-Go, and Typed MIR interpreter, including OOB/div-zero traps).
- **Everyday stdlib ergonomics**: Added embedded `std.text`, streaming `std.json`, and traversal-safe `std.path`, plus expanded `std.collections` (`BitSet256`, `MapU64`) — `17/17` stdlib modules with C23 `allocates: null` == 0-import WASM32 parity.
- **Composable `.kdm` components**: Enabled importing ordinary `.kd` modules and composing child `.kdm` components with typed prop checking (`KD6010`), scoped CSS merging, symlink-safe `RootDir` confinement, and `KD6006`/`KD6009` checks (`13/13` fail-closed tests).
- **First multi-route Kuda-backed GoSX application**: Shipped `examples/kuda_board/` (`/`, `/tasks/[id]`, `/stats`, zero `node_modules`, Lean 4 + Tarjan SCC verified, `932 B`/`851 B` gz islands, `0.5–2.0 ms` SSR).
- **Multi-language `gotreesitter` corpus, ARM64 M:N fibers & native pure-Kuda toolchain**: Shipped `corpus/` (`5` languages, `60/60` exact CST parity, `1.51×–2.31×` faster on non-Kuda grammars), `8/8` ARM64 BTI / Apple Silicon M1 fiber cross-compile audits, unified native `kudac` CLI (`258 KB`, `121.7×` smaller than Go `kuda`), `kudac/{doc,test_runner}.kd`, and zero-alloc `kudac_lsp` (`126.4 KB`) / `kudac_mcp` (`156.5 KB`). Remaining subcommands (`acid`, `dev`/`serve`, supply-chain attestation, and cross-OS native installers) move to `v0.10.0+`.

## `v0.10.0` — Shipped Pure Go Capitalization, Native `net`/`fs`, `33/33` CLI Parity & Zero-Go Distribution

- **Pure Go capitalization & syntax polish**: Removed `pub` completely (`unicode.IsUpper`, `215` `stdlib/*.kd` exports PascalCased, `KD1001`/`KD6000` reject `pub`), added Swift `"""..."""` multi-line dedented strings, and added Go grouped `import`/`const`/`var`/`let (...)` declarations (`grammar/kuda.bin = 24,885 B`, `1,084` states, `292` symbols, `glr_conflicts=0`).
- **Go-style flat packages & symlink-proof `internal/`**: One directory equals one package, `FindModuleRoot` walk-up for `./cmd/<app>`, module-rooted dotted imports only (`KD5003`), mixed `pkg` rejection (`KD5005`), canonical `internal/` visibility (`KD5004`), and `<pkg_mangle>__<sym>` symbol isolation (`104/104` catalog).
- **Native fiber-aware `net.*` & durable `fs.*`**: Added 22 zero-allocation capability-gated TCP socket and crash-safe FD storage primitives (`KD4201`, `KD7012`), cooperative `250 µs` fiber polling, and immediate `KD_FIBER_STACK_CANARY` checking in `kd_fiber_suspend` (`hello_cell.kd` unchanged at `1,280 B`).
- **Exhaustive `.kdm` linker & typed Lean 4 axioms**: Handled all `35/35` `ir.Expr` and `26/26` `ir.Stmt` nodes fail-closed, fixed `DataOff = 0` re-interning and bare `guard` returns, and typed Lean 4 axioms (`Bool`, `String`, `Unit`, `Int`).
- **`33/33` `kudac 0.10.0` parity, zero-Go tarball & 8-language corpus**: Achieved `0` `check`/`lint`/`verify`/`fmt --check` disagreements and `33/33` byte-exact `fmt`, closed `KD4301` paren/ref bypasses, eliminated the `1.0 MiB` `gtsv3.kd` table copy (`96/96` CST parity across 8 languages including `c`, `graphql`, `json5`), and shipped a deterministic zero-Go `stage0` tarball (`211,023 B`, `9/9` 3-way DDC `ftlc == gcc == clang`).

## `v0.11.0+` — Planned Runtime & Distribution Milestones

- Extend native pure-Kuda subcommands and cross-platform standalone installers toward retiring the Go host bootstrap toolchain.
- Continue shipping `v0.x.0` minor releases as features and production readiness mature.

## `v1.0.0` — Held Stability Guarantee

- **`v1.0.0` is intentionally held** until Kuda has real external users, battle-tested production applications running reliably across target platforms, and explicit maintainer sign-off.
- Freeze the `v1.0` `docs/SPEC.md` language contract, `.kdreceipt.json` / `kuda.lock` schemas, and signed multi-platform releases once that bar is met.

## Guiding Principles

- **Zero ambient authority**: Every external effect is an explicit Plan 9 capability path in `uses`.
- **Deterministic memory without GC or lifetime annotations**: Value semantics, lexical arenas, second-class borrows, and `linear` handles.
- **Zero `node_modules` and zero CGo**: Lean, offline-verifiable toolchains and tiny freestanding artifacts.
- **One Typed MIR**: Consistency across native C23, portable targets, Go packages, `wasm32`, JS bridges, and formal verification.
