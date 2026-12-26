package verify

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"slices"
	"time"
)

// Model defines a deterministic finite-state transition system explored by
// `ExploreModel`, `CheckLiveness`, and `RunStatefulCampaign`.
type Model[S any, A any] interface {
	// Init returns the non-empty set of initial states.
	Init() []S
	// Actions returns all candidate actions from state s.
	Actions(s S) []A
	// Step applies action a to state s, returning (nextState, true) when enabled
	// or (_, false) when disabled/precondition-refused.
	Step(s S, a A) (S, bool)
	// Key returns a deterministic canonical string identity for state s.
	Key(s S) string
	// Check validates safety invariants on state s (returning nil if valid).
	Check(s S) error
}

// SymmetricModel optionally extends Model with canonical symmetry reduction (`Fold`),
// collapsing isomorphic states (such as permuted worker/replica IDs) into one quotient state.
type SymmetricModel[S any, A any] interface {
	Model[S, A]
	Canonical(s S) S
}

// ExploreOptions configures finite-state BFS exploration.
type ExploreOptions struct {
	Name          string
	MaxStates     int
	MaxDepth      int
	CheckDeadlock bool
	FoldSymmetry  bool
}

// GraphEdge represents one explored state transition `From --Action--> To`.
type GraphEdge[A any] struct {
	To     int
	Action A
}

// StateSpace holds the complete reachable graph produced by `ExploreModel`.
type StateSpace[S any, A any] struct {
	States     []S
	Keys       []string
	Depths     []int
	Parent     []int // -1 for initial roots
	ViaAction  []A
	Edges      [][]GraphEdge[A]
	InitIDs    []int
	TotalEdges int
	MaxDepth   int
	Exhausted  bool // True iff no MaxStates/MaxDepth bound truncated exploration
	Folded     bool
	FoldSaves  int
	Report     ProofReport
}

// Trace reconstructs the shortest transition sequence from an initial state to stateID.
func (sp *StateSpace[S, A]) Trace(stateID int) []StepNote {
	if stateID < 0 || stateID >= len(sp.States) {
		return nil
	}
	var chain []int
	for cur := stateID; cur >= 0; cur = sp.Parent[cur] {
		chain = append(chain, cur)
	}
	slices.Reverse(chain)
	notes := make([]StepNote, 0, len(chain))
	notes = append(notes, StepNote{
		Step:   0,
		Action: "init",
		Detail: sp.Keys[chain[0]],
	})
	for i := 1; i < len(chain); i++ {
		id := chain[i]
		notes = append(notes, StepNote{
			Step:   i,
			Action: fmt.Sprintf("%+v", sp.ViaAction[id]),
			Detail: sp.Keys[id],
		})
	}
	return notes
}

// ExploreModel explores all reachable states of m via breadth-first search (BFS),
// checking safety invariants and optional deadlock freedom on every reachable state.
// Because BFS visits states in non-decreasing depth order, any safety or deadlock
// violation automatically yields a guaranteed shortest-length counterexample trace!
func ExploreModel[S any, A any](m Model[S, A], opts ExploreOptions) *StateSpace[S, A] {
	start := time.Now()
	name := opts.Name
	if name == "" {
		name = "explore"
	}
	maxStates := opts.MaxStates
	if maxStates <= 0 {
		maxStates = 100_000
	}
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		maxDepth = 1_000
	}

	symModel, hasSym := any(m).(SymmetricModel[S, A])
	useFold := opts.FoldSymmetry && hasSym

	normalize := func(s S) (S, string, bool) {
		rawKey := m.Key(s)
		if !useFold {
			return s, rawKey, false
		}
		canon := symModel.Canonical(s)
		cKey := m.Key(canon)
		return canon, cKey, cKey != rawKey
	}

	sp := &StateSpace[S, A]{
		Exhausted: true,
		Folded:    useFold,
	}
	inits := m.Init()
	if len(inits) == 0 {
		sp.Exhausted = false
		sp.Report = ProofReport{
			Name:       name,
			Verdict:    VerdictViolated,
			Duration:   time.Since(start),
			StopReason: "init_empty",
			Witness: &FailureWitness{
				FailureID: "init_none",
				Message:   "Model.Init() returned zero initial states",
			},
		}
		return sp
	}

	idByKey := make(map[string]int, 256)
	var queue []int

	addState := func(s S, depth, parent int, via A) (int, bool, *FailureWitness) {
		ns, key, folded := normalize(s)
		if folded {
			sp.FoldSaves++
		}
		if existing, ok := idByKey[key]; ok {
			return existing, false, nil
		}
		id := len(sp.States)
		idByKey[key] = id
		sp.States = append(sp.States, ns)
		sp.Keys = append(sp.Keys, key)
		sp.Depths = append(sp.Depths, depth)
		sp.Parent = append(sp.Parent, parent)
		sp.ViaAction = append(sp.ViaAction, via)
		sp.Edges = append(sp.Edges, nil)
		if depth > sp.MaxDepth {
			sp.MaxDepth = depth
		}
		if err := m.Check(ns); err != nil {
			fid, msg := classifyFailure(err)
			return id, true, &FailureWitness{
				FailureID: fid,
				Message:   msg,
				Steps:     sp.Trace(id),
			}
		}
		return id, true, nil
	}

	var zeroAct A
	for _, initState := range inits {
		id, isNew, wit := addState(initState, 0, -1, zeroAct)
		if isNew {
			sp.InitIDs = append(sp.InitIDs, id)
			queue = append(queue, id)
		}
		if wit != nil {
			sp.Exhausted = false
			sp.Report = ProofReport{
				Name:          name,
				Verdict:       VerdictViolated,
				Duration:      time.Since(start),
				StatesVisited: len(sp.States),
				EdgesExplored: sp.TotalEdges,
				MaxDepthHit:   sp.MaxDepth,
				FoldedStates:  sp.FoldSaves,
				Witness:       wit,
			}
			return sp
		}
	}

	stopReason := ""
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		uState := sp.States[u]
		uDepth := sp.Depths[u]

		actions := m.Actions(uState)
		enabledCount := 0
		for _, act := range actions {
			nextState, enabled := m.Step(uState, act)
			if !enabled {
				continue
			}
			enabledCount++

			_, nextKey, _ := normalize(nextState)
			_, alreadyKnown := idByKey[nextKey]
			if !alreadyKnown {
				if uDepth+1 > maxDepth {
					sp.Exhausted = false
					if stopReason == "" {
						stopReason = "max_depth"
					}
					continue
				}
				if len(sp.States) >= maxStates {
					sp.Exhausted = false
					if stopReason == "" {
						stopReason = "max_states"
					}
					continue
				}
			}

			vID, isNew, wit := addState(nextState, uDepth+1, u, act)
			sp.Edges[u] = append(sp.Edges[u], GraphEdge[A]{To: vID, Action: act})
			sp.TotalEdges++
			if wit != nil {
				sp.Exhausted = false
				sp.Report = ProofReport{
					Name:          name,
					Verdict:       VerdictViolated,
					Duration:      time.Since(start),
					StatesVisited: len(sp.States),
					EdgesExplored: sp.TotalEdges,
					MaxDepthHit:   sp.MaxDepth,
					FoldedStates:  sp.FoldSaves,
					Witness:       wit,
				}
				return sp
			}
			if isNew {
				queue = append(queue, vID)
			}
		}

		if opts.CheckDeadlock && enabledCount == 0 {
			sp.Exhausted = false
			sp.Report = ProofReport{
				Name:          name,
				Verdict:       VerdictViolated,
				Duration:      time.Since(start),
				StatesVisited: len(sp.States),
				EdgesExplored: sp.TotalEdges,
				MaxDepthHit:   sp.MaxDepth,
				FoldedStates:  sp.FoldSaves,
				Witness: &FailureWitness{
					FailureID: "deadlock",
					Message:   fmt.Sprintf("deadlock state reached (0 enabled actions): %s", sp.Keys[u]),
					Steps:     sp.Trace(u),
				},
			}
			return sp
		}
	}

	verdict := VerdictProved
	if !sp.Exhausted {
		verdict = VerdictBounded
	}
	sp.Report = ProofReport{
		Name:          name,
		Verdict:       verdict,
		Duration:      time.Since(start),
		StatesVisited: len(sp.States),
		EdgesExplored: sp.TotalEdges,
		MaxDepthHit:   sp.MaxDepth,
		FoldedStates:  sp.FoldSaves,
		StopReason:    stopReason,
	}
	return sp
}

// TemporalKind classifies supported linear-time temporal liveness properties.
type TemporalKind uint8

const (
	TemporalEventually       TemporalKind = iota // <>Goal: every fair infinite path eventually hits Goal
	TemporalAlwaysEventually                     // []<>Goal: every fair infinite path hits Goal infinitely often
	TemporalEventuallyAlways                     // <>[]Goal: every fair infinite path eventually stays in Goal forever
	TemporalLeadsTo                              // Trigger ~> Goal: whenever Trigger holds, Goal eventually holds
)

// FairnessKind selects Weak fairness (continuously enabled -> eventually taken)
// or Strong fairness (infinitely often enabled -> eventually taken).
type FairnessKind uint8

const (
	FairnessWeak FairnessKind = iota
	FairnessStrong
)

// Fairness specifies one fairness constraint over transitions in a StateSpace.
type Fairness[S any, A any] struct {
	Name    string
	Kind    FairnessKind
	Enabled func(s S) bool
	Taken   func(from S, act A, to S) bool
}

// TemporalSpec defines a liveness property checked over an exhausted exact StateSpace.
type TemporalSpec[S any, A any] struct {
	Name     string
	Kind     TemporalKind
	Trigger  func(s S) bool // used only by TemporalLeadsTo
	Goal     func(s S) bool
	Fairness []Fairness[S, A]
}

// CheckLiveness decides TemporalSpec over an exact exhausted `StateSpace` using
// iterative Tarjan Strongly Connected Component (SCC) decomposition, returning
// `VerdictProved` or `VerdictViolated` with a concrete `stem + cycle` lasso witness.
func CheckLiveness[S any, A any](sp *StateSpace[S, A], spec TemporalSpec[S, A]) ProofReport {
	start := time.Now()
	name := spec.Name
	if name == "" {
		name = "liveness"
	}
	if sp == nil || len(sp.States) == 0 {
		return ProofReport{Name: name, Verdict: VerdictUnknown, Duration: time.Since(start), StopReason: "empty_space"}
	}
	if sp.Folded {
		return ProofReport{Name: name, Verdict: VerdictUnknown, Duration: time.Since(start), StopReason: "folded_liveness_unsupported"}
	}
	if !sp.Exhausted {
		return ProofReport{Name: name, Verdict: VerdictUnknown, Duration: time.Since(start), StopReason: "incomplete_bounded_space"}
	}
	if spec.Goal == nil {
		return ProofReport{Name: name, Verdict: VerdictUnknown, Duration: time.Since(start), StopReason: "nil_goal_predicate"}
	}

	n := len(sp.States)
	goalMask := make([]bool, n)
	for i, s := range sp.States {
		goalMask[i] = spec.Goal(s)
	}

	// Determine the subset of states reachable under violation assumptions:
	// - Eventually (`<>Goal`): a counterexample is a fair cycle reachable from Init avoiding Goal completely.
	// - LeadsTo (`Trigger ~> Goal`): a counterexample is a state with Trigger reaching a fair cycle avoiding Goal.
	// - AlwaysEventually (`[]<>Goal`): a counterexample is ANY reachable fair cycle whose states ALL have !Goal.
	// - EventuallyAlways (`<>[]Goal`): a counterexample is ANY reachable fair cycle containing at least one !Goal state.
	allowedInAvoid := make([]bool, n)
	starts := sp.InitIDs

	switch spec.Kind {
	case TemporalEventually:
		// BFS over !Goal states starting from InitIDs with !Goal.
		q := make([]int, 0, len(sp.InitIDs))
		for _, id := range sp.InitIDs {
			if !goalMask[id] && !allowedInAvoid[id] {
				allowedInAvoid[id] = true
				q = append(q, id)
			}
		}
		for h := 0; h < len(q); h++ {
			u := q[h]
			for _, e := range sp.Edges[u] {
				if !goalMask[e.To] && !allowedInAvoid[e.To] {
					allowedInAvoid[e.To] = true
					q = append(q, e.To)
				}
			}
		}
	case TemporalLeadsTo:
		if spec.Trigger == nil {
			return ProofReport{Name: name, Verdict: VerdictUnknown, Duration: time.Since(start), StopReason: "nil_trigger_predicate"}
		}
		q := make([]int, 0, 16)
		starts = nil
		for i, s := range sp.States {
			if spec.Trigger(s) && !goalMask[i] {
				allowedInAvoid[i] = true
				starts = append(starts, i)
				q = append(q, i)
			}
		}
		for h := 0; h < len(q); h++ {
			u := q[h]
			for _, e := range sp.Edges[u] {
				if !goalMask[e.To] && !allowedInAvoid[e.To] {
					allowedInAvoid[e.To] = true
					q = append(q, e.To)
				}
			}
		}
	case TemporalAlwaysEventually:
		for i := range sp.States {
			allowedInAvoid[i] = !goalMask[i]
		}
	case TemporalEventuallyAlways:
		for i := range sp.States {
			allowedInAvoid[i] = true
		}
	}

	_ = starts
	sccs := tarjanSCCSubgraph(sp, allowedInAvoid)

	isFairSCC := func(comp []int, inComp map[int]bool) bool {
		for _, fair := range spec.Fairness {
			switch fair.Kind {
			case FairnessWeak:
				// Weak fairness: if enabled in EVERY state of the SCC, at least one internal edge must take it.
				allEnabled := true
				for _, u := range comp {
					if fair.Enabled != nil && !fair.Enabled(sp.States[u]) {
						allEnabled = false
						break
					}
				}
				if allEnabled {
					taken := false
					for _, u := range comp {
						for _, e := range sp.Edges[u] {
							if inComp[e.To] && fair.Taken != nil && fair.Taken(sp.States[u], e.Action, sp.States[e.To]) {
								taken = true
								break
							}
						}
						if taken {
							break
						}
					}
					if !taken {
						return false
					}
				}
			case FairnessStrong:
				// Strong fairness: if enabled in AT LEAST ONE state of the SCC, at least one internal edge must take it.
				anyEnabled := false
				for _, u := range comp {
					if fair.Enabled != nil && fair.Enabled(sp.States[u]) {
						anyEnabled = true
						break
					}
				}
				if anyEnabled {
					taken := false
					for _, u := range comp {
						for _, e := range sp.Edges[u] {
							if inComp[e.To] && fair.Taken != nil && fair.Taken(sp.States[u], e.Action, sp.States[e.To]) {
								taken = true
								break
							}
						}
						if taken {
							break
						}
					}
					if !taken {
						return false
					}
				}
			}
		}
		return true
	}

	for _, comp := range sccs {
		inComp := make(map[int]bool, len(comp))
		for _, u := range comp {
			inComp[u] = true
		}
		// Check whether comp actually contains at least one cycle (either |comp| > 1,
		// a self-loop u -> u, or a stuttering terminal state with 0 outgoing edges in full space).
		hasCycle := len(comp) > 1
		stutterDeadEnd := false
		if !hasCycle {
			u := comp[0]
			for _, e := range sp.Edges[u] {
				if e.To == u {
					hasCycle = true
					break
				}
			}
			if !hasCycle && len(sp.Edges[u]) == 0 {
				hasCycle = true
				stutterDeadEnd = true
			}
		}
		if !hasCycle {
			continue
		}
		if spec.Kind == TemporalEventuallyAlways {
			hasNonGoal := false
			for _, u := range comp {
				if !goalMask[u] {
					hasNonGoal = true
					break
				}
			}
			if !hasNonGoal {
				continue
			}
		}
		if !isFairSCC(comp, inComp) {
			continue
		}

		// Build concrete stem + cycle lasso witness!
		hub := comp[0]
		if spec.Kind == TemporalEventuallyAlways {
			for _, u := range comp {
				if !goalMask[u] {
					hub = u
					break
				}
			}
		}
		stem := sp.Trace(hub)
		var cycleNotes []StepNote
		if stutterDeadEnd {
			cycleNotes = []StepNote{{Step: len(stem), Action: "<stutter>", Detail: sp.Keys[hub] + " (cycle)"}}
		} else {
			cycleNotes = extractCycleFromHub(sp, hub, inComp, len(stem))
		}
		lasso := append(stem, cycleNotes...)
		return ProofReport{
			Name:          name,
			Verdict:       VerdictViolated,
			Duration:      time.Since(start),
			StatesVisited: n,
			EdgesExplored: sp.TotalEdges,
			MaxDepthHit:   sp.MaxDepth,
			SCCCount:      len(sccs),
			Witness: &FailureWitness{
				FailureID: "liveness",
				Message:   fmt.Sprintf("liveness property %q violated by fair cycle through %s", name, sp.Keys[hub]),
				Steps:     lasso,
			},
		}
	}

	return ProofReport{
		Name:          name,
		Verdict:       VerdictProved,
		Duration:      time.Since(start),
		StatesVisited: n,
		EdgesExplored: sp.TotalEdges,
		MaxDepthHit:   sp.MaxDepth,
		SCCCount:      len(sccs),
	}
}

// tarjanSCCSubgraph runs an explicit-stack (non-recursive) Tarjan SCC decomposition
// over vertices u where allowed[u] == true.
func tarjanSCCSubgraph[S any, A any](sp *StateSpace[S, A], allowed []bool) [][]int {
	n := len(sp.States)
	index := make([]int, n)
	lowlink := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}

	nextIdx := 0
	var tarjanStack []int
	type frame struct {
		u       int
		edgeIdx int
	}
	var callStack []frame
	var sccs [][]int

	for root := 0; root < n; root++ {
		if !allowed[root] || index[root] != -1 {
			continue
		}
		index[root] = nextIdx
		lowlink[root] = nextIdx
		nextIdx++
		tarjanStack = append(tarjanStack, root)
		onStack[root] = true
		callStack = append(callStack, frame{u: root, edgeIdx: 0})

		for len(callStack) > 0 {
			top := &callStack[len(callStack)-1]
			u := top.u
			edges := sp.Edges[u]
			if top.edgeIdx < len(edges) {
				v := edges[top.edgeIdx].To
				top.edgeIdx++
				if !allowed[v] {
					continue
				}
				if index[v] == -1 {
					index[v] = nextIdx
					lowlink[v] = nextIdx
					nextIdx++
					tarjanStack = append(tarjanStack, v)
					onStack[v] = true
					callStack = append(callStack, frame{u: v, edgeIdx: 0})
				} else if onStack[v] && index[v] < lowlink[u] {
					lowlink[u] = index[v]
				}
			} else {
				callStack = callStack[:len(callStack)-1]
				if len(callStack) > 0 {
					parent := callStack[len(callStack)-1].u
					if lowlink[u] < lowlink[parent] {
						lowlink[parent] = lowlink[u]
					}
				}
				if lowlink[u] == index[u] {
					var comp []int
					for {
						w := tarjanStack[len(tarjanStack)-1]
						tarjanStack = tarjanStack[:len(tarjanStack)-1]
						onStack[w] = false
						comp = append(comp, w)
						if w == u {
							break
						}
					}
					sccs = append(sccs, comp)
				}
			}
		}
	}
	return sccs
}

func extractCycleFromHub[S any, A any](sp *StateSpace[S, A], hub int, inComp map[int]bool, stepBase int) []StepNote {
	for _, firstEdge := range sp.Edges[hub] {
		if !inComp[firstEdge.To] {
			continue
		}
		if firstEdge.To == hub {
			return []StepNote{{
				Step:   stepBase,
				Action: fmt.Sprintf("%+v", firstEdge.Action),
				Detail: sp.Keys[hub] + " (cycle)",
			}}
		}
		// Shortest BFS inside inComp from firstEdge.To back to hub.
		parent := map[int]int{firstEdge.To: -1}
		via := make(map[int]A)
		q := []int{firstEdge.To}
		found := false
		for h := 0; h < len(q) && !found; h++ {
			u := q[h]
			for _, e := range sp.Edges[u] {
				if !inComp[e.To] {
					continue
				}
				if _, seen := parent[e.To]; seen {
					continue
				}
				parent[e.To] = u
				via[e.To] = e.Action
				if e.To == hub {
					found = true
					break
				}
				q = append(q, e.To)
			}
		}
		if found {
			var revNodes []int
			for cur := hub; cur != -1; cur = parent[cur] {
				revNodes = append(revNodes, cur)
			}
			slices.Reverse(revNodes)
			notes := make([]StepNote, 0, len(revNodes))
			notes = append(notes, StepNote{
				Step:   stepBase,
				Action: fmt.Sprintf("%+v", firstEdge.Action),
				Detail: sp.Keys[firstEdge.To],
			})
			for i := 1; i < len(revNodes); i++ {
				node := revNodes[i]
				suffix := ""
				if node == hub {
					suffix = " (cycle)"
				}
				notes = append(notes, StepNote{
					Step:   stepBase + i,
					Action: fmt.Sprintf("%+v", via[node]),
					Detail: sp.Keys[node] + suffix,
				})
			}
			return notes
		}
	}
	return nil
}

// ── Hermetic WAL Crash-Recovery Model (`memfs::faulty` + `simclock::virtual`) ──

const walMagicLE uint32 = 0x314c4157 // "WAL1"

var crc32cTab = crc32.MakeTable(crc32.Castagnoli)

// WalLiveEntry represents one unexpired key-value override recovered from `/fs/wal/active.log`.
type WalLiveEntry struct {
	Seq       uint64
	KeyID     uint32
	Value     uint32
	ExpiresNs uint64
}

// WalCrashOptions configures `RunWalCrashVerify`, matching `examples/verify_wal.kd`
// (`SHOWCASE_PROGRAMS.md` Program 3).
type WalCrashOptions struct {
	Name         string
	Seed         uint64
	Trials       int
	MaxSteps     int
	ReplayToken  string
	FaultPolicy  FaultPolicy
	OmitFsyncDir bool // When true, plants the classic missing-directory-fsync crash bug!
}

// RunWalCrashVerify runs Kuda's canonical hermetic Plan 9 WAL crash-consistency
// model check mounting `memfs::faulty` at `/fs/wal` and `simclock::virtual` at `/clock`
// inside `rfork(NS_CLEAN)`, automatically shrinking any crash linearizability bug
// (such as `OmitFsyncDir: true`) down to a minimal ~4-5 step counterexample with
// `/acid/trace` forensic dentry output.
func RunWalCrashVerify(opts WalCrashOptions) ProofReport {
	name := opts.Name
	if name == "" {
		name = "wal_linearizable_across_torn_writes_and_power_cuts"
	}
	maxSteps := opts.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 40
	}
	trials := opts.Trials
	if trials <= 0 {
		trials = 250
	}

	pOpts := PropertyOptions{
		Name:             name,
		Seed:             opts.Seed,
		Trials:           trials,
		MaxShrinkReplays: 768,
		ReplayToken:      opts.ReplayToken,
		LockFailureID:    true,
	}

	return runPropertyWithAcid(pOpts, func(t *Tape) (string, error) {
		ns := NewNamespace().ForkMountTable(true) // rfork(NS_CLEAN)
		fs := NewFaultyMemFs(t.Seed(), opts.FaultPolicy)
		fs.AttachTape(t)
		clk := NewVirtualClock(1_000_000_000) // start = 1s
		ns.MountMemFs("/fs/wal", fs, MountRepl)
		ns.MountClock("/clock", clk, MountRepl)

		var shadow []WalLiveEntry
		var nextSeq uint64 = 1

		pushOrReplace := func(list []WalLiveEntry, item WalLiveEntry) []WalLiveEntry {
			for i := range list {
				if list[i].KeyID == item.KeyID {
					list[i] = item
					return list
				}
			}
			return append(list, item)
		}

		encodeRec := func(seq uint64, keyID, val uint32, expNs uint64) [32]byte {
			var pay [8]byte
			binary.LittleEndian.PutUint32(pay[0:4], keyID)
			binary.LittleEndian.PutUint32(pay[4:8], val)
			crc := crc32.Checksum(pay[:], crc32cTab)

			var rec [32]byte
			binary.LittleEndian.PutUint32(rec[0:4], walMagicLE)
			binary.LittleEndian.PutUint32(rec[4:8], crc)
			binary.LittleEndian.PutUint64(rec[8:16], seq)
			binary.LittleEndian.PutUint64(rec[16:24], expNs)
			binary.LittleEndian.PutUint32(rec[24:28], keyID)
			binary.LittleEndian.PutUint32(rec[28:32], val)
			return rec
		}

		appendOverride := func(seq uint64, keyID, val uint32, ttlNs int64) Errno {
			expNs := uint64(clk.MonoNs() + ttlNs)
			rec := encodeRec(seq, keyID, val, expNs)
			prevRaw, rerr := ns.ReadFile("/fs/wal/active.log")
			prevLen := uint64(0)
			if rerr == ErrnoOK {
				prevLen = uint64(len(prevRaw))
			}
			fid, err := ns.Open("/fs/wal/active.log", OpenCreateAppend)
			if err != ErrnoOK {
				return err
			}
			// Ensure parent directory dentry (`active.log -> current inode`) is durable
			// BEFORE writing record bytes — otherwise an earlier `Compact` whose `Rename`
			// updated the volatile dentry and then hit `EIO` on `FsyncDir` would leave
			// `active.log` pointing to an unsynced inode that reverts on `PowerCutCrash`!
			if !opts.OmitFsyncDir {
				ctlFid, cerr := ns.Open("/fs/wal/ctl", OpenControl)
				if cerr != ErrnoOK {
					_ = ns.Clunk(fid)
					return cerr
				}
				if serr := ns.Ctl(ctlFid, FsCtl{Kind: FsCtlFsyncDir}); serr != ErrnoOK {
					_ = ns.Clunk(ctlFid)
					_ = ns.Clunk(fid)
					return serr
				}
				_ = ns.Clunk(ctlFid)
			}
			if _, werr := ns.Write(fid, rec[:]); werr != ErrnoOK {
				_ = ns.Ctl(fid, FsCtl{Kind: FsCtlTruncate, Size: prevLen})
				_ = ns.Clunk(fid)
				return werr
			}
			if cerr := ns.Ctl(fid, FsCtl{Kind: FsCtlFsyncData}); cerr != ErrnoOK {
				// errdefer rollback of unacknowledged dirty page-cache append on EIO:
				_ = ns.Ctl(fid, FsCtl{Kind: FsCtlTruncate, Size: prevLen})
				_ = ns.Clunk(fid)
				return cerr
			}
			return ns.Clunk(fid)
		}

		recoverLive := func() ([]WalLiveEntry, Errno) {
			nowNs := uint64(clk.MonoNs())
			raw, err := ns.ReadFile("/fs/wal/active.log")
			if err == ErrnoNotFound {
				return nil, ErrnoOK
			}
			if err != ErrnoOK {
				return nil, err
			}
			var out []WalLiveEntry
			fullRecs := len(raw) / 32 // Torn trailing bytes (<32B) safely discarded
			for i := 0; i < fullRecs; i++ {
				sl := raw[i*32 : (i+1)*32]
				if binary.LittleEndian.Uint32(sl[0:4]) != walMagicLE {
					break
				}
				wantCRC := binary.LittleEndian.Uint32(sl[4:8])
				seq := binary.LittleEndian.Uint64(sl[8:16])
				expNs := binary.LittleEndian.Uint64(sl[16:24])
				keyID := binary.LittleEndian.Uint32(sl[24:28])
				val := binary.LittleEndian.Uint32(sl[28:32])

				var pay [8]byte
				binary.LittleEndian.PutUint32(pay[0:4], keyID)
				binary.LittleEndian.PutUint32(pay[4:8], val)
				if crc32.Checksum(pay[:], crc32cTab) != wantCRC {
					break // Torn unacknowledged tail write; stop replay cleanly.
				}
				// Latest valid record for keyID always supersedes older records first;
				// lease expiration filters the resulting latest state per key!
				out = pushOrReplace(out, WalLiveEntry{
					Seq:       seq,
					KeyID:     keyID,
					Value:     val,
					ExpiresNs: expNs,
				})
			}
			alive := out[:0]
			for _, item := range out {
				if item.ExpiresNs > nowNs {
					alive = append(alive, item)
				}
			}
			slices.SortFunc(alive, func(a, b WalLiveEntry) int {
				return int(a.KeyID) - int(b.KeyID)
			})
			return alive, ErrnoOK
		}

		compactExpired := func() Errno {
			live, err := recoverLive()
			if err != ErrnoOK {
				return err
			}
			tmpFid, err := ns.Open("/fs/wal/compact.tmp", OpenCreateTrunc)
			if err != ErrnoOK {
				return err
			}
			for _, item := range live {
				rec := encodeRec(item.Seq, item.KeyID, item.Value, item.ExpiresNs)
				if _, werr := ns.Write(tmpFid, rec[:]); werr != ErrnoOK {
					_ = ns.Clunk(tmpFid)
					return werr
				}
			}
			if cerr := ns.Ctl(tmpFid, FsCtl{Kind: FsCtlFsyncData}); cerr != ErrnoOK {
				_ = ns.Clunk(tmpFid)
				return cerr
			}
			_ = ns.Clunk(tmpFid)

			dirFid, err := ns.Open("/fs/wal/ctl", OpenControl)
			if err != ErrnoOK {
				return err
			}
			if rerr := ns.Ctl(dirFid, FsCtl{Kind: FsCtlRename, From: "compact.tmp", To: "active.log"}); rerr != ErrnoOK {
				_ = ns.Clunk(dirFid)
				return rerr
			}
			if !opts.OmitFsyncDir {
				if serr := ns.Ctl(dirFid, FsCtl{Kind: FsCtlFsyncDir}); serr != ErrnoOK {
					_ = ns.Clunk(dirFid)
					return serr
				}
			}
			return ns.Clunk(dirFid)
		}

		stepCount := int(t.DrawRange(1, uint64(maxSteps)))
		for s := 0; s < stepCount; s++ {
			t.MarkStep()
			actKind := t.DrawRange(0, 3)
			switch actKind {
			case 0: // Append
				keyID := uint32(t.DrawRange(0, 7))
				val := uint32(t.DrawRange(0, 1000))
				ttlMs := int64(t.DrawRange(1, 2000))
				ttlNs := ttlMs * 1_000_000
				expNs := uint64(clk.MonoNs() + ttlNs)
				err := appendOverride(nextSeq, keyID, val, ttlNs)
				if err == ErrnoOK {
					shadow = pushOrReplace(shadow, WalLiveEntry{
						Seq:       nextSeq,
						KeyID:     keyID,
						Value:     val,
						ExpiresNs: expNs,
					})
					t.Note(fmt.Sprintf("Append { key_id: %d, value: %d, ttl_ms: %d }", keyID, val, ttlMs),
						fmt.Sprintf("ok (seq=%d)", nextSeq))
					nextSeq++
				} else {
					t.Note(fmt.Sprintf("Append { key_id: %d, value: %d, ttl_ms: %d }", keyID, val, ttlMs),
						fmt.Sprintf("fault=%s (unacknowledged)", err))
				}

			case 1: // AdvanceClock
				deltaMs := int64(t.DrawRange(1, 1500))
				clk.Advance(deltaMs * 1_000_000)
				nowNs := uint64(clk.MonoNs())
				filtered := shadow[:0]
				for _, item := range shadow {
					if item.ExpiresNs > nowNs {
						filtered = append(filtered, item)
					}
				}
				shadow = filtered
				t.Note(fmt.Sprintf("AdvanceClock { delta_ms: %d }", deltaMs),
					fmt.Sprintf("clock=%s", FormatDuration(clk.MonoNs())))

			case 2: // Compact
				err := compactExpired()
				if err == ErrnoOK {
					detail := "ok (renamed compact.tmp -> active.log)"
					if opts.OmitFsyncDir {
						detail = "ok (renamed compact.tmp -> active.log; DIR UNSYNCED!)"
					}
					t.Note("Compact", detail)
				} else {
					t.Note("Compact", fmt.Sprintf("fault=%s", err))
				}

			case 3: // PowerCutCrash
				fs.SimulatePowerCut()
				t.Note("PowerCutCrash", "simulated instantaneous power loss")
			}

			// Linearizable crash-recovery invariant checked after EVERY step:
			recovered, rerr := recoverLive()
			if rerr != ErrnoOK {
				return ns.DumpAcidSnapshot(), FailTagged("wal_recover_errno",
					"recover_live failed with %s", rerr)
			}
			slices.SortFunc(shadow, func(a, b WalLiveEntry) int {
				return int(a.KeyID) - int(b.KeyID)
			})
			if !slices.Equal(recovered, shadow) {
				return ns.DumpAcidSnapshot(), FailTagged("wal_linearizability",
					"recovered WAL state diverged from acknowledged linearizable model: got=%+v want=%+v",
					recovered, shadow)
			}
		}
		return "", nil
	})
}
