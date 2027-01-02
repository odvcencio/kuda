# Platforms and concurrency

This page shows how to build one program for several systems, and how to run parts of a program at the same time. The first half is about `--platform`, the second about `par`, `chan` and `alt`.

## Build for another system

Add `--platform` to `kuda build`. You need no other compiler, no SDK and no machine of that kind.

```sh
kuda build -o hello examples/hello_cell.kd
kuda build --platform=linux/arm64 -o hello-arm examples/hello_cell.kd
kuda build --platform=darwin/arm64 -o hello-mac examples/hello_cell.kd
kuda build --platform=windows/amd64 -o hello.exe examples/hello_cell.kd
```

Without `--platform`, the program is for the system that the compiler runs on.

| Platform | Output | Desktop graphics, MIR & cells | Not available |
| --- | --- | --- | --- |
| `linux/amd64` | A static program | `std.window` (static X11 + live resize/gamepad `#560`), Vulkan/XCB (`gpu.present_spirv`), `--wayland-display` (`#722`), `--direct-display` (`VK_KHR_display` / `VK_EXT_headless_surface`), `std.cell` / `cell-run`, MIR + `.kfc` + `--jobs=<N>` + `kuda daemon` | nothing |
| `linux/arm64` | A static program | `std.window`, `std.cell`, MIR + `.kfc` + `--jobs=<N>` from Linux host (`#718`; cross-built `--seal` emitted; verify on Arm hardware) | `--io=uring`, `--pprof` |
| `darwin/arm64` | A program for macOS 12 or later on Apple silicon | Metal `OpenWindowGraph`, `PollDesktopWindow`, pinned `sandbox-exec` cells (`std.cell.SpawnPinned`), MIR + `.kfc` + `--jobs=<N>` from Linux host (`#718`) | `--seal`, `--io=uring`, `--pprof`, `--instrument=counts`, `--jobs=<N>` on macOS host; `--tape` replays only |
| `windows/amd64` | A 64-bit console program | Win32 GDI `std.window`, `window.overlay`, AppContainer + job pinned cells (`std.cell.SpawnPinned`), `readlink` `sys_89` (`#714`), 32 MiB `PEImports` (`#716`), MIR (`97.6%`, `5,908 / 6,050` funcs) + `.kfc` + `--jobs=<N>` from Linux host (`#726`) | `--seal`, `--io=uring`, `--pprof`, `--instrument=counts`, `--tape`, `--facts`, `--jobs=<N>` on Windows host |

Package capability allowlists (`[capabilities] allow` in `kuda.toml`) recognize `/window:rw`, `/window:ctl`, `/gpu:rw`, and `/gpu:ctl` alongside filesystem, network, and process paths (`kudac/pkg.kd`), enforced transitively (`KD4202`) and on every non-`main` function (`KD4201`, `#715`).

A Windows program can also [open a window and draw in it](NATIVE.md#windows-on-a-screen), and [send messages over a secure WebSocket](../kudac/standalone/README.md#send-binary-messages-from-a-windows-window).

On macOS, an outbound network cell can use the DNS client in `std.https`. When the sandbox denies a UDP bind, the client connects to the same resolver over TCP. The cell needs no permission to serve incoming connections.

On Windows, `proc.start_pipes` lets a supervisor exchange messages with a child through standard input and output. Pass an empty environment list and an empty working directory. The child inherits both. For a sandboxed worker use [pinned desktop cells](CELLS_RUNTIME.md#pinned-desktop-workers).

When a program or an option does not fit the platform, the build stops and names it:

```text
$ kuda build --platform=windows/amd64 --seal -o app.exe app.kd
--seal is not supported on windows/amd64
```

`--platform=ios/arm64` and `--platform=ios-simulator/arm64` write the program inside an app for an iPhone or iPad, or for the simulator. [Native code](NATIVE.md#ios-apps) says how such an app works and what it does not have.

### Run what you built

- **Linux on arm64.** An emulator can run it on an amd64 machine: `qemu-aarch64 ./hello-arm`.
- **macOS.** Copy the file with a tool that keeps its mode, such as `scp -p`, and start it. It has an ad-hoc signature, which is enough for your own machines. Before you give it to others, sign and notarize it with Apple's tools.
- **Windows.** Copy the file and start it.

The [compiler manual](../kudac/standalone/README.md) lists the small differences between the systems, such as error numbers and time resolution.

### Other targets

`--target` builds something that is not a program for an operating system:

| Command | Output | More |
| --- | --- | --- |
| `kuda build --target=wasm32 dot.kd dot.wasm` | A WebAssembly module of numeric functions | [Web pages and 3D graphics](WEB_AND_GFX3D.md) |
| `kuda build --target=browser page.kd page.js` | A JavaScript file that works with the page | [Web pages and 3D graphics](WEB_AND_GFX3D.md) |
| `kuda build --target=gopkg dot.kd dot.go` | A Go source file of numeric functions | [Kuda from Go](GO_INTEROP.md) |
| `kuda build --target=ptx\|wgsl\|metal\|spirv maps.kd out` | Portable `@kernel` compute kernels (`#668`, `#714`) or CUDA `par for` kernels (`--target=ptx`) | [Native code](NATIVE.md) |
| `kuda build --target=webgpu -o scene.html scene.sel` | An HTML page that runs a graph of Selena shaders | [Selena graphs](SELENA_GRAPHS.md#open-a-graph-in-a-browser) |

## Run tasks at the same time

`par` starts one task for each block in it, and ends when all of them have ended. No task can outlive its `par`. A channel, `chan<T>(size)`, carries values between tasks. The same source works on Linux, macOS and Windows; iOS does not support `par`, `chan`, or `alt`.

```kuda
pkg main

func sum(from: i64, to: i64, out: chan<i64>) {
    var total: i64
    for i in from..to {
        total += i
    }
    out <- total
}

@budget(threads = 2)
func main() uses /io/stdout:wo {
    let results = chan<i64>(2)
    par {
        {
            sum(0, 500, results)
        }
        {
            sum(500, 1000, results)
        }
    }
    println("{}", <-results + <-results)
}
```

This prints `499500`. `out <- total` sends a value and waits while the channel is full. `<-results` receives one and waits while it is empty.

`@budget(threads = 2)` sets how many threads of the system run the tasks. Without it there are four. With it, a `par` that has more branches than threads does not build (`KD3006`).

### Share a counter

Two tasks may not write the same variable. The compiler refuses this with `KD3007 … data race`. Use an atomic operation instead:

```kuda
pkg main

func main() uses /io/stdout:wo {
    var hits: i64
    par {
        {
            atomic.add_i64(&mut hits, 1)
        }
        {
            atomic.add_i64(&mut hits, 2)
        }
    }
    println("{hits}")
}
```

This prints `3`.

**The check does not see everything.** It compares names, and it follows calls within a package. It accepts two slices with different names that point into the same array, and it does not look into functions of other packages. When two tasks get slices, make sure that the slices do not overlap. A branch that calls a function through a variable does not build (`KD2415`).

### Wait for a time

`alt` with a `timeout` arm waits for the time that you give:

```kuda
pkg main

func main() uses /io/stdout:wo {
    alt {
        timeout(10ms) => {
            println("ten milliseconds later")
        }
    }
}
```

To tell several tasks to stop, share a token: `cancel.token()` makes one, `cancel.trigger(t)` sets it, and `cancel.is_cancelled(t)` reads it. Nothing stops by itself: each task has to read the token and return.

### Limits

| What | Today |
| --- | --- |
| Tasks at the same time | 128, with the one that runs `main`. 4,096 with `--io=uring`. |
| Channel size | 1 to 256 |
| Values in a channel | Numbers and `bool`, not `str` or structs |
| `alt` | One `timeout` arm. It cannot wait for a channel. |
| `par for` | Only in kernels for `--target=ptx` |
| Deadlocks | Not found by `kuda check` or `kuda verify`. If every task waits for a channel, the program ends with status 35 and prints nothing. |

Tasks that wait for the same channel go on in the order in which they came. The compiler manual has [the exact rule](../kudac/standalone/README.md#runtime-limits).

A task that computes without waiting keeps its thread. So does `clock.sleep_ms` on Linux: it stops every task of its thread. Use `alt` with a `timeout` to wait. [Tasks on Windows](../kudac/standalone/README.md#tasks-on-windows) and [on macOS](../kudac/standalone/README.md#tasks-and-the-network-on-macos) list what differs there.

### Many connections

A server can start one task for each connection. `net.read`, `net.write` and `net.accept` let other tasks run while they wait. On Linux/amd64, `kuda build --io=uring` makes such a program use io_uring, which needs fewer system calls and allows 4,096 tasks. The source stays the same. If the kernel offers no io_uring, the program works without it.

## Limit what a program uses

`@budget` before a function sets limits:

| Limit | When it is checked |
| --- | --- |
| `threads = 4` | Build: no `par` has more branches |
| `arena = 64KiB` | Build: the arenas in it are not larger |
| `stack = 4KiB` | Build: it and the functions it calls need no more stack |
| `disk_write = 1MiB` | Run: a write above the limit fails with error 28 |

[What Kuda checks, proves and tests](VERIFICATION.md) has the other promises that a function can make.
