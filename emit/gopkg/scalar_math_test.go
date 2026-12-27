package gopkg_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/frontend"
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
func Root(x: f64) -> f64 { return sqrt(x) }
func Limit(x: f64, y: f64) -> f64 { return math.max(math.abs(x), math.min(y, 2.0)) }
func Radius(x: f64, y: f64) -> f64 { return math.hypot(x, y) }
func Mixed(x: f32, y: f64) -> f64 { return math.hypot(x, y) }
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

func TestScalarMathGoPkgDiagnostics(t *testing.T) {
	for _, tc := range []struct{ call, code string }{
		{"math.tan()", "KD2040"},
		{"math.hypot(x)", "KD2040"},
		{"math.cos(true)", "KD2015"},
		{"math.hypot(x, false)", "KD2015"},
		{"math.sqrt(x, x)", "KD2040"},
		{"math.abs(1i32)", "KD2015"},
		{"math.min(x, 1u32)", "KD2015"},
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
func Bounded(x: i64) -> i64 { return math.ClampI64(x, 0, 2) }
`
	if diags := checkScalarMath(t, source); len(diags) != 0 {
		t.Fatalf("prelude or import shadowed: %v", diags)
	}
}
