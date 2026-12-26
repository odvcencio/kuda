package c23

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func strEqExpr(a, b ir.Expr) ir.Expr {
	return &ir.Call{FuncName: "str::eq", Args: []ir.Expr{a, b}, Ty: ir.TyBool}
}

func assertStmt(cond ir.Expr, code uint64) ir.Stmt {
	return &ir.If{
		Cond: &ir.Unary{Op: "!", Operand: cond, Ty: ir.TyBool},
		Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: code}}},
	}
}

func p9WriteStrHelper(fidID int, data string) []ir.Stmt {
	return []ir.Stmt{
		assertStmt(&ir.Binary{
			Op:    "==",
			Left:  &ir.Call{FuncName: "p9::write", Args: []ir.Expr{&ir.LocalGet{LocalID: fidID, Ty: ir.TyFid}, &ir.ConstStr{Val: data}}, Ty: ir.TyI64},
			Right: &ir.ConstInt{Ty: ir.TyI64, Val: uint64(len(data))},
			Ty:    ir.TyBool,
		}, 90),
	}
}

// TestPlan9RforkNamespaceIsolation exercises real zero-alloc stack-snapshotted `rfork`,
// `mount`, `p9::open/read/write/stat/walk/ctl/clunk`, mode enforcement, missing paths,
// and automatic namespace restoration across normal block exit, early `return`, `defer`,
// and `fail`.
func TestPlan9RforkNamespaceIsolation(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("plan9_rfork_iso")
	mod.SourceFile = "plan9_rfork_iso.kd"
	resI32 := ir.ResultOf(ir.TyI32, nil)

	mod.Globals = []*ir.Global{
		{ID: 0, Name: "defer_seen_len", Type: ir.TyI64, InitU64: 0},
	}

	// Helper 1: returns early inside rfork after shadowing /etc/cfg with memfs:/ret_shadow;
	// defer runs BEFORE _kd_ns_cur restoration and observes the shadowed file length (6).
	earlyReturnFn := &ir.Func{
		Name:    "shadow_then_return",
		Pub:     true,
		Targets: ir.TargetC23,
		Ret:     ir.TyI64,
		Locals: []ir.Local{
			{ID: 0, Name: "f", Type: ir.TyFid},
			{ID: 1, Name: "buf", Type: ir.ArrayOf(ir.TyU8, 32)},
			{ID: 2, Name: "n", Type: ir.TyI64},
			{ID: 3, Name: "df", Type: ir.TyFid},
		},
		Body: []ir.Stmt{
			&ir.RforkBlock{
				Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1},
				Body: []ir.Stmt{
					&ir.MountStmt{
						Source: &ir.ConstStr{Val: "memfs:/ret_shadow"},
						Target: &ir.ConstStr{Val: "/etc/cfg"},
						Flags:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
					},
					&ir.Defer{Body: []ir.Stmt{
						&ir.LocalSet{
							LocalID: 3,
							Val: &ir.Call{
								FuncName: "p9::open",
								Args:     []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/app"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
								Ty:       ir.TyFid,
							},
						},
						&ir.GlobalSet{
							GlobalID: 0,
							Val:      &ir.Call{FuncName: "p9::stat", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyFid}}, Ty: ir.TyI64},
						},
						&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
					}},
					&ir.LocalSet{
						LocalID: 0,
						Val: &ir.Call{
							FuncName: "p9::open",
							Args:     []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/app"}, &ir.ConstInt{Ty: ir.TyU64, Val: 3}},
							Ty:       ir.TyFid,
						},
					},
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::write", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.ConstStr{Val: "ret-v3"}}, Ty: ir.TyI64}},
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
					&ir.LocalSet{
						LocalID: 0,
						Val: &ir.Call{
							FuncName: "p9::open",
							Args:     []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/app"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
							Ty:       ir.TyFid,
						},
					},
					&ir.LocalSet{
						LocalID: 2,
						Val: &ir.Call{
							FuncName: "p9::read",
							Args:     []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.LocalGet{LocalID: 1, Ty: ir.ArrayOf(ir.TyU8, 32)}},
							Ty:       ir.TyI64,
						},
					},
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
					&ir.Return{Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}},
				},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI64, Val: int64ToU64(-1)}},
		},
	}

	// Helper 2: fails inside rfork after shadowing /etc/cfg with memfs:/fail_shadow.
	shadowFailFn := &ir.Func{
		Name:    "shadow_then_fail",
		Pub:     true,
		Targets: ir.TargetC23,
		Ret:     resI32,
		Body: []ir.Stmt{
			&ir.RforkBlock{
				Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1},
				Body: []ir.Stmt{
					&ir.MountStmt{
						Source: &ir.ConstStr{Val: "memfs:/fail_shadow"},
						Target: &ir.ConstStr{Val: "/etc/cfg"},
						Flags:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
					},
					&ir.Fail{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 17}},
				},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	bufTy := ir.ArrayOf(ir.TyU8, 32)
	mainFn := &ir.Func{
		Name:        "main",
		ExportName:  "main",
		Pub:         true,
		Targets:     ir.TargetC23,
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 0, Name: "f", Type: ir.TyFid},
			{ID: 1, Name: "dir", Type: ir.TyFid},
			{ID: 2, Name: "buf", Type: bufTy},
			{ID: 3, Name: "n", Type: ir.TyI64},
			{ID: 4, Name: "st", Type: ir.TyI64},
			{ID: 5, Name: "sview", Type: ir.TyStr},
			{ID: 6, Name: "rf", Type: resI32},
		},
		Body: []ir.Stmt{
			// Mount outer v1 at /etc/cfg and write "v1-outer".
			&ir.MountStmt{
				Source: &ir.ConstStr{Val: "memfs:/v1"},
				Target: &ir.ConstStr{Val: "/etc/cfg"},
				Flags:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
			},
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/app"}, &ir.ConstInt{Ty: ir.TyU64, Val: 3}}, Ty: ir.TyFid}},
			assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 1),
			p9WriteStrHelper(0, "v1-outer")[0],
			&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},

			// Missing path with RO returns KD_FID_NONE (0xffffffff).
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/missing"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}}, Ty: ir.TyFid}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 2),

			// Inside rfork: mount memfs:/v2 at /etc/cfg, write & read "v2-inner-data".
			&ir.RforkBlock{
				Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1},
				Body: []ir.Stmt{
					&ir.MountStmt{
						Source: &ir.ConstStr{Val: "memfs:/v2"},
						Target: &ir.ConstStr{Val: "/etc/cfg"},
						Flags:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
					},
					&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/app"}, &ir.ConstInt{Ty: ir.TyU64, Val: 3}}, Ty: ir.TyFid}},
					p9WriteStrHelper(0, "v2-inner-data")[0],
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},

					// Open directory /etc/cfg and walk to "app"; reject ".." traversal.
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}}, Ty: ir.TyFid}},
					assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 3),
					&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::walk", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyFid}, &ir.ConstStr{Val: "../secret"}}, Ty: ir.TyFid}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 4),
					&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::walk", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyFid}, &ir.ConstStr{Val: "app"}}, Ty: ir.TyFid}},
					assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 5),

					// Mode-denied write on RO fid returns -1.
					assertStmt(&ir.Binary{
						Op:    "==",
						Left:  &ir.Call{FuncName: "p9::write", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.ConstStr{Val: "nope"}}, Ty: ir.TyI64},
						Right: &ir.ConstInt{Ty: ir.TyI64, Val: uint64(int64ToU64(-1))},
						Ty:    ir.TyBool,
					}, 6),

					&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "p9::stat", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyI64}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 13}, Ty: ir.TyBool}, 7),
					&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "p9::read", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.LocalGet{LocalID: 2, Ty: bufTy}}, Ty: ir.TyI64}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 13}, Ty: ir.TyBool}, 8),
					&ir.LocalSet{LocalID: 5, Val: &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: bufTy}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Ty: ir.TyStr}},
					assertStmt(strEqExpr(&ir.LocalGet{LocalID: 5, Ty: ir.TyStr}, &ir.ConstStr{Val: "v2-inner-data"}), 9),
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyFid}}, Ty: ir.TyVoid}},

					// Create a scratch file, verify ctl trunc & rm.
					&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/tmp"}, &ir.ConstInt{Ty: ir.TyU64, Val: 3}}, Ty: ir.TyFid}},
					p9WriteStrHelper(0, "scratch")[0],
					assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "p9::ctl", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.ConstStr{Val: "trunc"}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool}, 10),
					assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "p9::stat", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool}, 11),
					assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "p9::ctl", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.ConstStr{Val: "rm"}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool}, 12),
					&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/tmp"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}}, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 13),
				},
			},

			// Also verify rfork runs inner defer inside shadowed ns and restores across early return and fail.
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "shadow_then_return", Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 6}, Ty: ir.TyBool}, 14),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.GlobalGet{GlobalID: 0, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 6}, Ty: ir.TyBool}, 20),
			&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "shadow_then_fail", Ty: resI32}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 6, Ty: resI32}, Field: "err", Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 17}, Ty: ir.TyBool}, 15),

			// After exiting rfork (normal, return, fail), /etc/cfg/app MUST read outer "v1-outer"!
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/app"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}}, Ty: ir.TyFid}},
			assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 16),
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "p9::read", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.LocalGet{LocalID: 2, Ty: bufTy}}, Ty: ir.TyI64}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 8}, Ty: ir.TyBool}, 17),
			&ir.LocalSet{LocalID: 5, Val: &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: bufTy}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyI64}, Ty: ir.TyStr}},
			assertStmt(strEqExpr(&ir.LocalGet{LocalID: 5, Ty: ir.TyStr}, &ir.ConstStr{Val: "v1-outer"}), 18),
			&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},

			// Mode-denied read on WO fid returns -1.
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/cfg/wo"}, &ir.ConstInt{Ty: ir.TyU64, Val: 1}}, Ty: ir.TyFid}},
			assertStmt(&ir.Binary{
				Op:    "==",
				Left:  &ir.Call{FuncName: "p9::read", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.LocalGet{LocalID: 2, Ty: bufTy}}, Ty: ir.TyI64},
				Right: &ir.ConstInt{Ty: ir.TyI64, Val: uint64(int64ToU64(-1))},
				Ty:    ir.TyBool,
			}, 19),
			&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},

			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "RFORK_NS_OK"}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	mod.Funcs = []*ir.Func{earlyReturnFn, shadowFailFn, mainFn}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rr, err := Run(ctx, mod, BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run failed: %v\nC:\n%s", err, csrc)
	}
	if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "RFORK_NS_OK" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !strings.Contains(rr.Build.CSource, "KD_NEED_PLAN9_NS") {
		t.Fatalf("expected KD_NEED_PLAN9_NS guard in emitted C")
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true, facts=%s", string(rr.Build.FactsRaw))
	}
	diffRes, err := DiffOpt(ctx, mod, BuildOptions{})
	if err != nil || !diffRes.Agreed {
		t.Fatalf("DiffOpt failed: err=%v res=%+v", err, diffRes)
	}
	t.Logf("plan9_rfork_iso: static_elf=%d B compile=%s run=%s zero_alloc=%v diff_opt=%q",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc, diffRes.Output)
}

func int64ToU64(v int64) uint64 { return uint64(v) }

// TestPlan9BindUnionOrdering verifies MBEFORE, MAFTER, MREPL, and longest-prefix
// mount resolution semantics in the zero-alloc Plan 9 namespace runtime.
func TestPlan9BindUnionOrdering(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("plan9_bind_union")
	mod.SourceFile = "plan9_bind_union.kd"
	bufTy := ir.ArrayOf(ir.TyU8, 32)

	writeFile := func(path, content string) []ir.Stmt {
		return []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: path}, &ir.ConstInt{Ty: ir.TyU64, Val: 3}}, Ty: ir.TyFid}},
			assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 50),
			p9WriteStrHelper(0, content)[0],
			&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
		}
	}
	checkRead := func(path, want string, errCode uint64) []ir.Stmt {
		return []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: path}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}}, Ty: ir.TyFid}},
			assertStmt(&ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, errCode),
			&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "p9::read", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, &ir.LocalGet{LocalID: 1, Ty: bufTy}}, Ty: ir.TyI64}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: uint64(len(want))}, Ty: ir.TyBool}, errCode),
			&ir.LocalSet{LocalID: 3, Val: &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 1, Ty: bufTy}, Len: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}, Ty: ir.TyStr}},
			assertStmt(strEqExpr(&ir.LocalGet{LocalID: 3, Ty: ir.TyStr}, &ir.ConstStr{Val: want}), errCode),
			&ir.Eval{Expr: &ir.Call{FuncName: "p9::clunk", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
		}
	}

	var body []ir.Stmt
	body = append(body,
		&ir.MountStmt{Source: &ir.ConstStr{Val: "memfs:/base"}, Target: &ir.ConstStr{Val: "/etc"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.MountStmt{Source: &ir.ConstStr{Val: "memfs:/before"}, Target: &ir.ConstStr{Val: "/tmp/b"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.MountStmt{Source: &ir.ConstStr{Val: "memfs:/after"}, Target: &ir.ConstStr{Val: "/tmp/a"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	)
	body = append(body, writeFile("/etc/shared", "base")...)
	body = append(body, writeFile("/etc/base_only", "from_base")...)
	body = append(body, writeFile("/tmp/b/shared", "before")...)
	body = append(body, writeFile("/tmp/b/b_only", "from_before")...)
	body = append(body, writeFile("/tmp/a/shared", "after")...)
	body = append(body, writeFile("/tmp/a/a_only", "from_after")...)

	// Bind MBEFORE=1 and MAFTER=2 onto /etc.
	body = append(body,
		&ir.BindStmt{Source: &ir.ConstStr{Val: "/tmp/b"}, Target: &ir.ConstStr{Val: "/etc"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1}},
		&ir.BindStmt{Source: &ir.ConstStr{Val: "/tmp/a"}, Target: &ir.ConstStr{Val: "/etc"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 2}},
	)
	body = append(body, checkRead("/etc/shared", "before", 1)...)
	body = append(body, checkRead("/etc/base_only", "from_base", 2)...)
	body = append(body, checkRead("/etc/b_only", "from_before", 3)...)
	body = append(body, checkRead("/etc/a_only", "from_after", 4)...)

	// Longest-prefix mount /etc/sub shadows /etc for /etc/sub/* only.
	body = append(body,
		&ir.MountStmt{Source: &ir.ConstStr{Val: "memfs:/deep"}, Target: &ir.ConstStr{Val: "/etc/sub"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	)
	body = append(body, writeFile("/etc/sub/shared", "deep")...)
	body = append(body, checkRead("/etc/sub/shared", "deep", 5)...)
	body = append(body, checkRead("/etc/shared", "before", 6)...)

	// Bind MREPL=0 replaces the entire /etc union with /tmp/a.
	body = append(body,
		&ir.BindStmt{Source: &ir.ConstStr{Val: "/tmp/a"}, Target: &ir.ConstStr{Val: "/etc"}, Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	)
	body = append(body, checkRead("/etc/shared", "after", 7)...)
	body = append(body,
		&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "p9::open", Args: []ir.Expr{&ir.ConstStr{Val: "/etc/base_only"}, &ir.ConstInt{Ty: ir.TyU64, Val: 0}}, Ty: ir.TyFid}},
		assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 0xffffffff}, Ty: ir.TyBool}, 8),
		&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "BIND_UNION_OK"}}, Ty: ir.TyVoid}},
		&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
	)

	mod.Funcs = []*ir.Func{
		{
			Name:        "main",
			ExportName:  "main",
			Pub:         true,
			Targets:     ir.TargetC23,
			Ret:         ir.TyI32,
			AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
			Locals: []ir.Local{
				{ID: 0, Name: "f", Type: ir.TyFid},
				{ID: 1, Name: "buf", Type: bufTy},
				{ID: 2, Name: "n", Type: ir.TyI64},
				{ID: 3, Name: "s", Type: ir.TyStr},
			},
			Body: body,
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rr, err := Run(ctx, mod, BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run failed: %v\nC:\n%s", err, csrc)
	}
	if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "BIND_UNION_OK" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true")
	}
	t.Logf("plan9_bind_union: static_elf=%d B compile=%s run=%s zero_alloc=%v",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc)
}

// TestSimdArenaStrMoneyOptAndMathPrimitives verifies complete SIMD (vec4f/vec4i/vec16u8/mat4f),
// arena::alloc_bytes/remaining, str::*, ?T helpers, money_mul_bps (128-bit + half-away-from-zero),
// and @grad math helpers all compile with `-mavx2 -mfma --facts` and `allocates: null`.
func TestSimdArenaStrMoneyOptAndMathPrimitives(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("deep_prims")
	mod.SourceFile = "deep_prims.kd"

	optI64 := ir.OptionalOf(ir.TyI64)
	optFid := ir.OptionalOf(ir.TyFid)
	f32Arr4 := ir.ArrayOf(ir.TyF32, 4)

	mainFn := &ir.Func{
		Name:        "main",
		ExportName:  "main",
		Pub:         true,
		Targets:     ir.TargetC23,
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals: []ir.Local{
			{ID: 0, Name: "a", Type: ir.TyVec4f},
			{ID: 1, Name: "b", Type: ir.TyVec4f},
			{ID: 2, Name: "c", Type: ir.TyVec4f},
			{ID: 3, Name: "d", Type: ir.TyVec4f},
			{ID: 4, Name: "vi", Type: ir.TyVec4i},
			{ID: 5, Name: "vu", Type: ir.TyVec16u8},
			{ID: 6, Name: "m1", Type: ir.TyMat4f},
			{ID: 7, Name: "m2", Type: ir.TyMat4f},
			{ID: 8, Name: "m3", Type: ir.TyMat4f},
			{ID: 9, Name: "fbuf", Type: f32Arr4},
			{ID: 10, Name: "ar", Type: ir.TyArena},
			{ID: 11, Name: "sl", Type: ir.TySliceMutU8},
			{ID: 12, Name: "rem1", Type: ir.TyUsize},
			{ID: 13, Name: "rem2", Type: ir.TyUsize},
			{ID: 14, Name: "oi", Type: optI64},
			{ID: 15, Name: "of", Type: optFid},
			{ID: 16, Name: "mp", Type: ir.TyMoney},
			{ID: 17, Name: "y", Type: ir.TyF64},
		},
		Body: []ir.Stmt{
			// 1. vec4f make, add, sub, mul, div, fma, dot, cross, min, max, clamp, hsum, lane0..3, load, store.
			&ir.LocalSet{LocalID: 0, Val: &ir.SimdOp{Op: "make", Args: []ir.Expr{
				&ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 2},
				&ir.ConstFloat{Ty: ir.TyF32, Val: 3}, &ir.ConstFloat{Ty: ir.TyF32, Val: 4},
			}, Ty: ir.TyVec4f}},
			&ir.LocalSet{LocalID: 1, Val: &ir.SimdOp{Op: "make", Args: []ir.Expr{
				&ir.ConstFloat{Ty: ir.TyF32, Val: 2}, &ir.ConstFloat{Ty: ir.TyF32, Val: 3},
				&ir.ConstFloat{Ty: ir.TyF32, Val: 4}, &ir.ConstFloat{Ty: ir.TyF32, Val: 5},
			}, Ty: ir.TyVec4f}},
			// add = (3,5,7,9) -> hsum = 24
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "add", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}, &ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f}}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 24}, Ty: ir.TyBool}, 1),
			// sub = (-1,-1,-1,-1) -> lane2 = -1
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "sub", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}, &ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f}}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "lane2", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: -1}, Ty: ir.TyBool}, 2),
			// mul = (2,6,12,20), dot(a,b) = 40
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "mul", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}, &ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f}}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 40}, Ty: ir.TyBool}, 3),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "dot", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}, &ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 40}, Ty: ir.TyBool}, 4),
			// div: (2,6,12,20) / a = (2,3,4,5) -> lane3 = 5
			&ir.LocalSet{LocalID: 3, Val: &ir.SimdOp{Op: "div", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}, &ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "lane3", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 5}, Ty: ir.TyBool}, 5),
			// fma(a, b, splat(1)) = (3,7,13,21) -> hsum = 44
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "fma", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}, &ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f}, &ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1}}, Ty: ir.TyVec4f}}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 44}, Ty: ir.TyBool}, 6),
			// cross((1,0,0,0), (0,1,0,0)) = (0,0,1,0)
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "cross", Args: []ir.Expr{
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
			}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "lane2", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 1}, Ty: ir.TyBool}, 7),
			// clamp((1,2,3,4), splat(2), splat(3)) = (2,2,3,3) -> hsum = 10
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "clamp", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 2}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 3}}, Ty: ir.TyVec4f},
			}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 10}, Ty: ir.TyBool}, 8),
			// store & load roundtrip
			&ir.Eval{Expr: &ir.SimdOp{Op: "store", Args: []ir.Expr{&ir.LocalGet{LocalID: 9, Ty: f32Arr4}, &ir.LocalGet{LocalID: 0, Ty: ir.TyVec4f}}, Ty: ir.TyVoid}},
			&ir.LocalSet{LocalID: 3, Val: &ir.SimdOp{Op: "load", Args: []ir.Expr{&ir.LocalGet{LocalID: 9, Ty: f32Arr4}}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "lane0", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 1}, Ty: ir.TyBool}, 9),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "lane1", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 2}, Ty: ir.TyBool}, 10),

			// vec4i & vec16u8
			&ir.LocalSet{LocalID: 4, Val: &ir.SimdOp{Op: "make", Args: []ir.Expr{
				&ir.ConstInt{Ty: ir.TyI32, Val: 1}, &ir.ConstInt{Ty: ir.TyI32, Val: 5},
				&ir.ConstInt{Ty: ir.TyI32, Val: 10}, &ir.ConstInt{Ty: ir.TyI32, Val: 20},
			}, Ty: ir.TyVec4i}},
			&ir.LocalSet{LocalID: 4, Val: &ir.SimdOp{Op: "clamp", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4i},
				&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyI32, Val: 4}}, Ty: ir.TyVec4i},
				&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyI32, Val: 12}}, Ty: ir.TyVec4i},
			}, Ty: ir.TyVec4i}},
			// (4,5,10,12) -> hsum = 31
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4i}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 31}, Ty: ir.TyBool}, 11),
			&ir.LocalSet{LocalID: 5, Val: &ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU8, Val: 3}}, Ty: ir.TyVec16u8}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.TyVec16u8}}, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 48}, Ty: ir.TyBool}, 12),

			// mat4_mul: translation (10,20,30) * scale (2,2,2) * (1,2,3,1) = (12,24,36,1)
			&ir.LocalSet{LocalID: 6, Val: &ir.SimdOp{Op: "make", Args: []ir.Expr{
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 10}, &ir.ConstFloat{Ty: ir.TyF32, Val: 20}, &ir.ConstFloat{Ty: ir.TyF32, Val: 30}, &ir.ConstFloat{Ty: ir.TyF32, Val: 1}}, Ty: ir.TyVec4f},
			}, Ty: ir.TyMat4f}},
			&ir.LocalSet{LocalID: 7, Val: &ir.SimdOp{Op: "make", Args: []ir.Expr{
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 2}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 2}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 2}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}}, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 1}}, Ty: ir.TyVec4f},
			}, Ty: ir.TyMat4f}},
			&ir.LocalSet{LocalID: 8, Val: &ir.SimdOp{Op: "mat4_mul", Args: []ir.Expr{&ir.LocalGet{LocalID: 6, Ty: ir.TyMat4f}, &ir.LocalGet{LocalID: 7, Ty: ir.TyMat4f}}, Ty: ir.TyMat4f}},
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "mat4_mul", Args: []ir.Expr{
				&ir.LocalGet{LocalID: 8, Ty: ir.TyMat4f},
				&ir.SimdOp{Op: "make", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 2}, &ir.ConstFloat{Ty: ir.TyF32, Val: 3}, &ir.ConstFloat{Ty: ir.TyF32, Val: 1}}, Ty: ir.TyVec4f},
			}, Ty: ir.TyVec4f}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.SimdOp{Op: "hsum", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f}}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 73}, Ty: ir.TyBool}, 13),

			// 2. arena::alloc_bytes (16-byte aligned!) + arena::remaining.
			&ir.ArenaBlock{
				LocalID:  10,
				Name:     "ar",
				Capacity: &ir.ConstInt{Ty: ir.TyBytes, Val: 256},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 12, Val: &ir.Call{FuncName: "arena::remaining", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyArena}}, Ty: ir.TyUsize}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 12, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 256}, Ty: ir.TyBool}, 14),
					&ir.LocalSet{LocalID: 11, Val: &ir.Call{FuncName: "arena::alloc_bytes", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyArena}, &ir.ConstInt{Ty: ir.TyUsize, Val: 10}}, Ty: ir.TySliceMutU8}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 11, Ty: ir.TySliceMutU8}}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 10}, Ty: ir.TyBool}, 15),
					// Next alloc is 16-byte aligned (off bumped from 10 -> 16 -> 48).
					&ir.LocalSet{LocalID: 11, Val: &ir.Call{FuncName: "arena::alloc_bytes", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyArena}, &ir.ConstInt{Ty: ir.TyUsize, Val: 32}}, Ty: ir.TySliceMutU8}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.Binary{Op: "&", Left: &ir.Cast{Src: &ir.SlicePtr{Slice: &ir.LocalGet{LocalID: 11, Ty: ir.TySliceMutU8}, Ty: ir.TyUsize}, DstTy: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 15}, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyBool}, 16),
					&ir.LocalSet{LocalID: 13, Val: &ir.Call{FuncName: "arena::remaining", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: ir.TyArena}}, Ty: ir.TyUsize}},
					assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 13, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 208}, Ty: ir.TyBool}, 17),
				},
			},

			// 3. str::eq, starts_with, contains, index_of, parse_i64 + ?T helpers.
			assertStmt(strEqExpr(&ir.ConstStr{Val: "kuda"}, &ir.ConstStr{Val: "kuda"}), 18),
			assertStmt(&ir.Unary{Op: "!", Operand: strEqExpr(&ir.ConstStr{Val: "kuda"}, &ir.ConstStr{Val: "kudb"}), Ty: ir.TyBool}, 19),
			assertStmt(&ir.Call{FuncName: "str::starts_with", Args: []ir.Expr{&ir.ConstStr{Val: "memfs:/v2"}, &ir.ConstStr{Val: "memfs:"}}, Ty: ir.TyBool}, 20),
			assertStmt(&ir.Unary{Op: "!", Operand: &ir.Call{FuncName: "str::starts_with", Args: []ir.Expr{&ir.ConstStr{Val: "memfs"}, &ir.ConstStr{Val: "memfs:/"}}, Ty: ir.TyBool}, Ty: ir.TyBool}, 21),
			assertStmt(&ir.Call{FuncName: "str::contains", Args: []ir.Expr{&ir.ConstStr{Val: "hello world"}, &ir.ConstStr{Val: "wor"}}, Ty: ir.TyBool}, 22),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "str::index_of", Args: []ir.Expr{&ir.ConstStr{Val: "abcdef"}, &ir.ConstStr{Val: "cde"}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 2}, Ty: ir.TyBool}, 23),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "str::index_of", Args: []ir.Expr{&ir.ConstStr{Val: "abcdef"}, &ir.ConstStr{Val: "xyz"}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: int64ToU64(-1)}, Ty: ir.TyBool}, 24),

			&ir.LocalSet{LocalID: 14, Val: &ir.Call{FuncName: "str::parse_i64", Args: []ir.Expr{&ir.ConstStr{Val: "-9223372036854775808"}}, Ty: optI64}},
			assertStmt(&ir.Call{FuncName: "is_some", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: optI64}}, Ty: ir.TyBool}, 25),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "unwrap_or", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: optI64}, &ir.ConstInt{Ty: ir.TyI64, Val: 0}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: int64ToU64(math.MinInt64)}, Ty: ir.TyBool}, 26),

			&ir.LocalSet{LocalID: 14, Val: &ir.Call{FuncName: "str::parse_i64", Args: []ir.Expr{&ir.ConstStr{Val: "9223372036854775808"}}, Ty: optI64}}, // overflow -> none
			assertStmt(&ir.Call{FuncName: "is_none", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: optI64}}, Ty: ir.TyBool}, 27),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "unwrap_or", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: optI64}, &ir.ConstInt{Ty: ir.TyI64, Val: 99}}, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 99}, Ty: ir.TyBool}, 28),

			&ir.LocalSet{LocalID: 14, Val: &ir.Call{FuncName: "str::parse_i64", Args: []ir.Expr{&ir.ConstStr{Val: "123x"}}, Ty: optI64}},
			assertStmt(&ir.Call{FuncName: "is_none", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: optI64}}, Ty: ir.TyBool}, 29),

			// Niche optional ?Fid
			&ir.LocalSet{LocalID: 15, Val: &ir.ConstNull{Ty: optFid}},
			assertStmt(&ir.Call{FuncName: "is_none", Args: []ir.Expr{&ir.LocalGet{LocalID: 15, Ty: optFid}}, Ty: ir.TyBool}, 30),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "unwrap_or", Args: []ir.Expr{&ir.LocalGet{LocalID: 15, Ty: optFid}, &ir.ConstInt{Ty: ir.TyFid, Val: 7}}, Ty: ir.TyFid}, Right: &ir.ConstInt{Ty: ir.TyFid, Val: 7}, Ty: ir.TyBool}, 31),

			// 4. money_mul_bps: overflow-free 128-bit & half-away-from-zero rounding.
			&ir.LocalSet{LocalID: 16, Val: &ir.Call{FuncName: "money_mul_bps", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyMoney, Val: 1000000000000000}, &ir.ConstInt{Ty: ir.TyI64, Val: 15000}}, Ty: ir.TyMoney}},
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 16, Ty: ir.TyMoney}, Right: &ir.ConstInt{Ty: ir.TyMoney, Val: 1500000000000000}, Ty: ir.TyBool}, 32),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "money_mul_bps", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyMoney, Val: 1}, &ir.ConstInt{Ty: ir.TyI64, Val: 5000}}, Ty: ir.TyMoney}, Right: &ir.ConstInt{Ty: ir.TyMoney, Val: 1}, Ty: ir.TyBool}, 33),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "money_mul_bps", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyMoney, Val: int64ToU64(-1)}, &ir.ConstInt{Ty: ir.TyI64, Val: 5000}}, Ty: ir.TyMoney}, Right: &ir.ConstInt{Ty: ir.TyMoney, Val: int64ToU64(-1)}, Ty: ir.TyBool}, 34),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "money_mul_bps", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyMoney, Val: 1}, &ir.ConstInt{Ty: ir.TyI64, Val: 4999}}, Ty: ir.TyMoney}, Right: &ir.ConstInt{Ty: ir.TyMoney, Val: 0}, Ty: ir.TyBool}, 35),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "money_mul_bps", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyMoney, Val: int64ToU64(-1)}, &ir.ConstInt{Ty: ir.TyI64, Val: 4999}}, Ty: ir.TyMoney}, Right: &ir.ConstInt{Ty: ir.TyMoney, Val: 0}, Ty: ir.TyBool}, 36),

			// 5. @grad-style math helper calls (__kd_ad_exp, exp, log, sin, cos, sqrt, tanh, relu).
			&ir.LocalSet{LocalID: 17, Val: &ir.Binary{
				Op: "+",
				Left: &ir.Binary{
					Op: "+",
					Left: &ir.Binary{
						Op:    "+",
						Left:  &ir.Call{FuncName: "__kd_ad_exp", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 0}}, Ty: ir.TyF64},
						Right: &ir.Call{FuncName: "exp", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 0}}, Ty: ir.TyF64},
						Ty:    ir.TyF64,
					},
					Right: &ir.Binary{
						Op:    "+",
						Left:  &ir.Call{FuncName: "log", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 1}}, Ty: ir.TyF64},
						Right: &ir.Call{FuncName: "sin", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 0}}, Ty: ir.TyF64},
						Ty:    ir.TyF64,
					},
					Ty: ir.TyF64,
				},
				Right: &ir.Binary{
					Op: "+",
					Left: &ir.Binary{
						Op:    "+",
						Left:  &ir.Call{FuncName: "cos", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 0}}, Ty: ir.TyF64},
						Right: &ir.Call{FuncName: "sqrt", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 4}}, Ty: ir.TyF64},
						Ty:    ir.TyF64,
					},
					Right: &ir.Binary{
						Op:    "+",
						Left:  &ir.Call{FuncName: "tanh", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 0}}, Ty: ir.TyF64},
						Right: &ir.Call{FuncName: "relu", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: -3.5}}, Ty: ir.TyF64},
						Ty:    ir.TyF64,
					},
					Ty: ir.TyF64,
				},
				Ty: ir.TyF64,
			}},
			// 1 + 1 + 0 + 0 + 1 + 2 + 0 + 0 = 5.0
			assertStmt(&ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 17, Ty: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 5.0}, Ty: ir.TyBool}, 37),
			assertStmt(&ir.Binary{Op: "==", Left: &ir.Call{FuncName: "relu", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF64, Val: 3.5}}, Ty: ir.TyF64}, Right: &ir.ConstFloat{Ty: ir.TyF64, Val: 3.5}, Ty: ir.TyBool}, 38),

			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "PRIMITIVES_OK"}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	mod.Funcs = []*ir.Func{mainFn}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rr, err := Run(ctx, mod, BuildOptions{
		ExtraFlags:        []string{"-mavx2", "-mfma"},
		VerifyAssertFacts: true,
	})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run failed: %v\nC:\n%s", err, csrc)
	}
	if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "PRIMITIVES_OK" {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	for _, want := range []string{"KD_NEED_STR_OPS", "KD_NEED_ARENA_OPS", "kd_money_mul_bps"} {
		if !strings.Contains(rr.Build.CSource, want) {
			t.Fatalf("expected %q in emitted C", want)
		}
	}
	if strings.Contains(rr.Build.CSource, "KD_NEED_PLAN9_NS") {
		t.Fatalf("pure SIMD/str/arena module must NOT emit KD_NEED_PLAN9_NS")
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true, facts=%s", string(rr.Build.FactsRaw))
	}
	diffRes, err := DiffOpt(ctx, mod, BuildOptions{ExtraFlags: []string{"-mavx2", "-mfma"}})
	if err != nil || !diffRes.Agreed {
		t.Fatalf("DiffOpt failed: err=%v res=%+v", err, diffRes)
	}
	t.Logf("deep_prims (AVX2+FMA): static_elf=%d B compile=%s run=%s zero_alloc=%v diff_opt=%q",
		rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc, diffRes.Output)
}

// TestHelloCellStill1280BytesNoOptionalRuntimes guards against any ELF bloat or
// accidental opt-in runtime emission on examples/hello_cell.kd.
func TestHelloCellStill1280BytesNoOptionalRuntimes(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	srcBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "hello_cell.kd"))
	if err != nil {
		t.Fatalf("read examples/hello_cell.kd: %v", err)
	}
	mod, diags, err := frontend.Compile("hello_cell.kd", srcBytes)
	if err != nil {
		t.Fatalf("frontend.Compile(hello_cell.kd) failed: %v\n%s", err, frontend.RenderDiagnostics(srcBytes, diags))
	}
	emitted, err := Emit(mod, DefaultOptions())
	if err != nil {
		t.Fatalf("Emit(hello_cell.kd): %v", err)
	}
	for _, forbidden := range []string{"KD_NEED_PLAN9_NS", "KD_NEED_STR_OPS", "KD_NEED_ARENA_OPS", "kd_money_mul_bps", "KUDA_NEED_CONCURRENCY"} {
		if strings.Contains(emitted.Source, forbidden) {
			t.Fatalf("hello_cell.kd must NOT emit optional runtime %q", forbidden)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	br, err := Build(ctx, mod, BuildOptions{
		OutputPath:        filepath.Join(t.TempDir(), "hello_cell"),
		SourceBytes:       srcBytes,
		VerifyAssertFacts: true,
	})
	if err != nil {
		t.Fatalf("Build(hello_cell.kd): %v", err)
	}
	if br.BinarySize != 1280 {
		t.Fatalf("expected hello_cell.kd exact 1280 B static ELF, got %d B", br.BinarySize)
	}
	if !br.AllZeroAlloc {
		t.Fatalf("expected hello_cell.kd AllZeroAlloc=true")
	}
	t.Logf("hello_cell.kd: static_elf=%d B zero_alloc=%v optional_runtimes=none", br.BinarySize, br.AllZeroAlloc)
}
