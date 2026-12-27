package sci

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	c23emit "github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
)

const testGradKudaSource = `pkg grad_demo

@grad
pub fn rosenbrock(x: f64, y: f64) -> f64 {
    let t1: f64 = y - x * x;
    let t2: f64 = 1.0 - x;
    return 100.0 * t1 * t1 + t2 * t2;
}

@grad
pub fn logreg_loss(w: []f64, x: []f64, bias: f64, target: f64) -> f64 {
    let mut z: f64 = bias;
    for i in 0..w.len {
        z = z + w[i] * x[i];
    }
    let p: f64 = math::sigmoid(z);
    let reg: f64 = math::sin(bias) * 0.25;
    return 0.0 - (target * math::log(p) + (1.0 - target) * math::log(1.0 - p)) + reg;
}

@grad
pub fn mlp2_scalar(x: f64, w1: f64, b1: f64, w2: f64, b2: f64, target: f64) -> f64 {
    let h: f64 = math::tanh(w1 * x + b1);
    let pred: f64 = w2 * h + b2;
    let diff: f64 = pred - target;
    return diff * diff;
}

@grad
pub fn piecewise_loss(x: f64, y: f64) -> f64 {
    let r: f64 = math::relu(x - 0.2);
    let a: f64 = math::abs(y + 0.3);
    if x > y {
        return math::sqrt(r * r + 1.0) + a * 2.0;
    } else {
        return math::cos(x) + math::exp(y * 0.5);
    }
}

@grad
pub fn unroll_tanh4(w: []f64, x: []f64, target: f64) -> f64 {
    let mut h: f64 = 0.0;
    for i in 0..4 {
        h = math::tanh(h + w[i] * x[i]);
    }
    let d: f64 = h - target;
    return d * d;
}

pub fn impure_clock_fn(x: f64) -> f64 uses /clock:ro {
    let _ = clock::mono();
    return x * x;
}
`

func findNode26() string {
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

func TestGradMIRRejectsImpureAndNonFloat(t *testing.T) {
	mod, diags, err := frontend.Compile("grad_demo.kd", []byte(testGradKudaSource))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile failed: err=%v diags=%v", err, diags)
	}
	if _, err := DifferentiateFunc(mod, "impure_clock_fn"); err == nil {
		t.Fatalf("expected DifferentiateFunc to reject impure uses /clock:ro function")
	}
	if _, err := DifferentiateFunc(mod, "nonexistent"); err == nil {
		t.Fatalf("expected DifferentiateFunc to reject missing function")
	}
}

func TestGradMIRCompileTimeAutodiffC23AndWasm32(t *testing.T) {
	ftlc := findFTLC()
	if ftlc == "" {
		t.Skip("ftlc not found")
	}
	node := findNode26()
	if node == "" {
		t.Skip("node not found")
	}

	// 1. Parse & compile real Kuda .kd source via frontend.Compile:
	//    frontend.Lower now synthesizes <fn>_grad companions automatically.
	mod, diags, err := frontend.Compile("grad_demo.kd", []byte(testGradKudaSource))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile failed: err=%v diags=%v", err, diags)
	}

	// 2. Verify all 5 <fn>_grad functions are present out of the box and ExpandGradAttrs is idempotent.
	want := []string{"rosenbrock_grad", "logreg_loss_grad", "mlp2_scalar_grad", "piecewise_loss_grad", "unroll_tanh4_grad"}
	for _, w := range want {
		gfn := mod.FuncByName(w)
		if gfn == nil || !gfn.IsPure() {
			t.Fatalf("expected frontend.Compile to auto-synthesize pure %q", w)
		}
	}
	expanded, err := ExpandGradAttrs(mod)
	if err != nil {
		t.Fatalf("ExpandGradAttrs (idempotent) failed: %v", err)
	}
	if len(expanded) != 0 {
		t.Fatalf("expected ExpandGradAttrs to skip frontend-synthesized companions, got %v", expanded)
	}
	t.Logf("Verified %d frontend-synthesized @grad functions (ExpandGradAttrs idempotent: 0 newly added): %v", len(want), want)

	// Remove impure function before freestanding C23/WASM emission.
	cleanFuncs := mod.Funcs[:0]
	for _, fn := range mod.Funcs {
		if fn.Name != "impure_clock_fn" {
			cleanFuncs = append(cleanFuncs, fn)
		}
	}
	mod.Funcs = cleanFuncs

	tmpDir := t.TempDir()

	// 3. Backend 1: emit/c23 -> ftlc -std=gnu23 -O3 --facts
	c23Res, err := c23emit.Emit(mod, c23emit.Options{})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}

	const cDriver = `
#include <stdio.h>
int main(void) {
    /* 1. Rosenbrock at (-1.2, 1.0) */
    double rdx[1] = {0}, rdy[1] = {0};
    double rloss = rosenbrock_grad(-1.2, 1.0, (kd_slice_mut_f64){rdx, 1}, (kd_slice_mut_f64){rdy, 1});

    /* 2. Dynamic-length Logistic Regression (N=5) */
    double lw[5] = {0.3, -0.5, 0.2, 0.7, -0.4};
    double lx[5] = {1.1, -0.8, 0.6, 0.4, -0.9};
    double ldw[5] = {0}, ldx[5] = {0}, ldb[1] = {0}, ldt[1] = {0};
    double lloss = logreg_loss_grad(
        (kd_slice_f64){lw, 5}, (kd_slice_f64){lx, 5}, 0.15, 1.0,
        (kd_slice_mut_f64){ldw, 5}, (kd_slice_mut_f64){ldx, 5},
        (kd_slice_mut_f64){ldb, 1}, (kd_slice_mut_f64){ldt, 1});

    /* 3. 2-layer scalar MLP with tanh */
    double mdx[1]={0}, mw1[1]={0}, mb1[1]={0}, mw2[1]={0}, mb2[1]={0}, mdt[1]={0};
    double mloss = mlp2_scalar_grad(0.7, -0.4, 0.25, 0.9, -0.1, 0.5,
        (kd_slice_mut_f64){mdx,1}, (kd_slice_mut_f64){mw1,1}, (kd_slice_mut_f64){mb1,1},
        (kd_slice_mut_f64){mw2,1}, (kd_slice_mut_f64){mb2,1}, (kd_slice_mut_f64){mdt,1});

    /* 4. Piecewise if/else + relu + abs + sqrt + cos + exp (both branches!) */
    double pdx1[1]={0}, pdy1[1]={0}, pdx2[1]={0}, pdy2[1]={0};
    double ploss1 = piecewise_loss_grad(0.8, -0.5, (kd_slice_mut_f64){pdx1,1}, (kd_slice_mut_f64){pdy1,1});
    double ploss2 = piecewise_loss_grad(-0.4, 0.6, (kd_slice_mut_f64){pdx2,1}, (kd_slice_mut_f64){pdy2,1});

    /* 5. Constant-unrolled 4-step nonlinear tanh recurrence */
    double uw[4] = {0.4, -0.6, 0.5, -0.3};
    double ux[4] = {0.8, 0.5, -0.7, 0.9};
    double udw[4] = {0}, udx[4] = {0}, udt[1] = {0};
    double uloss = unroll_tanh4_grad(
        (kd_slice_f64){uw, 4}, (kd_slice_f64){ux, 4}, 0.25,
        (kd_slice_mut_f64){udw, 4}, (kd_slice_mut_f64){udx, 4}, (kd_slice_mut_f64){udt, 1});

    printf("{\"rosen\":[%.15g,%.15g,%.15g],"
           "\"logreg\":[%.15g,[%.15g,%.15g,%.15g,%.15g,%.15g],[%.15g,%.15g,%.15g,%.15g,%.15g],%.15g,%.15g],"
           "\"mlp2\":[%.15g,%.15g,%.15g,%.15g,%.15g,%.15g,%.15g],"
           "\"pw1\":[%.15g,%.15g,%.15g],"
           "\"pw2\":[%.15g,%.15g,%.15g],"
           "\"unroll\":[%.15g,[%.15g,%.15g,%.15g,%.15g],[%.15g,%.15g,%.15g,%.15g],%.15g]}\n",
           rloss, rdx[0], rdy[0],
           lloss, ldw[0], ldw[1], ldw[2], ldw[3], ldw[4], ldx[0], ldx[1], ldx[2], ldx[3], ldx[4], ldb[0], ldt[0],
           mloss, mdx[0], mw1[0], mb1[0], mw2[0], mb2[0], mdt[0],
           ploss1, pdx1[0], pdy1[0],
           ploss2, pdx2[0], pdy2[0],
           uloss, udw[0], udw[1], udw[2], udw[3], udx[0], udx[1], udx[2], udx[3], udt[0]);
    return 0;
}
`
	cPath := filepath.Join(tmpDir, "grad_demo.c")
	binPath := filepath.Join(tmpDir, "grad_demo")
	factsPath := filepath.Join(tmpDir, "facts.json")
	fullC := c23Res.Source + "\n" + cDriver
	if err := os.WriteFile(cPath, []byte(fullC), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra",
		"--facts="+factsPath, cPath, "-o", binPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile grad_demo.c failed: %v\n%s", err, string(out))
	}

	// Verify ftlc --facts: ZERO heap allocations across ALL synthesized grad & math helper functions!
	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates any             `json:"allocates"`
			Syscall   json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(factsRaw, &facts); err != nil {
		t.Fatal(err)
	}
	syscallByName := make(map[string]string, len(facts.Functions))
	for _, fn := range facts.Functions {
		syscallByName[fn.Name] = strings.TrimSpace(string(fn.Syscall))
	}
	gradFound := 0
	for _, fn := range facts.Functions {
		if fn.Runtime {
			continue
		}
		if fn.Allocates != nil {
			t.Fatalf("ftlc --facts found heap allocation in %s: %v", fn.Name, fn.Allocates)
		}
		if strings.HasSuffix(fn.Name, "_grad") {
			gradFound++
			assertPureGradNoAmbientSyscalls(t, fn.Name, fn.Syscall, syscallByName)
		}
	}
	if gradFound < 5 {
		t.Fatalf("expected >= 5 _grad functions in ftlc --facts, got %d", gradFound)
	}

	nativeOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("grad_demo native exec failed: %v\n%s", err, string(nativeOut))
	}

	// 4. Backend 2: emit/wasm32 -> live Node v26.12.1 execution (zero imports!)
	wasmArt, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("wasm32.EmitArtifact failed: %v", err)
	}
	imports, exports, _, err := inspectWasmModule(wasmArt.Bytes)
	if err != nil {
		t.Fatalf("inspectWasmModule: %v", err)
	}
	if imports != 0 {
		t.Fatalf("expected 0 imports in freestanding grad_demo.wasm, got %d", imports)
	}
	wasmPath := filepath.Join(tmpDir, "grad_demo.wasm")
	if err := os.WriteFile(wasmPath, wasmArt.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("WASM32 grad_demo.wasm: %d B raw, %d imports, %d exports", len(wasmArt.Bytes), imports, exports)

	nodeScript := `
import fs from 'node:fs';
const bytes = fs.readFileSync(process.argv[2]);
const { instance } = await WebAssembly.instantiate(bytes, {});
  const ex = instance.exports;
  const mem = ex.memory;
  let ptr = 8192;
  const allocF64 = (arr) => {
    const base = ptr;
    const view = new Float64Array(mem.buffer, base, arr.length);
    view.set(arr);
    ptr += arr.length * 8;
    return { base, len: arr.length, slice: (BigInt(arr.length) << 32n) | BigInt(base) };
  };
  const readF64 = (h) => Array.from(new Float64Array(mem.buffer, h.base, h.len));

  // 1. Rosenbrock
  const rdx = allocF64([0]), rdy = allocF64([0]);
  const rloss = ex.rosenbrock_grad(-1.2, 1.0, rdx.slice, rdy.slice);

  // 2. LogReg
  const lw = allocF64([0.3, -0.5, 0.2, 0.7, -0.4]);
  const lx = allocF64([1.1, -0.8, 0.6, 0.4, -0.9]);
  const ldw = allocF64([0,0,0,0,0]), ldx = allocF64([0,0,0,0,0]), ldb = allocF64([0]), ldt = allocF64([0]);
  const lloss = ex.logreg_loss_grad(lw.slice, lx.slice, 0.15, 1.0, ldw.slice, ldx.slice, ldb.slice, ldt.slice);

  // 3. MLP2 scalar
  const mdx = allocF64([0]), mw1 = allocF64([0]), mb1 = allocF64([0]), mw2 = allocF64([0]), mb2 = allocF64([0]), mdt = allocF64([0]);
  const mloss = ex.mlp2_scalar_grad(0.7, -0.4, 0.25, 0.9, -0.1, 0.5, mdx.slice, mw1.slice, mb1.slice, mw2.slice, mb2.slice, mdt.slice);

  // 4. Piecewise
  const pdx1 = allocF64([0]), pdy1 = allocF64([0]), pdx2 = allocF64([0]), pdy2 = allocF64([0]);
  const ploss1 = ex.piecewise_loss_grad(0.8, -0.5, pdx1.slice, pdy1.slice);
  const ploss2 = ex.piecewise_loss_grad(-0.4, 0.6, pdx2.slice, pdy2.slice);

  // 5. Unroll tanh4
  const uw = allocF64([0.4, -0.6, 0.5, -0.3]), ux = allocF64([0.8, 0.5, -0.7, 0.9]);
  const udw = allocF64([0,0,0,0]), udx = allocF64([0,0,0,0]), udt = allocF64([0]);
  const uloss = ex.unroll_tanh4_grad(uw.slice, ux.slice, 0.25, udw.slice, udx.slice, udt.slice);

  console.log(JSON.stringify({
    rosen: [rloss, readF64(rdx)[0], readF64(rdy)[0]],
    logreg: [lloss, readF64(ldw), readF64(ldx), readF64(ldb)[0], readF64(ldt)[0]],
    mlp2: [mloss, readF64(mdx)[0], readF64(mw1)[0], readF64(mb1)[0], readF64(mw2)[0], readF64(mb2)[0], readF64(mdt)[0]],
    pw1: [ploss1, readF64(pdx1)[0], readF64(pdy1)[0]],
    pw2: [ploss2, readF64(pdx2)[0], readF64(pdy2)[0]],
    unroll: [uloss, readF64(udw), readF64(udx), readF64(udt)[0]],
  }));
`
	jsPath := filepath.Join(tmpDir, "run_grad.mjs")
	if err := os.WriteFile(jsPath, []byte(nodeScript), 0o600); err != nil {
		t.Fatal(err)
	}
	wasmOut, err := exec.Command(node, jsPath, wasmPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node wasm32 grad execution failed: %v\n%s", err, string(wasmOut))
	}

	type gradReport struct {
		Rosen  [3]float64      `json:"rosen"`
		LogReg json.RawMessage `json:"logreg"`
		MLP2   [7]float64      `json:"mlp2"`
		PW1    [3]float64      `json:"pw1"`
		PW2    [3]float64      `json:"pw2"`
		Unroll json.RawMessage `json:"unroll"`
	}
	var natRep, wasmRep gradReport
	if err := json.Unmarshal(bytes.TrimSpace(nativeOut), &natRep); err != nil {
		t.Fatalf("parse native JSON: %v\n%s", err, string(nativeOut))
	}
	if err := json.Unmarshal(bytes.TrimSpace(wasmOut), &wasmRep); err != nil {
		t.Fatalf("parse wasm JSON: %v\n%s", err, string(wasmOut))
	}

	const eps = 1e-6
	var maxFDErr, maxWasmErr float64
	checkFD := func(name string, got, fd float64) {
		d := math.Abs(got - fd)
		if d > maxFDErr {
			maxFDErr = d
		}
		if d >= 1e-7 {
			t.Fatalf("%s gradient mismatch: got=%.12g fd=%.12g diff=%.3e >= 1e-7", name, got, fd, d)
		}
	}
	checkParity := func(name string, a, b float64) {
		d := math.Abs(a - b)
		if d > maxWasmErr {
			maxWasmErr = d
		}
		if d >= 1e-11 {
			t.Fatalf("%s native vs wasm32 mismatch: native=%.15g wasm=%.15g diff=%.3e", name, a, b, d)
		}
	}

	// Verify 1. Rosenbrock
	rosen := func(x, y float64) float64 { t1 := y - x*x; t2 := 1 - x; return 100*t1*t1 + t2*t2 }
	checkFD("rosen.dx", natRep.Rosen[1], (rosen(-1.2+eps, 1.0)-rosen(-1.2-eps, 1.0))/(2*eps))
	checkFD("rosen.dy", natRep.Rosen[2], (rosen(-1.2, 1.0+eps)-rosen(-1.2, 1.0-eps))/(2*eps))
	for i := 0; i < 3; i++ {
		checkParity("rosen", natRep.Rosen[i], wasmRep.Rosen[i])
	}

	// Verify 2. Dynamic-length Logistic Regression
	var natLR, wasmLR []any
	_ = json.Unmarshal(natRep.LogReg, &natLR)
	_ = json.Unmarshal(wasmRep.LogReg, &wasmLR)
	lrLoss := func(w, x []float64, b, tgt float64) float64 {
		z := b
		for i := range w {
			z += w[i] * x[i]
		}
		p := 1.0 / (1.0 + math.Exp(-z))
		return -(tgt*math.Log(p) + (1-tgt)*math.Log(1-p)) + math.Sin(b)*0.25
	}
	w0 := []float64{0.3, -0.5, 0.2, 0.7, -0.4}
	x0 := []float64{1.1, -0.8, 0.6, 0.4, -0.9}
	b0, t0 := 0.15, 1.0
	checkParity("logreg.loss", natLR[0].(float64), wasmLR[0].(float64))
	for i := 0; i < 5; i++ {
		orig := w0[i]
		w0[i] = orig + eps
		lp := lrLoss(w0, x0, b0, t0)
		w0[i] = orig - eps
		lm := lrLoss(w0, x0, b0, t0)
		w0[i] = orig
		gotN := natLR[1].([]any)[i].(float64)
		gotW := wasmLR[1].([]any)[i].(float64)
		checkFD("logreg.dw", gotN, (lp-lm)/(2*eps))
		checkParity("logreg.dw", gotN, gotW)

		orig = x0[i]
		x0[i] = orig + eps
		lp = lrLoss(w0, x0, b0, t0)
		x0[i] = orig - eps
		lm = lrLoss(w0, x0, b0, t0)
		x0[i] = orig
		gotNX := natLR[2].([]any)[i].(float64)
		gotWX := wasmLR[2].([]any)[i].(float64)
		checkFD("logreg.dx", gotNX, (lp-lm)/(2*eps))
		checkParity("logreg.dx", gotNX, gotWX)
	}
	checkFD("logreg.db", natLR[3].(float64), (lrLoss(w0, x0, b0+eps, t0)-lrLoss(w0, x0, b0-eps, t0))/(2*eps))
	checkFD("logreg.dt", natLR[4].(float64), (lrLoss(w0, x0, b0, t0+eps)-lrLoss(w0, x0, b0, t0-eps))/(2*eps))
	checkParity("logreg.db", natLR[3].(float64), wasmLR[3].(float64))
	checkParity("logreg.dt", natLR[4].(float64), wasmLR[4].(float64))

	// Verify 3. MLP2 scalar
	mlp := func(v []float64) float64 {
		h := math.Tanh(v[1]*v[0] + v[2])
		d := v[3]*h + v[4] - v[5]
		return d * d
	}
	mv := []float64{0.7, -0.4, 0.25, 0.9, -0.1, 0.5}
	for i := 0; i < 6; i++ {
		orig := mv[i]
		mv[i] = orig + eps
		lp := mlp(mv)
		mv[i] = orig - eps
		lm := mlp(mv)
		mv[i] = orig
		checkFD("mlp2", natRep.MLP2[i+1], (lp-lm)/(2*eps))
		checkParity("mlp2", natRep.MLP2[i+1], wasmRep.MLP2[i+1])
	}

	// Verify 4. Piecewise (both branches!)
	pw := func(x, y float64) float64 {
		r := x - 0.2
		if r < 0 {
			r = 0
		}
		a := math.Abs(y + 0.3)
		if x > y {
			return math.Sqrt(r*r+1.0) + a*2.0
		}
		return math.Cos(x) + math.Exp(y*0.5)
	}
	checkFD("pw1.dx", natRep.PW1[1], (pw(0.8+eps, -0.5)-pw(0.8-eps, -0.5))/(2*eps))
	checkFD("pw1.dy", natRep.PW1[2], (pw(0.8, -0.5+eps)-pw(0.8, -0.5-eps))/(2*eps))
	checkFD("pw2.dx", natRep.PW2[1], (pw(-0.4+eps, 0.6)-pw(-0.4-eps, 0.6))/(2*eps))
	checkFD("pw2.dy", natRep.PW2[2], (pw(-0.4, 0.6+eps)-pw(-0.4, 0.6-eps))/(2*eps))
	for i := 0; i < 3; i++ {
		checkParity("pw1", natRep.PW1[i], wasmRep.PW1[i])
		checkParity("pw2", natRep.PW2[i], wasmRep.PW2[i])
	}

	// Verify 5. Unrolled nonlinear tanh4 recurrence
	var natU, wasmU []any
	_ = json.Unmarshal(natRep.Unroll, &natU)
	_ = json.Unmarshal(wasmRep.Unroll, &wasmU)
	unroll := func(w, x []float64, tgt float64) float64 {
		h := 0.0
		for i := 0; i < 4; i++ {
			h = math.Tanh(h + w[i]*x[i])
		}
		d := h - tgt
		return d * d
	}
	uw := []float64{0.4, -0.6, 0.5, -0.3}
	ux := []float64{0.8, 0.5, -0.7, 0.9}
	ut := 0.25
	checkParity("unroll.loss", natU[0].(float64), wasmU[0].(float64))
	for i := 0; i < 4; i++ {
		orig := uw[i]
		uw[i] = orig + eps
		lp := unroll(uw, ux, ut)
		uw[i] = orig - eps
		lm := unroll(uw, ux, ut)
		uw[i] = orig
		checkFD("unroll.dw", natU[1].([]any)[i].(float64), (lp-lm)/(2*eps))
		checkParity("unroll.dw", natU[1].([]any)[i].(float64), wasmU[1].([]any)[i].(float64))

		orig = ux[i]
		ux[i] = orig + eps
		lp = unroll(uw, ux, ut)
		ux[i] = orig - eps
		lm = unroll(uw, ux, ut)
		ux[i] = orig
		checkFD("unroll.dx", natU[2].([]any)[i].(float64), (lp-lm)/(2*eps))
		checkParity("unroll.dx", natU[2].([]any)[i].(float64), wasmU[2].([]any)[i].(float64))
	}
	checkFD("unroll.dt", natU[3].(float64), (unroll(uw, ux, ut+eps)-unroll(uw, ux, ut-eps))/(2*eps))
	checkParity("unroll.dt", natU[3].(float64), wasmU[3].(float64))

	t.Logf("ALL 5 @grad MIR functions verified: ftlc --facts allocates=null (%d _grad fns), wasm32=%d B (0 imports, %d exports), max_fd_err=%.3e (<1e-7), max_native_vs_wasm_err=%.3e (<1e-11)",
		gradFound, len(wasmArt.Bytes), exports, maxFDErr, maxWasmErr)
}

func TestGradMIRStandaloneExpandAndDifferentiate(t *testing.T) {
	// Strip @grad annotations before frontend.Compile so frontend.Lower leaves
	// the primal functions completely unexpanded, then exercise the standalone
	// std/sci MIR API (DifferentiateFunc + ExpandGradAttrs).
	plainSrc := strings.ReplaceAll(testGradKudaSource, "@grad\n", "")
	mod, diags, err := frontend.Compile("grad_standalone.kd", []byte(plainSrc))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(plain) failed: err=%v diags=%v", err, diags)
	}
	want := []string{"rosenbrock_grad", "logreg_loss_grad", "mlp2_scalar_grad", "piecewise_loss_grad", "unroll_tanh4_grad"}
	primals := []string{"rosenbrock", "logreg_loss", "mlp2_scalar", "piecewise_loss", "unroll_tanh4"}
	for _, w := range want {
		if mod.FuncByName(w) != nil {
			t.Fatalf("expected plain compile to not synthesize %q", w)
		}
	}

	// 1. Exercise DifferentiateFunc directly on a single unexpanded primal.
	rGrad, err := DifferentiateFunc(mod, "rosenbrock")
	if err != nil {
		t.Fatalf("DifferentiateFunc(rosenbrock) failed: %v", err)
	}
	if rGrad == nil || rGrad.Name != "rosenbrock_grad" || !rGrad.IsPure() {
		t.Fatalf("unexpected DifferentiateFunc result: %+v", rGrad)
	}

	// 2. Re-compile cleanly, attach "@grad" attrs on the 5 primals, and run ExpandGradAttrs.
	mod2, diags, err := frontend.Compile("grad_standalone.kd", []byte(plainSrc))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(plain2) failed: err=%v diags=%v", err, diags)
	}
	for _, pn := range primals {
		fn := mod2.FuncByName(pn)
		if fn == nil {
			t.Fatalf("missing primal %q", pn)
		}
		fn.Attrs = append(fn.Attrs, "grad")
	}
	expanded, err := ExpandGradAttrs(mod2)
	if err != nil {
		t.Fatalf("ExpandGradAttrs on unexpanded module failed: %v", err)
	}
	if len(expanded) != len(want) {
		t.Fatalf("expanded=%v, want %v", expanded, want)
	}
	for i, w := range want {
		if expanded[i] != w {
			t.Fatalf("expanded[%d]=%q, want %q", i, expanded[i], w)
		}
		gfn := mod2.FuncByName(w)
		if gfn == nil || !gfn.IsPure() {
			t.Fatalf("expected pure synthesized function %q", w)
		}
	}
	t.Logf("Standalone MIR API verified: DifferentiateFunc + ExpandGradAttrs produced %v", expanded)
}

// assertPureGradNoAmbientSyscalls allows null/false or a transitive chain
// ending solely in the memory-safety trap guard `kd_trap`. Any direct OS/FS/IO
// syscall or non-kd_trap callee fails closed.
func assertPureGradNoAmbientSyscalls(t *testing.T, fnName string, rawSyscall json.RawMessage, byName map[string]string) {
	t.Helper()
	cur := strings.TrimSpace(string(rawSyscall))
	seen := make(map[string]bool)
	for cur != "" && cur != "null" && cur != "false" {
		var entry struct {
			Callee string `json:"callee"`
		}
		if err := json.Unmarshal([]byte(cur), &entry); err != nil || entry.Callee == "" {
			t.Fatalf("ftlc --facts found ambient syscall in pure grad fn %s: %s", fnName, cur)
		}
		if entry.Callee == "kd_trap" {
			return
		}
		if seen[entry.Callee] {
			t.Fatalf("ftlc --facts found cyclic syscall fact in pure grad fn %s at callee %s: %s", fnName, entry.Callee, cur)
		}
		seen[entry.Callee] = true
		nxt, ok := byName[entry.Callee]
		if !ok {
			t.Fatalf("ftlc --facts found unresolved syscall callee %s in pure grad fn %s: %s", entry.Callee, fnName, cur)
		}
		cur = strings.TrimSpace(nxt)
	}
}
