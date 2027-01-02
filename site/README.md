# The Kuda website

The [Kuda site](https://kuda.m31labs.dev) runs on `std.http` with [Shimu](https://github.com/odvcencio/shimu) (`v0.11.0`) powering the web framework layer (API catalog/search, SEO head metadata, syntax highlighting, auth/CSRF, rate limiting, and static file serving). Kuda itself owns all 3D rendering, Selena shaders, and WebGPU/native GPU scenes with zero external dependencies. Open `/docs` to browse all 49 handbook chapters across 7 groups, use `/docs/search` to search both guides and API symbols without JavaScript, try 16 presets across 8 compiler modes (`check`, `verify`, `verify-strict`, `facts`, `fmt`, `run`, `bin`, `wasm32`) in the playground, run five live 1440p WebGPU benchmarks with downloadable pass `pprof` profiles at `/benchmarks`, or inspect `/sitemap.xml` and `/robots.txt`. Use `/api?q=TrimAscii` to jump from a search result to a declaration in `std.text`.

## Where the reference comes from

| Route | Build input |
| --- | --- |
| `/benchmarks`, `/bench/` | [WebGPU benchmark controls and player](../bench/scene3d/live/README.md) (5 scenes at 2560 × 1440 with opt-in downloadable pass `pprof` profiles) |
| `/docs`, `/docs/<slug>` | 49 chapters across 7 groups in `docs/docs.kd` (45 Markdown++ chapters in `docs/content/` plus 4 embedded references) |
| `/docs/search?q=<term>` | Server-rendered unified search across all 49 handbook chapters and all loaded `/api` packages & symbols |
| `/docs/spec` | The language specification in [docs/SPEC.md](../docs/SPEC.md) |
| `/docs/grammar` | The EBNF summary from the specification and the parser productions in [grammar/kuda.rules](../grammar/kuda.rules) |
| `/docs/idioms` | The same [guide](../docs/IDIOMATIC_KUDA.md) as `kuda idioms` and `kuda api idioms` |
| `/docs/style` | The same [project-level style guide](../docs/KUDA_STYLE_GUIDE.md) as `kuda style` and `kuda api style` |
| `/api`, `/api/std.selena` | `kuda doc --json` on the standard and extension libraries bundled by [native.libs](../kudac/standalone/native.libs) |
| `/sitemap.xml`, `/robots.txt` | Dynamically emitted XML sitemap covering `/`, `/docs`, all 49 chapters, `/api`, all loaded packages, `/playground`, `/benchmarks`, `/scene3d`, and `/scene3d/classic` |

Run `kuda run scripts/language.kd` in this directory to regenerate the four embedded references. Rebuild the server to pick up their contents. To refresh library declarations, run `kuda run scripts/reference.kd` and restart the server. Both commands run as part of the full build below.

The API generator writes `dist/api.catalog`. Keep this file next to the other files in `dist/` when packaging the site. Shimu reads it once at startup. Search and navigation work without browser scripts. Package descriptions live in `scripts/reference.kd`. Edit the comments on declarations in their source files to update the API prose.

## Change the text

The tutorials and explainers use one Markdown file per chapter in `docs/content/`.

1. Edit the chapter, for example `docs/content/tour.md`.
2. Run each sample that you changed, and paste its real output into the page:

   `kuda run sample.kd`

3. If you change the title of a chapter, change it in `docs/docs.kd` too. That file also holds the order of the chapters, their groups and their summaries.
4. For a new chapter, add an entry with its `@mdpp_file` line in `docs/docs.kd`.

These rules keep the samples correct:

- A code block with `func main` is a whole program that builds.
- A block with the word `no_check` after `kuda` shows a mistake, or needs another way to build. A comment in the block says which.
- Link to a chapter as `/docs/tour`. Link to files of the repository with their full address.

## Where things are

| Path | What it holds |
| --- | --- |
| `main.kd`, `server/server.kd` | The program and its pages |
| `server/exec.kd` | The playground: which command it runs, and what it refuses |
| `pages/views.kdm`, `pages/render.kd` | The text, SEO head metadata (`shimu/web/seo`), sitemap/robots, and HTML of the landing page, playground and 3D pages |
| `docs/docs.kd`, `docs/content/`, `pages/reference.kd` | The 49-chapter / 7-group guide registry, articles, unified Docs+API search, mobile drawer, and package views |
| `presets/presets.kd` | The 16 sample programs of the playground (including `@grad_of`/`@value_and_grad`, strict `@requires`/`@ensures`, and certified `Interval64` transcendentals) |
| `../examples/selena/stream/`, `server/selena.kd` | The Parallax WebGPU graph, geometry generator, camera and HTTP range handler |
| `scene/classic/client.kd`, `scene/host.kd` | WebAssembly frame writer and Kuda browser host for the four classic KGPU scenes |
| `scene/highlight.kd` | WebAssembly syntax highlighter for the playground |
| `benchmark/` | WebGPU runs, results links, thumbnails and the list of files served under `/bench/` |
| `public/` | The style sheet and the KGPU v2 player |
| `../assets/brand/` | The logos. The site has no copy of its own |
| `scripts/deploy.kd`, `Dockerfile`, `k8s/` | Deployment |

The documentation and API search send no scripts. The landing page renders
a vector fallback and a packet layout on the server. Kuda compiles
[`scene/prism.kd`](scene/prism.kd) to a browser module that makes the packet
editable and connects the controls to the [Selena player](../docs/SELENA_GRAPHS.md#embed-a-graph-in-a-page).
Without WebGPU the page shows `public/parallax.webp`, a 1280 × 1280 capture
of `/selena/index.html?embed&paused&size=1280` after the four mesh slots fill.
The playground works without scripts too, and loads WebAssembly only to color the source text.

### Inspect the knight

Choose **Knight** to bring the model into the foreground. Drag to turn it,
select Obsidian, Moonstone or Emerald, and move the key light around the
carving. Switch from **Cartoon** to **Studio** to see the carving under
the same light and camera. **Reset** restores the cartoon and Obsidian.
The inspection view uses the same WebGPU canvas. It pauses a
playing ocean until you close it. Escape returns to the page.

The [generator](scene/knight/main.kd) builds two meshes in one buffer.
The [faceted piece](scene/knight/facets.kd) uses the distance to each
triangle edge for its fine bevels. The carving has a contoured cheek
and throat, recessed nostrils, sculpted eyelids and 68 mane sweeps.
Try **Studio** with Moonstone. Pause, zoom into a lock of the mane and
set **Bounces** to 0. Increase it to 3 to see light reflected back into
the grooves. The lighter stone returns more light than Obsidian.

At build time, `std.selena` traces 32 cosine-weighted rays per vertex
against each mesh separately. Cartoon retains its local reflections.
For Studio the [bake](scene/knight/occlusion.kd) follows each ray across
the whole carving. A hit links the receiver to the three corners of
the triangle it saw. Kuda passes light along these links three times,
storing the strength, average direction and proportion of gold hits
for each order. The [material](scene/knight/gem.sel) evaluates those
values with the live lamp and stone, including light from the hidden
side of the mane. The paths assume a rigid piece. An inward ray
measures thickness for backlighting on Moonstone and Emerald.

The 144-byte motion block keeps the style at offset 128. Control channel
3 accepts a bounce count from 0 to 3 and stores the number to omit at
offset 132. A zero-filled block therefore starts with all three available
when you switch to Studio.

The second pass converts HDR to display color and preserves coverage
for the transparent frame. Open `/selena/knight.html` for the standalone
player. Run `kuda test scene/knight` from this directory for the geometry,
occlusion and camera checks.

### Focus the ocean

On the home page, drag to turn the camera or use the arrow keys. Move either
lens slider to freeze the action for eight samples. When the image settles,
tap a ray to focus on it. Press Play to leave the lens. The two scene sizes
simulate 16,384 or 1,048,576 instances. The counts below the image come from
GPU culling and the geometry stream. Changing the scene size starts a new
graph and resets the camera. Reduced motion starts the scene paused.

In the packet inspector, change `version` to 513. The two bytes at offset
four become `01 02`. The compiler calculates each field offset with
`@offsetof`. Check the layout with `kuda test pages/packet.kd`.

## Version numbers

The text does not name the current version of Kuda, so a release does not change it. `kuda.toml` is the one place with numbers: `version` for the site, and the version of Shimu under `[dependencies]`.

## Build

Build the compiler from this checkout first with `kuda run build.kd -- build`
at the repository root (the benchmark player imports `std.gpu.pprof`, added
after the `v0.26.0` tag). Then run these commands from `site/` on Linux:

```sh
export KUDA_BIN="$PWD/../dist/kuda"
"$KUDA_BIN" get
"$KUDA_BIN" run scripts/deploy.kd -- --build-only
./dist/kuda-site
```

`kuda get` uses Git to load the pinned Shimu revision. The build embeds the site
mark, compiles the server and generates the browser modules and scenes.
`--build-only` stops before container staging and deployment. Use
`--stage DIR` to build the container inputs in a new directory without
publishing them.

Without `KUDA_SITE_ADDR` the server listens on `127.0.0.1:3131`. `GET /healthz` and `GET /readyz` answer `ok`.

Run `kuda test docs` and `kuda test scripts/language.kd` to check the chapter registry and generated references.

Open `/scene3d` to orbit Parallax. The regular and million-instance
players at `/selena/index.html` and `/selena/wide.html` share one geometry
bank. The renderer requests the byte ranges it needs. Keep the HTML and
`geometry.bin` files together. Select **Lens**, let the exposure settle
and tap the image to focus. **Save EXR** downloads the linear frame.

Open `/scene3d/classic` for the four original WebAssembly demos. Run
`kuda test scene/classic` and `kuda test server` for the frame and file
transfer tests. See the [graph guide](../docs/SELENA_GRAPHS.md) for
the WebGPU browser checks.

## Run the WebGPU benchmarks

Open `/benchmarks` in a WebGPU browser. Dock 07 follows a crowd through a
port. High Pass streams terrain. Whitecaps simulates an ocean surface,
Cut Glass traces colored light and Tidal Lock tracks particles in orbit.
All five scenes render at 2560 × 1440 at every window size.

Select **Watch scene** for untimed playback. Run 6 seconds for a quick
check, 54 seconds for a longer sample or 2 minutes to look for stalls.
Save the JSON after a run to compare timings. All five scenes also support
opt-in WebGPU pass profiling (`?pprof` or **Profile GPU** on a timed result)
with downloadable `pprof` files for `kuda pprof top`. The
[measurement guide](../bench/scene3d/live/README.md#check-frame-pacing)
explains how to compare browser callbacks with GPU submissions and read GPU
pass profiles.

To serve just the benchmarks, run these commands from `site/` with
`KUDA_BIN` set as above. Choose a directory that does not exist yet.

```sh
"$KUDA_BIN" run scripts/deploy.kd -- --stage-benchmarks dist/webgpu
docker build --target benchmarks -t kuda-bench dist/webgpu
docker run --rm -p 127.0.0.1:3131:8080 kuda-bench
```

The standalone target serves the same two routes as the site. It needs
neither the compiler nor a model file at runtime. To share a host with
an existing Kuda site, route `/benchmarks` and `/bench/` to the benchmark
server. Both use the site's `/gpu.js` and brand assets.

To refresh only the player, run
`kuda run bench/scene3d/live/preview -- --site` from the repository root.
The compact modules go in `site/dist/bench`. Add new player files to
[`benchmark/assets.kd`](benchmark/assets.kd) so the server and the
container build use the same list. The public build takes no optional
models or texture inputs.

## Settings

| Variable | What it does |
| --- | --- |
| `KUDA_SESSION_SECRET` | The key for signed sessions. It needs 32 bytes, and only the first 32 count. With a shorter key or none, the server makes a random one, and a restart ends all sessions |
| `KUDA_COOKIE_SECURE` | `1` sends cookies only over HTTPS. Set it behind TLS |
| `KUDA_SITE_ADDR` | The local default is `127.0.0.1:3131`. The container sets `0.0.0.0:8080` |
| `KUDA_BIN` | The compiler for the playground. Without it, the server uses `/app/bin/kuda`, and then `/usr/local/bin/kuda` |

`scripts/deploy.kd` reads `KUDA_BIN`, `KUDA_SITE_IMAGE`, `KUDA_SITE_NS` and `KUDA_SITE_HEALTHZ`. With `--dry-run` it only prints its steps.

## The playground

The playground runs the real compiler on text from strangers across 8 modes: `check`, `verify`, `verify-strict` (`kuda verify --strict --json`), `facts` (`kuda facts`), `fmt`, `run`, `bin`, and `wasm32`. These limits are in `server/server.kd` and `server/exec.kd`:

- The source has at most 8 KiB, and the output 4 KiB.
- The compiler and the program have 2,500 milliseconds together.
- One address can send 30 requests per minute.
- Each form needs a signed token of its session.
- No mode accepts `@mdpp_file`, `@embed` or `@include`, because they read files during the build.
- Run refuses a source with `/proc:`, `/net:`, `/fs:`, `/unsafe`, `/env`, `fs.`, `net.`, `proc.`, `os.`, `unsafe` or `extern`.

**The last rule only compares text. It is not a sandbox.** The container protects the machine: `k8s/deployment.yaml` runs the server without root, without extra rights, and with a file system that it cannot change except `/tmp`. `k8s/network-policy.yaml` forbids connections from the server to other machines. `scripts/deploy.kd` applies only `deployment.yaml`, so apply the other files in `k8s/` yourself.

The button for WebAssembly builds only what the `wasm32` target accepts: numeric functions without host operations such as `println`. The sample list tracks `presets/presets.kd`; check the current presets for which samples build for WebAssembly.
