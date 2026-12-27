package kudac

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

const semaDriverKD = `
fn sema_one(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let src: []u8 = fs::read_file(file_arena, fpath)?;
        let s: SemaSummary = sema_check_from_src(blob_raw, src);
        println("OK={} SYMS={} ERR={} WARN={} FN={} WIRE={} FSM={} CAPS={} CALLS={} DUP={} CAPERR={} ATTR={} DIG={}",
            s.ok, s.sym_count, s.error_count, s.warning_count, s.fn_checked,
            s.wire_checked, s.fsm_checked, s.cap_entries, s.call_edges,
            s.dup_errors, s.cap_errors, s.attr_errors, s.digest);
        let mut i: u32 = 0u32;
        while i < sema_diag_count() {
            println("DIAG code={} byte={}", sema_diag_code_at(i), sema_diag_byte_at(i));
            i = i + 1u32;
        }
    }
    return 0;
}

pub fn main() -> i32 uses /fs:ro {
    if os::argc() < 3 {
        eprintln("usage: sema_driver <blob> <file>...");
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
        let mut fi: usize = 2usize;
        while fi < os::argc() {
            let fpath: str = os::argv(fi);
            let _ok: i32 = sema_one(blob_raw, fpath)?;
            fi = fi + 1usize;
        }
    }
    return 0;
}
`

func TestSemaPureKuda(t *testing.T) {
	gtsv3Src, err := os.ReadFile("gtsv3.kd")
	if err != nil {
		t.Fatalf("read gtsv3.kd: %v", err)
	}
	astSrc, err := os.ReadFile("ast.kd")
	if err != nil {
		t.Fatalf("read ast.kd: %v", err)
	}
	semaSrc, err := os.ReadFile("sema.kd")
	if err != nil {
		t.Fatalf("read sema.kd: %v", err)
	}

	astBody := strings.Replace(string(astSrc), "pkg kudac\n", "", 1)
	semaBody := strings.Replace(string(semaSrc), "pkg kudac\n", "", 1)
	pureLib := string(gtsv3Src) + "\n" + astBody + "\n" + semaBody

	// 1. Strict lint (0 errors, 0 warnings, Watch-Out #3 pure in-memory!).
	lintRep, err := lint.LintKDSource("kudac_sema.kd", []byte(pureLib), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Compile standalone pure library (0 diags, 0 OS/FS/memfs runtime).
	libMod, libDiags, err := frontend.Compile("kudac_sema.kd", []byte(pureLib))
	if err != nil {
		t.Fatalf("frontend.Compile pure lib failed: %v (diags=%v)", err, libDiags)
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure lib failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "memfs") {
		t.Fatalf("pure library unexpectedly pulled OS/FS/memfs runtime")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Compile pure library + CLI driver via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := []byte(pureLib + semaDriverKD)
	mod, diags, err := frontend.Compile("sema_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v (diags=%v)", err, diags)
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "sema_driver")
	cPath := filepath.Join(tmpDir, "sema_driver.c")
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
	pureSemaFuncs := 0
	for _, f := range facts {
		if f.Allocates != nil {
			t.Fatalf("function %s unexpectedly allocates on heap: %v", f.Name, f.Allocates)
		}
		if f.Name != "kudac_sema_one" && (strings.Contains(f.Name, "sema_") || strings.Contains(f.Name, "gtsv3_") || strings.Contains(f.Name, "ast_build")) {
			pureSemaFuncs++
			sys := strings.TrimSpace(string(f.Syscall))
			if sys != "" && sys != "null" && sys != "false" {
				t.Fatalf("pure sema function %s unexpectedly invokes syscall: %s", f.Name, sys)
			}
		}
	}

	// 4. Encode grammar/kuda.bin -> GTSV3RAW.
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

	// 5. Positive suite: ALL examples/*.kd + ALL stdlib/*.kd + selfhost/compiler.kd (0 false errors!).
	var posFiles []string
	for _, pat := range []string{"../examples/*.kd", "../stdlib/*.kd", "../selfhost/compiler.kd"} {
		m, gerr := filepath.Glob(pat)
		if gerr != nil {
			t.Fatalf("glob %s: %v", pat, gerr)
		}
		sort.Strings(m)
		posFiles = append(posFiles, m...)
	}
	if len(posFiles) < 20 {
		t.Fatalf("expected >= 20 real .kd files, found %d", len(posFiles))
	}

	// 6. Negative suite: KD2001 duplicate decl, KD4201 missing uses capability, KD2601 bad @wire, KD2701 bad @fsm.
	negCases := []struct {
		name     string
		wantCode string
		src      string
	}{
		{
			name:     "dup_decl_kd2001.kd",
			wantCode: "2001",
			src: `pkg neg_dup
pub fn alpha() -> i32 { return 1; }
pub fn alpha() -> i32 { return 2; }
`,
		},
		{
			name:     "cap_missing_kd4201.kd",
			wantCode: "4201",
			src: `pkg neg_cap
extern "c" fn write_log(fd: i32) -> i32 uses /fs/journal:wo;
pub fn pure_caller() -> i32 {
    return write_log(1);
}
`,
		},
		{
			name:     "wire_missing_size_kd2601.kd",
			wantCode: "2601",
			src: `pkg neg_wire
@wire
pub struct BadWire {
    x: u32,
}
`,
		},
		{
			name:     "fsm_missing_initial_kd2701.kd",
			wantCode: "2701",
			src: `pkg neg_fsm
@fsm
pub enum BadFsm : u8 {
    Idle = 0,
    Done = 1,
}
`,
		},
	}

	var allFiles []string
	allFiles = append(allFiles, posFiles...)
	for _, nc := range negCases {
		p := filepath.Join(tmpDir, nc.name)
		if err := os.WriteFile(p, []byte(nc.src), 0o644); err != nil {
			t.Fatalf("write %s: %v", nc.name, err)
		}
		allFiles = append(allFiles, p)
	}

	cmd := exec.Command(binPath, append([]string{blobPath}, allFiles...)...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("sema_driver failed: %v\nstderr: %s", err, errBuf.String())
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	parseKV := func(line string) map[string]string {
		m := make(map[string]string)
		for _, tok := range strings.Fields(line) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				m[tok[:eq]] = tok[eq+1:]
			}
		}
		return m
	}

	li := 0
	var totalSyms, totalFns, totalWires, totalFSMs, totalCaps, totalCalls uint64
	for _, fpath := range posFiles {
		if li >= len(lines) {
			t.Fatalf("unexpected end of output at %s", fpath)
		}
		line := lines[li]
		li++
		kv := parseKV(line)
		var diagsOut []string
		for li < len(lines) && strings.HasPrefix(lines[li], "DIAG ") {
			diagsOut = append(diagsOut, lines[li])
			li++
		}
		if kv["OK"] != "true" || kv["ERR"] != "0" {
			t.Fatalf("unexpected sema error on clean file %s: %s diags=%v", fpath, line, diagsOut)
		}
		v, _ := strconv.ParseUint(kv["SYMS"], 10, 64)
		totalSyms += v
		v, _ = strconv.ParseUint(kv["FN"], 10, 64)
		totalFns += v
		v, _ = strconv.ParseUint(kv["WIRE"], 10, 64)
		totalWires += v
		v, _ = strconv.ParseUint(kv["FSM"], 10, 64)
		totalFSMs += v
		v, _ = strconv.ParseUint(kv["CAPS"], 10, 64)
		totalCaps += v
		v, _ = strconv.ParseUint(kv["CALLS"], 10, 64)
		totalCalls += v
	}

	for _, nc := range negCases {
		if li >= len(lines) {
			t.Fatalf("unexpected end of output at negative case %s", nc.name)
		}
		line := lines[li]
		li++
		kv := parseKV(line)
		foundCode := false
		var diagsOut []string
		for li < len(lines) && strings.HasPrefix(lines[li], "DIAG ") {
			dkv := parseKV(lines[li])
			if dkv["code"] == nc.wantCode {
				foundCode = true
			}
			diagsOut = append(diagsOut, lines[li])
			li++
		}
		if kv["OK"] != "false" || !foundCode {
			t.Fatalf("negative case %s expected KD%s, got %s diags=%v", nc.name, nc.wantCode, line, diagsOut)
		}
	}

	t.Logf("kudac/sema.kd: %d/%d real .kd files 0 false errors! (syms=%d fns=%d wire=%d fsm=%d caps=%d calls=%d)",
		len(posFiles), len(posFiles), totalSyms, totalFns, totalWires, totalFSMs, totalCaps, totalCalls)
	t.Logf("  negative checks: %d/%d PASS (KD2001 dup, KD4201 missing uses, KD2601 @wire, KD2701 @fsm)",
		len(negCases), len(negCases))
	t.Logf("  bin=%d B | compile=%v | zero_alloc=true (%d/%d binary funcs allocates:null, %d pure sema/ast/parser funcs syscall:null)",
		buildRes.BinarySize, buildRes.CompileTime, len(facts), len(facts), pureSemaFuncs)
}
