package parity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/odvcencio/kuda/bootstrap/ddc"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kudac"
)

// These programs also run in the full backend, cache and optimization
// matrices. Keep each probe self-contained, in pkg probe, returning i64.
func kernelCorpus() []program {
	return []program{
		{"ieee_invalid", "i64", `pkg probe
var count:i64
func read(x:i64)->f64 {count=count+1; return (x-3) as f64}
`, `
    let z = (x - 3) as f64
    let p = 1.0 / z
    let n = math.f64_from_bits(0x7ff8000000000042u64)
    let f = z as f32
    if math.f64_bits(read(x)/read(x)) != 0xfff8000000000000u64 || count != 2 {return 1}
    if math.f64_bits(p+(-p)) != 0xfff8000000000000u64 {return 2}
    if math.f64_bits(p-p) != 0xfff8000000000000u64 {return 3}
    if math.f64_bits(z*p) != 0xfff8000000000000u64 {return 4}
    if math.f64_bits(math.sqrt(z-1.0)) != 0xfff8000000000000u64 {return 5}
    if math.f64_bits(n + z) != 0x7ff8000000000042u64 {return 6}
    if math.f64_bits(n / z) != 0x7ff8000000000042u64 {return 7}
    if math.f32_bits(f/f) != 0xffc00000u32 {return 8}
    if math.f32_bits(math.sqrt(f-2.0f32)) != 0xffc00000u32 {return 9}
    return 42
`, 42},

		{"typed_bindings", "i64", `pkg probe
const Rate:f64=44100
const Half:f64=1/2
const Gain:f32=16777217.0
const Delta:f32=(16777216.0+1.0)-16777216.0
var offset:f64=7/2
var first:f32=16777219
`, `
    let local:f64=1/4
    if Rate!=44100.0 {return 1}
    if Half!=0.5 {return 2}
    if Gain!=16777216.0f32 {return 3}
    if Delta!=0.0f32 {return 4}
    if offset!=3.5 {return 5}
    if first!=16777220.0f32 {return 6}
    if local!=0.25 {return 7}
    return (Rate*Half) as i64+x
`, 22053},
		{"typed_cast", "i64", `pkg probe
const One:f32=1
const Two:f64 = 2
const Quotient:f64=One as f64 / Two
const Extra:f32 = (16777217.0f64-16777216.0f64) as f32
const Truncated:f64 = (1/2) as f64
`, `
    if Quotient!=0.5 { return 1 }
    if Extra!=1.0f32 { return 2 }
    if Truncated!=0.0 { return 3 }
    return x
`, 3},
		{"typed_limits", "i64", `pkg probe
const Above:f32 = 4.0e38
var low:f64 = -1.8e308
`, `
    if math.f32_bits(Above) != 0x7f800000u32 {return 1}
    if math.f64_bits(low) != 0xfff0000000000000u64 {return 2}
    if math.f32_bits(-4.0e38f32) != 0xff800000u32 {return 3}
    if math.f64_bits(9.0e400) != 0x7ff0000000000000u64 {return 4}
    if math.f32_bits(-1.0e-55f32) != 0x80000000u32 {return 5}
    return x
`, 3},
		{"typed_decimal_ties", "i64", `pkg probe
const Mid:f32 = 1.000000059604644775390625
const Above:f32 = 1.00000005960464477539062500001
const Below:f32 = 1.00000005960464477539062499999
const Wider:f64 = 1.00000000000000011102230246251565404236316680908203126
const Narrow:f32 = 1.00000005960464477539062500001f64 as f32
`, `
    if math.f32_bits(Mid) != 0x3f800000u32 {return 1}
    if math.f32_bits(Above) != 0x3f800001u32 {return 2}
    if math.f32_bits(Below) != 0x3f800000u32 {return 3}
    if math.f64_bits(Wider) != 0x3ff0000000000001u64 {return 4}
    if math.f32_bits(Narrow) != 0x3f800000u32 {return 5}
    if math.f32_bits(1.000000059604644775390625001f32) != 0x3f800001u32 {return 6}
    if math.f64_bits(4.9406564584124654e-324) != 1u64 {return 7}
    if math.f64_bits(1.7976931348623157e308) != 0x7fefffffffffffffu64 {return 8}
    return x
`, 3},
		{"ieee_rounding", "i64", `pkg probe
const Neg:f64 = -0.0
var sign:f32 = -0.0f32
`, `
    if math.floor(-2.25) != -3.0 || math.ceil(-2.25) != -2.0 || math.trunc(-2.25) != -2.0 { return 1 }
    if math.round_even(2.5) != 2.0 || math.round(2.5) != 3.0 || math.round(-2.5) != -3.0 { return 2 }
    if math.f32_bits(math.trunc(-0.125f32)) != 0x80000000u32 { return 3 }
    if math.f64_bits(math.min(-0.0, 0.0)) != 0x8000000000000000u64 { return 4 }
    if math.f32_bits(math.max(-0.0f32, 0.0f32)) != 0u32 { return 5 }
    if math.copysign(2.25, -0.0) != -2.25 { return 6 }
    if math.round(math.f64_from_bits(0x3fdfffffffffffffu64)) != 0.0 { return 7 }
    if math.round_even(-3.5f32) != -4.0f32 { return 8 }
    if math.f64_bits(Neg) != 0x8000000000000000u64 { return 9 }
    if math.f32_bits(sign) != 0x80000000u32 { return 10 }
    if math.f32_bits(-(-0.0f32)) != 0u32 { return 11 }
    if math.floor((x as f64)-0.25) != 2.0 { return 12 }
    return 42
`, 42},
		{"ieee_select", "i64", `pkg probe
var level:f64=9.25
var visits:i32
func change(n:i64) -> f64 {
    visits=visits+1
    level=0.5
    return n as f64
}
`, `
    let a=math.f64_from_bits(0x7ff8000000000042u64)
    let b=math.f64_from_bits(0xfff8000000000009u64)
    if math.f64_bits(math.min(a,b)) != 0x7ff8000000000042u64 { return 1 }
    if math.f64_bits(math.max(1.0,b)) != 0xfff8000000000009u64 { return 2 }
    let p=math.f32_from_bits(0x7fc00042u32)
    let q=math.f32_from_bits(0xffc00009u32)
    if math.f32_bits(math.max(q,p)) != 0xffc00009u32 { return 3 }
    if math.f32_bits(math.min(-1.0f32,p)) != 0x7fc00042u32 { return 4 }
    if math.f32_bits(math.copysign(q,1.0f32)) != 0x7fc00009u32 { return 5 }
    let m=math.min(level,change(x))
    if visits!=1 || m!=3.0 || level!=0.5 { return 6 }
    return 42
`, 42},
		{"ordered_values", "i64", `pkg probe
struct Pair {a:i64,b:i64}
var cell:i64=9
func mark(n:i64)->i64 {cell=n;return n}
`, `
    let a:[2]i64=[cell,mark(x)]
    if a[0]!=9 || a[1]!=3 {return 1}
    let p=Pair.{a:cell,b:mark(4)}
    if p.a!=3 || p.b!=4 {return 2}
    return a[0]*1000+a[1]*100+p.a*10+p.b
`, 9334},
		{"ordered_call_guard", "i64", `pkg probe
var cell:i64=9
var count:i64
func visit(n:i64)->i64 {
    count=count+1
    cell=n
    return n
}
func accept(a:i64,b:i64)->bool { return a>b }
`, `
    if x==3 || accept(cell,visit(x)) {cell=8}
    if x!=3 && accept(cell,visit(x)) {return 1}
    if count!=0 {return 2}
    var turns:i64
    while accept(cell,visit(x)) {
        turns=turns+1
        if turns>2 {return 3}
    }
    if count!=2 || turns!=1 {return 4}
    return count*10+turns
`, 21},
		{"ordered_args", "i64", `pkg probe
var cell:i64=9
var history:i64
func mark(n:i64)->i64 {
    cell=n
    history=history*10+n
    return n
}
func combine(a:i64,b:i64)->i64 {return a*10+b}
`, `
    if combine(cell,mark(x))!=93 {return 1}
    if cell*10+mark(4)!=34 {return 2}
    if combine(mark(5),mark(6))!=56 {return 3}
    if combine(cell,combine(cell,mark(7)))!=127 {return 4}
    if history!=34567 {return 5}
    if combine(mark(8),cell)!=88 {return 6}
    return history
`, 345678},
		{"globals_owned", "i64", `pkg probe
struct Tile { id:u64, gains:[3]i32 }
var head:u8=9
var cells:[16390]u64
var selected:Tile
var backup:Tile
var tick:i64=-5
func add(i:u64,n:i32) -> i32 {
    cells[i]=cells[i]+(n as u64)
    selected.id=i
    selected.gains[1]=n
    tick=tick+1
    return selected.gains[1]
}
`, `
    if head!=9 || tick!=-5 || cells[16389]!=0 || selected.gains[0]!=0 {return 1}
    if add(16389,(x+37) as i32)!=40 {return 2}
    backup=selected
    if add(16389,2)!=2 {return 3}
    if cells[16389]!=42 || cells[0]!=0 || tick!=-3 {return 4}
    if backup.gains[1]!=40 || selected.gains[1]!=2 || backup.id!=16389 {return 5}
    if head!=9 || selected.gains[2]!=0 {return 6}
    return (backup.gains[1]+selected.gains[1]) as i64
`, 42},
	}
}

// Build the Kuda-written compiler once from the same embedded sources
// shipped in the release. It must not launch any external build tools.
func buildKudac(t *testing.T, host native.Target) string {
	t.Helper()
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := ddc.EncodeGTSV3Raw(lang)
	if err != nil {
		t.Fatal(err)
	}
	src, err := kudac.DriverSource(nil, raw)
	if err != nil {
		t.Fatal(err)
	}
	mod, ds, err := frontend.CompileForTarget("driver.kd", src, ir.TargetNative)
	if err != nil || len(ds) > 0 {
		t.Fatalf("compiler frontend: %v (%v)", err, ds)
	}
	ir.OptimizeModule(mod)
	bin, err := native.Emit(mod, host)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "kudac"+host.ExeSuffix())
	if err = os.WriteFile(path, bin.Image, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestKudacSemantics(t *testing.T) {
	host, err := native.ParseTarget("host")
	if err != nil {
		t.Skip(err)
	}
	compiler := buildKudac(t, host)
	for _, tc := range kernelCorpus() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, data string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(tool string, args ...string) {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, tool, args...)
				cmd.Dir = dir
				if tool == compiler {
					cmd.Env = []string{"PATH="}
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
				}
			}
			want := strconv.FormatInt(int64(tc.bits), 10)
			src := tc.source()
			write("probe.kd", src)
			run(compiler, "check", "probe.kd")
			t.Run("native", func(t *testing.T) {
				write("app.kd", src+"\nfunc main() -> i32 {\n    if Probe(3) != "+want+" { return 1 }\n    return 0\n}\n")
				name := "app" + host.ExeSuffix()
				run(compiler, "build", "--target=native", "--platform="+host.String(), "app.kd", name)
				run(filepath.Join(dir, name))
			})
			t.Run("wasm32", func(t *testing.T) {
				run(compiler, "build", "--target=wasm32", "probe.kd", "probe.wasm")
				run("node", "-e", `const m = new WebAssembly.Module(require("fs").readFileSync("probe.wasm"));
if (WebAssembly.Module.imports(m).length) throw Error("unexpected host dependency");
const value = new WebAssembly.Instance(m).exports.Probe(3n);
if (value !== BigInt(process.argv[1])) throw Error("got " + value);`, want)
			})
			t.Run("gopkg", func(t *testing.T) {
				run(compiler, "build", "--target=gopkg", "probe.kd", "probe.go")
				write("probe_test.go", fmt.Sprintf(`package probe
import "testing"
func TestProbe(t *testing.T) {
    if v:=Probe(3); v!=%s { t.Fatal(v) }
}
`, want))
				run("go", "test", "-count=1", "probe.go", "probe_test.go")
			})
			t.Run("c23", func(t *testing.T) {
				run(compiler, "build", "--target=c23", "probe.kd", "probe.c")
				write("app.c", "#include \"probe.c\"\nint main(void) { return Probe(3) != "+want+"; }\n")
				cc, err := exec.LookPath("ftlc")
				if err != nil {
					cc = "cc"
				}
				name := "compiled" + host.ExeSuffix()
				run(cc, "-O3", "app.c", "-o", name)
				run(filepath.Join(dir, name))
			})
		})
	}
}
