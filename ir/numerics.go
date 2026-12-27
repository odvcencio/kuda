package ir

import "strings"

// SameNumberFamily permits widening and narrowing inside a scalar family.
// Units and enums need an exact match. In particular a tag is not a payload.
func SameNumberFamily(a, b Type) bool {
	if a.Kind == TypeEnum || b.Kind == TypeEnum {
		return false
	}
	return a.IsFloat() && b.IsFloat() || a.IsInteger() && b.IsInteger() && !a.IsUnit() && !b.IsUnit()
}

// UnitBinaryResult is the shared dimensional rule for the compiler and editor.
// It returns TyInvalid for an unsupported operation or a pair of plain scalars.
func UnitBinaryResult(op string, left, right Type) Type {
	switch {
	case left.IsUnit() && right.IsUnit():
		if left.Kind != right.Kind {
			return TyInvalid
		}
		switch op {
		case "==", "!=", "<", "<=", ">", ">=":
			return TyBool
		case "+", "-":
			return left
		case "/":
			if left.Kind == TypeBytes {
				return TyU64
			}
			return TyI64
		}
	case left.IsUnit() && right.IsInteger() && (op == "*" || op == "/"):
		return left
	case right.IsUnit() && left.IsInteger() && op == "*":
		return right
	}
	return TyInvalid
}

// NumericSignature describes a math call or an integer method (excluding self).
type NumericSignature struct {
	Args   []Type
	Result Type
}

// MathSignature specializes overloaded operations using the first operand.
func MathSignature(name string, t Type) (NumericSignature, bool) {
	n := 1
	out := t
	switch name {
	case "f32_exp2_approx", "f32_exp_approx":
		t, out = TyF32, TyF32
	case "f32_bits":
		t, out = TyF32, TyU32
	case "f64_bits":
		t, out = TyF64, TyU64
	case "f32_from_bits":
		t, out = TyU32, TyF32
	case "f64_from_bits":
		t, out = TyU64, TyF64
	case "abs", "sqrt", "ceil", "floor", "trunc", "round", "round_even":
	case "min", "max", "hypot", "copysign":
		n = 2
	case "fma":
		n = 3
	default:
		return NumericSignature{}, false
	}
	if !t.IsFloat() && t.Equal(out) {
		return NumericSignature{}, false
	}
	return NumericSignature{[]Type{t, t, t}[:n], out}, true
}

func IntegerSignature(name string, t Type) (NumericSignature, bool) {
	if !t.IsInteger() {
		return NumericSignature{}, false
	}
	s := NumericSignature{Result: t}
	switch name {
	case "wrapping_neg", "swap_bytes", "to_le", "to_be", "from_le", "from_be":
	case "count_ones", "leading_zeros", "trailing_zeros":
		s.Result = TyU32
	case "rotate_left", "rotate_right":
		s.Args = []Type{TyU32}
	case "carrying_add", "borrowing_sub", "widening_mul":
		s.Args = []Type{t}
		if name != "widening_mul" {
			s.Args = append(s.Args, TyBool)
		}
		s.Result = StructType("__kd_" + name + "_" + t.String())
	case "wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub", "saturating_mul", "mul_high", "checked_add", "checked_sub", "checked_mul":
		s.Args = []Type{t}
		if strings.HasPrefix(name, "checked_") {
			s.Result = ResultOf(t, nil)
		}
	default:
		return NumericSignature{}, false
	}
	return s, true
}

// NumericPair describes the two outputs of widening and carry operations.
func NumericPair(name string) *StructDef {
	for _, op := range []string{"carrying_add", "borrowing_sub", "widening_mul"} {
		if suffix, ok := strings.CutPrefix(name, "__kd_"+op+"_"); ok {
			t, ok := LookupPrimitive(suffix)
			if !ok || !t.IsInteger() {
				return nil
			}
			fields := []FieldLayout{{Name: "value", Type: t}, {Name: "carry", Type: TyBool}}
			if op == "borrowing_sub" {
				fields[1].Name = "borrow"
			}
			if op == "widening_mul" {
				fields = []FieldLayout{{Name: "low", Type: t}, {Name: "high", Type: t}}
			}
			return &StructDef{Name: name, Fields: fields}
		}
	}
	return nil
}

// RoundFloat gives a MIR floating-point value its declared precision.
func RoundFloat(v float64, ty Type) float64 {
	if ty.Kind == TypeF32 {
		return float64(float32(v))
	}
	return v
}

// FloatFromInt rounds once in the destination precision. Converting a
// wide integer to f64 first can move it onto the wrong side of an f32 tie.
func FloatFromInt(bits uint64, signed bool, dst Type) float64 {
	if signed {
		if dst.Kind == TypeF32 {
			return float64(float32(int64(bits)))
		}
		return float64(int64(bits))
	}
	if dst.Kind == TypeF32 {
		return float64(float32(bits))
	}
	return float64(bits)
}
