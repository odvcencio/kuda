// Package goview shares Go's array and slice lowering between the portable
// program emitter and the pure Go implementation of exported packages.
package goview

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// Addressable distinguishes existing storage from an array returned by value.
func Addressable(e ir.Expr) bool {
	switch v := e.(type) {
	case *ir.LocalGet, *ir.GlobalGet:
		return true
	case *ir.Unary:
		return v.Op == "*"
	case *ir.FieldGet:
		t := v.Base.Type().Kind
		return t == ir.TypeRef || t == ir.TypePtr || Addressable(v.Base)
	case *ir.IndexGet:
		return v.Base.Type().Kind == ir.TypeSlice || Addressable(v.Base)
	}
	return false
}

// Array borrows the original array. Only a temporary value needs a new home.
func Array(e ir.Expr, code string, typ func(ir.Type) string) string {
	if Addressable(e) || e.Type().Kind != ir.TypeArray {
		return "(" + code + ")[:]"
	}
	t := e.Type()
	return fmt.Sprintf("func(a %s) []%s { return a[:] }(%s)", typ(t), typ(*t.Elem), code)
}

// Sub evaluates each operand once. Go allows a slice to grow up to its
// capacity. Kuda bounds every new view by the length of the current one.
// A full slice expression also keeps Go callers inside the returned view.
func Sub(x *ir.SliceSub, base, lo, hi string, typ func(ir.Type) string) string {
	t := x.Slice.Type()
	if t.Kind == ir.TypeArray || (t.Kind == ir.TypeRef || t.Kind == ir.TypePtr) && t.Elem != nil && t.Elem.Kind == ir.TypeArray {
		base = Array(x.Slice, base, typ)
		if x.IsFullArrayView() {
			return base
		}
	}
	view := typ(x.Type())
	params, args, end := "", "", "n"
	if !x.UsesBaseLength() {
		params = ", end " + typ(x.End.Type())
		args = ", " + hi
		end = "max(lo, min(uint64(end), n))"
	}
	result := "s[lo:hi:hi]"
	if t.Kind == ir.TypeStr {
		result = "s[lo:hi]"
	}
	return fmt.Sprintf("func(s %s, start %s%s) %s {n:=uint64(len(s)); lo:=min(uint64(start),n); hi:=%s; return %s}(%s, %s%s)",
		view, typ(x.Start.Type()), params, view, end, result, base, lo, args)
}
