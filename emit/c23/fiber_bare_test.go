package c23_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func buildFreestandingSampleModule() *ir.Module {
	mod := ir.NewModule("bare_sample")
	mod.SourceFile = "bare_sample.kd"

	addFn := &ir.Func{
		Name:   "add_pair",
		Ret:    ir.TyI64,
		Attrs:  []string{"no_panic", `section(".text.kuda_hot")`},
		Params: []ir.Local{{ID: 0, Name: "a", Type: ir.TyI64}, {ID: 1, Name: "b", Type: ir.TyI64}},
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Binary{
				Op:    "+",
				Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
				Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
				Ty:    ir.TyI64,
			}},
		},
	}
	mainFn := &ir.Func{
		Name:  "main",
		Pub:   true,
		Ret:   ir.TyI32,
		Attrs: []string{"no_panic", "budget(stack=4KiB, alloc=0B, steps=500)"},
		Locals: []ir.Local{
			{ID: 0, Name: "acc", Type: ir.TyI64},
			{ID: 1, Name: "i", Type: ir.TyI64},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.ConstInt{Ty: ir.TyI64, Val: 0}},
			&ir.ForRange{
				ItemID: 1,
				Start:  &ir.ConstInt{Ty: ir.TyI64, Val: 0},
				End:    &ir.ConstInt{Ty: ir.TyI64, Val: 10},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 0, Val: &ir.Call{
						FuncName: "add_pair",
						Args:     []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}},
						Ty:       ir.TyI64,
					}},
				},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 45}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
		},
	}
	mod.Funcs = []*ir.Func{addFn, mainFn}
	return mod
}

func TestFreestandingZeroLibcELFAndFacts(t *testing.T) {
	mod := buildFreestandingSampleModule()

	// 1. Static freestanding verification must pass with StackPeakBytes < 4096 and NoPanicProven=true.
	rep, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding: %v", err)
	}
	if !rep.Passed || !rep.NoPanicProven || rep.StackPeakBytes >= 4096 {
		t.Fatalf("unexpected freestanding report:\n%s", rep.Format())
	}

	// 2. Verify emitted C23 source has ZERO hosted libc headers.
	cBytes, err := c23.EmitFreestandingC23(mod, c23.FreestandingOptions{
		EntryFunc:       "main",
		StackLimitBytes: rep.StackPeakBytes,
		EmitStartStub:   true,
	})
	if err != nil {
		t.Fatalf("EmitFreestandingC23: %v", err)
	}
	cSrc := string(cBytes)
	for _, forbidden := range []string{"<stdio.h>", "<stdlib.h>", "<string.h>", "<math.h>", "<errno.h>", "<pthread.h>", "<unistd.h>"} {
		if strings.Contains(cSrc, forbidden) {
			t.Fatalf("freestanding C23 must not include %s", forbidden)
		}
	}
	if !strings.Contains(cSrc, `section(".text.kuda_hot")`) {
		t.Fatalf("expected @section(\".text.kuda_hot\") attribute in freestanding C23")
	}

	info := c23.DetectToolchains()
	tmpDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 3. Genuine `-ffreestanding -nostdlib -static` 0-libc ELF build + run + AuditELF.
	builtAny := false
	for _, tc := range []struct {
		kind c23.CompilerKind
		path string
	}{
		{c23.CompilerGCC, info.GCC},
		{c23.CompilerClang, info.Clang},
		{c23.CompilerFTLC, info.FTLC},
	} {
		if tc.path == "" {
			continue
		}
		outPath := filepath.Join(tmpDir, "bare_"+string(tc.kind))
		res, err := c23.BuildFreestandingELF(ctx, mod, c23.FreestandingBuildOptions{
			Compiler:   tc.kind,
			OutputPath: outPath,
			EmitFacts:  tc.kind == c23.CompilerFTLC,
			Freestanding: c23.FreestandingOptions{
				EntryFunc:       "main",
				StackLimitBytes: rep.StackPeakBytes,
				EmitStartStub:   true,
			},
		})
		if err != nil {
			t.Fatalf("BuildFreestandingELF(%s) failed: %v\nsource:\n%s", tc.kind, err, cSrc)
		}
		bin, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatalf("read %s: %v", outPath, err)
		}
		audit, err := attest.AuditELF(bin)
		if err != nil {
			t.Fatalf("AuditELF(%s): %v", tc.kind, err)
		}
		if !audit.OK {
			t.Fatalf("AuditELF(%s) NOT OK: findings=%+v summary=%+v", tc.kind, audit.Findings, audit.Summary)
		}
		if dt, _ := audit.Summary["dt_needed_count"].(int); dt != 0 {
			t.Fatalf("%s freestanding ELF has dt_needed_count=%d, want 0", tc.kind, dt)
		}
		if tc.kind == c23.CompilerFTLC && !res.ZeroAlloc {
			t.Fatalf("ftlc freestanding expected ZeroAlloc=true, facts=%s", string(res.FactsJSON))
		}
		if err := exec.CommandContext(ctx, outPath).Run(); err != nil {
			t.Fatalf("%s freestanding ELF run failed: %v", tc.kind, err)
		}
		builtAny = true
		t.Logf("freestanding %-5s: size=%d B stack_peak=%d B dt_needed=0 zero_alloc=%v sha=%s",
			tc.kind, res.SizeBytes, rep.StackPeakBytes, res.ZeroAlloc, res.SHA256[:12])
	}
	if !builtAny {
		t.Skip("no C23 compiler available on host")
	}
}

func TestFiberScheduler10kUncoloredZeroAlloc(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	runtimeC := c23.EmitFiberRuntimeC23(c23.FiberBudget{
		MaxFibers:     10008,
		StackBytes:    4096,
		WorkerThreads: 4,
	})
	if lines := strings.Count(runtimeC, "\n"); lines >= 800 {
		t.Fatalf("EmitFiberRuntimeC23 expected < 800 lines, got %d", lines)
	}

	const harness = `
#include <stdio.h>

typedef struct {
    kd_fiber_chan_t *ch;
    int64_t val;
    uint32_t id;
} worker_arg_t;

enum { N_WORKERS = 10000 };
static kd_fiber_sched_t g_sched;
static uint8_t g_ring[64 * sizeof(int64_t)];
static kd_fiber_chan_t g_ch;
static worker_arg_t g_args[N_WORKERS];
static int64_t g_total = 0;

static void producer_fn(kd_fiber_sched_t *s, void *raw) {
    worker_arg_t *a = (worker_arg_t *)raw;
    if ((a->id & 3u) == 0u) kd_fiber_yield(s);
    (void)kd_fiber_chan_send(s, a->ch, &a->val);
}

static void consumer_fn(kd_fiber_sched_t *s, void *raw) {
    kd_fiber_chan_t *ch = (kd_fiber_chan_t *)raw;
    int64_t sum = 0;
    for (int i = 0; i < N_WORKERS; i++) {
        int64_t v = 0;
        if (kd_fiber_chan_recv(s, ch, &v)) sum += v;
    }
    g_total = sum;
}

static uint8_t g_timeout_ring[4 * sizeof(int64_t)];
static kd_fiber_chan_t g_timeout_ch;
static int32_t g_alt_rc = 0;

static void timeout_fn(kd_fiber_sched_t *s, void *raw) {
    (void)raw;
    int64_t buf = 0;
    kd_fiber_alt_arm_t arm = { .ch = &g_timeout_ch, .buf = &buf, .op = KD_FIBER_ALT_RECV };
    g_alt_rc = kd_fiber_alt(s, &arm, 1u, 5000000LL);
    kd_fiber_timeout(s, 2000000LL);
}

int main(void) {
    kd_fiber_init(&g_sched);
    kd_fiber_chan_init(&g_ch, g_ring, 64u, sizeof(int64_t));
    if (kd_fiber_spawn(&g_sched, consumer_fn, &g_ch) < 0) return 2;
    for (int i = 0; i < N_WORKERS; i++) {
        g_args[i].ch = &g_ch;
        g_args[i].val = (int64_t)(i + 1);
        g_args[i].id = (uint32_t)i;
        if (kd_fiber_spawn(&g_sched, producer_fn, &g_args[i]) < 0) return 3;
    }
    kd_fiber_run(&g_sched);
    int64_t want = (int64_t)N_WORKERS * (int64_t)(N_WORKERS + 1) / 2;
    if (g_sched.stack_overflows != 0u) return 4;
    if (g_sched.completed_count != (uint32_t)(N_WORKERS + 1)) return 5;
    if (g_total != want) return 6;

    /* Verify uncolored alt timeout + cooperative timer park. */
    kd_fiber_chan_init(&g_timeout_ch, g_timeout_ring, 4u, sizeof(int64_t));
    if (kd_fiber_spawn(&g_sched, timeout_fn, NULL) < 0) return 7;
    kd_fiber_run(&g_sched);
    kd_fiber_shutdown(&g_sched);
    if (g_alt_rc != KD_FIBER_ALT_TIMEOUT) return 8;

    printf("FIBERS_OK count=%d total=%lld yields=%llu overflows=%u\n",
        N_WORKERS, (long long)g_total, (unsigned long long)g_sched.yield_count, g_sched.stack_overflows);
    return 0;
}
`
	src := runtimeC + "\n" + harness
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	tmpDir := t.TempDir()
	outBin := filepath.Join(tmpDir, "fibers_10k")
	res, err := c23.BuildCSource(ctx, src, c23.BuildOptions{
		OutputPath: outBin,
		OptLevel:   "-O3",
	})
	if err != nil {
		t.Fatalf("BuildCSource(fibers_10k) failed: %v", err)
	}
	if !res.AllZeroAlloc {
		t.Fatalf("expected ftlc AllZeroAlloc=true on 10k fiber runtime, facts=%s", string(res.FactsRaw))
	}

	cmd := exec.CommandContext(ctx, outBin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("fibers_10k run failed: %v stdout=%q stderr=%q", err, outBuf.String(), errBuf.String())
	}
	if !strings.HasPrefix(outBuf.String(), "FIBERS_OK count=10000 total=50005000 ") {
		t.Fatalf("unexpected fibers_10k output: %q", outBuf.String())
	}
	t.Logf("10k fibers (ftlc): size=%d B zero_alloc=%v out=%q", res.BinarySize, res.AllZeroAlloc, strings.TrimSpace(outBuf.String()))
}
