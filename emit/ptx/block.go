package ptx

import (
	"fmt"
	"maps"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// One block reduces one common-length set of slices, evaluates a scalar
// expression from the sum, and maps over the same slices. Keeping both
// passes in one block avoids a temporary allocation and a second launch.
type blockMap struct {
	rows bool
	mapArguments
	fold, finish, apply string
}

func (k *kernel) emitBlock(mod *ir.Module, out *strings.Builder, body []ir.Stmt, loop *ir.ForRange, end *ir.SliceLen) error {
	init, a := body[0].(*ir.LocalSet)
	fold, b := body[1].(*ir.ForRange)
	if !a || !b || fold.Parallel || fold.Inclusive || len(fold.Body) == 0 || !positiveZero(init.Val) {
		return fmt.Errorf("expected a zero-initialized f32 sum, sequential reduction and parallel map")
	}
	start, a := fold.Start.(*ir.ConstInt)
	length, b := fold.End.(*ir.SliceLen)
	n := len(k.fn.Params)
	if !a || start.Val != 0 || start.Ty.Kind != ir.TypeUsize || !b || fold.ItemID < n || k.fn.LocalByID(fold.ItemID).Type.Kind != ir.TypeUsize ||
		loop.ItemID < n || fold.ItemID == loop.ItemID || init.LocalID < n || init.LocalID == fold.ItemID || init.LocalID == loop.ItemID || k.fn.LocalByID(init.LocalID).Type.Kind != ir.TypeF32 {
		return fmt.Errorf("expected a private f32 sum and usize range 0..slice.len")
	}
	plan := &blockMap{}
	k.grouped = plan
	if err := plan.prepare(k, mod, "arg"); err != nil {
		return err
	}
	if k.slices[localID(length.Slice)].stride == 0 || k.slices[localID(end.Slice)].stride == 0 {
		return fmt.Errorf("both bounds must be slice parameter lengths")
	}
	// The first pass may only read the element at its own index. No
	// assignment other than the final addition can reach outside the loop.
	k.index = fold.ItemID
	params := maps.Clone(k.values)
	for i, stmt := range fold.Body {
		s, ok := stmt.(*ir.LocalSet)
		if !ok {
			return fmt.Errorf("expected private reduction locals and a final sum")
		}
		if i == len(fold.Body)-1 {
			if err := k.accumulate(init.LocalID, s); err != nil {
				return err
			}
			break
		}
		if s.LocalID == init.LocalID || k.values[s.LocalID] != "" {
			return fmt.Errorf("expected a private, single-assignment reduction local")
		}
		if err := k.stmts([]ir.Stmt{s}); err != nil {
			return err
		}
	}
	plan.fold = k.body.String()
	k.body.Reset()

	// All threads see the same sum. There is no valid slice index between
	// the two loops, so even a conditional access here must be rejected.
	k.index = -1
	k.values = params
	k.values[init.LocalID] = "%sum"
	if err := k.stmts(body[2:]); err != nil {
		return err
	}
	plan.finish = k.body.String()
	k.body.Reset()

	k.index = loop.ItemID
	if err := k.stmts(loop.Body); err != nil {
		return err
	}
	plan.apply = k.body.String()
	k.body.Reset()
	if k.slices[localID(length.Slice)].broadcast || k.slices[localID(end.Slice)].broadcast {
		return fmt.Errorf("a broadcast slice cannot define the loop width")
	}
	plan.writeKernel(k, out, 0)
	return nil
}

// Use the same tree for all jobs. Each of eight warps publishes one
// partial, then warp zero sums those eight values with 24 padding zeros.
func writeBlockSum(out *strings.Builder) {
	writeWarpSum(out)
	out.WriteString(`    setp.eq.u32 %p, %lane, 0;
    @%p st.shared.f32 [%partial], %sum;
    bar.sync 0;
    setp.ne.u32 %p, %warp, 0;
    @%p bra kd_broadcast;
    mov.f32 %sum, 0f00000000;
    setp.lt.u32 %p, %lane, 8;
    @%p ld.shared.f32 %sum, [%source];
`)
	writeWarpSum(out)
	out.WriteString(`    setp.eq.u32 %p, %lane, 0;
    @%p st.shared.f32 [kd_sums], %sum;
kd_broadcast:
    bar.sync 0;
    ld.shared.f32 %sum, [kd_sums];
`)
}

func (b *blockMap) writeKernel(k *kernel, out *strings.Builder, groups int) {
	b.writeParameters(out, groups)
	out.WriteString(`)
.reqntid 256, 1, 1
{
    .reg .pred %p;
    .reg .b32 %thread, %lane, %warp, %extra, %job, %n, %i, %left;
    .reg .b64 %scratch, %partial, %source;
    .reg .f32 %sum, %other;
    .shared .align 4 .b8 kd_sums[32];
`)
	n := len(k.fn.Params)
	fmt.Fprintf(out, "    .reg .b64 %%arg<%d>, %%base<%d>;\n", n, n)
	if k.floats > 0 {
		fmt.Fprintf(out, "    .reg .f32 %%f<%d>;\n", k.floats)
	}
	if groups > 0 {
		out.WriteString("    .reg .b64 %jobs, %task;\n")
	}
	if b.rows {
		out.WriteString("    .reg .b32 %row, %rows;\n    .reg .b64 %rowStart, %byteOffset;\n")
	}
	// Every exit before a barrier is uniform across the block.
	out.WriteString(`    mov.u32 %extra, %ctaid.z;
`)
	if !b.rows {
		out.WriteString(`    mov.u32 %job, %ctaid.x;
    or.b32 %extra, %extra, %job;
`)
	}
	out.WriteString(`    setp.ne.u32 %p, %extra, 0;
    @%p bra kd_end;
    mov.u32 %job, %ctaid.y;
`)
	b.loadParameters(out, groups)
	if b.rows {
		k.writeRowOffsets(out)
	}
	out.WriteString(`    setp.eq.u32 %p, %n, 0;
    @%p bra kd_end;
    mov.u32 %thread, %tid.x;
    and.b32 %lane, %thread, 31;
    shr.u32 %warp, %thread, 5;
    mov.u64 %scratch, kd_sums;
    mad.wide.u32 %partial, %warp, 4, %scratch;
    mad.wide.u32 %source, %lane, 4, %scratch;
    mov.f32 %sum, 0f00000000;
`)
	k.writeBlockPass(out, "kd_fold", "kd_reduce", b.fold)
	writeBlockSum(out)
	out.WriteString(b.finish)
	k.writeBlockPass(out, "kd_apply", "kd_end", b.apply)
	out.WriteString("    ret;\n}\n")
}

func (k *kernel) writeBlockPass(out *strings.Builder, label, end, body string) {
	fmt.Fprintf(out, "    mov.u32 %%i, %%thread;\n    setp.ge.u32 %%p, %%i, %%n;\n    @%%p bra %s;\n%s:\n", end, label)
	for _, p := range k.fn.Params {
		if b, ok := k.slices[p.ID]; ok && !b.broadcast {
			fmt.Fprintf(out, "    mad.wide.u32 %%base%d, %%i, %d, %%arg%d;\n", p.ID, b.stride, p.ID)
		}
	}
	out.WriteString(body)
	// Check remaining distance first so the counter cannot wrap at 2^32.
	fmt.Fprintf(out, `    sub.u32 %%left, %%n, %%i;
    setp.le.u32 %%p, %%left, 256;
    @%%p bra %s;
    add.u32 %%i, %%i, 256;
    bra %s;
%s:
`, end, label, end)
}
