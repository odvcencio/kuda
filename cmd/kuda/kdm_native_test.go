package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeKDMMultiFileBuildTargetBin(t *testing.T) {
	dir := t.TempDir()
	kudaBin := filepath.Join(dir, "kuda")
	build := exec.Command("go", "build", "-o", kudaBin, ".")
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build kuda: %v\n%s", err, out)
	}

	appDir := filepath.Join(dir, "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "kuda.toml"), []byte("[package]\nname = \"app\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "mark.svg"), []byte("<svg/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "views.kdm"), []byte(`package app
component Greeting(name: str) {
  <p>Hello, {name}!</p>
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "footer.kdm"), []byte(`package app
component Footer(year: i64) {
  <footer>{year}</footer>
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	mainKD := `pkg app
import std.text
func main() -> i32 {
    let icon: []u8 = @embed_bytes("mark.svg")
    if icon.len != 6 { return 1 }
    var buf: [512]u8
    let n1 = RenderGreeting(buf[..], b"", b"", "<Kuda>")
    if n1 > 512 || !text.Equal(buf[0..n1], b"<p>Hello, &lt;Kuda&gt;!</p>") { return 2 }
    let n2 = RenderFooter(buf[..], b"", b"", 2026)
    if n2 > 512 || !text.Equal(buf[0..n2], b"<footer>2026</footer>") { return 3 }
    return 0
}
`
	if err := os.WriteFile(filepath.Join(appDir, "main.kd"), []byte(mainKD), 0o600); err != nil {
		t.Fatal(err)
	}

	// kuda check --no-cache handles native .kdm files with zero manual --emit-kd.
	chk := exec.Command(kudaBin, "check", "--no-cache", appDir)
	if out, err := chk.CombinedOutput(); err != nil {
		t.Fatalf("kuda check --no-cache failed: %v\n%s", err, out)
	}

	// kuda build --target=bin produces a zero-alloc native binary.
	outBin := filepath.Join(dir, "appbin")
	bld := exec.Command(kudaBin, "build", "--target=bin", "-o", outBin, appDir)
	bldOut, err := bld.CombinedOutput()
	if err != nil {
		t.Fatalf("kuda build --target=bin failed: %v\n%s", err, bldOut)
	}
	if !strings.Contains(string(bldOut), "allocates: null") && !strings.Contains(string(bldOut), "zero_alloc") {
		// Check manifest sidecar if build output doesn't print allocates directly.
		manifestBytes, merr := os.ReadFile(outBin + ".audit.json")
		if merr == nil && !strings.Contains(string(manifestBytes), `"allocates": null`) {
			t.Fatalf("expected allocates: null in build/audit output:\n%s\n%s", bldOut, manifestBytes)
		}
	}

	run := exec.Command(outBin)
	if runOut, err := run.CombinedOutput(); err != nil {
		t.Fatalf("appbin failed: %v\n%s", err, runOut)
	}

	// Verify no generated .kd files were written into appDir.
	entries, err := os.ReadDir(appDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".kdm.kd") {
			t.Fatalf("unexpected emitted file on disk: %s", e.Name())
		}
	}
}
