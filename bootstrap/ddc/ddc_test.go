package ddc

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
)

func testTools(t *testing.T) (root, ftlc string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	ftlc, err = c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	return root, ftlc
}

func TestZeroGoBootstrapAndDiverseDoubleCompiling(t *testing.T) {
	root, ftlc := testTools(t)
	compilers := []string{ftlc}
	for _, name := range []string{"gcc", "clang"} {
		if path, err := exec.LookPath(name); err == nil {
			compilers = append(compilers, path)
		}
	}
	if len(compilers) < 2 {
		t.Skip("DDC needs gcc or clang alongside ftlc")
	}

	tmp := t.TempDir()
	seed, err := GenerateSeed(t.Context(), root, filepath.Join(tmp, "seed"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("kudac1=%d B blob SHA-256=%s", seed.Kudac1Bytes, seed.BlobSHA256)
	script := filepath.Join(root, "scripts", "bootstrap_zero_go.sh")
	src := filepath.Join(root, "kudac")
	var results []*BootstrapResult
	for i, cc := range compilers {
		flags := ""
		if i != 0 {
			// Probe the spelling and C23 alignas support without linking.
			probe := exec.CommandContext(t.Context(), cc, "-std=gnu23", "-x", "c", "-fsyntax-only", "-")
			probe.Stdin = strings.NewReader("alignas(16) unsigned char buf[16];\n")
			if err := probe.Run(); err != nil {
				flags = "-std=gnu2x -include stdalign.h"
			}
		}
		out := filepath.Join(tmp, fmt.Sprintf("compiler %d", i))
		res, err := RunZeroGoBootstrap(t.Context(), script, seed.SeedDir, seed.BlobPath, src, out, cc,
			filepath.Join(src, "pkg.kd"), flags, true)
		if err != nil {
			t.Errorf("%s: %v", cc, err)
			continue
		}
		t.Logf("%s (%s) extra flags=%q s1=%d B s2=%d B s3=%d B elapsed=%v",
			cc, res.CompilerVersion, flags, res.S1Bytes, res.S2Bytes, res.S3Bytes, res.Elapsed)
		for _, name := range append(unitNames(), pkgName) {
			t.Logf("%s %s SHA-256=%s", cc, name, res.Stage3SHA256[name])
		}
		results = append(results, res)
	}
	if len(results) != len(compilers) {
		t.FailNow()
	}
	report, err := CompareDDC(results...)
	if err != nil {
		t.Fatal(err)
	}
	if !report.AllMatched || report.MatchedFiles != 8 || report.PkgSHA256 == "" || report.PkgSHA256 != results[0].PkgCSHA256 {
		t.Fatalf("incomplete DDC report: %+v", report)
	}
	// Close the loop back to the supplied C seed as well as across drivers.
	for _, name := range unitNames() {
		if got, want := results[0].Stage3SHA256[name], seed.FileSHA256[name]; got != want {
			t.Fatalf("%s: stage 3=%s seed=%s", name, got, want)
		}
	}
	checkPackage(t, root, ftlc, results[0].PkgCPath)
}

func TestZeroGoBootstrapRejectsTamperedSeed(t *testing.T) {
	root, _ := testTools(t)
	tmp := t.TempDir()
	seed, err := GenerateSeed(t.Context(), root, filepath.Join(tmp, "seed"))
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(tmp, "tampered seed")
	if err := os.CopyFS(bad, os.DirFS(seed.SeedDir)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bad, "unit_0.c")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("empty unit_0.c")
	}
	data[0] ^= 1
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Record any compiler invocation, including a premature version query.
	cc := filepath.Join(tmp, "compiler probe")
	if err := os.WriteFile(cc, []byte("#!/bin/sh\n: > \"$0.called\"\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = RunZeroGoBootstrap(t.Context(), filepath.Join(root, "scripts", "bootstrap_zero_go.sh"),
		bad, filepath.Join(bad, blobName), filepath.Join(root, "kudac"), filepath.Join(tmp, "out"), cc, "", "", true)
	if err == nil || !strings.Contains(err.Error(), "seed SHA-256 mismatch: unit_0.c") {
		t.Fatalf("expected unit_0.c integrity failure, got %v", err)
	}
	if _, err := os.Stat(cc + ".called"); !os.IsNotExist(err) {
		t.Fatalf("expected rejection before invoking compiler, marker stat: %v", err)
	}
}

func TestCompareDDCRejectsDivergence(t *testing.T) {
	result := func(cc string) *BootstrapResult {
		sums := make(map[string]string)
		for _, name := range append(unitNames(), pkgName) {
			sums[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
		}
		return &BootstrapResult{Compiler: cc, Stage3SHA256: sums, PkgCSHA256: sums[pkgName]}
	}
	a, b := result("a"), result("b")
	if _, err := CompareDDC(a, b); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(unitNames(), pkgName) {
		c := result("c")
		c.Stage3SHA256[name] = strings.Repeat("0", 64)
		c.PkgCSHA256 = c.Stage3SHA256[pkgName]
		if _, err := CompareDDC(a, b, c); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("expected mismatch for %s in third build, got %v", name, err)
		}
	}
	delete(b.Stage3SHA256, pkgName)
	b.PkgCSHA256 = ""
	if _, err := CompareDDC(b, a); err == nil {
		t.Fatal("accepted package in only one build")
	}
	delete(a.Stage3SHA256, pkgName)
	a.PkgCSHA256 = ""
	if _, err := CompareDDC(a, b); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*BootstrapResult{a, b} {
		delete(r.Stage3SHA256, "unit_6.c")
	}
	if _, err := CompareDDC(a, b); err == nil {
		t.Fatal("accepted two incomplete manifests")
	}
}

// checkPackage follows the fixed-point driver in kudac/stage2_fixedpoint_test.go.
// Its checks group the 25 package assertions and add FNV-64a parity.
func checkPackage(t *testing.T, root, ftlc, path string) {
	t.Helper()
	pkg, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sliceRe := regexp.MustCompile(`typedef struct \{ (?:const )?uint8_t \*data; uint64_t len; \} (seq[0-9]+);`)
	m := sliceRe.FindStringSubmatch(string(pkg))
	if len(m) != 2 {
		t.Fatalf("missing []u8 typedef in pkg_by_s3.c")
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
	const srcPayload = "pkg demo_app\npub func main() -> i32 { return 0 }\n"
	const badPayload = "pkg demo_app\npub func main() -> i32 { return 1 }\n"
	wantSHA := sha256.Sum256([]byte(srcPayload))
	wantWord0 := binary.BigEndian.Uint32(wantSHA[:4])
	fnvH := fnv.New64a()
	_, _ = fnvH.Write([]byte(srcPayload))
	wantFNV := fnvH.Sum64()
	kdgrepToml, err := os.ReadFile(filepath.Join(root, "examples", "kdgrep", "kuda.toml"))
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

	tmp := t.TempDir()
	driver := filepath.Join(tmp, "pkg_driver.c")
	bin := filepath.Join(tmp, "pkg_driver")
	if err := os.WriteFile(driver, append(pkg, "\n"+drv...), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", driver, "-o", bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile package driver: %v\n%s", err, out)
	}
	out, err := exec.CommandContext(t.Context(), bin).Output()
	if err != nil {
		t.Fatalf("package driver: %v\n%s", err, out)
	}
	const want = "PKG_OK deps=3 members=2 topo=3,1,2,0 cycle=5001 cap=4305 unsafe=4306 tamper=5010\n"
	if string(out) != want {
		t.Fatalf("package driver stdout=%q want=%q", out, want)
	}
	t.Logf("%s", out)
}
