# Sample brushed and polished reflection

Use `ggxBRDF` for a direct light. This screen material sweeps the light
direction across a copper-colored surface. Swap the two components of
`alpha` to turn the elongated highlight by 90 degrees.

```selena
material Brush kind screen {
    render { blend opaque depth off }
    output rgba: vec4
    surface(screen) -> Fragment {
        let v = normalize(vec3(-0.38,0.12,1.0))
        let l = normalize(vec3(screen.uv*2.0-vec2(1.0),1.0))
        let alpha = vec2(0.16,0.48)
        let f0 = vec3(0.95,0.64,0.54)
        let reflected = ggxBRDF(v,l,alpha,f0)*l.z
        return Fragment(vec4(reflected,1.0))
    }
}
```

Use a local orthonormal frame with tangent on X, bitangent on Y and
surface normal on +Z. Both `v` and `l` point away from the hit. Transform
a world-space direction into this frame with its dot products against
those three axes. Transform each sampled direction back before tracing.

- `alpha` contains GGX slope widths along the two tangent axes. Equal
  values give an isotropic highlight. Each width clamps to 0.01 through
  1. If a material stores perceptual roughness with the common square
  mapping, pass its square.
- `f0` is the linear RGB reflectance at normal incidence. Channels clamp
  to the unit interval. A neutral value of 0.04 approximates many
  uncoated dielectrics.
- `xi` is an independent uniform pair in `[0,1)`. Use a new pair for
  each draw.

## Trace one bounce

```selena
let s = ggxReflection(v,alpha,xi)
if s.w > 0.0 {
    let weight = ggxBRDF(v,s.xyz,alpha,f0)*(s.z/s.w)
    // Multiply radiance from direction s.xyz by this weight.
}
```

A rejected draw contributes zero. Count it in the number of draws
when averaging. Retrying until the ray points upward would change the
sampling distribution and brighten rough surfaces.

| Selena function | Result |
| --- | --- |
| `ggxVisible(v,alpha,xi)` | Unit microfacet normal visible from `v`. The reflected ray may still point below the surface. |
| `ggxReflection(v,alpha,xi)` | Unit reflected direction in `xyz` and its probability density per steradian in `w`. Rejected draws return four zeros. |
| `ggxPDF(v,l,alpha)` | Density per steradian for reflected direction `l`. Use it when another strategy chose `l`. |
| `ggxBRDF(v,l,alpha,f0)` | RGB reflection per steradian. Multiply by the incident cosine `l.z` once. |
| `ggxConductorFresnel(cosTheta,eta,k)` | Unpolarized complex-IOR conductor Fresnel reflectance for incident air (`eta` refractive index, `k` extinction). |
| `ggxEnergyCompensation(nv,roughness,f0)` | Multi-scattering GGX energy-loss compensation factor (`>= 1.0`) from the analytic directional albedo fit. |

Views on or below the horizon produce zero. A light below the horizon
also has zero BRDF and PDF. The density over the upper hemisphere
integrates to the probability of accepting a draw. For unit slope
widths and a head-on view the density is `1/(4π)`, so half the draws
are rejected.

The sampler uses [Dupuy and Benyoub's spherical cap construction](https://arxiv.org/abs/2306.05044).
It samples normals visible to the view and accounts for the
[reflection Jacobian](https://pbr-book.org/4ed/Reflection_Models/Conductor_BRDF)
in the direction density. The BRDF uses Schlick Fresnel and
[height-correlated Smith masking and shadowing](https://pbr-book.org/4ed/Reflection_Models/Roughness_Using_Microfacet_Theory).
It represents a single reflection. Light trapped by masking and shadowing
is lost. The implementation floors the combined BRDF denominator at
`1e-6` for grazing directions. The minimum width gives a finite highlight
even at a requested width of zero.

## Compare the CPU and GPU

The [Kuda reference](../stdlib/selena/geometry/ggx.kd) is available via
`import std.selena`. Use `selena.GGXVisible`, `selena.GGXReflection`,
`selena.GGXPDF` and `selena.GGXBRDF` with arguments in shader order.
Use `selena.Vec3` for vectors and reflectance and `[2]f64` for slope
widths and random pairs. The returned `GGXSample` has `direction` and
`pdf` fields.

```sh
kuda test stdlib/selena/geometry
kuda test examples/selena/ggx/check
kuda selena --check examples/selena/ggx/sample.sel
kuda selena --wgsl examples/selena/ggx/sample.sel
kuda selena --metal examples/selena/ggx/sample.sel
```

Render the [32 probes](../examples/selena/ggx/sample.sel) to a 256 by 256
linear RGBA8 target with opaque writes. Preserve alpha and save the raw
bytes without row padding or display conversion. Run
`kuda run examples/selena/ggx/check -- first.rgba` to compare every
channel with the Kuda reference within one encoded step.

Each group of four stripes shows a visible normal, a reflected direction
and PDF, an independent BRDF and PDF evaluation, and the bounce weight
with a PDF consistency check. The BRDF values and densities use
`x/(0.125+x)` to retain bright narrow peaks in the byte range. The
[geometry tests](../stdlib/selena/geometry/ggx_test.kd) also integrate
the density and reflected energy independently over the hemisphere.
