# Examples & interactive presets

[[toc]]

Every example below runs with zero third-party dependencies using the standalone `kuda` compiler. Start immediately in your browser with the **16** interactive playground presets, or clone the repository and run the full programs across CLI/systems, formal verification, cryptographic verification, scientific/SIMD computing, `@kernel`/`@grad`, browser 3D/OpenPBR, Selena shaders, and `.kdm` markup.

## Interactive playground presets

Open any preset directly in the browser playground — no local install required:

| # | Preset | What it demonstrates | Open |
| --- | --- | --- | --- |
| 1 | `hello-cell` | Greeting, loop, and `/io/stdout:wo` capability | [`/playground?preset=hello-cell`](/playground?preset=hello-cell) |
| 2 | `closures-iterators` | Slices, `for i, x`, and closures capturing caller locals | [`/playground?preset=closures-iterators`](/playground?preset=closures-iterators) |
| 3 | `const-arrayvec` | Const-generic zero-alloc `Stack<T, N>` with `?T` | [`/playground?preset=const-arrayvec`](/playground?preset=const-arrayvec) |
| 4 | `rich-errors` | Exhaustive `match` on typed error enums carrying payloads | [`/playground?preset=rich-errors`](/playground?preset=rich-errors) |
| 5 | `wide-i128` | Exact 128-bit product from two `u64` halves | [`/playground?preset=wide-i128`](/playground?preset=wide-i128) |
| 6 | `portable-simd` | Native `Vec<f32, 4>` multiply and `reduce_add`/`reduce_min` | [`/playground?preset=portable-simd`](/playground?preset=portable-simd) |
| 7 | `cap-grants` | Capability checking through `uses /clock:ro, /io/stdout:wo` | [`/playground?preset=cap-grants`](/playground?preset=cap-grants) |
| 8 | `realtime-math` | `@deterministic` + `@realtime(max_stack = 4KiB, alloc = 0)` | [`/playground?preset=realtime-math`](/playground?preset=realtime-math) |
| 9 | `scene3d-wire` | 32-byte `@wire(size = 32, align = 4)` little-endian header | [`/playground?preset=scene3d-wire`](/playground?preset=scene3d-wire) |
| 10 | `sci-intervals-ad` | `std.sci` `Interval64`, strided `View2D` transpose, and `GradTape64` | [`/playground?preset=sci-intervals-ad`](/playground?preset=sci-intervals-ad) |
| 11 | `verify-invariants` | Quorum one-vote-per-term rule proved by `kuda verify` | [`/playground?preset=verify-invariants`](/playground?preset=verify-invariants) |
| 12 | `signed-session` | `std.web` signed session cookies + `std.json` encoding | [`/playground?preset=signed-session`](/playground?preset=signed-session) |
| 13 | `wasm-simd-kernel` | Fixed `[8]f32` loop for native & zero-import `wasm32` `simd128` | [`/playground?preset=wasm-simd-kernel`](/playground?preset=wasm-simd-kernel) |
| 14 | `grad-autodiff` | Compile-time MIR `@grad`, `@grad_of`, and `@value_and_grad` (`#670`) | [`/playground?preset=grad-autodiff`](/playground?preset=grad-autodiff) |
| 15 | `strict-contracts` | `@requires`/`@ensures` scalar fragment verified with `kuda verify --strict` (`#712`) | [`/playground?preset=strict-contracts`](/playground?preset=strict-contracts) |
| 16 | `interval-transcendentals` | Certified `std.sci` `Interval64` transcendentals (`IvExp`, `IvLog`, `IvSin`, `IvCos`, `#713`) | [`/playground?preset=interval-transcendentals`](/playground?preset=interval-transcendentals) |

## CLI & systems

Run commands from the repository root:

| Example | What it shows | Command |
| --- | --- | --- |
| [`hello_cell.kd`](https://github.com/odvcencio/kuda/blob/main/examples/hello_cell.kd) | `@wire` GSXM and `CELLBIN` headers, unit-typed budgets, lexical `arena`, minimal `uses` | `kuda run examples/hello_cell.kd` |
| [`sealed_service/`](https://github.com/odvcencio/kuda/tree/main/examples/sealed_service) | `std.http` + `std.web` signed sessions + `std.json` + `@constant_time` tag check ([cookbook](/docs/cookbook-services)) | `kuda test examples/sealed_service && kuda run examples/sealed_service` |
| [`kdgrep/`](https://github.com/odvcencio/kuda/tree/main/examples/kdgrep) | Zero-alloc CLI grep using `std.core`, `arena`, and `/fs:ro` | `kuda run examples/kdgrep -- main examples/kdgrep/main.kd` |
| [`wc_script.kd`](https://github.com/odvcencio/kuda/blob/main/examples/wc_script.kd) | Executable KudaScript line/byte counter | `kuda run examples/wc_script.kd -- examples/wc_script.kd` |
| [`settings_script.kd`](https://github.com/odvcencio/kuda/blob/main/examples/settings_script.kd) | Key/value config parser using `std.text` `Cut` | `kuda check examples/settings_script.kd` |
| [`workspace_demo/`](https://github.com/odvcencio/kuda/tree/main/examples/workspace_demo) | Multi-file package with generics, `@derive`, and `std.core` | `kuda run examples/workspace_demo` |
| [`primitives_showcase.kd`](https://github.com/odvcencio/kuda/blob/main/examples/primitives_showcase.kd) | Units (`Bytes`, `Duration`), `cap` declarations, enums, and core types | `kuda check examples/primitives_showcase.kd` |
| [`phase14_maturity.kd`](https://github.com/odvcencio/kuda/blob/main/examples/phase14_maturity.kd) | Const-folded fixed arrays, receiver methods, and `alt { timeout(...) }` arms | `kuda run examples/phase14_maturity.kd` |
| [`systems_showcase.kd`](https://github.com/odvcencio/kuda/blob/main/examples/systems_showcase.kd) | Traits, bounded generics, linear `drop()`, typed error unions, `@unit`, `@wire` bitfields, `@step` | `kuda lint --strict examples/systems_showcase.kd` |
| [`concurrent_pipeline.kd`](https://github.com/odvcencio/kuda/blob/main/examples/concurrent_pipeline.kd) | `@budget`, race-free `par`, cancellation tokens, and disk-write budgets | `kuda check examples/concurrent_pipeline.kd` |
| [`fsm_tx.kd`](https://github.com/odvcencio/kuda/blob/main/examples/fsm_tx.kd) | `@fsm` state machine transitions paired with `std.sci` | `kuda check examples/fsm_tx.kd` |

## Verification & formal proofs

| Example | What it shows | Command |
| --- | --- | --- |
| [`verify_wal.kd`](https://github.com/odvcencio/kuda/blob/main/examples/verify_wal.kd) | Hermetic `memfs.faulty` + `simclock.virtual` WAL crash-recovery `verify` proofs | `kuda verify examples/verify_wal.kd` |
| [`lrat/`](https://github.com/odvcencio/kuda/tree/main/examples/lrat) | Zero-alloc DIMACS CNF / LRAT checker (`--seal=strict --facts --stats`: `17,104 B`, `218.65 MB/s`, `4,728 KiB` RSS) | See [`examples/lrat/README.md`](https://github.com/odvcencio/kuda/blob/main/examples/lrat/README.md) |
| [`verified_checkout.kdm`](https://github.com/odvcencio/kuda/blob/main/examples/verified_checkout.kdm) | `.kdm` `@island` syntax example (island contracts are not checked by `kuda verify` today) | `kuda check` (inside a package) |

## Scientific computing & portable SIMD

Walk through both flagship numeric packages in the [Scientific & SIMD cookbook](/docs/cookbook-sci-simd):

| Example | What it shows | Command |
| --- | --- | --- |
| [`sci_interval_ad/`](https://github.com/odvcencio/kuda/tree/main/examples/sci_interval_ad) | `Interval64`, strided `View2D` transpose, `GradTape64`, `verify` proof, and `wasm32` kernel | `kuda test examples/sci_interval_ad && kuda verify examples/sci_interval_ad && kuda run examples/sci_interval_ad` |
| [`verified_simd/`](https://github.com/odvcencio/kuda/tree/main/examples/verified_simd) | Portable `[8]f32` SIMD loop (native + zero-import `wasm32` `simd128`), `@deterministic`, `@realtime`, `verify` invariant | `kuda test examples/verified_simd && kuda verify examples/verified_simd && kuda build --target=wasm32 examples/verified_simd/main.kd /tmp/verified_simd.wasm` |
| [`native_kernel/`](https://github.com/odvcencio/kuda/tree/main/examples/native_kernel) | Pure numeric kernel targeting native executables and WebAssembly exports | `kuda check examples/native_kernel` |
| [`gopkg_kernel.kd`](https://github.com/odvcencio/kuda/blob/main/examples/gopkg_kernel.kd) | Dual-mode `--target=gopkg` kernel for zero-cgo Go consumers ([guide](/docs/go-interop-and-selfhosting)) | `kuda check examples/gopkg_kernel.kd` |

Build the freestanding scientific WebAssembly module:

```sh
kuda build --target=wasm32 examples/sci_interval_ad/kernel.kd /tmp/sci_kernel.wasm
```

## Web, browser 3D & OpenPBR

All 3D rendering examples run purely on Kuda's built-in stack (`std.scene`, `std.scene3d`, `std.camera`, `std.render`, `std.water`, `x.browser`):

| Example | What it shows | Command |
| --- | --- | --- |
| [`browser_scene/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_scene) | Minimal `std.scene` + `x.browser` 3D scene ([guide](/docs/browser-scenes)) | `kuda check examples/browser_scene` |
| [`browser_openpbr/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_openpbr) | Interactive OpenPBR clearcoat, brushed metal, and fuzz comparison | `kuda check examples/browser_openpbr` |
| [`browser_water/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_water) | Interactive `std.water` surface with pointer raycasting | `kuda check examples/browser_water` |
| [`browser_motion/`](https://github.com/odvcencio/kuda/tree/main/examples/browser_motion) | Kinetic sculpture with camera history cut/preserve handling ([camera guide](/docs/camera-and-film)) | `kuda check examples/browser_motion` |
| [`scene3d_wasm/`](https://github.com/odvcencio/kuda/tree/main/examples/scene3d_wasm) | `std.scene3d` transform buffer helper targeting WebAssembly | `kuda check examples/scene3d_wasm` |
| [`studio_3d_netplay.kd`](https://github.com/odvcencio/kuda/blob/main/examples/studio_3d_netplay.kd) | Deterministic Q16.16 `@step` simulation, `@wire` packets, coarse 64-byte uniform slab | `kuda check examples/studio_3d_netplay.kd` |
| [`web_3d_app.kd`](https://github.com/odvcencio/kuda/blob/main/examples/web_3d_app.kd) | Hybrid Kuda web + 3D GPU/SIMD bundle with GSXM framing | `kuda check examples/web_3d_app.kd` |
| [`gosx_island.kd`](https://github.com/odvcencio/kuda/blob/main/examples/gosx_island.kd) | Freestanding `wasm32` + JS island mailbox example | `kuda check examples/gosx_island.kd` |

## Selena shaders & path tracing

Explore [`examples/selena/`](https://github.com/odvcencio/kuda/tree/main/examples/selena) and walk through the full pipeline in the [3D & Selena cookbook](/docs/cookbook-3d-selena):

- **Core pipeline:** [`compile/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/compile), [`dispatch/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/dispatch), [`graph/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/graph), [`graph_tests/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/graph_tests), [`stream/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/stream), [`limits/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/limits)
- **Materials & optics:** [`color/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/color), [`pbr/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/pbr), [`ggx/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/ggx), [`metal/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/metal), [`fibers/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/fibers), [`volume/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/volume), [`post/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/post)
- **Geometry, sampling & tracing:** [`fields/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/fields), [`micropolygons/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/micropolygons), [`sampling/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/sampling), [`trace/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/trace), [`transport/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/transport), [`feedback/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/feedback), [`window_tests/`](https://github.com/odvcencio/kuda/tree/main/examples/selena/window_tests)

```sh
kuda test examples/selena/graph
kuda selena --plan examples/selena/graph/scene.sel
```

Also see the [Cryptographic verification](/docs/crypto-verification) chapter (`scripts/test_kudac_wycheproof.kd` `1,977/1,977`, `scripts/test_kudac_crypto_diff.kd` `168/168`), [Portable GPU & autodiff](/docs/portable-gpu-and-autodiff) (`@kernel`, `@grad`), and [Fast builds & distribution](/docs/fast-builds-and-distribution) (`kuda run bench/flagship -- /abs/path/to/kuda`).

## `.kdm` markup

| Example | What it shows |
| --- | --- |
| [`site/pages/views.kdm`](https://github.com/odvcencio/kuda/blob/main/site/pages/views.kdm) | Production `.kdm` templates powering this documentation site |
| [`examples/app.kdm`](https://github.com/odvcencio/kuda/blob/main/examples/app.kdm) | Layout, conditionals, keyed loops, and match composition |
| [`examples/verified_checkout.kdm`](https://github.com/odvcencio/kuda/blob/main/examples/verified_checkout.kdm) | `@island` state machine syntax with contract annotations |

Note that `examples/fullstack_kdm/` and `examples/kuda_board/` are historical layouts written for the retired Go compiler and do not build under the current native compiler. See [Kuda Markup (`.kdm`)](/docs/kuda-markup) for current package rules and [examples/README.md](https://github.com/odvcencio/kuda/blob/main/examples/README.md) for the full list.
