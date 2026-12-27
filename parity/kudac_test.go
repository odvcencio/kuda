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
