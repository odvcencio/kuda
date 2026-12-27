package kdm_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
)

const mixerSource = `package app

import "./audio.kd"
import std.core

struct Channel {
    gain: i64,
}

enum Route : u8 {
    Dry = 0,
    Wet = 1,
}

func Identity<T>(x: T) -> T {
    return x
}

func Level(gain: i64) -> i64 {
    let channel = Channel.{ gain: Identity(gain) }
    let route = Route.Wet
    return match route {
        Route.Dry => channel.gain,
        Route.Wet => channel.gain * 2,
    }
}

func limit(value: i64) -> !i64 {
    if value > 10 { fail 22 }
    return value
}

func Adjust(value: i64) -> !i64 {
    let checked = limit(value)?
    return checked
}

@island component Mixer() uses /dom/mixer:rw {
    signal gain: i64 = audio.Offset(3)
    derived meter: i64 = Level(core.Id(audio.Offset(gain)))
    @invariant(gain >= 0 && gain <= 10)
    func adjust(delta: i64) {
        let result = Adjust(gain + delta)
        guard result.err == 0 else { return }
        gain = result.val
    }
    <section>
        <output>{meter}</output>
        <button type="button" @click={adjust(3)}>Raise gain</button>
    </section>
}
`

func buildMixer(t *testing.T, source string) (*kdm.Program, []kdm.Diagnostic, error) {
	t.Helper()
	dir := t.TempDir()
	writeComposeFile(t, dir, "audio.kd", `pkg audio
func Offset(n: i64) -> i64 {
    return n+1
}
`)
	page := writeComposeFile(t, dir, "mixer.kdm", source)
	return kdm.CompileFile(page)
}

func TestMixer(t *testing.T) {
	prog, diags, err := buildMixer(t, mixerSource)
	if err != nil {
		t.Fatalf("%v: %s", err, kdm.RenderDiagnostics(diags))
	}
	var html bytes.Buffer
	if err := kdm.RenderSSR(&html, prog, "Mixer", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html.String(), "<output>10</output>") || !strings.Contains(html.String(), `data-kd-on-click="__kd_event_0"`) {
		t.Errorf("unexpected SSR %s", html.String())
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Islands) != 1 {
		t.Fatal("expected one island")
	}
	island := bundle.Islands[0]
	rep := kdm.VerifyProgram(prog, []byte(mixerSource), kdm.VerifyOptions{ValidateLeanCST: true})
	if !rep.Verified || len(rep.Components) != 1 || rep.Components[0].StatesExplored != 3 {
		t.Errorf("unexpected mixer exploration: %+v, %s", rep.Components, kdm.RenderDiagnostics(rep.Diagnostics))
	}

	wasm := filepath.Join(t.TempDir(), "mixer.wasm")
	if err := os.WriteFile(wasm, island.Wasm, 0600); err != nil {
		t.Fatal(err)
	}
	const js = `
const mod=new WebAssembly.Module(require("node:fs").readFileSync(process.argv[1]));
let frames=[];
const p9={open(){return 1},clunk(){},write(fid,ptr,len){
    const view=new DataView(x.memory.buffer,ptr,len);
    const str=()=>{const n=view.getUint32(i,true);i+=4;const bytes=new Uint8Array(view.buffer,ptr+i,n);i+=n;return new TextDecoder().decode(bytes)};
    let i=24;
    if(view.getUint32(0,true)!==0x4d585347 || str()!=="mixer" || view.getUint32(i,true)!==1) throw Error("invalid GSXM frame");
    i+=5;str();str();frames.push(str());return len;
}};
const x=new WebAssembly.Instance(mod,{p9}).exports;
const start=x.__kd_arena_sp.value;
for(const [i,want] of [7n,10n,10n].entries()){
    const got=x.__kd_event_0();
    if(got!==want || frames.length!==i+1 || frames[i]!==String((Number(want)+1)*2)) throw Error([got,frames]);
}
if(start!==x.__kd_arena_sp.value) throw Error("event leaked arena space");
console.log(frames.join(","));
`
	out, err := exec.Command(findNode(t), "-e", js, wasm).CombinedOutput()
	if err != nil {
		t.Fatalf("dispatch: %v\n%s", err, out)
	}
	t.Logf("Mixer SSR 10, client %s, %d B", strings.TrimSpace(string(out)), len(island.Wasm))
}

func TestMixerDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, old, repl string }{
		{"wrong type", "adjust(3)", "adjust(true)"},
		{"wrong count", "adjust(3)", "adjust"},
		{"missing arm", "Route.Dry => channel.gain,", ""},
		{"infallible caller", "func Adjust(value: i64) -> !i64", "func Adjust(value: i64) -> i64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, d, err := buildMixer(t, strings.Replace(mixerSource, tc.old, tc.repl, 1)); err == nil || !kdm.HasErrors(d) {
				t.Fatal("expected a compile diagnostic")
			}
		})
	}
}

func TestMixerFieldsAndMatch(t *testing.T) {
	const src = `package app

struct Strip {
    gain: i64,
}

enum State {
    Quiet,
    Loud(i64),
}

func Make(gain: i64) -> Strip {
    return Strip.{ gain: gain }
}

func Inspect(strip: Strip) -> State {
    if strip.gain > 4 { return State.Loud(strip.gain) }
    return State.Quiet
}

@island component Mixer() uses /dom/mixer:rw {
    signal gain: i64 = 4
    derived strip: Strip = Make(gain)
    func raise() { gain += 1 }
    <section>
        <output>{strip.gain}</output>
        <output>@match (Inspect(strip)) { Quiet => { {0} }, Loud(x) => { {x} } }</output>
        <button type="button" @click={raise}>Raise</button>
    </section>
}
`
	prog, diags, err := buildMixer(t, src)
	if err != nil {
		t.Fatalf("%v: %s", err, kdm.RenderDiagnostics(diags))
	}
	var html bytes.Buffer
	if err := kdm.RenderSSR(&html, prog, "Mixer", nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"<output>4</output>", "<output>0</output>"} {
		if !strings.Contains(html.String(), token) {
			t.Errorf("missing %q in %s", token, html.String())
		}
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "match.wasm")
	if err := os.WriteFile(path, bundle.Islands[0].Wasm, 0600); err != nil {
		t.Fatal(err)
	}
	const js = `
const mod=new WebAssembly.Module(require("node:fs").readFileSync(process.argv[1]));
const frames=[];
const p9={open(){return 1},clunk(){},write(fid,ptr,len){
    let i=24;
    const view=new DataView(x.memory.buffer,ptr,len);
    const str=()=>{const n=view.getUint32(i,true);i+=4;const bytes=new Uint8Array(view.buffer,ptr+i,n);i+=n;return new TextDecoder().decode(bytes)};
    str();const count=view.getUint32(i,true);i+=4;
    let frame=[];for(let b=0;b<count;b++){i++;str();str();frame.push(str());i+=8}
    frames.push(frame.join(","));return len;
}};
const x=new WebAssembly.Instance(mod,{p9}).exports;
const start=x.__kd_arena_sp.value;
x.raise();x.raise();
if(frames.join(";")!=="5,5;6,6" || x.__kd_arena_sp.value!==start) throw Error("unexpected enum patches "+frames);
`
	if out, err := exec.Command(findNode(t), "-e", js, path).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, bad := range []string{"", "Loud => { {1} }", "Quiet => { {1} }"} {
		if _, d, err := buildMixer(t, strings.Replace(src, "Loud(x) => { {x} }", bad, 1)); err == nil || !hasComposeDiagCode(d, "KD6009") {
			t.Errorf("accepted malformed arm %q: %v", bad, d)
		}
	}
}

func TestMixerServerResult(t *testing.T) {
	prog, d, err := buildMixer(t, mixerSource+`
component Preview() {
    <p>{Adjust(7).val}</p><p>{Adjust(11).err}</p>
}
`)
	if err != nil {
		t.Fatalf("%v: %s", err, kdm.RenderDiagnostics(d))
	}
	var out bytes.Buffer
	if err := kdm.RenderSSR(&out, prog, "Preview", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "<p>7</p><p>22</p>") {
		t.Fatal(out.String())
	}
}

// The browser target has no allocator import. Also ask FTLC for the
// allocation facts of the exact Kuda functions selected by the Mixer.
func TestMixerFacts(t *testing.T) {
	prog, _, err := buildMixer(t, mixerSource)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := c23.FindFTLC()
	if err != nil {
		t.Fatal(err)
	}
	var helpers *ir.Module
	for _, km := range prog.KDModules {
		if km.Funcs["Level"] != nil {
			helpers = km.Module
		}
	}
	if helpers == nil {
		t.Fatal("missing local Kuda declarations")
	}
	for _, fn := range helpers.Funcs {
		fn.AssertFacts = append(fn.AssertFacts, ir.AssertFact{Field: "allocates", Op: "==", Value: "none"})
	}
	result, err := c23.Emit(helpers, c23.Options{})
	if err != nil {
		t.Fatal(err)
	}
	src := result.Source + fmt.Sprintf(`
int main(int argc, char **argv) {
    (void)argv;
    return %s(argc+4) != 10 || %s(argc+2).val != 3 || %s(argc+10).err != 22;
}
`, result.FuncNames["Level"], result.FuncNames["Adjust"], result.FuncNames["Adjust"])
	dir := t.TempDir()
	path, bin, report := filepath.Join(dir, "mixer.c"), filepath.Join(dir, "mixer"), filepath.Join(dir, "facts.json")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+report, path, "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("FTLC %v: %s", err, out)
	}
	raw, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string
			Allocates json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, f := range facts.Functions {
		seen[f.Name] = string(f.Allocates)
	}
	for _, fn := range helpers.Funcs {
		if sym := result.FuncNames[fn.Name]; seen[sym] != "null" {
			t.Fatalf("missing allocation proof for %s (%q)", sym, seen[sym])
		}
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("native Mixer: %v %s", err, out)
	}
	t.Logf("%d local Mixer functions with allocates: null", len(helpers.Funcs))
}

func TestMixerFallibleDispatch(t *testing.T) {
	source := strings.Replace(mixerSource, `func adjust(delta: i64) {
        let result = Adjust(gain + delta)
        guard result.err == 0 else { return }
        gain = result.val`, `func adjust(delta: i64) ! {
        let next = Adjust(gain + delta)?
        gain = next`, 1)
	prog, d, err := buildMixer(t, source)
	if err != nil {
		t.Fatalf("%v: %s", err, kdm.RenderDiagnostics(d))
	}
	proof := kdm.VerifyProgram(prog, []byte(source))
	if !proof.Verified || proof.Components[0].StatesExplored != 3 {
		t.Fatal(kdm.RenderDiagnostics(proof.Diagnostics))
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fallible.wasm")
	if err := os.WriteFile(path, bundle.Islands[0].Wasm, 0600); err != nil {
		t.Fatal(err)
	}
	const js = `
let writes=0;
const p9={open(){return 1},clunk(){},write(fid,ptr,len){writes++;return len}};
const mod=new WebAssembly.Module(require("node:fs").readFileSync(process.argv[1]));
const x=new WebAssembly.Instance(mod,{p9}).exports;
const start=x.__kd_arena_sp.value;
const results=[x.__kd_event_0(),x.__kd_event_0(),x.__kd_event_0()];
if(results.join(",")!=="0,0,22" || writes!==2 || x.__kd_arena_sp.value!==start) throw Error([results,writes]);
`
	if out, err := exec.Command(findNode(t), "-e", js, path).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, d, err := buildMixer(t, strings.Replace(source, "adjust(delta: i64) !", "adjust(delta: i64)", 1)); err == nil || !hasComposeDiagCode(d, "KD6009") {
		t.Fatal("accepted ? in an infallible handler")
	}
}
