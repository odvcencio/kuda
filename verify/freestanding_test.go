package verify

import (
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func hasViolation(rep *FreestandingReport, code string) bool {
	for _, v := range rep.Violations {
		if v.Code == code {
			return true
		}
	}
	return false
}

func TestFreestandingCleanBudgetAndNoPanic(t *testing.T) {
	mod := ir.NewModule("clean_bare")
	helper := &ir.Func{
		Name:   "helper",
		Ret:    ir.TyI64,
		Params: []ir.Local{{ID: 0, Name: "x", Type: ir.TyI64}},
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Binary{
				Op:    "+",
				Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
				Right: &ir.ConstInt{Ty: ir.TyI64, Val: 7},
				Ty:    ir.TyI64,
			}},
		},
	}
	mainFn := &ir.Func{
		Name:  "main",
		Pub:   true,
		Ret:   ir.TyI32,
		Attrs: []string{"no_panic", "budget(stack=4KiB, alloc=0B, steps=1000)"},
		Locals: []ir.Local{
			{ID: 0, Name: "acc", Type: ir.TyI64},
			{ID: 1, Name: "i", Type: ir.TyI64},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 0}},
			&ir.ForRange{
				ItemID: 1,
				Start:  &ir.ConstInt{Ty: ir.TyI64, Val: 0},
				End:    &ir.ConstInt{Ty: ir.TyI64, Val: 10},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 0, Val: &ir.Binary{
						Op:    "+",
						Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
						Right: &ir.Call{FuncName: "helper", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyI64}}, Ty: ir.TyI64},
						Ty:    ir.TyI64,
					}},
				},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}
	mod.Funcs = []*ir.Func{helper, mainFn}

	rep, err := AnalyzeFreestanding(mod)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding: %v", err)
	}
	if !rep.Passed {
		t.Fatalf("expected clean freestanding report, got:\n%s", rep.Format())
	}
	if rep.StackPeakBytes <= 0 || rep.StackPeakBytes >= 4096 {
		t.Fatalf("expected 0 < StackPeakBytes < 4096, got %d", rep.StackPeakBytes)
	}
	if !rep.NoPanicProven {
		t.Fatalf("expected NoPanicProven=true")
	}
	if rep.AllocBytes != 0 {
		t.Fatalf("expected AllocBytes=0, got %d", rep.AllocBytes)
	}
	t.Logf("%s", rep.Format())
}

func TestFreestandingDetectsNoPanicStackAndWCETViolations(t *testing.T) {
	t.Run("KD3204_unchecked_div_and_index", func(t *testing.T) {
		mod := ir.NewModule("panic_div")
		callee := &ir.Func{
			Name:   "unsafe_div",
			Ret:    ir.TyI64,
			Params: []ir.Local{{ID: 0, Name: "a", Type: ir.TyI64}, {ID: 1, Name: "b", Type: ir.TyI64}},
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Binary{
					Op:    "/",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
					Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
					Ty:    ir.TyI64,
				}},
			},
		}
		caller := &ir.Func{
			Name:   "entry",
			Ret:    ir.TyI64,
			Attrs:  []string{"no_panic"},
			Params: []ir.Local{{ID: 0, Name: "b", Type: ir.TyI64}},
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Call{
					FuncName: "unsafe_div",
					Args:     []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 10}, &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
					Ty:       ir.TyI64,
				}},
			},
		}
		mod.Funcs = []*ir.Func{callee, caller}
		rep, err := AnalyzeFreestanding(mod)
		if err != nil {
			t.Fatalf("AnalyzeFreestanding: %v", err)
		}
		if rep.Passed || !hasViolation(rep, DiagNoPanicViolated) {
			t.Fatalf("expected KD3204 violation, got:\n%s", rep.Format())
		}

		// Marking the division CheckElided (as proof-opt does) clears KD3204.
		callee.Body[0].(*ir.Return).Val.(*ir.Binary).CheckElided = true
		rep2, err := AnalyzeFreestanding(mod)
		if err != nil {
			t.Fatalf("AnalyzeFreestanding(elided): %v", err)
		}
		if !rep2.Passed || !rep2.NoPanicProven {
			t.Fatalf("expected proven no_panic after CheckElided, got:\n%s", rep2.Format())
		}
	})

	t.Run("KD8003_unbounded_recursion_and_stack_overflow", func(t *testing.T) {
		mod := ir.NewModule("rec_stack")
		rec := &ir.Func{
			Name:   "rec",
			Ret:    ir.TyI64,
			Attrs:  []string{"budget(stack=4KiB)"},
			Params: []ir.Local{{ID: 0, Name: "n", Type: ir.TyI64}},
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Call{
					FuncName: "rec",
					Args:     []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
					Ty:       ir.TyI64,
				}},
			},
		}
		big := &ir.Func{
			Name:   "big_frame",
			Ret:    ir.TyI32,
			Attrs:  []string{"budget(stack=1KiB)"},
			Locals: []ir.Local{{ID: 0, Name: "buf", Type: ir.ArrayOf(ir.TyU8, 2048)}},
			Body:   []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
		}
		mod.Funcs = []*ir.Func{rec, big}
		rep, err := AnalyzeFreestanding(mod)
		if err != nil {
			t.Fatalf("AnalyzeFreestanding: %v", err)
		}
		if rep.Passed || !hasViolation(rep, DiagStackBudget) {
			t.Fatalf("expected KD8003 violation, got:\n%s", rep.Format())
		}
		var kd8003 int
		for _, v := range rep.Violations {
			if v.Code == DiagStackBudget {
				kd8003++
			}
		}
		if kd8003 < 2 {
			t.Fatalf("expected both recursion and frame-overflow KD8003 violations, got %d:\n%s", kd8003, rep.Format())
		}
	})

	t.Run("KD8005_and_KD8006_budget_steps", func(t *testing.T) {
		mod := ir.NewModule("wcet_fail")
		spin := &ir.Func{
			Name:   "spin",
			Ret:    ir.TyI64,
			Attrs:  []string{"budget(steps=100)"},
			Params: []ir.Local{{ID: 0, Name: "x", Type: ir.TyI64}},
			Body: []ir.Stmt{
				&ir.While{
					Cond: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool},
					Body: []ir.Stmt{
						&ir.LocalSet{LocalID: 0, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1}, Ty: ir.TyI64}},
					},
				},
				&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
			},
		}
		over := &ir.Func{
			Name:  "over",
			Ret:   ir.TyI64,
			Attrs: []string{"budget(steps=10)"},
			Body: []ir.Stmt{
				&ir.ForRange{
					ItemID: 0,
					Start:  &ir.ConstInt{Ty: ir.TyI64, Val: 0},
					End:    &ir.ConstInt{Ty: ir.TyI64, Val: 50},
					Body:   []ir.Stmt{&ir.Eval{Expr: &ir.ConstInt{Ty: ir.TyI64, Val: 1}}},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI64, Val: 0}},
			},
		}
		mod.Funcs = []*ir.Func{spin, over}
		rep, err := AnalyzeFreestanding(mod)
		if err != nil {
			t.Fatalf("AnalyzeFreestanding: %v", err)
		}
		if rep.Passed || !hasViolation(rep, DiagStepBudget) {
			t.Fatalf("expected KD8005 violation, got:\n%s", rep.Format())
		}
		if fv := CheckStepFuel(101, 100); fv == nil || fv.Code != DiagStepFuelExhaust {
			t.Fatalf("expected KD8006 from CheckStepFuel(101, 100), got %+v", fv)
		}
		if fv := CheckStepFuel(100, 100); fv != nil {
			t.Fatalf("expected nil from CheckStepFuel(100, 100), got %+v", fv)
		}
	})
}
