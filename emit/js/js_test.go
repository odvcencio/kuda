package js

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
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

func TestNavLoaderBudgetsAndNodeExecution(t *testing.T) {
	navRaw, err := EmitNavLoader(true)
	if err != nil {
		t.Fatalf("EmitNavLoader failed: %v", err)
	}
	navGz, err := GzipBest(navRaw)
	if err != nil {
		t.Fatalf("GzipBest failed: %v", err)
	}
	t.Logf("nav_loader.min.js: raw=%d B (budget <2662 B), gzip=%d B (budget <1331 B)", len(navRaw), len(navGz))

	if len(navRaw) >= 2662 {
		t.Fatalf("nav_loader.min.js raw size %d B exceeded 2.6 KiB budget:\n%s", len(navRaw), string(navRaw))
	}
	if len(navGz) >= 1331 {
		t.Fatalf("nav_loader.min.js gzip size %d B exceeded 1.3 KiB budget:\n%s", len(navGz), string(navRaw))
	}
	if strings.Contains(string(navRaw), "gosx-nav-debug") || strings.Contains(string(navRaw), "unused_nav_debug_banner") {
		t.Fatalf("expected DCE to prune unused_nav_debug_banner from nav_loader.min.js")
	}

	nodeBin := findNode(t)
	tmp := t.TempDir()
	navPath := filepath.Join(tmp, "nav_loader.min.js")
	if err := os.WriteFile(navPath, navRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	// Syntax check
	if out, err := exec.Command(nodeBin, "--check", navPath).CombinedOutput(); err != nil {
		t.Fatalf("node --check nav_loader.min.js failed: %v\n%s\ncode:\n%s", err, string(out), string(navRaw))
	}

	harness := `
import assert from "node:assert/strict";
import fs from "node:fs";
import vm from "node:vm";

const navCode = fs.readFileSync(process.argv[2], "utf8");

class El {
  constructor(tag, doc) {
    this.nodeType = 1;
    this.localName = tag.toLowerCase();
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
    this.parentNode = null;
    this.childNodes = [];
    this.attrs = new Map();
    this.value = "";
  }
  get target() { return this.attrs.get("target") || ""; }
  get action() { return this.attrs.get("action") || this.ownerDocument.location.href; }
  setAttribute(k, v) { this.attrs.set(String(k), String(v)); }
  getAttribute(k) { const v = this.attrs.get(String(k)); return v === undefined ? null : v; }
  appendChild(c) { c.parentNode = this; this.childNodes.push(c); return c; }
  matches(sel) {
    if (sel.includes(",")) return sel.split(",").some((p) => this.matches(p.trim()));
    const b = sel.indexOf("[");
    if (b >= 0 && sel.endsWith("]")) {
      const t = sel.slice(0, b), a = sel.slice(b + 1, -1);
      if (t && t.toLowerCase() !== this.localName) return false;
      return this.attrs.has(a);
    }
    return this.localName === sel.toLowerCase();
  }
  closest(sel) {
    for (let cur = this; cur && cur.nodeType === 1; cur = cur.parentNode) {
      if (cur.matches(sel)) return cur;
    }
    return null;
  }
  dispatch(ev) {
    ev.target = ev.target || this;
    const ls = this.ownerDocument.listeners.get(ev.type) || [];
    for (const fn of ls) fn(ev);
  }
}

class MockFD {
  constructor(form) {
    this.m = new Map();
    for (const c of form.childNodes) {
      if (c.getAttribute("name")) this.m.set(c.getAttribute("name"), c.value);
    }
  }
  get(k) { return this.m.get(k); }
}

const loc = {
  _u: new URL("https://kuda.local/home"),
  get href() { return this._u.href; },
  set href(v) { this._u = new URL(v, this._u.href); },
  get origin() { return this._u.origin; },
  get protocol() { return this._u.protocol; },
  get pathname() { return this._u.pathname; },
  get hash() { return this._u.hash; },
};

const doc = {
  location: loc,
  listeners: new Map(),
  currentScript: null,
  vtCount: 0,
  createElement(t) { return new El(t, doc); },
  addEventListener(k, fn) {
    if (!doc.listeners.has(k)) doc.listeners.set(k, []);
    doc.listeners.get(k).push(fn);
  },
  startViewTransition(cb) { doc.vtCount++; return cb(); },
};
doc.documentElement = doc.createElement("html");
doc.body = doc.createElement("body");
doc.documentElement.appendChild(doc.body);

const scriptTag = doc.createElement("script");
scriptTag.setAttribute("data-gosx-runtime-url", "/gosx/cap_rt.js");
doc.currentScript = scriptTag;

let boots = 0;
const events = [];
const win = {
  document: doc, location: loc, URL, FormData: MockFD,
  __gosx_boot(url) {
    boots++;
    return Promise.resolve({
      prefetch(h, _a, cmd) { events.push(["prefetch", h, cmd]); },
      navigate(h, _a, cmd) { loc.href = h; events.push(["navigate", h, cmd]); },
      submit(h, fd, _f, cmd) { events.push(["submit", h, fd.get("q"), cmd]); },
    });
  },
};
win.window = win;

vm.runInNewContext(navCode, win);
assert.equal(boots, 0);

const a1 = doc.createElement("a");
a1.setAttribute("data-gosx-link", "");
a1.setAttribute("data-gosx-view-transition", "");
a1.setAttribute("href", "/docs");
const sp = doc.createElement("span");
a1.appendChild(sp);
doc.body.appendChild(a1);

const mkEv = (type, extra = {}) => ({
  type, button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false,
  defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, ...extra,
});

sp.dispatch(mkEv("mouseover"));
sp.dispatch(mkEv("mouseover")); // duplicate hover must deduplicate
await Promise.resolve(); await Promise.resolve();
assert.equal(boots, 1);
assert.equal(events.filter(e => e[0] === "prefetch").length, 1);

const metaClick = mkEv("click", { metaKey: true });
a1.dispatch(metaClick);
assert.equal(metaClick.defaultPrevented, false);

const navClick = mkEv("click");
a1.dispatch(navClick);
assert.equal(navClick.defaultPrevented, true);
await Promise.resolve(); await Promise.resolve();
assert.equal(doc.vtCount, 1);
assert.equal(loc.href, "https://kuda.local/docs");

const form = doc.createElement("form");
form.setAttribute("data-gosx-action", "/api/search");
form.setAttribute("data-gosx-view-transition", "");
const inp = doc.createElement("input");
inp.setAttribute("name", "q");
inp.value = "plan9";
form.appendChild(inp);
doc.body.appendChild(form);

const subEv = mkEv("submit");
form.dispatch(subEv);
assert.equal(subEv.defaultPrevented, true);
await Promise.resolve(); await Promise.resolve();
assert.equal(doc.vtCount, 2);
assert.deepEqual(events.find(e => e[0] === "submit"), ["submit", "https://kuda.local/api/search", "plan9", 3]);
`
	harnessPath := filepath.Join(tmp, "run_nav.mjs")
	if err := os.WriteFile(harnessPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(nodeBin, harnessPath, navPath).CombinedOutput(); err != nil {
		t.Fatalf("nav_loader Node test failed: %v\n%s", err, string(out))
	}
}

func TestCapBridgeDeadCapabilityPruning(t *testing.T) {
	domOnly := ir.NewModule("dom_only_island")
	domOnly.Funcs = []*ir.Func{
		{
			Name:       "render",
			ExportName: "render",
			Pub:        true,
			Targets:    ir.TargetWasm32,
			Uses:       []ir.UsesRow{{Path: "/dom/island", Mode: ir.CapWO}},
			Ret:        ir.TyI32,
		},
	}
	domBundle, err := EmitWithReceipt(domOnly, Options{Minify: true, WasmBridge: true})
	if err != nil {
		t.Fatalf("EmitWithReceipt domOnly: %v", err)
	}
	domStr := string(domBundle.JS)
	if !strings.Contains(domStr, "0x4d585347") {
		t.Fatalf("expected /dom capability bridge to include GSXMpatch applier")
	}
	if strings.Contains(domStr, "createRenderPipeline") || strings.Contains(domStr, "dispatchWorkgroups") {
		t.Fatalf("expected Dead-Capability Elimination to strip /gpu handlers from /dom-only module")
	}

	gpuOnly := ir.NewModule("gpu_only_kernel")
	gpuOnly.Funcs = []*ir.Func{
		{
			Name:       "step_gpu",
			ExportName: "step_gpu",
			Pub:        true,
			Targets:    ir.TargetWasm32,
			Uses:       []ir.UsesRow{{Path: "/gpu/buf", Mode: ir.CapWO}},
			Ret:        ir.TyI32,
		},
	}
	gpuBundle, err := EmitWithReceipt(gpuOnly, Options{Minify: true, WasmBridge: true})
	if err != nil {
		t.Fatalf("EmitWithReceipt gpuOnly: %v", err)
	}
	gpuStr := string(gpuBundle.JS)
	if !strings.Contains(gpuStr, "writeBuffer") {
		t.Fatalf("expected /gpu capability bridge to include zero-copy writeBuffer")
	}
	if strings.Contains(gpuStr, "0x4d585347") || strings.Contains(gpuStr, "createElementNS") {
		t.Fatalf("expected Dead-Capability Elimination to strip /dom handlers from /gpu-only module")
	}
}

// buildHermeticTestWasm constructs a self-contained freestanding wasm32 module in memory
// that exercises:
// 1. p9_dom.write 6-opcode binary patch stream (INSERT_NODE HTML+SVG, SET_TEXT, SET_ATTR, REMOVE_ATTR, REMOVE_NODE, ADD_LISTENER)
// 2. p9.open("/dom/island/c0/patches") + p9.write(24B GSXM 0x4d585347 patch frame) + p9.clunk
// 3. p9.open("/gpu/buf/0") + p9.write(zero-copy uniform upload) + p9_gpu.write(compute+render pass stream)
func buildHermeticTestWasm() []byte {
	var pool []byte
	addStr := func(s string) (uint32, uint32) {
		off := uint32(len(pool))
		pool = append(pool, []byte(s)...)
		return off, uint32(len(s))
	}
	pDiv, lDiv := addStr("div")
	pSpan, lSpan := addStr("span")
	pSvg, lSvg := addStr("svg")
	pBtn, lBtn := addStr("button")
	pClass, lClass := addStr("class")
	pActive, lActive := addStr("active")
	pStale, lStale := addStr("data-stale")
	pHello, lHello := addStr("hello-p9")
	pClicked, lClicked := addStr("clicked!")
	pDomPath, lDomPath := addStr("/dom/island/c0/patches")
	pGpuPath, lGpuPath := addStr("/gpu/buf/0")

	packW0 := func(op, b1, u16 uint32) uint32 {
		return (op & 0xff) | ((b1 & 0xff) << 8) | ((u16 & 0xffff) << 16)
	}
	putWords := func(dst []byte, ws ...uint32) []byte {
		for _, w := range ws {
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], w)
			dst = append(dst, b[:]...)
		}
		return dst
	}

	// 0x0200: 9-op binary /dom stream exercising all 6 opcodes
	const addrDomStream = 0x0200
	var domStream []byte
	domStream = putWords(domStream, packW0(DomOpInsertNode, DomNodeHTML, lDiv), 1, 10, 0, pDiv)
	domStream = putWords(domStream, packW0(DomOpSetAttr, lClass, lActive), 10, pClass, pActive)
	domStream = putWords(domStream, packW0(DomOpInsertNode, DomNodeHTML, lSpan), 10, 11, 0, pSpan)
	domStream = putWords(domStream, packW0(DomOpSetText, 0, lHello), 11, pHello)
	domStream = putWords(domStream, packW0(DomOpInsertNode, DomNodeSVG, lSvg), 10, 12, 0, pSvg)
	domStream = putWords(domStream, packW0(DomOpInsertNode, DomNodeHTML, lBtn), 10, 13, 0, pBtn)
	domStream = putWords(domStream, packW0(DomOpAddListener, 1, 1), 13, 77) // EVT_CLICK + preventDefault
	domStream = putWords(domStream, packW0(DomOpSetAttr, lStale, lActive), 10, pStale, pActive)
	domStream = putWords(domStream, packW0(DomOpRemoveAttr, lStale, 0), 10, pStale)

	// 0x0300: transient REMOVE_NODE(14) + INSERT_NODE(slot=0 -> recycles 14!) cycle
	const addrCycleInit = 0x0300
	var cycleInit []byte
	cycleInit = putWords(cycleInit, packW0(DomOpInsertNode, DomNodeHTML, lSpan), 10, 14, 0, pSpan)

	const addrCycleStep = 0x0340
	var cycleStep []byte
	cycleStep = putWords(cycleStep, packW0(DomOpRemoveNode, 0, 0), 14)
	cycleStep = putWords(cycleStep, packW0(DomOpInsertNode, DomNodeHTML, lSpan), 10, 0, 0, pSpan)

	// 0x0380: event response SET_TEXT(11, "clicked!")
	const addrEvtResp = 0x0380
	var evtResp []byte
	evtResp = putWords(evtResp, packW0(DomOpSetText, 0, lClicked), 11, pClicked)

	// 0x0400: 24-byte GSXM (0x4d585347, v1, opcode=3) patch mailbox targeting island "c0", path "0" -> "gsxm-ok"
	const addrGSXM = 0x0400
	var gsxmPay []byte
	appLP := func(b []byte, s string) []byte {
		var l [4]byte
		binary.LittleEndian.PutUint32(l[:], uint32(len(s)))
		b = append(b, l[:]...)
		return append(b, []byte(s)...)
	}
	gsxmPay = appLP(gsxmPay, "c0")
	gsxmPay = putWords(gsxmPay, 1) // 1 patch op
	gsxmPay = append(gsxmPay, 0)   // PatchKind::SetText (0)
	gsxmPay = appLP(gsxmPay, "0")  // path "0" (span at slot 11)
	gsxmPay = appLP(gsxmPay, "")   // tag
	gsxmPay = appLP(gsxmPay, "gsxm-42")
	gsxmPay = appLP(gsxmPay, "")   // attr
	gsxmPay = putWords(gsxmPay, 0) // 0 children
	var gsxmFrame []byte
	gsxmFrame = putWords(gsxmFrame, 0x4d585347, 1|(3<<16), 9, uint32(len(gsxmPay)), 0, 1)
	gsxmFrame = append(gsxmFrame, gsxmPay...)

	// 0x0500: 16-byte GPU uniform payload + 4-op GPU compute pass stream
	const addrUBO = 0x0500
	uboData := putWords(nil, 0x12345678, 0x9abcdef0, 42, 99)
	const addrGPUStream = 0x0540
	var gpuStream []byte
	gpuStream = putWords(gpuStream,
		packW0(GpuOpBeginComputePass, 0, 0),
		packW0(GpuOpDispatch, 0, 0), 32, 1, 1,
		packW0(GpuOpEndPass, 0, 0),
		packW0(GpuOpSubmit, 0, 0),
	)

	// Encode raw WASM binary
	uleb := func(dst []byte, v uint32) []byte {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if v == 0 {
				return append(dst, b)
			}
			dst = append(dst, b|0x80)
		}
	}
	sleb := func(dst []byte, v int64) []byte {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if (v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0) {
				return append(dst, b)
			}
			dst = append(dst, b|0x80)
		}
	}
	sec := func(dst []byte, id byte, p []byte) []byte {
		dst = append(dst, id)
		dst = uleb(dst, uint32(len(p)))
		return append(dst, p...)
	}
	wstr := func(dst []byte, s string) []byte {
		dst = uleb(dst, uint32(len(s)))
		return append(dst, []byte(s)...)
	}
	i32c := func(dst []byte, v int64) []byte { return sleb(append(dst, 0x41), v) }

	var wasm []byte
	wasm = append(wasm, 0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00)

	// Types: 0=(i32,i32,i32)->i32, 1=(i32,i32,i32,i32)->i32, 2=(i32)->i32, 3=()->i32, 4=(i32,i32,i32,i32,i32)->i32
	var tsec []byte
	tsec = uleb(tsec, 5)
	tsec = append(tsec, 0x60, 3, 0x7f, 0x7f, 0x7f, 1, 0x7f)
	tsec = append(tsec, 0x60, 4, 0x7f, 0x7f, 0x7f, 0x7f, 1, 0x7f)
	tsec = append(tsec, 0x60, 1, 0x7f, 1, 0x7f)
	tsec = append(tsec, 0x60, 0, 1, 0x7f)
	tsec = append(tsec, 0x60, 5, 0x7f, 0x7f, 0x7f, 0x7f, 0x7f, 1, 0x7f)
	wasm = sec(wasm, 1, tsec)

	// Imports: 0=p9_dom.write(0), 1=p9.open(0), 2=p9.write(1), 3=p9.clunk(2), 4=p9_gpu.write(0)
	var isec []byte
	isec = uleb(isec, 5)
	addImp := func(m, n string, ty byte) {
		isec = wstr(isec, m)
		isec = wstr(isec, n)
		isec = append(isec, 0x00, ty)
	}
	addImp("p9_dom", "write", 0)
	addImp("p9", "open", 0)
	addImp("p9", "write", 1)
	addImp("p9", "clunk", 2)
	addImp("p9_gpu", "write", 0)
	wasm = sec(wasm, 2, isec)

	// Functions: 5=boot_dom(3), 6=cycle_dom(3), 7=on_dom_event(4), 8=send_gsxm(3), 9=step_gpu(2)
	wasm = sec(wasm, 3, []byte{5, 3, 3, 4, 3, 2})
	// Memory: 1 page
	wasm = sec(wasm, 5, []byte{1, 0, 1})

	// Exports
	var esec []byte
	esec = uleb(esec, 6)
	addExp := func(n string, kind, idx byte) {
		esec = wstr(esec, n)
		esec = append(esec, kind, idx)
	}
	addExp("memory", 2, 0)
	addExp("boot_dom", 0, 5)
	addExp("cycle_dom", 0, 6)
	addExp("on_dom_event", 0, 7)
	addExp("send_gsxm", 0, 8)
	addExp("step_gpu", 0, 9)
	wasm = sec(wasm, 7, esec)

	var bodies [][]byte
	// 5: boot_dom() -> dom_write(1, addrDomStream, len) + dom_write(1, addrCycleInit, len)
	{
		var b []byte
		b = append(b, 0)
		b = i32c(b, 1)
		b = i32c(b, addrDomStream)
		b = i32c(b, int64(len(domStream)))
		b = append(b, 0x10, 0, 0x1a)
		b = i32c(b, 1)
		b = i32c(b, addrCycleInit)
		b = i32c(b, int64(len(cycleInit)))
		b = append(b, 0x10, 0, 0x0b)
		bodies = append(bodies, b)
	}
	// 6: cycle_dom() -> dom_write(1, addrCycleStep, len)
	{
		var b []byte
		b = append(b, 0)
		b = i32c(b, 1)
		b = i32c(b, addrCycleStep)
		b = i32c(b, int64(len(cycleStep)))
		b = append(b, 0x10, 0, 0x0b)
		bodies = append(bodies, b)
	}
	// 7: on_dom_event(fd,ev,hid,x,y) -> dom_write(1, addrEvtResp, len)
	{
		var b []byte
		b = append(b, 0)
		b = i32c(b, 1)
		b = i32c(b, addrEvtResp)
		b = i32c(b, int64(len(evtResp)))
		b = append(b, 0x10, 0, 0x0b)
		bodies = append(bodies, b)
	}
	// 8: send_gsxm() -> fid = p9.open(pDomPath, lDomPath, 1); n = p9.write(fid, addrGSXM, len, 0); p9.clunk(fid); return n
	{
		var b []byte
		b = append(b, 1, 2, 0x7f) // locals 0=fid, 1=n
		b = i32c(b, int64(pDomPath))
		b = i32c(b, int64(lDomPath))
		b = i32c(b, 1)
		b = append(b, 0x10, 1, 0x22, 0) // call p9.open, tee local 0
		b = i32c(b, addrGSXM)
		b = i32c(b, int64(len(gsxmFrame)))
		b = i32c(b, 0)
		b = append(b, 0x10, 2, 0x21, 1)       // call p9.write, set local 1
		b = append(b, 0x20, 0, 0x10, 3, 0x1a) // call p9.clunk(fid), drop
		b = append(b, 0x20, 1, 0x0b)          // return n
		bodies = append(bodies, b)
	}
	// 9: step_gpu(devFid) -> bfid = p9.open("/gpu/buf/0"); p9.write(bfid, addrUBO, 16, 0); p9.clunk(bfid); p9_gpu.write(devFid, addrGPUStream, len)
	{
		var b []byte
		b = append(b, 1, 1, 0x7f) // local 1=bfid
		b = i32c(b, int64(pGpuPath))
		b = i32c(b, int64(lGpuPath))
		b = i32c(b, 1)
		b = append(b, 0x10, 1, 0x22, 1) // call p9.open -> local 1
		b = i32c(b, addrUBO)
		b = i32c(b, 16)
		b = i32c(b, 0)
		b = append(b, 0x10, 2, 0x1a)          // p9.write
		b = append(b, 0x20, 1, 0x10, 3, 0x1a) // p9.clunk
		b = append(b, 0x20, 0)                // devFid
		b = i32c(b, addrGPUStream)
		b = i32c(b, int64(len(gpuStream)))
		b = append(b, 0x10, 4, 0x0b) // p9_gpu.write
		bodies = append(bodies, b)
	}

	var csec []byte
	csec = uleb(csec, uint32(len(bodies)))
	for _, bd := range bodies {
		csec = uleb(csec, uint32(len(bd)))
		csec = append(csec, bd...)
	}
	wasm = sec(wasm, 10, csec)

	type dseg struct {
		off  int64
		data []byte
	}
	segs := []dseg{
		{0, pool},
		{addrDomStream, domStream},
		{addrCycleInit, cycleInit},
		{addrCycleStep, cycleStep},
		{addrEvtResp, evtResp},
		{addrGSXM, gsxmFrame},
		{addrUBO, uboData},
		{addrGPUStream, gpuStream},
	}
	var dsec []byte
	dsec = uleb(dsec, uint32(len(segs)))
	for _, s := range segs {
		dsec = append(dsec, 0x00)
		dsec = i32c(dsec, s.off)
		dsec = append(dsec, 0x0b)
		dsec = uleb(dsec, uint32(len(s.data)))
		dsec = append(dsec, s.data...)
	}
	wasm = sec(wasm, 11, dsec)
	return wasm
}

func TestCapBridgeWasmBinaryStreamsAndGSXMMailboxInNode(t *testing.T) {
	bridgeBytes, err := EmitCapBridge(nil, true)
	if err != nil {
		t.Fatalf("EmitCapBridge: %v", err)
	}
	bridgeGz, err := GzipBest(bridgeBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("host_cap_bridge.min.js: raw=%d B, gzip=%d B", len(bridgeBytes), len(bridgeGz))

	wasmBytes := buildHermeticTestWasm()
	nodeBin := findNode(t)
	tmp := t.TempDir()
	bridgePath := filepath.Join(tmp, "bridge.mjs")
	wasmPath := filepath.Join(tmp, "client.wasm")
	if err := os.WriteFile(bridgePath, bridgeBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wasmPath, wasmBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	runner := `
import assert from "node:assert/strict";
import fs from "node:fs";
import { instantiateWasm } from "./bridge.mjs";

class NodeText {
  constructor(t) { this.nodeType = 3; this.data = t; this.parentNode = null; }
  get textContent() { return this.data; }
  set textContent(v) { this.data = String(v); }
}
class NodeEl {
  constructor(tag, ns, doc) {
    this.nodeType = 1; this.localName = tag; this.namespaceURI = ns; this.ownerDocument = doc;
    this.parentNode = null; this.childNodes = []; this.attrs = new Map(); this.listeners = new Map();
  }
  get firstElementChild() { return this.childNodes.find(c => c.nodeType === 1) || null; }
  get textContent() { return this.childNodes.map(c => c.textContent).join(""); }
  set textContent(v) { this.childNodes = v === "" ? [] : [new NodeText(v)]; }
  setAttribute(k, v) { this.attrs.set(k, String(v)); if (k === "id") this.ownerDocument.ids.set(String(v), this); }
  getAttribute(k) { return this.attrs.get(k) ?? null; }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { this.attrs.delete(k); }
  appendChild(c) { if (c.parentNode) c.parentNode.removeChild(c); c.parentNode = this; this.childNodes.push(c); return c; }
  insertBefore(c, r) { const i = this.childNodes.indexOf(r); if (i < 0) return this.appendChild(c); c.parentNode = this; this.childNodes.splice(i, 0, c); return c; }
  removeChild(c) { const i = this.childNodes.indexOf(c); if (i >= 0) { this.childNodes.splice(i, 1); c.parentNode = null; } return c; }
  addEventListener(k, fn) { if (!this.listeners.has(k)) this.listeners.set(k, []); this.listeners.get(k).push(fn); }
  removeEventListener(k, fn) { const a = this.listeners.get(k); if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } }
  click() { const ev = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } }; for (const fn of (this.listeners.get("click") || [])) fn(ev); return ev; }
}
const doc = {
  ids: new Map(),
  createElement(t) { return new NodeEl(t, "http://www.w3.org/1999/xhtml", doc); },
  createElementNS(ns, t) { return new NodeEl(t, ns, doc); },
  createTextNode(t) { return new NodeText(t); },
  getElementById(id) { return doc.ids.get(id) || null; },
};
const rootWrap = doc.createElement("div");
rootWrap.setAttribute("id", "c0");

let gpuWrites = 0, lastWord0 = 0, dispatches = 0, submits = 0;
const ubo0 = { kind: "GPUBuffer" };
const gpuDevice = {
  createCommandEncoder() {
    return {
      beginComputePass() { return { dispatchWorkgroups(x) { dispatches += x; }, end() {} }; },
      finish() { return {}; },
    };
  },
  queue: {
    writeBuffer(buf, dstOff, rawBuf, ptr, len) {
      assert.equal(buf, ubo0);
      assert.ok(rawBuf instanceof ArrayBuffer, "writeBuffer must be zero-copy ArrayBuffer");
      assert.equal(len, 16);
      gpuWrites++;
      lastWord0 = new Uint32Array(rawBuf, ptr, 1)[0];
    },
    submit(cmds) { submits += cmds.length; },
  },
};

const wasmBytes = fs.readFileSync(process.argv[2]);
const { raw, bridge } = await instantiateWasm(wasmBytes, { doc, gpuDevice, gpuBuffers: [ubo0] });

// Mount rootWrap as Fid 1
assert.equal(bridge.mountNode(rootWrap), 1);
raw.boot_dom();

const card = bridge.get(10);
const span = bridge.get(11);
const svg = bridge.get(12);
const btn = bridge.get(13);
assert.equal(card.getAttribute("class"), "active");
assert.equal(card.hasAttribute("data-stale"), false);
assert.equal(span.textContent, "hello-p9");
assert.equal(svg.namespaceURI, "http://www.w3.org/2000/svg");

// Event listener callback into WASM
const ev = btn.click();
assert.equal(ev.defaultPrevented, true);
assert.equal(span.textContent, "clicked!");

// 1,000 REMOVE_NODE + INSERT_NODE cycles must leak ZERO Fid handles
const s0 = bridge.stats().slabSize;
for (let i = 0; i < 1000; i++) raw.cycle_dom();
assert.equal(bridge.stats().slabSize, s0, "Fid slab must recycle descriptors in O(1)");

// 24-byte GSXM (0x4d585347) patch mailbox over Plan 9 p9.open/write/clunk!
assert.equal(raw.send_gsxm(), 1);
assert.equal(span.textContent, "gsxm-42");

// Zero-copy WebGPU uniform upload + binary compute pass submission!
const devFid = bridge.mountGPU(gpuDevice, [ubo0]);
assert.equal(raw.step_gpu(devFid), 4);
assert.equal(gpuWrites, 1);
assert.equal(lastWord0, 0x12345678);
assert.equal(dispatches, 32);
assert.equal(submits, 1);
`
	runnerPath := filepath.Join(tmp, "runner.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(nodeBin, runnerPath, wasmPath).CombinedOutput(); err != nil {
		t.Fatalf("CapBridge WASM Node test failed: %v\n%s", err, string(out))
	}
}

func TestTargetJSMIRLanguageConstructsInNode(t *testing.T) {
	// Build a pure @target(js) ir.Module testing:
	// - LIFO Defer order
	// - ArenaBlock + little-endian MemStore/MemLoad (24B GSXM wire header)
	// - ForRange + Switch + MakeEnum/TagOf + SimdOp (vec4f dot)
	mod := ir.NewModule("js_lang_semantics")

	// Global 0: deferLog (number accumulator: d = d*10 + step)
	mod.Globals = []*ir.Global{
		{ID: 0, Name: "defer_acc", Type: ir.TyI32, Targets: ir.TargetJS},
	}

	// fn test_defer_arena() -> u32
	fnTest := &ir.Func{
		Name:       "test_defer_arena",
		ExportName: "test_defer_arena",
		Pub:        true,
		Targets:    ir.TargetJS,
		Locals: []ir.Local{
			{ID: 0, Name: "ar", Type: ir.TyArena},
			{ID: 1, Name: "sum", Type: ir.TyU32},
			{ID: 2, Name: "i", Type: ir.TyU32},
			{ID: 3, Name: "v", Type: ir.TyVec4f},
		},
		Ret: ir.TyU32,
		Body: []ir.Stmt{
			&ir.GlobalSet{GlobalID: 0, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
			// Two defers: first pushed runs second (acc = acc*10 + 1), second pushed runs first (acc = acc*10 + 2) -> final defer_acc == 21!
			&ir.Defer{Body: []ir.Stmt{
				&ir.GlobalSet{GlobalID: 0, Val: &ir.Binary{
					Op: "+", Ty: ir.TyI32,
					Left:  &ir.Binary{Op: "*", Ty: ir.TyI32, Left: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 10}},
					Right: &ir.ConstInt{Ty: ir.TyI32, Val: 1},
				}},
			}},
			&ir.Defer{Body: []ir.Stmt{
				&ir.GlobalSet{GlobalID: 0, Val: &ir.Binary{
					Op: "+", Ty: ir.TyI32,
					Left:  &ir.Binary{Op: "*", Ty: ir.TyI32, Left: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 10}},
					Right: &ir.ConstInt{Ty: ir.TyI32, Val: 2},
				}},
			}},
			// Scoped ArenaBlock writing & reading 0x4d585347 ("GSXM") in little-endian memory
			&ir.ArenaBlock{
				LocalID:  0,
				Name:     "frame",
				Capacity: &ir.ConstInt{Ty: ir.TyU32, Val: 256},
				Body: []ir.Stmt{
					&ir.MemStore{
						Kind:   ir.TypeU32LE,
						Addr:   &ir.ConstInt{Ty: ir.TyU32, Val: 4096},
						Offset: 0,
						Val:    &ir.ConstInt{Ty: ir.TyU32, Val: 0x4d585347},
					},
					&ir.LocalSet{
						LocalID: 1,
						Val:     &ir.MemLoad{Kind: ir.TypeU32LE, Addr: &ir.ConstInt{Ty: ir.TyU32, Val: 4096}, Offset: 0, Ty: ir.TyU32},
					},
				},
			},
			// ForRange 1..=4 adding i (sum += 10)
			&ir.ForRange{
				ItemID:    2,
				Start:     &ir.ConstInt{Ty: ir.TyU32, Val: 1},
				End:       &ir.ConstInt{Ty: ir.TyU32, Val: 4},
				Inclusive: true,
				Body: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 1,
						Val:     &ir.Binary{Op: "+", Ty: ir.TyU32, Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
					},
				},
			},
			// SimdOp vec4f dot([1,2,3,4], [2,2,2,2]) == 20 -> sum += 20
			&ir.LocalSet{
				LocalID: 3,
				Val: &ir.SimdOp{
					Op: "make4",
					Args: []ir.Expr{
						&ir.ConstFloat{Ty: ir.TyF32, Val: 1},
						&ir.ConstFloat{Ty: ir.TyF32, Val: 2},
						&ir.ConstFloat{Ty: ir.TyF32, Val: 3},
						&ir.ConstFloat{Ty: ir.TyF32, Val: 4},
					},
					Ty: ir.TyVec4f,
				},
			},
			&ir.LocalSet{
				LocalID: 1,
				Val: &ir.Binary{
					Op:   "+",
					Ty:   ir.TyU32,
					Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32},
					Right: &ir.Cast{
						DstTy: ir.TyU32,
						Src: &ir.SimdOp{
							Op: "dot",
							Args: []ir.Expr{
								&ir.LocalGet{LocalID: 3, Ty: ir.TyVec4f},
								&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 2}}, Ty: ir.TyVec4f},
							},
							Ty: ir.TyF32,
						},
					},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}},
		},
	}

	fnGetDefer := &ir.Func{
		Name:       "get_defer_acc",
		ExportName: "get_defer_acc",
		Pub:        true,
		Targets:    ir.TargetJS,
		Ret:        ir.TyI32,
		Body:       []ir.Stmt{&ir.Return{Val: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyI32}}},
	}

	mod.Funcs = []*ir.Func{fnTest, fnGetDefer}

	bundle, err := EmitWithReceipt(mod, Options{Minify: true})
	if err != nil {
		t.Fatalf("EmitWithReceipt: %v", err)
	}
	if bundle.Receipt == nil || bundle.Receipt.Target != "js" {
		t.Fatalf("expected populated js Receipt")
	}

	nodeBin := findNode(t)
	tmp := t.TempDir()
	modPath := filepath.Join(tmp, "sem.mjs")
	if err := os.WriteFile(modPath, bundle.JS, 0o644); err != nil {
		t.Fatal(err)
	}
	checkJS := `
import assert from "node:assert/strict";
import { test_defer_arena, get_defer_acc } from "./sem.mjs";
assert.equal(test_defer_arena(), (0x4d585347 + 10 + 20) >>> 0);
assert.equal(get_defer_acc(), 21, "LIFO defer order must execute second defer then first defer");
`
	runPath := filepath.Join(tmp, "run_sem.mjs")
	if err := os.WriteFile(runPath, []byte(checkJS), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(nodeBin, runPath).CombinedOutput(); err != nil {
		t.Fatalf("MIR semantics Node test failed: %v\n%s\nJS:\n%s", err, string(out), string(bundle.JS))
	}
}

func TestFrontendCompileDualTargetIslandLCInNode(t *testing.T) {
	// End-to-end `.kd` source -> frontend.Compile -> js.EmitWithReceipt -> Node execution!
	const src = `pkg gosx_dual_island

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

@target(js)
@export("format_route")
func format_route(base: str, slug: str) -> str {
	return base + "/" + slug;
}

@target(js)
@export("compute_badge")
func compute_badge(n: u32) -> u32 {
	var acc: u32 = 0;
	for i in 1..=n {
		acc = acc + i;
	}
	return acc;
}

@target(wasm32)
@export("island_mount")
func island_mount() -> !void uses /dom:rw, /nav:ctl {
	let fd: Fid = plan9.open("/dom/island/counter", OpenMode.ReadWrite)?;
	let _ = plan9.write(&fd, b"hello")?;
	plan9.clunk(fd);
}
`
	mod, diags, err := frontend.Compile("gosx_dual_island.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v (diags=%+v)", err, diags)
	}

	bundle, err := EmitWithReceipt(mod, Options{
		Minify:     true,
		WasmBridge: true,
	})
	if err != nil {
		t.Fatalf("EmitWithReceipt: %v", err)
	}

	jsStr := string(bundle.JS)
	// Linear memory must NOT be allocated for string-only @target(js) functions even though mod.Data holds string literals
	if strings.Contains(jsStr, "new ArrayBuffer(") {
		t.Fatalf("unexpected 64 KiB ArrayBuffer allocation for pure JS functions:\n%s", jsStr)
	}
	// /dom and /nav must be synthesized; /gpu was never declared in `uses` so WebGPU bridge must be dead-capability-pruned!
	if !strings.Contains(jsStr, "p9_dom") || !strings.Contains(jsStr, "p9_nav") {
		t.Fatalf("expected p9_dom and p9_nav in synthesized bridge")
	}
	if strings.Contains(jsStr, "createRenderPipeline") || strings.Contains(jsStr, "beginRenderPass") {
		t.Fatalf("unused /gpu capability was NOT pruned from frontend-compiled dual-target module")
	}

	nodeBin := findNode(t)
	tmp := t.TempDir()
	modPath := filepath.Join(tmp, "dual.mjs")
	if err := os.WriteFile(modPath, bundle.JS, 0o644); err != nil {
		t.Fatal(err)
	}
	checkJS := `
import assert from "node:assert/strict";
import { format_route, compute_badge, createCapBridge } from "./dual.mjs";
assert.equal(format_route("/docs", "plan9"), "/docs/plan9");
assert.equal(compute_badge(5), 15);
assert.equal(typeof createCapBridge, "function");
`
	runPath := filepath.Join(tmp, "run_dual.mjs")
	if err := os.WriteFile(runPath, []byte(checkJS), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(nodeBin, runPath).CombinedOutput(); err != nil {
		t.Fatalf("dual-target .kd Node execution failed: %v\n%s\nJS:\n%s", err, string(out), jsStr)
	}
}

func TestF32OverflowInNode(t *testing.T) {
	const src = `pkg rounding
@target(js)
@export("positive")
func positive() -> f32 { return 4.0e38f32 }
@target(js)
@export("negative")
func negative() -> f32 { return -4.0e38f32 }
@target(js)
@export("subtract")
func subtract() -> f32 { return 4.0e38f32 - 4.0e38f32 }
`
	mod, diags, err := frontend.Compile("rounding.kd", []byte(src))
	if err != nil {
		t.Fatalf("compile: %v (%+v)", err, diags)
	}
	node := findNode(t)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := Emit(mod, Options{})
		if err != nil {
			t.Fatal(err)
		}
		const check = `
if (positive() !== Infinity || negative() !== -Infinity || !Number.isNaN(subtract())) {
    throw new Error("incorrect f32 overflow")
}
`
		if out, err := exec.Command(node, "--input-type=module", "-e", string(code)+check).CombinedOutput(); err != nil {
			t.Fatalf("optimized=%t: %v\n%s\n%s", optimize, err, out, code)
		}
	}
}
