# Selena PBR, Clearcoat, Fresnel Rim, and AgX Punch Intrinsics

Selena provides nine on-demand shading intrinsics emitted identically to both
WGSL and Metal only when referenced by a shader. Unused shaders emit zero bytes
of PBR or tonemapping code.

## Shader Functions

- `pbrDirect(n: vec3, v: vec3, l: vec3, albedo: vec3, metallic: float, roughness: float) -> vec3`
  Cook-Torrance GGX direct BRDF with Smith GGX geometry, Schlick Fresnel, and
  projected `max(dot(n, l), 0.0)` cosine factor.
- `pbrClearcoat(n: vec3, v: vec3, l: vec3, coatWeight: float, coatRoughness: float) -> float`
  Secondary dielectric GGX clearcoat lobe (`F0 = 0.04`) for sweat, lacquer,
  machined steel, and beast claws.
- `pbrFresnelRim(n: vec3, v: vec3, color: vec3, power: float, roughness: float) -> vec3`
  Roughness-attenuated Schlick Fresnel hero rim light.
- `toneAgX(linearRgb: vec3) -> vec3`
  Troy Sobotka AgX Punch filmic tonemapper with explicit row-dot inset/outset
  transforms so WGSL and Metal match verbatim.
- `pbrSubsurfaceWrap(n: vec3, v: vec3, l: vec3, scatterColor: vec3, wrap: float, thickness: float) -> vec3`
  Energy-conserving wrap diffuse (`max(dot(n, l) + wrap, 0.0) / (1 + wrap)^2`)
  plus backlit subsurface transmission (`pow(saturate(dot(v, -l)), 3.0) * thickness`).
- `pbrSheen(n: vec3, v: vec3, l: vec3, sheenColor: vec3, sheenRoughness: float) -> vec3`
  Charlie inverted-Gaussian cloth/fur grazing sheen lobe (Estevez & Kulla) with
  Ashikhmin visibility.
- `pbrAnisotropic(n: vec3, t: vec3, v: vec3, l: vec3, f0: vec3, roughness: float, anisotropy: float) -> vec3`
  Orthonormalized tangent/bitangent anisotropic GGX specular lobe
  (`aspect = sqrt(1 - 0.9 * |anisotropy|)`) with correlated Smith-GGX visibility.
- `pbrEnvBRDFApprox(nv: float, roughness: float) -> vec2`
  Karis/Lazarov analytic split-sum GGX environment BRDF approximation returning
  `(scale, bias)` clamped to `[0, 1]`. Reflected light is
  `radiance * (f0 * scale + bias)`. This is the usual fit for mobile GPUs. It
  is inexact for metals: compared with a numerical integral of `ggxBRDF`, a
  white metal seen head-on is 21% too dark at roughness 0.5 and 47% too bright
  at roughness 1.
- `pbrSkyIrradiance(n: vec3, groundColor: vec3, horizonColor: vec3, zenithColor: vec3) -> vec3`
  Three-color sky. The result is a linear blend by the elevation of the normal:
  `zenithColor` straight up, `horizonColor` to the side, `groundColor` straight
  down. World +Y is up. It is not an integral over a sky, so a normal to the
  side gets `horizonColor` alone. The colors are irradiance, and so is the
  result. [Use the sky](#light-a-surface-with-the-three-color-sky) shows both
  reflection terms.

## Light a surface with the three-color sky

Irradiance is all light that arrives at a point of the surface. A sky with the
same radiance `L` everywhere gives the irradiance `pi * L`. Both reflection
terms take radiance, so divide by pi once, before both:

```selena
material Porcelain {
    param albedo: vec3 = vec3(0.72, 0.68, 0.64)
    param roughness: float = 0.34
    surface(geo) -> color {
        let n = normalize(geo.worldNormal)
        let nv = saturate(dot(n, normalize(vec3(0.0, 0.25, 1.0))))
        let ground = vec3(0.25, 0.22, 0.19)
        let horizon = vec3(1.00, 1.10, 1.26)
        let zenith = vec3(1.45, 2.01, 2.89)
        let sky = pbrSkyIrradiance(n, ground, horizon, zenith) * 0.31830989
        let brdf = pbrEnvBRDFApprox(nv, roughness)
        return toneAgX(sky * albedo + sky * (vec3(0.04) * brdf.x + vec3(brdf.y)))
    }
}
```

If you have the colors of the sky as you see them, they are radiance. Leave out
the division then.

## CPU Reference (`std.selena`)

`stdlib/selena/geometry/pbr.kd` exposes double-precision counterparts:

- `PBRDirect(n, v, l, albedo, metallic, roughness) -> Vec3`
- `PBRClearcoat(n, v, l, coatWeight, coatRoughness) -> f64`
- `PBRFresnelRim(n, v, color, power, roughness) -> Vec3`
- `ToneAgX(linearRgb) -> Vec3`
- `PBRSubsurfaceWrap(n, v, l, scatterColor, wrap, thickness) -> Vec3`
- `PBRSheen(n, v, l, sheenColor, sheenRoughness) -> Vec3`
- `PBRAnisotropic(n, t, v, l, f0, roughness, anisotropy) -> Vec3`
- `PBREnvBRDFApprox(nv, roughness) -> [2]f64`
- `PBRSkyIrradiance(n, groundColor, horizonColor, zenithColor) -> Vec3`

## Examples

- `examples/selena/pbr/sample.sel`
- `examples/selena/pbr/fighter_materials.sel`
- `examples/selena/pbr/studio_ibl.sel`
