# Move a GoSX app to Kuda

GoSX is a web framework written in Go. This page is for people who have a GoSX app and want its parts in Kuda. There is no converter: you write each part again, with the counterparts below.

## What replaces what

| In GoSX | In Kuda |
| --- | --- |
| Pages, routes, forms and live updates on the server | [Shimu](https://github.com/odvcencio/shimu), a web framework in Kuda. `std.http` is the HTTP part of the library, if you want no framework. |
| Interactive parts of a page, in TypeScript or TinyGo | `kuda build --target=browser` writes a JavaScript file |
| Number work in WebAssembly | `kuda build --target=wasm32` writes a module with no imports |
| 3D scenes | Kuda's own 3D stack: `std.scene3d`, `std.selena`, `std.render`, and `stdlib/browser/*` (not Shimu) |
| Message headers that are written twice, in Go and TypeScript | One `@wire` struct. The compiler checks its size. |

[Web pages and 3D graphics](WEB_AND_GFX3D.md) explains the targets and `std.scene3d`. The [Shimu documentation](https://shimu.m31labs.dev) explains the framework.

Attributes and message formats are not the same as in GoSX. Shimu uses names such as `data-shimu-island`, and sends page changes in its own format, KDB.

## Interactive parts

Write the part as a Kuda file that imports `x.browser`. This one, `counter.kd`, counts clicks on a button:

```kuda-browser
pkg counter

import x.browser

func main() {
    let more = browser.Global().document.getElementById("more")
    var count = 0
    more.addEventListener("click", |event: browser.Value| {
        count += 1
        more.textContent = count
    })
}
```

Build it for the page:

```sh
kuda build --target=browser counter.kd counter.js
```

Then load the file at the end of the page. It needs no other script and no package manager:

```html
<button id="more">0</button>
<script src="counter.js"></script>
```

In the source, `browser.Global().document` is the page. You read and set its properties and give it functions for events, as in JavaScript. `kuda check --target=browser counter.kd` checks the file. [Web pages and 3D graphics](WEB_AND_GFX3D.md#write-browser-code-in-kuda) shows more, such as callbacks that wait for a promise, and [ES modules](WEB_AND_GFX3D.md#import-and-export-es-modules).

## A message header

```kuda
@wire(size = 8, align = 4)
struct Header {
    kind: u16le,
    flags: u16le,
    size: u32le,
}
```

If the fields do not add up to `size`, the build stops with `KD2201`. The fields have a fixed byte order, so the same bytes are right on each platform.

## What was here before

The Go-based compiler, now retired, could build an island for the GoSX message format. The Go packages for it left this repository in v0.12.0. `examples/gosx_island.kd` is from that time: it passes `kuda check`, but no target builds it. The measurements against GoSX are in [Benchmarks](../BENCHMARKS.md).
