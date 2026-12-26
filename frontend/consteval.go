package frontend

import (
	"math"

	"github.com/odvcencio/kuda/ir"
)

const maxConstEvalDepth = 64

type constValKind uint8

const (
	constNone constValKind = iota
	constInt
	constFloat
	constBool
	constStr
)

type constVal struct {
	kind constValKind
	i64  int64
	f64  float64
	b    bool
	s    string
	ty   ir.Type
}

// evalConstExpr folds constant expressions at compile time with full support for
// arithmetic, bitwise, shift, unary, boolean, @sizeof(T)/sizeof(T), @offsetof(S,f),
// casts, const identifier lookup, and dimensional physical unit arithmetic.
func (c *checker) evalConstExpr(e Expr, depth int) (constVal, bool) {
	if e == nil || depth > maxConstEvalDepth {
		return constVal{}, false
	}
	switch x := e.(type) {
	case *IntLitExpr:
		ty := ir.TyI64
		if x.Suffix != "" {
			if t, ok := ir.LookupPrimitive(x.Suffix); ok {
				ty = t
			}
		}
		return constVal{kind: constInt, i64: int64(x.Val), ty: ty}, true

	case *FloatLitExpr:
		ty := ir.TyF64
		if x.Suffix == "f32" {
			ty = ir.TyF32
		}
		return constVal{kind: constFloat, f64: x.Val, ty: ty}, true

	case *UnitLitExpr:
		return constVal{kind: constInt, i64: x.Val, ty: x.Ty}, true

	case *BoolLitExpr:
		return constVal{kind: constBool, b: x.Val, ty: ir.TyBool}, true

	case *StringLitExpr:
		if x.IsBytes {
			return constVal{}, false
		}
		return constVal{kind: constStr, s: x.Val, ty: ir.TyStr}, true

	case *ParenExpr:
		return c.evalConstExpr(x.Inner, depth+1)

	case *IdentExpr:
		if cd, ok := c.cf.Consts[x.Name]; ok {
			switch {
			case cd.Type.Kind == ir.TypeBool:
				return constVal{kind: constBool, b: cd.ValI64 != 0, ty: ir.TyBool}, true
			case cd.Type.IsFloat():
				return constVal{kind: constFloat, f64: cd.ValF64, ty: cd.Type}, true
			case cd.Type.Kind == ir.TypeStr:
				return constVal{kind: constStr, s: cd.ValStr, ty: ir.TyStr}, true
			default:
				return constVal{kind: constInt, i64: cd.ValI64, ty: cd.Type}, true
			}
		}
		return constVal{}, false

	case *UnaryExpr:
		v, ok := c.evalConstExpr(x.Operand, depth+1)
		if !ok {
			return constVal{}, false
		}
		switch x.Op {
		case "-":
			if v.kind == constInt {
				return constVal{kind: constInt, i64: -v.i64, ty: v.ty}, true
			}
			if v.kind == constFloat {
				return constVal{kind: constFloat, f64: -v.f64, ty: v.ty}, true
			}
		case "~":
			if v.kind == constInt && !v.ty.IsUnit() {
				return constVal{kind: constInt, i64: ^v.i64, ty: v.ty}, true
			}
		case "!":
			if v.kind == constBool {
				return constVal{kind: constBool, b: !v.b, ty: ir.TyBool}, true
			}
		}
		return constVal{}, false

	case *BinaryExpr:
		l, lok := c.evalConstExpr(x.Left, depth+1)
		r, rok := c.evalConstExpr(x.Right, depth+1)
		if !lok || !rok {
			return constVal{}, false
		}
		return evalConstBinary(x.Op, l, r)

	case *CastExpr:
		v, ok := c.evalConstExpr(x.Value, depth+1)
		if !ok {
			return constVal{}, false
		}
		dst := c.resolveConstTypeRef(x.TypeRef)
		if dst.Kind == ir.TypeInvalid {
			return constVal{}, false
		}
		switch {
		case dst.IsFloat():
			if v.kind == constFloat {
				return constVal{kind: constFloat, f64: v.f64, ty: dst}, true
			}
			if v.kind == constInt {
				return constVal{kind: constFloat, f64: float64(v.i64), ty: dst}, true
			}
		case dst.IsInteger() || dst.IsUnit():
			if v.kind == constInt {
				return constVal{kind: constInt, i64: v.i64, ty: dst}, true
			}
			if v.kind == constFloat && !math.IsNaN(v.f64) && !math.IsInf(v.f64, 0) {
				return constVal{kind: constInt, i64: int64(v.f64), ty: dst}, true
			}
		}
		return constVal{}, false

	case *IntrinsicExpr:
		switch x.Kind {
		case "sizeof":
			resolved := c.resolveConstTypeRef(x.TypeRef)
			if sz, _, ok := ir.TypeSizeAlign(resolved, c.cf.PtrSize, c.cf.Structs, c.cf.Enums); ok {
				return constVal{kind: constInt, i64: int64(sz), ty: ir.TyUsize}, true
			}
		case "offsetof":
			if sd, ok := c.cf.Structs[x.TypeName]; ok {
				if fl, fok := sd.ByName[x.Field]; fok {
					return constVal{kind: constInt, i64: int64(fl.Offset), ty: ir.TyUsize}, true
				}
			}
		}
		return constVal{}, false

	case *CallExpr:
		// Support sizeof(T) as a compile-time constant expression alongside @sizeof(T).
		if id, ok := x.Callee.(*IdentExpr); ok && id.Name == "sizeof" && len(x.Args) == 1 {
			if tr := exprAsTypeRef(x.Args[0]); tr != nil {
				resolved := c.resolveConstTypeRef(tr)
				if sz, _, ok := ir.TypeSizeAlign(resolved, c.cf.PtrSize, c.cf.Structs, c.cf.Enums); ok {
					return constVal{kind: constInt, i64: int64(sz), ty: ir.TyUsize}, true
				}
			}
		}
		return constVal{}, false
	}
	return constVal{}, false
}

func evalConstBinary(op string, l, r constVal) (constVal, bool) {
	if l.kind == constBool && r.kind == constBool {
		switch op {
		case "&&":
			return constVal{kind: constBool, b: l.b && r.b, ty: ir.TyBool}, true
		case "||":
			return constVal{kind: constBool, b: l.b || r.b, ty: ir.TyBool}, true
		case "==":
			return constVal{kind: constBool, b: l.b == r.b, ty: ir.TyBool}, true
		case "!=":
			return constVal{kind: constBool, b: l.b != r.b, ty: ir.TyBool}, true
		}
		return constVal{}, false
	}

	if l.kind == constStr && r.kind == constStr {
		switch op {
		case "==":
			return constVal{kind: constBool, b: l.s == r.s, ty: ir.TyBool}, true
		case "!=":
			return constVal{kind: constBool, b: l.s != r.s, ty: ir.TyBool}, true
		}
		return constVal{}, false
	}

	if l.kind == constFloat || r.kind == constFloat {
		if l.ty.IsUnit() || r.ty.IsUnit() {
			return constVal{}, false
		}
		lf := l.f64
		if l.kind == constInt {
			lf = float64(l.i64)
		} else if l.kind != constFloat {
			return constVal{}, false
		}
		rf := r.f64
		if r.kind == constInt {
			rf = float64(r.i64)
		} else if r.kind != constFloat {
			return constVal{}, false
		}
		ty := ir.TyF64
		if l.ty.Kind == ir.TypeF32 && r.ty.Kind == ir.TypeF32 {
			ty = ir.TyF32
		}
		switch op {
		case "+":
			return constVal{kind: constFloat, f64: lf + rf, ty: ty}, true
		case "-":
			return constVal{kind: constFloat, f64: lf - rf, ty: ty}, true
		case "*":
			return constVal{kind: constFloat, f64: lf * rf, ty: ty}, true
		case "/":
			if rf == 0 {
				return constVal{}, false
			}
			return constVal{kind: constFloat, f64: lf / rf, ty: ty}, true
		case "==":
			return constVal{kind: constBool, b: lf == rf, ty: ir.TyBool}, true
		case "!=":
			return constVal{kind: constBool, b: lf != rf, ty: ir.TyBool}, true
		case "<":
			return constVal{kind: constBool, b: lf < rf, ty: ir.TyBool}, true
		case "<=":
			return constVal{kind: constBool, b: lf <= rf, ty: ir.TyBool}, true
		case ">":
			return constVal{kind: constBool, b: lf > rf, ty: ir.TyBool}, true
		case ">=":
			return constVal{kind: constBool, b: lf >= rf, ty: ir.TyBool}, true
		}
		return constVal{}, false
	}

	if l.kind != constInt || r.kind != constInt {
		return constVal{}, false
	}

	// Dimensional physical unit constant arithmetic.
	if l.ty.IsUnit() || r.ty.IsUnit() {
		if l.ty.IsUnit() && r.ty.IsUnit() {
			if l.ty.Kind != r.ty.Kind {
				return constVal{}, false
			}
			switch op {
			case "+":
				return constVal{kind: constInt, i64: l.i64 + r.i64, ty: l.ty}, true
			case "-":
				return constVal{kind: constInt, i64: l.i64 - r.i64, ty: l.ty}, true
			case "/":
				if r.i64 == 0 {
					return constVal{}, false
				}
				if l.ty.Kind == ir.TypeBytes {
					return constVal{kind: constInt, i64: int64(uint64(l.i64) / uint64(r.i64)), ty: ir.TyU64}, true
				}
				return constVal{kind: constInt, i64: l.i64 / r.i64, ty: ir.TyI64}, true
			case "==":
				return constVal{kind: constBool, b: l.i64 == r.i64, ty: ir.TyBool}, true
			case "!=":
				return constVal{kind: constBool, b: l.i64 != r.i64, ty: ir.TyBool}, true
			case "<":
				return cmpUnitConst(op, l, r)
			case "<=":
				return cmpUnitConst(op, l, r)
			case ">":
				return cmpUnitConst(op, l, r)
			case ">=":
				return cmpUnitConst(op, l, r)
			}
			return constVal{}, false
		}
		if l.ty.IsUnit() && !r.ty.IsUnit() && r.ty.IsInteger() {
			switch op {
			case "*":
				if l.ty.Kind == ir.TypeBytes {
					return constVal{kind: constInt, i64: int64(uint64(l.i64) * uint64(r.i64)), ty: l.ty}, true
				}
				return constVal{kind: constInt, i64: l.i64 * r.i64, ty: l.ty}, true
			case "/":
				if r.i64 == 0 {
					return constVal{}, false
				}
				if l.ty.Kind == ir.TypeBytes {
					return constVal{kind: constInt, i64: int64(uint64(l.i64) / uint64(r.i64)), ty: l.ty}, true
				}
				return constVal{kind: constInt, i64: l.i64 / r.i64, ty: l.ty}, true
			}
			return constVal{}, false
		}
		if !l.ty.IsUnit() && l.ty.IsInteger() && r.ty.IsUnit() && op == "*" {
			if r.ty.Kind == ir.TypeBytes {
				return constVal{kind: constInt, i64: int64(uint64(l.i64) * uint64(r.i64)), ty: r.ty}, true
			}
			return constVal{kind: constInt, i64: l.i64 * r.i64, ty: r.ty}, true
		}
		return constVal{}, false
	}

	// Pure integer constant arithmetic.
	ty := l.ty
	if ty.Kind == ir.TypeInvalid {
		ty = r.ty
	}
	if ty.Kind == ir.TypeInvalid {
		ty = ir.TyI64
	}
	switch op {
	case "+":
		return constVal{kind: constInt, i64: l.i64 + r.i64, ty: ty}, true
	case "-":
		return constVal{kind: constInt, i64: l.i64 - r.i64, ty: ty}, true
	case "*":
		return constVal{kind: constInt, i64: l.i64 * r.i64, ty: ty}, true
	case "/":
		if r.i64 == 0 {
			return constVal{}, false
		}
		if l.ty.IsUnsigned() && r.ty.IsUnsigned() {
			return constVal{kind: constInt, i64: int64(uint64(l.i64) / uint64(r.i64)), ty: ty}, true
		}
		if l.i64 == math.MinInt64 && r.i64 == -1 {
			return constVal{}, false
		}
		return constVal{kind: constInt, i64: l.i64 / r.i64, ty: ty}, true
	case "%":
		if r.i64 == 0 {
			return constVal{}, false
		}
		if l.ty.IsUnsigned() && r.ty.IsUnsigned() {
			return constVal{kind: constInt, i64: int64(uint64(l.i64) % uint64(r.i64)), ty: ty}, true
		}
		if l.i64 == math.MinInt64 && r.i64 == -1 {
			return constVal{}, false
		}
		return constVal{kind: constInt, i64: l.i64 % r.i64, ty: ty}, true
	case "&":
		return constVal{kind: constInt, i64: l.i64 & r.i64, ty: ty}, true
	case "|":
		return constVal{kind: constInt, i64: l.i64 | r.i64, ty: ty}, true
	case "^":
		return constVal{kind: constInt, i64: l.i64 ^ r.i64, ty: ty}, true
	case "<<":
		if r.i64 < 0 || r.i64 >= 64 {
			return constVal{}, false
		}
		return constVal{kind: constInt, i64: int64(uint64(l.i64) << uint(r.i64)), ty: ty}, true
	case ">>":
		if r.i64 < 0 || r.i64 >= 64 {
			return constVal{}, false
		}
		if l.ty.IsUnsigned() {
			return constVal{kind: constInt, i64: int64(uint64(l.i64) >> uint(r.i64)), ty: ty}, true
		}
		return constVal{kind: constInt, i64: l.i64 >> uint(r.i64), ty: ty}, true
	case "==":
		return constVal{kind: constBool, b: l.i64 == r.i64, ty: ir.TyBool}, true
	case "!=":
		return constVal{kind: constBool, b: l.i64 != r.i64, ty: ir.TyBool}, true
	case "<":
		return constVal{kind: constBool, b: l.i64 < r.i64, ty: ir.TyBool}, true
	case "<=":
		return constVal{kind: constBool, b: l.i64 <= r.i64, ty: ir.TyBool}, true
	case ">":
		return constVal{kind: constBool, b: l.i64 > r.i64, ty: ir.TyBool}, true
	case ">=":
		return constVal{kind: constBool, b: l.i64 >= r.i64, ty: ir.TyBool}, true
	}
	return constVal{}, false
}

func cmpUnitConst(op string, l, r constVal) (constVal, bool) {
	var res bool
	if l.ty.Kind == ir.TypeBytes {
		lu, ru := uint64(l.i64), uint64(r.i64)
		switch op {
		case "<":
			res = lu < ru
		case "<=":
			res = lu <= ru
		case ">":
			res = lu > ru
		case ">=":
			res = lu >= ru
		}
	} else {
		switch op {
		case "<":
			res = l.i64 < r.i64
		case "<=":
			res = l.i64 <= r.i64
		case ">":
			res = l.i64 > r.i64
		case ">=":
			res = l.i64 >= r.i64
		}
	}
	return constVal{kind: constBool, b: res, ty: ir.TyBool}, true
}

func (c *checker) resolveConstTypeRef(tr *TypeRef) ir.Type {
	if tr == nil {
		return ir.TyInvalid
	}
	if c.cf.ResolvedTypeRefs != nil {
		if t, ok := c.cf.ResolvedTypeRefs[tr]; ok && t.Kind != ir.TypeInvalid {
			return t
		}
	}
	// Look up without emitting diagnostics for tentative constant evaluation.
	switch tr.Kind {
	case "prim", "named":
		if t, ok := ir.LookupPrimitive(tr.Name); ok {
			return t
		}
		if t, ok := c.cf.Aliases[tr.Name]; ok {
			return t
		}
		if _, ok := c.cf.Structs[tr.Name]; ok {
			return ir.StructType(tr.Name)
		}
		if ed, ok := c.cf.Enums[tr.Name]; ok {
			return ir.EnumType(tr.Name, ed.Repr)
		}
		return ir.TyInvalid
	default:
		return c.resolveTypeInner(tr)
	}
}

func exprAsTypeRef(e Expr) *TypeRef {
	switch x := e.(type) {
	case *IdentExpr:
		if _, ok := ir.LookupPrimitive(x.Name); ok {
			return &TypeRef{Pos: x.Pos, Kind: "prim", Name: x.Name}
		}
		return &TypeRef{Pos: x.Pos, Kind: "named", Name: x.Name}
	case *ScopedIdentExpr:
		return &TypeRef{Pos: x.Pos, Kind: "named", Name: x.FullName()}
	default:
		return nil
	}
}

// lowerConstExprIfFoldable returns a folded ir.Const* node if e is a pure
// compile-time constant expression, preserving exact resolved type information.
func (l *lowerer) lowerConstExprIfFoldable(e Expr, ty ir.Type) (ir.Expr, bool) {
	c := &checker{cf: l.cf}
	cv, ok := c.evalConstExpr(e, 0)
	if !ok {
		return nil, false
	}
	outTy := ty
	if outTy.Kind == ir.TypeInvalid || outTy.Kind == ir.TypeAny {
		outTy = cv.ty
	}
	switch cv.kind {
	case constInt:
		return &ir.ConstInt{Ty: outTy, Val: uint64(cv.i64)}, true
	case constFloat:
		return &ir.ConstFloat{Ty: outTy, Val: cv.f64}, true
	case constBool:
		return &ir.ConstBool{Val: cv.b}, true
	case constStr:
		off := l.mod.AddData([]byte(cv.s))
		return &ir.ConstStr{Val: cv.s, DataOff: off}, true
	default:
		return nil, false
	}
}
