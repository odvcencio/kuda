package verify

import (
	"fmt"
	"regexp"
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
	FuncName         string         // Exact MIR function or block name when Scenario is nil
	Filter           *regexp.Regexp // Optional selection by declared name
	MaxShrinkReplays int
	// Scenario optionally runs a custom Go protocol harness directly against the
	// unified virtual environment (Clock, FS, Net, NS, Tape).
	Scenario func(env *SimEnv) error
}

// Simulation declarations are ordinary functions in MIR. The editor can
// also select a specific function that calls a simulation intrinsic.
func (cfg *SimConfig) selectsFunction(fn *ir.Func) bool {
	if cfg.FuncName != "" {
		return fn.Name == cfg.FuncName
	}
	for _, attr := range fn.Attrs {
		name, _, _ := strings.Cut(attr, "(")
		if name == "sim" {
			return true
		}
	}
	for _, u := range fn.Uses {
		if u.Path == "/sim" || strings.HasPrefix(u.Path, "/sim/") {
			return true
		}
	}
	return false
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
	Blocks          int           `json:"blocks,omitempty"`
	Accepted        int           `json:"accepted_trials,omitempty"`
	Rejected        int           `json:"rejected_trials,omitempty"`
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
	if r.Passed && r.Blocks != 0 {
		return fmt.Sprintf("sim(%s): PASSED blocks=%d runs=%d accepted=%d rejected=%d power_cuts=%d duration=%v", r.Module, r.Blocks, r.RunsExecuted, r.Accepted, r.Rejected, r.TotalCrashes, r.Duration)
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

// RunSimulation runs the module's verify and test blocks with the virtual
// faults they trigger, or runs cfg.Scenario with the configured FS and network
// fault policies. Failures are automatically shrunk to a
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

	return runModuleSimulation(mod, cfg, runs, "", start)
}

// A requested run count is not evidence of executed trials. The interpreter
// can return no matching specs or an unknown verdict without a witness.
func runModuleSimulation(mod *ir.Module, cfg SimConfig, runs int, token string, start time.Time) (*SimReport, error) {
	v, err := verifyModule(mod, Options{
		Seed:             cfg.Seed,
		Trials:           runs,
		ReplayToken:      token,
		IncludeTests:     true,
		MaxShrinkReplays: cfg.MaxShrinkReplays,
	}, &cfg)
	if err != nil {
		return nil, err
	}
	if len(v.Reports) == 0 {
		return nil, fmt.Errorf("sim(%s): no matching test, verify or @sim blocks", mod.Package)
	}
	rep := &SimReport{
		Module: mod.Package, Passed: v.OK(), Blocks: len(v.Reports),
		TotalCrashes: v.PowerCuts, Duration: time.Since(start),
	}
	for _, r := range v.Reports {
		rep.Accepted += r.Accepted
		rep.Rejected += r.Rejected
		trials := r.Accepted + r.Rejected
		if !r.Verdict.OK() {
			if r.Witness == nil {
				return nil, fmt.Errorf("sim(%s): %s: %s (%s)", mod.Package, r.Name, r.Verdict, r.StopReason)
			}
			trials++
			if rep.Failure == nil {
				w := r.Witness
				rep.Failure = &SimFailure{Code: DiagDSTFailure, Seed: w.Seed, RunIndex: w.TrialIndex, ReplayToken: w.ReplayToken, FailureID: w.FailureID, Message: w.Message, Steps: w.Steps}
			}
		}
		rep.RunsExecuted = max(rep.RunsExecuted, trials)
	}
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
	return runModuleSimulation(mod, cfg, 1, replayToken, start)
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
