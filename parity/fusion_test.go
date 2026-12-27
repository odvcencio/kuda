package parity

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

const fusionMapFilterSumSrc = `pkg fusion_demo

@prove_fused
@assert_fact(fused = true)
@budget(stack = 32KiB, alloc = 0)
func Total(xs: []i64, bias: i64) -> i64 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3i64).sum();
}

@export
func main() -> i32 {
    let arr: [4]i64 = [1i64, 2i64, 3i64, 4i64];
    let s: i64 = Total(arr[0..4], 1i64);
    // (2,3,4,5) filtered > 3 => 4 + 5 = 9
    return s as i32;
}
`

const fusion1003Src = `pkg fusion_1003

@export
@prove_fused
@budget(stack = 32KiB, alloc = 0)
func Sum1003(bias: i64) -> i64 {
    var arr: [1003]i64;
    var i: i64 = 0i64;
    while i < 1003i64 {
        arr[i] = 1i64;
        i = i + 1i64;
    }
    return arr.iter().map(|x| x + bias).filter(|x| x > 0i64).sum();
}

@export
func main() -> i32 {
    return Sum1003(2i64) as i32;
}
`

func TestFusionExplainProofAndNoExec(t *testing.T) {
	// Include a trapping main() (div by zero) to verify explain never executes user code.
	src := `pkg explain_demo

@prove_fused
@assert_fact(fused = true)
func Pipeline(xs: []i64, bias: i64) -> i64 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3i64).sum();
}

func main() -> i32 {
    let z: i32 = 0i32;
    return 1i32 / z;
}
`
	raw, err := frontend.ExplainJSON("explain_demo.kd", []byte(src), 5)
	if err != nil {
		t.Fatalf("ExplainJSON failed: %v", err)
	}
	var rep frontend.ExplainReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatalf("unmarshal ExplainReport: %v", err)
	}
	if len(rep.FusionProofs) != 1 {
		t.Fatalf("expected 1 fusion proof, got %d: %s", len(rep.FusionProofs), string(raw))
	}
	fp := rep.FusionProofs[0]
	if fp.Func != "Pipeline" {
		t.Fatalf("expected func Pipeline, got %q", fp.Func)
	}
	if got := strings.Join(fp.Stages, "->"); got != "map->filter" {
		t.Fatalf("expected stages map->filter, got %q", got)
	}
	if fp.Sink != "sum" {
		t.Fatalf("expected sink sum, got %q", fp.Sink)
	}
	if !fp.Checks.AllPassed() || !fp.Checks.SingleTraversal || !fp.Checks.NoIntermediate {
		t.Fatalf("expected all fusion checks passed, got %+v", fp.Checks)
	}
	if len(fp.Captures) != 1 || fp.Captures[0].Name != "bias" {
		t.Fatalf("expected capture layout for bias, got %+v", fp.Captures)
	}
	if fp.BeforeDigest == "" || fp.AfterDigest == "" {
		t.Fatalf("expected non-empty digests, got before=%q after=%q", fp.BeforeDigest, fp.AfterDigest)
	}
	if len(rep.RejectedOpts) != 0 {
		t.Fatalf("unexpected rejected opts: %v", rep.RejectedOpts)
	}

	// Changing a captured/constant expression must change the proof digests.
	src2 := strings.Replace(src, "x > 3i64", "x > 7i64", 1)
	mod1, diags, err := frontend.Compile("a.kd", []byte(src))
	if err != nil {
		t.Fatalf("compile src: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	mod2, diags, err := frontend.Compile("a.kd", []byte(src2))
	if err != nil {
		t.Fatalf("compile src2: %v\n%s", err, frontend.RenderDiagnostics([]byte(src2), diags))
	}
	if mod1.FusionProofs[0].AfterDigest == mod2.FusionProofs[0].AfterDigest {
		t.Fatalf("expected AfterDigest change when filter constant changed")
	}
	// Cross-apply proof from mod1 onto mod2 -> KD8101.
	mod2Copy := *mod2
	mod2Copy.FusionProofs = append([]ir.FusionProof(nil), mod1.FusionProofs...)
	frep := verify.VerifyFusion(&mod2Copy)
	if frep.Passed || !hasFusionCode(frep.Violations, verify.DiagFusionInvalid) {
		t.Fatalf("expected KD8101 on invalidated proof, got %+v", frep)
	}
}

func TestFusionIndependentVerifierDiagnostics(t *testing.T) {
	mod, diags, err := frontend.Compile("fusion_demo.kd", []byte(fusionMapFilterSumSrc))
	if err != nil {
		t.Fatalf("compile: %v\n%s", err, frontend.RenderDiagnostics([]byte(fusionMapFilterSumSrc), diags))
	}
	if rep := verify.VerifyFusion(mod); !rep.Passed || rep.Checked != 1 {
		t.Fatalf("expected valid fusion report (checked=1), got %+v", rep)
	}

	// Verify receipt v2 passes @assert_fact(fused = true).
	rec := ir.BuildReceipt(mod, "c23")
	if rec.Version != 2 {
		t.Fatalf("expected ReceiptVersion=2, got %d", rec.Version)
	}
	if errs := rec.VerifyAssertFacts(mod); len(errs) != 0 {
		t.Fatalf("unexpected assert_fact errors: %v", errs)
	}

	// Receipt binding mismatch -> KD8102.
	badTarget := *rec
	badTarget.Target = "wasm32"
	if vs := verify.VerifyReceiptBinding(&badTarget, mod, "c23"); !hasFusionCode(vs, verify.DiagReceiptBind) {
		t.Fatalf("expected KD8102 on target mismatch, got %+v", vs)
	}
	badDigest := *rec
	badDigest.Merkle.BodyDigest = "deadbeef"
	if vs := verify.VerifyReceiptBinding(&badDigest, mod, "c23"); !hasFusionCode(vs, verify.DiagReceiptBind) {
		t.Fatalf("expected KD8102 on body_digest mismatch, got %+v", vs)
	}

	// Backward compatibility: unmarshal v1 receipt marks missing resources unavailable.
	v1JSON := []byte(`{"kdreceipt_version":1,"module":"legacy","target":"c23","merkle":{},"functions":[{"name":"foo","pub":true,"effects":{"allocates":null,"syscall":null,"may_throw":null}}]}`)
	v1, err := ir.UnmarshalReceipt(v1JSON)
	if err != nil {
		t.Fatalf("unmarshal v1 receipt: %v", err)
	}
	if v1.Version != 1 || len(v1.Functions) != 1 || v1.Functions[0].Resources == nil {
		t.Fatalf("expected v1 resource placeholder, got %+v", v1)
	}
	if v1.Functions[0].Resources.Evidence != "unavailable" || v1.Functions[0].Resources.Complete {
		t.Fatalf("expected unavailable/incomplete resource proof on v1 receipt, got %+v", v1.Functions[0].Resources)
	}

	// Inject a nested loop into the fused loop body AND update AfterDigest so the
	// independent CFG traversal checker (not just digest mismatch) catches KD8101.
	modNested, diags, err := frontend.Compile("fusion_demo.kd", []byte(fusionMapFilterSumSrc))
	if err != nil {
		t.Fatalf("compile modNested: %v\n%s", err, frontend.RenderDiagnostics([]byte(fusionMapFilterSumSrc), diags))
	}
	fn := modNested.FuncByName("Total")
	var injected bool
	for _, st := range fn.Body {
		if w, ok := st.(*ir.While); ok && w.LoopID == modNested.FusionProofs[0].LoopID {
			w.Body = append(w.Body, &ir.ForRange{
				Start: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
				End:   &ir.ConstInt{Ty: ir.TyI64, Val: 1},
			})
			modNested.FusionProofs[0].AfterDigest = ir.HashLoopBody([]ir.Stmt{w})
			injected = true
			break
		}
	}
	if !injected {
		t.Fatalf("failed to locate fused while loop in Total")
	}
	nrep := verify.VerifyFusion(modNested)
	if nrep.Passed || !hasFusionCode(nrep.Violations, verify.DiagFusionInvalid) {
		t.Fatalf("expected KD8101 on injected nested traversal, got %+v", nrep)
	}

	// Required @prove_fused without fused pipeline -> KD3401.
	unfusedSrc := `pkg no_fuse
@prove_fused
func bad(xs: []i64) -> i64 {
    return xs.len as i64;
}
`
	modUnfused, diags, err := frontend.Compile("no_fuse.kd", []byte(unfusedSrc))
	if err != nil {
		t.Fatalf("compile unfused: %v\n%s", err, frontend.RenderDiagnostics([]byte(unfusedSrc), diags))
	}
	urep := verify.VerifyFusion(modUnfused)
	if urep.Passed || !hasFusionCode(urep.Violations, verify.DiagFusionRequired) {
		t.Fatalf("expected KD3401 for unfused @prove_fused, got %+v", urep)
	}

	// Unknown instrumentation mode -> KD3402.
	if _, err := verify.InstrumentCounts(mod, "bogus"); err == nil || !strings.Contains(err.Error(), verify.DiagInstrumentBad) {
		t.Fatalf("expected KD3402 on bogus instrument mode, got %v", err)
	}

	// @realtime instrumentation refused -> KD3402.
	rtSrc := `pkg rt_mod
@realtime
func tick(x: i64) -> i64 { return x + 1i64; }
`
	modRT, diags, err := frontend.Compile("rt.kd", []byte(rtSrc))
	if err != nil {
		t.Fatalf("compile rt: %v\n%s", err, frontend.RenderDiagnostics([]byte(rtSrc), diags))
	}
	if _, err := verify.InstrumentCounts(modRT, "counts"); err == nil || !strings.Contains(err.Error(), verify.DiagInstrumentBad) {
		t.Fatalf("expected KD3402 on @realtime instrumentation, got %v", err)
	}
}

func TestFusion1003CountersAnd5Backends(t *testing.T) {
	// 1) Disabled: zero counter declarations/helpers across all 5 backends.
	baseMod, diags, err := frontend.Compile("fusion_1003.kd", []byte(fusion1003Src))
	if err != nil {
		t.Fatalf("compile base: %v\n%s", err, frontend.RenderDiagnostics([]byte(fusion1003Src), diags))
	}
	if baseMod.CounterTable != nil {
		t.Fatalf("expected nil CounterTable when instrumentation disabled")
	}
	cClean, err := c23.Emit(baseMod, c23.Options{})
	if err != nil {
		t.Fatalf("c23 clean emit: %v", err)
	}
	if strings.Contains(cClean.Source, "kd_counter") {
		t.Fatalf("c23 emitted counter symbols when disabled")
	}
	goCleanFiles, _, err := gopkg.EmitFiles(baseMod, gopkg.Options{PackageName: "f1003", PureGoOnly: true})
	if err != nil {
		t.Fatalf("gopkg clean emit: %v", err)
	}
	for name, src := range goCleanFiles {
		if strings.Contains(string(src), "kdCounter") {
			t.Fatalf("gopkg %s emitted counter symbols when disabled", name)
		}
	}
	portClean, err := portable.EmitGoSource(baseMod)
	if err != nil {
		t.Fatalf("portable clean emit: %v", err)
	}
	if strings.Contains(string(portClean), "kdCounter") {
		t.Fatalf("portable emitted counter symbols when disabled")
	}
	jsClean, err := js.Emit(baseMod, js.Options{})
	if err != nil {
		t.Fatalf("js clean emit: %v", err)
	}
	if strings.Contains(string(jsClean), "__kd_counter") {
		t.Fatalf("js emitted counter symbols when disabled")
	}
	wasmClean, err := wasm32.Emit(baseMod)
	if err != nil {
		t.Fatalf("wasm32 clean emit: %v", err)
	}
	if bytes.Contains(wasmClean, []byte("KDCNTR")) {
		t.Fatalf("wasm32 emitted counter slab when disabled")
	}

	// 2) Enabled: instrument 1,003-element workload and verify MIRI counts + all 5 backends emit and match result (3009).
	instMod, diags, err := frontend.Compile("fusion_1003.kd", []byte(fusion1003Src))
	if err != nil {
		t.Fatalf("compile inst: %v\n%s", err, frontend.RenderDiagnostics([]byte(fusion1003Src), diags))
	}
	ct, err := verify.InstrumentCounts(instMod, "counts")
	if err != nil {
		t.Fatalf("InstrumentCounts: %v", err)
	}
	if ct == nil || len(ct.Sites) == 0 {
		t.Fatalf("expected non-empty CounterTable")
	}
	// Instrumentation must NOT invalidate fusion proofs (CounterAdd excluded from HashLoopBody).
	if rep := verify.VerifyFusion(instMod); !rep.Passed {
		t.Fatalf("instrumentation broke fusion proof: %+v", rep)
	}
	// Run scalar interpreter (MIRI) on 1,003 elements.
	mres, err := verify.EvalMIRI(instMod, "main", nil, verify.MiriConfig{MaxSteps: 500_000, StrictOverflow: true})
	if err != nil || !mres.OK {
		t.Fatalf("MIRI failed: err=%v res=%v", err, mres.Format())
	}
	const wantSum = int64(1003 * 3)
	if mres.Value.Int != wantSum {
		t.Fatalf("MIRI sum=%d, want %d", mres.Value.Int, wantSum)
	}
	if mres.CounterOverflow {
		t.Fatalf("unexpected counter overflow on 1003-element run")
	}
	var saw1003, sawLoopEntry1 bool
	for i, s := range ct.Sites {
		if s.Func == "Sum1003" && s.Kind == ir.CounterSourceElem && mres.Counters[i] == 1003 {
			saw1003 = true
		}
		if s.Func == "Sum1003" && s.Kind == ir.CounterLoopEntry && mres.Counters[i] == 1 {
			sawLoopEntry1 = true
		}
	}
	if !saw1003 || !sawLoopEntry1 {
		t.Fatalf("expected Sum1003 loop_entry=1 and source_elem=1003, sites=%+v counts=%+v", ct.Sites, mres.Counters)
	}

	// Emit instrumented code on all 5 backends (confirm zero clock calls and clean emission).
	cInst, err := c23.Emit(instMod, c23.Options{})
	if err != nil {
		t.Fatalf("c23 inst emit: %v", err)
	}
	idx := strings.Index(cInst.Source, "static inline void kd_counter_add(")
	if idx < 0 {
		t.Fatalf("c23 inst missing kd_counter_add helper")
	}
	helperEnd := strings.Index(cInst.Source[idx:], "}\n")
	if helperEnd > 0 && strings.Contains(cInst.Source[idx:idx+helperEnd], "clock_gettime") {
		t.Fatalf("c23 kd_counter_add unexpectedly references clock_gettime")
	}
	goInstFiles, _, err := gopkg.EmitFiles(instMod, gopkg.Options{PackageName: "f1003", PureGoOnly: true})
	if err != nil {
		t.Fatalf("gopkg inst emit: %v", err)
	}
	var sawGoCounter bool
	for _, src := range goInstFiles {
		if strings.Contains(string(src), "kdCounterAdd") {
			sawGoCounter = true
		}
	}
	if !sawGoCounter {
		t.Fatalf("gopkg inst missing kdCounterAdd")
	}
	portInst, err := portable.EmitGoSource(instMod)
	if err != nil {
		t.Fatalf("portable inst emit: %v", err)
	}
	if !strings.Contains(string(portInst), "kdCounterAdd") {
		t.Fatalf("portable inst missing kdCounterAdd")
	}
	jsInst, err := js.Emit(instMod, js.Options{})
	if err != nil {
		t.Fatalf("js inst emit: %v", err)
	}
	if !strings.Contains(string(jsInst), "__kd_counter_add") {
		t.Fatalf("js inst missing __kd_counter_add")
	}
	wasmInst, err := wasm32.Emit(instMod)
	if err != nil {
		t.Fatalf("wasm32 inst emit: %v", err)
	}
	if !bytes.Contains(wasmInst, []byte("KDCNTR")) {
		t.Fatalf("wasm32 inst missing KDCNTR slab")
	}

	// Verify saturating u64 counter overflow behavior in MIRI.
	satMod := &ir.Module{
		Package: "sat_test",
		CounterTable: &ir.CounterTable{
			Sites: []ir.CounterSite{{ID: 0, SiteKey: "sat:0", Func: "main", Kind: ir.CounterCall}},
		},
		Funcs: []*ir.Func{{
			Name: "main",
			Ret:  ir.TyI32,
			Body: []ir.Stmt{
				&ir.CounterAdd{CounterID: 0, Delta: math.MaxUint64 - 1},
				&ir.CounterAdd{CounterID: 0, Delta: 5},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 42}},
			},
		}},
	}
	satRes, err := verify.EvalMIRI(satMod, "main", nil, verify.MiriConfig{MaxSteps: 100})
	if err != nil || !satRes.OK {
		t.Fatalf("sat MIRI failed: err=%v res=%v", err, satRes.Format())
	}
	if satRes.Counters[0] != math.MaxUint64 || !satRes.CounterOverflow {
		t.Fatalf("expected saturated MaxUint64 + overflow=true, got count=%d overflow=%v", satRes.Counters[0], satRes.CounterOverflow)
	}
}

func TestFusionCLISmokeAndDeterministicReceipt(t *testing.T) {
	dir := t.TempDir()
	kudaBin := filepath.Join(dir, "kuda")
	build := exec.Command("go", "build", "-o", kudaBin, "../cmd/kuda")
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build kuda: %v\n%s", err, string(out))
	}
	srcPath := filepath.Join(dir, "app.kd")
	if err := os.WriteFile(srcPath, []byte(fusionMapFilterSumSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1) kuda explain --line 6 --json
	cmd := exec.Command(kudaBin, "explain", "--line", "6", "--json", srcPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("kuda explain --json failed: %v\n%s", err, string(out))
	}
	var erep frontend.ExplainReport
	if err := json.Unmarshal(out, &erep); err != nil {
		t.Fatalf("unmarshal explain json: %v\n%s", err, string(out))
	}
	if len(erep.FusionProofs) != 1 || erep.FusionProofs[0].Sink != "sum" {
		t.Fatalf("unexpected explain proofs: %+v", erep.FusionProofs)
	}

	// 2) kuda verify --fusion
	cmd = exec.Command(kudaBin, "verify", "--fusion", srcPath)
	out, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("kuda verify --fusion failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "fusion: OK checked=1") {
		t.Fatalf("expected fusion: OK checked=1, got:\n%s", string(out))
	}

	// 3) kuda build --explain --instrument=counts --receipt twice => identical receipt bytes.
	rec1 := filepath.Join(dir, "r1.kdreceipt.json")
	rec2 := filepath.Join(dir, "r2.kdreceipt.json")
	out1 := filepath.Join(dir, "app1.c")
	out2 := filepath.Join(dir, "app2.c")
	for _, pair := range [][2]string{{out1, rec1}, {out2, rec2}} {
		c := exec.Command(kudaBin, "build", "--target=c23", "--explain", "--instrument=counts", "--receipt", pair[1], "-o", pair[0], srcPath)
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("kuda build failed: %v\n%s", err, string(b))
		}
	}
	b1, err := os.ReadFile(rec1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(rec2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("receipts differ across clean builds:\n--- r1 ---\n%s\n--- r2 ---\n%s", string(b1), string(b2))
	}
	recParsed, err := ir.UnmarshalReceipt(b1)
	if err != nil {
		t.Fatalf("unmarshal receipt: %v", err)
	}
	if recParsed.Version != 2 || len(recParsed.FusionProofs) != 1 {
		t.Fatalf("expected v2 receipt with 1 fusion proof, got v=%d proofs=%d", recParsed.Version, len(recParsed.FusionProofs))
	}

	// 4) kuda run --profile-out run.json
	profPath := filepath.Join(dir, "run.json")
	c := exec.Command(kudaBin, "run", "--profile-out", profPath, srcPath)
	_, err = c.CombinedOutput()
	// Note: main() returns 9 (the computed sum), so expect exit code 9.
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 9 {
		t.Fatalf("expected exit code 9 from kuda run --profile-out, got err=%v", err)
	}
	profBytes, err := os.ReadFile(profPath)
	if err != nil {
		t.Fatal(err)
	}
	var prof struct {
		Overflow bool `json:"overflow"`
		ExitVal  int  `json:"exit_val"`
		Sites    []struct {
			Func  string `json:"func"`
			Kind  string `json:"kind"`
			Count uint64 `json:"count"`
		} `json:"sites"`
	}
	if err := json.Unmarshal(profBytes, &prof); err != nil {
		t.Fatalf("unmarshal run.json: %v\n%s", err, string(profBytes))
	}
	if prof.Overflow || prof.ExitVal != 9 || len(prof.Sites) == 0 {
		t.Fatalf("unexpected profile report: %+v", prof)
	}
	var saw4 bool
	for _, s := range prof.Sites {
		if s.Func == "Total" && s.Kind == "source_elem" && s.Count == 4 {
			saw4 = true
		}
	}
	if !saw4 {
		t.Fatalf("expected Total source_elem=4 in run.json, got %+v", prof.Sites)
	}
}

func hasFusionCode(vs []verify.FusionViolation, code string) bool {
	for _, v := range vs {
		if v.Code == code {
			return true
		}
	}
	return false
}
