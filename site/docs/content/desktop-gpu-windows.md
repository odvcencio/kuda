# Desktop GPU and native windows

[[toc]]

Kuda renders natively across Linux, macOS, and Windows with zero CGo, zero `dlopen`, and zero browser engines — while keeping capability permissions minimal (`/window:rw` and `/gpu:rw`). This chapter covers each platform's window and GPU presentation path, the allocation-free [`std.gpu`](/api/std.gpu) packet and lifetime primitives, and pinned sandboxed desktop worker processes via [`std.cell.SpawnPinned`](/api/std.cell#SpawnPinned).

## Platform matrix

| Platform | Window & software path | GPU presentation path | Linking & flags |
| --- | --- | --- | --- |
| `linux/amd64` | [`std.window`](/api/std.window) speaks core X11 wire protocol directly over `/tmp/.X11-unix/X<display>` (XRGB8888 top-down pixels, live X11 resize & Linux gamepad `#560`; reads `MIT-MAGIC-COOKIE-1` when present) | `gpu.present_spirv` presents a compute dispatch through an XCB Vulkan swapchain (`libxcb.so.1` linked only when window APIs are used) | Default build for X11; `--wayland-display` (`#722`) or `--direct-display` swap in Wayland or console/headless Vulkan runtimes |
| `linux/amd64` (`--wayland-display`) | Native Wayland surface (`#722`) | Pure-GPU Wayland Vulkan WSI swapchain | `kuda build --wayland-display -o viewer viewer.kd` |
| `linux/amd64` (`--direct-display`) | Unavailable (`Window.Present` is disabled in this mode) | `VK_KHR_display` on the active foreground Linux virtual console, or `VK_EXT_headless_surface` for hidden windows | `kuda build --direct-display -o viewer viewer.kd` (only the Vulkan loader is required) |
| `darwin/arm64` | Native Cocoa/Metal layer window via `selena.OpenGraphWindow` / `OpenGraphWindowMode` | Full multi-pass Selena graphs via `OpenWindowGraph`, `SubmitGraph`, `ResizeGraph`, plus standalone `selena.DispatchCompute` | Built-in Metal backend; `PollDesktopWindow` for full desktop input |
| `windows/amd64` | [`std.window`](/api/std.window) via Win32 GDI (XRGB8888 pixel buffers, keyboard/mouse/gamepad/pen input) | `window.accelerate()` + `window.overlay(vertices, indices)` for straight-alpha indexed triangles over an accelerated 3D scene | Built-in PE32+ Win32 runtime (also `window.mesh`, `scene`, `draw`, `blit`, `flip`, `finish`, `drop`, `readback`) |

## Cross-platform window API (`std.window`)

[`std.window`](/api/std.window) exposes a thin XRGB8888 window surface requiring `/window:rw`:

- `window.Open(title, width, height, visible)` — opens a window (`1..4096` per axis, `title.len <= 1024`)
- `w.Present(pixels)` — presents a top-down `[]u32` buffer of `PackRgb(r, g, b)` words
- `w.Poll(&mut ev)` — populates `WindowEvent { focused, key_char, pointer_x, pointer_y, buttons, wheel_y, draw_cursor, keys: [256]bool }`
- `w.SetTitle(title)`, `w.Wait(ms)` (capped at 100 ms), `w.Close()`

Low-level `window.poll(raw)` accepts at least 269 `i32` slots on Linux (273 enables direct-display `wheel_y` and `draw_cursor`) and at least 271 slots on Windows to include pen pressure and contact (`std.window.Poll` passes 269 slots on Windows, omitting pen data): keys `0..255`, focus (`256`), last character (`257`), pointer X/Y/buttons (`258..260`), game controller (`261..268`), pen pressure `0..1024` (`269`), pen contact (`270`), vertical wheel delta (`271`), and cursor-visibility flag (`272`). `window.paste_text(out)` copies UTF-8 clipboard text after explicit user paste.

## Linux Vulkan presentation and `--direct-display`

To present a Vulkan compute shader on Linux `amd64`, declare both `/gpu:rw` and `/window:rw`, open a fixed-size window with `std.window.Open`, and call `gpu.present_spirv(spv, entry, inputs, strides, groups, width)`.

- Bindings follow `gpu.dispatch_spirv`, with a final stride of `4` bytes (one top-down XRGB word per pixel).
- Return codes: `0` = success, `1..8` = compute API errors, `9` = surface error, `10` = swapchain setup/acquisition, `11` = presentation error (`2` on unsupported targets).
- **X11/XCB mode (default):** creates the Vulkan device and swapchain per submission and releases them before returning; links `libxcb.so.1` only when window APIs are used. Compute-only programs require only the Vulkan loader.
- **Direct display mode (`--direct-display`):**

```sh
kuda build --direct-display -o viewer viewer.kd
```

Visible windows attach to a `VK_KHR_display` plane/mode on the foreground Linux virtual console (Ctrl+Q ends polling; always close the window to restore the terminal). Hidden windows use `VK_EXT_headless_surface` without claiming a physical monitor. Unlike X11 mode, `--direct-display` retains the Vulkan device, surface, and swapchain between frames with per-image presentation semaphores.

- **Direct console mouse (`KUDA_MOUSE_DEVICE`):** set `KUDA_MOUSE_DEVICE=/dev/input/eventN` on a foreground console to read a relative Linux evdev mouse (checks relative X/Y axes and left button; hidden windows never open a mouse). When `WindowEvent.draw_cursor` is true, draw a cursor at `(pointer_x, pointer_y)`.
- **Adapter pinning (`KUDA_VULKAN_DEVICE`):** set `KUDA_VULKAN_DEVICE=gpu` to exclude software adapters, or `KUDA_VULKAN_DEVICE=gpu:<exact name>` to require one specific Vulkan device on Linux dispatch and presentation paths.
- **Virtual display capture & replay ([`std.evdev`](/api/std.evdev)):** on a hidden `--direct-display` window, `gpu.present_capture_spirv(spv, entry, inputs, strides, groups, width, columns, pixels)` copies the centered frame plus black margins from a BGRA8 headless swapchain (requiring `/gpu:rw`, `/window:rw`, and transfer support in both directions; ordinary presentation stays on the device). For headless input replay, feed 24-byte little-endian Linux `input_event` packets to the zero-capability `evdev.MousePacket(&mut mouse, packet, width, height, &mut wheel)` decoder, which publishes motion and buttons together on `SYN_REPORT` and returns `true` on button edges or `SYN_DROPPED`.

## macOS Metal `GraphSession` lifecycle

On Apple Silicon macOS, compile a Selena graph once with `selena.CompileNativeGraph` and keep the device, command queue, pipelines, buffers, and targets alive inside a `selena.GraphSession`.

### Offscreen vs windowed sessions

1. **Offscreen:** `OpenGraph(&program, stages, &frame, inputs, slots, &mut session)` (`slots` in `1..3`, requires `/gpu:rw`).
2. **Windowed:** `OpenGraphWindowMode(title, width, height, mode)` (`WindowForeground`, `WindowPassive`, `WindowHidden`, optionally OR'd with `WindowLockAspect`), then `OpenWindowGraph(&program, stages, &frame, inputs, slots, window.handle, &mut session)` (main thread, requires `/window:rw` and `/gpu:rw`).
3. Mark dynamic uniforms or uploads with `perFrame: true` at open; pass exactly those blocks to `SubmitGraph(&session, perFrameInputs)` to receive a ticket.
4. Poll non-blockingly with `PollGraph(&session, ticket)` or finish and release in one call with `CollectGraph(&session, ticket, pixels, feedback)` (`pixels` is `width * height * 4` RGBA8 offscreen, or empty for windowed BGRA8 presentation; `feedback` is `64` bytes or empty).
5. On teardown, drain with `CloseGraph(&mut session)` **before** calling `CloseGraphWindow(&mut display)`. Closing a window with an attached session returns `GraphBusy`.

### Input polling and live resize

- `PollGraphWindow(&mut display)` replaces all delta fields on every call (`dragX`, `dragY`, `scrollY`, `arrowX`, `arrowY`, `plusMinus`, `spacePressed`, `rPressed`, `homePressed`, `doubleClicked`, `resized`, `minimized`, `closed`, `focused`). Consume them before the next poll and skip minimized frames.
- `PollDesktopWindow(&mut display)` returns a `DesktopInput` with absolute drawable-pixel `(x, y)`, left button `pressed`, one `keyPressed`/`keyCode`/`character` event, and modifier booleans (`shift`, `control`, `option`, `command`). Escape and Command-W go to your app; Command-Q requests graceful close.
- **Resizing:** Stop submitting, collect **every** outstanding ticket (even ready ones hold their old slot until collected), and call `ResizeGraph(&session, display.width, display.height)`. Pipelines, geometry, history, and fixed targets survive unchanged; only resized targets reallocate (with old + new live simultaneously so failure leaves the session intact).

### Status codes (`selena.GraphMessage`)

| Code | Constant | Meaning |
| --- | --- | --- |
| `1..4` | `GraphInvalid`, `GraphUnsupported`, `GraphDevice`, `GraphLibrary` | Bad graph/bindings, no backend, device or Metal library failure |
| `5..8` | `GraphPipeline`, `GraphResources`, `GraphEncode`, `GraphExecution` | Pipeline, allocation, command encoding, or execution failure |
| `9..12` | `GraphBindings`, `GraphMesh`, `GraphExtent`, `GraphIndirect` | Binding mismatch, mesh error, size out of bounds, or GPU-checked invalid indirect draw |
| `13..16` | `GraphBusy`, `GraphStale`, `GraphPending`, `GraphWindow` | All slots/session busy, collected/closed handle, work still running, or window size mismatch |

Limits: one window and up to eight sessions per process, up to 2,048 px per axis (subject to `maxSide`).

Run the Metal examples and verification suites on Apple Silicon:

```sh
kuda run examples/selena/metal -- --live
kuda run examples/selena/window_tests
kuda run examples/selena/window_tests -- --visible
kuda run examples/selena/graph_tests
```

On non-macOS hosts, run portable validation tests without a GPU:

```sh
kuda test examples/selena/metal
kuda test examples/selena/graph_tests
```

## Windows accelerated overlays

On `windows/amd64`, after opening a window with `std.window.Open`, call `window.accelerate()` and draw straight-alpha indexed triangles directly over the scene with `window.overlay(vertices, indices)`:

- Each vertex packs 6 `f32` values: `(r, g, b, a, x, y)` (straight color and alpha in `[0, 1]`, pixel coordinates from top-left).
- Each triangle uses 3 `u16` indices.
- Blending runs in submission order and restores previous mesh state; both slices may be reused immediately after the call returns.
- Requires `/window:rw`; returns `false` for invalid batches or unavailable contexts. Call `window.readback` before `window.flip()` only when a CPU capture is needed.

## Allocation-free `std.gpu` runtime primitives

[`std.gpu`](/api/std.gpu) supplies six backend-independent, zero-allocation modules for building coarse `/gpu` command streams (upholding `KD7001` — see [Architecture invariants](/docs/architecture-invariants)):

| File | Key types & functions | Purpose |
| --- | --- | --- |
| `kfg4.kd` | `Kfg4Graph`, `Kfg4Validate`, `Kfg4Decode`, `Kfg4Encode`, `Kfg4PixelFormatBytes` | Versioned KFG4 frame-graph packet (`magic = 0x3447464b`, `version = 4`); removes preview 2048 px / 16 MiB caps with strict fail-closed validation (up to 64 buffers/images/shaders/passes) |
| `layout.kd` | `AlignUpU32`, `AlignUpU64`, `RowLayout`, `CopyRows`, `DeviceBox` | Power-of-two alignments, WebGPU 256-byte row-pitch layout, safe row copies, and device scissor boxes |
| `lease.kd` | `ResourceId`, `Fence`, `LeaseTracker` | Fixed-capacity open-addressed GPU resource lease tracker with atomic submit, out-of-order fence completion, device-loss retirement, and strict FIFO reclaim |
| `ring.kd` | `RingSlice`, `FrameRing` | Per-frame linear staging ring allocator |
| `cache.kd` | `CacheKey`, `CacheKeyHashBytes`, `LruIndex`, `CacheHeader`, `DecodeCacheHeader` | Domain-separated 128-bit cache keys, lease-aware LRU index (no implicit destruction), and 48-byte LE framing |
| `sim.kd` | `SimOp`, `GpuSim` | Coarse GPU simulation operator descriptor |

## Pinned desktop worker cells (`std.cell.SpawnPinned`)

On `darwin/arm64` and `windows/amd64`, isolate untrusted or heavy rendering workers behind OS sandboxes (`sandbox-exec` on macOS, AppContainer + single-process job object on Windows) verified against trusted embedded bytes:

```sh
kuda build --platform=windows/amd64 -o worker.exe worker.kd
kuda build --platform=windows/amd64 --embed worker=worker.exe -o supervisor.exe supervisor.kd
```

```kuda no_check
// Supervisor snippet (requires /fs:ro, /proc:exec on darwin/arm64 or windows/amd64).
var config: cell.CellConfig
config.binary_path = path
config.shm_fd = -1
var worker = cell.SpawnPinned(config, @embed_bytes("worker"))
guard worker.err == 0 else {
    return 1
}
defer cell.Close(&mut worker.val)
```

Communicate over framed pipes using `WriteFrame` / `ReadFrame` in the supervisor and `ReadFrameStdio` / `WriteFrameStdio` in the worker. See [Cells and sealing](/docs/cells-and-sealing) for Linux `rfork` / seccomp sealing and full `std.cell` lifecycle details.

- **Linux helper descriptor cleanup:** before applying a worker's `nofile` limit, the Linux cell helper closes unrelated supervisor descriptors starting at fd 3 (keeping standard descriptors `0..2`, its own pipes, and the shared-memory fd) so supervisors holding many open files or GPU resources can still spawn cells with a smaller file limit.
- **Windows supervisor pipes & local Unix sockets:** `proc.start_pipes` launches unisolated child processes on `windows/amd64` with stdin/stdout pipes for supervisor message exchange (accepting empty environment lists and empty working directories only; non-empty values fail with error `38`), with exit status collected via `proc.wait_nb`. Windows programs can also host local Unix stream sockets in parallel tasks (used by Factotum services).
- **Cell DNS-over-TCP fallback:** outbound-only `std.https` clients in sandboxes that deny UDP bind automatically fall back to TCP DNS against the same resolver, keeping the same question/answer validation and bounded timeouts.

## Related chapters

- [3D scenes hub](/docs/scene3d) — Kuda's 3D stack overview
- [Portable GPU & autodiff](/docs/portable-gpu-and-autodiff) — cross-GPU `@kernel` lowering (`ptx|wgsl|metal|spirv`), Vulkan uniform slot `S`, Metal BF16/`_Params`, and `@grad`
- [Selena pass graphs](/docs/selena-graphs) — writing graphs that run on both WebGPU and Metal
- [Architecture invariants](/docs/architecture-invariants) — `KD7001` coarse `/gpu` boundary rules
- [Cells and sealing](/docs/cells-and-sealing) — sandboxing workers on Linux, macOS, and Windows
- [Targets](/docs/targets) — cross-compiling for all desktop, mobile, and browser targets
