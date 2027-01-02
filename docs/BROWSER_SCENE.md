# Your first WebGPU scene

Build a scene in Kuda with a warm ceramic box, a metallic sphere and a floor that receives shadows. Drag to orbit, scroll or pinch to zoom, and Shift-drag to pan. On a focused canvas, the arrow keys orbit, + and − zoom, and Home restores the camera.

The [example](../examples/browser_scene/main.kd) is the whole app. The browser target selects the WebGPU builder for `std.scene`. Native code continues to use the [scene description API](../stdlib/scene.kd).

```kuda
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

## Run the example

1. Save the example as `main.kd` in an empty folder. Run this command in that folder. The installed compiler includes the renderer and camera, including the camera's WebAssembly code, in `app.mjs`.

   ```sh
   kuda build --target=browser main.kd app.mjs
   ```

2. Add an `index.html` beside `app.mjs`. The module creates a full-window canvas.

   ```html
   <!doctype html>
   <meta name="viewport" content="width=device-width,initial-scale=1">
   <title>Kuda studio</title>
   <script type="module" src="./app.mjs"></script>
   ```

3. Serve `index.html` and `app.mjs` with a static server. Open the page in a WebGPU browser over HTTPS or on [localhost](http://localhost:3131/).

## Move an object and respond to a pointer

Keep the object returned by a primitive or mesh call. Set the hooks before calling `scene.show`. For example, replace the box call with these lines.

```kuda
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

The clock reports elapsed seconds and a frame step capped at 0.1 seconds. It pauses in hidden tabs. The pointer hook receives the original event and a world-space ray. Return `false` to consume the event. A static scene redraws only on input or resize. Call `scene.draw(world)` after changing an object from another callback.

## Make a tap disturb a reflection

Run the [water example](../examples/browser_water/main.kd) with the same build command. Tap the floor or drag to orbit the sculpture. The point under the pointer stays in world coordinates as the camera moves.

Import `std.water` and pass the same WebGPU device to the field and the scene. The example puts a 6.4 m square of water around the origin. At 256 cells per side, each cell spans 2.5 cm.

```kuda
let field = water.create(device, browser.Object.{ width: 256, height: 256, cell: 0.025, x: -3.2, z: -3.2 })
let reflection = browser.Object.{ height: 0, water: field }
let world = scene.create(browser.Object.{ device: device, studio: false, floorY: 0, reflection: reflection })
scene.floor(world, browser.Object.{ color: "#123a44", roughness: 0.13 })
world.onTick = |seconds: f64, delta: f64| {
    // Keep requesting frames while the waves travel.
}
world.onEncode = |encoder: browser.Value, seconds: f64| water.advance(field, encoder, seconds)
water.drop(field, 0, 0, 0.13, -0.014)
```

Add objects to reflect and call `scene.show(world)`. Set `onEncode` before showing the scene. The renderer calls it after uploading the pose and lights, before culling or drawing. Record compute work on the supplied encoder. The renderer finishes and submits it. The hook survives canvas resizes.

The last line queues a 14 mm depression at the origin with a radius of 13 cm. The [water reference](WEB_AND_GFX3D.md#simulate-ripples-on-a-reflecting-plane) explains how to set the depth and rate. When removing this scene, call `scene.destroy(world)`, then `water.destroy(field)`. Release your device after its last user is gone.

## Keep caustics inside a pool

Define a world-space box around the water. Light can scatter along the part of the view ray inside the box. A wall beyond the box stays free of the moving pattern.

```kuda
let pool = browser.Object.{ min: [-3.2, -1, -3.2], max: [3.2, 0, 3.2], feather: 0.15 }
let world = scene.create(browser.Object.{ caustics: 0.8, causticBounds: pool, sun: [-0.4, 0.9, 0.1] })
```

The coordinates and `feather` are in metres. Each minimum must be below its maximum. The light fades inward from each face over 10% of the shortest side by default. Set `feather` to zero for a hard boundary or up to half the shortest side for a softer transition.

With `std.scene3d`, set `config.caustics = true`, set `config.causticBounds` to the same box and supply the intensity in `frame[67]`. Leave the bounds out for an unbounded effect. The pattern uses the renderer’s traveling waves. It runs independently of any `std.water` simulation.

## Inspect a model in Kuda Studio

[Build the studio example](../examples/browser_model/main.kd) with the same [HTML page and server](#run-the-example). From the repository root, run

```sh
kuda build --target=browser examples/browser_model/main.kd app.mjs
```

The page starts with two material samples. Choose **Open GLB** or drop a [supported GLB](#open-a-binary-gltf-model) on the page. The file stays in your browser. To open a model from the same origin on startup, add `<meta name="kuda-model" content="./model.glb">` before the module script.

1. Orbit the model, click to focus and adjust the lens. Rotate the lights to check highlights along the silhouette.
2. Choose **Bake indirect light** to preview reflected light in the live view. Changing the lights clears the bake. Stills trace their own light paths.
3. Choose **Render still**. To inspect bounced light, tick **Separate direct and indirect light** before rendering. Switch to **Normals** and choose **Split view** to compare the surface directions with the finished image. Drag the divider or focus it and use the arrow keys.
4. **Save PNG** saves the selected [inspection view](#inspect-a-photo) or the beauty image. **Beauty EXR** saves the filtered, linear RGB of the beauty image. With light separation, **Light EXR** saves the unfiltered beauty image and [both light layers](#separate-direct-and-indirect-light) in one file. The divider only changes what you see on screen.

You can return to **Live** and adjust the next shot while keeping the previous still. The page holds one still at a time. Save it before completing a new render or opening another model.

## Open a binary glTF model

Give `scene.addGLB` the bytes of a self-contained [glTF 2.0](https://registry.khronos.org/glTF/specs/2.0/glTF-2.0.html) file. The example takes a file from a browser file picker. You can also pass a `Uint8Array` or the `ArrayBuffer` from your own request.

```kuda
import (
    std.scene
    x.browser
)

func preview(file: browser.Value) {
    let world = scene.create(browser.Object.{ studio: true, controls: true })
    let data = browser.Await(file.arrayBuffer())
    let model = browser.Await(scene.addGLB(world, data, null))
    browser.Global().console.log(model.triangles, model.materials, model.images)
    scene.floor(world, "#434448")
    return browser.Await(scene.show(world))
}
```

Call `addGLB` before `show`. The last argument can be `browser.Object.{ scene: 1 }` to choose a scene by its zero-based index. Otherwise Kuda uses the file's default scene or the first one. The loader makes no network requests. A failed read or decode leaves the scene and its texture size unchanged.

Each entry in `model.objects` is a regular scene object. It has the source `name`, `node` index and `primitive` index. Kuda combines parent transforms, bakes scale and rotation into the mesh, and leaves translation in `position`. Instances with the same orientation and scale share geometry. Replacing one object's material is local to that object. Editing a shared material affects all its users. The triangle count includes instances.

The loader reads static, opaque triangle meshes with one embedded binary buffer. It accepts interleaved positions, normals, unsigned indices and floating-point or normalized integer UVs. It creates flat normals when the file omits them. Kuda derives the tangent frame from the UVs. It uses the scene's filtering and face handling. Authored tangents, ambient occlusion maps, cameras and lights do not transfer.

Embed PNG or JPEG textures. When resizing, Kuda averages base color in linear light and stores it as sRGB. Normal, roughness and metalness use the raw channels. The maps must repeat and share one UV set and one texture transform. On browsers without PNG support in `ImageDecoder`, use opaque PNGs. Canvas conversion can lose RGB under transparent pixels, so the loader rejects those images.

Kuda maps constant clearcoat, index of refraction and emission strength to OpenPBR. It accepts `KHR_texture_transform`, `KHR_materials_clearcoat`, `KHR_materials_ior` with an index of at least one and `KHR_materials_emissive_strength`. The loader rejects other required extensions, skins, animation, sparse accessors, morph targets, vertex colors, transparent materials, emission maps and textured coats.

Choose `textureSide` on the world before loading multiple files. Otherwise the first textured import sets it to the largest image dimension up to 2048. The loader resizes maps to that square. The largest supported side is 4096. A file can hold up to 256 MiB. Each source image can have up to 16,777,216 pixels. Each import allows 4,194,304 vertices and the same number of triangles including instances. Device limits also apply when you show the scene.

## Frame the subject for a still

After `scene.show`, move the camera to fit the current pose. For an 8% margin on each side, use 84% of the width or height.

```kuda
scene.frameSubject(world, 0.84)
scene.draw(world)
```

Choose a fraction greater than zero and at most one. The camera keeps its viewing direction, roll, lens and shift. It centers the shot between the side planes and focuses halfway between the nearest and farthest subject depths. The fit uses the current viewport and transformed, indexed triangles. It ignores the optional floor and unused vertices.

The near clip plane or the minimum focus distance can leave a wider margin. If the subject would cross the far clip plane, the call fails and keeps the camera pose. The fit visits the triangle indices once. Call it when framing a shot or after changing the model.

## Bring your own mesh

Each vertex contains position XYZ, normal XYZ and UV. Indices form counterclockwise triangles. Use number arrays or typed arrays. Kuda copies them and checks the indices before choosing 16 or 32 bits.

```kuda
let triangle = scene.mesh(world, [
    -1, 0, 0,  0, 0, 1,  0, 1,
     1, 0, 0,  0, 0, 1,  1, 1,
     0, 1, 0,  0, 0, 1,  0.5, 0,
], [0, 1, 2], "#fdbe5b")
triangle.position[2] = 0.4
```

## Reduce distant meshes

Give a dense model a second mesh for distant views. Set it once per shared geometry before `scene.show`. Each instance switches independently as it moves.

```kuda
let g = model.objects[0].geometry
g.lod = scene.simplify(g, 48)
```

The second argument is a radius in pixels from 1 to 32768. The camera uses the smaller mesh only when the projected box around the model's local origin fits that radius along both axes. After a close view the box must shrink below seven eighths of the limit to switch back. Shadows and reflections keep the original mesh. Traced photos use it by default. Smaller radii delay the switch and allow a coarser mesh.

`scene.simplify` runs on the CPU. It contracts short edges while preserving open boundaries and the two sides of split UV and normal seams. It returns `null` if it can't cut at least 10% of the triangles. Both meshes use memory, so start with dense objects repeated across the scene. Check the change in motion, especially on small glossy objects and fine patterns. Leave `g.lod` unset to keep the original at every distance.

### Stream a large mesh into a fixed GPU cache

For a landscape or a scan that fills the view, give each region its own level of detail. Set this once on the shared geometry before calling `scene.show`.

```kuda
let g = terrain.geometry
let budget = browser.Object.{ triangles: 1024, pages: 31, perFrame: 2, errorPixels: 4 }
g.clusters = scene.clusterMesh(g, budget)
```

The builder groups nearby triangles and simplifies pairs of regions. It preserves open edges and split UV and normal seams so a coarse region can meet a finer one. It returns `null` for a mesh that already fits in one leaf or cannot be reduced enough. In that case the renderer uses the original mesh. Choose either `clusters` or `lod` per mesh. Instances can move and rotate. Meshes with streaming vertex updates (`motionExtent`) need the regular path.

The GPU always has a coarse version of the whole object. On each draw it tests each instance’s regions against the camera frustum and requests more detail where projected error is largest. It draws the parent until both children arrive. This keeps the surface covered on a camera cut. A full cache can leave some visible regions above the requested error. Shadows, probes and planar reflections use the stable root unless a height map provides a finer overview. Offline tracing uses the original vertices.

| Option | Default | Meaning |
| --- | --- | --- |
| `triangles` | 1024 | Maximum triangles per leaf, from 64 to 16384. A parent may need more triangles to preserve its border. |
| `pages` | 31 | Odd number from 3 to 1023, including the pinned root. The renderer reserves at most one slot per tree node. |
| `perFrame` | 2 | Maximum sibling pairs uploaded per mesh per frame, from 1 to 32. |
| `errorPixels` | 4 | Projected vertex travel that triggers refinement, from 0.01 to 32768 pixels. Smaller values request finer detail. |

For larger inputs, move the build to a dedicated worker. Save this entry point as `cluster.kd` and compile it with `kuda build --target=browser cluster.kd cluster.mjs`.

```kuda
pkg main

import (
    std.scene
)

func main() {
    scene.clusterWorker()
}
```

Serve the module from the same origin as the page. Replace the synchronous call in an async browser function with this one.

```kuda
g.clusters = browser.Await(scene.clusterMeshAsync(g, budget, "./cluster.mjs"))
```

The worker gets a copy and transfers its result back. Set `budget.signal` to an `AbortSignal` to cancel a build. Keep the input arrays unchanged until the promise settles. Treat a completed hierarchy and its arrays as immutable while in use. The renderer keeps the whole hierarchy in CPU memory for later uploads. It does not fetch parts of the mesh from a server.

Terrain pages with the same grid pattern share one immutable index array. When you transfer a tree from your own worker, pass `scene.clusterBuffers(tree)` as the transfer list. It returns each backing buffer once, including the overview. The built-in `scene.clusterWorker` already does this. Transferring the buffers detaches them on the sending side.

### Stream a height map

For a regular landscape, use `scene.terrain`. Here a sample is one meter from its neighbors. The 257 × 257 samples cover a square 256 meters across, centered at the origin.

```kuda
let env = browser.Global()
let heights = browser.New(env.Float32Array, 257 * 257)
for row in 0..257 {
    for col in 0..257 {
        heights[row * 257 + col] = 12 * env.Math.sin(col / 24) * env.Math.cos(row / 30)
    }
}
let ridge = scene.terrain(world, heights, 1, "#b7aa98")
let g = ridge.geometry
g.clusters = scene.clusterMesh(g, browser.Object.{ pages: 63, overview: 128 })
```

For direct use with `std.scene3d`, `scene.heightfield(heights, spacing)` returns the same geometry without adding an object. It includes positions, smooth normals, UVs, indices and `heightSpacing`. Pass that geometry to either cluster builder. The worker example above also works for terrain.

Use a square, row-major `Float32Array` of finite heights with 2, 3, 5, 9, 17, 33, 65, 129, 257, 513 or 1025 samples per side. Columns go along +X, rows along +Z and height along +Y. The spacing is positive and uses the same unit as height. Generate the mesh again after editing heights so the normals follow the surface.

The builder samples the interior at successively wider intervals and keeps every sample along each page edge. A coarse page can meet the original triangles without opening a crack. It checks the lattice, UVs and triangle order before using this method. For a mesh with holes or a different chart, pass only `vertices` and `indices` to the general builder.

Shadows, probes and planar reflections use a fixed overview so they can retain ridges that the coarsest camera page misses. Set `overview` to the desired number of cells per side, a power of two from 16 through 512. The default is 256. The builder caps this at half the original cell count and skips the extra mesh when the root already has comparable detail. Set `overview: 0` to keep only the root for those views.

To reduce CPU memory, set `reuseVertices: true` in the options for `scene.clusterMesh` or `scene.clusterMeshAsync` on a heightfield. The root and overview keep their vertices. Child pages refer to the original grid by sample offset. Keep that grid unchanged while the renderer uses it. As pages arrive, the renderer gathers their vertices into one reusable staging buffer. This adds CPU work on uploads. Leave the option off to store a separate vertex array on each page.

[Run High Pass in the browser](https://kuda.m31labs.dev/benchmarks) to see the terrain stream in as the camera moves. Save the JSON to inspect GPU geometry bytes, page transfers and frame times. The [local preview](../bench/scene3d/live/README.md#fly-over-high-pass) lets you compare the same three shots with all two million triangles resident.

With the preview running, open the [camera cut check](http://localhost:3131/?terrain&check). It counts pixels that change while loading ahead and after each cut. Compare [the same shots without prefetching](http://localhost:3131/?terrain&check&prefetch=0).

### Load geometry before a camera cut

If you know where the next shot starts, use `std.scene3d` to prepare that view while the current one still draws. Set `prefetchPages: 96` in the renderer configuration. This reserves up to 96 additional slots per clustered mesh. Choose an even count from 0 to 1,022. Each mesh caps its reserve at `pages - 1`. The default of 0 disables prefetching.

```kuda
// Once before the cut, while you keep rendering the current camera.
camera.applyCamera(nextCamera, nextFrame)
scene3d.prefetchGeometry(renderer, nextFrame)

// At the cut, before drawing the first frame of the next shot.
scene3d.activateGeometry(renderer)
scene3d.resetHistory(renderer)
```

The renderer copies the view and projection matrices from the first 32 floats of the frame. It uses the current viewport and object transforms. The two views share a page until one replaces it. Only the current view draws. It gets first use of each mesh’s `perFrame` upload budget.

Activation promotes the pages that have arrived without waiting for the GPU. If the reserve fills, the current shot can still refine and the next shot may need more uploads after the cut. Passing a new frame replaces the prediction. Call `scene3d.prefetchGeometry(renderer, null)` to cancel it.

### Check the cache size

Read `world.geometryPages` after `scene.show`, or `renderer.geometryPages` with `std.scene3d`. The report is present only if the scene has clustered meshes. Read it again after a resize.

| Field | What it counts |
| --- | --- |
| `capacity`, `resident` | Slots in the current view across all clustered meshes and slots currently filled |
| `uploads`, `evictions` | Pages sent to the GPU, including roots and prefetches, and pages replaced in the current view |
| `prefetchPages`, `prefetchUploads` | Extra slots reserved across all clustered meshes and uploads for the next view, when enabled |
| `cuts`, `prefetchRestarts` | Predictions activated and times a mesh restarted a prediction to free space for the current view |
| `samples` | Completed batches of GPU feedback |
| `bytes` | Bytes reserved for GPU vertices and indices, including terrain overviews and prefetch slots |
| `overviewBytes` | Portion of `bytes` reserved for fixed terrain overviews |
| `stagingBytes` | CPU bytes reserved for the largest page that reads from the source grid. All meshes in one renderer share this buffer. |
| `uploadBytes` | Total vertex and index bytes sent to the GPU, including the overview, the root and any shared index patterns |
| `sourceBytes`, `hostBytes` | Bytes in the original mesh arrays and in the extra hierarchy arrays. The hierarchy counts each shared typed array once |

These byte counts exclude metadata and draw buffers. Compare `bytes` with `sourceBytes` before choosing a cache size. A small mesh can cost more to page than to keep whole. If feedback fails, `failed` becomes true and rendering continues with the current pages.

### Spend spare GPU time on geometry

Set a GPU time target before `scene.show` to keep more detail in lighter views.

```kuda
let world = scene.create(browser.Object.{ gpuBudgetMs: 6.5 })
```

Choose a target in milliseconds from 0.1 to 1,000. Leave room for the browser and other work. For instance, 120 Hz gives the whole frame 8.33 ms. A GPU target of 6.5 ms reserves some of that time. The renderer keeps submitting frames at the application's pace.

The renderer measures groups of four GPU frames. It uses the third shortest time to ignore one isolated spike. Under light load it gradually shrinks the switching radius of meshes made by `scene.simplify`. A missed target restores the full radius. The controller waits for a cheaper view before retrying a costly increase in detail. For clustered meshes it scales the pixel threshold down to as little as one eighth of `errorPixels` when time permits. It never exceeds the radius you chose. Resolution, materials, lighting and shadows stay fixed. The low-level `std.scene3d` setting is `config.gpuBudgetMs`. Set `lod.stable: true` to include an authored alternate mesh in this policy.

Read `world.timing` after showing the scene, or `renderer.timing` with `std.scene3d`. It reports `targetMs`, `available`, `samples`, `gpuMs` (initially `null`) and `radiusScale`. For a two-level mesh, 0 keeps the original and 1 permits the full switching radius. For a clustered mesh, the multiplier on `errorPixels` is the larger of `radiusScale` and 0.125. Read it again after a resize. The measurement covers the scene's GPU passes. It excludes CPU work and presentation. The renderer keeps drawing while a readback is pending, so some frames go unmeasured.

This setting is off by default. Kuda requests WebGPU's `timestamp-query` feature when available. If you supply a device, request that feature when creating it. Without it, `available` is false and meshes use their original switching radius.

## Choose how it looks

| Setting | Meaning |
| --- | --- |
| Dimensions | World units are metres. Y points up. A box takes a center and full side lengths or one length. A sphere takes a center and radius. Rotations use XYZ radians. Scale components must be positive. |
| Framing | The initial camera fits the transformed objects. `scene.bounds(world)` returns `min`, `max`, `center` and `radius`, excluding the optional floor. Set `floorY` to override its height. |
| Floor | The studio floor curves up into a backdrop that follows the camera. Choose `studio: false` for a stationary plane. Floors with material maps default to the stationary plane. |
| Camera | Pass `eye`, `target`, `lens` in mm, `stop`, `focus` in metres or `exposure` in stops to `scene.create`. Focus defaults to the target distance. The live `world.camera` works with `std.camera`. |
| Materials | Use a hex sRGB string or an object with `color`, `roughness`, `metallic`, `gloss`, `emission` and UV `repeat`. Color can also be a linear RGB triple. Boxes accept a `bevel` fraction from 0 to 0.49. |
| Maps | Set the scene's `textureSide` in texels. Each material can supply square RGBA8 `pixels` in sRGB and a linear RGBA8 `surface` map with tangent normal X and Y, roughness and metallic. A neutral normal uses 128 in both channels. |
| Lighting | `sun` points toward the directional light. `intensity` controls its brightness. Pass `shadows: false` to skip the shadow pass or set `shadowSide` in pixels. Point lights take position, linear RGB intensity and range. Up to 256 lights can move. |
| Display | The default HDR film uses bloom and a lens model. Pass `film: false` for a simpler display path. Supply an existing CSS-sized `canvas` or a caller-owned WebGPU `device` to integrate with another app. |

Add objects, materials and lights before showing the scene. `scene.show(world)` returns a promise for the ready scene or `null` after an error. Assign `world.onError` to handle errors yourself. Otherwise Kuda shows a message on the page. Call `scene.destroy(world)` when removing the scene. It releases GPU resources and event handlers, and preserves a caller-supplied canvas or device.

At startup, `scene.show` asks WebGPU to compile the material pipelines together. It waits for the whole set before the first draw. If you destroy the world while it loads, the promise resolves to `null` and the scene stays closed.

If you manage your own WebGPU device and canvas, use `let renderer = browser.Await(scene3d.createScene3DAsync(device, context, config))` with `std.scene3d`. It accepts the same config as `scene3d.createScene3D` and rejects on a material compilation error. The synchronous function remains available. Both paths use the same material and texture bindings.

## Add fine surface detail

Use a second texture scale to put fine grooves over a painted surface. The grooves follow the base UVs as the object turns. They fade as the camera moves away.

```kuda
let env = browser.Global()
let lines = browser.New(env.Uint8Array, 32 * 32 * 4)
for i in 0..1024 {
    let cut = i % 8
    let slope = if cut == 0 { 106 } else if cut == 2 { 150 } else { 128 }
    let tone = if cut == 1 { 89 } else { 133 }
    lines.set([slope, 128, 128, tone], 4 * i)
}
let grain = browser.Object.{ surface: lines, repeat: [6, 3], strength: 0.85 }
let world = scene.create(browser.Object.{ textureSide: 32 })
scene.box(world, [0, 0, 0], [2, 1, 0.5], browser.Object.{ color: "#cd8c48", detail: grain })
scene.show(world)
```

Supply a square linear RGBA8 array matching `textureSide`. Each channel is neutral at 128. Red and green encode the X and Y components of a tangent-space normal. Blue shifts roughness. Alpha changes the brightness of the base color. Values below 128 darken it and values above 128 brighten it. The base map keeps its metalness. Explicit OpenPBR base color and specular roughness override their respective map channels.

`detail.repeat` counts repeats along each axis of the base texture. It defaults to `[8, 8]` and each value can range from 0.001 to 65536. Set `strength` from 0 to 1, with 1 as the default. Materials using the same detail array share one texture layer.

With `std.scene3d`, place the detail map in a separate layer of `config.materials` and set `config.details` to an array of entries like `browser.Object.{ layer: 0, source: 1, repeat: [6, 3], strength: 0.85 }`. Each base layer can have one detail source. The live camera and textured stills sample the detail map. Planar mirrors and reflection probes use the base maps.

### Keep detail the same size on floors and cliffs

Set `worldSize` to the width of a square tile in world units. The renderer samples the tile along three axes and blends the results using the surface normal. This triplanar mapping keeps texture scale on a steep wall even if the UV chart is stretched or missing.

```kuda
let detail = browser.Object.{ surface: stone, worldSize: 2, strength: 0.6 }
scene.terrain(world, heights, 0.25, browser.Object.{ color: "#827a71", detail: detail })
```

Here `stone` is a seamless linear RGBA8 map matching the scene's `textureSide`. Its normal channels tilt the surface toward increasing texture coordinates. The X-facing projection uses Z and Y, the Y-facing projection uses X and Z, and the Z-facing projection uses X and Y. Roughness and brightness use the same blend. The base material still uses the mesh UVs.

Choose `worldSize` from 0.0001 through 1,000,000. It fixes the pattern to the world. A moving object slides through the texture. Use `repeat` for detail that travels with the object. Omit both `repeat` and `seed` on a projected layer. With `std.scene3d`, set `worldSize` on the matching `config.details` entry. The live camera and textured stills each sample the three projections.

### Vary a repeated surface

Set `detail.seed` to break up visible rows of dents, flecks or pores. Start with a seamless tile. Kuda blends translated copies of it, keeping the normal directions in the same UV frame. A given seed produces the same pattern as the camera moves.

```kuda
let copper = browser.Object.{
    color: "#c77d4f",
    metallic: 0.86,
    roughness: 0.36,
    detail: browser.Object.{ surface: pores, repeat: [24, 8], strength: 0.6, seed: 91267 },
}
let world = scene.create(browser.Object.{ textureSide: 128 })
scene.sphere(world, [0, 1, 0], 1, copper)
scene.show(world)
```

Here `pores` is a 128 × 128 detail map in the format above. Choose an integer seed from 0 to 4,294,967,295. Seeded maps need whole repeats, with at most 65,536 texels per axis after repetition. The pattern wraps at the edge of the base texture. Leave the seed unset for features that must line up, such as machined grooves.

At a grazing angle, one pixel can cover several rows of a texture while still resolving adjacent columns. The live renderer and tracer use the source mipmaps to filter along the longer direction. This keeps detail like wood grain visible on a receding surface. Seeded detail still fades when both directions become too fine. If you disable mipmaps, it fades as soon as either direction becomes too fine.

For a close-up that covers much of the screen, try adding `detailPages: browser.Object.{ capacity: 64, perFrame: 4 }` to `scene.create`. The GPU remembers 128 × 128 patches of seeded detail and fills up to four patches per frame. Until a patch arrives, the shader computes the same texels directly. Traced photos always compute them directly. No CPU readback or texture downloads are needed.

If all the patches fit, Kuda fills them once in order. A smaller cache responds to requests from each view. When many surfaces overlap, try `prepass: true` with the smaller cache. This moves requests to the depth pass so the GPU can skip expensive lighting on covered surfaces. The extra geometry pass can cost more than it saves in an open view.

The cache is off by default. An empty settings object uses the values above. Set `capacity` from 1 to 256 and `perFrame` from 1 to the smaller of 32 and `capacity`. Each slot costs about 65 KiB including its filtering border. All seeded materials share the pool. Their combined layout can cover up to 262,144 virtual pages. The cache adds scheduling work and may cost more than direct shading for small objects or fast cuts. With `std.scene3d`, use the same settings on `config.detailPages` and set `seed` on each chosen entry in `config.details`.

## Paint a decal on a material

Give a metal case a painted band without changing the mesh or increasing the resolution of every texture. This example adds a matte diagonal stripe over the finish. The stripe follows the mesh UVs.

```kuda
let env = browser.Global()
let side = 1024
let ink = browser.New(env.Uint8Array, 4 * side * side)
for y in 0..side {
    for x in 0..side {
        if (x + y) % side < 144 {
            ink.set([245, 164, 47, 255], 4 * (y * side + x))
        }
    }
}
let stripe = browser.Object.{ pixels: ink, roughness: 0.72, metallic: 0 }
scene.box(world, [0, 0.5, 0], 1, browser.Object.{ color: "#354552", metallic: 1, decal: stripe })
```

Supply straight-alpha sRGB RGBA8 pixels in a square `Uint8Array` or `Uint8ClampedArray`. Alpha controls ink coverage. At full coverage the ink keeps its own color, even on a tinted object. Transparent pixels reveal the original material. The renderer premultiplies in linear light before filtering, so colors hidden in transparent texels stay hidden at a distance.

Set `strength` from 0 to 1 and `repeat` to two scale factors between 0.001 and 65536. They default to 1 and `[1, 1]`. Each optional `roughness` or `metallic` value ranges from 0 to 1 and replaces the corresponding base property under the ink. Omit a value to inherit it. Grain and normal detail remain visible through the paint.

For `std.scene3d`, use `config.decals = [browser.Object.{ layer: 0, pixels: ink, roughness: 0.72, metallic: 0 }]`. Use at most one decal per base layer. Provide `config.materials` when setting either finish property. Decals can have different side lengths, independent of the base and grain maps. Mipmaps account for the full texel area even when a level has an odd side length. Reusing the same typed array shares one texture slice.

Give a close-up object a larger tile without enlarging every texture. Here two badges share one 128 × 128 image. A sign uses its own 1024 × 1024 image.

```kd
config.decals = [
    browser.Object.{ layer: 0, pixels: badge },
    browser.Object.{ layer: 1, pixels: sign },
    browser.Object.{ layer: 2, pixels: badge },
]
```

This example uses two texture bindings and two image slices. Each distinct side length among active decals costs one sampled texture binding. Grain maps count separately by size. Setting `strength` to 0 skips the allocation. Other features like shadows and reflections share the device’s `maxSampledTexturesPerShaderStage` limit. If you reach it, group images into fewer sizes or [pack several labels](#give-each-instance-its-own-label).

Paint appears in the main view, planar reflections, local reflection probes and textured stills. In a traced still, it also colors emission from the painted surface and reflections seen after a bounce.

## Give each instance its own label

Two panels can share a mesh and a single texture layer while showing different artwork. In `std.scene3d`, give the mesh one UV rectangle for each 80-byte instance row. For a 512 × 512 atlas with two labels side by side, leave eight pixels of padding along each edge.

```kd
// Two instance rows, one set of vertices with UVs from 0 to 1.
panels.surface = [0, 1, 1, 0]
panels.uvRects = browser.New(browser.Global().Float32Array, [
      8/512, 8/512, 240/512, 496/512,
    264/512, 8/512, 240/512, 496/512,
])
```

Each rectangle is `[u, v, width, height]` in normalized texture coordinates. Use a positive size and keep the rectangle inside the unit square. Fill the padding with the nearest edge color to reduce bleeding at smaller mip levels. The sampler wraps the whole atlas, so keep the mesh UVs in range and use unit tiling for one copy of each label.

The rectangle applies to the base, material, grain and decal maps. It stays with the original row through culling, detail changes, reflections and `std.render.pack`. The packer preserves the UVs for maps the tracer supports. `scene3d.instanceUV(panels, index)` returns the offset and scale after applying the two surface tiling factors to the size. Omit `uvRects` for the full texture. Only scenes that supply rectangles allocate the extra GPU buffer, at eight bytes per instance.

## Paint a curved mesh from several views

A label on the front of a curved case can overlap a drawing on the side. Bake them into one tile before creating the scene. Each surface sample takes ink from the visible drawing that faces it most directly. Turning the camera does not switch drawings or double the lettering.

```kd
// A case centred on the origin, 40 cm wide, 20 cm high and 30 cm deep.
let front = browser.Object.{
    center: [0, 0, 0], right: [0.4, 0, 0], up: [0, 0.2, 0],
    width: 800, height: 400, pixels: frontInk,
}
let side = browser.Object.{
    center: [0, 0, 0], right: [0, 0, -0.3], up: [0, 0.2, 0],
    width: 600, height: 400, pixels: sideInk,
}
let paint = openpbr.bakeDecal(mesh, 1024, [front, side])
config.decals = [browser.Object.{ layer: 0, pixels: paint }]
```

Import `std.openpbr`. Pass a Scene3D mesh with a `Float32Array` of eight values per vertex (position XYZ, normal XYZ, UV) and triangle indices in a `Uint16Array` or `Uint32Array`. Give each painted surface its own area of the unit UV tile. Repeated or overlapping UVs cannot hold distinct marks. A face with no UV area can still block a projection.

Each source image is straight-alpha sRGB RGBA8 with its first row at the top. Use `Uint8Array` or `Uint8ClampedArray`. Give `center`, `right` and `up` in the same space as the vertices. The two perpendicular vectors span the full image. Their cross product points toward the viewer. The projection has no perspective. Apply any nonuniform scale to the geometry and its inverse transpose to the normals before baking to match the finished shape.

The baker tests four positions per texel against the mesh. Interpolated vertex normals choose the best visible view. The first view wins ties, even where its pixels are transparent. Keep unpainted margins around marks so they survive mip filtering. The result is a square `Uint8ClampedArray` of straight-alpha sRGB pixels. The side can be 1 to 16384. Bake once and reuse the result across instances.

### Give a drawing relief

For a raised label, pair the color with a surface map of the same size. This example uses a separate RGBA8 image for the front of the case. Its RGB strokes set the brush direction. Its alpha values set height, with 255 one source pixel above 0.

```kd
front.surface = openpbr.bakeGrain(frontProfile, front.width, browser.Object.{
    height: front.height, relief: 1,
})
let labels = openpbr.bakeDecalLayers(mesh, 1024, [front, side], null)
config.decals = [browser.Object.{ layer: 0, pixels: labels.pixels }]
config.grains = [browser.Object.{ layer: 0, surface: labels.surface, filterRelief: true }]
```

`bakeDecalLayers` picks the same drawing for color and surface at each sample. Only the color image's alpha controls coverage. For a brushed background, pass its square grain tile in place of `null`. The baker copies it and keeps the surface wherever the chosen drawing is transparent or has no surface map. A null background starts flat.

Use the [grain format](#turn-a-highlight-with-the-grain) for each source surface. Positive X points right and positive Y points down. The baker rotates the strokes and transforms the slope into the mesh's UV chart, including stretched and mirrored faces. For a rectangular source, set `height` in the `bakeGrain` options and pass the width as the second argument. Keep the pixels square in physical space when deriving height from alpha. The finished tiles for Scene3D are always square.

## Turn a highlight with the grain

A brushed dial can have a radial center and a circular rim on the same mesh. Start with a square, tileable image of the brush marks. Import `std.openpbr` and pass its RGBA8 bytes to `bakeGrain` once, before showing the scene.

```kuda
let tile = openpbr.bakeGrain(pixels, 1024, null)
let brass = browser.Object.{ base_metalness: 0.92, specular_roughness: 0.36, specular_roughness_anisotropy: -0.68 }
let finish = browser.Object.{ surface: tile, repeat: [1, 1], strength: 1 }
scene.box(world, [0, 0, 0], [2, 2, 0.08], browser.Object.{ color: "#dba767", openPBR: brass, grain: finish })
```

The baker estimates the direction of fine ridges from local changes in RGB. A negative anisotropy spreads highlights across the ridges. A positive value spreads them along the ridges. The base and coat share the direction and keep their own anisotropy values. Flat colors, crossing strokes and collapsed UV charts give little or no directional highlight.

For a raised stamp, put its height mask in alpha and pass `browser.Object.{ relief: 0.5 }` as the last argument. White stands half a texel above black. A negative height engraves the mark. Without `relief`, the baker ignores alpha. Relief changes the shading normal and leaves the silhouette and shadow mesh in place.

Grain tiles must be square. Their side lengths can differ from each other and from `textureSide`. Reuse a tile object to share GPU memory. Each repeat defaults to 1 and can range from 0.001 to 65536. Strength scales the direction and relief from 0 to 1. It defaults to 1. Zero disables the map and restores the base material.

To keep a highlight broad when the camera can no longer resolve individual ridges, enable `filterRelief` on the grain map.

```kuda
let stamp = openpbr.bakeGrain(pixels, 1024, browser.Object.{ relief: 0.5 })
let raised = browser.Object.{ surface: stamp, repeat: [4, 4], filterRelief: true }
```

Each mip level records how much the normals vary. Both ordinary and OpenPBR materials use this variation to approximate the reflection from many fine ridges with one wider highlight. The brush direction still comes from the red and green channels.

The filter defaults to off. It uses one extra RGBA8 texture slice per distinct filtered tile and one extra texture read on surfaces that use it. Materials can share the slice at different strengths. The renderer skips this work for one-texel tiles, zero strength or disabled mipmaps.

To author a tile directly, encode the local ridge angle θ from +U toward +V. Store `128 + 127 × confidence × (cos(2θ), sin(2θ))` in red and green. The doubled angle lets opposite ends of one ridge agree when filtered. Blue and alpha hold `128 + 127 × (normal.x, normal.y)` along +U and +V. Round each channel to a byte. Keep the tile linear.

For `std.scene3d`, pass one entry per mapped layer in `config.grains`, such as `browser.Object.{ layer: 0, surface: tile }`. Supply `config.materials` for relief and `config.openPBR` for directional highlights. The live camera, shutter and textured stills follow the same brush direction and relief. Planar mirrors and local probes use the base maps.

## Bake relief from triangles

Use `openpbr.bakeRelief` for details that already have a shape, such as a rolled edge, a pressed mark or threads crossing in a fabric. This example adds a narrow raised ridge to the grain tile above.

```kuda
let env = browser.Global()
let patch = browser.New(env.Float32Array, [
    0.42, 0, 0, 0.5, 0, 0.03, 0.58, 0, 0,
    0.42, 1, 0, 0.5, 1, 0.03, 0.58, 1, 0,
])
let faces = browser.New(env.Uint16Array, [0, 1, 3, 3, 1, 4, 1, 2, 4, 4, 2, 5])
let ribbed = openpbr.bakeRelief(patch, faces, 1024, tile)
```

Use `ribbed` as `grain.surface`. Each vertex is a triplet of U, V and height, measured in tile widths. The square extends from 0 to 1 on both axes. Heights increase toward the viewer. Pass triangle indices as a `Uint16Array` or `Uint32Array`. The tile side is an integer from 1 to 16384.

The baker projects the triangles straight onto the tile and samples four points per texel. It takes the normal from the highest face at each point. Either winding works. The first triangle wins an exact tie. Faces with zero projected area contribute nothing. Copy a face across a tile edge if it should wrap.

The result is a new linear RGBA8 array. It keeps the input grain directions and any uncovered relief. Pass `null` as the last argument to start with a flat tile without a preferred direction. The baker uses up to 64 rows of scratch space in addition to the output. Bake once and reuse the result across frames.

## Transfer relief to a lighter mesh

Use `std.render` to keep small cuts and rounded shoulders when you simplify a mesh. This example traces a detailed metal sleeve onto a lighter one and keeps the brush direction from a grain tile.

```kuda
let options = browser.Object.{ side: 1024, radius: 0.003, grain: brushed }
let baked = browser.Await(render.bakeMeshRelief(device, detailed, sleeve, options))
let finish = browser.Object.{ layer: 0, surface: baked.surface, filterRelief: true }
config.grains = [finish]
```

Pass two meshes in the same coordinate system. Both use the [visibility mesh format](#bake-ambient-visibility-on-a-rigid-assembly) with nonzero vertex normals. Give the receiving mesh a unique UV chart in the unit square. The detailed mesh can have a different topology and needs no UV chart. The two UV slots per vertex still occupy space in the buffer.

Choose `radius` in mesh units. For a model in metres, 0.003 searches 3 mm on either side of the receiver. Each sample starts one radius outside the receiving surface and travels inward along its normal. The first hit supplies an interpolated normal. A miss or a normal facing away leaves the underlying grain intact. Bake nearby parts separately if one could hide the other.

The result holds a new linear RGBA8 grain tile. Red and green keep the original brush direction. Blue and alpha encode the new relief in the receiving chart. Omit `grain` to start with neutral bytes. The baker takes four samples per texel. Compare `hits` with `covered` to see how many samples inside the chart found a usable surface. Outside the chart the tile stays unchanged.

Each mesh can have up to 1,048,576 vertices and 524,288 triangles. Choose a positive integer `side` up to 8192 and at most half the device’s `maxTextureDimension2D`. The baker works in bands so its scratch texture holds at most 1,048,576 samples. Only the light mesh and its grain tile are needed at draw time.

## Give windows a sense of depth

Show a room behind a pane as the camera moves along a building. Set `textureSide` to 64 on the scene and give the front of the building two 64 × 64 RGBA8 maps. In this example a dark frame surrounds a warm room.

```kuda
let pane = browser.New(browser.Global().Uint8Array, 64 * 64 * 4)
let room = browser.New(browser.Global().Uint8Array, pane.length)
for y in 0..64 {
    for x in 0..64 {
        let p = 4 * (y * 64 + x)
        let frame = x < 4 || x >= 60 || y < 4 || y >= 60
        pane.set([55, 77, 93, if frame { 255 } else { 25 }], p)
        let rear = x >= 16 && x < 48 && y >= 16 && y < 48
        room.set(if rear { [242, 180, 102, 255] } else { [139, 97, 69, 255] }, p)
    }
}
let interior = browser.Object.{ pixels: room, depth: 2 }
let glass = browser.Object.{ color: "#ffffff", pixels: pane, interior: interior, emission: 0.6 }
scene.box(world, [0, 2, 0], [4, 3, 0.1], glass)
```

- In the front map, alpha 255 keeps the frame fixed. Alpha 0 reveals the room. Paint a faint tint between them for glass or use a higher alpha for blinds.
- In the room map, the central half of each axis covers the back wall. Four trapezoids extend from its corners to the tile corners for the ceiling, side walls and floor. Only RGB matters.
- Set `interior.depth` in metres. To give each pane its own room, split both maps into the same grid with `interior.columns` and `interior.rows`. Each defaults to 1 and must divide the texture side into whole tiles at least four texels wide and tall.

The renderer projects the view into each room for live views, planar reflections and reflection probes. Very small panes fade to the front map. The surface still casts a solid shadow and traced stills use only the front map. With `std.scene3d`, pass `config.interiors` as an array of objects with `front` and `back` atlas layer indices, `depth`, `columns` and `rows`. Each front layer can appear once.

## Light a scene with a panorama

Use one sky for the backdrop, the light on painted surfaces and the reflections in polished metal. Point the sun in the same direction in both calls. Try the [reflecting pool](../examples/browser_daylight/main.kd) or see how the [brass camera](../examples/browser_studio/main.kd) uses bright studio panels with a plain backdrop.

```kuda
let sun = [-0.6, 0.4, -1]
let sky = scene.daylight(browser.Object.{ sun: sun, turbidity: 2.7 })
let light = browser.Object.{ map: sky, softShadows: true, sunRadius: 0.018 }
let film = browser.Object.{ contactRadius: 0.18 }
let world = scene.create(browser.Object.{ sun: sun, environment: light, film: film, studio: false })
scene.sphere(world, [0, 1, 0], 1, browser.Object.{ color: "#dcc49c", metallic: 1, roughness: 0.16 })
scene.floor(world, browser.Object.{ color: "#948d81" })
scene.show(world)
```

`scene.daylight` bakes a linear RGB sky once. Its even `width` ranges from 16 to 4096 pixels and defaults to 512. The height is half the width. Change the haze with `turbidity` (1–20), scale the sky with `brightness` (0–64), or tint the lower hemisphere with `ground`. The `ozone` scale ranges from 0 to 10. Set `disc: true` to include the solar disc in the map. Its `sunRadius` is an angle in radians, about 0.00465 by default. Leave the disc off when the directional sun already supplies that light.

You can supply your own `environment.map` with `width`, `height` and `pixels`. Use a `Float32Array` of finite, nonnegative RGB triples in row order. Values above 1 carry bright reflections. The top of the panorama points up (+Y), the center faces +X and moving right turns toward +Z. Each dimension can be up to 8192 pixels, subject to the device's storage buffer limit. Keep the pixels unchanged for the lifetime of the scene.

The GPU builds the diffuse and roughness filters when it creates the renderer. The same options work with material maps in `std.scene3d.createScene3D`.

| Setting | Effect |
| --- | --- |
| `environment.background: false` | Keep the map for lighting and reflections while showing the scene's background color. |
| `environment.mapSide` | Set the cube face width to a power of two from 16 to 1024. Automatic sizing stops at 512. Larger faces use more GPU memory. |
| `environment.softShadows: true` | Search the directional shadow map for blockers. The transition widens with distance from the blocker and with `environment.sunRadius`, the sine of the light's angular radius. The default uses a fixed filter. |
| `film.contactRadius` | Look for nearby surfaces within this distance in metres. A positive value adds a half-resolution depth pass. `film.occlusion` controls its strength. Hidden surfaces outside the camera view cannot contribute. |
| `film.contactBounce` | Let nearby surfaces tint a contact shadow. Try `0.5` beside a painted wall. This value ranges from 0 to 1 and limits how much of the shadow each color channel can recover. It requires positive `film.contactRadius` and `film.occlusion`. The renderer uses visible colors before tone mapping. At the default of 0 it reads only depth and keeps the shadow neutral. |
| `reflection.scale` | Set the width and height of the planar reflection relative to the main view, from 0.125 to 1. The default is one third. |

For nearby reflections, pass a `probe` with a `center` inside its `min` and `max` bounds. Set `dynamic: true` to include objects with animated poses. Call `scene3d.refreshProbe(world.renderer)` before a draw to recapture the scene. With a panorama, uncovered directions show the distant map. The probe filters roughness and diffuse bounce by default with a map. Set `probe.prefilter` explicitly to choose that filter or the cheaper mip chain.

Browser `render.capture` inherits the environment map. Pass `environment` or `sky` to the capture to override it. Traced rays see the map even if the live view hides the backdrop.

## Give a room directional bounce light

A moving subject can pick up color from a wall outside the camera view. Supply an irradiance grid in `environment`. Each point describes the light a white diffuse surface would return when it faces each of six directions. Here a warm wall lights surfaces facing positive X.

```kd
let samples = browser.New(browser.Global().Float32Array, 4 * 3 * 4 * 18)
for i in 0..48 {
    samples.set([0.38, 0.12, 0.045], 18 * i)
}
let room = browser.Object.{
    min: [-3, 0, -3], max: [3, 4, 3], size: [4, 3, 4],
    pixels: samples, fade: 0.5,
}
let world = scene.create(browser.Object.{
    canvas: canvas, environment: browser.Object.{ irradiance: room },
})
```

Place 2 to 64 grid points along each world axis, including both ends. X varies fastest, followed by Y and Z. For each point, store six linear RGB triples in the order +X, −X, +Y, −Y, +Z, −Z. The values are local diffuse irradiance divided by π. Leave out direct lamps and unobstructed sky. Use a `Float32Array` of finite nonnegative values. An optional second `Float32Array`, `occlusion`, holds six fractions per point in the same order. A one blocks the distant diffuse contribution from that direction. A zero leaves it unchanged.

`strength` scales the local color from 0 to 16, with 1 as the default. Both the original and scaled channels must fit in half precision, up to 65504. `fade` softens the transition to the surrounding light over the outer half cell by default. Set it to zero for a hard boundary or increase it up to half the smallest axis span in cells.

Leave the arrays out for an empty grid. After the first draw, call `scene3d.updateIrradiance(world.renderer, samples, occlusion)` with both arrays, or pass `null` for the last argument. The update keeps the new arrays on the writable room object so they survive a resize. Draw again to see the change.

The live material shader interpolates in space, then blends directions using the squared components of the surface normal. The GPU texture uses 48 bytes per grid point. Put grid points on the same side of a wall as the subject. Interpolation across a thin wall can leak light. The grid affects diffuse lighting in the main live view. Traced photos evaluate the geometry and lights independently.

### Bake the light from the current scene

Start with the same `room` object and omit `pixels`. After the first draw, a bake traces light at each grid point. The next live draw uses the result.

```kd
let settings = browser.Object.{ samples: 256, bounces: 1, seed: 7421 }
let baked = browser.Await(render.bakeIrradiance(world, settings))
if !baked.cancelled {
    scene.draw(world)
}
```

The bake reads one snapshot of the geometry, poses and lights. It uses the scene's material textures, lights and panorama or sky. Like a still, it accepts `choose`, `limit`, `lights`, `environment`, `sky`, `rayBias` and `clamp`. Use `choose` to leave moving props out of a static bake. Keep `samples` between 64 and 4096 per point. Each sphere ray contributes to the three directions it faces. At `bounces: 0`, the first surface can emit or reflect direct light. Each additional bounce allows another path segment, up to eight. A ray that goes straight to the sky contributes no local light.

The returned `pixels` and `occlusion` arrays have the layout above. The renderer installs the complete result in one update. Moving the camera or an object leaves it in place. Bake again when a wall or light changes. A `progress(done, total)` callback reports completed grid points. Aborting the supplied `signal` keeps the previous lighting and returns a cancelled result without arrays. Wait for a bake to finish before starting another bake or a photo.

### Concentrate bounce light around the subject

Set `focus` on the grid before showing the scene when a small area needs more detail than its surroundings. These bounds reserve 13 of the 17 X and Z samples for the workbench, and 9 of the 11 Y samples.

```kd
let room = browser.Object.{
    min: [-6, -1, -6], max: [6, 4, 6], size: [17, 11, 17],
    focus: browser.Object.{
        min: [-1, 0.6, -1], max: [1, 1.6, 1], size: [13, 9, 13],
    },
}
```

Bake as usual. Both layouts trace 3,179 points and use one 3D texture. The outer cells get wider, so check the edges of your shot too. The focus stays in world space as the camera moves. Keep moving subjects out of the static bake with `choose`. A fine grid can still sample the inside of a thin shell.

Each focus interval must sit strictly inside the room. Reserve at least two samples inside and two outside on every axis. The inner samples include both ends of the focus interval. For a custom field, split the remaining samples in proportion to the outside distances. Round the count on the low side to the nearest integer, leaving at least one point per side. Space each interval evenly and store each boundary once. `fade` still counts cells from the room boundary.

## Give a surface a clear coat

Use `openPBR` on a material for a second set of highlights over the base. Reuse the same material object to share a texture layer across many objects. Try the [three finishes example](../examples/browser_openpbr/main.kd) to compare lacquer, brushed copper and velvet under the same lights.

```kuda
let finish = browser.Object.{ coat_weight: 0.93, coat_roughness: 0.11, coat_ior: 1.51, coat_darkening: 0.6 }
let paint = browser.Object.{ color: "#126771", roughness: 0.32, openPBR: finish }
scene.sphere(world, [0, 0.8, 0], 0.8, paint)
```

The browser accepts the [OpenPBR Surface](https://academysoftwarefoundation.github.io/OpenPBR/) input names. Set `base_color` and tint colors as linear RGB triples. `color` multiplies the base and defaults to white for an OpenPBR material. When you omit `base_color`, `specular_roughness` or `base_metalness`, the renderer reads that channel from the material maps. Supply a normal map through the first two channels of `surface`. You can also pass the packed map as `materials`.

The sun and clustered lights evaluate rough diffuse reflection, dielectric and F82 metal reflection, signed anisotropy, clearcoat, fuzz and thin-film interference. Use nanometres for `thin_film_thickness`. Emission uses `emission_color` times `emission_luminance` in the scene's lighting units. The opaque pass requires `geometry_opacity` of 1 and zero `transmission_weight` and `subsurface_weight`. It rejects unsupported active layers before uploading the scene.

For brushed metal, try `specular_roughness_anisotropy: 0.6` with `specular_roughness: 0.38`. A positive value spreads the highlight along the surface tangent. A negative value spreads it across the tangent. Use `coat_roughness_anisotropy` to control the clear coat independently. The [studio camera](../examples/browser_studio/main.kd) uses this effect on its metal edges.

On imported meshes, the U coordinates set the direction of the grain. Rotating the UV chart turns the highlight. Scaling both coordinates together keeps the direction, even on a narrow strip of an atlas. If the U coordinates collapse to a single value, the renderer chooses a tangent from the surface normal.

Filtered panoramas and probes sample the base and coat at separate roughnesses. The renderer approximates a directional reflection with three overlapping samples per affected layer. Set anisotropy to zero for one sample per layer. The two-color sky alone uses one circular highlight for both layers.

For `std.scene3d.createScene3D`, pass `openPBR` alongside `pixels` and `materials`. Give it one property object per texture layer, in atlas order. An empty object uses the maps and default finish. Omit the entire array to keep the simpler metallic and roughness shader. The browser module `std.openpbr` also exposes `pack` for validating a property array and `shader` for custom pipelines. Bind the packed buffer as read-only storage at group 0, binding 22. `opMaterial` resolves a layer and its map samples. `opEval` expects unit view and light vectors in the tangent frame with +Z along the normal, plus the squared sine of the light's angular radius. It returns the reflected factor multiplied by π and the incident cosine.

When you create the scene, Kuda groups meshes by finish. Thin film takes priority, followed by fuzz, then rough diffuse reflection. Other meshes share a fourth group. Kuda compiles only the groups present in the scene. A group skips the layers it never uses, including clear coat. A mixed scene can compile up to four shading pipelines during startup. Both detail levels keep the same material, and draw order stays the same.

For a scene with many local lights, try `environment.filteredEnergy: true` and measure the shading pass on your target hardware. This uses GPU filtering for the fixed OpenPBR energy table. Only that table uses half precision. Material properties keep their original precision. Filtering can change highlights slightly and can cost more in a simple scene. Full-precision interpolation is the default and the fallback when the browser lacks `Float16Array`.

For a custom pipeline, `openpbr.filteredShader()` uses the same buffer at binding 22 as `openpbr.shader()`. Also bind the first 88 four-channel entries from `openpbr.pack` as an 11 × 8 `rgba16float` texture at binding 29 and a linear clamp sampler at binding 30, all in group 0. Use `openpbr.shader()` for full-precision interpolation without the extra bindings.

## Keep fog close to the ground

When a camera climbs above a street, keep the air thick between buildings and let the rooftops come into view. Set `environment.heightFog` when creating the scene.

```kuda
let mist = browser.Object.{ base: 2, halfHeight: 18, density: 0.006, color: [0.12, 0.125, 0.154] }
let air = browser.Object.{ heightFog: mist }
let world = scene.create(browser.Object.{ environment: air, fog: 0.0006 })
```

The layer has constant density up to `base`, a world Y coordinate that defaults to 0. Above that, each `halfHeight` of elevation halves the density. In the example the layer has density 0.003 at Y = 20 and 0.0015 at Y = 38. Use a positive `halfHeight` in scene units, a nonnegative `density` per scene unit and a linear RGB `color`. Zero density switches off the layer.

The browser renderer integrates the density along each line of sight. A horizontal ray near the ground collects more fog than one at roof height. Reflections also account for the stretch between the reflecting plane and the reflected object. The uniform `fog` setting still applies. Set it to 0 to use just the height layer. This effect shades rasterized surfaces. A sky backdrop or traced still needs its own atmosphere.

## Light a close subject

Keep each local light's range close to the surfaces it needs to reach. A lamp in the background can share a screen tile with a nearby face. With space for more than 32 lights, the renderer splits each of the two nearest depth slices into eight smaller intervals. The face can then skip the distant lamp.

This runs automatically with a centered perspective projection and a rigid camera. For other cameras the renderer keeps the original light lists. Fog uses the original lists at every depth. The extra masks take 9 KiB per group of 32 lights, up to 72 KiB at a capacity of 256.

## Skip models hidden behind walls

On a dense set, mark a few large opaque surfaces before `scene.show`. Use simple walls, floors or buildings that often cover expensive geometry.

```kd
let wall = scene.box(world, [0, 2, -3], [8, 4, 0.15], "#797470")
wall.occluder = true
```

Kuda draws the marked surfaces into the current camera's depth buffer. It checks each remaining instance against the farthest depth in every tile it touches. A gap keeps the instance visible. Moving a wall or cutting to another camera takes effect on that frame. Shadows and reflections still use their own views. With `std.scene3d`, mark all instances in one mesh with `occluder: true`.

This saves the geometry and shading work of hidden models. It costs an extra depth pass for marked surfaces and a GPU reduction. Try it with a moving camera and measure both clear and obstructed views. Leave it off for sparse or open sets. The default path also runs when all or none of the meshes are marked.

## Reuse shadow maps as the camera moves

When you orbit a fixed subject, the sun, spotlights and shadowed area lights can reuse their depth maps. Moving a light updates its map. Changing only the camera or a lamp's color leaves the maps intact. A change to any joint pose updates every active map, including shadows cast by objects outside the camera view.

`scene.create` and `scene3d.createScene3D` compare poses automatically for up to 1,024 joints. For a larger static scene, set `cacheShadows: true` to allow the comparison. It keeps a copy of the last pose at 64 bytes per joint. Set `cacheShadows: false` to render fresh shadows every frame. Streamed vertices, a GPU update before culling or shared input arrays always require fresh maps. A studio backdrop that turns with the camera also changes a pose.

### Move one caster through a fixed set

For a large set with a few moving parts, mark the moving objects before `scene.show`.

```kuda
let ball = scene.sphere(world, [0, 1, 0], 0.25, "#eeb367")
ball.dynamicShadow = true
```

When the ball moves, Kuda copies the depth from the fixed set and draws the ball into that copy. The previous shadow disappears even if the ball leaves the light. Moving an unmarked object rebuilds the fixed depth. Changing a light's projection rebuilds only its own map. A camera move alone still reuses the combined result.

In `std.scene3d`, set `dynamicShadow: true` on a mesh to mark all its instances. A joint shared with an unmarked mesh still invalidates the fixed set. Use separate meshes if only a few instances move.

This option needs both moving and fixed casters and the shadow cache. It keeps one extra depth texture per shadow map. Measure the cost on your scene. For simple sets or very large shadow maps, copying the texture can cost more than drawing the set again.

## Aim a spotlight

The [kinetic sculpture](../examples/browser_motion/main.kd) has a warm key light above the blades and a blue light behind them. Add a spotlight before you call `scene.show`. Aim it with a direction vector. To light a particular point, subtract the lamp position from that point.

```kuda
let key = scene.spotlight(world, [-1.9, 2.9, 1.4], [1.9, -1.74, -1.4], [31, 20, 12], 7, 54)
key.softness = 0.4
key.radius = 0.16
```

The last two arguments set the range in scene units and the full cone angle in degrees (2 to 165). Change `direction`, `angle` or `softness` on the returned light to move or reshape the beam. Position, color and range work as they do for `scene.light`.

- `softness` controls the edge of the beam. At 0 the edge is sharp. At 1 the light starts fading at the center. The default is 0.28.
- `radius` controls the size of the emitter. With `environment.softShadows` enabled, a wider lamp gives objects softer shadows as they move away from the surface below them.
- Set `haze` on the scene to see shafts of light in the air. Turning off shadows keeps the shape of the beam.

For light near the ground, start with `haze: 0.03`. To keep beams visible higher up, set `haze: browser.Object.{ density: 0.03, base: 1, halfHeight: 8 }`. The density stays at 0.03 up to Y = 1, then halves every 8 scene units. At Y = 17 it reaches 0.0075.

`density` ranges from 0 to 1. Set it to zero to disable the haze. A height profile requires `halfHeight` between 0.00001 and 100,000,000 scene units. The optional `base` defaults to 0 and can range from −100,000,000 to 100,000,000. A number alone keeps the original base of 0.48 and half-height of about 2.39 units.

For a moving searchlight, try a 14-degree cone with `softness` set to 0.5. The renderer samples the part of each depth interval inside the beam. This keeps narrow beams visible as they move through the haze. Very thin objects can still cast a broken shadow if the shadow map misses them. Increase `spotShadowSide` to give the shadow more detail.

Up to eight of the scene's lights can be spotlights. Each active spotlight adds one depth pass when shadows are on. The `spotShadowSide` scene option sets the shadow map width and height in pixels, both 512 by default. A traced still uses the submitted light positions and cones unless you supply a separate light list.

For `scene3d.createScene3D`, use material maps and set `spotlights` to an array of objects such as `browser.Object.{ index: 0, direction: [0, -1, 0], angle: 54 }`. Each index selects a distinct row in the light buffer. Leave that row out of the frame to turn the lamp off. The renderer reads its position, range, color and radius from the same eight values as a point light.

## Fit three lights to a model

Add the subject first. Call `scene.studioLights` before `scene.show` to place a broad key light, a narrower fill and a cool rim light. Use `intensity: 0` to turn off the sun for this setup.

```kuda
let world = scene.create(browser.Object.{ intensity: 0, lens: 61 })
let model = browser.Await(scene.addGLB(world, bytes, null))
scene.floor(world, "#4b5259")
let rig = scene.studioLights(world, browser.Object.{ rotation: 0.35, shadows: true })
rig.fill.color = [1.6, 1.9, 2.4]
browser.Await(scene.show(world))
```

The rig fits the transformed geometry at the time of the call. The floor stays out of the measurement. A curved studio floor leaves extra room behind the lights. Positions, edge lengths and ranges scale with the subject. Each light points at the center. `rotation` turns the whole rig about the Y axis in radians. Override `key`, `fill` or `rim` with a linear RGB radiance, or pass `null` for the defaults.

Pass `shadows: true` to `scene.studioLights` for shadows from all three lights in the live view. To use one map, leave that option out and set `rig.key.shadow = true` before `scene.show`.

The rig uses three of the 16 area light slots. Each handle is an ordinary area light that you can edit before drawing. By default these three lights stay out of the camera's view in a traced still. Set `rig.rim.cameraVisible = true` before a draw to include the rim light itself.

## Light a surface with a strip

Place a ceiling light above a polished object. Its long edge stretches the highlight across the finish.

```kuda
let strip = scene.areaLight(world, [0, 3, 0], [2.4, 0, 0], [0, 0, 0.18], [6, 4, 2], 6)
```

The arguments after `world` give the center, two full edge vectors in world space, linear RGB radiance and range. Here the light is 2.4 units wide and 0.18 units deep. The cross product of the edges points down. Swap the vectors to light the other side, or set `strip.twoSided = true`. You can change `position`, `u`, `v`, `color` and `range` before each draw. Keep the edges nonzero and nonparallel.

Add up to 16 area lights before `scene.show`. They share the scene's 256 light slots. The live renderer fades the contribution to zero at the specified distance from the center. Give a long strip enough range to reach the surface below both ends. Moving a light closer or making it larger increases the energy on that surface.

To pick out a rounded edge on polished metal, place a long strip close to the surface. Rotate the strip until the reflection wraps around the edge. The light itself can stay outside the camera frame.

The live renderer integrates the visible part of the light above the surface's horizon and approximates glossy reflections, including brushed metal and clear coat. Haze and reflection probes use the projected area at the light's center. Use a separate mesh to show the fixture in the live view. A traced still uses the submitted edges and radiance, tests for blockers and shows the emitter itself by default. Set `strip.cameraVisible = false` before drawing to hide it from direct camera rays. The light still illuminates the scene, casts shadows and appears in reflections. A light in the `lights` option of `render.capture` or `render.photo` accepts the same setting. As with explicit area lights in `render.capture`, the trace has no range cutoff.

Set `strip.shadow = true` before the first draw for a live shadow on surfaces. A wide horizontal strip softens the shadow along its width. Rotating the strip rotates that spread. This option is off by default and needs a one-sided light. Keep the option fixed while the renderer is open.

Each shadowed panel uses one of eight depth maps shared with spotlights. `spotShadowSide` sets their size. The renderer looks out from the center of the panel through a 120-degree square field. The shadow fades at the edges of that field. Light still reaches the rest of the emitting side. Haze uses the panel's projected area without this shadow. A traced still checks blockers across the emitter independently of the live settings.

For `scene3d.createScene3D`, supply material maps and set `areaLights` to an array of objects such as `browser.Object.{ index: 2, u: [2.4, 0, 0], v: [0, 0, 0.18] }`. Each index selects a distinct light row and cannot also select a spotlight. The row supplies the center, range and color. The radius is ignored. Omit the row from the submitted lights to disable the panel.

## Hold a silhouette in focus

Set `focus` to the subject distance in metres. Use a larger `stop` for a close-up that needs more of the surface in focus. The live film caps the blur radius at 16 pixels by default. Set `film.maxRadius` from 0 to 60 to change the limit. Zero turns off lens blur and leaves bloom available.

The live filter uses a small depth neighborhood to keep an in-focus edge out of a blurred background. It can only sample visible surfaces. For a soft foreground that reveals detail behind it, use `render.photo` with a nonzero `aperture`.

## Soften bright reflections

Try a little diffusion on a metal edge or a bright lamp against a dark wall. The [studio camera](../examples/browser_studio/main.kd) uses these settings to soften reflections on the brass trim.

```kuda
let film = browser.Object.{ bloom: 0.08, diffusion: 0.45, halation: 0.25 }
let world = scene.create(browser.Object.{ film: film })
```

- `bloom` sets the overall glow strength. Set it to zero to turn the glow off.
- `diffusion` moves light from a tight glow into a wider halo. At 1 the whole glow uses the wide filter.
- `halation` adds a red-orange fringe where the wide halo extends beyond the bright center. It leaves a flat field neutral.
- `streak` adds a horizontal flare. With diffusion or halation enabled, its intensity tapers toward both ends.

`diffusion` and `halation` each range from 0 to 1 and default to zero. When bloom is on, raising either one adds two passes at reduced resolution. The renderer filters the light before applying exposure and the display curve. The glow can spill across silhouettes.

## Grade colors with a 3D lookup table

Give shadows a cooler tint and keep white highlights neutral. Import `std.scene3d` along with `std.scene` and build the table once when you create the scene.

```kuda
let grade = scene3d.colorLut(17, |r: f64, g: f64, b: f64| {
    let shadow = (1 - r) * (1 - g) * (1 - b)
    return [r, g, b + 0.04 * shadow]
})
let film = browser.Object.{ lut: grade }
let world = scene.create(browser.Object.{ canvas: canvas, film: film })
```

The function samples the transform at every point in an RGB cube. Use an integer from 2 to 65 for the number of samples per side. Input and output channels are display RGB from 0 to 1, including both endpoints. The renderer interpolates between samples after the tone curve and before grain. A traced still from `render.capture` uses the same table.

To supply your own data, set `film.lut` to an object with `side` and `pixels`. Provide a `Float32Array` of `3 * side * side * side` finite channel values in the same range. Pack RGB triples with red changing fastest, then green, then blue. The renderer uploads a single 3D texture when it creates the film. Omit `lut` to skip the upload and the texture lookup.

## Keep moving edges steady

Enable temporal antialiasing on the HDR film to combine samples across frames. The [kinetic sculpture](../examples/browser_motion/main.kd) uses a short shutter to soften the tips of a spinning wheel. Press Space to jump half a turn and clear the history.

```kuda
let motion = browser.Object.{ weight: 0.88, spread: 1, shutter: 0.46 }
let film = browser.Object.{ temporal: motion }
let world = scene.create(browser.Object.{ film: film })
```

You can also pass the same `film` to `std.scene3d.createScene3D`. Temporal filtering is off by default. Use `temporal: true` for these defaults or set the fields individually.

| Option | Default | Effect |
| --- | --- | --- |
| `weight` | 0.88 | Maximum fraction of the previous image to keep, from 0 to 0.97. Lower it if lighting changes quickly. |
| `spread` | 1 | Width of the eight-sample subpixel pattern in pixels, from 0 to 1. Zero disables jitter. |
| `shutter` | 0 | Exposure as a fraction of the last frame interval, from 0 to 1. For example, 0.5 gives a half-frame exposure. Blur covers at most 32 pixels. |
| `settle` | false | Refine a stationary view with nine samples, then stop drawing. Requires a positive `spread`. |

Import `std.scene3d` and call `scene3d.resetHistory(world.renderer)` before the next draw after a camera cut, a seek or a teleport. For a low-level scene, pass the renderer directly. The next frame starts with a centered sample and no motion blur. Continuous moves need no reset. Resizing creates fresh history.

The renderer tracks the camera and each instance transform. It rejects samples whose depth no longer matches and limits old color to the current neighborhood. Meshes with `motionExtent` can change their vertices between frames, so the renderer skips history and blur for those pixels. A custom `afterOpaque` hook still draws into a single color target. Its pixels use the underlying geometry's motion.

Budget 24 extra bytes per pixel for two HDR history textures and a motion texture, about 84 MiB at 2560 × 1440, plus a copy of the instance transforms. These resources stay on the GPU.

## Reflect nearby objects on polished surfaces

Put a red box and a blue sphere on polished metal. Set `film.temporal.reflections` to trace short rays through the previous frame. The panorama supplies light from directions the camera missed. Turn on `settle` so a stationary camera has time to build the reflection.

```kuda
let sky = scene.daylight(browser.Object.{ turbidity: 3, brightness: 0.27 })
let rays = browser.Object.{ strength: 0.84, distance: 6, thickness: 0.06 }
let film = browser.Object.{ temporal: browser.Object.{ reflections: rays, settle: true } }
let world = scene.create(browser.Object.{ environment: browser.Object.{ map: sky }, film: film, eye: [2, 2.7, 5], target: [0, 0.45, 0] })
scene.box(world, [-0.63, 0.9, 0], [0.94, 1.8, 0.94], browser.Object.{ color: "#fc4611" })
scene.sphere(world, [0.75, 0.64, 0.18], 0.64, browser.Object.{ color: "#2aa6d9" })
scene.floor(world, browser.Object.{ color: "#abadc6", metallic: 1, roughness: 0.11 })
scene.show(world)
```

Use a panorama or a probe with `prefilter: true` and a positive temporal weight. With `std.scene3d`, supply material maps too. Leave out `reflections` or set `strength` to zero to skip the work.

| Setting | Default | Effect |
| --- | --- | --- |
| `strength` | 0.88 | Maximum share of the indirect specular light to replace, from 0 to 1. |
| `distance` | 10 m | Maximum ray length, from 0.001 to 1,000,000 m. Set it to the scale of the nearby objects. |
| `thickness` | 0.085 m | Depth tolerance at a hit, from 0.001 to 1,000 m. Lower it if objects bleed across edges. |

The renderer reads the existing HDR history in groups of three depth samples along each reflection ray. It checks the samples in order and stops at the first crossing. The search takes up to 15 steps and then refines a hit five times. It fades out on rough finishes, at the image border and near the ray limit. A moving object can appear one frame late. Hidden objects and objects outside the view can disappear from the reflection. The first frame after a cut uses the environment alone. Planar reflections and traced stills use their own paths.

## Fade a particle against a solid surface

A soft particle can fade as it approaches a wall. A ray through a cloud can stop at the nearest solid object. For either effect, let your `afterOpaque` shader sample the renderer's depth texture.

```kuda
config.overlayReadsDepth = true
let r = scene3d.createScene3D(device, context, config)
let entry = browser.Object.{ binding: 0, resource: r.depth }
let group = device.createBindGroup(browser.Object.{ layout: pipeline.getBindGroupLayout(0), entries: [entry] })
r.afterOpaque = |pass: browser.Value| {
    pass.setPipeline(pipeline)
    pass.setBindGroup(0, group)
    pass.draw(3)
}
```

Use a pipeline with one color target in `r.colorFormat`, depth format `depth24plus` and `depthWriteEnabled: false`. Bind `r.depth` as a `texture_depth_2d`. Read the current pixel with `textureLoad` at the fragment position. The value is projected depth. Convert both depths to camera space before measuring a gap in scene units. The [lighting check](../examples/browser_daylight/testdata/lighting/main.kd) draws a full-screen triangle and tests both the shader read and the hardware depth test.

The option defaults to false. Enabling it puts the hook in a pass with read-only depth. With temporal filtering on, the hook reuses the existing overlay pass. The renderer keeps the same depth texture and color target in either case. Rebuild the bind group if you recreate the renderer.

## Ground a moving part with a contact shadow

If a boot lifts at the heel, use the boot's current pose to shade the floor. Add `scene3d.occlusionShader()` to your own WGSL source once. It provides `boxOcclusion(point, normal, halfSize)` with no texture or buffer bindings. It works in fragment and compute shaders.

```kuda
let code = scene3d.occlusionShader() + floorShader
let module = device.createShaderModule(browser.Object.{ code: code })
```

In `floorShader`, express the shaded point and surface normal in the box's local axes. Here `axes` is an orthonormal rotation from the box to the world. Keep the half dimensions in the same units as the point, including any object scale.

```wgsl
let local = transpose(axes);
let p = local * (worldPosition - center);
let n = local * worldNormal;
let blocked = boxOcclusion(p, n, vec3f(0.10, 0.07, 0.15));
let fill = ambient * (1.0 - blocked);
```

The result is the fraction of cosine-weighted ambient light that the box blocks, between 0 and 1. Faces crossing the horizon contribute only their visible portions. A receiver inside the box is fully occluded. A zero normal or a nonpositive half size returns zero.

For a crowd, draw a small floor patch around each foot in `afterOpaque` and fade the shadow at the patch edge. Overlapping boxes can block the same directions, so adding their fractions can make the ground too dark. Use [mesh visibility](#bake-ambient-visibility-on-a-rigid-assembly) for rigid geometry that can share one bake.

## Smooth edges when the camera stops

Try the [studio camera](../examples/browser_studio/main.kd). Drag to rotate it, then release. Watch the edge of the lens and the thin markings around it.

```kuda
let film = browser.Object.{ temporal: browser.Object.{ settle: true } }
let world = scene.create(browser.Object.{ film: film })
```

`std.scene` draws the new view immediately. When the view stops changing, it averages eight subpixel samples and a centered sample in linear light, one per animation frame. It reuses the temporal textures, shadows and reflections. A new input or resize takes priority over the next sample. A traced capture cancels the pending refinement.

Automatic refinement runs only without `onTick` and `onEncode`. When you drive the renderer yourself, call `scene3d.refineScene3D(renderer)` once per frame after your last normal draw. Stop when it returns false. It skips renderers with custom GPU hooks. Keep geometry, lights and the camera fixed between samples.

## Photograph a moving subject

Use `scene.expose` for a still or a frame of offline animation. After `scene.show` completes on a scene with `film` enabled, move the subject to an absolute pose at each instant. For example, a wheel turning at six revolutions per second sweeps 18 degrees in a 1/120 second exposure.

```kuda
let radians = 6 * 2 * browser.Global().Math.PI / 120
scene.expose(world, 16, |u: f64| {
    wheel.rotation[2] = startAngle + (u - 0.5) * radians
})
```

The callback runs synchronously at the midpoint of each equal interval from zero to one. It can also move the camera or lights. Kuda draws after each call, leaves the last pose in place and presents once. It does not advance the scene clock. The next animation tick or explicit draw replaces the image.

Each pose costs a full render. Kuda averages linear light after the lens and before the display curve, color lookup and grain. It skips temporal color blending and velocity blur during exposure. A hot spark can light up a long streak even when it crosses many pixels in one frame.

Choose 2 to 256 samples. The first exposure reserves 12 bytes per pixel for three full-precision color sums, about 95 MiB at 3840 × 2160 or 380 MiB at 7680 × 4320. Kuda splits the sums into horizontal bands when a single buffer would exceed a device limit. Lens effects still sample the full image across each boundary. The full image must fit in GPU memory and within the device’s texture dimensions. A regular draw needs no extra buffer.

With `std.scene3d`, call `scene3d.exposeScene3D(renderer, samples, drawSample)` on an idle HDR renderer. The callback receives a zero-based index. Submit exactly one `scene3d.renderScene3D` call from each callback before it returns.

## Bake ambient visibility on a rigid assembly

Use `std.render` to shade tight spaces around bolts and overlapping panels. Trace once while loading the mesh. Keep moving parts out of the fixed assembly so they leave no shadow behind.

```kuda
let options = browser.Object.{ radius: 0.12, samples: 128 }
let sky = browser.Await(render.bakeVisibility(device, housing, options))
let bent = sky.subarray(4 * vertex, 4 * vertex + 3)
let visibility = sky[4 * vertex + 3]
```

Pass a WebGPU device and a mesh with `vertices` and `indices`. Each vertex holds position XYZ, normal XYZ and UV in a `Float32Array`. Indices are 16-bit or 32-bit unsigned triangle triples. To shade a lighter mesh from a detailed one, set `options.points` to the lighter mesh's vertex array. Both arrays must share a coordinate system. The bake uses raw positions, ignores instance transforms and treats both sides of every triangle as opaque.

Each output record in the returned `Float32Array` contains a unit vector pointing toward open space and the visible fraction of the cosine-weighted hemisphere, from 0 to 1. A fully enclosed point keeps its surface normal. A custom shader can sample the sky along the bent normal and multiply the incoming ambient light by visibility. The bake leaves the mesh and its materials unchanged.

Set `radius` in mesh units. Rays stop at that distance. The default `bias` moves each origin outward along its normal by 0.001 times the radius to avoid self-shadowing. Choose a smaller bias when nearby layers are closer than this distance. Use a radius between 10⁻⁹ and 10⁹ and a bias between one millionth and one tenth of the radius. For numerical stability, keep each coordinate within 31,250,000 radii of the first mesh vertex. Use 1 to 1,024 samples per point, with 64 by default. The browser accepts up to 524,288 triangles and 1,048,576 vertices or sample points per call.

## Save a PNG and a linear negative

Call `render.photo` after the first draw. It uses the current camera, lights and materials. A single exposure can give you a PNG for viewing and a scene-linear OpenEXR for editing.

```kuda
let opts = browser.Object.{ samples: 64, denoiser: "wavelet", denoise: 0.035, exr: true }
let shot = browser.Await(render.photo(world, opts))
if !shot.cancelled {
    let url = browser.Global().URL
    pngLink.href = url.createObjectURL(shot.png)
    pngLink.download = "studio.png"
    exrLink.href = url.createObjectURL(shot.exr)
    exrLink.download = "studio.exr"
}
```

Here `pngLink` and `exrLink` are links on the page. Revoke the object URLs when you replace or remove them. The PNG includes the display grade. With `exr: true`, the negative keeps the original radiance. Ask for `exr: "denoised"` with an active wavelet filter to export filtered RGB, or `exr: "layers"` for the original radiance and extra channels. Leave out `exr` for a PNG alone.

The default photo takes 64 Sobol samples with three bounces and guided filtering. Pass capture options to change the lens, lighting, sampling or grade. `progress` runs on the first and last samples and every 16 samples by default. Aborting the supplied `signal` cancels the shot and discards both files.

The photo uses a private 8-bit RGBA or BGRA target. It leaves the live canvas at its original size. If the browser resizes the canvas during an exposure, the scene keeps the original textures until the exposure finishes or is cancelled. It then applies the latest size on the next visible frame. Set `width` or `height` to change the file resolution. Both dimensions must be whole pixels at the live aspect ratio. For example, set `width: 2560` on a 16 by 9 scene to get a 2560 by 1440 file. The PNG encoder needs an `OffscreenCanvas` and memory for a full image. `shot.pngMs` reports readback and encoding time. To display intermediate samples or supply a GPU target, use [`render.capture`](#trace-a-still).

## Inspect a photo

To find the source of a dark patch, compare the finished PNG with the base color and surface directions from the same exposure.

```kd
let opts = browser.Object.{ views: ["albedo", "normals", "noise"] }
let shot = browser.Await(render.photo(world, opts))
if !shot.cancelled {
    let url = browser.Global().URL
    preview.src = url.createObjectURL(shot.views.albedo)
}
```

Pass one to seven different names in `views`. Each requested view is a full-size PNG Blob in `shot.views`. You can also request any of the OpenEXR options. Revoke the URL when you replace the image.

| Name | What to look for |
|---|---|
| `albedo` | Base color in sRGB before lighting or grading. A stain here comes from the material. |
| `normals` | Red, green and blue show the world X, Y and Z components of the shading normal. Zero is mid-gray. Look for seams and flipped surfaces. |
| `depth` | Near surfaces are light. The focus distance is mid-gray. With focus set to zero, the view uses the camera distance. |
| `objects` | Each instance ID has its own color. Use the same `objectID` callback as for a [layered negative](#separate-the-subject-from-the-background). |
| `direct` | Visible sources and the light they send to the first surface. |
| `indirect` | Light reflected from one surface onto another. |
| `noise` | Estimated relative error in the original RGB samples, before filtering. Black means zero, cyan about 6%, yellow 25% and red 100% or more. Use at least two samples. |

The direct and indirect views show the [linear light layers](#separate-direct-and-indirect-light) after exposure, a simple shoulder (`x / (1 + x)`) and sRGB encoding. Add the linear EXR channels for compositing.

The four surface views share one pass through the pixel centers. Misses are black. The noise view uses the full exposure, including edges, blur and sky. It estimates sampling variation, so a bright area suggests where more samples may help. Each view needs a four-byte canvas pixel during export. Request only the views you need. `shot.exportMs` includes their readback and encoding.

## Trace a still

Import `std.render` in the same browser module. After the first draw, call `render.capture(world, browser.Object.{ samples: 64, bounces: 3 })` to trace the current pose into the canvas. Wait for the returned promise before starting another capture or destroying the scene. Pause animation and camera input during capture so live frames do not overwrite the still. For a [dynamic mesh](WEB_AND_GFX3D.md#draw-opaque-scene3d-meshes-with-gpu-culling), the tracer reads the vertices, pose and lights from the same GPU snapshot. This leaves the original mesh data untouched.

The renderer takes 32 samples and allows two bounces by default. It copies the point lights and approximates the studio sun with a distant square light. Pass `lights` to replace both with your own point or area lights. It uses the camera's focus distance and aperture. Set `aperture: 0` for a pinhole. More samples reduce noise and take longer.

For a still with fine edges or shallow focus, try a scrambled Sobol sequence. It spreads samples across each pixel, the lens and the lights. Powers of two give the most even coverage. A fixed `seed` repeats the sequence.

```kd
let still = browser.Object.{ samples: 64, bounces: 2, sampling: "sobol", seed: 42 }
browser.Await(render.capture(world, still))
```

The default `sampling: "independent"` keeps the original random sequence. Both modes accept 1 to 4096 samples. With one sample the primary ray starts at the pixel center in either mode. A multi-sample Sobol exposure jitters the first ray too.

### Light a scene with an HDR panorama

When a small part of the panorama supplies most of the light, try sampling the sky directly. This shot uses a window or sun in the map as its only light source.

```kd
let still = browser.Object.{
    environment: panorama,
    environmentSampling: "importance",
    lights: [],
    samples: 32,
    bounces: 2,
    sampling: "sobol",
}
let trace = browser.Await(render.capture(world, still))
```

Use a linear latitude-longitude map with a width, height and RGB `Float32Array` of pixels. You can leave `environment` out to inherit the world's panorama. A flat `sky` color alone cannot supply this sampler.

The tracer samples bright regions by luminance and solid angle. It combines each direct sample with the surface's own reflected ray, so glossy reflections can still find the sky. Occluders block direct light and thin panes tint it. The camera sees the same background. Keep at least one bounce for reflected sky light.

The default `environmentSampling: "bsdf"` follows the material alone. It costs less per sample and can work better in rooms with little visible sky. Compare the two at the same render time. The importance table uses up to 512 by 256 cells in the environment buffer, about 514 KiB. The lighting and visible background still use the full-resolution map.

### Photograph small parts

The tracer tests a triangle against the lengths of its edges, so a small face can stay visible as you scale down a model. Use `rayBias` to control how close an intersection can be to the surface that launched a ray. In a scene measured in metres, try `rayBias: 0.000012` for a watch mechanism.

The default offset is 0.001 world units. Each ray ignores hits in its first half-offset, including camera rays. An offset larger than a gap can erase its shadow. One too small can put a ray back on the same face. Keep small parts near the world origin to preserve precision. The tracer accepts finite offsets from 0.000000001 to 1000.

### Shape the aperture and move the camera

A point of light outside the focus plane takes on the shape of the aperture. Use `blades: 6` for a hexagon, or leave it at zero for a circle. Set `squeeze` below 1 for tall highlights. You can also move a second camera across a short track during one exposure.

```kd
let rig = browser.Await(camera.createCamera(browser.Object.{ eye: [0, 1, 4], target: [0, 1, 0], aspect: 16 / 9, lens: 65 }))
let frame = browser.New(browser.Global().Float32Array, 68)
let photo = browser.Object.{ samples: 64, aperture: 0.036, focus: 4, blades: 6, squeeze: 0.72, sampling: "sobol" }
photo.cameraAt = |time: f64| {
    rig.eye[0] = 0.04 * (time - 0.5)
    camera.applyCamera(rig, frame)
    return rig
}
browser.Await(render.capture(world, photo))
```

Import `std.camera` as `camera`. Use your scene's aspect ratio. The tracer calls `cameraAt` synchronously in time order before the first ray. Each sample gets the midpoint of an equal part of the shutter interval from 0 to 1. Return an applied perspective camera. The tracer copies its pose, so you can reuse one rig. Keep the lens shift equal to the main camera’s. Set `aperture` or `focus` on the capture to override that property for all samples.

The progressive preview starts near the middle of the camera path. For a tracking shot, combine the camera path with the joint poses below.

The `blades` and `squeeze` options use the same ranges as the live film. Choose zero or 3 to 16 blades and a horizontal scale from 0.2 to 4. The polygon fits inside the circular pupil before scaling. Its top edge starts horizontal. Set `bladeRotation` in radians counterclockwise before the horizontal scale. The tracer averages the light over the pupil, so changing the shape keeps a uniform background at the same brightness.

For a noisy still, try `denoiser: "guided"`. This display filter uses the depth, normal, color and finish of the first hit to smooth light across a surface. It estimates noise from successive samples. It relaxes the surface test where the lens blurs the image. The filter never writes back into the accumulated light.

```kd
let portrait = browser.Object.{ samples: 64, sampling: "sobol", denoiser: "guided", denoise: 0.05 }
browser.Await(render.capture(world, portrait))
```

For a final still, try `denoiser: "wavelet"`. It uses the same surfaces and estimates the remaining noise at pixel spacings of 1, 2 and 4. Each pass reads the result of the previous one. The filter runs when the preview refreshes, so a longer `interval` saves work.

```kd
let shot = browser.Object.{ samples: 64, interval: 32, sampling: "sobol", denoiser: "wavelet", denoise: 0.035 }
browser.Await(render.capture(world, shot))
```

The first wavelet pass checks for an isolated, high-variance pixel surrounded by dimmer samples. It estimates the color from nearby samples on the same surface. The correction fades out below `denoise: 0.02`. A direct hit on an emissive surface or area light protects the pixel, even if only a later sample sees it. A tiny reflected highlight can still be mistaken for noise. Check the [noise view](#inspect-a-photo) and keep an unfiltered negative with `exr: true` when grading glints.

The default `denoiser: "range"` compares colors alone. All three modes accept `denoise` from 0 to 1, with 0.05 by default. Set it to 0 for an unfiltered exposure. The guided filter needs eight additional GPU bytes per pixel. The wavelet filter needs 40 extra bytes per pixel including the guide, about 316 MiB at 3840 by 2160. One-sample captures use the range filter. A guide records one lens sample, so thin silhouettes and reflections can still blur. Use more samples or reduce `denoise` to retain more detail.

For a softer glow around bright edges, set `bloom` on `capture` or `photo`. The default is 0.13. Values from 0 to 4 scale the glow before the display curve. The renderer spreads highlights over a series of half-resolution and smaller images, using about 22 MiB of extra GPU memory for a 3840 by 2160 still. Set `bloom: 0` to skip those passes and their storage. Bloom leaves the EXR unchanged. The standalone `render.printShader()` uses a compact 7 by 7 filter with the existing two bindings.

### Photograph moving parts

Use `jointSamples` when a wheel, shutter or arm moves during an exposure. Draw the middle pose first. Pass the open and closed poses in the same joint order and units you use for `renderScene3D`.

```kd
let open = poses.slice()
let close = poses.slice()
open[28] -= 0.04
close[28] += 0.04
let photo = browser.Object.{ samples: 32, jointSamples: [open, close], sampling: "sobol" }
let trace = browser.Await(render.capture(world, photo))
```

Here joint 1 moves eight centimetres along X in a metre-scale scene. Supply two to sixteen equally spaced `Float32Array` poses. The renderer copies them before it reads back the scene. The camera and moving surfaces use the same shutter times. Geometry, shadows and reflections all see the sampled pose.

For a subset of the rig, set `shutterJoints` to the joint indices in the order you packed them. Each key then needs only 16 floats per listed joint. For the example above, use `shutterJoints: [1]` with `jointSamples: [open.slice(16, 32), close.slice(16, 32)]`. Joints outside that list keep their drawn transforms, even when a GPU pass supplied them.

The tracer interpolates transformed vertices and normals between keys. Add intermediate poses for a curved path or a fast turn. With a single sample, the exposure uses the midpoint. The renderer makes one acceleration structure covering all the poses. `trace.movingTriangles` counts the faces updated per sample and is absent when all the selected joints stay still.

Each moving vertex costs 32 bytes per key in the motion buffer. Use fewer keys or a smaller mesh if this buffer exceeds the GPU limit. Selection still uses the drawn pose. Keep all the geometry that can enter the frame during the exposure. Lights, vertex streams, UVs and material choices stay fixed. Use [a scene exposure](#photograph-a-moving-subject) when you need to change those too.

### Capture above the live resolution

Pass a single-sample 2D texture with the same aspect ratio and pixel format as the live frame. The camera keeps its framing and the live canvas stays at its original size. You own the target. Keep it alive until capture completes.

```kd
let flags = browser.Global().GPUTextureUsage
let plate = device.createTexture(browser.Object.{
    size: [7680, 4320],
    format: world.renderer.format,
    usage: flags.RENDER_ATTACHMENT + flags.COPY_SRC,
})
let still = browser.Object.{ target: plate, samples: 64, sampling: "sobol", interval: 64 }
let info = browser.Await(render.capture(world, still))
```

This example assumes a 16:9 frame. Check the device texture and memory limits before choosing 8K. The exposure uses 16 bytes per pixel for the light buffer, about 506 MiB at this size. The output texture, scene and optional guides need additional memory.

The renderer splits a large light buffer into horizontal bands to fit the per-binding and per-buffer limits. You can set `rowsPerBuffer` to cap the rows in a single buffer. The total memory stays the same. All bands must fit the display shader's storage binding limit. The result reports `width`, `height` and `bands`. Samples and filter taps use full-image coordinates across boundaries.

### Save a linear OpenEXR

Set `exr: true` to keep a linear RGB image for compositing alongside the displayed preview. This example attaches a download link to the page.

```kd
let photo = browser.Object.{ samples: 128, sampling: "sobol", exr: true }
let trace = browser.Await(render.capture(world, photo))
if !trace.cancelled {
    let env = browser.Global()
    let save = env.document.createElement("a")
    save.href = env.URL.createObjectURL(trace.exr)
    save.download = "frame.exr"
    save.textContent = "Download linear frame"
    env.document.body.append(save)
}
```

`trace.exr` is a Blob of uncompressed 32-bit floating-point scan lines. The B, G and R channels retain values above one. They use your scene's linear RGB space. Set the input color space in your compositor. With `exr: true` or `exr: "layers"`, the display exposure, denoiser, lookup table, vignette, grain and bloom only affect the preview. A sample clamp, if you request one, applies before accumulation.

To save the filtered RGB instead, set `exr: "denoised"`, `denoiser: "wavelet"`, a positive `denoise` and at least two samples. The file contains the last filter pass in scene-linear light, before exposure and grading. It has three channels and omits the extra layers.

A 3840 by 2160 frame takes about 95 MiB. Readback happens once after the last sample. `trace.exportMs` reports the time to read back and encode the file. Cancelled traces have no file. Revoke the object URL when you remove the link. Leave `exr` off to avoid the readback.

### Separate the subject from the background

Choose `exr: "layers"` for a single OpenEXR that carries linear RGB and eight more float channels. Give a prop the same ID in each frame so you can select it as it moves.

```kd
let shot = browser.Object.{ samples: 64, exr: "layers" }
shot.objectID = |mesh: browser.Value, row: f64, joint: f64| {
    if joint == 4 || joint == 5 { return 8 }
    return 1
}
let trace = browser.Await(render.capture(world, shot))
```

| Channels | Value |
|---|---|
| B, G, R | Linear color integrated over the aperture and shutter |
| Z | Distance along the camera's forward axis, in world units |
| N.X, N.Y, N.Z | World-space shading normal |
| albedo.B, albedo.G, albedo.R | Linear base color before lighting |
| objectID | Positive integer for the selected instance |

The extra channels describe the first opaque surface under the pixel center. A pinhole ray passes through thin sheets and ignores analytical lights. Misses give zero in all eight channels. The camera and geometry use the sample nearest the middle of the shutter, choosing the later sample in a tie. This keeps edges sharp for selection. The mask does not include reflections, blur or partial pixel coverage.

By default each ID is the joint index plus one. The optional callback receives the source mesh, zero-based instance row and joint index. Return an integer from 1 through 16777215. The tracer calls it once for each selected instance, including thin panes. Use `objectID` with `exr: "layers"` or the [objects view](#inspect-a-photo).

A 3840 by 2160 file takes about 348 MiB. The extra pass runs once after the exposure and shares the same scene buffers. It reads the film back in blocks of at most 8 MiB.

### Separate direct and indirect light

Add six float channels to an unfiltered negative. For example, use this shot to grade the bounce from a colored wall separately from the lamps.

```kuda
let shot = browser.Await(render.photo(world, browser.Object.{
    samples: 128, bounces: 3, exr: true, lightLayers: true, views: ["direct", "indirect"],
}))
```

Add `direct.R` to `indirect.R` to recover `R` in scene-linear space. Use the same operation for green and blue. To keep the surface channels and object mask as well, set `exr: "layers"`. A filtered negative (`exr: "denoised"`) can accompany the PNG views, but cannot carry the linear light layers.

Direct light includes the sky or a lamp seen by the camera and light reaching the camera after one reflection. Indirect light has scattered at least twice. A straight ray through a thin pane keeps its count. A reflection in the pane adds one. Kuda splits each path after applying the sample limit and averages both parts over the aperture and shutter.

Either light view or `lightLayers` uses another 16 GPU bytes per pixel during the exposure. The six extra EXR channels take 24 bytes per pixel. They share the original rays.

### Materials in traced stills

By default the tracer borrows the scene's textures for the duration of the exposure. Each hit keeps its instance UV rectangle, decal pigment and finish, fine detail and grain relief. The tracer projects a camera pixel onto the triangle to filter the extra maps. For later bounces it estimates the footprint with a wider cone.

If the scene supplies `openPBR`, the tracer uses the same opaque material layers as the live view at every bounce. For example, a brushed metal panel keeps the direction of its highlights in a mirror. The tracer samples the base and coat separately from the light sources. For a smoother reflection, increase `samples`.

Set `textured: false` to trace the packed materials alone. This omits OpenPBR layers, texture maps, smooth vertex normals and the lens shift correction. Use a centered lens in this mode.

### Add a thin glass cover to a still

Use `panes` for clear windows or protective covers drawn in a separate transparent pass. Supply one surface per sheet. Leave it out of the opaque meshes.

```kd
let glass = browser.Object.{ mesh: cover, ior: 1.5, tint: [0.96, 0.99, 1] }
let still = browser.Object.{ panes: [glass], samples: 128, bounces: 2, sampling: "sobol" }
browser.Await(render.capture(world, still))
```

Each pane's `mesh` uses the usual indexed vertices, instance rows and optional joints. The geometry follows the captured pose. The same `choose` callback and triangle limit apply. Color comes from the pane, so you can omit the mesh's material layer. The textured path uses smooth vertex normals. The packed path uses triangle normals.

The index of refraction `ior` ranges from 1 to 3 and defaults to 1.5. The two faces of an ideal sheet determine how much light reflects. A reflection consumes a bounce. Transmitted rays continue straight through and pick up the linear RGB `tint` once per crossing. Tint channels range from 0 to 1 and default to white. Direct light through the pane picks up the same transmission, including tint. After 16 transmissions, another sheet blocks the path.

Use this model when the two faces are close together and locally parallel. It omits the lateral shift through a thick slab and the focusing effect of a solid lens.

For explicit buffer ownership, per-instance rows or custom frame scheduling, use [the lower-level renderer](WEB_AND_GFX3D.md#draw-opaque-scene3d-meshes-with-gpu-culling) through `import std.scene3d`.

## Shared live-scene helpers (`bench/scene3d/live/scenekit.kd`)

`bench/scene3d/live/scenekit.kd` (`pkg scenekit`, `import x.browser`) collects the reusable browser-target primitives currently duplicated across the live Scene3D benchmarks (`controls`, `direction`, `pour`, `prism`, `whitecaps`, `tidal`, `study_check`, and `main`). Existing live scenes remain untouched until `feat/browser-geometry-streaming` lands.

| Group | Exports | Notes |
| --- | --- | --- |
| Math & Vec3 | `clamp`, `mix`, `smoothstep`, `vec3Diff`, `vec3AddScaled`, `vec3Cross`, `vec3Norm`, `planeDistance` | Matches `controls`, `direction`, `pour`, and `prism` formulas; `smoothstep` supports descending edges (`start > end`) and guards `start == end`. |
| Deterministic PRNG | `makeRng(seed)`, `nextRandom(rng)` | 32-bit LCG matching `whitecaps.kd`, normalizing negative/non-integer seeds and returning values strictly inside `(0, 1)`. |
| Camera rig & framing | `makeCameraRig(base)`, `resetRig(rig)`, `frameShot(rig, take, eye, target, lens, stop)`, `applyOffsets(rig, panX, panY, truck, pedestal, zoom)` | Keeps relative operator offsets separate from shot framing using the exact clamp bounds from `controls.kd` (`panY ±1.4`, `truck ±16`, `pedestal ±9`, `zoom [0.19, 3.2]`). |
| WebGPU texture & readback | `createHdrTexture(device, width, height, levels)`, `createReadbackBuffer(device, width, height)`, `capturePixels(target, seconds)` | Allocates `rgba16float` textures with mip-count validation, sizes readback buffers to `bytesPerRow * (height - 1) + width * 4` (256-byte row alignment), validates `COPY_SRC`/`COPY_DST`/`MAP_READ` usage flags and `rgba8unorm`/`bgra8unorm` (`-srgb`) formats, swaps B/R for BGRA8 into a packed RGBA8 `Uint8Array`, maps the exact byte range, snapshots `target` references before awaiting, and calls `unmap()` via `defer` after `mapAsync` succeeds. |
| Dock 07 timing & cadence | `percentileStats(values)`, `onTime(deltaMs, budgetMs)`, `dueSlots(elapsed, budget, early, since)`, `slowestWindow(intervals, windowSize)`, `makeFrameTimer(budgetMs)`, `recordFrame(timer, deltaMs)` | Non-mutating `count`/`mean`/`p50`/`p95`/`p99`/`p999`/`max`/`within` stats (all zeros when empty; `within` uses the `1000 / 120` ms budget), picosecond boundary tolerance (`1e-8` ms), fail-closed handling of zero/non-finite budgets and accumulator overflow, and sliding-window FPS with zero-span and overflow guards. |

Unit tests live in `bench/scene3d/live/scenekit_test.kd` (exporting `runAll()`) and cover formulas, determinism, camera clamping/reset/aliasing, mock WebGPU texture/readback/usage/footprint/unmap safety, and timing/cadence edge cases. Build both modules with `kuda build --target=browser` and invoke `runAll()` under Node.
