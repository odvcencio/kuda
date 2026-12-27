package mathcall

import (
	"math"
	"slices"

	"github.com/odvcencio/kuda/ir"
)

// InvalidResult reports whether arithmetic on non-NaN inputs can create
// a NaN. Strict Kuda arithmetic uses a negative quiet NaN in that case.
// A finite nonzero operand excludes all invalid binary combinations.
func InvalidResult(fn *ir.Func, x *ir.Binary) bool {
	if !x.Ty.IsFloat() || fn != nil && slices.Contains(fn.Attrs, "fastmath") {
		return false
	}
	switch x.Op {
	case "+", "-", "*", "/":
	default:
		return false
	}
	for _, a := range []ir.Expr{x.Left, x.Right} {
		if c, ok := a.(*ir.ConstFloat); ok {
			f := ir.RoundFloat(c.Val, c.Ty)
			if math.IsNaN(f) || !math.IsInf(f, 0) && (f != 0 || x.Op == "+" || x.Op == "-") {
				return false
			}
		}
	}
	return true
}
