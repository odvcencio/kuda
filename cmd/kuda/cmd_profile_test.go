package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/internal/measure"
)

func TestCompiledWorkloads(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires POSIX")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip(err)
	}
	bin, dir := buildTestKudaBin(t), t.TempDir()
	const kd = `pkg mixer
func gain(n: u32) -> u32 {
    var v=n
    for i in 0..128 { v=(v ^ (v >> 5)) + (i as u32) }
    return v
}
func main() {
    var v: u32
    for i in 0..500000 { v=gain(v + (i as u32)) }
    assert(v!=0)
}
`
	const tests = `pkg mixer
bench "gain block" (b: &mut Bench) {
    b.ResetTimer()
    for i in 0..b.N { b.Consume(gain(i as u32)) }
    b.StopTimer()
}
func bench_second() -> u32 { return gain(2) }
test "gain" { assert(gain(2) != 0) }
`
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("main.kd", kd)
	write("gain_test.kd", tests)
	run := func(ok bool, args ...string) string {
		t.Helper()
		out, stderr, code := runKuda(t, bin, dir, args...)
		if (code == 0) != ok {
			t.Fatalf("%s: code %d\n%s\n%s", strings.Join(args, " "), code, out, stderr)
		}
		if !ok {
			return out + stderr
		}
		return out
	}
	if got := run(true, "test", "--bench", "^gain", "--list", "./..."); strings.TrimSpace(got) != "gain block" {
		t.Fatal(got)
	}
	out := run(true, "test", "--bench", "gain", "--cpuprofile", "cpu.pprof", "--bench-time", "80ms", "--json", ".")
	var rep measure.Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil || len(rep.Benchmarks) != 1 || rep.Benchmarks[0].Profile.Samples == 0 {
		t.Fatal(out, err)
	}
	write("baseline.json", out)
	run(true, "test", "--bench", "gain", "--compare", "baseline.json", "--max-regression", "10000", ".")
	if got := run(true, "pprof", "--top", "cpu.pprof"); !strings.Contains(got, "gain") {
		t.Fatal(got)
	}
	run(true, "test", "--coverprofile", "coverage.json", ".")
	run(true, "run", "--cpuprofile", "run.pprof", "main.kd")
	if got := run(true, "pprof", "--list", "gain", "run.pprof"); !strings.Contains(got, "main.kd") {
		t.Fatal(got)
	}
	run(true, "pprof", "--top", "--diff", "cpu.pprof", "run.pprof")
	run(false, "test", "--bench", ".", "--memprofile", "busy.pprof", ".")
	run(false, "test", "--bench", "missing", ".")
	run(false, "test", "--bench", "gain", "--deadline", "1ns", ".")
	run(false, "test", "--bench", "gain", "--bench-time", "0x", ".")
	run(false, "test", "--bench", "gain", "--compare", "bad.json", ".")
	run(false, "test", "--bench", "gain", "--sim", ".")
	run(false, "test", "--bench", "gain", "--profile", "unknown=bad.pprof", ".")
	if _, err := os.Stat(filepath.Join(dir, "busy.pprof")); !os.IsNotExist(err) {
		t.Fatal("failed selection produced output")
	}
	write("bad.kd", `pkg bad
func Load() { mount("memfs:/demo", "/gpu", 0) }
@realtime
func Render() { Load() }
`)
	if got := run(false, "verify", "bad.kd"); !strings.Contains(got, "Render -> Load") {
		t.Fatal(got)
	}
}

func TestCompiledTestsRefuseSkippedAssertions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "unsupported_test.kd")
	for _, src := range []string{`test "fails" { expect false }`, `unit "bad" { then "fails" { expect false } }`, `@skip test "fails" { assert(false) }`} {
		if err := os.WriteFile(path, []byte("pkg demo\n"+src+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{path, dir} {
			if _, err := compileMeasurement(p, "c23", false, true, nil); err == nil {
				t.Fatalf("silent test omission: %s", src)
			}
		}
	}
}

func TestPprofWebRequestsLoopbackPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	dir := t.TempDir()
	// Inspect the exact process arguments without opening a GUI in CI.
	shim := `#!/bin/sh
[ "$#" = 4 ] && [ "$1" = tool ] && [ "$2" = pprof ] &&
[ "$3" = "-http=127.0.0.1:" ] && [ "$4" = "$EXPECTED_PROFILE" ]
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "bench.pprof")
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("EXPECTED_PROFILE", name)
	if err := cmdPprof([]string{"--web", name}); err != nil {
		t.Fatal(err)
	}
}

func TestCompiledFilterChecksAllSelectedCases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "suite_test.kd")
	src := `pkg demo
test "ok" { assert(true) }
unit "active" { then "fails" { expect false } }
table "fees" [{name:"low",n:1}] |row| { expect row.n==2 }
property "bad" (x: u64) { expect x < 42 }
`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, dir} {
		if _, err := compileMeasurement(p, "c23", false, true, regexp.MustCompile("^ok$")); err != nil {
			t.Fatal(err)
		}
		for _, re := range []string{".*", "^ok$|fails$", "^ok$|^fees/low$", "^ok$|^bad$", "^ok$|^demo/table/fees/low$"} {
			if _, err := compileMeasurement(p, "c23", false, true, regexp.MustCompile(re)); err == nil || !strings.Contains(err.Error(), "default test runner") {
				t.Errorf("filter %q silently discarded tests or failed for another reason: %v", re, err)
			}
		}
	}
}
