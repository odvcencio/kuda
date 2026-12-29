# The Kuda website

This folder holds the site of the Kuda language, <https://kuda.m31labs.dev>: the landing page, the documentation, a 3D demo and a playground. The site itself is a Kuda program on top of `std.http` and [Shimu](https://github.com/odvcencio/shimu).

## Change the text

The documentation is Markdown, one file per chapter in `docs/content/`.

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
| `pages/views.kdm`, `pages/render.kd` | The text and the HTML of the landing page, the playground and the 3D page |
| `docs/docs.kd`, `docs/content/` | The documentation |
| `presets/presets.kd` | The sample programs of the playground |
| `scene/client.kd`, `scene/highlight.kd` | WebAssembly for the 3D demo and for colors in the playground's editor |
| `public/` | The style sheet and the JavaScript for the 3D demo |
| `../assets/brand/` | The logos. The site has no copy of its own |
| `scripts/deploy.kd`, `Dockerfile`, `k8s/` | Deployment |

The landing page and the documentation send no JavaScript. The playground works without it too, and loads WebAssembly only to color the source text.

## Version numbers

The text names no version of Kuda. `kuda.toml` is the one place with numbers: `version` for the site, and the version of Shimu under `[dependencies]`.

## Build

The current compiler does not build the whole site yet. These parts stop it:

| Part | What the compiler says |
| --- | --- |
| `pages/views.kdm` | `KD2415` for the `.kdm` component |
| `docs/docs.kd` | `KD2415` for `@mdpp_file`, which turns Markdown into HTML during the build |
| `scene/client.kd` | `KD2415` for `as_bytes` on an array |
| `boot.js` in `scripts/deploy.kd` | The flags `--target=js` and `--browser-runtime` no longer exist |

The compiler stops at the first problem of each part, so there can be more. What you can do today, from this folder:

```sh
kuda get
kuda check presets
kuda check scene/highlight.kd
mkdir -p dist
kuda build --target=wasm32 scene/highlight.kd dist/highlight.wasm
```

`kuda get` loads the modules that the site needs into your module cache. Without it, the other commands stop with `KD5014`.

A compiler that builds the four parts above builds the site with these lines:

```sh
kuda check .
kuda build -o dist/kuda-site .
./dist/kuda-site
```

The server listens on `0.0.0.0:8080`. `GET /healthz` and `GET /readyz` answer `ok`.

## Settings

| Variable | What it does |
| --- | --- |
| `KUDA_SESSION_SECRET` | The key for signed sessions. It needs 32 bytes, and only the first 32 count. With a shorter key or none, the server makes a random one, and a restart ends all sessions |
| `KUDA_COOKIE_SECURE` | `1` sends cookies only over HTTPS. Set it behind TLS |
| `KUDA_BIN` | The compiler for the playground. Without it, the server uses `/app/bin/kuda`, and then `/usr/local/bin/kuda` |

`scripts/deploy.kd` reads `KUDA_BIN`, `FTLC`, `KUDA_SITE_IMAGE`, `KUDA_SITE_NS` and `KUDA_SITE_HEALTHZ`. With `--dry-run` it only prints its steps.

## The playground

The playground runs the real compiler on text from strangers. These limits are in `server/server.kd` and `server/exec.kd`:

- The source has at most 8 KiB, and the output 4 KiB.
- The compiler and the program have 2,500 milliseconds together.
- One address can send 30 requests per minute.
- Each form needs a signed token of its session.
- No mode accepts `@mdpp_file`, `@embed` or `@include`, because they read files during the build.
- Run refuses a source with `/proc:`, `/net:`, `/fs:`, `/unsafe`, `/env`, `fs.`, `net.`, `proc.`, `os.`, `unsafe` or `extern`.

**The last rule only compares text. It is not a sandbox.** The container protects the machine: `k8s/deployment.yaml` runs the server without root, without extra rights, and with a file system that it cannot change except `/tmp`. `k8s/network-policy.yaml` forbids connections from the server to other machines. `scripts/deploy.kd` applies only `deployment.yaml`, so apply the other files in `k8s/` yourself.

The buttons for a binary and for WebAssembly pass flags that the current compiler refuses (`--target=bin`, and `-o` with `wasm32`).
