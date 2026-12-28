package ptx

import (
	"fmt"
	"math"
	"math/bits"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Each input is a column vector, a flat matrix, or one value
// per power-of-two group of matrix elements. One index per argument
// makes both its required length and load reuse unambiguous.
type rowIndex struct {
	vector, columnMajor, padded bool
	group                       uint32
}

type rowInput struct {
	buffer
	kind   ir.TypeKind
	index  rowIndex
	loaded map[uint32]string
}

// A suffixed constant retains its own integer type, even when the
// enclosing expression is usize or u32. Reject values that would
// truncate in their declared type or in the emitted u32 operation.
func wordLiteral(c *ir.ConstInt) bool {
	if c == nil || c.Val > math.MaxUint32 {
		return false
	}
	switch c.Ty.EffectiveKind() {
	case ir.TypeU8:
		return c.Val <= math.MaxUint8
	case ir.TypeI8:
		return c.Val <= math.MaxInt8
	case ir.TypeU16:
		return c.Val <= math.MaxUint16
	case ir.TypeI16:
		return c.Val <= math.MaxInt16
	case ir.TypeI32:
		return c.Val <= math.MaxInt32
	case ir.TypeU32, ir.TypeU64, ir.TypeUsize, ir.TypeI64, ir.TypeIsize:
		return true
	}
	return false
}

// Match row * ((x.len + g - 1) / g) + j / g with the padding
// written as one literal. A partial group ends at the row boundary.
func (r *reduction) paddedGroup(pitch, col ir.Expr) (uint32, bool) {
	div, ok := col.(*ir.Binary)
	if !ok || div.Op != "/" || div.Ty.Kind != ir.TypeUsize || localID(div.Left) != r.col || div.Left.Type().Kind != ir.TypeUsize {
		return 0, false
	}
	g, ok := div.Right.(*ir.ConstInt)
	if !ok || !wordLiteral(g) || g.Val < 2 || g.Val&(g.Val-1) != 0 {
		return 0, false
	}
	ceil, ok := pitch.(*ir.Binary)
	if !ok || ceil.Op != "/" || ceil.Ty.Kind != ir.TypeUsize {
		return 0, false
	}
	d, ok := ceil.Right.(*ir.ConstInt)
	if !ok || !wordLiteral(d) || d.Val != g.Val {
		return 0, false
	}
	add, ok := ceil.Left.(*ir.Binary)
	if !ok || add.Op != "+" || add.Ty.Kind != ir.TypeUsize {
		return 0, false
	}
	pad, ok := add.Right.(*ir.ConstInt)
	if !ok || !wordLiteral(pad) || pad.Val != g.Val-1 {
		return 0, false
	}
	n, ok := add.Left.(*ir.SliceLen)
	return uint32(g.Val), ok && localID(n.Slice) == r.bound
}

// Widen before rounding up. Even at MaxUint32 columns the number
// of groups fits in a word. It never exceeds the guarded row length.
func (idx rowIndex) writePitch(out *strings.Builder, reg string) {
	fmt.Fprintf(out, "    cvt.u64.u32 %s, %%cols;\n    add.u64 %s, %s, %d;\n    shr.u64 %s, %s, %d;\n", reg, reg, reg, idx.group-1, reg, reg, bits.TrailingZeros32(idx.group))
}

func (r *reduction) writePaddedBases(out *strings.Builder) {
	for id := range r.args {
		in := r.inputs[id]
		if in == nil || !in.index.padded {
			continue
		}
		in.index.writePitch(out, "%offset")
		fmt.Fprintf(out, `    mul.lo.u64 %%offset, %%row64, %%offset;
    mul.lo.u64 %%offset, %%offset, %d;
    add.u64 %%base%d, %%base%d, %%offset;
`, in.stride, id, id)
	}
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
			if ok && mul.Op == "*" && mul.Ty.Kind == ir.TypeUsize {
				if localID(mul.Left) == r.row && mul.Left.Type().Kind == ir.TypeUsize {
					if g, ok := r.paddedGroup(mul.Right, b.Right); ok {
						return rowIndex{padded: true, group: g}, nil
					}
				}
				length, ok := mul.Right.(*ir.SliceLen)
				if !ok {
					break
				}
				if localID(mul.Left) == r.row && localID(length.Slice) == r.bound && localID(b.Right) == r.col {
					return rowIndex{group: 1}, nil
				}
				if localID(mul.Left) == r.col && localID(length.Slice) == r.dst && localID(b.Right) == r.row {
					return rowIndex{columnMajor: true, group: 1}, nil
				}
			}
		case "/":
			d, ok := b.Right.(*ir.ConstInt)
			if ok && wordLiteral(d) && b.Left != nil && b.Left.Type().Kind == ir.TypeUsize &&
				d.Val > 0 && d.Val&(d.Val-1) == 0 {
				if base, err := r.index(b.Left); err == nil && !base.vector && base.group == 1 {
					base.group = uint32(d.Val)
					return base, nil
				}
			}
		}
	}
	return rowIndex{}, fmt.Errorf("expected column, row * vector.len + column, or column * output.len + row")
}

func (r *reduction) load(k *kernel, x *ir.IndexGet, field string) (string, error) {
	id := localID(x.Base)
	b := r.inputs[id]
	if b == nil || b.writable {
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
		if idx.padded {
			// The unrolled warp loop keeps %left live across two terms.
			group := r.temp()
			k.line("shr.u32 %s, %%j, %d;", group, bits.TrailingZeros32(idx.group))
			k.line("mad.wide.u32 %%addr%d, %s, %d, %%base%d;", id, group, b.stride, id)
		} else if idx.vector {
			k.line("mad.wide.u32 %%addr%d, %%j, %d, %%base%d;", id, b.stride, id)
		} else {
			src := "%flat"
			if idx.columnMajor {
				// The launch guard covers rows * columns * stride. Widen
				// before multiplying so large matrices never wrap.
				k.line("mul.wide.u32 %%offset, %%j, %%rows;")
				k.line("add.u64 %%offset, %%offset, %%row64;")
				src = "%offset"
			}
			if idx.group > 1 {
				k.line("shr.u64 %%offset, %s, %d;", src, bits.TrailingZeros32(idx.group))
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

type shiftBound struct {
	max   uint32
	exact bool // constant for the current packed lane
}

// Track proven upper bounds only for words usable as shift counts. Keep
// the proof on the register so it survives single-assignment local names.
func (r *reduction) boundShift(reg string, upper uint64, exact bool) {
	if upper < 32 {
		if r.shiftMax == nil {
			r.shiftMax = make(map[string]shiftBound)
		}
		r.shiftMax[reg] = shiftBound{uint32(upper), exact}
	}
}

// Converting a flat index modulo a small power of two to u32 only needs
// the low bits. Preserve the full 64-bit index for addressing the word.
func (r *reduction) fieldIndex(k *kernel, mod *ir.Binary) (string, error) {
	n, ok := mod.Right.(*ir.ConstInt)
	if mod.Ty.Kind != ir.TypeUsize || !ok || !wordLiteral(n) || n.Val < 1 || n.Val > 32 || n.Val&(n.Val-1) != 0 ||
		mod.Left == nil || mod.Left.Type().Kind != ir.TypeUsize {
		return "", fmt.Errorf("expected matrix index modulo a power of two from 1 through 32")
	}
	idx, err := r.index(mod.Left)
	if err != nil || idx.group != 1 {
		return "", fmt.Errorf("expected a column or ungrouped matrix index for the field offset")
	}
	if idx.vector {
		r.packable = false
		reg := r.temp()
		k.line("and.b32 %s, %%j, %d;", reg, n.Val-1)
		r.boundShift(reg, n.Val-1, false)
		return reg, nil
	}
	if !idx.columnMajor || n.Val > 8 {
		r.packable = false
	}
	if r.packed {
		// Both the start of a column and this thread's first row are
		// multiples of eight. Each field is constant within its lane.
		reg := r.temp()
		value := uint64(r.lane) % n.Val
		k.line("mov.u32 %s, %d;", reg, value)
		r.boundShift(reg, value, true)
		return reg, nil
	}
	src := "%flat"
	if idx.columnMajor {
		k.line("mul.wide.u32 %%offset, %%j, %%rows;")
		k.line("add.u64 %%offset, %%offset, %%row64;")
		src = "%offset"
	}
	reg := r.temp()
	k.line("cvt.u32.u64 %s, %s;", reg, src)
	k.line("and.b32 %s, %s, %d;", reg, reg, n.Val-1)
	r.boundShift(reg, n.Val-1, false)
	return reg, nil
}

// PTX and the other targets need not agree on an out-of-range shift.
// Accept a computed shift only when every possible count fits in 0..31.
func (r *reduction) word(k *kernel, e ir.Expr) (string, error) {
	if e == nil || e.Type().Kind != ir.TypeU32 {
		return "", fmt.Errorf("expected u32 word")
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		// The optimizer can fold a masked field (e.g. q & 0) into a literal.
		if !wordLiteral(x) {
			return "", fmt.Errorf("expected u32 literal")
		}
		dst := r.temp()
		k.line("mov.u32 %s, %d;", dst, x.Val)
		r.boundShift(dst, x.Val, true)
		return dst, nil
	case *ir.Cast:
		if mod, ok := x.Src.(*ir.Binary); ok && mod.Op == "%" {
			return r.fieldIndex(k, mod)
		}
		return r.halfWord(k, x.Src)
	case *ir.LocalGet:
		if reg := r.words[x.LocalID]; reg != "" && k.fn.LocalByID(x.LocalID).Type.Kind == ir.TypeU32 {
			return reg, nil
		}
	case *ir.IndexGet:
		return r.load(k, x, "")
	case *ir.Binary:
		op := map[string]string{"&": "and.b32", ">>": "shr.u32", "<<": "shl.b32", "*": "mul.lo.u32"}[x.Op]
		if op == "" {
			break
		}
		left, right := x.Left, x.Right
		if _, literal := left.(*ir.ConstInt); literal && (x.Op == "*" || x.Op == "&") {
			if _, both := right.(*ir.ConstInt); !both {
				left, right = right, left
			}
		}
		src, err := r.word(k, left)
		if err != nil {
			return "", err
		}
		amount, ok := right.(*ir.ConstInt)
		if !ok && (x.Op == "<<" || x.Op == ">>") {
			count, err := r.word(k, right)
			if err != nil {
				return "", err
			}
			if _, known := r.shiftMax[count]; !known {
				return "", fmt.Errorf("unbounded u32 shift count")
			}
			dst := r.temp()
			k.line("%s %s, %s, %s;", op, dst, src, count)
			return dst, nil
		}
		if !ok || !wordLiteral(amount) || (x.Op == ">>" || x.Op == "<<") && amount.Val >= 32 {
			return "", fmt.Errorf("expected constant u32 mask, multiplier or shift below 32")
		}
		dst := r.temp()
		k.line("%s %s, %s, %d;", op, dst, src, amount.Val)
		if x.Op == "&" {
			r.boundShift(dst, amount.Val, amount.Val == 0)
		}
		if bound, ok := r.shiftMax[src]; ok {
			// Multiplication by a power of two becomes a shift in optimized MIR.
			switch x.Op {
			case "*":
				r.boundShift(dst, uint64(bound.max)*amount.Val, bound.exact)
			case "<<":
				r.boundShift(dst, uint64(bound.max)<<amount.Val, bound.exact)
			}
		}
		return dst, nil
	}
	return "", fmt.Errorf("unsupported u32 expression %T in row reduction", e)
}
