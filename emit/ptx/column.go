package ptx

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Each warp reads 32 or 256 adjacent rows of a column. The warps in
// the block take different columns, then combine their sums by row.
// Plane p owns columns (W*p + warp) mod (W*grid.y) and writes one
// contiguous row of the [grid.y][rows] partials matrix. A short tile
// uses W=4 with a single plane. Split entries use W=8.
type columnParts struct {
	*reduction
	loop  *kernel
	short bool
}

// A group of eight adjacent rows may share a word, scale or vector
// element only if every matrix index is constant across that group.
func (r *reduction) canPackColumns() bool {
	if !r.packable {
		return false
	}
	for _, input := range r.inputs {
		idx := input.index
		if !idx.vector && (!idx.columnMajor || idx.group < 8) {
			return false
		}
	}
	return true
}

// Keep register numbers and cached loads across copies of a term. Each
// expansion owns its local values. Scalar parameters keep the register
// numbers assigned by the ordinary row entry.
func (r *reduction) newRepeatedLoop(k *kernel) *kernel {
	v := &reduction{
		mapArguments: r.mapArguments, schedule: r.schedule, maxStride: r.maxStride,
		row: r.row, col: r.col, bound: r.bound, sum: r.sum, dst: r.dst,
		inputs: map[int]*rowInput{}, indices: map[int]rowIndex{}, words: map[int]string{},
	}
	for id, in := range r.inputs {
		v.inputs[id] = &rowInput{buffer: in.buffer, kind: in.kind}
	}
	body := &kernel{mod: k.mod, fn: k.fn, row: v, values: map[int]string{}}
	for _, p := range k.fn.Params {
		if p.Type.Kind == ir.TypeF32 {
			body.values[p.ID] = body.temp()
		}
	}

	return body
}

func (v *reduction) repeatTerm(body *kernel, columns []ir.Stmt, lane int) error {
	clear(v.words)
	clear(v.indices)
	for id := range body.values {
		if id >= len(body.fn.Params) {
			delete(body.values, id)
		}
	}
	body.line("mov.f32 %%sum, %%acc%d;", lane)
	if err := v.reduceBody(body, columns); err != nil {
		return err
	}
	body.line("mov.f32 %%acc%d, %%sum;", lane)

	return nil
}

// Lower eight copies of the already validated column expression.
func (r *reduction) packColumns(k *kernel) (*columnParts, error) {
	body := r.newRepeatedLoop(k)
	v := body.row
	v.packed = true
	for lane := range 8 {
		v.lane = lane
		if err := v.repeatTerm(body, r.columns, lane); err != nil {
			return nil, err
		}
	}
	return &columnParts{reduction: v, loop: body}, nil
}

func (r *columnParts) writeKernel(_ *kernel, out *strings.Builder, _ int) {
	width := 1
	if r.packed {
		width = 8
	}
	warps, maxParts := 8, 256
	if r.short {
		warps, maxParts = 4, 1
	}
	planeBytes := warps * 32 * 4
	r.writeParameters(out, 0)
	fmt.Fprintf(out, ")\n.reqntid %d, 1, 1\n", warps*32)
	out.WriteString(`{
    .reg .pred %p, %skip;
    .reg .b32 %thread, %warp, %lane, %block, %row, %rows, %cols, %j, %left;
    .reg .b32 %job, %part, %parts, %step;
    .reg .b64 %row64, %wide, %flat, %start, %offset, %dst, %scratch, %sharedAddr;
    .reg .f32 %sum, %other;
`)
	fmt.Fprintf(out, "    .reg .f32 %%acc<%d>;\n    .shared .align 4 .b8 kd_sums[%d];\n", width, width*planeBytes)
	r.writeBodyRegisters(r.loop, out)
	out.WriteString(`
    mov.u32 %job, %ctaid.z;
    mov.u32 %parts, %nctaid.y;
`)
	fmt.Fprintf(out, "    setp.gt.u32 %%p, %%parts, %d;\n    @%%p bra kd_end;\n", maxParts)
	r.loadParameters(out, 0)
	if r.packed {
		out.WriteString("    and.b32 %left, %rows, 7;\n    setp.ne.u32 %p, %left, 0;\n    @%p bra kd_end;\n")
	}
	out.WriteString("    mul.wide.u32 %wide, %rows, %cols;\n")
	r.writeSizeGuard(out)
	out.WriteString(`    mov.u32 %part, %ctaid.y;
    mov.u32 %thread, %tid.x;
    and.b32 %lane, %thread, 31;
    shr.u32 %warp, %thread, 5;
    mov.u32 %block, %ctaid.x;
`)
	fmt.Fprintf(out, "    mul.wide.u32 %%wide, %%lane, %d;\n    mad.wide.u32 %%row64, %%block, %d, %%wide;\n", width, 32*width)
	for i := range width {
		fmt.Fprintf(out, "    mov.f32 %%acc%d, 0f00000000;\n", i)
	}
	out.WriteString(`    cvt.u64.u32 %wide, %rows;
    setp.ge.u64 %skip, %row64, %wide;
    @%skip bra kd_reduce;
    cvt.u32.u64 %row, %row64;
    mul.wide.u32 %start, %row, %cols;
`)
	r.writePaddedBases(out)
	if r.short {
		// Four independent sums start at columns 0..3. No partial
		// buffer or final launch is needed for short column ranges.
		out.WriteString("    mov.u32 %j, %warp;\n    mov.u32 %step, 4;\n")
	} else {
		out.WriteString("    mad.lo.u32 %j, %part, 8, %warp;\n    shl.b32 %step, %parts, 3;\n")
	}
	out.WriteString(`    setp.ge.u32 %p, %j, %cols;
    @%p bra kd_reduce;
kd_col:
    cvt.u64.u32 %wide, %j;
    add.u64 %flat, %start, %wide;
`)
	if !r.packed {
		out.WriteString("    mov.f32 %sum, %acc0;\n")
	}
	out.WriteString(r.loop.body.String())
	if !r.packed {
		out.WriteString("    mov.f32 %acc0, %sum;\n")
	}
	// Tail lanes contribute zero and join the same barrier.
	out.WriteString(`    sub.u32 %left, %cols, %j;
    setp.le.u32 %p, %left, %step;
    @%p bra kd_reduce;
    add.u32 %j, %j, %step;
    bra kd_col;
kd_reduce:
    mov.u64 %scratch, kd_sums;
    mad.wide.u32 %sharedAddr, %thread, 4, %scratch;
`)
	for i := range width {
		fmt.Fprintf(out, "    st.shared.f32 [%%sharedAddr+%d], %%acc%d;\n", planeBytes*i, i)
	}
	out.WriteString(`    bar.sync 0;
    setp.ne.u32 %p, %warp, 0;
    @%p bra kd_end;
    @%skip bra kd_end;
`)
	for i := range width {
		for warp := 1; warp < warps; warp++ {
			fmt.Fprintf(out, "    ld.shared.f32 %%other, [%%sharedAddr+%d];\n    add.rn.f32 %%acc%d, %%acc%d, %%other;\n", planeBytes*i+warp*128, i, i)
		}
	}
	fmt.Fprintf(out, `    mad.wide.u32 %%wide, %%part, %%rows, %%row64;
    shl.b64 %%wide, %%wide, 2;
    add.u64 %%dst, %%base%d, %%wide;
`, r.dst)
	// A caller can pass any f32-aligned view. Use two contiguous
	// stores when the view also meets the vector alignment.
	if r.packed {
		out.WriteString(`    and.b64 %wide, %dst, 15;
    setp.ne.u64 %p, %wide, 0;
    @%p bra kd_scalar;
    st.global.v4.f32 [%dst], {%acc0, %acc1, %acc2, %acc3};
    st.global.v4.f32 [%dst+16], {%acc4, %acc5, %acc6, %acc7};
    bra kd_end;
kd_scalar:
`)
	}
	for i := range width {
		fmt.Fprintf(out, "    st.global.f32 [%%dst+%d], %%acc%d;\n", 4*i, i)
	}
	out.WriteString("kd_end:\n    ret;\n}\n")
}

type columnFinish struct{ mapArguments }

func newColumnFinish() *columnFinish {
	p := &columnFinish{}
	p.addArg("u64", "%in", 8)
	p.addArg("u64", "%out", 8)
	p.addArg("u32", "%rows", 4)
	p.addArg("u32", "%parts", 4)
	return p
}

func (p *columnFinish) writeKernel(_ *kernel, out *strings.Builder, _ int) {
	p.writeParameters(out, 0)
	out.WriteString(`)
.reqntid 128, 1, 1
{
    .reg .pred %p;
    .reg .b32 %job, %block, %thread, %rows, %parts;
    .reg .b64 %in, %out, %row, %wide, %stride;
    .reg .f32 %sum, %other;

    mov.u32 %job, %ctaid.z;
    setp.ne.u32 %p, %job, 0;
    @%p bra kd_end;
    mov.u32 %job, %ctaid.y;
`)
	p.loadParameters(out, 0)
	out.WriteString(`    setp.eq.u32 %p, %parts, 0;
    @%p bra kd_end;
    setp.gt.u32 %p, %parts, 256;
    @%p bra kd_end;
    mov.u32 %thread, %tid.x;
    mov.u32 %block, %ctaid.x;
    cvt.u64.u32 %wide, %thread;
    mad.wide.u32 %row, %block, 128, %wide;
    cvt.u64.u32 %wide, %rows;
    setp.ge.u64 %p, %row, %wide;
    @%p bra kd_end;
    shl.b64 %stride, %wide, 2;
    shl.b64 %row, %row, 2;
    add.u64 %in, %in, %row;
    add.u64 %out, %out, %row;
    mov.f32 %sum, 0f00000000;
kd_part:
    ld.global.f32 %other, [%in];
    add.rn.f32 %sum, %sum, %other;
    add.u64 %in, %in, %stride;
    sub.u32 %parts, %parts, 1;
    setp.ne.u32 %p, %parts, 0;
    @%p bra kd_part;
    st.global.f32 [%out], %sum;
kd_end:
    ret;
}
`)
}
