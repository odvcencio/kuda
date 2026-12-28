# Web-Native `std/web` & Unified GPU/SIMD `std/gfx3d` Architecture

Kuda (`δ&` — *Delta Andromedae*) replaces the separate GoSX web framework, TinyGo WASM shim, 341.7k-LOC TypeScript browser runtime, **Selena** raster shader compiler, **Elio** compute shader compiler, and **Eos** ML inference kernels with **one unified language and standard library**:

- **`std/web`** absorbs GoSX directly into Kuda's standard library: server-first zero-JS HTML/DOM SSR, fine-grained reactive `Signal[T]` / `@island` modules compiling to freestanding `wasm32` + hardened `2,034 B` (`1,093 B` gz) Plan 9 `/nav` & `/dom` `Fid` bridges, progressive CSRF-checked Server Actions, OWASP-hardened Nonce CSP Level 3 + Trusted Types + COOP/COEP + SRI `sha384`, WCAG AA contrast & A11y auditing, and agent-native `/webmcp.json`. For the sleek JSX-like compiled markup language built over this runtime, see [`KUDA_MARKUP.md`](KUDA_MARKUP.md) (`.kdm`, `4.839 ns/op` static fragment SSR, `0 B` client JS on static pages, `906 B` `@island` WASM32).
- **`std/gfx3d`** *(low-level HAL)* unifies **Selena** (raster materials), **Elio** (per-frame compute & WebGL2 gather lowering), and **Eos**-style ML/scientific tensors (`std/sci`) into **one Kuda IR over Plan 9 `/gpu`**: zero-GC `simd128`/AVX2 math & 3-stage frame kernels, author-once WGSL / GLSL ES 3.00 & 450 / MSL shaders, Elio's 6-rule WebGL2 Gather lowering, Selena's reserved-keyword & `std140`/`std430`/Metal layout gates, multi-pass `FrameGraph` resource aliasing, and deterministic `MockGPU` verification.
- **`scene3d`** *(standalone package, `github.com/odvcencio/kuda/scene3d`, **zero `std/web` dependency**)* builds a retained 3D scene engine directly on `std/gfx3d` for **both Native GPU and Browser** from one `scene3d.Scene`:
  - **Native GPU (`CGO_ENABLED=0`, zero WebView / zero JS engine)**: live **Vulkan 1.3** backend (`libvulkan.so.1`, GLSL 450 -> SPIR-V via `glslangValidator -V` + `spirv-val`, `VkGraphicsPipeline`, `std140` `UniformSlab` + `MaterialPBR`, offscreen `RenderToRGBA` / PPM readback, and `SurfaceHandle` contract for `Wayland`/`X11`/`Win32`/`CAMetalLayer`) + **Apple Metal** backend (`MSL` + UMA `storageModeShared`, `GOOS=darwin GOARCH=arm64`).
  - **Browser**: exact same `scene3d.Scene` lowered through freestanding `wasm32+simd128` + Plan 9 `/gpu` binary command streams (`WGSL` WebGPU, `GLSL 300 es` + Elio Gather WebGL2).

---

## Serve a pure Kuda WebGPU scene

Build the [example scene](../examples/scene3d_wasm/main.kd) with the Kuda CLI.

```sh
kuda web-build --scene3d examples/scene3d_wasm -o dist/scene
```

Serve `dist/scene` as static files over HTTPS or localhost. Open `index.html` in a WebGPU browser. The page loads `scene3d_wasm.js` and `scene3d_wasm.wasm`. The build uses Kuda's wasm32 emitter. The browser runs a freestanding module with zero host imports and a plain ES module. Neither step needs Node, TypeScript, a bundler, or a Go browser runtime.

For a custom build, pass a checked wasm32 module and asset name to `emit/js.EmitScene3DBrowserBundle`, then call `WriteDir`. The entry point is `@export("scene_frame")` with parameters `(mut state: []mut u8, packet: []u8, mut frame: []mut u8)` and a `u32` byte count. The loader reserves disjoint regions for 4 KiB of state, up to 1 MiB of input and 2 MiB of output. It calls the export once per frame. A zero count signals rejection.

### Send scene updates from C23 to wasm32

The same example builds a native program that writes a 636-byte snapshot to standard output.

```sh
kuda build --target=bin examples/scene3d_wasm -o dist/server
./dist/server > dist/scene/snapshot.bin
```

Both targets import [`x.scene3d`](../x/scene3d.kd). On the server, use `SceneBeginWire`, the four `ScenePut*` helpers and `SceneSealWire`. Send the returned byte range directly. In a custom page, call `await scene.frame(packet)` with a binary message after `const scene = await createScene({canvas})`. Await each frame before submitting another and call `scene.close()` on teardown. The standalone page calls `frame()` with no packet to run the example's local Kuda update loop.

KSCN v1 packets contain the following little-endian `@wire` sections in order. Float values are IEEE-754 binary32 words. Matrices are column-major.

| Record | Bytes | Contents |
| --- | ---: | --- |
| `SceneSyncHeader` | 48 | KSCN, version, 64-bit frame ID, epoch, object count, four section counts, total bytes, CRC32C with bytes 44–47 zeroed |
| `CameraSync` | 132 | View and projection matrices, flags (bit 0 flips Y) |
| `TransformSync` | 68 | Object ID and model matrix |
| `MaterialSync` | 32 | Object ID, linear RGBA, roughness, metallic, flags (bit 0 selects a non-indexed draw) |
| `InstanceDelta` | 16 + rows | Object ID, first row, count, color flag, then 64-byte transforms or 80-byte transforms with RGBA |

Start each positive epoch with a camera and a complete snapshot for object IDs 1 through N (up to 64 objects). Send IDs in increasing order within each section. Frame IDs must increase across epochs. Later packets may omit unchanged records and overwrite a contiguous row range per object. To change counts or strides, increase the epoch and send a new snapshot.

The entire packet must fit in 1 MiB (1,048,576 bytes), including the header.
A one-object snapshot uses 296 bytes before its rows. Call
`scene3d.SceneMaxInstanceRows(0)` for the transform limit (16,379 rows) or
`scene3d.SceneMaxInstanceRows(1)` for the RGBA limit (13,103 rows). Other
flags return zero. Multiple objects share the same budget. Allow 180 bytes
for the header and camera, then 116 bytes per object plus its row data.
Each object needs at least one row. A delta can overwrite the last row
but cannot extend the stream.

`SceneInit` clears reusable state. Fresh WASM pages already start at zero. `SceneEncodeFrameV2` calls `SceneApplyWire` to validate and stage the update, writes a KGPU v2 frame, and commits state only after the frame fits. The built-in scene profile draws instanced triangles using pipelines 64 and 80, dynamic uniforms, a texture and a sampler. The 96-byte KGPU header includes the sealed graph digest and a CRC32C at offset 56. The replayer checks framing, padding and CRC before acquiring WebGPU, passes memory views to queue uploads, and reuses resources until reset or close.

The `/gpu/submit` capability uses the same replayer when `gpuPlayer` is omitted. Supply `gpuDevice` for synchronous initialization. Otherwise the first valid write returns `-11` while the adapter starts. Await `bridge.gpuPlayer.ready` and retry the same bytes. The standalone loader handles startup automatically.

### Draw indexed meshes with KSCN v2

Build the [indexed mesh fixture](../x/testdata/scene3d_mesh/main.kd) to see
two transparent instances over depth-tested quads.

```sh
kuda web-build --scene3d x/testdata/scene3d_mesh -o dist/mesh
kuda build --target=bin x/testdata/scene3d_mesh -o dist/mesh-server
./dist/mesh-server > dist/mesh/snapshot.bin
```

Use `SceneBeginMeshWire` in place of `SceneBeginWire` and pass the sealed
packet to `SceneEncodeMeshFrameV2` in your `scene_frame` export. Supply
4 KiB of zeroed state per scene and keep the packet and output buffers
separate. The loader already provides these buffers. Each packet, including
all mesh and inline pixel data, must fit in 1 MiB.

1. Write the same camera, transforms, materials and instance sections as
   v1. Use one identity row for a mesh with no additional transforms.
   After all instance rows, optionally call `ScenePutMeshDrawCount` for
   each object whose visible count changes, in increasing object ID order.
2. On the first frame of each epoch, call `ScenePutMeshSurface` once.
   Pass canvas width and height in pixels, texture width and height, and
   tightly packed RGBA8 pixels shared by all meshes. The four dimensions
   are little-endian `u32` values from 1 through 4096. Use one white pixel
   for solid colors.
3. In that same snapshot call `ScenePutMesh` for each object in ID order.
   Each record starts with four little-endian `u32` values for object ID,
   vertex count, index count and index format. Vertex data follows, with
   eight little-endian `f32` values per vertex for position XYZ, normal XYZ
   and UV. Supply triangle indices as `MeshIndexUint16` (0) or
   `MeshIndexUint32` (1). The writer pads the index bytes to four-byte
   alignment. Indices start at zero within each mesh.
4. Call `SceneSealWire`. Omit the surface and meshes from later packets.
   To change geometry, atlas, canvas size, row capacity or stride, increment
   the epoch and send a complete snapshot.

#### Change how many instances draw

A mesh draws all its rows at the start of each epoch unless the snapshot
specifies a count. `ScenePutMeshDrawCount(b, p, obj, count)` draws the first
`count` rows of that object, from zero through its snapshot capacity.
Zero hides the mesh. The count persists until another update or a new
epoch. You can still edit a hidden row with `ScenePutInstances` and show
it later without uploading it again. A row write must contain at least
one row and keep the original 64- or 80-byte stride.

For example, in the [three-object fixture](../x/testdata/scene3d_mesh/main.kd),
`DrawCount(b, id, epoch, 1, 0)` hides object 1. The helper calls
`SceneBeginMeshWire(b, id, epoch, 3, 0, 0, 0, 0)`, appends the count and
returns the packet length from `SceneSealWire`. Zero signals an error.

This packet takes 56 bytes and uploads no rows. Each count adds two
little-endian `u32` words, `0x80000000 | obj` and `count`. The header's
`instances` field counts only row writes. An object may have both one
row range and one count record in a packet. The encoder rejects duplicate
or unordered counts and counts above the object's capacity. A rejected
packet or short output buffer leaves the previous frame available for a
retry with the same frame ID.

The unlit, double-sided profile targets a single-sample `bgra8unorm` canvas.
It samples the shared atlas at each vertex's interpolated UV and multiplies
the result by the material and instance colors. The normal, roughness and
metallic fields are reserved for lighting. Set material flags to
`MeshOpaque` (0) for depth writes or `MeshAlpha` (1) for straight-alpha
blending with depth testing and no depth writes. Opaque objects draw
first. Assign translucent object IDs in back-to-front order.

#### Supply a large RGBA8 atlas at replay

The [atlas example](../x/testdata/scene3d_mesh/atlas.html) draws the same
meshes using a 2048 × 4096 texture. Its 32 MiB of pixels stay outside the
1,280-byte snapshot and the loader's 2 MiB frame buffer.

```sh
kuda web-build --scene3d x/testdata/scene3d_mesh -o dist/mesh
kuda build --target=bin --no-cache x/testdata/scene3d_mesh -o dist/mesh-server
./dist/mesh-server atlas > dist/mesh/atlas.bin
cp x/testdata/scene3d_mesh/atlas.html dist/mesh/
```

Serve `dist/mesh` on localhost and open `atlas.html`. The sample colors only
rows 2047 and 2048, from column 511 through 1536 inclusive. This band covers
the full range of texels sampled by linear filtering as the blue mesh spans
U = 0.25 to 0.75 at V = 0.5. You should see a green square with a continuous
blue border and two red-tinted triangles.

For an external snapshot, replace the inline surface call with
`ScenePutMeshSurfaceAsset(b, p, canvasWidth, canvasHeight, width, height, id)`.
Use a nonzero `u32` ID and dimensions from 1 through 4096. Supply the same
ID, dimensions and decoded pixels to the host. Each row contains exactly
`4 * width` bytes in RGBA order with straight alpha. The sampler uses linear
filtering and clamps to the edges of the `rgba8unorm` texture.

```js
const scene = await createScene({canvas});
await scene.frame(snapshot, {id: 25, width: 2048, height: 4096, rgba});
await scene.frame(delta);
scene.close();
```

Keep `rgba` (a byte typed-array view) unchanged until the promise settles.
The player borrows the view, including its byte offset, and retains the GPU
texture until epoch replacement, loss or close. Supply the pixels once
with each full asset snapshot. A missing or mismatched asset rejects the
snapshot before retiring live resources. Retry with the correct asset.
After device loss, close the scene, create one with a working device and
send a fresh snapshot with its pixels.

The raw JavaScript player exposes `replayWithTextureAsset(frame, asset)`.
In Go, call `player.ReplayWithTextureAsset(frame, gfx3d.RGBA8Asset{ID: id,
Width: w, Height: h, RGBA: pixels})`. Both take a KGPU frame. Keep using
ordinary replay for deltas and inline frames. If you encode KGPU yourself,
keep the snapshot frame available for retries before advancing the encoder.

On the wire, bit 31 of `MeshSurface.atlas_width` selects a single
little-endian asset ID in place of inline pixels. The sealed mesh profile
uses KGPU v2 opcode `0x35` with four `u32` words for the newly created
texture handle, asset ID, width and height. A snapshot may reference only
one asset. The host validates its size and dimensions before submission.

## 1. The M31 Grand Unification & Crisp 3-Package Separation

| Package / Legacy Stack | Role & Dependency Boundary | Wire / Target Lowerings |
|---|---|---|
| **`std/web`** *(absorbs GoSX SSR, `client/runtime/host/`, `client/vm/`, TinyGo)* | Web-native SSR, zero-XSS + Nonce CSP L3 + Trusted Types + SRI, `ScopedStyle`/`@layer`/WCAG AA, declarative motion, `AuditA11y`, streaming SSR, `FormSchema`, `Signal`/`@island`, `/webmcp.json` | Zero-JS HTML SSR + `emit/wasm32` + hardened `emit/js` (`2,034 B` `/nav` + prototype-pollution-immune `/dom` `Fid` slab) |
| **`scene3d`** *(standalone, **0 `std/web` imports**)* | Retained 3D scene graph (`Scene`, `Camera`, `Light`, `Material`, `Mesh`, `Renderer`, `RenderToRGBA`, `SurfaceHandle`) | **Native Vulkan 1.3 (SPIR-V) & Metal (MSL), `CGO_ENABLED=0`, zero WebView** + Browser WebGPU / WebGL2 (`wasm32+simd128`) |
| **`std/gfx3d`** *(absorbs Selena + Elio + `scene3d` kernels)* | Low-level GPU/SIMD HAL: `@wire` `std140`/`std430`, WGSL/GLSL/MSL, 6-rule Gather, `FrameGraph`, `/gpu` stream, `MockGPU` | `wasm32+simd128` + `ftlc -O3` AVX2 + `--target=gopkg` Plan 9 `.s` (`0.00e+00` parity) |
| **`std/sci`** *(absorbs Eos ML + Fortran math)* | `ViewND` (0/1-based Row/Col-Major), `SGEMM`/`DGEMM`, `Q8_0`, FFT, Cholesky, `Dual`/Arena Autodiff | `ftlc -O3` AVX2 FMA + `CGO_ENABLED=0` Plan 9 `.s` + `wasm32+simd128` |

---

## 2. `std/web` — GoSX Absorbed Into Kuda's Standard Library

### 2.1 Zero-JS Server-First Components, Hardened Security & Streaming SSR
- **GoSX-aligned server-first primitives (`std/web/component.go`)**: `Link` (`prefetch="hover|viewport|focus|none|off"`, `data-kd-view-transition` + `data-gosx-view-transition`, `PersistKey`), `PersistSlot`, `CanvasBoard` (`scene3d` / `canvas2d`), `Form`, and `IslandMount`.
- **Structural Zero-XSS, Nonce CSP Level 3, Trusted Types & SRI (`std/web/security.go`, `ssr.go`, `router.go`)**: Branded `SafeHTML`, `CheckedURL`, `SafeCSSValue`, and 128-bit `crypto/rand` `ScriptNonce`; strict `DefaultCSPPolicy` (`script-src 'nonce-...' 'strict-dynamic' 'wasm-unsafe-eval'`, `require-trusted-types-for 'script'`, `object-src 'none'`, `base-uri 'none'`, `frame-ancestors 'none'`); COOP `same-origin` / COEP `require-corp` / HSTS / Permissions-Policy middleware; `sha384-...` `SubresourceIntegrity` auto-attached to scripts and WASM assets; blocks all `on*` attributes, `srcdoc`, raw `<script>`/`<style>`, obfuscated dangerous URL schemes (`javascript:`, `java\tscript:`, `vbscript:`, `data:text/html`, `data:image/svg+xml`, `file:`), `</script`/`<!--`/`</style` breakouts, and SSE CRLF injection (`66` URL × attr + `8` attr + `11` CSS OWASP payloads blocked).
- **Scoped CSS, Cascade Layers, WCAG AA Contrast & Declarative Motion (`std/web/style.go`, `motion.go`)**: Deterministic 8-hex `[data-kd-s="<hash>"]` scoping, `@layer reset, tokens, base, components, utilities`, light/dark tokens (`prefers-color-scheme` + `[data-theme="dark"]`), strict `SanitizeCSS`, exact WCAG 2.1 relative luminance `AuditContrast` (`>= 4.5:1` AA normal / `>= 3.0:1` large), and GoSX-aligned spring presets (`MotionCrisp`, `MotionSmooth`, `MotionSnappy`, `MotionGentle`) with mandatory `@media (prefers-reduced-motion:reduce)`.
- **Accessibility-by-Design, Streaming SSR & Typed Forms (`std/web/a11y.go`, `form.go`)**: Semantic `Dialog`, `Tabs`, `Toast`, `LiveRegion`, `SkipLink`, `FormField`, and `DataTable` paired with 7-rule `AuditA11y` (`img-alt`, `button-label`, `input-label`, `duplicate-id`, `heading-order`, `noninteractive-role`, `dialog-label`); progressive `RenderStream` (`<template data-kd-slot="...">`, zero `<script>` when nonce empty); and `FormSchema` / `FieldRule` (CSRF, UTF-8 length, `int64`, exact `FieldDec128`, enum allowlist, `aria-invalid` / `aria-describedby`).
- Pure static pages emit **zero bytes of JavaScript**.

### 2.2 Reactive `Signal[T]`, `@island` Bundles & Hardened Plan 9 `/nav` + `/dom` Bridge
- Fine-grained `Signal[T]`, `Computed[T]`, and `Effect` graphs batch updates deterministically into GoSX-compatible **24-byte little-endian `GSXM` (`0x4d585347`, `MailboxVersion = 1`, `ABIVersion = 5`)** binary DOM patch frames (`SET_TEXT`, `SET_ATTR`, `REMOVE_ATTR`, `INSERT_NODE`, `REMOVE_NODE`, `ADD_LISTENER`).
- `BuildAppBundle` compiles a `.kd` island through `frontend.Compile` + `emit/wasm32` + `emit/js` into a zero-`node_modules`, zero-TinyGo `WebBundle` (`html=1,400 B / 782 B gz`, `wasm=820 B / 558 B gz`, `cap_bridge=14,894 B / 5,499 B gz`, `total=19,148 B / 7,932 B gz`):
  - **`nav_loader.min.js`**: **`2,034 B` raw / `1,093 B` `.gz`** (`>6x` smaller raw / `>3.5x` smaller gz than legacy GoSX's `13.1 KiB` / `3.8 KiB` gz). Strict same-origin `http`/`https` validation (rejecting `javascript:`, `java\tscript:`, `data:`, `//evil.example`, `\\evil.example`, cross-origin), bounded 64-entry `Map` prefetch cache (`hover`/`focus`/`viewport` via `IntersectionObserver`), and `document.startViewTransition` bypassed under `prefers-reduced-motion:reduce`.
  - **`host_cap_bridge.min.js` (`emit/js/cap_bridge.go`)**: Dead-capability-pruned, `Object.freeze`'d, prototype-pollution-immune ES2022 `u32` `Fid` handle slab enforcing runtime **sink guards** (blocking `on*`, `srcdoc`, dangerous tags/URLs/CSS — `blockedSinks >= 22` in live Node tests), **Plan 9 `allowedCaps` attenuation** (`-13` `-EACCES` on unauthorized path or write-on-`ro`, `deniedCaps >= 5`, `activeHandles === 0`), and GoSX morph preservation (`preserveMorph` keeping `data-kd-persist` nodes, focus, selection, and scroll).
  - **`app.wasm`** uses `wasm32` with `simd128`. Generated imports include only the referenced `p9.*` verbs and scalar math functions.

#### Scalar math imports

For `math.hypot(x, y)` or `math.tan(angle)`, use `instantiateWasm` from the
generated JavaScript bridge. The bridge automatically binds the required
functions from `Math` under the WebAssembly import module `kuda:math`.
For a custom host, provide only the functions your module imports.

| Name | WebAssembly signature |
| --- | --- |
| `sin`, `cos`, `tan` | `(f64) -> f64` |
| `hypot` | `(f64, f64) -> f64` |

Both precisions share these bindings. The caller rounds an `f32` result
back to `f32`. Square root, absolute value, minimum and maximum use native
WebAssembly instructions and require no host imports.

### 2.3 Plan 9 `/http`, `/dom`, `/nav` Router, Server Actions & WebMCP
- Typed `GET`/`POST` routing with path parameters, Server-Sent Events (SSE), CSRF-verified progressive Server Actions, and an auto-generated **`/webmcp.json` manifest + JSON-RPC dispatcher** for autonomous browser agents.
- Hermetic in-memory `MockHTTP` and `MockDOM` Plan 9 mounts allow full SSR, action, WebMCP, and island tests with zero sockets or headless browsers.

```kuda
pkg demo::web3d;

@wire(size=24, align=4)
@derive(Eq, Wire)
struct GsxmHeader {
    magic:        u32le = 0x4d58_5347,
    version:      u16le = 1,
    opcode:       u16le,
    request_id:   u32le,
    payload_size: u32le,
    status:       i32le,
    flags:        u32le,
}

@wire(size=128, align=16)
@derive(Eq, Wire)
struct UniformSlab {
    model_view_proj: mat4f,
    base_color:      vec4f,
    pbr_params:      vec4f,
    camera_pos:      vec4f,
    time_flags:      vec4f,
}

@target(wasm32, js)
@assert_fact(allocates == none)
fn step_frame(counter: u32, yaw: f32, dt: Duration) -> u32 uses /dom:wo, /gpu:wo {
    let _hdr = GsxmHeader.{ opcode: 3, request_id: counter, payload_size: 0 };
    if @sizeof(UniformSlab) != 128 {
        return 0;
    }
    return counter + 1;
}
```

---

## 3. `std/gfx3d` — Unifying Selena (Raster) + Elio (Compute) + Eos (ML) Over `/gpu`

### 3.1 Zero-GC SIMD Scene Graph & 3-Stage Frame Engine
- **`std140`/`std430`-Exact `@wire` Types**: `Vec3f`, `Vec4f` (`16 B`), `Quat` (`16 B`), `Mat4f` (`64 B`), `Camera` (WebGPU `[0, 1]` depth + Gribb-Hartmann 6-plane frustum), `BVHNode` (`32 B`), `MaterialPBR` (`64 B`), `UniformSlab` (`128 B`), and `DrawCmd` (`16 B`) — locked by compile-time `unsafe.Sizeof` / `unsafe.Offsetof` proofs in Go and `_Static_assert` in C23.
- **3-Stage Zero-Alloc Frame Pipeline**:
  1. **BVH Refit & Frustum Culling** (`16,384` dynamic instances / `32,767` `BVHNode`s -> compacted visible draw list + `512 x u32` visibility bitset).
  2. **Skeletal Hierarchy & `Mat4` Skinning** (`256` rigs x `64` bones = `16,384` joints + `3x4` cofactor inverse-transpose normal matrices).
  3. **64-Bit Radix Draw-Plan Sort & Uniform Arena Pack** (opaque front-to-back, alpha/additive back-to-front, `128 B` aligned slabs).
- **Single-Source Bit-Exact Targets (`max_abs_err = 0.00e+00`)**:
  - Browser: freestanding **`wasm32+simd128`** (`0.69–1.16 ms` `p50`, `5,635 B` `.gz`, `0` V8 GCs vs `10.67–13.88 ms` & `302–316` V8 GCs in GoSX TS/JS).
  - Native desktop: **`ftlc -O3 -march=native`** (`0.75–1.17 ms` `p50`, `0 / 11` heap allocations, `9` AVX2 auto-vectorized loops).
  - Go server/desktop: **`--target=gopkg`** `CGO_ENABLED=0` `NOSPLIT` Plan 9 `.s` AVX2 (`1.32–1.35 ms`, `0 allocs/op`) + `-race` pure-Go twin.

### 3.2 Selena's Hard-Won Lessons: Zero-Drift Packing, Reserved-Keyword & Stage-Link Gates
Absorbing `selena` (`validate/`, `result/`, `materiallib/`) eliminates the classic multi-dialect shader failures **before** any backend code is emitted:
1. **Pre-Emission Reserved-Keyword Collision Gate**: Every identifier across uniforms, structs, locals, and entrypoints is checked against the union of **WGSL, GLSL (ES 3.00 / 450), and MSL** reserved keyword tables before emission — rejecting illegal names cleanly at compile time instead of failing silently on one mobile driver.
2. **`std140` / `std430` / Metal Layout Parity**: Validates `vec3` 16-byte alignment & tail padding and `mat3` column strides across WGSL, GLSL, and Metal (`metal_layout_test.go` rules) against Kuda's `@wire` CPU structs (`UniformSlab`, `MaterialPBR`) so CPU uniform packing and GPU shader reads can never drift by a single byte.
3. **Stage-Link Gate & Tree-Shaken Shader Modules**: Verifies vertex-output-to-fragment-input attribute locations and interpolations across stages (`stage_link_test.go` rules). Opt-in helper modules (`lighting` for cascaded shadows/lights/fog; `cinema` for tone mapping, dithering, bloom, grading, and studio environments) and optional **`SpecularMRT`** linear color+specular outputs emit **zero shader bytes** and leave binding descriptors untouched when unused.
4. **Decoupled Leaf Runtime Artifacts (`selena/result` Discipline)**: Compiled shader artifact structs carry no compiler, parser, or `grammargen` imports — matching M31's strict leaf-isolation law.

### 3.3 Elio's 6-Rule Gather Profile (`CheckGather` + WebGL2 Fullscreen Fragment Lowering)
WebGL2 and GLES 2.0 lack compute shaders. Adopting **Elio's 6-rule Gather Profile (`elio/sema/gather.go`)**, `std/gfx3d` statically classifies every compute kernel:

| # | Gather Rule | Why Required for Fullscreen WebGL2 Fragment Lowering |
|---:|---|---|
| 1 | No `shared` memory, barriers, or atomics | Fragment invocations execute independently without workgroup synchronization |
| 2 | Only builtin is `global_invocation_id` | Maps 1-to-1 to flattened pixel coordinates `(y * out_w + x)` |
| 3 | Writes strictly `buf[i] = val` where `i` is `gid.x` (no field/swizzle scatter) | Fragment outputs write strictly to the invocation's own output texel |
| 4 | `<= 4` `read_write` output buffers, never read back in the same pass | Matches WebGL2 MRT color attachment limits & avoids texture feedback loops |
| 5 | Buffer elements are `f32`, `vec2<f32>`, or `vec4<f32>` (no structs) | Packs directly into `RGBA32F` / `RGBA16F` 2D float textures |
| 6 | Uniform blocks hold only scalars (`f32`, `i32`, `u32`) and vectors of them | Fits portable WebGL2 `std140` uniform blocks without driver quirk drift |

- **Qualifying Gather Kernels**: Lower automatically to a GLSL ES 3.00 fullscreen fragment shader reading input textures via `texelFetch(src_tex, ivec2(i % src_w, i / src_w), 0)` alongside a typed host texture `Layout`.
- **Non-Qualifying Kernels** (atomics, prefix sums, stream compaction, shared-memory reductions): Instead of falling back to a slow scalar JS/CPU interpreter (Elio's legacy WebGL/GLES 2.0 fallback), Kuda **routes them directly to Kuda's own `wasm32+simd128` (browser) or `ftlc -O3` AVX2 (native) kernel** compiled from the same IR!

### 3.4 Multi-Pass `FrameGraph`, Buffer Aliasing & Sealed Artifacts Over `/gpu`
Mirroring `elio/graph/` and `cells`'s sealed format discipline:
- **`FrameGraph` DAGs**: Express chained multi-pass pipelines (`skinning -> bvh_refit -> frustum_cull -> indirect_draw -> raster_pbr -> cinema_post`) as typed compute and render passes over named resources with explicit `When` predicates (`always` / `changed:<params>`), frame-swap double buffers, and **liveness-based transient buffer lifetime aliasing** (reusing backing memory across non-overlapping passes).
- **Sealed Build-Time Shader Artifacts**: Every compiled shader bundle and `FrameGraph` carries a deterministic SHA-256 content digest tying WGSL/GLSL/MSL source, `std140`/Metal layouts, and gather fallback flags into `.kdreceipt.json`.
- **Plan 9 `/gpu` Binary Command Stream & `MockGPU`**: Emits 4-byte word-aligned binary commands (`CREATE_BUFFER`, zero-copy `WRITE_BUFFER`, `BEGIN_RENDER_PASS`, `SET_PIPELINE`, `SET_BIND_GROUP`, `DRAW_INDEXED`, `DISPATCH_COMPUTE`, `SUBMIT`) consumed directly by `emit/js`'s `/gpu` `Fid` handle slab in the browser or recorded deterministically by `MockGPU` for headless differential CPU-vs-GPU CI conformance.

---

### 3.5 Draw many copies of a mesh in one browser draw

Call `Scene.SetInstances` with an object ID from `AddMesh`. Each row holds 20
`float32` values. The first 16 form a column-major transform in object space.
The last four multiply the material's linear red, green, blue and alpha values.
For example, these two copies sit one unit to either side of the object's origin.

```go
rows := []float32{
    1, 0, 0, 0,  0, 1, 0, 0,  0, 0, 1, 0,  -1, 0, 0, 1,  1, 0, 0, 1,
    1, 0, 0, 0,  0, 1, 0, 0,  0, 0, 1, 0,   1, 0, 0, 1,  0, 1, 0, 1,
}
if err := s.SetInstances(id, rows); err != nil {
    return err
}
second := rows[scene3d.InstanceStrideFloats:]
second[19] = 0.5
if err := s.UpdateInstances(id, 1, second); err != nil {
    return err
}
plan, err := scene3d.BuildBrowserPlan(s, 1280, 720)
```

For copies that use the object's material unchanged, call
`s.SetInstanceTransforms(id, matrices)` and
`s.UpdateInstanceTransforms(id, first, matrices)`. Each matrix has
`scene3d.InstanceTransformStrideFloats` (16) values. Choose the method
explicitly because 80 floats can represent either five transforms or four
transforms with color.

All four methods copy the input. An update replaces whole rows at a zero-based
index and cannot change the count or layout. An invalid index, a partial row
or a non-finite value returns an error without changing the batch. Pass an
empty slice to draw zero copies. Call `s.ResetInstances(id)` to restore the
ordinary single mesh. The stream affects browser plans only.

When upgrading Go callers, use keyed literals for `scene3d.Object` and
`scene3d.BrowserPlan`. These structs gained fields for instance streams.
For example, use `scene3d.Object{Name: "panel", Visible: true}` or let
`Scene.AddMesh` register the object.

When at least one visible mesh has a nonempty stream, the plan uses one
instanced pipeline. Read `plan.InstanceStrideBytes` for the active layout.
A transform-only pass uploads 64 bytes per copy. If any visible batch uses
color, the pass uploads 80 bytes per copy and adds white RGBA to uncolored
rows. Ordinary meshes in that pass get one identity matrix. Hidden objects,
empty meshes and empty batches contribute no bytes or draws. `Triangles`
counts all copies.

| Vertex buffer slot | Step | Stride | Shader locations |
|---|---|---|---|
| 0, `VertexBytes` | vertex | 32 bytes | 0 position, 1 normal, 2 UV |
| 1, `InstanceBytes` without color | instance | 64 bytes | 3–6 matrix columns, each four floats |
| 1, `InstanceBytes` with color | instance | 80 bytes | 3–6 matrix columns, 7 RGBA, each four floats |

For WebGL2, set the divisor to 1 for locations 3–6 and for location 7
when the stride is 80 bytes. Use the buffer offsets in the plan and draw with
`drawArraysInstanced`. Use straight alpha blending for the instanced pass.
For a WebGPU pass with instances, use the following `/gpu` resource order.

1. Open the target view, the WGSL shader and the render pipeline. Place
   `vs_main` and `fs_main` in linear memory and pass their addresses to
   `plan.PipelineDescriptor(shader, vsPtr, fsPtr, rgba8)`. Send the returned
   words as a little-endian pipeline descriptor.
2. Upload four buffers in order, one bulk write each. Use `VertexBytes`,
   `InstanceBytes`, `UniformBytes` and `MaterialBytes`.
3. Open the groups from `plan.BindGroupDescriptors(pipeline, frame, material)`
   in order. Each draw uses a 128-byte frame record and a 64-byte material
   record. Both buffers use a 256-byte stride for aligned binding offsets.
4. Submit `CommandStream` once. Its placeholder file IDs assume a fresh
   handle table, with IDs 1–7 for the view through the material buffer and
   8 onward for the two groups per draw. Remap them if the host allocated
   other IDs.

If `InstanceBytes` is empty, the plan retains its original commands, packed
uniform records and single vertex slot.

### 3.6 Replay KGPU v2 on browser WebGPU from Go

Build the Go host with `GOOS=js GOARCH=wasm`. Serve it from HTTPS or localhost.
Set the canvas backing width and height in pixels. Run this loop in a Go
goroutine. If you start it from a `syscall/js` callback, return immediately
so the browser can settle the adapter and device requests.

`AcquireBrowserWGPU` requests a default device and returns its raw
`GPUDevice`, the canvas's `GPUCanvasContext` and the preferred format
(`gfx3d.GpuFormatBGRA8` or `gfx3d.GpuFormatRGBA8`). Use that format for
direct unorm output or select its sRGB view before sealing the manifest.
The player owns the canvas configuration
until it closes. You own the device and must destroy it even if player
creation fails. Acquisition returns an error if WebGPU is unavailable.

To try the [Scene3D example](../examples/browser-scene/main_js_wasm.go), run
`GOOS=js GOARCH=wasm go build -o test.wasm ./examples/browser-scene` from the
repository root. In a separate web root, place `test.wasm` beside Go's official
`misc/wasm/wasm_exec.html` in `misc/wasm/`. Copy `lib/wasm/wasm_exec.js` from
the Go toolchain that built the example to `lib/wasm/` under that same root.
Serve the root on localhost, open `/misc/wasm/wasm_exec.html` and select **Run**.
You'll see amber and teal diamonds overlapping a translucent center diamond
and the message **Rendered 3 frames**.

```go
device, ctx, format, err := gfx3d.AcquireBrowserWGPU(canvas)
if err != nil {
    return err
}
defer device.Call("destroy")
// Build the manifest for format before creating the player.
limits := gfx3d.DefaultDeviceLimits()
limits.MaxFrameBytes = 16 << 20 // Optional 16 MiB frame budget.
player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, format, manifest, limits)
if err != nil {
    return err
}
defer player.Close() // Keep this owner alive for the whole render loop.
for frame := range frames {
    if _, err := player.Replay(frame); err != nil {
        return err
    }
}
```

`Replay` returns a receipt at submission. To wait for the GPU to finish
all work on that queue up to a specific point, call
`player.WaitForSubmittedWork(waitCtx)` after the last submission you need.
For example, before releasing resources at the end of a capture, use

```go
waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()
if err := player.WaitForSubmittedWork(waitCtx); err != nil {
    return err
}
```

Run the wait in a Go goroutine and return from any `syscall/js` callback
so the browser can resolve `GPUQueue.onSubmittedWorkDone()`. The wait covers
all users of the queue. Display presentation and validation events can
arrive later. Check `player.Err()` for asynchronous errors. Keep submitting
frames normally when you need no completion signal.

Waits can overlap. Canceling one context ends that wait with `waitCtx.Err()`
and leaves the submitted work and other waits alone. A rejected promise
fails its own wait. Device loss, an uncaptured GPU error or `Close` interrupts
all pending waits. Keep other player operations serialized.

Pass `gfx3d.DeviceLimits{}` to use all defaults. To change individual limits,
start with `gfx3d.DefaultDeviceLimits()` as shown above. A partially filled
struct can leave `MinUniformBufferOffsetAlignment` at zero, which the browser
player rejects. The default alignment is 256 bytes.

Produce one frame per presentation. If a Kuda Wasm module uses the generated
`/gpu` capability bridge, pass `player.Bridge()` as `cfg.gpuPlayer` before
creating its imports. The bridge copies the bounded frame slab into Go and
returns negative status codes on failure. A Go producer can pass the bytes
from `GPUCommandEncoderV2.Finalize` directly to `Replay`.

#### Display linear RGB on an sRGB canvas

For linear shader output, including Scene3D after tone mapping, select an
sRGB view after `AcquireBrowserWGPU`. Pass the same `format` to
`ReplayCapabilities.SurfaceFormat` and `NewBrowserWGPUPlayer`.

```go
switch format {
case gfx3d.GpuFormatBGRA8:
    format = gfx3d.GpuFormatBGRA8SRGB
case gfx3d.GpuFormatRGBA8:
    format = gfx3d.GpuFormatRGBA8SRGB
}
```

The player configures the [native canvas format and its matching view](https://www.w3.org/TR/webgpu/#canvas-configuration).
WebGPU blends linear RGB and encodes it once for display. Keep shader RGB
and clear values linear. A linear gray of 0.5 stores about 188 in an 8-bit
sRGB channel, compared with 128 in the default unorm view. Alpha, canvas
compositing mode and offscreen texture formats stay unchanged.

To check both paths in a browser, build the example with
`GOOS=js GOARCH=wasm go test -c -o test.wasm ./examples/browser-scene`
and run it with the same loader. The test checks the clear color and glass
over two backgrounds, then leaves the default image on screen.

#### Keep indexed scene geometry on the GPU

Use `scene3d.BuildBrowserPlanV2` to upload static meshes once and move them
without sending the geometry again. For a panel with four vertices in
perimeter order, use its `Scene.AddMesh` ID and the two triangles below.
Other objects in the same scene can use consecutive triangle vertices.

```go
func showPanel(device, canvas js.Value, format uint32, s *scene3d.Scene,
    panel scene3d.ObjectID, poses <-chan gfx3d.Transform) error {
    caps := gfx3d.ReplayCapabilities{
        SurfaceWidth:  uint32(canvas.Get("width").Int()),
        SurfaceHeight: uint32(canvas.Get("height").Int()),
        SurfaceFormat: format,
    }
    indices := map[scene3d.ObjectID][]int{panel: {0, 1, 2, 0, 2, 3}}
    plan, err := scene3d.BuildBrowserPlanV2(s, caps, indices)
    if err != nil {
        return err
    }
    ctx := canvas.Call("getContext", "webgpu")
    player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, format,
        plan.Manifest, gfx3d.DeviceLimits{})
    if err != nil {
        return err
    }
    defer player.Close()
    var id uint64
    for pose := range poses {
        if err := plan.SetTransform(panel, pose); err != nil {
            return err
        }
        id++
        frame, err := plan.Frame(id, 1)
        if err != nil {
            return err
        }
        if _, err := player.Replay(frame); err != nil {
            return err
        }
    }
    return player.Err()
}
```

Run the example in a Go goroutine and send one pose per presentation. Use
an RGBA8 or BGRA8 view in unorm or sRGB format for this plan. It seals
the vertex, depth and blend settings and both dynamic uniform bindings.
The single-sample pass uses a Depth24Plus attachment and straight-alpha
blending with depth writes. By default it draws visible objects in scene order.

#### Draw coplanar markings

Select decal or shadow meshes by the IDs returned from `AddMesh`.

```go
plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
    Overlay: scene3d.BrowserDepthOverlayV2{
        Objects: []scene3d.ObjectID{markings, shadow},
        Bias:    gfx3d.WebGPUDepthBias{Constant: -1},
    },
})
if err != nil {
    return err
}
```

The plan draws ordinary objects first and overlays last, keeping scene order
within each group. Overlays use the same straight-alpha blending, test
less-or-equal against existing depth and leave depth unchanged. An object
closer than the biased surface occludes it. Start with zero bias for exactly
coplanar triangles. Use the smallest negative offset that prevents flicker
because a large offset can pull a decal in front of nearby geometry. Each
overlay ID must be unique. The same options work with
`BuildBrowserPlanV2WithMipmaps`. Ordinary objects and overlays can share
an image, with one upload per mip level per epoch.

Use keyed literals for `BrowserPlanOptionsV2` and `WebGPUState`. If you
previously supplied values by position, name the fields before upgrading
to the versions with `Overlay` and `DepthBias`.

#### Mesh and snapshot updates

Indices address each mesh's local vertices. Their order and separate vertices
at UV seams are preserved. A mesh uses 16-bit indices when every index fits
and 32-bit indices otherwise. Negative and out-of-range indices, unknown
object IDs and incomplete triangles fail before submission.

The plan owns a snapshot. Editing the source scene or index slices has no
effect. Use `plan.Camera`, `SetTransform`, `SetMaterial` and `SetVisible` to
change the snapshot. Each frame batches pending transforms and propagates
them to descendants once. Camera and transform changes upload frame uniforms.
Material changes also upload materials. Visibility changes need only commands.
Rebuild the plan and player for new mesh topology, an object list change
or a different canvas size.

For a moving cloth edge, keep the triangles and update the vertices before
`Frame`. The panel below uses local vertex indices 1 and 2.

```go
vertices := s.Objects[panel].Mesh.Vertices
edge := [2]scene3d.Vertex{vertices[1], vertices[2]}
edge[0].Pos[2] += .05
edge[1].Pos[2] += .08
if err := plan.UpdateVertices(panel, 1, edge[:]); err != nil {
    return err
}
```

The plan copies complete 32-byte vertices (position, normal and UV).
You can reuse the input immediately. Out-of-range writes and non-finite
values leave the snapshot unchanged. Each frame uploads one span per
edited mesh, from the first changed vertex to the last, even for a hidden
mesh or an empty instance stream. Identical vertices need no upload.
Indices and instance rows stay in place.

For a non-indexed mesh, `plan.SetActiveVertexCount(id, n)` draws the first
`n` vertices. The default is the whole mesh. Choose a multiple of three up
to the original vertex count. Zero suppresses the draw independently of
visibility and instance count. You can still update vertices beyond the
active prefix. Changing the count alone needs no upload, and the selected
count survives an epoch reset. Indexed meshes reject this setter.

For an indexed mesh, use `plan.SetActiveIndexCount(id, n)` instead.
The default draws the full index list. For a panel with six indices,
choose 3 to draw the first triangle, 0 to hide both, or 6 to restore them.
The count applies to every instance and survives an epoch reset. Changing
it alone uploads nothing. The full vertex and index buffers stay bound
when drawing, so a short prefix may still reference the last vertex.
The setter rejects non-indexed objects, incomplete triangles and counts
outside the original list without changing the previous selection.

#### Animate a mesh with joint matrices

Give each bind-pose vertex up to four joints. For the four-vertex
panel above, pin the first edge to joint 0 and blend the opposite edge
between two joints.

```go
fixed := scene3d.SkinVertex{Weights: [4]float32{1}}
blend := scene3d.SkinVertex{Joints: [4]uint16{0, 1}, Weights: [4]float32{.25, .75}}
pose := []gfx3d.Mat4f{gfx3d.IdentityMat4(), gfx3d.IdentityMat4()}
plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
    Indices: map[scene3d.ObjectID][]int{panel: {0, 1, 2, 0, 2, 3}},
    Skins: map[scene3d.ObjectID]scene3d.BrowserSkinV2{
        panel: {Influences: []scene3d.SkinVertex{fixed, fixed, blend, blend}, Palette: pose},
    },
})
if err != nil {
    return err
}
// Before a later Frame, move joint 1 up in mesh space.
pose[1][13] = .25
if err := plan.SetSkinPalette(panel, pose); err != nil {
    return err
}
```

Supply one influence row per mesh vertex in vertex order, even with
indices. The plan normalizes finite, nonnegative weights. Zero-weight
lanes ignore their joint indices. Four zero weights keep the vertex and
normal in bind pose. A positive weight needs an index into that object's
palette of 1 to 65,536 joints, subject to the frame byte budget.

Compute each matrix as the joint's current mesh-space transform times
its inverse bind matrix. Use finite, column-major matrices with last row
`[0, 0, 0, 1]`. The WebGPU vertex shader blends matrices before instance
and object transforms. It transforms normals by the inverse transpose of
the blend's linear part, keeping the input normal for a singular blend.
UVs stay unchanged. Instances of one object share a pose. Give separate
poses separate object IDs. Ordinary meshes can share the same pass.

Both calls copy their inputs. Update the whole palette at its original
length. Invalid edits leave the pending pose intact. The plan uploads
24 bytes per skinned vertex and 64 bytes per joint at setup and after
an epoch reset. Later frames send only the span from the first changed
joint to the last in each palette. Repeating a pose sends no joint data.
`UpdateVertices` still edits the underlying bind mesh.

#### Tint a curved surface by viewing angle

Use a Fresnel layer on a transparent shield, canopy or lens. Start with a
white base color at full opacity to use the face and rim tints directly.
For a rigid attachment, give every vertex weight 1 on joint 0 and update
its single joint matrix with `SetSkinPalette`.

```go
glass := scene3d.BrowserFresnelV2{
    Face: gfx3d.Vec4f{X: .12, Y: .24, Z: .38, W: .16},
    Rim:  gfx3d.Vec4f{X: .5, Y: .8, Z: 1, W: .68},
    Power: 2.2,
    Glint: gfx3d.Vec4f{X: .3, Y: .4, Z: .5, W: .08},
    LightDirection: gfx3d.Vec3f{X: .45, Y: .8, Z: .38},
    GlintPower: 96,
}
plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
    Fresnel: map[scene3d.ObjectID]scene3d.BrowserFresnelV2{shield: glass},
})
if err != nil {
    return err
}
// Update the existing material layer before a later frame.
glass.Face.W = .24
if err := plan.SetFresnel(shield, glass); err != nil {
    return err
}
```

The shader uses unit world-space normal and eye vectors after skinning,
instancing and object transforms. It mixes straight linear RGBA from
`Face` to `Rim` by `pow(1 - abs(dot(N, V)), Power)` on either side.
Choose RGBA factors in [0, 1] and a positive power. The optional glint
adds linear RGB and an opacity boost at the specular highlight. For a
glint, specify a positive exponent and a nonzero world-space direction
toward the light. The layer opacity is capped at one and multiplied by
material, texture and instance alpha once each.

Fresnel objects automatically join the existing depth-tested overlay
group after opaque draws. They never write depth. Overlays share one
depth bias and keep scene order. Add overlapping surfaces back to front.
`SetMaterial` leaves the layer in place. Changing just one layer uploads
80 bytes. Plans without layers keep their original shader and block sizes.

#### Draw a screen-width trail

`Camera.WriteRibbon` takes world-space points in head-first order. Reserve
six vertices per possible segment once. An identity transform keeps those
coordinates in the same space as the camera.

```go
vertices := make([]scene3d.Vertex, 6*(96-1))
paint := scene3d.MatteMaterial("trail", 1, .9, .7, 1)
paint.PBR.BaseColor.W = .48
id, err := s.AddMesh("trail", -1, gfx3d.IdentityTransform(),
    scene3d.Mesh{Vertices: vertices}, paint)
if err != nil {
    return err
}
// U runs from 0 at the head to 1 at the tail. Fade the alpha channel.
ramp := &scene3d.RGBA8Texture{Width: 256, Height: 1, Pixels: make([]byte, 256*4)}
for i := range 256 {
    copy(ramp.Pixels[4*i:], []byte{255, 255, 255, byte(255-i)})
}
plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
    BaseColorTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{id: ramp},
})
if err != nil {
    return err
}

// Repeat after changing the points or camera, before plan.Frame.
n, err := plan.Camera.WriteRibbon(vertices, points, caps.SurfaceHeight, 3.6, .55)
if err != nil {
    return err
}
if err := plan.UpdateVertices(id, 0, vertices[:n]); err != nil {
    return err
}
if err := plan.SetActiveVertexCount(id, n); err != nil {
    return err
}
```

Widths are full widths in pixels at the supplied viewport height. Width
and U vary linearly by point index. V crosses the strip from 0 to 1.
At a turn of up to 90 degrees, a shared miter keeps the requested width
perpendicular to each segment. Sharper turns split the strip so the join
cannot extend more than √2 times the half-width from the centerline.
The camera clips segments against its near and far planes and skips
segments with no projected length. The returned count covers active
vertices. Updating just that prefix keeps a shorter trail from uploading
or drawing the unused tail.

#### Reserve instance streams

To draw many copies of the same indexed panel, declare its instance stream
before building the plan. This example starts empty, reserves 100 copies
and fills the active rows before the first frame.

```go
if err := s.SetInstanceTransforms(panel, nil); err != nil {
    return err
}
plan, err := scene3d.BuildBrowserPlanV2WithInstanceCapacity(s, caps, indices,
    map[scene3d.ObjectID]int{panel: 100})
if err != nil {
    return err
}
if err := plan.SetInstanceTransforms(panel, matrices); err != nil {
    return err
}
// Move the first panel before a later frame.
if err := plan.UpdateInstanceTransforms(panel, 0, movedMatrix); err != nil {
    return err
}
```

Use 16 column-major floats per transform. For a tint, use `SetInstances`
and `UpdateInstances` with four more floats for linear RGBA. Material and
instance alpha multiply once. The plan fixes each stream's input format
and capacity at build time. Without an explicit reservation, the initial
row count is the capacity. Rebuild to change the format or exceed that count.

The plan uses 64-byte rows, or 80-byte rows if any
reserved stream includes color, even when hidden. Untinted rows use white
in a mixed pass. Ordinary meshes share one identity row. Hidden objects
and empty streams issue no draw. A replacement can shrink to zero and
grow again within capacity. An update only changes existing rows. Each
frame uploads one span from the first changed row to the last per stream.
Unchanged rows at either end and count-only edits require no write.

Submit each frame in order to one player. Keep frame IDs increasing across
epochs. For a retryable submission failure, retry the same bytes. To restore
all resources on the same player, increase the epoch passed to `plan.Frame`.
After device loss, rebuild both the player and plan with a working device.

#### Share a base color texture across meshes

Pass decoded pixels to `BuildBrowserPlanV2WithOptions`. For example, an
indexed panel and an ordinary wall can share a 64 × 8 palette strip.
Point both object IDs at the same texture to upload it once per epoch.

```go
palette := &scene3d.RGBA8Texture{Width: 64, Height: 8, Pixels: rgba}
plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, scene3d.BrowserPlanOptionsV2{
    Indices: map[scene3d.ObjectID][]int{panel: {0, 1, 2, 0, 2, 3}},
    BaseColorTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{
        panel: palette,
        wall:  palette,
    },
})
if err != nil {
    return err
}
```

Each row starts at the left edge and rows run from top to bottom. Supply
exactly `4 * Width * Height` bytes of straight-alpha RGBA, without row
padding. For a PNG, decode to tightly packed `image.NRGBA` pixels first.
Both dimensions must be between 1 and 8192. By default, the first frame
must fit the KGPU v2 limits including geometry, commands and all distinct
images.

UV (0, 0) samples the top left. By default, the plan samples one level with
linear filtering and clamp-to-edge addressing. The `rgba8unorm-srgb` view decodes RGB to
linear light and leaves alpha linear. The shader multiplies sampled color
by the material and optional instance tint before lighting. Each alpha
factor applies once. The pass keeps its existing depth writes and draw order.

Use `InstanceCapacity` in the same options to reserve rows. Objects omitted
from `BaseColorTextures` use white in a mixed pass. Leaving both texture
maps empty keeps the original shader and bindings. The plan copies the pixels at construction.
Visibility, material and row changes reuse the uploaded images. Rebuild
the plan and player to replace an image.

#### Share a linear surface finish

For two meshes with different colors and the same finish, use a shared
occlusion, roughness and metalness (ORM) image. The WebGPU plan samples
both maps at the same UV coordinates, including on skinned instances.

```go
finish := &scene3d.RGBA8Texture{Width: 256, Height: 256, Pixels: ormBytes}
opts := scene3d.BrowserPlanOptionsV2{
    BaseColorTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{
        panel: blue, wall: gray,
    },
    ORMTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{
        panel: finish, wall: finish,
    },
}
plan, err := scene3d.BuildBrowserPlanV2WithOptions(s, caps, opts)
if err != nil {
    return err
}
```

Supply raw linear RGBA8 bytes. Red scales ambient light only. Green and
blue multiply the material's roughness and metalness, respectively. Set both
material factors to 1 to take these values entirely from the map. Alpha
has no effect. A missing finish uses white and leaves lighting unchanged.
An ORM-only mesh uses the material's base color. The plan uploads each
distinct pointer once per color space and shares identical pairs of views
within each pipeline. Use keyed literals for `BrowserPlanOptionsV2` and
`gfx3d.WebGPUBinding` to accommodate the new fields.

#### Supply texture mipmaps

For a surface that recedes into the distance, supply successively smaller
copies of its texture to `BuildBrowserPlanV2WithMipmaps`. Pass the same
pointer used in `BaseColorTextures` or `ORMTextures` as the key. The base image is level 0,
so the slice begins at level 1. A 7 × 3 image has two smaller levels.

```go
base := &scene3d.RGBA8Texture{Width: 7, Height: 3, Pixels: rgba7x3}
opts := scene3d.BrowserPlanOptionsV2{
    BaseColorTextures: map[scene3d.ObjectID]*scene3d.RGBA8Texture{
        panel: base, wall: base,
    },
}
plan, err := scene3d.BuildBrowserPlanV2WithMipmaps(s, caps, opts,
    map[*scene3d.RGBA8Texture][]scene3d.RGBA8Texture{
        base: {
            {Width: 3, Height: 1, Pixels: rgba3x1},
            {Width: 1, Height: 1, Pixels: rgba1x1},
        },
    })
if err != nil {
    return err
}
```

Halve each dimension independently, round down and keep at least one
texel per axis. You can stop early. The plan copies each supplied level
using the same format as its base. Filter ORM data in linear space. The plan
uploads each level once per epoch and blends linearly within and between
levels. Omit a key for a single-level image. Kuda generates no extra levels.

#### Stage large texture sets before the first draw

For example, a 2048 × 4096 texture with all 13 levels and 22 separate
1024 × 1024 textures need about 131 MiB. Set a budget for the plan's
pixel copies and call `PrepareTextures` once per epoch.

```go
opts.TextureStagingBytes = 160 << 20
plan, err := scene3d.BuildBrowserPlanV2WithMipmaps(s, caps, opts, mipmaps)
if err != nil {
    return err
}
player, err := gfx3d.NewBrowserWGPUPlayer(device, ctx, format,
    plan.Manifest, gfx3d.DeviceLimits{})
if err != nil {
    return err
}
defer player.Close()
next, err := plan.PrepareTextures(1, epoch, player.Replay)
if err != nil {
    return err
}
frame, err := plan.Frame(next, epoch)
if err != nil {
    return err
}
_, err = player.Replay(frame)
return err
```

The budget includes each distinct image, its supplied mipmaps and the
white fallback texel if needed. Each complete image chain must fit a
64 MiB packet with its commands and alignment. The first draw's geometry,
bindings and other setup still have their own 64 MiB limit. Zero keeps
the original single-frame setup.

The plan sends the example images in three submissions on the same
queue, without acquiring a surface or waiting for a display refresh.
The first draw presents the complete scene. Later draws reuse the textures.
Calling `PrepareTextures` for an already prepared epoch consumes no IDs.

For a transient error, call `PrepareTextures` again with the returned ID,
the same epoch and the same player's `Replay` method. Successful batches
stay resident. To start over, increase the epoch and keep IDs increasing.
The first successful batch in a new epoch retires the old resources.
Close the player if you abandon a partial upload.

At the graph level, `GraphManifest.WithTextureUploads` seals the ordered
handles, dimensions and mip counts in a new manifest. Only that manifest
accepts the corresponding pass-free upload packets. Replay checks every
level and requires all declared images before executing a render pass.
For a mix of linear and sRGB images, `WithTextureUploadFormats` also seals
one `GpuFormatRGBA8` or `GpuFormatRGBA8SRGB` per image. Linear images select
version 2 of the `KTEX` suffix. A nil or all-sRGB format list preserves the
original manifest bytes.

#### Describe an indexed, instanced mesh

Seal the WGSL bytes with `ApprovedShaderArtifact` and include the pipeline in
`ManifestOptions.Pipelines` when calling `CompiledGraph.BuildManifest`. This
example uses a position stream, a per-instance translation, and a 16-byte
fragment uniform. The shader must declare the matching locations and bindings.

```go
pipeline := gfx3d.PipelineDescriptor{
    ID: 2, SampleCount: 1, VertexEntry: "vs", FragmentEntry: "fs",
    VertexStrides: []uint32{12, 8}, ColorFormats: []uint32{format},
    DepthFormat: gfx3d.GpuFormatDepth24Plus,
    MinBindingSizes: []gfx3d.BindingSize{{Group: 0, Binding: 0, Size: 16}},
    WebGPU: &gfx3d.WebGPUState{
        VertexBuffers: []gfx3d.WebGPUVertexLayout{
            {Attributes: []gfx3d.WebGPUVertexAttribute{{Location: 0, Format: "float32x3"}}},
            {Instance: true, Attributes: []gfx3d.WebGPUVertexAttribute{{Location: 1, Format: "float32x2"}}},
        },
        BindGroups: [][]gfx3d.WebGPUBinding{{
            {Binding: 0, Kind: gfx3d.GpuBindingUniform, Visibility: gfx3d.WebGPUFragment, Dynamic: true},
        }},
        DepthCompare: gfx3d.CompareLess, DepthWrite: true,
        Blend: []string{"alpha"}, CullMode: "back",
    },
}
```

- For a triangle-list render pipeline with a depth attachment, set
  `WebGPUState.DepthBias` to a `gfx3d.WebGPUDepthBias`. The signed `Constant`
  is in depth units. `SlopeScale` multiplies the maximum depth slope. A
  positive `Clamp` sets an upper bound on the offset, a negative value sets
  a lower bound and zero leaves the offset unclamped. Both floats must be
  finite. A read-only depth attachment requires `DepthWrite: false`.
- Vertex slots require explicit attributes. A stride alone cannot specify their
  types or locations. The optional `WebGPU` state is part of the graph digest.
  Existing graphs without this state retain their canonical bytes.
- Omit `BindGroups` to infer static layouts from WGSL. Dynamic uniforms require
  explicit bindings in increasing binding order. Align offsets to the player's
  uniform alignment, 256 bytes by default.
- Set `WebGPUBinding.SampleFormat` to require an exact format when validating
  sampled views. The ORM shader uses material group 1 with an sRGB base at
  binding 1, a shared sampler at 2 and a linear RGBA8 finish at 3. At the
  shader level, `ModORMTexture` requires `ModLighting`, `ModBaseColorTexture`
  and a WGSL target.
- Create persistent buffers, textures and pipelines once. Include
  `GpuUsageCopyDst` on buffers that receive `GpuOpWriteBuffer`. Upload changes
  before the first pass. Bind vertex slots 0 and 1 and an index buffer, then
  encode `GpuOpDrawIndexed` with the index count, instance count, first index,
  signed base vertex and first instance.
- Set `GpuFrameSurface` and allocate a fresh `GpuResSurfaceView` handle each
  frame. A reused slot requires an increased generation. On resize, recreate
  the depth attachment and other size-dependent resources at the new canvas
  dimensions. Use a higher epoch and `GpuFrameResourceReset` to rebuild all
  persistent resources together.

#### Bind a shadow map and environment

Use keyed `WebGPUBinding` literals. If you used positional literals, name the
original fields `Binding`, `Kind`, `Visibility` and `Dynamic` before upgrading.
For example, add a depth view, a comparison sampler and an environment cube
alongside the dynamic uniform in the mesh pipeline.

```go
pipeline.WebGPU.BindGroups = [][]gfx3d.WebGPUBinding{{
    {Binding: 0, Kind: gfx3d.GpuBindingUniform, Visibility: gfx3d.WebGPUFragment, Dynamic: true},
    {Binding: 1, Kind: gfx3d.GpuBindingView, Visibility: gfx3d.WebGPUFragment, SampleType: "depth"},
    {Binding: 2, Kind: gfx3d.GpuBindingSampler, Visibility: gfx3d.WebGPUFragment, SamplerType: "comparison"},
    {Binding: 3, Kind: gfx3d.GpuBindingView, Visibility: gfx3d.WebGPUFragment, ViewDimension: gfx3d.GpuViewCube},
    {Binding: 4, Kind: gfx3d.GpuBindingSampler, Visibility: gfx3d.WebGPUFragment},
}}
```

Create `GpuResTextureView` and `GpuResSampler` handles before `GpuResBindGroup`.
Use zero offset, size and dynamic flag for views and samplers. The existing
KGPU v2 command format stays the same.

- Sampled views require `GpuTextureBinding` and one sample. Defaults are
  `GpuView2D` and `"float"`. Choose `"depth"` for `GpuFormatDepth24Plus` or
  `GpuFormatDepth32Float`, and `"uint"` for `GpuFormatR32Uint`. Depth uploads,
  depth readbacks and sampling combined depth/stencil views are unsupported.
- Set `ViewDimension` to match the view. `GpuView2DArray`, `GpuViewCube` and
  `GpuViewCubeArray` are available for sampled textures. Cubes use six square
  layers each.
- The default sampler type is `"filtering"`. Use `"comparison"` with a compare
  function such as `CompareLessEqual`. For a `"non-filtering"` sampler, choose
  nearest magnification, minification and mipmap filters. This works with `"unfilterable-float"`.
- For a writable view, leave `SampleType` and `SampleFormat` unset. Set `StorageAccess` to
  `"write-only"` and `StorageFormat` to `GpuFormatRGBA8`, `GpuFormatRGBA16Float`
  or `GpuFormatR32Uint`. Use `GpuTextureStorage`, one sample and one mip in a
  2D or 2D array view. Only fragment and compute stages can write.

Setting any of the optional binding fields selects at least version 2 of the
sealed `KWGP` manifest suffix for all pipelines. Nonzero depth bias selects
at least version 3, which includes the version 2 binding fields and appends
the three bias words to each pipeline state. Setting `SampleFormat` selects
version 4, which adds the exact format to each binding. Existing layouts
retain their exact bytes and digests. Graphs without WebGPU state
still have no suffix. Kuda validates each resource
against its declared binding before replay. The device checks how the shader
uses textures and samplers together under the [WebGPU binding rules](https://www.w3.org/TR/webgpu/#dom-gpudevice-createbindgroup).

A receipt confirms submission. Device loss or an uncaptured WebGPU validation
error can arrive later. Check `player.Err()` when idle. The next replay also
returns that terminal error. Close the player, obtain a working device and
rebuild the session. The host remains responsible for destroying its device.


## 4. See Also
- [`KUDA_MARKUP.md`](KUDA_MARKUP.md) — `.kdm` Kuda Markup (zero-VDOM JSX successor, `4.839 ns/op` SSR, `906 B` `Counter` / `1,277 B` verified `Checkout` WASM32, `KD6000`–`KD6008`, `kuda dev`/`kuda serve`).
- [`SPEC.md`](SPEC.md) — Core `.kd` language grammar, types, Plan 9 capabilities, and CLI.
- [`GOSX_MIGRATION.md`](GOSX_MIGRATION.md) — Quantitative before-vs-after GoSX migration scorecard.
- [`WHY_KUDA.md`](WHY_KUDA.md) — M31 Grand Unification (including **Arbiter `.arb` as a DSL over Kuda**) and Bell Labs lineage.
- [`VERIFICATION.md`](VERIFICATION.md) — 3-tier Lean 4 + TLA+ verification-by-design ladder.
