package lint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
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
	if err := os.WriteFile(filepath.Join(kudacDir, "bad.kd"), []byte("pkg kudac\npub func f() -> void {\n    memfs.open(\"/x\", 0);\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "build.rs"), []byte("func main() {}\n"), 0o644); err != nil {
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

func TestWave18WatchOutAndElseBranchFixes(t *testing.T) {
	// 1. KD7004: combined mount + entry depth 4 must fail, and non-7-verb mode must fail.
	badCap := `pkg cap4
pub cap TooDeep at "/a/b" {
    file "c/d": ro u32,
}
`
	repCap, err := LintKDSource("cap4.kd", []byte(badCap), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if repCap.Passed || !hasCode(repCap, "KD7004") {
		t.Fatalf("expected KD7004 for combined depth 4, got %+v", repCap)
	}

	// 2. KD7001: constant path alias + FID alias + scene3d Go GPU loop.
	aliasGPU := `pkg gpu_alias
pub func loop_alias() -> i32 uses /gpu/buf:rw {
    let p: str = "/gpu/buf/0";
    let fd: Fid = plan9.open(p, 2);
    let fd2: Fid = fd;
    for i in 0..4 {
        plan9.write(fd2, "px");
    }
    plan9.clunk(fd);
    return 0;
}
`
	repGPU, err := LintKDSource("gpu_alias.kd", []byte(aliasGPU), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if repGPU.Passed || !hasCode(repGPU, "KD7001") {
		t.Fatalf("expected KD7001 through path+FID alias, got %+v", repGPU)
	}

	tmpRepo := t.TempDir()
	s3d := filepath.Join(tmpRepo, "scene3d")
	if err := os.MkdirAll(s3d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s3d, "bad_gpu.go"), []byte("package scene3d\nfunc f() { for i := 0; i < 4; i++ { p9.Write(\"/gpu/buf/0\") } }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repS3D, err := AuditRepoArchitecture(tmpRepo)
	if err != nil {
		t.Fatal(err)
	}
	if repS3D.Passed || !hasCode(repS3D, "KD7001") {
		t.Fatalf("expected KD7001 in scene3d/ Go GPU loop, got %+v", repS3D)
	}

	// 3. KD7002: mutually exclusive if/else (1 write each) passes; recursive DOM write fails; p9::write caught.
	branchMod := ir.NewModule("branch_dom")
	branchMod.Funcs = []*ir.Func{
		{
			Name:       "dispatch",
			ExportName: "dispatch",
			Pub:        true,
			Body: []ir.Stmt{
				&ir.If{
					Cond: &ir.ConstBool{Val: true},
					Then: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "p9::write", IsExtern: true}}},
					Else: []ir.Stmt{&ir.Eval{Expr: &ir.Call{FuncName: "plan9::write", IsExtern: true}}},
				},
			},
		},
	}
	if got := CheckIslandModuleDOMPatches("ok.kdm", &kdm.IslandArtifact{Name: "Ok", PatchPath: "/dom/ok/patches", Module: branchMod}); len(got) != 0 {
		t.Fatalf("mutually exclusive if/else single DOM writes should pass KD7002, got %+v", got)
	}

	recMod := ir.NewModule("rec_dom")
	recMod.Funcs = []*ir.Func{
		{
			Name:       "dispatch",
			ExportName: "dispatch",
			Pub:        true,
			Body: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "p9::write", IsExtern: true}},
				&ir.Eval{Expr: &ir.Call{FuncName: "dispatch"}},
			},
		},
	}
	if got := CheckIslandModuleDOMPatches("rec.kdm", &kdm.IslandArtifact{Name: "Rec", PatchPath: "/dom/rec/patches", Module: recMod}); len(got) != 1 || got[0].Code != "KD7002" {
		t.Fatalf("recursive DOM write must fail KD7002, got %+v", got)
	}

	// 4. KD7010: local read strictly inside else branch must NOT trigger unused-local.
	elseUse := `pkg else_use
pub func choose(flag: bool) -> i64 {
    let fallback: i64 = 42;
    if flag {
        return 1;
    } else {
        return fallback;
    }
}
`
	repElse, err := LintKDSource("else_use.kd", []byte(elseUse), Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if !repElse.Passed || hasCode(repElse, "KD7010") {
		t.Fatalf("expected fallback read in else branch to avoid KD7010, got %+v", repElse)
	}
}
