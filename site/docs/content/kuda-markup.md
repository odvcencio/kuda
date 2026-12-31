# Kuda Markup (`.kdm`)

[[toc]]

Kuda Markup (`.kdm`) is a server-side HTML component language compiled directly into Kuda functions. Each component accepts typed props, escapes text automatically, rejects unsafe HTML and CSS at compile time (`KD6000`–`KD6010`), and renders either into a fixed caller-owned buffer or straight into a chunked [`std.http`](/api/std.http) response.

For HTTP routing, cookies, CSRF tokens, and full-page assembly, see [Web servers and pages](/docs/web-and-kdm).

## Your first component

Put components in a `.kdm` file inside a package directory. Save this as `card.kdm`:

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

Call the generated `RenderCard` function from `main.kd` in the same folder:

```kuda no_check
// Requires card.kdm in the same package folder. Run with: kuda run .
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

Run `kuda run` on the **directory**, never on a single `.kdm` file (passing a lone `.kdm` file fails with `KD5000`):

```text
<article class="card"><h2>Hello</h2><ul><li>kuda</li><li>&lt;markup&gt;</li></ul></article>
```

Whitespace-only gaps between tags are stripped, and values inside `{...}` are HTML-escaped automatically.

:::warning
Compile-time `.kdm` checks generate server-side HTML only. `<style>` blocks are validated and **dropped** (not emitted, not scoped), `@island` emits initial SSR HTML only without generating browser JS, and `<Form action={f}>` emits a bare `<form>` without CSRF enforcement. Put CSS in a served stylesheet, validate CSRF tokens with `std.web`, and use [Shimu](https://github.com/odvcencio/shimu) (`shimu split`) when you need reactive client-side `.kdm` compilation.
:::

## Packages, imports, and compiler limits

A `.kdm` file belongs to its directory's package and shares functions and types with `.kd` files in that directory by plain name — no import is needed for sibling `.kd` declarations.

- Optional `pkg name` or `package name` header (defaults to `main`).
- Single, aliased, and grouped imports: `import std.math`, `import std.math as numeric`, `import ui "site/ui"`, and `import ( ... )`. Unused imports fail with `KD2050`.
- Keep all components of a package in **one `.kdm` file** or split them into separate packages. Two `.kdm` files in one package usually collide with `KD2001` on generated helpers.
- `kuda lock` hashes `.kdm` dependency bytes verbatim (including whitespace). Re-run `kuda lock` after editing a dependency component.

| Limit | Cap |
| --- | --- |
| Source / generated Kuda per file | `512 KiB` markup / `1 MiB` generated Kuda |
| Components / imports per file | `128` components / `64` imports |
| Props per component | `24` (no default values) |
| Nesting depth | `64` markup tags / `32` control blocks (`@if`, `@for`, `@match`) |
| Local bindings in scope | `64` (`@let` and `@for` names) |
| Named slots per component | `8` |
| Attributes / `class:name` per element | `32` attributes / `16` `class:name` directives |
| Buffer child / named slot scratch | `4096` bytes inner slot / `2048` bytes named slot |

Supported prop types cover `str`, `[]u8`, `bool`, `i8`–`i64`, `u8`–`u64`, `usize`, `isize`, `f32`, `f64`, `&T`, `[]T`, `[N]T`, `?T`, structs, and enums.

## Dual rendering: buffer and `@stream`

Every component compiles to one of two signatures depending on whether you mark it `@stream`:

| Form | Generated signature | Overflow behavior |
| --- | --- | --- |
| `component Name(props...)` | `func RenderName(mut kdmOut: []mut u8, kdmSlot: []u8, kdmAttrs: []u8, ...) -> usize` | Returns required byte count `> kdmOut.len`; send nothing when `n > kdmOut.len` |
| `@stream component Name(props...)` (or `stream component`) | `func WriteName(kdmW: &mut kdmHttp.ChunkWriter, kdmSlot: []u8, ...) uses /net:rw` | Sets `kdmW.failed` and stops without emitting the final chunk |

Pass `b""` for `kdmSlot` when there is no default slot content, and `b""` for `kdmAttrs` (currently unused). Named slot arguments follow `kdmAttrs`, followed by your declared props.

A `@stream` component can call another `@stream` component directly via `WriteChild(kdmW, ...)`, or render a buffer component through a `4096`-byte stack scratch buffer before flushing to `kdmW`. A `@stream` component cannot be placed inside a buffer component or inside another component's slot (`KD6000`).

## Expressions, attributes, and escaping

- `{expr}` escapes `str` and `[]u8` for HTML text and attribute values.
- Whitespace between two tags or expressions is dropped: `{first} {last}` concatenates without a space. Write `{first}{" "}{last}` when you need a literal space.
- Literal braces or quotes/comment markers inside text must be quoted: `{"{x}"}` or `{"it's // here"}`.
- Optional fallback works with `{name ?? "none"}`. For numeric or boolean values read from a field, function call, or fallback, annotate the type with `@let` first so the compiler does not treat the value as text (`KD2415`): `@let price: i64 = item.price`, then `{price}`.
- Boolean attributes (`disabled`, `checked`, `selected`, `hidden`, `open`, `required`, etc.) are omitted when `false`.
- `class:name={cond}` appends `name` to `class="..."` when `cond` evaluates to `true`.
- Non-text props passed to child components require braces: `<Row count={5} />` (`count="5"` fails with `KD6010`).

### URL, `srcset`, `style`, and raw HTML rules

- **URL attributes** (`href`, `src`, `action`, `poster`, `formaction`, `xlink:href`, `xml:base`, `data`, `cite`, `background`, `manifest`, `ping`, `longdesc`, `codebase`, `dynsrc`, `lowsrc`) accept only relative paths or `http:`, `https:`, `mailto:`, and `tel:`. Literals are rejected at compile time (`KD6003`); dynamic values are checked at render time with `web.SafeHref` from [`std.web`](/api/std.web) and dropped if unsafe. Character-reference obfuscation such as `javascript&#58;` is rejected.
- **`srcset` and `imagesrcset`** allow string literals only, checking every URL inside (`srcset={u}` fails with `KD6003`).
- **`style` attributes** allow string literals only (`style={s}` fails with `KD6005`). Use `class:name={cond}` for conditional styling.
- **`@html(expr)`** writes unescaped bytes between tags only. Using it inside an attribute fails with `KD6002`.

## Control flow, slots, and composition

Both unparenthesized and parenthesized conditions work:

- **Conditionals:** `@if cond { ... } @else if cond { ... } @else { ... }`
- **Loops:** `@for item in items key={expr} { ... }` and `@for i, item in items key={expr} { ... }`. The `key` expression is not emitted to HTML; `kuda lsp` warns when missing (`KD6004`).
- **Matching:** `@match expr { Pat(x) => { ... }, _ => { ... } }`. For a prop of enum type, the enum prefix is implicit; for other expressions, write `Status.Ready(x) => { ... }`.
- **Bindings:** `@let name = expr` and `@let name: Type = expr`.
- **Slots:** `<Slot />` receives default block children (`<Layout title="Docs"><p>Body</p></Layout>`). `<Slot name="actions" />` receives direct child elements carrying `slot="actions"`.
- **Fragments:** `<Fragment>...</Fragment>` groups siblings without emitting a wrapper element.
- **Cross-package calls:** After `import ui`, `<ui.Card title="Hi" />` calls `ui.RenderCard(...)`. Prop mismatches surface as Kuda type errors (`KD2006`) rather than `KD6010`.

## Scoped `<style>`, safe `<svg>`, and `@island`

- **Forbidden elements (`KD6002`):** `<script>`, `<iframe>`, `<object>`, `<embed>`, `<applet>`, `<base>`, `<foreignObject>`, `<meta http-equiv="refresh">`, dynamic `http-equiv`, and SVG animation tags (`<set>`, `<animate>`, `<animateTransform>`, `<animateMotion>`, `<animateColor>`) are rejected everywhere. Inside `<svg>`, only a fixed allowlist of safe geometry/presentation elements is permitted (`<a>` and `<image>` are rejected).
- **`<style>` validation (`KD6005`):** Supports CSS custom properties (`--*`, `var(--*)`), `@media`, `@layer`, `@keyframes`, `@supports`, and `@container`. Rejects `@import`, `expression(`, `behavior:`, `-moz-binding:`, unsafe `url(...)` / `src(...)` schemes, unbalanced braces, unclosed comments/strings, `<!--`/`-->`, `</style` inside comments or strings, NUL bytes, trailing line backslashes, and bracket nesting above `32`. `<style>` takes no attributes and requires `</style>`. Remember that validated CSS is stripped from the emitted HTML.
- **`@island` components:** `@island component Counter(initial: i64) uses /dom/counter:rw { ... }` parses `signal`, `derived`, handlers (`func`), and `@click` / `@input` / `@submit` bindings, emitting `data-kdm-island`, `data-kdm-props`, and `data-kdm-on-click` attributes with the initial SSR state. The compiler enforces `uses /dom/...` or `/nav/...` (`KD6006`) and rejects cyclic `derived` definitions (`KD6007`). Handler bodies and island contract annotations (`@invariant`, `@requires`, `@ensures`, `@eventually`, `@fair`) are skipped by the core compiler today; put checked contracts on Kuda functions and run [`kuda verify`](/docs/verification).

## Diagnostics and linting `.kdm`

`kuda check`, `kuda build`, and `kuda run` validate `.kdm` files inside the target package directory and stop at the first error. `kuda fmt` does not format `.kdm` files, and `kuda highlight --lang kdm` emits plain text. `kuda lint` runs on `.kd` files; for `.kdm` diagnostics and `KD6004` warnings while editing, use `kuda lsp` and run `kuda check <dir>` in CI.

| Code | Severity | Meaning |
| --- | --- | --- |
| `KD6000` | error | Syntax error, unclosed tag/comment, duplicate component, `@stream` nesting error, or limit exceeded |
| `KD6001` | error | Raw HTML event attribute such as `onclick="..."` |
| `KD6002` | error | Forbidden tag (`<script>`, `<iframe>`, etc.), `@html` in an attribute, or disallowed `<svg>` element |
| `KD6003` | error | Unsafe URL scheme (`javascript:`, `vbscript:`, `data:`) or dynamic `srcset` |
| `KD6004` | warning | Missing `<img alt>`, empty `<button>` without `aria-label`, or `@for` missing `key={...}` (reported by `kuda lsp`) |
| `KD6005` | error | Unsafe or malformed CSS in `<style>` or `style="..."`, or dynamic `style` |
| `KD6006` | error | `@island` missing `uses /dom/...` or `/nav/...`, or `@click`/`@input`/`@submit` outside an `@island` |
| `KD6007` | error | Cycle in `derived` definitions |
| `KD6008` | error | Island contract error (reserved; no command reports it today) |
| `KD6009` | error | Malformed import or import count limit exceeded |
| `KD6010` | error | Missing/unknown prop on a same-file component, or string literal passed for a non-text prop |

Type errors inside `.kdm` expressions (such as `KD2015`) report line numbers against the generated Kuda code, which can be larger than the `.kdm` file. Run `kuda explain-error KD6003` for inline remediation text.

## When to add Shimu

The core compiler gives you zero-dependency, statically escaped SSR components (this very site's [page templates](https://github.com/odvcencio/kuda/blob/main/site/pages/views.kdm) use `.kdm` directly). Add [Shimu](https://github.com/odvcencio/shimu) when you want web framework utilities around markup:

- `shimu split` compiling single-file reactive `.kdm` (`@query`, `@derive`, `@action`, `@live`, `@optimistic`) into 7 capability-gated artifacts with SMT-proved escape/leak/binding guards.
- File-based routing, chunked SSR, CSRF/OAuth/session middleware, KDB v1 live binary patches with `optimistic.js`, reactive DAG + DeltaDB CMS, and SEO/asset/image pipelines.

See the [canonical `.kdm` reference](https://github.com/odvcencio/kuda/blob/main/docs/KUDA_MARKUP.md) and the [Services cookbook](/docs/cookbook-services) for end-to-end server wiring.
