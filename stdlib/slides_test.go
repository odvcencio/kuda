package stdlib_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/stdlib"
)

func TestSlidesBackends(t *testing.T) {
	src, _ := stdlib.Source("slides")
	tmp := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(tmp, name)
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(bin string, args ...string) {
		t.Helper()
		if b, e := exec.Command(bin, args...).CombinedOutput(); e != nil {
			t.Fatalf("%s: %v\n%s", bin, e, b)
		}
	}
	mod, ds, err := frontend.Compile("slides.kd", src)
	if err != nil || len(ds) > 0 {
		t.Fatal(err, frontend.RenderDiagnostics(src, ds))
	}
	c, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatal(err)
	}
	exports := regexp.MustCompile("(?m)^func ([A-Z][A-Za-z0-9]+)").FindAllSubmatch(src, -1)
	// Also run unmodified output below. For per-export facts suppress
	// inlining at the function declarations so the linker keeps each body.
	named := regexp.MustCompile(`(?m)^([^\n(){};=]*[ *])(std_slides_[a-zA-Z]\w*\()`).ReplaceAllString(c.Source, "${1}__attribute__((noinline)) ${2}")
	const driver = `
#define CHECK(x) do { if (!(x)) return __LINE__ % 250 + 1; } while (0)
int main(void) {
 CHECK(std_slides_Clamp01(-1)==0 && std_slides_Clamp01(2)==1);
 CHECK(std_slides_FrameToMs(30,24)==1250 && std_slides_MsToFrame(1250,24)==30);
 CHECK(std_slides_BeatToMs(2.5,120)==1250 && std_slides_MsToBeat(1250,120)==2.5);
 CHECK(std_slides_CueProgress(75,25,100)==0.5 && std_slides_CueProgress(25,25,0)==1);
 CHECK(std_slides_EaseLinear(.5)==.5 && std_slides_EaseInCubic(.5)==.125);
 CHECK(std_slides_EaseOutCubic(.5)==.875 && std_slides_EaseInOutCubic(.5)==.5);
 double y=std_slides_EaseCubicBezier(.5,.42,0,.58,1);
 CHECK(y>.499999 && y<.500001 && std_slides_EaseSteps(.74,4)==.5);
 CHECK(std_slides_SpringDamped(.25,12,4)>1 && std_slides_BeatPulse(.5)==.125);
 CHECK(std_slides_TransitionWeight(1,.5)==.875 && std_slides_KineticOpacity(4,.4)==0);
 CHECK(std_slides_KineticOffsetY(5,.5)==.35 && std_slides_KineticScale(6,.7)>1);
 CHECK(std_slides_KineticBlur(0,.5)==5);
 CHECK(std_slides_MixPcm16Clamped(32000,1000)==32767 && std_slides_MixPcm16Clamped(-32000,-1000)==-32767);
 int16_t buf[1235];
 int expected[5]={-2898,112,1862,6255,839};
 for(int k=0;k<5;k++){
    std_slides_FillAudioCueBuf(k,48000,(kd_slice_mut_i16){buf,1235});
    CHECK(buf[0]==0 && buf[1234]==expected[k]);
    for(int j=0;j<1235;j++) CHECK(buf[j]==std_slides_SynthAudioCueSample(k,j,48000));
    CHECK(std_slides_SynthAudioCueSample(k,144000,48000)==0);
 }
 return 0;
}
`
	bin, fp := filepath.Join(tmp, "slides"), filepath.Join(tmp, "facts.json")
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Fatal(err)
	}
	run(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, write("slides.c", []byte(named+driver)), "-o", bin)
	raw, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string
			Allocates json.RawMessage
		}
	}
	if err = json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range facts.Functions {
		if string(f.Allocates) != "null" {
			t.Fatalf("allocation in %s: %s", f.Name, f.Allocates)
		}
		seen[f.Name] = true
	}

	for _, m := range exports {
		if !seen["std_slides_"+string(m[1])] {
			t.Errorf("missing allocates: null for %s", m[1])
		}
	}
	if len(exports) != 22 {
		t.Fatal(len(exports))
	}
	count := 0
	for name := range seen {
		if strings.HasPrefix(name, "std_slides_") {
			count++
		}
	}
	if count != len(mod.Funcs) {
		t.Fatalf("got %d module records, want %d", count, len(mod.Funcs))
	}
	t.Logf("allocates: null for %d module functions including %d exports", count, len(exports))
	run(bin)
	run(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", write("native.c", []byte(c.Source+driver)), "-o", bin)
	run(bin)
	w, ds, err := frontend.Compile("slides.kd", src, frontend.WithPtrSize(4))
	if err != nil {
		t.Fatal(err, frontend.RenderDiagnostics(src, ds))
	}
	art, err := wasm32.EmitArtifact(w)
	if err != nil {
		t.Fatal(err)
	}
	run(findNode(t), "-e", `
 const mod=new WebAssembly.Module(require("fs").readFileSync(process.argv[1]));
 if(WebAssembly.Module.imports(mod).length) throw Error("unexpected imports");
 const x=new WebAssembly.Instance(mod).exports;
 for (const [i,v] of [-2898,112,1862,6255,839].entries()) {
 x.FillAudioCueBuf(BigInt(i),48000n,(1235n<<32n)|16384n);
 if(new Int16Array(x.memory.buffer,16384,1235)[1234]!==v) throw Error("cue "+i);
 }`, write("slides.wasm", art.Bytes))
}
