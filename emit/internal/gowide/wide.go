// Package gowide emits pure-Go 128-bit integer structs and arithmetic helpers
// shared by emit/gopkg and emit/portable. Zero allocations, zero recursion,
// exact parity with internal ir.Uint128 semantics.
package gowide

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// TypeNeedsWideInt reports whether t contains i128 or u128.
func TypeNeedsWideInt(t ir.Type) bool {
	if t.Is128Bit() {
		return true
	}
	if t.Elem != nil && TypeNeedsWideInt(*t.Elem) {
		return true
	}
	if t.ErrType != nil && TypeNeedsWideInt(*t.ErrType) {
		return true
	}
	return false
}

// ModuleNeedsWideInt reports whether mod uses i128, u128, or MulHigh anywhere.
func ModuleNeedsWideInt(mod *ir.Module) bool {
	if mod == nil {
		return false
	}
	for _, s := range mod.Structs {
		for _, f := range s.Fields {
			if TypeNeedsWideInt(f.Type) {
				return true
			}
		}
	}
	for _, c := range mod.Consts {
		if TypeNeedsWideInt(c.Type) {
			return true
		}
	}
	for _, g := range mod.Globals {
		if TypeNeedsWideInt(g.Type) {
			return true
		}
	}
	for _, ex := range mod.Externs {
		if TypeNeedsWideInt(ex.Ret) {
			return true
		}
		for _, p := range ex.Params {
			if TypeNeedsWideInt(p.Type) {
				return true
			}
		}
	}
	var scanE func(ir.Expr) bool
	var scanS func([]ir.Stmt) bool
	scanE = func(e ir.Expr) bool {
		if e == nil {
			return false
		}
		if TypeNeedsWideInt(e.Type()) {
			return true
		}
		switch x := e.(type) {
		case *ir.ConstInt128, *ir.MulHigh:
			return true
		case *ir.Unary:
			return scanE(x.Operand)
		case *ir.Binary:
			return scanE(x.Left) || scanE(x.Right)
		case *ir.Cast:
			return scanE(x.Src)
		case *ir.FieldGet:
			return scanE(x.Base)
		case *ir.IndexGet:
			return scanE(x.Base) || scanE(x.Index)
		case *ir.StructLit:
			for _, f := range x.Fields {
				if scanE(f.Val) {
					return true
				}
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				if scanE(el) {
					return true
				}
			}
		case *ir.MakeEnum:
			for _, p := range x.Payload {
				if scanE(p) {
					return true
				}
			}
		case *ir.TagOf:
			return scanE(x.Val)
		case *ir.MemLoad:
			return scanE(x.Addr)
		case *ir.MemEq:
			return scanE(x.A) || scanE(x.B) || scanE(x.Len)
		case *ir.SliceMake:
			return scanE(x.Ptr) || scanE(x.Len)
		case *ir.SlicePtr:
			return scanE(x.Slice)
		case *ir.SliceLen:
			return scanE(x.Slice)
		case *ir.SliceSub:
			return scanE(x.Slice) || scanE(x.Start) || scanE(x.End)
		case *ir.SimdOp:
			for _, a := range x.Args {
				if scanE(a) {
					return true
				}
			}
		case *ir.MathUnary:
			return scanE(x.Arg)
		case *ir.MathBinary:
			return scanE(x.A) || scanE(x.B)
		case *ir.Call:
			for _, a := range x.Args {
				if scanE(a) {
					return true
				}
			}
		case *ir.ChanMake:
			return scanE(x.Cap)
		case *ir.RecvExpr:
			return scanE(x.Channel)
		case *ir.TryExpr:
			return scanE(x.Operand)
		}
		return false
	}
	scanS = func(stmts []ir.Stmt) bool {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				if scanE(s.Val) {
					return true
				}
			case *ir.GlobalSet:
				if scanE(s.Val) {
					return true
				}
			case *ir.FieldSet:
				if scanE(s.Base) || scanE(s.Val) {
					return true
				}
			case *ir.IndexSet:
				if scanE(s.Base) || scanE(s.Index) || scanE(s.Val) {
					return true
				}
			case *ir.MemStore:
				if scanE(s.Addr) || scanE(s.Val) {
					return true
				}
			case *ir.MemCopy:
				if scanE(s.Dst) || scanE(s.Src) || scanE(s.Len) {
					return true
				}
			case *ir.MemZero:
				if scanE(s.Dst) || scanE(s.Len) {
					return true
				}
			case *ir.If:
				if scanE(s.Cond) || scanS(s.Then) || scanS(s.Else) {
					return true
				}
			case *ir.While:
				if scanE(s.Cond) || scanS(s.Body) {
					return true
				}
			case *ir.ForRange:
				if scanE(s.Start) || scanE(s.End) || scanS(s.Body) {
					return true
				}
			case *ir.Switch:
				if scanE(s.Scrutinee) || scanS(s.Default) {
					return true
				}
				for _, c := range s.Cases {
					if scanS(c.Body) {
						return true
					}
				}
			case *ir.Return:
				if scanE(s.Val) {
					return true
				}
			case *ir.Fail:
				if scanE(s.Val) {
					return true
				}
			case *ir.Defer:
				if scanS(s.Body) {
					return true
				}
			case *ir.ArenaBlock:
				if scanE(s.Capacity) || scanS(s.Body) {
					return true
				}
			case *ir.RforkBlock:
				if scanE(s.Flags) || scanS(s.Body) {
					return true
				}
			case *ir.ParBlock:
				for _, br := range s.Branches {
					if scanS(br) {
						return true
					}
				}
			case *ir.AltBlock:
				for _, a := range s.Arms {
					if scanE(a.Channel) || scanE(a.SendVal) || scanS(a.Body) {
						return true
					}
				}
			case *ir.SendStmt:
				if scanE(s.Channel) || scanE(s.Val) {
					return true
				}
			case *ir.Eval:
				if scanE(s.Expr) {
					return true
				}
			}
		}
		return false
	}
	for _, fn := range mod.Funcs {
		if TypeNeedsWideInt(fn.Ret) {
			return true
		}
		for _, p := range fn.Params {
			if TypeNeedsWideInt(p.Type) {
				return true
			}
		}
		for _, l := range fn.Locals {
			if TypeNeedsWideInt(l.Type) {
				return true
			}
		}
		if scanS(fn.Body) {
			return true
		}
	}
	return false
}

// EmitUnary renders a unary operator on a 128-bit integer value.
func EmitUnary(op string, ty ir.Type, expr string) string {
	switch op {
	case "-":
		if ty.Kind == ir.TypeI128 {
			return fmt.Sprintf("kdI128(kdU128Neg(kdU128(%s)))", expr)
		}
		return fmt.Sprintf("kdU128Neg(%s)", expr)
	case "~":
		if ty.Kind == ir.TypeI128 {
			return fmt.Sprintf("kdI128(kdU128Not(kdU128(%s)))", expr)
		}
		return fmt.Sprintf("kdU128Not(%s)", expr)
	}
	return expr
}

// EmitMulHigh renders a MulHigh expression for 64-bit or 128-bit integers.
func EmitMulHigh(ty ir.Type, l, r string) string {
	if ty.Is128Bit() {
		if ty.IsSigned() {
			return fmt.Sprintf("kdI128MulHi(%s, %s)", l, r)
		}
		return fmt.Sprintf("kdU128MulHi(%s, %s)", l, r)
	}
	if ty.IsSigned() {
		return fmt.Sprintf("%s(kdI64MulHi(int64(%s), int64(%s)))", ty.String(), l, r)
	}
	return fmt.Sprintf("%s(kdU64MulHi(uint64(%s), uint64(%s)))", ty.String(), l, r)
}

// EmitBinary renders a binary operator involving 128-bit integers.
func EmitBinary(op string, ty, lt, rt ir.Type, l, r string) string {
	toU := func(t ir.Type, expr string) string {
		if t.Kind == ir.TypeU128 {
			return expr
		}
		if t.Kind == ir.TypeI128 {
			return fmt.Sprintf("kdU128(%s)", expr)
		}
		if t.IsSigned() {
			return fmt.Sprintf("kdU128(kdI128FromI64(int64(%s)))", expr)
		}
		return fmt.Sprintf("kdU128{Lo: uint64(%s)}", expr)
	}
	toI := func(t ir.Type, expr string) string {
		if t.Kind == ir.TypeI128 {
			return expr
		}
		if t.Kind == ir.TypeU128 {
			return fmt.Sprintf("kdI128(%s)", expr)
		}
		if t.IsSigned() {
			return fmt.Sprintf("kdI128FromI64(int64(%s))", expr)
		}
		return fmt.Sprintf("kdI128{Lo: uint64(%s)}", expr)
	}
	wrap := func(uExpr string) string {
		if ty.Kind == ir.TypeI128 {
			return fmt.Sprintf("kdI128(%s)", uExpr)
		}
		return uExpr
	}
	lu, ru := toU(lt, l), toU(rt, r)
	cmpSigned := lt.IsSigned() || rt.IsSigned()
	if lt.IsUnsigned() || rt.IsUnsigned() {
		cmpSigned = false
	}
	switch op {
	case "+":
		return wrap(fmt.Sprintf("kdU128Add(%s, %s)", lu, ru))
	case "-":
		return wrap(fmt.Sprintf("kdU128Sub(%s, %s)", lu, ru))
	case "*":
		return wrap(fmt.Sprintf("kdU128Mul(%s, %s)", lu, ru))
	case "/":
		if ty.IsSigned() {
			return fmt.Sprintf("kdI128Div(%s, %s)", toI(lt, l), toI(rt, r))
		}
		return fmt.Sprintf("kdU128Div(%s, %s)", lu, ru)
	case "%":
		if ty.IsSigned() {
			return fmt.Sprintf("kdI128Rem(%s, %s)", toI(lt, l), toI(rt, r))
		}
		return fmt.Sprintf("kdU128Rem(%s, %s)", lu, ru)
	case "&":
		return wrap(fmt.Sprintf("kdU128And(%s, %s)", lu, ru))
	case "|":
		return wrap(fmt.Sprintf("kdU128Or(%s, %s)", lu, ru))
	case "^":
		return wrap(fmt.Sprintf("kdU128Xor(%s, %s)", lu, ru))
	case "<<":
		return wrap(fmt.Sprintf("kdU128Shl(%s, uint((%s).Lo))", lu, ru))
	case ">>":
		if ty.IsSigned() {
			return fmt.Sprintf("kdI128Shr(%s, uint((%s).Lo))", toI(lt, l), ru)
		}
		return fmt.Sprintf("kdU128Shr(%s, uint((%s).Lo))", lu, ru)
	case "==":
		return fmt.Sprintf("((%s) == (%s))", lu, ru)
	case "!=":
		return fmt.Sprintf("((%s) != (%s))", lu, ru)
	case "<", "<=", ">", ">=":
		if cmpSigned {
			return fmt.Sprintf("(kdI128Cmp(%s, %s) %s 0)", toI(lt, l), toI(rt, r), op)
		}
		return fmt.Sprintf("(kdU128Cmp(%s, %s) %s 0)", lu, ru, op)
	}
	return fmt.Sprintf("(%s %s %s)", l, op, r)
}

// EmitCast renders a cast where src or dst is 128-bit.
func EmitCast(src, dst ir.Type, expr string) string {
	if src.Is128Bit() && dst.Is128Bit() {
		if src.Kind == dst.Kind {
			return expr
		}
		if dst.Kind == ir.TypeI128 {
			return fmt.Sprintf("kdI128(%s)", expr)
		}
		return fmt.Sprintf("kdU128(%s)", expr)
	}
	if dst.Is128Bit() {
		if src.IsFloat() {
			if dst.Kind == ir.TypeI128 {
				return fmt.Sprintf("kdF64ToI128(float64(%s))", expr)
			}
			return fmt.Sprintf("kdF64ToU128(float64(%s))", expr)
		}
		if src.IsSigned() {
			iExpr := fmt.Sprintf("kdI128FromI64(int64(%s))", expr)
			if dst.Kind == ir.TypeU128 {
				return fmt.Sprintf("kdU128(%s)", iExpr)
			}
			return iExpr
		}
		uExpr := fmt.Sprintf("kdU128{Lo: uint64(%s)}", expr)
		if dst.Kind == ir.TypeI128 {
			return fmt.Sprintf("kdI128(%s)", uExpr)
		}
		return uExpr
	}
	if dst.IsFloat() {
		if src.Kind == ir.TypeI128 {
			if dst.Kind == ir.TypeF32 {
				return fmt.Sprintf("kdI128ToF32(%s)", expr)
			}
			return fmt.Sprintf("kdI128ToF64(%s)", expr)
		}
		if dst.Kind == ir.TypeF32 {
			return fmt.Sprintf("kdU128ToF32(%s)", expr)
		}
		return fmt.Sprintf("kdU128ToF64(%s)", expr)
	}
	if dst.Kind == ir.TypeBool {
		return fmt.Sprintf("((%s).Lo != 0 || (%s).Hi != 0)", expr, expr)
	}
	lo := fmt.Sprintf("(%s).Lo", expr)
	switch dst.EffectiveKind() {
	case ir.TypeU8:
		return fmt.Sprintf("uint8(%s)", lo)
	case ir.TypeI8:
		return fmt.Sprintf("int8(%s)", lo)
	case ir.TypeU16:
		return fmt.Sprintf("uint16(%s)", lo)
	case ir.TypeI16:
		return fmt.Sprintf("int16(%s)", lo)
	case ir.TypeU32:
		return fmt.Sprintf("uint32(%s)", lo)
	case ir.TypeI32:
		return fmt.Sprintf("int32(%s)", lo)
	case ir.TypeU64:
		return fmt.Sprintf("uint64(%s)", lo)
	case ir.TypeI64:
		return fmt.Sprintf("int64(%s)", lo)
	case ir.TypeUsize:
		return fmt.Sprintf("uintptr(%s)", lo)
	case ir.TypeIsize:
		return fmt.Sprintf("int(%s)", lo)
	default:
		return lo
	}
}

// RuntimeSource defines kdU128, kdI128, and all pure-Go limb helpers.
// Requires imports "math" and "math/bits".
const RuntimeSource = `
type kdU128 struct { Lo, Hi uint64 }
type kdI128 struct { Lo, Hi uint64 }

func kdI128FromI64(v int64) kdI128 {
	hi := uint64(0)
	if v < 0 {
		hi = ^uint64(0)
	}
	return kdI128{Lo: uint64(v), Hi: hi}
}
func kdU128Add(a, b kdU128) kdU128 {
	lo, c := bits.Add64(a.Lo, b.Lo, 0)
	hi, _ := bits.Add64(a.Hi, b.Hi, c)
	return kdU128{Lo: lo, Hi: hi}
}
func kdU128Sub(a, b kdU128) kdU128 {
	lo, br := bits.Sub64(a.Lo, b.Lo, 0)
	hi, _ := bits.Sub64(a.Hi, b.Hi, br)
	return kdU128{Lo: lo, Hi: hi}
}
func kdU128Neg(a kdU128) kdU128 { return kdU128Sub(kdU128{}, a) }
func kdU128Not(a kdU128) kdU128 { return kdU128{Lo: ^a.Lo, Hi: ^a.Hi} }
func kdU128And(a, b kdU128) kdU128 { return kdU128{Lo: a.Lo & b.Lo, Hi: a.Hi & b.Hi} }
func kdU128Or(a, b kdU128) kdU128  { return kdU128{Lo: a.Lo | b.Lo, Hi: a.Hi | b.Hi} }
func kdU128Xor(a, b kdU128) kdU128 { return kdU128{Lo: a.Lo ^ b.Lo, Hi: a.Hi ^ b.Hi} }
func kdU128Cmp(a, b kdU128) int {
	if a.Hi < b.Hi { return -1 }
	if a.Hi > b.Hi { return 1 }
	if a.Lo < b.Lo { return -1 }
	if a.Lo > b.Lo { return 1 }
	return 0
}
func kdI128Cmp(a, b kdI128) int {
	an, bn := (a.Hi>>63) != 0, (b.Hi>>63) != 0
	if an != bn {
		if an { return -1 }
		return 1
	}
	return kdU128Cmp(kdU128(a), kdU128(b))
}
func kdU64MulHi(a, b uint64) uint64 { hi, _ := bits.Mul64(a, b); return hi }
func kdI64MulHi(a, b int64) int64 {
	ua, ub := uint64(a), uint64(b)
	hi, _ := bits.Mul64(ua, ub)
	if a < 0 { hi -= ub }
	if b < 0 { hi -= ua }
	return int64(hi)
}
func kdU128Mul(a, b kdU128) kdU128 {
	hi, lo := bits.Mul64(a.Lo, b.Lo)
	hi += a.Lo*b.Hi + a.Hi*b.Lo
	return kdU128{Lo: lo, Hi: hi}
}
func kdU128MulHi(a, b kdU128) kdU128 {
	p0h, _ := bits.Mul64(a.Lo, b.Lo)
	p1h, p1l := bits.Mul64(a.Lo, b.Hi)
	p2h, p2l := bits.Mul64(a.Hi, b.Lo)
	p3h, p3l := bits.Mul64(a.Hi, b.Hi)
	s1, c1 := bits.Add64(p0h, p1l, 0)
	_, c2 := bits.Add64(s1, p2l, 0)
	carry1 := c1 + c2
	s2, c3 := bits.Add64(p1h, p2h, 0)
	s2, c4 := bits.Add64(s2, p3l, 0)
	lo, c5 := bits.Add64(s2, carry1, 0)
	return kdU128{Lo: lo, Hi: p3h + c3 + c4 + c5}
}
func kdI128MulHi(a, b kdI128) kdI128 {
	ua, ub := kdU128(a), kdU128(b)
	hi := kdU128MulHi(ua, ub)
	if (ua.Hi >> 63) != 0 { hi = kdU128Sub(hi, ub) }
	if (ub.Hi >> 63) != 0 { hi = kdU128Sub(hi, ua) }
	return kdI128(hi)
}
func kdU128Shl(a kdU128, n uint) kdU128 {
	n &= 127
	if n == 0 { return a }
	if n >= 64 { return kdU128{Hi: a.Lo << (n - 64)} }
	return kdU128{Lo: a.Lo << n, Hi: (a.Hi << n) | (a.Lo >> (64 - n))}
}
func kdU128Shr(a kdU128, n uint) kdU128 {
	n &= 127
	if n == 0 { return a }
	if n >= 64 { return kdU128{Lo: a.Hi >> (n - 64)} }
	return kdU128{Lo: (a.Lo >> n) | (a.Hi << (64 - n)), Hi: a.Hi >> n}
}
func kdI128Shr(a kdI128, n uint) kdI128 {
	n &= 127
	if n == 0 { return a }
	sign := uint64(int64(a.Hi) >> 63)
	if n >= 64 { return kdI128{Lo: uint64(int64(a.Hi) >> (n - 64)), Hi: sign} }
	return kdI128{Lo: (a.Lo >> n) | (a.Hi << (64 - n)), Hi: uint64(int64(a.Hi) >> n)}
}
func kdU128DivMod(n, d kdU128) (kdU128, kdU128) {
	if d.Lo == 0 && d.Hi == 0 { panic("kuda: division by zero") }
	var q, r kdU128
	for i := 127; i >= 0; i-- {
		carry := r.Lo >> 63
		r.Lo <<= 1
		r.Hi = (r.Hi << 1) | carry
		var bit uint64
		if i >= 64 {
			bit = (n.Hi >> uint(i-64)) & 1
		} else {
			bit = (n.Lo >> uint(i)) & 1
		}
		r.Lo |= bit
		if kdU128Cmp(r, d) >= 0 {
			r = kdU128Sub(r, d)
			if i >= 64 { q.Hi |= uint64(1) << uint(i-64) } else { q.Lo |= uint64(1) << uint(i) }
		}
	}
	return q, r
}
func kdU128Div(a, b kdU128) kdU128 { q, _ := kdU128DivMod(a, b); return q }
func kdU128Rem(a, b kdU128) kdU128 { _, r := kdU128DivMod(a, b); return r }
func kdI128Div(a, b kdI128) kdI128 {
	if b.Lo == 0 && b.Hi == 0 { panic("kuda: division by zero") }
	if a.Lo == 0 && a.Hi == 1<<63 && b.Lo == ^uint64(0) && b.Hi == ^uint64(0) { panic("kuda: signed overflow") }
	an, bn := (a.Hi>>63) != 0, (b.Hi>>63) != 0
	ua, ub := kdU128(a), kdU128(b)
	if an { ua = kdU128Neg(ua) }
	if bn { ub = kdU128Neg(ub) }
	q, _ := kdU128DivMod(ua, ub)
	if an != bn { q = kdU128Neg(q) }
	return kdI128(q)
}
func kdI128Rem(a, b kdI128) kdI128 {
	if b.Lo == 0 && b.Hi == 0 { panic("kuda: division by zero") }
	if a.Lo == 0 && a.Hi == 1<<63 && b.Lo == ^uint64(0) && b.Hi == ^uint64(0) { return kdI128{} }
	an, bn := (a.Hi>>63) != 0, (b.Hi>>63) != 0
	ua, ub := kdU128(a), kdU128(b)
	if an { ua = kdU128Neg(ua) }
	if bn { ub = kdU128Neg(ub) }
	_, r := kdU128DivMod(ua, ub)
	if an { r = kdU128Neg(r) }
	return kdI128(r)
}
func kdU128ToF64(u kdU128) float64 {
	if u.Hi == 0 { return float64(u.Lo) }
	n := 64 + bits.Len64(u.Hi)
	shift := uint(n - 53)
	m := kdU128Shr(u, shift).Lo
	one := kdU128{Lo: 1}
	half := kdU128Shl(one, shift-1)
	mask := kdU128Sub(kdU128Shl(one, shift), one)
	rem := kdU128And(u, mask)
	cmp := kdU128Cmp(rem, half)
	if cmp > 0 || (cmp == 0 && (m&1) != 0) {
		m++
		if m == 1<<53 { m >>= 1; shift++ }
	}
	return math.Ldexp(float64(m), int(shift))
}
func kdU128ToF32(u kdU128) float32 {
	if u.Hi == 0 { return float32(u.Lo) }
	n := 64 + bits.Len64(u.Hi)
	shift := uint(n - 24)
	m := kdU128Shr(u, shift).Lo
	one := kdU128{Lo: 1}
	half := kdU128Shl(one, shift-1)
	mask := kdU128Sub(kdU128Shl(one, shift), one)
	rem := kdU128And(u, mask)
	cmp := kdU128Cmp(rem, half)
	if cmp > 0 || (cmp == 0 && (m&1) != 0) {
		m++
		if m == 1<<24 { m >>= 1; shift++ }
	}
	return float32(math.Ldexp(float64(m), int(shift)))
}
func kdI128ToF64(x kdI128) float64 {
	if (x.Hi >> 63) != 0 { return -kdU128ToF64(kdU128Neg(kdU128(x))) }
	return kdU128ToF64(kdU128(x))
}
func kdI128ToF32(x kdI128) float32 {
	if (x.Hi >> 63) != 0 { return -kdU128ToF32(kdU128Neg(kdU128(x))) }
	return kdU128ToF32(kdU128(x))
}
func kdF64ToU128(f float64) kdU128 {
	if math.IsNaN(f) || math.IsInf(f, 0) { panic("kuda: float to u128 overflow") }
	t := math.Trunc(f)
	if t < 0 { panic("kuda: float to u128 negative") }
	if t == 0 { return kdU128{} }
	frac, exp := math.Frexp(t)
	if exp > 128 { panic("kuda: float to u128 overflow") }
	mant := uint64(math.Ldexp(frac, 53))
	shift := exp - 53
	if shift >= 0 { return kdU128Shl(kdU128{Lo: mant}, uint(shift)) }
	return kdU128{Lo: mant >> uint(-shift)}
}
func kdF64ToI128(f float64) kdI128 {
	if math.IsNaN(f) || math.IsInf(f, 0) { panic("kuda: float to i128 overflow") }
	t := math.Trunc(f)
	if t == 0 { return kdI128{} }
	neg := t < 0
	if neg { t = -t }
	u := kdF64ToU128(t)
	if neg {
		if kdU128Cmp(u, kdU128{Hi: 1 << 63}) > 0 { panic("kuda: float to i128 overflow") }
		return kdI128(kdU128Neg(u))
	}
	if kdU128Cmp(u, kdU128{Lo: ^uint64(0), Hi: (^uint64(0)) >> 1}) > 0 { panic("kuda: float to i128 overflow") }
	return kdI128(u)
}
`
