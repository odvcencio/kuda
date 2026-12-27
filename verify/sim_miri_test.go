package verify_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func TestReplayTokenKDV1AndLegacyLCV1Compat(t *testing.T) {
	seed := uint64(0x123456789abcdef0)
	draws := []uint64{0, 7, 42, 99999}
	tok := verify.EncodeReplayToken(seed, draws)
	if !strings.HasPrefix(tok, "kdv1_") {
		t.Fatalf("expected kdv1_ prefix, got %q", tok)
	}
	legacy := "lcv1_" + strings.TrimPrefix(tok, "kdv1_")
	gs, gd, err := verify.DecodeReplayToken(legacy)
	if err != nil {
		t.Fatalf("expected legacy lcv1_ token to decode, got %v", err)
	}
	if gs != seed || len(gd) != len(draws) {
		t.Fatalf("legacy decode mismatch: got (%x, %v)", gs, gd)
	}
}

func TestDSTSurvives1000FaultInjectedSeeds(t *testing.T) {
	// Protocol with proper WAL durability (FsyncData + FsyncDir) and idempotent seq retry
	// over SimNet (drop, reorder, duplicate, latency, skew) + FaultyMemFs (crash).
	durableProto := func(env *verify.SimEnv) error {
		seen := make(map[uint64]bool)
		var committed uint64

		// Ensure WAL file exists and survives crashes across 4 logical steps.
		fd, errno := env.FS.Open("wal.log", verify.OpenCreateAppend)
		if errno != 0 {
			// Transient fault on open before anything is claimed durable is allowed.
			return nil
		}
		defer env.FS.Clunk(fd)
		dirFid, dErr := env.FS.Open("ctl", verify.OpenControl)
		if dErr != 0 {
			return nil
		}
		defer env.FS.Clunk(dirFid)

		for step := uint64(1); step <= 4; step++ {
			env.Tape.MarkStep()
			var pktBuf [8]byte
			binary.LittleEndian.PutUint64(pktBuf[:], step)
			env.Net.Send("client", "leader", pktBuf[:])

			// Advance virtual clock deterministically across latency window.
			env.Clock.Advance(60_000_000)
			for _, pkt := range env.Net.DeliverReady(env.Clock.MonoNs()) {
				seq := binary.LittleEndian.Uint64(pkt.Payload)
				if seen[seq] {
					continue // idempotent dedup handles duplicates & reorders
				}
				if _, werr := env.FS.Write(fd, pkt.Payload); werr != 0 {
					continue
				}
				if cerr := env.FS.Ctl(fd, verify.FsCtl{Kind: verify.FsCtlFsyncData}); cerr != 0 {
					continue
				}
				if derr := env.FS.Ctl(dirFid, verify.FsCtl{Kind: verify.FsCtlFsyncDir}); derr != 0 {
					continue
				}
				seen[seq] = true
				committed++
			}
			// Inject power cut after step 2.
			if step == 2 {
				env.FS.SimulatePowerCut()
				if committed > 0 {
					// Re-verify durable WAL invariant: every committed entry must have survived!
					data, rerr := env.FS.ReadFile("wal.log")
					if rerr != 0 {
						return fmt.Errorf("durable wal missing after crash: errno=%d", rerr)
					}
					if uint64(len(data)) < committed*8 {
						return verify.FailTagged("wal_loss", "durable bytes %d < committed %d", len(data), committed*8)
					}
				}
			}
		}
		// Check clock skew stays bounded.
		if skew := env.Net.ClockSkewNs("leader"); skew < -15_000_000 || skew > 15_000_000 {
			return verify.FailTagged("skew_oob", "skew=%d out of bounds", skew)
		}
		return nil
	}

	rep, err := verify.RunSimulation(nil, verify.SimConfig{
		Seed:     0x51a7001,
		Runs:     1000,
		Faults:   []verify.SimFaultKind{verify.SimFaultCrash, verify.SimFaultDrop, verify.SimFaultReorder, verify.SimFaultLatency, verify.SimFaultSkew},
		Scenario: durableProto,
	})
	if err != nil {
		t.Fatalf("RunSimulation: %v", err)
	}
	if !rep.Passed {
		t.Fatalf("expected durable protocol to survive 1000 fault-injected seeds, got:\n%s", rep.Format())
	}
	if rep.RunsExecuted != 1000 || rep.TotalCrashes == 0 || rep.TotalDrops == 0 || rep.TotalReorders == 0 {
		t.Fatalf("expected active fault injection across 1000 runs, got %+v", rep)
	}
	t.Logf("%s", rep.Format())
}

func TestDSTDetectsShrinksAndReplaysBugWithKD8004(t *testing.T) {
	// Deliberate bug: drops fsync barrier and panics on lost packet when count >= 3 & packet dropped!
	buggyProto := func(env *verify.SimEnv) error {
		for step := 0; step < 8; step++ {
			env.Tape.MarkStep()
			env.Tape.Note("send", fmt.Sprintf("step=%d", step))
			ok := env.Net.Send("a", "b", []byte{byte(step)})
			_ = env.Tape.DrawRange(0, 50) // extra noise draws that ShortLex shrinker should strip
			if !ok {
				return errors.New("lost packet triggered unguarded bug")
			}
		}
		return nil
	}

	cfg := verify.SimConfig{
		Seed:             42,
		Runs:             50,
		Faults:           []verify.SimFaultKind{verify.SimFaultDrop, verify.SimFaultReorder},
		MaxShrinkReplays: 256,
		Scenario:         buggyProto,
	}
	rep, err := verify.RunSimulation(nil, cfg)
	if err != nil {
		t.Fatalf("RunSimulation(buggy): %v", err)
	}
	if rep.Passed || rep.Failure == nil {
		t.Fatalf("expected buggy DST protocol to fail with KD8004")
	}
	f := rep.Failure
	if f.Code != verify.DiagDSTFailure || !strings.HasPrefix(f.ReplayToken, "kdv1_") {
		t.Fatalf("expected KD8004 + kdv1_ token, got %+v", f)
	}
	if f.ShrunkDraws > f.OriginalDraws {
		t.Fatalf("expected shrunk draws <= original, got %d > %d", f.ShrunkDraws, f.OriginalDraws)
	}

	// Deterministic replay must reproduce exact same failure!
	replayRep, err := verify.ReplaySimulation(nil, cfg, f.ReplayToken)
	if err != nil {
		t.Fatalf("ReplaySimulation: %v", err)
	}
	if replayRep.Passed || replayRep.Failure == nil || replayRep.Failure.Code != verify.DiagDSTFailure {
		t.Fatalf("expected replay to reproduce KD8004 failure, got %+v", replayRep)
	}
	t.Logf("DST shrunk & replayed: %s", rep.Format())
}

func TestSimNetPartitionAndHeal(t *testing.T) {
	clk := verify.NewVirtualClock(0)
	net := verify.NewSimNet(99, clk, verify.SimNetPolicy{MinLatencyNs: 10, MaxLatencyNs: 10})
	net.Partition("n1", "n2")
	if net.Send("n1", "n2", []byte("blocked")) {
		t.Fatalf("expected partitioned send to be dropped")
	}
	net.Heal("n1", "n2")
	if !net.Send("n1", "n2", []byte("ok")) {
		t.Fatalf("expected healed send to succeed")
	}
	clk.Advance(20)
	pkts := net.DeliverReady(clk.MonoNs())
	if len(pkts) != 1 || string(pkts[0].Payload) != "ok" {
		t.Fatalf("unexpected delivered packets: %+v", pkts)
	}
}

func TestEvalMIRICatchesAllUBAndAliasingClasses(t *testing.T) {
	mod := ir.NewModule("miri_suite")
	mod.Enums = append(mod.Enums, &ir.EnumDef{
		Name: "Color",
		Repr: ir.TypeU8,
		Variants: []ir.EnumVariant{
			{Name: "Red", Discriminant: 0},
			{Name: "Green", Discriminant: 1},
		},
	})

	// 1. Clean function passes.
	cleanFn := &ir.Func{
		Name: "clean_add",
		Params: []ir.Local{
			{ID: 0, Name: "a", Type: ir.TyI64, IsParam: true},
			{ID: 1, Name: "b", Type: ir.TyI64, IsParam: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, Ty: ir.TyI64}},
		},
	}

	// 2. Uninitialized local read -> KD8001 (uninit)
	uninitFn := &ir.Func{
		Name:   "ub_uninit",
		Locals: []ir.Local{{ID: 0, Name: "x", Type: ir.TyI64}},
		Ret:    ir.TyI64,
		Body:   []ir.Stmt{&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}}},
	}

	// 3. Uninitialized arena bytes read -> KD8001 (uninit)
	uninitArenaFn := &ir.Func{
		Name: "ub_uninit_arena",
		Locals: []ir.Local{
			{ID: 0, Name: "a", Type: ir.TyArena},
			{ID: 1, Name: "buf", Type: ir.TySliceMutU8},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.ArenaBlock{
				LocalID:  0,
				Capacity: &ir.ConstInt{Ty: ir.TyUsize, Val: 64},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "arena::alloc_bytes", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyArena}, &ir.ConstInt{Ty: ir.TyUsize, Val: 8}}}},
					&ir.Return{Val: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceMutU8}, Index: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyU8}},
				},
			},
		},
	}

	// 4. Out-of-bounds index -> KD8001 (oob)
	oobFn := &ir.Func{
		Name:   "ub_oob",
		Locals: []ir.Local{{ID: 0, Name: "s", Type: ir.TySliceMutU8}},
		Ret:    ir.TyU8,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.SliceMake{Len: &ir.ConstInt{Ty: ir.TyI64, Val: 4}, Ty: ir.TySliceMutU8}},
			&ir.Return{Val: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutU8}, Index: &ir.ConstInt{Ty: ir.TyI64, Val: 4}, Ty: ir.TyU8}},
		},
	}

	// 5. Div by zero -> KD8001 (div_zero)
	divZeroFn := &ir.Func{
		Name: "ub_div_zero",
		Ret:  ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Binary{Op: "/", Left: &ir.ConstInt{Ty: ir.TyI64, Val: 10}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyI64}},
		},
	}

	// 6. Shift overflow -> KD8001 (shift_overflow)
	shiftFn := &ir.Func{
		Name: "ub_shift",
		Ret:  ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Binary{Op: "<<", Left: &ir.ConstInt{Ty: ir.TyI64, Val: 1}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 64}, Ty: ir.TyI64}},
		},
	}

	// 7. Signed overflow -> KD8001 (signed_overflow)
	overflowFn := &ir.Func{
		Name: "ub_overflow",
		Ret:  ir.TyI64,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Binary{Op: "+", Left: &ir.ConstInt{Ty: ir.TyI64, Val: math.MaxInt64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1}, Ty: ir.TyI64}},
		},
	}

	// 8. Dangling arena slice escape -> KD8001 (dangling_arena)
	danglingFn := &ir.Func{
		Name: "ub_dangling",
		Locals: []ir.Local{
			{ID: 0, Name: "a", Type: ir.TyArena},
			{ID: 1, Name: "s", Type: ir.TySliceMutU8},
		},
		Ret: ir.TySliceMutU8,
		Body: []ir.Stmt{
			&ir.ArenaBlock{
				LocalID:  0,
				Capacity: &ir.ConstInt{Ty: ir.TyUsize, Val: 64},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyArena}, Len: &ir.ConstInt{Ty: ir.TyI64, Val: 8}, Ty: ir.TySliceMutU8}},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceMutU8}},
		},
	}

	// 9. Invalid enum discriminant -> KD8001 (invalid_discriminant)
	badEnumFn := &ir.Func{
		Name: "ub_bad_enum",
		Ret:  ir.Type{Kind: ir.TypeEnum, Name: "Color"},
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Cast{Src: &ir.ConstInt{Ty: ir.TyU8, Val: 99}, DstTy: ir.Type{Kind: ir.TypeEnum, Name: "Color"}}},
		},
	}

	// 10. Stacked-borrows-lite aliasing violation on /unsafe/raw -> KD8002 (aliasing_violation)
	aliasFn := &ir.Func{
		Name: "ub_alias",
		Locals: []ir.Local{
			{ID: 0, Name: "base", Type: ir.TySliceMutU8},
			{ID: 1, Name: "p1", Type: ir.TySliceMutU8},
			{ID: 2, Name: "p2", Type: ir.TySliceMutU8},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.SliceMake{Len: &ir.ConstInt{Ty: ir.TyI64, Val: 4}, Ty: ir.TySliceMutU8}},
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "raw::borrow_mut", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutU8}}}},
			&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "raw::borrow_mut", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TySliceMutU8}}}},
			// Write through parent p1 pops p2 from borrow stack!
			&ir.Eval{Expr: &ir.Call{FuncName: "raw::write", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TySliceMutU8}, &ir.ConstInt{Ty: ir.TyI64, Val: 7}}}},
			// Reading through popped child p2 MUST fail with KD8002!
			&ir.Return{Val: &ir.Call{FuncName: "raw::read", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TySliceMutU8}}}},
		},
	}

	mod.Funcs = []*ir.Func{cleanFn, uninitFn, uninitArenaFn, oobFn, divZeroFn, shiftFn, overflowFn, danglingFn, badEnumFn, aliasFn}

	// Clean check.
	res, err := verify.EvalMIRI(mod, "clean_add", []verify.MiriValue{
		{Kind: verify.MiriInt, Int: 20, Ty: ir.TyI64},
		{Kind: verify.MiriInt, Int: 22, Ty: ir.TyI64},
	}, verify.MiriConfig{})
	if err != nil || !res.OK || res.Value.Int != 42 {
		t.Fatalf("clean_add expected OK val=42, got err=%v res=%+v", err, res)
	}

	// Every UB & aliasing case must trigger its exact diagnostic code & kind!
	cases := []struct {
		fn       string
		wantCode string
		wantKind string
	}{
		{"ub_uninit", verify.DiagMIRIUB, "uninit"},
		{"ub_uninit_arena", verify.DiagMIRIUB, "uninit"},
		{"ub_oob", verify.DiagMIRIUB, "oob"},
		{"ub_div_zero", verify.DiagMIRIUB, "div_zero"},
		{"ub_shift", verify.DiagMIRIUB, "shift_overflow"},
		{"ub_overflow", verify.DiagMIRIUB, "signed_overflow"},
		{"ub_dangling", verify.DiagMIRIUB, "dangling_arena"},
		{"ub_bad_enum", verify.DiagMIRIUB, "invalid_discriminant"},
		{"ub_alias", verify.DiagMIRIAlias, "aliasing_violation"},
	}
	for _, tc := range cases {
		r, err := verify.EvalMIRI(mod, tc.fn, nil, verify.MiriConfig{})
		if err != nil {
			t.Fatalf("%s error: %v", tc.fn, err)
		}
		if r.OK || len(r.Violations) == 0 {
			t.Fatalf("%s expected violation [%s:%s], got OK", tc.fn, tc.wantCode, tc.wantKind)
		}
		v := r.Violations[0]
		if v.Code != tc.wantCode || v.Kind != tc.wantKind {
			t.Fatalf("%s got [%s:%s], want [%s:%s] (%s)", tc.fn, v.Code, v.Kind, tc.wantCode, tc.wantKind, v.Message)
		}
		t.Logf("%s caught cleanly: [%s:%s] %s", tc.fn, v.Code, v.Kind, v.Message)
	}
}
