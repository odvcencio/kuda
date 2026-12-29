# Sample a Catmull–Clark limit surface in Kuda

Use `std.selena.SamplePatch` to evaluate a regular bicubic Catmull–Clark
face at any local coordinate. The result includes position, tangents, a
unit normal and all three second derivatives. You can use these to place
a contact point, orient a material or drive true geometry displacement.

```kd
pkg shape

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo {
    var cage: [16]geometry.Vec3
    for i in 0..16 {
        let x = ((i % 4) as f64) - 1.0
        let y = ((i / 4) as f64) - 1.0
        cage[i] = geometry.Vec3.{ x: x, y: y, z: 0.25*x*y }
    }
    let p = geometry.SamplePatch(cage[..], 0.5, 0.5)
    guard p.regular else { return 1; }
    let raised = geometry.OffsetPatch(&p, 0.05, 0.0, 0.0)
    guard raised.valid else { return 1; }
    println("Height {}  raised height {}", p.position.z, raised.position.z)
    return 0
}
```

The first height is 0.0625 model units. The offset moves along the
surface normal, so the increase in Z is slightly less than 0.05.

## Choose the control points

The stencil uses **16 controls in row-major order**. U increases to the
right, V increases downward in this diagram. The unit-square domain
covers the middle face. The surface generally passes near its four
corners. Moving any surrounding control can affect the evaluated point.

```text
 0     1     2     3
 4     5-----6     7
       |     |
 8     9----10    11
12    13    14    15
```

Use `GridPatch` to gather the stencil from a rectangular control grid.
In this example the grid has 10 columns and 8 rows and closes around U.

```kd
var controls: [16]geometry.Vec3
guard geometry.GridPatch(grid, 10, 8, 9, 3, true, false, controls[..]) else {
    return false
}
let seam = geometry.SamplePatch(controls[..], 1.0, 0.5)
```

- Face coordinates are zero-based. On a periodic axis of size N the
  last face joins controls N−1 and 0. Omit the duplicate seam row or
  column and supply at least three controls on that axis.
- An open axis has N−1 faces and needs at least two controls.
  `GridPatch` extrapolates one neighboring row at the boundary. This
  reproduces the pinned corners and cubic boundary rule used by
  `geometry.CatmullClark`.
- Invalid dimensions, out-of-range cells, short buffers and nonfinite
  gathered controls return `false` without changing the output.

## Reuse a stencil across animation frames

Call `PatchWeights(u, v)` once for a fixed position on a face, then
pass that stencil to `EvaluatePatch` for every updated control grid.

```kd
let w = geometry.PatchWeights(0.37, 0.61)
guard w.valid else { return false; }
let start = geometry.EvaluatePatch(rest[..], &w)
let end = geometry.EvaluatePatch(animated[..], &w)
```

The stencil stores two sets of one-dimensional basis factors. To
apply the same interpolation to a scalar attribute, sum
`w.Coefficient(i).value * attribute[i]` over the 16 controls. The
coefficient also carries `du`, `dv`, `duu`, `duv` and `dvv` weights.
An invalid stencil or an index outside 0 through 15 returns zero weights.

## Use the derivatives

Both coordinates lie in [0, 1], including endpoints. Pass exactly
16 finite controls. Check `p.valid` before using positions or derivatives.
On a singular chart the result can still contain finite values. Check
`p.regular` before using the normal or applying a displacement.

| Field | Meaning |
|---|---|
| `position` | Limit point in the same units as the controls |
| `du`, `dv` | Change of position per unit of local U and V |
| `duu`, `duv`, `dvv` | Second derivatives in local coordinates |
| `normal` | Normalized cross product of `du` and `dv`, or zero at a singular sample |

A zero tangent or a sine of the tangent angle at most 10⁻¹² marks a
sample singular. Change the winding by reversing one parameter axis.
If a parent face is divided in two along each axis, multiply the child
first derivatives by two and second derivatives by four to compare them
in the parent's coordinates.

For a height field h, call `OffsetPatch(&p, h, hu, hv)`, where `hu` and
`hv` are its first derivatives in patch coordinates. The displaced point
is P + h N. The U tangent is Pᵤ + hᵤ N + h Nᵤ. Including that last term
keeps the shading frame aligned with the actual surface as it bends.
A singular base or offset frame returns `valid = false`.

## Dice into triangles

Store a continuous parameter chart in each `MicroSample.uv` and share
indices across patch boundaries. Resolve the owning patch from each
requested coordinate. Evaluate the limit, apply any displacement and
pass `raised.position` to `MicroMesh.Place`. For a smooth shaded normal,
evaluate the same field at the accepted vertices and use `raised.normal`.
For area-weighted normals of the displaced facets, use `MicroMesh.Normals`.

The [patch tests](../stdlib/selena/geometry/patch_test.kd) include two
displaced patches joined along one edge. Run them with the rest of
[Selena geometry](SELENA_MICROPOLYGONS.md) from the Kuda checkout.

```sh
kuda test stdlib/selena/geometry
```

## Scope

These functions evaluate the regular B-spline patch described in the
[OpenSubdiv patch table overview](https://opensubdiv.org/docs/far_overview.html).
The [OpenSubdiv surface guide](https://opensubdiv.org/docs/subdivision_surfaces.html)
explains the distinction between a limit surface and its tessellation.
Kuda computes the samples directly with binary64 arithmetic. The 4×4
stencil assumes a regular chart and carries no crease sharpness or
extraordinary-vertex topology. It requires no external library.
