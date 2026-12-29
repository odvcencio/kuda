# Trace indexed triangles in Kuda and Selena

Build a bounding volume hierarchy (BVH) once, then use it for visibility
rays, secondary bounces or picking. [`std.selena`](../stdlib/selena/geometry)
keeps your vertex buffer and triangle IDs intact. Import it directly.
The example needs no external packages.

This ray travels two units per step in Z. It reaches triangle zero at
`t = 1`. The distance along the ray is two units.

```kd
import std.selena

func visible() -> bool {
    let p = [selena.Vec3.{}, selena.Vec3.{ x: 1 }, selena.Vec3.{ y: 1 }]
    let indices = [0u32,1,2]
    var nodes: [1]selena.BVHNode
    var order: [1]u32
    let n = selena.BuildBVH(p[..],indices[..],nodes[..],order[..])
    if n == 0 { return false; }
    let ray = selena.BVHRay.{
        origin: selena.Vec3.{ x: 0.25, y: 0.25, z: 2 },
        direction: selena.Vec3.{ z: -2 },
        tMin: 0, tMax: 1,
    }
    let hit = selena.ClosestBVH(p[..],indices[..],nodes[..n],order[..],ray)
    return hit.valid && hit.face == 0 && hit.t == 1
}
```

## Build and update the tree

1. For `N` triangles, supply `3*N` vertex indices, space for `2*N-1`
   nodes and space for `N` entries in `order`. Keep the buffers distinct.
   Use caller-owned storage outside the stack for large meshes.
2. Call [`BuildBVH`](../stdlib/selena/geometry/bvh.kd). It checks capacity,
   finite coordinates, complete triangles and index bounds before writing.
   It accepts 1 through 2,147,483,647 faces, subject to available memory.
   Zero means the build failed. Use only `nodes[..n]` and `order[..N]`
   afterward. The builder uses spare nodes as scratch.
3. Keep the tree and its triangle order together. Each leaf holds one
   through four consecutive slots. `order[slot]` is the original face ID.
   The builder compares surface areas and triangle counts in twelve bins
   per axis. Coincident centers and deep partitions split by count.
4. After moving vertices, call
   `selena.RefitBVH(p,indices,nodes[..n],order[..N])`. It recomputes
   boxes from leaves to root in one reverse pass. It preserves face
   order and escape links. Check the returned boolean before tracing.
   Rebuild after changing face count. If deformations cause many boxes to
   overlap, compare query costs before and after a rebuild.

## Choose a ray interval

Both [query functions](../stdlib/selena/geometry/bvh_query.kd) test the
closed interval `[tMin,tMax]` on `origin + direction*t`. Use a finite,
nonnegative minimum. The upper endpoint may be positive infinity. Supply
a finite, nonzero direction. For a segment to a light, use the difference
between the light position and the shading point as the direction and
set `tMax` just below 1. Choose a positive lower endpoint or offset the
origin to avoid hitting the emitting surface at zero.

- `ClosestBVH` returns `valid`, `face`, `t` and barycentric `weights` in the
  triangle's original corner order. Equal hit parameters favor the smaller
  face ID. Read `nodeTests` and `triangleTests` even on a miss.
- `AnyBVH` takes the same arguments and returns immediately on a hit.

The CPU uses [`RayTriangle`](../stdlib/selena/geometry/ray.kd) in double
precision. Both windings are visible. Shared edges are closed. A degenerate
triangle or a ray parallel to the triangle plane gives no unique hit.

## Upload two storage buffers

Call [`PackBVHNodes(nodes[..n],nodeBytes)` and
`PackBVHTriangles(p,indices,order[..N],triangleBytes)`](../stdlib/selena/geometry/bvh_pack.kd).
Check both results before uploading. The functions require `32*n` and
`48*N` bytes respectively. Repack both after a refit.

Read each buffer as an array of little-endian `vec4` values. All lanes
are 32-bit floats. Convert addresses numerically to unsigned integers.

| Record | XYZ | W |
|---|---|---|
| Node `2*i` | Minimum bounds | Branch escape index or first triangle slot |
| Node `2*i+1` | Maximum bounds | Zero for a branch, triangle count for a leaf |
| Triangle `3*slot` | Vertex A | Original face ID |
| Triangle `3*slot+1` | Vertex B | Zero, available for material data |
| Triangle `3*slot+2` | Vertex C | Zero, available for material data |

Start at node zero. Stop at `n`. If a branch misses the ray, jump to its
escape index. Otherwise advance one node. For a leaf, test the indicated
triangle slots only if its box intersects the ray, then advance one node
in either case. All indices are absolute and count nodes or triangles.
Only the buffer lookup multiplies by two or three.

The packers limit each count to 16,777,216 so all addresses and the end
sentinel are exact. The packers reject coordinates outside the finite float range.
The node packer rounds bounds outward and covers subnormals flushed to
zero. Single-precision vertices can still collapse tiny features. Use a
local origin and suitable units before packing a high-precision model.

Run `kuda test stdlib/selena/geometry` from the Kuda checkout. The
[BVH tests](../stdlib/selena/geometry/bvh_test.kd) compare traversal with
exhaustive ray tests before and after motion and check the packed layout.

## Run Selena ray queries

The [query shader](../examples/selena/trace/queries.sel) declares
[`bvh scene(nodes, triangles);`](SELENA_RAYS.md) after its storage buffers.
Selena supplies `sceneClosest(origin, direction, interval)` and
`sceneAny(origin, direction, interval)` over that packed tree. Both
take two `vec3` values and a `vec2(tMin,tMax)`. `sceneAny` returns a
boolean. `sceneClosest` returns `vec4(u,v,slot,t)`. A negative slot
indicates a miss. For a hit the three weights are `(1-u-v,u,v)`.
Read the input face ID from `triangles[3u*u32(slot)].w`.

Each `bvh` declaration also provides specialized helper functions derived
from the same packed tree, with the specialization buffer supporting up to
24 KiB per compute module for multi-BVH shaders:

- `<prefix>Point(hit)` and `<prefix>Normal(hit)` reconstruct the hit
  position and rescaled geometric normal.
- `<prefix>Shadow(p, n, toLight, bias)` returns `1.0` when the offset
  segment `(p + n * bias) + toLight * t` for `t in [0.0, 0.9999]` misses
  and `0.0` when occluded.
- `<prefix>AO(p, n, radius, seed)` traces a 4-tap stratified
  cosine-weighted hemisphere around `n` via `<prefix>Any`, using a
  self-contained tangent frame (`abs(n.z) > 0.8` guard) and a
  deterministic `u32` hash azimuth rotation from `seed`. It returns `1.0`
  when `radius <= 0.0` (or NaN) or `n` is zero-length, and otherwise
  returns `clamp(1.0 - hits * 0.25, 0.0, 1.0)`.
- `<prefix>Reflect(p, n, dir, bias, maxDist)` traces a secondary reflected
  ray via `<prefix>Closest(p + nn * max(bias, 0.0), reflect(dn, nn),
  vec2(0.0, maxDist))` using normalized `n` and `dir`. On non-positive or
  non-finite `maxDist` it returns `vec4(0.0, 0.0, -1.0, 0.0)`; on
  zero-length `n` or `dir` it returns `vec4(0.0, 0.0, -1.0, maxDist)`.

The shader projects triangles onto the plane perpendicular to the
dominant ray axis, then shears their vertices into ray space. A shared
edge is closed for both windings. Near cancellation, the edge test uses
a relative tolerance of four single-precision epsilons. Exact ties in
`t` use the original face ID. Very thin or nearly coincident surfaces
can still resolve differently at single and double precision.

Build a small reference scene in a fresh directory.

```sh
kuda check examples/selena/trace/queries.sel
kuda test examples/selena/trace/check
kuda run examples/selena/trace/check -- --emit ray-input
```

Dispatch one 64-thread workgroup of the `query` kernel with the
following storage buffers in group 0.

| Binding | Access | Contents |
|---|---|---|
| 0 | Read | `ray-input/nodes.bin` |
| 1 | Read | `ray-input/triangles.bin` |
| 2 | Read | `ray-input/rays.bin`, two float4s per ray for `(origin,tMin)` and `(direction,tMax)` |
| 3 | Read and write | 1,024 bytes for 32 result pairs |

Save binding 3 as `results.bin`. Each pair starts with the closest hit
and ends with a visibility flag in X and zeros in YZW. The flag equals
one for an intersection. The [Kuda checker](../examples/selena/trace/check/main.kd)
recomputes each result. `ray-input/expected.bin` contains the CPU reference
for inspecting layout or comparing individual lanes.

```sh
kuda run examples/selena/trace/check -- results.bin
```
