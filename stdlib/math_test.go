package stdlib_test

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/stdlib"
)

// Feed the same raw inputs to every function. Widen the results to double
// for transport, then measure distance in the function's own precision.
const mathDriver = `
#include <unistd.h>
int main(void) {
    uint64_t in[4];
    for (;;) {
        size_t used = 0;
        while (used < sizeof(in)) {
            long n = read(0, (uint8_t *)in + used, sizeof(in) - used);
            if (n == 0 && used == 0) return 0;
            if (n <= 0) return 1;
            used += (size_t)n;
        }
        double x = kd_f64_from_bits(in[0]);
        double y = kd_f64_from_bits(in[1]);
        double z = kd_f64_from_bits(in[2]);
        int32_t e = (int32_t)in[3];
        double out[] = {
%s
        };
        kd_write_fd(1, (const uint8_t *)out, sizeof(out));
    }
}
`

func compileMath(t *testing.T, probes []mathProbe) string {
	t.Helper()
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Fatal(err)
	}
	src, _ := stdlib.Source("std.math")
	mod, ds, err := frontend.Compile("math.kd", src)
	if err != nil || len(ds) != 0 {
		t.Fatal(err, frontend.RenderDiagnostics(src, ds))
	}
	// Retain a facts record for every function, including lowered intrinsics.
	for _, fn := range mod.Funcs {
		fn.AssertFacts = append(fn.AssertFacts, ir.AssertFact{Field: "allocates", Value: "none"})
	}
	c, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var calls strings.Builder
	covered := map[string]bool{}
	for _, p := range probes {
		sym := c.FuncNames[p.name]
		if sym == "" {
			t.Fatalf("missing %s", p.name)
		}
		covered[p.name] = true
		fmt.Fprintf(&calls, "            %s(%s)%s,\n", sym, p.args, p.field)
	}
	for name := range c.FuncNames {
		if name[0] >= 'A' && name[0] <= 'Z' && !covered[name] {
			t.Fatalf("no numerical check for %s", name)
		}
	}
	dir := t.TempDir()
	path, bin, facts := filepath.Join(dir, "math.c"), filepath.Join(dir, "math"), filepath.Join(dir, "facts.json")
	if err := os.WriteFile(path, []byte(c.Source+fmt.Sprintf(mathDriver, calls.String())), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), ftlc, "--cache=off", "-std=gnu23", "-O3", "-ffp-contract=off", "-Wall", "-Wextra", "-Werror", "--facts="+facts, path, "-o", bin)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc: %v\n%s", err, b)
	}
	raw, err := os.ReadFile(facts)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Functions []struct {
			Name       string
			Allocates  json.RawMessage
			FrameBytes int `json:"frame_bytes"`
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	frames := map[string]int{}
	for _, f := range doc.Functions {
		if string(f.Allocates) != "null" {
			t.Fatalf("%s allocates: %s", f.Name, f.Allocates)
		}
		frames[f.Name] = f.FrameBytes
	}
	// No recursion. Even summing all frames overestimates the deepest path.
	total, largest := 0, 0
	for _, fn := range mod.Funcs {
		size, ok := frames[c.FuncNames[fn.Name]]
		if !ok {
			t.Fatalf("missing facts for %s", fn.Name)
		}
		total += size
		largest = max(largest, size)
	}
	if total == 0 || total+16*len(mod.Funcs) >= 32*1024 {
		t.Fatalf("unexpected Kuda stack usage: %d B in frames", total)
	}
	t.Logf("largest Kuda frame %d B, sum of frames %d B", largest, total)
	t.Logf("%d exports, %d Kuda functions with allocates: null", len(covered), len(mod.Funcs))
	if runtime.GOOS == "linux" {
		file, err := elf.Open(bin)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		libs, err := file.ImportedLibraries()
		if err != nil || len(libs) != 0 {
			t.Fatalf("DT_NEEDED %v: %v", libs, err)
		}
		for _, prog := range file.Progs {
			if prog.Type == elf.PT_INTERP || prog.Type == elf.PT_DYNAMIC {
				t.Fatalf("unexpected %s", prog.Type)
			}
		}
		t.Log("static ELF, no DT_NEEDED entries")
	}
	return bin
}

type mathVector struct {
	x, y, z float64
	e       int
}

type mathProbe struct {
	name, args, field string
	limit             uint64
	want              func(mathVector) float64
}

func mathProbes(single bool) []mathProbe {
	suffix, minNormal, minValue := "F64", 0x1p-1022, math.SmallestNonzeroFloat64
	next := math.Nextafter
	if single {
		suffix, minNormal, minValue = "F32", 0x1p-126, math.SmallestNonzeroFloat32
		next = func(x, y float64) float64 { return float64(math.Nextafter32(float32(x), float32(y))) }
	}
	var probes []mathProbe
	add := func(name, args, field string, limit uint64, want func(mathVector) float64) {
		if single && limit > 0 {
			limit = 1
		}
		probes = append(probes, mathProbe{name + suffix, args, field, limit, want})
	}
	unary := func(name string, limit uint64, f func(float64) float64) {
		add(name, "x", "", limit, func(v mathVector) float64 { return f(v.x) })
	}
	predicate := func(name string, f func(float64) bool) {
		unary(name, 0, func(x float64) float64 {
			if f(x) {
				return 1
			}
			return 0
		})
	}
	subnormal := func(x float64) bool { return x != 0 && math.Abs(x) < minNormal }
	predicate("IsFinite", func(x float64) bool { return !math.IsInf(x, 0) && !math.IsNaN(x) })
	predicate("IsNaN", math.IsNaN)
	predicate("IsSubnormal", subnormal)
	unary("FlushSubnormal", 0, func(x float64) float64 {
		if subnormal(x) {
			return math.Copysign(0, x)
		}
		return x
	})
	add("CopySign", "x,y", "", 0, func(v mathVector) float64 { return math.Copysign(v.x, v.y) })
	add("Ldexp", "x,e", "", 0, func(v mathVector) float64 { return math.Ldexp(v.x, v.e) })
	add("Frexp", "x", ".frac", 0, func(v mathVector) float64 { frac, _ := math.Frexp(v.x); return frac })
	add("Frexp", "x", ".exp", 0, func(v mathVector) float64 { _, e := math.Frexp(v.x); return float64(e) })
	add("NextAfter", "x,y", "", 0, func(v mathVector) float64 { return next(v.x, v.y) })
	unary("Ulp", 0, func(x float64) float64 {
		a := math.Abs(x)
		if math.IsInf(a, 0) {
			return a
		}
		if a == 0 {
			return minValue
		}
		up := next(a, math.Inf(1))
		if math.IsInf(up, 1) {
			return a - next(a, 0)
		}
		return up - a
	})
	add("Fma", "x,y,z", "", 0, func(v mathVector) float64 {
		result := math.FMA(v.x, v.y, v.z)
		if !single || result == 0 || math.IsInf(result, 0) || math.IsNaN(result) {
			return result
		}
		// A small addend can break an exact f32 tie yet vanish in f64.
		// 512 bits hold the exact sum across the binary32 exponent range.
		exact := new(big.Float).SetPrec(512)
		exact.Mul(big.NewFloat(v.x), big.NewFloat(v.y))
		exact.Add(exact, big.NewFloat(v.z))
		rounded, _ := exact.Float32()
		return float64(rounded)
	})
	unary("Floor", 0, math.Floor)
	unary("Ceil", 0, math.Ceil)
	unary("Round", 0, math.Round)
	unary("RoundEven", 0, math.RoundToEven)
	unary("Trunc", 0, math.Trunc)
	unary("Fract", 0, func(x float64) float64 { return x - math.Floor(x) })
	unary("Sign", 0, func(x float64) float64 {
		if x == 0 || math.IsNaN(x) {
			return x
		}
		return math.Copysign(1, x)
	})
	clamp := func(x, a, b float64) float64 {
		if math.IsNaN(a) || math.IsNaN(b) {
			return math.NaN()
		}
		if x < a {
			return a
		}
		if x > b {
			return b
		}
		return x
	}
	unary("Saturate", 0, func(x float64) float64 { return clamp(x, 0, 1) })
	add("Clamp", "x,y,z", "", 0, func(v mathVector) float64 { return clamp(v.x, v.y, v.z) })
	add("Lerp", "x,y,z", "", 0, func(v mathVector) float64 { return referenceLerp(v.x, v.y, v.z) })
	add("Remap", "x,y,z,-2,3", "", 0, func(v mathVector) float64 {
		x, a, b := v.x, v.y, v.z
		if a == b {
			return -2
		}
		if math.IsInf(b-a, 0) || math.IsInf(x-a, 0) {
			x, a, b = x/2, a/2, b/2
		}
		return referenceLerp(-2, 3, (x-a)/(b-a))
	})

	unary("Exp", 2, referenceExp)
	unary("Exp2", 2, func(x float64) float64 {
		// Values just above half the smallest subnormal round upward.
		if x > -1075 && x < -1074 {
			return math.SmallestNonzeroFloat64
		}
		return math.Exp2(x)
	})
	unary("Expm1", 2, func(x float64) float64 {
		if x > 709 {
			return referenceExp(x) - 1
		}
		return math.Expm1(x)
	})
	unary("Log", 3, referenceLog)
	unary("Log2", 3, func(x float64) float64 {
		if x > 0.5 && x < 2 {
			return math.Log1p(x-1) * math.Log2E
		}
		return math.Log2(x)
	})
	unary("Log10", 3, func(x float64) float64 { return referenceLog(x) * math.Log10E })
	unary("Log1p", 3, math.Log1p)
	sin := func(x float64) float64 { s, _ := referenceRadians(x); return s }
	cos := func(x float64) float64 { _, c := referenceRadians(x); return c }
	unary("Sin", 2, sin)
	unary("Cos", 2, cos)
	unary("SinRadians", 2, sin)
	unary("CosRadians", 2, cos)
	add("SinCos", "x", ".sin", 2, func(v mathVector) float64 { return sin(v.x) })
	add("SinCos", "x", ".cos", 2, func(v mathVector) float64 { return cos(v.x) })
	unary("Tan", 4, func(x float64) float64 {
		// Go's small-angle Tan returns x below 1e-7. Use the sine
		// and cosine there to retain the cubic term.
		if math.Abs(x) >= 1e-7 && math.Abs(x) <= math.Pi/4 {
			return math.Tan(x)
		}
		s, c := referenceRadians(x)
		return s / c
	})
	if !single {
		unary("Atan", 3, math.Atan)
	}
	add("Atan2", "x,y", "", 3, func(v mathVector) float64 {
		return math.Copysign(math.Atan2(math.Abs(v.x), v.y), v.x)
	})
	unary("SinPi", 2, func(x float64) float64 { s, _ := referencePi(x); return s })
	unary("CosPi", 2, func(x float64) float64 { _, c := referencePi(x); return c })
	unary("SinTurns", 2, func(x float64) float64 { s, _ := referencePi(2 * x); return s })
	unary("Sinh", 4, func(x float64) float64 {
		if math.Abs(x) > 709 {
			return math.Copysign(referenceHalfExp(x), x)
		}
		return math.Sinh(x)
	})
	unary("Cosh", 4, func(x float64) float64 {
		if math.Abs(x) > 709 {
			return referenceHalfExp(x)
		}
		return math.Cosh(x)
	})
	unary("Tanh", 4, math.Tanh)
	return probes
}

func referenceLerp(a, b, t float64) float64 {
	switch {
	case t == 0:
		return a
	case t == 1:
		return b
	case math.Signbit(a) != math.Signbit(b) || a == 0 || b == 0:
		return (1-t)*a + t*b
	default:
		return a + (b-a)*t
	}
}

// Go can overflow at the last finite result. Squaring exp(x/2)
// keeps the intermediate in range and exercises the boundary.
func referenceExp(x float64) float64 {
	if x > 709 {
		e := math.Exp(x / 2)
		return e * e
	}
	return math.Exp(x)
}

// Normalize subnormals before calling architecture-specific Log.
func referenceLog(x float64) float64 {
	if x > 0 && x < 0x1p-1022 {
		return math.Log(math.Ldexp(x, 52)) - 52*math.Ln2
	}
	return math.Log(x)
}

// Exp(|x|) can overflow even though the half-sized result is finite.
func referenceHalfExp(x float64) float64 {
	e := math.Exp(math.Abs(x) / 2)
	return (e / 2) * e
}

// floor(pi/2 * 2^1280), from pi/2 = 8 atan(1/5) - 2 atan(1/239).
// Divide by pi/2 independently of the Kuda product with 2/pi. Direct
// math.Sincos can lose relative accuracy near large multiples of pi/2.
var halfPiFixed, _ = new(big.Int).SetString(
	"1921fb54442d18469898cc51701b839a252049c1114cf98e804177d4c7627364"+
		"4a29410f31c6809bbdf2a33679a748636605614dbe4be286e9fc26adadaa3848"+
		"bc90b6aecc4bcfd8de89885d34c6fdad617feb96de80d6fdbdc70d7f6b5133f4"+
		"b5d3e4822f8963fcc9250cca3d9c8b67b8400f97142c77e0b31b4906c38aba73"+
		"4d22c7f51fa499ebf06caba47b9475b2c38c5e6ac410aa5773daa520ee12d2cd"+
		"a", 16)

func referenceRadians(x float64) (float64, float64) {
	if math.Abs(x) <= math.Pi/4 || math.IsNaN(x) || math.IsInf(x, 0) {
		return math.Sincos(x)
	}
	frac, e := math.Frexp(math.Abs(x))
	scaled := new(big.Int).Lsh(big.NewInt(int64(frac*0x1p53)), uint(e+1280-53))
	q, r := new(big.Int).QuoRem(scaled, halfPiFixed, new(big.Int))
	if new(big.Int).Lsh(r, 1).Cmp(halfPiFixed) > 0 {
		q.Add(q, big.NewInt(1))
		r.Sub(r, halfPiFixed)
	}
	f := new(big.Float).SetInt(r)
	a, _ := f.SetMantExp(f, -1280).Float64()
	s, c := math.Sincos(a)
	if q.Bit(0) != 0 {
		s, c = c, -s
	}
	if q.Bit(1) != 0 {
		s, c = -s, -c
	}
	if x < 0 {
		s = -s
	}
	return s, c
}

// Reduce in half turns before calling Go's radian functions. Multiplying
// the full input by pi would move zeros and lose large phases.
func referencePi(x float64) (float64, float64) {
	if x == 0 {
		return x, 1
	}
	r := math.Remainder(x, 2)
	a := math.Abs(r)
	sSign, cSign := r, 1.0
	if a > 0.5 {
		a = 1 - a
		cSign = -1
	}
	if a == 0 {
		return math.Copysign(0, cSign), cSign
	}
	if a == 0.5 {
		return math.Copysign(1, sSign), 0
	}
	s, c := math.Sincos(math.Pi * a)
	if a > 0.25 {
		c, s = math.Sincos(math.Pi * (0.5 - a))
	}
	return math.Copysign(s, sSign), math.Copysign(c, cSign)
}

func mathVectors() []mathVector {
	inf, negZero := math.Inf(1), math.Copysign(0, -1)
	small := math.SmallestNonzeroFloat64
	special := []float64{
		0, negZero, inf, -inf, math.NaN(), small, -small,
		math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32, 0x1p-1022, 0x1p-126,
		math.MaxFloat64, math.MaxFloat32, 1, -1, 0.5, -0.5,
	}
	var cases []mathVector
	for _, x := range special {
		for _, y := range special {
			for _, z := range []float64{negZero, 0.5, 1, math.NaN(), -inf, inf} {
				cases = append(cases, mathVector{x, y, z, 1})
			}
		}
	}
	for _, e := range []int{math.MinInt32, -2099, -1075, -1074, -1023, -150, -149, -127, -1, 0, 23, 52, 128, 1024, 2098, math.MaxInt32} {
		for _, x := range special {
			cases = append(cases, mathVector{x, 0, 1, e})
		}
	}
	cases = append(cases, mathVector{1 + 0x1p-23, 1.5, -0x1p-100, 0})
	for _, d := range []float64{0x1p-52, 0x1p-23} {
		cases = append(cases, mathVector{1 + d, 1 - d, -1, 0})
	}
	for _, x := range []float64{math.MaxFloat64, math.MaxFloat32} {
		cases = append(cases, mathVector{-x, x, 0.5, 0}, mathVector{0, -x, x, 0}, mathVector{x, 2, -x, 0})
	}
	// Include both neighbors of each boundary in each precision.
	for _, x := range []float64{
		0x1p-1022, 0x1p-126, 0x1p-27, 0.125, 0.25, 0.375, 0.5, math.Ln2 / 2,
		math.Sqrt2 - 1, math.Sqrt2, 1, 1.5, 2, 2.5, math.Pi / 4, math.Pi / 2, math.Pi,
		3 * math.Pi / 2, 2 * math.Pi, 20, 38, 88.72, 103.97, 128, 149, 150,
		709.782712893384, 710.4758600739439, 745.1332191019411, 1024, 1074, 1075,
		1647099.3291015625, 1e9 + 0.125, 0x1p23, 0x1p24, 0x1p50 + 0.25,
		0x1p51 + 0.5, 0x1p52, 0x1p53, 1e50, 1e300,
	} {
		f := float32(x)
		for _, a := range []float64{
			x, math.Nextafter(x, 0), math.Nextafter(x, inf),
			float64(f), float64(math.Nextafter32(f, 0)), float64(math.Nextafter32(f, float32(inf))),
		} {
			cases = append(cases, mathVector{a, -1, 2, -1}, mathVector{-a, -1, 2, -1})
		}
	}
	rng := rand.New(rand.NewPCG(17, 23))
	bits := func() float64 { return math.Float64frombits(rng.Uint64()) }
	for range 2048 {
		x, y, z := rng.Float64()*2-1, rng.Float64()*2-1, rng.Float64()
		cases = append(cases,
			mathVector{x, y, z, 0}, mathVector{750 * x, y, z, -3},
			mathVector{bits(), bits(), bits(), rng.IntN(4200) - 2100},
			mathVector{float64(math.Float32frombits(rng.Uint32())), y, z, 17},
		)
	}
	return cases
}

func mathDistance(got, want float64, single bool) uint64 {
	if math.IsNaN(got) && math.IsNaN(want) {
		return 0
	}
	if math.Float64bits(got) == math.Float64bits(want) {
		return 0
	}
	if math.Signbit(got) != math.Signbit(want) || math.IsNaN(got) || math.IsNaN(want) || math.IsInf(got, 0) || math.IsInf(want, 0) || want == 0 || got == 0 {
		return math.MaxUint64
	}
	a, b := math.Float64bits(got), math.Float64bits(want)
	if single {
		a, b = uint64(math.Float32bits(float32(got))), uint64(math.Float32bits(float32(want)))
	}
	if a < b {
		return b - a
	}
	return a - b
}

func TestStdlibMath(t *testing.T) {
	probes := append(mathProbes(false), mathProbes(true)...)
	bin := compileMath(t, probes)
	cases := mathVectors()
	var inputs []byte
	for _, v := range cases {
		for _, w := range []uint64{math.Float64bits(v.x), math.Float64bits(v.y), math.Float64bits(v.z), uint64(v.e)} {
			inputs = binary.NativeEndian.AppendUint64(inputs, w)
		}
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = bytes.NewReader(inputs)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := 8 * len(cases) * len(probes); len(out) != want {
		t.Fatalf("got %d bytes, want %d", len(out), want)
	}
	t.Logf("%d vectors", len(cases))
	round32 := func(x float64) float64 { return float64(float32(x)) }
	for j, p := range probes {
		single := strings.HasSuffix(p.name, "F32")
		var worst uint64
		var detail string
		for i, v := range cases {
			got := math.Float64frombits(binary.NativeEndian.Uint64(out[8*(i*len(probes)+j):]))
			if single && p.name != "SinTurnsF32" {
				v.x, v.y, v.z = round32(v.x), round32(v.y), round32(v.z)
			}
			want := p.want(v)
			if single {
				want = round32(want)
			}
			d := mathDistance(got, want, single)
			if d > worst {
				worst = d
				detail = fmt.Sprintf("input %+v, got %g, want %g", v, got, want)
			}
		}
		if worst == math.MaxUint64 {
			t.Errorf("%s%s: special value or sign mismatch, %s", p.name, p.field, detail)
			continue
		}
		if worst > p.limit {
			t.Errorf("%s%s: %d ULP exceeds %d, %s", p.name, p.field, worst, p.limit, detail)
		}
		t.Logf("%s%s max ULP = %d", p.name, p.field, worst)
	}
}
