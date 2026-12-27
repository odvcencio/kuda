package native

// elf produces a static ET_EXEC with no interpreter, relocation loader or
// section directory. All mutable globals live in the zero-filled RW segment.
func (m *assembler) elf() ([]byte, error) {
	page, machine := 4096, uint16(62)
	if m.arm {
		page, machine = 65536, 183
	}
	const base = 0x400000
	const start = 240 // 64-byte ELF header and three 56-byte program headers
	fileSize := start + len(m.code)
	data := base + round(fileSize, page)
	if err := m.link(base+start, int64(data), 0); err != nil {
		return nil, err
	}
	out := make([]byte, fileSize)
	copy(out, "\x7fELF\x02\x01\x01")
	if m.target.OS == "freebsd" {
		out[7] = 9
	}
	le.PutUint16(out[16:], 2)
	le.PutUint16(out[18:], machine)
	le.PutUint32(out[20:], 1)
	le.PutUint64(out[24:], base+start)
	le.PutUint64(out[32:], 64)
	le.PutUint16(out[52:], 64)
	le.PutUint16(out[54:], 56)
	le.PutUint16(out[56:], 3)
	le.PutUint16(out[58:], 64)
	ph := func(i int, typ, flags uint32, address, filesz, memsz, alignment int) {
		p := out[64+56*i:]
		le.PutUint32(p, typ)
		le.PutUint32(p[4:], flags)
		le.PutUint64(p[16:], uint64(address))
		le.PutUint64(p[24:], uint64(address))
		le.PutUint64(p[32:], uint64(filesz))
		le.PutUint64(p[40:], uint64(memsz))
		le.PutUint64(p[48:], uint64(alignment))
	}
	ph(0, 1, 5, base, fileSize, fileSize, page)
	if m.bss > 0 {
		ph(1, 1, 6, data, 0, m.bss, page)
	}
	ph(2, 0x6474e551, 6, 0, 0, 0, 16) // PT_GNU_STACK, non-executable
	copy(out[start:], m.code)
	return out, nil
}
