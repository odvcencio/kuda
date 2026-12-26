# Phase 13A: `dsl/eos` — Eos-over-Kuda Results

Backed Eos (`.eos` inference-first GPU tensor/MoE/quantization DSL) directly on Kuda (`github.com/odvcencio/kuda`) inside `dsl/eos/` with zero external dependencies, zero edits to sibling `eos`, zero host paths, and zero aggregate `gotreesitter/grammars` catalog imports.

## Package Layout (`4,769` LOC)

| File | LOC | Role |
| --- | ---: | --- |
| `ast.go` | 397 | AST definitions (`config`, `const`, `type`, `param`, `state`, `pipeline`/`kernel`/`layer`/`graph`/`block`, expressions, attributes, tensor types) |
| `parser.go` | 1,179 | Zero-dep lexer + recursive-descent parser (`Parse`, `ParseString`, `ParseByteSize`, `FormatExpr`, `HasAttr`) |
| `lower.go` | 952 | `.eos -> ir.Module` lowerer, `@wire` quant blocks (`Q4Block` 18 B, `Q8_0Block` 36 B, `TQ3G128Block` 50 B), `std/gfx3d.FrameGraph`, flat single-loop zero-alloc MIR kernels, `@grad` LoRA via `std/sci.DifferentiateFunc` |
| `verify.go` | 679 | Symbolic shape/group/MoE verification, `EstimateMemory` + `@budget` VRAM gate, `EmitEOSLean` Lean 4 proof export |
| `compile.go` | 685 | Unified 6-target compiler (`CompileAll`), `.mll.receipt.json` (`kuda.eos.mll.v1`), SLSA v1.0 provenance (`attest.GenerateProvenance`) |
| `eos_test.go` | 777 | Corpus parse/lower test, dep isolation, VRAM/Lean 4 CST proof, 6-target live validators, 4-way numerical parity & `@grad` LoRA checks |
| `bench_test.go` | 100 | `BenchmarkEOSParseAndLower` + `TestMeasureEOSGoPkgLatency` |

## Exported API (for `cmd/kuda` Integration)

- Parsing & formatting: `Parse`, `ParseString`, `ParseByteSize`, `FormatExpr`, `HasAttr`
- Lowering: `Lower`, `LowerPipeline` (`LowerOptions`, `GraphSpec`, `KernelOp`)
- Verification & proofs: `VerifyGraph`, `EstimateMemory`, `BytesForElements`, `EmitEOSLean` (`VerifyOptions`, `BudgetOptions`, `ProofReport`, `MemoryReport`, `ShapeCheck`)
- Compilation & receipts: `CompileAll`, `FindNode`, `FindNaga` (`CompileOptions`, `CompiledBundle`, `MLLReceipt`)
- Quantization constants: `Q4GroupSize` (32), `Q4BlockBytes` (18), `Q8GroupSize` (32), `Q8BlockBytes` (36), `TQ3GroupSize` (128), `TQ3G128BlkBytes` (50)

## Real Eos Corpus Parse & Lower Rate (Read-Only)

`TestParseRealEosCorpusReadOnly` parses and lowers every `.eos` file in sibling `../eos/{examples,models}/` (optional via `EOS_DIR`):

- **Parse & lower rate:** **19 / 19 (100%)** (`16/16` `examples/*.eos` + `models/dense_gqa.eos`, `models/gated_recurrent.eos`, `models/nemotron_h.eos`)
- `BenchmarkEOSParseAndLower` (`GOMAXPROCS=1`, `-benchtime=250ms`): `91,149 ns/op`, `161,016 B/op`, `1,121 allocs/op` (`3,433` iters)

## Static Verification, VRAM Proof & Lean 4 Export

`TestVerifyGraphShapeVRAMAndLean4`:

- **Flagship memory proof (`N=2048, D=256, E=8, top_k=2`):** `weights=385,824 B`, `kv=0 B`, `transient=16,384 B`, `saved=1,024 B`, `total=402,208 B`
- **Lean 4 export:** `13` theorems emitted and CST-validated live via leaf `github.com/odvcencio/gotreesitter/grammars/lean` (`0` errors, `0` `MISSING`, `0` `unknown_token`)
- **Negative gates verified:**
  - VRAM oversubscription (`N=65536, D=2048, E=16`, `MaxVRAMBytes=1 MiB`) rejected before weight loading
  - Unaligned quantization group (`D=30`) rejected with `quant_group` failure
  - MoE routing overflow (`top_k=16 > E=8`) rejected with `moe_topk` failure

## 6-Target Unified Compilation & Live Validators

`TestSixTargetCompileAndLiveValidators` compiled the flagship pipeline from ONE `ir.Module` in **`95.033 ms`** (non-race) / **`272.054 ms`** (`-race`):

| Target | Artifact Size | Live Validator / Gate Result |
| --- | ---: | --- |
| CUDA PTX (`sm_120`) | `2,212 B` | `.version 8.5`, `.target sm_120`, `shfl.sync.down.b32`, `fma.rn.f32`, `0` `.local` spills |
| Apple Silicon Metal 4 MSL | `1,233 B` | `static_assert(sizeof(Q8MatVecUniforms) == 16)`, `simd_sum`, `[[buffer(0)]]` |
| Vulkan 1.3 GLSL 450 compute | `1,496 B` | `glslangValidator -V --target-env vulkan1.3` + `spirv-val --target-env vulkan1.3` **PASS** |
| WebGPU WGSL | `1,597 B` | `naga` **PASS** |
| Elio WebGL2 Gather fragment | `720 B` | `glslangValidator -S frag` **PASS** (`webgl2-gather-fragment`) |
| Native CPU C23 (`ftlc -O3 -mavx2 -mfma --facts`) | `4,416 B` static ELF | `zero_alloc=true` (`allocates: null`) across all emitted kernels |
| `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2) | `8` asm kernels, `3,489 B` `.text` | `CGO_ENABLED=0 go vet .` **PASS**; zero `R14`/`RBP`/`CALL`/`SYSCALL` |
| Freestanding WASM32 (`emit/wasm32`) | `2,364 B` raw / `1,242 B` gz | Valid WASM header, zero imports (scalar kernels; `emit/wasm32` supports `0xFD` `simd128` for vector MIR ops) |
| Receipt & Attestation | `.mll.receipt.json` (`kuda.eos.mll.v1`) | SLSA v1.0 `attest.VerifyProvenance` **PASS** + 1-byte tamper rejected |

### Flat Single-Loop Plan 9 ABI Fix

Initial nested-loop `eos_q8_matvec` / `eos_q4_matvec` kernels caused `ftlc -O3 -march=haswell` to spill into callee-saved `r14` (rejected by `emit/gopkg`'s Go `g`-pointer ABI gate: 163 instructions, 4 callee-saved pushes). Flattening both kernels to single-loop layouts with branchless `(raw ^ 128) - 128` sign extension in `dsl/eos/lower.go` reduced `eos_q8_matvec` to 45 instructions (only `push rbx`) and `eos_q4_matvec` to 55 instructions (only `push rbx, r12`), keeping all 8 exported kernels (including `eos_lora_loss_grad`) inside `emit/gopkg` Plan 9 `.s` AVX2 with zero edits to `emit/gopkg/`.

## 4-Way Numerical Parity & `@grad` LoRA

`TestNumericalParityRefNativeGoPkgWasm32AndGradLoRA` executed Go Ref, Native `ftlc -O3 -mavx2 -mfma`, `CGO_ENABLED=0` GoPkg Plan 9 `.s` AVX2 (plus `-race` pure Go fallback), and freestanding WASM32 in Node v26.12.1:

| Check | Measured Max Abs Error | Limit |
| --- | ---: | ---: |
| `eos_q8_matvec` (native vs ref) | `7.63e-06` | `1e-5` |
| `eos_q4_matvec` (WASM32 vs ref) | `1.19e-06` | `1e-5` |
| `eos_silu` (WASM32 vs ref, zero-libm Taylor) | `0.00e+00` | `1e-5` |
| `eos_lora_loss_grad` vs central FD | `1.74e-11` | `1e-6` |
| `eos_lora_loss_grad` (native vs WASM32) | `0.00e+00` | `1e-12` |
| `eos_topk_pair` (all 4 engines) | `0x600000003` (exact) | exact |

## `CGO_ENABLED=0` GoPkg Plan 9 `.s` AVX2 Benchmarks

Measured on `Intel(R) Core(TM) Ultra 9 285` (`linux/amd64`, `GOMAXPROCS=1`, `CGO_ENABLED=0`, `-benchtime=250ms`, `-benchmem`):

| Kernel | Iterations | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: | ---: |
| `BenchmarkEosQ8Matvec16x64` | 427,563 | `613.0` | `0` | `0` |
| `BenchmarkEosQ4Matvec16x64` | 506,662 | `575.2` | `0` | `0` |
| `BenchmarkEosRMSNorm256` | 1,961,110 | `150.8` | `0` | `0` |
| `BenchmarkEosSiLU256` | 2,699,466 | `100.7` | `0` | `0` |

## Verification Commands & Hygiene

- `GOWORK=off CGO_ENABLED=0 go vet ./dsl/eos` — **PASS**
- `GOWORK=off go test -race -v -count=1 ./dsl/eos` — **6/6 PASS** (`5.561s`)
- `GOMAXPROCS=1 GOWORK=off go test -run '^$' -bench=. -benchmem -benchtime=250ms ./dsl/eos` — **PASS**
- `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 GOWORK=off go build ./dsl/eos` — **PASS**
- `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 GOWORK=off go build ./dsl/eos` — **PASS**
- `CGO_ENABLED=0 GOOS=wasip1 GOARCH=wasm GOWORK=off go build ./dsl/eos` — **PASS**
- `TestNoAggregateGrammarsCatalogDependency` — **PASS** (0 catalog imports)
- Host path & legacy prefix scan — **0 matches**
- `dsl/eos/` left **uncommitted** per Phase 13A instructions.

## Notes / Limits

- CUDA PTX (`sm_120`) and Metal 4 MSL outputs are emitted and structurally verified (`shfl.sync.down.b32`, `0` `.local` spills, `static_assert`), not executed live on GPU hardware in this run.
- `emit/wasm32` produces scalar freestanding WASM32 for the current scalar `ir.Module` kernels (zero imports); vector `0xFD` `simd128` emission in `emit/wasm32` activates when `vec4f` IR ops are lowered.
