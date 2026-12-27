package replay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"math"
)

const (
	// MaxClipBytes is the hard limit for an uncompressed v1 clip.
	MaxClipBytes = 64 << 20
	// Bound the offset table, segment and marker slices and the per-tick
	// input map independently of the compressed or serialized size.
	maxTicks        = 1 << 20
	maxSegments     = 1 << 16
	maxMarkers      = 1 << 16
	maxPlayers      = 256
	magic           = "GXRPLY\x00\x00"
	clipOverhead    = 52 // header, marker count and checksum
	segmentOverhead = 20
	markerOverhead  = 10
)

var (
	// ErrFormat indicates invalid v1 data, including a checksum mismatch.
	ErrFormat = errors.New("replay: malformed clip")
	// ErrVersion indicates a clip from a different format version.
	ErrVersion = errors.New("replay: unsupported clip version")
)

// Unknown rate or a rate with a representable positive nanosecond period.
func validRate(hz float64) bool { return hz == 0 || hz > 1e9/(1<<63) && hz <= 1e9 }

func checksum(b []byte) uint64 {
	h := fnv.New64a()
	h.Write(b)
	return h.Sum64()
}

// Marshal encodes a self-contained little-endian v1 clip. Tick input
// streams are already encoded in ascending participant ID order.
func (r *Recording) Marshal() []byte {
	if r == nil || len(r.segments) == 0 {
		return nil
	}
	le := binary.LittleEndian
	b := make([]byte, 0, r.wireSize)
	b = append(b, magic...)
	b = le.AppendUint16(b, 1)
	b = le.AppendUint16(b, 0)
	b = le.AppendUint64(b, math.Float64bits(r.rate))
	b = le.AppendUint64(b, r.start)
	b = le.AppendUint64(b, r.end)
	b = le.AppendUint32(b, uint32(len(r.segments)))
	for _, s := range r.segments {
		b = le.AppendUint64(b, s.start)
		b = le.AppendUint32(b, uint32(len(s.snapshot)))
		b = append(b, s.snapshot...)
		b = le.AppendUint32(b, uint32(len(s.offsets)))
		b = le.AppendUint32(b, uint32(len(s.stream)))
		b = append(b, s.stream...)
	}
	b = le.AppendUint32(b, uint32(len(r.markers)))
	for _, m := range r.markers {
		b = le.AppendUint64(b, m.Tick)
		b = le.AppendUint16(b, uint16(len(m.Label)))
		b = append(b, m.Label...)
	}
	return le.AppendUint64(b, checksum(b))
}

type decoder struct {
	b   []byte
	bad bool
}

func (d *decoder) take(n uint64) []byte {
	if d.bad || n > uint64(len(d.b)) {
		d.bad = true
		return nil
	}
	v := d.b[:n:n]
	d.b = d.b[n:]
	return v
}
func (d *decoder) u16() uint16 {
	if b := d.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}
func (d *decoder) u32() uint64 {
	if b := d.take(4); b != nil {
		return uint64(binary.LittleEndian.Uint32(b))
	}
	return 0
}
func (d *decoder) u64() uint64 {
	if b := d.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}
func (d *decoder) number() uint64 {
	n, w := binary.Uvarint(d.b)
	if w <= 0 || w > 1 && d.b[w-1] == 0 {
		d.bad = true
		return 0
	}
	d.b = d.b[w:]
	return n
}

// tick is shared by the wire validator and playback. A nil player only
// validates. Never size a map from an unchecked count or narrow a length.
func (d *decoder) tick(p *Player) bool {
	n := d.number()
	if d.bad || n > maxPlayers || n > uint64(len(d.b)/2) {
		return false
	}
	var prev []byte
	for i := 0; i < int(n); i++ {
		key := d.take(d.number())
		data := d.take(d.number())
		if d.bad || i > 0 && bytes.Compare(prev, key) >= 0 {
			return false
		}
		if p != nil {
			p.input(i, key, data)
		}
		prev = key
	}
	return true
}

// Unmarshal validates the complete v1 envelope and tick streams before
// allocating indexes or copying payloads. Snapshot and input contents
// remain opaque and must be validated by the application.
func Unmarshal(data []byte) (*Recording, error) {
	if len(data) > MaxClipBytes {
		return nil, ErrLimit
	}
	if len(data) < clipOverhead+segmentOverhead || string(data[:8]) != magic {
		return nil, ErrFormat
	}
	body := data[:len(data)-8]
	if checksum(body) != binary.LittleEndian.Uint64(data[len(body):]) {
		return nil, ErrFormat
	}
	if binary.LittleEndian.Uint16(body[8:]) != 1 {
		return nil, ErrVersion
	}
	if err := decode(body, nil); err != nil {
		return nil, err
	}
	rec := &Recording{wireSize: len(data)}
	if err := decode(body, rec); err != nil {
		return nil, err
	}
	return rec, nil
}

func decode(body []byte, rec *Recording) error {
	d := decoder{b: body[10:]}
	if d.u16() != 0 {
		return ErrFormat
	} // reserved flags
	rate := math.Float64frombits(d.u64())
	lo, hi, n := d.u64(), d.u64(), d.u32()
	if d.bad || !validRate(rate) || lo > hi || n == 0 || n > uint64(len(d.b)/segmentOverhead) {
		return ErrFormat
	}
	if n > maxSegments {
		return ErrLimit
	}
	if rec != nil {
		rec.rate, rec.start, rec.end = rate, lo, hi
		rec.segments = make([]segment, n)
	}
	var end, total uint64
	for i := range n {
		start := d.u64()
		snap := d.take(d.u32())
		ticks := d.u32()
		stream := d.take(d.u32())
		if d.bad || ticks > uint64(len(stream)) || start > math.MaxUint64-ticks ||
			i == 0 && lo < start || i > 0 && start != end || n > 1 && ticks == 0 {
			return ErrFormat
		}
		end = start + ticks
		total += ticks
		if total > maxTicks {
			return ErrLimit
		}
		var offsets []uint32
		if rec != nil {
			offsets = make([]uint32, ticks)
		}
		rows := decoder{b: stream}
		for j := range ticks {
			if rec != nil {
				offsets[j] = uint32(len(stream) - len(rows.b))
			}
			if !rows.tick(nil) {
				return ErrFormat
			}
		}
		if len(rows.b) != 0 {
			return ErrFormat
		}
		if rec != nil {
			rec.segments[i] = segment{start: start, snapshot: bytes.Clone(snap), stream: bytes.Clone(stream), offsets: offsets}
		}
	}
	m := d.u32()
	if d.bad || hi > end || m > uint64(len(d.b)/markerOverhead) {
		return ErrFormat
	}
	if m > maxMarkers {
		return ErrLimit
	}
	if rec != nil && m != 0 {
		rec.markers = make([]Marker, m)
	}
	last := lo
	for i := range m {
		tick := d.u64()
		label := d.take(uint64(d.u16()))
		if d.bad || tick < last || tick > hi {
			return ErrFormat
		}
		if rec != nil {
			rec.markers[i] = Marker{Tick: tick, Label: string(label)}
		}
		last = tick
	}
	if len(d.b) != 0 {
		return ErrFormat
	}
	return nil
}
