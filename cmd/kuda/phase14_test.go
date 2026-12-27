package main

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestKudaBin(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "kuda")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/kuda failed: %v\n%s", err, string(out))
	}
	return bin
}

func runKuda(t *testing.T, bin, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GOWORK=off")
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("exec kuda %v failed: %v", args, err)
		}
	}
	return stdout.String(), stderr.String(), code
}

func TestPhase14CLI(t *testing.T) {
	bin := buildTestKudaBin(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()

	// 1. kuda version == 0.9.0
	vOut, vErr, code := runKuda(t, bin, repoRoot, "version")
	if code != 0 || !strings.Contains(vOut, "kuda 0.9.0") {
		t.Fatalf("version mismatch: code=%d out=%q err=%q", code, vOut, vErr)
	}

	// 2. kuda lint --arch passes on repo root (all 4 Watch-Outs clean)
	lOut, lErr, code := runKuda(t, bin, repoRoot, "lint", "--arch", "--json", ".")
	if code != 0 {
		t.Fatalf("lint --arch failed: code=%d out=%s err=%s", code, lOut, lErr)
	}
	var lRep struct {
		FilesChecked int  `json:"files_checked"`
		Errors       int  `json:"errors"`
		Warnings     int  `json:"warnings"`
		Passed       bool `json:"passed"`
	}
	if err := json.Unmarshal([]byte(lOut), &lRep); err != nil || !lRep.Passed || lRep.Errors != 0 || lRep.Warnings != 0 || lRep.FilesChecked == 0 {
		t.Fatalf("unexpected lint --arch JSON: err=%v rep=%+v raw=%s", err, lRep, lOut)
	}

	// 3. kuda lint catches Watch-Out violation (KD7003 memfs in pure function)
	badFile := filepath.Join(tmp, "bad_memfs.kd")
	badSrc := `pkg bad_memfs
pub func pure_algo() -> i64 {
    let _x: i64 = memfs.read_byte(0);
    return _x;
}
`
	if err := os.WriteFile(badFile, []byte(badSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	bOut, _, code := runKuda(t, bin, repoRoot, "lint", "--json", badFile)
	if code == 0 || !strings.Contains(bOut, "KD7003") {
		t.Fatalf("expected lint KD7003 failure: code=%d out=%s", code, bOut)
	}

	// 4. kuda explain-error KD7001
	eOut, eErr, code := runKuda(t, bin, repoRoot, "explain-error", "KD7001")
	if code != 0 || !strings.Contains(eOut, "KD7001") {
		t.Fatalf("explain-error KD7001 failed: code=%d out=%s err=%s", code, eOut, eErr)
	}

	// 5. kuda lock + --locked + 1-byte tamper failure (KD5010)
	projDir := filepath.Join(tmp, "lockproj")
	if err := os.MkdirAll(filepath.Join(projDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `[package]
name = "lockproj"
version = "0.1.0"

[targets]
enabled = ["c23"]
`
	if err := os.WriteFile(filepath.Join(projDir, "kuda.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	mainKD := filepath.Join(projDir, "src", "main.kd")
	if err := os.WriteFile(mainKD, []byte("pkg lockproj\npub func add(a: i64, b: i64) -> i64 { return a + b; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lkOut, lkErr, code := runKuda(t, bin, repoRoot, "lock", projDir)
	if code != 0 || !strings.Contains(lkOut, "kuda.lock") {
		t.Fatalf("kuda lock failed: code=%d out=%s err=%s", code, lkOut, lkErr)
	}
	chkOut, chkErr, code := runKuda(t, bin, repoRoot, "check", "--locked", projDir)
	if code != 0 || !strings.Contains(chkOut, "diags=0") {
		t.Fatalf("kuda check --locked failed: code=%d out=%s err=%s", code, chkOut, chkErr)
	}
	if err := os.WriteFile(mainKD, []byte("pkg lockproj\npub func add(a: i64, b: i64) -> i64 { return a + b + 1; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tOut, tErr, code := runKuda(t, bin, repoRoot, "check", "--locked", projDir)
	if code == 0 || !strings.Contains(tOut+tErr, "KD5010") {
		t.Fatalf("expected KD5010 on tampered source: code=%d out=%s err=%s", code, tOut, tErr)
	}

	// 6. [workspace] multi-member build & check
	wsDir := filepath.Join(tmp, "ws")
	for _, d := range []string{"libs/util/src", "apps/cli/src"} {
		if err := os.MkdirAll(filepath.Join(wsDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(wsDir, "kuda.toml"), []byte("[workspace]\nmembers = [\"libs/util\", \"apps/cli\"]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "libs/util/kuda.toml"), []byte("[package]\nname = \"util\"\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "libs/util/src/lib.kd"), []byte("pkg util\npub func double(x: i64) -> i64 { return x + x; }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "apps/cli/kuda.toml"), []byte("[package]\nname = \"cli\"\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n\n[dependencies]\nutil = { path = \"../../libs/util\" }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wsDir, "apps/cli/src/main.kd"), []byte("pkg cli\nimport util\npub func run(x: i64) -> i64 { return util.double(x); }\n"), 0o644)
	wChkOut, wChkErr, code := runKuda(t, bin, repoRoot, "check", wsDir)
	if code != 0 || !strings.Contains(wChkOut, "members=2") || !strings.Contains(wChkOut, "[util cli]") {
		t.Fatalf("workspace check failed: code=%d out=%s err=%s", code, wChkOut, wChkErr)
	}
	wBldOut, wBldErr, code := runKuda(t, bin, repoRoot, "build", "--target=wasm32", "--mir-opt", wsDir)
	if code != 0 || !strings.Contains(wBldOut, "built workspace") {
		t.Fatalf("workspace build failed: code=%d out=%s err=%s", code, wBldOut, wBldErr)
	}

	// 7. kuda build --mir-opt --opt-dce shrinks WASM32 cleanly
	optSrc := filepath.Join(tmp, "opt_demo.kd")
	_ = os.WriteFile(optSrc, []byte(`pkg opt_demo
func dead_helper(x: i64) -> i64 { return x * 17 + 99; }
pub func calc(x: i64) -> i64 {
    if false { return dead_helper(x); }
    let c: i64 = 2 + 3 * 4;
    return x + c;
}
`), 0o644)
	unoptWasm := filepath.Join(tmp, "unopt.wasm")
	optWasm := filepath.Join(tmp, "opt.wasm")
	if _, e, c := runKuda(t, bin, repoRoot, "build", "--target=wasm32", "--no-mir-opt", "-o", unoptWasm, optSrc); c != 0 {
		t.Fatalf("unopt wasm build failed: %s", e)
	}
	moOut, moErr, c := runKuda(t, bin, repoRoot, "build", "--target=wasm32", "--mir-opt", "--opt-dce", "-o", optWasm, optSrc)
	if c != 0 || !strings.Contains(moOut, "mir_opt=") {
		t.Fatalf("opt wasm build failed: code=%d out=%s err=%s", c, moOut, moErr)
	}
	stUnopt, _ := os.Stat(unoptWasm)
	stOpt, _ := os.Stat(optWasm)
	if stOpt.Size() >= stUnopt.Size() {
		t.Fatalf("expected --mir-opt --opt-dce to shrink wasm (%d -> %d)", stUnopt.Size(), stOpt.Size())
	}

	// 8. kuda test --filter <regex> --junit <file> --json
	testFile := filepath.Join(tmp, "suite.kd")
	_ = os.WriteFile(testFile, []byte(`pkg suite
test "alpha_add" {
    verify.invariant(2 + 2 == 4, "two plus two equals four");
}
test "beta_mul" {
    verify.invariant(3 * 3 == 9, "three times three equals nine");
}
`), 0o644)
	junitPath := filepath.Join(tmp, "junit.xml")
	tjOut, tjErr, code := runKuda(t, bin, repoRoot, "test", "--filter", "^alpha_", "--junit", junitPath, "--json", testFile)
	if code != 0 {
		t.Fatalf("kuda test failed: code=%d out=%s err=%s", code, tjOut, tjErr)
	}
	var tRep testJSONReport
	if err := json.Unmarshal([]byte(tjOut), &tRep); err != nil || tRep.Passed != 1 || tRep.Failed != 0 {
		t.Fatalf("unexpected test JSON: err=%v rep=%+v raw=%s", err, tRep, tjOut)
	}
	jBytes, err := os.ReadFile(junitPath)
	if err != nil {
		t.Fatalf("read junit xml: %v", err)
	}
	var suites junitTestSuites
	if err := xml.Unmarshal(jBytes, &suites); err != nil || len(suites.Suites) != 1 || suites.Suites[0].Tests != 1 || suites.Suites[0].Failures != 0 {
		t.Fatalf("unexpected junit xml: err=%v raw=%s", err, string(jBytes))
	}

	// 9. examples/phase14_maturity.kd check + build + run
	exChk, exChkErr, code := runKuda(t, bin, repoRoot, "check", "examples/phase14_maturity.kd")
	if code != 0 || !strings.Contains(exChk, "diags=0") {
		t.Fatalf("phase14_maturity check failed: code=%d out=%s err=%s", code, exChk, exChkErr)
	}
	exRun, exRunErr, code := runKuda(t, bin, repoRoot, "run", "examples/phase14_maturity.kd")
	if code != 0 || !strings.Contains(exRun, "PHASE14_OK total=100 timeout=7") {
		t.Fatalf("phase14_maturity run failed: code=%d out=%s err=%s", code, exRun, exRunErr)
	}
}
