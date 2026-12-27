package ptx

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Repeating a checked block map over independent rows needs only an
// additional u32 count. Leave the ordinary entry's argument layout intact.
func (b *blockMap) withRows() *blockMap {
	rows := *b
	rows.rows = true
	rows.args = slices.Clone(b.args)
	rows.args[len(rows.args)-1].reg = "%rows"
	rows.addArg("u32", "%n", 4)
	return &rows
}

func isBroadcastIndex(index ir.Expr) bool {
	i, ok := index.(*ir.ConstInt)
	return ok && i.Val == 0 && i.Ty.Kind == ir.TypeUsize
}

// The block owns one complete row. Advance each base once, before
// either pass, using a wide element offset even when both counts fit u32.
// The caller supplies storage for rows*n elements, or rows for a broadcast.
func (k *kernel) writeRowOffsets(out *strings.Builder) {
	out.WriteString(`    mov.u32 %row, %ctaid.x;
    setp.ge.u32 %p, %row, %rows;
    @%p bra kd_end;
    mul.wide.u32 %byteOffset, %rows, %n;
`)
	// A broadcast needs at most u32 rows of one u32-sized record.
	// Check the wider row-major extent before multiplying by its stride.
	var largest uint32 = 1
	for _, b := range k.slices {
		if !b.broadcast {
			largest = max(largest, b.stride)
		}
	}
	fmt.Fprintf(out, "    setp.gt.u64 %%p, %%byteOffset, %d;\n    @%%p bra kd_end;\n", uint64(math.MaxUint64)/uint64(largest))
	out.WriteString("    mul.wide.u32 %rowStart, %row, %n;\n")
	for _, p := range k.fn.Params {
		b, ok := k.slices[p.ID]
		if !ok {
			continue
		}
		if b.broadcast {
			fmt.Fprintf(out, "    mad.wide.u32 %%arg%d, %%row, %d, %%arg%d;\n", p.ID, b.stride, p.ID)
		} else {
			fmt.Fprintf(out, "    mul.lo.u64 %%byteOffset, %%rowStart, %d;\n    add.u64 %%arg%d, %%arg%d, %%byteOffset;\n", b.stride, p.ID, p.ID)
		}
	}
}
