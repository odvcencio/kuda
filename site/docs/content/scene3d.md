# 3D scenes

[[toc]]

Try [Parallax](/scene3d) in a browser with WebGPU. Shimu streams geometry as you move the camera. Selena shaders draw the rays and the light in the water. Select **Lens**, wait for the image to settle, then tap a ray to focus. **Save EXR** exports the linear image before tone mapping.

You can also open the [standalone player](/selena/index.html), try [1,048,576 instances](/selena/wide.html) or explore the [four KGPU demos](/scene3d/classic).

## Send scene updates

`x.scene3d` describes a scene as a small packet of bytes. Your program sends a full packet first and then only what moved. The same module turns the packets into drawing commands that a page plays with WebGPU.

This program places two copies of a shape, moves one, and prints how much there is to send:

```kuda
pkg main

import (
    std.wire
    x.scene3d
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

Read such packets with `SceneEncodeMeshFrameV2`. A material is opaque or lets light through: `scene3d.MeshOpaque` or `scene3d.MeshAlpha`. The file [`x/testdata/scene3d_mesh/main.kd`](https://github.com/odvcencio/kuda/blob/main/x/testdata/scene3d_mesh/main.kd) builds a complete packet with three shapes.

## Draw it in a page

The commands go to a small player in JavaScript, [`site/public/gpu.js`](https://github.com/odvcencio/kuda/blob/main/site/public/gpu.js). Let your server send the bytes in `frame`, and give them to the player:

```js
import { createGPUPlayer } from "/gpu.js";

const adapter = await navigator.gpu.requestAdapter();
const device = await adapter.requestDevice();
const context = document.querySelector("canvas").getContext("webgpu");
const format = navigator.gpu.getPreferredCanvasFormat();
context.configure({ device, format, alphaMode: "opaque" });

const player = createGPUPlayer({ gpuDevice: device, gpuContext: context, gpuFormat: format });
const answer = await fetch("/frame");
await player.replay(new Uint8Array(await answer.arrayBuffer()));
```

Wait for `replay` before you send the next frame. The page needs a browser with WebGPU.

:::note
`x.scene3d` works in programs for Linux, macOS and Windows. The targets `wasm32` and `browser` cannot import it yet, so make the commands on the server. `kuda web-build --scene3d` writes a page that asks for WebGPU and calls your function `scene_frame` for each picture. That page draws nothing by itself.
:::

[Shimu](https://github.com/odvcencio/shimu), the web framework, has a 3D renderer of its own. It uses another format and does not read these packets.

## Write a shader

Selena is a small language for materials. The compiler turns it into WGSL for WebGPU and into Metal:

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

The second command creates the folder `sunset` with `render.wgsl`, `render.metal`, `plan.json` with the bindings, and `defaults.bin` with the values of the parameters. The third prints the WGSL. A program can do the same at run time with `selena.CompileShader` from `std.selena`.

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

A **graph** joins several shaders, so that one draws what the next one needs. The compiler can write a graph as one HTML page that draws with WebGPU. Try it in the top folder of the Kuda repository:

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

[Extended modules](/docs/x-modules) lists all of `x.scene3d`, and [Standard library](/docs/stdlib) lists `std.scene`, `std.selena`, `std.math3d` and `std.keyframes`.
