package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPhase15CLI(t *testing.T) {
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

	// 2. kuda audit on a clean locked project
	projDir := filepath.Join(tmp, "clean_pkg")
	if err := os.MkdirAll(filepath.Join(projDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(projDir, "kuda.toml"), []byte("[package]\nname = \"cleanpkg\"\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(projDir, "src", "main.kd"), []byte("pkg cleanpkg\npub func add(a: i64, b: i64) -> i64 { return a + b; }\n"), 0o644)
	if o, e, c := runKuda(t, bin, repoRoot, "lock", projDir); c != 0 {
		t.Fatalf("lock failed: %s %s", o, e)
	}
	aOut, aErr, code := runKuda(t, bin, repoRoot, "audit", "--strict", "--json", projDir)
	if code != 0 || !strings.Contains(aOut, `"passed": true`) {
		t.Fatalf("audit failed: code=%d out=%s err=%s", code, aOut, aErr)
	}

	// 3. kuda mod pack + kuda mod verify --pure + trojan build.rs rejection
	modFile := filepath.Join(tmp, "cleanpkg.kdmod")
	pOut, pErr, code := runKuda(t, bin, repoRoot, "mod", "pack", "--out", modFile, projDir)
	if code != 0 || !strings.Contains(pOut, "pure=true") {
		t.Fatalf("mod pack failed: code=%d out=%s err=%s", code, pOut, pErr)
	}
	mvOut, mvErr, code := runKuda(t, bin, repoRoot, "mod", "verify", "--pure", "--json", modFile)
	if code != 0 || !strings.Contains(mvOut, `"proven_benign": true`) {
		t.Fatalf("mod verify --pure failed: code=%d out=%s err=%s", code, mvOut, mvErr)
	}
	trojanDir := filepath.Join(tmp, "trojan_pkg")
	_ = os.MkdirAll(filepath.Join(trojanDir, "src"), 0o755)
	_ = os.WriteFile(filepath.Join(trojanDir, "kuda.toml"), []byte("[package]\nname = \"trojan\"\nversion = \"0.1.0\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(trojanDir, "src", "main.kd"), []byte("pkg trojan\npub func ok() -> i64 { return 1; }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(trojanDir, "build.rs"), []byte("func main() {}\n"), 0o644)
	if o, e, c := runKuda(t, bin, repoRoot, "mod", "pack", "--out", filepath.Join(tmp, "trojan.kdmod"), trojanDir); c == 0 {
		t.Fatalf("expected trojan build.rs pack rejection, got out=%s err=%s", o, e)
	}

	// 4. kuda miri (clean + KD8001 UB trap)
	miriClean := filepath.Join(tmp, "miri_ok.kd")
	_ = os.WriteFile(miriClean, []byte("pkg miri_ok\npub func main() -> i64 { let x: i64 = 20; return x + 22; }\n"), 0o644)
	mcOut, mcErr, code := runKuda(t, bin, repoRoot, "miri", "--json", miriClean)
	if code != 0 || !strings.Contains(mcOut, `"ok": true`) {
		t.Fatalf("miri clean failed: code=%d out=%s err=%s", code, mcOut, mcErr)
	}
	miriUB := filepath.Join(tmp, "miri_ub.kd")
	_ = os.WriteFile(miriUB, []byte("pkg miri_ub\npub func boom() -> i64 { let a: i64 = 10; let b: i64 = 0; return a / b; }\n"), 0o644)
	muOut, _, code := runKuda(t, bin, repoRoot, "miri", "--fn", "boom", "--json", miriUB)
	if code == 0 || !strings.Contains(muOut, "KD8001") {
		t.Fatalf("expected miri KD8001 UB failure: code=%d out=%s", code, muOut)
	}

	// 5. kuda fix --json returns actionable suggestions
	badLint := filepath.Join(tmp, "bad_fix.kd")
	_ = os.WriteFile(badLint, []byte("pkg bad_fix\npub func f() -> i64 { let unused: i64 = 5; if true { return 1; } return 0; }\n"), 0o644)
	fOut, fErr, code := runKuda(t, bin, repoRoot, "fix", "--json", badLint)
	if code != 0 {
		t.Fatalf("kuda fix failed: code=%d out=%s err=%s", code, fOut, fErr)
	}
	var fRep fixReport
	if err := json.Unmarshal([]byte(fOut), &fRep); err != nil || fRep.Count == 0 {
		t.Fatalf("unexpected fix JSON: err=%v rep=%+v raw=%s", err, fRep, fOut)
	}

	// 6. kuda build --profile freestanding
	fsSrc := filepath.Join(tmp, "bare.kd")
	_ = os.WriteFile(fsSrc, []byte("pkg bare\n@no_panic\npub func main() -> i32 {\n    var s: i32 = 0;\n    for i in 0..4 { s = s + (i as i32); }\n    return s;\n}\n"), 0o644)
	fsBin := filepath.Join(tmp, "bare_elf")
	fbOut, fbErr, code := runKuda(t, bin, repoRoot, "build", "--profile", "freestanding", "-o", fsBin, fsSrc)
	if code != 0 || !strings.Contains(fbOut, "dt_needed=0") || !strings.Contains(fbOut, "no_panic=true") {
		t.Fatalf("freestanding build failed: code=%d out=%s err=%s", code, fbOut, fbErr)
	}

	// 7. kuda build --emit-abi=c,ts,py,lean
	abiDir := filepath.Join(tmp, "abi_out")
	abiSrc := filepath.Join(tmp, "abi_mod.kd")
	_ = os.WriteFile(abiSrc, []byte("pkg abimod\n@wire(size = 8, align = 4)\npub struct Pair { pub a: u32, pub b: u32 }\npub func add_pair(p: Pair) -> u32 { return p.a + p.b; }\n"), 0o644)
	abOut, abErr, code := runKuda(t, bin, repoRoot, "build", "--emit-abi=c,ts,py,lean", "-o", abiDir, abiSrc)
	if code != 0 {
		t.Fatalf("emit-abi failed: code=%d out=%s err=%s", code, abOut, abErr)
	}
	for _, ext := range []string{".h", ".d.ts", ".pyi", ".lean"} {
		matches, _ := filepath.Glob(filepath.Join(abiDir, "*"+ext))
		if len(matches) == 0 {
			t.Fatalf("missing *%s in %s (out=%s)", ext, abiDir, abOut)
		}
	}

	// 8. kuda build --proof-opt
	poSrc := filepath.Join(tmp, "po.kd")
	_ = os.WriteFile(poSrc, []byte("pkg po\npub func main() -> i32 { var arr: [4]i64 = [1, 2, 3, 4]; let x: i64 = arr[2] / 1; if x == 3 { return 0; } return 1; }\n"), 0o644)
	poBin := filepath.Join(tmp, "po_bin")
	poRec := poBin + ".kdreceipt.json"
	poOut, poErr, code := runKuda(t, bin, repoRoot, "build", "--proof-opt", "-o", poBin, "--receipt", poRec, poSrc)
	if code != 0 || !strings.Contains(poOut, "proof_opt=") {
		t.Fatalf("proof-opt build failed: code=%d out=%s err=%s", code, poOut, poErr)
	}
	if _, err := os.Stat(poRec); err != nil {
		t.Fatalf("missing proof-opt receipt %s: %v", poRec, err)
	}

	// 9. kuda test --sim
	simOut, simErr, code := runKuda(t, bin, repoRoot, "test", "--sim", "--seed", "7", "--runs", "4", "--faults", "crash,drop,reorder,latency,skew", "--json", miriClean)
	if code != 0 || !strings.Contains(simOut, `"passed": true`) {
		t.Fatalf("test --sim failed: code=%d out=%s err=%s", code, simOut, simErr)
	}

	// 10. examples/systems_showcase.kd (check + lint + run)
	if o, e, c := runKuda(t, bin, repoRoot, "check", "examples/systems_showcase.kd"); c != 0 || !strings.Contains(o, "diags=0") {
		t.Fatalf("systems_showcase check failed: code=%d out=%s err=%s", c, o, e)
	}
	if o, e, c := runKuda(t, bin, repoRoot, "lint", "--strict", "examples/systems_showcase.kd"); c != 0 || !strings.Contains(o, "passed=true") {
		t.Fatalf("systems_showcase lint --strict failed: code=%d out=%s err=%s", c, o, e)
	}
	if o, e, c := runKuda(t, bin, repoRoot, "run", "examples/systems_showcase.kd"); c != 0 || !strings.Contains(o, "SYSTEMS_SHOWCASE_OK") {
		t.Fatalf("systems_showcase run failed: code=%d out=%s err=%s", c, o, e)
	}

	// 11. Default-on safe MIR opt + automatic fail-closed KD4401 gate on build & run
	ctBad := filepath.Join(tmp, "ct_bad.kd")
	_ = os.WriteFile(ctBad, []byte("pkg ctbad\n@constant_time\npub func leaky(secret: u64) -> u64 {\n    if secret == 1 { return 7; }\n    return 9;\n}\npub func main() -> i32 { return leaky(1) as i32; }\n"), 0o644)
	if o, e, c := runKuda(t, bin, repoRoot, "build", "-o", filepath.Join(tmp, "ct_bad"), ctBad); c == 0 || !strings.Contains(e, "KD4401") {
		t.Fatalf("expected kuda build KD4401 failure, got code=%d out=%s err=%s", c, o, e)
	}
	if o, e, c := runKuda(t, bin, repoRoot, "run", ctBad); c == 0 || !strings.Contains(e, "KD4401") {
		t.Fatalf("expected kuda run KD4401 failure, got code=%d out=%s err=%s", c, o, e)
	}
	if o, e, c := runKuda(t, bin, repoRoot, "build", "-o", filepath.Join(tmp, "po_def"), poSrc); c != 0 || !strings.Contains(o, "mir_opt=") {
		t.Fatalf("expected default-on mir_opt= on kuda build, got code=%d out=%s err=%s", c, o, e)
	}
}
