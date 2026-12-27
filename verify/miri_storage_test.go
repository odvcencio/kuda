package verify_test

import (
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
	"testing"
)

func TestMIRIGlobalReference(t *testing.T) {
	// Give the global an ID distinct from its position. It must retain a
	// stable address across a direct assignment and reset on each evaluation.
	m := ir.NewModule("cells")
	m.Globals = []*ir.Global{{ID: 7, Name: "tick", Type: ir.TyI64, InitU64: 40}}
	tick := &ir.GlobalGet{GlobalID: 7, Ty: ir.TyI64}
	ptr := ir.RefOf(ir.TyI64, true)
	addr := &ir.LocalGet{LocalID: 0, Ty: ptr}
	plusOne := func(x ir.Expr) ir.Expr {
		return &ir.Binary{Ty: ir.TyI64, Op: "+", Left: x, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1}}
	}
	m.Funcs = []*ir.Func{{Name: "step", Ret: ir.TyI64, Locals: []ir.Local{{ID: 0, Name: "p", Type: ptr}}, Body: []ir.Stmt{
		&ir.LocalSet{LocalID: 0, Val: &ir.Unary{Op: "&mut", Ty: ptr, Operand: tick}},
		&ir.GlobalSet{GlobalID: 7, Val: plusOne(tick)},
		&ir.MemStore{Kind: ir.TypeI64, Addr: addr, Val: plusOne(&ir.Unary{Ty: ir.TyI64, Op: "*", Operand: addr})},
		&ir.Return{Val: tick},
	}}}
	for range 2 {
		r, err := verify.EvalMIRI(m, "step", nil, verify.MiriConfig{})
		if err != nil || !r.OK || r.Value.Kind != verify.MiriInt || r.Value.Int != 42 {
			t.Fatalf("global update = %+v, %v", r, err)
		}
	}
}

func TestMIRIRejectsInvalidAccess(t *testing.T) {
	m := ir.NewModule("invalid")
	m.Globals = []*ir.Global{{ID: 1, Name: "n", Type: ir.TyI64}}
	shared := &ir.Unary{Op: "&", Ty: ir.RefOf(ir.TyI64, false), Operand: &ir.GlobalGet{GlobalID: 1, Ty: ir.TyI64}}
	one := &ir.ConstInt{Ty: ir.TyI64, Val: 1}
	for _, tc := range []struct {
		kind, code string
		bad        ir.Stmt
	}{
		{"aliasing_violation", verify.DiagMIRIAlias, &ir.MemStore{Kind: ir.TypeI64, Addr: shared, Val: one}},
		{"unknown_global", verify.DiagMIRIUB, &ir.GlobalSet{GlobalID: 17, Val: one}},
		{"unsupported_binary", verify.DiagMIRIUB, &ir.Return{Val: &ir.Binary{Op: "bad", Ty: ir.TyI64, Left: one, Right: one}}},
		{"unsupported_call", verify.DiagMIRIUB, &ir.Return{Val: &ir.Call{FuncName: "unwrap_or", Args: []ir.Expr{one}, Ty: ir.TyI64}}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			m.Funcs = []*ir.Func{{Name: "invalid", Ret: ir.TyI64, Body: []ir.Stmt{tc.bad}}}
			r, err := verify.EvalMIRI(m, "invalid", nil, verify.MiriConfig{})
			if err != nil || r.OK || len(r.Violations) != 1 || r.Violations[0].Kind != tc.kind || r.Violations[0].Code != tc.code {
				t.Fatalf("got %+v, %v", r, err)
			}
		})
	}
}
