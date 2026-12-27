package k8s

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/pkg"
)

func TestEmitPureServiceStrictLeastPrivilege(t *testing.T) {
	mod := ir.NewModule("pure_svc")
	mod.Funcs = []*ir.Func{
		{
			Name:  "main",
			Pub:   true,
			Attrs: []string{"budget(arena=67108864,threads=2,disk_write=0)"},
		},
	}
	rec := &ir.Receipt{
		Version: ir.ReceiptVersion,
		Module:  "pure_svc",
		Target:  "bin",
	}
	lock := &pkg.Lockfile{
		Version:         pkg.LockfileVersion,
		CompilerVersion: pkg.CompilerVersion,
		StdlibDigest:    "abc123",
		Packages: []pkg.LockedPackage{
			{Name: "pure_svc", Version: "0.7.0", Path: "."},
		},
	}

	b1, err := EmitFromModule(mod, rec, lock, Options{
		Name:  "pure_svc",
		Image: "ghcr.io/odvcencio/pure-svc:v0.7.0",
	})
	if err != nil {
		t.Fatalf("EmitFromModule: %v", err)
	}
	// Byte-for-byte determinism check.
	b2, err := EmitFromModule(mod, rec, lock, Options{
		Name:  "pure_svc",
		Image: "ghcr.io/odvcencio/pure-svc:v0.7.0",
	})
	if err != nil {
		t.Fatalf("second EmitFromModule: %v", err)
	}
	if b1.SHA256 != b2.SHA256 || !bytes.Equal(b1.YAML, b2.YAML) {
		t.Fatalf("non-deterministic manifest output: sha1=%s sha2=%s", b1.SHA256, b2.SHA256)
	}

	ps := b1.PolicySummary
	if !ps.ReadOnlyRootFS || !ps.DenyAllNet || ps.AutomountSAToken || ps.MemoryLimitMiB != 64 || ps.CPUThreads != 2 || ps.DiskWriteLimitMiB != 0 {
		t.Fatalf("unexpected PolicySummary: %+v", ps)
	}
	if ps.LockDigest == "" || ps.ReceiptDigest == "" {
		t.Fatalf("expected non-empty provenance digests: %+v", ps)
	}
	wantRes := []string{"ServiceAccount", "Deployment", "NetworkPolicy"}
	if !reflect.DeepEqual(b1.Resources, wantRes) {
		t.Fatalf("Resources = %v, want %v", b1.Resources, wantRes)
	}

	yml := string(b1.YAML)
	for _, want := range []string{
		"kind: ServiceAccount",
		"automountServiceAccountToken: false",
		"kind: Deployment",
		"readOnlyRootFilesystem: true",
		"allowPrivilegeEscalation: false",
		"runAsNonRoot: true",
		`memory: "64Mi"`,
		`cpu: "2"`,
		"kind: NetworkPolicy",
		"ingress: []",
		"egress: []",
		"kuda.m31labs.dev/receipt-sha256:",
		"kuda.m31labs.dev/lock-sha256:",
		`kuda.m31labs.dev/unsafe-count: "0"`,
	} {
		if !strings.Contains(yml, want) {
			t.Fatalf("manifest missing %q:\n%s", want, yml)
		}
	}
}

func TestEmitCellPoolNetworkedAndUnsafeFailClosed(t *testing.T) {
	mod := ir.NewModule("api_gw")
	mod.Funcs = []*ir.Func{
		{
			Name: "serve",
			Pub:  true,
			Uses: []ir.UsesRow{
				{Path: "/net/http", Mode: ir.CapRW},
				{Path: "/db/app", Mode: ir.CapRW},
			},
			Attrs: []string{"budget(arena=33554432,threads=4,disk_write=10485760)"},
		},
	}

	bundle, err := EmitFromModule(mod, nil, nil, Options{
		Name:         "api_gw",
		Namespace:    "prod",
		RuntimeClass: "cells",
		EmitCellPool: true,
		ExposePort:   8080,
	})
	if err != nil {
		t.Fatalf("EmitFromModule(CellPool): %v", err)
	}
	wantRes := []string{"ServiceAccount", "CellPool", "NetworkPolicy", "Service"}
	if !reflect.DeepEqual(bundle.Resources, wantRes) {
		t.Fatalf("Resources = %v, want %v", bundle.Resources, wantRes)
	}
	ps := bundle.PolicySummary
	if ps.DenyAllNet || !ps.ReadOnlyRootFS || !reflect.DeepEqual(ps.AllowedNetCaps, []string{"/net/http:rw"}) || ps.MemoryLimitMiB != 32 || ps.DiskWriteLimitMiB != 10 {
		t.Fatalf("unexpected CellPool PolicySummary: %+v", ps)
	}
	yml := string(bundle.YAML)
	for _, want := range []string{
		"apiVersion: cells.m31labs.dev/v1alpha1",
		"kind: CellPool",
		"runtimeClassName: cells",
		"namespace: prod",
		"port: 8080",
		`kuda.m31labs.dev/allowed-net-caps: "/net/http:rw"`,
		"kind: Service",
	} {
		if !strings.Contains(yml, want) {
			t.Fatalf("CellPool manifest missing %q:\n%s", want, yml)
		}
	}

	// /unsafe/raw:rw MUST fail closed unless AllowUnsafe == true.
	unsafeMod := ir.NewModule("ffi_worker")
	unsafeMod.Funcs = []*ir.Func{
		{
			Name: "call_c",
			Pub:  true,
			Uses: []ir.UsesRow{{Path: "/unsafe/raw", Mode: ir.CapRW}},
		},
	}
	if _, err := EmitFromModule(unsafeMod, nil, nil, Options{}); err == nil || !strings.Contains(err.Error(), "KD4306") {
		t.Fatalf("expected KD4306 fail-closed error on /unsafe/raw:rw, got %v", err)
	}
	allowed, err := EmitFromModule(unsafeMod, nil, nil, Options{AllowUnsafe: true})
	if err != nil {
		t.Fatalf("expected AllowUnsafe=true to succeed, got %v", err)
	}
	if !reflect.DeepEqual(allowed.PolicySummary.UnsafeRows, []string{"/unsafe/raw:rw"}) || !strings.Contains(string(allowed.YAML), `kuda.m31labs.dev/unsafe-count: "1"`) {
		t.Fatalf("unexpected unsafe policy summary/yaml: %+v\n%s", allowed.PolicySummary, allowed.YAML)
	}

	// Repo Watch-Out architecture audit must stay green.
	rep, err := lint.AuditRepoArchitecture(filepath.Join(".."))
	if err != nil {
		t.Fatalf("AuditRepoArchitecture: %v", err)
	}
	if !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		t.Fatalf("AuditRepoArchitecture failed: %+v", rep.Findings)
	}
}

func TestEmitRejectsInjectionAndInvalidOptions(t *testing.T) {
	mod := ir.NewModule("safe_svc")
	mod.Funcs = []*ir.Func{{Name: "main", Pub: true}}

	// 1. RuntimeClass YAML injection & non-RFC-1123 values must be rejected.
	for _, badRC := range []string{
		"cells\n      hostNetwork: true\n      hostPID: true",
		"cells ",
		"Cells",
		"-cells",
		"cells-",
		"cells..v1",
		"cells/v1",
		strings.Repeat("a", 254),
	} {
		if _, err := EmitFromModule(mod, nil, nil, Options{RuntimeClass: badRC}); err == nil {
			t.Fatalf("expected error for invalid RuntimeClass %q, got nil", badRC)
		}
	}
	// Valid RFC 1123 subdomain is accepted.
	if b, err := EmitFromModule(mod, nil, nil, Options{RuntimeClass: "cells.m31labs-1"}); err != nil || !strings.Contains(string(b.YAML), "runtimeClassName: cells.m31labs-1") {
		t.Fatalf("expected valid RFC 1123 RuntimeClass to pass, err=%v", err)
	}

	// 2. Invalid ExposePort bounds must be rejected; 0 and 65535 pass.
	for _, badPort := range []int{-1, -8080, 65536, 99999} {
		if _, err := EmitFromModule(mod, nil, nil, Options{ExposePort: badPort}); err == nil {
			t.Fatalf("expected error for invalid ExposePort %d, got nil", badPort)
		}
	}
	if _, err := EmitFromModule(mod, nil, nil, Options{ExposePort: 65535}); err != nil {
		t.Fatalf("expected ExposePort 65535 to pass, got %v", err)
	}

	// 3. Negative Replicas must be rejected; 0 defaults to 1.
	for _, badRep := range []int{-1, -3} {
		if _, err := EmitFromModule(mod, nil, nil, Options{Replicas: badRep}); err == nil {
			t.Fatalf("expected error for negative Replicas %d, got nil", badRep)
		}
	}
	if b, err := EmitFromModule(mod, nil, nil, Options{Replicas: 0}); err != nil || !strings.Contains(string(b.YAML), "replicas: 1") {
		t.Fatalf("expected Replicas 0 to default to 1, err=%v", err)
	}

	// 4. ASCII control chars in Image must be rejected.
	for _, badImg := range []string{
		"ghcr.io/odvcencio/app:v1\nprivileged: true",
		"ghcr.io/odvcencio/app\x00:v1",
		"ghcr.io/odvcencio/app\r:v1",
		"ghcr.io/odvcencio/app\x7f:v1",
	} {
		if _, err := EmitFromModule(mod, nil, nil, Options{Image: badImg}); err == nil {
			t.Fatalf("expected error for image with control char %q, got nil", badImg)
		}
	}
}
