# Kuda Examples

Runnable examples showing Kuda with zero external dependencies across CLI/systems programming, formal verification, scientific computing and portable SIMD, browser 3D/OpenPBR, Selena shaders, and `.kdm` markup.

Run commands from the repository root with `kuda` on your `PATH` (or replace `kuda` with the absolute path to your standalone compiler binary).

## CLI & Systems

| Example | What it shows | Command |
| --- | --- | --- |
| [`hello_cell.kd`](hello_cell.kd) | `@wire` GSXM and `CELLBIN` headers, unit-typed budgets, lexical `arena`, minimal `uses` row | `kuda run examples/hello_cell.kd` |
| [`sealed_service/`](sealed_service/) | Zero-dep `std.http` + `std.web` signed sessions + `std.json` + `@constant_time` tag check with in-process tests | `kuda test examples/sealed_service && kuda run examples/sealed_service` |
| [`kdgrep/`](kdgrep/) | Zero-alloc CLI grep using `std.core`, `arena`, and `/fs:ro` capability | `kuda run examples/kdgrep -- main examples/kdgrep/main.kd` |
| [`wc_script.kd`](wc_script.kd) | Executable KudaScript line/byte counter | `kuda run examples/wc_script.kd -- examples/wc_script.kd` |
| [`settings_script.kd`](settings_script.kd) | Key/value config parser using `std.text` `Cut` | `kuda check examples/settings_script.kd` |
| [`workspace_demo/`](workspace_demo/) | Multi-file package with generics, `@derive`, and `std.core` | `kuda run examples/workspace_demo` |
| [`primitives_showcase.kd`](primitives_showcase.kd) | Units (`Bytes`, `Duration`), `cap` declarations, enums, and core types | `kuda check examples/primitives_showcase.kd` |
| [`phase14_maturity.kd`](phase14_maturity.kd) | Const-folded fixed arrays, receiver methods, and `alt { timeout(...) }` arms | `kuda run examples/phase14_maturity.kd` |
| [`systems_showcase.kd`](systems_showcase.kd) | Traits, bounded generics, linear `drop()`, typed error unions, `@unit`, `@wire` bitfields, `@step` (`@specialize`/`@bits` gated by `KD2415` natively) | `kuda lint --strict examples/systems_showcase.kd` |
| [`concurrent_pipeline.kd`](concurrent_pipeline.kd) | `@budget`, race-free `par`, cancellation tokens, and disk-write budgets | `kuda check examples/concurrent_pipeline.kd` |
| [`fsm_tx.kd`](fsm_tx.kd) | `@fsm` state machine transitions paired with `std.sci` | `kuda check examples/fsm_tx.kd` |

## Verification & Formal Proofs

| Example | What it shows | Command |
| --- | --- | --- |
| [`verify_wal.kd`](verify_wal.kd) | Hermetic `memfs.faulty` + `simclock.virtual` WAL crash-recovery `verify` proofs | `kuda verify examples/verify_wal.kd` |
| [`lrat/`](lrat/) | Verified DIMACS CNF / LRAT unsatisfiability proof checker with `--seal=strict --facts` | See [`lrat/README.md`](lrat/README.md) |
| [`verified_checkout.kdm`](verified_checkout.kdm) | Reactive `.kdm` island with `@invariant` state constraints | `kuda lint examples/verified_checkout.kdm` |

## Scientific & SIMD

| Example | What it shows | Command |
| --- | --- | --- |
| [`sci_interval_ad/`](sci_interval_ad/) | Outward-rounded `std.sci` `Interval64`, strided `View2D` transpose, `GradTape64` reverse-mode AD, `verify` proof, and `wasm32` kernel | `kuda test examples/sci_interval_ad && kuda verify examples/sci_interval_ad && kuda run examples/sci_interval_ad` |
| [`verified_simd/`](verified_simd/) | Fixed-size `[8]f32` SIMD loop (native + freestanding `wasm32` `simd128`), `@deterministic`, `@realtime`, and proved `verify` window invariant | `kuda test examples/verified_simd && kuda verify examples/verified_simd && kuda build --target=wasm32 examples/verified_simd/main.kd /tmp/verified_simd.wasm` |
| [`native_kernel/`](native_kernel/) | Pure numeric kernel targeting native executables and WebAssembly exports | `kuda check examples/native_kernel` |
| [`gopkg_kernel.kd`](gopkg_kernel.kd) | Dual-mode `--target=gopkg` kernel example for zero-cgo Go consumers | `kuda check examples/gopkg_kernel.kd` |

For the pure WebAssembly scientific kernel:

```sh
kuda build --target=wasm32 examples/sci_interval_ad/kernel.kd /tmp/sci_kernel.wasm
```

## Web, Browser 3D & OpenPBR

| Example | What it shows | Command |
| --- | --- | --- |
| [`browser_scene/`](browser_scene/) | Minimal `std.scene` + `x.browser` 3D scene | `kuda check examples/browser_scene` |
| [`browser_openpbr/`](browser_openpbr/) | Interactive OpenPBR clearcoat, brushed metal, and fuzz comparison | `kuda check examples/browser_openpbr` |
| [`browser_water/`](browser_water/) | Interactive `std.water` surface with pointer raycasting | `kuda check examples/browser_water` |
| [`browser_motion/`](browser_motion/) | Kinetic sculpture with camera history cut/preserve handling | `kuda check examples/browser_motion` |
| [`scene3d_wasm/`](scene3d_wasm/) | `std.scene3d` transform buffer helper targeting WebAssembly | `kuda check examples/scene3d_wasm` |
| [`studio_3d_netplay.kd`](studio_3d_netplay.kd) | Deterministic Q16.16 `@step` simulation, `@wire` packets, and coarse 64-byte uniform slab | `kuda check examples/studio_3d_netplay.kd` |
| [`web_3d_app.kd`](web_3d_app.kd) | Hybrid Kuda web + 3D GPU/SIMD bundle with GSXM framing | `kuda check examples/web_3d_app.kd` |
| [`gosx_island.kd`](gosx_island.kd) | Freestanding `wasm32` + JS island mailbox example | `kuda check examples/gosx_island.kd` |

## Selena Shaders & Path Tracing

The [`selena/`](selena/) directory groups focused shader, transport, material, and graph examples:

- Core pipeline: [`compile/`](selena/compile/), [`dispatch/`](selena/dispatch/), [`graph/`](selena/graph/), [`graph_tests/`](selena/graph_tests/), [`stream/`](selena/stream/), [`limits/`](selena/limits/)
- Materials & optics: [`color/`](selena/color/), [`pbr/`](selena/pbr/), [`ggx/`](selena/ggx/), [`metal/`](selena/metal/), [`fibers/`](selena/fibers/), [`volume/`](selena/volume/), [`post/`](selena/post/)
- Geometry, sampling & tracing: [`fields/`](selena/fields/), [`micropolygons/`](selena/micropolygons/), [`sampling/`](selena/sampling/), [`trace/`](selena/trace/), [`transport/`](selena/transport/), [`feedback/`](selena/feedback/), [`window_tests/`](selena/window_tests/)

## `.kdm` Markup & Media

| Example | What it shows |
| --- | --- |
| [`app.kdm`](app.kdm) | Styled `.kdm` layout component |
| [`fullstack_kdm/`](fullstack_kdm/) | Multi-page `.kdm` storefront layout, checkout, and dynamic product route |
| [`kuda_board/`](kuda_board/) | Multi-page `.kdm` task board with reusable card components |
| [`verified_checkout.kdm`](verified_checkout.kdm) | Island state machine with compile-time `@invariant` checks |
| [`hype_video/deck.md`](hype_video/deck.md) | Video/presentation deck metadata using `shader:aurora` |
| [`score.eos`](score.eos) | Small Eos score sample |

## When to reach for Shimu

Kuda ships everything needed to build native CLIs, servers, scientific kernels, verified proofs, browser modules, Selena shaders, and 3D rendering (`std.selena`, `std.render`, `std.scene3d`, `std.gpu`, `std.window`, and `stdlib/browser/*`) with zero external dependencies. When you want a batteries-included web framework layered on top of `std.http` and `std.web` — file routing, zero-alloc chunked SSR, reactive `.kdm` auto-splitting (`shimu split`), CSRF/OAuth/session actions, KDB v1 live binary DOM patches + `optimistic.js`, reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2 + ALPN + PQ mesh hub, verification/release tooling, and web utilities — layer [Shimu](https://shimu.m31labs.dev) on top and start from a template:

```sh
shimu new my-app --template reactive   # api|fullstack|dashboard|slides|reactive
```
