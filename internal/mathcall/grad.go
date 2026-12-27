package mathcall

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// GradUnary recognizes the typed MIR intrinsics used by both gradient passes.
// A literal from_bits is a constant (including -0.0). Keep its exact bits in
// the primal value. Reinterpreting a variable has no derivative rule.
func GradUnary(x *ir.MathUnary) (string, error) {
	if x.Ty.IsFloat() && x.Arg != nil {
		switch x.Op {
		case "f32_from_bits", "f64_from_bits":
			word, ok := x.Arg.(*ir.ConstInt)
			sig, _ := ir.MathSignature(x.Op, x.Ty)
			if ok && x.Ty.Equal(sig.Result) && word.Ty.Equal(sig.Args[0]) {
				return "from_bits", nil
			}
			return "", fmt.Errorf("grad: %s requires a constant %s operand", x.Op, sig.Args[0])
		case "f32_sqrt", "f64_sqrt", "f32_abs", "f64_abs":
			if op, ok := strings.CutPrefix(x.Op, x.Ty.String()+"_"); ok && x.Arg.Type().Equal(x.Ty) {
				return op, nil
			}
		}
	}
	return "", fmt.Errorf("grad: unsupported or ill-typed unary math operation %q", x.Op)
}

// GradBound recognizes calls synthesized by numeric lowering. Names alone
// cannot distinguish a generated helper from a user-defined function.
func GradBound(call *ir.Call) string {
	switch call.NumericOp {
	case "min", "max":
		if !call.IsExtern && len(call.Args) == 2 && call.Ty.IsFloat() &&
			call.Args[0].Type().Equal(call.Ty) && call.Args[1].Type().Equal(call.Ty) {
			return call.NumericOp
		}
	}
	return ""
}

// GradBoundValue keeps the original helper on the forward pass for its
// deterministic NaN and signed zero rules. Legacy MIR uses min/max directly.
func GradBoundValue(op, helper string, a, b ir.Expr) ir.Expr {
	ty := a.Type()
	if helper != "" {
		return &ir.Call{FuncName: helper, Args: []ir.Expr{a, b}, Ty: ty, NumericOp: op}
	}
	return &ir.MathBinary{Op: ty.String() + "_" + op, A: a, B: b, Ty: ty}
}
