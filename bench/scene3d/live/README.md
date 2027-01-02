# WebGPU benchmarks at 1440p

[Run the five scenes in your browser](https://kuda.m31labs.dev/benchmarks) or build them locally. Each scene generates its geometry and materials on your device. The website runs without external checkpoints or texture files.

Run the preview from the Kuda source root with a standalone compiler on your path.

```sh
KUDA_BIN="$(command -v kuda)" kuda run bench/scene3d/live/preview
```

Open [Dock 07](http://localhost:3131/) in a foreground browser tab with WebGPU. The first visit builds the station, materials and crowd. No checkpoint, downloaded models or neighboring checkout are needed for this run. The preview binds to loopback and serves the files it built in `dist/dock07` along with the HTML and the site's GPU player. Add `-- --port 33131` to change the port or `-- --check` to compile without starting the server.

## Watch or explore

The opening sequence follows a courier through the station for 54 seconds. Press **K** for the camera guide, **H** for frame statistics or **F** for fullscreen. Tap a surface to pull focus, drag to orbit, scroll to dolly and press **Space** to hold the action. **P** traces a still of the current view. This can take much longer than a live frame.

Press **G** or open [free flight](http://localhost:3131/?dock&live&caustics&varied&seed=413). Move with **W A S D**, use **Q E** for height and hold **Shift** for speed. Press **Enter** when an encounter appears, then **Esc** to return. **L** follows the courier again. Use a fixed `seed` when comparing runs.

## Measure the scene

| Run | What to read |
| --- | --- |
| [WebGPU checks](http://localhost:3131/?check) | Look for `passed` after the GPU readbacks and motion checks. |
| [Six-second live sample](http://localhost:3131/?dock&story&live&measure&sample&timings&seed=413&caustics&gpuBudgetMs=6.5&varied) | Compare animation callback frequency (`hz`) with submitted frames per second (`fps`). Remove `sample` for 54 seconds. |
| [Full 120 Hz schedule](http://localhost:3131/?dock&story&target&timings&seed=413&caustics&gpuBudgetMs=6.5&varied) | Inspect `deadlines`, `scheduledMs`, `gpuSpanMs` and `shots` across all 6,480 steps. |
| [Short fixed-detail run](http://localhost:3131/?dock&target&timings&seed=413&caustics&varied) | Measure 600 steps with the authored detail thresholds. |

Results appear in the page and in `window.fieldResult`. In live mode, `window.liveStats` updates during playback. The render target stays at 2560 × 1440 even in a smaller window. The renderer draws rigid joints, clustered lights, a directional shadow map, wet reflections and depth of field. The count in `market.triangles` describes all instances before culling. The benchmark excludes scene setup and the first 60 frames. Live Dock 07 also resolves the camera into a scratch frame 1,024 times during setup to warm the WebAssembly calls.

- `caustics` adds volumetric light integration. `varied` varies five material layers across the station. Compare with `noPages` to disable caching for that variation.
- `gpuBudgetMs=6.5` lets the renderer increase geometric detail when GPU time permits. Check `market.timing.available` on devices without timestamp queries.
- `gpuSpanMs` measures time between the first and last measured GPU passes. `completionMs` also includes CPU work, queued work and callback delay. The scheduled run submits one frame per step. A browser can present fewer frames than it completes.

### Check frame pacing

At the end of a live measurement, select **Save JSON** for the raw timings, **Run again** to repeat the same settings or **Watch scene** for untimed playback. The report calls out interrupted runs. Keep the tab visible and avoid pausing or switching apps during a measurement.

Start with the live sample. A live run can draw one new pose per browser callback. At 100 callbacks per second, at least 20 of the 120 requested steps per second have no callback. On a system with several displays, check the refresh rate of the primary display as well as the one showing the scene.

- `idleHz` estimates the browser clock from the median of 31 callback intervals before drawing. Compare it with `hz` during the run. Both measure browser callbacks. A display can show fewer pictures.
- `callbackShortfall` counts the minimum number of missed steps given the number of callbacks. It equals the larger of zero and `submitted + missedSlots - callbacks`. Even a zero shortfall can hide uneven spacing. Compare `callbackMs`, `submitMs` and `queueWaitMs` to locate stalls.
- The renderer keeps the original 120 Hz timeline. On clocks near 120 Hz or below, a callback up to half a step early can draw the next pose if the last draw was at least half a step ago. Faster clocks keep a 1 ms allowance. A late callback skips expired poses.

The scheduled run measures a separate 120 Hz workload. Neither run measures physical display refresh.

On fast displays, Dock 07 can separate rendering from presentation. Untimed playback samples nine callback intervals at startup. If the median is at most 4.35 ms (about 230 Hz or faster), it draws into one extra 2560 × 1440 texture and copies the result to the canvas on the next callback. The captions change with the image. This uses another 14.1 MiB and can add a refresh of latency. Add `direct` to render to the canvas immediately. Repeat the run after moving between displays.

- `staged` says which path ran. On the staged path, `copies` counts canvas copies. Each submitted animation frame must reach the canvas once. The copy time is outside `gpuSpanMs`.
- `slowest120` gives the slowest span of 120 consecutive submission intervals, including camera cuts. `first` is the zero-based frame at the start of that span. `ms` and `fps` report its duration and rate. A run shorter than 121 submissions returns `null`.
- Discard a run if `interrupted` is true. The tab was hidden or playback paused. To check the compositor separately, record a browser trace between the `Dock07.start` and `Dock07.end` performance marks. Other page updates can also trigger a presentation.

Add `timings` to a live measurement to collect GPU timestamps where supported. This adds two empty timestamp passes per submitted frame and reads them back once after the run. Paused redraws and skipped simulation steps do not count as new frames. Without GPU timestamps, the browser still reports `completionMs` and the callback and submission intervals.

Dock 07 advances the water at 120 Hz. When two through six ticks fall between draws, the renderer records all of them in the current frame. Each tick gets its own rain impacts. Only the final tick samples the robots’ feet. The frame’s `gpuSpanMs` includes this work. A seek or a longer pause starts from the current surface.

| Measurement | What it includes |
| --- | --- |
| `gpuIntervalMs` | Time from the previous frame’s last measured GPU pass to the current frame’s last pass. |
| `gpuGapMs` | Time from the previous frame’s last measured pass to the current frame’s first pass. This can include presentation, other work and waiting for the next callback. |
| `gpuIntervals` | One fewer than the frame count for a whole run. In the scheduled run the incoming shot owns the interval across a camera cut. |
| `gpuLongIntervals` | Number of intervals longer than two 120 Hz periods (about 16.67 ms). Expect many of these on displays near 60 Hz. |

For example, a GPU span of 5 ms followed by 12 ms before the next frame starts leaves room to investigate the browser schedule. Check `scheduledMs` and `deadlines` alongside the GPU times. An average of 120 submissions per second can include late completions.

### Find a pause in a live run

With `measure&timings` and GPU timestamp support, **Save JSON** includes `slowFrames`. It keeps up to eight intervals, longest first. Each row belongs to the incoming frame, even at a camera cut. `frame` is its zero-based submission index, `atMs` is the time since the first draw tick, and `shot` is empty for an unnamed camera.

Start with the three intervals that determine `longestMs` in each row.

- `drawIntervalMs` measures the time between animation callbacks that drew frames.
- `submitIntervalMs` measures the time between returns from submitting those frames.
- `gpuIntervalMs` includes both the gap before the new frame (`gpuGapMs`) and its GPU work (`gpuSpanMs`).

If the callback is on time but submission is late, check `queueWaitMs` for time waiting for an earlier frame and `cpuMs` for time in the current draw and submission. `completionMs` starts at the same point as `cpuMs` and ends when the browser reports queue completion. These times overlap. A separate presentation trace is needed to tell when Chrome displayed a frame.

## Profile a GPU pass

Open the [54-second Dock 07 profile](http://localhost:3131/?dock&story&pprof&varied&seed=413&caustics&gpuBudgetMs=6.5). After the run, select **Save pprof**. From the directory containing the download, run

```sh
kuda pprof top -n 6 dock-07.pb.gz
kuda pprof top --cum dock-07.pb.gz
kuda pprof top --focus "Oil grade" dock-07.pb.gz
```

The first report ranks passes by total GPU time. The second includes each camera shot. The third isolates the oil close-up. Use the full run for that shot. The six-second sample ends before it starts.

All five scenes support `pprof`. You can also select **Profile GPU** on a timed live result to repeat the run with pass timestamps. The button requires WebGPU timestamp queries and browser gzip support. **Run without profiling** removes the option if capture fails.

**Save JSON** includes `gpuProfile` only for a recorded run. Its `passes` and `gpuNs` match the profile totals. `stacks` counts distinct paths through the profile. `skipped` counts passes that already write their own timestamps, including the two empty markers when the renderer samples its GPU budget. Keep a separate run without `pprof` to measure frame pacing. The pass totals exclude work between passes and profiling itself can affect the frame rate.

### Profile one slow frame

Open a [short frame profile](http://localhost:3131/?dock&story&sample&pprof&profileFrames&varied&seed=413&caustics&gpuBudgetMs=6.5). Save both files from the same run. Look in the JSON for a `slowFrames` row with a `profileLabel`. If its value is `Frame 256`, run

```sh
kuda pprof top --focus "Frame 256" dock-07.pb.gz
```

Use the label from your file. The frame number can change on every run. The report shows only the passes in that frame. A long `gpuGapMs` is time before the first pass and will not appear in any of them.

`profileFrames` works with `pprof` on all five scenes. It labels up to eight frames after the draw loop, using the same queries as a regular profile. These passes still count once toward their shot and the whole capture. A frame with no measured passes has no label.

## Water, light and orbital motion

The local preview includes three more scenes. Each link below warms up 60 frames and then measures six seconds at 2560 × 1440.

| Run | What the GPU does |
| --- | --- |
| [Whitecaps](http://localhost:3131/?whitecaps&live&measure&timings&sample) | Combine three 256 × 256 wave spectra with an inverse Fourier transform. Draw 786,432 triangles with foam, spray and light scattered through the crests. |
| [Cut Glass](http://localhost:3131/?prism&live&measure&timings&sample) | Trace seven wavelengths through three solids onto the surface below. Draw the glass and its reflection with four coverage samples per pixel. |
| [Tidal Lock](http://localhost:3131/?tidal&live&measure&timings&sample) | Compute 3,145,728 particle trajectories around a planet with two moons. Accumulate their optical depth and scattered light before combining them with the planet. |

Remove `sample` for 54 seconds or replace it with `soak` for two minutes. Choose **Watch scene** after a run to play without timing. Press **H** to toggle the counters. The downloaded JSON includes the scene name and its workload in `study.info`.

To inspect one frame, open [Whitecaps at 17 seconds](http://localhost:3131/?whitecaps&still=17). Choose any time from 0 to 120 seconds. Replace `whitecaps` with `prism` or `tidal` to use the other scenes. The [GPU check](http://localhost:3131/?whitecaps&check) reads back frames at 0.5 and 17 seconds, checks their contrast and counts pixels that changed by at least eight levels in one color channel.

## Optional local inputs

To replace the generated walnut with a Tatami bake, append `-- --tatami PREFIX` to the preview command. Supply `PREFIX_albedo.rgba8` and `PREFIX_surface.rgba8`, each 128 × 128 pixels with four bytes per pixel. The compiler embeds those maps in the local build. `market.tatami` records which tile was used.

For the physics comparison, put a Shimu checkout next to Kuda and supply your own 93,056-byte Eos NeDO v4 checkpoint. The preview builds the three Shimu browser modules from Kuda and serves the checkpoint directly from its original path. Keep the checkpoint out of source control.

```sh
KUDA_BIN="$(command -v kuda)" kuda run bench/scene3d/live/preview -- --nedo path/to/eos-nedo-v4-32-q8.mll
```

Open the [GPU physics run](http://localhost:3131/?dock&story&seed=413&caustics&varied&gpuBudgetMs=6.5&physics=nedo&target&timings). Replace `physics=nedo` with `nedo` to run just the CPU cable predictor. It computes a cold-start step across four frames and accepts descent directions for the spring energy. All three GPU modes require the checkpoint because they share the cable simulation.

The GPU modes drive a cable and its moving light with a 16³ wind grid and 64 independent pairs of frictionless contacts. They generate fresh inputs each frame, so this exercises one advection and projection step and one contact solve per frame. It excludes collision detection and long-term fluid evolution. The cable uses GPU NeDO every fourth animation step with interpolation between samples. The renderer runs these commands before culling and reads the resulting poses and light positions directly.

- `physics=nedo` adds a learned pressure correction and refines two projected Gauss–Seidel sweeps.
- `physics=direct` uses weighted Jacobi and an exact two-contact solve.
- `physics=coarse` adds a conventional coarse pressure correction to the direct mode.

With the local model loaded, [profile the solver stages](http://localhost:3131/?dock&story&seed=413&varied&caustics&physics=nedo&pprof&profilePhysics). Save the profile and run

```sh
kuda pprof top --focus "compute.contacts" --cum dock-07.pb.gz
kuda pprof top --focus "compute.oil" --cum dock-07.pb.gz
```

`profilePhysics` takes effect only with `pprof`. It separates the inputs and pressure solve, contact solve, and cable and pose updates into named compute passes. The oil pass runs during the pour. A return flow without a pour has its own `compute.oil return` entry. A paused redraw only updates the pose after any liquid work.

Extra pass boundaries can change GPU scheduling. Omit `profilePhysics` to measure the combined `compute.physics` pass. Omit both profiling options when comparing frame pacing.

Use `iterations=12` to change the default eight pressure sweeps. The short benchmark reports `physicsMs` when timestamp queries are supported. After timing, the page reports the final RMS velocity divergence, RMS projected contact residual and number of refined pairs. Compare errors as well as time.

## Fly over High Pass

Use the Kuda compiler built from this checkout so it includes `std.scene.heightfield`. If you already built the compiler, run just the second command.

```sh
KUDA_BIN="$(command -v kuda)" kuda run build.kd -- build
KUDA_BIN="$PWD/dist/kuda" dist/kuda run bench/scene3d/live/preview -- --terrain
```

Open [High Pass](http://localhost:3131/?terrain&live) to fly through three views. Press **H** for statistics or **F** for fullscreen. The preview still serves Dock 07 at the root. Both scenes run at 2560 × 1440.

A worker generates a 1,025 × 1,025 grid with 2,097,152 triangles, 2,048 × 2,048 material maps and the [geometry hierarchy](../../../docs/BROWSER_SCENE.md#check-the-cache-size). The renderer uses world-space detail, a fixed overview for shadows, height fog and temporal filtering. It resets the filter at each cut.

| Run | What changes |
| --- | --- |
| [Streamed](http://localhost:3131/?terrain&target&timings) | The camera draws from a cache of 255 geometry pages. The GPU requests more detail as the view moves. |
| [Resident](http://localhost:3131/?terrain&resident&target&timings) | The full mesh stays on the GPU and casts shadows. The cameras, lighting and materials stay the same. |
| [Live measurement](http://localhost:3131/?terrain&live&measure&timings) | Follow browser callbacks for 54 seconds. Add `sample` to stop after six seconds. |
| [Camera cut check](http://localhost:3131/?terrain&check) | Compare each incoming image with its settled view and check the outgoing view for lost detail. Press **H** to hide the results. |

The scheduled runs cover 600 steps, 200 per view. Add `long` for 3,600 steps or `view=1`, `view=2` or `view=3` to hold the opening pose of one view. In streamed mode, try `pages=127` to reduce the cache or `overview=128` to reduce the shadow mesh. Use an odd page count from 3 to 1,023. The overview accepts powers of two from 16 through 512, or 0 to use the root page.

High Pass starts loading the next view 24 steps before a scheduled cut or 0.4 seconds before a live cut. It reserves up to 96 extra geometry pages and shares the current view’s upload budget. Use [the same flight without prefetching](http://localhost:3131/?terrain&target&timings&prefetch=0) to compare the first frames after each cut. To try another reserve, set `prefetch` to an even number from 0 to 1,022. Fixed views and the resident mesh skip prefetching.

`terrain.prefetches` counts predictions started. Compare `terrain.geometryPages.cuts` with `prefetchUploads` and `prefetchRestarts` in the same report. The reserve counts toward GPU geometry bytes. See [how to preload a shot](../../../docs/BROWSER_SCENE.md#load-geometry-before-a-camera-cut) to use this in your own scene.

Compare `terrain.geometryBytes` with `terrain.sourceBytes`. These count GPU geometry buffers only. Streaming also keeps the hierarchy in CPU memory, reported separately as `terrain.geometryPages.hostBytes`. High Pass gathers page vertices from the original grid into one buffer, measured by `terrain.geometryPages.stagingBytes`. Add `vertexCopies` to keep separate CPU vertex arrays on every page. The totals in `geometryPages` include warm-up. The counters `terrain.uploads`, `terrain.uploadBytes`, `terrain.evictions` and `terrain.samples` start after warm-up. Check `terrain.setupMs` for the one-time cost of generating and preparing the scene.

### Check for late geometry

The [camera cut check](http://localhost:3131/?terrain&check) holds each outgoing camera still, clears temporal history and fixes the grain phase. It reads the 2560 × 1440 color buffer before and after loading ahead, then compares the first frame after the cut with the image once geometry uploads stop. This includes the return to the opening shot. The readbacks run outside the timing benchmark.

Look for three matching first frames and three matching outgoing views. In `window.fieldResult.shots`, `changed` counts pixels with any RGB difference, `delta8` counts pixels with a difference of at least 8 in any color channel and `peak` is the largest channel difference out of 255. The check passes only if every pair matches exactly.

Try [disabling prefetch](http://localhost:3131/?terrain&check&prefetch=0) as a control. With the default cache, expect mismatches on arrival. [Keeping the full mesh resident](http://localhost:3131/?terrain&check&resident) should give stable images. A match measures stability at the selected detail level. A coarse mesh can be stable too.

## Harmonic Wave Field

Open [the field](http://localhost:3131/?field) in a foreground WebGPU tab. The default path uses the classic site's lit mesh shader and KGPU player. The camera orbits 9,216 animated prisms, a beacon and a ring. The client tests groups of eight prisms and then individual cells against the frustum before animation. It uploads only the populated prefix of a persistent instance buffer. Both the color and depth attachments are 2560 × 1440 regardless of CSS size. The interactive site's smaller presets keep their existing controls.

### Choose a rendering path

Use [the GPU path at 120 Hz for 30 seconds](http://localhost:3131/?gpu&target&long) to test sustained throughput. Use [browser pacing](http://localhost:3131/?gpu&raf) to check refresh cadence. Remove `gpu` to compare with WebAssembly culling and KGPU replay. Both paths require WebGPU.

The `gpu` option reads the same meshes and lit shader from the initial KGPU packet. The browser creates persistent buffers and pipelines for the field. Each step uploads 416 bytes of camera, time, beacon and ring data. A compute pass rejects cells outside the frustum, animates visible prisms and writes their matrices, colors and indirect instance count. The following render pass consumes those buffers directly. This path assumes opaque geometry. Atomic appends can reorder instances.

After timing, the GPU path reads back the last draw arguments and matches every visible row to its CPU counterpart by grid position. It rejects a count or membership mismatch and a maximum absolute component error of 0.001 or more. Small discrepancies in trigonometric results can change pixels along triangle edges.

## Read the measurements

Each run warms up for 60 frames, then measures 600 animation steps with at most three submissions outstanding. Time advances by 1/120 second per step. The clock includes draining the last GPU submissions. Add `long` for 3,600 steps or `soak` for 14,400 steps (two minutes at 120 Hz). Append `&timings` for GPU timestamps on these longer runs. Results appear below the canvas and in `window.fieldResult`.

| URL suffix | What it measures |
| --- | --- |
| `/?field` | Uncapped completed work per second. A browser can composite several submissions together. |
| `/?target` | A 120 Hz timer schedule. `deadlines` counts completion callbacks received by each frame's scheduled end and within 1/120 second of starting it. Late timer wakes and queue delays count against the frame. |
| `/?raf` | One submission per animation callback. `intervalMs` includes browser pacing. A 60 Hz browser will usually report about 16.7 ms. |

In target mode, the browser wakes a little early and yields with `MessageChannel` or `scheduler.yield` until the scheduled start. Append `&timer` to compare with the original rounded-up timeout. `preciseTimer` records which ran. `wakeMs` measures the delay from scheduled start to CPU start. `scheduledMs` measures the delay from scheduled start to the GPU completion callback. `longestMissRun` counts the longest stretch of consecutive missed deadlines. Inspect `p999` and `max` for rare stalls.

`buildMs` covers CPU frame preparation, including encoding and checksum on the KGPU path. `copyMs` covers the WebAssembly bulk copy. `replayMs` covers uploads and submission on the CPU, including decoding when using KGPU. `cpuMs` combines those stages. `completionMs` extends from CPU start to the queue completion callback, which can wait for other work on the browser thread. With timestamp queries, `renderMs` measures GPU render pass execution and `computeMs` times the optional compute pass. These measurements overlap. `bytes` is mean KGPU packet size or the control upload size in GPU mode. Each timing reports percentiles and the number of samples within 8.33 ms.

Use the same device, browser and mode for comparisons. Repeat runs and check tail times as well as throughput. No mode measures physical display scanout.
