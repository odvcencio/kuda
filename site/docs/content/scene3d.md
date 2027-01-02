# 3D scenes

[[toc]]

Kuda owns its entire zero-dependency 3D rendering stack — scene composition, cameras, Selena shaders, WebGPU and native Metal/Vulkan/Win32 rendering, BVH ray tracing, OpenPBR materials, subdivision geometry, and linear OpenEXR output — with no external graphics engines or C libraries.

Try [Parallax](/scene3d) in a browser with WebGPU. Kuda builds and renders the scene with Selena shaders and WebGPU, and the site's HTTP server streams the geometry bank bytes as you move the camera. Select **Lens**, wait for the image to settle, then tap a ray to focus. **Save EXR** exports the linear image before tone mapping.

You can also open the [standalone player](/selena/index.html), try [1,048,576 instances](/selena/wide.html), explore the [four KGPU demos](/scene3d/classic), or run the five live 1440p WebGPU benchmarks (**Dock 07**, **High Pass**, **Whitecaps**, **Cut Glass**, and **Tidal Lock**) — post-`v0.26.0` on `origin/main` (`fb025dea` / `#733` and `1abb4dc8` / `#734`), all five support downloadable WebGPU pass `pprof` profiles inspected with `kuda pprof top --focus NAME`.

## Handbook roadmap

This chapter is the hub for Kuda's 3D stack. Pick the layer you need and jump straight to its handbook chapter.

| Chapter | What it covers |
| --- | --- |
| [Browser scenes](/docs/browser-scenes) | High-level WebGPU scenes with `std.scene`, OpenPBR surface finishes (`std.openpbr`), temporal AA and motion blur (`film.temporal`), GPU shallow-water reflections (`std.water`), and still path-tracing capture (`render.capture`) |
| [Camera and film](/docs/camera-and-film) | `std.camera` right-handed rig, `std.color` colorimetry and spectral math, OpenEXR/PNG/APNG resolution in `std.selena`, Selena color spaces and tone mapping, and post-processing intrinsics |
| [Selena pass graphs](/docs/selena-graphs) | Multi-pass `graph` compilation, `@budget` VRAM limits, indirect draws, async GPU feedback, embedded and HTTP range-streamed geometry paging, progressive lens exposure, and browser embedding |
| [Selena materials and volumes](/docs/selena-materials) | `pbrDirect`, `ggxBRDF` and energy compensation, `fiberScatter` hair/fur/thread, homogeneous and heterogeneous volume scattering, height fog, god rays, `std.selena.OpenPBRParams`, and `std.mtlx` MaterialX 1.39.4 export/import |
| [Selena geometry and interchange](/docs/selena-geometry) | Regular bicubic patches, general Catmull-Clark `LimitSurface` cages with creases, adaptive `MicroMesh` relief, procedural noise/curl/warp/Voronoi fields, textured GLB export, and `std.stage` / `std.usda` USD layering |
| [Selena ray tracing](/docs/selena-raytracing) | CPU and GPU BVH construction and packing, stackless `bvh` compute-shader queries, precision-aware `rayOrigin` offsets, `cameraRay`/`refractRay`, QMC sampling and MIS, TLAS/BLAS instancing, Light Trees, `std.render` path tracers, ReSTIR, SVGF, path guiding, and inverse rendering |
| [Desktop GPU and native windows](/docs/desktop-gpu-windows) | Linux X11 + Vulkan/XCB (`gpu.present_spirv`) and `--direct-display` (`VK_KHR_display` / `VK_EXT_headless_surface`), macOS Metal `GraphSession` and `PollDesktopWindow`, Windows Win32 GDI + `window.overlay`, `std.gpu` KFG4/ring/lease/cache helpers, and `std.cell.SpawnPinned` desktop workers |

For end-to-end recipes combining these layers, see [3D and Selena cookbook](/docs/cookbook-3d-selena) and [Web and `.kdm`](/docs/web-and-kdm).

## Choose the right entry point

| You want to | Start with |
| --- | --- |
| Build an interactive WebGPU scene in a few lines | [`std.scene`](/api/std.scene) in [Browser scenes](/docs/browser-scenes) |
| Write a material or compute kernel for WGSL and Metal | [Write a shader](#write-a-shader) and [Selena materials](/docs/selena-materials) |
| Connect compute, render, shadow, and post passes | [Selena pass graphs](/docs/selena-graphs) and [`kuda selena --plan`](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md) |
| Change the camera, focus, exposure, or export EXR/PNG | [`std.camera`](/api/std.camera) and [Camera and film](/docs/camera-and-film) |
| Move the same object in a renderer and a simulation | [Build a scene from layers](#build-a-scene-from-layers) with [`std.scene`](/api/std.scene) or [`std.stage`](/api/std.stage) |
| Send one changed transform to a browser | [Send scene updates](#send-scene-updates) with [`std.scene3d`](/api/std.scene3d) |
| Render natively in a desktop window or console display | [Desktop GPU and native windows](/docs/desktop-gpu-windows) with [`std.window`](/api/std.window) and [`std.gpu`](/api/std.gpu) |
| Path trace offline or exchange OpenUSD / MaterialX | [`std.render`](/api/std.render), [`std.mtlx`](/api/std.mtlx), and [`std.usda`](/api/std.usda) |
| Compare rendered images for CI regressions | [`std.imageqa`](/api/std.imageqa) (`DeltaE00`, `ComputeSSIM`, `HpRatio`, `FindWorstTiles`) |

## Build Parallax

A **graph** connects the shaders that work on one frame. In the [Parallax graph](https://github.com/odvcencio/kuda/blob/main/examples/selena/stream/scene.sel), compute passes move 16,384 rays, keep the visible ones, and request geometry for nearby schools. The render pass draws the instances the GPU selected. The water pass combines the light and water into a linear image. The display pass applies bloom, color grading, and tone mapping for the screen.

From the root of a Kuda checkout, choose a new directory for the geometry and a new filename for the page:

```sh
kuda run examples/selena/stream -- reef
kuda build --target=webgpu --assets reef --pages reef/geometry.bin --motion examples/selena/stream/motion.kd --accumulate water --focus-depth z -o lens.html examples/selena/stream/scene.sel
```

Open `lens.html` in a browser with WebGPU. Press **F** to hold time still and combine samples of the water pass. Tap a ray to read its distance from the depth texture `z`. Moving the camera or changing focus restarts the exposure. The image settles after 32 samples by default. **Save EXR** saves the result before display grading.

The command above embeds the geometry in the page. To fetch detail over HTTP byte ranges as the view changes, use `--stream-pages` instead of `--pages` and serve the pair with `kuda run scripts/selena_serve -- reef/live.html reef/geometry.bin 8080`. [The site's server](https://github.com/odvcencio/kuda/blob/main/site/server/selena.kd) serves the same `geometry.bin` bank to both versions of Parallax. See [Selena pass graphs](/docs/selena-graphs) for the full streaming protocol.

## Send scene updates

`std.scene3d` describes a scene as a small packet of bytes. Your program sends a full packet first and then only what moved. The same module turns the packets into drawing commands that a page plays with WebGPU.

This program places two copies of a shape, moves one, and prints how much there is to send:

```kuda
pkg main

import (
    std.scene3d
    std.wire
)

// place writes a matrix that scales by s and moves by x and y.
func place(mut out: []mut u8, s: f32, x: f32, y: f32) {
    let m: [16]f32 = [s, 0.0, 0.0, 0.0, 0.0, s, 0.0, 0.0, 0.0, 0.0, 1.0, 0.0, x, y, 0.0, 1.0]
    var w = wire.NewByteWriter(out)
    for value in m {
        wire.WriteF32LE(&mut w, value)
    }
}

// first describes everything: a camera, one object and its two copies.
func first(mut packet: []mut u8) -> usize {
    var still: [64]u8
    var copies: [128]u8
    place(still, 1.0, 0.0, 0.0)
    place(copies[0..64], 1.0, -0.5, 0.0)
    place(copies[64..128], 0.5, 0.5, 0.0)

    var p = scene3d.SceneBeginWire(packet, 1, 1, 1, 1, 1, 1, 1)
    p = scene3d.ScenePutCamera(packet, p, still, still, 0)
    p = scene3d.ScenePutTransform(packet, p, 1, still)
    p = scene3d.ScenePutMaterial(packet, p, 1, 1.0, 0.45, 0.1, 1.0, 0.6, 0.0, 0)
    p = scene3d.ScenePutInstances(packet, p, 1, 0, 2, 0, copies)
    return scene3d.SceneSealWire(packet, p)
}

// second moves the second copy up and sends nothing else.
func second(mut packet: []mut u8) -> usize {
    var moved: [64]u8
    place(moved, 0.5, 0.5, 0.25)
    var p = scene3d.SceneBeginWire(packet, 2, 1, 1, 0, 0, 0, 1)
    p = scene3d.ScenePutInstances(packet, p, 1, 1, 1, 0, moved)
    return scene3d.SceneSealWire(packet, p)
}

func main() uses /io/stdout:wo {
    var state: [4096]u8
    var packet: [1024]u8
    var frame: [16384]u8
    scene3d.SceneInit(state)

    let all = first(packet)
    println("packet 1: {} bytes", all)
    println("commands: {} bytes", scene3d.SceneEncodeFrameV2(state, packet[0..all], frame))

    let change = second(packet)
    println("packet 2: {} bytes", change)
    println("commands: {} bytes", scene3d.SceneEncodeFrameV2(state, packet[0..change], frame))

    println("packet 2 again: {} bytes", scene3d.SceneEncodeFrameV2(state, packet[0..change], frame))
}
```

```text
packet 1: 424 bytes
commands: 2320 bytes
packet 2: 128 bytes
commands: 416 bytes
packet 2 again: 0 bytes
```

Every function that writes gives back the next position, and `0` means that something did not fit or was not valid. You can check once, at the end.

## What a packet holds

A packet starts with a header. `SceneBeginWire` takes the frame number, the epoch, the number of objects, and then how many cameras, transforms, materials, and lists of copies follow. Write the parts in this order:

| Part | Function | Size |
| --- | --- | --- |
| Header | `SceneBeginWire` | 48 bytes |
| Camera: a view and a projection matrix | `ScenePutCamera` | 132 bytes |
| Transform: where an object is | `ScenePutTransform` | 68 bytes |
| Material: color, roughness, metal | `ScenePutMaterial` | 32 bytes |
| Copies of an object | `ScenePutInstances` | 16 bytes, plus 64 bytes per copy (80 with a per-instance color) |
| The end: length and checksum | `SceneSealWire` | None: it fills in the header |

A matrix is 16 `f32` values in column-major, little-endian order.

These rules keep both sides in sync:

- The first packet of an **epoch** holds the camera and all parts of all objects. Later packets hold only what changed.
- The frame number grows with each packet. A packet that arrives twice or out of order is refused.
- To start over (for example after a lost connection), send a full packet with a higher epoch.
- `SceneEncodeFrameV2` validates the entire packet before mutating state. It returns `0` for a damaged packet or one that does not fit the state buffer.

A scene has at most 64 objects and one camera, and a packet is at most 1,048,576 bytes. `scene3d.SceneMaxInstanceRows(0)` reports how many copies fit in one packet.

## Send your own shapes

The packets above draw a built-in triangle. For custom indexed meshes, start with `SceneBeginMeshWire` and add these parts to the first packet of the epoch:

| Function | What it adds |
| --- | --- |
| `ScenePutMeshSurface` | The surface image as RGBA bytes |
| `ScenePutMeshSurfaceAsset` | An asset ID instead of inline bytes when the page loads the image separately |
| `ScenePutMesh` | Vertices and triangles for one object |
| `ScenePutMeshDrawCount` | How many of its copies to draw |

Read those packets with `SceneEncodeMeshFrameV2`. Materials are either `scene3d.MeshOpaque` or `scene3d.MeshAlpha`. The file [`stdlib/testdata/scene3d_mesh/main.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/testdata/scene3d_mesh/main.kd) builds a complete packet with three shapes.

## Draw it in a page

Serve a frame at `/frame` and the [KGPU player](https://github.com/odvcencio/kuda/blob/main/site/public/gpu.js) at `/gpu.js`. A page with a `<canvas>` can play the frame with this Kuda browser host saved as `player.kd`:

```kuda no_check
// Browser target host: requires --target=browser and a live WebGPU adapter.
pkg player

import (
    x.browser
    "/gpu.js" as gpu
)

func main() {
    let env = browser.Global()
    let adapter = browser.Await(env.navigator.gpu.requestAdapter())
    let device = browser.Await(adapter.requestDevice())
    let canvas = env.document.querySelector("canvas")
    let context = canvas.getContext("webgpu")
    let format = "bgra8unorm"
    context.configure(browser.Object.{ device: device, format: format, alphaMode: "opaque" })
    let player = gpu.createGPUPlayer(browser.Object.{
        gpuDevice: device, gpuContext: context, gpuFormat: format,
    })
    let response = browser.Await(env.fetch("/frame"))
    let data = browser.New(env.Uint8Array, browser.Await(response.arrayBuffer()))
    let result = browser.Await(player.replay(data))
    if result < 0 {
        env.console.warn("KGPU frame failed", result)
    }
}
```

```sh
kuda build --target=browser player.kd player.mjs
```

Load `<script type="module" src="/player.mjs"></script>` in the page. Wait for `replay` before reusing frame bytes.

The [four classic scenes](/scene3d/classic) build KGPU v2 commands directly in [a WebAssembly module](https://github.com/odvcencio/kuda/blob/main/site/scene/classic/client.kd). Their [browser host](https://github.com/odvcencio/kuda/blob/main/site/scene/host.kd) handles camera input and reports a missing adapter. For a Kuda server, build the packet encoder above as a native program.

## Write a shader

Selena is Kuda's shader language. Compile a material and the compiler emits WGSL and Metal source, parameter layouts, and default uniform bytes:

```selena
material Sunset {
    param low: vec3 = vec3(1.0, 0.45, 0.1)
    param high: vec3 = vec3(0.1, 0.2, 0.6)
    surface(geo) -> color {
        return mix(low, high, geo.uv.y)
    }
}
```

```sh
kuda check sunset.sel
kuda build -o sunset sunset.sel
kuda selena --wgsl sunset.sel
```

The second command creates the folder `sunset` containing `render.wgsl`, `render.metal`, `plan.json` (bindings and offsets), and `defaults.bin` (default parameter values). The third prints the WGSL directly. A Kuda program can also compile shaders in memory with [`selena.CompileShader`](/api/std.selena#CompileShader).

For a smaller animated graph, try [Pulse](https://github.com/odvcencio/kuda/blob/main/examples/selena/feedback/scene.sel). Its compute pass updates bar positions and writes indirect draw arguments, and its render pass draws them on the GPU:

```sh
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
```

Dive deeper in [Selena pass graphs](/docs/selena-graphs), [Selena materials and volumes](/docs/selena-materials), [Selena geometry and interchange](/docs/selena-geometry), and [Selena ray tracing](/docs/selena-raytracing).

## Build a scene from layers

`std.scene` keeps one description for drawing and physics. A later layer overrides what an earlier one set, and you can query the provenance of any field:

```kuda
pkg main

import std.scene

func main() uses /io/stdout:wo {
    let library: [1]scene.Edit = [scene.Edit.{
        path: "/Library/Ball",
        fields: scene.Diameter,
        values: scene.Values.{ diameterUm: 25000 },
    }]
    let world: [1]scene.Edit = [scene.Edit.{
        path: "/World/Ball",
        reference: "/Library/Ball",
        fields: scene.Reference | scene.Dynamic,
        values: scene.Values.{ dynamic: true },
    }]
    let layers: [2]scene.Layer = [
        scene.Layer.{ name: "library", edits: library[..] },
        scene.Layer.{ name: "layout", edits: world[..] },
    ]
    let ball = scene.Resolve(layers[..], "/World/Ball")
    let origin = scene.Source(&ball, scene.Diameter)
    println("{} micrometers, from the layer {}", ball.values.diameterUm, origin.layer)
}
```

```text
25000 micrometers, from the layer library
```

Read [`scene.Resolve`](/api/std.scene#Resolve), [`scene.Source`](/api/std.scene#Source), and [`scene.Changes`](/api/std.scene#Changes). For USD-style layered composition with references, variants, instances, and time samples, see [`std.stage`](/api/std.stage) and [`std.usda`](/api/std.usda) in [Selena geometry](/docs/selena-geometry). For camera math and animation curves, see [`std.math3d`](/api/std.math3d) and [`std.keyframes`](/api/std.keyframes).

## Offline rendering, QA, and desktop targets

- **[Browser scenes](/docs/browser-scenes)**: Zero-boilerplate WebGPU scenes with `std.scene`, OpenPBR (`std.openpbr`), temporal AA + motion blur (`film.temporal`), shallow water (`std.water`), and `render.capture`.
- **[Desktop GPU and native windows](/docs/desktop-gpu-windows)**: Linux Vulkan/XCB and `--direct-display`, macOS Metal `GraphSession` and `PollDesktopWindow`, Windows Win32 GDI + `window.overlay`, `std.gpu` KFG4/ring/lease/cache helpers, and `std.cell.SpawnPinned`.
- **[`std.camera`](/api/std.camera)**: Right-handed thin-lens camera rig (35 mm default, shift/roll, WebGPU `[0, 1]` depth) — see [Camera and film](/docs/camera-and-film).
- **[`std.render`](/api/std.render)**: Zero-alloc CPU/GPU path tracer, ReSTIR DI/GI, SVGF denoising, SD-Tree path guiding, Nishita sky + HDRI MIS, volume transport, inverse OpenPBR optimization, and KTJ1 tile journals — see [Selena ray tracing](/docs/selena-raytracing).
- **[`std.color`](/api/std.color)**: CIE 1931 2-degree colorimetry, exact chromaticity-derived matrices (`ACEScg`, `AP0`, `Rec709`, `Rec2020`), hero-wavelength spectral transport, and Abbe-Cauchy dispersion — see [Camera and film](/docs/camera-and-film).
- **[`std.imageqa`](/api/std.imageqa)**: `DeltaE00`, `ComputeSSIM`, `HpRatio`, `ComputeLumaStats`, and `FindWorstTiles` for visual regression checks.
- **[`std.mtlx`](/api/std.mtlx)**: MaterialX 1.39.4 XML export and import for OpenPBR 1.1.1 surfaces including textured maps (`MtlxExportOpenPBRTextures`).
- **[`std.stage`](/api/std.stage) & [`std.usda`](/api/std.usda)**: USD-style layered stages and `#usda 1.0` ASCII import/export into caller-owned buffers.

:::note
The Kuda compiler and runtime own every renderer, shader backend, geometry kernel, and window protocol described across these chapters. External web frameworks (such as Shimu for the site's HTTP routing and pages) never implement 3D rendering or shader compilation.
:::
