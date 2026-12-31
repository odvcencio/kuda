# Measure the Harmonic Wave Field at 1440p

Build from the repository root with a standalone Kuda compiler. Serve the output directory on localhost with a static server that serves WebAssembly and JavaScript modules.

```sh
mkdir -p dist/field
dist/kuda build --target=wasm32 site/scene/classic/client.kd dist/field/client.wasm
dist/kuda build --target=browser bench/scene3d/live/main.kd dist/field/field.mjs
cp bench/scene3d/live/index.html site/public/gpu.js dist/field/
python3 -m http.server 8000 --bind 127.0.0.1 --directory dist/field
```

Open [the field](http://127.0.0.1:8000/) in a foreground WebGPU tab. It uses the classic site's lit mesh shader and KGPU player. The camera orbits 9,216 animated prisms, a beacon and a ring. The client tests groups of eight prisms and then individual cells against the frustum before animation. It uploads only the populated prefix of a persistent instance buffer. Both the color and depth attachments are 2560 × 1440 regardless of CSS size. The interactive site's smaller presets keep their existing controls.

Each run warms up for 60 frames, then measures the same 600 animation steps with at most three submissions outstanding. Time advances by 1/120 second per step. The clock includes draining the last GPU submissions. Results appear below the canvas and in `window.fieldResult`.

| URL suffix | What it measures |
| --- | --- |
| `/` | Uncapped completed work per second. A browser can composite several submissions together. |
| `/?target` | A 120 Hz timer schedule. `deadlines` counts completion callbacks received by each frame's scheduled end, including timer jitter and queue delay. |
| `/?raf` | One submission per animation callback. `intervalMs` includes browser pacing. A 60 Hz browser will usually report about 16.7 ms. |

`buildMs` covers animation, geometry updates, frame encoding and checksum. `copyMs` covers the WebAssembly bulk copy. `replayMs` covers decoding, uploads and submission on the CPU. `cpuMs` combines those stages. `completionMs` extends from CPU start to the queue completion callback, which can wait for other work on the browser thread. With timestamp queries, `renderMs` measures GPU render pass execution. These measurements overlap. `bytes` is mean KGPU packet size. Each timing reports percentiles and the number of samples within 8.33 ms.

Use the same device, browser and mode for comparisons. Repeat runs and check tail times as well as throughput. No mode measures physical display scanout.
