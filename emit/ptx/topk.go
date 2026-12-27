package ptx

import (
	"fmt"
	"strings"
)

type topKPlan struct {
	mapArguments
	match             *topKMatch
	candidate, finish string
	floats            int
}

// One warp owns a job. Lane i keeps candidates i, i+32, ... in
// registers. All lanes take the same branches up to the final stores.
func (p *topKPlan) writeKernel(_ *kernel, out *strings.Builder, groups int) {
	slots := (p.match.bound + 31) / 32
	p.writeParameters(out, groups)
	out.WriteString(`)
.reqntid 32, 1, 1
{
    .reg .b64 %x, %biases, %ids, %weights, %jobs, %task;
    .reg .b32 %lane, %job, %n, %k, %rank, %best, %idx, %peer, %other, %tmp;
    .reg .b32 %available, %nans, %first, %winner, %chosen;
    .reg .f32 %scale, %input, %bias, %key, %value, %total, %mx, %result;
    .reg .pred %p, %eq, %ok, %hasBias;
`)
	fmt.Fprintf(out, `    .reg .b32 %%id<%[1]d>, %%order<%[1]d>;
    .reg .f32 %%raw<%[1]d>, %%delta<%[1]d>, %%score<%[1]d>, %%f<%[2]d>;
    .reg .pred %%valid<%[1]d>;
`, slots, max(1, p.floats))
	out.WriteString(`    mov.u32 %lane, %tid.x;
    mov.u32 %tmp, %ctaid.x;
    mov.u32 %job, %ctaid.z;
    or.b32 %tmp, %tmp, %job;
    setp.ne.u32 %p, %tmp, 0;
    @%p bra kd_end;
    mov.u32 %job, %ctaid.y;
`)
	p.loadParameters(out, groups)
	fmt.Fprintf(out, "    setp.gt.u32 %%p, %%n, %d;\n", p.match.bound)
	out.WriteString(`    setp.gt.or.u32 %p, %k, 32, %p;
    setp.gt.or.u32 %p, %k, %n, %p;
    setp.eq.or.u32 %p, %k, 0, %p;
    @%p bra kd_end;
    setp.ne.u64 %hasBias, %biases, 0;
    mad.wide.u32 %x, %lane, 4, %x;
    mad.wide.u32 %biases, %lane, 4, %biases;
`)
	for i := range slots {
		fmt.Fprintf(out, `    add.u32 %%id%[1]d, %%lane, %[2]d;
    setp.lt.u32 %%valid%[1]d, %%id%[1]d, %%n;
    mov.f32 %%raw%[1]d, 0fFF800000;
    @%%valid%[1]d ld.global.f32 %%raw%[1]d, [%%x+%[3]d];
    mov.f32 %%delta%[1]d, 0f00000000;
    and.pred %%ok, %%valid%[1]d, %%hasBias;
    @%%ok ld.global.f32 %%delta%[1]d, [%%biases+%[3]d];
`, i, i*32, i*128)
	}
	if p.match.maximum >= 0 {
		topKMaximum(out, slots)
	}
	for i := range slots {
		fmt.Fprintf(out, `    mov.f32 %%input, %%raw%[1]d;
    mov.f32 %%bias, %%delta%[1]d;
`, i)
		out.WriteString(p.candidate)
		if i == 0 {
			out.WriteString(`    setp.nan.f32 %p, %key, %key;
    vote.sync.ballot.b32 %nans, %p, 0xffffffff;
`)
		}
		// Map floats to unsigned integer order. Merge signed zeros,
		// invert negative encodings and flip the sign bit on positives.
		// Reserve zero (below -Inf) for NaNs, tails and removed items.
		fmt.Fprintf(out, `    mov.f32 %%score%[1]d, %%value;
    setp.num.f32 %%ok, %%key, %%key;
    and.pred %%ok, %%ok, %%valid%[1]d;
    add.rn.f32 %%key, %%key, 0f00000000;
    mov.b32 %%tmp, %%key;
    shr.s32 %%other, %%tmp, 31;
    or.b32 %%other, %%other, 0x80000000;
    xor.b32 %%tmp, %%other, %%tmp;
    selp.b32 %%order%[1]d, %%tmp, 0, %%ok;
`, i)
	}
	topKSelect(out, slots)
	out.WriteString(p.finish)
	out.WriteString(`kd_end:
    ret;
}
`)
}

// max.f32 ignores NaNs just like the strict comparison starting at
// negative infinity. If the maximum is zero, recover the first zero's
// sign because the user's score expression can observe it.
func topKMaximum(out *strings.Builder, slots int) {
	out.WriteString("    mov.f32 %mx, 0fFF800000;\n")
	for i := range slots {
		fmt.Fprintf(out, "    max.f32 %%mx, %%mx, %%raw%d;\n", i)
	}
	for d := 16; d > 0; d /= 2 {
		fmt.Fprintf(out, `    shfl.sync.bfly.b32 %%value, %%mx, %d, 31, 0xffffffff;
    max.f32 %%mx, %%mx, %%value;
`, d)
	}
	out.WriteString(`    setp.ne.f32 %p, %mx, 0f00000000;
    @%p bra kd_max_done;
`)
	for i := range slots {
		fmt.Fprintf(out, `    setp.eq.f32 %%p, %%raw%[1]d, 0f00000000;
    vote.sync.ballot.b32 %%tmp, %%p, 0xffffffff;
    setp.ne.u32 %%p, %%tmp, 0;
    brev.b32 %%tmp, %%tmp;
    clz.b32 %%tmp, %%tmp;
    @%%p shfl.sync.idx.b32 %%mx, %%raw%[1]d, %%tmp, 31, 0xffffffff;
    @%%p bra kd_max_done;
`, i)
	}
	out.WriteString("kd_max_done:\n")
}

func topKSelect(out *strings.Builder, slots int) {
	out.WriteString(`    mov.f32 %total, 0f00000000;
    mov.u32 %rank, 0;
    mov.u32 %available, 0xffffffff;
    mov.u32 %chosen, 0;
    mov.f32 %result, 0f00000000;
kd_pick:
    mov.u32 %best, %order0;
    mov.u32 %idx, %lane;
    mov.f32 %value, %score0;
`)
	for i := 1; i < slots; i++ {
		fmt.Fprintf(out, `    setp.gt.u32 %%p, %%order%[1]d, %%best;
    @%%p mov.u32 %%idx, %%id%[1]d;
    @%%p mov.f32 %%value, %%score%[1]d;
    max.u32 %%best, %%best, %%order%[1]d;
`, i)
	}
	// Keep each lane's local score. Only the winning lane has to
	// broadcast it after all lanes agree on (key, lowest index).
	for d := 16; d > 0; d /= 2 {
		fmt.Fprintf(out, `    shfl.sync.bfly.b32 %%other, %%best, %[1]d, 31, 0xffffffff;
    shfl.sync.bfly.b32 %%peer, %%idx, %[1]d, 31, 0xffffffff;
    setp.eq.u32 %%eq, %%other, %%best;
    setp.lt.and.u32 %%p, %%peer, %%idx, %%eq;
    setp.gt.or.u32 %%p, %%other, %%best, %%p;
    @%%p mov.u32 %%idx, %%peer;
    max.u32 %%best, %%best, %%other;
`, d)
	}

	// A strict scan accepts a NaN only at the first available index.
	// There have been fewer than 32 removals, so that index is always
	// in the first stripe. A shift by 32 or more leaves its mask alone.
	out.WriteString(`    brev.b32 %tmp, %available;
    clz.b32 %first, %tmp;
    shr.u32 %tmp, %nans, %first;
    and.b32 %tmp, %tmp, 1;
    setp.ne.u32 %p, %tmp, 0;
    @%p mov.u32 %idx, %first;
    @%p mov.f32 %value, %score0;
    mov.u32 %tmp, 1;
    shl.b32 %tmp, %tmp, %idx;
    not.b32 %tmp, %tmp;
    and.b32 %available, %available, %tmp;
    and.b32 %winner, %idx, 31;
    shfl.sync.idx.b32 %value, %value, %winner, 31, 0xffffffff;
    add.rn.f32 %total, %total, %value;
    setp.eq.u32 %p, %rank, %lane;
    @%p mov.f32 %result, %value;
    @%p mov.u32 %chosen, %idx;
`)
	for i := range slots {
		fmt.Fprintf(out, `    setp.eq.u32 %%p, %%id%[1]d, %%idx;
    @%%p mov.u32 %%order%[1]d, 0;
`, i)
	}
	out.WriteString(`    add.u32 %rank, %rank, 1;
    setp.lt.u32 %p, %rank, %k;
    @%p bra kd_pick;
    setp.ge.u32 %p, %lane, %k;
    @%p bra kd_end;
    mad.wide.u32 %ids, %lane, 4, %ids;
    mad.wide.u32 %weights, %lane, 4, %weights;
    st.global.u32 [%ids], %chosen;
`)
}
