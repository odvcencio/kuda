# Benchmarks

For interactive graphics, run [Dock 07 or High Pass](bench/scene3d/live/README.md) at 2560 × 1440. The [frame pacing guide](bench/scene3d/live/README.md#check-frame-pacing) explains how to compare GPU time, browser callbacks and the number of frames that finish on a 120 Hz schedule. The schedule alone cannot tell you how many frames reached the display.

This page has three parts: the one-command flagship showcase, sizes that you can measure yourself in a minute, and a record of measurements from earlier versions.

## One-command flagship showcase

Run six live workloads from the repository root with a single pure-Kuda command (no Go, no shell scripts, no Python):

```sh
kuda run bench/flagship -- /abs/path/to/kuda
kuda run bench/flagship -- /abs/path/to/kuda --json
```

See [bench/flagship/README.md](bench/flagship/README.md) for methodology, pass criteria, and limits. Pass the same compiler binary to both `kuda run` and `-- /abs/path/to/kuda` so the in-process crypto benchmarks match the reported compiler version and digest.

Measured on commit `2d895410` (post-`v0.25.0` Tracks 1–3) with `kuda 0.25.0 (pure-Kuda native compiler, linux/amd64)` (`sha256:dd118f8cea5a6743eb73396af3ba2d44a8a2155b5684a1b4835ef68d00fd86c4`, `17,964,093` bytes), `Linux 6.18.58.1-microsoft-standard-WSL2 x86_64`, `Intel(R) Core(TM) Ultra 9 285` (concurrent background load present):

| # | Workload | Measurement | Artifact / Verification | Status |
| --- | --- | --- | --- | --- |
| 1 | Tiny static exe & warm-cache launch | 158.60 us median (129.90–305.90 us, w=3, n=25) | 730 B ELF, 7.68 ms build median (n=3), checksum `0x79645822833efea0` | PASS |
| 2 | Self-hosted compiler (`kudac/standalone`) | 2141.0 ms compile (single run) | 17964093 B binary (startup `version` OK=true) | PASS |
| 3 | Sealed streaming LRAT (`examples/lrat`) | 17104 B ELF (< 200 KiB: true), 205.46 MB/s (4571048 B in 22.2 ms), peak RSS 4728 KiB, live 65540/262144 clauses | 18.8 ms build median (n=3), facts 28109 B, seal 1789 B, receipt OK=true, valid exit 0, invalid exit 1 | PASS |
| 4a | Verified bounds (`examples/sci_interval_ad`) | verify PROVED: true (1 inv) | auto 13972 B / scalar 13908 B (parity=true), `kernel.wasm` 12393 B (sections=true, imports=0, exports=4) | PASS |
| 4b | Verified bounds & builds (`examples/verified_simd`) | verify PROVED: true (2 inv) | auto 2862 B / scalar 2929 B, `simd.wasm` 2824 B (sections=true, imports=0, exports=7) | PASS |
| 5a | `std.aead` ChaCha20-Poly1305 (16 KiB, n=512) | Seal 292.01 MB/s / Open 287.39 MB/s | round-trip OK=true, checksum `0xcc44a955258a1412` | PASS |
| 5b | `std.x25519` key exchange (n=128, distinct=128) | 1756.5 ops/s (72.87 ms total) | agreement verified, checksum `0xc6c93de449600d72` | PASS |
| 5c | `std.mldsa` ML-DSA-65 (n=16) | Sign 782.70 ops/s / Verify 5111.31 ops/s / derived Sign+Verify 678.76 ops/s | checksum `0x8e00c42a1ffbbcbc` | PASS |
| 6 | Selena shader (`examples/selena/transport/path.sel`) | 4.5 ms compile median (n=3) | 100209 B total (WGSL 32095 B, Metal 34497 B, plan 33617 B, valid=true) | PASS |

On-demand bundled library checking (`#719`, `--no-cache --time`, median of 3 runs, bit-exact parity; single-function synthetic probes importing one bundled stdlib module and calling one helper, matching the fixture style in `scripts/test_kudac_cache.kd`):

| Target | Reachable / Total lib funcs | Check (before -> after) | Total (before -> after) | Speedup (total) |
| --- | ---: | ---: | ---: | ---: |
| Synthetic `import std.selena` probe (1 call) | 1 / 1773 (0.06%) | 179 ms -> 32 ms | 191 ms -> 44 ms | **4.3x** |
| Synthetic `import std.render` probe (1 call) | 1 / 2339 (0.04%) | 220 ms -> 41 ms | 231 ms -> 57 ms | **4.1x** |
| Synthetic `import std.http` probe (1 call) | 1 / 166 (0.6%) | 12 ms -> 4 ms | 21 ms -> 13 ms | **1.6x** |
| `kudac/standalone` (`--bundle native.libs`) | 3597 / 4400 (81.8%) | 923 ms -> 1028 ms | 1999 ms -> 2271 ms | 0.88x (BFS overhead at high reachability) |

Multi-OS `.kfc` cache & parallel MIR codegen (`#718`, Linux host, bit-exact parity):

| Target | `.kfc` cold -> warm (1-fn edit) | `--jobs=1` -> `--jobs=4` (self) | Speedup |
| --- | ---: | ---: | ---: |
| `linux/amd64` | 32 ms -> 26 ms | 2252 ms -> 2032 ms | **1.11x** |
| `linux/arm64` | 22 ms -> 19 ms | 2834 ms -> 2302 ms | **1.23x** |
| `darwin/arm64` | 24 ms -> 22 ms | 2633 ms -> 2436 ms | **1.08x** |
| `windows/amd64` | fail-closed (no Windows MIR emitter) | fail-closed | exact |

Warm CoW fork server `kuda daemon` (`#720`, Linux amd64, bit-exact parity): `build --no-cache --daemon -o <out> examples/hello_cell.kd` `14.15 ms` cold vs `13.65 ms` warm `--daemon`; `check --daemon kudac` `1234.67 ms` cold vs `1222.05 ms` warm `--daemon`; `check --json --daemon examples/hello_cell.kd` `15.32 ms` cold vs `19.07 ms` warm `--daemon`.

Notes:

- Workload 1 reports warm-cache subprocess launch latency measured across `proc.run` (includes fork/exec/pipe/wait and the Linux runtime's wait polling).
- Workload 4 proves transpose-index bounds (`sci_interval_ad`) and SIMD batch-window bounds (`verified_simd`), not numerical correctness. WASM32 artifacts are structurally checked (magic, Type/Func/Export/Code sections, 0 imports) and are not executed in a WASM runtime.
- Workload 5 runs in-process (compiled by the outer `kuda run` compiler). `std.aead` uses decimal MB/s (`10^6` B/s) with a 16 B tag side array so `Open` verifies every tag in reverse; `std.mldsa` Sign+Verify is derived from separate Sign and Verify batches.

## Sizes you can measure now

Measured on 29 December 2026 with `kuda 0.19.0`. A build gives the same bytes every time, so you should get the same numbers from the same version. For the three programs in `examples/` on `linux/amd64`, v0.20.0 gives these numbers too. A compiler built from `main` gives other numbers in some rows, because its builds use the [intermediate form](kudac/standalone/README.md#compile-through-the-intermediate-form) unless you add `--mir=off`. Run these in a checkout of this repository:

```sh
kuda build -o app examples/hello_cell.kd
stat -c %s app
kuda build --platform=windows/amd64 -o app.exe examples/hello_cell.kd
stat -c %s app.exe
```

### By platform

Sizes in bytes:

| Program | `linux/amd64` | `linux/arm64` | `darwin/arm64` | `windows/amd64` |
| --- | ---: | ---: | ---: | ---: |
| `examples/hello_cell.kd`, prints two lines | 2,282 | 4,348 | 33,320 | 30,720 |
| `examples/wc_script.kd`, counts lines and bytes | 5,505 | 6,756 | 33,384 | 37,376 |
| `examples/kdgrep`, searches a file | 6,505 | 7,836 | 33,384 | 38,400 |
| `kudac/standalone`, the compiler | 8,462,967 | 8,006,780 | 8,091,560 | 8,527,360 |

Each file is complete. A Linux program is static and needs no other file.

### By build option

Sizes in bytes on `linux/amd64`. Add the option to `kuda build`:

| Option | What it adds | `hello_cell.kd` | `wc_script.kd` | `kdgrep` |
| --- | --- | ---: | ---: | ---: |
| none | | 2,282 | 5,505 | 6,505 |
| `--seal` | A filter for system calls | 3,392 | 6,880 | 7,880 |
| `--instrument=counts` | Counters for calls and loops | 3,664 | 6,929 | 7,937 |
| `--pprof` | A CPU profiler | 23,952 | 25,640 | 27,000 |
| `--tape` | Record and replay | 41,811 | 44,515 | 45,643 |

To see what each function of a program costs, run `kuda facts <file.kd>`.

## Earlier measurements

This part is a record. **Nothing below describes the compiler that you have now.** Commands, files and options in these tables may no longer exist.

### v0.16: the compiler written in Kuda

Measured with `v0.16`, released between 27 and 29 December 2026, on Linux/amd64 with an Intel Core Ultra 9 285. Other work ran on the machine at the same time. Each time is the best of 15 runs, or the best of 9 for the compiler. `gcc -O2` also used `-fno-tree-vectorize`.

| Program | Locals on the stack | Locals in registers | `v0.16` | `gcc -O0` | `gcc -O2` |
| --- | ---: | ---: | ---: | ---: | ---: |
| Prime sieve | 490 ms | 144 ms | 112 ms | 488 ms | 96 ms |
| Recursive Fibonacci | 226 ms | 112 ms | 30 ms | 160 ms | 21 ms |
| FNV hash over 1 MiB, 200 rounds | 307 ms | 145 ms | 145 ms | 327 ms | 146 ms |
| Matrix multiplication | 75 ms | 18 ms | 15 ms | 44 ms | 14 ms |
| The compiler compiling itself | 2,968 ms | 596 ms | 471 ms | — | — |

The [compiler manual](kudac/standalone/README.md) explains these numbers.

The rest of this page was measured with the Go-based compiler, versions `v0.1.0` to `v0.15.1`, on Linux/amd64 with an Intel Core Ultra 9 285 (AVX2 and FMA). The changelog dates `v0.1.0` to `v0.10.2` 26 December 2026. The tools were `go1.26.11`, `ftlc 0.4.23`, `node v26.12.1` and `naga 29.0.3`.

That compiler and its test programs are at the Git tag `bootstrap-go-archive`. You need that tag to repeat one of these measurements.

### Up to v0.15.1: commands and examples

| Command / Example | Measured Artifact Size | Measured Latency | Key Verified Properties |
| :--- | :--- | :--- | :--- |
| `kuda build --target=bin --diff-opt examples/hello_cell.kd` | `1,280 B` static ELF | `80–161 ms` | `allocates: null`, `-O0 == -O3` (`diff_opt=true`), zero concurrency runtime bloat |
| `kuda cell-run examples/hello_cell.kd --cap9p --diff-opt` | `1,472 B` static ELF | `10.6–83.1 ms` compile / `26.4–43.3 ms` Tier-1 exec | Tier-1 `linux-ns` (`cells-zygote`), Landlock ABI 7, `overlayfs`, `--network none`, 52-insn Seccomp (`416 B`), `cap9p` 9P2000.L (`zero_alloc=true`), `allocates: null` |
| `kuda build --target=gopkg --emit-parity-test examples/gopkg_kernel.kd` | `939 B` AVX2 `.text` (`4` `NOSPLIT` Plan 9 `.s` kernels) | `28.3–36.2 ms` | `CGO_ENABLED=0` `go vet` + 1,000-trial `.s == purego` parity + 16K `f32` dot product + `-race` + `wasip1/wasm` & `darwin/arm64` |
| `kuda build --target=wasm32 examples/gosx_island.kd` | `1,089 B` raw / `733 B` gz | `5.09 ms` | Freestanding `wasm32+simd128` (incl. `@derive` helpers), live Node `GSXM` `ABIVersion=5`, `0` leaked `Fid`s |
| `kuda build --target=js --nav-loader` | `2,034 B` raw / `1,093 B` gz | `0.91 ms` | Hardened same-origin `prefetch` + view-transition loader (>6x smaller than GoSX `13.1 KiB`) |
| `kuda web-build examples/web_3d_app.kd` | `16,061 B` raw / `6,779 B` gz (web+wasm) + `6,259 B` shaders | `7.81 ms` | XSS-safe SSR HTML, `1,245 B` `app.wasm`, `naga`-valid WGSL + GLSL 300 es + MSL, `zero_drift_ok: true`, live Node DOM + `/gpu` |
| `kuda scene-render --backend=vulkan --width=256 --height=256` | `196,623 B` P6 PPM | `16.88 ms` device | Standalone `scene3d` (`0` `std/web` deps), live Vulkan 1.3 (`llvmpipe`), `37,253/65,536` lit pixels (`56.8%`), `sha256=2a4fbea9...c80f3` |
| `kuda check examples/workspace_demo` | 2 pkgs, 15 fns | `5.37 ms` cold -> `4.91 ms` warm (`cache_hit=true`) | Multi-file `kuda.toml`, `std::core`, generics, `@derive(Eq, Wire, Json)`, `.kuda/cache/` |
| `kuda verify --include-tests --emit-tla --emit-lean examples/verify_wal.kd` | `.tla` + `.cfg` + `.lean` | `7.26–21.78 ms` | `3/3` hermetic `memfs::faulty` + `simclock::virtual` checks + TLC & Lean 4 export |
| `kuda emit-c23-parser` | `313,088 B` static ELF (`18,703 B` engine `.text`) | `124.5–185.7 ms` compile / `34.8–39.2 ms` parity | `100/100` exact CST S-expr parity (`828,785 B`, `sha256=1c70a0ac...56c1`), `0/16` allocs/syscalls |
| `kuda bootstrap` (`selfhost/compiler.kd`, `4,214` LOC) | `stage2 == stage3`: `253,095 B` C / `116,224 B` ELF | `2.16–2.36 ms` self-emit / `0.375 s` 3-stage | `FixedPointC=true`, `FixedPointBin=true`, `75/75` zero-alloc, `defer`/`arena`/units/`@requires`, novel `2,560 B` ELF OK |
| `kuda port cobol --verify --cases=1000` / `fortran` | `.kd` + `.c` + `.port-receipt.json` | `125–245 ms` | `1000/1000` oracle PASS (`max_abs_err=0.000e+00`, `zero_alloc=true`, Lean 4 CST-valid receipts) |

### Up to v0.4.0: self-hosting, Arbiter, tasks, ports and kernels

#### Self-hosting

- `stage1.c`: `485,766 B` (`1ad62564f91544d731485cfd7b846ebfec3062c7ceae32167aa65b42d3294d13`), `stage1` ELF: `118,208 B` (`fb2111ada0461a7948a808dc67cf2a94780063366d3f642f6bc20876edc2ca11`)
- `stage2.c == stage3.c`: `253,095 B` (`0543934da7b9f5e7e0dff8a172e201a5ffe8d779a41540b1b8ebbceda0a8830f`)
- `stage2 == stage3` ELF: `116,224 B` (`af0699e178b9b5d49197d7240f38eef68c7fa6c2e3e07f6d600f4a86440c5cc8`), `75/75` functions `allocates: null`

#### Arbiter rules (`payments_guard.arb`)

| Backend | Size | Latency | Parity (`256` vectors) |
| :--- | :--- | :--- | :---: |
| Native C23 (`ftlc -O3 --facts`) | `2,688 B` static ELF | `7.68 ns/eval` (eval+hash+expert) | `256/256` bit-identical (`allocates: null`) |
| `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2) | `1,830 B` `.text` (5 kernels) | `3.368 ns/op` (`0 B/op`, `0 allocs/op`) | `256/256` bit-identical |
| `CGO_ENABLED=0` GoPkg (`-race` pure Go) | pure Go | `3.445 ns/op` (`0 B/op`, `0 allocs/op`) | `256/256` bit-identical |
| Freestanding `wasm32` | `2,261 B` raw / `838 B` gz (`fraud.arb`: `1,212 B` / `487 B`) | `0.27 ms` / 256-vec Node batch | `256/256` bit-identical |

- TLA+ quiescence proved (`5` states, `4` edges, `WF_vars`) + Lean 4 contradiction-freedom (`4` theorems, `0` CST errors via `gotreesitter/grammars/lean`); cyclic `Ping`/`Pong` and overlapping `AllowMid`/`DenyHigh` contradictions both caught.

#### Tasks and channels on three back ends

- `emit/c23` (`<pthread.h>` + `<stdatomic.h>`, zero-alloc `42/42` `ftlc --facts`): `alef_pipe.kd` (`28,864 B`, `1.707 ms`), `alef_fanin.kd` (`29,568 B`, `528 µs`), `alef_alt.kd` (`33,728 B`, `554 µs`); `hello_cell.kd` stays `1,280 B` (concurrency excluded).
- `emit/gopkg` (`sync.WaitGroup` + `chan` + `select`, `sync` imported only when `ParBlock` used): 50 trials `-race` + `NumGoroutine()` leak check PASS; pure leaves remain on `NOSPLIT` Plan 9 `.s` AVX2.
- `emit/js` (tree-shaken `__KudaChan` + `__kudaAlt`, async/await): `3,350 B` raw / `1,187 B` gz minified in Node v26.12.1; `nav_loader.min.js` stays `1,417 B` / `796 B` gz; `putFid` sparse-slot `activeHandles` bug fixed.

#### Generics, `@derive` and packages

- `frontend/`: generics monomorphization (`Box__i64`, `Either__i64__bool`, `pick_max__f64`) -> `960 B` static ELF (`9.82 ms`); real `@derive(Eq, Wire, Debug, Json)` -> `3,968 B` zero-alloc ELF (`14.66 ms`).
- `pkg/` + `stdlib/`: 7/7 embedded `.kd` modules (`core`, `decimal`, `plan9`, `scene3d`, `sci`, `web`, `wire`) `0` CST/check errors; `.kuda/cache/` `45.05 ms -> 8.89 ms` (`5.07x` speedup).

#### COBOL and Fortran ports

- COBOL: `BANKLEDGER` (`EVALUATE`, `PERFORM THRU/VARYING`, `OCCURS 4`, `ROUNDED ON SIZE ERROR`, `REDEFINES`) `1,200/1,200` + `11` Lean 4 theorems (`LeanCSTValid=true`); `TIERFEE` `1,200/1,200`.
- Fortran 90/95: `MODULE KudaMath::SCALE_SLICE` (assumed-shape, 1-based slices, strided `DO`, `WHERE`) `1,200/1,200` (`max_abs_err=0.000e+00`, `3` AVX2 loops) + `5` Lean 4 theorems; `SELF_MASK_FLIP` `1,050/1,050`.

#### Gradients and GPU compute

- 5/5 `@grad` `.kd` functions (`rosenbrock_grad`, `logreg_loss_grad`, `mlp2_scalar_grad`, `piecewise_loss_grad`, `unroll_tanh4_grad`): `ftlc --facts` `allocates: null`, `wasm32` `6,916 B` raw / `0` imports, `max_fd_err = 7.754e-09`, `max_native_vs_wasm_err = 2.842e-14`.
- `/gpu` ML Compute (`Q8_0` MatVec & tiled `SGEMM`): WGSL (`naga`), GLSL 450 -> SPIR-V (`glslangValidator -V` + `spirv-val`), MSL UMA parity, WebGL2 Elio Gather (`q8_0_matvec` `765 B` `RGBA32F`), `FrameGraph` transient aliasing (`17,408 B -> 16,896 B`), `MockGPU` `0` leaks, `Q8_0` diff `1.144e-05` & `SGEMM` diff `5.722e-06` vs AVX2 Plan 9 `.s`.

#### Scientific and 3D kernels (`GOMAXPROCS=1`, 0 bytes and 0 allocations per operation)

| Kernel | Pure-Go | Plan 9 `.s` AVX2+FMA | Native `ftlc -O3` |
| :--- | ---: | ---: | ---: |
| `SGEMM 256×256` (`f32`) | `7.63 GFLOP/s` | `86.04 GFLOP/s` | `91.73 GFLOP/s` |
| `DGEMM 128×128` (`f64`) | `6.95 GFLOP/s` | `41.34 GFLOP/s` | `42.94 GFLOP/s` |
| `Q8_0` MatVec `4096×1024` | `3.26 GB/s` | `21.39 GB/s` | `27.72 GB/s` |
| `FFT-4096` (`complex128`) | `51.7 µs` | `30.9 µs` | `27.5 µs` |
| `Cholesky 128×128` (`DPOTRF`+`DPOTRS`) | `135.3 µs` | `97.9 µs` | `72.3 µs` |
| `Philox4x32-10` (64 KiB) | `0.41 GB/s` | `3.73 GB/s` | `4.91 GB/s` |
| 2-Layer MLP Fwd+Bwd (`32→64→8`, `B=16`) | `38.6 µs` | `24.3 µs` | `18.7 µs` |
| `scene3d` 16K BVH + 16K Skin + 11.3K Draw Sort | `2.04–2.26 ms` (GoSX TS: `10.7–13.9 ms`) | `1.22–1.35 ms` | `0.75–1.17 ms` (`wasm32`: `0.69–1.16 ms`) |

### Up to v0.4.0: reproducible builds, servers and fuzzing

| Area | Package / Command | Verified Result |
| :--- | :--- | :--- |
| Reproducible `c23` ELF | `attest` (`hello_cell` / `workspace_demo`) | Byte-for-byte identical SHA-256 across distinct dirs (`1,280 B` `bfd95b19...7d18` / `2,176 B` `01b85f7a...3cf`) |
| Reproducible `gopkg` | `attest` + `emit/gopkg` (`gopkg_kernel`) | `8/8` files identical incl. `gopkgkernel.kdreceipt.json` (`6,160 B`, `sha256=5b563518...30b`), `18/18` GoDoc (`warnings=0`), `8` `NOSPLIT` kernels, `vzeroupper_ok=true` |
| Reproducible `wasm32` & `js` | `attest` (`gosx_island`) | `wasm32` `1,089 B` (`a8187af5...b8b`), `js(esm)` `231 B` (`e97f0352...d35`), `js(bridge)` `10,876 B` (`beb2abc3...579`) |
| Supply-Chain Attestation | `kuda build --attest` / `verify-receipt` | SLSA v1.0 (`*.slsa.json`) + CycloneDX 1.5 (`*.cdx.json`) + `AuditELF`/`AuditWASM`/`AuditJS`/`AuditGoPkg`; 1-byte tamper rejected |
| LSP 3.17 + Editors | `lsp/`, `editors/{vscode,neovim,zed}` | All 12 core LSP 3.17 capabilities + `acid/inspect`, `highlights.scm` semantic tokens, UTF-16 & cross-file rename; `5/5` `-race` PASS |
| MCP Server | `mcp/`, `kuda mcp` | MCP `2025-03-26` zero-dep stdio (newline + `Content-Length`), `21` tools, `16` resources (`14` `kuda://stdlib/*`), `4` prompts |
| Diagnostic Catalog | `frontend/diag_catalog.go`, `kuda explain-error` | `99/99` (`100%`) emitted `KDxxxx` codes documented across `frontend`/`pkg`/`check`/`emit`/`kdm`/`lint`/`verify` (incl. `KD4401`); all `GoodExample` snippets verified |
| Crash-Resistance Fuzzing | `frontend/`, `pkg/`, `dsl/arbiter/` (`3s` each) | `473,555` total execs, `0` panics/crashes (`2,659` frontend, `309,377` manifest, `161,519` Arbiter) |

### Up to v0.4.0: Kuda markup, WebAssembly and the browser bridge

| Area | Package / Command | Verified Result |
| :--- | :--- | :--- |
| `.kdm` Kuda Markup SSR | `kdm/` (`BenchmarkSSRStaticFragment`) | `4.839 ns/op` \| `0 B/op` \| `0 allocs/op`; static page `client_js=0 B`, `client_wasm=0 B`, `script-src 'none'` |
| `.kdm` `@island` WASM32 | `kdm/`, `kuda web-build examples/app.kdm` | `Counter.wasm`: `866 B` (`examples/app.kdm`) / `906 B` (test), `0 B` client JS, `sha384-` SRI, 1,008 live Node `GSXM` events |
| Plan 9 `rfork` / `bind` C23 | `emit/c23/` (`ftlc -O3 --facts`) | `rfork` iso `11,840 B` / `bind` union `11,200 B` / SIMD+str+arena `22,464 B` (`zero_alloc=true`); `hello_cell.kd` stays `1,280 B` |
| `wasm32+simd128` Primitives | `emit/wasm32/` | `2,079 B` (`0` host imports, `0xFD` `simd128` + `str::*`/`?T`/`arena::*`/`money_mul_bps`); `rfork` host `305 B` |
| Static Contracts + `rfork` | `verify/contracts.go`, `kuda verify` | `PROVEN_STATIC` / `COUNTEREXAMPLE` / `RUNTIME_GUARD_REQUIRED`, `VerifyNamespaceAttenuation`, Lean 4 CST-valid export |
| OWASP `std/web` + `emit/js` | `std/web/`, `emit/js/` | `66` URL + `8` attr + `11` CSS vectors blocked, `blockedSinks >= 22`, `deniedCaps >= 5`, `Object.prototype` immune, `AuditA11y` 7/7, WCAG AA |
| Standalone `go.mod` | `go.mod` / `go.sum` | 0 `replace` directives (`gotreesitter v1.0.0-rc.4` + `cells v0.5.0`) |

### Up to v0.4.0: proofs of markup components

| Proof / Artifact | Target | Verified Result |
| :--- | :--- | :--- |
| Verified `Checkout` (`examples/verified_checkout.kdm`) | `kuda verify` + `kuda web-build --verify` | `verified=true`, `states=21`, `edges=35`, `exhausted=true`, `DAGValid=true` (`depth=1`), `4/4` `@invariant`, `2/2` `@ensures(old(...))`, `1/1` `@eventually` (`@fair(on_ok)`/`@fair(on_err)`), `0` dead handlers, `6.33 ms` total |
| `Checkout.wasm` + `.kdmproof.json` | Freestanding `wasm32` + SRI | `1,277 B` raw, `0 B` client JS, `sha384-` SRI bound into `Checkout.kdmproof.json`, live Node parity (`opens=8, clunks=8, arena_ok=true`) |
| TLA+ & Lean 4 Proof Artifacts | `Checkout.{tla,cfg,lean}` | TLC-ready `.tla`/`.cfg` (`6ded298f...`); Lean 4 `.lean` (`d3eca57a...`, `LeanCSTValid=true`, `0` CST errors via `gotreesitter/grammars/lean`) |
| Negative Build Gate (`--verify`) | Mutated `Checkout` (no `items > 0`) | Refuses to emit `.wasm`/`.html`, exits non-zero with `KD6008` trace `[init remove_item submit on_ok]` |
| Tooling Integration | `lsp/`, `mcp/`, `frontend/diag_catalog.go` | `lsp` `7/7` (live `KD6008` squiggles + proof hover), `mcp` `15` tools (`kuda_kdm_verify`), `diag_catalog` `48/48` (`100%`) |

### v0.4.0: a command-line tool, the library and the web server

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Real Kuda CLI (`examples/kdgrep`) | `kuda build --no-cache examples/kdgrep` | `6,400 B` static ELF, `allocates: null`, `128.99 ms`, live `path:line: content` + `matches=N` + clean missing-file error |
| OS / FS / IO / Clock / Rand C23 | `emit/c23/os_io_test.go` (`#ifdef KD_NEED_OS_IO`) | `11,712 B` static ELF, `zero_alloc=true`, `-O0 == -O3`; `hello_cell.kd` stays `1,280 B` |
| Expanded Pure-Kuda `stdlib/` | `stdlib/{core,decimal,sci,wire}.kd` | `core` `20`, `wire` `17` (`crc32_ieee=0xcbf43926`, `uvarint`), `decimal` `19`, `sci` `24` fns; `4,736 B` live ELF `zero_alloc=true` |
| Live `.kdm` Server (`devserver/`) | `kuda dev` / `kuda serve` | Per-request Nonce CSP L3, COOP/COEP, `Checkout.wasm` `1,277 B` + `sha384-` SRI + `ETag 304`, `/_kuda/proof.json`, `/webmcp.json`, SSE hot-reload, fail-closed `409 Conflict` & `KD6008` overlay |
| Verified `web` Template | `kuda new webapp --template=web` | `src/app.kdm` (`diags=0`, `states=11`, `edges=30`, `lean_cst_valid=true`, `880 B` `Counter.wasm`, `0 B` client JS, `7.23 ms`) |
| `kdm` Lean 4 `≠` & Fail-Closed | `kdm/verify.go` | Emits propositional `≠` (`c6734ccc...`, `0` CST errors); `proof.Verified` strictly gated on `LeanCSTValid` |

### v0.4.0 to v0.5.0: C compilers, budgets and markup routes

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Native C23 4-Compiler Parity (`linux/amd64`) | `emit/c23/cross.go` (`examples/kdgrep`) | `ftlc` `6,400 B` (`14 ms`, `zero_alloc=true`), `zig cc` musl `866,896 B`, `clang 18` `17,416 B`, `gcc 13` `17,384 B` — 100% identical stdout & exit 0 |
| Native 6-Platform Matrix + `AuditBinaryAuto` | `kuda build --platform=... --attest` | `15/15` `AuditBinaryAuto` `OK == true` (`dt_needed_count=0` Linux, `nx_compat=true & dynamic_base=true` Windows PE32+): `kdgrep` `linux/amd64` `6,400 B`, `linux/arm64` `897,000 B`, `darwin/arm64` `50,992 B`, `windows/amd64` `173,056 B` (`SHA256SUMS` + SLSA/SBOM in `1,049 ms`) |
| Zero-C `portable-go` (9 Targets) | `emit/portable/` (`--cc=portable`) | `9/9` targets (`linux`/`darwin`/`windows` × `amd64`/`arm64`, `freebsd/amd64`, `plan9/amd64`, `wasip1/wasm`, `~86–192 ms`), byte-for-byte reproducible (`a334ec84...`) |
| Phase 11 Concurrency & Budgets (`emit/c23`, `verify/`) | `examples/concurrent_pipeline.kd` | `32,768 B` static ELF, `allocates: null`, `deadlock_free=true`, `budgets ok=true peak_arena=16384B max_threads=4`, `PIPELINE_OK counter=1000 cpus=20 mapped=31B written=31B rss=90112B cancelled=true`; `alt` `timeout(15ms)` `15.09 ms`; disk cap `err=28` (`ENOSPC`) |
| Phase 11 Cross-Backend Parity | `emit/portable/`, `emit/gopkg/` | `portable` `6/6` cross-compile + live exec; `gopkg` `atomic`/`cancel`/`timeout` `-race` + `AuditGoPkg` `OK=true, warnings=0` |
| Multi-Route `.kdm` + CSRF `@action` + Hydrator | `examples/fullstack_kdm/`, `emit/js/kdm_hydrate.go` | `5` routes/components (`diags=0`), static `/` `0` `<script>` + `script-src 'none'`, CSRF `403` vs `200`/`303`, `/checkout` `1,297 B` `Checkout.wasm` (`states=21, lean_cst_valid=true`), `kdm_hydrate.min.js` `1,391 B` raw / `897 B` gz (`AuditJS` `0` findings, live Node clicks `innerHTMLCalls=0`) |

### v0.4.0 to v0.5.0: Eos, TurboQuant and state machines

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Eos-over-Kuda Corpus & 6-Target Compile | `dsl/eos/`, `kuda eos compile examples/score.eos` | `19/19` (`100%`) real Eos corpus parsed & lowered; `score.eos`: `ptx=2,211 B` (`sm_90`), `msl=1,233 B`, `glsl=1,496 B` (`spirv-val`), `wgsl=1,597 B` (`naga`), `c23_elf=3,840 B` (`zero_alloc=true`), `wasm=1,428 B` (`818 B` gz), `11` Lean 4 theorems (`41.95 ms`); flagship: `4,416 B` ELF, `8` AVX2 kernels (`613 ns` Q8, `575 ns` Q4, `150.8 ns` RMSNorm, `100.7 ns` SiLU, `0` allocs), `@grad` LoRA `1.74e-11` vs FD |
| TurboQuant (`arXiv 2504.19874`) | `std/turboquant/`, `stdlib/turboquant.kd` | `1..8`-bit Lloyd-Max + FWHT + 1-bit QJL; `2.5-bit` `SplitIPQuantizer` `1.88x` lower RMSE (`81.26` vs `152.86`); `KVCachePage` `7.31x` compression (`cos=0.995935`); `MSEScorePrepared128_4Bit` `94.60 ns/op | 0 allocs/op`; WGSL `naga` + SPIR-V `3,076 B` `spirv-val`; `std::turboquant` `4,544 B` ELF `zero_alloc=true` |
| First-Class `@fsm` State Machines | `frontend/fsm.go`, `verify/fsm.go`, `examples/fsm_tx.kd` | `KD2701`–`KD2703` (`53/53` catalog); `896 B` static ELF `zero_alloc=true` (`TxState` test); `fsm_tx.kd`: `TxState` `verified=true`, `0` dead ends / trap SCCs, TLA+/Lean 4 CST-valid/Mermaid `stateDiagram-v2`, `FSM_TQ_OK states=4 term=true fwht0=10 packed=2B sdot=64` |
| MCP Integration | `mcp/` (`kuda_eos_verify`) | `16` tools (incl. `kuda_eos_verify`), `8` `kuda://stdlib/*` resources (incl. `turboquant`), `KD2701`–`KD2703` fallback docs |

### v0.5.0: grammar, optimizer, lint and lock files

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Strictly `GLR=0` Grammar | `grammar/kuda.bin` | `21,707 B`, `states=931`, `symbols=265`, `glr_conflicts=0`; `emit/c23parser` `100/100` CST parity (`58.37 MB/s`, `21,885 files/s`) |
| `[CONST]T`, Receiver Methods & `alt timeout` | `examples/phase14_maturity.kd`, `emit/c23/` | `diags=0` (`2.70 ms`), `PHASE14_OK total=100 timeout=7`; `frontend` test `6,016 B` ELF `zero_alloc=true`; `Buf.{ items: xs }` fixed across all 4 C compilers (`ftlc` `3,072 B` `zero_alloc=true`, `zig`, `clang`, `gcc`) |
| Pure Typed MIR Optimizer (`--mir-opt --opt-dce`) | `ir/opt.go`, `kuda build` | Differential C23 + live Node WASM32 parity: `314 B -> 174 B` (`-44.6%`) in `ir/opt_test.go`; CLI smoke `127 B -> 90 B` (`-29.1%`) |
| Watch-Out Guards & Linter | `lint/`, `kuda lint --arch`, `mcp/` | `KD7001`–`KD7004` + `KD7010`–`KD7014`; `AuditRepoArchitecture` `errors=0 warnings=0`; `64/64` `KDxxxx` catalog; `17` MCP tools (`kuda_lint`) |
| `kuda.lock` & `[workspace]` | `pkg/{lockfile,workspace}.go`, `kuda lock` | Byte-for-byte deterministic `kuda.lock`, fail-closed `KD5010` tamper detection, `KD5011`/`KD5001` workspace checks, shared `.kuda/cache/` |
| Self-Host Stage-3 (`selfhost/compiler.kd`) | `4,974` LOC (`170,650 B`) | `stage2.c == stage3.c`: `308,458 B` (`336bebff...`), `stage2 == stage3` ELF: `140,096 B` (`2175751d...`), `82/82` zero-alloc; compiles `@fsm`+grep CLI to `5,952 B` zero-alloc static ELF |

### v0.6.0: freestanding programs, fibers and signed modules

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Systems Showcase | `examples/systems_showcase.kd` | `1,408 B` static ELF, `allocates: null`, `lint --strict` `0/0`, `SYSTEMS_SHOWCASE_OK` + LIFO `DROP 2 / DROP 1` |
| Freestanding Zero-Libc & 10k Fibers | `emit/c23/{freestanding,fiber_sched}.go`, `verify/freestanding.go` | Freestanding ELF: `ftlc` `704 B` `zero_alloc=true`, `gcc` `5,200 B`, `clang` `5,400 B` (`dt_needed=0`); 10,000 cooperative fibers: `8,704 B` ELF `zero_alloc=true`, `yields=1038335`, `overflows=0` |
| Function-Level CAS | `pkg/cas.go` | 20-fn module: cold `3.35 ms` (`0/20`), warm `0.88 ms` (`20/20`), single-fn edit `0.87 ms` (`19/20` hits) |
| Supply-Chain Firewall & `.kdmod` | `pkg/{audit,modverify}.go`, `kuda audit`, `kuda mod` | `kuda.lock` v2 capability/unsafe/budget/shareable firewall (`KD4305`/`KD4306`); Ed25519 `.kdmod` rejects `build.rs` trojans |
| Pure-Kuda Stdlib Expansion (`11/11`) | `stdlib/{collections,netplay,media}.kd` | `collections` `6,208 B` ELF `zero_alloc=true` / `4,120 B` WASM (`0` imports); `netplay` `624 B` WASM + WebRTC bridge `3,055 B / 1,307 B gz` (`AuditJS=0`); `media` `2,127 B` WASM + WebCodecs bridge `2,736 B / 1,016 B gz` (`AuditJS=0`, LPC+Rice `4.59x` lossless, ADPCM `35.95 dB`, MDCT `1.29e-14`) |
| Tooling, Audit & Catalog | `lint/`, `mcp/`, `frontend/diag_catalog.go` | `AuditRepoArchitecture`: `97` files, `errors=0 warnings=0`; `98/98` `KDxxxx` catalog; `21` MCP tools, `13` resources (`11` stdlib + `2` core) |

### v0.7.0: the first `kudac`, cryptography and check elision

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Stage-1 Pure-Kuda `kudac/` CLI | `kudac/{gtsv3,ast,sema,ir,lower,pkg,emit_c23,emit_wasm32,emit_abi,emit_gopkg,main}.kd` | `213,440 B` CLI ELF (w/ mandatory `kd_trap` safety guards), `152/152` zero-alloc, `133/133` pure passes zero ambient syscalls, `126/126` CST parity (`34.22 MB/s`), `26/26` AST parity (`695` decls), O(F+L) local indexing, `.bss` `15,635,120 B -> 13,405,872 B` (`-2,229,248 B`), `5-way parity` (`c23=5,687 B`, `wasm32=1,252 B` 0-import, `header=1,451 B`, `gopkg=4,050 B`, `go_kuda` -> `707,737,779,689` + `11,10`) |
| Post-Quantum & Crypto Stdlib (`14/14`) | `stdlib/{crypto,math3d,pqc}.kd` | `std::pqc` (`11,442 B`, `37` funcs): NIST FIPS 202 `SHA3-256`/`SHAKE256` exact, `256/256` ML-KEM NTT round-trip mod `3329`, `5,750 B` 0-import WASM, `10/10` `@constant_time` core crypto funcs (`13` checked incl. helpers) pass with `0` `KD4401` violations, `zero_alloc=true`; `crypto` `11,763 B` & `math3d` `10,797 B` (`lint=0`, C23 == WASM32) |
| Hybrid Signatures & Math Proofs | `pkg/hybrid_sig.go`, `frontend/laws.go` | `ed25519+wots-sha256` (RFC-8391 WOTS+ `w=16` `67` chains + 4-level Merkle, `KD4306` downgrade rejection); `@law` Lean 4 trait obligations (`5` theorems, `0` CST errors) + `@equiv_to` (`64` seeded vectors, counterexample caught at `x=17`) |
| Consumer-GPU AI & `22 B` TQ Wire | `dsl/eos/{placement,vram_budget}.go`, `std/turboquant/wire_tq.go` | `PlacementStrictDevice` fails closed; `8B Q4_K + TQ2.5` fits `32k` ctx on `8 GiB` (`1,212 MiB` headroom vs FP16 OOM); exact `22 B` `TQ\x00\x01` header (`0 allocs/op`, 22/22 byte-flip rejected) |
| 3D Rollback Showcase & Vulkan Guards | `examples/studio_3d_netplay.kd`, `scene3d/vulkan_linux.go` | 60-frame bit-exact Q16.16 rollback (`native == WASM32 1,737 B` `0` imports -> `926401214201409153,145408,101376,224448,48000`); `13` defensive Vulkan handle creation guards (`-race -count=3` clean) |
| `CheckElided`, Opt & Tooling | `emit/{c23,wasm32,abi,js,gopkg}/`, `pkg/`, `lint/`, `verify/`, `cmd/kuda/` | Live `CheckElided`: C23 `832 B -> 768 B` (`oob=exit 2`, `div0=exit 3`, `hello_cell.kd` still `1,280 B`), WASM32 `2,065 B -> 2,030 B`; `webrtc_bridge.js` `3,090 B / 1,333 B gz`; `emit/gopkg` `31` AVX2 `.s` kernels; `AuditRepoArchitecture` `130` files clean; `99/99` `KDxxxx` catalog; `16` MCP resources; default-on safe `ir.OptimizeModule` + auto `KD4401` gate |

### v0.8.0: fibers, `par for` and the rebuild with three C compilers

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Clean-Break Swift/Go Grammar & ASI | `grammar/kuda.bin`, `frontend/{asi,dotscope,soa}.go` | `24,522 B` (`-672 B`), `1,073` states, `286` symbols, `glr_conflicts=0`; `swiftgo_demo` `3,200 B` `zero_alloc=true`; `examples/wc_script.kd` matches `wc -lc README.md` (`120` lines, `17,275 B`); `100/100` `KDxxxx` catalog (`KD2050`); `137` arch-lint files clean |
| Default M:N Work-Stealing Fibers | `emit/c23/{fiber_sched,concurrency,parfor}.go` | Default `--runtime=fibers` (`--runtime=pthread` opt-in): `hello_cell.kd` exact `1,280 B`; single-worker zero-pthread `10,880 B` (`379 µs`); `256` fibers `N=4` `36,608 B` (`workers=4/4`, `steals=255`, `66/66 allocates:null`); `10,000` fibers `N=4` `41,216 B` (`33.4 ms`, `steals=10,889`, `72/72 allocates:null`, `overflows=0`) |
| Real `par for` & `guard` Elision | `emit/{c23,gopkg}/`, `verify/` | `10,000`-elem `par for`: fibers `36,288 B` (`62/62 allocates:null`), pthread `26,112 B` (`44/44 allocates:null`); `guard ... else` automatic elision: C23 `832 B -> 768 B` (`-64 B`), WASM32 `184 B -> 160 B` (`-24 B`), explicit traps `2 -> 0` |
| Stage-2 Fixed Point & 3-Way Zero-Go DDC | `kudac/`, `bootstrap/ddc/`, `scripts/bootstrap_zero_go.sh` | `kudac --unit`: `kudac2 == kudac3 == 174,912 B` (`129/129` zero-alloc, `8/8` SHA-256); `kudac/{lint,fmt,verify}.kd` (`std.pqc checked_ct=10 violations=0`); 9/9 SHA-256 DDC (`go` blocked): `ftlc 0.4.23` `562 ms` (`174,912 B`) == `gcc 13.3.0` `9.63 s` (`271,080 B`) == `clang 18.1.3` `5.99 s` (`239,024 B`); `pkg_by_s3.c` `PKG_OK` |
| Cached Scripting, K8s & VM Bridge | `cmd/kuda/`, `k8s/`, `mcp/`, `dsl/vmbridge/` | Script cache (`0700`): `cold 15 ms -> warm 3.7 ms` (`1,664 B`); `kuda k8s emit` + MCP tool #22 (`22` tools / `16` resources); `dsl/vmbridge`: `1.14 ns/op` Plan 9 `.s` vs `698 ns/op` Go VM (`0 allocs/op`); `41/41` tested packages `-race` PASS |

### v0.9.0: parity of targets, the parser corpus and the native tools

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Checker/Build Parity | `frontend/`, `check/checker_build_parity_test.go` | `9` silent `ir.TyAny`/`Host*` fallbacks removed; `29/29` valid corpus + `30/30` negative fixtures agree (`0` pass-throughs); `102/102` `KDxxxx` catalog; `151` arch-lint files clean |
| 7-Lane Cross-Target Parity | `parity/target_parity_test.go` | `98/98` bit-exact (`14` cases incl. LIFO `defer` + OOB/div0 traps × `c23_o3_fibers_opt`, `c23_o0_unopt`, `c23_o3_proof_opt`, `wasm32_node`, `gopkg_asm`, `gopkg_purego`, `miri`) |
| Everyday Pure-Kuda Stdlib (`17/17`) | `stdlib/{text,json,path,collections}.kd` | `ftlc -O3 --facts` (`allocates: null`) == live `0`-import WASM32: `std.text` `7,289 B`, `std.json` `10,329 B`, `std.path` `6,539 B`, `std.collections` `6,017 B` |
| Composable `.kdm` & `examples/kuda_board/` | `kdm/`, `devserver/kuda_board_test.go` | `BoardWidget.wasm` `1,380 B`, `Checkout.wasm` `1,299 B`, `13/13` fail-closed diagnostics; `kuda_board` (`0` `node_modules`): `BoardControls.wasm` `1,752 B` / `932 B` gz, `TaskFlow.wasm` `1,501 B` / `851 B` gz, SSR `/` `1.55–2.01 ms`, `/tasks/42` `517–639 µs`, `/stats` `572–601 µs` (`0 <script>`) |
| 5-Language `gotreesitter` Corpus | `corpus/corpus_test.go` (`kudac/gtsv3.kd`) | `49,536 B` ELF `allocates: null`, `60/60` exact CST/FNV-64a parity: `json` `12/12` (`30.29` vs `19.53 MB/s`, `1.55x`), `ini` `12/12` (`43.54` vs `18.85 MB/s`, `2.31x`), `dot` `12/12` (`23.64` vs `15.66 MB/s`, `1.51x`), `csv` `12/12` (`22.65` vs `13.21 MB/s`, `1.71x`), `kuda` `12/12` (`39.47` vs `41.99 MB/s`, `0.94x`) |
| ARM64 & Apple Silicon M:N Fibers | `emit/c23/{fiber_sched,mn_fibers_cross_test}.go` | `8/8` `zig cc -Werror` cross-compile + `attest` audit (`w=1,4` × `{linux,darwin}/{amd64,arm64}`, `dt_needed=0` Linux); BTI & M1 disassembly clean; `hello_cell.kd` exact `1,280 B` |
| Native Pure-Kuda `kudac` CLI | `kudac/{cli_main.kd,cli_parity_test.go}` | `258,432 B` (`252.4 KiB`) vs Go `31,450,328 B` (`30,713.2 KiB`, `121.7x` smaller), `134` pure funcs (`33` corpus files): `check` `1.23 ms / 2,524 KiB` vs `9.01 ms / 36,772 KiB`; `lint` `1.15 ms / 2,364 KiB` vs `6.03 ms / 29,700 KiB`; `fmt` `1.18 ms / 2,364 KiB` vs `6.07 ms / 28,948 KiB`; `verify` `1.16 ms / 2,364 KiB` vs `8.87 ms / 35,268 KiB`; `build` *(C23 vs exe)* `1.37 ms / 2,364 KiB` vs `14.22 ms / 48,036 KiB` |
| Native Pure-Kuda `doc` & `test_runner` | `kudac/{doc,test_runner}.kd` | `112,960 B` ELF, `57/57` zero-alloc; `17/17` stdlib docs (`263` `pub` items, exact Go AST parity); `9` discovered tests -> live zero-alloc harness (`6/1/2`) |
| Native Pure-Kuda LSP & MCP Servers | `kudac/{lsp,mcp}.kd` | `kudac_lsp`: `126,400 B` ELF, `79` zero-alloc (`194/194` pure pre-inline), `0.106–0.120 ms` mean RPC (50 live calls); `kudac_mcp`: `156,480 B` ELF, `84` zero-alloc (`213/213` pure pre-inline), `0.093–0.102 ms` mean RPC (`5` tools, `std.pqc` `ct_checked=10 violations=0`) |

### v0.10.0: network and file operations, and the parser corpus

| Area | Artifact / Command | Verified Result |
| :--- | :--- | :--- |
| Grammar, Capitalization & Layout | `grammar/kuda.bin`, `pkg/resolver.go` | `24,885 B`, `1,084` states, `292` symbols, `glr_conflicts=0`; `215` `stdlib/*.kd` exports PascalCased (`0` collisions); `104/104` `KDxxxx` catalog (`KD5004`/`KD5005`); `hello_cell.kd` exact `1,280 B` |
| Native Fiber `net.*` & Durable `fs.*` | `emit/c23/net_fs_runtime.go`, `frontend/net_fs_test.go` | `22` zero-alloc builtins (`23/23` `KD4201` parity): WAL + TCP `14,720 B` `zero_alloc=true`; concurrent M:N fiber TCP echo + timeout `42,816 B` `zero_alloc=true`; immediate `kd_fiber_suspend` canary trap PASS |
| Exhaustive `.kdm` Linker & Lean 4 | `kdm/{compose,client,verify}.go` | `35/35` `ir.Expr` + `26/26` `ir.Stmt` exhaustive fail-closed; rich island `1,283 B` (`LeanCST=true`, `axiom rich_CanStep : Int -> Bool`); `Checkout.wasm` exact `1,299 B` |
| Native `kudac 0.10.0` CLI Oracle Parity | `kudac/{cli_main.kd,cli_parity_test.go}` | `33/33` `check` / strict `lint` / `verify` / `fmt --check` agreement + `33/33` byte-exact `fmt` (`.bss -8,192 B`); `275,520 B` ELF vs Go `31,657,288 B` (`114.9x` smaller); peak RSS `2,364 KiB` vs `33,308 KiB`; `145` pure funcs (`allocates: null`); `KD4301` paren/ref bypasses closed |
| Stage-2 Fixed Point & LSP/MCP | `kudac/` | `kudac2 == kudac3 == 178,880 B` (`132/132` zero-alloc); `kudac_lsp` `133,952 B` (`86` zero-alloc, `208` pre-inline, `0.091 ms` RPC); `kudac_mcp` `171,776 B` (`96` zero-alloc, `235` pre-inline, `0.071 ms` RPC); `doc`+`test_runner` `17/17` stdlib (`263` items) |
| Zero-Go `stage0` Tarball & 3-Way DDC | `scripts/release_zero_go_tarball.sh`, `bootstrap/ddc/dist_test.go` | Reproducible `211,023 B` archive (`SHA-256 b2cd1b66...`), `9/9` bit-exact 3-way DDC (`ftlc == gcc == clang`, `go` blocked exit `127`, `PKG_OK`) |
| Zero-Copy `gtsv3.kd` & 8-Language Corpus | `kudac/gtsv3.kd`, `corpus/` | `-1,048,576 B` (`-1.0 MiB`) `.bss`; `c` (`1,088,734 B`, `2,015` states, `360` syms, `725,400` cells); `96/96` exact CST/FNV-64a parity across `json`, `ini`, `dot`, `csv`, `json5`, `graphql`, `c`, `kuda` (`allocates: null`, `-race` ratios: `json 40.31x`, `ini 55.28x`, `dot 38.97x`, `csv 56.28x`, `json5 57.29x`, `graphql 46.56x`, `c 61.99x`, `kuda 19.38x`) |

### v0.10.2: network wake-ups

| Workload (`32` clients × `16` echoes, median of `5 × 64` RTTs) | Workers | RTT | Throughput | `allocates: null` |
| :--- | ---: | ---: | ---: | ---: |
| Previous `250 µs` timer polling floor | `1–4` | `>= 250 µs` | `~3,145–3,193 ops/s` *(DeltaDB RESP3 `GET`)* | yes |
| Loopback TCP (`epoll` + `eventfd`) | `1` | `6.28 µs` | `159,197 ops/s` | `67/67` |
| Unix socketpair (`epoll` + `eventfd`) | `1` | `4.00 µs` | `249,707 ops/s` | `67/67` |
| Loopback TCP (`epoll` + `eventfd`) | `4` | `28.96 µs` | `34,533 ops/s` | `116/116` |
| Unix socketpair (`epoll` + `eventfd`) | `4` | `14.81 µs` | `67,535 ops/s` | `116/116` |

Non-regression invariants: `hello_cell.kd` exact `1,280 B` (`zero_alloc=true`, zero netpoller code emitted), `10k` fibers `42,432 B` / `41,344 B` (`72/72` `allocates: null`).

### Tables from the guides, no version recorded

These measurements stood in the guides under `docs/`. All are from the Go-based compiler and tools around it. The records do not say which version, except where noted.

#### Calls from Go

Linux on x86-64, `GOMAXPROCS=1`, Go 1.26, `ftlc 0.4.23 -std=gnu23 -O3 -march=haswell`. "Kuda" is the Go package with assembly files that the Go-based compiler wrote.

| Workload | Idiomatic Pure Go (`cmd/compile`) | CGo (`import "C"`) | Kuda `--target=gopkg` (`CGO_ENABLED=0` Plan 9 `.s`) | Advantage |
|---|---:|---:|---:|---|
| `NoopWirePing` (raw boundary call) | `0.84 ns/op` | `47.99 – 50.24 ns/op` | `1.22 – 1.40 ns/op` (`0 B/op`, `0 allocs`) | `34x – 41x` faster than CGo (`+0.5 ns` vs inline Go) |
| `VerifyCellMagic` (`152 B` `CELLBIN\x01`) | `1.59 ns/op` | `53.75 ns/op` | `2.33 ns/op` (`0 B/op`, `0 allocs`) | `23.1x` faster than CGo |
| `DecodeGSXMHeader` (`24 B` `GSXM`) | `2.40 ns/op` | `49.20 ns/op` | `3.08 ns/op` (`0 B/op`, `0 allocs`) | `16.0x` faster than CGo |
| `DotProductF32` (`16,384` `float32`s, `131 KB`) | `8,334 ns/op` (`15.7 GB/s`) | `1,333 ns/op` (`98.3 GB/s`) | `866.8 – 887.4 ns/op` (`147.7 – 151.2 GB/s`) | `9.4x – 9.9x` faster than Go, `1.5x` faster than CGo |
| `BatchAABBFrustumCullF32` (`16K` boxes, `328 KB`) | `9,167 ns/op` (`35.7 GB/s`) | `2,968 ns/op` (`110.4 GB/s`) | `2,852 ns/op` (`114.9 GB/s` p50 / `126.5 GB/s` peak) | `3.21x` faster than Go, zero CGo |

Commands that passed on such a package:

| Command / Target | Active Path | Build / Run Time | Status |
|---|---|---:|---|
| `CGO_ENABLED=0 go build ./...` (`linux/amd64`) | Plan 9 `.s` (`ftlc -O3` AVX2) | `34 ms` | PASS |
| `CGO_ENABLED=0 go vet ./...` | Plan 9 `.s` + ABI check | `158 ms` | PASS |
| `CGO_ENABLED=0 go test ./...` (1,024-input bit-exact parity + `SIGURG`/`SIGPROF`) | Plan 9 `.s` vs `purego` | `480 ms` | PASS |
| `CGO_ENABLED=0 go test -tags purego ./...` | `purego` MIR twin | `462 ms` | PASS |
| `go test -race ./...` (ThreadSanitizer visibility verified) | `purego` MIR twin | `1,985 ms` | PASS |
| `CGO_ENABLED=0 go install ./...` | Plan 9 `.s` (`ftlc -O3` AVX2) | `246 ms` | PASS |
| `CGO_ENABLED=0 GOOS=wasip1 GOARCH=wasm go build` | `purego` MIR twin | `38 ms` | PASS |
| `CGO_ENABLED=0 GOOS=js GOARCH=wasm go build` | `purego` MIR twin | `43 ms` | PASS |
| `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build` | `purego` / `arm64` | `45 ms` | PASS |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build` | Plan 9 `.s` (`ftlc -O3` AVX2) | `46 ms` | PASS |
| `CGO_ENABLED=0 GOOS=linux GOARCH=386 go build` | `purego` MIR twin | `45 ms` | PASS |
| `CGO_ENABLED=0 GOOS=linux GOARCH=riscv64 go build` | `purego` MIR twin | `37 ms` | PASS |
| `CGO_ENABLED=0 GOOS=plan9 GOARCH=amd64 go build` | Plan 9 `.s` (`ftlc -O3` AVX2) | `37 ms` | PASS |

#### GoSX and Kuda in the browser

GoSX is an earlier web framework written in Go.

| Subsystem / Metric | Current GoSX (`TS + TinyGo + Island VM`) | Kuda (`emit/wasm32` + `emit/js` + `ftlc`) | Improvement |
|---|---|---|---|
| JS/TS Toolchain Disk (`node_modules`) | `258 MiB` (`33 MiB` `client/runtime` + `225 MiB` root/bench) | `0 B` (pure-Go `kuda` binary, zero `tsc`/`esbuild`/`npm`) | 100% eliminated |
| Compile Latency (`host` / `island`) | `1,786 – 2,693 ms` (`tsc`) / `2,713 – 7,304 ms` (`tinygo`) | `7.8 – 8.9 ms` (`kuda build --target=wasm32\|js`) | `>200x – 800x` faster |
| Managed Navigation Loader | `navigation-loader.js` `6,246 B` (`2,279 B` `.gz`) + `host-compat.js` (`13,151 B` / `3,803 B` `.gz`) | `1,436 B` raw / `797 B` `.gz` / `687 B` `.br` (`emit/js` DCE) | `2.86x – 4.77x` smaller `.gz` (beats `< 1.5 KB` / `< 800 B` budget) |
| Reactive Island Runtime + Host Glue | `gosx-runtime-core.wasm` + JS glue: `731,196 B` raw / `303,484 B` `.gz` (TinyGo min: `71,498 B` / `24,775 B` `.gz`) | `2,994 B` `.wasm` + `5,349 B` `.min.js` = `8,343 B` raw / `3,800 B` `.gz` | `87.6x` smaller raw / `79.9x` smaller `.gz` (`6.5x` smaller than min TinyGo) |
| Island Event -> `GSXM` DOM Patch Throughput | TinyGo `syscall/js`: `14,545 ops/s`; GoSX `patch-managed.js`: `831k – 962k patches/s` (`48 B/op` V8 churn) | `731,656` full roundtrips/s; `3.60M – 3.82M` binary DOM patches/s (`9.5 B/op`, `0` handle leaks) | `50x – 681x` faster vs TinyGo; `4.2x` faster & `5.0x` lower GC vs `patch-managed.js` |
| `scene3d` 16K-Instance Frame (`BVH` + `16K` Bone Skinning + `11.3K` Radix Draw Sort) | Idiomatic GoSX TS/JS (V8): `12.13 ms` `p50` / `24.0 ms` `p99`, `6.9 MiB/frame` heap churn, `305` V8 GCs (`960 ms` pauses) | `wasm32+simd128`: `0.69 – 0.85 ms` `p50` (`5,635 B` `.gz`, `0` V8 GCs)<br>`gosx-native` (`ftlc -O3`): `0.75 – 0.81 ms` `p50` (`0` allocs) | `14.5x – 19.4x` faster frame time, 100% V8 GC jitter eliminated, `0.00e+00` bit-exact parity |

#### Arbiter rules

Intel Core Ultra 9 285, `GOMAXPROCS=1`, 256 test vectors on `payments_guard.arb`, before v0.12.0.

| Engine | Artifact Size | Latency | Allocations |
|---|---:|---:|---|
| Reference Evaluator (`EvalReference`) | Go AST interpreter | `654.5 ns/op` | `176 B/op`, `4 allocs/op` |
| Native C23 (`ftlc -std=gnu23 -O3 --facts`) | `2,688 B` static ELF | `7.68 ns/eval` (`eval+hash+expert`, `640k` evals) | `0` (`allocates: null`, 5/5 fns) |
| `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2) | `1,830 B` `.text` (`5/5` kernels) | `3.368 ns/op` | `0 B/op`, `0 allocs/op` |
| `CGO_ENABLED=0` GoPkg (`purego` / `-race`) | Pure Go MIR twin | `3.445 ns/op` | `0 B/op`, `0 allocs/op` |
| Freestanding `wasm32` (`payments_guard.arb`) | `2,261 B` raw / `838 B` gz | `0.27 ms` / 256-vec batch (Node v26.12.1) | `0` imports, `0` GC |
| Freestanding `wasm32` (`fraud.arb`) | `1,212 B` raw / `487 B` gz | Edge/browser zero-runtime bundle | `0` imports, `0` GC |

#### Eos pipelines and TurboQuant

Before v0.12.0. One `.eos` pipeline for all targets compiled in 95.033 ms.

| Target | Artifact Size | Verification / Hardware Proof |
|---|---:|---|
| CUDA PTX (`sm_120`) | Q8 matrix-vector kernel | PTX 8.7, warp reduction, one 32-thread block per output row |
| Apple Silicon Metal 4 (MSL) | `1,233 B` | `static_assert(sizeof(Q8MatVecUniforms) == 16)`, `simd_sum`, UMA layout |
| Vulkan 1.3 GLSL 450 compute | `1,496 B` | `glslangValidator -V --target-env vulkan1.3` + `spirv-val` PASS |
| WebGPU WGSL + Elio WebGL2 Gather | `1,597 B` + `720 B` | `naga` PASS + `glslangValidator -S frag` PASS |
| Native CPU (`ftlc -std=gnu23 -O3 -mavx2 -mfma`) | `4,416 B` ELF | `zero_alloc=true` (`allocates: null`) |
| `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2) | `8` asm kernels (`3,489 B` `.text`) | `CGO_ENABLED=0 go vet .` PASS, `-race` pure Go twin PASS |
| Freestanding WASM32 (`emit/wasm32`) | `2,364 B` (`1,242 B` gz) | `0` imports, executed live in Node |

- 4-Way Numerical Parity (Ref / Native `ftlc -O3` / GoPkg `.s` + `-race` / WASM32 Node): `q8_nat=7.63e-06`, `q4_wasm=1.19e-06`, `silu_wasm=0.00e+00`, `@grad` LoRA vs central FD `1.74e-11`, `@grad` LoRA native vs WASM32 `0.00e+00` (exact), `topk=0x600000003` (exact across all 4 engines).
- `CGO_ENABLED=0` GoPkg AVX2 Latency (`GOMAXPROCS=1`): `Q8Matvec16x64` `613.0 ns/op`, `Q4Matvec16x64` `575.2 ns/op`, `RMSNorm256` `150.8 ns/op`, `SiLU256` `100.7 ns/op` (all `0 B/op | 0 allocs/op`).
- MSE Monotonicity (`dim=128`): `1b=3.7127e-01 > 2b=1.1973e-01 > 3b=3.4354e-02 > 4b=9.5707e-03`.
- `IPQuantizer` Unbiasedness (`n=1,000`, non-unit): `1b mean_err=+1.6950`, `2b=+0.0426`, `3b=-0.5736`, `4b=-0.0597` (`0 allocs/op` on all `ScorePrepared`).
- `2.5-bit SplitIPQuantizer` (32 outlier channels, `10x` std): `RMSE=81.26` vs uniform `2-bit RMSE=152.86` (`1.88x` lower error).
- `KVCachePage` (`64x128`, `4b/4b`): `attention_cos=0.995935`, `8,960 B` vs `65,536 B` fp32 (`7.31x` compression).

| Benchmark | Latency | Memory | Allocs |
|---|---:|---:|---:|
| `BenchmarkMSEQuantize128_4Bit-4` | `1,961 ns/op` | `0 B/op` | `0 allocs/op` |
| `BenchmarkMSEScorePrepared128_4Bit-4` | `94.60 ns/op` | `0 B/op` | `0 allocs/op` |
| `BenchmarkIPScorePrepared128_3Bit-4` | `128.2 ns/op` | `0 B/op` | `0 allocs/op` |
| `BenchmarkKVCacheAttention64x128-4` | `97,360 ns/op` | `2 B/op` | `0 allocs/op` |

#### The `cells` sandbox

`cells` is a separate project that ran Kuda programs for the Go-based compiler. The table compares two versions of it.

| Subsystem | Previous Go `cells` Baseline | `ftlc -O3` C23 Data Plane + `cap9p` + `seccomp` | Measured Gain |
|---|---|---|---|
| Data-Plane Binary Size | `cmd/cells` (`7.18 MB`) + `cells-guest-init` (`6.37 MB`) = `13.55 MB` | `cells-shim` (`19.5 KB`) + `cells-zygote` (`16.6 KB`) + `cells-cellmount` (`13.4 KB`) + `cells-guest-init` (`10.4 KB`) = `59.9 KB` | `226.2x` smaller (`0 / 66` allocs) |
| Tier-1 `linux-ns` Spawn + Exec (`/bin/true`) | `p50 = 13.22 – 15.15 ms`, `p99 = 40.71 ms`, `7.15 MB` child RSS | `cells-zygote`: `p50 = 6.34 – 6.96 ms`, `p99 = 11.30 ms`, `1.22 MB` child RSS + `36–40 KiB` zygote RSS | `2.2x` faster `p50`, `3.6x` lower `p99`, `5.8x` lower RSS |
| 8-Way Parallel Verification Burst | `266 – 270 cells/sec` (`28.5 ms` wall) | `660 – 716 cells/sec` (`10.9 ms` wall, `1.36 ms/cell` effective) | `2.48x – 2.65x` higher throughput |
| 32 MiB `CELLBIN\x01` `.cell` Attach | `format.Materialize`: `66.3 – 87.2 ms`, `32.00 MiB` unpacked to disk, `137.5 MiB` Go heap churn | `cellbin_mmap` (`PROT_READ, MAP_SHARED`): `58.6 – 82.5 µs` attach, `0 B` disk writes, `0 B` heap (`2.58 – 3.18 GiB/s` SHA-NI verify) | `>1,050x` faster attach, `100%` unpack disk I/O eliminated |
| 9P2000.L Synthetic Capability Server (`cap9p`) | External HTTP/JSON gateway only | `36.35 KiB` (`< 64 KiB`) zero-alloc C23 `9P2000.L` server: `4.70 µs` hot `Tread`, `22.2 µs` full `Twalk+Tlopen+Tread+Tclunk`, `1.8 – 5.1 GiB/s` zero-copy `/pkg/*` `writev` | Microsecond Plan 9 capability mounts over `AF_UNIX` / `virtio-9p` |
| Kernel Seccomp-BPF Enforcement (`cells/seccomp`) | `Capabilities.Seccomp = false` on `linux-ns` | `52`-insn (`416 B`) stack-built cBPF (`179 ns` build, `102–142 µs` `TSYNC` install, `+16.9 ns` `getpid` delta) blocking `20 / 20` dangerous syscalls | Closes kernel attack surface (`kexec_load`, `bpf`, `ptrace`, `userfaultfd`, `io_uring`, post-pivot `mount`, raw `AF_INET`) |
| Tier-2 MicroVM `cells-guest-init` RPC | `27.07 – 27.56 ms` (25 ms readiness poll), `11.4 – 12.3 MiB` RSS | Push-ready binary `CELLRPC1`: `0.80 – 0.90 ms` `p50`, `44 – 48 KiB` daemon RSS | `30x – 34.5x` faster RPC, `270x` lower guest RAM |
