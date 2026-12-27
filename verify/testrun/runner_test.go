package testrun

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	f "github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func runnerFile(t *testing.T, dir, name, src string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("pkg demo\n"+src+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}
func runCases(t *testing.T, o RunOptions, want int) *ir.TestReport {
	t.Helper()
	r, code, err := RunSuite(o)
	if code != want || code == 0 && err != nil {
		t.Fatalf("exit %d want %d: %v\n%s", code, want, err, FormatText(r))
	}
	return r
}

func TestRunnerBDD(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "math.kd", `
struct Receipt { status: str, total: i64 }
func Add(a: i64, b: i64) -> i64 { return a + b }
`)
	runnerFile(t, dir, "testdata/ignored_test.kd", "???")
	runnerFile(t, dir, "suite_test.kd", `
@tag("fast")
@tag("math")
unit "checkout" {
 before all { var count = 10 }
 before each { expect count == 10; count = 0 }
 after each { expect count == 3 }
 after all { expect count == 10 }
 @tag("cash")
 given "paid" {
  before each { expect count == 0; count = 1 }
  after each { expect count == 2; count = 3 }
  let receipt = Receipt.{status: "paid", total: 100}
  when "charged" {
   before each { expect count == 1; count = 2 }
   then "ok" {
    expect Add(2, 3) == 5
    let flag = false
    reject flag
    expect receipt matches {status: "paid", total: 100}
   }
   then "bad" { expect receipt matches {total: 101} }
  }
 }
}
@skip
unit "ignored" { expect false }
@slow
integration "io" { expect true }
e2e "browser" { reject false }
`)
	o := RunOptions{Target: dir, Jobs: 4}
	r := runCases(t, o, 1)
	if r.Passed != 1 || r.Failed != 1 || r.Skipped != 1 {
		t.Fatal(FormatText(r))
	}
	bad := r.Reports[1]
	if bad.Delta != "-1" || !strings.Contains(bad.Message, ".total") || strings.Contains(bad.Message, ";") || len(bad.Origins) != 7 {
		t.Fatalf("%+v", bad)
	}
	o.Tags = []string{"cash", "fast", "math"}
	o.Filter = regexp.MustCompile("/ok$")
	if runCases(t, o, 0).Passed != 1 {
		t.Fatal("inherited tags")
	}
	o.ExcludeTags = []string{"cash"}
	runCases(t, o, 2)
	o = RunOptions{Target: dir, Tiers: []ir.TestTier{"integration", "e2e"}}
	if runCases(t, o, 0).Passed != 1 {
		t.Fatal("slow")
	}
	o.Slow = true
	if runCases(t, o, 0).Passed != 2 {
		t.Fatal("tiers")
	}
}

func TestRunnerCleanup(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "a_test.kd", `unit "cleanup" {
 before all { var x = 0 }
 after all { expect x == 7 }
 after each { expect x == 5 }
 then "failure" {
  after each { x = 4 }
  expect false
 }
}`)
	r := runCases(t, RunOptions{Target: dir}, 1)
	if strings.Count(r.Reports[0].Message, "failed") != 3 {
		t.Fatal(FormatText(r))
	}
}

func TestRunnerFields(t *testing.T) {
	for _, pattern := range []string{"missing: 0", "x: 1, x: 1"} {
		dir := t.TempDir()
		runnerFile(t, dir, "a_test.kd", `struct Pair { x: i64, y: i64 }
unit "fields" {
 let p = Pair.{x: 1, y: 2}
 expect p matches {`+pattern+`}
}`)
		if r := runCases(t, RunOptions{Target: dir}, 1); !strings.Contains(FormatText(r), "KD8202") {
			t.Fatal(FormatText(r))
		}
	}
}

func TestRunnerTable(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "sub/a_test.kd", `table "fees" [
 {name: "z", x: 1, want: 2},
 {name: "a", x: 2, want: 5},
 {name: "b", x: 3, want: 6},
] |row| {
 var n = 0
 n = n + row.x
 expect n * 2 == row.want
}`)
	r := runCases(t, RunOptions{Target: dir, Jobs: 3}, 1)
	if r.Passed != 2 || r.Reports[0].ID != "demo/table/fees/z" || r.Reports[2].ID != "demo/table/fees/b" || !strings.Contains(FormatText(r), "FAIL fees/a") || r.Reports[1].Delta != "-1" || r.Reports[1].Expected != "5" || r.Reports[1].Actual != "4" {
		t.Fatal(FormatText(r))
	}
	for _, bad := range []string{"y: 2", "x: true"} {
		runnerFile(t, dir, "sub/a_test.kd", `table "bad" [{x: 1}, {`+bad+`}] |row| { expect true }`)
		if r := runCases(t, RunOptions{Target: dir}, 1); !strings.Contains(FormatText(r), "KD8202") {
			t.Fatal(FormatText(r))
		}
	}
}

func TestRunnerProperty(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "p_test.kd", `
struct Pair { ok: bool, label: str }
property "pass" (x: i8, p: Pair) { expect x == x; expect p.label == p.label }
property "fail" (x: u64) { expect x < 42 }
property "empty" (x: u8) { assume(false); expect true }
`)
	o := RunOptions{Target: dir, Seed: 42, Trials: 8, ArtifactsDir: filepath.Join(dir, "artifacts")}
	r := runCases(t, o, 1)
	if len(r.Reports) != 3 {
		t.Fatal(FormatText(r))
	}
	a, b, c := r.Reports[0], r.Reports[1], r.Reports[2]
	if a.Verdict != "sampled" || a.Accepted != 8 || b.Verdict != "violated" || b.Actual != "42" || c.Verdict != "unknown" || c.Rejected != c.Attempted || c.Accepted != 0 {
		t.Fatal(FormatText(r))
	}
	saved, err := os.ReadFile(b.Artifact)
	if err != nil || strings.TrimSpace(string(saved)) != b.Witness {
		t.Fatal("artifact", err)
	}
	o.Jobs = 1
	if b.Witness == "" || runCases(t, o, 1).Reports[1].Witness != b.Witness {
		t.Fatal("unstable replay")
	}
	sr := verify.ShortLexShrink([]uint64{99, 17, 32}, 100, func(x []uint64) bool { return len(x) > 0 && x[0] >= 3 })
	if !slices.Equal(sr.Draws, []uint64{3}) || sr.Attempts > 100 || sr.Accepts == 0 {
		t.Fatal(sr)
	}
}
func TestRunnerLegacy(t *testing.T) {
	path := runnerFile(t, t.TempDir(), "old.kd", `test "a" { verify.invariant(true, "ok") }
verify "b" (n: u8) { verify.invariant(n == n, "same") }
test "c" { expect true }
verify "d" { reject true }`)
	r := runCases(t, RunOptions{Target: path}, 1)
	if r.Passed != 3 || r.Failed != 1 || r.Reports[1].Verdict != "sampled" {
		t.Fatal(FormatText(r))
	}
}

func TestRunnerReports(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "a_test.kd", `unit "first" { expect false }
unit "next" { expect true }
unit "error" { expect 1 / 0 == 1 }
@skip
unit "skip" { reject true }`)
	o := RunOptions{Target: dir, Jobs: 1, ListOnly: true, Seed: ^uint64(0)}
	r := runCases(t, o, 0)
	if len(r.Descriptors) != 4 || len(r.Reports) != 4 || r.Passed+r.Failed != 0 || !strings.Contains(FormatText(r), "demo/bdd/first") {
		t.Fatal(r)
	}
	o.ListOnly = false
	o.FailFast = true
	if runCases(t, o, 1).Skipped != 3 {
		t.Fatal("fail-fast")
	}
	o.FailFast = false
	o.JUnitPath = filepath.Join(dir, "junit.xml")
	r = runCases(t, o, 1)
	data, err := MarshalJSON(r)
	var back ir.TestReport
	if err != nil || json.Unmarshal(data, &back) != nil || back.Schema != "kuda.test.v1" || back.SeedStr != "18446744073709551615" || back.Reports[0].SeedStr != back.SeedStr {
		t.Fatal(string(data))
	}
	data, err = os.ReadFile(o.JUnitPath)
	if err != nil || xml.Unmarshal(data, new(struct{})) != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"testsuite", "testcase", "failure", "error", "skipped"} {
		if !strings.Contains(string(data), "<"+tag+">") && !strings.Contains(string(data), "<"+tag+" ") {
			t.Fatal(string(data))
		}
	}
	o.JUnitPath = dir
	runCases(t, o, 3)
	o.JUnitPath = ""
	o.Timeout = time.Nanosecond
	if !strings.Contains(FormatText(runCases(t, o, 1)), "KD8206") {
		t.Fatal("timeout")
	}
	o.Jobs = -1
	runCases(t, o, 2)
}

func TestRunnerInventory(t *testing.T) {
	var table ir.OriginTable
	rec := ir.OriginRecord{ID: 2, Kind: ir.OriginAssert, Disposition: "emitted"}
	if table.Add(rec) != nil || table.Add(rec) == nil || table.Add(ir.OriginRecord{ID: 3, Disposition: "other"}) == nil {
		t.Fatal("registration")
	}
	if got, ok := table.Lookup(2); !ok || got != rec {
		t.Fatal(got)
	}
	ids := []string{"a", "b"}
	for _, results := range [][]string{{"a"}, {"a", "a"}, {"a", "c"}} {
		if err := ir.ReconcileInventory(ids, ids, results); err == nil || !strings.Contains(err.Error(), "KD8212") {
			t.Fatal(err)
		}
	}
	file, _, err := f.Parse("x_test.kd", []byte("pkg demo\nunit \"a\" { expect true; reject false }\n"))
	if err != nil {
		t.Fatal(err)
	}
	if ds := checkOrigins(file, nil); len(ds) != 2 || ds[0].Code != "KD8211" {
		t.Fatal(ds)
	}
}

func TestRunnerExpressions(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "expr_test.kd", `
var counter: i64 = 0
func Next() -> i64 {
 counter = counter + 1
 return counter
}
func Between(x: i64, a: i64, b: i64) -> bool { return x >= a && x <= b }
unit "operands" {
 before each { counter = 0 }
 expect Next() < Next()
 expect counter == 2
 var xs = [1, 2, 3]
 xs[1] = 7
 let ys = xs[1..3]
 expect ys[0] == 7
 expect ys.len == 2
 let choice = if counter == 2 { 5 } else { 9 }
 let result = match choice { 5 => 11, _ => 0, }
 expect result matches Between(10, 12)
 reject false && Next() == 3
 expect counter == 2
}
`)
	runCases(t, RunOptions{Target: dir}, 0)
}

func TestRunnerIndexedRowsAndOrigins(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "index_test.kd", `
table "index" [{x: 1},{x: 2}] |row| {
 expect row.x > 0
 reject row.x == 0
}
`)
	cases, ds, err := Discover(RunOptions{Target: dir})
	if err != nil || len(cases) != 2 || cases[0].RowName != "0" || cases[1].RowName != "1" || len(cases[0].Origins) != 2 || !slices.Equal(cases[0].Origins, cases[1].Origins) {
		t.Fatal(cases, ds, err)
	}
	runCases(t, RunOptions{Target: dir}, 0)
}

func TestRunnerShrinkKeepsAssertion(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "shrink_test.kd", `
property "boundary" (x: u8) {
 expect x != 0
 expect x < 5
}
`)
	r := runCases(t, RunOptions{Target: dir, Seed: 17}, 1)
	if len(r.Reports) != 1 || r.Reports[0].Actual != "5" || r.Reports[0].Expected != "5" {
		t.Fatal(FormatText(r))
	}
	_, draws, err := verify.DecodeReplayToken(r.Reports[0].Witness)
	if err != nil || !slices.Equal(draws, []uint64{5}) {
		t.Fatal(draws, err)
	}
	calls := 0
	result := verify.ShortLexShrink([]uint64{1, 2, 3}, 2, func([]uint64) bool { calls++; return false })
	if result.Attempts != 2 || calls != 2 || result.Accepts != 0 {
		t.Fatal(result)
	}
}

func TestRunnerMultiplePackages(t *testing.T) {
	dir := t.TempDir()
	runnerFile(t, dir, "a_test.kd", `unit "case" { expect true }`)
	runnerFile(t, dir, ".git/a_test.kd", "???")
	runnerFile(t, dir, ".kuda/a_test.kd", "???")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a_test.kd"), []byte("pkg sub\nunit \"case\" { expect true }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	r := runCases(t, RunOptions{Target: dir}, 0)
	if r.Passed != 2 || r.Reports[0].ID != "demo/bdd/case" || r.Reports[1].ID != "sub/bdd/case" {
		t.Fatal(FormatText(r))
	}
	runnerFile(t, dir, "other_test.kd", `unit "case" { expect true }`)
	if r := runCases(t, RunOptions{Target: dir}, 1); !strings.Contains(FormatText(r), "KD8212") {
		t.Fatal(FormatText(r))
	}
}
