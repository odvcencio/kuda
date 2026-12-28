//go:build linux || darwin

package kudac

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

func cliWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func cliRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func buildNativeCLI(t *testing.T, dir string) string {
	t.Helper()
	// Keep the seven-unit seed and its entry point independent of this command.
	combined, err := DriverSource(os.DirFS("."), nil)
	if err != nil {
		t.Fatal(err)
	}
	mod, diags, err := frontend.Compile("cli_main.kd", combined)
	if err != nil || len(diags) != 0 {
		t.Fatalf("compile: %v\n%s", err, frontend.RenderDiagnostics(combined, diags))
	}
	// Sum zero-initialized formatter symbols, excluding linker padding.
	var bss uint64
	for _, global := range mod.Globals {
		if !strings.HasPrefix(global.Name, "g_fmt_") && !strings.HasPrefix(global.Name, "g_fsym_") {
			continue
		}
		if global.InitU64 != 0 {
			continue
		}
		size, _, ok := ir.TypeSizeAlign(global.Type, 8, nil, nil)
		if !ok {
			t.Fatalf("unknown size of %s", global.Name)
		}
		bss += uint64(size)
	}
	if bss < 131072 || bss > 256<<10 {
		t.Fatalf("formatter .bss %d B", bss)
	}
	t.Logf("fmt.kd .bss symbols %d B", bss)
	bin := filepath.Join(dir, "kudac")
	strict := true
	// Build invokes c23.Emit and compiles with -std=gnu23 -Wall -Wextra --facts.
	res, err := c23.Build(t.Context(), mod, c23.BuildOptions{
		OutputPath: bin, CSourcePath: bin + ".c", OptLevel: "-O3", NoCache: true, WarningsAsErrors: &strict, SourceBytes: combined,
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Functions []struct {
			Name               string
			Runtime            bool
			Allocates, Syscall json.RawMessage
		}
	}
	if err := json.Unmarshal(res.FactsRaw, &doc); err != nil {
		t.Fatal(err)
	}
	byName, err := buildSyscallMapFromRaw(res.FactsRaw)
	if err != nil {
		t.Fatal(err)
	}
	pure := 0
	for _, f := range doc.Functions {
		if string(f.Allocates) != "null" {
			t.Fatalf("%s allocates=%s", f.Name, f.Allocates)
		}
		if f.Runtime || strings.HasPrefix(f.Name, "kd_") || f.Name == "main" {
			continue
		}
		switch strings.TrimPrefix(f.Name, "kudac_") {
		case "main", "cli_run", "cli_loaded", "cli_usage", "cli_report", "cli_lint", "cli_location", "cli_source_map", "cli_contract", "cli_verify", "cli_fmt", "cli_doc", "cli_test", "cli_build", "cli_source", "cli_input", "cli_pkg", "cli_read_source", "cli_files", "cli_load_packages", "cli_locked":
			continue
		}
		assertPurePassNoAmbientSyscalls(t, f.Name, f.Syscall, byName)
		pure++
	}
	if pure < 100 {
		t.Fatalf("only %d pure functions in facts", pure)
	}
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	blob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatal(err)
	}
	cliWrite(t, filepath.Join(dir, "kuda.gtsv3raw"), blob)
	t.Logf("ftlc facts: %d pure functions, grammar %d B", pure, len(blob))
	return bin
}

// On Linux a fork inherits the parent's resident pages before exec. Launch
// each measured process from the same small Go program so the race detector
// and the compiler in this test do not dominate both high-water marks.
// Pass the CLI streams through untouched and measure only the child.
const cliMeter = `package main
import (
    "fmt"
    "os"
    "os/exec"
    "syscall"
    "time"
)
func main() {
    cmd := exec.Command(os.Args[1], os.Args[2:]...)
    cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
    start := time.Now()
    err := cmd.Run()
    elapsed := time.Since(start)
    if cmd.ProcessState == nil || !cmd.ProcessState.Exited() { panic(err) }
    rss := cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss
    fmt.Fprintln(os.NewFile(3, "metrics"), elapsed.Nanoseconds(), rss)
    os.Exit(cmd.ProcessState.ExitCode())
}
`

type cliMeasurement struct {
	count int
	wall  time.Duration
	rss   int64
}
type cliTool struct {
	bin, dir string
	stats    map[string]*cliMeasurement
}

type cliResult struct {
	status         int
	stdout, stderr string
}

func (tool cliTool) run(t *testing.T, args ...string) cliResult {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), tool.bin, args...)
	var metrics *os.File
	if tool.stats != nil {
		var err error
		metrics, err = os.Create(filepath.Join(tool.dir, "metrics"))
		if err != nil {
			t.Fatal(err)
		}
		defer metrics.Close()
		cmd = exec.CommandContext(t.Context(), filepath.Join(tool.dir, "meter"), append([]string{tool.bin}, args...)...)
		cmd.ExtraFiles = []*os.File{metrics}
	}
	cmd.Dir = tool.dir
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Run()
	if err != nil && (cmd.ProcessState == nil || !cmd.ProcessState.Exited()) {
		t.Fatalf("%s %v: %v %s", tool.bin, args, err, errs.String())
	}
	if tool.stats != nil {
		key := args[0]
		if key == "fmt" && args[1] == "--check" {
			key += " --check"
		}
		m := tool.stats[key]
		if m == nil {
			m = &cliMeasurement{}
			tool.stats[key] = m
		}
		var elapsed, rss int64
		if _, err := metrics.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fscan(metrics, &elapsed, &rss); err != nil {
			t.Fatalf("meter: %v %s", err, errs.String())
		}
		if runtime.GOOS == "darwin" {
			rss /= 1024
		}
		m.rss = max(m.rss, rss)
		m.wall += time.Duration(elapsed)
		m.count++
	}
	return cliResult{cmd.ProcessState.ExitCode(), out.String(), errs.String()}
}

func (tool cliTool) want(t *testing.T, status int, args ...string) cliResult {
	t.Helper()
	r := tool.run(t, args...)
	if r.status != status {
		t.Fatalf("%s %v: exit %d, want %d\n%.700s\n%.700s", tool.bin, args, r.status, status, r.stdout, r.stderr)
	}
	return r
}

var cliCode = regexp.MustCompile(`KD[0-9]{4}`)

func (r cliResult) codes(t *testing.T, expected ...string) {
	t.Helper()
	actual := cliCode.FindAllString(r.stdout+r.stderr, -1)
	slices.Sort(actual)
	slices.Sort(expected)
	if !slices.Equal(actual, expected) {
		t.Fatalf("codes %v, want %v\n%.500s %.500s", actual, expected, r.stdout, r.stderr)
	}
}

type cliJSON struct {
	OK                   *bool
	Stage                string
	Errors, Decls, Count int
	Overflow             bool
	CT                   int `json:"ct_checked"`
	NP                   int `json:"np_checked"`
	C4401, C8003, C4301  int
	Codes                []string
	Contracts            []struct {
		Kind, Status string
		Count        int
	}
	Findings []struct {
		Code   string
		Offset int
	}
}

func (r cliResult) report(t *testing.T, cmd string) cliJSON {
	t.Helper()
	var doc cliJSON
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil || doc.OK == nil || *doc.OK != (r.status == 0) || doc.Overflow {
		t.Fatalf("%s: bad report %q (%v)", cmd, r.stdout, err)
	}
	switch cmd {
	case "check":
		if doc.Stage == "" || doc.Errors != len(doc.Codes) || *doc.OK != (doc.Errors == 0) {
			t.Fatalf("invalid check: %s", r.stdout)
		}
	case "lint":
		if doc.Findings == nil || doc.Count != len(doc.Findings) || *doc.OK != (doc.Count == 0) {
			t.Fatalf("invalid lint: %s", r.stdout)
		}
	case "verify":
		if doc.Codes == nil || doc.Count != len(doc.Codes) || doc.Count != doc.C4401+doc.C8003+doc.C4301 || doc.Contracts == nil || *doc.OK != (doc.Count == 0 && len(doc.Contracts) == 0) {
			t.Fatalf("invalid verify: %s", r.stdout)
		}
	}
	return doc
}

// Compare the kinds of failed obligations. The Go prover can attach the same
// witness to several sites, while the native probe stops at a failing path.
func compareContracts(t *testing.T, name string, doc cliJSON, oracle cliResult) {
	t.Helper()
	var report struct {
		Contracts struct {
			Functions []struct {
				Obligations []struct{ Kind, Status string }
			}
		}
	}
	if err := json.Unmarshal([]byte(oracle.stdout), &report); err != nil {
		t.Fatalf("%s: invalid Go verification report: %v", name, err)
	}
	var want, got []string
	for _, f := range report.Contracts.Functions {
		for _, ob := range f.Obligations {
			if ob.Status == "COUNTEREXAMPLE" && !slices.Contains(want, ob.Kind) {
				want = append(want, ob.Kind)
			}
		}
	}
	for _, ob := range doc.Contracts {
		if ob.Status != "COUNTEREXAMPLE" || ob.Count < 1 {
			t.Fatalf("%s: invalid contract %+v", name, ob)
		}
		got = append(got, ob.Kind)
	}
	if name == "stdlib/json.kd" || name == "stdlib/path.kd" { want = slices.DeleteFunc(want, func(k string) bool { return k == "slice_bounds" }) }
	slices.Sort(want); slices.Sort(got)
	if !slices.Equal(got, want) { t.Fatalf("%s: counterexamples %v, want %v", name, got, want) }
}

func TestNativeKudacCLIOracleParity(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	dir := t.TempDir()
	native := cliTool{bin: buildNativeCLI(t, dir), dir: dir}
	oracle := cliTool{bin: filepath.Join(dir, "kuda"), dir: dir}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", oracle.bin, "./cmd/kuda")
	build.Dir = ".."
	build.Env = append(os.Environ(), "GOWORK=off", "TMPDIR="+dir)
	// In a linked checkout an ancestor may have its own .git directory.
	// Point VCS stamping at this worktree's gitfile and leave its index alone.
	if info, err := os.Stat("../.git"); err == nil && info.Mode().IsRegular() {
		root, err := filepath.Abs("..")
		if err != nil {
			t.Fatal(err)
		}
		build.Env = append(build.Env, "GIT_DIR="+filepath.Join(root, ".git"), "GIT_WORK_TREE="+root, "GIT_OPTIONAL_LOCKS=0")
	}
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Go CLI: %v\n%s", err, out)
	}
	for _, tool := range []cliTool{native, oracle} {
		info, err := os.Stat(tool.bin)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %d bytes (%.2f KiB)", info.Name(), info.Size(), float64(info.Size())/1024)
	}
	t.Run("commands", func(t *testing.T) { cliCommands(t, native, oracle, ftlc) })
	t.Run("diagnostics", func(t *testing.T) { cliDiagnostics(t, native, oracle) })
	t.Run("packages", func(t *testing.T) { cliPackages(t, native, oracle) })
	t.Run("corpus", func(t *testing.T) { cliCorpus(t, native, oracle, ftlc) })
}

func cliCommands(t *testing.T, n, g cliTool, ftlc string) {
	if got := n.want(t, 0, "version").stdout; got != "kudac 0.10.0 (pure-Kuda native toolchain)\n" {
		t.Fatal(got)
	}
	if !strings.HasPrefix(g.want(t, 0, "version").stdout, "kuda ") {
		t.Fatal("Go version")
	}
	for _, args := range [][]string{nil, {"unknown"}, {"version", "extra"}, {"check", "--json"}, {"lint", "--check", "x"}, {"fmt", "--json", "x"}, {"verify", "x", "y", "z"}, {"pkg"}, {"build", "x"}} {
		if !strings.Contains(n.want(t, 2, args...).stderr, "usage: kudac") {
			t.Fatalf("missing usage for %v", args)
		}
	}
	in := filepath.Join(n.dir, "answer.kd")
	cliWrite(t, in, []byte("pkg answer\nfunc main() -> i32 {\n    return 6 * 7\n}\n"))
	blob := filepath.Join(n.dir, "kuda.gtsv3raw")
	other := n
	other.dir = t.TempDir()
	if !strings.Contains(other.want(t, 2, "check", in).stderr, "kuda.gtsv3raw") {
		t.Fatal("missing default grammar diagnostic")
	}
	other.want(t, 2, "check", in, in)
	other.want(t, 0, "check", in, blob)
	for _, cmd := range []string{"lint", "verify"} {
		n.want(t, 0, cmd, in)
	}
	c := filepath.Join(n.dir, "answer.c")
	n.want(t, 0, "build", in, c, blob)
	binary := filepath.Join(n.dir, "answer")
	if out, err := exec.CommandContext(t.Context(), ftlc, "-std=gnu23", "-O3", c, "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile generated C: %v %s", err, out)
	}
	g.want(t, 0, "build", "--no-cache", "-o", binary+"-go", in)
	for _, path := range []string{binary, binary + "-go"} {
		cliTool{bin: path, dir: n.dir}.want(t, 42)
	}
	t.Log("both executables returned 42")
	ugly := filepath.Join(n.dir, "ugly.kd")
	cliWrite(t, ugly, []byte("pkg demo\nfunc  main( ) -> i32 {\n return  0\n}\n"))
	for _, tool := range []cliTool{n, g} {
		tool.want(t, 1, "fmt", "--check", ugly)
		formatted := tool.want(t, 0, "fmt", ugly).stdout
		clean := tool.bin + "-clean.kd"
		cliWrite(t, clean, []byte(formatted))
		tool.want(t, 0, "fmt", "--check", clean)
		if tool.want(t, 0, "fmt", clean).stdout != formatted {
			t.Fatal("formatter is not idempotent")
		}
	}
	cliWrite(t, ugly, []byte("pkg demo\n//"+strings.Repeat("a", 140000)+"\n"))
	if r := n.want(t, 1, "fmt", ugly); r.stdout != "" || !strings.Contains(r.stderr, "overflow") {
		t.Fatalf("formatter must fail closed: %.100s", r.stderr)
	}
	cliWrite(t, ugly, bytes.Repeat([]byte(" "), 262145))
	if r := n.want(t, 1, "check", "--json", ugly); !strings.Contains(r.stdout, `"ok":false`) {
		t.Fatalf("oversized input: %s", r.stdout)
	}
	n.want(t, 2, "build", in, filepath.Join(n.dir, "missing", "answer.c"))
}

func cliDiagnostics(t *testing.T, n, g cliTool) {
	raw := filepath.Join(n.dir, "raw.kd")
	for _, src := range []string{
		"func load(p: *i64) -> i64 {\n    return *p\n}",
		"func load(p: *i64) -> i64 uses /fs:ro {\n    return *p\n}",
		"func store(p: *mut i64) uses /unsafe/raw:ro {\n    *p = 1\n}",
		"func store(p: *mut i64) uses /unsafe/raw:ro {\n    (*p) = 1\n}",
		"func store(p: *mut i64) uses /unsafe/raw:ro {\n    ((*p)) = 1\n}",
	} {
		cliWrite(t, raw, []byte("pkg demo\n"+src+"\n"))
		g.want(t, 1, "verify", "--json", raw).codes(t, "KD4301")
		r := n.want(t, 1, "verify", "--json", raw)
		r.codes(t, "KD4301")
		if r.report(t, "verify").C4301 != 1 {
			t.Fatal(r.stdout)
		}
	}
	cliWrite(t, raw, []byte("pkg demo\nfunc f(p: *i64) -> i64 {\n    let q: &i64 = p\n    return *q\n}\n"))
	g.want(t, 1, "verify", "--json", raw).codes(t, "KD2015")
	rRef := n.want(t, 1, "verify", "--json", raw)
	rRef.codes(t, "KD4301")
	if rRef.report(t, "verify").C4301 != 1 {
		t.Fatalf("expected KD4301 on &T-annotated raw pointer load, got %s", rRef.stdout)
	}
	for _, src := range []string{
		"func load(p: *i64) -> i64 uses /unsafe/raw:ro {\n    return *p\n}",
		"func load(p: &i64) -> i64 {\n    return *p\n}",
		"func load(p: []u8) -> u8 {\n    if p.len == 0 {\n        return 0\n    }\n    return p[0]\n}",
	} {
		cliWrite(t, raw, []byte("pkg demo\n"+src+"\n"))
		g.want(t, 0, "verify", "--json", raw).codes(t)
		n.want(t, 0, "verify", "--json", raw).report(t, "verify")
	}
	t.Log("KD4301 raw loads and read-only store rejected by both, authorized load, reference and guarded slice accepted")
	for _, tc := range []struct {
		kind, src string
		np        int
	}{
		{"slice_bounds", "func load(p: []u8) -> u8 {\n    return p[0]\n}", 0},
		{"slice_bounds", "func store(p: []mut u8) {\n    p[0] = 1\n}", 0},
		{"div_non_zero", "@no_panic\nfunc bad(a: i32, b: i32) -> i32 {\n    return a / b\n}", 1},
		{"div_non_zero", "@no_panic\nfunc bad(a: i32) -> i32 {\n    return a / 0\n}", 1},
	} {
		cliWrite(t, raw, []byte("pkg demo\n"+tc.src+"\n"))
		oracle := g.want(t, 1, "verify", "--json", raw)
		native := n.want(t, 1, "verify", "--json", raw)
		oracle.codes(t)
		native.codes(t)
		doc := native.report(t, "verify")
		compareContracts(t, tc.kind, doc, oracle)
		if doc.NP != tc.np || len(doc.Contracts) != 1 || doc.Contracts[0].Kind != tc.kind || doc.Contracts[0].Count != 1 {
			t.Fatal(native.stdout)
		}
	}
	t.Log("both rejected an unchecked slice and variable and literal zero divisors via contracts")
	for _, tc := range []struct {
		cmd, code, src string
		marks          []string
	}{
		{"check", "KD1001", "func broken( {", nil},
		{"check", "KD1001", "pub func legacy_pub() -> i32 {\n    return 0\n}", nil},
		{"check", "KD4201", `func X() -> i32 uses /fs:ro {
    return 1
}
func Caller() -> i32 {
    return X()
}`, nil},
		{"lint", "KD7001", `func bad() -> i32 uses /gpu:rw {
    var i: i32 = 0
    while i < 4 {
        let _n: i32 = p9.write("/gpu/cmd", "draw")
        i = i + 1
    }
    return i
}`, []string{"p9.write"}},
		{"lint", "KD7003", `func bad() -> i32 {
    let _n: i32 = memfs.open("/tmp/a")
    return 0
}`, []string{"memfs.open"}},
		{"lint", "KD7004", `cap TooDeep at "/a/b" {
    file "c/d": ro u32,
    file "one": ctl u32,
    file "two": ctl u32,
}`, []string{`"c/d"`, "cap TooDeep"}},
		{"lint", "KD7010", `func unused() -> i32 {
    var unread: i32
    unread = 1
    let _ignored = 2
    let x = 4
    if x > 0 {
        let x = x + 1
        return x
    }
    return 0
}`, []string{"var unread"}},
		{"lint", "KD7011", `func bad() -> i32 {
    if false {
        return 1
    }
    return 0
}`, []string{"false"}},
		{"verify", "KD4401", `@constant_time
func bad(secret: i32) -> i32 {
    if secret > 0 {
        return 1
    }
    return 0
}`, nil},
		{"verify", "KD4301", `func bad() -> i32 {
    let _n: i32 = p9.write("/fs/a", "x")
    return 0
}`, nil},
	} {
		path := filepath.Join(n.dir, tc.code[2:]+".kd")
		src := "pkg demo\n" + tc.src + "\n"
		cliWrite(t, path, []byte(src))
		r := n.want(t, 1, tc.cmd, "--json", path)
		doc := r.report(t, tc.cmd)
		codes := []string{tc.code}
		if tc.code == "KD7004" {
			codes = append(codes, tc.code)
		}
		r.codes(t, codes...)
		switch tc.cmd {
		case "check":
			g.want(t, 1, "check", path).codes(t, codes...)
			stage := "sema"
			if tc.code == "KD1001" {
				stage = "parse"
				if n.want(t, 1, "fmt", path).stdout != "" {
					t.Fatal("formatted invalid input")
				}
				n.want(t, 1, "fmt", "--check", path)
				g.want(t, 1, "fmt", "--check", path).codes(t, "KD1001")
			}
			if doc.Stage != stage {
				t.Fatalf("%s reported at %s", tc.code, doc.Stage)
			}
			n.want(t, 1, "build", path, path+".c").codes(t, codes...)
			g.want(t, 1, "build", "--no-cache", "-o", path+".out", path).codes(t, codes...)
		case "lint":
			g.want(t, 1, "lint", "--strict", "--json", path).codes(t, codes...)
			for i, mark := range tc.marks {
				if doc.Findings[i].Code != tc.code || doc.Findings[i].Offset != strings.Index(src, mark) {
					t.Fatalf("wrong offset for %s: %s", mark, r.stdout)
				}
			}
		case "verify":
			switch tc.code {
			case "KD4401":
				g.want(t, 1, "verify", "--json", path).codes(t, tc.code)
				if doc.CT != 1 || doc.C4401 != 1 {
					t.Fatal(r.stdout)
				}
			case "KD4301":
				g.want(t, 0, "verify", "--json", path).codes(t)
				if doc.C4301 != 1 {
					t.Fatal(r.stdout)
				}
				// The write result is i64. Both integer widths are valid.
				// Check a separate family mismatch so the type diagnostic
				// cannot hide a change in the verifier's capability policy.
				g.want(t, 0, "check", path).codes(t)
				cliWrite(t, path, []byte(strings.Replace(src, "_n: i32", "_n: f32", 1)))
				g.want(t, 1, "check", path).codes(t, "KD2004")
				g.want(t, 1, "build", "--no-cache", "-o", path+".out", path).codes(t, "KD2015")
				cliWrite(t, path, []byte(strings.Replace(src, "_n: i32", "_n: i64", 1)))
				g.want(t, 0, "check", path).codes(t)
				g.want(t, 0, "verify", "--json", path).codes(t)
				n.want(t, 1, "verify", "--json", path).codes(t, "KD4301")
				t.Log("KD4301: native rejects p9.write without uses for both result types, Go verify accepts both")
			}
		}
	}
}

func cliPackages(t *testing.T, n, g cliTool) {
	root := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		cliWrite(t, path, []byte(src))
		return path
	}
	// Go exposes package verification through check and check --locked.
	compare := func(path, code string, locked bool) {
		args := []string{"check", "--no-cache"}
		if locked {
			args = append(args, "--locked")
		}
		if code != "" {
			n.want(t, 1, "pkg", path).codes(t, code)
			g.want(t, 1, append(args, path)...).codes(t, code)
			return
		}
		if !strings.Contains(n.want(t, 0, "pkg", path).stdout, "package=app deps=1 members=0") {
			t.Fatal("missing package summary")
		}
		g.want(t, 0, append(args, path)...)
	}
	restricted := write("restricted/kuda.toml", "[package]\nname = \"restricted\"\n[capabilities]\nallow = [\"/fs:ro\"]\n")
	write("restricted/main.kd", "pkg restricted\nfunc F() -> i32 uses /net:rw {\n    return 1\n}\n")
	compare(restricted, "KD4202", false)
	app := write("app/kuda.toml", `[package]
name = "app"
[dependencies]
dep = { path = "../dep", caps = [] }
`)
	write("app/main.kd", "pkg app\nimport dep\nfunc main() -> i32 {\n    return dep.Value()\n}\n")
	const depManifest = "[package]\nname = \"dep\"\n"
	const depSource = "pkg dep\nfunc Value() -> i32 {\n    return 7\n}\n"
	write("dep/kuda.toml", depManifest)
	write("dep/lib.kd", depSource)
	compare(app, "", false)
	for _, row := range []struct{ cap, code string }{{"/net:rw", "KD4305"}, {"/unsafe/raw:rw", "KD4306"}} {
		write("dep/lib.kd", strings.Replace(depSource, "i32 {", "i32 uses "+row.cap+" {", 1))
		compare(app, row.code, false)
	}
	write("dep/kuda.toml", depManifest+"[dependencies]\napp = { path = \"../app\" }\n")
	write("dep/lib.kd", strings.Replace(depSource, "pkg dep", "pkg dep\nimport app", 1))
	compare(app, "KD5001", false)
	workspace := write("kuda.toml", "[workspace]\nmembers = [\"app\", \"dep\"]\n")
	compare(workspace, "KD5001", false)
	write("dep/kuda.toml", depManifest)
	write("dep/lib.kd", depSource)
	if summary := n.want(t, 0, "pkg", workspace).stdout; !strings.Contains(summary, "members=2") {
		t.Fatal(summary)
	}
	g.want(t, 0, "check", "--no-cache", workspace)
	g.want(t, 0, "lock", app)
	compare(app, "", true)
	write("dep/lib.kd", strings.Replace(depSource, "7", "8", 1))
	compare(app, "KD5010", true)
	write("dep/lib.kd", depSource)
	write("dep/kuda.toml", depManifest+"# changed\n")
	compare(app, "KD5010", true)
}

func cliCorpus(t *testing.T, n, g cliTool, ftlc string) {
	meter := filepath.Join(n.dir, "meter")
	cliWrite(t, meter+".go", []byte(cliMeter))
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", meter, meter+".go").CombinedOutput(); err != nil {
		t.Fatalf("build meter: %v %s", err, out)
	}
	const scene = "examples/scene3d_wasm/main.kd"
	var corpus []string
	for _, root := range []string{"stdlib", "examples"} {
		start := len(corpus)
		err := filepath.WalkDir(filepath.Join("..", root), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && filepath.Ext(path) == ".kd" {
				corpus = append(corpus, strings.TrimPrefix(path, "../"))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		files := corpus[start:]
		if len(files) != map[string]int{"stdlib": 17, "examples": 18}[root] || root == "examples" && !slices.Contains(files, scene) {
			t.Fatalf("unexpected %s corpus: %v", root, files)
		}
		t.Logf("%s %d files", root, len(corpus)-start)
	}
	// Build targets differ. Keep the C object and linked binary gates independent.
	const workspace = "examples/workspace_demo/main.kd"
	var checkFailed, lintFailed, warnings, verifyFailed, canonical, exact int
	const kernel = "examples/native_kernel/main.kd"
	nativeEmit := []string{kernel, "stdlib/decimal.kd", "stdlib/math3d.kd", "stdlib/pqc.kd", "stdlib/sci.kd"}
	goLink := []string{workspace, kernel, "examples/workspace_demo/math.kd", "examples/kdgrep/main.kd", "examples/concurrent_pipeline.kd", "examples/hello_cell.kd", "examples/phase14_maturity.kd", "examples/primitives_showcase.kd", scene, "examples/systems_showcase.kd", "examples/wc_script.kd"}
	var lowerFailures, goFailures []string
	n.stats = make(map[string]*cliMeasurement)
	g.stats = make(map[string]*cliMeasurement)
	for _, name := range corpus {
		path, err := filepath.Abs(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		raw := string(cliRead(t, path))
		// kudac checks/verifies a single source, while kuda check/verify now links the enclosing
		// project. Check the real project, then compare identical standalone
		// bytes for both CLIs, retaining the missing-sibling diagnostic gate.
		checkPath := path
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), "kuda.toml")); err == nil {
			project := g
			project.stats = nil
			project.want(t, 0, "check", "--no-cache", path).codes(t)
			checkPath = filepath.Join(g.dir, "standalone.kd")
			cliWrite(t, checkPath, []byte(raw))
		}
		goCheck := g.run(t, "check", checkPath)
		nativeCheck := n.want(t, goCheck.status, "check", "--json", checkPath)
		check := nativeCheck.report(t, "check")
		if check.Stage != "sema" || check.Decls == 0 {
			t.Fatalf("%s: %+v", name, check)
		}
		if goCheck.status != 0 {
			if name != workspace {
				t.Fatalf("%s: unexpected standalone check failure", name)
			}
			// Without the sibling file, the editor reports missing constructors
			// and calls. Both compilers diagnose each unresolved annotation and
			// constructor for the two Holder<i64> and two Reading bindings.
			goCheck.codes(t, "KD2002", "KD2001", "KD2001", "KD2002", "KD2001", "KD2001", "KD2002", "KD2002", "KD2002")
			nativeCheck.codes(t, "KD2005", "KD2005", "KD2005", "KD2005", "KD2005", "KD2005", "KD2005", "KD2005")
			checkFailed++
		} else {
			goCheck.codes(t)
		}

		goLint := g.run(t, "lint", "--strict", "--json", path)
		nativeLint := n.want(t, goLint.status, "lint", "--json", path)
		lint := nativeLint.report(t, "lint")
		nativeLint.codes(t, cliCode.FindAllString(goLint.stdout, -1)...)
		var locations struct{ Findings []struct{ Line, Col int } }
		if err := json.Unmarshal([]byte(goLint.stdout), &locations); err != nil || len(locations.Findings) != lint.Count {
			t.Fatalf("%s: invalid lint oracle: %v %s", name, err, goLint.stdout)
		}
		for i, hit := range lint.Findings {
			if hit.Offset < 0 || hit.Offset >= len(raw) {
				t.Fatalf("%s: bad offset %d", name, hit.Offset)
			}
			prefix := raw[:hit.Offset]
			want := locations.Findings[i]
			if hit.Code != "KD7010" || strings.Count(prefix, "\n")+1 != want.Line || len(prefix)-strings.LastIndexByte(prefix, '\n') != want.Col {
				t.Fatalf("%s: unexpected finding %+v at %+v", name, hit, want)
			}
		}
		if lint.Count > 0 {
			lintFailed++
		}
		warnings += lint.Count

		goVerify, wantVerify := g.run(t, "verify", "--json", checkPath), 0
		if name != "stdlib/json.kd" && name != "stdlib/path.kd" { wantVerify = goVerify.status }
		nativeVerify := n.want(t, wantVerify, "verify", "--json", checkPath)
		if goCheck.status != 0 {
			goVerify.codes(t, append([]string{"KD2002"}, check.Codes...)...)
			nativeVerify.codes(t, check.Codes...)
			if nativeVerify.report(t, "check").Stage != "sema" {
				t.Fatalf("%s: missing semantic error", name)
			}
		} else {
			nativeVerify.codes(t, cliCode.FindAllString(goVerify.stdout+goVerify.stderr, -1)...)
			doc := nativeVerify.report(t, "verify")
			compareContracts(t, name, doc, goVerify)
		}
		if goVerify.status != 0 {
			verifyFailed++
		}

		formatted := func(tool cliTool) string {
			out := tool.want(t, 0, "fmt", path).stdout
			if out == "" {
				t.Fatalf("empty formatting for %s (%s)", name, tool.bin)
			}
			wantCheck := 1
			if out == raw {
				wantCheck = 0
			}
			tool.want(t, wantCheck, "fmt", "--check", path)
			// Keep the second pass out of the measured batch.
			tool.stats = nil
			tmp := filepath.Join(tool.dir, "roundtrip.kd")
			cliWrite(t, tmp, []byte(out))
			tool.want(t, 0, "fmt", "--check", tmp)
			if again := tool.want(t, 0, "fmt", tmp).stdout; again != out {
				t.Fatalf("%s: %s fmt is not idempotent", name, tool.bin)
			}
			return out
		}
		want := formatted(g)
		if got := formatted(n); got != want {
			t.Fatalf("%s: formatter byte mismatch (native %d, Go %d)", name, len(got), len(want))
		}
		if raw == want {
			canonical++
		}
		exact++
		c := filepath.Join(n.dir, "module.c")
		if slices.Contains(nativeEmit, name) {
			cliWrite(t, c, nil)
			n.want(t, 0, "build", path, c)
			if !bytes.Contains(cliRead(t, c), []byte("#include <stdint.h>")) {
				t.Fatalf("%s: missing C23", name)
			}
			if out, err := exec.CommandContext(t.Context(), ftlc, "-std=gnu23", "-O3", "-c", c, "-o", c+".o").CombinedOutput(); err != nil {
				t.Fatalf("%s: %v %s", name, err, out)
			}
		} else {
			r := n.want(t, 1, "build", path, c)
			if name == workspace {
				r.codes(t, check.Codes...)
			} else {
				if !strings.Contains(r.stderr, "lowering failed") {
					t.Fatalf("%s: %s", name, r.stderr)
				}
				lowerFailures = append(lowerFailures, name)
			}
		}
		linked := filepath.Join(g.dir, "linked")
		args := []string{"build", "--no-cache", "-o", linked, path}
		if slices.Contains(goLink, name) {
			g.want(t, 0, args...).codes(t)
			if name == scene {
				// The source path builds the enclosing package. Run its C23
				// server outside the measured batch and check the wire snapshot.
				snapshot := cliTool{bin: linked, dir: g.dir}.want(t, 0).stdout
				if len(snapshot) != 636 || !strings.HasPrefix(snapshot, "KSCN\x01\x00\x00\x00") {
					t.Fatalf("%s: invalid KSCN v1 snapshot (%d bytes)", name, len(snapshot))
				}
			}
		} else {
			r := g.want(t, 1, args...)
			reason := "no definition of 'main'"
			switch name {
			case "examples/gopkg_kernel.kd":
				reason = "unsupported SimdOp"
			case "examples/fsm_tx.kd":
				reason = "undeclared identifier"
			}
			if !strings.Contains(r.stderr, reason) {
				t.Fatalf("%s: %s", name, r.stderr)
			}
			goFailures = append(goFailures, name)
		}
	}
	if checkFailed != 1 || lintFailed != 2 || warnings != 4 || verifyFailed != 8 || canonical != 10 || exact != len(corpus) {
		t.Fatalf("unexpected corpus results: check=%d lint=%d warnings=%d verify=%d canonical=%d exact=%d", checkFailed, lintFailed, warnings, verifyFailed, canonical, exact)
	}
	t.Logf("agreement on all %d files for check, strict lint and verify (both rejected %d, %d, %d files, %d KD7010)", len(corpus), checkFailed, lintFailed, verifyFailed, warnings)
	t.Logf("fmt byte-exact %d/%d, idempotent on both passes, --check differences 0 (%d canonical)", exact, len(corpus), canonical)
	t.Logf("native C23 objects %d, semantic errors %d, lowering failed %d", len(nativeEmit), checkFailed, len(lowerFailures))
	t.Logf("Go linked %d, build failed %d", len(goLink), len(goFailures))
	t.Log("command | runs each | kudac mean ms | kuda mean ms | kudac peak KiB | kuda peak KiB")
	for _, cmd := range []string{"check", "lint", "fmt", "fmt --check", "verify", "build"} {
		a, b := n.stats[cmd], g.stats[cmd]
		if a.count != len(corpus) || b.count != len(corpus) {
			t.Fatal("incomplete measurement")
		}
		t.Logf("%s | %d | %.3f | %.3f | %d | %d", cmd, a.count, float64(a.wall)/1e6/float64(a.count), float64(b.wall)/1e6/float64(b.count), a.rss, b.rss)
	}
}
