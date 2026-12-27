package kudac

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

const numericSource = `pkg numeric
@export("checked")
func checked(x: u8) -> !u8 {
 let c = x.checked_add(1)?
 return c
}
@export("probe")
@deterministic
func probe() -> i32 {
 let x = 255u8
 if x.wrapping_add(1) != 0 { return 1 }
 if x.saturating_mul(2) != 255 { return 2 }
 if x.count_ones() != 8 { return 3 }
 if math.round_even(2.5) != 2.0 { return 4 }
 if math.fma(1.0000000000000002,0.9999999999999998,-1.0) >= 0.0 { return 5 }
 if math.hypot(3.0,4.0) != 5.0 { return 6 }
 if math.f32_bits(math.copysign(0.0f32,-1.0f32)) != 0x80000000 { return 7 }
 let bits = 0x7ff8000000001234u64
 if math.f64_bits(math.f64_from_bits(bits)) != bits { return 8 }
 let p = x.carrying_add(0,true)
 if !p.carry || p.value != 0 { return 9 }
 let q = x.borrowing_sub(255,true)
 if !q.borrow || q.value != 255 { return 10 }
 let wide = x.widening_mul(255)
 if wide.low != 1 || wide.high != 254 { return 11 }
 let a = 0x8000000000000001u64
 if a.rotate_left(65) != 3 || a.mul_high(2) != 1 { return 12 }
 if math.fma(1.00000011920928955078125f32,0.99999988079071044921875f32,-1.0f32) >= 0.0f32 { return 13 }
 if math.round(-2.5) != -3.0 || math.floor(-2.1) != -3.0 { return 14 }
 let signed = -127i8
 if signed.saturating_sub(2) != -128i8 || signed.saturating_mul(-2) != 127i8 { return 15 }
 if signed.wrapping_mul(2) != 2i8 || signed.wrapping_neg() != 127i8 { return 16 }
 let word = 0x1234u16
 if word.to_be().from_le() != 0x3412u16 || word.swap_bytes().from_be() != word { return 17 }
 if word.leading_zeros() != 3 || word.trailing_zeros() != 2 { return 18 }
 if math.min(1.0,math.max(-2.0,-1.0)) != -1.0 { return 19 }
 if math.trunc(-2.25) != -2.0 || math.ceil(-2.25) != -2.0 { return 20 }
 if math.f32_bits(math.f32_from_bits(1)) != 1 { return 21 }
 if math.f64_bits(math.min(-0.0,0.0)) != 0x8000000000000000u64 { return 22 }
 if math.f32_bits(math.max(-0.0f32,0.0f32)) != 0 { return 23 }
 return 0
}
func main() -> i32 { return probe() }
`

func numericCheck(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "num.kd")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	idx, result, err := check.CheckPath(path)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Layer.Close()
	return fmt.Sprint(result.Diagnostics)
}

func TestNumericModes(t *testing.T) {
	src := `pkg modes
@fastmath
func quick(x: f64) -> f64 { return x*x }
@deterministic
func strict(x: f64) -> f64 { return quick(x) }
`
	_, diags, err := frontend.Compile("mode.kd", []byte(src))
	if err == nil || !strings.Contains(fmt.Sprint(diags), "KD2041") {
		t.Fatalf("frontend: %v %v", diags, err)
	}
	if d := numericCheck(t, src); !strings.Contains(d, "KD2041") {
		t.Fatalf("check: %s", d)
	}
}

func TestNumericBackends(t *testing.T) {
	if d := numericCheck(t, numericSource); d != "[]" {
		t.Errorf("check: %s", d)
	}
	m, _, err := frontend.Compile("num.kd", []byte(numericSource))
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, dir string, cmd string, args ...string) {
		t.Helper()
		c := exec.Command(cmd, args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", cmd, err, out)
		}
	}
	write := func(t *testing.T, dir, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("c23", func(t *testing.T) {
		if _, err := c23.FindFTLC(); err != nil {
			t.Skip(err)
		}
		dir := t.TempDir()
		b, err := c23.Build(t.Context(), m, c23.BuildOptions{OutputPath: filepath.Join(dir, "probe"), NoCache: true})
		if err != nil {
			t.Fatal(err)
		}
		if !b.AllZeroAlloc {
			t.Fatal("numeric helpers allocate")
		}
		t.Logf("FTLC allocates: null for %d functions", b.UserFuncCount)
		run(t, dir, b.BinaryPath)
	})
	t.Run("portable", func(t *testing.T) {
		dir := t.TempDir()
		p, err := portable.EmitGoSource(m)
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, "main.go", p)
		run(t, dir, "go", "run", "main.go")
	})
	t.Run("gopkg", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := gopkg.Emit(m, dir, gopkg.Options{AllowPureGoFallback: true}); err != nil {
			t.Fatal(err)
		}
		write(t, dir, "go.mod", []byte("module numeric\ngo 1.24\n"))
		write(t, dir, "probe_test.go", []byte(`package numeric
import "testing"
func TestProbe(t *testing.T){
 if n:=Probe();n!=0{t.Fatal(n)}
 if Checked(255).Err==0 || Checked(1).Val!=2{t.Fatal("checked_add")}
}`))
		run(t, dir, "go", "test", "-count=1")
	})
	t.Run("js", func(t *testing.T) {
		dir := t.TempDir()
		p, err := js.Emit(m, js.Options{})
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, "probe.mjs", append(p, []byte("\nif(checked(255).ok || checked(1).val!==2) throw Error('checked_add'); process.exit(probe());")...))
		run(t, dir, findNodeEmit(t), "probe.mjs")
	})
	t.Run("wasm32", func(t *testing.T) {
		dir := t.TempDir()
		w, err := wasm32.Emit(m)
		if err != nil {
			t.Fatal(err)
		}
		write(t, dir, "probe.wasm", w)
		run(t, dir, findNodeEmit(t), "-e", `const m=new WebAssembly.Instance(new WebAssembly.Module(require("fs").readFileSync("probe.wasm"))).exports;
 if(m.checked(255)!==1n || m.checked(1)!==(2n<<32n))throw Error("checked_add"); process.exit(m.probe())`)
	})
}

func TestNumericSelfHosted(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	var compiler strings.Builder
	compiler.WriteString("pkg kudac\n")
	for _, unit := range []string{"gtsv3", "ast", "sema", "ir", "lower", "emit_c23", "emit_wasm32", "emit_abi", "emit_gopkg", "main"} {
		compiler.WriteString(strings.TrimPrefix(string(cliRead(t, unit+".kd")), "pkg kudac\n"))
		compiler.WriteByte('\n')
	}
	mod, _, err := frontend.Compile("compiler.kd", []byte(compiler.String()))
	if err != nil {
		t.Fatal(err)
	}
	b, err := c23.Build(t.Context(), mod, c23.BuildOptions{OutputPath: filepath.Join(dir, "kudac")})
	if err != nil {
		t.Fatal(err)
	}
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	blob, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatal(err)
	}
	cliWrite(t, filepath.Join(dir, "grammar.bin"), blob)
	cliWrite(t, filepath.Join(dir, "n.kd"), []byte(`pkg numeric
@deterministic
func probe(x: u64) -> u64 {
 let v = math.f64_from_bits(x)
 return math.f64_bits(math.abs(v)).wrapping_add(1u64)
}
`))
	run := func(cmd string, args ...string) {
		t.Helper()
		c := exec.Command(cmd, args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", cmd, args, err, out)
		}
	}
	for _, ext := range []string{"c", "wasm", "go"} {
		run(b.BinaryPath, "n.kd", "n."+ext, "grammar.bin")
	}
	cpath := filepath.Join(dir, "n.c")
	cliWrite(t, cpath, append(cliRead(t, cpath), []byte("\nint main(void){return fn0(0x8000000000000001ULL)!=2;}\n")...))
	run(ftlc, "-std=gnu23", "-O3", "n.c", "-o", "n")
	run(filepath.Join(dir, "n"))
	run(findNodeEmit(t), "-e", `const m=new WebAssembly.Instance(new WebAssembly.Module(require("fs").readFileSync("n.wasm"))).exports; if(m.fn0(0x8000000000000001n)!==2n) throw Error("bits")`)
	cliWrite(t, filepath.Join(dir, "n_test.go"), []byte("package numeric\nimport \"testing\"\nfunc TestBits(t *testing.T){if probe(0x8000000000000001)!=2{t.Fatal(\"bits\")}}"))
	run("go", "test", "n.go", "n_test.go")
}
