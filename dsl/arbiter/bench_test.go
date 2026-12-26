package arbiter_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/dsl/arbiter"
)

func BenchmarkArbiterEvalReference(b *testing.B) {
	pol, _, err := arbiter.ParseString("payments_guard.arb", flagshipFraudArb)
	if err != nil {
		b.Fatal(err)
	}
	_, spec, err := arbiter.Lower(pol)
	if err != nil {
		b.Fatal(err)
	}
	in := map[string]any{
		"tx.amount":            int64(250_000_000),
		"tx.fee_bps":           int64(150),
		"tx.merchant_category": "retail",
		"tx.country":           "US",
		"tx.latency":           int64(2_000_000_000),
		"account.age_days":     int64(120),
		"account.has_2fa":      true,
		"account.flagged":      false,
		"account.tx_count_1h":  int64(2),
		"subject.id":           int64(42),
	}
	b.ReportAllocs()
	b.ResetTimer()
	var sink uint64
	for i := 0; i < b.N; i++ {
		sink ^= arbiter.EvalReference(pol, spec, in).Decision.Raw
	}
	_ = sink
}

func TestMeasureAllBackendsLatency(t *testing.T) {
	ctx := context.Background()
	pol, _, err := arbiter.ParseString("payments_guard.arb", flagshipFraudArb)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	bundle, err := arbiter.CompileAll(ctx, pol, arbiter.CompileOptions{
		OutDir:       outDir,
		GoPkgName:    "arbbench",
		GoModulePath: "example.com/arbbench",
	})
	if err != nil {
		t.Fatal(err)
	}

	vecs := buildTestVectors(64)
	rawVecs := make([][]byte, len(vecs))
	for i, v := range vecs {
		rawVecs[i] = bundle.Spec.EncodeContext(v)
	}

	// 1. Native C23 (`ftlc -O3`): 10,000 loops x 64 vecs = 640,000 policy+hash+expert evals!
	natLoops := 10_000
	natRes, err := arbiter.RunNativeBatch(ctx, bundle, rawVecs, "", natLoops)
	if err != nil {
		t.Fatal(err)
	}
	natNsPerEval := float64(natRes.ElapsedNs) / float64(natLoops*len(rawVecs))

	// 2. WASM32 live in Node v26.12.1 (256 vecs)
	wasmRes, err := arbiter.RunWasmBatch(ctx, "", bundle.WasmBytes, rawVecs, true)
	if err != nil {
		t.Fatal(err)
	}
	wasmNsPerEval := float64(wasmRes.ElapsedNs) / float64(len(rawVecs))

	// 3. Generated `CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2 vs `-tags purego`!)
	gpDir := filepath.Join(outDir, "gopkg")
	benchSrc := `package arbbench

import "testing"

func BenchmarkGoPkgAsm(b *testing.B) {
	var c ArbContext
	c.FTxAmount = 250_000_000
	c.FTxFeeBps = 150
	c.FAccountAgeDays = 120
	c.FAccountHas2fa = 1
	c.FAccountTxCount1h = 2
	c.FSubjectID = 42
	var sink uint64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sink ^= ArbEvalPolicy(&c)
	}
	_ = sink
}

func BenchmarkGoPkgPureGo(b *testing.B) {
	var c ArbContext
	c.FTxAmount = 250_000_000
	c.FTxFeeBps = 150
	c.FAccountAgeDays = 120
	c.FAccountHas2fa = 1
	c.FAccountTxCount1h = 2
	c.FSubjectID = 42
	var sink uint64
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		sink ^= PureGoArbEvalPolicy(&c)
	}
	_ = sink
}
`
	if err := os.WriteFile(filepath.Join(gpDir, "arb_bench_test.go"), []byte(benchSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "go", "test", "-run", "^$", "-bench", "^BenchmarkGoPkg", "-benchtime=250ms", "-benchmem", ".")
	cmd.Dir = gpDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOMAXPROCS=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gopkg benchmark failed: %v\n%s", err, string(out))
	}
	t.Logf("Native ftlc -O3 (eval+hash+expert combined): %.2f ns/eval (%d total evals)", natNsPerEval, natLoops*len(rawVecs))
	t.Logf("WASM32 Node v26.12.1 (eval+hash+expert, cold loop, %dB raw / %dB gz): %.1f ns/eval", bundle.WasmRawBytes, bundle.WasmGzBytes, wasmNsPerEval)
	t.Logf("GoPkg CGO_ENABLED=0 benchmarks:\n%s", strings.TrimSpace(string(out)))
}
