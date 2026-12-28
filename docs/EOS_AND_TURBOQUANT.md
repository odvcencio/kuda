# Eos-over-Kuda (`dsl/eos/`) & TurboQuant (`std/turboquant`, `x/turboquant.kd`)

> This page describes the retired `dsl/eos` integration. For the current MLL directory command, see the [native compiler guide](NATIVE.md#inspect-a-model-directory).

Kuda (`δ&`) unifies **Eos** (`.eos` inference-first GPU tensor/MoE/quantization DSL) and **TurboQuant** (`arXiv 2504.19874` optimal vector/KV-cache quantization) directly on one zero-GC IR — compiling across CUDA PTX, Apple Silicon Metal 4, Vulkan 1.3 SPIR-V, WebGPU WGSL, Elio WebGL2 Gather, `ftlc -O3` native CPU, `CGO_ENABLED=0` GoPkg Plan 9 `.s` AVX2, and freestanding browser WASM32.

---

## 1. Eos-over-Kuda (`dsl/eos/`)

`dsl/eos/` (`4,769` Go LOC, zero external dependencies, zero aggregate `gotreesitter/grammars` imports) parses and lowers real `.eos` inference pipelines directly into pure, zero-alloc Kuda `ir.Module` graphs:

```sh
kuda eos verify examples/score.eos --vram-budget 1048576 --lean-out score.lean
kuda eos compile examples/score.eos --out-dir dist/score
```

- **Real Eos Corpus**: **`19 / 19` (`100%`)** parsed and lowered (`16/16` `examples/*.eos` + `models/{dense_gqa,gated_recurrent,nemotron_h}.eos`; `BenchmarkEOSParseAndLower`: `91,149 ns/op`, `161,016 B/op`, `1,121 allocs/op`).
- **Exact Quantization Block Layouts**: `@wire`-backed `Q4Block` (`Q4GroupSize`/`Q4BlockBytes`), `Q8_0Block` (`Q8GroupSize`/`Q8BlockBytes`), and `TQ3G128Block` (`TQ3GroupSize`/`TQ3G128BlkBytes`), plus `std/gfx3d.FrameGraph` transient-buffer aliasing.
- **Static Shape, Quantization, MoE & VRAM Proofs (`VerifyGraph`, `EstimateMemory`, `EmitEOSLean`)**:
  - Enforces matmul inner-dimension match, quantization group alignment (`D % 32 == 0` / `D % 128 == 0` — rejects `D=30`), MoE `top_k <= num_experts` (rejects `top_k=16 > E=8`), KV-cache bounds, and `@budget(vram=...)` oversubscription **before** loading weights (`weights=385,824 B`, `kv=0 B`, `transient=16,384 B`, `saved=1,024 B`, `total=402,208 B`).
  - **`13` Lean 4 theorems** CST-validated live via standalone leaf `github.com/odvcencio/gotreesitter/grammars/lean` (`0` CST errors).

The CUDA artifact provides a Q8 matrix-vector kernel. It takes separate row-major signed byte weights, float32 scales (one per 32 columns), a float32 input vector, a float32 output vector and two unsigned 32-bit dimensions (rows, columns). Columns must be a positive multiple of 32. Launch `eos_q8_matvec` with one block per row and exactly 32 threads per block. The compiler selects a PTX version for `--cuda-target` and rejects unknown targets. To check assembly for every architecture supported by your local `ptxas`, put it on `PATH` and run `go test -count=1 -run TestPTXTargets ./dsl/eos`.

### 1.1 Six Unified Targets From One `.eos` Pipeline (`CompileAll`, `95.033 ms`)

| Target | Artifact Size | Verification / Hardware Proof |
|---|---:|---|
| CUDA PTX (`sm_120`) | Q8 matrix-vector kernel | PTX 8.7, warp reduction, one 32-thread block per output row |
| Apple Silicon Metal 4 (MSL) | `1,233 B` | `static_assert(sizeof(Q8MatVecUniforms) == 16)`, `simd_sum`, UMA layout |
| Vulkan 1.3 GLSL 450 compute | `1,496 B` | **`glslangValidator -V --target-env vulkan1.3` + `spirv-val` PASS** |
| WebGPU WGSL + Elio WebGL2 Gather | `1,597 B` + `720 B` | **`naga` PASS** + **`glslangValidator -S frag` PASS** |
| Native CPU (`ftlc -std=gnu23 -O3 -mavx2 -mfma`) | **`4,416 B`** ELF | **`zero_alloc=true` (`allocates: null`)** |
| `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2) | `8` asm kernels (`3,489 B` `.text`) | `CGO_ENABLED=0 go vet .` PASS, `-race` pure Go twin PASS |
| Freestanding WASM32 (`emit/wasm32`) | **`2,364 B`** (`1,242 B` gz) | `0` imports, executed live in Node |

- **4-Way Numerical Parity (Ref / Native `ftlc -O3` / GoPkg `.s` + `-race` / WASM32 Node)**: `q8_nat=7.63e-06`, `q4_wasm=1.19e-06`, `silu_wasm=0.00e+00`, `@grad` LoRA vs central FD **`1.74e-11`**, `@grad` LoRA native vs WASM32 **`0.00e+00`** (exact), `topk=0x600000003` (exact across all 4 engines).
- **`CGO_ENABLED=0` GoPkg AVX2 Latency (`GOMAXPROCS=1`)**: `Q8Matvec16x64` **`613.0 ns/op`**, `Q4Matvec16x64` **`575.2 ns/op`**, `RMSNorm256` **`150.8 ns/op`**, `SiLU256` **`100.7 ns/op`** (all **`0 B/op | 0 allocs/op`**).
- **Sealed Receipts**: emits deterministic `.mll.receipt.json` (`kuda.eos.mll.v1`) + SLSA v1.0 provenance (1-byte tamper rejected).

Exported Go API (`github.com/odvcencio/kuda/dsl/eos`): `Parse`, `ParseString`, `ParseByteSize`, `FormatExpr`, `HasAttr`, `Lower`, `LowerPipeline`, `VerifyGraph`, `EstimateMemory`, `BytesForElements`, `EmitEOSLean`, `CompileAll`, `FindNode`, `FindNaga`.

---

## 2. TurboQuant (`std/turboquant` & `x/turboquant.kd`)

In Kuda, use `import x.turboquant`. The Go library remains at `github.com/odvcencio/kuda/std/turboquant`.

### 2.1 Library Architecture (`std/turboquant/`)

- **Gaussian Lloyd-Max Codebooks (`codebook.go`)**: Closed-form 1–8 bit optimal scalar centroids and boundaries with LSB-first `PackIndices`/`UnpackIndices` (round-trip verified on odd `dim=131`).
- **Orthogonal Rotation & MSE `Quantizer` (`quantizer.go`)**: Seeded deterministic `srhtRotation` (`splitmix64` + multi-round sign-flip/perm + in-place `FWHT`, `O(d log d)`), `Quantize`/`Dequantize`, and zero-alloc Asymmetric Distance Computation (`PrepareQuery`, `ScorePrepared`, `BatchScorePrepared`).
- **Unbiased Inner-Product `IPQuantizer` (`quantizer.go`)**: `bits == 1` uses pure 1-bit QJL; `bits in [2..8]` uses `(bits-1)`-bit MSE Lloyd-Max + 1-bit QJL residual so `E[<Quantize(x), y>] == <x, y>` for non-unit vectors.
- **Fractional `2.5-bit` `SplitIPQuantizer` & `KVCachePage` (`split_kv.go`)**: `SelectOutlierChannels` splits outlier vs regular channels (e.g. `32` outlier @ `4-bit` + `96` regular @ `2-bit`); append-only `KVCachePage` serializes via `TJKV\x01` (`MarshalBinary`/`UnmarshalBinary`).
- **GPU Compute Shaders (`gpu.go`)**: `EmitADCWGSL` (`874 B`, **`naga` PASS**), `EmitADCGLSL450` (`3,076 B` SPIR-V, **`glslangValidator -V` + `spirv-val` PASS**), and `EmitADCMSL` (`857 B`).

### 2.2 Verified Accuracy, Compression & Benchmarks

- **MSE Monotonicity (`dim=128`)**: `1b=3.7127e-01 > 2b=1.1973e-01 > 3b=3.4354e-02 > 4b=9.5707e-03`.
- **`IPQuantizer` Unbiasedness (`n=1,000`, non-unit)**: `1b mean_err=+1.6950`, `2b=+0.0426`, `3b=-0.5736`, `4b=-0.0597` (`0 allocs/op` on all `ScorePrepared`).
- **`2.5-bit SplitIPQuantizer` (32 outlier channels, `10x` std)**: **`RMSE=81.26` vs uniform `2-bit RMSE=152.86` (`1.88x` lower error)**.
- **`KVCachePage` (`64x128`, `4b/4b`)**: **`attention_cos=0.995935`**, **`8,960 B` vs `65,536 B` fp32 (`7.31x` compression)**.

| Benchmark | Latency | Memory | Allocs |
|---|---:|---:|---:|
| `BenchmarkMSEQuantize128_4Bit-4` | **`1,961 ns/op`** | **`0 B/op`** | **`0 allocs/op`** |
| `BenchmarkMSEScorePrepared128_4Bit-4` | **`94.60 ns/op`** | **`0 B/op`** | **`0 allocs/op`** |
| `BenchmarkIPScorePrepared128_3Bit-4` | **`128.2 ns/op`** | **`0 B/op`** | **`0 allocs/op`** |
| `BenchmarkKVCacheAttention64x128-4` | `97,360 ns/op` | `2 B/op` | **`0 allocs/op`** |

### 2.3 Embedded Kuda module (`x/turboquant.kd`)

The module exports `L2NormSqF32`, `FwhtInplaceF32`, `Pack2bit`, `Unpack2bit`, `Pack3bit`, `Unpack3bit`, `Pack4bit`, `Unpack4bit`, `QjlSignDotU64`, and `AdcScoreLut4bit`. The [execution test](../x/turboquant_exec_test.go) checks their results and verifies zero allocations with `ftlc --facts`.

See [`SPEC.md`](SPEC.md), [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md), and [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md).
