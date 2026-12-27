package frontend

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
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
	hi   uint64 // high 64-bit limb for 128-bit integer constants
	f64  float64
	b    bool
	s    string
	ty   ir.Type
}

func floatValue(ty ir.Type, value float64) constVal {
	return constVal{kind: constFloat, ty: ty, f64: ir.RoundFloat(value, ty)}
}

// coerceFloat applies a declaration or cast after the expression has
// been evaluated at its own precision.
func (v constVal) coerceFloat(ty ir.Type) constVal {
	if ty.IsFloat() {
		switch v.kind {
		case constFloat:
			return floatValue(ty, v.f64)
		case constInt:
			if v.ty.Is128Bit() {
				u := ir.Uint128{Lo: uint64(v.i64), Hi: v.hi}
				if v.ty.IsSigned() {
					return floatValue(ty, u.Int128ToFloat(ty))
				}
				return floatValue(ty, u.Uint128ToFloat(ty))
			}
			return floatValue(ty, ir.FloatFromInt(uint64(v.i64), v.ty.IsSigned(), ty))
		}
	}
	return v
}

func (c *checker) evalConstExpr(e Expr, depth int) (constVal, bool) {
	return c.evalConstAs(e, ir.TyInvalid, depth)
}

// Before type checking a declaration the context gives unsuffixed
// literals their type. Once available, the checked type is authoritative.
func (c *checker) evalConstAs(e Expr, want ir.Type, depth int) (constVal, bool) {
	if ty := c.cf.ExprTypes[e]; ty.Kind != ir.TypeInvalid && ty.Kind != ir.TypeAny {
		want = ty
	}
	if e == nil || depth > maxConstEvalDepth {
		return constVal{}, false
	}
	switch x := e.(type) {
	case *IntLitExpr:
		ty := ir.TyI64
		if x.Suffix == "" {
			if want.IsFloat() {
				return floatValue(want, ir.FloatFromInt(x.Val, false, want)), true
			}
			if want.IsInteger() && !want.IsUnit() && want.Kind != ir.TypeEnum {
				ty = want
			}
		}
		if x.Suffix != "" {
			if t, ok := ir.LookupPrimitive(x.Suffix); ok {
				ty = t
			}
		}
		return constVal{kind: constInt, i64: int64(x.Val), hi: x.Hi, ty: ty}, true

	case *FloatLitExpr:
		ty := ir.TyF64
		if x.Suffix == "f32" || x.Suffix == "" && want.Kind == ir.TypeF32 {
			ty = ir.TyF32
		}
		return floatValue(ty, x.valueAt(ty)), true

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
		return c.evalConstAs(x.Inner, want, depth+1)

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
				return constVal{kind: constInt, i64: cd.ValI64, hi: cd.ValI64Hi, ty: cd.Type}, true
			}
		}
		return constVal{}, false

	case *UnaryExpr:
		v, ok := c.evalConstAs(x.Operand, want, depth+1)
		if !ok {
			return constVal{}, false
		}
		switch x.Op {
		case "-":
			if v.kind == constInt {
				if v.ty.Is128Bit() {
					n := ir.Uint128{Lo: uint64(v.i64), Hi: v.hi}.Neg()
					return constVal{kind: constInt, i64: int64(n.Lo), hi: n.Hi, ty: v.ty}, true
				}
				return constVal{kind: constInt, i64: -v.i64, ty: v.ty}, true
			}
			if v.kind == constFloat {
				return constVal{kind: constFloat, f64: -v.f64, ty: v.ty}, true
			}
		case "~":
			if v.kind == constInt && !v.ty.IsUnit() {
				if v.ty.Is128Bit() {
					n := ir.Uint128{Lo: uint64(v.i64), Hi: v.hi}.Not()
					return constVal{kind: constInt, i64: int64(n.Lo), hi: n.Hi, ty: v.ty}, true
				}
				return constVal{kind: constInt, i64: ^v.i64, ty: v.ty}, true
			}
		case "!":
			if v.kind == constBool {
				return constVal{kind: constBool, b: !v.b, ty: ir.TyBool}, true
			}
		}
		return constVal{}, false

	case *BinaryExpr:
		if isCompareOp(x.Op) {
			want = ir.TyInvalid
		}
		var l, r constVal
		var lok, rok bool
		if isUntypedIntLit(x.Left) && !isUntypedIntLit(x.Right) {
			r, rok = c.evalConstAs(x.Right, want, depth+1)
			l, lok = c.evalConstAs(x.Left, r.ty, depth+1)
		} else {
			l, lok = c.evalConstAs(x.Left, want, depth+1)
			r, rok = c.evalConstAs(x.Right, l.ty, depth+1)
		}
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
			if v.kind == constInt || v.kind == constFloat {
				return v.coerceFloat(dst), true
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
			lf = l.coerceFloat(ir.TyF64).f64
		} else if l.kind != constFloat {
			return constVal{}, false
		}
		rf := r.f64
		if r.kind == constInt {
			rf = r.coerceFloat(ir.TyF64).f64
		} else if r.kind != constFloat {
			return constVal{}, false
		}
		ty := ir.TyF64
		if l.ty.Kind == ir.TypeF32 && r.ty.Kind == ir.TypeF32 {
			ty = ir.TyF32
		}
		switch op {
		case "+":
			return floatValue(ty, lf+rf), true
		case "-":
			return floatValue(ty, lf-rf), true
		case "*":
			return floatValue(ty, lf*rf), true
		case "/":
			if rf == 0 {
				return constVal{}, false
			}
			return floatValue(ty, lf/rf), true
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
	if ty.Is128Bit() || l.ty.Is128Bit() || r.ty.Is128Bit() {
		lu := ir.Uint128{Lo: uint64(l.i64), Hi: l.hi}
		ru := ir.Uint128{Lo: uint64(r.i64), Hi: r.hi}
		if !l.ty.Is128Bit() && l.ty.IsSigned() && l.i64 < 0 {
			lu.Hi = ^uint64(0)
		}
		if !r.ty.Is128Bit() && r.ty.IsSigned() && r.i64 < 0 {
			ru.Hi = ^uint64(0)
		}
		res128 := func(u ir.Uint128) (constVal, bool) {
			return constVal{kind: constInt, i64: int64(u.Lo), hi: u.Hi, ty: ty}, true
		}
		switch op {
		case "+":
			return res128(lu.Add(ru))
		case "-":
			return res128(lu.Sub(ru))
		case "*":
			return res128(lu.Mul(ru))
		case "/":
			if ty.IsUnsigned() {
				q, _, ok := lu.DivModU(ru)
				if !ok {
					return constVal{}, false
				}
				return res128(q)
			}
			q, _, dz, ov := lu.DivModS(ru)
			if dz || ov {
				return constVal{}, false
			}
			return res128(q)
		case "%":
			if ty.IsUnsigned() {
				_, rem, ok := lu.DivModU(ru)
				if !ok {
					return constVal{}, false
				}
				return res128(rem)
			}
			_, rem, dz, ov := lu.DivModS(ru)
			if dz {
				return constVal{}, false
			}
			if ov {
				return res128(ir.Uint128{})
			}
			return res128(rem)
		case "&":
			return res128(lu.And(ru))
		case "|":
			return res128(lu.Or(ru))
		case "^":
			return res128(lu.Xor(ru))
		case "<<":
			if ru.Hi != 0 || ru.Lo >= 128 {
				return constVal{}, false
			}
			return res128(lu.Shl(uint(ru.Lo)))
		case ">>":
			if ru.Hi != 0 || ru.Lo >= 128 {
				return constVal{}, false
			}
			if ty.IsSigned() {
				return res128(lu.ShrS(uint(ru.Lo)))
			}
			return res128(lu.ShrU(uint(ru.Lo)))
		case "==":
			return constVal{kind: constBool, b: lu.Eq(ru), ty: ir.TyBool}, true
		case "!=":
			return constVal{kind: constBool, b: !lu.Eq(ru), ty: ir.TyBool}, true
		case "<":
			if ty.IsSigned() {
				return constVal{kind: constBool, b: lu.CmpS(ru) < 0, ty: ir.TyBool}, true
			}
			return constVal{kind: constBool, b: lu.CmpU(ru) < 0, ty: ir.TyBool}, true
		case "<=":
			if ty.IsSigned() {
				return constVal{kind: constBool, b: lu.CmpS(ru) <= 0, ty: ir.TyBool}, true
			}
			return constVal{kind: constBool, b: lu.CmpU(ru) <= 0, ty: ir.TyBool}, true
		case ">":
			if ty.IsSigned() {
				return constVal{kind: constBool, b: lu.CmpS(ru) > 0, ty: ir.TyBool}, true
			}
			return constVal{kind: constBool, b: lu.CmpU(ru) > 0, ty: ir.TyBool}, true
		case ">=":
			if ty.IsSigned() {
				return constVal{kind: constBool, b: lu.CmpS(ru) >= 0, ty: ir.TyBool}, true
			}
			return constVal{kind: constBool, b: lu.CmpU(ru) >= 0, ty: ir.TyBool}, true
		}
		return constVal{}, false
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

// ── Phase 15B-4: Full `const` Generics Checker (KD2901 / KD2902) ──────────────

// ConstGenericDecl records the generic parameter signature of a struct, enum,
// alias, trait, or function declaration.
type ConstGenericDecl struct {
	Name       string
	Kind       string // "struct" | "enum" | "alias" | "trait" | "fn"
	Params     []TypeParam
	ConstCount int
	TotalCount int
	FnDecl     *FnDecl
	StructDecl *StructDecl
}

// ConstGenericInstance records one validated instantiation of a const-generic item.
type ConstGenericInstance struct {
	Name      string
	Args      []string
	ConstArgs map[string]int64
	Pos       ir.Pos
}

// ConstGenericEnv holds evaluated top-level constants, generic declarations, and
// validated const-generic instantiations produced by CheckConstGenerics.
type ConstGenericEnv struct {
	Decls        map[string]*ConstGenericDecl
	DeclsByArity map[string]*ConstGenericDecl
	Consts       map[string]int64
	Instances    []ConstGenericInstance
}

// CheckConstGenerics validates `const N: usize` generic parameters, normalized
// linear const expressions (`R * C`, `N + 1`, equality across calls/bindings),
// overflow/division-by-zero (`KD2902`), and argument mismatches (`KD2901`).
func CheckConstGenerics(file *File) (*ConstGenericEnv, []diag.Diagnostic) {
	env := &ConstGenericEnv{
		Decls:        make(map[string]*ConstGenericDecl),
		DeclsByArity: make(map[string]*ConstGenericDecl),
		Consts:       make(map[string]int64),
	}
	if file == nil {
		return env, nil
	}
	cg := &constGenericChecker{env: env}

	// 1. Evaluate top-level integer constants strictly (KD2902 on overflow/div0).
	for _, cd := range file.Consts {
		if cd == nil || cd.Value == nil {
			continue
		}
		val, code, msg := cg.evalIntStrict(cd.Value, nil, 0)
		if code != "" {
			if code == "KD2902" {
				cg.addDiag(cd.Pos, code, msg, "Ensure constant expressions do not overflow or divide by zero.")
			}
			continue
		}
		if cd.TypeRef != nil && !cg.fitsConstType(val, cd.TypeRef) {
			cg.addDiag(cd.Pos, "KD2902",
				fmt.Sprintf("const %s value %d out of range for %s", cd.Name, val, cd.TypeRef.String()),
				"Adjust the constant value or widen its integer type.")
			continue
		}
		env.Consts[cd.Name] = val
	}

	// 2. Register generic declarations.
	registerDecl := func(name, kind string, specs []TypeParam, legacy []string, pos ir.Pos, fn *FnDecl, st *StructDecl) {
		params := specs
		if len(params) == 0 && len(legacy) > 0 {
			params = make([]TypeParam, len(legacy))
			for i, n := range legacy {
				params[i] = TypeParam{Pos: pos, Name: n}
			}
		}
		constCount := 0
		for _, p := range params {
			if p.IsConst {
				constCount++
				if p.ConstType == nil || !isConstIntTypeRef(p.ConstType) {
					cg.addDiag(p.Pos, "KD2901",
						fmt.Sprintf("const generic parameter %s in %s must have an integer type", p.Name, name),
						"Use an integer type such as `const N: usize`.")
				}
			}
		}
		d := &ConstGenericDecl{
			Name:       name,
			Kind:       kind,
			Params:     params,
			ConstCount: constCount,
			TotalCount: len(params),
			FnDecl:     fn,
			StructDecl: st,
		}
		if _, exists := env.Decls[name]; !exists {
			env.Decls[name] = d
		}
		env.DeclsByArity[genericArityKey(name, len(params))] = d
	}

	for _, st := range file.Structs {
		registerDecl(st.Name, "struct", st.TypeParamSpecs, st.TypeParams, st.Pos, nil, st)
	}
	for _, en := range file.Enums {
		registerDecl(en.Name, "enum", en.TypeParamSpecs, en.TypeParams, en.Pos, nil, nil)
	}
	for _, al := range file.Aliases {
		registerDecl(al.Name, "alias", al.TypeParamSpecs, al.TypeParams, al.Pos, nil, nil)
	}
	for _, tr := range file.Traits {
		registerDecl(tr.Name, "trait", tr.TypeParamSpecs, tr.TypeParams, tr.Pos, nil, nil)
	}
	for _, fn := range file.Funcs {
		registerDecl(fn.Name, "fn", fn.TypeParamSpecs, fn.TypeParams, fn.Pos, fn, nil)
	}

	// 3. Validate all declaration TypeRefs (including `[CONST]T` lengths).
	for _, st := range file.Structs {
		scope := constParamScope(st.TypeParamSpecs)
		for _, f := range st.Fields {
			cg.checkTypeRef(f.TypeRef, scope)
		}
	}
	for _, en := range file.Enums {
		scope := constParamScope(en.TypeParamSpecs)
		for _, v := range en.Variants {
			for _, tt := range v.TupleTypes {
				cg.checkTypeRef(tt, scope)
			}
			for _, rf := range v.RecordFields {
				cg.checkTypeRef(rf.TypeRef, scope)
			}
		}
	}
	for _, al := range file.Aliases {
		cg.checkTypeRef(al.TypeRef, constParamScope(al.TypeParamSpecs))
	}
	for _, g := range file.Globals {
		cg.checkTypeRef(g.TypeRef, nil)
	}

	// 4. Validate function bodies and const-generic call unification (e.g. matmul<T, R, K, C>).
	for _, fn := range file.Funcs {
		scope := constParamScope(fn.TypeParamSpecs)
		if fn.Receiver != nil {
			if recv := stripRefTypeRef(fn.Receiver.TypeRef); recv != nil && recv.Kind == "generic" {
				decl, ok := env.DeclsByArity[genericArityKey(recv.Name, len(recv.Args))]
				if !ok {
					decl = env.Decls[recv.Name]
				}
				if decl != nil {
					for i, p := range decl.Params {
						if p.IsConst && i < len(recv.Args) && recv.Args[i] != nil && recv.Args[i].Kind == "named" {
							tp := p
							tp.Name = recv.Args[i].Name
							scope[tp.Name] = tp
						}
					}
				}
			}
		}
		varTypes := make(map[string]*TypeRef)
		if fn.Receiver != nil {
			cg.checkTypeRef(fn.Receiver.TypeRef, scope)
			varTypes[fn.Receiver.Name] = fn.Receiver.TypeRef
		}
		for _, p := range fn.Params {
			cg.checkTypeRef(p.TypeRef, scope)
			varTypes[p.Name] = p.TypeRef
		}
		cg.checkTypeRef(fn.RetType, scope)
		if fn.Body != nil {
			cg.checkBlock(fn.Body, scope, varTypes, fn.RetType)
		}
	}
	return env, cg.diags
}

type constGenericChecker struct {
	env   *ConstGenericEnv
	diags []diag.Diagnostic
}

func (cg *constGenericChecker) addDiag(pos ir.Pos, code, msg, hint string) {
	cg.diags = append(cg.diags, diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     pos.Line,
		Col:      pos.Col,
		Message:  msg,
		Hint:     hint,
	})
}

func constParamScope(specs []TypeParam) map[string]TypeParam {
	out := make(map[string]TypeParam)
	for _, p := range specs {
		if p.IsConst {
			out[p.Name] = p
		}
	}
	return out
}

func isConstIntTypeRef(tr *TypeRef) bool {
	if tr == nil {
		return false
	}
	t, ok := ir.LookupPrimitive(tr.Name)
	return ok && t.IsInteger()
}

func (cg *constGenericChecker) fitsConstType(v int64, tr *TypeRef) bool {
	if tr == nil {
		return true
	}
	t, ok := ir.LookupPrimitive(tr.Name)
	if !ok {
		return true
	}
	switch t.EffectiveKind() {
	case ir.TypeU8:
		return v >= 0 && v <= math.MaxUint8
	case ir.TypeU16:
		return v >= 0 && v <= math.MaxUint16
	case ir.TypeU32:
		return v >= 0 && v <= math.MaxUint32
	case ir.TypeU64, ir.TypeUsize:
		return v >= 0
	case ir.TypeI8:
		return v >= math.MinInt8 && v <= math.MaxInt8
	case ir.TypeI16:
		return v >= math.MinInt16 && v <= math.MaxInt16
	case ir.TypeI32:
		return v >= math.MinInt32 && v <= math.MaxInt32
	default:
		return true
	}
}

func (cg *constGenericChecker) checkTypeRef(tr *TypeRef, scope map[string]TypeParam) {
	if tr == nil {
		return
	}
	switch tr.Kind {
	case "slice", "ptr", "ref", "opt", "err", "chan":
		cg.checkTypeRef(tr.Elem, scope)
	case "err_union":
		if tr.ErrUnion != nil {
			cg.checkTypeRef(tr.ErrUnion.OkType, scope)
			for _, et := range tr.ErrUnion.ErrTypes {
				cg.checkTypeRef(et, scope)
			}
		}
	case "array":
		if tr.ArrayLenExpr != nil {
			if !dimExprUsesScope(tr.ArrayLenExpr, scope) {
				val, code, msg := evalDimExprChecked(tr.ArrayLenExpr, cg.env.Consts, 0)
				if code != "" {
					cg.addDiag(tr.Pos, code, msg, "Use a valid positive integer constant expression for array length.")
				} else if val <= 0 || val > math.MaxUint32 {
					cg.addDiag(tr.Pos, "KD2902",
						fmt.Sprintf("array length %q must be in 1..%d, got %d", formatExpr(tr.ArrayLenExpr), uint64(math.MaxUint32), val),
						"Specify a positive compile-time array length within uint32 range.")
				}
			}
		} else if tr.ArrayLenConst != "" {
			if _, inScope := scope[tr.ArrayLenConst]; !inScope {
				val, code, msg := cg.evalConstStringStrict(tr.ArrayLenConst, nil)
				if code != "" {
					cg.addDiag(tr.Pos, code, msg, "Use a valid positive integer constant expression for array length.")
				} else if val <= 0 || val > math.MaxUint32 {
					cg.addDiag(tr.Pos, "KD2902",
						fmt.Sprintf("array length %q must be positive, got %d", tr.ArrayLenConst, val),
						"Specify a positive compile-time array length.")
				}
			}
		}
		cg.checkTypeRef(tr.Elem, scope)
	case "generic":
		for _, a := range tr.Args {
			cg.checkTypeRef(a, scope)
		}
		decl, ok := cg.env.DeclsByArity[genericArityKey(tr.Name, len(tr.Args))]
		if !ok {
			decl, ok = cg.env.Decls[tr.Name]
		}
		if !ok || decl.ConstCount == 0 {
			return
		}
		if len(tr.Args) != decl.TotalCount {
			cg.addDiag(tr.Pos, "KD2901",
				fmt.Sprintf("%s expects %d generic argument(s), got %d", tr.Name, decl.TotalCount, len(tr.Args)),
				"Supply the exact number of type and const generic arguments.")
			return
		}
		inst := ConstGenericInstance{
			Name:      tr.Name,
			Args:      make([]string, len(tr.Args)),
			ConstArgs: make(map[string]int64),
			Pos:       tr.Pos,
		}
		for i, tp := range decl.Params {
			arg := tr.Args[i]
			inst.Args[i] = arg.String()
			if tp.IsConst {
				val, known, code, msg := cg.evalTypeArgConst(arg, scope)
				if code != "" {
					cg.addDiag(arg.Pos, code, msg, "Supply a compile-time integer constant for this const generic parameter.")
					continue
				}
				if known {
					if !cg.fitsConstType(val, tp.ConstType) {
						cg.addDiag(arg.Pos, "KD2902",
							fmt.Sprintf("const generic argument %s=%d out of range for %s", tp.Name, val, tp.ConstType.String()),
							"Keep const generic dimensions within the declared integer bounds.")
						continue
					}
					inst.ConstArgs[tp.Name] = val
				}
			} else if arg.Kind == "const_int" {
				cg.addDiag(arg.Pos, "KD2901",
					fmt.Sprintf("expected type argument for %s in %s, got const integer %s", tp.Name, tr.Name, arg.Name),
					"Pass a type name for non-const generic parameters.")
			}
		}
		cg.env.Instances = append(cg.env.Instances, inst)
	}
}

func (cg *constGenericChecker) evalTypeArgConst(arg *TypeRef, scope map[string]TypeParam) (val int64, known bool, code, msg string) {
	if arg == nil {
		return 0, false, "KD2901", "missing const generic argument"
	}
	if arg.Kind == "const_int" {
		if arg.ConstExpr != nil {
			if dimExprUsesScope(arg.ConstExpr, scope) {
				return 0, false, "", ""
			}
			v, c, m := evalDimExprChecked(arg.ConstExpr, cg.env.Consts, 0)
			if c != "" {
				return 0, false, c, m
			}
			return v, true, "", ""
		}
		if arg.ConstVal > math.MaxInt64 {
			return 0, false, "KD2902", fmt.Sprintf("const integer literal %s overflows i64", arg.Name)
		}
		return int64(arg.ConstVal), true, "", ""
	}
	if arg.Kind == "named" || arg.Kind == "prim" {
		if _, inScope := scope[arg.Name]; inScope {
			return 0, false, "", ""
		}
		if v, ok := cg.env.Consts[arg.Name]; ok {
			return v, true, "", ""
		}
		// Allow normalized linear expressions encoded in Name (e.g. "R*C" or "N+1").
		if strings.ContainsAny(arg.Name, "+-*/") {
			v, c, m := cg.evalConstStringStrict(arg.Name, scope)
			if c != "" {
				return 0, false, c, m
			}
			return v, true, "", ""
		}
		return 0, false, "KD2901", fmt.Sprintf("expected integer const for generic argument, got %q", arg.Name)
	}
	return 0, false, "KD2901", fmt.Sprintf("expected integer const for generic argument, got %s", arg.String())
}

func (cg *constGenericChecker) evalConstStringStrict(expr string, scope map[string]TypeParam) (int64, string, string) {
	toks := tokenizeLinearConst(expr)
	p := &linearConstParser{toks: toks, consts: cg.env.Consts, scope: scope}
	v, code, msg := p.parseAddSub()
	if code != "" {
		return 0, code, msg
	}
	if p.pos < len(p.toks) {
		return 0, "KD2901", fmt.Sprintf("unexpected token %q in const expression %q", p.toks[p.pos], expr)
	}
	return v, "", ""
}

func (cg *constGenericChecker) evalIntStrict(e Expr, bindings map[string]int64, depth int) (int64, string, string) {
	if e == nil || depth > maxConstEvalDepth {
		return 0, "KD2901", "invalid or overly nested const expression"
	}
	switch x := e.(type) {
	case *IntLitExpr:
		if x.Val > math.MaxInt64 {
			return 0, "KD2902", fmt.Sprintf("integer literal %s overflows signed 64-bit const range", x.Raw)
		}
		return int64(x.Val), "", ""
	case *ParenExpr:
		return cg.evalIntStrict(x.Inner, bindings, depth+1)
	case *IdentExpr:
		if bindings != nil {
			if v, ok := bindings[x.Name]; ok {
				return v, "", ""
			}
		}
		if v, ok := cg.env.Consts[x.Name]; ok {
			return v, "", ""
		}
		return 0, "KD2901", fmt.Sprintf("unknown const identifier %q", x.Name)
	case *UnaryExpr:
		v, code, msg := cg.evalIntStrict(x.Operand, bindings, depth+1)
		if code != "" {
			return 0, code, msg
		}
		switch x.Op {
		case "-":
			if v == math.MinInt64 {
				return 0, "KD2902", "const unary negation overflow on i64 min"
			}
			return -v, "", ""
		case "+":
			return v, "", ""
		default:
			return 0, "KD2901", fmt.Sprintf("unsupported const unary operator %q", x.Op)
		}
	case *BinaryExpr:
		l, lc, lm := cg.evalIntStrict(x.Left, bindings, depth+1)
		if lc != "" {
			return 0, lc, lm
		}
		r, rc, rm := cg.evalIntStrict(x.Right, bindings, depth+1)
		if rc != "" {
			return 0, rc, rm
		}
		return evalCheckedIntOp(x.Op, l, r)
	default:
		return 0, "KD2901", "expression is not a compile-time integer constant"
	}
}

func evalCheckedIntOp(op string, l, r int64) (int64, string, string) {
	switch op {
	case "+":
		if (r > 0 && l > math.MaxInt64-r) || (r < 0 && l < math.MinInt64-r) {
			return 0, "KD2902", fmt.Sprintf("const addition overflow: %d + %d", l, r)
		}
		return l + r, "", ""
	case "-":
		if (r < 0 && l > math.MaxInt64+r) || (r > 0 && l < math.MinInt64+r) {
			return 0, "KD2902", fmt.Sprintf("const subtraction overflow: %d - %d", l, r)
		}
		return l - r, "", ""
	case "*":
		if l == 0 || r == 0 {
			return 0, "", ""
		}
		if (l == -1 && r == math.MinInt64) || (r == -1 && l == math.MinInt64) {
			return 0, "KD2902", fmt.Sprintf("const multiplication overflow: %d * %d", l, r)
		}
		prod := l * r
		if prod/r != l {
			return 0, "KD2902", fmt.Sprintf("const multiplication overflow: %d * %d", l, r)
		}
		return prod, "", ""
	case "/":
		if r == 0 {
			return 0, "KD2902", "const division by zero"
		}
		if l == math.MinInt64 && r == -1 {
			return 0, "KD2902", "const division overflow: i64 min / -1"
		}
		return l / r, "", ""
	case "%":
		if r == 0 {
			return 0, "KD2902", "const modulo by zero"
		}
		if l == math.MinInt64 && r == -1 {
			return 0, "KD2902", "const modulo overflow: i64 min % -1"
		}
		return l % r, "", ""
	case "<<":
		if r < 0 || r >= 64 {
			return 0, "KD2902", fmt.Sprintf("const shift out of range: << %d", r)
		}
		return int64(uint64(l) << uint(r)), "", ""
	case ">>":
		if r < 0 || r >= 64 {
			return 0, "KD2902", fmt.Sprintf("const shift out of range: >> %d", r)
		}
		return l >> uint(r), "", ""
	default:
		return 0, "KD2901", fmt.Sprintf("unsupported const operator %q", op)
	}
}

func (cg *constGenericChecker) checkBlock(b *Block, scope map[string]TypeParam, vars map[string]*TypeRef, retTy *TypeRef) {
	if b == nil {
		return
	}
	localVars := make(map[string]*TypeRef, len(vars))
	for k, v := range vars {
		localVars[k] = v
	}
	for _, st := range b.Stmts {
		switch s := st.(type) {
		case *LetStmt:
			if s.TypeRef != nil {
				cg.checkTypeRef(s.TypeRef, scope)
			}
			rhsTy := cg.inferExprTypeRef(s.Value, scope, localVars)
			if s.TypeRef != nil && rhsTy != nil {
				cg.checkTypeRefCompat(s.Pos, s.TypeRef, rhsTy, scope)
			}
			if s.TypeRef != nil {
				localVars[s.Name] = s.TypeRef
			} else if rhsTy != nil {
				localVars[s.Name] = rhsTy
			}
		case *ReturnStmt:
			if s.Value != nil {
				rhsTy := cg.inferExprTypeRef(s.Value, scope, localVars)
				if retTy != nil && rhsTy != nil {
					cg.checkTypeRefCompat(s.Pos, retTy, rhsTy, scope)
				}
			}
		case *AssignStmt:
			cg.inferExprTypeRef(s.Value, scope, localVars)
		case *ExprStmt:
			cg.inferExprTypeRef(s.Expr, scope, localVars)
		case *WhileStmt:
			cg.inferExprTypeRef(s.Cond, scope, localVars)
			cg.checkBlock(s.Body, scope, localVars, retTy)
		case *ForStmt:
			cg.inferExprTypeRef(s.Start, scope, localVars)
			cg.inferExprTypeRef(s.End, scope, localVars)
			cg.checkBlock(s.Body, scope, localVars, retTy)
		case *IfExpr:
			cg.checkIfExpr(s, scope, localVars, retTy)
		}
	}
	if b.Tail != nil {
		cg.inferExprTypeRef(b.Tail, scope, localVars)
	}
}

func (cg *constGenericChecker) checkIfExpr(s *IfExpr, scope map[string]TypeParam, vars map[string]*TypeRef, retTy *TypeRef) {
	cg.inferExprTypeRef(s.Cond, scope, vars)
	cg.checkBlock(s.Then, scope, vars, retTy)
	switch e := s.Else.(type) {
	case *Block:
		cg.checkBlock(e, scope, vars, retTy)
	case *IfExpr:
		cg.checkIfExpr(e, scope, vars, retTy)
	}
}

func (cg *constGenericChecker) inferExprTypeRef(e Expr, scope map[string]TypeParam, vars map[string]*TypeRef) *TypeRef {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *IdentExpr:
		return vars[x.Name]
	case *ParenExpr:
		return cg.inferExprTypeRef(x.Inner, scope, vars)
	case *CastExpr:
		cg.checkTypeRef(x.TypeRef, scope)
		cg.inferExprTypeRef(x.Value, scope, vars)
		return x.TypeRef
	case *CallExpr:
		argTys := make([]*TypeRef, len(x.Args))
		for i, a := range x.Args {
			argTys[i] = cg.inferExprTypeRef(a, scope, vars)
		}
		id, ok := x.Callee.(*IdentExpr)
		if !ok {
			return nil
		}
		decl, ok := cg.env.Decls[id.Name]
		if !ok || decl.FnDecl == nil || decl.ConstCount == 0 {
			return nil
		}
		fn := decl.FnDecl
		if len(x.Args) != len(fn.Params) {
			return nil
		}
		constBindings := make(map[string]int64)
		typeBindings := make(map[string]string)
		paramConsts := constParamScope(decl.Params)
		for i, p := range fn.Params {
			if argTys[i] != nil && p.TypeRef != nil {
				cg.unifyTypeRefs(x.Args[i].ExprPos(), fn.Name, p.TypeRef, argTys[i], paramConsts, scope, constBindings, typeBindings)
			}
		}
		return substituteTypeRef(fn.RetType, constBindings, typeBindings, x.Pos)
	case *IfExpr:
		cg.checkIfExpr(x, scope, vars, nil)
	case *BinaryExpr:
		cg.inferExprTypeRef(x.Left, scope, vars)
		cg.inferExprTypeRef(x.Right, scope, vars)
	case *UnaryExpr:
		cg.inferExprTypeRef(x.Operand, scope, vars)
	}
	return nil
}

func (cg *constGenericChecker) checkTypeRefCompat(pos ir.Pos, want, got *TypeRef, scope map[string]TypeParam) {
	if want == nil || got == nil || want.Kind != "generic" || got.Kind != "generic" {
		return
	}
	if want.Name != got.Name {
		return
	}
	decl, ok := cg.env.Decls[want.Name]
	if !ok || decl.ConstCount == 0 || len(want.Args) != len(got.Args) || len(want.Args) != decl.TotalCount {
		return
	}
	for i, tp := range decl.Params {
		if !tp.IsConst {
			continue
		}
		wv, wKnown, _, _ := cg.evalTypeArgConst(want.Args[i], scope)
		gv, gKnown, _, _ := cg.evalTypeArgConst(got.Args[i], scope)
		if wKnown && gKnown && wv != gv {
			cg.addDiag(pos, "KD2901",
				fmt.Sprintf("const generic mismatch on %s.%s: got %d, expected %d", want.Name, tp.Name, gv, wv),
				"Ensure both generic types share identical const dimensions.")
		}
	}
}

func (cg *constGenericChecker) unifyTypeRefs(
	pos ir.Pos,
	fnName string,
	pat *TypeRef,
	arg *TypeRef,
	patConsts map[string]TypeParam,
	callerScope map[string]TypeParam,
	constBindings map[string]int64,
	typeBindings map[string]string,
) {
	if pat == nil || arg == nil {
		return
	}
	if pat.Kind == "named" || pat.Kind == "prim" {
		if prev, exists := typeBindings[pat.Name]; exists && prev != arg.String() {
			return
		}
		typeBindings[pat.Name] = arg.String()
		return
	}
	if pat.Kind == "ref" || pat.Kind == "ptr" || pat.Kind == "slice" {
		if arg.Kind == pat.Kind {
			cg.unifyTypeRefs(pos, fnName, pat.Elem, arg.Elem, patConsts, callerScope, constBindings, typeBindings)
		}
		return
	}
	if pat.Kind != "generic" || arg.Kind != "generic" || pat.Name != arg.Name || len(pat.Args) != len(arg.Args) {
		return
	}
	decl := cg.env.Decls[pat.Name]
	for i := range pat.Args {
		pa := pat.Args[i]
		aa := arg.Args[i]
		isConstSlot := decl != nil && i < len(decl.Params) && decl.Params[i].IsConst
		if !isConstSlot {
			cg.unifyTypeRefs(pos, fnName, pa, aa, patConsts, callerScope, constBindings, typeBindings)
			continue
		}
		av, aKnown, _, _ := cg.evalTypeArgConst(aa, callerScope)
		if !aKnown {
			continue
		}
		if _, isParam := patConsts[pa.Name]; isParam {
			if prev, exists := constBindings[pa.Name]; exists {
				if prev != av {
					cg.addDiag(pos, "KD2901",
						fmt.Sprintf("call to %s mismatches const generic %s: got %d, expected %d", fnName, pa.Name, av, prev),
						"Align the const generic dimensions across all arguments.")
				}
			} else {
				constBindings[pa.Name] = av
			}
		} else if pv, pKnown, _, _ := cg.evalTypeArgConst(pa, nil); pKnown && pv != av {
			cg.addDiag(pos, "KD2901",
				fmt.Sprintf("call to %s mismatches const dimension: got %d, expected %d", fnName, av, pv),
				"Pass an argument matching the declared const dimension.")
		}
	}
}

func substituteTypeRef(tr *TypeRef, constBindings map[string]int64, typeBindings map[string]string, pos ir.Pos) *TypeRef {
	if tr == nil {
		return nil
	}
	cp := *tr
	cp.Pos = pos
	switch tr.Kind {
	case "const_int":
		return &cp
	case "named", "prim":
		if v, ok := constBindings[tr.Name]; ok {
			return &TypeRef{Pos: pos, Kind: "const_int", Name: strconv.FormatInt(v, 10), ConstVal: uint64(v)}
		}
		if tn, ok := typeBindings[tr.Name]; ok {
			return &TypeRef{Pos: pos, Kind: "named", Name: tn}
		}
		return &cp
	case "generic":
		cp.Args = make([]*TypeRef, len(tr.Args))
		for i, a := range tr.Args {
			cp.Args[i] = substituteTypeRef(a, constBindings, typeBindings, pos)
		}
		return &cp
	case "ref", "ptr", "slice", "opt", "err", "chan":
		cp.Elem = substituteTypeRef(tr.Elem, constBindings, typeBindings, pos)
		return &cp
	default:
		return &cp
	}
}

func tokenizeLinearConst(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch == ' ' || ch == '\t' {
			i++
			continue
		}
		if strings.ContainsRune("+-*/%()", rune(ch)) {
			out = append(out, string(ch))
			i++
			continue
		}
		j := i
		for j < len(s) && !strings.ContainsRune(" \t+-*/%()", rune(s[j])) {
			j++
		}
		out = append(out, s[i:j])
		i = j
	}
	return out
}

type linearConstParser struct {
	toks   []string
	pos    int
	consts map[string]int64
	scope  map[string]TypeParam
}

func (p *linearConstParser) parseAddSub() (int64, string, string) {
	l, c, m := p.parseMulDiv()
	if c != "" {
		return 0, c, m
	}
	for p.pos < len(p.toks) && (p.toks[p.pos] == "+" || p.toks[p.pos] == "-") {
		op := p.toks[p.pos]
		p.pos++
		r, rc, rm := p.parseMulDiv()
		if rc != "" {
			return 0, rc, rm
		}
		var ec, em string
		l, ec, em = evalCheckedIntOp(op, l, r)
		if ec != "" {
			return 0, ec, em
		}
	}
	return l, "", ""
}

func (p *linearConstParser) parseMulDiv() (int64, string, string) {
	l, c, m := p.parsePrimary()
	if c != "" {
		return 0, c, m
	}
	for p.pos < len(p.toks) && (p.toks[p.pos] == "*" || p.toks[p.pos] == "/" || p.toks[p.pos] == "%") {
		op := p.toks[p.pos]
		p.pos++
		r, rc, rm := p.parsePrimary()
		if rc != "" {
			return 0, rc, rm
		}
		var ec, em string
		l, ec, em = evalCheckedIntOp(op, l, r)
		if ec != "" {
			return 0, ec, em
		}
	}
	return l, "", ""
}

func (p *linearConstParser) parsePrimary() (int64, string, string) {
	if p.pos >= len(p.toks) {
		return 0, "KD2901", "unexpected end of const expression"
	}
	tok := p.toks[p.pos]
	if tok == "(" {
		p.pos++
		v, c, m := p.parseAddSub()
		if c != "" {
			return 0, c, m
		}
		if p.pos >= len(p.toks) || p.toks[p.pos] != ")" {
			return 0, "KD2901", "unclosed parenthesis in const expression"
		}
		p.pos++
		return v, "", ""
	}
	if tok == "-" {
		p.pos++
		v, c, m := p.parsePrimary()
		if c != "" {
			return 0, c, m
		}
		if v == math.MinInt64 {
			return 0, "KD2902", "const unary negation overflow"
		}
		return -v, "", ""
	}
	p.pos++
	if v, err := strconv.ParseInt(tok, 0, 64); err == nil {
		return v, "", ""
	}
	if v, ok := p.consts[tok]; ok {
		return v, "", ""
	}
	return 0, "KD2901", fmt.Sprintf("unknown symbol %q in const expression", tok)
}
