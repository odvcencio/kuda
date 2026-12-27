package sci

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	c23 "github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
)

func TestGradMIRTypedMath(t *testing.T) {
	const src = `pkg typed_grad
@grad
func Piece(x: f32) -> f32 {
    let y: f32 = x - 1.0;
    if math.abs(y) > 1.0 {
        return math.sqrt(math.abs(y));
    } else {
        return -0.0;
    }
}
@grad
func Nested(x: f64) -> f64 {
    let scale: f64 = math.f64_from_bits(4611686018427387904u64);
    return math.sqrt(scale + math.abs(math.sin(x)));
}
@grad
func Clamped(x: f64) -> f64 {
    return math.max(-0.0, math.min(x, 2.0));
}
`
	for _, mode := range []string{"frontend", "standalone"} {
		t.Run(mode, func(t *testing.T) {
			source := src
			if mode == "standalone" {
				source = strings.ReplaceAll(source, "@grad\n", "")
			}
			mod, ds, err := frontend.Compile("typed_grad.kd", []byte(source))
			if err != nil || len(ds) > 0 {
				t.Fatalf("compile: %v %v", err, ds)
			}
			if mode == "standalone" {
				for _, name := range []string{"Piece", "Nested", "Clamped"} {
					fn, err := DifferentiateFunc(mod, name)
					if err != nil {
						t.Fatal(err)
					}
					mod.Funcs = append(mod.Funcs, fn)
				}
			}
			artifact, err := wasm32.EmitArtifact(mod)
			if err != nil {
				t.Fatal(err)
			}
			if imports, _, _, err := inspectWasmModule(artifact.Bytes); err != nil || imports != 0 {
				t.Fatalf("freestanding wasm: %d imports, err=%v", imports, err)
			}
			c, err := c23.Emit(mod, c23.Options{})
			if err != nil {
				t.Fatal(err)
			}
			ftlc := findFTLC()
			if ftlc == "" {
				t.Skip("ftlc not found")
			}
			const driver = `
int main(void) {
    float dx = 0;
    kd_slice_mut_f32 gf = {&dx, 1};
    if (Piece_grad(-3, gf) != 2 || dx != -0.25f) return 1;
    if (Piece_grad(5, gf) != 2 || dx != 0.25f) return 2;
    if (kd_f32_bits(Piece_grad(1, gf)) != 0x80000000u || dx != 0) return 3;
    double d = 0;
    kd_slice_mut_f64 gd = {&d, 1};
    double y = Nested_grad(-0.523598775598298873, gd); /* -pi/6 */
    if (!(fabs(y - sqrt(2.5)) < 1e-11 && fabs(d + sqrt(3.0) / (4 * sqrt(2.5))) < 1e-11)) return 4;
    if (Clamped_grad(1, gd) != 1 || d != 1) return 5;
    if (Clamped_grad(3, gd) != 2 || d != 0) return 6;
    if (kd_f64_bits(Clamped_grad(-1, gd)) != 0x8000000000000000ULL || d != 0) return 7;
    return 0;
}
`
			bin := filepath.Join(t.TempDir(), "typed_grad")
			if err := os.WriteFile(bin+".c", []byte(c.Source+driver), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", bin+".c", "-o", bin).CombinedOutput(); err != nil {
				t.Fatalf("compile: %v\n%s", err, out)
			}
			if out, err := exec.Command(bin).CombinedOutput(); err != nil {
				t.Fatalf("typed gradient: %v\n%s", err, out)
			}
		})
	}
}

func TestGradMIRRejectsDynamicBitcast(t *testing.T) {
	const src = `pkg bits
func Bits(x: f64) -> f64 { return math.f64_from_bits(math.f64_bits(x)); }
`
	mod, ds, err := frontend.Compile("bits.kd", []byte(src))
	if err != nil || len(ds) > 0 {
		t.Fatalf("compile: %v %v", err, ds)
	}
	_, err = DifferentiateFunc(mod, "Bits")
	if err == nil || !strings.Contains(err.Error(), "from_bits") {
		t.Fatalf("standalone dynamic bitcast: %v", err)
	}
	_, _, err = frontend.Compile("bits.kd", []byte(strings.Replace(src, "func Bits", "@grad\nfunc Bits", 1)))
	if err == nil || !strings.Contains(err.Error(), "from_bits") {
		t.Fatalf("frontend dynamic bitcast: %v", err)
	}
}

func TestGradMIRRejectsNumericLookalike(t *testing.T) {
	// Even a matching source filename, helper name and signature don't make
	// this user function a differentiable builtin.
	const src = `pkg numeric
func __kd_num_f64_min(x: f64, y: f64) -> f64 { return x + y; }
func Loss(x: f64) -> f64 { return __kd_num_f64_min(x, 2.0); }
`
	mod, ds, err := frontend.Compile("numeric.kd", []byte(src))
	if err != nil || len(ds) > 0 {
		t.Fatalf("compile: %v %v", err, ds)
	}
	_, err = DifferentiateFunc(mod, "Loss")
	if err == nil || !strings.Contains(err.Error(), "unsupported call") {
		t.Fatalf("standalone differentiated a user function as min: %v", err)
	}
	_, _, err = frontend.Compile("numeric.kd", []byte(strings.Replace(src, "func Loss", "@grad\nfunc Loss", 1)))
	if err == nil || !strings.Contains(err.Error(), "unsupported call") {
		t.Fatalf("frontend differentiated a user function as min: %v", err)
	}
}
