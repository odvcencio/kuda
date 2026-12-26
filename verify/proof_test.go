package verify_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

type proofMutexState struct {
	p0   uint8 // 0=idle, 1=waiting, 2=critical
	p1   uint8
	turn uint8
}

type proofMutexModel struct {
	unfairSpin bool
}

func (m proofMutexModel) Init() []proofMutexState {
	return []proofMutexState{{p0: 0, p1: 0, turn: 0}}
}

func (m proofMutexModel) Actions(_ proofMutexState) []int {
	return []int{0, 1}
}

func (m proofMutexModel) Step(s proofMutexState, act int) (proofMutexState, bool) {
	ns := s
	if act == 0 {
		switch s.p0 {
		case 0:
			ns.p0 = 1
			if !m.unfairSpin {
				ns.turn = 1
			}
			return ns, true
		case 1:
			if m.unfairSpin {
				if s.p1 != 2 {
					ns.p0 = 2
					return ns, true
				}
				return s, false
			}
			if s.p1 == 0 || s.turn == 0 {
				ns.p0 = 2
				return ns, true
			}
			return s, false
		case 2:
			ns.p0 = 0
			return ns, true
		}
	} else {
		switch s.p1 {
		case 0:
			ns.p1 = 1
			if !m.unfairSpin {
				ns.turn = 0
			}
			return ns, true
		case 1:
			if m.unfairSpin {
				if s.p0 != 2 {
					ns.p1 = 2
					return ns, true
				}
				return s, false
			}
			if s.p0 == 0 || s.turn == 1 {
				ns.p1 = 2
				return ns, true
			}
			return s, false
		case 2:
			ns.p1 = 0
			return ns, true
		}
	}
	return s, false
}

func (m proofMutexModel) Key(s proofMutexState) string {
	return string([]byte{'0' + s.p0, '_', '0' + s.p1, '_', '0' + s.turn})
}

func (m proofMutexModel) Check(s proofMutexState) error {
	if s.p0 == 2 && s.p1 == 2 {
		return verify.FailTagged("mutual_exclusion", "both p0 and p1 in critical section")
	}
	return nil
}

func buildProofFixtureModule(includeUnproven bool) *ir.Module {
	mod := ir.NewModule("kuda_ledger")
	mod.SourceFile = "kuda_ledger.kd"

	// 1. Exact @wire(size = 32, align = 8) struct.
	walHdr := &ir.StructDef{
		Name:      "WalHeader",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  32,
		WireAlign: 8,
		Fields: []ir.FieldLayout{
			{Name: "magic", Pub: true, Type: ir.TyU32LE},
			{Name: "payload_crc32c", Pub: true, Type: ir.TyU32LE},
			{Name: "seq", Pub: true, Type: ir.TyU64LE},
			{Name: "lease_until_ns", Pub: true, Type: ir.TyU64LE},
			{Name: "key_id", Pub: true, Type: ir.TyU32LE},
			{Name: "value_u32", Pub: true, Type: ir.TyU32LE},
		},
	}
	if err := walHdr.ComputeLayout(8, nil, nil); err != nil {
		panic(err)
	}
	mod.Structs = append(mod.Structs, walHdr)

	if includeUnproven {
		// Intentionally broken @wire struct whose declared WireSize disagrees with packed fields.
		badWire := &ir.StructDef{
			Name:      "BrokenWirePacket",
			Repr:      ir.ReprWire,
			WireSize:  20,
			WireAlign: 4,
			Size:      16,
			Align:     4,
			Fields: []ir.FieldLayout{
				{Name: "tag", Type: ir.TyU64LE, Offset: 0, Size: 8, Align: 1},
				{Name: "len", Type: ir.TyU64LE, Offset: 8, Size: 8, Align: 1},
			},
		}
		mod.Structs = append(mod.Structs, badWire)
	}

	mod.Enums = append(mod.Enums, &ir.EnumDef{
		Name: "TxStatus",
		Pub:  true,
		Repr: ir.TypeU8,
		Size: 1,
		Align: 1,
		Variants: []ir.EnumVariant{
			{Name: "Pending", Discriminant: 0},
			{Name: "Committed", Discriminant: 1},
			{Name: "Aborted", Discriminant: 2},
		},
	})

	// 2. Pure function #1: `settle_fee` (`uses {}`, `@pic(digits=9)`), proving:
	//    - `requires(fee <= gross)` and `requires(0 <= fee)`
	//    - `Dec128` `@pic(digits=9)` overflow freedom on `gross - fee` and `(gross - fee) + fee`
	//    - non-zero division `gross / (divisor_u16 + 1)`
	//    - `ensures(net + fee == gross)` and `ensures(0 <= net)`
	fnSettle := &ir.Func{
		Name:  "settle_fee",
		Pub:   true,
		Attrs: []string{"@pic(digits=9)"},
		Params: []ir.Local{
			{ID: 0, Name: "gross", RawName: "gross", Type: ir.TyU16, IsParam: true},
			{ID: 1, Name: "fee", RawName: "fee", Type: ir.TyU16, IsParam: true},
			{ID: 2, Name: "div_hint", RawName: "div_hint", Type: ir.TyU16, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 3, Name: "net", RawName: "net", Type: ir.TyMoney, Mutable: false},
			{ID: 4, Name: "recon", RawName: "recon", Type: ir.TyMoney, Mutable: false},
			{ID: 5, Name: "avg_chunk", RawName: "avg_chunk", Type: ir.TyI64, Mutable: false},
		},
		Ret: ir.TyMoney,
		Body: []ir.Stmt{
			&ir.Eval{Expr: &ir.Call{
				FuncName: "verify::requires",
				Args: []ir.Expr{
					&ir.Binary{
						Op:    "<=",
						Left:  &ir.LocalGet{LocalID: 1, Ty: ir.TyU16},
						Right: &ir.LocalGet{LocalID: 0, Ty: ir.TyU16},
						Ty:    ir.TyBool,
					},
				},
				Ty: ir.TyVoid,
			}},
			&ir.LocalSet{
				LocalID: 3,
				Val: &ir.Call{
					FuncName: "dec128::checked_sub",
					Args: []ir.Expr{
						&ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyU16}, DstTy: ir.TyMoney},
						&ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyU16}, DstTy: ir.TyMoney},
					},
					Ty: ir.TyMoney,
				},
			},
			&ir.LocalSet{
				LocalID: 4,
				Val: &ir.Call{
					FuncName: "dec128::checked_add",
					Args: []ir.Expr{
						&ir.LocalGet{LocalID: 3, Ty: ir.TyMoney},
						&ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyU16}, DstTy: ir.TyMoney},
					},
					Ty: ir.TyMoney,
				},
			},
			&ir.LocalSet{
				LocalID: 5,
				Val: &ir.Binary{
					Op:   "/",
					Left: &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyU16}, DstTy: ir.TyI64},
					Right: &ir.Binary{
						Op:    "+",
						Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 2, Ty: ir.TyU16}, DstTy: ir.TyI64},
						Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1},
						Ty:    ir.TyI64,
					},
					Ty: ir.TyI64,
				},
			},
			&ir.Eval{Expr: &ir.Call{
				FuncName: "verify::ensures",
				Args: []ir.Expr{
					&ir.Binary{
						Op:    "==",
						Left:  &ir.LocalGet{LocalID: 4, Ty: ir.TyMoney},
						Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyU16}, DstTy: ir.TyMoney},
						Ty:    ir.TyBool,
					},
				},
				Ty: ir.TyVoid,
			}},
			&ir.Eval{Expr: &ir.Call{
				FuncName: "verify::ensures",
				Args: []ir.Expr{
					&ir.Binary{
						Op:    ">=",
						Left:  &ir.LocalGet{LocalID: 3, Ty: ir.TyMoney},
						Right: &ir.ConstInt{Ty: ir.TyMoney, Val: 0},
						Ty:    ir.TyBool,
					},
				},
				Ty: ir.TyVoid,
			}},
			&ir.Return{Val: &ir.LocalGet{LocalID: 3, Ty: ir.TyMoney}},
		},
	}
	mod.Funcs = append(mod.Funcs, fnSettle)

	// 3. Pure function #2: `scan_bytes_and_countdown` (`uses {}`), proving:
	//    - `ForRange` `0..buf.len` slice bounds `buf[i]` + structural loop termination
	//    - `While (rem > 0)` ranking-function `decreases(rem)` termination
	fnLoop := &ir.Func{
		Name: "scan_bytes_and_countdown",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "buf", RawName: "buf", Type: ir.TySliceU8, IsParam: true},
			{ID: 1, Name: "steps", RawName: "steps", Type: ir.TyU16, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "i", RawName: "i", Type: ir.TyUsize, Mutable: true},
			{ID: 3, Name: "acc", RawName: "acc", Type: ir.TyU64, Mutable: true},
			{ID: 4, Name: "rem", RawName: "rem", Type: ir.TyI64, Mutable: true},
		},
		Ret: ir.TyU64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
			&ir.ForRange{
				ItemID:    2,
				Start:     &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:       &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}},
				Inclusive: false,
				Body: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 3,
						Val: &ir.Binary{
							Op:   "+",
							Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU64},
							Right: &ir.Cast{
								Src: &ir.IndexGet{
									Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8},
									Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize},
									Ty:    ir.TyU8,
								},
								DstTy: ir.TyU64,
							},
							Ty: ir.TyU64,
						},
					},
				},
			},
			&ir.LocalSet{
				LocalID: 4,
				Val:     &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyU16}, DstTy: ir.TyI64},
			},
			&ir.While{
				Cond: &ir.Binary{
					Op:    ">",
					Left:  &ir.LocalGet{LocalID: 4, Ty: ir.TyI64},
					Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
					Ty:    ir.TyBool,
				},
				Body: []ir.Stmt{
					&ir.Eval{Expr: &ir.Call{
						FuncName: "verify::decreases",
						Args:     []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyI64}},
						Ty:       ir.TyVoid,
					}},
					&ir.LocalSet{
						LocalID: 4,
						Val: &ir.Binary{
							Op:    "-",
							Left:  &ir.LocalGet{LocalID: 4, Ty: ir.TyI64},
							Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1},
							Ty:    ir.TyI64,
						},
					},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 3, Ty: ir.TyU64}},
		},
	}
	mod.Funcs = append(mod.Funcs, fnLoop)

	// 4. Pure function #3: pure scalar `abs_diff` (`if a >= b { a - b } else { b - a }`)
	//    verifying branch-sensitive difference logic (`ensures(res >= 0)`) and Lean `def` emission.
	fnAbsDiff := &ir.Func{
		Name: "abs_diff",
		Pub:  true,
		Params: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ir.TyI32, IsParam: true},
			{ID: 1, Name: "b", RawName: "b", Type: ir.TyI32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "res", RawName: "res", Type: ir.TyI64, Mutable: true},
		},
		Ret: ir.TyI64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{
					Op:    ">=",
					Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, DstTy: ir.TyI64},
					Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}, DstTy: ir.TyI64},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 2,
						Val: &ir.Binary{
							Op:    "-",
							Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, DstTy: ir.TyI64},
							Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}, DstTy: ir.TyI64},
							Ty:    ir.TyI64,
						},
					},
					&ir.Eval{Expr: &ir.Call{
						FuncName: "verify::ensures",
						Args: []ir.Expr{
							&ir.Binary{
								Op:    ">=",
								Left:  &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
								Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
								Ty:    ir.TyBool,
							},
						},
						Ty: ir.TyVoid,
					}},
					&ir.Return{Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}},
				},
				Else: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 2,
						Val: &ir.Binary{
							Op:    "-",
							Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}, DstTy: ir.TyI64},
							Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, DstTy: ir.TyI64},
							Ty:    ir.TyI64,
						},
					},
					&ir.Eval{Expr: &ir.Call{
						FuncName: "verify::ensures",
						Args: []ir.Expr{
							&ir.Binary{
								Op:    ">=",
								Left:  &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
								Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
								Ty:    ir.TyBool,
							},
						},
						Ty: ir.TyVoid,
					}},
					&ir.Return{Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}},
				},
			},
		},
	}
	mod.Funcs = append(mod.Funcs, fnAbsDiff)

	if includeUnproven {
		// Intentionally unguarded function triggering unproven slice bounds, div-by-zero,
		// Dec128 PIC overflow, and non-terminating while loop.
		fnBad := &ir.Func{
			Name:  "unguarded_hazards",
			Attrs: []string{"@pic(digits=6)"},
			Params: []ir.Local{
				{ID: 0, Name: "buf", RawName: "buf", Type: ir.TySliceU8, IsParam: true},
				{ID: 1, Name: "idx", RawName: "idx", Type: ir.TyUsize, IsParam: true},
				{ID: 2, Name: "denom", RawName: "denom", Type: ir.TyI64, IsParam: true},
				{ID: 3, Name: "big_a", RawName: "big_a", Type: ir.TyI64, IsParam: true},
			},
			Locals: []ir.Local{
				{ID: 4, Name: "x", RawName: "x", Type: ir.TyU8},
				{ID: 5, Name: "q", RawName: "q", Type: ir.TyI64},
				{ID: 6, Name: "m", RawName: "m", Type: ir.TyMoney},
			},
			Ret: ir.TyI64,
			Body: []ir.Stmt{
				&ir.LocalSet{
					LocalID: 4,
					Val: &ir.IndexGet{
						Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8},
						Index: &ir.LocalGet{LocalID: 1, Ty: ir.TyUsize},
						Ty:    ir.TyU8,
					},
				},
				&ir.LocalSet{
					LocalID: 5,
					Val: &ir.Binary{
						Op:    "/",
						Left:  &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU8}, DstTy: ir.TyI64},
						Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
						Ty:    ir.TyI64,
					},
				},
				&ir.LocalSet{
					LocalID: 6,
					Val: &ir.Call{
						FuncName: "dec128::checked_add",
						Args: []ir.Expr{
							&ir.LocalGet{LocalID: 3, Ty: ir.TyI64},
							&ir.ConstInt{Ty: ir.TyI64, Val: 999999},
						},
						Ty: ir.TyMoney,
					},
				},
				&ir.While{
					Cond: &ir.Binary{
						Op:    ">",
						Left:  &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
						Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0},
						Ty:    ir.TyBool,
					},
					Body: []ir.Stmt{
						// Does NOT decrease `denom`!
						&ir.LocalSet{LocalID: 5, Val: &ir.LocalGet{LocalID: 5, Ty: ir.TyI64}},
					},
				},
				&ir.Return{Val: &ir.LocalGet{LocalID: 5, Ty: ir.TyI64}},
			},
		}
		mod.Funcs = append(mod.Funcs, fnBad)
	}

	return mod
}

// 1) Static Contract & Refinement Discharger + VerificationLedger Tests
func TestStaticProofDischargerAndVerificationLedger(t *testing.T) {
	cleanMod := buildProofFixtureModule(false)
	ledger := verify.DischargeModule(cleanMod)
	if !ledger.AllProven() {
		t.Fatalf("expected all static obligations in cleanMod to be proven, got:\n%s", ledger.Format())
	}

	// Verify every obligation kind was exercised and proven.
	provenByKind := make(map[verify.ObligationKind]int)
	for _, ob := range ledger.ProvenStatic {
		provenByKind[ob.Kind]++
	}
	for _, wantKind := range []verify.ObligationKind{
		verify.ObligationWireSize,
		verify.ObligationRequires,
		verify.ObligationEnsures,
		verify.ObligationDecreases,
		verify.ObligationSliceBounds,
		verify.ObligationDivNonZero,
		verify.ObligationDec128Overflow,
	} {
		if provenByKind[wantKind] == 0 {
			t.Fatalf("expected >= 1 proven obligation of kind %q, got counts=%v", wantKind, provenByKind)
		}
	}

	// Now run on module with intentional hazards and confirm sound rejection into UnprovenObligations!
	hazardMod := buildProofFixtureModule(true)
	hazardLedger := verify.DischargeModule(hazardMod)
	if hazardLedger.AllProven() {
		t.Fatalf("expected unproven hazards to make AllProven()==false")
	}
	unprovenByKind := make(map[verify.ObligationKind]int)
	for _, ob := range hazardLedger.UnprovenObligations {
		unprovenByKind[ob.Kind]++
	}
	for _, wantUnproven := range []verify.ObligationKind{
		verify.ObligationWireSize,
		verify.ObligationSliceBounds,
		verify.ObligationDivNonZero,
		verify.ObligationDec128Overflow,
		verify.ObligationDecreases,
	} {
		if unprovenByKind[wantUnproven] == 0 {
			t.Fatalf("expected hazard kind %q in UnprovenObligations, got=%v\n%s",
				wantUnproven, unprovenByKind, hazardLedger.Format())
		}
	}

	// Fold in model-checking state counts + a liveness lasso witness and verify JSON ledger output.
	sp := verify.ExploreModel(proofMutexModel{unfairSpin: true}, verify.ExploreOptions{
		Name:          "spinlock_safety",
		CheckDeadlock: true,
	})
	live := verify.CheckLiveness(sp, verify.TemporalSpec[proofMutexState, int]{
		Name:    "p0_starvation_under_weak_fairness",
		Kind:    verify.TemporalLeadsTo,
		Trigger: func(s proofMutexState) bool { return s.p0 == 1 },
		Goal:    func(s proofMutexState) bool { return s.p0 == 2 },
		Fairness: []verify.Fairness[proofMutexState, int]{
			{
				Name:    "wf_p0_enter",
				Kind:    verify.FairnessWeak,
				Enabled: func(s proofMutexState) bool { return s.p0 == 1 && s.p1 != 2 },
				Taken:   func(from proofMutexState, act int, to proofMutexState) bool { return act == 0 && to.p0 == 2 },
			},
		},
	})
	hazardLedger.RecordExplore(len(sp.States), sp.TotalEdges, live)
	if hazardLedger.ModelCheckedStates != len(sp.States) || len(hazardLedger.LassoViolations) != 1 {
		t.Fatalf("unexpected ledger model/lasso tally: states=%d lassos=%d",
			hazardLedger.ModelCheckedStates, len(hazardLedger.LassoViolations))
	}
	rawJSON, err := hazardLedger.MarshalJSONIndent()
	if err != nil || !strings.Contains(string(rawJSON), `"proven_static"`) || !strings.Contains(string(rawJSON), `"lasso_violations"`) {
		t.Fatalf("MarshalJSONIndent failed: err=%v json=%s", err, string(rawJSON))
	}
	t.Logf("Clean VerificationLedger:\n%s", ledger.Format())
}

// 2) TLA+ (.tla + .cfg) Exporter Tests (Model + TemporalSpec + Compiled `examples/verify_wal.kd`)
func TestTLAPlusExportFromModelAndModule(t *testing.T) {
	// Part A: Export explored finite-state Model + WF/SF liveness properties.
	sp := verify.ExploreModel(proofMutexModel{unfairSpin: false}, verify.ExploreOptions{
		Name:          "peterson_mutex",
		CheckDeadlock: true,
	})
	specs := []verify.TemporalSpec[proofMutexState, int]{
		{
			Name:    "p0_wait_leads_to_cs",
			Kind:    verify.TemporalLeadsTo,
			Trigger: func(s proofMutexState) bool { return s.p0 == 1 },
			Goal:    func(s proofMutexState) bool { return s.p0 == 2 },
			Fairness: []verify.Fairness[proofMutexState, int]{
				{
					Name:    "p0_step",
					Kind:    verify.FairnessWeak,
					Enabled: func(s proofMutexState) bool { return true },
					Taken:   func(_ proofMutexState, act int, _ proofMutexState) bool { return act == 0 },
				},
				{
					Name:    "p1_strong_yield",
					Kind:    verify.FairnessStrong,
					Enabled: func(s proofMutexState) bool { return s.p1 == 2 },
					Taken:   func(_ proofMutexState, act int, to proofMutexState) bool { return act == 1 && to.p1 == 0 },
				},
			},
		},
		{
			Name: "infinitely_often_neutral_or_cs",
			Kind: verify.TemporalAlwaysEventually,
			Goal: func(s proofMutexState) bool { return s.p0 == 2 || s.p1 == 2 },
		},
	}

	outDir := t.TempDir()
	bundle, err := verify.ExportModelTLA(outDir, "PetersonMutex", sp, specs)
	if err != nil {
		t.Fatalf("ExportModelTLA: %v", err)
	}
	for _, needle := range []string{
		"---- MODULE PetersonMutex ----",
		"EXTENDS Naturals, Sequences, FiniteSets, TLC",
		"VARIABLES state",
		"Init == state \\in InitStates",
		"Next ==",
		"TypeOK == state \\in States",
		"SafetyInvariant ==",
		"Trigger_p0_wait_leads_to_cs ~> Goal_p0_wait_leads_to_cs",
		"[]<>Goal_infinitely_often_neutral_or_cs",
		"WF_vars(FairAct_p0_step)",
		"SF_vars(FairAct_p1_strong_yield)",
		"Spec ==",
		"====",
	} {
		if !strings.Contains(bundle.TLA, needle) {
			t.Fatalf("Model TLA+ output missing %q:\n%s", needle, bundle.TLA)
		}
	}
	for _, cfgNeedle := range []string{
		"SPECIFICATION Spec",
		"INVARIANT TypeOK",
		"INVARIANT SafetyInvariant",
		"PROPERTY Prop_p0_wait_leads_to_cs",
		"PROPERTY Prop_infinitely_often_neutral_or_cs",
	} {
		if !strings.Contains(bundle.CFG, cfgNeedle) {
			t.Fatalf("Model TLA+ .cfg missing %q:\n%s", cfgNeedle, bundle.CFG)
		}
	}

	// Part B: End-to-end compile `examples/verify_wal.kd` -> `VerifyModule` with `EmitTLADir`.
	walPath := filepath.Join("..", "examples", "verify_wal.kd")
	walSrc, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("read %s: %v", walPath, err)
	}
	walMod, diags, err := frontend.Compile(walPath, walSrc)
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(verify_wal.kd): err=%v diags=%+v", err, diags)
	}

	tlaDir := filepath.Join(outDir, "wal_tla")
	leanDir := filepath.Join(outDir, "wal_lean")
	rep, err := verify.VerifyModule(walMod, verify.Options{
		Seed:         0x5150,
		Trials:       24,
		IncludeTests: true,
		EmitTLADir:   tlaDir,
		EmitLeanDir:  leanDir,
	})
	if err != nil {
		t.Fatalf("VerifyModule(verify_wal.kd): %v", err)
	}
	if !rep.OK() {
		t.Fatalf("VerifyModule(verify_wal.kd) failed:\n%s", rep.Format())
	}
	if len(rep.TLAFiles) != 2 {
		t.Fatalf("expected 2 emitted TLA files (.tla + .cfg), got %v", rep.TLAFiles)
	}
	tlaBytes, err := os.ReadFile(rep.TLAFiles[0])
	if err != nil {
		t.Fatalf("read emitted .tla: %v", err)
	}
	cfgBytes, err := os.ReadFile(rep.TLAFiles[1])
	if err != nil {
		t.Fatalf("read emitted .cfg: %v", err)
	}
	tlaStr := string(tlaBytes)
	for _, needle := range []string{
		"---- MODULE verify_wal ----",
		"WalHeader_WireBytes == 32",
		"AdvanceSimClock ==",
		"AppendVolatileRecord ==",
		"FsyncFileData ==",
		"FsyncParentDir ==",
		"PowerCutCrash ==",
		"ClockMonotonic == prev_clock <= clock_step",
		"DurablePrefixSurvivesCrash ==",
		"Prop_EventualDurableCommit == <>(durable_recs = MaxDurableRecords)",
		"WF_vars(FsyncParentDir)",
		"====",
	} {
		if !strings.Contains(tlaStr, needle) {
			t.Fatalf("Module TLA+ for verify_wal.kd missing %q:\n%s", needle, tlaStr)
		}
	}
	if !strings.Contains(string(cfgBytes), "INVARIANT DurablePrefixSurvivesCrash") ||
		!strings.Contains(string(cfgBytes), "PROPERTY Prop_EventualDurableCommit") {
		t.Fatalf("Module .cfg missing expected invariant/property:\n%s", string(cfgBytes))
	}
}

func assertValidLean4CST(t *testing.T, label string, leanSrc string, requiredNodes ...string) {
	t.Helper()
	lang := lean.Language()
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse([]byte(leanSrc))
	if err != nil {
		t.Fatalf("[%s] gotreesitter Lean 4 Parse error: %v", label, err)
	}
	defer tree.Release()

	if tree.ParseStoppedEarly() {
		t.Fatalf("[%s] Lean 4 parser stopped early (%v)", label, tree.ParseStopReason())
	}
	root := tree.RootNode()
	if root == nil {
		t.Fatalf("[%s] nil Lean 4 CST root", label)
	}
	sexpr := root.SExpr(lang)
	if root.HasError() || strings.Contains(sexpr, "(ERROR") || strings.Contains(sexpr, "(MISSING") {
		t.Fatalf("[%s] Lean 4 CST contains syntax errors!\nSource:\n%s\nCST:\n%s", label, leanSrc, sexpr)
	}
	if strings.Contains(sexpr, "(unknown_token") {
		t.Fatalf("[%s] Lean 4 CST fell back to unknown_token!\nSource:\n%s\nCST:\n%s", label, leanSrc, sexpr)
	}
	for _, node := range requiredNodes {
		if !strings.Contains(sexpr, "("+node) {
			t.Fatalf("[%s] Lean 4 CST missing expected node %q!\nSource:\n%s\nCST:\n%s", label, node, leanSrc, sexpr)
		}
	}
}

// 3) Lean 4 Proof-Obligation Emitter Validated via Standalone `gotreesitter/grammars/lean`
func TestLean4ExportValidatedWithGotreesitterLeanGrammar(t *testing.T) {
	// Guardrail: confirm `verify` (and its test binary!) NEVER drags in the 7.57 MiB 206-grammar catalog!
	outDeps, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(outDeps)) {
		if strings.Contains(dep, "gotreesitter") {
			t.Fatalf("production package verify must have ZERO gotreesitter deps, found %q", dep)
		}
	}
	testDeps, err := exec.Command("go", "list", "-test", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -test -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(testDeps)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" ||
			strings.Contains(dep, "grammar_blobs") ||
			strings.Contains(dep, "tlaplus") {
			t.Fatalf("test dependencies must NEVER import aggregate 206-grammar catalog, found %q", dep)
		}
	}

	// Case A: Rich pure MIR module (`@wire`, `enum`, pure `def`, contracts, bounds, termination, Dec128).
	mod := buildProofFixtureModule(false)
	ledger := verify.DischargeModule(mod)
	bundle, err := verify.EmitModuleLean(mod, ledger, verify.LeanOptions{
		IncludeDec128Theorems: true,
		Dec128PicDigits:       9,
	})
	if err != nil {
		t.Fatalf("EmitModuleLean: %v", err)
	}
	if bundle.TheoremCount < 8 {
		t.Fatalf("expected >= 8 Lean 4 theorems emitted, got %d:\n%s", bundle.TheoremCount, bundle.Source)
	}
	for _, snippet := range []string{
		"namespace Kuda_ledger",
		"inductive TxStatus where",
		"structure WalHeader where",
		"theorem walheader_wire_size_exact : 4 + 4 + 8 + 8 + 4 + 4 = 32 := by decide",
		"def settle_fee",
		"def abs_diff",
		"theorem dec128_transfer_conservation",
		":= by omega",
		"end Kuda_ledger",
	} {
		if !strings.Contains(bundle.Source, snippet) {
			t.Fatalf("emitted Lean 4 module missing %q:\n%s", snippet, bundle.Source)
		}
	}
	assertValidLean4CST(t, "kuda_ledger.lean", bundle.Source,
		"module_doc_comment",
		"namespace_declaration",
		"inductive_declaration",
		"structure_declaration",
		"definition_declaration",
		"theorem_declaration",
		"end_command",
	)

	// Case B: Compiled `examples/verify_wal.kd` exported via `ExportModuleLean`.
	walPath := filepath.Join("..", "examples", "verify_wal.kd")
	walSrc, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("read %s: %v", walPath, err)
	}
	walMod, diags, err := frontend.Compile(walPath, walSrc)
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(verify_wal.kd): err=%v diags=%+v", err, diags)
	}
	leanOutPath, err := verify.ExportModuleLean(walMod, t.TempDir())
	if err != nil {
		t.Fatalf("ExportModuleLean(verify_wal.kd): %v", err)
	}
	walLeanBytes, err := os.ReadFile(leanOutPath)
	if err != nil {
		t.Fatalf("read %s: %v", leanOutPath, err)
	}
	assertValidLean4CST(t, "verify_wal.lean", string(walLeanBytes),
		"module_doc_comment",
		"namespace_declaration",
		"structure_declaration",
		"definition_declaration",
		"theorem_declaration",
		"end_command",
	)

	// Case C: Standalone Dec128 fixed-point financial conservation Lean 4 suite.
	dec128Lean := verify.EmitDec128ConservationLean("KudaDec128", 18)
	assertValidLean4CST(t, "kuda_dec128.lean", dec128Lean,
		"module_doc_comment",
		"namespace_declaration",
		"definition_declaration",
		"theorem_declaration",
		"end_command",
	)

	// Case D: Module with unproven obligations + EmitAxiomForUnproven=true also parses cleanly as Lean 4!
	hazardMod := buildProofFixtureModule(true)
	hazardBundle, err := verify.EmitModuleLean(hazardMod, nil, verify.LeanOptions{
		EmitAxiomForUnproven: true,
	})
	if err != nil {
		t.Fatalf("EmitModuleLean(hazardMod): %v", err)
	}
	assertValidLean4CST(t, "hazard_axioms.lean", hazardBundle.Source,
		"namespace_declaration",
		"axiom_declaration",
		"theorem_declaration",
		"end_command",
	)
}
