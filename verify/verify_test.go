package verify

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestReplayTokenRoundTripAndTamperRejection(t *testing.T) {
	seed := uint64(0xdeadbeefcafebabe)
	draws := []uint64{0, 1, 25, 535, 1 << 40, ^uint64(0)}
	tok := EncodeReplayToken(seed, draws)
	if !strings.HasPrefix(tok, "kdv1_") {
		t.Fatalf("expected kdv1_ prefix, got %q", tok)
	}

	gotSeed, gotDraws, err := DecodeReplayToken(tok)
	if err != nil {
		t.Fatalf("DecodeReplayToken failed: %v", err)
	}
	if gotSeed != seed || len(gotDraws) != len(draws) {
		t.Fatalf("seed/len mismatch: got (%x, %d), want (%x, %d)", gotSeed, len(gotDraws), seed, len(draws))
	}
	for i := range draws {
		if gotDraws[i] != draws[i] {
			t.Fatalf("draw[%d] = %d, want %d", i, gotDraws[i], draws[i])
		}
	}

	// Flip 1 character in the payload and ensure FNV-1a checksum rejects fail-closed.
	b := []byte(tok)
	if b[len(b)-2] == 'A' {
		b[len(b)-2] = 'B'
	} else {
		b[len(b)-2] = 'A'
	}
	if _, _, err := DecodeReplayToken(string(b)); !errors.Is(err, ErrBadReplayToken) {
		t.Fatalf("expected ErrBadReplayToken on tampered token, got %v", err)
	}
}

func TestPropertyPaginationShrinksToMinimalRow1(t *testing.T) {
	// Classic off-by-one pagination bug (`rows / 25` rounds down on partial page):
	// shrinks arbitrary 0..1000 row count down to the exact minimal witness `rows == 1`!
	pageCountBuggy := func(rows uint64) uint64 { return rows / 25 }

	rep := RunProperty(PropertyOptions{
		Name:   "all_rows_fit_on_pages",
		Seed:   42,
		Trials: 64,
	}, func(tp *Tape) error {
		rows := tp.DrawRange(0, 1000)
		if pageCountBuggy(rows)*25 < rows {
			return FailTagged("pagination_underflow", "rows=%d > pages*25=%d", rows, pageCountBuggy(rows)*25)
		}
		return nil
	})

	if rep.Verdict != VerdictViolated || rep.Witness == nil {
		t.Fatalf("expected VerdictViolated, got %+v", rep)
	}
	if len(rep.Witness.Draws) != 1 || rep.Witness.Draws[0] != 1 {
		t.Fatalf("expected ShortLex shrink to draws=[1], got %v (msg=%s)", rep.Witness.Draws, rep.Witness.Message)
	}

	// Replay the emitted `lcv1_` token and confirm exact deterministic reproduction.
	replayed := RunProperty(PropertyOptions{
		Name:        "all_rows_fit_on_pages",
		ReplayToken: rep.Witness.ReplayToken,
	}, func(tp *Tape) error {
		rows := tp.DrawRange(0, 1000)
		if pageCountBuggy(rows)*25 < rows {
			return FailTagged("pagination_underflow", "rows=%d", rows)
		}
		return nil
	})
	if replayed.Verdict != VerdictViolated || replayed.Witness.Draws[0] != 1 {
		t.Fatalf("replay failed to reproduce witness=1: %+v", replayed)
	}
}

func TestVerifyDifferentialCatchesAndShrinksDivergence(t *testing.T) {
	zigzagEnc := func(n int64) uint64 { return uint64((n << 1) ^ (n >> 63)) }
	zigzagDecOracle := func(u uint64) (int64, error) { return int64((u >> 1) ^ -(u & 1)), nil }
	// Buggy fast decoder fails whenever input >= 128 (high byte bit leak).
	zigzagDecBuggy := func(u uint64) (int64, error) {
		if u >= 255 {
			return 0, nil
		}
		return int64((u >> 1) ^ -(u & 1)), nil
	}

	rep := VerifyDifferential(
		PropertyOptions{Name: "zigzag_diff", Seed: 7, Trials: 200},
		func(tp *Tape) uint64 {
			v := tp.DrawIntRange(-5000, 5000)
			return zigzagEnc(v)
		},
		zigzagDecBuggy,
		zigzagDecOracle,
		func(a, b int64) bool { return a == b },
	)
	if rep.Verdict != VerdictViolated || rep.Witness == nil {
		t.Fatalf("expected differential violation, got %+v", rep)
	}
	if !strings.Contains(rep.Witness.FailureID, "diff_output_diverge") {
		t.Fatalf("unexpected failure ID: %s", rep.Witness.FailureID)
	}
}

func TestWalCrashVerifyPassesWithFsyncDirAndShrinksMissingFsyncDirBug(t *testing.T) {
	policy := FaultPolicy{
		EIOPct:               4,
		ENOSPCPct:            2,
		TornTailOnCrash:      true,
		DropUnfsyncedRenames: true,
	}

	// 1. Sound WAL implementation (`FsyncData` + `FsyncDir` on rename/create) MUST pass
	// across torn tail writes, EIO, ENOSPC, clock lease expiry, compactions, and power cuts.
	passRep := RunWalCrashVerify(WalCrashOptions{
		Name:         "wal_sound_with_fsync_dir",
		Seed:         0x9e3779b91f4a0c13,
		Trials:       120,
		MaxSteps:     36,
		FaultPolicy:  policy,
		OmitFsyncDir: false,
	})
	if passRep.Verdict != VerdictSampled {
		t.Fatalf("expected sound WAL to pass all 120 crash/fault trials, got:\n%s", passRep.Format())
	}

	// 2. Buggy WAL omitting `FsyncDir` MUST be caught and shrunk down to <= 6 minimal steps,
	// complete with `/acid/trace` forensic dentry table!
	bugRep := RunWalCrashVerify(WalCrashOptions{
		Name:         "wal_buggy_missing_fsync_dir",
		Seed:         0x9e3779b91f4a0c13,
		Trials:       120,
		MaxSteps:     48,
		FaultPolicy:  policy,
		OmitFsyncDir: true,
	})
	if bugRep.Verdict != VerdictViolated || bugRep.Witness == nil {
		t.Fatalf("expected missing-FsyncDir bug to be caught, got:\n%s", bugRep.Format())
	}
	if bugRep.Witness.Shrink.FinalSteps > 6 || len(bugRep.Witness.Steps) > 6 {
		t.Fatalf("expected shrunk witness <= 6 steps, got %d steps:\n%s",
			len(bugRep.Witness.Steps), bugRep.Format())
	}
	if !strings.Contains(bugRep.Witness.AcidNamespace, "/fs/wal dentry table") ||
		!strings.Contains(bugRep.Witness.AcidNamespace, "FsyncDir") {
		t.Fatalf("expected /acid forensic dentry note mentioning FsyncDir, got:\n%s", bugRep.Witness.AcidNamespace)
	}
}

// ── Finite-State BFS & Tarjan-SCC Liveness Model Tests ───────────────────────

type mutexState struct {
	p0   string // "idle", "wait", "crit"
	p1   string
	turn int
}

type mutexModel struct {
	allowBothCrit bool
	unfairSpin    bool
}

func (m mutexModel) Init() []mutexState {
	return []mutexState{{p0: "idle", p1: "idle", turn: 0}}
}

func (m mutexModel) Actions(_ mutexState) []string {
	return []string{"p0_req", "p0_enter", "p0_exit", "p1_req", "p1_enter", "p1_exit"}
}

func (m mutexModel) Step(s mutexState, a string) (mutexState, bool) {
	nx := s
	switch a {
	case "p0_req":
		if s.p0 != "idle" {
			return s, false
		}
		nx.p0 = "wait"
		if !m.unfairSpin {
			nx.turn = 1
		}
		return nx, true
	case "p0_enter":
		if s.p0 != "wait" {
			return s, false
		}
		if m.unfairSpin {
			if s.p1 == "crit" {
				return s, false
			}
		} else if !m.allowBothCrit && !(s.p1 == "idle" || (s.p1 == "wait" && s.turn == 0)) {
			return s, false
		}
		nx.p0 = "crit"
		return nx, true
	case "p0_exit":
		if s.p0 != "crit" {
			return s, false
		}
		nx.p0 = "idle"
		nx.turn = 1
		return nx, true
	case "p1_req":
		if s.p1 != "idle" {
			return s, false
		}
		nx.p1 = "wait"
		nx.turn = 0
		return nx, true
	case "p1_enter":
		if s.p1 != "wait" {
			return s, false
		}
		if m.unfairSpin {
			if s.p0 == "crit" {
				return s, false
			}
		} else if !m.allowBothCrit && !(s.p0 == "idle" || (s.p0 == "wait" && s.turn == 1)) {
			return s, false
		}
		nx.p1 = "crit"
		return nx, true
	case "p1_exit":
		if s.p1 != "crit" {
			return s, false
		}
		nx.p1 = "idle"
		nx.turn = 0
		return nx, true
	}
	return s, false
}

func (m mutexModel) Key(s mutexState) string {
	return fmt.Sprintf("p0=%s,p1=%s,turn=%d", s.p0, s.p1, s.turn)
}

func (m mutexModel) Check(s mutexState) error {
	if s.p0 == "crit" && s.p1 == "crit" {
		return FailTagged("mutual_exclusion", "both p0 and p1 in critical section (%s)", m.Key(s))
	}
	return nil
}

func TestBFSModelCheckerSafetyAndTarjanLiveness(t *testing.T) {
	// 1. Peterson-style turn mutex proves mutual exclusion + deadlock freedom + starvation freedom (`p0=wait ~> p0=crit`).
	good := mutexModel{}
	sp := ExploreModel[mutexState, string](good, ExploreOptions{
		Name:          "peterson_mutex",
		CheckDeadlock: true,
	})
	if sp.Report.Verdict != VerdictProved {
		t.Fatalf("expected VerdictProved on mutual exclusion, got:\n%s", sp.Report.Format())
	}

	fairness := []Fairness[mutexState, string]{
		{
			Name: "p0_progress",
			Kind: FairnessWeak,
			Enabled: func(s mutexState) bool {
				_, ok1 := good.Step(s, "p0_enter")
				_, ok2 := good.Step(s, "p0_exit")
				return ok1 || ok2
			},
			Taken: func(_ mutexState, act string, _ mutexState) bool {
				return strings.HasPrefix(act, "p0_")
			},
		},
		{
			Name: "p1_progress",
			Kind: FairnessWeak,
			Enabled: func(s mutexState) bool {
				_, ok1 := good.Step(s, "p1_enter")
				_, ok2 := good.Step(s, "p1_exit")
				return ok1 || ok2
			},
			Taken: func(_ mutexState, act string, _ mutexState) bool {
				return strings.HasPrefix(act, "p1_")
			},
		},
	}

	liveRep := CheckLiveness(sp, TemporalSpec[mutexState, string]{
		Name:     "p0_wait_leads_to_crit",
		Kind:     TemporalLeadsTo,
		Trigger:  func(s mutexState) bool { return s.p0 == "wait" },
		Goal:     func(s mutexState) bool { return s.p0 == "crit" },
		Fairness: fairness,
	})
	if liveRep.Verdict != VerdictProved {
		t.Fatalf("expected starvation freedom VerdictProved, got:\n%s", liveRep.Format())
	}

	// 2. Broken mutex allowing both processes into `crit` yields shortest BFS safety trace.
	broken := mutexModel{allowBothCrit: true}
	badSp := ExploreModel[mutexState, string](broken, ExploreOptions{
		Name:          "broken_mutex",
		CheckDeadlock: true,
	})
	if badSp.Report.Verdict != VerdictViolated || badSp.Report.Witness == nil {
		t.Fatalf("expected safety violation on broken mutex, got:\n%s", badSp.Report.Format())
	}
	if badSp.Report.Witness.FailureID != "mutual_exclusion" {
		t.Fatalf("unexpected failure ID: %s", badSp.Report.Witness.FailureID)
	}

	// 3. Spinlock without turn queue (`unfairSpin: true`): `p1` can cycle `idle -> wait -> crit -> idle`
	// forever while `p0 == "wait"`. Weak fairness on `p0_enter` is NOT enough (since `p0_enter` is disabled
	// whenever `p1 == "crit"`!), so Weak fairness finds the starvation lasso witness, whereas Strong fairness
	// on `p0_enter` proves progress!
	spin := mutexModel{unfairSpin: true}
	spinSp := ExploreModel[mutexState, string](spin, ExploreOptions{
		Name:          "unfair_spinlock",
		CheckDeadlock: true,
	})
	if spinSp.Report.Verdict != VerdictProved {
		t.Fatalf("expected spinlock safety VerdictProved, got:\n%s", spinSp.Report.Format())
	}

	weakSpin := CheckLiveness(spinSp, TemporalSpec[mutexState, string]{
		Name:    "weak_fairness_starves_p0_on_spinlock",
		Kind:    TemporalLeadsTo,
		Trigger: func(s mutexState) bool { return s.p0 == "wait" },
		Goal:    func(s mutexState) bool { return s.p0 == "crit" },
		Fairness: []Fairness[mutexState, string]{{
			Name:    "weak_p0_enter",
			Kind:    FairnessWeak,
			Enabled: func(s mutexState) bool { _, ok := spin.Step(s, "p0_enter"); return ok },
			Taken:   func(_ mutexState, act string, _ mutexState) bool { return act == "p0_enter" },
		}},
	})
	if weakSpin.Verdict != VerdictViolated || weakSpin.Witness == nil {
		t.Fatalf("expected liveness lasso violation on spinlock under weak fairness, got:\n%s", weakSpin.Format())
	}

	strongSpin := CheckLiveness(spinSp, TemporalSpec[mutexState, string]{
		Name:    "strong_fairness_proves_p0_on_spinlock",
		Kind:    TemporalLeadsTo,
		Trigger: func(s mutexState) bool { return s.p0 == "wait" },
		Goal:    func(s mutexState) bool { return s.p0 == "crit" },
		Fairness: []Fairness[mutexState, string]{
			{
				Name:    "strong_p0_enter",
				Kind:    FairnessStrong,
				Enabled: func(s mutexState) bool { _, ok := spin.Step(s, "p0_enter"); return ok },
				Taken:   func(_ mutexState, act string, _ mutexState) bool { return act == "p0_enter" },
			},
			{
				Name:    "weak_p1_exit",
				Kind:    FairnessWeak,
				Enabled: func(s mutexState) bool { _, ok := spin.Step(s, "p1_exit"); return ok },
				Taken:   func(_ mutexState, act string, _ mutexState) bool { return act == "p1_exit" },
			},
		},
	})
	if strongSpin.Verdict != VerdictProved {
		t.Fatalf("expected strong fairness to prove spinlock liveness, got:\n%s", strongSpin.Format())
	}
}

type symReplicaState [3]int

type symReplicaModel struct{}

func (symReplicaModel) Init() []symReplicaState         { return []symReplicaState{{0, 0, 0}} }
func (symReplicaModel) Actions(_ symReplicaState) []int { return []int{0, 1, 2} }
func (symReplicaModel) Step(s symReplicaState, idx int) (symReplicaState, bool) {
	if s[idx] >= 2 {
		return s, false
	}
	nx := s
	nx[idx]++
	return nx, true
}
func (symReplicaModel) Key(s symReplicaState) string {
	return fmt.Sprintf("%d-%d-%d", s[0], s[1], s[2])
}
func (symReplicaModel) Check(s symReplicaState) error {
	if s[0]+s[1]+s[2] > 6 {
		return FailTagged("sum_overflow", "impossible sum")
	}
	return nil
}
func (symReplicaModel) Canonical(s symReplicaState) symReplicaState {
	out := s
	if out[0] > out[1] {
		out[0], out[1] = out[1], out[0]
	}
	if out[1] > out[2] {
		out[1], out[2] = out[2], out[1]
	}
	if out[0] > out[1] {
		out[0], out[1] = out[1], out[0]
	}
	return out
}

func TestSymmetryFoldingReducesIsomorphicReplicaStates(t *testing.T) {
	m := symReplicaModel{}
	exact := ExploreModel[symReplicaState, int](m, ExploreOptions{Name: "exact_3_replicas"})
	folded := ExploreModel[symReplicaState, int](m, ExploreOptions{Name: "folded_3_replicas", FoldSymmetry: true})
	// Exact space is 3^3 = 27 states; canonical sorted triples in {0,1,2}^3 is C(3+3-1, 3) = 10 states!
	if exact.Report.Verdict != VerdictProved || len(exact.States) != 27 {
		t.Fatalf("expected 27 exact states, got %d (%v)", len(exact.States), exact.Report.Verdict)
	}
	if folded.Report.Verdict != VerdictProved || len(folded.States) != 10 || folded.FoldSaves == 0 {
		t.Fatalf("expected 10 folded quotient states, got %d (saves=%d)", len(folded.States), folded.FoldSaves)
	}
}

// ── Hermetic Typed MIR `VerifyModule` Integration Test ────────────────────────

func TestVerifyModuleExecutesHermeticPlan9MIRAndShrinksFailures(t *testing.T) {
	mod := ir.NewModule("wal::mir_verify")

	// Build 1 passing hermetic Plan 9 `verify` function (`rfork` + `memfs::faulty` + `simclock::virtual` + `alt` channel)
	// and 1 failing `verify` function to test MIR shrinking + `lcv1_` token replay!
	passFn := &ir.Func{
		Name:     "verify_hermetic_memfs_and_alt",
		IsVerify: true,
		Ret:      ir.TyVoid,
		Locals: []ir.Local{
			{ID: 0, Name: "fs", Type: ir.TyAny},
			{ID: 1, Name: "clk", Type: ir.TyAny},
			{ID: 2, Name: "fid", Type: ir.TyFid},
			{ID: 3, Name: "t0", Type: ir.TyDuration},
			{ID: 4, Name: "t1", Type: ir.TyDuration},
			{ID: 5, Name: "ch", Type: ir.ChanOf(ir.TyU64)},
			{ID: 6, Name: "got", Type: ir.TyU64},
			{ID: 7, Name: "arena_buf", Type: ir.TyArena},
		},
		Body: []ir.Stmt{
			&ir.RforkBlock{
				Flags: &ir.ConstInt{Ty: ir.TyU32, Val: 1}, // NS_CLEAN
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "memfs::faulty", Ty: ir.TyAny}},
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "simclock::virtual", Ty: ir.TyAny, Args: []ir.Expr{
						&ir.ConstInt{Ty: ir.TyDuration, Val: 1_000_000_000},
					}}},
					&ir.MountStmt{Source: &ir.LocalGet{LocalID: 0, Ty: ir.TyAny}, Target: &ir.ConstStr{Val: "/fs/wal"}},
					&ir.MountStmt{Source: &ir.LocalGet{LocalID: 1, Ty: ir.TyAny}, Target: &ir.ConstStr{Val: "/clock"}},
					&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "clock::mono", Ty: ir.TyDuration}},
					&ir.Eval{Expr: &ir.Call{FuncName: "simclock::advance", Ty: ir.TyVoid, Args: []ir.Expr{
						&ir.ConstInt{Ty: ir.TyDuration, Val: 25_000_000},
					}}},
					&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "clock::mono", Ty: ir.TyDuration}},
					&ir.Eval{Expr: &ir.Call{FuncName: "verify::invariant", Ty: ir.TyVoid, Args: []ir.Expr{
						&ir.Binary{
							Op:    "==",
							Left:  &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyDuration}, Right: &ir.LocalGet{LocalID: 3, Ty: ir.TyDuration}, Ty: ir.TyDuration},
							Right: &ir.ConstInt{Ty: ir.TyDuration, Val: 25_000_000},
							Ty:    ir.TyBool,
						},
						&ir.ConstStr{Val: "virtual clock must advance by exact 25ms"},
					}}},
					// Open, write, fsync, defer clunk inside a 4KiB lexical arena:
					&ir.ArenaBlock{
						LocalID:  7,
						Name:     "frame",
						Capacity: &ir.ConstInt{Ty: ir.TyUsize, Val: 4096},
						Body: []ir.Stmt{
							&ir.LocalSet{LocalID: 2, Val: &ir.TryExpr{
								Operand: &ir.Call{FuncName: "plan9::open", Ty: ir.TyFid, Args: []ir.Expr{
									&ir.ConstStr{Val: "/fs/wal/header.bin"},
									&ir.ConstInt{Ty: ir.TyU8, Val: uint64(OpenCreateTrunc)},
								}},
								Ty: ir.TyFid,
							}},
							&ir.Defer{Body: []ir.Stmt{
								&ir.Eval{Expr: &ir.Call{FuncName: "plan9::clunk", Ty: ir.TyVoid, Args: []ir.Expr{
									&ir.LocalGet{LocalID: 2, Ty: ir.TyFid},
								}}},
							}},
							&ir.Eval{Expr: &ir.TryExpr{
								Operand: &ir.Call{FuncName: "plan9::write_all", Ty: ir.TyUsize, Args: []ir.Expr{
									&ir.LocalGet{LocalID: 2, Ty: ir.TyFid},
									&ir.ConstBytes{Val: []byte("CELLBIN\x01")},
								}},
								Ty: ir.TyUsize,
							}},
							&ir.Eval{Expr: &ir.TryExpr{
								Operand: &ir.Call{FuncName: "plan9::ctl", Ty: ir.TyVoid, Args: []ir.Expr{
									&ir.LocalGet{LocalID: 2, Ty: ir.TyFid},
									&ir.ConstInt{Ty: ir.TyU8, Val: uint64(FsCtlFsyncData)},
								}},
								Ty: ir.TyVoid,
							}},
						},
					},
					// Deterministic channel + alt verification:
					&ir.LocalSet{LocalID: 5, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyUsize, Val: 2}, Ty: ir.ChanOf(ir.TyU64)}},
					&ir.SendStmt{Channel: &ir.LocalGet{LocalID: 5, Ty: ir.ChanOf(ir.TyU64)}, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 77}},
					&ir.AltBlock{Arms: []ir.AltArm{
						{
							IsRecv:  true,
							BindID:  6,
							Channel: &ir.LocalGet{LocalID: 5, Ty: ir.ChanOf(ir.TyU64)},
							Body: []ir.Stmt{
								&ir.Eval{Expr: &ir.Call{FuncName: "assert_eq", Ty: ir.TyVoid, Args: []ir.Expr{
									&ir.LocalGet{LocalID: 6, Ty: ir.TyU64},
									&ir.ConstInt{Ty: ir.TyU64, Val: 77},
								}}},
							},
						},
					}},
				},
			},
		},
	}

	// Failing property taking `x: u16` asserting `x < 500` -> must shrink `x` down to exact `500`!
	failFn := &ir.Func{
		Name:     "verify_threshold_shrink",
		IsVerify: true,
		Params:   []ir.Local{{ID: 0, Name: "x", Type: ir.TyU16, IsParam: true}},
		Ret:      ir.TyVoid,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{FuncName: "verify::invariant", Ty: ir.TyVoid, Args: []ir.Expr{
				&ir.Binary{
					Op:    "<",
					Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyU16},
					Right: &ir.ConstInt{Ty: ir.TyU16, Val: 500},
					Ty:    ir.TyBool,
				},
				&ir.ConstStr{Val: "x must stay below threshold 500"},
			}}},
		},
	}

	mod.Funcs = append(mod.Funcs, passFn, failFn)
	mod.Verifies = append(mod.Verifies,
		&ir.VerifySpec{Name: "hermetic_memfs_and_alt", FuncName: passFn.Name, Seeds: 24},
		&ir.VerifySpec{Name: "threshold_shrink", FuncName: failFn.Name, Seeds: 64},
	)

	rep, err := VerifyModule(mod, Options{Seed: 12345})
	if err != nil {
		t.Fatalf("VerifyModule error: %v", err)
	}
	if rep.Passed != 1 || rep.Failed != 1 {
		t.Fatalf("expected 1 passed & 1 failed, got:\n%s", rep.Format())
	}
	w := rep.Reports[1].Witness
	if w == nil || len(w.Draws) != 1 || w.Draws[0] != 500 {
		t.Fatalf("expected MIR shrinker to find exact threshold boundary x=500, got witness=%+v", w)
	}
}

func TestFrontendCompileToVerifyModuleEndToEnd(t *testing.T) {
	const src = `
pkg journal.verify_demo;

@wire(size=24, align=4)
struct WalRec {
    magic: u32le = 0x314c4157,
    crc:   u32le,
    seq:   u64le,
    val:   u64le,
}

verify "hermetic_wal_and_clock_source" {
    rfork(1) {
        let fs_srv = memfs.faulty();
        let clk_srv = simclock.virtual(1s);
        mount(fs_srv, "/fs/wal");
        mount(clk_srv, "/clock");

        clk_srv.advance(50ms);
        let now = clk_srv.now();
        verify.invariant(now == 1050ms, "virtual clock must equal 1050ms");

        let fd = plan9.open("/fs/wal/active.log", 4)?;
        plan9.write_all(fd, b"WAL1_OK!")?;
        plan9.ctl(fd, 0);
        plan9.clunk(fd);

        let dir_ctl = plan9.open("/fs/wal/ctl", 5)?;
        plan9.ctl(dir_ctl, 1);
        plan9.clunk(dir_ctl);

        fs_srv.simulate_power_cut();
        let survived = plan9.read_file("/fs/wal/active.log")?;
        verify.invariant(survived.len == 8, "fsynced WAL record + FsyncDir must survive power cut");
    }
}

verify "shrunk_source_property" (n: u16) {
    verify.invariant(n < 42, "n reached >= 42");
}
`
	mod, diags, err := frontend.Compile("verify_demo.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile failed: err=%v diags=%+v", err, diags)
	}
	rep, verr := VerifyModule(mod, Options{Seed: 99, Trials: 64})
	if verr != nil {
		t.Fatalf("VerifyModule error: %v", verr)
	}
	if rep.Passed != 1 || rep.Failed != 1 {
		t.Fatalf("expected 1 passed & 1 failed from compiled .kd source, got:\n%s", rep.Format())
	}
	if rep.Reports[1].Witness == nil {
		t.Fatalf("expected Witness on Reports[1], got:\n%s", rep.Format())
	}
	if got := rep.Reports[1].Witness.Draws; len(got) != 1 || got[0] != 42 {
		t.Fatalf("expected compiled .kd property to shrink to [42], got %v", got)
	}
}

func TestModuleSimulationRequiresExecutedTrials(t *testing.T) {
	compile := func(block string) *ir.Module {
		t.Helper()
		mod, _, err := frontend.Compile("sample.kd", []byte("pkg sample\n"+block+"\n"))
		if err != nil {
			t.Fatal(err)
		}
		return mod
	}
	cfg := SimConfig{Seed: 7, Runs: 5}
	for _, src := range []string{
		`func main() {}`,
		`verify "filtered" { verify.assume(false) }`,
	} {
		if _, err := RunSimulation(compile(src), cfg); err == nil {
			t.Errorf("accepted simulation with no successful trials: %s", src)
		}
	}
	mod := compile(`verify "recovery" {
        let storage = memfs.faulty()
        storage.simulate_power_cut()
        verify.invariant(false, "bad recovery")
    }`)
	report, err := RunSimulation(mod, cfg)
	if err != nil || report.Passed || report.Failure == nil || report.RunsExecuted != 1 || report.TotalCrashes != 1 {
		t.Fatalf("failed simulation: %+v, %v", report, err)
	}
	token := report.Failure.ReplayToken
	replay, err := ReplaySimulation(mod, cfg, token)
	if err != nil || replay.Passed || replay.Failure == nil || replay.Failure.Message != "bad recovery" || replay.TotalCrashes != 1 {
		t.Fatalf("replayed simulation: %+v, %v", replay, err)
	}
	cfg.FuncName = "nonexistent"
	if _, err := ReplaySimulation(mod, cfg, token); err == nil {
		t.Fatal("replay passed with no matching block")
	}
}

func TestSimulationSelectsFunctions(t *testing.T) {
	mod, _, err := frontend.Compile("scenario.kd", []byte(`pkg demo
@sim
func scenario() { assert(true) }
@sim
func scenario_long() { verify.invariant(false, "bad simulation") }
`))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := RunSimulation(mod, SimConfig{FuncName: "scenario", Runs: 3})
	if err != nil || !rep.Passed || rep.Accepted != 3 || rep.Blocks != 1 {
		t.Fatalf("selected: %+v %v", rep, err)
	}
	rep, err = RunSimulation(mod, SimConfig{Runs: 3})
	if err != nil || rep.Passed || rep.Blocks != 2 || rep.Failure == nil || rep.Failure.Message != "bad simulation" {
		t.Fatalf("all: %+v %v", rep, err)
	}
}
