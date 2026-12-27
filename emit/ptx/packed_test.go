package ptx

import (
	"math"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func centeredExpr(mask, shift uint64, zero float64) *ir.Binary {
	word := &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}
	shr := &ir.Binary{Op: ">>", Left: word, Right: &ir.ConstInt{Val: shift, Ty: ir.TyU32}, Ty: ir.TyU32}
	field := &ir.Binary{Op: "&", Left: shr, Right: &ir.ConstInt{Val: mask, Ty: ir.TyU32}, Ty: ir.TyU32}
	return &ir.Binary{Op: "-", Left: &ir.Cast{Src: field, DstTy: ir.TyF32}, Right: &ir.ConstFloat{Val: zero, Ty: ir.TyF32}, Ty: ir.TyF32}
}

func TestCenteredFieldBits(t *testing.T) {
	var r reduction
	// Check every supported field value with set bits outside the mask.
	// Bitwise equality also catches a negative zero for the midpoint.
	for width := 1; width <= 16; width++ {
		mask := uint32(1)<<width - 1
		zero := float32((mask + 1) / 2)
		for shift := 0; shift < 32; shift++ {
			f, ok := r.matchCentered(centeredExpr(uint64(mask), uint64(shift), float64(zero)))
			if ok != (shift%16+width <= 16) {
				t.Fatalf("width %d shift %d matched %v", width, shift, ok)
			}
			if !ok {
				continue
			}
			for i := uint32(0); i <= mask; i++ {
				word := ^(mask << shift) | (i << shift)
				if f.high {
					word >>= 16
				}
				v := math.Float32frombits((word&f.mask)|f.exponent) - math.Float32frombits(f.offset)
				if math.Float32bits(v) != math.Float32bits(float32(i)-zero) {
					t.Fatalf("width %d shift %d value %d gave %g", width, shift, i, v)
				}
			}
		}
	}
	for _, x := range []*ir.Binary{centeredExpr(15, 32, 8), centeredExpr(15, 0, 7.5), centeredExpr(13, 4, 7), centeredExpr(131071, 0, 65536), centeredExpr(0, 0, 0)} {
		if _, ok := r.matchCentered(x); ok {
			t.Fatalf("unexpected match for %+v", x)
		}
	}
}
