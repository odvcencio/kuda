package native

import "github.com/odvcencio/kuda/ir"

// Buffered channels keep aligned, inline elements in the owning frame.
const (
	readIndex  = 0
	writeIndex = 8
	capacity   = 16
	count      = 24
	ring       = 32
)

func (g *compiler) reserveChannels() {
	g.channels = nil
	visitStatements(g.fn.fn.Body, func(s ir.Stmt) {
		l, ok := s.(*ir.LocalSet)
		if !ok {
			return
		}
		ch, ok := l.Val.(*ir.ChanMake)
		if !ok {
			return
		}
		if g.target.OS != "linux" {
			g.fail("unsupported channel target")
		}
		cap, ok := ch.Cap.(*ir.ConstInt)
		if !ok || ch.Ty.Elem == nil || cap.Val > maxFrame {
			g.fail("channels require a bounded constant capacity")
		}
		if g.channels == nil {
			g.channels = map[*ir.ChanMake]int{}
		}
		size := g.size(*ch.Ty.Elem)
		if size > maxFrame || int(cap.Val) > (maxFrame-ring)/max(1, size) {
			g.fail("channel storage exceeds frame limit")
		}
		g.channels[ch] = g.reserve(ring+int(cap.Val)*size, 16)
	})
}

func (g *compiler) makeChannel(ch *ir.ChanMake, out int) {
	off, ok := g.channels[ch]
	if !ok {
		g.fail("native channels require a local binding")
	}
	g.clear(off, ring)
	g.value(ch.Cap)
	g.store(a, fp, off+capacity, 8)
	g.lea(a, fp, off)
	g.store(a, fp, out, 8)
}

type channelOp struct {
	ch, value, width int
	send             bool
}

func (g *compiler) channelOp(ch, val ir.Expr, out int) channelOp {
	if ch.Type().Kind != ir.TypeChan || ch.Type().Elem == nil {
		g.fail("expected channel")
	}
	g.value(ch)
	g.test(a)
	g.branch(equal, &g.trap)
	op := channelOp{ch: g.save(a), width: g.size(*ch.Type().Elem), send: val != nil, value: out}
	if val != nil {
		op.value = g.slot(*ch.Type().Elem)
		g.assign(val, op.value, *ch.Type().Elem)
	}
	return op
}

// Zero-capacity channels use readIndex/writeIndex as heads of two
// intrusive lists. One record per suspended arm lives on the blocked
// caller's stack. All arms in an alt share a single completion word.
const (
	nextOffer  = 0
	payload    = 8
	completion = 16
	armNumber  = 24
	offerBytes = 32
)

func (op channelOp) queue() int {
	if op.send {
		return writeIndex
	}
	return readIndex
}

// A fiber links only after every probe failed and unlinks all its arms
// before running user code. Wakeups can be spurious.
func (g *compiler) suspend(ops []channelOp, targets []label, deadline int) {
	chosen := g.reserve(8, 8)
	g.clear(chosen, 8)
	offers := make([]int, len(ops))
	for i, op := range ops {
		if op.ch == 0 {
			continue
		}
		p := g.reserve(offerBytes, 8)
		offers[i] = p
		skip := new(label)
		g.reload(d, op.ch)
		g.load(a, d, capacity, 8, false)
		g.test(a)
		g.branch(notEqual, skip)
		g.load(a, d, op.queue(), 8, false)
		g.store(a, fp, p+nextOffer, 8)
		g.lea(a, fp, op.value)
		g.store(a, fp, p+payload, 8)
		g.lea(a, fp, chosen)
		g.store(a, fp, p+completion, 8)
		g.imm(a, uint64(i+1))
		g.store(a, fp, p+armNumber, 8)
		g.lea(a, fp, p)
		g.store(a, d, op.queue(), 8)
		g.mark(skip)
	}
	if len(ops) == 1 && ops[0].ch != 0 {
		g.reload(a, ops[0].ch)
	} else {
		g.imm(a, 0)
	}
	g.imm(b, 0)
	if deadline != 0 {
		g.reload(b, deadline)
	}
	g.rtCall("Block", a, b)
	for i, op := range ops {
		if op.ch == 0 {
			continue
		}
		skip, scan := new(label), new(label)
		g.reload(d, op.ch)
		g.load(a, d, capacity, 8, false)
		g.test(a)
		g.branch(notEqual, skip)
		g.lea(d, d, op.queue())
		g.lea(b, fp, offers[i])
		g.mark(scan)
		g.mov(c, d)
		g.load(d, c, 0, 8, false)
		g.test(d)
		g.branch(equal, &g.trap)
		g.cmp(d, b)
		g.branch(notEqual, scan)
		g.load(a, d, nextOffer, 8, false)
		g.store(a, c, 0, 8)
		g.mark(skip)
	}
	g.reload(a, chosen)
	for i, op := range ops {
		if op.ch == 0 {
			continue
		}
		g.imm(b, uint64(i+1))
		g.cmp(a, b)
		g.branch(equal, &targets[i])
	}
}

func (g *compiler) rendezvous(op channelOp, unavailable *label) {
	scan, match := new(label), new(label)
	g.load(d, d, readIndex+writeIndex-op.queue(), 8, false)
	g.mark(scan)
	g.test(d)
	g.branch(equal, unavailable)
	g.load(c, d, completion, 8, false)
	g.load(a, c, 0, 8, false)
	g.test(a)
	g.branch(equal, match)
	g.load(d, d, nextOffer, 8, false)
	g.jump(scan)
	g.mark(match)
	g.load(a, d, armNumber, 8, false)
	g.store(a, c, 0, 8)
	g.load(a, d, payload, 8, false)
	g.copyElement(op)
}

func (g *compiler) copyElement(op channelOp) {
	if op.send {
		g.mov(dst, a)
		g.lea(src, fp, op.value)
	} else {
		g.mov(src, a)
		g.lea(dst, fp, op.value)
	}
	g.copyN(op.width)
}

// No context switch is possible between checking the ring and committing
// the copy. A failed probe has no observable effect.
func (g *compiler) probe(op channelOp, unavailable *label) {
	g.reload(d, op.ch)
	g.load(b, d, capacity, 8, false)
	buffered, wake := new(label), new(label)
	g.test(b)
	g.branch(notEqual, buffered)
	g.rendezvous(op, unavailable)
	g.jump(wake)
	g.mark(buffered)
	g.load(c, d, count, 8, false)
	if op.send {
		g.cmp(c, b)
		g.branch(aboveEq, unavailable)
		g.lea(c, c, 1)
	} else {
		g.test(c)
		g.branch(equal, unavailable)
		g.lea(c, c, -1)
	}
	g.store(c, d, count, 8)
	g.load(a, d, op.queue(), 8, false)
	g.lea(c, a, 1)
	keep := new(label)
	g.cmp(c, b)
	g.branch(below, keep)
	g.imm(c, 0)
	g.mark(keep)
	g.store(c, d, op.queue(), 8)
	g.imm(b, uint64(op.width))
	g.mul(a, b)
	g.add(a, d)
	g.lea(a, a, ring)
	g.copyElement(op)
	g.mark(wake)
	g.reload(d, op.ch)
	g.rtCall("Wake", d)
}

func (g *compiler) communicate(ch, val ir.Expr, out int) {
	g.service = "channel"
	op := g.channelOp(ch, val, out)
	g.schedulerLock(true)
	blocked, again := new(label), new(label)
	var done [1]label
	g.mark(again)
	g.probe(op, blocked)
	g.jump(&done[0])
	g.mark(blocked)
	g.suspend([]channelOp{op}, done[:], 0)
	g.jump(again)
	g.mark(&done[0])
	g.schedulerLock(false)
}

func (g *compiler) alternate(v *ir.AltBlock) {
	g.service = "alt"
	ops := make([]channelOp, len(v.Arms))
	labels := make([]label, len(v.Arms))
	var fallback, timeout *label
	deadline := 0
	for i, arm := range v.Arms {
		switch {
		case arm.IsDefault:
			fallback = &labels[i]
		case arm.IsSend || arm.IsRecv:
			out := 0
			if arm.IsRecv {
				if arm.BindID >= 0 {
					out = g.local(arm.BindID)
				} else {
					out = g.slot(*arm.Channel.Type().Elem)
				}
			}
			ops[i] = g.channelOp(arm.Channel, arm.SendVal, out)
		default:
			call, ok := arm.Channel.(*ir.Call)
			if !ok || call.FuncName != "timeout" || len(call.Args) != 1 || timeout != nil {
				g.fail("unsupported alt arm")
			}
			timeout = &labels[i]
			g.value(call.Args[0])
			duration := g.save(a)
			g.clockNS(1)
			g.reload(b, duration)
			g.add(a, b)
			deadline = g.save(a)
		}
	}
	g.schedulerLock(true)
	again, done := new(label), new(label)
	g.mark(again)
	for i, op := range ops {
		if op.ch == 0 {
			continue
		}
		next := new(label)
		g.probe(op, next)
		g.jump(&labels[i])
		g.mark(next)
	}
	if timeout != nil {
		g.clockNS(1)
		g.reload(b, deadline)
		g.cmp(a, b)
		g.branch(aboveEq, timeout)
	} else {
		g.imm(b, 0)
	}
	if fallback != nil {
		g.jump(fallback)
	} else {
		// Wait for any channel change, or only the timer for a pure sleep.
		if timeout != nil && len(ops) == 1 {
			g.imm(a, 1)
			g.rtCall("Block", a, b)
		} else {
			g.suspend(ops, labels, deadline)
		}
		g.jump(again)
	}
	for i, arm := range v.Arms {
		g.mark(&labels[i])
		g.schedulerLock(false)
		g.block(arm.Body)
		g.jump(done)
	}
	g.mark(done)
}
