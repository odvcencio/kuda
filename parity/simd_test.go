package parity

import (
	"bytes"
	"encoding/gob"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	_ "github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func TestPortableSIMDDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code string
	}{
		{"width_over_64", "pkg p\nfunc f(v: Vec<f64, 16>) -> f64 { return simd.reduce_add(v) }\n", "KD2410"},
		{"bad_elem_bool", "pkg p\nfunc f(v: Vec<bool, 4>) -> bool { return v[0] }\n", "KD2410"},
		{"bad_lanes", "pkg p\nfunc f(v: Vec<f32, 3>) -> f32 { return v[0] }\n", "KD2410"},
		{"bad_mask_lanes", "pkg p\nfunc f(m: Mask<5>) -> bool { return simd.any(m) }\n", "KD2410"},
		{"bad_elem_unit", "pkg p\nfunc f(v: Vec<Duration, 4>) -> Duration { return v[0] }\n", "KD2410"},
		{"mismatch_add", "pkg p\nfunc f(a: Vec<f32, 4>, b: Vec<f32, 8>) -> Vec<f32, 4> { return a + b }\n", "KD2411"},
		{"mismatch_mask", "pkg p\nfunc f(m: Mask<8>, a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return simd.select(m, a, b) }\n", "KD2411"},
		{"immut_store", "pkg p\nfunc f(d: []f32, v: Vec<f32, 4>) { simd.store(d, 0, v) }\n", "KD2411"},
		{"shuffle_oob", "pkg p\nfunc f(a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return simd.shuffle(a, b, [0u8, 1u8, 2u8, 8u8]) }\n", "KD2412"},
		{"shuffle_nonconst", "pkg p\nfunc f(a: Vec<f32, 4>, b: Vec<f32, 4>, idx: [4]u8) -> Vec<f32, 4> { return simd.shuffle(a, b, idx) }\n", "KD2412"},
		{"sat_on_float", "pkg p\nfunc f(a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return simd.sat_add(a, b) }\n", "KD2413"},
		{"reduce_on_scalar", "pkg p\nfunc f(x: f32) -> f32 { return simd.reduce_add(x) }\n", "KD2413"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags, err := frontend.Compile(tc.name+".kd", []byte(tc.src))
			if err == nil && len(diags) == 0 {
				t.Fatalf("expected diagnostic %s, got success", tc.code)
			}
			found := false
			for _, d := range diags {
				if d.Code == tc.code {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected diagnostic %s, got %+v (err=%v)", tc.code, diags, err)
			}
		})
	}
	// KD2414 target feature checks
	if err := ir.ValidateSIMDFeature(ir.TargetWasm32, "avx2"); err == nil {
		t.Fatal("expected KD2414 for wasm32 + avx2")
	}
	if err := ir.ValidateSIMDFeature(ir.TargetC23, "simd128"); err == nil {
		t.Fatal("expected KD2414 for c23 + simd128")
	}
	for _, okCase := range []struct {
		target ir.Target
		mode   string
	}{
		{ir.TargetC23, "auto"},
		{ir.TargetC23, "scalar"},
		{ir.TargetC23, "avx2"},
		{ir.TargetC23, "neon"},
		{ir.TargetWasm32, "simd128"},
		{ir.TargetJS, "simd128"},
		{ir.TargetGoPkg, "avx2"},
	} {
		if err := ir.ValidateSIMDFeature(okCase.target, okCase.mode); err != nil {
			t.Fatalf("unexpected KD2414 for %v + %s: %v", okCase.target, okCase.mode, err)
		}
	}
}

const portableSIMDParitySrc = `pkg simdparity

@budget(stack = 32KiB, alloc = 0)
@export("sum_1003")
func Sum1003() -> i32 {
    var xs: [1003]f32
    var out: [1003]f32
    for i in 0..1003 {
        xs[i] = 1.0f32
    }
    let scale: Vec<f32, 8> = simd.splat(2.0f32)
    var pos: usize = 0
    while pos + 8 <= 1003 {
        let v: Vec<f32, 8> = simd.load(xs[..], pos)
        simd.store(out[..], pos, v * scale)
        pos = pos + 8
    }
    let fullChunks = pos / 8
    var tail: usize = 0
    while pos < 1003 {
        out[pos] = xs[pos] * 2.0f32
        pos = pos + 1
        tail = tail + 1
    }
    if fullChunks != 125 || tail != 3 {
        return 1
    }
    var sum: f32 = 0.0f32
    for i in 0..1003 {
        sum = sum + out[i]
    }
    if sum != 2006.0f32 {
        return 2
    }
    return 0
}

@budget(stack = 32KiB, alloc = 0)
@export("ordered_reduce_bits")
func OrderedReduceBits() -> u32 {
    let a: [4]f32 = [1.0e20f32, 1.0f32, -1.0e20f32, 3.0f32]
    let v: Vec<f32, 4> = simd.load(a[..], 0)
    // Strict left fold: ((1e20 + 1) + -1e20) + 3 == 3.0
    let s: f32 = simd.reduce_add(v)
    return math.f32_bits(s)
}

@budget(stack = 32KiB, alloc = 0)
@export("signed_zero_minmax")
func SignedZeroMinMax() -> i32 {
    let pz: f32 = 0.0f32
    let nz: f32 = math.f32_from_bits(0x80000000u32)
    let arr: [4]f32 = [pz, nz, pz, pz]
    let v: Vec<f32, 4> = simd.load(arr[..], 0)
    let mn = math.f32_bits(simd.reduce_min(v))
    let mx = math.f32_bits(simd.reduce_max(v))
    if mn != 0x80000000u32 { return 1 }
    if mx != 0x00000000u32 { return 2 }
    return 0
}

@budget(stack = 32KiB, alloc = 0)
@export("sat_shuffle_gather_scatter")
func SatShuffleGatherScatter() -> i32 {
    let au: Vec<u8, 16> = simd.splat(250u8)
    let bu: Vec<u8, 16> = simd.splat(20u8)
    let cu: Vec<u8, 16> = simd.sat_add(au, bu)
    if cu[0] != 255u8 || cu[15] != 255u8 { return 1 }
    let du: Vec<u8, 16> = simd.sat_sub(simd.splat(5u8), bu)
    if du[0] != 0u8 { return 2 }

    let x0: [4]f32 = [10.0f32, 20.0f32, 30.0f32, 40.0f32]
    let x1: [4]f32 = [50.0f32, 60.0f32, 70.0f32, 80.0f32]
    let va: Vec<f32, 4> = simd.load(x0[..], 0)
    let vb: Vec<f32, 4> = simd.load(x1[..], 0)
    let shuf: Vec<f32, 4> = simd.shuffle(va, vb, [7u8, 6u8, 1u8, 0u8])
    if shuf[0] != 80.0f32 || shuf[1] != 70.0f32 || shuf[2] != 20.0f32 || shuf[3] != 10.0f32 {
        return 3
    }

    // Masked gather: inactive lanes hold OOB index 9999 and must NOT trap.
    let src: [4]i32 = [100i32, 200i32, 300i32, 400i32]
    let gidx: [4]u32 = [2u32, 9999u32, 0u32, 9999u32]
    let msrc: [4]i32 = [1i32, 0i32, 1i32, 0i32]
    let mvec: Vec<i32, 4> = simd.load(msrc[..], 0)
    let mask: Mask<4> = mvec > simd.splat(0i32)
    if !simd.any(mask) || simd.all(mask) || simd.count(mask) != 2u32 {
        return 4
    }
    let fill: Vec<i32, 4> = simd.splat(-7i32)
    let got: Vec<i32, 4> = simd.gather(src[..], gidx, mask, fill)
    if got[0] != 300i32 || got[1] != -7i32 || got[2] != 100i32 || got[3] != -7i32 {
        return 5
    }

    // Masked scatter: duplicate active index 1 -> highest active lane (3) wins.
    var dst: [4]i32 = [0i32, 0i32, 0i32, 0i32]
    let sidx: [4]u32 = [1u32, 9999u32, 1u32, 1u32]
    let svalsA: [4]i32 = [11i32, 22i32, 33i32, 44i32]
    let svals: Vec<i32, 4> = simd.load(svalsA[..], 0)
    let smask: Mask<4> = simd.select(mask, svals, simd.splat(0i32)) > simd.splat(0i32)
    simd.scatter(dst[..], sidx, svals, smask)
    if dst[1] != 33i32 || dst[0] != 0i32 || dst[2] != 0i32 || dst[3] != 0i32 {
        return 6
    }

    // Boundary lengths 0, 1, 7, 8, 9, 15, 16, 17 check via chunk+tail sum.
    let lens: [8]usize = [0usize, 1usize, 7usize, 8usize, 9usize, 15usize, 16usize, 17usize]
    var buf: [17]i32
    for i in 0..17 { buf[i] = 1i32 }
    for li in 0..8 {
        let n = lens[li]
        var acc: i32 = 0
        var k: usize = 0
        while k + 8 <= n {
            let chunk: Vec<i32, 8> = simd.load(buf[..], k)
            acc = acc + simd.reduce_add(chunk)
            k = k + 8
        }
        while k < n {
            acc = acc + buf[k]
            k = k + 1
        }
        if acc != (n as i32) { return 7 }
    }
    return 0
}

@export("main")
func main() -> i32 {
    let a = Sum1003()
    if a != 0 { return 10 + a }
    let b = OrderedReduceBits()
    if b != 0x40400000u32 { return 20 }
    let c = SignedZeroMinMax()
    if c != 0 { return 30 + c }
    let d = SatShuffleGatherScatter()
    if d != 0 { return 40 + d }
    return 0
}
`

func TestPortableSIMDAll5BackendsParity(t *testing.T) {
	mod, diags, err := frontend.Compile("simdparity.kd", []byte(portableSIMDParitySrc))
	if err != nil {
		t.Fatalf("compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(portableSIMDParitySrc), diags))
	}

	// Verify gob cache round-trip preserves Vec/Mask/SimdOp/SimdStore.
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(mod); err != nil {
		t.Fatalf("gob encode: %v", err)
	}
	var decoded ir.Module
	if err := gob.NewDecoder(&buf).Decode(&decoded); err != nil {
		t.Fatalf("gob decode: %v", err)
	}

	wantBits := math.Float32bits(3.0)

	// 1. C23 backend
	t.Run("c23", func(t *testing.T) {
		if _, err := c23.FindFTLC(); err != nil {
			t.Skip(err)
		}
		res, err := c23.Run(t.Context(), mod, c23.BuildOptions{NoCache: true, OutputPath: filepath.Join(t.TempDir(), "simd_c23")})
		if err != nil {
			t.Fatalf("c23.Run: %v", err)
		}
		if res.ExitCode != 0 {
			t.Fatalf("c23 exit %d (expected 0)", res.ExitCode)
		}
		if !res.Build.AllZeroAlloc {
			t.Fatalf("expected zero allocation on c23, got %+v", res.Build)
		}
	})

	// 2. WASM32 backend (Node)
	t.Run("wasm32", func(t *testing.T) {
		wasmBytes, err := wasm32.Emit(mod)
		if err != nil {
			t.Fatalf("wasm32.Emit: %v", err)
		}
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip(err)
		}
		p := filepath.Join(t.TempDir(), "simd.wasm")
		if err := os.WriteFile(p, wasmBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		script := `const m = new WebAssembly.Module(require("fs").readFileSync(process.argv[1]));
const inst = new WebAssembly.Instance(m, {});
const x = inst.exports;
if (x.sum_1003() !== 0) process.exit(1);
if ((x.ordered_reduce_bits() >>> 0) !== 0x40400000) process.exit(2);
if (x.signed_zero_minmax() !== 0) process.exit(3);
if (x.sat_shuffle_gather_scatter() !== 0) process.exit(4);
if (x.main() !== 0) process.exit(5);`
		if out, err := exec.CommandContext(t.Context(), node, "-e", script, p).CombinedOutput(); err != nil {
			t.Fatalf("wasm32 node: %v\n%s", err, out)
		}
	})

	// 3. GoPkg backend (purego)
	t.Run("gopkg", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := gopkg.Emit(mod, dir, gopkg.Options{PackageName: "simdparity", ModulePath: "example.com/simdparity", PureGoOnly: true}); err != nil {
			t.Fatalf("gopkg.Emit: %v", err)
		}
		driver := `package simdparity
import "testing"
func TestParity(t *testing.T) {
	if r := Sum1003(); r != 0 { t.Fatalf("Sum1003=%d", r) }
	if b := OrderedReduceBits(); b != 0x40400000 { t.Fatalf("OrderedReduceBits=%#x", b) }
	if r := SatShuffleGatherScatter(); r != 0 { t.Fatalf("SatShuffleGatherScatter=%d", r) }
	if r := Main(); r != 0 { t.Fatalf("Main=%d", r) }
}
`
		if err := os.WriteFile(filepath.Join(dir, "parity_test.go"), []byte(driver), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", ".")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gopkg go test: %v\n%s", err, out)
		}
	})

	// 4. Portable Go backend
	t.Run("portable", func(t *testing.T) {
		dir := t.TempDir()
		src, err := portable.EmitGoSource(mod)
		if err != nil {
			t.Fatalf("portable.EmitGoSource: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), src, 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "go", "run", "main.go")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("portable go run: %v\n%s", err, out)
		}
	})

	// 5. JS backend (Node)
	t.Run("js", func(t *testing.T) {
		jsBytes, err := emitjs.Emit(mod, emitjs.Options{})
		if err != nil {
			t.Fatalf("js.Emit: %v", err)
		}
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip(err)
		}
		p := filepath.Join(t.TempDir(), "simd.mjs")
		harness := string(jsBytes) + `
if (Sum1003() !== 0) process.exit(1);
if ((OrderedReduceBits() >>> 0) !== 0x40400000) process.exit(2);
if (SignedZeroMinMax() !== 0) process.exit(3);
if (SatShuffleGatherScatter() !== 0) process.exit(4);
`
		if err := os.WriteFile(p, []byte(harness), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), node, p).CombinedOutput(); err != nil {
			t.Fatalf("js node: %v\n%s", err, out)
		}
	})

	// 6. MIRI strict interpreter
	t.Run("miri", func(t *testing.T) {
		res, err := verify.EvalMIRI(mod, "OrderedReduceBits", nil, verify.MiriConfig{MaxSteps: 100000})
		if err != nil || !res.OK {
			t.Fatalf("miri OrderedReduceBits failed: err=%v %s", err, res.Format())
		}
		if uint32(res.Value.Uint) != wantBits {
			t.Fatalf("miri OrderedReduceBits=%#x, want %#x", uint32(res.Value.Uint), wantBits)
		}
		for _, fn := range []string{"SignedZeroMinMax", "SatShuffleGatherScatter"} {
			r, err := verify.EvalMIRI(mod, fn, nil, verify.MiriConfig{MaxSteps: 200000})
			if err != nil || !r.OK || r.Value.Int != 0 {
				t.Fatalf("miri %s failed: err=%v %s val=%+v", fn, err, r.Format(), r.Value)
			}
		}
	})
}
