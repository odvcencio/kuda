package frontend_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func hasW4ADiagCode(diags []string, code string) bool {
	for _, d := range diags {
		if d == code {
			return true
		}
	}
	return false
}

func diagCodes(src string) ([]string, string) {
	f, pdiags, err := frontend.Parse("test.kd", []byte(src))
	if err != nil {
		var out []string
		for _, d := range pdiags {
			out = append(out, d.Code)
		}
		return out, err.Error()
	}
	_, cdiags := frontend.Check(f)
	var out []string
	var msg strings.Builder
	for _, d := range cdiags {
		out = append(out, d.Code)
		msg.WriteString(d.Code + ": " + d.Message + "\n")
	}
	return out, msg.String()
}

func TestWave4ADiagnostics(t *testing.T) {
	cases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "KD3301_unannotated_lambda",
			code: "KD3301",
			src:  "pkg app\nfunc demo() -> i32 {\n    let f = |x| x + 1;\n    return f(1);\n}\n",
		},
		{
			name: "KD3302_return_closure",
			code: "KD3302",
			src:  "pkg app\nfunc bad(k: i32) -> i32 {\n    let f = |x: i32| x + k;\n    return f;\n}\n",
		},
		{
			name: "KD3302_struct_field_escape",
			code: "KD3302",
			src:  "pkg app\nstruct Holder { x: i32 }\nfunc bad(k: i32) -> Holder {\n    let f = |x: i32| x + k;\n    return Holder.{ x: f };\n}\n",
		},
		{
			name: "KD3302_array_escape",
			code: "KD3302",
			src:  "pkg app\nfunc bad(k: i32) {\n    let f = |x: i32| x + k;\n    let xs = [f];\n    let _ = xs;\n}\n",
		},
		{
			name: "KD3302_tuple_escape",
			code: "KD3302",
			src:  "pkg app\nfunc bad(k: i32) {\n    let f = |x: i32| x + k;\n    let p = (f, 1);\n    let _ = p;\n}\n",
		},
		{
			name: "KD3302_channel_send_escape",
			code: "KD3302",
			src:  "pkg app\nfunc bad(ch: chan<i32>, k: i32) {\n    let f = |x: i32| x + k;\n    ch <- f;\n}\n",
		},
		{
			name: "KD3302_opaque_call_escape",
			code: "KD3302",
			src:  "pkg app\nfunc sink(x: i32) { let _ = x; }\nfunc bad(k: i32) {\n    let f = |x: i32| x + k;\n    sink(f);\n}\n",
		},
		{
			name: "KD3303_linear_capture_chan",
			code: "KD3303",
			src:  "pkg app\nfunc bad(c: chan<i32>) -> i32 {\n    let f = |x: i32| { c <- x; return x; };\n    return f(1);\n}\n",
		},
		{
			name: "KD3303_linear_tuple_discard",
			code: "KD3303",
			src:  "pkg app\nfunc bad(c: chan<i32>) -> i32 {\n    let (_, x) = (c, 7);\n    return x;\n}\n",
		},
		{
			name: "KD3304_tuple_arity_mismatch",
			code: "KD3304",
			src:  "pkg app\nfunc bad() -> i32 {\n    let (a, b, c) = (1, 2);\n    return a + b + c;\n}\n",
		},
		{
			name: "KD3304_tuple_duplicate_binding",
			code: "KD3304",
			src:  "pkg app\nfunc bad() -> i32 {\n    let (a, a) = (1, 2);\n    return a;\n}\n",
		},
		{
			name: "KD3304_non_tuple_destructure",
			code: "KD3304",
			src:  "pkg app\nfunc bad(x: i32) -> i32 {\n    let (a, b) = x;\n    return a + b;\n}\n",
		},
		{
			name: "KD3305_consumed_iterator_reuse",
			code: "KD3305",
			src:  "pkg app\nfunc bad(xs: []i32) -> i32 {\n    let it = xs.iter();\n    let a = it.sum();\n    let b = it.sum();\n    return a + b;\n}\n",
		},
		{
			name: "KD3305_invalid_map_signature",
			code: "KD3305",
			src:  "pkg app\nfunc bad(xs: []i32) -> i32 {\n    return xs.iter().map().sum();\n}\n",
		},
		{
			name: "KD3306_mutation_during_slice_iter",
			code: "KD3306",
			src:  "pkg app\nfunc bad(xs: []mut i32) {\n    for x in xs {\n        xs[0] = x;\n    }\n}\n",
		},
		{
			name: "KD3306_mutation_during_map_iter",
			code: "KD3306",
			src:  "pkg app\nstruct MapSlot { key: u64, state: u8, value: i64 }\nstruct SimpleMap { slots: []mut MapSlot }\nfunc mutate(m: &mut SimpleMap) { let _ = m; }\nfunc bad(m: &mut SimpleMap) -> i64 {\n    var acc: i64 = 0;\n    for (k, v) in *m {\n        mutate(&mut m);\n        acc = acc + (k as i64) + v;\n    }\n    return acc;\n}\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			codes, detail := diagCodes(tc.src)
			if !hasW4ADiagCode(codes, tc.code) {
				t.Fatalf("expected diagnostic %s, got %v\n%s", tc.code, codes, detail)
			}
		})
	}
}

func TestWave4AFusionAndStateBudget(t *testing.T) {
	const src = `
pkg wave4a.fusion

@budget(stack = 32KiB, alloc = 0)
func Total(xs: []i32, bias: i32) -> i32 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3).sum();
}
`
	mod, diags, err := frontend.Compile("fusion.kd", []byte(src))
	if err != nil {
		t.Fatalf("compile failed: %v (diags=%+v)", err, diags)
	}
	fn := mod.FuncByName("Total")
	if fn == nil {
		t.Fatalf("Total function not found")
	}

	// Count loops: fused pipeline MUST have exactly ONE loop backedge (1 While, 0 nested loops).
	whileCount := 0
	forRangeCount := 0
	var countLoops func(stmts []ir.Stmt)
	countLoops = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.While:
				whileCount++
				countLoops(s.Body)
			case *ir.ForRange:
				forRangeCount++
				countLoops(s.Body)
			case *ir.If:
				countLoops(s.Then)
				countLoops(s.Else)
			}
		}
	}
	countLoops(fn.Body)
	if whileCount != 1 || forRangeCount != 0 {
		t.Fatalf("expected exactly 1 fused While loop and 0 ForRange loops, got while=%d forRange=%d", whileCount, forRangeCount)
	}

	// Verify bounded captures + iterator state <= 256 bytes, independent of input length.
	structs := make(map[string]*ir.StructDef, len(mod.Structs))
	for _, s := range mod.Structs {
		structs[s.Name] = s
	}
	enums := make(map[string]*ir.EnumDef, len(mod.Enums))
	for _, e := range mod.Enums {
		enums[e.Name] = e
	}
	var totalBytes uint32
	for _, loc := range fn.Locals {
		sz, _, ok := ir.TypeSizeAlign(loc.Type, 8, structs, enums)
		if !ok {
			t.Fatalf("cannot size local %s (%s)", loc.Name, loc.Type)
		}
		totalBytes += sz
	}
	if totalBytes > 256 {
		t.Fatalf("expected Total locals/iterator state <= 256 bytes, got %d", totalBytes)
	}

	// Verify @budget(stack = 32KiB, alloc = 0) freestanding proof passes.
	rep, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding failed: %v", err)
	}
	if !rep.Passed {
		t.Fatalf("freestanding budget check failed:\n%s", rep.Format())
	}

	// Verify execution on [1, 2, 3, 4] with bias 2 == 15 via MIRI.
	const runSrc = `
pkg wave4a.fusion_run

@budget(stack = 32KiB, alloc = 0)
func Total(xs: []i32, bias: i32) -> i32 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3).sum();
}

func TestTotal() -> i32 {
    let arr: [4]i32 = [1i32, 2i32, 3i32, 4i32];
    return Total(arr[0..4], 2i32);
}
`
	rmod, rdiags, rerr := frontend.Compile("fusion_run.kd", []byte(runSrc))
	if rerr != nil {
		t.Fatalf("compile runSrc failed: %v (diags=%+v)", rerr, rdiags)
	}
	res, err := verify.EvalMIRI(rmod, "TestTotal", nil, verify.MiriConfig{MaxSteps: 10000})
	if err != nil {
		t.Fatalf("EvalMIRI error: %v", err)
	}
	if !res.OK {
		t.Fatalf("MIRI failed: %+v", res.Violations)
	}
	if res.Value.Int != 15 {
		t.Fatalf("expected Total([1,2,3,4], 2) == 15, got %d", res.Value.Int)
	}
}

func TestWave4AFormatRoundTrip(t *testing.T) {
	const src = `pkg fmt.wave4a

func NextPair() -> (i32, i32) {
    return (10, 20)
}

func Demo(xs: []i32, bias: i32) -> i32 {
    let (a, b) = NextPair()
    let f = |x: i32| x + bias
    return xs.iter().map(|x| x + bias).filter(|x| x > 3).sum() + f(a) + b
}
`
	formatted, err := frontend.Format([]byte(src))
	if err != nil {
		t.Fatalf("initial format failed: %v", err)
	}
	formatted2, err := frontend.Format(formatted)
	if err != nil {
		t.Fatalf("reformat failed: %v\nformatted:\n%s", err, formatted)
	}
	if string(formatted) != string(formatted2) {
		t.Fatalf("formatter not idempotent:\n--- 1 ---\n%s\n--- 2 ---\n%s", formatted, formatted2)
	}
}

func TestWave4APkgCacheRoundTrip(t *testing.T) {
	const src = `
pkg cache.wave4a

func MakePair(a: i32, b: i64) -> (i32, i64) {
    return (a, b);
}

func UsePair(a: i32, b: i64) -> i64 {
    let (x, y) = MakePair(a, b);
    return (x as i64) + y;
}
`
	mod, _, err := frontend.Compile("cache.kd", []byte(src))
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	cache, err := pkg.OpenCache(t.TempDir())
	if err != nil {
		t.Fatalf("OpenCache failed: %v", err)
	}
	key := pkg.CacheKey(map[string]string{"cache.kd": "abc"}, "m1", ir.TargetAll, 8, pkg.CompilerVersion)
	if err := cache.Put(key, mod); err != nil {
		t.Fatalf("cache.Put failed: %v", err)
	}
	got, hit := cache.Get(key)
	if !hit || got == nil {
		t.Fatalf("cache.Get failed: hit=%v", hit)
	}
	res, err := verify.EvalMIRI(got, "UsePair", []verify.MiriValue{
		{Kind: verify.MiriInt, Int: 7, Ty: ir.TyI32},
		{Kind: verify.MiriInt, Int: 35, Ty: ir.TyI64},
	}, verify.MiriConfig{MaxSteps: 10000})
	if err != nil || !res.OK || res.Value.Int != 42 {
		t.Fatalf("cached module MIRI failed: err=%v ok=%v ret=%d viol=%+v", err, res.OK, res.Value.Int, res.Violations)
	}
}
