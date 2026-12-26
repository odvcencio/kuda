# `scene3d` — Standalone Native GPU + Browser Verification Results

Standalone retained 3D scene engine (`github.com/odvcencio/kuda/scene3d`) built on `github.com/odvcencio/kuda/std/gfx3d`, with **zero `std/web` dependency**, zero external Go module dependencies (`go.mod` untouched), and zero CGo required (`CGO_ENABLED=0`).

## Architecture & Files

| File | Role |
| --- | --- |
| `camera.go` | Right-handed perspective `Camera`, `LookAt`, WebGPU `[0,1]` `ViewProjection`, and NDC Y-flipped `VulkanViewProjection` |
| `light.go` | `Light`, `DirectionalLight`, `HemisphereLight` |
| `material.go` | `Material` wrapping `std/gfx3d`'s `std140`/`std430`/Metal-exact 64 B `MaterialPBR` (`MatteMaterial`, `MetallicMaterial`, `EmissiveMaterial`) |
| `mesh.go` | 32 B interleaved `Vertex` (`pos@0`, `normal@12`, `uv@24`, compile-time `Sizeof`/`Offsetof` proofs) + `CubeMesh`, `PlaneMesh`, `PyramidMesh`, `OctahedronMesh` |
| `scene.go` | Retained `Scene` graph (`NewScene`, `AddMesh`, `AddLight`, `SetCamera`, `SetTransform`, `Step(dt)` running `std/gfx3d.SceneArena` 16,384-instance SIMD frame engine, `BuildDefaultDemoScene`) |
| `renderer.go` | Unified `Backend` (`auto`, `vulkan`, `metal`, `browser`, `mock`), `SurfaceHandle` contract (`Wayland`/`X11`/`Win32`/`CAMetalLayer`/`Offscreen`), `Render`, `RenderToRGBA`, `CountLitPixels`, `WritePPM` |
| `vk_abi_linux_amd64.go` | Exact Linux amd64 Vulkan 1.3 C ABI structs/constants verified against `/usr/include/vulkan/vulkan_core.h` with compile-time `unsafe.Sizeof` locks |
| `vk_call_linux_amd64.s`, `vk_dl_stubs_nocgo_linux_amd64.s`, `vk_dl_nocgo_linux_amd64.go` | Pure-Go `CGO_ENABLED=0` `dlopen("libvulkan.so.1")` + 16-byte-aligned SysV AMD64 trampoline (`callSysV` on `g0` via `runtime.cgocall`) |
| `internal/fakecgo/` | Minimal `linux && amd64 && !cgo` Apache-2.0 `fakecgo` runtime slice (from `ebitengine/purego@v0.11.2`, zero `go.mod` edits) so `CGO_ENABLED=0` binaries safely call `libvulkan.so.1` from any Go OS thread |
| `vk_dl_cgo_linux_amd64.go` | Clean `cgo` / `-race` counterpart (avoids Go's cgo+asm restriction in the same package) |
| `vulkan_linux.go` | Live Vulkan 1.3 offscreen renderer: compiles `std/gfx3d` GLSL 450 (`ModLighting \| ModCinema`) to SPIR-V via `glslangValidator -V --target-env vulkan1.2` + `spirv-val`, dynamic `UniformSlab`/`MaterialPBR` UBOs, `R8G8B8A8_UNORM` color + `D32_SFLOAT` depth attachments, explicit image/host memory barriers, `vkQueueSubmit` + `vkWaitForFences`, RGBA8 readback, reverse-order handle cleanup, device preference (`KUDA_VULKAN_DEVICE`) with automatic fallback |
| `vulkan_other.go` | Cross-platform stub returning `ErrVulkanUnavailable` on non-`linux/amd64` targets |
| `metal_spec.go`, `metal_darwin.go`, `metal_other.go` | Apple Metal MSL + UMA `MTLResourceStorageModeShared` buffer plan verified by `std/gfx3d.VerifyUniformParity` (`128 B` / `64 B`, `zero_drift_ok: true`) |
| `browser.go` | Drives the exact same `Scene` into browser WebGPU (`WGSL`) and WebGL2 (`GLSL 300 es` + Elio `CheckGather` `texelFetch`) with `FrameGraph` digest and Plan 9 `/gpu` binary command stream |
| `scene3d_test.go` | Dependency isolation, live Vulkan render, deterministic SHA-256, PPM export, Metal parity, and live Node `v26.12.1` browser parity tests |

## Live Verification Results (Linux x86-64 host)

- **Host**: `Intel(R) Core(TM) Ultra 9 285`, Vulkan loader `libvulkan.so.1.3.275`, `glslangValidator`, `spirv-val`, `naga`, Node `v26.12.1`.
- **Vulkan devices discovered**: Mesa Dozen D3D12 (`NVIDIA GeForce RTX 5070 Ti` discrete, `Intel(R) Graphics` integrated) + `llvmpipe (LLVM 21.1.8, 256 bits)` CPU.
  - On this virtualized Linux x86-64 host, Mesa `26.2.4` Dozen (which prints `WARNING: dzn is not a conformant Vulkan implementation`) returns `vkCreateGraphicsPipelines=-1` on our dynamic-UBO pipeline, so `scene3d` automatically falls back to `llvmpipe` and completes full SPIR-V rasterization and readback cleanly.
  - **Live Vulkan Offscreen Render (`256x256`, 4 objects: ground plane, metallic cobalt cube, gold pyramid, emissive emerald octahedron, 28 triangles, `ModLighting | ModCinema`)**:
    - Device: `llvmpipe (LLVM 21.1.8, 256 bits)` (`type=cpu api=1.4.354 vendor=0x10005 device=0x0000`)
    - Lit geometry coverage: **`37,253 / 65,536`** pixels (`56.8%` of framebuffer)
    - Deterministic framebuffer digest across repeated runs (`CGO_ENABLED=0` AND `-race`): `sha256=2a4fbea935f45f7ba920e047e9254fdc80ab2504ee93d79a299b21bfc23c80f3`
    - Render time: `16.88 ms` device execution (`renderOnPhysicalDevice` after instance creation & shader cache warm); `2,360.84 ms` end-to-end including ICD enumeration across all 11 `/usr/share/vulkan/icd.d` drivers on cold `CGO_ENABLED=0` run (`2,207.65 ms` under `-race`).

## Test & Cross-Build Matrix

- `GOWORK=off CGO_ENABLED=0 go vet ./scene3d` — PASS (`0` warnings)
- `GOWORK=off CGO_ENABLED=0 go test -v -count=1 ./scene3d` — **5/5 PASS** (`5.883s`)
  - `TestScene3DNoStdWebImport` PASS (`go list -deps .` has zero `std/web`, `gotreesitter`, `grammargen`, `emit/` imports)
  - `TestSceneStepAndMockBackend` PASS
  - `TestMetalSpecLayoutParity` PASS (`128 B` / `64 B`, `MTLResourceStorageModeShared`, `ZeroDriftOK=true`)
  - `TestNativeVulkanOffscreenRenderOnChi1` PASS (`37,253/65,536` lit pixels, deterministic SHA-256, P6 PPM export)
  - `TestBrowserWebGPUAndWebGL2ParityInNode` PASS (`naga` WGSL OK, `glslangValidator` GLSL 300 es vert/frag + gather frag OK, live Node `v26.12.1` vs `emit/js.EmitCapBridge`, `activeHandles === 0`, `0` leaked `Fid`s)
- `GOWORK=off go test -race -v -count=1 ./scene3d` — **5/5 PASS** (`6.341s`)
- `CGO_ENABLED=0` cross-builds (`7/7` PASS):
  - `linux/amd64` PASS
  - `linux/arm64` PASS
  - `darwin/arm64` PASS
  - `windows/amd64` PASS
  - `wasip1/wasm` PASS
  - `js/wasm` PASS
  - `plan9/amd64` PASS

## Not Verified on This Host

- **Hardware-accelerated Vulkan execution**: Mesa Dozen (`dzn`) on this virtualized Linux host returned `vkCreateGraphicsPipelines=-1`; live Vulkan rendering executed on Mesa `llvmpipe` (CPU Vulkan 1.4.354).
- **Apple Metal runtime (`xcrun metal` / `CAMetalLayer`)**: unavailable on Linux; MSL output and `float3`/`float3x3` layout parity are verified via `std/gfx3d.VerifyUniformParity`.
- **Windowed swapchain presentation**: `SurfaceHandle` contract is defined for `Wayland`/`X11`/`Win32`/`CAMetalLayer`; tests execute offscreen render-pass + readback.
