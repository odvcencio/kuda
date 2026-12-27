package c23

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/frontend"
)

func TestParForChunkWorkers(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skip(err)
	}
	const src = `pkg chunks
@budget(threads = 3)
pub func fill(out: []mut i64, lo: i64, hi: i64, bias: i64) -> void {
    par for i in lo..=hi {
        if i < 0 { continue; }
        let v: i64 = i * 7 + bias;
        out[i] = out[i] + v;
    }
}
pub func main() -> i32 {
    var data: [10000]i64;
    let bias: i64 = 9;
    par for i in 0..10000 {
        data[i] = (i as i64) + bias;
    }
    fill(data, -3, 9999, 11);
    fill(data, 4, 3, 999);
    fill(data, 0, 0, 5);
    if data[0] != 25 { return 2; }
    for i in 1..10000 {
        if data[i] != (i as i64) * 8 + 20 { return 1; }
    }
    return 0;
}
`
	mod, d, err := frontend.Compile("chunks.kd", []byte(src))
	if err != nil {
		t.Fatal(err, frontend.RenderDiagnostics([]byte(src), d))
	}
	for _, fiber := range []bool{false, true} {
		opts := DefaultOptions()
		opts.UseFibers = fiber
		opts.MaxFibers = 2
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		r, err := Run(ctx, mod, BuildOptions{NoCache: true, EmitOptions: &opts})
		if err != nil {
			t.Fatalf("fibers=%v: %v", fiber, err)
		}
		b := r.Build
		if r.ExitCode != 0 || !b.AllZeroAlloc || len(b.Facts) == 0 {
			t.Fatalf("fibers=%v exit=%d stderr=%s zero alloc=%v", fiber, r.ExitCode, r.Stderr, b.AllZeroAlloc)
		}
		if n := len(regexp.MustCompile(`"allocates"\s*:\s*null`).FindAll(b.FactsRaw, -1)); n != len(b.Facts) {
			t.Fatalf("allocates:null %d/%d", n, len(b.Facts))
		}
		for _, fact := range b.Facts {
			if fact.Allocates != nil {
				t.Fatalf("%s allocates: %+v", fact.Name, fact.Allocates)
			}
		}
		want := "pthread_create(&_kd_threads"
		pool := "_kd_jobs[3]"
		if fiber {
			want = "kd_fiber_spawn(_kd_fs, _kd_range_"
			pool = "_kd_jobs[2]"
		}
		if strings.Count(b.CSource, want) != 2 || !strings.Contains(b.CSource, pool) || strings.Contains(b.CSource, "EAGAIN") {
			t.Fatalf("expected two loops with %s and %s, without EAGAIN", want, pool)
		}
		t.Logf("fibers=%v ELF=%d B allocates:null=%d/%d", fiber, b.BinarySize, len(b.Facts), len(b.Facts))
		checkChunkSpawns(t, ctx, b.CSource, fiber)
	}
}

// Count actual successful spawns separately from the uninstrumented ELF.
// Repeat with one slot refused to check inline recovery alongside live jobs.
func checkChunkSpawns(t *testing.T, ctx context.Context, source string, fiber bool) {
	t.Helper()
	call := "pthread_create(&_kd_threads"
	expected := 7 // four default workers plus three budgeted workers
	if fiber {
		call = "kd_fiber_spawn(_kd_fs, _kd_range_"
		expected = 4
	}
	src := strings.Replace(source, "int main(void) {", "static int kd_test_main(void) {", 1)
	spawn, _, _ := strings.Cut(call, "(")
	src = strings.ReplaceAll(src, call, strings.Replace(call, spawn, "kd_probe", 1))
	// Run twice, exercising the actual runtime and then a failed spawn.
	prefix := `static int kd_attempts, kd_success, kd_refuse;
#define kd_probe(...) (++kd_attempts == kd_refuse ? -1 : kd_count(SPAWN(__VA_ARGS__)))
static int kd_count(int rc) { if (rc SUCCESS) ++kd_success; return rc; }
`
	success := "== 0"
	if fiber {
		success = ">= 0"
	}
	prefix = strings.NewReplacer("SUCCESS", success, "SPAWN", spawn).Replace(prefix)
	suffix := fmt.Sprintf(`
int main(void) {
    if (kd_test_main() || kd_attempts != %d || kd_success != %d) return 1;
    kd_attempts = kd_success = 0;
    kd_refuse = 2;
    if (kd_test_main() || kd_attempts != %d || kd_success != %d) return 2;
    return 0;
}
`, expected, expected, expected, expected-1)
	b, err := BuildCSource(ctx, prefix+src+suffix, BuildOptions{OutputPath: filepath.Join(t.TempDir(), "probe"), NoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(ctx, b.BinaryPath).CombinedOutput(); err != nil {
		t.Fatalf("spawn probe fibers=%t: %v %s", fiber, err, out)
	}
	t.Logf("fibers=%v successful spawns=%d, injected failures=1 recovered", fiber, expected)
}
