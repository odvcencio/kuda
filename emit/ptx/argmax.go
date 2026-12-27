package ptx

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Recognize the strict first-index argmax idiom. In particular, deriving
// the width from the input and output lengths fixes both row boundaries:
// a caller cannot supply a data-dependent stride or an initial candidate.
func matchArgmax(fn *ir.Func, outer *ir.ForRange, end *ir.SliceLen) bool {
	// Emit also accepts MIR directly. A parameter reference must agree
	// with both the argument's position and its declared slice type.
	param := func(expr ir.Expr, id int) bool {
		ref, ok := expr.(*ir.LocalGet)
		return ok && ref != nil && ref.LocalID == id && ref.Ty.Equal(fn.Params[id].Type)
	}
	if len(fn.Params) != 2 || !fn.Params[0].Type.Equal(ir.SliceOf(ir.TyF32, false)) ||
		!fn.Params[1].Type.Equal(ir.SliceOf(ir.TyU32, true)) || !param(end.Slice, 1) || len(outer.Body) != 5 {
		return false
	}
	width, a := outer.Body[0].(*ir.LocalSet)
	start, b := outer.Body[1].(*ir.LocalSet)
	best, c := outer.Body[2].(*ir.LocalSet)
	loop, d := outer.Body[3].(*ir.ForRange)
	store, e := outer.Body[4].(*ir.IndexSet)
	if !a || !b || !c || !d || !e || loop.Inclusive || loop.Parallel || len(loop.Body) != 1 {
		return false
	}
	seen := map[int]bool{}
	for _, id := range []int{outer.ItemID, width.LocalID, start.LocalID, best.LocalID, loop.ItemID} {
		if id < 2 || seen[id] || fn.LocalByID(id).Type.Kind != ir.TypeUsize {
			return false
		}
		seen[id] = true
	}
	size := func(expr ir.Expr, id int) bool {
		n, ok := expr.(*ir.SliceLen)
		return ok && param(n.Slice, id)
	}
	index := func(expr ir.Expr, id int) bool {
		return localID(expr) == id && expr.Type().Kind == ir.TypeUsize
	}
	constant := func(expr ir.Expr, val uint64) bool {
		n, ok := expr.(*ir.ConstInt)
		return ok && n.Ty.Kind == ir.TypeUsize && n.Val == val
	}
	div, ok := width.Val.(*ir.Binary)
	if !ok || div.Ty.Kind != ir.TypeUsize || div.Op != "/" || !size(div.Left, 0) || !size(div.Right, 1) {
		return false
	}
	mul, ok := start.Val.(*ir.Binary)
	if !ok || mul.Ty.Kind != ir.TypeUsize || mul.Op != "*" || !index(mul.Left, outer.ItemID) || !index(mul.Right, width.LocalID) {
		return false
	}
	if !constant(best.Val, 0) || !constant(loop.Start, 1) || !index(loop.End, width.LocalID) {
		return false
	}
	cond, ok := loop.Body[0].(*ir.If)
	if !ok || len(cond.Then) != 1 || len(cond.Else) != 0 {
		return false
	}
	load := func(expr ir.Expr, id int) bool {
		read, ok := expr.(*ir.IndexGet)
		if !ok || read.Ty.Kind != ir.TypeF32 || !param(read.Base, 0) {
			return false
		}
		off, ok := read.Index.(*ir.Binary)
		return ok && off.Op == "+" && off.Ty.Kind == ir.TypeUsize && index(off.Left, start.LocalID) && index(off.Right, id)
	}
	cmp, ok := cond.Cond.(*ir.Binary)
	if !ok || cmp.Op != ">" || cmp.Ty.Kind != ir.TypeBool || !load(cmp.Left, loop.ItemID) || !load(cmp.Right, best.LocalID) {
		return false
	}
	set, ok := cond.Then[0].(*ir.LocalSet)
	if !ok || set.LocalID != best.LocalID || !index(set.Val, loop.ItemID) {
		return false
	}
	cast, ok := store.Val.(*ir.Cast)
	return ok && cast.DstTy.Kind == ir.TypeU32 && index(cast.Src, best.LocalID) &&
		param(store.Base, 1) && index(store.Index, outer.ItemID)
}

type argmaxStage uint8

const (
	argmaxWhole argmaxStage = iota
	argmaxParts
	argmaxFinish
)

type argmaxPlan struct {
	mapArguments
	stage argmaxStage
}

func newArgmaxPlan(stage argmaxStage) *argmaxPlan {
	p := &argmaxPlan{stage: stage}
	if stage != argmaxFinish {
		p.addArg("u64", "%x", 8)
	}
	if stage != argmaxWhole {
		p.addArg("u64", "%vals", 8)
		p.addArg("u64", "%ids", 8)
	}
	if stage != argmaxParts {
		p.addArg("u64", "%out", 8)
	}
	p.addArg("u32", "%rows", 4)
	if stage != argmaxFinish {
		p.addArg("u32", "%cols", 4)
	}
	if stage != argmaxWhole {
		p.addArg("u32", "%parts", 4)
	}
	return p
}

// Compare both parts of a candidate. The lower position wins on equal
// values, including +/- zero. The sentinel sorts after every valid index.
const pickArgmax = `    setp.gt.f32 %p, %value, %best;
    setp.eq.f32 %same, %value, %best;
    setp.lt.u32 %before, %idx, %winner;
    and.pred %same, %same, %before;
    or.pred %p, %p, %same;
    selp.f32 %best, %value, %best, %p;
    selp.u32 %winner, %idx, %winner, %p;
`

func argmaxWarp(out *strings.Builder) {
	for d := 16; d > 0; d /= 2 {
		fmt.Fprintf(out, `    shfl.sync.down.b32 %%value, %%best, %d, 31, 0xffffffff;
    shfl.sync.down.b32 %%idx, %%winner, %d, 31, 0xffffffff;
`, d, d)
		out.WriteString(pickArgmax)
	}
}

func (a *argmaxPlan) writeKernel(_ *kernel, out *strings.Builder, groups int) {
	a.writeParameters(out, groups)
	out.WriteString(`)
.reqntid 256, 1, 1
{
    .reg .pred %p, %same, %before;
    .reg .b32 %row, %rows, %cols, %job, %part, %parts, %thread, %lane, %warp;
    .reg .b32 %idx, %winner, %step, %left;
    .reg .f32 %value, %best;
    .reg .b64 %x, %out, %vals, %ids, %base, %addr, %smem, %task, %jobs;
    .shared .align 4 .b8 kd_candidates[64];

    mov.u32 %job, %ctaid.z;
    setp.ne.u32 %p, %job, 0;
    @%p bra kd_end;
`)
	if a.stage != argmaxParts {
		out.WriteString("    mov.u32 %job, %ctaid.y;\n")
	}
	a.loadParameters(out, groups)
	out.WriteString(`    mov.u32 %row, %ctaid.x;
    setp.ge.u32 %p, %row, %rows;
    @%p bra kd_end;
    mov.u32 %thread, %tid.x;
    mov.f32 %best, 0fFF800000;
    mov.u32 %winner, 0xffffffff;
`)
	if a.stage != argmaxWhole {
		out.WriteString(`    sub.u32 %left, %parts, 1;
    setp.ge.u32 %p, %left, 256;
    @%p bra kd_end;
    mul.wide.u32 %base, %row, %parts;
    shl.b64 %base, %base, 2;
    add.u64 %vals, %vals, %base;
    add.u64 %ids, %ids, %base;
`)
	}
	switch a.stage {
	case argmaxWhole:
		out.WriteString(`    mov.u32 %idx, %thread;
    mov.u32 %step, 256;
`)
	case argmaxParts:
		out.WriteString(`    mov.u32 %part, %nctaid.y;
    setp.ne.u32 %p, %part, %parts;
    @%p bra kd_end;
    mov.u32 %part, %ctaid.y;
    mad.lo.u32 %idx, %part, 256, %thread;
    shl.b32 %step, %parts, 8;
`)
	case argmaxFinish:
		out.WriteString(`    setp.ge.u32 %p, %thread, %parts;
    @%p bra kd_reduce;
    mad.wide.u32 %addr, %thread, 4, %vals;
    ld.global.f32 %best, [%addr];
    mad.wide.u32 %addr, %thread, 4, %ids;
    ld.global.u32 %winner, [%addr];
`)
	}
	if a.stage != argmaxFinish {
		// The first score is the original incumbent: a NaN there wins
		// every comparison. Later NaNs never win. Raising only a first
		// NaN to +infinity preserves its priority in all tree shapes.
		out.WriteString(`    mul.wide.u32 %base, %rows, %cols;
    setp.gt.u64 %p, %base, 4611686018427387903;
    @%p bra kd_end;
    mul.wide.u32 %base, %row, %cols;
    shl.b64 %base, %base, 2;
    add.u64 %x, %x, %base;
    setp.ge.u32 %p, %idx, %cols;
    @%p bra kd_reduce;
kd_scan:
    mad.wide.u32 %addr, %idx, 4, %x;
    ld.global.f32 %value, [%addr];
    setp.eq.u32 %p, %idx, 0;
    setp.nan.f32 %same, %value, %value;
    and.pred %p, %p, %same;
    selp.f32 %value, 0f7F800000, %value, %p;
`)
		out.WriteString(pickArgmax)
		out.WriteString(`    sub.u32 %left, %cols, %idx;
    setp.le.u32 %p, %left, %step;
    @%p bra kd_reduce;
    add.u32 %idx, %idx, %step;
    bra kd_scan;
`)
	}
	out.WriteString("kd_reduce:\n")
	argmaxWarp(out)
	out.WriteString(`    and.b32 %lane, %thread, 31;
    shr.u32 %warp, %thread, 5;
    mov.u64 %smem, kd_candidates;
    setp.ne.u32 %p, %lane, 0;
    @%p bra kd_barrier;
    mad.wide.u32 %addr, %warp, 8, %smem;
    st.shared.f32 [%addr], %best;
    st.shared.u32 [%addr+4], %winner;
kd_barrier:
    bar.sync 0;
    setp.ne.u32 %p, %warp, 0;
    @%p bra kd_end;
    mov.f32 %best, 0fFF800000;
    mov.u32 %winner, 0xffffffff;
    setp.ge.u32 %p, %lane, 8;
    @%p bra kd_merge;
    mad.wide.u32 %addr, %lane, 8, %smem;
    ld.shared.f32 %best, [%addr];
    ld.shared.u32 %winner, [%addr+4];
kd_merge:
`)
	argmaxWarp(out)
	out.WriteString(`    setp.ne.u32 %p, %lane, 0;
    @%p bra kd_end;
`)
	if a.stage == argmaxParts {
		out.WriteString(`    mad.wide.u32 %addr, %part, 4, %vals;
    st.global.f32 [%addr], %best;
    mad.wide.u32 %addr, %part, 4, %ids;
    st.global.u32 [%addr], %winner;
`)
	} else {
		out.WriteString(`    setp.eq.u32 %p, %winner, 0xffffffff;
    selp.u32 %winner, 0, %winner, %p;
    mad.wide.u32 %addr, %row, 4, %out;
    st.global.u32 [%addr], %winner;
`)
	}
	out.WriteString("kd_end:\n    ret;\n}\n")
}
