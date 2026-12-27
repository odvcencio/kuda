# Changelog

All notable changes to Kuda (`δ&`) will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Multi-Module Pure-Kuda Compiler (`kudac/`)**
  - Implemented `gtsv3.kd`, `ast.kd`, `sema.kd`, `ir.kd`, `lower.kd`, `pkg.kd`, `emit_c23.kd`, and `emit_wasm32.kd` using pure in-memory SoA slabs (`0` `memfs`, `0` heap allocs).
  - Full 7-module pipeline ELF (`88,256 B`, `60/60` zero-alloc, `47/47` pure passes zero-syscall) compiles raw `.kd` source end-to-end into native C23 (`718 B`) and 0-import WebAssembly (`174 B`) with bit-exact 3-way parity (`kudac->c23 == kudac->wasm32 == go_kuda`).
  - Verified `125/125` CST parity (`42.07 MB/s`), `25/25` AST declaration parity (`674` decls), and `103+`-file `lint --arch` cleanliness (`KD7003`).
- **Expanded Stdlib (`14/14`): `std::crypto`, `std::math3d`, and Constant-Time `std::pqc`**
  - Added pure-Kuda `stdlib/crypto.kd` (`11,763 B`), `stdlib/math3d.kd` (`10,797 B`), and `stdlib/pqc.kd` (`11,442 B`: constant-time bitwise helpers, NIST FIPS 202 `SHA3-256`/`SHAKE256`, FIPS 203 ML-KEM 256-pt `ntt_256`/`inv_ntt_256` mod `3329`, outward-rounded `IntervalI64`/`IntervalF64`; `zero_alloc=true`, `5,750 B` 0-import WASM32; `10` `@constant_time` core crypto functions pass `kuda verify --constant-time` with `0` `KD4401` violations, with `montgomery_reduce` using `>> 16`).
  - Now **14/14** embedded stdlib modules and **16** MCP resources (`14` stdlib + `2` core).
- **Crypto-Agile Hybrid Signatures & Constant-Time Side-Channel Verifier (`pkg/hybrid_sig.go`, `verify/consttime.go`, `kuda verify --constant-time`)**
  - Added `ed25519+wots-sha256` dual-signature support (Ed25519 + RFC-8391 WOTS+ `w=16` + 4-level Merkle auth path) integrated with `.kdmod` (`KD4306` downgrade rejection).
  - Added static forward-taint `@constant_time` / `@secret` verifier emitting **`KD4401`** (`secret_branch`, `secret_index`, `secret_div_mod`, `secret_loop_cond`) pre- and post-`ir.OptimizeModule`; diagnostic catalog now **`99/99` (`100%`)** with `AutoFix`.

### Fixed

- `emit/c23`: local/global/field `[N]T = null` now emits ISO C23 `= {0}` / `memset(..., 0, sizeof(...))` across `ftlc`, `zig cc`, `clang`, and `gcc` (`examples/hello_cell.kd` unchanged at `1,280 B`).
- `frontend`: scalar dereference assignment `*ptr = val` / `*ptr += val` now lowers to `ir.MemStore` on `&mut T` and rejects immutable `&T`/`*T` with `KD3005`.
- `emit/wasm32`: linear-memory shadow-stack spill for address-taken scalar `&mut` locals (`0` host imports).
- `check`: concatenated `&mut` tokens in `unary_expr` (`check/hir.go`) and added `&mut`/`&`/`*` typing in `ExprUnary` (`check/engine.go`), bringing `stdlib/` (`14/14` incl. `crypto.kd`) to `0` `check` diagnostics.

## [0.6.0] - 2026-12-26

Systems, safety, and verification release: static `trait`s + `@specialize`, `linear` handles with deterministic LIFO `drop`, unboxed `T ! (A | B)` error unions, `const` generics, `@unit` SI algebra, `@wire @bits(N)` bitfields, `@step(hz, rollback)`, proof-guided MIR optimization (`--proof-opt`), capability-diff firewall (`kuda audit`) + Ed25519 `.kdmod` (`kuda mod`), deterministic simulation (`kuda test --sim`), MIR UB interpreter (`kuda miri`), `kuda fix`, zero-libc `--profile freestanding` + 10k-fiber scheduler, polyglot ABI (`--emit-abi=c,ts,py,lean`), function-level CAS (`pkg/cas.go`), and **3 new pure-Kuda stdlib modules** (`collections`, `netplay`, `media`).

### Added

- **Traits, Linear Ownership & Static Safety (`frontend/`, `ir/`, `check/`, `lsp/`, `examples/systems_showcase.kd`)**
  - Static `trait`s + bounded generics + coherent concrete `@specialize` without orphan rules.
  - `linear struct`/`enum` with idempotent deterministic LIFO `drop()`, typestate `@fsm` handles, and `alt` cancellation-safety checks (`KD3105`).
  - Unboxed typed error unions `T ! (A | B)` with `?` widening, `/unsafe:{raw,ffi,mmio,asm}` capability lattice, `const` generics, `@unit` SI dimensional algebra, `@wire @bits(N)` bitfields with synthesized `validate_view`, and `@step(hz, rollback)`.
  - `examples/systems_showcase.kd`: compiles to a **`1,408 B`** zero-alloc static ELF (`lint --strict`: `0/0`).
- **Proof-Guided Optimization, Freestanding & 10k Cooperative Fibers (`verify/`, `emit/c23/`)**
  - `verify.OptimizeWithContractProofs` (`kuda build --proof-opt`) feeding static interval/contract proofs into `ir.OptimizeModule` and stamping `GuardsElided` / `ProofElisions` into `.kdreceipt.json`.
  - `--profile freestanding` (`verify.AnalyzeFreestanding` + `c23.BuildFreestandingELF`): zero-libc ELF (`ftlc` **`704 B` `zero_alloc=true`**, `gcc` `5,200 B`, `clang` `5,400 B`, `dt_needed=0`), transitive `@no_panic` + stack/WCET bounds (`KD3204`, `KD8003`, `KD8005`, `KD8006`).
  - Uncolored zero-alloc M:N cooperative fiber scheduler (`emit/c23/fiber_sched.go`): **10,000 fibers** in **`8,704 B`** static ELF (`zero_alloc=true`, `0` overflows).
- **Supply-Chain Capability Firewall, `.kdmod` & Function-Level CAS (`pkg/`, `cmd/kuda/`)**
  - `kuda.lock` v2 capability-diff firewall (`kuda audit`, `KD4305`/`KD4306`) pinning `uses`, `/unsafe`, `@budget`, and `@shareable`.
  - Ed25519-signed, build-script-free `.kdmod` archives (`kuda mod pack|verify`), rejecting `build.rs` and ambient init.
  - Function-level content-addressed cache (`pkg/cas.go`: `19/20` hits in `0.87 ms` on single-function edit).
- **DST, MIRI, AutoFix, Polyglot ABI & New Stdlib (`verify/`, `emit/abi/`, `std/{netplay,media}/`, `stdlib/`, `emit/js/`)**
  - `kuda test --sim` (unified clock/FS/net/NS/tape simulation, `kdv1_` replay tokens, `KD8004`), `kuda miri` (strict overflow/aliasing/enum UB interpreter, `KD8001`/`KD8002`), `kuda fix` (`AutoFix` + `LookupDiag`), and `kuda build --emit-abi=c,ts,py,lean`.
  - **`11/11`** embedded pure-Kuda stdlib modules (adding `collections`, `netplay` + `3,055 B` WebRTC bridge, and `media` + `2,736 B` WebCodecs bridge; `AuditJS=0`), **`97`-file** `lint --arch` audit (`errors=0 warnings=0`), **`98/98`** `KDxxxx` catalog, and **`21`** MCP tools / **`13`** resources.

## [0.5.0] - 2026-12-26

Phase 14 release delivering strictly `GLR=0` language maturity (`[CONST]T`, inherent receiver methods, native `alt timeout(dur)`), a pure deterministic Typed MIR optimizer (`ir/opt.go`), mechanical Watch-Out architectural guardrails (`lint/`, `kuda lint`, `AGENTS.md`), cryptographic `kuda.lock` + `[workspace]` builds, JUnit/JSON regex `kuda test`, upgraded `4,974`-LOC Stage-3 self-hosting compiling `@fsm` + OS/FS CLIs, and **`64/64` (100%)** diagnostic catalog coverage.

### Added

- **Language Maturity — Strictly `GLR=0` (`grammar/`, `frontend/`, `check/`, `lsp/`, `emit/c23/`, `examples/phase14_maturity.kd`)**
  - `[CONST]T` compile-time constant array lengths, inherent receiver methods (`fn (self: &T)`, `&mut T`, `T`) with auto-borrow/auto-deref & mutability checks, and native `alt { timeout(dur) => { ... } }` deadline arms (`grammar/kuda.bin`: `21,707 B`, `931` states, `glr_conflicts=0`; `emit/c23parser` `100/100` CST parity).
  - Full `check/` and `lsp/` integration (hover, go-to-definition, document symbols, inlay hints, member completion, strict `Duration` checking on `timeout(...)`).
  - Fixed `emit/c23` fixed-array `StructLit`/`FieldSet`/`LocalSet` initialization (`Buf.{ items: xs }`, large & nested arrays) across all 4 compilers (`ftlc`, `zig cc`, `clang`, `gcc`) with `examples/hello_cell.kd` unchanged at `1,280 B` `zero_alloc=true`.
- **Pure Deterministic Typed MIR Optimizer (`ir/opt.go`, `kuda build --mir-opt --opt-dce`, `kuda check --opt`)**
  - Fixed-point constant folding, algebraic identities, dead branch/loop pruning, unreachable statement elimination, single-def linear-block copy propagation, and optional call-graph DCE (`WASM32` `-44.6%` in differential Node parity tests; zero `memfs`/I/O).
- **Architectural Watch-Out Guards & Linter (`lint/`, `cmd/kuda/cmd_lint.go`, `mcp/`, `AGENTS.md`, `docs/ARCHITECTURE_INVARIANTS.md`)**
  - Mechanical enforcement of all 4 Watch-Outs: `KD7001` (coarse `/gpu`), `KD7002` (batched `.kdm` `GSXM` diffs), `KD7003` (zero `memfs` in pure algorithms), `KD7004` (minimal 7-verb `cap` schemas), plus quality lints `KD7010`–`KD7014`.
  - Added `kuda lint [--strict] [--arch] [--json]`, **`kuda_lint`** MCP tool (**`17` tools** total), and **`64/64` (100%)** `KDxxxx` catalog coverage across `frontend`/`pkg`/`check`/`emit`/`kdm`/`lint`.
- **Lockfiles, Workspaces & CI Test Reporting (`pkg/{lockfile,workspace}.go`, `cmd/kuda/{cmd_lock,cmd_build,cmd_check}.go`)**
  - Deterministic `kuda.lock` (`kuda lock`, `--locked`, fail-closed `KD5010`), `[workspace]` multi-member topological builds with shared `.kuda/cache/` (`KD5011`/`KD5001`), and `kuda test --filter <regex> --junit <file> --json`.
- **Upgraded Stage-3 Self-Hosted Compiler (`selfhost/compiler.kd`, `4,974` LOC)**
  - Natively compiles `@fsm`/`@transition` enums, `!T` / `?`, and zero-alloc OS/FS/string CLI primitives; Stage-2 == Stage-3 fixed point (`308,458 B` C / `140,096 B` ELF, `82/82` zero-alloc), compiling a real `@fsm` + grep CLI to a `5,952 B` zero-alloc static ELF.

## [0.4.0] - 2026-12-26

Phases 9–13 release completing Day-1 dogfood readiness, **two-tier multi-platform native builds**, **compile-time race-free concurrency & host resource budgets**, **zero-`node_modules` full-stack multi-route `.kdm` web apps**, **Eos-over-Kuda (`dsl/eos`)**, **TurboQuant (`std/turboquant` + `stdlib/turboquant.kd`)**, and **first-class `@fsm` state machines**.

### Added

- **Eos-over-Kuda Inference DSL (`dsl/eos/`, `cmd/kuda/cmd_eos.go`, `examples/score.eos`, `mcp/`)**
  - Zero-dep parser & `ir.Module` lowerer covering **`19/19` (`100%`)** of the real Eos corpus, symbolic shape/quantization/MoE proofs, static VRAM & KV-cache budget checks, FrameGraph transient aliasing, and Lean 4 theorems CST-validated via leaf `gotreesitter/grammars/lean`.
  - Unified 6-target compile (`kuda eos compile`): CUDA PTX (`sm_80`–`sm_120`), Metal 4 MSL, Vulkan 1.3 SPIR-V (`spirv-val`), WebGPU WGSL (`naga`) + Elio Gather, native C23 (`ftlc -O3 --facts`, `zero_alloc=true`), `CGO_ENABLED=0` GoPkg Plan 9 `.s` AVX2 (`613 ns` Q8, `575 ns` Q4), freestanding WASM32, `@grad` LoRA (`1.74e-11` vs FD), and sealed `.mll.receipt.json` + SLSA provenance.
  - Added `kuda eos <verify|compile>` CLI and `kuda_eos_verify` MCP tool (**`16` tools** total).
- **TurboQuant (`arXiv 2504.19874`) (`std/turboquant/`, `stdlib/turboquant.kd`)**
  - Optimal `1..8`-bit Gaussian Lloyd-Max codebooks, seeded FWHT orthogonal rotation, unbiased 1-bit QJL `IPQuantizer`, `2.5-bit` `SplitIPQuantizer` (`1.88x` lower RMSE), `KVCachePage` (`7.31x` compression, `cos=0.995935`), `94.60 ns/op | 0 allocs/op` ADC scorer, plus `naga`/SPIR-V/MSL GPU shaders.
  - Embedded pure-Kuda `std::turboquant` (**`8` stdlib modules** total, `kuda://stdlib/turboquant`), verified `4,544 B` zero-alloc ELF via `ftlc --facts`.
- **First-Class `@fsm` State Machine Primitives (`frontend/fsm.go`, `verify/fsm.go`, `check/`, `examples/fsm_tx.kd`)**
  - Declarative `@fsm(initial, terminal, allow_self)` + `@transition(...)` on enums with compile-time `KD2701` (unknown/malformed), `KD2702` (unreachable), and `KD2703` (dead-end sink) checks (**`53/53` (`100%`)** diagnostic catalog) and 5 zero-alloc synthesized helpers.
  - Formal `verify.VerifyFSMs` (BFS reachability, dead-end & Tarjan-SCC trap-liveness checks, TLC-ready TLA+, CST-valid Lean 4, Mermaid `stateDiagram-v2`), wired into `kuda verify [--mermaid-out]`; `kuda run` now automatically compiles single-file `.kd` inputs importing `std::*`.
- **Two-Tier Multi-Platform Builds & Multi-Arch Auditing (`emit/c23/cross.go`, `emit/portable/`, `attest/`, `cmd/kuda/`)**
  - Portable C23 cross-compiler supporting `ftlc`, `zig cc`, `clang`, and `gcc` across `linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`, `windows/amd64`, and `windows/arm64` (`4`-compiler parity on `examples/kdgrep` with identical stdout; `hello_cell.kd` stays `1,280 B` `zero_alloc=true`).
  - Zero-C `CGO_ENABLED=0` `emit/portable` builder covering **`9/9` targets** (incl. `freebsd/amd64`, `plan9/amd64`, `wasip1/wasm`, byte-for-byte reproducible).
  - `attest.AuditMachO` (`debug/macho`), `attest.AuditPE` (`debug/pe` verifying DEP `NX_COMPAT` + ASLR `DYNAMIC_BASE`), `attest.AuditBinaryAuto`, and `BuildEvidence.{Platform,Toolchain}` in SLSA v1.0 & CycloneDX 1.5.
  - CLI `kuda build --platform=... --cc=auto|ftlc|zig|clang|gcc|portable --attest` emitting `SHA256SUMS` + `.slsa.json`/`.cdx.json`; `kuda verify-receipt` auto-detects ELF64/Mach-O 64/PE32+/WASM32; `kuda doctor` probes `zig`, `clang`, and `gcc`.
- **Concurrency, Atomics & Host Resource Budgets (`frontend/`, `check/`, `verify/concurrency.go`, `emit/{c23,portable,gopkg}/`, `examples/concurrent_pipeline.kd`)**
  - Compile-time `par` data-race freedom (`KD3007`) and `@budget(arena, threads, disk_write)` enforcement (`KD3006`), expanding `frontend/diag_catalog.go` to **`50/50` (`100%`)**.
  - Lock-free `atomic::{load,store,add,sub,cas,xchg}_i64` & `fence`, `cancel::{token,trigger,is_cancelled}`, `os::cpu_count()`, `alt` `timeout(dur)` (`15.09 ms` monotonic deadline), zero-copy `fs::mmap_ro`/`munmap`, `mem::rss_bytes()`, and fail-closed `disk::set_write_budget` / `bytes_written` returning `err=28` (`ENOSPC`) before touching disk.
  - `verify.VerifyConcurrency` (exhaustive BFS deadlock-freedom + minimal interleaving witness + bounded channel occupancy) and `verify.VerifyResourceBudgets` (cycle-safe call-graph peak arena, max threads, disk-write cap, `mmap`/`fd` leak checks incl. `defer`), wired into `kuda verify`.
  - `examples/concurrent_pipeline.kd` (`32,768 B` static ELF, `allocates: null`, `deadlock_free=true`, `budgets ok=true`).
- **Zero-`node_modules` Full-Stack Multi-Route `.kdm` (`kdm/routes.go`, `emit/js/kdm_hydrate.go`, `devserver/routes.go`, `examples/fullstack_kdm/`)**
  - File-based router (`layout.kdm` + `<Slot />` + `data-kd-persist`, `index.kdm`, `products/[id].kdm`, `404.kdm`), progressive `pub @action fn` + `<Form>` with CSRF hidden `_kd_csrf` + `_kd_sid` `HttpOnly; SameSite=Lax` cookie (`403` on missing/bad CSRF), and declarative `data-kd-island` / `data-kd-wasm` / `data-kd-on-*` attrs.
  - Real-browser `emit/js.EmitKDMHydrator` (`kdm_hydrate.min.js`: **`1,391 B` raw / `897 B` gz**, zero `innerHTML`/`eval`, `AuditJS` `0` findings) wired into `devserver` via strict `'strict-dynamic'` `/assets/boot.js` ESM (static routes keep `0` `<script>` tags & `script-src 'none'`).
  - `examples/fullstack_kdm/` complete gallery app with verified `Checkout` island (`1,297 B` `Checkout.wasm`, `states=21, lean_cst_valid=true`); `kuda check` now checks `.kdm`-only directories directly.
- **Live `.kdm` Dev & Production HTTP/SSE Server (`devserver/`, `kuda dev`, `kuda serve`)**
  - Per-request 128-bit Nonce CSP Level 3, `nosniff`, `Referrer-Policy`, `COOP`, `COEP`, `Permissions-Policy`, `ETag` (`304`), `X-Kuda-SRI: sha384-...`, `/_kuda/proof.json`, `/webmcp.json`, and dev-only SSE `/_kuda/events` hot-reload with pure-Go polling watcher and zero goroutine leaks.
  - Fail-closed production verification (`DevMode=false`); dev-mode zero-XSS escaped diagnostic overlay (`HTTP 500`, `KD6008` trace) and `409 Conflict` refusing to serve unverified `.wasm`.
- **Capability-Gated OS / FS / IO / Clock / CSPRNG & String Slicing (`frontend/`, `check/`, `emit/c23/`)**
  - `os::argc`, `os::argv`, `os::env` (`/env:ro`), `os::exit`, `fs::exists` (`/fs:stat`), `fs::read_file` (`/fs:ro`, arena depth tracked), `fs::write_file` (`/fs:wo`), `io::read_stdin`, `clock::mono_ns`/`wall_ns` (`/clock:ro`), `rand::u64` (`/rand:ro`), zero-copy `str::slice`/`split_line`/`from_bytes`/`as_bytes`, and multi-arg `{}` `println`/`print`/`eprintln`/`eprint` — strictly opt-in behind `#ifdef KD_NEED_OS_IO` so `examples/hello_cell.kd` stays `1,280 B`.
  - Direct fixed-array `[N]T` -> `[]T`/`[]mut T` coercion & `SliceSub` on `[N]T` in `emit/c23`.
- **Expanded Pure-Kuda Standard Library (`stdlib/`)**
  - Added 25 pure-Kuda zero-alloc functions across `core` (`20` fns: `sat_add_i64`/`sub`, `fnv1a_64`, `bsearch_i64`, `sort_i64`, `popcount_u64`, `next_pow2_u64`, ASCII helpers), `wire` (`17` fns: IEEE `crc32_ieee=0xcbf43926`, `uvarint_len`/`encode`/`decode`), `decimal` (`19` fns: `fee_bps_i64`, `discount_bps_i64`, `clamp_scaled`, `split_even`), and `sci` (`24` fns: `lerp_f64`, `smoothstep_f64`, `dot_f64`, `sum_f64`, `mean_f64`, `l2_sq_f64`).
- **Dogfood CLI, Verified Web Template & Polish (`examples/kdgrep/`, `cmd/kuda/cmd_new.go`, `kdm/`, `mcp/`)**
  - `examples/kdgrep/`: real zero-alloc grep CLI compiled to a `6,400 B` static ELF (`allocates: null`).
  - `kuda new --template=web`: scaffolds a formally verified `.kdm` web app (`src/app.kdm`, `880 B` `Counter.wasm`, `0 B` client JS, `states=11`, `lean_cst_valid=true`).
  - `kdm/verify.go`: emits Lean 4 propositional `≠` (`c6734ccc...`) and gates `proof.Verified` on `LeanCSTValid`; `mcp/` adds `KD6000`–`KD6008` fallback docs and updates `kuda_kdm_check` description.

## [0.3.0] - 2026-12-26

Phase 8 release introducing **mathematically verifiable `.kdm` frontend components** with exhaustive state-space proofs, temporal liveness checking, TLA+ / Lean 4 proof artifact synthesis, and cryptographic `.kdmproof.json` certificates gating web builds.

### Added

- **Verifiable `.kdm` Formal Proof Engine (`kdm/verify.go`, `examples/verified_checkout.kdm`)**
  - Spec annotations inside `component` / `@island component`: `@invariant(...)`, `@eventually(...)`, `@fair(handler)`, and `@requires(...)`/`@ensures(... old(sig) ...)`, plus `if`/`else` handlers and typed `bool` WASM globals.
  - Five automated proofs: reactive DAG acyclicity (`KD6007`), exhaustive BFS safety & `old(...)` postconditions + dead-handler detection (`KD6008`), Tarjan-SCC `FairnessWeak` temporal liveness (stuck-spinner freedom), TLC-ready TLA+ (`.tla`/`.cfg`), and Lean 4 (`.lean`, CST-validated via `gotreesitter/grammars/lean`), sealed into deterministic `kdmproof/v1` `.kdmproof.json` bound to `sha384-` WASM SRI.
  - Verified `Checkout` (`21` states, `35` edges, `4/4` invariants, `2/2` ensures, `1/1` liveness, `0` dead handlers, `1,277 B` `Checkout.wasm`, `0 B` client JS, `6.33 ms` build+verify); catches empty-cart checkout, stuck-spinner livelocks, dead ends, cyclic `derived` DAGs, and `old(...)` postcondition bugs.
- **CLI, LSP, Editors, MCP & Diagnostic Catalog**
  - `kuda verify <file.kdm>` (`--tla-out`, `--lean-out`, `--proof-out`, `--max-states`, `--json`) and `kuda web-build <file.kdm> --verify` (refuses to emit `.wasm`/`.html` if any component fails verification!).
  - Live `KD6007`/`KD6008` squiggles, counterexample traces, proof hover, and spec completions in `lsp/` (`7/7` tests) + VS Code `.kdm` syntax grammar scopes.
  - `kuda_kdm_verify` MCP tool (`15` tools, `4` prompts) and `KD6007`/`KD6008` in `frontend/diag_catalog.go` (**`48/48` = `100%`** coverage).

## [0.2.0] - 2026-12-26

Phase 7 release adding `.kdm` Kuda Markup, deep built-in language primitives, real Plan 9 lexical namespace isolation, OWASP-hardened browser web/JS stacks, static Design-by-Contract verification, upgraded Stage-3 self-hosting, and a **100% standalone zero-`replace` `go.mod`**.

### Added

- **`.kdm` Kuda Markup (`kdm/`, `examples/app.kdm`, `docs/KUDA_MARKUP.md`)**
  - Exact-span lexer, parser, canonical `FormatKDM`, compile-time OWASP/A11y/capability checker (`KD6000`–`KD6006`), zero-VDOM static-chunk fusion (`4.839 ns/op`, `0 allocs/op`), and streaming SSR (`0 B` client JS/WASM on static pages).
  - `@island` components with `signal`/`derived`/handlers compile to freestanding sub-2 KiB `wasm32` (`866–906 B`) emitting 24-byte `GSXM` DOM patches with Nonce CSP Level 3 and `sha384-` SRI hashes.
  - Integrated across `kuda check`, `kuda fmt [--check]`, `kuda web-build`, `lsp/` (`6/6` tests), `editors/{vscode,neovim,zed}`, and `mcp/` (`14` tools, `4` prompts).
- **Deep Language Primitives (`frontend/`, `emit/c23`, `emit/wasm32`, `emit/gopkg`, `examples/primitives_showcase.kd`)**
  - Built-in `@grad` reverse-mode autodiff synthesis (`<fn>_grad`, `KD2602`, `5,965 B` `wasm32` / `allocates: null`), `@requires`/`@ensures` contracts (`KD2601`), `cap` typed schema openers, compile-time `const`/unit folding, dimensional unit arithmetic + `money_mul_bps`, `?T` optionals (`is_some`/`is_none`/`unwrap_or`), enum `match` payload destructuring, `vec4f`/`vec4i` SIMD operators, `str::*`, and `arena::*`.
  - Real zero-alloc stack-snapshotted Plan 9 lexical namespace runtime (`#ifdef KD_NEED_PLAN9_NS`: `rfork`, `mount`, `bind` union order, `p9::*`, `memfs`) in `emit/c23` while keeping `examples/hello_cell.kd` at `1,280 B`.
  - Full `0xFD` `simd128` + freestanding primitives + opt-in `rfork`/`mount`/`bind` host calls in `emit/wasm32`; full primitive parity + `@grad` in Plan 9 `.s` in `emit/gopkg`.
- **Static Contracts & Plan 9 Attenuation (`verify/contracts.go`, `kuda verify`)**
  - Interval + difference-logic contract prover (`PROVEN_STATIC` / `COUNTEREXAMPLE` / `RUNTIME_GUARD_REQUIRED`), `VerifyNamespaceAttenuation` across `rfork`/`mount`/`bind`/`uses`, and Lean 4 contract theorem export.
- **OWASP-Hardened Presentation & Browser Bridge (`std/web/`, `emit/js/`)**
  - Branded safe types, Nonce CSP Level 3, Trusted Types, COOP/COEP, `sha384-` SRI, scoped `@layer` CSS + WCAG AA contrast audits, declarative motion (`prefers-reduced-motion`), `AuditA11y` (7 rules), streaming SSR, typed `FormSchema`, runtime DOM sink guards, prototype-pollution immunity, enforced JS Plan 9 capability attenuation, and GoSX same-origin prefetch + view-transition `nav_loader.min.js` (`2,034 B` raw / `1,093 B` gz).
- **Upgraded Self-Hosted Compiler (`selfhost/compiler.kd`)**
  - `4,214` LOC (`139,253 B`) natively supporting `defer` LIFO unwinding, `arena` lexical scopes, physical units/`const` folding, and `@requires` runtime traps; Stage-2 == Stage-3 fixed point (`253,095 B` C / `116,224 B` ELF, `75/75` zero-alloc functions).
- **Standalone Public Dependencies (`go.mod`, `go.sum`)**
  - Dropped all `replace` directives; pins `github.com/odvcencio/gotreesitter v1.0.0-rc.4` and `github.com/odvcencio/cells v0.5.0` directly from GitHub (`go install github.com/odvcencio/kuda/cmd/kuda@latest`).
  - `46/46` (`100%`) `KDxxxx` diagnostic catalog coverage (incl. `KD2601..KD2602` & `KD6000..KD6006`).

## [0.1.0] - 2026-12-26

Initial public release of the Kuda (`δ&`) toolchain, runtime libraries, formal verification stack, self-hosted compiler, and developer/agent tooling.

### Added

- **Language Frontend & Typed MIR (`grammar/`, `ir/`, `frontend/`)**
  - GLR=0 `grammargen` grammar (`grammar/kuda.bin`, `21,119 B`) and `highlights.scm` queries.
  - Parametric generics monomorphization (`Box<T>`, `Either<L, R>`, `pick_max<T>`).
  - Transparent callable `@derive(Eq, Wire, Debug, Json)` MIR synthesis and `@wire(size, align)` layout verification.
  - Plan 9 capability lattice (`uses /path:mode`) with static call-graph enforcement (`KD4201`, `KD4202`).
  - Machine-readable `KDxxxx` diagnostic catalog with coverage tests and native Go fuzz targets.
- **Packages & Embedded Standard Library (`pkg/`, `stdlib/`)**
  - `kuda.toml` multi-file projects, local path dependencies, 3-color DFS import-cycle detection (`KD5001`), and content-addressed `.kuda/cache/` builds.
  - Seven embedded `.kd` standard-library modules: `core`, `decimal`, `plan9`, `scene3d`, `sci`, `web`, and `wire`.
- **Four Backends from One Typed MIR (`emit/`)**
  - `c23` (`emit/c23`): GNU23 C via `ftlc -O3 --facts` producing tiny static zero-dependency ELFs, opt-in zero-alloc Alef concurrency (`par`, `chan<T>`, `alt` over `<pthread.h>` + `<stdatomic.h>`), and Tier-1 Linux `cells` sandboxing (`cellrun/`).
  - `gopkg` (`emit/gopkg`): `CGO_ENABLED=0` dual-mode Go packages pairing `NOSPLIT` Plan 9 `.s` AVX2 leaves (`ftlc -O3`, 5 ABI safety gates) with pure-Go MIR twins for `-race` and cross-compilation.
  - `wasm32` (`emit/wasm32`): freestanding `wasm32` + `simd128` modules with zero WASI, TinyGo, or libc dependencies.
  - `js` (`emit/js`): micro-ES2022 Plan 9 `Fid` capability bridge (`/nav`, `/dom`, `/gpu`), `< 1.5 KiB` managed navigation loader, and tree-shaken async Alef concurrency.
  - `c23parser` (`emit/c23parser`): Stage-2 C23 batch parser verified at `100/100` CST parity against `gotreesitter`.
- **Stage-3 Self-Hosted Compiler (`selfhost/`)**
  - Standalone `3,640`-LOC Kuda compiler written in Kuda (`selfhost/compiler.kd`) reaching a cryptographic Stage-2 == Stage-3 fixed point across both emitted C23 (`218,201 B`) and static x86-64 ELF (`101,312 B`), with `65/65` zero-alloc functions.
- **Web, GPU HAL, Standalone 3D & Scientific/ML (`std/web`, `std/gfx3d`, `scene3d/`, `std/sci`)**
  - Zero-`node_modules` XSS-safe SSR, Signals, `@island`, and `/webmcp.json`.
  - Unified `std140`/`std430`/Metal shader layouts, 6-rule WebGL2 Gather, and `FrameGraph` buffer aliasing.
  - Standalone `scene3d` engine with zero `std/web` dependency supporting pure-Go `CGO_ENABLED=0` Vulkan 1.3 offscreen rendering, Metal MSL specs, and browser WebGPU/WebGL2 parity.
  - Zero-GC `ViewND` tensors, AVX2 `SGEMM`/`DGEMM`/`Q8_0`/FFT/Cholesky/`Philox4x32`, compile-time `@grad` MIR reverse-mode autodiff (`0` allocs across `ftlc` and `wasm32`), and `/gpu` ML compute kernels validated by `naga` and `spirv-val`.
- **Arbiter DSL (`dsl/arbiter/`), Enterprise Legacy Porting (`std/decimal`, `legacy/`), & Verification (`verify/`)**
  - Compiles `.arb` governance policies directly to Kuda `ir.Module` across native C23, `gopkg` AVX2, and freestanding `wasm32` (`7/7` real corpus compatibility, `256/256` bit-identical parity) with TLA+ quiescence and Lean 4 contradiction-freedom proofs.
  - Exact `Dec128`, IBM `COMP-3`, and EBCDIC records plus COBOL and Fortran 90/95 porting via standalone `gotreesitter/grammars/{cobol,fortran}` with `1,200/1,200` differential oracle checks and `gotreesitter/grammars/lean`-validated Lean 4 `.port-receipt.json` receipts.
  - Static interval/diff-logic discharger, TLA+ BFS/Tarjan-SCC exporter, and Lean 4 `.lean` theorem exporter.
- **CLI, LSP 3.17, Editors, MCP Server & Supply-Chain Attestation (`cmd/kuda`, `lsp/`, `editors/`, `mcp/`, `attest/`)**
  - `kuda` CLI subcommands: `new`, `init`, `doctor`, `check`, `build`, `run`, `test`, `doc`, `cell-run`, `scene-render`, `web-build`, `verify`, `arb`, `bootstrap`, `port`, `emit-c23-parser`.
  - Full LSP 3.17 server with hover, completion, references, rename, formatting, code actions, semantic tokens, inlay hints, signature help, and workspace symbols, plus VS Code, Neovim, and Zed configs.
  - Zero-dependency MCP `2025-03-26` stdio server (`mcp/`) exposing Kuda compiler, verification, Arbiter, legacy-port, and diagnostic tools, resources, and prompts.
  - SLSA v1.0 / in-toto provenance, CycloneDX 1.5 SBOM generation, reproducible-build checks, and ELF/WASM/JS/GoPkg hardening auditors (`attest/`).
- **Pre-Public Release Hygiene**
  - MIT `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md`.
  - Standardized all diagnostic codes and emitted C23/WASM runtime symbol prefixes to `KDxxxx` / `kd_` / `_kd_` / `__kd_` / `KD_`.
  - Removed host-specific absolute paths in favor of portable env-var / `PATH` / user-home discovery.
