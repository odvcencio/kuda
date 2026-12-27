package kudac

import (
	"bytes"
	"context"
	"io/fs"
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

const stage2DriverKD = `
func run_lint_one(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let pr: ParseResult = gtsv3_parse(blob_raw, src);
        let ar: AstSummary = ast_build(blob_raw, pr.root, src);
        let ls: LintSummary = lint_module(blob_raw, src);
        println("LINT file={} PARSE={} AST={} OK={} OVF={} TOTAL={} K7001={} K7003={} K7004={} K7011={}",
            fpath, pr.ok, ar.ok, ls.ok, lint_overflow(), ls.finding_count,
            ls.kd7001_count, ls.kd7003_count, ls.kd7004_count, ls.kd7011_count);
    }
    return 0;
}

func run_fmt_one(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let pr: ParseResult = gtsv3_parse(blob_raw, src);
        if !pr.ok {
            println("FMT_ERR parse_failed");
            return 4;
        }
        let n: u32 = fmt_source(blob_raw, pr.root, src);
        if fmt_overflow() {
            println("FMT_ERR overflow");
            return 5;
        }
        println("===FMT_BYTES===");
        var i: u32 = 0u32;
        while i < n {
            println("{}", fmt_byte(i));
            i = i + 1u32;
        }
        println("===FMT_END===");
    }
    return 0;
}

pub func main() -> i32 uses /fs:ro {
    if os.argc() < 4 {
        eprintln("usage: stage2_cli <blob> <lint|fmt> <file>...");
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
        let mode: str = os.argv(2);
        let argc: usize = os.argc();
        var i: usize = 3usize;
        if mode == "fmt" {
            let _ok: i32 = run_fmt_one(blob_raw, os.argv(3))?;
        } else {
            while i < argc {
                let _ok: i32 = run_lint_one(blob_raw, os.argv(i))?;
                i = i + 1usize;
            }
        }
    }
    return 0;
}
`

func TestStage2PureKudaLintAndFmt(t *testing.T) {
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
		readBody("lint.kd") + "\n" +
		readBody("fmt.kd")

	// 1. Strict architecture & lint gate across gtsv3 + ast + lint + fmt (KD7003!).
	lintRep, err := lint.LintKDSource("kudac_stage2.kd", []byte(pureLib), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Standalone pure compilation check (0 diagnostics, zero OS/FS/memfs runtime).
	libMod, libDiags, err := frontend.Compile("kudac_stage2.kd", []byte(pureLib))
	if err != nil {
		t.Fatalf("frontend.Compile pure stage2 failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(pureLib), libDiags))
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure stage2 failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "kd_memfs") || strings.Contains(libC23.Source, "memfs_mount") {
		t.Fatalf("pure stage2 lint/fmt unexpectedly pulled OS/FS/memfs runtime")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Build native zero-alloc binary via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := []byte(pureLib + stage2DriverKD)
	mod, diags, err := frontend.Compile("stage2_cli.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v\n%s", err, frontend.RenderDiagnostics(combined, diags))
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "stage2_cli")
	cPath := filepath.Join(tmpDir, "stage2_cli.c")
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
		t.Fatalf("ftlc build stage2_cli failed: %v", err)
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
		if f.Name == "kudac_run_lint_one" || f.Name == "kudac_run_fmt_one" || strings.HasPrefix(f.Name, "kd_") || strings.Contains(f.Name, "main") {
			continue
		}
		if strings.Contains(f.Name, "lint_") || strings.Contains(f.Name, "fmt_") || strings.Contains(f.Name, "gtsv3_") || strings.Contains(f.Name, "ast_build") {
			pureFuncs++
			assertPurePassNoAmbientSyscalls(t, f.Name, f.Syscall, byName)
		}
	}
	if pureFuncs < 10 {
		t.Fatalf("expected >= 10 pure lint/fmt/ast/gtsv3 funcs, got %d", pureFuncs)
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

	// 5. Run pure-Kuda lint.kd across ALL stdlib/*.kd + examples/*.kd (0 false positives!).
	collectKD := func(root string) []string {
		var out []string
		if err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(p, ".kd") {
				out = append(out, p)
			}
			return nil
		}); err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
		return out
	}
	stdlibFiles := collectKD(filepath.Join("..", "stdlib"))
	exampleFiles := collectKD(filepath.Join("..", "examples"))
	allCorpus := append(append([]string{}, stdlibFiles...), exampleFiles...)
	if len(stdlibFiles) < 14 || len(exampleFiles) < 14 {
		t.Fatalf("expected >=14 stdlib and >=14 examples files, got %d and %d", len(stdlibFiles), len(exampleFiles))
	}

	args := append([]string{blobPath, "lint"}, allCorpus...)
	cmd := exec.Command(binPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("stage2_cli lint corpus failed: %v\nstderr: %s", err, errBuf.String())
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
	if len(lines) != len(allCorpus) {
		t.Fatalf("expected %d lint lines, got %d:\n%s", len(allCorpus), len(lines), outBuf.String())
	}
	for _, ln := range lines {
		kv := parseKV(ln)
		if kv["PARSE"] != "true" || kv["AST"] != "true" {
			t.Fatalf("parse/ast failed on corpus file: %s", ln)
		}
		if kv["OK"] != "true" || kv["OVF"] != "false" || kv["TOTAL"] != "0" {
			t.Fatalf("unexpected lint finding on clean stdlib/examples file: %s", ln)
		}
	}

	// 6. Negative fixtures for KD7001, KD7003, KD7004, and KD7011!
	negCases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "kd7001_gpu_loop.kd",
			src: `pkg neg7001
pub func bad_gpu() -> i32 uses /gpu:rw {
    var i: i32 = 0;
    while i < 4 {
        let _n: i32 = p9.write("/gpu/cmd", "draw");
        i = i + 1;
    }
    return i;
}
`,
			want: "K7001",
		},
		{
			name: "kd7003_memfs_pure.kd",
			src: `pkg neg7003
pub func pure_algo() -> i32 {
    let _x: i32 = memfs.open("/tmp/a");
    return 0;
}
`,
			want: "K7003",
		},
		{
			name: "kd7004_deep_cap.kd",
			src: `pkg neg7004
cap TooDeep at "/a/b" {
    file "c/d": ro u32,
    file "ctl1": ctl u32,
    file "ctl2": ctl u32,
}
`,
			want: "K7004",
		},
		{
			name: "kd7011_dead_branch.kd",
			src: `pkg neg7011
pub func dead_branches(x: i32) -> i32 {
    if false {
        return 1;
    }
    if (/* note */ true) {
        return x;
    }
    if /* note */ false {
        return 3;
    }
    while false {
        return 2;
    }
    return 0;
}
`,
			want: "K7011",
		},
		{
			name: "impl_methods_lint.kd",
			src: `pkg neg_impl
pub struct Widget {
    val: i32,
}
impl Widget {
    func gpu_loop(self: &Widget) -> i32 uses /gpu:rw {
        var i: i32 = 0;
        while i < 2 {
            let _n: i32 = p9.write("/gpu/cmd", "draw");
            i = i + 1;
        }
        return i;
    }
    func pure_memfs(self: &Widget) -> i32 {
        let _x: i32 = memfs.open("/tmp/a");
        return 0;
    }
    func dead_in_impl(self: &Widget) -> i32 {
        if /* note */ false {
            return 1;
        }
        return 0;
    }
}
`,
			want: "IMPL_ALL",
		},
	}

	for _, nc := range negCases {
		p := filepath.Join(tmpDir, nc.name)
		if err := os.WriteFile(p, []byte(nc.src), 0o600); err != nil {
			t.Fatal(err)
		}
		var nb, ne bytes.Buffer
		c := exec.Command(binPath, blobPath, "lint", p)
		c.Stdout = &nb
		c.Stderr = &ne
		if err := c.Run(); err != nil {
			t.Fatalf("lint negative %s failed: %v\nstderr: %s", nc.name, err, ne.String())
		}
		kv := parseKV(strings.TrimSpace(nb.String()))
		if kv["PARSE"] != "true" || kv["AST"] != "true" {
			t.Fatalf("negative %s failed to parse/build AST: %s", nc.name, strings.TrimSpace(nb.String()))
		}
		if nc.want == "IMPL_ALL" {
			k1, _ := strconv.Atoi(kv["K7001"])
			k3, _ := strconv.Atoi(kv["K7003"])
			k11, _ := strconv.Atoi(kv["K7011"])
			if k1 != 1 || k3 != 1 || k11 != 1 || kv["OK"] != "false" || kv["OVF"] != "false" {
				t.Fatalf("negative %s expected K7001=1 K7003=1 K7011=1 OK=false OVF=false, got: %s", nc.name, strings.TrimSpace(nb.String()))
			}
			continue
		}
		got, _ := strconv.Atoi(kv[nc.want])
		if got == 0 || kv["OK"] != "false" || kv["OVF"] != "false" {
			t.Fatalf("negative %s expected %s > 0, got: %s", nc.name, nc.want, strings.TrimSpace(nb.String()))
		}
		if nc.want == "K7004" && got < 2 {
			t.Fatalf("negative %s expected >=2 KD7004 findings (depth + ctl), got: %s", nc.name, strings.TrimSpace(nb.String()))
		}
		if nc.want == "K7011" && got != 4 {
			t.Fatalf("negative %s expected 4 KD7011 findings (if false, if (/* note */ true), if /* note */ false, while false), got: %s", nc.name, strings.TrimSpace(nb.String()))
		}
	}

	// 7. Formatter tests: messy source -> valid re-parse + strict idempotence fmt(fmt(src)) == fmt(src)!
	messySrc := `pkg   fmt_demo
//   keep leading comment
@wire(size=8,align=4)
pub  struct   Pair{pub   a :u32,pub  b:u32,}

pub  func   compute ( n : i64 ,m:i64)->i64   uses  /fs:ro{
var  acc :  i64=0;
let  s:str="hello   world {;}" ;
if(n>0){acc=acc+(n*2)-m;}else{acc=-1;}
return   acc ; // trailing comment
}



pub func  arr_test(xs:[]u8)->u8{var tmp:[4]u8;tmp[0]=xs[0];return tmp[0];}
`
	runFmt := func(src string) string {
		p := filepath.Join(tmpDir, "fmt_in.kd")
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		var fb, fe bytes.Buffer
		c := exec.Command(binPath, blobPath, "fmt", p)
		c.Stdout = &fb
		c.Stderr = &fe
		if err := c.Run(); err != nil {
			t.Fatalf("stage2_cli fmt failed: %v\nstdout: %s\nstderr: %s", err, fb.String(), fe.String())
		}
		outStr := fb.String()
		s := strings.Index(outStr, "===FMT_BYTES===\n")
		e := strings.Index(outStr, "===FMT_END===")
		if s < 0 || e <= s {
			t.Fatalf("missing FMT markers:\n%s", outStr)
		}
		var bs []byte
		for _, ln := range strings.Split(strings.TrimSpace(outStr[s+len("===FMT_BYTES===\n"):e]), "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			v, err := strconv.Atoi(ln)
			if err != nil {
				t.Fatalf("bad fmt byte %q: %v", ln, err)
			}
			bs = append(bs, byte(v))
		}
		return string(bs)
	}

	fmt1 := runFmt(messySrc)
	// Confirm formatted output preserves comments, strings, @attr, and slices cleanly.
	for _, wantSub := range []string{
		"//   keep leading comment",
		"// trailing comment",
		`"hello   world {;}"`,
		"@wire(size = 8, align = 4)",
		"xs: []u8",
		"var tmp: [4]u8",
		"} else {",
		"uses /fs:ro {",
	} {
		if !strings.Contains(fmt1, wantSub) {
			t.Fatalf("formatted output missing %q:\n%s", wantSub, fmt1)
		}
	}
	// Confirm 3+ consecutive blank lines collapsed to at most 1 blank line.
	if strings.Contains(fmt1, "\n\n\n") {
		t.Fatalf("formatted output did not collapse excessive blank lines:\n%s", fmt1)
	}
	// Confirm valid re-parse & strict idempotence: fmt(fmt(src)) == fmt(src)!
	fmt2 := runFmt(fmt1)
	if fmt2 != fmt1 {
		t.Fatalf("formatter is NOT idempotent!\n--- fmt1 ---\n%s\n--- fmt2 ---\n%s", fmt1, fmt2)
	}

	// Confirm clean Go frontend also parses fmt1 cleanly with 0 errors.
	if _, diags, err := frontend.Compile("fmt1.kd", []byte(fmt1)); err != nil {
		t.Fatalf("Go frontend failed to re-parse formatted output: %v\n%s\nFMT:\n%s",
			err, frontend.RenderDiagnostics([]byte(fmt1), diags), fmt1)
	}

	t.Logf("STAGE 2 PURE-KUDA lint.kd + fmt.kd PASS!")
	t.Logf("  corpus=%d/%d (%d stdlib + %d examples) 0 false positives | neg_checks=4/4 (KD7001, KD7003, KD7004, KD7011)", len(allCorpus), len(allCorpus), len(stdlibFiles), len(exampleFiles))
	t.Logf("  fmt: len=%d B -> re-parsed 0 errors, idempotent=true (fmt2 == fmt1)", len(fmt1))
	t.Logf("  bin=%d B | compile=%v | zero_alloc=%d/%d | pure_no_ambient_syscall=%d",
		buildRes.BinarySize, buildRes.CompileTime, len(facts), len(facts), pureFuncs)
}
