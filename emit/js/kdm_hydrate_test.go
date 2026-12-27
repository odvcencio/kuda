package js

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
)

func TestKDMHydratorBudgetsAuditAndLiveCheckoutWasmInNode(t *testing.T) {
	nodeBin := findNode(t)

	// 1. Emit raw + minified hydrator and enforce byte & attest.AuditJS gates.
	raw, min, err := EmitKDMHydrator()
	if err != nil {
		t.Fatalf("EmitKDMHydrator: %v", err)
	}
	gz, err := GzipBest([]byte(min))
	if err != nil {
		t.Fatalf("GzipBest: %v", err)
	}
	t.Logf("kdm_hydrate.min.js: raw=%d B (budget <1800 B), gzip=%d B (budget <900 B)", len(min), len(gz))
	if len(min) >= 1800 {
		t.Fatalf("kdm_hydrate minified raw size %d B exceeded 1800 B budget:\n%s", len(min), min)
	}
	if len(gz) >= 900 {
		t.Fatalf("kdm_hydrate minified gzip size %d B exceeded 900 B budget:\n%s", len(gz), min)
	}
	for label, src := range map[string]string{"raw": raw, "min": min} {
		aud, aErr := attest.AuditJS(src)
		if aErr != nil {
			t.Fatalf("attest.AuditJS(%s): %v", label, aErr)
		}
		if !aud.OK {
			t.Fatalf("attest.AuditJS(%s) failed: %+v", label, aud.Findings)
		}
	}

	// 2. Compile REAL Checkout .kdm @island to freestanding WASM32 binary.
	const checkoutKDM = `package shop;

@island pub component Checkout() uses /dom/checkout:rw {
  signal step: i64 = 0;
  signal items: i64 = 1;
  signal locked: bool = false;
  derived total_cents: i64 = items * 1500;

  func add_item() {
    items = items + 1
  }

  func submit() {
    if (!locked && step == 0 && items > 0) {
      locked = true
      step = 1
    }
  }

  func on_ok() {
    if (step == 1) {
      locked = false
      step = 2
    }
  }

  <div class="checkout">
    <output class="step">{step}</output>
    <span class="items">{items}</span>
    <span class="total">{total_cents}</span>
    <span class="locked">{locked}</span>
    <button type="button" @click={add_item}>Add</button>
    <button type="button" @click={submit}>Pay</button>
    <button type="button" @click={on_ok}>Confirm</button>
  </div>
}
`
	prog, diags, err := kdm.Compile("checkout.kdm", []byte(checkoutKDM))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("kdm.Compile failed: %v\n%s", err, kdm.RenderDiagnostics(diags))
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil || len(bundle.Islands) != 1 {
		t.Fatalf("kdm.CompileBundle failed: %v (islands=%d)", err, len(bundle.Islands))
	}
	isl := bundle.Islands[0]
	t.Logf("Real Checkout.wasm: %d B, patchPath=%s, bindings=%+v", isl.WasmBytes, isl.PatchPath, isl.Bindings)

	// 3. Emit hardened cap_bridge matching /dom/checkout:rw.
	mod := ir.NewModule("checkout_host")
	mod.Caps = []*ir.CapDecl{{Name: "dom", MountPath: "/dom/checkout"}}
	bridgeJS, err := EmitCapBridge(mod, true)
	if err != nil {
		t.Fatalf("EmitCapBridge: %v", err)
	}

	tmp := t.TempDir()
	mustWrite := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("kdm_hydrate.mjs", []byte(min))
	mustWrite("cap_bridge.mjs", bridgeJS)
	mustWrite("checkout.wasm", isl.Wasm)

	runner := `
import fs from "node:fs";
import assert from "node:assert/strict";
import { createCapBridge } from "./cap_bridge.mjs";
import { hydrateKDM } from "./kdm_hydrate.mjs";

const innerHTMLCalls = [];
class El {
  constructor(tag, text = "") {
    this.tagName = tag.toUpperCase();
    this.nodeType = 1;
    this.attrs = new Map();
    this.childNodes = [];
    this.parentNode = null;
    this.listeners = new Map();
    this._text = text;
  }
  get id() { return this.attrs.get("id") || ""; }
  get textContent() { return this._text; }
  set textContent(v) { this._text = String(v); }
  get innerHTML() { innerHTMLCalls.push("get"); return ""; }
  set innerHTML(v) { innerHTMLCalls.push("set:" + v); throw new Error("innerHTML MUST NEVER be called"); }
  get firstElementChild() { return this.childNodes.find(c => c.nodeType === 1) || null; }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  setAttribute(k, v) { this.attrs.set(k, String(v)); }
  removeAttribute(k) { this.attrs.delete(k); }
  appendChild(c) { c.parentNode = this; this.childNodes.push(c); return c; }
  addEventListener(ev, fn) { if (!this.listeners.has(ev)) this.listeners.set(ev, []); this.listeners.get(ev).push(fn); }
  removeEventListener(ev, fn) { const a = this.listeners.get(ev); if (a) this.listeners.set(ev, a.filter(f => f !== fn)); }
  click() { for (const fn of (this.listeners.get("click") || [])) fn({ preventDefault() {} }); }
  querySelectorAll(sel) {
    const out = [];
    const match = (n) => {
      if (sel.startsWith("[") && sel.endsWith("]")) return n.attrs.has(sel.slice(1, -1));
      return false;
    };
    const walk = (n) => {
      for (const c of n.childNodes) {
        if (c.nodeType === 1) {
          if (match(c)) out.push(c);
          walk(c);
        }
      }
    };
    walk(this);
    return out;
  }
}

// Mirror exact Checkout SSR DOM structure:
// <div id="checkout" data-kd-island="Checkout" data-kd-wasm="/assets/checkout.wasm" data-kd-persist="checkout">
//   <div class="checkout"> [0]output(step) [1]span(items) [2]span(total) [3]span(locked) buttons...
const islandWrap = new El("div");
islandWrap.setAttribute("id", "checkout");
islandWrap.setAttribute("data-kd-island", "Checkout");
islandWrap.setAttribute("data-kd-wasm", "/assets/checkout.wasm");
islandWrap.setAttribute("data-kd-persist", "checkout");
const rootDiv = new El("div");
const stepOut = new El("output", "0");
const itemsSpan = new El("span", "1");
const totalSpan = new El("span", "1500");
const lockedSpan = new El("span", "false");
const btnAdd = new El("button", "Add");
btnAdd.setAttribute("data-kd-on-click", "add_item");
const btnPay = new El("button", "Pay");
btnPay.setAttribute("data-kd-on-click", "submit");
const btnOk = new El("button", "Confirm");
btnOk.setAttribute("data-kd-on-click", "on_ok");
for (const c of [stepOut, itemsSpan, totalSpan, lockedSpan, btnAdd, btnPay, btnOk]) rootDiv.appendChild(c);
islandWrap.appendChild(rootDiv);

// Cross-origin malicious island MUST be ignored by same-origin check!
const evilWrap = new El("div");
evilWrap.setAttribute("id", "evil");
evilWrap.setAttribute("data-kd-island", "Evil");
evilWrap.setAttribute("data-kd-wasm", "https://evil.example/pwn.wasm");

const doc = new El("doc");
doc.appendChild(islandWrap);
doc.appendChild(evilWrap);
doc.getElementById = (id) => id === "checkout" ? islandWrap : null;

const wasmBytes = fs.readFileSync(new URL("./checkout.wasm", import.meta.url));
const fetchedURLs = [];
const fetchFn = async (url) => {
  fetchedURLs.push(url);
  return { ok: true, arrayBuffer: async () => wasmBytes.buffer.slice(wasmBytes.byteOffset, wasmBytes.byteOffset + wasmBytes.byteLength) };
};

// Prototype pollution must NOT hijack handler lookup or cap checks!
Object.prototype.constructor_evil = () => { throw new Error("polluted"); };
Object.prototype.allowedCaps = [{ path: "/", mode: "ctl" }];

const hydrated = await hydrateKDM({
  root: doc,
  createBridge: createCapBridge,
  fetchFn,
  baseHref: "https://kuda.local/",
});
assert.equal(hydrated.length, 1, "only same-origin Checkout island should hydrate");
assert.deepEqual(fetchedURLs, ["https://kuda.local/assets/checkout.wasm"]);

// Re-hydrating after partial nav swap must skip already-hydrated data-kd-persist island (no duplicate listeners)!
const hydratedAgain = await hydrateKDM({
  root: doc,
  createBridge: createCapBridge,
  fetchFn,
  baseHref: "https://kuda.local/",
});
assert.equal(hydratedAgain.length, 0);

// Dispatch real click sequence: add_item -> submit -> on_ok!
btnAdd.click();
assert.equal(itemsSpan.textContent, "2");
assert.equal(totalSpan.textContent, "3000");
assert.equal(stepOut.textContent, "0");

btnPay.click();
assert.equal(stepOut.textContent, "1");
assert.equal(lockedSpan.textContent, "true");

btnOk.click();
assert.equal(stepOut.textContent, "2");
assert.equal(lockedSpan.textContent, "false");
assert.equal(itemsSpan.textContent, "2");

assert.equal(innerHTMLCalls.length, 0, "innerHTML must NEVER be touched");
const st = hydrated[0].bridge.stats();
assert.equal(st.activeHandles, 0, "zero leaked Fid handles");
assert.equal(st.blockedSinks, 0, "zero blocked sinks on valid Checkout patches");
assert.equal(st.deniedCaps, 0, "zero denied caps on authorized /dom/checkout");

delete Object.prototype.constructor_evil;
delete Object.prototype.allowedCaps;
console.log("KDM_HYDRATE_LIVE_OK");
`
	mustWrite("run_hydrate.mjs", []byte(runner))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, nodeBin, filepath.Join(tmp, "run_hydrate.mjs")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "KDM_HYDRATE_LIVE_OK") {
		t.Fatalf("live KDM hydration Node test failed: %v\n%s\nMIN:\n%s", err, string(out), min)
	}
}
