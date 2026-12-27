package kudac

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

const lowerDriverKD = `
fn run_pipeline(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let src: []u8 = fs::read_file(file_arena, fpath)?;
        let pr: ParseResult = gtsv3_parse(blob_raw, src);
        let ar: AstSummary = ast_build(blob_raw, pr.root, src);
        let sr: SemaSummary = sema_check(blob_raw, src);
        let lr: LowerSummary = lower_module(blob_raw, src);
        let opt1: IrOptStats = mir_optimize();
        let opt2: IrOptStats = mir_optimize();
        let sig_after: u64 = mir_sig_digest(0u32);
        let body_after: u64 = mir_body_digest(0u32);
        println("PARSE={} AST={} SEMA={} LOW={} FNS={} LOCS={} STMTS={} EXPRS={} CALLS={} ERR={}",
            pr.ok, ar.ok, sr.ok, lr.ok, lr.fn_count, lr.local_count,
            lr.stmt_count, lr.expr_count, lr.call_count, lr.err_count);
        println("OPT1 passes={} fold={} alg={} pruned={} dropped={} total={}",
            opt1.passes, opt1.folded_exprs, opt1.algebraic_opts,
            opt1.pruned_branches, opt1.dropped_stmts, opt1.total_changes);
        println("OPT2 total={} SIG_EQ={} BODY_CHG={} SIG={} BODY={}",
            opt2.total_changes, (lr.first_sig_digest == sig_after),
            (lr.first_body_digest != body_after), sig_after, body_after);
    }
    return 0;
}

pub fn main() -> i32 uses /fs:ro {
    if os::argc() < 3 {
        eprintln("usage: lower_driver <blob> <file>");
        return 2;
    }
    arena blob_arena(262144) {
        let blob_path: str = os::argv(1);
        let blob_raw: []u8 = fs::read_file(blob_arena, blob_path)?;
        let rc: i32 = gtsv3_load(blob_raw);
        if rc != 0 {
            eprintln("gtsv3_load failed: {}", rc);
            return 3;
        }
        let _ok: i32 = run_pipeline(blob_raw, os::argv(2))?;
    }
    return 0;
}
`

const lowerSampleProgram = `pkg lower_demo

fn helper(x: i64, y: i64) -> i64 {
    let folded: i64 = (2 + 3) * 4;
    let ident: i64 = x * 1 + 0;
    if false {
        return 999;
    }
    return ident + y + folded;
}

pub fn compute(n: i64) -> i64 {
    let mut acc: i64 = 0;
    let mut i: i64 = 0;
    while i < n {
        let term: i64 = helper(i, 2);
        acc += term;
        i += 1;
    }
    if true {
        return acc;
    } else {
        return 0;
    }
}

pub fn main() -> i32 {
    let out: i64 = compute(5);
    return out as i32;
}
`

func TestLowerPureKuda(t *testing.T) {
	readBody := func(name string) string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return strings.Replace(string(b), "pkg kudac\n", "", 1)
	}

	gtsv3Bytes, err := os.ReadFile("gtsv3.kd")
	if err != nil {
		t.Fatalf("read gtsv3.kd: %v", err)
	}
	pureLib := string(gtsv3Bytes) + "\n" +
		readBody("ast.kd") + "\n" +
		readBody("sema.kd") + "\n" +
		readBody("ir.kd") + "\n" +
		readBody("lower.kd")

	// 1. Strict lint across entire 5-module pure pipeline (0 errors, 0 warnings, Watch-Out #3!).
	lintRep, err := lint.LintKDSource("kudac_pipeline.kd", []byte(pureLib), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Compile standalone pure pipeline library (0 diags, 0 OS/FS/memfs runtime).
	libMod, libDiags, err := frontend.Compile("kudac_pipeline.kd", []byte(pureLib))
	if err != nil {
		t.Fatalf("frontend.Compile pure pipeline failed: %v (diags=%v)", err, libDiags)
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure pipeline failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "memfs") {
		t.Fatalf("pure pipeline unexpectedly pulled OS/FS/memfs runtime")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Compile full 5-module pure pipeline + CLI driver via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := []byte(pureLib + lowerDriverKD)
	mod, diags, err := frontend.Compile("lower_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v (diags=%v)", err, diags)
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "lower_driver")
	cPath := filepath.Join(tmpDir, "lower_driver.c")
	werror := true
	buildRes, err := c23.Build(context.Background(), mod, c23.BuildOptions{
		OutputPath:       binPath,
		CSourcePath:      cPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      combined,
	})
	if err != nil {
		t.Fatalf("ftlc build failed: %v", err)
	}

	facts, err := ir.ParseFtlcFacts(buildRes.FactsRaw)
	if err != nil {
		t.Fatalf("ParseFtlcFacts failed: %v", err)
	}
	pureFuncs := 0
	for _, f := range facts {
		if f.Allocates != nil {
			t.Fatalf("function %s unexpectedly allocates on heap: %v", f.Name, f.Allocates)
		}
		if f.Name != "kudac_run_pipeline" && (strings.Contains(f.Name, "lower_") || strings.Contains(f.Name, "lw_") || strings.Contains(f.Name, "mir_") || strings.Contains(f.Name, "sema_") || strings.Contains(f.Name, "ast_build") || strings.Contains(f.Name, "gtsv3_")) {
			pureFuncs++
			sys := strings.TrimSpace(string(f.Syscall))
			if sys != "" && sys != "null" && sys != "false" {
				t.Fatalf("pure pipeline function %s unexpectedly invokes syscall: %s", f.Name, sys)
			}
		}
	}

	// 4. Encode grammar/kuda.bin -> GTSV3RAW & write sample .kd program.
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language() failed: %v", err)
	}
	rawBlob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatalf("encodeGTSV3Raw failed: %v", err)
	}
	blobPath := filepath.Join(tmpDir, "kuda.gtsv3raw")
	if err := os.WriteFile(blobPath, rawBlob, 0o644); err != nil {
		t.Fatalf("write blob: %v", err)
	}
	samplePath := filepath.Join(tmpDir, "sample.kd")
	if err := os.WriteFile(samplePath, []byte(lowerSampleProgram), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}

	// 5. Execute gtsv3_parse -> ast_build -> sema_check -> lower_module -> mir_optimize!
	cmd := exec.Command(binPath, blobPath, samplePath)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("lower_driver failed: %v\nstderr: %s", err, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 output lines, got %d:\n%s", len(lines), outBuf.String())
	}
	parseKV := func(line string) map[string]string {
		m := make(map[string]string)
		for _, tok := range strings.Fields(line) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				m[tok[:eq]] = tok[eq+1:]
			}
		}
		return m
	}
	p0, p1, p2 := parseKV(lines[0]), parseKV(lines[1]), parseKV(lines[2])
	if p0["PARSE"] != "true" || p0["AST"] != "true" || p0["SEMA"] != "true" || p0["LOW"] != "true" || p0["ERR"] != "0" {
		t.Fatalf("pipeline stage failed: %s", lines[0])
	}
	fns, _ := strconv.Atoi(p0["FNS"])
	stmts, _ := strconv.Atoi(p0["STMTS"])
	exprs, _ := strconv.Atoi(p0["EXPRS"])
	calls, _ := strconv.Atoi(p0["CALLS"])
	if fns != 3 || stmts < 8 || exprs < 10 || calls != 2 {
		t.Fatalf("unexpected lowered counts: %s", lines[0])
	}
	folds, _ := strconv.Atoi(p1["fold"])
	pruned, _ := strconv.Atoi(p1["pruned"])
	if folds == 0 || pruned < 2 {
		t.Fatalf("expected non-zero folds and >=2 pruned branches: %s", lines[1])
	}
	if p2["total"] != "0" || p2["SIG_EQ"] != "true" || p2["BODY_CHG"] != "true" {
		t.Fatalf("expected idempotent pass 2, stable sig digest, changed body digest: %s", lines[2])
	}

	t.Logf("kudac/lower.kd FULL 5-MODULE PIPELINE (gtsv3->ast->sema->lower->ir->opt) PASS!")
	t.Logf("  %s", lines[0])
	t.Logf("  %s", lines[1])
	t.Logf("  %s", lines[2])
	t.Logf("  bin=%d B | compile=%v | zero_alloc=true (%d/%d binary funcs allocates:null, %d pure pipeline funcs syscall:null)",
		buildRes.BinarySize, buildRes.CompileTime, len(facts), len(facts), pureFuncs)
}
