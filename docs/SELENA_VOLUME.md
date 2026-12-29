# Light fog and smoke

`volumeComposite` puts fog or smoke in front of a surface. Use it in Selena, the shader language of Kuda. The other functions on this page handle media that change along the ray, and media that scatter light at random points. The same functions are in the Kuda library `std.selena`.

## First sample

This material shows a round dome in fog. The dome hides the fog behind it, so the center is clearer than the background.

```selena
material Mist kind screen {
    render { blend opaque depth off }
    output rgba: vec4
    surface(screen) -> Fragment {
        let q = screen.uv*2.0-vec2(1.0)
        let r2 = dot(q,q)
        var depth = 8.0
        var color = vec3(0.07,0.09,0.12)
        if r2 < 0.36 {
            depth = 1.6-sqrt(0.36-r2)
            color = vec3(0.84,0.31,0.12)
        }
        let sigmaS = vec3(0.25,0.35,0.47)
        let sigmaT = volumeExtinction(vec3(0.03),sigmaS,1.0)
        let source = sigmaS*phaseHG(0.75,0.42)*4.0
        let rgb = volumeComposite(color,sigmaT,source,5.0,depth)
        return Fragment(vec4(rgb,1.0))
    }
}
```

Save it as `mist.sel` and compile it. [WEB_AND_GFX3D.md](WEB_AND_GFX3D.md#write-shaders) describes the output files.

```sh
kuda selena --check mist.sel
kuda selena --wgsl mist.sel
```

## The calls

| Selena | Result |
|---|---|
| `volumeExtinction(absorption, scattering, density)` | RGB extinction `sigmaT`. Negative coefficients and densities count as zero. |
| `volumeTransmittance(sigmaT, d)` | The fraction of the background that reaches the eye, `exp(-sigmaT*d)` |
| `volumeSource(sigmaT, source, d)` | The light from a constant source over the distance `d`, with attenuation |
| `volumeComposite(color, sigmaT, source, mediumDepth, surfaceDepth)` | The light from the source plus the attenuated background, up to the nearer of the two depths |
| `sampleFreeFlight(sigmaT, limit, xi)` | A random distance to the next collision |
| `phaseHG(cosTheta, g)` | The share of the light, per steradian, that turns by an angle |
| `sampleHG(forward, g, xi)` | A random direction after a collision |
| `volumeRatio(sigmaT, majorant)` | The weight of one step of ratio tracking |
| `equiangular(light, direction, reach, xi)` | A random distance along the ray, more often near a point light |
| `volumeHeightOpticalDepth(y0, dy, dist, density, falloff)` | The optical depth of fog that gets thinner with height |
| `volumeGodRay(origin, dir, lightPos, lightColor, sigmaS, sigmaT, g, maxDist, steps)` | The light that fog scatters toward the eye from one point light, summed in 1 to 32 steps |

## Set the units

- All colors are linear RGB.
- Absorption and scattering are per unit of distance. At 0.3 per meter, a path of 2 meters has an optical depth of 0.6.
- Measure both depths along the ray in the same unit. Convert a depth buffer to distance along the ray first.
- `source` is the light added per unit of distance: emission plus the light that scatters into the ray. For a direct light, multiply the incoming light by the scattering coefficient, the phase function and the visibility. Include the attenuation on the way from the light.
- With zero extinction, a source adds exactly `source*d`. For an optical depth below 0.05 the shader uses a series, because the direct formula loses precision there.

## Step through a medium that changes

Sample the density and the light in each cell. Go from the eye to the first surface, and shorten the last step to the distance that is left. Start with `radiance` at zero and `throughput` at one.

```selena
// Part of a loop over cells, nearest first.
let sigmaT = volumeExtinction(absorption,scattering,density)
radiance = radiance+throughput*volumeSource(sigmaT,source,stepLength)
throughput = throughput*volumeTransmittance(sigmaT,stepLength)
```

After the last cell, add `throughput*surfaceColor`.

In Kuda, start with `var ray = selena.VolumeStart()` and call `selena.VolumeStep(&mut ray, sigmaT, source, stepLength)` for each cell. It returns `false` and leaves the state unchanged for a negative length, an input that is not finite, or an overflow. Read `ray.radiance` and `ray.transmittance` after the last step.

## Sample a collision

`sampleFreeFlight` takes two independent random numbers from 0 up to, but not including, 1. The first one chooses an RGB channel, each with the same chance. The second one samples the exponential distance of that channel. The result is a `vec3`: the distance, a probability and a flag.

| Flag | Meaning of `y` | RGB weight of the path |
|---|---|---|
| `z == 1.0` | Probability density of a collision, per unit of distance | `T*sigmaS/y` for scattering |
| `z == 0.0` | Probability that the ray reaches the end without a collision | `T/y` for the light that passes |

`T` is `volumeTransmittance(sigmaT,x)`. If `y` is zero, drop the sample before you divide. The probability covers all three channels, also when one channel is transparent. See [Sampling Volume Scattering](https://www.pbr-book.org/3ed-2018/Light_Transport_II_Volume_Rendering/Sampling_Volume_Scattering.html).

## Choose a scattering direction

`phaseHG(cosTheta,g)` is the [Henyey-Greenstein phase function](https://pbr-book.org/4ed/Volume_Scattering/Phase_Functions) per steradian. The angle is between the direction of travel before the collision and the direction after it.

A positive `g` favors going on forward, and a negative `g` favors turning back. `g` is limited to -0.999 to 0.999. For `g = 0`, every direction has the density `1/(4π)`.

`sampleHG(forward,g,xi)` takes the direction of travel and two new random numbers. It returns a unit direction in `xyz` and its density in `w`. A direction of zero gives a zero vector.

## Sample fog near a light

`equiangular(light,direction,reach,xi)` estimates single scattering along a ray from the eye. It takes more samples near a point light, because the light changes quickly there: it falls with the square of the distance.

| Argument | Value |
|---|---|
| `light` | The position of the light **relative to the origin of the ray** |
| `direction` | A unit vector from the eye |
| `reach` | The distance to the surface or to the end of the fog, whichever is nearer |
| `xi` | One random number from 0 to 1 |

The result is a `vec2`: the distance and the probability density per unit of distance. In Kuda, `selena.Equiangular` returns a `[2]f64` in the same order.

This fragment adds the scattered light of a point light with the radiant intensity `intensity`. Both paths must lie in the same fog with constant density. Set `visibility` with a shadow ray from the sampled point to the light.

```selena
let light = lightPosition-origin
let p = equiangular(light,direction,reach,xi)
let toLight = light-direction*p.x
let r2 = dot(toLight,toLight)
if p.y > 0.0 && r2 > 0.0 {
    let r = sqrt(r2)
    let phase = phaseHG(dot(direction,toLight/r),g)
    let tr = volumeTransmittance(sigmaT,p.x+r)
    radiance = radiance+tr*sigmaS*intensity*(visibility*phase/(r2*p.y))
}
```

- The sample always lies on the segment. Divide by its density once. There is no probability of an escape and no extra factor for the length.
- For a light with an area, also use the sampling density and the cosine of the emitter.
- The result is zero if `reach` is zero, negative or not finite.
- The sampler takes a uniform distance with the density `1/reach` in two cases: the light is very close to the line of the ray, or the segment is very short. Both limits are `1e-5` times the largest of `reach` and the absolute coordinates of the light. This avoids a loss of precision near the ray and for distant lights.
- If the ray can pass through the light itself, use a light with an area. For an ideal point light the integral on that ray has no finite value.

## Add height fog and light shafts

`volumeHeightOpticalDepth(y0,dy,dist,density,falloff)` is for fog with the density `density*exp(-falloff*y)` at the height `y`. The ray starts at the height `y0`, rises by `dy` per unit of distance and ends at `dist`. The function computes the integral directly, without steps. If `abs(falloff*dy*dist)` is below 0.001, it uses a series with five terms, so a level ray loses no precision.

`volumeGodRay` walks along the ray and adds the light that the fog scatters toward the eye. It takes `clamp(steps,1u,32u)` samples, each in the middle of its step, and uses `phaseHG` and `volumeTransmittance`. The light falls with `1.0/max(dist2,0.25)`, where `dist2` is the square of the distance to the light, so it stays finite at the light. [godrays.sel](../examples/selena/volume/godrays.sel) shows both functions.

A function that a shader does not call adds nothing to its output.

## Estimate visibility with ratio tracking

Ratio tracking estimates how much light passes through a medium that changes. Choose a number `M` above zero that is at least the largest RGB extinction along the ray. `M` is the **majorant**. Start with a throughput of one.

1. Take the next candidate from `sampleFreeFlight(vec3(M),remaining,xi)`, with a new pair of random numbers.
2. If the flag is zero, return the throughput.
3. Otherwise go forward by the distance. Multiply the throughput by `volumeRatio(sigmaT,M)`, with the extinction at that point.
4. Repeat with the distance that is left. Average several independent estimates.

`volumeRatio` returns `1-sigmaT/M`. If `M` is smaller than the extinction, it returns `vec3(-1.0)`: drop that estimate and use a larger `M`. An interval that you know is empty needs no samples. See [Transmittance](https://pbr-book.org/4ed/Volume_Scattering/Transmittance) for the method.

## Use the functions in Kuda

The [Kuda functions](../stdlib/selena/geometry/volume.kd) have the same arguments in the same order. Their names start with a capital letter: `VolumeExtinction`, `PhaseHG`, `SampleHG`, `SampleFreeFlight`, `Equiangular`, `VolumeHeightOpticalDepth`, `VolumeGodRay`. They use `selena.Vec3`, `f64` and `[2]f64`. `SampleFreeFlight` returns `distance`, `pdf` and `event`. `SampleHG` returns `direction` and `pdf`.

## Check a GPU against the CPU

1. Run the tests that need no GPU, and compile [the probe shader](../examples/selena/volume/sample.sel).

   ```sh
   kuda test stdlib/selena/geometry
   kuda test examples/selena/volume/check
   kuda selena --check examples/selena/volume/sample.sel
   kuda selena --wgsl examples/selena/volume/sample.sel
   kuda selena --metal examples/selena/volume/sample.sel
   ```

2. On your GPU, draw the 16 probes into a 256 by 256 image in linear RGBA with 8 bits per channel. Keep the alpha channel.
3. Save the raw bytes as `first.rgba`, without a display transform or padding, and compare the image.

   ```sh
   kuda run examples/selena/volume/check -- first.rgba
   ```

The checker compares every channel with the Kuda result and allows a difference of one step. One probe adds two layers of fog from back to front on the GPU and from front to back in Kuda, with a wall in the middle of the rear layer.

## Limits

- One call covers one stretch with constant values. Use the loop above for a medium that changes.
- `sampleFreeFlight` needs a constant extinction. Use ratio tracking for anything else.
- The library does not trace the way to the light. Compute that visibility yourself.
