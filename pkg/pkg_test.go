package pkg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
)

func TestManifestParseFormatAndCapabilities(t *testing.T) {
	raw := `
# Kuda project manifest
[package]
name = "demo_app"
version = "0.2.0"
edition = "2026"
src_dir = "src"

[dependencies]
mathlib = { path = "../mathlib", version = "0.1.0" }
util = "../util"

[capabilities]
allow = [
    "/fs/workspace:rw",
    "/clock:ro",
]

[targets]
enabled = ["bin", "wasm32", "gopkg"]
`
	m, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if m.Package.Name != "demo_app" || m.Package.Version != "0.2.0" || m.Package.SrcDir != "src" {
		t.Fatalf("unexpected package meta: %+v", m.Package)
	}
	if m.Dependencies["mathlib"].Path != "../mathlib" || m.Dependencies["util"].Path != "../util" {
		t.Fatalf("unexpected deps: %+v", m.Dependencies)
	}
	if len(m.Capabilities) != 2 || len(m.Targets) != 3 {
		t.Fatalf("unexpected caps/targets: %+v / %+v", m.Capabilities, m.Targets)
	}

	// Canonical round-trip hash stability.
	m2, err := ParseManifest(m.Format())
	if err != nil {
		t.Fatalf("re-parse formatted manifest: %v", err)
	}
	if m.Hash() != m2.Hash() {
		t.Fatalf("manifest hash mismatch after Format round-trip: %s != %s", m.Hash(), m2.Hash())
	}

	caps, err := m.ParsedCapabilities()
	if err != nil {
		t.Fatalf("ParsedCapabilities: %v", err)
	}
	if !ir.UsesSubsumes(caps, ir.UsesRow{Path: "/fs/workspace/data.bin", Mode: ir.CapRO}) {
		t.Fatalf("expected /fs/workspace:rw to subsume /fs/workspace/data.bin:ro")
	}

	// ValidateCapabilities flags unauthorized /net:rw access.
	mod := ir.NewModule("demo_app")
	mod.Funcs = []*ir.Func{{
		Name: "leak_net",
		Pub:  true,
		Uses: []ir.UsesRow{{Path: "/net/raw", Mode: ir.CapRW}},
	}}
	errs := ValidateCapabilities(mod, m)
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "KD4202") {
		t.Fatalf("expected KD4202 capability violation, got %v", errs)
	}
}

func TestMultiFileProjectStdlibDepsCacheAndC23Run(t *testing.T) {
	root := t.TempDir()
	mathDir := filepath.Join(root, "mathlib")
	appDir := filepath.Join(root, "app")
	if err := os.MkdirAll(mathDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(mathDir, "kuda.toml"), `[package]
name = "mathlib"
version = "0.1.0"
`)
	writeFile(t, filepath.Join(mathDir, "ops.kd"), `pkg mathlib

func DoubleI64(x: i64) -> i64 {
    return x * 2;
}
`)

	manifestPath := filepath.Join(appDir, "kuda.toml")
	writeFile(t, manifestPath, `[package]
name = "app"
version = "0.1.0"

[dependencies]
mathlib = { path = "../mathlib" }

[capabilities]
allow = ["/clock:ro"]

[targets]
enabled = ["bin"]
`)
	helpersPath := filepath.Join(appDir, "helpers.kd")
	writeFile(t, helpersPath, `pkg app
import std.core
import std.wire
import mathlib

func compute_score(x: i64) -> i64 {
    let doubled: i64 = mathlib.DoubleI64(x);
    return core.ClampI64(doubled, 0, 100);
}

func check_gsxm() -> bool {
    let hdr: wire.GsxmHeader = wire.GsxmHeader.{ opcode: 3, request_id: 1, payload_size: 16, status: 0, flags: 1 };
    return wire.GsxmHeaderValid(hdr);
}
`)
	writeFile(t, filepath.Join(appDir, "main.kd"), `pkg app
import std.wire

func main() -> i32 uses /clock:ro {
    let s: i64 = compute_score(21);
    if s == 42 && check_gsxm() && @sizeof(wire.GsxmHeader) == 24 {
        println("MULTIFILE_PKG_OK");
        return 0;
    }
    return 1;
}
`)

	// 1. Cold compile -> CacheHit == false
	mod1, proj1, err := CompileProject(manifestPath, Options{
		Target:              ir.TargetC23,
		EnforceCapabilities: true,
	})
	if err != nil {
		t.Fatalf("cold CompileProject failed: %v", err)
	}
	if proj1.CacheHit {
		t.Fatalf("expected cold build CacheHit=false")
	}
	if len(proj1.Order) < 4 {
		t.Fatalf("expected >=4 packages in topo order (std::core, std::wire, mathlib, app), got %v", proj1.Order)
	}

	// 2. Warm compile -> CacheHit == true
	mod2, proj2, err := CompileProject(manifestPath, Options{
		Target:              ir.TargetC23,
		EnforceCapabilities: true,
	})
	if err != nil {
		t.Fatalf("warm CompileProject failed: %v", err)
	}
	if !proj2.CacheHit {
		t.Fatalf("expected warm build CacheHit=true")
	}
	if mod1.SigDigest != mod2.SigDigest || mod1.BodyDigest != mod2.BodyDigest {
		t.Fatalf("cache digest mismatch: (%s,%s) vs (%s,%s)", mod1.SigDigest, mod1.BodyDigest, mod2.SigDigest, mod2.BodyDigest)
	}
	t.Logf("pkg cache: cold=%v warm=%v (order=%v, key=%s)", proj1.Elapsed, proj2.Elapsed, proj1.Order, proj2.CacheKey[:12])

	// 3. 1-byte source edit invalidates cache.
	writeFile(t, helpersPath, strings.Replace(mustRead(t, helpersPath), "100", "200", 1))
	mod3, proj3, err := CompileProject(manifestPath, Options{
		Target:              ir.TargetC23,
		EnforceCapabilities: true,
	})
	if err != nil {
		t.Fatalf("post-edit CompileProject failed: %v", err)
	}
	if proj3.CacheHit {
		t.Fatalf("expected cache miss after source edit")
	}
	if mod3.BodyDigest == mod1.BodyDigest {
		t.Fatalf("expected BodyDigest to change after source edit")
	}

	// 4. Execute merged multi-file ir.Module end-to-end via emit/c23 + ftlc -O3.
	ftlcPath, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, err := c23.Run(ctx, mod3, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "multifile_app"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run on multi-file module failed: %v", err)
	}
	if runRes.ExitCode != 0 || !strings.Contains(runRes.Stdout, "MULTIFILE_PKG_OK") {
		t.Fatalf("unexpected run result: exit=%d stdout=%q stderr=%q", runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
}

func TestImportCycleDetection(t *testing.T) {
	root := t.TempDir()
	aDir := filepath.Join(root, "alpha")
	bDir := filepath.Join(root, "beta")
	_ = os.MkdirAll(aDir, 0o755)
	_ = os.MkdirAll(bDir, 0o755)

	writeFile(t, filepath.Join(aDir, "kuda.toml"), `[package]
name = "alpha"
[dependencies]
beta = { path = "../beta" }
`)
	writeFile(t, filepath.Join(aDir, "a.kd"), "pkg alpha\nimport beta\nfunc Fa() -> i32 { return 1; }\n")

	writeFile(t, filepath.Join(bDir, "kuda.toml"), `[package]
name = "beta"
[dependencies]
alpha = { path = "../alpha" }
`)
	writeFile(t, filepath.Join(bDir, "b.kd"), "pkg beta\nimport alpha\nfunc Fb() -> i32 { return 2; }\n")

	_, err := LoadProject(aDir)
	if err == nil || !strings.Contains(err.Error(), "KD5001") {
		t.Fatalf("expected KD5001 import cycle error, got %v", err)
	}
	t.Logf("cycle diagnostic: %v", err)
}

func TestManifestCapabilityEnforcementFailure(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "kuda.toml"), `[package]
name = "restricted"
[capabilities]
allow = ["/clock:ro"]
`)
	writeFile(t, filepath.Join(dir, "main.kd"), `pkg restricted
func main() -> i32 uses /net/http:rw {
    return 0;
}
`)
	if _, _, err := CompilePackage(dir, Options{Target: ir.TargetC23, EnforceCapabilities: true}); err == nil || !strings.Contains(err.Error(), "KD4202") {
		t.Fatalf("expected KD4202 on cold build, got %v", err)
	}
	for i := 0; i < 2; i++ {
		_, project, err := CompilePackage(dir, Options{Target: ir.TargetC23})
		if err != nil || project.CacheHit != (i == 1) {
			t.Fatalf("expected unchecked cache warmup then hit, pass %d: %v", i, err)
		}
	}
	_, _, err := CompilePackage(dir, Options{Target: ir.TargetC23, EnforceCapabilities: true})
	if err == nil || !strings.Contains(err.Error(), "KD4202") {
		t.Fatalf("expected KD4202 capability enforcement error, got %v", err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}
