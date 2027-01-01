# Browser bindings & the layered ecosystem

[[toc]]

The `x/` namespace holds only target-specific interop that does not belong in the portable [standard library](/docs/stdlib). Today its sole module is **`x.browser`**, which compiles exclusively under `--target=browser`.

Every other former `x.*` module has graduated into `std.*` (or moved into [Shimu](https://github.com/odvcencio/shimu)). For full signatures, search the [API reference](/api) or browse the [standard library guide](/docs/stdlib).

## `x.browser`

`x.browser` is built into the compiler for `--target=browser` programs. Values from the host page have type `browser.Value`, and you read their properties and call their methods directly as in JavaScript. These helpers cover syntax Kuda does not have:

| Kuda | JavaScript |
| --- | --- |
| `browser.Global()` | `globalThis` |
| `browser.New(host.Date, 0)` | `new Date(0)` |
| `browser.Object.{ mode: "open", size: 3 }` | `{ mode: "open", size: 3 }` |
| `browser.Array(1, 2, 3)` | `[1, 2, 3]` |
| `browser.Type(value)` | `typeof value` |
| `browser.IsInstance(value, host.Date)` | `value instanceof Date` |
| `browser.Get(options, "width") ?? 640` | `options?.width ?? 640` |
| `browser.Invoke(item, "close")` | `item?.close?.()` |
| `browser.Undefined()` | `undefined` |
| `browser.U32(n)` and `browser.I32(n)` | `n >>> 0` and `n \| 0` |
| `browser.Await(promise)` | `await promise` |
| `browser.Try(run, recover)` | `run()`, and `recover(error)` if it throws |
| `browser.TryAsync(run, recover)` | Async `try`/`catch` returning a promise |
| `browser.Throw(error)` | `throw error` |
| `browser.Extend(host.Object, setup, "bump", bump)` | Subclass extending `Object` with method `bump` |

In the table above, `host` is `browser.Global()`, and `setup`/`bump` are functions whose first parameter is the instance itself.

A function or closure calling `browser.Await` suspends without blocking the page, and `defer` still runs if a promise rejects:

```kuda no_check
// Check and build with --target=browser.
pkg page

import x.browser

func load() -> browser.Value {
    let answer = browser.Await(browser.Global().fetch("/note.txt"))
    return browser.Await(answer.text())
}

func sorry(error: browser.Value) -> str {
    return "No answer"
}

func main() {
    let page = browser.Global().document
    let note = page.querySelector("#note")
    page.querySelector("#load").onclick = |event: browser.Value| {
        note.textContent = "Loading"
        note.textContent = browser.Await(browser.TryAsync(load, sorry))
    }
}
```

```sh
kuda check --target=browser page.kd
kuda build --target=browser --compact page.kd page.js
```

Browser builds also accept a **package directory**, link local Kuda imports into one ES module, support `@embed_bytes`, and automatically bundle `std.scene`, `std.scene3d`, `std.camera`, and `std.render` (embedding the camera WebAssembly module as needed). Output is subject to the 1 MiB emitted-file cap. See [WEB_AND_GFX3D.md](https://github.com/odvcencio/kuda/blob/main/docs/WEB_AND_GFX3D.md#write-browser-code-in-kuda) for full rules and unsupported constructs.

## The high bar for external layers

Kuda keeps its core stdlib comprehensive and zero-dependency — including the entire 3D rendering stack (`std.selena`, `std.gpu`, `std.scene`, `std.scene3d`, `std.camera`, `std.render`, `std.mtlx`, `std.usda`, `std.stage`, and `std.window`) — so ordinary services, tools, codecs, renderers, and math kernels never need an external dependency graph. External packages live above `std.*` only when they provide a distinct architectural layer:

- **[Shimu](https://github.com/odvcencio/shimu)** (`shimu.*`) — web framework utilities layered on `std.http` and `std.web`. Adds file-based routing, chunked SSR, reactive `.kdm` / `shimu split` (7 capability-gated artifacts with SMT guards), CSRF/OAuth/sessions, KDB v1 live patches, `optimistic.js`, reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2/ALPN/PQ mesh hub, `shimu verify --app`/`plan`/`release`/`replay`, and SEO/feeds/assetpipe/imagepipe/content/ratelimit/highlight/apiref/telemetry/WebMCP/UI components. 3D rendering stays entirely in Kuda.
- **[DeltaDB](https://github.com/odvcencio/deltadb)** (`deltadb.*`) — the persistent, replicated multi-model database engine speaking RESP and PGWire v3 when your application outgrows in-memory or flat-file state.

See [Web servers and pages](/docs/web-and-kdm#shimu-the-web-framework) for a side-by-side comparison of what `std.*` already provides versus what Shimu adds.

## Migration from earlier `x.*` modules

If you are updating code from an earlier release, replace legacy `x.*` imports with their current homes:

| Former module | Current home | Documentation |
| --- | --- | --- |
| `x.web` | `std.web` | [`/api/std.web`](/api/std.web) · [Standard library](/docs/stdlib#stdweb) |
| `x.mdpp` | `std.mdpp` | [`/api/std.mdpp`](/api/std.mdpp) · [Standard library](/docs/stdlib#stdmdpp) |
| `x.scene3d` | `std.scene3d` | [`/api/std.scene3d`](/api/std.scene3d) · [Standard library](/docs/stdlib#stdscene3d) |
| `x.textlayout` | `std.textlayout` | [`/api/std.textlayout`](/api/std.textlayout) · [Standard library](/docs/stdlib#stdtextlayout) |
| `x.font` | `std.textlayout` | [`/api/std.textlayout`](/api/std.textlayout) · [Standard library](/docs/stdlib#stdtextlayout) |
| `x.media` | `std.media` | [`/api/std.media`](/api/std.media) · [Standard library](/docs/stdlib#stdmedia) |
| `x.turboquant` | `std.sci` | [`/api/std.sci`](/api/std.sci) · [SIMD and math](/docs/simd-and-math#statistics-signals-intervals-and-autodiff) |
| `x.netplay` | Retired from `x/` | See [Concurrency](/docs/concurrency) and [Compilation targets](/docs/targets) |
