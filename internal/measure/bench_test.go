package measure

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

const kernel = `pkg sound

func process(seed: usize) -> usize {
    var x = seed
    for i in 0..4096 {
        x = (x ^ (x >> 7)) + (i as usize)
    }
    return x
}

@performance(p99 = 1s, allocs = 0)
bench "render 128 frames" (b: &mut Bench) {
    arena scratch(4KiB) {
        let frame = arena.alloc_bytes(scratch, 128)
        b.ResetTimer()
        for i in 0..b.N {
            b.Consume(process(frame.len + i))
        }
        b.StopTimer()
    }
}

@bench
func Small() -> usize { return process(8) }

func bench_arena() {
    arena scratch(4KiB) {
        let buf = arena.alloc_bytes(scratch, 128)
        assert(buf.len == 128)
    }
}
test "correct" { assert(process(8) != 0) }
test "fails" { assert(false) }
func main() { assert(process(8) != 0) }
`

func build(t *testing.T, src string) *ir.Module {
	t.Helper()
	m, _, err := frontend.Compile("sound.kd", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func selectOne(t *testing.T, m *ir.Module, tests bool, re string) []Case {
	t.Helper()
	cases, err := Discover(m, tests, regexp.MustCompile(re))
	if err != nil || len(cases) != 1 {
		t.Fatalf("%s: %#v %v", re, cases, err)
	}
	return cases
}
func native(t *testing.T) Options {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native runner requires POSIX")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip(err)
	}
	return Options{Target: "bin", Duration: 40 * time.Millisecond, Count: 3, Timeout: 25 * time.Second}
}
func runOne(t *testing.T, m *ir.Module, name string, o Options) Result {
	t.Helper()
	rep, err := Run(context.Background(), m, selectOne(t, m, o.Tests, name), o)
	if err != nil {
		t.Fatal(err)
	}
	return rep.Benchmarks[0]
}
func TestDiscoveryAndRelease(t *testing.T) {
	m := build(t, kernel)
	cases, err := Discover(m, false, nil)
	if err != nil || len(cases) != 3 || cases[0].Name != "render 128 frames" || !cases[0].Manual || cases[0].Budget.P99 != time.Second {
		t.Fatal(cases, err)
	}
	src, err := c23.Emit(m, c23.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"KD_OBSERVE", "KD_LINE", "kd_bench_", "kd_top", "kd_record_event", "kd_sample_stack", "bench_arena"} {
		if strings.Contains(src.Source, bad) {
			t.Errorf("release contains %s", bad)
		}
	}
	if len(src.Sites) > 0 {
		t.Fatal("release carries instrumentation")
	}
	for _, bad := range []string{
		strings.Replace(kernel, "&mut Bench", "u32", 1),
		strings.Replace(kernel, "ResetTimer()", "ResetTimer(3)", 1),
		strings.Replace(kernel, "StopTimer", "StartTimerr", 1),
	} {
		if _, _, err := frontend.Compile("bad.kd", []byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestNativeProfile(t *testing.T) {
	o := native(t)
	o.Profile = "cpu"
	o.Duration = 100 * time.Millisecond
	r := runOne(t, build(t, kernel), "render", o)
	if r.Iterations < 3 || r.Median <= 0 || r.Latency == nil || r.Latency.Count < 100 || r.Profile.Samples == 0 || r.Profile.Dropped != 0 || r.Allocs == nil || *r.Allocs != 0 || len(r.Failures) > 0 {
		t.Fatalf("%+v profile=%+v", r, r.Profile)
	}
	var raw bytes.Buffer
	if err := r.Profile.Write(&raw); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cpu.pprof")
	if err := os.WriteFile(path, raw.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "tool", "pprof", "-raw", path).CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("process")) || !bytes.Contains(out, []byte("sound.kd")) || !bytes.Contains(out, []byte("render 128 frames")) {
		t.Fatalf("%v\n%s", err, out)
	}
}
func TestAllocationAndLatencyBudgets(t *testing.T) {
	o := native(t)
	o.Iterations = 100
	o.Profile = "allocs"
	m := build(t, strings.Replace(kernel, "func bench_arena", "@performance(allocs = 0)\nfunc bench_arena", 1))
	r := runOne(t, m, "arena", o)
	if *r.Bytes != 128 || *r.Allocs != 1 || r.PeakArena != 128 || len(r.Failures) != 1 || r.Profile.Samples != 100 || r.Profile.Hotspots[0].Value != 12800 {
		t.Fatal(r)
	}
	o.Profile = "realtime"
	o.Deadline = time.Nanosecond
	r = runOne(t, m, "Small", o)
	if len(r.Failures) != 1 || r.Latency.Misses == 0 || r.Profile.Samples != 100 {
		t.Fatal(r)
	}
}
func TestNativeTestsAndIsolation(t *testing.T) {
	o := native(t)
	o.Cover = true
	o.Tests = true
	m := build(t, kernel)
	r := runOne(t, m, "correct", o)
	if len(r.Coverage) == 0 {
		t.Fatal("missing coverage")
	}
	for _, site := range r.Coverage {
		if site.Hits == 0 || site.Function == "fails" {
			t.Fatal(site)
		}
	}
	if _, err := Run(t.Context(), m, selectOne(t, m, true, "fails"), o); err == nil {
		t.Fatal("failed assertion passed")
	}
	o.Timeout = time.Nanosecond
	if _, err := Run(t.Context(), m, selectOne(t, m, true, "correct"), o); err == nil {
		t.Fatal("deadline ignored")
	}
}
func TestBudgetAndComparison(t *testing.T) {
	for _, bad := range []string{"performance", "performance(allocs=-1)", "performance(p99=no)", "performance(foo=3)", "performance(p99=5ms,p99=1ms)"} {
		if _, err := budget([]string{bad}); err == nil {
			t.Fatal(bad)
		}
	}
	base := Report{Version: 1, Target: "bin", Host: "a", Compiler: "cc", Benchmarks: []Result{{ID: "example/x", Name: "x", Samples: []float64{95, 100, 101}}}}
	cur := Report{Version: 1, Target: "bin", Host: "a", Compiler: "cc", Benchmarks: []Result{{ID: "example/x", Name: "x", Samples: []float64{120, 125, 126}, Median: 125}}}
	if err := cur.Compare(base, 5); err != nil || len(cur.Benchmarks[0].Failures) != 1 || *cur.Benchmarks[0].Delta != 25 {
		t.Fatal(err, cur)
	}
	cur.Benchmarks[0].Samples[0] = 99
	cur.Benchmarks[0].Failures = nil
	if err := cur.Compare(base, 5); err != nil || len(cur.Benchmarks[0].Failures) != 0 {
		t.Fatal(err, cur)
	}
	cur.Host = "different"
	if err := cur.Compare(base, 5); err == nil {
		t.Fatal("accepted different machine")
	}
}
func TestRejectBadTelemetry(t *testing.T) {
	for _, data := range []string{"event 1 0 7\ndone\n", "lat 2\n", "sample 0 0 0 0 0\ndone\n", "dropped 1\ndone\n"} {
		if _, err := parseMeasurements(strings.NewReader(data), nil, "heap", &Result{}); err == nil {
			t.Error(data)
		}
	}
}
func TestBackendMatrix(t *testing.T) {
	for _, target := range []string{"gopkg", "wasm32"} {
		t.Run(target, func(t *testing.T) {
			o := native(t)
			if _, err := exec.LookPath("node"); err != nil && target == "wasm32" {
				t.Skip(err)
			}
			o.Target = target
			o.Iterations = 512
			m, _, err := frontend.Compile("small.kd", []byte("pkg simple\nbench \"process\" { assert(2 + 2 == 4) }\n"))
			if err != nil {
				t.Fatal(err)
			}
			r := runOne(t, m, "process", o)
			if r.Iterations != 1536 || len(r.Samples) != 3 || r.Median <= 0 {
				t.Fatal(r)
			}
		})
	}
}

func TestCallbackBudgetInsideBenchmark(t *testing.T) {
	o := native(t)
	o.Iterations = 200
	m := build(t, `pkg demo
@performance(p99 = 1s, allocs = 0)
func Render(n: usize) {
    arena block(4KiB) {
        let v = arena.alloc_bytes(block, n)
        assert(v.len == n)
    }
}
bench "engine" { Render(128) }
`)
	r := runOne(t, m, "engine", o)
	if len(r.Contracts) != 1 || r.Contracts[0].Function != "Render" || r.Contracts[0].Calls != 200 || r.Contracts[0].MaxAllocs != 1 || len(r.Failures) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestTransferAndBlockingProfiles(t *testing.T) {
	o := native(t)
	o.Iterations = 64
	m := build(t, `pkg sound
func bench_io() {
    mount("memfs:/demo", "/gpu", 0)
    let f: Fid = p9.open("/gpu/frame", 2)
    assert(p9.write(f, "abcd") == 4)
    p9.clunk(f)
}
@budget(threads = 2)
func bench_pipe() {
    let ch: chan<i64> = chan<i64>(1)
    var sum: i64
    par {
        { for i in 1..=10 { ch <- (i as i64) } }
        { for j in 0..10 { let item: i64 = <-ch
            sum = sum + item } }
    }
    assert(sum == 55)
}
`)
	for _, mode := range []string{"cap", "gpu"} {
		o.Profile = mode
		p := runOne(t, m, "bench_io", o).Profile
		if p.Samples != 64 || p.Hotspots[0].Value != 256 || p.TransferNS <= 0 || p.TransferNS != p.Hotspots[0].ElapsedNS {
			t.Errorf("%s: %+v", mode, p)
		}
	}
	o.Profile = "block"
	p := runOne(t, m, "bench_pipe", o).Profile
	if p.Samples == 0 || p.Hotspots[0].Function != "bench_pipe" || p.Hotspots[0].Line == 0 {
		t.Fatalf("%+v", p)
	}
}

func TestFormatNamedBenchmark(t *testing.T) {
	src, err := frontend.Format([]byte(kernel))
	if err != nil || !bytes.Contains(src, []byte(`bench "render 128 frames" (b: &mut Bench)`)) {
		t.Fatalf("%v: %s", err, src)
	}
	second, err := frontend.Format(src)
	if err != nil || !bytes.Equal(src, second) {
		t.Fatalf("non-idempotent benchmark format %v\n%s", err, second)
	}
	build(t, string(src))
}

func TestRequireCalibratedLoop(t *testing.T) {
	for _, body := range []string{"b.Consume(42)", "for i in 0..=b.N { b.Consume(i) }", "for i in 0..b.N {}\nfor i in 0..b.N {}"} {
		_, _, err := frontend.Compile("bad.kd", []byte("pkg demo\nbench \"bad\" (b: &mut Bench) { "+body+" }\n"))
		if err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("invalid benchmark passed: %s (%v)", body, err)
		}
	}
}

func TestBenchmarkFactEntry(t *testing.T) {
	o := native(t)
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	o.Iterations = 40
	src := strings.Replace(kernel, "func process", "@assert_fact(allocates == none)\nfunc process", 1)
	runOne(t, build(t, src), "render", o)
	m := build(t, strings.Replace(src, "allocates == none", "code_bytes <= 1", 1))
	if _, err := Run(t.Context(), m, selectOne(t, m, false, "render"), o); err == nil || !strings.Contains(err.Error(), "failed: got") {
		t.Fatalf("expected FTLC code size evidence, got %v", err)
	}
}

func TestBudgetDoesNotRegisterCallback(t *testing.T) {
	m := build(t, "pkg app\n@performance(allocs = 0)\nfunc Render() {}\nbench \"process\" { Render() }\n")
	selectOne(t, m, false, ".")
}

func TestCompiledGoTestEntry(t *testing.T) {
	opt := native(t)
	opt.Tests = true
	opt.Target = "gopkg"
	m := build(t, kernel)
	runOne(t, m, "correct", opt)
	if _, err := Run(t.Context(), m, selectOne(t, m, true, "fails"), opt); err == nil || !strings.Contains(err.Error(), "kuda: assertion failed") {
		t.Fatalf("expected a real failed assertion, got %v", err)
	}
	// Promoting one entry for code generation must leave discovery intact.
	selectOne(t, m, true, "correct")
}

func TestIncompleteMeasuredLoop(t *testing.T) {
	o := native(t)
	o.Iterations = 1000
	for _, body := range []string{
		"for i in 0..b.N { b.Consume(i)\nbreak }",
		"for i in 0..b.N { if i==1 { return } }",
		"if b.N==2 { for i in 0..b.N { b.Consume(i) } }",
		"for j in 0..2 { for i in 0..b.N { b.Consume(i) } }",
		"for i in 0..b.N { b.ResetTimer() }",
		"b.StopTimer()\nfor i in 0..b.N { b.Consume(i) }",
	} {
		m := build(t, "pkg demo\nbench \"sample\" (b: &mut Bench) { "+body+" }\n")
		if _, err := Run(t.Context(), m, selectOne(t, m, false, "sample"), o); err == nil || !strings.Contains(err.Error(), "invalid benchmark") {
			t.Errorf("miscount for %s: %v", body, err)
		}
	}
	// Inner loops can exit early as long as the outer loop is complete.
	m := build(t, `pkg demo
bench "complete" (b: &mut Bench) {
    for i in 0..b.N {
        for j in 0..3 { break }
        b.Consume(i)
    }
}
`)
	if r := runOne(t, m, "complete", o); r.Iterations != 3000 {
		t.Fatal(r)
	}
}
