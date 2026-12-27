package stdlib_test

import (
	"debug/elf"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

func TestSciFTLC(t *testing.T) {
	ftlc := findFTLC()
	if ftlc == "" {
		t.Skip("ftlc not found")
	}
	src, err := os.ReadFile("sci.kd")
	if err != nil {
		t.Fatal(err)
	}
	mod, diags, err := frontend.Compile("stdlib/sci.kd", src)
	if err != nil || len(diags) != 0 {
		t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	c, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "sci.c")
	factsPath := filepath.Join(dir, "facts.json")
	bin := filepath.Join(dir, "sci")
	// Keep even unused and derived functions reachable at -O3. The normal
	// run takes no arguments and executes only the numerical fixtures.
	anchors := ""
	for _, m := range regexp.MustCompile(`(?m)^(?:\[\[maybe_unused\]\] static )?\w+ (std_sci_\w+)\((.*)\);`).FindAllStringSubmatch(c.Source, -1) {
		var args []string
		for _, arg := range strings.Split(m[2], ", ") {
			if arg == "void" {
				continue
			}
			args = append(args, "("+strings.Fields(arg)[0]+"){0}")
		}
		anchors += "if(argc>1) " + m[1] + "(" + strings.Join(args, ",") + ");\n"
	}
	var tone []string
	for i := 0; i < 128; i++ {
		tone = append(tone, strconv.FormatFloat(math.Cos(2*math.Pi*7*float64(i)/128), 'g', 17, 64))
	}
	driver := strings.NewReplacer("ANCHORS", anchors, "TONE", strings.Join(tone, ",")).Replace(sciDriver)
	if err := os.WriteFile(path, []byte(c.Source+driver), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+factsPath, path, "-o", bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	raw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string
			Allocates json.RawMessage
			Inlined   []struct{ Callee string }
			Frame     *int `json:"frame_bytes"`
		}
	}
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	// FTLC attributes allocations of inlined calls to their enclosing function.
	covered := map[string]bool{}
	// No recursion. Sum every frame, even mutually exclusive paths, to
	// bound the reported frame storage used by this executable.
	frames := 0
	for _, f := range facts.Functions {
		if string(f.Allocates) != "null" {
			t.Fatalf("%s allocates=%s", f.Name, f.Allocates)
		}
		if f.Frame == nil {
			t.Fatalf("missing frame size for %s", f.Name)
		}
		frames += *f.Frame
		covered[f.Name] = true
		for _, call := range f.Inlined {
			covered[call.Callee] = true
		}
	}
	if frames >= 32*1024 {
		t.Fatalf("FTLC frames total %d bytes", frames)
	}
	t.Logf("FTLC frames total %d bytes", frames)
	for _, f := range mod.Funcs {
		if !covered["std_sci_"+f.Name] {
			t.Errorf("missing FTLC facts for %s", f.Name)
		}
	}
	e, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for _, p := range e.Progs {
		if p.Type == elf.PT_INTERP {
			t.Fatal("dynamic interpreter")
		}
	}
	if deps, err := e.DynString(elf.DT_NEEDED); err != nil || len(deps) != 0 {
		t.Fatalf("DT_NEEDED %v, err %v", deps, err)
	}
	out, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d functions including inlined calls, allocates=null, static ELF, no DT_NEEDED", len(mod.Funcs))
	fields := strings.Fields(string(out))
	read := func() float64 {
		t.Helper()
		if len(fields) == 0 {
			t.Fatal("short driver output")
		}
		u, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		fields = fields[1:]
		return math.Float64frombits(u)
	}
	check := func(name string, want, tol float64) float64 {
		t.Helper()
		got := read()
		delta := math.Abs(got - want)
		if !(delta <= tol) {
			t.Fatalf("%s got %.17g want %.17g (error %g)", name, got, want, delta)
		}
		return delta
	}
	for _, name := range []string{"impulse", "tone", "round trip"} {
		n := 128
		if name == "round trip" {
			n = 1024
		}
		peak := 0.0
		for i := 0; i < n; i++ {
			var re, im float64
			switch name {
			case "impulse":
				re = 1
			case "tone":
				if i == 7 || i == 121 {
					re = 64
				}
			case "round trip":
				re = float64(i%17-8) / 8
				im = float64(i%13-6) / 8
			}
			peak = max(peak, math.Hypot(read()-re, read()-im))
		}
		t.Logf("%s n=%d max complex error %.4g", name, n, peak)
		if !(peak < 1e-12) {
			t.Fatal(name, peak)
		}
	}
	input := []float64{2, -1, 3, 4, -2}
	for _, w := range []float64{1, -2.5, 2.5, -1, -5, 2} {
		check("convolution", w, 0)
	}
	for _, mode := range []string{"linear", "cubic", "sinc", "decimate"} {
		n := 13
		if mode == "decimate" {
			n = 3
		}
		peak := 0.0
		for i := 0; i < n; i++ {
			pos := float64(i*len(input)) / float64(n)
			j := int(pos)
			u := pos - float64(j)
			b, c := input[j], input[min(j+1, 4)]
			want := b*(1-u) + c*u
			switch mode {
			case "cubic":
				a, d := input[max(j-1, 0)], input[min(j+2, 4)]
				want = 0.5 * (2*b + (c-a)*u + (2*a-5*b+4*c-d)*u*u + (3*b-3*c+d-a)*u*u*u)
			case "sinc", "decimate":
				var sum, weight float64
				for k, v := range input {
					delta := pos - float64(k)
					if math.Abs(delta) >= 3 {
						continue
					}
					x := math.Pi * delta * min(1, float64(n)/5)
					w := 0.5 + 0.5*math.Cos(math.Pi*delta/3)
					if x != 0 {
						w *= math.Sin(x) / x
					}
					sum += w * v
					weight += w
				}
				want = sum / weight
			}
			peak = max(peak, check(mode, want, 1e-13))
		}
		t.Logf("%s max absolute error %.4g", mode, peak)
	}
	for _, tc := range []struct {
		name string
		want float64
	}{
		{"naive", 0}, {"Kahan", 2}, {"Neumaier", 2}, {"Neumaier single", 1},
		{"variance", 4}, {"stddev", 2}, {"quantile", 2.5}, {"median", 3.5}, {"input preserved", 7},
		{"clamp", 2}, {"sign", -1}, {"saturate", 1}, {"remap", 15}, {"fract", 0.75},
		{"cross", 1}, {"distance", 5}, {"normalize", 0.6},
	} {
		check(tc.name, tc.want, 0)
	}
	for _, x := range []float64{1e200, 1e-200, 1e30, 1e-30} {
		want := math.Hypot(3*x, 4*x)
		if x == 1e30 || x == 1e-30 {
			want = float64(float32(math.Hypot(float64(float32(3*x)), float64(float32(4*x)))))
		}
		delta := check("hypot", want, 2e-15*want)
		t.Logf("hypot scale %g relative error %.4g", x, delta/want)
	}
	if len(fields) != 0 {
		t.Fatalf("%d unexpected values", len(fields))
	}
}

// Transfer IEEE bits so decimal formatting cannot hide rounding errors.
const sciDriver = `
#include <stdio.h>
static void emit(double x) {
    union {double d; uint64_t u;} bits = {.d=x};
    printf("%lu\n",(unsigned long)bits.u);
}
#define IN(a,n) ((kd_slice_f64){a,n})
#define OUT(a,n) ((kd_slice_mut_f64){a,n})
int main(int argc, char **argv) {
    (void)argv;
    ANCHORS
    static double re[1024]={1}, im[1024]={0}, tone[128]={TONE};
    if(std_sci_FFT(OUT(re,3),OUT(im,3)) || std_sci_IFFT(OUT(re,4),OUT(im,2))) return 1;
    if(!std_sci_FFT(OUT(re,128),OUT(im,128))) return 2;
    for(int i=0;i<128;i++){emit(re[i]); emit(im[i]);}
    if(!std_sci_FFT(OUT(tone,128),OUT(im,128))) return 3;
    for(int i=0;i<128;i++){emit(tone[i]); emit(im[i]);}
    for(int i=0;i<1024;i++){re[i]=(i%17-8)/8.0; im[i]=(i%13-6)/8.0;}
    if(!std_sci_FFT(OUT(re,1024),OUT(im,1024))) return 4;
    if(!std_sci_IFFT(OUT(re,1024),OUT(im,1024))) return 5;
    for(int i=0;i<1024;i++){emit(re[i]); emit(im[i]);}

    double x[]={2,-1,3,4,-2}, h[]={0.5,-1}, dst[13]={0};
    if(std_sci_Convolve1D(IN(x,5),IN(h,2),OUT(dst,5))!=0) return 6;
    if(std_sci_Convolve1D(IN(x,5),IN(h,2),OUT(dst,13))!=6) return 7;
    for(int i=0;i<6;i++) emit(dst[i]);
    std_sci_ResampleLinear(IN(x,5),OUT(dst,13));
    for(int i=0;i<13;i++) emit(dst[i]);
    std_sci_ResampleCubic(IN(x,5),OUT(dst,13));
    for(int i=0;i<13;i++) emit(dst[i]);
    std_sci_ResampleSinc(IN(x,5),OUT(dst,13),3);
    for(int i=0;i<13;i++) emit(dst[i]);
    std_sci_ResampleSinc(IN(x,5),OUT(dst,3),3);
    for(int i=0;i<3;i++) emit(dst[i]);

    double cancel[]={1e16,1,1,-1e16}, single[]={1e16,1,-1e16};
    emit(std_sci_SumF64(IN(cancel,4)));
    emit(std_sci_KahanSumF64(IN(cancel,4)));
    emit(std_sci_NeumaierSumF64(IN(cancel,4)));
    emit(std_sci_NeumaierSumF64(IN(single,3)));
    double data[]={2,4,4,4,5,5,7,9}, unsorted[]={7,3,1,4};
    emit(std_sci_VarianceF64(IN(data,8)));
    emit(std_sci_StdDevF64(IN(data,8)));
    emit(std_sci_QuantileF64(IN(unsorted,4),0.25,OUT(dst,13)));
    emit(std_sci_MedianF64(IN(unsorted,4),OUT(dst,13)));
    emit(unsorted[0]);
    emit(std_sci_ClampF32(5,1,2));
    emit(std_sci_SignF32(-7));
    emit(std_sci_SaturateF32(2));
    emit(std_sci_RemapF32(3,2,4,10,20));
    emit(std_sci_FractF32(-1.25));
    kd_Vec3 cross=std_sci_Cross3((kd_Vec3){1,0,0},(kd_Vec3){0,1,0});
    emit(cross.z);
    emit(std_sci_Distance3((kd_Vec3){1,2,3},(kd_Vec3){1,5,7}));
    kd_Vec3 norm=std_sci_Normalize3((kd_Vec3){3e200,4e200,0});
    emit(norm.x);
    emit(std_sci_HypotF64(3e200,4e200));
    emit(std_sci_HypotF64(3e-200,4e-200));
    emit(std_sci_HypotF32(3e30f,4e30f));
    emit(std_sci_HypotF32(3e-30f,4e-30f));
    return 0;
}
`
