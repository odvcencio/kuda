package gopkg_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func checkScalarMath(t *testing.T, source string) []check.FileDiag {
	t.Helper()
	path := filepath.Join(t.TempDir(), "scalar.kd")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	index, result, err := check.CheckPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Layer.Close()
	return result.Diagnostics
}

func TestScalarMathGoPkg(t *testing.T) {
	const source = `pkg scalar
func Norm(x: f64, y: f64) -> f64 { return math.sqrt(x*x + y*y) }
func FastPower(x: f32) -> f32 { return math.f32_exp2_approx(x) }
func FastExp(x: f32) -> f32 { return math.f32_exp_approx(x) }
func Root(x: f64) -> f64 { return sqrt(x) }
func Limit(x: f64, y: f64) -> f64 { return math.max(math.abs(x), math.min(y, 2.0)) }
func Radius(x: f64, y: f64) -> f64 { return math.hypot(x, y) }
func Mixed(x: f32, y: f64) -> f64 { return math.hypot(x, y) }
func LowerMixed(x: f32, y: f64) -> f64 { return min(x, y) }
func UpperMixed(x: f32, y: f64) -> f64 { return max(x, y) }
func LowerSmall(x: f32) -> f32 { return min(((-1.5)), x) }
func UpperSmall(x: f32) -> f32 { return math.max(((-1.5)), x) }
func Bounds(min: f64, max: f64) -> f64 { return math.max(min, math.min(max, 2.0)) }
func Angle(x: f64) -> f64 { return math.sin(x) + math.cos(x) + math.tan(x) }
func Small(x: f32, y: f32) -> f32 {
    let tangent = math.tan(x)
    let length = math.hypot(x, y)
    return math.sqrt(length) + tangent
}
func sin(x: f64) -> f64 { return x + 7.0 }
func Shadow(x: f64) -> f64 { return sin(x) }
func Parameter(math: f64) -> f64 { return sqrt(math) }
`
	if diags := checkScalarMath(t, source); len(diags) != 0 {
		t.Errorf("check: %v", diags)
	}
	mod, diags, err := frontend.Compile("scalar.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	const driver = `package scalar
import (
    "math"
    "testing"
)
func TestFastPower(t *testing.T) {
    compare:=func(op string,x,got,want float32) {
        a,b:=int64(math.Float32bits(got)),int64(math.Float32bits(want))
        if math.IsNaN(float64(want)) {
            if !math.IsNaN(float64(got)) { t.Fatal("lost NaN") }
        } else if a-b>1 || b-a>1 || (want==0 || math.IsInf(float64(want),0)) && a!=b {
            t.Fatalf("%s(%g) got %g, want %g",op,x,got,want)
        }
    }
    check:=func(x float32){
        compare("exp2",x,FastPower(x),float32(math.Exp2(float64(x))))
        compare("exp",x,FastExp(x),float32(math.Exp(float64(x))))
    }
    for i:=-151*256;i<=129*256;i++{check(float32(i)/256)}
    for _,x:=range []float32{float32(math.Inf(-1)),float32(math.Inf(1)),float32(math.NaN()),-150,-149,-126,-150*math.Ln2,-149*math.Ln2,-126*math.Ln2,0,128*math.Ln2,127,128}{
        check(x)
        check(math.Nextafter32(x,0))
        check(math.Nextafter32(x,-200))
        check(math.Nextafter32(x,200))
    }
}
func TestResults(t *testing.T) {
    if Norm(3, 4) != 5 || Root(16) != 4 || Limit(-0.25, 5) != 2 || Limit(-4, 1) != 4 {
        t.Fatal("incorrect root or bounds")
    }
    if Shadow(3) != 10 || Parameter(64) != 8 {
        t.Fatal("math call shadowed a user definition")
    }
    if Mixed(1, 0.25) != math.Hypot(1, 0.25) {
        t.Fatal("mixed precision rounded the result to f32")
    }
    y := 1 + 0x1p-32
    if LowerMixed(2, y) != y || UpperMixed(1, y) != y || LowerSmall(-2) != -2 || UpperSmall(-2) != -1.5 {
        t.Fatal("bounds lost operand precision")
    }
    if Bounds(-1, 3) != 2 || !math.IsNaN(LowerMixed(float32(math.Inf(-1)), math.NaN())) || !math.IsNaN(UpperMixed(float32(math.Inf(1)), math.NaN())) {
        t.Fatal("incorrect bounds or NaN handling")
    }
    negativeZero := math.Copysign(0, -1)
    if !math.Signbit(LowerMixed(0, negativeZero)) || math.Signbit(UpperMixed(0, negativeZero)) {
        t.Fatal("lost signed zero")
    }
    for _, x := range []float64{-0.25, 0, 0.25, 1.5} {
        if got, want := Angle(x), math.Sin(x)+math.Cos(x)+math.Tan(x); got != want {
            t.Fatalf("angle(%g) = %g, want %g", x, got, want)
        }
        length := float32(math.Hypot(x, 1.5))
        if got, want := Small(float32(x), 1.5), float32(math.Sqrt(float64(length)))+float32(math.Tan(x)); got != want {
            t.Fatalf("small(%g) = %g, want %g", x, got, want)
        }
    }
    if Radius(3e250, 4e250) != math.Hypot(3e250, 4e250) || !math.IsNaN(Root(-1)) {
        t.Fatal("overflow or domain behavior changed")
    }
}
`
	runScalarMathGoPkg(t, mod, driver)
}

func runScalarMathGoPkg(t *testing.T, mod *ir.Module, driver string) {
	t.Helper()
	for _, mode := range []string{"purego", "fallback"} {
		t.Run(mode, func(t *testing.T) {
			out := t.TempDir()
			_, err := gopkg.Emit(mod, out, gopkg.Options{
				ModulePath: "example.com/scalar", PureGoOnly: mode == "purego",
				AllowPureGoFallback: true, FTLCPath: filepath.Join(out, "missing-ftlc"),
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, "scalar_test.go"), []byte(driver), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("go", "test", "-count=1", ".")
			cmd.Dir = out
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
			if log, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generated package: %v\n%s", err, log)
			}
		})
	}
}

func TestScalarMathGoPkgExpDiagnostics(t *testing.T) {
	for _, op := range []string{"f32_exp2_approx", "f32_exp_approx"} {
		for _, tc := range []struct{ args, code string }{
			{"", "KD2040"},
			{"1.0f32,1.0f32", "KD2040"},
			{"x", "KD2004"},
			{"true", "KD2004"},
			{"1u32", "KD2004"},
		} {
			src := "pkg scalar\nfunc Bad(x: f64) -> f32 { return math." + op + "(" + tc.args + ") }\n"
			if d := checkScalarMath(t, src); len(d) != 1 || d[0].Diag.Code != tc.code {
				t.Errorf("check %q: want %s, got %v", tc.args, tc.code, d)
			}
			if _, d, err := frontend.Compile("scalar.kd", []byte(src)); err == nil || len(d) != 1 || d[0].Code != tc.code {
				t.Errorf("compile %q: want %s, got %v", tc.args, tc.code, d)
			}
		}
	}
}

func TestScalarMathGoPkgDiagnostics(t *testing.T) {
	for _, tc := range []struct{ call, code string }{
		{"math.tan()", "KD2040"},
		{"math.hypot(x)", "KD2040"},
		{"math.cos(true)", "KD2015"},
		{"math.hypot(x, false)", "KD2015"},
		{"math.sqrt(x, x)", "KD2040"},
		{"math.abs(1i32)", "KD2015"},
		{"math.min(x, 1u32)", "KD2015"},
		{"sqrt(true)", "KD2015"},
		{"math.sqrt(true)", "KD2015"},
		{"abs((1i32))", "KD2015"},
		{"sin()", "KD2040"},
		{"cos(x, x)", "KD2040"},
		{"min(x)", "KD2040"},
		{"max(x, false)", "KD2015"},
		{"min(x, 1u32)", "KD2015"},
	} {
		t.Run(tc.call, func(t *testing.T) {
			src := "pkg scalar\nfunc Bad(x: f64) -> f64 { return " + tc.call + " }\n"
			if d := checkScalarMath(t, src); len(d) != 1 || d[0].Diag.Code != tc.code {
				t.Errorf("check: want %s, got %v", tc.code, d)
			}
			_, d, err := frontend.Compile("scalar.kd", []byte(src))
			if err == nil || len(d) != 1 || d[0].Code != tc.code {
				t.Errorf("compile: want %s, got %v", tc.code, d)
			}
		})
	}
}

func TestScalarMathGoPkgPreservesPreludeAndAliasChecks(t *testing.T) {
	const source = `pkg aliases
import std.core as math
func Lower(x: i32, y: i32) -> i32 { return min(x, y) }
func Upper(x: i32, y: i32) -> i32 { return max(x, y) }
func Floor(x: i64) -> i64 { return max(((0)), x) }
func Bounded(x: i64) -> i64 { return math.ClampI64(x, 0, 2) }
`
	if diags := checkScalarMath(t, source); len(diags) != 0 {
		t.Errorf("prelude or import shadowed: %v", diags)
	}
	if _, diags, err := frontend.Compile("aliases.kd", []byte(source)); err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	// Resolve the real import before executing the generated package.
	root := filepath.Join(t.TempDir(), "aliases")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "aliases.kd"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	mod, _, err := pkg.CompilePackage(root, pkg.Options{DisableCache: true, Target: ir.TargetGoPkg})
	if err != nil {
		t.Fatal(err)
	}
	runScalarMathGoPkg(t, mod, `package aliases
import "testing"
func TestAliases(t *testing.T) {
    if Lower(-4, 7) != -4 || Upper(-4, 7) != 7 || Floor(1<<60+1) != 1<<60+1 || Floor(-1) != 0 || Bounded(4) != 2 {
        t.Fatal("integer prelude or aliased import changed")
    }
}
`)
}

func TestScalarMathGoPkgAliasedCallIsExternal(t *testing.T) {
	const src = `pkg scalar
import geometry as math
func Custom(x: bool) -> f64 { return math.abs(x) }
func Aliased(x: f64) -> [2]f64 { return [math.sin(x), math.cos(x)] }
`
	mod, diags, err := frontend.Compile("scalar.kd", []byte(src))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(src), diags))
	}
	ret := mod.FuncByName("Custom").Body[0].(*ir.Return)
	call, ok := ret.Val.(*ir.Call)
	if !ok || !call.IsExtern || call.FuncName != "geometry::abs" {
		t.Fatalf("aliased external lowered as %#v", ret.Val)
	}
	// The unresolved import must retain both external calls even with an
	// otherwise eligible literal.
	out := t.TempDir()
	if _, err := gopkg.Emit(mod, out, gopkg.Options{PureGoOnly: true}); err != nil {
		t.Fatal(err)
	}
	generated, err := os.ReadFile(filepath.Join(out, "scalar_mir_purego.go"))
	if err != nil {
		t.Fatal(err)
	}
	code := string(generated)
	if strings.Contains(code, "math.Sincos(") || !strings.Contains(code, "geometrysin(x)") || !strings.Contains(code, "geometrycos(x)") {
		t.Fatal("an aliased function was replaced by a builtin")
	}
}

func TestScalarMathGoPkgUserFunctions(t *testing.T) {
	const source = `pkg scalar
func abs(x: bool) -> f64 {
    if x { return 23.0 }
    return 1.0
}
func min(x: bool) -> f64 { return abs(x) + 4.0 }
func max(x: bool, y: f64) -> f64 { return min(x) - y }
func Custom() -> f64 { return max(true, 2.0) }
`
	if diags := checkScalarMath(t, source); len(diags) != 0 {
		t.Errorf("user function shadowed: %v", diags)
	}
	mod, diags, err := frontend.Compile("scalar.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	runScalarMathGoPkg(t, mod, `package scalar
import "testing"
func TestCustom(t *testing.T) {
    if Custom() != 25 { t.Fatal("builtin replaced user function") }
}
`)
}

func TestScalarMathGoPkgPairedSincos(t *testing.T) {
	const source = `pkg scalar
@repr(c)
struct Axis {
    sine: f64,
    cosine: f64,
}
func Pair(angle: f64) -> [2]f64 { return [math.sin(angle), math.cos(angle)] }
func Local(angle: f64) -> [2]f64 {
    let pair = [math.sin(angle), math.cos(angle)]
    return pair
}
func Turn(angle: f64) -> Axis {
    if angle == 0.0 {
        return Axis.{ sine: 0.0, cosine: 1.0 }
    }
    return Axis.{ sine: math.sin(angle), cosine: math.cos(angle) }
}
func Half(angle: f64) -> [2]f64 {
    let a = angle * 0.5
    let y = sin(a)
    let w = cos(a)
    return [y, w]
}
`
	mod, diags, err := frontend.Compile("scalar.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	runScalarMathGoPkg(t, mod, `package scalar
import (
    "math"
    "os"
    "strings"
    "testing"
)
func TestResults(t *testing.T) {
    source, err := os.ReadFile("scalar_mir_purego.go")
    if err != nil { t.Fatal(err) }
    if strings.Count(string(source), "kdPureSincos64(") != 5 || !strings.Contains(string(source), "math.Sincos(") {
        t.Fatal("expected a shared paired trig helper and four paired calls")
    }
    bits := math.Float64bits
    check := func(x, s, c float64) {
        t.Helper()
        if bits(s) != bits(math.Sin(x)) || bits(c) != bits(math.Cos(x)) {
            t.Fatalf("angle %#x: got [%#x %#x], want [%#x %#x]", bits(x), bits(s), bits(c), bits(math.Sin(x)), bits(math.Cos(x)))
        }
    }
    for _, x := range []float64{0, math.Copysign(0, -1), .5, -1.18, math.Pi/2, math.Pi, math.SmallestNonzeroFloat64,
        math.MaxFloat64, math.Inf(1), math.Inf(-1), math.Float64frombits(0xfff8000000000042), math.Float64frombits(0x7ff0000000000003)} {
        p := Pair(x)
        check(x, p[0], p[1])
        local := Local(x)
        check(x, local[0], local[1])
        a := Turn(x)
        if x == 0 { check(0, a.Sine, a.Cosine) } else { check(x, a.Sine, a.Cosine) }
        h := Half(x)
        check(x*0.5, h[0], h[1])
    }
}
`)
}

func TestScalarMathGoPkgSeparateTrig(t *testing.T) {
	const source = `pkg scalar
func sin(x: f64) -> f64 { return x + 7.0 }
func Shadow(x: f64) -> [2]f64 { return [sin(x), cos(x)] }
func Distinct(x: f64, y: f64) -> [2]f64 { return [math.sin(x), math.cos(y)] }
func Small(x: f32) -> [2]f32 { return [math.sin(x), math.cos(x)] }
func Reserved(kdPureSincos64: f64) -> [2]f64 {
    return [math.sin(kdPureSincos64), math.cos(kdPureSincos64)]
}
func Intervening(x: f64) -> [2]f64 {
    let s = math.sin(x)
    let t = x * x
    let c = math.cos(x)
    return [s, t + c]
}
func Changed(x: f64) -> [2]f64 {
    var a = x
    a = math.sin(a)
    let c = math.cos(a)
    return [a, c]
}
func advance(v: []mut f64) -> f64 {
    v[0] = v[0] + 1.0
    return v[0]
}
func Twice(v: []mut f64) -> [2]f64 {
    return [math.sin(advance(v)), math.cos(advance(v))]
}
`
	mod, diags, err := frontend.Compile("scalar.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	runScalarMathGoPkg(t, mod, `package scalar
import (
    "math"
    "os"
    "strings"
    "testing"
)
func TestResults(t *testing.T) {
    source, err := os.ReadFile("scalar_mir_purego.go")
    if err != nil { t.Fatal(err) }
    if strings.Contains(string(source), "math.Sincos(") { t.Fatal("unrelated calls paired") }
    if Shadow(1) != [2]float64{8, math.Cos(1)} || Distinct(1, 2) != [2]float64{math.Sin(1), math.Cos(2)} ||
        Small(1) != [2]float32{float32(math.Sin(1)), float32(math.Cos(1))} ||
        Reserved(1) != [2]float64{math.Sin(1), math.Cos(1)} ||
        Intervening(1) != [2]float64{math.Sin(1), 1 + math.Cos(1)} ||
        Changed(1) != [2]float64{math.Sin(1), math.Cos(math.Sin(1))} {
        t.Fatal("shadow, operand, precision or local update changed")
    }
    v := []float64{0}
    if Twice(v) != [2]float64{math.Sin(1), math.Cos(2)} || v[0] != 2 { t.Fatal("call evaluation changed") }
}
`)
}
