# Add real relief to a mesh

`MicroMesh` splits the triangles of a mesh and moves the new points with a function that you write. It splits only where the surface bends or an edge is too long. Use it to give a model carved or raised detail, for a render or for a 3D printer. The code is in the Kuda library `std.selena`.

## First sample

This program starts with one triangle and raises it to a curved sheet.

```kuda
pkg surface

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    var samples: [256]geometry.MicroSample
    var points: [256]geometry.Vec3
    var normals: [256]geometry.Vec3
    var indices: [1536]u32
    var edges: [1024]geometry.MicroEdge
    var m = geometry.MicroMesh.{ samples: samples[..], points: points[..], indices: indices[..], edges: edges[..] }
    let corners = [geometry.Vec3.{  }, geometry.Vec3.{ x: 1.0 }, geometry.Vec3.{ y: 1.0 }]
    for i in 0..3 {
        samples[i] = geometry.MicroSample.{ rest: corners[i], uv: corners[i], normal: geometry.Vec3.{ z: 1.0 } }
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

`Begin` takes the number of points, the number of triangles and the options. After that, `m.sample` asks for one point at a time, and you answer with `Raise` until `m.done` is true.

## The calls

| Call | Result |
|---|---|
| `m.Begin(points, triangles, options)` | Starts with the points in `samples` and the triangles in `indices` |
| `m.Raise(height)` | Moves the requested point along its normal by a distance with a sign |
| `m.Place(position)` | Moves the requested point to any position |
| `m.Normals(normals)` | Writes a normal for each point, weighted by the area of its triangles |

Each call returns `false` when it fails. Check every result. After `Begin`, `Raise` and `Place`, `m.problem` says why.

- The fields `rest`, `normal` and `uv` of a sample are mixed linearly between the corners.
- Your function must give the same answer for the same sample every time.
- `Normals` fails for a point without a triangle and for normals that cancel out.

When `m.done` is true, read the result from these buffers:

| Buffer | Contents |
|---|---|
| `points[..m.vertices]` | Final positions |
| `indices[..3*m.triangles]` | Triangles |
| `samples[..m.vertices]` | Mixed `rest`, `normal` and `uv` |
| `roots[..m.triangles]` | The number of the original triangle, if you passed the buffer `roots` (`[]mut u32`) |

## Choose when to split

| Field of `MicroOptions` | Meaning |
|---|---|
| `levels` | The largest number of rounds, 0 to 32. If the mesh needs more, the call fails. Zero only tests the mesh that you start with. |
| `error` | The largest distance between your function and the flat triangles, measured in the middle of each edge and each triangle |
| `maxEdge` | The longest edge after the points move |
| `maxRestEdge` | The longest edge before the points move, always in model units |
| `view` | Leave it out to measure in model units. Set a camera to measure `error` and `maxEdge` in pixels. |
| `rejectFlips` | Refuse a triangle whose normal turns away from its original normal |

The three limits `error`, `maxEdge` and `maxRestEdge` are zero or more. Zero turns a limit off, and at least one must be on. The error test looks only at the measured points, so it can miss a wave between them. Set `maxRestEdge` below the smallest detail that you need. When `error` is zero, `maxError` is not a complete measurement.

Neighboring triangles share the middle point of their edge and always split it together, so the mesh has no cracks. When a short edge must split, the longest edge of its triangles splits too. That avoids thin triangles on steep relief.

### Measure in pixels

For a perspective camera, set the origin, the forward vector, a near distance above zero and the focal length in pixels:

```kuda
import std.selena as geometry

func closeUp() -> geometry.MicroOptions {
    let camera = geometry.MicroView.{ origin: geometry.Vec3.{ z: 6.0 }, forward: geometry.Vec3.{ z: -1.0 }, near: 0.1, focal: 1024.0 }
    return geometry.MicroOptions.{ levels: 14, maxEdge: 1.5, error: 0.25, maxRestEdge: 0.02, view: camera }
}
```

For an orthographic camera, use `geometry.MicroView.{ pixelsPerUnit: 128.0 }`.

The perspective test takes the larger of two lengths: the distance on the screen, and the distance in space times the focal length divided by the nearer depth. Movement toward the camera therefore counts too. A depth below `near` counts as `near`. The test does not remove triangles that the camera cannot see.

## Reserve the buffers

Use a separate buffer for every field, and size them for the largest result. For V points and F triangles:

| Buffer | Entries |
|---|---|
| `samples`, `points` | V |
| `indices` | 3F |
| `roots`, if you use it | F |
| `edges` | At least four for every three different edges: 2F for a closed mesh, 4F for separate triangles |

Keep large buffers in package variables, not on the stack.

These problems stop the work: a full buffer, too many levels, an invalid input, two triangles that use an edge in the same direction, more than two triangles at one edge, and a triangle without area. A failed split keeps the last complete list of triangles, but use the result only when `done` is true. To try other limits, start again with the original points.

## Export a complete model

The [example](../examples/selena/micropolygons/medal/medal.kd) makes a closed plate from 96 triangles: 36 mm wide, with a rounded edge of 0.6 mm, 96 flutes on the side and an engraved face toward positive Z. Change `Surface` or `relief` for another shape. Run it from a checkout of the Kuda repository.

```sh
kuda run examples/selena/micropolygons -- --dry-run
kuda run examples/selena/micropolygons -- relief.ply --error-um=35 --edge-um=500
```

Both commands print the same line:

```text
{"vertices":82622,"triangles":165240,"level":9,"queries":1783438,"maxErrorUm":34.988205,"maxRestEdgeUm":367.975270,"bytes":6114214}
```

- `--dry-run` builds and checks the file in memory and does not write it.
- `--error-um` is `error` and `--edge-um` is `maxRestEdge`, in whole micrometers from 1 to 10,000.
- The PLY file is binary and little-endian, with positions and normals as 64-bit floats and 32-bit indices. Import it in millimeters.
- The program checks the number of closed edges and the Euler characteristic, and it does not write over an existing file.

## Run the tests

```sh
kuda test stdlib/selena/geometry
```

[`micro_test.kd`](../stdlib/selena/geometry/micro_test.kd) covers shared edges.

## Limits

- The error is measured at chosen points. It is not a guarantee for a manufacturing tolerance.
- Two points at the same position with different indices are two points. Their edges are not shared, so use one index for a seam that must stay closed.
- Your function must be continuous along a shared edge.

To start from a smooth surface instead of flat triangles, see [SELENA_PATCHES.md](SELENA_PATCHES.md).
