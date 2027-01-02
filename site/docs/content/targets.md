# Compilation targets

[[toc]]

Save this as `hello.kd`. You can build it for four systems with the same Kuda compiler on Linux.

```kuda
pkg main

func main() uses /io/stdout:wo {
    println("hello, kuda")
}
```

```sh
kuda build -o hello-linux hello.kd
kuda build --platform=linux/arm64 -o hello-arm hello.kd
kuda build --platform=windows/amd64 -o hello.exe hello.kd
kuda build --platform=darwin/arm64 -o hello-mac hello.kd
```

Copy a file to its machine and start it. There is nothing to install there.

## Choose a target

The **target** says what kind of thing you get. `kuda targets` prints the list.

| Target | You give | You get |
| --- | --- | --- |
| `native` | A program | An executable file |
| `wasm32` | Functions and data with no host I/O | A WebAssembly module |
| `browser` | A file or package directory (uses `x.browser` or scene modules) | One ES module JavaScript file (up to 1 MiB) |
| `gopkg` | One file with numeric functions | A Go source file |
| `ptx`, `wgsl`, `metal`, `spirv` | A pure pointwise `@kernel` function (`#668`, `#714`) | NVIDIA PTX 6.5, WebGPU WGSL, Apple Metal, or Vulkan 1.3 binary SPIR-V ([guide](/docs/portable-gpu-and-autodiff)) |
| `webgpu` | A graph of Selena shaders | An HTML page that draws with WebGPU |

`native` is the default. It is the only target with files, the network and all `std` modules. Leave out the `--target=bin` that you may find in older commands: it was retired, and `native` took its place.

## Native programs

The **platform** is the system and the processor that a native program runs on:

| `--platform` | What it does not have |
| --- | --- |
| `linux/amd64` | This is the default, and it has everything |
| `linux/arm64` | `--io=uring`, `--pprof` |
| `darwin/arm64` (macOS) | `--seal`, `--io=uring`, `--instrument`, `--pprof`. `--tape` only plays a recording |
| `windows/amd64` | **97.6%** MIR codegen (`5,908 / 6,050` funcs, `#726`), 4-target `.kfc`/`--jobs`, `readlink` `sys_89` (`#714`), 32 MiB `PEImports` (`#716`). Unsupported: `--seal`, `--io=uring`, `--tape`, `--facts`, `--instrument`, `--pprof` |

When you ask for an option that the platform does not have, the build stops and names it. A program for Windows can use tasks and channels, open a window and play sound: [the compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#build-for-windows) lists what differs from Linux. The files for macOS carry a signature without the name of a developer. To publish a program for macOS, sign it with your own.

:::note
`--platform=ios/arm64` and `--platform=ios-simulator/arm64` write the program inside an app for an iPhone or iPad, or for the simulator. You put it into an app bundle and sign it with Apple's tools. [The page on native code](https://github.com/odvcencio/kuda/blob/main/docs/NATIVE.md) says what such an app can do.
:::

### Replace a program that runs

`kuda build -o app` writes the new program under another name and renames it at the end. A build that fails leaves the old file as it was. You can build again while the program runs: the running copy goes on with the old code, and the next start runs the new code. An output that is a folder, a device or one of the source files is refused.

### Seal a program

On Linux, `--seal` gives the kernel a list of the system calls that the compiler put in. The kernel stops the program at any other call:

```sh
kuda build --seal -o hello hello.kd
./hello
kuda cell-run ./hello
```

| Option | What it does |
| --- | --- |
| `--seal` | Limits system calls, and the writing of files unless `main` declares it |
| `--seal=seccomp` | Limits system calls only |
| `--seal-ro=/srv/data` | With `--seal`: opens files for reading only below this folder. The path starts with `/` |
| `--seal-rw=/srv/out` | With `--seal`: opens files for reading and writing only below this folder. The path starts with `/` |
| `--seal-deny=name,...` | Refuses these system calls too |
| `--facts` | With `--seal`: writes `<binary>.facts.json` and records its SHA-256 digest in the receipt |
| `--wayland-display` | On Linux: pure-GPU Wayland Vulkan WSI display backend (`#722`) |
| `--direct-display` | On `linux/amd64` with `/window:rw` and `/gpu:rw`: uses `VK_KHR_display` or headless Vulkan instead of X11/XCB |

The seal manifest is also written to `hello.seal.json`, and signed proof-carrying receipts can be verified with `kuda verify-receipt --require-signed --pubkey <hex> --require-facts --require-proof ./hello` (ML-DSA-65). For multi-OS release archives on Linux, `scripts/package_selfhost_native.kd --all-platforms` cross-builds and packages `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `windows/amd64` (including the pure-Kuda `kuda-selfhost-windows-amd64.zip` PKZIP archive, `#724`) with binary header checks and `SHA256SUMS`. See [Fast builds & distribution](/docs/fast-builds-and-distribution) for `.deb`, Homebrew, WinGet 1.6, and `Dockerfile.scratch`. `--seal` needs Linux 6.2 or later. On an older kernel the program ends with status 71 before `main` starts. A program that makes a call outside the list is killed, and the shell shows status 159. A sealed program for `linux/arm64` builds too, but the project's tests check only its file and do not run it.

On macOS arm64 and Windows amd64, where Linux ELF seals do not exist, `std.cell.SpawnPinned` supervises workers by comparing the worker binary on disk against trusted bytes embedded with `@embed_bytes`, launching inside `sandbox-exec` (macOS) or an AppContainer job object (Windows). See [CELLS_RUNTIME.md](https://github.com/odvcencio/kuda/blob/main/docs/CELLS_RUNTIME.md#pinned-desktop-workers).

`kuda cell-run` starts a sealed program for amd64 in a sandbox: `--ro` and `--rw` name the folders that it may see, and `--timeout` limits its time in milliseconds. It refuses a program without a seal. [Capabilities](/docs/capabilities) explains what the seal does not protect.

## WebAssembly modules

Kuda can build both parts of a browser app. The `wasm32` target compiles the calculation and `browser` compiles the page that calls it. In the [classic 3D demos](/scene3d/classic), WebAssembly writes the drawing commands and the browser program sends them to WebGPU.

Start with a module that adds a slice of numbers. Save this as `sum.kd`.

```kuda
pkg kernels

func Sum(values: []f32) -> f32 {
    var total: f32 = 0.0
    for v in values {
        total += v
    }
    return total
}
```

```sh
kuda build --target=wasm32 sum.kd sum.wasm
```

This module exports its memory and the function `Sum`. A slice crosses the WebAssembly boundary as a byte offset and an element count. The browser code below stores four numbers starting at byte 1,024 in this example’s memory and passes `1024, 4`. For a larger module, reserve storage in the module and export its address so that the array cannot overwrite other data.

Save this as `sum_page.kd`.

```kuda no_check
pkg sum_page

import x.browser

func main() {
    let env = browser.Global()
    let reply = browser.Await(env.fetch("/sum.wasm"))
    let bytes = browser.Await(reply.arrayBuffer())
    let module = browser.Await(env.WebAssembly.compile(bytes))
    let instance = browser.Await(env.WebAssembly.instantiate(module, browser.Object.{}))
    let ex = instance.exports
    let values = browser.New(env.Float32Array, ex.memory.buffer, 1024, 4)
    values[0] = 1
    values[1] = 2
    values[2] = 3
    values[3] = 4
    env.console.log(ex.Sum(1024, 4))
}
```

```sh
kuda build --target=browser sum_page.kd sum_page.mjs
```

Serve `sum.wasm` and `sum_page.mjs` from the root of the same site. Load `<script type="module" src="/sum_page.mjs"></script>` in a page there. The console prints `10`.

Functions can use numbers up to 64 bits, slices, structs with methods, globals, constant numeric tables, optionals, error unions (`T ! E`, `void ! E`, and linked `!T`), zero-import `std.sci` (intervals, strided views, reverse-mode AD, TurboQuant), and `math.sqrt`/`math.sin`. Four explicit vector types (`Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>`) and elementwise `[M]f32` loops (`+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, in-place, scalar tail) lower to WebAssembly **`simd128` (`0xfd`)** instructions. Other vector shapes (`KD2410`), vector masks, integer vector division, shuffle, `str` values, tuples, closures, enums with data, and capabilities are not supported on `wasm32` yet; the build refuses unsupported constructs (`math.log`, `math.pow`, `math.tanh`, etc.) at the source line.

A folder with several files builds in the same way. A folder can also use functions of `std.text` and `std.web` that only compute. Save this as `page/escape.kd`:

```kuda
pkg page

import std.web

@export("escape")
func Escape(out: []mut u8, text: []u8) -> usize {
    return web.Escaped(out, 0, text)
}
```

```sh
kuda build --target=wasm32 page page.wasm
```

`@export("escape")` gives the function this name in the module. Without it, the module uses the name in Kuda.

`kuda web-build sum.kd -o web` writes the module together with an HTML page and a script that loads it.

## JavaScript for a page

The target `browser` compiles a single file or a **package directory** into JavaScript for a page, linking local Kuda imports into one ES module:

```sh
kuda build --target=browser page.kd page.js
kuda build --target=browser --compact ./web_pkg bundle.mjs
```

When a browser package imports `std.scene`, `std.scene3d`, `std.camera`, or `std.render`, Kuda automatically bundles those modules (including OpenPBR surface layers, temporal AA/motion blur, and GPU shallow-water reflections) and embeds the camera WebAssembly runtime. Use `--compact` to minify output and preserve `@export("...")` names; emitted bundles have a 1 MiB limit. [Web servers and pages](/docs/web-and-kdm) has a sample with a button.

## WebGPU pages from Selena

The `webgpu` target turns a Selena graph into an HTML page. It checks the order of the GPU passes and bundles their shaders with a browser player. From a Kuda checkout, build a small graph that uses compute and indirect drawing.

```sh
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
```

Open `pulse.html` in a browser with WebGPU. For an interactive scene, [build Parallax](/docs/scene3d#build-parallax) with a Kuda camera module and a geometry bank. To render a shader into your own program, see [`std.selena`](/api/std.selena).

## Go packages

The target `gopkg` writes ordinary Go, so a Go program can call your functions without cgo:

```sh
kuda build --target=gopkg sum.kd kernels.go
```

The function `Sum` from above becomes `func Sum(l0 []float32) float32` in the package `kernels`. This target takes less than `wasm32`: numbers, lists and structs, but no methods, no references such as `&T`, no `std` modules and no capabilities. Put the file into a folder of your Go module and import it as usual.

## GPU code with `@kernel` (`ptx`, `wgsl`, `metal`, `spirv`)

Mark a pure pointwise function with `@kernel` to compile the same `par for` loop across NVIDIA PTX 6.5 (`sm_75`+), WebGPU WGSL, Apple Metal Shading Language, and Vulkan 1.3 binary SPIR-V (`#668`, `#714`), or run it directly on the native CPU as a scalar reference:

```kuda no_check
pkg maps

@kernel
func residual(dst: []mut f32, delta: []f32) {
    par for i in 0..dst.len {
        dst[i] += delta[i]
    }
}
```

```sh
kuda build --target=ptx   maps.kd maps.ptx
kuda build --target=wgsl  maps.kd maps.wgsl
kuda build --target=metal maps.kd maps.metal
kuda build --target=spirv maps.kd maps.spv
```

See [Portable GPU & autodiff](/docs/portable-gpu-and-autodiff) for Vulkan uniform binding slot `S`, Metal `_Params` at `buffer(2S)` and BF16 stride-2 slices, and current silicon-dispatch verification status.

The file has the format PTX 6.5 for `sm_75` and later. You can build it on a machine without a GPU, and a host program loads it through the CUDA driver. Give the entry one pointer for each list, in the order of the parameters, and then the number of elements.

Each function holds one `par for` over the one list that it changes. The lists hold `f32`, or `u16` for numbers in the format BF16. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#compile-arithmetic-for-nvidia-gpus) has the full rules.

On Apple Silicon, you can also [run a Selena graph in a Metal window](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md#play-the-same-scene-in-a-browser-and-on-a-mac).

:::note
A `par for` loop inside an `@kernel` function lowers to GPU threads on `--target=ptx|wgsl|metal|spirv` and executes as a scalar reference loop when called on a native CPU. For general multi-threaded CPU tasks, use `par` blocks: [Concurrency](/docs/concurrency) shows how.
:::

## Two forms of a native build

`kuda build -o out file.kd` is the form to use. It takes files, folders and modules. A second form takes one file without imports. Use it for Linux, because for other systems it builds only functions that compute:

```sh
kuda build --target=native --platform=linux/amd64 total.kd total
```

It goes through another part of the compiler, which knows a few more words of the language: iterator chains, `u128` and `i128`, and `Grant` handles. The chapters say so where they show one of them. In the first form these words stop with `KD2415`. The second form in turn does not build function types such as `func(i64) -> i64`, or an enum with data outside of an error.
