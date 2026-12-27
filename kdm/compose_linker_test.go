package kdm

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

type unknownTestExpr struct{}

func (*unknownTestExpr) Type() ir.Type { return ir.TyI64 }

type unknownTestStmt struct{}

func (*unknownTestStmt) StmtPos() ir.Pos { return ir.Pos{} }

func TestKDImportLinkerRemapsAllNestedNodesAndFailsClosed(t *testing.T) {
	helperFn := &ir.Func{
		Name:    "helper",
		Ret:     ir.TyI64,
		Targets: ir.TargetWasm32,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyI64}},
		},
	}
	entryFn := &ir.Func{
		Name:    "entry",
		Pub:     true,
		Ret:     ir.TyI64,
		Targets: ir.TargetWasm32,
		Body: []ir.Stmt{
			&ir.ArenaBlock{
				LocalID:  1,
				Name:     "a",
				Capacity: &ir.Call{FuncName: "helper", Ty: ir.TyI64},
				Body: []ir.Stmt{
					&ir.Defer{Body: []ir.Stmt{
						&ir.Eval{Expr: &ir.Call{FuncName: "helper", Ty: ir.TyI64}},
					}},
					&ir.MemCopy{
						Dst: &ir.SlicePtr{Slice: &ir.SliceSub{Slice: &ir.ConstBytes{Val: []byte("abcd")}, Start: &ir.Call{FuncName: "helper", Ty: ir.TyI64}, End: &ir.ConstInt{Val: 2, Ty: ir.TyUsize}}},
						Src: &ir.ConstInt{Val: 0, Ty: ir.TyU32},
						Len: &ir.ConstInt{Val: 1, Ty: ir.TyU32},
					},
					&ir.MemZero{
						Dst: &ir.ConstInt{Val: 0, Ty: ir.TyU32},
						Len: &ir.Call{FuncName: "helper", Ty: ir.TyI64},
					},
					&ir.RforkBlock{
						Flags: &ir.Call{FuncName: "helper", Ty: ir.TyI64},
						Body: []ir.Stmt{
							&ir.Eval{Expr: &ir.StructLit{StructName: "S", Fields: []ir.StructLitField{{Name: "v", Val: &ir.Call{FuncName: "helper", Ty: ir.TyI64}}}}},
							&ir.Eval{Expr: &ir.ArrayLit{Elems: []ir.Expr{&ir.Call{FuncName: "helper", Ty: ir.TyI64}}}},
							&ir.Eval{Expr: &ir.MemEq{A: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyI64}, B: &ir.ConstInt{Val: 0, Ty: ir.TyU32}, Len: &ir.ConstInt{Val: 4, Ty: ir.TyU32}}},
							&ir.Eval{Expr: &ir.TryExpr{Operand: &ir.Call{FuncName: "helper", Ty: ir.TyI64}, Ty: ir.TyI64}},
							&ir.Fail{Val: &ir.Call{FuncName: "helper", Ty: ir.TyI64}},
						},
					},
				},
			},
		},
	}

	km := &KDModule{
		Alias: "m",
		Module: &ir.Module{
			Globals: []*ir.Global{{ID: 0, Name: "g0", Type: ir.TyI64, InitU64: 7}},
			Funcs:   []*ir.Func{helperFn, entryFn},
		},
		Funcs:  map[string]*ir.Func{"helper": helperFn, "entry": entryFn},
		PubFns: map[string]*ir.Func{"entry": entryFn},
	}

	// Pre-populate 1 island signal global so imported global 0 MUST shift to ID 1.
	island := ir.NewModule("island")
	island.Globals = []*ir.Global{{ID: 0, Name: "sig0", Type: ir.TyI64}}
	linker := newKDImportLinker(island, map[string]*KDModule{"m": km})

	mangled, _, err := linker.ensureFunc("m", "entry")
	if err != nil {
		t.Fatalf("ensureFunc failed: %v", err)
	}
	if mangled != "__kdmod_m_entry" {
		t.Fatalf("unexpected mangled name: %s", mangled)
	}
	if len(island.Globals) != 2 || island.Globals[1].ID != 1 {
		t.Fatalf("expected shifted global ID 1, got %+v", island.Globals)
	}
	var linkedEntry, linkedHelper *ir.Func
	for _, f := range island.Funcs {
		if f.Name == "__kdmod_m_entry" {
			linkedEntry = f
		}
		if f.Name == "__kdmod_m_helper" {
			linkedHelper = f
		}
	}
	if linkedEntry == nil || linkedHelper == nil {
		t.Fatalf("expected both entry and helper linked, got %d funcs", len(island.Funcs))
	}
	// Verify helper's GlobalGet shifted 0 -> 1 and entry's nested ArenaBlock/Defer/RforkBlock calls remapped.
	if gg := linkedHelper.Body[0].(*ir.Return).Val.(*ir.GlobalGet); gg.GlobalID != 1 {
		t.Fatalf("expected remapped GlobalID=1 in helper, got %d", gg.GlobalID)
	}
	ab := linkedEntry.Body[0].(*ir.ArenaBlock)
	if ab.Capacity.(*ir.Call).FuncName != "__kdmod_m_helper" {
		t.Fatalf("ArenaBlock.Capacity not remapped: %+v", ab.Capacity)
	}
	defCall := ab.Body[0].(*ir.Defer).Body[0].(*ir.Eval).Expr.(*ir.Call)
	if defCall.FuncName != "__kdmod_m_helper" {
		t.Fatalf("Defer call not remapped: %+v", defCall)
	}
	slCall := ab.Body[1].(*ir.MemCopy).Dst.(*ir.SlicePtr).Slice.(*ir.SliceSub).Start.(*ir.Call)
	if slCall.FuncName != "__kdmod_m_helper" {
		t.Fatalf("SliceSub.Start call not remapped: %+v", slCall)
	}
	rf := ab.Body[3].(*ir.RforkBlock)
	if rf.Flags.(*ir.Call).FuncName != "__kdmod_m_helper" {
		t.Fatalf("RforkBlock.Flags call not remapped: %+v", rf.Flags)
	}
	if rf.Body[0].(*ir.Eval).Expr.(*ir.StructLit).Fields[0].Val.(*ir.Call).FuncName != "__kdmod_m_helper" {
		t.Fatalf("StructLit field call not remapped")
	}
	if rf.Body[1].(*ir.Eval).Expr.(*ir.ArrayLit).Elems[0].(*ir.Call).FuncName != "__kdmod_m_helper" {
		t.Fatalf("ArrayLit elem call not remapped")
	}
	if rf.Body[2].(*ir.Eval).Expr.(*ir.MemEq).A.(*ir.GlobalGet).GlobalID != 1 {
		t.Fatalf("MemEq.A GlobalID not remapped")
	}
	if rf.Body[3].(*ir.Eval).Expr.(*ir.TryExpr).Operand.(*ir.Call).FuncName != "__kdmod_m_helper" {
		t.Fatalf("TryExpr.Operand call not remapped")
	}
	if rf.Body[4].(*ir.Fail).Val.(*ir.Call).FuncName != "__kdmod_m_helper" {
		t.Fatalf("Fail.Val call not remapped")
	}

	// Verify fail-closed errors on unknown future Expr and Stmt types.
	badExprFn := &ir.Func{Name: "bad_expr", Pub: true, Body: []ir.Stmt{&ir.Eval{Expr: &unknownTestExpr{}}}}
	badStmtFn := &ir.Func{Name: "bad_stmt", Pub: true, Body: []ir.Stmt{&unknownTestStmt{}}}
	badMod := &KDModule{
		Alias:  "b",
		Module: &ir.Module{Funcs: []*ir.Func{badExprFn, badStmtFn}},
		Funcs:  map[string]*ir.Func{"bad_expr": badExprFn, "bad_stmt": badStmtFn},
	}
	badLinker := newKDImportLinker(ir.NewModule("bad"), map[string]*KDModule{"b": badMod})
	if _, _, err := badLinker.ensureFunc("b", "bad_expr"); err == nil || !strings.Contains(err.Error(), "unsupported MIR expression") {
		t.Fatalf("expected fail-closed unsupported MIR expression error, got %v", err)
	}
	if _, _, err := badLinker.ensureFunc("b", "bad_stmt"); err == nil || !strings.Contains(err.Error(), "unsupported MIR statement") {
		t.Fatalf("expected fail-closed unsupported MIR statement error, got %v", err)
	}
}
