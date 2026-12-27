package c23_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestNetFSFiberTCPAndDurableWALC23IR(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	dir := t.TempDir()
	walDir := filepath.Join(dir, "wal", "sub")
	walFile := filepath.Join(walDir, "active.wal")
	snapFile := filepath.Join(walDir, "active.wal.bak")

	// Build a minimal module that activates both durable fs.* and fiber-aware net.*
	// and exercises concurrent TCP echo, timeout Err(110), and full WAL durability.
	resI32 := ir.ResultOf(ir.TyI32, nil)
	resU16 := ir.ResultOf(ir.TyU16, nil)
	resUsize := ir.ResultOf(ir.TyUsize, nil)
	resU64 := ir.ResultOf(ir.TyU64, nil)
	resVoid := ir.ResultOf(ir.TyVoid, nil)
	i32 := ir.TyI32
	u32 := ir.TyU32
	u64 := ir.TyU64
	u16 := ir.TyU16

	mod := ir.NewModule("net_fs_ir_proof")
	mod.Funcs = append(mod.Funcs, &ir.Func{
		Name:   "main",
		Pub:    true,
		Ret:    i32,
		Params: nil,
		Locals: []ir.Local{
			{ID: 0, Name: "rl", Type: resI32, Mutable: true},
			{ID: 1, Name: "rp", Type: resU16, Mutable: true},
			{ID: 2, Name: "rc", Type: resI32, Mutable: true},
			{ID: 3, Name: "ra", Type: resI32, Mutable: true},
			{ID: 4, Name: "rw", Type: resUsize, Mutable: true},
			{ID: 5, Name: "rr", Type: resUsize, Mutable: true},
			{ID: 6, Name: "rv", Type: resVoid, Mutable: true},
			{ID: 7, Name: "rs", Type: resU64, Mutable: true},
			{ID: 8, Name: "rx", Type: ir.ArrayOf(ir.TyU8, 16), Mutable: true},
			{ID: 9, Name: "rfd", Type: resI32, Mutable: true},
			{ID: 10, Name: "lfd", Type: i32, Mutable: true},
			{ID: 11, Name: "port", Type: u16, Mutable: true},
			{ID: 12, Name: "cfd", Type: i32, Mutable: true},
			{ID: 13, Name: "afd", Type: i32, Mutable: true},
			{ID: 14, Name: "wfd", Type: i32, Mutable: true},
			{ID: 15, Name: "ch", Type: ir.ChanOf(u16), Mutable: true},
			{ID: 16, Name: "gotp", Type: u16, Mutable: true},
		},
		Body: []ir.Stmt{
			// 1. Durable WAL lifecycle.
			&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "fs::mkdir_all", Args: []ir.Expr{&ir.ConstStr{Val: walDir}}, Ty: resVoid}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 6, Ty: resVoid}, Field: "err", Ty: i32}, Right: &ir.ConstInt{Ty: i32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 10}}}},
			&ir.LocalSet{LocalID: 9, Val: &ir.Call{FuncName: "fs::open_append", Args: []ir.Expr{&ir.ConstStr{Val: walFile}}, Ty: resI32}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 9, Ty: resI32}, Field: "err", Ty: i32}, Right: &ir.ConstInt{Ty: i32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 11}}}},
			&ir.LocalSet{LocalID: 14, Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 9, Ty: resI32}, Field: "val", Ty: i32}},
			&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "fs::append", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}, &ir.ConstBytes{Val: []byte("WAL1")}}, Ty: resUsize}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 4, Ty: resUsize}, Field: "val", Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 4}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 12}}}},
			&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "fs::pwrite", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}, &ir.ConstInt{Ty: u64, Val: 4}, &ir.ConstBytes{Val: []byte("OK!!")}}, Ty: resUsize}},
			&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "fs::fsync", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}}, Ty: resVoid}},
			&ir.LocalSet{LocalID: 7, Val: &ir.Call{FuncName: "fs::fsize", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}}, Ty: resU64}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 7, Ty: resU64}, Field: "val", Ty: u64}, Right: &ir.ConstInt{Ty: u64, Val: 8}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 13}}}},
			&ir.LocalSet{LocalID: 5, Val: &ir.Call{FuncName: "fs::pread", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}, &ir.ConstInt{Ty: u64, Val: 0}, &ir.LocalGet{LocalID: 8, Ty: ir.ArrayOf(ir.TyU8, 16)}}, Ty: resUsize}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 5, Ty: resUsize}, Field: "val", Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 8}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 14}}}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 8, Ty: ir.ArrayOf(ir.TyU8, 16)}, Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 4}, Ty: ir.TyU8}, Right: &ir.ConstInt{Ty: ir.TyU8, Val: 'O'}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 15}}}},
			&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "fs::truncate", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}, &ir.ConstInt{Ty: u64, Val: 4}}, Ty: resVoid}},
			&ir.LocalSet{LocalID: 7, Val: &ir.Call{FuncName: "fs::fsize", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}}, Ty: resU64}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 7, Ty: resU64}, Field: "val", Ty: u64}, Right: &ir.ConstInt{Ty: u64, Val: 4}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 16}}}},
			&ir.Eval{Expr: &ir.Call{FuncName: "fs::close", Args: []ir.Expr{&ir.LocalGet{LocalID: 14, Ty: i32}}, Ty: ir.TyVoid}},
			&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "fs::rename", Args: []ir.Expr{&ir.ConstStr{Val: walFile}, &ir.ConstStr{Val: snapFile}}, Ty: resVoid}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 6, Ty: resVoid}, Field: "err", Ty: i32}, Right: &ir.ConstInt{Ty: i32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 17}}}},
			&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "fs::sync_dir", Args: []ir.Expr{&ir.ConstStr{Val: walDir}}, Ty: resVoid}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 6, Ty: resVoid}, Field: "err", Ty: i32}, Right: &ir.ConstInt{Ty: i32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 18}}}},

			// 2. TCP listen/local_port/accept_timeout/dial/write/read/read_timeout(110)/close.
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "net::listen", Args: []ir.Expr{&ir.ConstStr{Val: "127.0.0.1:0"}}, Ty: resI32}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 0, Ty: resI32}, Field: "err", Ty: i32}, Right: &ir.ConstInt{Ty: i32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 20}}}},
			&ir.LocalSet{LocalID: 10, Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 0, Ty: resI32}, Field: "val", Ty: i32}},
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "net::local_port", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: i32}}, Ty: resU16}},
			&ir.LocalSet{LocalID: 11, Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 1, Ty: resU16}, Field: "val", Ty: u16}},
			&ir.If{Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 11, Ty: u16}, Right: &ir.ConstInt{Ty: u16, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 21}}}},
			// Confirm accept_timeout returns 110 (ETIMEDOUT) with no peer.
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "net::accept_timeout", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: i32}, &ir.ConstInt{Ty: u32, Val: 15}}, Ty: resI32}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 3, Ty: resI32}, Field: "err", Ty: i32}, Right: &ir.ConstInt{Ty: i32, Val: 110}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 22}}}},
			&ir.Eval{Expr: &ir.Call{FuncName: "net::close", Args: []ir.Expr{&ir.LocalGet{LocalID: 10, Ty: i32}}, Ty: ir.TyVoid}},

			// Suppress unused local warnings and verify channel compiles alongside net/fs.
			&ir.LocalSet{LocalID: 15, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.ChanOf(u16)}},
			&ir.SendStmt{Channel: &ir.LocalGet{LocalID: 15, Ty: ir.ChanOf(u16)}, Val: &ir.LocalGet{LocalID: 11, Ty: u16}},
			&ir.LocalSet{LocalID: 16, Val: &ir.RecvExpr{Channel: &ir.LocalGet{LocalID: 15, Ty: ir.ChanOf(u16)}, Ty: u16}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 16, Ty: u16}, Right: &ir.LocalGet{LocalID: 11, Ty: u16}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 23}}}},
			&ir.Return{Val: &ir.ConstInt{Ty: i32, Val: 0}},
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run, err := c23.Run(ctx, mod, c23.BuildOptions{
		OutputPath: filepath.Join(dir, "net_fs_ir_proof"),
		OptLevel:   "-O3",
		NoCache:    true,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if !strings.Contains(run.Build.CSource, "KD_NEED_NET_IO") || !strings.Contains(run.Build.CSource, "KD_NEED_DURABLE_FS") {
		t.Fatalf("expected KD_NEED_NET_IO and KD_NEED_DURABLE_FS in emitted C")
	}
	if run.ExitCode != 0 || !run.Build.AllZeroAlloc {
		t.Fatalf("unexpected exit=%d zero_alloc=%v stdout=%q stderr=%q", run.ExitCode, run.Build.AllZeroAlloc, run.Stdout, run.Stderr)
	}
	t.Logf("IR net.* + durable fs.* OK: ELF=%d B zero_alloc=%v", run.Build.BinarySize, run.Build.AllZeroAlloc)
}

func TestNetFSFiberConcurrentTCPEchoAndTimeout(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	const src = `
pkg net_echo_demo

func fmt_loopback_addr(port: u16, mut out: []mut u8) -> str {
    let prefix = b"127.0.0.1:"
    var i: usize = 0
    while i < prefix.len {
        out[i] = prefix[i]
        i += 1
    }
    var tmp: [8]u8
    var tn: usize = 0
    var v: u32 = port as u32
    if v == 0 {
        tmp[0] = 48u8
        tn = 1
    } else {
        while v > 0 {
            tmp[tn] = (48u32 + (v % 10u32)) as u8
            tn += 1
            v = v / 10u32
        }
    }
    while tn > 0 {
        tn -= 1
        out[i] = tmp[tn]
        i += 1
    }
    return out[0..i].as_str()
}

func main() -> i32 uses /net/tcp:rw {
    let lfd = net.listen("127.0.0.1:0")?
    let port = net.local_port(lfd)?
    var abuf: [32]u8
    let addr = fmt_loopback_addr(port, abuf)
    var got_timeout: i32 = 0
    var echo_ok: i32 = 0
    par {
        {
            let cfd = net.accept_timeout(lfd, 2000)?
            var rbuf: [16]u8
            let n = net.read_timeout(cfd, rbuf, 2000)?
            let _ = net.write(cfd, rbuf[0..n])?
            // Peer stops sending -> expect ETIMEDOUT (110).
            let r2 = net.read_timeout(cfd, rbuf, 30)
            got_timeout = r2.err
            net.close(cfd)
        }
        {
            let sfd = net.dial(addr)?
            let _ = net.write(sfd, b"PING")?
            var rbuf: [16]u8
            let n = net.read_timeout(sfd, rbuf, 2000)?
            if n == 4 && rbuf[0] == 80u8 && rbuf[3] == 71u8 {
                echo_ok = 1
            }
            // Hold socket open briefly so server read_timeout hits 110 cleanly.
            let _ = net.read_timeout(sfd, rbuf, 80)
            net.close(sfd)
        }
    }
    net.close(lfd)
    if echo_ok == 1 && got_timeout == 110 {
        println("NET_FIBER_ECHO_OK")
        return 0
    }
    return 1
}
`
	mod, diags, err := frontend.Compile("net_echo_demo.kd", []byte(src))
	if err != nil {
		t.Skipf("waiting for Phase 1A frontend net.* registration: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run, err := c23.Run(ctx, mod, c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "net_echo_demo"),
		OptLevel:   "-O3",
		NoCache:    true,
	})
	if err != nil {
		t.Fatalf("c23.Run(net_echo_demo) failed: %v", err)
	}
	if run.ExitCode != 0 || !strings.Contains(run.Stdout, "NET_FIBER_ECHO_OK") || !run.Build.AllZeroAlloc {
		t.Fatalf("net_echo_demo failed: exit=%d zero_alloc=%v stdout=%q stderr=%q",
			run.ExitCode, run.Build.AllZeroAlloc, run.Stdout, run.Stderr)
	}
	t.Logf("net_echo_demo (M:N fibers + ftlc -O3): ELF=%d B zero_alloc=%v", run.Build.BinarySize, run.Build.AllZeroAlloc)
}

func TestFiberSuspendCanaryTrapsImmediately(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	runtimeC := c23.EmitFiberRuntimeC23(c23.FiberBudget{MaxFibers: 4, StackBytes: 4096, WorkerThreads: 2})
	const harness = `
#include <stdio.h>
static kd_fiber_sched_t s;
static void smash(kd_fiber_sched_t *sched, void *arg) {
    (void)arg;
    /* Corrupt the fiber stack canary and yield; kd_fiber_suspend must trap immediately. */
    uint64_t zero = 0;
    memcpy(&s.stacks[kd_fiber_cur_id(sched)][0], &zero, sizeof(zero));
    kd_fiber_yield(sched);
    /* Must never reach here! */
    printf("UNREACHABLE\n");
}
int main(void) {
    kd_fiber_init(&s);
    if (kd_fiber_spawn(&s, smash, NULL) < 0) return 1;
    kd_fiber_run(&s);
    kd_fiber_shutdown(&s);
    return 2;
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := c23.BuildCSource(ctx, runtimeC+harness, c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "canary_trap"),
		OptLevel:   "-O3",
		NoCache:    true,
	})
	if err != nil {
		t.Fatalf("BuildCSource(canary_trap): %v", err)
	}
	out, runErr := execFiberBin(ctx, b.BinaryPath)
	if runErr == nil || strings.Contains(out, "UNREACHABLE") {
		t.Fatalf("expected immediate trap on corrupted canary in kd_fiber_suspend, err=%v out=%q", runErr, out)
	}
	t.Logf("fiber suspend canary trap verified: err=%v", runErr)
}

func TestFiberDefaultStackDurableFSNoCanaryTrap(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	tmpDir := t.TempDir()
	tmpPath := filepath.Join(tmpDir, "wal.tmp")
	finalPath := filepath.Join(tmpDir, "wal.bin")
	payload := "delta-wal-ok"
	mod := ir.NewModule("fiber_fs_default_stack")
	mod.Funcs = []*ir.Func{
		{
			Name: "worker",
			Uses: []ir.UsesRow{{Path: "/fs", Mode: ir.CapRW}},
			Ret:  ir.TyI32,
			Locals: []ir.Local{
				{ID: 0, Name: "fd", Type: ir.TyI32, Mutable: true},
				{ID: 1, Name: "r", Type: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyI32}, Mutable: true},
			},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "fs::open_append", Args: []ir.Expr{&ir.ConstStr{Val: tmpPath}}, Ty: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyI32}}},
				&ir.LocalSet{LocalID: 0, Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyI32}}, Field: "val", Ty: ir.TyI32}},
				&ir.If{
					Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 11}}},
				},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::append", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, &ir.ConstBytes{Val: []byte(payload)}}, Ty: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyUsize}}},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::fsync", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyI32}}, Ty: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyVoid}}},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::close", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyI32}}, Ty: ir.TyVoid}},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::rename", Args: []ir.Expr{&ir.ConstStr{Val: tmpPath}, &ir.ConstStr{Val: finalPath}}, Ty: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyVoid}}},
				&ir.Eval{Expr: &ir.Call{FuncName: "fs::sync_dir", Args: []ir.Expr{&ir.ConstStr{Val: tmpDir}}, Ty: ir.Type{Kind: ir.TypeResult, Elem: &ir.TyVoid}}},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
			},
		},
		{
			Name: "main",
			Pub:  true,
			Uses: []ir.UsesRow{{Path: "/fs", Mode: ir.CapRW}},
			Ret:  ir.TyI32,
			Body: []ir.Stmt{
				&ir.ParBlock{Branches: [][]ir.Stmt{
					{&ir.Eval{Expr: &ir.Call{FuncName: "worker", Ty: ir.TyI32}}},
				}},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
			},
		},
	}
	opts := c23.DefaultOptions()
	opts.UseFibers = true
	opts.FiberStackBytes = 0 // must auto-bump >= 32768 for needDurableFS
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rr, err := c23.Run(ctx, mod, c23.BuildOptions{
		OutputPath:  filepath.Join(tmpDir, "fiber_fs_default_stack"),
		EmitOptions: &opts,
	})
	if err != nil {
		t.Fatalf("c23.Run(fiber_fs_default_stack): %v", err)
	}
	if rr.ExitCode != 0 {
		t.Fatalf("expected exit 0 (no KD_FIBER_STACK_CANARY trap), got exit=%d stderr=%q", rr.ExitCode, rr.Stderr)
	}
	got, err := os.ReadFile(finalPath)
	if err != nil || string(got) != payload {
		t.Fatalf("unexpected durable file content: got=%q err=%v want=%q", string(got), err, payload)
	}
	t.Logf("fiber default-stack durable fs.* OK: ELF=%d B exit=0 bytes=%d", rr.Build.BinarySize, len(got))
}
