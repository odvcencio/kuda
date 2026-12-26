package eos_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/dsl/eos"
)

func BenchmarkEOSParseAndLower(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		prog, diags, err := eos.ParseString("flagship.eos", flagshipEOS)
		if err != nil || len(diags) > 0 {
			b.Fatal(err, diags)
		}
		if _, _, err := eos.Lower(prog); err != nil {
			b.Fatal(err)
		}
	}
}

func TestMeasureEOSGoPkgLatency(t *testing.T) {
	ctx := context.Background()
	prog, _, err := eos.ParseString("flagship.eos", flagshipEOS)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	_, err = eos.CompileAll(ctx, prog, eos.CompileOptions{
		OutDir:       outDir,
		GoPkgName:    "eosbench",
		GoModulePath: "example.com/eosbench",
	})
	if err != nil {
		t.Fatal(err)
	}
	gpDir := filepath.Join(outDir, "gopkg")
	benchSrc := `package eosbench
import "testing"
func BenchmarkEosQ8Matvec16x64(b *testing.B) {
	qs := make([]byte, 16*64)
	sc := make([]float32, 16*2)
	x := make([]float32, 64)
	y := make([]float32, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EosQ8Matvec(qs, sc, x, y, 16, 64)
	}
}
func BenchmarkEosQ4Matvec16x64(b *testing.B) {
	qs := make([]byte, 16*32)
	sc := make([]float32, 16*2)
	x := make([]float32, 64)
	y := make([]float32, 16)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EosQ4Matvec(qs, sc, x, y, 16, 64)
	}
}
func BenchmarkEosRMSNorm256(b *testing.B) {
	x := make([]float32, 256)
	w := make([]float32, 256)
	y := make([]float32, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EosRmsnorm(x, w, y, 256, 1e-5)
	}
}
func BenchmarkEosSiLU256(b *testing.B) {
	x := make([]float32, 256)
	y := make([]float32, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		EosSilu(x, y, 256)
	}
}
`
	if err := os.WriteFile(filepath.Join(gpDir, "eos_bench_test.go"), []byte(benchSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "go", "test", "-run", "^$", "-bench", "^BenchmarkEos", "-benchtime=250ms", "-benchmem", ".")
	cmd.Dir = gpDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("eos gopkg benchmark failed: %v\n%s", err, string(out))
	}
	t.Logf("EOS GoPkg CGO_ENABLED=0 benchmarks:\n%s", strings.TrimSpace(string(out)))
	_ = fmt.Sprintf("")
}
