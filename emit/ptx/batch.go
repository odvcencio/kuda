package ptx

import (
	"fmt"
	"math"
	"strings"
)

// A warp owns one row of the matrix and up to width independent
// vectors. The first term loads the matrix inputs. Later terms keep
// those values and decoded fields but load fresh vector elements.
type batchedRows struct {
	*reduction
	loop    *kernel
	width   int
	vectors []int
}

func (r *reduction) batchRows(k *kernel, width int) (*batchedRows, error) {
	loop := r.newRepeatedLoop(k)
	v := loop.row
	v.addArg("u32", "%batch", 4)
	v.decoded = make(map[decodedField]string)
	b := &batchedRows{reduction: v, loop: loop, width: width}
	for _, p := range k.fn.Params {
		if in := r.inputs[p.ID]; in != nil && in.index.vector {
			b.vectors = append(b.vectors, p.ID)
		}
	}
	for i := range width {
		if i != 0 {
			// Only a suffix can be missing. No later term may consume a
			// register defined by a term that did not execute.
			loop.line("setp.le.u32 %%p, %%active, %d;", i)
			loop.line("@%%p bra kd_next;")
		}
		for _, id := range b.vectors {
			in := v.inputs[id]
			in.index, in.loaded = rowIndex{}, nil
			loop.line("mov.b64 %%base%d, %%vec%d_%d;", id, id, i)
		}
		if err := v.repeatTerm(loop, r.batchBody, i); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (b *batchedRows) writeKernel(_ *kernel, out *strings.Builder, _ int) {
	k := b.loop
	b.writeParameters(out, 0)
	out.WriteString(`)
.reqntid 128, 1, 1
{
    .reg .pred %p, %first;
    .reg .b32 %thread, %lane, %warp, %block, %row, %rows, %j, %cols, %left;
    .reg .b32 %plane, %batch, %begin, %active;
    .reg .b64 %row64, %wide, %flat, %start, %offset, %dst;
    .reg .f32 %sum, %other;
`)
	b.writeBodyRegisters(k, out)
	fmt.Fprintf(out, "    .reg .f32 %%acc<%d>;\n", b.width)
	for _, id := range b.vectors {
		fmt.Fprintf(out, "    .reg .b64 %%vec%d_<%d>;\n", id, b.width)
	}
	out.WriteString(`
    mov.u32 %thread, %ctaid.z;
    setp.ne.u32 %p, %thread, 0;
    @%p bra kd_end;
    mov.u32 %plane, %ctaid.y;
    ld.param.u32 %batch, [kd_batch];
`)
	fmt.Fprintf(out, "    mul.wide.u32 %%wide, %%plane, %d;\n", b.width)
	out.WriteString(`    cvt.u64.u32 %offset, %batch;
    setp.ge.u64 %p, %wide, %offset;
    @%p bra kd_end;
    cvt.u32.u64 %begin, %wide;
    sub.u32 %active, %batch, %begin;
`)
	b.writeRowIndex(out)
	out.WriteString(`    ld.param.u32 %rows, [kd_rows];
    cvt.u64.u32 %wide, %rows;
    setp.ge.u64 %p, %row64, %wide;
    @%p bra kd_end;
    cvt.u32.u64 %row, %row64;
    ld.param.u32 %cols, [kd_cols];
    mul.wide.u32 %wide, %rows, %cols;
`)
	b.writeSizeGuard(out)
	out.WriteString("    mul.wide.u32 %wide, %batch, %cols;\n")
	b.writeSizeGuard(out)
	fmt.Fprintf(out, `    mul.wide.u32 %%wide, %%batch, %%rows;
    setp.gt.u64 %%p, %%wide, %d;
    @%%p bra kd_end;
`, uint64(math.MaxUint64)/4)
	for _, p := range k.fn.Params {
		a := b.args[p.ID]
		fmt.Fprintf(out, "    ld.param.%s %s, [%s];\n", a.kind, a.reg, a.name(p.ID))
	}
	b.writePaddedBases(out)
	out.WriteString(`    mul.wide.u32 %start, %row, %cols;
    mul.wide.u32 %wide, %begin, %rows;
    add.u64 %wide, %wide, %row64;
    shl.b64 %wide, %wide, 2;
`)
	fmt.Fprintf(out, "    add.u64 %%dst, %%base%d, %%wide;\n", b.dst)
	// Prepare each vector base once, outside the column loop.
	out.WriteString("    mul.wide.u32 %wide, %begin, %cols;\n")
	for _, id := range b.vectors {
		stride := b.inputs[id].stride
		fmt.Fprintf(out, "    mul.lo.u64 %%offset, %%wide, %d;\n", stride)
		fmt.Fprintf(out, "    add.u64 %%vec%d_0, %%base%d, %%offset;\n", id, id)
		fmt.Fprintf(out, "    mul.wide.u32 %%offset, %%cols, %d;\n", stride)
		for i := 1; i < b.width; i++ {
			fmt.Fprintf(out, "    add.u64 %%vec%d_%d, %%vec%d_%d, %%offset;\n", id, i, id, i-1)
		}
	}
	for i := range b.width {
		fmt.Fprintf(out, "    mov.f32 %%acc%d, 0f00000000;\n", i)
	}
	out.WriteString(`    mov.u32 %j, %lane;
    setp.ge.u32 %p, %j, %cols;
    @%p bra kd_reduce;
kd_col:
    cvt.u64.u32 %wide, %j;
    add.u64 %flat, %start, %wide;
`)
	out.WriteString(k.body.String())
	out.WriteString(`kd_next:
    sub.u32 %left, %cols, %j;
    setp.le.u32 %p, %left, 32;
    @%p bra kd_reduce;
    add.u32 %j, %j, 32;
    bra kd_col;
kd_reduce:
    mul.wide.u32 %wide, %rows, 4;
    setp.eq.u32 %first, %lane, 0;
`)
	// The batch count is uniform across the warp. All lanes take part
	// in every live shuffle, including lanes with no input columns.
	for i := range b.width {
		if i != 0 {
			fmt.Fprintf(out, "    setp.le.u32 %%p, %%active, %d;\n    @%%p bra kd_end;\n", i)
			out.WriteString("    add.u64 %dst, %dst, %wide;\n")
		}
		fmt.Fprintf(out, "    mov.f32 %%sum, %%acc%d;\n", i)
		writeWarpSum(out)
		out.WriteString("    @%first st.global.f32 [%dst], %sum;\n")
	}
	out.WriteString(`kd_end:
    ret;
}
`)
}
