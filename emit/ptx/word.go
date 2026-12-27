package ptx

import (
	"fmt"
	"math"

	"github.com/odvcencio/kuda/ir"
)

func (k *kernel) wordTemp() string {
	reg := fmt.Sprintf("%%word%d", k.wordRegs)
	k.wordRegs++
	return reg
}

// Elementwise transfers preserve all 32 bits, including packed weights and
// device counters. Only bit operations without overflow checks are accepted.
func (k *kernel) wordValue(e ir.Expr) (string, error) {
	if e == nil || e.Type().Kind != ir.TypeU32 {
		return "", fmt.Errorf("expected a u32 expression, got %T", e)
	}
	switch x := e.(type) {
	case *ir.LocalGet:
		if v := k.values[x.LocalID]; v != "" {
			return v, nil
		}
	case *ir.ConstInt:
		if x.Val > math.MaxUint32 {
			return "", fmt.Errorf("u32 constant is out of range")
		}
		dst := k.wordTemp()
		k.line("mov.u32 %s, %d;", dst, x.Val)
		return dst, nil
	case *ir.IndexGet:
		if !k.slices[localID(x.Base)].word {
			return "", fmt.Errorf("expected a u32 slice")
		}
		addr, err := k.address(x.Base, x.Index, "", false)
		if err != nil {
			return "", err
		}
		dst := k.wordTemp()
		k.line("ld.global.u32 %s, %s;", dst, addr)
		return dst, nil
	case *ir.Binary:
		op := map[string]string{"&": "and", "|": "or", "^": "xor"}[x.Op]
		if op == "" {
			return "", fmt.Errorf("unsupported u32 operator %q", x.Op)
		}
		a, err := k.wordValue(x.Left)
		if err != nil {
			return "", err
		}
		b, err := k.wordValue(x.Right)
		if err != nil {
			return "", err
		}
		dst := k.wordTemp()
		k.line("%s.b32 %s, %s, %s;", op, dst, a, b)
		return dst, nil
	}
	return "", fmt.Errorf("unsupported u32 expression %T", e)
}
