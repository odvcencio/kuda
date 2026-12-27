package ir

import "testing"

func TestElideDebugPrints(t *testing.T) {
	makeMod := func() *Module {
		return &Module{
			Package: "dp",
			Funcs: []*Func{
				{
					Name: "pure_debug",
					Ret:  TyVoid,
					Body: []Stmt{
						&Eval{Expr: &Call{FuncName: "print", Args: []Expr{&ConstStr{Val: "a"}}, Ty: TyVoid}},
						&Eval{Expr: &Call{FuncName: "println", Args: []Expr{&ConstStr{Val: "b"}}, Ty: TyVoid}},
						&Eval{Expr: &Call{FuncName: "eprint", Args: []Expr{&ConstStr{Val: "c"}}, Ty: TyVoid}},
						&Eval{Expr: &Call{FuncName: "eprintln", Args: []Expr{&ConstStr{Val: "d"}}, Ty: TyVoid}},
					},
				},
				{
					Name: "cap_stdout",
					Ret:  TyVoid,
					Uses: []UsesRow{{Path: "/io/stdout", Mode: CapWO}},
					Body: []Stmt{
						&Eval{Expr: &Call{FuncName: "println", Args: []Expr{&ConstStr{Val: "out"}}, Ty: TyVoid}},
						&Eval{Expr: &Call{FuncName: "eprintln", Args: []Expr{&ConstStr{Val: "err"}}, Ty: TyVoid}},
					},
				},
				{
					Name: "cap_stderr",
					Ret:  TyVoid,
					Uses: []UsesRow{{Path: "/io/stderr", Mode: CapWO}},
					Body: []Stmt{
						&Eval{Expr: &Call{FuncName: "println", Args: []Expr{&ConstStr{Val: "out"}}, Ty: TyVoid}},
						&Eval{Expr: &Call{FuncName: "eprintln", Args: []Expr{&ConstStr{Val: "err"}}, Ty: TyVoid}},
					},
				},
				{
					Name:  "rt_fn",
					Attrs: []string{"realtime"},
					Ret:   TyVoid,
					Body: []Stmt{
						&If{
							Cond: &ConstBool{Val: true},
							Then: []Stmt{
								&Eval{Expr: &Call{FuncName: "println", Args: []Expr{&ConstStr{Val: "rt_out"}}, Ty: TyVoid}},
								&Eval{Expr: &Call{FuncName: "eprintln", Args: []Expr{&ConstStr{Val: "rt_err"}}, Ty: TyVoid}},
							},
						},
					},
				},
			},
		}
	}

	// Release mode (debug=false): elides 4 pure + 1 unpermitted stderr + 1 unpermitted stdout + 2 realtime = 8.
	rel := makeMod()
	if got := ElideDebugPrints(rel, false); got != 8 {
		t.Fatalf("release: elided %d calls, want 8", got)
	}
	if len(rel.Funcs[0].Body) != 0 {
		t.Fatalf("pure_debug body len=%d, want 0", len(rel.Funcs[0].Body))
	}
	if len(rel.Funcs[1].Body) != 1 || rel.Funcs[1].Body[0].(*Eval).Expr.(*Call).FuncName != "println" {
		t.Fatalf("cap_stdout should keep only println, got %+v", rel.Funcs[1].Body)
	}
	if len(rel.Funcs[2].Body) != 1 || rel.Funcs[2].Body[0].(*Eval).Expr.(*Call).FuncName != "eprintln" {
		t.Fatalf("cap_stderr should keep only eprintln, got %+v", rel.Funcs[2].Body)
	}
	if len(rel.Funcs[3].Body[0].(*If).Then) != 0 {
		t.Fatalf("rt_fn should elide all prints even in release")
	}

	// Debug mode (debug=true): preserves non-realtime prints, still elides @realtime prints (2).
	dbg := makeMod()
	if got := ElideDebugPrints(dbg, true); got != 2 {
		t.Fatalf("debug: elided %d calls, want 2", got)
	}
	if len(dbg.Funcs[0].Body) != 4 {
		t.Fatalf("debug pure_debug should keep all 4 prints, got %d", len(dbg.Funcs[0].Body))
	}
	if len(dbg.Funcs[3].Body[0].(*If).Then) != 0 {
		t.Fatalf("debug rt_fn must still elide @realtime prints")
	}
}
