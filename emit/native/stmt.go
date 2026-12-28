package native

import "github.com/odvcencio/kuda/ir"

type loop struct {
	next, exit *label
	cleanup    int
}

func (g *compiler) block(stmts []ir.Stmt) {
	depth := len(g.deferred)
	for _, s := range stmts {
		mark := g.stack
		g.pos = s.StmtPos()
		g.statement(s)
		g.stack = mark
	}
	g.cleanup(depth, false)
	g.deferred = g.deferred[:depth]
}

// Defers are expanded along outgoing edges. On return the expression is
// saved first, so a deferred mutation cannot change the value being returned.
func (g *compiler) cleanup(depth int, onError bool) {
	if len(g.deferred) == depth {
		return
	}
	prev := g.cleaning
	g.cleaning = true
	for i := len(g.deferred) - 1; i >= depth; i-- {
		item := g.deferred[i]
		if !item.ErrOnly || onError {
			g.block(item.Body)
		}
	}
	g.cleaning = prev
}
func (g *compiler) statement(s ir.Stmt) {
	switch v := s.(type) {
	case *ir.ParBlock:
		g.parallel(v)
	case *ir.AltBlock:
		g.alternate(v)
	case *ir.SendStmt:
		g.communicate(v.Channel, v.Val, 0)
	case *ir.LocalSet:
		local := g.fn.fn.LocalByID(v.LocalID)
		t := local.Type
		if pointer(t) && !local.Mutable && !local.IsParam {
			if extent, ok := g.extent(v.Val); ok {
				if g.fn.extents == nil {
					g.fn.extents = make(map[int]objectExtent)
				}
				g.fn.extents[v.LocalID] = extent
			}
		}
		if r, ok := g.registers[v.LocalID]; ok {
			if v.Val == nil {
				g.imm(r, 0)
				return
			}
			g.value(v.Val)
			g.convert(v.Val.Type(), t)
			g.mov(r, a)
			return
		}
		off := g.local(v.LocalID)
		if v.Val == nil {
			g.zero(off, t)
			return
		}
		if aggregate(t) && !g.directAssignment(v.Val) {
			p := g.slot(t)
			g.assign(v.Val, p, t)
			g.transfer(off, p, g.size(t))
		} else {
			g.assign(v.Val, off, t)
		}
	case *ir.GlobalSet:
		g.globalAddr(v.GlobalID)
		for _, x := range g.mod.Globals {
			if x.ID == v.GlobalID {
				g.storePlace(v.Val, x.Type)
				return
			}
		}
		g.fail("missing global %d", v.GlobalID)
	case *ir.FieldSet:
		t := g.fieldAddr(v.Base, v.Field)
		g.storePlace(v.Val, t)
	case *ir.IndexSet:
		if bt := v.Base.Type(); bt.Kind == ir.TypePtr && !bt.Mutable {
			g.fail("cannot write through read-only pointer %s", bt)
		}
		t := g.indexAddr(v.Base, v.Index, v.CheckElided)
		g.storePlace(v.Val, t)
	case *ir.MemStore:
		g.value(v.Addr)
		g.lea(a, a, int(v.Offset))
		g.storePlace(v.Val, ir.Type{Kind: v.Kind})
	case *ir.MemCopy:
		g.value(v.Dst)
		p := g.save(a)
		g.value(v.Src)
		q := g.save(a)
		g.value(v.Len)
		g.mov(c, a)
		g.reload(dst, p)
		g.reload(src, q)
		g.moveBytes()
	case *ir.MemZero:
		g.value(v.Dst)
		p := g.save(a)
		g.value(v.Len)
		g.mov(c, a)
		g.reload(dst, p)
		g.forward(true)
	case *ir.If:
		other, end := new(label), new(label)
		g.condition(v.Cond, false, other)
		g.block(v.Then)
		if len(v.Else) != 0 {
			g.jump(end)
		}
		g.mark(other)
		g.block(v.Else)
		g.mark(end)
	case *ir.While:
		top, end := new(label), new(label)
		g.mark(top)
		g.condition(v.Cond, false, end)
		g.loopBody(v.Body, top, end)
		g.jump(top)
		g.mark(end)
	case *ir.ForRange:
		if g.byteRange(v) {
			return
		}
		if v.Parallel && g.poolWorkers != nil && !g.inBranch && workerCount(g.fn.fn) > 1 {
			g.loopFacts = append(g.loopFacts, ir.LoopFact{At: v.Pos.String(), Line: v.Pos.Line, How: "multicore", Why: "disjoint checked range split across native workers"})
			g.parallelRange(v)
			return
		}
		if v.Parallel {
			// A single worker executes the entire checked range. Both
			// bounds are evaluated once and the join is synchronous.
			g.loopFacts = append(g.loopFacts, ir.LoopFact{At: v.Pos.String(), Line: v.Pos.Line, How: "single-worker", Why: "native par for uses one contiguous chunk"})
		}
		g.forRange(v)
	case *ir.Switch:
		g.switchOn(v)
	case *ir.Break, *ir.Continue:
		if g.cleaning || len(g.loops) == 0 {
			g.fail("invalid loop exit")
		}
		l := g.loops[len(g.loops)-1]
		g.cleanup(l.cleanup, false)
		if _, ok := v.(*ir.Break); ok {
			g.jump(l.exit)
		} else {
			g.jump(l.next)
		}
	case *ir.Defer:
		if g.cleaning {
			g.fail("nested defer in cleanup")
		}
		g.deferred = append(g.deferred, v)
	case *ir.Return:
		g.returnValue(v.Val, false)
	case *ir.Fail:
		g.returnValue(v.Val, true)
	case *ir.ArenaBlock:
		cap, ok := v.Capacity.(*ir.ConstInt)
		if !ok || cap.Val > maxFrame {
			g.fail("native stack arenas require a bounded constant capacity")
		}
		area := g.reserve(int(cap.Val), 16)
		header := g.local(v.LocalID)
		g.lea(a, fp, area)
		g.store(a, fp, header, 8)
		g.imm(a, 0)
		g.store(a, fp, header+8, 8)
		g.imm(a, cap.Val)
		g.store(a, fp, header+16, 8)
		g.block(v.Body)
	case *ir.Eval:
		g.tempValue(v.Expr)
	default:
		g.fail("unsupported statement %T", s)
	}
}
func (g *compiler) storePlace(x ir.Expr, t ir.Type) {
	if t.Equal(x.Type()) && !aggregate(t) && !t.IsBigEndian() && g.simpleOperand(x, b) {
		g.store(b, a, 0, g.width(t))
		return
	}
	p := g.save(a)
	if aggregate(t) {
		q := g.slot(t)
		g.assign(x, q, t)
		g.reload(dst, p)
		g.lea(src, fp, q)
		g.copyN(g.size(t))
		return
	}
	g.value(x)
	g.convert(x.Type(), t)
	if t.IsBigEndian() {
		g.reverse(g.width(t))
	}
	g.reload(dst, p)
	g.store(a, dst, 0, g.width(t))
}

func (g *compiler) loopBody(body []ir.Stmt, next, end *label) {
	g.loops = append(g.loops, loop{next, end, len(g.deferred)})
	g.block(body)
	g.loops = g.loops[:len(g.loops)-1]
}
func (g *compiler) forRange(v *ir.ForRange) {
	off := g.locals[v.ItemID]
	t := g.fn.fn.LocalByID(v.ItemID).Type
	if r, ok := g.registers[v.ItemID]; ok {
		g.value(v.Start)
		g.convert(v.Start.Type(), t)
		g.mov(r, a)
	} else {
		g.assign(v.Start, off, t)
	}
	g.value(v.End)
	bound := g.save(a)
	g.rangeBody(v, off, t, bound)
}
func (g *compiler) rangeBody(v *ir.ForRange, off int, t ir.Type, bound int) {
	top, next, end := new(label), new(label), new(label)
	g.mark(top)
	g.getLocal(a, v.ItemID, t)
	g.reload(b, bound)
	g.cmp(a, b)
	op := ">="
	if v.Inclusive {
		op = ">"
	}
	cc, _ := compare(op, t.IsSigned())
	g.branch(cc, end)
	g.loopBody(v.Body, next, end)
	g.mark(next)
	g.getLocal(a, v.ItemID, t)
	if v.Inclusive {
		// Avoid wrapping to the first value at the maximum inclusive bound.
		g.reload(b, bound)
		g.cmp(a, b)
		g.branch(equal, end)
	}
	g.lea(a, a, 1)
	if r, ok := g.registers[v.ItemID]; ok {
		g.extend(g.width(t), t.IsSigned())
		g.mov(r, a)
	} else {
		g.store(a, fp, off, g.width(t))
	}
	g.jump(top)
	g.mark(end)
}
func (g *compiler) switchOn(v *ir.Switch) {
	if v.Scrutinee.Type().Kind == ir.TypeEnum {
		g.value(&ir.TagOf{Val: v.Scrutinee, Ty: ir.TyI64})
	} else {
		g.value(v.Scrutinee)
	}
	done := new(label)
	arms := make([]label, len(v.Cases))
	for i, arm := range v.Cases {
		for _, tag := range arm.TagValues {
			g.imm(b, uint64(tag))
			g.cmp(a, b)
			g.branch(equal, &arms[i])
		}
	}
	g.block(v.Default)
	g.jump(done)
	for i, arm := range v.Cases {
		g.mark(&arms[i])
		g.block(arm.Body)
		g.jump(done)
	}
	g.mark(done)
}

func (g *compiler) errorType(t ir.Type) ir.Type {
	if t.ErrType != nil {
		return *t.ErrType
	}
	return ir.TyI32
}
func (g *compiler) valueOffset(t ir.Type) int {
	_, align := g.alignSize(*t.Elem)
	return round(g.size(g.errorType(t)), align)
}
func (g *compiler) returnValue(x ir.Expr, failed bool) {
	if g.inBranch {
		g.fail("return out of a par branch")
	}
	if g.cleaning {
		g.fail("return in deferred block")
	}
	ret := g.fn.fn.Ret
	if g.fn.block.regResult && !failed && x != nil {
		g.value(x)
		g.convert(x.Type(), ret)
		if len(g.deferred) != 0 {
			saved := g.save(a)
			g.cleanup(0, false)
			g.reload(a, saved)
		}
		g.jump(g.end)
		return
	}
	switch {
	case failed:
		if ret.Kind != ir.TypeResult || x == nil {
			g.fail("fail outside a fallible function")
		}
		g.assign(x, g.result, g.errorType(ret))
	case x == nil:
	case ret.Kind == ir.TypeResult && x.Type().Kind != ir.TypeResult:
		if ret.Elem == nil || ret.Elem.Kind == ir.TypeVoid {
			g.tempValue(x)
		} else {
			g.assign(x, g.result+g.valueOffset(ret), *ret.Elem)
		}
	case ret.Kind == ir.TypeVoid:
		g.tempValue(x)
	default:
		g.assign(x, g.result, ret)
		if ret.Kind == ir.TypeResult {
			success := new(label)
			g.load(a, fp, g.result, g.width(g.errorType(ret)), false)
			g.test(a)
			g.branch(equal, success)
			g.cleanup(0, true)
			g.jump(g.end)
			g.mark(success)
		}
	}
	g.cleanup(0, failed)
	g.jump(g.end)
}
func (g *compiler) propagate(v *ir.TryExpr, out int) {
	operand, ret := v.Operand.Type(), g.fn.fn.Ret
	fallible := ret.Kind == ir.TypeResult
	if g.inBranch && fallible {
		g.fail("propagation out of a par branch")
	}
	if g.cleaning || operand.Kind != ir.TypeResult || (fallible && !g.errorType(operand).Equal(g.errorType(ret))) {
		g.fail("unsupported propagation from %s to %s", operand, ret)
	}
	p := g.tempValue(v.Operand)
	width := g.width(g.errorType(operand))
	g.load(a, fp, p, width, false)
	success := new(label)
	g.test(a)
	g.branch(equal, success)
	if fallible {
		g.store(a, fp, g.result, width)
		g.cleanup(0, true)
		g.jump(g.end)
	} else {
		// A non-fallible caller runs its error cleanups before trapping.
		g.cleanup(0, true)
		g.jump(&g.trap)
	}
	g.mark(success)
	if n := g.size(v.Type()); n != 0 {
		g.transfer(out, p+g.valueOffset(operand), n)
	}
}
