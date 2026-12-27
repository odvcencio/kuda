package gopkg

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func goPkgVecType(t ir.Type) string {
	if t.IsMask() {
		return fmt.Sprintf("[%d]uint8", t.ArrayLen)
	}
	if t.IsVector() {
		return fmt.Sprintf("[%d]%s", t.ArrayLen, goPkgVecElemType(*t.Elem))
	}
	return ""
}

func goPkgVecElemType(elem ir.Type) string {
	switch elem.Kind {
	case ir.TypeI8:
		return "int8"
	case ir.TypeU8:
		return "uint8"
	case ir.TypeI16:
		return "int16"
	case ir.TypeU16:
		return "uint16"
	case ir.TypeI32:
		return "int32"
	case ir.TypeU32:
		return "uint32"
	case ir.TypeI64:
		return "int64"
	case ir.TypeU64:
		return "uint64"
	case ir.TypeF32:
		return "float32"
	case ir.TypeF64:
		return "float64"
	default:
		return "any"
	}
}

func isPortableGoPkgSimd(ex *ir.SimdOp) bool {
	if ex.Ty.IsVector() || ex.Ty.IsMask() {
		return true
	}
	for _, a := range ex.Args {
		if a.Type().IsVector() || a.Type().IsMask() {
			return true
		}
	}
	switch ex.Op {
	case "eq", "ne", "lt", "le", "gt", "ge", "select", "any", "all", "count",
		"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
		"gather", "scatter", "shuffle", "sat_add", "sat_sub", "sat_mul",
		"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
		return true
	}
	return false
}

func goPkgSatBounds(elem ir.Type) (lo, hi, wide string) {
	switch elem.Kind {
	case ir.TypeI8:
		return "-128", "127", "int64"
	case ir.TypeU8:
		return "0", "255", "int64"
	case ir.TypeI16:
		return "-32768", "32767", "int64"
	case ir.TypeU16:
		return "0", "65535", "int64"
	case ir.TypeI32:
		return "-2147483648", "2147483647", "int64"
	case ir.TypeU32:
		return "0", "4294967295", "int64"
	case ir.TypeI64:
		return "-9223372036854775808", "9223372036854775807", "int64"
	case ir.TypeU64:
		return "0", "18446744073709551615", "uint64"
	default:
		return "0", "0", "int64"
	}
}

func renderGoPortableSimdOp(ex *ir.SimdOp, sc *goFuncScope) string {
	goRet := goTypeString(ex.Ty, sc.ctx)
	args := make([]string, len(ex.Args))
	for i, a := range ex.Args {
		args[i] = renderGoExpr(a, sc)
	}
	switch ex.Op {
	case "splat":
		eg := goPkgVecElemType(*ex.Ty.Elem)
		n := int(ex.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { var r %s; v := %s(%s); for i := 0; i < %d; i++ { r[i] = v }; return r }()",
			goRet, goRet, eg, args[0], n)
	case "make":
		eg := goPkgVecElemType(*ex.Ty.Elem)
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = fmt.Sprintf("%s(%s)", eg, a)
		}
		return fmt.Sprintf("%s{%s}", goRet, strings.Join(parts, ", "))
	case "load":
		n := int(ex.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { xs := %s; o := int(%s); if o < 0 || o+%d > len(xs) { panic(\"KD8001: simd.load out of bounds\") }; var r %s; for i := 0; i < %d; i++ { r[i] = xs[o+i] }; return r }()",
			goRet, args[0], args[1], n, goRet, n)
	case "store":
		n := int(ex.Args[2].Type().ArrayLen)
		return fmt.Sprintf("func() { d := %s; o := int(%s); v := %s; if o < 0 || o+%d > len(d) { panic(\"KD8001: simd.store out of bounds\") }; for i := 0; i < %d; i++ { d[o+i] = v[i] } }()",
			args[0], args[1], args[2], n, n)
	case "add", "sub", "mul", "div":
		n := int(ex.Ty.ArrayLen)
		elem := *ex.Ty.Elem
		eg := goPkgVecElemType(elem)
		op := map[string]string{"add": "+", "sub": "-", "mul": "*", "div": "/"}[ex.Op]
		body := fmt.Sprintf("r[i] = %s(a[i] %s b[i])", eg, op)
		if ex.Op == "div" && elem.IsInteger() {
			body = fmt.Sprintf("if b[i] == 0 { panic(\"division by zero\") }; r[i] = %s(a[i] / b[i])", eg)
		}
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { %s }; return r }()",
			goRet, args[0], args[1], goRet, n, body)
	case "sat_add", "sat_sub", "sat_mul":
		n := int(ex.Ty.ArrayLen)
		elem := *ex.Ty.Elem
		eg := goPkgVecElemType(elem)
		lo, hi, wide := goPkgSatBounds(elem)
		if elem.Kind == ir.TypeI64 {
			switch ex.Op {
			case "sat_add":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if b[i] > 0 && a[i] > %s-b[i] { r[i] = %s } else if b[i] < 0 && a[i] < %s-b[i] { r[i] = %s } else { r[i] = a[i] + b[i] } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi, hi, lo, lo)
			case "sat_sub":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if b[i] < 0 && a[i] > %s+b[i] { r[i] = %s } else if b[i] > 0 && a[i] < %s+b[i] { r[i] = %s } else { r[i] = a[i] - b[i] } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi, hi, lo, lo)
			case "sat_mul":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { x := a[i]*b[i]; if a[i] != 0 && x/a[i] != b[i] { if (a[i]<0) != (b[i]<0) { r[i] = %s } else { r[i] = %s } } else { r[i] = x } }; return r }()",
					goRet, args[0], args[1], goRet, n, lo, hi)
			}
		}
		if elem.Kind == ir.TypeU64 {
			switch ex.Op {
			case "sat_add":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { x := a[i]+b[i]; if x < a[i] { r[i] = %s } else { r[i] = x } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi)
			case "sat_sub":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if a[i] < b[i] { r[i] = 0 } else { r[i] = a[i]-b[i] } }; return r }()",
					goRet, args[0], args[1], goRet, n)
			case "sat_mul":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { x := a[i]*b[i]; if a[i] != 0 && x/a[i] != b[i] { r[i] = %s } else { r[i] = x } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi)
			}
		}
		op := map[string]string{"sat_add": "+", "sat_sub": "-", "sat_mul": "*"}[ex.Op]
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { w := %s(a[i]) %s %s(b[i]); if w < %s { r[i] = %s } else if w > %s { r[i] = %s } else { r[i] = %s(w) } }; return r }()",
			goRet, args[0], args[1], goRet, n, wide, op, wide, lo, lo, hi, hi, eg)
	case "eq", "ne", "lt", "le", "gt", "ge":
		n := int(ex.Args[0].Type().ArrayLen)
		op := map[string]string{"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[ex.Op]
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if a[i] %s b[i] { r[i] = 0xff } }; return r }()",
			goRet, args[0], args[1], goRet, n, op)
	case "select":
		n := int(ex.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { m, a, b := %s, %s, %s; var r %s; for i := 0; i < %d; i++ { if m[i] != 0 { r[i] = a[i] } else { r[i] = b[i] } }; return r }()",
			goRet, args[0], args[1], args[2], goRet, n)
	case "any":
		return fmt.Sprintf("func() bool { m := %s; for i := 0; i < len(m); i++ { if m[i] != 0 { return true } }; return false }()", args[0])
	case "all":
		return fmt.Sprintf("func() bool { m := %s; for i := 0; i < len(m); i++ { if m[i] == 0 { return false } }; return true }()", args[0])
	case "count":
		return fmt.Sprintf("func() uint32 { m := %s; var c uint32; for i := 0; i < len(m); i++ { if m[i] != 0 { c++ } }; return c }()", args[0])
	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		elem := *ex.Args[0].Type().Elem
		eg := goPkgVecElemType(elem)
		n := int(ex.Args[0].Type().ArrayLen)
		switch ex.Op {
		case "reduce_add":
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { a = %s(a + v[i]) }; return a }()", eg, args[0], n, eg)
		case "reduce_mul":
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { a = %s(a * v[i]) }; return a }()", eg, args[0], n, eg)
		case "reduce_min":
			if elem.IsFloat() {
				if elem.Kind == ir.TypeF32 {
					return fmt.Sprintf("func() float32 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(float64(a)) || math.IsNaN(float64(b)) { return float32(math.NaN()) }; if a == 0 && b == 0 { if math.Signbit(float64(a)) || math.Signbit(float64(b)) { a = float32(math.Copysign(0, -1)) } else { a = 0 } } else if b < a { a = b } }; return a }()", args[0], n)
				}
				return fmt.Sprintf("func() float64 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(a) || math.IsNaN(b) { return math.NaN() }; if a == 0 && b == 0 { if math.Signbit(a) || math.Signbit(b) { a = math.Copysign(0, -1) } else { a = 0 } } else if b < a { a = b } }; return a }()", args[0], n)
			}
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { if v[i] < a { a = v[i] } }; return a }()", eg, args[0], n)
		case "reduce_max":
			if elem.IsFloat() {
				if elem.Kind == ir.TypeF32 {
					return fmt.Sprintf("func() float32 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(float64(a)) || math.IsNaN(float64(b)) { return float32(math.NaN()) }; if a == 0 && b == 0 { if math.Signbit(float64(a)) && math.Signbit(float64(b)) { a = float32(math.Copysign(0, -1)) } else { a = 0 } } else if b > a { a = b } }; return a }()", args[0], n)
				}
				return fmt.Sprintf("func() float64 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(a) || math.IsNaN(b) { return math.NaN() }; if a == 0 && b == 0 { if math.Signbit(a) && math.Signbit(b) { a = math.Copysign(0, -1) } else { a = 0 } } else if b > a { a = b } }; return a }()", args[0], n)
			}
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { if v[i] > a { a = v[i] } }; return a }()", eg, args[0], n)
		}
	case "gather":
		n := int(ex.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { xs := %s; ix := %s; m := %s; f := %s; var r %s; for i := 0; i < %d; i++ { if m[i] != 0 { j := int(ix[i]); if j < 0 || j >= len(xs) { panic(\"KD8001: simd.gather out of bounds\") }; r[i] = xs[j] } else { r[i] = f[i] } }; return r }()",
			goRet, args[0], args[1], args[2], args[3], goRet, n)
	case "shuffle":
		n := int(ex.Ty.ArrayLen)
		var stmts strings.Builder
		for i := 0; i < n; i++ {
			lane := 0
			if i < len(ex.Indices) {
				lane = int(ex.Indices[i])
			}
			if lane < n {
				fmt.Fprintf(&stmts, "r[%d] = a[%d]; ", i, lane)
			} else {
				fmt.Fprintf(&stmts, "r[%d] = b[%d]; ", i, lane-n)
			}
		}
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; %sreturn r }()",
			goRet, args[0], args[1], goRet, stmts.String())
	case "from_vec4f":
		return fmt.Sprintf("func() [4]float32 { v := %s; return [4]float32{v.X, v.Y, v.Z, v.W} }()", args[0])
	case "to_vec4f":
		return fmt.Sprintf("func() Vec4f { v := %s; return Vec4f{X: v[0], Y: v[1], Z: v[2], W: v[3]} }()", args[0])
	case "from_vec4i":
		return fmt.Sprintf("func() [4]int32 { v := %s; return [4]int32{v.X, v.Y, v.Z, v.W} }()", args[0])
	case "to_vec4i":
		return fmt.Sprintf("func() Vec4i { v := %s; return Vec4i{X: v[0], Y: v[1], Z: v[2], W: v[3]} }()", args[0])
	case "from_vec16u8":
		return fmt.Sprintf("func() [16]uint8 { return %s }()", args[0])
	case "to_vec16u8":
		return fmt.Sprintf("func() [16]byte { return %s }()", args[0])
	}
	return ""
}

func renderGoSimdStore(s *ir.SimdStore, sc *goFuncScope) string {
	base := renderGoExpr(s.Base, sc)
	idx := renderGoExpr(s.Index, sc)
	val := renderGoExpr(s.Value, sc)
	mask := renderGoExpr(s.Mask, sc)
	n := int(s.Value.Type().ArrayLen)
	if s.Index.Type().Kind == ir.TypeArray {
		return fmt.Sprintf("func() { d := %s; ix := %s; v := %s; m := %s; for i := 0; i < %d; i++ { if m[i] != 0 && (int(ix[i]) < 0 || int(ix[i]) >= len(d)) { panic(\"KD8001: simd.scatter out of bounds\") } }; for i := 0; i < %d; i++ { if m[i] != 0 { d[ix[i]] = v[i] } } }()",
			base, idx, val, mask, n, n)
	}
	return fmt.Sprintf("func() { d := %s; o := int(%s); v := %s; m := %s; for i := 0; i < %d; i++ { if m[i] != 0 && (o+i < 0 || o+i >= len(d)) { panic(\"KD8001: simd.store_masked out of bounds\") } }; for i := 0; i < %d; i++ { if m[i] != 0 { d[o+i] = v[i] } } }()",
		base, idx, val, mask, n, n)
}
