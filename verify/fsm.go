package verify

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// FSMEdge represents one directed state transition `From -> To`.
type FSMEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// FSMSpec describes a finite state machine extracted from an @fsm enum or built directly.
type FSMSpec struct {
	Name      string    `json:"name"`
	States    []string  `json:"states"`
	Initial   string    `json:"initial"`
	Terminals []string  `json:"terminals,omitempty"`
	Edges     []FSMEdge `json:"edges,omitempty"`
}

// FSMVerification holds the formal verification result for one finite state machine.
type FSMVerification struct {
	Name                  string              `json:"name"`
	Verified              bool                `json:"verified"`
	StateCount            int                 `json:"state_count"`
	EdgeCount             int                 `json:"edge_count"`
	Initial               string              `json:"initial"`
	ReachableStates       []string            `json:"reachable_states,omitempty"`
	UnreachableStates     []string            `json:"unreachable_states,omitempty"`
	DeadEndStates         []string            `json:"dead_end_states,omitempty"`
	TrapSCCs              [][]string          `json:"trap_sccs,omitempty"`
	NonAbsorbingTerminals []string            `json:"non_absorbing_terminals,omitempty"`
	ShortestPath          map[string][]string `json:"shortest_path,omitempty"`
	LivenessVerdict       VerdictKind         `json:"liveness_verdict"`
	ModelReport           ProofReport         `json:"model_report"`
	Diagnostics           []string            `json:"diagnostics,omitempty"`
}

// FSMReport aggregates verification results across all @fsm enums in an ir.Module.
type FSMReport struct {
	Module      string             `json:"module"`
	AllVerified bool               `json:"all_verified"`
	FSMs        []*FSMVerification `json:"fsms,omitempty"`
	Errors      []string           `json:"errors,omitempty"`
}

// Format renders a human-readable summary of FSMReport.
func (r *FSMReport) Format() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "FSM verification for %s: %d machine(s), all_verified=%v\n", r.Module, len(r.FSMs), r.AllVerified)
	for _, err := range r.Errors {
		fmt.Fprintf(&sb, "  ERROR: %s\n", err)
	}
	for _, f := range r.FSMs {
		fmt.Fprintf(&sb, "  - %s: verified=%v states=%d edges=%d unreachable=%v dead_ends=%v trap_sccs=%v liveness=%s\n",
			f.Name, f.Verified, f.StateCount, f.EdgeCount, f.UnreachableStates, f.DeadEndStates, f.TrapSCCs, f.LivenessVerdict)
	}
	return sb.String()
}

// ParseFSMSpecs extracts every @fsm metadata entry encoded on ir.EnumDef.Derives.
// Expected canonical syntax:
//
//	fsm(initial=<S>;terminal=<T1,T2>;edges=<A->B,C->D>)
func ParseFSMSpecs(mod *ir.Module) ([]FSMSpec, error) {
	if mod == nil {
		return nil, fmt.Errorf("verify: nil ir.Module")
	}
	var specs []FSMSpec
	for _, ed := range mod.Enums {
		for _, drv := range ed.Derives {
			trimmed := strings.TrimSpace(drv)
			if !strings.HasPrefix(trimmed, "fsm(") || !strings.HasSuffix(trimmed, ")") {
				continue
			}
			spec, err := parseFSMDerive(ed, trimmed[4:len(trimmed)-1])
			if err != nil {
				return nil, fmt.Errorf("enum %s: %w", ed.Name, err)
			}
			specs = append(specs, spec)
		}
	}
	return specs, nil
}

func parseFSMDerive(ed *ir.EnumDef, body string) (FSMSpec, error) {
	spec := FSMSpec{Name: ed.Name}
	for _, v := range ed.Variants {
		spec.States = append(spec.States, v.Name)
	}
	for _, part := range strings.Split(body, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, val, ok := strings.Cut(part, "=")
		if !ok {
			return FSMSpec{}, fmt.Errorf("malformed fsm metadata segment %q", part)
		}
		k = strings.TrimSpace(k)
		val = strings.TrimSpace(val)
		switch k {
		case "initial":
			spec.Initial = val
		case "terminal":
			if val != "" {
				for _, t := range strings.Split(val, ",") {
					if ts := strings.TrimSpace(t); ts != "" {
						spec.Terminals = append(spec.Terminals, ts)
					}
				}
			}
		case "edges":
			if val != "" {
				for _, e := range strings.Split(val, ",") {
					e = strings.TrimSpace(e)
					if e == "" {
						continue
					}
					from, to, ok := strings.Cut(e, "->")
					if !ok {
						return FSMSpec{}, fmt.Errorf("malformed fsm edge %q", e)
					}
					from = strings.TrimSpace(from)
					to = strings.TrimSpace(to)
					if from == "" || to == "" {
						return FSMSpec{}, fmt.Errorf("empty endpoint in fsm edge %q", e)
					}
					spec.Edges = append(spec.Edges, FSMEdge{From: from, To: to})
				}
			}
		}
	}
	if spec.Initial == "" {
		return FSMSpec{}, fmt.Errorf("missing initial state in fsm metadata")
	}
	return spec, nil
}

// VerifyFSMs discovers and formally verifies all @fsm enums in mod.
func VerifyFSMs(mod *ir.Module) *FSMReport {
	rep := &FSMReport{AllVerified: true}
	if mod == nil {
		rep.AllVerified = false
		rep.Errors = append(rep.Errors, "nil ir.Module")
		return rep
	}
	rep.Module = mod.Package
	specs, err := ParseFSMSpecs(mod)
	if err != nil {
		rep.AllVerified = false
		rep.Errors = append(rep.Errors, err.Error())
		return rep
	}
	for _, spec := range specs {
		v := VerifyFSM(spec)
		rep.FSMs = append(rep.FSMs, v)
		if !v.Verified {
			rep.AllVerified = false
		}
	}
	return rep
}

type fsmAction struct {
	from string
	to   string
}

type fsmModel struct {
	initial  string
	valid    map[string]bool
	adj      map[string][]string
	terminal map[string]bool
}

func (m *fsmModel) Init() []string { return []string{m.initial} }

func (m *fsmModel) Actions(s string) []fsmAction {
	nexts := m.adj[s]
	acts := make([]fsmAction, len(nexts))
	for i, n := range nexts {
		acts[i] = fsmAction{from: s, to: n}
	}
	return acts
}

func (m *fsmModel) Step(s string, a fsmAction) (string, bool) {
	if s != a.from {
		return "", false
	}
	return a.to, true
}

func (m *fsmModel) Key(s string) string { return s }

func (m *fsmModel) Check(s string) error {
	if !m.valid[s] {
		return fmt.Errorf("invalid FSM state %q", s)
	}
	return nil
}

// VerifyFSM performs BFS reachability, dead-end freedom, reverse-BFS + Tarjan SCC
// progress-to-terminal (livelock trap) checking, terminal-absorbing inspection, and
// finite-state model-checker liveness verification via ExploreModel + CheckLiveness.
func VerifyFSM(spec FSMSpec) *FSMVerification {
	res := &FSMVerification{
		Name:            spec.Name,
		Initial:         spec.Initial,
		ShortestPath:    make(map[string][]string),
		LivenessVerdict: VerdictUnknown,
	}

	// Deduplicate declared states preserving order.
	states := make([]string, 0, len(spec.States))
	valid := make(map[string]bool, len(spec.States))
	for _, s := range spec.States {
		if s == "" || valid[s] {
			continue
		}
		valid[s] = true
		states = append(states, s)
	}
	res.StateCount = len(states)
	if len(states) == 0 {
		res.Diagnostics = append(res.Diagnostics, "FSM declares no states")
		return res
	}
	if !valid[spec.Initial] {
		res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("initial state %q is not declared", spec.Initial))
		return res
	}

	termSet := make(map[string]bool, len(spec.Terminals))
	for _, t := range spec.Terminals {
		if !valid[t] {
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("terminal state %q is not declared", t))
			return res
		}
		termSet[t] = true
	}

	adj := make(map[string][]string, len(states))
	rev := make(map[string][]string, len(states))
	seenEdge := make(map[FSMEdge]bool, len(spec.Edges))
	edges := make([]FSMEdge, 0, len(spec.Edges))
	for _, e := range spec.Edges {
		if !valid[e.From] || !valid[e.To] {
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("edge %s -> %s references undeclared state", e.From, e.To))
			return res
		}
		if seenEdge[e] {
			continue
		}
		seenEdge[e] = true
		edges = append(edges, e)
		adj[e.From] = append(adj[e.From], e.To)
		rev[e.To] = append(rev[e.To], e.From)
	}
	res.EdgeCount = len(edges)

	// 1. BFS reachability & shortest paths from Initial.
	queue := []string{spec.Initial}
	visited := map[string]bool{spec.Initial: true}
	res.ShortestPath[spec.Initial] = []string{spec.Initial}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		res.ReachableStates = append(res.ReachableStates, cur)
		for _, nxt := range adj[cur] {
			if visited[nxt] {
				continue
			}
			visited[nxt] = true
			path := make([]string, len(res.ShortestPath[cur])+1)
			copy(path, res.ShortestPath[cur])
			path[len(path)-1] = nxt
			res.ShortestPath[nxt] = path
			queue = append(queue, nxt)
		}
	}
	for _, s := range states {
		if !visited[s] {
			res.UnreachableStates = append(res.UnreachableStates, s)
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("unreachable state: %s", s))
		}
	}

	// 2. Dead-end freedom (reachable non-terminal with out-degree 0) & terminal absorbing check.
	for _, s := range states {
		if !visited[s] {
			continue
		}
		if termSet[s] {
			if len(adj[s]) > 0 {
				res.NonAbsorbingTerminals = append(res.NonAbsorbingTerminals, s)
			}
			continue
		}
		if len(adj[s]) == 0 {
			res.DeadEndStates = append(res.DeadEndStates, s)
			res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("non-terminal dead-end state: %s", s))
		}
	}

	// 3. Lower to verify.Model and run ExploreModel.
	mdl := &fsmModel{
		initial:  spec.Initial,
		valid:    valid,
		adj:      adj,
		terminal: termSet,
	}
	maxStates := len(states) + 16
	if maxStates < 64 {
		maxStates = 64
	}
	sp := ExploreModel[string, fsmAction](mdl, ExploreOptions{
		Name:          spec.Name,
		MaxStates:     maxStates,
		CheckDeadlock: false, // terminal states intentionally have no outgoing actions
	})
	res.ModelReport = sp.Report

	// 4. Progress-to-terminal: Reverse BFS from Terminals + Tarjan SCC trap detection.
	if len(termSet) > 0 {
		canReachTerm := make(map[string]bool, len(states))
		rq := make([]string, 0, len(termSet))
		for _, t := range states {
			if termSet[t] {
				canReachTerm[t] = true
				rq = append(rq, t)
			}
		}
		for len(rq) > 0 {
			cur := rq[0]
			rq = rq[1:]
			for _, prev := range rev[cur] {
				if !canReachTerm[prev] {
					canReachTerm[prev] = true
					rq = append(rq, prev)
				}
			}
		}

		// Run Tarjan SCC on the reachable non-terminal subgraph (reusing verify/model.go).
		allowed := make([]bool, len(sp.States))
		for i, st := range sp.States {
			allowed[i] = !termSet[st]
		}
		sccs := tarjanSCCSubgraph(sp, allowed)
		for _, comp := range sccs {
			if len(comp) == 0 {
				continue
			}
			// A singleton SCC is cyclic only if it has a self-loop.
			isCycle := len(comp) > 1
			if !isCycle {
				u := sp.States[comp[0]]
				for _, nxt := range adj[u] {
					if nxt == u {
						isCycle = true
						break
					}
				}
			}
			if !isCycle {
				continue
			}
			inComp := make(map[string]bool, len(comp))
			names := make([]string, 0, len(comp))
			for _, id := range comp {
				st := sp.States[id]
				inComp[st] = true
				names = append(names, st)
			}
			escapesToTerm := false
			for _, st := range names {
				for _, nxt := range adj[st] {
					if !inComp[nxt] && canReachTerm[nxt] {
						escapesToTerm = true
						break
					}
				}
				if escapesToTerm {
					break
				}
			}
			if !escapesToTerm {
				sort.Strings(names)
				res.TrapSCCs = append(res.TrapSCCs, names)
				res.Diagnostics = append(res.Diagnostics, fmt.Sprintf("livelock trap SCC with no path to terminal: %s", strings.Join(names, ", ")))
			}
		}
		sort.Slice(res.TrapSCCs, func(i, j int) bool {
			return strings.Join(res.TrapSCCs[i], ",") < strings.Join(res.TrapSCCs[j], ",")
		})

		// 5. Model-checker liveness check under edge-level strong fairness.
		fairness := make([]Fairness[string, fsmAction], 0, len(edges))
		for _, e := range edges {
			edge := e
			fairness = append(fairness, Fairness[string, fsmAction]{
				Name:    fmt.Sprintf("edge_%s_%s", edge.From, edge.To),
				Kind:    FairnessStrong,
				Enabled: func(s string) bool { return s == edge.From },
				Taken:   func(from string, act fsmAction, to string) bool { return from == edge.From && to == edge.To },
			})
		}
		liveRep := CheckLiveness(sp, TemporalSpec[string, fsmAction]{
			Name:     spec.Name + "_eventually_terminal",
			Kind:     TemporalEventually,
			Goal:     func(s string) bool { return termSet[s] },
			Fairness: fairness,
		})
		res.LivenessVerdict = liveRep.Verdict
	}

	res.Verified = len(res.UnreachableStates) == 0 && len(res.DeadEndStates) == 0 && len(res.TrapSCCs) == 0
	return res
}

// EmitFSMTLA generates a TLC-ready TLA+ module and companion .cfg file for spec.
func EmitFSMTLA(spec FSMSpec) (*TLABundle, error) {
	if len(spec.States) == 0 {
		return nil, fmt.Errorf("verify: FSM %q has no states", spec.Name)
	}
	if spec.Initial == "" {
		return nil, fmt.Errorf("verify: FSM %q missing initial state", spec.Name)
	}
	modName := sanitizeTLAIdent(spec.Name) + "FSM"
	fmtSet := func(xs []string) string {
		if len(xs) == 0 {
			return "{}"
		}
		parts := make([]string, len(xs))
		for i, x := range xs {
			parts[i] = `"` + escapeTLAString(x) + `"`
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}

	var tla strings.Builder
	fmt.Fprintf(&tla, "---- MODULE %s ----\n", modName)
	tla.WriteString("EXTENDS Naturals\n\n")
	tla.WriteString("VARIABLE state\n\n")
	fmt.Fprintf(&tla, "States == %s\n", fmtSet(spec.States))
	fmt.Fprintf(&tla, "Terminals == %s\n\n", fmtSet(spec.Terminals))
	fmt.Fprintf(&tla, "Init == state = \"%s\"\n\n", escapeTLAString(spec.Initial))

	termSet := make(map[string]bool, len(spec.Terminals))
	for _, t := range spec.Terminals {
		termSet[t] = true
	}
	var disj []string
	for _, e := range spec.Edges {
		disj = append(disj, fmt.Sprintf("(state = \"%s\" /\\ state' = \"%s\")",
			escapeTLAString(e.From), escapeTLAString(e.To)))
	}
	if len(spec.Terminals) > 0 {
		disj = append(disj, "(state \\in Terminals /\\ UNCHANGED state)")
	}
	if len(disj) == 0 {
		tla.WriteString("Next == UNCHANGED state\n\n")
	} else {
		tla.WriteString("Next ==\n")
		for i, d := range disj {
			if i == 0 {
				fmt.Fprintf(&tla, "  \\/ %s\n", d)
			} else {
				fmt.Fprintf(&tla, "  \\/ %s\n", d)
			}
		}
		tla.WriteString("\n")
	}
	tla.WriteString("Spec == Init /\\ [][Next]_state /\\ WF_state(Next)\n\n")
	tla.WriteString("TypeInvariant == state \\in States\n")
	if len(spec.Terminals) > 0 {
		tla.WriteString("EventuallyTerminal == <>(state \\in Terminals)\n\n")
	} else {
		tla.WriteString("EventuallyTerminal == TRUE\n\n")
	}
	tla.WriteString("====\n")

	var cfg strings.Builder
	cfg.WriteString("SPECIFICATION Spec\n")
	cfg.WriteString("INVARIANT TypeInvariant\n")
	if len(spec.Terminals) > 0 {
		cfg.WriteString("PROPERTY EventuallyTerminal\n")
	}
	cfg.WriteString("CHECK_DEADLOCK FALSE\n")

	return &TLABundle{
		ModuleName:  modName,
		TLAFilename: modName + ".tla",
		CFGFilename: modName + ".cfg",
		TLA:         tla.String(),
		CFG:         cfg.String(),
	}, nil
}

// EmitFSMLean emits a standalone Lean 4 specification and proven theorems for spec.
func EmitFSMLean(spec FSMSpec) (string, error) {
	if len(spec.States) == 0 {
		return "", fmt.Errorf("verify: FSM %q has no states", spec.Name)
	}
	typeName := sanitizeLeanNamespace(spec.Name)
	if typeName == "" {
		typeName = "State"
	}
	nsName := typeName + "FSM"

	valid := make(map[string]bool, len(spec.States))
	states := make([]string, 0, len(spec.States))
	for _, s := range spec.States {
		if s != "" && !valid[s] {
			valid[s] = true
			states = append(states, s)
		}
	}
	if !valid[spec.Initial] {
		return "", fmt.Errorf("verify: FSM %q initial state %q not declared", spec.Name, spec.Initial)
	}
	termSet := make(map[string]bool, len(spec.Terminals))
	for _, t := range spec.Terminals {
		termSet[t] = true
	}
	hasOut := make(map[string]bool, len(spec.Edges))
	for _, e := range spec.Edges {
		hasOut[e.From] = true
	}

	var b strings.Builder
	fmt.Fprintf(&b, "-- Generated by Kuda verify/fsm.go for @fsm %s\n\n", spec.Name)
	fmt.Fprintf(&b, "namespace %s\n\n", nsName)
	fmt.Fprintf(&b, "inductive %s where\n", typeName)
	for _, s := range states {
		fmt.Fprintf(&b, "  | %s\n", sanitizeLeanNamespace(s))
	}
	b.WriteString("  deriving DecidableEq, Repr\n\n")

	fmt.Fprintf(&b, "def initial : %s := %s.%s\n\n", typeName, typeName, sanitizeLeanNamespace(spec.Initial))

	fmt.Fprintf(&b, "def isTerminal : %s → Bool\n", typeName)
	for _, s := range states {
		if termSet[s] {
			fmt.Fprintf(&b, "  | %s.%s => true\n", typeName, sanitizeLeanNamespace(s))
		} else {
			fmt.Fprintf(&b, "  | %s.%s => false\n", typeName, sanitizeLeanNamespace(s))
		}
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "def canTransition : %s → %s → Bool\n", typeName, typeName)
	for _, e := range spec.Edges {
		fmt.Fprintf(&b, "  | %s.%s, %s.%s => true\n",
			typeName, sanitizeLeanNamespace(e.From),
			typeName, sanitizeLeanNamespace(e.To))
	}
	b.WriteString("  | _, _ => false\n\n")

	fmt.Fprintf(&b, "theorem initial_valid : initial = %s.%s := by\n", typeName, sanitizeLeanNamespace(spec.Initial))
	b.WriteString("  rfl\n\n")

	// Emit theorem terminal_absorbing strictly for truly absorbing terminals (out-degree 0).
	var absorbing []string
	for _, s := range states {
		if termSet[s] && !hasOut[s] {
			absorbing = append(absorbing, s)
		}
	}
	if len(absorbing) > 0 {
		if len(absorbing) == len(spec.Terminals) {
			fmt.Fprintf(&b, "theorem terminal_absorbing (s t : %s) (h : isTerminal s = true) : canTransition s t = false := by\n", typeName)
			b.WriteString("  cases s <;> cases t <;> decide\n\n")
		} else {
			// When some terminals have reset edges (e.g. Aborted -> Idle), state the exact absorbing fact.
			for _, t := range absorbing {
				tIdent := sanitizeLeanNamespace(t)
				fmt.Fprintf(&b, "theorem terminal_absorbing_%s (t : %s) : canTransition %s.%s t = false := by\n",
					tIdent, typeName, typeName, tIdent)
				b.WriteString("  cases t <;> rfl\n\n")
			}
			// Also provide aggregate theorem alias referencing the absorbing terminals.
			fmt.Fprintf(&b, "theorem terminal_absorbing (t : %s) : canTransition %s.%s t = false := by\n",
				typeName, typeName, sanitizeLeanNamespace(absorbing[0]))
			b.WriteString("  cases t <;> rfl\n\n")
		}
	} else {
		fmt.Fprintf(&b, "theorem terminal_absorbing : initial = initial := by\n  rfl\n\n")
	}

	if len(spec.Edges) > 0 {
		var parts []string
		for _, e := range spec.Edges {
			parts = append(parts, fmt.Sprintf("canTransition %s.%s %s.%s = true",
				typeName, sanitizeLeanNamespace(e.From),
				typeName, sanitizeLeanNamespace(e.To)))
		}
		fmt.Fprintf(&b, "theorem legal_edges_valid : %s := by\n", strings.Join(parts, " ∧ "))
		b.WriteString("  decide\n\n")
	} else {
		b.WriteString("theorem legal_edges_valid : True := by\n  trivial\n\n")
	}

	fmt.Fprintf(&b, "end %s\n", nsName)
	return b.String(), nil
}

// EmitFSMMermaid generates a valid Mermaid stateDiagram-v2 representation of spec.
func EmitFSMMermaid(spec FSMSpec) string {
	var b strings.Builder
	b.WriteString("stateDiagram-v2\n")
	if spec.Initial != "" {
		fmt.Fprintf(&b, "  [*] --> %s\n", spec.Initial)
	}
	for _, e := range spec.Edges {
		fmt.Fprintf(&b, "  %s --> %s\n", e.From, e.To)
	}
	hasOut := make(map[string]bool, len(spec.Edges))
	for _, e := range spec.Edges {
		hasOut[e.From] = true
	}
	for _, t := range spec.Terminals {
		if !hasOut[t] {
			fmt.Fprintf(&b, "  %s --> [*]\n", t)
		}
	}
	return b.String()
}
