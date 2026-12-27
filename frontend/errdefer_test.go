package frontend_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestErrDeferSyntax(t *testing.T) {
	src := []byte(`pkg app
enum E { Bad }
func cleanup() {}
func value() -> i32 ! E {
    errdefer cleanup()
    return 1
}
func other() -> !i32 {
    errdefer { cleanup() }
    fail 1
}
func main() ! {
    errdefer cleanup()
}
`)
	formatted, err := frontend.Format(src)
	if err != nil || strings.Count(string(formatted), "errdefer cleanup()") != 2 || !strings.Contains(string(formatted), "errdefer {") {
		t.Fatalf("format: %v\n%s", err, formatted)
	}
	for _, data := range [][]byte{src, formatted} {
		if _, d, err := frontend.Compile("app.kd", data); err != nil {
			t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(data, d))
		}
	}
	for _, fn := range []string{"func f() { errdefer cleanup(); }", "func f() -> i32 { errdefer { cleanup(); } return 1; }"} {
		data := []byte("pkg app\nfunc cleanup() {}\n" + fn + "\n")
		if _, d, err := frontend.Compile("app.kd", data); err == nil || !hasDiagCode(d, "KD3205") {
			t.Fatalf("%s: expected KD3205, got %v", fn, d)
		}
	}
}

func TestErrDeferFid(t *testing.T) {
	for _, stmt := range []string{"errdefer plan9.clunk(fd);", "errdefer { plan9.clunk(fd); }"} {
		src := []byte(`pkg app
func work() -> !void uses /fs:ro {
    let fd: Fid = plan9.open("/fs/a", OpenMode.Read)?;
    ` + stmt + `
}
`)
		if _, d, err := frontend.Compile("fid.kd", src); err == nil || !hasDiagCode(d, "KD3003") {
			t.Fatalf("expected leaked Fid with %s: %v", stmt, d)
		}
	}
}

func TestErrDeferExecution(t *testing.T) {
	const src = `pkg app
var trace: i32 = 0
func mark(n: i32) { trace = trace * 10 + n; }
func leaf(mode: i32) -> !i32 {
    if mode == 4 { return 9; }
    fail 7
}
func run(mode: i32) -> !i32 {
    defer mark(1)
    errdefer { mark(2); }
    defer mark(3)
    if mode == 0 { return 9; }
    if mode == 1 { fail 7; }
    if mode == 2 { return leaf(mode)?; }
    guard mode != 3 else { fail 7; }
    if mode < 6 { return leaf(mode); }
    if mode >= 6 {
        errdefer mark(4)
        defer mark(5)
        if mode == 7 { fail 7; }
    }
    fail 7
}
func wide(ok: bool) -> !i64 {
    if ok { return 42; }
    fail 7
}
func forward(ok: bool) -> !i64 {
    errdefer mark(1)
    return wide(ok)
}
func scoped() ! {
    {
        errdefer mark(1)
        defer mark(2)
    }
    mark(3)
    fail 7
}
func finish(early: bool) ! {
    defer mark(1)
    errdefer mark(2)
    if early { return; }
}
@export("Probe")
func Probe() -> i32 {
    for i in 0..8 {
        trace = 0
        let r = run(i as i32)
        if i == 0 || i == 4 {
            if trace != 31 || r.err != 0 || r.val != 9 { return 10 + (i as i32); }
        } else if r.err != 7 {
            return 30 + (i as i32);
        } else if i == 6 {
            if trace != 5321 { return 16; }
        } else if i == 7 {
            if trace != 54321 { return 17; }
        } else if trace != 321 { return 10 + (i as i32); }
    }
    trace = 0
    let done = finish(false)
    if trace != 1 { return 22; }
    trace = 0
    let early = finish(true)
    if trace != 1 { return 18; }
    trace = 0
    let a = forward(true)
    if trace != 0 || a.err != 0 || a.val != 42 { return 19; }
    let b = forward(false)
    if trace != 1 || b.err != 7 { return 20; }
    trace = 0
    let c = scoped()
    if trace != 23 { return 21; }
    return 0
}
func main() -> i32 { return Probe(); }
`
	mod, d, err := frontend.Compile("errdefer.kd", []byte(src))
	if err != nil {
		t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics([]byte(src), d))
	}
	ir.OptimizeModule(mod)
	write := func(t *testing.T, dir, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(t *testing.T, dir, bin string, args ...string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", bin, err, out)
		}
	}
	t.Run("C23", func(t *testing.T) {
		rr, err := c23.Run(t.Context(), mod, c23.BuildOptions{SourceBytes: []byte(src)})
		if err != nil {
			t.Fatal(err)
		}
		if rr.ExitCode != 0 {
			t.Fatalf("probe %d: %s", rr.ExitCode, rr.Stderr)
		}
	})
	t.Run("WASM32", func(t *testing.T) {
		data, err := wasm32.Emit(mod)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		write(t, dir, "probe.wasm", data)
		run(t, dir, "node", "-e", `const m = new WebAssembly.Module(require("fs").readFileSync("probe.wasm")); process.exit(new WebAssembly.Instance(m).exports.Probe())`)
	})
	t.Run("JS", func(t *testing.T) {
		data, err := js.Emit(mod, js.Options{})
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		write(t, dir, "probe.mjs", append(data, []byte("\nprocess.exit(Probe());\n")...))
		run(t, dir, "node", "probe.mjs")
	})
	t.Run("Portable", func(t *testing.T) {
		data, err := portable.EmitGoSource(mod)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		write(t, dir, "main.go", data)
		run(t, dir, "go", "run", "main.go")
	})
	t.Run("GoPkg", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := gopkg.Emit(mod, dir, gopkg.Options{PackageName: "probe", ModulePath: "example.com/probe", AllowPureGoFallback: true}); err != nil {
			t.Fatal(err)
		}
		write(t, dir, "probe_test.go", []byte(`package probe
import "testing"
func TestProbe(t *testing.T){ if got:=Probe();got!=0{t.Fatal(got)} }
`))
		run(t, dir, "go", "test", "-tags=purego", ".")
	})
}
