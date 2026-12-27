package main

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

const waveCases = `pkg demo
@tag("math")
@tag("fast")
unit "sum" {
 before all { var n = 1 }
 before each { n = n + 1 }
 after each { expect n == 2 }
 after all { expect n == 1 }
 then "positive" {
  let result = Result.{value: Add(n, 3)}
  expect result matches {value: 5}
  reject n == 0
 }
}
@slow
integration "service" { then "adds" { expect Add(1, 1) == 2 } }
e2e "checkout" { then "total" { expect Add(3, 2) == 5 } }
@tag("math")
table "double" [{name: "two", x: 2, want: 4}] |row| {
 expect Add(row.x, row.x) == row.want
}
@tag("fast")
property "identity" (x: i64) { expect Add(x, 0) == x }
`

func waveProject(t *testing.T, withTests bool) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"kuda.toml": `[package]
name = "demo"
version = "0.1.0"
edition = "2026"
[targets]
enabled = ["c23"]
`,
		"main.kd": "pkg demo\nfunc main() -> i32 { return 0 }\n",
		"math.kd": "pkg demo\nstruct Result { value: i64 }\nfunc Add(a: i64, b: i64) -> i64 { return a + b }\n",
	}
	if withTests {
		files["math_test.kd"] = waveCases
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestWave1CLI(t *testing.T) {
	dir := waveProject(t, true)
	file := filepath.Join(dir, "math_test.kd")
	junit := filepath.Join(dir, "report.xml")
	invoke := func(want int, args ...string) string {
		t.Helper()
		var code int
		out := captureStdout(t, func() error { code = run(append([]string{"test"}, args...)); return nil })
		if code != want {
			t.Fatalf("test %v exited %d, want %d\n%s", args, code, want, out)
		}
		return out
	}
	report := func(want int, args ...string) ir.TestReport {
		t.Helper()
		out := invoke(want, append([]string{"--json"}, args...)...)
		var r ir.TestReport
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Schema != "kuda.test.v1" {
			t.Fatalf("invalid report %v: %s", err, out)
		}
		return r
	}
	r := report(0, dir, "--junit", junit)
	if r.Passed != 3 || len(r.Reports) != 3 {
		t.Fatal(r)
	}
	data, err := os.ReadFile(junit)
	if err != nil {
		t.Fatal(err)
	}
	var suites junitTestSuites
	if err := xml.Unmarshal(data, &suites); err != nil || len(suites.Suites) != 1 || suites.Suites[0].Tests != 3 || len(suites.Suites[0].Cases) != 3 {
		t.Fatalf("%v: %s", err, data)
	}
	r = report(0, filepath.Join(dir, "..."), "--list", "--tier=integration,e2e", "--slow")
	if len(r.Descriptors) != 2 || r.Passed != 0 || !r.Descriptors[0].Slow || r.Descriptors[1].Tier != ir.TierE2E {
		t.Fatal(r)
	}
	if out := invoke(0, file, "--tier=integration,e2e", "--list"); out != "demo/bdd/checkout/total\n" {
		t.Fatal(out)
	}
	for _, flags := range [][]string{{"--tag=math", "--tag=fast"}, {"--exclude-tag=fast", "--exclude-tag=unused"}, {"--filter=double"}} {
		r = report(0, append([]string{dir}, flags...)...)
		if r.Passed != 1 {
			t.Fatal(r)
		}
	}
	r = report(0, dir, "--property", "--seed=27", "--trials=7", "--shrink=8", "--jobs=1", "--timeout=2s")
	if len(r.Reports) != 1 || r.Reports[0].Kind != ir.KindProperty || r.Reports[0].Accepted != 7 || r.Seed != 27 {
		t.Fatal(r)
	}
	for _, bad := range []string{"--unknown", "--filter=[", "--tier=other"} {
		invoke(2, dir, bad)
	}
	invoke(3, dir, "--junit", dir)
	if err := os.WriteFile(file, []byte(`pkg demo
unit "broken" { expect false }
property "boundary" (x: u64) { expect x < 42 }
`), 0644); err != nil {
		t.Fatal(err)
	}
	if out := invoke(1, dir, "--fail-fast", "--jobs=1"); !strings.Contains(out, "0 passed, 1 failed, 1 skipped") {
		t.Fatal(out)
	}
	r = report(1, file, "--property", "--shrink=1000", "--seed=42")
	if r.Failed != 1 || r.Reports[0].Witness == "" || r.Reports[0].Actual != "42" {
		t.Fatal(r)
	}
}

func TestWave1ProductionELF(t *testing.T) {
	with, without := waveProject(t, true), waveProject(t, false)
	for _, entry := range []string{"main.kd", "."} {
		build := func(dir string) []byte {
			t.Helper()
			out := filepath.Join(t.TempDir(), "release")
			if code := run([]string{"build", "--target=c23", "--no-cache", "-o", out, filepath.Join(dir, entry)}); code != 0 {
				t.Fatalf("build %s exited %d", entry, code)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := elf.NewFile(bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
			return data
		}
		a, b := build(with), build(without)
		if !bytes.Equal(a, b) {
			t.Fatalf("%s differs with math_test.kd: %x vs %x", entry, sha256.Sum256(a), sha256.Sum256(b))
		}
		t.Logf("%s with and without math_test.kd: byte-identical ELF, %d B, sha256=%x", entry, len(a), sha256.Sum256(a))
	}
}
