package legacy

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/std/decimal"
)

// assertValidKudaSyntax parses emitted Kuda source with the frozen GLR=0
// `kuda/grammar` parse table (`kuda.bin`) and requires zero parse errors.
func assertValidKudaSyntax(t *testing.T, label, kudaSrc string) {
	t.Helper()
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language() failed: %v", err)
	}
	p := gts.NewParser(lang)
	tree, err := p.Parse(frontend.InsertSemicolons([]byte(kudaSrc)))
	if err != nil {
		t.Fatalf("%s: Kuda parse error: %v", label, err)
	}
	defer tree.Release()
	if tree.RootNode() == nil || tree.RootNode().HasError() {
		t.Fatalf("%s: emitted Kuda source failed GLR=0 grammar parse!\n--- KUDA SOURCE ---\n%s", label, kudaSrc)
	}
}

func TestPortCOBOLAndDifferentialOracle(t *testing.T) {
	cobSrc := []byte(`       IDENTIFICATION DIVISION.
       PROGRAM-ID. LEDGER01.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 TX-RECORD.
          05 TX-ACCT     PIC X(10).
          05 TX-AMT      PIC S9(7)V99 COMP-3 VALUE 100.50.
          05 TX-AMT-RAW  REDEFINES TX-AMT PIC X(5).
          05 TX-RATE     PIC S9(3)V9(4) COMP-3 VALUE 0.0525.
          05 TX-OUT      PIC S9(7)V99 COMP-3 VALUE 0.
          05 TX-ERR      PIC 9 VALUE 0.
       PROCEDURE DIVISION.
       MAIN-PARA.
           PERFORM CALC-INTEREST.
           STOP RUN.
       CALC-INTEREST.
           COMPUTE TX-OUT ROUNDED = TX-AMT * (1 + TX-RATE)
               ON SIZE ERROR
                   MOVE 1 TO TX-ERR
               NOT ON SIZE ERROR
                   MOVE 0 TO TX-ERR
           END-COMPUTE.
           IF TX-OUT > 5000
               SUBTRACT 10.25 FROM TX-OUT
           END-IF.
`)

	res, err := PortCOBOL("LEDGER01.cbl", cobSrc, PortOptions{
		RoundedMode:    decimal.RoundHalfUp,
		HasRoundedMode: true,
		WireEncoding:   decimal.EncodingEBCDIC,
	})
	if err != nil {
		t.Fatalf("PortCOBOL failed: %v", err)
	}
	if res.UnitName != "LEDGER01" {
		t.Fatalf("UnitName = %q, want LEDGER01", res.UnitName)
	}

	// 1. Emitted Kuda must parse cleanly under GLR=0 kuda.bin!
	assertValidKudaSyntax(t, "LEDGER01", res.KudaSource)
	if !strings.Contains(res.KudaSource, "@wire(size = 25)") {
		t.Fatalf("expected @wire(size = 25) for TX-RECORD (10+5+4+5+1=25B), got:\n%s", res.KudaSource)
	}
	if !strings.Contains(res.KudaSource, "view_tx_amt_raw") {
		t.Fatalf("expected REDEFINES overlay view_tx_amt_raw in Kuda source")
	}

	// 2. Verify .port-receipt.json schema, hazards, and source mappings.
	rawJSON, err := res.Receipt.MarshalJSONIndent()
	if err != nil {
		t.Fatalf("MarshalJSONIndent failed: %v", err)
	}
	rt, err := UnmarshalPortReceipt(rawJSON)
	if err != nil {
		t.Fatalf("UnmarshalPortReceipt failed: %v", err)
	}
	if len(rt.Records) != 1 || rt.Records[0].WireSize != 25 {
		t.Fatalf("unexpected wire record receipt: %+v", rt.Records)
	}
	if len(rt.Records[0].Overlays) != 1 || rt.Records[0].Overlays[0].Target != "TX-AMT" {
		t.Fatalf("expected TX-AMT-RAW REDEFINES TX-AMT overlay, got: %+v", rt.Records[0].Overlays)
	}
	hasCat := func(cat string) bool {
		for _, h := range rt.Hazards {
			if h.Category == cat {
				return true
			}
		}
		return false
	}
	for _, wantCat := range []string{"redefines_overlay", "comp3_packed", "rounding_mode", "on_size_error"} {
		if !hasCat(wantCat) {
			t.Errorf("missing expected COBOL hazard category %q in .port-receipt.json", wantCat)
		}
	}
	if len(rt.SourceMap) < 6 {
		t.Fatalf("expected rich source map, got %d entries", len(rt.SourceMap))
	}

	// 3. Run Differential Golden Oracle (1,200 cases) via ftlc -std=gnu23 -O3 --facts.
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	sum, err := VerifyPort(res, VerifyOptions{
		NumCases:     1200,
		WireEncoding: decimal.EncodingEBCDIC,
	})
	if err != nil {
		t.Fatalf("VerifyPort failed: %v", err)
	}
	if !sum.Passed || sum.FailedCases != 0 || sum.TotalCases < 1000 {
		t.Fatalf("COBOL oracle failed: %+v (first=%+v shrunk=%+v)", sum, sum.FirstFailure, sum.ShrunkCounterexample)
	}
	if !sum.FTLCZeroAlloc {
		t.Fatalf("expected ftlc --facts allocates:null on lowered COBOL functions")
	}
	t.Logf("COBOL LEDGER01 verified: %d/%d cases passed (golden=%d, property=%d), ftlc allocates:null=%v, hazards=%d",
		sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.GoldenCases, sum.PropertyCases, sum.FTLCZeroAlloc, len(rt.Hazards))
}

func TestPortCOBOLBankersRoundingDivZeroAndPerformLoop(t *testing.T) {
	cobSrc := []byte(`       IDENTIFICATION DIVISION.
       PROGRAM-ID. INTEREST02.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 WS-INPUT.
          05 WS-NUM      PIC S9(6)V999 COMP-3 VALUE 10.005.
          05 WS-DEN      PIC S9(4)V99  COMP-3 VALUE 2.00.
          05 WS-QUO      PIC S9(6)V99  COMP-3 VALUE 0.
          05 WS-SUM      PIC S9(7)V99  COMP-3 VALUE 0.
          05 WS-IDX      PIC 9(2)      VALUE 0.
          05 WS-DIVERR   PIC 9         VALUE 0.
       PROCEDURE DIVISION.
       MAIN-RTN.
           COMPUTE WS-QUO ROUNDED = WS-NUM / WS-DEN
               ON SIZE ERROR
                   MOVE 1 TO WS-DIVERR
               NOT ON SIZE ERROR
                   MOVE 0 TO WS-DIVERR
           END-COMPUTE.
           PERFORM VARYING WS-IDX FROM 1 BY 1 UNTIL WS-IDX > 4
               ADD WS-QUO TO WS-SUM
           END-PERFORM.
           STOP RUN.
`)

	res, err := PortCOBOL("INTEREST02.cbl", cobSrc, PortOptions{
		RoundedMode:    decimal.RoundHalfEven,
		HasRoundedMode: true,
	})
	if err != nil {
		t.Fatalf("PortCOBOL failed: %v", err)
	}
	assertValidKudaSyntax(t, "INTEREST02", res.KudaSource)

	// Explicitly check half-to-even tie: 0.015 / 1.00 = 0.015 -> 0.02; 0.025 / 1.00 = 0.025 -> 0.02!
	e1, err := EvalCOBOL(res.COBOL, map[string]decimal.Dec128{
		"WS-NUM": decimal.MustParse("0.015"),
		"WS-DEN": decimal.MustParse("1.00"),
	}, decimal.EncodingASCII)
	if err != nil || e1.Fields["WS-QUO"].String() != "0.02" || e1.Fields["WS-SUM"].String() != "0.08" {
		t.Fatalf("bankers tie 0.015 failed: quo=%s sum=%s err=%v", e1.Fields["WS-QUO"], e1.Fields["WS-SUM"], err)
	}
	e2, err := EvalCOBOL(res.COBOL, map[string]decimal.Dec128{
		"WS-NUM": decimal.MustParse("0.025"),
		"WS-DEN": decimal.MustParse("1.00"),
	}, decimal.EncodingASCII)
	if err != nil || e2.Fields["WS-QUO"].String() != "0.02" {
		t.Fatalf("bankers tie 0.025 failed: quo=%s (want 0.02)", e2.Fields["WS-QUO"])
	}
	// Explicitly check division-by-zero ON SIZE ERROR branch sets WS-DIVERR = 1!
	e0, err := EvalCOBOL(res.COBOL, map[string]decimal.Dec128{
		"WS-NUM": decimal.MustParse("100.000"),
		"WS-DEN": decimal.MustParse("0.00"),
	}, decimal.EncodingASCII)
	if err != nil || !e0.SizeError || e0.Fields["WS-DIVERR"].String() != "1" {
		t.Fatalf("div-by-zero ON SIZE ERROR failed: sizeErr=%v diverr=%s", e0.SizeError, e0.Fields["WS-DIVERR"])
	}

	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	sum, err := VerifyPort(res, VerifyOptions{NumCases: 1200})
	if err != nil {
		t.Fatalf("VerifyPort failed: %v", err)
	}
	if !sum.Passed || !sum.FTLCZeroAlloc {
		t.Fatalf("INTEREST02 verification failed: %+v (first=%+v)", sum, sum.FirstFailure)
	}
	t.Logf("COBOL INTEREST02 (RoundHalfEven + div0 + PERFORM VARYING) verified: %d/%d passed, allocates:null=%v",
		sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.FTLCZeroAlloc)
}

func TestPortFortranDGEMVAndDifferentialOracle(t *testing.T) {
	ftnSrc := []byte(`SUBROUTINE DGEMV_KUDA(M, N, ALPHA, A, X, Y)
  IMPLICIT NONE
  INTEGER, INTENT(IN) :: M, N
  REAL(8), INTENT(IN) :: ALPHA
  REAL(8), DIMENSION(M, N), INTENT(IN) :: A
  REAL(8), DIMENSION(N), INTENT(IN) :: X
  REAL(8), DIMENSION(M), INTENT(OUT) :: Y
  INTEGER :: I, J
  REAL(8) :: ACC
  DO I = 1, M
    Y(I) = 0.0D0
  END DO
  DO J = 1, N
    DO I = 1, M
      Y(I) = Y(I) + ALPHA * A(I, J) * X(J)
    END DO
  END DO
  ACC = DOT_PRODUCT(X, X)
  IF (M .GE. 1) THEN
    Y(1) = Y(1) + 0.0D0 * ACC
  END IF
END SUBROUTINE DGEMV_KUDA
`)

	res, err := PortFortran("dgemv_kuda.f90", ftnSrc, PortOptions{})
	if err != nil {
		t.Fatalf("PortFortran failed: %v", err)
	}
	if res.UnitName != "DGEMV_KUDA" {
		t.Fatalf("UnitName = %q, want DGEMV_KUDA", res.UnitName)
	}

	// 1. Emitted Kuda must parse with 0 errors under GLR=0 kuda.bin!
	assertValidKudaSyntax(t, "DGEMV_KUDA", res.KudaSource)
	if !strings.Contains(res.KudaSource, "@layout(col_major, base = 1)") {
		t.Fatalf("expected @layout(col_major, base = 1) in Kuda Fortran output:\n%s", res.KudaSource)
	}
	if !strings.Contains(res.C23Source, "restrict") {
		t.Fatalf("expected non-aliasing `restrict` qualifiers in C23 Fortran output")
	}

	// 2. Check .port-receipt.json array descriptors & hazards.
	if len(res.Receipt.Arrays) != 3 {
		t.Fatalf("expected 3 array receipts (A, X, Y), got %d", len(res.Receipt.Arrays))
	}
	if res.Receipt.Arrays[0].Layout != "col_major" || !res.Receipt.Arrays[0].NonAliasing {
		t.Fatalf("unexpected array receipt for A: %+v", res.Receipt.Arrays[0])
	}

	// 3. Run 1,200-case differential golden oracle through ftlc -std=gnu23 -O3 -march=native --facts!
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	sum, err := VerifyPort(res, VerifyOptions{NumCases: 1200})
	if err != nil {
		t.Fatalf("VerifyPort Fortran failed: %v", err)
	}
	if !sum.Passed || sum.FailedCases != 0 || sum.TotalCases < 1000 {
		t.Fatalf("Fortran DGEMV oracle failed: %+v (first=%+v)", sum, sum.FirstFailure)
	}
	if !sum.FTLCZeroAlloc {
		t.Fatalf("expected ftlc --facts allocates:null on lowered Fortran kernel")
	}
	t.Logf("Fortran DGEMV_KUDA verified: %d/%d cases passed, max_abs_err=%.3e, allocates:null=%v, vectorized_loops=%d",
		sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.MaxAbsErr, sum.FTLCZeroAlloc, sum.FTLCVectorizedLoops)
}

func TestPortFortranMATMULAndLegacyHazards(t *testing.T) {
	// Part A: MATMUL function verified across 1,200 rectangular matrix cases.
	matSrc := []byte(`FUNCTION MAT_TRACE_PROD(M, N, A, B) RESULT(S)
  IMPLICIT NONE
  INTEGER, INTENT(IN) :: M, N
  REAL(8), DIMENSION(M, N), INTENT(IN) :: A
  REAL(8), DIMENSION(N, M), INTENT(IN) :: B
  REAL(8), DIMENSION(M, M) :: C
  REAL(8) :: S
  INTEGER :: I
  C = MATMUL(A, B)
  S = 0.0D0
  DO I = 1, M
    S = S + C(I, I)
  END DO
END FUNCTION MAT_TRACE_PROD
`)
	res, err := PortFortran("mat_trace.f90", matSrc, PortOptions{})
	if err != nil {
		t.Fatalf("PortFortran MATMUL failed: %v", err)
	}
	assertValidKudaSyntax(t, "MAT_TRACE_PROD", res.KudaSource)
	if _, err := FindFTLC(""); err == nil {
		sum, err := VerifyPort(res, VerifyOptions{NumCases: 1200})
		if err != nil {
			t.Fatalf("VerifyPort MATMUL failed: %v", err)
		}
		if !sum.Passed || !sum.FTLCZeroAlloc {
			t.Fatalf("MAT_TRACE_PROD oracle failed: %+v", sum)
		}
		t.Logf("Fortran MAT_TRACE_PROD verified: %d/%d cases passed, max_abs_err=%.3e, allocates:null=%v, vectorized_loops=%d",
			sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.MaxAbsErr, sum.FTLCZeroAlloc, sum.FTLCVectorizedLoops)
	}

	// Part B: Hazard detection on legacy F77/F90 code with missing IMPLICIT NONE,
	// COMMON, EQUIVALENCE, SAVE, and custom 0-based DIMENSION(0:N-1).
	hazSrc := []byte(`SUBROUTINE LEGACY_HAZARDS(N, X, Y)
  INTEGER :: N, I
  DOUBLE PRECISION :: X(0:N-1), Y(N)
  REAL(8) :: TMP, ALIAS_TMP
  COMMON /WORKBLK/ TMP
  EQUIVALENCE (TMP, ALIAS_TMP)
  SAVE :: TMP
  DO I = 1, N
    IF (X(I-1) .GT. 0.0D0) THEN
      Y(I) = X(I-1) * 2.0D0
    ELSE
      Y(I) = -X(I-1)
    END IF
  END DO
END SUBROUTINE LEGACY_HAZARDS
`)
	hRes, err := PortFortran("legacy_hazards.f90", hazSrc, PortOptions{})
	if err != nil {
		t.Fatalf("PortFortran LEGACY_HAZARDS failed: %v", err)
	}
	assertValidKudaSyntax(t, "LEGACY_HAZARDS", hRes.KudaSource)

	cats := map[string]bool{}
	for _, h := range hRes.Receipt.Hazards {
		cats[h.Category] = true
	}
	for _, want := range []string{"implicit_typing", "common_block", "equivalence_alias", "save_state", "custom_array_base"} {
		if !cats[want] {
			t.Errorf("expected Fortran hazard category %q, got %v", want, cats)
		}
	}
	if hRes.Receipt.Summary.AutoVerifiable {
		t.Fatalf("expected AutoVerifiable=false when COMMON/EQUIVALENCE/SAVE hazards exist")
	}
	if hRes.Receipt.Summary.CriticalCount < 1 {
		t.Fatalf("expected at least 1 critical hazard (EQUIVALENCE), got %+v", hRes.Receipt.Summary)
	}
}

func TestDifferentialOracleDetectsDriftAndShrinksCounterexample(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	// 1. COBOL rounding drift injection: swap RoundHalfEven -> RoundTrunc in C23!
	cobSrc := []byte(`       IDENTIFICATION DIVISION.
       PROGRAM-ID. ROUNDTEST.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 WS-REC.
          05 WS-IN   PIC S9(5)V999 COMP-3 VALUE 0.
          05 WS-OUT  PIC S9(5)V99  COMP-3 VALUE 0.
       PROCEDURE DIVISION.
       MAIN-P.
           COMPUTE WS-OUT ROUNDED = WS-IN * 1
           END-COMPUTE.
           STOP RUN.
`)
	cRes, err := PortCOBOL("ROUNDTEST.cbl", cobSrc, PortOptions{
		RoundedMode:    decimal.RoundHalfEven,
		HasRoundedMode: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	buggyCobolC23 := strings.ReplaceAll(cRes.C23Source, "KUDA_ROUND_HALF_EVEN", "KUDA_ROUND_TRUNC")
	if buggyCobolC23 == cRes.C23Source {
		t.Fatalf("fault injection did not alter C23 source")
	}
	cSum, err := VerifyPort(cRes, VerifyOptions{
		NumCases:          200,
		C23SourceOverride: buggyCobolC23,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cSum.Passed || cSum.FailedCases == 0 || cSum.ShrunkCounterexample == nil {
		t.Fatalf("expected COBOL oracle to catch rounding drift & shrink counterexample, got: %+v", cSum)
	}
	t.Logf("COBOL shrinker caught injected rounding bug: orig=%v -> shrunk=%v (%d steps, %s)",
		cSum.FirstFailure.Inputs, cSum.ShrunkCounterexample.Inputs, cSum.ShrunkCounterexample.ShrinkSteps, cSum.ShrunkCounterexample.Reason)

	// 2. Fortran column-major/row-major bug injection: use row-major stride `n` instead of column-major `m`!
	ftnSrc := []byte(`SUBROUTINE MAT_VEC(M, N, A, X, Y)
  IMPLICIT NONE
  INTEGER, INTENT(IN) :: M, N
  REAL(8), DIMENSION(M, N), INTENT(IN) :: A
  REAL(8), DIMENSION(N), INTENT(IN) :: X
  REAL(8), DIMENSION(M), INTENT(OUT) :: Y
  INTEGER :: I, J
  DO I = 1, M
    Y(I) = 0.0D0
  END DO
  DO J = 1, N
    DO I = 1, M
      Y(I) = Y(I) + A(I, J) * X(J)
    END DO
  END DO
END SUBROUTINE MAT_VEC
`)
	fRes, err := PortFortran("mat_vec.f90", ftnSrc, PortOptions{})
	if err != nil {
		t.Fatal(err)
	}
	buggyFtnC23 := strings.Replace(
		fRes.C23Source,
		"KUDA_COL2(a, 1, m, 1, i, j)",
		"a[(size_t)(i - 1) * (size_t)n + (size_t)(j - 1)]",
		1,
	)
	if buggyFtnC23 == fRes.C23Source {
		t.Fatalf("fault injection did not alter Fortran C23 source")
	}
	fSum, err := VerifyPort(fRes, VerifyOptions{
		NumCases:          200,
		C23SourceOverride: buggyFtnC23,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fSum.Passed || fSum.FailedCases == 0 || fSum.ShrunkCounterexample == nil {
		t.Fatalf("expected Fortran oracle to catch row-major bug & shrink counterexample, got: %+v", fSum)
	}
	t.Logf("Fortran shrinker caught injected row-major bug: orig=%v -> shrunk=%v (%d steps, %s)",
		fSum.FirstFailure.Inputs, fSum.ShrunkCounterexample.Inputs, fSum.ShrunkCounterexample.ShrinkSteps, fSum.ShrunkCounterexample.Reason)
}

func TestNoFullGrammarsCatalogImport(t *testing.T) {
	// Safety invariant: std/decimal and legacy must ONLY import standalone
	// gotreesitter/grammars/cobol and gotreesitter/grammars/fortran, NEVER
	// the full 206-grammar catalog `github.com/odvcencio/gotreesitter/grammars`.
	fset := token.NewFileSet()
	for _, dir := range []string{".", "../std/decimal"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			astFile, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse imports %s: %v", f, err)
			}
			for _, imp := range astFile.Imports {
				path := strings.Trim(imp.Path.Value, `"`)
				if path == "github.com/odvcencio/gotreesitter/grammars" {
					t.Fatalf("FORBIDDEN import %q in %s (must use standalone cobol/fortran packages only)", path, f)
				}
			}
		}
	}
}
