package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/ir"
)

func TestNativeBuildNoToolchain(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	src := filepath.Join("..", "..", "examples", "hello_cell.kd")
	run := func() {
		t.Helper()
		if err := cmdBuild([]string{"--target=native", "--platform=all", "--attest", "--proof-opt", "-o", dir, src}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		b, e := os.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	run()
	var manifest strings.Builder
	for _, target := range native.Targets() {
		name := fmt.Sprintf("hello_cell-%s-%s%s", target.OS, target.Arch, target.ExeSuffix())
		path := filepath.Join(dir, name)
		image := read(path)
		sum := fmt.Sprintf("%x", sha256.Sum256(image))
		fmt.Fprintf(&manifest, "%s  %s\n", sum, name)
		r, err := ir.UnmarshalReceipt(read(path + ".kdreceipt.json"))
		if err != nil || r.Target != "native" || r.Platform != target.String() || r.ImageSHA256 != sum {
			t.Fatalf("receipt %s: %+v %v", target, r, err)
		}
		if code, err := cmdVerifyReceipt([]string{path, path + ".slsa.json", "--sbom", path + ".cdx.json"}); err != nil || code != 0 {
			t.Fatalf("verify %s: %d %v", target, code, err)
		}
	}
	run()
	if actual := read(filepath.Join(dir, "SHA256SUMS")); string(actual) != manifest.String() {
		t.Fatalf("non-reproducible: %s, want %s", actual, &manifest)
	}
}

func TestNativeRunProject(t *testing.T) {
	if _, e := native.ParseTarget("host"); e != nil {
		t.Skip(e)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, f := range []string{"main.kd", "math.kd", "kuda.toml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "examples", "workspace_demo", f))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, f), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(dir, "main.kd")
	out := filepath.Join(dir, "program")
	if err := cmdBuild([]string{"--target=native", "--locked", "-o", out, src}); err == nil || !strings.Contains(err.Error(), "KD5010") {
		t.Fatalf("expected missing lock, got %v", err)
	}
	if err := cmdBuild([]string{"--cc=native", "--no-cache", "-o", out, src}); err != nil {
		t.Fatal(err)
	}
	if code, err := cmdRun([]string{"--target=native", "--no-cache", src}); err != nil || code != 0 {
		t.Fatalf("run project: %d %v", code, err)
	}
	manifest := filepath.Join(dir, "kuda.toml")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`["bin"]`), []byte(`["native","wasm32"]`), 1)
	if err = os.WriteFile(manifest, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cmdBuild([]string{"--no-cache", "-o", out, dir}); err != nil {
		t.Fatal(err)
	}
	if code, err := cmdRun([]string{"--no-cache", src}); err != nil || code != 0 {
		t.Fatalf("manifest default: %d %v", code, err)
	}
}

func TestNativePreflight(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	good := []byte("pkg hello\nfunc main() {}\n")
	src := filepath.Join(dir, "hello.kd")
	out := filepath.Join(dir, "output")
	for path, data := range map[string][]byte{src: good, out: []byte("preserve")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range [][]string{
		{"-o", src}, {"-o", out, "--receipt", src}, {"-o", out, "--receipt", out},
		{"-o", out, "--attest", "--receipt", out + ".cdx.json"},
		{"--cc=clang"}, {"--runtime=fibers"}, {"--march=haswell"},
		{"--platform=linux/amd64,linux/amd64"}, {"--platform=linux/sparc"},
		{"--platform=linux/amd64,"}, {"--platform=all", "--receipt", out},
	} {
		args := append(append([]string{"--target=native"}, test...), src)
		if err := cmdBuild(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if err := os.Link(out, out+".kdreceipt.json"); err == nil {
		if err := cmdBuild([]string{"--target=native", "-o", out, src}); err == nil {
			t.Fatal("accepted hard-linked receipt")
		}
	}
	if data, _ := os.ReadFile(out); string(data) != "preserve" {
		t.Fatal("changed existing output")
	}
	if data, _ := os.ReadFile(src); !bytes.Equal(data, good) {
		t.Fatal("changed input")
	}
	if entries, _ := os.ReadDir(dir); len(entries) > 3 {
		t.Fatal("unexpected artifacts on failure", entries)
	}
}

func TestNativeFileTools(t *testing.T) {
	host, err := native.ParseTarget("host")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	build := func(src, name string) string {
		t.Helper()
		out := filepath.Join(dir, name+host.ExeSuffix())
		if err := cmdBuild([]string{"--target=native", "--no-cache", "--proof-opt", "-o", out, filepath.Join("..", "..", "examples", src)}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	wc := build("wc_script.kd", "wc")
	grep := build("kdgrep", "grep")
	check := func(bin string, code int, want string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		got, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || string(got) != want {
			t.Errorf("%s %q: got %q (%v), want %q and exit %d", bin, args, got, err, want, code)
		}
	}
	const file = "words κ.txt"
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check(wc, 2, "usage: wc_script <path>\n")
	check(wc, 1, "missing file: "+file+"\n", file)
	check(grep, 2, "usage: kdgrep <needle> <path>\n")
	check(grep, 1, "kdgrep: missing file: "+file+"\n", "λ", file)
	write("λ one\r\n\nabc\nλ two")
	check(grep, 0, file+":1: λ one\n"+file+":4: λ two\nmatches=2\n", "λ", file)
	check(grep, 1, "matches=0\n", "z", file)
	write(strings.Repeat("a\n", 32768))
	check(wc, 0, file+": 32768 lines, 65536 bytes\n", file)
	write(strings.Repeat("a", 65537))
	check(wc, 12, "", file)
}
