# `std/gfx3d` — Verification & Benchmark Results

Zero-GC SIMD 3D runtime, author-once multi-GPU shader emitter, Elio-style WebGL2 gather lowering & `FrameGraph` memory aliasing, and Plan 9 `/gpu` binary command stream for Kuda (`github.com/odvcencio/kuda/std/gfx3d`).

## Environment

- Host CPU: `Intel(R) Core(TM) Ultra 9 285` (AVX2 + FMA)
- Go: `/usr/local/go/bin/go` (`CGO_ENABLED=0` for runtime/cross-builds; `-race` for race verification)
- Native C23 compiler: `ftlc 0.4.23 (x64-linux)`
- WebAssembly compiler: `zig cc --target=wasm32-freestanding -nostdlib -msimd128 -O3`
- JS runtime: Node `v26.12.1`
- Shader validators: `naga`, `glslangValidator`, `spirv-val`

## Package Contents

| File | Role |
| --- | --- |
| `math.go` | Zero-GC math types (`Vec3f`, `Vec4f`, `Quat`, `Mat4f`, `Transform`, `Camera` WebGPU `[0,1]` + Gribb-Hartmann frustum, `BVHNode`, `MaterialPBR`, `UniformSlab`, `DrawCmd`, `SceneFrameStats`) with compile-time `unsafe.Sizeof`/`Offsetof` proofs |
| `scene.go` | `SceneGraph`, `SceneNode`, `SceneArena` (`16,384` instances, `256` rigs x `64` bones, `32,768` BVH nodes) |
| `frame.go` | 3-stage frame loop: Kernel 1 (BVH refit & frustum cull), Kernel 2 (skeletal hierarchy & normal cofactors), Kernel 3 (draw-plan sort & uniform arena pack) |
| `kernels_amd64.{go,s}` | `NOSPLIT` Plan 9 AVX2 assembly kernels (`frame=0`, `spills=0`, `//go:noescape`) |
| `kernels_generic.go` | Pure-Go twin selected under `race \|\| !amd64 \|\| purego` |
| `c23/{kuda_gfx3d.h,scene_kernels.h,scene_kernels.c,gopkg_kernels.c,native_main.c}` | Shared freestanding C23 kernel source compiled by both `ftlc -O3` and `zig cc wasm32+simd128` |
| `shader.go` | Author-once emitter for WGSL, GLSL 300 es, GLSL 450, and MSL; reserved-keyword collision gate; `std140`/`std430`/Metal (`float3`, `float3x3`) layout parity gate; opt-in `ModLighting`/`ModCinema` tree-shaking; `SpecularMRT` fragment variant; SHA-256 sealed `ShaderArtifact` (zero parser imports) |
| `gather.go` | Elio-style 6-rule `CheckGather` + `#version 300 es` fullscreen fragment lowering using `texelFetch`; routes non-gather kernels (shared mem, barriers, atomics, scatter, aliased RW, `>4` outputs / `>32` B/px, reserved keywords / `std140` drift) to `"kuda-cpu-wasm32-simd128"` |
| `framegraph.go` | Multi-pass `FrameGraph` DAG: order-independent two-pass producer->consumer Kahn topological sort, WebGL2 gather/CPU routing, greedy interval-coloring transient buffer aliasing, SHA-256 `SealedArtifactDigest` |
| `gpu_cap.go` | Plan 9 `/gpu` binary command encoder (opcodes `16..20`, `32..40` matching `emit/js/cap_bridge.go`) + hermetic `MockGPU` |
| `gfx3d_test.go` | End-to-end correctness, parity, validator, aliasing, and live Node `/gpu` bridge tests + `BenchmarkGfx3DStepFrame` |

## Frame Engine Benchmarks (16,384 instances / 16,384 bones)

Command: `GOWORK=off CGO_ENABLED=0 GOMAXPROCS=1 go test -bench=BenchmarkGfx3DStepFrame -benchmem -benchtime=500ms -run='^$' ./std/gfx3d` (and `-tags purego`).

| Target | Iterations | Time / Frame | Heap Alloc | Allocs / Frame |
| --- | ---: | ---: | ---: | ---: |
| `std/gfx3d` AVX2 Plan 9 `.s` (`amd64`) | 511 | `1,222,735 ns/op` (`1.223 ms`) | `0 B/op` | `0 allocs/op` |
| `std/gfx3d` Pure Go (`-tags purego`) | 344 | `2,035,703 ns/op` (`2.036 ms`) | `0 B/op` | `0 allocs/op` |

AVX2 Plan 9 `.s` runs `1.66x` faster than pure Go with identical `0 B/op` / `0 allocs/op`.
For the full V8 TypeScript baseline comparison (`gosx` idiomatic vs flat `Float32Array` vs `wasm32+simd128` vs `ftlc -O3`), see [`../../bench/scene3d/RESULTS.md`](../../bench/scene3d/RESULTS.md).

## Native `ftlc -O3` & Freestanding `wasm32 + simd128`

| Artifact | Size | Verification |
| --- | --- | --- |
| `ftlc -std=gnu23 -O3 -march=native` (`scene_native`) | `56,320 B` | `--facts`: `11` kernel functions in `c23/scene_kernels.c`, `11/11` zero heap allocations (`allocates: null`), `11/11` zero syscalls, `9` vectorized loops |
| `zig cc --target=wasm32-freestanding -nostdlib -msimd128 -O3` (`scene_kernels.wasm`) | `13,912 B` raw / `5,635 B` gzip (`-9`) | `0` WebAssembly imports; live Node `v26.12.1` check vs native `ftlc` Frame 0 snapshot reports `maxErr = 0` on all `16,384 x 16` skin matrices |

## Test Suite & Verification Gates

All 7 tests pass under both `CGO_ENABLED=0` and `-race`, and `go vet ./std/gfx3d` exits `0`:

- `TestNoParserImportsInRuntimePackage` — confirms zero `gotreesitter`, `grammargen`, or `emit/` imports in the `std/gfx3d` runtime package (`emit/js` is test-only).
- `TestSceneGraphAndCameraFrustum` — verifies parent-child matrix propagation, invalid-parent error handling, and WebGPU `[0,1]` frustum culling.
- `TestZeroAllocAndDualModeParity` — confirms `0` allocs/frame via `testing.AllocsPerRun` and bit-exact parity (`eps = 0`) between AVX2 Plan 9 `.s` and `StepFramePureGo` across Frames `0`, `17`, and `499`.
- `TestCrossTargetFTLCAndWasmParityAndFacts` — builds & executes `ftlc -O3` native + `zig cc wasm32+simd128` + live Node `v26.12.1`, checks `ftlc --facts` (`11/11` zero-alloc, `>= 6` vectorized loops; observed `9`), and checks Go vs native parity (`<= 1e-5`) on Frames `0` & `499` plus `wasm32` vs native (`maxErr = 0`) on Frame `0`.
- `TestShaderMultiTargetEmissionKeywordsLayoutAndRealValidators`:
  - Rejects WGSL/GLSL/MSL reserved keywords and reserved prefixes (`kernel`, `sample`, `layout`, `match`, `in`, `out`, `gl_Pos`, `kd_x`).
  - Rejects unpadded `vec3f + float` (`std140` offset `12` vs Metal offset `16`) drift.
  - Verifies `ModLighting` / `ModCinema` tree-shaking and `SpecularMRT` dual-target variant generation across all 4 targets.
  - Validates real emitted shaders with `naga` (WGSL single-target & `SpecularMRT`), `glslangValidator` (GLSL 300 es vert/frag/`SpecularMRT`, GLSL 450 Vulkan `-V` vert/frag/`SpecularMRT`), and `spirv-val` (Vulkan SPIR-V output written strictly inside `t.TempDir()`).
- `TestElioGatherProfileAndFrameGraphAliasing`:
  - Emits `#version 300 es` `texelFetch` gather shader (`tonemap_gather`, `8 B/px` `RGBA16F`, 16 B aligned `GatherUniforms`) validated by `glslangValidator`.
  - Verifies every gather rule (`1..6`: shared mem, barrier, atomic, scatter, aliased RW, `>32 B/px`, reserved keyword, `std140`/Metal drift) falls back to `"kuda-cpu-wasm32-simd128"`.
  - Verifies out-of-order `FrameGraph` registration sorts topologically (`skinning -> bvh_refit -> cull -> tonemap -> present`), routes atomic cull to CPU fallback and tonemap to gather-fragment, aliases 4 transient `1 MiB` buffers down to `2 MiB` (`SavedBytes = 2 MiB`, `50%` reduction), and seals `SealedArtifactDigest` (SHA-256).
- `TestPlan9GPUStreamMockAndLiveNodeCapBridge` — verifies `MockGPU` execution (`10` ops) and live Node `v26.12.1` execution against `emit/js.EmitCapBridge`'s real Plan 9 `/gpu` `Fid` slab (zero-copy `ArrayBuffer` `writeBuffer`, `dispatchWorkgroups`, `draw`, `submit`, and zero handle leaks on `close`).

## Cross-Compilation (`CGO_ENABLED=0`)

- `GOOS=darwin GOARCH=arm64 go build ./std/gfx3d` — PASS
- `GOOS=windows GOARCH=amd64 go build ./std/gfx3d` — PASS
- `GOOS=wasip1 GOARCH=wasm go build ./std/gfx3d` — PASS
- `GOOS=plan9 GOARCH=amd64 go build ./std/gfx3d` — PASS

## Not Verified on This Host

- **Metal compiler (`xcrun metal`)**: unavailable on Linux; MSL output syntax and `float3`/`float3x3` layout parity are checked analytically via `VerifyUniformParity` rather than compiled with Apple's Metal toolchain.
- **Physical GPU driver execution**: WebGPU/WebGL2 shader execution and `/gpu` command dispatch were validated with `naga`, `glslangValidator`, `spirv-val`, `MockGPU`, and live Node `v26.12.1` against `emit/js.EmitCapBridge` with a mock `GPUDevice`.
- **Full `std/gfx3d` frame benchmark under `purego` inside Node/browser**: browser-side numbers live in `bench/scene3d/RESULTS.md` rather than duplicated here.
