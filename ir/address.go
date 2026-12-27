package ir

// Addressable reports whether an expression denotes existing storage.
func Addressable(e Expr) bool {
	switch v := e.(type) {
	case *LocalGet, *GlobalGet:
		return true
	case *Unary:
		return v.Op == "*"
	case *FieldGet:
		t := v.Base.Type().Kind
		return t == TypeRef || t == TypePtr || Addressable(v.Base)
	case *IndexGet:
		return v.Base.Type().Kind == TypeSlice || Addressable(v.Base)
	}
	return false
}
