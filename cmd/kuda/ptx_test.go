package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestBuildPTX(t *testing.T) {
	root := t.TempDir()
	write := func(name, src string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const source = `pkg ops
@export("axpy")
func axpy(x: []f32,y: []mut f32,scale: f32) {
    par for i in 0..y.len {
        y[i] = x[i] * scale + y[i]
    }
}
`
	check := func(path, receipt, march string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), ".target "+march+"\n") || !strings.Contains(string(data), ".entry axpy(") {
			t.Fatalf("PTX: %v\n%s", err, data)
		}
		raw, err := os.ReadFile(receipt)
		if err != nil {
			t.Fatal(err)
		}
		r, err := ir.UnmarshalReceipt(raw)
		if err != nil || r.Target != "ptx" || len(r.Functions) != 1 || r.Functions[0].Name != "axpy" {
			t.Fatalf("receipt: %v\n%s", err, raw)
		}
	}
	file := write("kernels.kd", source)
	out := filepath.Join(root, "out", "test.ptx")
	receipt := filepath.Join(root, "out", "test.json")
	if err := cmdBuild([]string{"--target=ptx", "--receipt", receipt, "-o", out, file}); err != nil {
		t.Fatal(err)
	}
	check(out, receipt, "sm_80")
	module := write("ws/ops/kuda.toml", "[package]\nname = \"ops\"\n")
	write("ws/ops/kernels.kd", source)
	if err := cmdBuild([]string{"--target=ptx", "--march=sm_120", "-o", out, module}); err != nil {
		t.Fatal(err)
	}
	check(out, out+".kdreceipt.json", "sm_120")
	ws := write("ws/kuda.toml", "[workspace]\nmembers = [\"ops\"]\n")
	dir := filepath.Join(root, "workspace")
	if err := cmdBuild([]string{"--target=ptx", "--march=sm_75", "-o", dir, ws}); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(dir, "ops.ptx"), filepath.Join(dir, "ops.ptx.kdreceipt.json"), "sm_75")
	for _, flag := range []string{"--march=invalid", "--attest", "--emit-abi=c", "--profile=freestanding", "--platform=linux/amd64"} {
		if err := cmdBuild([]string{"--target=ptx", flag, "-o", out, file}); err == nil {
			t.Errorf("accepted %s", flag)
		}
	}
	unsafe := write("race.kd", strings.Replace(source, "y[i] =", "y[0] =", 1))
	if err := cmdBuild([]string{"--target=ptx", "-o", out, unsafe}); err == nil || !strings.Contains(err.Error(), "KD3007") {
		t.Fatalf("missing parallel race diagnostic: %v", err)
	}
}
