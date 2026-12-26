# Kuda (`δ&`) Scientific & Next-Gen ML Standard Library (`std/sci/`) — Verification & Benchmark Results

**Environment**: `go1.26.11 linux/amd64`, `ftlc 0.4.23 (x64-linux)`, `zig cc 0.15.2` (`wasm32-freestanding + simd128`), `Intel(R) Core(TM) Ultra 9 285` (AVX2 + FMA, 48 KiB L1d, 3 MiB L2, 36 MiB L3), `GOMAXPROCS=1`, `CGO_ENABLED=0`.

---

## 1. Executive Summary

`std/sci` delivers Kuda (`δ&`)'s zero-GC scientific computing and ML runtime across three unified execution tiers from a single mathematical specification:

1. **Zero-GC Strided `Tensor[T]` / `ViewND` + Deterministic `Arena` (`tensor.go`, `c23/kuda_sci.h`)**:
   - Inline `MaxRank=8` value-type `ViewND` supporting **Row-Major (C/ML)** and **Column-Major (Fortran/BLAS)** layouts with both **`Base0` (0-based)** and **`Base1` (1-based Fortran)** index descriptors.
   - `O(1)` zero-copy, zero-allocation `Transpose`, `Permute`, `Slice`, `Select`, `Reshape` (including `-1` inference across Row-Major and Col-Major contiguous views), `BroadcastTo` (stride-0), and `WithBase`.
   - 64-byte cacheline-aligned bump `Arena` (`Mark`/`Restore`/`Reset`) yielding **`0 B/op`, `0 allocs/op`** across every scientific and autodiff hot loop.
2. **`CGO_ENABLED=0` Dual-Mode Plan 9 `.s` AVX2+FMA Bridge (`kernels_amd64.s`, `kernels_amd64.go`, `gen_asm.go`)**:
   - Compiles 7 self-contained AVX2+FMA leaf microkernels (`2,623 B` total `.text`, `0 B` `.rodata`, `0` RIP-relative accesses) via `ftlc -std=gnu23 -g -O3 -march=haswell --facts`, statically verifying `allocates == nil`, `syscall == nil`, `calls == []`, `frame_bytes == 0`, `spill_slots == 0`, zero touches of `R14`/`BP`/`SP`/`RBX`/`R12..R15`, and mandatory `VZEROUPPER` (`c5 f8 77`) before `RET`.
   - Delivers **`86.04 GFLOP/s` (`87.62` peak) single-core `SGEMM 256×256`**, **`41.34 GFLOP/s` (`43.73` peak) `DGEMM 128×128`**, **`21.39 GB/s` (`22.75` peak) / `37.85 GFLOP/s` `Q8_0` Block-32 LLM MatVec**, and **`3.73 GB/s` (`3.99` peak) `Philox4x32-10`** inside pure `CGO_ENABLED=0` Go with **`0 allocs/op`**.
   - Automatically falls back to `kernels_generic.go` (`//go:build race || !amd64 || purego`) for **100% ThreadSanitizer `-race` coverage** and instant `CGO_ENABLED=0` cross-compilation across `9 / 9` OS/arch targets.
3. **Unified Freestanding C23 (`c23/kuda_sci.h`) for Native `ftlc -O3 -march=native` AND Browser `wasm32 + simd128`**:
   - Compiles with `ftlc -std=gnu23 -O3 -march=native --facts` in **`175 ms`** into a **`61,696 B` (`60.25 KiB`) static ELF** hitting **`91.73 GFLOP/s` `SGEMM 256×256`**, **`42.94 GFLOP/s` `DGEMM 128×128`**, **`27.72 GB/s` (`49.07 GFLOP/s`) `Q8_0` MatVec**, **`27.5 µs` `FFT-4096`**, **`72.3 µs` `Cholesky 128×128`** (`4.44e-15` residual), **`4.91 GB/s` `Philox4x32-10`**, and **`18.7 µs` 2-layer MLP forward+backward autodiff** (`2.13e-10` vs central finite differences), with **`allocates: null` across 100% of kernel functions** and **`53` auto-vectorized AVX2 loops** confirmed by `ftlc --facts`.
   - Compiles the exact same `c23/kuda_sci.h` via `zig cc --target=wasm32-freestanding -nostdlib -msimd128 -O3` in **`470 ms`** into an **`18,224 B` (`17.8 KiB`) raw / `7,945 B` (`7.76 KiB`) gzip** freestanding `.wasm` module with **`0` host/WASI/libc imports**, **`11` exported functions**, and **`608` `0xfd` WebAssembly `simd128` prefix bytes**.

---

## 2. Head-to-Head Performance Benchmarks (`GOMAXPROCS=1`, Single Core)

Go benchmarks measured via `GOMAXPROCS=1 GOWORK=off CGO_ENABLED=0 go test -run='^$' -bench='^Benchmark' -benchmem -benchtime=500ms -count=3 ./std/sci` (reporting median of 3 runs). Native C23 measured via `ftlc --cache=off -std=gnu23 -O3 -march=native ./std/sci/c23/bench_native.c`.

| Workload | Pure-Go Reference (`cmd/compile`) | **`CGO_ENABLED=0` Plan 9 `.s` AVX2+FMA Bridge** | **Native C23 (`ftlc -O3 -march=native`)** | Bridge vs Pure-Go | Native vs Pure-Go | Heap Allocs (`B/op`, `allocs/op`) |
| --- | ---: | ---: | ---: | ---: | ---: | :---: |
| **`SGEMM 256×256` (`f32`, 33.55M FLOP)** | `4,400.0 µs` (`7.63 GFLOP/s`) | **`390.0 µs` (`86.04 GFLOP/s`, peak `87.62`)** | **`365.8 µs` (`91.73 GFLOP/s`)** | **`11.28x`** | **`12.03x`** | `0 B/op`, `0 allocs/op` |
| **`DGEMM 128×128` (`f64`, 4.19M FLOP)** | `603.5 µs` (`6.95 GFLOP/s`) | **`101.5 µs` (`41.34 GFLOP/s`, peak `43.73`)** | **`97.7 µs` (`42.94 GFLOP/s`)** | **`5.95x`** | **`6.18x`** | `0 B/op`, `0 allocs/op` |
| **`Q8_0 MatVec 4096×1024` (4.74 MB traffic)** | `1,453.0 µs` (`3.26 GB/s`, `5.77 GFLOP/s`) | **`221.6 µs` (`21.39 GB/s`, `37.85 GFLOP/s`, peak `22.75 GB/s`)** | **`170.9 µs` (`27.72 GB/s`, `49.07 GFLOP/s`)** | **`6.56x`** | **`8.50x`** | `0 B/op`, `0 allocs/op` |
| **`FFT-4096` (`complex128`, in-place)** | `51.7 µs` | **`30.9 µs`** | **`27.5 µs`** | **`1.67x`** | **`1.88x`** | `0 B/op`, `0 allocs/op` |
| **`Cholesky 128×128` (`DPOTRF` + `DPOTRS`)** | `135.3 µs` | **`97.9 µs`** | **`72.3 µs`** | **`1.38x`** | **`1.87x`** | `0 B/op`, `0 allocs/op` |
| **`Philox4x32-10` (16,384 `u32` = 64 KiB)** | `160.2 µs` (`0.41 GB/s`) | **`17.6 µs` (`3.73 GB/s`, peak `3.99 GB/s`)** | **`13.3 µs` (`4.91 GB/s`)** | **`9.12x`** | **`12.0x`** | `0 B/op`, `0 allocs/op` |
| **`MLP 2-Layer Fwd+Bwd` (`B=16, 32→64→8`)** | `38.6 µs` | **`24.3 µs`** (`21.5 µs` min) | **`18.7 µs`** | **`1.59x`** | **`2.06x`** | `0 B/op`, `0 allocs/op` |
| **`Rosenbrock 32-D` (`Forward Dual`)** | `2.05 µs` | `2.05 µs` | — | — | — | `0 B/op`, `0 allocs/op` |
| **`Rosenbrock 32-D` (`Reverse Arena Tape`)** | `1.15 µs` | **`1.15 µs`** (`1.78x` faster than Forward Dual) | — | — | — | `0 B/op`, `0 allocs/op` |

---

## 3. Numerical Accuracy & Differential Parity Verification

| Kernel / Verification Gate | Required Tolerance | Measured Error / Result | Status |
| --- | :---: | :---: | :---: |
| **`SGEMM 256×256`** (Bridge vs PureGo vs Native `f64` ref) | `< 1e-4` | **`3.181e-07`** (Native vs `f64` ref) | **PASS** |
| **`DGEMM 128×128`** + Fortran Col-Major `Base1` `DGEMMView` | `< 1e-11` | **`1.110e-15`** | **PASS** |
| **`Q8_0` Block-32 MatVec** (Bridge vs PureGo & vs FP32 cosine) | `< 1e-4` / `cos > 0.9995` | **`5.534e-07`** exact dequant diff; **`cos > 0.9999`** vs FP32 | **PASS** |
| **`FFT-4096` (`complex128`)** (vs direct DFT, Parseval, `IFFT(FFT(x))`) | `< 1e-11` | **`1.221e-15`** round-trip max err | **PASS** |
| **`FFT-4096` (`complex64`)** (`IFFT(FFT(x))`) | `< 1e-4` | `< 1e-5` round-trip max err | **PASS** |
| **`Cholesky 128×128` (`DPOTRF`+`DPOTRS`, Row & Col Major)** | `< 1e-12` residual | **`4.441e-15`** (`||Ax - b||_inf`) | **PASS** |
| **`Philox4x32-10`** (3 Official Random123 KATs + AVX2 vs PureGo + `0xFFFFFFFE` wrap) | Bit-exact | **100% Bit-Exact** (`0x6627e8d5...`, `0x408f276d...`, `0xd16cfe09...`) | **PASS** |
| **`PCG64`** (Go vs C23 `__uint128_t` + `Advance(1000)` O(log N) jump) | Bit-exact | **100% Bit-Exact** (`9705778491962043240`) | **PASS** |
| **Forward-Mode `Dual<f64>` Rosenbrock 32-D** (vs Reverse Tape & Central FD) | `< 1e-6` | **`7.858e-08`** vs Central FD (`< 1e-10` vs Tape) | **PASS** |
| **Zero-GC Arena Reverse-Mode 2-Layer MLP (`32→64→8`, `B=16`)** (vs General Tape & Central FD) | `< 1e-6` | **`2.133e-10`** vs Central FD (`< 1e-12` Fused vs General Tape) | **PASS** |

---

## 4. `ftlc --facts` Zero-Allocation & AVX2 Vectorization Audit

### 4.1 Native C23 Kernel Functions (`ftlc -std=gnu23 -O3 -march=native --facts`)

| Function | `.text` Bytes | Frame / Spills | `allocates` | `syscall` | Auto-Vectorized Loops (`--facts`) + Explicit AVX2/FMA |
| --- | ---: | :---: | :---: | :---: | --- |
| `kuda_kernel_axpy_f32` | `105 B` | `0 B / 0` | `null` | `null` | `1` auto-vectorized (`float lanes`, Fortran `restrict`) |
| `kuda_kernel_relu_f32` | `165 B` | `0 B / 0` | `null` | `null` | `1` auto-vectorized (`float lanes`, Fortran `restrict`) |
| `kuda_kernel_scale_f32` | `91 B` | `0 B / 0` | `null` | `null` | `1` auto-vectorized (`float lanes`, Fortran `restrict`) |
| `kuda_kernel_axpy_f64` | `105 B` | `0 B / 0` | `null` | `null` | `1` auto-vectorized (`float lanes`, Fortran `restrict`) |
| `kuda_kernel_sgemm` | `2,828 B` | `472 B / 10` | `null` | `null` | `8` auto-vectorized + explicit `6×16` AVX2+FMA microkernel |
| `kuda_kernel_dgemm` | `2,410 B` | `344 B / 10` | `null` | `null` | `7` auto-vectorized + explicit `4×8` AVX2+FMA microkernel |
| `kuda_kernel_q8_0_gemv` | `799 B` | `0 B / 0` | `null` | `null` | Explicit 4-row AVX2+FMA (`vpmovsxbd` + `vcvtdq2ps` + `vfmadd231ps`) |
| `kuda_kernel_fft_c128` | `1,073 B` | `32 B / 3` | `null` | `null` | `2` auto-vectorized + explicit AVX2+FMA butterflies |
| `kuda_kernel_cholesky_solve` | `1,693 B` | `0 B / 0` | `null` | `null` | `5` auto-vectorized + explicit AVX2+FMA `dot`/`axpy` |
| `kuda_kernel_philox_fill` | `1,273 B` | `40 B / 1` | `null` | `null` | Explicit 4-way 64-bit AVX2 `vpmuludq` |
| `kuda_kernel_dual_rosenbrock` | `240 B` | `0 B / 0` | `null` | `null` | Zero-frame scalar forward-mode Dual |
| `kuda_mlp2_fwd_bwd` | `4,616 B` | `896 B / 42` | `null` | `null` | `10` auto-vectorized + explicit AVX2+FMA `dot`/`axpy` |
| **TOTAL (All Kernel Functions)** | — | — | **`0` Allocs** | **`0` Syscalls** | **`53` auto-vectorized loops (`36` in kernels + `17` in driver) + explicit AVX2/FMA** |

### 4.2 Plan 9 `.s` Embedded Microkernels (`gen_asm.go`, `2,623 B` total `.text`, `0 B` `.rodata`)

| C Symbol | Go Stub | `.text` | `frame_bytes` / `spills` | `allocates` | Forbidden Regs (`R14`, `BP`, `SP`, `RBX`, `R12..R15`) | `YMM` / `VZEROUPPER` |
| --- | --- | ---: | :---: | :---: | :---: | :---: |
| `kuda_asm_sgemm_uk_6x16` | `sgemmUK6x16Asm` | `286 B` | `0 / 0` | `null` | `0` | `true` / `true` |
| `kuda_asm_dgemm_uk_4x8` | `dgemmUK4x8Asm` | `196 B` | `0 / 0` | `null` | `0` | `true` / `true` |
| `kuda_asm_q8_0_gemv_4rows` | `q8Gemv4RowsAsm` | `509 B` | `0 / 0` | `null` | `0` | `true` / `true` |
| `kuda_asm_dot_f64` | `dotF64Asm` | `366 B` | `0 / 0` | `null` | `0` | `true` / `true` |
| `kuda_asm_axpy_f64` | `axpyF64Asm` | `351 B` | `0 / 0` | `null` | `0` | `true` / `true` |
| `kuda_asm_fft_block_f64` | `fftBlockF64Asm` | `116 B` | `0 / 0` | `null` | `0` | `true` / `true` |
| `kuda_asm_philox4x32_fill_u32` | `philoxFillU32Asm` | `799 B` | `0 / 0` | `null` | `0` | `true` / `true` |

---

## 5. Toolchain & Cross-Compilation Matrix (`13 / 13 PASS`)

| Gate / Target | Active Path | Result |
| --- | --- | :---: |
| `GOWORK=off CGO_ENABLED=0 go vet ./std/sci` | Plan 9 `.s` (`asmdecl`) + Go | **PASS** |
| `GOWORK=off CGO_ENABLED=0 go test -count=1 ./std/sci` | Plan 9 `.s` AVX2+FMA + `ftlc --facts` + `wasm32+simd128` | **PASS** |
| `GOWORK=off CGO_ENABLED=0 go test -tags purego -count=1 ./std/sci` | Pure-Go Reference | **PASS** |
| `GOWORK=off go test -race -count=1 ./std/sci` | Pure-Go Reference (Full TSan coverage) | **PASS** |
| `CGO_ENABLED=0` Cross-Build (`linux/amd64`, `windows/amd64`, `plan9/amd64`) | `kernels_amd64.s` (AVX2+FMA) | **3 / 3 PASS** |
| `CGO_ENABLED=0` Cross-Build (`linux/arm64`, `darwin/arm64`, `wasip1/wasm`, `js/wasm`, `linux/386`, `linux/riscv64`) | `kernels_generic.go` (Pure-Go) | **6 / 6 PASS** |

---

## 6. Track 4 M2: Compile-Time `@grad` MIR Reverse-Mode Autodiff (`grad_mir.go`)

`DifferentiateFunc(mod, fnName)` and `ExpandGradAttrs(mod)` compile pure `@grad`-annotated Kuda `.kd` functions directly at the Typed MIR level (`ir.Module` -> `<fn>_grad`), generating zero-libm, zero-import pure polynomial math helpers (`__kuda_ad_{exp,log,sin,cos,tanh,sigmoid,relu}_f{64,32}`), static unrolling for constant-bound loops, checkpointed `O(1)`-memory reverse loops for dynamic additive reductions, and structured `If`/`Else` adjoints.

Verified end-to-end across **5 real Kuda `.kd` functions** compiled via `frontend.Compile`:
- `rosenbrock_grad` (polynomial nonlinear objective)
- `logreg_loss_grad` (dynamic `for i in 0..w.len` dot product + `math::sigmoid`, `math::log`, `math::sin`)
- `mlp2_scalar_grad` (2-layer scalar MLP with `math::tanh`)
- `piecewise_loss_grad` (`if`/`else` both branches + `math::relu`, `math::abs`, `math::sqrt`, `math::cos`, `math::exp`)
- `unroll_tanh4_grad` (constant-bound unrolled 4-step nonlinear `math::tanh` recurrence)

| Backend / Verification Gate | Result | Notes |
| --- | :---: | --- |
| `emit/c23` -> `ftlc -std=gnu23 -O3 --facts` | **PASS** | **`allocates: null`**, `syscall: null` across 100% of synthesized `*_grad` & `__kuda_ad_*` helpers |
| `emit/wasm32` -> Live Node `v26.12.1` | **PASS** | **`6,916 B` raw**, **`0` imports** (zero libm / zero WASI), `12` exports |
| Gradient Accuracy vs Central Finite Differences (`eps=1e-6`) | **PASS** | **`max_fd_err = 7.754e-09`** (`< 1e-7` gate cleared by `12.9x`) |
| Native `ftlc -O3` vs Freestanding `wasm32` Parity | **PASS** | **`max_native_vs_wasm_err = 2.842e-14`** (`< 1e-11` gate cleared by `350x`) |
| Impure Function Rejection (`uses /clock:ro`) | **PASS** | `DifferentiateFunc` rejects capability-bearing functions cleanly |

---

## 7. Track 4 M3: Unified `/gpu` ML Compute Pipeline (`gpu_ml.go`)

`gpu_ml.go` lowers quantized `Q8_0` Block-32 MatVec (portable extension-free `uint32`-packed `int8` words) and 16×16 shared-memory tiled `SGEMM` across all 4 shader targets through `std/gfx3d`'s uniform parity gate, Elio 6-rule Gather checker, `FrameGraph` DAG with transient buffer aliasing, and 4-byte aligned Plan 9 `/gpu` binary command stream (`MockGPU`).

| Artifact / Gate | Validator | Result | Details |
| --- | --- | :---: | --- |
| `q8_0_matvec` & `sgemm_tiled` WGSL | `naga` (`~/.cargo/bin/naga`) | **PASS** | `1,539 B` & `1,621 B`, `ZeroDriftOK: true` (`16 B` / `32 B` uniforms) |
| `q8_0_matvec` & `sgemm_tiled` GLSL 450 -> SPIR-V | `glslangValidator -V` + `spirv-val` | **PASS** | Vulkan 1.2 SPIR-V validated cleanly |
| `q8_0_matvec` & `sgemm_tiled` MSL | `std/gfx3d.VerifyUniformParity` | **PASS** | UMA `[[buffer(0..4)]]` layout locked (`std140 == std430 == metal`) |
| Elio WebGL2 Gather (`RGBA32F` `texelFetch`) | `CheckGather` + `glslangValidator` | **PASS** | `q8_0_matvec` (`765 B`, `16 B/px`) -> `webgl2-gather-fragment`; `sgemm_tiled` (shared mem/barriers) -> `kuda-cpu-wasm32-simd128` |
| Multi-Pass `FrameGraph` (`q8_0` -> `relu` -> `sgemm` -> `readout`) | `BuildMLInferenceFrameGraph` | **PASS** | Out-of-order topo-sort, `17,408 B -> 16,896 B` (`saved=512 B`), SHA-256 `e2db093cf1b07cae...` |
| Plan 9 `/gpu` Binary Stream (`MockGPU`) | `EncodeMLComputeStream` | **PASS** | `9` buffers, `5,525,552 B` uploaded, `11` cmds, `2` dispatches, `1` submit, `InPass=false` |
| Differential Parity vs AVX2 Plan 9 `.s` | `TestGPUMLReferenceParityVsAVX2` | **PASS** | `Q8_0 256×512` `1.144e-05` (`0.000e+00` PureGo); `SGEMM 64×64×64` `5.722e-06` (`rel=1.964e-07`) |
| Runtime Decoupling | `TestNoParserOrEmitterImportsInSciRuntime` | **PASS** | `0` `gotreesitter`/`grammargen`/`frontend`/`emit/` imports in `std/sci` runtime |

---

## 8. Reproduction

```bash
GOWORK=off CGO_ENABLED=0 go vet ./std/sci
GOWORK=off CGO_ENABLED=0 go test -v -count=1 ./std/sci
GOWORK=off CGO_ENABLED=0 go test -tags purego -count=1 ./std/sci
GOWORK=off go test -race -count=1 ./std/sci
GOMAXPROCS=1 GOWORK=off CGO_ENABLED=0 go test -run='^$' -bench='^Benchmark' -benchmem -benchtime=500ms -count=3 ./std/sci
```
