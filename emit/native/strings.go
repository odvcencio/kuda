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
