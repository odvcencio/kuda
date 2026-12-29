# Adaptive displacement in Kuda

Use `std.selena.MicroMesh` to split indexed triangles wherever a Kuda
function bends the surface or the projected edges get too long. A shared
edge has one midpoint and one split decision. Neighboring faces can
refine to different densities while sharing the same vertices. Splitting
a short edge also requests the longest rest edge of its incident faces.
This reduces slivers on steep relief.

## Generate a closed relief

From the Kuda checkout, use a compiler that includes the updated
`std.selena`. Give the exporter a fresh path.

```sh
kuda run examples/selena/micropolygons -- --dry-run
kuda run examples/selena/micropolygons -- relief.ply --error-um=35 --edge-um=500
```

The [example](../examples/selena/micropolygons/medal/medal.kd) starts
from 96 triangles. It evaluates an engraved plate with a 36 mm outside
diameter, a 0.6 mm rounded edge and 96 side flutes. Edit `Surface` or
`relief` to change the shape. The plate faces the positive Z axis.

Both commands print JSON with vertex and triangle counts, refinement
level, sample count, observed final errors and PLY size. The dry run
also encodes and validates the PLY in memory. The binary little-endian
file contains double positions and normals and 32-bit triangle indices.
Use millimeters when importing it. The CLI checks the closed edge count
and Euler characteristic and refuses to overwrite an existing file.

`--error-um` sets the allowed sample deviation. `--edge-um` sets a
separate spacing limit in the undeformed mesh. Both take positive
whole micrometers up to 10000. These checks measure the mesh at defined
samples. They do not certify a manufacturing tolerance.

## Write a displacement program

Fill the original samples and indices in caller-owned buffers. Return
one result for each requested sample until `done` is true.

```kd
pkg surface

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    var samples: [256]geometry.MicroSample
    var points: [256]geometry.Vec3
    var normals: [256]geometry.Vec3
    var indices: [1536]u32
    var edges: [1024]geometry.MicroEdge
    var m = geometry.MicroMesh.{
        samples: samples[..], points: points[..],
        indices: indices[..], edges: edges[..],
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
        guard m.Raise(0.16*x*(1.0-x)) else {
            eprintln("{}", m.problem)
            return 1
        }
    }
    guard m.Normals(normals[..]) else { return 1; }
    println("{} vertices, {} triangles", m.vertices, m.triangles)
    return 0
}
```

Use `Raise(height)` for a signed distance along the normalized sample
normal. Use `Place(position)` for an arbitrary absolute XYZ position.
The sample's `rest`, `normal` and `uv` are linearly interpolated three-
component vectors. Keep the displacement a deterministic function of
the sample so repeated evaluations agree. Use a continuous coordinate
on each shared edge. Two coincident positions with separate indices
are separate edges.

Read the final positions from `points[..m.vertices]`, the triangle list
from `indices[..3*m.triangles]` and the interpolated attributes from
`samples[..m.vertices]`. Pass an optional `roots` buffer of type
`[]mut u32` to retain each output triangle's original zero-based face
index. `Normals` writes area-weighted normals from the displaced
triangles. It fails on an isolated vertex or a vanishing normal sum.

## Choose the sampling limits

| `MicroOptions` field | Meaning |
|---|---|
| `levels` | Maximum number of split rounds, 0 through 32. Zero verifies the seed mesh at the requested samples. |
| `error` | At each edge midpoint and face centroid, compare the function value with the interpolated displaced positions. |
| `maxEdge` | Maximum length of a displaced triangle edge. |
| `maxRestEdge` | Maximum length of an edge in rest coordinates, always in model units. |
| `view` | Model units by default. Set a camera to measure `error` and `maxEdge` in pixels. |
| `rejectFlips` | Require every accepted face normal to have positive dot product with the rest triangle normal. |

All three numerical thresholds are nonnegative. A zero threshold
disables that test. Enable at least one. The error probes can miss
oscillations between samples. Set `maxRestEdge` below the smallest
feature spacing you need to resolve. With `error` disabled the
algorithm can skip evaluations of unsplit edges, so `maxError` is
not a completed error measurement in that mode.

For an orthographic view use `geometry.MicroView.{ pixelsPerUnit: 128.0 }`.
For perspective use an origin, forward vector, positive near distance
and focal length in pixels.

```kd
let camera = geometry.MicroView.{
    origin: geometry.Vec3.{ z: 6.0 }, forward: geometry.Vec3.{ z: -1.0 },
    near: 0.1, focal: 1024.0,
}
let options = geometry.MicroOptions.{
    levels: 14, maxEdge: 1.5, error: 0.25, maxRestEdge: 0.02, view: camera,
}
```

The perspective test takes the larger of the projected separation and
the 3D distance scaled by focal length over the nearer depth. This keeps
motion along the viewing direction visible to the error test. Depth
clamps at `near`. Cull invisible geometry separately.

## Budget the buffers

Use separate storage for every slice. For V output vertices and F
triangles allow V samples, V positions, 3F indices and optionally F root
IDs. The edge table uses open addressing. Allow at least four entries
per three distinct edges. For a closed manifold, 2F slots suffice.
For disconnected triangles, 4F slots suffice. Size these buffers for
peak output. Use package-level storage for large arrays.

A failed call returns `false` and sets `problem`. Check every return.
Capacity, refinement limits, invalid input, repeated directed edges,
more than two faces per edge and collapsed triangles can all stop
refinement. A failed split keeps the previous complete index list.
Only publish the output when `done` is true. Start again from the
original input to try a different budget.

See the [shared-edge tests](../stdlib/selena/geometry/micro_test.kd)
and the [regular limit surface guide](SELENA_PATCHES.md).
