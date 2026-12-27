package replay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
)

func reseal(data []byte) {
	n := len(data) - 8
	binary.LittleEndian.PutUint64(data[n:], checksum(data[:n]))
}

func TestUntrustedClips(t *testing.T) {
	good := fixture(t, fullHex)
	for i := 0; i < len(good); i++ {
		if _, err := Unmarshal(good[:i]); err == nil {
			t.Fatalf("accepted truncation at %d", i)
		}
	}
	damage := bytes.Clone(good)
	damage[52] ^= 1
	if _, err := Unmarshal(damage); !errors.Is(err, ErrFormat) {
		t.Fatal("ignored checksum")
	}
	le := binary.LittleEndian
	u32 := func(n uint32) []byte { return le.AppendUint32(nil, n) }
	u64 := func(n uint64) []byte { return le.AppendUint64(nil, n) }
	// Recompute the checksum for every damaged field. Offsets refer to the
	// published fullHex fixture so the structural checks run independently.
	for _, tc := range []struct {
		name   string
		offset int
		data   []byte
	}{
		{"signature", 0, []byte{0}},
		{"version", 8, []byte{2}},
		{"flags", 10, []byte{1}},
		{"rate_nan", 12, u64(math.Float64bits(math.NaN()))},
		{"rate_inf", 12, u64(math.Float64bits(math.Inf(1)))},
		{"rate_underflow", 12, u64(1)},
		{"rate_negative", 12, u64(math.Float64bits(-1))},
		{"before_first", 20, u64(6)},
		{"after_last", 28, u64(14)},
		{"reversed", 28, u64(6)},
		{"zero_segments", 36, u32(0)},
		{"segments", 36, u32(math.MaxUint32)},
		{"snapshot", 48, u32(math.MaxUint32)},
		{"ticks", 53, u32(math.MaxUint32)},
		{"extra_tick", 53, u32(1)},
		{"stream", 57, u32(math.MaxUint32)},
		{"key_count", 61, bytes.Repeat([]byte{255}, 10)},
		{"noncanonical_varint", 61, []byte{129, 0}},
		{"key_length", 62, []byte{127}},
		{"value_length", 68, []byte{127}},
		{"gap", 71, u64(10)},
		{"overlap", 71, u64(8)},
		{"duplicate_id", 106, []byte("0")},
		{"unsorted_id", 98, []byte("2")},
		{"marker_count", 157, u32(math.MaxUint32)},
		{"extra_bytes", 157, u32(3)},
		{"marker_start", 161, u64(6)},
		{"marker_label", 169, []byte{255, 255}},
		{"marker_order", 190, u64(8)},
		{"marker_end", 203, u64(14)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Clone(good)
			copy(data[tc.offset:], tc.data)
			reseal(data)
			want := ErrFormat
			if tc.name == "version" {
				want = ErrVersion
			}
			if rec, err := Unmarshal(data); rec != nil || !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
		})
	}
	// A bad final label must not allocate the segment and offset tables
	// or copy any of the preceding payloads.
	data := bytes.Clone(good)
	le.PutUint16(data[211:], math.MaxUint16)
	reseal(data)
	if got := testing.AllocsPerRun(50, func() {
		if _, err := Unmarshal(data); err == nil {
			t.Fatal("accepted bad final label")
		}
	}); got != 0 {
		t.Fatalf("decoding malformed clip allocated %g objects", got)
	}
}

func TestTickOverflow(t *testing.T) {
	c := new(counter)
	r := NewRecorder(c, Config{StartTick: math.MaxUint64 - 1})
	r.Record(nil)
	data := r.Recording().Marshal()
	rec, err := Unmarshal(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlayer(new(counter), rec)
	if err != nil || p.StepForward(2) != 1 || p.Tick() != math.MaxUint64 || p.Seek(math.MaxUint64-1) != nil {
		t.Fatal("failed last possible step")
	}
	r.Record(nil)
	if !errors.Is(r.Err(), ErrLimit) || r.Recording() != nil {
		t.Fatal("recording wrapped")
	}
	// Keep lo/hi and the keyframe consistent while forcing start+1 to wrap.
	binary.LittleEndian.PutUint64(data[20:], math.MaxUint64)
	binary.LittleEndian.PutUint64(data[40:], math.MaxUint64)
	reseal(data)
	if _, err := Unmarshal(data); !errors.Is(err, ErrFormat) {
		t.Fatal("clip tick arithmetic wrapped")
	}
}

func TestLimits(t *testing.T) {
	for _, rate := range []float64{-1, 1e10, math.NaN(), math.Inf(1), math.SmallestNonzeroFloat64} {
		if NewRecorder(new(counter), Config{TickRate: rate}).Err() == nil {
			t.Fatalf("accepted rate %v", rate)
		}
	}
	if _, err := NewPlayer(nil, recordCounter(t)); err == nil {
		t.Fatal("accepted nil sim")
	}
	if _, err := NewPlayer(new(counter), nil); err == nil {
		t.Fatal("accepted nil recording")
	}
	r := NewRecorder(new(counter), Config{})
	r.Mark(strings.Repeat("x", 1<<16))
	if !errors.Is(r.Err(), ErrLimit) {
		t.Fatal("oversized label")
	}
	// Repeated ID payloads are borrowed from a single input buffer.
	// Their combined size is checked before growing the stream.
	data := make([]byte, MaxClipBytes/maxPlayers)
	in := map[string]Input{}
	for i := range maxPlayers {
		in[string(rune(i))] = Input{data}
	}
	r = NewRecorder(new(counter), Config{})
	r.Record(in)
	if !errors.Is(r.Err(), ErrLimit) || len(r.rec.segments[0].stream) != 0 {
		t.Fatal("oversized tick accepted")
	}
	for k := range in {
		in[k] = Input{}
	}
	in["extra"] = Input{}
	r = NewRecorder(new(counter), Config{})
	r.Record(in)
	if !errors.Is(r.Err(), ErrLimit) {
		t.Fatal("too many players")
	}
	// The encoded size is plausible. Reject the tick count before
	// constructing an offset table four times the stream's size.
	const n = maxTicks + 1
	wire := make([]byte, clipOverhead+segmentOverhead+n)
	copy(wire, magic)
	wire[8] = 1
	binary.LittleEndian.PutUint64(wire[28:], n)
	binary.LittleEndian.PutUint32(wire[36:], 1)
	binary.LittleEndian.PutUint32(wire[52:], n)
	binary.LittleEndian.PutUint32(wire[56:], n)
	reseal(wire)
	if _, err := Unmarshal(wire); !errors.Is(err, ErrLimit) {
		t.Fatalf("excessive offset table: %v", err)
	}
}

func FuzzV1Clip(f *testing.F) {
	f.Add(fixture(f, fullHex))
	f.Add(fixture(f, partHex))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 8 || len(data) > MaxClipBytes {
			return
		}
		// Preserve a valid checksum so mutations exercise the body decoder.
		b := bytes.Clone(data)
		reseal(b)
		rec, err := Unmarshal(b)
		if err == nil && !bytes.Equal(rec.Marshal(), b) {
			t.Fatal("accepted a non-roundtrippable clip")
		}
	})
}
