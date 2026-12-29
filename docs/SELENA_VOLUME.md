# Light fog, smoke and participating media

Use `volumeComposite` to place a homogeneous medium in front of a
surface. This screen material renders a raised disk in fog. The disk
blocks distant fog, so the center stays clearer than the background.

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

## Set the units and the cutoff

Use linear RGB throughout. Absorption and scattering coefficients have
units of inverse distance. A value of 0.3 per meter and a path length
of 2 meters give optical depth 0.6. Use ray distances in the same units
for both endpoints. Convert a hardware depth buffer to ray distance before
using it as the surface cutoff.

| Selena function | Result |
| --- | --- |
| `volumeExtinction(absorption, scattering, density)` | RGB extinction `sigmaT`. Negative coefficients and densities clamp to zero. |
| `volumeTransmittance(sigmaT, d)` | Fraction of the background reaching the eye, `exp(-sigmaT*d)`. |
| `volumeSource(sigmaT, source, d)` | Radiance from a constant source integrated over distance `d`, with attenuation. |
| `volumeComposite(color, sigmaT, source, mediumDepth, surfaceDepth)` | Integrated source plus attenuated background, stopping at the nearer endpoint. |
| `volumeHeightOpticalDepth(y0, dy, dist, density, falloff)` | Analytic exponential height-fog optical depth with Taylor fallback near `falloff*dy*dist == 0`. |
| `volumeGodRay(origin, dir, lightPos, lightColor, sigmaS, sigmaT, g, maxDist, steps)` | Bounded (`1..32` step) single-scattering point-light volumetric beam march using `phaseHG` and `volumeTransmittance`. |

`source` is radiance added per unit distance. Sum emission and the light
scattered into the ray. For a direct light, multiply the incident light by
the local scattering coefficient, phase function and visibility. Include
attenuation along the path to the light when applicable. A source with
zero extinction contributes exactly `source*d`. The shader uses a series
for optical depths below 0.05 to avoid cancellation in thin cells.

## Integrate a varying medium

Sample the density and lighting in each cell. Walk from the eye toward
the first surface, shortening the last step to the remaining distance.
For one cell the front-to-back update is

```selena
let sigmaT = volumeExtinction(absorption,scattering,density)
radiance = radiance+throughput*volumeSource(sigmaT,source,stepLength)
throughput = throughput*volumeTransmittance(sigmaT,stepLength)
```

Initialize radiance to zero and throughput to one. After the final
cell add `throughput*surfaceColor`. With `import std.selena`, the matching
Kuda accumulator starts at `selena.VolumeStart()`. Call
`selena.VolumeStep(&mut ray,sigmaT,source,stepLength)` once per cell.
The function returns false without changing the state on a negative
length, nonfinite input or overflow. Read `ray.radiance` and
`ray.transmittance` after the last successful step.

## Sample a scattering event

`sampleFreeFlight(sigmaT,limit,xi)` takes two independent uniform samples
in `[0,1)`. The first selects an RGB channel uniformly. The second samples
the exponential distance for that channel. The returned `vec3` holds
distance, mixture probability and an event flag.

| Flag | Meaning of `y` | RGB path weight |
| --- | --- | --- |
| `z == 1.0` | Probability density per unit distance at the collision | `T*sigmaS/y` for scattering |
| `z == 0.0` | Probability of reaching the segment end without a collision | `T/y` for escape |

Here `T = volumeTransmittance(sigmaT,x)`. Reject a sample with zero
probability before division. The mixture includes all three channels,
even when one channel is transparent. See [Sampling Volume Scattering](https://www.pbr-book.org/3ed-2018/Light_Transport_II_Volume_Rendering/Sampling_Volume_Scattering.html).

`phaseHG(cosTheta,g)` evaluates the [Henyey–Greenstein phase function](https://pbr-book.org/4ed/Volume_Scattering/Phase_Functions)
per steradian. Use propagation directions on both sides of the event.
Positive `g` favors continuing forward. Negative `g` favors reversal.
The implementation clamps `g` to ±0.999. For `g = 0`, every direction
has density `1/(4π)`. Supply the incident direction and a fresh pair of
uniform variates to `sampleHG(forward,g,xi)`. It returns a unit direction
in `xyz` and the phase density in `w`. A zero incident direction returns
a zero vector.

## Estimate visibility with ratio tracking

For a heterogeneous medium, choose a positive scalar bound `M` on every
RGB extinction channel along the ray. This is the majorant. Start with
unit throughput.

1. Sample the next candidate using `sampleFreeFlight(vec3(M),remaining,xi)`
   with a fresh random pair.
2. On escape, return the current throughput.
3. Otherwise advance by the sampled distance, evaluate the actual local
   extinction and multiply throughput by `volumeRatio(sigmaT,M)`.
4. Repeat with the remaining distance. Average independent estimates.

`volumeRatio` returns `1-sigmaT/M`. A bound below the local extinction
returns `vec3(-1.0)`. Discard that estimate and correct the bound. A
known empty interval needs no sampling. See [Transmittance](https://pbr-book.org/4ed/Volume_Scattering/Transmittance)
for the ratio tracking estimator.

## Verify a renderer

The [Kuda reference](../stdlib/selena/geometry/volume.kd) uses the same
argument order and uppercases each initial letter, including `PhaseHG`,
`SampleHG`, `SampleFreeFlight`, `VolumeHeightOpticalDepth` and
`VolumeGodRay`. Use `selena.Vec3`, `f64` and `[2]f64`.
A free flight has `distance`, `pdf` and `event` fields. A phase sample has
`direction` and `pdf` fields.

For exponential height fog (`density(y) = density * exp(-falloff * y)`),
`volumeHeightOpticalDepth` integrates analytically along the ray segment
`[0, dist]` and switches to a 5-term Taylor series when
`|falloff * dy * dist| < 0.001` so horizontal rays remain exact and free of
cancellation. `volumeGodRay` marches `clamp(steps, 1u, 32u)` midpoint samples
against a point light with `phaseHG`, `volumeTransmittance`, and clamped
inverse-square attenuation `1.0 / max(dist2, 0.25)`, emitting zero bytes when
unreferenced.

```sh
kuda selena --check examples/selena/volume/sample.sel
kuda selena --wgsl examples/selena/volume/sample.sel
kuda selena --metal examples/selena/volume/sample.sel
kuda test stdlib/selena/geometry
kuda test examples/selena/volume/check
```

Render the [16 probes](../examples/selena/volume/sample.sel) to a
256 by 256 linear RGBA8 image. Preserve alpha and write raw bytes without
display conversion or row padding. Compare every channel with the CPU
reference using `kuda run examples/selena/volume/check -- first.rgba`.
The checker allows one byte step. One probe integrates two fog layers
back to front on the GPU and front to back in Kuda, with the rear layer
cut in half by an opaque wall.
