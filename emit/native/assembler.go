package native

import (
	"encoding/binary"
	"fmt"
	"math"
)

var le = binary.LittleEndian

// Internal calls take a pointer to a caller-owned block of arguments,
// prefixed by the result when it does not travel in a register. Four
// saved registers survive calls and parks. The platform ABI applies
// only at process entry and OS service calls.
type reg uint8

const (
	a reg = iota
	b
	c
	d
	e
	f
	tmp
	src
	dst
	fp
	sp
	worker
	saved0
)

const savedRegs = 4

// Condition numbers are the x86 encodings. The low bit reverses a branch.
type cond uint8

const (
	overflow  cond = 0
	below     cond = 2
	aboveEq   cond = 3
	equal     cond = 4
	notEqual  cond = 5
	belowEq   cond = 6
	above     cond = 7
	unordered cond = 10
	ordered   cond = 11
	less      cond = 12
	greaterEq cond = 13
	lessEq    cond = 14
	greater   cond = 15
)

var armCondition = [...]uint32{6, 7, 3, 2, 0, 1, 9, 8, 4, 5, 6, 7, 11, 10, 13, 12}

type section uint8

const (
	undefined section = iota
	textSection
	dataSection
	importSection
)

type label struct {
	section section
	offset  int
}
type relocation uint8

const (
	rel32 relocation = iota
	branch26
	page21
)

type link struct {
	at     int
	kind   relocation
	target *label
}
type literal struct {
	key string
	pos *label
}
type assembler struct {
	poolWorkers *workerPool
	target      Target
	arm         bool
	code        []byte
	links       []link
	constants   []literal
	pool        map[string]*label
	bss         int
	imports     map[string]*label
	// Functions and branches target offsets within code. Constants follow
	// the final instruction and share the read-only text mapping.
}

func newAssembler(t Target) *assembler {
	return &assembler{target: t, arm: t.Arch == "arm64", pool: make(map[string]*label), imports: make(map[string]*label)}
}

func (m *assembler) mark(l *label) { *l = label{textSection, len(m.code)} }
func (m *assembler) literal(s string) *label {
	if pos, ok := m.pool[s]; ok {
		return pos
	}
	pos := new(label)
	m.pool[s] = pos
	m.constants = append(m.constants, literal{s, pos})
	return pos
}

func (m *assembler) data(size, align int) *label {
	start := round(m.bss, align)
	m.bss = start + size
	return &label{dataSection, start}
}

func (m *assembler) bytes(values ...byte) { m.code = append(m.code, values...) }
func (m *assembler) word(v uint32)        { m.code = le.AppendUint32(m.code, v) }
func (m *assembler) ref(kind relocation, target *label) {
	m.links = append(m.links, link{len(m.code), kind, target})
}
func (m *assembler) rel(l *label) { m.ref(rel32, l); m.word(0) }
func (m *assembler) call(l *label) {
	if m.arm {
		m.ref(branch26, l)
		m.word(0x94000000)
		return
	}
	m.bytes(0xe8)
	m.rel(l)
}
func (m *assembler) jump(l *label) {
	if m.arm {
		m.ref(branch26, l)
		m.word(0x14000000)
		return
	}
	m.bytes(0xe9)
	m.rel(l)
}
func (m *assembler) branch(cc cond, l *label) {
	if m.arm {
		// Skip an unconditional branch on the inverse condition. This keeps
		// conditional branches valid even in functions larger than 1 MiB.
		m.word(0x54000040 | armCondition[cc^1])
		m.jump(l)
		return
	}
	m.bytes(0x0f, 0x80|byte(cc))
	m.rel(l)
}
func (m *assembler) address(r reg, l *label) {
	if m.arm {
		m.ref(page21, l)
		m.word(0x90000000 | ar(r))
		m.word(0x91000000 | ar(r)<<5 | ar(r))
		return
	}
	m.rex(true, xr(r), 0)
	m.bytes(0x8d, 5|(xr(r)&7)<<3)
	m.rel(l)
}

// Addresses are virtual, so the same fixups work with a file header, a
// zero-fill data segment or an import table between the code and its data.
func (m *assembler) link(code, data, imports int64) error {
	for _, x := range m.links {
		if x.target == nil || x.target.section == undefined {
			return fmt.Errorf("native: unresolved label at %#x", x.at)
		}
		base := [...]int64{0, code, data, imports}[x.target.section]
		addr := base + int64(x.target.offset)
		pc := code + int64(x.at)
		p := m.code[x.at:]
		switch x.kind {
		case rel32:
			delta := addr - pc - 4
			if delta < math.MinInt32 || delta > math.MaxInt32 {
				return fmt.Errorf("native: x86 displacement out of range at %#x", x.at)
			}
			le.PutUint32(p, uint32(delta))
		case branch26:
			delta := addr - pc
			if delta&3 != 0 || delta < -(1<<27) || delta >= 1<<27 {
				return fmt.Errorf("native: arm64 branch out of range at %#x", x.at)
			}
			le.PutUint32(p, le.Uint32(p)&0xfc000000|uint32(delta>>2)&0x03ffffff)
		case page21:
			delta := (addr >> 12) - (pc >> 12)
			if delta < -(1<<20) || delta >= 1<<20 {
				return fmt.Errorf("native: arm64 page out of range at %#x", x.at)
			}
			u := uint32(delta)
			le.PutUint32(p, le.Uint32(p)&0x9f00001f|(u&3)<<29|(u>>2&0x7ffff)<<5)
			le.PutUint32(p[4:], le.Uint32(p[4:])&^0x003ffc00|uint32(addr&4095)<<10)
		}
	}
	return nil
}

func (m *assembler) image() ([]byte, error) {
	for _, x := range m.constants {
		m.mark(x.pos)
		m.code = append(m.code, x.key...)
		m.bytes(0)
	}
	switch m.target.OS {
	case "linux", "freebsd":
		return m.elf()
	case "windows":
		return m.pe()
	case "darwin":
		return m.macho()
	default:
		return nil, fmt.Errorf("native: invalid target %s", m.target)
	}
}
