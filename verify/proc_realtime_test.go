package verify

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestRealtimeRejectsProcRun(t *testing.T) {
	fn := &ir.Func{
		Name:  "tick",
		Attrs: []string{"realtime"},
		Ret:   ir.TyI32,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{FuncName: "proc::run", Ty: ir.ResultOf(ir.TyI32, nil)}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}
	rep, err := VerifyRealtime(&ir.Module{Funcs: []*ir.Func{fn}})
	if err != nil {
		t.Fatalf("VerifyRealtime error: %v", err)
	}
	if rep.Passed || len(rep.Violations) == 0 {
		t.Fatalf("expected @realtime violation for proc::run, got %+v", rep)
	}
	if !strings.Contains(rep.Format(), rtBlock) {
		t.Fatalf("expected blocking syscall reason, got: %s", rep.Format())
	}

	if got := rtCapability("/proc/exec"); got != rtBlock {
		t.Fatalf("expected rtCapability(/proc/exec) = %q, got %q", rtBlock, got)
	}
	if got := rtCapability("/proc"); got != rtBlock {
		t.Fatalf("expected rtCapability(/proc) = %q, got %q", rtBlock, got)
	}
}
