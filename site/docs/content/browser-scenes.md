# Browser scenes

[[toc]]

Build an interactive WebGPU scene directly in Kuda with a warm ceramic box, a metallic sphere, and a floor that receives shadows. Drag to orbit, scroll or pinch to zoom, and Shift-drag to pan. On a focused canvas, arrow keys orbit, `+` and `-` zoom, and Home restores the camera.

When you compile with `--target=browser`, Kuda automatically swaps in its browser-bundled WebGPU modules (`stdlib/browser/*.kd` listed in `kudac/standalone/native.libs`) for `std.scene`, `std.scene3d`, `std.camera`, `std.render`, `std.openpbr`, and `std.water`. Native builds continue to use the pure-Kuda scene description and path-tracing libraries under `stdlib/`.

## Your first WebGPU scene

The complete [`examples/browser_scene/main.kd`](https://github.com/odvcencio/kuda/blob/main/examples/browser_scene/main.kd) program needs no shader files, no external packages, and no JavaScript boilerplate:

```kuda no_check
// Browser target example: build with kuda build --target=browser main.kd app.mjs
pkg main

import (
    std.scene
    x.browser
)

func main() {
    let world = scene.create(browser.Object.{  })
    scene.box(world, [-0.68, 0.55, 0], [1.1, 1.1, 1.1], "#e56d39")
    scene.sphere(world, [0.69, 0.64, 0], 0.64, browser.Object.{ color: "#29b8bb", metallic: 0.36, roughness: 0.24 })
    scene.floor(world, "#4c5264")
    scene.light(world, [1, 2, -1.4], [3, 5, 9], 5)
    scene.show(world)
}
```

Compile it to a single ES module containing the renderer, shaders, and camera WebAssembly module:

```sh
kuda build --target=browser main.kd app.mjs
```

Add an `index.html` next to `app.mjs` (the module creates a full-window canvas automatically):

```html
<!doctype html>
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Kuda studio</title>
<script type="module" src="./app.mjs"></script>
```

Serve both files over HTTP on `localhost` or HTTPS and open the page in a WebGPU-capable browser.

:::note
Browser bundles are capped at 1 MiB for emitted JavaScript output. Kuda automatically includes the browser scene runtime and camera WebAssembly module whenever you import `std.scene`, `std.scene3d`, `std.camera`, or `std.render`. `std.openpbr` and `std.water` are also `--browser=` bundled modules (`stdlib/browser/openpbr.kd` and `stdlib/browser/water.kd`).
:::

## Animate objects and handle pointer input

Keep the handle returned by `scene.box`, `scene.sphere`, or `scene.mesh`, and attach callbacks before calling `scene.show`:

```kuda no_check
// Browser callback snippet inside main() before scene.show(world).
let part = scene.box(world, [-0.68, 0.55, 0], 1.1, "#e56d39")
world.onTick = |seconds: f64, delta: f64| {
    part.rotation[1] += 0.4 * delta
}
world.onPointer = |event: browser.Value, ray: browser.Value| {
    if event.type == "pointerdown" {
        browser.Global().console.log(ray.origin, ray.direction)
    }
}
```

- `onTick` receives elapsed seconds and a frame delta capped at `0.1` seconds. The loop pauses automatically in hidden tabs.
- `onPointer` receives the original DOM event and a world-space pick ray (`ray.origin` and `ray.direction`). Return `false` to consume the event and prevent camera orbiting.
- Static scenes redraw only on input or resize. Call `scene.draw(world)` after mutating an object from an external callback.

## Bring your own indexed mesh

Each vertex contains 8 numbers: position `(x, y, z)`, normal `(nx, ny, nz)`, and texture coordinate `(u, v)`. Triangle indices use counterclockwise winding. You can pass ordinary arrays or typed arrays; Kuda copies and validates indices before selecting 16-bit or 32-bit index buffers.

```kuda no_check
// Browser mesh snippet using std.scene.
let triangle = scene.mesh(world, [
    -1, 0, 0,  0, 0, 1,  0, 1,
     1, 0, 0,  0, 0, 1,  1, 1,
     0, 1, 0,  0, 0, 1,  0.5, 0,
], [0, 1, 2], "#fdbe5b")
triangle.position[2] = 0.4
```

## Scene, camera, material, and display options

Pass options to `scene.create(browser.Object.{ ... })`:

| Setting | Meaning |
| --- | --- |
| Dimensions | World units are metres with +Y up. `box` takes center and full side lengths (or one scalar length). `sphere` takes center and radius. Rotations use XYZ radians. Scale components must be positive. |
| Framing | The initial camera fits transformed objects automatically. `scene.bounds(world)` returns `min`, `max`, `center`, and `radius`, excluding the optional floor. Set `floorY` to override floor height. |
| Floor | The default studio floor curves up into a camera-following backdrop. Pass `studio: false` for a stationary plane. Floors with material maps default to stationary. |
| Camera | Pass `eye`, `target`, `lens` (mm), `stop` (f-number), `focus` (metres), or `exposure` (stops). Focus defaults to the target distance. The live `world.camera` works with `std.camera`. |
| Materials | Pass a hex sRGB string or an object with `color`, `roughness`, `metallic`, `gloss`, `emission`, and UV `repeat`. `color` may also be a linear RGB triple. Boxes accept a `bevel` fraction in `[0, 0.49]`. |
| Texture maps | Set `textureSide` on the scene in texels. Each material can provide square RGBA8 `pixels` (sRGB) and linear RGBA8 `surface` maps (`normal.x`, `normal.y`, `roughness`, `metallic`). A neutral normal uses `128` in both channels. |
| Lighting | `sun` points toward the directional light; `intensity` scales its brightness. Pass `shadows: false` to disable the shadow pass or set `shadowSide` in pixels. Point lights take `(position, linearRGB, range)` — up to 256 lights can move per frame. Add up to eight `scene.spotlight` cones (`spotShadowSide`, `haze`) and up to 16 `scene.areaLight` strips sharing those 256 light slots. Use `scene.daylight` or an HDR `environment.map` for panorama lighting and reflections (`environment.filteredEnergy` opts into GPU filtering for the OpenPBR energy table). |
| Display | The default HDR film uses bloom and a lens model (`film.diffusion`, `film.halation`, `film.lut` with `scene3d.colorLut`). Pass `film: false` for a simpler display path. Provide an existing CSS-sized `canvas` or a caller-owned WebGPU `device` to integrate with another app. |
| Atmosphere & contacts | Set `environment.heightFog` (`base`, `halfHeight`, `density`, `color`) for exponential height fog, `causticBounds` to confine caustics to a world-space box, and `film.contactRadius` / `film.contactBounce` for tinted contact shadows. On lower-level `scene3d.createScene3D`, set `overlayReadsDepth: true` so custom `afterOpaque` overlays can sample scene depth. |

Add all objects, materials, and lights before calling `scene.show(world)`. `scene.show` returns a promise resolving to the ready scene (or `null` on error). Set `world.onError` to handle errors yourself; otherwise Kuda displays a diagnostic message on the page. Call `scene.destroy(world)` on teardown to release GPU allocations and event listeners without destroying a caller-supplied canvas or device.

## OpenPBR surface finishes (`std.openpbr`)

Give any material an `openPBR` property object to enable layered shading — rough diffuse, dielectric and F82 conductor specular, signed anisotropy, clearcoat, fuzz, and thin-film interference. Reuse one material object across multiple primitives to share its texture layer.

See [`examples/browser_openpbr/main.kd`](https://github.com/odvcencio/kuda/blob/main/examples/browser_openpbr/main.kd) to compare lacquer, brushed copper, and velvet side by side:

```kuda no_check
// Browser target example: lacquer, brushed copper, and velvet using OpenPBR inputs.
pkg main

import (
    std.scene
    x.browser
)

func main() {
    let world = scene.create(browser.Object.{ eye: [1.2, 1.52, 5.85], target: [0, 0.76, 0], lens: 42, floorY: 0 })
    let ink = browser.Object.{ color: "#162535", metallic: 0.38, roughness: 0.32 }
    let copper = browser.Object.{ openPBR: browser.Object.{
        base_color: [0.91, 0.48, 0.23],
        base_metalness: 1,
        specular_color: [1, 0.89, 0.75],
        specular_roughness: 0.32,
        specular_roughness_anisotropy: 0.65,
    } }
    let lacquer = browser.Object.{ color: "#126771", openPBR: browser.Object.{
        coat_weight: 0.93,
        coat_roughness: 0.11,
        coat_ior: 1.51,
        coat_darkening: 0.6,
        thin_film_weight: 0.41,
        thin_film_thickness: 320,
    } }
    let velvet = browser.Object.{ color: "#802335", openPBR: browser.Object.{
        base_diffuse_roughness: 0.62,
        specular_weight: 0.22,
        fuzz_weight: 0.82,
        fuzz_color: [0.87, 0.26, 0.32],
        fuzz_roughness: 0.58,
    } }
    let samples = [lacquer, copper, velvet]
    for i in 0..3 {
        let x = (i - 1) * 1.36
        scene.box(world, [x, 0.1, 0], [1.16, 0.2, 1.16], ink)
        scene.box(world, [x, 0.21, 0], [0.98, 0.02, 0.98], copper)
        scene.sphere(world, [x, 0.8, 0], 0.58, samples[i])
    }
    scene.floor(world, "#29303f")
    scene.light(world, [-2.35, 2.62, 1.3], [10, 8.4, 7.2], 7)
    scene.light(world, [1.84, 2.04, -1.35], [8, 11, 15], 6)
    scene.show(world)
}
```

Key OpenPBR browser behavior:

- Inputs follow the [OpenPBR Surface](https://academysoftwarefoundation.github.io/OpenPBR/) names. `base_color` and tint colors are linear RGB triples; `color` multiplies the base and defaults to white for OpenPBR materials.
- Omitted `base_color`, `specular_roughness`, or `base_metalness` fall back to the corresponding material map channel. Supply tangent-space normals in the first two channels of `surface` (or pass the packed map via `materials`).
- `thin_film_thickness` is in nanometres. Emission uses `emission_color * emission_luminance` in the scene's lighting units.
- Sky and reflection probes approximate layered materials with a single specular lobe.
- The opaque pass requires `geometry_opacity == 1` and zero `transmission_weight` and `subsurface_weight`. Unsupported active layers are rejected fail-closed before upload.

For lower-level `std.scene3d.createScene3D`, pass `openPBR` alongside `pixels` and `materials` with one property object per texture layer in atlas order (omitting the array keeps the metallic/roughness shader). The browser-bundled `std.openpbr` module also exposes `pack` (validates a property array) and `shader` (WGSL source for custom pipelines). Bind the packed buffer as read-only storage at group 0, binding 22; `opMaterial` resolves a layer and its map samples, and `opEval` evaluates the tangent-frame BRDF multiplied by π and the incident cosine (given unit view/light vectors with +Z along the normal and the squared sine of the light's angular radius).

Core offline OpenPBR 1.1.1 math lives in `std.selena` — see [Selena materials and volumes](/docs/selena-materials).

## Surface detail, brushed grain, decals, and atlases

Browser materials layer fine detail, directional relief, and painted decals without adding live triangles:

- **Fine surface detail (`material.detail`):** attach a square linear RGBA8 `surface` map (tangent normal XY, roughness shift, brightness) with `repeat` and `strength` (default `[8, 8]` and `1`).
- **Brushed grain & relief (`openpbr.bakeGrain`, `openpbr.bakeRelief`):** bake ridge directions (and optional alpha height `relief`) or triangle height patches into square linear grain tiles (`config.grains` / `material.grain`). `bakeGrain` accepts rectangular sources via `height` for decal relief workflows. Set `filterRelief: true` to record normal variance per mip level so distant ridges keep a wider highlight (one extra RGBA8 slice per distinct filtered tile).
- **Painted & projected decals (`material.decal`, `openpbr.bakeDecal`, `openpbr.bakeDecalLayers`):** paint straight-alpha sRGB decals with optional `roughness` and `metallic` overrides over base materials. `bakeDecal` projects multiple orthographic views onto a curved mesh with a size-indexed occluder grid to accelerate visibility tests; `bakeDecalLayers` pairs color and surface relief from the same winning view at each sample.
- **Mixed tile sizes:** active decals and grain maps may use distinct square side lengths; each distinct size gets its own texture array binding (staying within the device's `maxSampledTexturesPerShaderStage` limit), while single-size scenes keep the original bindings.
- **Per-instance UV atlases (`uvRects`):** in `std.scene3d`, attach a `Float32Array` of `[u, v, width, height]` rectangles per 80-byte instance row so one mesh and texture layer displays distinct labels across culling, reflections, and `std.render.pack`.
- **Window interiors (`material.interior`):** pass a room-box `pixels` map, `depth`, and optional `columns`/`rows` grid to project parallax interiors behind window frames in live views, planar reflections, and reflection probes.
- **Box occlusion & visibility bakes:** add `scene3d.occlusionShader()` to custom WGSL for textureless `boxOcclusion(point, normal, halfSize)` contact shadows under moving parts, or call `render.bakeVisibility(device, mesh, options)` to bake GPU cosine-weighted bent normals and ambient visibility onto rigid assemblies.

## Temporal antialiasing and motion blur (`film.temporal`)

Enable temporal filtering on the HDR film to stabilize subpixel edges and add shutter-based motion blur. See [`examples/browser_motion/main.kd`](https://github.com/odvcencio/kuda/blob/main/examples/browser_motion/main.kd):

```kuda no_check
// Browser temporal AA snippet with camera-cut history reset.
let motion = browser.Object.{ weight: 0.88, spread: 1, shutter: 0.46 }
let film = browser.Object.{ temporal: motion }
let world = scene.create(browser.Object.{ film: film })
```

Pass `temporal: true` to use defaults, or configure each field:

| Option | Default | Effect |
| --- | --- | --- |
| `weight` | `0.88` | Maximum fraction of previous frame kept (`0` to `0.97`). Lower it if lighting changes rapidly. |
| `spread` | `1` | Width of the 8-sample subpixel jitter pattern in pixels (`0` to `1`). `0` disables jitter. |
| `shutter` | `0` | Exposure as a fraction of the last frame interval (`0` to `1`). Blur is capped at 32 pixels. |
| `settle` | `false` | Refine a stationary view with nine samples, then stop drawing until the next input or resize (requires positive `spread`; automatic settling is disabled when `onTick` or `onEncode` is set, and refinement skips custom GPU hooks). |
| `reflections` | off | Enable screen-space reflections (`strength`, `distance`, `thickness`) by marching previous HDR history and falling back to the environment panorama or prefiltered probe at edges. Requires positive temporal `weight`, material maps, and a panorama or prefiltered probe; missing prerequisites fail initialization. |

For offline motion blur or multi-pose exposure, call `scene.expose(world, samples, poseFn)` (or `scene3d.exposeScene3D` at the lower level) to average 2 to 256 full linear-light renders into row-banded buffers sized for device limits.

After a camera cut, seek, or object teleport, import `std.scene3d` and call `scene3d.resetHistory(world.renderer)` before the next draw. The next frame starts with a centered sample and zero motion blur. Continuous motion needs no reset, and canvas resizes automatically allocate fresh history.

- Meshes with `motionExtent` can deform vertices between frames, so temporal history and blur are skipped on those pixels.
- A custom `afterOpaque` hook still draws into a single color target; its pixels inherit the underlying geometry's motion.
- Memory budget: roughly **24 extra bytes per pixel** for two HDR history textures and a motion texture (~84 MiB at 2560 × 1440), plus a copy of previous instance transforms, all kept on the GPU.

## GPU shallow-water reflections (`std.water`)

Import `std.water` (`stdlib/browser/water.kd`, `--browser=` bundled) to run a damped, linear shallow-water wave solver directly on the WebGPU device and feed its live slopes into a reflecting floor. See [`examples/browser_water/main.kd`](https://github.com/odvcencio/kuda/blob/main/examples/browser_water/main.kd):

```kuda no_check
// Browser water setup: share one WebGPU device between water.create and scene.create.
let field = water.create(device, browser.Object.{
    width: 256,
    height: 256,
    cell: 0.025,
    x: -3.2,
    z: -3.2,
    depth: 0.055,
    damping: 1.2,
})
let reflection = browser.Object.{ height: 0, water: field, strength: 2.4 }
let world = scene.create(browser.Object.{
    device: device,
    studio: false,
    floorY: 0,
    reflection: reflection,
})
scene.floor(world, browser.Object.{ color: "#123a44", roughness: 0.13, metallic: 0.28 })
world.onTick = |seconds: f64, delta: f64| {
    // Keep requesting frames while waves propagate.
}
world.onEncode = |encoder: browser.Value, seconds: f64| water.advance(field, encoder, seconds)
water.drop(field, 0, 0, 0.13, -0.014)
```

Water options passed to `water.create(device, options)`:

| Option | Default | Meaning |
| --- | --- | --- |
| `width`, `height` | `256`, `768` | Grid cell counts along X and Z (integers >= 2, within device limits) |
| `x`, `z` | `0`, `0` | Minimum corner of the water patch in metres |
| `cell`, `depth` | `0.028`, `0.018` | Cell spacing and mean water depth in metres |
| `hz`, `damping` | `120`, `1.6` | Fixed solver steps per second and exponential decay rate (`0` disables decay) |
| `batchTicks` | `1` | Maximum ticks per `stepBatch` call, from 1 to 12. Each slot reserves 2 KiB for contacts. |

:::warning
Creation enforces the CFL stability condition: keep `9.81 * depth / (cell * hz)² < 0.5`. If you shrink `cell` or increase `depth`, raise `hz` or `water.create` rejects the configuration.
:::

Choose one clock per field:

- **Scene clock:** Call `water.drop(field, x, z, radius, height)` for each contact and `water.advance(field, encoder, elapsedSeconds)` inside `world.onEncode`. After a pause, at most 12 ticks run per frame, applying queued contacts on the last tick. A full queue returns `false` from `drop`.
- **Simulation clock:** Call `water.step(field, encoder, impacts)` once per tick with a `Float32Array` of up to 128 `(x, z, radius, height)` tuples. Submit the command buffer before the next call because the field reuses its upload buffer.

For two ticks per draw, set `batchTicks: 2` in `water.create`. Call `water.stepBatch(field, encoder, [rain, footfall])` with one `Float32Array` per tick, oldest first. Each array can hold up to 128 contacts. An empty array advances the waves without a new impact. Kuda validates all inputs before recording the ticks in one compute pass. Submit the encoder before the next step or batch on that field.

Custom shaders can sample `field.view` (an `rgba16float` texture holding X slope, Z slope, height in metres, and vertical speed in m/s) using `field.bounds` (`minX`, `minZ`, `spanX`, `spanZ`). When tearing down, destroy in reverse dependency order: `scene.destroy(world)`, then `water.destroy(field)`, then `device.destroy()`.

## Trace a still inside the live canvas

Import `std.render` in the same browser module. After the first draw, call `render.capture` to path trace the current pose directly into the canvas:

```kuda no_check
// Browser still-capture call after scene.show(world) has drawn once.
let done = browser.Await(render.capture(world, browser.Object.{ samples: 64, bounces: 3 }))
```

- Defaults are `samples: 32` and `bounces: 2`.
- Point lights are copied directly; the studio sun is approximated as a distant square area light. Pass `lights` to override both with custom point or area lights.
- Focus distance and aperture come from `world.camera` (pass `aperture: 0` for a pinhole).
- For dynamic meshes, the tracer reads vertices, poses, and lights from the same GPU snapshot (`renderer.snapshot(scene)`) without touching CPU buffers.
- **Traced surface & OpenPBR layers:** by default (`textured: true`), stills sample instance UV rectangles, decal pigment and finish, fine detail, grain relief, and opaque OpenPBR layers at every bounce (matching brushed and coated highlights in reflections). Pass `textured: false` to trace packed materials only.
- **Scrambled Sobol sampling:** pass `sampling: "sobol"` (and optional `seed`) to spread samples evenly across pixels, lens, and lights for fine edges and shallow focus; `"independent"` stays the default.
- **Guided denoiser:** pass `denoiser: "guided"` (with `denoise` in `[0, 1]`, default `0.05`) for a display-only filter guided by first-hit depth, normal, color, and finish (8 extra GPU bytes per pixel; accumulated HDR light stays raw). Single-sample captures fall back to the default `"range"` filter.
- **Multi-scale diffusion bloom:** set `bloom` on `capture` or `photo` (`0` to `4`, default `0.13`) to soften bright highlights through a half-resolution mip chain (~22 MiB extra GPU memory at 3840 × 2160; `bloom: 0` skips those passes and their storage). Bloom leaves EXR output unchanged. The standalone `render.printShader()` keeps its two bindings with a compact 7 × 7 filter.
- **High-resolution targets:** pass a caller-owned single-sample 2D `target` texture larger than the live canvas (same aspect ratio and format). Light buffers split into horizontal bands automatically (tunable via `rowsPerBuffer`) so large captures stay within per-binding limits while keeping the live frame unchanged.
- **Thin glass panes:** pass `panes: [{ mesh, ior, tint }]` (`ior` in `[1, 3]`, default `1.5`; linear RGB `tint` in `[0, 1]`) to trace thin parallel sheets outside opaque meshes, summing reflections and straight-through tinted transmission (up to 16 crossings).
- Pause animation and camera input while capturing, and await the returned promise before starting another capture or destroying the scene.

## Related chapters

Five live 1440p WebGPU browser benchmarks — **Dock 07**, **High Pass**, **Whitecaps**, **Cut Glass**, and **Tidal Lock** — run directly in the browser with no external assets via `bench/scene3d/live/preview`. Post-`v0.26.0` on `origin/main` (`fb025dea` / `#733` and `1abb4dc8` / `#734`), all five export downloadable WebGPU pass `pprof` profiles inspected with `kuda pprof top --focus NAME`.

- [Profiling, facts & replay](/docs/profiling-and-replay#profile-webgpu-render-and-compute-passes) — capturing and inspecting WebGPU pass `pprof` profiles (`std.gpu.pprof`)
- [3D scenes hub](/docs/scene3d) — packetized `std.scene3d` updates and KGPU v2 replay
- [Camera and film](/docs/camera-and-film) — `std.camera` rig, WebAssembly bridge, and `std.color`
- [Selena pass graphs](/docs/selena-graphs) — full multi-pass `--target=webgpu` graphs
- [Selena materials and volumes](/docs/selena-materials) — OpenPBR 1.1.1 math and MaterialX export
- [3D and Selena cookbook](/docs/cookbook-3d-selena) — task-focused browser and native recipes
