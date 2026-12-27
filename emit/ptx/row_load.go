package ptx

import (
	"fmt"
	"math"
	"math/bits"

	"github.com/odvcencio/kuda/ir"
)

// Each input is a column vector, a flat row-major matrix, or one value
// per power-of-two group of matrix elements. One index per argument
// makes both its required length and load reuse unambiguous.
type rowIndex struct {
	vector bool
	group  uint32
}

type rowInput struct {
	buffer
	kind   ir.TypeKind
	index  rowIndex
	loaded map[uint32]string
}

func (r *reduction) index(e ir.Expr) (rowIndex, error) {
	if id := localID(e); id == r.col {
		return rowIndex{vector: true, group: 1}, nil
	} else if v := r.indices[id]; v.group > 0 {
		return v, nil
	}
	if b, ok := e.(*ir.Binary); ok && b.Ty.Kind == ir.TypeUsize {
		switch b.Op {
		case "+":
			mul, ok := b.Left.(*ir.Binary)
			if ok && mul.Op == "*" && localID(mul.Left) == r.row && localID(b.Right) == r.col {
				if length, ok := mul.Right.(*ir.SliceLen); ok && localID(length.Slice) == r.bound {
					return rowIndex{group: 1}, nil
				}
			}
		case "/":
			d, ok := b.Right.(*ir.ConstInt)
			if ok && d.Val > 0 && d.Val <= math.MaxUint32 && d.Val&(d.Val-1) == 0 {
				if base, err := r.index(b.Left); err == nil && !base.vector && base.group == 1 {
					return rowIndex{group: uint32(d.Val)}, nil
				}
			}
		}
	}
	return rowIndex{}, fmt.Errorf("expected column or row * vector.len + column, optionally divided by a power of two")
}

func (r *reduction) load(k *kernel, x *ir.IndexGet, field string) (string, error) {
	id := localID(x.Base)
	b := r.inputs[id]
	if b == nil {
		return "", fmt.Errorf("row loads require read-only slice parameters")
	}
	if x.Ty.Kind != b.kind {
		return "", fmt.Errorf("row load type differs from its slice element")
	}
	idx, err := r.index(x.Index)
	if err != nil {
		return "", err
	}
	if id == r.bound && !idx.vector || b.index.group != 0 && idx != b.index {
		return "", fmt.Errorf("inconsistent row indexing for %s", k.fn.LocalByID(id).Name)
	}
	if b.index.group == 0 {
		b.index = idx
		b.loaded = map[uint32]string{}
		if idx.vector {
			k.line("mad.wide.u32 %%addr%d, %%j, %d, %%base%d;", id, b.stride, id)
		} else {
			src := "%flat"
			if idx.group > 1 {
				k.line("shr.u64 %%offset, %%flat, %d;", bits.TrailingZeros32(idx.group))
				src = "%offset"
			}
			k.line("mul.lo.u64 %%offset, %s, %d;", src, b.stride)
			k.line("add.u64 %%addr%d, %%base%d, %%offset;", id, id)
		}
	}
	var offset uint32
	switch {
	case b.record != nil:
		found := false
		for _, f := range b.record.Fields {
			if f.Name == field {
				offset, found = f.Offset, true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("expected a named f32 field of an indexed record")
		}
	case field != "":
		return "", fmt.Errorf("invalid scalar row load")
	}
	if reg := b.loaded[offset]; reg != "" {
		return reg, nil
	}
	switch {
	case b.kind == ir.TypeU16 || b.kind == ir.TypeU32:
		// A narrow unsigned load into a 32-bit register zero-extends.
		// Reading just the addressed half avoids touching the next row.
		b.loaded[0] = r.temp()
		k.line("ld.global.u%d %s, [%%addr%d];", 8*b.stride, b.loaded[0], id)
	case b.stride%16 == 0:
		// The launch contract requires 16-byte alignment for records
		// with a 16-byte multiple stride. No read crosses an element.
		at := offset &^ 15
		for i := at; i < at+16; i += 4 {
			b.loaded[i] = k.temp()
		}
		k.line("ld.global.v4.f32 {%s, %s, %s, %s}, [%%addr%d+%d];", b.loaded[at], b.loaded[at+4], b.loaded[at+8], b.loaded[at+12], id, at)
	default:
		b.loaded[offset] = k.temp()
		k.line("ld.global.f32 %s, [%%addr%d+%d];", b.loaded[offset], id, offset)
	}
	return b.loaded[offset], nil
}

func (r *reduction) temp() string {
	reg := fmt.Sprintf("%%u%d", r.regs)
	r.regs++
	return reg
}

// Half words can be loaded, saved in a local and widened. Arithmetic
// happens only after an explicit conversion to u32.
func (r *reduction) halfWord(k *kernel, e ir.Expr) (string, error) {
	if e == nil || e.Type().Kind != ir.TypeU16 {
		return "", fmt.Errorf("expected u16 element")
	}
	switch x := e.(type) {
	case *ir.IndexGet:
		return r.load(k, x, "")
	case *ir.LocalGet:
		if reg := r.words[x.LocalID]; reg != "" && k.fn.LocalByID(x.LocalID).Type.Kind == ir.TypeU16 {
			return reg, nil
		}
	}
	return "", fmt.Errorf("expected u16 row load or local")
}

// Reject out-of-range shifts instead of relying on PTX and host
// languages to agree on them.
func (r *reduction) word(k *kernel, e ir.Expr) (string, error) {
	if e == nil || e.Type().Kind != ir.TypeU32 {
		return "", fmt.Errorf("expected u32 word")
	}
	switch x := e.(type) {
	case *ir.Cast:
		return r.halfWord(k, x.Src)
	case *ir.LocalGet:
		if reg := r.words[x.LocalID]; reg != "" && k.fn.LocalByID(x.LocalID).Type.Kind == ir.TypeU32 {
			return reg, nil
		}
	case *ir.IndexGet:
		return r.load(k, x, "")
	case *ir.Binary:
		amount, ok := x.Right.(*ir.ConstInt)
		if !ok || !amount.Ty.IsInteger() || amount.Val > math.MaxUint32 || (x.Op == ">>" || x.Op == "<<") && amount.Val >= 32 {
			return "", fmt.Errorf("expected constant u32 mask or shift below 32")
		}
		op := map[string]string{"&": "and.b32", ">>": "shr.u32", "<<": "shl.b32"}[x.Op]
		if op != "" {
			src, err := r.word(k, x.Left)
			if err != nil {
				return "", err
			}
			dst := r.temp()
			k.line("%s %s, %s, %d;", op, dst, src, amount.Val)
			return dst, nil
		}
	}
	return "", fmt.Errorf("unsupported u32 expression %T in row reduction", e)
}
