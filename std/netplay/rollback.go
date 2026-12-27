package netplay

const (
	fnv64Offset uint64 = 14695981039346656037
	fnv64Prime  uint64 = 1099511628211
)

// RollbackRing stores fixed-size flat world snapshots inside one contiguous
// pre-allocated byte slab. All hot-path operations allocate zero heap bytes.
type RollbackRing struct {
	slab       []byte
	frameBytes int
	window     int
	frames     []uint32
	valid      []bool
	checksums  []uint64
}

// NewRollbackRing allocates a single flat contiguous slab partitioned into
// windowFrames equal rollback slots (`frameBytes = slabBytes / windowFrames`).
func NewRollbackRing(slabBytes, windowFrames int) *RollbackRing {
	if windowFrames < 1 {
		windowFrames = 1
	}
	if slabBytes < windowFrames {
		slabBytes = windowFrames
	}
	frameBytes := slabBytes / windowFrames
	return &RollbackRing{
		slab:       make([]byte, frameBytes*windowFrames),
		frameBytes: frameBytes,
		window:     windowFrames,
		frames:     make([]uint32, windowFrames),
		valid:      make([]bool, windowFrames),
		checksums:  make([]uint64, windowFrames),
	}
}

// FrameBytes returns the byte capacity of each snapshot slot.
func (r *RollbackRing) FrameBytes() int { return r.frameBytes }

// WindowFrames returns the number of rollback slots in the ring.
func (r *RollbackRing) WindowFrames() int { return r.window }

// SaveFrame copies state into the ring slot for frame, computes and records its
// FNV-1a 64-bit checksum, and returns that checksum (0 heap allocations).
func (r *RollbackRing) SaveFrame(frame uint32, state []byte) uint64 {
	slot := int(frame % uint32(r.window))
	off := slot * r.frameBytes
	n := len(state)
	if n > r.frameBytes {
		n = r.frameBytes
	}
	copy(r.slab[off:off+n], state[:n])
	if n < r.frameBytes {
		clear(r.slab[off+n : off+r.frameBytes])
	}
	sum := ChecksumFNV64(r.slab[off : off+n])
	r.frames[slot] = frame
	r.valid[slot] = true
	r.checksums[slot] = sum
	return sum
}

// LoadFrame copies the stored snapshot for frame into dst and returns its saved
// checksum and true, or (0, false) if the slot is empty or overwritten by a newer frame.
func (r *RollbackRing) LoadFrame(frame uint32, dst []byte) (uint64, bool) {
	slot := int(frame % uint32(r.window))
	if !r.valid[slot] || r.frames[slot] != frame {
		return 0, false
	}
	off := slot * r.frameBytes
	n := len(dst)
	if n > r.frameBytes {
		n = r.frameBytes
	}
	copy(dst[:n], r.slab[off:off+n])
	return r.checksums[slot], true
}

// ChecksumFNV64 computes an allocation-free FNV-1a 64-bit hash over state.
func ChecksumFNV64(state []byte) uint64 {
	h := fnv64Offset
	for _, b := range state {
		h ^= uint64(b)
		h *= fnv64Prime
	}
	return h
}

// XORDelta writes prev ^ curr into dst and returns the number of bytes written (0 allocs).
func XORDelta(prev, curr, dst []byte) int {
	n := len(prev)
	if len(curr) < n {
		n = len(curr)
	}
	if len(dst) < n {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		dst[i] = prev[i] ^ curr[i]
	}
	return n
}

// ApplyXORDelta reconstructs curr = base ^ delta into dst (0 allocs).
func ApplyXORDelta(base, delta, dst []byte) int {
	return XORDelta(base, delta, dst)
}

// StepRng is a deterministic xorshift64* PRNG safe for rollback simulation.
type StepRng struct {
	State uint64
}

// NewStepRng initializes a deterministic StepRng (non-zero fallback when seed == 0).
func NewStepRng(seed uint64) StepRng {
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	return StepRng{State: seed}
}

// NextU64 advances and returns the next pseudo-random uint64.
func (r *StepRng) NextU64() uint64 {
	x := r.State
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	r.State = x
	return x * 0x2545F4914F6CDD1D
}

// NextI32 returns a deterministic int32 in [lo, hi].
func (r *StepRng) NextI32(lo, hi int32) int32 {
	if hi <= lo {
		return lo
	}
	span := uint64(uint32(hi-lo)) + 1
	return lo + int32(r.NextU64()%span)
}
