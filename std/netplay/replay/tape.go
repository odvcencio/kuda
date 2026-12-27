// Adapted from GoSX game/replay. See NOTICE.
package replay

import "math"

// DefaultTapeSpeed plays one frame for every two fixed steps.
const DefaultTapeSpeed = 0.5

// TapeMark labels a frame relative to the start of a tape.
type TapeMark struct {
	Index int    `json:"index"`
	Label string `json:"label"`
}

// Tape is a fixed-step playback cursor. It owns no simulation or frames.
// The zero value is empty and closed.
type Tape struct {
	Speed         float64 // frames per fixed step, defaults to DefaultTapeSpeed
	count         int
	marks         []TapeMark
	cursor        float64
	open, playing bool
}

// Load closes the tape and sets its length. It borrows marks in frame order
// until the next Load or Clear. Do not mutate them during this time.
func (t *Tape) Load(count int, marks []TapeMark) {
	*t = Tape{Speed: t.Speed, count: max(count, 0), marks: marks}
}

// Clear releases all frames and marks, preserving the speed.
func (t *Tape) Clear() { t.Load(0, nil) }

// Count is the number of available frames.
func (t *Tape) Count() int { return t.count }

// Marks returns the read-only slice supplied to Load.
func (t *Tape) Marks() []TapeMark { return t.marks }

// Active reports whether the tape is open.
func (t *Tape) Active() bool { return t.open }

// Playing reports whether Tick can advance the tape.
func (t *Tape) Playing() bool { return t.open && t.playing }

// Index is the displayed frame, or -1 when closed.
func (t *Tape) Index() int {
	if !t.open {
		return -1
	}
	if t.cursor >= float64(t.count-1) {
		return t.count - 1
	}
	return int(t.cursor)
}

// Open starts playback at the first frame of a nonempty tape.
func (t *Tape) Open() {
	if t.count > 0 {
		t.open, t.playing, t.cursor = true, true, 0
	}
}

// Close hides the recording.
func (t *Tape) Close() { t.open, t.playing = false, false }

// Seek clamps to the loaded frames and holds the cursor there.
func (t *Tape) Seek(index int) {
	if t.open {
		t.cursor = float64(max(0, min(t.count-1, index)))
		t.playing = false
	}
}

// Toggle switches between pause and play. Resuming at the end rewinds.
func (t *Tape) Toggle() {
	if !t.open {
		return
	}
	if !t.playing && t.Index() == t.count-1 {
		t.cursor = 0
	}
	t.playing = !t.playing
}

// Tick advances by Speed and holds on reaching the last frame.
func (t *Tape) Tick() {
	if !t.Playing() {
		return
	}
	step := t.Speed
	if step <= 0 || math.IsNaN(step) || math.IsInf(step, 0) {
		step = DefaultTapeSpeed
	}
	t.cursor = min(float64(t.count-1), t.cursor+step)
	if t.cursor >= float64(t.count-1) {
		t.playing = false
	}
}

// Jump holds on the next distinct marked frame for a positive direction
// and the preceding one otherwise. It reports whether it found a mark.
func (t *Tape) Jump(direction int) bool {
	if !t.open {
		return false
	}
	at := t.Index()
	if direction > 0 {
		for _, m := range t.marks {
			if m.Index > at {
				t.Seek(m.Index)
				return true
			}
		}
	} else {
		for i := len(t.marks) - 1; i >= 0; i-- {
			if t.marks[i].Index < at {
				t.Seek(t.marks[i].Index)
				return true
			}
		}
	}
	return false
}
