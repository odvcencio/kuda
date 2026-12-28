// Package ddc builds a C23 bootstrap seed and compares self-hosted output
// across C compilers. The seed manifest must come from a trusted source.
package ddc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

const (
	blobName = "kuda.gtsv3raw"
	pkgName  = "pkg_by_s3.c"
)

var coreFiles = []string{"gtsv3.kd", "ast.kd", "sema.kd", "ir.kd", "lower.kd", "emit_c23.kd", "main.kd"}

func unitNames() []string {
	names := []string{"kudac_common.h"}
	for i := range coreFiles {
		names = append(names, fmt.Sprintf("unit_%d.c", i))
	}
	return names
}

// SeedManifest records the eight C files separately from the grammar blob.
type SeedManifest struct {
	SeedDir, BlobPath string
	FileSHA256        map[string]string
	BlobSHA256        string
	Kudac1Bytes       int64
}

// BootstrapResult includes the optional package in Stage3SHA256 when emitted.
type BootstrapResult struct {
	Compiler, CompilerVersion     string
	OutDir, KudacS3Path, PkgCPath string
	S1Bytes, S2Bytes, S3Bytes     int64
	Elapsed                       time.Duration
	Stage3SHA256                  map[string]string
	PkgCSHA256                    string
}

// DDCReport counts the common header and translation units in MatchedFiles.
// PkgSHA256 records the separate package comparison.
type DDCReport struct {
	Compilers    []string
	MatchedFiles int
	PkgSHA256    string
	AllMatched   bool
}

func fileHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// GenerateSeed populates a new or empty directory with source, blob and hashes.
// The temporary compiler and its build products stay outside the seed.
func GenerateSeed(ctx context.Context, repoRoot, seedDir string) (*SeedManifest, error) {
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(seedDir)
	if err != nil {
		return nil, err
	}
	if len(entries) != 0 {
		return nil, fmt.Errorf("seed directory %q must be empty", seedDir)
	}
	srcDir := filepath.Join(repoRoot, "kudac")
	var sources []string
	for _, name := range coreFiles {
		sources = append(sources, filepath.Join(srcDir, name))
	}

	// Only the initial frontend build needs the other three backends.
	var cli bytes.Buffer
	for _, name := range []string{
		"gtsv3.kd", "ast.kd", "sema.kd", "ir.kd", "lower.kd",
		"emit_c23.kd", "emit_wasm32.kd", "emit_abi.kd", "emit_gopkg.kd", "main.kd",
	} {
		body, err := os.ReadFile(filepath.Join(srcDir, name))
		if err != nil {
			return nil, err
		}
		if cli.Len() != 0 {
			cli.WriteByte('\n')
			body = bytes.Replace(body, []byte("pkg kudac\n"), nil, 1)
		}
		cli.Write(body)
	}
	tmp, err := os.MkdirTemp("", "ddc-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "kudac1")
	build, err := compileKD(ctx, "kudac1_cli.kd", cli.Bytes(), bin, "-O3")
	if err != nil {
		return nil, fmt.Errorf("build kudac1: %w", err)
	}
	if !build.AllZeroAlloc {
		return nil, fmt.Errorf("kudac1 failed zero-allocation check: %s", build.FactsRaw)
	}

	lang, err := grammar.Language()
	if err != nil {
		return nil, err
	}
	raw, err := EncodeGTSV3Raw(lang)
	if err != nil {
		return nil, err
	}
	seed := &SeedManifest{
		SeedDir: seedDir, BlobPath: filepath.Join(seedDir, blobName),
		FileSHA256: make(map[string]string), BlobSHA256: fmt.Sprintf("%x", sha256.Sum256(raw)),
		Kudac1Bytes: build.BinarySize,
	}
	if err := os.WriteFile(seed.BlobPath, raw, 0o600); err != nil {
		return nil, err
	}
	var manifest strings.Builder
	fmt.Fprintf(&manifest, "%s  %s\n", seed.BlobSHA256, blobName)
	for i, name := range unitNames() {
		selector := "h"
		if i > 0 {
			selector = strconv.Itoa(i - 1)
		}
		path := filepath.Join(seedDir, name)
		args := append([]string{"--unit", seed.BlobPath, path, selector}, sources...)
		if out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("kudac1 --unit %s: %w\n%s", name, err, out)
		}
		sum, err := fileHash(path)
		if err != nil {
			return nil, err
		}
		seed.FileSHA256[name] = sum
		fmt.Fprintf(&manifest, "%s  %s\n", sum, name)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "seed_sha256.txt"), []byte(manifest.String()), 0o600); err != nil {
		return nil, err
	}
	return seed, nil
}

// ParseSHA256File reads one lowercase digest, two spaces and a unique basename per line.
func ParseSHA256File(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sums := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for line := 1; scanner.Scan(); line++ {
		sum, name, ok := strings.Cut(scanner.Text(), "  ")
		if !ok || !validDigest(sum) || name == "" || name == "." || name == ".." ||
			filepath.Base(name) != name || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\\\x00") {
			return nil, fmt.Errorf("%s:%d: invalid SHA-256 record", path, line)
		}
		if _, found := sums[name]; found {
			return nil, fmt.Errorf("%s:%d: duplicate record for %s", path, line, name)
		}
		sums[name] = sum
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(sums) == 0 {
		return nil, fmt.Errorf("%s: empty SHA-256 manifest", path)
	}
	return sums, nil
}

func validDigest(sum string) bool {
	_, err := hex.DecodeString(sum)
	return err == nil && len(sum) == 2*sha256.Size && sum == strings.ToLower(sum)
}

func compileKD(ctx context.Context, name string, src []byte, outPath, opt string) (*c23.BuildResult, error) {
	mod, diags, err := frontend.Compile(name, src)
	if err != nil || len(diags) > 0 {
		return nil, fmt.Errorf("compile %s: %v\n%s", name, err, frontend.RenderDiagnostics(src, diags))
	}
	werror := true
	return c23.Build(ctx, mod, c23.BuildOptions{OutputPath: outPath, OptLevel: opt, WarningsAsErrors: &werror, NoCache: true, SourceBytes: src})
}

// CompileKDScript compiles a KudaScript (.kd) file to a native binary.
func CompileKDScript(ctx context.Context, scriptPath, outPath string) error {
	src, err := os.ReadFile(scriptPath)
	if err != nil {
		return err
	}
	_, err = compileKD(ctx, scriptPath, src, outPath, "-O2")
	return err
}

// RunZeroGoBootstrap runs the standalone script in a fresh output directory.
// With blockGo, even an ignored attempt to execute go via PATH fails the run.
func RunZeroGoBootstrap(ctx context.Context, scriptPath, seedDir, blobPath, srcDir, outDir, ccPath, pkgPath string, extraCFlags string, blockGo bool) (*BootstrapResult, error) {
	args := []string{"--seed", seedDir, "--blob", blobPath, "--src", srcDir, "--out", outDir, "--cc", ccPath}
	if pkgPath != "" {
		args = append(args, "--pkg", pkgPath)
	}
	if extraCFlags != "" {
		args = append(args, "--cflags", extraCFlags)
	}
	runBin := scriptPath
	if strings.HasSuffix(scriptPath, ".kd") {
		sb, err := os.MkdirTemp("", "ddc-script-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(sb)
		runBin = filepath.Join(sb, "bootstrap_zero_go")
		if err := CompileKDScript(ctx, scriptPath, runBin); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, runBin, args...)
	var marker string
	if blockGo {
		bin, err := os.MkdirTemp("", "ddc-bin-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(bin)
		marker = filepath.Join(bin, "attempted")
		const shim = "#!/bin/sh\n: > \"$DDC_GO_MARKER\"\necho \"go toolchain forbidden during zero-Go bootstrap\" >&2\nexit 127\n"
		if err := os.WriteFile(filepath.Join(bin, "go"), []byte(shim), 0o700); err != nil {
			return nil, err
		}
		cmd.Env = append(os.Environ(), "DDC_GO_MARKER="+marker, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	start := time.Now()
	output, runErr := cmd.CombinedOutput()
	elapsed := time.Since(start)
	if runErr != nil {
		return nil, fmt.Errorf("bootstrap with %s: %w\n%s", ccPath, runErr, output)
	}

	// Query the driver only after the script has accepted the seed.
	query := exec.CommandContext(ctx, ccPath, "--version")
	query.Env = cmd.Env
	version, err := query.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s --version: %w\n%s", ccPath, err, version)
	}
	if blockGo {
		if _, err := os.Stat(marker); err == nil {
			return nil, fmt.Errorf("go toolchain forbidden during zero-Go bootstrap: %s", output)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(version)), "\n")
	if first == "" {
		return nil, fmt.Errorf("%s --version returned no version", ccPath)
	}
	result := &BootstrapResult{
		Compiler: ccPath, CompilerVersion: strings.TrimSpace(first), OutDir: outDir,
		KudacS3Path: filepath.Join(outDir, "kudac_s3"), Elapsed: elapsed,
	}
	for i, size := range []*int64{&result.S1Bytes, &result.S2Bytes, &result.S3Bytes} {
		path := filepath.Join(outDir, fmt.Sprintf("kudac_s%d", i+1))
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("invalid bootstrap executable %s", path)
		}
		*size = info.Size()
	}
	result.Stage3SHA256, err = ParseSHA256File(filepath.Join(outDir, "stage3_sha256.txt"))
	if err != nil {
		return nil, err
	}
	names := unitNames()
	if pkgPath != "" {
		names = append(names, pkgName)
		result.PkgCPath = filepath.Join(outDir, pkgName)
		result.PkgCSHA256 = result.Stage3SHA256[pkgName]
	}
	for _, name := range names {
		path := filepath.Join(outDir, "stage3", name)
		if name == pkgName {
			path = result.PkgCPath
		}
		got, err := fileHash(path)
		if err != nil {
			return nil, err
		}
		if want := result.Stage3SHA256[name]; got != want {
			return nil, fmt.Errorf("%s: manifest SHA-256=%q actual=%s", path, want, got)
		}
	}
	if len(result.Stage3SHA256) != len(names) {
		return nil, fmt.Errorf("%s: unexpected stage 3 manifest entries", ccPath)
	}
	return result, nil
}

// CompareDDC compares complete stage 3 manifests, including the optional
// package if supplied. A missing file cannot count as a match.
func CompareDDC(results ...*BootstrapResult) (*DDCReport, error) {
	if len(results) < 2 {
		return nil, fmt.Errorf("DDC requires at least two results")
	}
	report := &DDCReport{}
	names := unitNames()
	for i, r := range results {
		if r == nil {
			return nil, fmt.Errorf("nil bootstrap result at index %d", i)
		}
		report.Compilers = append(report.Compilers, r.Compiler)
		pkg, hasPkg := r.Stage3SHA256[pkgName]
		if i == 0 && hasPkg {
			names = append(names, pkgName)
			report.PkgSHA256 = pkg
		}
		if i != 0 && hasPkg != (report.PkgSHA256 != "") {
			return nil, fmt.Errorf("DDC mismatch: %s present for only one of %s and %s", pkgName, results[0].Compiler, r.Compiler)
		}
		if r.PkgCSHA256 != "" && r.PkgCSHA256 != pkg {
			return nil, fmt.Errorf("%s: %s digest %s disagrees with manifest %s", r.Compiler, pkgName, r.PkgCSHA256, pkg)
		}
		for _, name := range names {
			got, ok := r.Stage3SHA256[name]
			if !ok || !validDigest(got) {
				return nil, fmt.Errorf("%s: missing or invalid SHA-256 for %s: %q", r.Compiler, name, got)
			}
			if want := results[0].Stage3SHA256[name]; got != want {
				return nil, fmt.Errorf("DDC mismatch for %s: %s=%s %s=%s", name, results[0].Compiler, want, r.Compiler, got)
			}
		}
		if len(r.Stage3SHA256) != len(names) {
			return nil, fmt.Errorf("%s: unexpected stage 3 files (expected %v)", r.Compiler, names)
		}
	}
	report.MatchedFiles = len(coreFiles) + 1
	report.AllMatched = true
	return report, nil
}
