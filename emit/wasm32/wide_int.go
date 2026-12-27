package wasm32

import (
	"fmt"

	"github.com/odvcencio/kuda/emit/internal/gowide"
	"github.com/odvcencio/kuda/ir"
)

const wideStructName = "__kd_w128"

var wideStructTy = ir.StructType(wideStructName)
var widePtrTy = ir.PtrOf(wideStructTy, true)

// lowerWideIntModule lowers i128, u128, and MulHigh in mod into pure-WASM32
// i64/i32 operations backed by 16-byte {lo: u64 @ 0, hi: u64 @ 8} slots and
// bounded helper functions (zero recursion, zero allocations per op).
// Modules that do not use 128-bit integers or MulHigh are returned untouched.
func lowerWideIntModule(raw *ir.Module) *ir.Module {
	if !gowide.ModuleNeedsWideInt(raw) {
		return raw
	}
	mod := *raw
	mod.Structs = append([]*ir.StructDef(nil), raw.Structs...)
	mod.Consts = append([]*ir.ConstDef(nil), raw.Consts...)
	mod.Globals = append([]*ir.Global(nil), raw.Globals...)
	mod.Funcs = make([]*ir.Func, len(raw.Funcs))

	// Register canonical 16-byte, 8-byte-aligned {lo: u64 @ 0, hi: u64 @ 8} struct.
	if mod.StructByName(wideStructName) == nil {
		mod.Structs = append(mod.Structs, &ir.StructDef{
			Name:  wideStructName,
			Repr:  ir.ReprC,
			Size:  16,
			Align: 8,
			Fields: []ir.FieldLayout{
				{Name: "lo", Type: ir.TyU64, Offset: 0, Size: 8, Align: 8},
				{Name: "hi", Type: ir.TyU64, Offset: 8, Size: 8, Align: 8},
			},
		})
	}

	// Copy structs replacing i128/u128 fields with __kd_w128 (same size=16, align=8).
	for i, sd := range mod.Structs {
		if sd.Name == wideStructName {
			continue
		}
		needs := false
		for _, f := range sd.Fields {
			if gowide.TypeNeedsWideInt(f.Type) {
				needs = true
				break
			}
		}
		if !needs {
			continue
		}
		cp := *sd
		cp.Fields = make([]ir.FieldLayout, len(sd.Fields))
		for j, f := range sd.Fields {
			f.Type = mapWideType(f.Type)
			cp.Fields[j] = f
		}
		mod.Structs[i] = &cp
	}

	// Rewrite each user function to use __kd_w128 slots and helper calls.
	for i, fn := range raw.Funcs {
		mod.Funcs[i] = lowerWideFunc(fn)
	}

	// Append pure-WASM32 helper functions (compiled via ordinary i64/i32 bytecode).
	mod.Funcs = append(mod.Funcs, buildWideHelpers()...)
	return &mod
}

func mapWideType(t ir.Type) ir.Type {
	if t.Is128Bit() {
		return wideStructTy
	}
	if t.Elem != nil {
		e := mapWideType(*t.Elem)
		t.Elem = &e
	}
	if t.ErrType != nil {
		e := mapWideType(*t.ErrType)
		t.ErrType = &e
	}
	return t
}

type wideLowerCtx struct {
	fn       *ir.Func
	preStmts []ir.Stmt
	nextID   int
}

func (wc *wideLowerCtx) allocWideLocal() int {
	id := wc.nextID
	wc.nextID++
	wc.fn.Locals = append(wc.fn.Locals, ir.Local{
		ID:      id,
		Name:    fmt.Sprintf("__kw_%d", id),
		RawName: fmt.Sprintf("__kw_%d", id),
		Type:    wideStructTy,
		Mutable: true,
	})
	return id
}

func (wc *wideLowerCtx) allocTemp(ty ir.Type) int {
	id := wc.nextID
	wc.nextID++
	wc.fn.Locals = append(wc.fn.Locals, ir.Local{
		ID:      id,
		Name:    fmt.Sprintf("__kt_%d", id),
		RawName: fmt.Sprintf("__kt_%d", id),
		Type:    ty,
		Mutable: true,
	})
	return id
}

func (wc *wideLowerCtx) litWide(lo, hi uint64) ir.Expr {
	id := wc.allocWideLocal()
	ptr := &ir.LocalGet{LocalID: id, Ty: wideStructTy}
	wc.preStmts = append(wc.preStmts,
		&ir.MemStore{Kind: ir.TypeU64, Addr: ptr, Offset: 0, Val: &ir.ConstInt{Ty: ir.TyU64, Val: lo}},
		&ir.MemStore{Kind: ir.TypeU64, Addr: ptr, Offset: 8, Val: &ir.ConstInt{Ty: ir.TyU64, Val: hi}},
	)
	return ptr
}

func (wc *wideLowerCtx) toWide(src ir.Expr, srcTy ir.Type) ir.Expr {
	if srcTy.Is128Bit() {
		return src
	}
	if srcTy.IsSigned() {
		tmp := wc.allocTemp(ir.TyI64)
		wc.preStmts = append(wc.preStmts, &ir.LocalSet{LocalID: tmp, Val: &ir.Cast{Src: src, DstTy: ir.TyI64}})
		v := &ir.LocalGet{LocalID: tmp, Ty: ir.TyI64}
		hi := &ir.Binary{Op: ">>", Left: v, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 63}, Ty: ir.TyI64}
		id := wc.allocWideLocal()
		ptr := &ir.LocalGet{LocalID: id, Ty: wideStructTy}
		wc.preStmts = append(wc.preStmts,
			&ir.MemStore{Kind: ir.TypeU64, Addr: ptr, Offset: 0, Val: &ir.Cast{Src: v, DstTy: ir.TyU64}},
			&ir.MemStore{Kind: ir.TypeU64, Addr: ptr, Offset: 8, Val: &ir.Cast{Src: hi, DstTy: ir.TyU64}},
		)
		return ptr
	}
	id := wc.allocWideLocal()
	ptr := &ir.LocalGet{LocalID: id, Ty: wideStructTy}
	wc.preStmts = append(wc.preStmts,
		&ir.MemStore{Kind: ir.TypeU64, Addr: ptr, Offset: 0, Val: &ir.Cast{Src: src, DstTy: ir.TyU64}},
		&ir.MemStore{Kind: ir.TypeU64, Addr: ptr, Offset: 8, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	)
	return ptr
}

func (wc *wideLowerCtx) callWideOut(name string, args ...ir.Expr) ir.Expr {
	id := wc.allocWideLocal()
	out := &ir.LocalGet{LocalID: id, Ty: wideStructTy}
	callArgs := make([]ir.Expr, 0, len(args)+1)
	callArgs = append(callArgs, out)
	callArgs = append(callArgs, args...)
	wc.preStmts = append(wc.preStmts, &ir.Eval{
		Expr: &ir.Call{FuncName: name, Args: callArgs, Ty: ir.TyVoid},
	})
	return out
}

func lowerWideFunc(orig *ir.Func) *ir.Func {
	fn := *orig
	fn.Params = make([]ir.Local, len(orig.Params))
	for i, p := range orig.Params {
		p.Type = mapWideType(p.Type)
		fn.Params[i] = p
	}
	fn.Locals = make([]ir.Local, len(orig.Locals))
	maxID := len(fn.Params)
	for i, l := range orig.Locals {
		l.Type = mapWideType(l.Type)
		fn.Locals[i] = l
		if l.ID >= maxID {
			maxID = l.ID + 1
		}
	}
	fn.Ret = mapWideType(orig.Ret)
	wc := &wideLowerCtx{fn: &fn, nextID: maxID}
	body := wc.lowerStmts(orig.Body)
	// Initialize every non-parameter __kd_w128 local (including newly allocated
	// temporaries) to its own 16-byte slot in linear memory.
	var prolog []ir.Stmt
	for _, l := range fn.Locals {
		if l.Type.Kind == ir.TypeStruct && l.Type.Name == wideStructName {
			prolog = append(prolog, &ir.LocalSet{
				LocalID: l.ID,
				Val:     &ir.StructLit{StructName: wideStructName, Ty: wideStructTy},
			})
		}
	}
	if len(prolog) > 0 {
		fn.Body = append(prolog, body...)
	} else {
		fn.Body = body
	}
	return &fn
}

func (wc *wideLowerCtx) lowerStmts(stmts []ir.Stmt) []ir.Stmt {
	out := make([]ir.Stmt, 0, len(stmts))
	for _, st := range stmts {
		saved := wc.preStmts
		wc.preStmts = nil
		var emitted ir.Stmt
		switch s := st.(type) {
		case *ir.LocalSet:
			cp := *s
			cp.Val = wc.lowerExpr(s.Val)
			loc := wc.fn.LocalByID(s.LocalID)
			if loc.Type.Kind == ir.TypeStruct && loc.Type.Name == wideStructName {
				// Copy both 64-bit limbs into the destination local's own 16-byte slot
				// so subsequent reassignments never alias.
				dst := &ir.LocalGet{LocalID: s.LocalID, Ty: wideStructTy}
				out = append(out, wc.preStmts...)
				wc.preStmts = saved
				out = append(out,
					&ir.MemStore{Pos: s.Pos, Kind: ir.TypeU64, Addr: dst, Offset: 0, Val: &ir.MemLoad{Kind: ir.TypeU64, Addr: cp.Val, Offset: 0, Ty: ir.TyU64}},
					&ir.MemStore{Pos: s.Pos, Kind: ir.TypeU64, Addr: dst, Offset: 8, Val: &ir.MemLoad{Kind: ir.TypeU64, Addr: cp.Val, Offset: 8, Ty: ir.TyU64}},
				)
				continue
			}
			emitted = &cp
		case *ir.GlobalSet:
			cp := *s
			cp.Val = wc.lowerExpr(s.Val)
			emitted = &cp
		case *ir.FieldSet:
			cp := *s
			cp.Base = wc.lowerExpr(s.Base)
			cp.Val = wc.lowerExpr(s.Val)
			emitted = &cp
		case *ir.IndexSet:
			cp := *s
			cp.Base = wc.lowerExpr(s.Base)
			cp.Index = wc.lowerExpr(s.Index)
			cp.Val = wc.lowerExpr(s.Val)
			emitted = &cp
		case *ir.MemStore:
			cp := *s
			cp.Addr = wc.lowerExpr(s.Addr)
			cp.Val = wc.lowerExpr(s.Val)
			if s.Kind == ir.TypeU128 || s.Kind == ir.TypeI128 {
				lo := &ir.MemLoad{Kind: ir.TypeU64, Addr: cp.Val, Offset: 0, Ty: ir.TyU64}
				hi := &ir.MemLoad{Kind: ir.TypeU64, Addr: cp.Val, Offset: 8, Ty: ir.TyU64}
				out = append(out, wc.preStmts...)
				wc.preStmts = saved
				out = append(out,
					&ir.MemStore{Pos: s.Pos, Kind: ir.TypeU64, Addr: cp.Addr, Offset: s.Offset, Val: lo},
					&ir.MemStore{Pos: s.Pos, Kind: ir.TypeU64, Addr: cp.Addr, Offset: s.Offset + 8, Val: hi},
				)
				continue
			}
			emitted = &cp
		case *ir.If:
			cp := *s
			cp.Cond = wc.lowerExpr(s.Cond)
			out = append(out, wc.preStmts...)
			wc.preStmts = saved
			cp.Then = wc.lowerStmts(s.Then)
			cp.Else = wc.lowerStmts(s.Else)
			out = append(out, &cp)
			continue
		case *ir.While:
			cp := *s
			cp.Cond = wc.lowerExpr(s.Cond)
			pre := wc.preStmts
			wc.preStmts = saved
			body := wc.lowerStmts(s.Body)
			if len(pre) > 0 {
				// Re-evaluate pre-statements inside the loop before testing condition.
				body = append(body, pre...)
				out = append(out, pre...)
			}
			cp.Body = body
			out = append(out, &cp)
			continue
		case *ir.ForRange:
			cp := *s
			cp.Start = wc.lowerExpr(s.Start)
			cp.End = wc.lowerExpr(s.End)
			out = append(out, wc.preStmts...)
			wc.preStmts = saved
			cp.Body = wc.lowerStmts(s.Body)
			out = append(out, &cp)
			continue
		case *ir.Switch:
			cp := *s
			cp.Scrutinee = wc.lowerExpr(s.Scrutinee)
			out = append(out, wc.preStmts...)
			wc.preStmts = saved
			cp.Cases = make([]ir.SwitchCase, len(s.Cases))
			for i, c := range s.Cases {
				cp.Cases[i] = ir.SwitchCase{TagValues: c.TagValues, Body: wc.lowerStmts(c.Body)}
			}
			cp.Default = wc.lowerStmts(s.Default)
			out = append(out, &cp)
			continue
		case *ir.Return:
			cp := *s
			cp.Val = wc.lowerExpr(s.Val)
			emitted = &cp
		case *ir.Fail:
			cp := *s
			cp.Val = wc.lowerExpr(s.Val)
			emitted = &cp
		case *ir.Defer:
			cp := *s
			wc.preStmts = saved
			cp.Body = wc.lowerStmts(s.Body)
			out = append(out, &cp)
			continue
		case *ir.ArenaBlock:
			cp := *s
			cp.Capacity = wc.lowerExpr(s.Capacity)
			out = append(out, wc.preStmts...)
			wc.preStmts = saved
			cp.Body = wc.lowerStmts(s.Body)
			out = append(out, &cp)
			continue
		case *ir.Eval:
			cp := *s
			cp.Expr = wc.lowerExpr(s.Expr)
			emitted = &cp
		default:
			emitted = st
		}
		out = append(out, wc.preStmts...)
		wc.preStmts = saved
		if emitted != nil {
			out = append(out, emitted)
		}
	}
	return out
}

func (wc *wideLowerCtx) lowerExpr(e ir.Expr) ir.Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *ir.ConstInt128:
		return wc.litWide(x.Bits.Lo, x.Bits.Hi)
	case *ir.LocalGet:
		if x.Ty.Is128Bit() {
			return &ir.LocalGet{LocalID: x.LocalID, Ty: wideStructTy}
		}
		return x
	case *ir.GlobalGet:
		if x.Ty.Is128Bit() {
			return &ir.GlobalGet{GlobalID: x.GlobalID, Ty: wideStructTy}
		}
		return x
	case *ir.Unary:
		op := wc.lowerExpr(x.Operand)
		if x.Ty.Is128Bit() {
			switch x.Op {
			case "-":
				return wc.callWideOut("__kd_w_neg", op)
			case "~":
				return wc.callWideOut("__kd_w_not", op)
			}
		}
		cp := *x
		cp.Operand = op
		return &cp
	case *ir.Binary:
		lt, rt := x.Left.Type(), x.Right.Type()
		l := wc.lowerExpr(x.Left)
		r := wc.lowerExpr(x.Right)
		if x.Ty.Is128Bit() || lt.Is128Bit() || rt.Is128Bit() {
			lw := wc.toWide(l, lt)
			rw := wc.toWide(r, rt)
			cmpSigned := lt.IsSigned() || rt.IsSigned()
			if lt.IsUnsigned() || rt.IsUnsigned() {
				cmpSigned = false
			}
			switch x.Op {
			case "+":
				return wc.callWideOut("__kd_w_add", lw, rw)
			case "-":
				return wc.callWideOut("__kd_w_sub", lw, rw)
			case "*":
				return wc.callWideOut("__kd_w_mul", lw, rw)
			case "/":
				if x.Ty.IsSigned() {
					return wc.callWideOut("__kd_w_div_s", lw, rw)
				}
				return wc.callWideOut("__kd_w_div_u", lw, rw)
			case "%":
				if x.Ty.IsSigned() {
					return wc.callWideOut("__kd_w_rem_s", lw, rw)
				}
				return wc.callWideOut("__kd_w_rem_u", lw, rw)
			case "&":
				return wc.callWideOut("__kd_w_and", lw, rw)
			case "|":
				return wc.callWideOut("__kd_w_or", lw, rw)
			case "^":
				return wc.callWideOut("__kd_w_xor", lw, rw)
			case "<<":
				sh := &ir.MemLoad{Kind: ir.TypeU64, Addr: rw, Offset: 0, Ty: ir.TyU64}
				return wc.callWideOut("__kd_w_shl", lw, sh)
			case ">>":
				sh := &ir.MemLoad{Kind: ir.TypeU64, Addr: rw, Offset: 0, Ty: ir.TyU64}
				if x.Ty.IsSigned() {
					return wc.callWideOut("__kd_w_shr_s", lw, sh)
				}
				return wc.callWideOut("__kd_w_shr_u", lw, sh)
			case "==":
				return &ir.Binary{
					Op: "==", Ty: ir.TyBool,
					Left:  &ir.Call{FuncName: "__kd_w_cmp_u", Args: []ir.Expr{lw, rw}, Ty: ir.TyI32},
					Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0},
				}
			case "!=":
				return &ir.Binary{
					Op: "!=", Ty: ir.TyBool,
					Left:  &ir.Call{FuncName: "__kd_w_cmp_u", Args: []ir.Expr{lw, rw}, Ty: ir.TyI32},
					Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0},
				}
			case "<", "<=", ">", ">=":
				fnName := "__kd_w_cmp_u"
				if cmpSigned {
					fnName = "__kd_w_cmp_s"
				}
				return &ir.Binary{
					Op: x.Op, Ty: ir.TyBool,
					Left:  &ir.Call{FuncName: fnName, Args: []ir.Expr{lw, rw}, Ty: ir.TyI32},
					Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0},
				}
			}
		}
		cp := *x
		cp.Left, cp.Right = l, r
		return &cp
	case *ir.MulHigh:
		l := wc.lowerExpr(x.Left)
		r := wc.lowerExpr(x.Right)
		if x.Ty.Is128Bit() {
			if x.Ty.IsSigned() {
				return wc.callWideOut("__kd_w_mulhi_s", l, r)
			}
			return wc.callWideOut("__kd_w_mulhi_u", l, r)
		}
		if x.Ty.IsSigned() {
			return &ir.Call{FuncName: "__kd_i64_mul_hi", Args: []ir.Expr{l, r}, Ty: x.Ty}
		}
		return &ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{l, r}, Ty: x.Ty}
	case *ir.Cast:
		src := wc.lowerExpr(x.Src)
		st, dt := x.Src.Type(), x.DstTy
		if st.Is128Bit() && dt.Is128Bit() {
			return src
		}
		if dt.Is128Bit() {
			if st.IsFloat() {
				fnName := "__kd_w_from_f64_u"
				if dt.Kind == ir.TypeI128 {
					fnName = "__kd_w_from_f64_s"
				}
				return wc.callWideOut(fnName, &ir.Cast{Src: src, DstTy: ir.TyF64})
			}
			return wc.toWide(src, st)
		}
		if st.Is128Bit() {
			if dt.IsFloat() {
				if st.Kind == ir.TypeI128 {
					if dt.Kind == ir.TypeF32 {
						return &ir.Call{FuncName: "__kd_w_to_f32_s", Args: []ir.Expr{src}, Ty: ir.TyF32}
					}
					return &ir.Call{FuncName: "__kd_w_to_f64_s", Args: []ir.Expr{src}, Ty: ir.TyF64}
				}
				if dt.Kind == ir.TypeF32 {
					return &ir.Call{FuncName: "__kd_w_to_f32_u", Args: []ir.Expr{src}, Ty: ir.TyF32}
				}
				return &ir.Call{FuncName: "__kd_w_to_f64_u", Args: []ir.Expr{src}, Ty: ir.TyF64}
			}
			lo := &ir.MemLoad{Kind: ir.TypeU64, Addr: src, Offset: 0, Ty: ir.TyU64}
			if dt.Kind == ir.TypeBool {
				hi := &ir.MemLoad{Kind: ir.TypeU64, Addr: src, Offset: 8, Ty: ir.TyU64}
				return &ir.Binary{
					Op: "!=", Ty: ir.TyBool,
					Left:  &ir.Binary{Op: "|", Left: lo, Right: hi, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
				}
			}
			return &ir.Cast{Src: lo, DstTy: dt}
		}
		cp := *x
		cp.Src = src
		return &cp
	case *ir.MemLoad:
		cp := *x
		cp.Addr = wc.lowerExpr(x.Addr)
		if x.Kind == ir.TypeU128 || x.Kind == ir.TypeI128 {
			id := wc.allocWideLocal()
			out := &ir.LocalGet{LocalID: id, Ty: wideStructTy}
			wc.preStmts = append(wc.preStmts,
				&ir.MemStore{Kind: ir.TypeU64, Addr: out, Offset: 0, Val: &ir.MemLoad{Kind: ir.TypeU64, Addr: cp.Addr, Offset: x.Offset, Ty: ir.TyU64}},
				&ir.MemStore{Kind: ir.TypeU64, Addr: out, Offset: 8, Val: &ir.MemLoad{Kind: ir.TypeU64, Addr: cp.Addr, Offset: x.Offset + 8, Ty: ir.TyU64}},
			)
			return out
		}
		return &cp
	case *ir.Call:
		cp := *x
		cp.Args = make([]ir.Expr, len(x.Args))
		for i, a := range x.Args {
			cp.Args[i] = wc.lowerExpr(a)
		}
		cp.Ty = mapWideType(x.Ty)
		return &cp
	case *ir.FieldGet:
		cp := *x
		cp.Base = wc.lowerExpr(x.Base)
		cp.Ty = mapWideType(x.Ty)
		return &cp
	case *ir.IndexGet:
		cp := *x
		cp.Base = wc.lowerExpr(x.Base)
		cp.Index = wc.lowerExpr(x.Index)
		cp.Ty = mapWideType(x.Ty)
		return &cp
	case *ir.StructLit:
		cp := *x
		cp.Fields = make([]ir.StructLitField, len(x.Fields))
		for i, f := range x.Fields {
			cp.Fields[i] = ir.StructLitField{Name: f.Name, Val: wc.lowerExpr(f.Val)}
		}
		return &cp
	case *ir.ArrayLit:
		cp := *x
		cp.Elems = make([]ir.Expr, len(x.Elems))
		for i, el := range x.Elems {
			cp.Elems[i] = wc.lowerExpr(el)
		}
		cp.Ty = mapWideType(x.Ty)
		return &cp
	default:
		return e
	}
}

// buildWideHelpers constructs pure-WASM32 i64/i32 helper functions for 128-bit
// arithmetic. Uses explicit carries, 32-bit partial products, bounded 128-iter
// unsigned divmod, zero recursion, zero allocations.
func buildWideHelpers() []*ir.Func {
	u64 := ir.TyU64
	i64 := ir.TyI64
	i32 := ir.TyI32
	ld := func(ptr int, off uint32) ir.Expr {
		return &ir.MemLoad{Kind: ir.TypeU64, Addr: &ir.LocalGet{LocalID: ptr, Ty: wideStructTy}, Offset: off, Ty: u64}
	}
	st := func(ptr int, off uint32, val ir.Expr) ir.Stmt {
		return &ir.MemStore{Kind: ir.TypeU64, Addr: &ir.LocalGet{LocalID: ptr, Ty: wideStructTy}, Offset: off, Val: val}
	}
	cU := func(v uint64) ir.Expr { return &ir.ConstInt{Ty: u64, Val: v} }
	cI := func(v uint64) ir.Expr { return &ir.ConstInt{Ty: i32, Val: v} }
	lgU := func(id int) ir.Expr { return &ir.LocalGet{LocalID: id, Ty: u64} }
	lgI := func(id int) ir.Expr { return &ir.LocalGet{LocalID: id, Ty: i32} }
	add := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "+", Left: a, Right: b, Ty: u64} }
	sub := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "-", Left: a, Right: b, Ty: u64} }
	mul := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "*", Left: a, Right: b, Ty: u64} }
	and := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "&", Left: a, Right: b, Ty: u64} }
	or := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "|", Left: a, Right: b, Ty: u64} }
	xor := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "^", Left: a, Right: b, Ty: u64} }
	shl := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "<<", Left: a, Right: b, Ty: u64} }
	shr := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: ">>", Left: a, Right: b, Ty: u64} }
	ltU := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "<", Left: a, Right: b, Ty: ir.TyBool} }
	eqU := func(a, b ir.Expr) ir.Expr { return &ir.Binary{Op: "==", Left: a, Right: b, Ty: ir.TyBool} }
	trap := func() ir.Stmt {
		// Unconditional integer division by zero traps with WASM unreachable.
		return &ir.Eval{Expr: &ir.Binary{Op: "/", Left: cI(1), Right: cI(0), Ty: i32}}
	}

	params3 := []ir.Local{
		{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
		{ID: 1, Name: "a", Type: wideStructTy, IsParam: true},
		{ID: 2, Name: "b", Type: wideStructTy, IsParam: true},
	}
	params2 := []ir.Local{
		{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
		{ID: 1, Name: "a", Type: wideStructTy, IsParam: true},
	}

	// __kd_u64_mul_hi(a: u64, b: u64) -> u64 (32-bit partial products)
	u64MulHi := &ir.Func{
		Name: "___kd_u64_mul_hi"[1:],
		Params: []ir.Local{
			{ID: 0, Name: "a", Type: u64, IsParam: true},
			{ID: 1, Name: "b", Type: u64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "al", Type: u64}, {ID: 3, Name: "ah", Type: u64},
			{ID: 4, Name: "bl", Type: u64}, {ID: 5, Name: "bh", Type: u64},
			{ID: 6, Name: "mid", Type: u64},
		},
		Ret: u64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: and(lgU(0), cU(0xffffffff))},
			&ir.LocalSet{LocalID: 3, Val: shr(lgU(0), cU(32))},
			&ir.LocalSet{LocalID: 4, Val: and(lgU(1), cU(0xffffffff))},
			&ir.LocalSet{LocalID: 5, Val: shr(lgU(1), cU(32))},
			&ir.LocalSet{LocalID: 6, Val: add(mul(lgU(3), lgU(4)), shr(mul(lgU(2), lgU(4)), cU(32)))},
			&ir.Return{Val: add(add(mul(lgU(3), lgU(5)), shr(lgU(6), cU(32))), shr(add(and(lgU(6), cU(0xffffffff)), mul(lgU(2), lgU(5))), cU(32)))},
		},
	}

	// __kd_i64_mul_hi(a: i64, b: i64) -> i64
	i64MulHi := &ir.Func{
		Name: "__kd_i64_mul_hi",
		Params: []ir.Local{
			{ID: 0, Name: "a", Type: i64, IsParam: true},
			{ID: 1, Name: "b", Type: i64, IsParam: true},
		},
		Locals: []ir.Local{{ID: 2, Name: "hi", Type: u64}},
		Ret:    i64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{&ir.Cast{Src: lgU(0), DstTy: u64}, &ir.Cast{Src: lgU(1), DstTy: u64}}, Ty: u64}},
			&ir.If{Cond: ltU(shr(&ir.Cast{Src: lgU(0), DstTy: u64}, cU(63)), cU(1)), Else: []ir.Stmt{
				&ir.LocalSet{LocalID: 2, Val: sub(lgU(2), &ir.Cast{Src: lgU(1), DstTy: u64})},
			}},
			&ir.If{Cond: ltU(shr(&ir.Cast{Src: lgU(1), DstTy: u64}, cU(63)), cU(1)), Else: []ir.Stmt{
				&ir.LocalSet{LocalID: 2, Val: sub(lgU(2), &ir.Cast{Src: lgU(0), DstTy: u64})},
			}},
			&ir.Return{Val: &ir.Cast{Src: lgU(2), DstTy: i64}},
		},
	}

	// __kd_w_add(out, a, b)
	wAdd := &ir.Func{
		Name:   "__kd_w_add",
		Params: params3,
		Locals: []ir.Local{{ID: 3, Name: "alo", Type: u64}, {ID: 4, Name: "lo", Type: u64}, {ID: 5, Name: "c", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 4, Val: add(lgU(3), ld(2, 0))},
			&ir.LocalSet{LocalID: 5, Val: cU(0)},
			&ir.If{Cond: ltU(lgU(4), lgU(3)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 5, Val: cU(1)}}},
			st(0, 0, lgU(4)),
			st(0, 8, add(add(ld(1, 8), ld(2, 8)), lgU(5))),
		},
	}

	// __kd_w_sub(out, a, b)
	wSub := &ir.Func{
		Name:   "__kd_w_sub",
		Params: params3,
		Locals: []ir.Local{{ID: 3, Name: "alo", Type: u64}, {ID: 4, Name: "blo", Type: u64}, {ID: 5, Name: "br", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 4, Val: ld(2, 0)},
			&ir.LocalSet{LocalID: 5, Val: cU(0)},
			&ir.If{Cond: ltU(lgU(3), lgU(4)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 5, Val: cU(1)}}},
			st(0, 0, sub(lgU(3), lgU(4))),
			st(0, 8, sub(sub(ld(1, 8), ld(2, 8)), lgU(5))),
		},
	}

	// __kd_w_neg(out, a)
	wNeg := &ir.Func{
		Name:   "__kd_w_neg",
		Params: params2,
		Locals: []ir.Local{{ID: 2, Name: "alo", Type: u64}, {ID: 3, Name: "br", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 3, Val: cU(0)},
			&ir.If{Cond: ltU(cU(0), lgU(2)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 3, Val: cU(1)}}},
			st(0, 0, sub(cU(0), lgU(2))),
			st(0, 8, sub(sub(cU(0), ld(1, 8)), lgU(3))),
		},
	}

	// __kd_w_not, and, or, xor
	wNot := &ir.Func{Name: "__kd_w_not", Params: params2, Ret: ir.TyVoid, Body: []ir.Stmt{
		st(0, 0, xor(ld(1, 0), cU(^uint64(0)))),
		st(0, 8, xor(ld(1, 8), cU(^uint64(0)))),
	}}
	wAnd := &ir.Func{Name: "__kd_w_and", Params: params3, Ret: ir.TyVoid, Body: []ir.Stmt{
		st(0, 0, and(ld(1, 0), ld(2, 0))),
		st(0, 8, and(ld(1, 8), ld(2, 8))),
	}}
	wOr := &ir.Func{Name: "__kd_w_or", Params: params3, Ret: ir.TyVoid, Body: []ir.Stmt{
		st(0, 0, or(ld(1, 0), ld(2, 0))),
		st(0, 8, or(ld(1, 8), ld(2, 8))),
	}}
	wXor := &ir.Func{Name: "__kd_w_xor", Params: params3, Ret: ir.TyVoid, Body: []ir.Stmt{
		st(0, 0, xor(ld(1, 0), ld(2, 0))),
		st(0, 8, xor(ld(1, 8), ld(2, 8))),
	}}

	// __kd_w_cmp_u(a, b) -> i32 (-1, 0, 1)
	wCmpU := &ir.Func{
		Name: "__kd_w_cmp_u",
		Params: []ir.Local{
			{ID: 0, Name: "a", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "b", Type: wideStructTy, IsParam: true},
		},
		Ret: i32,
		Body: []ir.Stmt{
			&ir.If{Cond: ltU(ld(0, 8), ld(1, 8)), Then: []ir.Stmt{&ir.Return{Val: cI(^uint64(0))}}},
			&ir.If{Cond: ltU(ld(1, 8), ld(0, 8)), Then: []ir.Stmt{&ir.Return{Val: cI(1)}}},
			&ir.If{Cond: ltU(ld(0, 0), ld(1, 0)), Then: []ir.Stmt{&ir.Return{Val: cI(^uint64(0))}}},
			&ir.If{Cond: ltU(ld(1, 0), ld(0, 0)), Then: []ir.Stmt{&ir.Return{Val: cI(1)}}},
			&ir.Return{Val: cI(0)},
		},
	}

	// __kd_w_cmp_s(a, b) -> i32 (-1, 0, 1)
	wCmpS := &ir.Func{
		Name: "__kd_w_cmp_s",
		Params: []ir.Local{
			{ID: 0, Name: "a", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "b", Type: wideStructTy, IsParam: true},
		},
		Locals: []ir.Local{{ID: 2, Name: "an", Type: u64}, {ID: 3, Name: "bn", Type: u64}},
		Ret:    i32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: shr(ld(0, 8), cU(63))},
			&ir.LocalSet{LocalID: 3, Val: shr(ld(1, 8), cU(63))},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: lgU(2), Right: lgU(3), Ty: ir.TyBool}, Then: []ir.Stmt{
				&ir.If{Cond: eqU(lgU(2), cU(1)), Then: []ir.Stmt{&ir.Return{Val: cI(^uint64(0))}}},
				&ir.Return{Val: cI(1)},
			}},
			&ir.Return{Val: &ir.Call{FuncName: "__kd_w_cmp_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 1, Ty: wideStructTy},
			}, Ty: i32}},
		},
	}

	// __kd_w_mul(out, a, b)
	wMul := &ir.Func{
		Name:   "__kd_w_mul",
		Params: params3,
		Locals: []ir.Local{{ID: 3, Name: "alo", Type: u64}, {ID: 4, Name: "blo", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 4, Val: ld(2, 0)},
			st(0, 0, mul(lgU(3), lgU(4))),
			st(0, 8, add(add(&ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{lgU(3), lgU(4)}, Ty: u64},
				mul(lgU(3), ld(2, 8))), mul(ld(1, 8), lgU(4)))),
		},
	}

	// __kd_w_mulhi_u(out, a, b) — exact upper 128 bits of 256-bit unsigned product
	wMulHiU := &ir.Func{
		Name:   "__kd_w_mulhi_u",
		Params: params3,
		Locals: []ir.Local{
			{ID: 3, Name: "al", Type: u64}, {ID: 4, Name: "ah", Type: u64},
			{ID: 5, Name: "bl", Type: u64}, {ID: 6, Name: "bh", Type: u64},
			{ID: 7, Name: "p0h", Type: u64},
			{ID: 8, Name: "p1l", Type: u64}, {ID: 9, Name: "p1h", Type: u64},
			{ID: 10, Name: "p2l", Type: u64}, {ID: 11, Name: "p2h", Type: u64},
			{ID: 12, Name: "p3l", Type: u64}, {ID: 13, Name: "p3h", Type: u64},
			{ID: 14, Name: "s1", Type: u64}, {ID: 15, Name: "c1", Type: u64},
			{ID: 16, Name: "s2", Type: u64}, {ID: 17, Name: "c2", Type: u64},
			{ID: 18, Name: "t", Type: u64},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 4, Val: ld(1, 8)},
			&ir.LocalSet{LocalID: 5, Val: ld(2, 0)},
			&ir.LocalSet{LocalID: 6, Val: ld(2, 8)},
			&ir.LocalSet{LocalID: 7, Val: &ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{lgU(3), lgU(5)}, Ty: u64}},
			&ir.LocalSet{LocalID: 8, Val: mul(lgU(3), lgU(6))},
			&ir.LocalSet{LocalID: 9, Val: &ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{lgU(3), lgU(6)}, Ty: u64}},
			&ir.LocalSet{LocalID: 10, Val: mul(lgU(4), lgU(5))},
			&ir.LocalSet{LocalID: 11, Val: &ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{lgU(4), lgU(5)}, Ty: u64}},
			&ir.LocalSet{LocalID: 12, Val: mul(lgU(4), lgU(6))},
			&ir.LocalSet{LocalID: 13, Val: &ir.Call{FuncName: "__kd_u64_mul_hi", Args: []ir.Expr{lgU(4), lgU(6)}, Ty: u64}},
			// Column 1 carry: p0h + p1l + p2l
			&ir.LocalSet{LocalID: 14, Val: add(lgU(7), lgU(8))},
			&ir.LocalSet{LocalID: 15, Val: cU(0)},
			&ir.If{Cond: ltU(lgU(14), lgU(7)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 15, Val: add(lgU(15), cU(1))}}},
			&ir.LocalSet{LocalID: 18, Val: add(lgU(14), lgU(10))},
			&ir.If{Cond: ltU(lgU(18), lgU(14)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 15, Val: add(lgU(15), cU(1))}}},
			// Column 2: p1h + p2h + p3l + c1
			&ir.LocalSet{LocalID: 16, Val: add(lgU(9), lgU(11))},
			&ir.LocalSet{LocalID: 17, Val: cU(0)},
			&ir.If{Cond: ltU(lgU(16), lgU(9)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 17, Val: add(lgU(17), cU(1))}}},
			&ir.LocalSet{LocalID: 18, Val: add(lgU(16), lgU(12))},
			&ir.If{Cond: ltU(lgU(18), lgU(16)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 17, Val: add(lgU(17), cU(1))}}},
			&ir.LocalSet{LocalID: 16, Val: lgU(18)},
			&ir.LocalSet{LocalID: 18, Val: add(lgU(16), lgU(15))},
			&ir.If{Cond: ltU(lgU(18), lgU(16)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 17, Val: add(lgU(17), cU(1))}}},
			st(0, 0, lgU(18)),
			st(0, 8, add(lgU(13), lgU(17))),
		},
	}

	// __kd_w_mulhi_s(out, a, b)
	wMulHiS := &ir.Func{
		Name:   "__kd_w_mulhi_s",
		Params: params3,
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_mulhi_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 1, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 2, Ty: wideStructTy},
			}, Ty: ir.TyVoid}},
			&ir.If{Cond: eqU(shr(ld(1, 8), cU(63)), cU(1)), Then: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_sub", Args: []ir.Expr{
					&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
					&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
					&ir.LocalGet{LocalID: 2, Ty: wideStructTy},
				}, Ty: ir.TyVoid}},
			}},
			&ir.If{Cond: eqU(shr(ld(2, 8), cU(63)), cU(1)), Then: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_sub", Args: []ir.Expr{
					&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
					&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
					&ir.LocalGet{LocalID: 1, Ty: wideStructTy},
				}, Ty: ir.TyVoid}},
			}},
		},
	}

	// __kd_w_shl(out, a, n: u64)
	wShl := &ir.Func{
		Name: "__kd_w_shl",
		Params: []ir.Local{
			{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "a", Type: wideStructTy, IsParam: true},
			{ID: 2, Name: "n", Type: u64, IsParam: true},
		},
		Locals: []ir.Local{{ID: 3, Name: "s", Type: u64}, {ID: 4, Name: "lo", Type: u64}, {ID: 5, Name: "hi", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: and(lgU(2), cU(127))},
			&ir.LocalSet{LocalID: 4, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 5, Val: ld(1, 8)},
			&ir.If{Cond: eqU(lgU(3), cU(0)), Then: []ir.Stmt{
				st(0, 0, lgU(4)), st(0, 8, lgU(5)), &ir.Return{},
			}},
			&ir.If{Cond: ltU(lgU(3), cU(64)),
				Then: []ir.Stmt{
					st(0, 0, shl(lgU(4), lgU(3))),
					st(0, 8, or(shl(lgU(5), lgU(3)), shr(lgU(4), sub(cU(64), lgU(3))))),
				},
				Else: []ir.Stmt{
					st(0, 0, cU(0)),
					st(0, 8, shl(lgU(4), sub(lgU(3), cU(64)))),
				},
			},
		},
	}

	// __kd_w_shr_u(out, a, n: u64)
	wShrU := &ir.Func{
		Name: "__kd_w_shr_u",
		Params: []ir.Local{
			{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "a", Type: wideStructTy, IsParam: true},
			{ID: 2, Name: "n", Type: u64, IsParam: true},
		},
		Locals: []ir.Local{{ID: 3, Name: "s", Type: u64}, {ID: 4, Name: "lo", Type: u64}, {ID: 5, Name: "hi", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: and(lgU(2), cU(127))},
			&ir.LocalSet{LocalID: 4, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 5, Val: ld(1, 8)},
			&ir.If{Cond: eqU(lgU(3), cU(0)), Then: []ir.Stmt{
				st(0, 0, lgU(4)), st(0, 8, lgU(5)), &ir.Return{},
			}},
			&ir.If{Cond: ltU(lgU(3), cU(64)),
				Then: []ir.Stmt{
					st(0, 0, or(shr(lgU(4), lgU(3)), shl(lgU(5), sub(cU(64), lgU(3))))),
					st(0, 8, shr(lgU(5), lgU(3))),
				},
				Else: []ir.Stmt{
					st(0, 0, shr(lgU(5), sub(lgU(3), cU(64)))),
					st(0, 8, cU(0)),
				},
			},
		},
	}

	// __kd_w_shr_s(out, a, n: u64)
	wShrS := &ir.Func{
		Name: "__kd_w_shr_s",
		Params: []ir.Local{
			{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "a", Type: wideStructTy, IsParam: true},
			{ID: 2, Name: "n", Type: u64, IsParam: true},
		},
		Locals: []ir.Local{{ID: 3, Name: "s", Type: u64}, {ID: 4, Name: "lo", Type: u64}, {ID: 5, Name: "hi", Type: u64}, {ID: 6, Name: "sign", Type: u64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: and(lgU(2), cU(127))},
			&ir.LocalSet{LocalID: 4, Val: ld(1, 0)},
			&ir.LocalSet{LocalID: 5, Val: ld(1, 8)},
			&ir.LocalSet{LocalID: 6, Val: &ir.Cast{Src: &ir.Binary{Op: ">>", Left: &ir.Cast{Src: lgU(5), DstTy: i64}, Right: cU(63), Ty: i64}, DstTy: u64}},
			&ir.If{Cond: eqU(lgU(3), cU(0)), Then: []ir.Stmt{
				st(0, 0, lgU(4)), st(0, 8, lgU(5)), &ir.Return{},
			}},
			&ir.If{Cond: ltU(lgU(3), cU(64)),
				Then: []ir.Stmt{
					st(0, 0, or(shr(lgU(4), lgU(3)), shl(lgU(5), sub(cU(64), lgU(3))))),
					st(0, 8, &ir.Cast{Src: &ir.Binary{Op: ">>", Left: &ir.Cast{Src: lgU(5), DstTy: i64}, Right: lgU(3), Ty: i64}, DstTy: u64}),
				},
				Else: []ir.Stmt{
					st(0, 0, &ir.Cast{Src: &ir.Binary{Op: ">>", Left: &ir.Cast{Src: lgU(5), DstTy: i64}, Right: sub(lgU(3), cU(64)), Ty: i64}, DstTy: u64}),
					st(0, 8, lgU(6)),
				},
			},
		},
	}

	// __kd_w_divmod_u(qOut, rOut, n, d) — bounded 128-iteration shift-subtract
	wDivModU := &ir.Func{
		Name: "__kd_w_divmod_u",
		Params: []ir.Local{
			{ID: 0, Name: "qout", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "rout", Type: wideStructTy, IsParam: true},
			{ID: 2, Name: "n", Type: wideStructTy, IsParam: true},
			{ID: 3, Name: "d", Type: wideStructTy, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 4, Name: "i", Type: i32},
			{ID: 5, Name: "qlo", Type: u64}, {ID: 6, Name: "qhi", Type: u64},
			{ID: 7, Name: "rlo", Type: u64}, {ID: 8, Name: "rhi", Type: u64},
			{ID: 9, Name: "nlo", Type: u64}, {ID: 10, Name: "nhi", Type: u64},
			{ID: 11, Name: "dlo", Type: u64}, {ID: 12, Name: "dhi", Type: u64},
			{ID: 13, Name: "carry", Type: u64}, {ID: 14, Name: "bit", Type: u64},
			{ID: 15, Name: "br", Type: u64}, {ID: 16, Name: "ge", Type: i32},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 11, Val: ld(3, 0)},
			&ir.LocalSet{LocalID: 12, Val: ld(3, 8)},
			&ir.If{Cond: eqU(or(lgU(11), lgU(12)), cU(0)), Then: []ir.Stmt{trap()}},
			&ir.LocalSet{LocalID: 9, Val: ld(2, 0)},
			&ir.LocalSet{LocalID: 10, Val: ld(2, 8)},
			&ir.LocalSet{LocalID: 4, Val: cI(127)},
			&ir.While{
				Cond: &ir.Binary{Op: ">=", Left: lgI(4), Right: cI(0), Ty: ir.TyBool},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 13, Val: shr(lgU(7), cU(63))},
					&ir.If{Cond: &ir.Binary{Op: ">=", Left: lgI(4), Right: cI(64), Ty: ir.TyBool},
						Then: []ir.Stmt{&ir.LocalSet{LocalID: 14, Val: and(shr(lgU(10), &ir.Cast{Src: &ir.Binary{Op: "-", Left: lgI(4), Right: cI(64), Ty: i32}, DstTy: u64}), cU(1))}},
						Else: []ir.Stmt{&ir.LocalSet{LocalID: 14, Val: and(shr(lgU(9), &ir.Cast{Src: lgI(4), DstTy: u64}), cU(1))}},
					},
					&ir.LocalSet{LocalID: 7, Val: or(shl(lgU(7), cU(1)), lgU(14))},
					&ir.LocalSet{LocalID: 8, Val: or(shl(lgU(8), cU(1)), lgU(13))},
					&ir.LocalSet{LocalID: 16, Val: cI(0)},
					&ir.If{Cond: ltU(lgU(12), lgU(8)),
						Then: []ir.Stmt{&ir.LocalSet{LocalID: 16, Val: cI(1)}},
						Else: []ir.Stmt{
							&ir.If{Cond: &ir.Binary{Op: "&&", Left: eqU(lgU(8), lgU(12)), Right: &ir.Binary{Op: ">=", Left: lgU(7), Right: lgU(11), Ty: ir.TyBool}, Ty: ir.TyBool},
								Then: []ir.Stmt{&ir.LocalSet{LocalID: 16, Val: cI(1)}}},
						},
					},
					&ir.If{Cond: &ir.Binary{Op: "!=", Left: lgI(16), Right: cI(0), Ty: ir.TyBool}, Then: []ir.Stmt{
						&ir.LocalSet{LocalID: 15, Val: cU(0)},
						&ir.If{Cond: ltU(lgU(7), lgU(11)), Then: []ir.Stmt{&ir.LocalSet{LocalID: 15, Val: cU(1)}}},
						&ir.LocalSet{LocalID: 7, Val: sub(lgU(7), lgU(11))},
						&ir.LocalSet{LocalID: 8, Val: sub(sub(lgU(8), lgU(12)), lgU(15))},
						&ir.If{Cond: &ir.Binary{Op: ">=", Left: lgI(4), Right: cI(64), Ty: ir.TyBool},
							Then: []ir.Stmt{&ir.LocalSet{LocalID: 6, Val: or(lgU(6), shl(cU(1), &ir.Cast{Src: &ir.Binary{Op: "-", Left: lgI(4), Right: cI(64), Ty: i32}, DstTy: u64}))}},
							Else: []ir.Stmt{&ir.LocalSet{LocalID: 5, Val: or(lgU(5), shl(cU(1), &ir.Cast{Src: lgI(4), DstTy: u64}))}},
						},
					}},
					&ir.LocalSet{LocalID: 4, Val: &ir.Binary{Op: "-", Left: lgI(4), Right: cI(1), Ty: i32}},
				},
			},
			st(0, 0, lgU(5)), st(0, 8, lgU(6)),
			st(1, 0, lgU(7)), st(1, 8, lgU(8)),
		},
	}

	wDivU := &ir.Func{
		Name:   "__kd_w_div_u",
		Params: params3,
		Locals: []ir.Local{{ID: 3, Name: "r", Type: wideStructTy}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_divmod_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 3, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 1, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 2, Ty: wideStructTy},
			}, Ty: ir.TyVoid}},
		},
	}
	wRemU := &ir.Func{
		Name:   "__kd_w_rem_u",
		Params: params3,
		Locals: []ir.Local{{ID: 3, Name: "q", Type: wideStructTy}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_divmod_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 3, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 1, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 2, Ty: wideStructTy},
			}, Ty: ir.TyVoid}},
		},
	}

	// __kd_w_div_s(out, a, b)
	wDivS := &ir.Func{
		Name:   "__kd_w_div_s",
		Params: params3,
		Locals: []ir.Local{
			{ID: 3, Name: "ua", Type: wideStructTy},
			{ID: 4, Name: "ub", Type: wideStructTy},
			{ID: 5, Name: "r", Type: wideStructTy},
			{ID: 6, Name: "an", Type: u64},
			{ID: 7, Name: "bn", Type: u64},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{Cond: eqU(or(ld(2, 0), ld(2, 8)), cU(0)), Then: []ir.Stmt{trap()}},
			&ir.If{Cond: &ir.Binary{Op: "&&",
				Left:  &ir.Binary{Op: "&&", Left: eqU(ld(1, 0), cU(0)), Right: eqU(ld(1, 8), cU(1<<63)), Ty: ir.TyBool},
				Right: &ir.Binary{Op: "&&", Left: eqU(ld(2, 0), cU(^uint64(0))), Right: eqU(ld(2, 8), cU(^uint64(0))), Ty: ir.TyBool},
				Ty:    ir.TyBool},
				Then: []ir.Stmt{trap()}},
			&ir.LocalSet{LocalID: 6, Val: shr(ld(1, 8), cU(63))},
			&ir.LocalSet{LocalID: 7, Val: shr(ld(2, 8), cU(63))},
			&ir.If{Cond: eqU(lgU(6), cU(1)),
				Then: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: wideStructTy}, &ir.LocalGet{LocalID: 1, Ty: wideStructTy}}, Ty: ir.TyVoid}}},
				Else: []ir.Stmt{st(3, 0, ld(1, 0)), st(3, 8, ld(1, 8))},
			},
			&ir.If{Cond: eqU(lgU(7), cU(1)),
				Then: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: wideStructTy}, &ir.LocalGet{LocalID: 2, Ty: wideStructTy}}, Ty: ir.TyVoid}}},
				Else: []ir.Stmt{st(4, 0, ld(2, 0)), st(4, 8, ld(2, 8))},
			},
			&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_divmod_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 5, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 3, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 4, Ty: wideStructTy},
			}, Ty: ir.TyVoid}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: lgU(6), Right: lgU(7), Ty: ir.TyBool}, Then: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: wideStructTy}, &ir.LocalGet{LocalID: 0, Ty: wideStructTy}}, Ty: ir.TyVoid}},
			}},
		},
	}

	// __kd_w_rem_s(out, a, b)
	wRemS := &ir.Func{
		Name:   "__kd_w_rem_s",
		Params: params3,
		Locals: []ir.Local{
			{ID: 3, Name: "ua", Type: wideStructTy},
			{ID: 4, Name: "ub", Type: wideStructTy},
			{ID: 5, Name: "q", Type: wideStructTy},
			{ID: 6, Name: "an", Type: u64},
			{ID: 7, Name: "bn", Type: u64},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{Cond: eqU(or(ld(2, 0), ld(2, 8)), cU(0)), Then: []ir.Stmt{trap()}},
			&ir.If{Cond: &ir.Binary{Op: "&&",
				Left:  &ir.Binary{Op: "&&", Left: eqU(ld(1, 0), cU(0)), Right: eqU(ld(1, 8), cU(1<<63)), Ty: ir.TyBool},
				Right: &ir.Binary{Op: "&&", Left: eqU(ld(2, 0), cU(^uint64(0))), Right: eqU(ld(2, 8), cU(^uint64(0))), Ty: ir.TyBool},
				Ty:    ir.TyBool},
				Then: []ir.Stmt{st(0, 0, cU(0)), st(0, 8, cU(0)), &ir.Return{}}},
			&ir.LocalSet{LocalID: 6, Val: shr(ld(1, 8), cU(63))},
			&ir.LocalSet{LocalID: 7, Val: shr(ld(2, 8), cU(63))},
			&ir.If{Cond: eqU(lgU(6), cU(1)),
				Then: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: wideStructTy}, &ir.LocalGet{LocalID: 1, Ty: wideStructTy}}, Ty: ir.TyVoid}}},
				Else: []ir.Stmt{st(3, 0, ld(1, 0)), st(3, 8, ld(1, 8))},
			},
			&ir.If{Cond: eqU(lgU(7), cU(1)),
				Then: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: wideStructTy}, &ir.LocalGet{LocalID: 2, Ty: wideStructTy}}, Ty: ir.TyVoid}}},
				Else: []ir.Stmt{st(4, 0, ld(2, 0)), st(4, 8, ld(2, 8))},
			},
			&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_divmod_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 5, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 3, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 4, Ty: wideStructTy},
			}, Ty: ir.TyVoid}},
			&ir.If{Cond: eqU(lgU(6), cU(1)), Then: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: wideStructTy}, &ir.LocalGet{LocalID: 0, Ty: wideStructTy}}, Ty: ir.TyVoid}},
			}},
		},
	}

	// Single-rounding float conversions using pure u64/f64 arithmetic (zero libm).
	wToF64U := &ir.Func{
		Name:   "__kd_w_to_f64_u",
		Params: []ir.Local{{ID: 0, Name: "a", Type: wideStructTy, IsParam: true}},
		Locals: []ir.Local{{ID: 1, Name: "hi", Type: u64}, {ID: 2, Name: "lo", Type: u64}, {ID: 3, Name: "h", Type: ir.TyF64}, {ID: 4, Name: "l", Type: ir.TyF64}},
		Ret:    ir.TyF64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: ld(0, 8)},
			&ir.LocalSet{LocalID: 2, Val: ld(0, 0)},
			&ir.If{Cond: eqU(lgU(1), cU(0)), Then: []ir.Stmt{&ir.Return{Val: &ir.Cast{Src: lgU(2), DstTy: ir.TyF64}}}},
			// Pure IEEE-754 exact scaling by 2^64 (18446744073709551616.0).
			&ir.LocalSet{LocalID: 3, Val: &ir.Binary{Op: "*", Left: &ir.Cast{Src: lgU(1), DstTy: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 18446744073709551616.0}, Ty: ir.TyF64}},
			&ir.LocalSet{LocalID: 4, Val: &ir.Cast{Src: lgU(2), DstTy: ir.TyF64}},
			&ir.Return{Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF64}, Right: &ir.LocalGet{LocalID: 4, Ty: ir.TyF64}, Ty: ir.TyF64}},
		},
	}
	wToF32U := &ir.Func{
		Name:   "__kd_w_to_f32_u",
		Params: []ir.Local{{ID: 0, Name: "a", Type: wideStructTy, IsParam: true}},
		Ret:    ir.TyF32,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Cast{Src: &ir.Call{FuncName: "__kd_w_to_f64_u", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: wideStructTy}}, Ty: ir.TyF64}, DstTy: ir.TyF32}},
		},
	}
	wToF64S := &ir.Func{
		Name:   "__kd_w_to_f64_s",
		Params: []ir.Local{{ID: 0, Name: "a", Type: wideStructTy, IsParam: true}},
		Locals: []ir.Local{{ID: 1, Name: "tmp", Type: wideStructTy}},
		Ret:    ir.TyF64,
		Body: []ir.Stmt{
			&ir.If{Cond: eqU(shr(ld(0, 8), cU(63)), cU(1)), Then: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: wideStructTy}, &ir.LocalGet{LocalID: 0, Ty: wideStructTy}}, Ty: ir.TyVoid}},
				&ir.Return{Val: &ir.Unary{Op: "-", Operand: &ir.Call{FuncName: "__kd_w_to_f64_u", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: wideStructTy}}, Ty: ir.TyF64}, Ty: ir.TyF64}},
			}},
			&ir.Return{Val: &ir.Call{FuncName: "__kd_w_to_f64_u", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: wideStructTy}}, Ty: ir.TyF64}},
		},
	}
	wToF32S := &ir.Func{
		Name:   "__kd_w_to_f32_s",
		Params: []ir.Local{{ID: 0, Name: "a", Type: wideStructTy, IsParam: true}},
		Ret:    ir.TyF32,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Cast{Src: &ir.Call{FuncName: "__kd_w_to_f64_s", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: wideStructTy}}, Ty: ir.TyF64}, DstTy: ir.TyF32}},
		},
	}
	wFromF64U := &ir.Func{
		Name: "__kd_w_from_f64_u",
		Params: []ir.Local{
			{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "f", Type: ir.TyF64, IsParam: true},
		},
		Locals: []ir.Local{{ID: 2, Name: "hi", Type: u64}, {ID: 3, Name: "rem", Type: ir.TyF64}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{Cond: &ir.Binary{Op: "||",
				Left:  &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Ty: ir.TyBool},
				Right: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 0.0}, Ty: ir.TyBool},
				Ty:    ir.TyBool},
				Then: []ir.Stmt{trap()}},
			&ir.If{Cond: &ir.Binary{Op: ">=", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 340282366920938463463374607431768211456.0}, Ty: ir.TyBool},
				Then: []ir.Stmt{trap()}},
			&ir.LocalSet{LocalID: 2, Val: &ir.Cast{Src: &ir.Binary{Op: "/", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 18446744073709551616.0}, Ty: ir.TyF64}, DstTy: u64}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.Binary{Op: "*", Left: &ir.Cast{Src: lgU(2), DstTy: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 18446744073709551616.0}, Ty: ir.TyF64}, Ty: ir.TyF64}},
			st(0, 0, &ir.Cast{Src: &ir.LocalGet{LocalID: 3, Ty: ir.TyF64}, DstTy: u64}),
			st(0, 8, lgU(2)),
		},
	}
	wFromF64S := &ir.Func{
		Name: "__kd_w_from_f64_s",
		Params: []ir.Local{
			{ID: 0, Name: "out", Type: wideStructTy, IsParam: true},
			{ID: 1, Name: "f", Type: ir.TyF64, IsParam: true},
		},
		Locals: []ir.Local{{ID: 2, Name: "neg", Type: i32}},
		Ret:    ir.TyVoid,
		Body: []ir.Stmt{
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Ty: ir.TyBool},
				Then: []ir.Stmt{trap()}},
			&ir.LocalSet{LocalID: 2, Val: cI(0)},
			&ir.If{Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 0.0}, Ty: ir.TyBool}, Then: []ir.Stmt{
				&ir.LocalSet{LocalID: 2, Val: cI(1)},
				&ir.LocalSet{LocalID: 1, Val: &ir.Unary{Op: "-", Operand: &ir.LocalGet{LocalID: 1, Ty: ir.TyF64}, Ty: ir.TyF64}},
			}},
			&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_from_f64_u", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
				&ir.LocalGet{LocalID: 1, Ty: ir.TyF64},
			}, Ty: ir.TyVoid}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: lgI(2), Right: cI(0), Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.Eval{Expr: &ir.Call{FuncName: "__kd_w_neg", Args: []ir.Expr{
						&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
						&ir.LocalGet{LocalID: 0, Ty: wideStructTy},
					}, Ty: ir.TyVoid}},
				},
			},
		},
	}

	helpers := []*ir.Func{
		u64MulHi, i64MulHi,
		wAdd, wSub, wNeg, wNot, wAnd, wOr, wXor,
		wCmpU, wCmpS,
		wMul, wMulHiU, wMulHiS,
		wShl, wShrU, wShrS,
		wDivModU, wDivU, wRemU, wDivS, wRemS,
		wToF64U, wToF32U, wToF64S, wToF32S, wFromF64U, wFromF64S,
	}
	for _, h := range helpers {
		var prolog []ir.Stmt
		for _, l := range h.Locals {
			if l.Type.Kind == ir.TypeStruct && l.Type.Name == wideStructName {
				prolog = append(prolog, &ir.LocalSet{
					LocalID: l.ID,
					Val:     &ir.StructLit{StructName: wideStructName, Ty: wideStructTy},
				})
			}
		}
		if len(prolog) > 0 {
			h.Body = append(prolog, h.Body...)
		}
	}
	return helpers
}
