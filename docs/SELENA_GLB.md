# Export a textured GLB from Kuda

A GLB file holds a 3D model with its textures in one file, in the binary form
of glTF. This command generates a small one. Run it at the repository
root and choose a new output file.

```text
kuda run examples/selena/limits -- porcelain.glb --preview --texture 512
```

The [porcelain example](../examples/selena/limits/main.kd) starts with a
closed [subdivision cage](SELENA_LIMITS.md). It adds flutes and a scalloped
lip, then bakes base color, metallic and roughness, and tangent-space normals.
The glaze uses the same field as the [studio renderer](SELENA_TRANSPORT.md).
You can inspect the GLB in a glTF viewer without the Kuda source.

## Set the level of detail

```text
kuda run examples/selena/limits -- --dry-run --error-um 10 --edge-um 800
kuda run examples/selena/limits -- porcelain-fine.glb --error-um 10 --edge-um 800 --texture 4096
kuda run examples/selena/limits -- porcelain.ply --error-um 20 --edge-um 1050
```

| Option | Meaning |
| --- | --- |
| `--error-um` | Maximum sampled deviation in micrometres. Default 85, or 200 with `--preview`. |
| `--edge-um` | Maximum rest edge length in micrometres. Default 2,500, or 4,000 with `--preview`. |
| `--texture` | GLB texture width and height. Choose a power of two from 64 to 4,096. Default 1,024. |
| `--dry-run` | Measure and verify the geometry without saving a file. |

The program reports the welded vertex count in `vertices`. The GLB count
in `fileVertices` includes the extra vertices needed for UV seams. Each
duplicate keeps its original position and normal. PLY retains the shared
indices and model units in millimetres.

The example budgets 524,288 welded vertices, 1,048,576 triangles and 16
refinement levels. It fails if refinement cannot reach the requested
sample limits within those budgets. `maxErrorUm` measures sampled edge
midpoints and face centroids before export. A narrow feature between
samples can escape that test. Use a smaller rest edge limit to sample
finer detail. Manufacturing tolerances need independent verification.
A full 4K export can use about 1 GiB of working memory. The PNGs use
stored DEFLATE blocks.

## Encode a mesh in memory

```kd
pkg example

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let z = selena.Vec3.{ z: 1.0 }
    let normals = [z, z, z]
    let points = [selena.Vec3.{}, selena.Vec3.{ x: 25.0 }, selena.Vec3.{ y: 25.0 }]
    let faces = [0u32, 1, 2]
    let mesh = selena.GlbMesh.{
        positions: points[..], normals: normals[..], indices: faces[..],
        metersPerUnit: 0.001, roughness: 0.4, metallic: 0.0,
        baseColor: selena.Vec3.{ x: 0.05, y: 0.45, z: 0.34 }
    }
    var data: [4096]u8
    let size = selena.GlbSize(&mesh)
    if size == 0 || size > data.len { return 1 }
    if selena.EncodeGlb(&mesh, data[..]) != size { return 1 }
    println("{} bytes", size)
    return 0
}
```

`GlbSize` returns the exact required capacity. `EncodeGlb` validates the
input and destination capacity before writing. Keep inputs and output
storage disjoint. The encoder stores one indexed triangle primitive in the
[glTF 2.0 binary container](https://registry.khronos.org/glTF/specs/2.0/glTF-2.0.html).
Use right-handed, Y-up coordinates and counterclockwise front faces.
`metersPerUnit` converts positions to metres before rounding to float32.
The accessor bounds use those stored values.

## Bake procedural material data

1. Start with one UV per triangle corner. The [example atlas](../examples/selena/limits/porcelain/atlas.kd)
   uses `LimitSurface.Coordinate` to unwrap the body, and two separate
   islands for the foot and inner floor.
2. Use `UVSplit.Split` to share indices only where source vertex and UV
   agree. Copy positions and normals using its source map. Split mirrored
   islands and normal discontinuities before calculating tangents.
3. Use `MeshTangents` to compute angle-weighted tangent frames. Its output
   is valid only after success. A glTF bitangent is
   `tangent.w * cross(normal, tangent.xyz)`. Use these same frames to
   bake the normal map. The algorithm does not implement MikkTSpace grouping.
4. For each UV triangle call `TexelRaster.Begin`, then loop over
   `Next()`. Interpolate object-space attributes with `weights` at each
   row-major `pixel`. Coordinates start at the upper left. The top-left
   fill rule assigns shared edges to one triangle.
5. Pass a mask with nonzero coverage to `TexelGutter`. It fills nearby
   pixels with one-based source indices. Copy the same source across all
   maps to avoid introducing seams during filtering.
6. Use [EncodePng](SELENA_FILM.md) to encode base color with sRGB transfer,
   and `FilmOptions.data` for linear data. Put roughness in green and
   metallic in blue. The encoder embeds complete PNG files unchanged.
   It checks chunk structure and checksums without inflating the image.

The [baker](../examples/selena/limits/export.kd) maps the two brushed-metal
slopes to one equivalent roughness for the core glTF material. Viewers
supply their own lighting, tone mapping and filtering. The GLB contains
the vessel. The studio's light panels, plinth and atmosphere remain in
the procedural scene.
