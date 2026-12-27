package native

import (
	"crypto/sha256"
	"encoding/binary"
)

// macho emits an MH_EXECUTE for dyld with a position-independent __TEXT,
// zero-fill globals, and a deterministic linker signature. There are no
// external symbol bindings. macOS loads libSystem at process startup.
func (m *assembler) macho() ([]byte, error) {
	const base = 0x100000000
	const start = 1024
	page := 4096
	cpu, sub := uint32(0x01000007), uint32(3)
	if m.arm {
		page, cpu, sub = 16384, 0x0100000c, 0
	}
	textSize := round(start+len(m.code), page)
	dataSize := round(m.bss, page)
	if err := m.link(base+start, base+int64(textSize), 0); err != nil {
		return nil, err
	}
	// __bss is wholly zero-fill and therefore has no bytes on disk.
	const stringsSize = 16
	sigAt := textSize + stringsSize
	sigSize := signatureSize(sigAt)
	linkSize := stringsSize + sigSize
	out := make([]byte, textSize+linkSize)
	le.PutUint32(out, 0xfeedfacf)
	le.PutUint32(out[4:], cpu)
	le.PutUint32(out[8:], sub)
	le.PutUint32(out[12:], 2)
	le.PutUint32(out[24:], 0x200085) // PIE | TWOLEVEL | DYLDLINK | NOUNDEFS
	next, count := 32, 0
	cmd := func(tag uint32, n int) []byte {
		size := round(n, 8)
		p := out[next : next+size]
		next += size
		count++
		le.PutUint32(p, tag)
		le.PutUint32(p[4:], uint32(size))
		return p
	}
	segment := func(name string, vm, mem uint64, off, size, prot int, section string, addr uint64, n, fileOff int, flags uint32) {
		nsect := 0
		if section != "" {
			nsect = 1
		}
		p := cmd(0x19, 72+nsect*80)
		copy(p[8:], name)
		le.PutUint64(p[24:], vm)
		le.PutUint64(p[32:], mem)
		le.PutUint64(p[40:], uint64(off))
		le.PutUint64(p[48:], uint64(size))
		le.PutUint32(p[56:], uint32(prot))
		le.PutUint32(p[60:], uint32(prot))
		le.PutUint32(p[64:], uint32(nsect))
		if nsect != 0 {
			s := p[72:]
			copy(s, section)
			copy(s[16:], name)
			le.PutUint64(s[32:], addr)
			le.PutUint64(s[40:], uint64(n))
			le.PutUint32(s[48:], uint32(fileOff))
			le.PutUint32(s[52:], 4)
			le.PutUint32(s[64:], flags)
		}
	}
	segment("__PAGEZERO", 0, base, 0, 0, 0, "", 0, 0, 0, 0)
	segment("__TEXT", base, uint64(textSize), 0, textSize, 5, "__text", base+start, len(m.code), start, 0x80000400)
	if dataSize != 0 {
		segment("__DATA", base+uint64(textSize), uint64(dataSize), textSize, 0, 3, "__bss", base+uint64(textSize), m.bss, 0, 1)
	}
	segment("__LINKEDIT", base+uint64(textSize+dataSize), uint64(round(linkSize, page)), textSize, linkSize, 1, "", 0, 0, 0, 0)
	cmd(0x80000022, 48) // LC_DYLD_INFO_ONLY
	sym := cmd(2, 24)
	le.PutUint32(sym[8:], uint32(textSize))
	le.PutUint32(sym[16:], uint32(textSize))
	le.PutUint32(sym[20:], stringsSize)
	cmd(0xb, 80)
	loader := cmd(0xe, 12+len("/usr/lib/dyld")+1)
	le.PutUint32(loader[8:], 12)
	copy(loader[12:], "/usr/lib/dyld")
	ver := cmd(0x32, 24)
	le.PutUint32(ver[8:], 1)
	le.PutUint32(ver[12:], 11<<16)
	le.PutUint32(ver[16:], 11<<16)
	main := cmd(0x80000028, 24)
	le.PutUint64(main[8:], start)
	le.PutUint64(main[16:], 16<<20)
	lib := cmd(0xc, 24+len("/usr/lib/libSystem.B.dylib")+1)
	le.PutUint32(lib[8:], 24)
	le.PutUint32(lib[16:], 1<<16)
	le.PutUint32(lib[20:], 1<<16)
	copy(lib[24:], "/usr/lib/libSystem.B.dylib")
	uuid := cmd(0x1b, 24)
	sum := sha256.Sum256(m.code)
	copy(uuid[8:], sum[:16])
	sign := cmd(0x1d, 16)
	le.PutUint32(sign[8:], uint32(sigAt))
	le.PutUint32(sign[12:], uint32(sigSize))
	le.PutUint32(out[16:], uint32(count))
	le.PutUint32(out[20:], uint32(next-32))
	copy(out[start:], m.code)
	signMach(out[sigAt:], out[:sigAt], textSize)
	return out, nil
}

const (
	signPage        = 4096
	directoryHeader = 88
	identifier      = "kuda.native\x00"
)

func signatureSize(limit int) int {
	return 20 + directoryHeader + len(identifier) + (limit+signPage-1)/signPage*sha256.Size
}

// The embedded signature has a single CodeDirectory slot, no entitlements
// or certificate. The macOS kernel validates each signed page when loaded.
func signMach(sig, program []byte, textSize int) {
	be := binary.BigEndian
	be.PutUint32(sig, 0xfade0cc0)
	be.PutUint32(sig[4:], uint32(len(sig)))
	be.PutUint32(sig[8:], 1)
	be.PutUint32(sig[16:], 20)
	cd := sig[20:]
	be.PutUint32(cd, 0xfade0c02)
	be.PutUint32(cd[4:], uint32(len(cd)))
	be.PutUint32(cd[8:], 0x20400)
	be.PutUint32(cd[12:], 0x20002)
	be.PutUint32(cd[16:], directoryHeader+uint32(len(identifier)))
	be.PutUint32(cd[20:], directoryHeader)
	be.PutUint32(cd[28:], uint32((len(program)+signPage-1)/signPage))
	be.PutUint32(cd[32:], uint32(len(program)))
	cd[36], cd[37], cd[39] = sha256.Size, 2, 12
	be.PutUint64(cd[72:], uint64(textSize))
	be.PutUint64(cd[80:], 1)
	copy(cd[directoryHeader:], identifier)
	hashes := cd[directoryHeader+len(identifier):]
	for off := 0; off < len(program); off += signPage {
		v := sha256.Sum256(program[off:min(off+signPage, len(program))])
		copy(hashes, v[:])
		hashes = hashes[len(v):]
	}
}
