package frontend

import (
	"fmt"
	"strconv"

	"github.com/odvcencio/kuda/ir"
)

// ValidateVecType resolves and validates Vec<T, N>, reporting KD2410 on invalid
// element types, lane counts, or total widths > 64 bytes.
func ValidateVecType(elem ir.Type, lanes int64, okConst bool) (ir.Type, string, string) {
	if !okConst || lanes <= 0 || lanes > 64 {
		return ir.TyInvalid, "KD2410", fmt.Sprintf("Vec lane count must be one of 2, 4, 8, 16, 32, or 64 (got %d)", lanes)
	}
	n := uint32(lanes)
	if !ir.ValidVecElem(elem) {
		return ir.TyInvalid, "KD2410", fmt.Sprintf("unsupported Vec element type %s (supported: i8, u8, i16, u16, i32, u32, i64, u64, f32, f64)", elem.String())
	}
	if !ir.ValidVecLanes(n) {
		return ir.TyInvalid, "KD2410", fmt.Sprintf("unsupported Vec lane count %d (supported: 2, 4, 8, 16, 32, 64)", n)
	}
	if _, ok := ir.ValidVecShape(elem, n); !ok {
		return ir.TyInvalid, "KD2410", fmt.Sprintf("Vec<%s, %d> exceeds 64-byte portable SIMD width limit", elem.String(), n)
	}
	return ir.VectorOf(elem, n), "", ""
}

// ValidateMaskType resolves and validates Mask<N>, reporting KD2410 on invalid lane counts.
func ValidateMaskType(lanes int64, okConst bool) (ir.Type, string, string) {
	if !okConst || lanes <= 0 || lanes > 64 || !ir.ValidVecLanes(uint32(lanes)) {
		return ir.TyInvalid, "KD2410", fmt.Sprintf("unsupported Mask lane count %d (supported: 2, 4, 8, 16, 32, 64)", lanes)
	}
	return ir.MaskOf(uint32(lanes)), "", ""
}

func (c *checker) resolveVecTypeRef(tr *TypeRef) ir.Type {
	if len(tr.Args) != 2 {
		c.errf(tr.Pos, "KD2410", "", "Vec expects 2 type arguments Vec<T, N>, got %d", len(tr.Args))
		return ir.TyInvalid
	}
	elem := c.resolveType(tr.Args[0])
	if elem.Kind == ir.TypeInvalid {
		return ir.TyInvalid
	}
	lanes, ok := c.evalTypeRefConstInt(tr.Args[1])
	vty, code, msg := ValidateVecType(elem, lanes, ok)
	if code != "" {
		c.errf(tr.Pos, code, "", "%s", msg)
		return ir.TyInvalid
	}
	return vty
}

func (c *checker) resolveMaskTypeRef(tr *TypeRef) ir.Type {
	if len(tr.Args) != 1 {
		c.errf(tr.Pos, "KD2410", "", "Mask expects 1 lane-count argument Mask<N>, got %d", len(tr.Args))
		return ir.TyInvalid
	}
	lanes, ok := c.evalTypeRefConstInt(tr.Args[0])
	mty, code, msg := ValidateMaskType(lanes, ok)
	if code != "" {
		c.errf(tr.Pos, code, "", "%s", msg)
		return ir.TyInvalid
	}
	return mty
}

func (c *checker) evalTypeRefConstInt(tr *TypeRef) (int64, bool) {
	if tr == nil {
		return 0, false
	}
	if tr.Kind == "const_int" {
		return int64(tr.ConstVal), true
	}
	if tr.Kind == "named" {
		if v, err := strconv.ParseInt(tr.Name, 10, 64); err == nil {
			return v, true
		}
		if cv, ok := c.cf.Consts[tr.Name]; ok && cv != nil && cv.Type.IsInteger() {
			if cv.Type.IsSigned() {
				return cv.ValI64, true
			}
			return int64(cv.ValU64), true
		}
	}
	return 0, false
}

// isPortableSimdScope reports whether sc refers to the built-in `simd` / `std::simd` namespace.
func isPortableSimdScope(sc *ScopedIdentExpr) bool {
	return sc != nil && (sc.Scope == "simd" || sc.Scope == "std::simd")
}

// isPortableSimdOp reports whether name is one of the Wave 3C portable SIMD builtins.
func isPortableSimdOp(name string) bool {
	switch name {
	case "splat", "make", "load", "store", "store_masked",
		"add", "sub", "mul", "div",
		"eq", "ne", "lt", "le", "gt", "ge",
		"select", "any", "all", "count",
		"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
		"gather", "scatter", "shuffle",
		"sat_add", "sat_sub", "sat_mul",
		"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
		return true
	default:
		return false
	}
}

func (c *checker) checkSimdCall(ex *CallExpr, sc *ScopedIdentExpr, ctx *fnCheckCtx, expected ir.Type) ir.Type {
	name := sc.Name
	switch name {
	case "splat":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2411", "", "simd.%s expects 1 argument, got %d", name, len(ex.Args))
			return expected
		}
		if expected.IsVector() {
			at := c.checkExpr(ex.Args[0], ctx, *expected.Elem)
			c.checkAssignable(ex.Args[0].ExprPos(), *expected.Elem, at, "simd.splat lane")
			return expected
		}
		if expected.IsSIMD() && !expected.IsMask() {
			c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
			return expected
		}
		// Fallback to legacy vec4f splat when untyped/expected invalid.
		c.checkExpr(ex.Args[0], ctx, ir.TyF32)
		if expected.Kind != ir.TypeInvalid {
			return expected
		}
		return ir.TyVec4f

	case "make":
		if expected.IsVector() {
			if len(ex.Args) != int(expected.ArrayLen) {
				c.errf(ex.Pos, "KD2411", "", "simd.make for %s expects %d lane arguments, got %d", expected.String(), expected.ArrayLen, len(ex.Args))
			}
			for _, a := range ex.Args {
				at := c.checkExpr(a, ctx, *expected.Elem)
				c.checkAssignable(a.ExprPos(), *expected.Elem, at, "simd.make lane")
			}
			return expected
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return expected

	case "load":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2411", "", "simd.load expects 2 arguments (slice, offset), got %d", len(ex.Args))
			return expected
		}
		st := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		ot := c.checkExpr(ex.Args[1], ctx, ir.TyUsize)
		if ot.Kind != ir.TypeInvalid && !ot.IsInteger() {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.load offset must be integer, got %s", ot.String())
		}
		if expected.IsVector() {
			if (st.Kind == ir.TypeSlice || st.Kind == ir.TypeArray) && st.Elem != nil && !st.Elem.Equal(*expected.Elem) {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.load expected source element %s, got %s", expected.Elem.String(), st.Elem.String())
			}
			return expected
		}
		if expected.IsSIMD() {
			return expected
		}
		return ir.TyVec4f

	case "store":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2411", "", "simd.store expects 3 arguments (dst, offset, value), got %d", len(ex.Args))
			return ir.TyVoid
		}
		dt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		ot := c.checkExpr(ex.Args[1], ctx, ir.TyUsize)
		vt := c.checkExpr(ex.Args[2], ctx, ir.TyInvalid)
		if ot.Kind != ir.TypeInvalid && !ot.IsInteger() {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.store offset must be integer, got %s", ot.String())
		}
		if vt.IsVector() && (dt.Kind == ir.TypeSlice || dt.Kind == ir.TypeArray) {
			if dt.Kind == ir.TypeSlice && !dt.Mutable {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.store requires mutable slice destination")
			}
			if dt.Elem != nil && !dt.Elem.Equal(*vt.Elem) {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.store destination element %s does not match vector element %s", dt.Elem.String(), vt.Elem.String())
			}
		}
		return ir.TyVoid

	case "store_masked":
		if len(ex.Args) != 4 {
			c.errf(ex.Pos, "KD2411", "", "simd.store_masked expects 4 arguments (dst, offset, value, mask), got %d", len(ex.Args))
			return ir.TyVoid
		}
		dt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		ot := c.checkExpr(ex.Args[1], ctx, ir.TyUsize)
		vt := c.checkExpr(ex.Args[2], ctx, ir.TyInvalid)
		mt := c.checkExpr(ex.Args[3], ctx, ir.TyInvalid)
		if ot.Kind != ir.TypeInvalid && !ot.IsInteger() {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.store_masked offset must be integer, got %s", ot.String())
		}
		if vt.IsVector() {
			if dt.Kind == ir.TypeSlice && !dt.Mutable {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.store_masked requires mutable slice destination")
			}
			if (dt.Kind == ir.TypeSlice || dt.Kind == ir.TypeArray) && dt.Elem != nil && !dt.Elem.Equal(*vt.Elem) {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.store_masked destination element %s does not match vector element %s", dt.Elem.String(), vt.Elem.String())
			}
			if !mt.IsMask() || mt.ArrayLen != vt.ArrayLen {
				c.errf(ex.Args[3].ExprPos(), "KD2411", "", "simd.store_masked mask must be Mask<%d>, got %s", vt.ArrayLen, mt.String())
			}
		}
		return ir.TyVoid

	case "add", "sub", "mul", "div":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2411", "", "simd.%s expects 2 arguments, got %d", name, len(ex.Args))
			return expected
		}
		lt := c.checkExpr(ex.Args[0], ctx, expected)
		rt := c.checkExpr(ex.Args[1], ctx, lt)
		if lt.IsVector() && !rt.Equal(lt) {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.%s operand types do not match: %s vs %s", name, lt.String(), rt.String())
		}
		return lt

	case "sat_add", "sat_sub", "sat_mul":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2411", "", "simd.%s expects 2 arguments, got %d", name, len(ex.Args))
			return expected
		}
		lt := c.checkExpr(ex.Args[0], ctx, expected)
		rt := c.checkExpr(ex.Args[1], ctx, lt)
		if lt.IsVector() {
			if !lt.Elem.IsInteger() {
				c.errf(ex.Pos, "KD2413", "", "simd.%s requires integer vector, got %s", name, lt.String())
			}
			if !rt.Equal(lt) {
				c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.%s operand types do not match: %s vs %s", name, lt.String(), rt.String())
			}
			return lt
		}
		c.errf(ex.Pos, "KD2413", "", "simd.%s requires integer Vec<T, N>, got %s", name, lt.String())
		return lt

	case "eq", "ne", "lt", "le", "gt", "ge":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2411", "", "simd.%s expects 2 arguments, got %d", name, len(ex.Args))
			return ir.TyInvalid
		}
		lt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		rt := c.checkExpr(ex.Args[1], ctx, lt)
		if lt.IsVector() {
			if !rt.Equal(lt) {
				c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.%s operand types do not match: %s vs %s", name, lt.String(), rt.String())
			}
			return ir.MaskOf(lt.ArrayLen)
		}
		c.errf(ex.Pos, "KD2411", "", "simd.%s requires Vec<T, N> operands, got %s", name, lt.String())
		return ir.TyInvalid

	case "select":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2411", "", "simd.select expects 3 arguments (mask, a, b), got %d", len(ex.Args))
			return expected
		}
		mt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		at := c.checkExpr(ex.Args[1], ctx, expected)
		bt := c.checkExpr(ex.Args[2], ctx, at)
		if at.IsVector() {
			if !mt.IsMask() || mt.ArrayLen != at.ArrayLen {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.select mask must be Mask<%d>, got %s", at.ArrayLen, mt.String())
			}
			if !bt.Equal(at) {
				c.errf(ex.Args[2].ExprPos(), "KD2411", "", "simd.select branch types do not match: %s vs %s", at.String(), bt.String())
			}
			return at
		}
		return at

	case "any", "all":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2411", "", "simd.%s expects 1 Mask<N> argument, got %d", name, len(ex.Args))
			return ir.TyBool
		}
		mt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		if !mt.IsMask() {
			c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.%s requires Mask<N>, got %s", name, mt.String())
		}
		return ir.TyBool

	case "count":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2411", "", "simd.count expects 1 Mask<N> argument, got %d", len(ex.Args))
			return ir.TyU32
		}
		mt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		if !mt.IsMask() {
			c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.count requires Mask<N>, got %s", mt.String())
		}
		return ir.TyU32

	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2411", "", "simd.%s expects 1 Vec<T, N> argument, got %d", name, len(ex.Args))
			return ir.TyInvalid
		}
		vt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		if !vt.IsVector() {
			c.errf(ex.Args[0].ExprPos(), "KD2413", "", "simd.%s requires Vec<T, N>, got %s", name, vt.String())
			return ir.TyInvalid
		}
		return *vt.Elem

	case "gather":
		if len(ex.Args) != 4 {
			c.errf(ex.Pos, "KD2411", "", "simd.gather expects 4 arguments (xs, idx, mask, fill), got %d", len(ex.Args))
			return expected
		}
		xt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		it := c.checkExpr(ex.Args[1], ctx, ir.TyInvalid)
		mt := c.checkExpr(ex.Args[2], ctx, ir.TyInvalid)
		ft := c.checkExpr(ex.Args[3], ctx, expected)
		if !ft.IsVector() {
			c.errf(ex.Args[3].ExprPos(), "KD2411", "", "simd.gather fill must be Vec<T, N>, got %s", ft.String())
			return ft
		}
		if (xt.Kind != ir.TypeSlice && xt.Kind != ir.TypeArray) || xt.Elem == nil || !xt.Elem.Equal(*ft.Elem) {
			c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.gather source must be []%s or [M]%s, got %s", ft.Elem.String(), ft.Elem.String(), xt.String())
		}
		if it.Kind != ir.TypeArray || it.ArrayLen != ft.ArrayLen || it.Elem == nil || it.Elem.Kind != ir.TypeU32 {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.gather indices must be [%d]u32, got %s", ft.ArrayLen, it.String())
		}
		if !mt.IsMask() || mt.ArrayLen != ft.ArrayLen {
			c.errf(ex.Args[2].ExprPos(), "KD2411", "", "simd.gather mask must be Mask<%d>, got %s", ft.ArrayLen, mt.String())
		}
		return ft

	case "scatter":
		if len(ex.Args) != 4 {
			c.errf(ex.Pos, "KD2411", "", "simd.scatter expects 4 arguments (dst, idx, value, mask), got %d", len(ex.Args))
			return ir.TyVoid
		}
		dt := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		it := c.checkExpr(ex.Args[1], ctx, ir.TyInvalid)
		vt := c.checkExpr(ex.Args[2], ctx, ir.TyInvalid)
		mt := c.checkExpr(ex.Args[3], ctx, ir.TyInvalid)
		if !vt.IsVector() {
			c.errf(ex.Args[2].ExprPos(), "KD2411", "", "simd.scatter value must be Vec<T, N>, got %s", vt.String())
			return ir.TyVoid
		}
		if dt.Kind == ir.TypeSlice && !dt.Mutable {
			c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.scatter requires mutable slice destination")
		}
		if (dt.Kind != ir.TypeSlice && dt.Kind != ir.TypeArray) || dt.Elem == nil || !dt.Elem.Equal(*vt.Elem) {
			c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.scatter destination must be []mut %s or [M]%s, got %s", vt.Elem.String(), vt.Elem.String(), dt.String())
		}
		if it.Kind != ir.TypeArray || it.ArrayLen != vt.ArrayLen || it.Elem == nil || it.Elem.Kind != ir.TypeU32 {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.scatter indices must be [%d]u32, got %s", vt.ArrayLen, it.String())
		}
		if !mt.IsMask() || mt.ArrayLen != vt.ArrayLen {
			c.errf(ex.Args[3].ExprPos(), "KD2411", "", "simd.scatter mask must be Mask<%d>, got %s", vt.ArrayLen, mt.String())
		}
		return ir.TyVoid

	case "shuffle":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2411", "", "simd.shuffle expects 3 arguments (a, b, indices), got %d", len(ex.Args))
			return expected
		}
		at := c.checkExpr(ex.Args[0], ctx, expected)
		bt := c.checkExpr(ex.Args[1], ctx, at)
		if !at.IsVector() {
			c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.shuffle requires Vec<T, N>, got %s", at.String())
			return at
		}
		if !bt.Equal(at) {
			c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.shuffle operand types do not match: %s vs %s", at.String(), bt.String())
		}
		idxLit, ok := ex.Args[2].(*ArrayLitExpr)
		if !ok {
			c.errf(ex.Args[2].ExprPos(), "KD2412", "", "simd.shuffle indices must be a compile-time array literal [%d]u8", at.ArrayLen)
			c.checkExpr(ex.Args[2], ctx, ir.ArrayOf(ir.TyU8, at.ArrayLen))
			return at
		}
		if len(idxLit.Elems) != int(at.ArrayLen) {
			c.errf(ex.Args[2].ExprPos(), "KD2412", "", "simd.shuffle expects %d indices, got %d", at.ArrayLen, len(idxLit.Elems))
		}
		maxIdx := uint64(2 * at.ArrayLen)
		for _, elem := range idxLit.Elems {
			il, isInt := elem.(*IntLitExpr)
			if !isInt {
				c.errf(elem.ExprPos(), "KD2412", "", "simd.shuffle index must be a compile-time integer constant")
				continue
			}
			if il.Val >= maxIdx {
				c.errf(elem.ExprPos(), "KD2412", "", "simd.shuffle index %d out of range [0, %d)", il.Val, maxIdx)
			}
		}
		c.checkExpr(ex.Args[2], ctx, ir.ArrayOf(ir.TyU8, at.ArrayLen))
		return at

	case "from_vec4f":
		if len(ex.Args) == 1 {
			c.checkExpr(ex.Args[0], ctx, ir.TyVec4f)
		}
		return ir.VectorOf(ir.TyF32, 4)
	case "to_vec4f":
		if len(ex.Args) == 1 {
			vt := c.checkExpr(ex.Args[0], ctx, ir.VectorOf(ir.TyF32, 4))
			if !vt.Equal(ir.VectorOf(ir.TyF32, 4)) {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.to_vec4f expects Vec<f32, 4>, got %s", vt.String())
			}
		}
		return ir.TyVec4f
	case "from_vec4i":
		if len(ex.Args) == 1 {
			c.checkExpr(ex.Args[0], ctx, ir.TyVec4i)
		}
		return ir.VectorOf(ir.TyI32, 4)
	case "to_vec4i":
		if len(ex.Args) == 1 {
			vt := c.checkExpr(ex.Args[0], ctx, ir.VectorOf(ir.TyI32, 4))
			if !vt.Equal(ir.VectorOf(ir.TyI32, 4)) {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.to_vec4i expects Vec<i32, 4>, got %s", vt.String())
			}
		}
		return ir.TyVec4i
	case "from_vec16u8":
		if len(ex.Args) == 1 {
			c.checkExpr(ex.Args[0], ctx, ir.TyVec16u8)
		}
		return ir.VectorOf(ir.TyU8, 16)
	case "to_vec16u8":
		if len(ex.Args) == 1 {
			vt := c.checkExpr(ex.Args[0], ctx, ir.VectorOf(ir.TyU8, 16))
			if !vt.Equal(ir.VectorOf(ir.TyU8, 16)) {
				c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.to_vec16u8 expects Vec<u8, 16>, got %s", vt.String())
			}
		}
		return ir.TyVec16u8
	}
	return ir.TyInvalid
}

// extractShuffleIndices pulls the constant [N]u8 lane indices out of a shuffle call's 3rd arg.
func extractShuffleIndices(arg Expr) []uint8 {
	lit, ok := arg.(*ArrayLitExpr)
	if !ok {
		return nil
	}
	out := make([]uint8, len(lit.Elems))
	for i, e := range lit.Elems {
		if il, ok := e.(*IntLitExpr); ok {
			out[i] = uint8(il.Val)
		}
	}
	return out
}
