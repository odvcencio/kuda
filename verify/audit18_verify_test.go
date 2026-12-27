package verify_test

import (
	"errors"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func TestAudit18ContractDivNonZeroAndNestedIndexOrder(t *testing.T) {
	// 1. `while d == 0 { break }; return 1 / d;` must NOT prove `d != 0`.
	modBreak := ir.NewModule("while_break_div")
	divBreak := &ir.Binary{
		Op:    "/",
		Left:  &ir.ConstInt{Ty: ir.TyI64, Val: 1},
		Right: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
		Ty:    ir.TyI64,
	}
	modBreak.Funcs = append(modBreak.Funcs, &ir.Func{
		Name:  "break_div",
		Pub:   true,
		Attrs: []string{"prove_elided"},
		Params: []ir.Local{
			{ID: 0, Name: "d", RawName: "d", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.While{
				Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool},
				Body: []ir.Stmt{&ir.Break{}},
			},
			&ir.Return{Val: divBreak},
		},
	})
	repBreak, err := verify.CheckModuleContracts(modBreak, nil)
	if err != nil {
		t.Fatalf("CheckModuleContracts: %v", err)
	}
	if repBreak.Summary.GuardsElided != 0 {
		t.Fatalf("while d==0 { break } falsely proved div_non_zero: %s", repBreak.Format())
	}
	var poErr *verify.ProofOptError
	if _, err := verify.OptimizeWithContractProofs(modBreak); !errors.As(err, &poErr) || poErr.Code != verify.DiagProveElidedFailed {
		t.Fatalf("expected KD2505 on while-break div, got %T: %v", err, err)
	}

	// 2. Narrowing cast `256 -> u8` must NOT inherit nonzero proof from 256.
	modCast := ir.NewModule("narrow_cast_div")
	modCast.Funcs = append(modCast.Funcs, &ir.Func{
		Name:  "narrow_div",
		Pub:   true,
		Attrs: []string{"prove_elided"},
		Locals: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyU64},
			{ID: 1, Name: "d8", RawName: "d8", Type: ir.TyU8},
		},
		Ret: ir.TyU8,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 256}},
			&ir.LocalSet{LocalID: 1, Val: &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyU64}, DstTy: ir.TyU8}},
			&ir.Return{Val: &ir.Binary{Op: "/", Left: &ir.ConstInt{Ty: ir.TyU8, Val: 10}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyU8}, Ty: ir.TyU8}},
		},
	})
	if _, err := verify.OptimizeWithContractProofs(modCast); !errors.As(err, &poErr) || poErr.Code != verify.DiagProveElidedFailed {
		t.Fatalf("expected KD2505 on narrowing cast u64->u8 div, got %T: %v", err, err)
	}

	// 3. Aliasing MemStore / mutating call invalidates address-taken divisor fact.
	modAlias := ir.NewModule("alias_div")
	modAlias.Funcs = append(modAlias.Funcs, &ir.Func{
		Name:  "alias_div",
		Pub:   true,
		Attrs: []string{"prove_elided"},
		Params: []ir.Local{
			{ID: 0, Name: "p", RawName: "p", Type: ir.PtrOf(ir.TyI64, true), IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 1, Name: "d", RawName: "d", Type: ir.TyI64, Mutable: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 5}},
			&ir.Eval{Expr: &ir.Call{FuncName: "maybe_zero", Args: []ir.Expr{&ir.Unary{Op: "&mut", Operand: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, Ty: ir.PtrOf(ir.TyI64, true)}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.Binary{Op: "/", Left: &ir.ConstInt{Ty: ir.TyI64, Val: 10}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, Ty: ir.TyI64}},
		},
	})
	if _, err := verify.OptimizeWithContractProofs(modAlias); !errors.As(err, &poErr) || poErr.Code != verify.DiagProveElidedFailed {
		t.Fatalf("expected KD2505 after mutating call on &mut divisor, got %T: %v", err, err)
	}

	// 4. Nested `a[b[i]]` on the same line: outer proven, inner unproven -> outer gets proof, inner MUST NOT!
	sliceI32 := ir.SliceOf(ir.TyI32, false)
	modNested := ir.NewModule("nested_idx")
	pos := ir.Pos{Line: 7, Col: 5}
	inner := &ir.IndexGet{
		Base:  &ir.LocalGet{LocalID: 1, Ty: sliceI32}, // b
		Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}, // i (unproven against b!)
		Ty:    ir.TyI32,
	}
	outer := &ir.IndexGet{
		Base:  &ir.LocalGet{LocalID: 0, Ty: ir.ArrayOf(ir.TyI32, 4)}, // a: [4]i32
		Index: inner,
		Ty:    ir.TyI32,
	}
	modNested.Funcs = append(modNested.Funcs, &ir.Func{
		Name: "nested_read",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ir.ArrayOf(ir.TyI32, 4), IsParam: true},
			{ID: 1, Name: "b", RawName: "b", Type: sliceI32, IsParam: true},
			{ID: 2, Name: "i", RawName: "i", Type: ir.TyI64, IsParam: true},
		},
		Ret:  ir.TyI32,
		Body: []ir.Stmt{&ir.Return{Pos: pos, Val: outer}},
	})
	resNested, err := verify.OptimizeWithContractProofs(modNested)
	if err != nil {
		t.Fatalf("nested OptimizeWithContractProofs: %v", err)
	}
	// Verify no hint swapped inner's unproven bounds onto outer.
	if outer.CheckElided {
		t.Fatalf("outer a[b[i]] with unproven b[i] value must not be stamped CheckElided: %+v", resNested.Hints)
	}
	if inner.CheckElided {
		t.Fatalf("inner b[i] with unproven i must not be stamped CheckElided: %+v", resNested.Hints)
	}
}

func TestAudit18MIRIMemStoreFailClosedAndMulOverflow(t *testing.T) {
	sliceI64 := ir.SliceOf(ir.TyI64, true)
	mod := ir.NewModule("miri_audit18")
	mod.Funcs = []*ir.Func{
		{
			Name: "memstore_ok",
			Pub:  true,
			Locals: []ir.Local{
				{ID: 0, Name: "buf", RawName: "buf", Type: sliceI64},
			},
			Ret: ir.TyI64,
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 0, Val: &ir.SliceMake{Len: &ir.ConstInt{Ty: ir.TyUsize, Val: 4}, Ty: sliceI64}},
				&ir.MemStore{Kind: ir.TypeI64, Addr: &ir.LocalGet{LocalID: 0, Ty: sliceI64}, Offset: 2, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 42}},
				&ir.Return{Val: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: sliceI64}, Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 2}, Ty: ir.TyI64}},
			},
		},
		{
			Name: "memstore_oob",
			Pub:  true,
			Locals: []ir.Local{
				{ID: 0, Name: "buf", RawName: "buf", Type: sliceI64},
			},
			Ret: ir.TyVoid,
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 0, Val: &ir.SliceMake{Len: &ir.ConstInt{Ty: ir.TyUsize, Val: 2}, Ty: sliceI64}},
				&ir.MemStore{Kind: ir.TypeI64, Addr: &ir.LocalGet{LocalID: 0, Ty: sliceI64}, Offset: 5, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 1}},
			},
		},
		{
			Name: "unsupported_stmt",
			Pub:  true,
			Ret:  ir.TyVoid,
			Body: []ir.Stmt{&ir.SendStmt{}},
		},
		{
			Name: "unsupported_expr", Ret: ir.TyF64,
			Body: []ir.Stmt{&ir.Return{Val: &ir.HostGetProp{Obj: &ir.ConstNull{Ty: ir.TyAny}, Prop: "missing", Ty: ir.TyF64}}},
		},
		{
			Name: "unsupported_math", Ret: ir.TyF64,
			Body: []ir.Stmt{&ir.Return{Val: &ir.MathUnary{Op: "f64_unknown", Arg: &ir.ConstFloat{Ty: ir.TyF64, Val: 4.0}, Ty: ir.TyF64}}},
		},
		{
			Name: "sqrt",
			Pub:  true,
			Ret:  ir.TyF64,
			Body: []ir.Stmt{&ir.Return{Val: &ir.MathUnary{Op: "f64_sqrt", Arg: &ir.ConstFloat{Ty: ir.TyF64, Val: 4.0}, Ty: ir.TyF64}}},
		},
		{
			Name: "unknown_call",
			Pub:  true,
			Ret:  ir.TyI64,
			Body: []ir.Stmt{&ir.Return{Val: &ir.Call{FuncName: "missing_fn", Ty: ir.TyI64}}},
		},
		{
			Name: "mul_neg_one_min",
			Pub:  true,
			Ret:  ir.TyI64,
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Binary{
					Op:    "*",
					Left:  &ir.ConstInt{Ty: ir.TyI64, Val: ^uint64(0)},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: uint64(1) << 63},
					Ty:    ir.TyI64,
				}},
			},
		},
	}

	root, err := verify.EvalMIRI(mod, "sqrt", nil, verify.MiriConfig{})
	if err != nil || !root.OK || root.Value.Kind != verify.MiriFloat || root.Value.Float != 2 {
		t.Fatalf("sqrt(4) failed: %+v %v", root, err)
	}
	okRes, err := verify.EvalMIRI(mod, "memstore_ok", nil, verify.MiriConfig{})
	if err != nil || !okRes.OK || okRes.Value.Int != 42 {
		t.Fatalf("memstore_ok failed: res=%+v err=%v", okRes, err)
	}
	for _, tc := range []struct {
		fn   string
		kind string
	}{
		{"memstore_oob", "oob"},
		{"unsupported_stmt", "unsupported_stmt"},
		{"unsupported_expr", "unsupported_expr"},
		{"unsupported_math", "unsupported_math"},
		{"unknown_call", "unsupported_call"},
		{"mul_neg_one_min", "signed_overflow"},
	} {
		r, err := verify.EvalMIRI(mod, tc.fn, nil, verify.MiriConfig{StrictOverflow: true})
		if err != nil || r.OK || len(r.Violations) == 0 || r.Violations[0].Kind != tc.kind {
			t.Fatalf("%s expected violation %q, got res=%+v err=%v", tc.fn, tc.kind, r, err)
		}
	}
}

func TestAudit18ConstTimeInterproceduralGlobalsAndMem(t *testing.T) {
	mod := ir.NewModule("ct_audit18")
	mod.Globals = []*ir.Global{
		{ID: 0, Name: "g_stash", Type: ir.TyU32},
	}
	mod.Funcs = []*ir.Func{
		// 1. Unmarked helper receiving secret arg branches on it -> MUST trigger KD4401!
		{
			Name: "unmarked_branch_helper",
			Params: []ir.Local{
				{ID: 0, Name: "x", RawName: "x", Type: ir.TyU32, IsParam: true},
			},
			Ret: ir.TyU32,
			Body: []ir.Stmt{
				&ir.If{
					Cond: &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 1}}},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			},
		},
		{
			Name:  "caller_to_helper",
			Attrs: []string{"constant_time"},
			Params: []ir.Local{
				{ID: 0, Name: "secret_k", RawName: "secret_k", Type: ir.TyU32, IsParam: true},
			},
			Ret: ir.TyU32,
			Body: []ir.Stmt{
				&ir.Return{Val: &ir.Call{FuncName: "unmarked_branch_helper", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}}, Ty: ir.TyU32}},
			},
		},
		// 2. Global laundering: secret stored to g_stash, unmarked reader branches on g_stash!
		{
			Name:  "stash_secret",
			Attrs: []string{"constant_time"},
			Params: []ir.Local{
				{ID: 0, Name: "secret_g", RawName: "secret_g", Type: ir.TyU32, IsParam: true},
			},
			Ret:  ir.TyVoid,
			Body: []ir.Stmt{&ir.GlobalSet{GlobalID: 0, Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}}},
		},
		{
			Name: "read_stashed_global",
			Ret:  ir.TyU32,
			Body: []ir.Stmt{
				&ir.If{
					Cond: &ir.Binary{Op: "!=", Left: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 7}}},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			},
		},
		// 3. Memory laundering: MemStore secret -> MemLoad -> branch!
		{
			Name:  "mem_launder",
			Attrs: []string{"constant_time"},
			Params: []ir.Local{
				{ID: 0, Name: "p", RawName: "p", Type: ir.PtrOf(ir.TyU32, true), IsParam: true},
				{ID: 1, Name: "secret_m", RawName: "secret_m", Type: ir.TyU32, IsParam: true},
			},
			Locals: []ir.Local{
				{ID: 2, Name: "v", RawName: "v", Type: ir.TyU32},
			},
			Ret: ir.TyU32,
			Body: []ir.Stmt{
				&ir.MemStore{Kind: ir.TypeU32, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.PtrOf(ir.TyU32, true)}, Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}},
				&ir.LocalSet{LocalID: 2, Val: &ir.MemLoad{Kind: ir.TypeU32, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.PtrOf(ir.TyU32, true)}, Ty: ir.TyU32}},
				&ir.If{
					Cond: &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 9}}},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			},
		},
	}

	rep, err := verify.VerifyConstantTime(mod)
	if err != nil {
		t.Fatalf("VerifyConstantTime: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected KD4401 violations across helper, global, and memory taint flows, got Passed=true")
	}
	hitFn := make(map[string]bool)
	for _, v := range rep.Violations {
		if v.Code != verify.DiagConstantTimeViolation {
			t.Fatalf("unexpected diagnostic code: %+v", v)
		}
		hitFn[v.Func] = true
	}
	for _, want := range []string{"unmarked_branch_helper", "read_stashed_global", "mem_launder"} {
		if !hitFn[want] {
			t.Fatalf("expected KD4401 in %q, got violations=%+v", want, rep.Violations)
		}
	}
}
