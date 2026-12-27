package kdm_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

func TestMultiRouteSiteActionsCSRFHydrationAndVerifyAll(t *testing.T) {
	siteDir := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(siteDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	mustWrite("layout.kdm", `package site

pub component Layout() {
  <style>
    .shell { max-width: 960px; margin: 0 auto; }
  </style>
  <div class="shell">
    <nav data-kd-persist="nav" aria-label="Main">
      <Link href="/" prefetch="hover" transition>Home</Link>
      <Link href="/checkout" prefetch="hover" transition>Checkout</Link>
    </nav>
    <main>
      <Slot />
    </main>
  </div>
}
`)

	mustWrite("index.kdm", `package site

pub @action func create_order(sku: str, qty: i64) uses /fs/orders:rw {
  fs.write_file("/fs/orders/latest", sku)
}

pub component Home() {
  <section>
    <h1>Welcome</h1>
    <Form action={create_order} method="post">
      <label for="sku">SKU</label>
      <input id="sku" name="sku" type="text" />
      <button type="submit">Order</button>
    </Form>
  </section>
}
`)

	mustWrite("about.kdm", `package site

pub component About() {
  <article>
    <h1>About Kuda</h1>
  </article>
}
`)

	mustWrite("checkout.kdm", verifiedCheckoutKDM)

	mustWrite("products/[id].kdm", `package site

pub component Product(id: str) {
  <article class="product">
    <h1>Product {id}</h1>
  </article>
}
`)

	mustWrite("404.kdm", `package site

pub component NotFound() {
  <section>
    <h1>Not Found</h1>
  </section>
}
`)

	tree, err := kdm.LoadRoutesDir(siteDir)
	if err != nil {
		t.Fatalf("LoadRoutesDir failed: %v", err)
	}
	if len(tree.Routes) != 4 {
		t.Fatalf("expected 4 routes (index, about, checkout, products/[id]), got %d", len(tree.Routes))
	}
	if _, ok := tree.Actions["create_order"]; !ok {
		t.Fatalf("expected discovered @action create_order, got %+v", tree.Actions)
	}
	if len(tree.Assets["/assets/Checkout.wasm"]) != 1299 {
		t.Fatalf("expected Checkout.wasm 1299 B, got %d B", len(tree.Assets["/assets/Checkout.wasm"]))
	}

	// Verify route matching across static, dynamic, and 404.
	if m, ok := tree.Match("/"); !ok || m.Status != 200 || m.Layout == nil {
		t.Fatalf("Match(/) unexpected: ok=%v match=%+v", ok, m)
	}
	if m, ok := tree.Match("/about"); !ok || m.Status != 200 {
		t.Fatalf("Match(/about) unexpected: ok=%v match=%+v", ok, m)
	}
	if m, ok := tree.Match("/products/sku-42"); !ok || m.Status != 200 || m.Params["id"] != "sku-42" {
		t.Fatalf("Match(/products/sku-42) unexpected: ok=%v match=%+v", ok, m)
	}
	if m, ok := tree.Match("/does-not-exist"); ok || m == nil || m.Status != 404 {
		t.Fatalf("Match(/does-not-exist) unexpected: ok=%v match=%+v", ok, m)
	}

	// Render static index route with CSRF token: zero JS/WASM, layout slot, <Form>, data-kd-persist.
	var homeBuf bytes.Buffer
	homeRes, err := tree.RenderRoute(&homeBuf, "/", kdm.PageOptions{
		Title:     "Home",
		CSRFToken: "tok-abc-123",
	})
	if err != nil {
		t.Fatalf("RenderRoute(/) failed: %v", err)
	}
	homeHTML := homeBuf.String()
	for _, want := range []string{
		`data-kd-persist="nav"`,
		`<form method="post" action="/_kuda/action/create_order" data-kd-action="create_order"><input type="hidden" name="_kd_csrf" value="tok-abc-123">`,
		`<h1>Welcome</h1>`,
		`data-kd-prefetch="hover" data-kd-view-transition`,
	} {
		if !strings.Contains(homeHTML, want) {
			t.Errorf("home HTML missing %q:\n%s", want, homeHTML)
		}
	}
	if homeRes.ClientJSBytes != 0 || homeRes.ClientWasmBytes != 0 || homeRes.HasIslands {
		t.Fatalf("static home route must emit 0 client bytes, got %+v", homeRes)
	}
	if strings.Contains(strings.ToLower(homeHTML), "<script") || !strings.Contains(homeRes.CSPHeader, "script-src 'none'") {
		t.Fatalf("static home route leaked script or weak CSP: csp=%s html=%s", homeRes.CSPHeader, homeHTML)
	}

	// Render dynamic route with XSS probe in URL param.
	var prodBuf bytes.Buffer
	if _, err := tree.RenderRoute(&prodBuf, "/products/<script>x", kdm.PageOptions{Title: "Prod"}); err != nil {
		t.Fatalf("RenderRoute(product) failed: %v", err)
	}
	if !strings.Contains(prodBuf.String(), `<h1>Product &lt;script&gt;x</h1>`) {
		t.Fatalf("dynamic route failed to escape param: %s", prodBuf.String())
	}

	// Render interactive @island route wrapped in static layout.kdm: hydration attrs + CSP nonce script.
	var chkBuf bytes.Buffer
	chkRes, err := tree.RenderRoute(&chkBuf, "/checkout", kdm.PageOptions{
		Title:       "Checkout",
		ClientJSURL: "/assets/kdm_hydrate.mjs",
	})
	if err != nil {
		t.Fatalf("RenderRoute(/checkout) failed: %v", err)
	}
	chkHTML := chkBuf.String()
	for _, want := range []string{
		`data-kd-persist="nav"`,
		`data-kd-island="Checkout"`,
		`data-kd-wasm="/assets/Checkout.wasm"`,
		`data-kd-on-click="add_item"`,
		`data-kd-on-click="submit"`,
		`<script type="module" nonce="` + chkRes.ScriptNonce + `" src="/assets/kdm_hydrate.mjs"`,
	} {
		if !strings.Contains(chkHTML, want) {
			t.Errorf("checkout HTML missing %q:\n%s", want, chkHTML)
		}
	}
	if strings.Contains(strings.ToLower(chkHTML), "onclick=") {
		t.Fatalf("inline onclick= must never be emitted: %s", chkHTML)
	}
	if !chkRes.HasIslands || chkRes.ClientWasmBytes != 1299 {
		t.Fatalf("unexpected checkout PageResult: %+v", chkRes)
	}

	// Render 404 route.
	var nfBuf bytes.Buffer
	if _, err := tree.RenderRoute(&nfBuf, "/nope", kdm.PageOptions{Title: "404"}); err != nil {
		t.Fatalf("RenderRoute(/nope) failed: %v", err)
	}
	if !strings.Contains(nfBuf.String(), "<h1>Not Found</h1>") {
		t.Fatalf("404 HTML missing content: %s", nfBuf.String())
	}

	// VerifyAll proves every @island across the entire site.
	siteRep := tree.VerifyAll()
	if !siteRep.Verified {
		t.Fatalf("VerifyAll failed: %s", kdm.RenderDiagnostics(siteRep.Diagnostics))
	}
	rcpt, ok := siteRep.Receipts["checkout.kdm:Checkout"]
	if !ok || !rcpt.Verified || !rcpt.LeanCSTValid || rcpt.StatesExplored != 21 || rcpt.WasmSHA256 == "" {
		t.Fatalf("unexpected Checkout site receipt: ok=%v rcpt=%+v", ok, rcpt)
	}

	// FormatKDM round-trips @action and <Form> idempotently.
	actionSrc := `package site
pub @action func create_order(sku: str) uses /fs/orders:rw {
  fs.write_file("/fs/orders/latest", sku)
}
pub component Home() {
  <Form action={create_order} method="post">
    <button type="submit">Order</button>
  </Form>
}
`
	f1, err := kdm.FormatKDM([]byte(actionSrc))
	if err != nil {
		t.Fatalf("FormatKDM action pass 1: %v", err)
	}
	f2, err := kdm.FormatKDM(f1)
	if err != nil {
		t.Fatalf("FormatKDM action pass 2: %v", err)
	}
	if !bytes.Equal(f1, f2) || !strings.Contains(string(f1), "pub @action func create_order(sku: str) uses /fs/orders:rw") {
		t.Fatalf("FormatKDM action mismatch:\n%s\nvs\n%s", f1, f2)
	}
	if strings.Contains(string(f1), ";") {
		t.Fatalf("FormatKDM emitted unexpected trailing semicolon:\n%s", f1)
	}

	t.Logf("Site verified: routes=%d actions=%d assets=%v checkout_states=%d checkout_wasm=%d B",
		len(tree.Routes), len(tree.Actions), len(tree.Assets), rcpt.StatesExplored, len(tree.Assets["/assets/Checkout.wasm"]))
}

func TestActionMissingCapabilityRejected_KD6006(t *testing.T) {
	src := `package site
pub @action func bad_order(sku: str) {
  fs.write_file("/fs/orders/latest", sku)
}
pub component Home() {
  <Form action={bad_order} method="post">
    <button type="submit">Order</button>
  </Form>
}
`
	prog, diags, err := kdm.Compile("bad_action.kdm", []byte(src))
	if err == nil || prog != nil {
		t.Fatalf("expected Compile to reject @action missing /fs:wo capability")
	}
	if !hasDiagCode(diags, "KD6006") {
		t.Fatalf("expected KD6006, got:\n%s", kdm.RenderDiagnostics(diags))
	}
}
