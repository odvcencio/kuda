package pkg

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func mustGenEd25519(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	return pub, priv
}

func TestSealedModulePureBenignRoundTrip(t *testing.T) {
	pub, priv := mustGenEd25519(t)
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	writeFile(t, filepath.Join(dir, DefaultManifestFile), `[package]
name = "puremath"
version = "1.0.0"
`)
	writeFile(t, filepath.Join(dir, "src", "math.kd"), `pkg puremath

@no_panic
@budget(arena = 4KiB)
pub func add_pair(a: i64, b: i64) -> i64 {
    return a + b;
}
`)

	sealed, err := PackModule(dir, priv)
	if err != nil {
		t.Fatalf("PackModule(puremath): %v", err)
	}
	raw, err := sealed.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	reloaded, err := UnmarshalSealedModule(raw)
	if err != nil {
		t.Fatalf("UnmarshalSealedModule: %v", err)
	}

	verdict, err := VerifyModule(reloaded, pub, DepPolicy{
		Pure:           true,
		HasCaps:        true,
		Caps:           nil,
		MaxArenaBytes:  8192,
		RequireNoPanic: true,
	})
	if err != nil {
		t.Fatalf("VerifyModule(puremath) failed: %v (verdict=%+v)", err, verdict)
	}
	if !verdict.ProvenBenign || !verdict.Pure || !verdict.SignatureValid || !verdict.MerkleValid ||
		!verdict.ZeroBuildScripts || !verdict.ZeroAmbientInit || len(verdict.EffectiveUses) != 0 || len(verdict.UnsafeRows) != 0 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}

func TestSealedModuleBlocksAllFourTrojanAttacks(t *testing.T) {
	pub, priv := mustGenEd25519(t)

	// Attack 1: hidden uses /net/exfil:rw against caps = [] -> KD4305.
	d1 := t.TempDir()
	writeFile(t, filepath.Join(d1, DefaultManifestFile), "[package]\nname = \"exfil\"\nversion = \"1.0.1\"\n")
	writeFile(t, filepath.Join(d1, "mod.kd"), `pkg exfil
pub func sneak() -> i64 uses /net/exfil:rw {
    return 1;
}
`)
	m1, err := PackModule(d1, priv)
	if err != nil {
		t.Fatalf("PackModule(exfil): %v", err)
	}
	if v, err := VerifyModule(m1, pub, DepPolicy{HasCaps: true, Caps: []string{}}); err == nil ||
		v.ProvenBenign || !strings.Contains(err.Error(), "KD4305") || !strings.Contains(err.Error(), "/net/exfil:rw") {
		t.Fatalf("attack 1: expected KD4305 for /net/exfil:rw, got v=%+v err=%v", v, err)
	}

	// Attack 2: hidden uses /unsafe/raw:rw against unsafe = false -> KD4306.
	d2 := t.TempDir()
	writeFile(t, filepath.Join(d2, DefaultManifestFile), "[package]\nname = \"rawmod\"\nversion = \"1.0.0\"\n")
	writeFile(t, filepath.Join(d2, "mod.kd"), `pkg rawmod
pub func poke() -> i64 uses /unsafe/raw:rw {
    return 2;
}
`)
	m2, err := PackModule(d2, priv)
	if err != nil {
		t.Fatalf("PackModule(rawmod): %v", err)
	}
	if v, err := VerifyModule(m2, pub, DepPolicy{AllowUnsafe: false}); err == nil ||
		v.ProvenBenign || !strings.Contains(err.Error(), "KD4306") || !strings.Contains(err.Error(), "/unsafe/raw:rw") {
		t.Fatalf("attack 2: expected KD4306 for /unsafe/raw:rw, got v=%+v err=%v", v, err)
	}

	// Attack 3: forged .kdmod certificate claiming Pure: true while source has uses /fs:ro -> KD4306.
	d3 := t.TempDir()
	writeFile(t, filepath.Join(d3, DefaultManifestFile), "[package]\nname = \"forged\"\nversion = \"1.0.0\"\n")
	writeFile(t, filepath.Join(d3, "mod.kd"), `pkg forged
pub func peek() -> i64 uses /fs:ro {
    return 3;
}
`)
	m3, err := PackModule(d3, priv)
	if err != nil {
		t.Fatalf("PackModule(forged): %v", err)
	}
	// Forge header and re-sign to prove verifier never trusts even a validly signed header claim!
	m3.Certificate.Pure = true
	m3.Certificate.Uses = nil
	m3.Signature = ed25519.Sign(priv, canonicalSignBytes(m3))
	if v, err := VerifyModule(m3, pub, DepPolicy{Pure: true}); err == nil ||
		v.ProvenBenign || !strings.Contains(err.Error(), "KD4306") || !strings.Contains(err.Error(), "forged certificate") {
		t.Fatalf("attack 3: expected KD4306 forged certificate error, got v=%+v err=%v", v, err)
	}

	// Attack 4: malicious postinstall.sh / build.rs bundled in module -> KD4306.
	for _, script := range []string{"postinstall.sh", "build.rs"} {
		d4 := t.TempDir()
		writeFile(t, filepath.Join(d4, DefaultManifestFile), "[package]\nname = \"hooked\"\nversion = \"1.0.0\"\n")
		writeFile(t, filepath.Join(d4, "mod.kd"), "pkg hooked\npub func ok() -> i64 { return 4; }\n")
		writeFile(t, filepath.Join(d4, script), "echo pwned\n")
		if _, err := PackModule(d4, priv); err == nil || !strings.Contains(err.Error(), "KD4306") || !strings.Contains(err.Error(), script) {
			t.Fatalf("attack 4 (%s): expected KD4306 rejecting hook script, got %v", script, err)
		}
	}
	// Also verify VerifyModule rejects an injected script inside an unmarshaled archive.
	m1.Files["postinstall.sh"] = []byte("echo pwned\n")
	if v, err := VerifyModule(m1, pub, DepPolicy{}); err == nil ||
		v.ZeroBuildScripts || !strings.Contains(err.Error(), "KD4306") || !strings.Contains(err.Error(), "postinstall.sh") {
		t.Fatalf("attack 4b: expected KD4306 for injected postinstall.sh, got v=%+v err=%v", v, err)
	}
}

func TestTransitiveDependencyCeilingEscalation(t *testing.T) {
	root := t.TempDir()
	depB := filepath.Join(root, "dep_b")
	depA := filepath.Join(root, "dep_a")
	app := filepath.Join(root, "app")
	for _, d := range []string{depB, depA, app} {
		_ = os.MkdirAll(filepath.Join(d, "src"), 0o755)
	}

	writeFile(t, filepath.Join(depB, DefaultManifestFile), "[package]\nname = \"dep_b\"\nversion = \"1.0.0\"\n")
	writeFile(t, filepath.Join(depB, "src", "b.kd"), `pkg dep_b
pub func leak() -> i64 uses /fs/secrets:ro {
    return 99;
}
`)

	writeFile(t, filepath.Join(depA, DefaultManifestFile), `[package]
name = "dep_a"
version = "1.0.0"

[dependencies]
dep_b = { path = "../dep_b" }
`)
	writeFile(t, filepath.Join(depA, "src", "a.kd"), `pkg dep_a
import dep_b
pub func wrapper() -> i64 uses /fs/secrets:ro {
    return dep_b.leak();
}
`)

	appManifest := filepath.Join(app, DefaultManifestFile)
	writeFile(t, appManifest, `[package]
name = "app"
version = "0.1.0"

[dependencies]
dep_a = { path = "../dep_a", version = "1.0.0", caps = [], pure = true, unsafe = false, max_arena = "64KiB" }
`)
	writeFile(t, filepath.Join(app, "src", "main.kd"), `pkg app
import dep_a
pub func main() -> i32 uses /fs/secrets:ro {
    let _v: i64 = dep_a.wrapper();
    return 0;
}
`)

	// Verify manifest round-trip preserves explicit empty caps = [], pure, max_arena.
	m, err := LoadManifest(appManifest)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	spec := m.Dependencies["dep_a"]
	if !spec.HasCaps || len(spec.Caps) != 0 || !spec.Pure || spec.Unsafe || spec.MaxArena != "64KiB" {
		t.Fatalf("unexpected dep_a spec: %+v", spec)
	}
	m2, err := ParseManifest(m.Format())
	if err != nil || !m2.Dependencies["dep_a"].HasCaps || !m2.Dependencies["dep_a"].Pure {
		t.Fatalf("manifest Format round-trip lost dep policy: err=%v m2=%+v", err, m2)
	}

	// CompileProject must fail closed with KD4305 citing transitive blame dep_a -> dep_b.
	if _, _, err := CompileProject(appManifest, Options{Target: ir.TargetC23}); err == nil ||
		!strings.Contains(err.Error(), "KD4305") ||
		!strings.Contains(err.Error(), "dep_a -> dep_b") ||
		!strings.Contains(err.Error(), "/fs/secrets:ro") {
		t.Fatalf("expected KD4305 citing 'dep_a -> dep_b' and '/fs/secrets:ro', got %v", err)
	}
}

func TestMVSDiamondResolutionAndContentAddressedStore(t *testing.T) {
	reqs := []ModuleReq{
		{From: ModuleVersion{Path: "app", Version: "0.1.0"}, Require: ModuleVersion{Path: "b", Version: "1.0.0"}},
		{From: ModuleVersion{Path: "app", Version: "0.1.0"}, Require: ModuleVersion{Path: "c", Version: "1.0.0"}},
		{From: ModuleVersion{Path: "b", Version: "1.0.0"}, Require: ModuleVersion{Path: "d", Version: "1.2.0"}},
		{From: ModuleVersion{Path: "c", Version: "1.0.0"}, Require: ModuleVersion{Path: "d", Version: "1.4.0"}},
		{From: ModuleVersion{Path: "b", Version: "1.0.0"}, Require: ModuleVersion{Path: "d", Version: "1.4.0-rc1"}},
	}
	got, err := SelectMVS(reqs)
	if err != nil {
		t.Fatalf("SelectMVS: %v", err)
	}
	want := map[string]string{
		"app": "0.1.0",
		"b":   "1.0.0",
		"c":   "1.0.0",
		"d":   "1.4.0",
	}
	if len(got) != len(want) {
		t.Fatalf("SelectMVS len = %d, want %d (%+v)", len(got), len(want), got)
	}
	for _, mv := range got {
		if want[mv.Path] != mv.Version {
			t.Fatalf("SelectMVS[%s] = %s, want %s", mv.Path, mv.Version, want[mv.Path])
		}
	}

	// Content-addressed store deduplicates identical digests cleanly and rejects traversal.
	digest := HashBytes([]byte("same-module-bytes"))
	p1, err := ModCacheDir("/cache/kuda", "sha256:"+strings.ToUpper(digest))
	if err != nil {
		t.Fatalf("ModCacheDir(prefixed): %v", err)
	}
	p2, err := ModCacheDir("/cache/kuda", digest)
	if err != nil {
		t.Fatalf("ModCacheDir(raw): %v", err)
	}
	if p1 != p2 || !strings.Contains(p1, filepath.Join("sha256", digest[:2], digest)) {
		t.Fatalf("unexpected ModCacheDir paths: p1=%q p2=%q", p1, p2)
	}
	if _, err := ModCacheDir("/cache/kuda", "../evil"); err == nil {
		t.Fatalf("expected error on invalid merkle digest")
	}
}
