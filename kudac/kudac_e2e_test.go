package kudac

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lint"
)

const kudacE2EDriverKD = `
func run_e2e(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let pr: ParseResult = gtsv3_parse(blob_raw, src);
        let ar: AstSummary = ast_build(blob_raw, pr.root, src);
        let sr: SemaSummary = sema_check(blob_raw, src);
        let lr: LowerSummary = lower_module(blob_raw, src);
        let opt1: IrOptStats = mir_optimize();
        let opt2: IrOptStats = mir_optimize();
        let sig_after: u64 = mir_sig_digest(0u32);
        let body_after: u64 = mir_body_digest(0u32);
        let clen: u32 = c23_emit_module();

        println("META PARSE={} AST={} SEMA={} LOW={} FNS={} LOCS={} STMTS={} EXPRS={} CALLS={} ERR={}",
            pr.ok, ar.ok, sr.ok, lr.ok, lr.fn_count, lr.local_count,
            lr.stmt_count, lr.expr_count, lr.call_count, lr.err_count);
        println("OPT1 passes={} fold={} alg={} pruned={} dropped={} total={}",
            opt1.passes, opt1.folded_exprs, opt1.algebraic_opts,
            opt1.pruned_branches, opt1.dropped_stmts, opt1.total_changes);
        println("OPT2 total={} SIG_EQ={} BODY_CHG={} SIG={} BODY={}",
            opt2.total_changes, (lr.first_sig_digest == sig_after),
            (lr.first_body_digest != body_after), sig_after, body_after);

        println("===C23_BYTES===");
        var i: u32 = 0u32;
        while i < clen {
            println("{}", c23_byte(i));
            i = i + 1u32;
        }
        println("===C23_END===");

        let wlen: u32 = wasm_emit_module();
        println("SIZES c23={} wasm={}", clen, wlen);
        println("===WASM_BYTES===");
        i = 0u32;
        while i < wlen {
            println("{}", wasm_byte(i));
            i = i + 1u32;
        }
        println("===WASM_END===");
    }
    return 0;
}

pub func main() -> i32 uses /fs:ro {
    if os.argc() < 3 {
        eprintln("usage: kudac_e2e <blob> <file>");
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
        let _ok: i32 = run_e2e(blob_raw, os.argv(2))?;
    }
    return 0;
}
`

const kudacE2ESampleProgram = `pkg e2e_demo

func helper(x: i64, y: i64) -> i64 {
    let folded: i64 = (2 + 3) * 4;
    let ident: i64 = x * 1 + 0;
    if false {
        return 999;
    }
    if (x & 1) == 0 {
        return ident + y + folded;
    } else {
        return (ident * 2) + y + folded;
    }
}

pub func compute(n: i64) -> i64 {
    var acc: i64 = 0;
    var i: i64 = 0;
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

pub func entry(n: i64) -> i64 {
    return compute(n);
}
`

func TestKudacFullPipelineSourceToNativeAndWasm32Parity(t *testing.T) {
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
	pureCompiler := string(gtsv3Bytes) + "\n" +
		readBody("ast.kd") + "\n" +
		readBody("sema.kd") + "\n" +
		readBody("ir.kd") + "\n" +
		readBody("lower.kd") + "\n" +
		readBody("emit_c23.kd") + "\n" +
		readBody("emit_wasm32.kd")

	// 1. Strict architecture & lint check across all 7 pure compiler modules (KD7003!).
	lintRep, err := lint.LintKDSource("kudac_all.kd", []byte(pureCompiler), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Standalone pure library compile check (0 diagnostics, zero OS/FS/memfs runtime).
	libMod, libDiags, err := frontend.Compile("kudac_all.kd", []byte(pureCompiler))
	if err != nil {
		t.Fatalf("frontend.Compile pure compiler failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(pureCompiler), libDiags))
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pure compiler failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "memfs") {
		t.Fatalf("pure 7-module compiler unexpectedly pulled OS/FS/memfs runtime")
	}

	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not available: %v", err)
	}
	node := findNodeEmit(t)

	// 3. Build single native zero-alloc 7-module kudac binary via ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	combined := []byte(pureCompiler + kudacE2EDriverKD)
	mod, diags, err := frontend.Compile("kudac_e2e_driver.kd", combined)
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v\n%s", err, frontend.RenderDiagnostics(combined, diags))
	}
	tmpDir := t.TempDir()
	kudacBin := filepath.Join(tmpDir, "kudac_e2e")
	kudacC := filepath.Join(tmpDir, "kudac_e2e.c")
	werror := true
	buildRes, err := c23.Build(context.Background(), mod, c23.BuildOptions{
		OutputPath:       kudacBin,
		CSourcePath:      kudacC,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      combined,
	})
	if err != nil {
		t.Fatalf("ftlc build kudac_e2e failed: %v", err)
	}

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
	purePassCount := 0
	for _, fn := range factsDoc.Functions {
		if !isNullJSON(fn.Allocates) {
			t.Fatalf("function %s unexpectedly allocates on heap: %s", fn.Name, string(fn.Allocates))
		}
		if fn.Runtime || strings.HasPrefix(fn.Name, "kd_") || fn.Name == "kudac_run_e2e" || strings.Contains(fn.Name, "main") {
			continue
		}
		purePassCount++
		assertPurePassNoAmbientSyscalls(t, fn.Name, fn.Syscall, byName)
	}
	if purePassCount < 40 {
		t.Fatalf("expected >= 40 pure compiler funcs in facts, got %d", purePassCount)
	}

	// 4. Stage GTSV3RAW grammar blob & raw .kd source file, then run pure-Kuda kudac E2E!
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
	samplePath := filepath.Join(tmpDir, "e2e_sample.kd")
	if err := os.WriteFile(samplePath, []byte(kudacE2ESampleProgram), 0o600); err != nil {
		t.Fatalf("write sample: %v", err)
	}

	cmd := exec.Command(kudacBin, blobPath, samplePath)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("kudac_e2e failed: %v\nstderr: %s", err, errBuf.String())
	}
	outStr := outBuf.String()

	parseKV := func(line string) map[string]string {
		m := make(map[string]string)
		for _, tok := range strings.Fields(line) {
			if eq := strings.IndexByte(tok, '='); eq > 0 {
				m[tok[:eq]] = tok[eq+1:]
			}
		}
		return m
	}
	findLine := func(prefix string) string {
		for _, ln := range strings.Split(outStr, "\n") {
			if strings.HasPrefix(ln, prefix) {
				return ln
			}
		}
		t.Fatalf("missing %q line in output:\n%s", prefix, outStr)
		return ""
	}
	metaLine := findLine("META ")
	opt1Line := findLine("OPT1 ")
	opt2Line := findLine("OPT2 ")
	sizesLine := findLine("SIZES ")

	meta, opt1, opt2 := parseKV(metaLine), parseKV(opt1Line), parseKV(opt2Line)
	if meta["PARSE"] != "true" || meta["AST"] != "true" || meta["SEMA"] != "true" || meta["LOW"] != "true" || meta["ERR"] != "0" {
		t.Fatalf("pipeline stage failed: %s", metaLine)
	}
	if meta["FNS"] != "3" || meta["CALLS"] != "2" {
		t.Fatalf("unexpected fn/call counts: %s", metaLine)
	}
	folds, _ := strconv.Atoi(opt1["fold"])
	algs, _ := strconv.Atoi(opt1["alg"])
	pruned, _ := strconv.Atoi(opt1["pruned"])
	dropped, _ := strconv.Atoi(opt1["dropped"])
	if folds == 0 || algs == 0 || pruned < 2 || dropped < 2 {
		t.Fatalf("expected active optimizer passes: %s", opt1Line)
	}
	if opt2["total"] != "0" || opt2["SIG_EQ"] != "true" || opt2["BODY_CHG"] != "true" {
		t.Fatalf("expected idempotent pass 2, stable sig digest, changed body digest: %s", opt2Line)
	}

	parseByteLines := func(startMark, endMark string) []byte {
		s := strings.Index(outStr, startMark)
		e := strings.Index(outStr, endMark)
		if s < 0 || e <= s {
			t.Fatalf("missing markers %q / %q", startMark, endMark)
		}
		var out []byte
		for _, ln := range strings.Split(strings.TrimSpace(outStr[s+len(startMark):e]), "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			v, err := strconv.Atoi(ln)
			if err != nil {
				t.Fatalf("bad byte line %q: %v", ln, err)
			}
			out = append(out, byte(v))
		}
		return out
	}
	emittedC := string(parseByteLines("===C23_BYTES===\n", "===C23_END==="))
	wasmBytes := parseByteLines("===WASM_BYTES===\n", "===WASM_END===")

	// 5a. Leg 1: Compile & run pure-Kuda kudac's emitted C23 via ftlc -O3!
	genCPath := filepath.Join(tmpDir, "kudac_gen.c")
	genBin := filepath.Join(tmpDir, "kudac_gen")
	genDriver := emittedC + "\n#include <stdio.h>\nint main(void) {\n" +
		"  printf(\"%lld,%lld,%lld,%lld,%lld,%lld\\n\",\n" +
		"    (long long)fn1(0), (long long)fn1(1), (long long)fn1(5),\n" +
		"    (long long)fn1(10), (long long)fn1(25), (long long)fn2(10));\n" +
		"  return 0;\n}\n"
	if err := os.WriteFile(genCPath, []byte(genDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", genCPath, "-o", genBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on kudac-emitted C23: %v\n%s\nC:\n%s", err, string(out), emittedC)
	}
	kudacCOut, err := exec.Command(genBin).CombinedOutput()
	if err != nil {
		t.Fatalf("kudac_gen exec failed: %v\n%s", err, string(kudacCOut))
	}
	kudacCVals := strings.TrimSpace(string(kudacCOut))

	// 5b. Leg 2: Execute pure-Kuda kudac's emitted 0-import .wasm live in Node!
	wasmPath := filepath.Join(tmpDir, "kudac_gen.wasm")
	if err := os.WriteFile(wasmPath, wasmBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	js := `
const fs = require("node:fs");
const m = new WebAssembly.Module(fs.readFileSync(process.argv[1]));
const imps = WebAssembly.Module.imports(m);
if (imps.length !== 0) throw new Error("expected 0 imports, got " + JSON.stringify(imps));
const e = new WebAssembly.Instance(m, {}).exports;
const vals = [0n, 1n, 5n, 10n, 25n].map(n => e.fn1(n).toString());
vals.push(e.fn2(10n).toString());
console.log(vals.join(","));
`
	wasmOut, err := exec.Command(node, "-e", js, wasmPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed on kudac-emitted .wasm: %v\n%s", err, string(wasmOut))
	}
	kudacWasmVals := strings.TrimSpace(string(wasmOut))

	// 5c. Leg 3: Compile & run the exact same raw .kd source via Go kuda reference compiler!
	refMod, refDiags, err := frontend.Compile("e2e_sample.kd", []byte(kudacE2ESampleProgram))
	if err != nil {
		t.Fatalf("go kuda frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(kudacE2ESampleProgram), refDiags))
	}
	refC23, err := c23.Emit(refMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("go kuda c23.Emit failed: %v", err)
	}
	refCPath := filepath.Join(tmpDir, "go_ref.c")
	refBin := filepath.Join(tmpDir, "go_ref")
	refDriver := refC23.Source + "\n#include <stdio.h>\nint main(void) {\n" +
		"  printf(\"%lld,%lld,%lld,%lld,%lld,%lld\\n\",\n" +
		"    (long long)e2e_demo_compute(0), (long long)e2e_demo_compute(1), (long long)e2e_demo_compute(5),\n" +
		"    (long long)e2e_demo_compute(10), (long long)e2e_demo_compute(25), (long long)e2e_demo_entry(10));\n" +
		"  return 0;\n}\n"
	if err := os.WriteFile(refCPath, []byte(refDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", refCPath, "-o", refBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on go_kuda reference C23: %v\n%s", err, string(out))
	}
	refOut, err := exec.Command(refBin).CombinedOutput()
	if err != nil {
		t.Fatalf("go_ref exec failed: %v\n%s", err, string(refOut))
	}
	goKudaVals := strings.TrimSpace(string(refOut))

	// Exact independent arithmetic sanity check.
	refCalc := func(n int64) int64 {
		var acc int64
		for i := int64(0); i < n; i++ {
			if (i & 1) == 0 {
				acc += i + 2 + 20
			} else {
				acc += (i * 2) + 2 + 20
			}
		}
		return acc
	}
	want := strings.Join([]string{
		strconv.FormatInt(refCalc(0), 10),
		strconv.FormatInt(refCalc(1), 10),
		strconv.FormatInt(refCalc(5), 10),
		strconv.FormatInt(refCalc(10), 10),
		strconv.FormatInt(refCalc(25), 10),
		strconv.FormatInt(refCalc(10), 10),
	}, ",")

	if kudacCVals != want || kudacWasmVals != want || goKudaVals != want {
		t.Fatalf("3-way parity mismatch: want=%q kudac_c23=%q kudac_wasm32=%q go_kuda=%q\nC:\n%s",
			want, kudacCVals, kudacWasmVals, goKudaVals, emittedC)
	}

	t.Logf("STAGE 1 FULL 7-MODULE E2E PARITY PASS (source -> gtsv3 -> ast -> sema -> lower -> ir -> opt -> c23 + wasm32)!")
	t.Logf("  %s", metaLine)
	t.Logf("  %s", opt1Line)
	t.Logf("  %s", opt2Line)
	t.Logf("  %s", sizesLine)
	t.Logf("  kudac_elf=%d B | compile=%v | zero_alloc=%d/%d | pure_passes_zero_syscall=%d/%d",
		buildRes.BinarySize, buildRes.CompileTime, len(factsDoc.Functions), len(factsDoc.Functions), purePassCount, purePassCount)
	t.Logf("  3-WAY_PARITY want=%s kudac_c23=%s kudac_wasm32=%s go_kuda=%s (0 wasm imports)",
		want, kudacCVals, kudacWasmVals, goKudaVals)
}
