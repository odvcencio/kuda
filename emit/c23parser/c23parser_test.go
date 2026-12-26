package c23parser

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmitKudaTablesDeterministic(t *testing.T) {
	code1, stats1, err := EmitKuda()
	if err != nil {
		t.Fatalf("EmitKuda() error: %v", err)
	}
	code2, stats2, err := EmitKuda()
	if err != nil {
		t.Fatalf("second EmitKuda() error: %v", err)
	}
	if code1 != code2 {
		t.Fatalf("EmitKuda() output is not deterministic")
	}
	if stats1 != stats2 {
		t.Fatalf("TableStats mismatch: %+v vs %+v", stats1, stats2)
	}
	if stats1.StateCount == 0 || stats1.SymbolCount == 0 || stats1.LexStateCount == 0 {
		t.Fatalf("unexpected zero table stats: %+v", stats1)
	}
	if stats1.ExternalTokenCount != 0 {
		t.Fatalf("expected 0 external tokens, got %d", stats1.ExternalTokenCount)
	}
	for _, required := range []string{
		"gts_symbol_names",
		"gts_symbol_metadata",
		"gts_field_names",
		"gts_field_map_slices",
		"gts_field_map_entries",
		"gts_lex_modes",
		"gts_lex_states",
		"gts_lex_ascii",
		"gts_kw_lex_states",
		"gts_parse_actions",
		"gts_parse_table",
		"gts_small_parse_table",
		"gts_small_parse_table_map",
		"gts_c23_parse",
	} {
		if !strings.Contains(code1, required) {
			t.Fatalf("generated C23 parser missing required symbol %q", required)
		}
	}
}

func TestFTLCBuildZeroAllocAnd100FileParity(t *testing.T) {
	ftlcPath, err := FindFTLC("")
	if errors.Is(err, ErrFTLCNotFound) {
		t.Skip("ftlc not available; skipping native C23 compile & parity test")
	}
	if err != nil {
		t.Fatalf("FindFTLC error: %v", err)
	}

	tmpDir := t.TempDir()
	res, err := EmitAndVerify(Options{
		OutDir:     tmpDir,
		FTLCPath:   ftlcPath,
		KeepCorpus: true,
	})
	if err != nil {
		t.Fatalf("EmitAndVerify failed: %v", err)
	}

	if res.BinaryBytes <= 0 || res.BinaryBytes > 512*1024 {
		t.Fatalf("unexpected static binary size %d bytes (expected <= 512 KiB)", res.BinaryBytes)
	}
	if res.Facts.EngineFunctions < 12 {
		t.Fatalf("expected >= 12 engine functions in ftlc --facts, got %d", res.Facts.EngineFunctions)
	}
	if len(res.Facts.AllocatingEngineFunctions) != 0 {
		t.Fatalf("expected 0 heap-allocating engine functions, got %v", res.Facts.AllocatingEngineFunctions)
	}
	if len(res.Facts.SyscallEngineFunctions) != 0 {
		t.Fatalf("expected 0 syscall engine functions, got %v", res.Facts.SyscallEngineFunctions)
	}
	if res.Parity == nil {
		t.Fatalf("expected non-nil ParityResult")
	}
	if res.Parity.TotalFiles != 100 || res.Parity.MatchedFiles != 100 {
		t.Fatalf("expected 100/100 matched files, got %d/%d", res.Parity.MatchedFiles, res.Parity.TotalFiles)
	}
	if res.Parity.GoSExprSHA256 == "" || res.Parity.GoSExprSHA256 != res.Parity.C23SExprSHA256 {
		t.Fatalf("S-expression SHA-256 mismatch: go=%s vs c23=%s", res.Parity.GoSExprSHA256, res.Parity.C23SExprSHA256)
	}
	if res.Parity.TaprootNamedDecls == 0 || res.Parity.TaprootNamedDecls != res.Parity.C23FieldNamedDecls {
		t.Fatalf("FieldMap named_decls mismatch: taproot=%d vs c23=%d", res.Parity.TaprootNamedDecls, res.Parity.C23FieldNamedDecls)
	}

	bench, err := RunBench(res.BinaryPath, filepath.Join(tmpDir, "corpus"), 20, false)
	if err != nil {
		t.Fatalf("RunBench failed: %v", err)
	}
	if bench.MBPerSec <= 0 || bench.FilesPerSec <= 0 || bench.TotalCSTNodes == 0 {
		t.Fatalf("unexpected benchmark metrics: %+v", bench)
	}
	t.Logf("kuda_c23_parse: static_bin=%.2f KiB, compile=%.2f ms, engine_code=%d B (0/%d allocs), parity=%d/%d (sha256=%s), throughput=%.2f MB/s (%.0f files/s)",
		float64(res.BinaryBytes)/1024.0, res.CompileMs, res.Facts.EngineCodeBytes, res.Facts.EngineFunctions,
		res.Parity.MatchedFiles, res.Parity.TotalFiles, res.Parity.C23SExprSHA256[:16],
		bench.MBPerSec, bench.FilesPerSec)
}
