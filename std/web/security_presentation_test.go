package web

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestOWASPXSSAndInjectionDefense(t *testing.T) {
	// 1. URL scheme smuggling vectors across all URL-bearing attributes.
	badURLs := []string{
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"JaVa\tScRiPt:alert(1)",
		"java\nscript:alert(1)",
		"java\rscript:alert(1)",
		"\x01javascript:alert(1)",
		"  \x00vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
		"data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==",
		"data:image/svg+xml,<svg onload=alert(1)>",
		"file:///etc/passwd",
	}
	attrs := []string{"href", "xlink:href", "src", "action", "formaction", "poster"}
	for _, u := range badURLs {
		if _, ok := ParseSafeURL(u); ok {
			t.Fatalf("ParseSafeURL allowed dangerous URL %q", u)
		}
		for _, attr := range attrs {
			if _, err := RenderHTMLString(El("a", []Attr{A(attr, u)}, Text("x"))); err == nil {
				t.Fatalf("RenderHTML allowed %s=%q", attr, u)
			}
		}
	}

	// 2. Inline event handlers & srcdoc.
	for _, ev := range []string{"onclick", "ONERROR", "onload", "onmouseover", "onfocus", "ontoggle", "onanimationstart", "srcdoc"} {
		if _, err := RenderHTMLString(El("iframe", []Attr{A(ev, "alert(1)")})); err == nil {
			t.Fatalf("RenderHTML allowed forbidden attribute %q", ev)
		}
	}

	// 3. Raw <script> and <style> elements disallowed in typed Node tree.
	for _, tag := range []string{"script", "style"} {
		if _, err := RenderHTMLString(El(tag, nil, Text("x"))); err == nil {
			t.Fatalf("RenderHTML allowed raw <%s>", tag)
		}
	}

	// 4. Case-varied </script> and <!-- breakouts neutralized in inline script, </style in CSS.
	var buf bytes.Buffer
	err := RenderPage(&buf, PageSpec{
		Title:       "Escape",
		Body:        Link("/next", LinkOptions{Prefetch: "hover"}, Text("Next")),
		InlineNavJS: `const s = "</ScRiPt><script>alert(1)</script><!--x-->";`,
	})
	if err != nil {
		t.Fatalf("RenderPage InlineNavJS: %v", err)
	}
	out := buf.String()
	if strings.Contains(strings.ToLower(out), "</script><script>") || strings.Contains(out, "<!--x-->") {
		t.Fatalf("inline script breakout was not neutralized:\n%s", out)
	}
	if !strings.Contains(out, `<\/script`) || !strings.Contains(out, `\x3c!--`) {
		t.Fatalf("expected escaped script/comment sequences in:\n%s", out)
	}
	if strings.Contains(strings.ToLower(escapeInlineStyle("body{}</StYlE><script>")), "</style") {
		t.Fatal("escapeInlineStyle failed to neutralize case-varied </style")
	}

	// 5. CSS injection vectors rejected by both SanitizeCSS and NewSafeCSSValue.
	badCSS := []string{
		"a{background:url(javascript:alert(1))}",
		`a{background:url("java	script:alert(1)")}`,
		"a{width:expression(alert(1))}",
		`@import url("https://evil.example/a.css");`,
		"a{behavior:url(xss.htc)}",
		"a{-moz-binding:url(xss.xml#x)}",
		"a{background:url(data:text/html,<script>)}",
		"a{color:red} </StYlE><script>alert(1)</script>",
		"a{color:red; /* unclosed comment",
		"a{color:red",
		"a{color:red}}",
	}
	for _, css := range badCSS {
		if err := SanitizeCSS(css); err == nil {
			t.Fatalf("SanitizeCSS allowed unsafe CSS %q", css)
		}
	}
	if _, err := NewSafeCSSValue("red; background:url(javascript:alert(1))"); err == nil {
		t.Fatal("NewSafeCSSValue allowed unsafe CSS value")
	}
	if _, err := NewSafeCSSValue("#0f172a"); err != nil {
		t.Fatalf("NewSafeCSSValue rejected valid hex color: %v", err)
	}

	// 6. SafeHTML branding prevents raw HTML injection.
	safe := EscapeAsSafeHTML(`<img src=x onerror="alert(1)">`)
	if strings.Contains(safe.String(), "<img") {
		t.Fatalf("EscapeAsSafeHTML failed to escape markup: %s", safe.String())
	}

	// 7. SSE CRLF injection stripped from id, event, and data lines.
	resp := NewResponse()
	stream := &SSEStream{resp: resp}
	if err := stream.Send(SSEEvent{
		ID:    "1\r\nevent: fake",
		Event: "tick\r\ndata: evil",
		Data:  "ok\r\nevent: forged\r\nsecond",
	}); err != nil {
		t.Fatalf("SSE Send: %v", err)
	}
	sseOut := resp.Body.String()
	if strings.Contains(sseOut, "\r") {
		t.Fatalf("SSE output retained CR byte: %q", sseOut)
	}
	if strings.Contains(sseOut, "\nevent: fake") || strings.Contains(sseOut, "\nevent: forged") {
		t.Fatalf("SSE CRLF forged event line:\n%s", sseOut)
	}
}

func TestCSPHeadersNonceSRIAndRouterMiddleware(t *testing.T) {
	n1, err := NewCSPNonce()
	if err != nil {
		t.Fatal(err)
	}
	n2, err := NewCSPNonce()
	if err != nil {
		t.Fatal(err)
	}
	if n1.String() == "" || n1.String() == n2.String() || len(n1.String()) < 22 {
		t.Fatalf("expected distinct 128-bit CSP nonces, got %q and %q", n1.String(), n2.String())
	}

	r := NewRouter()
	r.ApplySecurityHeaders()
	r.GET("/secure", func(req *Request, resp *Response) error {
		return resp.WritePage(200, PageSpec{
			Title: "Secure",
			Nonce: req.Nonce,
			Tokens: &TokenSheet{
				Tokens: []CSSToken{{Name: "--kd-bg", Value: "#ffffff"}},
			},
			Body: Frag(
				El("h1", nil, Text("Hardened")),
				Link("/about", LinkOptions{Prefetch: "viewport", ViewTransition: true, PersistKey: "nav"}, Text("About")),
			),
			NavLoaderURL:  "/assets/nav_loader.min.js",
			NavLoaderSRI:  SubresourceIntegrity([]byte("console.log(1)")),
			HostBridgeURL: "/assets/host_cap_bridge.min.js",
			HostBridgeSRI: SubresourceIntegrity([]byte("export{}")),
		})
	})

	resp1 := r.Dispatch(NewMockRequest("GET", "/secure", nil))
	resp2 := r.Dispatch(NewMockRequest("GET", "/secure", nil))
	if resp1.Status != 200 || resp2.Status != 200 {
		t.Fatalf("unexpected status: %d / %d", resp1.Status, resp2.Status)
	}

	csp1 := resp1.Headers.Get("Content-Security-Policy")
	csp2 := resp2.Headers.Get("Content-Security-Policy")
	if csp1 == csp2 {
		t.Fatal("expected distinct per-request CSP nonce header")
	}
	for _, want := range []string{
		"default-src 'self'",
		"'strict-dynamic'",
		"'wasm-unsafe-eval'",
		"object-src 'none'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
		"form-action 'self'",
		"require-trusted-types-for 'script'",
	} {
		if !strings.Contains(csp1, want) {
			t.Fatalf("CSP missing %q: %s", want, csp1)
		}
	}
	expectedHeaders := map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "strict-origin-when-cross-origin",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Embedder-Policy": "require-corp",
		"Permissions-Policy":           "camera=(), microphone=(), geolocation=()",
		"Strict-Transport-Security":    "max-age=31536000; includeSubDomains",
	}
	for k, want := range expectedHeaders {
		if got := resp1.Headers.Get(k); got != want {
			t.Fatalf("header %s = %q, want %q", k, got, want)
		}
	}
	htmlOut := resp1.Body.String()
	sum := sha512.Sum384([]byte("console.log(1)"))
	wantSRI := "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
	if !strings.Contains(htmlOut, `integrity="`+wantSRI+`" crossorigin="anonymous"`) {
		t.Fatalf("missing SRI integrity attribute %s in:\n%s", wantSRI, htmlOut)
	}
	for _, want := range []string{`nonce="`, `data-kd-prefetch="viewport"`, `data-kd-view-transition=""`, `data-kd-persist="nav"`} {
		if !strings.Contains(htmlOut, want) {
			t.Fatalf("missing %q in HTML:\n%s", want, htmlOut)
		}
	}

	// BuildAppBundle attaches SRI hashes automatically for emitted assets.
	src := `
pkg sri_demo
@target(wasm32)
pub func ping() -> i32 { return 7; }
`
	isl, err := IslandMount("cnt", "Counter", map[string]int{"n": 1}, IslandOptions{})
	if err != nil {
		t.Fatal(err)
	}
	opts := DefaultBundleOptions()
	opts.Nonce = n1
	bundle, err := BuildAppBundle("sri_demo.kd", []byte(src), Frag(isl, Link("/x", LinkOptions{Prefetch: "none"}, Text("X"))), opts)
	if err != nil {
		t.Fatalf("BuildAppBundle: %v", err)
	}
	if !strings.HasPrefix(bundle.NavLoaderSRI, "sha384-") ||
		!strings.HasPrefix(bundle.HostBridgeSRI, "sha384-") ||
		!strings.HasPrefix(bundle.WasmSRI, "sha384-") {
		t.Fatalf("expected sha384 SRI hashes on bundle: nav=%q bridge=%q wasm=%q",
			bundle.NavLoaderSRI, bundle.HostBridgeSRI, bundle.WasmSRI)
	}
	if !strings.Contains(string(bundle.IndexHTML), bundle.HostBridgeSRI) || !strings.Contains(string(bundle.IndexHTML), bundle.WasmSRI) {
		t.Fatalf("IndexHTML missing bundle SRI hashes:\n%s", bundle.IndexHTML)
	}
}

func TestScopedStyleContrastMotionAndCanvasBoard(t *testing.T) {
	s1, err := NewScopedStyle("Card", LayerComponents, StyleRule{
		Selector: ".title, &:hover",
		Decls:    []StyleDecl{{Prop: "color", Value: "var(--kd-fg)"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.WithTokens(
		[]CSSToken{{Name: "--kd-fg", Value: "#111827"}, {Name: "--kd-bg", Value: "#ffffff"}},
		[]CSSToken{{Name: "--kd-fg", Value: "#f9fafb"}, {Name: "--kd-bg", Value: "#0f172a"}},
	); err != nil {
		t.Fatal(err)
	}
	s2, err := NewScopedStyle("Badge", LayerComponents, StyleRule{
		Selector: ".title",
		Decls:    []StyleDecl{{Prop: "color", Value: "#0f172a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(s1.Scope) != 8 || s1.Scope == s2.Scope {
		t.Fatalf("expected distinct 8-hex scope hashes, got %q and %q", s1.Scope, s2.Scope)
	}
	css, err := s1.RenderCSS()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"@layer reset, tokens, base, components, utilities;",
		"@layer tokens{",
		"@media (prefers-color-scheme:dark)",
		`[data-theme="dark"][data-kd-s="` + s1.Scope + `"]`,
		`[data-kd-s="` + s1.Scope + `"] .title`,
		`[data-kd-s="` + s1.Scope + `"]:hover`,
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("ScopedStyle CSS missing %q:\n%s", want, css)
		}
	}

	// WCAG 2.1 AA contrast checks.
	hi, err := AuditContrast("#111827", "#ffffff")
	if err != nil || !hi.AANormal || !hi.AAANormal || hi.Ratio < 17.0 {
		t.Fatalf("unexpected high-contrast result: %+v err=%v", hi, err)
	}
	lo, err := AuditContrast("#9ca3af", "#fff")
	if err != nil || lo.AANormal || lo.AALarge {
		t.Fatalf("expected #9ca3af on #fff to fail WCAG AA, got %+v err=%v", lo, err)
	}
	ts := &TokenSheet{Tokens: []CSSToken{{Name: "--kd-fg", Value: "#111827"}, {Name: "--kd-bg", Value: "#ffffff"}}}
	tc, err := AuditTokenContrast(ts, "--kd-fg", "--kd-bg")
	if err != nil || !tc.AANormal {
		t.Fatalf("AuditTokenContrast failed: %+v err=%v", tc, err)
	}

	// Declarative motion presets + prefers-reduced-motion.
	motionCSS, err := RenderMotionCSS()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"@layer components{", ".kd-motion-crisp{", "linear(", "@media (prefers-reduced-motion:reduce)"} {
		if !strings.Contains(motionCSS, want) {
			t.Fatalf("RenderMotionCSS missing %q:\n%s", want, motionCSS)
		}
	}
	if _, err := ViewTransitionRule(".hero", "bad;color:red"); err == nil {
		t.Fatal("ViewTransitionRule allowed unsafe name")
	}
	if _, err := ViewTransitionRule(".hero", "hero-card"); err != nil {
		t.Fatalf("ViewTransitionRule rejected valid name: %v", err)
	}

	// CanvasBoard + PersistSlot.
	board, err := CanvasBoard(CanvasBoardProps{
		ID:         "selena-vp",
		Width:      1024,
		Height:     768,
		Backend:    "webgpu",
		ShaderName: "selena_pbr",
		SceneProps: map[string]any{"exposure": 1.2},
		Fallback:   "WebGPU unavailable",
	})
	if err != nil {
		t.Fatal(err)
	}
	boardHTML, err := RenderHTMLString(Frag(PersistSlot("shell", board)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-kd-persist="shell"`, `data-kd-canvas-board="1"`, `data-kd-surface-kind="scene3d"`, `data-kd-shader="selena_pbr"`} {
		if !strings.Contains(boardHTML, want) {
			t.Fatalf("missing %q in:\n%s", want, boardHTML)
		}
	}
}

func TestA11yStreamingSSRAndFormValidation(t *testing.T) {
	// 1. Clean accessible component tree passes AuditA11y with 0 findings.
	clean := Frag(
		SkipLink("main", ""),
		El("main", []Attr{ID("main")},
			El("h1", nil, Text("Dashboard")),
			Dialog("dlg", "Confirm", false, El("p", nil, Text("Proceed?"))),
			Tabs("t1", []TabItem{
				{ID: "a", Label: "One", Panel: Text("Panel A")},
				{ID: "b", Label: "Two", Panel: Text("Panel B")},
			}),
			Toast("toast1", "Saved", false),
			FormField(FormFieldSpec{ID: "email", Name: "email", Label: "Email", Type: "email", Required: true, HelpText: "Work email"}),
			DataTable(DataTableSpec{ID: "tbl", Caption: "Metrics", Headers: []string{"Name", "Val"}, Rows: [][]Node{{Text("Latency"), Text("1ms")}}}),
		),
	)
	if findings := AuditA11y(clean); len(findings) != 0 {
		t.Fatalf("expected 0 a11y findings on clean tree, got %+v", findings)
	}

	// 2. Defective tree triggers all 6 rule classes.
	broken := Frag(
		El("h1", []Attr{ID("dup")}, Text("Title")),
		El("h3", []Attr{ID("dup")}, Text("Skipped")),
		El("img", []Attr{A("src", "/a.png")}),
		El("button", nil),
		El("input", []Attr{A("name", "unlabeled"), A("type", "text")}),
		El("div", []Attr{A("role", "button")}, Text("Click")),
		El("dialog", nil, Text("No label")),
	)
	bf := AuditA11y(broken)
	wantRules := map[string]bool{
		"duplicate-id": false, "heading-order": false, "img-alt": false,
		"button-label": false, "input-label": false, "noninteractive-role": false,
		"dialog-label": false,
	}
	for _, f := range bf {
		if _, ok := wantRules[f.Rule]; ok {
			wantRules[f.Rule] = true
		}
	}
	for rule, seen := range wantRules {
		if !seen {
			t.Fatalf("AuditA11y missed rule %q in %+v", rule, bf)
		}
	}

	// 3. Streaming Suspense SSR: zero-JS mode vs nonce-safe swap mode.
	shell := El("div", nil, PersistSlot("feed", Text("Loading...")))
	chunks := []SuspenseChunk{{SlotID: "feed", Content: El("p", nil, Text("Loaded <safely>"))}}
	var zeroBuf bytes.Buffer
	if err := RenderStream(&zeroBuf, shell, chunks, ScriptNonce{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(zeroBuf.String(), "<script") || !strings.Contains(zeroBuf.String(), `<template data-kd-slot="feed"><p>Loaded &lt;safely&gt;</p></template>`) {
		t.Fatalf("unexpected zero-JS stream output:\n%s", zeroBuf.String())
	}
	nonce, err := NewCSPNonce()
	if err != nil {
		t.Fatal(err)
	}
	var nonceBuf bytes.Buffer
	if err := RenderStream(&nonceBuf, shell, chunks, nonce); err != nil {
		t.Fatal(err)
	}
	ns := nonceBuf.String()
	if !strings.Contains(ns, `<script nonce="`+nonce.String()+`">`) || !strings.Contains(ns, "replaceChildren") || strings.Contains(ns, "innerHTML") {
		t.Fatalf("unexpected nonce stream output:\n%s", ns)
	}
	if err := RenderStream(&bytes.Buffer{}, shell, []SuspenseChunk{{SlotID: `bad"><script>`}}, nonce); err == nil {
		t.Fatal("expected invalid suspense slot ID to be rejected")
	}

	// 4. Typed FormSchema + CSRF + accessible aria-invalid error metadata.
	csrf := NewCSRFManager([]byte("0123456789abcdef0123456789abcdef"), 0)
	schema := &FormSchema{
		Name:        "transfer",
		RequireCSRF: true,
		CSRFManager: csrf,
		Fields: []FieldRule{
			{Name: "memo", Label: "Memo", Kind: FieldText, Required: true, MinLen: 3, MaxLen: 20},
			{Name: "qty", Label: "Quantity", Kind: FieldInt, Required: true, HasMinInt: true, MinInt: 1, HasMaxInt: true, MaxInt: 100},
			{Name: "amount", Label: "Amount", Kind: FieldDec128, Required: true, DecScale: 2, HasMinDec: true, MinDec: "0.01", HasMaxDec: true, MaxDec: "1000.00"},
			{Name: "currency", Label: "Currency", Kind: FieldEnum, Required: true, Enum: []string{"USD", "EUR"}},
		},
	}
	badVals := url.Values{
		CSRFInputName: {"forged"},
		"memo":        {"hi"},
		"qty":         {"101"},
		"amount":      {"12.345"},
		"currency":    {"BTC"},
	}
	badRes := schema.DecodeAndValidate("sess-1", badVals)
	if badRes.OK || badRes.CSRFError == "" || len(badRes.Errors) != 5 {
		t.Fatalf("expected CSRF + 4 field errors, got %+v", badRes)
	}
	errFieldHTML, err := RenderHTMLString(FormField(schema.FieldProps("amount", badRes)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errFieldHTML, `aria-invalid="true"`) || !strings.Contains(errFieldHTML, `aria-describedby="field-amount-err"`) {
		t.Fatalf("missing accessible error metadata in:\n%s", errFieldHTML)
	}

	goodVals := url.Values{
		CSRFInputName: {csrf.Issue("sess-1")},
		"memo":        {"Invoice 42"},
		"qty":         {"5"},
		"amount":      {"199.95"},
		"currency":    {"USD"},
	}
	goodRes := schema.DecodeAndValidate("sess-1", goodVals)
	if !goodRes.OK || goodRes.Ints["qty"] != 5 || goodRes.DecScaled["amount"].Int64() != 19995 {
		t.Fatalf("unexpected valid decoded form: %+v", goodRes)
	}
}

func TestStdWebHygiene(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := []string{"/" + "home/" + "draco", "anti" + "gravity", "scratch/" + "bin"}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") {
			continue
		}
		raw, err := os.ReadFile(ent.Name())
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		for _, bad := range forbidden {
			if strings.Contains(s, bad) {
				t.Fatalf("%s contains forbidden host path fragment %q", ent.Name(), bad)
			}
		}
	}
}
