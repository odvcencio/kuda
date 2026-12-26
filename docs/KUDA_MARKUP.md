# `.kdm` — Kuda Markup Specification (`kdm/`)

**`.kdm` (Kuda Markup)** is Kuda's compiled, zero-Virtual-DOM, zero-XSS-by-construction successor to JSX/TSX (`github.com/odvcencio/kuda/kdm`). It pairs sleek declarative markup, structural control flow, first-class scoped `<style>` blocks, and Plan 9 capability-gated `@island` reactivity with:

- **`0 B` client JS / `0 B` client WASM / `0` `<script>` tags** on pure static pages (`default-src 'none'; script-src 'none'`).
- **Static-Chunk Fusion** (zero VDOM tree allocation, zero static-node hydration) delivering **`4.839 ns/op` (`0 B/op`, `0 allocs/op`)** static fragment SSR.
- **Freestanding `< 2 KiB` `wasm32` `@island` bundles** (`Counter`: **`906 B` raw**, SRI `sha384-...`) emitting exact 24-byte `GSXM` binary DOM patches through Plan 9 `p9.{open,write,clunk}` handles and O(1) lexical arenas.
- **Zero `node_modules`**, zero runtime CSS-in-JS, and compile-time `KD6000`–`KD6006` security, A11y, CSS, and capability gates.

`kdm/` depends solely on the Go standard library, `ir/`, and `emit/wasm32/`.

---

## 1. Canonical `.kdm` Syntax

```kdm
package demo;

import "ui/tokens.kdm";

pub component Layout(title: str) {
  <style>
    .shell { max-width: 960px; margin: 0 auto; padding: 1.5rem; }
    .nav { display: flex; gap: 1rem; }
  </style>
  <main class="shell">
    <header class="nav">
      <h1>{title}</h1>
      <nav aria-label="Primary">
        <Link href="/about" prefetch="hover" transition>About</Link>
        <Link href="/docs" prefetch="viewport">Docs</Link>
      </nav>
      <div class="actions"><Slot name="actions" /></div>
    </header>
    <section class="content"><Slot /></section>
  </main>
}

pub component HomePage(title: str, user: str, admin: bool, items: any, status: any, initial: i64) {
  <Layout title={title}>
    <span slot="actions" class="badge">Live</span>
    <CanvasBoard scene="hero" width="640" height="360" />
    <img src="/assets/logo.png" alt="Kuda mark" />
    @if (admin) {
      <p class="role">Admin: {user}</p>
    } @else if (user != "") {
      <p class="role">Member: {user}</p>
    } @else {
      <p class="role">Guest</p>
    }
    @match (status) {
      Ready(msg) => { <p class="status-ok">{msg}</p> },
      Loading => { <p class="status-wait">Loading...</p> },
      _ => { <p class="status-other">Unknown</p> }
    }
    <ul class="list">
      @for (item in items) key={item.id} {
        <li class="row">{item.name}</li>
      }
    </ul>
    <Counter initial={initial} />
  </Layout>
}

@island pub component Counter(initial: i64) uses /dom/counter:rw {
  signal count: i64 = initial;
  derived doubled: i64 = count * 2;

  fn increment() { count = count + 1; }
  fn decrement() { count = count - 1; }
  fn reset() { count = 0; }

  <style>
    .counter { display: inline-flex; gap: 0.75rem; align-items: center; }
    .val { font-weight: 700; }
  </style>
  <div class="counter">
    <output class="val">{count}</output>
    <span class="dbl">Double: {doubled}</span>
    <button type="button" @click={decrement}>-</button>
    <button type="button" @click={increment}>+</button>
    <button type="button" @click={reset}>Reset</button>
  </div>
}
```

### 1.1 Built-in Elements & Directives

| Construct | Behavior |
|---|---|
| `pub component Name(props...) [uses ...]` | Pure server-first component; compiles to pre-escaped static byte chunks + dynamic slots |
| `@island pub component Name(props...) uses /dom/...:rw` | Interactive island; lowers `signal`, `derived`, and inline `fn` handlers to freestanding `wasm32` |
| `<Slot />` / `<Slot name="actions" />` | Default and named content projection (strips routing `slot="..."` attributes cleanly) |
| `<Link href="/..." prefetch="hover\|viewport\|none" transition>` | Same-origin enhanced navigation with prefetch and `data-kd-view-transition` (`prefers-reduced-motion` aware) |
| `<CanvasBoard scene="..." />` | Declarative slot for standalone `scene3d` / Selena GPU surfaces |
| `@if` / `@else if` / `@else` | Structural branching (no JS ternary soup) |
| `@for (item[, i] in items) key={item.id}` | Keyed iteration stamping `data-kd-key` (missing `key` is an error in `@island`, warning in static components) |
| `@match (expr) { Variant(x) => { ... }, _ => { ... } }` | Exhaustive-style variant branching over tagged values |
| `@click={fn}`, `@input={fn}`, `@submit={fn}` | Typed event bindings with optional modifiers — raw `on*` strings are banned |
| `<style>...</style>` | Sanitized and deterministically hash-scoped to `[data-kd-s="<8hex>"]` inside `@layer components` |

---

## 2. Compile-Time Safety, Security & A11y Gates (`KD6000`–`KD6006`)

`kdm.Check(file)` enforces structural browser safety before any HTML or WASM is emitted:

| Code | Rule | Blocked Examples |
|---|---|---|
| `KD6000` | Syntax / duplicate declaration | Malformed tags, duplicate component or signal names |
| `KD6001` | No raw HTML event attributes | `onclick="..."`, `onerror="..."` (use typed `@click={handler}`) |
| `KD6002` | No dangerous raw tags | `<script>`, `<object>`, `<embed>`, `<applet>`, `<base>`, `<iframe srcdoc=...>`, `<meta http-equiv="refresh">` |
| `KD6003` | Static & dynamic `SafeURL` enforcement | `javascript:`, `vbscript:`, `data:text/html`, tab/entity obfuscation (fails closed at SSR too) |
| `KD6004` | Compile-time A11y | `<img>` missing `alt`, `<button>` missing text/`aria-label`, `@for` missing `key={...}` |
| `KD6005` | Strict CSS sanitizer | `javascript:`, `\6a` hex escapes, `expression(`, `@import`, `behavior:`, `</style` breakouts, unbalanced `{}` |
| `KD6006` | Plan 9 capability & `@island` checks | Interactive handlers touching `/dom` or `/nav` without matching `uses` rows |

Verified by `TestSecurityAndA11yDiagnostics`: **20/20 security and A11y checks PASS** (`KD6001` x2, `KD6002` x3, `KD6003` x4 + dynamic SSR fail-closed, `KD6004` x3, `KD6005` x5, `KD6006` x3).

---

## 3. Zero-VDOM Compilation, SSR & Binary Patch Execution

- **Static-Chunk Fusion (`kdm/compile.go`)**: Splits each component into pre-escaped static byte slices (`ComponentPlan.Chunks [][]byte`) and indexed dynamic slots (`ComponentPlan.Slots []Slot`). Child-index binding paths match `emit/js/cap_bridge.go`'s `walkPath` exactly (sole-child bindings attach directly to the element path; mixed siblings wrap in `<span data-kd-b="N">`).
- **Pure Static Pages**: `RenderPage` emits `html=757 B`, **`client_js=0 B`**, **`client_wasm=0 B`**, **`0` `<script>` tags**, and `Content-Security-Policy: default-src 'none'; script-src 'none'; style-src 'nonce-...'; ...`.
- **Interactive `@island` Compilation (`kdm/client.go`)**: Lowers signals (mutable `i64` globals), `derived` expressions, and handlers to an `ir.Module` -> `emit/wasm32` freestanding `.wasm` emitting exact 24-byte `GSXM` (`0x4d585347`, v1, opcode `3`) `PatchSetText` frames via least-privilege `p9.{open(mode=1),write,clunk}`, lexical `ArenaBlock`, `defer clunk`, and disjoint `write_lp_i64` (handles negative values and `INT64_MIN`).
- **Verified `Counter` `@island`**: **`906 B` raw `.wasm`** (`patchPath=/dom/counter/patches`, `bindings=[Path:"0" (count), Path:"1/1" (doubled)]`, SRI `sha384-...`). Live Node 1,008-event stress run (`init(10)`, `increment` x2, `decrement`, `reset`, `init(-42)`, `decrement`, plus 1,000-event loop): **`patch_writes=1008, open_count=1008, clunk_count=1008, arena_sp_restored=true, last_frame_bytes=93`**.
- **Canonical Formatter (`kdm.FormatKDM`)**: Deterministic, idempotent (`pass1 == pass2`), zero-config formatter.

### 3.1 Benchmarks (`go test -bench=. -benchmem ./kdm`)

| Benchmark | Latency | Memory | Allocs |
|---|---:|---:|---:|
| `BenchmarkSSRStaticFragment-4` | **`4.839 ns/op`** | **`0 B/op`** | **`0 allocs/op`** |
| `BenchmarkSSRStaticPage-4` | **`252.8 ns/op`** | `656 B/op` | `11 allocs/op` |
| `BenchmarkSSRDynamicLayout-4` | `3,111 ns/op` | `13,072 B/op` | `35 allocs/op` |
| `BenchmarkCompileStaticKDM-4` | `11,238 ns/op` | `10,688 B/op` | `100 allocs/op` |
| `BenchmarkCompileIslandWasm-4` | `30,408 ns/op` | `56,613 B/op` | `595 allocs/op` |

---

## 4. Go API & Ecosystem Integration

```go
file, diags := kdm.Parse(filename, src)
diags = append(diags, kdm.Check(file)...)
prog, diags, err := kdm.Compile(filename, src)
bundle, err := kdm.CompileBundle(prog, opts...) // IslandArtifact{Wasm, SRI, Uses, Bindings, Events, PatchPath, Receipt, Module}
res, err := kdm.RenderPage(w, prog, "HomePage", props, pageOpts)
formatted, err := kdm.FormatKDM(src)
```

Additional exported helpers: `kdm.HasErrors`, `kdm.RenderDiagnostics`, `kdm.SanitizeAndScopeCSS`, `kdm.SafeURL`, `kdm.RenderSSR`, `kdm.IsComponentTag`, `kdm.FormatExpr`, and value constructors (`NullVal`, `BoolVal`, `IntVal`, `FloatVal`, `StrVal`, `ListVal`, `StructVal`, `VariantVal`, `Props`).

Editor, LSP (`6/6` `-race`), MCP (`kuda_kdm_check`, `kuda_kdm_build`, `kuda_fmt`, prompt `build-kdm-page`), and `diag_catalog.go` (`46/46` incl. `KD6000`–`KD6006`) integration is live and documented in [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md). Standalone showcase `examples/app.kdm` compiles with `diags=0`, `client_js=0 B`, and **`Counter.wasm` = `866 B`** (alongside `examples/primitives_showcase.kd`). See [`WEB_AND_GFX3D.md`](WEB_AND_GFX3D.md) for the hardened `std/web` and `emit/js` browser runtime underneath `.kdm`.
