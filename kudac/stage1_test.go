package kudac

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lint"
)

const stage1DemoProgram = `pkg stage1_demo

const FACTOR: i64 = 3;

var g_trace: i64 = 0;

struct Point {
    x: i64,
    y: i64,
}

@fsm(initial = Idle, terminal = "Done")
@transition("Idle -> Running", "Running -> Done", "Done -> Idle")
enum Phase: i32 {
    Idle = 0,
    Running = 1,
    Done = 2,
}

fn next_phase(p: Phase, go_next: bool) -> Phase {
    return match p {
        Phase::Idle => {
            if go_next {
                return Phase::Running;
            }
            return Phase::Idle;
        },
        Phase::Running => {
            if go_next {
                return Phase::Done;
            }
            return Phase::Running;
        },
        Phase::Done => Phase::Idle,
        _ => Phase::Running,
    };
}

fn make_point(x: i64, y: i64) -> Point {
    return Point.{ x: x, y: y };
}

fn shift_point(p: Point, dx: i64, dy: i64) -> Point {
    let mut q: Point = p;
    q.x += dx;
    q.y += dy;
    return q;
}

fn mix4(a: i64, b: i64, c: i64, d: i64) -> i64 {
    return (a * FACTOR) + (b * 2) + c - d;
}

fn sum_bytes(buf: []u8) -> u64 {
    let mut acc: u64 = 0u64;
    let n: usize = buf.len;
    for i in 0..n {
        acc += buf[i] as u64;
    }
    return acc + (buf.len as u64);
}

fn defer_lifo_trace(seed: i64) -> i64 {
    g_trace = seed;
    defer { g_trace = g_trace * 10 + 1; }
    defer { g_trace = g_trace * 10 + 2; }
    return g_trace + 7;
}

pub fn run_all(n: i64) -> i64 {
    let p0: Point = make_point(n, n + 2);
    let p1: Point = shift_point(p0, 4, -1);

    let mut arr: [4]i64 = [1, 2, 3, 4];
    arr[2] = p1.x + p1.y;
    let mut arr_sum: i64 = 0;
    for i in 0..4 {
        arr_sum += arr[i];
    }

    let mut incl: i64 = 0;
    for j in 1..=3 {
        incl += j * FACTOR;
    }

    let raw: [4]u8 = [10u8, 20u8, 30u8, 40u8];
    let byte_sum: u64 = sum_bytes(raw);

    let st1: Phase = next_phase(Phase::Idle, true);
    let st2: Phase = next_phase(st1, true);
    let st3: Phase = next_phase(st2, false);

    let pre: i64 = defer_lifo_trace(5);
    let trace: i64 = g_trace;

    return mix4(arr_sum, incl, byte_sum as i64, (st2 as i64) + (st3 as i64)) + pre + trace;
}
`

func TestKudacStage1CLIAndAllBackendsParity(t *testing.T) {
	readBody := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return strings.Replace(string(b), "pkg kudac\n", "", 1)
	}

	// 1. Concatenate all 9 pure compiler modules separately from main.kd.
	gtsv3Bytes, err := os.ReadFile("gtsv3.kd")
	if err != nil {
		t.Fatalf("read gtsv3.kd: %v", err)
	}
	pureModules := []string{
		"ast.kd", "sema.kd", "ir.kd", "lower.kd",
		"emit_c23.kd", "emit_wasm32.kd", "emit_abi.kd", "emit_gopkg.kd",
	}
	var pureBuf strings.Builder
	pureBuf.Write(gtsv3Bytes)
	for _, m := range pureModules {
		pureBuf.WriteByte('\n')
		pureBuf.WriteString(readBody(m))
	}
	pureCompiler := pureBuf.String()

	// Strict lint (KD7003 + KD7010) on the 9 pure modules.
	lintRep, err := lint.LintKDSource("kudac_pure9.kd", []byte(pureCompiler), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint pure9 failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint pure9 reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// Verify pure 9-module library pulls zero OS/FS/memfs runtime.
	libMod, libDiags, err := frontend.Compile("kudac_pure9.kd", []byte(pureCompiler))
	if err != nil {
		t.Fatalf("frontend.Compile pure9 failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(pureCompiler), libDiags))
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure9 failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "memfs") {
		t.Fatalf("pure 9-module compiler unexpectedly pulled OS/FS/memfs runtime")
	}

	// Also verify emit_abi.kd and emit_gopkg.kd compile standalone with only ir.kd.
	irSrc, err := os.ReadFile("ir.kd")
	if err != nil {
		t.Fatal(err)
	}
	for _, be := range []string{"emit_abi.kd", "emit_gopkg.kd"} {
		src := []byte(string(irSrc) + "\n" + readBody(be))
		if _, ds, cerr := frontend.Compile("standalone_"+be, src); cerr != nil {
			t.Fatalf("%s standalone with ir.kd failed: %v\n%s", be, cerr, frontend.RenderDiagnostics(src, ds))
		}
	}

	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not available: %v", err)
	}
	node := findNodeEmit(t)

	// 2. Lint and build real standalone kudac CLI binary (9 pure modules + main.kd).
	fullCLI := []byte(pureCompiler + "\n" + readBody("main.kd"))
	cliLint, err := lint.LintKDSource("kudac_cli.kd", fullCLI, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint cli failed: %v", err)
	}
	if !cliLint.Passed {
		t.Fatalf("lint cli reported %d errors, %d warnings: %+v", cliLint.Errors, cliLint.Warnings, cliLint.Findings)
	}

	cliMod, cliDiags, err := frontend.Compile("kudac_cli.kd", fullCLI)
	if err != nil {
		t.Fatalf("frontend.Compile cli failed: %v\n%s", err, frontend.RenderDiagnostics(fullCLI, cliDiags))
	}
	tmpDir := t.TempDir()
	kudacBin := filepath.Join(tmpDir, "kudac")
	kudacC := filepath.Join(tmpDir, "kudac.c")
	werror := true
	buildRes, err := c23.Build(context.Background(), cliMod, c23.BuildOptions{
		OutputPath:       kudacBin,
		CSourcePath:      kudacC,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      fullCLI,
	})
	if err != nil {
		t.Fatalf("ftlc build kudac CLI failed: %v", err)
	}

	// Verify allocates: null across ALL funcs and syscall: null across ALL pure compiler passes.
	var factsDoc struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates json.RawMessage `json:"allocates"`
			Syscall   json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(buildRes.FactsRaw, &factsDoc); err != nil {
		t.Fatalf("unmarshal ftlc facts: %v", err)
	}
	isNullJSON := func(raw json.RawMessage) bool {
		s := strings.TrimSpace(string(raw))
		return s == "" || s == "null" || s == "false"
	}
	byName, err := buildSyscallMapFromRaw(buildRes.FactsRaw)
	if err != nil {
		t.Fatalf("build syscall map: %v", err)
	}
	purePasses := 0
	for _, fn := range factsDoc.Functions {
		if !isNullJSON(fn.Allocates) {
			t.Fatalf("function %s unexpectedly allocates on heap: %s", fn.Name, string(fn.Allocates))
		}
		if fn.Runtime || strings.HasPrefix(fn.Name, "kd_") || strings.Contains(fn.Name, "kmain_") || strings.Contains(fn.Name, "main") {
			continue
		}
		purePasses++
		assertPurePassNoAmbientSyscalls(t, fn.Name, fn.Syscall, byName)
	}
	if purePasses < 90 {
		t.Fatalf("expected >= 90 pure compiler funcs in facts, got %d", purePasses)
	}

	// 3. Stage GTSV3RAW blob and stage1_demo.kd, invoke kudac CLI for all 4 outputs!
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	rawBlob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatalf("encodeGTSV3Raw: %v", err)
	}
	blobPath := filepath.Join(tmpDir, "kuda.gtsv3raw")
	demoPath := filepath.Join(tmpDir, "stage1_demo.kd")
	outC := filepath.Join(tmpDir, "stage1_demo.c")
	outWasm := filepath.Join(tmpDir, "stage1_demo.wasm")
	outH := filepath.Join(tmpDir, "stage1_demo.h")
	outGo := filepath.Join(tmpDir, "stage1_demo.go")
	if err := os.WriteFile(blobPath, rawBlob, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(demoPath, []byte(stage1DemoProgram), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, outPath := range []string{outC, outWasm, outH, outGo} {
		cmd := exec.Command(kudacBin, demoPath, outPath, blobPath)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("kudac %s failed: %v\nstdout: %s\nstderr: %s", outPath, err, stdout.String(), stderr.String())
		}
	}

	// Check unsupported extension fails cleanly with exit 8.
	badCmd := exec.Command(kudacBin, demoPath, filepath.Join(tmpDir, "bad.xyz"), blobPath)
	if err := badCmd.Run(); err == nil {
		t.Fatalf("expected non-zero exit for unsupported extension")
	}

	// Check default blob lookup in CWD (2-arg CLI form: kudac <in.kd> <out.c>).
	defaultOut := filepath.Join(tmpDir, "default_blob.c")
	defCmd := exec.Command(kudacBin, demoPath, defaultOut)
	defCmd.Dir = tmpDir
	if out, err := defCmd.CombinedOutput(); err != nil {
		t.Fatalf("2-arg kudac CLI (default kuda.gtsv3raw) failed: %v\n%s", err, string(out))
	}

	emittedCBytes, err := os.ReadFile(outC)
	if err != nil {
		t.Fatal(err)
	}
	emittedWasmBytes, err := os.ReadFile(outWasm)
	if err != nil {
		t.Fatal(err)
	}
	emittedHBytes, err := os.ReadFile(outH)
	if err != nil {
		t.Fatal(err)
	}
	emittedGoBytes, err := os.ReadFile(outGo)
	if err != nil {
		t.Fatal(err)
	}
	emittedC := string(emittedCBytes)
	emittedH := string(emittedHBytes)
	emittedGo := string(emittedGoBytes)

	// Independent ground-truth calculation.
	refCalc := func(n int64) int64 {
		p1x := n + 4
		p1y := (n + 2) - 1
		arrSum := int64(1+2+4) + (p1x + p1y)
		incl := int64(1*3 + 2*3 + 3*3)
		byteSum := int64(10+20+30+40) + 4
		st2 := int64(2) // Done
		st3 := int64(0) // Idle
		pre := int64(5 + 7)
		trace := int64(521) // defer { *10 + 2 } runs BEFORE defer { *10 + 1 }
		return (arrSum*3 + incl*2 + byteSum - (st2 + st3)) + pre + trace
	}
	want := strings.Join([]string{
		i64Str(refCalc(0)),
		i64Str(refCalc(5)),
		i64Str(refCalc(12)),
		i64Str(refCalc(-3)),
	}, ",")

	// 4a. Leg 1: Compile & execute kudac's emitted C23 via ftlc -O3 -Wall -Wextra -Werror!
	// run_all is declaration index 6 (0:next_phase, 1:make_point, 2:shift_point, 3:mix4, 4:sum_bytes, 5:defer_lifo_trace, 6:run_all).
	cDriver := emittedC + "\n#include <stdio.h>\nint main(void) {\n" +
		"  printf(\"%lld,%lld,%lld,%lld\\n\",\n" +
		"    (long long)fn6(0), (long long)fn6(5), (long long)fn6(12), (long long)fn6(-3));\n" +
		"  return 0;\n}\n"
	cDriverPath := filepath.Join(tmpDir, "s1_c_driver.c")
	cBin := filepath.Join(tmpDir, "s1_c_bin")
	if err := os.WriteFile(cDriverPath, []byte(cDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", cDriverPath, "-o", cBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on stage1 emitted C23: %v\n%s\nC:\n%s", err, string(out), emittedC)
	}
	cOut, err := exec.Command(cBin).CombinedOutput()
	if err != nil {
		t.Fatalf("s1_c_bin failed: %v\n%s", err, string(cOut))
	}
	cVals := strings.TrimSpace(string(cOut))

	// 4b. Leg 2: Execute kudac's emitted 0-import WASM32 live in Node!
	js := `
const fs = require("node:fs");
const m = new WebAssembly.Module(fs.readFileSync(process.argv[1]));
const imps = WebAssembly.Module.imports(m);
if (imps.length !== 0) throw new Error("expected 0 imports, got " + JSON.stringify(imps));
const e = new WebAssembly.Instance(m, {}).exports;
console.log([0n, 5n, 12n, -3n].map(n => e.fn6(n).toString()).join(","));
`
	wOut, err := exec.Command(node, "-e", js, outWasm).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed on stage1 emitted .wasm: %v\n%s", err, string(wOut))
	}
	wVals := strings.TrimSpace(string(wOut))

	// 4c. Leg 3: Verify emitted C23 header (.h) compiles cleanly with all _Static_assert checks!
	if !strings.Contains(emittedH, "_Static_assert(sizeof(Point)") || !strings.Contains(emittedH, "_Static_assert(offsetof(Point, y)") || !strings.Contains(emittedH, "/* @fsm */") {
		t.Fatalf("emitted header missing expected _Static_assert / @fsm markers:\n%s", emittedH)
	}
	hDriverPath := filepath.Join(tmpDir, "s1_h_check.c")
	hBin := filepath.Join(tmpDir, "s1_h_check")
	hDriver := "#include \"stage1_demo.h\"\nint main(void) { return (int)(sizeof(Point) - 16); }\n"
	if err := os.WriteFile(hDriverPath, []byte(hDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "-I"+tmpDir, hDriverPath, "-o", hBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on stage1 emitted .h: %v\n%s\nH:\n%s", err, string(out), emittedH)
	}

	// 4d. Leg 4: Compile & run kudac's emitted pure-Go package (.go)!
	goDir := filepath.Join(tmpDir, "gopkg_test")
	if err := os.MkdirAll(goDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module example.com/stage1check\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goDir, "stage1_demo.go"), emittedGoBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	goTestSrc := `package stage1_demo

import (
	"fmt"
	"testing"
)

func TestRunAll(t *testing.T) {
	got := fmt.Sprintf("%d,%d,%d,%d", run_all(0), run_all(5), run_all(12), run_all(-3))
	if got != "` + want + `" {
		t.Fatalf("got %s want ` + want + `", got)
	}
	fmt.Println("GOPKG_VALS=" + got)
}
`
	if err := os.WriteFile(filepath.Join(goDir, "stage1_demo_test.go"), []byte(goTestSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	goCmd := exec.Command("go", "test", "-v", "-count=1", ".")
	goCmd.Dir = goDir
	goCmd.Env = append(os.Environ(), "GOWORK=off")
	goOut, err := goCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go test failed on kudac-emitted .go: %v\n%s\nGO:\n%s", err, string(goOut), emittedGo)
	}
	goVals := ""
	for _, ln := range strings.Split(string(goOut), "\n") {
		if idx := strings.Index(ln, "GOPKG_VALS="); idx >= 0 {
			goVals = strings.TrimSpace(ln[idx+len("GOPKG_VALS="):])
		}
	}

	// 4e. Leg 5: Go kuda reference compiler!
	refMod, refDiags, err := frontend.Compile("stage1_demo.kd", []byte(stage1DemoProgram))
	if err != nil {
		t.Fatalf("go kuda frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(stage1DemoProgram), refDiags))
	}
	refC23, err := c23.Emit(refMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("go kuda c23.Emit failed: %v", err)
	}
	refDriver := refC23.Source + "\n#include <stdio.h>\nint main(void) {\n" +
		"  printf(\"%lld,%lld,%lld,%lld\\n\",\n" +
		"    (long long)stage1_demo_run_all(0), (long long)stage1_demo_run_all(5), (long long)stage1_demo_run_all(12), (long long)stage1_demo_run_all(-3));\n" +
		"  return 0;\n}\n"
	refCPath := filepath.Join(tmpDir, "s1_ref.c")
	refBin := filepath.Join(tmpDir, "s1_ref_bin")
	if err := os.WriteFile(refCPath, []byte(refDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", refCPath, "-o", refBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on go_kuda reference C23: %v\n%s", err, string(out))
	}
	refOut, err := exec.Command(refBin).CombinedOutput()
	if err != nil {
		t.Fatalf("s1_ref_bin failed: %v\n%s", err, string(refOut))
	}
	goKudaVals := strings.TrimSpace(string(refOut))

	if cVals != want || wVals != want || goVals != want || goKudaVals != want {
		t.Fatalf("stage1 parity mismatch:\n  want=%q\n  kudac_c23=%q\n  kudac_wasm32=%q\n  kudac_gopkg=%q\n  go_kuda=%q\nC:\n%s\nGO:\n%s",
			want, cVals, wVals, goVals, goKudaVals, emittedC, emittedGo)
	}

	t.Logf("STAGE 1 FULL 12-MODULE CLI + 4-BACKEND PARITY PASS (struct/enum/@fsm/match/for/arrays/slices/len/defer-LIFO/const/globals/4-arg)!")
	t.Logf("  kudac_cli_elf=%d B | compile=%v | zero_alloc=%d/%d | pure_passes_zero_syscall=%d/%d",
		buildRes.BinarySize, buildRes.CompileTime, len(factsDoc.Functions), len(factsDoc.Functions), purePasses, purePasses)
	t.Logf("  OUTPUT_SIZES c23=%d B wasm32=%d B header=%d B gopkg=%d B (0 wasm imports)",
		len(emittedCBytes), len(emittedWasmBytes), len(emittedHBytes), len(emittedGoBytes))
	t.Logf("  PARITY want=%s kudac_c23=%s kudac_wasm32=%s kudac_gopkg=%s go_kuda=%s",
		want, cVals, wVals, goVals, goKudaVals)

	// 5. Extra kudac-only syntax check covering len(arr), arr.len, len(buf), guarded match, and or-patterns.
	extraSrc := `pkg stage1_extra
enum Mode: i32 { A = 0, B = 1, C = 2 }
fn step(m: Mode, flag: bool) -> Mode {
    return match m {
        Mode::A if flag => Mode::B,
        Mode::B | Mode::C => Mode::C,
        _ => Mode::A,
    };
}
fn s_len(s: []u8) -> u64 { return len(s); }
pub fn check(flag: bool) -> i64 {
    let a: [3]i64 = [2, 4, 6];
    let b: [2]u8 = [5u8, 6u8];
    return (len(a) as i64) + (a.len as i64) + (s_len(b) as i64) + (step(Mode::A, flag) as i64) + (step(Mode::B, false) as i64);
}
`
	extraPath := filepath.Join(tmpDir, "stage1_extra.kd")
	extraC := filepath.Join(tmpDir, "stage1_extra.c")
	extraW := filepath.Join(tmpDir, "stage1_extra.wasm")
	extraG := filepath.Join(tmpDir, "stage1_extra.go")
	if err := os.WriteFile(extraPath, []byte(extraSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{extraC, extraW, extraG} {
		if out, err := exec.Command(kudacBin, extraPath, op, blobPath).CombinedOutput(); err != nil {
			t.Fatalf("kudac extra %s failed: %v\n%s", op, err, string(out))
		}
	}
	ecBytes, err := os.ReadFile(extraC)
	if err != nil {
		t.Fatal(err)
	}
	ecDrv := string(ecBytes) + "\n#include <stdio.h>\nint main(void) { printf(\"%lld,%lld\\n\", (long long)fn2(true), (long long)fn2(false)); return 0; }\n"
	ecDrvP := filepath.Join(tmpDir, "extra_drv.c")
	ecBin := filepath.Join(tmpDir, "extra_bin")
	if err := os.WriteFile(ecDrvP, []byte(ecDrv), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", ecDrvP, "-o", ecBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc extra C failed: %v\n%s", err, string(out))
	}
	ecOut, err := exec.Command(ecBin).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	ewJS := `
const fs = require("node:fs");
const m = new WebAssembly.Module(fs.readFileSync(process.argv[1]));
if (WebAssembly.Module.imports(m).length !== 0) throw new Error("imports != 0");
const e = new WebAssembly.Instance(m, {}).exports;
console.log(e.fn2(1).toString() + "," + e.fn2(0).toString());
`
	ewOut, err := exec.Command(node, "-e", ewJS, extraW).CombinedOutput()
	if err != nil {
		t.Fatalf("node extra wasm failed: %v\n%s", err, string(ewOut))
	}
	// len(a)=3 + a.len=3 + len(b)=2 + step(A,flag) + step(B,false)=2 => true:11, false:10
	if strings.TrimSpace(string(ecOut)) != "11,10" || strings.TrimSpace(string(ewOut)) != "11,10" {
		t.Fatalf("extra parity mismatch: c=%q wasm=%q want=11,10", strings.TrimSpace(string(ecOut)), strings.TrimSpace(string(ewOut)))
	}
	egDir := filepath.Join(tmpDir, "extra_go")
	if err := os.MkdirAll(egDir, 0o755); err != nil {
		t.Fatal(err)
	}
	egBytes, err := os.ReadFile(extraG)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(egDir, "go.mod"), []byte("module example.com/extracheck\n\ngo 1.22\n"), 0o600)
	_ = os.WriteFile(filepath.Join(egDir, "extra.go"), egBytes, 0o600)
	_ = os.WriteFile(filepath.Join(egDir, "extra_test.go"), []byte("package stage1_extra\nimport \"testing\"\nfunc TestX(t *testing.T){ if check(true)!=11 || check(false)!=10 { t.Fatal(\"mismatch\") } }\n"), 0o600)
	egCmd := exec.Command("go", "test", "-count=1", ".")
	egCmd.Dir = egDir
	egCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := egCmd.CombinedOutput(); err != nil {
		t.Fatalf("go test extra failed: %v\n%s\nGO:\n%s", err, string(out), string(egBytes))
	}
	t.Logf("  EXTRA_PARITY len(arr)+arr.len+len(slice)+guarded_match+or_pat: c23=11,10 wasm32=11,10 gopkg=11,10")
}

func i64Str(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
