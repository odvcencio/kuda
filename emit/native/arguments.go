package native

import "github.com/odvcencio/kuda/ir"

// Capture the loader's argument vector before any global initializers run.
// Its strings remain valid for the entire process. Data pages are zero-filled
// by the loader, so their capacity adds no bytes to the executable.
func (g *compiler) arguments() {
	for _, fn := range g.mod.Funcs {
		for _, callee := range fn.DirectCallees() {
			if callee == "os::argc" || callee == "os::argv" || callee == "os::env" {
				g.args = g.data(16, 8)
				g.captureArgs()
				return
			}
		}
	}
}

func (g *compiler) captureArgs() {
	switch g.target.OS {
	case "linux":
		g.load(a, sp, 0, 8, false)
		g.lea(b, sp, 8)
	case "freebsd":
		// FreeBSD passes a pointer to the initial block in RDI or X0.
		if !g.arm {
			g.mov(a, dst)
		}
		g.lea(b, a, 8)
		g.load(a, a, 0, 8, false)
	case "darwin":
		// LC_MAIN receives the C calling convention from dyld.
		if !g.arm {
			g.mov(a, dst)
			g.mov(b, src)
		}
		g.extend(4, false)
	case "windows":
		g.windowsArgs()
	}
	g.address(c, g.args)
	g.store(a, c, 0, 8)
	g.store(b, c, 8, 8)
}

func (g *compiler) argument(index ir.Expr, out int) {
	if g.args == nil {
		g.fail("missing loader arguments")
	}
	if index == nil {
		g.address(a, g.args)
		g.load(a, a, 0, 8, false)
		g.store(a, fp, out, 8)
		return
	}
	g.value(index)
	g.address(b, g.args)
	g.load(c, b, 0, 8, false)
	empty, loop, finish, done := new(label), new(label), new(label), new(label)
	g.cmp(a, c)
	g.branch(aboveEq, empty)
	g.load(c, b, 8, 8, false)
	g.imm(b, 8)
	g.mul(a, b)
	g.add(a, c)
	g.load(a, a, 0, 8, false)
	g.test(a)
	g.branch(equal, empty)
	g.mov(b, a)
	g.mark(loop)
	g.load(c, b, 0, 1, false)
	g.test(c)
	g.branch(equal, finish)
	g.lea(b, b, 1)
	g.jump(loop)
	g.mark(finish)
	g.sub(b, a)
	g.store(a, fp, out, 8)
	g.store(b, fp, out+8, 8)
	g.jump(done)
	g.mark(empty)
	g.stringAt(out, "")
	g.mark(done)
}

// Windows supplies one UTF-16 command line with at most 32767 code units
// including the terminator. Convert once and split in place. Every additional
// argument needs at least one character and a separator in the original.
func (g *compiler) windowsArgs() {
	const capacity = 32768
	buf := g.data(capacity*3, 1)
	argv := g.data((capacity/2+1)*8, 8)
	g.lea(sp, sp, -16)
	g.windows("GetCommandLineW")
	g.store(a, fp, -8, 8)
	g.windows("WideCharToMultiByte", winInt(65001), winInt(0), winLoad(-8), winInt(0xffffffff), winSymbol(buf), winInt(capacity*3), winInt(0), winInt(0))
	g.lea(sp, sp, 16)
	g.extend(4, false)
	g.test(a)
	g.branch(equal, &g.trap)
	g.address(src, buf)
	g.mov(dst, src)
	g.imm(c, 0) // argc
	g.address(d, argv)
	// f is the quote state and e counts consecutive backslashes. On seeing
	// a quote, collapse pairs of backslashes and keep an odd quote literal.
	outer, space, word := new(label), new(label), new(label)
	next, quote, slash, copyByte := new(label), new(label), new(label), new(label)
	endWord, finish, done := new(label), new(label), new(label)
	is := func(ch byte, to *label) { g.imm(b, uint64(ch)); g.cmp(a, b); g.branch(equal, to) }
	g.mark(outer)
	g.load(a, src, 0, 1, false)
	g.test(a)
	g.branch(equal, done)
	is(' ', space)
	is('\t', space)
	g.jump(word)
	g.mark(space)
	g.lea(src, src, 1)
	g.jump(outer)
	g.mark(word)
	g.store(dst, d, 0, 8)
	g.lea(d, d, 8)
	g.lea(c, c, 1)
	g.imm(f, 0)
	g.imm(e, 0)
	g.mark(next)
	g.load(a, src, 0, 1, false)
	g.test(a)
	g.branch(equal, finish)
	g.lea(src, src, 1)
	is('\\', slash)
	is('"', quote)
	g.imm(e, 0)
	g.test(f)
	g.branch(notEqual, copyByte)
	is(' ', endWord)
	is('\t', endWord)
	g.jump(copyByte)
	g.mark(slash)
	g.lea(e, e, 1)
	g.mark(copyByte)
	g.store(a, dst, 0, 1)
	g.lea(dst, dst, 1)
	g.jump(next)
	g.mark(quote)
	toggle, open, second, escaped := new(label), new(label), new(label), new(label)
	g.test(e)
	g.branch(equal, toggle)
	g.lea(dst, dst, -1)
	g.lea(e, e, -1)
	g.test(e)
	g.branch(equal, escaped)
	g.lea(e, e, -1)
	g.jump(quote)
	g.mark(toggle)
	g.test(f)
	g.branch(equal, open)
	g.load(a, src, 0, 1, false)
	is('"', second)
	g.imm(f, 0)
	g.jump(next)
	g.mark(open)
	g.imm(f, 1)
	g.jump(next)
	g.mark(second)
	g.lea(src, src, 1)
	g.mark(escaped)
	g.imm(a, '"')
	g.jump(copyByte)
	g.mark(endWord)
	g.imm(a, 0)
	g.store(a, dst, 0, 1)
	g.lea(dst, dst, 1)
	g.jump(outer)
	g.mark(finish)
	g.store(a, dst, 0, 1)
	g.mark(done)
	g.mov(a, c)
	g.address(b, argv)
}
