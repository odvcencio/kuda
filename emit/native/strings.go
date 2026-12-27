package native

import "github.com/odvcencio/kuda/ir"

// Match raw UTF-8 bytes. Each operand is evaluated once, including the
// empty-needle path. The subtraction is guarded to prevent underflow.
func (g *compiler) searchString(x *ir.Call, out int) {
	if x.FuncName == "str::eq" {
		g.same(x.Args[0], x.Args[1])
		g.store(a, fp, out, 1)
		return
	}
	hay, n, _ := g.bounds(x.Args[0])
	needle, k, _ := g.bounds(x.Args[1])
	next, matched, miss, done := new(label), new(label), new(label), new(label)
	g.reload(a, n)
	g.reload(b, k)
	g.cmp(a, b)
	g.branch(below, miss)
	g.sub(a, b)
	last := g.save(a)
	g.imm(a, 0)
	index := g.save(a)
	g.mark(next)
	g.reload(src, hay)
	g.add(src, a)
	g.reload(dst, needle)
	g.reload(c, k)
	g.equalBytes()
	g.test(a)
	g.branch(notEqual, matched)
	if x.FuncName != "str::starts_with" {
		g.reload(a, index)
		g.reload(b, last)
		g.cmp(a, b)
		g.branch(aboveEq, miss)
		g.lea(a, a, 1)
		g.store(a, fp, index, 8)
		g.jump(next)
	}
	g.mark(miss)
	if x.FuncName == "str::index_of" {
		g.imm(a, ^uint64(0))
	} else {
		g.imm(a, 0)
	}
	g.jump(done)
	g.mark(matched)
	if x.FuncName == "str::index_of" {
		g.reload(a, index)
	} else {
		g.imm(a, 1)
	}
	g.mark(done)
	g.store(a, fp, out, g.width(x.Ty))
}

// stringView builds a non-owning byte range. str.slice clamps its end and
// str.split_line excludes LF and a preceding CR, including a final lone CR.
func (g *compiler) stringView(args []ir.Expr, out int) {
	ptr, n, _ := g.bounds(args[0])
	g.value(args[1])
	start := g.save(a)
	if len(args) == 3 {
		g.value(args[2])
		g.mov(d, a)
	}
	empty, store := new(label), new(label)
	g.reload(src, ptr)
	g.reload(c, start)
	g.reload(b, n)
	g.test(src)
	g.branch(equal, empty)
	g.cmp(c, b)
	g.branch(aboveEq, empty)
	if len(args) == 3 {
		g.cmp(d, c)
		g.branch(belowEq, empty)
		clamped := new(label)
		g.cmp(d, b)
		g.branch(aboveEq, clamped)
		g.mov(b, d)
		g.mark(clamped)
	}
	g.add(src, c)
	g.sub(b, c)
	if len(args) == 2 {
		scan, trim := new(label), new(label)
		g.mov(dst, src)
		g.mark(scan)
		g.load(a, dst, 0, 1, false)
		g.imm(c, '\n')
		g.cmp(a, c)
		g.branch(equal, trim)
		g.lea(dst, dst, 1)
		g.lea(b, b, -1)
		g.test(b)
		g.branch(notEqual, scan)
		g.mark(trim)
		g.mov(b, dst)
		g.sub(b, src)
		g.test(b)
		g.branch(equal, store)
		g.load(a, dst, -1, 1, false)
		g.imm(c, '\r')
		g.cmp(a, c)
		g.branch(notEqual, store)
		g.lea(b, b, -1)
	}
	g.jump(store)
	g.mark(empty)
	g.imm(b, 0)
	g.mark(store)
	g.store(src, fp, out, 8)
	g.store(b, fp, out+8, 8)
}

// parseI64 accepts one optional sign followed by ASCII decimal digits.
// Both signed limits have the same quotient by ten. Checking that prefix
// before multiplying allows -2^63 without ever overflowing a machine word.
func (g *compiler) parseI64(x *ir.Call, out int) {
	ptr, n, _ := g.bounds(x.Args[0])
	off, _ := g.optionalLayout(x.Ty)
	g.clear(out, g.size(x.Ty))
	plus, sign, digits := new(label), new(label), new(label)
	safe, positive, done := new(label), new(label), new(label)
	g.reload(src, ptr)
	g.reload(c, n)
	g.test(c)
	g.branch(equal, done)
	g.imm(e, 0)
	g.load(a, src, 0, 1, false)
	g.imm(b, '-')
	g.cmp(a, b)
	g.branch(notEqual, plus)
	g.imm(e, 1)
	g.jump(sign)
	g.mark(plus)
	g.imm(b, '+')
	g.cmp(a, b)
	g.branch(notEqual, digits)
	g.mark(sign)
	g.lea(src, src, 1)
	g.lea(c, c, -1)
	g.test(c)
	g.branch(equal, done)
	g.mark(digits)
	g.imm(d, 0)
	g.imm(f, 922337203685477580)
	next := new(label)
	g.mark(next)
	g.load(a, src, 0, 1, false)
	g.lea(a, a, -'0')
	g.imm(b, 9)
	g.cmp(a, b)
	g.branch(above, done)
	g.cmp(d, f)
	g.branch(above, done)
	g.branch(below, safe)
	g.lea(b, e, 7)
	g.cmp(a, b)
	g.branch(above, done)
	g.mark(safe)
	g.imm(b, 10)
	g.mul(d, b)
	g.add(d, a)
	g.lea(src, src, 1)
	g.lea(c, c, -1)
	g.test(c)
	g.branch(notEqual, next)
	g.test(e)
	g.branch(equal, positive)
	g.negate(d)
	g.mark(positive)
	g.imm(a, 1)
	g.store(a, fp, out, 1)
	g.store(d, fp, out+off, 8)
	g.mark(done)
}
