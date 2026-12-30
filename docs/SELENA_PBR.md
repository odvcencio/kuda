# Selena PBR, Clearcoat, Fresnel Rim, and AgX Punch Intrinsics

These functions shade a surface with physically based rendering (PBR). This
material lights a metal with one lamp and maps the result for a display:

```selena
material Steel {
    param albedo: vec3 = vec3(0.82, 0.72, 0.58)
    surface(geo) -> color {
        let n = normalize(geo.worldNormal)
        let v = vec3(0.0, 0.0, 1.0)
        let l = normalize(vec3(0.45, 0.78, 0.52))
        let lamp = vec3(3.0)
        return toneAgX(pbrDirect(n, v, l, albedo, 0.85, 0.28) * lamp)
    }
}
```

`n` is the normal, `v` points to the viewer and `l` points to the light. The
functions normalize these directions.

Selena has nine functions for this work. The compiler writes a function to the
WGSL or Metal output only if your shader calls it.

## Shader Functions

- `pbrDirect(n: vec3, v: vec3, l: vec3, albedo: vec3, metallic: float, roughness: float) -> vec3`
  Diffuse and specular reflection of one light. The specular part is the
  Cook-Torrance model with the GGX distribution, Smith shadowing and Schlick
  Fresnel. The result includes the factor `max(dot(n, l), 0.0)`, so multiply it
  by the light color only.
- `pbrClearcoat(n: vec3, v: vec3, l: vec3, coatWeight: float, coatRoughness: float) -> float`
  A second GGX highlight from a clear layer on top of the material, for example
  lacquer (`F0 = 0.04`). Add it to `pbrDirect`. It includes the cosine factor.
- `pbrFresnelRim(n: vec3, v: vec3, color: vec3, power: float, roughness: float) -> vec3`
  A colored rim that is brightest where the surface turns away from the viewer:
  `color * pow(1 - dot(n, v), power) * (1 - 0.65 * roughness)`. A `power` below
  0.1 counts as 0.1.
- `toneAgX(linearRgb: vec3) -> vec3`
  Troy Sobotka's AgX curve with the "Punch" look, which adds contrast and
  saturation. It maps light of any brightness to linear color in `[0, 1]`.
- `pbrSubsurfaceWrap(n: vec3, v: vec3, l: vec3, scatterColor: vec3, wrap: float, thickness: float) -> vec3`
  Soft light for skin or wax. The first term reaches past the edge of the shadow:
  `max(dot(n, l) + wrap, 0.0) / (1 + wrap)^2`. Its sum over all light directions
  is the same for every `wrap`. The second term is light that comes through
  from behind: `pow(saturate(dot(v, -l)), 3.0) * thickness`. Unlike the diffuse
  part of `pbrDirect`, the result is not divided by pi.
- `pbrSheen(n: vec3, v: vec3, l: vec3, sheenColor: vec3, sheenRoughness: float) -> vec3`
  The soft edge light of cloth and fur: the "Charlie" distribution of Estevez
  and Kulla with Ashikhmin's visibility term. It includes the cosine factor.
- `pbrAnisotropic(n: vec3, t: vec3, v: vec3, l: vec3, f0: vec3, roughness: float, anisotropy: float) -> vec3`
  A GGX highlight that is longer in one direction, as on brushed metal. `t` is a
  tangent of the surface; it does not have to be at a right angle to `n`. A
  positive `anisotropy` stretches the highlight along `t`, and a negative one
  across it. The range is -0.99 to 0.99. The two widths are
  `roughness^2 / aspect` and `roughness^2 * aspect`, with
  `aspect = sqrt(1 - 0.9 * |anisotropy|)`. The result includes the cosine factor.
- `pbrEnvBRDFApprox(nv: float, roughness: float) -> vec2`
  The Karis and Lazarov approximation of how much light from all around a GGX
  surface reflects. It returns `(scale, bias)`, clamped to `[0, 1]`. Reflected light is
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

[`stdlib/selena/geometry/pbr.kd`](../stdlib/selena/geometry/pbr.kd) has the same
functions for Kuda programs, in double precision:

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

- [`examples/selena/pbr/sample.sel`](../examples/selena/pbr/sample.sel): direct light, clear coat and rim
- [`examples/selena/pbr/fighter_materials.sel`](../examples/selena/pbr/fighter_materials.sel): subsurface, sheen and anisotropic highlight
- [`examples/selena/pbr/studio_ibl.sel`](../examples/selena/pbr/studio_ibl.sel): direct light and the three-color sky
