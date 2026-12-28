package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/ir"
)

func TestTargetBinAndExtensionInference(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "answer.kd")
	const code = `pkg answer
@export("answer")
func Answer() -> i32 { return 42; }
func main() -> i32 { return 0; }
`
	if err := os.WriteFile(src, []byte(code), 0o600); err != nil {
		t.Fatal(err)
	}

	// Reject removed legacy aliases.
	for _, bad := range []string{"c23", "c"} {
		if err := cmdBuild([]string{"--target=" + bad, "-o", filepath.Join(dir, "bad-"+bad), src}); err == nil {
			t.Fatalf("expected --target=%s to be rejected", bad)
		}
		if code, err := cmdRun([]string{"--target=" + bad, src}); err == nil || code != 2 {
			t.Fatalf("expected kuda run --target=%s to be rejected, got code=%d err=%v", bad, code, err)
		}
	}

	// Default build (no --target) produces target=bin receipt.
	defOut := filepath.Join(dir, "def_bin")
	if err := cmdBuild([]string{"-o", defOut, src}); err != nil {
		t.Fatalf("default build failed: %v", err)
	}
	raw, err := os.ReadFile(defOut + ".kdreceipt.json")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := ir.UnmarshalReceipt(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.Target, "bin") {
		t.Fatalf("default receipt target = %q, want bin prefix", rec.Target)
	}

	// Explicit --target=bin succeeds.
	binOut := filepath.Join(dir, "explicit_bin")
	if err := cmdBuild([]string{"--target=bin", "-o", binOut, src}); err != nil {
		t.Fatalf("--target=bin build failed: %v", err)
	}
	if _, err := os.Stat(binOut); err != nil {
		t.Fatal(err)
	}

	// -o *.wasm infers wasm32 without --target.
	wasmOut := filepath.Join(dir, "inferred.wasm")
	if err := cmdBuild([]string{"-o", wasmOut, src}); err != nil {
		t.Fatalf("inferred wasm32 build failed: %v", err)
	}
	wb, err := os.ReadFile(wasmOut)
	if err != nil {
		t.Fatal(err)
	}
	if len(wb) < 8 || string(wb[:4]) != "\x00asm" {
		t.Fatalf("inferred %s is not a wasm binary (len=%d)", wasmOut, len(wb))
	}

	// Multi-platform cross-build under --target=bin emits ELF, Mach-O, and PE.
	crossDir := filepath.Join(dir, "cross")
	if err := os.MkdirAll(crossDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cmdBuild([]string{
		"--target=bin",
		"--cc=native",
		"--platform=linux/amd64,darwin/arm64,windows/amd64",
		"-o", crossDir,
		src,
	}); err != nil {
		t.Fatalf("multi-platform cross-build failed: %v", err)
	}
	for _, tc := range []struct {
		name string
		kind string
	}{
		{"answer-linux-amd64", "elf"},
		{"answer-darwin-arm64", "macho"},
		{"answer-windows-amd64.exe", "pe"},
	} {
		data, err := os.ReadFile(filepath.Join(crossDir, tc.name))
		if err != nil {
			t.Fatalf("missing cross artifact %s: %v", tc.name, err)
		}
		audit, err := attest.AuditBinaryAuto(data)
		if err != nil {
			t.Fatalf("audit %s: %v", tc.name, err)
		}
		if !strings.Contains(audit.Kind, tc.kind) {
			t.Fatalf("cross artifact %s kind = %q, want %q", tc.name, audit.Kind, tc.kind)
		}
	}
}
