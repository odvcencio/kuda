package lint

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepoArchitectureWatchOutsPass(t *testing.T) {
	repoRoot := filepath.Join("..")
	rep, err := AuditRepoArchitecture(repoRoot)
	if err != nil {
		t.Fatalf("AuditRepoArchitecture(%s): %v", repoRoot, err)
	}
	t.Logf("AuditRepoArchitecture checked %d files: errors=%d warnings=%d passed=%v",
		rep.FilesChecked, rep.Errors, rep.Warnings, rep.Passed)
	if rep.FilesChecked < 20 {
		t.Fatalf("expected AuditRepoArchitecture to scan >= 20 repo files, got %d", rep.FilesChecked)
	}
	if !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		for _, f := range rep.Findings {
			t.Errorf("%s", f.String())
		}
		t.Fatalf("repository violated Watch-Out invariant(s): errors=%d warnings=%d", rep.Errors, rep.Warnings)
	}
}

func TestAuditDetectsPhase15MemfsAndStrayHookScripts(t *testing.T) {
	tmp := t.TempDir()
	abiDir := filepath.Join(tmp, "emit", "abi")
	if err := os.MkdirAll(abiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(abiDir, "bad.go"), []byte("package abi\nvar _ = \"memfs:/x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kudacDir := filepath.Join(tmp, "kudac")
	if err := os.MkdirAll(kudacDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kudacDir, "bad.kd"), []byte("pkg kudac\npub fn f() -> void {\n    memfs::open(\"/x\", 0);\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "build.rs"), []byte("fn main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "postinstall.sh"), []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := AuditRepoArchitecture(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || !hasCode(rep, "KD7003") || !hasCode(rep, "KD4306") {
		t.Fatalf("expected KD7003 + KD4306 findings, got %+v", rep)
	}
	memfsCount := 0
	hookCount := 0
	for _, f := range rep.Findings {
		if f.Code == "KD7003" {
			memfsCount++
		}
		if f.Code == "KD4306" {
			hookCount++
		}
	}
	if memfsCount != 2 {
		t.Fatalf("expected 2 KD7003 findings (emit/abi + kudac), got %+v", rep.Findings)
	}
	if hookCount != 2 {
		t.Fatalf("expected 2 KD4306 findings (build.rs + postinstall.sh), got %+v", rep.Findings)
	}
}
