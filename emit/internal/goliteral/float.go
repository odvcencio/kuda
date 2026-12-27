// Package goliteral renders constants for Kuda's Go source emitters.
package goliteral

import (
	"fmt"
	"math"
	"strconv"

	"github.com/odvcencio/kuda/ir"
)

// NeedsBits reports whether a Go constant would lose information. Go
// constants have no negative zero, infinity or NaN payload.
func NeedsBits(v float64, kind ir.TypeKind) bool {
	if kind == ir.TypeF32 {
		v = float64(float32(v))
	}
	return v == 0 && math.Signbit(v) || math.IsNaN(v) || math.IsInf(v, 0)
}

// Float emits a typed expression at the declared precision. A decimal
// literal suffices for finite values other than negative zero.
func Float(v float64, kind ir.TypeKind) string {
	if kind == ir.TypeF32 {
		f := float32(v)
		if NeedsBits(v, kind) {
			return fmt.Sprintf("math.Float32frombits(0x%08x)", math.Float32bits(f))
		}
		return "float32(" + strconv.FormatFloat(float64(f), 'g', -1, 32) + ")"
	}
	if NeedsBits(v, kind) {
		return fmt.Sprintf("math.Float64frombits(0x%016x)", math.Float64bits(v))
	}
	return "float64(" + strconv.FormatFloat(v, 'g', -1, 64) + ")"
}

// FloatExpr forces an expression operand to have run-time floating-point
// semantics. Go would otherwise fold -float32(0) to positive zero and
// reject division by zero or overflow before executing the generated code.
func FloatExpr(v float64, kind ir.TypeKind) string {
	if NeedsBits(v, kind) {
		return Float(v, kind)
	}
	if kind == ir.TypeF32 {
		return "[1]float32{" + strconv.FormatFloat(float64(float32(v)), 'g', -1, 32) + "}[0]"
	}
	return "[1]float64{" + strconv.FormatFloat(v, 'g', -1, 64) + "}[0]"
}
