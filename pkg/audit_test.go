package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func createCapFirewallFixture(t *testing.T) (appDir, depSrcPath string) {
	t.Helper()
	root := t.TempDir()
	depDir := filepath.Join(root, "dep")
	appDir = filepath.Join(root, "app")
	if err := os.MkdirAll(filepath.Join(depDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(appDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(depDir, DefaultManifestFile), `[package]
name = "dep"
version = "1.2.3"
`)
	depSrcPath = filepath.Join(depDir, "src", "dep.kd")
	writeFile(t, depSrcPath, `pkg dep

@shareable
pub struct Token {
    pub id: u64,
}

@no_panic
@budget(arena = 16KiB, threads = 2, disk_write = 1KiB)
pub func read_cfg(path: str) -> i64 uses /fs/data:rw {
    let _p: str = path;
    return 42;
}
`)

	writeFile(t, filepath.Join(appDir, DefaultManifestFile), `[package]
name = "app"
version = "0.1.0"

[dependencies]
dep = { path = "../dep" }
`)
	writeFile(t, filepath.Join(appDir, "src", "main.kd"), `pkg app
import dep

pub func main() -> i32 uses /fs/data:rw {
    let tok: Token = Token.{ id: 7 };
    let v: i64 = dep.read_cfg("/fs/data/cfg");
    if tok.id == 7 && v == 42 {
        return 0;
    }
    return 1;
}
`)
	return appDir, depSrcPath
}

func TestCapFirewallV2LockRoundTripAndBackCompatV1(t *testing.T) {
	appDir, _ := createCapFirewallFixture(t)
	proj, err := LoadProject(appDir)
	if err != nil {
		t.Fatalf("LoadProject: %v", err)
	}
	lock, err := GenerateLockfile(proj)
	if err != nil {
		t.Fatalf("GenerateLockfile: %v", err)
	}
	if lock.Version != 2 {
		t.Fatalf("Lockfile.Version = %d, want 2", lock.Version)
	}
	var depLP *LockedPackage
	for i := range lock.Packages {
		if lock.Packages[i].Name == "dep" {
			depLP = &lock.Packages[i]
			break
		}
	}
	if depLP == nil {
		t.Fatalf("missing dep package in lockfile")
	}
	if len(depLP.Uses) != 1 || depLP.Uses[0] != "/fs/data:rw" {
		t.Fatalf("dep.Uses = %v, want [/fs/data:rw]", depLP.Uses)
	}
	if depLP.MaxArenaBytes != 16384 || depLP.MaxThreads != 2 || depLP.MaxDiskWrite != 1024 {
		t.Fatalf("dep budgets = (arena=%d threads=%d disk=%d), want (16384,2,1024)",
			depLP.MaxArenaBytes, depLP.MaxThreads, depLP.MaxDiskWrite)
	}
	if !depLP.HasNoPanic {
		t.Fatalf("expected dep.HasNoPanic=true")
	}
	if len(depLP.ShareableTypes) != 1 || depLP.ShareableTypes[0] != "Token" {
		t.Fatalf("dep.ShareableTypes = %v, want [Token]", depLP.ShareableTypes)
	}

	raw := lock.Format()
	reloaded, err := ParseLockfile(raw)
	if err != nil {
		t.Fatalf("ParseLockfile(v2): %v", err)
	}
	if !bytes.Equal(raw, reloaded.Format()) {
		t.Fatalf("v2 lockfile round-trip mismatch:\ngot:\n%s\nwant:\n%s", reloaded.Format(), raw)
	}

	// Backwards compatibility with v1 lockfiles (no capability envelope keys).
	v1Raw := strings.Replace(string(raw), "version = 2", "version = 1", 1)
	v1Lock, err := ParseLockfile([]byte(v1Raw))
	if err != nil {
		t.Fatalf("ParseLockfile(v1): %v", err)
	}
	if err := VerifyLockfile(proj, v1Lock); err != nil {
		t.Fatalf("VerifyLockfile(v1): %v", err)
	}
}

func TestCapFirewallScenarios(t *testing.T) {
	appDir, depSrcPath := createCapFirewallFixture(t)
	origDep := mustRead(t, depSrcPath)

	lockPath := filepath.Join(appDir, DefaultLockFile)
	baseProj, err := LoadProject(appDir)
	if err != nil {
		t.Fatalf("LoadProject(base): %v", err)
	}
	baseLock, err := GenerateLockfile(baseProj)
	if err != nil {
		t.Fatalf("GenerateLockfile(base): %v", err)
	}
	if err := WriteLockfile(lockPath, baseLock); err != nil {
		t.Fatalf("WriteLockfile: %v", err)
	}

	// (a) Identical-capability patch bump passes AuditCapabilities.
	writeFile(t, depSrcPath, strings.Replace(origDep, "return 42;", "return 43;", 1))
	patchProj, err := LoadProject(appDir)
	if err != nil {
		t.Fatalf("LoadProject(patch): %v", err)
	}
	rep, err := AuditCapabilities(patchProj, baseLock)
	if err != nil || !rep.Passed {
		t.Fatalf("(a) expected identical-cap patch bump to pass, got rep=%+v err=%v", rep, err)
	}

	// (b) Narrowing /fs/data:rw -> /fs/data:ro passes AuditCapabilities.
	writeFile(t, depSrcPath, strings.Replace(origDep, "/fs/data:rw", "/fs/data:ro", 1))
	narrowProj, err := LoadProject(appDir)
	if err != nil {
		t.Fatalf("LoadProject(narrow): %v", err)
	}
	rep, err = AuditCapabilities(narrowProj, baseLock)
	if err != nil || !rep.Passed {
		t.Fatalf("(b) expected capability narrowing rw->ro to pass, got rep=%+v err=%v", rep, err)
	}

	// Lock the narrowed baseline so widening ro -> rw triggers KD4305!
	narrowLock, err := GenerateLockfile(narrowProj)
	if err != nil {
		t.Fatalf("GenerateLockfile(narrow): %v", err)
	}
	if err := WriteLockfile(lockPath, narrowLock); err != nil {
		t.Fatalf("WriteLockfile(narrow): %v", err)
	}

	// (c) Widening /fs/data:ro -> /fs/data:rw fails closed with KD4305 citing path/mode diff.
	writeFile(t, depSrcPath, origDep)
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil ||
		!strings.Contains(err.Error(), "KD4305") || !strings.Contains(err.Error(), "/fs/data:ro -> /fs/data:rw") {
		t.Fatalf("(c) expected KD4305 citing '/fs/data:ro -> /fs/data:rw', got %v", err)
	}

	// (d) Adding uses /unsafe/raw:rw fails closed with KD4306.
	unsafeDep := strings.Replace(origDep, "uses /fs/data:rw", "uses /fs/data:rw, /unsafe/raw:rw", 1)
	writeFile(t, depSrcPath, unsafeDep)
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil ||
		!strings.Contains(err.Error(), "KD4306") || !strings.Contains(err.Error(), "/unsafe/raw:rw") {
		t.Fatalf("(d) expected KD4306 citing '/unsafe/raw:rw', got %v", err)
	}

	// (e) Dropping @shareable on a public struct fails closed with KD4305.
	noShareDep := strings.Replace(origDep, "@shareable\n", "", 1)
	noShareDep = strings.Replace(noShareDep, "/fs/data:rw", "/fs/data:ro", 1)
	writeFile(t, depSrcPath, noShareDep)
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil ||
		!strings.Contains(err.Error(), "KD4305") || !strings.Contains(err.Error(), "removed_shareable=[Token]") {
		t.Fatalf("(e) expected KD4305 citing removed_shareable=[Token], got %v", err)
	}

	// Also verify budget expansion and dropping @no_panic fail with KD4305.
	bigBudgetDep := strings.Replace(origDep, "/fs/data:rw", "/fs/data:ro", 1)
	bigBudgetDep = strings.Replace(bigBudgetDep, "arena = 16KiB", "arena = 64KiB", 1)
	bigBudgetDep = strings.Replace(bigBudgetDep, "@no_panic\n", "", 1)
	writeFile(t, depSrcPath, bigBudgetDep)
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil ||
		!strings.Contains(err.Error(), "KD4305") ||
		!strings.Contains(err.Error(), "max_arena_bytes: 16384 -> 65536") ||
		!strings.Contains(err.Error(), "no_panic: true -> false") {
		t.Fatalf("expected KD4305 citing arena & no_panic escalation, got %v", err)
	}

	// (f) AllowCapDiff[pkg]=true permits an audited capability update when hashes are updated.
	writeFile(t, depSrcPath, origDep)
	wideProj, err := LoadProject(appDir)
	if err != nil {
		t.Fatalf("LoadProject(wide): %v", err)
	}
	// Simulate an audited cap-diff approval with updated content digests.
	approvedLock, err := GenerateLockfile(wideProj)
	if err != nil {
		t.Fatalf("GenerateLockfile(wide): %v", err)
	}
	for i := range approvedLock.Packages {
		if approvedLock.Packages[i].Name == "dep" {
			approvedLock.Packages[i].Uses = []string{"/fs/data:ro"}
		}
	}
	if err := WriteLockfile(lockPath, approvedLock); err != nil {
		t.Fatalf("WriteLockfile(approved): %v", err)
	}
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil ||
		!strings.Contains(err.Error(), "KD4305") {
		t.Fatalf("(f) expected KD4305 without AllowCapDiff, got %v", err)
	}
	if _, _, err := CompileProject(appDir, Options{
		Target:       ir.TargetC23,
		Locked:       true,
		AllowCapDiff: map[string]bool{"dep": true},
	}); err != nil {
		t.Fatalf("(f) expected AllowCapDiff[dep]=true to permit audited update, got %v", err)
	}
}

func TestLockfileEqualsInSourcePathRoundTrip(t *testing.T) {
	lock := &Lockfile{
		Version:         2,
		CompilerVersion: CompilerVersion,
		StdlibDigest:    "abc123",
		Packages: []LockedPackage{
			{
				Name:           "eq_pkg",
				Version:        "0.1.0",
				Path:           ".",
				ManifestSHA256: "deadbeef",
				Sources: map[string]string{
					"src/a=b.kd": "0123456789abcdef",
				},
			},
		},
	}
	raw := lock.Format()
	parsed, err := ParseLockfile(raw)
	if err != nil {
		t.Fatalf("ParseLockfile failed on key containing '=': %v\nraw:\n%s", err, raw)
	}
	if got := parsed.Packages[0].Sources["src/a=b.kd"]; got != "0123456789abcdef" {
		t.Fatalf("source map lost key with '=': got %+v", parsed.Packages[0].Sources)
	}
	if !bytes.Equal(raw, parsed.Format()) {
		t.Fatalf("lockfile round-trip mismatch for '=' key:\ngot:\n%s\nwant:\n%s", parsed.Format(), raw)
	}
}
