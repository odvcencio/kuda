package parity

import (
	"bytes"
	"fmt"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/abi"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

const wideParitySrc = `pkg wide_parity

@repr(c)
struct PaddedWide {
    a: u8,
    b: u128,
    c: u8,
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_u128_max_div3_lo() -> u64 {
    let m: u128 = 0xffffffffffffffffffffffffffffffffu128;
    let q: u128 = m / 3u128;
    return q as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_u128_max_div3_hi() -> u64 {
    let m: u128 = 0xffffffffffffffffffffffffffffffffu128;
    let q: u128 = m / 3u128;
    return (q >> 64u128) as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_mul_hi_max_lo() -> u64 {
    let m: u128 = 0xffffffffffffffffffffffffffffffffu128;
    let h: u128 = mul_hi(m, m);
    return h as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_mul_hi_max_hi() -> u64 {
    let m: u128 = 0xffffffffffffffffffffffffffffffffu128;
    let h: u128 = mul_hi(m, m);
    return (h >> 64u128) as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_i128_div_neg17_5() -> i64 {
    let a: i128 = -17i128;
    let b: i128 = 5i128;
    return (a / b) as i64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_i128_rem_neg17_5() -> i64 {
    let a: i128 = -17i128;
    let b: i128 = 5i128;
    return (a % b) as i64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_i128_min_lo() -> u64 {
    let m: i128 = -170141183460469231731687303715884105728i128;
    return m as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_i128_min_hi() -> u64 {
    let m: i128 = -170141183460469231731687303715884105728i128;
    let u: u128 = m as u128;
    return (u >> 64u128) as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_i128_min_rem_neg1() -> i64 {
    let m: i128 = -170141183460469231731687303715884105728i128;
    let neg1: i128 = -1i128;
    return (m % neg1) as i64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_mul_wide_u64_hi() -> u64 {
    let p: u128 = mul_wide(0xffffffffffffffffu64, 0xffffffffffffffffu64);
    return (p >> 64u128) as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_mul_wide_u64_lo() -> u64 {
    let p: u128 = mul_wide(0xffffffffffffffffu64, 0xffffffffffffffffu64);
    return p as u64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_mul_wide_i64_hi() -> i64 {
    let p: i128 = mul_wide(-9223372036854775807i64, 2i64);
    return (p >> 64i128) as i64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_shifts() -> u64 {
    let x: u128 = 1u128;
    let s0: u128 = x << 0u128;
    let s63: u128 = x << 63u128;
    let s64: u128 = x << 64u128;
    let s127: u128 = x << 127u128;
    let r64: u128 = s127 >> 64u128;
    let r127: u128 = s127 >> 127u128;
    let lo: u64 = (s0 | s63) as u64;
    let hi: u64 = ((s64 | r64 | r127) as u64) ^ ((s64 >> 64u128) as u64);
    return lo ^ hi;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_shr_signed_neg() -> i64 {
    let m: i128 = -170141183460469231731687303715884105728i128;
    let r: i128 = m >> 127i128;
    return r as i64;
}

@export
@budget(stack = 32KiB, alloc = 0)
func test_layout_offsets() -> u64 {
    let s: u64 = @sizeof(PaddedWide) as u64;
    let oa: u64 = @offsetof(PaddedWide, a) as u64;
    let ob: u64 = @offsetof(PaddedWide, b) as u64;
    let oc: u64 = @offsetof(PaddedWide, c) as u64;
    return s * 1000000u64 + oa * 10000u64 + ob * 100u64 + oc;
}

@export
@budget(stack = 32KiB, alloc = 0)
func main() -> i32 {
    if test_u128_max_div3_lo() != 0x5555555555555555u64 { return 1; }
    if test_u128_max_div3_hi() != 0x5555555555555555u64 { return 2; }
    if test_mul_hi_max_lo() != 0xfffffffffffffffeu64 { return 3; }
    if test_mul_hi_max_hi() != 0xffffffffffffffffu64 { return 4; }
    if test_i128_div_neg17_5() != -3i64 { return 5; }
    if test_i128_rem_neg17_5() != -2i64 { return 6; }
    if test_i128_min_lo() != 0u64 { return 7; }
    if test_i128_min_hi() != 0x8000000000000000u64 { return 8; }
    if test_i128_min_rem_neg1() != 0i64 { return 9; }
    if test_mul_wide_u64_hi() != 0xfffffffffffffffeu64 { return 10; }
    if test_mul_wide_u64_lo() != 1u64 { return 11; }
    if test_mul_wide_i64_hi() != -1i64 { return 12; }
    if test_shr_signed_neg() != -1i64 { return 13; }
    if test_layout_offsets() != 32000824u64 { return 14; }
    let expect_sh: u64 = ((1u64 | 0x8000000000000000u64) ^ (0x8000000000000000u64 | 1u64)) ^ 1u64;
    if test_shifts() != expect_sh { return 15; }
    return 0;
}
`

func TestWideIntLayoutAndFormatRoundTrip(t *testing.T) {
	// Parse -> Format -> Parse equivalence.
	f1, pdiags, err := frontend.Parse("wide.kd", []byte(wideParitySrc))
	if err != nil || len(pdiags) != 0 {
		t.Fatalf("parse 1 failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(wideParitySrc), pdiags))
	}
	fmt1, err := frontend.Format([]byte(wideParitySrc))
	if err != nil {
		t.Fatalf("format 1 failed: %v", err)
	}
	fmt2, err := frontend.Format(fmt1)
	if err != nil {
		t.Fatalf("format 2 failed: %v", err)
	}
	if !bytes.Equal(fmt1, fmt2) {
		t.Fatalf("format not idempotent")
	}
	_, pdiags2, err := frontend.Parse("wide_fmt.kd", fmt1)
	if err != nil || len(pdiags2) != 0 {
		t.Fatalf("parse 2 failed: err=%v diags=%s", err, frontend.RenderDiagnostics(fmt1, pdiags2))
	}
	_ = f1

	mod, diags, err := frontend.Compile("wide.kd", []byte(wideParitySrc))
	if err != nil {
		t.Fatalf("compile failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(wideParitySrc), diags))
	}
	sd := mod.StructByName("PaddedWide")
	if sd == nil {
		t.Fatal("missing PaddedWide struct")
	}
	if sd.Size != 32 || sd.Align != 8 {
		t.Fatalf("PaddedWide size/align = %d/%d, want 32/8", sd.Size, sd.Align)
	}
	wantOff := []uint32{0, 8, 24}
	for i, w := range wantOff {
		if sd.Fields[i].Offset != w {
			t.Fatalf("field %s offset = %d, want %d", sd.Fields[i].Name, sd.Fields[i].Offset, w)
		}
	}

	// Incremental checker must also succeed with zero errors.
	tmpFile := filepath.Join(t.TempDir(), "wide.kd")
	if err := os.WriteFile(tmpFile, []byte(wideParitySrc), 0o644); err != nil {
		t.Fatal(err)
	}
	_, res, err := check.CheckPath(tmpFile)
	if err != nil {
		t.Fatalf("check.CheckPath: %v", err)
	}
	for _, d := range res.Diagnostics {
		t.Fatalf("unexpected incremental check diagnostic: %+v", d)
	}
}

func TestWideIntDiagnostics(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code string
	}{
		{
			name: "i128_pos_overflow",
			src:  "pkg p\nfunc f() -> i128 { return 170141183460469231731687303715884105728i128; }\n",
			code: "KD2401",
		},
		{
			name: "u128_neg_underflow",
			src:  "pkg p\nfunc f() -> u128 { return -1u128; }\n",
			code: "KD2401",
		},
		{
			name: "unsuffixed_over_64",
			src:  "pkg p\nfunc f() -> u64 { return 170141183460469231731687303715884105728; }\n",
			code: "KD2401",
		},
		{
			name: "mul_wide_mixed",
			src:  "pkg p\nfunc f(a: u64, b: i64) -> u128 { return mul_wide(a, b); }\n",
			code: "KD2402",
		},
		{
			name: "mul_hi_bad_arity",
			src:  "pkg p\nfunc f(a: u128) -> u128 { return mul_hi(a); }\n",
			code: "KD2402",
		},
		{
			name: "const_shift_128",
			src:  "pkg p\nconst X: u128 = 1u128 << 128u128;\n",
			code: "KD2902",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags, err := frontend.Compile(tc.name+".kd", []byte(tc.src))
			if err == nil {
				t.Fatalf("expected error %s, got nil", tc.code)
			}
			found := false
			for _, d := range diags {
				if d.Code == tc.code {
					found = true
				}
			}
			if !found {
				// consteval returns false on shift >= 128 or may emit KD2902; report clearly.
				t.Fatalf("expected diagnostic %s, got:\n%s", tc.code, frontend.RenderDiagnostics([]byte(tc.src), diags))
			}
		})
	}
}

func TestWideIntCacheAndCASRoundTrip(t *testing.T) {
	mod, diags, err := frontend.Compile("wide.kd", []byte(wideParitySrc))
	if err != nil {
		t.Fatalf("compile failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(wideParitySrc), diags))
	}
	dir := t.TempDir()
	cache, err := pkg.OpenCache(filepath.Join(dir, "cache"))
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	key := pkg.CacheKey(map[string]string{"wide.kd": pkg.HashBytes([]byte(wideParitySrc))}, "m", ir.TargetAll, 8, pkg.CompilerVersion)
	if err := cache.Put(key, mod); err != nil {
		t.Fatalf("cache.Put: %v", err)
	}
	got, ok := cache.Get(key)
	if !ok || got == nil || len(got.Funcs) != len(mod.Funcs) {
		t.Fatalf("cache.Get failed: ok=%v got=%v", ok, got)
	}
	fn := mod.FuncByName("test_u128_max_div3_lo")
	k1 := pkg.FuncCASKey(fn, "c23", "-O2")
	fn2 := mod.FuncByName("test_mul_hi_max_lo")
	k2 := pkg.FuncCASKey(fn2, "c23", "-O2")
	if k1 == k2 {
		t.Fatalf("CAS keys collided: %s", k1)
	}
}

func TestWideIntMIRIStrictAndTraps(t *testing.T) {
	mod, diags, err := frontend.Compile("wide.kd", []byte(wideParitySrc))
	if err != nil {
		t.Fatalf("compile failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(wideParitySrc), diags))
	}
	res, err := verify.EvalMIRI(mod, "main", nil, verify.MiriConfig{MaxSteps: 100000, StrictOverflow: true})
	if err != nil || !res.OK || res.Value.Int != 0 {
		t.Fatalf("MIRI main failed: err=%v %s val=%+v", err, res.Format(), res.Value)
	}

	// Strict MIRI traps: div by zero, MIN / -1, shift 128, signed overflow.
	traps := []struct {
		name string
		src  string
		kind string
	}{
		{"div_zero_u128", "pkg p\nfunc main() -> u64 { let a: u128 = 5u128; let b: u128 = 0u128; return (a / b) as u64; }\n", "div_zero"},
		{"min_div_neg1", "pkg p\nfunc main() -> i64 { let a: i128 = -170141183460469231731687303715884105728i128; let b: i128 = -1i128; return (a / b) as i64; }\n", "signed_overflow"},
		{"shift_128", "pkg p\nfunc main() -> u64 { let a: u128 = 1u128; let s: u128 = 128u128; return (a << s) as u64; }\n", "shift_overflow"},
		{"i128_add_overflow", "pkg p\nfunc main() -> i64 { let a: i128 = 170141183460469231731687303715884105727i128; let b: i128 = 1i128; return (a + b) as i64; }\n", "signed_overflow"},
	}
	for _, tc := range traps {
		t.Run(tc.name, func(t *testing.T) {
			m, ds, err := frontend.Compile(tc.name+".kd", []byte(tc.src))
			if err != nil {
				t.Fatalf("compile failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(tc.src), ds))
			}
			r, err := verify.EvalMIRI(m, "main", nil, verify.MiriConfig{MaxSteps: 10000, StrictOverflow: true})
			if err != nil {
				t.Fatalf("EvalMIRI error: %v", err)
			}
			if r.OK {
				t.Fatalf("expected MIRI trap %s, got OK val=%+v", tc.kind, r.Value)
			}
			if r.Violations[0].Kind != tc.kind {
				t.Fatalf("expected violation kind %s, got %s (%s)", tc.kind, r.Violations[0].Kind, r.Format())
			}
		})
	}
}

func TestWideIntAll5BackendsParity(t *testing.T) {
	mod, diags, err := frontend.Compile("wide.kd", []byte(wideParitySrc))
	if err != nil {
		t.Fatalf("compile failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(wideParitySrc), diags))
	}
	tmp := t.TempDir()

	// 1. C23 backend (gcc/cc with __int128 fast path AND pure limb fallback) + ABI header.
	t.Run("c23_cc_and_limbs", func(t *testing.T) {
		cRes, err := c23.Emit(mod, c23.Options{})
		if err != nil {
			t.Fatalf("c23.Emit: %v", err)
		}
		abiRes, err := abi.Emit(mod, nil)
		if err != nil {
			t.Fatalf("abi.Emit: %v", err)
		}
		var cHdr []byte
		for name, b := range abiRes.Files {
			if strings.HasSuffix(name, ".h") {
				cHdr = b
			}
		}
		if !bytes.Contains(cHdr, []byte("kd_u128")) || !bytes.Contains(cHdr, []byte("kd_i128")) {
			t.Fatalf("ABI C header missing kd_u128/kd_i128 (got files=%v)", abiRes.SHA256)
		}
		hdrPath := filepath.Join(tmp, "wide.h")
		if err := os.WriteFile(hdrPath, cHdr, 0o644); err != nil {
			t.Fatal(err)
		}
		cPath := filepath.Join(tmp, "wide.c")
		srcWithMain := cRes.Source
		if !strings.Contains(srcWithMain, "int32_t main(") && !strings.Contains(srcWithMain, "int main(") {
			mainName := "main"
			if strings.Contains(srcWithMain, "int32_t kd_fn_main(") {
				mainName = "kd_fn_main"
			} else if strings.Contains(srcWithMain, "int32_t wide_parity_main(") {
				mainName = "wide_parity_main"
			}
			srcWithMain += "\nint main(void) { return " + mainName + "(); }\n"
		}
		if err := os.WriteFile(cPath, []byte(srcWithMain), 0o644); err != nil {
			t.Fatal(err)
		}
		stdFlag := "-std=gnu23"
		if out, err := exec.Command("cc", stdFlag, "-x", "c", "-c", "-", "-o", filepath.Join(tmp, "probe.o")).CombinedOutput(); err != nil && strings.Contains(string(out), "unrecognized") {
			stdFlag = "-std=gnu2x"
		}
		// 1a. Fast path (__int128)
		binFast := filepath.Join(tmp, "wide_fast")
		if out, err := exec.Command("cc", stdFlag, "-O2", cPath, "-lm", "-o", binFast).CombinedOutput(); err != nil {
			t.Fatalf("cc fast compile failed: %v\n%s", err, out)
		}
		if out, err := exec.Command(binFast).CombinedOutput(); err != nil {
			t.Fatalf("cc fast run failed: %v\n%s", err, out)
		}
		// 1b. Pure C23 limb fallback (-D__FTLC__ disables __int128)
		binLimb := filepath.Join(tmp, "wide_limb")
		if out, err := exec.Command("cc", stdFlag, "-O2", "-D__FTLC__", cPath, "-lm", "-o", binLimb).CombinedOutput(); err != nil {
			t.Fatalf("cc limb compile failed: %v\n%s", err, out)
		}
		if out, err := exec.Command(binLimb).CombinedOutput(); err != nil {
			t.Fatalf("cc limb run failed: %v\n%s", err, out)
		}
		// 1c. Verify ABI header _Static_asserts compile cleanly with cc.
		abiTestC := filepath.Join(tmp, "abi_check.c")
		if err := os.WriteFile(abiTestC, []byte("#include \"wide.h\"\nint ok(void) { return (int)sizeof(kd_u128); }\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cc", stdFlag, "-c", abiTestC, "-o", filepath.Join(tmp, "abi_check.o")).CombinedOutput(); err != nil {
			t.Fatalf("abi header check failed: %v\n%s", err, out)
		}
	})

	// 2. gopkg backend (pure-Go math/bits).
	t.Run("gopkg", func(t *testing.T) {
		pkgDir := filepath.Join(tmp, "widepkg")
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, "go.mod"), []byte("module example.com/widepkg\n\ngo 1.25\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		files, _, err := gopkg.EmitFiles(mod, gopkg.Options{PackageName: "widepkg", PureGoOnly: true})
		if err != nil {
			t.Fatalf("gopkg.EmitFiles: %v", err)
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(pkgDir, name), content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		testGo := `package widepkg
import "testing"
func TestMainWide(t *testing.T) {
	if got := Main(); got != 0 {
		t.Fatalf("Main() = %d, want 0", got)
	}
}
`
		if err := os.WriteFile(filepath.Join(pkgDir, "run_test.go"), []byte(testGo), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "test", "-v", "-count=1", ".")
		cmd.Dir = pkgDir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gopkg test failed: %v\n%s", err, out)
		}
	})

	// 3. portable backend (standalone Go executable).
	t.Run("portable", func(t *testing.T) {
		src, err := portable.EmitGoSource(mod)
		if err != nil {
			t.Fatalf("portable.EmitGoSource: %v", err)
		}
		pDir := filepath.Join(tmp, "portable")
		if err := os.MkdirAll(pDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pDir, "go.mod"), []byte("module example.com/p\n\ngo 1.25\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pDir, "main.go"), src, 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = pDir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("portable run failed: %v\n%s\nsource:\n%s", err, out, src)
		}
	})

	// 4. js backend (4 unsigned 32-bit limbs + Math.imul executed in Node).
	t.Run("js", func(t *testing.T) {
		res, err := js.Emit(mod, js.Options{})
		if err != nil {
			t.Fatalf("js.Emit: %v", err)
		}
		srcJS := string(res)
		if !strings.Contains(srcJS, "Math.imul") || !strings.Contains(srcJS, "__kd_w_divmod_u") {
			t.Fatalf("js output missing 32-bit limb runtime")
		}
		runner := srcJS + "\nconst rc = main(); if (rc !== 0) { console.error('rc=' + rc); process.exit(rc); }\n"
		mjsPath := filepath.Join(tmp, "wide.mjs")
		if err := os.WriteFile(mjsPath, []byte(runner), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("node", mjsPath).CombinedOutput(); err != nil {
			t.Fatalf("node js run failed: %v\n%s\nsource:\n%s", err, out, srcJS)
		}
	})

	// 5. wasm32 backend (executed via Node WebAssembly).
	t.Run("wasm32", func(t *testing.T) {
		bin, err := wasm32.Emit(mod)
		if err != nil {
			t.Fatalf("wasm32.Emit: %v", err)
		}
		wasmPath := filepath.Join(tmp, "wide.wasm")
		if err := os.WriteFile(wasmPath, bin, 0o644); err != nil {
			t.Fatal(err)
		}
		jsDriver := fmt.Sprintf(`
const fs = require('fs');
const bytes = fs.readFileSync(%q);
WebAssembly.instantiate(bytes, {}).then(({instance}) => {
  const rc = instance.exports.main();
  if (rc !== 0) { console.error('wasm rc=' + rc); process.exit(rc); }
}).catch(e => { console.error(e); process.exit(99); });
`, wasmPath)
		drvPath := filepath.Join(tmp, "run_wasm.js")
		if err := os.WriteFile(drvPath, []byte(jsDriver), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("node", drvPath).CombinedOutput(); err != nil {
			t.Fatalf("node wasm32 run failed: %v\n%s", err, out)
		}
	})
}

func TestWideIntDifferential100KBigInt(t *testing.T) {
	rng := rand.New(rand.NewSource(31337))
	mask128 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
	signBit := new(big.Int).Lsh(big.NewInt(1), 127)
	two128 := new(big.Int).Lsh(big.NewInt(1), 128)

	toBigU := func(u ir.Uint128) *big.Int {
		v := new(big.Int).SetUint64(u.Hi)
		v.Lsh(v, 64)
		v.Or(v, new(big.Int).SetUint64(u.Lo))
		return v
	}
	toBigS := func(u ir.Uint128) *big.Int {
		v := toBigU(u)
		if v.Cmp(signBit) >= 0 {
			v.Sub(v, two128)
		}
		return v
	}
	fromBigU := func(b *big.Int) ir.Uint128 {
		m := new(big.Int).And(b, mask128)
		lo := m.Uint64()
		hi := new(big.Int).Rsh(m, 64).Uint64()
		return ir.Uint128{Lo: lo, Hi: hi}
	}

	const N = 100000
	for i := 0; i < N; i++ {
		a := ir.Uint128{Lo: rng.Uint64(), Hi: rng.Uint64()}
		b := ir.Uint128{Lo: rng.Uint64(), Hi: rng.Uint64()}
		if i%5 == 0 {
			// Exercise small divisors and edge values frequently.
			b = ir.Uint128{Lo: uint64(rng.Intn(17) + 1)}
		}
		au, bu := toBigU(a), toBigU(b)
		as, bs := toBigS(a), toBigS(b)

		if got, want := a.Add(b), fromBigU(new(big.Int).Add(au, bu)); !got.Eq(want) {
			t.Fatalf("i=%d add mismatch", i)
		}
		if got, want := a.Sub(b), fromBigU(new(big.Int).Sub(au, bu)); !got.Eq(want) {
			t.Fatalf("i=%d sub mismatch", i)
		}
		prodU := new(big.Int).Mul(au, bu)
		if got, want := a.Mul(b), fromBigU(prodU); !got.Eq(want) {
			t.Fatalf("i=%d mul mismatch", i)
		}
		if got, want := a.MulHighU(b), fromBigU(new(big.Int).Rsh(prodU, 128)); !got.Eq(want) {
			t.Fatalf("i=%d mul_hi_u mismatch", i)
		}
		prodS := new(big.Int).Mul(as, bs)
		if got, want := a.MulHighS(b), fromBigU(new(big.Int).Rsh(prodS, 128)); !got.Eq(want) {
			t.Fatalf("i=%d mul_hi_s mismatch", i)
		}
		if !b.IsZero() {
			qu, ru := new(big.Int).QuoRem(au, bu, new(big.Int))
			gq, gr, ok := a.DivModU(b)
			if !ok || !gq.Eq(fromBigU(qu)) || !gr.Eq(fromBigU(ru)) {
				t.Fatalf("i=%d divmod_u mismatch", i)
			}
			if !(a.Eq(ir.MinInt128) && b.Eq(ir.NegOne128)) {
				qs, rs := new(big.Int).QuoRem(as, bs, new(big.Int))
				gqs, grs, dz, ov := a.DivModS(b)
				if dz || ov || !gqs.Eq(fromBigU(qs)) || !grs.Eq(fromBigU(rs)) {
					t.Fatalf("i=%d divmod_s mismatch", i)
				}
			}
		}
		sh := uint(rng.Intn(128))
		if got, want := a.Shl(sh), fromBigU(new(big.Int).Lsh(au, sh)); !got.Eq(want) {
			t.Fatalf("i=%d shl mismatch", i)
		}
		if got, want := a.ShrU(sh), fromBigU(new(big.Int).Rsh(au, sh)); !got.Eq(want) {
			t.Fatalf("i=%d shr_u mismatch", i)
		}
		if got, want := a.ShrS(sh), fromBigU(new(big.Int).Rsh(as, sh)); !got.Eq(want) {
			t.Fatalf("i=%d shr_s mismatch", i)
		}
	}
}
