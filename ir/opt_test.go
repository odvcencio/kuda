package ir_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func compileSample(t *testing.T, src string, ptrSize uint32) *ir.Module {
	t.Helper()
	var opts []frontend.CheckOption
	if ptrSize == 4 {
		opts = append(opts, frontend.WithPtrSize(4))
	}
	mod, diags, err := frontend.Compile("opt_sample.kd", []byte(src), opts...)
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	return mod
}

func TestWhileConditionKeepsSnapshotOfMutatedLocal(t *testing.T) {
	const src = `pkg loop
func Advance(start: i32) -> i32 {
    var n = start
    let initial = n
    let bound = 2 + 1
    while n == initial || n < bound {
        if n < 0 { n = 0 } else { n = n + 1 }
    }
    return n
}
`
	m := compileSample(t, src, 8)
	ir.OptimizeModule(m, ir.OptOptions{})
	fn := m.FuncByName("Advance")
	for _, st := range fn.Body {
		loop, ok := st.(*ir.While)
		if !ok {
			continue
		}
		cond := loop.Cond.(*ir.Binary)
		eq := cond.Left.(*ir.Binary)
		n := fn.LocalByID(eq.Left.(*ir.LocalGet).LocalID).RawName
		snapshot := fn.LocalByID(eq.Right.(*ir.LocalGet).LocalID).RawName
		if cond.Op != "||" || eq.Op != "==" || n != "n" || snapshot != "initial" {
			t.Fatalf("expected n == initial, got %s %s %s", n, eq.Op, snapshot)
		}
		// The immutable bound can still be folded and propagated.
		if limit, ok := cond.Right.(*ir.Binary).Right.(*ir.ConstInt); !ok || limit.Val != 3 {
			t.Fatalf("condition lost constant bound: %+v", cond.Right)
		}
		return
	}
	t.Fatal("missing while loop")
}

func TestOptimizeModuleDeterminismAndSafetyPreservation(t *testing.T) {
	const src = `
pkg opt_safety

func dead_private(x: i64) -> i64 {
    return x * 999 + 12345
}

func live_private(x: u32) -> u32 {
    return x * 8u32 + 0u32
}

@requires(n > 0)
func GuardedCompute(n: i64) -> i64 uses /clock:ro {
    let k: i64 = (2 + 3) * 4
    var acc: i64 = live_private(n as u32) as i64
    if true {
        acc = acc + k
    } else {
        acc = dead_private(acc)
    }
    if false {
        return -999
    }
    for _i in 5..5 {
        acc = acc + 10000
    }
    return acc
}
`
	m1 := compileSample(t, src, 8)
	m2 := compileSample(t, src, 8)

	origFn := m1.FuncByName("GuardedCompute")
	origUses := append([]ir.UsesRow(nil), origFn.Uses...)
	origAttrs := append([]string(nil), origFn.Attrs...)

	st1 := ir.OptimizeModule(m1, ir.OptOptions{EnableDCE: true})
	st2 := ir.OptimizeModule(m2, ir.OptOptions{EnableDCE: true})

	if st1 != st2 {
		t.Fatalf("non-deterministic OptStats: %+v vs %+v", st1, st2)
	}
	if st1.FoldedExprs == 0 || st1.PrunedBranches == 0 || st1.EliminatedFuncs != 1 {
		t.Fatalf("expected folds, branch pruning, and 1 dead helper removed, got %+v", st1)
	}
	if m1.FuncByName("dead_private") != nil {
		t.Fatal("dead_private should have been eliminated by DCE")
	}
	if m1.FuncByName("live_private") == nil {
		t.Fatal("live_private must be retained")
	}

	optFn := m1.FuncByName("GuardedCompute")
	if len(optFn.Uses) != len(origUses) || optFn.Uses[0] != origUses[0] {
		t.Fatalf("Uses capability row mutated: got=%v want=%v", optFn.Uses, origUses)
	}
	if len(optFn.Attrs) != len(origAttrs) {
		t.Fatalf("@requires Attrs mutated: got=%v want=%v", optFn.Attrs, origAttrs)
	}
	foundAssert := false
	for _, st := range optFn.Body {
		if ev, ok := st.(*ir.Eval); ok {
			if c, ok2 := ev.Expr.(*ir.Call); ok2 && c.FuncName == "assert" {
				foundAssert = true
			}
		}
	}
	if !foundAssert {
		t.Fatal("@requires assert guard was erroneously eliminated")
	}

	// Re-running on an already-optimized module must reach fixed point in 1 pass with 0 changes.
	st3 := ir.OptimizeModule(m1, ir.OptOptions{EnableDCE: true})
	if st3.Passes != 1 || st3.FoldedExprs != 0 || st3.PrunedBranches != 0 || st3.EliminatedStmts != 0 || st3.EliminatedFuncs != 0 || st3.PropagatedCopies != 0 {
		t.Fatalf("expected fixed point after 1 no-op pass, got %+v", st3)
	}
	t.Logf("OptStats: %+v", st1)
}

func TestOptimizeModuleDifferentialC23AndWasm32(t *testing.T) {
	const src = `
pkg opt_diff

func huge_dead_helper(x: i32) -> i32 {
    var s: i32 = x
    for i in 0..40 {
        s = (s * 3 + (i as i32) * 7) ^ 0x5a5a
    }
    return s
}

func live_scale(x: u32) -> u32 {
    let k: u32 = (1u32 + 3u32) * 2u32
    return (x * k) + 0u32
}

@target(c23, wasm32)
func Compute(n: i32) -> i32 {
    let base: i32 = 10 + (2 * 3)
    var acc: i32 = live_scale(n as u32) as i32
    if true {
        acc = acc + base
    } else {
        acc = huge_dead_helper(n)
    }
    if false {
        return huge_dead_helper(acc + 1)
    }
    for _j in 9..4 {
        acc = acc + 99999
    }
    let cond: bool = !(!true)
    if cond && true {
        return acc
    }
    return -1
}

@target(c23)
func main() -> i32 {
    let a: i32 = Compute(7)
    let b: i32 = Compute(0)
    let c: i32 = Compute(42)
    if a == 72 && b == 16 && c == 352 {
        return 0
    }
    return 1
}
`
	// 1. WASM32 size reduction + exact binary validity.
	wUnoptMod := compileSample(t, src, 4)
	wOptMod := compileSample(t, src, 4)
	stW := ir.OptimizeModule(wOptMod, ir.OptOptions{EnableDCE: true})

	unoptWasm, err := wasm32.Emit(wUnoptMod)
	if err != nil {
		t.Fatalf("wasm32 unopt Emit: %v", err)
	}
	optWasm, err := wasm32.Emit(wOptMod)
	if err != nil {
		t.Fatalf("wasm32 opt Emit: %v", err)
	}
	if len(optWasm) >= len(unoptWasm) {
		t.Fatalf("expected optimized .wasm to shrink: opt=%d B >= unopt=%d B (stats=%+v)", len(optWasm), len(unoptWasm), stW)
	}
	t.Logf("WASM32 size: unopt=%d B -> opt=%d B (saved %d B) stats=%+v", len(unoptWasm), len(optWasm), len(unoptWasm)-len(optWasm), stW)

	// Differential live Node execution if node is available.
	nodeBin, nerr := exec.LookPath("node")
	if nerr != nil {
		if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
			if _, err := os.Stat(envNode); err == nil {
				nodeBin, nerr = envNode, nil
			}
		}
	}
	if nerr == nil {
		jsCheck := `
const fs = require("fs");
const a = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
const b = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[3]))).exports;
for (const n of [-5, 0, 1, 7, 42, 1000]) {
  if (a.Compute(n) !== b.Compute(n)) throw new Error("mismatch at " + n + ": " + a.Compute(n) + " != " + b.Compute(n));
}
console.log("WASM_DIFF_OK");
`
		tmp := t.TempDir()
		p1 := filepath.Join(tmp, "unopt.wasm")
		p2 := filepath.Join(tmp, "opt.wasm")
		pj := filepath.Join(tmp, "cmp.js")
		_ = os.WriteFile(p1, unoptWasm, 0o644)
		_ = os.WriteFile(p2, optWasm, 0o644)
		_ = os.WriteFile(pj, []byte(jsCheck), 0o644)
		out, err := exec.Command(nodeBin, pj, p1, p2).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "WASM_DIFF_OK") {
			t.Fatalf("Node WASM diff failed: %v\n%s", err, string(out))
		}
	}

	// 2. Differential C23 native execution via ftlc if available.
	if _, ferr := c23.FindFTLC(); ferr == nil {
		cUnoptMod := compileSample(t, src, 8)
		cOptMod := compileSample(t, src, 8)
		stC := ir.OptimizeModule(cOptMod, ir.OptOptions{EnableDCE: true})
		r1, err := c23.Run(context.Background(), cUnoptMod, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "u"), NoCache: true})
		if err != nil {
			t.Fatalf("c23 unopt Run: %v", err)
		}
		r2, err := c23.Run(context.Background(), cOptMod, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "o"), NoCache: true})
		if err != nil {
			t.Fatalf("c23 opt Run: %v", err)
		}
		if r1.ExitCode != 0 || r2.ExitCode != 0 || r1.Stdout != r2.Stdout {
			t.Fatalf("c23 diff mismatch: unopt=(exit=%d %q) opt=(exit=%d %q)", r1.ExitCode, r1.Stdout, r2.ExitCode, r2.Stdout)
		}
		t.Logf("C23 diff OK: unopt=%d B opt=%d B stats=%+v", r1.Build.BinarySize, r2.Build.BinarySize, stC)
	}
}

func TestOptimizeModuleEdgeCasesWrappingAndDivZero(t *testing.T) {
	// Ensure div-by-zero, INT_MIN / -1, and shift >= width are NEVER folded (left intact).
	mod := ir.NewModule("edge")
	fn := &ir.Func{
		Name: "edges",
		Pub:  true,
		Ret:  ir.TyI32,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Binary{Op: "/", Left: &ir.ConstInt{Ty: ir.TyI32, Val: 1}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyI32}},
			&ir.Eval{Expr: &ir.Binary{Op: "/", Left: &ir.ConstInt{Ty: ir.TyI32, Val: 0x80000000}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0xffffffff}, Ty: ir.TyI32}},
			&ir.Eval{Expr: &ir.Binary{Op: "<<", Left: &ir.ConstInt{Ty: ir.TyU32, Val: 1}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 32}, Ty: ir.TyU32}},
			&ir.Eval{Expr: &ir.Binary{Op: "&&", Left: &ir.ConstBool{Val: false}, Right: &ir.Call{FuncName: "side_effect", Ty: ir.TyBool}, Ty: ir.TyBool}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
			&ir.Eval{Expr: &ir.Call{FuncName: "unreachable_call", Ty: ir.TyVoid}},
		},
	}
	mod.Funcs = append(mod.Funcs, fn)
	st := ir.OptimizeModule(mod, ir.OptOptions{EnableDCE: true})
	if st.EliminatedStmts != 2 {
		t.Fatalf("expected 2 eliminated stmts (folded dead bool eval + unreachable after Return), got %+v", st)
	}
	if len(fn.Body) != 4 {
		t.Fatalf("expected 4 stmts (3 unsafe folds kept + Return), got %d", len(fn.Body))
	}
	for i := 0; i < 3; i++ {
		ev, ok := fn.Body[i].(*ir.Eval)
		if !ok {
			t.Fatalf("stmt %d: expected *ir.Eval, got %T", i, fn.Body[i])
		}
		if _, ok := ev.Expr.(*ir.Binary); !ok {
			t.Fatalf("stmt %d: unsafe binary op was unexpectedly folded to %T", i, ev.Expr)
		}
	}
	if _, ok := fn.Body[3].(*ir.Return); !ok {
		t.Fatalf("stmt 3: expected *ir.Return, got %T", fn.Body[3])
	}

	// Verify constant Switch pruning handles both shrinking chosen bodies and empty default arms safely.
	swMod := ir.NewModule("sw")
	swFn := &ir.Func{
		Name:   "sw_fold",
		Pub:    true,
		Ret:    ir.TyI32,
		Locals: []ir.Local{{ID: 0, Name: "c", RawName: "c", Type: ir.TyI32}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 2}},
			&ir.Switch{
				Scrutinee: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32},
				Cases: []ir.SwitchCase{
					{TagValues: []int64{1}, Body: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 10}}}},
					{TagValues: []int64{2}, Body: []ir.Stmt{
						&ir.Eval{Expr: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}, // dropped inside optBlock so len(chosenOpt) < len(chosen)
						&ir.Return{Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 40}, Ty: ir.TyI32}},
					}},
				},
				Default: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 99}}},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0xffffffff}},
		},
	}
	swMod.Funcs = append(swMod.Funcs, swFn)
	swStats := ir.OptimizeModule(swMod, ir.OptOptions{EnableDCE: true})
	if swStats.PrunedBranches != 1 || swStats.PropagatedCopies < 1 || swStats.FoldedExprs < 1 {
		t.Fatalf("unexpected switch fold stats: %+v", swStats)
	}
	if len(swFn.Body) != 2 {
		t.Fatalf("expected 2 stmts after switch fold (LocalSet + folded Return), got %d", len(swFn.Body))
	}
	ret, ok := swFn.Body[1].(*ir.Return)
	if !ok {
		t.Fatalf("expected *ir.Return at body[1], got %T", swFn.Body[1])
	}
	ci, ok := ret.Val.(*ir.ConstInt)
	if !ok || ci.Val != 42 {
		t.Fatalf("expected folded Return(42), got %#v", ret.Val)
	}

	// Empty matched default switch must not panic and must drop the switch cleanly.
	emMod := ir.NewModule("sw_empty")
	emFn := &ir.Func{
		Name: "sw_empty",
		Pub:  true,
		Ret:  ir.TyI32,
		Body: []ir.Stmt{
			&ir.Switch{
				Scrutinee: &ir.ConstInt{Ty: ir.TyI32, Val: 9},
				Cases:     []ir.SwitchCase{{TagValues: []int64{1}, Body: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}}}}},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 7}},
		},
	}
	emMod.Funcs = append(emMod.Funcs, emFn)
	emStats := ir.OptimizeModule(emMod)
	if emStats.PrunedBranches != 1 || len(emFn.Body) != 1 {
		t.Fatalf("expected empty default switch pruned leaving Return(7), stats=%+v len=%d", emStats, len(emFn.Body))
	}
}

func TestOptimizeModuleElisionHintsAndReceipt(t *testing.T) {
	mod := ir.NewModule("elision_receipt")
	sliceI32 := ir.SliceOf(ir.TyI32, false)
	idxExpr := &ir.IndexGet{
		Base:  &ir.LocalGet{LocalID: 0, Ty: sliceI32},
		Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
		Ty:    ir.TyI32,
	}
	divExpr := &ir.Binary{
		Op:    "/",
		Left:  idxExpr,
		Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyI32},
		Ty:    ir.TyI32,
	}
	fn := &ir.Func{
		Name: "guarded_elem_div",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "xs", RawName: "xs", Type: sliceI32, IsParam: true},
			{ID: 1, Name: "i", RawName: "i", Type: ir.TyI64, IsParam: true},
			{ID: 2, Name: "d", RawName: "d", Type: ir.TyI32, IsParam: true},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, Right: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: sliceI32}}, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.IndexSet{
						Base:  &ir.LocalGet{LocalID: 0, Ty: sliceI32},
						Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
						Val:   &ir.ConstInt{Ty: ir.TyI32, Val: 9},
					},
					&ir.Return{Val: divExpr},
				},
				Else: []ir.Stmt{
					&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
				},
			},
		},
	}
	mod.Funcs = append(mod.Funcs, fn)

	hints := map[string]ir.ElisionProof{
		ir.ElisionSiteKey("guarded_elem_div", "cond#0"): {
			Op:              "bounds_guard",
			Site:            "cond#0",
			ProofMethod:     "diff_logic",
			LeanTheoremHash: "sha256:cond0",
			BranchConst:     1,
		},
		ir.ElisionSiteKey("guarded_elem_div", "bounds_set#0"): {
			Op:              "slice_bounds",
			Site:            "bounds_set#0",
			ProofMethod:     "diff_logic",
			LeanTheoremHash: "sha256:bset0",
		},
		ir.ElisionSiteKey("guarded_elem_div", "div_nz#0"): {
			Op:              "div_non_zero",
			Site:            "div_nz#0",
			ProofMethod:     "nonzero_fact",
			LeanTheoremHash: "sha256:div0",
		},
		ir.ElisionSiteKey("guarded_elem_div", "bounds#0"): {
			Op:              "slice_bounds",
			Site:            "bounds#0",
			ProofMethod:     "diff_logic",
			LeanTheoremHash: "sha256:bget0",
		},
	}

	st := ir.OptimizeModule(mod, ir.OptOptions{ElisionHints: hints})
	if st.GuardsElided != 4 || st.ProvenBounds != 3 || st.PrunedBranches != 1 {
		t.Fatalf("unexpected elision OptStats: %+v", st)
	}
	if len(fn.Body) != 2 {
		t.Fatalf("expected proven-true If pruned to [IndexSet, Return], got %d stmts", len(fn.Body))
	}
	if !idxExpr.CheckElided || idxExpr.ProofMethod != "diff_logic" || idxExpr.LeanTheoremHash != "sha256:bget0" {
		t.Fatalf("IndexGet proof metadata missing: %+v", idxExpr)
	}
	if !divExpr.CheckElided || divExpr.ProofMethod != "nonzero_fact" || divExpr.LeanTheoremHash != "sha256:div0" {
		t.Fatalf("Binary div proof metadata missing: %+v", divExpr)
	}

	rec := ir.BuildReceipt(mod, "mir")
	if rec.GuardsElided != 3 || len(rec.ProofElisions) != 3 {
		t.Fatalf("expected 3 surviving proof elisions in receipt, got count=%d records=%+v", rec.GuardsElided, rec.ProofElisions)
	}

	// Re-running with identical hints must reach fixed point with 0 new changes.
	st2 := ir.OptimizeModule(mod, ir.OptOptions{ElisionHints: hints})
	if st2.Passes != 1 || st2.GuardsElided != 0 || st2.PrunedBranches != 0 {
		t.Fatalf("expected idempotent no-op second pass, got %+v", st2)
	}
}

func TestOptimizeModuleAggregateCopyPropAndReceiptFailClosed(t *testing.T) {
	// 1. Aggregate local copy `b = a; b.field = 1;` must NOT redirect writes to `a`.
	ptTy := ir.StructType("Pair")
	mod := ir.NewModule("agg_copyprop")
	mod.Structs = append(mod.Structs, &ir.StructDef{
		Name:   "Pair",
		Repr:   ir.ReprC,
		Size:   8,
		Align:  4,
		Fields: []ir.FieldLayout{{Name: "x", Type: ir.TyI32, Offset: 0, Size: 4, Align: 4}},
		ByName: map[string]ir.FieldLayout{"x": {Name: "x", Type: ir.TyI32, Offset: 0, Size: 4, Align: 4}},
	})
	fs := &ir.FieldSet{
		Base:  &ir.LocalGet{LocalID: 1, Ty: ptTy},
		Field: "x",
		Val:   &ir.ConstInt{Ty: ir.TyI32, Val: 1},
	}
	fn := &ir.Func{
		Name: "copy_and_mutate",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ptTy, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 1, Name: "b", RawName: "b", Type: ptTy, Mutable: true},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: &ir.LocalGet{LocalID: 0, Ty: ptTy}},
			fs,
			&ir.Return{Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 0, Ty: ptTy}, Field: "x", Ty: ir.TyI32}},
		},
	}
	mod.Funcs = append(mod.Funcs, fn)
	_ = ir.OptimizeModule(mod)
	baseLG, ok := fs.Base.(*ir.LocalGet)
	if !ok || baseLG.LocalID != 1 {
		t.Fatalf("FieldSet destination base was erroneously rewritten to %#v (want local 1)", fs.Base)
	}

	// 2. Scalar reverse-dependency invalidation: `y = x; x = 9; return y;` must NOT replace y with 9 or stale x.
	depMod := ir.NewModule("rev_deps")
	depFn := &ir.Func{
		Name: "rev_dep",
		Pub:  true,
		Locals: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI32, Mutable: true},
			{ID: 1, Name: "y", RawName: "y", Type: ir.TyI32},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 5}},
			&ir.LocalSet{LocalID: 1, Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}},
			&ir.LocalSet{LocalID: 0, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 9}},
			&ir.Return{Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}},
		},
	}
	depMod.Funcs = append(depMod.Funcs, depFn)
	_ = ir.OptimizeModule(depMod)
	if ret, ok := depFn.Body[len(depFn.Body)-1].(*ir.Return); ok {
		if lg, isLG := ret.Val.(*ir.LocalGet); isLG && lg.LocalID == 0 {
			t.Fatal("stale return local 1 was erroneously replaced with overwritten local 0")
		}
		if ci, isCI := ret.Val.(*ir.ConstInt); isCI && ci.Val != 5 {
			t.Fatalf("expected preserved value 5, got %d", ci.Val)
		}
	}

	// 3. VerifyAssertFacts must fail closed on missing function / unavailable codegen & loop telemetry.
	factMod := ir.NewModule("facts_missing")
	factMod.Funcs = []*ir.Func{
		{
			Name: "f_missing",
			Pub:  true,
			Ret:  ir.TyI32,
			AssertFacts: []ir.AssertFact{
				{Field: "code_bytes", Op: "<=", Value: "64"},
				{Field: "spill_slots", Op: "<=", Value: "0"},
				{Field: "vectorized", Op: "==", Value: "true"},
			},
		},
	}
	emptyRec := &ir.Receipt{Module: "facts_missing"}
	if errs := emptyRec.VerifyAssertFacts(factMod); len(errs) != 3 {
		t.Fatalf("expected 3 errors for missing function receipt, got %d: %v", len(errs), errs)
	}
	noCodegenRec := ir.BuildReceipt(factMod, "mir")
	if errs := noCodegenRec.VerifyAssertFacts(factMod); len(errs) != 3 {
		t.Fatalf("expected 3 errors for unavailable codegen/loop telemetry, got %d: %v", len(errs), errs)
	}
}

func TestOptimizeRoundsF32Operands(t *testing.T) {
	m := compileSample(t, `pkg rounding
func diff32() -> f32 { return 16777217.0f32 - 16777216.0f32 }
func diff64() -> f64 { return 16777217.0f64 - 16777216.0f64 }
func same() -> bool { return 16777217.0f32 == 16777216.0f32 }
func widen() -> f64 { return 16777217.0f32 as f64 }
func overflow() -> f32 { return 4.0e38f32 - 4.0e38f32 }
func narrow() -> f32 { return 4.0e38f64 as f32 }
`, 8)
	ir.OptimizeModule(m, ir.OptOptions{})
	for _, tc := range []struct {
		name string
		want float64
	}{{"diff32", 0}, {"diff64", 1}, {"widen", 16777216}} {
		got := m.FuncByName(tc.name).Body[0].(*ir.Return).Val
		if c, ok := got.(*ir.ConstFloat); !ok || c.Val != tc.want {
			t.Errorf("%s folded to %+v, want %g", tc.name, got, tc.want)
		}
	}
	got := m.FuncByName("same").Body[0].(*ir.Return).Val
	if c, ok := got.(*ir.ConstBool); !ok || !c.Val {
		t.Errorf("comparison folded to %+v, want true", got)
	}
	val := m.FuncByName("overflow").Body[0].(*ir.Return).Val
	if _, ok := val.(*ir.Binary); !ok {
		t.Errorf("overflowing subtraction must remain a runtime operation, got %+v", val)
	}
	val = m.FuncByName("narrow").Body[0].(*ir.Return).Val
	if _, ok := val.(*ir.Cast); !ok {
		t.Errorf("overflowing cast must remain a runtime operation, got %+v", val)
	}
}
