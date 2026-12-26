package js

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func encodeBinStreamCmds(cmds []struct {
	op   uint8
	nk   uint8
	fid  uint32
	slot uint32
	key  string
	val  string
}, base uint32) ([]byte, int) {
	wordLen := 0
	for _, c := range cmds {
		switch c.op {
		case DomOpSetAttr:
			wordLen += 16
		case DomOpInsertNode:
			wordLen += 20
		case DomOpSetText, DomOpRemoveAttr:
			wordLen += 12
		}
	}
	var pool []byte
	addStr := func(s string) (uint32, uint32) {
		if len(s) == 0 {
			return 0, 0
		}
		off := base + uint32(wordLen+len(pool))
		pool = append(pool, s...)
		return off, uint32(len(s))
	}
	var out []byte
	for _, c := range cmds {
		switch c.op {
		case DomOpSetAttr:
			kp, kn := addStr(c.key)
			vp, vn := addStr(c.val)
			w0 := uint32(c.op) | ((kn & 0xff) << 8) | (vn << 16)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, c.fid)
			out = binary.LittleEndian.AppendUint32(out, kp)
			out = binary.LittleEndian.AppendUint32(out, vp)
		case DomOpInsertNode:
			lp, ln := addStr(c.val)
			w0 := uint32(c.op) | (uint32(c.nk) << 8) | (ln << 16)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, c.fid)
			out = binary.LittleEndian.AppendUint32(out, c.slot)
			out = binary.LittleEndian.AppendUint32(out, 0)
			out = binary.LittleEndian.AppendUint32(out, lp)
		}
	}
	out = append(out, pool...)
	return out, wordLen
}

func encodeGSXMSecTest(islandID string, patches []struct {
	kind uint8
	tag  string
	text string
	attr string
}) []byte {
	addStr := func(dst []byte, s string) []byte {
		dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
		return append(dst, s...)
	}
	var pay []byte
	pay = addStr(pay, islandID)
	pay = binary.LittleEndian.AppendUint32(pay, uint32(len(patches)))
	for _, p := range patches {
		pay = append(pay, p.kind)
		pay = addStr(pay, "")
		pay = addStr(pay, p.tag)
		pay = addStr(pay, p.text)
		pay = addStr(pay, p.attr)
		pay = binary.LittleEndian.AppendUint32(pay, 0)
	}
	out := make([]byte, 24+len(pay))
	binary.LittleEndian.PutUint32(out[0:4], 0x4d585347)
	binary.LittleEndian.PutUint16(out[4:6], 1)
	binary.LittleEndian.PutUint16(out[6:8], 3)
	binary.LittleEndian.PutUint32(out[8:12], 1)
	binary.LittleEndian.PutUint32(out[12:16], uint32(len(pay)))
	binary.LittleEndian.PutUint32(out[16:20], 0)
	binary.LittleEndian.PutUint32(out[20:24], 1)
	copy(out[24:], pay)
	return out
}

func TestHardenedCapBridgeAndNavLoaderSecurityInNode(t *testing.T) {
	nodeBin := findNode(t)

	// 1. Build module declaring /dom, /nav, /gpu and verify attest.AuditJS cleanliness.
	mod := ir.NewModule("sec_bridge")
	mod.Caps = []*ir.CapDecl{
		{Name: "dom", MountPath: "/dom"},
		{Name: "nav", MountPath: "/nav"},
		{Name: "gpu", MountPath: "/gpu"},
	}
	bridgeJS, err := EmitCapBridge(mod, true)
	if err != nil {
		t.Fatalf("EmitCapBridge: %v", err)
	}
	bridgeESM, err := EmitCapBridge(mod, false)
	if err != nil {
		t.Fatalf("EmitCapBridge unminified: %v", err)
	}
	navJS, err := EmitNavLoader(true)
	if err != nil {
		t.Fatalf("EmitNavLoader: %v", err)
	}
	navGz, err := GzipBest(navJS)
	if err != nil {
		t.Fatalf("GzipBest: %v", err)
	}
	t.Logf("Hardened sizes: nav_loader=%d B (%d B gz), cap_bridge=%d B", len(navJS), len(navGz), len(bridgeJS))
	if len(navJS) >= 2662 || len(navGz) >= 1331 {
		t.Fatalf("nav_loader exceeded Phase 7A budget (<2.6 KiB raw / <1.3 KiB gz): raw=%d gz=%d", len(navJS), len(navGz))
	}

	// Verify attest.AuditJS finds ZERO forbidden sinks in EmitCapBridge.
	auditBridge, err := attest.AuditJS(string(bridgeESM))
	if err != nil {
		t.Fatalf("attest.AuditJS(bridge): %v", err)
	}
	if !auditBridge.OK {
		t.Fatalf("attest.AuditJS rejected EmitCapBridge: %+v", auditBridge.Findings)
	}
	islPath := filepath.Join("..", "..", "examples", "gosx_island.kd")
	islSrc, err := os.ReadFile(islPath)
	if err != nil {
		t.Fatal(err)
	}
	islMod, _, err := frontend.Compile(islPath, islSrc)
	if err != nil {
		t.Fatal(err)
	}
	islBundle, err := EmitWithReceipt(islMod, Options{Minify: true, WasmBridge: true})
	if err != nil {
		t.Fatal(err)
	}
	auditIsl, err := attest.AuditJS(string(islBundle.JS))
	if err != nil {
		t.Fatalf("attest.AuditJS(gosx_island): %v", err)
	}
	if !auditIsl.OK {
		t.Fatalf("attest.AuditJS rejected gosx_island bridge: %+v", auditIsl.Findings)
	}

	// Prepare malicious binary DOM stream & GSXM patch frames.
	binAttacks, binCmdLen := encodeBinStreamCmds([]struct {
		op   uint8
		nk   uint8
		fid  uint32
		slot uint32
		key  string
		val  string
	}{
		{op: DomOpSetAttr, fid: 1, key: "onclick", val: "alert(1)"},
		{op: DomOpSetAttr, fid: 1, key: "ONERROR", val: "pwn()"},
		{op: DomOpSetAttr, fid: 1, key: "srcdoc", val: "<script>alert(1)</script>"},
		{op: DomOpSetAttr, fid: 1, key: "xmlns", val: "http://evil"},
		{op: DomOpSetAttr, fid: 1, key: "href", val: "javascript:alert(1)"},
		{op: DomOpSetAttr, fid: 1, key: "href", val: "java\tscript:alert(1)"},
		{op: DomOpSetAttr, fid: 1, key: "src", val: "data:text/html,<script>alert(1)</script>"},
		{op: DomOpSetAttr, fid: 1, key: "action", val: "vbscript:msgbox(1)"},
		{op: DomOpSetAttr, fid: 1, key: "href", val: "//evil.example/phish"},
		{op: DomOpSetAttr, fid: 1, key: "style", val: "background:url(javascript:alert(1))"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 2, val: "script"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 3, val: "iframe"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 4, val: "object"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 5, val: "embed"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 6, val: "base"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 7, val: "meta"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 8, val: "link"},
		// One SAFE mutation must still succeed!
		{op: DomOpSetAttr, fid: 1, key: "data-safe", val: "ok"},
		{op: DomOpSetAttr, fid: 1, key: "href", val: "https://kuda.example/docs"},
		{op: DomOpInsertNode, nk: DomNodeHTML, fid: 1, slot: 9, val: "span"},
	}, 0)

	gsxmAttacks := encodeGSXMSecTest("isl", []struct {
		kind uint8
		tag  string
		text string
		attr string
	}{
		{kind: 1, attr: "onclick", text: "alert(1)"},
		{kind: 1, attr: "href", text: "javascript:alert(1)"},
		{kind: 1, attr: "srcdoc", text: "<b>x</b>"},
		{kind: 3, tag: "script", text: "alert(1)"},
		{kind: 3, tag: "iframe", text: ""},
		{kind: 3, tag: "em", text: "safe"},
	})

	tmp := t.TempDir()
	mustWrite := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("bridge.mjs", bridgeJS)
	mustWrite("nav_loader.min.js", navJS)
	mustWrite("bin_attacks.bin", binAttacks)
	mustWrite("gsxm_attacks.bin", gsxmAttacks)

	runner := `
import fs from "node:fs";
import vm from "node:vm";
import assert from "node:assert/strict";
import { createCapBridge } from "./bridge.mjs";

// 0. Pollute Object.prototype BEFORE constructing bridge & nav_loader!
Object.prototype["/dom/secret"] = { path: "/dom/secret", mode: "ctl" };
Object.prototype.admin = true;
Object.prototype.href = "javascript:polluted()";
Object.prototype.allowedCaps = [{ path: "/", mode: "ctl" }];
Object.prototype.onclick = "pwn()";

const makeEl = (tag) => ({
  tagName: tag.toUpperCase(),
  nodeType: 1,
  attrs: new Map(),
  childNodes: [],
  parentNode: null,
  get firstElementChild() { return this.childNodes.find(c => c.nodeType === 1) || null; },
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; },
  setAttribute(k, v) { this.attrs.set(k, String(v)); },
  removeAttribute(k) { this.attrs.delete(k); },
  appendChild(c) { c.parentNode = this; this.childNodes.push(c); return c; },
  removeChild(c) { this.childNodes = this.childNodes.filter(x => x !== c); c.parentNode = null; },
  closest(sel) {
    if ((sel.includes("data-gosx-link") || sel.includes("data-kd-link")) && this.tagName === "A" && (this.attrs.has("data-gosx-link") || this.attrs.has("data-kd-link"))) return this;
    return this.parentNode?.closest?.(sel) || null;
  },
});

const rootEl = makeEl("div");
const islWrap = makeEl("div");
const islRoot = makeEl("div");
islWrap.appendChild(islRoot);
const mockDoc = {
  currentScript: makeEl("script"),
  getElementById: (id) => id === "isl" ? islWrap : null,
  createElement: (t) => makeEl(t),
  createElementNS: (_ns, t) => makeEl(t),
  createTextNode: (t) => ({ nodeType: 3, textContent: t }),
  addEventListener() {},
};

const mem = new WebAssembly.Memory({ initial: 1 });
const u8 = new Uint8Array(mem.buffer);
const bin = fs.readFileSync(new URL("./bin_attacks.bin", import.meta.url));
const gsxm = fs.readFileSync(new URL("./gsxm_attacks.bin", import.meta.url));
u8.set(bin, 0);
u8.set(gsxm, 4096);

// 1. Test runtime sink guards & frozen surface.
const openBridge = createCapBridge({ doc: mockDoc, memory: mem });
assert.equal(Object.isFrozen(openBridge), true);
assert.equal(Object.isFrozen(openBridge.imports), true);
assert.equal(Object.isFrozen(openBridge.imports.p9), true);
const rFid = openBridge.mountNode(rootEl);
assert.equal(rFid, 1);
openBridge.imports.p9_dom.write(rFid, 0, ` + intToStr(binCmdLen) + `);
openBridge.applyMailbox(gsxm);

// Verify ALL unsafe mutations were blocked while safe ones succeeded!
assert.equal(rootEl.attrs.get("data-safe"), "ok");
assert.equal(rootEl.attrs.get("href"), "https://kuda.example/docs");
for (const bad of ["onclick", "onerror", "srcdoc", "xmlns", "src", "action", "style"]) {
  assert.equal(rootEl.attrs.has(bad), false, "unsafe attr leaked: " + bad);
}
assert.equal(rootEl.childNodes.length, 1);
assert.equal(rootEl.childNodes[0].tagName, "SPAN");

assert.equal(islRoot.attrs.size, 0, "unsafe GSXM attrs must all be blocked");
assert.equal(islRoot.childNodes.length, 1);
assert.equal(islRoot.childNodes[0].tagName, "EM");
assert.ok(openBridge.stats().blockedSinks >= 22, "expected >=22 blockedSinks, got " + openBridge.stats().blockedSinks);

openBridge.imports.p9_dom.close(9); // inserted safe <span>
openBridge.imports.p9_dom.close(1);
assert.equal(openBridge.stats().activeHandles, 0);

// 2. Test enforced Plan 9 capability attenuation (and immunity to Object.prototype.allowedCaps!).
const te = new TextEncoder();
const writePath = (p, off) => { const b = te.encode(p); u8.set(b, off); return [off, b.byteLength]; };
const capBridge = createCapBridge({
  doc: mockDoc,
  memory: mem,
  allowedCaps: [
    { path: "/dom/counter", mode: "rw" },
    { path: "/dom/readonly", mode: "ro" },
  ],
});
const [p1, l1] = writePath("/dom/counter", 8192);
const fdCounter = capBridge.imports.p9.open(p1, l1, 2); // rw
assert.ok(fdCounter > 0, "expected /dom/counter rw allowed");
assert.equal(capBridge.imports.p9.write(fdCounter, 4096, gsxm.byteLength), 6);

const [p2, l2] = writePath("/dom/secret", 8300);
assert.equal(capBridge.imports.p9.open(p2, l2, 0), -13, "/dom/secret must return -EACCES (-13)");

const [p3, l3] = writePath("/dom/counter/../secret", 8400);
assert.equal(capBridge.imports.p9.open(p3, l3, 0), -13, "traversal must return -EACCES (-13)");

const [p4, l4] = writePath("/nav/url", 8500);
assert.equal(capBridge.imports.p9.open(p4, l4, 0), -13, "/nav/url must return -EACCES (-13)");

const [p5, l5] = writePath("/dom/readonly", 8600);
assert.equal(capBridge.imports.p9.open(p5, l5, 2), -13, "rw on ro cap must return -EACCES (-13)");
const fdRO = capBridge.imports.p9.open(p5, l5, 0); // ro succeeds
assert.ok(fdRO > 0);
assert.equal(capBridge.imports.p9.write(fdRO, 4096, gsxm.byteLength), -13, "write on ro fid must return -EACCES (-13)");

assert.ok(capBridge.stats().deniedCaps >= 5, "expected >=5 deniedCaps, got " + capBridge.stats().deniedCaps);
assert.equal(capBridge.imports.p9.clunk(fdCounter), 0);
assert.equal(capBridge.imports.p9.clunk(fdRO), 0);
assert.equal(capBridge.stats().activeHandles, 0);

// 3. Test nav_loader same-origin enforcement & prototype-pollution immunity.
const docListeners = new Map();
const navCalls = [];
const navDoc = {
  ...mockDoc,
  addEventListener: (k, fn) => { if (!docListeners.has(k)) docListeners.set(k, []); docListeners.get(k).push(fn); },
};
const navWin = {
  __gosx_boot: async () => ({
    navigate: (url) => navCalls.push(url),
    prefetch: (url) => navCalls.push("pre:" + url),
    submit: (url) => navCalls.push("sub:" + url),
  }),
};
const navCode = fs.readFileSync(new URL("./nav_loader.min.js", import.meta.url), "utf8");
vm.runInNewContext(navCode, {
  window: navWin,
  document: navDoc,
  location: { href: "https://kuda.local/", origin: "https://kuda.local", pathname: "/" },
  URL,
  FormData: class {},
});

const tryClick = (href) => {
  const a = makeEl("a");
  a.setAttribute("href", href);
  a.setAttribute("data-gosx-link", "");
  for (const fn of docListeners.get("click")) fn({ target: a, button: 0, preventDefault() {} });
};
for (const badHref of [
  "https://evil.example/steal",
  "//evil.example/steal",
  "//kuda.local/proto-rel",
  "\\\\evil.example/bs",
  "/\\evil.example/mix",
  "javascript:alert(1)",
  "java\tscript:alert(1)",
  "data:text/html,<script>alert(1)</script>",
]) {
  tryClick(badHref);
}
await new Promise(r => setImmediate(r));
assert.equal(navCalls.length, 0, "unsafe nav URLs must NOT trigger navigation: " + JSON.stringify(navCalls));

// Same-origin valid links MUST still work & prefetched must be a bounded Map (max 64 entries).
tryClick("/docs");
tryClick("https://kuda.local/about");
await new Promise(r => setImmediate(r));
assert.deepEqual(navCalls, ["https://kuda.local/docs", "https://kuda.local/about"]);
assert.equal(Object.prototype.toString.call(navWin.__gosx_nav.prefetched), "[object Map]");

// 4. Test prefetch="viewport" via IntersectionObserver, bounded 64-entry Map eviction, and prefers-reduced-motion.
let ioCb = null;
const observed = [];
const unobserved = [];
const vpAnchor = makeEl("a");
vpAnchor.setAttribute("href", "/vp-page");
vpAnchor.setAttribute("data-kd-link", "");
vpAnchor.setAttribute("data-kd-prefetch", "viewport");
const vtAnchor = makeEl("a");
vtAnchor.setAttribute("href", "/vt-page");
vtAnchor.setAttribute("data-kd-link", "");
vtAnchor.setAttribute("data-kd-view-transition", "");
vtAnchor.closest = (sel) => {
  if (sel.includes("data-kd-link")) return vtAnchor;
  if (sel.includes("view-transition")) return vtAnchor;
  return null;
};
vpAnchor.closest = (sel) => sel.includes("data-kd-link") ? vpAnchor : null;

let vtCalls = 0, reducedMotion = false;
const vpListeners = new Map();
const vpDoc = {
  ...mockDoc,
  startViewTransition: (cb) => { vtCalls++; return cb(); },
  querySelectorAll: (q) => q.includes('prefetch="viewport"') ? [vpAnchor] : [],
  addEventListener: (k, fn) => { if (!vpListeners.has(k)) vpListeners.set(k, []); vpListeners.get(k).push(fn); },
};
const vpCalls = [];
const vpWin = {
  matchMedia: () => ({ matches: reducedMotion }),
  __gosx_boot: async () => ({
    navigate: (url) => vpCalls.push("nav:" + url),
    prefetch: (url) => vpCalls.push("pre:" + url),
  }),
};
vm.runInNewContext(navCode, {
  window: vpWin,
  document: vpDoc,
  location: { href: "https://kuda.local/", origin: "https://kuda.local", pathname: "/" },
  URL,
  FormData: class {},
  IntersectionObserver: class {
    constructor(cb) { ioCb = cb; }
    observe(el) { observed.push(el); }
    unobserve(el) { unobserved.push(el); }
  },
});
assert.equal(observed.length, 1);
ioCb([{ target: vpAnchor, isIntersecting: true }]);
await new Promise(r => setImmediate(r));
assert.equal(unobserved.length, 1);
assert.equal(vpCalls.includes("pre:https://kuda.local/vp-page"), true);

// ViewTransition fires when reducedMotion=false, bypassed when reducedMotion=true!
for (const fn of vpListeners.get("click")) fn({ target: vtAnchor, button: 0, preventDefault() {} });
await new Promise(r => setImmediate(r));
assert.equal(vtCalls, 1);
reducedMotion = true;
for (const fn of vpListeners.get("click")) fn({ target: vtAnchor, button: 0, preventDefault() {} });
await new Promise(r => setImmediate(r));
assert.equal(vtCalls, 1, "startViewTransition must be bypassed when prefers-reduced-motion: reduce");

// Hover prefetch 70 unique URLs -> bounded Map evicts oldest to cap at 64!
for (let i = 0; i < 70; i++) {
  const a = makeEl("a");
  a.setAttribute("href", "/item/" + i);
  a.setAttribute("data-kd-link", "");
  a.closest = (sel) => sel.includes("data-kd-link") ? a : null;
  for (const fn of vpListeners.get("mouseover")) fn({ target: a });
}
await new Promise(r => setImmediate(r));
assert.equal(vpWin.__gosx_nav.prefetched.size, 64, "prefetch Map must be bounded at 64 entries");
assert.equal(vpWin.__gosx_nav.prefetched.has("https://kuda.local/vp-page"), false, "oldest entry should be evicted");

// 5. Test focus, selection-range, scroll & data-kd-persist preservation across partial DOM morphs.
const persistedOld = makeEl("audio");
persistedOld.setAttribute("data-kd-persist", "player");
persistedOld.id = "player-orig";
const persistedPlaceholder = makeEl("audio");
persistedPlaceholder.setAttribute("data-kd-persist", "player");
persistedPlaceholder.id = "player-new";
const focusInput = {
  id: "search",
  isConnected: true,
  selectionStart: 2,
  selectionEnd: 5,
  selectionDirection: "forward",
  focused: false,
  selRestored: null,
  focus() { this.focused = true; },
  setSelectionRange(a, b, d) { this.selRestored = [a, b, d]; },
};
let swapped = null, scrolled = null;
const morphContainer = {
  querySelectorAll: () => [persistedOld],
};
const morphParent = {
  replaceChild(next, prev) { swapped = [prev.id, next.id]; },
};
persistedPlaceholder.parentNode = morphParent;
const morphDoc = {
  ...mockDoc,
  activeElement: focusInput,
  getElementById: (id) => id === "search" ? focusInput : null,
};
const morphWin = {
  scrollX: 12,
  scrollY: 340,
  scrollTo(opts) { scrolled = opts; },
};
const morphBridge = createCapBridge({ doc: morphDoc, win: morphWin, memory: mem });
morphBridge.preserveMorph(morphContainer, () => {
  // Simulate partial DOM morph replacing container children with placeholder.
  morphContainer.querySelectorAll = () => [persistedPlaceholder];
  focusInput.focused = false;
});
assert.deepEqual(swapped, ["player-new", "player-orig"]);
assert.equal(focusInput.focused, true);
assert.deepEqual(focusInput.selRestored, [2, 5, "forward"]);
assert.deepEqual(scrolled, { top: 340, left: 12, behavior: "instant" });

// Clean up Object.prototype test pollution.
for (const k of ["/dom/secret", "admin", "href", "allowedCaps", "onclick"]) delete Object.prototype[k];
console.log("PHASE7A_JS_SECURITY_OK");
`
	mustWrite("run_sec.mjs", []byte(runner))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, nodeBin, filepath.Join(tmp, "run_sec.mjs")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PHASE7A_JS_SECURITY_OK") {
		t.Fatalf("Phase 7A browser security Node test failed: %v\n%s", err, string(out))
	}
}

func intToStr(n int) string {
	return string(appendInt(nil, n))
}

func appendInt(dst []byte, n int) []byte {
	if n == 0 {
		return append(dst, '0')
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return append(dst, buf[i:]...)
}
