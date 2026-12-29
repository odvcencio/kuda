# Web servers and pages

[[toc]]

With `std.http` a web server is an ordinary Kuda program: one file to build and one file to copy to the machine. This one answers with a page and greets a visitor by name:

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
        res.StartHTML(200, b"")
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
    let server = http.Bind("127.0.0.1:8080")?
    println("open http://127.0.0.1:8080")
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
curl 'http://127.0.0.1:8080/hello?name=<b>Mia'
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

`headers` holds complete lines, each with `\r\n` at its end, such as `b"Cache-Control: no-cache\r\n"`. Use `b""` when you have none. [Standard library](/docs/stdlib) lists the rest of `std.http`.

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

`x.web` signs a session, so that a visitor cannot change the cookie:

```kuda
pkg main

import (
    std.text
    x.web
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

Read the real key from the environment, and make each session id from random bytes. `web.SignCsrf` and `web.VerifyCsrf` protect a form in the same way. `x.web` also has WebSocket frames, server-sent events and cache tags: [Extended modules](/docs/x-modules) lists them.

## Write the page's program in Kuda

The target `browser` turns a Kuda file into JavaScript. The page and its elements are values that you can use directly, and a closure handles an event:

```kuda no_check
// To build it, add a last line: func main() { start() }
pkg page

import x.browser

func start() {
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

To send `page.js` and your HTML from the server, embed them with `--embed`. [Markdown and documentation](/docs/markdown-and-docs) shows how.

For heavy math in the page, build a WebAssembly module instead. [Compilation targets](/docs/targets) has a sample.

## Shimu, the web framework

[Shimu](https://github.com/odvcencio/shimu) is a web framework in Kuda on top of `std.http`. It adds pages from a folder of files, HTML templates, signed forms, live updates and 3D scenes. Its command creates a project that you can change:

```sh
shimu new nightwatch --template dashboard --name nightwatch
cd nightwatch
shimu dev
```

Its README explains how to build the command and how to add a page.

## Kuda Markup

Kuda also has a language for page components, in files that end in `.kdm`. This compiler does not build such files yet: it stops with `KD2415`. Write pages with `std.http` or with Shimu's HTML templates. The [Kuda Markup reference](https://github.com/odvcencio/kuda/blob/main/docs/KUDA_MARKUP.md) describes the language.
