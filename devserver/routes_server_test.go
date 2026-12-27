package devserver_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/devserver"
	"github.com/odvcencio/kuda/kdm"
)

func TestDevServerMultiRouteCSRFAndRealBrowserBoot(t *testing.T) {
	siteDir := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(siteDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("layout.kdm", `package site;

pub component Layout() {
  <style>
    .shell { font-family: system-ui; color: #111827; background: #ffffff; }
  </style>
  <div class="shell">
    <nav>
      <Link href="/" prefetch="hover" transition>Home</Link>
      <Link href="/checkout" prefetch="hover" transition>Checkout</Link>
    </nav>
    <main><Slot /></main>
  </div>
}
`)
	mustWrite("index.kdm", `package site;

pub @action func create_order(email: str) uses /fs/orders:wo {
  let _e: str = email
}

pub component Home() {
  <section>
    <h1>Welcome</h1>
    <Form action={create_order} method="post">
      <label for="email">Email</label>
      <input id="email" name="email" type="email" />
      <button type="submit">Order</button>
    </Form>
  </section>
}
`)
	checkoutSrc, err := os.ReadFile(checkoutPath())
	if err != nil {
		t.Fatal(err)
	}
	mustWrite("checkout.kdm", string(checkoutSrc))
	mustWrite("products/[id].kdm", `package site;

pub component Product(id: str) {
  <article><h1>Product {id}</h1></article>
}
`)
	mustWrite("404.kdm", `package site;

pub component NotFound() {
  <section><h1>Missing Page</h1><Link href="/">Back</Link></section>
}
`)

	var handledEmail string
	srv, err := devserver.New(devserver.Options{
		EntryPath: siteDir,
		DevMode:   true,
		Verify:    true,
		ActionHandlers: map[string]devserver.ActionHandler{
			"create_order": func(_ context.Context, form url.Values) (int, string, error) {
				handledEmail = form.Get("email")
				return http.StatusOK, `{"status":"ordered","email":"` + handledEmail + `"}`, nil
			},
		},
	})
	if err != nil {
		t.Fatalf("devserver.New(site): %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Static GET / -> 200 OK, ZERO <script> tags, script-src 'none', _kd_sid cookie + hidden _kd_csrf input.
	rootResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	rootBody, _ := io.ReadAll(rootResp.Body)
	rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status=%d body=%s", rootResp.StatusCode, rootBody)
	}
	rootHTML := string(rootBody)
	if strings.Contains(rootHTML, "<script") {
		t.Fatalf("expected 0 <script> tags on static route /:\n%s", rootHTML)
	}
	if !strings.Contains(rootResp.Header.Get("Content-Security-Policy"), "script-src 'none'") {
		t.Fatalf("expected script-src 'none' on static route /: %s", rootResp.Header.Get("Content-Security-Policy"))
	}
	var sidCookie *http.Cookie
	for _, c := range rootResp.Cookies() {
		if c.Name == "_kd_sid" {
			sidCookie = c
		}
	}
	if sidCookie == nil || !sidCookie.HttpOnly || sidCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("expected HttpOnly SameSite=Lax _kd_sid cookie, got %+v", sidCookie)
	}
	csrfRe := regexp.MustCompile(`name="_kd_csrf" value="([^"]+)"`)
	m := csrfRe.FindStringSubmatch(rootHTML)
	if m == nil {
		t.Fatalf("missing hidden _kd_csrf input on /:\n%s", rootHTML)
	}
	csrfToken := m[1]

	// 2. POST /_kuda/action/create_order without CSRF -> 403 Forbidden; unknown action -> 404.
	noCSRFResp, err := http.PostForm(ts.URL+"/_kuda/action/create_order", url.Values{"email": {"a@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	noCSRFResp.Body.Close()
	if noCSRFResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", noCSRFResp.StatusCode)
	}
	unkResp, err := http.PostForm(ts.URL+"/_kuda/action/does_not_exist", url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	unkResp.Body.Close()
	if unkResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown action, got %d", unkResp.StatusCode)
	}

	// Valid CSRF POST with _kd_sid cookie -> 200 OK invoking custom ActionHandler.
	formData := url.Values{"_kd_csrf": {csrfToken}, "email": {"buyer@example.com"}}
	okReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/_kuda/action/create_order", strings.NewReader(formData.Encode()))
	okReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	okReq.AddCookie(sidCookie)
	okResp, err := http.DefaultClient.Do(okReq)
	if err != nil {
		t.Fatal(err)
	}
	okBody, _ := io.ReadAll(okResp.Body)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || handledEmail != "buyer@example.com" || !strings.Contains(string(okBody), "ordered") {
		t.Fatalf("valid CSRF action failed: status=%d email=%q body=%s", okResp.StatusCode, handledEmail, okBody)
	}

	// 3. @island GET /checkout -> strict Nonce CSP L3 + 'strict-dynamic' + boot.js + SRI + assets.
	coResp, err := http.Get(ts.URL + "/checkout")
	if err != nil {
		t.Fatal(err)
	}
	coBody, _ := io.ReadAll(coResp.Body)
	coResp.Body.Close()
	if coResp.StatusCode != http.StatusOK || coResp.Header.Get("X-Kuda-Verify") != "verified" {
		t.Fatalf("GET /checkout failed: status=%d verify=%q", coResp.StatusCode, coResp.Header.Get("X-Kuda-Verify"))
	}
	coCSP := coResp.Header.Get("Content-Security-Policy")
	if !strings.Contains(coCSP, "'strict-dynamic'") || !strings.Contains(coCSP, "'wasm-unsafe-eval'") {
		t.Fatalf("checkout CSP missing strict-dynamic/wasm-unsafe-eval: %s", coCSP)
	}
	coHTML := string(coBody)
	for _, want := range []string{`src="/assets/boot.js"`, `integrity="sha384-`, `data-kd-island="Checkout"`, `data-kd-wasm="/assets/Checkout.wasm"`} {
		if !strings.Contains(coHTML, want) {
			t.Fatalf("checkout HTML missing %q:\n%s", want, coHTML)
		}
	}

	for _, tc := range []struct {
		path      string
		wantSize  int
		wantSub   string
		wantCType string
	}{
		{"/assets/boot.js", 0, "hydrateKDM", "text/javascript; charset=utf-8"},
		{"/assets/hydrate.js", 0, "hydrateKDM", "text/javascript; charset=utf-8"},
		{"/assets/bridge.js", 0, "createCapBridge", "text/javascript; charset=utf-8"},
		{"/assets/Checkout.wasm", 1299, "", "application/wasm"},
	} {
		ar, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		ab, _ := io.ReadAll(ar.Body)
		ar.Body.Close()
		if ar.StatusCode != http.StatusOK || ar.Header.Get("Content-Type") != tc.wantCType || ar.Header.Get("X-Kuda-SRI") != sha384SRI(ab) {
			t.Fatalf("asset %s failed: status=%d ctype=%q sri=%q", tc.path, ar.StatusCode, ar.Header.Get("Content-Type"), ar.Header.Get("X-Kuda-SRI"))
		}
		if tc.wantSize > 0 && len(ab) != tc.wantSize {
			t.Fatalf("asset %s size=%d, want %d", tc.path, len(ab), tc.wantSize)
		}
		if tc.wantSub != "" && !strings.Contains(string(ab), tc.wantSub) {
			t.Fatalf("asset %s missing %q", tc.path, tc.wantSub)
		}
	}

	// 4. Dynamic route /products/sku-99 + custom 404.kdm.
	pr, err := http.Get(ts.URL + "/products/sku-99")
	if err != nil {
		t.Fatal(err)
	}
	pb, _ := io.ReadAll(pr.Body)
	pr.Body.Close()
	if pr.StatusCode != http.StatusOK || !strings.Contains(string(pb), "sku-99") {
		t.Fatalf("GET /products/sku-99 failed: status=%d body=%s", pr.StatusCode, pb)
	}

	nr, err := http.Get(ts.URL + "/does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	nb, _ := io.ReadAll(nr.Body)
	nr.Body.Close()
	if nr.StatusCode != http.StatusNotFound || !strings.Contains(string(nb), "Missing Page") {
		t.Fatalf("GET /does-not-exist failed: status=%d body=%s", nr.StatusCode, nb)
	}

	// 5. /_kuda/proof.json & /webmcp.json.
	pfResp, err := http.Get(ts.URL + "/_kuda/proof.json")
	if err != nil {
		t.Fatal(err)
	}
	pfBody, _ := io.ReadAll(pfResp.Body)
	pfResp.Body.Close()
	var proofs []kdm.ProofReceipt
	if pfResp.StatusCode != http.StatusOK || json.Unmarshal(pfBody, &proofs) != nil || len(proofs) != 1 || !proofs[0].Verified || proofs[0].StatesExplored != 21 {
		t.Fatalf("unexpected site proof.json: status=%d proofs=%+v", pfResp.StatusCode, proofs)
	}

	wmResp, err := http.Get(ts.URL + "/webmcp.json")
	if err != nil {
		t.Fatal(err)
	}
	wmBody, _ := io.ReadAll(wmResp.Body)
	wmResp.Body.Close()
	var wm map[string]any
	if wmResp.StatusCode != http.StatusOK || json.Unmarshal(wmBody, &wm) != nil || wm["verified"] != true {
		t.Fatalf("unexpected site webmcp.json: status=%d body=%s", wmResp.StatusCode, wmBody)
	}
}
