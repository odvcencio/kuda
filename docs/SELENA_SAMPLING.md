# Sample a path in Kuda and Selena

A path tracer makes many random choices for each path of light. `sample1D`
and `sample2D` give evenly spread numbers for these choices, and the same
arguments always give the same numbers.

Use the same pixel ID and sample index throughout a path. Give each
decision its own dimension. This screen shader shows 256 pixel streams
across the image and 256 successive cosine-weighted directions down it.

```selena
material Directions kind screen {
    render { blend opaque depth off }
    output rgba: vec4
    surface(screen) -> Fragment {
        let pixel = u32(screen.uv.x*256.0)
        let index = u32(screen.uv.y*256.0)
        let xi = sample2D(pixel,index,6u)
        let ray = cosineHemisphere(xi)
        return Fragment(vec4(vec3(0.5)+0.5*ray.xyz,1.0))
    }
}
```

## Assign dimensions

For a camera, a convenient pixel ID is `x + width*y`. Start the sample
index at zero and increase it once for every path through that pixel.
Each call depends only on its arguments. A skipped branch leaves all
later sample positions unchanged.

| Selena function | Result |
| --- | --- |
| `sample1D(pixel,index,d)` | One scalar strictly between zero and one. All three arguments are `u32`. |
| `sample2D(pixel,index,d)` | A `vec2` containing the scalar coordinates for `d` and `d+1u`. Start at an even dimension for 2D stratification. |
| `cosineHemisphere(xi)` | A local +Z unit direction in `xyz` and its solid-angle density in `w`. |
| `uniformDisk(xi)` | Concentric area-preserving unit disk point `(x, y)` in `vec2`. |
| `uniformSphere(xi)` | Uniform unit sphere direction in `xyz` and its constant probability density (PDF) `1/(4*pi)` in `w`. |
| `uniformCone(cosThetaMax,xi)` | Uniform local +Z cone direction in `xyz` and solid-angle PDF in `w` (`0.0` at `cosThetaMax == 1.0`). |
| `powerHeuristic(a,b)` | The multiple importance sampling weight for the first strategy. |

You can organize a six-bounce tracer with the following allocation.
At each bounce compute `d = 4u+8u*bounce`, starting with bounce zero.

| Dimension | Draw |
| --- | --- |
| 0 and 1 | Camera jitter |
| 2 and 3 | Lens position |
| `d` and `d+1` | Point on a light |
| `d+2` and `d+3` | [GGX reflection](SELENA_GGX.md) or diffuse direction |
| `d+4` | Material or lobe selection |
| `d+5` | Russian roulette |
| `d+6` and `d+7` | [Medium free flight](SELENA_VOLUME.md) |

Reserve extra pairs when you need additional decisions. For example,
a [fiber bounce](SELENA_FIBERS.md) takes four variates. Never reuse the
same pair for both choosing a light and sampling a direction.

## Sample the sun or another narrow cone

`uniformCone` takes the cosine of the half angle. The half angle of the sun is
about 0.27 degrees or 0.0047 radians, and its cosine is `0.99998896`:

```selena
material SunRays kind screen {
    surface(screen) -> color {
        let xi = sample2D(u32(screen.uv.x*256.0),u32(screen.uv.y*256.0),4u)
        let ray = uniformCone(0.99998896,xi)
        return vec3(ray.xy*100.0+vec2(0.5),ray.z)
    }
}
```

The function works with `1 - cos` inside, so the directions fill the cone
evenly. Only the argument is rounded: next to one, a 32-bit float has steps of
`6e-8`, so the solid angle of the sun is right to about 0.3%. The cosine of a
half angle below 0.014 degrees rounds to one, and the result is then the axis
with the PDF `0.0`.

## Use the PDF in a path weight

`cosineHemisphere` maps the unit square to a disk with the
[concentric mapping](https://pbr-book.org/4ed/Sampling_Algorithms/Sampling_Multidimensional_Functions)
and projects it onto the upper hemisphere. Its PDF is `z/π` per
steradian. Transform its direction to world space with an orthonormal
surface frame. For a matte (Lambertian) surface, the reflection function
(BRDF) times the incident cosine divided by this PDF is the diffuse albedo.

When two strategies sample the same contribution, evaluate both PDFs
at the chosen direction in the same measure. Include each strategy's
sample count. For a draw from the material with density `pMaterial`
use

```selena
let weight = powerHeuristic(nMaterial*pMaterial,nLight*pLight)
```

Swap the arguments for a light draw. The [power heuristic](https://pbr-book.org/4ed/Monte_Carlo_Integration/Improving_Efficiency)
uses exponent two. It divides the smaller input by the larger before
squaring to handle extreme densities. Supply finite, nonnegative
values. A zero first argument returns zero, including when both are zero.

## Understand the sequence

Each even and odd dimension pair uses a 2D Sobol net. The implementation
shuffles the sample index separately for each pixel and pair, then
scrambles each coordinate with a nested binary permutation following
[Burley's approach](https://jcgt.org/published/0009/04/01/). It uses
wrapping 32-bit arithmetic and bit reversal with no sample tables.

Take the first `2^k` points of a pair and any grid of `2^k` cells whose two
sides are powers of two. Each cell then holds one point. For example,
64 points occupy all cells in a 4 by 16 grid and
in an 8 by 8 grid. The guarantee applies through 23 bits per coordinate.
An odd start crosses two separately shuffled pairs and loses the joint
grid guarantee. The conversion returns the midpoint of a 23-bit interval,
so both endpoints are excluded and every value fits exactly in a 32-bit float.

## Verify the CPU and GPU

With `import std.selena`, call `selena.Sample1D`, `selena.Sample2D`,
`selena.CosineHemisphere`, `selena.UniformDisk`, `selena.UniformSphere`,
`selena.UniformCone` and `selena.PowerHeuristic`. The Kuda reference
uses `f64` and `[2]f64` for scalar and paired results. The hemisphere,
sphere and cone samples share `HemisphereSample` (`direction` and `pdf`).

See also [`examples/selena/sampling/area_lights.sel`](../examples/selena/sampling/area_lights.sel).

```sh
kuda test stdlib/selena/geometry
kuda test examples/selena/sampling/check
kuda selena --check examples/selena/sampling/sample.sel
kuda selena --wgsl examples/selena/sampling/sample.sel
kuda selena --metal examples/selena/sampling/sample.sel
```

Render the [sampling probes](../examples/selena/sampling/sample.sel)
to a 256 by 256 linear RGBA8 target with opaque writes. Preserve alpha
and save the raw bytes without display conversion or row padding.
Run `kuda run examples/selena/sampling/check -- first.rgba` to compare
all 16 sample coordinates, as 32-bit floats, bit for bit. The 16 cosine and
weight probes allow one encoded step for arithmetic differences.
