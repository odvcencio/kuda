package native

// The process entry does not return to its caller. Keep the stack
// 16-byte-aligned before every call on all four operating systems.
func (m *assembler) start() {
	if !m.arm {
		m.bytes(0x48, 0x83, 0xe4, 0xf0)
	}
	m.mov(fp, sp)
}

func (m *assembler) exit() {
	switch m.target.OS {
	case "windows":
		if !m.arm {
			m.mov(b, a)
			m.lea(sp, sp, -32)
		}
		m.winCall("ExitProcess")
	default:
		if m.poolWorkers != nil {
			m.sys(0, 231, 94)
		} else {
			m.sys(1, 60, 93)
		}
	}
	if m.arm {
		m.word(0xd4200000)
	} else {
		m.bytes(0x0f, 0x0b)
	}
}

// Unix calls take arguments in a, b and c. The optional fourth argument
// goes in r10 (AMD64) or x3 (ARM64). Darwin and FreeBSD return
// positive errno with carry set. Normalize errors to a negative result.
func (m *assembler) sys(bsd, linuxX, linuxA int) {
	os := m.target.OS
	if m.arm {
		if os == "darwin" {
			m.word(0xd2800010 | uint32(bsd)<<5)
			m.word(0xd4001001) // svc #0x80
		} else {
			id := bsd
			if os == "linux" {
				id = linuxA
			}
			m.word(0xd2800008 | uint32(id)<<5)
			m.word(0xd4000001)
		}
	} else {
		m.mov(dst, a)
		m.mov(src, b)
		id := bsd
		if os == "linux" {
			id = linuxX
		} else if os == "darwin" {
			id |= 0x02000000
		}
		m.imm(a, uint64(id))
		m.bytes(0x0f, 0x05)
	}
	if os != "linux" {
		ok := new(label)
		if m.arm {
			m.branch(below, ok)
		} else {
			m.branch(aboveEq, ok)
		}
		m.negate(a)
		m.mark(ok)
	}
}

// io performs one blocking read from stdin or write to stdout. b is the
// address and c the byte count. a returns the number of bytes transferred.
func (m *assembler) io(read bool, fd int) {
	if m.target.OS != "windows" {
		if read {
			m.imm(a, 0)
			m.sys(3, 0, 63)
		} else {
			m.imm(a, uint64(fd))
			m.sys(4, 1, 64)
		}
		return
	}
	// Reserve x64 shadow space, the fifth argument, a DWORD count and
	// the two live inputs. The ARM64 API passes all five arguments in registers.
	m.lea(sp, sp, -64)
	m.store(b, sp, 48, 8)
	m.store(c, sp, 56, 8)
	handle, api := uint64(0xfffffff5), "WriteFile"
	if fd == 2 {
		handle = 0xfffffff4
	}
	if read {
		handle, api = 0xfffffff6, "ReadFile"
	}
	if m.arm {
		m.imm(a, handle)
	} else {
		m.imm(b, handle)
	}
	m.winCall("GetStdHandle")
	if m.arm {
		m.load(b, sp, 48, 8, false)
		m.load(c, sp, 56, 4, false)
		m.lea(d, sp, 40)
		m.imm(e, 0)
	} else {
		m.mov(b, a)
		m.load(c, sp, 48, 8, false)
		m.load(d, sp, 56, 4, false)
		m.lea(e, sp, 40)
		m.imm(a, 0)
		m.store(a, sp, 32, 8)
	}
	m.winCall(api)
	fail, done := new(label), new(label)
	m.extend(4, false)
	m.test(a)
	m.branch(equal, fail)
	m.load(a, sp, 40, 4, false)
	m.jump(done)
	m.mark(fail)
	m.imm(a, ^uint64(0))
	m.mark(done)
	m.lea(sp, sp, 64)
}
