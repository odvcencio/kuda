package frontend

import (
	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// An operand can observe state, change it, or both. Capturing just the
// operands that cross a later effect keeps pure arithmetic in expression
// form for optimization and specialized emitters.
type evaluation uint8

const (
	observes evaluation = 1 << iota
	changes
)

func (fc *fnLowerCtx) evaluation(e ir.Expr) evaluation {
	switch x := e.(type) {
	case nil, *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool, *ir.ConstStr, *ir.ConstBytes, *ir.ConstNull:
		return 0
	case *ir.LocalGet:
		if fc.fn.LocalByID(x.LocalID).Mutable {
			return observes
		}
		return 0
	case *ir.GlobalGet:
		return observes
	case *ir.Unary:
		if x.Op == "*" {
			return observes | fc.evaluation(x.Operand)
		}
		return fc.evaluation(x.Operand)
	case *ir.Binary:
		v := fc.evaluation(x.Left) | fc.evaluation(x.Right)
		if x.Op == "/" || x.Op == "%" {
			v |= observes
		}
		return v
	case *ir.Cast:
		return fc.evaluation(x.Src)
	case *ir.FieldGet:
		return observes | fc.evaluation(x.Base)
	case *ir.IndexGet:
		return observes | fc.evaluation(x.Base) | fc.evaluation(x.Index)
	case *ir.MathUnary:
		return fc.evaluation(x.Arg)
	case *ir.MathBinary:
		return fc.evaluation(x.A) | fc.evaluation(x.B)
	case *ir.SliceLen:
		return fc.evaluation(x.Slice)
	case *ir.SlicePtr:
		return fc.evaluation(x.Slice)
	case *ir.SliceSub:
		return observes | fc.evaluation(x.Slice) | fc.evaluation(x.Start) | fc.evaluation(x.End)
	case *ir.TagOf:
		return fc.evaluation(x.Val)
	case *ir.Call:
		// Scalar builtins read their arguments without changing state.
		// User declarations shadow the prelude and can mutate globals.
		if x.NumericOp != "" || (fc.cf.FnSigs[x.FuncName] == nil && fc.cf.Externs[x.FuncName] == nil && mathcall.Builtin(x) != "") {
			return fc.evaluations(x.Args)
		}
	case *ir.SimdOp:
		if x.Op == "store" || x.Op == "store_masked" || x.Op == "scatter" {
			return changes
		}
		eff := fc.evaluations(x.Args) | fc.evaluation(x.Active)
		if x.Op == "load" || x.Op == "gather" {
			eff |= observes
		}
		return eff
	case *ir.StructLit:
		var effects evaluation
		for _, f := range x.Fields {
			effects |= fc.evaluation(f.Val)
		}
		return effects
	case *ir.ArrayLit:
		return fc.evaluations(x.Elems)
	case *ir.TupleLit:
		return fc.evaluations(x.Elems)
	case *ir.TupleGet:
		return fc.evaluation(x.Base)
	case *ir.CapAcquire, *ir.CapInvoke, *ir.CapDelegate:
		return changes
	case *ir.MakeEnum:
		return fc.evaluations(x.Payload)
	}
	return changes
}

func (fc *fnLowerCtx) evaluations(values []ir.Expr) evaluation {
	var effects evaluation
	for _, v := range values {
		effects |= fc.evaluation(v)
	}
	return effects
}

// Keep prerequisite statements with the expression that needs them.
// This matters inside a short-circuit operand or a repeated condition.
func (l *lowerer) operand(fc *fnLowerCtx, e Expr) (ir.Expr, []ir.Stmt) {
	outer := fc.preStmts
	fc.preStmts = nil
	value := l.lowerExpr(fc, e)
	pre := fc.preStmts
	fc.preStmts = outer
	return value, pre
}

func (fc *fnLowerCtx) snapshot(pos ir.Pos, v ir.Expr) ir.Expr {
	if fc.evaluation(v) == 0 {
		return v
	}
	id := fc.allocLocal("$operand", v.Type(), false)
	fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: pos, LocalID: id, Val: v})
	return &ir.LocalGet{LocalID: id, Ty: v.Type()}
}

// Give a computed array a stable address. Subslice and implicit slice
// conversions can keep using it after the original expression completes.
func (fc *fnLowerCtx) arrayValue(pos ir.Pos, v ir.Expr) ir.Expr {
	if fc == nil || v == nil || v.Type().Kind != ir.TypeArray || ir.Addressable(v) {
		return v
	}
	id := fc.allocLocal("$array", v.Type(), false)
	fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: pos, LocalID: id, Val: v})
	return &ir.LocalGet{LocalID: id, Ty: v.Type()}
}

// A borrowed array must keep its original backing storage. Save the
// view for computed addresses. A named array has a stable address.
func (fc *fnLowerCtx) beforeEffect(pos ir.Pos, v ir.Expr, want ir.Type) ir.Expr {
	if v.Type().Kind == ir.TypeArray && want.Kind == ir.TypeSlice {
		switch v.(type) {
		case *ir.LocalGet, *ir.GlobalGet:
			return v
		}
		v = &ir.SliceSub{Slice: v, Start: &ir.ConstInt{Ty: ir.TyUsize}, Ty: want}
	}
	return fc.snapshot(pos, v)
}

func (fc *fnLowerCtx) callParams(ex *CallExpr) []ir.Local {
	name := fc.cf.CallTargets[ex]
	if mc, ok := fc.cf.MethodCalls[ex]; ok {
		name = mc.Target
	}
	if name == "" {
		switch callee := ex.Callee.(type) {
		case *IdentExpr:
			name = callee.Name
		case *ScopedIdentExpr:
			name = callee.FullName()
		}
	}
	if sig := fc.cf.FnSigs[name]; sig != nil {
		return sig.Params
	}
	if ext := fc.cf.Externs[name]; ext != nil {
		return ext.Params
	}
	return nil
}

// Go only orders calls relative to other calls. C also leaves the order
// of arguments unspecified. Capture prior reads and calls before the next
// action that might change their meaning. An address receiver is already
// a reference, so this never copies the object behind it.
func (l *lowerer) operands(fc *fnLowerCtx, pos ir.Pos, receiver ir.Expr, src []Expr, params []ir.Local) []ir.Expr {
	values := make([]ir.Expr, 0, len(src)+1)
	if receiver != nil {
		values = append(values, receiver)
	}
	writes := fc.evaluation(receiver)&changes != 0
	pending := 0
	for _, e := range src {
		v, pre := l.operand(fc, e)
		effect := fc.evaluation(v)
		if pending < len(values) && (len(pre) != 0 || effect&changes != 0 || writes && effect != 0) {
			for pending < len(values) {
				var want ir.Type
				if pending < len(params) {
					want = params[pending].Type
				}
				values[pending] = fc.beforeEffect(pos, values[pending], want)
				pending++
			}
			writes = false
		}
		fc.preStmts = append(fc.preStmts, pre...)
		values = append(values, v)
		writes = writes || effect&changes != 0
	}
	return values
}

func (l *lowerer) binaryOperands(fc *fnLowerCtx, ex *BinaryExpr) (ir.Expr, ir.Expr) {
	left := l.lowerExpr(fc, ex.Left)
	right, pre := l.operand(fc, ex.Right)
	if ex.Op == "&&" || ex.Op == "||" {
		if len(pre) == 0 {
			return left, right
		}
		id := fc.allocLocal("$short", ir.TyBool, true)
		ref := &ir.LocalGet{LocalID: id, Ty: ir.TyBool}
		var cond ir.Expr = ref
		if ex.Op == "||" {
			cond = &ir.Unary{Op: "!", Operand: ref, Ty: ir.TyBool}
		}
		fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: ex.Pos, LocalID: id, Val: left},
			&ir.If{Pos: ex.Pos, Cond: cond, Then: append(pre, &ir.LocalSet{Pos: ex.Pos, LocalID: id, Val: right})})
		return ref, nil
	}
	if effect := fc.evaluation(right); len(pre) != 0 || effect&changes != 0 || effect != 0 && fc.evaluation(left)&changes != 0 {
		left = fc.snapshot(ex.Pos, left)
	}
	fc.preStmts = append(fc.preStmts, pre...)
	return left, right
}

// Both ?? and a multi-statement unwrap_or fallback evaluate the default
// only on the missing or error path.
func (fc *fnLowerCtx) coalesce(pos ir.Pos, ty ir.Type, left, right ir.Expr, pre []ir.Stmt) ir.Expr {
	lTy := left.Type()
	resTy := ty
	if (lTy.Kind == ir.TypeOptional || lTy.Kind == ir.TypeResult) && lTy.Elem != nil {
		resTy = *lTy.Elem
	}
	tmpL := fc.allocLocal("$co_l", lTy, false)
	tmpR := fc.allocLocal("$co_r", resTy, true)
	fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: pos, LocalID: tmpL, Val: left})
	var cond ir.Expr
	var okVal ir.Expr
	lRef := &ir.LocalGet{LocalID: tmpL, Ty: lTy}
	if lTy.Kind == ir.TypeOptional {
		if lTy.Elem != nil && (lTy.Elem.Kind == ir.TypeFid || lTy.Elem.Kind == ir.TypeIdx) {
			cond = &ir.Binary{Op: "!=", Left: lRef, Right: &ir.ConstInt{Ty: *lTy.Elem, Val: 0xFFFFFFFF}, Ty: ir.TyBool}
			okVal = &ir.LocalGet{LocalID: tmpL, Ty: resTy}
		} else {
			cond = &ir.FieldGet{Base: lRef, Field: "has_val", Ty: ir.TyBool}
			okVal = &ir.FieldGet{Base: lRef, Field: "val", Ty: resTy}
		}
	} else {
		cond = &ir.Binary{Op: "==", Left: &ir.FieldGet{Base: lRef, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}
		okVal = &ir.FieldGet{Base: lRef, Field: "val", Ty: resTy}
	}
	elseStmts := append(pre, &ir.LocalSet{Pos: pos, LocalID: tmpR, Val: right})
	fc.preStmts = append(fc.preStmts, &ir.If{Pos: pos, Cond: cond, Then: []ir.Stmt{&ir.LocalSet{Pos: pos, LocalID: tmpR, Val: okVal}}, Else: elseStmts})
	return &ir.LocalGet{LocalID: tmpR, Ty: resTy}
}

// Borrow an existing location directly. A computed receiver has no
// address until it is evaluated once into storage in the current frame.
func (fc *fnLowerCtx) borrow(pos ir.Pos, op string, v ir.Expr, t ir.Type) ir.Expr {
	if !ir.Addressable(v) {
		id := fc.allocLocal("$borrow", v.Type(), op == "&mut")
		fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: pos, LocalID: id, Val: v})
		v = &ir.LocalGet{LocalID: id, Ty: v.Type()}
	}
	return &ir.Unary{Op: op, Operand: v, Ty: t}
}
