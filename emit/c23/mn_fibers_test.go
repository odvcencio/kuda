package c23_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

func runMNFibers(t *testing.T, slots int, harness string) string {
	t.Helper()
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	runtimeC := c23.EmitFiberRuntimeC23(c23.FiberBudget{MaxFibers: slots, StackBytes: 4096, WorkerThreads: 4})
	lines := strings.Count(runtimeC, "\n")
	if lines >= 800 {
		t.Fatalf("emitted %d runtime lines", lines)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	b, err := c23.BuildCSource(ctx, runtimeC+harness, c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "mn"), OptLevel: "-O3", NoCache: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	nulls := len(regexp.MustCompile(`"allocates"\s*:\s*null`).FindAll(b.FactsRaw, -1))
	if !b.AllZeroAlloc || nulls == 0 || nulls != len(b.Facts) {
		t.Fatalf("zero-allocation proof failed (%d of %d functions)", nulls, len(b.Facts))
	}
	start := time.Now()
	out, err := execFiberBin(ctx, b.BinaryPath)
	elapsed := time.Since(start)
	t.Logf("runtime=%d lines ELF=%d B time=%.3f ms allocates:null=%d/%d %s",
		lines, b.BinarySize, float64(elapsed)/float64(time.Millisecond), nulls, len(b.Facts), strings.TrimSpace(out))
	if err != nil {
		t.Fatalf("fiber harness: %v", err)
	}
	return out
}

func TestMNFibersWorkStealingMultiCore(t *testing.T) {
	const harness = `
#include <stdio.h>
static kd_fiber_sched_t s;
static uint64_t results[256];

static void mix(kd_fiber_sched_t *sched, void *arg) {
    uint64_t *result = (uint64_t *)arg;
    uint64_t x = *result;
    for (int i = 0; i < 80000; ++i) {
        x ^= x << 13;
        x ^= x >> 7;
        x ^= x << 17;
    }
    kd_fiber_yield(sched);
    *result = x;
}

int main(void) {
    kd_fiber_init(&s);
    for (unsigned i = 0; i < 256; ++i) {
        results[i] = i + 1u;
        if (kd_fiber_spawn(&s, mix, &results[i]) < 0) return 1;
    }
    kd_fiber_run(&s);
    uint64_t sum = 0;
    for (unsigned i = 0; i < 256; ++i) sum += results[i];
    printf("sum=%llu worker_count=%u workers_used=%u steals=%llu completed=%u overflows=%u\n",
        (unsigned long long)sum, s.worker_count, s.workers_used, (unsigned long long)s.steals,
        s.completed_count, s.stack_overflows);
    kd_fiber_shutdown(&s);
    if (s.worker_count != 4 || s.workers_used < 2 || !s.steals) return 2;
    if (s.completed_count != 256 || s.stack_overflows) return 3;
    return 0;
}
`
	var want uint64
	for i := 1; i <= 256; i++ {
		x := uint64(i)
		for j := 0; j < 80000; j++ {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
		}
		want += x
	}
	if out := runMNFibers(t, 256, harness); !strings.HasPrefix(out, fmt.Sprintf("sum=%d ", want)) {
		t.Fatalf("expected sum %d, got %q", want, out)
	}
}

func TestMNFibers10kChannelsAndAltTimeout(t *testing.T) {
	const harness = `
#include <stdio.h>
static kd_fiber_sched_t s;
static kd_fiber_chan_t data, idle;
static uint32_t ring[8], empty[1], values[10000];
static bool seen[10000];
static uint64_t sum;
static int32_t g_alt_rc;

static void produce(kd_fiber_sched_t *sched, void *arg) {
    if (!kd_fiber_chan_send(sched, &data, arg)) __builtin_trap();
}

static void consume(kd_fiber_sched_t *sched, void *arg) {
    (void)arg;
    uint32_t v = 0;
    kd_fiber_alt_arm_t arms[2] = {
        { .ch = &idle, .buf = &v, .op = KD_FIBER_ALT_RECV },
        { .ch = &data, .buf = &v, .op = KD_FIBER_ALT_RECV },
    };
    for (unsigned i = 0; i < 10000; ++i) {
        if (kd_fiber_alt(sched, arms, 2, -1) != 1) __builtin_trap();
        if (!v || v > 10000 || seen[v - 1]) __builtin_trap();
        seen[v - 1] = true;
        sum += v;
    }
    int64_t start = kd_fiber_now_ns();
    g_alt_rc = kd_fiber_alt(sched, arms, 2, 5000000LL);
    if (kd_fiber_now_ns() - start < 5000000LL) __builtin_trap();
}

int main(void) {
    kd_fiber_init(&s);
    kd_fiber_chan_init(&data, (uint8_t *)ring, 8, sizeof(uint32_t));
    kd_fiber_chan_init(&idle, (uint8_t *)empty, 1, sizeof(uint32_t));
    if (kd_fiber_spawn(&s, consume, NULL) < 0) return 1;
    for (unsigned i = 0; i < 10000; ++i) {
        values[i] = i + 1;
        if (kd_fiber_spawn(&s, produce, &values[i]) < 0) return 2;
    }
    kd_fiber_run(&s);
    printf("worker_count=%u workers_used=%u steals=%llu yields=%llu sum=%llu completed=%u overflows=%u alt=%d\n",
        s.worker_count, s.workers_used, (unsigned long long)s.steals, (unsigned long long)s.yield_count,
        (unsigned long long)sum, s.completed_count, s.stack_overflows, (int)g_alt_rc);
    if (s.active_count || s.completed_count != 10001 || s.stack_overflows || sum != 50005000) return 3;
    if (g_alt_rc != KD_FIBER_ALT_TIMEOUT || idle.wait_recv || data.wait_recv || data.wait_send) return 4;
    kd_fiber_chan_destroy(&data);
    kd_fiber_chan_destroy(&idle);
    kd_fiber_shutdown(&s);
    return 0;
}
`
	runMNFibers(t, 10008, harness)
}

func TestDefaultRuntimeIsMNFibersAndHelloCellZeroRegression(t *testing.T) {
	opts := c23.DefaultOptions()
	if !opts.UseFibers || opts.FiberWorkers != 0 {
		t.Fatal("default runtime must use adaptive fibers")
	}
	const src = `pkg mn_default
func main() -> i32 uses /io/stdout:wo {
    let ch: chan<i64> = chan<i64>(1);
    var answer: i64 = 0;
    par {
        { ch <- 42; }
        { answer = <-ch; }
    }
    println(answer);
    if answer == 42 { return 0; }
    return 1;
}
`
	mod, diags, err := frontend.Compile("mn_default.kd", []byte(src))
	if err != nil {
		t.Fatal(err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	for _, test := range []struct{ budget, override, want int }{
		{0, 0, 4}, {2, 0, 2}, {90, 0, 64}, {2, 1, 1}, {1, 8, 8}, {2, 90, 64},
	} {
		mod.Funcs[0].Attrs = nil
		if test.budget > 0 {
			mod.Funcs[0].Attrs = []string{fmt.Sprintf("budget(threads = %d)", test.budget)}
		}
		opts.FiberWorkers = test.override
		e, err := c23.Emit(mod, opts)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(e.Source, fmt.Sprintf("KD_FIBER_WORKER_THREADS = %du", test.want)) {
			t.Fatalf("incorrect worker selection for %+v", test)
		}
		if test.want == 1 {
			assertNoPthreadRuntime(t, e.Source)
		}
	}
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir := t.TempDir()
	kuda := filepath.Join(dir, "kuda")
	build := exec.CommandContext(ctx, "go", "build", "-o", kuda, "../../cmd/kuda")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v %s", err, out)
	}
	program := filepath.Join(dir, "mn_default.kd")
	if err := os.WriteFile(program, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	// Capture the actual input to the compiler for each CLI invocation.
	wrapper := filepath.Join(dir, "capture")
	const capture = `#!/bin/sh
set -eu
for arg do
    case "$arg" in *.c) cp "$arg" "$KD_CAPTURE" ;; esac
done
exec "$KD_COMPILER" "$@"
`
	if err := os.WriteFile(wrapper, []byte(capture), 0700); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"run", "build"} {
		for _, mode := range []string{"default", "pthread"} {
			name := action + "-" + mode
			cfile := filepath.Join(dir, name+".c")
			args := []string{action, "--no-cache"}
			if mode == "pthread" {
				args = append(args, "--runtime=pthread")
			}
			if action == "build" {
				args = append(args, "-o", filepath.Join(dir, name))
			}
			cmd := exec.CommandContext(ctx, kuda, append(args, program)...)
			cmd.Env = append(os.Environ(), "FTLC="+wrapper, "KD_COMPILER="+ftlc, "KD_CAPTURE="+cfile)
			out, err := cmd.CombinedOutput()
			if err != nil || (action == "run" && strings.TrimSpace(string(out)) != "42") {
				t.Fatalf("%s: %v output=%q", name, err, out)
			}
			b, err := os.ReadFile(cfile)
			if err != nil {
				t.Fatal(err)
			}
			c := string(b)
			if strings.Contains(c, "KD_FIBER_RUNTIME_INCLUDED") != (mode == "default") ||
				!strings.Contains(c, "pthread_create") ||
				(mode == "default" && !strings.Contains(c, "KD_FIBER_WORKER_THREADS = 4u")) {
				t.Fatalf("%s selected wrong runtime", name)
			}
		}
	}
	hello, err := c23.Build(ctx, loadHelloCell(t), c23.BuildOptions{OutputPath: filepath.Join(dir, "hello"), NoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if hello.BinarySize != 1280 || !hello.AllZeroAlloc {
		t.Fatalf("hello_cell ELF=%d B zero_alloc=%t", hello.BinarySize, hello.AllZeroAlloc)
	}
	for _, marker := range []string{"KD_FIBER_RUNTIME_INCLUDED", "KUDA_NEED_CONCURRENCY", "pthread"} {
		if strings.Contains(hello.CSource, marker) {
			t.Fatalf("hello_cell includes %s", marker)
		}
	}
	t.Logf("hello_cell ELF=%d B zero_alloc=%t", hello.BinarySize, hello.AllZeroAlloc)
}
