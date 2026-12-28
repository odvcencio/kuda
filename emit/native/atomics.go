package native

import "github.com/odvcencio/kuda/ir"

// Evaluate all operands before starting an exclusive reservation. The
// result of a read-modify-write operation is the previous word, except
// for compare-and-swap, which reports whether it made the store.
func (g *compiler) atomicCall(x *ir.Call, out int) {
	op := x.FuncName
	argc := map[string]int{"atomic::fence": 0, "atomic::load_i64": 1, "atomic::store_i64": 2,
		"atomic::xchg_i64": 2, "atomic::add_i64": 2, "atomic::sub_i64": 2, "atomic::cas_i64": 3}
	n, ok := argc[op]
	if !ok || len(x.Args) != n || g.target.OS != "linux" {
		g.fail("unsupported atomic operation %q", op)
	}
	if n == 0 {
		if g.arm {
			g.word(0xd5033bbf)
		} else {
			g.bytes(0x0f, 0xae, 0xf0)
		} // DMB ISH / MFENCE
		return
	}
	var args [3]int
	for i, arg := range x.Args {
		g.value(arg)
		args[i] = g.save(a)
	}
	g.reload(dst, args[0])
	if n >= 2 {
		g.reload(b, args[n-1])
	}
	if n == 3 {
		g.reload(d, args[1])
	}
	if g.arm {
		g.armAtomic(op)
	} else {
		switch op {
		case "atomic::load_i64":
			g.load(a, dst, 0, 8, false)
		case "atomic::cas_i64":
			g.mov(a, d)
			g.bytes(0xf0, 0x48, 0x0f, 0xb1, 0x0f) // lock cmpxchg [rdi],rcx
			g.flag(equal)
		case "atomic::add_i64", "atomic::sub_i64":
			g.mov(a, b)
			if op == "atomic::sub_i64" {
				g.negate(a)
			}
			g.bytes(0xf0, 0x48, 0x0f, 0xc1, 0x07) // lock xadd [rdi],rax
		default:
			g.mov(a, b)
			g.bytes(0x48, 0x87, 0x07) // xchg [rdi],rax
		}
	}
	if op != "atomic::store_i64" {
		g.store(a, fp, out, g.width(x.Ty))
	}
}

func (g *compiler) armAtomic(op string) {
	switch op {
	case "atomic::load_i64":
		g.word(0xc8dffce0) // ldar x0,[x7]
		return
	case "atomic::store_i64":
		g.word(0xc89ffce1) // stlr x1,[x7]
		return
	}
	retry, miss, done := new(label), new(label), new(label)
	g.mark(retry)
	g.word(0xc85ffce0) // ldaxr x0,[x7]
	if op == "atomic::cas_i64" {
		g.cmp(a, d)
		g.branch(notEqual, miss)
	}
	g.mov(e, b)
	if op == "atomic::add_i64" {
		g.add(e, a)
	}
	if op == "atomic::sub_i64" {
		g.mov(e, a)
		g.sub(e, b)
	}
	g.word(0xc802fce4) // stlxr w2,x4,[x7]
	g.test(c)
	g.branch(notEqual, retry)
	if op == "atomic::cas_i64" {
		g.imm(a, 1)
		g.jump(done)
		g.mark(miss)
		g.word(0xd5033f5f) // clrex
		g.imm(a, 0)
		g.mark(done)
	}
}
