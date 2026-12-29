# Shape procedural materials with values and gradients

Sample the same 3D field in a Kuda mesh generator and a Selena shader.
The value controls displacement or pigment. The gradient controls the
normal without three more samples.

```kd
import std.selena

func height(p: selena.Vec3, sampleWidth: f64) -> selena.Field {
    return selena.FieldRidged(p, 197, 6, 2.0, 0.5, sampleWidth)
}
```

The [Kuda sampler](../stdlib/selena/geometry/fractal.kd) returns
`Field.{ gradient, value }`. Its [Selena counterpart](../kudac/standalone/selena/fractal.kd)
returns a `vec4` with XYZ gradient and W value. The gradient gives the
change per input cell, with the sample width held fixed.

```selena
material Relief kind screen {
    surface(screen) -> color {
        let p = vec3(9.0*screen.uv,2.5)
        let width = max(length(dpdx(p)),length(dpdy(p)))
        let f = fieldRidged(p,197u,6u,2.0,0.5,width)
        let n = bumpNormal(vec3(0.0,0.0,1.0),0.08*f.xyz)
        let light = normalize(vec3(-0.5,0.75,0.35))
        let stone = mix(vec3(0.025,0.042,0.063),vec3(0.73,0.69,0.56),f.w)
        return stone*(0.13+0.87*max(dot(n,light),0.0))
    }
}
```

Use `bumpNormal(n, gradient)` or `selena.BumpNormal(n, gradient)` for a
surface at any orientation. Supply a nonzero normal and a height gradient
in the same coordinate space. Only the part along the tangent plane changes
shading. Keep the geometric normal for visibility and ray origins.

For height `h(p) = amplitude * noise(p * frequency)`, multiply the noise
gradient by both amplitude and frequency. The [studio](../examples/selena/transport/path.sel)
uses a 0.036 mm height scale and 0.68 cycles per mm. Its
[GLB baker](../examples/selena/limits/export.kd) projects the same gradient
into the exported tangent frame.

## Choose a signal

| Selena | Kuda | Values |
|---|---|---|
| `fieldNoise(p, seed)` | `selena.FieldNoise(p, seed)` | A signed sample inside [−1, 1] |
| `fieldFractal(p, seed, octaves, lacunarity, gain, footprint)` | `selena.FieldFractal(…)` | A weighted sum inside [−1, 1] |
| `fieldRidged(p, seed, octaves, lacunarity, gain, footprint)` | `selena.FieldRidged(…)` | Rounded ridges in [0, 1], strongest near each layer's zero crossings |
| `fieldCurl(p, seed, octaves, lacunarity, gain, footprint)` | `selena.FieldCurl(…)` | Divergence-free 3D curl velocity (`vec3` / `Vec3`) from three seeded `fieldFractal` gradients |
| `fieldWarp(p, seed, octaves, lacunarity, gain, warpAmp, footprint)` | `selena.FieldWarp(…)` | Domain-warped fBM value (`w`) with exact Jacobian-transposed gradient (`xyz`) |

Supply a `vec3` in Selena or `selena.Vec3` in Kuda. The seed and octave
count are `u32`. Other parameters are `float` in Selena and `f64` in Kuda.
Use finite inputs. Keep coordinates near the local origin so that
single-precision shader arithmetic preserves the finest requested detail.

- **Octaves** selects up to 16 layers. Zero returns a zero field.
- **Lacunarity** multiplies the frequency of each successive layer. The
  sampler clamps it to [1, 8].
- **Gain** multiplies the amplitude. It is clamped to [0, 1]. Set it to
  zero for just the first layer.
- **Footprint** measures sample width in the base layer's cells. Zero
  retains every requested layer. For each layer the sampler multiplies
  the absolute width by its frequency and smoothly fades it from full
  strength at 0.25 cells to zero at 0.5 cells. The normalization includes
  all requested amplitudes so fading one layer leaves the others stable.
  Fully filtered ridges also return zero. Add a separate material base tone
  if a distant surface should retain brightness.

Use the fragment derivatives of the sampled position to estimate a
pixel's footprint. In compute or on the CPU, pass the width yourself.
For mesh displacement, try the projected spacing between adjacent
samples. This octave window reduces high-frequency detail. It cannot
integrate a pixel exactly or account for anisotropy in a single width.

For `p = 9*q`, multiply the returned gradient by 9 to differentiate
with respect to `q`. For a general warp, multiply it by the transpose
of the warp's Jacobian. Apply the displacement amplitude before forming
a normal. A normalized gradient loses the slope.

## How the sample stays smooth

The sampler blends seeded planes on two cubic grids staggered by half a
cell along each axis. The weight at offset `r` is
`max(0, 0.5 - dot(r,r))³`. On each grid only the nearest point and its
three face neighbors toward the sample can contribute. The value divides
the weighted sum by the total weight. The derivative includes the change
in that denominator. Both the weight and its first two derivatives
vanish at the support boundary.

The base pattern repeats every 65,536 cells along each axis. Integer
lacunarity preserves this period. Each added layer changes the seed and
offset. The ridged sampler maps each signed value `v` to
`(1 + 1/32 - sqrt(v² + (1/32)²))²` before blending, keeping the derivative
continuous at the crest.

`fieldCurl` / `FieldCurl` evaluates three independently seeded and
dyadic-offset `fieldFractal` potentials (`(0, 0, 0)`, `(31.5, -15.75, 26.25)`,
`(-41.25, 17.5, -13.75)`) and returns `∇ × F`, which is identically
divergence-free because the underlying radial weight is C² smooth across
cell boundaries. `fieldWarp` / `FieldWarp` displaces `p` by
`warpAmp * vec3(wx, wy, wz)` using three seeded potentials, evaluates
`fieldFractal` at the warped point `q`, and applies the exact chain rule
`f.xyz + warpAmp * (f.x * wx.xyz + f.y * wy.xyz + f.z * wz.xyz)` so the
returned gradient matches `q(p)` without finite differences. Passing
`warpAmp = 0` reduces identically to `fieldFractal`.

## Compare CPU and GPU results

```sh
kuda test stdlib/selena/geometry
kuda test examples/selena/fields/check
kuda check examples/selena/fields/sample.sel
kuda run examples/selena/fields/check -- --emit reference.bin
```

Run [the probe shader](../examples/selena/fields/sample.sel) with one
32-thread workgroup named `fields`. Bind a 512-byte writable storage buffer
at group 0, binding 0. Save its raw bytes, then run the comparison.

```sh
kuda run examples/selena/fields/check -- results.bin
```

The [checker](../examples/selena/fields/check/main.kd) expects 32
little-endian float4 records. It compares all four channels against the
double-precision sampler rounded to single precision, with an absolute
tolerance of `0.00005 * max(1, abs(expected))`. The probe covers lattice
boundaries, signed inputs, a period shift, smooth ridges, cutoff widths
and clamped controls.
