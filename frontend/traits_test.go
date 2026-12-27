package frontend

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestTraitsMonomorphizationSpecializeAndLiveC23(t *testing.T) {
	// Cross-module foreign impl (zero newtype wrappers!) imported lexically.
	const foreignImplSrc = `
pkg ext_impls
impl Scorable for i64 {
    func score(self: &i64) -> i64 {
        return *self * 2;
    }
}
`
	foreignFile, diags, err := Parse("ext_impls.kd", []byte(foreignImplSrc))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse foreignImplSrc failed: err=%v diags=%+v", err, diags)
	}

	const src = `
pkg trait_demo

pub trait Scorable {
    func score(self: &Self) -> i64;
    func bonus(self: &Self) -> i64 {
        return 1;
    }
}

pub trait Tag {
    func tag_id(self: &Self) -> i64;
}

impl<T> Tag for T {
    func tag_id(self: &T) -> i64 {
        return 1;
    }
}

pub struct Item {
    pub val: i64,
}

pub struct Vip {
    pub val: i64,
}

impl Scorable for Item {
    func score(self: &Item) -> i64 {
        return self.val + self.bonus();
    }
}

@specialize
impl Tag for Vip {
    func tag_id(self: &Vip) -> i64 {
        return 99;
    }
}

pub func score_of<T: Scorable>(x: &T) -> i64 {
    return x.score();
}

pub func tag_of<T: Tag>(x: &T) -> i64 {
    return x.tag_id();
}

pub func main() -> i32 {
    let it = Item.{ val: 40i64 };
    let v = Vip.{ val: 7i64 };
    let n: i64 = 5i64;
    let s1: i64 = score_of(&it);
    let s2: i64 = score_of(&n);
    let s3: i64 = it.score();
    let t1: i64 = tag_of(&it);
    let t2: i64 = tag_of(&v);
    if s1 == 41 && s2 == 10 && s3 == 41 && t1 == 1 && t2 == 99 {
        println("TRAITS_C23_OK");
        return 0;
    }
    return 1;
}
`
	file, diags, err := Parse("trait_demo.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}

	env, tdiags := CheckAndResolveTraitsWithImports(file, foreignFile.Impls)
	if len(tdiags) > 0 {
		t.Fatalf("CheckAndResolveTraitsWithImports failed:\n%s", RenderDiagnostics([]byte(src), tdiags))
	}

	monoFile, mdiags := MonomorphizeWithTraits(file, env)
	if len(mdiags) > 0 {
		t.Fatalf("MonomorphizeWithTraits failed:\n%s", RenderDiagnostics([]byte(src), mdiags))
	}

	// Verify zero-vtable concrete static witness functions and monomorphized calls exist.
	cf, cdiags := Check(monoFile)
	if len(cdiags) > 0 {
		t.Fatalf("Check(monoFile) failed:\n%s", RenderDiagnostics([]byte(src), cdiags))
	}
	mod, err := Lower(cf)
	if err != nil {
		t.Fatalf("Lower failed: %v", err)
	}
	for _, want := range []string{"Item__score", "Item__bonus", "i64__score", "Item__tag_id", "Vip__tag_id", "score_of__Item", "score_of__i64", "tag_of__Item", "tag_of__Vip"} {
		if mod.FuncByName(want) == nil {
			t.Fatalf("missing static witness/monomorphized fn %s (have: %v)", want, funcNames(mod))
		}
	}

	ftlcPath, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, err := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "trait_demo"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if runRes.ExitCode != 0 || !strings.Contains(runRes.Stdout, "TRAITS_C23_OK") {
		t.Fatalf("unexpected run result: exit=%d stdout=%q stderr=%q", runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
	zeroAlloc := true
	if runRes.Build.Receipt != nil && runRes.Build.Receipt.Functions != nil {
		for _, f := range runRes.Build.Receipt.Functions {
			if f.Effects.Allocates != nil {
				zeroAlloc = false
				t.Fatalf("expected zero-alloc traits function %s, got allocates=%+v", f.Name, f.Effects.Allocates)
			}
		}
	}
	t.Logf("traits C23 ELF: %dB compile=%v run=%v zero_alloc=%v stdout=%q",
		runRes.Build.BinarySize, runRes.Build.CompileTime, runRes.Duration, zeroAlloc, strings.TrimSpace(runRes.Stdout))
}

func TestTraitsDiagnosticsKD2801ToKD2806(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "KD2801_missing_method",
			want: "KD2801",
			src: `
pkg t2801
trait Eq { func eq(self: &Self, other: &Self) -> bool; }
struct Id { v: u64 }
impl Eq for Id {}
`,
		},
		{
			name: "KD2802_unsatisfied_bound",
			want: "KD2802",
			src: `
pkg t2802
trait Eq { func eq(self: &Self, other: &Self) -> bool; }
struct Raw { v: u64 }
func same<T: Eq>(a: &T, b: &T) -> bool { return a.eq(b); }
pub func main() -> i32 {
    let a = Raw.{ v: 1u64 };
    let b = Raw.{ v: 1u64 };
    let _ok = same(&a, &b);
    return 0;
}
`,
		},
		{
			name: "KD2803_ambiguous_lexical_impl",
			want: "KD2803",
			src: `
pkg t2803
trait Show { func show(self: &Self) -> str; }
struct Id { v: u64 }
impl Show for Id { func show(self: &Id) -> str { return "a"; } }
impl Show for Id { func show(self: &Id) -> str { return "b"; } }
`,
		},
		{
			name: "KD2804_overlapping_specialize",
			want: "KD2804",
			src: `
pkg t2804
trait Hash { func hash(self: &Self) -> u64; }
struct K { v: u64 }
@specialize
impl Hash for K { func hash(self: &K) -> u64 { return self.v; } }
@specialize
impl Hash for K { func hash(self: &K) -> u64 { return 0u64; } }
`,
		},
		{
			name: "KD2805_signature_mismatch_ret",
			want: "KD2805",
			src: `
pkg t2805
trait Score { func score(self: &Self) -> i64; }
struct Item { s: i64 }
impl Score for Item { func score(self: &Item) -> f64 { return 0.0; } }
`,
		},
		{
			name: "KD2805_signature_mismatch_receiver_mut",
			want: "KD2805",
			src: `
pkg t2805_mut
trait Score { func score(self: &Self) -> i64; }
struct Item { s: i64 }
impl Score for Item { func score(self: &mut Item) -> i64 { return self.s; } }
`,
		},
		{
			name: "KD2806_supertrait_cycle",
			want: "KD2806",
			src: `
pkg t2806
trait A: B {}
trait B: A {}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, pdiags, err := Parse(tc.name+".kd", []byte(tc.src))
			if err != nil || len(pdiags) > 0 {
				t.Fatalf("Parse failed: err=%v diags=%+v", err, pdiags)
			}
			env, diags := CheckAndResolveTraits(file)
			if !hasDiagCode(diags, tc.want) {
				_, mdiags := MonomorphizeWithTraits(file, env)
				diags = append(diags, mdiags...)
			}
			if !hasDiagCode(diags, tc.want) {
				t.Fatalf("expected %s, got diags=%+v", tc.want, diags)
			}
		})
	}
}

func TestTraitsCrossPackageAmbiguousImportKD2803(t *testing.T) {
	const baseSrc = `
pkg base
trait Show { func show(self: &Self) -> str; }
struct Id { v: u64 }
impl Show for Id { func show(self: &Id) -> str { return "local"; } }
`
	const impSrc = `
pkg ext
impl Show for Id { func show(self: &Id) -> str { return "ext"; } }
`
	baseFile, _, err := Parse("base.kd", []byte(baseSrc))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	impFile, _, err := Parse("ext.kd", []byte(impSrc))
	if err != nil {
		t.Fatalf("Parse ext: %v", err)
	}
	_, diags := CheckAndResolveTraitsWithImports(baseFile, impFile.Impls)
	if !hasDiagCode(diags, "KD2803") {
		t.Fatalf("expected KD2803 on conflicting imported impl, got %+v", diags)
	}
}

func TestTraitsSupertraitBoundCheckKD2802(t *testing.T) {
	const src = `
pkg super_demo
trait Eq { func eq(self: &Self, other: &Self) -> bool; }
trait Ord: Eq { func lt(self: &Self, other: &Self) -> bool; }
struct Val { n: i64 }
impl Ord for Val { func lt(self: &Val, other: &Val) -> bool { return self.n < other.n; } }
func min_of<T: Ord>(a: &T, b: &T) -> bool { return a.lt(b); }
pub func main() -> i32 {
    let a = Val.{ n: 1i64 };
    let b = Val.{ n: 2i64 };
    let _ok = min_of(&a, &b);
    return 0;
}
`
	file, _, err := Parse("super.kd", []byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	env, diags := CheckAndResolveTraits(file)
	if len(diags) > 0 {
		t.Fatalf("unexpected trait decl diags: %+v", diags)
	}
	_, mdiags := MonomorphizeWithTraits(file, env)
	if !hasDiagCode(mdiags, "KD2802") {
		t.Fatalf("expected KD2802 for missing supertrait Eq, got %+v", mdiags)
	}
}
