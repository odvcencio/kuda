package pkg

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func createTestWorkspace(t *testing.T) (wsRoot, utilSrcPath, appDir string) {
	t.Helper()
	wsRoot = t.TempDir()
	utilDir := filepath.Join(wsRoot, "libs", "util")
	appDir = filepath.Join(wsRoot, "apps", "main")
	if err := os.MkdirAll(utilDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(wsRoot, DefaultManifestFile), `[workspace]
members = ["apps/main", "libs/util"]
`)

	writeFile(t, filepath.Join(utilDir, DefaultManifestFile), `[package]
name = "util"
version = "0.2.0"
`)
	utilSrcPath = filepath.Join(utilDir, "util.kd")
	writeFile(t, utilSrcPath, `pkg util
import std.core

func Boost(x: i64) -> i64 {
    return core.ClampI64(x + 10, 0, 100);
}
`)

	writeFile(t, filepath.Join(appDir, DefaultManifestFile), `[package]
name = "app_main"
version = "0.3.0"

[dependencies]
util = { path = "../../libs/util" }

[targets]
enabled = ["c23"]
`)
	writeFile(t, filepath.Join(appDir, "main.kd"), `pkg app_main
import std.core
import x.turboquant
import util

func main() -> i32 {
    let b: i64 = util.Boost(32);
    let c: i64 = core.ClampI64(b, 0, 50);
    let v: [2]f32 = [3.0f32, 4.0f32];
    let q: f32 = turboquant.L2NormSqF32(v);
    if c == 42 && q >= 0.0f32 {
        return 0;
    }
    return 1;
}
`)
	return wsRoot, utilSrcPath, appDir
}

func TestWorkspaceLoadTopoOrderAndSharedCache(t *testing.T) {
	wsRoot, _, _ := createTestWorkspace(t)

	// Manifest parse/format round-trip for workspace-only kuda.toml.
	m, err := LoadManifest(filepath.Join(wsRoot, DefaultManifestFile))
	if err != nil {
		t.Fatalf("LoadManifest(workspace): %v", err)
	}
	if len(m.Workspace.Members) != 2 {
		t.Fatalf("workspace members = %v, want 2", m.Workspace.Members)
	}
	m2, err := ParseManifest(m.Format())
	if err != nil {
		t.Fatalf("re-parse formatted workspace manifest: %v", err)
	}
	if m.Hash() != m2.Hash() {
		t.Fatalf("workspace manifest hash mismatch after Format round-trip")
	}

	// Cold workspace compile populates shared .kuda/cache/.
	res1, err := CompileWorkspace(wsRoot, Options{Target: ir.TargetC23})
	if err != nil {
		t.Fatalf("cold CompileWorkspace failed: %v", err)
	}
	if len(res1.Order) != 2 || res1.Order[0] != "util" || res1.Order[1] != "app_main" {
		t.Fatalf("expected topo order [util app_main], got %v", res1.Order)
	}
	if res1.CacheHits["util"] || res1.CacheHits["app_main"] {
		t.Fatalf("expected cold workspace compile cache misses, got %v", res1.CacheHits)
	}
	cache, err := OpenCache(res1.Workspace.CacheDir)
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	entries, _, err := cache.Stats()
	if err != nil || entries != 2 {
		t.Fatalf("shared cache entries = %d (err=%v), want 2", entries, err)
	}

	// Warm workspace compile hits shared .kuda/cache/ for both members.
	res2, err := CompileWorkspace(wsRoot, Options{Target: ir.TargetC23})
	if err != nil {
		t.Fatalf("warm CompileWorkspace failed: %v", err)
	}
	if !res2.CacheHits["util"] || !res2.CacheHits["app_main"] {
		t.Fatalf("expected warm workspace compile cache hits, got %v", res2.CacheHits)
	}
	t.Logf("workspace: order=%v cold=%v warm=%v shared_cache_entries=%d",
		res1.Order, res1.Elapsed, res2.Elapsed, entries)
}

func TestWorkspaceRejectsDuplicatesAndCycles(t *testing.T) {
	// Duplicate member names.
	dupRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dupRoot, "a"), 0o755)
	_ = os.MkdirAll(filepath.Join(dupRoot, "b"), 0o755)
	writeFile(t, filepath.Join(dupRoot, DefaultManifestFile), `[workspace]
members = ["a", "b"]
`)
	writeFile(t, filepath.Join(dupRoot, "a", DefaultManifestFile), "[package]\nname = \"same\"\n")
	writeFile(t, filepath.Join(dupRoot, "a", "a.kd"), "pkg same\nfunc F() -> i32 { return 1; }\n")
	writeFile(t, filepath.Join(dupRoot, "b", DefaultManifestFile), "[package]\nname = \"same\"\n")
	writeFile(t, filepath.Join(dupRoot, "b", "b.kd"), "pkg same\nfunc G() -> i32 { return 2; }\n")
	if _, err := LoadWorkspace(dupRoot); err == nil || !strings.Contains(err.Error(), "KD5011") {
		t.Fatalf("expected KD5011 duplicate member error, got %v", err)
	}

	// Dependency cycle via manifests (without even requiring import cycle in AST).
	cycRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cycRoot, "m1"), 0o755)
	_ = os.MkdirAll(filepath.Join(cycRoot, "m2"), 0o755)
	writeFile(t, filepath.Join(cycRoot, DefaultManifestFile), `[workspace]
members = ["m1", "m2"]
`)
	writeFile(t, filepath.Join(cycRoot, "m1", DefaultManifestFile), `[package]
name = "m1"
[dependencies]
m2 = { path = "../m2" }
`)
	writeFile(t, filepath.Join(cycRoot, "m1", "m1.kd"), "pkg m1\nfunc F() -> i32 { return 1; }\n")
	writeFile(t, filepath.Join(cycRoot, "m2", DefaultManifestFile), `[package]
name = "m2"
[dependencies]
m1 = { path = "../m1" }
`)
	writeFile(t, filepath.Join(cycRoot, "m2", "m2.kd"), "pkg m2\nfunc G() -> i32 { return 2; }\n")
	if _, err := LoadWorkspace(cycRoot); err == nil || !strings.Contains(err.Error(), "KD5001") {
		t.Fatalf("expected KD5001 workspace cycle error, got %v", err)
	}
}

func TestLockfileRoundTripDeterminismAndTamperFailure(t *testing.T) {
	_, utilSrcPath, appDir := createTestWorkspace(t)

	// Missing lockfile fails closed when Locked: true.
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil || !strings.Contains(err.Error(), "KD5010") {
		t.Fatalf("expected KD5010 when kuda.lock missing, got %v", err)
	}

	proj, err := LoadProject(appDir)
	if err != nil {
		t.Fatalf("LoadProject(app): %v", err)
	}
	lock1, err := GenerateLockfile(proj)
	if err != nil {
		t.Fatalf("GenerateLockfile #1: %v", err)
	}
	lock2, err := GenerateLockfile(proj)
	if err != nil {
		t.Fatalf("GenerateLockfile #2: %v", err)
	}
	fmt1 := lock1.Format()
	fmt2 := lock2.Format()
	for _, path := range []string{"std://core", "x://turboquant"} {
		if !bytes.Contains(fmt1, []byte(`path = "`+path+`"`)) {
			t.Fatalf("missing embedded path %s in lockfile:\n%s", path, fmt1)
		}
	}
	if !bytes.Equal(fmt1, fmt2) {
		t.Fatalf("lockfile Format() not deterministic")
	}

	lockPath := filepath.Join(appDir, DefaultLockFile)
	if err := WriteLockfile(lockPath, lock1); err != nil {
		t.Fatalf("WriteLockfile: %v", err)
	}
	reloaded, err := ReadLockfile(lockPath)
	if err != nil {
		t.Fatalf("ReadLockfile: %v", err)
	}
	if !bytes.Equal(fmt1, reloaded.Format()) {
		t.Fatalf("lockfile Format() round-trip mismatch:\n--- got ---\n%s\n--- want ---\n%s", reloaded.Format(), fmt1)
	}

	// Verify zero host paths leaked into kuda.lock.
	if strings.Contains(string(fmt1), filepath.Dir(appDir)) || strings.Contains(string(fmt1), "/tmp/") {
		t.Fatalf("lockfile leaked host temp path:\n%s", fmt1)
	}

	// Locked compile succeeds cleanly when snapshot matches.
	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err != nil {
		t.Fatalf("CompileProject(Locked: true) failed: %v", err)
	}

	// Flip 1 byte in member dependency source file -> Locked compile must fail closed.
	orig := mustRead(t, utilSrcPath)
	tampered := strings.Replace(orig, "100", "101", 1)
	if tampered == orig {
		t.Fatalf("expected source tamper replacement to change content")
	}
	writeFile(t, utilSrcPath, tampered)

	if _, _, err := CompileProject(appDir, Options{Target: ir.TargetC23, Locked: true}); err == nil || !strings.Contains(err.Error(), "KD5010") || !strings.Contains(err.Error(), "util.kd") {
		t.Fatalf("expected KD5010 mismatch citing util.kd after 1-byte tamper, got %v", err)
	}
	t.Logf("lockfile verified: %d packages, stdlib_digest=%s", len(lock1.Packages), lock1.StdlibDigest[:16])
}
