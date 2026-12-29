# Selena PBR, Clearcoat, Fresnel Rim, and AgX Punch Intrinsics

Selena provides four on-demand shading intrinsics emitted identically to both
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

## CPU Reference (`std.selena`)

`stdlib/selena/geometry/pbr.kd` exposes double-precision counterparts:

- `PBRDirect(n, v, l, albedo, metallic, roughness) -> Vec3`
- `PBRClearcoat(n, v, l, coatWeight, coatRoughness) -> f64`
- `PBRFresnelRim(n, v, color, power, roughness) -> Vec3`
- `ToneAgX(linearRgb) -> Vec3`

## Example

See `examples/selena/pbr/sample.sel`.
