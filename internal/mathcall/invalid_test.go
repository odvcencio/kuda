package mathcall

import (
	"math"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestInvalidResult(t *testing.T) {
	for _, ty := range []ir.Type{ir.TyF32, ir.TyF64} {
		for _, op := range []string{"+", "-", "*", "/"} {
			t.Run(ty.String()+op, func(t *testing.T) {
				variable := &ir.LocalGet{Ty: ty}
				b := &ir.Binary{Op: op, Ty: ty, Left: variable, Right: variable}
				if !InvalidResult(nil, b) || InvalidResult(&ir.Func{Attrs: []string{"fastmath"}}, b) {
					t.Fatal("wrong strict or fastmath policy")
				}
				for _, tc := range []struct {
					v    float64
					want bool
				}{
					{math.NaN(), false}, {math.Inf(-1), true}, {math.Inf(1), true},
					{0, op == "*" || op == "/"}, {math.Copysign(0, -1), op == "*" || op == "/"},
					{1, false}, {-1, false}, {math.SmallestNonzeroFloat32, false},
					{math.SmallestNonzeroFloat64, ty.Kind == ir.TypeF32 && (op == "*" || op == "/")},
					{math.MaxFloat64, ty.Kind == ir.TypeF32},
				} {
					b.Left = variable
					b.Right = &ir.ConstFloat{Val: tc.v, Ty: ty}
					for range 2 {
						if InvalidResult(nil, b) != tc.want {
							t.Fatalf("constant %v, expected %t", tc.v, tc.want)
						}
						b.Left, b.Right = b.Right, b.Left
					}
				}
			})
		}
	}
}
