# Selena pass graphs

[[toc]]

A Selena **graph** connects compute, render, shadow, and post-processing passes into one checked pipeline. Kuda links the shaders and their bindings together, schedules execution in dependency order, assigns transient render targets to reusable physical slots, enforces a declared `@budget`, and emits either a standalone WebGPU HTML page or Metal pipelines for native execution.

## A minimal graph

Save this graph as `scene.sel` (from [`examples/selena/graph/scene.sel`](https://github.com/odvcencio/kuda/blob/main/examples/selena/graph/scene.sel)):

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

Check, plan, and build it:

```sh
kuda check examples/selena/graph/scene.sel
kuda selena --plan examples/selena/graph/scene.sel
kuda build -o enamel examples/selena/graph/scene.sel
```

Notice that `finish` is declared first, yet Kuda schedules execution in dependency order `[2, 1, 0]`:

1. `arrange` dispatches one workgroup to read `span` (first index, index count) and write 8 poses plus a 5-word indexed draw command.
2. `shade` reads `poses` and `draws` indirectly, clears `hdr` and `depth`, and shades the mesh.
3. `finish` samples `hdr` through `selScene` and writes display color to `swapchain`.

To override a shader source or pick a specific material inside a file, pass `--shader`:

```sh
kuda selena --check --shader enamel=examples/selena/graph/enamel.sel#Enamel examples/selena/graph/scene.sel
```

## Budget rules and transient aliasing

`@budget(maxSide, vram, commands)` is enforced at compile time:

- At 1024 × 1024, `rgba16float` takes 8 MiB and `depth32float` takes 4 MiB; the three buffers add 156 bytes, fitting inside `13MiB`. Lowering the budget to `12MiB` fails `kuda check`.
- External textures, swapchain surfaces, mesh uploads, driver overhead, and application memory are accounted outside `@budget`.
- Transient targets with matching format and extent reuse physical slots **after** their last read. A pass cannot read and clear the same physical slot simultaneously.
- Prefix a pass with `once` to run it only on the first frame (or after resize changes its target's dimensions); its target stays live across frames.
- Use `load(hdr)` instead of `clear(...)` to layer additional draws over an earlier pass.
- Group optional passes behind a shared `when(count)` gate. Compute passes outside the gate that read a gated buffer must provide a fallback upload (`pyramid: pyramid or noDepth`).
- Use `tiles(n)` on dispatch X/Y to round the surface extent up to `n`-pixel groups.

### Limits

| Item | Maximum |
| --- | --- |
| Passes per graph | 64 |
| Textures per graph | 63 |
| Buffers per graph | 64 |
| Uniform blocks per graph | 64 |
| Indirect draws per pass | 128 |
| Buffer size | 16 MiB |
| Graph source | 128 KiB |
| CLI shared source pool (graph + shaders) | 12 MiB |
| Virtual streaming pages | 4,096 (1 to 8 physical slots) |

## Inspect the version 1 `plan.json`

`kuda build -o out scene.sel` writes one directory per shader alias (`plan.json`, WGSL/Metal files, uniform defaults) and writes the root `plan.json` **last** as the completion marker.

| Field | Meaning |
| --- | --- |
| `kind`, `version`, `name` | `"graph"`, `1`, and the graph name |
| `maxSide`, `budgetBytes`, `commandLimit` | Values from `@budget` |
| `targetCount`, `targetBytes`, `bufferBytes` | Physical texture count/size at `maxSide` and total buffer bytes |
| `programCount`, `onceCount`, `usesTiles` | Distinct pipelines, `once` passes, and whether `tiles()` is used |
| `shaders`, `uniforms`, `textures`, `buffers` | Relative paths, parameter blocks, physical slots, and buffer modes |
| `passes` | Execution order with zero-based **declaration** indices in `index`, `needs`, and `pipeline` |
| `firstCommands`, `nextCommands`, `frameBytes`, `slots` | KGPU command sizing and persistent slot requirements |

Compile graphs in memory from Kuda using `selena.GraphSources` and `selena.CompileGraph` (no file or GPU access required). Keep all source slices alive until compilation returns; inspect `line`, `message[..messageBytes]`, and `failedShader` on error.

## Package for WebGPU (`--target=webgpu`)

Build a zero-network standalone HTML page directly from a graph:

```sh
kuda build --target=webgpu -o sky.html sky.sel
```

Add `--assets <dir>` for meshes, uploads, overrides, and external textures (little-endian binary files):

| File | Contents |
| --- | --- |
| `vertices.bin` | 8 `f32` values per vertex: position XYZ, normal XYZ, UV (omit if compute supplies vertices) |
| `indices.bin` | 3 `u32` indices per triangle |
| `<name>.bin` | Required for each `upload`; optional override for uniform, history, or feedback buffers |
| `<texture>.bin` | External texture: `u32` width, `u32` height (both `1..2048`), then tight top-down rows (`rgba8unorm`, `rgba8unorm-srgb`, `rgba16float`, or `depth32float`) |

### Animate, expose, focus, and control from WebAssembly

Add `--motion motion.kd` to compile a numeric Kuda module to WebAssembly and bind it to the graph's `view` uniform:

```kuda no_check
// Required signature for --motion.
func Animate(seconds: f64, yaw: f64, pitch: f64, zoom: f64, mut view: []mut u8) -> bool

// Optional: required when passing --accumulate <pass>.
func Expose(sample: f64, samples: f64, focus: f64, fNumber: f64, mut view: []mut u8) -> bool

// Optional: required when passing --focus-depth <texture>.
func FocusDistance(depth: f64, view: []u8) -> f64

// Optional: lets the page call canvas.selena.control(channel, x, y, z).
func Control(channel: f64, x: f64, y: f64, z: f64, mut view: []mut u8) -> bool
```

- `--accumulate <pass>` requires an opaque post pass that clears a single internal `rgba16float` target sampled by a later pass. The first sample replaces; subsequent samples blend with weight `1 / (sample + 1)`.
- `--focus-depth <texture>` requires an internal `depth32float` attachment with a private slot and single unconditional writer. Tapping runs a 1-pixel Selena compute kernel, reads back 4 bytes, and calls `FocusDistance` (return `1..120` m or `0` to ignore).
- Built-in URL parameters: `?paused`, `?size=1024`, `?count=8` (conditional gate), `?photo&focus=2.78&fstop=1.2&samples=32`, `?feedback`, `?embed`, and `?embed&transparent`.

### Embed and script a compiled graph

Load the page in a square iframe with `?embed&paused` (add `&transparent` and set `color-scheme: dark` on the iframe to preserve premultiplied-alpha transparency over HTML). From a same-origin Kuda browser module, access `canvas.selena` after the `selena-ready` event:

| Call / property | Behavior |
| --- | --- |
| `setPlaying(bool)` | Pause or resume playback (passing `true` leaves exposure mode) |
| `reset()` | Restore frame zero and default camera without toggling playback |
| `expose(focus, fstop, samples)` | Freeze and accumulate `2..64` samples (`focus` `1..120` m, `fstop` `0.81..64`) |
| `control(channel, x, y, z)` | Invoke optional `Control` export; returns `false` and restores bytes on rejection |
| `canvas.dataset.exposure` | `"off"`, `"sampling"`, or `"ready"` |

To preserve partial coverage through a post pass, declare `output rgba: vec4` and return `Fragment(vec4(rgb * pixel.a, pixel.a))` after unpremultiplying before tone mapping.

## Stream geometry from GPU requests

For scenes like [Parallax](https://github.com/odvcencio/kuda/blob/main/examples/selena/stream/scene.sel) (16,384 rays) and [Wide Parallax](https://github.com/odvcencio/kuda/blob/main/examples/selena/stream/wide.sel) (1,048,576 rays across 32,768 clusters), pack meshes into a single bank with `std.selena.PackMeshPages`:

```sh
# 1. Generate the reef geometry bank
kuda run examples/selena/stream -- reef

# 2a. Embedded mode (single portable HTML file)
kuda build --target=webgpu --assets reef --pages reef/geometry.bin --motion examples/selena/stream/motion.kd -o parallax.html examples/selena/stream/scene.sel

# 2b. HTTP byte-range streaming mode (fetches only demanded detail pages)
kuda build --target=webgpu --assets reef --stream-pages reef/geometry.bin --motion examples/selena/stream/motion.kd -o reef/live.html examples/selena/stream/scene.sel
kuda run scripts/selena_serve -- reef/live.html reef/geometry.bin 8080
```

Append `--delay-ms 1500` to `scripts/selena_serve` to watch coarse fallback silhouettes refine into full-detail pages as the camera turns. The HTTP server must support same-origin byte ranges returning `HTTP 206` with exact `Content-Range`.

The shader contract uses two buffers:

1. `buffer pages: upload(u32, 2N)` — for page ID `j` (`1..N`), words `2*(j-1)` and `2*(j-1)+1` hold `(firstIndex, indexCount)`. Zero count selects the fallback mesh at index `0`. Resident indices already include their slot vertex offset, so write `baseVertex = 0`.
2. `buffer stats: feedback(u32, 16)` — words `0..7` are application counters; word `8+i` requests a distinct one-based page ID for physical slot `i` (`0` makes no new request).

The player validates every downloaded page in Kuda WebAssembly (checksum, finite vertices, index bounds) before rebasing indices and updating the page table. Inspect canvas attributes `data-stream-source`, `data-stream-slots`, `data-stream-error`, and `data-stream` (13 comma-separated telemetry fields).

## Async GPU feedback without stalling

Build [Pulse](https://github.com/odvcencio/kuda/blob/main/examples/selena/feedback/scene.sel) to animate 10 bars purely on the GPU with zero CPU mesh files:

```sh
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
```

Open `pulse.html?feedback` to opt into non-blocking readback of the 64-byte `feedback(u32, 16)` buffer using 3 recycled staging buffers. Listen to `selena-feedback` (`event.detail.frame` and `event.detail.words`) or read `data-feedback-frame` and `data-feedback`. Older completions never overwrite newer results. On Apple Silicon, run `kuda run examples/selena/feedback` to test the same graph on Metal.

## Run the same graph on Metal

On Apple Silicon macOS, the exact same `.sel` graph runs natively in a Metal window or offscreen:

```sh
kuda run examples/selena/metal -- --live
kuda run examples/selena/metal -- brooch.png --verify
kuda run examples/selena/metal -- orbit.png --loop
kuda run examples/selena/stream -- --exr ray.exr 0 32 --lens 2.78 1.2
kuda run examples/selena/graph_tests
```

For headless Chromium WebGPU regression checks against `GPU_CHROME_ENDPOINT`, run [`scripts/selena_webgpu/main.kd`](https://github.com/odvcencio/kuda/blob/main/scripts/selena_webgpu/main.kd):

```sh
kuda run scripts/selena_webgpu -- "$PWD/brooch.html" frames
kuda run scripts/selena_webgpu -- --pixel "$PWD/sky.html" 31 115 184
kuda run scripts/selena_webgpu -- --feedback "$PWD/pulse.html" 10
kuda run scripts/selena_webgpu -- --frames 600 --stream http://127.0.0.1:8080/index.html served-frames
kuda run scripts/selena_webgpu -- --exposure --pick --exr "$PWD/lens.html" "$PWD/lens-exports"
```

See [Desktop GPU and native windows](/docs/desktop-gpu-windows) for the full `GraphSession`, `OpenWindowGraph`, `SubmitGraph`, `ResizeGraph`, and `PollDesktopWindow` lifecycle.

## Related chapters

- [3D scenes hub](/docs/scene3d) — Kuda's 3D stack overview
- [Camera and film](/docs/camera-and-film) — EXR export, thin-lens math, and color grading
- [Selena materials and volumes](/docs/selena-materials) — shading models used inside graph passes
- [Desktop GPU and native windows](/docs/desktop-gpu-windows) — native Metal, Vulkan, and Win32 presentation
