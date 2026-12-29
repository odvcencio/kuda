# Shade a strand in Selena

Use `fiberScatter` to light hair or fur. This screen material shows one
cylindrical strand. Each column moves across its width. Each row changes
the elevation of the light so you can see how the highlights spread.

```selena
material Strand kind screen {
    render { blend opaque depth off }
    output rgba: vec4
    surface(screen) -> Fragment {
        let t = vec3(0.0,1.0,0.0)
        let v = vec3(0.0,0.0,1.0)
        let l = normalize(vec3(-0.6,screen.uv.y-0.5,1.0))
        let h = 2.0*screen.uv.x-1.0
        let sigmaA = vec3(0.24,0.64,1.3)
        let optics = vec4(1.55,0.27,0.34,0.035)
        let c = fiberScatter(t,v,l,sigmaA,optics,h)
        return Fragment(vec4(4.0*c,1.0))
    }
}
```

For a mesh, use the root-to-tip tangent `t`, the direction to the camera
`v` and the direction to the light `l`. Supply finite unit vectors in a
common coordinate system. The result is linear RGB scattering per
steradian with the projected cosine included. Multiply it by incident
lighting and visibility. A second surface cosine would darken grazing
light and discard transmission from behind.

## Control the fiber

| Input | Meaning |
| --- | --- |
| `h` | Signed offset across a camera-facing ribbon, clamped to −1 through 1. Zero crosses the center. Positive points along `cross(v,t)`. |
| `sigmaA` | RGB absorption per fiber radius. Negative channels clamp to zero. Higher absorption darkens that channel after transmission. |
| `optics.x` | Relative index of refraction, clamped to 1.0001 through 3. Start at 1.55 for hair. |
| `optics.y` | Longitudinal roughness. Raising it broadens highlights along the strand. |
| `optics.z` | Azimuthal roughness. Raising it spreads highlights around the strand. |
| `optics.w` | Signed cuticle tilt in radians. A tilt of 0.035 is about two degrees. |

Both roughness inputs clamp to 0.02 through 1. At normal incidence
through the center, one crossing transmits `exp(-2.0*sigmaA)` before
interface losses. To specify this transmittance directly, choose a
positive linear RGB value `tr` at most one and use `-0.5*log(tr)`.

## Isolate the light paths

`fiberLobe(t,v,l,sigmaA,optics,h,order)` returns one RGB contribution.
The four contributions sum to `fiberScatter(t,v,l,sigmaA,optics,h)`.
Each path includes its Fresnel weight and absorption.

| Order | Path | What it shows |
| --- | --- | --- |
| `0i` | R | Reflection from the outer cuticle, independent of the pigment. |
| `1i` | TT | Transmission through the interior, visible in backlighting. |
| `2i` | TRT | One internal reflection, with two pigment crossings. |
| `3i` | Higher orders | All longer paths summed with a uniform azimuth. |

Other integer orders return black. For a stronger colored glint, add a
fraction of the TRT contribution. This artistic adjustment can increase
the total reflected energy.

## Sample a bounce

Pass four independent uniform variates as `xi: vec4`. The sampler selects a
path according to its total RGB attenuation, then samples elevation and
azimuth. Its `xyz` is the unit direction to trace. Its `w` is the full
mixture density per steradian, including the other paths.

```selena
let s = sampleFiber(t,v,xi,sigmaA,optics,h)
if s.w > 0.0 {
    let weight = fiberScatter(t,v,s.xyz,sigmaA,optics,h)/s.w
    // Multiply the incoming radiance along s.xyz by weight.
}
```

Use `fiberPdf(t,v,l,sigmaA,optics,h)` when another sampler selected the
light direction. The density and color are separate. In particular, a
direction with weak transmitted color can still have nonzero density.

This model treats one circular fiber with a homogeneous absorbing core.
Lighting between different strands requires separate visibility and
bounce calculations. The model follows [Chiang et al. on hair and
fur](https://media.disneyanimation.com/uploads/production/publication_asset/152/asset/eurographics2016Fur_Smaller.pdf)
and the [hair scattering chapter of Physically Based Rendering](https://pbr-book.org/4ed/Reflection_Models/Scattering_from_Hair).

## Check a renderer

The [standalone shader](../examples/selena/fibers/sample.sel) evaluates
eight cases, including clear and pigmented fibers, an edge hit and a view
parallel to the tangent. To compile it from the checkout, run

```sh
kuda selena --check examples/selena/fibers/sample.sel
kuda selena --wgsl examples/selena/fibers/sample.sel
kuda selena --metal examples/selena/fibers/sample.sel
```

Render a 256 by 256 image into linear RGBA8 with opaque writes. Preserve
alpha and save the raw bytes without gamma correction, a display transform
or row padding. Compare the image with the double-precision Kuda reference
using

```sh
kuda run examples/selena/fibers/check -- first.rgba
```

Each case uses four eight-pixel stripes for the total scattering and PDF,
the four path strengths, the sampled direction and PDF, and the residuals
of the lobe sum and PDF identities. The checker allows one encoded byte
step per channel. The residual stripe uses 4096 steps per unit of error.

The [CPU functions](../stdlib/selena/geometry/fiber.kd) are available
through `import std.selena` as `FiberScatter`, `FiberLobe`, `FiberPdf` and
`SampleFiber`. The arguments follow shader order. Use `selena.Vec3` for
vectors and absorption, `[4]f64` for optics and random samples, `f64` for
the offset and `i32` for the order. The sampled result has `direction`
and `pdf` fields.

Run the integration, sampling and checker tests without a GPU.

```sh
kuda test stdlib/selena/geometry
kuda test examples/selena/fibers/check
```
