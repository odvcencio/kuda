# Compile and run a Selena pass graph

A graph connects compute, render and post-processing passes. Kuda checks the
shaders and their bindings together, schedules the work and assigns transient
textures to physical slots.

## Play the same scene in a browser and on a Mac

Run these commands from the Kuda checkout. Choose a new directory for
the mesh and a new filename for the page.

```sh
kuda run examples/selena/metal -- --web brooch-assets
kuda build --target=webgpu --assets brooch-assets --motion examples/selena/metal/motion.kd -o brooch.html examples/selena/metal/scene.sel
```

Open `brooch.html` in a WebGPU browser. The page contains the mesh, the
four-pass [Selena graph](../examples/selena/metal/scene.sel) and its
[Kuda animation](../examples/selena/metal/motion.kd). You can move or
share the HTML file alone. Append `?paused` to start on the reference pose.

On Apple Silicon, the same example can draw directly to a Metal window.

```sh
kuda run examples/selena/metal -- --live
```

Drag to turn the brooch and scroll to zoom. With focus on the picture,
press Space to pause or resume, arrows to turn and `+` or `-` to zoom.
Double-click or press Home or R to reset the view and time. You can
still move the camera while paused. The camera, object and light loop
every 24 seconds. Each frame updates a 144-byte uniform.

Close the Mac window or press Escape to exit. For an unattended preview,
use `--live --frames 120`. It opens without requesting focus, ignores
camera controls and closes after 120 frames.

## Swim through a streamed scene

[Parallax](../examples/selena/stream/scene.sel) animates 16,384 manta rays
in 32 schools. The GPU moves each ray, culls by viewing frustum and projected
size, compacts the visible poses and picks four detail pages. The material
deforms the fins and tail and adjusts the normals as they bend. Light patterns
move across the skin in world space. Water absorbs each color at a different
rate. The water pass writes the linear composite to `beauty`. A separate
display pass adds bloom, grades the colors, applies AgX and dithers the result.

Run these commands from the Kuda checkout. The release archive does not
contain this example or its server. Use a new asset directory and new HTML
files.

```sh
kuda run examples/selena/stream -- reef
kuda build --target=webgpu --assets reef --pages reef/geometry.bin --motion examples/selena/stream/motion.kd -o parallax.html examples/selena/stream/scene.sel
```

Open `parallax.html` in a WebGPU browser. Drag to turn, scroll to zoom,
press Space to pause and Home to reset. Add `?paused` to inspect the first
pose. To fetch only the detail pages the camera needs, build a smaller
page and serve it with the same bank.

```sh
kuda build --target=webgpu --assets reef --stream-pages reef/geometry.bin --motion examples/selena/stream/motion.kd -o reef/live.html examples/selena/stream/scene.sel
kuda run scripts/selena_serve -- reef/live.html reef/geometry.bin 8080
```

Visit [the local preview](http://127.0.0.1:8080/index.html). To watch
silhouettes give way to detailed geometry, append `--delay-ms 1500` to
the server command before starting it. Turn quickly to change demand
during the transfers. The [streaming interface](#stream-geometry-from-gpu-requests)
also works with your own meshes and ranker.

On an Apple Silicon Mac, `kuda run examples/selena/stream -- --verify ray.png`
renders the same graph offscreen on Metal. It checks the cold, promoted,
moved and animated frames and saves a snapshot. The native example feeds
pages from memory between renders. The browser example loads them over the
network.

### Focus a still in WebGPU

Use the `reef` assets above. Both the embedded and HTTP page modes support
progressive exposure. This example names the pass that writes the linear
water composite before the display grade.

```sh
kuda build --target=webgpu --assets reef --pages reef/geometry.bin --motion examples/selena/stream/motion.kd --accumulate water --focus-depth z -o lens.html examples/selena/stream/scene.sel
```

Open `lens.html`, select **Lens** or focus the canvas and press **F**.
Time stops. Try 2.78 m at f/1.2, then press **]** three times to bring
the distant water into focus. **[** halves the distance. Drag to turn,
scroll to zoom or press Home to reset the camera. The image refines over
2 to 64 samples. Changing the camera or replacing a mesh starts a fresh
exposure. The page stops submitting frames when the image settles.
When **Tap to focus** appears, tap the manta to focus on it. Tap clear
water to focus at the far end of the lens. A drag still turns the camera.
Select **Save EXR** to download the [linear frame](SELENA_FILM.md#save-a-webgpu-still)
before grading. You can save with or without `--focus-depth`.
Press **F** again to inspect the pinhole image or Space to play.

To open directly on a still, append
`?photo&focus=2.78&fstop=1.2&samples=32`. The three numbers are the
defaults. The browser holds time fixed across pupil and subpixel samples.
For a time interval that includes motion blur, use the native shutter
controls below.

### Export an ungraded frame

On an Apple Silicon Mac, choose a new filename and run the example from
the project root. The first command takes a sharp frame at time zero.
The second averages eight poses around the one-second mark.

```sh
kuda run examples/selena/stream -- --exr ray.exr
kuda run examples/selena/stream -- --exr flight.exr 24 8
```

The optional frame number runs from 0 through 1439 at 24 fps. Choose
1 through 16 samples. With more than one, the camera opens for 1/48 of
a second, centered on the requested frame. At frame zero the shutter
wraps around the 60-second loop. If a sample needs different meshes,
the renderer loads them and redraws at the same time before adding it
to the exposure.

The 1536 × 1536 [OpenEXR](SELENA_FILM.md#capture-a-linear-hdr-pass-on-metal)
stores scene-linear B, G and R as 32-bit floats. Values above 1 survive.
The browser and `--verify` preview include the display pass. Use the EXR to
set your own exposure and grade.

### Focus through an aperture

In the opening pose, the eyes of the nearest ray are about 2.78 meters
from the camera. To hold them in focus while softening the distant school,
sample the pupil of a 32.04 mm lens at f/1.2. The two commands use the
same sample pattern.

```sh
kuda run examples/selena/stream -- --exr focused.exr 0 32 --lens 2.78 1.2
kuda run examples/selena/stream -- --png focused.png 0 32 --lens 2.78 1.2
```

The two lens values are axial focus distance in meters (1 through 120)
and f-number (0.81 through 64). A smaller f-number opens the pupil and
softens objects further from the focus plane. With `--lens`, supply a
frame and 2 through 64 samples. Each sample moves the eye, offsets the
projection and samples a fraction of a pixel. Both levels of culling
cover the full aperture. A lens sample can reveal an object behind a fin
even when the center of the pupil cannot see it.

The `--png` proof compresses highlights and writes 16-bit sRGB after
averaging the linear samples. It omits the browser's bloom and creative
grade. The [camera primitives](SELENA_FILM.md#focus-a-ray-and-a-raster-camera)
also work with other scenes.

### Cull a million animated instances

Use the same geometry, camera and shading passes with the
[larger graph](../examples/selena/stream/wide.sel).

```sh
kuda build --target=webgpu --assets reef --stream-pages reef/geometry.bin --motion examples/selena/stream/motion.kd -o reef/wide.html examples/selena/stream/wide.sel
kuda run scripts/selena_serve -- reef/wide.html reef/geometry.bin 8080
```

Stop the earlier preview first, or choose another port. For an offline
copy, switch to `--pages`. Use `--verify-wide` in place of `--verify` for
the corresponding offscreen Metal check. Use `--exr-wide` in place of
`--exr` to capture the larger scene. The corresponding PNG mode is
`--png-wide`. For frame zero, try a focus distance of 3.13 meters.

The virtual population is 1,048,576. A compute pass tests 16,384 pairs of
opposite clusters, each cluster containing 32 swimmers. It can reject
whole clusters before evaluating individual poses. Each swimmer's ID and
the animation clock determine its motion, so a swimmer reentering the
camera resumes at the correct phase. The next tests reject swimmers outside
the frustum and those with projected radius below about 1.13 pixels at
1024 × 1024. Only survivors reach the indirect draws. The number visible
depends on the camera and time.

The larger graph keeps the same four geometry slots. It reserves more
storage for cluster lengths, compacted poses and draw inputs. Both graphs
reserve 45 MiB for render targets. Their declared resource budgets are
48 MiB and 72 MiB respectively. Inspect
both allocations with `kuda selena --plan examples/selena/stream/wide.sel`
and the canvas counters described below.

## Inspect a smaller graph

Start with a fresh output directory.

```sh
kuda check examples/selena/graph/scene.sel
kuda selena --plan examples/selena/graph/scene.sel
kuda build -o enamel examples/selena/graph/scene.sel
```

The [example](../examples/selena/graph/scene.sel) places eight copies of an
indexed mesh. It uses [one shader file](../examples/selena/graph/enamel.sel)
for both the placement kernel and the material. A [second file](../examples/selena/graph/resolve.sel)
filters highlights and tone maps the result.

```selena
@budget(maxSide = 1024, vram = 13MiB, commands = 2048)
graph Enamel(size: uvec2) {
    uniform view: enamel
    buffer span: upload(u32, 2)
    buffer poses: storage(vec4, 8)
    buffer draws: storage(u32, 5)
    resource hdr: texture2d(rgba16float, size)
    resource depth: textureDepth2d(size)

    pass finish = post resolve(view, selScene: hdr) -> color(swapchain)
    pass shade = render enamel(view) indirect(poses, draws, 1)
        -> color(hdr), depth(depth) clear(0.014, 0.024, 0.036, 1)
    pass arrange = compute enamel.place(frame: view, ranges: span,
        instances: poses, args: draws) dispatch(1, 1, 1)
}
```

## Follow the data

1. `arrange` dispatches one workgroup of eight threads. The application
   supplies two unsigned 32-bit words in `span`, the first index and the
   index count. The kernel writes eight poses and one five-word indexed
   draw command. Change `orbit.x` in the view uniform to turn the ring.
2. `shade` reads the poses and draw command. It uses the application's
   vertex and index buffers, transforms and viewport. It clears the depth
   and HDR targets and shades the mesh with a clear coat.
3. `finish` samples `hdr` through the post shader's `selScene` binding and
   writes the display color to `swapchain`.

The resolver is declared first. Kuda places it last because its input comes
from `shade`. The plan lists passes in execution order. Each `index`, entry
in `needs` and `pipeline` owner uses the zero-based **declaration** index.
For this example the order is `[2, 1, 0]`. A pipeline owner identifies the
first pass that uses the same shader alias and stage.

## Find sources and use the output

A pass that uses `render enamel(view)` reads `enamel.sel` beside the graph.
A compute pass also names the kernel, as in `compute enamel.place(...)`.
A uniform block belongs to its declared shader. A reader may use a prefix
of that block with matching names, types, counts and offsets.

Use `--shader` to supply a different source or select a material from one
file. Paths supplied this way start at the working directory. Each alias
accepts at most one override.

```sh
kuda selena --check --shader enamel=examples/selena/graph/enamel.sel#Enamel examples/selena/graph/scene.sel
```

The build writes one directory per alias. Each contains its own
`plan.json`, WGSL and Metal stage files and any uniform defaults.
The compiler writes the root `plan.json` last. Treat it as the completion
marker. To execute the graph from Kuda, use the source and shader strings
with [CompileNativeGraph and RenderGraph](#run-a-graph-on-metal).
`std.selena.DispatchCompute` runs standalone storage kernels.

The version 1 root plan contains the following data.

| Field | Meaning |
| --- | --- |
| `kind`, `version`, `name` | The word `graph`, the number 1 and the name of the graph |
| `maxSide`, `budgetBytes`, `commandLimit` | The values of `@budget` |
| `targetCount`, `targetBytes` | Number of physical textures and their size at `maxSide` |
| `bufferBytes` | Total size of the declared buffers |
| `programCount` | Number of distinct pipelines |
| `onceCount`, `usesTiles` | Number of `once` passes, and whether a dispatch uses `tiles` |
| `shaders` | Relative plan paths and the stages used by the graph |
| `uniforms` | Names and shader owners of parameter blocks |
| `textures` | Format, optional fixed extent, sampling, repeat mode and physical slot for each owned target |
| `buffers` | Element type, count, bytes, mode and use as instance or indirect data |
| `passes` | Dependencies, program owners, materials, binding sources, dispatch sizes and attachments |
| `firstCommands`, `nextCommands` | Command bytes before application uploads on the first and following frames |
| `frameBytes` | Size of the first frame in [KGPU, the binary format for GPU commands](WEB_AND_GFX3D.md#draw-a-3d-scene). It includes the header, commands, WGSL, binding records and declared buffer uploads. |
| `slots` | Persistent KGPU slots needed by the plan |

A texture with no width or height follows the surface size unless marked
external. Physical slot zero is valid. External textures and the swapchain
have no physical slot. For render inputs, `binding` and `samplerBinding`
refer to the WGSL group. Metal uses `metalIndex` in the texture and sampler
tables. Compute bindings keep their declared indices.

## Set a budget

At 1024 × 1024, `rgba16float` takes 8 MiB and `depth32float` takes 4 MiB.
The three buffers add 156 bytes. The 13 MiB budget admits the graph.
Changing it to 12 MiB makes `kuda check` reject the graph. The budget covers
physical targets at the declared maximum size and declared GPU buffers.
Account separately for external textures, the swapchain, mesh uploads,
driver allocations and application memory. Each buffer is limited to 16 MiB.

Use `once` before the pass kind to retain an initialization result. The
scheduler keeps those targets live across frames. Other targets of equal
format and extent can reuse a slot **after** the last read. A read and a
clear in the same pass cannot share the slot. Use `load(hdr)` to layer
additional draws over an earlier color clear.

Optional passes share one `when(count)` gate. Only gated passes can read a
gated texture. A regular compute pass reading a conditionally written buffer
must supply a compatible upload, for example `pyramid: pyramid or noDepth`.
The plan records the alternate binding and the disabled command counts.
`tiles(n)` on a dispatch X or Y axis means round the corresponding surface
extent up to groups of `n` pixels.

## Compile from Kuda

```sh
kuda run examples/selena/graph
kuda test examples/selena/graph
```

The [Kuda program](../examples/selena/graph/main.kd) reads the three files
and prints the same plan as `kuda selena --plan`. Use `GraphSources` to
discover distinct aliases, fill their `source` fields and call
`CompileGraph`. Both functions run in memory without file or GPU access.
The aliases borrow the graph source. Keep all source text alive until
compilation returns. The result owns its plan and diagnostic bytes.

On failure, read `line` and `message[..messageBytes]`. A nonzero
`failedShader` names the source at index `failedShader - 1` in the supplied
shader slice. A graph can contain up to 64 passes, 63 textures, 64 buffers
and 64 uniform blocks. One pass can have 1 through 128 indirect draws. The
graph source is limited to 128 KiB, and the CLI reads the graph and its
shaders into a shared 12 MiB source buffer.

## Open a graph in a browser

Save this graph as `sky.sel`.

```selena
graph Sky(size: uvec2) {
    uniform view: paint
    pass show = render paint(view) -> color(swapchain)
}
```

Put `paint.sel` beside it.

```selena
material Sky kind screen {
    surface(screen) -> color { return vec3(0.12, 0.45, 0.72) }
}
```

```sh
kuda build --target=webgpu -o sky.html sky.sel
```

Open the new file in a browser with WebGPU and hardware acceleration.
If the browser blocks WebGPU on local files, serve the file over HTTPS
or localhost. The page embeds the linked graph, WGSL, data and player.
This example needs no network requests. Kuda compiles the
[player](../stdlib/selena/browser/player.kd) with its browser backend.

For a mesh or simulation, add `--assets directory`. The compiler reads
only files named by the graph. Use little-endian binary blocks.

| File | Contents |
| --- | --- |
| `vertices.bin` | Eight `f32` values per vertex for position, normal and UV. Omit it if a compute pass supplies every vertex buffer. |
| `indices.bin` | Three `u32` indices per triangle for indexed draws |
| `<name>.bin` | A required block for each `upload`. An optional override for a uniform, history or feedback buffer. Each block has the declared byte size. |
| `<texture>.bin` | One file per external texture. A `u32` width and a `u32` height precede the tightly packed rows, starting at the top left. Both dimensions must be in 1..2048. |

A render uniform starts with identity transforms and the shader defaults
unless you supply an override. The page keeps storage and feedback on
the GPU.

For an external texture, use the graph's declared format. Both
`rgba8unorm` and `rgba8unorm-srgb` take four bytes per texel.
`rgba16float` takes four little-endian half floats. A `depth32float`
texel is one finite `f32` from 0 to 1. The player uploads color maps
once. A Selena pass copies each imported depth map from an unfiltered
`r32float` texture into a depth attachment before the first frame.

### Animate a view

Add `--motion motion.kd` to compile a numeric Kuda file to WebAssembly.
The graph needs a uniform named `view`. Kuda checks the following signature
and the exported memory when it builds the page.

```kd
func Animate(seconds: f64, yaw: f64, pitch: f64, zoom: f64, mut view: []mut u8) -> bool
```

The function gets elapsed seconds, rotation in radians, a zoom factor
and the same mutable block on each frame. Start with the layout of
`view`, as listed by `kuda selena --plan paint.sel`. Return false to stop
on an invalid block. Drag to turn, scroll to zoom and use Reset to return
to time zero. With focus on the picture, use Space, the arrow keys,
plus, minus and Home. The page starts paused for reduced motion.

For [progressive stills](#focus-a-still-in-webgpu), pass
`--accumulate PASS` and provide a second export in the motion file.

```kd
func Expose(sample: f64, samples: f64, focus: f64, fNumber: f64, mut view: []mut u8) -> bool
```

Kuda first calls `Animate` at a fixed time, then `Expose` with a zero-based
index, the total sample count, the focus distance in meters and the
f-number. Use the mutable view for one sample's projection and culling
bounds. The player restores the unjittered block after queueing each draw.
See [motion.kd](../examples/selena/stream/motion.kd) for a balanced
disk sampler that also covers each subpixel stratum.

Choose an opaque post pass that clears one internal `rgba16float` output
on every frame. A later pass must sample the result. Kuda rejects a depth
attachment, a conditional writer, a layer or a physical slot another pass
can overwrite. The first sample replaces the old image. Each later sample
contributes a weight of `1 / (sample + 1)` through WebGPU blending in
the same half-float target. This trades precision for a fixed footprint.
The display grade runs after the blend.

To focus on a visible surface, also pass `--focus-depth TEXTURE`. Name
an internal `depth32float` attachment with a private slot and a single
unconditional writer on every frame. Add this export to the motion file.

```kd
func FocusDistance(depth: f64, view: []u8) -> f64
```

The player dispatches a Selena compute kernel for one pixel of the last
sample and reads back four bytes. The kernel sees the depth of that
sample, which can vary at a silhouette. Convert the normalized depth
to an axial distance in meters using the restored view. Return 1 through
120 to set focus or zero to decline the tap. Parallax inverts its own
projection and maps clear depth to the far plane. The player drops the
result if the view or resident geometry changes during the readback.

Append `?paused&size=1024` to inspect the first frame at a fixed resolution.
Otherwise, the square canvas follows the display scale up to the graph's
`maxSide`. Use `?count=8` for a graph with conditional passes. The default
of zero skips those passes and uses their fallback buffers.

### Embed a graph in a page

Load the compiled HTML in a square iframe with `?embed&paused`. The canvas
fills the frame and keeps drag, keyboard and tap-to-focus controls. Wheel
and vertical touch scrolling stay with the page. Embedded playback stops
submitting work out of view and resumes without advancing the scene clock
by the time spent offscreen. Leave off `paused` for autoplay that respects
the reader's reduced-motion preference.

From a same-origin Kuda browser module, find `frame` in the iframe's
`contentDocument`. Its `selena` property becomes available when the canvas
fires `selena-ready`. Check the property first in case the event already
fired. It clears on device loss. No cross-origin message channel is needed.

Use `?embed&transparent` to draw a model over HTML or another scene.
Set `color-scheme: dark` on the iframe itself to match the player.
Browsers may paint an opaque backdrop when the frame and document
disagree about the color scheme, even if the canvas is transparent.
The player clears the page background and configures the WebGPU surface
with premultiplied alpha. Clear uncovered pixels to transparent black.
If a post pass resolves partial coverage, multiply the final display RGB
by that coverage and write the coverage to alpha. An opaque sky or a post
pass that writes alpha 1 everywhere will still hide the page underneath.
Check `canvas.selena.transparent` before hiding a fallback illustration.
Standalone pages and embeds without `transparent` keep an opaque surface.

An ordinary `surface(screen) -> color` writes alpha 1. To preserve a
transparent silhouette through a post pass, declare a `vec4` output and
return a `Fragment`. This example unpremultiplies filtered light before
tone mapping so a partially covered edge keeps its color.

```sel
material Film kind post {
    output rgba: vec4
    surface(screen) -> Fragment {
        let pixel = sceneColor(screen.uv)
        let light = pixel.rgb / max(pixel.a, 0.0001)
        let rgb = linearToSRGB(toneAgX(light))
        return Fragment(vec4(rgb * pixel.a, pixel.a))
    }
}
```

Each post color output needs a matching graph attachment. As with mesh
passes, declare graph outputs as `vec4` in consecutive location order.
Post shaders still cannot declare depth outputs or render state.

| Call on `canvas.selena` | Result |
| --- | --- |
| `setPlaying(false)` | Pause at the current time. Use `true` to leave exposure mode and play. |
| `reset()` | Restore the first frame and camera without changing playback. |
| `expose(2.78, 1.4, 16)` | Freeze the scene and accumulate 16 samples at 2.78 m and f/1.4. Only present with `--accumulate`. |

`expose` returns false without changing the camera if the focus is outside
1–120 m, aperture outside f/0.81–64 or sample count outside 2–64 whole
samples. Read `canvas.dataset.exposure` for `off`, `sampling` or `ready`.

#### Change a material without replacing the frame

The optional motion export below lets a page adjust a scene while it plays
or while it is paused. For example, a view with a mode at byte 152 can
switch between three ways of shading the same mesh.

```kd
func Control(channel: f64, x: f64, y: f64, z: f64, mut view: []mut u8) -> bool {
    guard channel == 0.0 && y == 0.0 && z == 0.0 && view.len == 176 else {
        return false
    }
    guard x == 0.0 || x == 1.0 || x == 2.0 else { return false }
    let bits = math.f32_bits(x as f32)
    for i in 0..4 {
        view[152 + i] = (bits >> ((8 * i) as u32)) as u8
    }
    return true
}
```

Call `canvas.selena.control(0, 2, 0, 0)` to select mode 2. Kuda checks the
signature before emitting the page. The first argument must be a nonnegative
safe integer, and the other three must be finite. The scene owns their meaning.
Return true to keep the edit, restart any exposure and schedule a frame.
Return false to restore the previous view bytes. Keep edits in the view and
leave those bytes alone in `Animate`. The player preserves the clock, camera,
geometry and GPU allocations.

### Frame scheduling

The player compiles pipelines asynchronously and records reusable WebGPU
render bundles. It keeps the mesh, pipelines, buffers and fixed targets
across frames and rebuilds size-dependent views on resize. A `once`
draw repeats only when its target was replaced. The player retains
one-time compute results and fixed images. At most three
frames can await completion. A full queue delays the next animation frame
and preserves the latest input. Only a current canvas texture is presented.
The same Selena bounds kernel checks indirect arguments on both platforms.
Use zero for the first instance on adapters without
[`indirect-first-instance`](https://www.w3.org/TR/webgpu/#indirect-first-instance).

### Stream geometry from GPU requests

Keep a fallback mesh in `vertices.bin` and `indices.bin`. Use
[`std.selena.PackMeshPages`](../stdlib/selena/paging.kd) to build a
geometry bank. Pass a slice of `MeshPage` records, the physical slot count,
the fallback vertex and index counts, and a separate destination buffer.
The return value is the byte count to write. Zero means the input or
capacity was invalid. Each page uses the same vertex and triangle formats
as the fallback, with indices local to that page.

Choose one delivery mode when you build the page.

- `--pages assets/geometry.bin` embeds the directory and payloads. The
  browser decodes just the requested pages. You can move the HTML alone.
- `--stream-pages assets/geometry.bin` embeds the directory and filename
  only. Serve the bank next to the HTML under its original basename.
  Use letters, digits, underscores or hyphens followed by `.bin`.
  The server must support same-origin byte ranges and return HTTP 206
  with the exact `Content-Range`. For a local preview run
  `kuda run scripts/selena_serve -- page.html assets/geometry.bin 8080`
  and open the printed address. The server only listens on loopback.

Both modes use the same shader interface.

1. Declare `buffer pages: upload(u32, 2N)`, replacing `2N` with twice the
   number of virtual pages. A compute pass reads this table each frame.
   Kuda supplies it automatically and ignores any `pages.bin` file.
   For page ID `j` from 1 through N, words `2*(j-1)` and `2*(j-1)+1` hold
   the first index and index count. A zero count means use the fallback.
2. Write indexed indirect draws against the shared mesh. The fallback
   starts at index zero. Resident indices already include the vertex
   offset for their slot, so set the base vertex to zero.
3. Write a `feedback(u32, 16)` buffer from compute each frame. Use words
   0–7 for your own counters. Word `8+i` requests a one-based page ID
   for physical slot `i`. Zero makes no new request. Use distinct nonzero
   IDs and preserve each winner's slot while it stays in demand. A graph
   can address up to 4,096 pages and one to eight physical slots.

Each slot reserves the largest vertex stream and largest index stream in
the bank. Kuda checks the fallback and slots against the graph's memory
budget alongside the planned buffers and textures. The browser reuses
these GPU allocations and queues at most one transfer per slot. A newer
request cancels an obsolete transfer. A late result cannot replace the new
selection. The Kuda WebAssembly validator checks the payload, including
its checksum, finite vertex data and index bounds, before rebasing indices.
Writes to both geometry buffers precede publication of the page table.

If a transfer fails, the old occupant stays available and the missing
page can still draw its fallback. **Retry detail** repeats only failed
requests for the current view. Paused scenes redraw after successful
uploads without advancing the animation clock.

Streaming turns on the 64-byte feedback readback. Inspect the
canvas's `data-stream-source` (`embedded` or `http`), `data-stream-slots`
(current page IDs), and `data-stream-error` for the latest unresolved
delivery error. The comma-separated fields of `data-stream` are page count,
slot count, slot capacity in bytes across the heap, resident count, resident
bytes, uploads, evictions, pending requests, total requests, discarded
requests, failures, settled frame and peak pending requests. The two byte
counts exclude the pinned fallback. A settled frame of zero means the GPU
has yet to confirm the current requests against the published table.

### Read a small result without stalling the frame loop

Try a graph that animates ten bars entirely on the GPU. The
[compute shader](../examples/selena/feedback/meter.sel) changes the
instance positions, fills the indirect draw arguments and increments
a frame counter. It needs neither a mesh file nor a motion module.

```sh
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
```

Open `pulse.html?feedback` to opt into asynchronous readback. The
graph declares one `feedback(u32, 16)` buffer. Each submission copies
its 64 bytes into one of three reusable buffers. The player waits
asynchronously for both mapping and GPU completion before it recycles
that slot. Only streaming graphs enable readback by default. For other
graphs the buffer stays on the GPU until you opt in with `?feedback`.

The canvas fires `selena-feedback` for each new latest result.
`event.detail.frame` is the one-based submission number, and
`event.detail.words` is a copied `Uint32Array`. You can also inspect
`data-feedback-frame` and `data-feedback` on the canvas. A delayed
result from an older frame cannot replace a newer one. On the first
paused frame (`?paused&feedback`), the first two words are 1 and 10.

On Apple Silicon, run `kuda run examples/selena/feedback` from the
checkout. The [native example](../examples/selena/feedback/main.kd)
checks 12 submissions with three frames in flight. It reads four
pixels on the first frame and all 16 feedback words on every frame.

### Check browser output

The [Kuda browser check](../scripts/selena_webgpu/main.kd) expects
`GPU_CHROME_ENDPOINT` from a headless Chromium test runner. Use a
loopback browser WebSocket URL. The check opens its own tab and closes
it when done. Pass an absolute path to the live page and a new directory.

```sh
kuda run scripts/selena_webgpu -- "$PWD/brooch.html" frames
kuda run scripts/selena_webgpu -- --pixel "$PWD/sky.html" 31 115 184
kuda run scripts/selena_webgpu -- --feedback "$PWD/pulse.html" 10
```

To exercise Parallax, pass the embedded page or its loopback HTTP URL.
Each check needs a new output directory for screenshots. The HTTP check
also inspects the partial responses observed by Chrome.

```sh
kuda run scripts/selena_webgpu -- --frames 600 --stream "$PWD/parallax.html" local-frames
kuda run scripts/selena_webgpu -- --frames 600 --stream http://127.0.0.1:8080/index.html served-frames
kuda run scripts/selena_webgpu -- --exposure "$PWD/lens.html" focused-frames
kuda run scripts/selena_webgpu -- --exposure --pick --exr "$PWD/lens.html" "$PWD/lens-exports"
```

`--pick` clicks the background and the manta and checks the change in
focus and eye detail. `--exr` uses a separate browser context and needs
an absolute path to a new directory the browser can write. It compares
two downloaded files, including dimensions, channel order and highlights.

For the next test start the preview server with `--delay-ms 1500`. The
check turns the camera with requests pending, verifies that stale pages
never reach the heap and compares the same paused view before and after
promotion. It also interrupts replacements with the heap full and checks
that **Retry detail** recovers the missing meshes without resetting the
camera. The last command deliberately opens a page that needs HTTP as a
local file. The fallback should stay visible without repeated downloads.

```sh
kuda run scripts/selena_webgpu -- --stream --churn http://127.0.0.1:8080/index.html interrupted-frames
kuda run scripts/selena_webgpu -- --stream --missing "$PWD/reef/live.html" fallback-frames
```

The streaming check expects the example's first eight feedback words in
order. They count frames, total population, visible instances, culled
instances, full meshes, fallback meshes, nearby instances and distinct
pages requested by nearby instances. Other graphs can use their own
meaning for these eight words.

The first command checks input, motion, pause, reset, the number of
pending frames and a narrow viewport. It saves desktop, mobile and
canvas images. The second checks the sky at its center. Supply two RGB
triples to check the center before and after resizing the canvas from
1024 to 390 CSS pixels. Four triples sample the desktop quadrants in
reading order. Add a
final integer to set the graph's conditional count. The third command
checks a counter in word zero and the given value in word one on both
sides of a play and pause cycle.

For a longer run, count new frames after pressing Play. For example,
verify that Pulse still reports the latest GPU result
after at least 600 more submissions.

```sh
kuda run scripts/selena_webgpu -- --frames 600 --feedback "$PWD/pulse.html" 10
```

Use `--frames N` before the brooch path or `--feedback`. The minimum
and default are four so at least one slot gets reused. The checker
waits for GPU completions and fails if playback stops making progress
for 20 seconds. The browser can present extra frames before pause
takes effect. On WSL, put `--windows` first to open a drive-mounted
file in Windows Chromium.

Compare a native reference PNG with the initial 1024 × 1024 canvas
capture without a browser connection.

```sh
kuda run scripts/selena_webgpu -- --compare brooch.png frames/canvas.png
```

## Run a graph on Metal

To render a [cloisonné brooch](../examples/selena/metal/main.kd) on
Apple Silicon macOS, run these commands from the Kuda repository root.
Choose a new filename for the PNG.

```sh
kuda check examples/selena/metal/scene.sel
kuda run examples/selena/metal -- brooch.png --verify
```

The [graph](../examples/selena/metal/scene.sel) places eight copies of
a mesh generated in Kuda. It uses one compute dispatch to write their
poses and an indexed draw. The shadow and color passes share those
buffers. The first renders a 1024 × 1024 shadow map. The second shades
the enamel and gold into a 2048 × 2048 HDR image with a depth attachment.
The [post shader](../examples/selena/metal/resolve.sel) averages four
samples per pixel in linear light, adds the cast shadow and bloom, then
tone maps and encodes the final 1024 × 1024 image. The intermediate
textures occupy 52 MiB.

Use `--verify` alone to check the draw, shadow, post samples, camera and
instance updates without saving an image. The program submits four frames
together. They share the mesh, shadow map, transient textures and pipelines.
On a machine without Metal,
`kuda test examples/selena/metal` checks the mesh, schedule, uniforms
and application bindings. To build a Mac executable from another host,
run `kuda build --platform=darwin/arm64 -o brooch examples/selena/metal`.
The executable reads the four `.sel` files under `examples/selena/metal`
relative to its working directory.

On Apple Silicon macOS, run the [small render tests](../examples/selena/graph_tests/main.kd)
to check actual pixel values, indirect draw ranges and GPU feedback.

```sh
kuda run examples/selena/graph_tests
```

### Keep GPU resources between frames

For continuous rendering, compile the graph once. A `GraphSession` keeps
the device, command queue, compiled pipelines, buffers and targets alive.
The [offscreen example](../examples/selena/graph_tests/live.kd) exercises
out-of-order collection. The [window example](../examples/selena/window_tests/main.kd)
renders directly to a Metal layer and reads back a small feedback buffer.

1. For offscreen work, call `OpenGraph` with a compiled graph, its stage
   bytes, one `GraphFrame`, the initial bindings, one to three slots and an
   empty session. Use `/gpu:rw`. The runtime copies the inputs. You may
   release the caller's buffers after the call.
2. For a window, call `OpenGraphWindow` and then `OpenWindowGraph`. Pass
   the window handle immediately before the session. Both calls require
   `/window:rw` and `/gpu:rw`. Use the main thread. One window can have
   one attached session. `OpenGraphWindowMode` also supports
   `WindowPassive` for a visible window without focus and `WindowHidden`
   for testing. Combine either mode with `WindowLockAspect` to preserve
   the aspect ratio.
3. Mark each changing uniform or upload with `perFrame: true` at open.
   Each `SubmitGraph` supplies exactly those blocks, in any order.
   A successful result carries a ticket. Frame slots have separate input
   storage and feedback. Submissions advance shared history in queue order.
   A `once` pass runs on the first submission.
4. Call `PollGraph` to check a ticket or `CollectGraph` to check and
   release it in one call. Both return `GraphPending` until completion.
   Pass empty pixel and feedback slices to discard outputs. An offscreen
   capture needs exactly `width * height * 4` bytes for RGBA8. Window
   sessions present BGRA8 directly and require an empty pixel slice.
   Either path accepts 64 bytes for a declared feedback buffer.
5. Call `CloseGraph` to drain outstanding submissions. Then call
   `CloseGraphWindow` if you opened a window. Closing the window while
   a session owns it returns `GraphBusy`.

Poll the window with `PollGraphWindow` even when the queue is full.
Each poll replaces the input fields in `DisplayWindow`. Consume them
before polling again. The [live example](../examples/selena/metal/live.kd)
accumulates drag in drawable pixels, wheel motion in logical points and
arrow and zoom key repeats in steps. Right and down are positive.
Skip minimized frames. The current limits are one window and eight sessions
per process, and 2,048 pixels per axis, subject to `maxSide`.

Desktop tools can use `selena.PollDesktopWindow(&mut display)` in place of
`PollGraphWindow`. The result carries absolute pointer coordinates in
drawable pixels from the top left, the current left button state, and at
most one key press or button transition per poll. Read wheel deltas from
`display.scrollY`. A key press includes its macOS key code, modifiers
and one Unicode scalar when available. Multi-scalar text composition
requires a separate text input client. Escape and Command-W go to the
application in this mode. Command-Q still requests a graceful close.
The original three-word and nine-word poll formats keep their behavior.

When the drawable size changes, stop submitting, collect every ticket
and call `selena.ResizeGraph(&session, display.width, display.height)`.
Use the latest values from `PollGraphWindow`. For an offscreen graph,
pass the desired width and height directly. A completed ticket still
owns its old readback size until collection. Resizing with outstanding
tickets returns `GraphBusy`. A mismatch with the window returns
`GraphWindow`. An extent outside the graph's limits returns `GraphExtent`.

The same handle retains pipelines, geometry, history, external textures
and fixed targets. The runtime recalculates tiled dispatch counts. The
next submission repeats only those `once` draws whose images changed
size. Replacement textures must fit alongside the old ones during the
resize so an allocation failure can leave the session intact. The
[resize example](../examples/selena/graph_tests/resize.kd) checks a
fixed target and a viewport-sized target that start at the same size.

Polling and collection never wait for GPU completion. If every frame
slot is in use, submission returns `GraphBusy`. Collect a ticket and
retry with the latest inputs. Window submission can still wait up to
one second for a [Metal drawable](https://developer.apple.com/documentation/quartzcore/cametallayer/allowsnextdrawabletimeout).
A collected ticket or a closed handle returns `GraphStale`. Use
`GraphMessage` for a description of a status code.

To test presentation on Apple Silicon macOS, run either command.

```sh
kuda run examples/selena/window_tests
kuda run examples/selena/window_tests -- --visible
```

The first uses a hidden layer. The second briefly shows a window without
taking focus. Both check depth feedback before and after a resize.

### Render a three-second loop

```sh
kuda run examples/selena/metal -- orbit.png --loop
```

Use a new output path. The [animation](../examples/selena/metal/loop.kd)
turns the eight petals by one eighth of a revolution as the camera tilts
and returns. Each petal finishes where the next one started. The program
omits the duplicate endpoint. It renders 72 views at 384 × 384 pixels
in batches of 24 and writes them to one [animated PNG](SELENA_FILM.md#stream-a-sequence-of-gpu-frames).
The 16 MiB buffer holds a second of captured images and one encoded part.
The file takes about 41 MiB. Use a viewer that plays animated PNGs.

In a full-screen post pass, `screenSize()` gives the output dimensions
in pixels. `sceneSize()` gives the dimensions of the input texture. The
[resolve shader](../examples/selena/metal/resolve.sel) uses the ratio to
spread its samples across the output pixel. It uses four HDR samples at
1024 × 1024 and nine bilinear samples for the smaller animation.

### Render a solid color

The following program fills a 16 × 8 image. Save it as `tile.kd` and run
`kuda run tile.kd`. It prints `RGBA 64 128 255 255` on Metal. On a platform
without Metal it prints `no native graph backend on this platform` and exits
with status 1.

```kd
pkg tile

import std.selena

func main() -> i32 uses /gpu:rw, /io/stdout:wo, /io/stderr:wo {
    let source = """
        graph Tile(size: uvec2) {
            uniform view: fill
            pass show = render fill(view) -> color(swapchain)
        }
        """
    let fill = """
        material Fill kind screen {
            surface(screen) -> color { return vec3(0.25, 0.5, 1.0) }
        }
        """
    let shaders = [selena.GraphShader.{ alias: "fill", source: fill }]
    var program: selena.NativeGraph
    var stages: [8192]u8
    var report: selena.GraphOutput
    guard selena.CompileNativeGraph(source, shaders[..], stages[..], &mut program, &mut report) else {
        eprintln("{}", report.message[..report.messageBytes].as_str())
        return 1
    }
    let frame = selena.GraphFrame.{ width: 16, height: 8 }
    var rgba: [512]u8
    var inputs: [1]selena.GraphBinding
    let draw = selena.RenderGraph(&program, stages[..], &frame, inputs[..0], rgba[..])
    if draw.err != 0 {
        eprintln("{}", selena.GraphMessage(draw.err))
        return 1
    }
    println("RGBA {} {} {} {}", rgba[0], rgba[1], rgba[2], rgba[3])
    return 0
}
```

`CompileNativeGraph` checks the same graph as `CompileGraph` and writes
its Metal stages and default uniforms to the byte pool you provide. Keep
the source strings and that pool alive and unchanged while using the
program. The report owns its JSON and diagnostics. Reuse the program when
only frame data changes.

Each `RenderGraph` call opens a fresh offscreen session. It builds each
distinct pipeline once for that call, uploads inputs, and allocates one
texture per physical slot. One command buffer per frame runs compute,
draw and post passes in schedule order. GPU-generated instance and draw
buffers stay on the device between passes. The call waits for completion
and by default copies the last display image into the caller's tightly packed,
top-down RGBA8 buffer. It opens no window. To save display-ready sRGB
codes, use [EncodePngRGBA8](SELENA_FILM.md#save-a-display-ready-gpu-frame).

### Supply a frame

| Input | Layout |
| --- | --- |
| `GraphFrame.width`, `height` | Display extent in pixels, each from 1 through the graph's `maxSide` |
| `vertices`, `indices` | One shared mesh. A vertex has eight little-endian floats for position, normal and UV. Each triangle has three little-endian u32 indices. A pass with `vertices(buffer)` takes its vertex stream from that graph buffer. |
| `count` | Zero skips `when` passes. A positive count enables them and sets their direct instance range. Leave it zero when the graph has no gate. |
| `repeats` | Zero or one for a single frame, up to 256 to advance the same simulation before readback |
| `captureAll` | Return one image per frame in chronological order. The default returns only the final image. |
| `GraphBinding` | One entry per required upload or external texture, plus optional uniform overrides and history seeds. Each entry uses the declaration's name. |

Supply the exact declared byte size for each block. With no override,
a render block starts with identity transforms followed by its parameter
defaults. Use `GraphDefaults(&program, stages[..], "view", block[..])`
to initialize an override before editing it. External textures also need
`width` and `height` and tightly packed rows in the declared format.

A storage buffer starts at zero. History and feedback buffers keep their
writes between repeats. A `once` pass runs only on the first frame of the
call. To read the final 16 feedback words, pass a separate 64-byte output
slice as the last argument of `RenderGraphWithFeedback` after the pixels.

### Change the camera or uploads between frames

Set `perFrame: true` on a uniform or upload binding and supply one complete
block per frame in a single byte slice. This includes `mapped` uploads.
With zero repeats, supply one block. The encoder advances the binding by
the declared block size each frame. History seeds and external textures
are static. Budget separately for the extra upload blocks and display
surfaces when batching frames.

For example, the [brooch program](../examples/selena/metal/main.kd) packs
four views and four index ranges. The second index range draws nothing,
the third view changes the placement angle, and the fourth tilts the camera.
It sets `repeats: 4, captureAll: true` and supplies room for four RGBA8
images. For 1024 × 1024 frames this needs a 16 MiB output slice and
16 MiB of display surfaces on the GPU. The application receives the
images only after all four frames succeed. A later error leaves the
entire output slice unchanged. The optional feedback still describes the
last frame.

For a simulation where only the last frame matters, leave `captureAll`
off. All the frames reuse a single display surface and the output size
is `4 * width * height` bytes.

### Generate draws in a compute shader

An indexed argument record has five 32-bit words in order. They are the
index count, instance count, first index, signed base vertex and first
instance. A procedural draw uses four unsigned words for vertex count,
instance count, first vertex and first instance. Split the pose buffer
into equal parts for multiple batches. The first instance is relative to
the start of its batch. Pass one material for all batches or one per batch.

Before drawing, another Selena kernel checks the ranges and writes a safe
argument buffer on the GPU. It replaces an invalid record with a zero draw.
The frame then returns `GraphIndirect` and leaves both readbacks unchanged.
The checked records and flags cost 24 bytes per indexed batch or 20 bytes
per procedural batch, per indirect pass, beyond the graph's resource budget.

### Check inputs without a GPU

`CheckGraphFrame(&program, stages[..], &frame, inputs[..], rgba.len, 0)`
returns zero for valid application inputs. Use 64 for the last argument
when requesting feedback. On other native platforms a valid render call
returns `GraphUnsupported`. Use `GraphMessage(result.err)` to describe
errors. The Metal backend requires `/gpu:rw`. The compiler, frame checks
and portable tests do not.

```sh
kuda test examples/selena/graph_tests
```

## Native graphics outside the Metal graph

On Linux amd64, open a fixed-size window with `std.window.Open` and call
`gpu.present_spirv(spv, entry, inputs, strides, groups, width)` to present
one compute dispatch. Declare both `/gpu:rw` and `/window:rw`. The bindings
follow `gpu.dispatch_spirv`. The final stride must be four. Write every
output pixel as one top-down XRGB word. Kuda sizes this buffer from its
own window and copies it to an opaque BGRA Vulkan swapchain on the device.
The call waits for the queue and releases the swapchain before returning.
Use it for event-driven updates. It currently creates a new device and
pipeline per submission. Captures still use `gpu.dispatch_spirv`.

A Linux Vulkan program that also loads the native window runtime links
`libxcb.so.1` to connect to the same local X11 display. Compute-only
programs still require only the Vulkan loader. Zero means success.
Codes 1 through 8 follow the compute API. A surface error returns 9,
swapchain setup or acquisition returns 10, and presentation returns 11.
Other targets return 2. Close the window when finished.

On Windows amd64, call `window.accelerate()` on an open window before
using `window.overlay(vertices, indices)`. Supply six floats per vertex
in red, green, blue, alpha, x, y order and three unsigned 16-bit indices
per triangle. Use straight color and alpha in the range 0 to 1 and pixel
coordinates from the top left. The GPU blends in submission order and
restores the previous mesh state. Both slices can be reused on return.
The command needs `/window:rw` and returns false for an invalid batch
or an unavailable context. Read the back buffer before `window.flip()`
only when a capture is needed.

## Direct Vulkan display on Linux

Use `kuda build --direct-display -o viewer viewer.kd` for a Linux amd64
application that uses both `/window:rw` and `/gpu:rw`. Its only direct
graphics dependency is the Vulkan loader. The option selects a different
window runtime at build time. It never contacts a desktop display server.

Call `std.window.Open` and present with `gpu.present_spirv`. A visible
window needs the foreground Linux virtual console on standard input and
a driver exposing a usable `VK_KHR_display` plane and mode. Kuda centers
the requested image on a mode large enough to contain it. The console
accepts keyboard input. Ctrl+Q ends polling. Always close the window
to restore the terminal. A hidden window uses `VK_EXT_headless_surface`
and never takes a physical screen. Unsupported drivers return an error.

The runtime keeps the Vulkan device, surface and swapchain between
successful frames and releases them at window close. It waits for each
submission and uses a separate presentation semaphore for each image.
The software pixel-buffer `Window.Present` API is unavailable in this mode.

To use a mouse, pass a readable Linux evdev node when you start the app.

```sh
KUDA_MOUSE_DEVICE=/dev/input/event7 ./viewer
```

Choose the relative mouse for your seat. Only a foreground console opens
the named device. Kuda checks for relative X and Y axes and a left button.
An invalid or inaccessible device fails window startup. Unset the variable
for keyboard-only input. A hidden window never opens a mouse.

When `WindowEvent.draw_cursor` is true, draw a cursor at `pointer_x` and
`pointer_y` after the rest of the scene. Bits 0, 1 and 2 of `buttons` hold
the left, right and middle buttons. Positive `wheel_y` ticks scroll up.
Unplugging the device cancels held buttons and hides the cursor.

Use `KUDA_VULKAN_DEVICE=gpu` to exclude software devices. To verify a
particular adapter, set `KUDA_VULKAN_DEVICE` to `gpu:` followed by the
exact Vulkan device name. A missing name or unmatched device fails the
submission. This applies to the Linux Vulkan dispatch and presentation
paths.

### Testing a virtual display

Build with `--direct-display` on Linux amd64 and open a hidden window.
For example, open a 640 × 480 window, reserve `800 * 600 * 4` bytes in
`pixels` and submit your shader with the same inputs as `gpu.present_spirv`.

```kuda
let rc = gpu.present_capture_spirv(spv, "main", inputs, strides, groups, width, 800, pixels[..])
```

The last two arguments specify the monitor width in pixels and its
top-down BGRA8 buffer. Kuda derives the height from the buffer length.
Both dimensions must fit the window and be at most 4096. Use a fixed
size and presentation method until you close the window. The shader
writes only the 640 × 480 image in this example. Vulkan centers it on
black and copies the full swapchain image before presentation. Read the
buffer only if the call returns zero. The call requires `/gpu:rw`,
`/window:rw` and a headless surface supporting transfers in both directions.
Ordinary presentation keeps its image on the device.

For a virtual mouse, import `std.evdev`. Initialize a `ConsoleMouse` at the
window center and a wheel accumulator at zero for each poll. Feed one
24-byte little-endian Linux input event to
`evdev.MousePacket(&mut mouse, packet, width, height, &mut wheel)` at a
time. Width and height refer to the window, excluding the margins. Reject
errors. Motion becomes visible on a sync report. Stop on a true result
to deliver a button edge or a lost report before consuming more events.
The decoder has no device access. A test can exchange packets and images
with a sealed cell without opening a console or changing system input.
This tests presentation up to the swapchain. Physical display planes and
input hardware require separate checks.
