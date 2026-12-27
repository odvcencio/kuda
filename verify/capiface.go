package verify

import (
	"math"
	"sync"

	"github.com/odvcencio/kuda/ir"
)

// GrantHandle is an 8-byte generational capability handle {slot, generation}.
type GrantHandle struct {
	Slot uint32
	Gen  uint32
}

// Pack encodes a GrantHandle into a single uint64 (low=slot, high=generation).
func (h GrantHandle) Pack() uint64 {
	return uint64(h.Slot) | (uint64(h.Gen) << 32)
}

// UnpackGrantHandle decodes a packed uint64 into a GrantHandle.
func UnpackGrantHandle(v uint64) GrantHandle {
	return GrantHandle{Slot: uint32(v), Gen: uint32(v >> 32)}
}

type grantSlot struct {
	active     bool
	revoked    bool
	retired    bool
	gen        uint32
	parentSlot int // -1 for root grant
	parentGen  uint32
	depth      uint8
	bindingID  uint32
	fid        uint32
	ownsFid    bool
	mode       ir.CapMode
	verbMask   ir.CapVerbMask
	path       string
}

// GrantTable implements the fixed 256-entry generational capability grant table
// shared between verify.Namespace tests and MIRI execution.
type GrantTable struct {
	mu    sync.Mutex
	slots [ir.GrantTableSize]grantSlot
	ns    *Namespace
}

// NewGrantTable creates a fixed 256-entry grant table backed by ns (may be nil for unit tests).
func NewGrantTable(ns *Namespace) *GrantTable {
	gt := &GrantTable{ns: ns}
	for i := range gt.slots {
		gt.slots[i].parentSlot = -1
	}
	return gt
}

func (gt *GrantTable) allocSlotLocked() (int, bool) {
	for i := range gt.slots {
		if !gt.slots[i].active && !gt.slots[i].retired {
			return i, true
		}
	}
	return -1, false
}

func (gt *GrantTable) validateLocked(h GrantHandle) (*grantSlot, int32) {
	if h.Slot >= ir.GrantTableSize || h.Gen == 0 {
		return nil, ir.GrantErrnoBadHandle
	}
	s := &gt.slots[h.Slot]
	if !s.active || s.retired || s.gen != h.Gen || s.revoked {
		return nil, ir.GrantErrnoBadHandle
	}
	// Walk ancestors to enforce transitive revocation and generation validity.
	ps, pg := s.parentSlot, s.parentGen
	for hops := 0; ps >= 0 && hops <= ir.GrantMaxDepth; hops++ {
		if ps >= ir.GrantTableSize {
			return nil, ir.GrantErrnoBadHandle
		}
		p := &gt.slots[ps]
		if !p.active || p.retired || p.gen != pg || p.revoked {
			return nil, ir.GrantErrnoBadHandle
		}
		ps, pg = p.parentSlot, p.parentGen
	}
	return s, ir.GrantErrnoOK
}

// Acquire opens a root grant for binding inside the backing Namespace.
func (gt *GrantTable) Acquire(b *ir.CapBinding) (GrantHandle, int32) {
	if b == nil {
		return GrantHandle{}, ir.GrantErrnoDenied
	}
	gt.mu.Lock()
	defer gt.mu.Unlock()
	idx, ok := gt.allocSlotLocked()
	if !ok {
		return GrantHandle{}, ir.GrantErrnoExhausted
	}
	var fid uint32
	if gt.ns != nil {
		var openMode OpenMode
		switch b.Mode {
		case ir.CapWO:
			openMode = OpenWriteOnly
		case ir.CapRW:
			openMode = OpenReadWrite
		case ir.CapCtl:
			openMode = OpenControl
		default:
			openMode = OpenReadOnly
		}
		f, err := gt.ns.Open(b.Path, openMode)
		if err != ErrnoOK {
			return GrantHandle{}, ir.GrantErrnoDenied
		}
		fid = f
	}
	s := &gt.slots[idx]
	nextGen := s.gen + 1
	if nextGen == 0 {
		s.retired = true
		return GrantHandle{}, ir.GrantErrnoExhausted
	}
	s.active = true
	s.revoked = false
	s.gen = nextGen
	s.parentSlot = -1
	s.parentGen = 0
	s.depth = 0
	s.bindingID = b.ID
	s.fid = fid
	s.ownsFid = true
	s.mode = b.Mode
	s.verbMask = b.VerbMask
	s.path = b.Path
	return GrantHandle{Slot: uint32(idx), Gen: s.gen}, ir.GrantErrnoOK
}

// Delegate derives a narrower independent linear child handle from parent.
func (gt *GrantTable) Delegate(parent GrantHandle, child *ir.CapBinding) (GrantHandle, int32) {
	if child == nil {
		return GrantHandle{}, ir.GrantErrnoDenied
	}
	gt.mu.Lock()
	defer gt.mu.Unlock()
	ps, errno := gt.validateLocked(parent)
	if errno != ir.GrantErrnoOK {
		return GrantHandle{}, errno
	}
	if int(ps.depth) >= ir.GrantMaxDepth {
		return GrantHandle{}, ir.GrantErrnoDenied
	}
	if !ir.GrantCanAttenuate(ps.path, ps.mode, ps.verbMask, child.Path, child.Mode, child.VerbMask) {
		return GrantHandle{}, ir.GrantErrnoDenied
	}
	idx, ok := gt.allocSlotLocked()
	if !ok {
		return GrantHandle{}, ir.GrantErrnoExhausted
	}
	s := &gt.slots[idx]
	nextGen := s.gen + 1
	if nextGen == 0 {
		s.retired = true
		return GrantHandle{}, ir.GrantErrnoExhausted
	}
	s.active = true
	s.revoked = false
	s.gen = nextGen
	s.parentSlot = int(parent.Slot)
	s.parentGen = parent.Gen
	s.depth = ps.depth + 1
	s.bindingID = child.ID
	s.fid = ps.fid
	s.ownsFid = false
	s.mode = child.Mode
	s.verbMask = child.VerbMask
	s.path = child.Path
	return GrantHandle{Slot: uint32(idx), Gen: s.gen}, ir.GrantErrnoOK
}

// Invoke validates authority and dispatches a read/write/ctl/stat/watch call.
func (gt *GrantTable) Invoke(h GrantHandle, verb string, verbMask ir.CapVerbMask, buf []byte) (int, int32) {
	_, needMode, ok := ir.ParseCapVerb(verb)
	if !ok {
		return 0, ir.GrantErrnoDenied
	}
	gt.mu.Lock()
	s, errno := gt.validateLocked(h)
	if errno != ir.GrantErrnoOK {
		gt.mu.Unlock()
		return 0, errno
	}
	if s.verbMask&verbMask == 0 || !s.mode.Subsumes(needMode) {
		gt.mu.Unlock()
		return 0, ir.GrantErrnoDenied
	}
	fid := s.fid
	ns := gt.ns
	gt.mu.Unlock()

	if ns == nil {
		return len(buf), ir.GrantErrnoOK
	}
	switch verb {
	case "read", "watch", "stat":
		data, err := ns.Read(fid, len(buf))
		if err != ErrnoOK {
			return 0, ir.GrantErrnoDenied
		}
		n := copy(buf, data)
		return n, ir.GrantErrnoOK
	case "write", "ctl":
		n, err := ns.Write(fid, buf)
		if err != ErrnoOK {
			return 0, ir.GrantErrnoDenied
		}
		return n, ir.GrantErrnoOK
	default:
		return 0, ir.GrantErrnoDenied
	}
}

// Revoke invalidates h and all its descendants while leaving siblings untouched.
func (gt *GrantTable) Revoke(h GrantHandle) int32 {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if h.Slot >= ir.GrantTableSize || h.Gen == 0 {
		return ir.GrantErrnoBadHandle
	}
	s := &gt.slots[h.Slot]
	if !s.active || s.retired || s.gen != h.Gen {
		return ir.GrantErrnoBadHandle
	}
	s.revoked = true
	// Propagate revocation to all active descendants iteratively.
	changed := true
	for changed {
		changed = false
		for i := range gt.slots {
			c := &gt.slots[i]
			if !c.active || c.revoked || c.parentSlot < 0 {
				continue
			}
			p := &gt.slots[c.parentSlot]
			if !p.active || p.gen != c.parentGen || p.revoked {
				c.revoked = true
				changed = true
			}
		}
	}
	return ir.GrantErrnoOK
}

// Clunk consumes h (even if revoked) and releases backing Fid exactly once on root close.
func (gt *GrantTable) Clunk(h GrantHandle) int32 {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if h.Slot >= ir.GrantTableSize || h.Gen == 0 {
		return ir.GrantErrnoBadHandle
	}
	s := &gt.slots[h.Slot]
	if !s.active || s.gen != h.Gen {
		return ir.GrantErrnoBadHandle
	}
	s.active = false
	s.revoked = true
	if s.gen == math.MaxUint32 {
		s.retired = true
	}
	if s.ownsFid {
		// Invalidate any still-open descendants of this root handle.
		for i := range gt.slots {
			c := &gt.slots[i]
			if c.active && c.parentSlot == int(h.Slot) && c.parentGen == h.Gen {
				c.revoked = true
			}
		}
		if gt.ns != nil {
			gt.ns.Clunk(s.fid)
		}
		s.ownsFid = false
	}
	s.parentSlot = -1
	s.parentGen = 0
	return ir.GrantErrnoOK
}

// SetSlotGenerationForTest forces a slot's generation counter (used for wraparound retirement proofs).
func (gt *GrantTable) SetSlotGenerationForTest(slot uint32, gen uint32) {
	gt.mu.Lock()
	defer gt.mu.Unlock()
	if slot < ir.GrantTableSize {
		gt.slots[slot].gen = gen
	}
}
