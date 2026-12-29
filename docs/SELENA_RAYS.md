# Trace rays in a compute shader

One declaration, `bvh scene(boxes, mesh);`, gives a compute shader two ray queries: `sceneClosest` for picking and bounced rays, and `sceneAny` for shadow rays.

This page is for people who write compute shaders in Selena, the shader language of Kuda. The two buffers come from the tree that [SELENA_BVH.md](SELENA_BVH.md) builds. BVH stands for bounding volume hierarchy, a tree of boxes around triangles.

## First sample

This kernel finds the surface below a point and tests whether a light reaches it.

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

Save it as `pick.sel` and compile it. [WEB_AND_GFX3D.md](WEB_AND_GFX3D.md#write-shaders) describes the output files.

```sh
kuda selena --check pick.sel
kuda selena --wgsl pick.sel
```

Run one workgroup. `result` needs at least 16 bytes. It holds the number of the triangle, the visibility, the distance and a flag for a hit. For the triangle in the first sample of [SELENA_BVH.md](SELENA_BVH.md), the result is `(0,1,2,1)`.

## The calls

For `bvh scene(nodes, triangles);` Selena writes two queries:

| Call | Result |
|---|---|
| `sceneAny(origin, direction, interval)` | A boolean. The search stops at the first hit. |
| `sceneClosest(origin, direction, interval)` | `vec4(u,v,slot,t)` for a hit, `vec4(0,0,-1,interval.y)` for a miss |

`origin` and `direction` are `vec3`. `interval` is a `vec2` with the smallest and the largest `t`. A query tests `origin + direction*t` in that interval, including both ends.

- Inputs are finite, the direction is not zero, and `0 <= interval.x <= interval.y`.
- With a unit direction, `t` is a distance.
- For a ray from a point to a light, use the difference as the direction. The light is then at `t = 1`. The first sample leaves out a small part at both ends, so that the ray does not hit its own surface. Adjust that part to the size of your scene.

Selena also writes helpers that use the same two buffers:

| Call | Result |
|---|---|
| `scenePoint(hit)` | The position of the hit as a `vec3`, from the weights of the corners. `vec3(0.0)` for a miss or a wrong slot. |
| `sceneNormal(hit)` | The unit normal of the triangle as a `vec3`. `vec3(0.0,1.0,0.0)` for a miss, a wrong slot or a triangle without area. |
| `sceneShadow(p, n, toLight, bias)` | `0.0` if `sceneAny(p+n*bias,toLight,vec2(0.0,0.9999))` finds a hit, otherwise `1.0` |
| `sceneAO(p, n, radius, seed)` | Ambient occlusion: the share of four rays that hit nothing within `radius`, from 0 to 1 |
| `sceneReflect(p, n, dir, bias, maxDist)` | The closest hit of the reflected ray, in the form of `sceneClosest` |

- **`sceneAO`** spreads its rays around `n` with a cosine weight. The `u32` value `seed` turns them around `n`, and equal seeds give equal results. The function returns `1.0` if `radius` is zero, negative or NaN, or if `n` has the length zero.
- **`sceneReflect`** makes `n` and `dir` unit vectors and starts at `p+n*max(bias,0.0)`. It returns `vec4(0,0,-1,0)` if `maxDist` is zero, negative or not finite, and `vec4(0,0,-1,maxDist)` if `n` or `dir` has the length zero.

[ao_shadows.sel](../examples/selena/trace/ao_shadows.sel) is a complete shader with a first ray, a shadow and four rays for ambient occlusion.

## Read a hit

1. Test `h.z >= 0.0` before you convert the slot to `u32`.
2. Read the original number of the triangle from `mesh[3u*u32(h.z)].w`.
3. Mix a value `a`, `b`, `c` of the three corners with `(1.0-h.x-h.y)*a + h.x*b + h.y*c`.

If two hits have exactly the same `t`, the triangle with the smaller number wins.

## Bind the geometry

1. Build the tree in Kuda with `BuildBVH`, and pack it with `PackBVHNodes` and `PackBVHTriangles`. The [buffer layout](SELENA_BVH.md#upload-two-storage-buffers) has two `vec4` per node and three per triangle.
2. Declare two different `storage read` arrays of `vec4`. Put `bvh` after them and before any `fn` or kernel. The node array comes first and the triangle array second, whatever their binding numbers are.
3. Bind exactly the packed bytes. The search reads the number of nodes and triangles from the buffer sizes.
4. After a refit, upload both buffers before the next rays. The shader does not need a new compile.

Several trees can share one module. The first word after `bvh` names the functions: `bvh prop(bounds, faces);` gives `propClosest`, `propAny` and the helpers, such as `propPoint`.

Do not use these names for your own declarations:

- the names that `bvh` makes, such as `propClosest`, `propAny`, `propPoint` and `propTrace`
- names that start with `selBvh`
- the array names with `Length` at the end, such as `boxesLength` and `meshLength`

## How a query works

The search skips the part of the tree below a box that the ray misses. It needs no stack.

The triangle test projects each triangle onto the plane across the main axis of the ray, then shears its corners into the space of the ray. It accepts both sides of a triangle, and a shared edge belongs to both triangles. Two edge products that differ by at most four single-precision epsilons of their combined size count as equal.

In WGSL the functions read the storage buffers directly. In Metal, Selena passes the pointers and the sizes through the calls.

## Check a GPU against the CPU

1. Check [the query shader](../examples/selena/trace/queries.sel), run the tests that need no GPU, and write the input files. The folder `ray-input` must not exist.

   ```sh
   kuda selena --check examples/selena/trace/queries.sel
   kuda test examples/selena/trace/check
   kuda run examples/selena/trace/check -- --emit ray-input
   ```

   ```text
   9 nodes, 12 triangles, 32 rays, 23 intersections
   ```

2. On your GPU, run one workgroup of the kernel `query` (64 threads) with these storage buffers in group 0.

   | Binding | Access | Contents |
   |---|---|---|
   | 0 | Read | `ray-input/nodes.bin` |
   | 1 | Read | `ray-input/triangles.bin` |
   | 2 | Read | `ray-input/rays.bin`: two `vec4` per ray, `(origin,tMin)` and `(direction,tMax)` |
   | 3 | Read and write | 1,024 bytes for 32 pairs of results |

3. Save binding 3 as `results.bin` and compare it.

   ```sh
   kuda run examples/selena/trace/check -- results.bin
   ```

Each pair has the closest hit first. The second `vec4` has 1 in X if `sceneAny` found a hit, and zeros in YZW. The [checker](../examples/selena/trace/check/main.kd) computes every result again in Kuda. `ray-input/expected.bin` has the expected results, so that you can compare single values.

## Limits

- The functions for all trees of one module take at most 24 KiB of Selena source together.
- The shader works in single precision, and the Kuda queries in double precision. Very thin triangles, and surfaces that almost touch, can give different results.
- Use local coordinates when a model is small compared to its distance from the origin.
