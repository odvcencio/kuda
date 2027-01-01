# Web servers and pages

[[toc]]

Use [`std.http`](/api/std.http) for the request and response, [Kuda Markup](#kuda-markup) for reusable HTML, and [Shimu](#shimu-the-web-framework) for routing and sessions.

This server answers at `/` and greets a visitor by name at `/hello`. Save it as `server.kd`.

```kuda
pkg main

import std.http

func answer(client: i32) uses /net:rw {
    defer net.close(client)
    var buf: [16384]u8
    let got = http.Receive(client, buf, 5000)
    guard got.err == 0 else {
        return
    }
    let req = got.val
    let res = http.NewResponse(client, &req)

    if req.Is(http.Method.Get, b"/") {
        res.HTML(200, b"", b"<h1>Hello from Kuda</h1>")
        return
    }
    if req.Is(http.Method.Get, b"/hello") {
        var space: [256]u8
        let name = req.QueryValue(b"name", space) ?? b"stranger"
        guard res.StartHTML(200, b"") else {
            return
        }
        var page = res.Writer()
        page.Write(b"<p>Hello, ")
        page.WriteEsc(name)
        page.Write(b"</p>")
        page.Finish()
        return
    }
    res.NotFound(b"There is no such page.")
}

func main() -> !void uses /net:rw, /io/stdout:wo {
    let server = http.Bind("127.0.0.1:3131")?
    println("open http://127.0.0.1:3131")
    while true {
        let client = net.accept(server.fd)
        if client.err == 0 {
            answer(client.val)
        }
    }
}
```

```sh
kuda build -o server server.kd
./server
```

In a second terminal:

```sh
curl 'http://127.0.0.1:3131/hello?name=<b>Mia'
```

```text
<p>Hello, &lt;b&gt;Mia</p>
```

`http.Receive` reads one request into `buf` and gives up after 5,000 milliseconds. The request points into `buf`, so nothing is copied. The answer has a `Content-Length` or is sent in chunks, and it carries the headers `X-Content-Type-Options: nosniff`, `Referrer-Policy` and `X-Frame-Options: DENY`.

:::warning
Send everything that came from a visitor with `WriteEsc`. It replaces the characters that have a meaning in HTML. `Write` sends the bytes as they are.
:::

## Choose the answer

| Call | What it sends |
| --- | --- |
| `res.HTML(200, headers, body)` | A page |
| `res.JSON(200, headers, body)` | JSON |
| `res.Text(200, headers, body)` | Plain text |
| `res.Send(200, type, headers, body)` | Any other content type |
| `res.StreamFile(path, type, headers)` | A file, piece by piece. The function needs `/fs:ro`. |
| `res.Redirect(303, b"/")` | A new address |
| `res.BadRequest(text)`, `res.NotFound(text)`, `res.InternalError(text)` | An error with a short text |

`headers` holds complete lines, each with `\r\n` at its end, such as `b"Cache-Control: no-cache\r\n"`. Use `b""` when you have none. For sound and video, `http.BeginFile` and `http.PumpFile` also answer a browser that asks for one part of a file: [the reference has a sample](https://github.com/odvcencio/kuda/blob/main/docs/PACKAGES_AND_STDLIB.md#send-a-file-over-http). See the [full `std.http` reference](/api/std.http) for signatures and source links.

## Read a form

`FormValue` finds a field in the body of a `POST` request and decodes it into your buffer. Each way to fail has a name:

```kuda
pkg notes

import std.http

func save(req: &http.Request, res: &http.Response) uses /net:rw {
    var space: [200]u8
    match req.FormValue(b"note", space) {
        Result.Ok(note) => {
            // Store the note here.
            res.Redirect(303, b"/")
        },
        http.FieldErr.Missing => {
            res.BadRequest(b"Write a note first.")
        },
        http.FieldErr.Short => {
            res.PayloadTooLarge(b"A note has at most 200 bytes.")
        },
        _ => {
            res.BadRequest(b"The form is damaged.")
        },
    }
}
```

`req.QueryValue` does the same for the part after `?` in the address, `req.Cookie` reads a cookie, and `req.Header` reads any header.

## Serve many visitors

The server above answers one visitor at a time, so a slow one holds up the others. Give the work to several tasks. They all wait for the same address:

```kuda
pkg workers

// answer is the function from the first sample.
func answer(client: i32) uses /net:rw {
    net.close(client)
}

func work(server: i32) uses /net:rw {
    while true {
        let client = net.accept(server)
        if client.err == 0 {
            answer(client.val)
        }
    }
}

func serve(server: i32) uses /net:rw {
    par {
        {
            work(server)
        }
        {
            work(server)
        }
        {
            work(server)
        }
    }
}
```

A task that waits for the network takes no thread. [Concurrency](/docs/concurrency) explains `par`, and the `--io=uring` option for servers with many connections.

## Remember a visitor

`std.web` signs a session, so that a visitor cannot change the cookie:

```kuda
pkg main

import (
    std.text
    std.web
)

func main() uses /io/stdout:wo, /clock:ro {
    let key = b"a secret of at least 32 bytes ..."
    let id = b"0123456789abcdef"
    let now = clock.wall_ns() / 1000000000

    var space: [76]u8
    let n = web.SignSession(key, id, now + 3600, space)
    guard n != text.Bad() else {
        return
    }
    let cookie = space[0..n]

    var back: [16]u8
    println("today: {}", web.OpenSession(key, cookie, now, back))
    println("in two hours: {}", web.OpenSession(key, cookie, now + 7200, back))
    space[20] ^= 1
    println("changed: {}", web.OpenSession(key, space[0..n], now, back))
}
```

```text
today: true
in two hours: false
changed: false
```

Read the real key from the environment, and make each session id from random bytes. `web.SignCsrf` and `web.VerifyCsrf` protect a form in the same way. `std.web` also has WebSocket frames, server-sent events and cache tags: [Standard library](/docs/stdlib) lists them.

## Write the page's program in Kuda

The target `browser` turns a Kuda file into JavaScript. The page and its elements are values that you can use directly, and a closure handles an event:

```kuda no_check
// Check and build this with --target=browser.
pkg page

import x.browser

func main() {
    let page = browser.Global().document
    let button = page.querySelector("#save")
    button.onclick = |event: browser.Value| {
        button.textContent = "Saved"
    }
}
```

```sh
kuda check --target=browser page.kd
kuda build --target=browser page.kd page.js
```

Load the file at the end of the page with `<script src="/page.js"></script>`. A program for the browser cannot open files or sockets, and a program for the server cannot import `x.browser`.

`browser.Await` waits for an answer from the server. The function that calls it goes on when the answer is there, and the page stays usable in the meantime:

```kuda no_check
// Check and build this with --target=browser.
pkg greeting

import x.browser

func load(place: browser.Value) {
    let answer = browser.Await(browser.Global().fetch("/hello?name=Mia"))
    place.innerHTML = browser.Await(answer.text())
}

func main() {
    load(browser.Global().document.querySelector("#greeting"))
}
```

The same target can catch errors, import other JavaScript modules, export functions with `@export("name")`, embed binary data with `@embed_bytes`, and **link local package directories** into one browser module. Importing `std.scene`, `std.scene3d`, `std.camera`, or `std.render` in a browser package automatically bundles those modules (including the camera WebAssembly runtime) up to the 1 MiB emitted-file limit. [The reference for web pages](https://github.com/odvcencio/kuda/blob/main/docs/WEB_AND_GFX3D.md#the-language-of-the-browser-target) lists every call and what the target does not support.

To send `page.js` and your HTML from the server, embed them with `--embed`. [Markdown and documentation](/docs/markdown-and-docs) shows how.

For heavy math in the page, build a WebAssembly module instead. [Compilation targets](/docs/targets) has a sample.

## Shimu, the web framework

Kuda's bundled `std.*` modules already give you a zero-dependency foundation for HTTP servers, TLS clients and servers, session/CSRF signing, Markdown++, and the complete 3D rendering stack. Kuda owns 3D rendering entirely — Selena shaders, WebGPU/Vulkan/Metal pass graphs, OpenPBR, path tracing, MaterialX, USD, and desktop windows all ship in `std.*`. Add [Shimu](https://shimu.m31labs.dev) when you want web framework utilities layered on top:

| Capability | Kuda `std.*` (zero deps) | Shimu (web framework utilities) |
| --- | --- | --- |
| HTTP & sessions | `std.http`, `std.https`, `std.tls` (TLS 1.3 client/server, `AcceptMtls`, `OfferAlpn`, PQ `X25519MLKEM768`), `std.web` (HTTP, WS, SSE, signed cookies/CSRF, GSXM patches) | File-based routing (`app/`), chunked SSR, CSRF/OAuth/session actions, static `ETag`/precompressed serving, graceful `Lifecycle` drain, native HTTP/2/ALPN/PQ mesh hub (`net/tls_server`, `web/mesh_hub`) |
| Reactive UI & `.kdm` | Compiler-checked `.kdm` components (`Render*` / `@stream` `Write*`) — see [Kuda Markup](/docs/kuda-markup) | `shimu split` compiling single-file reactive `.kdm` (`@query`, `@derive`, `@action`, `@live`, `@optimistic`) into 7 capability-gated artifacts with SMT-proved escape/leak/binding guards |
| Live updates & offline sync | `std.web` GSXM binary patch codec | KDB v1 wire patches (`web/kdb`) and local-first optimistic reconciliation (`optimistic.js`) |
| Data & CMS | `std.json`, `std.toml`, `std.csv`, `std.xml`, `std.cbor`, `std.fs` | Reactive DAG engine (`pages/graph_gen.kd`, atomic PGWire v3 group-commit into [DeltaDB](https://github.com/odvcencio/deltadb)), DeltaDB CMS (`web/cms`), stale-while-revalidate `query.Loader` |
| Web utilities & DX | `std.mdpp`, `std.textlayout`, `std.http` | SEO/feeds, assetpipe, imagepipe, content, ratelimit, highlight, apiref, telemetry, WebMCP, and UI components |
| Tooling & verification | `kuda check`, `lint`, `test`, `verify`, `--seal`, `--facts`, `verify-receipt` | `shimu verify --app` (with `--facts` zero-alloc enforcement), `shimu plan`, `shimu release` (reproducible receipts + CycloneDX SBOM), `shimu replay` (`SHRP` deterministic replay) |

Follow the [Shimu setup guide](https://shimu.m31labs.dev/docs/getting-started) to install the `shimu` command and scaffold a web application template (such as `api`, `fullstack`, `dashboard`, `slides`, or `reactive`):

```sh
shimu new nightwatch --template dashboard --name nightwatch
shimu new taskboard --template reactive --name taskboard
```

Start with [routes and server rendering](https://shimu.m31labs.dev/docs/routing-ssr) or [Kuda Markup components](https://shimu.m31labs.dev/docs/kdm-components). For zero-dependency verifiable HTTP/JSON services, walk through the [Services cookbook](/docs/cookbook-services). For 3D rendering, cameras, and Selena shaders (owned directly by Kuda with zero external dependencies), see [3D scenes](/docs/scene3d) and the [3D & Selena cookbook](/docs/cookbook-3d-selena).

The Kuda website itself runs on `std.http` and Shimu. Its [page templates](https://github.com/odvcencio/kuda/blob/main/site/pages/views.kdm) define the navigation and examples, and the [reference renderer](https://github.com/odvcencio/kuda/blob/main/site/pages/reference.kd) writes the index, search results, and chapter contents in one HTTP response.

## Kuda Markup

Kuda Markup is a language for the parts of a page. A **component** is a piece of HTML with parameters, in a file that ends in `.kdm`. Save this as `card.kdm`:

```text
pkg main

component Card(title: str, tags: []str) {
  <article>
    <h2>{title}</h2>
    <ul>
      @for tag in tags key={tag} {
        <li>{tag}</li>
      }
    </ul>
  </article>
}
```

The compiler turns `Card` into the function `RenderCard`. Save this program as `main.kd` in the same folder:

```kuda no_check
// This needs card.kdm in the same folder. Run it with: kuda run .
pkg main

func main() uses /io/stdout:wo {
    let tags: [2]str = ["fast", "<b>small</b>"]
    var out: [4096]u8
    let n = RenderCard(out, b"", b"", "Kuda", tags)
    if n <= out.len {
        println("{}", out[0..n].as_str())
    }
}
```

```text
<article><h2>Kuda</h2><ul><li>fast</li><li>&lt;b&gt;small&lt;/b&gt;</li></ul></article>
```

Give `kuda run`, `kuda check` and `kuda build` the folder, not one file. A value in braces is escaped, so text from a visitor stays text. The function gives back the length of the HTML, and a number above `out.len` means that the buffer was too small. The two empty values are for HTML inside the component and for more attributes.

To stream a large page directly into an HTTP response, mark the component `@stream`. The compiler generates `WriteCard`, which takes a chunk writer, the slot and your parameters. See [buffer and streaming renders](https://github.com/odvcencio/kuda/blob/main/docs/KUDA_MARKUP.md#dual-rendering-buffer-and-streaming).

The compiler refuses markup that could run foreign code, such as `<script>` or `onclick="..."`: [Diagnostics](/docs/diagnostics) lists the codes. For the full guide to props, `@stream`, slots, escaping, scoped styles, and compiler diagnostics, read [Kuda Markup (`.kdm`)](/docs/kuda-markup) (or the repository [reference](https://github.com/odvcencio/kuda/blob/main/docs/KUDA_MARKUP.md)).
