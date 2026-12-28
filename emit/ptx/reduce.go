package ptx

import (
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// One thread owns a row in source order. @fastmath also allows the
// columns to be divided across a warp or an entire block.
type rowSchedule uint8

const (
	orderedRow rowSchedule = iota
	warpRow
	blockRow
)

type reduction struct {
	mapArguments
	schedule                  rowSchedule
	indexed                   bool
	finish                    string
	columns                   []ir.Stmt // splittable column-major sum
	batchBody                 []ir.Stmt // direct row-major matrix-vector sum
	decoded                   map[decodedField]string
	packable                  bool // all field offsets repeat within eight rows
	packed                    bool
	lane                      int
	row, col, bound, sum, dst int
	second                    int // second accumulator ID, or zero for one sum (IDs follow slice parameters)
	maxStride                 uint32
	inputs                    map[int]*rowInput
	indices                   map[int]rowIndex
	words                     map[int]string
	regs, fields              int
	upper                     map[string]string
	shiftMax                  map[string]shiftBound
}

func localID(expr ir.Expr) int {
	if p, ok := expr.(*ir.LocalGet); ok {
		return p.LocalID
	}
	return -1
}

func (k *kernel) emitReduction(mod *ir.Module, out *strings.Builder, outer *ir.ForRange, end *ir.SliceLen, schedule rowSchedule) error {
	badShape := fmt.Errorf("expected row sum: initialize to zero, loop over columns, then store the result")
	if schedule != orderedRow {
		badShape = fmt.Errorf("attribute @fastmath: %w", badShape)
	}
	if len(outer.Body) < 3 {
		return badShape
	}
	init, a := outer.Body[0].(*ir.LocalSet)
	loopAt := 1
	second, paired := outer.Body[1].(*ir.LocalSet)
	if paired {
		if schedule != warpRow || len(outer.Body) < 4 {
			return badShape
		}
		loopAt = 2
	}
	inner, b := outer.Body[loopAt].(*ir.ForRange)
	if !a || !b || inner.Parallel || inner.Inclusive || len(inner.Body) == 0 {
		return badShape
	}
	zero, isZero := inner.Start.(*ir.ConstInt)
	length, isLength := inner.End.(*ir.SliceLen)
	if !isZero || zero.Val != 0 || !isLength || zero.Ty.Kind != ir.TypeUsize || k.fn.LocalByID(inner.ItemID).Type.Kind != ir.TypeUsize {
		return fmt.Errorf("expected usize column range 0..slice.len")
	}
	r := &reduction{
		schedule: schedule,
		packable: true,
		row:      outer.ItemID, col: inner.ItemID, bound: localID(length.Slice), sum: init.LocalID, dst: localID(end.Slice),
		inputs: map[int]*rowInput{}, indices: map[int]rowIndex{}, words: map[int]string{},
	}
	k.row, k.grouped = r, r
	params := len(k.fn.Params)
	if r.dst < 0 || r.dst >= params || r.bound < 0 || r.bound >= params || r.bound == r.dst ||
		r.row < params || r.col < params || r.col == r.row || r.sum < params || r.sum == r.row || r.sum == r.col ||
		k.fn.LocalByID(r.sum).Type.Kind != ir.TypeF32 {
		return badShape
	}
	if !positiveZero(init.Val) {
		return badShape
	}
	if paired {
		id := second.LocalID
		if id < params || id == r.sum || id == r.row || id == r.col || k.fn.LocalByID(id).Type.Kind != ir.TypeF32 ||
			!positiveZero(second.Val) || init.Val.Type().Kind != ir.TypeF32 || second.Val.Type().Kind != ir.TypeF32 || len(inner.Body) < 2 {
			return fmt.Errorf("expected two independent f32 sums initialized to zero")
		}
		r.second = id
	}
	r.maxStride = 4
	for _, p := range k.fn.Params {
		t := p.Type
		if t.Kind == ir.TypeF32 && p.ID != r.bound && p.ID != r.dst {
			k.values[p.ID] = k.temp()
			r.addArg("f32", k.values[p.ID], 4)
			continue
		}
		r.addArg("u64", fmt.Sprintf("%%base%d", p.ID), 8)
		if t.Kind != ir.TypeSlice || t.Elem == nil || p.ID == r.dst && (!t.Mutable || t.Elem.Kind != ir.TypeF32) {
			return fmt.Errorf("expected f32 scalars, slices and a []mut f32 output")
		}
		if p.ID == r.dst {
			continue
		}
		if t.Mutable && (t.Elem.Kind == ir.TypeU16 || t.Elem.Kind == ir.TypeU32) {
			return fmt.Errorf("word inputs must be read-only")
		}
		input := &rowInput{kind: t.Elem.Kind}
		switch input.kind {
		case ir.TypeU16:
			input.stride = 2
		case ir.TypeU32:
			input.stride = 4
		default:
			var err error
			input.buffer, err = layout(mod, t)
			if err != nil {
				return err
			}
		}
		r.maxStride = max(r.maxStride, input.stride)
		r.inputs[p.ID] = input
	}
	r.addArg("u32", "%rows", 4)
	r.addArg("u32", "%cols", 4)
	if r.stride() > 4096 {
		return fmt.Errorf("row parameters exceed 4096 bytes")
	}
	if err := r.reduceBody(k, inner.Body); err != nil {
		return err
	}
	if err := r.prepareResult(k, outer.Body[loopAt+1:], inner.Body); err != nil {
		return err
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
	return k.accumulateInto(sum, "%sum", s)
}

func (k *kernel) accumulateInto(sum int, reg string, s *ir.LocalSet) error {
	// Only explicit f32 math.fma has one rounding. The ordinary sum
	// path still rounds the multiplication and addition separately.
	if call, ok := s.Val.(*ir.Call); ok && call.NumericOp == "fma" {
		if k.row == nil || k.row.schedule != orderedRow || s.LocalID != sum || call.IsExtern ||
			call.FuncName != "__kd_num_f32_fma" || call.Ty.Kind != ir.TypeF32 || len(call.Args) != 3 ||
			localID(call.Args[2]) != sum || call.Args[2].Type().Kind != ir.TypeF32 {
			return fmt.Errorf("expected ordered sum = math.fma(a, b, sum)")
		}
		a, err := k.value(call.Args[0])
		if err != nil {
			return err
		}
		b, err := k.value(call.Args[1])
		if err != nil {
			return err
		}
		k.line("fma.rn.f32 %s, %s, %s, %s;", reg, a, b, reg)
		return nil
	}
	add, ok := s.Val.(*ir.Binary)
	if s.LocalID != sum || !ok || add.Op != "+" || localID(add.Left) != sum ||
		add.Left.Type().Kind != ir.TypeF32 || add.Type().Kind != ir.TypeF32 {
		return fmt.Errorf("expected sum = sum + term")
	}
	term, err := k.value(add.Right)
	if err != nil {
		return err
	}
	k.line("add.rn.f32 %s, %s, %s;", reg, reg, term)
	return nil
}

func (r *reduction) reduceBody(k *kernel, body []ir.Stmt) error {
	for i, stmt := range body {
		s, ok := stmt.(*ir.LocalSet)
		if !ok {
			return fmt.Errorf("row loop requires private locals followed by sum = sum + term")
		}
		id := s.LocalID
		if r.second != 0 && i == len(body)-2 {
			if err := k.accumulate(r.sum, s); err != nil {
				return err
			}
			continue
		}
		if i == len(body)-1 {
			if r.second != 0 {
				return k.accumulateInto(r.second, "%sum2", s)
			}
			return k.accumulate(r.sum, s)
		}
		if id < len(k.fn.Params) || id == r.sum || id == r.second || id == r.row || id == r.col || k.values[id] != "" || r.words[id] != "" || r.indices[id] != (rowIndex{}) {
			return fmt.Errorf("row loop only accepts single-assignment temporaries")
		}
		var err error
		switch k.fn.LocalByID(id).Type.Kind {
		case ir.TypeUsize:
			r.indices[id], err = r.index(s.Val)
		case ir.TypeU16:
			r.words[id], err = r.halfWord(k, s.Val)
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

// Only the accumulators and scalar parameters cross the column loop.
// The final map can use extra row-sized buffers. A matrix or column
// vector cannot double as a row buffer because its extent is different.
func (r *reduction) prepareResult(k *kernel, body, columns []ir.Stmt) error {
	result := &kernel{fn: k.fn, index: r.row, floats: k.floats,
		slices: map[int]buffer{r.dst: {stride: 4, writable: true}},
		values: map[int]string{r.sum: "%sum"},
	}
	if r.second != 0 {
		result.values[r.second] = "%sum2"
	}
	for _, p := range k.fn.Params {
		if p.Type.Kind == ir.TypeF32 {
			result.values[p.ID] = k.values[p.ID]
			continue
		}
		if p.ID == r.dst {
			continue
		}
		b := r.inputs[p.ID]
		if b.index.group != 0 {
			continue
		}
		if p.ID == r.bound || b.kind == ir.TypeU16 || b.kind == ir.TypeU32 {
			return fmt.Errorf("unused input %s", p.Name)
		}
		result.slices[p.ID] = b.buffer
		result.line("mad.wide.u32 %%base%d, %%row, %d, %%base%d;", p.ID, b.stride, p.ID)
	}
	// Keep the simple store and its generated code unchanged.
	if r.second == 0 && len(body) == 1 && len(result.slices) == 1 {
		if store, ok := body[0].(*ir.IndexSet); ok && localID(store.Base) == r.dst && localID(store.Index) == r.row &&
			localID(store.Val) == r.sum && store.Val.Type().Kind == ir.TypeF32 {
			r.finish = "    st.global.f32 [%dst], %sum;\n"
			// Reordering is permitted only for fast reductions. Partial
			// outputs cannot carry extra stores or a result transform.
			if r.schedule == warpRow {
				for _, input := range r.inputs {
					if input.index.columnMajor {
						r.columns, r.batchBody = columns, nil
						break
					}
					if !input.index.vector {
						r.batchBody = columns
					}
				}
			}
			return nil
		}
	}
	written := false
	for _, stmt := range body {
		if store, ok := stmt.(*ir.IndexSet); ok && localID(store.Base) == r.dst && localID(store.Index) == r.row {
			written = true
		}
	}
	if !written {
		return fmt.Errorf("expected a store to the current output row")
	}
	result.line("mov.b64 %%base%d, %%dst;", r.dst)
	if err := result.stmts(body); err != nil {
		return fmt.Errorf("row result: %w", err)
	}
	for _, p := range k.fn.Params {
		if b, ok := result.slices[p.ID]; ok && !b.indexed {
			return fmt.Errorf("unused input %s", p.Name)
		}
	}
	r.finish = result.body.String()
	k.floats = result.floats
	return nil
}

func (r *reduction) writeBodyRegisters(k *kernel, out *strings.Builder) {
	fmt.Fprintf(out, "    .reg .b64 %%base<%d>, %%addr<%d>;\n", len(k.fn.Params), len(k.fn.Params))
	if k.floats > 0 {
		fmt.Fprintf(out, "    .reg .f32 %%f<%d>;\n", k.floats)
	}
	if r.regs > 0 {
		fmt.Fprintf(out, "    .reg .b32 %%u<%d>;\n", r.regs)
	}
}

// %wide holds the product of rows and columns.
func (r *reduction) writeSizeGuard(out *strings.Builder) {
	fmt.Fprintf(out, "    setp.gt.u64 %%p, %%wide, %d;\n    @%%p bra kd_end;\n", uint64(math.MaxUint64)/uint64(r.maxStride))
}

func (r *reduction) writeKernel(k *kernel, out *strings.Builder, groups int) {
	r.writeParameters(out, groups)
	threads := 128
	if r.schedule == blockRow {
		threads = 256
	}
	fmt.Fprintf(out, ")\n.reqntid %d, 1, 1\n", threads)
	out.WriteString(`{
    .reg .pred %p;
    .reg .b32 %thread, %lane, %warp, %block, %row, %rows, %j, %cols, %left, %extra;
    .reg .b64 %row64, %wide, %flat, %start, %offset, %dst;
    .reg .f32 %sum, %other;
`)
	r.writeBodyRegisters(k, out)
	if r.second != 0 {
		out.WriteString("    .reg .f32 %sum2;\n")
	}
	if r.schedule == blockRow {
		out.WriteString(`    .reg .b64 %scratch, %partial, %source;
    .shared .align 4 .b8 kd_sums[32];
`)
	}
	if r.indexed {
		out.WriteString(`    .reg .b32 %slots, %banks, %selected, %pitch, %bits;
    .reg .b64 %matrix_ids, %need;
`)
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
	if r.indexed {
		out.WriteString(`    ld.param.u32 %slots, [kd_slots];
    setp.ge.u32 %p, %extra, %slots;
    @%p bra kd_end;
`)
	} else {
		fmt.Fprintf(out, "    setp.ge.u32 %%p, %%extra, %d;\n    @%%p bra kd_end;\n", max(groups, 1))
	}
	if groups > 0 {
		out.WriteString("    mov.u64 %jobs, kd_jobs;\n")
		fmt.Fprintf(out, "    mad.wide.u32 %%task, %%extra, %d, %%jobs;\n", r.stride())
	}
	param := func(i int) string {
		a := r.args[i]
		if groups == 0 {
			return a.name(i)
		}
		return fmt.Sprintf("%%task+%d", a.offset)
	}
	r.writeRowIndex(out)
	fmt.Fprintf(out, `    ld.param.u32 %%rows, [%s];
    cvt.u64.u32 %%wide, %%rows;
    setp.ge.u64 %%p, %%row64, %%wide;
    @%%p bra kd_end;
    cvt.u32.u64 %%row, %%row64;
    ld.param.u32 %%cols, [%s];
    mul.wide.u32 %%wide, %%rows, %%cols;
`, param(len(k.fn.Params)), param(len(k.fn.Params)+1))
	r.writeSizeGuard(out)
	for _, p := range k.fn.Params {
		a := r.args[p.ID]
		fmt.Fprintf(out, "    ld.param.%s %s, [%s];\n", a.kind, a.reg, param(p.ID))
	}
	if r.indexed {
		r.writeIndexedInputs(k, out)
	}
	r.writePaddedBases(out)
	fmt.Fprintf(out, "    mad.wide.u32 %%dst, %%row, 4, %%base%d;\n", r.dst)
	out.WriteString(`    mul.wide.u32 %start, %row, %cols;
    mov.f32 %sum, 0f00000000;
`)
	if r.second != 0 {
		out.WriteString("    mov.f32 %sum2, 0f00000000;\n")
	}
	switch r.schedule {
	case blockRow:
		out.WriteString(`    mov.u64 %scratch, kd_sums;
    mad.wide.u32 %partial, %warp, 4, %scratch;
    mad.wide.u32 %source, %lane, 4, %scratch;
    mov.u32 %j, %thread;
`)
	case orderedRow:
		out.WriteString("    mov.u32 %j, 0;\n")
	case warpRow:
		out.WriteString("    mov.u32 %j, %lane;\n")
	}
	out.WriteString(`    setp.ge.u32 %p, %j, %cols;
    @%p bra kd_reduce;
kd_col:
`)
	r.writeColumns(k, out)
	// All lanes must participate even when the row is empty.
	out.WriteString("kd_reduce:\n")
	switch r.schedule {
	case blockRow:
		writeBlockSum(out)
		out.WriteString(`    setp.ne.u32 %p, %thread, 0;
    @%p bra kd_end;
`)
	case warpRow:
		writeWarpSum(out)
		if r.second != 0 {
			writeWarpSumInto(out, "%sum2")
		}
		out.WriteString(`    setp.ne.u32 %p, %lane, 0;
    @%p bra kd_end;
`)
	}
	out.WriteString(r.finish)
	out.WriteString(`kd_end:
    ret;
}
`)
}

func writeWarpSum(out *strings.Builder) {
	writeWarpSumInto(out, "%sum")
}

func writeWarpSumInto(out *strings.Builder, reg string) {
	for d := 16; d > 0; d >>= 1 {
		fmt.Fprintf(out, "    shfl.sync.down.b32 %%other, %s, %d, 31, 0xffffffff;\n", reg, d)
		fmt.Fprintf(out, "    add.rn.f32 %s, %s, %%other;\n", reg, reg)
	}
}

func (r *reduction) writeRowIndex(out *strings.Builder) {
	// Keep the grid index wide until the row check. Reject dimensions
	// that could overflow a byte offset even with a legal flat index.
	out.WriteString(`    mov.u32 %block, %ctaid.x;
    mov.u32 %thread, %tid.x;
`)
	switch r.schedule {
	case blockRow:
		// All exits before the block sum must be uniform across the CTA.
		out.WriteString(`    shr.u32 %warp, %thread, 5;
    and.b32 %lane, %thread, 31;
    cvt.u64.u32 %row64, %block;
`)
	case orderedRow:
		out.WriteString(`    mul.wide.u32 %row64, %block, 128;
    cvt.u64.u32 %wide, %thread;
    add.u64 %row64, %row64, %wide;
`)
	case warpRow:
		out.WriteString(`    shr.u32 %warp, %thread, 5;
    and.b32 %lane, %thread, 31;
    mul.wide.u32 %row64, %block, 4;
    cvt.u64.u32 %wide, %warp;
    add.u64 %row64, %row64, %wide;
`)
	}
}

func (r *reduction) writeColumns(k *kernel, out *strings.Builder) {
	column := `    cvt.u64.u32 %wide, %j;
    add.u64 %flat, %start, %wide;
` + k.body.String()
	// Dense packed dot products have enough independent arithmetic to
	// overlap a second set of loads. Preserve the original per-lane order.
	// Check distance before every increment, even near MaxUint32.
	if r.schedule == orderedRow {
		out.WriteString(column)
		// The last valid index is at most MaxUint32-1.
		out.WriteString(`    add.u32 %j, %j, 1;
    setp.lt.u32 %p, %j, %cols;
    @%p bra kd_col;
`)
	} else if r.schedule == warpRow && r.second == 0 && r.fields >= 4 {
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
		step := 32
		if r.schedule == blockRow {
			step = 256
		}
		fmt.Fprintf(out, `    sub.u32 %%left, %%cols, %%j;
    setp.le.u32 %%p, %%left, %d;
    @%%p bra kd_reduce;
    add.u32 %%j, %%j, %d;
    bra kd_col;
`, step, step)
	}
}
