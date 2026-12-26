package verify_test

import (
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func TestVerifyConcurrencyProducerConsumerBoundedChan(t *testing.T) {
	// Safe producer/consumer over bounded chan(4): producer sends 4 items, consumer receives 4 items.
	mod := ir.NewModule("safe_prod_cons")
	fn := &ir.Func{
		Name: "prod_cons",
		Locals: []ir.Local{
			{ID: 0, Name: "ch", RawName: "ch", Type: ir.Type{Kind: ir.TypeChan}},
			{ID: 1, Name: "i", RawName: "i", Type: ir.TyI64},
			{ID: 2, Name: "j", RawName: "j", Type: ir.TyI64},
			{ID: 3, Name: "v", RawName: "v", Type: ir.TyI64},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{
				LocalID: 0,
				Val: &ir.ChanMake{
					Cap: &ir.ConstInt{Ty: ir.TyI64, Val: 4},
					Ty:  ir.Type{Kind: ir.TypeChan},
				},
			},
			&ir.ParBlock{
				Branches: [][]ir.Stmt{
					{
						&ir.ForRange{
							ItemID: 1,
							Start:  &ir.ConstInt{Ty: ir.TyI64, Val: 0},
							End:    &ir.ConstInt{Ty: ir.TyI64, Val: 4},
							Body: []ir.Stmt{
								&ir.SendStmt{
									Channel: &ir.LocalGet{LocalID: 0, Ty: ir.Type{Kind: ir.TypeChan}},
									Val:     &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
								},
							},
						},
					},
					{
						&ir.ForRange{
							ItemID: 2,
							Start:  &ir.ConstInt{Ty: ir.TyI64, Val: 0},
							End:    &ir.ConstInt{Ty: ir.TyI64, Val: 4},
							Body: []ir.Stmt{
								&ir.LocalSet{
									LocalID: 3,
									Val:     &ir.RecvExpr{Channel: &ir.LocalGet{LocalID: 0, Ty: ir.Type{Kind: ir.TypeChan}}, Ty: ir.TyI64},
								},
							},
						},
					},
				},
			},
		},
	}
	mod.Funcs = append(mod.Funcs, fn)

	rep := verify.VerifyConcurrency(mod)
	if !rep.DeadlockFree {
		t.Fatalf("expected safe producer/consumer to be DeadlockFree, got:\n%s", rep.Format())
	}
	if len(rep.Functions) != 1 || rep.Functions[0].StatesExplored == 0 || !rep.Functions[0].Exhausted {
		t.Fatalf("unexpected concurrency report: %+v", rep)
	}
	if len(rep.Functions[0].Channels) != 1 {
		t.Fatalf("expected 1 channel stat, got %+v", rep.Functions[0].Channels)
	}
	cs := rep.Functions[0].Channels[0]
	if cs.Capacity != 4 || cs.MaxOccupancy > 4 || cs.MaxOccupancy == 0 || !cs.BoundedOK {
		t.Fatalf("unexpected channel occupancy stats: %+v", cs)
	}
	t.Logf("prod_cons PROVEN deadlock-free: states=%d edges=%d max_occ=%d/%d",
		rep.Functions[0].StatesExplored, rep.Functions[0].EdgesExplored, cs.MaxOccupancy, cs.Capacity)
}

func TestVerifyConcurrencyABBADeadlockWitness(t *testing.T) {
	// Seeded AB/BA circular wait on two unbuffered channels chan(0):
	// branch 0: send(c1); recv(c2)
	// branch 1: send(c2); recv(c1)
	mod := ir.NewModule("abba_deadlock")
	fn := &ir.Func{
		Name: "deadlock_pair",
		Locals: []ir.Local{
			{ID: 0, Name: "c1", RawName: "c1", Type: ir.Type{Kind: ir.TypeChan}},
			{ID: 1, Name: "c2", RawName: "c2", Type: ir.Type{Kind: ir.TypeChan}},
			{ID: 2, Name: "x", RawName: "x", Type: ir.TyI64},
			{ID: 3, Name: "y", RawName: "y", Type: ir.TyI64},
		},
		Ret: ir.TyVoid,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.Type{Kind: ir.TypeChan}}},
			&ir.LocalSet{LocalID: 1, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.Type{Kind: ir.TypeChan}}},
			&ir.ParBlock{
				Branches: [][]ir.Stmt{
					{
						&ir.SendStmt{Channel: &ir.LocalGet{LocalID: 0}, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 1}},
						&ir.LocalSet{LocalID: 2, Val: &ir.RecvExpr{Channel: &ir.LocalGet{LocalID: 1}, Ty: ir.TyI64}},
					},
					{
						&ir.SendStmt{Channel: &ir.LocalGet{LocalID: 1}, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 2}},
						&ir.LocalSet{LocalID: 3, Val: &ir.RecvExpr{Channel: &ir.LocalGet{LocalID: 0}, Ty: ir.TyI64}},
					},
				},
			},
		},
	}
	mod.Funcs = append(mod.Funcs, fn)

	rep := verify.VerifyConcurrency(mod)
	if rep.DeadlockFree {
		t.Fatalf("expected AB/BA unbuffered deadlock to be caught, got:\n%s", rep.Format())
	}
	if len(rep.Functions) != 1 || len(rep.Functions[0].DeadlockTrace) == 0 {
		t.Fatalf("expected minimal deadlock trace witness, got %+v", rep)
	}
	t.Logf("AB/BA deadlock caught cleanly:\n%s", rep.Format())
}

func TestVerifyConcurrencyAltDefaultAndTimeoutBreakDeadlock(t *testing.T) {
	for _, tc := range []struct {
		name string
		arm  ir.AltArm
	}{
		{
			name: "default_arm",
			arm:  ir.AltArm{IsDefault: true},
		},
		{
			name: "timeout_arm",
			arm:  ir.AltArm{Channel: &ir.Call{FuncName: "timeout", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyI64, Val: 100}}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := ir.NewModule("alt_escape_" + tc.name)
			fn := &ir.Func{
				Name: "alt_pair",
				Locals: []ir.Local{
					{ID: 0, Name: "c1", RawName: "c1", Type: ir.Type{Kind: ir.TypeChan}},
					{ID: 1, Name: "c2", RawName: "c2", Type: ir.Type{Kind: ir.TypeChan}},
				},
				Ret: ir.TyVoid,
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 0, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.Type{Kind: ir.TypeChan}}},
					&ir.LocalSet{LocalID: 1, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.Type{Kind: ir.TypeChan}}},
					&ir.ParBlock{
						Branches: [][]ir.Stmt{
							{
								&ir.AltBlock{
									Arms: []ir.AltArm{
										{IsSend: true, Channel: &ir.LocalGet{LocalID: 0}, SendVal: &ir.ConstInt{Ty: ir.TyI64, Val: 1}},
										tc.arm,
									},
								},
							},
							{
								&ir.AltBlock{
									Arms: []ir.AltArm{
										{IsSend: true, Channel: &ir.LocalGet{LocalID: 1}, SendVal: &ir.ConstInt{Ty: ir.TyI64, Val: 2}},
										tc.arm,
									},
								},
							},
						},
					},
				},
			}
			mod.Funcs = append(mod.Funcs, fn)
			rep := verify.VerifyConcurrency(mod)
			if !rep.DeadlockFree {
				t.Fatalf("expected %s to break deadlock, got:\n%s", tc.name, rep.Format())
			}
		})
	}
}

func TestVerifyResourceBudgetsCallGraphArenaThreadsDiskAndLeaks(t *testing.T) {
	// Helper callee uses 16KiB arena.
	callee := &ir.Func{
		Name: "helper_16k",
		Ret:  ir.TyVoid,
		Body: []ir.Stmt{
			&ir.ArenaBlock{
				Name:     "inner",
				Capacity: &ir.ConstInt{Ty: ir.TyUsize, Val: 16 * 1024},
			},
		},
	}

	// Caller opens 32KiB arena and calls helper_16k -> exact call-graph peak = 48KiB!
	// Also runs a 2-branch par block -> MaxThreads = 2.
	makeCaller := func(budgetAttr string) *ir.Func {
		return &ir.Func{
			Name:  "caller",
			Attrs: []string{budgetAttr},
			Ret:   ir.TyVoid,
			Body: []ir.Stmt{
				&ir.ArenaBlock{
					Name:     "outer",
					Capacity: &ir.ConstInt{Ty: ir.TyUsize, Val: 32 * 1024},
					Body: []ir.Stmt{
						&ir.Eval{Expr: &ir.Call{FuncName: "helper_16k", Ty: ir.TyVoid}},
					},
				},
				&ir.ParBlock{Branches: [][]ir.Stmt{{}, {}}},
			},
		}
	}

	// 1. PASS under @budget(arena=64KiB, threads=4)
	passMod := ir.NewModule("budget_pass")
	passMod.Funcs = []*ir.Func{callee, makeCaller("budget(arena=64KiB,threads=4)")}
	passRep := verify.VerifyResourceBudgets(passMod)
	if !passRep.OK {
		t.Fatalf("expected 48KiB/2thr to PASS under @budget(64KiB, 4), got:\n%s", passRep.Format())
	}
	if passRep.PeakArenaBytes != 48*1024 || passRep.MaxThreads != 2 {
		t.Fatalf("expected exact PeakArenaBytes=49152 MaxThreads=2, got arena=%d threads=%d",
			passRep.PeakArenaBytes, passRep.MaxThreads)
	}

	// 2. FAIL under @budget(arena=32KiB, threads=1)
	failMod := ir.NewModule("budget_fail")
	failMod.Funcs = []*ir.Func{callee, makeCaller("budget(arena=32KiB,threads=1)")}
	failRep := verify.VerifyResourceBudgets(failMod)
	if failRep.OK || len(failRep.Violations) != 2 {
		t.Fatalf("expected 2 violations (arena + threads), got:\n%s", failRep.Format())
	}

	// 3. Uncapped disk write + mmap_leak + fd_leak all caught; cycle safe!
	leakMod := ir.NewModule("budget_leaks")
	leakMod.Funcs = []*ir.Func{
		{
			Name: "cyc_a",
			Ret:  ir.TyVoid,
			Body: []ir.Stmt{
				&ir.ArenaBlock{Capacity: &ir.ConstInt{Val: 4096}, Body: []ir.Stmt{
					&ir.Eval{Expr: &ir.Call{FuncName: "cyc_b"}},
				}},
			},
		},
		{
			Name: "cyc_b",
			Ret:  ir.TyVoid,
			Body: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "cyc_a"}},
			},
		},
		{
			Name: "leaky_writer",
			Locals: []ir.Local{
				{ID: 0, Name: "fd", Type: ir.TyFid},
			},
			Ret: ir.TyVoid,
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "plan9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/fs/a"}}}},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::mmap_ro", Args: []ir.Expr{&ir.ConstStr{Val: "/fs/a"}}}},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::write_file", Args: []ir.Expr{&ir.ConstStr{Val: "/fs/b"}}}},
			},
		},
	}
	leakRep := verify.VerifyResourceBudgets(leakMod)
	if leakRep.OK || len(leakRep.Violations) < 3 {
		t.Fatalf("expected disk_write + mmap_leak + fd_leak violations, got:\n%s", leakRep.Format())
	}

	// 4. Deferred cleanup (`defer fs::munmap(...)` + `defer plan9::clunk(fd)`) must report 0 leaks.
	deferCleanMod := ir.NewModule("budget_defer_clean")
	deferCleanMod.Funcs = []*ir.Func{
		{
			Name: "clean_defer_reader",
			Locals: []ir.Local{
				{ID: 0, Name: "fd", Type: ir.TyFid},
				{ID: 1, Name: "view", Type: ir.TySliceU8},
			},
			Ret: ir.TyVoid,
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "plan9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/fs/a"}}}},
				&ir.Defer{Body: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "plan9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}}}}},
				&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "fs::mmap_ro", Args: []ir.Expr{&ir.ConstStr{Val: "/fs/a"}}}},
				&ir.Defer{Body: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "fs::munmap", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TySliceU8}}}}}},
			},
		},
	}
	deferRep := verify.VerifyResourceBudgets(deferCleanMod)
	if !deferRep.OK || len(deferRep.Violations) != 0 {
		t.Fatalf("expected deferred munmap/clunk to have 0 leaks, got:\n%s", deferRep.Format())
	}

	t.Logf("Resource budget pass=%dB/%dthr; leak report:\n%s",
		passRep.PeakArenaBytes, passRep.MaxThreads, leakRep.Format())
}
