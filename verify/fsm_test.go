package verify_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func assertValidLeanCST(t *testing.T, label, src string) {
	t.Helper()
	lang := lean.Language()
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse([]byte(src))
	if err != nil {
		t.Fatalf("[%s] gotreesitter Lean 4 Parse error: %v", label, err)
	}
	defer tree.Release()
	root := tree.RootNode()
	if root.HasError() {
		t.Fatalf("[%s] Lean 4 CST has syntax error!\nSource:\n%s\nCST:\n%s", label, src, root.SExpr(lang))
	}
	sexpr := root.SExpr(lang)
	if strings.Contains(sexpr, "(unknown_token") {
		t.Fatalf("[%s] Lean 4 CST contains unknown_token!\nSource:\n%s\nCST:\n%s", label, src, sexpr)
	}
}

func TestVerifyFSMTxStateAndExports(t *testing.T) {
	mod := ir.NewModule("tx_fsm_mod")
	mod.Enums = append(mod.Enums, &ir.EnumDef{
		Name: "TxState",
		Repr: ir.TypeU8,
		Variants: []ir.EnumVariant{
			{Name: "Idle", Discriminant: 0},
			{Name: "Preparing", Discriminant: 1},
			{Name: "Committed", Discriminant: 2},
			{Name: "Aborted", Discriminant: 3},
		},
		Derives: []string{
			"fsm(initial=Idle;terminal=Committed,Aborted;edges=Idle->Preparing,Preparing->Committed,Preparing->Aborted,Aborted->Idle)",
		},
	})

	rep := verify.VerifyFSMs(mod)
	if !rep.AllVerified || len(rep.FSMs) != 1 {
		t.Fatalf("expected verified TxState FSM, got:\n%s", rep.Format())
	}
	v := rep.FSMs[0]
	if len(v.ReachableStates) != 4 || len(v.UnreachableStates) != 0 || len(v.DeadEndStates) != 0 || len(v.TrapSCCs) != 0 {
		t.Fatalf("unexpected TxState verification details: %+v", v)
	}
	if len(v.NonAbsorbingTerminals) != 1 || v.NonAbsorbingTerminals[0] != "Aborted" {
		t.Fatalf("expected Aborted flagged as non-absorbing terminal, got %v", v.NonAbsorbingTerminals)
	}
	if v.LivenessVerdict != verify.VerdictProved {
		t.Fatalf("expected LivenessVerdict=VerdictProved under strong edge fairness, got %s", v.LivenessVerdict)
	}
	if sp := v.ShortestPath["Committed"]; strings.Join(sp, "->") != "Idle->Preparing->Committed" {
		t.Fatalf("unexpected shortest path to Committed: %v", sp)
	}

	specs, err := verify.ParseFSMSpecs(mod)
	if err != nil {
		t.Fatal(err)
	}
	spec := specs[0]

	// TLA+ .tla + .cfg
	bundle, err := verify.EmitFSMTLA(spec)
	if err != nil {
		t.Fatalf("EmitFSMTLA: %v", err)
	}
	for _, want := range []string{"MODULE TxStateFSM", "Init ==", "Next ==", "WF_state(Next)", "TypeInvariant", "EventuallyTerminal"} {
		if !strings.Contains(bundle.TLA, want) {
			t.Fatalf("TLA missing %q:\n%s", want, bundle.TLA)
		}
	}
	for _, want := range []string{"SPECIFICATION Spec", "INVARIANT TypeInvariant", "PROPERTY EventuallyTerminal"} {
		if !strings.Contains(bundle.CFG, want) {
			t.Fatalf("CFG missing %q:\n%s", want, bundle.CFG)
		}
	}

	// Lean 4 CST validation via standalone gotreesitter/grammars/lean
	leanSrc, err := verify.EmitFSMLean(spec)
	if err != nil {
		t.Fatalf("EmitFSMLean: %v", err)
	}
	for _, want := range []string{"inductive TxState", "def canTransition", "def isTerminal", "theorem initial_valid", "theorem terminal_absorbing", "theorem legal_edges_valid"} {
		if !strings.Contains(leanSrc, want) {
			t.Fatalf("Lean missing %q:\n%s", want, leanSrc)
		}
	}
	assertValidLeanCST(t, "TxState", leanSrc)

	// Mermaid stateDiagram-v2
	mmd := verify.EmitFSMMermaid(spec)
	if !strings.HasPrefix(mmd, "stateDiagram-v2\n") || !strings.Contains(mmd, "[*] --> Idle") || !strings.Contains(mmd, "Committed --> [*]") {
		t.Fatalf("unexpected Mermaid output:\n%s", mmd)
	}
}

func TestVerifyFSMDetectsTrapSCC(t *testing.T) {
	spec := verify.FSMSpec{
		Name:      "LivelockLoop",
		States:    []string{"A", "B", "C", "Done"},
		Initial:   "A",
		Terminals: []string{"Done"},
		Edges: []verify.FSMEdge{
			{From: "A", To: "B"},
			{From: "B", To: "C"},
			{From: "C", To: "B"}, // Trap SCC {B, C} with no path to Done!
		},
	}
	v := verify.VerifyFSM(spec)
	if v.Verified {
		t.Fatalf("expected livelock FSM to fail verification, got %+v", v)
	}
	if len(v.TrapSCCs) != 1 || strings.Join(v.TrapSCCs[0], ",") != "B,C" {
		t.Fatalf("expected TrapSCC [B C], got %v", v.TrapSCCs)
	}
	if len(v.UnreachableStates) != 1 || v.UnreachableStates[0] != "Done" {
		t.Fatalf("expected unreachable Done, got %v", v.UnreachableStates)
	}
	if v.LivenessVerdict != verify.VerdictViolated {
		t.Fatalf("expected LivenessVerdict=VerdictViolated, got %s", v.LivenessVerdict)
	}
}

func TestVerifyFSMDetectsUnreachableAndDeadEnd(t *testing.T) {
	spec := verify.FSMSpec{
		Name:      "BrokenFlow",
		States:    []string{"Start", "Stuck", "Orphan", "End"},
		Initial:   "Start",
		Terminals: []string{"End"},
		Edges: []verify.FSMEdge{
			{From: "Start", To: "Stuck"},
			{From: "Start", To: "End"},
		},
	}
	v := verify.VerifyFSM(spec)
	if v.Verified {
		t.Fatalf("expected broken FSM to fail verification, got %+v", v)
	}
	if len(v.UnreachableStates) != 1 || v.UnreachableStates[0] != "Orphan" {
		t.Fatalf("expected unreachable Orphan, got %v", v.UnreachableStates)
	}
	if len(v.DeadEndStates) != 1 || v.DeadEndStates[0] != "Stuck" {
		t.Fatalf("expected dead-end Stuck, got %v", v.DeadEndStates)
	}
}
