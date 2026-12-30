# Start the next ray on the correct side of a triangle

A reflected ray can hit the surface that it starts from, because its start
point is rounded. To prevent this, use `trianglePoint`, `triangleError` and
`rayOrigin` together after a
[closest-hit query](SELENA_RAYS.md). The offset depends on the shape,
position and arithmetic precision. A secondary ray can start at
`tMin = 0` without a fixed scene-wide distance cutoff.

This shader traces a primary ray, samples one anisotropic GGX reflection
and reports the second hit. Bind the two [packed BVH arrays](SELENA_BVH.md#upload-two-storage-buffers)
and a writable result buffer of at least 16 bytes. Dispatch one workgroup.

```selena
compute {
    @group(0) @binding(0) storage read nodes: []vec4;
    @group(0) @binding(1) storage read mesh: []vec4;
    @group(0) @binding(2) storage read_write results: []vec4;
    bvh scene(nodes, mesh);

    fn bounce(o: vec3, d: vec3, reach: float, xi: vec2) -> vec4 {
        let span = vec2(0.0,reach)
        let hit = sceneClosest(o,d,span)
        if hit.z < 0.0 { return hit }
        let i = 3u*u32(hit.z)
        let a = mesh[i].xyz
        let b = mesh[i+1u].xyz
        let c = mesh[i+2u].xyz
        let face = triangleNormal(a,b,c)
        let miss = vec4(0.0,0.0,-1.0,reach)
        if dot(face,face) == 0.0 { return miss }
        var n = face
        if dot(n,d) > 0.0 { n = -n }
        let v = worldToLocal(n,-d)
        let s = ggxReflection(v,vec2(0.18,0.32),xi)
        if s.w <= 0.0 { return miss }
        let outgoing = localToWorld(n,s.xyz)
        let p = trianglePoint(a,b,c,hit.xy)
        let error = triangleError(a,b,c,hit.xy)
        let start = rayOrigin(p,face,outgoing,error)
        return sceneClosest(start,outgoing,span)
    }

    @workgroup(1) kernel trace(g: global_invocation_id) {
        if g.x == 0u {
            results[0u] = bounce(vec3(0.25,0.25,2.0),vec3(0.0,0.0,-1.0),10.0,vec2(0.5,0.25));
        }
    }
}
```

The output is the usual `(u, v, slot, t)`. A negative slot indicates
a miss or a rejected reflection. The example uses a fixed sample for
repeatability. Supply two new uniform values in `[0,1)` at each bounce
when sampling a path.

## Keep the point and its error together

- `trianglePoint(a,b,c,uv)` evaluates `a + (u*(b-a) + v*(c-a))`.
  Use the returned hit's XY weights for B and C. Adding A last keeps
  the smaller edge displacements together.
- `triangleNormal(a,b,c)` returns a unit geometric normal in winding
  order. It scales both edges before crossing them. A zero cross
  product gives the zero vector.
- `triangleError(a,b,c,uv)` estimates the absolute position uncertainty
  on each axis. Use the same vertices, weights and coordinate space
  as `trianglePoint`. Include any extra uncertainty from transformations
  or displacement in the error vector passed to `rayOrigin`.
- `rayOrigin(p,normal,outgoing,error)` uses the **geometric** normal.
  It chooses the side facing the outgoing ray, projects the absolute
  error onto that normal and moves the point past the uncertainty.
  An exactly tangent direction chooses the positive side. A zero
  normal leaves the point unchanged.

After displacement, each component with a nonzero normal component
steps one representable value farther out. On devices that flush tiny
numbers to zero, a single subnormal step can disappear. Both Kuda and
Selena therefore skip subnormal outputs and stop at the largest finite
magnitude. Leave enough numerical range for the edge differences and
the displacement.

For a point light at `light`, choose the side with `light-p`. After
moving to `start`, trace along `light-start` so the light remains at
`t = 1`. For an emitter on another triangle, offset that endpoint
toward the first surface too.

## Use one frame in both directions

`worldToLocal(n,d)` expresses a direction in the frame whose +Z follows
the unit normal. `localToWorld(n,d)` reverses the operation. Both
preserve the length of `d` and return it unchanged for a zero normal.
The +Z pole uses the identity frame. The −Z pole keeps X and reverses
Y and Z. The tangent construction divides by `1 + abs(n.z)`, avoiding
a singularity at either pole.

You can use a shading normal for sampling. Keep the face normal for
ray placement. A frame derived from one normal alone can change
orientation across the equator. Supply a continuous mesh tangent when
an anisotropic material must follow a particular texture direction.

## Generate camera rays and dielectric refraction

Selena also has three functions for cameras and for clear materials such as
glass (dielectrics). The compiler writes a function to the output only if your
shader calls it:

- `cameraRay(uv, right, up, forward, tanHalfFov, aspect)` returns a unit
  primary ray for viewport `uv` in `[0, 1]^2` (`vec3(0.0)` when `forward`
  is zero-length). `uv = (0, 0)` is the **top left** corner of the picture, as
  in `screen.uv` of a screen material. The top row looks toward `up` and the
  bottom row away from it. `tanHalfFov` is half the height of the picture at
  distance one, and `aspect` is width divided by height.
- `refractRay(incident, normal, eta)` returns `vec4(dir, valid)`. `eta` is the
  index of refraction on the side that `normal` points into, divided by the
  index on the other side. Total internal reflection or invalid inputs (a zero
  vector, or `eta` that is not above zero) return `vec4(0.0)` (`w == 0.0`).
- `fresnelDielectric(cosThetaI, etaI, etaT)` returns exact unpolarized
  dielectric Fresnel reflectance in `[0, 1]`. Negative `cosThetaI`
  automatically swaps `etaI` and `etaT`, and total internal reflection
  returns `1.0`. Equal indices return `0.0` at every angle. An index that is
  not above zero returns `1.0`.

Pass viewport coordinates to `cameraRay`: `screen.uv` in a screen material, or
`(vec2(pixel) + 0.5) / size` in a compute shader that counts rows from the top.
`geo.uv` of a mesh material holds the texture coordinates of the mesh and
gives a wrong picture.

### Go into glass and out again

`refractRay` and `fresnelDielectric` take the same normal and the same indices
on both sides of a surface:

```selena
material Pane kind screen {
    surface(screen) -> color {
        let d = cameraRay(screen.uv,vec3(1.0,0.0,0.0),vec3(0.0,1.0,0.0),vec3(0.0,0.0,-1.0),0.5,1.6)
        let n = vec3(0.0,0.0,1.0)
        let eta = 1.0/1.5
        let inside = refractRay(d,n,eta)
        let outside = refractRay(inside.xyz,n,eta)
        let mirror = fresnelDielectric(-dot(n,d),1.0,1.5)
        return (1.0-mirror)*(outside.xyz*0.5+vec3(0.5))
    }
}
```

The first ray comes against the normal and enters the glass. The second ray
travels along the normal, so it leaves: `refractRay` turns the normal around and
uses `1/eta`, as `fresnelDielectric` does for a negative cosine. Here `outside`
is `d` again. The `refract` function of GLSL, WGSL and Metal turns such a ray
back instead. If you turn the normal around yourself, also pass `1/eta`.

See [`examples/selena/trace/refraction.sel`](../examples/selena/trace/refraction.sel)
for a glass ball. The shader functions do not test for infinity or NaN. The
matching CPU reference functions reject such an index. They are, in
`std.selena`, `CameraRay`, `RefractRay` (returning `RefractSample`),
and `FresnelDielectric`.

## Compare with Kuda

The nine [`std.selena` functions](../stdlib/selena/geometry/rayframe.kd)
use double precision. Pass the two weights as `[2]f64`. For a CPU
hit, use `[hit.weights.y, hit.weights.z]`.

```kd
pkg main

import std.selena

func main() -> i32 {
    let a = selena.Vec3.{  }
    let b = selena.Vec3.{ x: 1 }
    let c = selena.Vec3.{ y: 1 }
    let up = selena.Vec3.{ z: 1 }
    let uv = [0.25, 0.25]
    let p = selena.TrianglePoint(a, b, c, uv)
    let n = selena.TriangleNormal(a, b, c)
    let error = selena.TriangleError(a, b, c, uv)
    let d = selena.LocalToWorld(n, selena.WorldToLocal(n, up))
    let start = selena.RayOrigin(p, n, d, error)
    if start.z <= 0.0 || selena.RayTriangle(start, d, a, b, c).valid {
        return 1
    }
    return 0
}
```

Each implementation uses its own machine epsilon `e`, the spacing
above one. The error model allows `e*abs(a)` for adding the base,
`3*e` times the absolute weighted edge terms for interpolation and
`2*e` times the largest edge component on every axis for intersection
rounding. That last term covers even an axis-aligned face through zero.
Offsets differ in single and double precision. Very thin gaps, nearly
degenerate faces and additional transform errors still require care.

Run `kuda test stdlib/selena/geometry` from the Kuda checkout. The
[frame tests](../stdlib/selena/geometry/rayframe_test.kd) cover
grazing launches, translated planes, both poles and changes in scale.
