# Web pages, WebAssembly and 3D scenes

This page shows how to serve a web page, run Kuda code in a browser and draw a 3D scene with WebGPU. This repository has the parts for that:

- **The compiler**, with the targets `wasm32`, `browser` and `webgpu`.
- **The library `std`**, with the HTTP server `std.http`, plus `std.web` (sessions, WebSocket, safe HTML), `std.scene3d` (3D frames), and `std.textlayout` (fonts and text layout). [PACKAGES_AND_STDLIB.md](PACKAGES_AND_STDLIB.md) lists all of them.
- **The Kuda website in [`site/`](../site)**, a complete server in Kuda, with the WebGPU player `gpu.js`.

Kuda includes the [WebGPU scene builder](BROWSER_SCENE.md), camera controls and renderer. [Shimu](#build-a-larger-app-with-shimu) adds the web framework.

| You want to | Use |
|---|---|
| Serve HTML from a Kuda program | [`std.http`](#serve-a-web-page) |
| Run a numeric function in the browser | [`--target=wasm32`](#compile-a-numeric-function-to-webassembly) |
| Get a page that loads a WebAssembly module | [`kuda web-build`](#create-a-page-with-kuda-web-build) |
| Handle clicks and change the page | [`--target=browser`](#write-browser-code-in-kuda) |
| Build a lit scene with orbit controls | [`std.scene` in the browser](BROWSER_SCENE.md) |
| Draw triangles and meshes | [`std.scene3d`](#draw-a-3d-scene) |
| Present a live GPU graph | [WebGPU with Selena](SELENA_GRAPHS.md#open-a-graph-in-a-browser) |
| Write shaders | [Selena](#write-shaders) |
| Write pages as HTML components | [Kuda Markup](KUDA_MARKUP.md) |
| Turn a Markdown file into HTML while the program builds | [`@mdpp_file`](../kudac/standalone/README.md#markdown-pages) |
| Get routes, sessions, live updates and deployment | [Shimu](#build-a-larger-app-with-shimu) |

## Serve a web page

The server is one static program. It needs the capability `/net:rw`, and it escapes the value that comes from the user.

```kuda
pkg main

import std.http

func page(res: &http.Response, req: &http.Request) uses /net:rw {
    if !req.Is(.Get, b"/") {
        res.NotFound(b"Not found\n")
        return
    }
    var name: [64]u8
    let who = req.QueryValue(b"name", name) ?? b"world"
    guard res.StartHTML(200, b"") else {
        return
    }
    var w = res.Writer()
    w.WriteStr("<!doctype html><title>Kuda</title><h1>Hello, ")
    w.WriteEsc(who)
    w.WriteStr("</h1>\n")
    w.Finish()
}

func main() -> void ! (http.AcceptErr | Errno) uses /net:rw, /io/stdout:wo {
    let listener = http.Bind("127.0.0.1:8080")?
    defer listener.Close()
    println("http://127.0.0.1:8080/")
    var buf: [16384]u8
    while true {
        let fd = listener.AcceptClient(-1)?
        match http.Receive(fd, buf, 5000) {
            Result.Ok(req) => {
                let res = http.NewResponse(fd, &req)
                page(&res, &req)
            },
            _ => {},
        }
        net.close(fd)
    }
}
```

1. Save the program as `server.kd`.
2. Build and start it.

   ```sh
   kuda build -o server server.kd
   ./server
   ```

3. In a second terminal, ask for the page.

   ```sh
   curl 'http://127.0.0.1:8080/?name=<b>Ada</b>'
   ```

   ```text
   <!doctype html><title>Kuda</title><h1>Hello, &lt;b&gt;Ada&lt;/b&gt;</h1>
   ```

This server handles one request at a time over HTTP/1.1. `std.http` itself speaks plain HTTP/1.1; pair it with `std.tls` (which implements TLS 1.3 client and server with `Accept`, `AcceptMtls`, `OfferAlpn`, and hybrid post-quantum `X25519MLKEM768`) or put a proxy that ends TLS in front of a public server.

In a checkout of this repository, `kuda doc stdlib/http.kd` lists the calls of `std.http`. [Send a file over HTTP](PACKAGES_AND_STDLIB.md#send-a-file-over-http) shows how to answer with a file. The library `std.web` ([source](../stdlib/web.kd)) has parts that a larger server needs:

| Need | Calls in `std.web` |
|---|---|
| WebSocket | `WsAcceptKey`, `WsEncode`, `WsDecode` |
| Server-sent events | `SseEncode`, `SseNext`, `LastEventID` |
| Signed sessions, form tokens against cross-site requests (CSRF), and one-time messages | `SignSession`, `OpenSession`, `SignCsrf`, `VerifyCsrf`, `SignFlash`, `OpenFlash` |
| Caching | `WeakETag`, `IfNoneMatch`, `CacheControl` |
| Safe values in HTML and CSS | `Escaped`, `SafeHref`, `CssValue`, `CssRule`, `CssToken` |
| Binary page updates (GSXM frames) | `GsxmBegin`, `GsxmAppend`, `GsxmText`, `GsxmOpen`, `GsxmNext` |

## Compile a numeric function to WebAssembly

`--target=wasm32` compiles functions that work on numbers and buffers. JavaScript calls them. The module imports nothing, so it cannot print, open files or use the network.

```kuda
pkg wave

// Write a sine wave into out and return its peak.
func Fill(mut out: []mut f32, step: f32) -> f32 {
    var peak: f32
    for i in 0..out.len {
        let v = math.sin(i as f32 * step)
        out[i] = v
        if v > peak {
            peak = v
        }
    }
    return peak
}
```

```sh
kuda build --target=wasm32 wave.kd wave.wasm
wc -c wave.wasm
```

```text
11139 wave.wasm
```

`math.sin` brings a table with it, and that is most of the size. A module that calls only `math.sqrt` is 70 bytes.

A slice becomes two parameters: an address and a length in elements. The caller chooses the address. Ask for new memory instead of using a fixed address, because the module keeps its stack and constants in the first pages.

```js
const bytes = await (await fetch("wave.wasm")).arrayBuffer();
const { instance } = await WebAssembly.instantiate(bytes, {});
const { memory, Fill } = instance.exports;
const at = memory.grow(1) * 65536;           // the start of a new 64 KiB page
const peak = Fill(at, 8, 0.5);
const samples = new Float32Array(memory.buffer, at, 8);
```

`memory.grow` detaches older views, so create the `Float32Array` after it.

### How types cross the boundary

| Kuda | WebAssembly |
|---|---|
| `bool`, enums, integers up to 32 bits | `i32` |
| `i64`, `u64`, `usize`, `isize` | `i64`, a `BigInt` in JavaScript |
| `f32`, `f64` | The same type |
| Slice parameter | `i32` address, then `i32` length |
| `&T` or struct parameter | `i32` address |
| Slice result | Two results: `i32` address, then `i32` length. JavaScript gets an array, such as `[16, 4]`. |
| Struct result, optional result such as `?i64` | No result. The function takes one more `i32` address, last, and writes the value there. |
| Optional parameter | `i32` address |

Free functions use their source names by default. Use `@export("name")` to give one a different name in WebAssembly. Kuda callers keep using its source name. The module also exports `memory` when it uses memory.

### What the target accepts

| Works | Does not build |
|---|---|
| Numbers up to 64 bits, arrays, slices, structs, optionals, enums without data, `match`, globals, constant tables of numbers, `if` as a value, error-union results (`T ! E`, `void ! E`, and linked errno `-> !T`), `simd128` (`0xfd`) explicit `Vec<f32, 4>`/`Vec<f64, 2>`/`Vec<i32, 4>`/`Vec<u32, 4>` (`#631`) and elementwise `[M]f32` loops (`+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, in-place, scalar tail) | `str` values, tables of text, 128-bit integers, tuples, enums with data, conditions on `match` arms |
| Functions, also those that return a slice, and methods written as `func (p: &Point) Sum() -> i64` | Methods in an `impl` block, generics, closures, function types, functions that return a reference, a reference to a number |
| Loops, calls, `guard`, `defer`, integer division | `par`, `arena`, `assert`, `panic`, `println` and other calls to the system, `%` on `f32` and `f64` |
| `math.sqrt`, `abs`, `floor`, `ceil`, `round`, `trunc`, `min`, `max`, `copysign`, `sin`, `cos`, `tan`, `asin`, `acos`, `atan2`, `exp`, `f32_bits` | `math.atan`, `log`, `pow`, `hypot`, `fma`, `exp2`, `log2`, `tanh` |
| `test` blocks, which the build leaves out | Most packages of `std` and `x` |
| Single-file or folder imports (including selective imports and `as` aliases) of `std.math`, `std.sci`, and the pure byte/numeric parts of `std.text`, `std.web`, and `std.json` (such as `text.Put`, `web.Escaped`, and `json.ReadU64`) | |

When a file uses something from the right column, the build stops. In most cases it names the first place and the function, as in `wave.kd:5:12: lowering failed in Fill (1 errors)`. For a `str` value it prints only `wasm32 requires a numeric kernel without host operations`, and for a package that it cannot use `wasm32 cannot link trusted package import` and the name. `kuda check` can pass on the same file, because it checks for the native target.

A folder builds as one package, without its `_test.kd` files. A folder can import other packages of the same project if `kuda.toml` names the project. A single file can import those five built-in libraries; it cannot import other local packages.

WebAssembly allows up to 16 MiB for global storage, including padding to eight-byte boundaries. The compiler reserves only the pages the module needs. Zero-filled arrays take space in linear memory without adding their contents to the module file. The [scene benchmark](../bench/scene3d/RESULTS.md) builds the same pure-Kuda kernels for WebAssembly and native code and shows how to check a frame. Recent benchmark and amd64 SIMD improvements pack draws per material run with bit-shift depth binning (`#525`), shrink radix histograms to `u16` and copy uniform columns as 4-float groups (`#526`), combine adjacent 16-byte copies and `f32` lane patches via `vinsertps` while sharing record base registers and folding single-use right operands into AVX2 memory instructions (`#528`), and reorder operands in `cull.kd`, `skin.kd`, and `draw.kd` to expose those lowerings (`#533`).

## Create a page with `kuda web-build`

`kuda web-build` compiles a module and writes a page that loads it.

```kuda
pkg main

func main() -> i32 {
    var total: i32
    for i in 1..11 {
        total += i * i
    }
    return total
}
```

```sh
kuda web-build main.kd -o dist
wc -c dist/*
```

```text
  91 dist/app.wasm
 680 dist/boot.js
 338 dist/index.html
1109 total
```

Serve the folder with any static web server, because browsers do not load a module from a `file:` address. The page shows `Kuda WASM main() returned: 385`. `boot.js` keeps the exports in `window.kudaWasm`, so your own script can call them.

- The module follows the rules of [`--target=wasm32`](#what-the-target-accepts).
- For a folder, the command compiles only `main.kd`. If the program has more files, run `kuda web-build` once and then `kuda build --target=wasm32 <folder> dist/app.wasm`.
- `boot.js` and `index.html` can be read only by you (mode 600). Run `chmod 644 dist/*` if the web server runs as another user.

With `--scene3d` the page also gets an 800 by 600 canvas and a WebGPU device, and calls the export `scene_frame()` on each frame, with no arguments. The page does not draw. It has no code that reads what the module writes, so your own script must do that. For a scene that draws, use [`std.scene3d`](#draw-a-3d-scene). Without WebGPU, the page calls `main` instead.

## Write browser code in Kuda

`--target=browser` compiles a Kuda file or package directory to one JavaScript file. The package `x.browser` gives access to every object of the page.

```kuda-browser
pkg counter

import x.browser

func main() {
    let doc = browser.Global().document
    let button = doc.createElement("button")
    var count = 0
    button.textContent = "Clicked 0 times"
    button.addEventListener("click", | event: browser.Value | {
        count += 1
        button.textContent = "Clicked " + count + " times"
    })
    doc.body.append(button)
}
```

```sh
kuda check --target=browser counter.kd
kuda build --target=browser counter.kd counter.js
wc -c counter.js
```

```text
check passed (2 declarations)
355 counter.js
```

Load the script after the body exists:

```html
<!doctype html>
<body>
<script src="counter.js"></script>
</body>
```

The output is a classic script in strict mode. It adds no global names and needs no library.

### Call a WebAssembly module from browser code

This program loads `wave.wasm` from [the section above](#compile-a-numeric-function-to-webassembly) and shows two values in the title.

```kuda-browser
pkg wavepage

import x.browser

func draw(env: browser.Value, api: browser.Value) {
    let at = api.memory.grow(1) * 65536
    let peak = api.Fill(at, 64, 0.1)
    let samples = browser.New(env.Float32Array, api.memory.buffer, at, 64)
    env.document.title = "Peak " + peak.toFixed(3) + ", first " + samples[1].toFixed(3)
}

func main() {
    let env = browser.Global()
    let ready = env.WebAssembly.instantiateStreaming(env.fetch("wave.wasm"))
    ready.then(| module: browser.Value | {
        draw(env, module.instance.exports)
    })
}
```

`instantiateStreaming` needs a server that sends `wave.wasm` as `application/wasm`.

### Import and export ES modules

Save a library as `counter.kd`. A function or single constant with an `@export` attribute is visible to other modules under the quoted name.

```kuda-browser
pkg counter

@export("next")
func Increment(value: f64) -> f64 {
    return value + 1
}
```

Save the entry point as `view.kd`. The alias gives access to the module’s named exports.

```kuda-browser
pkg view

import (
    x.browser
    "./counter.js" as counter
)

func main() {
    let button = browser.Global().document.querySelector("button")
    var count = 0
    button.addEventListener("click", |event: browser.Value| {
        count = counter.next(count)
        button.textContent = count
    })
}
```

```sh
kuda build --target=browser counter.kd counter.js
kuda build --target=browser view.kd view.js
```

Serve both files together. Load the entry with `<script type="module" src="./view.js"></script>`. Local module paths start with `./`, `../` or a single `/`. The browser resolves them relative to the emitted file or the site root. It checks exports when loading the modules. Quoted imports remain ES imports in the generated module. Import aliases are read only.

### Build a browser package

A directory build includes the visible `.kd` files in that folder in filename order. All must name the same package. Test files ending in `_test.kd` belong to `kuda test`. Passing a file still selects only that file.

For example, set `name = "app"` in the `[package]` section of `kuda.toml`. Save these files next to that manifest.

`math/scale.kd` provides a helper for other packages in the project.

```kuda-browser
pkg math
func Scale(x: f64) -> f64 { return x * 2 }
```

`view/prepare.kd` imports the helper by its Kuda package name.

```kuda-browser
pkg view
import app.math
func prepare(x: f64) -> f64 { return math.Scale(x) + 1 }
```

`view/api.kd` exports an async operation. It calls its sibling directly.

```kuda-browser
pkg view
import x.browser
@export("resolve")
func Resolve(x: f64) -> browser.Value {
    return browser.Await(browser.Global().Promise.resolve(prepare(x)))
}
```

```sh
kuda check --target=browser --json view
kuda build --target=browser --compact -o view.mjs view
```

`await resolve(4)` returns `9` after you import `resolve` from `./view.mjs`. Only the entry package publishes ES exports or starts `main`. Kuda imports link at build time and can call capitalized functions and read capitalized constants. Use `import app.math as ops` to rename a package. Choose distinct aliases for different packages in a directory.

The linker follows local dotted imports inside the same project, including projects with a `src/` directory. It checks the project lock when present. It rejects cycles, imports across a nested manifest, access outside the parent of an `internal` package, and references to missing members. External Kuda dependencies and selective imports are unsupported. Browser-relative JavaScript imports still resolve beside the emitted module.

### Link a 3D scene or camera

With `--target=browser`, import `std.scene` to assemble a scene, `std.scene3d` for the WebGPU renderer, `std.water` for ripples or `std.camera` for the camera adapter. The compiler bundles these modules. A single file can use them offline without a project manifest. Call the names each module publishes with `@export`, such as `scene.create(null)` and `scene3d.meshLayout()`. The linker omits unused functions in the bundled modules. Only the entry file's own exports appear in the JavaScript API.

Save this as `rig.kd` to create a camera with default settings.

```kuda-browser
pkg web
import x.browser
import std.camera

@export("createRig")
func CreateRig() -> browser.Value {
    return browser.Await(camera.createCamera(null))
}
```

```sh
kuda build --target=browser rig.kd rig.mjs
```

The installed compiler builds the camera's WebAssembly code from bundled Kuda sources and includes it in `rig.mjs`. The camera needs no separate file or network request. Calls to `scene.show` also include the camera. Using only `scene.create` omits the rig.

To use a custom camera module, pass `browser.Object.{ source: "custom.wasm" }` instead of `null`. The URL resolves relative to the page. To supply its bytes directly, pass `browser.Object.{ source: @embed_bytes("custom") }` and add `--embed custom=custom.wasm` to the build. `@embed_bytes` returns a JavaScript `Uint8Array` and preserves every byte. The encoded bytes count toward the module's 1 MiB output limit. A custom source takes precedence over the bundled default.

### Make the JavaScript smaller

`--compact` leaves out line breaks and gives short names to everything inside the file. Exported names stay the same. The click counter above has 355 bytes without it and 208 with it:

```sh
kuda build --target=browser --compact counter.kd counter.js
```

### The language of the browser target

To ship text such as WGSL with the module, write `@export("SHADER")` above `const Shader: str = @embed_str("paint")`. Run `kuda build --target=browser --embed paint=paint.wgsl paint.kd paint.mjs`. Pass the same `--embed` arguments to `check`. The compiler quotes the UTF-8 content and preserves line breaks. Embedded files together can occupy up to 1 MiB. The emitted module can occupy up to 4 MiB, including linked Kuda code and the encoded assets. Both commands check this limit. A failed build leaves an existing output file intact.

Import `x.browser` to use browser operations. A library can omit `main` if it exports a function or a constant. An entry package with `func main()` calls it once on load. An entry with only the browser host and no exports becomes a classic script. Load builds with imports or exports as ES modules.

| Part | What works |
|---|---|
| Types | `browser.Value`, `f64`, `bool`, `str` |
| Constants | `const Size: f64 = 16` or grouped constants with decimal, hexadecimal (up to eight digits), boolean or string literals. A `const` typed `browser.Value` evaluates its initializer once in declaration order. Use `browser.Global().Object.freeze` to freeze an object |
| Statements | `let`, `var`, `=`, `+=`, `-=`, `*=`, `/=`, `%=`, `if`, `else`, `guard`, `while`, `for i in a..b`, `for i in a..=b`, `for item in items`, `break`, `continue`, `return`, calls |
| Functions | Top-level functions, and lambdas such as the click handler above. |
| `browser.Global()` | The global object of the page |
| `browser.New(ctor, ...)` | JavaScript `new` |
| `browser.Array(...)`, `browser.Object.{ ... }` | A JavaScript array or object |
| `browser.Type(value)`, `browser.IsInstance(value, ctor)` | JavaScript `typeof` and `instanceof` |
| `browser.Get(options, "width") ?? 640` | Read a property if the receiver exists. Use the fallback only for null or undefined. |
| `browser.Set(obj, "width", 640)` | Assign a property on `obj` and return the assigned value. |
| `browser.Undefined()` | Distinguish an omitted argument from an explicit null. |
| `browser.Null()` | JavaScript `null`. |
| `browser.Object()` | An empty JavaScript object (`{}`). |
| `browser.U32(value)`, `browser.I32(value)` | Convert to an unsigned or signed 32-bit number. Bitwise operators use JavaScript's 32-bit semantics. |
| `browser.Try(run, recover)` | Call `run()`, returning its result. If it throws synchronously, return `recover(error)`. Handle rejected promises with `.catch`. |
| `browser.Invoke(item, "close", ...)` | Call an optional method on its receiver. If either is missing, skip the arguments and yield undefined. |
| `browser.Await(value)` | Wait for a promise inside a function or lambda. A rejection throws at the await. |
| `browser.TryAsync(run, recover)` | Return a promise. Call `recover(error)` on a synchronous throw or a rejection from `run()`. |
| `browser.Throw(error)` | Throw an exception to the caller |
| `browser.Extend(Base, setup, "method", fn)` | A class that extends `Base`, for example a custom element |

A lambda needs at least one parameter. Repeated `_` wildcard bindings are allowed for locals, lambda parameters, and loop variables (and cannot be read back). For the `run` of `browser.Try`, which gets no argument, write `browser.Try(|_: browser.Value| { return load() }, recover)`.

Use a block-scoped `defer` to release resources even if a promise rejects.

```kuda
@export("upload")
func Upload(renderer: browser.Value, bitmap: browser.Value) -> browser.Value {
    defer browser.Invoke(bitmap, "close")
    return browser.Await(renderer.upload(bitmap))
}
```

The function or lambda containing `browser.Await` returns a promise. An outer function that installs an asynchronous callback can still return a handle synchronously. A deferred call or block runs on the way out of its enclosing block. Multiple cleanups run in reverse order. Keep control transfers and nested defers out of cleanup blocks.

A range evaluates its bounds once, left to right. Both must be safe integers in JavaScript. Each iteration gives callbacks their own copy of the index. Use `guard test else { return }` for an early exit.

Use `let width = if wide { 640 } else { 320 }` to choose between two expressions. Only the selected branch runs. Collection loops accept any synchronous JavaScript iterable. Each iteration binds a new read-only value.

The browser target does not support `match`, `struct`, `enum`, optional types, mutable globals, `uses`, attributes other than `@export`, type casts, string interpolation, integer types, number suffixes, and a name that hides another name. `==` compares with JavaScript `===`.

Use this target for events and page changes. Put the numeric work in a `wasm32` module.

## Draw a 3D scene

For a full WebGPU example, [build the language site](../site/README.md#build)
and open `/scene3d`. `kuda.m31labs.dev` uses Shimu for its web-framework
layer (routing, SSR, SEO, syntax highlighting, auth/CSRF, rate limiting,
API search, and static files), while Kuda renders the 3D scenes (Parallax,
Knight, and classic WebGPU) and serves the mesh pages requested by the
[Selena graph](SELENA_GRAPHS.md#focus-a-still-in-webgpu). Its motion
file runs in WebAssembly. Only its HTML player pages opt into same-origin
framing with `std.http.BeginEmbeddedHTMLFile`.

The four examples at `/scene3d/classic` use a dedicated
[Kuda frame writer](../site/scene/classic/client.kd) and a
[browser host](../site/scene/host.kd) that plays KGPU v2 commands.
For an application that creates KGPU frames on the server, use the
following modules.

A 3D scene has two parts:

1. A native Kuda program describes the scene with `std.scene3d` and encodes frames. A **frame** is a block of bytes in the format KGPU version 2: a list of WebGPU commands and their data.
2. The browser draws each frame with [`gpu.js`](../site/public/gpu.js), a player of 10,989 bytes with no other files.

`std.scene3d` does not build for `wasm32` yet: the build stops with `wasm32 cannot link trusted package import scene3d`. Encode frames on the server, and send them to the page as a file or over a WebSocket.

### Draw one triangle

This program writes one frame to standard output.

```kuda
pkg main

import std.scene3d

func main() -> i32 uses /io/stdout:wo {
    // A 4 x 4 identity matrix: 1.0 as a little-endian f32 on the diagonal.
    var identity: [64]u8
    for i in 0..4 {
        identity[20 * i + 2] = 0x80
        identity[20 * i + 3] = 0x3f
    }
    // Frame 1 of epoch 1: one object, one camera, and one record of each kind.
    var packet: [1024]u8
    var p = scene3d.SceneBeginWire(packet, 1, 1, 1, 1, 1, 1, 1)
    p = scene3d.ScenePutCamera(packet, p, identity, identity, 0)
    p = scene3d.ScenePutTransform(packet, p, 1, identity)
    p = scene3d.ScenePutMaterial(packet, p, 1, 1.0, 0.45, 0.1, 1.0, 0.5, 0.0, 0)
    p = scene3d.ScenePutInstances(packet, p, 1, 0, 1, 0, identity)
    let n = scene3d.SceneSealWire(packet, p)
    // Each call returns zero on failure, and zero passes through to the end.
    var state: [4096]u8
    var frame: [16384]u8
    let size = scene3d.SceneEncodeFrameV2(state, packet[0..n], frame)
    if size == 0 {
        return 1
    }
    print(frame[0..size])
    return 0
}
```

1. Save it as `triangle.kd` and write the frame. The file has 2,256 bytes.

   ```sh
   mkdir -p dist/scene
   kuda run triangle.kd > dist/scene/frame.bin
   ```

2. Copy `site/public/gpu.js` from this repository into the same folder.
3. Save this page as `dist/scene/index.html`.

   ```html
   <!doctype html>
   <canvas width="800" height="600"></canvas>
   <script type="module">
   import { createGPUPlayer } from "./gpu.js";
   const player = createGPUPlayer({ canvas: document.querySelector("canvas") });
   const bytes = await (await fetch("./frame.bin")).arrayBuffer();
   console.log(await player.replay(new Uint8Array(bytes)));
   </script>
   ```

4. Serve `dist/scene` from localhost or over HTTPS, because browsers offer WebGPU only there. The console shows `2256`, the number of bytes that the player accepted.

The [example scene](../examples/scene3d_wasm/main.kd) has two instances and an update. Its `main` writes a 636-byte packet, not a frame:

```sh
kuda build -o dist/server examples/scene3d_wasm
./dist/server | wc -c
```

```text
636
```

### Send an update

A **packet** describes the scene, or a change to it, in the format KSCN. The encoder keeps the last scene in `state` and turns a packet into a frame. This function moves object 1 and leaves the rest as it was:

```kuda
import std.scene3d

func Move(state: []mut u8, id: u64, model: []u8, frame: []mut u8) -> u32 {
    var packet: [256]u8
    var p = scene3d.SceneBeginWire(packet, id, 1, 1, 0, 1, 0, 0)
    p = scene3d.ScenePutTransform(packet, p, 1, model)
    let n = scene3d.SceneSealWire(packet, p)
    return scene3d.SceneEncodeFrameV2(state, packet[0..n], frame)
}
```

The rules for packets:

- The arguments of `SceneBeginWire` after the buffer are: frame ID, epoch, number of objects, and the numbers of cameras, transforms, materials and instance records in this packet.
- An **epoch** is a run of frames that share the same buffers. Epochs start at 1. The first packet of an epoch is a **snapshot**: one camera, and a transform, a material and instance rows for every object.
- Later packets can leave out records that did not change. They can overwrite a range of rows, but not add rows.
- To change the number of objects, the number of rows or the row size, send a snapshot with a higher epoch.
- Frame IDs always increase, also across epochs.
- Object IDs are 1 to N, with N at most 64. Records of one kind are in increasing order of object ID.
- Zero from any call means that the packet was refused. The state is unchanged, so you can try again with the same frame ID.

`SceneInit(state)` clears the state for a new scene. `SceneNextFrame(state)` returns the next free frame ID.

### Know the packet layout

You need this table only if you read or write packets without `std.scene3d`. All words are little-endian. Floating-point values are IEEE 754 binary32. Matrices are column-major.

| Record | Bytes | Contents |
|---|---:|---|
| `SceneSyncHeader` | 48 | `KSCN`, version, 64-bit frame ID, epoch, object count, four record counts, total bytes, CRC32C with bytes 44 to 47 as zero |
| `CameraSync` | 132 | View matrix, projection matrix, flags (bit 0 flips Y) |
| `TransformSync` | 68 | Object ID, model matrix |
| `MaterialSync` | 32 | Object ID, linear RGBA, roughness, metallic, flags (bit 0 selects a draw without an index) |
| `InstanceDelta` | 16 + rows | Object ID, first row, number of rows, color flag, then the rows |

A row is a matrix of 64 bytes. With the color flag it is 80 bytes: a matrix and an RGBA color. Roughness and metallic are between 0 and 1.

A packet has at most 1,048,576 bytes. The header and camera take 180 bytes, and each object takes 116 bytes plus its rows. A snapshot with one object therefore holds 16,379 rows without color or 13,103 rows with color. `scene3d.SceneMaxInstanceRows(0)` and `scene3d.SceneMaxInstanceRows(1)` return these numbers.

### Draw meshes

The basic profile draws the same triangle for every instance. The mesh profile (KSCN version 2) draws your own indexed meshes with one shared texture. Start with `SceneBeginMeshWire` and encode with `SceneEncodeMeshFrameV2`. The state needs 4 KiB, set to zero at the start.

Write a snapshot in this order:

1. The camera, transforms, materials and instance rows, as above. A mesh that you draw once has one identity row.
2. Draw counts, if you want fewer instances than rows (see the next section).
3. `ScenePutMeshSurface`: canvas width and height, texture width and height, and the pixels as RGBA, 8 bits per channel. Each size is from 1 to 4,096. For plain colors use one white pixel.
4. `ScenePutMesh` for each object in order of ID: vertices, index format and indices. A vertex is eight `f32` values: position XYZ, normal XYZ, UV. The format is `MeshIndexUint16` or `MeshIndexUint32`. Indices start at zero in each mesh, and three make a triangle.
5. `SceneSealWire`.

Later packets leave out the surface and the meshes. New geometry, a new texture or a new canvas size needs a snapshot with a higher epoch.

- `ScenePutMaterial` takes `MeshOpaque` or `MeshAlpha` as its flags. Opaque objects write depth and draw first. Transparent objects blend with straight alpha, test depth and do not write it.
- Transparent objects draw in order of ID, so give the object farthest from the camera the lowest ID.
- The built-in shader is unlit and draws both sides of a triangle. The color is the texture times the material times the row color.
- For light, call `SceneEncodeMeshFrameWithShaderV2` with `scene3d.SceneMeshLitShader()` as its last argument, or with your own WGSL that has the same bindings and entry points.
- The canvas format must be `bgra8unorm`, which is the default of the player.

[`stdlib/testdata/scene3d_mesh/main.kd`](../stdlib/testdata/scene3d_mesh/main.kd) shows a complete snapshot with three meshes, blending and a texture.

### Change how many instances draw

A mesh draws all its rows at the start of an epoch. `ScenePutMeshDrawCount(packet, p, object, count)` draws only the first `count` rows. Zero hides the mesh. The count stays until the next count or the next epoch.

```kuda
import std.scene3d

// Set the number of visible rows of one object in a scene of three objects.
func DrawCount(mut b: []mut u8, id: u64, epoch: u32, object: u32, count: u32) -> usize {
    let p = scene3d.SceneBeginMeshWire(b, id, epoch, 3, 0, 0, 0, 0)
    let end = scene3d.ScenePutMeshDrawCount(b, p, object, count)
    return scene3d.SceneSealWire(b, end)
}
```

This packet has 56 bytes and sends no rows. Put the counts after the instance rows, in increasing order of object ID, at most one per object. The encoder refuses a count above the number of rows in the snapshot. You can still change a hidden row and show it later.

In the packet, a count is two words: `0x80000000 | object` and `count`. The header does not count these records.

### Use a texture larger than a packet

A texture of 2,048 by 4,096 pixels has 32 MiB, and a packet has at most 1 MiB. Send the pixels to the page separately, and put only their ID and size in the packet:

1. In the snapshot, call `ScenePutMeshSurfaceAsset(packet, p, canvasWidth, canvasHeight, width, height, id)` instead of `ScenePutMeshSurface`. The ID is any number except zero.
2. In the page, give the pixels to the player together with that frame.

```js
await player.replayWithTextureAsset(frame, { id: 25, width: 2048, height: 4096, rgba });
await player.replay(nextFrame);
```

`rgba` is a byte array of exactly `4 * width * height` bytes, straight alpha, rows from top to bottom without padding. Do not change it until the promise settles. If the ID, the size or the pixels do not match, the player refuses the frame and keeps the old scene, and you can send the frame again with the right pixels. One snapshot can name one such texture.

In the packet, bit 31 of the texture width marks an ID in place of the pixels. In the frame, KGPU command `0x35` carries the texture handle, the ID, the width and the height.

### Handle errors from the player

`createGPUPlayer` takes `canvas`, or your own `gpuDevice`, `gpuContext` and `gpuFormat`. `gpuPipelines` adds pipelines of your own, and `onGPUError` receives errors that arrive late.

| `replay` returns | Meaning | What to do |
|---:|---|---|
| Above 0 | The bytes of the frame, submitted to the GPU | Send the next frame |
| -5 | The player is closed, busy or has lost its device | After a lost device, make a new player and send a new snapshot |
| -22 | The frame was refused: damaged bytes, an old frame ID or a missing texture | Correct the frame and send it again |

- The first `replay` returns a promise, because the player asks for a device. Await each frame before you send the next one. If you call `replay(bytes, true)`, it returns -11 at once while the device starts; await `player.ready` and send the same bytes again.
- A positive result says that the commands were submitted, not that they are on the screen.
- The player checks the size, the padding and the CRC32C of a frame before it uses the GPU.
- `reset(epoch)` drops all GPU resources. `close()` frees them and ends the player.

### Draw opaque scene3d meshes with GPU culling

Import `std.scene3d as renderer` in a browser module. The compiler includes the [renderer](../stdlib/browser/scene3d.kd) in the output. For a camera and lighting setup you can use straight away, start with [your first WebGPU scene](BROWSER_SCENE.md).

1. Configure a WebGPU canvas and call `renderer.createScene3D(device, context, config)`. Set `width`, `height`, `format`, `shadowSide`, `jointCount`, `meshes`, `textureSide`, `layers` and `pixels`. Supply tightly packed square RGBA8 sRGB layers. Recreate the renderer after resizing or changing capacity.
2. Call `renderer.renderScene3D(scene, frame, poses, lights)` once per step. The renderer updates transforms, culls instances, bins point lights, draws a directional shadow map and issues indexed indirect draws. Off-camera objects still cast shadows. Use opaque geometry because GPU compaction can reorder instances.
3. Call `renderer.destroyScene3D(scene)` when done. The caller owns the canvas and device.

Each mesh takes `vertices` as eight floats per vertex (position, normal, UV), triangle `indices` as Uint16Array or Uint32Array and `rows` as 20 floats per instance (column-major affine matrix and tint). Set `surface` to four numbers for texture layer, U repeat, V repeat and emission. Optional `joints` assign one pose index per instance. Use slot zero for identity. The final basis must have orthogonal columns. A joint can move a rigid body part or an entire object.

To deform a mesh, supply `motionExtent` with three finite bounds on absolute local X, Y and Z. Include the starting vertices and all future positions. Use a single resolution for this mesh. Call `renderer.updateVertices(scene, mesh, vertices)` with the original mesh object and a Float32Array of the same length. Kuda checks every value and bound before uploading the buffer.

For a GPU simulation, `renderer.vertexBuffer(scene, mesh)` returns the same storage and vertex buffer. Encode writes in `scene.beforeCull`, which receives the command encoder. Your shader must respect the bounds. GPU writes leave the CPU copy unchanged. The renderer owns the buffer and frees it when you call `destroyScene3D`.

For an export, call `browser.Await(renderer.snapshot(scene))` after drawing. The snapshot contains `poses`, `lights` and a `streams` map. Read `snapshot.streams.get(mesh)` with the mesh object you passed to the renderer. This Float32Array holds the GPU vertices for that frame, including changes made in `beforeCull`. Kuda copies all three parts in one submission and checks the vertices against the original bounds. The snapshot must fit in one GPU buffer. Take snapshots on demand to avoid waiting for a readback on every frame.

The renderer checks the shadow and reflection views separately. To draw every eligible instance in either pass, set `cullShadows` or `cullReflections` to `false` when creating the scene.

For an opaque KGPU v2 mesh setup, use `renderer.sceneMeshes(gpu.decodeKGPU(packet))` to import geometry, transforms and tints. Supply textures and lighting separately. This imports full snapshots with 64- or 80-byte rows. Use the existing KGPU player for deltas, custom shaders or transparency.

Use Float32Array for floating-point buffers. The pose palette holds one column-major world matrix per joint. Each light uses eight floats for world XYZ, positive range, linear RGB intensity and source radius. Use zero radius for a point source. The 16 × 9 × 16 grid of view-space clusters supports 32 lights by default. Set `config.maxLights` to an integer from 1 through 256 to change the capacity.

| Frame floats | Meaning |
| --- | --- |
| 0–47 | View, perspective projection and orthographic light view-projection matrices. The camera looks down negative Z. Use WebGPU depth 0–1. |
| 48–51 | Unit vector toward the directional light and intensity |
| 52–55 | World camera position and padding |
| 56–59 | Linear fog color and density |
| 60–63 | Near distance, depth slice width (far minus near divided by 16), reserved light count, shadow enable (0 or 1) |
| 64–65 | Renderer scratch space |
| 66–67 | Time in seconds and nonnegative caustic strength when enabled |

Set `config.caustics = true` before creating the renderer to enable animated volumetric caustics. Start with strength 1. Use a symmetric perspective projection, a rigid camera transform and a direction toward the sun with Y at least 0.1. The scene uses Y up. Leave the option off to omit the extra compute pass and 3D texture.

This effect approximates a rippling horizontal refractor with three waves. The GPU integrates single scattering and directional shadow visibility every half world unit along 160 × 90 rays. Each opaque surface samples the accumulated light up to its depth, capped at 16 units. Direct caustic highlights use the same wave field at the surface and fade over distances 20–32. The model assumes a uniform medium throughout the view. It does not trace photons, infer water boundaries or shade empty sky pixels.

### Simulate ripples on a reflecting plane

For an interactive example, [add a water field to a scene](BROWSER_SCENE.md#make-a-tap-disturb-a-reflection). Browser builds include `std.water`. The GPU integrates a damped, linear shallow-water wave equation on a rectangular grid with closed edges. Each impact moves water between cells. This model assumes a fixed mean depth and a single height per point. It cannot represent overhangs, breaking waves or spray.

Call `water.create(device, options)` once. Coordinates, radii and depths use metres.

| Option | Default | Meaning |
|---|---|---|
| `width`, `height` | 256, 768 | Cell counts along X and Z. Each must be an integer of at least two. Both grids must fit the device limits. |
| `x`, `z` | 0, 0 | Minimum corner of the patch. The first cell centre is half a cell inside it. |
| `cell`, `depth` | 0.028, 0.018 | Cell spacing and mean water depth. |
| `hz`, `damping` | 120, 1.6 | Fixed steps per second and exponential amplitude decay rate per second. Use zero damping to omit that decay. |
| `batchTicks` | 1 | Maximum number of simulation ticks per `stepBatch` call, from 1 to 12. Each tick reserves 2 KiB in the upload buffer. |

Creation rejects unstable settings. Keep `9.81 * depth / (cell * hz)²` below 0.5. If a smaller cell or greater depth takes you over this limit, raise the tick rate.

Choose one clock for each field.

- With a scene clock, call `water.drop(field, x, z, radius, height)` for each contact, then `water.advance(field, encoder, elapsedSeconds)` once per draw. Use elapsed seconds starting at zero. Repeated draws in a tick keep the queued contacts for the next tick. After a pause, the field advances at most 12 ticks and applies queued contacts on the last one. A full queue makes `drop` return `false`.
- With a simulation clock, call `water.step(field, encoder, impacts)` once per tick. Supply a `Float32Array` of up to 128 consecutive X, Z, radius and signed height tuples. An empty array advances the waves. Submit the command buffer before the next call because the field reuses its upload buffer.

If the simulation runs at 120 Hz and the display runs at 60 Hz, two ticks can fall between draws. Reserve two slots and pass the contact arrays in time order. An empty array still advances the water by one tick.

```kuda
let field = water.create(device, browser.Object.{ hz: 120, batchTicks: 2 })
let floats = browser.Global().Float32Array
let rain = browser.New(floats, [0.1, 0.2, 0.04, -0.002])
let boot = browser.New(floats, [0.3, 0.2, 0.12, -0.009])
water.stepBatch(field, encoder, [rain, boot])
```

Supply one to `batchTicks` arrays, each holding up to 128 contacts. Kuda validates the entire batch before queuing any work. All ticks run in order in one compute pass. Submit the encoder before the next `step` or `stepBatch` on the same field.

Both paths resolve small contacts across at least 1.5 cells of radius. Heights are relative to the resting plane. The public height is limited to one depth above or below it.

For `std.scene3d`, set `config.reflection` to `browser.Object.{ height: 0, water: field, strength: 1 }` and supply material maps. The field and renderer must use the same device. Upward-facing smooth surfaces at that height use wave slopes to change lighting and reflections. Strength ranges from 0 to 8. The plane's geometry and the volumetric caustics are independent of the field.

Custom shaders can sample `field.view`, an RGBA16Float texture that stays bound across ticks. Its channels hold the X and Z slopes, height in metres and vertical speed in metres per second. Map world XZ through `field.bounds`, which contains the minimum X, minimum Z and the two spans. Call `water.destroy(field)` when the last renderer using it has stopped.

## Write shaders

Selena is the shader language of Kuda. `kuda selena` compiles a `.sel` file to WGSL for browsers and to Metal for Apple devices.

Try the [live brooch](SELENA_GRAPHS.md#play-the-same-scene-in-a-browser-and-on-a-mac).
Kuda builds it into one WebGPU page with an animated camera, shadows,
indirect drawing and post-processing. The same graph runs in a Metal window.

```sh
kuda selena --check material.sel
kuda selena --wgsl material.sel
kuda selena --metal material.sel
kuda selena -o dist/material material.sel
```

`--wgsl` and `--metal` print the shader. `-o` writes a new folder:

| File | Contents |
|---|---|
| `render.wgsl`, `render.metal` | The shader of a `material` |
| `compute.wgsl`, `compute.metal` | The shader of a `compute` block |
| `plan.json` | What your program needs to set up a pipeline: entry points, bindings, buffer layout, blending and depth |
| `defaults.bin` | The uniform block with the default values of a `material` |

If a file has several materials, choose one with `--material <name>`. A Kuda program can compile shaders with `selena.CompileShader` from `std.selena`; [`examples/selena/compile`](../examples/selena/compile/main.kd) shows it. Run a whole graph with the [WebGPU page target](SELENA_GRAPHS.md#open-a-graph-in-a-browser) or the [native Metal runtime](SELENA_GRAPHS.md#run-a-graph-on-metal).

| Topic | Page |
|---|---|
| Draw procedural detail from noise | [SELENA_FRACTALS.md](SELENA_FRACTALS.md) |
| Light hair, fur and thread | [SELENA_FIBERS.md](SELENA_FIBERS.md) |
| Light fog and smoke | [SELENA_VOLUME.md](SELENA_VOLUME.md) |
| Trace rays in a compute shader | [SELENA_RAYS.md](SELENA_RAYS.md) |
| Find the triangle that a ray hits, in Kuda | [SELENA_BVH.md](SELENA_BVH.md) |
| Add real relief to a mesh | [SELENA_MICROPOLYGONS.md](SELENA_MICROPOLYGONS.md) |
| Evaluate a smooth surface from a control grid | [SELENA_PATCHES.md](SELENA_PATCHES.md) |

For CUDA kernels, use `--target=ptx`, which [NATIVE.md](NATIVE.md) describes.

## Recent 3D and desktop capabilities

The browser and native 3D stacks share the same material, camera, and rendering concepts:

| Capability | Where to look |
| --- | --- |
| Local browser package linking, `@embed_bytes`, and auto-bundled `std.scene`, `std.scene3d`, `std.camera`, `std.render` | [Build a browser package](#build-a-browser-package), [Link a 3D scene or camera](#link-a-3d-scene-or-camera) |
| Browser OpenPBR surface layers (`std.openpbr`: coat, fuzz, anisotropy, thin film; opaque pass rejects transmission, subsurface, and non-unit opacity) | [`examples/browser_openpbr`](../examples/browser_openpbr/main.kd), [BROWSER_SCENE.md](BROWSER_SCENE.md#give-a-surface-a-clear-coat) |
| Temporal antialiasing and motion blur (`film.temporal`, `scene3d.resetHistory`, ~24 extra B/px GPU memory) | [`examples/browser_motion`](../examples/browser_motion/main.kd), [BROWSER_SCENE.md](BROWSER_SCENE.md#keep-moving-edges-steady) |
| GPU shallow-water reflections (`std.water`, damped linear wave equation, CFL check `9.81 * depth / (cell * hz)² < 0.5`) | [`examples/browser_water`](../examples/browser_water/main.kd), [Simulate ripples on a reflecting plane](#simulate-ripples-on-a-reflecting-plane) |
| GPU vertex snapshot tracing (`renderer.snapshot(scene)` reads GPU vertices, poses, and lights for `render.capture` without touching CPU buffers) | [Draw opaque scene3d meshes with GPU culling](#draw-opaque-scene3d-meshes-with-gpu-culling) |
| Thin-lens camera defocus in CPU and GPU path tracers (`std.camera`; zero aperture or focus keeps pinhole) | [CAMERA.md](CAMERA.md) |
| MaterialX 1.39 textured OpenPBR export (`std.mtlx.MtlxExportOpenPBRTextures`) | [PACKAGES_AND_STDLIB.md](PACKAGES_AND_STDLIB.md#export-a-textured-openpbr-material) |
| Native desktop parity: Linux Vulkan/XCB (`gpu.present_spirv`), `--wayland-display` (`#722`), `--direct-display` (`VK_KHR_display` / `VK_EXT_headless_surface`), X11 live resize & gamepad (`#560`), macOS Metal (`OpenWindowGraph`), Windows (`window.overlay`) | [NATIVE.md](NATIVE.md#windows-on-a-screen), [SELENA_GRAPHS.md](SELENA_GRAPHS.md#direct-vulkan-display-on-linux) |
| Five live 1440p WebGPU benchmarks (`Dock 07`, `High Pass`, `Whitecaps`, `Cut Glass`, `Tidal Lock`) with downloadable GPU pass profiles (`std.gpu.pprof` -> `kuda pprof top`, `#733`, `#734`) | [PROFILING.md](PROFILING.md#profile-webgpu-render-and-compute-passes), [`bench/scene3d/live/README.md`](../bench/scene3d/live/README.md) |

## Build a larger app with Shimu

Pure Kuda already covers self-contained servers, browsers, WebAssembly modules, and the entire 3D rendering stack with zero external dependencies. [Shimu](https://github.com/odvcencio/shimu) is a separate pure-Kuda web framework layered on top of `std.http` and `std.web` when you want routing, SSR, reactive `.kdm` tooling, and web utilities instead of wiring those primitives yourself.

| Layer | Pure Kuda (`std.*` / `x.browser`) | Shimu (`github.com/odvcencio/shimu`) |
| --- | --- | --- |
| HTTP & transport | `std.http` (HTTP/1.1), `std.tls` (TLS 1.3 / mTLS / ALPN / PQ), `std.web` (WS, SSE, CSRF/session helpers) | File-based routing, zero-alloc chunked SSR, CSRF/OAuth/session actions (`web/auth`, `web/action`, `web/oauth`), HTTP/2 + ALPN (`net/tls_server`), PQ mesh hub (`web/mesh_hub`) |
| Markup & reactivity | `.kdm` server-rendered HTML ([KUDA_MARKUP.md](KUDA_MARKUP.md)), `x.browser` ES modules | `shimu split` 7-artifact SMT-verified reactive `.kdm` (`@query`, `@derive`, `@action`, `@live`, `@optimistic`), KDB v1 binary DOM patches + `optimistic.js` (2,501 B) |
| Data & persistence | Caller-owned buffers, `std.json`/`toml`/`csv`/`xml`/`cbor`, optional DeltaDB client | Reactive DAG (`web/graph`), DeltaDB CMS, atomic PGWire v3 group-commit |
| Web utilities | Minimal primitives in `std.web` and `std.http` | SEO/feeds, assetpipe/imagepipe, content, rate limiting, traps, syntax highlighting, API reference, telemetry, WebMCP, UI components |
| 3D rendering | Owned entirely by Kuda: `std.selena`, `std.render`, `std.mtlx`, `std.usda`, `std.camera`, `std.scene`, `std.scene3d` (KGPU v2 + `gpu.js`), `std.stage`, `std.studio`, `std.keyframes`, `std.color`, `std.gpu`, `std.window`, `stdlib/browser/*` (`std.water`, `std.openpbr`) | Not provided by Shimu — call Kuda directly |
| App ops | `kuda check`, `test`, `verify`, `build --seal --facts`, `verify-receipt` | `shimu verify --app`, `shimu plan`, `shimu release` (receipts + CycloneDX SBOM), `shimu replay` |

```sh
shimu new nightwatch --template dashboard --name nightwatch
```

The five web templates are `api`, `fullstack`, `dashboard`, `slides`, and `reactive`. In `reactive`, `shimu split` compiles `.kdm` components into capability-gated server, browser, and WASM artifacts. `kuda.m31labs.dev` uses Shimu for its web-framework layer (routing, SSR, SEO, syntax highlighting, auth/CSRF, rate limiting, API search, and static files), while Kuda renders the 3D scenes (Parallax, Knight, and classic WebGPU).

## Render pipeline spine and geometry layers

Production offline and reference rendering in `std.render` centers on [`stdlib/render/pipeline.kd`](../stdlib/render/pipeline.kd), which composes scene traversal, transport, denoising, optical post-processing, and multi-part OpenEXR export behind explicit `PipelinePassFlags` (`u32` bitmasks) and a clock-free `PipelineStats` summary:

```text
Scene (StudioScene / FlatStage)
  -> BVH / TLAS + LightTree (BLAS/TLAS + motion blur + SAOH light sampling)
  -> Transport
       - RenderPipelineRun         : sequential CPU spine (RenderFrame when base-eligible, else RenderCGITile)
       - RenderPipelineRunParallel : RenderFrameParallel (4 disjoint bands, bit-exact across 12 AOVs) when base-eligible
       - RenderPipelineRunGpu      : GpuTraceDispatchScene wrapper (uses /gpu:rw, fail-closed on unsupported flags)
     Gated transport flags: PASS_ENV | PASS_VOLUME | PASS_SSS | PASS_GUIDING
  -> Denoise (PASS_DENOISE: offline cross-bilateral A-Trous albedo-demodulated)
  -> Post    (PASS_POST: optical post-processing, ACES 2.0 / AgX / PBR Neutral)
  -> Film / AOVs (12 planes: beauty, emission, direct/indirect diffuse & glossy, transmission, albedo, normal, depth, cryptoId, cryptoCov)
  -> EXR     (PASS_EXR: 6-part OpenEXR 2.0+ scanline export via ExportCgiOpenExr)
```

`PASS_RESTIR` and `PASS_SVGF` are reserved bitmask flags for the standalone `restir.kd` (`Reservoir` / `RestirSurface`) and `svgf.kd` (`SvgfBuffers`) modules; `RenderPipelineRun` and `RenderPipelineRunParallel` fail closed (`false`) if those flags or unknown bits are passed, and `RenderPipelineRunGpu` fails closed (`GpuTraceErrUnsupportedControl`) if any unsupported pass flag is requested.

### `stdlib/selena/geometry/` 6-layer architecture

All 43 non-test modules under `stdlib/selena/geometry/` belong to `pkg std.selena` and organize into six layers (no renames or splits):

| Layer | Modules (`stdlib/selena/geometry/*.kd`) | Role |
| --- | --- | --- |
| 1. Geometry & Surfaces | `subdivision`, `limit`, `limit_dice`, `limit_refine`, `limit_sample`, `patch`, `micromesh`, `microedges`, `sculpt`, `sculptor`, `strand`, `fields`, `pins`, `uv`, `tangents`, `transport`, `meshlet` | Catmull-Clark control/limit surfaces & bicubic patches, hair strands, signed fields, UV/tangent seams, attribute transport, and GPU meshlet clusters. `microedges` is the complementary edge-table/split/normal-recomputation layer backing `micromesh`'s adaptive `MicroMesh` placement and displacement; `sculpt` is the stateless per-dab `Brush`/`Sculpt` kernel while `sculptor` is the complementary stateful `Sculptor` session driver (probe, mask painting, dab log, depth fit). |
| 2. Acceleration & Spatial | `ray`, `rayframe`, `bvh`, `bvh_pack`, `bvh_query`, `tlas`, `light_tree`, `sparse_grid`, `pick`, `depth` | Ray/frame math, preorder BVHs and compact binary packing, instanced TLAS+BLAS with shutter-time motion blur, SAOH light tree, `KVG1` NanoVDB-style sparse volume grid, and 1024-square orthographic picking/depth grids. |
| 3. Materials & Color | `openpbr`, `pbr`, `ggx`, `fiber`, `color`, `fractal` | OpenPBR 1.1.1 closure (with 24 physical recipes and nested-dielectric medium stack), GGX/PBR/hair-fiber CPU references, color conversions, and procedural fractal height/normal perturbation. |
| 4. Transport & Sampling | `sampling`, `volume` | Hemisphere/low-discrepancy sampling (`HemisphereSample`) and volumetric free-flight sampling (`FreeFlight`). |
| 5. Film & Post | `film`, `post`, `bake`, `texels` | RGBA16F unpacking and PNG/APNG encoding (`film`), Rec.709 luminance/post reference, and row-major texture baking rasterization. |
| 6. Interchange & I/O | `exr`, `exr_studio`, `glb`, `ply` | Single-part and multi-part OpenEXR 2.0+ (HALF, pure-Kuda ZIP, deep scanline, Cryptomatte 1.2.0), glTF Binary (GLB), and PLY mesh I/O. |

## What this repository no longer has

The Go packages `std/web`, `std/gfx3d` and `scene3d` left the tree in version 0.12.0; [CHANGELOG.md](../CHANGELOG.md) has the list. The page loader `createScene` and the commands `kuda dev` and `kuda serve` belonged to the retired Go-based compiler. The slide renderer is now part of Shimu (`shimu slides video`).

Files in Kuda Markup (`.kdm`) build again, but only to functions that write HTML on the server. The compiler makes no browser code from an `@island`: see [KUDA_MARKUP.md](KUDA_MARKUP.md).

## See also

- [SPEC.md](SPEC.md): the language, its types and its targets.
- [PACKAGES_AND_STDLIB.md](PACKAGES_AND_STDLIB.md): the libraries, among them `std.http` and `std.web`.
- [TYPEFACES_AND_FONTS.md](TYPEFACES_AND_FONTS.md): fonts for pages and scenes.
- [MULTIPLATFORM_AND_CONCURRENCY.md](MULTIPLATFORM_AND_CONCURRENCY.md): build a server for another platform.
