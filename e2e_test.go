package kuda_test

import (
	"bufio"
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

	"github.com/odvcencio/kuda/devserver"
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

func TestE2E_PortCOBOLAndFortran(t *testing.T) {
	requireFTLC(t)
	tmp := t.TempDir()

	const cobolSrc = `       IDENTIFICATION DIVISION.
       PROGRAM-ID. LEDGER01.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 LEDGER-REC.
          05 ACCT-BAL   PIC S9(7)V99 COMP-3.
          05 TXN-AMT    PIC S9(7)V99 COMP-3.
          05 NEW-BAL    PIC S9(7)V99 COMP-3.
       PROCEDURE DIVISION.
       MAIN-PARA.
           COMPUTE NEW-BAL ROUNDED = ACCT-BAL + TXN-AMT
               ON SIZE ERROR
                   MOVE 0 TO NEW-BAL
           END-COMPUTE.
           STOP RUN.
`
	cobPath := filepath.Join(tmp, "ledger01.cob")
	cobOut := filepath.Join(tmp, "cob_out")
	if err := os.WriteFile(cobPath, []byte(cobolSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cOut, _, _ := runLC(t, "port", "cobol", "--verify", "--cases=1000", "-o", cobOut, cobPath)
	if !strings.Contains(cOut, "passed=1000/1000") || !strings.Contains(cOut, "zero_alloc=true") {
		t.Fatalf("unexpected kuda port cobol output:\n%s", cOut)
	}

	const fortranSrc = `      SUBROUTINE DGEMV_KUDA(M, N, ALPHA, A, X, BETA, Y)
      IMPLICIT NONE
      INTEGER M, N, I, J
      REAL(8) ALPHA, BETA
      REAL(8), DIMENSION(M, N) :: A
      REAL(8), DIMENSION(N) :: X
      REAL(8), DIMENSION(M) :: Y
      DO I = 1, M
         Y(I) = BETA * Y(I)
         DO J = 1, N
            Y(I) = Y(I) + ALPHA * A(I, J) * X(J)
         END DO
      END DO
      RETURN
      END
`
	ftnPath := filepath.Join(tmp, "dgemv.f90")
	ftnOut := filepath.Join(tmp, "ftn_out")
	if err := os.WriteFile(ftnPath, []byte(fortranSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	fOut, _, _ := runLC(t, "port", "fortran", "--verify", "--cases=1000", "-o", ftnOut, ftnPath)
	if !strings.Contains(fOut, "passed=1000/1000") || !strings.Contains(fOut, "zero_alloc=true") {
		t.Fatalf("unexpected kuda port fortran output:\n%s", fOut)
	}
	t.Logf("COBOL port:\n%sFortran port:\n%s", cOut, fOut)
}

func TestE2EWebAndGfx3DApp(t *testing.T) {
	nodeBin := findNodeBin(t)
	tmp := t.TempDir()
	outDir := filepath.Join(tmp, "web_3d_out")

	// 1. kuda check & idempotent kuda fmt on examples/web_3d_app.kd
	chkOut, _, _ := runLC(t, "check", "examples/web_3d_app.kd")
	if !strings.Contains(chkOut, "diags=0") {
		t.Fatalf("expected 0 diagnostics from kuda check examples/web_3d_app.kd, got:\n%s", chkOut)
	}
	f1, _, _ := runLC(t, "fmt", "examples/web_3d_app.kd")
	fmtFile := filepath.Join(tmp, "web_3d_app.kd")
	if err := os.WriteFile(fmtFile, []byte(f1), 0o644); err != nil {
		t.Fatal(err)
	}
	f2, _, _ := runLC(t, "fmt", fmtFile)
	if f1 != f2 {
		t.Fatalf("kuda fmt not idempotent for examples/web_3d_app.kd")
	}

	// 2. kuda web-build examples/web_3d_app.kd -o <outDir>
	wbOut, _, wbDur := runLC(t, "web-build", "examples/web_3d_app.kd", "-o", outDir)
	for _, want := range []string{"index.html", "nav_loader.min.js", "host_cap_bridge.min.js", "app.wasm", "scene.wgsl", "scene.glsl", "scene.msl", "app.kdreceipt.json", "TOTAL(web+wasm)"} {
		if !strings.Contains(wbOut, want) {
			t.Fatalf("web-build output missing %q:\n%s", want, wbOut)
		}
	}

	mustRead := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return b
	}

	html := string(mustRead("index.html"))
	navJS := mustRead("nav_loader.min.js")
	bridgeJS := mustRead("host_cap_bridge.min.js")
	wasmBytes := mustRead("app.wasm")
	wgsl := string(mustRead("scene.wgsl"))
	glsl := string(mustRead("scene.glsl"))
	msl := string(mustRead("scene.msl"))
	rcptRaw := mustRead("app.kdreceipt.json")

	// 3. Assert byte budgets & XSS-safe SSR HTML
	if len(navJS) >= 2662 {
		t.Fatalf("nav_loader.min.js exceeded 2.6 KiB budget: %d B", len(navJS))
	}
	if len(wasmBytes) == 0 || len(wasmBytes) >= 4096 {
		t.Fatalf("unexpected app.wasm size: %d B", len(wasmBytes))
	}
	lowHTML := strings.ToLower(html)
	for _, bad := range []string{"javascript:", "onclick=", "onerror=", "onload="} {
		if strings.Contains(lowHTML, bad) {
			t.Fatalf("SSR HTML failed XSS check (contains %q):\n%s", bad, html)
		}
	}
	for _, good := range []string{"data-gosx-link", "data-gosx-island", "data-kd-canvas3d", "data-kd-abi=\"5\"", "sha256:", "--kd-bg:"} {
		if !strings.Contains(html, good) {
			t.Fatalf("SSR HTML missing %q:\n%s", good, html)
		}
	}

	// 4. Assert shader outputs + std140/std430/Metal zero-drift receipt
	if !strings.Contains(wgsl, "@vertex") || !strings.Contains(wgsl, "@fragment") {
		t.Fatalf("invalid WGSL:\n%s", wgsl)
	}
	if !strings.Contains(glsl, "#version 300 es") || !strings.Contains(glsl, "layout(std140)") {
		t.Fatalf("invalid GLSL:\n%s", glsl)
	}
	if !strings.Contains(msl, "#include <metal_stdlib>") || !strings.Contains(msl, "vertex VertexOutput") {
		t.Fatalf("invalid MSL:\n%s", msl)
	}
	if naga, err := exec.LookPath("naga"); err == nil {
		if out, err := exec.Command(naga, filepath.Join(outDir, "scene.wgsl")).CombinedOutput(); err != nil {
			t.Fatalf("naga rejected scene.wgsl: %v\n%s", err, string(out))
		}
	}

	var rcpt struct {
		Schema       string `json:"schema"`
		IslandSHA256 string `json:"island_sha256"`
		WebSizes     struct {
			NavLoaderGzip int `json:"nav_loader_gzip"`
		} `json:"web_sizes"`
		Shaders struct {
			BundleHash string `json:"bundle_hash"`
			Layouts    []struct {
				BlockName   string `json:"block_name"`
				ZeroDriftOK bool   `json:"zero_drift_ok"`
			} `json:"layouts"`
		} `json:"shaders"`
	}
	if err := json.Unmarshal(rcptRaw, &rcpt); err != nil {
		t.Fatalf("unmarshal app.kdreceipt.json: %v\n%s", err, string(rcptRaw))
	}
	if rcpt.Schema != "kuda.web_build.v1" || rcpt.IslandSHA256 == "" || rcpt.Shaders.BundleHash == "" {
		t.Fatalf("incomplete receipt: %+v", rcpt)
	}
	if rcpt.WebSizes.NavLoaderGzip >= 1331 {
		t.Fatalf("nav_loader.min.js gzip exceeded 1.3 KiB budget: %d B", rcpt.WebSizes.NavLoaderGzip)
	}
	if len(rcpt.Shaders.Layouts) < 2 {
		t.Fatalf("expected >= 2 shader uniform layout reports, got %+v", rcpt.Shaders.Layouts)
	}
	for _, lr := range rcpt.Shaders.Layouts {
		if !lr.ZeroDriftOK {
			t.Fatalf("uniform layout drift detected for %s", lr.BlockName)
		}
	}

	// 5. Execute emitted bundle LIVE in Node v26: nav loader + WASM island + DOM patch + zero-copy /gpu frame
	bridgeMJS := filepath.Join(outDir, "host_cap_bridge_run.mjs")
	if err := os.WriteFile(bridgeMJS, bridgeJS, 0o644); err != nil {
		t.Fatal(err)
	}
	const nodeRunner = `
import fs from "node:fs";
import vm from "node:vm";
import assert from "node:assert/strict";
import { instantiateWasm, format_scene_route, clamp_exposure } from "./host_cap_bridge_run.mjs";

const makeEl = (tag, text = "") => ({
  tagName: tag.toUpperCase(),
  nodeType: 1,
  textContent: text,
  attrs: new Map(),
  childNodes: [],
  parentNode: null,
  get firstElementChild() { return this.childNodes.find(c => c.nodeType === 1) || null; },
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; },
  setAttribute(k, v) { this.attrs.set(k, String(v)); },
  removeAttribute(k) { this.attrs.delete(k); },
  appendChild(c) { c.parentNode = this; this.childNodes.push(c); return c; },
  removeChild(c) { const i = this.childNodes.indexOf(c); if (i >= 0) { this.childNodes.splice(i, 1); c.parentNode = null; } },
  addEventListener() {},
  closest(sel) {
    for (const part of String(sel).split(",").map(s => s.trim())) {
      if ((part === "a[data-gosx-link]" || part === "a[data-kd-link]") && this.tagName === "A" && (this.attrs.has("data-gosx-link") || this.attrs.has("data-kd-link"))) return this;
      if ((part === "[data-gosx-view-transition]" || part === "[data-kd-view-transition]") && (this.attrs.has("data-gosx-view-transition") || this.attrs.has("data-kd-view-transition"))) return this;
    }
    return this.parentNode?.closest?.(sel) || null;
  },
});

// A. Exercise nav_loader.min.js prefetch + view-transition click
const docListeners = new Map();
const navEvents = [];
let vtCount = 0;
const tickEl = makeEl("span", "0");
const mockDoc = {
  currentScript: makeEl("script"),
  getElementById: (id) => id === "scene-tick" ? tickEl : null,
  createElement: (t) => makeEl(t),
  createElementNS: (_ns, t) => makeEl(t),
  createTextNode: (t) => ({ nodeType: 3, textContent: t, parentNode: null }),
  addEventListener: (k, fn) => { if (!docListeners.has(k)) docListeners.set(k, []); docListeners.get(k).push(fn); },
  startViewTransition: (cb) => { vtCount++; return cb(); },
};
const mockWin = {
  __gosx_boot: async () => ({
    prefetch: (u) => navEvents.push(["prefetch", u]),
    navigate: (u) => navEvents.push(["navigate", u]),
    submit: (u) => navEvents.push(["submit", u]),
  }),
};
const navCode = fs.readFileSync(new URL("./nav_loader.min.js", import.meta.url), "utf8");
vm.runInNewContext(navCode, {
  window: mockWin,
  document: mockDoc,
  location: { href: "https://kuda.local/", origin: "https://kuda.local", pathname: "/" },
  URL,
  FormData: class { constructor(f) { this.f = f; } },
});
const link = makeEl("a");
link.setAttribute("href", "/scenes");
link.setAttribute("data-gosx-link", "");
link.setAttribute("data-gosx-prefetch", "hover");
link.setAttribute("data-gosx-view-transition", "");
for (const fn of docListeners.get("mouseover")) fn({ target: link });
for (const fn of docListeners.get("click")) fn({ target: link, button: 0, preventDefault() {} });
await new Promise(r => setImmediate(r));
assert.equal(vtCount, 1);
assert.equal(navEvents.some(([k, u]) => k === "prefetch" && u === "https://kuda.local/scenes"), true);
assert.equal(navEvents.some(([k, u]) => k === "navigate" && u === "https://kuda.local/scenes"), true);

// B. Instantiate freestanding app.wasm and verify DOM + simd128 + /gpu calls
const wasmBytes = fs.readFileSync(new URL("./app.wasm", import.meta.url));
assert.equal(WebAssembly.validate(wasmBytes), true);

const gpuLog = { writes: 0, dispatches: 0, draws: 0, submits: 0, destroyed: 0 };
const writeLens = [];
const gpuDev = {
  queue: {
    writeBuffer(_buf, _off, ab, _ptr, len) {
      assert.equal(ab instanceof ArrayBuffer, true);
      gpuLog.writes++;
      writeLens.push(len);
    },
    submit(cmds) { gpuLog.submits += cmds.length; },
  },
  createBuffer() { return { destroy() { gpuLog.destroyed++; } }; },
  createTexture() { return { createView() { return { destroy() { gpuLog.destroyed++; } }; } }; },
  createCommandEncoder() {
    return {
      beginComputePass() {
        return { dispatchWorkgroups(x) { assert.equal(x, 64); gpuLog.dispatches++; }, end() {} };
      },
      beginRenderPass() {
        return {
          setPipeline() {}, setBindGroup() {}, setVertexBuffer() {},
          draw(v, inst) { assert.equal(v, 36); assert.equal(inst, 4); gpuLog.draws++; },
          end() {},
        };
      },
      finish() { return {}; },
    };
  },
};

const app = await instantiateWasm(wasmBytes, { doc: mockDoc, gpuDevice: gpuDev, gpuBuffers: [{ id: 0 }] });
const ex = app.raw;
const sp0 = ex.__kd_arena_sp.value;

const hs = ex.island_handshake(1);
assert.equal(Number(BigInt.asUintN(32, hs)), 0);
assert.equal(Number(BigInt.asUintN(32, hs >> 32n)), 29);

const s1 = ex.island_step(2, 4);
assert.equal(Number(BigInt.asUintN(32, s1)), 0);
assert.equal(Number(BigInt.asIntN(32, s1 >> 32n)), 4);
const s2 = ex.island_step(3, 9);
assert.equal(Number(BigInt.asIntN(32, s2 >> 32n)), 13);

const g1 = ex.gpu_stage_frame(7, 3.0);
assert.equal(Number(BigInt.asUintN(32, g1)), 0);
assert.equal(Number(BigInt.asUintN(32, g1 >> 32n)), 23);

assert.equal(ex.frustum_extent_step(4.0, 2.0, 3.0), 11);
assert.equal(ex.__kd_arena_sp.value, sp0);
assert.equal(format_scene_route("/scenes", "orbit"), "/scenes/orbit");
assert.equal(clamp_exposure(150), 100);
assert.equal(clamp_exposure(-5), 0);

// C. Mutate mock DOM via Plan 9 /dom binary stream (SET_TEXT "13")
const enc = new TextEncoder();
const textBytes = enc.encode("13");
const memU8 = new Uint8Array(app.memory.buffer);
const memDV = new DataView(app.memory.buffer);
const txtPtr = 4200;
memU8.set(textBytes, txtPtr);
const domCmdPtr = 4096;
const domFid = app.bridge.mountNode(tickEl);
memDV.setUint32(domCmdPtr + 0, 1 | (textBytes.length << 16), true); // DomOpSetText | (len << 16)
memDV.setUint32(domCmdPtr + 4, domFid, true);
memDV.setUint32(domCmdPtr + 8, txtPtr, true);
assert.equal(app.bridge.imports.p9_dom.write(domFid, domCmdPtr, 12), 1);
assert.equal(tickEl.textContent, "13");
assert.equal(app.bridge.imports.p9_dom.close(domFid), 0);

// D. Submit zero-copy /gpu buffer + compute/render command stream
memDV.setUint32(64, 0, true); memDV.setUint32(68, 1, true);
const viewFid = app.bridge.imports.p9_gpu.open(0, 20, 64, 8);
memDV.setUint32(80, 128, true); memDV.setUint32(84, 0x48, true);
const bufFid = app.bridge.imports.p9_gpu.open(0, 16, 80, 8);
const devFid = app.bridge.mountGPU(gpuDev, []);
app.bridge.imports.p9_gpu.write(bufFid, 1024, 128, 0);

const gpuStream = [
  38,                       // BeginComputePass
  39, 64, 1, 1,             // Dispatch(64, 1, 1)
  37,                       // EndPass
  32, viewFid, 0x000000ff,  // BeginRenderPass
  35, bufFid, 0, 128,       // SetVertexBuffer(0, bufFid, 0, 128)
  36, 36, 4, 0, 0,          // Draw(36, 4, 0, 0)
  37,                       // EndPass
  40,                       // Submit
];
const cmdPtr = 5120;
for (let i = 0; i < gpuStream.length; i++) memDV.setUint32(cmdPtr + i * 4, gpuStream[i], true);
const executed = app.bridge.imports.p9_gpu.write(devFid, cmdPtr, gpuStream.length * 4, 0);
assert.equal(executed, 8);
assert.deepEqual(gpuLog, { writes: 2, dispatches: 1, draws: 1, submits: 1, destroyed: 0 });
assert.deepEqual(writeLens, [16, 128]);
app.bridge.imports.p9_gpu.close(bufFid);
app.bridge.imports.p9_gpu.close(viewFid);
app.bridge.imports.p9_gpu.close(devFid);
assert.equal(gpuLog.destroyed, 2);
assert.equal(app.bridge.stats().activeHandles, 0);
console.log("WEB_3D_APP_NODE_E2E_PASS");
`
	runnerPath := filepath.Join(outDir, "run_web3d_e2e.mjs")
	if err := os.WriteFile(runnerPath, []byte(nodeRunner), 0o644); err != nil {
		t.Fatal(err)
	}
	nodeOut, err := exec.Command(nodeBin, runnerPath).CombinedOutput()
	if err != nil || !strings.Contains(string(nodeOut), "WEB_3D_APP_NODE_E2E_PASS") {
		t.Fatalf("live Node web+3d bundle execution failed: %v\n%s", err, string(nodeOut))
	}
	t.Logf("kuda web-build (%s):\n%s", wbDur.Round(time.Millisecond), wbOut)
}

func TestE2EScene3DNativeGPUAndBrowser(t *testing.T) {
	// 1. Ensure standalone scene3d has zero dependency on std/web.
	depsCmd := exec.Command("go", "list", "-deps", "./scene3d")
	depsCmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off", "CGO_ENABLED=0")
	depsOut, err := depsCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps ./scene3d failed: %v\n%s", err, string(depsOut))
	}
	for _, line := range strings.Split(string(depsOut), "\n") {
		if strings.Contains(line, "kuda/std/web") {
			t.Fatalf("scene3d must not depend on std/web, found %q", line)
		}
	}

	tmp := t.TempDir()

	// 2. Native GPU render (Vulkan 1.3 offscreen on Linux with CGO_ENABLED=0, zero browser/WebView).
	if runtime.GOOS == "linux" {
		ppmPath := filepath.Join(tmp, "scene.ppm")
		vkJSON, _, vkDur := runLC(t, "scene-render", "--backend=vulkan", "--width=256", "--height=256", "--json", "-o", ppmPath)
		var rep struct {
			Backend     string `json:"backend"`
			Device      string `json:"device"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			DrawCalls   int    `json:"draw_calls"`
			Triangles   int    `json:"triangles"`
			LitPixels   int    `json:"lit_pixels"`
			TotalPixels int    `json:"total_pixels"`
			SHA256      string `json:"sha256"`
		}
		if err := json.Unmarshal([]byte(vkJSON), &rep); err != nil {
			t.Fatalf("unmarshal vulkan scene-render JSON: %v\n%s", err, vkJSON)
		}
		if rep.Backend != "vulkan" || rep.Device == "" || rep.DrawCalls == 0 || rep.Triangles == 0 {
			t.Fatalf("unexpected vulkan report: %+v", rep)
		}
		if rep.LitPixels <= rep.TotalPixels/10 {
			t.Fatalf("expected substantial lit pixel coverage, got %d/%d", rep.LitPixels, rep.TotalPixels)
		}
		if len(rep.SHA256) != 64 {
			t.Fatalf("invalid sha256 digest: %q", rep.SHA256)
		}
		ppmStat, err := os.Stat(ppmPath)
		if err != nil || ppmStat.Size() < int64(256*256*3) {
			t.Fatalf("invalid PPM output (%v, size=%v)", err, ppmStat)
		}
		t.Logf("native Vulkan render (%s): device=%q lit=%d/%d sha256=%s",
			vkDur.Round(time.Millisecond), rep.Device, rep.LitPixels, rep.TotalPixels, rep.SHA256)
	}

	// 3. Browser WebGPU/WebGL2 Plan 9 /gpu bundle emission + shader checks.
	browserDir := filepath.Join(tmp, "browser_scene")
	brJSON, _, brDur := runLC(t, "scene-render", "--backend=browser", "--width=320", "--height=180", "--json", "-o", browserDir)
	var brep struct {
		Backend      string `json:"backend"`
		DrawCalls    int    `json:"draw_calls"`
		Triangles    int    `json:"triangles"`
		SHA256       string `json:"sha256"`
		ShaderBundle string `json:"shader_bundle_hash"`
		FrameGraph   string `json:"frame_graph_digest"`
		Gather       string `json:"gather_backend"`
	}
	if err := json.Unmarshal([]byte(brJSON), &brep); err != nil {
		t.Fatalf("unmarshal browser scene-render JSON: %v\n%s", err, brJSON)
	}
	if brep.Backend != "browser" || brep.DrawCalls == 0 || brep.ShaderBundle == "" || brep.FrameGraph == "" {
		t.Fatalf("unexpected browser report: %+v", brep)
	}
	for _, f := range []string{"scene.wgsl", "scene.vert.glsl", "scene.frag.glsl", "gather.frag.glsl", "vertices.bin", "uniforms.bin", "materials.bin", "cmd.bin", "manifest.json"} {
		st, err := os.Stat(filepath.Join(browserDir, f))
		if err != nil || st.Size() == 0 {
			t.Fatalf("missing or empty browser artifact %s (err=%v)", f, err)
		}
	}
	t.Logf("browser scene-render (%s): draws=%d tris=%d gather=%s cmd_sha256=%s",
		brDur.Round(time.Millisecond), brep.DrawCalls, brep.Triangles, brep.Gather, brep.SHA256[:16])

	// 4. Hermetic MockGPU verification.
	mockJSON, _, _ := runLC(t, "scene-render", "--backend=mock", "--width=64", "--height=64", "--json")
	if !strings.Contains(mockJSON, `"backend": "mock"`) {
		t.Fatalf("unexpected mock output:\n%s", mockJSON)
	}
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

	// 1. kuda arb compile / verify / eval
	const arbSrc = `
policy clean_credit {
    feature tx from "credit-svc" {
        amount: decimal<currency>
    }
    rule AllowLow priority 1 {
        when { tx.amount <= $1000.00 }
        then allow { tier: "std" }
    }
    rule DenyHigh priority 2 {
        when { tx.amount > $1000.00 }
        then deny { tier: "cap" }
    }
    strategy tier_route returns Decision {
        when { tx.amount <= $1000.00 } then allow { route: "auto" }
        else deny { route: "manual" }
    }
}
`
	arbPath := filepath.Join(tmp, "clean_credit.arb")
	if err := os.WriteFile(arbPath, []byte(arbSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	arbOutDir := filepath.Join(tmp, "arb_out")
	arbComp, _, _ := runLC(t, "arb", "compile", arbPath, "--out-dir", arbOutDir)
	for _, want := range []string{"zero_alloc=true", "wasm32: raw=", "asm_kernels="} {
		if !strings.Contains(arbComp, want) {
			t.Fatalf("kuda arb compile missing %q:\n%s", want, arbComp)
		}
	}
	arbVer, _, _ := runLC(t, "arb", "verify", arbPath, "--emit-tla", filepath.Join(tmp, "tla"), "--emit-lean", filepath.Join(tmp, "lean"))
	for _, want := range []string{"ok=true", "contradiction_free=true", "exhaustive=true"} {
		if !strings.Contains(arbVer, want) {
			t.Fatalf("kuda arb verify missing %q:\n%s", want, arbVer)
		}
	}
	arbEval, _, _ := runLC(t, "arb", "eval", arbPath, "--input", `{"tx.amount":250.0}`)
	if !strings.Contains(arbEval, "action=allow") {
		t.Fatalf("unexpected kuda arb eval output:\n%s", arbEval)
	}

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

	// 3. Live `devserver` over `examples/verified_checkout.kdm`
	srv, err := devserver.New(devserver.Options{
		EntryPath: "examples/verified_checkout.kdm",
		DevMode:   false,
		Verify:    true,
	})
	if err != nil {
		t.Fatalf("devserver.New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp1, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	csp1 := resp1.Header.Get("Content-Security-Policy")
	_ = resp1.Body.Close()
	resp2, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	csp2 := resp2.Header.Get("Content-Security-Policy")
	_ = resp2.Body.Close()
	if resp1.StatusCode != http.StatusOK || csp1 == "" || csp1 == csp2 {
		t.Fatalf("expected unique Nonce CSP L3 200 OK responses, status=%d csp1=%q csp2=%q", resp1.StatusCode, csp1, csp2)
	}

	wResp, err := http.Get(ts.URL + "/assets/Checkout.wasm")
	if err != nil {
		t.Fatal(err)
	}
	wBytes, err := io.ReadAll(wResp.Body)
	_ = wResp.Body.Close()
	if err != nil || wResp.StatusCode != http.StatusOK || len(wBytes) != 1299 || !strings.HasPrefix(wResp.Header.Get("X-Kuda-SRI"), "sha384-") {
		t.Fatalf("unexpected Checkout.wasm response: status=%d len=%d sri=%q", wResp.StatusCode, len(wBytes), wResp.Header.Get("X-Kuda-SRI"))
	}

	pResp, err := http.Get(ts.URL + "/_kuda/proof.json")
	if err != nil {
		t.Fatal(err)
	}
	pRaw, err := io.ReadAll(pResp.Body)
	_ = pResp.Body.Close()
	if err != nil || pResp.StatusCode != http.StatusOK || !strings.Contains(string(pRaw), `"verified": true`) || !strings.Contains(string(pRaw), `"states_explored": 21`) {
		t.Fatalf("unexpected /_kuda/proof.json: status=%d body=%s", pResp.StatusCode, string(pRaw))
	}

	mResp, err := http.Get(ts.URL + "/webmcp.json")
	if err != nil {
		t.Fatal(err)
	}
	mRaw, err := io.ReadAll(mResp.Body)
	_ = mResp.Body.Close()
	if err != nil || mResp.StatusCode != http.StatusOK || !json.Valid(mRaw) {
		t.Fatalf("unexpected /webmcp.json: status=%d body=%s", mResp.StatusCode, string(mRaw))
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

	// 4. Phase 12 full-stack multi-route `.kdm` app (`examples/fullstack_kdm/`) via live `devserver`
	srv, err := devserver.New(devserver.Options{
		EntryPath: "examples/fullstack_kdm",
		DevMode:   false,
		Verify:    true,
	})
	if err != nil {
		t.Fatalf("devserver.New(fullstack_kdm): %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Static `/` must emit 0 <script> tags, strict script-src 'none', _kd_sid cookie, and hidden _kd_csrf input.
	homeResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	homeBody, _ := io.ReadAll(homeResp.Body)
	_ = homeResp.Body.Close()
	if homeResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /: status=%d", homeResp.StatusCode)
	}
	if strings.Contains(strings.ToLower(string(homeBody)), "<script") {
		t.Fatalf("expected 0 <script> tags on static /, got:\n%s", string(homeBody))
	}
	if !strings.Contains(homeResp.Header.Get("Content-Security-Policy"), "script-src 'none'") {
		t.Fatalf("expected script-src 'none' on static /, got %q", homeResp.Header.Get("Content-Security-Policy"))
	}
	var sidCookie *http.Cookie
	for _, c := range homeResp.Cookies() {
		if c.Name == "_kd_sid" {
			sidCookie = c
		}
	}
	if sidCookie == nil {
		t.Fatalf("expected _kd_sid cookie on GET /")
	}
	csrfMarker := `name="_kd_csrf" value="`
	idx := strings.Index(string(homeBody), csrfMarker)
	if idx < 0 {
		t.Fatalf("expected hidden _kd_csrf input on GET /:\n%s", string(homeBody))
	}
	rest := string(homeBody)[idx+len(csrfMarker):]
	csrfToken, _, ok := strings.Cut(rest, `"`)
	if !ok || csrfToken == "" {
		t.Fatalf("failed to parse _kd_csrf token on GET /")
	}

	// POST without CSRF -> 403 Forbidden.
	badPost, err := http.PostForm(ts.URL+"/_kuda/action/subscribe", url.Values{"email": {"dev@example.org"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = badPost.Body.Close()
	if badPost.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on missing CSRF POST, got %d", badPost.StatusCode)
	}

	// POST with valid _kd_sid + _kd_csrf -> 200 or 303.
	formData := url.Values{"email": {"dev@example.org"}, "_kd_csrf": {csrfToken}}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/_kuda/action/subscribe", strings.NewReader(formData.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sidCookie)
	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	okPost, err := noRedir.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = okPost.Body.Close()
	if okPost.StatusCode != http.StatusOK && okPost.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 200/303 on valid CSRF POST, got %d", okPost.StatusCode)
	}

	// Verified `@island` `/checkout` + browser ESM assets + SRI.
	coResp, err := http.Get(ts.URL + "/checkout")
	if err != nil {
		t.Fatal(err)
	}
	coBody, _ := io.ReadAll(coResp.Body)
	_ = coResp.Body.Close()
	if coResp.StatusCode != http.StatusOK || !strings.Contains(string(coBody), "/assets/boot.js") || !strings.Contains(coResp.Header.Get("Content-Security-Policy"), "'strict-dynamic'") {
		t.Fatalf("unexpected /checkout: status=%d csp=%q", coResp.StatusCode, coResp.Header.Get("Content-Security-Policy"))
	}
	for _, asset := range []string{"/assets/boot.js", "/assets/hydrate.js", "/assets/bridge.js", "/assets/Checkout.wasm"} {
		aResp, err := http.Get(ts.URL + asset)
		if err != nil {
			t.Fatal(err)
		}
		aBytes, _ := io.ReadAll(aResp.Body)
		_ = aResp.Body.Close()
		if aResp.StatusCode != http.StatusOK || len(aBytes) == 0 || !strings.HasPrefix(aResp.Header.Get("X-Kuda-SRI"), "sha384-") {
			t.Fatalf("unexpected asset %s: status=%d len=%d sri=%q", asset, aResp.StatusCode, len(aBytes), aResp.Header.Get("X-Kuda-SRI"))
		}
		if asset == "/assets/Checkout.wasm" && len(aBytes) != 1319 {
			t.Fatalf("expected 1319 B Checkout.wasm, got %d", len(aBytes))
		}
	}

	// Dynamic route `/products/delta-1` & custom `404.kdm`.
	prodResp, err := http.Get(ts.URL + "/products/delta-1")
	if err != nil {
		t.Fatal(err)
	}
	prodBody, _ := io.ReadAll(prodResp.Body)
	_ = prodResp.Body.Close()
	if prodResp.StatusCode != http.StatusOK || !strings.Contains(string(prodBody), "delta-1") {
		t.Fatalf("unexpected /products/delta-1: status=%d body=%s", prodResp.StatusCode, string(prodBody))
	}
	nfResp, err := http.Get(ts.URL + "/missing")
	if err != nil {
		t.Fatal(err)
	}
	_ = nfResp.Body.Close()
	if nfResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on /missing, got %d", nfResp.StatusCode)
	}

	// `/_kuda/proof.json` and `/webmcp.json`.
	pResp, err := http.Get(ts.URL + "/_kuda/proof.json")
	if err != nil {
		t.Fatal(err)
	}
	pRaw, _ := io.ReadAll(pResp.Body)
	_ = pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK || !strings.Contains(string(pRaw), `"verified": true`) || !strings.Contains(string(pRaw), `"states_explored": 21`) {
		t.Fatalf("unexpected /_kuda/proof.json: status=%d body=%s", pResp.StatusCode, string(pRaw))
	}
	mResp, err := http.Get(ts.URL + "/webmcp.json")
	if err != nil {
		t.Fatal(err)
	}
	mRaw, _ := io.ReadAll(mResp.Body)
	_ = mResp.Body.Close()
	if mResp.StatusCode != http.StatusOK || !json.Valid(mRaw) || !strings.Contains(string(mRaw), "subscribe") {
		t.Fatalf("unexpected /webmcp.json: status=%d body=%s", mResp.StatusCode, string(mRaw))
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

	// 2. `kuda eos verify` & `kuda eos compile` on `examples/score.eos`
	leanPath := filepath.Join(tmp, "score.lean")
	eosVerOut, _, _ := runLC(t, "eos", "verify", "examples/score.eos", "--lean-out", leanPath)
	if !strings.Contains(eosVerOut, "ok=true") || !strings.Contains(eosVerOut, "within_budget=true") {
		t.Fatalf("eos verify failed:\n%s", eosVerOut)
	}
	if st, err := os.Stat(leanPath); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty %s: err=%v", leanPath, err)
	}

	eosOut := filepath.Join(tmp, "score_out")
	eosCmpOut, _, _ := runLC(t, "eos", "compile", "examples/score.eos", "--out-dir", eosOut)
	if !strings.Contains(eosCmpOut, "c23_zero_alloc=true") {
		t.Fatalf("eos compile failed:\n%s", eosCmpOut)
	}
	for _, ext := range []string{".ptx", ".metal", ".comp.glsl", ".wgsl", ".wasm", ".mll.receipt.json"} {
		matches, _ := filepath.Glob(filepath.Join(eosOut, "*"+ext))
		if len(matches) == 0 {
			t.Fatalf("expected emitted *%s artifact in %s", ext, eosOut)
		}
		if st, err := os.Stat(matches[0]); err != nil || st.Size() == 0 {
			t.Fatalf("empty artifact %s: err=%v", matches[0], err)
		}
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
