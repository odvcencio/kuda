package kdm_test

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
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

const fullAppKDM = `package demo

import "ui/tokens.kdm"

component Layout(title: str) {
  <style>
    .shell { max-width: 960px; margin: 0 auto; padding: 1.5rem; }
    .nav { display: flex; gap: 1rem; }
    .nav a:hover { text-decoration: underline; }
  </style>
  <main class="shell">
    <header class="nav">
      <h1>{title}</h1>
      <nav aria-label="Primary">
        <Link href="/about" prefetch="hover" transition>About</Link>
        <Link href="/docs" prefetch="viewport">Docs</Link>
      </nav>
      <div class="actions">
        <Slot name="actions" />
      </div>
    </header>
    <section class="content">
      <Slot />
    </section>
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
      Ready(msg) => {
        <p class="status-ok">{msg}</p>
      },
      Loading => {
        <p class="status-wait">Loading...</p>
      },
      _ => {
        <p class="status-other">Unknown</p>
      }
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
  signal count: i64 = initial
  derived doubled: i64 = count * 2

  func increment() {
    count = count + 1
  }

  func decrement() {
    count = count - 1
  }

  func reset() {
    count = 0
  }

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
`

const pureStaticKDM = `package marketing

component StaticLanding(heading: str) {
  <style>
    .hero { padding: 4rem 2rem; background: #0b1020; color: #f8fafc; }
    .cta { display: inline-block; padding: 0.75rem 1.25rem; }
  </style>
  <main class="hero">
    <h1>Kuda Markup</h1>
    <p>Zero Virtual DOM. Zero client JavaScript by default.</p>
    <Link href="/docs" prefetch="hover" transition class="cta">Read Docs</Link>
    <img src="/hero.webp" alt="Kuda architecture diagram" />
  </main>
}
`

func compileFullApp(filename string, src []byte) (*kdm.Program, []kdm.Diagnostic, error) {
	return kdm.CompileEntry(filepath.Join("testdata", filename), src, nil)
}

func TestFullAppParseFormatCompileAndSSR(t *testing.T) {
	prog, diags, err := compileFullApp("app.kdm", []byte(fullAppKDM))
	if err != nil {
		t.Fatalf("Compile fullAppKDM failed: %v", err)
	}
	if kdm.HasErrors(diags) {
		t.Fatalf("unexpected error diagnostics:\n%s", kdm.RenderDiagnostics(diags))
	}
	if prog.Stats.Components != 3 || prog.Stats.Islands != 1 {
		t.Fatalf("unexpected stats: %+v", prog.Stats)
	}
	if !strings.Contains(prog.AllCSS, "#4f46e5") {
		t.Fatal("missing imported token style")
	}
	if !prog.Stats.HasManagedNav || !prog.Stats.HasCanvas {
		t.Fatalf("expected HasManagedNav and HasCanvas, got %+v", prog.Stats)
	}

	// Verify deterministic scoped CSS with [data-kd-s="<8hex>"] inside @layer components.
	layoutHash := prog.Components["Layout"].ScopeHash
	if len(layoutHash) != 8 {
		t.Fatalf("expected 8-hex scope hash, got %q", layoutHash)
	}
	if !strings.Contains(prog.AllCSS, `@layer components`) || !strings.Contains(prog.AllCSS, `[data-kd-s="`+layoutHash+`"]`) {
		t.Fatalf("scoped CSS missing @layer or scope hash: %s", prog.AllCSS)
	}

	// Verify bundle compilation produces < 2 KiB freestanding WASM32 + SRI sha384.
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatalf("CompileBundle failed: %v", err)
	}
	if len(bundle.Islands) != 1 {
		t.Fatalf("expected 1 island artifact, got %d", len(bundle.Islands))
	}
	art := bundle.Islands[0]
	if art.WasmBytes >= 2048 {
		t.Fatalf("island wasm exceeded 2 KiB budget: %d B", art.WasmBytes)
	}
	sum := sha512.Sum384(art.Wasm)
	wantSRI := "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
	if art.SRI != wantSRI {
		t.Fatalf("SRI mismatch: got %q want %q", art.SRI, wantSRI)
	}

	// Render full SSR document with dynamic props, slots, @if/@for/@match, and island metadata.
	var htmlBuf bytes.Buffer
	res, err := kdm.RenderPage(&htmlBuf, prog, "HomePage", kdm.Props{
		"title":  kdm.StrVal("Kuda Showcase"),
		"user":   kdm.StrVal(`Ada <script>alert(1)</script>`),
		"admin":  kdm.BoolVal(false),
		"status": kdm.VariantVal("Ready", kdm.StrVal("All systems nominal")),
		"items": kdm.ListVal(
			kdm.StructVal(map[string]kdm.Value{"id": kdm.StrVal("a1"), "name": kdm.StrVal("Zero-VDOM")}),
			kdm.StructVal(map[string]kdm.Value{"id": kdm.StrVal("b2"), "name": kdm.StrVal(`Plan 9 & "9P"`)}),
		),
		"initial": kdm.IntVal(7),
	}, kdm.PageOptions{
		Title:           "Kuda Showcase",
		ClientJSURL:     "/assets/counter.mjs",
		WasmURL:         "/assets/counter.wasm",
		WasmSRI:         art.SRI,
		ClientWasmBytes: art.WasmBytes,
	})
	if err != nil {
		t.Fatalf("RenderPage failed: %v", err)
	}
	html := htmlBuf.String()

	// Verify XSS escaping, slots, Link attrs, CanvasBoard, keyed @for, @if/@match, CSP, SRI.
	checks := []string{
		`<!doctype html><html lang="en">`,
		`<style nonce="` + res.StyleNonce + `">`,
		`data-kd-s="` + layoutHash + `"`,
		`<a data-kd-s="` + layoutHash + `" href="/about" data-kd-prefetch="hover" data-kd-view-transition>About</a>`,
		`<div data-kd-s="` + layoutHash + `" class="actions"><span class="badge">Live</span></div>`,
		`<canvas data-kd-canvas="1" data-kd-scene="hero" width="640" height="360"></canvas>`,
		`Member: Ada &lt;script&gt;alert(1)&lt;/script&gt;`,
		`<p class="status-ok">All systems nominal</p>`,
		`<li data-kd-key="a1" class="row">Zero-VDOM</li>`,
		`<li data-kd-key="b2" class="row">Plan 9 &amp; &quot;9P&quot;</li>`,
		`<div id="counter" data-kd-island="Counter"`,
		`<output data-kd-s="` + prog.Components["Counter"].ScopeHash + `" class="val">7</output>`,
		`Double: <span data-kd-b="1">14</span>`,
		`data-kd-wasm-sri="` + art.SRI + `"`,
		`data-kd-on-click="increment"`,
	}
	for _, want := range checks {
		if !strings.Contains(html, want) {
			t.Errorf("SSR HTML missing %q\nfull HTML:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Fatalf("XSS payload leaked unescaped into SSR HTML: %s", html)
	}
	if !strings.Contains(res.CSPHeader, "script-src 'nonce-"+res.ScriptNonce+"' 'wasm-unsafe-eval'") ||
		!strings.Contains(res.CSPHeader, "style-src 'nonce-"+res.StyleNonce+"'") {
		t.Fatalf("unexpected CSP header: %s", res.CSPHeader)
	}

	// Verify FormatKDM is deterministic and idempotent and re-compiles cleanly.
	formatted1, err := kdm.FormatKDM([]byte(fullAppKDM))
	if err != nil {
		t.Fatalf("FormatKDM pass 1 failed: %v", err)
	}
	formatted2, err := kdm.FormatKDM(formatted1)
	if err != nil {
		t.Fatalf("FormatKDM pass 2 failed: %v", err)
	}
	if !bytes.Equal(formatted1, formatted2) {
		t.Fatalf("FormatKDM is not idempotent:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", formatted1, formatted2)
	}
	if _, diags2, err2 := compileFullApp("formatted.kdm", formatted1); err2 != nil || kdm.HasErrors(diags2) {
		t.Fatalf("formatted output failed re-compile: %v", err2)
	}

	t.Logf("Counter island wasm=%d B, patchPath=%s, bindings=%+v, SRI=%s",
		art.WasmBytes, art.PatchPath, art.Bindings, art.SRI[:24]+"...")
}

func TestStaticPageEmitsZeroClientJSAndWasmBytes(t *testing.T) {
	prog, diags, err := kdm.Compile("static.kdm", []byte(pureStaticKDM))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile static failed: %v", err)
	}
	if !prog.Stats.ZeroClientJSByDef || prog.Stats.Islands != 0 {
		t.Fatalf("expected pure static program, got %+v", prog.Stats)
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatalf("CompileBundle static failed: %v", err)
	}
	if bundle.TotalClientWasmBytes != 0 || bundle.TotalClientJSBytes != 0 || len(bundle.Islands) != 0 {
		t.Fatalf("expected 0 client bytes for static page, got wasm=%d js=%d islands=%d",
			bundle.TotalClientWasmBytes, bundle.TotalClientJSBytes, len(bundle.Islands))
	}

	var buf bytes.Buffer
	res, err := kdm.RenderPage(&buf, prog, "StaticLanding", nil, kdm.PageOptions{
		Title:       "Static",
		ClientJSURL: "/assets/should-not-emit.js",
		WasmURL:     "/assets/should-not-emit.wasm",
	})
	if err != nil {
		t.Fatalf("RenderPage static failed: %v", err)
	}
	html := buf.String()
	if res.ClientJSBytes != 0 || res.ClientWasmBytes != 0 || res.HasIslands {
		t.Fatalf("expected 0 client bytes in PageResult, got %+v", res)
	}
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Fatalf("static page must emit ZERO <script> tags, got:\n%s", html)
	}
	if !strings.Contains(res.CSPHeader, "script-src 'none'") {
		t.Fatalf("static page CSP must enforce script-src 'none', got %s", res.CSPHeader)
	}
	if !strings.Contains(html, `data-kd-prefetch="hover" data-kd-view-transition`) {
		t.Fatalf("static Link progressive attributes missing: %s", html)
	}
	t.Logf("Static page html=%d B, client_js=0 B, client_wasm=0 B, csp=%s", res.HTMLBytes, res.CSPHeader)
}

func TestDynamicURLFailsClosedAtSSR(t *testing.T) {
	src := `package u
component LinkCard(url: str) {
  <a href={url}>Go</a>
}
`
	prog, _, err := kdm.Compile("link.kdm", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	var buf bytes.Buffer
	err = kdm.RenderSSR(&buf, prog, "LinkCard", kdm.Props{
		"url": kdm.StrVal("java\tscript:alert(1)"),
	}, nil)
	if err != nil {
		t.Fatalf("RenderSSR failed: %v", err)
	}
	if strings.Contains(strings.ToLower(buf.String()), "javascript") || strings.Contains(buf.String(), "href=") {
		t.Fatalf("unsafe dynamic URL leaked into SSR output: %s", buf.String())
	}
}

func TestIslandWasmExecutesLiveInNodeWithGSXMPatches(t *testing.T) {
	node := findNode(t)
	prog, diags, err := compileFullApp("app.kdm", []byte(fullAppKDM))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile failed: %v", err)
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatalf("CompileBundle failed: %v", err)
	}
	art := bundle.Islands[0]
	if art.WasmBytes >= 2048 {
		t.Fatalf("island wasm size %d B >= 2048 B", art.WasmBytes)
	}
	if art.Receipt == nil {
		t.Fatalf("expected non-nil build receipt")
	}

	tmpDir := t.TempDir()
	wasmPath := filepath.Join(tmpDir, "counter.wasm")
	if err := os.WriteFile(wasmPath, art.Wasm, 0o644); err != nil {
		t.Fatalf("write wasm: %v", err)
	}

	// Verify exact DOM binding paths generated by compiler match SSR HTML structure:
	// <div id="counter"><div class="counter"><output class="val">{count}</output><span class="dbl">Double: <span data-kd-b="1">{doubled}</span></span>...
	if len(art.Bindings) != 2 {
		t.Fatalf("expected 2 reactive bindings (count, doubled), got %+v", art.Bindings)
	}

	scriptPath := filepath.Join(tmpDir, "run.mjs")
	harness := `import fs from "node:fs";
const wasmBytes = fs.readFileSync(process.argv[2]);
const wantPatchPath = process.argv[3];
const wantPath0 = process.argv[4];
const wantPath1 = process.argv[5];

const td = new TextDecoder("utf-8", { ignoreBOM: true });
let mem = null;
let nextFid = 1;
const fids = new Map();
let openCount = 0;
let clunkCount = 0;
let lastFrame = null;
let lastPath = "";
let patchWrites = 0;

function decodeFrame(buf) {
  const dv = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
  if (buf.byteLength < 24) throw new Error("short GSXM frame: " + buf.byteLength);
  const magic = dv.getUint32(0, true);
  const ver = dv.getUint16(4, true);
  const op = dv.getUint16(6, true);
  const payLen = dv.getUint32(12, true);
  if (magic !== 0x4d585347) throw new Error("bad magic: 0x" + magic.toString(16));
  if (ver !== 1) throw new Error("bad version: " + ver);
  if (op !== 3) throw new Error("bad opcode: " + op);
  if (24 + payLen !== buf.byteLength) throw new Error("len mismatch: " + (24 + payLen) + " != " + buf.byteLength);

  let pos = 24;
  const rdStr = () => {
    const n = dv.getUint32(pos, true); pos += 4;
    const s = n === 0 ? "" : td.decode(new Uint8Array(buf.buffer, buf.byteOffset + pos, n));
    pos += n;
    return s;
  };
  const islandID = rdStr();
  const count = dv.getUint32(pos, true); pos += 4;
  const ops = [];
  for (let i = 0; i < count; i++) {
    const kind = buf[pos++];
    const path = rdStr();
    const tag = rdStr();
    const text = rdStr();
    const attr = rdStr();
    const cc = dv.getUint32(pos, true); pos += 4 + cc * 4;
    ops.push({ kind, path, tag, text, attr });
  }
  return { islandID, ops };
}

const { instance } = await WebAssembly.instantiate(wasmBytes, {
  p9: {
    open(ptr, len, mode) {
      const path = td.decode(new Uint8Array(mem.buffer, ptr, len));
      if (mode !== 1) throw new Error("expected least-privilege O_WRONLY (1), got " + mode);
      const fid = nextFid++;
      fids.set(fid, path);
      openCount++;
      return fid;
    },
    write(fid, ptr, len, off) {
      const path = fids.get(fid);
      if (!path) throw new Error("invalid fid " + fid);
      if (off !== 0) throw new Error("unexpected offset " + off);
      lastPath = path;
      lastFrame = new Uint8Array(mem.buffer, ptr, len).slice();
      patchWrites++;
      return len;
    },
    clunk(fid) {
      if (!fids.delete(fid)) throw new Error("double/unknown clunk " + fid);
      clunkCount++;
    },
  },
});

const ex = instance.exports;
mem = ex.memory;
const initialSP = ex.__kd_arena_sp.value;

function checkState(wantCount, label) {
  if (lastPath !== wantPatchPath) throw new Error(label + ": bad path " + lastPath + " != " + wantPatchPath);
  const f = decodeFrame(lastFrame);
  if (f.islandID !== "counter") throw new Error(label + ": bad islandID " + f.islandID);
  if (f.ops.length !== 2) throw new Error(label + ": expected 2 ops, got " + f.ops.length);
  const [p0, p1] = f.ops;
  if (p0.kind !== 0 || p0.path !== wantPath0 || p0.text !== String(wantCount)) {
    throw new Error(label + ": op0 mismatch " + JSON.stringify(p0));
  }
  if (p1.kind !== 0 || p1.path !== wantPath1 || p1.text !== String(wantCount * 2)) {
    throw new Error(label + ": op1 mismatch " + JSON.stringify(p1));
  }
}

if (ex.init(10n) !== 10n) throw new Error("init(10) failed");
checkState(10, "init(10)");
if (ex.increment() !== 11n) throw new Error("inc1 failed");
checkState(11, "inc1");
if (ex.increment() !== 12n) throw new Error("inc2 failed");
checkState(12, "inc2");
if (ex.decrement() !== 11n) throw new Error("dec1 failed");
checkState(11, "dec1");
if (ex.reset() !== 0n) throw new Error("reset failed");
checkState(0, "reset");
if (ex.init(-42n) !== -42n) throw new Error("init(-42) failed");
checkState(-42, "init(-42)");
if (ex.decrement() !== -43n) throw new Error("neg dec failed");
checkState(-43, "neg dec");
ex.reset();
for (let i = 0; i < 1000; i++) ex.increment();
checkState(1000, "stress1000");

if (openCount !== clunkCount || fids.size !== 0) {
  throw new Error("fid leak: open=" + openCount + " clunk=" + clunkCount + " live=" + fids.size);
}
if (ex.__kd_arena_sp.value !== initialSP) {
  throw new Error("arena SP drifted: " + ex.__kd_arena_sp.value + " vs " + initialSP);
}

console.log(JSON.stringify({
  wasm_bytes: wasmBytes.byteLength,
  patch_writes: patchWrites,
  open_count: openCount,
  clunk_count: clunkCount,
  arena_sp_restored: ex.__kd_arena_sp.value === initialSP,
  last_frame_bytes: lastFrame.byteLength,
  last_ops: decodeFrame(lastFrame).ops,
}));
`
	if err := os.WriteFile(scriptPath, []byte(harness), 0o644); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	cmd := exec.Command(node, scriptPath, wasmPath, art.PatchPath, art.Bindings[0].Path, art.Bindings[1].Path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Node execution failed: %v\n%s", err, string(out))
	}
	var report map[string]any
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("decode Node report: %v\nraw: %s", err, string(out))
	}
	t.Logf("Live Node WASM32 island verified: %s", strings.TrimSpace(string(out)))
}

func TestSecurityAndA11yDiagnostics(t *testing.T) {
	cases := []struct {
		name     string
		wantCode string
		src      string
	}{
		{
			name:     "KD6001_onclick",
			wantCode: "KD6001",
			src: `package s
component Bad() {
  <button onclick="alert(1)">Boom</button>
}`,
		},
		{
			name:     "KD6001_onerror",
			wantCode: "KD6001",
			src: `package s
component Bad() {
  <img src="/x.png" alt="x" onerror="alert(1)" />
}`,
		},
		{
			name:     "KD6002_script",
			wantCode: "KD6002",
			src: `package s
component Bad() {
  <div><script>alert(1)</script></div>
}`,
		},
		{
			name:     "KD6002_object",
			wantCode: "KD6002",
			src: `package s
component Bad() {
  <object data="/x.swf"></object>
}`,
		},
		{
			name:     "KD6002_iframe_srcdoc",
			wantCode: "KD6002",
			src: `package s
component Bad() {
  <iframe srcdoc="<script>alert(1)</script>"></iframe>
}`,
		},
		{
			name:     "KD6003_javascript_href",
			wantCode: "KD6003",
			src: `package s
component Bad() {
  <a href="javascript:alert(1)">Click</a>
}`,
		},
		{
			name:     "KD6003_obfuscated_tab_scheme",
			wantCode: "KD6003",
			src: `package s
component Bad() {
  <a href="java	script:alert(1)">Click</a>
}`,
		},
		{
			name:     "KD6003_html_entity_scheme",
			wantCode: "KD6003",
			src: `package s
component Bad() {
  <a href="&#x6a;avascript:alert(1)">Click</a>
}`,
		},
		{
			name:     "KD6003_data_html",
			wantCode: "KD6003",
			src: `package s
component Bad() {
  <a href="data:text/html,<script>alert(1)</script>">Click</a>
}`,
		},
		{
			name:     "KD6004_img_missing_alt",
			wantCode: "KD6004",
			src: `package s
component Bad() {
  <img src="/logo.png" />
}`,
		},
		{
			name:     "KD6004_button_missing_label",
			wantCode: "KD6004",
			src: `package s
component Bad() {
  <button type="button"></button>
}`,
		},
		{
			name:     "KD6004_island_for_missing_key",
			wantCode: "KD6004",
			src: `package s
@island component Bad(items: any) uses /dom/bad:rw {
  <ul>
    @for (item in items) {
      <li>{item}</li>
    }
  </ul>
}`,
		},
		{
			name:     "KD6005_css_js_url",
			wantCode: "KD6005",
			src: `package s
component Bad() {
  <style>
    .x { background: url(javascript:alert(1)); }
  </style>
  <div class="x">hi</div>
}`,
		},
		{
			name:     "KD6005_css_hex_escape_js",
			wantCode: "KD6005",
			src: `package s
component Bad() {
  <style>
    .x { background: url(\6a avascript:alert(1)); }
  </style>
  <div class="x">hi</div>
}`,
		},
		{
			name:     "KD6005_css_import",
			wantCode: "KD6005",
			src: `package s
component Bad() {
  <style>
    @import "https://evil.example/a.css";
  </style>
  <div>hi</div>
}`,
		},
		{
			name:     "KD6005_css_expression",
			wantCode: "KD6005",
			src: `package s
component Bad() {
  <style>
    .x { width: expression(alert(1)); }
  </style>
  <div class="x">hi</div>
}`,
		},
		{
			name:     "KD6005_css_unbalanced_brace",
			wantCode: "KD6005",
			src: `package s
component Bad() {
  <style>
    .x { color: red;
  </style>
  <div class="x">hi</div>
}`,
		},
		{
			name:     "KD6006_island_missing_dom_uses",
			wantCode: "KD6006",
			src: `package s
@island component Bad() {
  signal count: i64 = 0
  func inc() { count = count + 1 }
  <button @click={inc}>{count}</button>
}`,
		},
		{
			name:     "KD6006_handler_missing_nav_uses",
			wantCode: "KD6006",
			src: `package s
@island component Bad() uses /dom/bad:rw {
  func go() { nav.go("/next") }
  <button @click={go}>Next</button>
}`,
		},
		{
			name:     "KD6006_handler_undeclared_plan9_open",
			wantCode: "KD6006",
			src: `package s
@island component Bad() uses /dom/bad:rw {
  func peek() { plan9.open("/net/tcp", 1) }
  <button @click={peek}>Peek</button>
}`,
		},
		{
			name:     "KD6006_handler_missing_dom_uses",
			wantCode: "KD6006",
			src: `package s
@island component Bad() {
  func update() { dom.set_text("x", "y") }
  <button @click={update}>Update</button>
}`,
		},
		{
			name:     "KD6000_reject_legacy_fn",
			wantCode: "KD6000",
			src: `package s
@island component Bad() uses /dom/bad:rw {
  fn inc() { return }
  <button @click={inc}>Inc</button>
}`,
		},
		{
			name:     "KD6000_reject_legacy_let_mut",
			wantCode: "KD6000",
			src: `package s
@island component Bad() uses /dom/bad:rw {
  func inc() {
    let mut x: i64 = 1
    x = x + 1
  }
  <button @click={inc}>Inc</button>
}`,
		},
		{
			name:     "KD6000_reject_legacy_double_colon",
			wantCode: "KD6000",
			src: `package s
@island component Bad() uses /dom/bad:rw {
  func go() { nav::go("/next") }
  <button @click={go}>Next</button>
}`,
		},
		{
			name:     "KD6000_reject_legacy_pub_component",
			wantCode: "KD6000",
			src: `package s
pub component Bad() {
  <p>nope</p>
}`,
		},
		{
			name:     "KD6000_reject_legacy_pub_action",
			wantCode: "KD6000",
			src: `package s
pub @action func Save() uses /fs/notes:rw {
  return
}`,
		},
		{
			name:     "KD6000_reject_legacy_pub_func",
			wantCode: "KD6000",
			src: `package s
@island component Bad() uses /dom/bad:rw {
  pub func Inc() { return }
  <button @click={Inc}>Inc</button>
}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, diags, err := kdm.Compile(tc.name+".kdm", []byte(tc.src))
			if err == nil || prog != nil {
				t.Fatalf("expected compile rejection with %s, got prog=%v diags=%v", tc.wantCode, prog != nil, diags)
			}
			found := false
			for _, d := range diags {
				if d.Code == tc.wantCode {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected diagnostic %s, got:\n%s", tc.wantCode, kdm.RenderDiagnostics(diags))
			}
		})
	}
}
