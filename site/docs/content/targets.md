# Compilation targets

[[toc]]

One compiler on your Linux machine builds for all systems in this chapter. You do not install a linker, an SDK or another compiler. Here is a program for four systems:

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
wc -c hello-linux hello-arm hello.exe hello-mac
```

```text
  754 hello-linux
 3084 hello-arm
29184 hello.exe
33320 hello-mac
66342 total
```

Copy a file to its machine and start it. There is nothing to install there.

## Choose a target

The **target** says what kind of thing you get. `kuda targets` prints the list.

| Target | You give | You get |
| --- | --- | --- |
| `native` | A program | An executable file |
| `wasm32` | Numeric functions | A WebAssembly module |
| `browser` | One file that uses `x.browser` | JavaScript for a page |
| `gopkg` | One file with numeric functions | A Go source file |
| `ptx` | One file with loops over lists | Code for NVIDIA GPUs |
| `webgpu` | A graph of Selena shaders | An HTML page that draws with WebGPU. It is in `main` and not in a release yet: [3D scenes](/docs/scene3d) shows one |

`native` is the default. It is the only target with files, the network and all `std` modules. Leave out the `--target=bin` that you may find in older commands: it was retired, and `native` took its place.

## Native programs

The **platform** is the system and the processor that a native program runs on:

| `--platform` | What it does not have |
| --- | --- |
| `linux/amd64` | This is the default, and it has everything |
| `linux/arm64` | `--io=uring`, `--pprof` |
| `darwin/arm64` (macOS) | `--seal`, `--io=uring`, `--instrument`, `--pprof`. `--tape` only plays a recording |
| `windows/amd64` | `--seal`, `--io=uring`, `--tape`, `--facts`, `--instrument`, `--pprof` |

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

The list is also written to `hello.seal.json`, so you can read it before you start the program. `--seal` needs Linux 6.2 or later. On an older kernel the program ends with status 71 before `main` starts. A program that makes a call outside the list is killed, and the shell shows status 159. A sealed program for `linux/arm64` builds too, but the project's tests check only its file and do not run it.

`kuda cell-run` starts a sealed program for amd64 in a sandbox: `--ro` and `--rw` name the folders that it may see, and `--timeout` limits its time in milliseconds. It refuses a program without a seal. [Capabilities](/docs/capabilities) explains what the seal does not protect.

## WebAssembly modules

The target `wasm32` turns numeric functions into a module that needs nothing from the page:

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

The module exports each function under its name, and its memory. A list becomes two numbers: the place in the memory and the length. This is `run.mjs` for Node:

```js
import fs from "node:fs";

const bytes = fs.readFileSync("sum.wasm");
const { instance } = await WebAssembly.instantiate(bytes);
const { Sum, memory } = instance.exports;
const values = new Float32Array(memory.buffer, 1024, 4);
values.set([1, 2, 3, 4]);
console.log(Sum(1024, 4));
```

```text
10
```

In a page, read the file with `fetch` and use the same three lines. Functions can use numbers, lists, structs with methods, constants and variables of the package, and functions of `std.math` such as `math.sqrt` and `math.sin`. The build refuses a few of these, such as `math.log`, `math.pow` and `math.tanh`. They cannot use values of the type `str`, tuples, closures, vectors such as `Vec<f32, 4>`, or anything that needs a capability.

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

The target `browser` writes JavaScript that works with the elements of a page:

```sh
kuda build --target=browser page.kd page.js
```

[Web servers and pages](/docs/web-and-kdm) has a sample with a button. To send fewer bytes to the page, add `--compact` after `--target=browser`: it removes line breaks and spaces and shortens the names inside the file. The names in `@export("...")` stay.

## Go packages

The target `gopkg` writes ordinary Go, so a Go program can call your functions without cgo:

```sh
kuda build --target=gopkg sum.kd kernels.go
```

The function `Sum` from above becomes `func Sum(l0 []float32) float32` in the package `kernels`. This target takes less than `wasm32`: numbers, lists and structs, but no methods, no references such as `&T`, no `std` modules and no capabilities. Put the file into a folder of your Go module and import it as usual.

## GPU code for NVIDIA cards

The target `ptx` turns a loop over lists into an entry that runs on a GPU, one thread for each element:

```kuda
pkg maps

func residual(dst: []mut f32, delta: []f32) {
    par for i in 0..dst.len {
        dst[i] += delta[i]
    }
}
```

```sh
kuda build --target=ptx maps.kd maps.ptx
```

The file has the format PTX 6.5 for `sm_75` and later. You can build it on a machine without a GPU, and a host program loads it through the CUDA driver. Give the entry one pointer for each list, in the order of the parameters, and then the number of elements.

Each function holds one `par for` over the one list that it changes. The lists hold `f32`, or `u16` for numbers in the format BF16. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#compile-arithmetic-for-nvidia-gpus) has the full rules.

For Apple GPUs, a script in the repository prints the shaders of a language model in Metal. [The page on native code](https://github.com/odvcencio/kuda/blob/main/docs/NATIVE.md#shaders-for-apple-gpus) shows how to run it.

:::note
`par for` works only with this target. In a native program, write `par` with one block for each task: [Concurrency](/docs/concurrency) shows how.
:::

## Two forms of a native build

`kuda build -o out file.kd` is the form to use. It takes files, folders and modules. A second form takes one file without imports. Use it for Linux, because for other systems it builds only functions that compute:

```sh
kuda build --target=native --platform=linux/amd64 total.kd total
```

It goes through another part of the compiler, which knows a few more words of the language: iterator chains, `u128` and `i128`, and `Grant` handles. The chapters say so where they show one of them. In the first form these words stop with `KD2415`. The second form in turn does not build function types such as `func(i64) -> i64`, or an enum with data outside of an error.
