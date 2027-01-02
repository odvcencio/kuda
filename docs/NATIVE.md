# Build native programs

This page is for people who ship Kuda programs. It lists the platforms and other targets, the generators for GPU kernels, and the steps of a release. The [compiler manual](../kudac/standalone/README.md) explains each command in depth.

Build a program for this machine and start it:

```sh
kuda build -o wc examples/wc_script.kd
./wc README.md
```

It prints the name of the file with its number of lines and bytes. The compiler writes the executable itself. It needs no C compiler, assembler, linker or SDK.

The compiler keeps a copy of the program in `~/.cache/kuda/build`, and the next build with the same input takes it from there. `--no-cache` turns this off. [The build cache](../kudac/standalone/README.md#the-build-cache) says what the copy depends on and how to clear the folder.

## Choose a CPU and measure a build

```sh
kuda build --cpu=generic -o wc examples/wc_script.kd
kuda build --cpu=native --pgo-train=README.md -o wc-local examples/wc_script.kd
```

Use `--cpu=generic` (the default) for distribution. It targets SSE2 on amd64 and NEON on arm64. On Linux amd64, `--cpu=native` looks for AVX2 and FMA on the build machine. Use `--cpu=haswell` only for amd64 machines that support both features. A binary built for those instructions can fail on an older CPU.

`--fast` and `-O0` select the direct compiler. `-O2` selects the default optimizing compiler. Use `--simd=scalar` to compare a loop with its scalar version. `--fast-math` separately allows the optimizer to regroup floating-point sums and fuse multiply-add operations in dot products. This can change the result. Leave it off when the order of rounding matters.

On amd64, both compilers use branch-free casts from `f32` and `f64` to `u8`, `u16` and `u32`. For example, `254.75 as u8` gives `254` and `256.0 as u8` gives `255`. Negative inputs and NaN give zero. Positive infinity gives the largest value of the destination type.

On amd64, `-O2` can pack independent `f32`, `f64`, `i32` and `u32` operations in fixed-trip loops (`for i in 0..4` and `for i in 0..8` for 4-byte lanes; `for i in 0..2` and `for i in 0..4` for `f64`). Generic SSE2 builds run double-width batches as two 128-bit halves. On Linux amd64 with AVX2, `--cpu=native` (or `--cpu=haswell`) uses one 256-bit vector. Float lanes cover independent loads, scalar broadcasts, stores, addition, subtraction, multiplication, division, square root and ordered comparisons that select the smaller or larger input. Integer lanes (`i32`/`u32`) cover addition, subtraction, bitwise `&`/`|`/`^` and, on AVX2 builds only, multiplication (`vpmulld`; SSE2 lacks `pmulld`). Products and sums round separately; for `1.0f32 / math.sqrt(x)`, the compiler rounds the square root before dividing.

On amd64, `-O2` can also strip-mine dynamic `for i in 0..n` loops over the same element types when `n` is a loop-invariant `u64`, all accesses are `MGlobal` or `MFrame` values with no aliasing writes (exact same-offset in-place elementwise read/write is allowed, and non-identical offsets require a dominating upper bound keeping byte ranges disjoint within `MirSpanLimit`), and scalar broadcasts do not alias writes. The generated code runs a full-width vector loop while remaining iterations are at least the vector width, executes `vzeroupper` after wide AVX2 loops, and falls through to a scalar epilogue for the tail.

On arm64, `-O2` has full NEON parity with amd64 for `f32`, `f64`, `i32` and `u32`: fixed-trip `for i in 0..4` and `for i in 0..8` loops (4-byte lanes as one or two 4-lane NEON halves) and `for i in 0..2` and `for i in 0..4` loops (`f64` as one or two 2-lane `.2d` halves), including native integer multiplication (`mul.4s`), plus dynamic strip-mined `for i in 0..n` loops with scalar epilogues. Ordered min/max uses `fcmgt` and `bsl` so ties and unordered (`NaN`) inputs keep the second operand, matching scalar semantics. Register allocation stays strictly within caller-saved `v3..v7` and `v16..v23`.

On `wasm32`, `--target=wasm32` completes 3-way SIMD parity (`amd64` SSE2/AVX2, `arm64` NEON, `wasm32` `simd128` with prefix `0xfd`): explicit `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` (`#631`) plus elementwise `[M]f32` loops (`+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, in-place updates, and scalar tails) lower directly to 128-bit WebAssembly vector instructions without external imports.

## Fast builds: on-demand stdlib, `.kfc`, `--jobs`, and `kuda daemon`

`v0.26.0` combines four orthogonal build-speed layers with bit-exact parity against cold single-threaded builds:

- **Lazy on-demand bundled library checking (`#719`):** when checking or building against bundled `std.*`/`x.*` libraries, only transitively reachable function bodies are checked (root packages stay eagerly checked). On single-function synthetic probes: `std.selena` `5.6×` check / `4.3×` total (`191 -> 44 ms`), `std.render` `5.4×` check / `4.1×` total (`231 -> 57 ms`), `std.http` `3.0×` check / `1.6×` total (`21 -> 13 ms`).
- **4-target `KDFN1`/`.kfc` per-function cache (`#669`, `#718`, `#726`):** content-addressed single-file indexed relocatable function blobs (`kuda-fn-cache-v4`) cover `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64` with cross-target isolation and bit-exact parity.
- **Parallel MIR codegen (`--jobs=<N>`, `-j <N>`, `KUDA_JOBS=<N>`, `#675`, `#718`, `#726`):** compiles cache-missed MIR functions across forked CoW workers (`1..16`, auto up to 4 when `nfunc >= 64`) targeting all four native platforms from a **Linux host** (`mir_parallel.kd` disables workers on macOS and Windows hosts; `1.11×` `linux/amd64`, `1.23×` `linux/arm64`, `1.08×` `darwin/arm64` on self-builds). `--facts` disables both parallel MIR and the `.kfc` cache.
- **Warm CoW fork server (`kuda daemon start|stop|status`, `#720`, `#725`):** Linux-only `AF_UNIX` `KDD1` server (`0700` dir, `0600` socket, symlink refusal, `SO_PEERCRED` peer-UID check, fast inode-tuple check with SHA-256 fallback). Pre-warming `unpackRuntime()` and self-hash cuts warm cached build latency **2.4×–2.7×**: `hello_cell` `8.68 -> 3.26 ms`, `lrat` `10.04 -> 3.95 ms`, `std.http` `12.11 -> 4.97 ms`. Pass `--daemon` or set `KUDA_DAEMON=1` on `check`/`build`.

## Automatic differentiation (`@grad`) and portable `@kernel`

- **MIR-lowered `@grad` (`#670`):** annotate pure scalar functions (`f32`/`f64`, arity `1..8`, no `uses` rows) with `@grad` and invoke `@grad_of(f, ...)` or `@value_and_grad(f, ...)` for compile-time reverse-mode SSA AD directly on MIR (strict IEEE-754 without fast-math reassociation, zero heap allocation, `@realtime(alloc = 0)` compatible, `KD2602` fail-closed outside the differentiable fragment). Cross-platform runtime verification beyond `linux/amd64` remains pending.
- **Portable cross-GPU `@kernel` (`#668`, `#714`):** compile pure pointwise `@kernel` functions to `--target=ptx|wgsl|metal|spirv` (Vulkan 1.3 SPIR-V with `NoContraction` on strict float arithmetic, signed-zero + NaN-preserving `min`/`max` across direct WGSL/SPIR-V, optional scalar uniform buffer binding at slot `S`, Metal BF16 stride-2 + `_Params` at `buffer(2S)`). Every `@kernel` function passes the fail-closed `km_verify_kernel` SSA/type/slot/declaration-order/dominance/liveness/dead-branch-provenance/bounds verifier before and after `km_optimize_kernel` (fail-safe `u32`/`f32` constant folding preserving `NaN`/`±Inf`/`-0.0`, safe algebraic/short-circuit identities excluding float `x*0.0`, `x+0.0`, and sNaN-sensitive `x*1.0`, persistent dead-branch tracking with provenance for idempotent DCE, guard-scoped pure CSE, and liveness-based DCE that preserves reachable slice-load bounds checks; implicit FMA contraction is off by default to preserve strict IEEE-754 rounding). Legacy unannotated `--target=ptx` remains byte-identical via `ptx_emit_module`. Read-only `KernelModule` accessors (`KernelParseModule`, `KernelCount`, `KernelName`, `KernelParam*`, `KernelNode*`, `KernelStore*`) back `selena_compiler.LowerKernelToSir` (and `LowerKernelToSirWithAbi`), which lowers `@kernel` functions into verified `SirModule`s (enforcing the 8 storage-buffer cap, emitting `params.elements` by default for WGSL dispatch parity with optional scalar-free Vulkan mode, using reserved `kuda_k_*` globals, `SirStruct*`-safe names, deduplicated/resettable owned name storage via `SirResetKernelNames`, `u32` `Bitcast` float materialization for WGSL safety, `!(a == b)` for `f32 !=`, signed-zero + NaN-propagating `min`/`max`, and strict-rounding `aux=1` metadata; Selena's `emit_spirv.kd` does not yet emit `OpDecorate NoContraction` from `aux`) and fails closed on `tanh`, `ceil`, `rsqrt`, and BF16 buffers (no matching `SirOp`/`SirScalar`). Native CPU scalar execution runs from the exact same `.kd` file; real cross-vendor GPU silicon dispatch parity remains unverified.

On both amd64 and arm64, `-O2` lowers `math.sqrt`, `math.sin`, `math.cos`, `math.tan`, `math.exp`, `math.atan2`, `math.hypot`, `math.asin`, `math.acos` and bit-exact `math.copysign` directly in MIR (zero `math` fallbacks remain). After emitting each MIR function, the internal `mirAuditEmit` pass (`kudac/standalone/mir_verify.kd`) runs automatically to verify that `endPC >= startPC`, the function index is in range, and every reachable block's `pc` stays inside `[startPC, endPC]`. (This check is always on; it is not gated by a CLI flag.)

On both amd64 and arm64, loop-invariant `MAddr` address calculations are hoisted once before the vector parts or strip-mined loop. The compiler keeps the scalar loop when it cannot rule out dependencies between lanes, when a bounds check remains in the loop or when a packed value would spill. Use `--proof-opt=count` for the total number of loops with vector code, or inspect `vectors` and `mir_fallback` in the `--facts` output for each function.

The second command **runs your program** once on Linux with `README.md` as its argument, then rebuilds it using the measured counts. Choose a representative input that is safe to run. The training program can write files or perform other operations just as it would when run by hand. See [how to use measured counts](../kudac/standalone/README.md#use-measured-counts).

### Build a visibility mask

Each set bit identifies a lane with a nonnegative margin. On amd64, `-O2` can emit one packed comparison and a mask extraction for four lanes, or for eight lanes with AVX2. Generic amd64 builds combine two four-lane masks for eight inputs.

```kuda
var margin: [8]f32

func visible() -> u32 {
    var mask: u32
    for i in 0..8 {
        mask |= ((margin[i] >= 0.0f32) as u32) << i
    }
    return mask
}
```

Both signed zeros pass the test. NaNs fail it. The optimizer requires a zero initial mask, consecutive inputs and no other work in the loop.

For indexed reads, `simd.gather` can use AVX2 with an `f32` source, `Vec<i32, 8>` indices, a `Mask<8>` and a `Vec<f32, 8>` fallback. An active index outside the source traps. Inactive lanes keep their fallback values even if the source is empty. Floating-point `simd.reduce_add` and `simd.reduce_mul` keep the original lane order.

The amd64 optimizer can also pack four consecutive scalar assignments such as `dst[0] = src[0] * scale` through `dst[3] = src[3] * scale`. Each assignment must use the same operation and right operand. The source and destination ranges must be provably disjoint. This straight-line optimization does not increment the loop count in `--facts`.

### Pack float streams into records

This loop writes three coordinates and a homogeneous coordinate for each point.

```kuda
var x: [8]f32
var y: [8]f32
var z: [8]f32
var points: [8][4]f32

func pack() {
    for i in 0..8 {
        points[i][0] = x[i]
        points[i][1] = y[i]
        points[i][2] = z[i]
        points[i][3] = 1.0
    }
}
```

On amd64 and arm64, `-O2` can transpose the inputs in registers and write four consecutive fields with one store. For eight iterations with AVX2, it can combine two groups of four fields into a 32-byte store. On arm64, contiguous 4-field records (`stride == 16`) emit hardware `st4 {v0.4s..v3.4s}` stores, while wider strided records transpose 4x4 tiles with `trn1.4s`, `trn2.4s`, `zip1.2d`, and `zip2.2d` before issuing 16-byte `str q` stores. The compiler looks for 4, 8, 12 or 16 consecutive fields starting at the first field. Each value must come from a matching lane or a literal. The loop stays scalar if the compiler cannot rule out overlap, if a bounds check remains inside it or if the required registers are busy.

A four-float copy can also share a store with a change to one lane. For example, a renderer can copy a material column and set the last lane to the current depth.

```kuda
var material: [4]f32
var columns: [64][4]f32

func pack(row: usize, depth: f32) {
    columns[row] = material
    columns[row][3] = depth
}
```

With AVX2 enabled, the amd64 optimizer can insert the replacement lane in a register (`vinsertps`) and write the column once. The copy and replacement must be adjacent after optimization and refer to the same destination. A remaining bounds check or a read between them keeps the writes separate. This transformation does not add to the count of vectorized loops.

For indexed records, the allocator can share a base register across fields and encode field offsets in loads and stores. Eight-lane AVX2 arithmetic can read a single-use right operand directly from memory. These changes preserve operand order and separate rounding.

AVX2 builds align nonempty global arrays whose byte size is divisible by 32 to a 32-byte boundary. This can add up to 16 bytes of space before an array. Element sizes and record layouts stay the same.

## Build for another platform

```sh
kuda build --platform=linux/arm64 -o wc-arm examples/wc_script.kd
kuda build --platform=darwin/arm64 -o wc-mac examples/wc_script.kd
kuda build --platform=windows/amd64 -o wc.exe examples/wc_script.kd
```

| `--platform` | Result | Not available |
|---|---|---|
| `linux/amd64` | static ELF file | - |
| `linux/arm64` | static ELF file | `--io=uring`, `--pprof` |
| `darwin/arm64` | Mach-O file for macOS with an ad hoc signature | `rfork`, `--seal`, `--io=uring`, `--instrument`, `--pprof`; `--tape` only replays |
| `windows/amd64` | console program (PE32+) | `rfork`, `--seal`, `--io=uring`, `--tape`, `--facts`, `--instrument`, `--pprof` |
| `ios/arm64`, `ios-simulator/arm64` | executable for the bundle of a UIKit app, see [iOS apps](#ios-apps) | `par`, `chan`, `alt`, `rfork`, TCP, `--seal`, `--io=uring`, `--tape`, `--facts`, `--instrument`, `--pprof` |

- Without `--platform`, the build is for the machine that runs it. `kuda targets` prints the platforms and the other targets.
- `--seal` builds for `linux/arm64`, and a test checks the file. No test starts a sealed program on an Arm machine, so try yours there first.
- `par`, `chan` and `alt` work on Windows, with a few differences: see [Tasks on Windows](../kudac/standalone/README.md#tasks-on-windows).
- An ad hoc signature lets a program run on a Mac. An app store asks for more.
- Test a program on its own system before you ship it. The manual shows how to [run arm64 programs with an emulator](../kudac/standalone/README.md#test-these-programs-without-an-arm-machine).
- `rfork` and `bind` start a program with [a private view of the files](../kudac/standalone/README.md#start-a-program-in-a-private-namespace). They use mount namespaces, which only Linux has. For another platform the build stops with a line such as `rfork on darwin/arm64: a private namespace needs Linux`.
- On Windows, a program can have 1,024 files open, and one read returns at most 1 GiB.
- `--platform` takes one platform. Run the command once for each one.
- Two targets make files for a browser: `--target=browser` writes [JavaScript](WEB_AND_GFX3D.md#write-browser-code-in-kuda), and `--target=webgpu` writes [a page that runs a Selena graph](SELENA_GRAPHS.md#open-a-graph-in-a-browser).

## Build one file for more systems

A second form of the command takes one file and the platform, and has a smaller language:

```sh
kuda build --target=native --platform=freebsd/amd64 examples/native_kernel/main.kd sum
```

| | Package build | Single-file build |
|---|---|---|
| Command | `kuda build --platform=... -o out file-or-folder` | `kuda build --target=native --platform=... file.kd out` |
| Platforms | the table above | `linux`, `freebsd` and `windows` on `amd64` and `arm64`, and `darwin/arm64` |
| Imports and generic functions | yes | no |
| Printing, files and arguments | yes | only on Linux |
| Tuples and closures | yes, see [the manual](../kudac/standalone/README.md#tuples) | only on Linux |
| `u128` | no (`KD2415`) | only on Linux |
| `iter()` on arrays and slices | yes, up to 16 `map` and `filter` stages | only on Linux |
| Function types and enum values with data | yes | no |

Outside Linux, a single-file program can use numbers, functions, loops, arrays, slices and structs, and returns its result as the exit status. `darwin/amd64` is a known name, but its builds stop with `native emission failed`. An existing output file is replaced.

- The text literals of a program can have 65,536 bytes, and its package variables 1 MiB.
- `let (x, y) = pair` takes a tuple apart, and `pair.f0` and `pair.f1` read its fields. A package build has only `let (x, y) = pair`.
- `u128` and `i128` wrap around on overflow. `a.saturating_add(b)` stops at the limit, and `a.checked_add(b)` ends the program with status 70.

This program builds only in that form. For each pair it computes `x * y + 3`. It exits with 43, the sum of the results above 20:

```text
pkg pairs

func main() -> i32 {
    let xs: [3]i32 = [1, 2, 3]
    let ys: [2]i32 = [10, 20]
    let k: i32 = 3
    return xs.iter().zip(ys).map(|pair| {
        let (x, y) = pair
        x * y + k
    }).filter(|x| x > 20).sum()
}
```

```sh
kuda build --target=native --platform=linux/amd64 pairs.kd pairs
```

`zip` ends with the shorter array. A closure can read variables around it, and cannot leave its scope. A package build has [function types](../kudac/standalone/README.md#function-values-and-closures) such as `func(i64) -> i64`, so a function can be a value there.

### Pass on a part of a permission

On Linux, a single-file program can give out handles that allow less than its own `uses` row. `cap` names the files, `capability` the calls, and `@entry` connects the two. The compiler then adds a function that opens the handle:

```text
pkg streams

capability Writer {
    write(src: []u8) -> !usize
}

cap Streams at "/io" {
    file "stdout": wo u8,
}

@entry("stdout")
impl Writer for Streams {}

func main() -> !i32 uses /io/stdout:wo {
    let output = Streams_open_stdout_as_Writer()?
    let child: Grant<Streams, Writer> = delegate(&output)?
    child.write(b"hello\n")?
    revoke(&output)
    let late = child.write(b"late\n")
    clunk(child)
    clunk(output)
    return late.err
}
```

It prints `hello` and exits with 9, because `revoke` also ends every handle that came from `output`.

- `delegate` cannot widen the path, the mode or the calls.
- Call `clunk` on every handle, also after `revoke`. A handle that is not closed on every path is refused (`KD3003`).
- The handles read `/io/stdin` and write `/io/stdout` and `/io/stderr`. A call on another path fails with error 13.
- A permission can be passed on eight times in a row; the ninth `delegate` fails with error 13. A program can hold 256 handles; the next one fails with error 28.

## Windows on a screen

Native windowing and desktop GPU presentation use `/window:rw` (and `/gpu:rw` for Vulkan/Metal shaders):

- **Linux (`linux/amd64`)**: `std.window` speaks core X11 wire protocol directly over `/tmp/.X11-unix/X<display>` (reading `MIT-MAGIC-COOKIE-1` from `XAUTHORITY`/`~/.Xauthority` when present) with zero CGo and zero `dlopen`, including X11 live resize/fullscreen control flags and joystick/gamepad polling (`/dev/input/js0..3`, `#560`). For GPU shaders, `gpu.present_spirv` presents a compute dispatch through an XCB Vulkan swapchain (`libxcb` is linked only when window APIs are used). Two pure-GPU presentation flags avoid X11: `kuda build --wayland-display` (`#722`) uses Wayland Vulkan WSI, and `kuda build --direct-display` uses `VK_KHR_display` on a foreground Linux virtual console (Ctrl+Q ends polling; closing restores the terminal) or `VK_EXT_headless_surface` for hidden windows.
- **macOS (`darwin/arm64`)**: Selena graphs present natively on Metal via `OpenWindowGraph`, `SubmitGraph`, and `ResizeGraph`, and `PollDesktopWindow` reports absolute pointer position, scroll wheel, and key/button events alongside the original poll formats. See [SELENA_GRAPHS.md](SELENA_GRAPHS.md#run-a-graph-on-metal).
- **Windows (`windows/amd64`)**: `std.window` uses Win32 GDI for XRGB8888 pixel buffers, and `window.overlay(vertices, indices)` blends indexed triangles over an accelerated 3D scene. Low-level `window.*` calls below also draw directly on `windows/amd64`.
- **Pinned desktop cells**: On `darwin/arm64` and `windows/amd64`, `std.cell.SpawnPinned` launches sandboxed worker processes (`sandbox-exec` on macOS, AppContainer + one-process job object on Windows) verified against trusted embedded bytes. See [Pinned desktop workers](CELLS_RUNTIME.md#pinned-desktop-workers).

| Call | Meaning |
|---|---|
| `window.open(title, width, height, visible) -> bool` | open one window |
| `window.poll(input: []mut i32) -> bool` | read the input since the last call |
| `window.present(pixels: []u32) -> bool` | show an image of the size of the window, one `0xRRGGBB` value for each pixel, from the top |
| `window.wait(ms)` | sleep between frames, for at most 100 ms |
| `window.caption(title: str) -> bool` | change the title of the open window |
| `window.paste_text(out: []mut u8) -> usize` | copy the text of the clipboard |
| `window.close()` | close the window |

`window.poll` needs at least 269 values, at least 271 for a pen, at least 273 for direct-display wheel/cursor events, and at least 279 for optional X11 window controls:

| Element | Value |
|---|---|
| 0 to 255 | 1 for a key that is down, by Windows virtual key code or X11 keycode |
| 256, 257 | the window has the focus; the last character |
| 258, 259, 260 | pointer X, Y and buttons. For a pen: bit 0 is contact, bit 1 the button on its side, bit 5 the eraser |
| 261 to 268 | a game controller: connected, buttons, two triggers, two sticks |
| 269 | pressure of the pen, from 0 to 1024; a pen without a sensor reports 1024 |
| 270 | 2 while a pen touches |
| 271 | vertical scroll wheel ticks (positive up; direct-display Linux) |
| 272 | 1 when the caller should draw a cursor (direct-display Linux) |
| 273, 274 | X11 client width and height expected by `window.present` |
| 275 | X11 repaint flag (1 after an exposure or resize) |
| 276, 277 | X11 startup screen width and height |
| 278 | X11 control flags (bit 0 accepts resizes up to 4096 px/axis; bit 1 toggles fullscreen and clears after one request) |

On Windows and Linux with X11, element 261 is 1 when a controller is connected and the window has focus. Otherwise elements 261 through 268 are zero. Element 262 holds the XInput button mask. Elements 263 and 264 report the left and right triggers from 0 to 255. Elements 265 through 268 report left X, left Y, right X and right Y as signed 16-bit values. Right and up are positive. Apply any game-specific deadzone after polling.

If you import `std.window`, `Window.Poll` puts the same values in `WindowEvent.gamepad`. Read `connected`, `buttons`, `left_trigger`, `right_trigger`, `left_x`, `left_y`, `right_x` and `right_y` on that value.

Linux with X11 uses the first readable joystick with axis and button mappings from `/dev/input/js0` through `js3` (opened with `O_NONBLOCK | O_NOFOLLOW`). The kernel's joydev driver calibrates the axes. Direct-display polling leaves elements 261 through 268 zero. While focused, a window without a controller checks for a device every 500 ms. Closing the window releases the device.

`window.caption` returns false if no window is open, or if the title is empty, longer than 4,095 bytes or not valid UTF-8. A Windows program with `par`, `chan` or `alt` cannot use it (`KD2415`). The same holds for `net.wss_dial` and the calls that go with it, which [send messages over a secure WebSocket](../kudac/standalone/README.md#send-binary-messages-from-a-windows-window).

Call `window.paste_text` only after the user asked to paste. It works while the window has the focus. It returns the number of bytes in UTF-8, or 0 when there is no text or `out` is too short for all of it.

On Linux with X11, pass at least 279 integers to `window.poll` for optional window controls. Set element 278 before polling. Bit 0 lets the pixel buffer follow resizes up to 4096 pixels on each axis. Bit 1 asks the window manager to toggle fullscreen and clears after one request. A window manager that supports `_NET_WM_STATE_FULLSCREEN` applies the change asynchronously. No keyboard shortcut is reserved.

Elements 273 and 274 report the width and height in pixels that `window.present` expects. Element 275 is 1 after an exposure or resize. Elements 276 and 277 report the startup X11 screen dimensions. With bit 0 clear, a window keeps its last presentation size.

`window.accelerate`, `mesh`, `scene`, `draw`, `blit`, `flip`, `finish`, `drop` and `readback` draw in 3D through the graphics driver. The comments in [`windows.kd`](../kudac/standalone/runtime/windows.kd) describe their arguments.

`os.local_ipv4(out: []mut u8) -> usize` lists the IPv4 addresses of a Windows machine and needs `/net/udp:rw`. It returns how many entries it wrote. An entry has four bytes of address and four bytes of mask. Elsewhere it returns 0.

## iOS apps

`--platform=ios/arm64` writes the executable of a UIKit app, and `--platform=ios-simulator/arm64` the one for the simulator:

```sh
kuda build --platform=ios/arm64 -o tablet scripts/testdata/ios_tablet.kd
```

Put the file into an app bundle with an `Info.plist` for the same platform, and sign the bundle for the place where it shall run. The compiler does neither.

`main` calls `window.launch(width, height)`. After that, UIKit calls the function `frame()` of your package for each image on the screen. These calls exist only for iOS and need `/window:rw`. All positions count in the width and height that you gave to `launch`:

| Call | Meaning |
|---|---|
| `window.touches(input: []mut i32) -> bool` | read up to four contacts. It is false while the app is not active |
| `window.tile(id, x, y, w, h, background, color, size, text)` | place or change a label. `id` is 0 to 95; a width or height of 0 hides the label |
| `window.picture(data: []u8, x, y, w, h) -> bool` | show one image file of at most 16 MiB behind the labels. Empty data hides it |

`window.touches` needs 24 values, six for each contact:

| Element | Value |
|---|---|
| 0, 1 | X and Y |
| 2 | the contact has just begun |
| 3 | the contact goes on |
| 4 | pressure, from 0 to 1024 |
| 5 | 1 for a finger, 2 for an Apple Pencil |

With `/net:rw`, a program can have one UDP socket for numeric IPv4 addresses. Use `net.udp_bind`, `net.udp_send_to`, `net.udp_recv_from` with a time limit of 0, and `net.close`. To reach another device, the bundle needs the text that asks for access to the local network. A build does not show that an app runs: test it in the simulator or on a device.

## WebAssembly modules

```sh
printf 'pkg example\nfunc Twice(n: i64) -> i64 {\n    return 2 * n\n}\n' > twice.kd
kuda build --target=wasm32 twice.kd twice.wasm
```

The module exports `Twice` and imports nothing. A folder also works: `kuda build --target=wasm32 geometry geometry.wasm`.

- Top-level functions in the root package become exports. Put `@export("counter_step")` above `func Step` to expose only `counter_step` to the browser. Kuda code still calls `Step`. The alias must be a unique ASCII identifier. Methods and functions from imported packages stay internal.
- Call a method on a local or global struct or a borrowed one. Write it as `func (p: &Point) Sum() -> i64`: the target refuses methods of an `impl` block. A method with an `&mut T` receiver needs writable storage. A `guard` can return early.
- A function can return a typed optional such as `?usize`. Use `some(0usize)` or `none` and check `.is_some()` or `.is_none()` before reading `.val`. With `lookup(id) ?? fallback()`, the module calls `lookup` once and calls `fallback` only for `none`.
- Link numeric and byte helpers from `std.text`, `std.math`, `std.web`, pure `std.json`, and `std.sci` (including `Interval64`/`Interval32`, `View2DF64`/`View2DF32`/`View3DF64`, `GradTape64`, `Dual64`, `DotF64`, `HypotF64`, and TurboQuant) from either a single file or a folder (including selective imports, `as` aliases, value-producing `if`/`else` expressions, and `T ! E` / `void ! E` / errno `-> !T` error-union lowering). For example, `text.Put` writes a byte literal into a mutable slice. Other library modules and local package imports from a single file do not link. Printing, files, `str` values and host calls are refused.
- Elementwise `[M]f32` loops (`+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, in-place updates, with scalar tail) lower to WebAssembly `simd128` (`0xfd` prefix) with zero imports.
- A slice parameter becomes two `i32` values: the offset in bytes and the number of elements. A function that returns a slice has these two values as its results. JavaScript gets them as an array, such as `[16, 4]`.
- A `&T` or `&mut T` parameter for a struct becomes one `i32` offset. A reference to a number is refused.
- A `b"..."` literal can be passed as a `[]u8`.
- An offset or a slice outside the memory stops the call (`unreachable`). A range such as `xs[lo..]` is cut to the length of the slice instead.
- `math.sin`, `cos`, `tan`, `asin`, `acos`, `atan2` and `exp` work for `f32` and `f64`. Their code is part of the module only when it uses one of them. `math.log`, `pow` and `hypot` are refused.
- Package variables keep their values between two calls. They can take up to 1 MiB.

The module exports its memory as `memory` when it needs one. Get room for your own data with `memory.grow`, so that you do not write over the variables of the module.

## Go files

`kuda build --target=gopkg twice.kd twice.go` writes a Go file with the same functions. The input is one file that only computes. This target takes less than the WebAssembly one: it refuses methods, optionals, byte literals, imports, and functions such as `math.sin`. [`GO_INTEROP.md`](GO_INTEROP.md) has more on Go.

## Kernels for NVIDIA GPUs

`kuda build --target=ptx maps.kd maps.ptx` turns functions with one `par for` into kernels. The [compiler manual](../kudac/standalone/README.md) has the rules and the way to launch them.

For attention, projections and other larger kernels, the repository has generators. Each one is a Kuda program that prints PTX:

```sh
kuda run scripts/ptx_decode.kd -- both > decode.ptx
```

| Script | Arguments | Prints kernels for |
|---|---|---|
| `scripts/ptx_decode.kd` | `64`, `128` or `both` | attention for one new token |
| `scripts/ptx_prefill.kd` | - | attention for a prompt |
| `scripts/ptx_projection.kd` | - | projections with Tensor Cores (SM 8.0) |
| `scripts/ptx_q8.kd` | - or `q4` | projections with 8-bit or 4-bit weights |
| `scripts/ptx_rows.kd` | - | projections for short prompts (with `metal`, `metal-decoder` or `metal-glimmer` it prints [shaders for Apple GPUs](#shaders-for-apple-gpus)) |
| `scripts/ptx_readout.kd` | -, `segmented` or `router` | experts, routing, speech and embeddings |
| `scripts/ptx_paging.kd` | - | loading experts from the host in windows |
| `scripts/ptx_tq3.kd` | - or `tensor` | experts with 3-bit weights |
| `scripts/ptx_turboquant.kd` | -, `mse`, `mixed4` or `recent4` | attention over a compressed cache |
| `scripts/ptx_nedo.kd` | - | NeDO solver steps |
| `scripts/ptx_selena.kd` | - | a depth and color export |

Without a note, a module needs SM 7.5 or later. To test the generators, build them and compare their output with that of `kuda run`. To check the kernels with the CUDA assembler too, put the path of `ptxas` at the end of the first three commands, and in place of `""` in the last one:

```sh
for name in decode prefill projection q8 rows turboquant nedo readout selena tq3 paging; do
    kuda build -o "emit-$name" "scripts/ptx_$name.kd"
done
kuda run scripts/test_ptx_decode.kd -- ./emit-decode
kuda run scripts/test_ptx_prefill.kd -- "$(command -v kuda)" ./emit-prefill
kuda run scripts/test_ptx_projection.kd -- "$(command -v kuda)" ./emit-projection ./emit-q8
kuda run scripts/test_ptx_packed.kd -- "$(command -v kuda)" ./emit-q8 ./emit-rows ./emit-turboquant ./emit-nedo ./emit-readout ./emit-selena "" ./emit-tq3 ./emit-paging
```

These rules hold for all kernels below, unless a kernel says otherwise:

- Arrays are contiguous, in row-major order. The buffers of one launch do not overlap.
- Pointers are 64-bit device addresses, and counts unsigned 32-bit numbers of at most 2³¹−1.
- Keep the number of blocks, element offsets and strides in bytes within 32 bits.
- Grids and blocks have one dimension. "Threads" means threads for each block.
- `T` is a number of tokens, `K` or `WIDTH` a number of columns. "FP32" is `f32`.
- Keep inputs and sums finite, also in the middle of a calculation.
- Reductions in parallel can differ a little from a serial sum.

### Generate CUDA decode kernels

`D` is the size of a head, 64 or 128. Each cache holds `capacity × nk × D` values, with every earlier visible position filled. `nq` must be divisible by `nk`.

| Kernel | Threads | Blocks | Arguments |
|---|---|---|---|
| `kd_rope_cache_D` | 128 | `ceil((nq + nk) / 4)` | Q, K, V, key cache, value cache, Q weights, K weights, cosines, sines, position, `nq`, `nk`, capacity, epsilon |
| `kd_attention_D` | 256 | `nq` | Q, key cache, value cache, output, position, `nq / nk`, `nk`, capacity, scale, window |
| `kd_append_D` | 128 | `T × ceil((nq + nk) / 4)` | as `kd_rope_cache_D`, with start and `T` instead of the position |
| `kd_attention_q8_128` | 256 | `nq` | `QX`, `XS`, then the arguments of `kd_attention_128` |

1. Launch `kd_rope_cache_D`. It rotates Q in place and stores the rotated K and the V at the position. A null weight pointer leaves out the normalization of that input. The tables of cosines and sines have `D / 2` values for each position.
2. Launch `kd_attention_D` on the same stream, with the same pointer to the 32-bit position. The output has the shape of Q. A window of 0 uses the whole history; another one counts the new token too.
3. Move the position forward yourself, on the same stream.

The weights for Q and K have `D` values, shared by all heads. Epsilon is positive. The rotation is the form that splits a head in two halves.

For a part of a prompt, launch `kd_append_D` before the attention for the prompt. Q, K and V then have the tokens as their first dimension.

`kd_attention_q8_128` also writes its result as signed bytes. `QX` gets `128 × nq` codes and `XS` one scale for each group of 64 values. The scale is the largest absolute value divided by 127. A group of zeros has the scale 0.

A position or a part outside the capacity writes nothing.

### Generate CUDA prefill attention

`kd_prefill_64` and `kd_prefill_128` need 128 threads and `ceil(T / 4) × nq` blocks.

1. Rotate the queries, in the order `[T, nq, D]`. Append the keys and values to the caches, in the order `[capacity, nk, D]`.
2. Pass queries, key cache, value cache, output, start, `T`, `nq`, `nk`, capacity, scale and window.
3. Set start to the number of tokens that were in the cache before. A window of 0 uses the whole history.

The output is another buffer with the shape of the queries. A part beyond the capacity writes nothing.

### Generate Tensor Core and Q8 projections

A projection computes `X[T,K] × W[N,K]ᵀ + bias[N]`. Weights have one row for each output and one FP32 scale for each group of 64 columns. A Q4 byte holds the lower column in its low half, and code 8 is zero. Q8 uses signed bytes. `K` must be divisible by 64, and buffers must be aligned to 16 bytes. A bias pointer can be null.

**Tensor Cores.** `kd_tc_FORMAT_TILE` with `q4`, `q8` or `f32` and a tile of 32 or 64:

- Arguments: input, weights, scales (null for `f32`), bias, output, `T`, `N`, `K`. `N` must be divisible by 16.
- Launch `4 × TILE` threads and `ceil(T / TILE) × ceil(N / TILE)` blocks.
- The multiplication uses FP16 with sums in FP32, so keep the operands within the range of FP16.

**Q8.** Launch 128 threads, and one warp of 32 threads for each output row, unless the table says otherwise:

| Kernel | Arguments | Notes |
|---|---|---|
| `kd_q8_quant` | input, codes, scales, `K` | one warp for each group of 64 values |
| `kd_q8_add_norm` | residual, delta, RMS weights, output, codes, scales, `K`, epsilon | one block of 256 threads; changes the residual |
| `kd_q8_mv`, `kd_q8_mv4` | weights, scales, input, bias, output, rows, `K`, 64 | `mv4` adds in groups of four products |
| `kd_q8_qkv` | weights, scales, bias for Q; the same for K and for V; input; three outputs; Q rows, KV rows, `K`, 64 | launch for the Q rows plus twice the KV rows |
| `kd_q8_gate` | gate weights and scales, up weights and scales, input, output, rows, `K`, 64 | computes SwiGLU |
| `kd_q8_dp4a`, `kd_q8_qkv_dp4a`, `kd_q8_gate_dp4a` | codes and scales instead of the input; no 64 at the end | for inputs from `kd_q8_quant` |

**Q4** (`scripts/ptx_q8.kd -- q4`):

- `kd_q4_dp4a`, `kd_q4_qkv_dp4a` and `kd_q4_gate_dp4a` take four buffers for the input: even codes and odd codes with `K / 2` bytes each, `K / 64` scales and `K / 32` corrections. A correction is eight times the sum of 32 inputs. `kd_q4_quant` and `kd_q4_add_norm` fill the buffers.
- `kd_q4_mv32` takes weights, scales, FP32 input, bias, output, `N`, `K`. Launch 128 threads and `ceil(N / 4)` blocks.
- `kd_q4_mv8` has the same arguments. Use it below 1,024 rows.
- `kd_q4_multi32` computes two or three projections of one input. After the seven arguments come two more sets of weights, scales, bias, output and rows. Use zeros for a set that you do not need. Launch `ceil(all rows / 4)` blocks.

### Projections for short prompts

`kd_rows_FORMAT_BATCH` with `q4`, `q8` or `f32` and a batch of 1, 2 or 4 tokens takes input, weights, scales, bias, output, `T`, `N`, `K` and the group size. For `f32` pass null scales and a group size of 1. Launch 128 threads and `ceil(N × ceil(T / BATCH) / 4)` blocks.

- Batch 1 takes any width and group size. Each Q4 row starts at a new byte.
- Batches 2 and 4 need `K` and the group size divisible by 8 for Q4 and by 4 for Q8. FP32 needs `K` divisible by 4.
- `kd_rows_expand_q8_64` takes codes, scales, output and `N`, a number of four-byte words. It writes the weights as FP32. `kd_rows_expand_q4_64` does the same for Q4 codes.
- `kd_rows_add_bias` takes output, bias, the number of values and `WIDTH`. It adds the bias to each row.

### Experts, routing and readout

`scripts/ptx_readout.kd` prints 19 kernels. Align weights, inputs and outputs to 16 bytes.

**Add up experts.** `kd_expert_sum4` takes expert rows, coefficients, output, an optional bias, `WIDTH` and the number of rows. Launch 32 threads, one for four columns; `WIDTH` must be divisible by 4. With 0 rows the result is the bias, or zeros. `kd_expert_sum4_batch` has the same arguments and one grid row in Y for each token.

**Experts with 4-bit weights.** `kd_expert_q4` takes the bank, input, output, expert IDs, rows, columns, bytes for each expert, input stride in values, capacity and mode:

- Launch 128 threads and a grid of `(ceil(rows / 8), routes)`. Rows are even, and columns a multiple of 64.
- Each expert stores its codes and then one FP32 scale for each 64 columns of each row, at least `9 × rows × columns / 16` bytes.
- A stride of 0 gives every route the same input.
- Mode bit 0: the IDs are slots of a cache. Mode bit 1: the first half of the rows are gates and the second half up projections, and the kernel applies SwiGLU.
- An ID outside the capacity leaves its output unchanged.
- `kd_expert_q4_batch` has the same arguments. With mode bit 1, the stride is the number of routes for each token.
- `kd_expert_q4_mapped` reads a bank in host memory. Columns are a multiple of 2,048.

**Experts with 3-bit weights.** `kd_expert_tq3` takes the bank, rotated input, output, expert IDs, a table of centroids, the format of the norms, rows, columns, bytes for each expert, input stride and the number of experts:

- Launch 128 threads and a grid of `(rows / 8, routes)`. Rows are divisible by 8. Columns are 256 to 2,048 in steps of 256.
- A row has 48 bytes of codes for each 128 columns. The norms follow the codes: format 1 is FP32, and format 2 a byte that selects one of 256 values after the eight centroids.
- All IDs must be valid. The input stride is 0 for a shared input, or divisible by 4.
- `kd_expert_tq3_staged` reads a bank in host memory. Columns are divisible by 512.
- `kd_expert_tq3_cached` reads from the cache that `kd_hot_plan` manages.

**A small cache on the device.**

1. `kd_hot_plan` takes IDs, tags, ages, routes, four 64-bit counters, the number of routes, the number of slots and the bytes for each expert. Launch one block of 32 threads.
   - There are at most 32 slots, and at least as many slots as routes.
   - Start with tags of `-1`, and zeros in the ages and counters. The counters add up hits, misses, removed pages and copied bytes.
   - A hit has its slot number, and a new page the bitwise complement of its slot.
2. `kd_hot_fill` takes the bank, cache, IDs, routes and the bytes for each expert, a multiple of 16. Launch 256 threads and a grid of `(ceil(bytes / 4096), routes)`.
3. Launch `kd_expert_tq3_cached` with the routes as IDs, after the copy.

**Routing.** `kd_route_top8` takes FP32 scores, weights, IDs, a status word and the layer. Launch one block of 256 threads for each token, with 256 scores. It writes the eight best experts in the order of their IDs, with weights that add up to 1. On a tie the lower ID wins. Set the status to the largest signed number first. A score that is not finite lowers it to `layer × 256 + expert`.

Three kernels compute the scores from expert rows in BF16 and token rows in FP32, with 2,048 columns. They take expert rows, token rows, scores, the number of experts and the number of tokens. They differ in the order of additions. Each one matches the CUDA router of Eos ([`EOS_AND_TURBOQUANT.md`](EOS_AND_TURBOQUANT.md)) for a number of tokens:

| Kernel | Tokens | Threads | Grid |
|---|---|---|---|
| `kd_router_bf16_2048` | 1 to 16 | 128 | `(experts, tokens)` |
| `kd_router_bf16_2048_warp` | 17 to 31 | 128 | `(experts, ceil(tokens / 4))` |
| `kd_router_bf16_2048_tensor` (`-- router`, SM 8.0) | 32 or more | 32 | `(ceil(experts / 16), ceil(tokens / 8))` |

A different order can change the choice of an expert near a tie.

**Speech and embeddings.**

- `kd_neucodec_fsq` takes 16-bit codes, weights with eight columns, an optional bias, output and `WIDTH`. Launch 128 threads across the width and one grid row in Y for each frame.
- `kd_masked_mean_l2` takes states, a 32-bit mask, output, batch, tokens and `WIDTH`. Launch one block of 128 threads for each sequence. An empty mask gives zeros.

### Load experts from the host

A plan decides which experts stay in the bank on the device. `STATE` has `2 × capacity + 1` words of 32 bits, and all buffers hold 32-bit words.

| Kernel | Arguments | Launch |
|---|---|---|
| `kd_q4_page_plan` | state, routes, slots, fills; capacity, layer, experts, count, top-k, reset | one block of 256 threads |
| `kd_q4_decode_plan` | the same, then a control area on the host | one block of 256 threads |
| `kd_q4_page_copy` | fills, stage, gate/up bank, down bank, capacity, gate/up bytes, down bytes | 256 threads, grid `(32, 8)` |
| `kd_q4_group_request` | plan, nine-word result, control, layer, count, window | one thread for each window |
| `kd_q4_pipeline` (`ptx_paging.kd`) | plan, nine-word result, control, layer, count, step | one thread for each step |
| `kd_q4_stage_routes` (`ptx_paging.kd`) | slots, plan, masks, preview; count, capacity, cutoff | one block of 256 threads |

**The plan.**

- Capacity is 1 to 8,192, the layer 0 to 65,534, and a layer has up to 256 experts. The count is a multiple of top-k, at most 512 and at most the capacity.
- The routes are grouped by token. The least recently used page leaves first.
- The first word of the fills is the number of missing pages, or `0xffffffff` for wrong input. Each request has the slot in its high half and the expert in its low half. Reserve one word more than the count.
- Set reset to 1 for a new cache and after any error. Finish all copies before you use the slots.
- `-- segmented` prints `kd_q4_segmented_page_plan` and `kd_q4_segmented_decode_plan` with the same arguments. They need `2 × capacity + 2` words and keep a page longer once it was used twice. The larger of 512 slots and one eighth of the capacity stays for new pages. Use one of the two policies for a cache, not both.

**The copy.** `kd_q4_page_copy` runs after each plan, window or step on the same stream. The stage holds eight pages. Sizes are multiples of 16 bytes, and a page is smaller than 2 GiB. The host can write to the stage again after the next request, or when the stream has finished.

**Ask the host during a token.** `kd_q4_decode_plan` uses a count and a top-k of 8, and a control area of 128 bytes in pinned host memory:

1. Clear the control area before the token, when the last stream and the worker of the host have finished. Launch the layers in rising order.
2. On a miss, word 0 holds the number of pages in its high half and the layer plus one in its low half. Read it with an acquire load. Words 2 to 9 hold the requests.
3. Copy the pages into the stage in the order of the requests, gate/up before down. Then write the same word to word 16 with a release store, or `0xffffffff` to refuse.
4. At the end, check word 1: 1 is wrong input, 2 a timeout after 500 ms, 3 a refusal. After any of them, discard the token and reset the cache.

A layer without a miss does not touch the control area.

**Windows for a prompt.** `kd_q4_group_request` splits a plan into windows of up to eight misses:

- The count is 8 to 512 in steps of 8. Launch the windows from 0 to `count / 8 - 1` in order, each followed by `kd_q4_page_copy` on the nine-word result.
- Word 0 has the pages in bits 16 to 19 and the window in bits 20 to 31. An empty window needs no answer.
- Clear the control area before each group. An error makes the whole group invalid.

**Two banks at a time.** `kd_q4_pipeline` lets the host fill one bank while the device copies the other:

- Launch the steps from 0 to `count / 8` in one stream. Step 0 asks for the first window. Each later step waits for the window before it and asks for the next one.
- The host fills bank `window % 2` and answers with the whole word 0. Word 10 has the number of misses that remain.
- After step `s` with a result that is not empty, launch `kd_q4_page_copy` on bank `(s - 1) % 2`.
- Do not use a bank for another layer, and do not clear the control area, before the last copy has finished.

**Start before all pages are there.** `kd_q4_stage_routes` runs between the plan and step 0. It splits the slots into two arrays:

- `MASKS` holds `2 × count` words: first the routes that are ready after `cutoff` copies, then all others. The unused places hold `0xffffffff`. A cutoff of 0 selects only the pages that are there already.
- Launch `kd_expert_q4_batch` once for each array, without mode bit 0. Start the first one after `cutoff` copies and the second one after all copies. Add up once after both.
- `PREVIEW` is host memory with one word for each route. It holds the requests without the count. The host can read it from the first window until it answers the last one. Use another preview for each layer in the queue. After an error, wait for the stream and the worker before you use one again.

### Grouped experts with 3-bit weights

Load the modules of `scripts/ptx_tq3.kd` and `scripts/ptx_tq3.kd -- tensor` (SM 8.0) separately.

| Kernel | Arguments |
|---|---|
| `kd_tq3_rotate`, `kd_tq3_swiglu_rotate`, `kd_tq3_pack`, `kd_tq3_swiglu_pack` | input, output, permutation, two tables of signs, `WIDTH`, rounds |
| `kd_tq3_grouped`, `kd_tq3_tensor`, `kd_tq3_tensor_staged` | bank, inputs, output, groups, optional input indices, centroids, rows, columns, bytes for each expert, compact flag, optional number of active groups |
| `kd_tq3_batch_reduce`, `kd_tq3_prefill_reduce` | parts, map from the first order to the sorted one, weights in the first order, output, optional shared expert, `WIDTH`, routes for each token |

- **Rotate and pack.** `WIDTH` is a multiple of 128. Launch 128 threads for each 128 columns, and one grid row for each vector. A round uses 128 indices and 128 signs from each table. The SwiGLU forms take a gate row and its up row, and write one row.
- **Packed rows** are only for the tensor kernels. They hold each value as FP16 plus an FP16 rest, and need an alignment of 16 bytes.
- **Groups** have three words: the expert, the first output row and the number of routes. Without input indices, a route uses the input with its own number. Launch 128 threads and a grid of `(rows / 8, groups)`. Columns are 128 to 2,048 in steps of 128. The compact flag is 0 for FP32 norms and 1 for bytes.
- **Tensor kernels** compute 64 rows for each block and need whole tiles of 64 rows. `kd_tq3_tensor_staged` needs 512 columns and compact norms.
- **Reductions** need 32 threads for each 128 columns and one grid row for each token. The batch form uses a fused multiply-add; the prefill form rounds each product first.

### Attention over a compressed cache

`scripts/ptx_turboquant.kd` has the GPU side of the TurboQuant primitives in `std.sci`: a Walsh-Hadamard transform and 4 or 8 bits for each value. `D` is 64 or 128, with three rounds. Launch in this order:

| Kernel | Threads | Blocks |
|---|---|---|
| `kd_tq_kv_append` | `D` | one for each token and KV head |
| `kd_tq_prepare_q` | `D` | one for each token and query head |
| `kd_tq_attention` | 128 for a prompt, 256 for one token | one for each token and query head |

The kernels take these arguments, pointers first:

```text
append     KMSE SIGNS KN RN VP VN KEY VAL KP KG KS MATRIX VPERM VG VS CK CV  POS T NK D BITS KSTR SSTR VSTR
prepare_q  Q ROT QJL KP KG KS MATRIX  T NQ NK D SCALE
attention  ROT QJL KMSE SIGNS KN RN VP VN VPERM VG VS CK CV OUT  POS T NQ NK D BITS KSTR SSTR VSTR WINDOW
```

- `POS` is the first position, counted from 0. A window of 0 uses the whole history.
- Keys use one bit less for each value, and a separate buffer with one sign bit. Codes start with the low bits.
- `KSTR`, `SSTR` and `VSTR` are the bytes of a slot for key codes, signs and values. For the signs and values, use the exact length. For the key codes, add one byte and round up to a multiple of 4.
- The projection matrix has the order `[KV head, input, output]`. The tables of centroids are sorted.

The modes change the module. Use one mode for a whole cache:

| Mode | Difference |
|---|---|
| `mse` | `kd_tq_mse_*` kernels. Keys and values use all bits, with `D × BITS / 8` bytes for each slot. Pass 0 for `SIGNS`, `RN`, `MATRIX`, `QJL` and `SSTR`. The estimate of a product is not free of bias. |
| `mixed4` | As `mse`. The first four positions, and the token of a launch with one token, also stay in FP16. For 4 bits pass two FP16 buffers of `5 × NK × D` values in `SIGNS` and `RN`. For 8 bits pass 0. |
| `recent4` | As `mixed4`, with the last 32 positions in FP16. Each buffer has `min(capacity, 36) × NK × D` values. |

- In the three modes, `MATRIX` can point to `D` positive gains. Keys are multiplied by them and queries divided. Use the same gains for a whole layer.
- `kd_tq_mse_prepare` does the first two steps in one launch. After the arguments of the append come `Q`, `ROT`, `NQ` and `SCALE`. Launch `T × (NK + NQ)` blocks of `D` threads.
- For a long history, the attention of `mixed4` for one token can use 512 or 1,024 threads.

### NeDO and Selena kernels

| Kernel | Arguments | Launch |
|---|---|---|
| `nedo_pack` | input, output, vertices, features | 128 threads, one for each feature |
| `nedo_history` | control, data, input, output, vertices, history slots | 128 threads, one for each vertex |
| `nedo_global_mean_infer` | input, output, vertices, channels | one block of 256 threads for each channel |
| `kd_nedo_linear` | input, transposed weights, bias, output, optional residual, vertices, inner width, outputs | 128 threads, grid `(ceil(vertices / 128), outputs)` |
| `nedo_v4_pack_precond` | input, optional diagonal, direction, log diagonal, statistics, output, vertices, history slots, features, epsilon | 128 threads, one for each vertex |
| `kd_depth_bounds` | FP64 depth, bounds, pixels | one block of 256 threads |
| `kd_selena_rgba` | FP64 RGB, depth, bounds, color output, gray output, pixels | 128 threads, one for each pixel |

- For `N` vertices and `K` history slots, `nedo_pack` uses `F = 3 × (1 + 2K)` features. Its input has `N × F + 2` values: the gradient, `K` earlier gradients, `K` displacements, then the RMS and the scale.
- `nedo_history` needs `16 + 6N` values of control: a header of 16, `3N` displacements of the anchor and `3N` actual ones. It needs `6 + 3N` values of data, with the positions from the seventh on, and `3N × (1 + 2K)` of input.
- `nedo_v4_pack_precond` needs at least `7 + 6K` features and `N × F + 2` input values. The last one is the scale of the step before.
- Launch `kd_depth_bounds` before `kd_selena_rgba` on the same stream. In the gray output, near points are bright. Points without a positive, finite depth are black, and so is a picture with only one depth.

## Shaders for Apple GPUs

`scripts/ptx_rows.kd` also prints Metal Shading Language, the shader language of Apple GPUs. Its argument picks the module:

| Argument | Prints |
|---|---|
| `metal` | `kd_metal_rows` and `kd_metal_prefill` |
| `metal-decoder` | `kd_metal_elements`, `kd_metal_norm_kv` and `kd_metal_attention` |
| `metal-glimmer` | the kernels of the Glimmer model: `kd_glimmer_norm_pair`, packed projections, attention over a ring or over pages, matrix tiles, attention for a prompt, cache writes and the choice of the next token |

```sh
kuda run scripts/ptx_rows.kd -- metal-glimmer > glimmer_kernels.metal
```

The `metal-glimmer` module is not complete alone. It calls `glimmer_tg_sum_512`, a helper of the program that uses the kernels, so append the module after that helper.

`scripts/test_ptx_packed.kd` checks that `kuda run` and the built generator print the same text for each module, and that the text names each kernel. This repository does not compile the shaders and does not run them.

## Inspect a model directory

`kuda mll-dir` lists the sections of an MLL model file before you load it:

```sh
kuda mll-dir < model.mll
kuda mll-dir --digests < model.mll
```

The JSON has the profile, the declared size and, for each section, its tag, offset, size, flags and schema version. `--digests` adds the declared digest of each section, so you can see whether two files declare the same weights.

- The command reads only the header and the directory, at most 65,560 bytes. It does not check the data: `payload_verified` is always false. Use the loader of the model for that.
- It accepts MLL version 1 for readers of version 1.0, with the profiles 1 to 3.
- It checks that there are 1 to 1,024 sections with different tags, inside the declared size, without overlaps, compression or external data.
- After an error it prints the reason and ends with status 1.

## Reproduce a Linux release

The release scripts build the compiler, rebuild it with itself, and pack archives for all four native host targets (`linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64`).

1. Use a Linux/amd64 machine with a clean checkout; the script refuses changed files.
2. Install `git`, Bubblewrap, `qemu-aarch64`, `readelf`, GNU coreutils, GNU tar and gzip.
3. Set `KUDA_BIN` to the absolute path of a compiler that you trust.
4. Build into a new folder:

```sh
"$KUDA_BIN" run scripts/package_selfhost_native.kd -- "$KUDA_BIN" ./output --all-platforms
(
  cd ./output
  sha256sum kuda-selfhost-*.tar.gz kuda-selfhost-*.zip > SHA256SUMS
  sha256sum -c SHA256SUMS
)
"$KUDA_BIN" run scripts/package_dist.kd -- --version 0.26.1 --dist ./output --out ./dist-packages
```

`scripts/release_native.kd -- ./output` and `"$KUDA_BIN" run build.kd -- release` produce the verified Linux archives. `--all-platforms` additionally writes `darwin/arm64` (Mach-O 64-bit ARM64 + ad-hoc signature) and `windows/amd64` (PE32+ tar + pure-Kuda `kuda-selfhost-windows-amd64.zip`, `#724`; `windows/amd64` supports MIR codegen for `97.6%` / `5,908 / 6,050` functions of `kudac/standalone`, `readlink` `sys_89` `#714`, and 32 MiB `PEImports` `#716`). `scripts/package_dist.kd` emits deterministic Debian `.deb` packages plus rendered Homebrew and WinGet 1.6 (`InstallerType: zip`) manifests alongside `packaging/docker/Dockerfile.scratch`. External Homebrew/WinGet tap submissions and OS code signing (macOS notarization / Windows Authenticode) are not yet automated.

The script checks the amd64 compiler in an isolated file system, runs the arm64 compiler in the emulator, and compares both rebuilt compilers byte by byte. It stops at the first difference.

Each archive has `bin/kuda`, the sources, the examples, the license, `REVISION` and `SHA256SUMS`. A checksum shows that a file arrived whole. It does not show who made it, so compare it with one from a source that you trust. The [compiler manual](../kudac/standalone/README.md) describes the single steps.

See [the compiler manual](../kudac/standalone/README.md#rebuild-the-compiler-from-the-archive) to rebuild the current self-hosted compiler from an archive. (Pre-self-host archives through v0.15.1 are kept at Git tag `bootstrap-go-archive`.)
