package x_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/x"
)

func TestAllXModulesParseAndCompileClean(t *testing.T) {
	want := []string{"media", "netplay", "scene3d", "slides", "textlayout", "turboquant", "web"}
	if got := x.Modules(); !slices.Equal(got, want) {
		t.Fatalf("Modules() = %v, want %v", got, want)
	}
	files, err := fs.Glob(x.FS(), "*.kd")
	if err != nil || len(files) != len(want) {
		t.Fatalf("embedded files = %v, err = %v", files, err)
	}
	calls := map[string]string{
		"media":      "media.AudioRingNextSlot(1u64, 7u64)",
		"netplay":    "netplay.StepRngNext(1u64)",
		"scene3d":    "scene3d.RenderPassWritesDepth(scene3d.RenderPass.Opaque)",
		"slides":     "slides.Clamp01(0.5)",
		"textlayout": `textlayout.IsValidUtf8(b"OK")`,
		"turboquant": "turboquant.L2NormSqF32([1.0f32, 2.0f32])",
		"web":        "web.HttpStatusOk(200)",
	}
	for _, name := range want {
		t.Run(name, func(t *testing.T) {
			path := "x/" + name + ".kd"
			module := "x." + name
			src, ok := x.Source(name)
			if !ok || len(src) == 0 {
				t.Fatalf("missing %s", path)
			}
			for _, key := range []string{module, name + ".kd"} {
				if got, ok := x.Source(key); !ok || !bytes.Equal(src, got) {
					t.Fatalf("Source(%q) differs from Source(%q)", key, name)
				}
			}
			root, _, err := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), frontend.InsertSemicolons(src))
			if err != nil || root == nil || root.HasError() || root.HasErrorOrMissing() {
				t.Fatalf("%s failed CST parse: %v", path, err)
			}
			mod, diags, err := frontend.Compile(path, src)
			if err != nil || len(diags) != 0 {
				t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, diags))
			}
			if mod.Package != module || len(mod.Funcs) == 0 {
				t.Fatalf("expected nonempty %s, got %s (%d funcs)", module, mod.Package, len(mod.Funcs))
			}
			rep, err := lint.LintKDSource(path, src, lint.Options{Strict: true, CheckArchInvariants: true})
			if err != nil || !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
				t.Fatalf("lint %s: %v, report %+v", path, err, rep)
			}

			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "kuda.toml"), []byte("[package]\nname = \"demo\"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			driver := "pkg demo\nimport " + module + "\nfunc main() -> i32 { let value = " + calls[name] + "; return 0 }\n"
			if err := os.WriteFile(filepath.Join(dir, "main.kd"), []byte(driver), 0600); err != nil {
				t.Fatal(err)
			}
			_, proj, err := pkg.CompileProject(dir, pkg.Options{DisableCache: true})
			if err != nil {
				t.Fatal(err)
			}
			if dep := proj.PkgByName[module]; dep == nil || !dep.IsStd || dep.Dir != "x://"+name || dep.RootDir != dep.Dir {
				t.Fatalf("expected embedded import %s, got %v", module, proj.Order)
			}
		})
	}
}

func TestMediaZeroAllocC23AndWasm32(t *testing.T) {
	src, _ := x.Source("media")
	mod, diags, err := frontend.Compile("x/media.kd", src)
	if err != nil || len(diags) != 0 {
		t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	art, err := wasm32.EmitArtifact(mod)
	if err != nil || len(art.Bytes) == 0 {
		t.Fatalf("emit media.wasm: %v", err)
	}
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	c, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c23.BuildCSource(t.Context(), c.Source+"\nint main(void){return 0;}\n", c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "media"), NoCache: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.AllZeroAlloc {
		t.Fatal("media allocation check failed")
	}
}
