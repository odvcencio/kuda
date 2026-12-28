package native

import (
	"maps"

	"github.com/odvcencio/kuda/ir"
)

// Divide the distance, not the number of items: even a full-width
// inclusive range has a representable distance. Only the final chunk
// includes the right endpoint. Neither bound is evaluated twice.
func (g *compiler) parallelRange(v *ir.ForRange) {
	n := min(g.poolWorkers.n, threadBudget(g.fn.fn, g.poolWorkers.n))
	t := g.fn.fn.LocalByID(v.ItemID).Type
	g.value(v.Start)
	g.convert(v.Start.Type(), t)
	lo := g.save(a)
	g.value(v.End)
	hi := g.save(a)
	g.reload(b, lo)
	g.cmp(a, b)
	skip := new(label)
	op := "<="
	if v.Inclusive {
		op = "<"
	}
	cc, _ := compare(op, t.IsSigned())
	g.branch(cc, skip)
	g.sub(a, b)
	g.imm(b, uint64(n))
	g.divmod(false)
	stride, extra := g.save(a), g.save(c)
	cuts := make([]int, n+1)
	cuts[0], cuts[n] = lo, hi
	for i := 1; i < n; i++ {
		g.reload(a, cuts[i-1])
		g.reload(b, stride)
		g.add(a, b)
		g.reload(c, extra)
		g.imm(b, uint64(i))
		g.cmp(c, b)
		short := new(label)
		g.branch(below, short)
		g.lea(a, a, 1)
		g.mark(short)
		cuts[i] = g.save(a)
	}

	// Kuda's race checker rejects assignments to outer scalars. Only the
	// loop index and iteration-local declarations need private storage.
	outer := g.locals
	channels := g.channels
	g.parallelBranches(n, func(i int) {
		g.locals = maps.Clone(outer)
		g.channels = maps.Clone(channels)
		private := func(id int) {
			if id < 0 || g.locals[id] != outer[id] {
				return
			}
			g.locals[id] = g.slot(g.fn.fn.LocalByID(id).Type)
		}
		private(v.ItemID)
		visitStatements(v.Body, func(s ir.Stmt) {
			switch x := s.(type) {
			case *ir.LocalSet:
				private(x.LocalID)
				if ch, ok := x.Val.(*ir.ChanMake); ok {
					g.channels[ch] = g.reserve(ring+int(ch.Cap.(*ir.ConstInt).Val)*g.size(*ch.Ty.Elem), 16)
				}
			case *ir.ForRange:
				private(x.ItemID)
			case *ir.ArenaBlock:
				private(x.LocalID)
			case *ir.AltBlock:
				for _, arm := range x.Arms {
					private(arm.BindID)
				}
			}
		})
		off := g.local(v.ItemID)
		g.reload(a, cuts[i])
		g.store(a, fp, off, g.width(t))
		chunk := *v
		chunk.Inclusive = v.Inclusive && i == n-1
		g.rangeBody(&chunk, off, t, cuts[i+1])
	})
	g.locals, g.channels = outer, channels
	g.mark(skip)
}
