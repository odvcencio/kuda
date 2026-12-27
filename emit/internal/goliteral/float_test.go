package goliteral

import (
	"math"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestFloat(t *testing.T) {
	for _, tc := range []struct {
		value float64
		kind  ir.TypeKind
		bits  bool
		want  string
	}{
		{0, ir.TypeF64, false, "float64(0)"},
		{math.Copysign(0, -1), ir.TypeF64, true, "math.Float64frombits(0x8000000000000000)"},
		{-math.SmallestNonzeroFloat64, ir.TypeF32, true, "math.Float32frombits(0x80000000)"},
		{math.Inf(-1), ir.TypeF64, true, "math.Float64frombits(0xfff0000000000000)"},
		{math.MaxFloat64, ir.TypeF32, true, "math.Float32frombits(0x7f800000)"},
		{math.Float64frombits(0xfff8000000000123), ir.TypeF64, true, "math.Float64frombits(0xfff8000000000123)"},
		{float64(math.Float32frombits(0x7fc00042)), ir.TypeF32, true, "math.Float32frombits(0x7fc00042)"},
		{1.00000003, ir.TypeF32, false, "float32(1)"},
		{1.00000003, ir.TypeF64, false, "float64(1.00000003)"},
	} {
		if got := Float(tc.value, tc.kind); got != tc.want || NeedsBits(tc.value, tc.kind) != tc.bits {
			t.Errorf("rendered %s, want %s (needs bits %t)", got, tc.want, tc.bits)
		}
	}
}
