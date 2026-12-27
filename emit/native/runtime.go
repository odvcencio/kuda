package native

import (
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func (g *compiler) stringAt(out int, s string) {
	g.address(a, g.literal(s))
	g.store(a, fp, out, 8)
	g.imm(a, uint64(len(s)))
	g.store(a, fp, out+8, 8)
}

// Link only the services that are actually referenced by the live program.
func (g *compiler) needed(l *label) bool {
	for _, ref := range g.links {
		if ref.target == l {
			return true
		}
	}
	return false
}
func (g *compiler) runtime() {
	for fd := 1; fd <= 2; fd++ {
		if g.needed(&g.decimal[fd-1]) {
			g.emitDecimal(fd)
		}
		if g.needed(&g.writes[fd-1]) {
			g.emitWrite(fd)
		}
	}
	if g.needed(&g.trap) {
		g.mark(&g.trap)
		g.imm(a, 70)
		g.exit()
	}
}

// The kernel may accept a short write. Keep buffer state in the frame
// across each OS call, including Windows calls that clobber volatile registers.
func (g *compiler) emitWrite(fd int) {
	g.mark(&g.writes[fd-1])
	at := g.begin()
	g.frame(at, 16)
	again, done := new(label), new(label)
	g.mark(again)
	g.test(c)
	g.branch(equal, done)
	g.store(b, fp, -8, 8)
	g.store(c, fp, -16, 8)
	g.io(false, fd)
	g.test(a)
	g.branch(lessEq, &g.trap)
	g.reload(b, -8)
	g.reload(c, -16)
	g.add(b, a)
	g.sub(c, a)
	g.jump(again)
	g.mark(done)
	g.ret()
}

// Decimal output uses an unsigned magnitude in a and a sign flag in b.
// Negating the signed minimum in two's complement preserves its magnitude.
func (g *compiler) emitDecimal(fd int) {
	g.mark(&g.decimal[fd-1])
	at := g.begin()
	g.frame(at, 32)
	digits, positive := new(label), new(label)
	g.mov(d, b)
	g.imm(b, 10)
	g.mov(dst, fp)
	g.mark(digits)
	g.divmod(false)
	g.lea(c, c, '0')
	g.lea(dst, dst, -1)
	g.store(c, dst, 0, 1)
	g.test(a)
	g.branch(notEqual, digits)
	g.test(d)
	g.branch(equal, positive)
	g.lea(dst, dst, -1)
	g.imm(c, '-')
	g.store(c, dst, 0, 1)
	g.mark(positive)
	g.mov(b, dst)
	g.mov(c, fp)
	g.sub(c, b)
	g.call(&g.writes[fd-1])
	g.ret()
}

func (g *compiler) writeLiteral(fd int, s string) {
	if len(s) == 0 {
		return
	}
	g.address(b, g.literal(s))
	g.imm(c, uint64(len(s)))
	g.call(&g.writes[fd-1])
}
func (g *compiler) printArg(fd int, x ir.Expr) {
	mark := g.stack
	defer func() { g.stack = mark }()
	if s, ok := x.(*ir.ConstStr); ok {
		g.writeLiteral(fd, s.Val)
		return
	}
	t := x.Type()
	switch {
	case t.Kind == ir.TypeStr || t.Kind == ir.TypeSlice && t.Elem != nil && t.Elem.Kind == ir.TypeU8:
		p := g.tempValue(x)
		g.reload(b, p)
		g.reload(c, p+8)
		g.call(&g.writes[fd-1])
	case t.Kind == ir.TypeBool:
		no, end := new(label), new(label)
		g.value(x)
		g.test(a)
		g.branch(equal, no)
		g.writeLiteral(fd, "true")
		g.jump(end)
		g.mark(no)
		g.writeLiteral(fd, "false")
		g.mark(end)
	case t.IsInteger():
		g.value(x)
		g.imm(b, 0)
		if t.IsSigned() {
			pos := new(label)
			g.test(a)
			g.branch(greaterEq, pos)
			g.negate(a)
			g.imm(b, 1)
			g.mark(pos)
		}
		g.call(&g.decimal[fd-1])
	case t.IsFloat():
		g.printFloat(fd, x)
	default:
		g.fail("unsupported print argument %s", t)
	}
}

// Match the six fractional digits of the C23 standard stream formatter.
func (g *compiler) printFloat(fd int, x ir.Expr) {
	g.value(x)
	g.convert(x.Type(), ir.TyF64)
	v := g.save(a)
	positive, noCarry := new(label), new(label)
	g.imm(b, 0)
	g.floatBinary("<", ir.TyF64)
	g.test(a)
	g.branch(equal, positive)
	g.writeLiteral(fd, "-")
	g.reload(a, v)
	g.imm(b, 1<<63)
	g.bitwise("^")
	g.store(a, fp, v, 8)
	g.mark(positive)
	g.reload(a, v)
	g.convert(ir.TyF64, ir.TyU64)
	whole := g.save(a)
	g.convert(ir.TyU64, ir.TyF64)
	g.mov(b, a)
	g.reload(a, v)
	g.floatBinary("-", ir.TyF64)
	g.imm(b, floatBits(1e6, ir.TyF64))
	g.floatBinary("*", ir.TyF64)
	g.imm(b, floatBits(0.5, ir.TyF64))
	g.floatBinary("+", ir.TyF64)
	g.convert(ir.TyF64, ir.TyU64)
	g.imm(b, 1000000)
	g.cmp(a, b)
	g.branch(below, noCarry)
	g.sub(a, b)
	g.reload(b, whole)
	g.lea(b, b, 1)
	g.store(b, fp, whole, 8)
	g.mark(noCarry)
	buf := g.reserve(8, 8)
	g.imm(b, 10)
	for i := 6; i >= 1; i-- {
		g.divmod(false)
		g.lea(c, c, '0')
		g.store(c, fp, buf+i, 1)
	}
	g.imm(a, '.')
	g.store(a, fp, buf, 1)
	g.reload(a, whole)
	g.imm(b, 0)
	g.call(&g.decimal[fd-1])
	g.lea(b, fp, buf)
	g.imm(c, 7)
	g.call(&g.writes[fd-1])
}

func (g *compiler) print(fd int, newline bool, args []ir.Expr) {
	g.didIO = true
	if len(args) > 1 {
		if s, ok := args[0].(*ir.ConstStr); ok && strings.Contains(s.Val, "{}") {
			args = args[1:]
			var lit strings.Builder
			for i := 0; i < len(s.Val); i++ {
				if i+1 < len(s.Val) {
					pair := s.Val[i : i+2]
					if pair == "{}" && len(args) > 0 {
						g.writeLiteral(fd, lit.String())
						lit.Reset()
						g.printArg(fd, args[0])
						args = args[1:]
						i++
						continue
					}
					if pair == "{{" || pair == "}}" {
						i++
					}
				}
				lit.WriteByte(s.Val[i])
			}
			g.writeLiteral(fd, lit.String())
		}
	}
	for i, x := range args {
		if i != 0 {
			g.writeLiteral(fd, " ")
		}
		g.printArg(fd, x)
	}
	if newline {
		g.writeLiteral(fd, "\n")
	}
}
