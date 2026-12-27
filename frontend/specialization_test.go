package frontend

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

const keyTrait = `trait Key { func bits(self: &Self) -> i32 }
impl Key for i32 { func bits(self: &i32) -> i32 { return *self } }
`

func TestSpecializationBreadth(t *testing.T) {
	// Many independent calls are one level deep. Exercise the ordinary
	// queue, the trait queue and reuse after the old global cutoff.
	var src, calls strings.Builder
	src.WriteString("pkg wide\n" + keyTrait)
	calls.WriteString("func test(x: i32) -> i32 {\n    var result = x\n")
	for i := 0; i < 270; i++ {
		fmt.Fprintf(&src, "func free%d<T>(x: T) -> T { return x }\n", i)
		fmt.Fprintf(&src, "func bounded%d<T: Key>(x: T) -> T { return x }\n", i)
		fmt.Fprintf(&calls, "    result = free%d(result)\n    result = bounded%d(result)\n", i, i)
	}
	calls.WriteString("    return bounded0(free0(result))\n}\n")
	code := []byte(src.String() + calls.String())
	mod, ds, err := Compile("wide.kd", code)
	if err != nil || len(ds) != 0 {
		t.Fatalf("independent calls: %v, %s", err, RenderDiagnostics(code, ds[:min(len(ds), 3)]))
	}
	if n := len(mod.Funcs); n != 541 {
		t.Fatalf("got %d functions, want 540 specializations and one caller", n)
	}
}

func TestSpecializationDepth(t *testing.T) {
	// Cross between bounded and ordinary functions. Even though the two
	// worklists drain at different times, this is a single chain.
	var src strings.Builder
	src.WriteString("pkg deep\n" + keyTrait)
	src.WriteString("func test(x: i32) -> i32 { return relay0(x) }\n")
	for i := 0; i <= maxSpecializationDepth; i++ {
		param := "T"
		if i%2 == 0 {
			param = "T: Key"
		}
		result := fmt.Sprintf("relay%d(x)", i+1)
		if i == maxSpecializationDepth {
			result = "x"
		}
		fmt.Fprintf(&src, "func relay%d<%s>(x: T) -> T { return %s }\n", i, param, result)
	}
	_, ds, err := Compile("deep.kd", []byte(src.String()))
	if err == nil || !hasDiagCode(ds, "KD2504") {
		t.Fatalf("expected KD2504, got %v, %v", err, ds[:min(len(ds), 3)])
	}
}

func TestSpecializationRecursion(t *testing.T) {
	src := []byte(`pkg recur
func repeat<T>(x: T, n: i32) -> T {
    if n <= 0 { return x }
    return repeat(x, n-1)
}
func test(x: i32) -> i32 { return repeat(x, 3) }
`)
	mod, ds, err := Compile("repeat.kd", src)
	if err != nil || len(ds) != 0 || len(mod.Funcs) != 2 {
		t.Fatalf("ordinary recursion: %v %v", err, ds)
	}
}

func TestSpecializationBudget(t *testing.T) {
	var work specializationWork
	var ds []diag.Diagnostic
	for i := 0; i < maxSpecializations; i++ {
		if !work.reserve(fmt.Sprint(i), ir.Pos{}, &ds) {
			t.Fatalf("at %d: %v", i, ds)
		}
	}
	work.depth = maxSpecializationDepth
	if !work.reserve("0", ir.Pos{}, &ds) || len(ds) != 0 {
		t.Fatal("a cache hit was charged twice")
	}
	work.depth = 0
	if work.reserve("other", ir.Pos{}, &ds) || len(ds) != 1 || ds[0].Code != "KD2504" || !strings.Contains(ds[0].Message, "count") {
		t.Fatalf("package budget: %v", ds)
	}
	work = specializationWork{}
	if work.reserve(strings.Repeat("X", maxSpecializationName+1), ir.Pos{}, &ds) || len(ds) != 2 || ds[1].Code != "KD2504" || len(ds[1].Message) > 200 {
		t.Fatalf("name limit: %v", ds)
	}
}

func TestSpecializationTypeGrowth(t *testing.T) {
	for _, tc := range []struct{ decl, want string }{
		{"type Chain<T> = Chain<T>", "cycle"},
		{"type Chain<T> = Chain<[1]T>", "depth"},
		{"struct Chain<T> { item: Chain<[1]T> }", "depth"},
		{"enum Chain<T> { Next(Chain<[1]T>), End }", "depth"},
		{"struct Pair<A, B> { a: A, b: B }\nstruct Chain<T> { item: Chain<Pair<T, T>> }", "bytes"},
	} {
		src := []byte("pkg expand\n" + tc.decl + "\nfunc test(x: Chain<i32>) {}\n")
		_, ds, err := Compile("growth.kd", src)
		if err == nil || len(ds) == 0 || ds[0].Code != "KD2504" || !strings.Contains(ds[0].Message, tc.want) {
			t.Errorf("%s: want KD2504 mentioning %q, got %.180v", tc.decl, tc.want, ds[:min(len(ds), 1)])
		}
	}
}
