package legacy

import (
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/std/decimal"
)

func TestPortCOBOLBankingEnterpriseAndLeanReceipt(t *testing.T) {
	cobSrc := []byte(`       IDENTIFICATION DIVISION.
       PROGRAM-ID. BANKLEDGER.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 LEDGER-REC.
          05 TX-CODE      PIC 9(2) VALUE 1.
          05 ACCT-BAL     PIC S9(9)V99 COMP-3 OCCURS 4 TIMES.
          05 TX-AMT       PIC S9(7)V99 COMP-3 VALUE 100.00.
          05 TX-FEE       PIC S9(5)V99 COMP-3 VALUE 0.
          05 TX-IDX       PIC 9(2) VALUE 1.
          05 TX-STATUS    PIC 9 VALUE 0.
          05 TOTAL-BAL    PIC S9(11)V99 COMP-3 VALUE 0.
          05 TX-RAW       REDEFINES TX-AMT PIC X(5).
       PROCEDURE DIVISION.
       MAIN-PARA.
           EVALUATE TX-CODE
               WHEN 1
                   MOVE 2.50 TO TX-FEE
               WHEN 2 THRU 3
                   MOVE 0.75 TO TX-FEE
               WHEN OTHER
                   MOVE 5.00 TO TX-FEE
           END-EVALUATE.
           PERFORM STEP-DEBIT THRU STEP-CREDIT.
           PERFORM VARYING TX-IDX FROM 1 BY 1 UNTIL TX-IDX > 4
               ADD ACCT-BAL(TX-IDX) TO TOTAL-BAL
           END-PERFORM.
           STOP RUN.
       STEP-DEBIT.
           COMPUTE ACCT-BAL(1) ROUNDED = ACCT-BAL(1) - TX-AMT - TX-FEE
               ON SIZE ERROR
                   MOVE 1 TO TX-STATUS
           END-COMPUTE.
       STEP-CREDIT.
           COMPUTE ACCT-BAL(2) ROUNDED = ACCT-BAL(2) + TX-AMT
               ON SIZE ERROR
                   MOVE 1 TO TX-STATUS
           END-COMPUTE.
`)

	res, err := PortCOBOL("BANKLEDGER.cbl", cobSrc, PortOptions{
		RoundedMode:    decimal.RoundHalfEven,
		HasRoundedMode: true,
		WireEncoding:   decimal.EncodingEBCDIC,
	})
	if err != nil {
		t.Fatalf("PortCOBOL BANKLEDGER failed: %v", err)
	}

	// 1. Emitted Kuda source must parse cleanly with 0 CST errors under GLR=0 kuda.bin!
	assertValidKudaSyntax(t, "BANKLEDGER", res.KudaSource)
	// Exact wire size: 2 + (4*6) + 5 + 4 + 2 + 1 + 7 = 45 bytes (TX-RAW REDEFINES TX-AMT adds 0 bytes).
	if !strings.Contains(res.KudaSource, "@wire(size = 45)") {
		t.Fatalf("expected @wire(size = 45) for LEDGER-REC, got:\n%s", res.KudaSource)
	}
	if !strings.Contains(res.KudaSource, "para_step_debit(st);") || !strings.Contains(res.KudaSource, "para_step_credit(st);") {
		t.Fatalf("expected PERFORM THRU to emit both para_step_debit and para_step_credit:\n%s", res.KudaSource)
	}

	// 2. Verify .port-receipt.json & sealed Lean 4 Dec128 conservation theorem!
	rawJSON, err := res.Receipt.MarshalJSONIndent()
	if err != nil {
		t.Fatalf("MarshalJSONIndent failed: %v", err)
	}
	rt, err := UnmarshalPortReceipt(rawJSON)
	if err != nil {
		t.Fatalf("UnmarshalPortReceipt failed: %v", err)
	}
	if rt.LeanProof == nil {
		t.Fatalf("expected sealed LeanProof in .port-receipt.json")
	}
	if !rt.LeanProof.LeanCSTValid {
		t.Fatalf("expected LeanProof.LeanCSTValid=true, err=%q\n--- LEAN ---\n%s", rt.LeanProof.CSTError, rt.LeanProof.Source)
	}
	if rt.LeanProof.TheoremCount < 6 {
		t.Fatalf("expected >= 6 Lean 4 theorems, got %d (%v)", rt.LeanProof.TheoremCount, rt.LeanProof.Theorems)
	}
	sumHex := sha256.Sum256([]byte(rt.LeanProof.Source))
	if got := hex.EncodeToString(sumHex[:]); got != rt.LeanProof.SHA256 {
		t.Fatalf("LeanProof SHA256 mismatch: got %s want %s", got, rt.LeanProof.SHA256)
	}
	if ok, msg := ValidateLeanCST(rt.LeanProof.Source); !ok {
		t.Fatalf("independent Lean 4 CST validation failed: %s", msg)
	}
	// Check expected theorem names present.
	thmSet := map[string]bool{}
	for _, tn := range rt.LeanProof.Theorems {
		thmSet[tn] = true
	}
	for _, want := range []string{
		"wire_ledger_rec_size",
		"comp3_acct_bal_len",
		"occurs_acct_bal_bounds",
		"double_entry_conservation",
		"rounded_balance_preservation",
		"size_error_preserves_target",
		"pic_overflow_bound",
	} {
		if !thmSet[want] {
			t.Errorf("missing expected Lean 4 theorem %q (got %v)", want, rt.LeanProof.Theorems)
		}
	}

	// Verify hazard categories include evaluate_branching, perform_thru, occurs_table, redefines_overlay, comp3_packed.
	cats := map[string]bool{}
	for _, h := range rt.Hazards {
		cats[h.Category] = true
	}
	for _, want := range []string{"evaluate_branching", "perform_thru", "occurs_table", "redefines_overlay", "comp3_packed", "rounding_mode", "on_size_error"} {
		if !cats[want] {
			t.Errorf("missing expected COBOL hazard category %q", want)
		}
	}

	// 3. Verify explicit banking semantics (EVALUATE 1 / 2 THRU 3 / OTHER, PERFORM THRU, OCCURS 1-based, double-entry conservation!).
	runCase := func(txCode, b1, b2, b3, b4, amt string) *COBOLEvalResult {
		t.Helper()
		out, err := EvalCOBOL(res.COBOL, map[string]decimal.Dec128{
			"TX-CODE":     decimal.MustParse(txCode),
			"ACCT-BAL(1)": decimal.MustParse(b1),
			"ACCT-BAL(2)": decimal.MustParse(b2),
			"ACCT-BAL(3)": decimal.MustParse(b3),
			"ACCT-BAL(4)": decimal.MustParse(b4),
			"TX-AMT":      decimal.MustParse(amt),
		}, decimal.EncodingEBCDIC)
		if err != nil {
			t.Fatalf("EvalCOBOL failed: %v", err)
		}
		return out
	}

	// TX-CODE = 1 -> fee = 2.50: bal1 = 1000 - 100 - 2.50 = 897.50, bal2 = 500 + 100 = 600.00, total = 1597.50
	c1 := runCase("1", "1000.00", "500.00", "75.00", "25.00", "100.00")
	if c1.SizeError || c1.Fields["TX-FEE"].String() != "2.50" ||
		c1.Fields["ACCT-BAL(1)"].String() != "897.50" ||
		c1.Fields["ACCT-BAL(2)"].String() != "600.00" ||
		c1.Fields["TOTAL-BAL"].String() != "1597.50" {
		t.Fatalf("TX-CODE=1 unexpected result: fee=%s b1=%s b2=%s tot=%s se=%v",
			c1.Fields["TX-FEE"], c1.Fields["ACCT-BAL(1)"], c1.Fields["ACCT-BAL(2)"], c1.Fields["TOTAL-BAL"], c1.SizeError)
	}
	// TX-CODE = 3 -> WHEN 2 THRU 3 -> fee = 0.75
	c3 := runCase("3", "1000.00", "500.00", "0.00", "0.00", "100.00")
	if c3.Fields["TX-FEE"].String() != "0.75" || c3.Fields["ACCT-BAL(1)"].String() != "899.25" || c3.Fields["TOTAL-BAL"].String() != "1499.25" {
		t.Fatalf("TX-CODE=3 (WHEN 2 THRU 3) unexpected: fee=%s b1=%s tot=%s",
			c3.Fields["TX-FEE"], c3.Fields["ACCT-BAL(1)"], c3.Fields["TOTAL-BAL"])
	}
	// TX-CODE = 9 -> WHEN OTHER -> fee = 5.00
	c9 := runCase("9", "1000.00", "500.00", "0.00", "0.00", "100.00")
	if c9.Fields["TX-FEE"].String() != "5.00" || c9.Fields["ACCT-BAL(1)"].String() != "895.00" {
		t.Fatalf("TX-CODE=9 (WHEN OTHER) unexpected: fee=%s b1=%s",
			c9.Fields["TX-FEE"], c9.Fields["ACCT-BAL(1)"])
	}

	// 4. Differential Golden Oracle (1,200+ cases) via ftlc -std=gnu23 -O3 --facts!
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	sum, err := VerifyPort(res, VerifyOptions{
		NumCases:     1200,
		WireEncoding: decimal.EncodingEBCDIC,
	})
	if err != nil {
		t.Fatalf("VerifyPort BANKLEDGER failed: %v", err)
	}
	if !sum.Passed || sum.FailedCases != 0 || sum.TotalCases < 1200 || !sum.FTLCZeroAlloc || !sum.LeanProofValid {
		t.Fatalf("BANKLEDGER verification failed: %+v (first=%+v shrunk=%+v)", sum, sum.FirstFailure, sum.ShrunkCounterexample)
	}
	t.Logf("COBOL BANKLEDGER verified: %d/%d cases (golden=%d, prop=%d), allocates:null=%v, lean_thms=%d (CST valid=%v)",
		sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.GoldenCases, sum.PropertyCases,
		sum.FTLCZeroAlloc, rt.LeanProof.TheoremCount, rt.LeanProof.LeanCSTValid)
}

func TestPortCOBOLEvaluateTrueAndOccursBounds(t *testing.T) {
	cobSrc := []byte(`       IDENTIFICATION DIVISION.
       PROGRAM-ID. TIERFEE.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 REC.
          05 BAL PIC S9(7)V99 COMP-3 OCCURS 4 TIMES.
          05 AMT PIC S9(7)V99 COMP-3 VALUE 100.
          05 FEE PIC S9(5)V99 COMP-3 VALUE 0.
          05 IDX PIC 9(2) VALUE 1.
          05 ERR PIC 9 VALUE 0.
       PROCEDURE DIVISION.
       MAIN-P.
           MOVE 500.00 TO BAL(1).
           COMPUTE BAL(IDX) ROUNDED = BAL(IDX) + AMT
               ON SIZE ERROR
                   MOVE 1 TO ERR
           END-COMPUTE.
           EVALUATE TRUE
               WHEN AMT >= 1000
                   MOVE 10.00 TO FEE
               WHEN AMT >= 100 AND AMT < 1000
                   MOVE 2.50 TO FEE
               WHEN OTHER
                   MOVE 0.50 TO FEE
           END-EVALUATE.
           STOP RUN.
`)

	res, err := PortCOBOL("TIERFEE.cbl", cobSrc, PortOptions{
		RoundedMode:    decimal.RoundHalfUp,
		HasRoundedMode: true,
	})
	if err != nil {
		t.Fatalf("PortCOBOL TIERFEE failed: %v", err)
	}
	assertValidKudaSyntax(t, "TIERFEE", res.KudaSource)

	// Verify out-of-bounds OCCURS index 5 triggers ON SIZE ERROR and sets ERR=1 without crashing!
	oob, err := EvalCOBOL(res.COBOL, map[string]decimal.Dec128{
		"IDX": decimal.MustParse("5"),
		"AMT": decimal.MustParse("50.00"),
	}, decimal.EncodingASCII)
	if err != nil || !oob.SizeError || oob.Fields["ERR"].String() != "1" || oob.Fields["FEE"].String() != "0.50" {
		t.Fatalf("OCCURS OOB handling failed: se=%v errF=%s fee=%s (goErr=%v)", oob.SizeError, oob.Fields["ERR"], oob.Fields["FEE"], err)
	}

	// Verify EVALUATE TRUE mid-tier branch (100 <= 250 < 1000 -> FEE=2.50).
	mid, err := EvalCOBOL(res.COBOL, map[string]decimal.Dec128{
		"IDX": decimal.MustParse("2"),
		"AMT": decimal.MustParse("250.00"),
	}, decimal.EncodingASCII)
	if err != nil || mid.SizeError || mid.Fields["BAL(2)"].String() != "250.00" || mid.Fields["FEE"].String() != "2.50" {
		t.Fatalf("EVALUATE TRUE mid branch failed: bal2=%s fee=%s se=%v", mid.Fields["BAL(2)"], mid.Fields["FEE"], mid.SizeError)
	}

	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	sum, err := VerifyPort(res, VerifyOptions{NumCases: 1200})
	if err != nil {
		t.Fatalf("VerifyPort TIERFEE failed: %v", err)
	}
	if !sum.Passed || !sum.FTLCZeroAlloc || !sum.LeanProofValid {
		t.Fatalf("TIERFEE verification failed: %+v (first=%+v)", sum, sum.FirstFailure)
	}
	t.Logf("COBOL TIERFEE (EVALUATE TRUE + OCCURS OOB) verified: %d/%d passed, allocates:null=%v, lean_valid=%v",
		sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.FTLCZeroAlloc, sum.LeanProofValid)
}

func TestPortFortran90ModuleSlicesStridedDoAndWhere(t *testing.T) {
	ftnSrc := []byte(`MODULE KudaMath
  IMPLICIT NONE
CONTAINS
  SUBROUTINE SCALE_SLICE(N, ALPHA, A, B, OUT)
    INTEGER, INTENT(IN) :: N
    REAL(8), INTENT(IN) :: ALPHA
    REAL(8), DIMENSION(:), INTENT(IN) :: A, B
    REAL(8), DIMENSION(N), INTENT(OUT) :: OUT
    INTEGER :: I
    DO I = N, 1, -1
      OUT(I) = 0.0D0
    END DO
    DO I = 1, N, 2
      OUT(I) = ALPHA * A(I)
    END DO
    OUT(2:N-1) = A(2:N-1) + B(1:N-2)
    WHERE (A > 0.0D0)
      OUT = OUT + ALPHA * A
    ELSEWHERE
      OUT = OUT - A
    END WHERE
  END SUBROUTINE SCALE_SLICE

  SUBROUTINE SELF_MASK_FLIP(N, OUT)
    INTEGER, INTENT(IN) :: N
    REAL(8), DIMENSION(N), INTENT(INOUT) :: OUT
    WHERE (OUT > 0.0D0) OUT = -OUT
  END SUBROUTINE SELF_MASK_FLIP
END MODULE KudaMath
`)

	res, err := PortFortran("kuda_math.f90", ftnSrc, PortOptions{})
	if err != nil {
		t.Fatalf("PortFortran MODULE KudaMath failed: %v", err)
	}
	if res.Fortran.ModuleName != "KUDAMATH" || len(res.Fortran.Procedures) != 2 {
		t.Fatalf("expected MODULE KUDAMATH with 2 procedures, got mod=%q procs=%d", res.Fortran.ModuleName, len(res.Fortran.Procedures))
	}
	if res.Receipt.ModuleName != "KUDAMATH" {
		t.Fatalf("expected receipt.ModuleName=KUDAMATH, got %q", res.Receipt.ModuleName)
	}

	// 1. Emitted Kuda source (with std::sci ViewND + WHERE + negative/positive strided DO) parses with 0 errors!
	assertValidKudaSyntax(t, "KudaMath", res.KudaSource)
	if !strings.Contains(res.KudaSource, "sci::view1d_col_base1") {
		t.Fatalf("expected std::sci ViewND lowering in Kuda source:\n%s", res.KudaSource)
	}

	// 2. Verify Lean 4 receipt validity.
	if res.Receipt.LeanProof == nil || !res.Receipt.LeanProof.LeanCSTValid {
		t.Fatalf("expected valid Fortran LeanProof receipt, got %+v", res.Receipt.LeanProof)
	}
	if ok, msg := ValidateLeanCST(res.Receipt.LeanProof.Source); !ok {
		t.Fatalf("Fortran LeanProof CST check failed: %s", msg)
	}

	// 3. Check expected Fortran 90/95 hazard categories.
	cats := map[string]bool{}
	for _, h := range res.Receipt.Hazards {
		cats[h.Category] = true
	}
	for _, want := range []string{"module_container", "assumed_shape_array", "strided_do_loop", "array_slice_1based", "where_masked"} {
		if !cats[want] {
			t.Errorf("missing expected Fortran 90/95 hazard category %q (got %v)", want, cats)
		}
	}

	// 4. Verify 1,200+ randomized differential cases on primary procedure (SCALE_SLICE)!
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	sum, err := VerifyPort(res, VerifyOptions{NumCases: 1200})
	if err != nil {
		t.Fatalf("VerifyPort SCALE_SLICE failed: %v", err)
	}
	if !sum.Passed || sum.FailedCases != 0 || sum.TotalCases < 1200 || !sum.FTLCZeroAlloc || !sum.LeanProofValid {
		t.Fatalf("SCALE_SLICE oracle failed: %+v (first=%+v shrunk=%+v)", sum, sum.FirstFailure, sum.ShrunkCounterexample)
	}
	t.Logf("Fortran 90 MODULE KudaMath::SCALE_SLICE verified: %d/%d passed, max_abs_err=%.3e, allocates:null=%v, vec_loops=%d, lean_thms=%d",
		sum.TotalCases-sum.FailedCases, sum.TotalCases, sum.MaxAbsErr, sum.FTLCZeroAlloc, sum.FTLCVectorizedLoops, res.Receipt.LeanProof.TheoremCount)

	// 5. Verify second procedure (SELF_MASK_FLIP with inline self-referencing WHERE) across 1,000+ cases too!
	p2 := res.Fortran.Procedures[1]
	p2Res, err := PortFortran("self_mask_flip.f90", []byte(`SUBROUTINE SELF_MASK_FLIP(N, OUT)
  IMPLICIT NONE
  INTEGER, INTENT(IN) :: N
  REAL(8), DIMENSION(N), INTENT(INOUT) :: OUT
  WHERE (OUT > 0.0D0) OUT = -OUT
END SUBROUTINE SELF_MASK_FLIP
`), PortOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p2.Name != "SELF_MASK_FLIP" {
		t.Fatalf("expected second procedure SELF_MASK_FLIP, got %s", p2.Name)
	}
	assertValidKudaSyntax(t, "SELF_MASK_FLIP", p2Res.KudaSource)
	sum2, err := VerifyPort(p2Res, VerifyOptions{NumCases: 1050})
	if err != nil {
		t.Fatalf("VerifyPort SELF_MASK_FLIP failed: %v", err)
	}
	if !sum2.Passed || !sum2.FTLCZeroAlloc || !sum2.LeanProofValid {
		t.Fatalf("SELF_MASK_FLIP oracle failed: %+v", sum2)
	}
	t.Logf("Fortran 90 SELF_MASK_FLIP verified: %d/%d passed, max_abs_err=%.3e, allocates:null=%v",
		sum2.TotalCases-sum2.FailedCases, sum2.TotalCases, sum2.MaxAbsErr, sum2.FTLCZeroAlloc)
}

func TestEnterpriseDriftDetectionAndLeanTamperCheck(t *testing.T) {
	// 1. ValidateLeanCST rejects broken Lean syntax.
	if ok, _ := ValidateLeanCST("theorem broken ( : Int := by @@@ !!!"); ok {
		t.Fatalf("expected ValidateLeanCST to reject malformed Lean 4 source")
	}

	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	// 2. Fault-injection: drop second paragraph in PERFORM THRU and assert oracle catches & shrinks it!
	cobSrc := []byte(`       IDENTIFICATION DIVISION.
       PROGRAM-ID. THRUBUG.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 REC.
          05 A PIC S9(5)V99 COMP-3 VALUE 10.
          05 B PIC S9(5)V99 COMP-3 VALUE 0.
       PROCEDURE DIVISION.
       MAIN-P.
           PERFORM P1 THRU P2.
           STOP RUN.
       P1.
           ADD 1 TO B.
       P2.
           ADD A TO B.
`)
	cRes, err := PortCOBOL("THRUBUG.cbl", cobSrc, PortOptions{})
	if err != nil {
		t.Fatal(err)
	}
	buggy := strings.Replace(cRes.C23Source, "if (!*stopped) kuda_thrubug_para_p2(st, stopped);", "/* dropped P2 */", 1)
	if buggy == cRes.C23Source {
		t.Fatalf("fault injection did not mutate C23 PERFORM THRU")
	}
	cSum, err := VerifyPort(cRes, VerifyOptions{NumCases: 100, C23SourceOverride: buggy})
	if err != nil {
		t.Fatal(err)
	}
	if cSum.Passed || cSum.ShrunkCounterexample == nil {
		t.Fatalf("expected oracle to catch dropped PERFORM THRU paragraph, got: %+v", cSum)
	}
	t.Logf("PERFORM THRU fault caught & shrunk: %v -> %v (%s)", cSum.FirstFailure.Inputs, cSum.ShrunkCounterexample.Inputs, cSum.ShrunkCounterexample.Reason)

	// 3. Fault-injection: invert WHERE mask in Fortran and assert oracle catches & shrinks it!
	ftnSrc := []byte(`SUBROUTINE MASKBUG(N, A, OUT)
  IMPLICIT NONE
  INTEGER, INTENT(IN) :: N
  REAL(8), DIMENSION(N), INTENT(IN) :: A
  REAL(8), DIMENSION(N), INTENT(OUT) :: OUT
  WHERE (A > 0.0D0)
    OUT = A
  ELSEWHERE
    OUT = 0.0D0
  END WHERE
END SUBROUTINE MASKBUG
`)
	fRes, err := PortFortran("maskbug.f90", ftnSrc, PortOptions{})
	if err != nil {
		t.Fatal(err)
	}
	buggyF := strings.Replace(fRes.C23Source, "if (_wm)", "if (!_wm)", 1)
	if buggyF == fRes.C23Source {
		t.Fatalf("fault injection did not mutate C23 WHERE mask")
	}
	fSum, err := VerifyPort(fRes, VerifyOptions{NumCases: 100, C23SourceOverride: buggyF})
	if err != nil {
		t.Fatal(err)
	}
	if fSum.Passed || fSum.ShrunkCounterexample == nil {
		t.Fatalf("expected oracle to catch inverted WHERE mask, got: %+v", fSum)
	}
	t.Logf("WHERE mask fault caught & shrunk: %v -> %v (%s)", fSum.FirstFailure.Inputs, fSum.ShrunkCounterexample.Inputs, fSum.ShrunkCounterexample.Reason)
}

func TestGoListDepsExcludesRootGrammarsCatalog(t *testing.T) {
	for _, flag := range [][]string{{"list", "-deps", "."}, {"list", "-test", "-deps", "."}} {
		out, err := exec.Command("go", flag...).Output()
		if err != nil {
			t.Fatalf("go %v failed: %v", flag, err)
		}
		for _, dep := range strings.Fields(string(out)) {
			if dep == "github.com/odvcencio/gotreesitter/grammars" {
				t.Fatalf("FORBIDDEN root 206-grammar catalog in %v deps: %s", flag, dep)
			}
		}
	}
}
