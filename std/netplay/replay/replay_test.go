package replay

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"testing"
)

// Produced with m31labs.dev/gosx v0.70.1-0.20261226014417-56bc5cd144a8.
// The first is the counter script below. The second is its Clip(8, 11),
// beginning one tick after the stored opening keyframe.
const fullHex = "475852504c590000010000000000000000003e4007000000000000000d000000000000000300" +
	"000007000000000000000100000005020000000a00000001056c6f63616c0101000900000000" +
	"0000000100000030020000001900000002057465616d300105057465616d3101070105746561" +
	"6d30000b0000000000000001000000d402000000130000000205736c6f7430010205736c6f74" +
	"3102ff0000040000000700000000000000050072656164790900000000000000040070616972" +
	"09000000000000000300e298850d000000000000000400646f6e65e467cd2735bbd5c6"
const partHex = "475852504c590000010000000000000000003e4008000000000000000b000000000000000200" +
	"000007000000000000000100000005020000000a00000001056c6f63616c0101000900000000" +
	"0000000100000030020000001900000002057465616d300105057465616d3101070105746561" +
	"6d300002000000090000000000000004007061697209000000000000000300e2988588ed976c" +
	"6e4d8d31"

func fixture(t testing.TB, text string) []byte {
	t.Helper()
	b, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type counter struct {
	value           byte
	restores, steps int
}

func (c *counter) Snapshot() []byte { return []byte{c.value} }
func (c *counter) Restore(b []byte) { c.restores++; c.value = b[0] }
func (c *counter) Tick(inputs map[string]Input) {
	c.steps++
	c.value *= 3
	for _, in := range inputs {
		for _, b := range in.Data {
			c.value += b
		}
	}
}

func recordCounter(t *testing.T) *Recording {
	t.Helper()
	c := &counter{value: 5}
	r := NewRecorder(c, Config{Interval: 2, StartTick: 7, TickRate: 30})
	tick := func(in map[string]Input) { r.Record(in); c.Tick(in) }
	r.Mark("ready")
	tick(map[string]Input{"local": {[]byte{1}}})
	tick(nil)
	r.Mark("pair")
	r.Mark("★")
	tick(map[string]Input{"team1": {[]byte{7}}, "team0": {[]byte{5}}})
	tick(map[string]Input{"team0": {}})
	tick(map[string]Input{"slot1": {[]byte{255, 0}}, "slot0": {[]byte{2}}})
	tick(nil)
	r.Mark("done")
	if r.Err() != nil {
		t.Fatal(r.Err())
	}
	return r.Recording()
}

func TestV1Clips(t *testing.T) {
	if got := recordCounter(t).Marshal(); !bytes.Equal(got, fixture(t, fullHex)) {
		t.Fatalf("v1 changed: %x", got)
	}
	values := [...]byte{5, 16, 48, 156, 212, 125, 119}
	for _, tc := range []struct {
		text   string
		lo, hi uint64
		marks  []Marker
	}{
		{fullHex, 7, 13, []Marker{{7, "ready"}, {9, "pair"}, {9, "★"}, {13, "done"}}},
		{partHex, 8, 11, []Marker{{9, "pair"}, {9, "★"}}},
	} {
		wire := fixture(t, tc.text)
		rec, err := Unmarshal(wire)
		if err != nil {
			t.Fatal(err)
		}
		clear(wire)
		clear(rec.Markers())
		if rec.Start() != tc.lo || rec.End() != tc.hi || rec.TickRate() != 30 || !slices.Equal(rec.Markers(), tc.marks) || !bytes.Equal(rec.Marshal(), fixture(t, tc.text)) {
			t.Fatal("visible range, rate, marker order or ownership differs")
		}
		c := new(counter)
		p, err := NewPlayer(c, rec)
		if err != nil {
			t.Fatal(err)
		}
		if p.Tick() != tc.lo || p.Seeks() != 1 || p.Recording() != rec || c.value != values[tc.lo-7] {
			t.Fatal("wrong initial state")
		}
		for _, tick := range []uint64{tc.hi, tc.lo, 9, 10, 8, tc.hi} {
			if err := p.Seek(tick); err != nil || c.value != values[tick-7] {
				t.Fatalf("tick %d: %v, state %d", tick, err, c.value)
			}
		}
		if !errors.Is(p.Seek(tc.lo-1), ErrOutOfRange) || !errors.Is(p.Seek(tc.hi+1), ErrOutOfRange) || p.Tick() != tc.hi || p.Err() != nil {
			t.Fatal("invalid seek changed playback")
		}
	}
}

func TestSeekAndVerification(t *testing.T) {
	rec := recordCounter(t)
	c := new(counter)
	p, err := NewPlayer(c, rec)
	if err != nil {
		t.Fatal(err)
	}
	if p.StepForward(-1) != 0 || p.StepForward(math.MaxInt) != 6 || c.restores != 1 || c.steps != 6 || c.value != 119 {
		t.Fatal("straight playback must never restore intermediate snapshots")
	}
	if err := p.Seek(9); err != nil || c.restores != 2 || c.steps != 6 {
		t.Fatal("missed exact keyframe")
	}
	if err := p.Seek(10); err != nil || c.restores != 2 || c.steps != 7 {
		t.Fatal("replayed too much within an interval")
	}
	if err := p.Seek(13); err != nil || c.restores != 3 || c.steps != 9 {
		t.Fatal("cross-interval seek missed nearest keyframe")
	}
}

type checkedCounter struct {
	counter
	reject byte
}

var errRefused = errors.New("invalid snapshot")

func (c *checkedCounter) RestoreSnapshot(snapshot []byte) error {
	if len(snapshot) != 1 || snapshot[0] == c.reject {
		return errRefused
	}
	c.Restore(snapshot)
	snapshot[0]++ // even a destructive restore must not change other players
	return nil
}

func TestCheckedRestore(t *testing.T) {
	rec := recordCounter(t)
	if _, err := NewPlayer(&checkedCounter{reject: 5}, rec); !errors.Is(err, errRefused) {
		t.Fatal(err)
	}
	c := &checkedCounter{reject: 48}
	p, err := NewPlayer(c, rec)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(p.Seek(10), errRefused) || p.Tick() != 7 || p.Seeks() != 1 || p.Err() != errRefused || c.value != 5 {
		t.Fatal("refused restore moved simulation or cursor")
	}
	if !bytes.Equal(rec.Marshal(), fixture(t, fullHex)) {
		t.Fatal("snapshot was mutable")
	}
}

type seats struct {
	keys   [2]string
	scores [2]byte
}

func (s *seats) Snapshot() []byte { return s.scores[:] }
func (s *seats) Restore(b []byte) { copy(s.scores[:], b) }
func (s *seats) Tick(in map[string]Input) {
	if len(in) != 2 {
		panic("wrong lane count")
	}
	for i, key := range s.keys {
		s.scores[i] += in[key].Data[0]
		in[key].Data[0] = 255
		delete(in, key)
	}
}

func TestIndependentPairedAndCoopPlayback(t *testing.T) {
	for _, keys := range [][2]string{{"team0", "team1"}, {"slot0", "slot1"}} {
		live := &seats{keys: keys}
		r := NewRecorder(live, Config{Interval: 3})
		buf := []byte{0, 0}
		in := map[string]Input{}
		for i := byte(1); i <= 8; i++ {
			buf[0], buf[1] = i, 2*i
			in[keys[1]], in[keys[0]] = Input{buf[1:]}, Input{buf[:1]}
			r.Record(in)
			live.Tick(in)
		}
		rec, err := Unmarshal(r.Recording().Marshal())
		if err != nil {
			t.Fatal(err)
		}
		a, b := &seats{keys: keys}, &seats{keys: keys}
		pa, err := NewPlayer(a, rec)
		if err != nil {
			t.Fatal(err)
		}
		pb, err := NewPlayer(b, rec)
		if err != nil {
			t.Fatal(err)
		}
		if pa.StepForward(8) != 8 || a.scores != [2]byte{36, 72} || pb.Seek(4) != nil || b.scores != [2]byte{10, 20} {
			t.Fatal("crossed input lanes")
		}
		if pa.Seek(1) != nil || pb.StepForward(4) != 4 || b.scores != live.scores || a.scores != [2]byte{1, 2} {
			t.Fatal("mutable data leaked across players")
		}
		if got := testing.AllocsPerRun(50, func() { pa.Seek(0); pa.StepForward(8) }); got != 0 {
			t.Fatalf("steady seek/playback allocations %g", got)
		}
	}
}

func TestRecordingRetention(t *testing.T) {
	c := new(counter)
	r := NewRecorder(c, Config{StartTick: 7, Interval: 2, MaxBytes: 1})
	r.Mark("early")
	r.Record(nil)
	c.Tick(nil)
	view := r.Recording()
	first := view.Marshal()
	for i := 1; i < 7; i++ {
		if i == 4 {
			r.Mark("kept")
		}
		r.Record(nil)
		c.Tick(nil)
	}
	got := r.Recording()
	if got.Start() != 11 || got.End() != 14 || !slices.Equal(got.Markers(), []Marker{{11, "kept"}}) || !bytes.Equal(view.Marshal(), first) {
		t.Fatal("evicted wrong segment or changed old view")
	}
	if wire := got.Marshal(); len(wire) != got.wireSize {
		t.Fatalf("retained size %d != %d", len(wire), got.wireSize)
	}
}

func TestTape(t *testing.T) {
	var tape Tape
	tape.Open()
	if tape.Active() || tape.Index() != -1 || tape.Playing() || tape.Jump(1) {
		t.Fatal("opened empty tape")
	}
	marks := []TapeMark{{0, "ready"}, {2, "pair"}, {2, "★"}, {6, "done"}}
	tape.Load(7, marks)
	tape.Open()
	tape.Tick()
	if tape.Index() != 0 || !tape.Playing() {
		t.Fatal("lost half speed")
	}
	tape.Tick()
	if tape.Index() != 1 || !tape.Jump(1) || tape.Index() != 2 || tape.Playing() || !tape.Jump(1) || tape.Index() != 6 || tape.Jump(1) {
		t.Fatal("wrong next mark")
	}
	if !tape.Jump(-1) || tape.Index() != 2 {
		t.Fatal("wrong previous mark")
	}
	tape.Seek(math.MaxInt)
	tape.Toggle()
	if !tape.Playing() || tape.Index() != 0 {
		t.Fatal("resume from end must rewind")
	}
	tape.Speed = 2.5
	tape.Tick()
	tape.Tick()
	if tape.Index() != 5 {
		t.Fatal("lost fractional frame")
	}
	tape.Tick()
	if tape.Index() != 6 || tape.Playing() {
		t.Fatal("did not hold final frame")
	}
	tape.Close()
	if tape.Index() != -1 || tape.Count() != 7 || !slices.Equal(tape.Marks(), marks) {
		t.Fatal("close discarded marks")
	}
	tape.Clear()
	if tape.Speed != 2.5 || tape.Count() != 0 {
		t.Fatal("clear changed speed")
	}
}
