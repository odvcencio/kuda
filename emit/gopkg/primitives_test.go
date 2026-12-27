package gopkg_test

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/frontend"
)

func TestPhase7BPrimitivesGoPkgEndToEnd(t *testing.T) {
	const src = `
pkg prim_gopkg

@grad
@export("quad_loss")
func quad_loss(x: f64) -> f64 {
    return x * x + 3.0 * x + 1.0;
}

@requires(n > 0)
@ensures(result > 0)
@export("positive_scale")
func positive_scale(n: i64) -> i64 {
    return n * 2;
}

@export("vec4_math")
func vec4_math(a: f32, b: f32) -> f32 {
    let v1: vec4f = vec4f(a, b, 1.0f32, 2.0f32);
    let v2: vec4f = vec4f(2.0f32, 3.0f32, 4.0f32, 5.0f32);
    let vsum: vec4f = v1 + v2;
    return vsum.x + vsum.y + vsum.z + vsum.w;
}

@export("vec4i_sum")
func vec4i_sum(x: i32) -> i32 {
    let v: vec4i = vec4i(x, x + 1, x + 2, x + 3);
    let d: vec4i = v + vec4i(1, 1, 1, 1);
    return d.x + d.y + d.z + d.w;
}

@export("str_ops")
func str_ops(s: str) -> i64 {
    let ok: bool = str.eq(s, "kuda-42") && str.starts_with(s, "kuda") && str.contains(s, "42");
    if !ok {
        return -1;
    }
    return str.index_of(s, "42");
}

@export("parse_or_fallback")
func parse_or_fallback(s: str, fb: i64) -> i64 {
    let parsed: ?i64 = str.parse_i64(s);
    if parsed.is_some() {
        return parsed.unwrap_or(fb);
    }
    return fb;
}

@export("fee_bps")
func fee_bps(amount: Money, bps: i64) -> i64 {
    return money_mul_bps(amount, bps).as_i64();
}

@export("arena_bytes_check")
func arena_bytes_check() -> usize {
    var rem: usize = 0;
    arena scratch(128B) {
        let buf: []mut u8 = arena.alloc_bytes(scratch, 24);
        buf[0] = 0x5a;
        rem = arena.remaining(scratch);
    }
    return rem;
}
`
	mod, diags, err := frontend.Compile("prim_gopkg.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	outDir := t.TempDir()
	files, res, err := gopkg.EmitFiles(mod, gopkg.Options{
		PackageName:         "primgopkg",
		ModulePath:          "example.com/primgopkg",
		AllowPureGoFallback: true,
		EmitParityTest:      false,
	})
	if err != nil {
		t.Fatalf("gopkg.EmitFiles: %v", err)
	}
	t.Logf("emitted files=%d asm_kernels=%d purego_only=%v", len(files), len(res.AsmKernels), res.PureGoOnlyFuncs)

	// Audit generated package (must pass hard safety checks AND 100% GoDoc with 0 warnings).
	audit, err := attest.AuditGoPkg(files)
	if err != nil {
		t.Fatalf("AuditGoPkg: %v", err)
	}
	if !audit.OK || audit.Summary["godoc_complete"] != true || audit.Summary["missing_godoc_count"] != 0 || len(audit.Findings) != 0 {
		t.Fatalf("AuditGoPkg failed: ok=%v summary=%+v findings=%+v", audit.OK, audit.Summary, audit.Findings)
	}

	for name, data := range files {
		if err := os.WriteFile(filepath.Join(outDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	driverTest := `package primgopkg

import (
	"math"
	"testing"
)

func TestAllPhase7BPrimitives(t *testing.T) {
	// @grad reverse-mode derivative of x^2 + 3x + 1 at x=4 is 2*4 + 3 = 11.
	dx := []float64{0}
	loss := QuadLossGrad(4.0, dx)
	if math.Abs(loss-29.0) > 1e-9 || math.Abs(dx[0]-11.0) > 1e-9 {
		t.Fatalf("QuadLossGrad(4): loss=%v dx=%v (want 29, 11)", loss, dx[0])
	}

	// @requires / @ensures guards.
	if got := PositiveScale(7); got != 14 {
		t.Fatalf("PositiveScale(7) = %d, want 14", got)
	}
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = PositiveScale(0)
	}()
	if !panicked {
		t.Fatal("expected @requires(n > 0) panic on PositiveScale(0)")
	}

	// vec4f / vec4i SIMD math.
	if got := Vec4Math(1.0, 2.0); math.Abs(float64(got-20.0)) > 1e-5 {
		t.Fatalf("Vec4Math(1,2) = %v, want 20", got)
	}
	if got := Vec4iSum(10); got != 50 {
		t.Fatalf("Vec4iSum(10) = %d, want 50", got)
	}

	// str::* intrinsics + ?i64 parse_i64 + unwrap_or.
	if got := StrOps("kuda-42"); got != 5 {
		t.Fatalf("StrOps(kuda-42) = %d, want 5", got)
	}
	if got := StrOps("nope"); got != -1 {
		t.Fatalf("StrOps(nope) = %d, want -1", got)
	}
	if got := ParseOrFallback("-9223372036854775808", 99); got != math.MinInt64 {
		t.Fatalf("ParseOrFallback(MinInt64) = %d", got)
	}
	if got := ParseOrFallback("9999999999999999999999", 77); got != 77 {
		t.Fatalf("ParseOrFallback(overflow) = %d, want 77", got)
	}
	if got := ParseOrFallback("12x", 55); got != 55 {
		t.Fatalf("ParseOrFallback(12x) = %d, want 55", got)
	}

	// Exact 128-bit overflow-safe money_mul_bps (1e15 * 150 bps = 1.5e13).
	if got := FeeBps(1000000000000000, 150); got != 15000000000000 {
		t.Fatalf("FeeBps(1e15, 150) = %d, want 15000000000000", got)
	}
	if got := FeeBps(1005, 50); got != 5 {
		t.Fatalf("FeeBps(1005, 50) = %d, want 5 (half-away-from-zero)", got)
	}

	// Arena 16B-aligned bump allocator remaining bytes (128 - 24 = 104).
	if got := ArenaBytesCheck(); got != 104 {
		t.Fatalf("ArenaBytesCheck() = %d, want 104", got)
	}
}
`
	if err := os.WriteFile(filepath.Join(outDir, "primitives_generated_test.go"), []byte(driverTest), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = math.Abs

	vetCmd := exec.Command("go", "vet", "./...")
	vetCmd.Dir = outDir
	vetCmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := vetCmd.CombinedOutput(); err != nil {
		t.Fatalf("generated package CGO_ENABLED=0 go vet failed: %v\n%s", err, string(out))
	}

	testCmd := exec.Command("go", "test", "-race", "-v", "-count=1", "./...")
	testCmd.Dir = outDir
	testCmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := testCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated package go test -race failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "TestAllPhase7BPrimitives") {
		t.Fatalf("expected TestAllPhase7BPrimitives in output:\n%s", string(out))
	}
	t.Logf("generated package -race output:\n%s", strings.TrimSpace(string(out)))
}
