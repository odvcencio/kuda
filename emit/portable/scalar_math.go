package portable

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/emit/internal/goliteral"
	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// Import discovery and emission must agree on shadowing and on which
// operations use the predeclared Go bounds functions.
func (cg *codegen) scalarMath(x *ir.Call) (op string, needsMath bool) {
	if cg.funcs[x.FuncName] != nil || cg.externs[x.FuncName] != nil {
		return "", false
	}
	op = mathcall.Builtin(x)
	return op, op != "" && op != "min" && op != "max"
}

func (cg *codegen) emitScalarMath(x *ir.Call, args []string) (string, bool) {
	op, needsMath := cg.scalarMath(x)
	if op == "" {
		return "", false
	}
	if op == "sqrt" {
		return goliteral.Arithmetic(x.Ty, op, args[0], ""), true
	}
	if !needsMath {
		ty := cg.goType(x.Ty)
		return fmt.Sprintf("%s(%s(%s), %s(%s))", op, ty, args[0], ty, args[1]), true
	}
	for i, arg := range args {
		args[i] = "float64(" + arg + ")"
	}
	fn := strings.ToUpper(op[:1]) + op[1:]
	call := "math." + fn + "(" + strings.Join(args, ", ") + ")"
	if x.Ty.Kind == ir.TypeF32 {
		call = "float32(" + call + ")"
	}
	return call, true
}
