# GoSX `scene3d` 3-Kernel Suite on Kuda (`bench/scene3d`)

**Reproducible Benchmark & Parity Script**: `kuda run bench/scene3d/run_scene_bench.kd` (native C23, freestanding `wasm32+simd128`, and Kuda checks/facts; the historical Node V8 baseline scripts under `bench/scene3d/js/` were removed to shrink repository JS payload)
**Go Test & Race Suite**: `GOWORK=off CGO_ENABLED=0 go test ./bench/scene3d -count=1` and `GOWORK=off go test -race ./bench/scene3d -count=1`
**Host**: Intel Core Ultra 9 285 (x86-64 Linux, AVX2 + FMA), Go `1.25.1`, Node `v26.12.1` (V8 `14.6.202.34-node.40`), `ftlc 0.4.23 (x64-linux)`, `zig cc 0.15.2` (`wasm32-freestanding + simd128`).

---

## 1. Unified 3-Kernel GoSX `scene3d` Workload (`scene3d.kd`)

`bench/scene3d` models the three dominant per-frame CPU hot loops of GoSX's 137.4k-LOC `client/runtime/scene3d/*.ts` + `client/js/bootstrap-src/{11-scene-math.ts,15-scene-draw-plan.ts}` engine across **500 dynamic frames**:

1. **Kernel 1 — Dynamic BVH Refit & 6-Plane Gribb-Hartmann Frustum Culling (`16,384` dynamic instances)**:
   - Updates `16,384` spatially clustered (`32 x 16 x 32` cells) dynamic leaf AABBs, bottom-up refits **`32,767` `32-byte` `BVHNode`s** (`1.00 MiB`), extracts 6 WebGPU `[0, 1]` clip-space Gribb-Hartmann frustum planes (`11-scene-math.ts:764`), evaluates branchless signed frustum extents + camera depth, writes a **`512 x u32` (`16,384`-bit) visibility bitset**, and compacts `~11,339` visible instance IDs (~30.8% culled/frame).
2. **Kernel 2 — Skeletal Hierarchy & `Mat4` Skinning (`256` rigs x `64` bones = `16,384` joints)**:
   - Animates & normalizes `16,384` unit quaternions + non-uniform scales + translations (`sceneTRSToMat4`), performs **`32,768` `4x4` `f32` matrix multiplies/frame** (`16,384` parent-child hierarchy transforms + `16,384` inverse-bind skinning transforms, `animation.ts:31-130`), and packs **`16,384` `3x4` cofactor inverse-transpose normal matrices** (`sceneAffineNormalMatrix`).
3. **Kernel 3 — 64-Bit Draw-Plan Sort & 128-Byte Uniform Arena Pack (`~11,339` visible draws)**:
   - Packs deterministic 64-bit sort keys (`pass:2 | pipeline:4 | material:8 | depth_key:24 | mesh:12 | instance_id:14`, sorting opaque front-to-back and alpha/additive back-to-front per `15-scene-draw-plan.ts:137`), runs a zero-allocation 8-pass LSD Radix Sort (vs V8 `Array.prototype.sort` in Baseline A), tracks pipeline & material bind-group switches, and writes **`128 B` (`32 x f32`) aligned per-draw uniform slabs** (`webgpu.ts:4477`) + `16 B` draw command records.

---

## 2. Multi-Target Latency, Tail Jitter, GC Churn & Payload Comparison

| Target / Backend | Frame `p50` (ms) | Frame `p99` (ms) | `p50` Speedup | K1 `BVH+Cull` (ms) | K2 `Skin+Nrm` (ms) | K3 `Sort+UBO` (ms) | Heap Churn / Frame | GC Events (`500f`) | Artifact Size (Raw / Gzip) |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Baseline A: Idiomatic GoSX TS/JS (V8)** | `10.67–13.88` | `16.04–24.04` | `1.00x` | `1.48–1.99` | `4.48–6.04` | `3.28–4.98` | **`6.66–7.23 MiB`** | **`302–316` (`~950 ms`)** | `22,882 B` / `6,265 B` (`.mjs`; GoSX `scene3d*.js` `~3.97 MiB`) |
| **Control A2: Zero-Alloc Flat `Float32Array` JS (V8)** | `4.83–4.98` | `5.64–9.88` | `2.40–2.78x` | `1.11–1.19` | `3.08–3.16` | `0.60–0.69` | `5.2 KiB` | `1–33` (`<3.5 ms`) | `24,948 B` / `6,118 B` |
| **Control D0: Pure Go (`-tags purego`, `CGO_ENABLED=0`)** | `2.10–2.26` | n/a | `5.29–6.14x` | — | — | — | **`0 B/op`** | **`0 allocs/op`** | Pure Go MIR fallback (`-race` & cross-arch) |
| **Target D: `--target=gopkg` `CGO_ENABLED=0` Go AVX2** | **`1.32–1.35`** | n/a | **`8.90–10.50x`** | **`0.270`** | **`0.482`** | **`0.317`** | **`0 B/op`** | **`0 allocs/op`** | `3,502 B` embedded `NOSPLIT` `ftlc -O3` `.text` |
| **Target B: `--target=wasm32` Freestanding `wasm32+simd128`** | **`0.69–1.16`** | **`1.04–1.71`** | **`10.3x–19.4x`** | **`0.109–0.265`** | **`0.302–0.574`** | **`0.268–0.360`** | **`0 B` (`0` JS objs)** | **`0` (`0.0 ms`)** | **`13,912 B` / `5,635 B`** (`654` `simd128` ops, `0` imports) |
| **Target C: `--target=c23` `ftlc -std=gnu23 -O3 -march=native`** | **`0.75–1.17`** | **`1.17–1.90`** | **`10.3x–18.4x`** | **`0.131–0.213`** | **`0.417–0.676`** | **`0.248–0.315`** | **`0 B` (static)** | **`0` (no GC)** | **`56,320 B` / `29,040 B`** static ELF (`21,110 B` kernel `.text`) |

---

## 3. Verified Correctness, ABI & Optimizer Receipt Gates

1. **`GLR=0` Kuda Grammar Gate (`TestKudaGrammarParsesScene3DSource`)**:
   - Embedded `scene3d.kd` parses with **0 CST errors/missing nodes** through `taproot/walk.ParseFromBlob` against `kuda/grammar.Blob()` (`kuda.bin`: `21,119 B`, `GLR=0`).
2. **4-Way Bit-Exact IEEE-754 Numerical Parity (`TestZeroAllocAndDualModeParity`, `TestCrossTargetNativeAndWasmParity`)**:
   - Historical snapshot verified across **all 2,276,907 float32 & uint32 output elements per pair** on Frame `0` (`1,134,550` elements, `11,166` visible draws) and Frame `499` (`1,142,357` elements, `11,377` visible draws) across **Idiomatic JS <-> Flat JS (removed) <-> Freestanding `wasm32+simd128` <-> `ftlc -O3` Native C23 <-> `--target=gopkg` Go AVX2 Plan 9 `.s` <-> `-race` PureGo**: **`max_abs_err = 0.00e+00` (`<= 1e-5` gate)**.
3. **Compile-Time `@wire` & `ftlc --facts` `@assert_fact` Receipt Gate (`TestGenerateOrVerifyGoPkgAsmAndReceipt`)**:
   - Bidirectional Go `const _ = uint(unsafe.Offsetof(...) - expected)` assertions match `ir.StructDef.ComputeLayout` and C23 `_Static_assert` across `SceneFrameStats` (`48 B`), `BVHNode` (`32 B`), `DrawCmd` (`16 B`), and `UniformSlab` (`128 B`).
   - `ir.BuildReceipt(mod, "c23")` merged with `ftlc --facts` passes `receipt.VerifyAssertFacts(mod)` with **`0` errors**: **`11 / 11` C23 kernel functions have `"allocates": null`, `"may_throw": null`, `"syscall": null`** and **9 loops auto-vectorize** (`"how": "float lanes"`, `"integer lanes"`, `"search"`).
4. **5 Go `NOSPLIT` Plan 9 `.s` ABI Safety Gates (`kernel_amd64.s`, `CGO_ENABLED=0`)**:
   - All 5 embedded `ftlc -O3 -march=haswell` leaf functions (`kd_bvh_refit_asm`, `kd_dot3_affine_asm`, `kd_add_dot3_min_asm`, `kd_rig_64_asm`, `kd_skin_normals_asm`) pass `allocates == nil`, `syscall == nil`, `calls == []`, `frame_bytes == 0 && spill_slots == 0`, `0` touches of `R14`/`BP`/`SP`/`RBX`/`R12`/`R13`/`R15`/`RIP`, and `VZEROUPPER` before `RET` on `YMM` paths, while `-race` and cross-arch builds (`darwin/arm64`, `wasip1/wasm`) transparently select `kernel_generic.go`.
