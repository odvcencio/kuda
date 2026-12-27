package kudac

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lint"
)

func TestSelfCompilePkgKDByPureKudac(t *testing.T) {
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

	// 1. Assemble full 10-file pure-Kuda kudac CLI (9 pure modules + main.kd).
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
	fullCLI := []byte(pureCompiler + "\n" + readBody("main.kd"))

	lintRep, err := lint.LintKDSource("kudac_stage2_cli.kd", fullCLI, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint cli failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint cli failed (%d errors, %d warnings): %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	cliMod, cliDiags, err := frontend.Compile("kudac_stage2_cli.kd", fullCLI)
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
	if !buildRes.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true on kudac CLI, facts=%s", string(buildRes.FactsRaw))
	}

	// 2. Stage GTSV3RAW blob and run pure-Kuda `kudac --named pkg.kd pkg_by_kudac.c kuda.gtsv3raw`!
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
	pkgByKudacC := filepath.Join(tmpDir, "pkg_by_kudac.c")
	cmd := exec.Command(kudacBin, "--named", "pkg.kd", pkgByKudacC, blobPath)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("kudac --named pkg.kd failed: %v\nstdout: %s\nstderr: %s", err, outBuf.String(), errBuf.String())
	}

	genBytes, err := os.ReadFile(pkgByKudacC)
	if err != nil {
		t.Fatal(err)
	}
	genC := string(genBytes)
	for _, forbidden := range []string{"kd_fs_", "memfs", "KD_NEED_OS_IO", "KD_NEED_PLAN9_NS"} {
		if strings.Contains(genC, forbidden) {
			t.Fatalf("self-compiled pkg_by_kudac.c unexpectedly referenced %s", forbidden)
		}
	}

	// Discover exact []u8 typedef emitted in pkg_by_kudac.c (e.g., seq24).
	sliceRe := regexp.MustCompile(`typedef struct \{ (?:const )?uint8_t \*data; uint64_t len; \} (seq[0-9]+);`)
	m := sliceRe.FindStringSubmatch(genC)
	if len(m) != 2 {
		t.Fatalf("could not find []u8 slice typedef in pkg_by_kudac.c (size=%d B)\nhead:\n%s",
			len(genC), genC[:min(len(genC), 1200)])
	}
	sliceType := m[1]

	// 3. Build C23 driver running ALL 25 assertions from pkg_test.go + FNV-64a parity!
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
		t.Fatalf("read examples/kdgrep/kuda.toml: %v", err)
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

	driverC := fmt.Sprintf(`
#include <stdio.h>
#include <stdint.h>
#include <stdbool.h>

static const uint8_t SAMPLE_TOML[] = %s;
static const uint8_t KDGREP_TOML[] = %s;
static const uint8_t SRC_PAYLOAD[] = %s;
static const uint8_t BAD_PAYLOAD[] = %s;
static const uint8_t WANT_SHA[32] = %s;

static %s mk_slice(const uint8_t *p, uint64_t n) {
  return (%s){ .data = (uint8_t *)p, .len = n };
}

int main(void) {
  %s m = mk_slice(SAMPLE_TOML, %du);
  ManifestSummary sum = pkg_parse_manifest(m);
  if (!sum.ok || sum.err_code != 0u) return 1;
  if (sum.member_count != 2u || sum.dep_count != 3u || sum.target_count != 2u) return 2;
  if (sum.caps_mask != (1ULL | 16ULL)) return 3;
  if (!(sum.name_start < sum.name_end && sum.version_start < sum.version_end && sum.edition_start < sum.edition_end)) return 27;

  %s km = mk_slice(KDGREP_TOML, %du);
  ManifestSummary ksum = pkg_parse_manifest(km);
  if (!ksum.ok || ksum.target_count != 1u) return 4;
  (void)pkg_parse_manifest(m);

  if (pkg_check_ceiling(0u, 0ULL) != 0u) return 5;
  if (pkg_check_ceiling(0u, 1ULL) != 4305u) return 6;
  if (pkg_check_ceiling(0u, 1024ULL) != 4306u) return 7;
  if (pkg_check_ceiling(1u, 1ULL) != 0u) return 8;
  if (pkg_check_ceiling(1u, 2ULL) != 0u) return 9;
  if (pkg_check_ceiling(1u, 4ULL) != 4305u) return 10;
  if (pkg_check_ceiling(1u, 2048ULL) != 4306u) return 11;
  if (pkg_check_ceiling(2u, 1024ULL) != 0u) return 12;
  if (pkg_check_ceiling(2u, 8192ULL) != 4305u) return 13;

  if (pkg_dag_reset(4u) != 0u) return 14;
  if (pkg_dag_add_dep(0u, 1u) != 0u) return 15;
  if (pkg_dag_add_dep(0u, 2u) != 0u) return 16;
  if (pkg_dag_add_dep(1u, 3u) != 0u) return 17;
  if (pkg_dag_add_dep(2u, 3u) != 0u) return 18;
  TopoResult tr = pkg_dag_topo_sort();
  if (!tr.ok || tr.sorted_count != 4u || tr.node_count != 4u) return 19;
  uint32_t t0 = pkg_dag_sorted_at(0u);
  uint32_t t1 = pkg_dag_sorted_at(1u);
  uint32_t t2 = pkg_dag_sorted_at(2u);
  uint32_t t3 = pkg_dag_sorted_at(3u);
  if (t0 != 3u || t1 != 1u || t2 != 2u || t3 != 0u) return 20;

  if (pkg_dag_reset(3u) != 0u) return 21;
  (void)pkg_dag_add_dep(0u, 1u);
  (void)pkg_dag_add_dep(1u, 2u);
  (void)pkg_dag_add_dep(2u, 0u);
  TopoResult cyc = pkg_dag_topo_sort();
  if (cyc.ok || cyc.err_code != 5001u || cyc.cycle_node >= 3u) return 22;

  %s payload = mk_slice(SRC_PAYLOAD, %du);
  %s exp = mk_slice(WANT_SHA, 32u);
  if (pkg_verify_sha256(payload, exp) != 0u) return 23;
  if (pkg_sha_word(0u) != %du) return 25;
  %s tampered = mk_slice(BAD_PAYLOAD, %du);
  if (pkg_verify_sha256(tampered, exp) != 5010u) return 24;
  if (pkg_fnv64(payload) != %duLL) return 26;

  printf("PKG_OK deps=%%u members=%%u topo=%%u,%%u,%%u,%%u cycle=%%u cap=%%u unsafe=%%u tamper=%%u\n",
    sum.dep_count, sum.member_count, t0, t1, t2, t3, cyc.err_code, 4305u, 4306u, 5010u);
  return 0;
}
`,
		cBytesLit([]byte(sampleToml)),
		cBytesLit(kdgrepToml),
		cBytesLit([]byte(srcPayload)),
		cBytesLit([]byte(badPayload)),
		cBytesLit(wantSHA[:]),
		sliceType, sliceType,
		sliceType, len(sampleToml),
		sliceType, len(kdgrepToml),
		sliceType, len(srcPayload),
		sliceType, wantWord0,
		sliceType, len(badPayload),
		wantFNV,
	)

	driverPath := filepath.Join(tmpDir, "pkg_self_driver.c")
	driverBin := filepath.Join(tmpDir, "pkg_self_bin")
	factsPath := filepath.Join(tmpDir, "pkg_self_facts.json")
	if err := os.WriteFile(driverPath, []byte(genC+"\n"+driverC), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "--facts="+factsPath, driverPath, "-o", driverBin).CombinedOutput(); err != nil {
		t.Fatalf("ftlc failed on self-compiled pkg_by_kudac.c: %v\n%s\nC size=%d B", err, string(out), len(genC))
	}

	// 4. Verify allocates: null and zero ambient syscalls on EVERY pkg_* func in ftlc --facts!
	rawFacts, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var factsDoc struct {
		Functions []struct {
			Name      string          `json:"name"`
			Runtime   bool            `json:"runtime"`
			Allocates json.RawMessage `json:"allocates"`
			Syscall   json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &factsDoc); err != nil {
		t.Fatalf("unmarshal facts: %v", err)
	}
	isNullJSON := func(raw json.RawMessage) bool {
		s := strings.TrimSpace(string(raw))
		return s == "" || s == "null" || s == "false"
	}
	syscallsByName := make(map[string]string, len(factsDoc.Functions))
	for _, fn := range factsDoc.Functions {
		syscallsByName[fn.Name] = strings.TrimSpace(string(fn.Syscall))
	}
	pkgChecked := 0
	for _, fn := range factsDoc.Functions {
		if !strings.HasPrefix(fn.Name, "pkg_") {
			continue
		}
		pkgChecked++
		if !isNullJSON(fn.Allocates) {
			t.Fatalf("self-compiled %s allocated on heap: %s", fn.Name, string(fn.Allocates))
		}
		assertPurePassNoAmbientSyscalls(t, fn.Name, fn.Syscall, syscallsByName)
	}
	if pkgChecked < 10 {
		t.Fatalf("expected >= 10 surviving pkg_* funcs in ftlc -O3 --facts (small helpers inline), got %d", pkgChecked)
	}

	// 5. Execute self-compiled pkg.kd ELF and assert exact PKG_OK parity with Go kuda!
	runOut, err := exec.Command(driverBin).CombinedOutput()
	if err != nil {
		t.Fatalf("pkg_self_bin failed: %v\nout=%q", err, string(runOut))
	}
	got := strings.TrimSpace(string(runOut))
	const want = "PKG_OK deps=3 members=2 topo=3,1,2,0 cycle=5001 cap=4305 unsafe=4306 tamper=5010"
	if got != want {
		t.Fatalf("self-compiled pkg.kd mismatch:\n got=%q\nwant=%q", got, want)
	}

	st, _ := os.Stat(driverBin)
	var elfSize int64
	if st != nil {
		elfSize = st.Size()
	}
	t.Logf("STAGE 2 SELF-COMPILATION PASS: pure-Kuda kudac compiled real 857-LOC kudac/pkg.kd -> native zero-alloc ELF!")
	t.Logf("  kudac_cli_elf=%d B | pkg_by_kudac.c=%d B | pkg_self_elf=%d B | pkg_funcs_zero_alloc=%d/%d | zero_ambient_syscalls=%d/%d",
		buildRes.BinarySize, len(genC), elfSize, pkgChecked, pkgChecked, pkgChecked, pkgChecked)
	t.Logf("  OUTPUT=%q (25/25 pkg_test assertions + FNV-64a parity!)", got)
}
