package native

import "math"

// Encoding helpers keep all register allocation and MIR traversal independent
// of the host running the compiler. Reserved scratch registers never hold
// values across an operation or a call.
func xr(r reg) byte   { return [...]byte{0, 1, 2, 8, 9, 10, 11, 6, 7, 5, 4, 15, 3, 12, 13, 14}[r] }
func ar(r reg) uint32 { return [...]uint32{0, 1, 2, 3, 4, 5, 15, 6, 7, 29, 31, 28, 19, 20, 21, 22}[r] }

func (m *assembler) rex(w bool, r, rm byte) {
	prefix := byte(0x40) | (r>>3)<<2 | rm>>3
	if w {
		prefix |= 8
	}
	if prefix != 0x40 {
		m.bytes(prefix)
	}
}
func (m *assembler) rr(op byte, to, from reg) {
	m.rex(true, xr(from), xr(to))
	m.bytes(op, 0xc0|(xr(from)&7)<<3|xr(to)&7)
}

func (m *assembler) mov(to, from reg) {
	if to == from {
		return
	}
	if m.arm {
		if from == sp || to == sp {
			m.word(0x91000000 | ar(from)<<5 | ar(to))
		} else {
			m.word(0xaa0003e0 | ar(from)<<16 | ar(to))
		}
		return
	}
	m.rr(0x89, to, from)
}
func (m *assembler) imm(to reg, v uint64) {
	if m.arm {
		op := uint32(0xd2800000)
		for i := 0; i < 4; i++ {
			half := uint32(v>>(16*i)) & 65535
			if half == 0 && (v != 0 || i != 0) {
				continue
			}
			m.word(op | uint32(i)<<21 | half<<5 | ar(to))
			op = 0xf2800000
		}
		return
	}
	wide := v > math.MaxUint32
	m.rex(wide, 0, xr(to))
	m.bytes(0xb8 | xr(to)&7)
	if wide {
		m.code = le.AppendUint64(m.code, v)
	} else {
		m.word(uint32(v))
	}
}

// xmem provides the ModRM, optional SIB and displacement for [base+off].
func (m *assembler) xmem(r, base reg, off int) {
	rm := xr(base) & 7
	op := xr(r)<<3&56 | rm
	if off < -128 || off > 127 {
		op |= 0x80
	} else if off != 0 || rm == 5 {
		op |= 0x40
	}
	m.bytes(op)
	if rm == 4 {
		m.bytes(0x24)
	}
	switch op >> 6 {
	case 1:
		m.bytes(byte(off))
	case 2:
		m.word(uint32(off))
	}
}

func (m *assembler) lea(r, base reg, off int) {
	if off == 0 {
		m.mov(r, base)
		return
	}
	if !m.arm {
		m.rex(true, xr(r), xr(base))
		m.bytes(0x8d)
		m.xmem(r, base, off)
		return
	}
	op := uint32(0x91000000)
	if off < 0 {
		op = 0xd1000000
		off = -off
	}
	if off < 4096 {
		m.word(op | uint32(off)<<10 | ar(base)<<5 | ar(r))
		return
	}
	if off < 1<<24 {
		m.word(op | 1<<22 | uint32(off>>12)<<10 | ar(base)<<5 | ar(r))
		if lo := uint32(off) & 4095; lo != 0 {
			m.word(op | lo<<10 | ar(r)<<5 | ar(r))
		}
		return
	}
	// x14 is reserved for large frame offsets.
	m.word(0xd280000e | uint32(off&65535)<<5)
	m.word(0xf2a0000e | uint32(off>>16)<<5)
	m.word(0x8b2e6000 | op&0x40000000 | ar(base)<<5 | ar(r))
}

func (m *assembler) armMem(r, base reg, off, size int, read, signed bool) {
	op := uint32(0x38000000)
	switch size {
	case 2:
		op |= 1 << 30
	case 4:
		op |= 2 << 30
	case 8:
		op |= 3 << 30
	}
	if read {
		if signed && size < 8 {
			op |= 2 << 22
		} else {
			op |= 1 << 22
		}
	}
	switch {
	case off >= 0 && off%size == 0 && off/size < 4096:
		op |= 1<<24 | uint32(off/size)<<10
	case off >= -256 && off <= 255:
		op |= uint32(off&511) << 12
	default:
		m.lea(tmp, base, off)
		base = tmp
	}
	m.word(op | ar(base)<<5 | ar(r))
}

func (m *assembler) load(r, base reg, off, size int, signed bool) {
	if m.arm {
		m.armMem(r, base, off, size, true, signed)
		return
	}
	m.rex(size != 4 || signed, xr(r), xr(base))
	switch size {
	case 1, 2:
		op := byte(0xb6)
		if size == 2 {
			op++
		}
		if signed {
			op += 8
		}
		m.bytes(0x0f, op)
	case 4:
		if signed {
			m.bytes(0x63)
		} else {
			m.bytes(0x8b)
		}
	case 8:
		m.bytes(0x8b)
	}
	m.xmem(r, base, off)
}

func (m *assembler) store(r, base reg, off, size int) {
	if m.arm {
		m.armMem(r, base, off, size, false, false)
		return
	}
	if size == 2 {
		m.bytes(0x66)
	}
	if size == 1 && xr(r) >= 4 && xr(r) < 8 && xr(base) < 8 {
		m.bytes(0x40)
	} else {
		m.rex(size == 8, xr(r), xr(base))
	}
	if size == 1 {
		m.bytes(0x88)
	} else {
		m.bytes(0x89)
	}
	m.xmem(r, base, off)
}

func (m *assembler) cmp(x, y reg) {
	if m.arm {
		m.word(0xeb00001f | ar(y)<<16 | ar(x)<<5)
		return
	}
	m.rr(0x39, x, y)
}
func (m *assembler) test(x reg) {
	if m.arm {
		m.word(0xf100001f | ar(x)<<5)
		return
	}
	m.rr(0x85, x, x)
}
func (m *assembler) flag(cc cond) {
	if m.arm {
		m.word(0x9a9f07e0 | armCondition[cc^1]<<12)
		return
	}
	m.bytes(0x0f, 0x90|byte(cc), 0xc0, 0x0f, 0xb6, 0xc0)
}

func (m *assembler) add(x, y reg) {
	if m.arm {
		m.word(0x8b000000 | ar(y)<<16 | ar(x)<<5 | ar(x))
		return
	}
	m.rr(1, x, y)
}
func (m *assembler) sub(x, y reg) {
	if m.arm {
		m.word(0xcb000000 | ar(y)<<16 | ar(x)<<5 | ar(x))
		return
	}
	m.rr(0x29, x, y)
}
func (m *assembler) mul(x, y reg) {
	if m.arm {
		m.word(0x9b007c00 | ar(y)<<16 | ar(x)<<5 | ar(x))
		return
	}
	m.rex(true, xr(x), xr(y))
	m.bytes(0x0f, 0xaf, 0xc0|xr(x)<<3&56|xr(y)&7)
}
func (m *assembler) negate(r reg) {
	if m.arm {
		m.word(0xcb0003e0 | ar(r)<<16 | ar(r))
		return
	}
	m.rex(true, 0, xr(r))
	m.bytes(0xf7, 0xd8|xr(r)&7)
}
func (m *assembler) bitwise(op string) {
	if m.arm {
		switch op {
		case "&":
			m.word(0x8a010000)
		case "|":
			m.word(0xaa010000)
		case "^":
			m.word(0xca010000)
		}
	} else {
		switch op {
		case "&":
			m.rr(0x21, a, b)
		case "|":
			m.rr(0x09, a, b)
		case "^":
			m.rr(0x31, a, b)
		}
	}
}
func (m *assembler) shift(left, signed bool) {
	if m.arm {
		switch {
		case left:
			m.word(0x9ac12000)
		case signed:
			m.word(0x9ac12800)
		default:
			m.word(0x9ac12400)
		}
	} else {
		m.bytes(0x48, 0xd3)
		switch {
		case left:
			m.bytes(0xe0)
		case signed:
			m.bytes(0xf8)
		default:
			m.bytes(0xe8)
		}
	}
}

// divmod takes the dividend in a and divisor in b, and returns quotient
// in a and remainder in c. The caller checks zero and signed overflow.
func (m *assembler) divmod(signed bool) {
	if m.arm {
		if signed {
			m.word(0x9ac10c02)
		} else {
			m.word(0x9ac10802)
		}
		m.word(0x9b018040 | ar(tmp))
		m.mov(a, c)
		m.mov(c, tmp)
	} else if signed {
		m.bytes(0x48, 0x99, 0x48, 0xf7, 0xf9)
	} else {
		m.bytes(0x31, 0xd2, 0x48, 0xf7, 0xf1)
	}
}

func (m *assembler) extend(size int, signed bool) {
	if size >= 8 {
		return
	}
	if m.arm {
		op := uint32(0xd3400000)
		if signed {
			op = 0x93400000
		}
		m.word(op | uint32(size*8-1)<<10)
		return
	}
	if size == 4 {
		if signed {
			m.bytes(0x48, 0x63, 0xc0)
		} else {
			m.bytes(0x89, 0xc0)
		}
		return
	}
	op := byte(0xb6)
	if size == 2 {
		op++
	}
	if signed {
		op += 8
	}
	m.bytes(0x48, 0x0f, op, 0xc0)
}

func (m *assembler) begin() int {
	if m.arm {
		m.word(0xa9bf7bfd) // stp fp, lr, [sp, #-16]!
		m.mov(fp, sp)
		at := len(m.code)
		m.word(0)
		m.word(0)
		m.word(0)
		return at
	}
	m.bytes(0x55)
	m.mov(fp, sp)
	m.bytes(0x48, 0x81, 0xec)
	at := len(m.code)
	m.word(0)
	return at
}
func (m *assembler) frame(at, size int) {
	size = round(size, 16)
	if m.arm {
		le.PutUint32(m.code[at:], 0xd280000e|uint32(size&65535)<<5)
		le.PutUint32(m.code[at+4:], 0xf2a0000e|uint32(size>>16)<<5)
		le.PutUint32(m.code[at+8:], 0xcb2e63ff) // sub sp, sp, x14
	} else {
		le.PutUint32(m.code[at:], uint32(size))
	}
}
func (m *assembler) ret() {
	if m.arm {
		m.mov(sp, fp)
		m.word(0xa8c17bfd)
		m.word(0xd65f03c0)
	} else {
		m.bytes(0xc9, 0xc3)
	}
}
