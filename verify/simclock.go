package verify

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// VirtualClock implements Kuda's synthetic Plan 9 `/clock` capability server
// (`simclock::virtual`) for deterministic virtual-time model checking and tests.
// Zero OS `clock_gettime` or `nanosleep` syscalls are invoked.
type VirtualClock struct {
	monoNs  int64
	wallNs  int64
	frozen  bool
	timers  []virtualTimer
	nextTID uint64
}

type virtualTimer struct {
	id         uint64
	deadlineNs int64
	fired      bool
}

// NewVirtualClock creates a deterministic virtual clock starting at startMonoNs.
func NewVirtualClock(startMonoNs int64) *VirtualClock {
	if startMonoNs < 0 {
		startMonoNs = 0
	}
	// Default synthetic wall epoch: 2026-01-01T00:00:00Z + startMonoNs.
	const baseWallEpochNs = int64(1767225600) * 1_000_000_000
	return &VirtualClock{
		monoNs:  startMonoNs,
		wallNs:  baseWallEpochNs + startMonoNs,
		nextTID: 1,
	}
}

// Clone returns an independent deep copy of c for BFS state snapshots.
func (c *VirtualClock) Clone() *VirtualClock {
	cp := &VirtualClock{
		monoNs:  c.monoNs,
		wallNs:  c.wallNs,
		frozen:  c.frozen,
		nextTID: c.nextTID,
	}
	if len(c.timers) > 0 {
		cp.timers = make([]virtualTimer, len(c.timers))
		copy(cp.timers, c.timers)
	}
	return cp
}

// MonoNs returns current virtual monotonic nanoseconds (`/clock/mono`).
func (c *VirtualClock) MonoNs() int64 { return c.monoNs }

// WallNs returns current virtual wall-clock nanoseconds (`/clock/now`).
func (c *VirtualClock) WallNs() int64 { return c.wallNs }

// Frozen reports whether virtual time progression is frozen via `/clock/ctl`.
func (c *VirtualClock) Frozen() bool { return c.frozen }

// SetFrozen toggles `/clock/ctl` freeze state.
func (c *VirtualClock) SetFrozen(frozen bool) { c.frozen = frozen }

// Advance moves virtual time forward by deltaNs (if >= 0 and not frozen) and
// returns the IDs of any registered timers whose deadlines expired.
func (c *VirtualClock) Advance(deltaNs int64) []uint64 {
	if deltaNs <= 0 || c.frozen {
		return nil
	}
	c.monoNs += deltaNs
	c.wallNs += deltaNs
	return c.collectExpired()
}

// SetMono sets the monotonic clock directly (advancing wall clock by the delta).
func (c *VirtualClock) SetMono(ns int64) []uint64 {
	if ns < 0 {
		ns = 0
	}
	delta := ns - c.monoNs
	c.monoNs = ns
	c.wallNs += delta
	return c.collectExpired()
}

// RegisterAfter registers a virtual deadline timer firing at `MonoNs() + delayNs`.
func (c *VirtualClock) RegisterAfter(delayNs int64) uint64 {
	if delayNs < 0 {
		delayNs = 0
	}
	id := c.nextTID
	c.nextTID++
	fired := delayNs == 0
	c.timers = append(c.timers, virtualTimer{
		id:         id,
		deadlineNs: c.monoNs + delayNs,
		fired:      fired,
	})
	return id
}

// IsFired reports whether timer id has reached its virtual deadline.
func (c *VirtualClock) IsFired(id uint64) bool {
	for _, tm := range c.timers {
		if tm.id == id {
			return tm.fired || c.monoNs >= tm.deadlineNs
		}
	}
	return false
}

func (c *VirtualClock) collectExpired() []uint64 {
	var fired []uint64
	for i := range c.timers {
		if !c.timers[i].fired && c.monoNs >= c.timers[i].deadlineNs {
			c.timers[i].fired = true
			fired = append(fired, c.timers[i].id)
		}
	}
	return fired
}

// ReadSyntheticFile serves Plan 9 synthetic reads under `/clock` (`mono`, `now`, `ctl`).
func (c *VirtualClock) ReadSyntheticFile(subpath string) ([]byte, Errno) {
	clean := strings.Trim(subpath, "/")
	switch clean {
	case "", "mono":
		return []byte(strconv.FormatInt(c.monoNs, 10) + "\n"), ErrnoOK
	case "now", "wall":
		return []byte(strconv.FormatInt(c.wallNs, 10) + "\n"), ErrnoOK
	case "ctl":
		state := "running"
		if c.frozen {
			state = "frozen"
		}
		return []byte(fmt.Sprintf("state=%s mono_ns=%d wall_ns=%d\n", state, c.monoNs, c.wallNs)), ErrnoOK
	default:
		return nil, ErrnoNotFound
	}
}

// WriteControl processes Plan 9 `/clock/ctl` textual control messages:
//   - "advance 10ms" / "advance 5000000"
//   - "set 1s" / "set 1000000000"
//   - "freeze" / "unfreeze"
func (c *VirtualClock) WriteControl(cmd string) Errno {
	fields := strings.Fields(strings.TrimSpace(cmd))
	if len(fields) == 0 {
		return ErrnoOK
	}
	switch strings.ToLower(fields[0]) {
	case "freeze":
		c.frozen = true
		return ErrnoOK
	case "unfreeze", "resume":
		c.frozen = false
		return ErrnoOK
	case "advance":
		if len(fields) != 2 {
			return ErrnoInvalid
		}
		ns, ok := parseClockDurationNs(fields[1])
		if !ok || ns < 0 {
			return ErrnoInvalid
		}
		wasFrozen := c.frozen
		c.frozen = false
		c.Advance(ns)
		c.frozen = wasFrozen
		return ErrnoOK
	case "set":
		if len(fields) != 2 {
			return ErrnoInvalid
		}
		ns, ok := parseClockDurationNs(fields[1])
		if !ok || ns < 0 {
			return ErrnoInvalid
		}
		c.SetMono(ns)
		return ErrnoOK
	default:
		return ErrnoInvalid
	}
}

func parseClockDurationNs(tok string) (int64, bool) {
	if v, ty, ok := ir.ParseUnitLiteral(tok); ok && ty.Kind == ir.TypeDuration {
		return v, true
	}
	v, err := strconv.ParseInt(tok, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// FormatDuration renders nanoseconds as a compact human-readable string (`1.600s`, `42ms`, `500ns`).
func FormatDuration(ns int64) string {
	if ns%1_000_000_000 == 0 {
		return fmt.Sprintf("%ds", ns/1_000_000_000)
	}
	if ns >= 1_000_000_000 {
		return fmt.Sprintf("%.3fs", float64(ns)/1e9)
	}
	if ns >= 1_000_000 && ns%1_000_000 == 0 {
		return fmt.Sprintf("%dms", ns/1_000_000)
	}
	if ns >= 1_000_000 {
		return fmt.Sprintf("%.3fms", float64(ns)/1e6)
	}
	if ns >= 1_000 && ns%1_000 == 0 {
		return fmt.Sprintf("%dus", ns/1_000)
	}
	return fmt.Sprintf("%dns", ns)
}
