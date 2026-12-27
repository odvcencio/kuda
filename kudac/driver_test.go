package kudac

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/bootstrap/ddc"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

// This path must work even on a machine without a C compiler or a copy
// of the generated grammar file. Exercise the bytes used by the release.
func TestDirectCompiler(t *testing.T) {
	host, err := native.ParseTarget("host")
	if err != nil {
		t.Skip(err)
	}
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	grammarBytes, err := ddc.EncodeGTSV3Raw(lang)
	if err != nil {
		t.Fatal(err)
	}
	src, err := DriverSource(nil, grammarBytes)
	if err != nil {
		t.Fatal(err)
	}
	rebuild, err := DriverSource(os.DirFS("."), grammarBytes)
	if err != nil || !bytes.Equal(rebuild, src) {
		t.Fatalf("distributed sources disagree with embedded compiler: %v", err)
	}
	if _, err = DriverSource(os.DirFS(t.TempDir()), grammarBytes); err == nil {
		t.Fatal("missing sources accepted")
	}
	tools := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	mod, ds, err := frontend.CompileForTarget("driver.kd", src, ir.TargetNative)
	if err != nil || len(ds) > 0 {
		t.Fatalf("compiler frontend: %v (%v)", err, ds)
	}
	ir.OptimizeModule(mod)
	bin, err := native.Emit(mod, host)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "kudac"+host.ExeSuffix())
	if err = os.WriteFile(path, bin.Image, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(code int, match string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = dir
		got, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || !strings.Contains(string(got), match) {
			t.Fatalf("kudac %v: got %s (%v), want status %d containing %q", args, got, err, code, match)
		}
	}
	write("answer.kd", "pkg answer\nfunc main() -> i32 { return 6 * 7 }\n")
	write("bad.kd", "pkg bad\nfunc main( {\n")
	// The built-in grammar has precedence over arbitrary working directory
	// files. An explicit override is validated and cannot silently fall back.
	write("kuda.gtsv3raw", "not a grammar")
	run(0, "pure-Kuda", "version")
	run(0, "c23\nwasm32\ngopkg\nnative\n", "targets")
	run(0, `"ok":true`, "check", "--json", "answer.kd")
	run(0, `"ok":true`, "lint", "--json", "answer.kd")
	run(0, `"ok":true`, "verify", "--json", "answer.kd")
	run(0, "func main", "fmt", "answer.kd")
	run(1, "KD1001", "check", "--json", "bad.kd")
	run(2, "invalid grammar", "check", "answer.kd", "kuda.gtsv3raw")
	run(2, "missing input", "check", "missing.kd")
	// Each signature goes through the editor, the full frontend and the
	// independent Kuda-written checker in the release executable.
	const box = "struct Box<T> { value: T }\n"
	const pair = "struct Pair<K, V> { left: K, right: V }\n"
	for _, tc := range []struct{ name, source, code string }{
		{"method", box + "func (b: &Box<T>) Item() -> T { return b.value }", ""},
		{"forward", "func (b: &Box<T>) Item() -> T { return b.value }\n" + box, ""},
		{"explicit", box + "func (b: &Box<U>) Item<U>() -> U { return b.value }", ""},
		{"concrete", box + "func (b: &Box<i32>) Item() -> i32 { return b.value }", ""},
		{"nested", box + "func (b: &Box<[]u8>) Item() -> []u8 { return b.value }", ""},
		{"enum", "enum Choice<T> { A(T), B }\nfunc (b: &Choice<T>) One(v: T) -> T { return v }", ""},
		{"comment", pair + "func (b: &Pair<K, /* gap */ V>) Item() -> V { return b.right }", ""},
		{"concrete arity", pair + "func (b: &Pair<i32>) Item() -> i32 { return 1 }", "KD2501"},
		{"generic arity", pair + "func F<T>(b: Pair<T>) -> u32 { return 1u32 }", "KD2501"},
		{"bare", box + "func F(b: Box) -> u32 { return 1u32 }", "KD2005"},
		{"unknown template", "func F<T>(b: Mystery<T>) -> u32 { return 1u32 }", "KD2005"},
		{"unknown owner", "func (b: &Mystery<i64>) Item() -> u32 { return 1u32 }", "KD2005"},
		{"two owners", box + pair + "func (b: &Box<T>) Item() -> T { return b.value }\nfunc (p: &Pair<K,V>) Item() -> K { return p.left }", ""},
		{"duplicate", box + "func (b: &Box<T>) Item() -> T { return b.value }\nfunc (m: &Box<U>) Item<U>() -> U { return m.value }", "KD2001"},
		{"mismatch", box + "func (b: &Box<T>) Item<U>() -> U { return b.value }", "KD2501"},
		{"repeated", pair + "func (b: &Pair<U,U>) Item<U,U>() -> U { return b.left }", "KD2501"},
		{"unbound", box + "func (b: &Box<U>) Item() -> i32 { return 1 }", "KD2005"},
		{"reversed", pair + "func (b: &Pair<V,K>) Item() -> V { return b.left }", "KD2005"},
		{"arity", pair + "func (b: &Pair<K>) Item() -> K { return b.left }", "KD2005"},
		{"nested name", box + "func (b: &Box<[]T>) Item() -> i32 { return 1 }", "KD2005"},
		{"unknown result", box + "func (b: &Box<T>) Item() -> Mystery { return b.value }", "KD2005"},
		{"unknown argument", "func Always<T>(x: T, data: []Mystery) -> T { return x }", "KD2005"},
		{"concrete scope", box + "func (b: &Box<i32>) Item() -> T { return b.value }", "KD2005"},
		{"scope", box + "func (b: &Box<T>) Item() -> T { return b.value }\nfunc Other(a:T) -> T { return a }", "KD2005"},
	} {
		source := "pkg methods\n" + tc.source + "\n"
		write("method.kd", source)
		idx, report, err := check.CheckPath(filepath.Join(dir, "method.kd"))
		if err != nil {
			t.Fatal(err)
		}
		idx.Layer.Close()
		_, ds, buildErr := frontend.Compile("method.kd", []byte(source))
		if tc.code == "" {
			if len(report.Diagnostics) != 0 || len(ds) != 0 || buildErr != nil {
				t.Fatalf("%s: editor=%v frontend=%v err=%v", tc.name, report.Diagnostics, ds, buildErr)
			}
			run(0, `"ok":true`, "check", "--json", "method.kd")
		} else {
			if len(report.Diagnostics) == 0 || report.Diagnostics[0].Diag.Code != tc.code || len(ds) == 0 || ds[0].Code != tc.code {
				t.Fatalf("%s: want %s, editor=%v frontend=%v err=%v", tc.name, tc.code, report.Diagnostics, ds, buildErr)
			}
			run(1, tc.code, "check", "--json", "method.kd")
		}
	}
	for _, call := range []string{"fs.write_file", "fs.create_executable", "sys.fs.create_executable", "fs /*gap*/ . create_executable"} {
		base := "pkg grant\nfunc save(p: str, b: []u8) -> !usize { return " + call + "(p, b) }\n" +
			"func forward(p: str, b: []u8) -> !usize { return save(p, b) }\n"
		for _, row := range []string{"", " uses /fs:ro", " uses /fs2:rw", " uses /fs/dir:wo", " uses /fs:wo", " uses /fs:rw"} {
			source := base + "func Export(p: str, b: []u8) -> !usize" + row + " { return forward(p, b) }\n"
			write("grant.kd", source)
			idx, report, checkErr := check.CheckPath(filepath.Join(dir, "grant.kd"))
			if checkErr != nil {
				t.Fatal(checkErr)
			}
			idx.Layer.Close()
			_, ds, err := frontend.Compile("grant.kd", []byte(source))
			if row == " uses /fs:wo" || row == " uses /fs:rw" {
				if len(report.Diagnostics) != 0 {
					t.Fatalf("checker rejected %q: %v", source, report.Diagnostics)
				}
				if err != nil || len(ds) != 0 {
					t.Fatalf("valid %q: %v %v", source, ds, err)
				}
				run(0, `"ok":true`, "check", "--json", "grant.kd")
			} else {
				if len(report.Diagnostics) == 0 || report.Diagnostics[0].Diag.Code != "KD4201" {
					t.Fatalf("checker missed %q: %v", source, report.Diagnostics)
				}
				if len(ds) == 0 || ds[0].Code != "KD4201" {
					t.Fatalf("missing capability for %q: %v %v", source, ds, err)
				}
				run(1, "KD4201", "check", "--json", "grant.kd")
			}
		}
	}
	write("recursive.kd", `pkg grant
func a(n: i64) -> bool { if n == 0 { return fs.exists("item") } return b(n-1) }
func b(n: i64) -> bool { return a(n) }
func Inspect() -> bool uses /fs:ro { return b(2) }
`)
	run(0, `"ok":true`, "check", "--json", "recursive.kd")
	write("missing-cap.kd", `pkg grant
func main() ! { let _n = fs.create_executable("unsafe", "data".bytes())? }
`)
	run(1, "KD4201", "build", "missing-cap.kd", "must-not-exist.c")
	if _, err := os.Stat(filepath.Join(dir, "must-not-exist.c")); !os.IsNotExist(err) {
		t.Fatal("created output for denied operation")
	}
	run(0, "", "build", "answer.kd", "answer.c")
	got, err := os.ReadFile(filepath.Join(dir, "answer.c"))
	if err != nil || !bytes.Contains(got, []byte("42")) {
		t.Fatalf("answer: %q (%v)", got, err)
	}
	run(1, "", "build", "bad.kd", "answer.c")
	saved, err := os.ReadFile(filepath.Join(dir, "answer.c"))
	if err != nil || !bytes.Equal(saved, got) {
		t.Fatal("failed build changed a previous output")
	}
	run(0, "", "build", "--target=c23", "answer.kd", "selected.c")
	if selected, err := os.ReadFile(filepath.Join(dir, "selected.c")); err != nil || !bytes.Equal(selected, got) {
		t.Fatal("selecting c23 changed the default output")
	}
	write("probe.kd", driverProbe)
	testNativeDriver(t, dir, host, write, run)
	run(0, "", "build", "--target=wasm32", "probe.kd", "probe.wasm")
	wasm, err := os.ReadFile(filepath.Join(dir, "probe.wasm"))
	if err != nil || !bytes.HasPrefix(wasm, []byte("\x00asm\x01\x00\x00\x00")) ||
		!bytes.Contains(wasm, []byte("Sum")) || !bytes.Contains(wasm, []byte("Answer")) {
		t.Fatalf("missing WebAssembly header or names: %v", err)
	}
	run(0, "", "build", "--target=gopkg", "probe.kd", "probe.go")
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(dir, "probe.go"), nil, parser.AllErrors)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("probe", fset, []*ast.File{f}, nil)
	if err != nil || pkg.Scope().Lookup("Answer") == nil {
		t.Fatalf("invalid Go package: %v", err)
	}
	write("text.kd", "pkg probe\nfunc Echo(s: str) -> str { return s }\n")
	write("reserved.kd", "pkg probe\nfunc memory(x: []i64) -> i64 { return x[0] }\n")
	run(2, "unknown target", "build", "--target=typo", "probe.kd", "probe.wasm")
	run(2, "usage", "build", "--target=wasm32", "probe.kd", "probe.kd")
	run(2, "usage", "build", "--target=wasm32", "probe.kd", "probe.wasm", "probe.wasm")
	run(1, "emission failed", "build", "--target=wasm32", "reserved.kd", "probe.wasm")
	for _, target := range []string{"wasm32", "gopkg"} {
		run(1, "numeric kernel", "build", "--target="+target, "text.kd", "probe.wasm")
	}
	write("borrowed.kd", "pkg bad\nstruct Box { items: []i32 }\nvar boxes: [2]Box\nfunc main() -> i32 { return 0 }\n")
	write("oversize.kd", "pkg bad\nvar cells: [131072]u64\nvar count: u8\nfunc main() -> i32 { return 0 }\n")
	for _, opts := range [][]string{{"--target=wasm32"}, {"--target=native", "--platform=" + host.String()}} {
		build := append([]string{"build"}, opts...)
		run(1, "numeric kernel", append(build, "borrowed.kd", "invalid.out")...)
		run(1, "emission failed", append(build, "oversize.kd", "invalid.out")...)
		if _, err := os.Stat(filepath.Join(dir, "invalid.out")); !os.IsNotExist(err) {
			t.Fatalf("invalid global storage left an output for %v", opts)
		}
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "probe.wasm")); err != nil || !bytes.Equal(saved, wasm) {
		t.Fatal("rejected target overwrote a previous output")
	}
	t.Run("execute", func(t *testing.T) {
		// The external engine only consumes the final bytes. All compiler
		// invocations above ran with an empty tool directory.
		t.Setenv("PATH", tools)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, findNodeEmit(t), "-e", driverWasmProbe)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("WebAssembly: %s (%v)", out, err)
		}
	})
}

const driverProbe = `pkg probe
struct Pair { left: i64, right: i64 }
func Sum(n: i64) -> i64 {
    var acc: i64 = 0
    var i: i64 = 0
    while i < n {
        i = i + 1
        acc = acc + i
    }
    return acc
}
func Answer(n: i64) -> i64 {
    var pair: Pair
    pair.left = Sum(n)
    pair.right = pair.left
    var data: [2]i64
    data[1] = pair.right
    return data[0] + pair.left + data[1]
}
func Factorial(n: i64) -> i64 {
    if n < 2 { return 1 }
    return n * Factorial(n - 1)
}
func Scale(x: f32) -> f32 { return x * 0.75f32 + 1.5f32 }
func Pick(data: []i64, i: u64) -> i64 { return data[i] }
`

const driverWasmProbe = `
const assert = require("node:assert/strict")
const m = new WebAssembly.Module(require("node:fs").readFileSync("probe.wasm"))
assert.deepEqual(WebAssembly.Module.imports(m), [])
const f = new WebAssembly.Instance(m).exports
assert.equal(f.Sum(6n), 21n)
assert.equal(f.Answer(6n), 42n)
assert.equal(f.Factorial(12n), 479001600n)
assert.equal(f.Scale(5), 5.25)
new BigInt64Array(f.memory.buffer, 16, 2).set([1n, 42n])
assert.equal(f.Pick(16, 2, 1n), 42n)
for (const i of [2n, 0x100000001n, -1n]) {
  assert.throws(() => f.Pick(16, 2, i), WebAssembly.RuntimeError)
}
`
