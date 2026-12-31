# Selena geometry and interchange

[[toc]]

Kuda's geometry pipeline lives inside [`std.selena`](/api/std.selena) with zero heap allocation and caller-owned buffers: regular bicubic Catmull-Clark patches, arbitrary-valence `LimitSurface` quad cages with semi-sharp creases, crack-free adaptive `MicroMesh` relief, analytical procedural noise/curl/warp/Voronoi fields, textured glTF 2.0 binary (`GLB`) export, and USD-style layered composition via [`std.stage`](/api/std.stage) and [`std.usda`](/api/std.usda).

## Regular bicubic patches (`SamplePatch`)

For a regular 4×4 control grid (four faces meeting at every interior vertex), `SamplePatch` evaluates the exact Catmull-Clark limit position, first and second derivatives, and unit normal in double precision:

```kuda
pkg main

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo {
    var cage: [16]geometry.Vec3
    for i in 0..16 {
        let x = ((i % 4) as f64) - 1.0
        let y = ((i / 4) as f64) - 1.0
        cage[i] = geometry.Vec3.{ x: x, y: y, z: 0.25 * x * y }
    }
    let p = geometry.SamplePatch(cage[..], 0.5, 0.5)
    guard p.regular else {
        return 1
    }
    let raised = geometry.OffsetPatch(&p, 0.05, 0.0, 0.0)
    guard raised.valid else {
        return 1
    }
    println("height {}, raised height {}", p.position.z, raised.position.z)
    return 0
}
```

```text
height 0.062500, raised height 0.111737
```

Key helpers:

- `GridPatch(grid, cols, rows, x, y, wrapU, wrapV, controls)` extracts a 4×4 patch from a larger open or periodic grid (matching `geometry.CatmullClark` along borders).
- `PatchWeights(u, v)` + `EvaluatePatch(controls, &weights)` reuse weights across animated poses or interpolate vertex attributes with `w.Coefficient(i)`.
- `OffsetPatch(&sample, h, hu, hv)` displaces along `N` and accounts for surface curvature in the displaced tangents (`P_u + h_u N + h N_u`).
- Always check `p.valid` before reading position and `p.regular` before using derivatives or normals (degenerate tangents set `regular = false`).

## General quad cages with creases (`LimitSurface`)

When a mesh has extraordinary vertices (valence ≠ 4, up to 32) or semi-sharp creases (`LimitCrease` with sharpness in `[0, 10]`, where `10` stays permanently sharp), use `LimitSurface`:

```kuda
pkg main

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    let box = [
        geometry.Vec3.{ x: -1, y: -1, z: -1 }, geometry.Vec3.{ x: 1, y: -1, z: -1 },
        geometry.Vec3.{ x: 1, y: 1, z: -1 }, geometry.Vec3.{ x: -1, y: 1, z: -1 },
        geometry.Vec3.{ x: -1, y: -1, z: 1 }, geometry.Vec3.{ x: 1, y: -1, z: 1 },
        geometry.Vec3.{ x: 1, y: 1, z: 1 }, geometry.Vec3.{ x: -1, y: 1, z: 1 },
    ]
    let faces = [4u32, 5, 6, 7, 0, 3, 2, 1, 0, 1, 5, 4, 1, 2, 6, 5, 2, 3, 7, 6, 3, 0, 4, 7]
    var tags: [4]geometry.LimitCrease
    for i in 0..4 {
        tags[i] = geometry.LimitCrease.{ a: faces[i], b: faces[(i + 1) % 4], sharpness: 2.25 }
    }
    var corners: [24]geometry.LimitCorner
    var first: [8]u32
    var table: [16]u32
    var s = geometry.LimitSurface.{
        points: box[..], quads: faces[..], corners: corners[..], first: first[..],
    }
    guard s.Build(tags[..], table[..]) else {
        eprintln("{}", s.problem)
        return 1
    }
    let p = s.Evaluate(0, 0.25, 0.75)
    guard p.regular else {
        return 1
    }
    println("Point ({}, {}, {})", p.position.x, p.position.y, p.position.z)
    return 0
}
```

```text
Point (-0.430556, 0.430556, 1.000000)
```

- Allocate one `LimitCorner` per index, one `first` entry per vertex, and a temporary `table` (`u32`, at least 3 slots per face for a closed manifold or 6 for disconnected quads). Release `table` after `Build`.
- For animation, update `points` in place and reuse the topology; call `s.Prepare(faceIdx, &mut face)` once per face per pose, then call `face.Sample(u, v)`.
- To dice a cage across chart boundaries with zero cracks, call `s.Dice(&mut m, options, owners[..])` or drive custom displacement with `LimitDicer` (`Seed` → loop `Submit`). Use `s.Coordinate(&m, tri, corner)` to recover `(face, u, v)` for sharp crease normals.

## Adaptive micropolygon relief (`MicroMesh`)

`MicroMesh` adaptively subdivides triangles where curvature (`error`), final edge length (`maxEdge`), or rest edge length (`maxRestEdge`) exceed thresholds. Shared edges split together with longest-edge propagation, preventing T-junctions and cracks:

```kuda
pkg main

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    var samples: [256]geometry.MicroSample
    var points: [256]geometry.Vec3
    var normals: [256]geometry.Vec3
    var indices: [1536]u32
    var edges: [1024]geometry.MicroEdge
    var m = geometry.MicroMesh.{
        samples: samples[..], points: points[..], indices: indices[..], edges: edges[..],
    }
    let corners = [geometry.Vec3.{}, geometry.Vec3.{ x: 1.0 }, geometry.Vec3.{ y: 1.0 }]
    for i in 0..3 {
        samples[i] = geometry.MicroSample.{
            rest: corners[i], uv: corners[i], normal: geometry.Vec3.{ z: 1.0 },
        }
        indices[i] = i as u32
    }
    let options = geometry.MicroOptions.{ levels: 6, maxRestEdge: 0.20, error: 0.002 }
    guard m.Begin(3, 1, options) else {
        eprintln("{}", m.problem)
        return 1
    }
    while !m.done {
        let x = m.sample.uv.x
        guard m.Raise(0.16 * x * (1.0 - x)) else {
            eprintln("{}", m.problem)
            return 1
        }
    }
    guard m.Normals(normals[..]) else {
        return 1
    }
    println("{} vertices, {} triangles", m.vertices, m.triangles)
    return 0
}
```

```text
45 vertices, 64 triangles
```

- Pass `view: geometry.MicroView.{ origin, forward, near, focal }` to measure `error` and `maxEdge` in screen pixels (or `pixelsPerUnit` for orthographic projection).
- Keep large buffers in package-level arrays, not on the stack. For `V` vertices and `F` triangles, size `edges` to at least `2 * F` (closed mesh) or `4 * F` (open/separate triangles).
- Run the engraved medal generator:

```sh
kuda run examples/selena/micropolygons -- --dry-run
kuda run examples/selena/micropolygons -- relief.ply --error-um=35 --edge-um=500
```

## Procedural fields with exact gradients

Every noise field exists identically in Selena (`vec4(grad.xyz, val)`) and `std.selena` (`Field.{ gradient, value }`), enabling mesh displacement and fragment shading to agree on the exact same surface:

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let p = selena.Vec3.{ x: 4.5, y: 4.5, z: 2.5 }
    let f = selena.FieldRidged(p, 197, 6, 2.0, 0.5, 0.0)
    println("value {}", f.value)
    println("gradient {} {} {}", f.gradient.x, f.gradient.y, f.gradient.z)
    return 0
}
```

```text
value 0.624410
gradient -1.800215 1.316774 -2.075997
```

| Selena intrinsic | `std.selena` (`f64`) | Output |
| --- | --- | --- |
| `fieldNoise(p, seed)` | `FieldNoise` | Smooth signed noise in `[-1, 1]` + analytical gradient |
| `fieldFractal(p, seed, octaves, lac, gain, footprint)` | `FieldFractal` | Filtered multi-octave sum (up to 16 octaves; fades between `0.25` and `0.5` cells) |
| `fieldRidged(p, seed, octaves, lac, gain, footprint)` | `FieldRidged` | Rounded ridges in `[0, 1]` with smooth crest gradient |
| `fieldCurl(p, seed, octaves, lac, gain, footprint)` | `FieldCurl` | Divergence-free 3D velocity vector |
| `fieldWarp(p, seed, octaves, lac, gain, amp, footprint)` | `FieldWarp` | Domain-warped fractal with exact Jacobian-transposed gradient |
| `fieldVoronoi(p, seed, jitter)` | `FieldVoronoi` | Offset to nearest cell point + border distance (`W` = `d2 - d1`) |
| `fieldDissolveMask(val, threshold, edgeWidth)` | `FieldDissolveMask` | `(alpha, edgeGlow)` mask in `[0, 1]` |
| `bumpNormal(n, gradient)` | `BumpNormal` | Tilts shading normal by unnormalized height gradient |

The fields repeat every 65,536 cells along each axis. Check [`examples/selena/fields/curl_warp.sel`](https://github.com/odvcencio/kuda/blob/main/examples/selena/fields/curl_warp.sel) and [`molten_dissolve.sel`](https://github.com/odvcencio/kuda/blob/main/examples/selena/fields/molten_dissolve.sel), or compare GPU vs CPU with:

```sh
kuda test examples/selena/fields/check
kuda run examples/selena/fields/check -- --emit reference.bin
```

## Export textured glTF 2.0 (`GLB`)

Generate a self-contained textured porcelain vessel from a subdivision cage:

```sh
kuda run examples/selena/limits -- porcelain.glb --preview --texture 512
kuda run examples/selena/limits -- --dry-run --error-um 10 --edge-um 800
kuda run examples/selena/limits -- porcelain.ply --error-um 20 --edge-um 1050
```

To encode an indexed mesh directly into a caller-owned buffer:

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let z = selena.Vec3.{ z: 1.0 }
    let normals = [z, z, z]
    let points = [selena.Vec3.{}, selena.Vec3.{ x: 25.0 }, selena.Vec3.{ y: 25.0 }]
    let faces = [0u32, 1, 2]
    let mesh = selena.GlbMesh.{
        positions: points[..], normals: normals[..], indices: faces[..],
        metersPerUnit: 0.001, roughness: 0.4, metallic: 0.0,
        baseColor: selena.Vec3.{ x: 0.05, y: 0.45, z: 0.34 },
    }
    var data: [4096]u8
    let size = selena.GlbSize(&mesh)
    if size == 0 || size > data.len {
        return 1
    }
    if selena.EncodeGlb(&mesh, data[..]) != size {
        return 1
    }
    println("{} bytes", size)
    return 0
}
```

```text
1140 bytes
```

When baking procedural textures onto a GLB mesh:

1. Unwrap one UV per triangle corner (e.g., via `LimitSurface.Coordinate`).
2. Split vertices at UV seams with `UVSplit.Split`.
3. Compute angle-weighted tangent frames with `MeshTangents`.
4. Rasterize triangle attributes with `TexelRaster` (`Begin` → `Next()`) using top-left fill rules.
5. Dilate gutters across island edges with `TexelGutter` so mipmaps/filtering never bleed seams.
6. Encode sRGB base color and `data: true` linear metallic/roughness (G = roughness, B = metallic) and normal PNGs with `EncodePng`, then embed via `EncodeGlb`.

## USD-style layered stages (`std.stage` and `std.usda`)

For larger multi-shot scenes than `std.scene`, [`std.stage`](/api/std.stage) provides zero-allocation layered composition with opinions (`AttrOpinion`), references (`ReferenceArc`), variants (`VariantSelect`), instancing (`InstanceBinding`), time samples (`TimeCode`), and flattened provenance (`FlatStage`, `FlatPrim`, `FlatAttr`).

[`std.usda`](/api/std.usda) imports and exports `#usda 1.0` ASCII layers into caller-owned buffers:

- `UsdaExportLayer(&meta, &layer, out)` and `UsdaExportLayerEx(&meta, &layer, extra, out)`
- `UsdaImportLayer(src, layerId, &mut outMeta, &mut outLayer, &mut buf, strBuf)`
- `UsdaEvalFloat4Track(samples, time, fallback)` and `UsdaOpinionVec4Samples(&buf, opIdx)` for time-sampled tracks

## Related chapters

- [3D scenes hub](/docs/scene3d) — Kuda's 3D stack overview
- [Selena materials and volumes](/docs/selena-materials) — shading fields and MaterialX 1.39.4 export
- [Selena ray tracing](/docs/selena-raytracing) — tracing subdivided and displaced meshes
- [Camera and film](/docs/camera-and-film) — PNG/EXR encoding for baked maps and renders
