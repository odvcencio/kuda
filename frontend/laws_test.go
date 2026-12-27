package frontend

import (
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
)

func assertValidLean4CST(t *testing.T, label, src string) {
	t.Helper()
	lang := lean.Language()
	parser := gts.NewParser(lang)
	tree, err := parser.Parse([]byte(src))
	if err != nil {
		t.Fatalf("%s Lean4 parse error: %v\nsrc:\n%s", label, err, src)
	}
	defer tree.Release()
	root := tree.RootNode()
	if root == nil || root.HasError() || tree.ParseStoppedEarly() {
		sexpr := ""
		if root != nil {
			sexpr = root.SExpr(lang)
		}
		t.Fatalf("%s Lean4 CST error:\nsrc:\n%s\nCST:\n%s", label, src, sexpr)
	}
	sexpr := root.SExpr(lang)
	if strings.Contains(sexpr, "(ERROR") || strings.Contains(sexpr, "(MISSING") {
		t.Fatalf("%s Lean4 CST contains ERROR/MISSING:\nsrc:\n%s\nCST:\n%s", label, src, sexpr)
	}
}

func TestTraitLawsLean4Emission(t *testing.T) {
	const src = `
pkg laws_demo

@law("assoc", "combine(combine(a, b), c) == combine(a, combine(b, c))")
@law("ident", "combine(zero(), a) == a")
pub trait Monoid {
    func combine(self: &Self, other: &Self) -> i64;
}

pub struct Sum {
    pub v: i64,
}

@law("comm", "combine(a, b) == combine(b, a)")
impl Monoid for Sum {
    func combine(self: &Sum, other: &Sum) -> i64 {
        return self.v + other.v;
    }
}
`
	file, pdiags, err := Parse("laws_demo.kd", []byte(src))
	if err != nil || len(pdiags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, pdiags)
	}
	// Verify Check accepts @law cleanly with zero unknown-attribute diagnostics.
	if _, cdiags := Check(file); len(cdiags) > 0 {
		t.Fatalf("Check failed:\n%s", RenderDiagnostics([]byte(src), cdiags))
	}

	laws, err := ExtractTraitLaws(file)
	if err != nil {
		t.Fatalf("ExtractTraitLaws failed: %v", err)
	}
	// 2 on trait Monoid + 2 instantiated on Sum_Monoid + 1 extra @law("comm") on impl = 5.
	if len(laws) != 5 {
		t.Fatalf("expected 5 law obligations, got %d: %+v", len(laws), laws)
	}
	for _, ob := range laws {
		if !strings.Contains(ob.LeanTheorem, ":= by") || !strings.Contains(ob.LeanTheorem, "sorry") {
			t.Fatalf("expected Lean 4 theorem stub with := by sorry, got:\n%s", ob.LeanTheorem)
		}
		assertValidLean4CST(t, ob.TheoremName, ob.LeanTheorem)
	}
	t.Logf("Verified %d Lean 4 @law theorem obligations (0 CST errors)", len(laws))
}

func TestEquivKernelPositiveAndCounterexample(t *testing.T) {
	const okSrc = `
pkg equiv_ok

pub func mul7_ref(x: i64) -> i64 {
    return x * 7i64;
}

@equiv_to(mul7_ref)
pub func mul7_fast(x: i64) -> i64 {
    return (x << 3i64) - x;
}
`
	file, pdiags, err := Parse("equiv_ok.kd", []byte(okSrc))
	if err != nil || len(pdiags) > 0 {
		t.Fatalf("Parse okSrc failed: err=%v diags=%+v", err, pdiags)
	}
	mod, cdiags, err := Compile("equiv_ok.kd", []byte(okSrc))
	if err != nil || len(cdiags) > 0 {
		t.Fatalf("Compile okSrc failed: err=%v\n%s", err, RenderDiagnostics([]byte(okSrc), cdiags))
	}

	rep1, err := VerifyEquivKernels(file, mod, 0x123456789abcdef0)
	if err != nil {
		t.Fatalf("VerifyEquivKernels failed: %v", err)
	}
	rep2, err := VerifyEquivKernels(file, mod, 0x123456789abcdef0)
	if err != nil {
		t.Fatalf("VerifyEquivKernels rerun failed: %v", err)
	}
	if !rep1.Passed || rep1.Checked != 1 || !rep1.Results[0].Equivalent || rep1.Results[0].VectorsTested != 64 {
		t.Fatalf("expected equivalent 64-vector pass, got %+v", rep1)
	}
	if rep1.Results[0].EquivDigest != rep2.Results[0].EquivDigest || !strings.HasPrefix(rep1.Results[0].EquivDigest, "sha256:") {
		t.Fatalf("expected deterministic sha256 digest, got %q vs %q", rep1.Results[0].EquivDigest, rep2.Results[0].EquivDigest)
	}
	assertValidLean4CST(t, "mul7_fast_equiv_mul7_ref", rep1.Results[0].LeanTheorem)
	t.Logf("Verified @equiv_to pass: vectors=%d digest=%s", rep1.Results[0].VectorsTested, rep1.Results[0].EquivDigest)

	// Negative: subtly buggy fast kernel diverging at boundary x == 17.
	const badSrc = `
pkg equiv_bad

pub func mul7_ref(x: i64) -> i64 {
    return x * 7i64;
}

@equiv_to(mul7_ref)
pub func mul7_buggy(x: i64) -> i64 {
    if x == 17i64 {
        return 120i64;
    }
    return (x << 3i64) - x;
}
`
	badFile, _, err := Parse("equiv_bad.kd", []byte(badSrc))
	if err != nil {
		t.Fatalf("Parse badSrc failed: %v", err)
	}
	badMod, badDiags, err := Compile("equiv_bad.kd", []byte(badSrc))
	if err != nil || len(badDiags) > 0 {
		t.Fatalf("Compile badSrc failed: err=%v\n%s", err, RenderDiagnostics([]byte(badSrc), badDiags))
	}
	badRep, err := VerifyEquivKernels(badFile, badMod, 42)
	if err != nil {
		t.Fatalf("VerifyEquivKernels(bad) error: %v", err)
	}
	if badRep.Passed || badRep.Results[0].Equivalent || badRep.Results[0].Counterex == nil {
		t.Fatalf("expected counterexample failure on buggy kernel, got %+v", badRep)
	}
	cx := badRep.Results[0].Counterex
	if cx.Args[0] != "17" || cx.FastResult != "120" || cx.RefResult != "119" {
		t.Fatalf("unexpected counterexample: %+v", cx)
	}
	t.Logf("Caught buggy @equiv_to kernel at vec=%d args=%v fast=%s ref=%s", cx.VectorIndex, cx.Args, cx.FastResult, cx.RefResult)
}
