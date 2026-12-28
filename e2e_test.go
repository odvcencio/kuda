package kuda_test

import (
	"bufio"
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/odvcencio/kuda/frontend"
)

var (
	buildLCOnce sync.Once
	builtLCDir  string
	builtLCPath string
	buildLCErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if builtLCDir != "" {
		_ = os.RemoveAll(builtLCDir)
	}
	os.Exit(code)
}

func buildLCBinary(t *testing.T) string {
	t.Helper()
	buildLCOnce.Do(func() {
		tmpDir, err := os.MkdirTemp("", "kuda-e2e-lc-*")
		if err != nil {
			buildLCErr = err
			return
		}
		builtLCDir = tmpDir
		bin := filepath.Join(tmpDir, "kuda")
		cmd := exec.Command("go", "build", "-o", bin, "./cmd/kuda")
		cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildLCErr = fmt.Errorf("go build ./cmd/kuda failed: %w\n%s", err, string(out))
			return
		}
		builtLCPath = bin
	})
	if buildLCErr != nil {
		t.Fatalf("%v", buildLCErr)
	}
	return builtLCPath
}

func runLC(t *testing.T, args ...string) (stdout, stderr string, elapsed time.Duration) {
	t.Helper()
	bin := buildLCBinary(t)
	cmd := exec.Command(bin, args...)
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	t0 := time.Now()
	err := cmd.Run()
	elapsed = time.Since(t0)
	if err != nil {
		t.Fatalf("kuda %s failed (%v):\nstdout:\n%s\nstderr:\n%s",
			strings.Join(args, " "), err, outBuf.String(), errBuf.String())
	}
	return outBuf.String(), errBuf.String(), elapsed
}

func findNodeBin(t *testing.T) string {
	t.Helper()
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	t.Skip("node binary not available")
	return ""
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func requireFTLC(t *testing.T) {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("FTLC")); env != "" {
		if env == "none" || env == "off" {
			t.Skip("FTLC disabled")
		}
		if _, err := os.Stat(env); err == nil {
			return
		}
	}
	if _, err := exec.LookPath("ftlc"); err == nil {
		return
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if _, err := os.Stat(cand); err == nil {
			return
		}
	}
	t.Skip("ftlc binary not available on host")
}

func TestE2E_HelloCellBuildRunAndTier1CellSandbox(t *testing.T) {
	requireFTLC(t)

	tmp := t.TempDir()
	binOut := filepath.Join(tmp, "hello_cell")
	recOut := filepath.Join(tmp, "hello_cell.kdreceipt.json")

	// 1. kuda build --target=bin --diff-opt
	buildStdout, _, buildDur := runLC(t, "build", "--target=bin", "--diff-opt", "-o", binOut, "--receipt", recOut, "examples/hello_cell.kd")
	if !strings.Contains(buildStdout, "allocates:null") || !strings.Contains(buildStdout, "diff_opt=true") {
		t.Fatalf("unexpected build output: %s", buildStdout)
	}
	st, err := os.Stat(binOut)
	if err != nil {
		t.Fatalf("stat built binary: %v", err)
	}
	if st.Size() <= 0 || st.Size() >= 20*1024 {
		t.Fatalf("expected < 20 KB static ELF, got %d bytes", st.Size())
	}
	recRaw, err := os.ReadFile(recOut)
	if err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if !strings.Contains(string(recRaw), `"allocates": null`) {
		t.Fatalf("expected allocates: null in receipt:\n%s", string(recRaw))
	}

	// 2. kuda run
	runStdout, _, _ := runLC(t, "run", "examples/hello_cell.kd")
	if !strings.Contains(runStdout, "HELLO_KUDA_TIER1_CELL\n") || !strings.Contains(runStdout, "15069632\n") {
		t.Fatalf("unexpected kuda run output: %q", runStdout)
	}

	// 3. kuda cell-run (hardened Tier-1 Linux cells sandbox)
	if runtime.GOOS != "linux" {
		t.Logf("skipping Tier-1 linux-ns cell-run on %s (native build=%d B in %s)", runtime.GOOS, st.Size(), buildDur)
		return
	}
	cellRec := filepath.Join(tmp, "cell_run.kdreceipt.json")
	cellStdout, cellStderr, cellDur := runLC(t, "cell-run", "--diff-opt", "--cap9p", "--cap9p-clock-ns=123456789", "--receipt", cellRec, "examples/hello_cell.kd")
	if !strings.Contains(cellStdout, "HELLO_KUDA_TIER1_CELL\n") || !strings.Contains(cellStdout, "15069632\n") {
		t.Fatalf("unexpected cell-run stdout: %q", cellStdout)
	}
	for _, want := range []string{
		"tier=1",
		"overlayfs=true",
		"net_isolated=true",
		"seccomp:   enabled=true",
		"cap9p:     active=true",
		"clock=123456789",
		"allocates: null (100% zero-alloc)",
	} {
		if !strings.Contains(cellStderr, want) {
			t.Fatalf("cell-run telemetry missing %q:\n%s", want, cellStderr)
		}
	}
	t.Logf("kuda cell-run hello_cell.kd: elf=%d B build=%s total_cell_run=%s\n%s", st.Size(), buildDur.Round(time.Millisecond), cellDur.Round(time.Millisecond), cellStderr)
}

func TestE2E_GoPkgKernelBuildParityAndRace(t *testing.T) {
	requireFTLC(t)

	tmp := t.TempDir()
	pkgDir := filepath.Join(tmp, "gopkgkernel")

	stdout, _, buildDur := runLC(t, "build", "--target=gopkg", "--emit-parity-test", "--module", "example.com/gopkgkernel", "-o", pkgDir, "examples/gopkg_kernel.kd")
	if !strings.Contains(stdout, "asm_kernels=4") {
		t.Fatalf("expected 4 ftlc -O3 asm kernels, got: %s", stdout)
	}

	// Write a 16K f32 dot-product + GSXM + CELLBIN functional test into the generated package.
	const extraTest = `package gopkgkernel

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestE2E16KDotProductAndWireHeaders(t *testing.T) {
	const N = 16384
	a := make([]float32, N)
	b := make([]float32, N)
	var want float64
	for i := 0; i < N; i++ {
		a[i] = float32((i%17)-8) * 0.25
		b[i] = float32((i%13)-6) * 0.5
		want += float64(a[i]) * float64(b[i])
	}
	got := DotProductF32(a, b)
	if math.Abs(float64(got)-want) > 1e-2 {
		t.Fatalf("16K DotProductF32 mismatch: got=%v want=%v", got, want)
	}

	var gsxm [24]byte
	binary.LittleEndian.PutUint32(gsxm[0:4], 0x4d585347)
	binary.LittleEndian.PutUint16(gsxm[4:6], 1)
	binary.LittleEndian.PutUint16(gsxm[6:8], 3)
	binary.LittleEndian.PutUint32(gsxm[12:16], 128)
	if rc := VerifyGSXMHeader(gsxm[:]); rc != 0 {
		t.Fatalf("VerifyGSXMHeader valid failed: %d", rc)
	}

	var cb [152]byte
	copy(cb[0:8], "CELLBIN\x01")
	binary.LittleEndian.PutUint32(cb[8:12], 1)
	binary.LittleEndian.PutUint64(cb[16:24], 4096)
	if rc := VerifyCellbinHeader(cb[:]); rc != 0 {
		t.Fatalf("VerifyCellbinHeader valid failed: %d", rc)
	}
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "e2e_16k_test.go"), []byte(extraTest), 0o644); err != nil {
		t.Fatalf("write e2e_16k_test.go: %v", err)
	}

	runGo := func(extraEnv []string, args ...string) string {
		cmd := exec.Command("go", args...)
		cmd.Dir = pkgDir
		cmd.Env = append(append(append([]string{}, os.Environ()...), "GOWORK=off"), extraEnv...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v (%v) failed: %v\n%s", args, extraEnv, err, string(out))
		}
		return string(out)
	}

	// 1. CGO_ENABLED=0 Plan 9 .s AVX2 tests + 1,000-trial parity test + 16K dot product test
	runGo([]string{"CGO_ENABLED=0"}, "vet", "./...")
	runGo([]string{"CGO_ENABLED=0"}, "test", "-v", "-count=1", "./...")
	// 2. -race ThreadSanitizer twin proof
	runGo([]string{"CGO_ENABLED=1"}, "test", "-race", "-v", "-count=1", "./...")
	// 3. Universal zero-CGo cross-builds
	runGo([]string{"CGO_ENABLED=0", "GOOS=wasip1", "GOARCH=wasm"}, "build", "./...")
	runGo([]string{"CGO_ENABLED=0", "GOOS=darwin", "GOARCH=arm64"}, "build", "./...")
	t.Logf("kuda build --target=gopkg (%s): %s", buildDur.Round(time.Millisecond), strings.TrimSpace(stdout))
}

func TestE2E_GoSXIslandWasm32AndJSInNode(t *testing.T) {
	nodeBin := findNodeBin(t)
	tmp := t.TempDir()

	wasmOut := filepath.Join(tmp, "gosx_island.wasm")
	jsOut := filepath.Join(tmp, "gosx_island.mjs")
	navOut := filepath.Join(tmp, "nav_loader.min.js")

	wOut, _, _ := runLC(t, "build", "--target=wasm32", "-o", wasmOut, "examples/gosx_island.kd")
	jOut, _, _ := runLC(t, "build", "--target=js", "-o", jsOut, "examples/gosx_island.kd")
	nOut, _, _ := runLC(t, "build", "--target=js", "--nav-loader", "-o", navOut)

	wStat, err := os.Stat(wasmOut)
	if err != nil {
		t.Fatalf("stat wasm: %v", err)
	}
	nStat, err := os.Stat(navOut)
	if err != nil {
		t.Fatalf("stat nav_loader: %v", err)
	}
	if nStat.Size() >= 2662 {
		t.Fatalf("nav_loader.min.js exceeded 2.6 KiB budget: %d bytes", nStat.Size())
	}

	const runner = `
import fs from "node:fs";
import assert from "node:assert/strict";
import { instantiateWasm, format_nav_route, counter_badge } from "./gosx_island.mjs";

const wasmBytes = fs.readFileSync(new URL("./gosx_island.wasm", import.meta.url));
assert.equal(WebAssembly.validate(wasmBytes), true);

const app = await instantiateWasm(wasmBytes, {});
const ex = app.raw;
const sp0 = ex.__kd_arena_sp.value;

const hs = ex.counter_handshake(1);
assert.equal(Number(BigInt.asUintN(32, hs)), 0);
assert.equal(Number(BigInt.asUintN(32, hs >> 32n)), 29);

const r1 = ex.counter_step(2, 5);
assert.equal(Number(BigInt.asUintN(32, r1)), 0);
assert.equal(Number(BigInt.asIntN(32, r1 >> 32n)), 5);

const r2 = ex.counter_step(3, 7);
assert.equal(Number(BigInt.asUintN(32, r2)), 0);
assert.equal(Number(BigInt.asIntN(32, r2 >> 32n)), 12);

assert.equal(ex.simd_gain_step(3.0), 7);
assert.equal(ex.__kd_arena_sp.value, sp0);
assert.equal(app.bridge.stats().activeHandles, 0);
assert.equal(format_nav_route("/islands", "counter"), "/islands/counter");
assert.equal(counter_badge(12), 12);
assert.equal(counter_badge(-4), 0);
console.log("GOSX_ISLAND_E2E_PASS");
`
	runFile := filepath.Join(tmp, "run_gosx.mjs")
	if err := os.WriteFile(runFile, []byte(runner), 0o644); err != nil {
		t.Fatalf("write runner: %v", err)
	}
	out, err := exec.Command(nodeBin, runFile).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "GOSX_ISLAND_E2E_PASS") {
		t.Fatalf("node execution failed: %v\n%s", err, string(out))
	}
	t.Logf("wasm32 (%d B): %s\njs bridge: %s\nnav loader (%d B): %s",
		wStat.Size(), strings.TrimSpace(wOut), strings.TrimSpace(jOut), nStat.Size(), strings.TrimSpace(nOut))
}

func TestE2E_VerifyCheckTestAcidLSPFmtExplain(t *testing.T) {
	// 1. kuda check examples
	chkOut, _, _ := runLC(t, "check", "examples")
	if !strings.Contains(chkOut, "diags=0") {
		t.Fatalf("expected 0 diagnostics from kuda check examples, got:\n%s", chkOut)
	}

	// 2. kuda test examples
	tstOut, _, _ := runLC(t, "test", "examples")
	if !strings.Contains(tstOut, "executed_failed=0") || !strings.Contains(tstOut, "executed_passed=3") {
		t.Fatalf("unexpected kuda test examples output:\n%s", tstOut)
	}

	// 3. kuda verify examples/verify_wal.kd (+ TLA+ and Lean 4 formal proof-obligation exports)
	verifyTmp := t.TempDir()
	tlaDir := filepath.Join(verifyTmp, "tla")
	leanDir := filepath.Join(verifyTmp, "lean")
	verOut, _, _ := runLC(t, "verify", "--include-tests", "--emit-tla", tlaDir, "--emit-lean", leanDir, "examples/verify_wal.kd")
	if !strings.Contains(verOut, "3 passed, 0 failed") || !strings.Contains(verOut, "tla+:") || !strings.Contains(verOut, "lean4:") {
		t.Fatalf("unexpected kuda verify output:\n%s", verOut)
	}
	tlaMatches, _ := filepath.Glob(filepath.Join(tlaDir, "*.tla"))
	cfgMatches, _ := filepath.Glob(filepath.Join(tlaDir, "*.cfg"))
	leanMatches, _ := filepath.Glob(filepath.Join(leanDir, "*.lean"))
	if len(tlaMatches) == 0 || len(cfgMatches) == 0 || len(leanMatches) == 0 {
		t.Fatalf("expected emitted .tla/.cfg/.lean artifacts, got tla=%v cfg=%v lean=%v", tlaMatches, cfgMatches, leanMatches)
	}
	leanRaw, err := os.ReadFile(leanMatches[0])
	if err != nil || !strings.Contains(string(leanRaw), "theorem ") {
		t.Fatalf("invalid emitted Lean 4 module (%v):\n%s", err, string(leanRaw))
	}

	// 4. kuda acid examples/hello_cell.kd:44 (--json)
	acidJSON, _, _ := runLC(t, "acid", "--json", "examples/hello_cell.kd:44")
	var info struct {
		Symbol     string `json:"symbol"`
		SigDigest  string `json:"sigDigest"`
		BodyDigest string `json:"bodyDigest"`
	}
	if err := json.Unmarshal([]byte(acidJSON), &info); err != nil {
		t.Fatalf("unmarshal acid JSON: %v\n%s", err, acidJSON)
	}
	if !strings.HasSuffix(info.Symbol, "verify_physical_budget") || info.SigDigest == "" || info.BodyDigest == "" {
		t.Fatalf("unexpected acid info: %+v", info)
	}

	// 5. kuda fmt idempotence across all examples
	examples, err := filepath.Glob("examples/*.kd")
	if err != nil || len(examples) < 4 {
		t.Fatalf("expected >= 4 examples/*.kd, got %v (err=%v)", examples, err)
	}
	tmp := t.TempDir()
	for _, ex := range examples {
		f1, _, _ := runLC(t, "fmt", ex)
		p1 := filepath.Join(tmp, filepath.Base(ex))
		if err := os.WriteFile(p1, []byte(f1), 0o644); err != nil {
			t.Fatal(err)
		}
		f2, _, _ := runLC(t, "fmt", p1)
		if f1 != f2 {
			t.Fatalf("kuda fmt not idempotent for %s", ex)
		}
	}

	// 6. kuda explain examples/hello_cell.kd
	expOut, _, _ := runLC(t, "explain", "examples/hello_cell.kd")
	for _, want := range []string{"GsxmHeader (@repr=wire size=24B", "CellbinHeader (@repr=wire size=152B", "GsxmHeader_eq"} {
		if !strings.Contains(expOut, want) {
			t.Fatalf("kuda explain missing %q:\n%s", want, expOut)
		}
	}

	// 7. kuda lsp initialize + acid/inspect over JSON-RPC stdio
	bin := buildLCBinary(t)
	initMsg := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"rootUri":"file:///workspace"}}`
	acidMsg := `{"jsonrpc":"2.0","id":2,"method":"acid/inspect","params":{"target":"hello_cell.kd:44"}}`
	shutMsg := `{"jsonrpc":"2.0","id":3,"method":"shutdown","params":{}}`
	rpcFrame := func(body string) string {
		return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	cmd := exec.Command(bin, "lsp", "--root", "examples")
	cmd.Stdin = strings.NewReader(rpcFrame(initMsg) + rpcFrame(acidMsg) + rpcFrame(shutMsg))
	lspOut, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("kuda lsp failed: %v\n%s", err, string(lspOut))
	}
	if !strings.Contains(string(lspOut), `"textDocumentSync":{"change":2,"openClose":true`) || !strings.Contains(string(lspOut), `hello_cell.verify_physical_budget`) {
		t.Fatalf("unexpected kuda lsp JSON-RPC response:\n%s", string(lspOut))
	}
}

func TestE2E_EmitC23ParserParity(t *testing.T) {
	requireFTLC(t)

	outDir := filepath.Join(t.TempDir(), "c23parser")
	stdout, _, dur := runLC(t, "emit-c23-parser", "-o", outDir)
	for _, want := range []string{
		"allocs=0 syscalls=0",
		"100/100 exact CST S-expr match",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("kuda emit-c23-parser missing %q:\n%s", want, stdout)
		}
	}
	t.Logf("kuda emit-c23-parser (%s):\n%s", dur.Round(time.Millisecond), stdout)
}

func TestE2E_Phase5DoctorNewWorkspaceDoc(t *testing.T) {
	requireFTLC(t)

	// 1. kuda doctor --json
	docJSON, _, _ := runLC(t, "doctor", "--json")
	var drep struct {
		KudaVersion string `json:"kuda_version"`
		Checks      []struct {
			Name string `json:"name"`
			OK   bool   `json:"ok"`
		} `json:"checks"`
	}
	if err := json.Unmarshal([]byte(docJSON), &drep); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v\n%s", err, docJSON)
	}
	if len(drep.Checks) < 8 {
		t.Fatalf("expected >= 8 doctor checks, got %+v", drep.Checks)
	}
	checkOK := map[string]bool{}
	for _, c := range drep.Checks {
		checkOK[c.Name] = c.OK
	}
	for _, req := range []string{"go", "ftlc", "stdlib"} {
		if !checkOK[req] {
			t.Fatalf("doctor check %q must be OK, got:\n%s", req, docJSON)
		}
	}

	// Check every template and run each one with a binary entry point.
	wantOutput := map[string]string{"cli": "42", "cell": "CELL_OK", "sci": "18.000000", "scene3d": "7"}
	tmp := t.TempDir()
	for _, tmpl := range []string{"cli", "cell", "web", "sci", "scene3d"} {
		projDir := filepath.Join(tmp, "proj_"+tmpl)
		runLC(t, "new", projDir, "--template="+tmpl)
		chkOut, _, _ := runLC(t, "check", projDir)
		if !strings.Contains(chkOut, "diags=0") {
			t.Fatalf("template %s check failed:\n%s", tmpl, chkOut)
		}
		if want, ok := wantOutput[tmpl]; ok {
			out, _, _ := runLC(t, "run", projDir)
			if strings.TrimSpace(out) != want {
				t.Fatalf("scaffolded %s stdout = %q, want %q", tmpl, out, want)
			}
		}
	}
	cliProj := filepath.Join(tmp, "proj_cli")
	cliBin := filepath.Join(tmp, "proj_cli_bin")
	buildOut, _, _ := runLC(t, "build", "--target=bin", "-o", cliBin, cliProj)
	if !strings.Contains(buildOut, "allocates:null") {
		t.Fatalf("expected zero-alloc build for scaffolded cli project:\n%s", buildOut)
	}

	// 3. examples/workspace_demo copied into temp dir (keeps repo free of .kuda/)
	wdDir := filepath.Join(tmp, "workspace_demo")
	if err := os.MkdirAll(wdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"kuda.toml", "math.kd", "main.kd"} {
		b, err := os.ReadFile(filepath.Join("examples/workspace_demo", rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wdDir, rel), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c1, _, _ := runLC(t, "check", wdDir)
	c2, _, _ := runLC(t, "check", wdDir)
	if !strings.Contains(c1, "cache_hit=false") || !strings.Contains(c2, "cache_hit=true") {
		t.Fatalf("expected cold then warm cache hit:\n1: %s\n2: %s", c1, c2)
	}
	wdOut, _, _ := runLC(t, "run", wdDir)
	if !strings.Contains(wdOut, "WORKSPACE_DEMO_OK\n") || !strings.Contains(wdOut, `{"id":7,"value":42,"seq":1}`) {
		t.Fatalf("unexpected workspace_demo output: %q", wdOut)
	}

	// 4. kuda doc (md & json)
	docMD, _, _ := runLC(t, "doc", "examples/workspace_demo/math.kd")
	for _, want := range []string{"Holder<T>", "Reading", "PickMax<T>", "@derive(Eq, Debug, Wire, Json)"} {
		if !strings.Contains(docMD, want) {
			t.Fatalf("kuda doc md missing %q:\n%s", want, docMD)
		}
	}
	docJSONOut, _, _ := runLC(t, "doc", "--format=json", "examples/workspace_demo/math.kd")
	if !strings.Contains(docJSONOut, `"package": "workspace_demo"`) {
		t.Fatalf("unexpected kuda doc json:\n%s", docJSONOut)
	}
}

// The hosted main functions print to stdout. Neither library target
// implements that builtin, so exercise the generated artifacts as well.
func TestScaffoldLibraryTargets(t *testing.T) {
	tmp := t.TempDir()
	scene := filepath.Join(tmp, "scene")
	runLC(t, "new", scene, "--template=scene3d")
	runLC(t, "build", "--target=wasm32", "-o", filepath.Join(tmp, "scene.wasm"), scene)

	sci := filepath.Join(tmp, "sci")
	runLC(t, "new", sci, "--template=sci")
	pkgDir := filepath.Join(tmp, "generated")
	runLC(t, "build", "--target=gopkg", "--module=example.org/sci", "-o", pkgDir, sci)
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = pkgDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build scaffolded sci package: %v\n%s", err, out)
	}
}

func TestE2E_Phase5ArbBootstrapAndAlefConcurrency(t *testing.T) {
	requireFTLC(t)
	tmp := t.TempDir()

	// 2. Alef structured concurrency (par + chan<i64> + alt) via kuda run
	const alefSrc = `
pkg alef_e2e

func main() -> i32 uses /io/stdout:wo {
    let ch: chan<i64> = chan<i64>(8);
    var sum: i64 = 0;

    par {
        {
            for i in 1..=100 {
                ch <- (i as i64);
            }
        }
        {
            for j in 0..100 {
                let v: i64 = <-ch;
                sum = sum + v;
            }
        }
    }

    println(sum);
    if sum == 5050 {
        return 0;
    }
    return 1;
}
`
	alefPath := filepath.Join(tmp, "alef_e2e.kd")
	if err := os.WriteFile(alefPath, []byte(alefSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	alefOut, _, _ := runLC(t, "run", alefPath)
	if strings.TrimSpace(alefOut) != "5050" {
		t.Fatalf("unexpected Alef concurrency stdout: %q", alefOut)
	}

	// 3. kuda bootstrap --json (Stage-1 -> Stage-2 -> Stage-3 cryptographic fixed point)
	bootJSON, _, bootDur := runLC(t, "bootstrap", "--json")
	var brep struct {
		FixedPointC   bool   `json:"fixed_point_c"`
		FixedPointBin bool   `json:"fixed_point_bin"`
		NovelOK       bool   `json:"novel_program_ok"`
		NegDiagsOK    bool   `json:"negative_diagnostics_ok"`
		Stage2CSHA    string `json:"stage2_c_sha256"`
		Stage3CSHA    string `json:"stage3_c_sha256"`
		Stage2BinSHA  string `json:"stage2_bin_sha256"`
		Stage3BinSHA  string `json:"stage3_bin_sha256"`
	}
	if err := json.Unmarshal([]byte(bootJSON), &brep); err != nil {
		t.Fatalf("unmarshal bootstrap JSON: %v\n%s", err, bootJSON)
	}
	if !brep.FixedPointC || !brep.FixedPointBin || !brep.NovelOK || !brep.NegDiagsOK {
		t.Fatalf("bootstrap proof incomplete: %+v", brep)
	}
	if brep.Stage2CSHA != brep.Stage3CSHA || brep.Stage2BinSHA != brep.Stage3BinSHA {
		t.Fatalf("stage2 != stage3 hash mismatch: %+v", brep)
	}
	t.Logf("kuda bootstrap (%s): stage2==stage3 c=%s bin=%s",
		bootDur.Round(time.Millisecond), brep.Stage2CSHA[:16], brep.Stage2BinSHA[:16])
}

func TestE2E_ExplainErrorCatalog(t *testing.T) {
	out, _, _ := runLC(t, "explain-error", "KD3001")
	if !strings.Contains(out, "KD3001") || !strings.Contains(out, "```") {
		t.Fatalf("unexpected explain-error KD3001 output:\n%s", out)
	}
	allOut, _, _ := runLC(t, "explain-error", "--all")
	lines := strings.Split(strings.TrimSpace(allOut), "\n")
	if len(lines) < 37 {
		t.Fatalf("expected >= 37 documented KDxxxx codes, got %d:\n%s", len(lines), allOut)
	}
	jsonOut, _, _ := runLC(t, "explain-error", "--json", "KD4201")
	var doc struct {
		Code        string `json:"code"`
		GoodExample string `json:"good_example"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &doc); err != nil {
		t.Fatalf("unmarshal explain-error JSON: %v\n%s", err, jsonOut)
	}
	if doc.Code != "KD4201" || doc.GoodExample == "" {
		t.Fatalf("unexpected KD4201 JSON doc: %+v", doc)
	}

	bin := buildLCBinary(t)
	cmd := exec.Command(bin, "explain-error", "KD9999")
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected unknown code KD9999 to fail, got stdout:\n%s", string(out))
	}
}

func TestE2E_BuildAttestAndVerifyReceipt(t *testing.T) {
	requireFTLC(t)

	tmp := t.TempDir()
	binOut := filepath.Join(tmp, "hello_cell")
	buildOut, _, _ := runLC(t, "build", "--target=bin", "--attest", "-o", binOut, "examples/hello_cell.kd")
	slsaPath := binOut + ".slsa.json"
	sbomPath := binOut + ".cdx.json"
	if !strings.Contains(buildOut, "slsa=") || !strings.Contains(buildOut, "sbom=") {
		t.Fatalf("expected slsa= and sbom= in build --attest output:\n%s", buildOut)
	}

	verOut, _, _ := runLC(t, "verify-receipt", binOut, slsaPath, "--sbom", sbomPath, "--json")
	var vrep struct {
		OK         bool `json:"ok"`
		Provenance struct {
			Valid bool `json:"valid"`
		} `json:"provenance"`
		SBOMValid bool `json:"sbom_valid"`
		Audit     struct {
			Kind string `json:"kind"`
			OK   bool   `json:"ok"`
		} `json:"audit"`
	}
	if err := json.Unmarshal([]byte(verOut), &vrep); err != nil {
		t.Fatalf("unmarshal verify-receipt JSON: %v\n%s", err, verOut)
	}
	if !vrep.OK || !vrep.Provenance.Valid || !vrep.SBOMValid || !vrep.Audit.OK || vrep.Audit.Kind != "elf64" {
		t.Fatalf("verify-receipt failed: %+v\nraw:\n%s", vrep, verOut)
	}

	// 1-byte tamper must fail verify-receipt with non-zero exit code.
	raw, err := os.ReadFile(binOut)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0x01
	tampered := filepath.Join(tmp, "hello_cell_tampered")
	if err := os.WriteFile(tampered, raw, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := buildLCBinary(t)
	cmd := exec.Command(bin, "verify-receipt", tampered, slsaPath, "--sbom", sbomPath)
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected tampered binary verify-receipt to fail, got:\n%s", string(out))
	}
}

func TestE2E_MCPStdioServer(t *testing.T) {
	bin := buildLCBinary(t)
	cmd := exec.Command(bin, "mcp", "--workspace", ".")
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReader(stdout)
	send := func(req any) {
		t.Helper()
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(stdin, "%s\n", b); err != nil {
			t.Fatalf("write mcp request: %v (stderr=%s)", err, stderr.String())
		}
	}
	recv := func() map[string]any {
		t.Helper()
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read mcp response: %v (stderr=%s)", err, stderr.String())
		}
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("unmarshal mcp response %q: %v", string(line), err)
		}
		return m
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "e2e", "version": "1"}},
	})
	initResp := recv()
	resMap, _ := initResp["result"].(map[string]any)
	if resMap["protocolVersion"] != "2025-03-26" {
		t.Fatalf("unexpected MCP protocolVersion: %+v", initResp)
	}
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	send(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	toolsResp := recv()
	toolsList, _ := toolsResp["result"].(map[string]any)["tools"].([]any)
	if len(toolsList) < 12 {
		t.Fatalf("expected >= 12 MCP tools, got %d", len(toolsList))
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{
			"name":      "kuda_check",
			"arguments": map[string]any{"source": "pkg ok\nfunc Add(a: i32, b: i32) -> i32 { return a + b; }\n"},
		},
	})
	checkResp := recv()
	if checkResp["error"] != nil {
		t.Fatalf("kuda_check error: %+v", checkResp)
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{
			"name":      "kuda_explain_error",
			"arguments": map[string]any{"code": "KD3001"},
		},
	})
	errDocResp := recv()
	if errDocResp["error"] != nil || !strings.Contains(fmt.Sprint(errDocResp["result"]), "KD3001") {
		t.Fatalf("kuda_explain_error failed: %+v", errDocResp)
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{"name": "kuda_doctor", "arguments": map[string]any{}},
	})
	docResp := recv()
	if docResp["error"] != nil || !strings.Contains(fmt.Sprint(docResp["result"]), "stdlib") {
		t.Fatalf("kuda_doctor failed: %+v", docResp)
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": "resources/read",
		"params": map[string]any{"uri": "kuda://stdlib/core"},
	})
	resResp := recv()
	if resResp["error"] != nil || !strings.Contains(fmt.Sprint(resResp["result"]), "core") {
		t.Fatalf("resources/read kuda://stdlib/core failed: %+v", resResp)
	}
}

func TestE2E_LSP317StdioInitializeHoverFormat(t *testing.T) {
	tmp := t.TempDir()
	kdPath := filepath.Join(tmp, "sample.kd")
	src := "pkg demo\n\n/// Adds two integers.\nfunc Add(a: i32, b: i32) -> i32 {\nreturn a+b;\n}\n"
	if err := os.WriteFile(kdPath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	uri := "file://" + kdPath

	bin := buildLCBinary(t)
	cmd := exec.Command(bin, "lsp", "--root", tmp)
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReader(stdout)
	send := func(msg any) {
		t.Helper()
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(stdin, "Content-Length: %d\r\n\r\n%s", len(b), b); err != nil {
			t.Fatalf("write lsp frame: %v (stderr=%s)", err, stderr.String())
		}
	}
	recvID := func(wantID float64) map[string]any {
		t.Helper()
		for {
			cl := -1
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					t.Fatalf("read lsp header: %v (stderr=%s)", err, stderr.String())
				}
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					break
				}
				if strings.HasPrefix(strings.ToLower(trimmed), "content-length:") {
					n, err := strconv.Atoi(strings.TrimSpace(trimmed[len("content-length:"):]))
					if err != nil {
						t.Fatalf("bad Content-Length %q: %v", trimmed, err)
					}
					cl = n
				}
			}
			if cl <= 0 {
				t.Fatalf("missing Content-Length header")
			}
			body := make([]byte, cl)
			if _, err := io.ReadFull(reader, body); err != nil {
				t.Fatalf("read lsp body: %v", err)
			}
			var m map[string]any
			if err := json.Unmarshal(body, &m); err != nil {
				t.Fatalf("unmarshal lsp body: %v", err)
			}
			if id, ok := m["id"].(float64); ok && id == wantID {
				return m
			}
		}
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"processId": nil, "rootUri": "file://" + tmp, "capabilities": map[string]any{}},
	})
	initResp := recvID(1)
	caps, _ := initResp["result"].(map[string]any)["capabilities"].(map[string]any)
	for _, want := range []string{
		"hoverProvider", "completionProvider", "definitionProvider", "referencesProvider",
		"documentSymbolProvider", "workspaceSymbolProvider", "renameProvider",
		"documentFormattingProvider", "codeActionProvider", "signatureHelpProvider",
		"inlayHintProvider", "semanticTokensProvider",
	} {
		if caps[want] == nil || caps[want] == false {
			t.Fatalf("LSP initialize missing capability %q: %+v", want, caps)
		}
	}
	send(map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}})
	send(map[string]any{
		"jsonrpc": "2.0", "method": "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "languageId": "kuda", "version": 1, "text": src},
		},
	})

	send(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "textDocument/hover",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     map[string]any{"line": 3, "character": 6},
		},
	})
	hoverResp := recvID(2)
	if hoverResp["result"] == nil || !strings.Contains(fmt.Sprint(hoverResp["result"]), "Add") {
		t.Fatalf("unexpected LSP hover response: %+v", hoverResp)
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "textDocument/formatting",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"options":      map[string]any{"tabSize": 4, "insertSpaces": true},
		},
	})
	fmtResp := recvID(3)
	if fmtResp["error"] != nil {
		t.Fatalf("unexpected LSP formatting error: %+v", fmtResp)
	}
	edits, _ := fmtResp["result"].([]any)
	if len(edits) == 0 {
		t.Fatalf("expected formatting edit for unindented sample.kd, got %+v", fmtResp)
	}

	send(map[string]any{"jsonrpc": "2.0", "id": 4, "method": "shutdown", "params": nil})
	_ = recvID(4)
	send(map[string]any{"jsonrpc": "2.0", "method": "exit"})
}

func TestE2E_Phase7PrimitivesShowcaseAndKDM(t *testing.T) {
	requireFTLC(t)

	// 1. Live zero-alloc execution of all Phase 7 language primitives + contract/attenuation verify
	runOut, _, runDur := runLC(t, "run", "examples/primitives_showcase.kd")
	if strings.TrimSpace(runOut) != "PRIMITIVES_SHOWCASE_OK" {
		t.Fatalf("unexpected primitives_showcase output: %q", runOut)
	}
	showVerOut, _, _ := runLC(t, "verify", "examples/primitives_showcase.kd")
	if !strings.Contains(showVerOut, "counterexamples=0") || !strings.Contains(showVerOut, "attenuation_ok=true") {
		t.Fatalf("unexpected verify examples/primitives_showcase.kd output:\n%s", showVerOut)
	}
	t.Logf("primitives_showcase.kd ran OK (%s)", runDur.Round(time.Millisecond))

	// 2. .kdm Kuda Markup: check, fmt --check, and web-build (0 client JS, sub-2 KiB WASM, CSP + SRI)
	chkOut, _, _ := runLC(t, "check", "examples/app.kdm")
	if !strings.Contains(chkOut, "diags=0") || !strings.Contains(chkOut, "components=3") {
		t.Fatalf("unexpected kuda check examples/app.kdm output:\n%s", chkOut)
	}
	_, _, _ = runLC(t, "fmt", "--check", "examples/app.kdm")

	tmp := t.TempDir()
	kdmOut := filepath.Join(tmp, "kdm_web")
	wbOut, _, _ := runLC(t, "web-build", "examples/app.kdm", "-o", kdmOut)
	for _, want := range []string{"entry=App", "client_js=0 B", "islands=1"} {
		if !strings.Contains(wbOut, want) {
			t.Fatalf("unexpected kuda web-build examples/app.kdm output (missing %q):\n%s", want, wbOut)
		}
	}
	for _, fname := range []string{"index.html", "scoped.css", "Counter.wasm", "app.kdreceipt.json"} {
		if _, err := os.Stat(filepath.Join(kdmOut, fname)); err != nil {
			t.Fatalf("missing kdm web-build artifact %s: %v", fname, err)
		}
	}
	wasmStat, err := os.Stat(filepath.Join(kdmOut, "Counter.wasm"))
	if err != nil || wasmStat.Size() == 0 || wasmStat.Size() >= 2048 {
		t.Fatalf("unexpected Counter.wasm size: %v err=%v", wasmStat, err)
	}
	recRaw, err := os.ReadFile(filepath.Join(kdmOut, "app.kdreceipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(recRaw), "sha384-") || !strings.Contains(string(recRaw), "style-src 'nonce-") {
		t.Fatalf("kdm receipt missing SRI/Nonce CSP:\n%s", string(recRaw))
	}

	// 3. Static contracts + rfork capability attenuation in `kuda verify`
	cleanPath := filepath.Join(tmp, "contracts_clean.kd")
	const cleanSrc = `pkg contracts_clean

@requires(lo <= hi)
@ensures("result >= lo && result <= hi")
func ClampI64(x: i64, lo: i64, hi: i64) -> i64 {
    if x < lo {
        return lo;
    }
    if x > hi {
        return hi;
    }
    return x;
}

func ScopedRead() -> i32 uses /etc/cfg:ctl {
    rfork(1) {
        mount("memfs:/v1", "/etc/cfg", 0);
        let f: Fid = p9.open("/etc/cfg/app", 0);
        p9.clunk(f);
    }
    return 0;
}
`
	if err := os.WriteFile(cleanPath, []byte(cleanSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	verOut, _, _ := runLC(t, "verify", cleanPath)
	if !strings.Contains(verOut, "attenuation_ok=true") || !strings.Contains(verOut, "counterexamples=0") {
		t.Fatalf("unexpected clean verify output:\n%s", verOut)
	}

	escPath := filepath.Join(tmp, "rfork_esc.kd")
	const escSrc = `pkg rfork_esc

func BadMount() -> i32 uses /etc/cfg:ro {
    rfork(1) {
        mount("memfs:/v1", "/etc/cfg", 0);
    }
    return 0;
}
`
	if err := os.WriteFile(escPath, []byte(escSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := buildLCBinary(t)
	cmd := exec.Command(bin, "verify", escPath)
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "attenuation_ok=false") {
		t.Fatalf("expected rfork escalation verify to fail with attenuation_ok=false, err=%v out:\n%s", err, string(out))
	}
}

func TestE2E_Phase8VerifiableKDMCheckout(t *testing.T) {
	// 1. check & fmt --check on examples/verified_checkout.kdm
	chkOut, _, _ := runLC(t, "check", "examples/verified_checkout.kdm")
	if !strings.Contains(chkOut, "diags=0") || !strings.Contains(chkOut, "components=1") {
		t.Fatalf("unexpected kuda check examples/verified_checkout.kdm:\n%s", chkOut)
	}
	_, _, _ = runLC(t, "fmt", "--check", "examples/verified_checkout.kdm")

	// 2. kuda verify examples/verified_checkout.kdm --json
	verJSON, _, _ := runLC(t, "verify", "examples/verified_checkout.kdm", "--json")
	var vrep struct {
		Verified   bool `json:"verified"`
		Components []struct {
			Component      string `json:"component"`
			Verified       bool   `json:"verified"`
			StatesExplored int    `json:"states_explored"`
			LeanCSTValid   bool   `json:"lean_cst_valid"`
		} `json:"components"`
	}
	if err := json.Unmarshal([]byte(verJSON), &vrep); err != nil {
		t.Fatalf("unmarshal verify JSON: %v\n%s", err, verJSON)
	}
	if !vrep.Verified || len(vrep.Components) != 1 || !vrep.Components[0].Verified ||
		vrep.Components[0].StatesExplored != 21 || !vrep.Components[0].LeanCSTValid {
		t.Fatalf("unexpected verified_checkout report: %+v", vrep)
	}

	// 3. kuda web-build examples/verified_checkout.kdm --verify emits WASM + proof + TLA+ + Lean 4
	tmp := t.TempDir()
	outDir := filepath.Join(tmp, "wb")
	wbOut, _, _ := runLC(t, "web-build", "examples/verified_checkout.kdm", "--verify", "-o", outDir)
	for _, want := range []string{"verified=true", "client_js=0 B", "proofs=1"} {
		if !strings.Contains(wbOut, want) {
			t.Fatalf("web-build --verify missing %q:\n%s", want, wbOut)
		}
	}
	for _, fn := range []string{"Checkout.wasm", "Checkout.kdmproof.json", "Checkout.tla", "Checkout.cfg", "Checkout.lean", "index.html", "scoped.css"} {
		if _, err := os.Stat(filepath.Join(outDir, fn)); err != nil {
			t.Fatalf("missing artifact %s: %v", fn, err)
		}
	}
	wasmBytes, err := os.ReadFile(filepath.Join(outDir, "Checkout.wasm"))
	if err != nil || len(wasmBytes) == 0 || len(wasmBytes) >= 2048 {
		t.Fatalf("unexpected Checkout.wasm size=%d err=%v", len(wasmBytes), err)
	}
	sum384 := sha512.Sum384(wasmBytes)
	wantSRI := "sha384-" + base64.StdEncoding.EncodeToString(sum384[:])
	proofRaw, err := os.ReadFile(filepath.Join(outDir, "Checkout.kdmproof.json"))
	if err != nil {
		t.Fatal(err)
	}
	var proof struct {
		Verified     bool   `json:"verified"`
		LeanCSTValid bool   `json:"lean_cst_valid"`
		WasmSRI      string `json:"wasm_sri"`
	}
	if err := json.Unmarshal(proofRaw, &proof); err != nil {
		t.Fatal(err)
	}
	if !proof.Verified || !proof.LeanCSTValid || proof.WasmSRI != wantSRI {
		t.Fatalf("proof receipt mismatch: got=%+v wantSRI=%s", proof, wantSRI)
	}

	// 4. Negative build-gate: dropping `items > 0` guard in submit() MUST refuse to emit any .wasm/.html
	origSrc, err := os.ReadFile("examples/verified_checkout.kdm")
	if err != nil {
		t.Fatal(err)
	}
	badSrc := strings.Replace(string(origSrc), "if (!locked && step == 0 && items > 0)", "if (!locked && step == 0)", 1)
	if badSrc == string(origSrc) {
		t.Fatal("failed to mutate submit() guard in verified_checkout.kdm")
	}
	badPath := filepath.Join(tmp, "bad_checkout.kdm")
	if err := os.WriteFile(badPath, []byte(badSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	badOutDir := filepath.Join(tmp, "bad_wb")
	bin := buildLCBinary(t)
	cmd := exec.Command(bin, "web-build", badPath, "--verify", "-o", badOutDir)
	cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
	badOut, badErr := cmd.CombinedOutput()
	if badErr == nil {
		t.Fatalf("expected web-build --verify on buggy Checkout to fail, got stdout:\n%s", string(badOut))
	}
	for _, want := range []string{"KD6008", "remove_item", "submit", "on_ok"} {
		if !strings.Contains(string(badOut), want) {
			t.Fatalf("expected buggy web-build --verify output to mention %q, got:\n%s", want, string(badOut))
		}
	}
	if entries, rerr := os.ReadDir(badOutDir); rerr == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".wasm") || strings.HasSuffix(e.Name(), ".html") {
				t.Fatalf("refused build must not emit %s", e.Name())
			}
		}
	}

	// 5. Check individual diagnostics and the full text catalog.
	for _, code := range []string{"KD2701", "KD2702", "KD2703", "KD2801", "KD3006", "KD3007", "KD3101", "KD3201", "KD3205", "KD4301", "KD4305", "KD4401", "KD5004", "KD5005", "KD5010", "KD5011", "KD6007", "KD6008", "KD6009", "KD6010", "KD7001", "KD7002", "KD7003", "KD7004", "KD8001", "KD8004"} {
		dOut, _, _ := runLC(t, "explain-error", code)
		if !strings.Contains(dOut, code) {
			t.Fatalf("explain-error %s missing code:\n%s", code, dOut)
		}
	}
	allOut, _, _ := runLC(t, "explain-error", "--all")
	codes := strings.Split(strings.TrimSpace(allOut), "\n")
	for i, line := range codes {
		codes[i], _, _ = strings.Cut(line, " ")
	}
	checkDiagnosticCodes(t, codes)
}

func checkDiagnosticCodes(t *testing.T, codes []string) {
	t.Helper()
	docs := frontend.AllDiagDocs()
	if len(codes) != len(docs) {
		t.Fatalf("explain-error --all returned %d codes, want %d", len(codes), len(docs))
	}
	if !slices.Contains(codes, "KD2041") {
		t.Fatal("explain-error --all missing KD2041")
	}
	for i, code := range codes {
		if i > 0 && code <= codes[i-1] {
			t.Fatalf("explain-error --all codes must be unique and sorted, got %q after %q", code, codes[i-1])
		}
		if code != docs[i].Code {
			t.Fatalf("explain-error --all entry %d is %q, want %q", i, code, docs[i].Code)
		}
	}
}

func TestE2E_Phase9DogfoodKdgrepAndDevServer(t *testing.T) {
	requireFTLC(t)
	tmp := t.TempDir()

	// 1. Build & run real zero-alloc grep CLI written in pure Kuda (`examples/kdgrep`)
	kdgrepBin := filepath.Join(tmp, "kdgrep")
	bOut, _, _ := runLC(t, "build", "--no-cache", "examples/kdgrep", "-o", kdgrepBin)
	if !strings.Contains(bOut, "allocates:null") {
		t.Fatalf("expected kdgrep to compile zero-alloc:\n%s", bOut)
	}
	samplePath := filepath.Join(tmp, "sample.txt")
	if err := os.WriteFile(samplePath, []byte("alpha line\nbeta needle here\ngamma line\ndelta needle two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	grepOut, err := exec.Command(kdgrepBin, "needle", samplePath).Output()
	if err != nil {
		t.Fatalf("kdgrep run failed: %v\n%s", err, string(grepOut))
	}
	wantLines := []string{
		samplePath + ":2: beta needle here",
		samplePath + ":4: delta needle two",
		"matches=2",
	}
	for _, want := range wantLines {
		if !strings.Contains(string(grepOut), want) {
			t.Fatalf("kdgrep output missing %q:\n%s", want, string(grepOut))
		}
	}
	if out, err := exec.Command(kdgrepBin, "needle", filepath.Join(tmp, "missing.txt")).CombinedOutput(); err == nil || !strings.Contains(string(out), "missing file:") {
		t.Fatalf("expected kdgrep missing file error, err=%v out=%s", err, string(out))
	}

	// 2. Upgraded `kuda new --template=web` scaffolds a formally verified `.kdm` app
	webProj := filepath.Join(tmp, "webapp")
	runLC(t, "new", webProj, "--template=web")
	chkOut, _, _ := runLC(t, "check", webProj)
	if !strings.Contains(chkOut, "diags=0") {
		t.Fatalf("web template check failed:\n%s", chkOut)
	}
	kdmEntry := filepath.Join(webProj, "app.kdm")
	verOut, _, _ := runLC(t, "verify", kdmEntry)
	if !strings.Contains(verOut, "verified=true") || !strings.Contains(verOut, "lean_cst_valid=true") {
		t.Fatalf("web template verify failed:\n%s", verOut)
	}
	webDist := filepath.Join(tmp, "webapp_dist")
	wbOut, _, _ := runLC(t, "web-build", kdmEntry, "--verify", "-o", webDist)
	if !strings.Contains(wbOut, "verified=true") || !strings.Contains(wbOut, "client_js=0 B") {
		t.Fatalf("web template web-build --verify failed:\n%s", wbOut)
	}

}

func TestE2E_Phase10To12MultiPlatformConcurrencyAndFullStackKDM(t *testing.T) {
	requireFTLC(t)
	tmp := t.TempDir()

	// 1. Multi-platform native C23 matrix with SLSA v1.0 + CycloneDX 1.5 SBOM + multi-platform verify-receipt
	base := filepath.Join(tmp, "kdgrep")
	mpOut, _, _ := runLC(t, "build", "--no-cache", "examples/kdgrep",
		"--platform=linux/amd64,linux/arm64,darwin/arm64,windows/amd64",
		"--attest", "-o", base)
	for _, want := range []string{
		"platform=linux/amd64",
		"platform=linux/arm64",
		"platform=darwin/arm64",
		"platform=windows/amd64",
		"SHA256SUMS",
	} {
		if !strings.Contains(mpOut, want) {
			t.Fatalf("multi-platform build output missing %q:\n%s", want, mpOut)
		}
	}
	sumsBytes, err := os.ReadFile(filepath.Join(tmp, "SHA256SUMS"))
	if err != nil {
		t.Fatalf("read SHA256SUMS: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(string(sumsBytes)), "\n"); len(lines) != 4 {
		t.Fatalf("expected 4 SHA256SUMS entries, got %d:\n%s", len(lines), string(sumsBytes))
	}
	for _, art := range []struct {
		name     string
		wantKind string
	}{
		{"kdgrep-darwin-arm64", "macho64"},
		{"kdgrep-windows-amd64.exe", "pe32+"},
	} {
		artPath := filepath.Join(tmp, art.name)
		vrOut, _, _ := runLC(t, "verify-receipt", artPath, artPath+".slsa.json", "--sbom", artPath+".cdx.json", "--json")
		if !strings.Contains(vrOut, `"ok": true`) || !strings.Contains(vrOut, `"kind": "`+art.wantKind+`"`) {
			t.Fatalf("verify-receipt failed for %s:\n%s", art.name, vrOut)
		}
	}

	// 2. Zero-C portable-go cross-compilation across macOS, Plan 9, and WASI/WASM
	pBase := filepath.Join(tmp, "p")
	pOut, _, _ := runLC(t, "build", "--no-cache", "examples/kdgrep",
		"--cc=portable",
		"--platform=darwin/arm64,plan9/amd64,wasip1/wasm",
		"-o", pBase)
	for _, want := range []string{"platform=darwin/arm64", "platform=plan9/amd64", "platform=wasip1/wasm", "cc=portable-go"} {
		if !strings.Contains(pOut, want) {
			t.Fatalf("portable build output missing %q:\n%s", want, pOut)
		}
	}
	for _, f := range []string{"p-darwin-arm64", "p-plan9-amd64", "p-wasip1-wasm.wasm"} {
		if st, err := os.Stat(filepath.Join(tmp, f)); err != nil || st.Size() == 0 {
			t.Fatalf("missing/empty portable output %s: err=%v", f, err)
		}
	}

	// 3. Phase 11 concurrency & host resource budget showcase (`examples/concurrent_pipeline.kd`)
	chkOut, _, _ := runLC(t, "check", "examples/concurrent_pipeline.kd")
	if !strings.Contains(chkOut, "diags=0") {
		t.Fatalf("concurrent_pipeline check failed:\n%s", chkOut)
	}
	verOut, _, _ := runLC(t, "verify", "examples/concurrent_pipeline.kd")
	if !strings.Contains(verOut, "deadlock_free=true") || !strings.Contains(verOut, "ok=true") {
		t.Fatalf("concurrent_pipeline verify failed:\n%s", verOut)
	}
	runOut, _, _ := runLC(t, "run", "examples/concurrent_pipeline.kd")
	if !strings.Contains(runOut, "PIPELINE_OK counter=1000") || !strings.Contains(runOut, "cancelled=true") {
		t.Fatalf("concurrent_pipeline run failed:\n%s", runOut)
	}

}

func TestE2E_Phase13EosTurboQuantAndFSM(t *testing.T) {
	requireFTLC(t)
	tmp := t.TempDir()

	// 1. `@fsm` + `x.turboquant` showcase (`examples/fsm_tx.kd`)
	chkOut, _, _ := runLC(t, "check", "examples/fsm_tx.kd")
	if !strings.Contains(chkOut, "diags=0") {
		t.Fatalf("fsm_tx check failed:\n%s", chkOut)
	}
	mmdDir := filepath.Join(tmp, "mmd")
	verOut, _, _ := runLC(t, "verify", "examples/fsm_tx.kd", "--mermaid-out", mmdDir)
	if !strings.Contains(verOut, "all_verified=true") || !strings.Contains(verOut, "trap_sccs=[]") {
		t.Fatalf("fsm_tx verify failed:\n%s", verOut)
	}
	mmdRaw, err := os.ReadFile(filepath.Join(mmdDir, "TxState.mmd"))
	if err != nil || !strings.Contains(string(mmdRaw), "stateDiagram-v2") {
		t.Fatalf("expected TxState.mmd stateDiagram-v2: err=%v body=%s", err, string(mmdRaw))
	}
	runOut, _, _ := runLC(t, "run", "examples/fsm_tx.kd")
	if !strings.Contains(runOut, "FSM_TQ_OK states=4 term=true") {
		t.Fatalf("fsm_tx run failed:\n%s", runOut)
	}

	// 3. Check individual diagnostics and the full JSON catalog.
	for _, code := range []string{"KD2701", "KD2702", "KD2703"} {
		dOut, _, _ := runLC(t, "explain-error", code)
		if !strings.Contains(dOut, code) {
			t.Fatalf("explain-error %s missing code:\n%s", code, dOut)
		}
	}
	allJSON, _, _ := runLC(t, "explain-error", "--all", "--json")
	var entries []struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(allJSON), &entries); err != nil {
		t.Fatalf("unmarshal explain-error --all --json: %v", err)
	}
	codes := make([]string, len(entries))
	for i, entry := range entries {
		codes[i] = entry.Code
	}
	checkDiagnosticCodes(t, codes)
}
