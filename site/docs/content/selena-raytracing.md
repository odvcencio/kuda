# Selena ray tracing

[[toc]]

Kuda supports ray tracing across every target: zero-allocation CPU/GPU BVH construction and stackless traversal inside Selena compute shaders, precision-aware ray offsets and dielectric refraction, deterministic Sobol QMC sampling with MIS, TLAS/BLAS instancing with motion blur, SAH Light Trees, and the full [`std.render`](/api/std.render) studio path tracer with ReSTIR, SVGF, path guiding, volumetric transport, and inverse OpenPBR optimization.

## Build and query a BVH (`std.selena`)

For `N` triangles, allocate `2 * N - 1` `BVHNode` entries and `N` `u32` entries in `order`. `BuildBVH` builds an SAH tree (12 bins per axis, 1–4 triangles per leaf) without mutating your vertex or index arrays:

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let points = [selena.Vec3.{}, selena.Vec3.{ x: 1.0 }, selena.Vec3.{ y: 1.0 }]
    let indices = [0u32, 1, 2]
    var nodes: [1]selena.BVHNode
    var order: [1]u32
    let n = selena.BuildBVH(points[..], indices[..], nodes[..], order[..])
    if n == 0 {
        return 1
    }
    let ray = selena.BVHRay.{
        origin: selena.Vec3.{ x: 0.25, y: 0.25, z: 2.0 },
        direction: selena.Vec3.{ z: -2.0 },
        tMin: 0.0,
        tMax: 1.0,
    }
    let hit = selena.ClosestBVH(points[..], indices[..], nodes[..n], order[..], ray)
    if !hit.valid {
        return 1
    }
    println("triangle {} at t = {}", hit.face, hit.t)
    return 0
}
```

```text
triangle 0 at t = 1.000000
```

- **Refit** animated vertices in place with `RefitBVH(points, indices, nodes[..n], order)` (rebuild if topology changes).
- **Pack** for GPU compute shaders with `PackBVHNodes(nodes[..n], bytes)` (`32 * n` bytes, 2 `vec4` per node, outward-rounded bounds) and `PackBVHTriangles(points, indices, order, bytes)` (`48 * N` bytes, 3 `vec4` per triangle with original face ID in `mesh[3*slot].w`). Both buffers cap at 16,777,216 entries (exact integer range in `f32`).
- **Two-level instancing with motion blur:** [`stdlib/selena/geometry/tlas.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/selena/geometry/tlas.kd) provides `MakeBlasMesh`, `MakeTlasInstance` (with `xform0` and `xform1` lerp matrices), `BuildTlas`, `TraceTlas`, and `AnyTlas`.

## Trace rays in a Selena compute shader

A single `bvh scene(boxes, mesh);` declaration inside a `compute` block generates stackless traversal and shading helpers:

```selena
compute {
    @group(0) @binding(0) storage read boxes: []vec4;
    @group(0) @binding(1) storage read mesh: []vec4;
    @group(0) @binding(2) storage read_write result: []vec4;
    bvh scene(boxes, mesh);

    fn probe(origin: vec3, direction: vec3) -> vec4 {
        let h = sceneClosest(origin, direction, vec2(0.0, 1000.0))
        if h.z < 0.0 { return vec4(0.0) }
        let face = mesh[3u * u32(h.z)].w
        let p = origin + direction * h.w
        let toLight = vec3(2.0, 4.0, 3.0) - p
        var visibility = 1.0
        if sceneAny(p, toLight, vec2(0.0001, 0.9999)) {
            visibility = 0.0
        }
        return vec4(face, visibility, h.w, 1.0)
    }

    @workgroup(1) kernel pick(g: global_invocation_id) {
        if g.x == 0u {
            result[0u] = probe(vec3(0.25, 0.25, 2.0), vec3(0.0, 0.0, -1.0));
        }
    }
}
```

| Generated call | Return value |
| --- | --- |
| `sceneAny(origin, dir, interval)` | `bool`, exits on first hit |
| `sceneClosest(origin, dir, interval)` | `vec4(u, v, slot, t)` on hit, `vec4(0, 0, -1, interval.y)` on miss |
| `scenePoint(hit)` | World hit position (`vec3(0.0)` on miss) |
| `sceneNormal(hit)` | Unit triangle normal (`vec3(0, 1, 0)` on miss) |
| `sceneShadow(p, n, toLight, bias)` | `0.0` if occluded, `1.0` if lit |
| `sceneAO(p, n, radius, seed)` | 4-ray cosine-weighted ambient occlusion in `[0, 1]` |
| `sceneReflect(p, n, dir, bias, maxDist)` | Closest hit along reflected ray |

Multiple BVHs can share one compute module (just give each a unique name). All generated BVH functions in one module share a 24 KiB source limit. Avoid declaring identifiers starting with `selBvh` or ending with `Length` matching the bound array names.

Test CPU vs GPU traversal:

```sh
kuda selena --check examples/selena/trace/queries.sel
kuda test examples/selena/trace/check
kuda run examples/selena/trace/check -- --emit ray-input
kuda run examples/selena/trace/check -- results.bin
```

## Prevent self-intersections and build local frames

Instead of a fragile scene-wide epsilon, compute the exact per-axis error bound from the triangle vertices and offset along the **geometric** normal toward the outgoing ray:

```kuda
pkg main

import std.selena

func main() -> i32 uses /io/stdout:wo {
    let a = selena.Vec3.{}
    let b = selena.Vec3.{ x: 1 }
    let c = selena.Vec3.{ y: 1 }
    let up = selena.Vec3.{ z: 1 }
    let uv = [0.25, 0.25]
    let p = selena.TrianglePoint(a, b, c, uv)
    let n = selena.TriangleNormal(a, b, c)
    let err = selena.TriangleError(a, b, c, uv)
    let d = selena.LocalToWorld(n, selena.WorldToLocal(n, up))
    let start = selena.RayOrigin(p, n, d, err)
    if start.z <= 0.0 || selena.RayTriangle(start, d, a, b, c).valid {
        return 1
    }
    println("offset z > 0: {}", start.z > 0.0)
    return 0
}
```

```text
offset z > 0: true
```

- `rayOrigin(p, faceNormal, outgoing, error)` skips subnormal outputs so flush-to-zero GPUs never drop the step, letting secondary rays start at `tMin = 0.0`.
- `worldToLocal(n, d)` and `localToWorld(n, d)` use a pole-safe `1 + abs(n.z)` frame construction with zero singularities at `+Z` or `-Z`.
- **Camera rays & glass dielectrics:** `cameraRay(uv, right, up, forward, tanHalfFov, aspect)` uses top-left `uv` (pass `screen.uv`, not mesh `geo.uv`). `refractRay(incident, normal, eta)` and `fresnelDielectric(cosThetaI, etaI, etaT)` automatically swap indices and flip the normal when exiting a solid — unlike GLSL/WGSL/Metal `refract`. See [`examples/selena/trace/refraction.sel`](https://github.com/odvcencio/kuda/blob/main/examples/selena/trace/refraction.sel).

## Quasi-Monte Carlo sampling and MIS

`sample1D(pixel, index, dim)` and `sample2D(pixel, index, dim)` produce stateless, Burley-scrambled 2D Sobol nets with no lookup tables. Always start 2D pairs on **even** dimensions (`0`, `2`, `4`, ...) and assign a distinct dimension per decision so skipped branches never correlate later bounces.

| Selena intrinsic | `std.selena` (`f64`) | Notes |
| --- | --- | --- |
| `sample1D(pixel, index, d)` | `Sample1D` | Scalar strictly in `(0, 1)` |
| `sample2D(pixel, index, d)` | `Sample2D` | Stratified 2D pair (`d` and `d + 1`) |
| `cosineHemisphere(xi)` | `CosineHemisphere` | Local `+Z` direction + PDF `z / π` |
| `uniformDisk(xi)` | `UniformDisk` | Concentric area-preserving unit disk |
| `uniformSphere(xi)` | `UniformSphere` | Uniform direction + PDF `1 / (4π)` |
| `uniformCone(cosThetaMax, xi)` | `UniformCone` | Narrow cones like the sun (`0.99998896` for ~0.27° half-angle) |
| `powerHeuristic(a, b)` | `PowerHeuristic` | Overflow-safe β=2 MIS weight |

For scenes with many emitters, [`stdlib/selena/geometry/light_tree.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/selena/geometry/light_tree.kd) builds a spatial/orientation SAH Light Tree (`MakeAreaQuadLight`, `MakePointLight`, `BuildLightTree`, `SampleLightTree`, `PdfLightTree`).

## Studio path tracer example (`examples/selena/transport`)

Run the reference CPU/GPU path tracer (fluted porcelain vessel, stone plinth, brass trim, area lights, and equiangular fog) directly from the repository root:

```sh
# CPU reference render (works on all platforms)
kuda run examples/selena/transport -- render dist/studio --draft --size 160 200 --samples 8

# Native Metal GPU dispatch (Apple Silicon macOS)
kuda run examples/selena/transport -- gpu dist/native --size 480 600 --samples 256 --bounces 6 --aperture 2.2 --16

# Export WGSL/Metal compute kernel + packed binary buffers for any GPU host
kuda run examples/selena/transport -- pack dist/stage --size 320 400 --samples 2

# Compare GPU raw film against CPU double-precision reference
kuda run examples/selena/transport -- compare dist/test/film.bin --draft --size 37 45 --samples 4
```

Key flags: `--size W H`, `--samples N`, `--bounces N`, `--fog RATE`, `--aperture MM` (`0` = pinhole), `--draft`, `--16`, `--exposure STOPS`, `--save-film`.

## Production rendering suite (`std.render`)

[`std.render`](/api/std.render) composes every building block into zero-allocation production modules:

| Module | Key exports & capabilities |
| --- | --- |
| `pathtrace.kd` | `StudioCamera`, `StudioMaterial`, `StudioScene`, `RenderConfig`, `FilmAovs`, `PickResult`, `CameraRay`, `RenderPixel` — OpenPBR 1.1.1, 4-hero spectral, TLAS+BLAS motion blur, Light Tree NEE/MIS, KTJ1 resumable tile journals, LPE AOVs, Cryptomatte IDs |
| `pipeline.kd` | `CgiConfig`, `DefaultCgiConfig`, `RenderCGITile`, `RenderCGI`, `ExportCgiOpenExr` — unified HDRI/sky + volume + guiding + adaptive sampling pipeline |
| `gpu_scene.kd` / `gpu_kernel.kd` | `PackStudioSceneForGpu`, `GpuSceneKernelWgsl`, `CpuReferenceTracePackedScene` — shared native/browser WGSL compute tracer + exact CPU reference |
| `gpu_trace.kd` | `PackGpuSceneBuf`, `GpuTraceDispatch`, `GpuTraceDispatchScene`, `CpuReferenceTraceChecked` — Vulkan compute path tracer runner |
| `restir.kd` | `Reservoir`, `RestirSurface`, `RestirLight`, `ResInit`, `ResUpdate`, `ResFinalize`, `RestirEvalRadiance` — ReSTIR DI & GI with pairwise defensive MIS and disocclusion rejection |
| `svgf.kd` | `SvgfParams`, `SvgfBuffers`, `SvgfDemodulate`, `SvgfTemporalAccumulate`, `SvgfEstimateVariance`, `SvgfAtrousStep`, `SvgfAdvanceHistory` — 1-spp interactive spatiotemporal denoiser |
| `guiding.kd` | `SdTree`, `SdTreeInit`, `SdTreeRecord`, `SdTreeRefine` — Müller et al. SD-Tree path guiding, Welford adaptive sampling, firefly clamping, A-Trous denoising |
| `envmap.kd` | `EnvMapBuild`, `EnvMapEval`, `EnvMapSample`, `EnvMapPdf`, `DefaultSkyParams` — equirectangular HDRI 2D CDF + Nishita atmospheric sky |
| `volume_transport.kd` | `VolumeMedium`, `PhaseDraine`, `SampleDraine`, `BlackbodySpectral`, `BlackbodyRgbACEScg`, `VolumeSampleSegment` — KVG1 NanoVDB delta/ratio tracking & random-walk SSS |
| `inverse.kd` | `InverseParamVec`, `DiffRig`, `DiffRenderPatch`, `DiffLossAndGrad`, `FitMaterialAndLight` — differentiable OpenPBR patch + pure-Kuda Adam optimizer |
| `farm.kd` | `FarmBuildManifest`, `FarmBuildManifestChunked`, `FarmAssignShard`, `FarmMergeJournals` — deterministic distributed tile scheduling & CRC32-verified KTJ1 journal merge |

## Related chapters

- [Camera and film](/docs/camera-and-film) — thin-lens `StudioCamera.aperture` setup and EXR export
- [Selena materials and volumes](/docs/selena-materials) — GGX, fibers, volumes, and OpenPBR BRDFs
- [Selena geometry and interchange](/docs/selena-geometry) — meshes and displacement fed into BVHs
- [3D scenes hub](/docs/scene3d) — Kuda's 3D stack overview
