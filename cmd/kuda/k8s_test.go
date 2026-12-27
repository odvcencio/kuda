package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestK8sEmitCLI(t *testing.T) {
	bin := buildTestKudaBin(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()

	// 1. Pure service (`examples/hello_cell.kd`) -> deny-all NetworkPolicy + readOnlyRootFilesystem: true.
	outYAML, outErr, code := runKuda(t, bin, repoRoot, "k8s", "emit", "examples/hello_cell.kd")
	if code != 0 {
		t.Fatalf("k8s emit hello_cell failed: code=%d err=%s out=%s", code, outErr, outYAML)
	}
	for _, want := range []string{
		"kind: ServiceAccount",
		"automountServiceAccountToken: false",
		"kind: Deployment",
		"readOnlyRootFilesystem: true",
		"kind: NetworkPolicy",
		"ingress: []",
		"egress: []",
		"kuda.m31labs.dev/receipt-sha256:",
	} {
		if !strings.Contains(outYAML, want) {
			t.Fatalf("hello_cell manifest missing %q:\n%s", want, outYAML)
		}
	}

	// Deterministic output to --out file.
	manifestPath := filepath.Join(tmp, "hello.yaml")
	if o, e, c := runKuda(t, bin, repoRoot, "k8s", "emit", "--out", manifestPath, "examples/hello_cell.kd"); c != 0 {
		t.Fatalf("k8s emit --out failed: code=%d out=%s err=%s", c, o, e)
	}
	fileBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(fileBytes) != outYAML {
		t.Fatalf("--out YAML diverged from stdout YAML")
	}

	// 2. Networked CellPool service (`--runtime cells --cellpool --port 8080 --json`) + kuda.lock digest.
	netDir := filepath.Join(tmp, "net_svc")
	if err := os.MkdirAll(filepath.Join(netDir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(netDir, "kuda.toml"), []byte("[package]\nname = \"netapp\"\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	netSrc := `pkg netapp

@budget(arena = 64MiB, threads = 2)
pub func serve() -> i32 uses /net/http:rw {
    return 0;
}
`
	if err := os.WriteFile(filepath.Join(netDir, "src", "main.kd"), []byte(netSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, e, c := runKuda(t, bin, repoRoot, "lock", netDir); c != 0 {
		t.Fatalf("kuda lock net_svc failed: code=%d out=%s err=%s", c, o, e)
	}
	jOut, jErr, code := runKuda(t, bin, repoRoot, "k8s", "emit",
		"--name", "net-svc",
		"--namespace", "prod",
		"--image", "ghcr.io/odvcencio/net-svc:0.7.0",
		"--runtime", "cells",
		"--replicas", "3",
		"--cellpool",
		"--port", "8080",
		"--json",
		netDir,
	)
	if code != 0 {
		t.Fatalf("k8s emit networked CellPool failed: code=%d err=%s out=%s", code, jErr, jOut)
	}
	var doc k8sEmitJSON
	if err := json.Unmarshal([]byte(jOut), &doc); err != nil {
		t.Fatalf("unmarshal k8s emit JSON: %v\n%s", err, jOut)
	}
	if doc.SHA256 == "" || doc.PolicySummary.LockDigest == "" || doc.PolicySummary.ReceiptDigest == "" {
		t.Fatalf("expected non-empty digests, got %+v", doc.PolicySummary)
	}
	if doc.PolicySummary.DenyAllNet || !doc.PolicySummary.ReadOnlyRootFS || doc.PolicySummary.MemoryLimitMiB != 64 || doc.PolicySummary.CPUThreads != 2 {
		t.Fatalf("unexpected policy summary: %+v", doc.PolicySummary)
	}
	for _, wantRes := range []string{"ServiceAccount", "CellPool", "NetworkPolicy", "Service"} {
		if !slices.Contains(doc.Resources, wantRes) {
			t.Fatalf("missing resource %q in %v", wantRes, doc.Resources)
		}
	}
	for _, want := range []string{
		"apiVersion: cells.m31labs.dev/v1alpha1",
		"kind: CellPool",
		"runtimeClassName: cells",
		"namespace: prod",
		"replicas: 3",
		"containerPort: 8080",
		"kuda.m31labs.dev/lock-sha256:",
		"kuda.m31labs.dev/allowed-net-caps:",
	} {
		if !strings.Contains(doc.YAML, want) {
			t.Fatalf("CellPool YAML missing %q:\n%s", want, doc.YAML)
		}
	}

	// 3. `/unsafe/raw` fails closed with KD4306 unless `--allow-unsafe` is passed.
	unsafeFile := filepath.Join(tmp, "unsafe_svc.kd")
	unsafeSrc := `pkg unsafesvc

pub func poke() -> i32 uses /unsafe/raw:rw {
    return 0;
}
`
	if err := os.WriteFile(unsafeFile, []byte(unsafeSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	uOut, uErr, code := runKuda(t, bin, repoRoot, "k8s", "emit", unsafeFile)
	if code == 0 || !strings.Contains(uErr, "KD4306") {
		t.Fatalf("expected KD4306 rejection for /unsafe/raw, got code=%d out=%s err=%s", code, uOut, uErr)
	}
	uaOut, uaErr, code := runKuda(t, bin, repoRoot, "k8s", "emit", "--allow-unsafe", unsafeFile)
	if code != 0 || !strings.Contains(uaOut, `kuda.m31labs.dev/unsafe-count: "1"`) {
		t.Fatalf("expected --allow-unsafe override to succeed, got code=%d out=%s err=%s", code, uaOut, uaErr)
	}
}
