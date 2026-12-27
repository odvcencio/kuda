package ptx

import (
	"math"
	"math/bits"

	"github.com/odvcencio/kuda/ir"
)

// A centered field has the form (((word >> shift) & mask) as f32) - zero.
// Keep the field at its original position within a half-word. Setting the
// exponent to 23-pos gives each mantissa bit at pos a value of exactly one.
// Subtracting the same power of two plus the zero point then gives the
// original integer difference with no rounding, including +0.
type centeredField struct {
	word                   ir.Expr
	high                   bool
	mask, exponent, offset uint32
}

func (r *reduction) matchCentered(x *ir.Binary) (centeredField, bool) {
	if x.Op != "-" {
		return centeredField{}, false
	}
	cast, ok := x.Left.(*ir.Cast)
	if !ok || cast.Type().Kind != ir.TypeF32 {
		return centeredField{}, false
	}
	and, ok := cast.Src.(*ir.Binary)
	if !ok || and.Op != "&" || and.Type().Kind != ir.TypeU32 {
		return centeredField{}, false
	}
	c, ok := and.Right.(*ir.ConstInt)
	if !ok || c.Ty.Kind != ir.TypeU32 || c.Val == 0 || c.Val > math.MaxUint16 || c.Val&(c.Val+1) != 0 {
		return centeredField{}, false
	}
	zero, ok := x.Right.(*ir.ConstFloat)
	if !ok || zero.Ty.Kind != ir.TypeF32 || zero.Val != float64((c.Val+1)/2) {
		return centeredField{}, false
	}
	word := and.Left
	var shift uint32
	if shr, ok := word.(*ir.Binary); ok && shr.Op == ">>" {
		if shr.Ty.Kind != ir.TypeU32 || shr.Right == nil || shr.Right.Type().Kind != ir.TypeU32 {
			return centeredField{}, false
		}
		if n, ok := shr.Right.(*ir.ConstInt); ok && n.Val < 32 {
			shift = uint32(n.Val)
		} else if bound := r.shiftMax[r.words[localID(shr.Right)]]; bound.exact {
			shift = bound.max
		} else {
			return centeredField{}, false
		}
		word = shr.Left
	}
	pos := shift % 16
	if int(pos)+bits.Len32(uint32(c.Val)) > 16 {
		return centeredField{}, false
	}
	exponent := math.Float32bits(float32(uint32(1) << (23 - pos)))
	return centeredField{word, shift >= 16, uint32(c.Val) << pos, exponent, exponent + (uint32(zero.Val) << pos)}, true
}

// A repeated term may share a decoded field only when the source
// register, mask, binary exponent and centering constant all match.
type decodedField struct {
	src                    string
	mask, exponent, offset uint32
}

func (r *reduction) unpack(k *kernel, f centeredField) (string, error) {
	src, err := r.word(k, f.word)
	if err != nil {
		return "", err
	}
	if f.high {
		if r.upper == nil {
			r.upper = map[string]string{}
		}
		if r.upper[src] == "" {
			r.upper[src] = r.temp()
			k.line("shr.u32 %s, %s, 16;", r.upper[src], src)
		}
		src = r.upper[src]
	}
	key := decodedField{src, f.mask, f.exponent, f.offset}
	if value := r.decoded[key]; value != "" {
		return value, nil
	}
	r.fields++
	raw, tmp, dst := r.temp(), k.temp(), k.temp()
	k.line("and.b32 %s, %s, %d;", raw, src, f.mask)
	k.line("or.b32 %s, %s, 0x%08X;", raw, raw, f.exponent)
	k.line("mov.b32 %s, %s;", tmp, raw)
	k.line("sub.rn.f32 %s, %s, 0f%08X;", dst, tmp, f.offset)
	if r.decoded != nil {
		r.decoded[key] = dst
	}
	return dst, nil
}
