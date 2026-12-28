package emit_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// Exercise the same checked calls through four executable backends. Parameters
// keep libm calls live at -O0 and expose mixed-width Wasm import mismatches.
func TestScalarMathTargets(t *testing.T) {
	const source = `pkg main
func sin(x: f64) -> f64 { return x + 7.0 }
func small(x: f32, y: f32) -> i32 {
    let h = math.hypot(x, y)
    let t = math.tan(x)
    if h != 5.0 { return 1 }
    if t < -0.142547 || t > -0.142546 { return 2 }
    if math.sqrt(y) != 2.0 || math.min(x, y) != x { return 3 }
    return 0
}
func check(x: f32, y: f64, z: f64, big: f64) -> i32 {
    if sin(y) != y + 7.0 { return 4 }
    if math.abs(math.sin(y) - math.tan(y)*cos(y)) > 0.000000000001 { return 5 }
    if min(x, y) != y || math.max(y, z) != y { return 6 }
    if math.hypot(x, y) <= sqrt(z + 10.0) || math.hypot(y, x) != math.hypot(x, y) { return 7 }
    let h = math.hypot(big, big)
    if h != h || h < big*1.41 || h > big*1.42 { return 8 }
    let inf = y / z
    let nan = z / z
    if math.hypot(inf, nan) != inf { return 9 }
    let n = math.hypot(nan, y)
    if n == n { return 10 }
    let t = math.tan(inf)
    if t == t { return 11 }
    if max(2, -1) != 2 || abs(-y) != y { return 12 }
    if math.min(-inf, nan) == -inf || math.max(nan, inf) == inf { return 13 }
    if y / min(z, -z) != -inf || y / max(-z, z) != inf { return 14 }
    return 0
}
func wide(a: i64, b: i64) -> i32 {
    if min(a, b) != b || max(b, a) != a { return 15 }
    return 0
}
func main() -> i32 {
    let rc = small(3.0, 4.0)
    if rc != 0 { return rc }
    let bounds = wide(9007199254740993, -9007199254740992)
    if bounds != 0 { return bounds }
    return check(3.0, 1.000000001, 0.0, 1.0e200)
}
`
	mod, diags, err := frontend.Compile("math.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	mod.FuncByName("main").Pub = true
	if got := wasm32.HostMathImports(mod); !slices.Equal(got, []string{"tan", "sin", "cos"}) {
		t.Errorf("Wasm scalar host bindings = %v", got)
	}
	if _, err := c23.EmitFreestandingC23(mod, c23.DefaultFreestandingOptions()); err == nil || !strings.Contains(err.Error(), "tan") {
		t.Errorf("expected freestanding C23 diagnostic naming tan, got %v", err)
	}
	testExecutableTargets(t, mod)
}

func TestScalarExp2Targets(t *testing.T) {
	const source = `pkg main
func check(x: f32) -> i32 {
    if math.f32_exp2_approx(3) != 8.0f32 { return 8 }
    if math.f32_exp2_approx(-3) != 0.125f32 { return 9 }
    if math.f64_bits(3) != math.f64_bits(3.0) { return 10 }
    // Just above the midpoint between two f32 values. An intermediate
    // rounding to f64 would lose the final bit and choose the lower one.
    if math.f32_bits(9007199791611905) != 0x5a000001u32 { return 11 }
    if math.f32_exp2_approx(x) != 8.0f32 { return 1 }
    if math.f32_exp2_approx(-x) != 0.125f32 { return 2 }
    let y = math.f32_exp2_approx(-x / 2.0f32)
    if y < 0.3535533f32 || y > 0.3535535f32 { return 3 }
    if math.f32_bits(math.f32_exp2_approx(-149.0f32)) != 1u32 { return 4 }
    if math.f32_bits(math.f32_exp2_approx(-150.0f32)) != 0u32 { return 5 }
    if math.f32_bits(math.f32_exp2_approx(128.0f32)) != 2139095040u32 { return 6 }
    let z = math.f32_exp2_approx(math.f32_from_bits(2143289344u32))
    if z == z { return 7 }
    if math.f32_exp_approx(0) != 1.0f32 { return 12 }
    let pos = math.f32_exp_approx(x)
    if pos != pos || pos < 20.08553f32 || pos > 20.08554f32 { return 13 }
    let neg = math.f32_exp_approx(-x)
    if neg != neg || neg < 0.049787f32 || neg > 0.049788f32 { return 14 }
    if math.f32_bits(math.f32_exp_approx(-103.0f32)) != 1u32 { return 15 }
    if math.f32_bits(math.f32_exp_approx(-104.0f32)) != 0u32 { return 16 }
    if math.f32_bits(math.f32_exp_approx(89.0f32)) != 2139095040u32 { return 17 }
    let nan = math.f32_exp_approx(z)
    if nan == nan { return 18 }
    return 0
}
func main() -> i32 { return check(3.0f32) }
`
	mod, diags, err := frontend.Compile("exp2.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	mod.FuncByName("main").Pub = true
	testExecutableTargets(t, mod)
}

func testExecutableTargets(t *testing.T, mod *ir.Module) {
	t.Helper()
	run := func(t *testing.T, cmd *exec.Cmd) {
		t.Helper()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	for _, compiler := range []c23.CompilerKind{c23.CompilerGCC, c23.CompilerFTLC} {
		t.Run("C23/"+string(compiler), func(t *testing.T) {
			if compiler == c23.CompilerFTLC && (runtime.GOOS != "linux" || runtime.GOARCH != "amd64") {
				t.Skip("ftlc targets linux/amd64")
			}
			if _, err := exec.LookPath(string(compiler)); err != nil {
				t.Skip(err)
			}
			path := filepath.Join(t.TempDir(), "math")
			_, err := c23.BuildNative(t.Context(), mod, c23.NativeBuildOptions{
				Compiler: compiler, Platform: c23.HostPlatform(), OptLevel: "-O0", OutputPath: path,
			})
			if err != nil {
				t.Fatal(err)
			}
			run(t, exec.CommandContext(t.Context(), path))
		})
	}
	t.Run("portable", func(t *testing.T) {
		target, err := portable.ParseTarget(runtime.GOOS + "/" + runtime.GOARCH)
		if err != nil {
			t.Skip(err)
		}
		path := filepath.Join(t.TempDir(), "math"+target.ExeSuffix())
		_, err = portable.BuildExecutable(t.Context(), mod, portable.BuildOptions{Target: target, OutputPath: path})
		if err != nil {
			t.Fatal(err)
		}
		run(t, exec.CommandContext(t.Context(), path))
	})
	for _, backend := range []string{"js", "wasm32"} {
		t.Run(backend, func(t *testing.T) {
			if _, err := exec.LookPath("node"); err != nil {
				t.Skip(err)
			}
			var code []byte
			var err error
			cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-")
			if backend == "js" {
				code, err = js.Emit(mod, js.Options{Minify: true})
				code = append(code, "\nprocess.exit(main());"...)
			} else {
				var bin []byte
				bin, err = wasm32.Emit(mod)
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(t.TempDir(), "math.wasm")
				if err := os.WriteFile(path, bin, 0600); err != nil {
					t.Fatal(err)
				}
				cmd.Args = append(cmd.Args, path)
				code, err = js.EmitCapBridge(mod, true)
				code = append(code, `
import {readFileSync} from 'node:fs';
const api = await instantiateWasm(readFileSync(process.argv[2]));
process.exit(api.main());`...)
			}
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stdin = bytes.NewReader(code)
			run(t, cmd)
		})
	}
}

func TestScalarMathNativeOnlyWasm(t *testing.T) {
	const source = `pkg main
func sin(x: f64) -> f64 { return x + 1.0 }
func unused(x: f64) -> f64 { return math.tan(x) }
func main() -> i32 {
    if math.sqrt(math.abs(sin(3.0))) != 2.0 { return 1 }
    return min(0, max(3, 2))
}
`
	mod, diags, err := frontend.Compile("bounds.kd", []byte(source))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(source), diags))
	}
	bin, err := wasm32.Emit(mod)
	if err != nil {
		t.Fatal(err)
	}
	bridge, err := js.EmitCapBridge(mod, false)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(bin, []byte(wasm32.HostMathModule)) || bytes.Contains(bridge, []byte(wasm32.HostMathModule)) {
		t.Fatal("native instructions, dead calls and local functions must keep the module free of host math imports")
	}
}
