package native

import (
	_ "embed"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

//go:embed linux.kd
var linuxSource []byte

// Runtime symbols (especially the syscall intrinsics) have a separate
// namespace. No user extern or similarly named application function can
// resolve to a private runtime symbol.
func (g *compiler) linux() *compiler {
	if g.target.OS != "linux" || g.private {
		g.fail("unsupported native Linux runtime operation")
	}
	if g.rt != nil {
		return g.rt
	}
	mod, _, err := frontend.Compile("native/linux.kd", linuxSource)
	if err != nil {
		g.fail("invalid embedded Linux runtime: %v", err)
	}
	layout, err := ir.LayoutForTarget(mod, 8)
	if err != nil {
		g.fail("runtime layout: %v", err)
	}
	rt := &compiler{assembler: g.assembler, mod: mod, private: true,
		functions: map[string]*routine{}, globals: map[int]*label{},
		structs: layout.StructByName, enums: layout.EnumByName,
		disk: g.diskState(), guard: g.guard}
	if g.guard != nil {
		rt.stacks = g.data((fiberSlots-1)*stackBytes, 16)
	}
	for _, fn := range mod.Funcs {
		rt.functions[fn.Name] = &routine{fn: fn, block: rt.blockLayout(fn)}
	}
	// The runtime is linked on first use, after process initialization.
	// Its globals must therefore use only loader-zeroed storage.
	if g.poolWorkers != nil {
		rt.tls = map[int]int{}
	}
	for _, v := range mod.Globals {
		if g.poolWorkers != nil {
			if off, ok := map[string]int{"current": activeFiber, "quantum": ioQuantum, "pollfds": pollBuffer}[v.Name]; ok {
				rt.tls[v.ID] = off
				continue
			}
		}
		start := len(g.code)
		rt.global(v)
		if len(g.code) != start {
			g.fail("nonzero runtime initializer: %s", v.Name)
		}
	}
	if g.poolWorkers != nil && len(rt.tls) != 3 {
		g.fail("incomplete native worker globals")
	}
	g.rt = rt
	return rt
}

func (g *compiler) linkLinux() {
	rt := g.rt
	if rt == nil {
		return
	}
	for {
		added := false
		for _, f := range rt.mod.Funcs {
			fn := rt.functions[f.Name]
			if fn.entry.section == undefined && rt.needed(&fn.entry) {
				rt.function(fn)
				if rt.switcher.section == undefined && rt.needed(&rt.switcher) {
					rt.emitSwitcher()
				}
				added = true
			}
		}
		if !added {
			break
		}
	}
	rt.runtime()
}

var linuxCalls = map[string]string{
	"os::cpu_count": "CPUCount", "sys::cpu_count": "CPUCount", "par::cpu_count": "CPUCount",
	"cancel::token": "Token", "cancel::trigger": "Trigger", "cancel::is_cancelled": "Cancelled",
	"net::peer_addr": "PeerAddr", "net::udp_bind": "UDPBind", "net::udp_recv_from": "UDPRecvFrom",
	"net::udp_send_to": "UDPSendTo", "net::poll": "Poll",
	"net::listen": "Listen", "net::dial": "Dial", "net::dial_timeout": "DialTimeout",
	"net::local_port": "LocalPort", "net::accept": "Accept", "net::accept_timeout": "AcceptTimeout",
	"net::read": "Read", "net::read_timeout": "ReadTimeout", "net::write": "Write",
	"net::write_timeout": "WriteTimeout", "net::close": "Close", "net::shutdown": "Shutdown",
}

func (g *compiler) clockNS(id uint64) {
	ts := g.reserve(16, 8)
	g.imm(a, id)
	g.lea(b, fp, ts)
	g.sys(0, 228, 113)
	g.test(a)
	g.branch(notEqual, &g.trap)
	g.reload(a, ts)
	g.imm(b, 1000000000)
	g.mul(a, b)
	g.reload(b, ts+8)
	g.add(a, b)
}

// Linux syscall numbers for amd64 and arm64. Only the private module
// above may request these operations. Slices lower to (address, length).
var linuxOps = map[string][2]int{
	"affinity": {204, 123},
	"eventFD":  {290, 19}, "notifyFD": {1, 64}, "drainFD": {0, 63},
	"peerFD": {52, 205}, "datagramOut": {44, 206}, "datagramIn": {45, 207},
	"socket": {41, 198}, "connectFD": {42, 203}, "acceptFD": {288, 242},
	"sendFD": {44, 206}, "recvFD": {45, 207}, "shutdownFD": {48, 210},
	"bindFD": {49, 200}, "listenFD": {50, 201}, "localFD": {51, 204},
	"setOpt": {54, 208}, "getOpt": {55, 209}, "closeFD": {3, 57},
}

func (g *compiler) linuxIntrinsic(x *ir.Call, out int) {
	if g.workerIntrinsic(x.FuncName, out) {
		return
	}
	var slots []int
	for _, arg := range x.Args {
		p := g.tempValue(arg)
		if arg.Type().Kind == ir.TypeSlice {
			slots = append(slots, p, p+8)
		} else {
			g.scalar(fp, p, arg.Type())
			slots = append(slots, g.save(a))
		}
	}
	switch x.FuncName {
	case "ticks":
		g.clockNS(1)
	case "park":
		g.call(&g.switcher)
		return
	case "newFrame":
		g.startStack(slots)
	case "restore":
		g.restoreStack(slots)
		return
	case "waitEvents":
		g.pollEvents(slots)
	default:
		ids, ok := linuxOps[x.FuncName]
		if !ok || len(slots) > 6 {
			g.fail("unknown Linux runtime intrinsic %s", x.FuncName)
		}
		regs := []reg{a, b, c, f, d, e}
		if g.arm {
			regs = []reg{a, b, c, d, e, f}
		}
		for i, slot := range slots {
			g.reload(regs[i], slot)
		}
		g.sys(0, ids[0], ids[1])
	}
	g.store(a, fp, out, 8)
}

func (g *compiler) pollEvents(slots []int) {
	// ppoll takes a relative timespec or NULL for no deadline. The
	// scheduler recomputes remaining time on every retry, including EINTR.
	ts := g.reserve(16, 8)
	ready := new(label)
	g.imm(c, 0)
	g.reload(a, slots[2])
	g.test(a)
	g.branch(less, ready)
	g.imm(b, 1000000000)
	g.divmod(false)
	g.store(a, fp, ts, 8)
	g.store(c, fp, ts+8, 8)
	g.lea(c, fp, ts)
	g.mark(ready)
	g.reload(a, slots[0])
	g.reload(b, slots[1])
	g.imm(g.linuxFourth(), 0)
	if g.arm {
		g.imm(e, 8)
	} else {
		g.imm(d, 8)
	}
	g.sys(0, 271, 73)
}

func (g *compiler) environment(x *ir.Call, out int) {
	key, n, _ := g.bounds(x.Args[0])
	offset, _ := g.optionalLayout(x.Type())
	g.clear(out, g.size(x.Type()))
	next, scan, matched, count, found, done := new(label), new(label), new(label), new(label), new(label), new(label)
	g.reload(a, n)
	g.test(a)
	g.branch(equal, done)
	g.address(b, g.args)
	g.load(a, b, 0, 8, false)
	g.load(d, b, 8, 8, false)
	g.imm(b, 8)
	g.mul(a, b)
	g.add(d, a)
	g.mark(next)
	g.lea(d, d, 8)
	g.load(src, d, 0, 8, false)
	g.test(src)
	g.branch(equal, done)
	g.reload(dst, key)
	g.reload(c, n)
	g.mark(scan)
	g.load(a, src, 0, 1, false)
	g.test(c)
	g.branch(equal, matched)
	g.test(a)
	g.branch(equal, next)
	g.imm(b, '=')
	g.cmp(a, b)
	g.branch(equal, next)
	g.load(b, dst, 0, 1, false)
	g.cmp(a, b)
	g.branch(notEqual, next)
	g.lea(src, src, 1)
	g.lea(dst, dst, 1)
	g.lea(c, c, -1)
	g.jump(scan)
	g.mark(matched)
	g.imm(b, '=')
	g.cmp(a, b)
	g.branch(notEqual, next)
	g.lea(src, src, 1)
	g.mov(dst, src)
	g.mark(count)
	g.load(a, dst, 0, 1, false)
	g.test(a)
	g.branch(equal, found)
	g.lea(dst, dst, 1)
	g.jump(count)
	g.mark(found)
	g.sub(dst, src)
	g.imm(a, 1)
	g.store(a, fp, out, 1)
	g.store(src, fp, out+offset, 8)
	g.store(dst, fp, out+offset+8, 8)
	g.mark(done)
}
