package selfhost

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestSelfHostBootstrapFixedPoint(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc not available: %v", err)
	}
	verifyParity := os.Getenv("KUDA_SELFHOST_VERIFY_PARITY") == "1"
	report, err := RunBootstrap(context.Background(), BootstrapOptions{
		VerifyParserParity: verifyParity,
	})
	if err != nil {
		t.Fatalf("RunBootstrap failed: %v", err)
	}
	if !report.FixedPointC {
		t.Fatalf("expected C fixed point: stage2=%s stage3=%s", report.Stage2CSHA256, report.Stage3CSHA256)
	}
	if !report.FixedPointBin {
		t.Fatalf("expected binary fixed point: stage2=%s stage3=%s", report.Stage2BinSHA256, report.Stage3BinSHA256)
	}
	if !report.NovelProgramOK {
		t.Fatalf("expected novel program compilation/execution to pass")
	}
	if !report.ContractTrapOK {
		t.Fatalf("expected @requires contract trap verification to pass")
	}
	if !report.DogfoodOK || !report.DogfoodAllZeroAlloc {
		t.Fatalf("expected @fsm + kdgrep dogfood compilation/execution (zero-alloc) to pass: ok=%v zero_alloc=%v", report.DogfoodOK, report.DogfoodAllZeroAlloc)
	}
	if !report.NegativeDiagnosticsOK {
		t.Fatalf("expected negative diagnostic checks to pass")
	}
	b, _ := json.MarshalIndent(report, "", "  ")
	t.Logf("BootstrapReport:\n%s", string(b))
}

func TestDefaultCompilerSourceHasNoCSTErrors(t *testing.T) {
	src := DefaultCompilerSource()
	if len(src) == 0 {
		t.Fatal("embedded compiler.kd is empty")
	}
	errs, err := countCSTErrors(src)
	if err != nil {
		t.Fatalf("countCSTErrors failed: %v", err)
	}
	if errs != 0 {
		t.Fatalf("compiler.kd has %d CST ERROR/MISSING nodes", errs)
	}
	t.Logf("compiler.kd: %d LOC, %d bytes, 0 CST errors", countLines(src), len(src))
}
