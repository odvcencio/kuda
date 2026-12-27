package ptx

import (
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// A warp owns one output row. @fastmath is required because the warp
// tree changes addition order. Each lane still rounds each product and
// sum separately, including intermediate expressions inside the loop.
type reduction struct {
	row, col, bound, sum, dst int
	maxStride                 uint32
	inputs                    map[int]*rowInput
	indices                   map[int]rowIndex
	words                     map[int]string
	regs, fields              int
	upper                     map[string]string
}

func localID(expr ir.Expr) int {
	if p, ok := expr.(*ir.LocalGet); ok {
		return p.LocalID
	}
	return -1
}

func (k *kernel) emitReduction(mod *ir.Module, out *strings.Builder, outer *ir.ForRange, end *ir.SliceLen) error {
	badShape := fmt.Errorf("attribute @fastmath requires a row sum: initialize to zero, loop over columns, then store the sum")
	if len(outer.Body) != 3 {
		return badShape
	}
	init, a := outer.Body[0].(*ir.LocalSet)
	inner, b := outer.Body[1].(*ir.ForRange)
	store, c := outer.Body[2].(*ir.IndexSet)
	if !a || !b || !c || inner.Parallel || inner.Inclusive || len(inner.Body) == 0 {
		return badShape
	}
	zero, isZero := inner.Start.(*ir.ConstInt)
	length, isLength := inner.End.(*ir.SliceLen)
	if !isZero || zero.Val != 0 || !isLength || zero.Ty.Kind != ir.TypeUsize || k.fn.LocalByID(inner.ItemID).Type.Kind != ir.TypeUsize {
		return fmt.Errorf("expected usize column range 0..slice.len")
	}
	r := &reduction{
		row: outer.ItemID, col: inner.ItemID, bound: localID(length.Slice), sum: init.LocalID, dst: localID(end.Slice),
		inputs: map[int]*rowInput{}, indices: map[int]rowIndex{}, words: map[int]string{},
	}
	k.row, k.grouped = r, r
	params := len(k.fn.Params)
	if r.dst < 0 || r.dst >= params || r.bound < 0 || r.bound >= params || r.bound == r.dst ||
		r.row < params || r.col < params || r.col == r.row || r.sum < params || r.sum == r.row || r.sum == r.col ||
		k.fn.LocalByID(r.sum).Type.Kind != ir.TypeF32 ||
		localID(store.Base) != r.dst || localID(store.Index) != r.row || localID(store.Val) != r.sum {
		return badShape
	}
	if !positiveZero(init.Val) {
		return badShape
	}
	r.maxStride = 4
	for _, p := range k.fn.Params {
		t := p.Type
		if t.Kind != ir.TypeSlice || t.Elem == nil || t.Mutable != (p.ID == r.dst) || p.ID == r.dst && t.Elem.Kind != ir.TypeF32 {
			return fmt.Errorf("expected read-only input slices and one []mut f32 output")
		}
		if p.ID == r.dst {
			continue
		}
		input := &rowInput{packed: t.Elem.Kind == ir.TypeU32}
		if input.packed {
			input.stride = 4
		} else {
			var err error
			input.buffer, err = layout(mod, t)
			if err != nil {
				return err
			}
		}
		r.maxStride = max(r.maxStride, input.stride)
		r.inputs[p.ID] = input
	}
	if err := r.reduceBody(k, inner.Body); err != nil {
		return err
	}
	// The ABI has just two dimension arguments. A slice therefore has
	// exactly one inferred extent and cannot serve two different roles.
	for _, p := range k.fn.Params {
		if p.ID == r.dst {
			continue
		}
		if r.inputs[p.ID].index == (rowIndex{}) {
			return fmt.Errorf("unused input %s", p.Name)
		}
	}
	r.writeKernel(k, out, 0)
	return nil
}

func positiveZero(v ir.Expr) bool {
	switch z := v.(type) {
	case *ir.ConstFloat:
		return z.Val == 0 && !math.Signbit(z.Val)
	case *ir.ConstInt:
		return z.Val == 0
	}
	return false
}

// Leave the accumulator unbound until after the loop. Reading it in the
// term or a temporary would create a loop dependency.
func (k *kernel) accumulate(sum int, s *ir.LocalSet) error {
	add, ok := s.Val.(*ir.Binary)
	if s.LocalID != sum || !ok || add.Op != "+" || localID(add.Left) != sum {
		return fmt.Errorf("expected sum = sum + term")
	}
	term, err := k.value(add.Right)
	if err != nil {
		return err
	}
	k.line("add.rn.f32 %%sum, %%sum, %s;", term)
	return nil
}

func (r *reduction) reduceBody(k *kernel, body []ir.Stmt) error {
	for i, stmt := range body {
		s, ok := stmt.(*ir.LocalSet)
		if !ok {
			return fmt.Errorf("row loop requires private locals followed by sum = sum + term")
		}
		id := s.LocalID
		if i == len(body)-1 {
			return k.accumulate(r.sum, s)
		}
		if id < len(k.fn.Params) || id == r.sum || id == r.row || id == r.col || k.values[id] != "" || r.words[id] != "" || r.indices[id] != (rowIndex{}) {
			return fmt.Errorf("row loop only accepts single-assignment temporaries")
		}
		var err error
		switch k.fn.LocalByID(id).Type.Kind {
		case ir.TypeUsize:
			r.indices[id], err = r.index(s.Val)
		case ir.TypeU32:
			r.words[id], err = r.word(k, s.Val)
		case ir.TypeF32:
			k.values[id], err = k.value(s.Val)
		default:
			return fmt.Errorf("unsupported row local type %s", k.fn.LocalByID(id).Type)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Each descriptor has one u64 per input, the output, then two u32 counts.
func (r *reduction) stride() int { return (len(r.inputs) + 2) * 8 }

func (r *reduction) writeKernel(k *kernel, out *strings.Builder, groups int) {
	if groups == 0 {
		for _, p := range k.fn.Params {
			fmt.Fprintf(out, "    .param .u64 kd_arg%d,\n", p.ID)
		}
		out.WriteString("    .param .u32 kd_rows,\n    .param .u32 kd_cols\n")
	} else {
		fmt.Fprintf(out, "    .param .align 8 .b8 kd_jobs[%d]\n", groups*r.stride())
	}
	out.WriteString(`)
.reqntid 128, 1, 1
{
    .reg .pred %p;
    .reg .b32 %thread, %lane, %warp, %block, %row, %rows, %j, %cols, %left, %extra;
    .reg .b64 %row64, %wide, %flat, %start, %offset, %dst;
    .reg .f32 %sum, %other;
`)
	fmt.Fprintf(out, "    .reg .b64 %%base<%d>, %%addr<%d>;\n", len(k.fn.Params), len(k.fn.Params))
	if k.floats > 0 {
		fmt.Fprintf(out, "    .reg .f32 %%f<%d>;\n", k.floats)
	}
	if r.regs > 0 {
		fmt.Fprintf(out, "    .reg .b32 %%u<%d>;\n", r.regs)
	}
	// A grouped launch uses grid.y for independent jobs. Ignore any
	// excess planes before they can read a descriptor or touch memory.
	if groups > 0 {
		out.WriteString("    .reg .b64 %jobs, %task;\n")
	}
	out.WriteString(`
    mov.u32 %thread, %ctaid.z;
    setp.ne.u32 %p, %thread, 0;
    @%p bra kd_end;
    mov.u32 %extra, %ctaid.y;
`)
	fmt.Fprintf(out, "    setp.ge.u32 %%p, %%extra, %d;\n    @%%p bra kd_end;\n", max(groups, 1))
	if groups > 0 {
		out.WriteString("    mov.u64 %jobs, kd_jobs;\n")
		fmt.Fprintf(out, "    mad.wide.u32 %%task, %%extra, %d, %%jobs;\n", r.stride())
	}
	param := func(name string, offset int) string {
		if groups == 0 {
			return name
		}
		return fmt.Sprintf("%%task+%d", offset)
	}
	// Keep the grid index wide until the row check. Reject dimensions
	// that could overflow a byte offset even with a legal flat index.
	fmt.Fprintf(out, `    mov.u32 %%block, %%ctaid.x;
    mov.u32 %%thread, %%tid.x;
    shr.u32 %%warp, %%thread, 5;
    and.b32 %%lane, %%thread, 31;
    mul.wide.u32 %%row64, %%block, 4;
    cvt.u64.u32 %%wide, %%warp;
    add.u64 %%row64, %%row64, %%wide;
    ld.param.u32 %%rows, [%s];
    cvt.u64.u32 %%wide, %%rows;
    setp.ge.u64 %%p, %%row64, %%wide;
    @%%p bra kd_end;
    cvt.u32.u64 %%row, %%row64;
    ld.param.u32 %%cols, [%s];
    mul.wide.u32 %%wide, %%rows, %%cols;
`, param("kd_rows", r.stride()-8), param("kd_cols", r.stride()-4))
	fmt.Fprintf(out, "    setp.gt.u64 %%p, %%wide, %d;\n    @%%p bra kd_end;\n", uint64(math.MaxUint64)/uint64(r.maxStride))
	for _, p := range k.fn.Params {
		arg := param(fmt.Sprintf("kd_arg%d", p.ID), p.ID*8)
		fmt.Fprintf(out, "    ld.param.u64 %%base%d, [%s];\n", p.ID, arg)
	}
	fmt.Fprintf(out, "    mad.wide.u32 %%dst, %%row, 4, %%base%d;\n", r.dst)
	out.WriteString(`    mul.wide.u32 %start, %row, %cols;
    mov.f32 %sum, 0f00000000;
    mov.u32 %j, %lane;
    setp.ge.u32 %p, %j, %cols;
    @%p bra kd_reduce;
kd_col:
`)
	column := `    cvt.u64.u32 %wide, %j;
    add.u64 %flat, %start, %wide;
` + k.body.String()
	// Dense packed dot products have enough independent arithmetic to
	// overlap a second set of loads. Preserve the original per-lane order.
	// Check distance before every increment, even near MaxUint32.
	if r.fields >= 4 {
		out.WriteString(`    sub.u32 %left, %cols, %j;
    setp.le.u32 %p, %left, 32;
    @%p bra kd_tail;
`)
		out.WriteString(column)
		out.WriteString("    add.u32 %j, %j, 32;\n")
		out.WriteString(column)
		out.WriteString(`    setp.le.u32 %p, %left, 64;
    @%p bra kd_reduce;
    add.u32 %j, %j, 32;
    bra kd_col;
kd_tail:
`)
		out.WriteString(column)
	} else {
		out.WriteString(column)
		out.WriteString(`    sub.u32 %left, %cols, %j;
    setp.le.u32 %p, %left, 32;
    @%p bra kd_reduce;
    add.u32 %j, %j, 32;
    bra kd_col;
`)
	}
	// All lanes must participate even when the row is empty.
	out.WriteString("kd_reduce:\n")
	writeWarpSum(out)
	out.WriteString(`    setp.ne.u32 %p, %lane, 0;
    @%p bra kd_end;
    st.global.f32 [%dst], %sum;
kd_end:
    ret;
}
`)
}

func writeWarpSum(out *strings.Builder) {
	for d := 16; d > 0; d >>= 1 {
		fmt.Fprintf(out, "    shfl.sync.down.b32 %%other, %%sum, %d, 31, 0xffffffff;\n", d)
		out.WriteString("    add.rn.f32 %sum, %sum, %other;\n")
	}
}
