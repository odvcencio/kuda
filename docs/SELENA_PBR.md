# Selena PBR, Clearcoat, Fresnel Rim, and AgX Punch Intrinsics

Selena provides seven on-demand shading intrinsics emitted identically to both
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
  `(scale, bias)` clamped to `[0, 1]`.
- `pbrSkyIrradiance(n: vec3, groundColor: vec3, horizonColor: vec3, zenithColor: vec3) -> vec3`
  Three-band analytical hemisphere sky irradiance blending between ground,
  horizon, and zenith colors by normalized normal elevation.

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
