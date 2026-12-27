package verify

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

const (
	DiagFusionRequired = "KD3401"
	DiagInstrumentBad  = "KD3402"
	DiagFusionInvalid  = "KD8101"
	DiagReceiptBind    = "KD8102"
)

// FusionViolation describes one independent loop-fusion or receipt-binding failure.
type FusionViolation struct {
	Code    string `json:"code"`
	Func    string `json:"func"`
	LoopID  string `json:"loop_id,omitempty"`
	ProofID string `json:"proof_id,omitempty"`
	Message string `json:"message"`
}

// FusionReport summarizes independent verification of mod.FusionProofs and @prove_fused.
type FusionReport struct {
	Passed     bool              `json:"passed"`
	Checked    int               `json:"checked"`
	Violations []FusionViolation `json:"violations,omitempty"`
}

// Format renders a compact diagnostic summary.
func (r *FusionReport) Format() string {
	if r == nil {
		return "fusion: <nil>"
	}
	if r.Passed {
		return fmt.Sprintf("fusion: OK checked=%d", r.Checked)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "fusion: FAILED checked=%d violations=%d", r.Checked, len(r.Violations))
	for _, v := range r.Violations {
		fmt.Fprintf(&b, "\n  %s %s (%s): %s", v.Code, v.Func, v.LoopID, v.Message)
	}
	return b.String()
}

// VerifyFusion independently inspects the CFG and storage dependencies of every
// lowered fused loop referenced by mod.FusionProofs, plus enforces @prove_fused
// and @assert_fact(fused = true).
func VerifyFusion(mod *ir.Module) *FusionReport {
	return verifyFusionInternal(mod, false)
}

// VerifyFusionPostOpt re-verifies every fused loop's structural invariants
// (single traversal, no nested loop, no intermediate allocations) after a
// verified optimizer pass (e.g. ir.OptimizeModule) and updates AfterDigest to
// bind the proof to the final optimized MIR. Call VerifyFusion before
// optimizing so pre-opt tampering or invalid proofs are always rejected.
func VerifyFusionPostOpt(mod *ir.Module) *FusionReport {
	return verifyFusionInternal(mod, true)
}

func verifyFusionInternal(mod *ir.Module, rebindAfterOpt bool) *FusionReport {
	rep := &FusionReport{Passed: true}
	if mod == nil {
		return rep
	}
	validByFunc := make(map[string]int)

	for i := range mod.FusionProofs {
		fp := &mod.FusionProofs[i]
		rep.Checked++
		fn := mod.FuncByName(fp.Func)
		if fn == nil {
			rep.addViolation(DiagFusionInvalid, fp.Func, fp.LoopID, fp.ID, "proof references missing function")
			continue
		}
		loopStmt := findLoopByID(fn.Body, fp.LoopID)
		if loopStmt == nil {
			rep.addViolation(DiagFusionInvalid, fp.Func, fp.LoopID, fp.ID, "loop ID missing from function MIR")
			continue
		}
		// Verify post-fusion body digest (CounterAdd is excluded so profiling never breaks proofs).
		actualDigest := ir.HashLoopBody([]ir.Stmt{loopStmt})
		if !rebindAfterOpt && fp.AfterDigest != "" && actualDigest != fp.AfterDigest {
			rep.addViolation(DiagFusionInvalid, fp.Func, fp.LoopID, fp.ID, "loop MIR digest mismatch (proof invalidated)")
			continue
		}
		// Independent CFG & storage checks.
		var body []ir.Stmt
		switch l := loopStmt.(type) {
		case *ir.While:
			body = l.Body
		case *ir.ForRange:
			body = l.Body
		}
		checks := inspectFusedLoop(body)
		if !checks.SingleTraversal {
			rep.addViolation(DiagFusionInvalid, fp.Func, fp.LoopID, fp.ID, "fused loop contains nested loop or second source traversal")
			continue
		}
		if !checks.NoIntermediate {
			rep.addViolation(DiagFusionInvalid, fp.Func, fp.LoopID, fp.ID, "fused loop materializes intermediate storage or allocates")
			continue
		}
		if !fp.Checks.AllPassed() {
			rep.addViolation(DiagFusionInvalid, fp.Func, fp.LoopID, fp.ID, "fusion proof checks incomplete")
			continue
		}
		if rebindAfterOpt {
			fp.AfterDigest = actualDigest
		}
		validByFunc[fp.Func]++
	}

	// Enforce @prove_fused and @assert_fact(fused = true).
	for _, fn := range mod.Funcs {
		wants := false
		for _, a := range fn.Attrs {
			if a == "prove_fused" {
				wants = true
			}
		}
		for _, af := range fn.AssertFacts {
			if af.Field == "fused" && af.Value == "true" {
				wants = true
			}
		}
		if wants && validByFunc[fn.Name] == 0 {
			rep.addViolation(DiagFusionRequired, fn.Name, "", "", "required loop fusion could not be established")
		}
	}
	return rep
}

func (r *FusionReport) addViolation(code, fn, loopID, proofID, msg string) {
	r.Passed = false
	r.Violations = append(r.Violations, FusionViolation{
		Code:    code,
		Func:    fn,
		LoopID:  loopID,
		ProofID: proofID,
		Message: msg,
	})
}

func findLoopByID(stmts []ir.Stmt, loopID string) ir.Stmt {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.While:
			if s.LoopID == loopID {
				return s
			}
			if found := findLoopByID(s.Body, loopID); found != nil {
				return found
			}
		case *ir.ForRange:
			if s.LoopID == loopID {
				return s
			}
			if found := findLoopByID(s.Body, loopID); found != nil {
				return found
			}
		case *ir.If:
			if found := findLoopByID(s.Then, loopID); found != nil {
				return found
			}
			if found := findLoopByID(s.Else, loopID); found != nil {
				return found
			}
		case *ir.Switch:
			for _, c := range s.Cases {
				if found := findLoopByID(c.Body, loopID); found != nil {
					return found
				}
			}
			if found := findLoopByID(s.Default, loopID); found != nil {
				return found
			}
		case *ir.Defer:
			if found := findLoopByID(s.Body, loopID); found != nil {
				return found
			}
		case *ir.ArenaBlock:
			if found := findLoopByID(s.Body, loopID); found != nil {
				return found
			}
		case *ir.RforkBlock:
			if found := findLoopByID(s.Body, loopID); found != nil {
				return found
			}
		}
	}
	return nil
}

func inspectFusedLoop(body []ir.Stmt) ir.FusionChecks {
	checks := ir.FusionChecks{
		SingleTraversal:  true,
		Ordered:          true,
		NoEscape:         true,
		NoIntermediate:   true,
		EffectsPreserved: true,
		BoundsPreserved:  true,
	}
	var scanE func(ir.Expr)
	var scanS func([]ir.Stmt)
	scanE = func(e ir.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ir.SliceMake, *ir.ChanMake:
			checks.NoIntermediate = false
		case *ir.Call:
			if strings.Contains(x.FuncName, "alloc") || x.FuncName == "malloc" || x.FuncName == "calloc" {
				checks.NoIntermediate = false
			}
			for _, a := range x.Args {
				scanE(a)
			}
		case *ir.Unary:
			scanE(x.Operand)
		case *ir.Binary:
			scanE(x.Left)
			scanE(x.Right)
		case *ir.Cast:
			scanE(x.Src)
		case *ir.FieldGet:
			scanE(x.Base)
		case *ir.IndexGet:
			scanE(x.Base)
			scanE(x.Index)
		case *ir.StructLit:
			for _, f := range x.Fields {
				scanE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				scanE(el)
			}
		case *ir.SliceSub:
			scanE(x.Slice)
			scanE(x.Start)
			scanE(x.End)
		case *ir.SliceLen:
			scanE(x.Slice)
		case *ir.SlicePtr:
			scanE(x.Slice)
		case *ir.TupleLit:
			for _, el := range x.Elems {
				scanE(el)
			}
		case *ir.TupleGet:
			scanE(x.Base)
		}
	}
	scanS = func(list []ir.Stmt) {
		for _, st := range list {
			switch s := st.(type) {
			case *ir.While, *ir.ForRange:
				// Any nested loop inside a fused pipeline body violates single-traversal!
				checks.SingleTraversal = false
			case *ir.ArenaBlock:
				checks.NoIntermediate = false
				scanS(s.Body)
			case *ir.LocalSet:
				scanE(s.Val)
			case *ir.GlobalSet:
				scanE(s.Val)
			case *ir.IndexSet:
				scanE(s.Base)
				scanE(s.Index)
				scanE(s.Val)
			case *ir.FieldSet:
				scanE(s.Base)
				scanE(s.Val)
			case *ir.If:
				scanE(s.Cond)
				scanS(s.Then)
				scanS(s.Else)
			case *ir.Switch:
				scanE(s.Scrutinee)
				for _, c := range s.Cases {
					scanS(c.Body)
				}
				scanS(s.Default)
			case *ir.Eval:
				scanE(s.Expr)
			case *ir.Return:
				scanE(s.Val)
			}
		}
	}
	scanS(body)
	return checks
}

// VerifyReceiptBinding ensures a receipt's target, Merkle digests, and module name
// match the compiled artifact, rejecting any mismatch with KD8102.
func VerifyReceiptBinding(receipt *ir.Receipt, mod *ir.Module, target string) []FusionViolation {
	if receipt == nil || mod == nil {
		return []FusionViolation{{Code: DiagReceiptBind, Message: "missing receipt or module"}}
	}
	var out []FusionViolation
	if target != "" && receipt.Target != "" && receipt.Target != target {
		out = append(out, FusionViolation{
			Code:    DiagReceiptBind,
			Message: fmt.Sprintf("receipt target %q does not match artifact target %q", receipt.Target, target),
		})
	}
	if mod.SigDigest != "" && receipt.Merkle.SigDigest != "" && receipt.Merkle.SigDigest != mod.SigDigest {
		out = append(out, FusionViolation{
			Code:    DiagReceiptBind,
			Message: fmt.Sprintf("receipt sig_digest %q does not match module %q", receipt.Merkle.SigDigest, mod.SigDigest),
		})
	}
	if mod.BodyDigest != "" && receipt.Merkle.BodyDigest != "" && receipt.Merkle.BodyDigest != mod.BodyDigest {
		out = append(out, FusionViolation{
			Code:    DiagReceiptBind,
			Message: fmt.Sprintf("receipt body_digest %q does not match module %q", receipt.Merkle.BodyDigest, mod.BodyDigest),
		})
	}
	return out
}
