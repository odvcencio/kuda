# 3D scenes

[[toc]]

Try [Parallax](/scene3d) in a browser with WebGPU. Shimu streams geometry as you move the camera. Selena shaders draw the rays and the light in the water. Select **Lens**, wait for the image to settle, then tap a ray to focus. **Save EXR** exports the linear image before tone mapping.

You can also open the [standalone player](/selena/index.html), try [1,048,576 instances](/selena/wide.html) or explore the [four KGPU demos](/scene3d/classic).

## Build Parallax

Choose the part of a scene you want to control.

| You want to | Start with |
| --- | --- |
| Change lighting or materials | [Write a shader](#write-a-shader) with Selena |
| Change the camera, focus or animation | [`std.camera`](/api/std.camera) thin-lens rig or [Kuda motion module](https://github.com/odvcencio/kuda/blob/main/examples/selena/stream/motion.kd) |
| Move the same object in a renderer and a simulation | [Build a scene from layers](#build-a-scene-from-layers) with [`std.scene`](/api/std.scene) or [`std.stage`](/api/std.stage) |
| Send one changed transform to a browser | [Send scene updates](#send-scene-updates) with [`std.scene3d`](/api/std.scene3d) |
| Render natively in a desktop window or direct display | [Native desktop rendering](#native-desktop-rendering) with [`std.window`](/api/std.window) and [`std.gpu`](/api/std.gpu) |
| Path trace offline or exchange OpenUSD / MaterialX | [Offline path tracing and interchange](#offline-path-tracing-and-interchange) with [`std.render`](/api/std.render), [`std.mtlx`](/api/std.mtlx), and [`std.usda`](/api/std.usda) |
| Export a model, image or animation | [`std.selena` examples](/docs/stdlib#stdselena) and [API reference](/api/std.selena) |

A **graph** connects the shaders that work on one frame. In the [Parallax graph](https://github.com/odvcencio/kuda/blob/main/examples/selena/stream/scene.sel), compute passes move 16,384 rays, keep the visible ones and request geometry for nearby schools. The render pass draws the instances the GPU selected. The water pass combines the light and water into a linear image. The display pass applies bloom, color grading and tone mapping for the screen.

From the root of a Kuda checkout, choose a new directory for the geometry and a new filename for the page.

```sh
kuda run examples/selena/stream -- reef
kuda build --target=webgpu --assets reef --pages reef/geometry.bin --motion examples/selena/stream/motion.kd --accumulate water --focus-depth z -o lens.html examples/selena/stream/scene.sel
```

Open `lens.html` in a browser with WebGPU. Press **F** to hold time still and combine samples of the water pass. Tap a ray to read its distance from the depth texture `z`. Moving the camera or changing focus restarts the exposure. The image settles after 32 samples by default. **Save EXR** saves the result before display grading.

The command embeds the geometry in the page. To fetch detail as the view changes, use [the streaming build](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md#swim-through-a-streamed-scene). The player asks the server for byte ranges in `geometry.bin`. [This site’s server](https://github.com/odvcencio/kuda/blob/main/site/server/selena.kd) serves the same bank to both versions of Parallax.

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

Every function that writes gives back the next position, and 0 means that something did not fit or was not valid. You can check once, at the end.

## What a packet holds

A packet starts with a header. `SceneBeginWire` takes the frame number, the epoch, the number of objects, and then how many cameras, transforms, materials and lists of copies follow. Write the parts in this order:

| Part | Function | Size |
| --- | --- | --- |
| Header | `SceneBeginWire` | 48 bytes |
| Camera: a view and a projection matrix | `ScenePutCamera` | 132 bytes |
| Transform: where an object is | `ScenePutTransform` | 68 bytes |
| Material: color, roughness, metal | `ScenePutMaterial` | 32 bytes |
| Copies of an object | `ScenePutInstances` | 16 bytes, and 64 bytes for each copy, or 80 with a color of its own |
| The end: length and checksum | `SceneSealWire` | None: it fills in the header |

A matrix is 16 numbers of the type `f32`, one column after the other, with the lowest byte first.

These rules keep the two sides in step:

- The first packet of an **epoch** holds the camera and all parts of all objects. Later packets hold only what changed.
- The frame number grows with each packet. A packet that comes twice or too late is refused.
- To start over, for example after a lost connection, send a full packet with a higher epoch.
- `SceneEncodeFrameV2` checks the whole packet before it changes the state. It returns 0 for a packet that is damaged or does not fit the state.

A scene has at most 64 objects and one camera, and a packet at most 1,048,576 bytes. `scene3d.SceneMaxInstanceRows(0)` is the number of copies that fit into one.

## Send your own shapes

The packets above draw a built-in triangle. For your own shapes, start with `SceneBeginMeshWire` and add these parts to the first packet of the epoch:

| Function | What it adds |
| --- | --- |
| `ScenePutMeshSurface` | The picture for the surfaces, as RGBA bytes |
| `ScenePutMeshSurfaceAsset` | A number instead of the picture, when the page loads the picture itself |
| `ScenePutMesh` | The points and the triangles of one object |
| `ScenePutMeshDrawCount` | How many of its copies to draw |

Read such packets with `SceneEncodeMeshFrameV2`. A material is opaque or lets light through: `scene3d.MeshOpaque` or `scene3d.MeshAlpha`. The file [`stdlib/testdata/scene3d_mesh/main.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/testdata/scene3d_mesh/main.kd) builds a complete packet with three shapes.

## Draw it in a page

Serve a frame at `/frame` and the [KGPU player](https://github.com/odvcencio/kuda/blob/main/site/public/gpu.js) at `/gpu.js`. A page with a `<canvas>` can play the frame with this Kuda host. Save it as `player.kd`.

```kuda no_check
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

Load `<script type="module" src="/player.mjs"></script>` in the page. This example assumes a WebGPU adapter and a valid first frame. The canvas format matches the mesh pipeline. Wait for `replay` before reusing frame bytes.

The [four classic scenes](/scene3d/classic) build KGPU commands directly in [a WebAssembly module](https://github.com/odvcencio/kuda/blob/main/site/scene/classic/client.kd). Their [browser host](https://github.com/odvcencio/kuda/blob/main/site/scene/host.kd) also handles camera input and reports a missing adapter. For a Kuda server, build the packet encoder above as a native program.

Shimu also hosts [an eight-instance Selena demo](https://shimu.m31labs.dev/selena.html). Its [walkthrough](https://shimu.m31labs.dev/docs/selena-graph) links the camera, mesh and graph.

## Write a shader

Selena is Kuda’s shader language. Give the compiler a material and it writes WGSL and Metal source. Save this one as `sunset.sel`.

```text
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

The second command creates the folder `sunset` with `render.wgsl`, `render.metal`, `plan.json` with the bindings, and `defaults.bin` with the values of the parameters. The third prints the WGSL. A program can do the same at run time with [`selena.CompileShader`](/api/std.selena#CompileShader).

Selena has functions for the usual parts of a picture. This material is brighter than a screen can show, and `toneKhronosPBR` brings its colors back into range:

```text
material Warm {
    param light: vec3 = vec3(4.0, 1.6, 0.4)
    surface(geo) -> color {
        return toneKhronosPBR(light * geo.uv.y)
    }
}
```

| For | Read |
| --- | --- |
| Metal, coated and glossy surfaces, light from the sky | [SELENA_PBR.md](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_PBR.md), [SELENA_GGX.md](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GGX.md) |
| Lamps with a size, and the sun | [SELENA_SAMPLING.md](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_SAMPLING.md) |
| Glass, and rays from a camera | [SELENA_RAY_FRAMES.md](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_RAY_FRAMES.md) |
| Colors and tone mapping | [SELENA_COLOR.md](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_COLOR.md) |

For a smaller graph, try [Pulse](https://github.com/odvcencio/kuda/blob/main/examples/selena/feedback/scene.sel). Its compute pass updates bar positions and writes draw arguments. The render pass uses those arguments in an indirect draw. Build it from the Kuda checkout.

```sh
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
```

Open `pulse.html` in a browser with WebGPU. [The page on graphs](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md) explains how to write one, how to add a mesh and how to run it on a Mac.

## Build a scene from layers

`std.scene` keeps one description for drawing and for physics. A later layer changes what an earlier one said, and you can ask where a value came from:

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

Read the signatures for [`scene.Resolve`](/api/std.scene#Resolve), [`scene.Source`](/api/std.scene#Source) and [`scene.Changes`](/api/std.scene#Changes). For camera math and animation, see [`std.math3d`](/api/std.math3d) and [`std.keyframes`](/api/std.keyframes).

## Native desktop rendering

Kuda renders natively across desktop platforms without a browser engine:

- **Linux (`linux/amd64`)**: Open a window with [`std.window.Open`](/api/std.window) (`uses /window:rw`) and present a compute dispatch with `gpu.present_spirv` (uses Vulkan + XCB surface/swapchain; links `libxcb.so.1` only when window APIs are used). Build with **`--direct-display`** to bypass X11/Wayland entirely and present through `VK_KHR_display` on the active virtual console or `VK_EXT_headless_surface` for hidden windows.
- **macOS (`darwin/arm64`)**: Run a Selena graph in a native Metal window and read desktop input (`PollDesktopWindow` with absolute pointer position, wheel, and keyboard/button events).
- **Windows (`windows/amd64`)**: Call `window.accelerate()` on an open window and draw straight-alpha indexed triangles over the scene with `window.overlay(vertices, indices)`.

See [SELENA_GRAPHS.md](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md) for error codes, swapchain lifetime, and `--direct-display` requirements.

## Browser scene features

When you build a browser package (`kuda build --target=browser ./pkg out.mjs`) that imports `std.scene`, `std.scene3d`, `std.camera`, or `std.render`, Kuda automatically bundles the scene runtime (including the camera WebAssembly module) up to the 1 MiB emitted-file cap:

- **OpenPBR surface layers (`std.openpbr`, browser-bundled)**: Per-material OpenPBR Surface inputs with coat and fuzz shading (`--browser=stdlib/browser/openpbr.kd`; core OpenPBR geometry lives in `std.selena`). Materials without OpenPBR keep the metallic/roughness path; opaque passes reject unimplemented transmission, subsurface, and non-unit opacity.
- **Temporal antialiasing & motion blur (`film.temporal`)**: Blends samples across frames and blurs moving edges with a short shutter (~24 extra bytes/pixel of GPU memory for history and motion). Call `resetHistory` on camera cuts or seeks.
- **GPU shallow-water reflections (`std.water`, browser-bundled)**: Fixed-step wave solver (`--browser=stdlib/browser/water.kd`) writing a shared reflection texture so taps or footsteps ripple lighting and reflections.

## Offline path tracing and interchange

- **[`std.camera`](/api/std.camera)**: Right-handed camera rig, 35 mm default lens, shift/roll, WebGPU `[0, 1]` depth projection, `FocusAt`, `Depth`, and thin-lens defocus blur coefficient.
- **[`std.render`](/api/std.render)**: Zero-alloc CPU/GPU path tracer with thin-lens camera rays, ReSTIR, SVGF denoising, inverse OpenPBR optimization, physical sky baking, optical post-processing, and LPE AOVs.
- **[`std.color`](/api/std.color)**: CIE 1931 2-degree colorimetry, exact chromaticity-derived matrices (`ACEScg`, `AP0`, `Rec709`, `Rec2020`), hero-wavelength spectral transport, Abbe-Cauchy dispersion, and ACES 2.0-style output transforms.
- **[`std.imageqa`](/api/std.imageqa)**: CIEDE2000 (`DeltaE00`), `ComputeSSIM`, `HpRatio`, luminance stats, and worst-tile regression checks.
- **[`std.mtlx`](/api/std.mtlx)**: Schema-clean MaterialX 1.39.4 XML export for OpenPBR 1.1.1 surfaces (`MtlxExportOpenPBRWithUIName`, and `MtlxExportOpenPBRTextures` for sRGB albedo, raw scalar maps, and tangent-space normal maps).
- **[`std.stage`](/api/std.stage) & [`std.usda`](/api/std.usda)**: USD-style layered composition (opinions, references, variants, instances, time samples) and `#usda 1.0` ASCII import/export into caller-owned buffers.
