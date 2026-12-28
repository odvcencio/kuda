package native_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func module(t *testing.T, text string) *ir.Module {
	t.Helper()
	m, diags, err := frontend.CompileForTarget("workload.kd", []byte(text), ir.TargetNative)
	if err != nil {
		t.Fatalf("frontend: %s (%v)", frontend.RenderDiagnostics([]byte(text), diags), err)
	}
	return m
}
func run(t *testing.T, text, in, out string, code int) {
	t.Helper()
	m := module(t, text)
	for _, target := range native.Targets() {
		r, err := native.Emit(m, target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if r.Receipt.Target != "native" || len(r.Receipt.Functions) == 0 || r.Receipt.Functions[0].Codegen.CodeBytes <= 0 {
			t.Fatal("missing native facts")
		}
		if target.OS != runtime.GOOS || target.Arch != runtime.GOARCH {
			continue
		}
		p := filepath.Join(t.TempDir(), "sample"+target.ExeSuffix())
		if err := os.WriteFile(p, r.Image, 0755); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, p)
		cmd.Env = append(os.Environ(), "PATH=")
		cmd.Stdin = strings.NewReader(in)
		got, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if code == 0 && err != nil || code != 0 && (!errors.As(err, &exit) || exit.ExitCode() != code) || !bytes.Equal(got, []byte(out)) {
			t.Fatalf("%s: got %q, %v, expected %q and exit %d (%d bytes)", target, got, err, out, code, len(r.Image))
		}
	}
}

func TestNative(t *testing.T) {
	t.Run("nan_bits", func(t *testing.T) {
		run(t, `pkg nan_bits
func check(a: f64, b: f32, zero: f32) {
    assert(math.f64_bits(a + 1.0) == 0x7ff800000000002au64)
    assert(math.f32_bits(b * 2.0f32) == 0xffc00078u32)
    assert(math.f32_bits(zero / zero) == 0xffc00000u32)
    assert(math.f64_bits(math.sqrt(-1.0)) == 0xfff8000000000000u64)
}
func main() {
    check(math.f64_from_bits(0x7ff800000000002au64),math.f32_from_bits(0xffc00078u32),0.0f32)
}
`, "", "", 0)
	})
	t.Run("byte_search", func(t *testing.T) {
		run(t, `pkg byte_search
func main() {
    assert(str.index_of("aaab", "aab") == 1)
    assert(str.index_of("text","") == 0)
    assert(str.index_of("","x") == -1)
    assert(!"a".starts_with("ab"))
    assert("foo".starts_with(""))
    assert(!"abc".contains("x"))
}
`, "", "", 0)
	})
	t.Run("mixed_payload_alignment", func(t *testing.T) {
		run(t, `pkg enums
enum Mixed { Tiny(u8), Wide(i64), Empty }
func sample(m: Mixed) -> i64 {
    return match m { .Tiny(v) => v as i64, .Wide(n) => n, .Empty => 0, }
}
func main() { println("{} {}",sample(Mixed.Tiny(17)),sample(Mixed.Wide(128))) }
`, "", "17 128\n", 0)
	})
	t.Run("enum", func(t *testing.T) {
		run(t, `pkg geometry
enum Shape { Circle(i64), Rect(u8,i64), }
func area(s: Shape) -> i64 {
    return match s {
        Shape.Circle(r) => r * r * 3,
        Shape.Rect(w,h) => (w as i64) * h,
    }
}
func main() { println("{} {}", area(Shape.Circle(4)),area(Shape.Rect(5, 6))) }
`, "", "48 30\n", 0)
	})
	t.Run("literal", func(t *testing.T) {
		run(t, `pkg fplit
func check(x: f32) -> f32 {
    let rate: f64 = 44100
    let y: f32 = 1
    assert(rate == 44100.0)
    return x + y
}
func main() { println(check(2)) }
`, "", "3.000000\n", 0)
	})
	t.Run("hello_cell", func(t *testing.T) {
		src, err := os.ReadFile("../../examples/hello_cell.kd")
		if err != nil {
			t.Fatal(err)
		}
		run(t, string(src), "", "HELLO_KUDA_TIER1_CELL\n15069632\n", 0)
	})
	t.Run("math", func(t *testing.T) {
		run(t, `pkg numeric
func eval(a: i64, b: i64, x: f64) {
    println("{} {} {}", a / b, a % b, a * b)
    let p: f32 = x as f32
    println("{} {} {}", p + 0.5f32, math.sqrt(x), x > 3.0)
    println("{} {}", a as f64, p as i32)
}
func main() { eval(-17, 5, 4.0) }
`, "", "-3 -2 -85\n4.500000 2.000000 true\n-17.000000 4\n", 0)
	})
	t.Run("borrow", func(t *testing.T) {
		run(t, `pkg records
@repr(c)
struct Voice { count: u32, gain: f64, }
func add(v: &mut Voice, n: u32) {
    v.count = v.count + n
    v.gain = v.gain * 2.0
}
func main() {
    var v: Voice = Voice.{count: 7, gain: 1.25}
    let orig = v
    add(&mut v, 4)
    println("{} {} {}", orig.count, v.count, v.gain)
}
`, "", "7 11 2.500000\n", 0)
	})
	t.Run("range", func(t *testing.T) {
		run(t, `pkg items
func sum(x: []u8) -> i64 {
    var total: i64
    for i in 0..x.len {
        if x[i] == 2 { continue; }
        total = total + (x[i] as i64)
    }
    return total
}
func main() {
    var xs: [5]u8 = [9, 2, 1, 4, 8]
    xs[3] = 7
    println(sum(xs[1..4]))
}
`, "", "8\n", 0)
	})
	t.Run("cleanup", func(t *testing.T) {
		run(t, `pkg clean
func mark(n: i32) { println(n) }
func failing() -> !i32 { fail 7 }
func inner() -> !i32 {
    defer mark(1)
    errdefer mark(2)
    defer mark(3)
    return failing()?
}
func main() ! {
    defer mark(5)
    let n = inner()?
    println(n)
}
`, "", "3\n2\n1\n5\n", 7)
	})
	t.Run("bounds", func(t *testing.T) {
		run(t, `pkg bounds
func item(x: []u8, i: usize) -> u8 { return x[i] }
func main() { println(item("one".bytes(), 3)) }
`, "", "", 70)
	})
	t.Run("recursion", func(t *testing.T) {
		run(t, `pkg recursive
func fib(n: i32) -> i32 {
    if n < 2 { return n; }
    return fib(n-1) + fib(n-2)
}
func main() -> i32 { return fib(10) }
`, "", "", 55)
	})
}

func TestNativeReject(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"pkg missing\nfunc ghost() {}\n", "missing main"},
		{"pkg cost\n@assert_fact(code_bytes <= 1)\nfunc main() -> i32 { return 4 }\n", "code_bytes"},
		{`pkg untrusted
extern "linux" func ticks() -> u64;
func main() -> i32 { return ticks() as i32 }
`, "requires a foreign ABI"},
	} {
		res, err := native.Emit(module(t, tc.src), native.Target{"linux", "amd64"})
		if res != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v, want %q", err, tc.want)
		}
	}
}
