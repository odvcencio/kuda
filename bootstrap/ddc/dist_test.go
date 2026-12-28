package ddc

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestZeroGoTarballDistributionAndThreeWayDDC(t *testing.T) {
	root, ftlc := testTools(t)
	tmp := t.TempDir()
	seed, err := GenerateSeed(t.Context(), root, filepath.Join(tmp, "seed"))
	if err != nil {
		t.Fatal(err)
	}

	// Cover packaging, bootstrap and the final package smoke test with one shim.
	t.Chdir(tmp)
	if err := os.WriteFile("go", []byte("#!/bin/sh\n: > \"$0.called\"\nexit 127\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	defer func() {
		if _, err := os.Stat(filepath.Join(tmp, "go.called")); !os.IsNotExist(err) {
			t.Errorf("unexpected Go invocation or marker error: %v", err)
		}
	}()

	src := filepath.Join(root, "kudac")
	relBin := filepath.Join(tmp, "release_zero_go_tarball")
	if err := CompileKDScript(t.Context(), filepath.Join(root, "scripts", "release_zero_go_tarball.kd"), relBin); err != nil {
		t.Fatal(err)
	}
	release := func(out string) *exec.Cmd {
		return exec.CommandContext(t.Context(), relBin,
			"--seed", seed.SeedDir, "--blob", seed.BlobPath, "--src", src, "--out", out,
			"--pkg", filepath.Join(src, "pkg.kd"), "--version", "v0.10.0",
			"--bootstrap", filepath.Join(root, "scripts", "bootstrap_zero_go.kd"))
	}
	run := func(cmd *exec.Cmd) string {
		t.Helper()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args, err, out)
		}
		return string(out)
	}
	var digest string
	for _, archive := range []string{"a.tar.gz", "b.tar.gz"} {
		run(release(archive))
		hash, err := fileHash(archive)
		if err != nil {
			t.Fatal(err)
		}
		if digest != "" && digest != hash {
			t.Fatalf("archive SHA-256 mismatch: %s vs %s", digest, hash)
		}
		digest = hash
	}
	info, err := os.Stat("a.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("reproducible archive %d B SHA-256=%s", info.Size(), digest)

	reject := func(reason string) {
		t.Helper()
		if out, err := release("bad.tar.gz").CombinedOutput(); err == nil || !strings.Contains(string(out), reason) {
			t.Fatalf("expected rejection for %q, got %v: %s", reason, err, out)
		}
		if _, err := os.Stat("bad.tar.gz"); !os.IsNotExist(err) {
			t.Fatalf("unexpected output on rejection: %v", err)
		}
	}
	for _, extra := range []string{"kudac_common.h.gch", "unit_0.pch", ".extra"} {
		path := filepath.Join(seed.SeedDir, extra)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		reject("unexpected seed file")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	manifest := filepath.Join(seed.SeedDir, "seed_sha256.txt")
	records, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSpace(records), []byte("\n"))
	lines[1] = lines[0]
	if err := os.WriteFile(manifest, bytes.Join(lines, []byte("\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	reject("invalid manifest")
	if err := os.WriteFile(manifest, records, 0o600); err != nil {
		t.Fatal(err)
	}

	unit := filepath.Join(seed.SeedDir, "unit_0.c")
	data, err := os.ReadFile(unit)
	if err != nil {
		t.Fatal(err)
	}
	data[0] ^= 1
	if err := os.WriteFile(unit, data, 0o600); err != nil {
		t.Fatal(err)
	}
	reject("seed SHA-256 mismatch")

	unpackDir := t.TempDir()
	run(exec.CommandContext(t.Context(), "tar", "-xzf", "a.tar.gz", "-C", unpackDir))
	t.Chdir(filepath.Join(unpackDir, "kuda-stage0-src"))
	run(exec.CommandContext(t.Context(), "sha256sum", "-c", "SHA256SUMS"))
	checkDistribution(t)

	var results []*BootstrapResult
	for _, cc := range []string{ftlc, "gcc", "clang"} {
		path, err := exec.LookPath(cc)
		if err != nil {
			t.Logf("%s unavailable: %v", cc, err)
			continue
		}
		flags := "-std=gnu2x -include stdalign.h"
		if cc == ftlc {
			flags = ""
		}
		out := filepath.Join(tmp, "build-"+filepath.Base(cc))
		result, err := RunZeroGoBootstrap(t.Context(), "scripts/bootstrap_zero_go.kd", "stage0", blobName,
			"kudac", out, path, "kudac/pkg.kd", flags, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s elapsed=%v s3=%d B", result.CompilerVersion, result.Elapsed, result.S3Bytes)
		results = append(results, result)

		// Use only the emitted package and a local C entry point.
		const driver = `
#include <stdio.h>
int main(void) {
    if (pkg_dag_reset(2) || pkg_dag_add_dep(1, 0)) return 1;
    TopoResult order = pkg_dag_topo_sort();
    if (!order.ok || order.sorted_count != 2 || pkg_dag_sorted_at(0) != 0) return 2;
    printf("PKG_OK\n");
    return 0;
}
`
		pkg, err := os.ReadFile(result.PkgCPath)
		if err != nil {
			t.Fatal(err)
		}
		prog := filepath.Join(out, "check.c")
		bin := filepath.Join(out, "check")
		if err := os.WriteFile(prog, append(pkg, driver...), 0o600); err != nil {
			t.Fatal(err)
		}
		args := strings.Fields(flags)
		if cc == ftlc {
			args = []string{"-std=gnu23", "--cache=off"}
		}
		run(exec.CommandContext(t.Context(), path, append(args, "-O3", prog, "-o", bin)...))
		if got := run(exec.CommandContext(t.Context(), bin)); got != "PKG_OK\n" {
			t.Fatalf("%s package output %q", cc, got)
		}
		t.Logf("%s PKG_OK", cc)
	}
	if len(results) < 2 {
		t.Skip("DDC needs a second C compiler")
	}
	report, err := CompareDDC(results...)
	if err != nil {
		t.Fatal(err)
	}
	if !report.AllMatched || report.MatchedFiles != 8 || report.PkgSHA256 == "" {
		t.Fatalf("incomplete DDC: %+v", report)
	}
	for _, name := range append(unitNames(), pkgName) {
		t.Logf("%d-way DDC %s SHA-256=%s", len(results), name, results[0].Stage3SHA256[name])
	}
}

func checkDistribution(t *testing.T) {
	t.Helper()
	const script = "scripts/bootstrap_zero_go.kd"
	want := map[string]bool{"BUILD.txt": true, blobName: true, script: true, "stage0/seed_sha256.txt": true, "kudac/pkg.kd": true}
	for _, name := range coreFiles {
		want["kudac/"+name] = true
	}
	for _, name := range unitNames() {
		want["stage0/"+name] = true
	}

	var sums strings.Builder
	err := fs.WalkDir(os.DirFS("."), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || name == "SHA256SUMS" {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if name == script {
			mode = 0o755
		}
		if !want[name] || info.Mode() != mode {
			return fmt.Errorf("unexpected archive entry %s (%v)", name, info.Mode())
		}
		delete(want, name)
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if bytes.HasPrefix(data, []byte("\x7fELF")) {
			return fmt.Errorf("ELF binary in archive: %s", name)
		}
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(data), name)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("SHA256SUMS")
	if err != nil || len(want) != 0 || string(raw) != sums.String() {
		t.Fatalf("incomplete or unsorted distribution: missing=%v err=%v", want, err)
	}
}
