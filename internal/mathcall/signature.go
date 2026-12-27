// Package mathcall describes the floating-point builtins shared by the
// incremental checker, the compiler frontend and the Go package target.
package mathcall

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
