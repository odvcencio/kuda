package check_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func TestReceiverPackage(t *testing.T) {
	root := t.TempDir()
	mkpkg := func(t *testing.T, dir string, files map[string]string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, src := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	mkpkg(t, root, map[string]string{pkg.DefaultManifestFile: "[package]\nname = \"methods\"\nversion = \"0.1.0\"\n"})
	mkpkg(t, filepath.Join(root, "stock"), map[string]string{"box.kd": `pkg stock
struct Box<T> { item:T }
struct View<T> { elem:T }
func (b: &Box<T>) ViewOf() -> View<T> { return View.{elem:b.item}; }
func (v: &View<T>) Read() -> T {return v.elem}
func (b: &mut Box<T>) Write(x:T) { b.item=x }
func New<T>(x:T) -> Box<T> {return Box.{item:x};}
`})
	const body = `pkg methods
import methods.stock
struct Entry { count: i64 }
func main() -> i32 {
	var box = stock.New(Entry.{count:2})
	box.Write(Entry.{count:13})
	let value = box.ViewOf().Read()
	if value.count != 13 { return 1 }
	return 0
}
`
	for _, tc := range []struct{ name, src, code string }{
		{"chain", body, ""},
		{"wrong type", strings.Replace(body, "box.Write(Entry.{count:13})", "box.Write(8)", 1), "KD2015"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mkpkg(t, root, map[string]string{"main.kd": tc.src})
			idx, r, err := check.CheckPath(root)
			if err != nil {
				t.Fatal(err)
			}
			defer idx.Layer.Close()
			if len(r.Diagnostics) == 0 && tc.code != "" || len(r.Diagnostics) > 0 && r.Diagnostics[0].Diag.Code != tc.code {
				t.Errorf("editor, want %q got %v %+v", tc.code, err, r)
			}
			for _, target := range []ir.Target{ir.TargetNative, ir.TargetC23, ir.TargetWasm32, ir.TargetGoPkg} {
				_, _, err := pkg.CompilePackage(root, pkg.Options{Target: target, DisableCache: true})
				if (err != nil) != (tc.code != "") || err != nil && !strings.Contains(err.Error(), tc.code) {
					t.Errorf("build for %s, want %q got %v", target, tc.code, err)
				}
			}
		})
	}
}
