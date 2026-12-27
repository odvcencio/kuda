package gopkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// Exercise a real assembly kernel with slice parameters. A local array
// would make this function ineligible for the leaf ABI.
func TestSliceBoundsInLeafKernel(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skip(err)
	}
	const src = `pkg views
@export("span")
func span(a: []i64, lo: i64, hi: i64) -> i64 {
    let v = a[lo..hi]
    if v.len == 0 {return 0}
    return (v.len as i64) * 100 + v[0]
}`
	mod, ds, err := frontend.CompileForTarget("views.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatalf("%v: %+v", err, ds)
	}
	dir := t.TempDir()
	res, err := Emit(mod, dir, Options{ModulePath: "example.com/views", PackageName: "views"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AsmKernels) != 1 || res.AsmKernels[0].GoName != "Span" {
		t.Fatalf("missing assembly kernel %+v", res.PureGoOnlyFuncs)
	}
	const check = `package views
import "testing"

func TestSpan(t *testing.T) {
    xs:=[]int64{2,4,6,8,10,12}
    for _,c:=range []struct{lo,hi,want int64}{
        {0,3,302}, {2,99,206}, {5,9,0}, {3,1,0}, {-1,1,0}, {1,1<<32+2,304},
    } {
        if got:=Span(xs[:4],c.lo,c.hi);got!=c.want {t.Fatalf("%+v gave %d",c,got)}
    }
    if Span(nil,0,77)!=0 {t.Fatal("nonempty nil slice")}
}`
	if err := os.WriteFile(filepath.Join(dir, "views_test.go"), []byte(check), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tags := range []string{"", "purego"} {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-tags="+tags, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		if log, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("tags %q: %v\n%s", tags, err, log)
		}
	}
}
