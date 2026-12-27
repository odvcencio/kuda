package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCmdMDPPAndDocHTML(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "kuda")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build kuda: %v\n%s", err, out)
	}

	goodMD := filepath.Join(dir, "good.md")
	const goodContent = "# Hello Kuda\n\n```kuda\npkg demo\nfunc Add(a: i32, b: i32) -> i32 { return a + b }\n```\n\n```kuda no_check\nintentionally broken (\n```\n"
	if err := os.WriteFile(goodMD, []byte(goodContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. kuda md render
	cmd := exec.Command(bin, "md", "render", "--heading-ids=true", "--unique-heading-ids", goodMD)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("kuda md render: %v", err)
	}
	if !strings.Contains(string(out), `<span class="tk-kw">func</span>`) {
		t.Fatalf("expected Kuda tk-kw highlight in md render:\n%s", out)
	}

	// 2. kuda md fmt --check / stdout
	cmdFmt := exec.Command(bin, "md", "fmt", "-")
	cmdFmt.Stdin = bytes.NewBufferString("# Title\n\nSome text.\n")
	if fmtOut, err := cmdFmt.Output(); err != nil || !strings.Contains(string(fmtOut), "# Title") {
		t.Fatalf("kuda md fmt: err=%v out=%q", err, fmtOut)
	}

	// 3. kuda md lint --json
	cmdLint := exec.Command(bin, "md", "lint", "--json", goodMD)
	lintOut, err := cmdLint.Output()
	if err != nil {
		t.Fatalf("kuda md lint --json: %v", err)
	}
	var lintArr []map[string]any
	if err := json.Unmarshal(lintOut, &lintArr); err != nil {
		t.Fatalf("invalid lint json: %v\n%s", err, lintOut)
	}

	// 4. kuda md parse --json
	cmdParse := exec.Command(bin, "md", "parse", "--json", goodMD)
	parseOut, err := cmdParse.Output()
	if err != nil {
		t.Fatalf("kuda md parse --json: %v", err)
	}
	if !strings.Contains(string(parseOut), "CodeBlock") {
		t.Fatalf("expected CodeBlock in parse json:\n%s", parseOut)
	}

	// 5. kuda md check-examples (good passes, bad exits 1)
	if out, err := exec.Command(bin, "md", "check-examples", goodMD).CombinedOutput(); err != nil {
		t.Fatalf("check-examples good failed: %v\n%s", err, out)
	}
	badMD := filepath.Join(dir, "bad.md")
	if err := os.WriteFile(badMD, []byte("# Bad\n\n```kuda\nfunc broken( {\n```\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	badCmd := exec.Command(bin, "md", "check-examples", badMD)
	badOut, badErr := badCmd.CombinedOutput()
	if badErr == nil {
		t.Fatalf("expected check-examples bad to fail, got exit 0:\n%s", badOut)
	}
	if !strings.Contains(string(badOut), "bad.md:") {
		t.Fatalf("expected file:line diagnostic, got:\n%s", badOut)
	}

	// 6. kuda doc --format=html and --format=mdpp
	kdFile := filepath.Join(dir, "api.kd")
	if err := os.WriteFile(kdFile, []byte("pkg api\n// Adds two numbers.\nfunc Add(a: i32, b: i32) -> i32 { return a + b }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	docHTML, err := exec.Command(bin, "doc", "--format=html", kdFile).Output()
	if err != nil {
		t.Fatalf("kuda doc --format=html: %v", err)
	}
	if !strings.Contains(string(docHTML), `<span class="tk-kw">func</span>`) {
		t.Fatalf("expected highlighted Kuda in doc --format=html:\n%s", docHTML)
	}
	docMDPP, err := exec.Command(bin, "doc", "--format=mdpp", kdFile).Output()
	if err != nil || !strings.Contains(string(docMDPP), "Add") {
		t.Fatalf("kuda doc --format=mdpp: err=%v out=%s", err, docMDPP)
	}
}
