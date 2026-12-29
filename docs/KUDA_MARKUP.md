# Kuda Markup (`.kdm`)

Put a `.kdm` file beside the Kuda sources in a package. Run `kuda check pages`, `kuda test pages` or build the application that imports `pages`. The native compiler reads the original component bytes for the source lock, then generates checked functions in memory. There is no extra code generation step.

```html
package pages

component Label(title: str) {<em>{title}</em>}
component Card(title: str, href: []u8, count: usize) {
  <article>
    <style>em { font-weight: bold }</style>
    <a href={href}><Label title={title} /></a>
    <output>{count}</output>
    <Slot />
  </article>
}
```

```kuda
var out: [1024]u8
let size = pages.RenderCard(out[..], b"<p>Ready</p>", b"", "A & B", b"/items", 2)
if size <= out.len {
    writer.Write(out[..size])
}
```

The arguments are the destination, trusted HTML for the default slot, a reserved empty byte slice, then the props in declaration order. Pass only application-rendered HTML to the slot. A failed render returns `text.Bad()`. Discard the whole buffer on failure.

- Props can be `str`, `[]u8`, `bool`, `usize`, `u32` or `i64`. A binding is a prop name in braces. Text and attribute values are escaped. Dynamic URL values also pass through `web.SafeHref`.
- Put double quotes around static attributes. A dynamic prop supplies the entire attribute value. HTML names use lowercase. Close every non-void tag.
- Declare a child earlier in the file. Pass its props by name in a self-closing tag. Unknown, missing, duplicate and mistyped props stop the build.
- Put `<style>` inside the element it styles. Shimu and other consumers receive an implicit CSS `@scope` rooted at that parent. Browsers without `@scope` ignore these rules.
- Files support up to 64 components, 12 props per component, 64 levels of HTML and 512 KiB of generated source. Use ordinary Kuda for loops, branching, event handlers and arbitrary expressions. The old standalone `web-build file.kdm` pipeline and template directives are outside this subset.

For tools that receive content at runtime, pipe up to 256 KiB into `kuda md render -` or `kuda highlight --html -`. Both filters use the native Markdown and code renderers.

## Write the page in Kuda

A component becomes a function that writes to an `http.ChunkWriter`. `WriteStr` writes your own markup. `WriteEsc` escapes a value, so text from a user cannot become HTML.

```kuda
pkg main

import std.http

struct Item {
    name: str,
    ready: bool,
}

func layoutTop(w: &mut http.ChunkWriter, title: str) uses /net:rw {
    w.WriteStr("<!doctype html><main><h1>")
    w.WriteEsc(title.bytes())
    w.WriteStr("</h1>\n")
}

func layoutEnd(w: &mut http.ChunkWriter) uses /net:rw {
    w.WriteStr("</main>\n")
}

func page(res: &http.Response, title: str, items: []Item) uses /net:rw {
    guard res.StartHTML(200, b"") else {
        return
    }
    var w = res.Writer()
    layoutTop(&mut w, title)
    w.WriteStr("<ul>\n")
    for item in items {
        w.WriteStr("<li>")
        w.WriteEsc(item.name.bytes())
        if !item.ready {
            w.WriteStr(" (loading)")
        }
        w.WriteStr("</li>\n")
    }
    w.WriteStr("</ul>\n")
    layoutEnd(&mut w)
    w.Finish()
}

func main() -> void ! (http.AcceptErr | Errno) uses /net:rw, /io/stdout:wo {
    let items = [Item.{ name: "Scene <1>", ready: true }, Item.{ name: "Scene 2", ready: false }]
    let listener = http.Bind("127.0.0.1:8080")?
    defer listener.Close()
    println("http://127.0.0.1:8080/")
    var buf: [16384]u8
    while true {
        let fd = listener.AcceptClient(-1)?
        match http.Receive(fd, buf, 5000) {
            Result.Ok(req) => {
                let res = http.NewResponse(fd, &req)
                page(&res, "Scenes", items[..])
            },
            _ => {},
        }
        net.close(fd)
    }
}
```

Save it as `page.kd`, run `kuda run page.kd` and open <http://127.0.0.1:8080/>. The server sends:

```text
<!doctype html><main><h1>Scenes</h1>
<ul>
<li>Scene &lt;1&gt;</li>
<li>Scene 2 (loading)</li>
</ul>
</main>
```

| In `.kdm` | In Kuda |
|---|---|
| `component Name(...)` | A function that takes `w: &mut http.ChunkWriter` |
| `{value}` | `w.WriteEsc(value.bytes())` |
| `@if`, `@for`, `@match` | `if`, `for`, `match` |
| `<Slot />` | Two functions, one for the markup before the content and one for the markup after it |
| `href={url}` with a URL from outside | Check it with `web.SafeHref` from `x.web`, then write it with `WriteEsc` |
| `<style>` | A CSS file that the page links to. Class names are global, so choose names that do not clash |
| `@island component` | A `wasm32` kernel, browser code in Kuda, or both. See [Web and 3D graphics](WEB_AND_GFX3D.md) |
| `@action` and `<Form>` | A handler that reads `req.FormValue` and checks a token with `web.VerifyCsrf` from `x.web` |
| `@requires`, `@ensures`, `@invariant` | Contracts in Kuda code, checked by `kuda verify`. See [Verification](VERIFICATION.md) |

[Shimu](https://github.com/odvcencio/shimu) is a web framework written in Kuda. It has file routes, `layout.html` files with a `<Slot />`, fragments, CSS for each page and signed forms. It builds pages from HTML files, not from `.kdm`.

## The `.kdm` files in the repository

| Path | What it is |
|---|---|
| `examples/app.kdm` | A layout, a page and a counter |
| `examples/verified_checkout.kdm` | A checkout with contracts |
| `examples/fullstack_kdm/` | A site with a route for each file |
| `examples/kuda_board/` | A task board that imports a Kuda module |
| `site/pages/views.kdm` | The components of the Kuda website |
| `kdm/testdata/ui/tokens.kdm` | A file with shared styles |

The rest of this page describes the language as the Go-based compiler read it. Nothing in this repository runs it.

## Components

This is `examples/app.kdm`, shortened:

```kdm
package showcase

component Layout(title: str) {
  <style>
    .shell { max-width: 960px; margin: 0 auto; padding: 1.5rem; }
  </style>

  <main class="shell">
    <h1>{title}</h1>
    <section class="panel">
      <Slot />
    </section>
  </main>
}

component App(title: str, show_board: bool, items: []Item, status: Status) {
  <Layout title={title}>
    @if (show_board) {
      <CanvasBoard scene="hero" backend="webgpu" width="640" height="360" />
    } @else {
      <p>Scene paused.</p>
    }
    <ul>
      @for (item in items) key={item.id} {
        <li>{item.name}</li>
      }
    </ul>
    @match (status) {
      Ready(msg) => {
        <p>{msg}</p>
      }
      _ => {
        <p>Loading...</p>
      }
    }
  </Layout>
}
```

| Construct | Meaning |
|---|---|
| `component Name(props)` | A component that the server renders. It sends no JavaScript |
| `@stream component Name(props)` | The same, written to the response in chunks |
| `{expression}` | A value, escaped as HTML text |
| `<Slot />`, `<Slot name="actions" />` | The place for the children of a component. A child with `slot="actions"` goes to the named slot |
| `<Link href="..." prefetch="hover" transition>` | A link on the same site. `prefetch` is `hover`, `viewport` or `none`. `transition` asks for a view transition |
| `<CanvasBoard scene="..." />` | The place for a 3D scene |
| `<style>` | CSS that applies only to this component |
| `@if`, `@else if`, `@else` | A condition |
| `@for (item in items) key={item.id}` | A loop. `@for (item, i in items)` also gives the index. The key names each row |
| `@match (value) { Case(x) => { ... } _ => { ... } }` | A choice by enum case |

## Kuda modules in a page

`import "./model.kd"` makes the exported functions of a Kuda file available as `model.Name(...)`. `import "./card.kdm"` does the same for the components of another file. `examples/kuda_board/index.kdm` uses both.

- Each call in the page runs once, even when the page reads several fields of its result.
- A loop can walk a read-only slice or a fixed array. Its items can be structs and enum values.
- A result has the field `err`, and an optional has `has_val`. Only a success or a present value has `val`.
- A mutable slice or a pointer cannot be passed to the page.

## Islands

An island is a component that runs in the browser. It compiled to a WebAssembly module, which sent patches to the page.

```kdm
@island component Counter(initial: i64) uses /dom/counter:rw {
  signal count: i64 = initial
  derived doubled: i64 = count * 2
  func increment() {
    count = count + 1
  }

  <div class="counter">
    <span class="count">{count}</span>
    <span>{doubled}</span>
    <button type="button" @click={increment}>Increment</button>
  </div>
}
```

| Construct | Meaning |
|---|---|
| `signal` | A value that the handlers change. The page shows the new value |
| `derived` | A value computed from signals. A cycle of derived values is an error |
| `func` | A handler |
| `@click={f}`, `@input={f}`, `@submit={f}` | Runs a handler for an event |
| `uses /dom/<name>:rw` | The capability that lets the island change its own part of the page |

## Contracts of an island

An island could state what must hold in every state that its handlers can reach. `kuda verify` of the Go-based compiler checked it by trying each order of events. `examples/verified_checkout.kdm` uses all of these:

| Annotation | Meaning |
|---|---|
| `@invariant(e)` | `e` holds in every state |
| `@requires(e)` | The handler below runs only when `e` holds |
| `@ensures(e)` | `e` holds after the handler. `old(x)` is the value before it |
| `@eventually(e)` | `e` becomes true at some point in every fair run |
| `@fair(f)` | The run does not put off the handler `f` for ever |

## Routes and forms

A folder of `.kdm` files was a site. `examples/fullstack_kdm/` has this shape:

| File | Route |
|---|---|
| `layout.kdm` | Wraps every page. The page goes into its `<Slot />` |
| `index.kdm` | `/` |
| `checkout.kdm` | `/checkout` |
| `products/[id].kdm` | `/products/<id>`. The component gets the property `id` |
| `404.kdm` | Every path without a file |

`@action func subscribe(email: str) uses /fs/leads:wo { ... }` declares a function that a form can call. `<Form action={subscribe} method="post">` renders an ordinary HTML form with a hidden token against cross-site requests, so it works without JavaScript.

## Error codes

`kuda explain-error KD6001` prints the cause and the fix of a code. No command of this compiler reports these codes, because none reads `.kdm`.

| Code | What it refuses |
|---|---|
| `KD6000` | A syntax error, or two components with one name |
| `KD6001` | An event attribute of HTML, such as `onclick="..."` |
| `KD6002` | A tag that runs or embeds code: `<script>`, `<object>`, `<embed>`, `<applet>`, `<base>`, `<iframe srcdoc>`, `<meta http-equiv="refresh">` |
| `KD6003` | An unsafe URL, such as `javascript:`, `vbscript:` or `data:text/html`, also when it is hidden with tabs or entities |
| `KD6004` | A warning: an `<img>` without `alt`, a `<button>` without a name, or a `@for` without a key |
| `KD6005` | Unsafe CSS: `@import`, `expression(`, `behavior:`, a script URL, a hidden escape or a brace without its pair |
| `KD6006` | A handler that uses `/dom` or `/nav` without a matching `uses` |
| `KD6007` | A cycle of `derived` values |
| `KD6008` | A contract that does not hold. The message shows the events that break it |
| `KD6009` | An import of a `.kd` file, or a call into one, that is not valid |
| `KD6010` | A property that a child component needs but does not get, or does not know |

## Editors

The VS Code extension in `editors/vscode/` colors `.kdm` files. `kuda lsp` reads one as Kuda source and reports `KD1001`.
