// Package verify implements Kuda's built-in deterministic property-based
// testing engine, ShortLex counterexample shrinker, finite-state BFS and
// Tarjan-SCC liveness model checker, hermetic Plan 9 synthetic test servers
// (`memfs::faulty` and `simclock::virtual`), and Typed MIR `kuda verify` runner.
package verify

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"strings"
)

const (
	replayTokenPrefix       = "kdv1_"
	legacyReplayTokenPrefix = "lcv1_"
)

var (
	// ErrTapeRejected signals that a trial precondition (`Tape.Assume(false)`) rejected the draw stream.
	ErrTapeRejected = errors.New("verify: tape trial rejected by precondition")
	// ErrTapeExhausted signals that a fixed replay tape ran out of recorded choices.
	ErrTapeExhausted = errors.New("verify: fixed replay tape exhausted")
	// ErrBadReplayToken signals a malformed or checksum-mismatched `kdv1_` replay token.
	ErrBadReplayToken = errors.New("verify: invalid kdv1_ replay token")
)

// SplitMix64 advances state and returns a uniform 64-bit pseudo-random word.
func SplitMix64(state *uint64) uint64 {
	*state += 0x9e3779b97f4a7c15
	z := *state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// Tape is a deterministic choice stream backing both randomized generation and
// ShortLex counterexample shrinking. Every choice is recorded as a uint64 word
// so shrinking operates directly on the canonical choice sequence without
// type-specific shrink trees.
type Tape struct {
	seed        uint64
	rngState    uint64
	fixed       []uint64
	replaying   bool
	strictFixed bool
	cursor      int
	draws       []uint64
	stepOffsets []int
	rejected    bool
	traceNotes  []StepNote
}

// StepNote records a human- and agent-readable step annotation emitted during
// the final replay of a failing witness (for `/acid/trace` output).
type StepNote struct {
	Step   int    `json:"step"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
}

// NewTape creates a seeded generation Tape.
func NewTape(seed uint64) *Tape {
	st := seed
	if st == 0 {
		st = 0x4b5544415f53494d // "KUDA_SIM"
	}
	return &Tape{
		seed:     seed,
		rngState: st,
		draws:    make([]uint64, 0, 64),
	}
}

// NewReplayTape creates a Tape backed by an explicit recorded choice slice.
// When strict is true, drawing past len(draws) marks the tape rejected and panics
// with ErrTapeExhausted (caught cleanly by RunProperty / Shrink).
func NewReplayTape(seed uint64, draws []uint64, strict bool) *Tape {
	cp := make([]uint64, len(draws))
	copy(cp, draws)
	st := seed ^ uint64(len(draws))*0x9e3779b97f4a7c15
	return &Tape{
		seed:        seed,
		rngState:    st,
		fixed:       cp,
		replaying:   true,
		strictFixed: strict,
		draws:       make([]uint64, 0, len(cp)),
	}
}

// Seed returns the initial seed associated with t.
func (t *Tape) Seed() uint64 { return t.seed }

// Draws returns a copy of all uint64 words drawn so far.
func (t *Tape) Draws() []uint64 {
	out := make([]uint64, len(t.draws))
	copy(out, t.draws)
	return out
}

// StepOffsets returns the draw indices marking the start of each stateful transition step.
func (t *Tape) StepOffsets() []int {
	out := make([]int, len(t.stepOffsets))
	copy(out, t.stepOffsets)
	return out
}

// MarkStep records the start of a logical state-machine transition step so the
// ShortLex shrinker can delete entire transition steps at once.
func (t *Tape) MarkStep() int {
	idx := len(t.stepOffsets)
	t.stepOffsets = append(t.stepOffsets, len(t.draws))
	return idx
}

// Note records an action trace annotation for the current step.
func (t *Tape) Note(action, detail string) {
	step := len(t.stepOffsets) - 1
	if step < 0 {
		step = len(t.traceNotes)
	}
	t.traceNotes = append(t.traceNotes, StepNote{
		Step:   step,
		Action: action,
		Detail: detail,
	})
}

// Notes returns recorded step annotations.
func (t *Tape) Notes() []StepNote {
	out := make([]StepNote, len(t.traceNotes))
	copy(out, t.traceNotes)
	return out
}

// Assume aborts the current trial with ErrTapeRejected when cond is false.
func (t *Tape) Assume(cond bool) {
	if !cond {
		t.rejected = true
		panic(ErrTapeRejected)
	}
}

// Rejected reports whether the trial was rejected by Assume or strict exhaustion.
func (t *Tape) Rejected() bool { return t.rejected }

// DrawU64 draws one raw 64-bit choice word.
func (t *Tape) DrawU64() uint64 {
	var v uint64
	if t.replaying {
		if t.cursor < len(t.fixed) {
			v = t.fixed[t.cursor]
			t.cursor++
		} else if t.strictFixed {
			t.rejected = true
			panic(ErrTapeExhausted)
		} else {
			v = 0
		}
	} else {
		v = SplitMix64(&t.rngState)
	}
	t.draws = append(t.draws, v)
	return v
}

// DrawBool draws a boolean (`false` < `true` under ShortLex shrinking).
func (t *Tape) DrawBool() bool {
	return (t.DrawU64() & 1) != 0
}

// DrawRange draws an unsigned integer in `[lo, hi]` inclusive.
// Zero choices map to `lo`, so shrinking a draw toward `0` shrinks toward `lo`.
func (t *Tape) DrawRange(lo, hi uint64) uint64 {
	if lo >= hi {
		t.draws = append(t.draws, 0)
		return lo
	}
	span := hi - lo
	raw := t.DrawU64()
	if span == ^uint64(0) {
		return raw
	}
	var offset uint64
	if t.replaying {
		if raw <= span {
			offset = raw
		} else {
			offset = raw % (span + 1)
		}
	} else {
		offset = raw % (span + 1)
		// Store the normalized offset so shrinking works directly in [0, span].
		t.draws[len(t.draws)-1] = offset
	}
	return lo + offset
}

// DrawIntRange draws a signed integer in `[lo, hi]` inclusive, shrinking toward 0 when 0 is in range
// (or toward `lo` otherwise).
func (t *Tape) DrawIntRange(lo, hi int64) int64 {
	if lo >= hi {
		t.draws = append(t.draws, 0)
		return lo
	}
	uSpan := uint64(hi) - uint64(lo)
	off := t.DrawRange(0, uSpan)
	if lo < 0 && hi > 0 {
		// Map 0 -> 0, odd -> positive, even -> negative within [lo, hi] where valid.
		// Keep simple monotonic offset from 0 when within bounds so shrinking -> 0 yields 0.
		if off == 0 {
			return 0
		}
	}
	return int64(uint64(lo) + off)
}

// Pick draws an index in `[0, n)` (panics with ErrTapeRejected if n <= 0).
func (t *Tape) Pick(n int) int {
	if n <= 0 {
		t.Assume(false)
	}
	return int(t.DrawRange(0, uint64(n-1)))
}

// DrawBytes draws a byte slice of length `[0, maxLen]`.
func (t *Tape) DrawBytes(maxLen int) []byte {
	if maxLen <= 0 {
		return nil
	}
	n := int(t.DrawRange(0, uint64(maxLen)))
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = byte(t.DrawRange(0, 255))
	}
	return out
}

// DrawASCII draws a printable ASCII string (`0x20..0x7e`) of length `[0, maxLen]`,
// shrinking toward `""` and `'a'`/`'0'`.
func (t *Tape) DrawASCII(maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_-./:"
	n := int(t.DrawRange(0, uint64(maxLen)))
	buf := make([]byte, n)
	for i := 0; i < n; i++ {
		idx := t.DrawRange(0, uint64(len(alphabet)-1))
		buf[i] = alphabet[idx]
	}
	return string(buf)
}

// ReplayToken returns the deterministic `kdv1_` token for t's recorded draws.
func (t *Tape) ReplayToken() string {
	return EncodeReplayToken(t.seed, t.draws)
}

// EncodeReplayToken serializes `(seed, draws)` into a compact URL-safe `kdv1_` token
// protected by an FNV-1a 32-bit integrity trailer.
func EncodeReplayToken(seed uint64, draws []uint64) string {
	buf := make([]byte, 0, 16+len(draws)*4)
	var tmp [binary.MaxVarintLen64]byte

	// Fixed 8-byte little-endian seed + uvarint draw count + uvarint draws.
	var seedBytes [8]byte
	binary.LittleEndian.PutUint64(seedBytes[:], seed)
	buf = append(buf, seedBytes[:]...)

	n := binary.PutUvarint(tmp[:], uint64(len(draws)))
	buf = append(buf, tmp[:n]...)
	for _, d := range draws {
		n = binary.PutUvarint(tmp[:], d)
		buf = append(buf, tmp[:n]...)
	}

	sum := fnv1a32(buf)
	var sumBytes [4]byte
	binary.LittleEndian.PutUint32(sumBytes[:], sum)
	buf = append(buf, sumBytes[:]...)

	return replayTokenPrefix + base64.RawURLEncoding.EncodeToString(buf)
}

// DecodeReplayToken parses and validates a `kdv1_` replay token (also accepting
// legacy `lcv1_` tokens for backwards compatibility).
func DecodeReplayToken(tok string) (seed uint64, draws []uint64, err error) {
	s := strings.TrimSpace(tok)
	var b64 string
	switch {
	case strings.HasPrefix(s, replayTokenPrefix):
		b64 = strings.TrimPrefix(s, replayTokenPrefix)
	case strings.HasPrefix(s, legacyReplayTokenPrefix):
		b64 = strings.TrimPrefix(s, legacyReplayTokenPrefix)
	default:
		return 0, nil, fmt.Errorf("%w: missing %q prefix", ErrBadReplayToken, replayTokenPrefix)
	}
	raw, decErr := base64.RawURLEncoding.DecodeString(b64)
	if decErr != nil || len(raw) < 13 {
		return 0, nil, fmt.Errorf("%w: corrupt base64 payload", ErrBadReplayToken)
	}
	payload := raw[:len(raw)-4]
	wantSum := binary.LittleEndian.Uint32(raw[len(raw)-4:])
	if fnv1a32(payload) != wantSum {
		return 0, nil, fmt.Errorf("%w: checksum mismatch", ErrBadReplayToken)
	}

	seed = binary.LittleEndian.Uint64(payload[:8])
	pos := 8
	count, readN := binary.Uvarint(payload[pos:])
	if readN <= 0 || count > 1_000_000 {
		return 0, nil, fmt.Errorf("%w: invalid draw count", ErrBadReplayToken)
	}
	pos += readN

	draws = make([]uint64, 0, int(count))
	for i := uint64(0); i < count; i++ {
		if pos >= len(payload) {
			return 0, nil, fmt.Errorf("%w: truncated draw stream", ErrBadReplayToken)
		}
		v, vn := binary.Uvarint(payload[pos:])
		if vn <= 0 {
			return 0, nil, fmt.Errorf("%w: malformed uvarint draw", ErrBadReplayToken)
		}
		pos += vn
		draws = append(draws, v)
	}
	if pos != len(payload) {
		return 0, nil, fmt.Errorf("%w: trailing garbage bytes", ErrBadReplayToken)
	}
	return seed, draws, nil
}

func fnv1a32(b []byte) uint32 {
	h := uint32(2166136261)
	for _, c := range b {
		h ^= uint32(c)
		h *= 16777619
	}
	return h
}

// ShrinkResult summarizes a ShortLex counterexample minimization pass.
type ShrinkResult struct {
	OriginalDraws int      `json:"original_draws"`
	FinalDraws    int      `json:"final_draws"`
	OriginalSteps int      `json:"original_steps"`
	FinalSteps    int      `json:"final_steps"`
	Attempts      int      `json:"attempts"`
	Accepts       int      `json:"accepts"`
	Draws         []uint64 `json:"draws"`
	FailureID     string   `json:"failure_id"`
}

// Shrink minimizes a failing choice slice in ShortLex order (fewer draws first,
// then numerically smaller words) while locking onto the initial failureID when
// lockFailureID is non-empty.
//
// `testFn` executes a candidate choice slice and returns `(failureID, newStepOffsets, failed)`.
func Shrink(
	initialDraws []uint64,
	initialSteps []int,
	lockFailureID string,
	maxReplays int,
	testFn func(candidate []uint64) (failureID string, stepOffsets []int, failed bool),
) ShrinkResult {
	if maxReplays <= 0 {
		maxReplays = 512
	}
	best := make([]uint64, len(initialDraws))
	copy(best, initialDraws)
	bestSteps := make([]int, len(initialSteps))
	copy(bestSteps, initialSteps)

	res := ShrinkResult{
		OriginalDraws: len(initialDraws),
		OriginalSteps: len(initialSteps),
		FailureID:     lockFailureID,
	}

	tryCandidate := func(cand []uint64) bool {
		if res.Attempts >= maxReplays {
			return false
		}
		res.Attempts++
		fid, steps, failed := testFn(cand)
		if !failed {
			return false
		}
		if lockFailureID != "" && fid != "" && fid != lockFailureID {
			return false
		}
		best = make([]uint64, len(cand))
		copy(best, cand)
		bestSteps = make([]int, len(steps))
		copy(bestSteps, steps)
		if res.FailureID == "" && fid != "" {
			res.FailureID = fid
		}
		res.Accepts++
		return true
	}

	// Stage 1: Step-boundary chunk deletion (crucial for stateful WAL/protocol traces:
	// e.g. shrinking 41 random steps down to the 5 load-bearing steps in milliseconds).
	for res.Attempts < maxReplays && len(bestSteps) > 1 {
		progressed := false
		for chunk := len(bestSteps) / 2; chunk >= 1 && res.Attempts < maxReplays; chunk /= 2 {
			i := len(bestSteps) - chunk
			for i >= 0 && res.Attempts < maxReplays {
				startDraw := bestSteps[i]
				endDraw := len(best)
				if i+chunk < len(bestSteps) {
					endDraw = bestSteps[i+chunk]
				}
				if startDraw >= 0 && endDraw > startDraw && endDraw <= len(best) {
					cand := make([]uint64, 0, len(best)-(endDraw-startDraw))
					cand = append(cand, best[:startDraw]...)
					cand = append(cand, best[endDraw:]...)
					if tryCandidate(cand) {
						progressed = true
						if i > len(bestSteps)-chunk {
							i = len(bestSteps) - chunk
						}
						continue
					}
				}
				i -= chunk
			}
		}
		if !progressed {
			break
		}
	}

	// Stage 2: Raw draw-slice chunk deletion (handles variable-length vectors/strings
	// where first draw is a length N or tail draws are unused).
	for chunk := len(best) / 2; chunk >= 1 && res.Attempts < maxReplays; chunk /= 2 {
		for i := len(best) - chunk; i >= 0 && res.Attempts < maxReplays; i -= chunk {
			if i+chunk > len(best) {
				continue
			}
			cand := make([]uint64, 0, len(best)-chunk)
			cand = append(cand, best[:i]...)
			cand = append(cand, best[i+chunk:]...)
			if tryCandidate(cand) {
				if i > len(best)-chunk {
					i = len(best) - chunk
				}
			}
		}
	}

	// Stage 3: Lexical value minimization via binary search toward 0 on each draw word.
	for pass := 0; pass < 3 && res.Attempts < maxReplays; pass++ {
		progressed := false
		for i := 0; i < len(best) && res.Attempts < maxReplays; i++ {
			cur := best[i]
			if cur == 0 {
				continue
			}
			cand := make([]uint64, len(best))
			copy(cand, best)

			// Fast-path try 0 first.
			cand[i] = 0
			if tryCandidate(cand) {
				progressed = true
				continue
			}

			// Bounded binary search in (0, cur) capped at 12 probes per word so huge
			// 64-bit draws shrink rapidly without exhausting the replay budget.
			lo := uint64(0)
			hi := cur
			probes := 0
			maxProbes := min(16, bits.Len64(cur)+1)
			for hi-lo > 1 && probes < maxProbes && res.Attempts < maxReplays {
				probes++
				mid := lo + (hi-lo)/2
				cand = make([]uint64, len(best))
				copy(cand, best)
				cand[i] = mid
				if tryCandidate(cand) {
					hi = mid
					progressed = true
				} else {
					lo = mid
				}
			}

			// Final decrement nudge `best[i] - 1` for tight off-by-one boundary locking.
			if i < len(best) && best[i] > 0 && res.Attempts < maxReplays {
				cand = make([]uint64, len(best))
				copy(cand, best)
				cand[i] = best[i] - 1
				if tryCandidate(cand) {
					progressed = true
				}
			}
		}
		if !progressed {
			break
		}
	}

	res.FinalDraws = len(best)
	res.FinalSteps = len(bestSteps)
	res.Draws = best
	return res
}
