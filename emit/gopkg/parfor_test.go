package gopkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestParForGeneratedRace(t *testing.T) {
	const src = `pkg chunks
@export("init_data")
func init_data(out: []mut i64, bias: i64) -> void {
    par for i in 0..out.len {
        out[i] = (i as i64) + bias;
    }
}
@budget(threads = 3)
@export("fill")
func fill(out: []mut i64, lo: i64, hi: i64, bias: i64) -> void {
    par for i in lo..=hi {
        if i < 0 { continue; }
        let v: i64 = i * 7 + bias;
        out[i] = out[i] + v;
    }
}
`
	mod, d, err := frontend.CompileForTarget("chunks.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatal(err, d)
	}
	dir := t.TempDir()
	res, err := Emit(mod, dir, Options{PackageName: "chunks", ModulePath: "example.com/chunks"})
	if err != nil {
		t.Fatal(err)
	}
	mir, err := os.ReadFile(filepath.Join(dir, "chunks_mir_purego.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.AsmKernels) != 0 || !strings.Contains(string(mir), "sync.WaitGroup") || !strings.Contains(string(mir), "uint64(3)") {
		t.Fatalf("expected bounded Go workers:\n%s", mir)
	}
	const test = `package chunks
import "testing"
func TestFill(t *testing.T) {
    data:=make([]int64,10000)
    InitData(data,9)
    Fill(data,-3,9999,11)
    Fill(data,3,2,100)
    Fill(data,0,0,5)
    for i,v:=range data {
        want:=int64(i)*8+20
        if i==0 {want+=5}
        if v!=want {t.Fatalf("data[%d]=%d want %d",i,v,want)}
    }
}
`
	if err := os.WriteFile(filepath.Join(dir, "chunks_test.go"), []byte(test), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-race", "-count=1", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, mir)
	}
	t.Logf("%s", out)
}
