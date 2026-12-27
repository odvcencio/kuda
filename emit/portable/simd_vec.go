package portable

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func portableVecGoType(t ir.Type) string {
	if t.IsMask() {
		return fmt.Sprintf("[%d]uint8", t.ArrayLen)
	}
	if t.IsVector() {
		return fmt.Sprintf("[%d]%s", t.ArrayLen, portableVecElemGoType(*t.Elem))
	}
	return ""
}

func portableVecElemGoType(elem ir.Type) string {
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

func portableVecSatBounds(elem ir.Type) (lo, hi string, wide string) {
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

func isPortableVecSimd(x *ir.SimdOp) bool {
	if x.Ty.IsVector() || x.Ty.IsMask() {
		return true
	}
	for _, a := range x.Args {
		if a.Type().IsVector() || a.Type().IsMask() {
			return true
		}
	}
	switch x.Op {
	case "eq", "ne", "lt", "le", "gt", "ge", "select", "any", "all", "count",
		"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
		"gather", "scatter", "shuffle", "sat_add", "sat_sub", "sat_mul",
		"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
		return true
	}
	return false
}

func (fe *fnEmit) emitPortableVecSimd(x *ir.SimdOp, args []string) (string, error) {
	goRet := fe.cg.goType(x.Ty)
	switch x.Op {
	case "splat":
		elem := *x.Ty.Elem
		eg := portableVecElemGoType(elem)
		n := int(x.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { var r %s; v := %s(%s); for i := 0; i < %d; i++ { r[i] = v }; return r }()",
			goRet, goRet, eg, args[0], n), nil
	case "make":
		eg := portableVecElemGoType(*x.Ty.Elem)
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = fmt.Sprintf("%s(%s)", eg, a)
		}
		return fmt.Sprintf("%s{%s}", goRet, strings.Join(parts, ", ")), nil
	case "load":
		n := int(x.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { xs := %s; o := int(%s); if o < 0 || o+%d > len(xs) { panic(\"KD8001: simd.load out of bounds\") }; var r %s; for i := 0; i < %d; i++ { r[i] = xs[o+i] }; return r }()",
			goRet, args[0], args[1], n, goRet, n), nil
	case "store":
		n := int(x.Args[2].Type().ArrayLen)
		return fmt.Sprintf("func() { d := %s; o := int(%s); v := %s; if o < 0 || o+%d > len(d) { panic(\"KD8001: simd.store out of bounds\") }; for i := 0; i < %d; i++ { d[o+i] = v[i] } }()",
			args[0], args[1], args[2], n, n), nil
	case "add", "sub", "mul", "div":
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		eg := portableVecElemGoType(elem)
		op := map[string]string{"add": "+", "sub": "-", "mul": "*", "div": "/"}[x.Op]
		body := fmt.Sprintf("r[i] = %s(a[i] %s b[i])", eg, op)
		if x.Op == "div" && elem.IsInteger() {
			body = fmt.Sprintf("if b[i] == 0 { panic(\"division by zero\") }; r[i] = %s(a[i] / b[i])", eg)
		}
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { %s }; return r }()",
			goRet, args[0], args[1], goRet, n, body), nil
	case "sat_add", "sat_sub", "sat_mul":
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		eg := portableVecElemGoType(elem)
		lo, hi, wide := portableVecSatBounds(elem)
		if elem.Kind == ir.TypeI64 {
			switch x.Op {
			case "sat_add":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if b[i] > 0 && a[i] > %s-b[i] { r[i] = %s } else if b[i] < 0 && a[i] < %s-b[i] { r[i] = %s } else { r[i] = a[i] + b[i] } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi, hi, lo, lo), nil
			case "sat_sub":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if b[i] < 0 && a[i] > %s+b[i] { r[i] = %s } else if b[i] > 0 && a[i] < %s+b[i] { r[i] = %s } else { r[i] = a[i] - b[i] } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi, hi, lo, lo), nil
			case "sat_mul":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { x := a[i]*b[i]; if a[i] != 0 && x/a[i] != b[i] { if (a[i]<0) != (b[i]<0) { r[i] = %s } else { r[i] = %s } } else { r[i] = x } }; return r }()",
					goRet, args[0], args[1], goRet, n, lo, hi), nil
			}
		}
		if elem.Kind == ir.TypeU64 {
			switch x.Op {
			case "sat_add":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { x := a[i]+b[i]; if x < a[i] { r[i] = %s } else { r[i] = x } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi), nil
			case "sat_sub":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if a[i] < b[i] { r[i] = 0 } else { r[i] = a[i]-b[i] } }; return r }()",
					goRet, args[0], args[1], goRet, n), nil
			case "sat_mul":
				return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { x := a[i]*b[i]; if a[i] != 0 && x/a[i] != b[i] { r[i] = %s } else { r[i] = x } }; return r }()",
					goRet, args[0], args[1], goRet, n, hi), nil
			}
		}
		op := map[string]string{"sat_add": "+", "sat_sub": "-", "sat_mul": "*"}[x.Op]
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { w := %s(a[i]) %s %s(b[i]); if w < %s { r[i] = %s } else if w > %s { r[i] = %s } else { r[i] = %s(w) } }; return r }()",
			goRet, args[0], args[1], goRet, n, wide, op, wide, lo, lo, hi, hi, eg), nil
	case "eq", "ne", "lt", "le", "gt", "ge":
		n := int(x.Args[0].Type().ArrayLen)
		op := map[string]string{"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[x.Op]
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; for i := 0; i < %d; i++ { if a[i] %s b[i] { r[i] = 0xff } }; return r }()",
			goRet, args[0], args[1], goRet, n, op), nil
	case "select":
		n := int(x.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { m, a, b := %s, %s, %s; var r %s; for i := 0; i < %d; i++ { if m[i] != 0 { r[i] = a[i] } else { r[i] = b[i] } }; return r }()",
			goRet, args[0], args[1], args[2], goRet, n), nil
	case "any":
		return fmt.Sprintf("func() bool { m := %s; for i := 0; i < len(m); i++ { if m[i] != 0 { return true } }; return false }()", args[0]), nil
	case "all":
		return fmt.Sprintf("func() bool { m := %s; for i := 0; i < len(m); i++ { if m[i] == 0 { return false } }; return true }()", args[0]), nil
	case "count":
		return fmt.Sprintf("func() uint32 { m := %s; var c uint32; for i := 0; i < len(m); i++ { if m[i] != 0 { c++ } }; return c }()", args[0]), nil
	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		elem := *x.Args[0].Type().Elem
		eg := portableVecElemGoType(elem)
		n := int(x.Args[0].Type().ArrayLen)
		switch x.Op {
		case "reduce_add":
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { a = %s(a + v[i]) }; return a }()", eg, args[0], n, eg), nil
		case "reduce_mul":
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { a = %s(a * v[i]) }; return a }()", eg, args[0], n, eg), nil
		case "reduce_min":
			if elem.IsFloat() {
				fe.cg.feat.math = true
				if elem.Kind == ir.TypeF32 {
					return fmt.Sprintf("func() float32 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(float64(a)) || math.IsNaN(float64(b)) { return float32(math.NaN()) }; if a == 0 && b == 0 { if math.Signbit(float64(a)) || math.Signbit(float64(b)) { a = float32(math.Copysign(0, -1)) } else { a = 0 } } else if b < a { a = b } }; return a }()", args[0], n), nil
				}
				return fmt.Sprintf("func() float64 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(a) || math.IsNaN(b) { return math.NaN() }; if a == 0 && b == 0 { if math.Signbit(a) || math.Signbit(b) { a = math.Copysign(0, -1) } else { a = 0 } } else if b < a { a = b } }; return a }()", args[0], n), nil
			}
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { if v[i] < a { a = v[i] } }; return a }()", eg, args[0], n), nil
		case "reduce_max":
			if elem.IsFloat() {
				fe.cg.feat.math = true
				if elem.Kind == ir.TypeF32 {
					return fmt.Sprintf("func() float32 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(float64(a)) || math.IsNaN(float64(b)) { return float32(math.NaN()) }; if a == 0 && b == 0 { if math.Signbit(float64(a)) && math.Signbit(float64(b)) { a = float32(math.Copysign(0, -1)) } else { a = 0 } } else if b > a { a = b } }; return a }()", args[0], n), nil
				}
				return fmt.Sprintf("func() float64 { v := %s; a := v[0]; for i := 1; i < %d; i++ { b := v[i]; if math.IsNaN(a) || math.IsNaN(b) { return math.NaN() }; if a == 0 && b == 0 { if math.Signbit(a) && math.Signbit(b) { a = math.Copysign(0, -1) } else { a = 0 } } else if b > a { a = b } }; return a }()", args[0], n), nil
			}
			return fmt.Sprintf("func() %s { v := %s; a := v[0]; for i := 1; i < %d; i++ { if v[i] > a { a = v[i] } }; return a }()", eg, args[0], n), nil
		}
	case "gather":
		n := int(x.Ty.ArrayLen)
		return fmt.Sprintf("func() %s { xs := %s; ix := %s; m := %s; f := %s; var r %s; for i := 0; i < %d; i++ { if m[i] != 0 { j := int(ix[i]); if j < 0 || j >= len(xs) { panic(\"KD8001: simd.gather out of bounds\") }; r[i] = xs[j] } else { r[i] = f[i] } }; return r }()",
			goRet, args[0], args[1], args[2], args[3], goRet, n), nil
	case "shuffle":
		n := int(x.Ty.ArrayLen)
		var stmts strings.Builder
		for i := 0; i < n; i++ {
			lane := 0
			if i < len(x.Indices) {
				lane = int(x.Indices[i])
			}
			if lane < n {
				fmt.Fprintf(&stmts, "r[%d] = a[%d]; ", i, lane)
			} else {
				fmt.Fprintf(&stmts, "r[%d] = b[%d]; ", i, lane-n)
			}
		}
		return fmt.Sprintf("func() %s { a, b := %s, %s; var r %s; %sreturn r }()",
			goRet, args[0], args[1], goRet, stmts.String()), nil
	case "from_vec4f":
		return fmt.Sprintf("func() [4]float32 { v := %s; return [4]float32{v[0], v[1], v[2], v[3]} }()", args[0]), nil
	case "to_vec4f":
		return fmt.Sprintf("func() kdVec4f { v := %s; return kdVec4f{v[0], v[1], v[2], v[3]} }()", args[0]), nil
	case "from_vec4i":
		return fmt.Sprintf("func() [4]int32 { v := %s; return [4]int32{v[0], v[1], v[2], v[3]} }()", args[0]), nil
	case "to_vec4i":
		return fmt.Sprintf("func() kdVec4i { v := %s; return kdVec4i{v[0], v[1], v[2], v[3]} }()", args[0]), nil
	case "from_vec16u8":
		return fmt.Sprintf("func() [16]uint8 { v := %s; return [16]uint8(v) }()", args[0]), nil
	case "to_vec16u8":
		return fmt.Sprintf("func() kdVec16u8 { v := %s; return kdVec16u8(v) }()", args[0]), nil
	}
	return "", fmt.Errorf("emit/portable: unsupported portable SimdOp %q", x.Op)
}

func (fe *fnEmit) emitSimdStore(s *ir.SimdStore, depth int) error {
	pad := strings.Repeat("\t", depth)
	base, err := fe.emitExpr(s.Base, depth)
	if err != nil {
		return err
	}
	idx, err := fe.emitExpr(s.Index, depth)
	if err != nil {
		return err
	}
	val, err := fe.emitExpr(s.Value, depth)
	if err != nil {
		return err
	}
	mask, err := fe.emitExpr(s.Mask, depth)
	if err != nil {
		return err
	}
	n := int(s.Value.Type().ArrayLen)
	if s.Index.Type().Kind == ir.TypeArray {
		fmt.Fprintf(fe.b, "%sfunc() { d := %s; ix := %s; v := %s; m := %s; for i := 0; i < %d; i++ { if m[i] != 0 && (int(ix[i]) < 0 || int(ix[i]) >= len(d)) { panic(\"KD8001: simd.scatter out of bounds\") } }; for i := 0; i < %d; i++ { if m[i] != 0 { d[ix[i]] = v[i] } } }()\n",
			pad, base, idx, val, mask, n, n)
		return nil
	}
	fmt.Fprintf(fe.b, "%sfunc() { d := %s; o := int(%s); v := %s; m := %s; for i := 0; i < %d; i++ { if m[i] != 0 && (o+i < 0 || o+i >= len(d)) { panic(\"KD8001: simd.store_masked out of bounds\") } }; for i := 0; i < %d; i++ { if m[i] != 0 { d[o+i] = v[i] } } }()\n",
		pad, base, idx, val, mask, n, n)
	return nil
}
