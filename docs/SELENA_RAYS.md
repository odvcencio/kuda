# Query a triangle mesh in Selena

Declare `bvh scene(boxes, mesh);` in a compute block. Selena gives
you `sceneClosest` for picking and bounced rays, and `sceneAny` for
shadow rays. Both read the same two storage buffers.

This kernel finds a surface below the probe and tests whether a
point light can reach it. Dispatch one workgroup. The result holds
the original face ID, visibility, hit distance and a hit flag.

```selena
compute {
    @group(0) @binding(0) storage read boxes: []vec4;
    @group(0) @binding(1) storage read mesh: []vec4;
    @group(0) @binding(2) storage read_write result: []vec4;
    bvh scene(boxes, mesh);

    fn probe(origin: vec3, direction: vec3) -> vec4 {
        let h = sceneClosest(origin,direction,vec2(0.0,1000.0))
        if h.z < 0.0 { return vec4(0.0) }
        let face = mesh[3u*u32(h.z)].w
        let p = origin+direction*h.w
        let toLight = vec3(2.0,4.0,3.0)-p
        var visibility = 1.0
        if sceneAny(p,toLight,vec2(0.0001,0.9999)) {
            visibility = 0.0
        }
        return vec4(face,visibility,h.w,1.0)
    }

    @workgroup(1) kernel pick(g: global_invocation_id) {
        if g.x == 0u {
            result[0u] = probe(vec3(0.25,0.25,2.0),vec3(0.0,0.0,-1.0));
        }
    }
}
```

For the [single triangle in the Kuda example](SELENA_BVH.md), the result
is `(0,1,2,1)`. Allocate at least 16 bytes for `result`. Bind the exact
packed ranges of the other two buffers so traversal sees the correct
node and triangle counts.

## Bind the geometry

1. Build a bounding volume hierarchy (BVH) with `std.selena.BuildBVH`.
   Pack its used nodes and ordered triangles with `PackBVHNodes` and
   `PackBVHTriangles`. The [buffer layout](SELENA_BVH.md#upload-two-storage-buffers)
   uses two `vec4` records per node and three per triangle.
2. Declare two distinct `storage read` runtime arrays of `vec4`. Put
   `bvh` after those declarations and before any `fn` or kernel.
   Give the node array first and the triangle array second, regardless
   of binding numbers.
3. Choose a name for each tree. For example, `bvh prop(bounds, faces);`
   provides `propClosest` and `propAny`. Several trees can share a compute
   module. Keep the generated function names, including `propTrace`,
   distinct from other declarations. Selena reserves the `selBvh`
   intersection helpers and uses up to 16 KiB for all specialized
   traversal declarations in one module.
4. After a refit, upload both updated buffers before dispatching more
   rays. Changing a tree's contents does not require recompiling the shader.

Selena checks the generated functions with its regular typed helpers.
WGSL reads the storage bindings directly. Metal passes the captured
pointers and element counts through helper calls. Leave `boxesLength`,
`meshLength` and the other generated count names free.

## Read a hit

Both queries take `origin: vec3`, `direction: vec3` and `interval: vec2`.
They trace `origin + direction*t` over the closed interval
`[interval.x, interval.y]`. Use finite inputs, a nonzero direction and
`0 <= interval.x <= interval.y`. A unit direction makes `t` a distance.
For a ray from a point to a light, the difference vector puts the light
at `t = 1`. The probe excludes a small fraction of that segment at both
ends. Adjust the offset to the scale of your scene.

| Call | Result |
|---|---|
| `sceneAny(o,d,interval)` | A boolean. Traversal stops at the first intersection. |
| `sceneClosest(o,d,interval)` | `vec4(u,v,slot,t)` on a hit or `vec4(0,0,-1,interval.y)` on a miss. |
| `scenePoint(hit)` | Barycentric world hit position `vec3`, or `vec3(0.0)` on a miss or invalid slot. |
| `sceneNormal(hit)` | Unit geometric triangle normal `vec3`, or `vec3(0.0, 1.0, 0.0)` on a miss, invalid slot, or degenerate triangle. |
| `sceneShadow(p,n,toLight,bias)` | `0.0` when `sceneAny(p + n * bias, toLight, vec2(0.0, 0.9999))` hits, else `1.0`. |

See [examples/selena/trace/ao_shadows.sel](../examples/selena/trace/ao_shadows.sel) for a complete primary-ray, shadow, and 4-ray hemisphere ambient-occlusion example using these helpers.

Test `h.z >= 0.0` before converting the slot to `u32`. The original
face ID is `mesh[3u*u32(h.z)].w`. Interpolate a corner attribute
with `(1.0-h.x-h.y)*a + h.x*b + h.y*c`. An exact distance tie
favors the smaller original face ID.

Traversal jumps over missed subtrees without a stack. The triangle
test accepts either winding and includes shared edges. Near cancellation
it treats edge products within four float epsilons of their combined
magnitude as equal. Narrow features and nearly coincident surfaces
can resolve differently from Kuda's double-precision CPU queries.
Use local coordinates when a model is small relative to its distance
from the world origin.

Run the [32-ray comparison](SELENA_BVH.md#run-selena-ray-queries)
to check a GPU against Kuda's CPU reference.
