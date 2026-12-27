package native

// Keep the Windows calling convention here. Each operand is rematerialized
// from a constant, a frame slot or a static symbol in its destination register.
type winArg func(*assembler, reg)

func winInt(n uint64) winArg    { return func(m *assembler, r reg) { m.imm(r, n) } }
func winLoad(off int) winArg    { return func(m *assembler, r reg) { m.load(r, fp, off, 8, false) } }
func winPtr(off int) winArg     { return func(m *assembler, r reg) { m.lea(r, fp, off) } }
func winSymbol(l *label) winArg { return func(m *assembler, r reg) { m.address(r, l) } }
func (m *assembler) windows(name string, args ...winArg) {
	if len(args) > 8 {
		panic("invalid Windows API argument count")
	}
	if m.arm {
		regs := [...]reg{a, b, c, d, e, f, src, dst}
		for i, v := range args {
			v(m, regs[i])
		}
		m.winCall(name)
		return
	}
	// RCX, RDX, R8 and R9 plus 32 bytes of home space and 0..4 stack args.
	regs := [...]reg{b, c, d, e}
	size := round(max(len(args), 4)*8, 16)
	m.lea(sp, sp, -size)
	for i, v := range args {
		if i < len(regs) {
			v(m, regs[i])
			continue
		}
		v(m, a)
		m.store(a, sp, i*8, 8)
	}
	m.winCall(name)
	m.lea(sp, sp, size)
}
