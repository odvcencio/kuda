package kdm_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

const verifiedCheckoutKDM = `package shop

@island pub component Checkout() uses /dom/checkout:rw {
  signal step: i64 = 0
  signal items: i64 = 1
  signal locked: bool = false
  derived total_cents: i64 = items * 1500
  derived can_submit: bool = step == 0 && items > 0 && !locked

  @invariant(step >= 0 && step <= 3)
  @invariant(items >= 0 && items <= 5)
  @invariant(step != 1 || locked)
  @invariant(step != 2 || items > 0)
  @eventually(step == 0 || step == 2 || step == 3)
  @fair(on_ok)
  @fair(on_err)

  @requires(step == 0 && items < 5)
  @ensures(items == old(items) + 1)
  func add_item() {
    items = items + 1
  }

  @requires(step == 0 && items > 0)
  @ensures(items == old(items) - 1)
  func remove_item() {
    items = items - 1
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

  func on_err() {
    if (step == 1) {
      locked = false
      step = 3
    }
  }

  func retry() {
    if (step == 3) {
      locked = false
      step = 0
    }
  }

  func reset() {
    if (step == 2) {
      locked = false
      items = 1
      step = 0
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
`

func TestVerifiedCheckoutProofTLA_LeanAndNodeWasmParity(t *testing.T) {
	prog, diags, err := kdm.Compile("checkout.kdm", []byte(verifiedCheckoutKDM))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile Checkout failed: %v\n%s", err, kdm.RenderDiagnostics(diags))
	}

	// Verify FormatKDM preserves @invariant, @eventually, @fair, @requires, @ensures, if/else idempotently.
	fmt1, err := kdm.FormatKDM([]byte(verifiedCheckoutKDM))
	if err != nil {
		t.Fatalf("FormatKDM pass 1: %v", err)
	}
	fmt2, err := kdm.FormatKDM(fmt1)
	if err != nil {
		t.Fatalf("FormatKDM pass 2: %v", err)
	}
	if !bytes.Equal(fmt1, fmt2) {
		t.Fatalf("FormatKDM not idempotent:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", fmt1, fmt2)
	}
	for _, want := range []string{"@invariant(", "@eventually(", "@fair(on_ok)", "@requires(", "@ensures(", "old(items)", "if (!locked && step == 0 && items > 0) {"} {
		if !strings.Contains(string(fmt1), want) {
			t.Errorf("formatted Checkout missing %q:\n%s", want, fmt1)
		}
	}

	// Compile freestanding < 2 KiB WASM32 bundle first so receipt binds WASM SHA-256 & SRI.
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatalf("CompileBundle Checkout failed: %v", err)
	}
	if len(bundle.Islands) != 1 {
		t.Fatalf("expected 1 island, got %d", len(bundle.Islands))
	}
	art := bundle.Islands[0]
	if art.WasmBytes >= 2048 {
		t.Fatalf("Checkout wasm exceeded 2 KiB budget: %d B", art.WasmBytes)
	}

	// Run full 5-part formal verification.
	rep := kdm.VerifyProgram(prog, []byte(verifiedCheckoutKDM), kdm.VerifyOptions{
		WasmArtifacts: map[string]*kdm.IslandArtifact{"Checkout": art},
	})
	if !rep.Verified {
		t.Fatalf("expected Checkout VERIFIED=true, got diagnostics:\n%s\ncounterexamples=%+v",
			kdm.RenderDiagnostics(rep.Diagnostics), rep.Components[0].Counterexamples)
	}
	cp := rep.Components[0]
	if !cp.DAG.Valid || !cp.Exhausted {
		t.Fatalf("expected valid DAG & exhausted BFS, got DAG=%+v exhausted=%v", cp.DAG, cp.Exhausted)
	}
	if len(cp.InvariantsProven) != 4 || len(cp.EnsuresProven) != 2 || len(cp.LivenessProven) != 1 {
		t.Fatalf("unexpected proven counts: inv=%d ens=%d live=%d",
			len(cp.InvariantsProven), len(cp.EnsuresProven), len(cp.LivenessProven))
	}
	if len(cp.DeadHandlers) != 0 {
		t.Fatalf("expected 0 dead handlers, got %v", cp.DeadHandlers)
	}
	if !strings.Contains(cp.TLA, "---- MODULE Checkout ----") || !strings.Contains(cp.TLACFG, "INVARIANT") {
		t.Fatalf("unexpected TLA+ output:\n%s\n---\n%s", cp.TLA, cp.TLACFG)
	}
	if !cp.LeanCSTValid {
		t.Fatalf("Lean 4 CST validation failed: %s\nLean source:\n%s", cp.LeanCSTError, cp.Lean)
	}
	if !strings.Contains(cp.Lean, "≠") {
		t.Fatalf("expected Lean 4 propositional inequality ≠ in emitted Lean source:\n%s", cp.Lean)
	}

	// Verify deterministic .kdmproof.json receipt sealing.
	receiptBytes1, err := kdm.MarshalProofReceipt(cp.Receipt)
	if err != nil {
		t.Fatalf("MarshalProofReceipt: %v", err)
	}
	rep2 := kdm.VerifyProgram(prog, []byte(verifiedCheckoutKDM), kdm.VerifyOptions{
		WasmArtifacts: map[string]*kdm.IslandArtifact{"Checkout": art},
	})
	receiptBytes2, err := kdm.MarshalProofReceipt(rep2.Components[0].Receipt)
	if err != nil {
		t.Fatalf("MarshalProofReceipt 2: %v", err)
	}
	if !bytes.Equal(receiptBytes1, receiptBytes2) {
		t.Fatalf("proof receipt JSON is not deterministic:\n%s\nvs\n%s", receiptBytes1, receiptBytes2)
	}
	if cp.Receipt.FormatVersion != "kdmproof/v1" || cp.Receipt.WasmSHA256 == "" || cp.Receipt.WasmSRI != art.SRI {
		t.Fatalf("incomplete receipt: %+v", cp.Receipt)
	}

	// Verify live Node WASM32 execution matches the formally verified state machine 100%!
	node := findNode(t)
	tmpDir := t.TempDir()
	wasmPath := filepath.Join(tmpDir, "checkout.wasm")
	if err := os.WriteFile(wasmPath, art.Wasm, 0o644); err != nil {
		t.Fatalf("write wasm: %v", err)
	}
	scriptPath := filepath.Join(tmpDir, "run_checkout.mjs")
	harness := `import fs from "node:fs";
const wasmBytes = fs.readFileSync(process.argv[2]);
const wantPatchPath = process.argv[3];
const td = new TextDecoder("utf-8", { ignoreBOM: true });
let mem = null, nextFid = 1, openCount = 0, clunkCount = 0, lastFrame = null, lastPath = "";
const fids = new Map();
function decodeOps(buf) {
  const dv = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
  if (dv.getUint32(0, true) !== 0x4d585347 || dv.getUint16(4, true) !== 1 || dv.getUint16(6, true) !== 3) {
    throw new Error("bad GSXM header");
  }
  let pos = 24;
  const rdStr = () => { const n = dv.getUint32(pos, true); pos += 4; const s = n === 0 ? "" : td.decode(new Uint8Array(buf.buffer, buf.byteOffset + pos, n)); pos += n; return s; };
  const islandID = rdStr();
  const count = dv.getUint32(pos, true); pos += 4;
  const ops = [];
  for (let i = 0; i < count; i++) {
    const kind = buf[pos++];
    const path = rdStr(); rdStr();
    const text = rdStr(); rdStr();
    const cc = dv.getUint32(pos, true); pos += 4 + cc * 4;
    ops.push({ kind, path, text });
  }
  return { islandID, ops };
}
const { instance } = await WebAssembly.instantiate(wasmBytes, {
  p9: {
    open(ptr, len, mode) {
      const p = td.decode(new Uint8Array(mem.buffer, ptr, len));
      if (mode !== 1) throw new Error("bad mode " + mode);
      const fid = nextFid++; fids.set(fid, p); openCount++; return fid;
    },
    write(fid, ptr, len, off) {
      lastPath = fids.get(fid);
      lastFrame = new Uint8Array(mem.buffer, ptr, len).slice();
      return len;
    },
    clunk(fid) {
      if (!fids.delete(fid)) throw new Error("bad clunk " + fid);
      clunkCount++;
    },
  },
});
const ex = instance.exports;
mem = ex.memory;
const sp0 = ex.__kd_arena_sp.value;
const expect = (label, wantStep, wantItems, wantTotal, wantLocked) => {
  if (lastPath !== wantPatchPath) throw new Error(label + ": path " + lastPath);
  const f = decodeOps(lastFrame);
  if (f.islandID !== "checkout") throw new Error(label + ": island " + f.islandID);
  const got = f.ops.map(o => o.text);
  const want = [String(wantStep), String(wantItems), String(wantTotal), String(wantLocked)];
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    throw new Error(label + ": got " + JSON.stringify(got) + " want " + JSON.stringify(want));
  }
};
ex.add_item(); expect("add_item", 0, 2, 3000, false);
ex.submit(); expect("submit", 1, 2, 3000, true);
ex.submit(); expect("double_submit_blocked", 1, 2, 3000, true);
ex.on_err(); expect("on_err", 3, 2, 3000, false);
ex.retry(); expect("retry", 0, 2, 3000, false);
ex.submit(); expect("resubmit", 1, 2, 3000, true);
ex.on_ok(); expect("on_ok", 2, 2, 3000, false);
ex.reset(); expect("reset", 0, 1, 1500, false);
if (openCount !== clunkCount || fids.size !== 0) throw new Error("fid leak");
if (ex.__kd_arena_sp.value !== sp0) throw new Error("arena drift");
console.log(JSON.stringify({ wasm_bytes: wasmBytes.byteLength, opens: openCount, clunks: clunkCount, arena_ok: true }));
`
	if err := os.WriteFile(scriptPath, []byte(harness), 0o644); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	out, err := exec.Command(node, scriptPath, wasmPath, art.PatchPath).CombinedOutput()
	if err != nil {
		t.Fatalf("Checkout Node execution failed: %v\n%s", err, string(out))
	}
	var stats map[string]any
	if err := json.Unmarshal(out, &stats); err != nil {
		t.Fatalf("parse Node output: %v\n%s", err, string(out))
	}
	t.Logf("Checkout VERIFIED: states=%d edges=%d dag_depth=%d wasm=%d B lean_cst=%v lean_sha=%s tla_sha=%s node=%s",
		cp.StatesExplored, cp.TransitionsExplored, cp.DAG.MaxDepth, art.WasmBytes,
		cp.LeanCSTValid, cp.LeanSHA256, cp.TLASHA256[:12], strings.TrimSpace(string(out)))
}

func TestVerifyCatchesEmptyCartCheckoutSafetyBug(t *testing.T) {
	// Drop `items > 0` guard in submit(): empty cart reaches Done(2) and violates `step != 2 || items > 0`.
	buggy := strings.Replace(verifiedCheckoutKDM, "if (!locked && step == 0 && items > 0)", "if (!locked && step == 0)", 1)
	prog, diags, err := kdm.Compile("buggy_checkout.kdm", []byte(buggy))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile buggy checkout: %v", err)
	}
	rep := kdm.VerifyProgram(prog, []byte(buggy))
	if rep.Verified {
		t.Fatalf("expected VerifyProgram to CATCH empty-cart checkout bug!")
	}
	cp := rep.Components[0]
	if len(cp.Counterexamples) == 0 || cp.Counterexamples[0].Kind != "invariant" {
		t.Fatalf("expected invariant counterexample, got %+v", cp.Counterexamples)
	}
	ce := cp.Counterexamples[0]
	wantTrace := []string{"init", "remove_item", "submit", "on_ok"}
	if !reflect.DeepEqual(ce.Steps, wantTrace) {
		t.Fatalf("counterexample trace mismatch: got %v want %v", ce.Steps, wantTrace)
	}
	if !hasDiagCode(cp.Diagnostics, "KD6008") {
		t.Fatalf("expected KD6008 diagnostic, got %+v", cp.Diagnostics)
	}
	t.Logf("Caught empty-cart bug: trace=%v state=%v msg=%s", ce.Steps, ce.State, ce.Message)
}

func TestVerifyCatchesStuckSpinnerLivenessBug(t *testing.T) {
	// Remove on_ok and on_err exits out of Paying(1) -> stuck spinner violates @eventually!
	src := `package shop
@island pub component StuckSpinner() uses /dom/spinner:rw {
  signal step: i64 = 0
  signal tick: i64 = 0
  signal locked: bool = false

  @invariant(step >= 0 && step <= 1)
  @invariant(tick >= 0 && tick <= 1)
  @eventually(step == 0)

  func submit() {
    if (step == 0) {
      locked = true
      step = 1
    }
  }

  func poll() {
    if (step == 1) {
      tick = 1 - tick
    }
  }

  <output>{step}</output>
}
`
	prog, diags, err := kdm.Compile("stuck.kdm", []byte(src))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile stuck spinner: %v", err)
	}
	rep := kdm.VerifyProgram(prog, []byte(src))
	if rep.Verified {
		t.Fatalf("expected VerifyProgram to CATCH stuck-spinner liveness bug!")
	}
	cp := rep.Components[0]
	if len(cp.Counterexamples) == 0 || cp.Counterexamples[0].Kind != "liveness" {
		t.Fatalf("expected liveness counterexample, got %+v", cp.Counterexamples)
	}
	ce := cp.Counterexamples[0]
	if len(ce.LassoCycle) == 0 {
		t.Fatalf("expected non-empty lasso cycle, got %+v", ce)
	}
	if !hasDiagCode(cp.Diagnostics, "KD6008") {
		t.Fatalf("expected KD6008 diagnostic, got %+v", cp.Diagnostics)
	}
	t.Logf("Caught stuck-spinner livelock: stem=%v cycle=%v msg=%s", ce.LassoStem, ce.LassoCycle, ce.Message)
}

func TestVerifyCatchesDeadEndStuckSpinner(t *testing.T) {
	// Zero exiting edges out of Paying(1) (deadlock/stutter stuck spinner).
	src := `package shop
@island pub component DeadEndSpinner() uses /dom/spinner:rw {
  signal step: i64 = 0
  @invariant(step >= 0 && step <= 1)
  @eventually(step == 0)
  func submit() {
    if (step == 0) {
      step = 1
    }
  }
  <output>{step}</output>
}
`
	prog, _, err := kdm.Compile("deadend.kdm", []byte(src))
	if err != nil {
		t.Fatalf("Compile deadend spinner: %v", err)
	}
	rep := kdm.VerifyProgram(prog, []byte(src))
	if rep.Verified {
		t.Fatalf("expected dead-end spinner to fail liveness")
	}
	ce := rep.Components[0].Counterexamples[0]
	if ce.Kind != "liveness" || len(ce.LassoCycle) == 0 {
		t.Fatalf("expected liveness stutter lasso, got %+v", ce)
	}
	t.Logf("Caught dead-end stuck spinner: stem=%v cycle=%v", ce.LassoStem, ce.LassoCycle)
}

func TestVerifyCatchesCyclicDerivedDAG_KD6007(t *testing.T) {
	src := `package cyc
@island component Cyclic() uses /dom/cyc:rw {
  signal x: i64 = 0
  derived a: i64 = b + 1
  derived b: i64 = a + 1
  <output>{a}</output>
}
`
	prog, diags, err := kdm.Compile("cyclic.kdm", []byte(src))
	if err == nil || prog != nil {
		t.Fatalf("expected Compile to reject cyclic derived DAG with KD6007")
	}
	if !hasDiagCode(diags, "KD6007") {
		t.Fatalf("expected KD6007, got:\n%s", kdm.RenderDiagnostics(diags))
	}
	if hasDiagCode(diags, "KD6000") {
		t.Fatalf("unexpected parse error KD6000 alongside KD6007:\n%s", kdm.RenderDiagnostics(diags))
	}
	// Also verify direct VerifyFile reports KD6007.
	file, _ := kdm.Parse("cyclic.kdm", []byte(src))
	rep := kdm.VerifyFile(file, []byte(src))
	if rep.Verified || !hasDiagCode(rep.Diagnostics, "KD6007") {
		t.Fatalf("expected VerifyFile KD6007, got %+v", rep)
	}
	t.Logf("Caught cyclic DAG: %s", kdm.RenderDiagnostics(diags))
}

func TestVerifyCatchesEnsuresOldPostconditionBug(t *testing.T) {
	src := `package post
@island component BadInc() uses /dom/badinc:rw {
  signal count: i64 = 0
  @invariant(count >= 0 && count <= 10)
  @requires(count < 8)
  @ensures(count == old(count) + 1)
  func inc() {
    count = count + 2
  }
  <output>{count}</output>
}
`
	prog, diags, err := kdm.Compile("badinc.kdm", []byte(src))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile badinc: %v", err)
	}
	rep := kdm.VerifyProgram(prog, []byte(src))
	if rep.Verified {
		t.Fatalf("expected VerifyProgram to catch @ensures old(count) violation")
	}
	cp := rep.Components[0]
	if len(cp.Counterexamples) == 0 || cp.Counterexamples[0].Kind != "ensures" {
		t.Fatalf("expected ensures counterexample, got %+v", cp.Counterexamples)
	}
	if !hasDiagCode(cp.Diagnostics, "KD6008") {
		t.Fatalf("expected KD6008, got %+v", cp.Diagnostics)
	}
	t.Logf("Caught @ensures violation: steps=%v msg=%s", cp.Counterexamples[0].Steps, cp.Counterexamples[0].Message)
}

func TestWave21GuardVarFallibleAndNoSemicolons(t *testing.T) {
	src := `package app.ui

pub @action func save(name: str) ! uses /fs/notes:rw {
  guard name != "" else {
    return
  }
  fs.write_file("/fs/notes/latest", name)
}

@island pub component Guarded() uses /dom/guarded:rw {
  signal step: i64 = 0
  @invariant(step >= 0 && step <= 1)

  func advance() {
    var next: i64
    let delta: i64 = 1
    guard step == 0 else {
      return
    }
    next = step + delta
    step = next
  }

  <output>{step}</output>
}
`
	prog, diags, err := kdm.Compile("wave21.kdm", []byte(src))
	if err != nil || kdm.HasErrors(diags) {
		t.Fatalf("Compile wave21 failed: %v\n%s", err, kdm.RenderDiagnostics(diags))
	}
	if _, err := kdm.CompileBundle(prog); err != nil {
		t.Fatalf("CompileBundle wave21 failed: %v", err)
	}
	rep := kdm.VerifyProgram(prog, []byte(src))
	if !rep.Verified {
		t.Fatalf("VerifyProgram wave21 failed:\n%s", kdm.RenderDiagnostics(rep.Diagnostics))
	}
	f1, err := kdm.FormatKDM([]byte(src))
	if err != nil {
		t.Fatalf("FormatKDM pass 1: %v", err)
	}
	f2, err := kdm.FormatKDM(f1)
	if err != nil {
		t.Fatalf("FormatKDM pass 2: %v", err)
	}
	if !bytes.Equal(f1, f2) {
		t.Fatalf("FormatKDM not idempotent:\n%s\n---\n%s", f1, f2)
	}
	out := string(f1)
	for _, want := range []string{
		"package app.ui",
		"pub @action func save(name: str) ! uses /fs/notes:rw {",
		"var next: i64\n",
		"let delta: i64 = 1\n",
		"guard step == 0 else {",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("FormatKDM missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, ";") || strings.Contains(out, "let mut") || strings.Contains(out, "::") {
		t.Fatalf("FormatKDM emitted legacy syntax or semicolon:\n%s", out)
	}
}

func TestKdmDoesNotImportGrammarCatalog(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" {
			t.Fatalf("kdm must NOT import the root gotreesitter/grammars catalog!")
		}
	}
}

func hasDiagCode(diags []kdm.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}
