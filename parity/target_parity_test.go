// Package parity provides a live multi-target differential conformance suite
// verifying identical execution semantics (and fail-closed trap parity) across:
//  1. Native C23 (`ftlc -O3`, default M:N fibers + `ir.OptimizeModule`),
//  2. Native C23 unoptimized (`ftlc -O0`, no MIR opt) and proof-optimized (`ftlc -O3` + `verify.OptimizeWithContractProofs`),
//  3. Freestanding Browser WASM32 (executed live via Node),
//  4. `CGO_ENABLED=0` GoPkg (`emit/gopkg`, both Plan 9 `.s` and `-tags purego`),
//  5. Typed MIR Interpreter (`verify/miri.EvalMIRI`).
package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

type parityCase struct {
	name     string
	arg      int64
	want     int64
	wantTrap bool
}

const parityModuleSrc = `pkg target_parity

struct Pair {
    a: i64
    b: i64
}

struct Outer {
    p: Pair
    tag: u32
}

@soa struct Item {
    kind: u32
    weight: i64
}

enum Kind: u32 {
    Alpha = 1
    Beta
    Gamma = 10
}

enum Shape {
    Circle(i64)
    Rect(i64, i64)
    Empty
}

func bump_idx(c: &mut i64, idx: i64) -> i64 {
    *c = *c + 1
    return idx
}

func bump_opt(c: &mut i64, val: i64, ok: bool) -> ?i64 {
    *c = *c + 1
    if ok {
        return some(val)
    }
    return none
}

func bump_rhs(c: &mut i64, val: i64) -> i64 {
    *c = *c + 100
    return val
}

func maybe_err(x: i64) -> !i64 {
    if x < 0 {
        fail 7
    }
    return x + 10
}

func use_try(x: i64) -> !i64 {
    let v = maybe_err(x)?
    return v * 2
}

func fib(n: i64) -> i64 {
    if n <= 1 {
        return n
    }
    return fib(n - 1) + fib(n - 2)
}

func helper_add(x: i64, y: i64) -> i64 {
    return x * 3 + y
}

// 1. Signed/unsigned arithmetic, bitwise, logical vs arithmetic right shift, negative div/mod.
func CaseArithBitsShifts(x: i64) -> i64 {
    let neg: i64 = -17 - x
    let q: i64 = neg / 5
    let r: i64 = neg % 5
    let ashift: i64 = (-16) >> 2
    let uval: u64 = 0xf000000000000008u64
    let lshift: u64 = uval >> 4u64
    let bitmix: i64 = ((x ^ 0x55) & 0xff) | 0x100
    let inv: i64 = (~0i64) & 0xff
    return q * 1000 + r * 100 + ashift * 10 + (lshift as i64 & 0xff) + bitmix + inv
}

// 2. Structs, nested fields, and @soa struct column reads/writes.
func CaseStructsNestedSoa(x: i64) -> i64 {
    var o: Outer = Outer.{
        p: Pair.{ a: x, b: x + 7 },
        tag: 3u32,
    }
    o.p.a = o.p.a + o.p.b
    var items: [4]Item
    for i in 0..4u32 {
        items[i].kind = i + 1u32
        items[i].weight = (i as i64) * 10 + x
    }
    items[2].weight += 5
    var total: i64 = o.p.a + (o.tag as i64)
    for i in 0..4u32 {
        total = total + (items[i].kind as i64) + items[i].weight
    }
    return total
}

// 3. Typed enum: u32, contextual .Variant, payload enum match, guards, and or-patterns.
func CaseEnumMatchGuards(x: i64) -> i64 {
    let k: Kind = .Beta
    let base: i64 = (k as u32) as i64 + (Kind.Gamma as u32) as i64
    var sh: Shape = Shape.Rect(x + 2, 5)
    if x == 0 {
        sh = Shape.Circle(4)
    } else if x < 0 {
        sh = .Empty
    }
    let area: i64 = match sh {
        .Circle(r) => r * r * 3,
        .Rect(w, h) => w * h,
        .Empty => 99,
    }
    let cls: i64 = match x {
        0 | 1 => 10,
        v if v > 5 => v * 2,
        _ => 3,
    }
    return base * 1000 + area * 10 + cls
}

// 4. Loops: for b in slice, for i, b in slice, 0..n, 0..=n, while, break, continue.
func CaseLoopsControl(x: i64) -> i64 {
    let arr: [5]i64 = [2, 4, 6, 8, 10]
    let s: []i64 = arr[0..5]
    var sum1: i64 = 0
    for b in s {
        if b == 6 {
            continue
        }
        sum1 = sum1 + b
    }
    var sum2: i64 = 0
    for i, b in s {
        sum2 = sum2 + (i as i64) * b
    }
    var sum3: i64 = 0
    for i in 1..=4 {
        sum3 = sum3 + i
    }
    var w: i64 = 0
    var acc: i64 = 0
    while w < 20 {
        w = w + 1
        if w > x {
            break
        }
        acc = acc + w
    }
    return sum1 + sum2 * 10 + sum3 * 1000 + acc
}

// 5. guard ... else, ?? coalescing (single-eval LHS, lazy RHS), Option/Result ?.
func CaseGuardCoalesceOptionResult(x: i64) -> i64 {
    guard x >= 0 else {
        return -55
    }
    var lhs_calls: i64 = 0
    var rhs_calls: i64 = 0
    let a: i64 = bump_opt(&mut lhs_calls, x + 3, x > 0) ?? bump_rhs(&mut rhs_calls, 77)
    let b: i64 = bump_opt(&mut lhs_calls, 9, false) ?? bump_rhs(&mut rhs_calls, 11)
    let r1: !i64 = use_try(x)
    let r2: !i64 = use_try(-1)
    let v1: i64 = r1 ?? 999
    let v2: i64 = r2 ?? 33
    return a + b * 10 + lhs_calls * 1000 + rhs_calls * 10 + v1 + v2
}

// 6. Slices, compact u32 indexing, sub-slicing, []u8 == []u8, b"..." byte literals.
func CaseSlicesCompactEq(x: i64) -> i64 {
    let lit: []u8 = b"kuda!"
    let same: []u8 = b"kuda!"
    let diff: []u8 = b"kudax"
    var res: i64 = 0
    if lit == same {
        res = res + 100
    }
    if lit != diff {
        res = res + 10
    }
    let idx: u32 = (x as u32) % 5u32
    let sub: []u8 = lit[1..4]
    res = res + (lit[idx] as i64) + (sub.len as i64) * 1000 + (sub[0] as i64)
    return res
}

// 7. Zero-alloc str dot methods (bytes, trim, contains, starts_with, ends_with, as_str).
func CaseStrDotMethods(x: i64) -> i64 {
    let raw: str = "  kuda_v9  "
    let t: str = raw.trim()
    var score: i64 = (t.len as i64) * 100
    if t.contains("da_") {
        score = score + 1
    }
    if t.starts_with("kuda") {
        score = score + 2
    }
    if t.ends_with("v9") {
        score = score + 4
    }
    let bs: []u8 = t.bytes()
    let rt: str = bs.as_str()
    if rt == "kuda_v9" {
        score = score + 8
    }
    return score + (bs[0] as i64) + x
}

func defer_helper(out: &mut i64, x: i64) -> i64 {
    defer { *out = *out * 10 + 1 }
    if x > 0 {
        defer { *out = *out * 10 + 2 }
        defer { *out = *out * 10 + 3 }
        *out = 9
        return *out
    }
    return 7
}

// 8. LIFO defer ordering on early return (observed through &mut out).
func CaseDeferLifoEarlyReturn(x: i64) -> i64 {
    var trace: i64 = 0
    let snap: i64 = defer_helper(&mut trace, x)
    return snap * 10000 + trace
}

// 9. Recursion, multi-function call chain, single-eval compound assignment.
func CaseRecursionMulticallCompound(x: i64) -> i64 {
    var arr: [4]i64 = [1, 2, 3, 4]
    var calls: i64 = 0
    arr[bump_idx(&mut calls, 2)] += 10
    let f: i64 = fib(x)
    return helper_add(arr[2], f) + calls * 1000
}

// 10. Auto-zero-init (scalars, structs, arrays) and consteval/@sizeof.
func CaseZeroInitConsteval(x: i64) -> i64 {
    var n: i64
    var p: Pair
    var arr: [6]i64
    let sz: i64 = @sizeof(Pair) as i64
    arr[3] = x
    return n + p.a + p.b + arr[0] + arr[3] + arr[5] + sz * 10
}

// 11. Narrowing/widening casts and unsigned wraparound.
func CaseCastsWrap(x: i64) -> i64 {
    let big: u64 = 0x123456789abcdef0u64 + (x as u64)
    let narrow_u8: u8 = big as u8
    let narrow_u16: u16 = (big >> 8u64) as u16
    let signed_ext: i64 = (narrow_u8 as i8) as i64
    return (narrow_u8 as i64) + (narrow_u16 as i64) + signed_ext
}

// 12. Value-returning if/else and short-circuit && / ||.
func CaseValueIfShortCircuit(x: i64) -> i64 {
    let v: i64 = if x > 5 {
        x * 2
    } else {
        x + 10
    }
    var side: i64 = 0
    let flag_and: bool = false && (bump_idx(&mut side, 1) > 0)
    let flag_or: bool = true || (bump_idx(&mut side, 1) > 0)
    var out: i64 = v + side * 1000
    if flag_and {
        out = out + 100
    }
    if flag_or {
        out = out + 1
    }
    return out
}

// 13. Trap parity: out-of-bounds slice index must fail closed on every target.
func CaseTrapOobSlice(idx: i64) -> i64 {
    let arr: [4]i64 = [10, 20, 30, 40]
    let s: []i64 = arr[0..4]
    return s[idx]
}

// 14. Trap parity: integer div-by-zero must fail closed on every target.
func CaseTrapDivZero(d: i64) -> i64 {
    return 100 / d
}

// The upper bound applies to the current view, even when the backing
// array has space. Validate the whole index before narrowing on wasm32.
func CaseClipReslice(end: i64) -> i64 {
    var data: [6]i64
    let window = data[1..3]
    let view = window[0..end]
    return view.len as i64
}

func CaseTrapWideIndex(idx: i64) -> i64 {
    var data: [4]i64
    return data[idx]
}

func CaseClipWideEnd(end: i64) -> i64 {
    var data: [4]i64
    let view = data[1..end]
    return view.len as i64
}

func CaseClipReversed(lo: i64) -> i64 {
    var data: [4]i64
    let view = data[lo..1]
    return view.len as i64
}
`

var parityCases = []parityCase{
	{name: "CaseArithBitsShifts", arg: 3, want: -3443},
	{name: "CaseStructsNestedSoa", arg: 4, want: 109},
	{name: "CaseEnumMatchGuards", arg: 6, want: 12403},
	{name: "CaseLoopsControl", arg: 5, want: 10839},
	{name: "CaseGuardCoalesceOptionResult", arg: 4, want: 3178},
	{name: "CaseSlicesCompactEq", arg: 2, want: 3327},
	{name: "CaseStrDotMethods", arg: 5, want: 827},
	{name: "CaseDeferLifoEarlyReturn", arg: 1, want: 99321},
	{name: "CaseRecursionMulticallCompound", arg: 7, want: 1052},
	{name: "CaseZeroInitConsteval", arg: 9, want: 169},
	{name: "CaseCastsWrap", arg: 5, want: 48584},
	{name: "CaseValueIfShortCircuit", arg: 3, want: 14},
	{name: "CaseTrapOobSlice", arg: 4, wantTrap: true},
	{name: "CaseTrapDivZero", arg: 0, wantTrap: true},
	{name: "CaseClipReslice", arg: 3, want: 2},
	{name: "CaseTrapWideIndex", arg: 1<<32 + 1, wantTrap: true},
	{name: "CaseClipWideEnd", arg: 1<<32 + 2, want: 3},
	{name: "CaseClipReversed", arg: 2, want: 0},
}

type targetOutcome struct {
	val     int64
	trapped bool
	errMsg  string
}

func TestFiveTargetBehavioralParity(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skipf("node unavailable: %v", err)
	}

	mod, diags, err := frontend.Compile("target_parity.kd", []byte(parityModuleSrc))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(parityModuleSrc), diags))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	// Build independent module variants for C23 (-O3+MIROpt, -O0 no-opt, -O3+ProofOpt).
	compileFresh := func() *ir.Module {
		m, ds, e := frontend.Compile("target_parity.kd", []byte(parityModuleSrc))
		if e != nil {
			t.Fatalf("frontend.Compile failed: %v\n%s", e, frontend.RenderDiagnostics([]byte(parityModuleSrc), ds))
		}
		return m
	}
	modO3 := compileFresh()
	_ = ir.OptimizeModule(modO3)
	modO0 := compileFresh()
	modProof := compileFresh()
	if _, err := verify.OptimizeWithContractProofs(modProof); err != nil {
		t.Fatalf("OptimizeWithContractProofs: %v", err)
	}
	_ = ir.OptimizeModule(modProof)

	c23O3 := runC23Suite(t, ctx, ftlc, modO3, "-O3", true)
	c23O0 := runC23Suite(t, ctx, ftlc, modO0, "-O0", false)
	c23Proof := runC23Suite(t, ctx, ftlc, modProof, "-O3", true)
	wasmOut := runWasmSuite(t, ctx, nodePath, mod)
	gopkgAsm := runGoPkgSuite(t, ctx, mod, false)
	gopkgPure := runGoPkgSuite(t, ctx, mod, true)
	miriOut := runMIRISuite(mod)

	targets := []struct {
		name string
		res  map[string]targetOutcome
	}{
		{"c23_o3_fibers_opt", c23O3},
		{"c23_o0_unopt", c23O0},
		{"c23_o3_proof_opt", c23Proof},
		{"wasm32_node", wasmOut},
		{"gopkg_asm", gopkgAsm},
		{"gopkg_purego", gopkgPure},
		{"miri", miriOut},
	}

	mismatches := 0
	for _, tc := range parityCases {
		ref := c23O3[tc.name]
		var line strings.Builder
		fmt.Fprintf(&line, "%-36s", tc.name)
		for _, tg := range targets {
			got := tg.res[tc.name]
			if tc.wantTrap {
				if got.trapped {
					fmt.Fprintf(&line, "  %s=TRAP", tg.name)
				} else {
					fmt.Fprintf(&line, "  %s=NO_TRAP(%d,%s)", tg.name, got.val, got.errMsg)
					t.Errorf("TRAP MISMATCH %s [%s]: expected trap, got val=%d err=%s", tc.name, tg.name, got.val, got.errMsg)
					mismatches++
				}
				continue
			}
			if got.errMsg != "" || got.trapped {
				fmt.Fprintf(&line, "  %s=ERR(%s)", tg.name, got.errMsg)
				t.Errorf("ERROR %s [%s]: want=%d ref=%d got_trap=%v err=%s", tc.name, tg.name, tc.want, ref.val, got.trapped, got.errMsg)
				mismatches++
			} else if got.val != tc.want || got.val != ref.val {
				fmt.Fprintf(&line, "  %s=DIFF(%d!=want:%d/ref:%d)", tg.name, got.val, tc.want, ref.val)
				t.Errorf("DIVERGENCE %s [%s]: got=%d want=%d ref(c23_o3)=%d", tc.name, tg.name, got.val, tc.want, ref.val)
				mismatches++
			} else {
				fmt.Fprintf(&line, "  %s=%d", tg.name, got.val)
			}
		}
		t.Log(line.String())
	}
	if mismatches > 0 {
		t.Fatalf("parity suite finished with %d cross-target mismatches", mismatches)
	}
}

func runC23Suite(t *testing.T, ctx context.Context, ftlc string, mod *ir.Module, optLevel string, useFibers bool) map[string]targetOutcome {
	t.Helper()
	opts := c23.Options{
		EmitLineDirectives: false,
		EmitMainWrapper:    false,
		EnableDCE:          false,
		UseFibers:          useFibers,
	}
	emitted, err := c23.Emit(mod, opts)
	if err != nil {
		t.Fatalf("c23.Emit(%s): %v", optLevel, err)
	}
	out := make(map[string]targetOutcome, len(parityCases))
	tmp := t.TempDir()
	for _, tc := range parityCases {
		sym := emitted.FuncNames[tc.name]
		if sym == "" {
			out[tc.name] = targetOutcome{errMsg: "missing_sym"}
			continue
		}
		driver := fmt.Sprintf("\n#include <stdio.h>\nint main(void) {\n    int64_t r = %s(%dLL);\n    printf(\"%%lld\\n\", (long long)r);\n    return 0;\n}\n", sym, tc.arg)
		bin := filepath.Join(tmp, tc.name+"_"+strings.TrimPrefix(optLevel, "-"))
		if _, err := c23.BuildCSource(ctx, emitted.Source+driver, c23.BuildOptions{
			FTLCPath:   ftlc,
			OutputPath: bin,
			OptLevel:   optLevel,
			NoCache:    true,
		}); err != nil {
			out[tc.name] = targetOutcome{errMsg: "compile:" + err.Error()}
			continue
		}
		cmd := exec.CommandContext(ctx, bin)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		rerr := cmd.Run()
		if rerr != nil {
			out[tc.name] = targetOutcome{trapped: true, errMsg: rerr.Error()}
			continue
		}
		v, perr := strconv.ParseInt(strings.TrimSpace(stdout.String()), 10, 64)
		if perr != nil {
			out[tc.name] = targetOutcome{errMsg: "parse:" + stdout.String()}
			continue
		}
		out[tc.name] = targetOutcome{val: v}
	}
	return out
}

func runWasmSuite(t *testing.T, ctx context.Context, nodePath string, mod *ir.Module) map[string]targetOutcome {
	t.Helper()
	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("wasm32.EmitArtifact: %v", err)
	}
	tmp := t.TempDir()
	wasmPath := filepath.Join(tmp, "parity.wasm")
	if err := os.WriteFile(wasmPath, art.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	type jsCase struct {
		Name string `json:"name"`
		Arg  int64  `json:"arg"`
	}
	var jcases []jsCase
	for _, tc := range parityCases {
		jcases = append(jcases, jsCase{Name: tc.name, Arg: tc.arg})
	}
	casesJSON, _ := json.Marshal(jcases)
	script := `
import fs from 'node:fs';
const bytes = fs.readFileSync(process.argv[2]);
const cases = JSON.parse(process.argv[3]);
const { instance } = await WebAssembly.instantiate(bytes, {});
const ex = instance.exports;
const res = {};
for (const c of cases) {
  try {
    const v = ex[c.name](BigInt(c.arg));
    res[c.name] = { val: v.toString(), trapped: false, err: "" };
  } catch (e) {
    res[c.name] = { val: "0", trapped: true, err: String(e) };
  }
}
process.stdout.write(JSON.stringify(res));
`
	mjs := filepath.Join(tmp, "run.mjs")
	if err := os.WriteFile(mjs, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, nodePath, mjs, wasmPath, string(casesJSON))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		out := make(map[string]targetOutcome, len(parityCases))
		for _, tc := range parityCases {
			out[tc.name] = targetOutcome{errMsg: "wasm_compile_err: " + strings.TrimSpace(stderr.String())}
		}
		return out
	}
	var raw map[string]struct {
		Val     string `json:"val"`
		Trapped bool   `json:"trapped"`
		Err     string `json:"err"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal node output: %v\nraw=%s", err, stdout.String())
	}
	out := make(map[string]targetOutcome, len(parityCases))
	for _, tc := range parityCases {
		r, ok := raw[tc.name]
		if !ok {
			out[tc.name] = targetOutcome{errMsg: "missing_wasm_result"}
			continue
		}
		if r.Trapped {
			out[tc.name] = targetOutcome{trapped: true, errMsg: r.Err}
			continue
		}
		v, perr := strconv.ParseInt(r.Val, 10, 64)
		if perr != nil {
			out[tc.name] = targetOutcome{errMsg: "parse:" + r.Val}
			continue
		}
		out[tc.name] = targetOutcome{val: v}
	}
	return out
}

func runGoPkgSuite(t *testing.T, ctx context.Context, mod *ir.Module, pureGo bool) map[string]targetOutcome {
	t.Helper()
	dir := t.TempDir()
	_, err := gopkg.Emit(mod, dir, gopkg.Options{
		PackageName: "paritypkg",
		ModulePath:  "example.com/paritypkg",
		PureGoOnly:  pureGo,
	})
	if err != nil {
		t.Fatalf("gopkg.Emit(pureGo=%v): %v", pureGo, err)
	}
	var runner strings.Builder
	runner.WriteString(`package paritypkg
import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
)
type outRec struct {
	Val     int64  ` + "`json:\"val\"`" + `
	Trapped bool   ` + "`json:\"trapped\"`" + `
	Err     string ` + "`json:\"err\"`" + `
}
func callSafe(fn func() int64) (r outRec) {
	defer func() {
		if p := recover(); p != nil {
			r.Trapped = true
			r.Err = fmt.Sprint(p)
		}
	}()
	r.Val = fn()
	return r
}
func TestRunParity(t *testing.T) {
	res := map[string]outRec{
`)
	for _, tc := range parityCases {
		goFn := gopkg.ExportGoName(tc.name)
		fmt.Fprintf(&runner, "\t\t%q: callSafe(func() int64 { return %s(%d) }),\n", tc.name, goFn, tc.arg)
	}
	runner.WriteString(`	}
	b, _ := json.Marshal(res)
	_ = os.WriteFile(os.Getenv("PARITY_OUT"), b, 0o600)
}
`)
	if err := os.WriteFile(filepath.Join(dir, "parity_runner_test.go"), []byte(runner.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(dir, "out.json")
	args := []string{"test", "-count=1"}
	if pureGo {
		args = append(args, "-tags", "purego")
	}
	args = append(args, "-run", "^TestRunParity$", ".")
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "PARITY_OUT="+outFile)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Run(); err != nil {
		out := make(map[string]targetOutcome, len(parityCases))
		for _, tc := range parityCases {
			out[tc.name] = targetOutcome{errMsg: "gopkg_build_err: " + strings.TrimSpace(outBuf.String())}
		}
		return out
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read gopkg out: %v", err)
	}
	var parsed map[string]struct {
		Val     int64  `json:"val"`
		Trapped bool   `json:"trapped"`
		Err     string `json:"err"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal gopkg out: %v", err)
	}
	res := make(map[string]targetOutcome, len(parityCases))
	for _, tc := range parityCases {
		r := parsed[tc.name]
		res[tc.name] = targetOutcome{val: r.Val, trapped: r.Trapped, errMsg: r.Err}
	}
	return res
}

func runMIRISuite(mod *ir.Module) map[string]targetOutcome {
	out := make(map[string]targetOutcome, len(parityCases))
	for _, tc := range parityCases {
		res, err := verify.EvalMIRI(mod, tc.name, []verify.MiriValue{
			{Kind: verify.MiriInt, Int: tc.arg, Ty: ir.TyI64},
		}, verify.MiriConfig{
			MaxSteps:         200_000,
			StrictOverflow:   true,
			StrictAliasing:   true,
			CheckEnumDiscrim: true,
		})
		if err != nil {
			out[tc.name] = targetOutcome{errMsg: err.Error()}
			continue
		}
		if !res.OK {
			msg := ""
			if len(res.Violations) > 0 {
				msg = res.Violations[0].Code + ":" + res.Violations[0].Kind + ":" + res.Violations[0].Message
			}
			out[tc.name] = targetOutcome{trapped: true, errMsg: msg}
			continue
		}
		if res.Value.Kind == verify.MiriUint {
			out[tc.name] = targetOutcome{val: int64(res.Value.Uint)}
		} else {
			out[tc.name] = targetOutcome{val: res.Value.Int}
		}
	}
	return out
}
