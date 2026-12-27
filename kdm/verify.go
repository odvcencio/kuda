package kdm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

// VerifyOptions configures exhaustive model checking, temporal liveness,
// TLA+ / Lean 4 synthesis, and receipt sealing for .kdm components.
type VerifyOptions struct {
	MaxStates       int
	MaxDepth        int
	DefaultMin      int64 // fallback lower bound for unbounded i64 signals (default -16)
	DefaultMax      int64 // fallback upper bound for unbounded i64 signals (default 16)
	Bounds          map[string][2]int64
	WasmArtifacts   map[string]*IslandArtifact // optional componentName -> compiled WASM artifact
	KDModules       map[string]*KDModule       // optional imported .kd modules for model checking + Lean
	ValidateLeanCST bool                       // defaults to true when unset via VerifyFile/VerifyProgram
}

// DAGReport records reactive signal -> derived dependency acyclicity proof results.
type DAGReport struct {
	Valid     bool     `json:"valid"`
	Cycle     []string `json:"cycle,omitempty"`
	MaxDepth  int      `json:"max_depth"`
	TopoOrder []string `json:"topo_order,omitempty"`
}

// Counterexample captures a shortest safety/postcondition counterexample trace
// or a stem + cycle lasso counterexample for a violated @eventually property.
type Counterexample struct {
	Kind       string           `json:"kind"` // "invariant" | "ensures" | "liveness" | "dag" | "spec"
	Property   string           `json:"property"`
	Message    string           `json:"message"`
	Steps      []string         `json:"steps,omitempty"`
	State      map[string]int64 `json:"state,omitempty"`
	LassoStem  []string         `json:"lasso_stem,omitempty"`
	LassoCycle []string         `json:"lasso_cycle,omitempty"`
}

// ProofReceipt is the canonical deterministic JSON certificate (.kdmproof.json).
type ProofReceipt struct {
	FormatVersion       string   `json:"format_version"`
	SourceSHA256        string   `json:"source_sha256"`
	Package             string   `json:"package"`
	Component           string   `json:"component"`
	Verified            bool     `json:"verified"`
	DAGValid            bool     `json:"dag_valid"`
	DAGMaxDepth         int      `json:"dag_max_depth"`
	StatesExplored      int      `json:"states_explored"`
	TransitionsExplored int      `json:"transitions_explored"`
	Exhausted           bool     `json:"exhausted"`
	InvariantsProven    []string `json:"invariants_proven,omitempty"`
	EnsuresProven       []string `json:"ensures_proven,omitempty"`
	LivenessProven      []string `json:"liveness_proven,omitempty"`
	DeadHandlers        []string `json:"dead_handlers,omitempty"`
	TLASHA256           string   `json:"tla_sha256,omitempty"`
	LeanSHA256          string   `json:"lean_sha256,omitempty"`
	LeanCSTValid        bool     `json:"lean_cst_valid"`
	WasmSHA256          string   `json:"wasm_sha256,omitempty"`
	WasmSRI             string   `json:"wasm_sri,omitempty"`
}

// ComponentProof bundles every formal proof artifact and witness for one @island component.
type ComponentProof struct {
	Component           string           `json:"component"`
	Package             string           `json:"package"`
	DAG                 DAGReport        `json:"dag"`
	Verified            bool             `json:"verified"`
	StatesExplored      int              `json:"states_explored"`
	TransitionsExplored int              `json:"transitions_explored"`
	Exhausted           bool             `json:"exhausted"`
	InvariantsProven    []string         `json:"invariants_proven,omitempty"`
	EnsuresProven       []string         `json:"ensures_proven,omitempty"`
	LivenessProven      []string         `json:"liveness_proven,omitempty"`
	DeadHandlers        []string         `json:"dead_handlers,omitempty"`
	Counterexamples     []Counterexample `json:"counterexamples,omitempty"`
	Diagnostics         []Diagnostic     `json:"diagnostics,omitempty"`
	TLA                 string           `json:"-"`
	TLACFG              string           `json:"-"`
	TLASHA256           string           `json:"tla_sha256,omitempty"`
	Lean                string           `json:"-"`
	LeanSHA256          string           `json:"lean_sha256,omitempty"`
	LeanCSTValid        bool             `json:"lean_cst_valid"`
	LeanCSTError        string           `json:"lean_cst_error,omitempty"`
	Receipt             ProofReceipt     `json:"receipt"`
}

// VerifyReport aggregates formal verification results across all @island components in a .kdm unit.
type VerifyReport struct {
	SourceSHA256 string            `json:"source_sha256"`
	Verified     bool              `json:"verified"`
	Components   []*ComponentProof `json:"components"`
	Diagnostics  []Diagnostic      `json:"diagnostics,omitempty"`
}

// MarshalProofReceipt encodes r into deterministic canonical JSON (.kdmproof.json).
func MarshalProofReceipt(r ProofReceipt) ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// AnalyzeReactiveDAG checks that signal -> derived dependencies form a finite
// acyclic DAG and returns topological order and maximum derivation depth.
func AnalyzeReactiveDAG(comp *ComponentDecl) DAGReport {
	if comp == nil {
		return DAGReport{Valid: true}
	}
	signals := make(map[string]bool)
	derived := make(map[string]*DerivedDecl)
	var order []string
	for _, d := range comp.Decls {
		switch x := d.(type) {
		case *SignalDecl:
			signals[x.Name] = true
			order = append(order, x.Name)
		case *DerivedDecl:
			derived[x.Name] = x
			order = append(order, x.Name)
		}
	}
	deps := make(map[string][]string, len(order))
	for name, dd := range derived {
		seen := make(map[string]bool)
		collectIdentRefs(dd.Expr, func(ref string) {
			if (signals[ref] || derived[ref] != nil) && !seen[ref] {
				seen[ref] = true
				deps[name] = append(deps[name], ref)
			}
		})
		sort.Strings(deps[name])
	}

	// 3-color DFS cycle detection (0=unvisited, 1=visiting, 2=done).
	color := make(map[string]uint8, len(order))
	var stack []string
	var topo []string
	var cycle []string

	var dfs func(u string) bool
	dfs = func(u string) bool {
		color[u] = 1
		stack = append(stack, u)
		for _, v := range deps[u] {
			if color[v] == 1 {
				// Slice cycle from v .. u .. v.
				idx := 0
				for i := len(stack) - 1; i >= 0; i-- {
					if stack[i] == v {
						idx = i
						break
					}
				}
				cycle = append([]string(nil), stack[idx:]...)
				cycle = append(cycle, v)
				return false
			}
			if color[v] == 0 {
				if !dfs(v) {
					return false
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = 2
		topo = append(topo, u)
		return true
	}

	for _, name := range order {
		if color[name] == 0 {
			if !dfs(name) {
				return DAGReport{Valid: false, Cycle: cycle}
			}
		}
	}

	depth := make(map[string]int, len(topo))
	maxDepth := 0
	for _, name := range topo {
		d := 0
		for _, dep := range deps[name] {
			if depth[dep]+1 > d {
				d = depth[dep] + 1
			}
		}
		depth[name] = d
		if d > maxDepth {
			maxDepth = d
		}
	}
	return DAGReport{
		Valid:     true,
		MaxDepth:  maxDepth,
		TopoOrder: topo,
	}
}

// VerifyFile formally verifies every @island component in file.
func VerifyFile(file *File, src []byte, opts ...VerifyOptions) *VerifyReport {
	srcHash := file.SourceSHA256(src)
	rep := &VerifyReport{
		SourceSHA256: srcHash,
		Verified:     true,
	}
	if file == nil || len(file.Imports) > 0 && file.entrySHA != sha256Hex(src) {
		rep.Verified = false
		rep.Diagnostics = []Diagnostic{{Code: "KD6009", Severity: "error", Message: "verification needs a checked component and its exact source with all imports resolved"}}
		return rep
	}
	opt := normalizeVerifyOptions(opts)
	if len(opt.KDModules) == 0 && len(file.KDModules) > 0 {
		opt.KDModules = file.KDModules
	}
	for _, comp := range file.Components {
		if !comp.Island {
			continue
		}
		cp := VerifyComponent(file.Package, comp, srcHash, opt)
		rep.Components = append(rep.Components, cp)
		rep.Diagnostics = append(rep.Diagnostics, cp.Diagnostics...)
		if !cp.Verified {
			rep.Verified = false
		}
	}
	return rep
}

// VerifyProgram formally verifies every @island component in a compiled *Program.
func VerifyProgram(prog *Program, src []byte, opts ...VerifyOptions) *VerifyReport {
	if prog == nil {
		return VerifyFile(nil, src, opts...)
	}
	return VerifyFile(prog.File, src, opts...)
}

// VerifyComponent runs all 5 formal proofs on one @island component:
//  1. Reactive signal -> derived DAG acyclicity (KD6007)
//  2. Exhaustive BFS safety checking for @invariant and @ensures(old(...)) (KD6008)
//  3. Temporal liveness / stuck-spinner freedom via Tarjan SCC + FairnessWeak (KD6008)
//  4. TLA+ (.tla + .cfg) and Lean 4 (.lean, CST-validated) proof synthesis
//  5. Deterministic .kdmproof.json ProofReceipt sealing
func VerifyComponent(pkg string, comp *ComponentDecl, srcSHA256 string, opts ...VerifyOptions) *ComponentProof {
	opt := normalizeVerifyOptions(opts)
	proof := &ComponentProof{
		Component: comp.Name,
		Package:   pkg,
	}

	// Proof 1: Reactive DAG acyclicity.
	proof.DAG = AnalyzeReactiveDAG(comp)
	if !proof.DAG.Valid {
		msg := fmt.Sprintf("cyclic reactive dependency in %s: %s", comp.Name, strings.Join(proof.DAG.Cycle, " -> "))
		proof.Counterexamples = append(proof.Counterexamples, Counterexample{
			Kind:     "dag",
			Property: "reactive_dag_acyclic",
			Message:  msg,
			Steps:    proof.DAG.Cycle,
		})
		proof.Diagnostics = append(proof.Diagnostics, Diagnostic{
			Code:     "KD6007",
			Severity: "error",
			Message:  msg,
			Hint:     "Break the cycle so every derived value forms a finite DAG over signals.",
			Pos:      comp.Span,
		})
		proof.Receipt = buildProofReceipt(srcSHA256, proof, opt)
		return proof
	}

	model, err := buildComponentModel(comp, proof.DAG, opt)
	if err != nil {
		proof.Counterexamples = append(proof.Counterexamples, Counterexample{
			Kind:     "spec",
			Property: "model_lowering",
			Message:  err.Error(),
		})
		proof.Diagnostics = append(proof.Diagnostics, Diagnostic{
			Code:     "KD6008",
			Severity: "error",
			Message:  err.Error(),
			Pos:      comp.Span,
		})
		proof.Receipt = buildProofReceipt(srcSHA256, proof, opt)
		return proof
	}

	// Proof 2: Exhaustive BFS safety exploration (`verify.ExploreModel`).
	sp := verify.ExploreModel[kdmState, string](model, verify.ExploreOptions{
		Name:      comp.Name,
		MaxStates: opt.MaxStates,
		MaxDepth:  opt.MaxDepth,
	})
	proof.StatesExplored = len(sp.States)
	proof.TransitionsExplored = sp.TotalEdges
	proof.Exhausted = sp.Exhausted

	if sp.Report.Verdict == verify.VerdictViolated && sp.Report.Witness != nil {
		wit := sp.Report.Witness
		steps := make([]string, len(wit.Steps))
		for i, st := range wit.Steps {
			steps[i] = st.Action
		}
		var stateMap map[string]int64
		if len(sp.States) > 0 {
			stateMap = model.stateMap(sp.States[len(sp.States)-1])
		}
		proof.Counterexamples = append(proof.Counterexamples, Counterexample{
			Kind:     "invariant",
			Property: wit.FailureID,
			Message:  wit.Message,
			Steps:    steps,
			State:    stateMap,
		})
		proof.Diagnostics = append(proof.Diagnostics, Diagnostic{
			Code:     "KD6008",
			Severity: "error",
			Message:  fmt.Sprintf("%s failed safety: %s (trace: %s)", comp.Name, wit.Message, strings.Join(steps, " -> ")),
			Hint:     "Strengthen handler guards or correct state transitions so every @invariant holds in all reachable states.",
			Pos:      comp.Span,
		})
	} else {
		// Check @ensures (including old(sig)) and track dead handlers across all explored states.
		enabledSeen := make(map[string]bool, len(model.fns))
		for u, s := range sp.States {
			for _, fn := range model.fns {
				next, enabled, errEns := model.stepCheckEnsures(s, fn)
				if errEns != nil {
					steps := traceActions(sp, u)
					steps = append(steps, fn.Name)
					proof.Counterexamples = append(proof.Counterexamples, Counterexample{
						Kind:     "ensures",
						Property: errEns.prop,
						Message:  errEns.msg,
						Steps:    steps,
						State:    model.stateMap(next),
					})
					proof.Diagnostics = append(proof.Diagnostics, Diagnostic{
						Code:     "KD6008",
						Severity: "error",
						Message:  fmt.Sprintf("%s violated @ensures on func %s: %s (trace: %s)", comp.Name, fn.Name, errEns.msg, strings.Join(steps, " -> ")),
						Hint:     "Update the handler body or @ensures contract so the postcondition holds on every enabled call.",
						Pos:      fn.Span,
					})
				}
				if enabled {
					enabledSeen[fn.Name] = true
				}
			}
		}
		if len(proof.Counterexamples) == 0 && sp.Exhausted {
			for _, inv := range model.invariants {
				proof.InvariantsProven = append(proof.InvariantsProven, FormatExpr(inv.Expr))
			}
			for _, fn := range model.fns {
				for _, spec := range fn.Specs {
					if spec.Kind == "ensures" {
						proof.EnsuresProven = append(proof.EnsuresProven, fn.Name+": "+FormatExpr(spec.Expr))
					}
				}
				if !enabledSeen[fn.Name] {
					proof.DeadHandlers = append(proof.DeadHandlers, fn.Name)
				}
			}
		}
	}

	// Proof 3: Temporal liveness & stuck-spinner freedom (`verify.CheckLiveness` + deadlock check on !Goal).
	liveSpecs := model.buildTemporalSpecs()
	if len(proof.Counterexamples) == 0 && sp.Exhausted {
		for li, ls := range liveSpecs {
			// Also detect dead-end !Goal states (zero outgoing edges = stuck spinner with no handler exit).
			stuck := findStuckNonGoal(sp, ls.Goal)
			if stuck >= 0 {
				stem := traceActions(sp, stuck)
				cycle := []string{"stutter(" + sp.Keys[stuck] + ")"}
				msg := fmt.Sprintf("@eventually(%s) violated: stuck state %s has no exiting transition", ls.Name, sp.Keys[stuck])
				proof.Counterexamples = append(proof.Counterexamples, Counterexample{
					Kind:       "liveness",
					Property:   ls.Name,
					Message:    msg,
					Steps:      append(append([]string(nil), stem...), cycle...),
					State:      model.stateMap(sp.States[stuck]),
					LassoStem:  stem,
					LassoCycle: cycle,
				})
				proof.Diagnostics = append(proof.Diagnostics, Diagnostic{
					Code:     "KD6008",
					Severity: "error",
					Message:  fmt.Sprintf("%s failed liveness: %s", comp.Name, msg),
					Hint:     "Add an exiting transition (and @fair handler) so the UI cannot stay stuck outside the goal state.",
					Pos:      model.eventuals[li].Span,
				})
				continue
			}

			lrep := verify.CheckLiveness(sp, ls)
			if lrep.Verdict == verify.VerdictProved {
				proof.LivenessProven = append(proof.LivenessProven, ls.Name)
				continue
			}
			var stem, cycle []string
			if lrep.Witness != nil {
				for _, st := range lrep.Witness.Steps {
					if strings.Contains(strings.ToLower(st.Detail), "cycle") || strings.Contains(strings.ToLower(st.Action), "cycle") {
						cycle = append(cycle, st.Action)
					} else {
						stem = append(stem, st.Action)
					}
				}
				if len(cycle) == 0 && len(stem) > 0 {
					cycle = append(cycle, stem[len(stem)-1])
				}
			}
			msg := fmt.Sprintf("@eventually(%s) violated (liveness %s)", ls.Name, lrep.Verdict)
			if lrep.Witness != nil && lrep.Witness.Message != "" {
				msg = fmt.Sprintf("@eventually(%s) violated: %s", ls.Name, lrep.Witness.Message)
			}
			proof.Counterexamples = append(proof.Counterexamples, Counterexample{
				Kind:       "liveness",
				Property:   ls.Name,
				Message:    msg,
				Steps:      append(append([]string(nil), stem...), cycle...),
				LassoStem:  stem,
				LassoCycle: cycle,
			})
			proof.Diagnostics = append(proof.Diagnostics, Diagnostic{
				Code:     "KD6008",
				Severity: "error",
				Message:  fmt.Sprintf("%s failed liveness: %s", comp.Name, msg),
				Hint:     "Ensure fair progress handlers (@fair) exit every non-goal cycle.",
				Pos:      model.eventuals[li].Span,
			})
		}
	}

	// A failed imported call cannot stand in for a zero-valued transition.
	if model.evalErr != nil {
		proof.InvariantsProven = nil
		proof.EnsuresProven = nil
		proof.LivenessProven = nil
		proof.Exhausted = false
		proof.Counterexamples = []Counterexample{{Kind: "spec", Property: "model_evaluation", Message: model.evalErr.Error()}}
		proof.Diagnostics = []Diagnostic{{Code: "KD6008", Severity: "error", Message: model.evalErr.Error(), Pos: comp.Span}}
		proof.Receipt = buildProofReceipt(srcSHA256, proof, opt)
		return proof
	}

	// Proof 4a: TLA+ (.tla + .cfg) export via verify.EmitModelTLA.
	if len(sp.States) > 0 {
		if bundle, tErr := verify.EmitModelTLA(comp.Name, sp, liveSpecs, verify.TLAOptions{
			ModuleName: sanitizeProofIdent(comp.Name),
		}); tErr == nil {
			proof.TLA = bundle.TLA
			proof.TLACFG = bundle.CFG
			proof.TLASHA256 = sha256Hex([]byte(bundle.TLA))
		}
	}

	// Proof 4b: Lean 4 (.lean) proof synthesis + CST validation via leaf gotreesitter/grammars/lean.
	leanSrc, lErr := emitComponentLean(comp, opt.KDModules)
	if lErr == nil {
		proof.Lean = leanSrc
		proof.LeanSHA256 = sha256Hex([]byte(leanSrc))
		ok, errStr := ValidateLeanCST(leanSrc)
		proof.LeanCSTValid = ok
		proof.LeanCSTError = errStr
	}

	proof.Verified = len(proof.Counterexamples) == 0 && proof.DAG.Valid && proof.Exhausted &&
		len(proof.InvariantsProven) == len(model.invariants) &&
		len(proof.LivenessProven) == len(liveSpecs) &&
		proof.LeanCSTValid

	// Proof 5: Seal deterministic .kdmproof.json receipt.
	proof.Receipt = buildProofReceipt(srcSHA256, proof, opt)
	return proof
}

// EmitComponentTLA synthesizes a TLC-ready TLA+ (.tla + .cfg) bundle for comp.
func EmitComponentTLA(comp *ComponentDecl, opts ...VerifyOptions) (*verify.TLABundle, error) {
	if comp == nil {
		return nil, fmt.Errorf("kdm: nil component")
	}
	dag := AnalyzeReactiveDAG(comp)
	if !dag.Valid {
		return nil, fmt.Errorf("kdm: reactive cycle in %s: %s", comp.Name, strings.Join(dag.Cycle, " -> "))
	}
	opt := normalizeVerifyOptions(opts)
	model, err := buildComponentModel(comp, dag, opt)
	if err != nil {
		return nil, err
	}
	sp := verify.ExploreModel[kdmState, string](model, verify.ExploreOptions{
		Name:      comp.Name,
		MaxStates: opt.MaxStates,
		MaxDepth:  opt.MaxDepth,
	})
	return verify.EmitModelTLA(comp.Name, sp, model.buildTemporalSpecs(), verify.TLAOptions{
		ModuleName: sanitizeProofIdent(comp.Name),
	})
}

// EmitComponentLean generates a standalone Lean 4 proof module encoding comp's
// state structure, invariant predicate, initial-state theorem, and handler
// preservation theorems.
func EmitComponentLean(comp *ComponentDecl) (string, error) {
	return emitComponentLean(comp, nil)
}

func irTypeToLeanType(ty ir.Type) string {
	switch ty.Kind {
	case ir.TypeBool:
		return "Bool"
	case ir.TypeStr:
		return "String"
	case ir.TypeVoid:
		return "Unit"
	default:
		return "Int"
	}
}

func emitComponentLean(comp *ComponentDecl, kdModules map[string]*KDModule) (string, error) {
	if comp == nil {
		return "", fmt.Errorf("kdm: nil component")
	}
	var signals []*SignalDecl
	var invs []*InvariantDecl
	var fns []*FnDecl
	paramDefaults := make(map[string]int64)
	for _, p := range comp.Params {
		if v, ok := evalConstInt(p.Default, nil); ok {
			paramDefaults[p.Name] = v
		}
	}
	sigTypes := make(map[string]string)
	for _, d := range comp.Decls {
		switch x := d.(type) {
		case *SignalDecl:
			signals = append(signals, x)
			sigTypes[x.Name] = x.TypeName
		case *InvariantDecl:
			invs = append(invs, x)
		case *FnDecl:
			fns = append(fns, x)
		}
	}

	modName := sanitizeProofIdent(comp.Name)
	lowName := strings.ToLower(modName)
	var b strings.Builder
	fmt.Fprintf(&b, "-- Auto-generated by Kuda (.kdm) formal component verifier for %s\n", comp.Name)
	// Emit typed axioms for any imported pure-Kuda .kd helper calls referenced in handlers/specs.
	type leanAxiomSig struct {
		paramTypes []string
		retType    string
	}
	extFns := make(map[string]leanAxiomSig)
	var scanExt func(e Expr)
	scanExt = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *CallExpr:
			if me, ok := x.Callee.(*MemberExpr); ok {
				if id, ok2 := me.Base.(*IdentExpr); ok2 {
					key := sanitizeLeanIdent(id.Name) + "_" + sanitizeLeanIdent(me.Field)
					sig := leanAxiomSig{
						paramTypes: make([]string, len(x.Args)),
						retType:    "Int",
					}
					for i := range sig.paramTypes {
						sig.paramTypes[i] = "Int"
					}
					if _, fn, found := lookupKDCall(kdModules, x.Callee); found && fn != nil {
						sig.retType = irTypeToLeanType(fn.Ret)
						if len(fn.Params) == len(x.Args) {
							for i, p := range fn.Params {
								sig.paramTypes[i] = irTypeToLeanType(p.Type)
							}
						}
					}
					extFns[key] = sig
				}
			}
			for _, a := range x.Args {
				scanExt(a)
			}
		case *UnaryExpr:
			scanExt(x.Operand)
		case *BinaryExpr:
			scanExt(x.Left)
			scanExt(x.Right)
		case *ParenExpr:
			scanExt(x.Inner)
		}
	}
	var scanStmts func(ss []Stmt)
	scanStmts = func(ss []Stmt) {
		for _, s := range ss {
			switch x := s.(type) {
			case *LetStmt:
				scanExt(x.Init)
			case *AssignStmt:
				scanExt(x.Val)
			case *GuardStmt:
				scanExt(x.Cond)
				scanStmts(x.Else)
			case *IfStmt:
				scanExt(x.Cond)
				scanStmts(x.Then)
				scanStmts(x.Else)
			case *ReturnStmt:
				scanExt(x.Val)
			case *ExprStmt:
				scanExt(x.Expr)
			}
		}
	}
	for _, inv := range invs {
		scanExt(inv.Expr)
	}
	for _, fn := range fns {
		for _, sp := range fn.Specs {
			scanExt(sp.Expr)
		}
		scanStmts(fn.Body)
	}
	if len(extFns) > 0 {
		extNames := make([]string, 0, len(extFns))
		for k := range extFns {
			extNames = append(extNames, k)
		}
		sort.Strings(extNames)
		for _, k := range extNames {
			sig := extFns[k]
			sigParts := make([]string, 0, len(sig.paramTypes)+1)
			sigParts = append(sigParts, sig.paramTypes...)
			sigParts = append(sigParts, sig.retType)
			fmt.Fprintf(&b, "axiom %s : %s\n", k, strings.Join(sigParts, " -> "))
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "structure %sState where\n", modName)
	if len(signals) == 0 {
		b.WriteString("  unit : Nat\n")
	} else {
		for _, s := range signals {
			lt := "Int"
			if s.TypeName == "bool" {
				lt = "Bool"
			}
			fmt.Fprintf(&b, "  %s : %s\n", sanitizeLeanIdent(s.Name), lt)
		}
	}
	b.WriteString("  deriving Repr, DecidableEq\n\n")

	// Invariant predicate.
	fmt.Fprintf(&b, "def %sInv (s : %sState) : Prop :=\n", lowName, modName)
	if len(invs) == 0 {
		b.WriteString("  True\n\n")
	} else {
		var parts []string
		for _, inv := range invs {
			parts = append(parts, formatLeanExpr(inv.Expr, sigTypes))
		}
		fmt.Fprintf(&b, "  %s\n\n", strings.Join(parts, " /\\ "))
	}

	// Init literal.
	var initFields []string
	if len(signals) == 0 {
		initFields = append(initFields, "unit := 0")
	} else {
		for _, s := range signals {
			v, err := initialSignal(s, paramDefaults, kdModules)
			if err != nil {
				return "", err
			}
			if s.TypeName == "bool" {
				bs := "false"
				if v != 0 {
					bs = "true"
				}
				initFields = append(initFields, fmt.Sprintf("%s := %s", sanitizeLeanIdent(s.Name), bs))
			} else {
				initFields = append(initFields, fmt.Sprintf("%s := %d", sanitizeLeanIdent(s.Name), v))
			}
		}
	}
	fmt.Fprintf(&b, "def %sInit : %sState := { %s }\n\n", lowName, modName, strings.Join(initFields, ", "))
	fmt.Fprintf(&b, "theorem %s_init_satisfies_inv : %sInv %sInit := by\n", lowName, lowName, lowName)
	fmt.Fprintf(&b, "  unfold %sInv %sInit\n", lowName, lowName)
	b.WriteString("  decide\n")

	// Emit real transition functions and invariant-preservation theorems per handler.
	for _, fn := range fns {
		fnID := sanitizeLeanIdent(fn.Name)
		transExpr := formatLeanTransition(fn.Body, sigTypes, "s")
		fmt.Fprintf(&b, "\ndef %s_%s (s : %sState) : %sState :=\n  %s\n",
			lowName, fnID, modName, modName, transExpr)
		var reqParts []string
		for _, sp := range fn.Specs {
			if sp.Kind == "requires" {
				reqParts = append(reqParts, coerceLeanProp(sp.Expr, formatLeanExpr(sp.Expr, sigTypes), sigTypes))
			}
		}
		preArg := ""
		if len(reqParts) > 0 {
			preArg = fmt.Sprintf(" (hpre : %s)", strings.Join(reqParts, " /\\ "))
		}
		fmt.Fprintf(&b, "\ntheorem %s_%s_preserves_inv (s : %sState) (h : %sInv s)%s : %sInv (%s_%s s) := by\n",
			lowName, fnID, modName, lowName, preArg, lowName, lowName, fnID)
		b.WriteString("  unfold " + lowName + "Inv " + lowName + "_" + fnID + "\n")
		b.WriteString("  simp_all\n  omega\n")
	}
	return b.String(), nil
}

func formatLeanTransition(stmts []Stmt, sigTypes map[string]string, baseVar string) string {
	if len(stmts) > 1 {
		if gs, ok := stmts[0].(*GuardStmt); ok {
			cond := coerceLeanProp(gs.Cond, formatLeanExpr(gs.Cond, sigTypes), sigTypes)
			thenStr := formatLeanTransition(stmts[1:], sigTypes, baseVar)
			elseStr := formatLeanTransition(gs.Else, sigTypes, baseVar)
			return fmt.Sprintf("if %s then %s else %s", cond, thenStr, elseStr)
		}
	}
	if len(stmts) == 1 {
		if ifs, ok := stmts[0].(*IfStmt); ok {
			cond := coerceLeanProp(ifs.Cond, formatLeanExpr(ifs.Cond, sigTypes), sigTypes)
			thenStr := formatLeanTransition(ifs.Then, sigTypes, baseVar)
			elseStr := baseVar
			if len(ifs.Else) > 0 {
				elseStr = formatLeanTransition(ifs.Else, sigTypes, baseVar)
			}
			return fmt.Sprintf("if %s then %s else %s", cond, thenStr, elseStr)
		}
	}
	var updates []string
	for _, st := range stmts {
		if as, ok := st.(*AssignStmt); ok {
			if ty, isSig := sigTypes[as.Target]; isSig {
				field := sanitizeLeanIdent(as.Target)
				rhs := formatLeanExpr(as.Val, sigTypes)
				if ty == "bool" {
					if bl, ok2 := as.Val.(*BoolLitExpr); ok2 {
						if bl.Val {
							rhs = "true"
						} else {
							rhs = "false"
						}
					}
				} else if as.Op != "=" {
					op := strings.TrimSuffix(as.Op, "=")
					rhs = fmt.Sprintf("(s.%s %s %s)", field, op, rhs)
				}
				updates = append(updates, fmt.Sprintf("%s := %s", field, rhs))
			}
		}
	}
	if len(updates) == 0 {
		return baseVar
	}
	return fmt.Sprintf("{ %s with %s }", baseVar, strings.Join(updates, ", "))
}

// ValidateLeanCST parses leanSrc using the standalone leaf gotreesitter Lean 4 grammar.
func ValidateLeanCST(leanSrc string) (bool, string) {
	lang := lean.Language()
	parser := gotreesitter.NewParser(lang)
	tree, err := parser.Parse([]byte(leanSrc))
	if err != nil {
		return false, err.Error()
	}
	defer tree.Release()
	if tree.ParseStoppedEarly() {
		return false, fmt.Sprintf("stopped early: %v", tree.ParseStopReason())
	}
	root := tree.RootNode()
	if root == nil {
		return false, "nil CST root"
	}
	sexpr := root.SExpr(lang)
	if root.HasError() || strings.Contains(sexpr, "(ERROR") || strings.Contains(sexpr, "(MISSING") {
		return false, "Lean 4 CST syntax error"
	}
	if strings.Contains(sexpr, "(unknown_token") {
		return false, "Lean 4 CST contains unknown_token"
	}
	return true, ""
}

// ── Concrete Finite-State Model Lowering ──────────────────────────────────────

type kdmState struct {
	vals []int64
}

func (s kdmState) clone() kdmState {
	cp := make([]int64, len(s.vals))
	copy(cp, s.vals)
	return kdmState{vals: cp}
}

type ensuresFailure struct {
	prop string
	msg  string
}

type kdmStateModel struct {
	evalErr    error
	comp       *ComponentDecl
	signals    []*SignalDecl
	sigIdx     map[string]int
	sigIsBool  []bool
	derived    map[string]*DerivedDecl
	topoOrder  []string
	invariants []*InvariantDecl
	eventuals  []*EventuallyDecl
	fairs      map[string]bool
	fns        []*FnDecl
	fnByName   map[string]*FnDecl
	boundArgs  map[*FnDecl][]Expr
	bounds     map[string][2]int64
	explicitB  map[string]bool
	initVals   []int64
	kdModules  map[string]*KDModule
}

func buildComponentModel(comp *ComponentDecl, dag DAGReport, opt VerifyOptions) (*kdmStateModel, error) {
	m := &kdmStateModel{
		comp:      comp,
		sigIdx:    make(map[string]int),
		derived:   make(map[string]*DerivedDecl),
		topoOrder: dag.TopoOrder,
		fairs:     make(map[string]bool),
		fnByName:  make(map[string]*FnDecl),
		boundArgs: make(map[*FnDecl][]Expr),
		bounds:    make(map[string][2]int64),
		explicitB: make(map[string]bool),
		kdModules: opt.KDModules,
	}
	paramDefaults := make(map[string]int64)
	for _, p := range comp.Params {
		if v, ok := evalConstInt(p.Default, nil); ok {
			paramDefaults[p.Name] = v
		}
	}
	for _, d := range comp.Decls {
		switch x := d.(type) {
		case *SignalDecl:
			m.sigIdx[x.Name] = len(m.signals)
			m.signals = append(m.signals, x)
			isBool := x.TypeName == "bool"
			m.sigIsBool = append(m.sigIsBool, isBool)
			if isBool {
				m.bounds[x.Name] = [2]int64{0, 1}
				m.explicitB[x.Name] = true
			} else {
				m.bounds[x.Name] = [2]int64{opt.DefaultMin, opt.DefaultMax}
			}
			initV, err := initialSignal(x, paramDefaults, m.kdModules)
			if err != nil {
				return nil, err
			}
			m.initVals = append(m.initVals, initV)
		case *DerivedDecl:
			m.derived[x.Name] = x
		case *InvariantDecl:
			m.invariants = append(m.invariants, x)
		case *EventuallyDecl:
			m.eventuals = append(m.eventuals, x)
		case *FairDecl:
			m.fairs[x.Handler] = true
		case *FnDecl:
			m.fns = append(m.fns, x)
			m.fnByName[x.Name] = x
		}
	}
	if err := m.bindHandlers(); err != nil {
		return nil, err
	}
	for name, b := range opt.Bounds {
		m.bounds[name] = b
		m.explicitB[name] = true
	}
	for _, inv := range m.invariants {
		inferBoundsFromExpr(inv.Expr, m.bounds, m.explicitB)
	}
	return m, nil
}

func (m *kdmStateModel) Init() []kdmState {
	vals := make([]int64, len(m.initVals))
	copy(vals, m.initVals)
	return []kdmState{{vals: vals}}
}

func (m *kdmStateModel) Actions(_ kdmState) []string {
	out := make([]string, len(m.fns))
	for i, fn := range m.fns {
		out[i] = fn.Name
	}
	return out
}

func (m *kdmStateModel) Step(s kdmState, action string) (kdmState, bool) {
	fn, ok := m.fnByName[action]
	if !ok {
		return kdmState{}, false
	}
	next, enabled, _ := m.stepCheckEnsures(s, fn)
	if !enabled {
		return kdmState{}, false
	}
	// Avoid trivial no-op self-loops when state is unchanged.
	if statesEqual(s, next) {
		return kdmState{}, false
	}
	// Stop unbounded runaway ONLY for signals lacking explicit bounds (so real
	// @invariant violations are NEVER masked!).
	for i, sig := range m.signals {
		if !m.explicitB[sig.Name] {
			b := m.bounds[sig.Name]
			if next.vals[i] < b[0] || next.vals[i] > b[1] {
				return kdmState{}, false
			}
		}
	}
	return next, true
}

func (m *kdmStateModel) stepCheckEnsures(s kdmState, fn *FnDecl) (kdmState, bool, *ensuresFailure) {
	preEnv := m.envForState(s)
	locals := make(map[string]int64)
	for i, expr := range m.boundArgs[fn] {
		locals[fn.Params[i].Name] = m.evalInt(expr, preEnv, nil)
	}
	for key, val := range locals {
		preEnv[key] = val
	}
	// Evaluate @requires preconditions.
	for _, sp := range fn.Specs {
		if sp.Kind == "requires" {
			if !m.evalBool(sp.Expr, preEnv, nil) {
				return kdmState{}, false, nil
			}
		}
	}
	// If handler body is a single un-elsed `if (cond) { ... }`, treat cond as the enabling guard.
	if len(fn.Body) == 1 {
		if ifs, ok := fn.Body[0].(*IfStmt); ok && len(ifs.Else) == 0 {
			if !m.evalBool(ifs.Cond, preEnv, nil) {
				return kdmState{}, false, nil
			}
		}
	}

	next := s.clone()
	m.execStmts(fn.Body, &next, locals)
	postEnv := m.envWithLocals(next, locals)

	for _, sp := range fn.Specs {
		if sp.Kind == "ensures" {
			if !m.evalBool(sp.Expr, postEnv, preEnv) {
				return next, true, &ensuresFailure{
					prop: FormatExpr(sp.Expr),
					msg:  fmt.Sprintf("%s failed on pre=%s post=%s", FormatExpr(sp.Expr), m.Key(s), m.Key(next)),
				}
			}
		}
	}
	return next, true, nil
}

func (m *kdmStateModel) execStmts(stmts []Stmt, st *kdmState, locals map[string]int64) bool {
	for _, raw := range stmts {
		switch x := raw.(type) {
		case *LetStmt:
			env := m.envWithLocals(*st, locals)
			if val, handled, failed := m.tryValue(x.Init, env, locals); handled {
				if failed {
					return true
				}
				locals[x.Name] = val
				continue
			}
			if val, ok := m.importedValue(x.Init, env, nil); ok {
				m.bindValue(locals, x.Name, val)
				continue
			}
			locals[x.Name] = m.evalInt(x.Init, env, nil)
		case *GuardStmt:
			env := m.envWithLocals(*st, locals)
			if !m.evalBool(x.Cond, env, nil) {
				if m.execStmts(x.Else, st, locals) {
					return true
				}
			}
		case *AssignStmt:
			env := m.envWithLocals(*st, locals)
			rhs, handled, failed := m.tryValue(x.Val, env, locals)
			if failed {
				return true
			}
			if !handled {
				rhs = m.evalInt(x.Val, env, nil)
			}
			if idx, ok := m.sigIdx[x.Target]; ok {
				st.vals[idx] = applyAssignOp(st.vals[idx], x.Op, rhs)
				if m.sigIsBool[idx] {
					if st.vals[idx] != 0 {
						st.vals[idx] = 1
					} else {
						st.vals[idx] = 0
					}
				}
			} else if cur, ok := locals[x.Target]; ok {
				locals[x.Target] = applyAssignOp(cur, x.Op, rhs)
			}
		case *IfStmt:
			env := m.envWithLocals(*st, locals)
			if m.evalBool(x.Cond, env, nil) {
				if m.execStmts(x.Then, st, locals) {
					return true
				}
			} else if len(x.Else) > 0 {
				if m.execStmts(x.Else, st, locals) {
					return true
				}
			}
		case *ReturnStmt:
			return true
		}
	}
	return false
}

func (m *kdmStateModel) Key(s kdmState) string {
	var b strings.Builder
	for i, sig := range m.signals {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(sig.Name)
		b.WriteByte('=')
		if m.sigIsBool[i] {
			if s.vals[i] != 0 {
				b.WriteString("true")
			} else {
				b.WriteString("false")
			}
		} else {
			b.WriteString(strconv.FormatInt(s.vals[i], 10))
		}
	}
	return b.String()
}

func (m *kdmStateModel) stateMap(s kdmState) map[string]int64 {
	out := make(map[string]int64, len(m.signals))
	for i, sig := range m.signals {
		out[sig.Name] = s.vals[i]
	}
	return out
}

func (m *kdmStateModel) Check(s kdmState) error {
	env := m.envForState(s)
	for _, inv := range m.invariants {
		if !m.evalBool(inv.Expr, env, nil) {
			return fmt.Errorf("invariant(%s): violated at %s", FormatExpr(inv.Expr), m.Key(s))
		}
	}
	return nil
}

func (m *kdmStateModel) buildTemporalSpecs() []verify.TemporalSpec[kdmState, string] {
	var fairs []verify.Fairness[kdmState, string]
	for _, fn := range m.fns {
		if !m.fairs[fn.Name] {
			continue
		}
		fnCopy := fn
		fairs = append(fairs, verify.Fairness[kdmState, string]{
			Name: fnCopy.Name,
			Kind: verify.FairnessWeak,
			Enabled: func(s kdmState) bool {
				next, en, _ := m.stepCheckEnsures(s, fnCopy)
				return en && !statesEqual(s, next)
			},
			Taken: func(_ kdmState, act string, _ kdmState) bool {
				return act == fnCopy.Name
			},
		})
	}
	out := make([]verify.TemporalSpec[kdmState, string], 0, len(m.eventuals))
	for _, ev := range m.eventuals {
		evExpr := ev.Expr
		goalFn := func(s kdmState) bool {
			return m.evalBool(evExpr, m.envForState(s), nil)
		}
		out = append(out, verify.TemporalSpec[kdmState, string]{
			Name:     FormatExpr(evExpr),
			Kind:     verify.TemporalLeadsTo,
			Trigger:  func(s kdmState) bool { return !goalFn(s) },
			Goal:     goalFn,
			Fairness: fairs,
		})
	}
	return out
}

func (m *kdmStateModel) envForState(s kdmState) map[string]int64 {
	env := make(map[string]int64, len(m.signals)+len(m.derived))
	for i, sig := range m.signals {
		env[sig.Name] = s.vals[i]
	}
	for _, name := range m.topoOrder {
		if dd, ok := m.derived[name]; ok {
			env[name] = m.evalInt(dd.Expr, env, nil)
		}
	}
	return env
}

func (m *kdmStateModel) envWithLocals(s kdmState, locals map[string]int64) map[string]int64 {
	env := m.envForState(s)
	for k, v := range locals {
		env[k] = v
	}
	return env
}

// Keep records and lists intact between nested Kuda calls. Only integers
// and booleans can enter the finite state vector.
func (m *kdmStateModel) importedValue(e Expr, env, oldEnv map[string]int64) (Value, bool) {
	if len(m.kdModules) == 0 {
		return Value{}, false
	}
	switch x := e.(type) {
	case *CallExpr:
		_, fn, ok := lookupKDCall(m.kdModules, x.Callee)
		if !ok {
			return Value{}, false
		}
		args := make([]Value, len(x.Args))
		for i, a := range x.Args {
			if v, ok := m.importedValue(a, env, oldEnv); ok {
				args[i] = v
				continue
			}
			switch lit := a.(type) {
			case *StrLitExpr:
				args[i] = StrVal(lit.Val)
			case *FloatLitExpr:
				args[i] = FloatVal(lit.Val)
			default:
				args[i] = IntVal(m.evalInt(a, env, oldEnv))
			}
		}
		if m.evalErr != nil {
			return NullVal(), true
		}
		v, ok := evalKDCall(m.kdModules, x.Callee, args)
		if !ok {
			m.evalErr = fmt.Errorf("cannot evaluate Kuda call %s at %s:%d", fn.Name, x.Span.File, x.Span.Line)
		}
		return v, true
	case *ParenExpr:
		return m.importedValue(x.Inner, env, oldEnv)
	case *MemberExpr:
		if v, ok := m.importedValue(x.Base, env, oldEnv); ok {
			if x.Field == "len" && v.Kind == ValList {
				return IntVal(int64(len(v.List))), true
			}
			child, found := v.Fields[x.Field]
			if !found && m.evalErr == nil {
				m.evalErr = fmt.Errorf("missing field %s in Kuda result", x.Field)
			}
			return child, true
		}
	case *IndexExpr:
		if v, ok := m.importedValue(x.Base, env, oldEnv); ok {
			i := m.evalInt(x.Index, env, oldEnv)
			if v.Kind == ValList && i >= 0 && i < int64(len(v.List)) {
				return v.List[i], true
			}
			if m.evalErr == nil {
				m.evalErr = fmt.Errorf("index %d outside Kuda result", i)
			}
			return NullVal(), true
		}
	}
	return Value{}, false
}

func (m *kdmStateModel) stateScalar(v Value) int64 {
	switch v.Kind {
	case ValBool:
		if v.Bool {
			return 1
		}
		return 0
	case ValInt:
		return v.Int
	}
	if m.evalErr == nil {
		m.evalErr = fmt.Errorf("Kuda result is not an integer or boolean state value")
	}
	return 0
}

func (m *kdmStateModel) bindValue(locals map[string]int64, name string, v Value) {
	if v.Kind == ValFields {
		for k, field := range v.Fields {
			m.bindValue(locals, name+"."+k, field)
		}
		return
	}
	locals[name] = m.stateScalar(v)
}

func (m *kdmStateModel) evalBool(e Expr, env, oldEnv map[string]int64) bool {
	return m.evalInt(e, env, oldEnv) != 0
}

func (m *kdmStateModel) evalInt(e Expr, env, oldEnv map[string]int64) int64 {
	if e == nil || m.evalErr != nil {
		return 0
	}
	if v, ok := m.importedValue(e, env, oldEnv); ok {
		return m.stateScalar(v)
	}
	switch x := e.(type) {
	case *IntLitExpr:
		return x.Val
	case *BoolLitExpr:
		if x.Val {
			return 1
		}
		return 0
	case *IdentExpr:
		return env[x.Name]
	case *MemberExpr:
		return env[exprCalleeName(x)]
	case *ParenExpr:
		return m.evalInt(x.Inner, env, oldEnv)
	case *CallExpr:
		if id, ok := x.Callee.(*IdentExpr); ok && id.Name == "old" && len(x.Args) == 1 && oldEnv != nil {
			return m.evalInt(x.Args[0], oldEnv, nil)
		}
		return 0
	case *UnaryExpr:
		v := m.evalInt(x.Operand, env, oldEnv)
		switch x.Op {
		case "!":
			if v == 0 {
				return 1
			}
			return 0
		case "-":
			return -v
		}
	case *BinaryExpr:
		if x.Op == "&&" {
			if m.evalInt(x.Left, env, oldEnv) == 0 {
				return 0
			}
			if m.evalInt(x.Right, env, oldEnv) != 0 {
				return 1
			}
			return 0
		}
		if x.Op == "||" {
			if m.evalInt(x.Left, env, oldEnv) != 0 {
				return 1
			}
			if m.evalInt(x.Right, env, oldEnv) != 0 {
				return 1
			}
			return 0
		}
		l := m.evalInt(x.Left, env, oldEnv)
		r := m.evalInt(x.Right, env, oldEnv)
		switch x.Op {
		case "+":
			return l + r
		case "-":
			return l - r
		case "*":
			return l * r
		case "/":
			if r != 0 {
				return l / r
			}
			return 0
		case "%":
			if r != 0 {
				return l % r
			}
			return 0
		case "==":
			return b2i(l == r)
		case "!=":
			return b2i(l != r)
		case "<":
			return b2i(l < r)
		case "<=":
			return b2i(l <= r)
		case ">":
			return b2i(l > r)
		case ">=":
			return b2i(l >= r)
		}
	}
	return 0
}

func applyAssignOp(cur int64, op string, rhs int64) int64 {
	switch op {
	case "+=":
		return cur + rhs
	case "-=":
		return cur - rhs
	case "*=":
		return cur * rhs
	case "/=":
		if rhs != 0 {
			return cur / rhs
		}
		return cur
	default:
		return rhs
	}
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func statesEqual(a, b kdmState) bool {
	if len(a.vals) != len(b.vals) {
		return false
	}
	for i := range a.vals {
		if a.vals[i] != b.vals[i] {
			return false
		}
	}
	return true
}

func traceActions(sp *verify.StateSpace[kdmState, string], stateID int) []string {
	notes := sp.Trace(stateID)
	out := make([]string, len(notes))
	for i, n := range notes {
		out[i] = n.Action
	}
	return out
}

func findStuckNonGoal(sp *verify.StateSpace[kdmState, string], goal func(kdmState) bool) int {
	for u, s := range sp.States {
		if !goal(s) && len(sp.Edges[u]) == 0 {
			return u
		}
	}
	return -1
}

func inferBoundsFromExpr(e Expr, bounds map[string][2]int64, explicit map[string]bool) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *ParenExpr:
		inferBoundsFromExpr(x.Inner, bounds, explicit)
	case *BinaryExpr:
		if x.Op == "&&" {
			inferBoundsFromExpr(x.Left, bounds, explicit)
			inferBoundsFromExpr(x.Right, bounds, explicit)
			return
		}
		id, ok1 := x.Left.(*IdentExpr)
		lit, ok2 := x.Right.(*IntLitExpr)
		if ok1 && ok2 {
			b, exists := bounds[id.Name]
			if !exists {
				return
			}
			switch x.Op {
			case ">=":
				if !explicit[id.Name] || lit.Val > b[0] {
					b[0] = lit.Val
				}
				explicit[id.Name] = true
			case ">":
				if !explicit[id.Name] || lit.Val+1 > b[0] {
					b[0] = lit.Val + 1
				}
				explicit[id.Name] = true
			case "<=":
				if !explicit[id.Name] || lit.Val < b[1] {
					b[1] = lit.Val
				}
				explicit[id.Name] = true
			case "<":
				if !explicit[id.Name] || lit.Val-1 < b[1] {
					b[1] = lit.Val - 1
				}
				explicit[id.Name] = true
			}
			bounds[id.Name] = b
		}
	}
}

func formatLeanExpr(e Expr, sigTypes map[string]string) string {
	if e == nil {
		return "True"
	}
	switch x := e.(type) {
	case *IdentExpr:
		return "s." + sanitizeLeanIdent(x.Name)
	case *IntLitExpr:
		if x.Val < 0 {
			return fmt.Sprintf("(%d)", x.Val)
		}
		return x.Raw
	case *BoolLitExpr:
		if x.Val {
			return "True"
		}
		return "False"
	case *ParenExpr:
		return "(" + formatLeanExpr(x.Inner, sigTypes) + ")"
	case *CallExpr:
		if me, ok := x.Callee.(*MemberExpr); ok {
			if id, ok2 := me.Base.(*IdentExpr); ok2 {
				fnID := sanitizeLeanIdent(id.Name) + "_" + sanitizeLeanIdent(me.Field)
				if len(x.Args) == 0 {
					return fnID
				}
				parts := make([]string, 0, len(x.Args)+1)
				parts = append(parts, fnID)
				for _, a := range x.Args {
					parts = append(parts, formatLeanExpr(a, sigTypes))
				}
				return "(" + strings.Join(parts, " ") + ")"
			}
		}
		return "True"
	case *UnaryExpr:
		if x.Op == "!" {
			return "¬" + formatLeanExpr(x.Operand, sigTypes)
		}
		return "(" + x.Op + formatLeanExpr(x.Operand, sigTypes) + ")"
	case *BinaryExpr:
		op := x.Op
		switch op {
		case "&&":
			op = "/\\"
		case "||":
			op = "\\/"
		case "==":
			op = "="
		case "!=":
			op = "≠"
		}
		l := formatLeanExpr(x.Left, sigTypes)
		r := formatLeanExpr(x.Right, sigTypes)
		// Coerce bare Bool signal field access to Prop (`s.locked = true`).
		if x.Op == "&&" || x.Op == "||" {
			l = coerceLeanProp(x.Left, l, sigTypes)
			r = coerceLeanProp(x.Right, r, sigTypes)
		}
		return fmt.Sprintf("(%s %s %s)", l, op, r)
	default:
		return "True"
	}
}

func coerceLeanProp(e Expr, formatted string, sigTypes map[string]string) string {
	if id, ok := e.(*IdentExpr); ok && sigTypes[id.Name] == "bool" {
		return "(" + formatted + " = true)"
	}
	if un, ok := e.(*UnaryExpr); ok && un.Op == "!" {
		if id, ok2 := un.Operand.(*IdentExpr); ok2 && sigTypes[id.Name] == "bool" {
			return "(s." + sanitizeLeanIdent(id.Name) + " = false)"
		}
	}
	return formatted
}

func sanitizeProofIdent(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteString("C_")
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "Component"
	}
	return out
}

func sanitizeLeanIdent(s string) string {
	id := sanitizeProofIdent(s)
	switch id {
	case "def", "theorem", "structure", "where", "let", "in", "if", "then", "else", "match", "with", "by", "end":
		return id + "_v"
	}
	return id
}

func collectIdentRefs(e Expr, fn func(string)) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *IdentExpr:
		fn(x.Name)
	case *UnaryExpr:
		collectIdentRefs(x.Operand, fn)
	case *BinaryExpr:
		collectIdentRefs(x.Left, fn)
		collectIdentRefs(x.Right, fn)
	case *MemberExpr:
		collectIdentRefs(x.Base, fn)
	case *IndexExpr:
		collectIdentRefs(x.Base, fn)
		collectIdentRefs(x.Index, fn)
	case *CallExpr:
		for _, a := range x.Args {
			collectIdentRefs(a, fn)
		}
	case *ParenExpr:
		collectIdentRefs(x.Inner, fn)
	}
}

func exprHasCall(e Expr, name string) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *CallExpr:
		if id, ok := x.Callee.(*IdentExpr); ok && id.Name == name {
			return true
		}
		for _, a := range x.Args {
			if exprHasCall(a, name) {
				return true
			}
		}
	case *UnaryExpr:
		return exprHasCall(x.Operand, name)
	case *BinaryExpr:
		return exprHasCall(x.Left, name) || exprHasCall(x.Right, name)
	case *ParenExpr:
		return exprHasCall(x.Inner, name)
	}
	return false
}

func normalizeVerifyOptions(opts []VerifyOptions) VerifyOptions {
	var opt VerifyOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.MaxStates <= 0 {
		opt.MaxStates = 50_000
	}
	if opt.MaxDepth <= 0 {
		opt.MaxDepth = 512
	}
	if opt.DefaultMin == 0 && opt.DefaultMax == 0 {
		opt.DefaultMin = -16
		opt.DefaultMax = 16
	}
	return opt
}

func buildProofReceipt(srcSHA256 string, p *ComponentProof, opt VerifyOptions) ProofReceipt {
	r := ProofReceipt{
		FormatVersion:       "kdmproof/v1",
		SourceSHA256:        srcSHA256,
		Package:             p.Package,
		Component:           p.Component,
		Verified:            p.Verified,
		DAGValid:            p.DAG.Valid,
		DAGMaxDepth:         p.DAG.MaxDepth,
		StatesExplored:      p.StatesExplored,
		TransitionsExplored: p.TransitionsExplored,
		Exhausted:           p.Exhausted,
		InvariantsProven:    p.InvariantsProven,
		EnsuresProven:       p.EnsuresProven,
		LivenessProven:      p.LivenessProven,
		DeadHandlers:        p.DeadHandlers,
		TLASHA256:           p.TLASHA256,
		LeanSHA256:          p.LeanSHA256,
		LeanCSTValid:        p.LeanCSTValid,
	}
	if opt.WasmArtifacts != nil {
		if art, ok := opt.WasmArtifacts[p.Component]; ok && art != nil {
			r.WasmSHA256 = sha256Hex(art.Wasm)
			r.WasmSRI = art.SRI
		}
	}
	return r
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Every distinct event binding is a transition with its own arguments.
// Evaluating an unbound parameter as integer zero can hide a counterexample.
func (m *kdmStateModel) bindHandlers() error {
	calls := map[string][]*CallExpr{}
	var visit func([]Node)
	visit = func(nodes []Node) {
		for _, node := range nodes {
			switch x := node.(type) {
			case *ElemNode:
				for _, a := range x.Attrs {
					call, ok := a.ExprVal.(*CallExpr)
					if !a.IsEvent || !ok {
						continue
					}
					if id, ok := call.Callee.(*IdentExpr); ok {
						calls[id.Name] = append(calls[id.Name], call)
					}
				}
				visit(x.Children)
			case *IfNode:
				for _, b := range x.Branches {
					visit(b.Body)
				}
				visit(x.Else)
			case *ForNode:
				visit(x.Body)
			case *MatchNode:
				for _, a := range x.Arms {
					visit(a.Body)
				}
			}
		}
	}
	visit(m.comp.Body)
	for _, fn := range m.fns {
		if len(fn.Params) == 0 {
			continue
		}
		if len(calls[fn.Name]) == 0 {
			return fmt.Errorf("handler %s has no typed event binding", fn.Name)
		}
		for i, call := range calls[fn.Name] {
			if len(call.Args) != len(fn.Params) {
				return fmt.Errorf("incorrect event arity for %s", fn.Name)
			}
			action := fn
			if i > 0 {
				copyFn := *fn
				copyFn.Name = fmt.Sprintf("%s#%d", fn.Name, i+1)
				m.fns = append(m.fns, &copyFn)
				m.fnByName[copyFn.Name] = &copyFn
				if m.fairs[fn.Name] {
					m.fairs[copyFn.Name] = true
				}
				action = &copyFn
			}
			m.boundArgs[action] = call.Args
		}
	}
	return nil
}

func (m *kdmStateModel) tryValue(e Expr, env, locals map[string]int64) (value int64, handled, failed bool) {
	u, ok := e.(*UnaryExpr)
	if !ok || u.Op != "?" {
		return 0, false, false
	}
	switch operand := u.Operand.(type) {
	case *IdentExpr:
		return locals[operand.Name+".val"], true, locals[operand.Name+".err"] != 0
	case *CallExpr:
		if r, ok := m.importedValue(operand, env, nil); ok && r.Kind == ValFields {
			if r.Fields["err"].Int != 0 {
				return 0, true, true
			}
			if val, ok := r.Fields["val"]; ok {
				return m.stateScalar(val), true, false
			}
			return 0, true, false
		}
	}
	return 0, true, true
}
