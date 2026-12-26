package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
)

func hasCode(rep *Report, code string) bool {
	for _, f := range rep.Findings {
		if f.Code == code {
			return true
		}
	}
	return false
}

func TestKD7001CoarseGPUBoundary(t *testing.T) {
	bad := `pkg gpu_bad
pub fn per_pixel() -> i32 uses /gpu/buf:rw {
    let fd: Fid = plan9::open("/gpu/buf/0", 2);
    for i in 0..16 {
        plan9::write(fd, "px");
    }
    plan9::clunk(fd);
    return 0;
}
`
	rep, err := LintKDSource("gpu_bad.kd", []byte(bad), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || !hasCode(rep, "KD7001") {
		t.Fatalf("expected KD7001 failure, got %+v", rep)
	}

	good := `pkg gpu_good
pub fn submit_batch() -> i32 uses /gpu/buf:rw {
    let fd: Fid = plan9::open("/gpu/buf/0", 2);
    let mut sum: i64 = 0;
    for i in 0..16 {
        sum += i;
    }
    plan9::write(fd, "batch");
    plan9::clunk(fd);
    return 0;
}
`
	repGood, err := LintKDSource("gpu_good.kd", []byte(good), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasCode(repGood, "KD7001") || !repGood.Passed {
		t.Fatalf("expected clean KD7001 check, got %+v", repGood)
	}
}

func TestKD7002CoarseKDMDOMPatches(t *testing.T) {
	// Real Checkout .kdm emits exactly 1 fused GSXM p9_write per handler.
	checkoutKDM := `package shop;
@island pub component Checkout() uses /dom/checkout:rw {
  signal count: i64 = 0;
  @invariant(count >= 0)
  fn inc() { count = count + 1; }
  <div><span>{count}</span><button type="button" @click={inc}>+</button></div>
}
`
	repClean, err := LintKDMSource("checkout.kdm", []byte(checkoutKDM), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasCode(repClean, "KD7002") || !repClean.Passed {
		t.Fatalf("expected clean KD7002 on valid island, got %+v", repClean)
	}

	// Synthetic module emitting 2 p9_write calls in one exported handler MUST fail KD7002.
	mod := ir.NewModule("bad_island")
	mod.Funcs = []*ir.Func{
		{
			Name:       "emit_two",
			ExportName: "emit_two",
			Pub:        true,
			Body: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "p9_write", IsExtern: true}},
				&ir.Eval{Expr: &ir.Call{FuncName: "p9_write", IsExtern: true}},
			},
		},
	}
	findings := CheckIslandModuleDOMPatches("bad.kdm", &kdm.IslandArtifact{
		Name:      "Bad",
		PatchPath: "/dom/bad/patches",
		Module:    mod,
	})
	if len(findings) != 1 || findings[0].Code != "KD7002" {
		t.Fatalf("expected KD7002 on 2 p9_write calls, got %+v", findings)
	}

	// Synthetic module emitting p9_write inside a loop MUST fail KD7002.
	loopMod := ir.NewModule("loop_island")
	loopMod.Funcs = []*ir.Func{
		{
			Name:       "emit_loop",
			ExportName: "emit_loop",
			Pub:        true,
			Body: []ir.Stmt{
				&ir.ForRange{
					Start: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
					End:   &ir.ConstInt{Ty: ir.TyI64, Val: 4},
					Body: []ir.Stmt{
						&ir.Eval{Expr: &ir.Call{FuncName: "p9_write", IsExtern: true}},
					},
				},
			},
		},
	}
	loopFindings := CheckIslandModuleDOMPatches("loop.kdm", &kdm.IslandArtifact{
		Name:      "LoopBad",
		PatchPath: "/dom/loop/patches",
		Module:    loopMod,
	})
	if len(loopFindings) != 1 || loopFindings[0].Code != "KD7002" || !strings.Contains(loopFindings[0].Message, "loop") {
		t.Fatalf("expected KD7002 loop finding, got %+v", loopFindings)
	}
}

func TestKD7003NoMemfsInPureAlgo(t *testing.T) {
	bad := `pkg pure_bad
@grad
pub fn loss(x: f64) -> f64 {
    let fd: Fid = memfs::open("/scratch/tmp", 0);
    p9::clunk(fd);
    return x * x;
}
`
	rep, err := LintKDSource("pure_bad.kd", []byte(bad), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Passed || !hasCode(rep, "KD7003") {
		t.Fatalf("expected KD7003 on @grad memfs/p9 usage, got %+v", rep)
	}

	good := `pkg pure_good
@grad
pub fn loss(x: f64) -> f64 {
    return x * x;
}
test "uses memfs cleanly" {
    mount("memfs:/t", "/etc/cfg", 0);
    assert(true);
}
`
	repGood, err := LintKDSource("pure_good.kd", []byte(good), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasCode(repGood, "KD7003") || !repGood.Passed {
		t.Fatalf("expected clean KD7003 when memfs stays in test block, got %+v", repGood)
	}
}

func TestKD7004MinimalCapSchema(t *testing.T) {
	var entries strings.Builder
	for i := 0; i < 18; i++ {
		entries.WriteString("    file \"f" + string(rune('a'+(i%26))) + "\": ro u32,\n")
	}
	bad := "pkg cap_bad\npub cap TooBig at \"/a/b/c/d\" {\n" +
		"    file \"c1\": ctl u32,\n" +
		"    file \"c2\": ctl u32,\n" +
		entries.String() + "}\n"
	rep, err := LintKDSource("cap_bad.kd", []byte(bad), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, f := range rep.Findings {
		if f.Code == "KD7004" {
			count++
		}
	}
	if rep.Passed || count < 3 {
		t.Fatalf("expected >= 3 KD7004 findings (entries, depth, multi-ctl), got %+v", rep)
	}

	good := `pkg cap_good
pub cap SmallTree at "/gpu" {
    file "ctl": ctl u32,
    dir "buf": rw []u8,
    file "submit": wo []u8,
}
`
	repGood, err := LintKDSource("cap_good.kd", []byte(good), Options{CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasCode(repGood, "KD7004") || !repGood.Passed {
		t.Fatalf("expected clean KD7004, got %+v", repGood)
	}
}

func TestQualityRulesKD7010ToKD7014(t *testing.T) {
	src := `pkg quality_bad
import std::turboquant
pub fn demo(path: str) -> i64 uses /fs:wo {
    let unused_val: i64 = 42;
    let _ignored: i64 = 7;
    if false {
        return 1;
    }
    while false {
        return 2;
    }
    fs::write_file(path, "hi");
    return 0;
}
`
	rep, err := LintKDSource("quality_bad.kd", []byte(src), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"KD7010", "KD7011", "KD7012", "KD7014"} {
		if !hasCode(rep, want) {
			t.Fatalf("expected %s finding, got %+v", want, rep.Findings)
		}
	}
	// _ignored must NOT be reported as unused.
	for _, f := range rep.Findings {
		if f.Code == "KD7010" && strings.Contains(f.Message, "_ignored") {
			t.Fatalf("_ignored should not trigger KD7010: %+v", f)
		}
	}
	// Warnings fail Passed only under Strict.
	if !rep.Passed {
		t.Fatalf("warnings alone should pass when Strict=false, got %+v", rep)
	}
	repStrict, err := LintKDSource("quality_bad.kd", []byte(src), Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if repStrict.Passed {
		t.Fatalf("warnings must fail Passed when Strict=true, got %+v", repStrict)
	}

	// Clean counterpart.
	clean := `pkg quality_good
import std::turboquant
@budget(disk_write = 1MiB)
pub fn demo(path: str, buf: []mut f32) -> i64 uses /fs:wo {
    turboquant::fwht_inplace_f32(buf);
    let kept: i64 = 1;
    fs::write_file(path, "hi");
    return kept;
}
`
	repClean, err := LintKDSource("quality_good.kd", []byte(clean), Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if !repClean.Passed || len(repClean.Findings) != 0 {
		t.Fatalf("expected zero findings on clean .kd, got %+v", repClean)
	}

	// KD7013 on .kdm: unverified island warns; verified island is clean.
	unverifiedKDM := `package ui;
@island pub component Counter() uses /dom/counter:rw {
  signal count: i64 = 0;
  fn inc() { count = count + 1; }
  <div><span>{count}</span><button type="button" @click={inc}>+</button></div>
}
`
	repKDM, err := LintKDMSource("counter.kdm", []byte(unverifiedKDM), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !hasCode(repKDM, "KD7013") || !repKDM.Passed {
		t.Fatalf("expected KD7013 warning (non-fatal when Strict=false), got %+v", repKDM)
	}
	verifiedKDM := `package ui;
@island pub component Counter() uses /dom/counter:rw {
  signal count: i64 = 0;
  @invariant(count >= 0)
  fn inc() { count = count + 1; }
  <div><span>{count}</span><button type="button" @click={inc}>+</button></div>
}
`
	repKDMOk, err := LintKDMSource("counter_ok.kdm", []byte(verifiedKDM), Options{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if !repKDMOk.Passed || len(repKDMOk.Findings) != 0 {
		t.Fatalf("expected zero findings on verified .kdm island, got %+v", repKDMOk)
	}
}

func TestLintPathDir(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "a.kd"), []byte("pkg a\npub fn f() -> i64 { return 1; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "b.kdm"), []byte("package b;\npub component B() { <p>ok</p> }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := LintPath(tmp, Options{Strict: true, CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.FilesChecked != 2 || !rep.Passed || len(rep.Findings) != 0 {
		t.Fatalf("unexpected LintPath result: %+v", rep)
	}
}
