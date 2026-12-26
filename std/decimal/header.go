package decimal

import _ "embed"

//go:embed kuda_decimal.h
var kudaDecimalHeader string

// C23Header returns the embedded zero-alloc C23 companion header (`kuda_decimal.h`).
func C23Header() string {
	return kudaDecimalHeader
}
