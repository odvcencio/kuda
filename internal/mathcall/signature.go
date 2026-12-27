// Package mathcall describes the scalar math builtins shared by the
// incremental checker, compiler frontend and code generators.
package mathcall

import (
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Arity reports zero for names outside this set. Only the math namespace
// provides tan and hypot. The other operations also have prelude spellings.
func Arity(scope, name string) int {
	if scope != "" && scope != "math" {
		return 0
	}
	switch name {
	case "abs", "sqrt", "sin", "cos":
		return 1
	case "min", "max":
		return 2
	case "tan":
		if scope == "math" {
			return 1
		}
	case "hypot":
		if scope == "math" {
			return 2
		}
	}
	return 0
}

// Builtin returns the operation to lower, or "" for other calls. Callers
// must resolve module functions first because they shadow the prelude.
func Builtin(call *ir.Call) string {
	scope, name, qualified := strings.Cut(call.FuncName, "::")
	if !qualified {
		if call.IsExtern {
			return ""
		}
		scope, name = "", call.FuncName
	}
	if n := Arity(scope, name); n == 0 || len(call.Args) != n {
		return ""
	}
	if call.Ty.IsFloat() || integerBound(scope, name, call.Ty) {
		return name
	}
	return ""
}

// Only prelude min and max accept integers. Physical units, enum tags and
// handles also have integer representations, but aren't scalar integers.
func integerBound(scope, name string, t ir.Type) bool {
	return scope == "" && (name == "min" || name == "max") && t.IsInteger() && t.Kind == t.EffectiveKind()
}

// Promote combines concrete operands. Untyped literals are checked separately
// after the operand type is known, so their position cannot affect precision.
func Promote(scope, name string, result, arg ir.Type) (ir.Type, bool) {
	if arg.IsFloat() && (result.Kind == ir.TypeInvalid || result.IsFloat()) {
		if result.Kind == ir.TypeF64 {
			return result, true
		}
		return arg, true
	}
	if integerBound(scope, name, arg) && (result.Kind == ir.TypeInvalid || result.Equal(arg)) {
		return arg, true
	}
	return result, false
}

// LiteralType chooses a type when all operands are untyped literals.
func LiteralType(scope, name string, expected ir.Type, allInts bool) ir.Type {
	if expected.IsFloat() {
		return expected
	}
	if allInts && integerBound(scope, name, ir.TyI64) {
		if integerBound(scope, name, expected) {
			return expected
		}
		return ir.TyI64
	}
	return ir.TyF64
}
