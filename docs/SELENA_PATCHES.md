# Evaluate a smooth surface from a control grid

`SamplePatch` computes a point on the smooth surface that a grid of control points describes. It returns the position, the tangents, the normal and all second derivatives.

Use it to place an object on a surface, to orient a material, or to displace the surface itself. The surface is the limit of Catmull-Clark subdivision: the shape that you get when you subdivide the grid without end. The code is in the Kuda library `std.selena`.

## First sample

```kuda
pkg shape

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

The offset moves the point along the normal, so the height grows by a little less than 0.05.

## The calls

| Call | Result |
|---|---|
| `SamplePatch(controls, u, v)` | The surface at one position of a face |
| `PatchWeights(u, v)` | The weights for one position, for use with many control grids |
| `EvaluatePatch(controls, &weights)` | The surface with stored weights |
| `GridPatch(grid, columns, rows, x, y, wrapU, wrapV, controls)` | Copies the 16 controls of one face from a larger grid |
| `OffsetPatch(&sample, h, hu, hv)` | The surface moved along its normal by a height field |

`SamplePatch` and `EvaluatePatch` need exactly 16 finite controls. `u` and `v` are from 0 to 1, including both ends.

| Field of a sample | Meaning |
|---|---|
| `valid` | `false` when the input was refused. Check it before you use the other fields. |
| `regular` | `false` when the tangents do not span a plane. Check it before you use the normal or displace the surface. |
| `position` | The point, in the unit of the controls |
| `du`, `dv` | Change of the position per unit of `u` and `v` |
| `duu`, `duv`, `dvv` | Second derivatives |
| `normal` | The normalized cross product of `du` and `dv`. Zero if the sample is not regular. |

A sample is not regular when a tangent is zero, or when the sine of the angle between the tangents is at most 10⁻¹². To turn the normal around, reverse one of the two directions.

## Choose the control points

The 16 controls are in rows. `u` grows to the right and `v` grows downward. The surface covers the middle face. It passes near the four corners of that face, not through them, and every control can move it.

```text
 0     1     2     3
 4     5-----6     7
       |     |
 8     9----10    11
12    13    14    15
```

`GridPatch` takes the controls from a larger grid. This grid has 10 columns and 8 rows, and it closes around `u`:

```kuda
import std.selena as geometry

func seam(grid: []geometry.Vec3) -> geometry.PatchSample {
    var controls: [16]geometry.Vec3
    guard geometry.GridPatch(grid, 10, 8, 9, 3, true, false, controls[..]) else {
        return geometry.PatchSample.{  }
    }
    return geometry.SamplePatch(controls[..], 1.0, 0.5)
}
```

- Faces count from zero. On an axis of N controls that closes, the last face joins the controls N-1 and 0. Leave out the second copy of the seam, and supply at least three controls.
- An axis that does not close has N-1 faces and needs at least two controls. At the border, `GridPatch` adds one row by extrapolation. This gives the same corners and border curves as `geometry.CatmullClark`.
- `GridPatch` returns `false` and changes nothing for wrong sizes, a face outside the grid, a short buffer or a control that is not finite.

## Reuse the weights for an animation

The weights depend only on the position on the face. Compute them once and use them for each pose.

```kuda
import std.selena as geometry

// Return how much the height of one point changes between two poses.
func lift(rest: []geometry.Vec3, posed: []geometry.Vec3) -> f64 {
    let w = geometry.PatchWeights(0.37, 0.61)
    let start = geometry.EvaluatePatch(rest, &w)
    let end = geometry.EvaluatePatch(posed, &w)
    guard start.valid && end.valid else {
        return 0.0
    }
    return end.position.z - start.position.z
}
```

For another value per control, such as a color, add up `w.Coefficient(i).value * value[i]` over the 16 controls. `Coefficient` also returns the weights `du`, `dv`, `duu`, `duv` and `dvv`. It returns zeros for invalid weights and for an index above 15.

## Displace the surface

For a height field `h`, call `OffsetPatch(&p, h, hu, hv)`. `hu` and `hv` are the derivatives of the height in patch coordinates. The new point is `P + h N`. The new tangent along `u` is `Pᵤ + hᵤ N + h Nᵤ`. The last term follows the bend of the surface, so the normal for shading is right. If the sample or the new surface is not regular, the result has `valid = false`.

When you divide a face in two along each axis, multiply the first derivatives of the small face by two and the second derivatives by four to compare them with the large face.

## Turn the surface into triangles

1. Store the position on the surface in the field `uv` of each `MicroSample`, and share the indices along patch borders. [SELENA_MICROPOLYGONS.md](SELENA_MICROPOLYGONS.md) describes `MicroMesh`.
2. For each requested sample, find the patch that owns the position and evaluate it.
3. Add the displacement, and pass `raised.position` to `m.Place`.
4. For smooth shading, evaluate the same function at the final points and use `raised.normal`. For normals of the flat triangles, use `m.Normals`.

## Run the tests

```sh
kuda test stdlib/selena/geometry
```

[`patch_test.kd`](../stdlib/selena/geometry/patch_test.kd) includes two displaced patches that share an edge.

## Limits

- The functions work on a regular grid, where four faces meet at each inner point. They do not handle creases or points where another number of faces meet.
- They compute the surface directly with 64-bit floats and use no other library.

The [OpenSubdiv patch overview](https://opensubdiv.org/docs/far_overview.html) describes this kind of patch. The [OpenSubdiv surface guide](https://opensubdiv.org/docs/subdivision_surfaces.html) explains the difference between a limit surface and its triangles.
