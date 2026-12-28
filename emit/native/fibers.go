package native

import "github.com/odvcencio/kuda/ir"

const (
	stackBytes   = 1 << 20
	fiberSlots   = 128 // includes the initial thread
	stackReserve = 16 << 10
)

// A child starts exactly as if it had returned from the switch stub.
// The loader reserves zero-fill pages. Only stacks that run are touched.
func (g *compiler) startStack(slots []int) {
	g.reload(a, slots[0])
	g.imm(b, fiberSlots)
	g.cmp(a, b)
	g.branch(aboveEq, &g.trap)
	g.test(a)
	g.branch(equal, &g.trap)
	g.imm(b, stackBytes)
	g.mul(a, b)
	g.address(b, g.stacks)
	g.add(a, b)
	g.lea(a, a, -16)
	g.reload(b, slots[1])
	g.store(b, a, 0, 8)
	g.reload(b, slots[2])
	g.store(b, a, 8, 8)
}

func (g *compiler) restoreStack(slots []int) {
	g.scopedAddress(b)
	g.reload(a, slots[1])
	g.store(a, b, 16, 8)
	if g.guard == nil {
		return
	}
	g.reload(a, slots[0])
	root := new(label)
	g.test(a)
	g.branch(equal, root)
	g.imm(b, stackBytes)
	g.mul(a, b)
	g.address(b, g.stacks)
	g.add(a, b)
	g.lea(a, a, -stackBytes+stackReserve)
	g.mark(root)
	if g.poolWorkers != nil {
		g.store(a, worker, stackFloor, 8)
	} else {
		g.address(b, g.guard)
		g.store(a, b, 0, 8)
	}
}

func (g *compiler) emitSwitcher() {
	// The saved frame ends in FP and return address on both ISAs.
	// Preserve the allocator registers below those words across a park.
	g.mark(&g.switcher)
	at := g.begin()
	fn := g.functions["Pick"]
	g.frame(at, fn.block.size+savedRegs*8)
	for i := range savedRegs {
		g.store(saved0+reg(i), fp, -8*(i+1), 8)
	}
	if g.poolWorkers != nil {
		g.lea(sp, worker, workerBytes-fn.block.size)
	}
	g.store(fp, sp, fn.block.params[0], 8)
	g.scopedAddress(b)
	g.load(a, b, 16, 8, false)
	g.store(a, sp, fn.block.params[1], 8)
	g.mov(a, sp)
	g.call(&fn.entry)
	g.load(fp, sp, 0, 8, false)
	for i := range savedRegs {
		g.load(saved0+reg(i), fp, -8*(i+1), 8, false)
	}
	g.ret()
}

func (g *compiler) rtCall(name string, args ...reg) {
	fn := g.linux().functions[name]
	if fn == nil || len(fn.fn.Params) != len(args) {
		g.fail("invalid runtime call %s", name)
	}
	mark := g.stack
	p := g.reserve(fn.block.size, 16)
	for i, r := range args {
		g.store(r, fp, p+fn.block.params[i], 8)
	}
	g.lea(a, fp, p)
	g.call(&fn.entry)
	g.stack = mark
}

func (g *compiler) parallel(v *ir.ParBlock) {
	g.parallelBranches(len(v.Branches), func(i int) { g.block(v.Branches[i]) })
}
func (g *compiler) parallelBranches(n int, emit func(int)) {
	g.service = "par"
	after := new(label)
	g.schedulerLock(true)
	entries := make([]label, n)
	for i := range entries {
		g.address(b, &entries[i])
		g.scopedAddress(c)
		g.load(c, c, 16, 8, false)
		g.rtCall("Spawn", fp, b, c)
	}
	g.rtCall("Join")
	g.jump(after)
	// A suspended parent keeps captures alive. Branches use its frame
	// pointer for locals, disjoint temporaries, and private call stacks.
	// The join guarantees that all this space is reusable afterwards.
	outerDefers, outerLoops, outerBranch := g.deferred, g.loops, g.inBranch
	g.deferred, g.loops, g.inBranch = nil, nil, true
	for i := range entries {
		g.mark(&entries[i])
		g.stack = g.peak
		emit(i)
		g.rtCall("Done")
		g.jump(&g.trap)
	}
	g.deferred, g.loops, g.inBranch = outerDefers, outerLoops, outerBranch
	g.mark(after)
}

// Preallocate channel backing storage once per invocation. It must
// survive statement scratch reuse and remain private across recursion.
func visitStatements(body []ir.Stmt, visit func(ir.Stmt)) {
	walk := func(b []ir.Stmt) { visitStatements(b, visit) }
	for _, s := range body {
		visit(s)
		switch x := s.(type) {
		case *ir.If:
			walk(x.Then)
			walk(x.Else)
		case *ir.While:
			walk(x.Body)
		case *ir.ForRange:
			walk(x.Body)
		case *ir.ArenaBlock:
			walk(x.Body)
		case *ir.Defer:
			walk(x.Body)
		case *ir.Switch:
			for _, arm := range x.Cases {
				walk(arm.Body)
			}
			walk(x.Default)
		case *ir.AltBlock:
			for _, arm := range x.Arms {
				walk(arm.Body)
			}
		case *ir.ParBlock:
			for _, br := range x.Branches {
				walk(br)
			}
		}
	}
}
