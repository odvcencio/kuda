package c23_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
)

func mustAssert(cond ir.Expr, code uint64) ir.Stmt {
	return &ir.If{
		Cond: &ir.Unary{Op: "!", Operand: cond, Ty: ir.TyBool},
		Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: code}}},
	}
}

func i64U(v int64) uint64 { return uint64(v) }

func TestAtomicsCancelAndCPUCountInPar(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("phase11_atomics")
	mod.SourceFile = "phase11_atomics.kd"

	i64Ptr := ir.PtrOf(ir.TyI64, true)
	makeWorkerBranch := func(tokID, ctrID, iID, expID int) []ir.Stmt {
		ctrPtr := &ir.Unary{Op: "&mut", Operand: &ir.LocalGet{LocalID: ctrID, Ty: ir.TyI64}, Ty: i64Ptr}
		return []ir.Stmt{
			// 999 atomic increments.
			&ir.ForRange{
				ItemID: iID,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:    &ir.ConstInt{Ty: ir.TyUsize, Val: 999},
				Body: []ir.Stmt{
					&ir.Eval{Expr: &ir.Call{FuncName: "atomic::add_i64", Args: []ir.Expr{ctrPtr, &ir.ConstInt{Ty: ir.TyI64, Val: 1}}, Ty: ir.TyI64}},
				},
			},
			// Final +1 via CAS loop.
			&ir.LocalSet{LocalID: expID, Val: &ir.Call{FuncName: "atomic::load_i64", Args: []ir.Expr{ctrPtr}, Ty: ir.TyI64}},
			&ir.While{
				Cond: &ir.Unary{
					Op: "!",
					Operand: &ir.Call{
						FuncName: "atomic::cas_i64",
						Args: []ir.Expr{
							ctrPtr,
							&ir.LocalGet{LocalID: expID, Ty: ir.TyI64},
							&ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: expID, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1}, Ty: ir.TyI64},
						},
						Ty: ir.TyBool,
					},
					Ty: ir.TyBool,
				},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: expID, Val: &ir.Call{FuncName: "atomic::load_i64", Args: []ir.Expr{ctrPtr}, Ty: ir.TyI64}},
				},
			},
			&ir.Eval{Expr: &ir.Call{FuncName: "cancel::trigger", Args: []ir.Expr{&ir.LocalGet{LocalID: tokID, Ty: ir.TyU64}}, Ty: ir.TyVoid}},
		}
	}

	ctrPtr := &ir.Unary{Op: "&mut", Operand: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Ty: i64Ptr}
	mainFn := &ir.Func{
		Name:        "main",
		ExportName:  "main",
		Pub:         true,
		Targets:     ir.TargetC23,
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 0, Name: "counter", Type: ir.TyI64, Mutable: true},
			{ID: 1, Name: "tok", Type: ir.TyU64},
			{ID: 2, Name: "ncpu", Type: ir.TyUsize},
			{ID: 3, Name: "i0", Type: ir.TyUsize, Mutable: true},
			{ID: 4, Name: "i1", Type: ir.TyUsize, Mutable: true},
			{ID: 5, Name: "i2", Type: ir.TyUsize, Mutable: true},
			{ID: 6, Name: "i3", Type: ir.TyUsize, Mutable: true},
			{ID: 7, Name: "e0", Type: ir.TyI64, Mutable: true},
			{ID: 8, Name: "e1", Type: ir.TyI64, Mutable: true},
			{ID: 9, Name: "e2", Type: ir.TyI64, Mutable: true},
			{ID: 10, Name: "e3", Type: ir.TyI64, Mutable: true},
			{ID: 11, Name: "old", Type: ir.TyI64},
			{ID: 12, Name: "seen_cancel", Type: ir.TyBool, Mutable: true},
			{ID: 13, Name: "stop_tok", Type: ir.TyU64},
		},
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{FuncName: "atomic::store_i64", Args: []ir.Expr{ctrPtr, &ir.ConstInt{Ty: ir.TyI64, Val: 0}}, Ty: ir.TyVoid}},
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "cancel::token", Ty: ir.TyU64}},
			&ir.LocalSet{LocalID: 13, Val: &ir.Call{FuncName: "cancel::token", Ty: ir.TyU64}},
			&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "os::cpu_count", Ty: ir.TyUsize}},
			mustAssert(&ir.Binary{Op: ">=", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyBool}, 1),
			mustAssert(&ir.Unary{Op: "!", Operand: &ir.Call{FuncName: "cancel::is_cancelled", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyU64}}, Ty: ir.TyBool}, Ty: ir.TyBool}, 2),

			// 4 concurrent branches atomically incrementing counter to exactly 4,000.
			&ir.ParBlock{
				Branches: [][]ir.Stmt{
					makeWorkerBranch(1, 0, 3, 7),
					makeWorkerBranch(1, 0, 4, 8),
					makeWorkerBranch(1, 0, 5, 9),
					makeWorkerBranch(1, 0, 6, 10),
				},
			},
			&ir.Eval{Expr: &ir.Call{FuncName: "atomic::fence", Ty: ir.TyVoid}},
			mustAssert(&ir.Call{FuncName: "cancel::is_cancelled", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyU64}}, Ty: ir.TyBool}, 3),
			mustAssert(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "atomic::load_i64", Args: []ir.Expr{ctrPtr}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 4000}, Ty: ir.TyBool}, 4),

			// Test sub_i64 & xchg_i64.
			mustAssert(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "atomic::sub_i64", Args: []ir.Expr{ctrPtr, &ir.ConstInt{Ty: ir.TyI64, Val: 500}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 4000}, Ty: ir.TyBool}, 5),
			&ir.LocalSet{LocalID: 11, Val: &ir.Call{FuncName: "atomic::xchg_i64", Args: []ir.Expr{ctrPtr, &ir.ConstInt{Ty: ir.TyI64, Val: 77}}, Ty: ir.TyI64}},
			mustAssert(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 11, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 3500}, Ty: ir.TyBool}, 6),
			mustAssert(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "atomic::load_i64", Args: []ir.Expr{ctrPtr}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 77}, Ty: ir.TyBool}, 7),

			// Cancellation stopping a second worker cleanly.
			&ir.ParBlock{
				Branches: [][]ir.Stmt{
					{
						&ir.While{
							Cond: &ir.Unary{Op: "!", Operand: &ir.Call{FuncName: "cancel::is_cancelled", Args: []ir.Expr{&ir.LocalGet{LocalID: 13, Ty: ir.TyU64}}, Ty: ir.TyBool}, Ty: ir.TyBool},
							Body: []ir.Stmt{},
						},
						&ir.LocalSet{LocalID: 12, Val: &ir.ConstBool{Val: true}},
					},
					{
						&ir.Eval{Expr: &ir.Call{FuncName: "cancel::trigger", Args: []ir.Expr{&ir.LocalGet{LocalID: 13, Ty: ir.TyU64}}, Ty: ir.TyVoid}},
					},
				},
			},
			mustAssert(&ir.LocalGet{LocalID: 12, Ty: ir.TyBool}, 8),

			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "ATOMICS_OK cpus={}"}, &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	mod.Funcs = []*ir.Func{mainFn}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rr, err := c23.Run(ctx, mod, c23.BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run failed: %v\nC:\n%s", err, csrc)
	}
	if rr.ExitCode != 0 || !strings.HasPrefix(rr.Stdout, "ATOMICS_OK cpus=") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !strings.Contains(rr.Build.CSource, "KD_NEED_ATOMICS") {
		t.Fatalf("expected KD_NEED_ATOMICS in emitted C")
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true")
	}
	t.Logf("phase11_atomics: static_elf=%d B compile=%s run=%s zero_alloc=%v out=%q",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc, strings.TrimSpace(rr.Stdout))
}

func TestAltTimeoutDeadlineArm(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("phase11_alt_timeout")
	mod.SourceFile = "phase11_alt_timeout.kd"
	chTy := ir.ChanOf(ir.TyI64)

	mainFn := &ir.Func{
		Name:        "main",
		ExportName:  "main",
		Pub:         true,
		Targets:     ir.TargetC23,
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 0, Name: "ch", Type: chTy},
			{ID: 1, Name: "v", Type: ir.TyI64},
			{ID: 2, Name: "hit", Type: ir.TyI32},
			{ID: 3, Name: "t0", Type: ir.TyDuration},
			{ID: 4, Name: "elapsed", Type: ir.TyDuration},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyUsize, Val: 4}, Ty: chTy}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "clock::mono_ns", Ty: ir.TyDuration}},
			&ir.AltBlock{
				Arms: []ir.AltArm{
					{
						IsRecv:  true,
						BindID:  1,
						Channel: &ir.LocalGet{LocalID: 0, Ty: chTy},
						Body:    []ir.Stmt{&ir.LocalSet{LocalID: 2, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 99}}},
					},
					{
						Channel: &ir.Call{
							FuncName: "timeout",
							Args:     []ir.Expr{&ir.ConstInt{Ty: ir.TyDuration, Val: 15_000_000}},
							Ty:       ir.TyDuration,
						},
						Body: []ir.Stmt{&ir.LocalSet{LocalID: 2, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 7}}},
					},
				},
			},
			&ir.LocalSet{LocalID: 4, Val: &ir.Binary{Op: "-", Left: &ir.Call{FuncName: "clock::mono_ns", Ty: ir.TyDuration}, Right: &ir.LocalGet{LocalID: 3, Ty: ir.TyDuration}, Ty: ir.TyDuration}},
			mustAssert(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 7}, Ty: ir.TyBool}, 1),
			mustAssert(&ir.Binary{Op: ">=", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyDuration}, Right: &ir.ConstInt{Ty: ir.TyDuration, Val: 10_000_000}, Ty: ir.TyBool}, 2),
			mustAssert(&ir.Binary{Op: "<=", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyDuration}, Right: &ir.ConstInt{Ty: ir.TyDuration, Val: 500_000_000}, Ty: ir.TyBool}, 3),
			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "TIMEOUT_OK elapsed_ns={}"}, &ir.LocalGet{LocalID: 4, Ty: ir.TyDuration}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	mod.Funcs = []*ir.Func{mainFn}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rr, err := c23.Run(ctx, mod, c23.BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rr.ExitCode != 0 || !strings.HasPrefix(rr.Stdout, "TIMEOUT_OK elapsed_ns=") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true")
	}
	t.Logf("phase11_alt_timeout: static_elf=%d B compile=%s run=%s zero_alloc=%v out=%q",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Millisecond), rr.Build.AllZeroAlloc, strings.TrimSpace(rr.Stdout))
}

func buildMmapBudgetModule(mmapFile, writeFile string) *ir.Module {
	mod := ir.NewModule("phase11_mmap_budget")
	mod.SourceFile = "phase11_mmap_budget.kd"
	resSliceU8 := ir.ResultOf(ir.TySliceU8, nil)
	resUsize := ir.ResultOf(ir.TyUsize, nil)

	// Function carrying @budget(disk_write=16) attribute — fails closed on 20B write and restores outer budget!
	cappedWriteFn := &ir.Func{
		Name:    "attr_capped_write",
		Pub:     true,
		Targets: ir.TargetC23,
		Attrs:   []string{"budget(arena=4096,threads=1,disk_write=16)"},
		Params:  []ir.Local{{ID: 0, Name: "path", Type: ir.TyStr, IsParam: true}},
		Ret:     ir.TyI32,
		Locals:  []ir.Local{{ID: 1, Name: "wr", Type: resUsize}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "fs::write_file", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: ir.TyStr},
				&ir.Call{FuncName: "str.as_bytes", Args: []ir.Expr{&ir.ConstStr{Val: "01234567890123456789"}}, Ty: ir.TySliceU8},
			}, Ty: resUsize}},
			&ir.Return{Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 1, Ty: resUsize}, Field: "err", Ty: ir.TyI32}},
		},
	}

	mainFn := &ir.Func{
		Name:        "main",
		ExportName:  "main",
		Pub:         true,
		Targets:     ir.TargetC23,
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 0, Name: "mm", Type: resSliceU8},
			{ID: 1, Name: "view", Type: ir.TySliceU8},
			{ID: 2, Name: "s", Type: ir.TyStr},
			{ID: 3, Name: "rss", Type: ir.TyBytes},
			{ID: 4, Name: "wr", Type: resUsize},
			{ID: 5, Name: "written", Type: ir.TyBytes},
		},
		Body: []ir.Stmt{
			// 1. Zero-copy fs::mmap_ro + fs::munmap.
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "fs::mmap_ro", Args: []ir.Expr{&ir.ConstStr{Val: mmapFile}}, Ty: resSliceU8}},
			mustAssert(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 0, Ty: resSliceU8}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, 1),
			&ir.LocalSet{LocalID: 1, Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 0, Ty: resSliceU8}, Field: "val", Ty: ir.TySliceU8}},
			&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "str::from_bytes", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TySliceU8}}, Ty: ir.TyStr}},
			mustAssert(&ir.Call{FuncName: "str::eq", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyStr}, &ir.ConstStr{Val: "MMAP_ZERO_COPY_PAYLOAD"}}, Ty: ir.TyBool}, 2),
			&ir.Eval{Expr: &ir.Call{FuncName: "fs::munmap", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TySliceU8}}, Ty: ir.TyVoid}},

			// 2. Host RSS telemetry > 0.
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "mem::rss_bytes", Ty: ir.TyBytes}},
			mustAssert(&ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyBytes}, Right: &ir.ConstInt{Ty: ir.TyBytes, Val: 0}, Ty: ir.TyBool}, 3),

			// 3. Runtime disk-write budget: set 32B -> 20B succeeds -> next 20B fails closed with ENOSPC (28).
			&ir.Eval{Expr: &ir.Call{FuncName: "disk::set_write_budget", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyBytes, Val: 32}}, Ty: ir.TyVoid}},
			&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "fs::write_file", Args: []ir.Expr{
				&ir.ConstStr{Val: writeFile},
				&ir.Call{FuncName: "str.as_bytes", Args: []ir.Expr{&ir.ConstStr{Val: "01234567890123456789"}}, Ty: ir.TySliceU8},
			}, Ty: resUsize}},
			mustAssert(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 4, Ty: resUsize}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, 4),
			&ir.LocalSet{LocalID: 5, Val: &ir.Call{FuncName: "disk::bytes_written", Ty: ir.TyBytes}},
			mustAssert(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 5, Ty: ir.TyBytes}, Right: &ir.ConstInt{Ty: ir.TyBytes, Val: 20}, Ty: ir.TyBool}, 5),

			&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "fs::write_file", Args: []ir.Expr{
				&ir.ConstStr{Val: writeFile},
				&ir.Call{FuncName: "str.as_bytes", Args: []ir.Expr{&ir.ConstStr{Val: "ABCDEFGHIJABCDEFGHIJ"}}, Ty: ir.TySliceU8},
			}, Ty: resUsize}},
			mustAssert(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 4, Ty: resUsize}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 28}, Ty: ir.TyBool}, 6),
			// Function attribute @budget(disk_write=16) fails closed with ENOSPC (28) too.
			mustAssert(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "attr_capped_write", Args: []ir.Expr{&ir.ConstStr{Val: writeFile}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 28}, Ty: ir.TyBool}, 7),
			// Confirm bytes_written stayed at 20 (neither denied write touched disk).
			mustAssert(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "disk::bytes_written", Ty: ir.TyBytes}, Right: &ir.ConstInt{Ty: ir.TyBytes, Val: 20}, Ty: ir.TyBool}, 8),

			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "MMAP_BUDGET_OK rss={} written={}"}, &ir.LocalGet{LocalID: 3, Ty: ir.TyBytes}, &ir.LocalGet{LocalID: 5, Ty: ir.TyBytes}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: i64U(0)}},
		},
	}

	mod.Funcs = []*ir.Func{cappedWriteFn, mainFn}
	return mod
}

func TestMmapRORSSAndDiskWriteBudgetEnforcement(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	tmpDir := t.TempDir()
	mmapFile := filepath.Join(tmpDir, "mapped.txt")
	writeFile := filepath.Join(tmpDir, "capped.txt")
	if err := os.WriteFile(mmapFile, []byte("MMAP_ZERO_COPY_PAYLOAD"), 0o644); err != nil {
		t.Fatalf("write mapped.txt: %v", err)
	}

	mod := buildMmapBudgetModule(mmapFile, writeFile)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	rr, err := c23.Run(ctx, mod, c23.BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run failed: %v\nC:\n%s", err, csrc)
	}
	if rr.ExitCode != 0 || !strings.HasPrefix(rr.Stdout, "MMAP_BUDGET_OK rss=") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	for _, want := range []string{"KD_NEED_MMAP", "KD_NEED_BUDGET", "KD_NEED_OS_IO"} {
		if !strings.Contains(rr.Build.CSource, want) {
			t.Fatalf("expected %q in emitted C", want)
		}
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true")
	}
	// Confirm denied write did not overwrite the 20B file.
	got, err := os.ReadFile(writeFile)
	if err != nil || string(got) != "01234567890123456789" {
		t.Fatalf("capped.txt=%q err=%v, want untouched 20B payload", string(got), err)
	}
	t.Logf("phase11_mmap_budget: static_elf=%d B compile=%s run=%s zero_alloc=%v out=%q",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc, strings.TrimSpace(rr.Stdout))
}

func TestPhase11CrossPlatformAndHelloCell(t *testing.T) {
	info := c23.DetectToolchains()
	if info.Zig != "" {
		// Combine atomics, cancel, os::cpu_count, mmap_ro, munmap, mem::rss_bytes, disk budget, and fs::write_file!
		mod := buildMmapBudgetModule("in.bin", "out.bin")
		mainFn := mod.FuncByName("main")
		mainFn.Locals = append(mainFn.Locals,
			ir.Local{ID: 6, Name: "ctr", Type: ir.TyI64, Mutable: true},
			ir.Local{ID: 7, Name: "tok", Type: ir.TyU64},
			ir.Local{ID: 8, Name: "cpus", Type: ir.TyUsize},
		)
		ptr := &ir.Unary{Op: "&mut", Operand: &ir.LocalGet{LocalID: 6, Ty: ir.TyI64}, Ty: ir.PtrOf(ir.TyI64, true)}
		mainFn.Body = append([]ir.Stmt{
			&ir.LocalSet{LocalID: 7, Val: &ir.Call{FuncName: "cancel::token", Ty: ir.TyU64}},
			&ir.Eval{Expr: &ir.Call{FuncName: "cancel::trigger", Args: []ir.Expr{&ir.LocalGet{LocalID: 7, Ty: ir.TyU64}}, Ty: ir.TyVoid}},
			&ir.Eval{Expr: &ir.Call{FuncName: "atomic::add_i64", Args: []ir.Expr{ptr, &ir.ConstInt{Ty: ir.TyI64, Val: 1}}, Ty: ir.TyI64}},
			&ir.LocalSet{LocalID: 8, Val: &ir.Call{FuncName: "os::cpu_count", Ty: ir.TyUsize}},
		}, mainFn.Body...)

		tmpDir := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		for _, plat := range []c23.Platform{
			{OS: "linux", Arch: "arm64"},
			{OS: "darwin", Arch: "arm64"},
			{OS: "windows", Arch: "amd64"},
		} {
			outPath := filepath.Join(tmpDir, "p11_"+plat.OS+"_"+plat.Arch+plat.ExeSuffix())
			res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
				Platform:   plat,
				Compiler:   c23.CompilerZig,
				OutputPath: outPath,
				Static:     true,
			})
			if err != nil {
				t.Fatalf("BuildNative(phase11, %s) failed: %v", plat, err)
			}
			bin, _ := os.ReadFile(outPath)
			audit, err := attest.AuditBinaryAuto(bin)
			if err != nil || !audit.OK {
				t.Fatalf("AuditBinaryAuto(phase11, %s): err=%v audit=%+v", plat, err, audit)
			}
			t.Logf("phase11 %-13s: kind=%s size=%d B compile=%s", plat, audit.Kind, res.SizeBytes, res.Duration.Round(time.Millisecond))
		}
	}

	if info.FTLC != "" {
		helloMod := loadHelloCell(t)
		emitted, err := c23.Emit(helloMod, c23.DefaultOptions())
		if err != nil {
			t.Fatalf("Emit(hello_cell.kd): %v", err)
		}
		for _, forbidden := range []string{"KD_NEED_ATOMICS", "KD_NEED_MMAP", "KD_NEED_BUDGET", "KD_NEED_OS_IO", "KD_NEED_PLAN9_NS", "KD_NEED_STR_OPS", "KD_NEED_ARENA_OPS", "KUDA_NEED_CONCURRENCY"} {
			if strings.Contains(emitted.Source, forbidden) {
				t.Fatalf("hello_cell.kd must NOT emit %q", forbidden)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := c23.BuildNative(ctx, helloMod, c23.NativeBuildOptions{
			Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
			Compiler:   c23.CompilerFTLC,
			OutputPath: filepath.Join(t.TempDir(), "hello_cell"),
			EmitFacts:  true,
			Static:     true,
		})
		if err != nil || res.SizeBytes != 1280 || !res.ZeroAlloc {
			t.Fatalf("hello_cell.kd regression: err=%v size=%d zero_alloc=%v", err, res.SizeBytes, res.ZeroAlloc)
		}
		t.Logf("hello_cell.kd: size=%d B zero_alloc=%v phase11_runtimes=none", res.SizeBytes, res.ZeroAlloc)
	}
}
