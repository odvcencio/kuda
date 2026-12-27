// Package replay records fixed-step simulations and replays them without a
// clock, network or renderer. Recording and Player operate on simulation ticks.
// Tape is an independent playback cursor over a chosen range of frames.
//
// The saved clip format is compatible with GoSX v1. See NOTICE.
package replay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"slices"
	"strings"
)

// Input is one participant's opaque data for a tick.
type Input struct{ Data []byte }

// Simulation is driven serially. Tick must use stable input keys or sort
// them when order matters. The input map, data and restore bytes are valid
// for the duration of their calls. Snapshot may return reusable storage.
type Simulation interface {
	Tick(map[string]Input)
	Snapshot() []byte
	Restore([]byte)
}

// CheckedRestorer lets a simulation reject an invalid snapshot before it
// changes state. Player uses this in place of Restore when available.
type CheckedRestorer interface {
	RestoreSnapshot([]byte) error
}

// Config controls snapshot frequency and how much history a recorder keeps.
type Config struct {
	Interval  int // ticks per segment, defaults to 120
	MaxBytes  int // soft budget for closed segments, defaults to 64 MiB
	StartTick uint64
	TickRate  float64 // ticks per second, zero if unknown
}

// Marker identifies a point on the simulation's absolute timeline.
type Marker struct {
	Tick  uint64
	Label string
}

type segment struct {
	start    uint64
	snapshot []byte
	stream   []byte
	offsets  []uint32 // byte offset of each tick in stream
}

func (s *segment) cost() int { return 64 + len(s.snapshot) + len(s.stream) + 4*len(s.offsets) }

// Recording is immutable. Multiple players may read it independently.
// The visible range is inclusive and can start between stored snapshots.
type Recording struct {
	segments   []segment
	markers    []Marker
	start, end uint64
	rate       float64
	wireSize   int
}

// Start is the first visible state.
func (r *Recording) Start() uint64 { return r.start }

// End is the final visible state, after the last input.
func (r *Recording) End() uint64 { return r.end }

// TickRate returns the recorded rate in Hz, or zero if unknown.
func (r *Recording) TickRate() float64 { return r.rate }

// Markers returns a copy in recording order, including ties.
func (r *Recording) Markers() []Marker { return slices.Clone(r.markers) }

// ErrLimit means a clip would exceed a hard size, count or tick limit.
var ErrLimit = errors.New("replay: recording limit exceeded")

// Recorder captures a simulation before its first step and periodically
// thereafter. A recorder has one owner. Check Err before saving.
type Recorder struct {
	sim         Simulation
	cfg         Config
	rec         Recording
	closedBytes int
	keys        []string
	err         error
}

// NewRecorder immediately copies the initial snapshot. A nonpositive
// interval or history budget selects the default.
func NewRecorder(sim Simulation, cfg Config) *Recorder {
	if cfg.Interval <= 0 {
		cfg.Interval = 120
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = MaxClipBytes
	}
	r := &Recorder{sim: sim, cfg: cfg}
	if sim == nil || !validRate(cfg.TickRate) {
		r.err = errors.New("replay: invalid simulation or tick rate")
		return r
	}
	r.rec = Recording{start: cfg.StartTick, end: cfg.StartTick, rate: cfg.TickRate, wireSize: clipOverhead}
	r.open()
	return r
}

func (r *Recorder) open() {
	b := r.sim.Snapshot()
	if len(b) > MaxClipBytes-segmentOverhead {
		r.err = ErrLimit
		return
	}
	n := len(b) + segmentOverhead
	if len(r.rec.segments) > 0 {
		r.closedBytes += r.rec.segments[len(r.rec.segments)-1].cost()
		// Preserve the latest closed segment even when it alone exceeds
		// the soft budget. Hard limits apply to the entire recording.
		for len(r.rec.segments) > 1 && (r.closedBytes > r.cfg.MaxBytes || len(r.rec.segments) >= maxSegments) {
			r.drop()
		}
	}
	if !r.reserve(n) {
		return
	}
	r.rec.segments = append(r.rec.segments, segment{start: r.rec.end, snapshot: bytes.Clone(b)})
	r.rec.wireSize += n
}

func (r *Recorder) drop() {
	c := &r.rec
	old := &c.segments[0]
	r.closedBytes -= old.cost()
	c.wireSize -= segmentOverhead + len(old.snapshot) + len(old.stream)
	*old = segment{}
	c.segments = c.segments[1:]
	c.start = c.segments[0].start
	for len(c.markers) > 0 && c.markers[0].Tick < c.start {
		c.wireSize -= markerOverhead + len(c.markers[0].Label)
		c.markers[0] = Marker{}
		c.markers = c.markers[1:]
	}
}

// reserve evicts complete old segments before growing any buffer.
func (r *Recorder) reserve(n int) bool {
	for n > MaxClipBytes-r.rec.wireSize {
		if len(r.rec.segments) < 2 {
			r.err = ErrLimit
			return false
		}
		r.drop()
	}
	return true
}

func varintSize(n int) int { return max(1, (bits.Len(uint(n))+6)/7) }

// Record copies the inputs for the next step. Call it immediately before
// ticking the simulation. The caller may reuse both map and data afterward.
func (r *Recorder) Record(inputs map[string]Input) {
	if r.err != nil {
		return
	}
	c := &r.rec
	if c.end == math.MaxUint64 || len(inputs) > maxPlayers {
		r.err = ErrLimit
		return
	}
	// Count first so a large caller-owned payload cannot grow the stream
	// beyond the budget. Keep sorted keys off the per-tick allocation path.
	n := varintSize(len(inputs))
	for key, in := range inputs {
		if len(key) > MaxClipBytes || len(in.Data) > MaxClipBytes {
			r.err = ErrLimit
			return
		}
		n += varintSize(len(key)) + len(key) + varintSize(len(in.Data)) + len(in.Data)
		if n > MaxClipBytes {
			r.err = ErrLimit
			return
		}
		r.keys = append(r.keys, key)
	}
	if len(c.segments[len(c.segments)-1].offsets) >= r.cfg.Interval {
		r.open()
		if r.err != nil {
			return
		}
	}
	if c.end-c.start >= maxTicks {
		if len(c.segments) < 2 {
			r.err = ErrLimit
			return
		}
		r.drop()
	}
	if !r.reserve(n) {
		return
	}
	s := &c.segments[len(c.segments)-1]
	s.offsets = append(s.offsets, uint32(len(s.stream)))
	slices.Sort(r.keys)
	b := binary.AppendUvarint(slices.Grow(s.stream, n), uint64(len(inputs)))
	for _, key := range r.keys {
		data := inputs[key].Data
		b = binary.AppendUvarint(b, uint64(len(key)))
		b = append(b, key...)
		b = binary.AppendUvarint(b, uint64(len(data)))
		b = append(b, data...)
	}
	clear(r.keys)
	r.keys = r.keys[:0]
	s.stream = b
	c.wireSize += n
	c.end++
}

// Mark appends a label at the current state. Labels at the same tick
// stay in insertion order.
func (r *Recorder) Mark(label string) Marker {
	if r.err != nil {
		return Marker{}
	}
	if len(label) > math.MaxUint16 || len(r.rec.markers) >= maxMarkers {
		r.err = ErrLimit
		return Marker{}
	}
	n := markerOverhead + len(label)
	if !r.reserve(n) {
		return Marker{}
	}
	m := Marker{Tick: r.rec.end, Label: strings.Clone(label)}
	r.rec.markers = append(r.rec.markers, m)
	r.rec.wireSize += n
	return m
}

// Err returns the first recording failure. Subsequent edits have no effect.
func (r *Recorder) Err() error { return r.err }

// Recording returns a stable view, or nil after a recording failure.
// Later steps only append to the current segment's stream and offset table.
func (r *Recorder) Recording() *Recording {
	if r.err != nil {
		return nil
	}
	c := r.rec
	c.segments = slices.Clone(c.segments)
	c.markers = slices.Clone(c.markers)
	return &c
}
