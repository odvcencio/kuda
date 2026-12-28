package verify

import (
	"fmt"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// DiagDSTFailure is the canonical diagnostic code for deterministic simulation failures.
const DiagDSTFailure = "KD8004"

// SimFaultKind names a deterministic fault class injected by `RunSimulation`.
type SimFaultKind string

const (
	SimFaultCrash   SimFaultKind = "crash"
	SimFaultDrop    SimFaultKind = "drop"
	SimFaultReorder SimFaultKind = "reorder"
	SimFaultLatency SimFaultKind = "latency"
	SimFaultSkew    SimFaultKind = "skew"
)

// SimConfig configures deterministic simulation testing (`kuda test --sim`).
type SimConfig struct {
	Seed             uint64
	Runs             int
	Steps            int
	Faults           []SimFaultKind
	FuncName         string // Optional MIR function filter when Scenario is nil
	MaxShrinkReplays int
	// Scenario optionally runs a custom Go protocol harness directly against the
	// unified virtual environment (Clock, FS, Net, NS, Tape).
	Scenario func(env *SimEnv) error
}

// SimEnv bundles the hermetic virtual environment for one simulation seed.
type SimEnv struct {
	Seed  uint64
	Clock *VirtualClock
	FS    *FaultyMemFs
	Net   *SimNet
	NS    *Namespace
	Tape  *Tape
}

// SimFailure records a shrunk deterministic failure witness with a `kdv1_` replay token.
type SimFailure struct {
	Code          string     `json:"code"`
	Seed          uint64     `json:"seed"`
	RunIndex      int        `json:"run_index"`
	ReplayToken   string     `json:"replay_token"`
	OriginalDraws int        `json:"original_draws"`
	ShrunkDraws   int        `json:"shrunk_draws"`
	FailureID     string     `json:"failure_id"`
	Message       string     `json:"message"`
	Steps         []StepNote `json:"steps,omitempty"`
}

// SimReport summarizes a multi-seed deterministic simulation campaign.
type SimReport struct {
	Module          string        `json:"module"`
	Passed          bool          `json:"passed"`
	RunsExecuted    int           `json:"runs_executed"`
	TotalCrashes    int           `json:"total_crashes"`
	TotalDrops      int64         `json:"total_drops"`
	TotalReorders   int64         `json:"total_reorders"`
	TotalDuplicates int64         `json:"total_duplicates"`
	Failure         *SimFailure   `json:"failure,omitempty"`
	Duration        time.Duration `json:"duration"`
}

// Format renders a compact human-readable simulation summary.
func (r *SimReport) Format() string {
	if r == nil {
		return "sim: <nil>"
	}
	if r.Passed {
		return fmt.Sprintf("sim(%s): PASSED runs=%d crashes=%d drops=%d reorders=%d dups=%d duration=%v",
			r.Module, r.RunsExecuted, r.TotalCrashes, r.TotalDrops, r.TotalReorders, r.TotalDuplicates, r.Duration)
	}
	f := r.Failure
	return fmt.Sprintf("%s sim(%s): FAILED run=%d seed=%d token=%s draws=%d->%d msg=%s",
		f.Code, r.Module, f.RunIndex, f.Seed, f.ReplayToken, f.OriginalDraws, f.ShrunkDraws, f.Message)
}

func policiesFromFaults(faults []SimFaultKind) (FaultPolicy, SimNetPolicy) {
	var fsP FaultPolicy
	var netP SimNetPolicy
	for _, f := range faults {
		switch SimFaultKind(strings.ToLower(strings.TrimSpace(string(f)))) {
		case SimFaultCrash:
			fsP.TornTailOnCrash = true
			fsP.DropUnfsyncedRenames = true
			fsP.EIOPct = 10
		case SimFaultDrop:
			netP.DropPct = 20
		case SimFaultReorder:
			netP.ReorderPct = 35
			if netP.MaxLatencyNs == 0 {
				netP.MaxLatencyNs = 25_000_000
			}
		case SimFaultLatency:
			netP.MinLatencyNs = 1_000_000
			netP.MaxLatencyNs = 50_000_000
		case SimFaultSkew:
			netP.MaxClockSkewNs = 15_000_000
		}
	}
	return fsP, netP
}

func buildSimEnv(seed uint64, tape *Tape, fsP FaultPolicy, netP SimNetPolicy) *SimEnv {
	clk := NewVirtualClock(1_000_000_000)
	fs := NewFaultyMemFs(seed, fsP)
	fs.AttachTape(tape)
	net := NewSimNet(seed, clk, netP)
	net.AttachTape(tape)
	ns := NewNamespace()
	ns.MountClock("/clock", clk, MountRepl)
	ns.MountMemFs("/fs", fs, MountRepl)
	return &SimEnv{
		Seed:  seed,
		Clock: clk,
		FS:    fs,
		Net:   net,
		NS:    ns,
		Tape:  tape,
	}
}

// RunSimulation executes unmodified Kuda functions (or cfg.Scenario) across
// cfg.Runs deterministic seeds under the configured virtual faults (`crash`,
// `drop`, `reorder`, `latency`, `skew`). Failures are automatically shrunk to a
// minimal `kdv1_` replay token and tagged with diagnostic code `KD8004`.
func RunSimulation(mod *ir.Module, cfg SimConfig) (*SimReport, error) {
	start := time.Now()
	runs := cfg.Runs
	if runs <= 0 {
		runs = 100
	}
	maxShrink := cfg.MaxShrinkReplays
	if maxShrink <= 0 {
		maxShrink = 256
	}
	modName := "sim"
	if mod != nil && mod.Package != "" {
		modName = mod.Package
	}
	fsP, netP := policiesFromFaults(cfg.Faults)

	rep := &SimReport{
		Module: modName,
		Passed: true,
	}

	if cfg.Scenario != nil {
		for i := 0; i < runs; i++ {
			seed := cfg.Seed + uint64(i)
			tape := NewTape(seed)
			env := buildSimEnv(seed, tape, fsP, netP)
			rep.RunsExecuted++

			err := runProtectedScenario(cfg.Scenario, env)
			rep.TotalCrashes += env.FS.crashes
			rep.TotalDrops += env.Net.Dropped
			rep.TotalReorders += env.Net.Reordered
			rep.TotalDuplicates += env.Net.Duplicated

			if err != nil {
				fid, msg := classifyFailure(err)
				origDraws := tape.Draws()
				origSteps := tape.StepOffsets()
				shrunk := Shrink(origDraws, origSteps, fid, maxShrink, func(cand []uint64) (string, []int, bool) {
					rt := NewReplayTape(seed, cand, true)
					rEnv := buildSimEnv(seed, rt, fsP, netP)
					rErr := runProtectedScenario(cfg.Scenario, rEnv)
					if rErr == nil {
						return "", rt.StepOffsets(), false
					}
					rfid, _ := classifyFailure(rErr)
					return rfid, rt.StepOffsets(), true
				})
				// Final replay to collect minimal human-readable step notes.
				ft := NewReplayTape(seed, shrunk.Draws, true)
				fEnv := buildSimEnv(seed, ft, fsP, netP)
				_ = runProtectedScenario(cfg.Scenario, fEnv)

				rep.Passed = false
				rep.Failure = &SimFailure{
					Code:          DiagDSTFailure,
					Seed:          seed,
					RunIndex:      i,
					ReplayToken:   EncodeReplayToken(seed, shrunk.Draws),
					OriginalDraws: len(origDraws),
					ShrunkDraws:   len(shrunk.Draws),
					FailureID:     fid,
					Message:       msg,
					Steps:         ft.Notes(),
				}
				rep.Duration = time.Since(start)
				return rep, nil
			}
		}
		rep.Duration = time.Since(start)
		return rep, nil
	}

	if mod == nil {
		return nil, fmt.Errorf("verify: RunSimulation requires either a non-nil module or Scenario")
	}

	// Module mode: delegate to Kuda's real Plan 9 MIR verification runner across seeds.
	vRep, err := VerifyModule(mod, Options{
		Seed:         cfg.Seed,
		Trials:       runs,
		IncludeTests: true,
		Filter:       cfg.FuncName,
	})
	if err != nil {
		return nil, err
	}
	rep.RunsExecuted = runs
	if !vRep.OK() {
		for _, fr := range vRep.Reports {
			if fr.Verdict == VerdictViolated && fr.Witness != nil {
				rep.Passed = false
				rep.Failure = &SimFailure{
					Code:        DiagDSTFailure,
					Seed:        cfg.Seed,
					RunIndex:    0,
					ReplayToken: fr.Witness.ReplayToken,
					FailureID:   fr.Witness.FailureID,
					Message:     fr.Witness.Message,
					Steps:       fr.Witness.Steps,
				}
				break
			}
		}
	}
	rep.Duration = time.Since(start)
	return rep, nil
}

// ReplaySimulation deterministically replays a single `kdv1_` (or legacy `lcv1_`)
// replay token against cfg.Scenario or mod.
func ReplaySimulation(mod *ir.Module, cfg SimConfig, replayToken string) (*SimReport, error) {
	start := time.Now()
	seed, draws, err := DecodeReplayToken(replayToken)
	if err != nil {
		return nil, err
	}
	modName := "sim"
	if mod != nil && mod.Package != "" {
		modName = mod.Package
	}
	fsP, netP := policiesFromFaults(cfg.Faults)
	rep := &SimReport{
		Module:       modName,
		Passed:       true,
		RunsExecuted: 1,
	}

	if cfg.Scenario != nil {
		rt := NewReplayTape(seed, draws, true)
		env := buildSimEnv(seed, rt, fsP, netP)
		runErr := runProtectedScenario(cfg.Scenario, env)
		rep.TotalCrashes = env.FS.crashes
		rep.TotalDrops = env.Net.Dropped
		rep.TotalReorders = env.Net.Reordered
		rep.TotalDuplicates = env.Net.Duplicated
		if runErr != nil {
			fid, msg := classifyFailure(runErr)
			rep.Passed = false
			rep.Failure = &SimFailure{
				Code:          DiagDSTFailure,
				Seed:          seed,
				RunIndex:      0,
				ReplayToken:   EncodeReplayToken(seed, draws),
				OriginalDraws: len(draws),
				ShrunkDraws:   len(draws),
				FailureID:     fid,
				Message:       msg,
				Steps:         rt.Notes(),
			}
		}
		rep.Duration = time.Since(start)
		return rep, nil
	}

	if mod == nil {
		return nil, fmt.Errorf("verify: ReplaySimulation requires either a non-nil module or Scenario")
	}
	vRep, err := VerifyModule(mod, Options{
		ReplayToken:  replayToken,
		IncludeTests: true,
		Filter:       cfg.FuncName,
	})
	if err != nil {
		return nil, err
	}
	if !vRep.OK() {
		for _, fr := range vRep.Reports {
			if fr.Verdict == VerdictViolated && fr.Witness != nil {
				rep.Passed = false
				rep.Failure = &SimFailure{
					Code:        DiagDSTFailure,
					Seed:        seed,
					ReplayToken: EncodeReplayToken(seed, draws),
					FailureID:   fr.Witness.FailureID,
					Message:     fr.Witness.Message,
					Steps:       fr.Witness.Steps,
				}
				break
			}
		}
	}
	rep.Duration = time.Since(start)
	return rep, nil
}

func runProtectedScenario(fn func(env *SimEnv) error, env *SimEnv) (retErr error) {
	defer func() {
		if r := recover(); r != nil {
			if r == ErrTapeRejected || r == ErrTapeExhausted {
				retErr = nil
				return
			}
			if e, ok := r.(error); ok {
				retErr = e
				return
			}
			retErr = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn(env)
}
