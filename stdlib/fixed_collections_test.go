package stdlib_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func hasDiag(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestConstGenericFixedCollectionsAcceptance(t *testing.T) {
	colBytes, err := os.ReadFile("collections.kd")
	if err != nil {
		t.Fatalf("read collections.kd: %v", err)
	}

	const driver = `
@budget(stack = 32KiB, alloc = 0)
func VerifyCanonicalAndSizes() -> i32 {
    var a8: ArrayVec<u32, 8>
    var a16: ArrayVec<u32, 16>
    var a16hex: ArrayVec<u32, 0x10>
    var a16expr: ArrayVec<u32, {8 + 8}>

    for i in 0..8 {
        if !a8.push((i as u32) * 10u32) { return 101 }
    }
    if a8.push(999u32) { return 102 }
    if a8.len != 8u32 { return 103 }
    let s8 = a8.as_slice()
    if s8.len != 8 || s8[7] != 70u32 { return 104 }
    let g7 = a8.get(7)
    if (g7 ?? 0u32) != 70u32 { return 105 }
    if a8.get(8) != none { return 106 }
    let p7 = a8.pop()
    if (p7 ?? 0u32) != 70u32 || a8.len != 7u32 { return 107 }
    a8.clear()
    if a8.len != 0u32 || a8.pop() != none { return 108 }

    if !a16.push(11u32) { return 109 }
    if !a16hex.push(22u32) { return 110 }
    if !a16expr.push(33u32) { return 111 }
    if (a16.get(0) ?? 0u32) + (a16hex.get(0) ?? 0u32) + (a16expr.get(0) ?? 0u32) != 66u32 {
        return 112
    }
    return 0
}

@budget(stack = 32KiB, alloc = 0)
func VerifyRing1000Wraparounds() -> i32 {
    var r7: Ring<u32, 7>
    var ref_buf: [7]u32
    var ref_head: usize = 0
    var ref_len: usize = 0
    var next_val: u32 = 1u32

    for round in 0..1000 {
        for _k in 0..4 {
            if ref_len < 7 {
                if !r7.push(next_val) { return 201 }
                let idx: usize = (ref_head + ref_len) % 7
                ref_buf[idx] = next_val
                ref_len = ref_len + 1
                next_val = next_val + 1u32
            } else {
                if r7.push(999999u32) { return 202 }
            }
        }
        let pk = r7.peek()
        if (pk ?? 0u32) != ref_buf[ref_head] { return 203 }
        let segs = r7.segments()
        if segs.first.len + segs.second.len != ref_len { return 204 }
        for _k in 0..3 {
            let got = r7.pop()
            if (got ?? 0u32) != ref_buf[ref_head] { return 205 }
            ref_head = (ref_head + 1) % 7
            ref_len = ref_len - 1
        }
    }
    while ref_len > 0 {
        let got = r7.pop()
        if (got ?? 0u32) != ref_buf[ref_head] { return 206 }
        ref_head = (ref_head + 1) % 7
        ref_len = ref_len - 1
    }
    if r7.pop() != none { return 207 }

    // Power-of-two ring mask wrapping.
    var r8: Ring<u32, 8>
    for i in 0..8 {
        if !r8.push((i as u32) + 100u32) { return 208 }
    }
    if r8.push(0u32) { return 209 }
    for i in 0..4 {
        if (r8.pop() ?? 0u32) != (i as u32) + 100u32 { return 210 }
    }
    for i in 0..4 {
        if !r8.push((i as u32) + 200u32) { return 211 }
    }
    let segs8 = r8.segments()
    if segs8.first.len != 4 || segs8.second.len != 4 { return 212 }
    if segs8.first[0] != 104u32 || segs8.second[3] != 203u32 { return 213 }
    return 0
}

@budget(stack = 32KiB, alloc = 0)
func VerifyBitSet65() -> i32 {
    var a: BitSet<65>
    var b: BitSet<65>
    a.set(63)
    b.set(64)
    a.set(65) // out of bounds, ignored
    b.set(999)
    if !a.test(63) || a.test(64) || a.count() != 1u32 { return 301 }
    if b.test(63) || !b.test(64) || b.count() != 1u32 { return 302 }

    // Force unused bits in final word to verify bulk ops mask them out.
    b.words[1] = 0xffffffffffffffffu64
    a.union(&b)
    if !a.test(63) || !a.test(64) || a.count() != 2u32 { return 303 }
    if a.words[1] != 1u64 { return 304 }

    var c: BitSet<65>
    c.set(64)
    c.words[1] = 0xffffffffffffffffu64
    a.intersect(&c)
    if a.test(63) || !a.test(64) || a.count() != 1u32 { return 305 }
    if a.words[1] != 1u64 { return 306 }
    a.clear(64)
    if a.test(64) || a.count() != 0u32 { return 307 }
    return 0
}

@budget(stack = 32KiB, alloc = 0)
func VerifySmallVecSpill() -> i32 {
    var sv: SmallVec<u32, 4>
    var spill: [8]u32
    var spill2: [8]u32
    for i in 0..4 {
        if !sv.push((i as u32) + 10u32) { return 401 }
    }
    if sv.push(999u32) { return 402 }
    if sv.len != 4u32 { return 403 }
    let inl = sv.as_slice()
    if inl.len != 4 || inl[0] != 10u32 || inl[3] != 13u32 { return 404 }

    if !sv.attach_spill(spill[..]) { return 405 }
    if sv.attach_spill(spill2[..]) { return 406 }
    for i in 4..8 {
        if !sv.push((i as u32) + 10u32) { return 407 }
    }
    if sv.push(999u32) { return 408 }
    if sv.len != 8u32 { return 409 }
    let full = sv.as_slice()
    if full.len != 8 || full[0] != 10u32 || full[3] != 13u32 || full[7] != 17u32 { return 410 }
    if (sv.pop() ?? 0u32) != 17u32 || sv.len != 7u32 { return 411 }
    return 0
}

@budget(stack = 32KiB, alloc = 0)
func VerifyAllFixedCollections() -> i32 {
    var rc: i32 = VerifyCanonicalAndSizes()
    if rc != 0 { return rc }
    rc = VerifyRing1000Wraparounds()
    if rc != 0 { return rc }
    rc = VerifyBitSet65()
    if rc != 0 { return rc }
    rc = VerifySmallVecSpill()
    if rc != 0 { return rc }
    return 0
}
`
	combined := string(colBytes) + "\n" + driver
	mod, diags, err := frontend.Compile("fixed_collections.kd", []byte(combined))
	if err != nil || len(diags) != 0 {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(combined), diags))
	}

	// Verify canonical specialization: N=16, N=0x10, N={8+8} share ONE struct.
	av16Count := 0
	for _, sd := range mod.Structs {
		if strings.HasPrefix(sd.Name, "ArrayVec__u32__") {
			if sd.Name == "ArrayVec__u32__16" {
				av16Count++
				if sd.Size != 68 {
					t.Fatalf("ArrayVec<u32,16> size = %d, want 68", sd.Size)
				}
			}
		}
		if sd.Name == "BitSet__65" && sd.Size != 16 {
			t.Fatalf("BitSet<65> size = %d, want 16", sd.Size)
		}
	}
	if av16Count != 1 {
		t.Fatalf("expected exactly 1 canonical ArrayVec__u32__16 specialization, got %d", av16Count)
	}
	if mod.StructByName("ArrayVec__u32__8") == nil {
		t.Fatal("expected independent ArrayVec__u32__8 specialization")
	}
	if mod.StructByName("BitSet__65") == nil {
		t.Fatal("expected BitSet__65 specialization")
	}

	// Verify zero-allocation & 32KiB stack budget.
	rep, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding: %v", err)
	}
	if !rep.Passed || rep.AllocBytes != 0 {
		t.Fatalf("freestanding budget failed:\n%s", rep.Format())
	}

	// Run under MIRI.
	res, err := verify.EvalMIRI(mod, "VerifyAllFixedCollections", nil, verify.MiriConfig{
		MaxSteps:         1_000_000,
		StrictOverflow:   true,
		StrictAliasing:   true,
		CheckEnumDiscrim: true,
	})
	if err != nil || !res.OK || res.Value.Int != 0 {
		t.Fatalf("MIRI VerifyAllFixedCollections failed: err=%v ok=%v val=%+v violations=%+v",
			err, res.OK, res.Value, res.Violations)
	}

	// Run under C23 (if ftlc available) and verify _Static_assert layout assertions.
	if ftlcPath, ferr := c23.FindFTLC(); ferr == nil {
		emitted, err := c23.Emit(mod, c23.Options{})
		if err != nil {
			t.Fatalf("c23.Emit: %v", err)
		}
		for _, want := range []string{
			`_Static_assert(sizeof(kd_ArrayVec__u32__16) == 68`,
			`_Static_assert(sizeof(kd_BitSet__65) == 16`,
		} {
			if !strings.Contains(emitted.Source, want) {
				t.Fatalf("C23 output missing layout assertion %q", want)
			}
		}
		tmp := t.TempDir()
		bin := filepath.Join(tmp, "fixed_col_test")
		cDriver := emitted.Source + `
#include <stdio.h>
int main(void) {
    int32_t rc = std_collections_VerifyAllFixedCollections();
    if (rc != 0) { fprintf(stderr, "rc=%d\n", rc); return 1; }
    return 0;
}
`
		if _, err := c23.BuildCSource(context.Background(), cDriver, c23.BuildOptions{
			FTLCPath:   ftlcPath,
			OutputPath: bin,
			NoCache:    true,
		}); err != nil {
			t.Fatalf("BuildCSource: %v", err)
		}
		if out, err := exec.Command(bin).CombinedOutput(); err != nil {
			t.Fatalf("C23 execution failed: %v\n%s", err, out)
		}
	}

	// Run under WASM32 (if node available).
	if nodePath, nerr := exec.LookPath("node"); nerr == nil {
		art, err := wasm32.EmitArtifact(mod)
		if err != nil {
			t.Fatalf("wasm32.EmitArtifact: %v", err)
		}
		tmp := t.TempDir()
		wasmFile := filepath.Join(tmp, "fixed.wasm")
		if err := os.WriteFile(wasmFile, art.Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		jsDriver := fmt.Sprintf(`
const fs = require("fs");
(async () => {
  const bytes = fs.readFileSync(%q);
  const { instance } = await WebAssembly.instantiate(bytes, { env: {} });
  const rc = instance.exports.VerifyAllFixedCollections();
  if (rc !== 0) { console.error("wasm rc=" + rc); process.exit(1); }
})().catch(e => { console.error(e); process.exit(1); });
`, wasmFile)
		if out, err := exec.Command(nodePath, "-e", jsDriver).CombinedOutput(); err != nil {
			t.Fatalf("WASM32 execution failed: %v\n%s", err, out)
		}
	}
}

func TestConstGenericStackBudgetRejectsArrayVecU64_4096(t *testing.T) {
	const src = `pkg stack_ovf
@requires(N >= 1)
struct ArrayVec<T, const N: usize> {
    data: [N]T,
    len: u32,
}

@budget(stack = 32KiB, alloc = 0)
func TooBig() -> u32 {
    var huge: ArrayVec<u64, 4096>
    return huge.len
}
`
	mod, diags, err := frontend.Compile("too_big.kd", []byte(src))
	if err != nil || len(diags) != 0 {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	rep, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding: %v", err)
	}
	if rep.Passed {
		t.Fatalf("expected KD8003 failure on live local ArrayVec<u64,4096>, got passed:\n%s", rep.Format())
	}
	found := false
	for _, v := range rep.Violations {
		if v.Code == "KD8003" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected KD8003 violation, got:\n%s", rep.Format())
	}
}

func TestConstGenericDiagnosticsAndRoundTrip(t *testing.T) {
	// KD2906: failed @requires(N >= 1) bound.
	const badBound = `pkg b2906
@requires(N >= 1)
struct Buf<T, const N: usize> { data: [N]T }
func bad(b: Buf<u32, 0>) -> u32 { return 0u32 }
`
	_, diags2906, _ := frontend.Compile("bad_bound.kd", []byte(badBound))
	if !hasDiag(diags2906, "KD2906") {
		t.Fatalf("expected KD2906, got %+v", diags2906)
	}

	// KD2907: concrete byte size exceeds 32-bit layout range.
	const badLayout = `pkg b2907
struct Huge<T, const N: usize> { data: [N]T }
func bad(h: Huge<u64, 1073741824>) -> u32 { return 0u32 }
`
	_, diags2907, _ := frontend.Compile("bad_layout.kd", []byte(badLayout))
	if !hasDiag(diags2907, "KD2907") {
		t.Fatalf("expected KD2907, got %+v", diags2907)
	}

	// KD2504: >256 distinct const-generic function specializations.
	var sb strings.Builder
	sb.WriteString("pkg cap256\nfunc id<const N: usize>() -> usize { return N }\nfunc run() -> usize {\n    var acc: usize = 0\n")
	for i := 1; i <= 260; i++ {
		fmt.Fprintf(&sb, "    let v%d: [1]u8 = [0u8]\n", i)
	}
	// Call through a const-generic struct method 257 times.
	sb.Reset()
	sb.WriteString("pkg cap256\nstruct Box<const N: usize> { data: [1]u8 }\nfunc (b: &Box<N>) cap_val() -> usize { return N }\nfunc run() -> usize {\n    var acc: usize = 0\n")
	for i := 1; i <= 258; i++ {
		fmt.Fprintf(&sb, "    var b%d: Box<%d>\n    acc = acc + b%d.cap_val()\n", i, i, i)
	}
	sb.WriteString("    return acc\n}\n")
	_, diags2504, _ := frontend.Compile("cap256.kd", []byte(sb.String()))
	if !hasDiag(diags2504, "KD2504") {
		t.Fatalf("expected KD2504 at >256 const-generic function specializations, got %+v", diags2504)
	}

	// Parse -> format -> parse round-trip equivalence for dim_sum and {dim_sum}.
	const syntaxSrc = `pkg rt

struct BitSet<const N: usize> {
    words: [1 + (N - 1) / 64]u64,
}

struct ArrayVec<T, const N: usize> {
    data: [N]T,
    len: u32,
}

func grow<T, const N: usize>(v: ArrayVec<T, {N + 1}>) -> u32 {
    return v.len
}
`
	f1, err := frontend.Format([]byte(syntaxSrc))
	if err != nil {
		t.Fatalf("Format 1: %v", err)
	}
	f2, err := frontend.Format(f1)
	if err != nil {
		t.Fatalf("Format 2: %v", err)
	}
	if string(f1) != string(f2) {
		t.Fatalf("format not idempotent:\n--- 1 ---\n%s\n--- 2 ---\n%s", f1, f2)
	}
	if _, pdiags, perr := frontend.Parse("rt.kd", f2); perr != nil || len(pdiags) != 0 {
		t.Fatalf("re-parse formatted failed: err=%v diags=%+v\n%s", perr, pdiags, f2)
	}
	_ = ir.TyU32
}
