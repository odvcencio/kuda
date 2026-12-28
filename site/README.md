# Kuda Site (`odvcencio/kuda/site`)

Official **Kuda v0.16.0** landing page, documentation, Scene3D WebGPU demo, and live compiler playground at [kuda.m31labs.dev](https://kuda.m31labs.dev).
Built in pure Kuda on top of `"std/http"` and **Shimu v0.6.0** (`github.com/odvcencio/shimu@v0.6.0`, [shimu.m31labs.dev](https://shimu.m31labs.dev)).

Reuses the repository's canonical `../assets/brand/` SVGs and `../grammar/kuda.bin` directly (zero duplicated assets).

## Architecture

- `/` Landing page: `0 B` JavaScript. Server-rendered HTML with startup syntax-highlighted Kuda snippets via `shimu/web/highlight` (`gotreesitter` + `grammar/kuda.bin`).
- `/docs` and `/docs/:slug` Documentation: `0 B` JavaScript. Twenty-two chapters compiled into `.rodata` HTML via `@mdpp_file`.
- `/scene3d` WebGPU demo: four interactive 3D scenes powered by zero-import `dist/client.wasm` (emitting `SceneMeshLitShader()` directly) and generated `public/gpu.js`, with a live `client.wasm` telemetry status overlay when WebGPU is unavailable.
- `/playground` Live Playground: progressive HTML form backed by `POST /__actions/playground` running the real `kuda v0.16.0` compiler via `proc.run` (`uses /proc:exec`, zero shell, 2500 ms timeout, 8 KiB source cap, keyed per-IP rate limit), pure-HTML `<a class="preset-pill">` preset switching (`0 B` JS), and in-browser syntax highlighting via zero-import freestanding `dist/highlight.wasm` (no highlight `fetch` / CSRF loop).
- `server/` idiomatic `std/http` server (`http.ReadRequest`, `http.NewResponse`, `http.Bind`, automatic `HEAD` handling, `static.ServePrefix`, `static.Serve`, env-driven session secret & `Secure` cookie flag).

## Build and run

```sh
cd site
kuda fmt .
kuda check --no-cache .
kuda build -o dist/kuda-site .
./dist/kuda-site
```

Listens on `0.0.0.0:8080` by default and exposes `GET /healthz` and `GET /readyz`.
Set `KUDA_SESSION_SECRET` (32+ bytes) and `KUDA_COOKIE_SECURE=1` behind TLS.
