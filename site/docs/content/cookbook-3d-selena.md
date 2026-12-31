# Cookbook: 3D scenes, Selena shaders & studio exports

[[toc]]

Kuda owns its entire 3D rendering stack with zero external dependencies: Selena shaders and multi-pass graphs ([`std.selena`](/api/std.selena)), coarse frame buffers ([`std.gpu`](/api/std.gpu)), path tracing ([`std.render`](/api/std.render)), desktop Vulkan/Metal/direct-display windows ([`std.window`](/api/std.window)), browser scenes ([`std.scene`](/api/std.scene), [`std.camera`](/api/std.camera)), MaterialX OpenPBR ([`std.mtlx`](/api/std.mtlx)), GLB geometry, and single-/multi-part OpenEXR 2.0+ images.

This cookbook walks through the complete workflow grounded in [`examples/selena/`](https://github.com/odvcencio/kuda/tree/main/examples/selena). For focused deep dives, see [Selena graphs](/docs/selena-graphs), [Selena materials](/docs/selena-materials), [Selena geometry](/docs/selena-geometry), [Selena raytracing](/docs/selena-raytracing), [Browser scenes](/docs/browser-scenes), [Camera and film](/docs/camera-and-film), and [Desktop GPU windows](/docs/desktop-gpu-windows).

## 1. Write a Selena material and compile it to WGSL + Metal

Save a `.sel` material (here from [`examples/selena/compile/main.kd`](https://github.com/odvcencio/kuda/blob/main/examples/selena/compile/main.kd)):

```text
material Glaze {
    param absorption: vec3 = vec3(0.125, 0.5, 1.0)
    surface(geo) -> color {
        return volumeTransmittance(absorption, 0.5)
    }
}
```

Check and emit shaders directly from the CLI:

```sh
kuda selena --check glaze.sel
kuda selena --wgsl glaze.sel
kuda selena --metal glaze.sel
kuda selena -o dist/glaze glaze.sel
```

The output directory receives `render.wgsl`, `render.metal`, `defaults.bin` (little-endian padded defaults), and `plan.json` (bindings and layout). Or invoke the exact same compiler **in-process** with zero allocations and zero subprocesses using `selena.CompileShader`:

```kuda
pkg main

import std.selena

const Glaze = """
    material Glaze {
        param absorption: vec3 = vec3(0.125, 0.5, 1.0)
        surface(geo) -> color {
            return volumeTransmittance(absorption, 0.5)
        }
    }
    """

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    var out: selena.ShaderOutput
    guard selena.CompileShader(Glaze, "Glaze", &mut out) else {
        eprintln("line {}: {}", out.line, out.message[0..out.messageBytes].as_str())
        return 1
    }
    println("wgsl={}B metal={}B defaults={}B", out.renderBytes, out.metalBytes, out.defaultBytes)
    return 0
}
```

Notice that `CompileShader` tree-shakes unused helpers automatically: the emitted WGSL contains `volumeTransmittance(` and omits unrelated functions such as `fieldFractal(`.

## 2. Wire a multi-pass graph (`compute` → indirect `render` → `post`)

[`examples/selena/graph/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/graph) pairs three `.sel` files:

- **`scene.sel`** declares budgets, buffers, HDR/depth textures, and three passes (in reverse declaration order to prove the linker sorts by read/write dependencies):

```text
@budget(maxSide = 1024, vram = 13MiB, commands = 2048)
graph Enamel(size: uvec2) {
    uniform view: enamel
    buffer span: upload(u32, 2)
    buffer poses: storage(vec4, 8)
    buffer draws: storage(u32, 5)
    resource hdr: texture2d(rgba16float, size)
    resource depth: textureDepth2d(size)

    pass finish = post resolve(view, selScene: hdr) -> color(swapchain)
    pass shade = render enamel(view) indirect(poses, draws, 1)
        -> color(hdr), depth(depth) clear(0.014, 0.024, 0.036, 1)
    pass arrange = compute enamel.place(frame: view, ranges: span,
        instances: poses, args: draws) dispatch(1, 1, 1)
}
```

- **`enamel.sel`** contains both a `@workgroup(8)` compute kernel (`place`) that writes instance transforms and indirect draw arguments, and a PBR + clearcoat material (`Enamel`).
- **`resolve.sel`** applies an AgX HDR bloom/tonemap pass (`toneAgX`) targeting the swapchain.

Inspect the topological schedule, VRAM budget, and linked JSON plan from the CLI:

```sh
kuda selena --plan examples/selena/graph/scene.sel
kuda selena --check --shader enamel=examples/selena/graph/enamel.sel#Enamel examples/selena/graph/scene.sel
kuda test examples/selena/graph
kuda run examples/selena/graph
```

From Kuda code, `selena.GraphSources` discovers every shader alias referenced by the graph, and `selena.CompileGraph` links and schedules them into a caller-owned `selena.GraphOutput`:

```kuda no_check
// Excerpt from examples/selena/graph/main.kd (run from repository root).
var shaders: [2]selena.GraphShader
let n = selena.GraphSources(source, shaders[..], out)
// Assign shaders[i].source and target ("rgba16float" for HDR render pass), then:
let ok = selena.CompileGraph(source, shaders[..n], out)
```

## 3. Run on WebGPU (browser) and native Vulkan / Metal

- **Browser (WebGPU):** Compile a package importing `std.scene`, `std.scene3d`, `std.camera`, or `std.render` with `kuda build --target=browser <dir> app.js`. The compiler automatically bundles the 3D modules (within the 1 MiB output cap). See [`examples/browser_scene/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_scene), [`examples/browser_openpbr/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_openpbr), and [`examples/browser_water/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_water).
- **Native desktop (Vulkan / Metal / `--direct-display`):** Use [`std.window`](/api/std.window) and [`std.gpu`](/api/std.gpu), declaring `/window:rw` and `/gpu:rw` in `uses` and `kuda.toml`. Keep `/gpu` submissions coarse (one command buffer per frame — `KD7001`).

## 4. Export GLB, MaterialX OpenPBR, and OpenEXR 2.0+

All three production interchange formats live directly inside `std.*` with zero external libraries or C bindings:

| Format | Entry points | Source |
| --- | --- | --- |
| **GLB (glTF 2.0 binary)** | `selena.GlbSize(&mesh)`, `selena.EncodeGlb(&mesh, dst)` | [`stdlib/selena/geometry/glb.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/selena/geometry/glb.kd) |
| **MaterialX OpenPBR** | `mtlx.MtlxExportOpenPBR`, `mtlx.MtlxExportOpenPBRWithUIName`, `mtlx.MtlxExportOpenPBRTextures`, `mtlx.MtlxImportOpenPBR`, `mtlx.MtlxImportOpenPBRWithUIName` | [`stdlib/mtlx.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/mtlx.kd) |
| **OpenEXR (scanline)** | `selena.ExrSize(w, h, names)`, `selena.EncodeExr(w, h, names, pixels, dst)` | [`stdlib/selena/geometry/exr.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/selena/geometry/exr.kd) |
| **OpenEXR 2.0+ (multi-part / deep / Cryptomatte)** | `selena.ExrEncodeMultiPart`, `selena.ExrInspectMultiPart`, `selena.ExrReadPartInfo`, `selena.ExrDecodeScanlinePart`, `selena.ExrDecodeDeepPart`, `selena.F32ToHalf`, `selena.HalfToF32`, `selena.CryptoFormatHeaders` | [`stdlib/selena/geometry/exr_studio.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/selena/geometry/exr_studio.kd) |

### Round-trip an OpenPBR material as MaterialX XML

```kuda
pkg main

import (
    std.mtlx
    std.selena
)

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    var params = selena.DefaultOpenPBR()
    params.baseMetalness = 0.85
    params.specularRoughness = 0.18

    var xml_buf: [8192]u8
    let written = match mtlx.MtlxExportOpenPBR("BrushedSteel", &params, xml_buf[..]) {
        Result.Ok(n) => n,
        _ => {
            eprintln("materialx export failed")
            return 1
        },
    }

    var name_buf: [64]u8
    var name_len: usize
    var roundtrip: selena.OpenPBRParams
    match mtlx.MtlxImportOpenPBR(xml_buf[0..written], name_buf[..], &mut name_len, &mut roundtrip) {
        Result.Ok => {},
        _ => {
            eprintln("materialx import failed")
            return 2
        },
    }
    println("name={} xml_bytes={} metalness={} roughness={}", name_buf[0..name_len].as_str(), written, roundtrip.baseMetalness, roundtrip.specularRoughness)
    return 0
}
```

### Encode a single-part HDR OpenEXR image

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let names: [3]str = ["B", "G", "R"]
    var pixels: [12]f32 = [
        0.1f32, 0.2f32, 0.8f32, 0.1f32, 0.5f32, 0.4f32,
        0.9f32, 0.2f32, 0.1f32, 1.5f32, 1.2f32, 0.9f32,
    ]
    let need = selena.ExrSize(2, 2, names[..])
    var exr_buf: [4096]u8
    let written = selena.EncodeExr(2, 2, names[..], pixels[..], exr_buf[..])
    println("exr_need={} exr_written={}", need, written)
    return 0
}
```

Notice the OpenEXR channel names are passed in alphabetical order (`["B", "G", "R"]`) — `EncodeExr` enforces OpenEXR's sorted `chlist` requirement.

## Next steps

- Run `kuda test examples/selena/compile && kuda test examples/selena/graph` to verify the compiler and graph scheduler locally.
- Browse every topic in [`examples/selena/`](https://github.com/odvcencio/kuda/tree/main/examples/selena) (`pbr/`, `ggx/`, `metal/`, `fibers/`, `volume/`, `post/`, `fields/`, `micropolygons/`, `sampling/`, `trace/`, `transport/`, `feedback/`, `stream/`).
- Read [Examples & interactive presets](/docs/examples) for all 13 live playground programs and runnable commands.
