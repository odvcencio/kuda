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

func TestBuildPTXOutputAliases(t *testing.T) {
	t.Chdir(t.TempDir())
	out := "kernel.ptx"
	abs, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePTXOutput(out, abs, "ptx"); err == nil {
		t.Fatal("accepted identical output paths")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("created a conflicting output")
	}
	if err := os.WriteFile(out, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(out, "receipt.json"); err != nil {
		t.Skipf("hard links not supported: %v", err)
	}
	if err := writePTXOutput(out, "receipt.json", "new"); err == nil {
		t.Fatal("accepted hard-linked outputs")
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "old" {
		t.Fatalf("modified original output: %q %v", data, err)
	}
}

func TestBuildPTXLiterals(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "literal.kd")
	out := filepath.Join(dir, "literal.ptx")
	if err := os.WriteFile(src, []byte(`pkg ops
@export("round_inputs")
func round_inputs(x: []mut f32) {
    par for i in 0..x.len {
        x[i] = x[i] + (16777217.0f32 - 16777216.0f32)
    }
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, opt := range []bool{false, true} {
		args := []string{"--target=ptx", "-o", out, src}
		if !opt {
			args = append([]string{"--no-mir-opt"}, args...)
		}
		if err := cmdBuild(args); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		want := "0f4B800000, 0f4B800000"
		if opt {
			want = "0f00000000"
		}
		if !strings.Contains(string(data), want) || strings.Contains(string(data), "0f3F800000") {
			t.Fatalf("optimized=%v, expected rounding before subtraction:\\n%s", opt, data)
		}
	}
}

func TestBuildPTXGroups(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "matvec.kd")
	out := filepath.Join(dir, "matvec.ptx")
	const body = `pkg mv
@fastmath
@export("mv")
func mv(w: []f32,x: []f32,y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32=0.0f32
        for j in 0..x.len {
            sum = sum + w[row * x.len + j] * x[j]
        }
        y[row] = sum
    }
}
@export("move_values")
func move_values(x: []f32, y: []mut f32) {
    par for i in 0..y.len { y[i] = x[i] }
}
`
	if err := os.WriteFile(src, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--target=ptx", "--ptx-groups=4"}, {"--target=ptx", "--ptx-groups=4", "--no-mir-opt"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil || !strings.Contains(string(data), ".entry mv(") || !strings.Contains(string(data), ".entry mv_grouped(") || !strings.Contains(string(data), "kd_jobs[128]") ||
			!strings.Contains(string(data), ".entry move_values_grouped(") || !strings.Contains(string(data), "kd_jobs[96]") {
			t.Fatalf("missing grouped ABI: %v\n%s", err, data)
		}
	}
	if err := cmdBuild([]string{"--target=ptx", "--ptx-block-rows", "--ptx-groups=4", "-o", out, src}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), ".entry mv_block(") || !strings.Contains(string(data), ".entry mv_block_grouped(") || strings.Contains(string(data), ".entry move_values_block(") {
		t.Fatalf("block sums: %v", err)
	}
	if err := cmdBuild([]string{"--target=ptx", "--ptx-batch-rows=4", "-o", out, src}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), ".entry mv_batch(") || strings.Contains(string(data), ".entry move_values_batch(") {
		t.Fatalf("batched sums: %v", err)
	}
	for _, args := range [][]string{{"--target=js", "--nav-loader", "--ptx-batch-rows=2"}, {"--target=bin", "--ptx-batch-rows=2"}, {"--target=ptx", "--ptx-batch-rows=9"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err == nil || !strings.Contains(err.Error(), "ptx-batch-rows") {
			t.Fatalf("accepted %v: %v", args, err)
		}
	}
	if err := cmdBuild([]string{"--target=ptx", "--ptx-indexed-rows", "-o", out, src}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), ".entry mv_indexed(") || strings.Contains(string(data), ".entry move_values_indexed(") {
		t.Fatalf("indexed sums: %v", err)
	}
	for _, args := range [][]string{{"--target=js", "--nav-loader", "--ptx-indexed-rows"}, {"--target=bin", "--ptx-indexed-rows"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err == nil || !strings.Contains(err.Error(), "ptx-indexed-rows") {
			t.Fatalf("accepted %v: %v", args, err)
		}
	}
	for _, args := range [][]string{{"--target=js", "--nav-loader", "--ptx-block-rows"}, {"--target=bin", "--ptx-block-rows"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err == nil || !strings.Contains(err.Error(), "ptx-block-rows") {
			t.Fatalf("accepted %v: %v", args, err)
		}
	}
	if err := cmdBuild([]string{"--target=js", "--nav-loader", "--ptx-groups=2", "-o", out}); err == nil || !strings.Contains(err.Error(), "ptx-groups") {
		t.Fatalf("nav-loader accepted --ptx-groups: %v", err)
	}
	for _, args := range [][]string{{"--target=ptx", "--ptx-groups=33"}, {"--target=js", "--ptx-groups=2"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err == nil || !strings.Contains(err.Error(), "ptx-groups") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestBuildPTXRows(t *testing.T) {
	dir := t.TempDir()
	src, out := filepath.Join(dir, "rows.kd"), filepath.Join(dir, "rows.ptx")
	const body = `pkg norm
@fastmath
@export("center")
func center(x: []f32, bias: []f32, out: []mut f32, width: f32) {
    var sum: f32 = 0.0f32
    for j in 0..x.len {
        sum = sum + x[j]
    }
    let mean = sum / width
    par for i in 0..out.len {
        out[i] = x[i] - mean + bias[0]
    }
}
`
	if err := os.WriteFile(src, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--target=ptx", "--ptx-rows"}, {"--target=ptx", "--ptx-rows", "--ptx-groups=3", "--no-mir-opt"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil || !strings.Contains(string(data), ".entry center_rows(") || strings.Contains(string(data), ".entry center_rows_grouped(") != (len(args) > 2) {
			t.Fatalf("missing row entry for %v: %v", args, err)
		}
	}
	for _, args := range [][]string{{"--target=js", "--nav-loader", "--ptx-rows"}, {"--target=bin", "--ptx-rows"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err == nil || !strings.Contains(err.Error(), "ptx-rows") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestBuildPTXArgmax(t *testing.T) {
	dir := t.TempDir()
	src, out := filepath.Join(dir, "selectrows.kd"), filepath.Join(dir, "selectrows.ptx")
	const body = `pkg selectrows

@export("argmax")
func argmax_rows(logits: []f32, ids: []mut u32) {
    par for row in 0..ids.len {
        let width = logits.len / ids.len
        let start = row * width
        var best: usize = 0
        for j in 1..width {
            if logits[start + j] > logits[start + best] {
                best = j
            }
        }
        ids[row] = best as u32
    }
}
`
	if err := os.WriteFile(src, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--target=ptx", "--ptx-split-rows"}, {"--target=ptx", "--ptx-split-rows", "--no-mir-opt", "--ptx-groups=2"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil || !strings.Contains(string(data), ".entry argmax_parts(") || !strings.Contains(string(data), ".entry argmax_finish(") {
			t.Fatalf("missing split argmax: %v", err)
		}
	}
	for _, args := range [][]string{{"--target=js", "--nav-loader", "--ptx-split-rows"}, {"--target=bin", "--ptx-split-rows"}} {
		if err := cmdBuild(append(args, "-o", out, src)); err == nil || !strings.Contains(err.Error(), "ptx-split-rows") {
			t.Fatalf("accepted %v: %v", args, err)
		}
	}
}
