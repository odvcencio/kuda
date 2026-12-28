package native

import (
	"math"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func (m *assembler) reverse(n int) {
	if m.arm {
		switch n {
		case 2:
			m.word(0x5ac00400)
		case 4:
			m.word(0x5ac00800)
		case 8:
			m.word(0xdac00c00)
		}
	} else {
		switch n {
		case 2:
			m.bytes(0x66, 0xc1, 0xc0, 8)
		case 4:
			m.bytes(0x0f, 0xc8)
		case 8:
			m.bytes(0x48, 0x0f, 0xc8)
		}
	}
}

// Evaluate left to right, saving the left value even when the right side
// makes a call or mutates an alias of a global.
func (g *compiler) operands(left, right ir.Expr) {
	g.value(left)
	if g.simpleOperand(right, b) {
		return
	}
	p := g.save(a)
	g.value(right)
	g.mov(b, a)
	g.reload(a, p)
}

func compare(op string, signed bool) (cond, bool) {
	switch op {
	case "==":
		return equal, true
	case "!=":
		return notEqual, true
	case "<":
		if signed {
			return less, true
		}
		return below, true
	case "<=":
		if signed {
			return lessEq, true
		}
		return belowEq, true
	case ">":
		if signed {
			return greater, true
		}
		return above, true
	case ">=":
		if signed {
			return greaterEq, true
		}
		return aboveEq, true
	}
	return 0, false
}

func (g *compiler) binary(x *ir.Binary) {
	l, r := x.Left, x.Right
	t := l.Type()
	if x.Op == "&&" || x.Op == "||" {
		done := new(label)
		g.value(l)
		g.test(a)
		if x.Op == "&&" {
			g.branch(equal, done)
		} else {
			g.branch(notEqual, done)
		}
		g.value(r)
		g.mark(done)
		return
	}
	if aggregate(t) {
		if x.Op != "==" && x.Op != "!=" {
			g.fail("unsupported %s on %s", x.Op, t)
		}
		g.same(l, r)
		if x.Op == "!=" {
			g.test(a)
			g.flag(equal)
		}
		return
	}
	// ceil(2^67 / 10) * n >> 67 is exact for all unsigned 64-bit n.
	// The rounding error is less than 1/40, below one decimal step.
	if k, ok := r.(*ir.ConstInt); ok && k.Val == 10 && x.Op == "/" && t.IsInteger() && !t.IsSigned() && g.width(t) == 8 {
		g.value(l)
		g.imm(b, 0xcccccccccccccccd)
		if g.arm {
			g.word(0x9bc17c00) // umulh x0,x0,x1
			g.word(0xd343fc00) // lsr x0,x0,#3
		} else {
			g.bytes(0x48, 0xf7, 0xe1) // mul rcx
			g.mov(a, c)
			g.bytes(0x48, 0xc1, 0xe8, 3)
		}
		return
	}
	g.operands(l, r)
	if t.IsFloat() {
		g.floatBinary(x.Op, t)
		return
	}
	if cc, ok := compare(x.Op, t.IsSigned()); ok {
		g.cmp(a, b)
		g.flag(cc)
		return
	}
	switch x.Op {
	case "+":
		g.add(a, b)
	case "-":
		g.sub(a, b)
	case "*":
		g.mul(a, b)
	case "&", "|", "^":
		g.bitwise(x.Op)
	case "<<", ">>":
		if g.width(x.Ty) < 8 {
			if g.arm {
				g.word(0x92401021)
			} else {
				g.bytes(0x83, 0xe1, 0x1f)
			}
		}
		g.shift(x.Op == "<<", x.Ty.IsSigned())
	case "/", "%":
		if !x.CheckElided {
			g.test(b)
			g.branch(equal, &g.trap)
		}
		// The signed minimum divided by -1 wraps on a 64-bit target.
		// Avoid x86 IDIV's overflow exception in that case.
		done := new(label)
		if t.IsSigned() && g.width(t) == 8 && !g.arm {
			normal := new(label)
			g.imm(c, math.MaxUint64)
			g.cmp(b, c)
			g.branch(notEqual, normal)
			if x.Op == "%" {
				g.imm(a, 0)
			} else {
				g.negate(a)
			}
			g.jump(done)
			g.mark(normal)
		}
		g.divmod(t.IsSigned())
		if x.Op == "%" {
			g.mov(a, c)
		}
		g.mark(done)
	default:
		g.fail("unsupported binary operator %q", x.Op)
	}
	g.extend(g.width(x.Ty), x.Ty.IsSigned())
}

func (g *compiler) same(l, r ir.Expr) {
	if nicheID(l.Type()) && r.Type().IsInteger() {
		p := g.tempValue(l)
		g.value(r)
		g.load(b, fp, p, 4, false)
		g.cmp(a, b)
		g.flag(equal)
		return
	}
	if l.Type().Kind == ir.TypeEnum && r.Type().Equal(l.Type()) {
		en := g.enums[l.Type().Name]
		if en == nil || en.HasPayload {
			g.fail("unsupported enum equality on %s", l.Type())
		}
		x := g.tempValue(l)
		y := g.tempValue(r)
		g.load(a, fp, x, int(en.TagSize), false)
		g.load(b, fp, y, int(en.TagSize), false)
		g.cmp(a, b)
		g.flag(equal)
		return
	}
	x, n, el := g.bounds(l)
	y, k, other := g.bounds(r)
	if g.size(el) != 1 || g.size(other) != 1 {
		g.fail("equality requires byte slices or byte arrays")
	}
	no, done := new(label), new(label)
	g.reload(c, n)
	g.reload(b, k)
	g.cmp(c, b)
	g.branch(notEqual, no)
	g.reload(src, x)
	g.reload(dst, y)
	g.equalBytes()
	g.jump(done)
	g.mark(no)
	g.imm(a, 0)
	g.mark(done)
}

// Keep IEEE bit patterns in the ordinary calling convention. Floating
// registers are temporaries confined to a single arithmetic instruction.
func (m *assembler) toFP(wide, second bool) {
	if m.arm {
		op := uint32(0x1e270000)
		if wide {
			op = 0x9e670000
		}
		if second {
			op |= 33
		}
		m.word(op)
	} else {
		m.bytes(0x66)
		if wide {
			m.bytes(0x48)
		}
		m.bytes(0x0f, 0x6e)
		if second {
			m.bytes(0xc9)
		} else {
			m.bytes(0xc0)
		}
	}
}
func (m *assembler) fromFP(wide bool) {
	if m.arm {
		if wide {
			m.word(0x9e660000)
		} else {
			m.word(0x1e260000)
		}
	} else {
		m.bytes(0x66)
		if wide {
			m.bytes(0x48)
		}
		m.bytes(0x0f, 0x7e, 0xc0)
	}
}
func (m *assembler) fpPrefix(wide bool) {
	if wide {
		m.bytes(0xf2)
	} else {
		m.bytes(0xf3)
	}
}
func (g *compiler) floatBinary(op string, t ir.Type) {
	wide := t.Kind == ir.TypeF64
	g.toFP(wide, false)
	g.toFP(wide, true)
	if cc, ok := compare(op, g.arm); ok {
		if g.arm {
			if wide {
				g.word(0x1e612000)
			} else {
				g.word(0x1e212000)
			}
		} else {
			if wide {
				g.bytes(0x66)
			}
			g.bytes(0x0f, 0x2e, 0xc1)
		}
		nan, done := new(label), new(label)
		g.branch(unordered, nan)
		g.flag(cc)
		g.jump(done)
		g.mark(nan)
		if op == "!=" {
			g.imm(a, 1)
		} else {
			g.imm(a, 0)
		}
		g.mark(done)
		return
	}
	var x86 byte
	var arm uint32
	switch op {
	case "+":
		x86, arm = 0x58, 0x1e212800
	case "-":
		x86, arm = 0x5c, 0x1e213800
	case "*":
		x86, arm = 0x59, 0x1e210800
	case "/":
		x86, arm = 0x5e, 0x1e211800
	default:
		g.fail("unsupported floating operation %q", op)
	}
	if g.arm {
		g.armFloatResult(arm, wide, false)
		return
	} else {
		g.fpPrefix(wide)
		g.bytes(0x0f, x86, 0xc1)
	}
	g.fromFP(wide)
}

// AArch64 and amd64 choose different sign bits for an invalid floating
// operation on non-NaN inputs. Kuda's binary parity contract uses the
// negative quiet NaN. Keep an input NaN's sign and payload untouched.
func (g *compiler) armFloatResult(op uint32, wide, unary bool) {
	var size uint32
	if wide {
		size = 1 << 22
	}
	cmp := uint32(0x1e212000) // fcmp s0,s1
	if unary {
		cmp = 0x1e202000 // fcmp s0,s0
	}
	g.word(cmp | size)
	g.word(op | size)         // floating arithmetic preserves NZCV
	g.word(0x1e207400 | size) // fccmp s0,s0,#0,vc
	g.fromFP(wide)
	if wide {
		g.word(0xb241000f) // orr x15,x0,#(1<<63)
	} else {
		g.word(0x3201000f) // orr w15,w0,#(1<<31)
	}
	g.word(0x9a8061e0) // csel x0,x15,x0,vs
}

func (g *compiler) floatUnary(op string, t ir.Type) {
	wide := t.Kind == ir.TypeF64
	switch strings.TrimPrefix(strings.TrimPrefix(op, "f64_"), "f32_") {
	case "bits", "from_bits":
		// Floats travel as IEEE bit patterns in the internal ABI.
		return
	case "abs":
		mask := uint64(math.MaxInt32)
		if wide {
			mask = math.MaxInt64
		}
		g.imm(b, mask)
		g.bitwise("&")
	case "sqrt":
		g.toFP(wide, false)
		if g.arm {
			g.armFloatResult(0x1e21c000, wide, true)
			return
		} else {
			g.fpPrefix(wide)
			g.bytes(0x0f, 0x51, 0xc0)
		}
		g.fromFP(wide)
	default:
		g.fail("unsupported floating operation %q", op)
	}
}

func (g *compiler) convert(from, to ir.Type) {
	if from.Equal(to) {
		return
	}
	if to.Kind == ir.TypeBool {
		if from.IsFloat() {
			g.imm(b, 0)
			g.floatBinary("!=", from)
		} else {
			g.test(a)
			g.flag(notEqual)
		}
		return
	}
	if !from.IsFloat() && !to.IsFloat() {
		g.extend(g.width(to), to.IsSigned())
		return
	}
	wide := to.Kind == ir.TypeF64
	if from.IsFloat() && to.IsFloat() {
		g.toFP(!wide, false)
		if g.arm {
			if wide {
				g.word(0x1e22c000)
			} else {
				g.word(0x1e624000)
			}
		} else {
			g.fpPrefix(!wide)
			g.bytes(0x0f, 0x5a, 0xc0)
		}
		g.fromFP(wide)
		return
	}
	if to.IsFloat() {
		if g.arm {
			op := uint32(0x9e220000)
			if wide {
				op |= 1 << 22
			}
			if !from.IsSigned() {
				op |= 1 << 16
			}
			g.word(op)
		} else {
			cvt := func() { g.fpPrefix(wide); g.bytes(0x48, 0x0f, 0x2a, 0xc0) }
			if !from.IsSigned() && g.width(from) == 8 {
				plain, done := new(label), new(label)
				g.test(a)
				g.branch(greaterEq, plain)
				// Preserve the low sticky bit across the signed conversion.
				g.mov(b, a)
				g.bytes(0x83, 0xe1, 1, 0x48, 0xd1, 0xe8)
				g.bitwise("|")
				cvt()
				g.fpPrefix(wide)
				g.bytes(0x0f, 0x58, 0xc0)
				g.jump(done)
				g.mark(plain)
				cvt()
				g.mark(done)
			} else {
				cvt()
			}
		}
		g.fromFP(wide)
		return
	}
	wide = from.Kind == ir.TypeF64
	g.toFP(wide, false)
	if g.arm {
		op := uint32(0x9e380000)
		if wide {
			op |= 1 << 22
		}
		if !to.IsSigned() && g.width(to) == 8 {
			op |= 1 << 16
		}
		g.word(op)
	} else {
		cvt := func() { g.fpPrefix(wide); g.bytes(0x48, 0x0f, 0x2c, 0xc0) }
		if !to.IsSigned() && g.width(to) == 8 {
			plain, done := new(label), new(label)
			g.imm(b, floatBits(1<<63, from))
			g.toFP(wide, true)
			if wide {
				g.bytes(0x66)
			}
			g.bytes(0x0f, 0x2e, 0xc1)
			g.branch(below, plain)
			g.fpPrefix(wide)
			g.bytes(0x0f, 0x5c, 0xc1)
			cvt()
			g.imm(b, 1<<63)
			g.bitwise("^")
			g.jump(done)
			g.mark(plain)
			cvt()
			g.mark(done)
		} else {
			cvt()
		}
	}
	g.extend(g.width(to), to.IsSigned())
}
