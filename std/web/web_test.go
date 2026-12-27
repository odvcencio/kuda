package web

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
)

func findNode(t *testing.T) string {
	t.Helper()
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	t.Skip("node binary not available")
	return ""
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func TestZeroJSSSRAndXSSEscaping(t *testing.T) {
	tokens := &TokenSheet{
		Tokens: []CSSToken{
			{Name: "--kd-bg", Value: "#0d1117"},
			{Name: "--kd-fg", Value: "#f0f6fc"},
		},
	}
	page := El("main", []Attr{Class("hero")},
		El("h1", nil, Text(`Hello <script>alert("xss")</script> & 'friends'`)),
		Link("/docs", LinkOptions{Native: true}, Text("Static Docs")),
		Slot("cta", El("p", nil, Text("Default CTA"))),
	)

	b, err := RenderStaticPage("Static Kuda Page", tokens, page)
	if err != nil {
		t.Fatalf("RenderStaticPage: %v", err)
	}
	htmlStr := string(b.IndexHTML)
	if strings.Contains(htmlStr, "<script") {
		t.Fatalf("pure static SSR page MUST emit zero <script> tags, got:\n%s", htmlStr)
	}
	if len(b.NavLoaderJS) != 0 || len(b.HostBridgeJS) != 0 || len(b.IslandWasm) != 0 {
		t.Fatalf("pure static SSR page must emit zero JS/WASM assets, got sizes=%+v", b.Sizes)
	}
	if !strings.Contains(htmlStr, ":root{--kd-bg:#0d1117;--kd-fg:#f0f6fc;}") {
		t.Fatalf("missing typed --kd-* token sheet in SSR HTML:\n%s", htmlStr)
	}
	if !strings.Contains(htmlStr, "&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt; &amp; &#39;friends&#39;") {
		t.Fatalf("text XSS payload was not escaped:\n%s", htmlStr)
	}

	// Verify URL scheme allowlist rejects obfuscated javascript:, vbscript:, data:text/html, data:image/svg+xml.
	badURLs := []string{
		"javascript:alert(1)",
		"JaVa\tScRiPt:alert(1)",
		" \njavascript:alert(1)",
		"vbscript:msgbox(1)",
		"data:text/html,<script>alert(1)</script>",
		"data:image/svg+xml,<svg onload=alert(1)>",
		"file:///etc/passwd",
	}
	for _, u := range badURLs {
		if _, ok := SafeURL(u); ok {
			t.Fatalf("SafeURL erroneously allowed %q", u)
		}
		if _, err := RenderHTMLString(El("a", []Attr{A("href", u)}, Text("bad"))); err == nil {
			t.Fatalf("RenderHTML erroneously rendered unsafe href %q", u)
		}
	}
	goodURLs := []string{"/docs", "./a", "../b", "#top", "?q=1", "/foo:bar", "https://example.com/a?x=1", "http://localhost:8080", "mailto:hi@example.com", "tel:+15551234"}
	for _, u := range goodURLs {
		if _, ok := SafeURL(u); !ok {
			t.Fatalf("SafeURL erroneously rejected valid URL %q", u)
		}
	}

	// Reject inline event handlers, raw <script>, and CSS breakout.
	if _, err := RenderHTMLString(El("button", []Attr{A("onclick", "alert(1)")}, Text("x"))); err == nil {
		t.Fatalf("expected inline onclick attribute to be rejected")
	}
	if _, err := RenderHTMLString(El("script", nil, Text("alert(1)"))); err == nil {
		t.Fatalf("expected raw <script> element to be rejected")
	}
	badCSS := &TokenSheet{Tokens: []CSSToken{{Name: "--kd-bg", Value: "red;}body{background:url(javascript:alert(1))"}}}
	if _, err := badCSS.RenderCSS(); err == nil {
		t.Fatalf("expected CSS breakout token to be rejected")
	}
	badNameCSS := &TokenSheet{Tokens: []CSSToken{{Name: "--evil-x", Value: "1"}}}
	if _, err := badNameCSS.RenderCSS(); err == nil {
		t.Fatalf("expected non --kd-* token name to be rejected")
	}

	// Verify Slot override & Canvas3D SSR rendering.
	var buf bytes.Buffer
	err = RenderPage(&buf, PageSpec{
		Title: "Slots",
		Body: Frag(
			Slot("hero", Text("fallback")),
			Canvas3D("viewport", Canvas3DOptions{Width: 800, Height: 600, ShaderName: "pbr_standard", Fallback: "No WebGPU"}),
		),
		Slots: map[string]Node{"hero": El("strong", nil, Text("Custom Hero"))},
	})
	if err != nil {
		t.Fatalf("RenderPage with slots: %v", err)
	}
	if !strings.Contains(buf.String(), "<strong>Custom Hero</strong>") || !strings.Contains(buf.String(), `data-kd-shader="pbr_standard"`) {
		t.Fatalf("unexpected slot/canvas HTML:\n%s", buf.String())
	}
}

func TestReactiveSignalsAndGSXMPatchBatching(t *testing.T) {
	rt := NewRuntime()
	count := NewSignal(rt, 1)
	label := NewSignal(rt, "init")
	showBadge := NewSignal(rt, true)

	// Dynamic dependency tracking: when showBadge is false, label is NOT read.
	runs := 0
	display := NewComputed(rt, func() string {
		runs++
		if !showBadge.Get() {
			return "hidden"
		}
		return label.Get()
	})

	dText := BindText(rt, "counter", "0", display)
	defer dText()
	badgeAttr := NewComputed(rt, func() string {
		if count.Get() > 1 {
			return "hot"
		}
		return ""
	})
	dAttr := BindAttr(rt, "counter", "0", "data-state", badgeAttr)
	defer dAttr()

	// Drain initial mount frames.
	_ = rt.DrainFrames()
	runs = 0

	// Batch multiple mutations into ONE single GSXM frame!
	rt.Batch(func() {
		count.Set(2)
		label.Set("updated")
		BindInsertNode(rt, "counter", "", "span", "new-chip")
		BindRemoveNode(rt, "counter", "1")
		BindListener(rt, "counter", "0", "data-kd-on-click", "h1")
	})

	frames := rt.DrainFrames()
	if len(frames) != 1 {
		t.Fatalf("expected Batch to coalesce into 1 GSXM frame, got %d", len(frames))
	}
	hdr, islID, ops, err := DecodePatchMailbox(frames[0])
	if err != nil {
		t.Fatalf("DecodePatchMailbox: %v", err)
	}
	if hdr.Magic != GSXMMagic || hdr.Version != GSXMMailboxVersion || hdr.Opcode != OpcodePatches || islID != "counter" {
		t.Fatalf("unexpected GSXM header/island: hdr=%+v isl=%q", hdr, islID)
	}
	wantKinds := map[PatchKind]bool{
		PatchSetText:       false,
		PatchSetAttr:       false,
		PatchCreateElement: false,
		PatchRemoveElement: false,
		PatchSetDispatch:   false,
	}
	for _, op := range ops {
		wantKinds[op.Kind] = true
	}
	for k, seen := range wantKinds {
		if !seen {
			t.Fatalf("missing expected PatchKind %d in batched ops: %+v", k, ops)
		}
	}

	// Verify REMOVE_ATTR when computed attribute transitions to "".
	count.Set(0)
	frames = rt.DrainFrames()
	if len(frames) != 1 {
		t.Fatalf("expected 1 frame for REMOVE_ATTR, got %d", len(frames))
	}
	_, _, ops, err = DecodePatchMailbox(frames[0])
	if err != nil || len(ops) != 1 || ops[0].Kind != PatchRemoveAttr || ops[0].AttrName != "data-state" {
		t.Fatalf("expected PatchRemoveAttr data-state, got ops=%+v err=%v", ops, err)
	}

	// Verify MockDOM accepts both GSXM and 4-byte binary streams with zero leaked Fids.
	dom := NewMockDOM()
	fd := dom.Open("/dom/island/counter/patches")
	if _, err := dom.Write(fd, frames[0]); err != nil {
		t.Fatalf("MockDOM.Write GSXM: %v", err)
	}
	binStream, cmdLen, err := EncodeBinaryDOMStream([]BinaryDOMOp{
		{Opcode: emitjs.DomOpSetText, TargetFid: 1, Value: "hi"},
		{Opcode: emitjs.DomOpSetAttr, TargetFid: 1, Key: "class", Value: "ok"},
		{Opcode: emitjs.DomOpRemoveAttr, TargetFid: 1, Key: "disabled"},
		{Opcode: emitjs.DomOpInsertNode, NodeKind: emitjs.DomNodeHTML, TargetFid: 1, SlotFid: 2, Value: "span"},
		{Opcode: emitjs.DomOpAddListener, EventCode: 1, Flags: 1, TargetFid: 2, HandlerID: 7},
		{Opcode: emitjs.DomOpRemoveNode, TargetFid: 2},
	}, 0)
	if err != nil {
		t.Fatalf("EncodeBinaryDOMStream: %v", err)
	}
	nOps, err := dom.Write(fd, binStream[:cmdLen])
	if err != nil || nOps != 6 {
		t.Fatalf("MockDOM.Write binStream: n=%d err=%v", nOps, err)
	}
	if err := dom.Clunk(fd); err != nil {
		t.Fatalf("MockDOM.Clunk: %v", err)
	}
	if dom.ActiveHandles() != 0 {
		t.Fatalf("leaked /dom Fid handles: %d", dom.ActiveHandles())
	}

	// Verify GSXM Handshake & Ping encoding.
	hs, err := EncodeHandshakeMailbox(1, HandshakePayload{Variant: "core", ManifestHash: "abc"})
	if err != nil {
		t.Fatalf("EncodeHandshakeMailbox: %v", err)
	}
	hsHdr, hsPay, err := DecodeGSXMHeader(hs)
	if err != nil || hsHdr.Opcode != OpcodeHandshake || binary.LittleEndian.Uint32(hsPay[0:4]) != GSXMABIVersion {
		t.Fatalf("invalid handshake frame: hdr=%+v err=%v", hsHdr, err)
	}
	ping, _ := EncodePingMailbox(2)
	if pHdr, _, err := DecodeGSXMHeader(ping); err != nil || pHdr.Opcode != OpcodePing {
		t.Fatalf("invalid ping frame: hdr=%+v err=%v", pHdr, err)
	}

	// Dynamic dep switch: toggling showBadge false should ignore subsequent label edits.
	showBadge.Set(false)
	_ = display.Get()
	runsBefore := runs
	label.Set("ignored")
	if runs != runsBefore {
		t.Fatalf("computed recomputed despite inactive dynamic branch: before=%d after=%d", runsBefore, runs)
	}
}

func TestRouterServerActionsCSRFAndWebMCP(t *testing.T) {
	r := NewRouter()
	r.CSRF = NewCSRFManager([]byte("test-secret-key-0123456789abcdef"), time.Hour)
	r.UseCap("/dom/island", ir.CapRW)
	r.UseCap("/nav", ir.CapCtl)

	// Specificity routing: static wins over :id wins over *rest.
	r.GET("/items/featured", func(_ *Request, resp *Response) error {
		return resp.WriteJSON(http.StatusOK, map[string]string{"route": "featured"})
	})
	r.GET("/items/:id", func(req *Request, resp *Response) error {
		return resp.WriteJSON(http.StatusOK, map[string]string{"id": req.Params["id"]})
	})
	r.GET("/files/*rest", func(req *Request, resp *Response) error {
		return resp.WriteJSON(http.StatusOK, map[string]string{"rest": req.Params["rest"]})
	})
	r.SSE("/events", func(_ *Request, stream *SSEStream) error {
		return stream.Send(SSEEvent{ID: "1", Event: "tick", Data: "hello\nworld", Retry: 1000})
	})

	if res := r.Dispatch(NewMockRequest("GET", "/items/featured", nil)); res.Status != 200 || !strings.Contains(res.Body.String(), `"featured"`) {
		t.Fatalf("static route mismatch: status=%d body=%s", res.Status, res.Body.String())
	}
	if res := r.Dispatch(NewMockRequest("GET", "/items/42", nil)); res.Status != 200 || !strings.Contains(res.Body.String(), `"42"`) {
		t.Fatalf("param route mismatch: status=%d body=%s", res.Status, res.Body.String())
	}
	if res := r.Dispatch(NewMockRequest("GET", "/files/a/b/c.wasm", nil)); res.Status != 200 || !strings.Contains(res.Body.String(), `"a/b/c.wasm"`) {
		t.Fatalf("wildcard route mismatch: status=%d body=%s", res.Status, res.Body.String())
	}
	if res := r.Dispatch(NewMockRequest("POST", "/items/featured", nil)); res.Status != 405 {
		t.Fatalf("expected 405, got %d", res.Status)
	}
	if res := r.Dispatch(NewMockRequest("GET", "/nope", nil)); res.Status != 404 {
		t.Fatalf("expected 404, got %d", res.Status)
	}
	sseRes := r.Dispatch(NewMockRequest("GET", "/events", nil))
	if sseRes.Status != 200 || !strings.Contains(sseRes.Body.String(), "event: tick\nretry: 1000\ndata: hello\ndata: world\n\n") {
		t.Fatalf("unexpected SSE output: %q", sseRes.Body.String())
	}

	// MockNav Plan 9 /nav capability tracking.
	nfd := r.Nav.Open("/nav")
	if err := r.Nav.Ctl(nfd, emitjs.CtlNavPrefetch, "/about"); err != nil {
		t.Fatal(err)
	}
	if err := r.Nav.Clunk(nfd); err != nil {
		t.Fatal(err)
	}
	if !r.Nav.Prefetched["/about"] || r.Nav.ActiveHandles() != 0 {
		t.Fatalf("unexpected MockNav state: %+v active=%d", r.Nav.Prefetched, r.Nav.ActiveHandles())
	}

	// Progressive Server Action with CSRF protection.
	handlerCalls := 0
	if err := r.MountAction(Action{
		Name: "increment",
		Handler: func(ctx *ActionContext) (ActionResult, error) {
			handlerCalls++
			if ctx.IsJSON {
				var in struct{ Delta int }
				if err := ctx.DecodeJSON(&in); err != nil {
					return ActionResult{}, err
				}
				return ActionResult{Data: map[string]int{"next": 10 + in.Delta}}, nil
			}
			return ActionResult{Redirect: "/thanks?v=" + ctx.Value("delta")}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Missing CSRF -> 403 Forbidden (handler NOT executed).
	badReq := NewMockRequest("POST", "/_kuda/action/increment", []byte("delta=5"))
	badReq.Session = "sess-1"
	badReq.Headers.Set("Content-Type", "application/x-www-form-urlencoded")
	if res := r.Dispatch(badReq); res.Status != 403 || handlerCalls != 0 {
		t.Fatalf("expected 403 & 0 calls on missing CSRF, got status=%d calls=%d", res.Status, handlerCalls)
	}

	// 2. Wrong-session CSRF -> 403 Forbidden.
	tok := r.CSRF.Issue("sess-1")
	wrongReq := NewMockRequest("POST", "/_kuda/action/increment", []byte("delta=5&_kd_csrf="+tok))
	wrongReq.Session = "sess-2"
	wrongReq.Headers.Set("Content-Type", "application/x-www-form-urlencoded")
	if res := r.Dispatch(wrongReq); res.Status != 403 || handlerCalls != 0 {
		t.Fatalf("expected 403 on wrong-session CSRF, got status=%d calls=%d", res.Status, handlerCalls)
	}

	// 3. Valid progressive form POST -> 303 See Other.
	okForm := NewMockRequest("POST", "/_kuda/action/increment", []byte("delta=5&_kd_csrf="+tok))
	okForm.Session = "sess-1"
	okForm.Headers.Set("Content-Type", "application/x-www-form-urlencoded")
	if res := r.Dispatch(okForm); res.Status != 303 || res.Headers.Get("Location") != "/thanks?v=5" {
		t.Fatalf("expected 303 /thanks?v=5, got status=%d loc=%q", res.Status, res.Headers.Get("Location"))
	}

	// 4. Valid JSON fetch POST -> 200 JSON.
	okJSON := NewMockRequest("POST", "/_kuda/action/increment", []byte(`{"delta":7}`))
	okJSON.Session = "sess-1"
	okJSON.Headers.Set("Content-Type", "application/json")
	okJSON.Headers.Set(CSRFHeaderName, tok)
	jRes := r.Dispatch(okJSON)
	if jRes.Status != 200 || !strings.Contains(jRes.Body.String(), `"next":17`) {
		t.Fatalf("expected 200 next=17, got status=%d body=%s", jRes.Status, jRes.Body.String())
	}

	// WebMCP manifest + capability-gated JSON-RPC 2.0 dispatch.
	reg := NewWebMCPRegistry("kuda-counter", "1.0.0")
	_ = reg.Register(WebMCPTool{
		Name:         "counter_read",
		Description:  "Read counter island DOM state",
		Capabilities: []ir.UsesRow{{Path: "/dom/island", Mode: ir.CapRO}},
		Handler: func(_ json.RawMessage) (any, error) {
			return map[string]int{"value": 12}, nil
		},
	})
	_ = reg.Register(WebMCPTool{
		Name:         "gpu_dump",
		Description:  "Dump GPU frame buffer (requires ungranted /gpu:rw)",
		Capabilities: []ir.UsesRow{{Path: "/gpu", Mode: ir.CapRW}},
		Handler: func(_ json.RawMessage) (any, error) {
			return "should-not-run", nil
		},
	})
	r.MountWebMCP(reg)

	mRes := r.Dispatch(NewMockRequest("GET", "/webmcp.json", nil))
	if mRes.Status != 200 || !strings.Contains(mRes.Body.String(), `"counter_read"`) || !strings.Contains(mRes.Body.String(), `"/dom/island:ro"`) {
		t.Fatalf("unexpected /webmcp.json: status=%d body=%s", mRes.Status, mRes.Body.String())
	}

	// Allowed call (router granted /dom/island:rw, subsuming /dom/island:ro).
	allowReq := NewMockRequest("POST", "/webmcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"counter_read","arguments":{}}}`))
	allowRes := r.Dispatch(allowReq)
	if !strings.Contains(allowRes.Body.String(), `"value":12`) {
		t.Fatalf("expected counter_read success, got %s", allowRes.Body.String())
	}

	// Denied call (router did NOT grant /gpu:rw -> fails closed with -32001!).
	denyReq := NewMockRequest("POST", "/webmcp", []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"gpu_dump","arguments":{}}}`))
	denyRes := r.Dispatch(denyReq)
	if !strings.Contains(denyRes.Body.String(), `-32001`) || strings.Contains(denyRes.Body.String(), "should-not-run") {
		t.Fatalf("expected -32001 capability denial, got %s", denyRes.Body.String())
	}
}

func TestBuildAppBundleAndNodeExecution(t *testing.T) {
	nodeBin := findNode(t)
	const src = `pkg gosx_web_app

const GSXM_ABI_VERSION: u32 = 5;
var counter_state: i32 = 0;

@wire(size = 24, align = 4)
struct GsxmHeader {
    magic: u32le = 0x4d585347,
    version: u16le = 1,
    opcode: u16le,
    request_id: u32le,
    payload_size: u32le,
    status: i32le,
    flags: u32le,
}

@target(wasm32)
@export("counter_handshake")
@assert_fact(allocates == none)
func counter_handshake(req_id: u32) -> !u32 uses /dom/island:rw {
    let fd: Fid = plan9.open("/dom/island/counter/patches", 2)?;
    arena frame(1KiB) {
        let hdr = GsxmHeader.{
            opcode: 1,
            request_id: req_id,
            payload_size: 0,
            status: 0,
            flags: 5,
        };
        plan9.write(fd, hdr.as_bytes());
    }
    defer plan9.clunk(fd);
    return GSXM_ABI_VERSION + @sizeof(GsxmHeader);
}

@target(wasm32)
@export("counter_step")
@assert_fact(allocates == none)
func counter_step(req_id: u32, delta: i32) -> !i32 uses /dom/island:rw, /nav:ctl {
    counter_state = counter_state + delta;
    let fd: Fid = plan9.open("/dom/island/counter/patches", 2)?;
    arena frame(4KiB) {
        let hdr = GsxmHeader.{
            opcode: 3,
            request_id: req_id,
            payload_size: 0,
            status: counter_state,
            flags: 5,
        };
        plan9.write(fd, hdr.as_bytes());
    }
    defer plan9.clunk(fd);
    return counter_state;
}

@target(wasm32)
@export("simd_gain_step")
@assert_fact(allocates == none)
func simd_gain_step(scale: f32) -> u32 {
    let v: vec4f = simd.fma(simd.splat(scale), simd.splat(2.0f32), simd.splat(1.0f32));
    let lane0: f32 = v.x;
    return lane0 as u32;
}

@target(js)
@export("format_nav_route")
func format_nav_route(base: str, slug: str) -> str {
    return base + "/" + slug;
}
`
	islandNode, err := IslandMount("counter", "Counter", map[string]int{"initial": 0}, IslandOptions{
		Fallback: []Node{El("span", nil, Text("0"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	page := El("main", nil,
		Link("/about", LinkOptions{Prefetch: "hover", ViewTransition: true}, Text("About")),
		Form("/_kuda/action/inc", FormOptions{CSRFToken: "tok123"}, El("button", nil, Text("+1"))),
		islandNode,
	)
	opts := DefaultBundleOptions()
	opts.Title = "Kuda std/web App"
	opts.Tokens = &TokenSheet{Tokens: []CSSToken{{Name: "--kd-accent", Value: "#58a6ff"}}}

	bundle, err := BuildAppBundle("web_app.kd", []byte(src), page, opts)
	if err != nil {
		t.Fatalf("BuildAppBundle: %v", err)
	}
	t.Logf("WebBundle: %s", bundle.Sizes.FormatSummary())

	if bundle.Sizes.NavLoaderBytes >= 2662 || bundle.Sizes.NavLoaderGzip >= 1331 {
		t.Fatalf("nav_loader exceeded budget: raw=%d B gzip=%d B", bundle.Sizes.NavLoaderBytes, bundle.Sizes.NavLoaderGzip)
	}
	if !strings.Contains(string(bundle.IndexHTML), `data-kd-hash="`+bundle.IslandSHA256+`"`) {
		t.Fatalf("SSR HTML missing island sha256 asset hash %s:\n%s", bundle.IslandSHA256, string(bundle.IndexHTML))
	}
	if strings.Contains(string(bundle.HostBridgeJS), "createRenderPipeline") {
		t.Fatalf("unused /gpu capability was NOT pruned from std/web bundle!")
	}

	// Build a real GSXM OpcodePatches frame from our reactive Runtime to feed into live Node bridge!
	rt := NewRuntime()
	label := NewSignal(rt, "12")
	disp := BindText(rt, "counter", "", label)
	defer disp()
	gsxmFrames := rt.DrainFrames()
	if len(gsxmFrames) != 1 {
		t.Fatalf("expected 1 reactive GSXM frame, got %d", len(gsxmFrames))
	}

	// Build a real 4-byte binary DOM stream covering all 6 opcodes.
	binStream, cmdLen, err := EncodeBinaryDOMStream([]BinaryDOMOp{
		{Opcode: emitjs.DomOpSetText, TargetFid: 1, Value: "bin-ok"},
		{Opcode: emitjs.DomOpSetAttr, TargetFid: 1, Key: "data-ready", Value: "yes"},
		{Opcode: emitjs.DomOpRemoveAttr, TargetFid: 1, Key: "data-old"},
		{Opcode: emitjs.DomOpInsertNode, NodeKind: emitjs.DomNodeHTML, TargetFid: 1, SlotFid: 2, Value: "em"},
		{Opcode: emitjs.DomOpAddListener, EventCode: 1, Flags: 1, TargetFid: 2, HandlerID: 42},
		{Opcode: emitjs.DomOpRemoveNode, TargetFid: 2},
	}, 4096)
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	mustWrite := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("index.html", bundle.IndexHTML)
	mustWrite("nav_loader.min.js", bundle.NavLoaderJS)
	mustWrite("host_cap_bridge.mjs", bundle.HostBridgeJS)
	mustWrite("app.wasm", bundle.IslandWasm)
	mustWrite("patch.gsxm", gsxmFrames[0])
	mustWrite("patch.dombin", binStream)

	harness := fmt.Sprintf("const BIN_CMD_LEN = %d;\n", cmdLen) + `
import fs from "node:fs";
import vm from "node:vm";
import assert from "node:assert/strict";
import { instantiateWasm, format_nav_route } from "./host_cap_bridge.mjs";

const makeEl = (tag, text = "") => {
  const el = {
    tagName: tag.toUpperCase(),
    nodeType: 1,
    textContent: text,
    attrs: new Map(),
    childNodes: [],
    parentNode: null,
    listeners: new Map(),
    namespaceURI: "http://www.w3.org/1999/xhtml",
    get firstElementChild() { return this.childNodes.find(c => c.nodeType === 1) || null; },
    getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; },
    setAttribute(k, v) { this.attrs.set(k, String(v)); },
    removeAttribute(k) { this.attrs.delete(k); },
    appendChild(c) { c.parentNode = this; this.childNodes.push(c); return c; },
    insertBefore(c, b) { c.parentNode = this; const i = this.childNodes.indexOf(b); if (i >= 0) this.childNodes.splice(i, 0, c); else this.childNodes.push(c); return c; },
    removeChild(c) { const i = this.childNodes.indexOf(c); if (i >= 0) { this.childNodes.splice(i, 1); c.parentNode = null; } },
    addEventListener(k, fn) { if (!this.listeners.has(k)) this.listeners.set(k, []); this.listeners.get(k).push(fn); },
    removeEventListener(k, fn) { const a = this.listeners.get(k); if (a) this.listeners.set(k, a.filter(f => f !== fn)); },
    closest(sel) {
      const parts = sel.split(",").map(s => s.trim());
      for (const p of parts) {
        if ((p === "a[data-gosx-link]" && this.tagName === "A" && this.attrs.has("data-gosx-link")) ||
            (p === "a[data-kd-link]" && this.tagName === "A" && this.attrs.has("data-kd-link")) ||
            (p === "[data-gosx-view-transition]" && this.attrs.has("data-gosx-view-transition")) ||
            (p === "[data-kd-view-transition]" && this.attrs.has("data-kd-view-transition"))) {
          return this;
        }
      }
      return this.parentNode?.closest?.(sel) || null;
    },
  };
  return el;
};

const islandWrap = makeEl("div");
const counterSpan = makeEl("span", "0");
islandWrap.appendChild(counterSpan);
const rootTarget = makeEl("div");
rootTarget.setAttribute("data-old", "1");
const docListeners = new Map();
let vtCount = 0;
const navCalls = [];
const mockDoc = {
  currentScript: makeEl("script"),
  getElementById: (id) => id === "counter" ? islandWrap : null,
  createElement: (tag) => makeEl(tag),
  createElementNS: (_ns, tag) => makeEl(tag),
  createTextNode: (t) => ({ nodeType: 3, textContent: t, parentNode: null }),
  addEventListener: (k, fn) => { if (!docListeners.has(k)) docListeners.set(k, []); docListeners.get(k).push(fn); },
  startViewTransition: (cb) => { vtCount++; return cb(); },
};
const mockWin = {
  __gosx_boot: async () => ({
    navigate: (url, _el, cmd) => navCalls.push({ kind: "nav", url, cmd }),
    prefetch: (url, _el, cmd) => navCalls.push({ kind: "prefetch", url, cmd }),
    submit: (url, _fd, _f, cmd) => navCalls.push({ kind: "submit", url, cmd }),
  }),
};
const navCode = fs.readFileSync(new URL("./nav_loader.min.js", import.meta.url), "utf8");
vm.runInNewContext(navCode, {
  window: mockWin,
  document: mockDoc,
  location: { href: "https://kuda.local/", origin: "https://kuda.local", pathname: "/" },
  URL,
  FormData: class { constructor(f) { this.f = f; } },
});

const anchor = makeEl("a");
anchor.setAttribute("href", "/about");
anchor.setAttribute("data-gosx-link", "");
anchor.setAttribute("data-gosx-prefetch", "hover");
anchor.setAttribute("data-gosx-view-transition", "");
for (const fn of docListeners.get("mouseover")) fn({ target: anchor });
for (const fn of docListeners.get("click")) fn({ target: anchor, button: 0, preventDefault() {} });
await new Promise(r => setImmediate(r));
assert.equal(vtCount, 1);
assert.equal(navCalls.some(c => c.kind === "prefetch" && c.url === "https://kuda.local/about"), true);
assert.equal(navCalls.some(c => c.kind === "nav" && c.url === "https://kuda.local/about"), true);

const wasmBytes = fs.readFileSync(new URL("./app.wasm", import.meta.url));
assert.equal(WebAssembly.validate(wasmBytes), true);
const app = await instantiateWasm(wasmBytes, { doc: mockDoc });
const ex = app.raw;
const sp0 = ex.__kd_arena_sp.value;

const hs = ex.counter_handshake(1);
assert.equal(Number(BigInt.asUintN(32, hs)), 0);
assert.equal(Number(BigInt.asUintN(32, hs >> 32n)), 29);
const r1 = ex.counter_step(2, 5);
assert.equal(Number(BigInt.asIntN(32, r1 >> 32n)), 5);
const r2 = ex.counter_step(3, 7);
assert.equal(Number(BigInt.asIntN(32, r2 >> 32n)), 12);
assert.equal(ex.simd_gain_step(3.0), 7);
assert.equal(ex.__kd_arena_sp.value, sp0);
assert.equal(format_nav_route("/app", "home"), "/app/home");

// Apply live Go-encoded 24-byte GSXM OpcodePatches frame from reactive Runtime!
const gsxmBytes = fs.readFileSync(new URL("./patch.gsxm", import.meta.url));
const applied = app.bridge.applyMailbox(gsxmBytes);
assert.equal(applied, 1);
assert.equal(counterSpan.textContent, "12");

// Apply live Go-encoded 4-byte binary DOM stream (all 6 opcodes) directly in WASM memory!
const domBin = fs.readFileSync(new URL("./patch.dombin", import.meta.url));
const u8 = new Uint8Array(app.memory.buffer);
u8.set(domBin, 4096);
const tFid = app.bridge.mountNode(rootTarget);
assert.equal(tFid, 1);
const binCount = app.bridge.imports.p9_dom.write(tFid, 4096, BIN_CMD_LEN);
assert.equal(binCount, 6);
assert.equal(rootTarget.textContent, "bin-ok");
assert.equal(rootTarget.getAttribute("data-ready"), "yes");
assert.equal(rootTarget.getAttribute("data-old"), null);
assert.equal(rootTarget.childNodes.length, 0); // inserted <em> removed by REMOVE_NODE
assert.equal(app.bridge.imports.p9_dom.close(tFid), 0);
assert.equal(app.bridge.stats().activeHandles, 0);
console.log("STD_WEB_NODE_E2E_PASS");
`
	mustWrite("run_web.mjs", []byte(harness))
	out, err := exec.Command(nodeBin, filepath.Join(tmp, "run_web.mjs")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "STD_WEB_NODE_E2E_PASS") {
		t.Fatalf("std/web live Node execution failed: %v\n%s", err, string(out))
	}
}
