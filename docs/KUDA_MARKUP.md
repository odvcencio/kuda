# Kuda Markup (`.kdm`)

Kuda Markup is a language for HTML components. The compiler turns each component into a Kuda function that writes HTML. Make a folder `hello` with two files. `card.kdm` holds a component:

```kdm
pkg main

component Card(title: str, tags: []str) {
  <article class="card">
    <h2>{title}</h2>
    @if tags.len == 0 {
      <p>No tags.</p>
    } @else {
      <ul>
        @for tag in tags key={tag} {
          <li>{tag}</li>
        }
      </ul>
    }
  </article>
}
```

`main.kd` calls it:

```kuda
pkg main

func main() -> i32 uses /io/stdout:wo {
    var page: [4096]u8
    let tags = ["kuda", "<markup>"]
    let n = RenderCard(page[..], b"", b"", "Hello", tags[..])
    if n > page.len {
        return 1
    }
    println("{}", page[..n].as_str())
    return 0
}
```

`kuda run hello` prints the page. Text is escaped, and the line breaks between tags are gone:

```text
<article class="card"><h2>Hello</h2><ul><li>kuda</li><li>&lt;markup&gt;</li></ul></article>
```

The compiler refuses unsafe markup, such as a `javascript:` address, with a code from `KD6000` to `KD6010` and the file, line and column.

Markup makes HTML on the server and nothing else. These forms compile, but do less than their names say:

- **`<style>`**: the compiler checks the CSS and then drops it. The page does not contain it, and class names are not changed. Put the CSS in a file and link to it.
- **`@island`**: you get the first HTML of the component. No command builds browser code from its handlers. See [Islands](#islands).
- **`<Form action={f}>`**: you get a form without a token against cross-site requests, and nothing answers its address. See [Routes and forms](#routes-and-forms).
- **Two `.kdm` files in one package**: in most cases the build stops with `KD2001 name is already declared`, because each file brings its own helper functions. Put the components of a package in one file, or give each file its own package.

## Packages, imports, and limits

Run `kuda check pages` on the folder of the package. A `.kdm` file alone is refused (`KD5000`). An error in the markup (`KD6000` to `KD6010`) gives the line in the `.kdm` file, also with `kuda check --json pages`. Any other error in a `.kdm` file, such as a wrong type (`KD2015`), gives a line of the Kuda code that the compiler made from it, so the number can be larger than the file.

`kuda lock` records the bytes of the components of a dependency, spaces included. Run it again after you change one.

- Optional `pkg name` or `package name` declaration (defaults to `main`).
- Single, aliased, and grouped top-level imports: `import std.math`, `import std.math as numeric`, `import ui "site/ui"` and `import ( ... )`. An import that the file does not use is refused (`KD2050`).
- Up to `512 KiB` of markup and `1 MiB` of the Kuda code made from it per file, `128` components and `64` imports per file, and `24` props per component.
- Up to `64` levels of nested markup, `32` levels of nested blocks (`@if`, `@for`, `@match`; each `@else if` counts as one level), `64` names from `@let` and `@for` at one place, `8` named slots per component, `32` attributes and `16` `class:name` attributes per element, `32` `signal` and `derived` values, `32` handlers per island and `32` `@action` functions per file. One more gives `KD6000`, and one more import gives `KD6009`.
- Props of any Kuda type: `str`, `[]u8`, `bool`, `i8`–`i64`, `u8`–`u64`, `usize`, `isize`, `f32`, `f64`, `&T`, `[]T`, `[N]T`, `?T`, structs, and enums. A prop has no default value.

## Dual rendering (buffer and streaming)

- **`component Name(props...)`** becomes a function that writes into a buffer:
  `func RenderName(mut kdmOut: []mut u8, kdmSlot: []u8, kdmAttrs: []u8, ...) -> usize`
  Pass `b""` for `kdmSlot` and `kdmAttrs`. `kdmAttrs` is not used yet. After them come the named slots, then the props.
  The result is the number of bytes in the page. A result larger than `kdmOut.len` means that a buffer was too small: send nothing from it. Example: `let n = RenderCard(out[..], b"", b"", "Hi")`, then `if n > out.len { return }`.
- **`stream component Name(props...)`** (and **`@stream component Name(props...)`**) becomes a function that sends the page in pieces through the `ChunkWriter` of `std.http`:
  `func WriteName(kdmW: &mut kdmHttp.ChunkWriter, kdmSlot: []u8, ...) uses /net:rw`
  A stream component calls the stream components in it directly, with `WriteChild(kdmW, ...)`. A buffer component in it is written into a small buffer on the stack first, and then to `kdmW`.
  A stream component can stand only directly in another stream component, not in a buffer component and not between the tags of another component (`KD6000`).
- The content between the tags of a component has room for `4096` bytes, the content of a named slot for `2048` bytes, and a buffer child in a stream component for `4096` bytes. Larger content is never cut: a buffer renderer returns a result larger than `kdmOut.len`, and a stream renderer sets `kdmW.failed` and ends without the last chunk.

## Expressions, attributes, and escaping

- `{expr}` writes a value. Text (`str` and `[]u8`) is escaped for HTML.
- Spaces and line breaks with nothing else between two tags or values are dropped: `{first} {last}` writes the two names without a space. Write the space as a value: `{first}{" "}{last}`.
- URL attributes (`href`, `src`, `action`, `poster`, `formaction`, `xlink:href`, `xml:base`, `data`, `cite`, `background`, `manifest`, `ping`, `longdesc`, `codebase`, `dynsrc`, `lowsrc`) take only a safe address: a path, or one that starts with `http:`, `https:`, `mailto:` or `tel:`. The compiler checks text (`KD6003`). A value is checked when the page is written, with `SafeHref` of `std.web`, and an unsafe one leaves the whole attribute out. A character reference in the scheme, as in `javascript&#58;`, is refused too.
- `srcset` and `imagesrcset` take only text, and each address in it is checked: `srcset="/a.png 1x, /b.png 2x"`. A value, as in `srcset={u}`, gives `KD6003`.
- `style` takes only text, and the CSS rules below hold for it: `style="color: red"`. A value, as in `style={s}`, gives `KD6005`. Use `class:name={cond}` for a style that depends on a value.
- `@html(expr)` and `{@html(expr)}` write text without escaping. Use them only for HTML that you made or checked. They work between tags only: `title={@html(s)}` gives `KD6002`.
- `{` and `}` in text need quotes: `{"{x}"}`. A quote, `//` or `/*` in text can hide a brace, so write such text as `{"it's // here"}`.
- The compiler knows the type of a prop, of its length and elements, and of a `@let` with a type. It takes a field and the result of a function as text. For a number or a boolean from there, name the type first: `@let price: i64 = item.price`, then `{price}`. Without it, the build stops with `KD2415 … the method bytes of i64`.
- `{name ?? "none"}` writes `name`, or `none` when the optional `name` has no value. For a number, name the type first: `@let count: i64 = found ?? 0`.
- Boolean attributes (`disabled`, `checked`, `selected`, `hidden`, `open`, `required`, etc.) are omitted when false.
- `class:name={cond}` adds the class `name` to the `class="..."` of the element when `cond` is true. The braces are needed.
- A prop of a child component that is not text needs braces: `<Row count={5} />`. `count="5"` gives `KD6010`.

## Control flow, slots, and composition

Both unparenthesized and parenthesized forms are supported:

- `@if cond { ... } @else if cond { ... } @else { ... }`
- `@for item in items key={expr} { ... }` and `@for i, item in items key={expr} { ... }`, where `i` is the index. The key names each row. It is not written to the page. `kuda lsp` warns when it is missing (`KD6004`).
- `@match expr { Pat(x) => { ... }, _ => { ... } }`. When `expr` is a prop, the compiler adds the name of its enum. For any other expression, write it: `Status.Ready(x) => { ... }`.
- `@let name = expr` and `@let name: Type = expr`
- Self-closing `<Card ... />` and block-children `<Layout title="Writing">...</Layout>` (inner children flow into `kdmSlot`).
- `<Slot />` (default) and `<Slot name="actions" />` (named slot, targeted by `slot="actions"` on direct child elements). A slot name is text with letters, digits and `_` only.
- `<Fragment>...</Fragment>` writes what is between its tags, without a tag of its own.
- After `import ui`, `<ui.Card ... />` calls `ui.RenderCard(...)`. The compiler does not compare the props with those of the other package: a missing one gives `KD2006`, not `KD6010`.

## `@island`, safe `<svg>`, and scoped `<style>`

- `@island component Counter(initial: i64) uses /dom/count:rw { ... }` takes `signal`, `derived`, contract annotations (`@invariant`, `@eventually`, `@fair`, `@requires`, `@ensures`), handlers (`func`), and the bindings `@click={handler}`, `@input={handler}` and `@submit={handler}`. The HTML gets the attributes `data-kdm-island`, `data-kdm-props` and `data-kdm-on-click`, which your own script can read. See [Islands](#islands) for what the compiler checks.
- `<script>`, `<iframe>`, `<object>`, `<embed>`, `<applet>`, `<base>` and `<foreignObject>` fail everywhere with `KD6002`. Inside `<svg>` only a fixed list of tags is allowed, so `<a>` and `<image>` fail there. The animation tags `<set>`, `<animate>`, `<animateTransform>`, `<animateMotion>` and `<animateColor>` fail everywhere, because they can put a script URL into `href` after the page has loaded.
- `<meta http-equiv="refresh">` and a value in `http-equiv` fail with `KD6002`. Send a redirect from the server instead.
- `<style>` takes CSS custom properties (`--*`, `var(--*)`), `@media`, `@layer`, `@keyframes`, `@supports` and `@container`. It refuses `@import`, `expression(`, `behavior:`, `-moz-binding:`, `url(javascript:...)`, `url(vbscript:...)`, `url(data:text/html...)` and a brace without its pair (`KD6005`). The CSS is checked and is not in the page. `src(...)` follows the rules of `url(...)`. An address with a quote, a bracket, a brace or `/*` needs quotes: `url("/a(1).png")`.
- `<style>` takes no attributes and needs its `</style>`. Its CSS must be complete, so that it cannot change the CSS of the next component. These also give `KD6005`: a comment, a string, a bracket, a `url(` or a rule without its end; `</style` in a string or a comment; `<!--` and `-->`; a zero byte; a backslash at the end of a line; a letter outside ASCII directly before `url(`; and more than `32` nested brackets.

## Diagnostics (`KD6000`–`KD6010`)

`kuda check`, `kuda build` and `kuda run` stop at the first error in a `.kdm` file and print it. They do not print the warnings of `KD6004`: only [the language server](#editors) shows them.

| Code | Severity | Meaning |
| --- | --- | --- |
| `KD6000` | error | Syntax error, unclosed tag or comment, duplicate component, or exceeded limit |
| `KD6001` | error | An event attribute of HTML, such as `onclick="..."` |
| `KD6002` | error | A tag that runs or embeds code, such as `<script>`, `@html` in an attribute, or a tag that is not allowed inside `<svg>` |
| `KD6003` | error | An unsafe address, such as `javascript:`, `vbscript:` or `data:`, also when tabs or character references hide it, or a value in `srcset` |
| `KD6004` | warning | Missing `<img alt>`, empty `<button>` without `aria-label`, or `@for` missing `key={...}` |
| `KD6005` | error | Unsafe or malformed CSS in `<style>` or `style="..."`, or a value in `style` |
| `KD6006` | error | An `@island` without `uses /dom/...` or `uses /nav/...`, or `@click`, `@input` or `@submit` outside an `@island` |
| `KD6007` | error | A cycle of `derived` values |
| `KD6008` | error | A contract that does not hold. No command reports it today |
| `KD6009` | error | An import that is not written correctly. A file or package that does not exist gives another code, or none |
| `KD6010` | error | A prop of a component in the same file that is missing or unknown, or text for a number or a boolean |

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
| `href={url}` with a URL from outside | Check it with `web.SafeHref` from `std.web`, then write it with `WriteEsc` |
| `<style>` | A CSS file that the page links to. Class names are global, so choose names that do not clash |
| `@island component` | A `wasm32` kernel, browser code in Kuda, or both. See [Web and 3D graphics](WEB_AND_GFX3D.md) |
| `@action` and `<Form>` | A handler that reads `req.FormValue` and checks a token with `web.VerifyCsrf` from `std.web` |
| `@requires`, `@ensures`, `@invariant` | Contracts in Kuda code, checked by `kuda verify`. See [Verification](VERIFICATION.md) |

[Shimu](https://github.com/odvcencio/shimu) is a web framework written in Kuda. It has file routes, `layout.html` files with a `<Slot />`, fragments, CSS for each page and signed forms. It builds pages from HTML files, not from `.kdm`.

## The `.kdm` files in the repository

| Path | What it is |
|---|---|
| `site/pages/views.kdm` | The components of the Kuda website. Start here for a page that is in use |
| `examples/app.kdm` | A layout, a page and a counter. It needs the types `Item` and `Status` from a `.kd` file in the same package |
| `examples/verified_checkout.kdm` | A checkout with contracts, which no command checks today |
| `kdm/testdata/ui/tokens.kdm` | A file with shared styles |
| `examples/fullstack_kdm/` | A site with a route for each file, written for a compiler that is retired. It does not build: its files name different packages (`KD5005`) |
| `examples/kuda_board/` | A task board, written for the same retired compiler. It does not build: it has several `.kdm` files in one package (`KD2001`) and calls functions as `model.Name` (`KD2002`) |

The sections below summarize the syntax of these files.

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
| `component Name(props)` | A component that the server writes. The page gets no JavaScript |
| `@stream component Name(props)` | The same, written to the response in chunks |
| `{expression}` | A value, escaped as HTML text |
| `<Slot />`, `<Slot name="actions" />` | The place for the children of a component. A child with `slot="actions"` goes to the named slot |
| `<Link href="..." prefetch="hover" transition>` | An `<a>` with the same attributes. `prefetch` and `transition` do nothing unless your own script reads them |
| `<CanvasBoard scene="..." />` | An empty `<div data-kdm-canvas="1">` with the same attributes. Your own script must draw the scene |
| `<style>` | CSS that is checked and not written to the page |
| `@if`, `@else if`, `@else` | A condition |
| `@for (item in items) key={item.id}` | A loop. `@for (i, item in items)` also gives the index, which comes first |
| `@match (value) { Case(x) => { ... } _ => { ... } }` | A choice by enum case |

## Kuda modules in a page

A `.kdm` file is part of the package of its folder. It calls the functions and uses the types of the `.kd` files there by their plain names, as in `@let d: i64 = Twice(n)`. It needs no import for that. `import "./model.kd"` is accepted and does nothing, so `model.Twice(n)` gives `KD2002`.

- Each `{...}` runs its expression. To call a function once and read two fields of its result, name the result first: `@let user = Load(id)`.
- A loop can walk a slice or a fixed array. Its items can be structs and enum values.
- An optional has `has_val`, and `val` is its value: `@if found.has_val { ... }`.

## Islands

An island is a component with state and handlers. The compiler writes its first HTML. It does not build code for the browser, so a click on this counter does nothing:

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

`RenderCounter(page[..], b"", b"", 3)` writes this HTML, here with line breaks:

```html
<div data-kdm-island="Counter" data-kdm-props="initial" class="counter">
<span class="count">3</span>
<span>6</span>
<button type="button" data-kdm-on-click="increment">Increment</button>
</div>
```

| Construct | What the compiler does |
|---|---|
| `signal` | Writes its first value |
| `derived` | Computes its first value. A cycle of derived values is an error (`KD6007`) |
| `func` | Skips it. The body of a handler is not checked, so a mistake in it gives no error |
| `@click={f}`, `@input={f}`, `@submit={f}` | Writes the name of the handler as `data-kdm-on-click="f"`. It does not check that the handler exists |
| `uses /dom/<name>:rw` | Requires it (`KD6006`) |

For a page that reacts in the browser, write [browser code in Kuda](WEB_AND_GFX3D.md).

## Contracts of an island

An island can state what must hold in every state that its handlers can reach. **No command checks these statements today.** The compiler reads the annotations and skips them, and `kuda verify` passes even when one is false. For contracts that are checked, put them on Kuda functions: see [Verification](VERIFICATION.md). `examples/verified_checkout.kdm` uses all of these:

| Annotation | Meaning |
|---|---|
| `@invariant(e)` | `e` holds in every state |
| `@requires(e)` | The handler below runs only when `e` holds |
| `@ensures(e)` | `e` holds after the handler. `old(x)` is the value before it |
| `@eventually(e)` | `e` becomes true at some point in every fair run |
| `@fair(f)` | The run does not put off the handler `f` for ever |

## Routes and forms

No command turns a folder of `.kdm` files into a site. Choose the page for a path in your server, and call its `Render` or `Write` function.

`@action func subscribe(email: str) uses /fs/leads:wo { ... }` declares a function that a form names. `<Form action={subscribe} method="post">` becomes `<form action="/_kdm/action/subscribe" method="post">`. The rest is up to your server:

1. Make a token with `web.SignCsrf` from `std.web` and pass it to the page as a prop.
2. Put it in the form: `<input type="hidden" name="csrf" value={token} />`.
3. Answer `POST /_kdm/action/subscribe`. Read the fields with `req.FormValue`, check the token with `web.VerifyCsrf`, and then call `subscribe`.

## Error codes

`kuda explain-error KD6001` prints the cause and the fix of a code. [Diagnostics](#diagnostics-kd6000kd6010) lists all of them.

## Editors

The VS Code extension in `editors/vscode/` colors `.kdm` files. `kuda lsp` lists the components of an open `.kdm` file and reports `KD6000` to `KD6006` as you type, with the warnings of `KD6004`. It finds fewer mistakes than the compiler, for example no missing props, so run `kuda check` on the folder too. `kuda fmt` does not take `.kdm` files, and `kuda highlight --lang kdm` writes them without colours.
