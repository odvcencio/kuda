package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/pkg"
)

func cmdNew(args []string) error {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	tmpl := fs.String("template", "cli", "project template: cli, cell, web, sci, scene3d")
	script := fs.Bool("script", false, "create a single executable #!/usr/bin/env -S kuda run script file")
	force := fs.Bool("force", false, "overwrite existing scaffold files")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return fmt.Errorf("usage: kuda new [--script] <name> [--template=cli|cell|web|sci|scene3d]")
	}
	name := pos[0]
	if *script {
		return scaffoldScript(name, *force)
	}
	dir := name
	pkgName := filepath.Base(filepath.Clean(name))
	return scaffoldProject(dir, pkgName, *tmpl, *force)
}

func scaffoldScript(path string, force bool) error {
	if !strings.HasSuffix(path, ".kd") {
		path += ".kd"
	}
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("refusing to overwrite existing script %s (pass --force)", path)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	const src = `#!/usr/bin/env -S kuda run

func main() ! uses /io/stdout:wo {
    let argc: usize = os.argc()
    if argc > 1 {
        println("hello, {os.argv(1)}")
    } else {
        println("hello from kuda script")
    }
}
`
	if err := os.WriteFile(path, []byte(src), 0o755); err != nil {
		return err
	}
	fmt.Printf("created executable script %s (mode=0755)\n", path)
	return nil
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	tmpl := fs.String("template", "cli", "project template: cli, cell, web, sci, scene3d")
	name := fs.String("name", "", "package name (defaults to directory name)")
	force := fs.Bool("force", false, "overwrite existing scaffold files")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	dir := "."
	if len(pos) > 0 {
		dir = pos[0]
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	pkgName := strings.TrimSpace(*name)
	if pkgName == "" {
		pkgName = filepath.Base(absDir)
	}
	return scaffoldProject(dir, pkgName, *tmpl, *force)
}

func sanitizeTemplatePkg(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_':
			b.WriteByte(c)
		case c == '-' || c == ' ':
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "app"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "p_" + out
	}
	return out
}

func scaffoldProject(dir, rawName, tmpl string, force bool) error {
	pkgName := sanitizeTemplatePkg(rawName)
	tmpl = strings.ToLower(strings.TrimSpace(tmpl))

	manifest := &pkg.Manifest{
		Package: pkg.PackageMeta{
			Name:    pkgName,
			Version: "0.1.0",
			Edition: "2026",
		},
		Dependencies: map[string]pkg.Dependency{},
	}

	var mainSrc string
	switch tmpl {
	case "cli":
		manifest.Capabilities = []string{"/io/stdout:wo"}
		manifest.Targets = []string{"bin"}
		mainSrc = fmt.Sprintf(`// %s — Kuda CLI project
pkg %s

import std.core

func ComputeAnswer(x: i64) -> i64 {
    return core.ClampI64(x, 0, 100)
}

func main() -> i32 uses /io/stdout:wo {
    let ans: i64 = ComputeAnswer(42)
    println(ans)
    if ans == 42 {
        return 0
    }
    return 1
}
`, pkgName, pkgName)

	case "cell":
		manifest.Capabilities = []string{"/fs/workspace:ro", "/clock:ro", "/io/stdout:wo"}
		manifest.Targets = []string{"bin"}
		mainSrc = fmt.Sprintf(`// %s — zero-alloc Tier-1 cells sandbox project
pkg %s

@wire(size = 24, align = 4)
@derive(Eq, Wire)
struct PacketHeader {
    magic: u32le = 0x4b554441,
    version: u16le = 1,
    opcode: u16le,
    seq: u32le,
    payload_size: u32le,
    status: i32le,
    flags: u32le,
}

@assert_fact(allocates == none)
func main() -> i32 uses /fs/workspace:ro, /clock:ro, /io/stdout:wo {
    let hdr: PacketHeader = PacketHeader.{
        opcode: 1,
        seq: 1,
        payload_size: 0,
        status: 0,
        flags: 0,
    }
    let budget: Bytes = 64KiB
    arena scratch(4KiB) {
        let buf = scratch.alloc_zeroed(32)
        assert(buf.len == 32)
    }
    println("CELL_OK")
    if hdr.magic == 0x4b554441 && budget.as_u64() == 65536 && @sizeof(PacketHeader) == 24 {
        return 0
    }
    return 1
}
`, pkgName, pkgName)

	case "web":
		manifest.Capabilities = []string{"/dom/counter:rw"}
		manifest.Targets = []string{"wasm32", "js"}
		mainSrc = fmt.Sprintf(`package %s;

@island component Counter() uses /dom/counter:rw {
  signal count: i64 = 0;
  signal locked: bool = false;
  derived doubled: i64 = count * 2;

  @invariant(count >= 0 && count <= 10)
  @eventually(count >= 0)
  @fair(increment)

  @requires(count < 10 && !locked)
  @ensures(count == old(count) + 1)
  func increment() {
    count = count + 1
  }

  @requires(count > 0 && !locked)
  @ensures(count == old(count) - 1)
  func decrement() {
    count = count - 1
  }

  func reset() {
    if (!locked) {
      count = 0
    }
  }

  <style>
    .card { display: inline-flex; gap: 0.75rem; align-items: center; padding: 1rem; border-radius: 8px; }
    .val { font-weight: 700; }
  </style>
  <main class="card">
    <output class="val">{count}</output>
    <span>{doubled}</span>
    <button type="button" @click={increment}>+</button>
    <button type="button" @click={decrement}>-</button>
    <button type="button" @click={reset}>Reset</button>
  </main>
}
`, pkgName)

	case "sci":
		manifest.Capabilities = []string{"/io/stdout:wo"}
		manifest.Targets = []string{"bin", "gopkg"}
		mainSrc = fmt.Sprintf(`// %s — zero-GC scientific computing project
pkg %s

@assert_fact(allocates == none)
func DotF64(a: []f64, b: []f64) -> f64 {
    var n = a.len
    if b.len < n {
        n = b.len
    }
    var acc: f64 = 0.0f64
    for i in 0..n {
        acc = acc + a[i] * b[i]
    }
    return acc
}

@target(bin, native)
func main() -> i32 uses /io/stdout:wo {
    let a: [4]f64 = [1.0f64, 2.0f64, 3.0f64, 4.0f64]
    let b: [4]f64 = [2.0f64, 0.5f64, 1.0f64, 3.0f64]
    var acc: f64 = 0.0f64
    for i in 0..4 {
        acc = acc + a[i] * b[i]
    }
    println(acc)
    if acc > 17.9f64 && acc < 18.1f64 {
        return 0
    }
    return 1
}
`, pkgName, pkgName)

	case "scene3d":
		manifest.Capabilities = []string{"/gpu:rw", "/io/stdout:wo"}
		manifest.Targets = []string{"bin", "wasm32"}
		mainSrc = fmt.Sprintf(`// %s — standalone 3D GPU/SIMD scene project
pkg %s

@wire(size = 32, align = 16)
@derive(Eq, Wire)
struct BVHNode {
    min_x: f32,
    min_y: f32,
    min_z: f32,
    left_or_first: u32le,
    max_x: f32,
    max_y: f32,
    max_z: f32,
    right_or_count: u32le,
}

@target(bin, wasm32)
@assert_fact(allocates == none)
func FrustumExtent(scale: f32, bias: f32) -> u32 {
    let v: vec4f = simd.fma(simd.splat(scale), simd.splat(2.0f32), simd.splat(bias))
    return v.x as u32
}

@target(bin)
func main() -> i32 uses /io/stdout:wo {
    let e: u32 = FrustumExtent(3.0f32, 1.0f32)
    println(e)
    if e == 7 && @sizeof(BVHNode) == 32 {
        return 0
    }
    return 1
}
`, pkgName, pkgName)

	default:
		return fmt.Errorf("unknown --template=%q (expected cli, cell, web, sci, or scene3d)", tmpl)
	}

	manifestPath := filepath.Join(dir, pkg.DefaultManifestFile)
	mainName := "main.kd"
	if tmpl == "web" {
		mainName = "app.kdm"
	}
	mainPath := filepath.Join(dir, mainName)
	gitignorePath := filepath.Join(dir, ".gitignore")

	if !force {
		for _, p := range []string{manifestPath, mainPath} {
			if _, err := os.Stat(p); err == nil {
				return fmt.Errorf("%s already exists (pass --force to overwrite)", p)
			}
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(manifestPath, manifest.Format(), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(mainPath, []byte(mainSrc), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(gitignorePath, []byte(".kuda/\ndist/\n"), 0o644); err != nil {
		return err
	}

	fmt.Printf("created Kuda project %q (template=%s) at %s\n", pkgName, tmpl, dir)
	fmt.Printf("  %s\n  %s\n  %s\n", manifestPath, mainPath, gitignorePath)
	return nil
}
