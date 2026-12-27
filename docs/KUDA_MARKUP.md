# `.kdm` — Kuda Markup Specification (`kdm/`)

**`.kdm` (Kuda Markup)** is Kuda's compiled, zero-Virtual-DOM, zero-XSS-by-construction successor to JSX/TSX (`github.com/odvcencio/kuda/kdm`). It pairs sleek declarative markup, structural control flow, first-class scoped `<style>` blocks, and Plan 9 capability-gated `@island` reactivity with:

- **`0 B` client JS / `0 B` client WASM / `0` `<script>` tags** on pure static pages (`default-src 'none'; script-src 'none'`).
- **Static-Chunk Fusion** (zero VDOM tree allocation, zero static-node hydration) delivering **`4.839 ns/op` (`0 B/op`, `0 allocs/op`)** static fragment SSR.
- **Freestanding `< 2 KiB` `wasm32` `@island` bundles** (`Counter`: **`906 B` raw**, SRI `sha384-...`) emitting exact 24-byte `GSXM` binary DOM patches through Plan 9 `p9.{open,write,clunk}` handles and O(1) lexical arenas.
- **Zero `node_modules`**, zero runtime CSS-in-JS, and compile-time `KD6000`–`KD6008` security, A11y, CSS, capability, DAG, and formal verification gates.

`kdm/` depends solely on the Go standard library, `ir/`, and `emit/wasm32/`.

---

## 1. Canonical `.kdm` Syntax

```kdm
package demo;

import "ui/tokens.kdm";

component Layout(title: str) {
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

component HomePage(title: str, user: str, admin: bool, items: any, status: any, initial: i64) {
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

@island component Counter(initial: i64) uses /dom/counter:rw {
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
| `component Name(props...) [uses ...]` | Pure server-first component; compiles to pre-escaped static byte chunks + dynamic slots |
| `@island component Name(props...) uses /dom/...:rw` | Interactive island; lowers `signal`, `derived`, and inline `fn` handlers to freestanding `wasm32` |
| `<Slot />` / `<Slot name="actions" />` | Default and named content projection (strips routing `slot="..."` attributes cleanly) |
| `<Link href="/..." prefetch="hover\|viewport\|none" transition>` | Same-origin enhanced navigation with prefetch and `data-kd-view-transition` (`prefers-reduced-motion` aware) |
| `<CanvasBoard scene="..." />` | Declarative slot for standalone `scene3d` / Selena GPU surfaces |
| `@if` / `@else if` / `@else` | Structural branching (no JS ternary soup) |
| `@for (item[, i] in items) key={item.id}` | Keyed iteration stamping `data-kd-key` (missing `key` is an error in `@island`, warning in static components) |
| `@match (expr) { Variant(x) => { ... }, _ => { ... } }` | Exhaustive-style variant branching over tagged values |
| `@click={fn}`, `@input={fn}`, `@submit={fn}` | Typed event bindings with optional modifiers — raw `on*` strings are banned |
| `<style>...</style>` | Sanitized and deterministically hash-scoped to `[data-kd-s="<8hex>"]` inside `@layer components` |

---

### 1.2 Render records from a Kuda module

Save this helper in `voices.kd`.

```kuda
pkg voices
struct Strip { level:i64, label:str }
func Strips(x:i64) -> [2]Strip {
    let rows:[2]Strip = [Strip.{level:x,label:"<lead>"},Strip.{level:x+1,label:"pad"}]
    return rows
}
func Sum(rows:[]Strip) -> i64 {
    var total:i64
    for row in rows { total += row.level }
    return total
}
```

Place this component beside the module.

```kdm
package app
import "./voices.kd"

component Preview() {
    <section>
        @for (row in voices.Strips(8)) key={row.level} {
            <p>{row.label}</p><b>{row.level}</b>
        }
        <i>{voices.Sum(voices.Strips(8))}</i>
    </section>
}
```

The server renders two rows and a total of 17. It escapes `<lead>` as
text. Each call runs once, even when you read several fields of its
result. The two separate calls to `Strips` in this example each run.

For server rendering, a list can supply a read-only slice or a fixed
array of matching length. Records and enum payloads can nest inside
lists. A returned slice exposes only its visible elements. Result
values expose `err` and optional values expose `has_val`. Only a success
or a present value carries `val`. A mutable slice or pointer cannot
cross this boundary. See [the interpreter limits](VERIFICATION.md).

Run `kuda web-build --verify -o site preview.kdm` to build the example.
For a single file, `kuda check`, `kuda verify`, `kuda web-build` and
the development server resolve local imports within the entry directory.
The development server watches imported files and reloads when a missing
helper returns. For routes that share helpers across directories, serve
the site directory or use `CompileWithOptions` with a common `RootDir`.
The in-memory `kdm.Compile` API accepts embedded modules. Use
`kdm.CompileEntry` to resolve local imports in a supplied source buffer.
Send a file path to the MCP tools for the same behavior.

Verification covers imported islands. When a page imports modules, its
`source_sha256` includes their relative names and contents in import
order. A page with no imports keeps the SHA-256 of the original bytes.
Use the same entry bytes for compilation and verification. A failed
helper call stops rendering and prevents the verifier from certifying
a transition that depends on that call.

## 2. Compile-Time Safety, Security, A11y & Verification Gates (`KD6000`–`KD6008`)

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
| `KD6007` | Acyclic reactive signal/derived DAG | `derived a = b + 1; derived b = a + 1;` (reports exact cycle `a -> b -> a`) |
| `KD6008` | Component formal verification failure | `@invariant` counterexample trace, `@ensures(old(...))` mismatch, `@eventually` stuck-spinner lasso cycle, or invalid `@fair`/`old(...)` placement |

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

## 4. Mathematically Verifiable Frontend Components (`kdm/verify.go`)

Every `@island component` in `.kdm` can embed declarative safety, postcondition, and temporal liveness specifications directly alongside its reactive state and UI markup — verified exhaustively across all reachable event interleavings and bound cryptographically to its compiled `< 2 KiB` freestanding `.wasm` binary:

```kdm
package shop;

@island component Checkout() uses /dom/checkout:rw {
  signal step: i64 = 0;
  signal items: i64 = 1;
  signal locked: bool = false;
  derived total_cents: i64 = items * 1500;
  derived can_submit: bool = step == 0 && items > 0 && !locked;

  @invariant(step >= 0 && step <= 3)
  @invariant(items >= 0 && items <= 5)
  @invariant(step != 1 || locked)
  @invariant(step != 2 || items > 0)
  @eventually(step == 0 || step == 2 || step == 3)
  @fair(on_ok)
  @fair(on_err)

  @requires(step == 0 && items < 5)
  @ensures(items == old(items) + 1)
  fn add_item() {
    items = items + 1;
  }

  @requires(step == 0 && items > 0)
  @ensures(items == old(items) - 1)
  fn remove_item() {
    items = items - 1;
  }

  fn submit() {
    if (!locked && step == 0 && items > 0) {
      locked = true;
      step = 1;
    }
  }

  fn on_ok() {
    if (step == 1) {
      locked = false;
      step = 2;
    }
  }

  fn on_err() {
    if (step == 1) {
      locked = false;
      step = 3;
    }
  }

  fn retry() {
    if (step == 3) {
      locked = false;
      step = 0;
    }
  }

  fn reset() {
    if (step == 2) {
      locked = false;
      items = 1;
      step = 0;
    }
  }

  <style>
    .checkout { display: grid; gap: 0.75rem; padding: 1rem; }
  </style>
  <div class="checkout">
    <output class="step">{step}</output>
    <span class="items">{items}</span>
    <span class="total">{total_cents}</span>
    <span class="locked">{locked}</span>
    <button type="button" @click={add_item}>Add</button>
    <button type="button" @click={remove_item}>Remove</button>
    <button type="button" @click={submit}>Pay</button>
    <button type="button" @click={reset}>New Cart</button>
  </div>
}
```

### 4.1 Five-Proof Verification Pipeline

1. **Reactive Signal DAG Acyclicity (`KD6007`)**: `AnalyzeReactiveDAG` proves `signal -> derived -> DOM binding` forms a finite acyclic DAG (`DAGValid=true`, `MaxDepth`, `TopoOrder`) — rejecting infinite re-render cycles with the exact cycle path (e.g. `a -> b -> a`).
2. **Exhaustive BFS Safety & Postconditions (`KD6008`)**: Lowers every `@island` component's `signal`s, `derived`s, and `fn` handlers (incl. `if`/`else` and boolean logic) into a `verify.Model` and runs `verify.ExploreModel` (default `MaxStates=50,000`), verifying every `@invariant`, every `@requires -> @ensures` (with `old(signal)` pre-state bindings), and dead-handler absence across all reachable states.
3. **Temporal Liveness & Stuck-Spinner Freedom (`KD6008`)**: Runs `verify.CheckLiveness` (Tarjan SCC with `FairnessWeak` on `@fair` handlers) proving every `@eventually(expr)` holds on all fair infinite executions — or returning the exact lasso cycle (`stem` + `cycle`).
4. **TLA+ & Lean 4 Proof Synthesis**:
   - `EmitComponentTLA`: emits TLC-ready `<Component>.tla` and `<Component>.cfg` via `verify.EmitModelTLA` (`Init`, `Next`, `WF_vars`, `Invariant`, `Liveness`).
   - `EmitComponentLean`: emits standalone Lean 4 `<Component>.lean` (`structure <Component>State`, `def inv`, `def init`, `theorem init_satisfies_inv`, transition `def`s, `theorem <fn>_preserves_inv`, using propositional **`≠`** `\u2260` for `Prop` inequalities), CST-validated live via standalone leaf `github.com/odvcencio/gotreesitter/grammars/lean` (`LeanCSTValid=true`, `0` CST errors / `MISSING` / `unknown_token`; `proof.Verified` fails closed if `LeanCSTValid` is false; note: CST-validated without invoking a host `lean` kernel binary).
5. **Cryptographic `.kdmproof.json` Certificate (`kdmproof/v1`)**: `MarshalProofReceipt` emits deterministic JSON binding `.kdm` source SHA-256, `StatesExplored`, `TransitionsExplored`, `DAGValid`, `InvariantsProven`, `LivenessProven`, `DeadHandlers`, `TLASHA256`, `LeanSHA256`, `LeanCSTValid`, optional `WasmSHA256` & `WasmSRI` (`sha384-...`), and `Verified`.

### 4.2 Verified `Checkout` Results & Caught Bugs

| Case | Result |
|---|---|
| **Verified `Checkout`** (`Cart(0) -> Paying(1) -> Done(2) \| Failed(3)`, `items in [0..5]`, `locked: bool`) | `Verified=true`, `DAGValid=true` (`max_depth=1`), `Exhausted=true`, **`states=21`, `edges=35`**, `4/4` `@invariant`s, `2/2` `@ensures(old(...))`, `1/1` `@eventually` (`@fair(on_ok)`, `@fair(on_err)`), `0` dead handlers, `tla_sha=6ded298f8a10...`, `LeanSHA256=c6734cccacc6d76c...`, `LeanCSTValid=true` (emits `≠`) |
| **Freestanding `Checkout.wasm` (live Node parity)** | **`1,277 B` raw** (`< 2 KiB`), `opens=8, clunks=8, arena_ok=true`, matches formal model across `add_item`/`submit`/double-submit block/`on_err`/`retry`/resubmit/`on_ok`/`reset` (`Counter.wasm` stays **`906 B`**, static pages stay **`0 B`**) |
| **Bug: Empty-cart checkout** (missing `items > 0` guard) | `KD6008`: `trace=[init remove_item submit on_ok]`, `state=map[items:0 locked:0 step:2]`, violates `invariant(step != 2 \|\| items > 0)` |
| **Bug: Stuck-spinner livelock** | `KD6008`: Tarjan SCC lasso `stem=[init submit poll poll]`, `cycle=[poll]` |
| **Bug: Dead-end stuck spinner** | `KD6008`: `stem=[init submit]`, `cycle=[stutter(step=1)]` |
| **Bug: Cyclic `derived` graph** | `KD6007`: `cyclic reactive dependency detected in Cyclic: a -> b -> a` |
| **Bug: `@ensures(count == old(count) + 1)`** | `KD6008`: `steps=[init inc]`, `pre=count=0 post=count=2` |

---

## 5. Multi-Route Sites, `@action` Forms & Real-Browser Hydration (`kdm/routes.go`, `emit/js/kdm_hydrate.go`)

### 5.1 Zero-Config File-Based Routing (`kdm/routes.go`)

`kdm.LoadRoutesDir(dir)` turns a directory of `.kdm` files into a full-stack site (see `examples/fullstack_kdm/`) with zero bundler config and zero `node_modules`:

| File | Route | Behavior |
|---|---|---|
| `layout.kdm` | Wraps child routes | Projects route content via `<Slot />`, preserving `data-kd-persist` islands |
| `index.kdm` | `/` | Pure static routes emit **`0 B` client JS/WASM** and `script-src 'none'` |
| `about.kdm` | `/about` | Static page with instant hover/viewport prefetch |
| `products/[id].kdm` | `/products/:id` | Injects URL param into `Props["id"]` (auto-escaped against XSS) |
| `404.kdm` | Unmatched paths | Custom `HTTP 404` page |

Exported API: `LoadRoutesDir(dir)`, `(*RouteTree).Match(urlPath)`, `(*RouteTree).VerifyAll(opts...)` (runs formal verification across every route island), and `(*RouteTree).RenderRoute(w, urlPath, opts)`.

### 5.2 Progressive `@action` & `<Form>` with Built-In CSRF

Top-level `@action fn create_order(item: str) uses /fs/orders:wo { ... }` declarations pass `KD6006` Plan 9 capability checks (including `fs::*` mode checking) and `FormatKDM`. `<Form action={create_order} method="post">` renders standard zero-JS-required HTML:

```html
<form method="post" action="/_kuda/action/create_order" data-kd-action="create_order">
  <input type="hidden" name="_kd_csrf" value="...">
</form>
```

### 5.3 Real-Browser `.kdm` Island Hydrator (`emit/js/kdm_hydrate.go`)

`@island` root elements emit `data-kd-island="<Name>" data-kd-wasm="/assets/<Name>.wasm"` alongside declarative `data-kd-on-{click,input,submit}="<handler>"` attributes (zero inline `onclick=`). `emit/js.EmitKDMHydrator()` emits a CSP Level 3 ES module (`kdm_hydrate.min.js`: **`1,391 B` raw / `897 B` gzip**, **`attest.AuditJS` `0` findings**, zero `innerHTML`, zero `eval`, `WeakSet` idempotency, prototype-pollution immune) that:

1. Same-origin validates `data-kd-wasm` and scopes `createBridge` strictly to `/dom/<name>:rw`.
2. Instantiates freestanding `.wasm` via `WebAssembly.instantiateStreaming` (`arrayBuffer` fallback) and invokes `exports.init(...)`.
3. Attaches real `addEventListener` bindings calling `exports[handler]()` directly (`preventDefault` on `submit`); each call writes a 24-byte `GSXM` frame updating live DOM `textContent` directly (live Node `Checkout.wasm` click chain `add_item -> submit -> on_ok`: `items=2`, `total=3000`, `step=0->1->2`, `locked=true->false`, `innerHTMLCalls=0`, `activeHandles=0`).

Verified in `kdm/routes_test.go` (`routes=4 actions=1 assets=1 checkout_states=21 checkout_wasm=1277 B`, `KD6006` missing-cap rejected) and `emit/js/kdm_hydrate_test.go` (`10/10` `-race` PASS `1.777s`).

---

## 6. Live Server (`kuda dev` / `kuda serve`, `devserver/`)

`devserver/` (`New`, `Handler`, `ListenAndServe`, `Addr`, `Snapshot`, `Rebuild`, zero external dependencies) serves `.kdm` entries or `kuda.toml` web projects directly with pure-Go polling hot reload (zero OS watcher dependencies, zero goroutine leaks under `-race`):

```sh
kuda dev examples/verified_checkout.kdm --addr 127.0.0.1:8080    # Live SSE hot reload + fail-closed dev overlay
kuda serve examples/verified_checkout.kdm --addr 127.0.0.1:8080  # Production server (fails closed on broken proofs)
```

| Endpoint | Behavior |
|---|---|
| `GET /` | SSR HTML with **per-request 128-bit cryptographic Nonce CSP Level 3**, `nosniff`, `Referrer-Policy`, `COOP: same-origin`, `COEP: require-corp`, `Permissions-Policy`, `<script integrity="sha384-..." nonce="...">`, and `X-Kuda-Verify` |
| `GET /assets/<Island>.wasm`, `scoped.css`, `bridge.js`, `nav.js` | `ETag` (`304 Not Modified`), `X-Kuda-SRI: sha384-...`, `CORP: same-origin`; returns **`409 Conflict`** on failed verification (never serves unverified `.wasm`) |
| `GET /_kuda/proof.json` | Live `[]kdm.ProofReceipt` array (`verified`, `states_explored`, hashes, `wasm_sri`) |
| `GET /_kuda/events` (`DevMode=true` only; `404` in prod) | SSE stream pushing `event: reload` and `event: diag` on file changes |
| `GET /webmcp.json` | Auto-generated `webmcp/1.0` manifest of verified routes, islands, `uses`, actions, and `sha384-` SRI digests |

In dev mode, saving a `.kdm` file with a broken `@invariant` or `KD6001`–`KD6008` diagnostic serves an auto-escaped zero-XSS diagnostic overlay (`HTTP 500`, `X-Kuda-Verify: failed`) displaying the exact counterexample trace and broadcasts `event: diag`. Verified in `devserver/server_test.go`: **`3/3` `-race` PASS (`1.244s`)**.

---

## 7. CLI, Go API & Ecosystem Integration

```sh
kuda verify <file.kdm>              # Run DAG + BFS safety + Tarjan-SCC liveness + TLA+/Lean 4 proof check
kuda web-build <file.kdm> --verify  # Compile .kdm bundle and seal .kdmproof.json bound to .wasm SRI
```

```go
file, diags := kdm.Parse(filename, src)
diags = append(diags, kdm.Check(file)...)
prog, diags, err := kdm.Compile(filename, src)
bundle, err := kdm.CompileBundle(prog, opts...) // IslandArtifact{Wasm, SRI, Uses, Bindings, Events, PatchPath, Receipt, Module}
report := kdm.VerifyProgram(prog, src, kdm.VerifyOptions{MaxStates: 50000})
tla, err := kdm.EmitComponentTLA(comp)
leanSrc, err := kdm.EmitComponentLean(comp)
ok, reason := kdm.ValidateLeanCST(leanSrc)
receiptJSON, err := kdm.MarshalProofReceipt(report.Components[0].Receipt)
res, err := kdm.RenderPage(w, prog, "HomePage", props, pageOpts)
formatted, err := kdm.FormatKDM(src)
```

Additional exported helpers: `kdm.AnalyzeReactiveDAG`, `kdm.VerifyFile`, `kdm.VerifyComponent`, `kdm.HasErrors`, `kdm.RenderDiagnostics`, `kdm.SanitizeAndScopeCSS`, `kdm.SafeURL`, `kdm.RenderSSR`, `kdm.IsComponentTag`, `kdm.FormatExpr`, and value constructors (`NullVal`, `BoolVal`, `IntVal`, `FloatVal`, `StrVal`, `ListVal`, `StructVal`, `VariantVal`, `Props`).

Editor, LSP (`kuda lsp` live `KD6007`/`KD6008` squiggles & proof hover), MCP (`kuda_kdm_check`, `kuda_kdm_build`, `kuda_kdm_verify`, `kuda_fmt`, prompt `build-kdm-page`), and `diag_catalog.go` (`48/48` incl. `KD6000`–`KD6008`) integration is documented in [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md). Standalone showcase `examples/app.kdm` compiles with `diags=0`, `client_js=0 B`, and **`Counter.wasm` = `866 B`** (alongside `examples/primitives_showcase.kd`). See [`WEB_AND_GFX3D.md`](WEB_AND_GFX3D.md) for the hardened `std/web` and `emit/js` browser runtime underneath `.kdm`.
