package wasm32

import (
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestFrameReclamation(t *testing.T) {
	mod := ir.NewModule("ownership")
	call := func(name string) ir.Stmt { return &ir.Eval{Expr: &ir.Call{FuncName: name, Ty: ir.TyVoid}} }
	mod.Funcs = []*ir.Func{
		{Name: "leaf"},
		{Name: "first", Body: []ir.Stmt{call("second"), call("leaf")}},
		{Name: "second", Body: []ir.Stmt{call("first")}},
		{Name: "caller", Body: []ir.Stmt{call("unsafeA")}},
		{Name: "unsafeA", Body: []ir.Stmt{call("unsafeB")}},
		{Name: "unsafeB", Body: []ir.Stmt{call("unsafeA"), &ir.Defer{Body: []ir.Stmt{call("arena.alloc")}}}},
		{Name: "foreign", Body: []ir.Stmt{call("external")}},
	}
	private := privateFrames(mod)
	for _, fn := range mod.Funcs {
		want := fn.Name == "leaf" || fn.Name == "first" || fn.Name == "second"
		if private[fn.Name] != want {
			t.Errorf("reclaiming %s = %t, want %t", fn.Name, private[fn.Name], want)
		}
	}
}
