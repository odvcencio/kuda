package testrun

import (
	"hash/fnv"
	"time"

	f "github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func (e *evaluator) draw(ty *f.TypeRef, depth int) mirVal {
	e.tick(e.pos)
	name := ty.String()
	switch name {
	case "bool":
		return mirVal{kind: vkBool, b: e.tape.DrawBool()}
	case "str":
		return mirVal{kind: vkStr, s: e.tape.DrawASCII(32)}
	case "u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "usize", "isize":
		return integer(e.tape.DrawU64(), name)
	}
	if d := e.pkg.structs[name]; d != nil && depth < len(e.pkg.structs) {
		fields := bindings{}
		for _, field := range d.Fields {
			fields[field.Name] = e.draw(field.TypeRef, depth+1)
		}
		return mirVal{kind: vkStruct, tyName: name, fields: fields}
	}
	panic("KD8205: cannot generate " + name)
}

func campaign(c DiscoveredCase, o RunOptions, r *ir.CaseReport, deadline time.Time) *caseFailure {
	trial := func(t *verify.Tape) *caseFailure {
		e := evaluator{pkg: c.pkg, tape: t, deadline: deadline, pos: c.body.Pos}
		return e.capture(func() {
			e.init()
			for _, p := range c.params {
				e.local()[p.Name] = e.draw(p.TypeRef, 0)
			}
			e.block(c.body)
		})
	}
	h := fnv.New64a()
	h.Write([]byte(c.ID))
	for r.Accepted < o.Trials && r.Attempted/o.Trials < 10 {
		state := (o.Seed ^ h.Sum64()) + uint64(r.Attempted)*0x9e3779b97f4a7c15
		seed := verify.SplitMix64(&state)
		tape := verify.NewTape(seed)
		r.Attempted++
		fail := trial(tape)
		if fail != nil && fail.rejected {
			r.Rejected++
			continue
		}
		r.Accepted++
		if fail == nil {
			continue
		}
		r.Trial = r.Attempted - 1
		if !fail.violated {
			return fail
		}
		best := fail
		same := func(words []uint64) bool {
			x := trial(verify.NewReplayTape(seed, words, true))
			if x == nil || !x.violated || x.id != fail.id || x.pos != fail.pos {
				return false
			}
			best = x
			return true
		}
		if !same(tape.Draws()) {
			return &caseFailure{pos: fail.pos, message: "KD8205: failure did not reproduce"}
		}
		shrunk := verify.ShortLexShrink(tape.Draws(), o.Shrink, same)
		r.Witness = verify.EncodeReplayToken(seed, shrunk.Draws)
		return best
	}
	if r.Accepted == 0 {
		r.Status = "failed"
		r.Verdict = ir.VerdictUnknown
		r.Message = "no accepted trials"
	} else {
		r.Verdict = ir.VerdictSampled
	}
	return nil
}
