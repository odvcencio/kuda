# Kuda Markup (`.kdm`)

Kuda Markup (`.kdm`) compiles HTML-like components, control flow, slots, scoped `<style>` blocks, and capability-gated `@island` components directly into zero-dependency Kuda code via `kudac/standalone/markup.kd`. All compiler tables live in static `.bss` storage with zero heap allocation and emit `KD6000`–`KD6010` diagnostics with `path:line:col` locations.

## Packages, imports, and limits

Run `kuda check pages` on the package directory. `kuda check --json pages` points markup errors at the original `.kdm` file. `kuda lock` records the source bytes of dependency components, including whitespace. Regenerate the lock after adding a component to a dependency.

- Optional `pkg name` or `package name` declaration (defaults to `main`).
- Single, aliased, and grouped top-level imports: `import std.math`, `import std.math as numeric`, `import ui "site/ui"`, `import ( ... )`, and relative `.kd`/`.kdm` imports (`import "./model.kd"`).
- Up to `128` components per file, `24` props per component, and a `1 MiB` emitted Kuda buffer.
- Up to `64` levels of nested markup, `32` levels of nested blocks (`@if`, `@for`, `@match`; each `@else if` counts as one level), `64` names from `@let` and `@for` at one place, `8` named slots per component, `16` `class:name` attributes per element, `32` `signal` and `derived` values, `32` handlers per island and `32` `@action` functions per file. One more gives `KD6000`.
- Arbitrary Kuda prop types: `str`, `[]u8`, `bool`, `i8`–`i64`, `u8`–`u64`, `usize`, `isize`, `f32`, `f64`, `&T`, `[]T`, `[N]T`, `?T`, structs, and enums.

## Dual rendering (buffer and streaming)

- **`component Name(props...)`** emits a zero-dependency buffer renderer:
  `func RenderName(mut kdmOut: []mut u8, kdmSlot: []u8, kdmAttrs: []u8, ...) -> usize`
  Files without stream components emit **no** `std.http` import.
  The result is the number of bytes in the page. A result larger than `kdmOut.len` means that a buffer was too small: send nothing from it. Example: `let n = RenderCard(out[..], b"", b"", "Hi")`, then `if n > out.len { return }`.
- **`stream component Name(props...)`** (and **`@stream component Name(props...)`**) emits a streaming renderer using `std.http.ChunkWriter`:
  `func WriteName(kdmW: &mut kdmHttp.ChunkWriter, kdmSlot: []u8, ...) uses /net:rw`
  Streaming components call nested stream children directly with `WriteChild(kdmW, ...)` and render nested buffer children into a small bounded stack buffer before writing to `kdmW`.
  A stream component can stand only directly in another stream component, not in a buffer component and not between the tags of another component (`KD6000`).
- The content between the tags of a component has room for `4096` bytes, the content of a named slot for `2048` bytes, and a buffer child in a stream component for `4096` bytes. Larger content is never cut: a buffer renderer returns a result larger than `kdmOut.len`, and a stream renderer sets `kdmW.failed` and ends without the last chunk.

## Expressions, attributes, and escaping

- `{expr}` auto-escapes `str` and `[]u8` values with `kdmWeb.Escaped` (`x.web`) in buffer components and `kdmW.WriteEsc` in stream components.
- URL attributes (`href`, `src`, `action`, `poster`, `formaction`, `xlink:href`, `xml:base`, `data`, `cite`, `background`, `manifest`, `ping`, `longdesc`, `codebase`, `dynsrc`, `lowsrc`) are statically checked at compile time (`KD6003`) and fail-closed validated at runtime with `kdmWeb.SafeHref` for dynamic expressions. A character reference in the scheme, as in `javascript&#58;`, is refused too.
- `srcset` and `imagesrcset` take only text, and each address in it is checked: `srcset="/a.png 1x, /b.png 2x"`. A value, as in `srcset={u}`, gives `KD6003`.
- `style` takes only text, and the CSS rules below hold for it: `style="color: red"`. A value, as in `style={s}`, gives `KD6005`. Use `class:name={cond}` for a style that depends on a value.
- `@html(expr)` and `{@html(expr)}` emit caller-trusted raw bytes without escaping. They work between tags only: `title={@html(s)}` gives `KD6002`.
- `{` and `}` in text need quotes: `{"{x}"}`. A quote, `//` or `/*` in text can hide a brace, so write such text as `{"it's // here"}`.
- The compiler knows the type of a prop, of its length and elements, and of a `@let` with a type. It takes a field and the result of a function as text. For a number or a boolean from there, name the type first: `@let price: i64 = item.price`, then `{price}`.
- `a ?? b` lowers to `.has_val` / `.val` null-coalescing.
- Boolean attributes (`disabled`, `checked`, `selected`, `hidden`, `open`, `required`, etc.) are omitted when false.
- `class:name={cond}` merges conditional class toggles onto the element's `class="..."` attribute. The braces are needed.
- A prop of a child component that is not text needs braces: `<Row count={5} />`. `count="5"` gives `KD6010`.

## Control flow, slots, and composition

Both unparenthesized and parenthesized forms are supported:

- `@if cond { ... } @else if cond { ... } @else { ... }`
- `@for item in items key={expr} { ... }` and `@for i, item in items key={expr} { ... }` (missing `key={...}` emits warning `KD6004`)
- `@match expr { Pat(x) => { ... }, _ => { ... } }`. When `expr` is a prop, the compiler adds the name of its enum. For any other expression, write it: `Status.Ready(x) => { ... }`.
- `@let name = expr` and `@let name: Type = expr`
- Self-closing `<Card ... />` and block-children `<Layout title="Writing">...</Layout>` (inner children flow into `kdmSlot`).
- `<Slot />` (default) and `<Slot name="actions" />` (named slot, targeted by `slot="actions"` on direct child elements). A slot name is text with letters, digits and `_` only.
- `<Fragment>...</Fragment>` emits children directly with no wrapper tag.
- Cross-package components `<ui.Card ... />` emit `ui.RenderCard(...)`.

## `@island`, safe `<svg>`, and scoped `<style>`

- `@island component Counter(initial: i64) uses /dom/count:rw { ... }` supports `signal`, `derived`, formal contract annotations (`@invariant`, `@eventually`, `@fair`, `@requires`, `@ensures`), handlers (`func`), and typed `@click={handler}`, `@input={handler}`, `@submit={handler}` bindings. It emits `data-kdm-island`, `data-kdm-props`, and `data-kdm-on-*` attributes on the rendered HTML.
- Inline `<svg>` elements are restricted to a safe SVG tag allowlist; `<script>`, `<foreignObject>`, `<iframe>`, `<object>`, `<embed>`, and disallowed SVG tags fail with `KD6002`. The animation tags `<set>`, `<animate>`, `<animateTransform>`, `<animateMotion>` and `<animateColor>` fail everywhere, because they can put a script URL into `href` after the page has loaded.
- `<meta http-equiv="refresh">` and a value in `http-equiv` fail with `KD6002`. Send a redirect from the server instead.
- Scoped `<style>` blocks allow CSS custom properties (`--*`, `var(--*)`) and `@media`, `@layer`, `@keyframes`, `@supports`, and `@container`, while rejecting `@import`, `expression(`, `behavior:`, unsafe `url(javascript:...)` / `url(vbscript:...)` / `url(data:text/html...)`, and unbalanced braces (`KD6005`). `src(...)` follows the rules of `url(...)`. An address with a quote, a bracket, a brace or `/*` needs quotes: `url("/a(1).png")`.
- `<style>` takes no attributes and needs its `</style>`. Its CSS must be complete, so that it cannot change the CSS of the next component. These also give `KD6005`: a comment, a string, a bracket, a `url(` or a rule without its end; `</style` in a string or a comment; `<!--` and `-->`; a zero byte; a backslash at the end of a line; a letter outside ASCII directly before `url(`; and more than `32` nested brackets.

## Diagnostics (`KD6000`–`KD6010`)

| Code | Severity | Meaning |
| --- | --- | --- |
| `KD6000` | error | Syntax error, unclosed tag or comment, duplicate component, or exceeded limit |
| `KD6001` | error | Raw inline `on*` event attribute forbidden |
| `KD6002` | error | Dangerous raw HTML, `@html` in an attribute, or disallowed inline `<svg>` tag |
| `KD6003` | error | Unsafe URL scheme in URL attribute, or a value in `srcset` |
| `KD6004` | warning | Missing `<img alt>`, empty `<button>` without `aria-label`, or `@for` missing `key={...}` |
| `KD6005` | error | Unsafe or malformed CSS in `<style>` or `style="..."`, or a value in `style` |
| `KD6006` | error | `@island` missing `uses /dom/...` capability or `@click`/`@input`/`@submit` outside `@island` |
| `KD6007` | error | Cyclic reactive `derived` dependency graph |
| `KD6008` | error | Component formal verification failure |
| `KD6009` | error | Invalid or malformed import |
| `KD6010` | error | Missing required or unknown child component prop, or text for a number or a boolean |

## Manual Kuda equivalent

For pages written directly in Kuda without `.kdm`, a component maps to a function taking `w: &mut http.ChunkWriter`:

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

The sections below summarize the `.kdm` syntax used across those repository examples.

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
