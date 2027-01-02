# Changelog

All notable changes to Kuda (`δ&`) will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- [Inspect one slow GPU frame](docs/PROFILING.md#focus-on-a-single-frame) with `kuda pprof top --focus`. Use `&pprof&profileFrames` in the WebGPU benchmarks or `gpu.labelRange` in a renderer to name passes after recording them.

## [0.26.1] - 2027-01-02

### Added

- **WebGPU pass profiling (`std.gpu.pprof`, `#733`, `#734`, `#738`, `#740`):** [profile WebGPU passes](docs/PROFILING.md#profile-webgpu-render-and-compute-passes) with `std.gpu.pprof`, inspect captures with `kuda pprof top --focus NAME` (including executions below timestamp resolution), profile individual GPU solver stages in Dock 07 (`#738`), match slow WebGPU frames to browser/submission/GPU timings (`#740`), and download GPU pass profiles from all five browser benchmarks.
- **Zero-alloc image codecs (`#743`):** added image probe, resizer, GIF89a, JPEG, and WebP VP8L codecs in `stdlib/image`.
- **Batched WebGPU water ticks (`#732`):** `std.water.stepBatch` advances multiple simulation ticks in one WebGPU compute pass (`batchTicks` in [`docs/WEB_AND_GFX3D.md`](docs/WEB_AND_GFX3D.md#simulate-ripples-on-a-reflecting-plane)); Dock 07 includes all water ticks between draws in measured frame timings.
- **New 1440p WebGPU benchmarks (`#730`):** added Whitecaps, Cut Glass, and Tidal Lock alongside Dock 07 and High Pass.
- **Deep documentation, embedded CLI reference & site upgrade (`#735`, `#736`, `#737`):** aligned core `docs/`, `internal/apidoc/topics.md` (adding all 12 missing `std.*` modules), `docs/IDIOMATIC_KUDA.md`, `docs/KUDA_STYLE_GUIDE.md`, and `docs/CRYPTO_VERIFICATION.md` with `v0.26.x`; expanded the site handbook from **46 to 49 chapters** (`crypto-verification`, `portable-gpu-and-autodiff`, `fast-builds-and-distribution`); upgraded the site landing page, `/benchmarks` top nav, search/shortcuts, **8 playground modes** (`verify-strict`, `facts`), and **16 presets** (`grad-autodiff`, `strict-contracts`, `interval-transcendentals`).

### Fixed

- **Cooperative `factotum.*` scheduling & suite diagnostics (`#739`):** routed `factotum.{dial_unix,read,write,close}` through the task-aware `linuxrt` scheduler in `parallel` non-Windows/non-iOS builds so fibers sharing a worker thread yield instead of deadlocking inside raw `poll()` (fixing `test_std_tls_mtls` under single-CPU contention), added a deterministic `@budget(threads = 1)` regression test in `scripts/test_std_factotum.kd`, and printed the last non-empty log lines in `scripts/run_suites.kd` when a suite exits non-zero without a `FAIL` prefix.
- **Browser animation & CI reliability (`#728`, `#729`, `#731`):** handled early callbacks and reported browser clock in `scene3d` (`#728`), reduced browser allocations in Dock 07 animation (`#731`), synced `v0.26.0` CI seed digests and packaging manifests, and eliminated three `SIGPIPE=SIG_IGN` stdin pipe races in `scripts/test_kudac_cell.kd` (`#729`).

## [0.26.0] - 2027-01-01

### Added

- **Full non-`main` `uses` capability enforcement (`#715`):** removed the `declHasUses` bypass on non-`main` functions in `kudac/standalone/authority.kd`, `cap.kd`, `through.kd`, and `kudac/sema.kd`, enforced transitive and callback capability rows across every non-hidden function (`KD4201`, with `SetFixMain` preserving `kuda fix` behavior), annotated 1,649 helper signatures across 148 files with minimal `uses` rows (`KD4202` allowlists preserved), added 9 regression tests in `test_kudac_cap` (65/65), and updated `docs/SPEC.md` §4.1, `README.md`, and `kudac/standalone/README.md`.
- **Fail-closed `kuda verify --strict`, MCP contract details & `KD2415` polish (`#712`):** added `--strict` to `kuda verify` / `kudac verify` (exit `1` on any `UNPROVEN` obligation, seal-compatible `"status":"FAIL"`/`"PROVED"` JSON, locked `kuda.toml` routed properly), serialized `contracts` (`slice_bounds` and `div_non_zero` kinds; `@no_panic` findings remain under `violations`) in MCP `kuda_verify` JSON replies, and enriched `KD2415` diagnostics with offending call/identifier/SIMD operator details.
- **Official Project Wycheproof corpus & OpenSSL 3.x differential crypto oracle (`#723`):** added `testdata/wycheproof/` (Apache-2.0, full `LICENSE` included, 1.3 MB, upstream `C2SP/wycheproof` `cb2308fa`) with `scripts/test_kudac_wycheproof.kd` (`1,977 / 1,977` vectors passing: `1,172` valid, `321` invalid, `484` acceptable, `0` failed across ChaCha20-Poly1305, X25519, ECDSA P-256 P1363, ECDH P-256 SPKI, HKDF-SHA256, and HMAC-SHA256) and `scripts/test_kudac_crypto_diff.kd` (`168 / 168` OpenSSL 3.0.13 differential checks passing when `/usr/bin/openssl` is present; skips cleanly with exit `0` if absent), both wired into `scripts/run_suites.kd` and `scripts/package_selfhost_native.kd` (**110/110** suites).
- **Multi-OS native CI, release matrix, Windows `.zip` & WinGet 1.6 (`#711`, `#724`):** added `.github/workflows/{ci,release}.yml` and pure-Kuda `scripts/ci_verify_native.kd` verifying **5/5 green live multi-OS CI** across `linux/amd64` (`ubuntu-24.04`), `linux/arm64` (`ubuntu-24.04-arm`), `darwin/arm64` (`macos-15`), `windows/amd64` (`windows-latest`), and `darwin_tasks`/Windows bootstrap; added a pure-Kuda PKZIP writer emitting `kuda-selfhost-windows-amd64.zip` (CRC & byte-for-byte verified) in `scripts/package_selfhost_native.kd`; graduated WinGet 1.6 manifests to `InstallerType: zip`; and wired `.zip` + `.deb` + `FROM scratch` Docker build checks into `release.yml`.
- **Pure-Kuda distribution packager & editor sync (`#709`):** added `scripts/package_dist.kd` (deterministic pure-Kuda `ar`/`ustar`/`gzip` Debian `.deb` builder verified with `dpkg-deb`, Homebrew formula & WinGet 1.6 renderer, strict version/date checks), checked in manifests under `packaging/` (Homebrew, WinGet 1.6, Debian control template, `Dockerfile.scratch`), and synced `editors/vscode/package.json` and `editors/zed/extension.toml` to `0.26.0`.
- **Windows `amd64` MIR codegen & full 4-target `.kfc`/`--jobs` parity (`#726`):** enabled MIR lowering for `windows/amd64` (`97.6%`, `5,908 / 6,050` functions of `kudac/standalone` through MIR, Wine-verified), reserved `r15`/`r14`, disabled the AMD64 red zone on Windows, added Windows RIP-relative `.idata` descriptor handling, enabled `KDFN1`/`.kfc` cache (`FnFlagWindows`, `FnValWinRip`) and `--jobs=<N>` parallel MIR on `windows/amd64` with full **4-target bit-exact parity** (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`).
- **Windows `readlink` & Vulkan/Metal `@kernel` dispatch parity (`#714`):** implemented Win32 reparse-point `sys_89` (`readlink`) in `kudac/standalone/runtime/windows.kd` (`\??\` rewriting, `WC_ERR_INVALID_CHARS`, returns `-ERANGE` when `needed > size` while exact fits succeed, fail-closed errors), optional scalar uniform buffer binding at slot `S` in `runtime/linux_vulkan.kd`, and BF16 stride-2 + `_Params` binding at `buffer(2S)` in `runtime/darwin_metal.kd`.
- **Certified `Interval64` transcendentals & LRAT flagship metrics (`#713`):** added outward-rounded `IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, and `IvPow` to `stdlib/sci_interval.kd`, expanded `scripts/test_sci_intervals.kd` with 120-digit exact-reference certification tables (110 cases + `linux/arm64` cross-build check), added opt-in `--stats` (and `--`) to `examples/lrat/main.kd`, and extended `bench/flagship` Workload 3 with a 4.57 MB streaming proof measuring peak RSS (`VmHWM`), throughput (MB/s), and peak live clauses.
- **True on-demand bundled library/stdlib checking (`#719`):** added token-based transitive reachability and source slicing in `kudac/standalone/check.kd` / `packages.kd` so bundled `std.*`/`x.*` libraries skip checking unreachable function bodies while keeping root packages eagerly checked and output binaries bit-exact (`std.selena` `5.6×` check / `4.3×` total, `std.render` `5.4×` check / `4.1×` total, `std.http` `3.0×` check / `1.6×` total).
- **Multi-OS `KDFN1`/`.kfc` cache & parallel MIR codegen (`#718`):** extended `fn_cache.kd` (`kuda-fn-cache-v3`) and `mir_parallel.kd` (`--jobs=<N>`) to `linux/arm64` and `darwin/arm64` targets from Linux hosts with full ARM64 instruction/ADRP relocation scanning, Darwin `libSystem` import-table hashing, cross-target cache isolation, and bit-exact parity (`1.11×` `linux/amd64`, `1.23×` `linux/arm64`, `1.08×` `darwin/arm64`).
- **Warm CoW fork server `kuda daemon` (`#720`, `#725`):** added `kuda daemon start|stop|status` and `--daemon` / `KUDA_DAEMON=1` on `check`/`build` over a `0600` Unix domain socket (`0700` dir, symlink refusal, `SO_PEERCRED` peer-UID check, fast inode-tuple check with SHA-256 fallback when the tuple differs), pre-warmed `unpackRuntime()` + self-hash before `accept()` (cutting warm cached build latency **2.4×–2.7×**: `hello_cell` `8.68 → 3.26 ms`, `lrat` `10.04 → 3.95 ms`, `std.http` `12.11 → 4.97 ms`), fixed a cache-key poisoning bug so client args/env hash identically to cold CLI builds, and updated `docs/SPEC.md` §9 RC baseline (`test_kudac_daemon` suite, 38/38).
- **Pure-GPU Wayland Vulkan WSI backend (`#722`):** added `--wayland-display` pure-GPU Wayland Vulkan WSI display support on Linux.
- **Dock 07 frame-allocation optimization (`#717`):** reused ankle and shoulder inputs in Dock 07, reducing measured per-frame allocation from 52 KB to ~41 KB/frame.

### Fixed

- **Real multi-OS CI platform fixes (`#716`, `#724`):** raised Windows `PEImports` from `0x1000000` (16 MiB) to `0x2000000` (32 MiB) with fail-closed `finishPE()` overlap guards, fixed `mir_emit.kd` `MResources` (`if arm64 || windows`), added PE section contiguity/non-overlap checks in `scripts/test_kudac_windows.kd`, fixed Darwin/ARM64 `sys_319` (`memfd_create` emulation) temp-file collision race with an atomic SplitMix64 counter + 64-attempt `EEXIST` retry + fail-closed `mac_unlink`, replaced the racing shell pipeline in `scripts/test_kudac_cell.kd:394` with a FIFO + `wait`, and reset `SIGPIPE` to `SIG_DFL` in the pipe-close test so hosted runners with `SIGPIPE=SIG_IGN` pass reliably.

## [0.25.0] - 2027-01-01

### Added

- **Parallel per-function MIR codegen (`#675`):** added `--jobs=<N>`, `-j <N>`, and `KUDA_JOBS=<N>` (`1..16`, auto-default `min(ncpu, 4)` when `nfunc >= 64` on eligible Linux `amd64` builds) compiling cache-missed MIR functions across forked Linux CoW workers via anonymous `memfd_create` + `MAP_SHARED` `KDFN1` streams, with canonical `emitCalled(1)` splicing, `--tape`-safe stubs, and bit-exact parity (`sha256(--jobs=1) == sha256(--jobs=4) == sha256(--jobs=8)`).
- **Content-addressed per-function machine-code cache (`#669`):** added `KDFN1` / `$KUDA_CACHE/fn-v1/<project-hash>.kfc` single-file indexed relocatable function caching (Linux `amd64` MIR builds; `arm64`/macOS/Windows/iOS stay fail-closed), hashing compiler SHA-256, target flags, whole-program layout, function signatures/bodies, and transitive inlineable callee dependencies; achieves **5 ms codegen / 24 ms median wall** on 120-function 1-edit incremental rebuilds with bit-exact parity vs `--no-cache`.
- **MIR-lowered `@grad` autodiff (`#670`):** added compile-time reverse-mode SSA automatic differentiation on MIR via `@grad_of(f, ...)` and `@value_and_grad(f, ...)` (`GLR=0` grammar rules, `KD2602` fail-closed validation, `f32`/`f64`, arity `1..8`, single-block and DAG multi-block control flow, nested `@grad` VJP reuse with cycle checks, `std.math` signature authentication, and `@realtime(alloc = 0)` compatibility).
- **Portable cross-GPU `@kernel` backends (`#668`):** added `@kernel` on pure pointwise functions and `kudac/emit_kernel.kd` targeting `--target=ptx|wgsl|metal|spirv` (Vulkan 1.3 binary SPIR-V validated with `spirv-val` and `naga`, NaN-preserving `min`/`max`/`!=`, BF16 on PTX/Metal failing closed on WGSL/SPIR-V, and native CPU scalar reference execution from the exact same `.kd` file).
- **Selena, math, lexer, and formatter polish (`#653`):** added Selena scientific float tokenization, compute ASI insertion with multiline guards, hex-literal tokenization before decimal, `--compute --check` stage validation, `.kd` scientific float literals (`generate_lex.kd` / `decimal.kd` exponent underscores), `std.math.{SqrtF64,PowF64,FastExp2F32}` + `Atan2F64` non-finite fix, `std.text.FormatF64Fixed`, atomic sibling-temp `kuda fmt -w`, and `.kdm` line-buffer truncation rejection.
- **TrueType collection face selection (`#667`):** `std.textlayout.ParseFontFace(data, index)` selects a zero-based face in a TrueType collection (with `sfntVersion` validation, header/directory overlap rejection, and v2 bounds checks). Keep the whole collection mapped for glyph lookup and outline extraction. Existing `ParseFont` calls still reject collections.
- **Browser OpenPBR & scene-authoring additions (`#658`–`#666`, `#671`–`#674`):** wavelet subpixel emitter preservation (`#658`), directional irradiance grid bounce light (`#659`) and `bakeIrradiance` (`#660`), focused-edge DOF blur fix (`#661`), live area-light shadows (`#662`), `frameSubject` (`#663`), browser model studio example (`#664`), direct/indirect light layers (`#665`), `dynamicShadow` for moving casters (`#666`), camera occluders (`#671`), irradiance bake `focus` grid (`#672`), distant `scene.simplify` mesh LOD (`#673`), and seeded detail patterns with optional GPU pages (`#674`).
- **1440p WebGPU streaming, terrain & browser module cap (`#677`–`#696`):** added `High Pass` 2M-triangle streamed-vs-resident terrain benchmark and `Dock 07` live preview (`#682`, `#684`, `#689`, `#694`), raised browser module cap to 4 MiB without enlarging the native IR buffer (`#690`), fixed-cache large mesh and height-map streaming (`#683`, `#686`, `#687`, `#691`–`#693`), world-space triplanar detail (`#688`), async parallel material startup (`#681`), shared finish pipelines (`#678`), frame-budget mesh LOD (`#677`), grazing/depth detail fixes (`#679`, `#680`), reduced rectangular reflection & soft shadow branching (`#685`, `#695`), and linked 1440p WebGPU benchmarks from `README.md` (`#696`).
- **ARM64 `jumpNext` capacity:** sized `kudac/standalone/arm64_operand.kd:jumpNext` from `4,194,304` to `8,388,608` entries to match the 32 MiB `image` buffer now that the signed `darwin/arm64` compiler exceeds 16 MiB of `.text` (`16,975,096` bytes total).
- **Release-candidate contract baseline (targeting `v0.30.0`, `docs/SPEC.md` §9):** documented the stabilized baseline covering core syntax and `GLR=0` grammar (`grammar/kuda.rules`), `kuda.toml`/`kuda.lock` schemas, `KDxxxx` diagnostic code assignments, `uses /path:mode` capability grammar, `kuda-seal-1` + `--facts` + `.proof.json` receipt wire schema, and Tier-1 `std.*` modules (`std.text`, `std.json`, `std.path`, `std.collections`, `std.crypto`, `std.aead`, `std.x25519`, `std.ec`, `std.pqc`, `std.mldsa`, `std.tls`, `std.http`, `std.sci`, `std.cell`, `std.window`).
- **Proof-carrying receipts (`#644`, `#654`):** added end-to-end `--proof=<path>` on `kuda build` and `--require-proof` / `--proof <path>` on `kuda verify-receipt`, validating strict RFC 8259 `kuda verify --json` or LRAT verdict JSON, embedding `proof_sha256` inside `.kuda.seal` before optional ML-DSA-65 signing, and checking `/proc/self/fd` `(dev, ino)` anti-swap identity. `#654` unified 4-file staging in `output.kd` (`staged`/`goals` `[4]str`, renaming `.proof.json` -> `.facts.json` -> `.seal.json` -> binary last), rejected self-proof/input collisions in `outputApart` (including `publicAssets`, `sealProofPath`, and `sealSignKey`), and extended stale `.proof.json` cleanup and non-regular sidecar checks to `buildKernel()` (`--target=wasm32`/kernel builds).
- **Static `@requires` and `@ensures` verification (`#640`):** `kuda verify` statically checks `@ensures` postconditions across reachable return paths and call-site `@requires` preconditions on top-level non-generic integer/`bool` functions within the decidable fragment (`PROVED`, `COUNTEREXAMPLE` exit `1`, or `UNPROVEN` exit `0`).
- **RFC/NIST/FIPS/Wycheproof-derived crypto vector suites (`#636`, `#648`):** added five standalone suites (`stdlib/aead_vectors_test.kd`, `stdlib/x25519_vectors_test.kd`, `stdlib/ec_vectors_test.kd`, `stdlib/mldsa_vectors_test.kd`, `stdlib/tls_vectors_test.kd`), documented coverage in [`docs/CRYPTO_VERIFICATION.md`](docs/CRYPTO_VERIFICATION.md), and wired `scripts/test_kudac_crypto_vectors.kd` (`--require-tests`) into `scripts/run_suites.kd` and `scripts/package_selfhost_native.kd`.
- **Reproducible flagship showcase (`#643`):** added [`bench/flagship`](bench/flagship/README.md) (`kuda run bench/flagship -- /abs/path/to/kuda`) measuring six live workloads: tiny static exe launch latency, self-hosted compiler rebuild, sealed streaming LRAT, verified bounds + freestanding `wasm32` builds, in-process crypto microbenchmarks (`std.aead`, `std.x25519`, `std.mldsa`), and Selena shader compilation.
- **Cross-package LSP rename/references and `kuda fix` auto-remediation (`#638`):** extended `kuda fix` with conservative `KD7015` (compound ops) and `KD7019` (redundant scalar zero-init) rewrites verified with `kuda check --no-cache`, and added workspace rename/references in `kuda lsp`.
- **Multi-OS host packaging (`#637`):** added `--all-platforms` to `scripts/package_selfhost_native.kd` to archive `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64` with binary header verification and `SHA256SUMS`, and fixed JSON/embed error output in `kuda test`.
- **Explicit `Vec<T,N>` on `wasm32` `simd128` (`#631`):** lowered `Vec<f32,4>`, `Vec<f64,2>`, `Vec<i32,4>`, and `Vec<u32,4>` operations to WebAssembly `v128`/`simd128` (`0xfd`) instructions with `scripts/test_kudac_wasm_simd.kd` coverage (other vector shapes, masks, integer division, and shuffle are rejected).
- **Embedded-asset tests (`#629`):** added repeatable `--embed name=path` on `kuda test`.
- **Signed Unix seconds (`#635`):** added `clock.unix_sec() -> i64` under `/clock:ro` across Linux, macOS, and Windows and rejected the `clock_unix.sec` alias bypass in direct and MIR builtin dispatch (tightening unannotated non-`main` `uses` helpers deferred due to pre-existing `kudac/standalone` violations).
- **Linux gamepad input & X11 resize (`#560`):** added Linux gamepad support and live X11 window resize handling in the native window runtime.
- **Roadmap formalization & `std.evdev` docs sync (`#626`):** formalized the `v0.25`–`v0.30` milestone path in `ROADMAP.md` and synchronized `std.evdev` and `#577`–`#625` documentation.
- **Browser OpenPBR & path-tracing additions (`#632`, `#633`, `#634`, `#639`, `#641`, `#646`, `#647`, `#650`, `#652`):** added `jointSamples` motion blur (`#632`), linear OpenEXR export (`#633`), layered OpenEXR output with per-instance object IDs (`#634`), importance-sampled HDR panorama lighting (`#639`), wavelet denoiser and `exr: "denoised"` export (`#641`), binary glTF 2.0 `scene.addGLB` loader (`#646`), `render.photo` PNG + linear OpenEXR export from one exposure (`#647`), studio light rig and per-light camera visibility (`#650`), and deferring canvas resize while a photo exposure is running (`#652`).

- On Linux, [`kuda test --cell`](kudac/standalone/README.md#run-each-test-in-a-linux-cell) (`#620`) runs each test in a fresh cell with a private filesystem containing the test executable, no project-directory grants, no network, no inherited environment, and no inherited standard input.
- Windows supervisors can start a program with `proc.start_pipes`, exchange messages and collect its exit status.
- [Hidden Vulkan capture](docs/SELENA_GRAPHS.md#testing-a-virtual-display) reads the centered image and margins from a direct-display swapchain. Programs can replay Linux mouse packets through the same `std.evdev` decoder as the console.
- [Direct display](docs/SELENA_GRAPHS.md#direct-vulkan-display-on-linux) accepts an explicit Linux mouse through `KUDA_MOUSE_DEVICE`. Vulkan can require an exact GPU name.
- Windows programs can host a local Unix stream socket in parallel tasks, including a [Factotum service](docs/CELLS_RUNTIME.md#pinned-desktop-workers).

- [Direct Vulkan display](docs/SELENA_GRAPHS.md#direct-vulkan-display-on-linux) on Linux amd64 with `--direct-display`, including headless presentation.
- [Pinned desktop cells](docs/CELLS_RUNTIME.md#pinned-desktop-workers) on macOS arm64 and Windows amd64 with framed pipes and optional outbound network. Windows Factotum clients can connect to local Unix-domain sockets.

- [Export a textured OpenPBR material](docs/PACKAGES_AND_STDLIB.md#export-a-textured-openpbr-material) with `std.mtlx`. The MaterialX graph connects base color, metalness, specular roughness and tangent-space normal images. It can also carry occlusion and height maps.

- Browser scenes can enable [temporal antialiasing and motion blur](docs/BROWSER_SCENE.md#keep-moving-edges-steady) with `film.temporal`. Call `scene3d.resetHistory` before a cut. The [kinetic sculpture](examples/browser_motion/main.kd) demonstrates both.

- [Photograph a moving subject](docs/BROWSER_SCENE.md#photograph-a-moving-subject) with `scene.expose` or `scene3d.exposeScene3D`. Browser scenes can average up to 256 full poses in linear light and present the result once.

- [Browser exposures](docs/BROWSER_SCENE.md#photograph-a-moving-subject) now split large color sums into row bands. This lets an 8K exposure use the default WebGPU buffer limits while keeping full precision.

- Browser scenes can [turn highlights with the grain](docs/BROWSER_SCENE.md#turn-a-highlight-with-the-grain). Bake ridge directions and optional raised or engraved details with `openpbr.bakeGrain`, then share a high-resolution tile across materials.

- [Paint decals on browser materials](docs/BROWSER_SCENE.md#paint-a-decal-on-a-material) with `material.decal` or `config.decals`. Set color, coverage, roughness and metallic response at a separate resolution from the base maps.

- [Bake relief from triangles](docs/BROWSER_SCENE.md#bake-relief-from-triangles) with `openpbr.bakeRelief`. Transfer fine facet normals to a grain tile without adding those triangles to the live scene.

- Browser scenes can [use an HDR panorama](docs/BROWSER_SCENE.md#light-a-scene-with-a-panorama) for lighting, reflections and traced stills. `scene.daylight` builds a sky from a sun direction. Enable soft shadows and contact shading to show where objects meet.

- Set `film.temporal.settle` to [smooth stationary views](docs/BROWSER_SCENE.md#smooth-edges-when-the-camera-stops) with nine samples. Once the picture settles, the browser scene stops drawing until the next input or resize.

- Browser scenes can enable [GPU filtering for the OpenPBR energy table](docs/BROWSER_SCENE.md#give-a-surface-a-clear-coat) with `environment.filteredEnergy`. Custom pipelines can use `openpbr.filteredShader()`.

- Reflections from panoramas and filtered probes now follow the grain of [brushed metal and clear coats](docs/BROWSER_SCENE.md#give-a-surface-a-clear-coat) in browser scenes.

- Browser scenes can [soften bright reflections](docs/BROWSER_SCENE.md#soften-bright-reflections) with `film.diffusion` and give the halo a warm edge with `film.halation`.

- [Light a surface with a strip](docs/BROWSER_SCENE.md#light-a-surface-with-a-strip) using `scene.areaLight`. Live browser scenes and traced stills share the same light center, edges and radiance.

- [Aim up to eight spotlights](docs/BROWSER_SCENE.md#aim-a-spotlight) with `scene.spotlight`. Set `haze` to a density or a height profile to control how high the beams stay visible. The beams cast shadows on surfaces and in haze. Increase the lamp radius with soft shadows on to soften the edge of a cast shadow.

- Browser overlays can [read scene depth](docs/BROWSER_SCENE.md#fade-a-particle-against-a-solid-surface) with `overlayReadsDepth` to fade particles at a surface or stop a volume at a wall.

- Browser scenes can [keep fog close to the ground](docs/BROWSER_SCENE.md#keep-fog-close-to-the-ground) with `environment.heightFog`. The renderer accounts for height in direct views and planar reflections.

- [Grade browser scenes and traced stills](docs/BROWSER_SCENE.md#grade-colors-with-a-3d-lookup-table) with a shared 3D lookup table. Build one with `scene3d.colorLut` or pass your own samples in `film.lut`.

- [Show rooms through windows](docs/BROWSER_SCENE.md#give-windows-a-sense-of-depth) with `material.interior` on browser scenes. The room shifts with the viewpoint while the frame stays fixed.

- Use `film.temporal.reflections` to [reflect nearby objects on polished surfaces](docs/BROWSER_SCENE.md#reflect-nearby-objects-on-polished-surfaces). The browser renderer reuses the previous HDR frame and falls back to the environment at the edges of the view.

- Set [`causticBounds`](docs/BROWSER_SCENE.md#keep-caustics-inside-a-pool) to confine caustic light on surfaces and in the air to a world-space box in browser scenes.

- Use [`material.detail`](docs/BROWSER_SCENE.md#add-fine-surface-detail) to add small grooves, fibers or pores over a browser scene material. Several materials can share a detail layer and use different repeat counts.

- Let a bright wall [tint nearby contact shadows](docs/BROWSER_SCENE.md#light-a-scene-with-a-panorama) in browser scenes with `film.contactBounce`.

- [`std.water`](docs/WEB_AND_GFX3D.md#simulate-ripples-on-a-reflecting-plane) simulates shallow waves on the GPU in browser builds. The [interactive example](examples/browser_water/main.kd) uses the new `std.scene` draw hook to turn a tap into ripples in a reflection.

- [Native desktop graphics](docs/SELENA_GRAPHS.md#native-graphics-outside-the-metal-graph) can present Vulkan compute output directly on Linux amd64, blend indexed overlays on Windows amd64 and deliver pointer and keyboard events to Metal windows on Apple silicon.

- A Kuda browser project can now link local packages, embed binary assets and import `std.camera`, `std.scene`, `std.scene3d` and `std.render`. Follow [Build an interactive scene](docs/BROWSER_SCENE.md) to frame and light a scene in a single module.

- [Sample the aperture across several draws](docs/CAMERA.md#sample-the-aperture-across-several-draws) with `camera.ApertureSample` or the browser's `camera.applyApertureSample`. The camera keeps the focus plane fixed while near and far objects move across it.

- [`std.camera`](docs/CAMERA.md) frames subjects, moves a rig, projects points and casts picking rays. The packed `std.render` path tracer can now focus a thin lens on the CPU and GPU. A zero aperture or focus distance keeps the pinhole camera.

### Changed

- Reflections of [strip lights](docs/BROWSER_SCENE.md#light-a-surface-with-a-strip) on polished materials keep more of their brightness near the ends of a close light. The live browser renderer now follows the curved outline of the reflected panel.

- [Narrow spotlights](docs/BROWSER_SCENE.md#aim-a-spotlight) stay visible in haze as the camera moves. The browser renderer finds where a view ray crosses a beam, reducing flicker between adjacent depth samples.

- [Brushed surfaces](docs/BROWSER_SCENE.md#give-a-surface-a-clear-coat) keep their highlight direction in close-ups. Small UV charts could cause bright stripes across adjacent triangles in browser OpenPBR scenes.

- [Browser OpenPBR materials](docs/BROWSER_SCENE.md#give-a-surface-a-clear-coat) can skip the work for rough diffuse reflection, fuzz and thin film when all three are off. This also works in scenes where neighboring objects use those effects.

- The browser renderer groups depth reads for [reflections on polished surfaces](docs/BROWSER_SCENE.md#reflect-nearby-objects-on-polished-surfaces). It keeps the same search distances, first crossing and five refinement steps.

- [Browser scenes with more than 32 light slots](docs/BROWSER_SCENE.md#light-a-close-subject) can skip more distant lights when shading nearby surfaces. Camera and light data stay the same.

- Browser `std.render.capture` now uses the vertices last drawn on the GPU. `std.scene3d.snapshot` includes the dynamic vertex data beside the poses and lights.

- The amd64 optimizer packs four adjacent `f32` assignments with a shared operand and builds visibility masks from four or eight comparisons. AVX2 builds can gather eight masked `f32` lanes with signed 32-bit indices. The [kernel benchmarks](bench/kernels/README.md) cover rendering, physics, audio, byte processing and quantized scoring.
- [Scene3d](bench/scene3d/RESULTS.md) now refits the first level of the tree in each culling batch and compacts visible IDs in lane order. The `std.sci` four-bit packer, unpacker and lookup-table scorer process two codes per byte.
- **MIR sret & runtime `kuda-le1..le16` optimizations (`#609`):** upstreamed MIR optimizations, bounds proofs, and runtime I/O primitives.
- **Standalone compiler speedups (`#645`):** faster bundle cache check, method index, source load, and lex/norm loops in `kudac/standalone`.

### Fixed

- **Wave A — Verifier soundness, sema & `@realtime` hardening (`#702`):** saved/restored `vb_size` across `vb_refute` disjunction branches and isolated guarded terms in `vb_impossible`/`vb_arithmetic_edges` so `||` bounds do not leak across alternatives; tracked mutations inside `arena`/`rfork` header/size expressions and mutable borrow sub-expressions in `vc_walk_stmt`; wired `verify_module` (MCP) through `sema_check` and `vf_run(blob, src, true)` including `vc_run` contract checks; reported explicit `UNPROVEN` verdicts on contract clause (`>16`), parameter (`>16`), and expression-depth overflows; made division-by-zero probes per-parameter, reachability-guarded, and width-/signedness-wraparound-aware (`1u8 / (255u8 + 1u8)`); caught `par` deref write conflicts (`KD3007`), counted `arena` stack reservations in `@budget(stack=...)` (`KD8003`), validated all quoted contract attribute arguments/identifiers (`KD2601`), and classified Darwin Metal runtime calls (`metalDevice`, `metalClass`, `metalSelector`, `metalSend`, `metalSend6`) under `KD3405`.
- **Wave B — Output transactions, symlinks, `@constant_time`, AD & worker hardening (`#705`):** added pre-reserved backup/restore rollback in `publish()` and tightened stale sidecar handling across `.seal.json`/`.facts.json`/`.proof.json`; replaced symlink-following `fs.identity()` checks on active sidecars with no-follow `fs.lkind()`; extended `outputApart()` to cover bundle inputs and declared dependency `kuda.toml`/`kuda.lock` manifests; emitted fail-closed diagnostics in `constant_time.kd` past callee/taint/alias/param/iteration caps, resolved generic callees (`g<T>(secret)`), and walked block statements inside inline `if`/`match` expressions; applied the zero-adjoint guard in straight-line AD (`mir_grad.kd`) and unified overflow/underflow-safe `grEmitScaledDiv` for division and `math.hypot`; enforced the 8,192-entry `fn_cache.kd` cap with `fs.fsync(fd)`, restricted `tape_stubs` replacement in `host.kd` to `kudac/standalone`, and added 3-state `ECHILD`-safe waits in `mir_parallel.kd`.
- **Wave C — Tooling protocol (LSP/MCP), formatter, CLI & KDM hardening (`#706`):** escaped `text`/`lsp_note` via `lsp_text()`; enforced `65536`-byte wire ID limits with guaranteed-fit error fallbacks so oversized MCP/LSP replies never truncate or glue frames; hardened LSP header recovery against `content-length:` inside JSON bodies and raw LF; suppressed `id:null` responses on notifications and rejected explicit `id:null` (`-32600`); preserved `;` before ASI continuation tokens, kept inline block comments inline, and failed closed past 64 nested closures in `fmt.kd`; added symlink refusal, `fs.fsync`, checked `fs.chmod`, and `fs.unlink_checked` in `cli_write_file_atomic`, fixed `--target=gopkg -o result.go` output publishing, and fixed the `cli_file_size` fd leak; added `kdm_sym_overflow` past 256 symbols, fixed `@else{` across the 64 KiB chunk boundary, and scoped directive normalization away from literal markup text (preserving `{name}@elsewhere.com`).
- **Wave D — Stdlib crypto clearing, 9P, HTTP/HTTPS, cell & interval hardening (`#704`):** added fenced secret-zeroing helpers in `stdlib/mldsa.kd` and wiped secret stack buffers on all return paths; wiped `msg`/`block` on early return in `HkdfExpand` and `early[..]` in `HandshakeSecret` (`stdlib/tls.kd`); made 9P symlink checks fail closed (inspecting parent components and rejecting unknown `readlink` errors including Windows `ENOSYS`), stopped `TLCREATE` from unconditionally truncating existing files, honored `O_APPEND` in `TWRITE`, prevented FIFO blocking in `TGETATTR`/`TREAD`/`TWRITE`, and fixed `TREADDIR` pagination past 16 KiB; in `stdlib/http.kd`, added EOF truncation detection, chunked transfer-encoding decoding, `100`/`103` informational response skipping, and atomic temp-file + `fsync` + rename in `DoToFile`; in `stdlib/https.kd`, added informational-response handling and status validation; updated `cell.Close(&mut handle)` (`stdlib/cell.kd`) to return `void ! CellErr` and surface `proc.cell_kill_wait` errors; fixed `IvMid` on subnormal point intervals, `IvRad` on `±Inf` point intervals, and scaled AD division gradients in `stdlib/sci_interval.kd`.
- **Wave E — Portable `@kernel` backend hardening (`#703`):** bound all WGSL entry points in `@group(0)` and all SPIR-V entry points in `DescriptorSet 0` (avoiding overflow with 5+ kernels); aligned slice binding order (`inputs` first, `output` last), optional scalar uniform/params omission, and per-load bounds checks across Metal, SPIR-V, and WGSL; lowered memory-bearing `if-else` (`KESelect`) and short-circuit `&&`/`||` expressions to guarded control flow across PTX, WGSL, Metal, and SPIR-V; enforced the 8-storage-buffer cap on non-PTX targets and validated outputs with `spirv-val` (9/9 `.spv`) and `naga` (6/6 `.wgsl`).
- **Multi-scale diffusion bloom (`#649`):** softened browser path-traced bloom with a half-resolution mip chain (~22 MiB extra GPU memory at 3840×2160; `bloom: 0` skips those passes; leaves EXR unchanged) and a compact 7×7 filter in `render.printShader()`.
- **All 103 release suites green (`#648`):** settled free generic receiver methods before inline eligibility in `calls.kd`/`mir_call.kd`, fixed `test_kudac_openpbr_exr`, `test_kudac_darwin`, `test_kudac_realtime`, `test_kudac_ftlc_wave2`, and `test_kudac_cache` buffers (`16 → 32 MiB`), and wired `test_kudac_crypto_vectors`.
- **Stdlib `KD3002` borrows, header check caps & `clock.unix_sec` sync (`#642`):** resolved pre-existing `KD3002` aliasing diagnostics in `stdlib/ec.kd` and `stdlib/tls.kd` (plus wiping `c.message` in `Clear`), split header check capabilities, and synchronized `clock.unix_sec` grammar/docs.
- **Tiny triangle visibility & `rayBias` (`#630`):** scaled parallel-ray triangle tests by edge lengths, normalized face normals by area, and added `rayBias` capture option (`1e-9` to `1000`).
- Outbound-only macOS cells can resolve HTTPS host names over TCP when the sandbox denies a UDP bind.
- Linux supervisors with many open files can [start cells](docs/CELLS_RUNTIME.md) with a smaller file limit. The helper releases unused descriptors before it creates the worker's pipes.

## [0.24.2] - 2026-12-30

### Fixed

- **`kuda verify` guarded-term interning (`kudac/verify_blocks.kd`)**: allowed `vb_new` to intern compound arithmetic nodes with matching `guarded` state (`x.guarded == stored.guarded`) while keeping `vb_same` singleton equality restricted to unguarded `VBNumber` terms. Restores idiomatic `&&`-guarded predicate implications in Shimu (`web/cgi/cgi.kd` and `web/cgi/gltf_bridge.kd`, `7/7 PROVED`) without reintroducing guard-to-constant aliasing.

## [0.24.1] - 2026-12-30

### Fixed

- **`kuda verify` guard-scoped compound bounds & interning soundness (`kudac/verify_finite.kd`, `kudac/verify_blocks.kd`)**: stopped rejecting compound arithmetic nodes (`VBAdd`/`VBSub`/`VBProduct`/`VBMin`) against guard-scoped `low`/`high` bounds inside short-circuiting antecedents (`!valid || ...`) while keeping full overflow/underflow checks and `result <= x.limit`; prevented `vb_new` from interning guard-scoped terms or mismatched signedness and restricted `vb_same` singleton equality to unguarded `VBNumber` terms. Fixes DeltaDB's `reader_group_progress` (`8/8 PROVED`) and prevents guard-scoped intern aliasing.

## [0.24.0] - 2026-12-30

### Added

- **Kuda Style Guide & Offline `kuda style` CLI (`#552`)**: added [`docs/KUDA_STYLE_GUIDE.md`](docs/KUDA_STYLE_GUIDE.md) covering project layout, Go-style colocated testing, multi-target boundaries, capability isolation, SMT proof scope, resource ownership, benchmarking, and release gates; embedded via `kuda style [--json] [section]` alongside `kuda idioms` and `kuda api style`. Fixed `KD7002` enforcement note in `docs/IDIOMATIC_KUDA.md`.
- **Go-Style Recursive & Multi-Package `kuda test` (`#552`)**: added `kudac/standalone/discovery.kd` supporting `kuda test ./...`, `./sub/...`, deduplicated `pkg1 pkg2 ...`, `--list`, `--json`, `--fn`, `--changed`, and `--require-tests`. Parent coordinator spawns a fresh child per package via `os.self_exe()`, enforces nested `kuda.toml` boundaries and `[workspace].members`, rejects directory/parent/source symlinks, uses a lexer-aware inline test scanner (supporting `uses` clauses), and fails closed on read/limit errors.
- **Strict-Lint Test Layout Rules (`#552`)**: added `KD7020` (`func main()` in `*_test.kd`) and `KD7021` (`verify` blocks in `*_test.kd`, skipped by directory `kuda verify`).
- **Zero-Argument Lambdas (`#552`)**: added `|| expr` and `|| { ... }` to `grammar/kuda.rules` (`rules=769 states=1433 conflicts=0`), wired through native, closure, MIR fallback, formatter, and browser ESM (`() => ...`), preserving binary `||` precedence and tuple capture metadata (`KD3302`).
- **Native Runtime Builtins (`#552`)**: added `net.local_addr` (`/net/tcp:stat`, `getsockname`), `fs.remove_all` (`/fs:rw`, iterative descriptor-relative no-follow traversal on Linux & macOS with parent component `openat` + `O_NOFOLLOW`, bounded stack, ARM64 `seal.kd` `newfstatat` coverage, missing-parent `ENOENT` no-op), and `os.arg` (`?str`, zero capabilities).
- **`kuda verify` Signed Integer Parameters & Guarded Arithmetic (`#552`)**: added `i8`/`i16`/`i32`/`i64`/`isize` support with 4-quadrant overflow-checked multiplication, signed Bellman-Ford ordering, real negative counterexample witnesses, independent signed/unsigned order subgraphs, sound `i64` unsuffixed literal defaults (clearing `lit` on bindings, helper params, and explicit casts), guarded/antecedent propagation with budget & depth limits, and fail-closed unreachable guard handling.
- **Browser/Wasm/Package Dogfood Fixes (`#548`)**: fixed compact-mode `browser.New` parens, repeated `_` wildcards, `browser.Null()`/`Object()`/`Set()`, atomic `create_new`+`rename` `PaperMode` publish, `--target=wasm32 -o` all 6 permutations, `scan_package` queue `256 -> 2048` (eliminating `KD5012` on large packages like `shimu`), and distinct native `CapGpuCtl` (`1<<33`) + `PKG_CAP_GPU_RW`.
- **Zero-Fallback MIR Math, Hardened `@constant_time` Aliases & Post-Emit Audit (`#540`)**: lowered `math.hypot` in MIR (zero remaining `math` fallbacks to the direct backend), closed 5 local mutable-memory alias holes in `kudac/standalone/constant_time.kd` (`&mut v`, `&mut buf[0]`, `&mut s.x`, slice aliases, and parenthesized deref writes `(*q).x`), and added `mirAuditEmit` checking monotonic `pc` and reachable block bounds after every MIR function.
- **WebAssembly `simd128` Vector Lowering (`#539`)**: added conservative `0xfd` `simd128` lowering in `kudac/emit_wasm32.kd` for elementwise `[M]f32` loops (`+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, in-place variants, and scalar tails for non-multiple-of-4 lengths), plus `scripts/test_kudac_wasm_simd.kd` executing in Node.js with zero host imports.
- **Line-Preserving Comment/Whitespace Build Cache (`#538`)**: added zero-alloc `cachePutNormalizedKuda` (`kudac/standalone/cache.kd`, bumping `CacheDomain` to `v3` and `CachePkgCheckDomain` to `v2`) so comment and horizontal-whitespace edits in `.kd` files hit the cache while preserving every `\n` for exact line numbers.
- **AMD64 Record Base Sharing, `vinsertps` Column Store Merge & AVX2 Memory Folding (`#528`)**: on amd64 at `-O2`, indexed record fields can reuse one base register with offsets encoded in each memory operand; AVX2 builds combine a 16-byte copy and an adjacent `f32` lane update into a single `vinsertps` + store, and fold single-use right operands directly into memory operands for eight-lane floating-point arithmetic.
- **MIR Math Builtin Coverage (`#536`)**: lowered `math.sin`, `math.cos`, `math.tan`, `math.exp`, `math.atan2`, `math.asin`, `math.acos`, and bit-exact SSA `math.copysign` directly in MIR (matching direct-backend evaluation order and mixed `f32`/`f64` rules; only `math.hypot` remains as a `math` fallback).
- **Zero-Import `std.sci` on `--target=wasm32` (`#535`)**: added `std.sci` to `wasmLibrary` so zero-import Wasm modules can link `Interval64`/`Interval32`, `View2DF64`/`View2DF32`/`View3DF64`, `GradTape64`, `Dual64`, `DotF64`, `HypotF64`, and TurboQuant; also added value-producing `if`/`else` expressions and linked errno `-> !T` lowering in `kudac/lower.kd`.
- **ARM64 NEON Full SIMD Parity (`#534`)**: added an AArch64 ABI-safe planner (`v3..v7, v16..v23`, protecting callee-saved `v8..v15`), NEON `f64` (`.2d`) and `i32`/`u32` (`.4s`, including native `mul.4s`) packed loops, dynamic strip-mined `0..n` loops with scalar epilogues, and cleared all remaining `slowOnArm` guards in `scripts/test_kudac_vector.kd`.
- **MIR Packed `f64`/`i32`/`u32` Lanes & Dynamic Strip-Mined `0..n` Loops on amd64 (`#531`)**: extended amd64 MIR auto-vectorization to `f64` (`0..2`/`0..4`), `i32`/`u32` (`0..4`/`0..8`, with `vpmulld` guarded to AVX2), dynamic strip-mined `for i in 0..n` loops with `mirStripDisjoint` aliasing proofs and scalar epilogues, and hoisted loop-invariant `MAddr` address calculations.
- **ARM64 NEON Packed `f32` Loops & `st4` Transpose (`#530`)**: added `mirArmPackedLoop` for 4- and 8-lane `f32` loops (two 4-lane NEON halves for `0..8`) with `fcmgt`+`bsl` tie/NaN-preserving ordered min/max, hardware `st4 {v0.4s..v3.4s}` stores for contiguous 4-field records (`stride == 16`), and `trn1.4s`/`trn2.4s`/`zip1.2d`/`zip2.2d` 4x4 tile transposes with `str q` stores for wider strided records.
- **`std.sci` Outward-Rounded Intervals, Strided Views & Reverse-Mode AD Tape (`#529`)**: added [`stdlib/sci_interval.kd`](stdlib/sci_interval.kd) with bit-exact `NextUp`/`NextDown`, EFT `TwoSum64`/`TwoProd64`, directed-rounding arithmetic, `Interval64`/`Interval32`, checked zero-alloc `View2DF64`/`View2DF32`/`View3DF64` + `View2DMatMul`, and fixed-capacity `GradTape64` (`TapeCap = 1024`), plus `scripts/test_sci_intervals.kd`.
- **Verification Hardening & Fallback Provenance (`#527`)**: recorded per-function `mir_fallback` provenance (control-character-sanitized) and `ct_scope` (`arch=<arch>,checks=no_var_div+no_secret_branch+no_secret_index+no_indirect_call`) in `--facts`, hardened `checkFactsFile` (`verify-receipt --require-facts`) with `/proc/self/fd/<fd>` `(dev, ino)` verification and an explicit 16 MiB stderr diagnostic, and added partial-state rollback in `examples/lrat/check.kd` (`insert`) and `examples/lrat/main.kd` (`readClause`).
- On amd64, `-O2` can transpose independent streams of four or eight `f32` values into consecutive record fields. AVX2 builds can write eight fields at a time and align global arrays whose size is a multiple of 32 bytes to a 32-byte boundary.
- On amd64, `-O2` can pack loops of four or eight independent `f32` iterations, including division, square root and ordered minimum and maximum selections. Eight iterations use one AVX2 vector on supported `--cpu=native` builds or two SSE2 vectors on generic builds. Use `--simd=scalar` to compare results. The `vectors` field in `--facts` reports how many loops use vector instructions in each function.
- Linux builds with `--seal --facts` bind the facts file to the executable. Use [`kuda verify-receipt --require-facts`](kudac/standalone/README.md#sign-and-verify-a-sealed-program) to reject missing or mismatched reports.
- The [LRAT example](examples/lrat/README.md) checks text and binary proof streams and shows how to replay an accepted or rejected submission.

### Changed

- **Scene Benchmark Operand Reorder for SIMD Lowering (`#533`)**: reordered multiplies in `bench/scene3d/frame/kernels/cull.kd` and `skin.kd` to place vector components first for AVX2 right-operand memory folding, and read camera depth before copying `materials[mat].params` in `draw.kd` so AVX2 builds emit a single `vinsertps` + store.
- **Scene Benchmark `u16` Radix Histograms & SIMD Uniform Column Copies (`#526`)**: shrank the three draw-sort histograms in `bench/scene3d` to 16-bit counters, stored material parameters as a 4-float vector for 16-byte SIMD uniform column copies, and initialized fixed command uniform offsets upfront.
- **Scene Benchmark Material-Run Draw Packing & Bit-Shift Depth Binning (`#525`)**: computed 1/64-unit depth bins in `bench/scene3d/frame/kernels/draw.kd` by shifting `f32` significand bits instead of multiplying and casting, and packed uniforms and commands once per nonempty material run.
- On amd64, casts from `f32` and `f64` to `u8`, `u16` and `u32` now use a shorter, branch-free sequence. They still saturate at the limits and convert NaN to zero.
- The [scene benchmark](bench/scene3d/RESULTS.md) builds native and WebAssembly kernels from the same Kuda source. The native runs check two complete frames against the former C implementation. WebAssembly now accepts up to 16 MiB of global storage.
- Removed the remaining C sources, headers and assembly. The [parser corpus](corpus/README.md) links to the archived C samples. The repository check rejects new files in these languages.

### Fixed

- **ARM64 NEON `mirPackedBody` Signature & Vector Test Guards (`#532`)**: updated `mirArmPackedLoop` (`kudac/standalone/mir_simd_arm64.kd`) to pass `&mut bodyPlan` and restrict to `bodyPlan.elemTy == F32`, and cleared stale `slowOnArm` guards in `scripts/test_kudac_vector.kd`.

## [0.23.0] - 2026-12-30

### Added

- **Deep CGI `std.render` Engine & Single-File `--target=wasm32` Stdlib Linking (`#511`)**: added `envmap`, `volume_transport`, `guiding`, `gpu_scene`, and `pipeline` CGI subsystems, Naga 29.0.3 WGSL validation, 6-part OpenEXR 2.0+ export, and zero-import linking of `std.text` and pure `std.json` writer/scanner helpers on `--target=wasm32`.
- **`--target=wasm32` Selective Imports & `!T` Error-Union Lowering (`#515`)**: added `WasmLinkBindSelect`/`lw_select` selective imports (including `as` aliases, constant-only selective imports, local `const` shadowing, and aliased error enum paths in `fail`/`match` while keeping fail-fast rejection of host-capability packages), enabled full `T ! E` and `void ! E` error-union lowering on `--target=wasm32` (including `std.json.ReadU64`, explicit local `! E` annotations, `IR_STMT_TRAP`, and `u64` overflow checks across `lw_result_size` and `emit_wasm32.kd` frame sizing).

### Fixed

- Added `gpu.dispatch_spirv` fallback stub in `kudac/standalone/runtime/system.kd` so `stdlib/render` checks cleanly (`515 declarations`) while `/gpu:rw`/`/gpu:ctl` continues to link `linux_vulkan.kd` (`#515`).
- Updated `kudac` release bump & docs (`#510`).

## [0.22.0] - 2026-12-30

### Added

- **Wave 2 FTLC + Native MIR Overdrive (`#504`)**: signed magic division (`i64`/`i32` constant divisors → branchless multiply/shift), `AVX2`+`FMA` / `SSE2` / `NEON` dot-product & elementwise vector lowering (`.vec1..17`), direct self-TCO accumulator loops (`frame_bytes: 0`), `gtsv3raw` parser-table cache, and PGO-in-MIR register/code ordering.
- **Compiler Polish, Lint & Hardened Idioms (`#507`)**:
  - Flattened `lw_match` (`kudac/lower.kd`) to sequential `if !matched` dispatch with constant nesting depth `<= 2` regardless of arm count (preserving guards and enclosing-loop `break`/`continue`), covered by `wideMatch24` (`scripts/test_kudac_patterns.kd`).
  - Added `--strict` `KD7019` flagging redundant `var x: T = 0` / `= 0.0` / `= false` on explicit scalar types (allows untyped `var x = 0`).
  - Hardened `docs/IDIOMATIC_KUDA.md` (selective imports/aliases, flat rich `match`, explicit `*p` deref, `@constant_time` discipline, zero-alloc/MIR perf idioms, `KD7015`–`KD7019`), `docs/SELF_HOSTING.md` (`v0.21.0+` minimum seed), and `kudac/mcp.kd`.
- **Tier 2 Compile Speed & Capacity Hardening (`#508`)**:
  - Doubled core demand-paged `.bss` tables (`image`/`library` `16 → 32 MiB`, `linkAt`/`linkTo` `65k → 131k`, `tokens`/`tokenSym` `2M → 4M`, `SymCap` `512k → 1M`, `SymSlots` `1M → 2M`, `storage` `12 → 24 MiB`, `spellings` `2 → 4 MiB`, `declarationSlots`/`FunctionSlots` `32k → 65k` with `u32` `instHead`/`instNext`, `UnitLimit` `512 → 1,024`, `NativePackageLimit` `5.5 → 11 MiB`) and added `tokenSym`/`symSlotID` to `adviseCompilerTables()` (`MADV_HUGEPAGE`).
  - Early whole-program cache hit before `checkInputs()` (`5.6×` faster warm rebuilds on `kudac/standalone`: `1,865 → 331 ms`, `--time` allowed in `cacheKnows()`), incremental `cacheBundleCheckHit` (`bundle`: `249 → 61 ms`), `cachePkgCheckHit` (`check`: `830 → 523 ms`), and `cacheSelfMix` compiler-hash reuse.

### Changed

- **Whole-Codebase Idiomatic Kuda Pass (`#506`)**: refactored 280 `.kd` files across `kudac/standalone/`, `kudac/`, `stdlib/`, `examples/`, and `site/` with zero behavioral changes — removed 4,109 redundant scalar zero-inits (`4,119 → 10`), converted 45 compound assignments (`54 → 9`), grew `guard` (`2,044 → 2,334`) and `match` (`867 → 939`), and extracted shared `Cmp*`/`Sum*`/`Dot*`/`Vec*` constants and 13 helpers in `mir_loops.kd` + MIR backends.

### Fixed

- Eliminated `kuda lint` overflows on large compiler files (`kudac/borrow.kd`, `kudac/sema.kd`) by raising `LINT_MAX_GPU_FNS` (`256 → 2,048`), `LINT_MAX_FINDINGS` (`1,024 → 4,096`), `LINT_MAX_STK` (`2,048 → 8,192`), `LINT_MAX_POLL_STK` (`512 → 2,048`), `LINT_MAX_OLD` (`512 → 2,048`), and `LINT_MAX_IMPL` (`256 → 1,024`) (`#507`).
- Skipped same-package `test`-block `KD7018` warnings (`kuda lint stdlib`: `files=162 failed=0`) and cleaned remaining `KD7010` unused locals across `kudac/`, `stdlib/`, and `examples/` (`#507`).
- Fixed missing `/io/stdout:wo` declarations in `scripts/test_kudac_studio_render.kd` (`#504`).

### Breaking

- A native function with a `uses` row must declare the runtime operations in its body. For example, add `/env:ro` to a function that calls `os.env`, even when `main` already lists it. Separate `/fs:ro` and `/fs:wo` entries do not cover an operation that requires `/fs:rw`.

### Added

- Native builds support [CPU selection, optional floating-point reductions and one-command profile training](docs/NATIVE.md#choose-a-cpu-and-measure-a-build). The optimizer can turn simple tail recursion into a loop and use measured loop counts to assign registers.

- Selective imports accept aliases and quoted paths. A trait bound can take type arguments. `match` accepts negative numbers, nested enum fields and empty variant braces. See the [language reference](docs/SPEC.md).

- `std.tls`: added RFC 7301 ALPN negotiation (`OfferAlpn`, `NegotiatedAlpn`) (`#502`). `OfferAlpn` accepts comma-separated printable ASCII protocol names (up to 32 bytes each, 64 bytes total) only when the connection is in `Phase.Idle`, `Phase.Closed`, or `Phase.Failed`. The server selects the first protocol in its own offer present in the client's list, sends fatal alert `120` (`no_application_protocol`) encrypted under handshake keys and returns `TlsErr.Alert(120)` when both sides offer ALPN with no overlap, and preserves configured offers across server and mTLS handshakes via `clearKeepAlpn` (and `saveAlpnOffer`/`restoreAlpnOffer` in client starts).

- Native programs can use signed `par for` ranges, nested `par`, channel selection with `alt`, computed arena and channel sizes, and fused iterator pipelines. [The language reference](docs/SPEC.md) describes the checks and runtime limits.

- Native packages support selective imports, generic traits, record and enum initializers, and optional propagation. `kuda test --list` includes `unit` and `bench` blocks. A `bench` block runs once without timing.

- Native capability masks limit the operations available inside `rfork(CAP_…)` blocks. Linux programs can run a block or function in a child process with `CAP_ISOLATE` or `os.isolate`. See the [language reference](docs/SPEC.md#capability-scopes).
- Linux builds support `--seal=strict` and optional signed receipts. Use [`kuda verify-receipt`](kudac/standalone/README.md#sign-and-verify-a-sealed-program) with a trusted public key to check a release.

- Run `kuda miri` to interpret a program and `kuda sim` to compare repeated executions on Linux. The standalone compiler also provides `acid`, `fix`, `mod`, `pprof top`, `explain --caps` and `verify-receipt`. See the [tooling guide](docs/TOOLING_AND_ENTERPRISE.md#inspect-a-program).

### Fixed

- Rebuilding the compiler after an equal-length edit to the grammar now regenerates the parser table. The slim bootstrap includes the dependencies needed by the module tools.

- A source limit error identifies the file that exceeds the limit, including in `check --json`.

- `@constant_time` now audits callees of single `return g(x)` tail-call wrappers and inlined callees across `check`, `build`, `verify`, and `facts --json` (`#502`; `scripts/test_kudac_constant_time.kd` 59/59).
- Unary and binary arithmetic, ordering, bitwise, and logical operators on `&T`, `&mut T`, and `chan<T>` are rejected with `KD2015` (dereference references explicitly with `*p`), while allowing `==`/`!=` between matching reference or channel types and `??`, and preserving array lengths and inferred locals in reference equality (`#502`).
- `std.plan9`: `ExportDirHandleFrame` refuses symbolic links with `P9_ELOOP` (`40`) on `root_dir` leaf and every relative path component, and filters symbolic links out of `TREADDIR` responses (`#502`).
- `--tape`: adds the `nanosleep` (syscall `35`) recording rule in `kudac/standalone/tape.kd`, restores the 16-byte `rem` timespec on `EINTR` (`-4`) in `kudac/standalone/runtime/tape.kd`, and simulates `nanosleep` against `simClockNs` on replay (`#502`).
- Two-stage slim bootstrap for older seeds (`#502`): added `kudac/standalone/bootstrap.libs` (122 entries, `4,769,542` bytes / `4.55 MiB` framed at `c83d12eb`, `3.45 MiB` headroom under `v0.20.0`'s `8 MiB` bundle cap; `native.libs` is 284 entries, `8,523,541` bytes / `8.13 MiB`) with automatic stage-0 fallback in `build.kd` when a seed cannot load `native.libs` directly.

- Float patterns now compare both signs of zero equally in direct and optimized builds. The compiler rejects out-of-range integer patterns before conversion on native, WebAssembly and Go package targets. Aliases keep deprecation warnings attached to the imported function.

- The site uses the grammar bundled with `kuda highlight`. The retired `grammar/kuda.bin` file is no longer distributed. Use `kuda grammar grammar/kuda.rules out.raw` to generate a native parser table.

- `kuda verify` now distinguishes a float divisor that might be zero from one known to be zero at the division. It still reports `div_non_zero COUNTEREXAMPLE` for zero literals and branches such as `if d == 0.0 { return 1.0 / d }`. Integer checks are unchanged. A divisor with an unknown type reports `UNPROVEN` and exits with status 1.

- `kuda explain-error` knows `KD2603`, `KD2604` and `KD2605` (`@derive`) and `KD5015` (`kuda audit`: a version that is neither a tag nor a commit). The compiler printed these four codes, and `explain-error` answered `unknown diagnostic code`. The advice for `KD1000` named a Go test of the retired compiler; it now says to install the compiler again.
- `kuda fmt --check` names the file and the first line that differs, as `main.kd:12: the format differs from the output of kuda fmt, first on this line`, on the error stream. It printed nothing and only exited with status 1, for `.kd` and `.kdm` files, so the place had to be found with a `diff` against the output of `kuda fmt`. The exit status is unchanged.

## [0.21.0] - 2026-12-30

### Added

- **FTLC MIR overdrive & runtime primitives (`#497`, `#500`):** `--time`, `--diff-opt`, hugepages, `--facts`, magic div/mod, InstCombine, cold outlining, `proc.cell_seccomp` + `proc.cell_overlay`, and anonymous mmap builtins `mem.map_rw` / `mem.unmap`.
- **16 MiB bundled source capacity & 2M token limit:** raised compiler `library` bundle buffer to 16 MiB (`packages.kd`), token limit to 2,097,152, and source size limit to 12,582,912 bytes; promoted `x.*` stdlib packages (`#484`).
- **RFC 9110 HTTP status texts (`#490`):** added reason phrases for `202 Accepted`, `307 Temporary Redirect`, `402 Payment Required`, `422 Unprocessable Content`, `426 Upgrade Required`, `502 Bad Gateway`, and `504 Gateway Timeout` in `std.http`.
- **Selena & Studio stacks (`#470`, `#474`, `#487`):** `--target=webgpu`, `?embed` / `?embed&transparent`, Parallax streaming scene, RGBA transparency preservation through post shaders, and the unified Kuda documentation site.
- **Factotum, Vault, PQ mTLS & `std.mesh`:** first-class `/factotum` capability (`std.factotum` with Shamir GF(256), ChaCha20-Poly1305 AEAD, 4-version Transit rotation, scoped leases, keyless P-256 signing), RFC 8446 TLS 1.3 server + mutual TLS (`X25519MLKEM768` hybrid PQ, `PeerCommonName`, `PeerIssuerCommonName`, `PeerCertSha256`, `PeerCertNotAfter`), `std.ec` constant-time deterministic P-256 signing, `std.x509` CA/leaf builders, and `std.mesh` zero-trust PQ UDP mesh.
- **`kuda lock` test tracking:** `[package.tests]` SHA-256 table, 8,192-file / 1 MiB lock limits, empty root `commit = ""`, and `.eusocia` directory ignore.

### Fixed

- ASI member edge-case handling (`#492`), `emit_gopkg_mir_amd64` antecedent/div implications (`#491`), TLS missing-leaf race (`#488`), constant-time validation after uninitialized `var`/`let` (`#486`), seccomp arm64 syscall map for `--facts`/`--seal` (`#497`), `kuda lsp`/`kuda mcp` version reporting, and `kuda targets`/`kuda help build` accuracy.

### Previous Unreleased Notes (Included in 0.21.0)

### Added

- Selena post shaders can return explicit color outputs through `Fragment`. This lets a tone-mapping pass preserve alpha at the silhouette.

- Use [`?embed&transparent`](docs/SELENA_GRAPHS.md#embed-a-graph-in-a-page) on a Selena WebGPU graph to composite its premultiplied output over another scene or the page.

- Open a compiled Selena WebGPU page [with `?embed`](docs/SELENA_GRAPHS.md#embed-a-graph-in-a-page) to control playback, reset the camera and sample a lens exposure from a Kuda browser module. The graph pauses work outside the viewport. A motion kernel can export `Control` to edit its own uniforms without reloading the graph.
- The [Kuda site](site/README.md) now builds the specification, EBNF summary, parser rules and idioms guide from the same sources as the compiler documentation. Open `/docs` for walkthroughs or search `/api` for library declarations.

- The native kits include the Parallax streaming scene and the local geometry server. The WebGPU checker exercises full-heap replacement, cancellation and recovery. The player now releases the response reader when delivery fails or the camera cancels a request.
- `std.tls`: added `PeerIssuerCommonName` (cleared on `Clear`) and `std.x509`: added `IssuerCN` (factored with `SubjectCN` via `extractCN`) exposing the verified leaf client certificate's issuer CN on mutual-TLS server connections for confused-deputy-proof multi-CA RBAC across federated clusters.
- `std.tls`: added `PeerCertSha256` and `PeerCertNotAfter` (cleared on `Clear`) exposing the verified leaf client certificate's SHA-256 DER digest and `notAfter` Unix timestamp on mutual-TLS server connections for exact certificate revocation (CRL) checks.
- `std.x509`: added `OID_CLIENT` (`id-kp-clientAuth`), `SubjectCN`, `VerifyClient`, and keyless-capable Cluster CA leaf builders (`BuildLeafTbsP256`, `AssembleSignedCertP256`, `SignLeafCertP256`).
- `std.tls`: added full RFC 8446 mutual TLS 1.3 (client & server, local & keyless Factotum P-256 signing, hybrid PQ `X25519MLKEM768`) with `ConnectMtls`, `ConnectHybridMtls`, `ConnectMtlsBegin`, `ConnectMtlsComplete`, `ServerStartHandshakeMtls`, `ServerTakeClientFlight`, `AcceptMtls`, `AcceptMtlsBegin`, `AcceptMtlsComplete`, `PeerCommonName`, and `IsMutualTls`.
- `std.ec`: added `PublicKey`, RFC 6979 deterministic P-256 signing `SignDeterministic`, and canonical ASN.1 DER encoder `EncodeDerSig`.
  - For P-256, no branch, index, loop count or division in `SignDeterministic` and `PublicKey` depends on the private key or on the nonce. `SignDeterministic` carries `@constant_time`, and so does every function of `std.ec` that it calls. `PublicKey` carries it too. `PublicKey` refuses P-384, because the library has no P-384 code whose time is independent of the key.
  - `scripts/test_std_ec.kd` has the P-256 vectors of RFC 6979 with SHA-256, a hash whose first candidate for the nonce is refused, edge keys, and 256 random pairs. `scripts/test_kudac_constant_time.kd` checks the functions on three platforms.
- `std.x509`: added `MakeSelfSignedP256` (X.509 v3 DER certificate with CN + SAN `dNSName`, critical `BasicConstraints CA:TRUE`, and critical `KeyUsage digitalSignature|keyCertSign`) and 64-char-wrapped `DerToPem`.
- `std.factotum`: added keyless P-256 signing (`KEY_P256 = 4`, `VaultSignP256`, 9P path `/sign-p256/<name>` checked under `PolicyScope.AllowSign`, and `ClientSignP256`).
- `std.tls`: added RFC 8446 TLS 1.3 *server* mode with hybrid post-quantum `X25519MLKEM768` (`0x11EC`) and classical `X25519` (`0x001D`) fallback (`ServerStartHandshake`, `ServerFinishHandshake`, `ServerTakeClientFinished`, `Accept`, `AcceptBegin`, `AcceptComplete`), decoupled from `std.factotum` for keyless remote signing handshakes.
- `std.mesh`: new post-quantum zero-trust UDP mesh module (`X25519 + ML-KEM-768 + ML-DSA-65 + ChaCha20-Poly1305`) with `Identity`, `GenerateIdentity`, `IdentityFingerprint`, 64-packet sliding `ReplayWindow` (`ReplayInit`, `ReplayCheck`, `ReplayAccept`), `Handshake`, `Session`, `BuildHandshakeInit`, `RespondHandshake`, `CompleteHandshake`, `WipeHandshake`, `CloseSession`, `SealPacket`, `OpenPacket`, and `UdpBind`/`UdpSendPacket`/`UdpRecvPacket`. Nobody outside this project has reviewed it.
  - The first packet names the responder, and another node refuses it. Both signatures and the two session keys depend on the ML-DSA-65 keys of both nodes, so a peer cannot pass the packet of another node on as its own.
  - The library draws the ephemeral secrets, completes a handshake once and wipes them then. A handshake packet that arrives twice, or a wrong one, does not change a session that is in use (error 114). A send counter does not wrap.
  - The session of the responder is `Pending` until it opens the first packet of the initiator. Until then it cannot send.
  - `scripts/verify_mesh.kd` proves the rules that decide whether a packet number is fresh, whether a session takes keys, and whether it may send. The movement of the replay bitmap is tested against a model in `scripts/test_std_mesh.kd`, not proved.
- `std.factotum` Vault primitives: Shamir Secret Sharing over GF(256) (`0x11b` polynomial: `ShamirSplit`, `ShamirSplitRand`, `ShamirCombine`, `ShareToHex`, `ShareFromHex`), ChaCha20-Poly1305 MEK wrapping and encrypted-at-rest secret storage (`WrapKey`, `UnwrapKey`, `EncryptSecretAtRest`, `DecryptSecretAtRest`), 4-version Transit encryption, rotation, and rewrap (`VaultPutVersion`, `VaultRotate`, `VaultLatestVersion`, `VaultTransitEncrypt`, `VaultTransitDecrypt`, `VaultTransitRewrap`), and scoped lease/TTL policy filtering (`PolicyScope`, `PolicyInit`, `PolicyAllowName`, `PolicyAllows`, `HandleFrameScoped`).
- `kuda.toml` capability ceiling and lockfile support for `/factotum:ro`, `/factotum:rw`, and `/factotum:ctl` (`PKG_CAP_FACTOTUM_*` in `kudac/pkg.kd` and `kudac/standalone/lock.kd`), fixing `KD4202` rejections when declaring `allow = ["/factotum:ctl", ...]`.
- `std.plan9.P9_DOTL_CREAT` alias (`64`, matching `P9_DOTL_CREATE`).
- `kuda lock` also writes the SHA-256 of each `*_test.kd` file, in a table `[package.tests]` after `[package.sources]`. In a project with a `kuda.lock`, a `build`, `run` or `check` of a test program such as `tests/e2e_test.kd` works if the file matches the table, and stops with `KD5010` if it changed or is not listed. Before, it always stopped.
  - The table has the tests of the whole package, also those outside `src/`. A package without tests gets the same lock as before.
  - `kuda test` still reads the tests without the lock, and a changed test that a build does not name does not stop it. The capabilities of the tests are not in `uses` of the lock. A program that is built from one obeys `[capabilities]` in `kuda.toml`.
  - A lock without the table stays valid. v0.20.0 refuses a lock with the table: its `build`, `run`, `check` and `test` stop with `KD5010`.
  - The compiler reads up to 8,192 files from a lock and a lock of up to 1,048,576 bytes. The limits were 2,048 files and 262,144 bytes.

### Fixed

- `SignDeterministic` and `PublicKey` of `std.ec` leave no copy of the private key, of the nonce or of a value that gives one of them on the stack. Before, the inverse of the nonce stayed there after each signature, and with the signature and the hash it gives the private key. In a program built with `--direct` the key and the nonce stayed there too. Reading them took another fault, one that shows old stack memory.
  - Both functions now write zeros over the 8 KiB of stack below them before they return, so they need about 8.4 KB of stack. `SignDeterministic` needed 1,952 bytes in a default build. A program that limits the stack of a caller to less, for example with `@realtime(max_stack = 4KiB)`, stops with `KD8003`.
  - They do not clear the key in the memory of the caller, the registers of the processor or the stacks of other threads.
  - `scripts/test_std_ec.kd` reads the stack after a signature and after a public key, and looks for five secret values.
- `@constant_time` checks the statement that follows a `var` or `let` without a first value. The check skipped the first token of the next line, so `var x: u64` followed by `if secret != 0 { ... }` built without `KD4401`.
- Mutual TLS on the server side of `std.tls`:
  - A client that the server refuses can read why. `AcceptMtls` and `AcceptMtlsComplete` sent the alert under the handshake key, when the client already expected the application key, so every client reported a record that does not decrypt. For a certificate of an unknown authority, `openssl s_client` now reports `tlsv1 alert unknown ca`, and the `Read` of a Kuda client gives `TlsErr.Alert(48)`. A client that writes before it reads can still miss the alert when the server closes the socket at once; `docs/PACKAGES_AND_STDLIB.md` says how a server avoids that.
  - `AcceptMtlsComplete` after `AcceptBegin` fails with `TlsErr.Unexpected`. It returned success for a client that nobody had asked for a certificate. `ServerTakeClientFlight` refuses a handshake without a request too, and `ServerTakeClientFinished` one with a request.
  - An accept or a connect that fails leaves no trace of the last peer in the `Conn`. Before, a new client that closed at once left the old connection there: `IsMutualTls` was `true` and `PeerCommonName` gave the name of the last client.
  - If the client ends the handshake with an alert, the server returns `TlsErr.Alert(code)`. It was `TlsErr.Record` or `TlsErr.Unexpected`.
- `std.tls`: `ConnectMtls` and the other functions with a client certificate fail with `TlsErr.Scheme` if the server does not take ECDSA with P-256 and SHA-256, the one scheme that the client can sign with. Before, they sent the certificate and a signature that the server had not asked for, and returned success.
- `std.x509`: `VerifyClient` fails with `CertErr.TooLong` if the common name of the client is longer than the buffer. It cut the name, so two clients could get the same one. Through `std.tls` the limit is 256 bytes, and the same limit holds for the issuer name that `PeerIssuerCommonName` returns, which was cut too.
- `std.x509`: `BuildLeafTbsP256` and `SignLeafCertP256` give certificates that differ in a date, a purpose, the issuer or the DNS name different serial numbers. Before, only the key and the subject counted, so a renewed certificate had the number of the old one, and revoking one revoked both.
- `scripts/test_std_tls_mtls.kd` and `scripts/test_std_tls_server.kd` take the dates of their certificates from the clock. The dates were fixed, and both suites would have failed from 1 January 2027 on.
- `kuda lock` now leaves `commit = ""` for the root package (`source = "root"`) so committing `kuda.lock` does not cause `KD5010` drift when root `HEAD` advances. Dependency git commits remain pinned as before. After the upgrade, run `kuda lock` once in a project that is in a Git repository: `kuda lock --verify` and `kuda audit` report `KD5010` for a lock that the earlier compiler wrote.
- `kuda lock` now ignores `.eusocia` directories (`lk_is_ignored_dir` in `kudac/standalone/lock.kd`).
- A program can have 2,097,152 tokens and 12,582,912 bytes of source. The limits were 1,048,576 tokens and 6,291,456 bytes. The compiler's own source had reached 1,013,270 tokens for Linux and 1,041,617 for macOS, and 5,551,688 bytes: 6,955 more tokens would have stopped the macOS build of the compiler with `compiler capacity: more than 1048576 tokens`. The compiler now reserves 1,004 MB of address space at each start, 82 MB more. A check of a file with one function uses 18 MB instead of 16 MB, and a build of the compiler itself 223 MB as before.
  - A build that is refused for the size of its source names the limit before the file: `compiler capacity: more than 12582912 bytes of source in all packages`. `kuda check` did; `kuda build` printed only `source size limit`.
  - `scripts/test_kudac_capacity.kd` builds and runs a program above each former limit, and expects the refusal above each new one.
- `kuda targets` and `kuda help build` say what each platform has today. `kuda targets` said that Linux/arm64 has no `--seal`, which it has, and it did not name `--pprof` and `--io=uring`, which only Linux/amd64 has. `kuda help build` named three of the six platforms; it points to `kuda targets` now.
- `kuda lsp` and `kuda mcp` report the version of `kuda version` in their greeting. They said `0.9.0-dev`. `scripts/test_kudac_tools.kd` compares the four places, so a release cannot miss one again.
- `scripts/run_suites.kd` and the release package run 23 more test scripts, 72 suites in all. No list named them, so nothing ran them, and three had gone wrong unseen:
  - `scripts/test_kudac_wasm_methods.kd` called the functions of a WebAssembly module by their Kuda names. It failed since `@export("name")` gives the name in the module.
  - `scripts/test_kudac_gopkg.kd` and `scripts/test_kudac_wasm_lift.kd` held the path of a compiler on one machine as their default. The default is `./bin/kuda`, and both print `SKIP` if there is no `go` on `PATH`.
  - One case of `scripts/test_kudac_tape.kd` expected two lines of four tasks next to each other. On a busy machine another line comes between them, and the case failed.
- `scripts/selfhost_native.kd` now isolates `diagnostic()` test fixtures under `<output>/diag` and unlinks each fixture after checking so sibling files sharing a package name cannot interfere during `kuda verify`.

- First-class `/factotum` capability (`SEMA_USE_FACTOTUM`, path bit `2048u64`, `Allowed.factotum` in `cell-run`, `SealInfo.Factotum` in `std.plan9.VerifyElfSeal`), `AF_UNIX`-only runtime bridge (`factotum.dial_unix`/`read`/`write`/`close` on Linux amd64/arm64, macOS arm64 libSystem, and Windows stubs), and the new `std.factotum` stdlib module (`Vault` with HMAC-SHA256, ChaCha20-Poly1305 AEAD, metadata-only JSON, byte-zeroing wipe, and secret scrubbing; pure 9P2000.L `HandleFrame` server and `ServeConn`; and zero-ambient-secret `ClientDialUnix` client requiring only `/factotum:ctl, /clock:ro` with zero `/net`, `/env`, or `/fs`).
- `std.plan9` now also exports `Tstatfs`/`Rstatfs` (`8`/`9`), `Tlcreate`/`Rlcreate` (`14`/`15`), `Tmkdir`/`Rmkdir` (`72`/`73`), `Tunlinkat`/`Runlinkat` (`76`/`77`) wire codecs and the reusable zero-GC `ExportDir` host-directory 9P2000.L handler (`ExportDirState`, `ExportDirInit`, `ExportDirHandleFrame`) with strict path-traversal rejection and read-only gating.
- `std.plan9` now provides the complete 9P2000.L message/flag/errno constant set, a pure zero-allocation wire codec (`VersionMsg`, `AttachReq`, `WalkReq`/`WalkResp`, `LopenReq`/`RlopenResp`, `GetattrReq`/`Attr` with exact 153-byte `v9fs`-compatible payload, `ReadReq`/`Rread`, `WriteReq`/`Rwrite`, `ReaddirReq`/`Rreaddir` with `AppendDirent`/`ReadDirent`, `Tclunk`/`Rclunk`, `Tflush`/`Rflush`, `Rlerror`), a 64-slot fixed-slab `FidTable`, a fail-closed ELF64 `.kuda.seal` verifier (`VerifyElfSeal`) matching `kudac/standalone/cell.kd`, and a thin TCP/`AF_UNIX` framing transport and client (`ReadFrame`, `WriteFrame`, `ClientDial`, `ClientHandshake`, `ClientWalk`, `ClientOpen`, `ClientGetattr`, `ClientRead`, `ClientWrite`, `ClientReaddir`, `ClientClunk`, `ClientReadFile`, `ClientWriteFile`). All previous exports remain compatible.

- `rfork(1) { ... }` and `bind(from, to)` build for Linux. A program that the block starts with `proc.run`, `proc.spawn`, `proc.start` or `proc.start_pipes` sees the folder or file `from` at the path `to`, and so does everything that it starts. No other program sees the change. See "Start a program in a private namespace" in `kudac/standalone/README.md`.
  - `bind(from, to, plan9.MOUNT_READONLY)` makes the binding read only. `std.plan9` has the new name `RFNAMEG` for the flag 1 of `rfork`.
  - `main` needs the new capability `/proc/ns:ctl`. `/proc:ctl` grants it too.
  - If the kernel refuses, the call that starts the program fails. The program never runs without its bindings.
  - The compiler refuses an `fs` call with a path in the block, `rfork` in a program with `par`, `chan` or `alt`, in `@realtime` code, with `--tape`, with `--seal` when it sets rules for files, and for every platform but Linux.
- `scripts/run_suites.kd` runs the test suites of the compiler at the same time, each with a private `/tmp`: `kuda run scripts/run_suites.kd -- <compiler> [--jobs=N] [--out=<folder>] [suite ...]`. `scripts/package_selfhost_native.kd` runs the suites with it.
- New suite `scripts/test_kudac_namespace.kd`.

- `scripts/ptx_rows.kd` prints shaders for Apple GPUs in Metal Shading Language. The new module `metal-glimmer` holds the kernels of the Glimmer model: paired normalization, packed projections, attention over a ring or over pages, matrix tiles, attention for a prompt, cache writes and the choice of the next token. The attention of the `metal-decoder` module now guards against scores of negative infinity. See [the native reference](docs/NATIVE.md#shaders-for-apple-gpus).

- `kuda test`, `kuda verify` and `kuda explain` work on one file of a larger package. If the file uses a name from another file of its package, the command reads the package too and tests, verifies or shows only the file that you named. Before, such a file got `KD2002` or `KD2005` for each of these names. See "Name one file of a package" in `kudac/standalone/README.md`.
  - `kuda test shop/cart.kd` runs the tests of `cart.kd`. `--fn` and `--changed` work with it.
  - If a folder holds several files with `func main`, each of them is a program that can use the files without `main`.
  - The usage of `kuda explain` names a folder too. The command took one before and did not say so.
  - `kuda help test`, `kuda help verify` and `kuda help explain` say what a file and a folder mean.
  - `kuda check`, `build`, `run`, `facts` and `lint` still read a single file alone.
- A folder with files of more than one package gets a `KD5005` that names them: `this folder holds more than one package: app (app.kd), far (far.kd)`. `kuda check --json` lists them under `packages`. A file that uses a name from the other package gets the same list as a note.
- The browser target supports asynchronous functions and callbacks with `browser.Await`, `browser.TryAsync`, optional method calls with `browser.Invoke`, and block-scoped `defer` for cleanup on success and failure.

- Browser modules can embed text with `@embed_str`, export constants, iterate host collections, choose values with `if`, read optional properties and handle 32-bit flags. See [the browser reference](docs/WEB_AND_GFX3D.md).

- Browser programs can use literal constants, `guard` and inclusive or exclusive integer range loops. Callbacks keep their own iteration index.

- `--target=browser` supports local ES module imports, named function exports, libraries without `main`, and synchronous exception handling with `browser.Try` and `browser.Throw`.

- `kuda lock` tracks `.kdm` sources in dependencies. `kuda check --json` reports markup errors against the original file. Use `kuda md render -` and `kuda highlight --html -` for HTML on standard output.
- `kuda highlight` also takes a file, and the flags of the retired compiler: `kuda highlight [--html] [--lang kuda|kdm|toml|sh] <file|->`. `--grammar <file>` and `--query <file>` are accepted and not read, so the Kuda site and Shimu's `web/highlight`, which pass `--grammar`, get colours again. The input is 2,097,152 bytes at most, code of more than 65,536 bytes gets no colours, and each `&`, `<`, `>`, `"` and `'` of the code is escaped. `--lang` takes `kuda`, `toml`, `sh` and `kdm`; Kuda Markup is written without colours. `--json` is not back.
- `kuda verify` proves polynomial identities over checked unsigned sums and products, including join counts over partitioned inputs. The verifier still requires every intermediate value to fit.
- WebAssembly respects `@export("name")` on root functions and evaluates `??` defaults only for absent values. Previously a present value could produce the default too.
- `kuda build --target=wasm32` can call record methods, use guards and optional results, and link reachable byte and numeric helpers from `std.text`, `std.math` and `x.web`. Methods stay internal to the module.
- Programs for `windows/amd64` can use `par`, channels and `alt`, with the limits of Linux. `@budget(threads = N)` sets the number of threads, and without it there are four. A task that waits in `net` lets the other tasks run.
  - `clock.sleep_ms` in a program with tasks waits and lets the other tasks run. In a Windows program without tasks it still returns at once.
  - A Windows program that uses the network through a library, such as `x.web` or `std.https`, now builds. Before, the build stopped with `unsupported Linux system call on Windows`.
  - A program that has no tasks has the same bytes as before.
- Programs for `windows/amd64` can send binary messages over a secure WebSocket with `net.wss_dial`, `net.wss_send` and `net.wss_close`, and change the title of their window with `window.caption`. See "Send binary messages from a Windows window" in `kudac/standalone/README.md`.
  - `net.wss_dial` needs `/net:rw`, because it looks up the name of the host. A certificate that Windows refuses gives error 129, and so does a server without TLS.
  - There is no call to receive, and a dial can block for up to 13.5 s.
  - A program with `par`, `chan` or `alt` cannot use these four calls. The build says so with `KD2415`.
- `kuda lsp` answers `textDocument/definition`, `references`, `prepareRename`, `rename` and `completion` for `.kd` documents. It knows functions, methods, structs, enums, variants, fields, constants, package variables, parameters and locals, in all files of the package. See "Names" in `kudac/standalone/README.md`.
  - Where the server is not sure what a name means, it answers `null` or an empty list.
  - A rename changes every use in the package or nothing. The server checks the result before it answers. Otherwise it gives the error `-32602` with the reason, for example `the package already declares Sum`.
  - Definition also finds a declaration in an imported package of the same module, if its folder is on disk.
  - Completion lists at most 200 names, each with its type or signature. It works in a line that is not finished yet, such as `let a = point.`.
- `kuda mcp` takes up to 262,144 bytes of source per call. The limit was 49,152 bytes. A message and a reply can have 1,048,576 bytes.
- Selena samples area lights: `uniformDisk`, `uniformSphere` and `uniformCone` give a point or a direction with its density. A cone as narrow as the sun keeps its shape in 32-bit floats. See [sampling](docs/SELENA_SAMPLING.md) (`#379`).
- Selena shades metals from measured indices: `ggxConductorFresnel` takes the index of refraction and the extinction, and `ggxEnergyCompensation` gives back the light that `ggxBRDF` loses on a rough metal, for each view angle. See [GGX](docs/SELENA_GGX.md#correct-a-rough-metal) (`#380`).
- Selena has a pinhole camera and glass: `cameraRay`, `refractRay` and `fresnelDielectric`. `cameraRay` puts `uv = (0, 0)` at the top left, as `screen.uv` does. `refractRay` takes the same normal and index ratio for a ray that enters and a ray that leaves. See [ray frames](docs/SELENA_RAY_FRAMES.md#generate-camera-rays-and-dielectric-refraction) (`#384`).
- Selena lights a surface from its surroundings: `pbrEnvBRDFApprox` for the reflection and `pbrSkyIrradiance` for a sky of three colors. See [materials](docs/SELENA_PBR.md#light-a-surface-with-the-three-color-sky) (`#385`).
- Selena has the tone mapper Khronos PBR Neutral, `toneKhronosPBR`, and converts colors with `rgbToHsv` and `hsvToRgb`. See [color spaces](docs/SELENA_COLOR.md) (`#389`).
- `kuda build -o` keeps a copy of each program in a build cache, and the next build with the same input copies it. The program has the same bytes as without the cache. See [The build cache](kudac/standalone/README.md#the-build-cache).
  - The key covers the whole compiler, every argument except the output name, the platform, `kuda.toml`, `kuda.lock`, the variables that decide where imports come from, and the text of every source.
  - The copies are in `$KUDA_CACHE_DIR`, `$XDG_CACHE_HOME/kuda/build` or `$HOME/.cache/kuda/build`, at most 512 programs and 268,435,456 bytes. Delete the folder to clear it.
  - `--no-cache` builds without it, and `KUDA_NO_CACHE=1` does so for every build. A build that prints a `note:` line or writes a report never uses the cache.
- `kuda build --direct` generates code without the MIR optimizer, as `--mir=off` does.
- `std.selena.RenderGraphTexture` reads one surviving `rgba16float` attachment on Metal, optionally with GPU feedback. `UnpackRGBA16Float` converts the samples to RGB, BGR, RGBA or ABGR for OpenEXR and PNG output.
- The [Parallax example](docs/SELENA_GRAPHS.md#export-an-ungraded-frame) separates the underwater lighting from the display grade. On Apple Silicon it saves linear OpenEXR and 16-bit sRGB PNG frames with up to 16 shutter samples or 64 samples with `--lens`.
- [`std.selena.SampleLens` and `FocusedCameraRay`](docs/SELENA_FILM.md#focus-a-ray-and-a-raster-camera) let ray tracing and rasterization share a pupil sample and focus plane.
- [`kuda build --target=webgpu --accumulate PASS`](docs/SELENA_GRAPHS.md#focus-a-still-in-webgpu) lets a Kuda motion file sample a lens over a paused frame. WebGPU averages the samples in the existing HDR target and restarts after camera or geometry changes.
- [WebGPU stills](docs/SELENA_FILM.md#save-a-webgpu-still) can now save a linear HALF OpenEXR before grading. Add `--focus-depth TEXTURE` and a Kuda `FocusDistance` export to set focus by tapping the scene.
- [The Kuda site](site/README.md#build) serves the two Parallax players through Shimu and builds the classic scenes with Kuda's browser and WebAssembly targets. `std.http.BeginEmbeddedHTMLFile` opts a streamed HTML file into same-origin framing.
- A program that is built with `--pprof` also writes its profile to the file in `KUDA_CPUPROFILE` when you start it without `--cpuprofile=`. See [the profiling guide](docs/PROFILING.md).
- `kuda build --target=webgpu` writes one HTML page that runs a Selena pass graph with WebGPU. See [pass graphs](docs/SELENA_GRAPHS.md).
- `--seal` builds for Linux/arm64. A test checks the file. No test starts a sealed program on an Arm machine.
- A sealed program can be kept to folders. A row of `main` such as `/fs/srv/in:ro` or `/fs/srv/out:rw` names them, and so do the build flags `--seal-ro=<path>` and `--seal-rw=<path>`. See [Keep a program to some folders](kudac/standalone/README.md#keep-a-program-to-some-folders).
- `std.mldsa` signs with ML-DSA-65 and verifies the signature. Do not rely on it for secret keys: no command measures its timing.
- `x.mdpp` turns Markdown into HTML while the program runs, with formulas and footnotes: `mdpp.Render(src, out)`. `@mdpp` and `@mdpp_file` use it, so a page with formulas or footnotes builds.
- `std.env` reads an environment variable as text, a number or a `bool`, with a default. `std.uuid` makes random UUIDs (version 4), and reads and writes them.
- `kuda build --target=browser --compact` writes a shorter module, with short names and no line breaks. Exported names stay.
- `std.tls` and `std.https` offer the key exchange X25519MLKEM768 beside X25519, and the server chooses. v0.20.0 offered X25519 only.

### Changed

- **Promoted `x.*` modules into `std.*` and moved `x.netplay` out of repo.** **Breaking** for programs importing the old `x.*` names:
  - `x.web` -> `std.web`
  - `x.mdpp` -> `std.mdpp`
  - `x.media` -> `std.media`
  - `x.scene3d` -> `std.scene3d`
  - `x.font` + `x.textlayout` -> `std.textlayout` (plus full i18n/BiDi/Arabic shaping, grapheme/line breaking, paragraph presentation, vertical writing modes, and hit-testing/caret geometry)
  - `x.turboquant` -> folded into `std.sci`
  - `x.netplay` -> moved to `shimu.netplay`
  - `x/` is now strictly an experimental incubator (currently hosting `x.browser` for `--target=browser`).

- `kuda build` uses the intermediate form MIR by default for Linux and macOS. In v0.20.0 you had to pass `--mir`. `--direct` or `--mir=off` turns it off.
- A row of `main` for a folder, such as `/fs/data:ro`, covers file calls. v0.20.0 refused it with `KD4201`. The compiler does not compare the folder with the paths that the program opens: only `--seal` keeps the program to it.
- A sealed program may call `clock.sleep_ms`. In v0.20.0 the build stopped with `system call 35 has no name`.
- `x.slides` is gone: `import x.slides` stops with `KD5002`. **Breaking** for a program that imports it. Its timing and easing functions, from `Clamp01` to `BeatPulse`, are in `std.keyframes`, and `MixPcm16Clamped` is in `x.media`. `TransitionWeight`, the four `Kinetic` functions, `SynthAudioCueSample` and `FillAudioCueBuf` left this repository, and so did the program in `slides/`.
- `kuda verify` on one file with `@realtime` reads the package of the file and checks the machine code of its functions. Before, it printed `@realtime is not verified in one file of a package` and passed. A file that breaks the rule, or whose imports are not in the module cache, fails now. `kuda check` on one file still prints that note.
- `kuda verify --protocol` takes a file without `func main` and reads its package. Before, it stopped with `pass a package directory or a program with main`.
- `kuda build` is faster. The programs keep their bytes, except with `--pprof`, which has the new variable. These are medians on one Linux x86-64 machine with other work on it. The runs of the old and the new compiler took turns.

  | Build | Before | Now, without the cache | Now, copied from the cache |
  |---|---|---|---|
  | The compiler itself, 9 runs each | 2,884 ms | 1,304 ms | not cached |
  | `deltadbd`, a database server of 308,729 bytes, 10 runs each | 211 ms | 105 ms | 66 ms |
  | `examples/hello_cell.kd`, 40 runs each | 12.8 ms | 9.8 ms | 9.3 ms |

  The first build that fills the cache takes some milliseconds more: 107 ms for `deltadbd` and 11.9 ms for `hello_cell.kd`.
- A default build sends more functions through the intermediate form MIR. For the compiler's own source it is 5,226 of 5,289 functions (98.8 percent), and it was 97.4 percent. `kuda build --mir=count` prints the share of your program. Programs print the same as before. See "Compile through the intermediate form" in `kudac/standalone/README.md`.
  - `arena` blocks, `os.resources()` and most loops that fill or copy no longer keep a function out of MIR.
  - `xs[i] = ys[i] + zs[i]`, and the same with `-` and `*`, handles 16 bytes per step for `i32`, `u32`, `f32` and `f64`.
  - MIR computes an equal value once across branches, uses a shift or a mask for `/` and `%` of an unsigned number by a power of two, and leaves out a store that a later store covers.
  - A loop keeps the vector code that `--direct` gives it. If MIR has none for the loop, such as `if xs[i] != ys[i] { ... }`, the whole function is compiled as with `--direct`. "Which loops get vector code" in the same file lists both.
  - `--mir=print` leaves out the functions that fall back, and `--mir=check:FILE` reads everything that `--mir=print` writes.
  - `scripts/test_kudac_vector.kd` runs each case twice, with the default options and with `--direct`. The new suite `scripts/test_kudac_mir_opt.kd` tests the passes of MIR.
- `kuda merge` and `kuda merge-driver` print one line on standard error for each conflict. For a change that gives a function more permissions, the line names the function and what it gains: `kuda: demo::fn::Load gains /fs:rw, /net:ctl in theirs`. `--json` has them as `gained_by_ours` and `gained_by_theirs`. Before, such a merge ended with status 1 and no message. The statuses are 0, 1 for a conflict and 2 for an error. See "Merge by declaration" in `docs/TOOLING_AND_ENTERPRISE.md`.
- `kuda entity diff` names the entries of the `uses` row that a declaration gains, in the lines `capability_widened` and `added`, and with `--json` in the list `gained`.
- `kuda merge --check` checks the merged text together with the other files of its package. Before, it checked the file alone, so each file that uses a name of another one was refused with only `merged source failed check`. It prints the errors now.
- Hover in `kuda lsp` shows the name under the cursor: `next: Point` for a local or a parameter, `Point.x: i64` for a field, and for a declaration its signature and the comment above it. Before, it showed the signature of the function around the cursor for all of them. It still does that on a keyword, a literal and in a comment. On a name that the server does not know, such as `println`, hover is now empty.

### Fixed

- `kuda check kudac` passes again. It stopped at `kudac/wasm_lift.kd` with `checker capacity: more than 32 nested syntax levels`, because each arm of an `else if` chain is one level for the checker, and the chains of one function there, one inside another, need more than 32. The checker now follows 128 levels: an `else if` chain can have 124 arms, and `if` or `while` blocks can be 62 deep, one inside the other. Both limits were 32. Kuda Markup keeps its limit of 32 nested blocks.
- `kuda run build.kd -- build` and `-- install` work when `KUDA_BIN` is another version of the compiler, such as the newest release. They stopped with `compiler rebuild mismatch`. The task now compares the second and the third build in that case.
- `kuda lock` / `.kdm` markup scanner now parses valid dotted package names (e.g. `package shimu.web.html`), eliminating spurious `KD5000` errors on transitive `.kdm` files in dependencies.
- The Selena compiler no longer keeps text of a parser that has ended, and `kuda test kudac/standalone/selena` passes again. The check for views that outlive their storage refused three places there, and it was right: the parser of a shader keeps views of the text that it makes for BVH declarations, so nothing it holds can outlive it.
  - The Metal pass of a compute stage gave its message and its token to the parser of the caller, which lives longer. They are copied now. If the 24 KiB text of that parser has no room for the message, the message is `compute stage that translates to Metal`.
  - A native graph kept the blend and depth words of the parser of each shader. Those are fixed texts now (`opaque`, `alpha`, `premultiplied`, `additive`; `off`, `test`, `write`), with the same spelling as before.
  - `scripts/test_kudac_stdlib.kd` runs the tests of `kudac/standalone/selena` and `stdlib/selena/geometry`. No suite ran them, so the refusal reached `main` unseen.
- A constant is computed exactly, and it has to be a value of its type. Before, each of these built and gave another number without a message. **Breaking** for a program that relied on one of them:
  - With `const B = 3`, `const Half: i64 = -B / 2` was 9223372036854775806 and is -1. `-B < 0` was false and is true.
  - With `const Ones: u8 = ~0`, `const Wide: u32 = Ones` was 4294967295 and is 255. `const N: u8 = ~0 >> 4` was 255 and is 15.
  - `const X: u64 = 1 << 64` was 1 and `const X: u32 = 1 << 32` was 0. Both get `KD2004`, as do `const D: u16 = 70000 as u32` and a constant without a type whose value is above the range of `i64`.
  - `const F: f32 = 1.0e39` and `const F: f64 = 1.0e400` were infinity. They get `KD2401`, also as the first value of a package variable.
  - An array length that names a constant of text, `bool` or a float was 0, 1 or the bits of the float. It gets `KD2015`.
  - A tag with an operator in an enum without a signed type took only its first number: `enum E { A = 3 * 2, B }` had `A` = 3 and `B` = 6. The tag is computed now (6 and 7), and a tag outside the type of the enum gets `KD2003`.
  - A `bool` element of a table that negates a constant without a type, as in `[-B < 0]`, was refused with `KD2015`. It builds.
- `kuda merge` keeps the text of a file. A merge of three equal files gives that file byte for byte, and when one side changed, the result is that side. Before, it wrote the declarations in another order, took groups such as `const (...)` apart, dropped comments between declarations and changed the format.
- `kuda merge`, `kuda merge-driver` and `kuda entity` take files of up to 1,048,576 bytes. The limit was 262,144 bytes, and a smaller file with many declarations could also be refused, with `entity capacity exceeded`. A message about a limit names it, the count and the file now. For `kuda entity`, the file in the standard format can have 524,288 bytes.
- `kuda entity` and `kuda merge` take a file in which two instances of a type have methods of one name, such as `impl Size for Box<i32>` and `impl Size for Box<i64>`. Before, they stopped with `duplicate entity ID`, and `kuda test --changed` ran every test of such a package.
- `kuda merge -o` gives a new file the mode that the umask allows. Before, it was always 0600.
- `kuda lsp` stopped with status 70 when the files of a package had more than 262,144 lines together.
- A whole-number constant without a type is the number that it stands for where a function names it. It has the whole-number type that is wanted there, as a literal has, or `i64`, and a value that this type cannot hold gets `KD2004`. Before, such a constant was a `u64` in a function body, and a place with a narrower type took its low bits without a message. **Breaking** for a program that relied on one of these:
  - With `const B = 3`: `let y: i64 = -B / 2` was 9223372036854775806 and is -1. `-B < 0` was false and is true. `let f: f32 = -B` was 18446744073709551616.0 and is -3.0. `B / -2` was refused with `KD2004` and is -1.
  - `let z = -B` was the `u64` 18446744073709551613 and is the `i64` -3. `let n = B` is an `i64` and was a `u64`.
  - With `const C = 300`, `let w: u8 = C` was 44. It gets `KD2004`: `the constant C is 300, which overflows type u8`. `C as u8` is still 44.
  - `let w: u8 = -B` was 253. It gets `KD2004`, as `let w: u8 = -3` does.
- A call can change one field of a struct and read another one: `load(&mut s.words, s.block[..])`. The self-hosted compiler refused it with `KD3002`, because it compared only the names of the structs. It now compares the fields at every depth, elements with different constant indexes, and ranges that share a split index. `stdlib/flate.kd` passes `check` now. Two borrows of one field, of a struct and its own field, or of `xs[i]` and `xs[j]` stay refused if one of them can change it. A method that changes both of two slices no longer accepts slices of one array that overlap, as in `s.Two(b[0..8], b[4..12])`.

### Security

- The Kuda Markup compiler (`kudac/standalone/markup.kd`) refuses more markup that could run a script, load a file or cut a page. `kuda check` and `kuda build` compile the `.kdm` files of a package with it.
  - `KD6002`: `<meta http-equiv="refresh">`, a value in `http-equiv`, `@html(...)` in an attribute, and `<set>`, `<animate>` and the other animation tags outside `<svg>` too.
  - `KD6003`: a script URL in `data`, `cite`, `background`, `manifest`, `ping`, `longdesc`, `codebase`, `xml:base`, `dynsrc`, `lowsrc` or `srcset`, a script URL that is written with character references, and a value in `srcset`.
  - `KD6005`: `<style>` with attributes or without `</style>`, a value in `style`, `behavior :` with a space, `@import` and `expression(` behind more kinds of escapes and comments, `src(javascript:...)`, `</style` in a string, a quote, a bracket, a brace or `/*` in a `url(...)` without quotes, and CSS that is not complete. The text of `style="..."` is checked like `<style>`.
  - `KD6000`: a `<!--` without `-->`, a `}` in text, one more than a limit of the file (these were left out without a message), more than 64 levels of markup or 32 levels of blocks, and forms that gave Kuda code that does not build. An `@island` with `/dom` only in a comment gives `KD6006`, a line break in an import path `KD6009`, and text for a number `KD6010`.
  - Content that does not fit a buffer no longer gives a cut page, in which a value could become an attribute. The render function returns a result larger than the buffer, or the stream ends as failed.
  - These now give code that builds: a `f32` or `f64` value, a number in a URL attribute, text for a `?str` prop, a `;` in a string in `@let`, an enum case in `@match` on a prop, the length or an element of a prop, as in `{names.len}` and `{prices[0]}`, and an import with quotes.
- A program can no longer give a view of its own storage to its caller by way of a name or of a call. The checker looked only at the expression that leaves the function. It accepted `let v = room[..]`, `let w = v`, `return w`, and `return Make(room[..])` where `Make` puts the slice in a struct. The caller then read memory that later calls use. The self-hosted compiler now refuses such programs with `KD3002`, so a program that built before can stop here. Let the caller own the array, or return the array itself.
  - The rule follows a view through any number of names, through `if`, `match` and loops, and through structs, tuples, enums, optionals, results, arrays, generic types, methods, trait methods, function values and closures. It covers what a function returns, gives with `fail` or `?`, stores in a package variable or through a parameter, also in a `defer`, and sends over a channel.
  - A reference that gets another target in a branch, in a loop or in a call counts with all targets that it can have. This also holds for two arguments of one call: `let r = &mut a`, `if k { r = &mut b }`, `f(r, &mut b)` is refused.
  - The fields of a struct variable count apart. If `w.parts` is a view of a local, the function can still return `w.problem`.
  - The checker reads what a called function returns and stores, also in imported packages and in the bundled library. A function that returns only its second argument borrows only from that one, and a result that cannot hold a view borrows nothing.
  - The check does not change the code of a program that it accepts.
  - The check still misses some mistakes, such as a function that keeps a view of its parameter in a package variable, and it refuses some correct programs, such as one that returns `xs[1]` after `xs[0] = room[..]`. "Views that outlive their storage" in `kudac/standalone/README.md` lists both, each with an example.

## [0.20.0] - 2026-12-29

### Highlights

- **Language features (tuples, payload enums, closures, `impl`, formats, `@unit`, `@mdpp`):** tuples & destructuring (`#350`), enums with data & full `match` arm forms (`#351`), function types & closures (`#356`), `impl` blocks without traits (`#357`), format specs/`format()`/`panic`/`assert`/`eprint`/unit checks (`#355`), native `@mdpp` & `@mdpp_file` (`#363`, `#364`), `std.text` (`Cut`, `Splice`, `SpliceMany`, `ParseUintList`), `std.keyframes`, and `@banked` vars.
- **Post-quantum cryptography & machine-code `@constant_time`:** pure-Kuda FIPS 203 ML-KEM-768 + `X25519MLKEM768` hybrid KEM with precomputed NTT tables & NIST ACVP `tcId=26` KATs (`#334`, `#342`), plus machine-code `@constant_time` instruction auditing (`div`/`idiv`/`udiv`/`sdiv`, secret branches & table accesses, `.facts.json` + fail-closed `KD4401`/`KD3403`, `#339`).
- **MIR `darwin/arm64` & 99.7% self-host coverage:** enabled `--mir` on `darwin/arm64` and lowered `if`/`else if` value exprs, `min`/`max`, `abs`, rounding, and `MAtomic` (`#336`, `#349`).
- **Supply-chain & dependency hygiene (`kuda lock`, `kuda audit`):** deterministic `kuda.lock` with recursive `tree_sha256`, capability ceiling & unpinned ref auditing (`KD4305`/`KD4306`/`KD4202`/`KD5015`/`KD5010`), native `fs.chmod` replacing `chmod --` (`#333`), and git-preferred `kuda get` (`#352`).
- **Windows self-build & multi-platform targets:** `windows/amd64` PE32+ self-build (`proc.run`/`spawn`/`exec`, windows/OpenGL/Ink/audio/MP3, `#273`, `#354`), `ios/arm64` & `ios-simulator/arm64`, and `--target=browser` JS emitter.
- **Selena render graphs, PNG film output, and intrinsics:** render graph checking & Metal stage metadata (`3c5594e`, `3fd5ce8`, `c566bd6`), direct RGBA8 PNG film encoder (`8d56cfd`), `fieldVoronoi`/`fieldDissolveMask` (`#367`), and `lumaRec709`/`bloomSoftKnee`/`colorGrade`/`vignetteMask`/`chromaticOffset` (`#368`).
- **Metal prefill & `std.hex` / `fs` / `http` ergonomics:** Metal packed prefill & fused `kd_store_row` stores (`#369`), `std.hex`, `fs.IsDir`/`IsRegular`/`IsExecutable`/`CopyFilePreserveMode`, and `http.RequestHeader`/`WriteJSON`/`WriteText` (`#370`), plus `land/cicada-selfhost` (`#346`) and ranked strong liveness checks (`#371`).
- **Security & fixes:** `/rand:ro` enforcement (`#359`), redirect secret stripping (`#358`), `--tape` named-env filtering (`#348`), float/cast const folding (`#362`), wrong-kind package consts/vars (`#366`), `kuda test --changed` tracking (`#365`), native resource lifetimes (`#345`), source schema (`#344`), retired Go-era help commands (`#353`), and docs tightening (`#360`).

### Security

- `os.random` needs `/rand:ro` in the `uses` row of `main`. Before, a program could draw random bytes without it, also through a library, so `/rand` in a `uses` row told the reader nothing. The build stops with `KD4201 missing capability: main needs /rand (ro) in uses` and names the line that draws the bytes.
  - `tls.Random`, `tls.Connect`, `fs.WriteFileAtomic`, `fs.TempDir` and `https.Get`, `https.GetFrom`, `https.Do` and `https.DoFrom` declare `/rand:ro`. A program that calls one of them adds `/rand:ro` to the row of `main`.
  - `kuda get` works as before: its own program declares the right.
  - A program that draws no random bytes has the same bytes as before.
- `https.Do` and `https.DoFrom` no longer send every field of `extra_headers` to the server that a redirect names. After a redirect to another host or to another port, only `Accept`, `Accept-Language`, `Content-Type`, `Content-Language`, `Content-Encoding` and `User-Agent` go along. Before, an `Authorization` or `Cookie` field for the first host also went to the second one.
  - A redirect on the same host and port carries every field, as before. `https.Get` and `https.GetFrom` send no fields of the caller, so they are the same.
  - A field outside that list, also one without a secret, no longer reaches the second host. Send the request to that host's URL to give it the field.
  - The request body still goes along after a `301`, `302`, `307` or `308`, also to another host.
- A tape that a program built with `--tape` records no longer holds the whole environment. It keeps only the variables that the program names in a call `os.env("NAME")`, in its own functions, its packages or the runtime. Tapes are made to be sent to someone else, and every tape so far held all variables of the shell, with their keys and passwords, even if the program read none. Tapes that you already have still hold them: `kuda tape list` now prints their names.
  - A program that computes a name, as in `os.env(os.argv(1))`, no longer builds with `--tape` alone. The message names the file and the line. Add `--tape-env=NAME,...` to keep the variables with these names, or `--tape-env=all` to keep the whole environment as before.
  - In a tape build `os.env` finds the kept variables and no others, so a recording and its replay agree. A child of `proc.run` or `proc.spawn` still gets the whole environment.
  - `kuda tape list` prints the number of arguments, the number of variables and their names for event 0, and never a value. A trace (`KUDA_REPLAY_TRACE`) starts with the same line.
  - A variable that the program names is on the tape with its value, also if it is a password. So is what the program reads from a file or from the output of a child. Look at a tape before you send it.
  - The format of a tape is the same. Old tapes replay as before, and a program built without `--tape` has the same bytes. A program built with it is about 2.3 KB larger on Linux.

### Added

- The verifier checks small finite domains exhaustively when order alone cannot settle an arithmetic invariant.
- Handler protocols can follow a boolean branch and check the index and value of an array write.
- `liveness strong ranked` checks for cycles inside a request, even when a loop emits no protocol events. It reports the longest active control-flow path.
- An array literal is the first value of a package constant or variable: `const Weights: [4]u32 = [1, 2, 1 << 4, 99]`, `var counts: [3]i64 = [7, 8, 9]`. The line stopped with `KD2415`, so programs filled such a table one element at a time.
  - Elements are numbers, `bool`, text, bytes, values of an enum without data, and rows of these: `const Grid: [2][2]u8 = [[1, 2], [3, 4]]`. Each one is computed and checked as a constant of its type.
  - A `const` table is read-only (`KD3005`), and another package can read an exported one.
  - `--target=wasm32` and `--target=gopkg` accept these tables too, but not with text or bytes, and not with `@sizeof` or a quantity such as `5ms` in an element. A table that a target cannot hold is refused with the name of the target.
  - Not built yet: structs, tuples, optionals and enums with data as elements, and an element of a table in the value of another constant. See "Tables" in `kudac/standalone/README.md`.
- `kuda verify --protocol` accepts `liveness strong` after a schedule. It checks that each active task returns to idle under strong task fairness.
- Protocols can require different arguments at successive calls to the same function. For example, `call.main.write(n)` and `call.main.write(n+1)` distinguish two writes.
- Storage verification checks survivor bytes after a simulated power cut. Use byte parameters, indexed reads and `verify.bytes_equal` to distinguish records of the same length.
- A predicate and its caller can now prove equal results for the same checked arithmetic on the same inputs.
- `kuda build --platform=windows/amd64` writes a Windows PE32+ program directly, with no C toolchain and no Windows SDK. The runtime covers Unicode paths and arguments, redirected streams, memory maps, clocks, and Winsock TCP and UDP, and the image opts into high-entropy ASLR. A Windows program has one thread: the compiler refuses `par`, `chan`, `alt`, `--seal`, `--tape`, `--facts` and `--instrument` for this platform.
- Windows programs can open a window (`window.open`, `window.poll`, `window.present`, `window.wait`) with an optional OpenGL backend, play audio and decode MPEG Layer III (`audio.open`, `audio.write`, `audio.decode`), read Windows Ink pen input through `window.poll`, and paste text with `window.paste_text`. The programs in `scripts/testdata/windows_window.kd`, `windows_audio.kd` and `windows_mesh.kd` show the calls.
- `proc.run`, `proc.spawn` and `proc.exec` work in Windows programs. They failed with error 38. Arguments, input, output, the deadline and the status are those of Linux. A `.bat` or `.cmd` file is refused with error 8, because `cmd.exe` could run a part of an argument as a command.
- The compiler runs on Windows with `kuda run` and `kuda test`, which failed there with error 38. It takes paths with `\`, and it refuses to write a program over a source that the build reads. `kuda build --platform=windows/amd64 -o kuda.exe kudac/standalone` makes it.
- `--platform=ios/arm64` and `--platform=ios-simulator/arm64` write a UIKit executable for an app bundle. `window.launch` starts it and UIKit calls the package's `frame()`; `window.touches`, `window.tile` and `window.picture` read contacts and place labels and one image. The iOS runtime has one numeric IPv4 UDP socket.
- `kuda build --target=browser <file.kd> <output.js>` writes one JavaScript module from a file that imports `x.browser`, and `kuda check --target=browser` checks it. A construct the target cannot translate is refused with its position, and a failed build writes no file.
- `net.try_peek`, `net.try_read` and `net.try_write` copy, consume or send the part of a TCP stream that is ready, without waiting. Error 11 means that nothing is ready. `net.try_peek` and `net.try_read` are refused in `@realtime` functions.
- `std.http` sends a file in parts: `http.BeginFile`, `http.PumpFile` and `http.FileDone` work on an `http.FileTransfer` and answer a single byte range with 206 or 416. `Response.EmbeddedHTML` allows a page inside a same-origin parent.
- `x.web` adds `web.ReadFixedHead` and `web.ReadFixedBody` for a request of fixed length, and `web.SecurityWithBlobMedia`, which allows `blob:` for media only.
- `fs.open_new(path)` creates a file and fails with error 17 when the name is in use. `os.windows()` tells whether the target is Windows, and `std.path.ToSlash` converts Windows separators. `os.local_ipv4` lists the machine's IPv4 addresses and masks.
- `std.text` adds `Splice`, `SpliceMany` and `ParseUintList`. The new module `std.keyframes` reads a piecewise linear control: `Valid`, `Evaluate`, `SampleRatio`, `Simplify`, `Overlay` and `OverlayMany`.
- `@banked` before a package variable gives it two zero-initialized copies, and `storage.select_bank(bool)` selects the copy that later code reads and writes. With `--mir`, a function that uses such a variable is built by the direct path.
- An array length can name a constant of another module, such as `[keyframes.MaxValue]u8`.
- `proc.fork()` starts a child process that holds a private copy of the program's memory. It returns 0 in the child and the child's process ID in the parent. `proc.try_wait(pid)` returns the exit status of that child without waiting; error 11 means that the child still runs, and a `pid` of 0 or less fails with error 22. Both need the new capability `/proc/fork:ctl`, which `/proc:ctl` also grants. In a program with tasks, `main` must carry `@budget(threads = 1)`, and a call from inside a task fails with error 16. `--tape` refuses both calls. They work on Linux and macOS; a Windows program gets an error at run time.
- `storage.copy(dst, src)` copies whole elements between two slices of one type and returns the count, which is the shorter of the two lengths. The slices may overlap.
- `kuda build -o`, `kuda run` and `kuda test` build tuples: types such as `(i64, bool)`, values such as `(n, true)`, and `let (a, b) = value`. They used to stop with `KD2415`. A function with several results no longer needs a struct or an out-parameter for them.
  - A tuple can be a parameter, a local, a field, an array element, a type argument, and the value of `?T`, `!T` and `T ! E`. It has the layout of a struct with the same fields, takes no memory from an arena, and holds up to 64 elements.
  - The rules for borrowed, linear and zero values see through a tuple: `KD3002`, `KD3101`, `KD3102`, `KD2018`.
  - Not built yet: `(a, b) = (b, a)`, `for (a, b) in pairs`, tuples in `@wire` structs and in channels, and printing a tuple. See "Tuples" in `kudac/standalone/README.md`.
- `@mdpp("text")` and `@mdpp_file("page.md")` build again: the compiler turns Markdown into HTML while it builds, and the program holds only the HTML, as `[]u8`. In the compiler that is written in Kuda both stopped with `KD2415` until now. For the 31 chapters of the Kuda and Shimu manuals the HTML is that of the Go compiler 0.14.0, except for the colours in 11 of 227 code blocks and for 33 table rows with `\|`: the Go compiler cut such a row at `\|`, and now `\|` is a `|` in its cell.
  - A path that is absolute, leaves the folder of the source file or names no file stops the build with `KD5003`. A form that the renderer does not know stops it with the page and the line. See "Markdown pages" in `kudac/standalone/README.md`.
  - `kuda test --changed` runs the tests again when a page changes.
  - `--target=wasm32` and `--target=gopkg` do not take the two expressions.
- `text.Cut(data, delim)` in `std.text` returns the bytes before and after the first delimiter as a tuple, or `none`. `examples/settings_script.kd` reads a file of `name = value` lines with it.
- A package build compiles enums that carry data: `enum Shape { Dot, Circle(i64), Rect { w: i64, h: i64 } }`. A value is built with `Shape.Circle(2)`, `Shape.Rect.{ w: 2, h: 5 }` or the short form `.Circle(2)`, is copied like a struct and takes no memory from a heap. Until now such a value could only follow `fail`. The new section "Enums with data and `match`" in `kudac/standalone/README.md` has programs to start from.
- Every form of an arm in `match`: a block with a value, a name for the value (`n => ...`), a condition (`n if n > 9 => ...`), and names for the data of a variant (`.Circle(r)`, `.Rect { w, h }`). They work for numbers, `bool`, text, bytes, enums and results. The value is computed once. These forms stopped with `KD2415`.
- Generic enums: `enum Opt<T> { None, Some(T) }`.
- A block of an arm can take a tuple apart: `.Both(p) => { let (low, high) = p ... }`.
- `fail e` with a variable `e` of an enum that has data.
- Formats in printed fields: `{n:x}`, `{n:#06x}`, `{name:<10}`, `{load:.2}`. A format is `[[fill]align][#][0][width][.precision][type]`. The compiler reads it while it builds and reports one that cannot be read (`KD1001`) or does not fit the type of the value (`KD2015`). Programs without formats do not grow.
- `format(out, "{name}-{id:04}")` writes a text into a buffer and gives a `?str`, which is `none` if the text does not fit. It needs no capability and no heap memory. `std.https` and `std.http` use it.
- `panic("text")` and `assert(cond, "text")` print the text with the file and the line and end the program with status 70. `eprint` prints without a line end.
- `<`, `<=`, `>` and `>=` on two texts, byte by byte.
- `%` on floats, with the result of the C function `fmod` and the same bits on amd64 and arm64.
- Unit literals `5m`, `2h`, `7B`, `5KB`, `3MB`, `1GB` and `$2.50` in the native compiler.
- Function types, function values and closures. `func(T) -> R` is a type: a field, an array, a tuple, the data of an enum, an optional or a package variable can hold a function, and you can call it. `&func(T) -> R` in a parameter also takes a closure that uses local variables. "Function values and closures" in `kudac/standalone/README.md` has the rules.
  - A `uses` row in the type names the rights of the function. A function with more rights does not become a value of the type, and each caller needs the rights of the type (`KD4201`).
  - A call of a value that is not set stops the program with status 70 and its line.
  - A closure copies the locals that it names. It cannot be returned or stored if it names one (`KD3302`, `KD2015`).
  - `kuda facts` says `unknown` where a cost depends on the function in a value. `@realtime`, `@constant_time`, stack and step budgets, `@assert_fact` and `par` refuse such a call.
- `sort.SortWith(items, less)` sorts with a function or a closure, and `collections.TableEach(&map, visit)` calls one for each entry.
- `impl` blocks without a trait: `impl Rect { ... }` declares methods and, without `self`, functions of the type such as `Rect.Square(3)`. `impl<T> Box<T> { ... }` and `impl<T> Shape for Box<T> { ... }` give their functions to every instance. A block works for an enum with data and for a generic enum too, and `Self.Circle(r)` names a variant there.
- Default methods in traits, and trait functions without `self`, called as `Rect.Unit()` or `T.Unit()`.
- The bounds `T: Eq` for `==` and `!=`, and `T: Ord` for `<`, `<=`, `>` and `>=`. A type argument without the operator is refused with `KD2802`. A `str` and a `[]u8` satisfy both, because two texts have an order.
- Up to 16 parameters for a struct (it was 2), an enum, a function (it was 4), an `impl` block and a type alias.
- Type aliases with parameters, such as `type Table<V> = collections.Map<str, V>`, `type Pair<T> = (T, T)` and `type Maybe<T> = Opt<T>`.
- `std.collections`: `Contains(items, want)`, `Max(items)`, and `SetSlot<T>` for the memory of a set.
- `kuda test --changed` and `kuda test --fn` follow calls of the functions of `impl` blocks and traits. `kuda doc` lists the exported functions of an `impl` block without a trait, `KD7018` reports calls of those marked `@deprecated`, and `kuda merge` accepts several such blocks for one type.

### Fixed

- `--target=wasm32` accepts `lib.Name.len` for an array of an imported package. The build stopped with `lowering failed`.
- `--target=gopkg` refuses a store through a `[]T` parameter without `mut`, as `--target=wasm32` does. The Go function changed the array of the caller.
- `--target=wasm32` and `--target=gopkg` refuse an array as a pattern of a `match`. The build gave no message, and the arm did not compare the elements.
- A package constant or variable refuses a value of another kind than its type with `KD2015`, as a `let` does. Before, text in a number type was 0 without a message (`const X: i32 = "abc"`), `true` in a number type was 1, and a number in a `bool` was a `bool` that is neither `true` nor `false`: with `const X: bool = 2 * 3`, `if X` ran and `X == true` was false. A number in a struct or array type (`var s: S = 1`) built a program that stops with a segmentation fault. A `str` constant with a number as its value was refused only where the program used it. Text as a later term of a sum was 0 as well (`const X: i32 = 5 + "abc"` was 5); it is now an incompatible operation with `KD2015`.
- `kuda test --changed` runs a test again when a constant or a package variable that it reaches changes. It skipped the test: after a change of `B` in `const C: usize = 1 + A * B`, `--changed` printed `selected=0 skipped=1` while plain `kuda test` failed. The reference walk read nothing of a constant or variable with a value.
- `kuda test --changed` and `kuda test --fn` follow a function that is used as a value: `var op: func(usize) -> usize = twice`, `apply(half, 8)`, `let f = half`. Only a call counted before.
- `kuda test` no longer stops with `KD2415 ... the syntax at 'Name'` when a test reaches a package variable without a value that stands before `func Name(...)`, such as `var n: usize` and then a function. `kuda check` and `kuda run` accepted the same file.
- A constant computes floats as a function body does. `const A: f64 = 1.5 * 3.0` is 4.5; the self-hosted compiler refused it with `KD2415`. Without a type the compiler dropped the fractions without a message: `const A = 1.5 * 3.0` was 3 and `const T = 2 * 1.5` was 2. A comparison of floats in a constant compared the whole parts, so `1.5 < 1.7` was false and `2.5 == 2.9` was true.
- A constant accepts a cast: `const G = (N + 1) as u8`, `const H: f64 = N as f64`. The compiler stopped with `KD2002 undefined name: as`.
- `const N: usize = @sizeof(u64)` is 8. It was 0 without a message.
- A signed constant compares and shifts as a signed number inside another constant. With `const NEG: i64 = -5`, `NEG < 0` was false and `NEG >> 1` was 9223372036854775805.
- `~` on a float in a function body is refused with `KD2415`. It flipped the bits of the float, so `~1.5` was -3.0.
- A line that starts with `(` after a line that ends with the name of a local or of a field is a new statement, or the value of a block. The self-hosted compiler read the two lines as one call and stopped with `KD2415` or `KD2002`.
- A Windows program ends with the low 8 bits of its status, as on Linux and macOS: `os.exit(300)` gives 44 and no longer 300.
- On Windows, a path of 260 characters or more fails with error 36 and no longer with error 2. A file that is not a program gives error 8, a pipe that nobody reads error 32, and 11 more errors of Windows have a number of their own instead of 5. `fs.mode` and `fs.unlink_checked` work.
- With `--mir`, widening `math.f32_bits(x)` to `u64` could include bits from a previous value in the same stack slot. The compiler now clears the high 32 bits on both amd64 and ARM64.
- On ARM64, an optimized copy or sum built with `--mir` could change an unrelated instruction. The compiler now clears the previous pass’s branch links when it emits each jump.
- ARM64 stores to indexed fields at offsets of 16 MiB or more could write part of the field offset in place of a constant. This affected all four integer widths.
- A caller could take a channel item or a free cell ahead of an older waiter. The default scheduler now admits waiting receivers and senders in order, with separate queues for each direction.
- Verifying a package after its imports could read child links from a previous syntax tree and stop with a slice bounds error. Hidden nodes and comments now clear their links on reuse.
- A cast from `u64` to a float is correct for values of 2^63 and above. It used the signed conversion.
- `kuda verify` reads a float literal as an operand and treats a negated zero as zero, so a division by `0.0` or `-0.0` is reported as a zero divisor.
- A program that reaches the network only through a bundled library, such as `std.http`, starts its worker threads on Linux.
- A pattern in a `match` on a reference stops with `KD2015`: write `match *p { 3 => ... }`. `match p { 3 => ... }` compared the address in `p`, so the arm was never taken.
- `kuda fmt` keeps the space before a short form after `return`, `fail` and `:`. It wrote `return.Ready` and `kind:.Ready`.
- `kuda fmt` keeps a `;` between two statements on one line inside parentheses. Without it the result did not parse. The block of a closure has line ends of its own, so it gets no `;`.
- A cast of a call that returns nothing, such as `f() as i32`, stops the build with `KD2015`. It used to give a number left in a register.
- A type argument whose own fields nest type arguments builds, such as `Box<Outer<i64>>` for `struct Outer<A> { x: Box<Box<A>> }`. It used to stop with `KD2415`.
- A field or a package variable can have a type with a bound, such as `s: Set<Rect>` for `struct Set<T: Key>`. It used to stop with `KD2802` although `Rect` had the `impl`.
- A pattern can name an enum with data through an alias: `S.Circle(r) => ...` with `type S = Shape`. It used to stop with `KD2302`.
- A call `t.run(x)` stops the build with `KD2803` if the type has a method `run` and a field `run` that holds a function. The method used to win without a message.
- The message for a closure whose parameters do not fit names those parameters: `found a closure with the parameters (str)`. It used to add the wanted type to the list.
- The server of this repository's site (`site/`) builds again with the current compiler: its pages call the `Write...` functions that a `@stream component` gives, and it uses Shimu v0.7.0. `KUDA_SITE_ADDR` sets the address to listen on, so a run on your own machine can stay on `127.0.0.1`. `site/README.md` lists the three parts that do not build or work yet.

### Changed

- **Breaking:** a constant below zero needs a type. `const Low = -3` is refused with `KD2004`. It was the `u64` 18446744073709551613, so `Low < 0` was false. Write `const Low: i64 = -3`.
- **Breaking:** a constant without a type is a float if its value has a float in it: `const A = 1.5 * 3.0` is the `f64` 4.5 and was the whole number 3. A float value in a constant with a whole-number type is refused with `KD2402`: `const N: i64 = 1.5 * 2` was 2. Write the cast, `(1.5 * 2) as i64`.
- A constant without a type that ends with a cast has the type of the cast.
- New suite `scripts/test_kudac_const.kd`. It computes 121 expressions as a constant and in a function body and compares the two on Linux/amd64, with `--mir=verify` and, with `KUDA_ARM64_RUNNER`, on Linux/arm64.
- On Linux, `kuda get` fetches a public GitHub module with `git` if a program `git` is on the `PATH`. It used to take the HTTPS client built into `kuda` for each of them. Nobody outside the project has reviewed that client, and `kuda get` compares a module with no known digest, so the connection is the only protection of a first download. See "Fetch a module" in `kudac/standalone/README.md`.
  - Without `git` on the `PATH`, `kuda get` uses the built-in client as before. The new option `--https` uses it even if `git` is there. It ends with status 2 for a private module, another host, a commit or a pseudo-version, and on macOS.
  - The line `fetched:` ends with `(with git)` or `(over HTTPS with the built-in client)`. A script that takes the folder from the end of that line needs an update.
  - If a repository has a tag and a branch with the name of the version, `git` takes the branch and the built-in client the tag.
  - If the `git` on the `PATH` does not work, `kuda get` says so. It used to say that `git` is not available.
  - `--git`, `--archive`, `--repo`, private modules and macOS work as before.
- `wire.Crc32Ieee` computes an input of 256 bytes or more with a 256-entry table. The results are the same.
- The self-hosted compiler refuses more programs that used to build and give a wrong value or crash.
  - A struct, a slice or an optional cannot stand where the program needs a number or a `bool`: an index, a bound of a slice or of a range, the condition of `assert` and `while`, the arguments of `os.exit` and `str.eq`, and the operand of a unary `-`. The build stops with `KD2015` or `KD2020`. The compiler used to take the address of the value as the number.
  - `return some(buf[..])` with a local array `buf` gives `KD3002`, as `return buf[..]` does.
  - `var r: R` with `type R = &i32` gives `KD2018`, as `var r: &i32` does.
- `kuda fmt` writes spaces around a `??` that comes before `(`, `-` or another operator: `x ?? (0, 0)` and `x ?? -1`. It used to write `x ??(0, 0)` and `x ?? - 1`.
- A `match` on an enum that misses a variant names the variant: `KD2301 ... no arm for Circle`.
- A name as a pattern stands for the value. A local or a parameter with that name stops the build with `KD2302`. `match n { limit => ... }` used to compare `n` with the local `limit`: write `x if x == limit => ...`. A constant or a package variable is still compared.
- A result that an arm of a `match` drops at its end stops the check with `KD3203`, as in any other block.
- A `@wire` struct with a field of an enum that carries data stops with `KD2201`. The compiler used to leave the data out of the layout.
- `check` and `build` refuse to add or compare two quantities of different units, such as `5ms + 5KiB` (`KD2101`). The native compiler used to accept them.
- The checker looks into the functions of `impl` blocks and traits. A borrow that leaves its owner (`KD3002`), a data race in a block or through its functions (`KD3007`) and an unknown name in a contract are now errors there too. Such a program used to build.
- `@no_panic`, `@deterministic`, `@grad`, `@target` and `@budget(steps = N)` on a function of an `impl` block or a trait stop the build with `KD2415`. The compiler used to accept them without a proof.

### Removed

- `kuda help` no longer lists ten commands that only the retired Go-based compiler had: `acid`, `bootstrap`, `emit-c23-parser`, `eval`, `highlight`, `k8s`, `md`, `pprof`, `resume` and `task`. Each is now an unknown command: `kuda` names the closest command if there is one, points to `kuda help`, and exits with status 2 as before. v0.15.1 is the last release that has them.
  - To read a profile that `--cpuprofile` wrote, use `go tool pprof`.
  - `fix`, `miri`, `mod` and `verify-receipt` stay in the list and still say how to install v0.15.1.

## [0.19.0] - 2026-12-29

### Added

- **Selena shader compiler & ray-tracing toolkit (`kuda selena`):** WGSL and Metal compilation, BVH scene declarations, ray-shading helpers (`Point`/`Normal`/`Shadow`), PBR BRDF/clearcoat/Fresnel/AgX intrinsics, anisotropic GGX VNDF sampling, `fieldCurl`/`fieldWarp` with CPU parity, quad-cage limit surfaces, PNG film resolve with sRGB/filmic tone mapping, remainder operator, and studio path-tracing example (`#325`, `#326`, `#327`, `2fa34ca`, `0a89f40`, `b015eda`, `4913570`).
- **Native font engine (`x.font`), variable fonts, and WOFF 2.0:** pure-Kuda two-layer `.kdfont` IR, deterministic SFNT/TTF + WOFF1 codecs, composite-safe subsetter, `KF001`–`KF009` linter, SVG specimen proof sheets, `kuda font` CLI, MCP `kuda_font_lint`/`kuda_font_specimen` tools, OpenType variable fonts (`fvar`/`avar`/`gvar`/`HVAR`/`STAT` + `InstanceVariableFace`), and pure-Kuda RFC 7932 Brotli + WOFF 2.0 (`EncodeWOFF2`/`DecodeWOFF2`) (`#314`, `#330`).
- **MIR floating-point SSA, FP register allocation, and SIMD bulk loops:** scalar `f32`/`f64` ops, IEEE-754-safe constant folding, XMM/V/D/S FP register allocation, and 128-bit SSE2/NEON bulk copy/compare/sum loops (`#328`).
- **Zero-shell stdlib, async `proc`, `AF_UNIX`, and core cell helpers:** `std.fs` (`DirIter`, `CopyFile`, `CopyTree`, `RemoveAll`, `Sha256File`, `ReadFileAll`, `WriteFileAtomic`, `TempDir`), `std.base64`, `crypto.HmacSha256Hex`, `https.Do`/`DoFrom`/`ResponseHeader`, `http.SendFileStream`, `http.After`/`ReceiveUntil`/`Deadline.Write` (408 `Request Timeout`), native async `proc`/pipes/`AF_UNIX` sockets, arm64 `setsid`/`close_range`, and Darwin read-only file mmap (`#315`, `#317`, `#320`, `#323`, `#329`).
- **`std.math3d` game-engine suite & `wasm32` math/diagnostics:** `vec2/3/4`, `quat`, `mat4`, frustum, damp, sRGB (`#321`), on-demand `wasm32` `tan`/`atan2`/`asin`/`acos`/`exp` (`#316`), byte literals and selective library linking (`#319`), and exact source-location lowering diagnostics (`#318`).
- **Mixed Q4 prefill expansion kernels:** Q4/Q8 expansion and Metal row decoder generators (`#308`, `#324`).
- **Verification & developer ergonomics:** handler protocol checks with idle-release directive (`#309`, `#311`), PTX `f32`/`tanh`/lane-local lets (`#305`), and pure-Kuda PR template (`.github/pull_request_template.md`, `#313`).

### Fixed

- **Hardened `io_uring` close/reuse lifecycle (`--io=uring`):** pre-lock generation checks, bucketed high-FD close tracking, `FilePublished` for opens/`cell_rules`, duplicate `Poll` era dedupe, `ppoll` `ETIMEDOUT` ordering, `nofileKnown` 0 ms `EINVAL`, `IORING_ASYNC_CANCEL_ALL | ANY`, and fail-closed `exit(71)` recovery (`#307`, `#312`).
- **Stdlib ergonomics safety (`cb989be`):** reduced `http.SendFileStream` stack buffer `32 KiB` → `8 KiB` for 32 KiB fiber stacks, switched `fs.WriteFileAtomic` to `os.random` 16-hex temp suffixes (dropping pre-`open_excl` `fs.unlink`), and rejected `/` and `..` in `fs.TempDir`.
- **Compiler soundness & capacity:** raised `sema_flat_nd`/`sema_flat_off` nested array literal cap `256` → `2048` (`#310`), reported `file:line:col/fn/reason` on lowering failure and honored leading `mut` on struct/array params (`7a6f74b`), and batched release checksums to avoid argv limits (`e1c9c03`).

## [0.18.0] - 2026-12-29

### Added

- Opt-in Linux/amd64 `io_uring` runtime backend (`--io=uring`) with safe fallback to `ppoll` (`#256`).
- MIR v0 lowering, verification, optimization, and native emission pipeline (`--mir`) (`#260`).
- Darwin/arm64 kqueue-backed task runtime, `par` concurrency, and networking (`#261`).
- Self-hosted PTX kernel compilation for pointwise `f32` `par for` maps, BF16 maps, and Q8 attention (`#282`, `#293`, `#297`).
- Pure-Kuda gitless `kuda get` with `std.flate` and `std.tar` archive extraction (`#271`).
- Cross-platform `--tape` execution recording and replay (`#276`).
- Standard library data codecs: upgraded `std.json` plus `std.xml`, `std.toml`, `std.csv`, and `std.cbor` (`#291`).
- Compile-time `@derive(Json, Xml, Wire)` code generation (`#294`).
- `wasm32` improvements: record references, package input and package linking, slice views, angle math (`sin`/`cos`/`tan` etc. with disjoint intrinsic IDs), and 256 KiB shadow stack (`#292`, `#295`, `#296`, `#299`, `#301`, `#303`).
- `std.scene` layer composition (including blend-shape weight channels) and `std.selena` solid generation (`8b6c1f5`, `159c246`).
- Directory digest support for `.mll` bundles (`#300`).

### Fixed

- TLS, X.509, DNS, and `fetch` security hardening: leaf key validation, BIT STRING padding checks, OS CSPRNG (`getrandom` / `libSystem`), exact IPv4/IPv6 DNS peer checks, sequence wraparound / `KeyUpdate` / temp-key wiping, and exclusive temp files (`#287`).
- `cell-run` cryptographic `.kuda.seal` binding to ELF load-segment SHA-256, baseline `setrlimit` caps, and `--timeout=<ms>` (`#285`).
- CLI, LSP, and MCP hardening: `os.self_exe` in `serve.kd`, buffered stdin reads, portable `chmod -- 0700`, `scripts/kuda_get.kd` sync, and updated MCP docs/module info (`#284`).
- Compiler soundness: stack/arena escape and aliasing checks (`KD3002`), `@requires` verification across branches and loops, predicate composition, `bool`-with-number rejection, target-defined quiet-NaN sign behavior, and single-buffer vector tests (`#267`, `#277`, `#286`, `#289`, `#290`).
- Compiler capacity and runtime fixes: `TMPDIR` harness and IR cap fixes, `[IR_MAX_TYPES]` / `sema` struct field kind cap, manifest mounts in self-host builds, and docs/site hygiene (`#283`, `#288`, `#298`, `#302`).

## [0.17.0] - 2026-12-29

### Added

- Opt-in native CPU profiler (`--pprof` / `--instrument=pprof` and `--cpuprofile=<path>`) emitting RFC 1952 gzipped Google `perftools.profiles.Profile` `.pb.gz` files directly compatible with `go tool pprof` with zero overhead on default builds (`#263`).
- Conditional value expressions (`if cond { a } else { b }`) in the standalone native compiler with read-only provenance preservation (`KD3005`), silent-narrowing rejection (`KD2402`), and `Bool` hint isolation across `if`/`else if`/`match`/`matchResult` (`#250`, `#255`).
- Linux/arm64 native executable target support, `darwin/arm64` libSystem runtime (`_NSGetExecutablePath`, `_realpath`, `lstat`, `facts` import reporting, macOS 12.0 chained fixups), `cell-run` sandboxing with stale `.seal.json`/`.facts.json` cleanup, and pure-Kuda `std.tls` / `std.https` (`#247`, `#248`, `#252`, `#254`).
- Go-style commit-hash and pseudo-version module pinning (`kuda.toml` and `kuda get`), transitive `[replace]` / `KUDA_REPLACE` local overrides with strict `KD5014`/`KD5011` identity verification, and ephemeral `0600` gitconfig credential handling (`#272`).
- Offline embedded idiomatic Kuda guide via `kuda idioms`, `kuda api idioms` / `kuda api style`, `kuda doctor`, and MCP `kuda_api` (`#268`, `#270`).
- Verification blocks (`verify`), bounded log-cursor proofs, 32-parameter native functions, Q4 PTX grouped router & page pipeline kernels (`#244`, `#245`, `#246`, `#253`, `#257`, `#258`, `#259`, `#262`).

### Fixed

- Non-executable `PT_GNU_STACK` (`RW`, `p_flags = 6`, `p_align = 16`) emitted on standalone Linux/amd64 and Linux/arm64 ELFs (`#275`).
- Manifest capability checking (`KD4202`) checks only transitively imported packages during `build`, `run`, `test`, `check`, and `verify`, unblocking Shimu examples that do not import `deltadb/storage` (`#264`).
- Default Linux `ppoll` runtime wakes parked and ready waiters on `net.close` with cross-worker fd-lease protection (`#265`, `#269`).
- Docs, site deploy, and MCP hygiene: removed hardcoded host paths, retired dead Go bootstrap wrapper, refreshed `BENCHMARKS.md` with `v0.16` native timings (`#274`).

### Changed

- The self-hosted compiler rejects an operator with a `bool` on one side and a number on the other (`KD2015`). Such a program used to build, compute with the 0 or 1 that stands for the `bool`, and give a wrong answer with no message.
  - `==` and `!=` bind tighter than `&`, `^` and `|`, as in C. So `if flags & 4 == 0` means `flags & (4 == 0)` and was never true, and `if back[k] != out[k] ^ 0x5a` means `(back[k] != out[k]) ^ 0x5a` and was always true. The message has a second line with the fix: `this means flags & (4 == 0); write (flags & 4) == 0`.
  - The rule covers `+ - * / % << >> & | ^`, their assignment forms, the comparisons, unary `-` and `~`, and the values of constants and package variables. `&`, `|`, `^`, `==` and `!=` still take a `bool` on both sides. The others do not.
  - A program that mixes them on purpose needs a cast: `(f as u8) ^ 0x5a`.
  - A constant or a package variable without a type has the type `bool` when its value is one. `const Debug = true` was a number and printed `1`. It now prints `true`.
  - The language server and `kuda check` of a single file have the rule too, for the operands whose types the checker knows. See "Rules that reject a silent zero" in `kudac/standalone/README.md`.
- The self-hosted compiler rejects a number literal that its type cannot hold. Such a program used to build and run with another number.
  - `KD2004` reports a whole-number literal outside the range of its type, such as `let v: u8 = 300` (it was 44) or `let v: i32 = 4000000000`, and a negative literal for an unsigned type. A literal without a suffix and without an expected type is an `i64`. The first value of a package variable is checked in the same way.
  - `KD2401` reports a whole-number literal above the range of `u64` (it wrapped), and a float literal that is above the range of its type or so small that it rounds to zero.
  - A cast takes an operand of any type. `300 as u8` is still 44 and `-1 as u64` is still the highest `u64`. An expression in parentheses directly before `as` no longer takes the type that the cast gives: `(1000 / 4) as u8` is 250, and it was 58.
  - A program with such a literal needs an edit: write a value of the type, add a suffix such as `300u16`, or cast.
- `kuda build -o app` in the self-hosted compiler replaces `app` if the file exists. The second build with the same `-o` used to stop with `cannot create app (error 17)`. The compiler writes the new file beside the old one and renames it at the end, so a build that fails keeps the old program and a program can be replaced while it runs. See "Build a program again" in `kudac/standalone/README.md`.
  - `app.seal.json` and `app.facts.json` are replaced together with the program. If one of the three files cannot be written, none changes. Such a build used to remove the program.
  - The program has mode 755 and the other files 644, less the umask. The modes were 700 and 600.
  - An output that is a folder, a device, a pipe, or a file that the build reads is refused with status 1 and a message that says which.
  - `kuda build --target=native <file.kd> <output>` replaces its output too. The separate program `kudac` still creates a new file only.
- `kuda get github.com/<owner>/<repo>@<version>` in the self-hosted compiler fetches a public module without `git`. It downloads the archive of the tag, or of the branch if there is no such tag, with the TLS client of `std.https` and unpacks it itself. It used to stop with `git is not available on PATH` on a machine without `git`. On macOS it still starts `git`, because `std.https` cannot read the trust store there yet. See "Fetch a module" in `kudac/standalone/README.md`.
  - The files, their bytes and their modes are those of `git clone`. A repository with `export-ignore` or `export-subst` in its `.gitattributes` is different, because GitHub applies them.
  - It prints the SHA-256 of the archive and the commit that the archive names.
  - `--git` fetches with `git` as before. A private module, `--repo` and every other host than `github.com` still use `git`.
  - On macOS, `kuda get` automatically falls back to `git` because `std.https` cannot read the trust store there yet. On Linux without `/etc/ssl/certs/ca-certificates.crt`, or in a network with a proxy or only IPv6, a public GitHub module needs `--git`.
  - DeltaDB v0.5.0 takes 0.2 s instead of 0.4 s on one host.
- `kuda help`, `kuda --help` and `kuda -h` in the self-hosted compiler print a list of the commands with one line for each. They used to print the usage of an internal tool with status 2, and `kuda` alone printed one line of 259 characters. See "Get help" in `kudac/standalone/README.md`.
  - An unknown command is named, and so is the closest known one, for example `did you mean "build"?` after `kuda biuld`.
  - A command that only the retired Go-based compiler has, such as `kuda api`, says so and names the last release of that compiler, v0.15.1.
  - An unknown flag is named together with its command. `check` and `verify` accept `--no-cache` for a file too, and take their flags before or after the path.
  - The messages of `kuda` start with `kuda:`. Many used to start with `kudac:`, the name of the library inside it. A script that looks for the line `kudac: sema failed` needs an update.
- A `{field}` in a text of `print`, `println` or `eprintln` holds any expression in the self-hosted compiler: `println("{-n} {xs[1]} {n + 1} {half(n) ?? 0}")`. Only `{name}` and `{a.b}` worked. A field that starts with a letter used to stop with `KD2415`, and any other field, such as `{-n}`, `{(n)}` or `{ n }`, printed as text. See "Print values in a text" in `kudac/standalone/README.md`.
  - The checker reads a field as it reads an argument. A capability that a call in a field needs, a store to a loop source, a data race and an untested `.val` are found there too. A program that prints `{r.val}` with no presence test now stops with `KD2017`, as `println("{}", r.val)` does.
  - `{{` and `}}` print one brace in a text with a field and in a call with more arguments, as in the Go-based compiler. They used to print two, and `{{n}}` printed `{3}`.
  - A field that the compiler cannot read stops the build: a format such as `{n:x}`, an escape, a comment, or a field on more than one line with `KD2415`, and text that is no expression with `KD1001`. `println("body { color: red }")` printed its text and now stops. Write `println("{}", text)` for it. JSON such as `{"n": {n}}` still prints as you write it.
  - `kuda lint` and the check for unused imports count a name that only a field uses.
- The self-hosted checker accepts a method call on a value with the name `raw`, `ffi`, `asm`, `mmio`, `p9` or `plan9`, such as `raw.as_str()` with a parameter `raw`. It took the value for the built-in package of that name and stopped with `KD4301`, `KD4302`, `KD4303`, `KD4304` or `KD4201`. A call of the package still needs its `uses` entry.
- In the self-hosted compiler, a loop body that gives away the source of its loop for a store stops with `KD3306`. `n = n + 2` in `for i in n..4` was refused before, but `set(&mut n, n + 2)` passed. The rule now also covers `&mut` of the source or a part of it, the source as the argument of a `[]mut T` parameter, and a method with such a receiver. A reference that is taken before the loop is not followed. See "Rules that reject a silent zero" in `kudac/standalone/README.md`.
- `kuda check` and `kuda verify` in the self-hosted compiler give the verdict of `kuda build`. After the checker passes, they check the imported packages and compile the program in memory, without writing a file. Many programs used to pass `kuda check` and stop `kuda build`, for example with a misuse of an imported function or an undefined variable. See "What `check` compiles" in `kudac/standalone/README.md`.
  - `kuda check file.kd` does the same when the file declares `func main`. Any other single file is read by the checker only.
  - A package without `func main` passes `kuda check` when each of its functions compiles. `kuda build` still needs a `main`.
  - A form of the language that the native compiler cannot build gets the new code `KD2415` and the text `not supported by the native compiler yet:` with the name of the form. `kuda check` used to accept these programs.
  - Each error that `kuda build` finds in a program now has a code, and several texts changed. Messages about a compiler limit or a build option still have none. A script that compares the old text of a message needs an update.
  - `kuda check <dir>` accepts scripts that start with `#!`, as `kuda build` does.
  - `kuda check` of a program checks `@assert_fact` and stops with `KD3403` or `KD3404`, as `kuda build` does.
- In the self-hosted compiler, a comparison of the `.err` of a typed result with a number other than 0 stops the build with the new code `KD3211`. The error of an enum is a code that names the variant, so `r.err == 22` was false for every enum error without a message. Compare `.err` with 0, or match the result. `fail r.err` on a typed result stops the build with `KD3210`; it used to stop the program with status 70.
- `kuda test` in the self-hosted compiler runs tests. It used to list them and exit with status 0, even when a test would fail. It now builds the `test` blocks of a file or a package directory, runs each one in its own process, prints `PASS` or `FAIL` per test and a summary such as `tests=3 passed=2 failed=1`, and exits with status 1 when a test fails. `kuda test --list` prints the old listing. See "Run tests" in `kudac/standalone/README.md`.
- `kuda check` and `kuda build` in the self-hosted toolchain accept a package of up to 1,572,864 bytes of source. The limit was 262,144 bytes.
  - A package above the limit is refused with its name, its size and the limit.
  - A source that fills a table of the checker or the compiler gets a message that names the table, its limit and the position. Some of these sources used to get a false `KD1001` syntax error.
  - The checker can check its own library, which has 1.18 million bytes of source. That check found two faults, and both are fixed.
  - The tables of the checker reserve more address space: a compiler process now reserves 478 MB in all. It uses only what a package fills, 9 MB for a small program.
  - A tree whose `kudac/standalone` package is larger than 262,144 bytes needs a compiler with this change. The 0.15.1 release cannot build it. See "Size limits" in `kudac/standalone/README.md`.
- `kuda build -o` and `kuda run` accept files that contain `test` and `verify` blocks and leave the blocks out of the program. They used to stop with `near 'test': var`.
- The self-hosted compiler rejects eight ways a program could read zero or drop a failure without saying so. See "Rules that reject a silent zero" in `kudac/standalone/README.md` and section 3.5 of `docs/SPEC.md`.
  - `KD3203` now covers a discarded `-> !T` or bare `!` result.
  - `KD2016` reports a function that can end without returning its declared value.
  - `KD2018` reports a declaration with no initializer whose type has no zero value.
  - `KD2301` now covers a `match` on literals with no default arm.
  - `KD2402` now covers an implicit integer conversion that can lose values.
  - `KD2017` reports a read of `.val` with no presence test in force.
  - `KD2002` now covers an unknown `{name}` field in a print call.
  - `KD3007` now follows calls from `par` branches to package variables. `@guarded` marks a variable that the program serializes itself.
- A diagnostic line from the self-hosted `check`, `build`, `run`, `lint` and `verify` now ends with a message, for example `m.kd:4:5: KD2402 at byte 77: implicit conversion can lose values: add a cast`. `--json` output is unchanged.
- A program built by the self-hosted compiler writes the cause to standard error when an `assert`, a bounds check or an integer division by zero fails, for example `calc.kd:4: assertion failed: Add(2, 2) == 5`. Exit statuses are unchanged. See "Messages from a failed check at runtime" in `kudac/standalone/README.md`.
- Linux/amd64 programs built by the self-hosted package compiler run faster, because hot scalar locals now live in registers. Four small benchmarks take 28% to 58% of their previous time, and the compiler compiles itself in 581 ms instead of 2,968 ms. Linux/arm64 output is unchanged. See "Speed of Linux/amd64 programs" in `kudac/standalone/README.md`.
- Linux/amd64 programs built by the self-hosted package compiler run faster again. Compared with register locals alone, recursive Fibonacci takes 30 ms instead of 112 ms, a prime sieve 117 ms instead of 144 ms, and the compiler compiles the same version of its source in 471 ms instead of 596 ms. Linux/arm64 output is unchanged. See "Speed of Linux/amd64 programs" in `kudac/standalone/README.md`.
  - Scalar arguments and results travel in registers, and a function gets only the stack frame that it needs. Most `@budget(stack = ...)` estimates get smaller.
  - The compiler leaves out an index or division check when it can prove that the check cannot fail. `kuda build --proof-opt=off` keeps every check, and `--proof-opt=count` prints how many were left out.
  - Very small functions are expanded at their calls. With `--pgo`, functions of up to 120 tokens that the report shows to be hot are expanded too.
  - `kuda facts` marks a function whose calls were all expanded with `"expanded": true`. It has no code, no frame and no address, and it is not among the `calls` of its callers. A function with `@assert_fact` is never expanded. `frame_bytes` and `stack_bytes_max` count 8 bytes for a call where the function keeps no frame pointer, and 16 as before where it does.
  - A program built with `--tape` keeps a frame pointer and a slot for every parameter and expands nothing, because a stop in a replay reads them. `@budget(stack = ...)` is checked on the frames of the normal build, so a budget that holds there holds with `--tape`.
- Linux/amd64 programs built by the self-hosted package compiler handle 16 bytes per step in three kinds of `for` loop over an array or slice: fill (`xs[i] = c`), copy (`xs[i] = ys[i]`) and compare (`if xs[i] != ys[i] { ... }`; `sum` is retired per ADR-0013). With 1 MiB of bytes these loops take 6% to 11% of their previous time. A program gives the same results, messages and exit statuses as before, also for overlapping slices and for a range that ends outside a slice. Linux/arm64 output is unchanged. See "Loops that handle 16 bytes per step" in `kudac/standalone/README.md`.
  - Fill, copy and compare work on `bool` and on integers of 1, 2, 4 and 8 bytes (compare stays scalar below 64 bytes per ADR-0015).
  - Each such loop adds 55 to 150 bytes of code, so an `@assert_fact(code_bytes ...)` near its limit can need a new number.
  - `--simd=scalar` turns this off. It used to have no effect. `--proof-opt=off`, `--tape` and `--instrument=counts` keep one element at a time too.
  - `--proof-opt=count` prints a second line, with the number of loops that got this code.
- macOS programs built by the self-hosted package compiler with `kuda build --platform=darwin/arm64 -o` call functions of `libSystem.B.dylib` instead of the kernel. Apple does not promise to keep the numbers of kernel calls, so an update of macOS could break a program. Build existing macOS programs again. See "How a program calls macOS" in `kudac/standalone/README.md`.
  - Results, error numbers, messages and exit statuses are the same.
  - A program is 16 KiB larger, for example 33,320 instead of 16,680 bytes, and starts 0.03 to 0.07 ms later.
  - `@budget(stack = ...)` and `stack_bytes_max` do not count the stack that a function of `libSystem` uses.
  - `scripts/test_kudac_darwin.kd` checks the names that a program imports and refuses any instruction that enters the kernel. It has two more test programs, for files and for child processes.
- macOS programs built by the self-hosted package compiler with `--platform=darwin/arm64` run faster. On one Apple Silicon Mac a prime sieve takes 105 ms instead of 653 ms, recursive Fibonacci 37 ms instead of 266 ms, an FNV hash 192 ms instead of 714 ms, a matrix multiplication 19 ms instead of 124 ms, and the compiler compiles itself in 396 ms instead of 2,715 ms. Output for Linux/amd64 and Linux/arm64 is unchanged. See "Speed of macOS programs" in `kudac/standalone/README.md`.
  - Scalar locals live in registers, scalar arguments and results travel in registers, a function gets only the stack frame that it needs, proven index and division checks are left out, and small functions are expanded at their calls. Checks that can fail keep their message, line and exit status.
  - `--pgo` and `--proof-opt` now work for macOS programs. They used to have no effect there.
  - `@assert_fact` and `@budget(stack = ...)` measure the new code when you build for macOS. Most frames, code sizes and numbers of checks are smaller, so an assertion such as `frame_bytes == 128` can need a new number.
  - `scripts/test_kudac_darwin.kd` takes a folder as a second argument and then runs fourteen test programs on the machine it runs on, for example on a Mac.
- macOS programs built by the self-hosted package compiler with `--platform=darwin/arm64` get vector code for the same three loops as Linux/amd64: fill, copy and compare (`sum` is retired per ADR-0013). On one Apple Silicon Mac these loops take 4% to 9% of their previous time with 1 MiB of `u8`, and a prime sieve 83 ms instead of 100 ms. A program gives the same results, messages and exit statuses as before. Output for Linux/amd64 and Linux/arm64 is unchanged. See "Loops that handle 16 bytes per step" and "Speed of macOS programs" in `kudac/standalone/README.md`.
  - A fill and a copy handle 32 bytes per step, and compare handles 16 (staying scalar below 64 bytes per ADR-0015).
  - Each such loop adds 56 to 160 bytes of code to a macOS program, so an `@assert_fact(code_bytes ...)` near its limit can need a new number.
  - `--simd=scalar` and `--proof-opt=off` turn this off for macOS too, and `--proof-opt=count` prints the number of these loops.
  - `scripts/test_kudac_vector.kd` takes a folder as a second argument. On Linux/amd64 it writes the results of its programs there, and on a Mac it compares its own with them.
- Linux/arm64 programs built by the self-hosted package compiler use the code generator of the macOS programs: scalar locals, arguments and results in registers, frames of the size that a function needs, proven checks left out, small functions expanded at their calls, and 16 or 32 bytes per step in loops that fill, copy or compare. They used to keep every local on the stack. A prime sieve has 2,980 bytes instead of 7,868, the DeltaDB server 264,484 instead of 694,708, and the compiler 4.5 MB instead of 7.4 MB. We ran these programs in an emulator only, so we have no times. Output for Linux/amd64 is unchanged. See "Build for Linux on arm64" in `kudac/standalone/README.md`.
  - `--proof-opt`, `--pgo` and the effect of `--simd=scalar` on loops now work for Linux/arm64. They used to have no effect there.
  - `@assert_fact` and `@budget(stack = ...)` measure the new code when you build for Linux/arm64. Most frames, code sizes and numbers of checks are smaller, so an assertion such as `frame_bytes == 128` can need a new number.
  - Set `KUDA_ARM64_RUNNER` to the path of an emulator, and the codegen, vector, collections and darwin suites also run their programs for Linux/arm64. The new suite `scripts/test_kudac_arm64.kd` compares fixed programs and 600 generated ones on both Linux platforms.
- The self-hosted compiler keeps two instances of a generic type apart. A program that mixed them, for example by passing a `&Pos<World>` where a `&Pos<View>` is expected, used to build. It now stops, and the message names both types.
- The self-hosted compiler rejects an operator on a struct, such as `pos + 8`, `-pos` or `ready && pos`. Some of these programs used to build and compute wrong values.
- The self-hosted compiler requires a reference for a `&T` or `&mut T` parameter. A number, a reference to another type, and `&x` for a `&mut` parameter now stop with `KD2015`, and the message names both types. Such a program used to build. With a number it stopped with a memory fault or read other bytes, and with `&x` the function changed a value that its caller lent for reading. `&mut x` is still accepted for a `&T` parameter. See "Arguments for reference parameters" in `kudac/standalone/README.md`.
- `kuda check` and `kuda build` in the self-hosted compiler refuse a program that changes a value which it holds for reading only. Such a program used to build and change the value. See "Stores through something held for reading only" in `kudac/standalone/README.md`.
  - `KD3005` reports a store through a `&T`, to an element of a `[]T` or a `str`, and to a `let`, a parameter or a loop variable or a part of it. It also reports `&mut x` for any of these, and an array in a `let` that is passed as `[]mut T`.
  - `KD2015` reports a `[]T` where a `[]mut T` is expected, a method with a `&mut` receiver on a read-only value, and `&i64` for an atomic store. `[]mut T` is still accepted for `[]T`. Messages now write `[]mut T` for a writable slice.
  - To allow a store, use `var`, `mut` before the name of a parameter, `&mut T` or `[]mut T`. A parameter of type `&mut T` or `[]mut T` can still take another reference.
  - The Go-based compiler accepts some of these programs. The README lists them.
- Parentheses around the target of a store no longer hide it from the self-hosted checker. `(n) = 1` now gets `KD3306`, `KD3007` and `KD2402` where `n = 1` gets them. These programs used to build.
- `kuda lsp` in the self-hosted compiler checks a document together with the other `.kd` files of its package, read from disk. A name or a type that another file of the package defines no longer gets `KD2002` or `KD2005`. A check now takes time in proportion to the size of the package: about 90 ms for a 459 KB package on one x86-64 host.
  - A folder is a package under the rule of the lenses. In a folder of scripts, each document is still checked alone.
  - If another file does not parse or cannot be read, or the other files are larger than 1,048,576 bytes, the document is checked alone without `KD2002` and `KD2005`.

### Added

- `kuda build --mir` in the self-hosted compiler compiles functions through an intermediate form in static single assignment form, for Linux/amd64 and Linux/arm64. It is off by default, and a build without the flag produces the same bytes as before. A program built with it prints the same text, stops at the same checks and ends with the same status. See "Compile through the intermediate form" in `kudac/standalone/README.md`.
  - Of the compiler's own 2,754 functions 99.4% go through it, and of the 467 functions of the database server DeltaDB 86.9%. A function that uses parallel branches, channels, an arena, the network, atomics or vector values takes the direct path.
  - On one Intel Core Ultra 9 285 host a matrix multiplication takes 12 ms instead of 17 ms, recursive Fibonacci 38 ms instead of 34 ms, and a prime sieve and an FNV hash take the same time. The compiler builds its source in 983 ms instead of 1,107 ms when it is built with `--mir`, and 11 to 16 percent less time in three sets of 15 runs. A loop that copies, sums or compares 1 MiB of bytes takes 7 to 24 times as long, because the form has no vector code for it yet.
  - `--mir=count` prints how many functions went through it and why the others did not. `--mir=print` writes the form as text, `--mir=verify` checks it after each pass, and `--mir=check:FILE` checks a text.
  - New suite `scripts/test_kudac_mir.kd`. It builds the programs of the codegen, vector and arm64 suites and 600 generated programs with and without `--mir` and compares what they print. With `KUDA_ARM64_RUNNER` set it runs the programs for Linux/arm64 too.
- `kuda cell-run <program> [arguments]` in the self-hosted compiler starts a program built with `--seal` in a sandbox on Linux/amd64. Only the retired Go-based compiler had a command with this name, and that one took a source file.
  - The limits come from the `uses` row of `main`. The program sees its own file and the folders that you name with `--ro` and `--rw`. It has no network without `/net`, no environment without `/env` and no input without `/io/stdin`. A flag that asks for more than `main` declares stops the command with status 2.
  - The program runs in new user, mount, PID, IPC and UTS namespaces, and in a network namespace unless it declares `/net`. Landlock limits its files, it has no capabilities and a session of its own, so it cannot put input into the terminal, and its own seccomp filter stays in force. If a step of the setup fails, the program does not start and the status is 71.
  - `--allow-weaker` starts the program on a kernel without user namespaces or Landlock ABI 3 and prints what is missing.
  - The start takes about 2 ms more than without the sandbox. See "Run a sealed program in a sandbox" in `kudac/standalone/README.md`.
- `kuda build --seal` also writes the text of `<output>.seal.json` into the program, as an ELF section named `.kuda.seal` that the kernel does not load. The file grows by the size of that text and about 220 bytes. `cell-run` reads only this copy, so an old `.seal.json` beside a newer program has no effect. A build without `--seal` gives the same bytes as before.
- `std.https` fetches a file over HTTPS in a program built by the self-hosted compiler, and `std.tls` is a TLS 1.3 client for a connected socket. Both are written in Kuda and start no other program. Nobody outside this project has reviewed this code. See "Fetch a file over HTTPS" in `kudac/standalone/README.md`.
  - The client refuses a server unless its whole certificate chain verifies: the signatures, the dates, the host name, the rights of each issuer, and a root in `/etc/ssl/certs/ca-certificates.crt`. Nothing turns a check off.
  - It supports X25519, `TLS_CHACHA20_POLY1305_SHA256`, ECDSA with P-256 and P-384, and RSA with 2048 to 4096 bits. It refuses every other algorithm, extension and message. It has no TLS 1.2, no AES, no check for revoked certificates and no IPv6.
  - The parts are packages too: `std.x509`, `std.x25519`, `std.aead`, `std.ec`, `std.rsa`, `std.sha512` and `std.bigmod`.
  - It runs on Linux. macOS has no trust store that it can read, so `x509.SystemRoots` fails there.
- `kuda get <module>@<version> --archive <file.tar.gz>` in the self-hosted compiler installs a module from an archive on the disk, for a machine without a network.
  - An archive from the network or from the disk may be hostile. `kuda get` refuses a path or a link that leaves the module, a hard link, a device, a `.git` folder, a backslash in a path and a damaged file, removes what it has unpacked and stops with status 1.
  - An archive may have 256 MiB, 1 GiB unpacked, 100 times its size unpacked after the first 16 MiB, 100,000 entries, 128 folders in each other and 4,096 symbolic links.
- `std.flate` unpacks gzip files and DEFLATE data, and `std.tar` reads tar archives in the ustar, pax and GNU formats. Both work on pieces and have a fixed size in memory. The new suite `scripts/test_kudac_archive.kd` has 162 cases for them and for `kuda get`. See "Bundled libraries" in `kudac/standalone/README.md`.
- `import std.collections` works in programs built by the self-hosted compiler. The maps, sets, vectors, rings, heaps, slabs and lists of the module print the same as with the Go-based compiler in the 16 programs for it in `scripts/test_kudac_collections.kd`. The self-hosted compiler used to stop with `KD2415` at the first trait. For this it now builds these forms, which `kuda check` used to accept and `kuda build` refused with `KD2415`. See "Generic types and functions" in `kudac/standalone/README.md`.
  - `trait` and `impl Trait for Type` for structs, enums, numbers, `bool` and `str`, and bounds such as `T: Area + Named`. A call goes directly to the method of the type. A type argument without an `impl` stops the build with `KD2802`, and the message names the type and the trait: `type bool does not satisfy trait bound TableKey`.
  - `const` parameters, as in `struct Ring<T, const N: usize>`, with a number, a constant or another const parameter as the argument. `@requires(N >= 1)` on a struct is checked for each type (`KD2906`).
  - Two structs with one name and a different number of parameters.
  - `type Table = collections.Map<str, u32>`, the type `isize`, and `@at(T, buffer)` on an array of bytes.
  - Not included: a method body in a trait, traits, trait methods, `impl` blocks and aliases with type parameters, and `impl` blocks for `u64` and `usize` with different methods. Each stops the build with `KD2415` and its own text.
- `import std.pqc` works in programs built by the self-hosted compiler, except for `IvF64Add`, `IvF64Sub` and `IvF64Mul`, which stop the build with `KD2415`. The compiler does not verify `@constant_time`.
- `@realtime(max_stack = 4KiB, alloc = 0)` before a function is verified by the self-hosted `kuda check`, `build`, `run`, `test` and `facts`. The function and everything that it can call must fit the stack, take no memory from an arena, make no blocking system call and use no channel, `par`, `alt`, network call or `os.exit`. The attribute used to be ignored, so a program that breaks its own promise used to build and now stops. See "Verify a realtime function" in `kudac/standalone/README.md`.
  - The message names the function and the calls from it to the cause: `KD3405 mix is @realtime but can block in the system call write: mix -> log -> system.printText`. `KD8003` reports the stack in bytes, or a recursive call.
  - `KD3406` reports an attribute that the compiler cannot verify, such as `@realtime(deadline = 2ms)` or `alloc = 4KiB`.
  - Only `clock_gettime` and `getpid` are allowed as system calls. The README lists the 44 calls that are refused.
  - The attribute changes no byte of a program that passes. It works for Linux on amd64 and arm64 and for macOS.
  - The Go-based compiler does not read the arguments: `max_stack` sets no limit there, and it takes the stack limit from `@budget(stack = ...)`.
- Generic functions in the self-hosted compiler infer their type arguments from struct parameters such as `Box<T>`, from references and slices of them, and from the type that the call must produce. Calls that passed a generic struct by value used to stop with `missing type argument`.
  - A type parameter can appear in no field, so `Pos<World>` and `Pos<View>` can be different types with one layout. See "Phantom type parameters" in section 5.1 of `docs/SPEC.md`.
  - Methods on generic structs can use the parameters of the receiver, as in `func (b: Box<T>) Get() -> T`.
  - `kuda check` reports a mismatch between two instances as `KD2015` and names both types, also for a generic type from an imported package. It reports a parameter that it cannot infer as `KD2503`.
- `std.space` in the self-hosted compiler defines positions, directions, transforms and colours whose types name their space. Mixing two spaces does not build. Blending is defined for linear colours only. The Go-based toolchain does not include this module yet.
- `kuda build` in the self-hosted compiler compiles typed errors: `T ! E`, `T ! (A | B)`, `fail E.Variant`, `?` into a wider set, and `match` on a result. Until now `kuda check` accepted these programs and `kuda build` stopped. See "Typed errors" in `kudac/standalone/README.md`.
  - Error enums can come from other packages, and their variants can carry data.
  - `match` also works on an untyped `!T` result, with the arm `.Errno(code)`.
  - A `main` that returns a typed error exits with the position of the error type in its set.
  - `.context()` traces are not supported in a package build, which stops with a message.
- `kuda build --seal` in the self-hosted compiler makes a Linux/amd64 program that installs a seccomp filter before `main` runs. The filter allows only the system calls that the compiler emitted for that program. Any other call kills the process.
  - A program whose `main` declares no write access to `/fs` also denies itself file writes with Landlock (Linux 6.2 or later). `--seal=seccomp` omits this step.
  - The build writes the capability rows, operations and allowed system calls to `<output>.seal.json`.
  - `--seal-deny=name,...` removes system calls from the list.
  - A build without `--seal` produces the same bytes as before. See "Seal a program" in `kudac/standalone/README.md`.
- `kuda build --platform=darwin/arm64` in the self-hosted compiler makes programs for macOS on Apple Silicon. The compiler writes the Mach-O file and its ad-hoc signature itself, on Linux or on a Mac.
  - Files, child processes, standard input, clocks, `kuda run` and `kuda test` work, and the compiler builds itself on a Mac.
  - `--seal` and `--instrument=counts` stop the build. The message names the feature and the platform.
  - `kuda targets` lists the platforms and what each one leaves out.
  - Output for Linux/amd64 and Linux/arm64 is unchanged. See "Build for macOS on Apple Silicon" in `kudac/standalone/README.md`.
- `par`, channels, `alt` and `net` work in macOS programs built by the self-hosted package compiler with `kuda build --platform=darwin/arm64 -o`. Such a program used to stop the build with `KD2415`. Tasks run in the order of Linux, and error numbers, addresses and the bits of `net.poll` are those of Linux. See "Tasks and the network on macOS" in `kudac/standalone/README.md`.
  - Threads come from `libSystem`. A thread without work waits in `kevent`. A program with tasks and one thread imports two functions more than before, and one with `net` also the functions for sockets. A program without tasks keeps its bytes.
  - A write to a closed connection returns an error. It does not end the program with SIGPIPE.
  - `net.close` ends the waits of all tasks for that connection with error 9, also on other threads.
  - The new suite `scripts/test_kudac_darwin_tasks.kd` runs 22 checks on Linux/amd64. On a Mac it runs the same programs, each one 20 times, and compares the results.
  - Output for Linux/amd64 and Linux/arm64 is unchanged.
- `kuda build --tape` in the self-hosted compiler makes a program that can record a run and replay it.
  - With `KUDA_RECORD=<file>` the program runs normally and writes the result of each system call to a new file. With `KUDA_REPLAY=<file>` it repeats the run from that file: same output, same exit status. The clock, environment, arguments, files, standard input and child results come from the file. A replay changes no file and starts no process.
  - A replay that asks for something else, and a tape that was cut or changed, stop the program with a message and status 72.
  - Programs that use `par`, `chan`, `alt` and `net` replay too, so a server can record a session with its clients and repeat it without them and without a network. A tape build runs all branches on one thread, whatever `@budget(threads = N)` says.
  - `kuda tape list <file>` prints the system calls on a tape. `kuda tape diff <a> <b>` prints the first call in which two tapes differ, and exits with status 1 if there is one. Both report a damaged tape with status 2.
  - `--tape` works with `--seal`. The manifest then also lists the calls that the recorder makes itself, and says so.
  - Programs that use `proc.exec` are refused at build time.
  - A replay can show where the program is. `KUDA_REPLAY_UNTIL=<n>` stops before event `n`, and `KUDA_REPLAY_BREAK=<file>:<line>[:<count>]` stops at a line that makes a call. A stop prints the file, line and function, the callers, the `par` branch and the simple locals, and exits with status 73. `KUDA_REPLAY_TRACE=<file>` writes the place of every event. A divergence and a failed check print the place and the callers too. This makes a tape build about 20 KB larger, plus 9 to 12 bytes for each call in the source. See "Look inside a replay" in `kudac/standalone/README.md`.
  - A build without `--tape` produces the same bytes as before. See "Record and replay a program" in `kudac/standalone/README.md`.
- A tape from `kuda build --tape` replays on another platform. A tape recorded on Linux/amd64 replays with the same program built for Linux/arm64 and for macOS on Apple Silicon, with the same output and exit status, and so does a tape from Linux/arm64. `--tape` used to stop the build for both platforms. See "Replay on another platform" in `kudac/standalone/README.md`.
  - Programs for Linux/arm64 record too. Programs for macOS only replay: `KUDA_RECORD` stops them with status 72 and a message.
  - `KUDA_REPLAY_BREAK`, `KUDA_REPLAY_UNTIL` and `KUDA_REPLAY_TRACE` work on all three platforms and print the same places and values. Only addresses differ.
  - `os.arm64()` and `os.darwin()` give the platform of the recording in a tape build.
  - The format has version 2, with the platform in the header. A tape is 8 bytes larger. Tapes of version 1 still replay, on all three platforms, and `kuda tape` still reads them. A program that an earlier compiler built cannot replay version 2 and says so. A tape from an unknown platform stops the replay with status 72.
  - `kuda tape list` prints the platform in its last line, before `exit=`. A script that reads this line needs a look. `kuda tape diff` compares tapes of different platforms and versions.
  - A Linux/amd64 program with `--tape` is about 2 KB larger. A program without `--tape` keeps its bytes on all platforms.
  - New suite `scripts/test_kudac_tape_cross.kd`. With `KUDA_ARM64_RUNNER` set, it and the tape and where suites also run their programs for Linux/arm64.
- `kuda facts <package>` in the self-hosted compiler prints what each function costs: bytes of code, frame and deepest stack, direct calls, run-time checks, loops, use of an arena and the system calls that it can reach. It writes no file. See "See what each function costs" in `kudac/standalone/README.md`.
  - `kuda build --facts` writes the same numbers to `<output>.facts.json`. The program is the same as without the option.
  - `@assert_fact(frame_bytes <= 64)` before a function stops `kuda build` and `kuda run` with `KD3403` when the measured value is another. `KD3404` reports an assertion that the compiler cannot check. Until now a package build ignored all of these except `fused`, so a source with an assertion such as `vectorized == true` that used to build now stops.
  - `kuda lsp` answers `textDocument/codeLens` with these costs above each function of a saved document.
- `kuda test --fn Name` runs only the tests that reach the function `Name`. `kuda test --changed` runs only the tests whose code changed since they last passed, using digests in `.kuda/test-digests`.
- `kuda build --pgo=<file>` in the self-hosted package compiler reads a report from `--instrument=counts` and uses the measured loop counts to choose which locals get registers on Linux/amd64. It rejects a file that is not a counts report with `KD3402`.
- `kuda lint --strict` in the self-hosted toolchain reports three one-spelling rules: `KD7015` (`x = x + y`), `KD7016` (`module` as the package clause) and `KD7017` (`{name}` in a string outside a print call). Plain `kuda lint` is unchanged.
- The self-hosted `kuda` binary now serves `kuda lsp` and `kuda mcp` itself. Both use standard input and output and take no options. See "Serve an editor or an agent" in `kudac/standalone/README.md`.
  - `kuda lsp` publishes diagnostics and answers hover, document symbol and formatting requests. It accepts incremental changes and holds 128 documents of up to 262,144 bytes each. It publishes `KD1000` for a document that it cannot check completely.
  - `kuda mcp` offers `kuda_check`, `kuda_lint`, `kuda_fmt`, `kuda_verify`, `kuda_symbols` and `kuda_api`, and answers `ping`.
- The VS Code extension works with the self-hosted `kuda lsp`. It now registers only the features that the server announces. It used to stop during activation when the server had no completion. Nothing changes with the Go-based server.
- `@deprecated("message")` marks a function that has a replacement. The self-hosted tools report each call as `KD7018` with the message. `kuda lint file.kd` covers one file and fails only with `--strict`. `kuda check <dir>` covers the package and its imports, as warnings that keep the exit status. See section 3.6 of `docs/SPEC.md`.
- Standard library functions that return an optional instead of `-1`, `0`, `text.Bad()` or an invalid date. The old names keep their behavior and are marked `@deprecated`.
  - `std.text`: `FindByte`, `FindLastByte`, `Find`, `FormatU64`, `FormatI64`, `FormatHexU64`, `FormatF64`, `EncodeBase64`, `DecodeBase64`, `EncodeBase64Url`, `DecodeBase64Url`, `EscapeHtml`, `EncodeUrl`, `DecodeUrl`, `DecodeForm`. The free builder functions such as `AppendStr` are deprecated for the `StringBuilder` methods.
  - `std.sort`: `Search`.
  - `std.path`: `JoinInto`, `CleanInto`.
  - `std.time`: `CivilDate.Days`, `DateFromDays`, `CivilDate.FormatISO`, `Instant.FormatRFC3339`.
- Standard library functions that read input name the cause of a failure in a typed error, `T ! E`. Pass it on with `?`, or name each cause in a `match`. `stdlib/README.md` has the rule that decides between an optional and a typed error.
  - `std.text`: `ParseUint`, `ParseInt`, `ParseHex` and `ParseFloat` fail with `NumberErr`, `NextCodepoint` with `Utf8Err`, and `FromBase64`, `FromBase64Url`, `FromUrl` and `FromForm` with `CodecErr`.
  - `std.json`: `ReadString`, `ReadBool`, `ReadI64`, `ReadValue` and `Field` fail with `JsonErr`, which holds the offset. `JsonText` returns the finished text of a writer.
  - `std.path`: `Normalize`. `std.time`: `ParseDate`, `ParseTimestamp`, `ParseInstant`.
  - `std.decimal`: `Dec64.Add`, `Dec64.Sub`, `Fee`, `Discount` and `Share` report different scales, overflow and a division into no parts. The older functions wrap or return 0.
  - `std.wire`: `CheckGsxmHeader`, `CheckCellbinHeader`, `DecodeUvarint`, `ByteReader.Check` and `ByteWriter.Written`. `EncodeUvarint` returns an optional.
  - `std.http`: `Receive`, `Decode`, `Range`, `QueryValue`, `FormValue` and `Listener.AcceptClient`. `std.http` programs that parse a request now build with the self-hosted compiler. They used to stop with `expected identifier`.
  - The 36 functions that these replace keep their behavior and are marked `@deprecated`. Five of them, `DecodeBase64`, `DecodeBase64Url`, `DecodeUrl`, `DecodeForm` and `path.CleanInto`, are themselves new in this release.
- `kuda build --io=uring` in the self-hosted compiler makes a Linux/amd64 program whose tasks do network operations and wait for the disk through io_uring. The source stays the same. An echo server with a task for each of 64 connections answers 331,000 requests per second on one thread instead of 245,000, with 0.04 system calls for each request instead of 3.9. One connection, `net.poll` loops and writes that wait for one disk flush after the other gain nothing.
  - Such a program can have 4,096 tasks at the same time instead of 128, and `net.listen` asks for a queue of 4,096 connections instead of 128.
  - `net.close` ends the operations of other tasks on that connection with error 9, also when they run on another thread.
  - The program needs Linux 6.1 or later. If the kernel or a filter refuses the rings, it waits with `ppoll` and gives the same results.
  - `--seal` works with the flag: the kernel holds a list of allowed operations for each ring, the program cannot make another ring, and the manifest has the list as `ring_operations`. A sealed program also has its rings under `kuda cell-run`. `--tape`, Linux/arm64 and macOS are refused with a message.
  - A build without the flag, or with `--io=poll`, produces the same bytes as before. See "Serve many connections with io_uring" in `kudac/standalone/README.md`.

### Fixed

- A `match` of numbers used inside a condition could give a wrong answer without a message. The condition made the `match` a `bool`, so `if -(match i { 0 => 300i16, 1 => 7i16, _ => 500i16, }) < -100i16` was true for `i = 1`, where `-7 < -100` is false. Both value and result `match` expressions now drop a `bool` hint when consumed by a comparison, arithmetic, unary numeric, or postfix operator, while keeping `bool` inference when the `match` itself must be a `bool`. A `match` of numbers that is itself the whole condition is still refused with `KD2020`.
- Programs for macOS (`darwin/arm64`) could compute a wrong number without a message. `min`, `max`, `math.sqrt`, a cast of a float to an integer of 4 bytes or less, and `simd.sat_mul` on 64-bit lanes used the registers x9 and x10 for their own work, and those registers can hold another value of the same expression. Example: `max(a, b * c) - min(a + b, c)` with 1.5, 2.0 and 4.0 as the parameters of a function gave 8.0, and the right result is 4.5. These operations now use x16 and x17. Rebuild macOS programs that use them.
- A `match` on a result inside a condition has the type of its arms in the self-hosted compiler, as a `match` of numbers has. It had the type `bool`, so `if (match half(600) { Result.Ok(v) => v, .Errno(e) => 1u16, }) < 256u16` compared one byte and was true for 300. A build with `--mir` was right.
- A program that uses the network only through a bundled library, such as `std.http`, runs when built by the self-hosted compiler. It used to build and then stop at its first call with `kuda: invalid scheduler operation`, unless it named `net`, `par`, `chan` or `alt` itself.
- Float literals in the self-hosted compiler are the nearest value of their type. The compiler now finds the bits while it builds, with whole-number arithmetic, and the program loads them. Before, the program divided the digits by a power of ten at run time.
  - A literal with 17 or more significant digits could be one unit in the last place off: `1.7976931348623157` and `9007199254740993.0` were.
  - A literal whose digits reach 2^63 was a wrong number, with no message: `9300000000000000000.0`, `1.5e-18` and `1.9082149292705877e-10`, which `std.math` uses.
  - A decimal exponent above 18 was refused. Every exponent that the type holds is now accepted, so `IvF64Add`, `IvF64Sub` and `IvF64Mul` of `std.pqc` build.
  - A literal in an `f32` place is rounded once, to `f32`, instead of to `f64` and then to `f32`.
- `u64` values convert to and from `f64` and `f32` as unsigned numbers in the self-hosted compiler, on amd64 and arm64. A `u64` from 2^63 used to convert as a negative number, and a float from 2^63 gave 2^63. For 18,000,000,000,000,000,000, `((x as f64) / 2.0) as u64` gave 18,223,372,036,854,775,808 and now gives 9,000,000,000,000,000,000.
- A failed check in a Linux/arm64 program from a package build prints its file, line and cause, as on Linux/amd64. It used to end with status 70 and no message. A stack overflow in a `par` branch and a worker thread that does not start print their messages too, and `kuda test` names the condition that failed.
- The self-hosted compiler builds binary literals such as `0b101`. It refused them with `KD2415`.
- In programs built by the self-hosted compiler, `==` and `!=` on two slices compare every element. They used to compare as many bytes as the slices had elements, so two `[]u32` of four elements that differed in the second, third or last element were equal. Linux/amd64, Linux/arm64 and macOS programs had this fault. Slices of `u8` and `str` were not affected. See "Comparisons of slices and text" in `kudac/standalone/README.md`.
  - `kuda check` and `kuda build` refuse a slice or a `str` compared with a number, a `bool` or an array, and slices of two element types, with `KD2015`. These programs used to build and stop with a memory fault, or give a wrong answer.
  - Slices of structs, floats, arrays and slices have no `==` or `!=`, and the message says to compare the elements in a loop. They used to compare bytes.
  - A `match` on a slice follows the same rules.
  - The Go-based compiler still has the old behavior.
- The self-hosted compiler refuses three more programs that used to build and give a wrong value. See "Rules that reject a silent zero" in `kudac/standalone/README.md`.
  - A value as the last expression of a function, such as `func f() -> i32 { 5 }`, stops the build with `KD2415` and the text `write return before it`. The function used to return 0. The Go-based compiler returns the value.
  - A float stored into an integer without a cast, such as `let n: i32 = m` with `m: f64`, stops with `KD2402`. It used to drop the fraction. The Go-based compiler refuses it with `KD2015`.
  - A struct, an array, an optional or a result as an argument of `println` stops with `KD2015`. It used to print an address.
- `kuda build` in the self-hosted compiler gave three wrong results without a message. Each one now agrees with the Go-based compiler. See "Match patterns and lines that start with an operator" in `kudac/standalone/README.md`.
  - Alternatives in a `match` on a number: `1 | 2 => 10` was read as the pattern 3, so the arm was taken for 3 and never for 1 or 2.
  - A `match` on text or bytes compared addresses, so an arm such as `"ab" => 1` was never taken. It now compares the content. The Go-based compiler does not build this form.
  - A line that starts with a binary operator ended the statement before it: after `let sum = a` and a line `+ b`, `sum` was `a`. The line now continues the expression. A line such as `*p = 7` still starts a statement.
  - A `match` pattern of another type than the value now stops the build with `KD2015`, and a `match` on a struct, an array or an optional with `KD2415`.
- `kuda build` in the self-hosted compiler refuses `fail E.Variant` in an untyped `-> !T` function (`KD3210`). It used to store the number of the variant, so the first variant, number 0, returned success. Name the enum in the result type instead: `-> T ! E`. The build also refuses `fail` with text or another value that is not a number.
- `kuda check` in the self-hosted compiler finds error mistakes that it used to accept:
  - a `match` on an untyped `!T` result that misses a case (`KD3201`),
  - an arm that can never match, such as a variant of an enum outside the set (`KD3206`), and an unknown variant in an arm (`KD2302`),
  - `?` on a system call in a function whose error set has no `Errno` (`KD3202`),
  - `fail` with a variable of a type outside the set (`KD3210`).
- `kuda check` in the self-hosted compiler no longer reports `KD3210` for `fail r.err` with `Errno` in the set, or for `fail` with an enum from another package. `kuda test` no longer reports `KD3202` for `?` on a typed result in a `test` block.
- Package-level text, bytes and float constants and variables in the self-hosted compiler now hold their value. Before, `const greeting: str = "hello"` crashed the program when it was printed, `const greeting = "hello"` read as `0`, `const half: f64 = 0.5` held the integer `5`, and `const magic: []u8 = b"KUDA"` did not build. See "Constants and float output" in `kudac/standalone/README.md`.
- `println` and the other print calls in the self-hosted compiler now write a float as its whole part and six decimal places, the format of the Go-based compiler. Before, they wrote the 64 bits of the float as an integer: `println(0.5)` printed `4602678819172646912`.
- A method call on a number or an enum value that is not in a variable, such as `five().twice()` or `Color.Green.name()` for a method with a `&` receiver, works in programs built by the self-hosted compiler. The program used to stop with a memory fault.
- In programs built by the self-hosted compiler, `p[i]` with `let p = (&x) as *u8` reaches every byte of `x`. Every index above 0 used to stop the program with status 70. An index at or above the size of `x` still does.

## [0.14.0] - 2026-12-27

Go-style module-path imports, `std/http` standard library module (clean Go:Kuda :: GoSX:Shimu boundary), canonical grouped `import (...)` formatting, and C23/`kudac` compiler fixes.

### Added

- **Standard HTTP/1.1 Library (`stdlib/http.kd` -> `import "std/http"`)**:
  - Self-contained zero-allocation HTTP/1.1 module (now `17` `std.*` modules): `Method` enum, `Message`, `ParseWire`, `ReadReq`, `Request`/`ReadRequest`/`Parse`/`ParseRequest` receiver methods, `Response` receiver methods (auto-suppressing bodies on `HEAD`), `ChunkWriter`, `Listener` (`Bind`, `Accept`, `LocalPort`, `Close`), `ByteSpan`/`ByteRange` (RFC 9110), `Header`, `AcceptsEncoding`, `Cookie`, `Query`, `FormField`, `Param1`/`Param2First`/`Param2Second`, `EscapeHTML`, `StreamFile`, `NowSeconds`, `NowMillis`.
  - Baseline security headers with zero hardcoded CORS origins and zero framework-specific auth/CSRF/routing magic.
- **Go-Style Module-Path Imports (`pkg/manifest.go`, `pkg/resolver.go`, `frontend/`)**:
  - Support `[package].module` in `kuda.toml` (auto-deriving `name` from the last path segment when omitted).
  - Resolve quoted module-path imports (`"std/text"`, `"github.com/org/repo/pkg"`, `"github.com/org/dep/sub"`) with short package declarations (`pkg server`), preserving `KD5004` `internal/` visibility, symlink containment, and `KD5003` rejection of relative/absolute/backslash paths.
  - Updated `frontend/fmt.go` to emit contiguous `>= 2` imports as Go-style grouped `import ( ... )` blocks idempotently.
  - Added pure-Kuda regression suite `scripts/test_v014_fixes.kd`.

### Fixed

- Fixed niche optional coalescing (`??`) on `?[]u8` and pointer/reference optionals in `emit/c23` (`FieldGet` now handles `isNicheOptional`).
- Fixed struct dereference stores (`*out = next`) emitting invalid casts / `kd_kd_anon` in `emit/c23` (`MemStore` uses `s.Val.Type()`).
- Fixed `kudac/gtsv3.kd` ASI state reset inside `paren_depth > 0` (`return some(Struct.{ ... })`) and `kudac/fmt.kd` newline handling for nested comments after `}` (fixing `stdlib/json.kd` parity).

### Changed

- Bumped `kudaVersion` to `"0.14.0"` and `pkg.CompilerVersion` to `"kuda-0.14.0"`.
- Updated `internal/apidoc`, `kudac/mcp.kd`, and `README.md` (linking `https://kuda.m31labs.dev`).

## [0.13.0] - 2026-12-27

Pure-Kuda everywhere milestone: zero Makefiles and zero shell scripts across the repository, entity-native CRDT source merging in `kudac`, Go-style versioned and smart private module dependencies, direct native Linux ELF64 host I/O and v0.11 language feature coverage in `kudac`, CUDA PTX attention/projection kernels, and a complete README and `docs/` accuracy sweep.

### Added

- **Pure-Kuda Tooling & Entity-Native Merge**:
  - Replaced all Makefiles and shell scripts with pure KudaScript (`build.kd`, `scripts/check_policy.kd`, `scripts/bootstrap_zero_go.kd`, `scripts/release_native.kd`, `scripts/release_zero_go_tarball.kd`) (`#145`).
  - Entity-native CRDT declaration-level `entity list`, `entity diff`, and `merge` / `merge-driver` in `kudac/entity.kd` (`#146`).
  - `kudac mll-dir` section directory inspector with overlap validation (`#147`).
- **Pure-Kuda Direct Native Compiler (`kudac`)**:
  - Host I/O for native Linux ELF64 output (`scripts/test_kudac_native_io.kd`) (`#148`).
  - Triple-quoted multiline strings in native lowering (`#151`).
  - All five v0.11 language feature groups on Linux native: `i128`/`u128`, tuples and typed errors, scalar SIMD, closures and iterators, and typed `Grant` handles (`scripts/test_kudac_native_v011.kd`) (`#152`).
  - Zero-length fixed arrays and full array slices (`#153`).
- **Go-Style & Smart Private Module Dependencies (`pkg/`, `kudac/pkg.kd`, `scripts/kuda_get.kd`)**:
  - Versioned module dependencies (`shimu = "github.com/odvcencio/shimu@v0.1.0"`), `[replace]` / `$KUDA_REPLACE`, and `$KUDA_MOD_CACHE` resolution (`#157`).
  - Private module isolation via `private = true`, `[modules].private`, `$KUDA_PRIVATE` / `$GOPRIVATE`, `0700` `private/` cache, and actionable `KD5014` on cache miss (`#157`).
- **GPU / PTX & Scientific Stdlib**:
  - PTX generators for single-token decode attention (`#149`), prefill attention for head widths 64/128 (`#154`), batched 8-row KV warp decode (`#155`), and projection/Q8 cache kernels (`#156`).
  - Deterministic floating-point remainder operations in `stdlib/sci.kd` (`#150`).

### Changed

- Rewrote `README.md`, updated root governance docs (`CONTRIBUTING.md`, `ROADMAP.md`, `AGENTS.md`, `CLAUDE.md`), and swept 13 files under `docs/` to remove dead references, fix broken relative links, and align grammar/MCP/diagnostic counts (`#158`).
- Bumped `kudaVersion` to `"0.13.0"` and `pkg.CompilerVersion` to `"kuda-0.13.0"`.

### Fixed

- Preserved exact integer bits in float conversions in `kudac` (`#150`).
- Renamed reserved keyword `at` to `at_pos` in `kudac/pkg.kd`, restoring `TestSelfCompilePkgKDByPureKudac` (`#157`).
- Hardened `exp` weights in generated PTX prefill kernel (`#154`) and overflowing reciprocal handling in Q8 quantization (`#156`).

## [0.12.0] - 2026-12-27

Spartan pure-Kuda milestone release cutting ~74k net Go lines, enforcing a hard No-New-Go policy going forward, absorbing `doc`/`test`/directory `pkg` into native `kudac`, adding native `.kdm` streaming SSR, Markdown++ (`@mdpp`, `@mdpp_file`, `kuda md`), offline `kuda api` + cross-file GoDoc, Shimu web bridge conventions, and static `linux/amd64` + `linux/arm64` release tarballs.

### Added

- **Pure-Kuda Policy & Enforcement**:
  - Added hard No-New-Go rule across `AGENTS.md`, `CLAUDE.md`, `CONTRIBUTING.md`, `Makefile` (`make no-new-go`), and `scripts/check_no_new_go.sh` (zero new `.go` files and zero net Go line growth).
- **Language, Compiler & Web Tooling**:
  - Subprocess execution via `proc.run` gated behind Plan 9 `/proc:exec` capability (`#125`).
  - Synced `grammar/` editor highlights and tags with v0.11 syntax (`#126`) and added HTML/JSON syntax highlighting via `kuda highlight` (`#127`).
  - First-class Markdown++ rendering via `@mdpp`, `@mdpp_file`, and `kuda md` backed by `internal/mdppdoc` (`#128`).
  - Built-in `log.debug`/`info`/`warn`/`error` with compile-time level gating (`#131`).
  - Offline embedded `kuda api` reference (`internal/apidoc/`), cross-file GoDoc `kuda doc` (`--short`, `[Symbol]` links), LSP hover links, and MCP `kuda_api` / `kuda_doc` tools (`#135`).
  - Native `.kdm` compilation inside `pkg`/`check`, opt-in `@stream component` zero-alloc 2 KiB coalescing chunked SSR, and compile-time `@embed_bytes` / `@embed_str` intrinsics (`#138`).
  - Pure-Kuda `kudac` host absorption of `doc.kd`, `test_runner.kd`, and directory `pkg` resolution (`#139`).

### Changed

- **Spartan ~75k-Line Go Cut (`#140`)**: Retired `dsl/`, `legacy/`, `devserver/`, `scene3d/`, `examples/browser-scene/`, and Go `std/` mirrors (moving the minimal durable task journal codec to `internal/taskwire/`), reducing Go by 74,019 net lines (`+249 / -80,873`).
- Renamed `--target=c23` to `--target=bin` across `cmd/kuda` (`#134`).
- Switched browser data attributes and headers to the `shimu` prefix (`#132`).
- Elided undeclared debug prints in release builds (`#130`) and granted explicit `/io/stdout:wo` on release examples and scaffolds (`#137`).
- Bumped `kudaVersion` to `"0.12.0"` and `pkg.CompilerVersion` to `"kuda-0.12.0"`.

### Fixed

- Reported build-only frontend diagnostics, unit checks, and const checks accurately in `kuda check` and LSP (`#129`).
- Accepted tuples, grants, iterators, and SIMD vectors in `check` and updated `.kdm` highlighting (`#133`).
- Rejected malformed module declarations before emitting PTX kernels (`#136`).

## [0.11.0] - 2026-12-27

Major feature release delivering Waves 1–4 across the language, type system, optimizer, formal verifier, zero-GC web/browser runtime, PTX GPU compute, 3D/WebGPU stack, and self-hosted `kudac` compiler (144 first-parent commits, 300 total commits since `v0.10.2`).

### Added

- **Language & Type System (Waves 1–4)**:
  - Native `i128` / `u128` integers plus `mul_hi` / `mul_wide` intrinsics across all 5 backends (`c23`, `wasm32`, `gopkg`, `portable`, `js`) and `emit/abi` (`#117`).
  - Const generics `<T, N>` with arithmetic array dimensions (`[1+(N-1)/64]u64`), `{dim_sum}` generic arguments, canonical monomorphization (`ir.Specialization`), `@requires(...)` const bounds (`KD2906`), 32-bit layout overflow checks (`KD2907`), generic receiver methods, and zero-alloc `ArrayVec<T, N>`, `Ring<T, N>`, `BitSet<N>`, and `SmallVec<T, N>` (`#52`, `#87`, `#118`).
  - Portable SIMD `Vec<T, N>` / `Mask<N>` types with ordered horizontal reductions, saturating/masked ops, `--simd` target selection, and scalar fallbacks (`#119`).
  - Zero-allocation closures, composable fused iterators, and tuple destructuring (`let (a, b) = ...`, `for (k, v) in ...`) lowered cleanly before backends (`#115`).
  - Rich typed error sets, named payload variants, `guard ... else`, `errdefer`, exhaustive matching, and caller-buffered zero-alloc `.context()` traces stripped under `@realtime` (`#116`).
  - Disjoint mutable slice borrows (`split_at_mut`, `restrict`), scoped borrowed `view` structs, borrowed iteration, and owned fixed-array results (`#67`, `#104`, `#110`).
  - Typed Plan 9 `capability` interfaces, `@entry(...)` bindings, and linear 8-byte generational `Grant` handles with strict attenuation (`rw` → `ro`), transitive revocation, and fail-closed missing adapters (`#121`).
- **Verification, Math & Profiling**:
  - Full `@deterministic` zero-libm `stdlib/math.kd` (93 functions).
  - `@realtime` call-graph verifier wired into `build`/`verify`, plus `kuda profile`, `@performance`, and `pprof` support (`#10`, `#17`).
  - `--explain`, deterministic `v2` receipts, independent `verify/fusion.go` loop-fusion verifier (`KD3401`/`KD8101`/`KD8102`), and saturating worker-local counters (`--instrument=counts`, `--profile-out`) (`#122`).
  - Strict pre-/post-optimization interpreter parity (`#103`) and single-file project resolution across `build`/`check`/`run`/`verify` (`KOR-GAP-001`..`004`, `#114`).
- **Pure-Kuda Web, Networking, Crypto & Zero-JS-File Browser Runtime**:
  - Clean 16 `stdlib/` + 7 `x/` module split with `net.dial_timeout`/`write_timeout`/`shutdown`/`peer_addr`, UDP, `net.poll`, IPv6, and `rand.fill`.
  - Constant-time `stdlib/crypto.kd` and `x/web.kd` (HTTP/1.1, WebSocket, SSE, CSRF/sessions/flash, weak ETag, scoped CSS, 24-byte GSXM shared `$`-signals).
  - Pure-Kuda `.kdm` → `.kd` native SSR lowering (`--emit-kd`).
  - Deleted all hand-written `.js` files from `emit/js/` (`git ls-files 'emit/js/*.js'` empty): generated minified `@target(js)` MIR split `boot.js` (`8,161 B` raw / `3,787 B` gz-9) + lazy-loaded `gpu.js` (`10,989 B` raw / `4,607 B` gz-9) (`#123`).
- **GPU Compute (PTX), 3D/WebGPU & Self-Hosted `kudac`**:
  - 20+ CUDA PTX kernel PRs (parallel loops, reductions, `bfloat16`, `argmax`, fast `exp2`/`exp`, warp `top-k`).
  - Freestanding `x/scene3d.kd` KGPU v2 meshes, retained atlases, skinned models, rigid-body/IK geometry, and proven `slice_bounds` contracts (`#120`).
  - Native `kudac` executable backends (`cmd_native.go`) and `33/33` CLI Go oracle parity.

### Changed

- Bumped `kudaVersion` to `"0.11.0"` and `pkg.CompilerVersion` to `"kuda-0.11.0"` (invalidating stale `.kuda/cache/` entries; `kuda.buildcache.v7`).
- Updated `README.md` and `docs/SPEC.md` with verified `grammar/kuda.bin` (`30,880 B`, `1,295` states, `350` symbols, `glr_conflicts=0`), `155` `KDxxxx` diagnostic catalog count, and `ptx` target row.
- **`v1.0.0` remains held** until real external users, battle-tested production applications, and explicit maintainer sign-off.

### Verified Invariants

- `grammar/kuda.bin`: `30,880 B`, `1,295` states, `350` symbols, `0` external tokens, `glr_conflicts=0`
- `hello_cell.kd`: exact `1,280 B` (`zero_alloc=true`, `os_io=false`, `optional_runtimes=none`, `sha=fde4277400bf`)
- Diagnostic catalog: `155` documented `KDxxxx` codes (covering `147` emitted codes)
- Zero `pub` visibility keyword across all `.kd` sources

## [0.10.2] - 2026-12-26

Zero-allocation Linux `epoll` + `eventfd` netpoller integrated into the default M:N fiber scheduler, replacing the `250 µs` timer polling loop for event-driven microsecond socket wakeup.

### Changed

- **Zero-alloc Linux `epoll` + `eventfd` fiber netpoller (`emit/c23/{fiber_netpoll,fiber_sched,net_fs_runtime,runtime_header}.go`)**: Replaced the `250 µs` `kd_fiber_timeout` timer poll in `kd_net_wait_fd` with an opt-in Linux `epoll` + `eventfd` netpoller (`KD_NETPOLL_MAX_WAITERS = 256`, combined `EPOLLIN`/`EPOLLOUT` + `EPOLLONESHOT` masks, 32-bit non-zero generation tags, stack-linked overflow fallback, `CLOCK_MONOTONIC` deadlines, `kd_netpoll_cancel` on `close`, and non-Linux POSIX `poll()` preserved).
- **Strict opt-in isolation**: `FiberBudget.NetPoll = feat.needNetIO` keeps pure fiber programs free of `epoll`/`eventfd` code (`hello_cell.kd` exact `1,280 B`, `10k` fibers `41,344 B` / `42,432 B`, `allocates: null`).
- Bumped `kudaVersion` to `"0.10.2"` and `pkg.CompilerVersion` to `"kuda-0.10.2"`.
- **`v1.0.0` remains held** until real external users, battle-tested production applications, and explicit maintainer sign-off.

### Added

- **High-concurrency TCP & socketpair regression test (`emit/c23/net_fs_test.go`)**: Added `TestNetFSFiberEpollHighConcurrencyAndThroughput` (`32` simultaneous clients × `16` echoes; `workers=1` loopback TCP **`6.28 µs` / `159,197 ops/s`**, Unix socketpair **`4.00 µs` / `249,707 ops/s`**, `67/67` `allocates: null`; `workers=4` TCP **`28.96 µs` / `34,533 ops/s`**, socketpair **`14.81 µs` / `67,535 ops/s`**, `116/116` `allocates: null`).

## [0.10.1] - 2026-12-26

Patch release fixing four compiler and runtime bugs surfaced while building the pure-Kuda zero-Go `DeltaDB v0.2.0` server.

### Fixed

- **Fiber stack auto-sizing for durable `fs.*` and `net.*` (`emit/c23/runtime_header.go`)**: Automatically raises the default `FiberStackBytes` from `4,096` to `32,768` when `opts.FiberStackBytes <= 0 && (needDurableFS || needNetIO)`, preventing `KD_FIBER_STACK_CANARY` traps (`exit 75`) during durable `fs.*` calls inside default M:N fibers while keeping pure fiber stacks at `4,096 B` and `hello_cell.kd` at exact `1,280 B`.
- **Parenthesized lvalue assignment lowering (`frontend/lower.go`, `frontend/sema.go`)**: Added iterative `unwrapParens` across `AssignStmt` targets and `KD3005` immutability checks, fixing silent miscompilations for `(*x) = v`, `((*x)) += v`, `(s.f) = v`, `(arr[i]) = v`, `(arr[i]).f += v`, and `(x) = v` while continuing to reject immutable parenthesized targets with `KD3005`.
- **`str.len(s)` lowering in C23 (`emit/c23/emit.go`)**: Added `case "str.len", "str::len":` emitting `((%s).len)` (zero helper overhead, zero allocations).
- **Tail `callee()?` on `!void` functions (`emit/c23/emit.go`, `emit/wasm32/codegen.go`)**: Fixed C23 dropping the evaluated tail expression on `!void` returns (now evaluates `valStr` / `(void)(valStr)` and runs defers/channel cleanups before returning `{ .err = 0 }`), and fixed WASM32 to emit the expression, drop unused non-void values, and push `i64.const 0` (`Ok(void)`) instead of `unreachable` on implicit `!void` fallthrough.
- **Cross-target regression tests (`emit/c23/net_fs_test.go`, `frontend/v0101_regressions_test.go`)**: Added `TestFiberDefaultStackDurableFSNoCanaryTrap`, `TestV0101ParenDerefAssignAndStrLenParity`, and `TestV0101TailTryVoidAndParenIndexField` across C23, WASM32, and GoPkg.

### Changed

- Bumped `kudaVersion` to `"0.10.1"` and `pkg.CompilerVersion` to `"kuda-0.10.1"`.
- **`v1.0.0` remains held** until real external users, battle-tested production applications, and explicit maintainer sign-off.

## [0.10.0] - 2026-12-26

Pure Go capitalization visibility (removing the `pub` keyword completely), Swift `"""..."""` multi-line dedented strings, Go grouped `import`/`const`/`var`/`let (...)` declarations, Go-style flat packages with symlink-proof `internal/` enforcement, 22 capability-gated native fiber-aware `net.*` TCP sockets and durable `fs.*` FD primitives, exhaustive `.kdm` linking with typed Lean 4 axioms, **`33/33`** pure-Kuda `kudac` CLI Go oracle parity (including byte-exact `fmt`), zero-copy `gtsv3.kd` tables, reproducible zero-Go `stage0` source tarball distribution, and an expanded 8-language **`96/96`** `gotreesitter` comparison corpus.

### Breaking Changes

- **Removed `pub` Keyword — Pure Go Capitalization Visibility (`grammar/`, `frontend/`, `check/`, `pkg/`, `kdm/`, `kudac/`, `stdlib/`, `examples/`)**:
  - Uppercase first letter (`unicode.IsUpper`) exports symbols across packages; lowercase stays package-private (`main` remains the executable entry and enforces explicit `uses`).
  - `pub` is rejected as a parse error (`KD1001` in `.kd`, `KD6000` in `.kdm`).
  - Mechanically renamed `215` exported `stdlib/*.kd` functions `snake_case -> PascalCase` (`0` collisions; lowercase struct fields and compiler-builtin dot-scopes unchanged; `@export("...")` preserves explicit lowercase C/WASM/JS ABI names).
- **Go-Style Flat Package & Directory Layout (`pkg/`, `cmd/kuda/`, `examples/`)**:
  - One directory equals one package with `*_test.kd` filtered from non-test builds and mixed `pkg` declarations rejected (**`KD5005`**).
  - `FindModuleRoot` walks upward to the nearest `kuda.toml` so `kuda build`/`run`/`check ./cmd/<app>` work natively; module-rooted dotted imports only (quoted relative imports rejected with **`KD5003`**).
  - Flattened `examples/kdgrep` and `examples/workspace_demo` (removed `src/` wrappers).

### Added

- **Swift Multi-Line Strings & Go Grouped Declarations (`grammar/`, `frontend/`, `kudac/`)**:
  - Added Swift `"""..."""` multi-line string literals with closing-quote horizontal dedent, blank-line normalization, and `"{expr}"` interpolation.
  - Added Go grouped `import ( ... )`, `const ( ... )` (typed or inferred), top-level `var ( ... )`, and local `let ( ... )` / `var ( ... )` with auto-zero-initialization (`grammar/kuda.bin`: `24,885 B`, `1,084` states, `292` symbols, `glr_conflicts=0`).
- **Native Fiber-Aware `net.*` TCP & Durable `fs.*` FD Primitives (`frontend/`, `check/`, `lint/`, `emit/c23/`)**:
  - Added 22 zero-allocation capability-gated primitives (`net.{listen,local_port,accept,accept_timeout,dial,read,read_timeout,write,close}` under `/net/tcp` and `fs.{open_append,open_rw,open_ro,pread,pwrite,append,fsync,fsize,truncate,rename,sync_dir,mkdir_all,close}` under `/fs`, `KD4201` enforced identically in `frontend` and `check`, `KD7012` disk-write warning on `fs.pwrite`/`fs.append`, strict tree-shaking keeps `hello_cell.kd` at exact **`1,280 B`**).
  - Non-blocking sockets use `O_NONBLOCK`, `TCP_NODELAY`, `MSG_NOSIGNAL`/`SO_NOSIGPIPE`, monotonic deadlines, `EINTR` retry, and cooperative `250 µs` `kd_fiber_timeout` yields inside M:N fibers; durable paths reject empty, NUL-containing, or `>= 4096 B` strings (`EINVAL`).
- **Symlink-Proof `internal/` Visibility & Symbol Isolation (`pkg/resolver.go`, `frontend/diag_catalog.go`)**:
  - Compiler enforces `internal/` package visibility (**`KD5004`**) across canonical `EvalSymlinks` paths before visited-cache short-circuiting and blocks module-root symlink escapes (**`KD5003`**). Diagnostic catalog expanded to **`104/104`**.
  - Non-entry packages receive `<pkg_mangle>__<sym>` symbol isolation so distinct packages exporting identical names (`storage.Open`, `raft.Open`, `Header`) link without collision.
- **Reproducible Zero-Go `stage0` Source Tarball & 8-Language Corpus (`scripts/release_zero_go_tarball.sh`, `bootstrap/ddc/dist_test.go`, `kudac/gtsv3.kd`, `corpus/`)**:
  - Deterministic POSIX `sh` packager (`LC_ALL=C TZ=UTC0`, `gzip -n`, no timestamps/symlinks/binaries) produces a **`211,023 B`** auditable tarball that passes **`9/9`** bit-exact 3-way Diverse Double-Compiling (`ftlc == gcc == clang`, `go` blocked on `PATH` exit `127`).
  - Zero-copy `gtsv3.kd` reads dense and compressed parse rows directly from `blob: []u8` (**`-1,048,576 B` / `-1.0 MiB` `.bss`**), removing the `524K` flat-table cap and supporting real `c` (`1,088,734 B`, `2,015` states, `360` syms, `725,400` logical cells), `graphql`, and `json5` grammars alongside `json`, `ini`, `dot`, `csv`, and `kuda` (**`96/96`** exact CST/FNV-64a parity, zero root catalog import).

### Fixed

- **Pure-Kuda `kudac 0.10.0` Full Oracle Parity & Soundness (`kudac/`)**:
  - Closed all Go-vs-native discrepancies across the 33-file corpus (`17` stdlib + `16` examples): **`0`** `check`, **`0`** strict `lint`, **`0`** `verify`, and **`0`** `fmt --check` disagreements with **`33/33` byte-identical `fmt`** (idempotent, formatter `.bss -8,192 B`).
  - Closed parenthesized raw-pointer write bypass (`(*p) = 1`, `((*p)) = 1` under `/unsafe/raw:ro` -> `KD4301`), unsafe `&T` annotation promotion over raw pointers (`let q: &i64 = p; return *q` -> `KD4301`), `slice_bounds` probe for `p[0] = 1` on `[]mut u8`, `en >= st + 3` guard, and `g_sema_overflow` on `params >= 256`.
  - Updated `kudac` native CLI (`275,520 B` ELF, `114.9x` smaller than `31.66 MB` Go `kuda`, `2,364 KiB` peak RSS, `145` pure funcs `allocates: null`), Stage-2 == Stage-3 fixed point (`178,880 B`, `132/132` zero-alloc), `doc.kd` + `test_runner.kd` (`17/17` stdlib, `263` items), `kudac_lsp` (`133,952 B`, `0.091 ms` RPC), and `kudac_mcp` (`171,776 B`, `0.071 ms` RPC).
- **Composable `.kdm` Linker & Lean 4 Axioms (`kdm/{compose,client,verify}.go`)**:
  - Replaced silent fallback in `kdImportLinker` with exhaustive handling of all `35/35` `ir.Expr` and `26/26` `ir.Stmt` nodes (fail-closed on unknown nodes), reset `DataOff = 0` on cloned `ConstStr`/`ConstBytes` for clean re-interning, fixed bare `guard ... else { return }` in `@island` handlers, and emitted typed Lean 4 axioms (`Bool`, `String`, `Unit`, `Int`).
- **Soundness & Fiber Safety (`frontend/`, `check/`, `emit/c23/`)**:
  - Enforced `KD2002` undefined free calls even when imports are present (allowing only explicitly imported items/builtins/host-interop), restricted `failNonHost` `Host*` emission strictly to `TargetJS`/`TargetWasm32` host-interop and `verify`/`test` blocks, saved/restored `scope`/`mutScope`/`soaVars` on inner block exit in `check/engine.go`, preserved `[]mut T` on mutable array slices (`var buf: [64]u8; buf[0..64]`), and moved `KD_FIBER_STACK_CANARY` checking into `kd_fiber_suspend` (plus `kd_fiber_tls_ready` release/acquire guard).

### Changed

- Bumped `kudaVersion` to `"0.10.0"` and `pkg.CompilerVersion` to `"kuda-0.10.0"`.

## [0.9.0] - 2026-12-26

Semantic consistency and adoption release: zero silent compiler fallbacks with differential `kuda check` == `kuda build` parity, 98/98 7-lane cross-target behavioral parity (C23 `-O3`/`-O0`/`--proof-opt`, WASM32, GoPkg Plan 9 `.s` and pure-Go, and Typed MIR interpreter), expanded `17/17` embedded stdlib (`std.text`, `std.json`, `std.path`, `BitSet256`/`MapU64`), composable `.kdm` components with ordinary `.kd` imports, the first multi-route zero-`node_modules` Kuda-backed GoSX application (`examples/kuda_board/`), a 5-language `gotreesitter` comparison corpus, ARM64/Apple Silicon M:N work-stealing fiber portability, and native pure-Kuda `kudac` CLI, `doc`, `test_runner`, LSP 3.17, and MCP JSON-RPC servers.

### Added

- **Checker/Build Parity & Zero Silent Fallbacks (`frontend/`, `check/`)**:
  - Eliminated 9 silent `ir.TyAny`/`Host*` fallbacks across `frontend/sema.go` and `frontend/lower.go` (`failNonHost` restricts `Host*` emission strictly to host-interop contexts and `verify`/`test` simulation blocks such as `simclock`/`memfs`), adding `KD3005`, `KD2002`, `KD2004`, `KD2005`, and `KD2030` checks (diagnostic catalog now **`102/102`** with `KD6009` and `KD6010`).
  - Added differential `check/checker_build_parity_test.go` proving **`29/29`** valid corpus files and **`30/30`** negative fixtures agree cleanly between `kuda check` and `frontend.Compile` (`KD4201`, `KD2050`, `[N]T = null`, non-diverging `guard`, literal overflow, `&soa[i]`, `par for` races, immutable reassignment, unknown fields/methods).
- **7-Lane Cross-Target Behavioral Parity (`parity/`, `emit/{wasm32,gopkg}/`, `verify/miri.go`)**:
  - Added `parity/target_parity_test.go` executing 14 semantic suites (including `defer` LIFO ordering and OOB/div-zero traps) across all 7 lanes (`c23_o3_fibers_opt`, `c23_o0_unopt`, `c23_o3_proof_opt`, `wasm32_node`, `gopkg_asm`, `gopkg_purego`, `miri`): **`98/98` bit-exact**.
- **Everyday Pure-Kuda Stdlib (`stdlib/`, `14 -> 17` Modules)**:
  - Added zero-allocation `stdlib/text.kd` (`std.text`), streaming RFC 8259 `stdlib/json.kd` (`std.json`), and traversal-safe POSIX/Plan 9 `stdlib/path.kd` (`std.path`), plus expanded `stdlib/collections.kd` with `bitset_popcount`, `bitset_first_set`, and 128-slot FNV-64a tombstone `MapU64`. All 4 pass `ftlc -O3 --facts` (`allocates: null`) and match live 0-import WASM32 bit-for-bit.
- **Composable `.kdm` Components & `examples/kuda_board/` (`kdm/`, `devserver/`)**:
  - Added `.kd` module and child `.kdm` component imports (`CompileFile`/`CompileWithOptions`), single-island WASM32 `.kd` linking, scoped CSS merging, typed prop checking (`KD6010`), symlink-safe `RootDir` confinement and missing/private `.kd` rejection (`KD6009`, `13/13` fail-closed tests), and `KD6006` capability propagation across SSR, `@island`, and `derived`.
  - Added `examples/kuda_board/` (`/`, `/tasks/[id]`, `/stats`, `model.kd`, `components/task_card.kdm`, `layout.kdm`): zero `node_modules`, zero external CDNs, CSRF-protected mutations, `0.5–1.6 ms` SSR, Lean 4 + Tarjan SCC verified `@fsm` transitions, and freestanding islands **`BoardControls.wasm` (`1,752 B` / `932 B` gz)** and **`TaskFlow.wasm` (`1,501 B` / `851 B` gz)**.
- **5-Language `gotreesitter` Comparison Corpus (`corpus/`)**:
  - Added 48 real fixtures across `json`, `ini`, `dot`, and `csv` alongside 12 `examples/*.kd` files (**`60/60`** exact CST/FNV-64a parity, zero root `gotreesitter/grammars` catalog imports, `49,536 B` `allocates: null` `gtsv3.kd` ELF; `1.51x–2.31x` faster than Go on non-Kuda grammars, `0.94x–0.95x` on Kuda).
- **Native Pure-Kuda Toolchain & ARM64/macOS M:N Fibers (`kudac/`, `emit/c23/`, `cmd/kuda/`)**:
  - Added unified native `kudac/cli_main.kd` (`check`, `lint`, `fmt`, `verify`, `pkg`, `build`, `version`): **`258,432 B`** static ELF (**`121.7x` smaller** than `31.45 MB` Go `kuda`), `1.12–1.37 ms` mean latency, `2,364–2,524 KiB` peak RSS, validated across `33` corpus files (`17` stdlib + `16` examples).
  - Added zero-alloc pure-Kuda `kudac/doc.kd` (`.bss 64.0 KiB`, `17/17` stdlib / `263` `pub` items, Markdown + JSON) and `kudac/test_runner.kd` (`.bss 54.3 KiB`, runnable harness generator with block-comment and interpolation safety).
  - Added standalone zero-alloc pure-Kuda **`kudac/lsp.kd`** (LSP 3.17, `126,400 B` ELF, `0.106–0.120 ms` mean RPC, `194/194` pure lib funcs pre-inline) and **`kudac/mcp.kd`** (5 MCP tools, `156,480 B` ELF, `0.093–0.102 ms` mean RPC, `213/213` pure lib funcs pre-inline, `stdlib/pqc.kd` `ct_checked=10 violations=0`).
  - Added ARM64 BTI / Apple Silicon M1 ABI hardening (`ret`, `str/ldr x28`, `_Static_assert`s) and `8/8` cross-compile + disassembly audit (`w=1,4` × `{linux,darwin}/{amd64,arm64}`) in `emit/c23/`.
  - Added `default_runtime=fibers` and 3-way DDC compiler readiness checks to `kuda doctor` (`cmd/kuda/cmd_doctor.go`).

### Fixed

- **`emit/c23/emit.go` & `runtime_header.go`**: Changed `ConstBytes` (`b"..."`) emission from stack compound literal `(const uint8_t[])` to static-lifetime `(const uint8_t *)` with fixed 3-digit octal escaping (`\%03o`), preventing dangling slice returns and hex-escape merging.
- **`emit/gopkg/{c23_ftlc,purego}.go`**: Added 3-color recursion cycle guard in `canLowerExprToC23`/`canLowerStmtListToC23`; fixed `TypeOptional` field mapping, offset-`0` pointer derefs, `some`, and `str::{as_bytes,from_bytes}`.
- **`emit/wasm32/{codegen,primitives}.go`**: Fixed `emitSliceSub` `i64.extend_i32_u` on fixed arrays, `ConstNull` aggregate bump-alloc + zero-fill, `TypeOptional`/`TypeResult`/3-level payload enum `emitFieldGet`, and `str::{as_bytes,from_bytes}`.
- **`verify/miri.go`**: Fixed casts, unary `~`, unsigned shifts/comparisons, `MiriStr` equality, short-circuit `&&`/`||`, lexical LIFO `defer` unwinding, `StructLit`/`ArrayLit`/`ConstBytes`/`ConstNull`, `MakeEnum`/`TagOf`, `SliceSub`, `TryExpr`/`Fail`, boxed scalar refs, and strict empty-slice bounds checks (`KD8001`/`KD8002` checks preserved).
- **`kdm/hydration.go`**: Added positional scalar `data-kd-init` hydration serialization preserving `i64` values beyond `Number.MAX_SAFE_INTEGER` without leaking server-only props.

### Changed

- Bumped `kudaVersion` to `"0.9.0"` and `pkg.CompilerVersion` to `"kuda-0.9.0"`.
- Architecture lint clean across **`151`** files (`errors=0 warnings=0`).

## [0.8.0] - 2026-12-26

Clean-break Swift/Go surface syntax, zero-alloc M:N work-stealing cooperative fibers as the default concurrency runtime, multi-core/fiber `par for` and automatic `guard ... else` proof-guided check elision, true multi-file Stage-2 == Stage-3 self-hosted fixed point (`kudac2 == kudac3`), 3-way Zero-Go Diverse Double-Compiling (`ftlc == gcc == clang`), fast cached scripting (`kuda run` / `kuda eval` / `kuda new --script`), compiler-derived Kubernetes manifests (`kuda k8s emit`), and the reusable `dsl/vmbridge/` migration kit.

### Breaking Changes

- **Clean-Break Swift/Go Surface Syntax** (`grammar/kuda.bin`: `24,522 B`, `1,073` states, `286` symbols, `glr_conflicts=0`):
  - `func` replaces `fn` across all declarations and externs.
  - Unified `.` replaces `::` across packages, imports (`import std.crypto.{sha256, crc32}`), qualified calls, enum variants (`Status.Ready`), and struct literals (`pkg.Type.{ ... }`).
  - `let` (immutable) and `var` (mutable) replace `let mut`, with automatic zero-initialization on omitted `= expr` (non-nullable `[N]T = null` is now rejected with `KD2004`).
  - Go-style Automatic Semicolon Insertion (`frontend/asi.go`, pure-Kuda `asi_normalize` in `kudac/gtsv3.kd`) preserves 1-to-1 diagnostic line numbers with clean newline-terminated statements.
  - Unused imports are rejected with **`KD2050`** (diagnostic catalog now **`100/100`**).

### Added

- **Expressive Ergonomics & Proof-Guided Check Elision (`frontend/`, `verify/`, `emit/`)**:
  - `@soa struct` flat parallel column lowering (`frontend/soa.go`), `guard cond else { <diverge> }` with automatic path-sensitive bounds and div-zero check elision (C23 `832 B -> 768 B`, `-64 B`; WASM32 `184 B -> 160 B`, `-24 B`; explicit traps `2 -> 0`).
  - Real element and indexed loops (`for b in iter`, `for i, b in iter`), inferred range loops (`for i in 0..count`), `par for` (chunked `pthread`/fiber worker pools in C23, `sync.WaitGroup` goroutines in `emit/gopkg`, deterministic execution in `verify/miri.go`).
  - Coalescing `??`, contextual `.Variant` enum shorthand, compile-time zero-alloc `"{expr}"` interpolation in `println`/`eprintln`, `func main() !` fallible-void shorthand, and zero-alloc `str`/`[]u8` dot methods (`bytes`, `as_str`, `trim`, `contains`, `starts_with`, `ends_with`).
- **Zero-Alloc M:N Work-Stealing Fibers as Default Runtime (`emit/c23/`, `cmd/kuda/`)**:
  - `--runtime=fibers` is now the default concurrency runtime (`--runtime=pthread` explicit opt-in) with an adaptive ladder: zero runtime on single-threaded binaries (`hello_cell.kd` unchanged at `1,280 B`), lock-free single-worker zero-pthread fast path (`10,880 B`, `379 µs`), and multi-worker Chase-Lev work-stealing M:N scheduler (`10,000` fibers across `4/4` OS workers in `41,216 B` / `33.4 ms`, `allocates:null=72/72`, `overflows=0`, `EDEADLK` fail-closed).
- **Stage-2 Multi-File Self-Hosted Fixed Point & 3-Way Zero-Go DDC (`kudac/`, `bootstrap/ddc/`, `scripts/bootstrap_zero_go.sh`)**:
  - Added `kudac --unit` separate translation-unit compilation producing `kudac2 == kudac3` (`174,912 B`, `129/129` zero-alloc, `8/8` bit-exact SHA-256 across `kudac_common.h` + `unit_0..6.c`, plus identical `pkg.kd` `PKG_OK`).
  - Added pure-Kuda `kudac/lint.kd`, `kudac/fmt.kd`, and `kudac/verify.kd` (`std.pqc` `checked_ct=10 violations=0`).
  - Added `scripts/bootstrap_zero_go.sh` and `bootstrap/ddc/` proving **9/9 bit-exact SHA-256 Diverse Double-Compiling** with Go blocked on `PATH` across **`ftlc 0.4.23` (`562 ms`, `174,912 B`), `gcc 13.3.0` (`9.63 s`, `271,080 B`), and `clang 18.1.3` (`5.99 s`, `239,024 B`)**.
- **Fast Cached Scripting, Compiler-Derived K8s & VM Migration Kit (`cmd/kuda/`, `k8s/`, `mcp/`, `dsl/vmbridge/`, `emit/gopkg/`)**:
  - Added `#!/usr/bin/env -S kuda run` (`examples/wc_script.kd`), `kuda run -`, `0700` content-addressed native ELF script cache (`cold 15 ms -> warm 3.7 ms`, `1,664 B`), streaming stdio, strictly capability-validated `kuda eval` / `-e`, and `kuda new --script`.
  - Added `k8s/` + `kuda k8s emit` + MCP tool #22 `kuda_k8s_emit` deriving least-privilege `ServiceAccount`, `Deployment`/`CellPool`, `NetworkPolicy`, and `Service` YAML from `.kdreceipt.json`, `uses`, `@budget`, and `kuda.lock` (strict RFC 1123 validation, `KD4306` fail-closed on `/unsafe/*`).
  - Added `dsl/vmbridge/` reusable bytecode VM migration kit (`1.14 ns/op` Plan 9 `.s` vs `698 ns/op` Go VM interpreter, `0 allocs/op`) and per-function ABI Gate-4 `mir-purego` demotion in `emit/gopkg/`.

### Changed

- Bumped `kudaVersion` to `"0.8.0"` and `pkg.CompilerVersion` to `"kuda-0.8.0"`.
- Migrated all `14/14` `stdlib/*.kd`, `14/14` `examples/*.kd`, `7/7` `examples/**/*.kdm`, `14/14` `kudac/*.kd`, `selfhost/compiler.kd`, `check/`, `lsp/`, `mcp/`, `kdm/`, `legacy/`, and repository tests to clean-break Swift/Go Kuda (`41/41` tested packages pass `-race`).

## [0.7.0] - 2026-12-26

Stage-1 pure-Kuda compiler CLI (`kudac/`), post-quantum/crypto/math3d stdlib (`14/14`), crypto-agile hybrid signatures, `@law`/`@equiv_to` proof-carrying math verification, consumer-GPU local AI budgets + `22 B` TQ wire header, 60-frame bit-exact 3D rollback showcase, default-on safe Typed MIR optimization with live `CheckElided` bounds/div-zero elision, and comprehensive compiler/verifier/backend soundness hardening.

### Added

- **Stage-1 Pure-Kuda Compiler CLI (`kudac/`)**
  - Implemented `gtsv3.kd`, `ast.kd`, `sema.kd`, `ir.kd`, `lower.kd`, `pkg.kd`, `emit_c23.kd`, `emit_wasm32.kd`, `emit_abi.kd`, `emit_gopkg.kd`, and single coarse `/fs:rw` CLI driver `main.kd` using pure in-memory SoA slabs (`0` `memfs`, `0` heap allocs).
  - Supports `struct`s, `enum`/`@fsm`, guarded and or-pattern `match`, `for ..`/`..=`, `[N]T` arrays, `[]u8` slices, `len()`, LIFO `defer`, `const` folding, scalar globals, and up to 8-arg calls.
  - Compiles to a `213,440 B` CLI ELF (with mandatory `kd_trap` safety guards), `152/152` zero-alloc, `133/133` pure passes zero ambient syscalls, `126/126` exact CST parity (`34.22 MB/s`), `26/26` AST parity (`695` decls), `26/26` sema + `4/4` negative checks, and 5-way parity (`kudac->c23=5,687 B == kudac->wasm32=1,252 B (0 imports) == kudac->gopkg=4,050 B == go_kuda` plus `_Static_assert` C23 `.h` `1,451 B`).
  - Added O(F+L) intrusive per-function local indexing and compacted static `.bss` arrays from `15,635,120 B` to `13,405,872 B` (`-2,229,248 B`).
- **Expanded Stdlib (`14/14`): `std::crypto`, `std::math3d`, and Constant-Time `std::pqc`**
  - Added pure-Kuda `stdlib/crypto.kd` (`11,763 B`), `stdlib/math3d.kd` (`10,797 B`), and `stdlib/pqc.kd` (`11,442 B`: constant-time bitwise helpers, NIST FIPS 202 `SHA3-256`/`SHAKE256`, FIPS 203 ML-KEM 256-pt `ntt_256`/`inv_ntt_256` mod `3329`, outward-rounded `IntervalI64`/`IntervalF64`; `zero_alloc=true`, `5,750 B` 0-import WASM32; `10` `@constant_time` core crypto functions — `13` total checked interprocedurally incl. helpers — pass `kuda verify --constant-time` with `0` `KD4401` violations, with `montgomery_reduce` using `>> 16`).
  - Now **14/14** embedded stdlib modules and **16** MCP resources (`14` stdlib + `2` core).
- **Crypto-Agile Hybrid Signatures, Constant-Time Verifier & Proof-Carrying Math**
  - Added `ed25519+wots-sha256` dual-signature support (`pkg/hybrid_sig.go`: Ed25519 + RFC-8391 WOTS+ `w=16` + 4-level Merkle auth path, `KD4306` downgrade rejection).
  - Added interprocedural/global/memory forward-taint `@constant_time` / `@secret` verifier (`verify/consttime.go`, `kuda verify --constant-time`) emitting **`KD4401`** (`secret_branch`, `secret_index`, `secret_div_mod`, `secret_loop_cond`) pre- and post-optimization; diagnostic catalog now **`99/99` (`100%`)** with `AutoFix`.
  - Added `@law` Lean 4 trait obligation extraction and `@equiv_to` seeded differential kernel equivalence verification (`frontend/laws.go`).
- **Consumer-GPU Local AI, `22 B` TQ Wire Header & 3D Rollback Showcase**
  - Added `PlacementStrictDevice` vs `PlacementAllowHostFallback` and analytic `8/16/24 GiB` consumer-GPU KV budgets (`dsl/eos/{placement,vram_budget}.go`), plus exact zero-alloc `22 B` `TQ\x00\x01` wire header (`std/turboquant/wire_tq.go`).
  - Added `examples/studio_3d_netplay.kd` + `scene3d/studio_netplay_test.go` proving 60-frame bit-exact Q16.16 3D rollback across native C23 and `1,737 B` 0-import WASM32 plus live `scene3d` Vulkan rendering.

### Changed

- **Unified Default-On Safe MIR Optimization (`cmd/kuda/`)**: `build` and `run` now share `prepareModuleForEmit` — running pre-/post-opt `KD4401` constant-time gating and safe `ir.OptimizeModule` by default (`--no-mir-opt` opt-out; `--opt-dce` stays opt-in), with fail-closed `--proof-opt` and `--diff-opt` enforcement. Bumped `kudaVersion` to `"0.7.0"` and `pkg.CompilerVersion` to `"kuda-0.7.0"`.
- **Live `CheckElided` Consumption (`emit/c23`, `emit/wasm32`)**: Unproven slice indices and integer div/mod emit explicit trap guards (`kd_trap(2)`/`kd_trap(3)` in C23, `unreachable` in WASM32); proven `CheckElided` sites emit unchecked fast paths (`C23: 832 B -> 768 B`, `WASM32: 2,065 B -> 2,030 B`; `examples/hello_cell.kd` unchanged at `1,280 B`).

### Fixed

- **Frontend (`frontend/`)**: Rejected non-pointer `*x` derefs (`KD2004`) and removed `ref_*` raw-pointer bypass (`KD4301`); rejected returning `&local`/`&mut local` (`KD3002`); fixed inline `if`/`match` and guarded statement `match` lowering; prevented linear partial/loop move resurrection (`KD3101`/`KD3102`); accepted `stack`/`alloc`/`steps` `@budget` keys; fixed scalar `*ptr = val` -> `ir.MemStore`; reused cached `ExprTypes[ue.Operand]` in `sema.go`.
- **Optimizer, Verifiers & Receipts (`ir/`, `verify/`)**: Restricted copy-prop strictly to immutable scalars with reverse-dependency invalidation; fixed unsound `div_non_zero` proofs (`while` `break`, narrowing casts, aliasing writes) and nested `a[b[i]]` obligation ordering; implemented fail-closed `MemStore` and unsupported op errors in `verify/miri.go`; made `ir.VerifyAssertFacts` fail closed on missing telemetry.
- **Backends (`emit/{c23,wasm32,abi,js,gopkg}`, `scene3d/`)**: Guarded arena allocator alignment/size unsigned underflow (hosted + freestanding); raised constant stack arena cap to `4 MiB` (failing closed instead of shrinking); temp-buffered `[a[1], a[0]]` array swaps and widened narrow unsigned `*`/`+`/`-` ops; widened error-union tags beyond `uint8_t`; added `wasm32` scalar `&mut` shadow-stack spill, wide `!i64`/`!f64` `Result` slab, and content-based `str ==`/`!=`; made `emit/abi` `opt_cert` reject vacuous/dropped exports and model div/rem-by-zero traps; fixed `webrtc_bridge.js` binary `ArrayBuffer`/`Uint8Array` decoding (`3,090 B / 1,333 B gz`); fixed `emit/gopkg` void calls, `[N]T -> []T` coercion, `!T` `@fsm` wrappers, non-PIC switch demotion, global initializers, and payload enums (`31` AVX2 Plan 9 `.s` kernels on real 2,315-LOC projects); added `13` defensive Vulkan handle guards in `scene3d/vulkan_linux.go`.
- **Packages, Check & Lints (`pkg/`, `lint/`, `check/`, `cmd/kuda/`)**: Deduplicated v2 lockfile generation in `VerifyLockfile`/`AuditCapabilities` and fixed `=` in source paths; hashed proof/elision/host metadata in `FuncCASKey`; tightened `KD7004` depth `<= 3` & modes, `KD7002` `p9::write`/branch-max/recursive DOM writes, `KD7001` `scene3d/` + aliases, and `else` block traversal (`130` files clean); fixed `check` `&mut`/`&`/`*` unary typing; respected persistent cache in `kuda test` sub-projects.

## [0.6.0] - 2026-12-26

Systems, safety, and verification release: static `trait`s + `@specialize`, `linear` handles with deterministic LIFO `drop`, unboxed `T ! (A | B)` error unions, `const` generics, `@unit` SI algebra, `@wire @bits(N)` bitfields, `@step(hz, rollback)`, proof-guided MIR optimization (`--proof-opt`), capability-diff firewall (`kuda audit`) + Ed25519 `.kdmod` (`kuda mod`), deterministic simulation (`kuda test --sim`), MIR UB interpreter (`kuda miri`), `kuda fix`, zero-libc `--profile freestanding` + 10k-fiber scheduler, polyglot ABI (`--emit-abi=c,ts,py,lean`), function-level CAS (`pkg/cas.go`), and **3 new pure-Kuda stdlib modules** (`collections`, `netplay`, `media`).

### Added

- **Traits, Linear Ownership & Static Safety (`frontend/`, `ir/`, `check/`, `lsp/`, `examples/systems_showcase.kd`)**
  - Static `trait`s + bounded generics + coherent concrete `@specialize` without orphan rules.
  - `linear struct`/`enum` with idempotent deterministic LIFO `drop()`, typestate `@fsm` handles, and `alt` cancellation-safety checks (`KD3105`).
  - Unboxed typed error unions `T ! (A | B)` with `?` widening, `/unsafe:{raw,ffi,mmio,asm}` capability lattice, `const` generics, `@unit` SI dimensional algebra, `@wire @bits(N)` bitfields with synthesized `validate_view`, and `@step(hz, rollback)`.
  - `examples/systems_showcase.kd`: compiles to a **`1,408 B`** zero-alloc static ELF (`lint --strict`: `0/0`).
- **Proof-Guided Optimization, Freestanding & 10k Cooperative Fibers (`verify/`, `emit/c23/`)**
  - `verify.OptimizeWithContractProofs` (`kuda build --proof-opt`) feeding static interval/contract proofs into `ir.OptimizeModule` and stamping `GuardsElided` / `ProofElisions` into `.kdreceipt.json`.
  - `--profile freestanding` (`verify.AnalyzeFreestanding` + `c23.BuildFreestandingELF`): zero-libc ELF (`ftlc` **`704 B` `zero_alloc=true`**, `gcc` `5,200 B`, `clang` `5,400 B`, `dt_needed=0`), transitive `@no_panic` + stack/WCET bounds (`KD3204`, `KD8003`, `KD8005`, `KD8006`).
  - Uncolored zero-alloc M:N cooperative fiber scheduler (`emit/c23/fiber_sched.go`): **10,000 fibers** in **`8,704 B`** static ELF (`zero_alloc=true`, `0` overflows).
- **Supply-Chain Capability Firewall, `.kdmod` & Function-Level CAS (`pkg/`, `cmd/kuda/`)**
  - `kuda.lock` v2 capability-diff firewall (`kuda audit`, `KD4305`/`KD4306`) pinning `uses`, `/unsafe`, `@budget`, and `@shareable`.
  - Ed25519-signed, build-script-free `.kdmod` archives (`kuda mod pack|verify`), rejecting `build.rs` and ambient init.
  - Function-level content-addressed cache (`pkg/cas.go`: `19/20` hits in `0.87 ms` on single-function edit).
- **DST, MIRI, AutoFix, Polyglot ABI & New Stdlib (`verify/`, `emit/abi/`, `std/{netplay,media}/`, `stdlib/`, `emit/js/`)**
  - `kuda test --sim` (unified clock/FS/net/NS/tape simulation, `kdv1_` replay tokens, `KD8004`), `kuda miri` (strict overflow/aliasing/enum UB interpreter, `KD8001`/`KD8002`), `kuda fix` (`AutoFix` + `LookupDiag`), and `kuda build --emit-abi=c,ts,py,lean`.
  - **`11/11`** embedded pure-Kuda stdlib modules (adding `collections`, `netplay` + `3,055 B` WebRTC bridge, and `media` + `2,736 B` WebCodecs bridge; `AuditJS=0`), **`97`-file** `lint --arch` audit (`errors=0 warnings=0`), **`98/98`** `KDxxxx` catalog, and **`21`** MCP tools / **`13`** resources.

## [0.5.0] - 2026-12-26

Phase 14 release delivering strictly `GLR=0` language maturity (`[CONST]T`, inherent receiver methods, native `alt timeout(dur)`), a pure deterministic Typed MIR optimizer (`ir/opt.go`), mechanical Watch-Out architectural guardrails (`lint/`, `kuda lint`, `AGENTS.md`), cryptographic `kuda.lock` + `[workspace]` builds, JUnit/JSON regex `kuda test`, upgraded `4,974`-LOC Stage-3 self-hosting compiling `@fsm` + OS/FS CLIs, and **`64/64` (100%)** diagnostic catalog coverage.

### Added

- **Language Maturity — Strictly `GLR=0` (`grammar/`, `frontend/`, `check/`, `lsp/`, `emit/c23/`, `examples/phase14_maturity.kd`)**
  - `[CONST]T` compile-time constant array lengths, inherent receiver methods (`fn (self: &T)`, `&mut T`, `T`) with auto-borrow/auto-deref & mutability checks, and native `alt { timeout(dur) => { ... } }` deadline arms (`grammar/kuda.bin`: `21,707 B`, `931` states, `glr_conflicts=0`; `emit/c23parser` `100/100` CST parity).
  - Full `check/` and `lsp/` integration (hover, go-to-definition, document symbols, inlay hints, member completion, strict `Duration` checking on `timeout(...)`).
  - Fixed `emit/c23` fixed-array `StructLit`/`FieldSet`/`LocalSet` initialization (`Buf.{ items: xs }`, large & nested arrays) across all 4 compilers (`ftlc`, `zig cc`, `clang`, `gcc`) with `examples/hello_cell.kd` unchanged at `1,280 B` `zero_alloc=true`.
- **Pure Deterministic Typed MIR Optimizer (`ir/opt.go`, `kuda build --mir-opt --opt-dce`, `kuda check --opt`)**
  - Fixed-point constant folding, algebraic identities, dead branch/loop pruning, unreachable statement elimination, single-def linear-block copy propagation, and optional call-graph DCE (`WASM32` `-44.6%` in differential Node parity tests; zero `memfs`/I/O).
- **Architectural Watch-Out Guards & Linter (`lint/`, `cmd/kuda/cmd_lint.go`, `mcp/`, `AGENTS.md`, `docs/ARCHITECTURE_INVARIANTS.md`)**
  - Mechanical enforcement of all 4 Watch-Outs: `KD7001` (coarse `/gpu`), `KD7002` (batched `.kdm` `GSXM` diffs), `KD7003` (zero `memfs` in pure algorithms), `KD7004` (minimal 7-verb `cap` schemas), plus quality lints `KD7010`–`KD7014`.
  - Added `kuda lint [--strict] [--arch] [--json]`, **`kuda_lint`** MCP tool (**`17` tools** total), and **`64/64` (100%)** `KDxxxx` catalog coverage across `frontend`/`pkg`/`check`/`emit`/`kdm`/`lint`.
- **Lockfiles, Workspaces & CI Test Reporting (`pkg/{lockfile,workspace}.go`, `cmd/kuda/{cmd_lock,cmd_build,cmd_check}.go`)**
  - Deterministic `kuda.lock` (`kuda lock`, `--locked`, fail-closed `KD5010`), `[workspace]` multi-member topological builds with shared `.kuda/cache/` (`KD5011`/`KD5001`), and `kuda test --filter <regex> --junit <file> --json`.
- **Upgraded Stage-3 Self-Hosted Compiler (`selfhost/compiler.kd`, `4,974` LOC)**
  - Natively compiles `@fsm`/`@transition` enums, `!T` / `?`, and zero-alloc OS/FS/string CLI primitives; Stage-2 == Stage-3 fixed point (`308,458 B` C / `140,096 B` ELF, `82/82` zero-alloc), compiling a real `@fsm` + grep CLI to a `5,952 B` zero-alloc static ELF.

## [0.4.0] - 2026-12-26

Phases 9–13 release completing Day-1 dogfood readiness, **two-tier multi-platform native builds**, **compile-time race-free concurrency & host resource budgets**, **zero-`node_modules` full-stack multi-route `.kdm` web apps**, **Eos-over-Kuda (`dsl/eos`)**, **TurboQuant (`std/turboquant` + `stdlib/turboquant.kd`)**, and **first-class `@fsm` state machines**.

### Added

- **Eos-over-Kuda Inference DSL (`dsl/eos/`, `cmd/kuda/cmd_eos.go`, `examples/score.eos`, `mcp/`)**
  - Zero-dep parser & `ir.Module` lowerer covering **`19/19` (`100%`)** of the real Eos corpus, symbolic shape/quantization/MoE proofs, static VRAM & KV-cache budget checks, FrameGraph transient aliasing, and Lean 4 theorems CST-validated via leaf `gotreesitter/grammars/lean`.
  - Unified 6-target compile (`kuda eos compile`): CUDA PTX (`sm_80`–`sm_120`), Metal 4 MSL, Vulkan 1.3 SPIR-V (`spirv-val`), WebGPU WGSL (`naga`) + Elio Gather, native C23 (`ftlc -O3 --facts`, `zero_alloc=true`), `CGO_ENABLED=0` GoPkg Plan 9 `.s` AVX2 (`613 ns` Q8, `575 ns` Q4), freestanding WASM32, `@grad` LoRA (`1.74e-11` vs FD), and sealed `.mll.receipt.json` + SLSA provenance.
  - Added `kuda eos <verify|compile>` CLI and `kuda_eos_verify` MCP tool (**`16` tools** total).
- **TurboQuant (`arXiv 2504.19874`) (`std/turboquant/`, `stdlib/turboquant.kd`)**
  - Optimal `1..8`-bit Gaussian Lloyd-Max codebooks, seeded FWHT orthogonal rotation, unbiased 1-bit QJL `IPQuantizer`, `2.5-bit` `SplitIPQuantizer` (`1.88x` lower RMSE), `KVCachePage` (`7.31x` compression, `cos=0.995935`), `94.60 ns/op | 0 allocs/op` ADC scorer, plus `naga`/SPIR-V/MSL GPU shaders.
  - Embedded pure-Kuda `std::turboquant` (**`8` stdlib modules** total, `kuda://stdlib/turboquant`), verified `4,544 B` zero-alloc ELF via `ftlc --facts`.
- **First-Class `@fsm` State Machine Primitives (`frontend/fsm.go`, `verify/fsm.go`, `check/`, `examples/fsm_tx.kd`)**
  - Declarative `@fsm(initial, terminal, allow_self)` + `@transition(...)` on enums with compile-time `KD2701` (unknown/malformed), `KD2702` (unreachable), and `KD2703` (dead-end sink) checks (**`53/53` (`100%`)** diagnostic catalog) and 5 zero-alloc synthesized helpers.
  - Formal `verify.VerifyFSMs` (BFS reachability, dead-end & Tarjan-SCC trap-liveness checks, TLC-ready TLA+, CST-valid Lean 4, Mermaid `stateDiagram-v2`), wired into `kuda verify [--mermaid-out]`; `kuda run` now automatically compiles single-file `.kd` inputs importing `std::*`.
- **Two-Tier Multi-Platform Builds & Multi-Arch Auditing (`emit/c23/cross.go`, `emit/portable/`, `attest/`, `cmd/kuda/`)**
  - Portable C23 cross-compiler supporting `ftlc`, `zig cc`, `clang`, and `gcc` across `linux/amd64`, `linux/arm64`, `darwin/arm64`, `darwin/amd64`, `windows/amd64`, and `windows/arm64` (`4`-compiler parity on `examples/kdgrep` with identical stdout; `hello_cell.kd` stays `1,280 B` `zero_alloc=true`).
  - Zero-C `CGO_ENABLED=0` `emit/portable` builder covering **`9/9` targets** (incl. `freebsd/amd64`, `plan9/amd64`, `wasip1/wasm`, byte-for-byte reproducible).
  - `attest.AuditMachO` (`debug/macho`), `attest.AuditPE` (`debug/pe` verifying DEP `NX_COMPAT` + ASLR `DYNAMIC_BASE`), `attest.AuditBinaryAuto`, and `BuildEvidence.{Platform,Toolchain}` in SLSA v1.0 & CycloneDX 1.5.
  - CLI `kuda build --platform=... --cc=auto|ftlc|zig|clang|gcc|portable --attest` emitting `SHA256SUMS` + `.slsa.json`/`.cdx.json`; `kuda verify-receipt` auto-detects ELF64/Mach-O 64/PE32+/WASM32; `kuda doctor` probes `zig`, `clang`, and `gcc`.
- **Concurrency, Atomics & Host Resource Budgets (`frontend/`, `check/`, `verify/concurrency.go`, `emit/{c23,portable,gopkg}/`, `examples/concurrent_pipeline.kd`)**
  - Compile-time `par` data-race freedom (`KD3007`) and `@budget(arena, threads, disk_write)` enforcement (`KD3006`), expanding `frontend/diag_catalog.go` to **`50/50` (`100%`)**.
  - Lock-free `atomic::{load,store,add,sub,cas,xchg}_i64` & `fence`, `cancel::{token,trigger,is_cancelled}`, `os::cpu_count()`, `alt` `timeout(dur)` (`15.09 ms` monotonic deadline), zero-copy `fs::mmap_ro`/`munmap`, `mem::rss_bytes()`, and fail-closed `disk::set_write_budget` / `bytes_written` returning `err=28` (`ENOSPC`) before touching disk.
  - `verify.VerifyConcurrency` (exhaustive BFS deadlock-freedom + minimal interleaving witness + bounded channel occupancy) and `verify.VerifyResourceBudgets` (cycle-safe call-graph peak arena, max threads, disk-write cap, `mmap`/`fd` leak checks incl. `defer`), wired into `kuda verify`.
  - `examples/concurrent_pipeline.kd` (`32,768 B` static ELF, `allocates: null`, `deadlock_free=true`, `budgets ok=true`).
- **Zero-`node_modules` Full-Stack Multi-Route `.kdm` (`kdm/routes.go`, `emit/js/kdm_hydrate.go`, `devserver/routes.go`, `examples/fullstack_kdm/`)**
  - File-based router (`layout.kdm` + `<Slot />` + `data-kd-persist`, `index.kdm`, `products/[id].kdm`, `404.kdm`), progressive `pub @action fn` + `<Form>` with CSRF hidden `_kd_csrf` + `_kd_sid` `HttpOnly; SameSite=Lax` cookie (`403` on missing/bad CSRF), and declarative `data-kd-island` / `data-kd-wasm` / `data-kd-on-*` attrs.
  - Real-browser `emit/js.EmitKDMHydrator` (`kdm_hydrate.min.js`: **`1,391 B` raw / `897 B` gz**, zero `innerHTML`/`eval`, `AuditJS` `0` findings) wired into `devserver` via strict `'strict-dynamic'` `/assets/boot.js` ESM (static routes keep `0` `<script>` tags & `script-src 'none'`).
  - `examples/fullstack_kdm/` complete gallery app with verified `Checkout` island (`1,297 B` `Checkout.wasm`, `states=21, lean_cst_valid=true`); `kuda check` now checks `.kdm`-only directories directly.
- **Live `.kdm` Dev & Production HTTP/SSE Server (`devserver/`, `kuda dev`, `kuda serve`)**
  - Per-request 128-bit Nonce CSP Level 3, `nosniff`, `Referrer-Policy`, `COOP`, `COEP`, `Permissions-Policy`, `ETag` (`304`), `X-Kuda-SRI: sha384-...`, `/_kuda/proof.json`, `/webmcp.json`, and dev-only SSE `/_kuda/events` hot-reload with pure-Go polling watcher and zero goroutine leaks.
  - Fail-closed production verification (`DevMode=false`); dev-mode zero-XSS escaped diagnostic overlay (`HTTP 500`, `KD6008` trace) and `409 Conflict` refusing to serve unverified `.wasm`.
- **Capability-Gated OS / FS / IO / Clock / CSPRNG & String Slicing (`frontend/`, `check/`, `emit/c23/`)**
  - `os::argc`, `os::argv`, `os::env` (`/env:ro`), `os::exit`, `fs::exists` (`/fs:stat`), `fs::read_file` (`/fs:ro`, arena depth tracked), `fs::write_file` (`/fs:wo`), `io::read_stdin`, `clock::mono_ns`/`wall_ns` (`/clock:ro`), `rand::u64` (`/rand:ro`), zero-copy `str::slice`/`split_line`/`from_bytes`/`as_bytes`, and multi-arg `{}` `println`/`print`/`eprintln`/`eprint` — strictly opt-in behind `#ifdef KD_NEED_OS_IO` so `examples/hello_cell.kd` stays `1,280 B`.
  - Direct fixed-array `[N]T` -> `[]T`/`[]mut T` coercion & `SliceSub` on `[N]T` in `emit/c23`.
- **Expanded Pure-Kuda Standard Library (`stdlib/`)**
  - Added 25 pure-Kuda zero-alloc functions across `core` (`20` fns: `sat_add_i64`/`sub`, `fnv1a_64`, `bsearch_i64`, `sort_i64`, `popcount_u64`, `next_pow2_u64`, ASCII helpers), `wire` (`17` fns: IEEE `crc32_ieee=0xcbf43926`, `uvarint_len`/`encode`/`decode`), `decimal` (`19` fns: `fee_bps_i64`, `discount_bps_i64`, `clamp_scaled`, `split_even`), and `sci` (`24` fns: `lerp_f64`, `smoothstep_f64`, `dot_f64`, `sum_f64`, `mean_f64`, `l2_sq_f64`).
- **Dogfood CLI, Verified Web Template & Polish (`examples/kdgrep/`, `cmd/kuda/cmd_new.go`, `kdm/`, `mcp/`)**
  - `examples/kdgrep/`: real zero-alloc grep CLI compiled to a `6,400 B` static ELF (`allocates: null`).
  - `kuda new --template=web`: scaffolds a formally verified `.kdm` web app (`src/app.kdm`, `880 B` `Counter.wasm`, `0 B` client JS, `states=11`, `lean_cst_valid=true`).
  - `kdm/verify.go`: emits Lean 4 propositional `≠` (`c6734ccc...`) and gates `proof.Verified` on `LeanCSTValid`; `mcp/` adds `KD6000`–`KD6008` fallback docs and updates `kuda_kdm_check` description.

## [0.3.0] - 2026-12-26

Phase 8 release introducing **mathematically verifiable `.kdm` frontend components** with exhaustive state-space proofs, temporal liveness checking, TLA+ / Lean 4 proof artifact synthesis, and cryptographic `.kdmproof.json` certificates gating web builds.

### Added

- **Verifiable `.kdm` Formal Proof Engine (`kdm/verify.go`, `examples/verified_checkout.kdm`)**
  - Spec annotations inside `component` / `@island component`: `@invariant(...)`, `@eventually(...)`, `@fair(handler)`, and `@requires(...)`/`@ensures(... old(sig) ...)`, plus `if`/`else` handlers and typed `bool` WASM globals.
  - Five automated proofs: reactive DAG acyclicity (`KD6007`), exhaustive BFS safety & `old(...)` postconditions + dead-handler detection (`KD6008`), Tarjan-SCC `FairnessWeak` temporal liveness (stuck-spinner freedom), TLC-ready TLA+ (`.tla`/`.cfg`), and Lean 4 (`.lean`, CST-validated via `gotreesitter/grammars/lean`), sealed into deterministic `kdmproof/v1` `.kdmproof.json` bound to `sha384-` WASM SRI.
  - Verified `Checkout` (`21` states, `35` edges, `4/4` invariants, `2/2` ensures, `1/1` liveness, `0` dead handlers, `1,277 B` `Checkout.wasm`, `0 B` client JS, `6.33 ms` build+verify); catches empty-cart checkout, stuck-spinner livelocks, dead ends, cyclic `derived` DAGs, and `old(...)` postcondition bugs.
- **CLI, LSP, Editors, MCP & Diagnostic Catalog**
  - `kuda verify <file.kdm>` (`--tla-out`, `--lean-out`, `--proof-out`, `--max-states`, `--json`) and `kuda web-build <file.kdm> --verify` (refuses to emit `.wasm`/`.html` if any component fails verification!).
  - Live `KD6007`/`KD6008` squiggles, counterexample traces, proof hover, and spec completions in `lsp/` (`7/7` tests) + VS Code `.kdm` syntax grammar scopes.
  - `kuda_kdm_verify` MCP tool (`15` tools, `4` prompts) and `KD6007`/`KD6008` in `frontend/diag_catalog.go` (**`48/48` = `100%`** coverage).

## [0.2.0] - 2026-12-26

Phase 7 release adding `.kdm` Kuda Markup, deep built-in language primitives, real Plan 9 lexical namespace isolation, OWASP-hardened browser web/JS stacks, static Design-by-Contract verification, upgraded Stage-3 self-hosting, and a **100% standalone zero-`replace` `go.mod`**.

### Added

- **`.kdm` Kuda Markup (`kdm/`, `examples/app.kdm`, `docs/KUDA_MARKUP.md`)**
  - Exact-span lexer, parser, canonical `FormatKDM`, compile-time OWASP/A11y/capability checker (`KD6000`–`KD6006`), zero-VDOM static-chunk fusion (`4.839 ns/op`, `0 allocs/op`), and streaming SSR (`0 B` client JS/WASM on static pages).
  - `@island` components with `signal`/`derived`/handlers compile to freestanding sub-2 KiB `wasm32` (`866–906 B`) emitting 24-byte `GSXM` DOM patches with Nonce CSP Level 3 and `sha384-` SRI hashes.
  - Integrated across `kuda check`, `kuda fmt [--check]`, `kuda web-build`, `lsp/` (`6/6` tests), `editors/{vscode,neovim,zed}`, and `mcp/` (`14` tools, `4` prompts).
- **Deep Language Primitives (`frontend/`, `emit/c23`, `emit/wasm32`, `emit/gopkg`, `examples/primitives_showcase.kd`)**
  - Built-in `@grad` reverse-mode autodiff synthesis (`<fn>_grad`, `KD2602`, `5,965 B` `wasm32` / `allocates: null`), `@requires`/`@ensures` contracts (`KD2601`), `cap` typed schema openers, compile-time `const`/unit folding, dimensional unit arithmetic + `money_mul_bps`, `?T` optionals (`is_some`/`is_none`/`unwrap_or`), enum `match` payload destructuring, `vec4f`/`vec4i` SIMD operators, `str::*`, and `arena::*`.
  - Real zero-alloc stack-snapshotted Plan 9 lexical namespace runtime (`#ifdef KD_NEED_PLAN9_NS`: `rfork`, `mount`, `bind` union order, `p9::*`, `memfs`) in `emit/c23` while keeping `examples/hello_cell.kd` at `1,280 B`.
  - Full `0xFD` `simd128` + freestanding primitives + opt-in `rfork`/`mount`/`bind` host calls in `emit/wasm32`; full primitive parity + `@grad` in Plan 9 `.s` in `emit/gopkg`.
- **Static Contracts & Plan 9 Attenuation (`verify/contracts.go`, `kuda verify`)**
  - Interval + difference-logic contract prover (`PROVEN_STATIC` / `COUNTEREXAMPLE` / `RUNTIME_GUARD_REQUIRED`), `VerifyNamespaceAttenuation` across `rfork`/`mount`/`bind`/`uses`, and Lean 4 contract theorem export.
- **OWASP-Hardened Presentation & Browser Bridge (`std/web/`, `emit/js/`)**
  - Branded safe types, Nonce CSP Level 3, Trusted Types, COOP/COEP, `sha384-` SRI, scoped `@layer` CSS + WCAG AA contrast audits, declarative motion (`prefers-reduced-motion`), `AuditA11y` (7 rules), streaming SSR, typed `FormSchema`, runtime DOM sink guards, prototype-pollution immunity, enforced JS Plan 9 capability attenuation, and GoSX same-origin prefetch + view-transition `nav_loader.min.js` (`2,034 B` raw / `1,093 B` gz).
- **Upgraded Self-Hosted Compiler (`selfhost/compiler.kd`)**
  - `4,214` LOC (`139,253 B`) natively supporting `defer` LIFO unwinding, `arena` lexical scopes, physical units/`const` folding, and `@requires` runtime traps; Stage-2 == Stage-3 fixed point (`253,095 B` C / `116,224 B` ELF, `75/75` zero-alloc functions).
- **Standalone Public Dependencies (`go.mod`, `go.sum`)**
  - Dropped all `replace` directives; pins `github.com/odvcencio/gotreesitter v1.0.0-rc.4` and `github.com/odvcencio/cells v0.5.0` directly from GitHub (`go install github.com/odvcencio/kuda/cmd/kuda@latest`).
  - `46/46` (`100%`) `KDxxxx` diagnostic catalog coverage (incl. `KD2601..KD2602` & `KD6000..KD6006`).

## [0.1.0] - 2026-12-26

Initial public release of the Kuda (`δ&`) toolchain, runtime libraries, formal verification stack, self-hosted compiler, and developer/agent tooling.

### Added

- **Language Frontend & Typed MIR (`grammar/`, `ir/`, `frontend/`)**
  - GLR=0 `grammargen` grammar (`grammar/kuda.bin`, `21,119 B`) and `highlights.scm` queries.
  - Parametric generics monomorphization (`Box<T>`, `Either<L, R>`, `pick_max<T>`).
  - Transparent callable `@derive(Eq, Wire, Debug, Json)` MIR synthesis and `@wire(size, align)` layout verification.
  - Plan 9 capability lattice (`uses /path:mode`) with static call-graph enforcement (`KD4201`, `KD4202`).
  - Machine-readable `KDxxxx` diagnostic catalog with coverage tests and native Go fuzz targets.
- **Packages & Embedded Standard Library (`pkg/`, `stdlib/`)**
  - `kuda.toml` multi-file projects, local path dependencies, 3-color DFS import-cycle detection (`KD5001`), and content-addressed `.kuda/cache/` builds.
  - Seven embedded `.kd` standard-library modules: `core`, `decimal`, `plan9`, `scene3d`, `sci`, `web`, and `wire`.
- **Four Backends from One Typed MIR (`emit/`)**
  - `c23` (`emit/c23`): GNU23 C via `ftlc -O3 --facts` producing tiny static zero-dependency ELFs, opt-in zero-alloc Alef concurrency (`par`, `chan<T>`, `alt` over `<pthread.h>` + `<stdatomic.h>`), and Tier-1 Linux `cells` sandboxing (`cellrun/`).
  - `gopkg` (`emit/gopkg`): `CGO_ENABLED=0` dual-mode Go packages pairing `NOSPLIT` Plan 9 `.s` AVX2 leaves (`ftlc -O3`, 5 ABI safety gates) with pure-Go MIR twins for `-race` and cross-compilation.
  - `wasm32` (`emit/wasm32`): freestanding `wasm32` + `simd128` modules with zero WASI, TinyGo, or libc dependencies.
  - `js` (`emit/js`): micro-ES2022 Plan 9 `Fid` capability bridge (`/nav`, `/dom`, `/gpu`), `< 1.5 KiB` managed navigation loader, and tree-shaken async Alef concurrency.
  - `c23parser` (`emit/c23parser`): Stage-2 C23 batch parser verified at `100/100` CST parity against `gotreesitter`.
- **Stage-3 Self-Hosted Compiler (`selfhost/`)**
  - Standalone `3,640`-LOC Kuda compiler written in Kuda (`selfhost/compiler.kd`) reaching a cryptographic Stage-2 == Stage-3 fixed point across both emitted C23 (`218,201 B`) and static x86-64 ELF (`101,312 B`), with `65/65` zero-alloc functions.
- **Web, GPU HAL, Standalone 3D & Scientific/ML (`std/web`, `std/gfx3d`, `scene3d/`, `std/sci`)**
  - Zero-`node_modules` XSS-safe SSR, Signals, `@island`, and `/webmcp.json`.
  - Unified `std140`/`std430`/Metal shader layouts, 6-rule WebGL2 Gather, and `FrameGraph` buffer aliasing.
  - Standalone `scene3d` engine with zero `std/web` dependency supporting pure-Go `CGO_ENABLED=0` Vulkan 1.3 offscreen rendering, Metal MSL specs, and browser WebGPU/WebGL2 parity.
  - Zero-GC `ViewND` tensors, AVX2 `SGEMM`/`DGEMM`/`Q8_0`/FFT/Cholesky/`Philox4x32`, compile-time `@grad` MIR reverse-mode autodiff (`0` allocs across `ftlc` and `wasm32`), and `/gpu` ML compute kernels validated by `naga` and `spirv-val`.
- **Arbiter DSL (`dsl/arbiter/`), Enterprise Legacy Porting (`std/decimal`, `legacy/`), & Verification (`verify/`)**
  - Compiles `.arb` governance policies directly to Kuda `ir.Module` across native C23, `gopkg` AVX2, and freestanding `wasm32` (`7/7` real corpus compatibility, `256/256` bit-identical parity) with TLA+ quiescence and Lean 4 contradiction-freedom proofs.
  - Exact `Dec128`, IBM `COMP-3`, and EBCDIC records plus COBOL and Fortran 90/95 porting via standalone `gotreesitter/grammars/{cobol,fortran}` with `1,200/1,200` differential oracle checks and `gotreesitter/grammars/lean`-validated Lean 4 `.port-receipt.json` receipts.
  - Static interval/diff-logic discharger, TLA+ BFS/Tarjan-SCC exporter, and Lean 4 `.lean` theorem exporter.
- **CLI, LSP 3.17, Editors, MCP Server & Supply-Chain Attestation (`cmd/kuda`, `lsp/`, `editors/`, `mcp/`, `attest/`)**
  - `kuda` CLI subcommands: `new`, `init`, `doctor`, `check`, `build`, `run`, `test`, `doc`, `cell-run`, `scene-render`, `web-build`, `verify`, `arb`, `bootstrap`, `port`, `emit-c23-parser`.
  - Full LSP 3.17 server with hover, completion, references, rename, formatting, code actions, semantic tokens, inlay hints, signature help, and workspace symbols, plus VS Code, Neovim, and Zed configs.
  - Zero-dependency MCP `2025-03-26` stdio server (`mcp/`) exposing Kuda compiler, verification, Arbiter, legacy-port, and diagnostic tools, resources, and prompts.
  - SLSA v1.0 / in-toto provenance, CycloneDX 1.5 SBOM generation, reproducible-build checks, and ELF/WASM/JS/GoPkg hardening auditors (`attest/`).
- **Pre-Public Release Hygiene**
  - MIT `LICENSE`, `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md`.
  - Standardized all diagnostic codes and emitted C23/WASM runtime symbol prefixes to `KDxxxx` / `kd_` / `_kd_` / `__kd_` / `KD_`.
  - Removed host-specific absolute paths in favor of portable env-var / `PATH` / user-home discovery.
