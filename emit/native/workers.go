package native

import (
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// R15/X28 points at the current worker throughout native code. The poll
// array has room for 128 fibers with up to 256 extra descriptors each.
// The high end of each block is a private scheduler stack. Switching to
// it before publishing a finished fiber makes its stack safe to reuse.
const (
	workerNumber = 0
	stackFloor   = 8
	diskCeiling  = 16
	activeFiber  = 24
	ioQuantum    = 32
	pollBuffer   = 48
	workerBytes  = 384 << 10
)

type workerPool struct {
	n                 int
	memory            *label
	scheduler, writes mutex
}
type mutex struct {
	word         *label
	lock, unlock label
}

func workerCount(main *ir.Func) int { return threadBudget(main, 4) }
func threadBudget(main *ir.Func, fallback int) int {
	for _, attr := range main.Attrs {
		s := strings.TrimPrefix(strings.TrimSpace(attr), "@")
		if !strings.HasPrefix(s, "budget(") {
			continue
		}
		for part := range strings.SplitSeq(strings.TrimSuffix(strings.TrimPrefix(s, "budget("), ")"), ",") {
			key, v, _ := strings.Cut(part, "=")
			if strings.TrimSpace(key) == "threads" {
				n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
				return int(max(1, min(n, 64)))
			}
		}
	}
	return fallback
}

func (g *compiler) startWorkers(n int) {
	if n <= 1 {
		return
	}
	g.poolWorkers = &workerPool{n: n}
	rt := g.linux()
	w := g.poolWorkers
	w.memory = g.data(n*workerBytes, 16)
	g.address(worker, w.memory)
	// Initialize every notification descriptor before the first clone.
	g.mov(a, sp)
	g.call(&rt.functions["Start"].entry)
	next, child, done := new(label), new(label), new(label)
	g.imm(a, 1)
	g.lea(sp, sp, -16)
	g.mark(next)
	g.store(a, sp, 0, 8)
	g.imm(b, workerBytes)
	g.mul(a, b)
	g.add(a, worker)
	g.lea(b, a, workerBytes)
	// CLONE_VM | FS | FILES | SIGHAND | THREAD | SYSVSEM. Native
	// workers have no libc TLS and never return through the caller.
	g.imm(a, 0x50f00)
	g.imm(c, 0)
	g.imm(d, 0)
	g.imm(e, 0)
	g.imm(f, 0)
	g.sys(0, 56, 220)
	g.test(a)
	g.branch(less, &g.trap)
	g.branch(equal, child)
	g.load(a, sp, 0, 8, false)
	g.lea(a, a, 1)
	g.imm(b, uint64(n))
	g.cmp(a, b)
	g.branch(below, next)
	g.lea(sp, sp, 16)
	g.jump(done)
	g.mark(child)
	g.mov(fp, sp)
	g.lea(worker, sp, -workerBytes)
	g.address(b, w.memory)
	g.mov(a, worker)
	g.sub(a, b)
	g.imm(b, workerBytes)
	g.divmod(false)
	g.store(a, worker, workerNumber, 8)
	g.mov(a, sp)
	g.call(&rt.functions["Start"].entry)
	g.jump(&g.trap)
	g.mark(done)
}

func (g *compiler) workerIntrinsic(name string, out int) bool {
	switch name {
	case "workerIndex":
		if g.poolWorkers != nil {
			g.load(a, worker, workerNumber, 8, false)
		} else {
			g.imm(a, 0)
		}
	case "workerCount":
		n := 1
		if g.poolWorkers != nil {
			n = g.poolWorkers.n
		}
		g.imm(a, uint64(n))
	case "acquire":
		g.schedulerLock(true)
		return true
	case "release":
		g.schedulerLock(false)
		return true
	default:
		return false
	}
	g.store(a, fp, out, 8)
	return true
}

func (g *compiler) schedulerLock(lock bool) {
	if w := g.poolWorkers; w != nil {
		g.mutexCall(&w.scheduler, lock)
	}
}
func (g *compiler) writeLock(lock bool) {
	if w := g.poolWorkers; w != nil {
		g.mutexCall(&w.writes, lock)
	}
}
func (g *compiler) mutexCall(m *mutex, lock bool) {
	if m.word == nil {
		m.word = g.data(4, 4)
	}
	if lock {
		g.call(&m.lock)
	} else {
		g.call(&m.unlock)
	}
}

// Exchange a 32-bit mutex word at dst with a, with acquire/release
// ordering. The old value is returned in a.
func (g *compiler) exchange() {
	if g.arm {
		g.word(0x885ffcec) // ldaxr w12,[x7]
		g.word(0x880dfce0) // stlxr w13,w0,[x7]
		g.word(0x35ffffcd) // cbnz w13,.-8
		g.word(0x2a0c03e0) // mov w0,w12
	} else {
		g.bytes(0x87, 0x07) // xchg eax,[rdi]
	}
}

// 0 free, 1 uncontended, 2 possible sleepers. The timed I/O path never
// holds this lock over ppoll. FUTEX_WAIT checks the value atomically
// with sleeping, so an unlock before the wait cannot lose a wakeup.
func (g *compiler) emitMutex(m *mutex) {
	if m.word == nil {
		return
	}
	g.mark(&m.lock)
	g.frame(g.begin(), 0)
	acquired, retry := new(label), new(label)
	g.address(dst, m.word)
	g.imm(a, 1)
	g.exchange()
	g.test(a)
	g.branch(equal, acquired)
	g.mark(retry)
	g.imm(a, 2)
	g.exchange()
	g.test(a)
	g.branch(equal, acquired)
	g.mov(a, dst)
	g.imm(b, 128)
	g.imm(c, 2)
	g.imm(g.linuxFourth(), 0)
	g.sys(0, 202, 98)
	g.jump(retry)
	g.mark(acquired)
	g.ret()
	g.mark(&m.unlock)
	g.frame(g.begin(), 0)
	g.address(dst, m.word)
	g.imm(a, 0)
	g.exchange()
	g.imm(b, 2)
	g.cmp(a, b)
	end := new(label)
	g.branch(notEqual, end)
	g.mov(a, dst)
	g.imm(b, 129)
	g.imm(c, 1)
	g.sys(0, 202, 98)
	g.mark(end)
	g.ret()
}

func (g *compiler) scopedAddress(r reg) {
	if g.poolWorkers != nil {
		g.mov(r, worker)
	} else {
		g.address(r, g.diskState())
	}
}
