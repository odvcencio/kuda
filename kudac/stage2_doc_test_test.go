package kudac

import (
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
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

const stage2DocTestDriverKD = `
func dump_doc_bytes() -> void {
    let n: u32 = doc_len()
    var i: u32 = 0u32
    while i < n {
        println("{}", doc_byte(i))
        i = i + 1u32
    }
}

func run_doc_one(blob_raw: []u8, fpath: str, as_json: bool) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let pr: ParseResult = gtsv3_parse(blob_raw, src)
        if !pr.ok {
            println("DOC_ERR parse_failed file={}", fpath)
            return 4i32
        }
        if as_json {
            let ds: DocSummary = doc_emit_json(blob_raw, pr.root, src)
            println("DOC_META file={} OK={} OVF={} ITEMS={} FN={} STRUCT={} ENUM={} TRAIT={} LEN={}",
                fpath, ds.ok, ds.overflow, ds.item_count, ds.fn_count, ds.struct_count, ds.enum_count, ds.trait_count, ds.out_len)
        } else {
            let ds: DocSummary = doc_emit_markdown(blob_raw, pr.root, src)
            println("DOC_META file={} OK={} OVF={} ITEMS={} FN={} STRUCT={} ENUM={} TRAIT={} LEN={}",
                fpath, ds.ok, ds.overflow, ds.item_count, ds.fn_count, ds.struct_count, ds.enum_count, ds.trait_count, ds.out_len)
        }
        println("===DOC_BYTES===")
        dump_doc_bytes()
        println("===DOC_END===")
    }
    return 0i32
}

func run_test_discover(blob_raw: []u8, fpath: str) -> !i32 uses /fs:ro {
    arena file_arena(262144) {
        let raw_src: []u8 = fs.read_file(file_arena, fpath)?
        let src: []u8 = asi_normalize(raw_src)
        let pr: ParseResult = gtsv3_parse(blob_raw, src)
        if !pr.ok {
            println("TR_ERR parse_failed")
            return 4i32
        }
        let ts: TestSummary = test_emit_harness(blob_raw, pr.root, src)
        println("TR_META OK={} OVF={} TOTAL={} BLOCKS={} VERIFIES={} FUNCS={} LEN={}",
            ts.ok, ts.overflow, ts.test_count, ts.test_block_count, ts.verify_count, ts.func_test_count, ts.harness_len)
        var i: u32 = 0u32
        while i < ts.test_count {
            println("TR_ITEM IDX={} KIND={} OFF={} NS={} NE={}",
                i, test_kind(i), test_offset(i), test_name_start(i), test_name_end(i))
            i = i + 1u32
        }
        println("===TR_BYTES===")
        let hn: u32 = test_harness_len()
        var j: u32 = 0u32
        while j < hn {
            println("{}", test_harness_byte(j))
            j = j + 1u32
        }
        println("===TR_END===")
    }
    return 0i32
}

pub func main() -> i32 uses /fs:ro {
    if os.argc() < 4 {
        eprintln("usage: stage2_doc_test <blob> <doc-md|doc-json|test> <file>")
        return 2i32
    }
    arena blob_arena(524288) {
        let blob_path: str = os.argv(1)
        let blob_raw: []u8 = fs.read_file(blob_arena, blob_path)?
        let rc: i32 = gtsv3_load(blob_raw)
        if rc != 0i32 {
            eprintln("gtsv3_load failed: {}", rc)
            return 3i32
        }
        let mode: str = os.argv(2)
        if mode == "doc-md" {
            let _ok: i32 = run_doc_one(blob_raw, os.argv(3), false)?
        } else if mode == "doc-json" {
            let _ok: i32 = run_doc_one(blob_raw, os.argv(3), true)?
        } else if mode == "test" {
            let _ok: i32 = run_test_discover(blob_raw, os.argv(3))?
        } else {
            eprintln("unknown mode: {}", mode)
            return 2i32
        }
    }
    return 0i32
}
`

func decodeDecimalBytes(t *testing.T, out, startMarker, endMarker string) []byte {
	t.Helper()
	si := strings.Index(out, startMarker+"\n")
	ei := strings.Index(out, "\n"+endMarker)
	if si < 0 || ei < si {
		t.Fatalf("missing byte markers %q..%q in:\n%s", startMarker, endMarker, out)
	}
	body := strings.TrimSpace(out[si+len(startMarker)+1 : ei])
	if body == "" {
		return nil
	}
	lines := strings.Split(body, "\n")
	buf := make([]byte, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		v, err := strconv.Atoi(ln)
		if err != nil || v < 0 || v > 255 {
			t.Fatalf("invalid byte line %q: %v", ln, err)
		}
		buf = append(buf, byte(v))
	}
	return buf
}

func parseKVLine(line string) map[string]string {
	m := make(map[string]string)
	for _, tok := range strings.Fields(line) {
		if eq := strings.IndexByte(tok, '='); eq > 0 {
			m[tok[:eq]] = tok[eq+1:]
		}
	}
	return m
}

func countGoPubDocDecls(t *testing.T, fpath string, src []byte) (fns, structs, enums, traits int) {
	t.Helper()
	af, diags, err := frontend.Parse(fpath, src)
	if err != nil {
		t.Fatalf("frontend.Parse(%s) failed: %v\n%s", fpath, err, frontend.RenderDiagnostics(src, diags))
	}
	for _, x := range af.Funcs {
		if x.Pub {
			fns++
		}
	}
	for _, x := range af.Structs {
		if x.Pub {
			structs++
		}
	}
	for _, x := range af.Enums {
		if x.Pub {
			enums++
		}
	}
	for _, x := range af.Traits {
		if x.Pub {
			traits++
		}
	}
	return fns, structs, enums, traits
}

func TestStage2PureKudaDocAndTestRunner(t *testing.T) {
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
		readBody("doc.kd") + "\n" +
		readBody("test_runner.kd")

	// 1. Strict architecture & lint gate (KD7003, KD7010, KD7011).
	lintRep, err := lint.LintKDSource("kudac_doc_test.kd", []byte(pureLib), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Verify pure library pulls zero OS/FS/memfs runtime.
	libMod, libDiags, err := frontend.Compile("kudac_doc_test.kd", []byte(pureLib))
	if err != nil {
		t.Fatalf("frontend.Compile pureLib failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(pureLib), libDiags))
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics compiling pureLib: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit pureLib failed: %v", err)
	}
	if strings.Contains(libC23.Source, "kd_fs_") || strings.Contains(libC23.Source, "kd_memfs") || strings.Contains(libC23.Source, "memfs_mount") {
		t.Fatalf("pure doc/test_runner library unexpectedly pulled OS/FS/memfs runtime")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}

	// 3. Compile combined driver with ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts.
	driverSrc := pureLib + "\n" + stage2DocTestDriverKD
	drvMod, drvDiags, err := frontend.Compile("stage2_doc_test.kd", []byte(driverSrc))
	if err != nil {
		t.Fatalf("frontend.Compile driver failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(driverSrc), drvDiags))
	}
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "stage2_doc_test")
	cPath := filepath.Join(tmpDir, "stage2_doc_test.c")
	werror := true
	buildRes, err := c23.Build(context.Background(), drvMod, c23.BuildOptions{
		OutputPath:       binPath,
		CSourcePath:      cPath,
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      []byte(driverSrc),
	})
	if err != nil {
		t.Fatalf("c23.Build(ftlc) failed: %v", err)
	}
	if !buildRes.AllZeroAlloc {
		t.Fatalf("expected all zero-alloc functions, facts: %s", string(buildRes.FactsRaw))
	}

	var factDoc struct {
		Functions []ir.FtlcFact `json:"functions"`
	}
	if err := json.Unmarshal(buildRes.FactsRaw, &factDoc); err != nil {
		t.Fatalf("unmarshal ftlc facts: %v", err)
	}
	syscallMap := buildSyscallMapFromFacts(factDoc.Functions)
	pureChecked := 0
	for _, fn := range factDoc.Functions {
		if strings.HasPrefix(fn.Name, "kudac_doc_") || strings.HasPrefix(fn.Name, "kudac_test_") || strings.HasPrefix(fn.Name, "kudac_tr_") {
			assertPurePassNoAmbientSyscalls(t, fn.Name, fn.Syscall, syscallMap)
			pureChecked++
		}
	}
	if pureChecked < 12 {
		t.Fatalf("expected >= 12 pure doc/test_runner funcs checked, got %d", pureChecked)
	}

	// 4. Write GTSV3RAW blob.
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	rawBlob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatalf("encodeGTSV3Raw: %v", err)
	}
	blobPath := filepath.Join(tmpDir, "kuda.gtsv3raw")
	if err := os.WriteFile(blobPath, rawBlob, 0o600); err != nil {
		t.Fatalf("write blob: %v", err)
	}

	// 5. Run doc.kd (Markdown + JSON) across ALL stdlib/*.kd modules (>= 14; now 17) and assert exact Go AST parity.
	stdlibFiles, err := filepath.Glob("../stdlib/*.kd")
	if err != nil || len(stdlibFiles) < 14 {
		t.Fatalf("expected >= 14 stdlib/*.kd files, got %d (err=%v)", len(stdlibFiles), err)
	}
	type jsonDoc struct {
		Module string `json:"module"`
		Items  []struct {
			Kind      string   `json:"kind"`
			Name      string   `json:"name"`
			Signature string   `json:"signature"`
			Uses      string   `json:"uses"`
			Doc       string   `json:"doc"`
			Attrs     []string `json:"attrs"`
		} `json:"items"`
	}
	totalDocItems := 0
	sawPQCDoc := false
	sawPQCCT := false
	for _, sf := range stdlibFiles {
		src, err := os.ReadFile(sf)
		if err != nil {
			t.Fatalf("read %s: %v", sf, err)
		}
		wantFn, wantSt, wantEn, wantTr := countGoPubDocDecls(t, sf, src)
		wantTotal := wantFn + wantSt + wantEn + wantTr

		// JSON mode
		jCmd := exec.Command(binPath, blobPath, "doc-json", sf)
		jOut, jErr := jCmd.CombinedOutput()
		if jErr != nil {
			t.Fatalf("doc-json failed on %s: %v\n%s", sf, jErr, string(jOut))
		}
		jStr := string(jOut)
		jMeta := parseKVLine(strings.SplitN(jStr, "\n", 2)[0])
		if jMeta["OK"] != "true" || jMeta["OVF"] != "false" {
			t.Fatalf("doc-json bad status on %s: %s", sf, jStr)
		}
		jBytes := decodeDecimalBytes(t, jStr, "===DOC_BYTES===", "===DOC_END===")
		if !json.Valid(jBytes) {
			t.Fatalf("doc-json emitted invalid JSON on %s:\n%s", sf, string(jBytes))
		}
		var jd jsonDoc
		if err := json.Unmarshal(jBytes, &jd); err != nil {
			t.Fatalf("unmarshal doc-json on %s: %v\n%s", sf, err, string(jBytes))
		}
		if len(jd.Items) != wantTotal {
			t.Fatalf("doc-json item count mismatch on %s: got %d (fn=%s st=%s en=%s tr=%s), want %d (fn=%d st=%d en=%d tr=%d)",
				sf, len(jd.Items), jMeta["FN"], jMeta["STRUCT"], jMeta["ENUM"], jMeta["TRAIT"],
				wantTotal, wantFn, wantSt, wantEn, wantTr)
		}
		gotFn, _ := strconv.Atoi(jMeta["FN"])
		gotSt, _ := strconv.Atoi(jMeta["STRUCT"])
		gotEn, _ := strconv.Atoi(jMeta["ENUM"])
		gotTr, _ := strconv.Atoi(jMeta["TRAIT"])
		if gotFn != wantFn || gotSt != wantSt || gotEn != wantEn || gotTr != wantTr {
			t.Fatalf("doc-json kind breakdown mismatch on %s: got (%d,%d,%d,%d) want (%d,%d,%d,%d)",
				sf, gotFn, gotSt, gotEn, gotTr, wantFn, wantSt, wantEn, wantTr)
		}
		if strings.HasSuffix(sf, "/pqc.kd") {
			for _, it := range jd.Items {
				for _, a := range it.Attrs {
					if a == "@constant_time" {
						sawPQCCT = true
					}
				}
				if strings.Contains(it.Doc, "Barrett") {
					sawPQCDoc = true
				}
			}
		}

		// Markdown mode
		mCmd := exec.Command(binPath, blobPath, "doc-md", sf)
		mOut, mErr := mCmd.CombinedOutput()
		if mErr != nil {
			t.Fatalf("doc-md failed on %s: %v\n%s", sf, mErr, string(mOut))
		}
		mStr := string(mOut)
		mMeta := parseKVLine(strings.SplitN(mStr, "\n", 2)[0])
		if mMeta["OK"] != "true" || mMeta["OVF"] != "false" {
			t.Fatalf("doc-md bad status on %s: %s", sf, mStr)
		}
		mBytes := decodeDecimalBytes(t, mStr, "===DOC_BYTES===", "===DOC_END===")
		mdText := string(mBytes)
		if !strings.HasPrefix(mdText, "# `") || (wantTotal > 0 && !strings.Contains(mdText, "## `pub ")) {
			t.Fatalf("doc-md missing headings on %s:\n%s", sf, mdText)
		}
		totalDocItems += len(jd.Items)
	}
	if !sawPQCCT || !sawPQCDoc {
		t.Fatalf("expected stdlib/pqc.kd doc extraction to capture @constant_time (%v) and Barrett comment (%v)", sawPQCCT, sawPQCDoc)
	}

	// 6. Test capability `uses` extraction + doc comments on a dedicated fixture.
	docFix := filepath.Join(tmpDir, "doc_fixture.kd")
	docFixSrc := `pkg demo.docs

// Reads config bytes safely.
@budget(arena = 4096)
@no_panic
pub func read_cfg(path: str) -> i32 uses /fs:ro {
    return 0i32
}

/// Internal helper (excluded).
func hidden_helper() -> i32 {
    return 1i32
}

/// Wire packet header.
@wire(size = 4, align = 1)
pub struct PktHdr {
    pub ver: u8,
}

pub func sig_with_comment( // brace { uses fake
    x: i32,
) -> i32 {
    return x
}
`
	if err := os.WriteFile(docFix, []byte(docFixSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	fxOut, err := exec.Command(binPath, blobPath, "doc-json", docFix).CombinedOutput()
	if err != nil {
		t.Fatalf("doc-json fixture failed: %v\n%s", err, string(fxOut))
	}
	fxJSON := decodeDecimalBytes(t, string(fxOut), "===DOC_BYTES===", "===DOC_END===")
	var fxDoc jsonDoc
	if err := json.Unmarshal(fxJSON, &fxDoc); err != nil || len(fxDoc.Items) != 3 {
		t.Fatalf("expected 3 pub items on doc fixture, got %d (err=%v): %s", len(fxDoc.Items), err, string(fxJSON))
	}
	if fxDoc.Items[0].Uses != "/fs:ro" || !strings.Contains(fxDoc.Items[0].Doc, "Reads config") || len(fxDoc.Items[0].Attrs) != 2 {
		t.Fatalf("unexpected item[0] in doc fixture: %+v", fxDoc.Items[0])
	}
	if fxDoc.Items[1].Name != "PktHdr" || !strings.Contains(fxDoc.Items[1].Doc, "Wire packet header.") {
		t.Fatalf("unexpected item[1] in doc fixture: %+v", fxDoc.Items[1])
	}
	if fxDoc.Items[2].Name != "sig_with_comment" || fxDoc.Items[2].Uses != "" ||
		strings.Contains(fxDoc.Items[2].Signature, "brace") || !strings.Contains(fxDoc.Items[2].Signature, "-> i32") {
		t.Fatalf("doc signature comment leaked/truncated item[2]: %+v", fxDoc.Items[2])
	}

	// 6b. Fail-closed doc_overflow() check (> 64 KiB doc comment, few CST comment nodes).
	docOvfFix := filepath.Join(tmpDir, "doc_overflow.kd")
	var docOvfBuf strings.Builder
	docOvfBuf.WriteString("pkg demo.ovf\n")
	longLine := "// " + strings.Repeat("0123456789abcdef", 150) + "\n"
	for k := 0; k < 30; k++ {
		docOvfBuf.WriteString(longLine)
	}
	docOvfBuf.WriteString("pub func huge_doc() -> i32 {\n    return 0i32\n}\n")
	if err := os.WriteFile(docOvfFix, []byte(docOvfBuf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	ovfDocOut, err := exec.Command(binPath, blobPath, "doc-json", docOvfFix).CombinedOutput()
	if err != nil {
		t.Fatalf("doc-json overflow fixture exec failed: %v\n%s", err, string(ovfDocOut))
	}
	ovfDocMeta := parseKVLine(strings.SplitN(string(ovfDocOut), "\n", 2)[0])
	if ovfDocMeta["OK"] != "false" || ovfDocMeta["OVF"] != "true" {
		t.Fatalf("expected doc_overflow() fail-closed (OK=false OVF=true), got: %s", strings.SplitN(string(ovfDocOut), "\n", 2)[0])
	}

	// 7. Run test_runner.kd discovery + live generated harness execution (incl. audit regressions).
	// First verify `s.assert(true)` and `mod.verify.invariant(true)` are NEVER rewritten in emitted harness bytes.
	dotAssertFix := filepath.Join(tmpDir, "dot_assert.kd")
	dotAssertSrc := "pkg sample.dot\ntest \"dot_assert\" {\n    s.assert(true)\n    mod.verify.invariant(true, \"ok\")\n}\n"
	if err := os.WriteFile(dotAssertFix, []byte(dotAssertSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	daOut, err := exec.Command(binPath, blobPath, "test", dotAssertFix).CombinedOutput()
	if err != nil {
		t.Fatalf("dot_assert harness emit failed: %v\n%s", err, string(daOut))
	}
	daHarness := string(decodeDecimalBytes(t, string(daOut), "===TR_BYTES===", "===TR_END==="))
	if !strings.Contains(daHarness, "s.assert(true)") || !strings.Contains(daHarness, "mod.verify.invariant(true, \"ok\")") || strings.Contains(daHarness, ".if !(") {
		t.Fatalf("method calls prefixed with '.' were wrongly rewritten:\n%s", daHarness)
	}

	testFix := filepath.Join(tmpDir, "sample_tests.kd")
	testFixSrc := `pkg sample.tests

struct Checker {
    ok: bool,
}

func add(a: i64, b: i64) -> i64 {
    return a + b
}

test "add_positive" {
    /* old assert(false) */
    assert(add(2, 3) == 5)
}

test "intentional_fail" {
    /* don't skip next check */ assert(add(2, 2) == 5)
}

test "method_check_kept" {
    let c: Checker = Checker.{ ok: true }
    assert(c.ok)
}

test "brace_{1+2}" {
    assert(true)
}

verify "invariant_ok" {
    verify.invariant(add(10, 5) == 15, "sum must match")
}

verify "prop_commutative"(a: u16, b: u16) {
    verify.invariant(add(a as i64, b as i64) == add(b as i64, a as i64), "commutative")
}

func test_bool_ok() -> bool {
    return add(4, 6) == 10
}

func test_i32_ok() -> i32 {
    if add(7, 8) == 15 {
        return 0i32
    }
    return 1i32
}

func test_helper(x: i32) -> i32 {
    return x
}
`
	if err := os.WriteFile(testFix, []byte(testFixSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	trOut, err := exec.Command(binPath, blobPath, "test", testFix).CombinedOutput()
	if err != nil {
		t.Fatalf("test discovery failed: %v\n%s", err, string(trOut))
	}
	trStr := string(trOut)
	trMeta := parseKVLine(strings.SplitN(trStr, "\n", 2)[0])
	if trMeta["OK"] != "true" || trMeta["OVF"] != "false" || trMeta["TOTAL"] != "9" ||
		trMeta["BLOCKS"] != "4" || trMeta["VERIFIES"] != "2" || trMeta["FUNCS"] != "3" {
		t.Fatalf("unexpected test discovery metadata: %s", trStr)
	}
	harnessSrc := decodeDecimalBytes(t, trStr, "===TR_BYTES===", "===TR_END===")
	hMod, hDiags, err := frontend.Compile("generated_harness.kd", harnessSrc)
	if err != nil {
		t.Fatalf("frontend.Compile generated harness failed: %v\n%s\n--- harness ---\n%s",
			err, frontend.RenderDiagnostics(harnessSrc, hDiags), string(harnessSrc))
	}
	hBin := filepath.Join(tmpDir, "harness")
	hRes, err := c23.Build(context.Background(), hMod, c23.BuildOptions{
		OutputPath:       hBin,
		CSourcePath:      filepath.Join(tmpDir, "harness.c"),
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      harnessSrc,
	})
	if err != nil {
		t.Fatalf("ftlc build generated harness failed: %v", err)
	}
	if !hRes.AllZeroAlloc {
		t.Fatalf("generated harness not zero-alloc: %s", string(hRes.FactsRaw))
	}
	hCmd := exec.Command(hBin)
	hOutBytes, hRunErr := hCmd.CombinedOutput()
	hOut := string(hOutBytes)
	if hRunErr == nil {
		t.Fatalf("expected non-zero exit due to intentional_fail, got 0:\n%s", hOut)
	}
	for _, want := range []string{
		"PASS add_positive",
		"FAIL intentional_fail",
		"PASS method_check_kept",
		"PASS brace_{1+2}",
		"PASS invariant_ok",
		"SKIP prop_commutative",
		"PASS test_bool_ok",
		"PASS test_i32_ok",
		"SKIP test_helper",
		"SUMMARY total=9 passed=6 failed=1 skipped=2",
	} {
		if !strings.Contains(hOut, want) {
			t.Fatalf("harness output missing %q:\n%s", want, hOut)
		}
	}

	// 7b. Fail-closed test_overflow() check (> 256 tests).
	trOvfFix := filepath.Join(tmpDir, "tr_overflow.kd")
	var trOvfBuf strings.Builder
	trOvfBuf.WriteString("pkg sample.ovf\n")
	for k := 0; k < 260; k++ {
		trOvfBuf.WriteString("test \"t")
		trOvfBuf.WriteString(strconv.Itoa(k))
		trOvfBuf.WriteString("\" {\n    assert(true)\n}\n")
	}
	if err := os.WriteFile(trOvfFix, []byte(trOvfBuf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	ovfTrOut, err := exec.Command(binPath, blobPath, "test", trOvfFix).CombinedOutput()
	if err != nil {
		t.Fatalf("test overflow fixture exec failed: %v\n%s", err, string(ovfTrOut))
	}
	ovfTrMeta := parseKVLine(strings.SplitN(string(ovfTrOut), "\n", 2)[0])
	if ovfTrMeta["OK"] != "false" || ovfTrMeta["OVF"] != "true" {
		t.Fatalf("expected test_overflow() fail-closed (OK=false OVF=true), got: %s", strings.SplitN(string(ovfTrOut), "\n", 2)[0])
	}

	fi, _ := os.Stat(binPath)
	t.Logf("TRACK 3A PURE-KUDA doc.kd + test_runner.kd PASS!")
	t.Logf("  stdlib_docs=%d/%d (%d pub items, JSON+MD exact Go AST parity, @constant_time+Barrett+comment+overflow verified)", len(stdlibFiles), len(stdlibFiles), totalDocItems)
	t.Logf("  test_runner=9 discovered (4 test, 2 verify, 3 func test_*) -> live zero-alloc harness: passed=6 failed=1 skipped=2 + overflow verified")
	t.Logf("  bin=%d B | compile=%v | zero_alloc=%d/%d | pure_no_ambient_syscall=%d",
		fi.Size(), buildRes.CompileTime, len(factDoc.Functions), len(factDoc.Functions), pureChecked)
}
