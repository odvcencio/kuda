package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
