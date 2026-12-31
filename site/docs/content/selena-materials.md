# Selena materials and volumes

[[toc]]

Selena ships physically based shading intrinsics that compile cleanly to both WGSL and Metal — with exact double-precision CPU counterparts in [`std.selena`](/api/std.selena) for offline path tracing and cross-platform GPU-vs-CPU parity checks. The compiler emits only the helper functions your shader actually calls, and any user-defined function with the same name overrides the built-in.

## Direct PBR, clearcoat, sheen, and sky

Start with a metallic surface under a single lamp mapped with Troy Sobotka's AgX Punch curve:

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

| Selena intrinsic | `std.selena` (`f64`) | Notes |
| --- | --- | --- |
| `pbrDirect(n, v, l, albedo, metallic, roughness)` | `PBRDirect(...)` | Cook-Torrance GGX + Smith + Schlick Fresnel; includes `max(dot(n, l), 0.0)` |
| `pbrClearcoat(n, v, l, coatWeight, coatRoughness)` | `PBRClearcoat(...)` | Secondary GGX lobe (`F0 = 0.04`) with cosine factor |
| `pbrFresnelRim(n, v, color, power, roughness)` | `PBRFresnelRim(...)` | Grazing rim (`power` floored at `0.1`) |
| `pbrSubsurfaceWrap(n, v, l, scatterColor, wrap, thickness)` | `PBRSubsurfaceWrap(...)` | Energy-conserving wrap + backlight transmission (not divided by π) |
| `pbrSheen(n, v, l, sheenColor, sheenRoughness)` | `PBRSheen(...)` | Charlie NDF + Ashikhmin visibility for cloth and fur (includes cosine) |
| `pbrAnisotropic(n, t, v, l, f0, roughness, anisotropy)` | `PBRAnisotropic(...)` | Brushed metal GGX (`anisotropy` in `[-0.99, 0.99]`; includes cosine) |
| `pbrEnvBRDFApprox(nv, roughness)` | `PBREnvBRDFApprox(...)` | Karis/Lazarov mobile split-sum `(scale, bias)` |
| `pbrSkyIrradiance(n, ground, horizon, zenith)` | `PBRSkyIrradiance(...)` | Linear elevation blend (+Y up); divide by π (`0.31830989`) when treating as irradiance |
| `toneAgX(linearRgb)` | `ToneAgX(...)` | AgX Punch tone curve returning linear RGB in `[0, 1]` |

:::note
`pbrEnvBRDFApprox` is an approximation suited to fast preview probes; for metals it differs from an exact `ggxBRDF` integral (about 21% dark at roughness `0.5` and 47% bright at roughness `1.0` head-on). Use `ggxEnergyCompensation` with `ggxBRDF` for physically accurate rough metals.
:::

Check the PBR examples:

```sh
kuda selena --check examples/selena/pbr/sample.sel
kuda selena --check examples/selena/pbr/fighter_materials.sel
kuda selena --check examples/selena/pbr/studio_ibl.sel
```

## Anisotropic GGX and energy compensation

In a local orthonormal tangent frame (`X = tangent`, `Y = bitangent`, `+Z = normal`, both `v` and `l` pointing away from the surface), `ggxBRDF` and `ggxReflection` use Dupuy & Benyoub's visible-normal spherical-cap sampler with height-correlated Smith masking/shadowing:

```selena
let s = ggxReflection(v, alpha, xi)
if s.w > 0.0 {
    let weight = ggxBRDF(v, s.xyz, alpha, f0) * (s.z / s.w)
    // Multiply incoming radiance along s.xyz by weight.
}
```

| Selena intrinsic | `std.selena` (`f64`) | Result |
| --- | --- | --- |
| `ggxVisible(v, alpha, xi)` | `GGXVisible` | Unit visible microfacet normal |
| `ggxReflection(v, alpha, xi)` | `GGXReflection` | `(dir.xyz, pdf)` — rejected draws return four zeros; count them in the sample average (do not retry) |
| `ggxPDF(v, l, alpha)` | `GGXPDF` | Density per steradian for direction `l` |
| `ggxBRDF(v, l, alpha, f0)` | `GGXBRDF` | Single-scatter RGB BRDF per steradian (multiply by `l.z` once) |
| `ggxConductorFresnel(cosTheta, eta, k)` | `GGXConductorFresnel` | Unpolarized complex-IOR Fresnel for conductors (use `k = 0` for dielectrics) |
| `ggxEnergyCompensation(nv, roughness, f0)` | `GGXEnergyCompensation` | Factor `1 + f0 * (1/E - 1)` restoring multi-scatter energy lost in `ggxBRDF` |

Slope widths `alpha` clamp to `[0.01, 1.0]` (`roughness²` for perceptual roughness, floored at `0.1`). For anisotropic surfaces, pass `sqrt(sqrt(alpha.x * alpha.y))` to `ggxEnergyCompensation`.

Verify GPU output against the CPU reference:

```sh
kuda test stdlib/selena/geometry
kuda test examples/selena/ggx/check
kuda selena --check examples/selena/ggx/sample.sel
kuda run examples/selena/ggx/check -- first.rgba
```

## Hair, fur, and thread (`fiberScatter`)

Selena implements the Chiang et al. hair/fur cylinder scattering model with four separable path lobes: **R** (`0i`, surface reflection), **TT** (`1i`, transmission), **TRT** (`2i`, internal bounce picking up pigment twice), and **TRRT+** (`3i`, remaining higher-order paths):

```selena
material Strand kind screen {
    render { blend opaque depth off }
    output rgba: vec4
    surface(screen) -> Fragment {
        let t = vec3(0.0, 1.0, 0.0)
        let v = vec3(0.0, 0.0, 1.0)
        let l = normalize(vec3(-0.6, screen.uv.y - 0.5, 1.0))
        let h = 2.0 * screen.uv.x - 1.0
        let sigmaA = vec3(0.24, 0.64, 1.3)
        let optics = vec4(1.55, 0.27, 0.34, 0.035)
        let c = fiberScatter(t, v, l, sigmaA, optics, h)
        return Fragment(vec4(4.0 * c, 1.0))
    }
}
```

- `optics` packs `(ior, longitudinalRoughness, azimuthalRoughness, cuticleTiltRad)`. `ior` clamps to `[1.0001, 3.0]` (`1.55` for human hair); roughnesses clamp to `[0.02, 1.0]`.
- `h` is the across-strand offset in `[-1, 1]` along `cross(v, t)`.
- Choose absorption from desired straight-through linear transmission `tr` via `sigmaA = -0.5 * log(tr)`.
- `fiberScatter` already includes the cosine factor — do not multiply by a second cosine.
- `sampleFiber(t, v, xi, sigmaA, optics, h)` takes 4 independent uniform numbers (`xi: vec4`) and returns `(dir.xyz, pdf)` covering all lobes.
- CPU equivalents in `std.selena`: `FiberScatter`, `FiberLobe`, `FiberPdf`, `SampleFiber`.

Validate against the CPU reference:

```sh
kuda test examples/selena/fibers/check
kuda selena --check examples/selena/fibers/sample.sel
kuda run examples/selena/fibers/check -- first.rgba
```

## Fog, smoke, height fog, and god rays

Selena provides analytical homogeneous compositing, heterogeneous stepping, Henyey-Greenstein phase sampling, free-flight and ratio tracking, equiangular point-light sampling, height fog, and light shafts:

| Selena intrinsic | `std.selena` (`f64`) | Purpose |
| --- | --- | --- |
| `volumeExtinction(abs, scat, density)` | `VolumeExtinction` | Computes RGB extinction `sigmaT` (negatives clamp to zero) |
| `volumeTransmittance(sigmaT, d)` | `VolumeTransmittance` | `exp(-sigmaT * d)` |
| `volumeSource(sigmaT, source, d)` | `VolumeSource` | Attenuated constant-source in-scattering (series expansion below `0.05`) |
| `volumeComposite(color, sigmaT, source, medDepth, surfDepth)` | `VolumeComposite` | Composites fog up to `min(medDepth, surfDepth)` |
| `sampleFreeFlight(sigmaT, limit, xi)` | `SampleFreeFlight` | Returns `(dist, pdf, event)` (`1.0` = collision, `0.0` = escape) |
| `phaseHG(cosTheta, g)` | `PhaseHG` | Henyey-Greenstein phase (`g` clamped to `[-0.999, 0.999]`) |
| `sampleHG(forward, g, xi)` | `SampleHG` | Returns `(dir.xyz, pdf)` |
| `volumeRatio(sigmaT, majorant)` | `VolumeRatio` | Ratio-tracking weight `1 - sigmaT / majorant` (`-1` if majorant too small) |
| `equiangular(light, dir, reach, xi)` | `Equiangular` | Returns `(dist, pdf)` concentrated near a point light (`light = lightPos - origin`) |
| `volumeHeightOpticalDepth(y0, dy, dist, density, falloff)` | `VolumeHeightOpticalDepth` | Exact integral for `density * exp(-falloff * y)` |
| `volumeGodRay(orig, dir, lightPos, lightCol, sigmaS, sigmaT, g, maxDist, steps)` | `VolumeGodRay` | Single-scatter light shafts (`1..32` midpoint steps) |

In Kuda CPU code, step through heterogeneous media front-to-back with `var ray = selena.VolumeStart()` and `selena.VolumeStep(&mut ray, sigmaT, source, stepLength)`. Check [`examples/selena/volume/godrays.sel`](https://github.com/odvcencio/kuda/blob/main/examples/selena/volume/godrays.sel) and run:

```sh
kuda test examples/selena/volume/check
kuda selena --check examples/selena/volume/sample.sel
kuda run examples/selena/volume/check -- first.rgba
```

For volumetric path transport with sparse KVG1 NanoVDB-style brick-majorant grids (`BuildSparseGrid`, `RayDeltaTrack`), Jendersie & d'Eon Draine phase (`PhaseDraine`, `SampleDraine`), Planck blackbody emission (`BlackbodySpectral`, `BlackbodyRgbACEScg`), and random-walk subsurface scattering, see [`stdlib/render/volume_transport.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/render/volume_transport.kd).

## OpenPBR 1.1.1 and MaterialX 1.39.4 interchange

[`std.selena`](/api/std.selena) implements the unified `OpenPBRParams` layered surface model (`DefaultOpenPBR`, `EvalOpenPBR`, `PdfOpenPBR`, `EvalOpenPBRInterface`, `PdfOpenPBRInterface`, `ThinFilmFresnel`, `ConductorF82Fresnel`, `BeerLambertTransmit`, `CauchyIorAtWavelength`, `OpenPBRHairAdapter`, `WeaveEval`, `SpecularAARoughness`).

[`std.mtlx`](/api/std.mtlx) round-trips `selena.OpenPBRParams` to and from strict MaterialX 1.39.4 XML with zero heap allocation (reusing `std.xml`):

- `MtlxExportOpenPBR(name, &params, out)`
- `MtlxExportOpenPBRWithUIName(name, uiname, &params, out)`
- `MtlxExportOpenPBRTextures(name, uiname, &params, &maps, out)` — emits textured graphs with `OpenPBRTextures { baseColor, specularRoughness, normal, metalness, occlusion, height }` (sRGB albedo, raw scalar maps, tangent-space normals)
- `MtlxImportOpenPBR(xmlBytes, outName, &mut nameLen, &mut params)`
- `MtlxImportOpenPBRWithUIName(...)`

```kuda
pkg main

import (
    std.mtlx
    std.selena
)

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    var p = selena.DefaultOpenPBR()
    p.baseColor = selena.Vec3.{ x: 0.08, y: 0.42, z: 0.48 }
    p.coatWeight = 0.9
    p.coatRoughness = 0.1
    p.thinFilmWeight = 0.4
    p.thinFilmThickness = 320.0
    var buf: [8192]u8
    let written = mtlx.MtlxExportOpenPBRWithUIName("lacquer", "Teal Lacquer", &p, buf[..])
    guard written.err == 0 else {
        eprintln("MaterialX export failed")
        return 1
    }
    println("exported {} bytes of MaterialX 1.39.4 XML", written.val)
    return 0
}
```

```text
exported 3026 bytes of MaterialX 1.39.4 XML
```

## Related chapters

- [Browser scenes](/docs/browser-scenes) — using `openPBR` on WebGPU via `std.openpbr`
- [Camera and film](/docs/camera-and-film) — tone mapping, color spaces, and spectral math
- [Selena ray tracing](/docs/selena-raytracing) — sampling materials inside CPU/GPU path tracers
- [Selena geometry and interchange](/docs/selena-geometry) — baking material textures into GLB
