# Find the triangle that a ray hits

A **bounding volume hierarchy** (BVH) is a tree of boxes around the triangles of a mesh. With the tree, a ray query tests a few triangles instead of all of them. This page shows how to build the tree in Kuda, query it on the CPU, and pack it for a shader. Use it for visibility, bounced rays and picking. The code is in the library `std.selena`.

## First sample

The mesh has one triangle. The ray goes two units along Z for each step of `t`, so it reaches the triangle at `t = 1`.

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let points = [selena.Vec3.{  }, selena.Vec3.{ x: 1.0 }, selena.Vec3.{ y: 1.0 }]
    let indices = [0u32, 1, 2]
    var nodes: [1]selena.BVHNode
    var order: [1]u32
    let n = selena.BuildBVH(points[..], indices[..], nodes[..], order[..])
    if n == 0 {
        return 1
    }
    let ray = selena.BVHRay.{ origin: selena.Vec3.{ x: 0.25, y: 0.25, z: 2.0 }, direction: selena.Vec3.{ z: -2.0 }, tMin: 0.0, tMax: 1.0 }
    let hit = selena.ClosestBVH(points[..], indices[..], nodes[..n], order[..], ray)
    if !hit.valid {
        return 1
    }
    println("triangle {} at t = {}", hit.face, hit.t)
    return 0
}
```

```text
triangle 0 at t = 1.000000
```

## The calls

| Call | Result |
|---|---|
| `BuildBVH(points, indices, nodes, order)` | The number of nodes, or zero if the build failed |
| `RefitBVH(points, indices, nodes[..n], order)` | `true` when the boxes fit the moved points |
| `ClosestBVH(points, indices, nodes[..n], order, ray)` | The nearest hit |
| `AnyBVH(points, indices, nodes[..n], order, ray)` | `true` at the first hit |
| `PackBVHNodes(nodes[..n], bytes)` | `true` when the nodes are in the buffer |
| `PackBVHTriangles(points, indices, order, bytes)` | `true` when the triangles are in the buffer |

No call changes your points or your indices.

## Build and update the tree

1. For `N` triangles, supply `3*N` indices, space for `2*N-1` nodes and space for `N` entries in `order`. The buffers must not overlap. For large meshes, keep them outside the stack.
2. Call [`BuildBVH`](../stdlib/selena/geometry/bvh.kd). Before it writes, it checks the space, the coordinates, the number of indices and the range of each index. If it returns zero, do not use the buffers.
3. Use only `nodes[..n]` and `order[..N]` from then on. The builder uses the other nodes as work space. Keep the tree and its order together.
4. After you move points, call `RefitBVH` and check the result. It computes the boxes again from the leaves to the root, in one pass. It keeps the order of the triangles.
5. Build again when the number of triangles changes. When a deformation makes many boxes overlap, compare the query cost before and after a new build.

Each leaf has one to four consecutive slots of `order`, and `order[slot]` is the original number of the triangle. To split a node, the builder compares surface area times triangle count in twelve bins per axis. Triangles with the same center, and very deep parts of the tree, are split by count.

## Choose a ray interval

Both queries test the points `origin + direction*t` for `t` from `tMin` to `tMax`, including both ends.

- `tMin` is finite and not negative. `tMax` can be infinite.
- The direction is finite and not zero.
- For a ray from a surface to a light, use the difference of the two positions as the direction and set `tMax` a little below 1. Use a `tMin` above zero, or move the origin, so that the ray does not hit its own surface.

`ClosestBVH` returns `valid`, `face`, `t`, and `weights`: the barycentric weights in the corner order of the triangle. If two triangles have the same `t`, the smaller number wins. `nodeTests` and `triangleTests` count the work, also for a miss.

The queries use [`RayTriangle`](../stdlib/selena/geometry/ray.kd) in double precision. Both sides of a triangle count. Shared edges belong to both triangles. A triangle without area, or a ray parallel to a triangle, gives no hit.

## Upload two storage buffers

[`PackBVHNodes` and `PackBVHTriangles`](../stdlib/selena/geometry/bvh_pack.kd) write the tree for a shader. The buffers need `32*n` and `48*N` bytes. Check both results before you upload, and pack both again after a refit.

Read each buffer as an array of `vec4`: four little-endian 32-bit floats. Convert the addresses to unsigned integers by value, not by bits.

| Record | XYZ | W |
|---|---|---|
| Node `2*i` | Minimum of the box | For a branch, the node to continue with after a miss. For a leaf, the first triangle slot. |
| Node `2*i+1` | Maximum of the box | Zero for a branch, the number of triangles for a leaf |
| Triangle `3*slot` | Corner A | Original number of the triangle |
| Triangle `3*slot+1` | Corner B | Zero, free for your own data |
| Triangle `3*slot+2` | Corner C | Zero, free for your own data |

You need this procedure only if you write the traversal yourself. Selena writes it for you: see [SELENA_RAYS.md](SELENA_RAYS.md).

1. Start at node 0 and stop at node `n`.
2. If the ray misses the box of a branch, continue with the node in W. Otherwise continue with the next node.
3. At a leaf, test the triangles only if the ray meets the box. Then continue with the next node.

All addresses count nodes or triangles from the start of the buffer. Multiply by two or three only when you read the buffer.

## Check the result

Run the tests from a checkout of the Kuda repository.

```sh
kuda test stdlib/selena/geometry
```

The [BVH tests](../stdlib/selena/geometry/bvh_test.kd) compare the queries with a test of every triangle, before and after the points move. They also check the packed layout. [SELENA_RAYS.md](SELENA_RAYS.md#check-a-gpu-against-the-cpu) shows how to check the shader queries.

## Limits

- `BuildBVH` accepts 1 to 2,147,483,647 triangles, if the memory is there.
- Each packed buffer holds at most 16,777,216 nodes or triangles, because a 32-bit float holds every whole number up to that value.
- The packers refuse coordinates outside the range of a 32-bit float. `PackBVHNodes` rounds the boxes outward, so a box never becomes too small, even on a GPU that treats tiny values as zero.
- Points lose precision when they are packed. Use small coordinates and suitable units before you pack a model with fine detail.
