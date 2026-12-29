# Light hair, fur and thread

`fiberScatter` computes how a thin transparent fiber scatters light. Use it in Selena, the shader language of Kuda, to shade hair, fur or thread. The same functions are in the Kuda library `std.selena`, so you can test a renderer without a GPU.

## First sample

This material shows one strand. Each column is a position across the strand. Each row is another height of the light, so you can see how the highlights spread.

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

Save it as `strand.sel` and compile it. [WEB_AND_GFX3D.md](WEB_AND_GFX3D.md#write-shaders) describes the output files.

```sh
kuda selena --check strand.sel
kuda selena --wgsl strand.sel
```

## The calls

| Selena | Result |
|---|---|
| `fiberScatter(t, v, l, sigmaA, optics, h)` | Scattered light per steradian, linear RGB |
| `fiberLobe(t, v, l, sigmaA, optics, h, order)` | The part of that light from one path |
| `sampleFiber(t, v, xi, sigmaA, optics, h)` | A random direction in `xyz` and its probability density in `w` |
| `fiberPdf(t, v, l, sigmaA, optics, h)` | The probability density of a direction that you chose another way |

- `t` is the tangent of the strand from root to tip, `v` is the direction to the camera, and `l` is the direction to the light. All three are finite unit vectors in the same coordinate system.
- Multiply the result by the incoming light and its visibility. It already includes the cosine of the light angle. A second cosine would darken light at a low angle and remove light that comes through from behind.

| Input | Meaning |
|---|---|
| `h` | Position across a ribbon that faces the camera, from -1 to 1. Zero is the center. Positive values lie along `cross(v,t)`. |
| `sigmaA` | RGB absorption per fiber radius. Negative values count as zero. More absorption darkens light that passes through. |
| `optics.x` | Relative index of refraction, 1.0001 to 3. Start with 1.55 for hair. |
| `optics.y` | Roughness along the strand, 0.02 to 1. A higher value makes highlights longer. |
| `optics.z` | Roughness around the strand, 0.02 to 1. A higher value spreads highlights around it. |
| `optics.w` | Tilt of the surface scales in radians, with a sign. 0.035 is about two degrees. |

A value outside a range is set to the nearest limit.

To choose a color, start from the light that one crossing lets through at the center. That fraction is `exp(-2.0*sigmaA)`, before losses at the surface. For a wanted linear RGB fraction `tr` above 0 and at most 1, use `sigmaA = -0.5*log(tr)`.

## Look at one light path

The four paths add up to `fiberScatter`. Each path includes its reflection at the surface (Fresnel) and its absorption.

| Order | Path | What it shows |
|---|---|---|
| `0i` | R | Reflection from the surface. The pigment does not change it. |
| `1i` | TT | Light through the fiber, visible when the light is behind it |
| `2i` | TRT | One reflection inside, so the light crosses the pigment twice |
| `3i` | Longer paths | All other paths together, spread evenly around the strand |

Any other order returns black. For a stronger colored glint, add a fraction of the TRT path. This is an artistic change and can add energy.

## Sample a bounce

Pass four independent random numbers from 0 to 1 as `xi`. The sampler chooses a path by its share of the RGB light, then an angle along and around the strand. The density in `w` covers all paths, not only the chosen one.

```selena
// Part of a surface or kernel function. The inputs are the ones above.
let s = sampleFiber(t,v,xi,sigmaA,optics,h)
if s.w > 0.0 {
    let weight = fiberScatter(t,v,s.xyz,sigmaA,optics,h)/s.w
    // Multiply the incoming radiance along s.xyz by weight.
}
```

The density and the color are separate. A direction with little color can still have a density above zero.

## Use the functions in Kuda

`import std.selena` gives `FiberScatter`, `FiberLobe`, `FiberPdf` and `SampleFiber` ([source](../stdlib/selena/geometry/fiber.kd)). The arguments have the same order as in the shader.

| Shader type | Kuda type |
|---|---|
| `vec3` directions and absorption | `selena.Vec3` |
| `optics` and `xi` | `[4]f64` |
| `h` | `f64` |
| `order` | `i32` |
| Result of the sampler | A struct with `direction` and `pdf` |

## Check a GPU against the CPU

1. Run the tests that need no GPU, and compile [the probe shader](../examples/selena/fibers/sample.sel).

   ```sh
   kuda test stdlib/selena/geometry
   kuda test examples/selena/fibers/check
   kuda selena --check examples/selena/fibers/sample.sel
   kuda selena --wgsl examples/selena/fibers/sample.sel
   kuda selena --metal examples/selena/fibers/sample.sel
   ```

2. On your GPU, draw a 256 by 256 image in linear RGBA with 8 bits per channel. Turn blending off and keep the alpha channel.
3. Save the raw bytes as `first.rgba`, without gamma, a display transform or padding, and compare the image.

   ```sh
   kuda run examples/selena/fibers/check -- first.rgba
   ```

The shader has eight cases, among them clear and pigmented fibers, a hit at the edge and a view along the tangent. Each case has four stripes that are eight pixels wide:

1. The total light and the density.
2. The four paths.
3. The sampled direction and its density.
4. The error of two sums: the paths against the total, and the density of the sampler against `fiberPdf`. One unit of error is 4,096 steps.

The checker allows a difference of one step per channel.

## Limits

- The model is one round fiber with an even, absorbing core.
- Light between different strands needs its own visibility and bounce calculation.

The model follows [Chiang et al. on hair and fur](https://media.disneyanimation.com/uploads/production/publication_asset/152/asset/eurographics2016Fur_Smaller.pdf) and the [chapter on hair in Physically Based Rendering](https://pbr-book.org/4ed/Reflection_Models/Scattering_from_Hair).
