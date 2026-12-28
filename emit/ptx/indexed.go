package ptx

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
)

// Indexed launches use one plane per output slot. The device selects
// the matrix for that slot, while vectors follow the slot itself.
// A separate row buffer in the final map would need its own indexing
// rule. Only allow the output and scalars there.
func (r *reduction) indexedRows(k *kernel) *reduction {
	if r.schedule != warpRow {
		return nil
	}
	matrix := false
	for _, in := range r.inputs {
		if in.index.group == 0 || in.index.columnMajor {
			return nil
		}
		matrix = matrix || !in.index.vector
	}
	if !matrix {
		return nil
	}
	v := *r
	v.indexed = true
	v.args = slices.Clone(r.args)
	v.addArg("u64", "%matrix_ids", 8)
	v.addArg("u32", "%slots", 4)
	v.addArg("u32", "%banks", 4)
	for _, p := range k.fn.Params {
		if r.inputs[p.ID] != nil {
			v.addArg("u32", fmt.Sprintf("%%pitch%d", p.ID), 4)
		}
	}
	return &v
}

// %wide holds rows * columns after the ordinary size guard. All
// planes with a valid ID use the same row loop and final map as a
// single launch. Only the start addresses differ.
func (r *reduction) writeIndexedInputs(k *kernel, out *strings.Builder) {
	fmt.Fprintf(out, `    mul.wide.u32 %%offset, %%slots, %%rows;
    setp.gt.u64 %%p, %%offset, %d;
    @%%p bra kd_end;
    ld.param.u64 %%matrix_ids, [kd_matrix_ids];
    ld.param.u32 %%banks, [kd_banks];
    mad.wide.u32 %%matrix_ids, %%extra, 4, %%matrix_ids;
    ld.global.u32 %%selected, [%%matrix_ids];
    setp.ge.u32 %%p, %%selected, %%banks;
    @%%p bra kd_end;
`, uint64(math.MaxUint64)/4)
	for _, p := range k.fn.Params {
		in := r.inputs[p.ID]
		if in == nil {
			continue
		}
		id := p.ID
		// Every nonzero pitch must cover a complete matrix or vector
		// and preserve the alignment of the loads. Broadcast uses zero.
		align := uint32(4)
		if in.stride == 2 {
			align = 2
		} else if in.stride%16 == 0 {
			align = 16
		}
		fmt.Fprintf(out, `    ld.param.u32 %%pitch, [kd_pitch%d];
    and.b32 %%bits, %%pitch, %d;
    setp.ne.u32 %%p, %%bits, 0;
    @%%p bra kd_end;
`, id, align-1)
		index := "%selected"
		if in.index.vector {
			index = "%extra"
			fmt.Fprintf(out, "    mul.wide.u32 %%need, %%cols, %d;\n", in.stride)
		} else {
			size := "%wide"
			if in.index.padded {
				in.index.writePitch(out, "%need")
				out.WriteString("    cvt.u64.u32 %offset, %rows;\n    mul.lo.u64 %need, %need, %offset;\n")
				size = "%need"
			} else if g := in.index.group; g > 1 {
				// Round up to include the last partial group. The size
				// guard limits %wide to at most MaxUint64 / 4.
				fmt.Fprintf(out, "    add.u64 %%need, %%wide, %d;\n    shr.u64 %%need, %%need, %d;\n", g-1, bits.TrailingZeros32(g))
				size = "%need"
			}
			fmt.Fprintf(out, "    mul.lo.u64 %%need, %s, %d;\n", size, in.stride)
		}
		// Nonzero 32-bit pitches bound both the start and the extent.
		// Widen the multiplication before adding the selected offset.
		fmt.Fprintf(out, `    cvt.u64.u32 %%offset, %%pitch;
    setp.gt.u64 %%p, %%need, %%offset;
    setp.ne.and.u32 %%p, %%pitch, 0, %%p;
    @%%p bra kd_end;
    mad.wide.u32 %%base%d, %s, %%pitch, %%base%d;
`, id, index, id)
	}
	fmt.Fprintf(out, `    mul.wide.u32 %%offset, %%extra, %%rows;
    shl.b64 %%offset, %%offset, 2;
    add.u64 %%base%d, %%base%d, %%offset;
`, r.dst, r.dst)
}
