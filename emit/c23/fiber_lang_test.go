package c23_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

func compileAndRunKDWithOpts(t *testing.T, name, src string, emitOpts c23.Options) *c23.RunResult {
	t.Helper()
	mod, diags, err := frontend.Compile(name, []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile(%s) failed: %v\n%s", name, err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	werror := true
	rr, err := c23.Run(ctx, mod, c23.BuildOptions{
		EmitOptions:       &emitOpts,
		OptLevel:          "-O3",
		WarningsAsErrors:  &werror,
		NoCache:           true,
		SourceBytes:       []byte(src),
		VerifyAssertFacts: true,
	})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run(%s, fibers=%v) failed: %v\nC source:\n%s", name, emitOpts.UseFibers, err, csrc)
	}
	return rr
}

func assertNoPthreadRuntime(t *testing.T, cSrc string) {
	t.Helper()
	if strings.Contains(cSrc, "<pthread.h>") {
		t.Fatalf("fiber C23 output must NOT include <pthread.h>")
	}
	if strings.Contains(cSrc, "KUDA_NEED_CONCURRENCY") {
		t.Fatalf("fiber C23 output must NOT define KUDA_NEED_CONCURRENCY (would pull -lpthread)")
	}
	if !strings.Contains(cSrc, "KD_FIBER_RUNTIME_INCLUDED") || !strings.Contains(cSrc, "KD_FIBER_LANG_RUNTIME") {
		t.Fatalf("fiber C23 output missing cooperative fiber runtime markers")
	}
}

func TestFiberLangParChanAltParityWithPthread(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	const src = `
pkg fiber_parity

pub func main() -> i32 {
    let ch: chan<i64> = chan<i64>(16);
    let ch2: chan<i64> = chan<i64>(16);
    var def_hit: i64 = 0;
    var sum: i64 = 0;
    var reply_sum: i64 = 0;

    // 1. Default arm fires immediately on empty channel.
    alt {
        v := <-ch => { def_hit = v; },
        _ => { def_hit = 77; },
    }

    // 2. Backpressure + ping-pong across cooperative fibers (cap=16, 200 items).
    par {
        {
            for i in 1..=200 {
                ch <- (i as i64);
                let ack: i64 = <-ch2;
                reply_sum = reply_sum + ack;
            }
        }
        {
            for j in 0..200 {
                let v: i64 = <-ch;
                sum = sum + v;
                ch2 <- (v * 2);
            }
        }
    }

    println(def_hit);
    println(sum);
    println(reply_sum);
    if def_hit == 77 && sum == 20100 && reply_sum == 40200 {
        return 0;
    }
    return 1;
}
`
	fiberOpts := c23.DefaultOptions()
	pthreadOpts := c23.DefaultOptions()
	pthreadOpts.UseFibers = false
	fiberOpts.FiberWorkers = 1
	fiberOpts.MaxFibers = 64
	fiberOpts.FiberStackBytes = 8192

	rrPthread := compileAndRunKDWithOpts(t, "fiber_parity.kd", src, pthreadOpts)
	rrFiber := compileAndRunKDWithOpts(t, "fiber_parity.kd", src, fiberOpts)

	assertNoPthreadRuntime(t, rrFiber.Build.CSource)
	if !rrFiber.Build.AllZeroAlloc {
		t.Fatalf("expected fiber build AllZeroAlloc=true (allocates: null)")
	}
	if rrFiber.ExitCode != rrPthread.ExitCode || rrFiber.Stdout != rrPthread.Stdout {
		t.Fatalf("fiber/pthread parity mismatch:\nfiber:   exit=%d stdout=%q stderr=%q\npthread: exit=%d stdout=%q stderr=%q",
			rrFiber.ExitCode, rrFiber.Stdout, rrFiber.Stderr,
			rrPthread.ExitCode, rrPthread.Stdout, rrPthread.Stderr)
	}
	want := "77\n20100\n40200\n"
	if rrFiber.ExitCode != 0 || rrFiber.Stdout != want {
		t.Fatalf("unexpected fiber output: exit=%d stdout=%q want=%q", rrFiber.ExitCode, rrFiber.Stdout, want)
	}
	t.Logf("fiber_parity.kd: fiber_elf=%d B (%s) vs pthread_elf=%d B (%s), zero_alloc=%v",
		rrFiber.Build.BinarySize, rrFiber.Duration.Round(time.Microsecond),
		rrPthread.Build.BinarySize, rrPthread.Duration.Round(time.Microsecond),
		rrFiber.Build.AllZeroAlloc)
}

func TestFiberLangAltTimeoutAndNestedPar(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	const src = `
pkg fiber_timeout

pub func worker_send(ch: chan<i64>, base: i64, count: i64) -> void {
    for i in 0..count {
        ch <- (base + (i as i64));
    }
}

pub func main() -> i32 {
    let idle: chan<i64> = chan<i64>(16);
    let ch1: chan<i64> = chan<i64>(128);
    let ch2: chan<i64> = chan<i64>(16);
    var timeout_hit: i64 = 0;
    var nested_val: i64 = 0;
    var sent_ok: i64 = 0;
    var total: i64 = 0;

    // 1. Timeout fires cleanly on an idle channel (5ms).
    alt {
        v := <-idle => { timeout_hit = v; },
        timeout(5ms) => { timeout_hit = 42; },
    }

    // 2. Nested par + alt send arm + 4-producer fan-in across cooperative fibers
    //    (cap=128 exercises ext_ring > KUDA_CHAN_INLINE_CAP=64).
    par {
        {
            par {
                { nested_val = 99; }
                {
                    let val: i64 = 10;
                    alt {
                        ch2 <- val => { sent_ok = 1; },
                        _ => { sent_ok = 88; },
                    }
                }
            }
        }
        {
            let got: i64 = <-ch2;
            assert(got == 10);
        }
        { worker_send(ch1, 1, 50); }
        { worker_send(ch1, 51, 50); }
        { worker_send(ch1, 101, 50); }
        { worker_send(ch1, 151, 50); }
        {
            var got_n: i64 = 0;
            while got_n < 200 {
                alt {
                    a := <-ch1 => {
                        total = total + a;
                        got_n = got_n + 1;
                    },
                    timeout(50ms) => {
                        got_n = 9999;
                    },
                }
            }
        }
    }

    // 3. Timeout-only alt inside fiber context waits cleanly.
    var fiber_to: i64 = 0;
    par {
        {
            alt {
                x := <-idle => { fiber_to = x; },
                timeout(5ms) => { fiber_to = 55; },
            }
        }
        {
            ch2 <- 7;
            let _z: i64 = <-ch2;
        }
    }

    println(timeout_hit);
    println(nested_val);
    println(sent_ok);
    println(total);
    println(fiber_to);
    if timeout_hit == 42 && nested_val == 99 && sent_ok == 1 && total == 20100 && fiber_to == 55 {
        return 0;
    }
    return 1;
}
`
	fiberOpts := c23.DefaultOptions()
	pthreadOpts := c23.DefaultOptions()
	pthreadOpts.UseFibers = false
	fiberOpts.FiberWorkers = 1
	fiberOpts.MaxFibers = 64
	fiberOpts.FiberStackBytes = 8192

	rrPthread := compileAndRunKDWithOpts(t, "fiber_timeout.kd", src, pthreadOpts)
	rrFiber := compileAndRunKDWithOpts(t, "fiber_timeout.kd", src, fiberOpts)

	assertNoPthreadRuntime(t, rrFiber.Build.CSource)
	if !rrFiber.Build.AllZeroAlloc {
		t.Fatalf("expected fiber timeout build AllZeroAlloc=true")
	}
	if rrFiber.ExitCode != rrPthread.ExitCode || rrFiber.Stdout != rrPthread.Stdout {
		t.Fatalf("fiber/pthread mismatch:\nfiber:   exit=%d stdout=%q stderr=%q\npthread: exit=%d stdout=%q stderr=%q",
			rrFiber.ExitCode, rrFiber.Stdout, rrFiber.Stderr,
			rrPthread.ExitCode, rrPthread.Stdout, rrPthread.Stderr)
	}
	want := "42\n99\n1\n20100\n55\n"
	if rrFiber.ExitCode != 0 || rrFiber.Stdout != want {
		t.Fatalf("unexpected fiber output: exit=%d stdout=%q want=%q", rrFiber.ExitCode, rrFiber.Stdout, want)
	}
	t.Logf("fiber_timeout.kd: fiber_elf=%d B (%s) vs pthread_elf=%d B (%s), zero_alloc=%v",
		rrFiber.Build.BinarySize, rrFiber.Duration.Round(time.Microsecond),
		rrPthread.Build.BinarySize, rrPthread.Duration.Round(time.Microsecond),
		rrFiber.Build.AllZeroAlloc)
}

func TestFiberLangSingleThreadedNoFiberRuntime(t *testing.T) {
	srcBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "hello_cell.kd"))
	if err != nil {
		t.Fatalf("read examples/hello_cell.kd: %v", err)
	}
	mod, diags, err := frontend.Compile("hello_cell.kd", srcBytes)
	if err != nil {
		t.Fatalf("frontend.Compile(hello_cell.kd): %v\n%s", err, frontend.RenderDiagnostics(srcBytes, diags))
	}
	emitted, err := c23.Emit(mod, c23.DefaultOptions())
	if err != nil {
		t.Fatalf("Emit(hello_cell.kd, UseFibers=true): %v", err)
	}
	if strings.Contains(emitted.Source, "KD_FIBER_RUNTIME_INCLUDED") ||
		strings.Contains(emitted.Source, "KUDA_NEED_CONCURRENCY") ||
		strings.Contains(emitted.Source, "<pthread.h>") {
		t.Fatalf("single-threaded hello_cell.kd must NOT emit fiber or pthread runtime")
	}
}

func TestFiberLangAltClosedExitsAndBoundedTimeoutYields(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	// 1. All-closed alt drains buffered items first, then exits cleanly without hanging.
	runtimeC := c23.EmitFiberRuntimeC23(c23.FiberBudget{MaxFibers: 8, StackBytes: 4096})
	const harness = `
#include <stdio.h>
static kd_fiber_sched_t g_s;
static uint8_t g_r1[4 * sizeof(int64_t)];
static uint8_t g_r2[4 * sizeof(int64_t)];
static kd_fiber_chan_t g_c1, g_c2;
static int64_t g_drained = 0;
static int32_t g_closed_rc = 0;
static int32_t g_to_rc = 0;
static uint64_t g_to_yields = 0;

static void closed_alt_fn(kd_fiber_sched_t *s, void *arg) {
    (void)arg;
    int64_t v = 0;
    kd_fiber_alt_arm_t arms[2] = {
        { .ch = &g_c1, .buf = &v, .op = KD_FIBER_ALT_RECV },
        { .ch = &g_c2, .buf = &v, .op = KD_FIBER_ALT_RECV },
    };
    int32_t r1 = kd_fiber_alt(s, arms, 2u, -1);
    if (r1 == 0) g_drained = v;
    g_closed_rc = kd_fiber_alt(s, arms, 2u, -1);
}

static void timeout_yield_fn(kd_fiber_sched_t *s, void *arg) {
    (void)arg;
    uint64_t y0 = s->yield_count;
    int64_t v = 0;
    kd_fiber_alt_arm_t arm = { .ch = &g_c2, .buf = &v, .op = KD_FIBER_ALT_RECV };
    g_to_rc = kd_fiber_alt(s, &arm, 1u, 5000000LL);
    g_to_yields = s->yield_count - y0;
}

int main(void) {
    kd_fiber_init(&g_s);
    kd_fiber_chan_init(&g_c1, g_r1, 4u, sizeof(int64_t));
    kd_fiber_chan_init(&g_c2, g_r2, 4u, sizeof(int64_t));
    int64_t seed = 123;
    (void)kd_fiber_chan_try_send(&g_s, &g_c1, &seed);
    kd_fiber_chan_close(&g_s, &g_c1);
    kd_fiber_chan_close(&g_s, &g_c2);
    if (kd_fiber_spawn(&g_s, closed_alt_fn, NULL) < 0) return 2;
    kd_fiber_run(&g_s);
    if (g_drained != 123 || g_closed_rc != KD_FIBER_ALT_NONE) return 3;

    /* Re-open c2 and verify 5ms fiber-level alt timeout parks instead of busy-spinning. */
    kd_fiber_chan_init(&g_c2, g_r2, 4u, sizeof(int64_t));
    if (kd_fiber_spawn(&g_s, timeout_yield_fn, NULL) < 0) return 4;
    kd_fiber_run(&g_s);
    if (g_to_rc != KD_FIBER_ALT_TIMEOUT) return 5;
    if (g_to_yields == 0u || g_to_yields > 8u) return 6;
    printf("FIBER_ALT_OK drained=%lld closed_rc=%d to_rc=%d to_yields=%llu\n",
        (long long)g_drained, (int)g_closed_rc, (int)g_to_rc, (unsigned long long)g_to_yields);
    return 0;
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	outBin := filepath.Join(t.TempDir(), "fiber_alt_bounds")
	res, err := c23.BuildCSource(ctx, runtimeC+"\n"+harness, c23.BuildOptions{
		OutputPath: outBin,
		OptLevel:   "-O3",
	})
	if err != nil {
		t.Fatalf("BuildCSource(fiber_alt_bounds): %v", err)
	}
	if !res.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true on fiber_alt_bounds")
	}
	out, err := execFiberBin(ctx, outBin)
	if err != nil {
		t.Fatalf("fiber_alt_bounds failed: %v out=%q", err, out)
	}
	t.Logf("fiber_alt_bounds: %s", strings.TrimSpace(out))
}

func TestFiberLangFailClosedDeadlockAndSpawnExhaustion(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	fiberOpts := c23.DefaultOptions()
	fiberOpts.UseFibers = true
	fiberOpts.MaxFibers = 8
	fiberOpts.FiberStackBytes = 4096

	// 1. Main-level blocking alt on open empty channel traps EDEADLK (35) instead of spinning forever.
	const mainAltDeadlock = `
pkg main_alt_deadlock
pub func main() -> i32 {
    let ch: chan<i64> = chan<i64>(4);
    alt {
        v := <-ch => { println(v); },
    }
    return 0;
}
`
	if rr := compileAndRunKDWithOpts(t, "main_alt_deadlock.kd", mainAltDeadlock, fiberOpts); rr.ExitCode != 35 {
		t.Fatalf("main blocking alt: exit=%d, want 35 (EDEADLK)", rr.ExitCode)
	}

	// 2. Top-level par deadlock traps EDEADLK (35) instead of returning partial state.
	const parDeadlock = `
pkg par_deadlock
pub func main() -> i32 {
    let c1: chan<i64> = chan<i64>(4);
    let c2: chan<i64> = chan<i64>(4);
    par {
        { let _a: i64 = <-c1; }
        { let _b: i64 = <-c2; }
    }
    return 0;
}
`
	if rr := compileAndRunKDWithOpts(t, "par_deadlock.kd", parDeadlock, fiberOpts); rr.ExitCode != 35 {
		t.Fatalf("top-level par deadlock: exit=%d, want 35 (EDEADLK)", rr.ExitCode)
	}

	// 3. Spawn exhaustion checks _kd_pfail BEFORE join_group and traps EAGAIN (11) without hanging.
	exhaustOpts := fiberOpts
	exhaustOpts.MaxFibers = 1
	const parExhaust = `
pkg par_exhaust
pub func main() -> i32 {
    let c1: chan<i64> = chan<i64>(4);
    par {
        { let _a: i64 = <-c1; }
        { c1 <- 1; }
    }
    return 0;
}
`
	if rr := compileAndRunKDWithOpts(t, "par_exhaust.kd", parExhaust, exhaustOpts); rr.ExitCode != 11 {
		t.Fatalf("par spawn exhaustion: exit=%d, want 11 (EAGAIN)", rr.ExitCode)
	}
}

func execFiberBin(ctx context.Context, path string) (string, error) {
	cmd := exec.CommandContext(ctx, path)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
