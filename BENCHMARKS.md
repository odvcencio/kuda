# Kuda (`δ&`) End-to-End Benchmarks & Verification Scorecard

> **Toolchain note (`v0.16.0+`):** As of `v0.16.0`, the repository is 100% pure Kuda powered by the self-hosted native compiler in `kudac/standalone/`. Section 0 reports the live `v0.16` native compiler measurements from [`kudac/standalone/README.md`](kudac/standalone/README.md); Sections 1+ preserve historical baselines from the retired Stage-0 Go toolchain archived at tag `bootstrap-go-archive` (`v0.15.1`).

---

## 0. Current `v0.16` Native Self-Hosted Compiler Benchmarks (`linux/amd64`)

Best of 15 runs (best of 9 for self-compile) on one `Intel Core Ultra 9 285` host (`kudac/standalone/README.md`, with other host work running concurrently; `gcc -O2` also used `-fno-tree-vectorize`):

| Program | Locals on stack | Locals in registers | Now (`kudac/standalone`) | `gcc -O0` | `gcc -O2` |
| :--- | ---: | ---: | ---: | ---: | ---: |
| Prime sieve | 490 ms | 144 ms | **112 ms** | 488 ms | 96 ms |
| Recursive Fibonacci | 226 ms | 112 ms | **30 ms** | 160 ms | 21 ms |
| FNV hash over 1 MiB, 200 rounds | 307 ms | 145 ms | **145 ms** | 327 ms | 146 ms |
| Matrix multiplication | 75 ms | 18 ms | **15 ms** | 44 ms | 14 ms |
| Compiler compiling itself | 2,968 ms | 596 ms | **471 ms** | — | — |

---

## 1. Historical Stage-0 CLI Measurements (`bootstrap-go-archive` `v0.15.1`, `e2e_test.go`)

All measurements in Sections 1+ were collected on this Linux x86-64 host (`Intel Core Ultra 9 285`, AVX2 + FMA, `go1.26.11`, `ftlc 0.4.23 (x64-linux)`, `node v26.12.1`, `naga 29.0.3`, `CGO_ENABLED=0` where applicable) prior to retiring the Stage-0 Go compiler.

| Command / Example | Measured Artifact Size | Measured Latency | Key Verified Properties |
| :--- | :--- | :--- | :--- |
| `kuda build --target=bin --diff-opt examples/hello_cell.kd` | **`1,280 B` static ELF** | `80–161 ms` | `allocates: null`, `-O0 == -O3` (`diff_opt=true`), zero concurrency runtime bloat |
| `kuda cell-run examples/hello_cell.kd --cap9p --diff-opt` | **`1,472 B` static ELF** | `10.6–83.1 ms` compile / **`26.4–43.3 ms`** Tier-1 exec | Tier-1 `linux-ns` (`cells-zygote`), Landlock ABI 7, `overlayfs`, `--network none`, 52-insn Seccomp (`416 B`), `cap9p` 9P2000.L (`zero_alloc=true`), `allocates: null` |
| `kuda build --target=gopkg --emit-parity-test examples/gopkg_kernel.kd` | **`939 B` AVX2 `.text`** (`4` `NOSPLIT` Plan 9 `.s` kernels) | **`28.3–36.2 ms`** | `CGO_ENABLED=0` `go vet` + 1,000-trial `.s == purego` parity + 16K `f32` dot product + `-race` + `wasip1/wasm` & `darwin/arm64` |
| `kuda build --target=wasm32 examples/gosx_island.kd` | **`1,089 B` raw / `733 B` gz** | **`5.09 ms`** | Freestanding `wasm32+simd128` (incl. `@derive` helpers), live Node `GSXM` `ABIVersion=5`, `0` leaked `Fid`s |
| `kuda build --target=js --nav-loader` | **`2,034 B` raw / `1,093 B` gz** | **`0.91 ms`** | Hardened same-origin `prefetch` + view-transition loader (>6x smaller than GoSX `13.1 KiB`) |
| `kuda web-build examples/web_3d_app.kd` | **`16,061 B` raw / `6,779 B` gz** (web+wasm) + `6,259 B` shaders | **`7.81 ms`** | XSS-safe SSR HTML, `1,245 B` `app.wasm`, `naga`-valid WGSL + GLSL 300 es + MSL, `zero_drift_ok: true`, live Node DOM + `/gpu` |
| `kuda scene-render --backend=vulkan --width=256 --height=256` | `196,623 B` P6 PPM | `16.88 ms` device | Standalone `scene3d` (`0` `std/web` deps), live Vulkan 1.3 (`llvmpipe`), `37,253/65,536` lit pixels (`56.8%`), `sha256=2a4fbea9...c80f3` |
| `kuda check examples/workspace_demo` | 2 pkgs, 15 fns | `5.37 ms` cold -> **`4.91 ms` warm** (`cache_hit=true`) | Multi-file `kuda.toml`, `std::core`, generics, `@derive(Eq, Wire, Json)`, `.kuda/cache/` |
| `kuda verify --include-tests --emit-tla --emit-lean examples/verify_wal.kd` | `.tla` + `.cfg` + `.lean` | **`7.26–21.78 ms`** | `3/3` hermetic `memfs::faulty` + `simclock::virtual` checks + TLC & Lean 4 export |
| `kuda emit-c23-parser` | **`313,088 B` static ELF** (`18,703 B` engine `.text`) | `124.5–185.7 ms` compile / **`34.8–39.2 ms`** parity | **`100/100` exact CST S-expr parity** (`828,785 B`, `sha256=1c70a0ac...56c1`), `0/16` allocs/syscalls |
| `kuda bootstrap` (`selfhost/compiler.kd`, `4,214` LOC) | `stage2 == stage3`: **`253,095 B` C / `116,224 B` ELF** | `2.16–2.36 ms` self-emit / `0.375 s` 3-stage | **`FixedPointC=true`**, **`FixedPointBin=true`**, `75/75` zero-alloc, `defer`/`arena`/units/`@requires`, novel `2,560 B` ELF OK |
| `kuda port cobol --verify --cases=1000` / `fortran` | `.kd` + `.c` + `.port-receipt.json` | `125–245 ms` | **`1000/1000` oracle PASS** (`max_abs_err=0.000e+00`, `zero_alloc=true`, Lean 4 CST-valid receipts) |

---

## 2. Phase 5A Verified Subsystems

### 2.1 Self-Hosting Cryptographic Fixed Point (`selfhost/RESULTS.md`)

- `stage1.c`: `485,766 B` (`1ad62564f91544d731485cfd7b846ebfec3062c7ceae32167aa65b42d3294d13`), `stage1` ELF: `118,208 B` (`fb2111ada0461a7948a808dc67cf2a94780063366d3f642f6bc20876edc2ca11`)
- `stage2.c == stage3.c`: **`253,095 B`** (`0543934da7b9f5e7e0dff8a172e201a5ffe8d779a41540b1b8ebbceda0a8830f`)
- `stage2 == stage3` ELF: **`116,224 B`** (`af0699e178b9b5d49197d7240f38eef68c7fa6c2e3e07f6d600f4a86440c5cc8`), `75/75` functions `allocates: null`

### 2.2 Arbiter-over-Kuda DSL (`dsl/arbiter/RESULTS.md`, `payments_guard.arb`)

| Backend | Size | Latency | Parity (`256` vectors) |
| :--- | :--- | :--- | :---: |
| Native C23 (`ftlc -O3 --facts`) | **`2,688 B` static ELF** | **`7.68 ns/eval`** (eval+hash+expert) | `256/256` bit-identical (`allocates: null`) |
| `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2) | `1,830 B` `.text` (5 kernels) | **`3.368 ns/op`** (`0 B/op`, `0 allocs/op`) | `256/256` bit-identical |
| `CGO_ENABLED=0` GoPkg (`-race` pure Go) | pure Go | **`3.445 ns/op`** (`0 B/op`, `0 allocs/op`) | `256/256` bit-identical |
| Freestanding `wasm32` | **`2,261 B` raw / `838 B` gz** (`fraud.arb`: `1,212 B` / `487 B`) | `0.27 ms` / 256-vec Node batch | `256/256` bit-identical |

- TLA+ quiescence proved (`5` states, `4` edges, `WF_vars`) + Lean 4 contradiction-freedom (`4` theorems, `0` CST errors via `gotreesitter/grammars/lean`); cyclic `Ping`/`Pong` and overlapping `AllowMid`/`DenyHigh` contradictions both caught.

### 2.3 Alef Structured Concurrency (`par`, `chan<T>`, `alt`) Across 3 Backends

- **`emit/c23`** (`<pthread.h>` + `<stdatomic.h>`, zero-alloc `42/42` `ftlc --facts`): `alef_pipe.kd` (`28,864 B`, `1.707 ms`), `alef_fanin.kd` (`29,568 B`, `528 µs`), `alef_alt.kd` (`33,728 B`, `554 µs`); `hello_cell.kd` stays `1,280 B` (concurrency excluded).
- **`emit/gopkg`** (`sync.WaitGroup` + `chan` + `select`, `sync` imported only when `ParBlock` used): 50 trials `-race` + `NumGoroutine()` leak check PASS; pure leaves remain on `NOSPLIT` Plan 9 `.s` AVX2.
- **`emit/js`** (tree-shaken `__KudaChan` + `__kudaAlt`, async/await): `3,350 B` raw / `1,187 B` gz minified in Node v26.12.1; `nav_loader.min.js` stays `1,417 B` / `796 B` gz; `putFid` sparse-slot `activeHandles` bug fixed.

### 2.4 Generics, `@derive`, Multi-File Packages & Stdlib

- `frontend/`: generics monomorphization (`Box__i64`, `Either__i64__bool`, `pick_max__f64`) -> `960 B` static ELF (`9.82 ms`); real `@derive(Eq, Wire, Debug, Json)` -> `3,968 B` zero-alloc ELF (`14.66 ms`).
- `pkg/` + `stdlib/`: 7/7 embedded `.kd` modules (`core`, `decimal`, `plan9`, `scene3d`, `sci`, `web`, `wire`) `0` CST/check errors; `.kuda/cache/` `45.05 ms -> 8.89 ms` (`5.07x` speedup).

### 2.5 Enterprise COBOL & Fortran Migration (`legacy/`)

- COBOL: `BANKLEDGER` (`EVALUATE`, `PERFORM THRU/VARYING`, `OCCURS 4`, `ROUNDED ON SIZE ERROR`, `REDEFINES`) `1,200/1,200` + `11` Lean 4 theorems (`LeanCSTValid=true`); `TIERFEE` `1,200/1,200`.
- Fortran 90/95: `MODULE KudaMath::SCALE_SLICE` (assumed-shape, 1-based slices, strided `DO`, `WHERE`) `1,200/1,200` (`max_abs_err=0.000e+00`, `3` AVX2 loops) + `5` Lean 4 theorems; `SELF_MASK_FLIP` `1,050/1,050`.

### 2.6 Compile-Time `@grad` MIR Autodiff & `/gpu` ML Compute (`std/sci/RESULTS.md`)

- **5/5 `@grad` `.kd` functions** (`rosenbrock_grad`, `logreg_loss_grad`, `mlp2_scalar_grad`, `piecewise_loss_grad`, `unroll_tanh4_grad`): `ftlc --facts` **`allocates: null`**, `wasm32` **`6,916 B` raw / `0` imports**, **`max_fd_err = 7.754e-09`**, **`max_native_vs_wasm_err = 2.842e-14`**.
- **`/gpu` ML Compute (`Q8_0` MatVec & tiled `SGEMM`)**: WGSL (`naga`), GLSL 450 -> SPIR-V (`glslangValidator -V` + `spirv-val`), MSL UMA parity, WebGL2 Elio Gather (`q8_0_matvec` `765 B` `RGBA32F`), `FrameGraph` transient aliasing (`17,408 B -> 16,896 B`), `MockGPU` `0` leaks, `Q8_0` diff `1.144e-05` & `SGEMM` diff `5.722e-06` vs AVX2 Plan 9 `.s`.

### 2.7 Scientific & 3D Kernels (`GOMAXPROCS=1`, `0 B/op`, `0 allocs/op`)

| Kernel | Pure-Go | Plan 9 `.s` AVX2+FMA | Native `ftlc -O3` |
| :--- | ---: | ---: | ---: |
| `SGEMM 256×256` (`f32`) | `7.63 GFLOP/s` | **`86.04 GFLOP/s`** | **`91.73 GFLOP/s`** |
| `DGEMM 128×128` (`f64`) | `6.95 GFLOP/s` | **`41.34 GFLOP/s`** | **`42.94 GFLOP/s`** |
| `Q8_0` MatVec `4096×1024` | `3.26 GB/s` | **`21.39 GB/s`** | **`27.72 GB/s`** |
| `FFT-4096` (`complex128`) | `51.7 µs` | **`30.9 µs`** | **`27.5 µs`** |
| `Cholesky 128×128` (`DPOTRF`+`DPOTRS`) | `135.3 µs` | **`97.9 µs`** | **`72.3 µs`** |
| `Philox4x32-10` (64 KiB) | `0.41 GB/s` | **`3.73 GB/s`** | **`4.91 GB/s`** |
| 2-Layer MLP Fwd+Bwd (`32→64→8`, `B=16`) | `38.6 µs` | **`24.3 µs`** | **`18.7 µs`** |
| `scene3d` 16K BVH + 16K Skin + 11.3K Draw Sort | `2.04–2.26 ms` (GoSX TS: `10.7–13.9 ms`) | **`1.22–1.35 ms`** | **`0.75–1.17 ms`** (`wasm32`: **`0.69–1.16 ms`**) |

---

## 3. Phase 6 Enterprise Tooling, Reproducibility & Fuzzing Scorecard

| Area | Package / Command | Verified Result |
| :--- | :--- | :--- |
| Reproducible `c23` ELF | `attest` (`hello_cell` / `workspace_demo`) | Byte-for-byte identical SHA-256 across distinct dirs (`1,280 B` `bfd95b19...7d18` / `2,176 B` `01b85f7a...3cf`) |
| Reproducible `gopkg` | `attest` + `emit/gopkg` (`gopkg_kernel`) | `8/8` files identical incl. `gopkgkernel.kdreceipt.json` (`6,160 B`, `sha256=5b563518...30b`), `18/18` GoDoc (`warnings=0`), `8` `NOSPLIT` kernels, `vzeroupper_ok=true` |
| Reproducible `wasm32` & `js` | `attest` (`gosx_island`) | `wasm32` `1,089 B` (`a8187af5...b8b`), `js(esm)` `231 B` (`e97f0352...d35`), `js(bridge)` `10,876 B` (`beb2abc3...579`) |
| Supply-Chain Attestation | `kuda build --attest` / `verify-receipt` | SLSA v1.0 (`*.slsa.json`) + CycloneDX 1.5 (`*.cdx.json`) + `AuditELF`/`AuditWASM`/`AuditJS`/`AuditGoPkg`; 1-byte tamper rejected |
| LSP 3.17 + Editors | `lsp/`, `editors/{vscode,neovim,zed}` | All 12 core LSP 3.17 capabilities + `acid/inspect`, `highlights.scm` semantic tokens, UTF-16 & cross-file rename; `5/5` `-race` PASS |
| MCP Server | `mcp/`, `kuda mcp` | MCP `2025-03-26` zero-dep stdio (newline + `Content-Length`), `21` tools, `16` resources (`14` `kuda://stdlib/*`), `4` prompts |
| Diagnostic Catalog | `frontend/diag_catalog.go`, `kuda explain-error` | **`99/99` (`100%`)** emitted `KDxxxx` codes documented across `frontend`/`pkg`/`check`/`emit`/`kdm`/`lint`/`verify` (incl. `KD4401`); all `GoodExample` snippets verified |
| Crash-Resistance Fuzzing | `frontend/`, `pkg/`, `dsl/arbiter/` (`3s` each) | **`473,555` total execs, `0` panics/crashes** (`2,659` frontend, `309,377` manifest, `161,519` Arbiter) |

---

## 4. Phase 7 Deep Primitives, `.kdm` Kuda Markup & Hardened Web

| Area | Package / Command | Verified Result |
| :--- | :--- | :--- |
| `.kdm` Kuda Markup SSR | `kdm/` (`BenchmarkSSRStaticFragment`) | **`4.839 ns/op` \| `0 B/op` \| `0 allocs/op`**; static page `client_js=0 B`, `client_wasm=0 B`, `script-src 'none'` |
| `.kdm` `@island` WASM32 | `kdm/`, `kuda web-build examples/app.kdm` | `Counter.wasm`: **`866 B` (`examples/app.kdm`) / `906 B` (test)**, `0 B` client JS, `sha384-` SRI, 1,008 live Node `GSXM` events |
| Plan 9 `rfork` / `bind` C23 | `emit/c23/` (`ftlc -O3 --facts`) | `rfork` iso `11,840 B` / `bind` union `11,200 B` / SIMD+str+arena `22,464 B` (`zero_alloc=true`); `hello_cell.kd` stays **`1,280 B`** |
| `wasm32+simd128` Primitives | `emit/wasm32/` | `2,079 B` (`0` host imports, `0xFD` `simd128` + `str::*`/`?T`/`arena::*`/`money_mul_bps`); `rfork` host `305 B` |
| Static Contracts + `rfork` | `verify/contracts.go`, `kuda verify` | `PROVEN_STATIC` / `COUNTEREXAMPLE` / `RUNTIME_GUARD_REQUIRED`, `VerifyNamespaceAttenuation`, Lean 4 CST-valid export |
| OWASP `std/web` + `emit/js` | `std/web/`, `emit/js/` | `66` URL + `8` attr + `11` CSS vectors blocked, `blockedSinks >= 22`, `deniedCaps >= 5`, `Object.prototype` immune, `AuditA11y` 7/7, WCAG AA |
| Standalone `go.mod` | `go.mod` / `go.sum` | **0 `replace` directives** (`gotreesitter v1.0.0-rc.4` + `cells v0.5.0`) |

---

## 5. Phase 8 Mathematically Verifiable Frontend Components (`kdm/verify.go`)

| Proof / Artifact | Target | Verified Result |
| :--- | :--- | :--- |
| Verified `Checkout` (`examples/verified_checkout.kdm`) | `kuda verify` + `kuda web-build --verify` | `verified=true`, `states=21`, `edges=35`, `exhausted=true`, `DAGValid=true` (`depth=1`), `4/4` `@invariant`, `2/2` `@ensures(old(...))`, `1/1` `@eventually` (`@fair(on_ok)`/`@fair(on_err)`), `0` dead handlers, **`6.33 ms`** total |
| `Checkout.wasm` + `.kdmproof.json` | Freestanding `wasm32` + SRI | **`1,277 B` raw**, `0 B` client JS, `sha384-` SRI bound into `Checkout.kdmproof.json`, live Node parity (`opens=8, clunks=8, arena_ok=true`) |
| TLA+ & Lean 4 Proof Artifacts | `Checkout.{tla,cfg,lean}` | TLC-ready `.tla`/`.cfg` (`6ded298f...`); Lean 4 `.lean` (`d3eca57a...`, `LeanCSTValid=true`, `0` CST errors via `gotreesitter/grammars/lean`) |
| Negative Build Gate (`--verify`) | Mutated `Checkout` (no `items > 0`) | **Refuses to emit `.wasm`/`.html`**, exits non-zero with `KD6008` trace `[init remove_item submit on_ok]` |
| Tooling Integration | `lsp/`, `mcp/`, `frontend/diag_catalog.go` | `lsp` `7/7` (live `KD6008` squiggles + proof hover), `mcp` `15` tools (`kuda_kdm_verify`), `diag_catalog` **`48/48`** (`100%`) |

---

## 6. Phase 9 Day-1 Dogfood Readiness (`v0.4.0`)

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Real Kuda CLI (`examples/kdgrep`) | `kuda build --no-cache examples/kdgrep` | **`6,400 B` static ELF**, **`allocates: null`**, `128.99 ms`, live `path:line: content` + `matches=N` + clean missing-file error |
| OS / FS / IO / Clock / Rand C23 | `emit/c23/os_io_test.go` (`#ifdef KD_NEED_OS_IO`) | `11,712 B` static ELF, **`zero_alloc=true`**, `-O0 == -O3`; `hello_cell.kd` stays **`1,280 B`** |
| Expanded Pure-Kuda `stdlib/` | `stdlib/{core,decimal,sci,wire}.kd` | `core` `20`, `wire` `17` (`crc32_ieee=0xcbf43926`, `uvarint`), `decimal` `19`, `sci` `24` fns; `4,736 B` live ELF **`zero_alloc=true`** |
| Live `.kdm` Server (`devserver/`) | `kuda dev` / `kuda serve` | Per-request Nonce CSP L3, COOP/COEP, `Checkout.wasm` **`1,277 B`** + `sha384-` SRI + `ETag 304`, `/_kuda/proof.json`, `/webmcp.json`, SSE hot-reload, fail-closed `409 Conflict` & `KD6008` overlay |
| Verified `web` Template | `kuda new webapp --template=web` | `src/app.kdm` (`diags=0`, `states=11`, `edges=30`, `lean_cst_valid=true`, **`880 B` `Counter.wasm`**, `0 B` client JS, `7.23 ms`) |
| `kdm` Lean 4 `≠` & Fail-Closed | `kdm/verify.go` | Emits propositional `≠` (`c6734ccc...`, `0` CST errors); `proof.Verified` strictly gated on `LeanCSTValid` |

---

## 7. Phases 10–12 Multi-Platform Builds, Concurrency Budgets & Full-Stack `.kdm`

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Native C23 4-Compiler Parity (`linux/amd64`) | `emit/c23/cross.go` (`examples/kdgrep`) | `ftlc` **`6,400 B`** (`14 ms`, `zero_alloc=true`), `zig cc` musl `866,896 B`, `clang 18` `17,416 B`, `gcc 13` `17,384 B` — **100% identical stdout & exit 0** |
| Native 6-Platform Matrix + `AuditBinaryAuto` | `kuda build --platform=... --attest` | `15/15` `AuditBinaryAuto` `OK == true` (`dt_needed_count=0` Linux, `nx_compat=true & dynamic_base=true` Windows PE32+): `kdgrep` `linux/amd64` `6,400 B`, `linux/arm64` `897,000 B`, `darwin/arm64` `50,992 B`, `windows/amd64` `173,056 B` (`SHA256SUMS` + SLSA/SBOM in `1,049 ms`) |
| Zero-C `portable-go` (9 Targets) | `emit/portable/` (`--cc=portable`) | `9/9` targets (`linux`/`darwin`/`windows` × `amd64`/`arm64`, `freebsd/amd64`, `plan9/amd64`, `wasip1/wasm`, `~86–192 ms`), byte-for-byte reproducible (`a334ec84...`) |
| Phase 11 Concurrency & Budgets (`emit/c23`, `verify/`) | `examples/concurrent_pipeline.kd` | **`32,768 B` static ELF**, **`allocates: null`**, `deadlock_free=true`, `budgets ok=true peak_arena=16384B max_threads=4`, **`PIPELINE_OK counter=1000 cpus=20 mapped=31B written=31B rss=90112B cancelled=true`**; `alt` `timeout(15ms)` **`15.09 ms`**; disk cap `err=28` (`ENOSPC`) |
| Phase 11 Cross-Backend Parity | `emit/portable/`, `emit/gopkg/` | `portable` `6/6` cross-compile + live exec; `gopkg` `atomic`/`cancel`/`timeout` `-race` + `AuditGoPkg` `OK=true, warnings=0` |
| Multi-Route `.kdm` + CSRF `@action` + Hydrator | `examples/fullstack_kdm/`, `emit/js/kdm_hydrate.go` | `5` routes/components (`diags=0`), static `/` **`0` `<script>`** + `script-src 'none'`, CSRF `403` vs `200`/`303`, `/checkout` **`1,297 B`** `Checkout.wasm` (`states=21, lean_cst_valid=true`), `kdm_hydrate.min.js` **`1,391 B` raw / `897 B` gz** (`AuditJS` `0` findings, live Node clicks `innerHTMLCalls=0`) |

---

## 8. Phase 13 Eos-over-Kuda (`dsl/eos`), TurboQuant (`std/turboquant`) & `@fsm` State Machines

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Eos-over-Kuda Corpus & 6-Target Compile | `dsl/eos/`, `kuda eos compile examples/score.eos` | **`19/19` (`100%`)** real Eos corpus parsed & lowered; `score.eos`: `ptx=2,211 B` (`sm_90`), `msl=1,233 B`, `glsl=1,496 B` (`spirv-val`), `wgsl=1,597 B` (`naga`), **`c23_elf=3,840 B` (`zero_alloc=true`)**, **`wasm=1,428 B` (`818 B` gz)**, `11` Lean 4 theorems (`41.95 ms`); flagship: `4,416 B` ELF, `8` AVX2 kernels (`613 ns` Q8, `575 ns` Q4, `150.8 ns` RMSNorm, `100.7 ns` SiLU, `0` allocs), `@grad` LoRA `1.74e-11` vs FD |
| TurboQuant (`arXiv 2504.19874`) | `std/turboquant/`, `stdlib/turboquant.kd` | `1..8`-bit Lloyd-Max + FWHT + 1-bit QJL; `2.5-bit` `SplitIPQuantizer` **`1.88x` lower RMSE** (`81.26` vs `152.86`); `KVCachePage` **`7.31x` compression** (`cos=0.995935`); `MSEScorePrepared128_4Bit` **`94.60 ns/op | 0 allocs/op`**; WGSL `naga` + SPIR-V `3,076 B` `spirv-val`; `std::turboquant` **`4,544 B` ELF `zero_alloc=true`** |
| First-Class `@fsm` State Machines | `frontend/fsm.go`, `verify/fsm.go`, `examples/fsm_tx.kd` | `KD2701`–`KD2703` (`53/53` catalog); `896 B` static ELF `zero_alloc=true` (`TxState` test); `fsm_tx.kd`: `TxState` `verified=true`, `0` dead ends / trap SCCs, TLA+/Lean 4 CST-valid/Mermaid `stateDiagram-v2`, **`FSM_TQ_OK states=4 term=true fwht0=10 packed=2B sdot=64`** |
| MCP Integration | `mcp/` (`kuda_eos_verify`) | **`16` tools** (incl. `kuda_eos_verify`), **`8` `kuda://stdlib/*` resources** (incl. `turboquant`), `KD2701`–`KD2703` fallback docs |

---

## 9. Phase 14 (`v0.5.0`) Language Maturity, MIR Optimizer, `lint`, `kuda.lock`, `[workspace]` & Self-Host `@fsm`

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Strictly `GLR=0` Grammar | `grammar/kuda.bin` | **`21,707 B`**, `states=931`, `symbols=265`, **`glr_conflicts=0`**; `emit/c23parser` **`100/100` CST parity** (`58.37 MB/s`, `21,885 files/s`) |
| `[CONST]T`, Receiver Methods & `alt timeout` | `examples/phase14_maturity.kd`, `emit/c23/` | `diags=0` (`2.70 ms`), **`PHASE14_OK total=100 timeout=7`**; `frontend` test `6,016 B` ELF `zero_alloc=true`; `Buf.{ items: xs }` fixed across all 4 C compilers (`ftlc` `3,072 B` `zero_alloc=true`, `zig`, `clang`, `gcc`) |
| Pure Typed MIR Optimizer (`--mir-opt --opt-dce`) | `ir/opt.go`, `kuda build` | Differential C23 + live Node WASM32 parity: **`314 B -> 174 B` (`-44.6%`)** in `ir/opt_test.go`; CLI smoke **`127 B -> 90 B` (`-29.1%`)** |
| Watch-Out Guards & Linter | `lint/`, `kuda lint --arch`, `mcp/` | `KD7001`–`KD7004` + `KD7010`–`KD7014`; `AuditRepoArchitecture` `errors=0 warnings=0`; **`64/64`** `KDxxxx` catalog; **`17`** MCP tools (`kuda_lint`) |
| `kuda.lock` & `[workspace]` | `pkg/{lockfile,workspace}.go`, `kuda lock` | Byte-for-byte deterministic `kuda.lock`, fail-closed `KD5010` tamper detection, `KD5011`/`KD5001` workspace checks, shared `.kuda/cache/` |
| Self-Host Stage-3 (`selfhost/compiler.kd`) | `4,974` LOC (`170,650 B`) | `stage2.c == stage3.c`: **`308,458 B`** (`336bebff...`), `stage2 == stage3` ELF: **`140,096 B`** (`2175751d...`), **`82/82` zero-alloc**; compiles `@fsm`+grep CLI to **`5,952 B` zero-alloc static ELF** |

---

## 10. `v0.6.0` Systems, Safety & Verification

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Systems Showcase | `examples/systems_showcase.kd` | **`1,408 B` static ELF**, **`allocates: null`**, `lint --strict` `0/0`, `SYSTEMS_SHOWCASE_OK` + LIFO `DROP 2 / DROP 1` |
| Freestanding Zero-Libc & 10k Fibers | `emit/c23/{freestanding,fiber_sched}.go`, `verify/freestanding.go` | Freestanding ELF: `ftlc` **`704 B` `zero_alloc=true`**, `gcc` `5,200 B`, `clang` `5,400 B` (`dt_needed=0`); **10,000 cooperative fibers**: **`8,704 B` ELF `zero_alloc=true`**, `yields=1038335`, `overflows=0` |
| Function-Level CAS | `pkg/cas.go` | 20-fn module: cold `3.35 ms` (`0/20`), warm `0.88 ms` (`20/20`), single-fn edit **`0.87 ms` (`19/20` hits)** |
| Supply-Chain Firewall & `.kdmod` | `pkg/{audit,modverify}.go`, `kuda audit`, `kuda mod` | `kuda.lock` v2 capability/unsafe/budget/shareable firewall (`KD4305`/`KD4306`); Ed25519 `.kdmod` rejects `build.rs` trojans |
| Pure-Kuda Stdlib Expansion (`11/11`) | `stdlib/{collections,netplay,media}.kd` | `collections` **`6,208 B` ELF `zero_alloc=true` / `4,120 B` WASM** (`0` imports); `netplay` **`624 B` WASM** + WebRTC bridge **`3,055 B / 1,307 B gz`** (`AuditJS=0`); `media` **`2,127 B` WASM** + WebCodecs bridge **`2,736 B / 1,016 B gz`** (`AuditJS=0`, LPC+Rice `4.59x` lossless, ADPCM `35.95 dB`, MDCT `1.29e-14`) |
| Tooling, Audit & Catalog | `lint/`, `mcp/`, `frontend/diag_catalog.go` | `AuditRepoArchitecture`: **`97` files, `errors=0 warnings=0`**; **`98/98`** `KDxxxx` catalog; **`21`** MCP tools, **`13`** resources (`11` stdlib + `2` core) |

---

## 11. `v0.7.0` — Stage-1 Pure-Kuda `kudac` CLI, PQC/Crypto/Math3D Stdlib, Default-On MIR Opt & Soundness Hardening

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Stage-1 Pure-Kuda `kudac/` CLI | `kudac/{gtsv3,ast,sema,ir,lower,pkg,emit_c23,emit_wasm32,emit_abi,emit_gopkg,main}.kd` | **`213,440 B` CLI ELF** (w/ mandatory `kd_trap` safety guards), **`152/152` zero-alloc**, **`133/133` pure passes zero ambient syscalls**, `126/126` CST parity (`34.22 MB/s`), `26/26` AST parity (`695` decls), O(F+L) local indexing, `.bss` **`15,635,120 B -> 13,405,872 B` (`-2,229,248 B`)**, **`5-way parity`** (`c23=5,687 B`, `wasm32=1,252 B` 0-import, `header=1,451 B`, `gopkg=4,050 B`, `go_kuda` -> `707,737,779,689` + `11,10`) |
| Post-Quantum & Crypto Stdlib (`14/14`) | `stdlib/{crypto,math3d,pqc}.kd` | `std::pqc` (`11,442 B`, `37` funcs): NIST FIPS 202 `SHA3-256`/`SHAKE256` exact, `256/256` ML-KEM NTT round-trip mod `3329`, `5,750 B` 0-import WASM, **`10/10` `@constant_time` core crypto funcs (`13` checked incl. helpers) pass with `0` `KD4401` violations**, `zero_alloc=true`; `crypto` `11,763 B` & `math3d` `10,797 B` (`lint=0`, C23 == WASM32) |
| Hybrid Signatures & Math Proofs | `pkg/hybrid_sig.go`, `frontend/laws.go` | `ed25519+wots-sha256` (RFC-8391 WOTS+ `w=16` `67` chains + 4-level Merkle, `KD4306` downgrade rejection); `@law` Lean 4 trait obligations (`5` theorems, `0` CST errors) + `@equiv_to` (`64` seeded vectors, counterexample caught at `x=17`) |
| Consumer-GPU AI & `22 B` TQ Wire | `dsl/eos/{placement,vram_budget}.go`, `std/turboquant/wire_tq.go` | `PlacementStrictDevice` fails closed; `8B Q4_K + TQ2.5` fits `32k` ctx on `8 GiB` (`1,212 MiB` headroom vs FP16 OOM); exact `22 B` `TQ\x00\x01` header (`0 allocs/op`, 22/22 byte-flip rejected) |
| 3D Rollback Showcase & Vulkan Guards | `examples/studio_3d_netplay.kd`, `scene3d/vulkan_linux.go` | 60-frame bit-exact Q16.16 rollback (`native == WASM32 1,737 B` `0` imports -> `926401214201409153,145408,101376,224448,48000`); `13` defensive Vulkan handle creation guards (`-race -count=3` clean) |
| `CheckElided`, Opt & Tooling | `emit/{c23,wasm32,abi,js,gopkg}/`, `pkg/`, `lint/`, `verify/`, `cmd/kuda/` | Live `CheckElided`: C23 `832 B -> 768 B` (`oob=exit 2`, `div0=exit 3`, `hello_cell.kd` still `1,280 B`), WASM32 `2,065 B -> 2,030 B`; `webrtc_bridge.js` `3,090 B / 1,333 B gz`; `emit/gopkg` **`31` AVX2 `.s` kernels**; `AuditRepoArchitecture` **`130` files clean**; **`99/99`** `KDxxxx` catalog; **`16`** MCP resources; default-on safe `ir.OptimizeModule` + auto `KD4401` gate |

---

## 12. `v0.8.0` — Swift/Go Clean-Break, Default M:N Work-Stealing Fibers, Stage-2 Fixed Point & 3-Way Zero-Go DDC

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Clean-Break Swift/Go Grammar & ASI | `grammar/kuda.bin`, `frontend/{asi,dotscope,soa}.go` | **`24,522 B` (`-672 B`), `1,073` states, `286` symbols, `glr_conflicts=0`**; `swiftgo_demo` `3,200 B` `zero_alloc=true`; `examples/wc_script.kd` matches `wc -lc README.md` (`120` lines, `17,275 B`); **`100/100`** `KDxxxx` catalog (`KD2050`); **`137`** arch-lint files clean |
| Default M:N Work-Stealing Fibers | `emit/c23/{fiber_sched,concurrency,parfor}.go` | Default `--runtime=fibers` (`--runtime=pthread` opt-in): `hello_cell.kd` exact **`1,280 B`**; single-worker zero-pthread **`10,880 B` (`379 µs`)**; `256` fibers `N=4` **`36,608 B` (`workers=4/4`, `steals=255`, `66/66 allocates:null`)**; **`10,000` fibers `N=4` `41,216 B` (`33.4 ms`, `steals=10,889`, `72/72 allocates:null`, `overflows=0`)** |
| Real `par for` & `guard` Elision | `emit/{c23,gopkg}/`, `verify/` | `10,000`-elem `par for`: fibers `36,288 B` (`62/62 allocates:null`), pthread `26,112 B` (`44/44 allocates:null`); `guard ... else` automatic elision: C23 **`832 B -> 768 B` (`-64 B`)**, WASM32 **`184 B -> 160 B` (`-24 B`)**, explicit traps **`2 -> 0`** |
| Stage-2 Fixed Point & 3-Way Zero-Go DDC | `kudac/`, `bootstrap/ddc/`, `scripts/bootstrap_zero_go.sh` | `kudac --unit`: **`kudac2 == kudac3 == 174,912 B` (`129/129` zero-alloc, `8/8` SHA-256)**; `kudac/{lint,fmt,verify}.kd` (`std.pqc checked_ct=10 violations=0`); **9/9 SHA-256 DDC (`go` blocked)**: `ftlc 0.4.23` **`562 ms` (`174,912 B`)** == `gcc 13.3.0` `9.63 s` (`271,080 B`) == `clang 18.1.3` `5.99 s` (`239,024 B`); `pkg_by_s3.c` `PKG_OK` |
| Cached Scripting, K8s & VM Bridge | `cmd/kuda/`, `k8s/`, `mcp/`, `dsl/vmbridge/` | Script cache (`0700`): **`cold 15 ms -> warm 3.7 ms` (`1,664 B`)**; `kuda k8s emit` + MCP tool #22 (`22` tools / `16` resources); `dsl/vmbridge`: **`1.14 ns/op` Plan 9 `.s`** vs `698 ns/op` Go VM (`0 allocs/op`); **`41/41`** tested packages `-race` PASS |

---

## 13. `v0.9.0` — Semantic Consistency, 7-Lane Target Parity, `std.{text,json,path}`, Composable `.kdm`, 5-Language Corpus & Native Toolchain

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Checker/Build Parity | `frontend/`, `check/checker_build_parity_test.go` | `9` silent `ir.TyAny`/`Host*` fallbacks removed; **`29/29`** valid corpus + **`30/30`** negative fixtures agree (`0` pass-throughs); **`102/102`** `KDxxxx` catalog; **`151`** arch-lint files clean |
| 7-Lane Cross-Target Parity | `parity/target_parity_test.go` | **`98/98` bit-exact** (`14` cases incl. LIFO `defer` + OOB/div0 traps × `c23_o3_fibers_opt`, `c23_o0_unopt`, `c23_o3_proof_opt`, `wasm32_node`, `gopkg_asm`, `gopkg_purego`, `miri`) |
| Everyday Pure-Kuda Stdlib (`17/17`) | `stdlib/{text,json,path,collections}.kd` | `ftlc -O3 --facts` (`allocates: null`) == live `0`-import WASM32: `std.text` `7,289 B`, `std.json` `10,329 B`, `std.path` `6,539 B`, `std.collections` `6,017 B` |
| Composable `.kdm` & `examples/kuda_board/` | `kdm/`, `devserver/kuda_board_test.go` | `BoardWidget.wasm` **`1,380 B`**, `Checkout.wasm` **`1,299 B`**, `13/13` fail-closed diagnostics; `kuda_board` (`0` `node_modules`): **`BoardControls.wasm` `1,752 B` / `932 B` gz**, **`TaskFlow.wasm` `1,501 B` / `851 B` gz**, SSR `/` `1.55–2.01 ms`, `/tasks/42` `517–639 µs`, `/stats` `572–601 µs` (`0 <script>`) |
| 5-Language `gotreesitter` Corpus | `corpus/corpus_test.go` (`kudac/gtsv3.kd`) | **`49,536 B` ELF `allocates: null`**, **`60/60`** exact CST/FNV-64a parity: `json` `12/12` (`30.29` vs `19.53 MB/s`, **`1.55x`**), `ini` `12/12` (`43.54` vs `18.85 MB/s`, **`2.31x`**), `dot` `12/12` (`23.64` vs `15.66 MB/s`, **`1.51x`**), `csv` `12/12` (`22.65` vs `13.21 MB/s`, **`1.71x`**), `kuda` `12/12` (`39.47` vs `41.99 MB/s`, **`0.94x`**) |
| ARM64 & Apple Silicon M:N Fibers | `emit/c23/{fiber_sched,mn_fibers_cross_test}.go` | **`8/8`** `zig cc -Werror` cross-compile + `attest` audit (`w=1,4` × `{linux,darwin}/{amd64,arm64}`, `dt_needed=0` Linux); BTI & M1 disassembly clean; `hello_cell.kd` exact **`1,280 B`** |
| Native Pure-Kuda `kudac` CLI | `kudac/{cli_main.kd,cli_parity_test.go}` | **`258,432 B` (`252.4 KiB`)** vs Go **`31,450,328 B` (`30,713.2 KiB`, `121.7x` smaller)**, `134` pure funcs (`33` corpus files): `check` **`1.23 ms / 2,524 KiB`** vs `9.01 ms / 36,772 KiB`; `lint` **`1.15 ms / 2,364 KiB`** vs `6.03 ms / 29,700 KiB`; `fmt` **`1.18 ms / 2,364 KiB`** vs `6.07 ms / 28,948 KiB`; `verify` **`1.16 ms / 2,364 KiB`** vs `8.87 ms / 35,268 KiB`; `build` *(C23 vs exe)* **`1.37 ms / 2,364 KiB`** vs `14.22 ms / 48,036 KiB` |
| Native Pure-Kuda `doc` & `test_runner` | `kudac/{doc,test_runner}.kd` | **`112,960 B` ELF**, `57/57` zero-alloc; `17/17` stdlib docs (`263` `pub` items, exact Go AST parity); `9` discovered tests -> live zero-alloc harness (`6/1/2`) |
| Native Pure-Kuda LSP & MCP Servers | `kudac/{lsp,mcp}.kd` | **`kudac_lsp`**: **`126,400 B` ELF**, `79` zero-alloc (`194/194` pure pre-inline), **`0.106–0.120 ms`** mean RPC (50 live calls); **`kudac_mcp`**: **`156,480 B` ELF**, `84` zero-alloc (`213/213` pure pre-inline), **`0.093–0.102 ms`** mean RPC (`5` tools, `std.pqc` `ct_checked=10 violations=0`) |

---

## 14. `v0.10.0` — Pure Go Capitalization, Native `net`/`fs`, `33/33` CLI Parity, Zero-Go Tarball & 8-Language Corpus

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Grammar, Capitalization & Layout | `grammar/kuda.bin`, `pkg/resolver.go` | **`24,885 B`, `1,084` states, `292` symbols, `glr_conflicts=0`**; `215` `stdlib/*.kd` exports PascalCased (`0` collisions); **`104/104`** `KDxxxx` catalog (`KD5004`/`KD5005`); `hello_cell.kd` exact **`1,280 B`** |
| Native Fiber `net.*` & Durable `fs.*` | `emit/c23/net_fs_runtime.go`, `frontend/net_fs_test.go` | `22` zero-alloc builtins (`23/23` `KD4201` parity): WAL + TCP **`14,720 B`** `zero_alloc=true`; concurrent M:N fiber TCP echo + timeout **`42,816 B`** `zero_alloc=true`; immediate `kd_fiber_suspend` canary trap PASS |
| Exhaustive `.kdm` Linker & Lean 4 | `kdm/{compose,client,verify}.go` | **`35/35`** `ir.Expr` + **`26/26`** `ir.Stmt` exhaustive fail-closed; rich island **`1,283 B`** (`LeanCST=true`, `axiom rich_CanStep : Int -> Bool`); `Checkout.wasm` exact **`1,299 B`** |
| Native `kudac 0.10.0` CLI Oracle Parity | `kudac/{cli_main.kd,cli_parity_test.go}` | **`33/33`** `check` / strict `lint` / `verify` / `fmt --check` agreement + **`33/33` byte-exact `fmt`** (`.bss -8,192 B`); **`275,520 B`** ELF vs Go **`31,657,288 B` (`114.9x` smaller)**; peak RSS **`2,364 KiB`** vs `33,308 KiB`; **`145`** pure funcs (`allocates: null`); `KD4301` paren/ref bypasses closed |
| Stage-2 Fixed Point & LSP/MCP | `kudac/` | **`kudac2 == kudac3 == 178,880 B` (`132/132` zero-alloc)**; `kudac_lsp` **`133,952 B`** (`86` zero-alloc, `208` pre-inline, **`0.091 ms`** RPC); `kudac_mcp` **`171,776 B`** (`96` zero-alloc, `235` pre-inline, **`0.071 ms`** RPC); `doc`+`test_runner` `17/17` stdlib (`263` items) |
| Zero-Go `stage0` Tarball & 3-Way DDC | `scripts/release_zero_go_tarball.sh`, `bootstrap/ddc/dist_test.go` | Reproducible **`211,023 B`** archive (`SHA-256 b2cd1b66...`), **`9/9`** bit-exact 3-way DDC (`ftlc == gcc == clang`, `go` blocked exit `127`, `PKG_OK`) |
| Zero-Copy `gtsv3.kd` & 8-Language Corpus | `kudac/gtsv3.kd`, `corpus/` | **`-1,048,576 B` (`-1.0 MiB`) `.bss`**; `c` (`1,088,734 B`, `2,015` states, `360` syms, `725,400` cells); **`96/96`** exact CST/FNV-64a parity across `json`, `ini`, `dot`, `csv`, `json5`, `graphql`, `c`, `kuda` (`allocates: null`, `-race` ratios: `json 40.31x`, `ini 55.28x`, `dot 38.97x`, `csv 56.28x`, `json5 57.29x`, `graphql 46.56x`, `c 61.99x`, `kuda 19.38x`) |

---

## 15. `v0.10.2` — Zero-Alloc Linux `epoll` + `eventfd` Fiber Netpoller

| Workload (`32` clients × `16` echoes, median of `5 × 64` RTTs) | Workers | RTT | Throughput | `allocates: null` |
| :--- | ---: | ---: | ---: | ---: |
| Previous `250 µs` timer polling floor | `1–4` | `>= 250 µs` | `~3,145–3,193 ops/s` *(DeltaDB RESP3 `GET`)* | yes |
| Loopback TCP (`epoll` + `eventfd`) | `1` | **`6.28 µs`** | **`159,197 ops/s`** | **`67/67`** |
| Unix socketpair (`epoll` + `eventfd`) | `1` | **`4.00 µs`** | **`249,707 ops/s`** | **`67/67`** |
| Loopback TCP (`epoll` + `eventfd`) | `4` | **`28.96 µs`** | **`34,533 ops/s`** | **`116/116`** |
| Unix socketpair (`epoll` + `eventfd`) | `4` | **`14.81 µs`** | **`67,535 ops/s`** | **`116/116`** |

Non-regression invariants: `hello_cell.kd` exact **`1,280 B`** (`zero_alloc=true`, zero netpoller code emitted), `10k` fibers **`42,432 B`** / **`41,344 B`** (`72/72` `allocates: null`).

---

## 16. Reproduction

```bash
make build
./dist/kuda doctor
./dist/kuda cell-run examples/hello_cell.kd --cap9p --diff-opt
./dist/kuda bootstrap
GOWORK=off go vet ./...
GOWORK=off go test -race -count=1 ./...
```
