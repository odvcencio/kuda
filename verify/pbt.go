package verify

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// VerdictKind classifies the outcome of a verification run.
// Following M31 & `pkg/verify` soundness laws, bounded or randomized passes
// report `Bounded` or `Sampled` — never `Proved`.
type VerdictKind string

const (
	VerdictProved   VerdictKind = "proved"   // Exhaustive state space explored with 0 violations
	VerdictBounded  VerdictKind = "bounded"  // Stopped at MaxStates or MaxDepth with 0 violations
	VerdictSampled  VerdictKind = "sampled"  // Randomized/replay trials passed with 0 violations
	VerdictViolated VerdictKind = "violated" // Counterexample found (and shrunk)
	VerdictUnknown  VerdictKind = "unknown"  // Zero accepted trials or invalid spec
)

// OK reports whether the verdict found no violations (`Proved` or `Sampled` or `Bounded`).
func (v VerdictKind) OK() bool {
	return v == VerdictProved || v == VerdictSampled || v == VerdictBounded
}

// FailureWitness captures a reproducible counterexample, shrunk step annotations,
// and optional `/acid/trace` namespace forensic dump.
type FailureWitness struct {
	FailureID     string       `json:"failure_id"`
	Message       string       `json:"message"`
	Seed          uint64       `json:"seed"`
	TrialIndex    int          `json:"trial_index"`
	ReplayToken   string       `json:"replay_token,omitempty"`
	Draws         []uint64     `json:"draws,omitempty"`
	Shrink        ShrinkResult `json:"shrink"`
	Steps         []StepNote   `json:"steps,omitempty"`
	AcidNamespace string       `json:"acid_namespace,omitempty"`
}

// ProofReport summarizes one `RunProperty`, `VerifyDifferential`, `ExploreModel`,
// `CheckLiveness`, or `RunStatefulCampaign` run.
type ProofReport struct {
	Name          string          `json:"name"`
	Verdict       VerdictKind     `json:"verdict"`
	Duration      time.Duration   `json:"duration_ns"`
	Accepted      int             `json:"accepted_trials,omitempty"`
	Rejected      int             `json:"rejected_trials,omitempty"`
	StatesVisited int             `json:"states_visited,omitempty"`
	EdgesExplored int             `json:"edges_explored,omitempty"`
	MaxDepthHit   int             `json:"max_depth_hit,omitempty"`
	FoldedStates  int             `json:"folded_states,omitempty"`
	SCCCount      int             `json:"scc_count,omitempty"`
	StopReason    string          `json:"stop_reason,omitempty"`
	Witness       *FailureWitness `json:"witness,omitempty"`
}

// Format renders a concise, actionable human- and agent-readable verdict report.
func (r ProofReport) Format() string {
	var sb strings.Builder
	durMs := float64(r.Duration.Microseconds()) / 1000.0
	if r.Verdict == VerdictViolated && r.Witness != nil {
		w := r.Witness
		fmt.Fprintf(&sb, "FAIL %s (%.2fms) [%s]\n", r.Name, durMs, r.Verdict)
		fmt.Fprintf(&sb, "  Failure: %s (%s)\n", w.Message, w.FailureID)
		if w.ReplayToken != "" {
			fmt.Fprintf(&sb, "  Reproduce: kuda verify --seed=0x%016x --replay=%s\n", w.Seed, w.ReplayToken)
		}
		if w.Shrink.OriginalSteps > 0 {
			fmt.Fprintf(&sb, "  Shrunk counterexample (%d steps -> %d steps, %d -> %d draws in %d probes):\n",
				w.Shrink.OriginalSteps, w.Shrink.FinalSteps, w.Shrink.OriginalDraws, w.Shrink.FinalDraws, w.Shrink.Attempts)
		} else if w.Shrink.OriginalDraws > 0 {
			fmt.Fprintf(&sb, "  Shrunk counterexample (%d -> %d draws in %d probes): draws=%v\n",
				w.Shrink.OriginalDraws, w.Shrink.FinalDraws, w.Shrink.Attempts, w.Draws)
		}
		for i, st := range w.Steps {
			if st.Detail != "" {
				fmt.Fprintf(&sb, "    step %d: %s -> %s\n", i, st.Action, st.Detail)
			} else {
				fmt.Fprintf(&sb, "    step %d: %s\n", i, st.Action)
			}
		}
		if w.AcidNamespace != "" {
			sb.WriteString("  /acid/trace/latest namespace snapshot:\n")
			for _, line := range strings.Split(strings.TrimRight(w.AcidNamespace, "\n"), "\n") {
				fmt.Fprintf(&sb, "    %s\n", line)
			}
		}
		return sb.String()
	}

	switch r.Verdict {
	case VerdictProved:
		fmt.Fprintf(&sb, "PASS %s [proved: %d states, %d edges, depth=%d, %.2fms]\n",
			r.Name, r.StatesVisited, r.EdgesExplored, r.MaxDepthHit, durMs)
	case VerdictBounded:
		fmt.Fprintf(&sb, "PASS %s [bounded (%s): %d states, %d edges, depth=%d, %.2fms]\n",
			r.Name, r.StopReason, r.StatesVisited, r.EdgesExplored, r.MaxDepthHit, durMs)
	case VerdictSampled:
		fmt.Fprintf(&sb, "PASS %s [sampled: %d trials accepted, %d rejected, %.2fms]\n",
			r.Name, r.Accepted, r.Rejected, durMs)
	default:
		fmt.Fprintf(&sb, "UNKNOWN %s [%s, %.2fms]\n", r.Name, r.StopReason, durMs)
	}
	return sb.String()
}

// PropertyOptions configures `RunProperty` and `VerifyDifferential`.
type PropertyOptions struct {
	Name             string
	Seed             uint64
	Trials           int
	MaxShrinkReplays int
	ReplayToken      string
	RegressTokens    []string
	LockFailureID    bool
}

// TaggedError attaches a stable FailureID to a verification error so shrinking
// stays locked onto the exact bug class even as generated payloads change.
type TaggedError struct {
	ID  string
	Msg string
}

func (e *TaggedError) Error() string { return e.Msg }

// FailTagged constructs a failure error tagged with a stable failure ID.
func FailTagged(id, format string, args ...any) error {
	return &TaggedError{
		ID:  id,
		Msg: fmt.Sprintf(format, args...),
	}
}

func classifyFailure(err error) (id, msg string) {
	if err == nil {
		return "", ""
	}
	var te *TaggedError
	if errors.As(err, &te) {
		if te.ID != "" {
			return te.ID, te.Msg
		}
		return "invariant_violated", te.Msg
	}
	return "invariant_violated", err.Error()
}

// executeTapeTrial safely runs fn(t), catching ErrTapeRejected / ErrTapeExhausted
// and converting unexpected panics into tagged failure errors.
func executeTapeTrial(t *Tape, fn func(t *Tape) (acidSnap string, err error)) (rejected bool, acidSnap string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r == ErrTapeRejected || r == ErrTapeExhausted {
				rejected = true
				err = nil
				return
			}
			if e, ok := r.(error); ok && (errors.Is(e, ErrTapeRejected) || errors.Is(e, ErrTapeExhausted)) {
				rejected = true
				err = nil
				return
			}
			err = FailTagged("panic", "panic during verify trial: %v", r)
		}
	}()
	acidSnap, err = fn(t)
	if t.Rejected() {
		return true, "", nil
	}
	return false, acidSnap, err
}

// RunProperty executes a Tape-backed property test over regression tokens, an
// optional explicit replay token, or `Trials` deterministic SplitMix64 seeds,
// shrinking the first failing trial to a ShortLex-minimal witness.
func RunProperty(opts PropertyOptions, prop func(t *Tape) error) ProofReport {
	return runPropertyWithAcid(opts, func(t *Tape) (string, error) {
		return "", prop(t)
	})
}

func runPropertyWithAcid(opts PropertyOptions, prop func(t *Tape) (string, error)) ProofReport {
	start := time.Now()
	name := opts.Name
	if name == "" {
		name = "property"
	}
	trials := opts.Trials
	if trials <= 0 {
		trials = 100
	}
	shrinkBudget := opts.MaxShrinkReplays
	if shrinkBudget <= 0 {
		shrinkBudget = 512
	}

	buildViolation := func(seed uint64, trialIdx int, initialTape *Tape, initErr error, initAcid string) ProofReport {
		fid, msg := classifyFailure(initErr)
		lockID := ""
		if opts.LockFailureID {
			lockID = fid
		}
		initDraws := initialTape.Draws()
		initSteps := initialTape.StepOffsets()

		sr := Shrink(initDraws, initSteps, lockID, shrinkBudget, func(cand []uint64) (string, []int, bool) {
			rt := NewReplayTape(seed, cand, false)
			rej, _, cerr := executeTapeTrial(rt, prop)
			if rej || cerr == nil {
				return "", nil, false
			}
			cfid, _ := classifyFailure(cerr)
			return cfid, rt.StepOffsets(), true
		})

		// Run one clean replay on the shrunk draw stream to collect exact StepNotes & /acid snapshot.
		finalTape := NewReplayTape(seed, sr.Draws, false)
		_, finalAcid, finalErr := executeTapeTrial(finalTape, prop)
		finalFID, finalMsg := fid, msg
		if finalErr != nil {
			finalFID, finalMsg = classifyFailure(finalErr)
		}
		if finalAcid == "" {
			finalAcid = initAcid
		}

		tok := EncodeReplayToken(seed, sr.Draws)
		return ProofReport{
			Name:     name,
			Verdict:  VerdictViolated,
			Duration: time.Since(start),
			Witness: &FailureWitness{
				FailureID:     finalFID,
				Message:       finalMsg,
				Seed:          seed,
				TrialIndex:    trialIdx,
				ReplayToken:   tok,
				Draws:         sr.Draws,
				Shrink:        sr,
				Steps:         finalTape.Notes(),
				AcidNamespace: finalAcid,
			},
		}
	}

	// 1. Explicit ReplayToken mode (`kuda verify --replay=lcv1_...`).
	if opts.ReplayToken != "" {
		seed, draws, err := DecodeReplayToken(opts.ReplayToken)
		if err != nil {
			return ProofReport{
				Name:       name,
				Verdict:    VerdictUnknown,
				Duration:   time.Since(start),
				StopReason: err.Error(),
			}
		}
		rt := NewReplayTape(seed, draws, false)
		rej, acidSnap, terr := executeTapeTrial(rt, prop)
		if rej {
			return ProofReport{
				Name:       name,
				Verdict:    VerdictUnknown,
				Duration:   time.Since(start),
				Rejected:   1,
				StopReason: "replay token rejected by precondition",
			}
		}
		if terr != nil {
			return buildViolation(seed, 0, rt, terr, acidSnap)
		}
		return ProofReport{
			Name:     name,
			Verdict:  VerdictSampled,
			Duration: time.Since(start),
			Accepted: 1,
		}
	}

	accepted := 0
	rejected := 0

	// 2. Regression tokens first.
	for i, regTok := range opts.RegressTokens {
		seed, draws, err := DecodeReplayToken(regTok)
		if err != nil {
			return ProofReport{
				Name:       name,
				Verdict:    VerdictUnknown,
				Duration:   time.Since(start),
				StopReason: fmt.Sprintf("regress[%d]: %v", i, err),
			}
		}
		rt := NewReplayTape(seed, draws, false)
		rej, acidSnap, terr := executeTapeTrial(rt, prop)
		if rej {
			rejected++
			continue
		}
		if terr != nil {
			rep := buildViolation(seed, -1-i, rt, terr, acidSnap)
			rep.Accepted = accepted
			rep.Rejected = rejected
			return rep
		}
		accepted++
	}

	// 3. Seeded randomized campaign.
	baseSeed := opts.Seed
	if baseSeed == 0 {
		baseSeed = 0x9e3779b91f4a0c13
	}
	seedGen := baseSeed
	for trial := 0; trial < trials; trial++ {
		trialSeed := SplitMix64(&seedGen)
		if trial == 0 && opts.Seed != 0 {
			trialSeed = opts.Seed
		}
		t := NewTape(trialSeed)
		rej, acidSnap, terr := executeTapeTrial(t, prop)
		if rej {
			rejected++
			continue
		}
		if terr != nil {
			rep := buildViolation(trialSeed, trial, t, terr, acidSnap)
			rep.Accepted = accepted
			rep.Rejected = rejected
			return rep
		}
		accepted++
	}

	if accepted == 0 {
		return ProofReport{
			Name:       name,
			Verdict:    VerdictUnknown,
			Duration:   time.Since(start),
			Rejected:   rejected,
			StopReason: "all_trials_rejected",
		}
	}
	return ProofReport{
		Name:     name,
		Verdict:  VerdictSampled,
		Duration: time.Since(start),
		Accepted: accepted,
		Rejected: rejected,
	}
}

// VerifyDifferential compares a candidate fast kernel against a reference oracle
// across `Tape`-generated inputs, shrinking any output or error divergence down
// to the ShortLex-smallest counterexample.
func VerifyDifferential[In any, Out any](
	opts PropertyOptions,
	gen func(t *Tape) In,
	fast func(In) (Out, error),
	oracle func(In) (Out, error),
	eq func(Out, Out) bool,
) ProofReport {
	if opts.Name == "" {
		opts.Name = "differential"
	}
	opts.LockFailureID = true
	return RunProperty(opts, func(t *Tape) error {
		input := gen(t)
		gotOut, gotErr := fast(input)
		wantOut, wantErr := oracle(input)
		if (gotErr != nil) != (wantErr != nil) {
			return FailTagged("diff_error_mismatch",
				"differential error mismatch on input=%+v: fast_err=%v vs oracle_err=%v",
				input, gotErr, wantErr)
		}
		if gotErr == nil && !eq(gotOut, wantOut) {
			return FailTagged("diff_output_diverge",
				"differential output mismatch on input=%+v: fast=%+v vs oracle=%+v",
				input, gotOut, wantOut)
		}
		return nil
	})
}

// ShortLexShrink keeps only shorter or lexicographically smaller tapes that
// reproduce the caller's failure. Attempts minus Accepts counts rejections.
func ShortLexShrink(words []uint64, shrinkLimit int, reproduces func([]uint64) bool) ShrinkResult {
	best := append([]uint64(nil), words...)
	r := ShrinkResult{OriginalDraws: len(best)}
	try := func(candidate []uint64) bool {
		if r.Attempts >= shrinkLimit {
			return false
		}
		r.Attempts++
		if !reproduces(candidate) {
			return false
		}
		r.Accepts++
		best = candidate
		return true
	}
	for r.Attempts < shrinkLimit {
		before := r.Accepts
		for n := len(best); n > 0 && r.Attempts < shrinkLimit; n /= 2 {
			for i := 0; i+n <= len(best) && r.Attempts < shrinkLimit; {
				candidate := append([]uint64(nil), best[:i]...)
				if !try(append(candidate, best[i+n:]...)) {
					i++
				}
			}
		}
		for i := 0; i < len(best) && r.Attempts < shrinkLimit; i++ {
			reduce := func(v uint64) bool {
				candidate := append([]uint64(nil), best...)
				candidate[i] = v
				return try(candidate)
			}
			if best[i] == 0 || reduce(0) {
				continue
			}
			// Narrow integer draws discard high bits. Remove them before
			// searching for a boundary in the remaining value.
			for _, width := range []uint{8, 16, 32} {
				if masked := best[i] & ((1 << width) - 1); masked > 0 && masked < best[i] && reduce(masked) {
					break
				}
			}
			lo := uint64(0)
			for best[i]-lo > 1 && r.Attempts < shrinkLimit {
				mid := lo + (best[i]-lo)/2
				if !reduce(mid) {
					lo = mid
				}
			}
		}
		if r.Accepts == before {
			break
		}
	}
	r.Draws = best
	r.FinalDraws = len(best)
	return r
}

// DrawInteger applies the same width and sign extension as the MIR interpreter.
func DrawInteger(bits uint64, ty ir.Type) uint64 {
	return maskIntWidth(bits, ty).u
}

// EvalNumeric evaluates a generated expression with the MIR interpreter's
// arithmetic, comparison and overflow rules.
func EvalNumeric(op string, left, right ir.ConstDef, ty ir.Type) (ir.ConstDef, error) {
	v, err := evalBinaryVal(op, constToVal(&left), constToVal(&right), ty)
	if err != nil {
		return ir.ConstDef{}, err
	}
	switch v.kind {
	case vkBool:
		result := ir.ConstDef{Type: ir.TyBool}
		if v.b {
			result.ValU64 = 1
		}
		return result, nil
	case vkFloat:
		return ir.ConstDef{Type: ir.TyF64, ValF64: v.f}, nil
	default:
		return ir.ConstDef{Type: ty, ValU64: v.u, ValI64: int64(v.u)}, nil
	}
}
