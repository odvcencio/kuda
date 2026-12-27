package kudac

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lint"
)

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestStage2MultiFileFixedPoint(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	readBody := func(name string) string {
		b, rerr := os.ReadFile(name)
		if rerr != nil {
			t.Fatalf("read %s: %v", name, rerr)
		}
		return strings.Replace(string(b), "pkg kudac\n", "", 1)
	}

	// 1. Build Stage 1 kudac1 (Go kuda -> C23 -> ftlc -O3 -Werror --facts).
	gtsv3Bytes, err := os.ReadFile("gtsv3.kd")
	if err != nil {
		t.Fatal(err)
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
	fullCLI := []byte(pureBuf.String() + "\n" + readBody("main.kd"))

	lintRep, err := lint.LintKDSource("kudac1_cli.kd", fullCLI, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint kudac1 failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint kudac1 failed (%d errors, %d warnings): %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	cliMod, cliDiags, err := frontend.Compile("kudac1_cli.kd", fullCLI)
	if err != nil {
		t.Fatalf("frontend.Compile kudac1 failed: %v\n%s", err, frontend.RenderDiagnostics(fullCLI, cliDiags))
	}

	tmpDir := t.TempDir()
	kudac1Bin := filepath.Join(tmpDir, "kudac1")
	werror := true
	b1, err := c23.Build(context.Background(), cliMod, c23.BuildOptions{
		OutputPath:       kudac1Bin,
		CSourcePath:      filepath.Join(tmpDir, "kudac1.c"),
		OptLevel:         "-O3",
		NoCache:          true,
		WarningsAsErrors: &werror,
		SourceBytes:      fullCLI,
	})
	if err != nil {
		t.Fatalf("ftlc build kudac1 failed: %v", err)
	}
	if !b1.AllZeroAlloc {
		t.Fatalf("kudac1 not all zero-alloc: %s", string(b1.FactsRaw))
	}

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
		t.Fatal(err)
	}

	coreFiles := []string{
		"gtsv3.kd", "ast.kd", "sema.kd", "ir.kd", "lower.kd", "emit_c23.kd", "main.kd",
	}

	emitAllUnits := func(compilerBin, outDir string) (map[string]string, []string, time.Duration) {
		t.Helper()
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		hashes := make(map[string]string, len(coreFiles)+1)
		cPaths := make([]string, 0, len(coreFiles))
		start := time.Now()

		runUnit := func(selector, outName string) string {
			outPath := filepath.Join(outDir, outName)
			args := append([]string{"--unit", blobPath, outPath, selector}, coreFiles...)
			cmd := exec.Command(compilerBin, args...)
			var so, se bytes.Buffer
			cmd.Stdout = &so
			cmd.Stderr = &se
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s --unit %s -> %s failed: %v\nstdout: %s\nstderr: %s",
					filepath.Base(compilerBin), selector, outName, err, so.String(), se.String())
			}
			b, rerr := os.ReadFile(outPath)
			if rerr != nil {
				t.Fatal(rerr)
			}
			hashes[outName] = sha256Hex(b)
			return outPath
		}

		_ = runUnit("h", "kudac_common.h")
		for i := range coreFiles {
			cPaths = append(cPaths, runUnit(strconv.Itoa(i), fmt.Sprintf("unit_%d.c", i)))
		}
		return hashes, cPaths, time.Since(start)
	}

	buildKudacELF := func(unitDir string, cPaths []string, outBin, factsOut string) int64 {
		t.Helper()
		// Compile the 7 generated C translation units truly separately with ftlc -std=gnu23 -O3 -Wall -Wextra -Werror -c, then link!
		objPaths := make([]string, 0, len(cPaths))
		for i, cp := range cPaths {
			obj := filepath.Join(unitDir, fmt.Sprintf("unit_%d.o", i))
			args := []string{"-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "-I" + unitDir, "-c", cp, "-o", obj}
			if out, err := exec.Command(ftlc, args...).CombinedOutput(); err != nil {
				t.Fatalf("ftlc compile unit_%d.c failed: %v\n%s", i, err, string(out))
			}
			objPaths = append(objPaths, obj)
		}
		linkArgs := append([]string{"-O3", "--cache=off"}, objPaths...)
		linkArgs = append(linkArgs, "-o", outBin)
		if out, err := exec.Command(ftlc, linkArgs...).CombinedOutput(); err != nil {
			t.Fatalf("ftlc link %s failed: %v\n%s", filepath.Base(outBin), err, string(out))
		}
		if factsOut != "" {
			// Also run --facts over the multi-TU invocation (or verify single-file facts separately).
			fArgs := append([]string{"-std=gnu23", "-O3", "-I" + unitDir, "--cache=off", "--facts=" + factsOut}, cPaths...)
			fArgs = append(fArgs, "-o", outBin+".factsbin")
			if out, err := exec.Command(ftlc, fArgs...).CombinedOutput(); err != nil {
				t.Fatalf("ftlc --facts %s failed: %v\n%s", filepath.Base(outBin), err, string(out))
			}
			_ = os.Remove(outBin + ".factsbin")
		}
		st, err := os.Stat(outBin)
		if err != nil {
			t.Fatal(err)
		}
		return st.Size()
	}

	// 2. Stage 2: kudac1 compiles all 7 core kudac modules -> stage2/ -> kudac2 ELF (ZERO Go compiler passes!).
	stage2Dir := filepath.Join(tmpDir, "stage2")
	s2Hashes, s2CPaths, s2Dur := emitAllUnits(kudac1Bin, stage2Dir)

	// Confirm pure units 0..5 contain zero OS/FS/IO/memfs symbols.
	for i := 0; i < 6; i++ {
		cb, err := os.ReadFile(s2CPaths[i])
		if err != nil {
			t.Fatal(err)
		}
		cs := string(cb)
		for _, bad := range []string{"kd_fs_", "memfs", "fprintf(", "printf(", "<stdio.h>", "malloc(", "calloc(", "realloc("} {
			if strings.Contains(cs, bad) {
				t.Fatalf("pure Stage 2 unit_%d.c (%s) unexpectedly contains %q", i, coreFiles[i], bad)
			}
		}
	}

	kudac2Bin := filepath.Join(tmpDir, "kudac2")
	s2FactsPath := filepath.Join(tmpDir, "kudac2_facts.json")
	kudac2Size := buildKudacELF(stage2Dir, s2CPaths, kudac2Bin, s2FactsPath)

	rawFacts, err := os.ReadFile(s2FactsPath)
	if err != nil {
		t.Fatal(err)
	}
	var factsDoc struct {
		Functions []struct {
			Name      string          `json:"name"`
			Allocates json.RawMessage `json:"allocates"`
			Syscall   json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &factsDoc); err != nil {
		t.Fatalf("unmarshal kudac2 facts: %v", err)
	}
	isNullJSON := func(raw json.RawMessage) bool {
		s := strings.TrimSpace(string(raw))
		return s == "" || s == "null" || s == "false"
	}
	for _, fn := range factsDoc.Functions {
		if !isNullJSON(fn.Allocates) {
			t.Fatalf("kudac2 function %s unexpectedly allocates on heap: %s", fn.Name, string(fn.Allocates))
		}
	}

	// 3. Stage 3: kudac2 compiles the exact same 7 core kudac modules -> stage3/ -> bit-exact fixed point!
	stage3Dir := filepath.Join(tmpDir, "stage3")
	s3Hashes, s3CPaths, s3Dur := emitAllUnits(kudac2Bin, stage3Dir)

	allFiles := append([]string{"kudac_common.h"}, func() []string {
		out := make([]string, len(coreFiles))
		for i := range coreFiles {
			out[i] = fmt.Sprintf("unit_%d.c", i)
		}
		return out
	}()...)
	for _, name := range allFiles {
		if s2Hashes[name] != s3Hashes[name] {
			t.Fatalf("STAGE 2 != STAGE 3 MISMATCH on %s:\n  stage2=%s\n  stage3=%s",
				name, s2Hashes[name], s3Hashes[name])
		}
	}
	kudac3Bin := filepath.Join(tmpDir, "kudac3")
	kudac3Size := buildKudacELF(stage3Dir, s3CPaths, kudac3Bin, "")

	// 4. Cross-generation pkg.kd proof: kudac1, kudac2, kudac3 emit bit-identical pkg_by_kudac*.c -> PKG_OK!
	pkg1Path := filepath.Join(tmpDir, "pkg1.c")
	pkg2Path := filepath.Join(tmpDir, "pkg2.c")
	pkg3Path := filepath.Join(tmpDir, "pkg3.c")
	for _, pair := range []struct{ bin, out string }{
		{kudac1Bin, pkg1Path},
		{kudac2Bin, pkg2Path},
		{kudac3Bin, pkg3Path},
	} {
		if out, err := exec.Command(pair.bin, "--named", "pkg.kd", pair.out, blobPath).CombinedOutput(); err != nil {
			t.Fatalf("%s --named pkg.kd failed: %v\n%s", filepath.Base(pair.bin), err, string(out))
		}
	}
	pkg1, _ := os.ReadFile(pkg1Path)
	pkg2, _ := os.ReadFile(pkg2Path)
	pkg3, _ := os.ReadFile(pkg3Path)
	h1, h2, h3 := sha256Hex(pkg1), sha256Hex(pkg2), sha256Hex(pkg3)
	if h1 != h2 || h2 != h3 {
		t.Fatalf("pkg.kd emission mismatch across generations:\n  kudac1=%s\n  kudac2=%s\n  kudac3=%s", h1, h2, h3)
	}

	// Execute pkg2.c via ftlc -O3 -Werror and assert exact PKG_OK parity.
	sliceRe := regexp.MustCompile(`typedef struct \{ (?:const )?uint8_t \*data; uint64_t len; \} (seq[0-9]+);`)
	m := sliceRe.FindStringSubmatch(string(pkg2))
	if len(m) != 2 {
		t.Fatalf("missing []u8 typedef in pkg2.c")
	}
	sliceType := m[1]

	const sampleToml = `[package]
name = "demo_app"
version = "0.5.0"
edition = "2026"

[workspace]
members = ["core", "cli"]

[targets]
enabled = ["c23", "wasm32"]

[capabilities]
allow = ["/fs:ro", "/clock:ro"]

[dependencies]
mathlib = { path = "../mathlib", version = "1.0.0", pure = true, caps = [] }
storage = { path = "../storage", version = "1.2.0", caps = ["/fs:rw"] }
lowlevel = { path = "../lowlevel", version = "0.3.0", caps = ["/unsafe/raw:rw"], unsafe = true }
`
	const srcPayload = "pkg demo_app\npub func main() -> i32 { return 0; }\n"
	const badPayload = "pkg demo_app\npub func main() -> i32 { return 1; }\n"
	wantSHA := sha256.Sum256([]byte(srcPayload))
	wantWord0 := binary.BigEndian.Uint32(wantSHA[:4])
	fnvH := fnv.New64a()
	_, _ = fnvH.Write([]byte(srcPayload))
	wantFNV := fnvH.Sum64()
	kdgrepToml, err := os.ReadFile(filepath.Join("..", "examples", "kdgrep", "kuda.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cBytesLit := func(b []byte) string {
		var sb strings.Builder
		sb.WriteByte('{')
		for i, v := range b {
			if i > 0 {
				sb.WriteString(",")
			}
			fmt.Fprintf(&sb, "%du", v)
		}
		sb.WriteByte('}')
		return sb.String()
	}
	drv := fmt.Sprintf(`
#include <stdio.h>
#include <stdint.h>
#include <stdbool.h>
static const uint8_t SAMPLE_TOML[] = %s;
static const uint8_t KDGREP_TOML[] = %s;
static const uint8_t SRC_PAYLOAD[] = %s;
static const uint8_t BAD_PAYLOAD[] = %s;
static const uint8_t WANT_SHA[32] = %s;
static %s mk_sl(const uint8_t *p, uint64_t n) { return (%s){ .data = (uint8_t *)p, .len = n }; }
int main(void) {
  %s m = mk_sl(SAMPLE_TOML, %du);
  ManifestSummary sum = pkg_parse_manifest(m);
  if (!sum.ok || sum.err_code != 0u || sum.member_count != 2u || sum.dep_count != 3u || sum.target_count != 2u || sum.caps_mask != 17ULL) return 1;
  if (!(sum.name_start < sum.name_end && sum.version_start < sum.version_end && sum.edition_start < sum.edition_end)) return 2;
  ManifestSummary ksum = pkg_parse_manifest(mk_sl(KDGREP_TOML, %du));
  if (!ksum.ok || ksum.target_count != 1u) return 3;
  (void)pkg_parse_manifest(m);
  if (pkg_check_ceiling(0u, 0ULL) != 0u || pkg_check_ceiling(0u, 1ULL) != 4305u || pkg_check_ceiling(0u, 1024ULL) != 4306u) return 4;
  if (pkg_check_ceiling(1u, 1ULL) != 0u || pkg_check_ceiling(1u, 2ULL) != 0u || pkg_check_ceiling(1u, 4ULL) != 4305u || pkg_check_ceiling(1u, 2048ULL) != 4306u) return 5;
  if (pkg_check_ceiling(2u, 1024ULL) != 0u || pkg_check_ceiling(2u, 8192ULL) != 4305u) return 6;
  if (pkg_dag_reset(4u) != 0u || pkg_dag_add_dep(0u,1u) || pkg_dag_add_dep(0u,2u) || pkg_dag_add_dep(1u,3u) || pkg_dag_add_dep(2u,3u)) return 7;
  TopoResult tr = pkg_dag_topo_sort();
  if (!tr.ok || tr.sorted_count != 4u || tr.node_count != 4u) return 8;
  uint32_t t0=pkg_dag_sorted_at(0u), t1=pkg_dag_sorted_at(1u), t2=pkg_dag_sorted_at(2u), t3=pkg_dag_sorted_at(3u);
  if (t0!=3u || t1!=1u || t2!=2u || t3!=0u) return 9;
  if (pkg_dag_reset(3u) != 0u) return 10;
  (void)pkg_dag_add_dep(0u,1u); (void)pkg_dag_add_dep(1u,2u); (void)pkg_dag_add_dep(2u,0u);
  TopoResult cyc = pkg_dag_topo_sort();
  if (cyc.ok || cyc.err_code != 5001u || cyc.cycle_node >= 3u) return 11;
  %s payload = mk_sl(SRC_PAYLOAD, %du), exp = mk_sl(WANT_SHA, 32u), bad = mk_sl(BAD_PAYLOAD, %du);
  if (pkg_verify_sha256(payload, exp) != 0u || pkg_sha_word(0u) != %du || pkg_verify_sha256(bad, exp) != 5010u || pkg_fnv64(payload) != %duLL) return 12;
  printf("PKG_OK deps=%%u members=%%u topo=%%u,%%u,%%u,%%u cycle=%%u cap=%%u unsafe=%%u tamper=%%u\n",
    sum.dep_count, sum.member_count, t0, t1, t2, t3, cyc.err_code, 4305u, 4306u, 5010u);
  return 0;
}
`, cBytesLit([]byte(sampleToml)), cBytesLit(kdgrepToml), cBytesLit([]byte(srcPayload)), cBytesLit([]byte(badPayload)), cBytesLit(wantSHA[:]),
		sliceType, sliceType, sliceType, len(sampleToml), len(kdgrepToml),
		sliceType, len(srcPayload), len(badPayload), wantWord0, wantFNV)

	pkgDrvPath := filepath.Join(tmpDir, "pkg2_drv.c")
	pkgBinPath := filepath.Join(tmpDir, "pkg2_bin")
	if err := os.WriteFile(pkgDrvPath, []byte(string(pkg2)+"\n"+drv), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", pkgDrvPath, "-o", pkgBinPath).CombinedOutput(); err != nil {
		t.Fatalf("ftlc pkg2.c failed: %v\n%s", err, string(out))
	}
	pkgOut, err := exec.Command(pkgBinPath).CombinedOutput()
	if err != nil {
		t.Fatalf("pkg2_bin failed: %v\n%s", err, string(pkgOut))
	}
	gotPkg := strings.TrimSpace(string(pkgOut))
	const wantPkg = "PKG_OK deps=3 members=2 topo=3,1,2,0 cycle=5001 cap=4305 unsafe=4306 tamper=5010"
	if gotPkg != wantPkg {
		t.Fatalf("pkg2 mismatch: got=%q want=%q", gotPkg, wantPkg)
	}

	t.Logf("TRUE STAGE 2 == STAGE 3 MULTI-FILE SELF-HOSTED FIXED POINT PASS (7 core kudac modules, 6,811 LOC)!")
	t.Logf("  kudac1_elf=%d B | kudac2_elf=%d B (zero_alloc=%d/%d) | kudac3_elf=%d B",
		b1.BinarySize, kudac2Size, len(factsDoc.Functions), len(factsDoc.Functions), kudac3Size)
	t.Logf("  stage2_emit=%v | stage3_emit=%v", s2Dur, s3Dur)
	for _, name := range allFiles {
		t.Logf("  FIXED_POINT %-15s sha256=%s (s2==s3)", name, s2Hashes[name])
	}
	t.Logf("  PKG_SHA256 kudac1==kudac2==kudac3=%s | %s", h2, gotPkg)
}
