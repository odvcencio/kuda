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
// device counters. Unsigned add, subtract and low multiply wrap modulo 2^32.
func (k *kernel) wordValue(e ir.Expr) (string, error) {
	if e == nil || e.Type().Kind != ir.TypeU32 {
		return "", fmt.Errorf("expected a u32 expression, got %T", e)
	}
	switch x := e.(type) {
	case *ir.LocalGet:
		return k.localValue(x)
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
		// The optimizer rewrites multiplication by unsigned powers of
		// two as a left shift. Keep counts within the word width.
		if x.Op == "<<" {
			n, ok := x.Right.(*ir.ConstInt)
			if !ok || n.Ty.Kind != ir.TypeU32 || n.Val >= 32 {
				return "", fmt.Errorf("expected a constant u32 left shift in 0..31")
			}
			a, err := k.wordValue(x.Left)
			if err != nil {
				return "", err
			}
			dst := k.wordTemp()
			k.line("shl.b32 %s, %s, %d;", dst, a, n.Val)
			return dst, nil
		}
		op := map[string]string{
			"&": "and.b32", "|": "or.b32", "^": "xor.b32",
			"+": "add.u32", "-": "sub.u32", "*": "mul.lo.u32",
		}[x.Op]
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
		k.line("%s %s, %s, %s;", op, dst, a, b)
		return dst, nil
	}
	return "", fmt.Errorf("unsupported u32 expression %T", e)
}
