# Procedural detail from noise fields

A noise field gives every point in space a value and a gradient. Use the value for height or color, and the gradient for the normal. The same field exists in Selena, the shader language of Kuda, and in the Kuda library `std.selena`, so a mesh generator and a shader can agree on one surface.

## First sample

This material draws rough stone. The derivatives of the position tell the field how wide a pixel is, so detail finer than a pixel fades out.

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

`bumpNormal(n, gradient)` tilts a normal by a height gradient. [Use the gradient](#use-the-gradient) explains it.

Save it as `relief.sel` and compile it. [WEB_AND_GFX3D.md](WEB_AND_GFX3D.md#write-shaders) describes the output files.

```sh
kuda selena --check relief.sel
kuda selena --wgsl relief.sel
```

This Kuda program samples the same field at the center of the image:

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let p = selena.Vec3.{ x: 4.5, y: 4.5, z: 2.5 }
    let f = selena.FieldRidged(p, 197, 6, 2.0, 0.5, 0.0)
    println("value {}", f.value)
    println("gradient {} {} {}", f.gradient.x, f.gradient.y, f.gradient.z)
    return 0
}
```

```text
value 0.624410
gradient -1.800215 1.316774 -2.075997
```

## The calls

| Selena | Kuda | Values |
|---|---|---|
| `fieldNoise(p, seed)` | `selena.FieldNoise(p, seed)` | A signed sample from -1 to 1 |
| `fieldFractal(p, seed, octaves, lacunarity, gain, footprint)` | `selena.FieldFractal(...)` | A weighted sum from -1 to 1 |
| `fieldRidged(p, seed, octaves, lacunarity, gain, footprint)` | `selena.FieldRidged(...)` | Rounded ridges from 0 to 1. They are highest where a layer crosses zero. |
| `fieldCurl(p, seed, octaves, lacunarity, gain, footprint)` | `selena.FieldCurl(...)` | A velocity in 3D without divergence, as a `vec3` or `selena.Vec3` |
| `fieldWarp(p, seed, octaves, lacunarity, gain, warpAmp, footprint)` | `selena.FieldWarp(...)` | A `fieldFractal` sample at a position that other noise has moved |
| `fieldVoronoi(p, seed, jitter)` | `selena.FieldVoronoi(p, seed, jitter)` | The offset to the nearest of a set of scattered points, and a number that is zero on the border between two of them |
| `fieldDissolveMask(fieldVal, threshold, edgeWidth)` | `selena.FieldDissolveMask(fieldVal, threshold, edgeWidth)` | How much of a surface remains, and a band at its edge, each from 0 to 1 |

`fieldNoise`, `fieldFractal`, `fieldRidged` and `fieldWarp` return a `vec4` with the gradient in XYZ and the value in W. In Kuda they return `Field.{ gradient, value }`. The gradient is the change of the value per input cell, for a fixed footprint. [Cellular cracks and dissolve masks](#cellular-cracks-and-dissolve-masks) gives the results of the last two functions.

`p` is a `vec3` in Selena and a `selena.Vec3` in Kuda. The seed and the octave count are `u32`. The other parameters are `float` in Selena and `f64` in Kuda.

| Parameter | Meaning |
|---|---|
| Octaves | The number of layers, at most 16. Zero returns a zero field. |
| Lacunarity | The frequency of each layer divided by the frequency of the layer before. The range is 1 to 8. |
| Gain | The amplitude of each layer divided by the amplitude of the layer before. The range is 0 to 1. Zero keeps only the first layer. |
| Footprint | The width of a sample, in cells of the first layer. Zero keeps every layer. |

A value outside a range is set to the nearest limit.

## Choose the footprint

For each layer, the sampler multiplies the footprint by the frequency of the layer. The layer has full strength up to 0.25 cells, fades smoothly, and is gone at 0.5 cells. The sum is still divided by all requested amplitudes, so the other layers do not change when one fades.

- In a fragment shader, use the derivatives of the position, as in the first sample.
- In a compute shader or on the CPU, pass the width yourself.
- For the displacement of a mesh, use the projected distance between neighboring samples.

Ridges that are filtered out completely return zero. Add a base color if a distant surface must stay bright.

## Use the gradient

- For `p = 9*q`, multiply the gradient by 9 to get the derivative with respect to `q`.
- For a general warp, multiply the gradient by the transpose of the warp's Jacobian matrix.
- Apply the displacement amplitude before you make a normal. A normalized gradient has lost the slope.
- For a height `h(p) = amplitude*noise(p*frequency)`, multiply the gradient of the noise by the amplitude and by the frequency.

`bumpNormal(n, gradient)` in Selena, and `selena.BumpNormal(n, gradient)` in Kuda, give the shading normal of a surface in any orientation. The normal `n` must not be zero, and the gradient must be a height gradient in the same coordinates. Only the part of the gradient along the surface changes the result. Keep the geometric normal for visibility and for the origin of rays.

The [studio shader](../examples/selena/transport/path.sel) uses a height of 0.036 mm and 0.68 cycles per mm. Its [GLB exporter](../examples/selena/limits/export.kd) writes the same gradient into the normal image of the model.

## Move points with a field

`fieldCurl` makes a flow, for example for smoke or hair. It takes the curl of three `fieldFractal` fields with their own seeds and with the offsets `(0,0,0)`, `(31.5,-15.75,26.25)` and `(-41.25,17.5,-13.75)`. The curl of a smooth field has no divergence, and the field is smooth across cell borders, so the flow neither collects nor thins out.

`fieldWarp` moves `p` by `warpAmp*vec3(wx.w,wy.w,wz.w)`, where `wx`, `wy` and `wz` are three `fieldFractal` samples with their own seeds. It then samples `fieldFractal` at the new position as `f`. Its gradient is `f.xyz+warpAmp*(f.x*wx.xyz+f.y*wy.xyz+f.z*wz.xyz)`: the exact derivative with respect to `p`, not a difference of two samples. With `warpAmp = 0` the result equals `fieldFractal`.

[curl_warp.sel](../examples/selena/fields/curl_warp.sel) uses both.

## Cellular cracks and dissolve masks

`fieldVoronoi(p, seed, jitter)` puts one point in each cell and looks for the nearest one in the cell of `p` and its 26 neighbors. `jitter` runs from 0 to 1: zero puts every point at the center of its cell, and one lets it lie anywhere in the cell. The result is a `vec4`. XYZ is the offset from `p` to the nearest point. W is the distance to the second nearest point minus the distance to the nearest, so it is zero on the border between two points. In Kuda the result is `VoronoiSample.{ offset, edge }`. The pattern repeats every 65,536 cells, as `fieldNoise` does.

`fieldDissolveMask(fieldVal, threshold, edgeWidth)` returns a `vec2`, or `DissolveMask.{ alpha, edge }` in Kuda. The first number, `alpha`, is how much of the surface remains. The second, `edge`, is a band around the threshold, for example for a glow.

| `fieldVal` | `alpha` | `edge` |
|---|---|---|
| `threshold - edgeWidth` or less | 0 | 0 |
| `threshold` | 1 | 1 |
| `threshold + edgeWidth` or more | 1 | 0 |

Between these values both numbers change smoothly. With an `edgeWidth` of 0.000001 or less, `alpha` jumps from 0 to 1 at the threshold and `edge` is always zero.

[molten_dissolve.sel](../examples/selena/fields/molten_dissolve.sel) uses both.

## How the field stays smooth

The sampler blends seeded planes on two cubic grids. The second grid is half a cell away from the first along each axis.

- The weight at offset `r` is `max(0, 0.5 - dot(r,r))³`. The weight and its first two derivatives are zero at the edge of its range.
- On each grid, only the nearest point and its three face neighbors toward the sample can contribute.
- The value is the weighted sum divided by the total weight. The gradient includes the change of that divisor.
- Each layer has its own seed and offset.
- The ridged field maps each signed value `v` to `(1 + 1/32 - sqrt(v² + (1/32)²))²` before it blends the layers, so the gradient has no jump at the crest.

The Kuda code is in [`fractal.kd`](../stdlib/selena/geometry/fractal.kd) and the Selena code in [`fractal.kd` of the compiler](../kudac/standalone/selena/fractal.kd).

## Check a GPU against the CPU

1. Run the tests that need no GPU, and check [the probe shader](../examples/selena/fields/sample.sel).

   ```sh
   kuda test stdlib/selena/geometry
   kuda test examples/selena/fields/check
   kuda selena --check examples/selena/fields/sample.sel
   ```

2. On your GPU, run one workgroup of the kernel `fields` (32 threads). Bind a writable storage buffer of 512 bytes at group 0, binding 0.
3. Save the buffer as raw bytes in `results.bin` and compare it.

   ```sh
   kuda run examples/selena/fields/check -- results.bin
   ```

The [checker](../examples/selena/fields/check/main.kd) expects 32 records of four little-endian floats. It compares all four channels with the Kuda result, rounded to single precision. The tolerance is `0.00005 * max(1, abs(expected))`. The probes cover grid boundaries, negative inputs, a shift by one period, ridges, footprints at the limit and parameters outside their range.

To write the Kuda result to a file, run `kuda run examples/selena/fields/check -- --emit reference.bin`.

## Limits

- The field repeats every 65,536 cells along each axis. Whole-number lacunarity keeps this period.
- Inputs must be finite. Keep the coordinates near zero, because the shader works in single precision and loses fine detail far away.
- The footprint is one number. It reduces fine detail, but it does not average a pixel exactly, and it does not handle a pixel that is long in one direction.
