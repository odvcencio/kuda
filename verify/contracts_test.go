package verify_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func mustParseContract(t *testing.T, kind verify.ContractKind, raw string) verify.ContractExpr {
	t.Helper()
	ce, err := verify.ParseContractExpr(kind, raw, 1)
	if err != nil {
		t.Fatalf("ParseContractExpr(%s, %q): %v", kind, raw, err)
	}
	return ce
}

func buildSafeContractsModule() *ir.Module {
	mod := ir.NewModule("safe_contracts")

	// 1. AbsI64(x: i64) -> i64 with @requires("x >= -9223372036854775807") @ensures("result >= 0")
	fnAbs := &ir.Func{
		Name: "AbsI64",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{
					Op:    "<",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.Return{
						Val: &ir.Unary{
							Op:      "-",
							Operand: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
							Ty:      ir.TyI64,
						},
					},
				},
				Else: []ir.Stmt{
					&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
				},
			},
		},
	}

	// 2. AbsI32Wide(x: i32) -> i64 with NO precondition needed (@ensures("result >= 0")).
	fnAbsWide := &ir.Func{
		Name: "AbsI32Wide",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 1, Name: "w", RawName: "w", Type: ir.TyI64},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.LocalSet{
				LocalID: 1,
				Val:     &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, DstTy: ir.TyI64},
			},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "<",
					Left:  &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.Return{
						Val: &ir.Unary{
							Op:      "-",
							Operand: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
							Ty:      ir.TyI64,
						},
					},
				},
				Else: []ir.Stmt{
					&ir.Return{Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}},
				},
			},
		},
	}

	// 3. ClampI64(x, lo, hi) using mutable local joins (`if r < lo { r = lo }; if r > hi { r = hi }; return r`).
	fnClamp := &ir.Func{
		Name: "ClampI64",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI64, IsParam: true},
			{ID: 1, Name: "lo", RawName: "lo", Type: ir.TyI64, IsParam: true},
			{ID: 2, Name: "hi", RawName: "hi", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 3, Name: "r", RawName: "r", Type: ir.TyI64, Mutable: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "<",
					Left:  &ir.LocalGet{LocalID: 3, Ty: ir.TyI64},
					Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}},
				},
			},
			&ir.If{
				Cond: &ir.Binary{
					Op:    ">",
					Left:  &ir.LocalGet{LocalID: 3, Ty: ir.TyI64},
					Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}},
		},
	}

	// 4. SafeDiv(a, d) with @requires(d != 0) proving div_non_zero via nonzero tracking.
	fnSafeDiv := &ir.Func{
		Name: "SafeDiv",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ir.TyI64, IsParam: true},
			{ID: 1, Name: "d", RawName: "d", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.Binary{
					Op:    "/",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
					Ty:    ir.TyI64,
				},
			},
		},
	}

	// 5. SliceAtReq(s, i) with @requires("i >= 0 && i < len(s)") proving bounded slice indexing.
	fnSliceAt := &ir.Func{
		Name: "SliceAtReq",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "s", RawName: "s", Type: ir.TySliceU8, IsParam: true},
			{ID: 1, Name: "i", RawName: "i", Type: ir.TyUsize, IsParam: true},
		},
		Ret: ir.TyU8,
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.IndexGet{
					Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8},
					Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize},
					Ty:    ir.TyU8,
				},
			},
		},
	}

	// 6. SliceSumLoop(s) with `for i in 0..len(s)` proving bounded indexing inside loop.
	fnSliceLoop := &ir.Func{
		Name: "SliceSumLoop",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "s", RawName: "s", Type: ir.TySliceU8, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 1, Name: "i", RawName: "i", Type: ir.TyUsize, Mutable: true},
			{ID: 2, Name: "acc", RawName: "acc", Type: ir.TyU64, Mutable: true},
		},
		Ret: ir.TyU64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
			&ir.ForRange{
				ItemID: 1,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:    &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}},
				Body: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 2,
						Val: &ir.Binary{
							Op:   "+",
							Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyU64},
							Right: &ir.Cast{
								Src: &ir.IndexGet{
									Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8},
									Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize},
									Ty:    ir.TyU8,
								},
								DstTy: ir.TyU64,
							},
							Ty: ir.TyU64,
						},
					},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU64}},
		},
	}

	mod.Funcs = append(mod.Funcs, fnAbs, fnAbsWide, fnClamp, fnSafeDiv, fnSliceAt, fnSliceLoop)
	return mod
}

func TestContractsProvenStaticAndLean4(t *testing.T) {
	mod := buildSafeContractsModule()
	// Exercise BOTH quoted strings (`@requires("...")`) and unquoted expressions (`@requires(...)`),
	// plus decoy strings/comments that must be ignored!
	src := []byte(`
// @requires("ignored_in_comment > 999")
pkg safe_contracts

@requires("x >= -9223372036854775807")
@ensures("result >= 0")
func AbsI64(x: i64) -> i64 {
    let msg = "@ensures(\"ignored_in_string\")";
    if x < 0 { return -x; }
    return x;
}

@ensures("result >= 0")
func AbsI32Wide(x: i32) -> i64 {
    let w = x as i64;
    if w < 0 { return -w; }
    return w;
}

@requires("lo <= hi")
@ensures("result >= lo && result <= hi")
func ClampI64(x: i64, lo: i64, hi: i64) -> i64 {
    var r = x;
    if r < lo { r = lo; }
    if r > hi { r = hi; }
    return r;
}

@requires(d != 0)
func SafeDiv(a: i64, d: i64) -> i64 {
    return a / d;
}

@requires("i >= 0 && i < len(s)")
func SliceAtReq(s: []u8, i: usize) -> u8 {
    return s[i];
}

func SliceSumLoop(s: []u8) -> u64 {
    var acc: u64 = 0;
    for i in 0..len(s) {
        acc = acc + s[i] as u64;
    }
    return acc;
}
`)

	rep, err := verify.CheckModuleContracts(mod, src)
	if err != nil {
		t.Fatalf("CheckModuleContracts: %v", err)
	}
	if !rep.AllProven() {
		t.Fatalf("expected all safe contracts PROVEN_STATIC, got:\n%s", rep.Format())
	}
	if rep.Summary.ProvenStatic < 6 || rep.Summary.GuardsElided < 6 {
		t.Fatalf("expected >= 6 proven static obligations & elided guards, got summary=%+v\n%s",
			rep.Summary, rep.Format())
	}
	for _, fn := range rep.Functions {
		if !fn.AllProven() {
			t.Fatalf("function %s not all proven: %+v", fn.FuncName, fn)
		}
		for _, ob := range fn.Obligations {
			if ob.Status != verify.ContractProvenStatic || !ob.GuardElided {
				t.Fatalf("expected PROVEN_STATIC + GuardElided on %s/%s, got %+v", fn.FuncName, ob.ID, ob)
			}
		}
	}

	// Verify Lean 4 export parses cleanly with standalone `gotreesitter/grammars/lean` (0 errors, 0 unknown_token).
	bundle, err := verify.EmitContractLean(rep)
	if err != nil {
		t.Fatalf("EmitContractLean: %v", err)
	}
	if bundle.TheoremCount < 6 {
		t.Fatalf("expected >= 6 Lean 4 theorems, got %d:\n%s", bundle.TheoremCount, bundle.Source)
	}
	for _, want := range []string{
		"namespace Safe_contractsContracts",
		"theorem AbsI64_ensures_1",
		"theorem ClampI64_ensures_1",
		"theorem SafeDiv_div_nz_1",
		"exact h_d_nz",
		"theorem SliceAtReq_bounds_ok_1",
		":= by omega",
		"theorem namespace_attenuation_sound : True := by decide",
		"end Safe_contractsContracts",
	} {
		if !strings.Contains(bundle.Source, want) {
			t.Fatalf("Lean 4 contract output missing %q:\n%s", want, bundle.Source)
		}
	}
	assertValidLean4CST(t, "safe_contracts.lean", bundle.Source,
		"module_doc_comment",
		"namespace_declaration",
		"theorem_declaration",
		"end_command",
	)

	// Confirm JSON serialization carries expected verdict labels.
	rawJSON, err := rep.MarshalJSONIndent()
	if err != nil || !strings.Contains(string(rawJSON), `"PROVEN_STATIC"`) {
		t.Fatalf("MarshalJSONIndent failed: err=%v json=%s", err, string(rawJSON))
	}
	t.Logf("Safe contract report:\n%s", rep.Format())
}

func TestFloatDivisorGuardAndReachableZero(t *testing.T) {
	const src = `pkg guards
func Guarded(a: f64, d: f64) -> f64 {
    if d <= 0.0 || a <= 0.0 { return 0.0 }
    return a / d
}
func Reversed(a: f32, d: f32) -> f32 {
    if 0.0 >= d { return 0.0 }
    return a / d
}
func SignedZero(a: f64, d: f64) -> f64 {
    if d == -0.0 { return 0.0 }
    return a / d
}
func IntCast(a: f64, d: i64) -> f64 {
    if d <= 0 { return 0.0 }
    return a / (d as f64)
}
func CopiedCast(a: f64, d: i64) -> f64 {
    if d <= 0 { return 0.0 }
    let x = d as f64
    return a / x
}
func ReachableCast(a: f64, d: i64) -> f64 {
    if d < 0 { return 0.0 }
    return a / (d as f64)
}
func BothArms(a: f64, d: f64) -> f64 {
    if a < 0.0 {
        if d <= 0.0 { return 0.0 }
    } else {
        if d == 0.0 { return 0.0 }
    }
    return a / d
}
func Reachable(a: f64, d: f64) -> f64 {
    if d < 0.0 { return 0.0 }
    return a / d
}
func OtherLiteral(a: f64, d: f64) -> f64 {
    if d == 1.0 { return 0.0 }
    return a / d
}
func Reassigned(a: f64, d: f64) -> f64 {
    var x = d
    if x <= 0.0 { return 0.0 }
    x = a
    return d / x
}
func OneArmWrites(a: f64, d: f64) -> f64 {
    var x = d
    if x <= 0.0 { return 0.0 }
    if a > 0.0 { x = 0.0 }
    return a / x
}
func Narrowed(a: f64, d: f64) -> f64 {
    if d <= 0.0 { return 0.0 }
    let x = d as f32
    return a / (x as f64)
}
func Rounded(a: f64, d: f64) -> f64 {
    if d == 0.0 { return 0.0 }
    let x = (d + a) - a
    return a / x
}
`
	m, diags, err := frontend.Compile("guards.kd", []byte(src))
	if err != nil {
		t.Fatalf("compile: %v %v", err, diags)
	}
	for _, name := range []string{"Guarded", "Reversed", "SignedZero", "BothArms",
		"IntCast", "CopiedCast", "ReachableCast", "Reachable",
		"OtherLiteral", "Reassigned", "OneArmWrites", "Narrowed", "Rounded"} {
		t.Run(name, func(t *testing.T) {
			report, err := verify.CheckFuncContracts(m.FuncByName(name), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, ob := range report.Obligations {
				if ob.Kind != verify.ContractDivZero {
					continue
				}
				switch name {
				case "Guarded", "Reversed", "SignedZero", "BothArms":
					if ob.Status != verify.ContractProvenStatic || ob.Method != "nonzero_fact" {
						t.Fatalf("guard excludes zero: %+v", ob)
					}
				case "IntCast", "CopiedCast":
					if ob.Status != verify.ContractProvenStatic || !ob.GuardElided {
						t.Fatalf("integer cast lost nonzero guard: %+v", ob)
					}
				case "Reachable", "ReachableCast", "OtherLiteral":
					if ob.Status != verify.ContractCounterexample || ob.Counterexample == nil || ob.Counterexample.Inputs["d"] != 0 {
						t.Fatalf("missing zero witness: %+v", ob)
					}
				default:
					if ob.Status == verify.ContractProvenStatic || ob.GuardElided {
						t.Fatalf("unjustified nonzero fact: %+v", ob)
					}
				}
				return
			}
			t.Fatal("missing division obligation")
		})
	}
}

func TestDivisorAfterCompoundCallGuard(t *testing.T) {
	const helpers = `pkg compound
func finite(x: f64) -> bool { return x - x == 0.0 }
func reset(mut d: &mut f64) -> bool {
    (*d) = 0.0
    return false
}
`
	for _, tc := range []struct {
		name string
		body string
		safe bool
	}{
		{"finite_range", `if !finite(d) || d <= 0.0 { return 0.0 }
    var i = 0
    while i < 2 {
        if !finite(a) { return 0.0 }
        i = i + 1
    }
    return a / d`, true},
		{"positive_arm", `if finite(d) && d != -0.0 { return a / d }
    return 0.0`, true},
		{"unaliased_before_call", `if 0.0 >= d || !finite(d) { return 0.0 }
    return a / d`, true},
		{"negated_guard", `if !(finite(d) && d > 0.0) { return 0.0 }
    return a / d`, true},
		{"loop_guard", `while finite(d) && d > 0.0 { return a / d }
    return 0.0`, true},
		{"admits_zero", `if !finite(d) || d < 0.0 { return 0.0 }
    return a / d`, false},
		{"or_short_circuit", `if finite(a) || d != 0.0 { return a / d }
    return 0.0`, false},
		{"and_short_circuit", `if !finite(a) && d <= 0.0 { return 0.0 }
    return a / d`, false},
		{"late_write", `var x = d
    if x == 0.0 || reset(&mut x) { return 0.0 }
    return a / x`, false},
		{"loop_write", `var x = d
    if !finite(x) || x <= 0.0 { return 0.0 }
    while x > 0.0 { x = 0.0 }
    return a / x`, false},
		{"narrowed", `if !finite(d) || d <= 0.0 { return 0.0 }
    let x = d as f32
    return a / (x as f64)`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := helpers + "func Divide(a: f64, d: f64) -> f64 {\n    " + tc.body + "\n}\n"
			m := compileBridgeFixture(t, src, 8)
			res, err := verify.OptimizeWithContractProofs(m)
			if err != nil {
				t.Fatal(err)
			}
			var elided bool
			for _, hint := range res.Hints {
				if hint.Op == "div_non_zero" {
					elided = true
				}
			}
			for _, fn := range res.Report.Functions {
				for _, ob := range fn.Obligations {
					if ob.Kind != verify.ContractDivZero {
						continue
					}
					if tc.name == "admits_zero" && (ob.Status != verify.ContractCounterexample || ob.Counterexample == nil || ob.Counterexample.Inputs["d"] != 0) {
						t.Fatalf("missing reachable zero witness: %+v", ob)
					}
					if (ob.Status == verify.ContractProvenStatic) != tc.safe || ob.GuardElided != tc.safe || elided != tc.safe {
						t.Fatalf("want proof=%t, got %s (%s), hints=%v", tc.safe, ob.Status, ob.Reason, res.Hints)
					}
					return
				}
			}
			t.Fatal("missing division obligation")
		})
	}
}

func TestContractsCounterexampleAndRuntimeGuard(t *testing.T) {
	// 1. Buggy function: `bad_sub(x) = x - 1` claiming `@ensures("result >= 0")` with no precondition.
	fnBadSub := &ir.Func{
		Name: "bad_sub",
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.Binary{
					Op:    "-",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1},
					Ty:    ir.TyI64,
				},
			},
		},
	}
	frep, err := verify.CheckFuncContracts(fnBadSub, nil, []verify.ContractExpr{
		mustParseContract(t, verify.ContractEnsures, "result >= 0"),
	})
	if err != nil {
		t.Fatalf("CheckFuncContracts(bad_sub): %v", err)
	}
	if frep.Counterexamples != 1 || len(frep.Obligations) != 1 {
		t.Fatalf("expected 1 COUNTEREXAMPLE on bad_sub, got %+v", frep)
	}
	ob := frep.Obligations[0]
	if ob.Status != verify.ContractCounterexample || ob.GuardElided || ob.Counterexample == nil {
		t.Fatalf("unexpected verdict on bad_sub: %+v", ob)
	}
	if ob.Counterexample.Result >= 0 || ob.Counterexample.Inputs["x"] != 0 {
		t.Fatalf("expected minimal witness x=0 -> result=-1, got %+v", ob.Counterexample)
	}

	// 2. Unguarded AbsI64 catches real two's-complement MinInt64 overflow!
	fnAbsUnsafe := &ir.Func{
		Name: "abs_i64_unguarded",
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{
					Op:    "<",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.Return{
						Val: &ir.Unary{
							Op:      "-",
							Operand: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
							Ty:      ir.TyI64,
						},
					},
				},
				Else: []ir.Stmt{
					&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
				},
			},
		},
	}
	absRep, err := verify.CheckFuncContracts(fnAbsUnsafe, nil, []verify.ContractExpr{
		mustParseContract(t, verify.ContractEnsures, "result >= 0"),
	})
	if err != nil {
		t.Fatalf("CheckFuncContracts(abs_i64_unguarded): %v", err)
	}
	if absRep.Counterexamples == 0 {
		t.Fatalf("expected MinInt64 overflow COUNTEREXAMPLE on unguarded AbsI64, got %+v", absRep)
	}

	// 3. Unguarded division & slice indexing emit concrete witnesses (`d=0`, `i>=len(s)`).
	fnUnsafeOps := &ir.Func{
		Name: "unsafe_ops",
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ir.TyI64, IsParam: true},
			{ID: 1, Name: "d", RawName: "d", Type: ir.TyI64, IsParam: true},
			{ID: 2, Name: "s", RawName: "s", Type: ir.TySliceU8, IsParam: true},
			{ID: 3, Name: "i", RawName: "i", Type: ir.TyUsize, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.LocalSet{
				LocalID: 0,
				Val: &ir.Binary{
					Op:    "/",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
					Ty:    ir.TyI64,
				},
			},
			&ir.Return{
				Val: &ir.Cast{
					Src: &ir.IndexGet{
						Base:  &ir.LocalGet{LocalID: 2, Ty: ir.TySliceU8},
						Index: &ir.LocalGet{LocalID: 3, Ty: ir.TyUsize},
						Ty:    ir.TyU8,
					},
					DstTy: ir.TyI64,
				},
			},
		},
	}
	opsRep, err := verify.CheckFuncContracts(fnUnsafeOps, nil, nil)
	if err != nil {
		t.Fatalf("CheckFuncContracts(unsafe_ops): %v", err)
	}
	sawDivCE, sawBoundsCE := false, false
	for _, o := range opsRep.Obligations {
		if o.Kind == verify.ContractDivZero && o.Status == verify.ContractCounterexample && o.Counterexample != nil {
			sawDivCE = true
		}
		if o.Kind == verify.ContractBounds && o.Status == verify.ContractCounterexample && o.Counterexample != nil {
			sawBoundsCE = true
		}
	}
	if !sawDivCE || !sawBoundsCE {
		t.Fatalf("expected both div_non_zero and slice_bounds counterexamples, got %+v", opsRep.Obligations)
	}

	// 4. Nonlinear valid inequality (x*x + y*y >= 2*x*y): neither proven nor refuted -> RUNTIME_GUARD_REQUIRED.
	fnNonlinear := &ir.Func{
		Name: "am_gm_gap",
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI32, IsParam: true},
			{ID: 1, Name: "y", RawName: "y", Type: ir.TyI32, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.Binary{
					Op: "+",
					Left: &ir.Binary{
						Op:    "*",
						Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, DstTy: ir.TyI64},
						Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, DstTy: ir.TyI64},
						Ty:    ir.TyI64,
					},
					Right: &ir.Binary{
						Op:    "*",
						Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}, DstTy: ir.TyI64},
						Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}, DstTy: ir.TyI64},
						Ty:    ir.TyI64,
					},
					Ty: ir.TyI64,
				},
			},
		},
	}
	nlRep, err := verify.CheckFuncContracts(fnNonlinear, nil, []verify.ContractExpr{
		mustParseContract(t, verify.ContractEnsures, "result >= 2 * x * y"),
	})
	if err != nil {
		t.Fatalf("CheckFuncContracts(am_gm_gap): %v", err)
	}
	if len(nlRep.Obligations) != 1 || nlRep.Obligations[0].Status != verify.ContractRuntimeGuardRequired {
		t.Fatalf("expected RUNTIME_GUARD_REQUIRED for nonlinear AM-GM, got %+v", nlRep.Obligations)
	}

	// Verify Lean 4 export remains syntactically valid even with counterexamples and runtime guards.
	mixedMod := ir.NewModule("mixed_contracts")
	mixedMod.Funcs = append(mixedMod.Funcs, fnBadSub, fnNonlinear)
	fnBadSub.Attrs = []string{`ensures("result >= 0")`}
	fnNonlinear.Attrs = []string{`ensures("result >= 2 * x * y")`}
	mixedRep, err := verify.CheckModuleContracts(mixedMod, nil)
	if err != nil {
		t.Fatalf("CheckModuleContracts(mixedMod): %v", err)
	}
	bundle, err := verify.EmitContractLean(mixedRep, verify.LeanOptions{EmitAxiomForUnproven: true})
	if err != nil {
		t.Fatalf("EmitContractLean(mixedMod): %v", err)
	}
	assertValidLean4CST(t, "mixed_contracts.lean", bundle.Source,
		"module_doc_comment",
		"namespace_declaration",
		"end_command",
	)
}

func TestVerifyNamespaceAttenuation(t *testing.T) {
	// Part A: Attenuated module PASSES.
	passMod := ir.NewModule("attenuation_pass")
	passMod.Funcs = []*ir.Func{
		{
			Name: "read_wal_leaf",
			Uses: []ir.UsesRow{{Path: "/fs/wal/active.log", Mode: ir.CapRO}},
			Ret:  ir.TyVoid,
		},
		{
			Name: "parent_rw",
			Uses: []ir.UsesRow{{Path: "/fs/wal", Mode: ir.CapRW}},
			Ret:  ir.TyVoid,
			Body: []ir.Stmt{
				&ir.RforkBlock{
					Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1},
					Body: []ir.Stmt{
						&ir.Eval{Expr: &ir.Call{FuncName: "read_wal_leaf", Ty: ir.TyVoid}},
						&ir.Eval{Expr: &ir.Call{
							FuncName: "plan9::open",
							Args: []ir.Expr{
								&ir.ConstStr{Val: "/fs/wal/active.log"},
								&ir.ConstInt{Ty: ir.TyU64, Val: uint64(ir.CapRO)},
							},
							Ty: ir.TyI64,
						}},
					},
				},
			},
		},
	}
	passRep := verify.VerifyNamespaceAttenuation(passMod)
	if !passRep.OK || len(passRep.Violations) != 0 {
		t.Fatalf("expected attenuated module to PASS, got %+v", passRep)
	}

	// Part B: Real compiled `examples/verify_wal.kd` (synthetic NS_CLEAN rfork mounts) PASSES.
	walPath := filepath.Join("..", "examples", "verify_wal.kd")
	walSrc, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("read %s: %v", walPath, err)
	}
	walMod, diags, err := frontend.Compile(walPath, walSrc)
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(verify_wal.kd): err=%v diags=%+v", err, diags)
	}
	walAtt := verify.VerifyNamespaceAttenuation(walMod)
	if !walAtt.OK || len(walAtt.Violations) != 0 {
		t.Fatalf("expected verify_wal.kd namespace attenuation to PASS, got %+v", walAtt)
	}

	// Part C: Privilege-escalation module REJECTS every escalation vector with witnesses.
	escMod := ir.NewModule("attenuation_fail")
	escMod.Funcs = []*ir.Func{
		{
			Name: "clock_ctl_callee",
			Uses: []ir.UsesRow{{Path: "/clock", Mode: ir.CapCtl}},
			Ret:  ir.TyVoid,
		},
		{
			Name: "escalating_caller",
			Uses: []ir.UsesRow{{Path: "/fs", Mode: ir.CapRO}},
			Ret:  ir.TyVoid,
			Body: []ir.Stmt{
				&ir.RforkBlock{
					Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1},
					Body: []ir.Stmt{
						// 1. Mode escalation: /fs:ro calling plan9::open(/fs/log, rw=4)
						&ir.Eval{Expr: &ir.Call{
							FuncName: "plan9::open",
							Args: []ir.Expr{
								&ir.ConstStr{Val: "/fs/log"},
								&ir.ConstInt{Ty: ir.TyU64, Val: uint64(ir.CapRW)},
							},
							Ty: ir.TyI64,
						}},
						// 2. Prefix boundary escape: /fs:ro must NOT authorize /fs2/secret
						&ir.Eval{Expr: &ir.Call{
							FuncName: "plan9::read_file",
							Args:     []ir.Expr{&ir.ConstStr{Val: "/fs2/secret"}},
							Ty:       ir.TySliceU8,
						}},
						// 3. Callee escalation inside rfork: /clock:ctl not granted
						&ir.Eval{Expr: &ir.Call{FuncName: "clock_ctl_callee", Ty: ir.TyVoid}},
						// 4. Bind escape from /etc/passwd onto /fs/shadow
						&ir.BindStmt{
							Source: &ir.ConstStr{Val: "/etc/passwd"},
							Target: &ir.ConstStr{Val: "/fs/shadow"},
						},
					},
				},
			},
		},
	}
	escRep := verify.VerifyNamespaceAttenuation(escMod)
	if escRep.OK {
		t.Fatalf("expected escalating module to FAIL attenuation check")
	}
	if len(escRep.Violations) < 5 {
		t.Fatalf("expected >= 5 privilege-escalation witnesses (open rw, /fs2 escape, callee /clock:ctl, bind src, bind tgt), got %d: %+v",
			len(escRep.Violations), escRep.Violations)
	}
	var gotPaths []string
	for _, v := range escRep.Violations {
		gotPaths = append(gotPaths, v.Kind+":"+v.Need.String())
	}
	joined := strings.Join(gotPaths, " | ")
	for _, want := range []string{
		"/fs/log:rw",
		"/fs2/secret:ro",
		"rfork_escalation:/clock:ctl",
		"rfork_escalation:/etc/passwd:ro",
		"rfork_escalation:/fs/shadow:ctl",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("attenuation violations missing %q, got: %s", want, joined)
		}
	}
	t.Logf("Escalation witnesses: %s", joined)
}

func TestContractsNoCatalogDependency(t *testing.T) {
	testDeps, err := exec.Command("go", "list", "-test", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -test -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(testDeps)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" {
			t.Fatalf("verify tests must NEVER import aggregate gotreesitter/grammars catalog, found %q", dep)
		}
	}
}
