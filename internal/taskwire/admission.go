package taskwire

import (
	"encoding/binary"
	"errors"
	"hash/crc32"

	"github.com/odvcencio/kuda/ir"
)

const (
	Magic         = "KDT1"
	SchemaVersion = 1
	HeaderLen     = 152
	MaxFrameLen   = 65536
	MaxEnvLen     = MaxFrameLen - HeaderLen
)

var le = binary.LittleEndian
var castagnoli = crc32.MakeTable(crc32.Castagnoli)

func CRC32C(b []byte) uint32 { return crc32.Checksum(b, castagnoli) }

type Envelope struct {
	CodeDigest          [32]byte
	FnTableID           uint32
	UsesMask            uint64
	Budget              ir.TaskBudget
	ParentRunID, TaskID [16]byte
	Env                 []byte
}

func Slots(b ir.TaskBudget) [7]uint64 {
	return [7]uint64{b.ArenaBytes, b.MaxThreads, b.DiskWriteBytes, b.StackBytes, b.AllocBytes, b.MaxSteps, b.TimeoutMillis}
}

func budget(s [7]uint64) ir.TaskBudget {
	return ir.TaskBudget{ArenaBytes: s[0], MaxThreads: s[1], DiskWriteBytes: s[2], StackBytes: s[3], AllocBytes: s[4], MaxSteps: s[5], TimeoutMillis: s[6]}
}

func Valid(b ir.TaskBudget) bool { return b.MaxThreads > 0 && b.TimeoutMillis > 0 }

// Reserve subtracts concurrent resource claims. Siblings share a deadline.
func Reserve(parent, child ir.TaskBudget) (ir.TaskBudget, bool) {
	p := Slots(parent)
	if !Valid(child) {
		return parent, false
	}
	for i, n := range Slots(child) {
		if n > p[i] {
			return parent, false
		}
		if i != 6 {
			p[i] -= n
		}
	}
	return budget(p), true
}

var ErrFrame = errors.New("invalid KDT1 frame")

func (e Envelope) MarshalBinary() ([]byte, error) {
	if len(e.Env) > MaxEnvLen || e.FnTableID == 0 || !Valid(e.Budget) {
		return nil, ErrFrame
	}
	p := make([]byte, HeaderLen+len(e.Env))
	copy(p, Magic)
	le.PutUint16(p[4:], SchemaVersion)
	le.PutUint16(p[6:], HeaderLen)
	copy(p[8:], e.CodeDigest[:])
	le.PutUint32(p[40:], e.FnTableID)
	le.PutUint64(p[48:], e.UsesMask)
	for i, n := range Slots(e.Budget) {
		le.PutUint64(p[56+8*i:], n)
	}
	copy(p[112:], e.ParentRunID[:])
	copy(p[128:], e.TaskID[:])
	le.PutUint32(p[144:], uint32(len(e.Env)))
	le.PutUint32(p[148:], CRC32C(p[:148]))
	copy(p[152:], e.Env)
	return p, nil
}

func DecodeEnvelope(p []byte) (Envelope, error) {
	var e Envelope
	if len(p) < HeaderLen || len(p) > MaxFrameLen || string(p[:4]) != Magic || le.Uint16(p[4:]) != SchemaVersion || le.Uint16(p[6:]) != HeaderLen || le.Uint32(p[44:]) != 0 || le.Uint32(p[144:]) != uint32(len(p)-HeaderLen) || le.Uint32(p[148:]) != CRC32C(p[:148]) {
		return e, ErrFrame
	}
	copy(e.CodeDigest[:], p[8:])
	e.FnTableID = le.Uint32(p[40:])
	e.UsesMask = le.Uint64(p[48:])
	var s [7]uint64
	for i := range s {
		s[i] = le.Uint64(p[56+8*i:])
	}
	e.Budget = budget(s)
	if !Valid(e.Budget) || e.FnTableID == 0 {
		return Envelope{}, ErrFrame
	}
	copy(e.ParentRunID[:], p[112:])
	copy(e.TaskID[:], p[128:])
	e.Env = p[HeaderLen:]
	return e, nil
}

func (m Manifest) Admit(e Envelope, grants uint64) error {
	if e.CodeDigest != m.CodeDigest || e.FnTableID == 0 || uint64(e.FnTableID) > uint64(len(m.Entries)) {
		return ErrFrame
	}
	t := m.Entries[e.FnTableID-1]
	if e.UsesMask != t.UsesMask || e.UsesMask&^grants != 0 || len(e.Env) != int(t.EnvSize) {
		return ErrFrame
	}
	if _, ok := Reserve(t.Budget, e.Budget); !ok {
		return ErrFrame
	}
	return nil
}
