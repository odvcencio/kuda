package native

// Fixed-size MIR assignments always evaluate into disjoint storage first.
// Small records are copied a word at a time, including any unaligned tail.
func (m *assembler) copyN(n int) {
	if n > 48 {
		m.imm(c, uint64(n))
		m.forward(false)
		return
	}
	i := 0
	for _, size := range [...]int{8, 4, 2, 1} {
		for i+size <= n {
			m.load(a, src, i, size, false)
			m.store(a, dst, i, size)
			i += size
		}
	}
}
func (m *assembler) zeroN(n int) {
	if n > 48 {
		m.imm(c, uint64(n))
		m.forward(true)
		return
	}
	m.imm(a, 0)
	i := 0
	for _, size := range [...]int{8, 4, 2, 1} {
		for i+size <= n {
			m.store(a, dst, i, size)
			i += size
		}
	}
}

// forward copies c bytes, or clears the destination if zero is set.
func (m *assembler) forward(zero bool) {
	if !m.arm {
		m.mov(b, c)
		if zero {
			m.imm(a, 0)
			m.bytes(0xf3, 0xaa)
		} else {
			m.bytes(0xf3, 0xa4)
		}
		return
	}
	words, tail, roll, end := new(label), new(label), new(label), new(label)
	if zero {
		m.imm(a, 0)
	}
	m.imm(b, 8)
	m.mark(words)
	m.cmp(c, b)
	m.branch(below, tail)
	if !zero {
		m.load(a, src, 0, 8, false)
		m.lea(src, src, 8)
	}
	m.store(a, dst, 0, 8)
	m.lea(dst, dst, 8)
	m.lea(c, c, -8)
	m.jump(words)
	m.mark(tail)
	m.test(c)
	m.branch(equal, end)
	m.mark(roll)
	if !zero {
		m.load(a, src, 0, 1, false)
		m.lea(src, src, 1)
	}
	m.store(a, dst, 0, 1)
	m.lea(dst, dst, 1)
	m.lea(c, c, -1)
	m.test(c)
	m.branch(notEqual, roll)
	m.mark(end)
}

func (m *assembler) moveBytes() {
	forwards, loop, end := new(label), new(label), new(label)
	m.test(c)
	m.branch(equal, end)
	m.cmp(dst, src)
	m.branch(belowEq, forwards)
	m.mov(a, dst)
	m.sub(a, src)
	m.cmp(a, c)
	m.branch(aboveEq, forwards)
	m.add(dst, c)
	m.add(src, c)
	m.mark(loop)
	m.lea(dst, dst, -1)
	m.lea(src, src, -1)
	m.load(a, src, 0, 1, false)
	m.store(a, dst, 0, 1)
	m.lea(c, c, -1)
	m.test(c)
	m.branch(notEqual, loop)
	m.jump(end)
	m.mark(forwards)
	m.forward(false)
	m.mark(end)
}

// equalBytes compares c bytes. A zero count never dereferences either pointer.
func (m *assembler) equalBytes() {
	loop, end, no := new(label), new(label), new(label)
	// Only issue a word load when both slices still contain a full
	// word. Also valid for unaligned substrings and trailing NULs.
	wide := new(label)
	m.mark(wide)
	m.imm(b, 8)
	m.cmp(c, b)
	m.branch(below, loop)
	m.load(a, src, 0, 8, false)
	m.load(b, dst, 0, 8, false)
	m.cmp(a, b)
	m.branch(notEqual, no)
	m.lea(src, src, 8)
	m.lea(dst, dst, 8)
	m.lea(c, c, -8)
	m.jump(wide)
	m.mark(loop)
	m.test(c)
	m.branch(equal, end)
	m.load(a, src, 0, 1, false)
	m.load(b, dst, 0, 1, false)
	m.cmp(a, b)
	m.branch(notEqual, no)
	m.lea(src, src, 1)
	m.lea(dst, dst, 1)
	m.lea(c, c, -1)
	m.jump(loop)
	m.mark(end)
	m.cmp(c, c)
	m.mark(no)
	m.flag(equal)
}
