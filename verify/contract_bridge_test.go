package verify_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func compileBridgeFixture(t *testing.T, src string, ptrSize uint32) *ir.Module {
	t.Helper()
	var opts []frontend.CheckOption
	if ptrSize == 4 {
		opts = append(opts, frontend.WithPtrSize(4))
	}
	mod, diags, err := frontend.Compile("proof_opt.kd", []byte(src), opts...)
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	return mod
}

func TestProofOptHotLoopSliceAndSafeDiv(t *testing.T) {
	// Hot-loop slice sum with redundant bounds guard + proven non-zero divisor +
	// proven non-overflowing fixed-width addition.
	const src = `
pkg proof_opt_demo

@target(bin, wasm32)
@export("sum_slice_guarded")
func sum_slice_guarded(xs: []i32) -> i32 {
    var acc: i32 = 0;
    for i in 0..xs.len {
        if i < xs.len {
            acc = acc + xs[i];
        } else {
            return -9999;
        }
    }
    return acc;
}

@requires(d > 0)
@target(bin, wasm32)
@export("safe_div")
func safe_div(x: i64, d: i64) -> i64 {
    return x / d;
}

@requires(a >= 0)
@requires(a <= 100)
@requires(b >= 0)
@requires(b <= 100)
@target(bin, wasm32)
@export("bounded_add")
func bounded_add(a: i32, b: i32) -> i32 {
    return a + b;
}

@target(bin)
func main() -> i32 {
    let arr: [4]i32 = [3, 7, 11, 19];
    let s: i32 = sum_slice_guarded(arr);
    let q: i64 = safe_div(84, 2);
    let b: i32 = bounded_add(20, 22);
    if s == 40 && q == 42 && b == 42 {
        return 0;
    }
    return 1;
}
`
	// Mark hot loop function as @prove_elided via Attrs so the bridge enforces proof completeness.
	wUnopt := compileBridgeFixture(t, src, 4)
	wOpt := compileBridgeFixture(t, src, 4)
	if fn := wOpt.FuncByName("sum_slice_guarded"); fn != nil {
		fn.Attrs = append(fn.Attrs, "prove_elided")
	}
	if fn := wOpt.FuncByName("safe_div"); fn != nil {
		fn.Attrs = append(fn.Attrs, "prove_elided")
	}

	res, err := verify.OptimizeWithContractProofs(wOpt, ir.OptOptions{EnableDCE: true})
	if err != nil {
		t.Fatalf("OptimizeWithContractProofs failed: %v", err)
	}
	if res.Stats.GuardsElided == 0 || res.Stats.ProvenBounds == 0 {
		t.Fatalf("expected proven bounds and elided guards, got stats=%+v", res.Stats)
	}
	if len(res.PrunedGuards) == 0 {
		t.Fatalf("expected redundant `if i < len(xs)` guard pruned, got 0 pruned guards (stats=%+v)", res.Stats)
	}
	if res.Receipt == nil || res.Receipt.GuardsElided == 0 || len(res.Receipt.ProofElisions) == 0 {
		t.Fatalf("expected receipt proof elisions populated, got %+v", res.Receipt)
	}

	seenOps := make(map[string]bool)
	for _, rec := range res.Receipt.ProofElisions {
		seenOps[rec.Op] = true
		if rec.ProofMethod == "" || !strings.HasPrefix(rec.LeanTheoremHash, "sha256:") || len(rec.LeanTheoremHash) != 71 {
			t.Fatalf("invalid ProofElisionRecord in receipt: %+v", rec)
		}
	}
	if !seenOps["slice_bounds"] || !seenOps["div_non_zero"] || !seenOps["overflow"] {
		t.Fatalf("expected slice_bounds, div_non_zero, and overflow elisions in receipt, got ops=%v records=%+v", seenOps, res.Receipt.ProofElisions)
	}

	// Ensure receipt JSON round-trips cleanly with guards_elided and proof_elisions.
	raw, err := res.Receipt.MarshalJSONIndent()
	if err != nil {
		t.Fatalf("MarshalJSONIndent: %v", err)
	}
	rt, err := ir.UnmarshalReceipt(raw)
	if err != nil {
		t.Fatalf("UnmarshalReceipt: %v", err)
	}
	if rt.GuardsElided != res.Receipt.GuardsElided || len(rt.ProofElisions) != len(res.Receipt.ProofElisions) {
		t.Fatalf("receipt round-trip mismatch: got=%+v want=%+v", rt.GuardsElided, res.Receipt.GuardsElided)
	}
	if !json.Valid(raw) {
		t.Fatal("receipt JSON invalid")
	}

	// Verify emitted WASM32 shrinks (redundant bounds branch eliminated) and runs bit-identically under Node.
	unoptWasm, err := wasm32.Emit(wUnopt)
	if err != nil {
		t.Fatalf("wasm32 unopt Emit: %v", err)
	}
	optWasm, err := wasm32.Emit(wOpt)
	if err != nil {
		t.Fatalf("wasm32 opt Emit: %v", err)
	}
	if len(optWasm) >= len(unoptWasm) {
		t.Fatalf("expected proof-optimized .wasm to shrink: opt=%d B >= unopt=%d B", len(optWasm), len(unoptWasm))
	}
	t.Logf("ProofOpt WASM32: unopt=%d B -> opt=%d B (saved %d B) stats=%+v receipt_elisions=%d pruned_guards=%d",
		len(unoptWasm), len(optWasm), len(unoptWasm)-len(optWasm), res.Stats, res.Receipt.GuardsElided, len(res.PrunedGuards))

	nodeBin, nerr := exec.LookPath("node")
	if nerr != nil {
		if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
			if _, serr := os.Stat(envNode); serr == nil {
				nodeBin, nerr = envNode, nil
			}
		}
	}
	if nerr == nil {
		jsCheck := `
const fs = require("fs");
const a = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
const b = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[3]))).exports;
for (const [x, d] of [[84n, 2n], [100n, 7n], [-42n, 6n], [0n, 1n]]) {
  if (a.safe_div(x, d) !== b.safe_div(x, d)) throw new Error("safe_div mismatch");
}
for (const [p, q] of [[0, 0], [20, 22], [100, 100], [17, 83]]) {
  if (a.bounded_add(p, q) !== b.bounded_add(p, q)) throw new Error("bounded_add mismatch");
}
// Exercise sum_slice_guarded on linear memory slice [3, 7, 11, 19].
const runSum = (exp) => {
  const dv = new DataView(exp.memory.buffer);
  const base = 1024;
  [3, 7, 11, 19].forEach((v, i) => dv.setInt32(base + i * 4, v, true));
  return exp.sum_slice_guarded(BigInt(base) | (4n << 32n));
};
const s1 = runSum(a), s2 = runSum(b);
if (s1 !== 40 || s1 !== s2) throw new Error("sum_slice_guarded mismatch: " + s1 + " vs " + s2);
console.log("PROOF_OPT_WASM_OK");
`
		tmp := t.TempDir()
		p1 := filepath.Join(tmp, "unopt.wasm")
		p2 := filepath.Join(tmp, "opt.wasm")
		pj := filepath.Join(tmp, "cmp.js")
		_ = os.WriteFile(p1, unoptWasm, 0o644)
		_ = os.WriteFile(p2, optWasm, 0o644)
		_ = os.WriteFile(pj, []byte(jsCheck), 0o644)
		out, err := exec.Command(nodeBin, pj, p1, p2).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "PROOF_OPT_WASM_OK") {
			t.Fatalf("Node WASM diff failed: %v\n%s", err, string(out))
		}
	}

	// Verify C23 native execution parity via ftlc -O3.
	if _, ferr := c23.FindFTLC(); ferr == nil {
		cUnopt := compileBridgeFixture(t, src, 8)
		cOpt := compileBridgeFixture(t, src, 8)
		if fn := cOpt.FuncByName("sum_slice_guarded"); fn != nil {
			fn.Attrs = append(fn.Attrs, "prove_elided")
		}
		if fn := cOpt.FuncByName("safe_div"); fn != nil {
			fn.Attrs = append(fn.Attrs, "prove_elided")
		}
		cRes, err := verify.OptimizeWithContractProofs(cOpt, ir.OptOptions{EnableDCE: true})
		if err != nil {
			t.Fatalf("c23 OptimizeWithContractProofs: %v", err)
		}
		r1, err := c23.Run(context.Background(), cUnopt, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "u"), NoCache: true})
		if err != nil {
			t.Fatalf("c23 unopt Run: %v", err)
		}
		r2, err := c23.Run(context.Background(), cOpt, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "o"), NoCache: true})
		if err != nil {
			t.Fatalf("c23 opt Run: %v", err)
		}
		if r1.ExitCode != 0 || r2.ExitCode != 0 || r1.Stdout != r2.Stdout {
			t.Fatalf("c23 diff mismatch: unopt=(exit=%d %q) opt=(exit=%d %q)", r1.ExitCode, r1.Stdout, r2.ExitCode, r2.Stdout)
		}
		t.Logf("ProofOpt C23 OK: unopt=%d B opt=%d B guards_elided=%d receipt_elisions=%d",
			r1.Build.BinarySize, r2.Build.BinarySize, cRes.Stats.GuardsElided, cRes.Receipt.GuardsElided)
	}
}

func TestContractBridgeProveElidedFailsClosedKD2505(t *testing.T) {
	// 1. Unproven slice index under @prove_elided must fail closed with KD2505 without mutating mod.
	sliceI32 := ir.SliceOf(ir.TyI32, false)
	modBounds := ir.NewModule("unproven_bounds")
	idx := &ir.IndexGet{
		Base:  &ir.LocalGet{LocalID: 0, Ty: sliceI32},
		Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
		Ty:    ir.TyI32,
	}
	modBounds.Funcs = append(modBounds.Funcs, &ir.Func{
		Name:  "unchecked_read",
		Pub:   true,
		Attrs: []string{"prove_elided"},
		Params: []ir.Local{
			{ID: 0, Name: "xs", RawName: "xs", Type: sliceI32, IsParam: true},
			{ID: 1, Name: "k", RawName: "k", Type: ir.TyI64, IsParam: true},
		},
		Ret:  ir.TyI32,
		Body: []ir.Stmt{&ir.Return{Val: idx}},
	})
	_, err := verify.OptimizeWithContractProofs(modBounds)
	var poErr *verify.ProofOptError
	if !errors.As(err, &poErr) || poErr.Code != verify.DiagProveElidedFailed {
		t.Fatalf("expected KD2505 *ProofOptError for unproven index, got %T: %v", err, err)
	}
	if len(poErr.Sites) != 1 || poErr.Sites[0].Op != "slice_bounds" {
		t.Fatalf("unexpected unproven sites: %+v", poErr.Sites)
	}
	if idx.CheckElided {
		t.Fatal("failed OptimizeWithContractProofs must not mutate CheckElided")
	}

	// 2. Unproven divisor under @prove_elided must fail closed with KD2505.
	modDiv := ir.NewModule("unproven_div")
	div := &ir.Binary{
		Op:    "/",
		Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
		Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
		Ty:    ir.TyI64,
	}
	modDiv.Funcs = append(modDiv.Funcs, &ir.Func{
		Name:  "unchecked_div",
		Pub:   true,
		Attrs: []string{"prove_elided"},
		Params: []ir.Local{
			{ID: 0, Name: "x", RawName: "x", Type: ir.TyI64, IsParam: true},
			{ID: 1, Name: "d", RawName: "d", Type: ir.TyI64, IsParam: true},
		},
		Ret:  ir.TyI64,
		Body: []ir.Stmt{&ir.Return{Val: div}},
	})
	_, err = verify.OptimizeWithContractProofs(modDiv)
	if !errors.As(err, &poErr) || poErr.Code != verify.DiagProveElidedFailed || poErr.Sites[0].Op != "div_non_zero" {
		t.Fatalf("expected KD2505 div_non_zero error, got %T: %v", err, err)
	}
	if div.CheckElided {
		t.Fatal("failed OptimizeWithContractProofs must not mutate div CheckElided")
	}

	// 3. Unproven overflow under @prove_elided(overflow) must fail closed with KD2505.
	modOvf := ir.NewModule("unproven_overflow")
	add := &ir.Binary{
		Op:    "+",
		Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyI32},
		Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32},
		Ty:    ir.TyI32,
	}
	modOvf.Funcs = append(modOvf.Funcs, &ir.Func{
		Name:  "unchecked_add",
		Pub:   true,
		Attrs: []string{"prove_elided(overflow)"},
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ir.TyI32, IsParam: true},
			{ID: 1, Name: "b", RawName: "b", Type: ir.TyI32, IsParam: true},
		},
		Ret:  ir.TyI32,
		Body: []ir.Stmt{&ir.Return{Val: add}},
	})
	_, err = verify.OptimizeWithContractProofs(modOvf)
	if !errors.As(err, &poErr) || poErr.Code != verify.DiagProveElidedFailed || poErr.Sites[0].Op != "overflow" {
		t.Fatalf("expected KD2505 overflow error, got %T: %v", err, err)
	}
}

func TestProofOptClippedViewBounds(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		elide      bool
	}{
		{"past_clipped_end", "var a: [2]i32\nlet b = a[1..9]\nreturn b[1]", false},
		{"inside_clipped_end", "var a: [2]i32\nlet b = a[1..9]\nreturn b[0]", true},
		{"nested_parent", "var a: [5]i32\nlet b = a[2..4]\nlet c = b[1..99]\nreturn c[1]", false},
		{"reversed", "var a: [3]i32\nlet b = a[2..1]\nreturn b[0]", false},
		{"past_parent", "var a: [3]i32\nlet b = a[4..9]\nreturn b[0]", false},
		{"unknown_parent", "let b = data[0..9]\nreturn b[0]", false},
		{"unknown_offset", "let b = data[i..i+2]\nreturn b[1]", false},
		{"omitted_end", "var a: [4]i32\nlet b = a[1..]\nlet c = b[1..]\nreturn c[1]", true},
		{"guarded_parent", "guard data.len >= 4 else { return 0 }\nlet b = data[1..]\nreturn b[2]", true},
		{"store_clipped", "var a: [2]i32\nvar b = a[1..9]\nb[1] = 10\nreturn 0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, ptrSize := range []uint32{4, 8} {
				src := "pkg proof\nfunc read(data: []i32, i: usize) -> i32 {\n" + tc.body + "\n}\n"
				m := compileBridgeFixture(t, src, ptrSize)
				result, err := verify.OptimizeWithContractProofs(m)
				if err != nil {
					t.Fatal(err)
				}
				if (result.Stats.ProvenBounds != 0) != tc.elide {
					t.Fatalf("ptrSize=%d: want elide=%v, got %+v", ptrSize, tc.elide, result.Stats)
				}
			}
		})
	}
}
