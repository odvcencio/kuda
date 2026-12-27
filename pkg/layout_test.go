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

func mkpkg(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
}

func TestFlatMultiFilePackageAndTestFileFiltering(t *testing.T) {
	root := t.TempDir()
	mkpkg(t, root, map[string]string{
		DefaultManifestFile: "[package]\nname = \"flatapp\"\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n",
		"helper.kd": `pkg flatapp

func secret_bias() -> i64 {
    return 12
}
`,
		"main.kd": `pkg flatapp

func Compute() -> i64 {
    return 30 + secret_bias()
}

func main() -> i32 {
    if Compute() == 42 {
        return 0
    }
    return 1
}
`,
		"main_test.kd": `pkg flatapp

func TestComputeSentinel() -> i64 {
    return Compute() + 1000
}
`,
	})

	modProd, projProd, err := CompilePackage(root, Options{DisableCache: true})
	if err != nil {
		t.Fatalf("prod CompilePackage failed: %v", err)
	}
	if len(projProd.Packages[0].Files) != 2 {
		t.Fatalf("expected 2 prod files (skipping *_test.kd), got %v", projProd.Packages[0].Files)
	}
	for _, fn := range modProd.Funcs {
		if fn.Name == "TestComputeSentinel" {
			t.Fatalf("*_test.kd function leaked into production build")
		}
	}

	modTest, projTest, err := CompilePackage(root, Options{DisableCache: true, IncludeTests: true})
	if err != nil {
		t.Fatalf("test CompilePackage failed: %v", err)
	}
	if len(projTest.Packages[0].Files) != 3 {
		t.Fatalf("expected 3 files with IncludeTests: true, got %v", projTest.Packages[0].Files)
	}
	foundSentinel := false
	for _, fn := range modTest.Funcs {
		if fn.Name == "TestComputeSentinel" {
			foundSentinel = true
		}
	}
	if !foundSentinel {
		t.Fatalf("expected TestComputeSentinel when IncludeTests: true")
	}
}

func TestSubpkgWalkUpAndSymbolIsolation(t *testing.T) {
	root := t.TempDir()
	mkpkg(t, root, map[string]string{
		DefaultManifestFile: "[package]\nname = \"myapp\"\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n",
	})
	mkpkg(t, filepath.Join(root, "storage"), map[string]string{
		"storage.kd": `pkg storage

struct Header {
    magic: u64
    pages: u64
}

func internalSeed() -> u64 {
    return 10
}

func Open(pages: u64) -> Header {
    return Header.{ magic: internalSeed(), pages: pages }
}
`,
	})
	mkpkg(t, filepath.Join(root, "raft"), map[string]string{
		"raft.kd": `pkg raft

struct Header {
    term: u64
    index: u64
}

func internalSeed() -> u64 {
    return 30
}

func Open(index: u64) -> Header {
    return Header.{ term: internalSeed(), index: index }
}
`,
	})
	appDir := filepath.Join(root, "cmd", "app")
	mkpkg(t, appDir, map[string]string{
		"main.kd": `pkg main

import myapp.storage
import myapp.raft

func main() -> i32 {
    let sh: storage.Header = storage.Open(2)
    let rh: raft.Header = raft.Open(0)
    let total: u64 = sh.magic + sh.pages + rh.term + rh.index
    if total == 42 {
        println("ISOLATION_OK={total}")
        return 0
    }
    return 1
}
`,
	})

	mod, proj, err := CompilePackage(appDir, Options{Target: ir.TargetC23, DisableCache: true})
	if err != nil {
		t.Fatalf("CompilePackage(cmd/app) failed: %v", err)
	}
	if proj.RootDir != root {
		t.Fatalf("expected module root %q, got %q", root, proj.RootDir)
	}
	if proj.EntryPackage != "myapp.cmd.app" {
		t.Fatalf("expected entry package myapp.cmd.app, got %q", proj.EntryPackage)
	}

	ftlcPath, ferr := c23.FindFTLC()
	if ferr != nil {
		t.Skipf("ftlc not found: %v", ferr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	res, err := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "myapp_app"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "ISOLATION_OK=42") {
		t.Fatalf("unexpected stdout=%q stderr=%q exit=%d", res.Stdout, res.Stderr, res.ExitCode)
	}
}

func TestInternalVisibilityKD5004(t *testing.T) {
	root := t.TempDir()
	mkpkg(t, root, map[string]string{
		DefaultManifestFile: "[package]\nname = \"myapp\"\nversion = \"0.1.0\"\n",
	})
	mkpkg(t, filepath.Join(root, "storage", "internal", "codec"), map[string]string{
		"codec.kd": "pkg codec\n\nfunc Encode(x: i64) -> i64 {\n    return x * 2\n}\n",
	})
	mkpkg(t, filepath.Join(root, "storage", "wal"), map[string]string{
		"wal.kd": "pkg wal\n\nimport myapp.storage.internal.codec\n\nfunc WriteVal(x: i64) -> i64 {\n    return codec.Encode(x)\n}\n",
	})
	mkpkg(t, filepath.Join(root, "raft"), map[string]string{
		"raft.kd": "pkg raft\n\nimport myapp.storage.internal.codec\n\nfunc Bad(x: i64) -> i64 {\n    return codec.Encode(x)\n}\n",
	})
	// Allowed: sibling subtree myapp.storage.wal imports myapp.storage.internal.codec.
	if _, _, err := CompilePackage(filepath.Join(root, "storage", "wal"), Options{Target: ir.TargetC23, DisableCache: true}); err != nil {
		t.Fatalf("expected sibling under myapp.storage to import internal codec, got %v", err)
	}
	// Rejected: outsider myapp.raft imports myapp.storage.internal.codec -> KD5004.
	if _, _, err := CompilePackage(filepath.Join(root, "raft"), Options{Target: ir.TargetC23, DisableCache: true}); err == nil || !strings.Contains(err.Error(), "KD5004") {
		t.Fatalf("expected KD5004 for outsider importing internal pkg, got %v", err)
	}

	// Also verify KD5004 triggers even when an allowed package already loaded the internal pkg first.
	mkpkg(t, filepath.Join(root, "cmd", "mixed"), map[string]string{
		"main.kd": "pkg main\n\nimport myapp.storage.wal\nimport myapp.storage.internal.codec\n\nfunc main() -> i32 {\n    let _a = wal.WriteVal(1)\n    let _b = codec.Encode(2)\n    return 0\n}\n",
	})
	if _, _, err := CompilePackage(filepath.Join(root, "cmd", "mixed"), Options{Target: ir.TargetC23, DisableCache: true}); err == nil || !strings.Contains(err.Error(), "KD5004") {
		t.Fatalf("expected KD5004 even after internal pkg visited via allowed importer, got %v", err)
	}
}

func TestMixedPkgKD5005RelativeImportKD5003AndCapitalizationVisibility(t *testing.T) {
	// (e) Mixed pkg declarations in one directory -> KD5005.
	mixed := t.TempDir()
	mkpkg(t, mixed, map[string]string{
		DefaultManifestFile: "[package]\nname = \"mix\"\n",
		"a.kd":              "pkg alpha\nfunc One() -> i32 { return 1 }\n",
		"b.kd":              "pkg beta\nfunc Two() -> i32 { return 2 }\n",
	})
	if _, err := LoadProject(mixed); err == nil || !strings.Contains(err.Error(), "KD5005") {
		t.Fatalf("expected KD5005 mixed package error, got %v", err)
	}

	// (f) Quoted relative import "../foo" -> KD5003.
	relRoot := t.TempDir()
	mkpkg(t, filepath.Join(relRoot, "foo"), map[string]string{
		"foo.kd": "pkg foo\nfunc Ok() -> i32 { return 0 }\n",
	})
	mkpkg(t, filepath.Join(relRoot, "app"), map[string]string{
		DefaultManifestFile: "[package]\nname = \"relapp\"\n",
		"main.kd":           "pkg relapp\nimport \"../foo\"\nfunc main() -> i32 { return 0 }\n",
	})
	if _, err := LoadProject(filepath.Join(relRoot, "app")); err == nil || !strings.Contains(err.Error(), "KD5003") {
		t.Fatalf("expected KD5003 for quoted relative import, got %v", err)
	}

	// (g) Lowercase package-private symbol fails closed across packages; uppercase succeeds.
	visRoot := t.TempDir()
	mkpkg(t, visRoot, map[string]string{
		DefaultManifestFile: "[package]\nname = \"visapp\"\n",
	})
	mkpkg(t, filepath.Join(visRoot, "secret"), map[string]string{
		"secret.kd": "pkg secret\nfunc hidden() -> i64 { return 7 }\nfunc Exported() -> i64 { return hidden() }\n",
	})
	mkpkg(t, filepath.Join(visRoot, "cmd", "bad"), map[string]string{
		"main.kd": "pkg main\nimport visapp.secret\nfunc main() -> i32 {\n    let _x = secret.hidden()\n    return 0\n}\n",
	})
	if _, _, err := CompilePackage(filepath.Join(visRoot, "cmd", "bad"), Options{Target: ir.TargetC23, DisableCache: true}); err == nil || !strings.Contains(err.Error(), "unexported") {
		t.Fatalf("expected unexported symbol error for lowercase cross-pkg call, got %v", err)
	}
	mkpkg(t, filepath.Join(visRoot, "cmd", "good"), map[string]string{
		"main.kd": "pkg main\nimport visapp.secret\nfunc main() -> i32 {\n    let x = secret.Exported()\n    if x == 7 { return 0 }\n    return 1\n}\n",
	})
	if _, _, err := CompilePackage(filepath.Join(visRoot, "cmd", "good"), Options{Target: ir.TargetC23, DisableCache: true}); err != nil {
		t.Fatalf("expected capitalized cross-pkg symbol Exported() to succeed, got %v", err)
	}
}

func TestSymlinkInternalBypassKD5004AndRootEscapeKD5003(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "mod")
	outside := filepath.Join(base, "outside")
	mkpkg(t, root, map[string]string{
		DefaultManifestFile: "[package]\nname = \"myapp\"\nversion = \"0.1.0\"\n",
	})
	mkpkg(t, filepath.Join(root, "storage", "internal", "codec"), map[string]string{
		"codec.kd": "pkg codec\n\nfunc Encode(x: i64) -> i64 {\n    return x * 2\n}\n",
	})
	mkpkg(t, outside, map[string]string{
		"escape.kd": "pkg escape\n\nfunc Leak() -> i64 {\n    return 99\n}\n",
	})

	// 1. Symlink <root>/pubalias -> <root>/storage/internal/codec must still fail closed with KD5004.
	if err := os.Symlink(filepath.Join(root, "storage", "internal", "codec"), filepath.Join(root, "pubalias")); err != nil {
		t.Fatalf("symlink pubalias: %v", err)
	}
	mkpkg(t, filepath.Join(root, "raft"), map[string]string{
		"raft.kd": "pkg raft\n\nimport myapp.pubalias\n\nfunc Bad(x: i64) -> i64 {\n    return pubalias.Encode(x)\n}\n",
	})
	if _, _, err := CompilePackage(filepath.Join(root, "raft"), Options{Target: ir.TargetC23, DisableCache: true}); err == nil || !strings.Contains(err.Error(), "KD5004") {
		t.Fatalf("INTERNAL_SYMLINK_BYPASS: expected KD5004, got %v", err)
	}

	// 2. Symlink <root>/escape -> <outside> must fail closed with KD5003 (escapes module root).
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}
	mkpkg(t, filepath.Join(root, "cmd", "esc"), map[string]string{
		"main.kd": "pkg main\n\nimport myapp.escape\n\nfunc main() -> i32 {\n    let _v = escape.Leak()\n    return 0\n}\n",
	})
	if _, _, err := CompilePackage(filepath.Join(root, "cmd", "esc"), Options{Target: ir.TargetC23, DisableCache: true}); err == nil || !strings.Contains(err.Error(), "KD5003") {
		t.Fatalf("ROOT_SYMLINK_ESCAPE: expected KD5003, got %v", err)
	}
}
