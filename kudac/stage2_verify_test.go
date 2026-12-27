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

const stage2VerifyDriverKD = `
func run_verify_one(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let pr: ParseResult = gtsv3_parse(blob_raw, src);
        let ar: AstSummary = ast_build(blob_raw, pr.root, src);
        let ok: bool = verify_module(blob_raw, src);
        println("VERIFY file={} PARSE={} AST={} OK={} OVF={} TOTAL={} CT={} NP={} K4401={} K8003={} K4301={}",
            fpath, pr.ok, ar.ok, ok, verify_overflow(), verify_count(),
            verify_ct_checked(), verify_np_checked(),
            verify_c4401(), verify_c8003(), verify_c4301());
    }
    return 0;
}

pub func main() -> i32 uses /fs:ro {
    if os.argc() < 3 {
        eprintln("usage: stage2_verify <blob> <file>...");
        return 2;
    }
    arena blob_arena(524288) {
        let blob_path: str = os.argv(1);
        let blob_raw: []u8 = fs.read_file(blob_arena, blob_path)?;
        let rc: i32 = gtsv3_load(blob_raw);
        if rc != 0 {
            eprintln("gtsv3_load failed: {}", rc);
            return 3;
        }
        let argc: usize = os.argc();
        var i: usize = 2usize;
        while i < argc {
            let _ok: i32 = run_verify_one(blob_raw, os.argv(i))?;
            i = i + 1usize;
        }
    }
    return 0;
}
`

func TestStage2PureKudaVerify(t *testing.T) {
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
		readBody("verify.kd")

	// 1. Strict lint across gtsv3 + ast + verify (0 errors, 0 warnings, Watch-Out #3!).
	lintRep, err := lint.LintKDSource("kudac_verify_lib.kd", []byte(pureLib), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Standalone pure compile check (0 diagnostics, zero OS/FS/memfs runtime).
	libMod, libDiags, err := frontend.Compile("kudac_verify_lib.kd", []byte(pureLib))
	if err != nil {
		t.Fatalf("frontend.Compile pure verify failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(pureLib), libDiags))
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure verify failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "kd_memfs") {
		t.Fatalf("pure stage2 verify.kd unexpectedly pulled OS/FS/memfs runtime")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Build native zero-alloc binary via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := []byte(pureLib + stage2VerifyDriverKD)
	mod, diags, err := frontend.Compile("stage2_verify.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v\n%s", err, frontend.RenderDiagnostics(combined, diags))
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "stage2_verify")
	cPath := filepath.Join(tmpDir, "stage2_verify.c")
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
		t.Fatalf("ftlc build stage2_verify failed: %v", err)
	}

	facts, err := ir.ParseFtlcFacts(buildRes.FactsRaw)
	if err != nil {
		t.Fatalf("ParseFtlcFacts failed: %v", err)
	}
	byName := buildSyscallMapFromFacts(facts)
	pureFuncs := 0
	for _, f := range facts {
		if f.Allocates != nil {
			t.Fatalf("function %s unexpectedly allocates on heap: %v", f.Name, f.Allocates)
		}
		if f.Name == "kudac_run_verify_one" || strings.HasPrefix(f.Name, "kd_") || strings.Contains(f.Name, "main") {
			continue
		}
		if strings.Contains(f.Name, "verify_") || strings.Contains(f.Name, "vf_") || strings.Contains(f.Name, "gtsv3_") || strings.Contains(f.Name, "ast_build") {
			pureFuncs++
			assertPurePassNoAmbientSyscalls(t, f.Name, f.Syscall, byName)
		}
	}
	if pureFuncs < 10 {
		t.Fatalf("expected >= 10 pure verify/ast/gtsv3 funcs, got %d", pureFuncs)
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
	if err := os.WriteFile(blobPath, rawBlob, 0o600); err != nil {
		t.Fatalf("write blob: %v", err)
	}

	// 5. Run pure-Kuda verify.kd across ALL stdlib/*.kd (0 false positives, pqc checked_ct >= 10!).
	stdlibFiles, err := filepath.Glob(filepath.Join("..", "stdlib", "*.kd"))
	if err != nil {
		t.Fatal(err)
	}
	if len(stdlibFiles) < 14 {
		t.Fatalf("expected >=14 stdlib/*.kd files, got %d", len(stdlibFiles))
	}
	args := append([]string{blobPath}, stdlibFiles...)
	cmd := exec.Command(binPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("stage2_verify stdlib failed: %v\nstderr: %s", err, errBuf.String())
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
	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != len(stdlibFiles) {
		t.Fatalf("expected %d verify lines, got %d:\n%s", len(stdlibFiles), len(lines), outBuf.String())
	}
	pqcCT := 0
	for _, ln := range lines {
		kv := parseKV(ln)
		if kv["PARSE"] != "true" || kv["AST"] != "true" {
			t.Fatalf("parse/ast failed on stdlib file: %s", ln)
		}
		if kv["OK"] != "true" || kv["OVF"] != "false" || kv["TOTAL"] != "0" {
			t.Fatalf("unexpected verify finding on clean stdlib file: %s", ln)
		}
		if strings.HasSuffix(kv["file"], "pqc.kd") {
			pqcCT, _ = strconv.Atoi(kv["CT"])
		}
	}
	if pqcCT < 10 {
		t.Fatalf("expected stdlib/pqc.kd checked_ct >= 10, got %d", pqcCT)
	}

	// 6. Negative fixtures for KD4401 (branch, div, table lookup, taint prop, impl, comment), KD8003, KD4301!
	negCases := []struct {
		name  string
		src   string
		k4401 int
		k8003 int
		k4301 int
		minCT int
		minNP int
	}{
		{
			name: "kd4401_branch_div_tbl.kd",
			src: `pkg neg4401
@constant_time
pub func leaky(secret: usize, tbl: []u8) -> u8 {
    let t: usize = secret ^ 1;
    if /* note */ t > 0 {
        return tbl[secret];
    }
    let _q: usize = secret / 3;
    return tbl[0];
}
`,
			k4401: 3,
			minCT: 1,
		},
		{
			name: "kd8003_no_panic.kd",
			src: `pkg neg8003
@no_panic
pub func risky(a: i32, b: i32) -> i32 {
    if b == 0 {
        panic("boom");
    }
    let _x: i32 = a / 0;
    let _y: i32 = a % b;
    let _ok: i32 = a / 4;
    return _ok;
}
`,
			k8003: 3,
			minNP: 1,
		},
		{
			name: "kd4301_p9_no_uses.kd",
			src: `pkg neg4301
pub func unauth() -> i32 {
    let _n: i32 = p9.write("/fs/a", "x");
    return 0;
}
`,
			k4301: 1,
		},
		{
			name: "impl_verify.kd",
			src: `pkg neg_impl_vf
pub struct Box {
    v: i32,
}
impl Box {
    @constant_time
    func bad_ct(self: &Box, s: i32) -> i32 {
        if /* note */ s > 0 {
            return 1;
        }
        return 0;
    }
    @no_panic
    func bad_np(self: &Box, a: i32, d: i32) -> i32 {
        return a / d;
    }
    func bad_cap(self: &Box) -> i32 {
        let _n: i32 = plan9.write("/net/x", "y");
        return 0;
    }
}
`,
			k4401: 1,
			k8003: 1,
			k4301: 1,
			minCT: 1,
			minNP: 1,
		},
		{
			name: "kd4401_5hop_and_base_taint.kd",
			src: `pkg neg4401_deep
pub struct SecretBuf {
    bytes: [8]u8,
}
@constant_time
pub func chain5(secret: i32) -> i32 {
    var a: i32 = 0;
    var b: i32 = 0;
    var c: i32 = 0;
    var d: i32 = 0;
    var e: i32 = 0;
    var i: i32 = 0;
    while i < 6 {
        e = d;
        d = c;
        c = b;
        b = a;
        a = secret;
        i = i + 1;
    }
    if e == 1 {
        return 1;
    }
    return 0;
}
@constant_time
pub func alias_and_field_idx(s: SecretBuf, secret_arr: []u8) -> i32 {
    let copy = secret_arr;
    if copy[0] == 1 {
        return 1;
    }
    if s.bytes[0] == 1 {
        return 2;
    }
    return 0;
}
`,
			k4401: 3,
			minCT: 2,
		},
	}

	for _, nc := range negCases {
		p := filepath.Join(tmpDir, nc.name)
		if err := os.WriteFile(p, []byte(nc.src), 0o600); err != nil {
			t.Fatal(err)
		}
		var nb, ne bytes.Buffer
		c := exec.Command(binPath, blobPath, p)
		c.Stdout = &nb
		c.Stderr = &ne
		if err := c.Run(); err != nil {
			t.Fatalf("verify negative %s failed: %v\nstderr: %s", nc.name, err, ne.String())
		}
		line := strings.TrimSpace(nb.String())
		kv := parseKV(line)
		if kv["PARSE"] != "true" || kv["AST"] != "true" || kv["OK"] != "false" || kv["OVF"] != "false" {
			t.Fatalf("negative %s unexpected header state: %s", nc.name, line)
		}
		g4401, _ := strconv.Atoi(kv["K4401"])
		g8003, _ := strconv.Atoi(kv["K8003"])
		g4301, _ := strconv.Atoi(kv["K4301"])
		gCT, _ := strconv.Atoi(kv["CT"])
		gNP, _ := strconv.Atoi(kv["NP"])
		if g4401 < nc.k4401 || g8003 < nc.k8003 || g4301 < nc.k4301 || gCT < nc.minCT || gNP < nc.minNP {
			t.Fatalf("negative %s missed expected counts (want K4401>=%d K8003>=%d K4301>=%d CT>=%d NP>=%d): %s",
				nc.name, nc.k4401, nc.k8003, nc.k4301, nc.minCT, nc.minNP, line)
		}
	}

	t.Logf("STAGE 2 PURE-KUDA verify.kd PASS!")
	t.Logf("  stdlib=%d/%d 0 false positives | stdlib/pqc.kd checked_ct=%d violations=0", len(stdlibFiles), len(stdlibFiles), pqcCT)
	t.Logf("  neg_checks=4/4 (KD4401 branch/div/table/taint, KD8003 panic/div0/nonlit, KD4301 p9/plan9, impl methods + comments)")
	t.Logf("  bin=%d B | compile=%v | zero_alloc=%d/%d | pure_no_ambient_syscall=%d",
		buildRes.BinarySize, buildRes.CompileTime, len(facts), len(facts), pureFuncs)
}
