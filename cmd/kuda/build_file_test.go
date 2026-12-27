package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBuildModuleSourceFile(t *testing.T) {
	root := t.TempDir()
	for path, src := range map[string]string{
		"kuda.toml":         "[package]\nname = \"app\"\n",
		"lib/value.kd":      "pkg app.lib\nfunc Value() -> i32 { return 42 }\n",
		"nested/sibling.kd": "pkg app.nested\nimport app.lib\nfunc Answer() -> i32 { return lib.Value() }\n",
		"nested/main.kd":    "pkg app.nested\nfunc main() -> i32 { return Answer()-42 }\n",
	} {
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "nested", "main.kd")
	t.Run("check", func(t *testing.T) {
		if status, err := cmdCheck([]string{"--no-cache", file}); err != nil || status != 0 {
			t.Fatalf("check exit %d: %v", status, err)
		}
	})
	t.Run("run", func(t *testing.T) {
		if _, err := exec.LookPath("ftlc"); err != nil {
			t.Skip(err)
		}
		if status, err := cmdRun([]string{"--no-cache", file}); err != nil || status != 0 {
			t.Fatalf("run exit %d: %v", status, err)
		}
	})
	for _, target := range []string{"c23", "wasm32"} {
		t.Run(target, func(t *testing.T) {
			if target == "c23" {
				if _, err := exec.LookPath("ftlc"); err != nil {
					t.Skip("ftlc unavailable")
				}
			}
			out := filepath.Join(root, "out-"+target)
			if err := cmdBuild([]string{"--target=" + target, "-o", out, file}); err != nil {
				t.Fatal(err)
			}
			receipt, err := os.ReadFile(out + ".kdreceipt.json")
			if err != nil || !bytes.Contains(receipt, []byte("Value")) {
				t.Fatalf("missing linked dependency: %v\n%s", err, receipt)
			}
			if target == "c23" {
				if err := exec.Command(out).Run(); err != nil {
					t.Fatal(err)
				}
			} else if node, err := exec.LookPath("node"); err == nil {
				script := "const m=new WebAssembly.Module(require('fs').readFileSync(process.argv[1])); process.exit(new WebAssembly.Instance(m,{}).exports.Answer()===42?0:1)"
				if log, err := exec.Command(node, "-e", script, out).CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, log)
				}
			}
		})
	}
	if err := cmdBuild([]string{"--target=wasm32", "-o", filepath.Join(root, "missing"), filepath.Join(root, "nested", "missing.kd")}); err == nil {
		t.Fatal("built missing source")
	}
}

func TestFreestandingNativeIO(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "stubs.kd")
	const src = `pkg probe
func Verify() -> i32 uses /net:rw, /rand:ro {
    var buf: [32]u8
    var peer: [64]u8
    var fds: [2]i32
    var events: [2]u16
    var ready: [2]u16
    let a = net.dial_timeout("[:::1]:80", 1)
    let b = net.write_timeout(-1, b"abc", 1)
    let c = net.shutdown(-1, 3)
    let d = net.peer_addr(-1, peer[..])
    let e = net.udp_bind("::1:0")
    let f = net.udp_send_to(-1, "[::1]:80", b"hello")
    let g = net.udp_recv_from(-1, buf[..], peer[..], 1)
    let h = net.poll(fds[..], events[0..1], ready[..], 1)
    let i = rand.fill(buf[..])
    if a.err != 95 || b.err != 95 || c.err != 95 || d.err != 95 { return 1 }
    if e.err != 95 || f.err != 95 || g.err != 95 || h.err != 95 { return 2 }
    if i.err != 95 { return 3 }
    return 0
}
func main() -> i32 uses /net:rw, /rand:ro { return Verify() }
`
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("c23", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("freestanding ELF")
		}
		out := filepath.Join(dir, "stubs")
		if err := cmdBuild([]string{"--target=c23", "--profile=freestanding", "-o", out, file}); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command(out).Run(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("wasm32", func(t *testing.T) {
		out := filepath.Join(dir, "stubs.wasm")
		if err := cmdBuild([]string{"--target=wasm32", "-o", out, file}); err != nil {
			t.Fatal(err)
		}
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip(err)
		}
		const script = "const m=new WebAssembly.Module(require('fs').readFileSync(process.argv[1]));if(WebAssembly.Module.imports(m).length)throw Error('host import');process.exit(new WebAssembly.Instance(m,{}).exports.Verify())"
		if log, err := exec.Command(node, "-e", script, out).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, log)
		}
	})
}

func TestStandaloneWebSources(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "hero.kdm")
	if err := os.WriteFile(input, []byte("package demo\ncomponent Hero(name: str) { <h1>{name}</h1> }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"hero.kd", []string{"--emit-kd", input}, "func RenderHero("},
		{"boot.js", []string{"--target=js", "--browser-runtime"}, "export function applyGSXM("},
		{"gpu.js", []string{"--target=js", "--gpu-runtime"}, "export function createGPUPlayer("},
	} {
		file := filepath.Join(dir, "gen", tc.name)
		if err := cmdBuild(append(tc.args, "-o", file)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(file)
		if err != nil || !bytes.Contains(data, []byte(tc.want)) {
			t.Fatalf("%s missing %q: %v", tc.name, tc.want, err)
		}
	}
	for _, args := range [][]string{{"--emit-kd", "-o", input, input}, {"--browser-runtime", "--target=js", input}, {"--browser-runtime", "--target=c23"}, {"--browser-runtime", "--gpu-runtime", "--target=js"}, {"--gpu-runtime", "--target=c23"}} {
		if err := cmdBuild(args); err == nil {
			t.Fatalf("accepted conflicting build arguments %q", args)
		}
	}
}

func TestVerifyModuleSourceFile(t *testing.T) {
	root := t.TempDir()
	for path, src := range map[string]string{
		"kuda.toml":    "[package]\nname = \"app\"\n",
		"lib/value.kd": "pkg app.lib\nfunc Value() -> i32 { return 42 }\n",
		"nested/helper.kd": `pkg app.nested
import app.lib
func Answer() -> i32 { return lib.Value() }
`,
		"nested/main.kd": `pkg app.nested
@requires(x >= 0)
@ensures(result >= 42)
func Check(x: i32) -> i32 { return Answer() + x }
verify "imported answer" {
	assert(Answer() == 42)
}
func main() -> i32 { return Check(0) - 42 }
`,
	} {
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("nested file in project", func(t *testing.T) {
		file := filepath.Join(root, "nested", "main.kd")
		if status, err := cmdVerify([]string{file}); err != nil || status != 0 {
			t.Fatalf("verify %s exit %d: %v", file, status, err)
		}
	})

	t.Run("project subdir", func(t *testing.T) {
		dir := filepath.Join(root, "nested")
		if status, err := cmdVerify([]string{dir}); err != nil || status != 0 {
			t.Fatalf("verify %s exit %d: %v", dir, status, err)
		}
	})

	t.Run("root manifest and dir", func(t *testing.T) {
		rootMain := filepath.Join(root, "main.kd")
		rootSrc := `pkg app
import app.lib
verify "root imported answer" {
	assert(lib.Value() == 42)
}
func main() -> i32 { return lib.Value() - 42 }
`
		if err := os.WriteFile(rootMain, []byte(rootSrc), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{root, filepath.Join(root, "kuda.toml"), rootMain} {
			if status, err := cmdVerify([]string{target}); err != nil || status != 0 {
				t.Fatalf("verify %s exit %d: %v", target, status, err)
			}
		}
	})

	t.Run("failing imported verify fails", func(t *testing.T) {
		badRoot := t.TempDir()
		for path, src := range map[string]string{
			"kuda.toml":    "[package]\nname = \"badapp\"\n",
			"lib/value.kd": "pkg badapp.lib\nfunc Value() -> i32 { return 7 }\n",
			"main.kd": `pkg badapp
import badapp.lib
verify "bad imported answer" {
	assert(lib.Value() == 42)
}
func main() -> i32 { return 0 }
`,
		} {
			name := filepath.Join(badRoot, path)
			if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		status, err := cmdVerify([]string{filepath.Join(badRoot, "main.kd")})
		if err == nil && status == 0 {
			t.Fatal("expected verify failure for failing assertion against imported package")
		}
	})

	t.Run("standalone file preserved", func(t *testing.T) {
		dir := t.TempDir()
		solo := filepath.Join(dir, "solo.kd")
		if err := os.WriteFile(solo, []byte("pkg solo\nverify \"ok\" { assert(1 + 1 == 2) }\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.kd"), []byte("pkg solo\nfunc Helper() -> i32 { return 9 }\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if status, err := cmdVerify([]string{solo}); err != nil || status != 0 {
			t.Fatalf("standalone verify exit %d: %v", status, err)
		}
	})

	t.Run("missing file inside project errors", func(t *testing.T) {
		missing := filepath.Join(root, "nested", "missing.kd")
		if status, err := cmdVerify([]string{missing}); err == nil && status == 0 {
			t.Fatal("expected error for missing file inside project")
		}
	})
}
