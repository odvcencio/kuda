package native

import "sort"

// pe writes a PE32+ console executable. Its only imports are the kernel32
// functions used by this program. The instruction stream is position
// independent, so the relocation block contains only ABSOLUTE padding.
func (m *assembler) pe() ([]byte, error) {
	const (
		header        = 512
		page          = 4096
		fileAlign     = 512
		textRVA       = page
		directorySize = 40
	)
	codeSize := round(len(m.code), fileAlign)
	dataRVA := round(textRVA+codeSize, page)
	names := make([]string, 0, len(m.imports))
	for name := range m.imports {
		names = append(names, name)
	}
	sort.Strings(names)
	tableSize := 8 * (len(names) + 1)
	iat := directorySize + tableSize
	dll := iat + tableSize
	data := make([]byte, dll)
	data = append(data, "KERNEL32.dll\x00"...)
	le.PutUint32(data, uint32(dataRVA+directorySize))
	le.PutUint32(data[12:], uint32(dataRVA+dll))
	le.PutUint32(data[16:], uint32(dataRVA+iat))
	for i, name := range names {
		if len(data)&1 != 0 {
			data = append(data, 0)
		}
		rva := uint64(dataRVA + len(data))
		le.PutUint64(data[directorySize+i*8:], rva)
		le.PutUint64(data[iat+i*8:], rva)
		*m.imports[name] = label{importSection, i * 8}
		data = append(data, 0, 0)
		data = append(data, name...)
		data = append(data, 0)
	}
	reloc := round(len(data), 4)
	data = append(data, make([]byte, reloc+12-len(data))...)
	le.PutUint32(data[reloc:], textRVA)
	le.PutUint32(data[reloc+4:], 12)
	raw := round(len(data), fileAlign)
	if err := m.link(textRVA, int64(dataRVA+raw), int64(dataRVA+iat)); err != nil {
		return nil, err
	}

	out := make([]byte, header+codeSize+raw)
	copy(out, "MZ")
	le.PutUint32(out[0x3c:], 0x80)
	copy(out[0x80:], "PE\x00\x00")
	h := out[0x84:]
	machine := uint16(0x8664)
	if m.arm {
		machine = 0xaa64
	}
	le.PutUint16(h, machine)
	le.PutUint16(h[2:], 2)
	le.PutUint16(h[16:], 240)
	le.PutUint16(h[18:], 0x22)
	op := h[20:]
	le.PutUint16(op, 0x20b)
	op[2] = 14
	le.PutUint32(op[4:], uint32(codeSize))
	le.PutUint32(op[8:], uint32(raw))
	le.PutUint32(op[12:], uint32(m.bss))
	le.PutUint32(op[16:], textRVA)
	le.PutUint32(op[20:], textRVA)
	le.PutUint64(op[24:], 0x140000000)
	le.PutUint32(op[32:], page)
	le.PutUint32(op[36:], fileAlign)
	le.PutUint16(op[40:], 6)
	le.PutUint16(op[48:], 6)
	le.PutUint32(op[56:], uint32(round(dataRVA+raw+m.bss, page)))
	le.PutUint32(op[60:], header)
	le.PutUint16(op[68:], 3)
	le.PutUint16(op[70:], 0x8160) // NX, ASLR, high entropy, terminal services
	le.PutUint64(op[72:], 16<<20)
	le.PutUint64(op[80:], 16<<20)
	le.PutUint64(op[88:], 1<<20)
	le.PutUint64(op[96:], page)
	le.PutUint32(op[108:], 16)
	dir := func(n, rva, size int) {
		p := op[112+n*8:]
		le.PutUint32(p, uint32(rva))
		le.PutUint32(p[4:], uint32(size))
	}
	dir(1, dataRVA, directorySize)
	dir(5, dataRVA+reloc, 12)
	dir(12, dataRVA+iat, tableSize)
	sect := func(index int, name string, vsize, rva, size, off int, flags uint32) {
		p := op[240+40*index:]
		copy(p, name)
		le.PutUint32(p[8:], uint32(vsize))
		le.PutUint32(p[12:], uint32(rva))
		le.PutUint32(p[16:], uint32(size))
		le.PutUint32(p[20:], uint32(off))
		le.PutUint32(p[36:], flags)
	}
	sect(0, ".text", len(m.code), textRVA, codeSize, header, 0x60000020)
	sect(1, ".data", raw+m.bss, dataRVA, raw, header+codeSize, 0xc0000040)
	copy(out[header:], m.code)
	copy(out[header+codeSize:], data)
	return out, nil
}

func (m *assembler) winCall(name string) {
	l := m.imports[name]
	if l == nil {
		l = new(label)
		m.imports[name] = l
	}
	if m.arm {
		m.address(tmp, l)
		m.load(tmp, tmp, 0, 8, false)
		m.word(0xd63f01e0) // blr x15
	} else {
		m.bytes(0xff, 0x15)
		m.rel(l)
	}
}
