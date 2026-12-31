# Run the 3D scene benchmark

Build the current compiler, then run these commands from the repository root on Linux.

```sh
dist/kuda run bench/scene3d/run_scene_bench.kd
dist/kuda verify-receipt --require-facts --require-rt dist/scene3d-bench
```

The [runner](run_scene_bench.kd) uses `dist/kuda` by default. Set `KUDA_BIN` to use another build. It compiles the [Kuda kernels](frame/kernels) for native execution and WebAssembly. Both native builds (`-O0` and `-O2`) check the complete first and last frames. The runner times only the optimized native program. It builds the WebAssembly module without starting a browser.

The scene has 16,384 moving boxes and 256 rigs with 64 bones each. Each frame refits the bounding volume hierarchy, culls boxes outside the camera view, computes joint and normal matrices, sorts visible draws and packs 128 bytes of uniforms per draw. The benchmark measures CPU work through the last packed command. It issues no GPU calls.

Each tree node has two four-float rows. The first three lanes hold the bounds and the fourth carries the leaf ID or count. Initialization sets those fixed leaf values. Each frame updates all bounds, including those of rejected boxes, and refits the tree from the leaves to the root.

Culling prepares the six camera planes once per frame. It computes motion and camera depth for eight boxes at a time, then checks each box against three pairs of opposite planes. A box touching a plane remains visible.

Each batch writes eight complete leaf records and eight pose columns. It refits the four immediate parents while those leaves are still in cache. A visibility mask controls how far the output cursor advances after each ID. Rejected IDs leave the cursor in place, so the next ID overwrites that slot. The draw pass reads only the visible prefix and fetches depth from a separate array.

The full frame runs skinning first. Culling then feeds draw packing directly, so the draw pass can reuse recently written poses and depth values.

Skinning processes the same bone in eight rigs at once. Each lane normalizes its quaternion and composes the bone with its parent, which has already been processed. One function composes and packs the joint, reusing each parent row across two columns. The normal matrix uses the three cofactor columns and a shared reciprocal determinant for each lane.

The timed pass transposes those eight lanes into complete columns in the renderer's rig order. On AVX2, each pair of columns can share a 32-byte store. The last normal column uses a 16-byte store. The output includes every homogeneous coordinate, determinant and padding word before timing ends.

Material IDs already order draws by pass and pipeline. Initialization stores each instance’s fixed key fields and reserves one contiguous range per mesh. Each range has room for every instance of that mesh. The mesh assignments stay fixed until the next initialization. Each frame adds the current depth, reversing its order for transparent materials.

Depth bins are 1/64 of a scene unit wide. The draw pass truncates the scaled depth by shifting the float's significand. Values below the first bin map to zero and values at or above 511 clamp to bin 32,704.

While building keys, the draw pass places each visible key directly into its mesh range and counts two radix digits. The first digit holds 11 depth bits. The second holds four more depth bits and six material bits. The pass reads only the populated prefix of each range in ascending mesh order. After sorting the first digit, the 10 remaining sort bits and the 14-bit instance ID fit in a 32-bit word. The histograms use 16-bit counters because even a bucket holding all 16,384 draws fits. Stable scatters preserve ascending IDs on ties.

The last pass writes instance IDs in draw order. Each material occupies sixteen consecutive buckets. Their final offsets give the end of each material's range. The packer counts pipeline changes across nonempty ranges and writes the uniforms and commands in order.

Each 128-byte uniform has eight columns of four floats. The packer copies the translation and material columns with 16-byte SIMD loads and stores on amd64. It sets their fourth lanes to 1 and camera depth, respectively. The packer reads depth before copying the material column so AVX2 builds can insert the lane in a register and store the result once. The other matrix entries use scalar arithmetic. Initialization sets the uniform offset for each command slot because the stride stays fixed when draws change order.

The JSON report gives frame times in nanoseconds for 500 frames after 30 warm-up frames. A separate 200-frame run keeps the original culling, skinning and draw order to compare individual kernel medians across versions. The `@realtime` check on `Step` covers allocation and stack use. Frame times are measurements on the machine that ran the benchmark.

## Run with AVX2

On Linux amd64, select the host CPU to use eight lanes when AVX2 is available. Keep the generic build for distribution. It runs these batches as two four-lane groups.

```sh
dist/kuda build -O2 --cpu=native --seal=strict --facts -o dist/scene3d-native bench/scene3d/frame
dist/kuda verify-receipt --require-facts --require-rt dist/scene3d-native
dist/scene3d-native --check
dist/scene3d-native
dist/scene3d-native --snapshot all | sha256sum
```

Use the same CPU and alternate run order when comparing the two executables. Their snapshot hashes should match.

## Compare frames

```sh
dist/kuda test bench/scene3d/frame/kernels
dist/kuda test bench/scene3d/frame
dist/scene3d-bench --snapshot 0 | sha256sum
dist/scene3d-bench --snapshot 499 | sha256sum
```

To compare all 500 frames on amd64, stream the snapshots into a checksum. Each command reads 2,281,914,160 bytes. Run the first command after building the benchmark with the runner above.

```sh
dist/scene3d-bench --snapshot all | sha256sum
dist/kuda build -O2 --simd=scalar --seal=strict --facts -o dist/scene3d-scalar bench/scene3d/frame
dist/scene3d-scalar --snapshot all | sha256sum
```

Both streams should have SHA-256 `306836146392e29a9c6fbaba3e1914ca5319e7d58e90edf5245eeed974edc6e3`. Run `dist/scene3d-scalar` without arguments to time the same source with vectorization disabled.

The individual frame hashes below come from the [v0.22.0 reference](https://github.com/odvcencio/kuda/tree/v0.22.0/bench/scene3d/c23) built with Clang at `-O2 -ffp-contract=off`. The [snapshot](frame/kernels/snapshot.kd) contains the header, bounds, all tree nodes, visibility mask and IDs, skin and normal matrices, uniforms and draw commands in little-endian order.

| Frame | Visible draws | Bytes | SHA-256 |
| --- | ---: | ---: | --- |
| 0 | 11,166 | 4,538,248 | `1de10c9a21ec981ed1d6a1f4a3d2c2c936f5af5d0e4cbddff397bea4132f1783` |
| 499 | 11,377 | 4,569,476 | `ec4a75a62a9e3acb76f2072cdab2f1febdb9be008536d39153a61b076bddc2ce` |

To compare `dist/scene3d.wasm` in a [WebAssembly host](../../docs/WEB_AND_GFX3D.md#compile-a-numeric-function-to-webassembly), call `scene_init(0)` followed by `scene_step_frame(i)` for frames 0 through 499. The return values add up to 5,669,420 visible draws. After either reference frame, call `scene_snapshot(i, address, capacity)` with a fresh region of linear memory. Reserve 82 pages of 64 KiB each to fit even a fully visible frame. Hash the returned number of bytes. A return of zero means the buffer was too small.

## Historical measurements with the retired toolchain

The tables and test names below describe the earlier Go, C and JavaScript implementations. The current runner uses the Kuda compiler alone.

**Host**: Intel Core Ultra 9 285 (x86-64 Linux, AVX2 + FMA), Go `1.25.1`, Node `v26.12.1` (V8 `14.6.202.34-node.40`), `ftlc 0.4.23 (x64-linux)`, `zig cc 0.15.2` (`wasm32-freestanding + simd128`).

---

### 1. Original GoSX workload

`bench/scene3d` models the three dominant per-frame CPU hot loops of GoSX's 137.4k-LOC `client/runtime/scene3d/*.ts` + `client/js/bootstrap-src/{11-scene-math.ts,15-scene-draw-plan.ts}` engine across **500 dynamic frames**:

1. **Kernel 1 — Dynamic BVH Refit & 6-Plane Gribb-Hartmann Frustum Culling (`16,384` dynamic instances)**:
   - Updates `16,384` spatially clustered (`32 x 16 x 32` cells) dynamic leaf AABBs, bottom-up refits **`32,767` `32-byte` `BVHNode`s** (`1.00 MiB`), extracts 6 WebGPU `[0, 1]` clip-space Gribb-Hartmann frustum planes (`11-scene-math.ts:764`), evaluates branchless signed frustum extents + camera depth, writes a **`512 x u32` (`16,384`-bit) visibility bitset**, and compacts `~11,339` visible instance IDs (~30.8% culled/frame).
2. **Kernel 2 — Skeletal Hierarchy & `Mat4` Skinning (`256` rigs x `64` bones = `16,384` joints)**:
   - Animates & normalizes `16,384` unit quaternions + non-uniform scales + translations (`sceneTRSToMat4`), performs **`32,768` `4x4` `f32` matrix multiplies/frame** (`16,384` parent-child hierarchy transforms + `16,384` inverse-bind skinning transforms, `animation.ts:31-130`), and packs **`16,384` `3x4` cofactor inverse-transpose normal matrices** (`sceneAffineNormalMatrix`).
3. **Kernel 3 — 64-Bit Draw-Plan Sort & 128-Byte Uniform Arena Pack (`~11,339` visible draws)**:
   - Packs deterministic 64-bit sort keys (`pass:2 | pipeline:4 | material:8 | depth_key:24 | mesh:12 | instance_id:14`, sorting opaque front-to-back and alpha/additive back-to-front per `15-scene-draw-plan.ts:137`), runs a zero-allocation 8-pass LSD Radix Sort (vs V8 `Array.prototype.sort` in Baseline A), tracks pipeline & material bind-group switches, and writes **`128 B` (`32 x f32`) aligned per-draw uniform slabs** (`webgpu.ts:4477`) + `16 B` draw command records.

---

### 2. Multi-Target Latency, Tail Jitter, GC Churn & Payload Comparison

| Target / Backend | Frame `p50` (ms) | Frame `p99` (ms) | `p50` Speedup | K1 `BVH+Cull` (ms) | K2 `Skin+Nrm` (ms) | K3 `Sort+UBO` (ms) | Heap Churn / Frame | GC Events (`500f`) | Artifact Size (Raw / Gzip) |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Baseline A: Idiomatic GoSX TS/JS (V8)** | `10.67–13.88` | `16.04–24.04` | `1.00x` | `1.48–1.99` | `4.48–6.04` | `3.28–4.98` | **`6.66–7.23 MiB`** | **`302–316` (`~950 ms`)** | `22,882 B` / `6,265 B` (`.mjs`; GoSX `scene3d*.js` `~3.97 MiB`) |
| **Control A2: Zero-Alloc Flat `Float32Array` JS (V8)** | `4.83–4.98` | `5.64–9.88` | `2.40–2.78x` | `1.11–1.19` | `3.08–3.16` | `0.60–0.69` | `5.2 KiB` | `1–33` (`<3.5 ms`) | `24,948 B` / `6,118 B` |
| **Control D0: Pure Go (`-tags purego`, `CGO_ENABLED=0`)** | `2.10–2.26` | n/a | `5.29–6.14x` | — | — | — | **`0 B/op`** | **`0 allocs/op`** | Pure Go MIR fallback (`-race` & cross-arch) |
| **Target D: `--target=gopkg` `CGO_ENABLED=0` Go AVX2** | **`1.32–1.35`** | n/a | **`8.90–10.50x`** | **`0.270`** | **`0.482`** | **`0.317`** | **`0 B/op`** | **`0 allocs/op`** | `3,502 B` embedded `NOSPLIT` `ftlc -O3` `.text` |
| **Target B: `--target=wasm32` Freestanding `wasm32+simd128`** | **`0.69–1.16`** | **`1.04–1.71`** | **`10.3x–19.4x`** | **`0.109–0.265`** | **`0.302–0.574`** | **`0.268–0.360`** | **`0 B` (`0` JS objs)** | **`0` (`0.0 ms`)** | **`13,912 B` / `5,635 B`** (`654` `simd128` ops, `0` imports) |
| **Target C: `--target=c23` `ftlc -std=gnu23 -O3 -march=native`** | **`0.75–1.17`** | **`1.17–1.90`** | **`10.3x–18.4x`** | **`0.131–0.213`** | **`0.417–0.676`** | **`0.248–0.315`** | **`0 B` (static)** | **`0` (no GC)** | **`56,320 B` / `29,040 B`** static ELF (`21,110 B` kernel `.text`) |

---

### 3. Historical correctness, ABI and optimizer checks

1. **`GLR=0` Kuda Grammar Gate (`TestKudaGrammarParsesScene3DSource`)**:
   - Embedded `scene3d.kd` parses with **0 CST errors/missing nodes** through `taproot/walk.ParseFromBlob` against `kuda/grammar.Blob()` (`kuda.bin`: `21,119 B`, `GLR=0`).
2. **4-Way Bit-Exact IEEE-754 Numerical Parity (`TestZeroAllocAndDualModeParity`, `TestCrossTargetNativeAndWasmParity`)**:
   - Historical snapshot verified across **all 2,276,907 float32 & uint32 output elements per pair** on Frame `0` (`1,134,550` elements, `11,166` visible draws) and Frame `499` (`1,142,357` elements, `11,377` visible draws) across **Idiomatic JS <-> Flat JS (removed) <-> Freestanding `wasm32+simd128` <-> `ftlc -O3` Native C23 <-> `--target=gopkg` Go AVX2 Plan 9 `.s` <-> `-race` PureGo**: **`max_abs_err = 0.00e+00` (`<= 1e-5` gate)**.
3. **Compile-Time `@wire` & `ftlc --facts` `@assert_fact` Receipt Gate (`TestGenerateOrVerifyGoPkgAsmAndReceipt`)**:
   - Bidirectional Go `const _ = uint(unsafe.Offsetof(...) - expected)` assertions match `ir.StructDef.ComputeLayout` and C23 `_Static_assert` across `SceneFrameStats` (`48 B`), `BVHNode` (`32 B`), `DrawCmd` (`16 B`), and `UniformSlab` (`128 B`).
   - `ir.BuildReceipt(mod, "c23")` merged with `ftlc --facts` passes `receipt.VerifyAssertFacts(mod)` with **`0` errors**: **`11 / 11` C23 kernel functions have `"allocates": null`, `"may_throw": null`, `"syscall": null`** and **9 loops auto-vectorize** (`"how": "float lanes"`, `"integer lanes"`, `"search"`).
4. **5 Go `NOSPLIT` Plan 9 `.s` ABI Safety Gates (`kernel_amd64.s`, `CGO_ENABLED=0`)**:
   - All 5 embedded `ftlc -O3 -march=haswell` leaf functions (`kd_bvh_refit_asm`, `kd_dot3_affine_asm`, `kd_add_dot3_min_asm`, `kd_rig_64_asm`, `kd_skin_normals_asm`) pass `allocates == nil`, `syscall == nil`, `calls == []`, `frame_bytes == 0 && spill_slots == 0`, `0` touches of `R14`/`BP`/`SP`/`RBX`/`R12`/`R13`/`R15`/`RIP`, and `VZEROUPPER` before `RET` on `YMM` paths, while `-race` and cross-arch builds (`darwin/arm64`, `wasip1/wasm`) transparently select `kernel_generic.go`.
