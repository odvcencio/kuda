package verify

import (
	"math"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func miriFloat(v float64, t ir.Type) MiriValue {
	return MiriValue{Kind: MiriFloat, Ty: t, Float: ir.RoundFloat(v, t)}
}

// Invalid arithmetic on finite inputs (or infinities) produces the
// negative quiet NaN used by Kuda's binary targets. Keep propagated NaNs.
func miriResultFloat(v, x, y float64, t ir.Type) MiriValue {
	if math.IsNaN(v) {
		switch {
		case math.IsNaN(x):
			v = math.Float64frombits(math.Float64bits(x) | 1<<51)
		case math.IsNaN(y):
			v = math.Float64frombits(math.Float64bits(y) | 1<<51)
		default:
			v = math.Float64frombits(0xfff8000000000000)
		}
	}
	return miriFloat(v, t)
}

func numericFloat(v MiriValue, dst ir.Type) float64 {
	if v.Kind == MiriFloat {
		return ir.RoundFloat(v.Float, dst)
	}
	return ir.FloatFromInt(uint64(asInt64(v)), v.Kind == MiriInt, dst)
}

func (vm *miriVM) floatBinary(fn string, pos ir.Pos, op string, t ir.Type, left, right MiriValue) (MiriValue, bool) {
	l := numericFloat(left, ir.TyF64)
	r := numericFloat(right, ir.TyF64)
	var result bool
	switch op {
	case "+":
		return miriResultFloat(l+r, l, r, t), true
	case "-":
		return miriResultFloat(l-r, l, r, t), true
	case "*":
		return miriResultFloat(l*r, l, r, t), true
	case "/":
		return miriResultFloat(l/r, l, r, t), true
	case "<":
		result = l < r
	case "<=":
		result = l <= r
	case ">":
		result = l > r
	case ">=":
		result = l >= r
	case "==":
		result = l == r
	case "!=":
		result = l != r
	default:
		vm.fail(DiagMIRIUB, "unsupported_binary", fn, pos, "unsupported floating-point operation %q", op)
		return MiriValue{}, false
	}
	return MiriValue{Kind: MiriBool, Ty: ir.TyBool, Bool: result}, true
}

func (vm *miriVM) mathValue(fn string, pos ir.Pos, op string, t ir.Type, a, b MiriValue) (MiriValue, bool) {
	switch op {
	case "f32_bits":
		v := math.Float32bits(float32(a.Float))
		return MiriValue{Kind: MiriUint, Ty: t, Uint: uint64(v)}, true
	case "f64_bits":
		return MiriValue{Kind: MiriUint, Ty: t, Uint: math.Float64bits(a.Float)}, true
	case "f32_from_bits":
		return miriFloat(float64(math.Float32frombits(uint32(asInt64(a)))), t), true
	case "f64_from_bits":
		return miriFloat(math.Float64frombits(uint64(asInt64(a))), t), true
	}
	op = strings.TrimPrefix(strings.TrimPrefix(op, "f32_"), "f64_")
	if t.IsInteger() && (op == "min" || op == "max") {
		x, y := asInt64(a), asInt64(b)
		less := x < y
		if t.IsUnsigned() {
			less = uint64(x) < uint64(y)
		}
		if less == (op == "min") {
			return a, true
		}
		return b, true
	}
	x, y := numericFloat(a, t), numericFloat(b, t)
	var val float64
	switch op {
	case "abs":
		val = math.Abs(x)
	case "sqrt":
		return miriResultFloat(math.Sqrt(x), x, 0, t), true
	case "sin":
		val = math.Sin(x)
	case "cos":
		val = math.Cos(x)
	case "tan":
		val = math.Tan(x)
	case "hypot":
		val = math.Hypot(x, y)
	case "min", "max":
		switch {
		case math.IsNaN(x):
			val = x
		case math.IsNaN(y):
			val = y
		case op == "min":
			val = math.Min(x, y)
		default:
			val = math.Max(x, y)
		}
	default:
		vm.fail(DiagMIRIUB, "unsupported_math", fn, pos, "unknown math operation %q", op)
		return MiriValue{}, false
	}
	return miriFloat(val, t), true
}
