package replay

import (
	"errors"
	"fmt"
	"sort"
)

// ErrOutOfRange reports a seek outside a recording's visible ticks.
var ErrOutOfRange = errors.New("replay: tick outside the recording")

// Player drives a separate simulation. One player owns its simulation and
// scratch buffers. A recording can be shared by many players.
type Player struct {
	sim         Simulation
	rec         *Recording
	tick, seeks uint64
	segment     int
	err         error
	buf         []byte
	inputs      map[string]Input
	keys        []string
}

// NewPlayer restores the first visible state into sim.
func NewPlayer(sim Simulation, rec *Recording) (*Player, error) {
	if sim == nil || rec == nil || len(rec.segments) == 0 {
		return nil, errors.New("replay: missing simulation or recording")
	}
	p := &Player{sim: sim, rec: rec, segment: -1, inputs: make(map[string]Input)}
	if err := p.Seek(rec.start); err != nil {
		return nil, err
	}
	return p, nil
}

// Recording returns the immutable source of this player.
func (p *Player) Recording() *Recording { return p.rec }

// Tick is the absolute tick currently shown.
func (p *Player) Tick() uint64 { return p.tick }

// Start and End bound the visible range.
func (p *Player) Start() uint64 { return p.rec.start }

// End is the last state the player can show.
func (p *Player) End() uint64 { return p.rec.end }

// Seeks counts successful seeks, including the initial restore.
func (p *Player) Seeks() uint64 { return p.seeks }

// Err reports the first restore or playback failure.
func (p *Player) Err() error { return p.err }

// Seek restores the nearest snapshot at or before tick, then replays the
// gap. Within the current snapshot interval a forward seek only steps.
func (p *Player) Seek(tick uint64) error {
	if tick < p.Start() || tick > p.End() {
		return ErrOutOfRange
	}
	segs := p.rec.segments
	i := sort.Search(len(segs), func(i int) bool { return segs[i].start > tick }) - 1
	s := &segs[i]
	if p.segment < 0 || tick < p.tick || p.tick < s.start {
		// Give even a destructive decoder its own bytes.
		p.buf = append(p.buf[:0], s.snapshot...)
		if checked, ok := p.sim.(CheckedRestorer); ok {
			if err := checked.RestoreSnapshot(p.buf); err != nil {
				if p.err == nil {
					p.err = err
				}
				return fmt.Errorf("replay: restore tick %d: %w", s.start, err)
			}
		} else {
			p.sim.Restore(p.buf)
		}
		p.tick = s.start
	}
	p.segment = i
	if n := int(tick - p.tick); p.StepForward(n) != n {
		return p.err
	}
	p.seeks++
	return nil
}

// StepForward runs up to n recorded inputs without restoring any later
// snapshots. This also lets a verifier detect simulation drift across a
// snapshot boundary. It returns the number of completed steps.
func (p *Player) StepForward(n int) int {
	ran := 0
	for ran < n && p.tick < p.rec.end {
		s := &p.rec.segments[p.segment]
		i := int(p.tick - s.start)
		if i == len(s.offsets) {
			p.segment++
			s = &p.rec.segments[p.segment]
			i = 0
		}
		end := len(s.stream)
		if i+1 < len(s.offsets) {
			end = int(s.offsets[i+1])
		}
		p.buf = append(p.buf[:0], s.stream[s.offsets[i]:end]...)
		clear(p.inputs)
		row := decoder{b: p.buf}
		if !row.tick(p) || len(row.b) != 0 {
			if p.err == nil {
				p.err = ErrFormat
			}
			break
		}
		p.sim.Tick(p.inputs)
		p.tick++
		ran++
	}
	return ran
}

// Cache one name per sorted lane, never every ID ever seen in a clip.
func (p *Player) input(i int, key, data []byte) {
	if i == len(p.keys) {
		p.keys = append(p.keys, string(key))
	} else if p.keys[i] != string(key) {
		p.keys[i] = string(key)
	}
	p.inputs[p.keys[i]] = Input{Data: data}
}
