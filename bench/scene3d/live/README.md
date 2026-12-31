# Measure scene3d at 1440p

Build from the repository root with a standalone Kuda compiler. Serve the output directory on localhost with a static server that serves WebAssembly and JavaScript modules.

```sh
mkdir -p dist/field
dist/kuda build --target=wasm32 site/scene/classic/client.kd dist/field/client.wasm
dist/kuda build --target=browser stdlib/browser/scene3d.kd dist/field/scene3d.mjs
dist/kuda build --target=browser bench/scene3d/live/market.kd dist/field/market.mjs
dist/kuda build --target=browser bench/scene3d/live/main.kd dist/field/field.mjs
cp bench/scene3d/live/index.html site/public/gpu.js dist/field/
python3 -m http.server 8000 --bind 127.0.0.1 --directory dist/field
```

Open [Lantern Market](http://127.0.0.1:8000/?market&target&long) to time the shared scene3d renderer. The camera travels along a street of textured shops and hanging lanterns. Each frame animates six rigid joints per courier for 48 couriers. The GPU culls instances, assigns 32 point lights to clusters, draws a 2048 × 2048 directional shadow map and shades visible meshes at 2560 × 1440. The triangle count in `market` describes the full scene before culling, counted once. Geometry and seven texture layers are generated at startup. This test excludes asset streaming and uses rigid parts without weighted vertex skinning.

Drop `long` to collect GPU timestamps where available. `computeMs` covers visibility and clustering, `shadowMs` covers shadow casters and `renderMs` covers the color pass. Append `&unshadowed` to skip directional shadows or `&unlit` to remove point lights while retaining the sun.

Try [volumetric caustics](http://127.0.0.1:8000/?market&target&caustics). With GPU timestamps, `volumeMs` measures the light integration pass. The color pass also evaluates focused light on surfaces. Compare both and the end-to-end times. The effect assumes the entire street sits beneath a rippling surface.

Open [the field](http://127.0.0.1:8000/) in a foreground WebGPU tab. The default path uses the classic site's lit mesh shader and KGPU player. The camera orbits 9,216 animated prisms, a beacon and a ring. The client tests groups of eight prisms and then individual cells against the frustum before animation. It uploads only the populated prefix of a persistent instance buffer. Both the color and depth attachments are 2560 × 1440 regardless of CSS size. The interactive site's smaller presets keep their existing controls.

To check GPU culling, joint motion and cluster membership independently, build `bench/scene3d/live/check.kd` as `dist/field/field.mjs` instead of `main.kd`. Reload and inspect `window.fieldResult` for `passed: true`. Rebuild `main.kd` to resume timing.

## Choose a rendering path

Use [the GPU path at 120 Hz for 30 seconds](http://127.0.0.1:8000/?gpu&target&long) to test sustained throughput. Use [browser pacing](http://127.0.0.1:8000/?gpu&raf) to check refresh cadence. Remove `gpu` to compare with WebAssembly culling and KGPU replay. Both paths require WebGPU.

The `gpu` option reads the same meshes and lit shader from the initial KGPU packet. The browser creates persistent buffers and pipelines for the field. Each step uploads 416 bytes of camera, time, beacon and ring data. A compute pass rejects cells outside the frustum, animates visible prisms and writes their matrices, colors and indirect instance count. The following render pass consumes those buffers directly. This path assumes opaque geometry. Atomic appends can reorder instances.

After timing, the GPU path reads back the last draw arguments and matches every visible row to its CPU counterpart by grid position. It rejects a count or membership mismatch and a maximum absolute component error of 0.001 or more. Small discrepancies in trigonometric results can change pixels along triangle edges.

## Read the measurements

Each run warms up for 60 frames, then measures 600 animation steps with at most three submissions outstanding. Time advances by 1/120 second per step. The clock includes draining the last GPU submissions. Add `long` to measure 3,600 steps without timestamp queries. Results appear below the canvas and in `window.fieldResult`.

| URL suffix | What it measures |
| --- | --- |
| `/` | Uncapped completed work per second. A browser can composite several submissions together. |
| `/?target` | A 120 Hz timer schedule. `deadlines` counts completion callbacks received by each frame's scheduled end and within 1/120 second of starting it. Late timer wakes and queue delays count against the frame. |
| `/?raf` | One submission per animation callback. `intervalMs` includes browser pacing. A 60 Hz browser will usually report about 16.7 ms. |

`buildMs` covers CPU frame preparation, including encoding and checksum on the KGPU path. `copyMs` covers the WebAssembly bulk copy. `replayMs` covers uploads and submission on the CPU, including decoding when using KGPU. `cpuMs` combines those stages. `completionMs` extends from CPU start to the queue completion callback, which can wait for other work on the browser thread. With timestamp queries, `renderMs` measures GPU render pass execution and `computeMs` times the optional compute pass. These measurements overlap. `bytes` is mean KGPU packet size or the control upload size in GPU mode. Each timing reports percentiles and the number of samples within 8.33 ms.

Use the same device, browser and mode for comparisons. Repeat runs and check tail times as well as throughput. No mode measures physical display scanout.
