package verify

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// ChanStats summarizes bounded-buffer analysis for a single channel.
type ChanStats struct {
	Name         string `json:"name"`
	LocalID      int    `json:"local_id"`
	Capacity     int    `json:"capacity"`
	MaxOccupancy int    `json:"max_occupancy"`
	BoundedOK    bool   `json:"bounded_ok"`
}

// FuncConcurrencyReport captures exhaustive deadlock-freedom checking for one function.
type FuncConcurrencyReport struct {
	FuncName       string      `json:"func_name"`
	DeadlockFree   bool        `json:"deadlock_free"`
	StatesExplored int         `json:"states_explored"`
	EdgesExplored  int         `json:"edges_explored"`
	Exhausted      bool        `json:"exhausted"`
	Channels       []ChanStats `json:"channels,omitempty"`
	DeadlockTrace  []StepNote  `json:"deadlock_trace,omitempty"`
	Reason         string      `json:"reason,omitempty"`
	Duration       time.Duration
}

// ConcurrencyReport aggregates deadlock-freedom and bounded-channel checks across a module.
type ConcurrencyReport struct {
	Module       string                   `json:"module"`
	DeadlockFree bool                     `json:"deadlock_free"`
	TotalStates  int                      `json:"total_states"`
	TotalEdges   int                      `json:"total_edges"`
	Functions    []*FuncConcurrencyReport `json:"functions,omitempty"`
}

// Format renders a compact human-readable summary of concurrency checking.
func (r *ConcurrencyReport) Format() string {
	if r == nil {
		return "concurrency: <nil>"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "concurrency(%s): deadlock_free=%v states=%d edges=%d funcs=%d\n",
		r.Module, r.DeadlockFree, r.TotalStates, r.TotalEdges, len(r.Functions))
	for _, fn := range r.Functions {
		fmt.Fprintf(&sb, "  fn %s: deadlock_free=%v states=%d edges=%d exhausted=%v",
			fn.FuncName, fn.DeadlockFree, fn.StatesExplored, fn.EdgesExplored, fn.Exhausted)
		if fn.Reason != "" {
			fmt.Fprintf(&sb, " reason=%q", fn.Reason)
		}
		sb.WriteByte('\n')
		for _, ch := range fn.Channels {
			fmt.Fprintf(&sb, "    chan %s: cap=%d max_occ=%d bounded_ok=%v\n",
				ch.Name, ch.Capacity, ch.MaxOccupancy, ch.BoundedOK)
		}
		for _, st := range fn.DeadlockTrace {
			fmt.Fprintf(&sb, "    step %d: %s (%s)\n", st.Step, st.Action, st.Detail)
		}
	}
	return sb.String()
}

// ── Channel & ParBlock CFG Lowering ───────────────────────────────────────────

type concEdgeKind uint8

const (
	cEdgeSend concEdgeKind = iota
	cEdgeRecv
	cEdgeDefault
	cEdgeTimeout
)

type concEdge struct {
	kind    concEdgeKind
	chanIdx int
	to      int
}

type concBranchCFG struct {
	name     string
	edges    [][]concEdge
	doneNode int
}

type concChanDef struct {
	localID   int
	name      string
	cap       int
	boundedOK bool
}

type concState struct {
	pcs   []int
	chans []int
}

type concAction struct {
	label    string
	isRendez bool
	branchA  int
	edgeA    int
	branchB  int
	edgeB    int
}

func (a concAction) String() string { return a.label }

type concModel struct {
	branches []concBranchCFG
	chans    []concChanDef
}

func (m *concModel) Init() []concState {
	return []concState{{
		pcs:   make([]int, len(m.branches)),
		chans: make([]int, len(m.chans)),
	}}
}

func (m *concModel) allDone(s concState) bool {
	for b, br := range m.branches {
		if s.pcs[b] != br.doneNode {
			return false
		}
	}
	return true
}

func (m *concModel) Actions(s concState) []concAction {
	var acts []concAction
	for b, br := range m.branches {
		pc := s.pcs[b]
		if pc < 0 || pc >= len(br.edges) {
			continue
		}
		for ei, ed := range br.edges[pc] {
			switch ed.kind {
			case cEdgeDefault:
				acts = append(acts, concAction{
					label:   fmt.Sprintf("%s:alt_default", br.name),
					branchA: b,
					edgeA:   ei,
				})
			case cEdgeTimeout:
				acts = append(acts, concAction{
					label:   fmt.Sprintf("%s:alt_timeout", br.name),
					branchA: b,
					edgeA:   ei,
				})
			case cEdgeSend:
				ch := m.chans[ed.chanIdx]
				if ch.cap > 0 {
					if s.chans[ed.chanIdx] < ch.cap {
						acts = append(acts, concAction{
							label:   fmt.Sprintf("%s:send(%s)", br.name, ch.name),
							branchA: b,
							edgeA:   ei,
						})
					}
				} else {
					// Unbuffered rendezvous: pair with any other branch currently waiting to recv on same chan.
					for b2, br2 := range m.branches {
						if b2 == b {
							continue
						}
						pc2 := s.pcs[b2]
						if pc2 < 0 || pc2 >= len(br2.edges) {
							continue
						}
						for ei2, ed2 := range br2.edges[pc2] {
							if ed2.kind == cEdgeRecv && ed2.chanIdx == ed.chanIdx {
								acts = append(acts, concAction{
									label:    fmt.Sprintf("sync(%s->%s:%s)", br.name, br2.name, ch.name),
									isRendez: true,
									branchA:  b,
									edgeA:    ei,
									branchB:  b2,
									edgeB:    ei2,
								})
							}
						}
					}
				}
			case cEdgeRecv:
				ch := m.chans[ed.chanIdx]
				if ch.cap > 0 && s.chans[ed.chanIdx] > 0 {
					acts = append(acts, concAction{
						label:   fmt.Sprintf("%s:recv(%s)", br.name, ch.name),
						branchA: b,
						edgeA:   ei,
					})
				}
			}
		}
	}
	return acts
}

func (m *concModel) Step(s concState, a concAction) (concState, bool) {
	pcs := make([]int, len(s.pcs))
	copy(pcs, s.pcs)
	chans := make([]int, len(s.chans))
	copy(chans, s.chans)

	edA := m.branches[a.branchA].edges[s.pcs[a.branchA]][a.edgeA]
	if a.isRendez {
		edB := m.branches[a.branchB].edges[s.pcs[a.branchB]][a.edgeB]
		pcs[a.branchA] = edA.to
		pcs[a.branchB] = edB.to
		return concState{pcs: pcs, chans: chans}, true
	}

	switch edA.kind {
	case cEdgeDefault, cEdgeTimeout:
		pcs[a.branchA] = edA.to
		return concState{pcs: pcs, chans: chans}, true
	case cEdgeSend:
		ch := m.chans[edA.chanIdx]
		if ch.cap <= 0 || chans[edA.chanIdx] >= ch.cap {
			return s, false
		}
		chans[edA.chanIdx]++
		pcs[a.branchA] = edA.to
		return concState{pcs: pcs, chans: chans}, true
	case cEdgeRecv:
		ch := m.chans[edA.chanIdx]
		if ch.cap <= 0 || chans[edA.chanIdx] <= 0 {
			return s, false
		}
		chans[edA.chanIdx]--
		pcs[a.branchA] = edA.to
		return concState{pcs: pcs, chans: chans}, true
	default:
		return s, false
	}
}

func (m *concModel) Key(s concState) string {
	var sb strings.Builder
	sb.WriteString("pc=")
	for i, p := range s.pcs {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.Itoa(p))
	}
	if len(s.chans) > 0 {
		sb.WriteString(" ch=")
		for i, c := range s.chans {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Itoa(c))
		}
	}
	return sb.String()
}

func (m *concModel) Check(_ concState) error {
	return nil
}

// VerifyConcurrency analyzes every function containing `par`, `chan`, send, recv,
// or `alt` operations using exhaustive BFS state exploration (`ExploreModel`) to
// prove deadlock freedom and bounded channel occupancy.
func VerifyConcurrency(mod *ir.Module) *ConcurrencyReport {
	rep := &ConcurrencyReport{DeadlockFree: true}
	if mod == nil {
		return rep
	}
	rep.Module = mod.Package

	for _, fn := range mod.Funcs {
		if !funcUsesConcurrency(fn.Body) {
			continue
		}
		frep := verifyFuncConcurrency(fn)
		rep.Functions = append(rep.Functions, frep)
		rep.TotalStates += frep.StatesExplored
		rep.TotalEdges += frep.EdgesExplored
		if !frep.DeadlockFree {
			rep.DeadlockFree = false
		}
	}
	return rep
}

func funcUsesConcurrency(stmts []ir.Stmt) bool {
	found := false
	var walkExpr func(e ir.Expr)
	walkExpr = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch x := e.(type) {
		case *ir.ChanMake, *ir.RecvExpr:
			found = true
		case *ir.Unary:
			walkExpr(x.Operand)
		case *ir.Binary:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *ir.Cast:
			walkExpr(x.Src)
		case *ir.Call:
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *ir.IndexGet:
			walkExpr(x.Base)
			walkExpr(x.Index)
		}
	}
	var walkStmts func(list []ir.Stmt)
	walkStmts = func(list []ir.Stmt) {
		for _, s := range list {
			if found {
				return
			}
			switch st := s.(type) {
			case *ir.ParBlock, *ir.SendStmt, *ir.AltBlock:
				found = true
			case *ir.LocalSet:
				walkExpr(st.Val)
			case *ir.IndexSet:
				walkExpr(st.Base)
				walkExpr(st.Index)
				walkExpr(st.Val)
			case *ir.Eval:
				walkExpr(st.Expr)
			case *ir.Return:
				walkExpr(st.Val)
			case *ir.If:
				walkExpr(st.Cond)
				walkStmts(st.Then)
				walkStmts(st.Else)
			case *ir.ForRange:
				walkExpr(st.Start)
				walkExpr(st.End)
				walkStmts(st.Body)
			case *ir.While:
				walkExpr(st.Cond)
				walkStmts(st.Body)
			case *ir.ArenaBlock:
				walkStmts(st.Body)
			case *ir.RforkBlock:
				walkStmts(st.Body)
			case *ir.Defer:
				walkStmts(st.Body)
			case *ir.Switch:
				walkExpr(st.Scrutinee)
				for _, c := range st.Cases {
					walkStmts(c.Body)
				}
				walkStmts(st.Default)
			}
		}
	}
	walkStmts(stmts)
	return found
}

type chanCollector struct {
	fn        *ir.Func
	chans     []concChanDef
	localChan map[int]int
}

func newChanCollector(fn *ir.Func) *chanCollector {
	cc := &chanCollector{
		fn:        fn,
		localChan: make(map[int]int),
	}
	// Seed any parameters already typed as channels.
	for _, p := range fn.Params {
		if p.Type.Kind == ir.TypeChan {
			cc.ensureChan(p.ID, 1, false)
		}
	}
	cc.scanStmts(fn.Body)
	return cc
}

func (cc *chanCollector) ensureChan(localID, capVal int, boundedOK bool) int {
	if idx, ok := cc.localChan[localID]; ok {
		return idx
	}
	loc := cc.fn.LocalByID(localID)
	name := loc.RawName
	if name == "" {
		name = loc.Name
	}
	if name == "" {
		name = fmt.Sprintf("ch%d", localID)
	}
	idx := len(cc.chans)
	cc.chans = append(cc.chans, concChanDef{
		localID:   localID,
		name:      name,
		cap:       capVal,
		boundedOK: boundedOK,
	})
	cc.localChan[localID] = idx
	return idx
}

func (cc *chanCollector) scanStmts(stmts []ir.Stmt) {
	for _, s := range stmts {
		switch st := s.(type) {
		case *ir.LocalSet:
			if cm, ok := st.Val.(*ir.ChanMake); ok {
				capVal := 0
				boundedOK := true
				if cm.Cap != nil {
					if ci, okC := cm.Cap.(*ir.ConstInt); okC {
						capVal = int(ci.Val)
					} else {
						capVal = 1
						boundedOK = false
					}
				}
				cc.ensureChan(st.LocalID, capVal, boundedOK)
				continue
			}
			if lg, ok := st.Val.(*ir.LocalGet); ok {
				if idx, okC := cc.localChan[lg.LocalID]; okC {
					cc.localChan[st.LocalID] = idx
				}
			}
			cc.scanExpr(st.Val)
		case *ir.SendStmt:
			cc.resolveChanExpr(st.Channel)
			cc.scanExpr(st.Val)
		case *ir.AltBlock:
			for _, arm := range st.Arms {
				if arm.Channel != nil {
					cc.resolveChanExpr(arm.Channel)
				}
				cc.scanExpr(arm.SendVal)
				cc.scanStmts(arm.Body)
			}
		case *ir.ParBlock:
			for _, br := range st.Branches {
				cc.scanStmts(br)
			}
		case *ir.If:
			cc.scanExpr(st.Cond)
			cc.scanStmts(st.Then)
			cc.scanStmts(st.Else)
		case *ir.ForRange:
			cc.scanStmts(st.Body)
		case *ir.While:
			cc.scanExpr(st.Cond)
			cc.scanStmts(st.Body)
		case *ir.ArenaBlock:
			cc.scanStmts(st.Body)
		case *ir.RforkBlock:
			cc.scanStmts(st.Body)
		case *ir.Eval:
			cc.scanExpr(st.Expr)
		case *ir.Return:
			cc.scanExpr(st.Val)
		case *ir.Switch:
			for _, c := range st.Cases {
				cc.scanStmts(c.Body)
			}
			cc.scanStmts(st.Default)
		}
	}
}

func (cc *chanCollector) scanExpr(e ir.Expr) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *ir.RecvExpr:
		cc.resolveChanExpr(x.Channel)
	case *ir.Unary:
		cc.scanExpr(x.Operand)
	case *ir.Binary:
		cc.scanExpr(x.Left)
		cc.scanExpr(x.Right)
	case *ir.Cast:
		cc.scanExpr(x.Src)
	case *ir.Call:
		for _, a := range x.Args {
			cc.scanExpr(a)
		}
	}
}

func (cc *chanCollector) resolveChanExpr(e ir.Expr) (int, bool) {
	if e == nil {
		return -1, false
	}
	switch x := e.(type) {
	case *ir.LocalGet:
		if idx, ok := cc.localChan[x.LocalID]; ok {
			return idx, true
		}
		if x.Ty.Kind == ir.TypeChan {
			return cc.ensureChan(x.LocalID, 1, false), true
		}
	case *ir.Cast:
		return cc.resolveChanExpr(x.Src)
	}
	return -1, false
}

func verifyFuncConcurrency(fn *ir.Func) *FuncConcurrencyReport {
	start := time.Now()
	cc := newChanCollector(fn)
	frep := &FuncConcurrencyReport{
		FuncName:     fn.Name,
		DeadlockFree: true,
		Exhausted:    true,
	}

	// Collect all ParBlocks in function body (nested ParBlocks spawn additional concurrent branches).
	var parBlocks []*ir.ParBlock
	var findPars func(stmts []ir.Stmt)
	findPars = func(stmts []ir.Stmt) {
		for _, s := range stmts {
			switch st := s.(type) {
			case *ir.ParBlock:
				parBlocks = append(parBlocks, st)
			case *ir.If:
				findPars(st.Then)
				findPars(st.Else)
			case *ir.ForRange:
				findPars(st.Body)
			case *ir.While:
				findPars(st.Body)
			case *ir.ArenaBlock:
				findPars(st.Body)
			case *ir.RforkBlock:
				findPars(st.Body)
			case *ir.Switch:
				for _, c := range st.Cases {
					findPars(c.Body)
				}
				findPars(st.Default)
			}
		}
	}
	findPars(fn.Body)

	maxOcc := make([]int, len(cc.chans))
	if len(parBlocks) == 0 {
		// Single-threaded channel usage (e.g. send without matching recv on unbuffered chan).
		cfg, bounded := buildBranchCFG("main", fn.Body, cc)
		if !bounded {
			frep.Exhausted = false
		}
		if cfg.doneNode > 0 {
			parBlocks = append(parBlocks, &ir.ParBlock{Branches: [][]ir.Stmt{fn.Body}})
		}
	}

	for pIdx, pb := range parBlocks {
		var branches []concBranchCFG
		for bIdx, brStmts := range pb.Branches {
			name := fmt.Sprintf("b%d", bIdx)
			if len(parBlocks) > 1 {
				name = fmt.Sprintf("p%d_b%d", pIdx, bIdx)
			}
			cfg, exact := buildBranchCFG(name, brStmts, cc)
			if !exact {
				frep.Exhausted = false
			}
			branches = append(branches, cfg)
		}
		m := &concModel{branches: branches, chans: cc.chans}
		sp := ExploreModel(m, ExploreOptions{
			Name:          fn.Name,
			MaxStates:     50_000,
			MaxDepth:      500,
			CheckDeadlock: false, // checked cleanly below so terminal allDone states are accepted
		})
		frep.StatesExplored += len(sp.States)
		frep.EdgesExplored += sp.TotalEdges
		if !sp.Exhausted {
			frep.Exhausted = false
		}

		// Record peak channel occupancy across all explored reachable states.
		for _, s := range sp.States {
			for ci, occ := range s.chans {
				if occ > maxOcc[ci] {
					maxOcc[ci] = occ
				}
			}
		}

		// Detect shortest reachable deadlock state (not all branches done AND 0 enabled transitions).
		deadlockID := -1
		for id, s := range sp.States {
			if m.allDone(s) {
				continue
			}
			if len(sp.Edges[id]) == 0 {
				deadlockID = id
				break
			}
		}
		if deadlockID >= 0 {
			frep.DeadlockFree = false
			frep.DeadlockTrace = sp.Trace(deadlockID)
			frep.Reason = fmt.Sprintf("deadlock reached at %s (0 enabled transitions, active branches blocked)", sp.Keys[deadlockID])
			break
		}
	}

	for ci, ch := range cc.chans {
		frep.Channels = append(frep.Channels, ChanStats{
			Name:         ch.name,
			LocalID:      ch.localID,
			Capacity:     ch.cap,
			MaxOccupancy: maxOcc[ci],
			BoundedOK:    ch.boundedOK && maxOcc[ci] <= ch.cap,
		})
	}
	frep.Duration = time.Since(start)
	return frep
}

func buildBranchCFG(name string, stmts []ir.Stmt, cc *chanCollector) (concBranchCFG, bool) {
	cfg := concBranchCFG{
		name:  name,
		edges: [][]concEdge{nil}, // node 0 = entry
	}
	newNode := func() int {
		id := len(cfg.edges)
		cfg.edges = append(cfg.edges, nil)
		return id
	}
	exact := true

	var compileExpr func(cur int, e ir.Expr) int
	var compileStmts func(cur int, list []ir.Stmt) int

	compileExpr = func(cur int, e ir.Expr) int {
		if e == nil {
			return cur
		}
		switch x := e.(type) {
		case *ir.RecvExpr:
			if idx, ok := cc.resolveChanExpr(x.Channel); ok {
				nxt := newNode()
				cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeRecv, chanIdx: idx, to: nxt})
				return nxt
			}
		case *ir.Unary:
			return compileExpr(cur, x.Operand)
		case *ir.Binary:
			cur = compileExpr(cur, x.Left)
			return compileExpr(cur, x.Right)
		case *ir.Cast:
			return compileExpr(cur, x.Src)
		case *ir.Call:
			for _, a := range x.Args {
				cur = compileExpr(cur, a)
			}
		}
		return cur
	}

	isTimeoutArm := func(arm ir.AltArm) bool {
		if call, ok := arm.Channel.(*ir.Call); ok && isTimeoutCallName(call.FuncName) {
			return true
		}
		if call, ok := arm.SendVal.(*ir.Call); ok && isTimeoutCallName(call.FuncName) {
			return true
		}
		if len(arm.Body) > 0 {
			if ev, ok := arm.Body[0].(*ir.Eval); ok {
				if call, okC := ev.Expr.(*ir.Call); okC && isTimeoutCallName(call.FuncName) {
					return true
				}
			}
		}
		return false
	}

	compileStmts = func(cur int, list []ir.Stmt) int {
		for _, s := range list {
			switch st := s.(type) {
			case *ir.SendStmt:
				cur = compileExpr(cur, st.Val)
				if idx, ok := cc.resolveChanExpr(st.Channel); ok {
					nxt := newNode()
					cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeSend, chanIdx: idx, to: nxt})
					cur = nxt
				}
			case *ir.LocalSet:
				cur = compileExpr(cur, st.Val)
			case *ir.IndexSet:
				cur = compileExpr(cur, st.Base)
				cur = compileExpr(cur, st.Index)
				cur = compileExpr(cur, st.Val)
			case *ir.Eval:
				cur = compileExpr(cur, st.Expr)
			case *ir.Return:
				cur = compileExpr(cur, st.Val)
			case *ir.AltBlock:
				if len(st.Arms) == 0 {
					continue
				}
				join := newNode()
				for _, arm := range st.Arms {
					afterArm := newNode()
					switch {
					case arm.IsDefault:
						cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeDefault, to: afterArm})
					case isTimeoutArm(arm):
						cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeTimeout, to: afterArm})
					case arm.IsSend:
						if idx, ok := cc.resolveChanExpr(arm.Channel); ok {
							cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeSend, chanIdx: idx, to: afterArm})
						} else {
							cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeDefault, to: afterArm})
						}
					case arm.IsRecv:
						if idx, ok := cc.resolveChanExpr(arm.Channel); ok {
							cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeRecv, chanIdx: idx, to: afterArm})
						} else {
							cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeDefault, to: afterArm})
						}
					default:
						cfg.edges[cur] = append(cfg.edges[cur], concEdge{kind: cEdgeDefault, to: afterArm})
					}
					armEnd := compileStmts(afterArm, arm.Body)
					// Collapse armEnd -> join cleanly by copying empty armEnd forward edges or redirecting.
					if armEnd == afterArm {
						// Direct edge to join when arm body has no sync ops.
						last := len(cfg.edges[cur]) - 1
						cfg.edges[cur][last].to = join
					} else {
						// Redirect edges pointing to armEnd directly onto join.
						redirectCFGNode(&cfg, armEnd, join)
					}
				}
				cur = join
			case *ir.If:
				cur = compileExpr(cur, st.Cond)
				tEnd := compileStmts(cur, st.Then)
				eEnd := compileStmts(cur, st.Else)
				if tEnd == cur && eEnd == cur {
					continue
				}
				join := newNode()
				if tEnd != cur {
					redirectCFGNode(&cfg, tEnd, join)
				}
				if eEnd != cur {
					redirectCFGNode(&cfg, eEnd, join)
				}
				cur = join
			case *ir.ForRange:
				lo, okLo := constIntValue(st.Start)
				hi, okHi := constIntValue(st.End)
				if okLo && okHi {
					iters := hi - lo
					if st.Inclusive {
						iters++
					}
					if iters < 0 {
						iters = 0
					}
					if iters > 16 {
						iters = 16
						exact = false
					}
					for i := int64(0); i < iters; i++ {
						cur = compileStmts(cur, st.Body)
					}
				} else if funcUsesConcurrency(st.Body) {
					exact = false
					cur = compileStmts(cur, st.Body)
				}
			case *ir.While:
				if funcUsesConcurrency(st.Body) {
					exact = false
					cur = compileStmts(cur, st.Body)
				}
			case *ir.ArenaBlock:
				cur = compileStmts(cur, st.Body)
			case *ir.RforkBlock:
				cur = compileStmts(cur, st.Body)
			case *ir.Switch:
				cur = compileExpr(cur, st.Scrutinee)
				var ends []int
				for _, c := range st.Cases {
					end := compileStmts(cur, c.Body)
					if end != cur {
						ends = append(ends, end)
					}
				}
				if defEnd := compileStmts(cur, st.Default); defEnd != cur {
					ends = append(ends, defEnd)
				}
				if len(ends) > 0 {
					join := newNode()
					for _, e := range ends {
						redirectCFGNode(&cfg, e, join)
					}
					cur = join
				}
			}
		}
		return cur
	}

	end := compileStmts(0, stmts)
	cfg.doneNode = end
	return cfg, exact
}

func redirectCFGNode(cfg *concBranchCFG, from, to int) {
	for n := range cfg.edges {
		for ei := range cfg.edges[n] {
			if cfg.edges[n][ei].to == from {
				cfg.edges[n][ei].to = to
			}
		}
	}
}

func isTimeoutCallName(name string) bool {
	return name == "timeout" || name == "time::timeout" || name == "clock::timeout" || name == "chan::timeout"
}

func constIntValue(e ir.Expr) (int64, bool) {
	if e == nil {
		return 0, false
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		return int64(x.Val), true
	case *ir.Cast:
		return constIntValue(x.Src)
	}
	return 0, false
}

// ── Whole-Module Static Resource Budget Prover ────────────────────────────────

// ResourceBudget holds parsed `@budget(arena=..., threads=..., disk_write=...)` limits.
type ResourceBudget struct {
	HasArena       bool  `json:"has_arena,omitempty"`
	ArenaBytes     int64 `json:"arena_bytes,omitempty"`
	HasThreads     bool  `json:"has_threads,omitempty"`
	Threads        int   `json:"threads,omitempty"`
	HasDiskWrite   bool  `json:"has_disk_write,omitempty"`
	DiskWriteBytes int64 `json:"disk_write_bytes,omitempty"`
}

// BudgetViolation records one static resource-budget, mmap-leak, or fd-leak failure.
type BudgetViolation struct {
	FuncName string `json:"func_name"`
	Kind     string `json:"kind"` // "arena", "threads", "disk_write", "mmap_leak", "fd_leak"
	Limit    int64  `json:"limit,omitempty"`
	Actual   int64  `json:"actual,omitempty"`
	Message  string `json:"message"`
}

// FuncBudgetReport summarizes static resource usage and budget compliance for one function.
type FuncBudgetReport struct {
	FuncName       string            `json:"func_name"`
	Budget         ResourceBudget    `json:"budget,omitempty"`
	PeakArenaBytes int64             `json:"peak_arena_bytes"`
	MaxThreads     int               `json:"max_threads"`
	DiskWrites     bool              `json:"disk_writes,omitempty"`
	HasDiskCap     bool              `json:"has_disk_cap,omitempty"`
	HasMmapLeak    bool              `json:"has_mmap_leak,omitempty"`
	HasFDLeak      bool              `json:"has_fd_leak,omitempty"`
	OK             bool              `json:"ok"`
	Violations     []BudgetViolation `json:"violations,omitempty"`
}

// BudgetReport aggregates whole-module call-graph peak arena, thread, disk-write, and leak proofs.
type BudgetReport struct {
	Module         string              `json:"module"`
	OK             bool                `json:"ok"`
	PeakArenaBytes int64               `json:"peak_arena_bytes"`
	MaxThreads     int                 `json:"max_threads"`
	Functions      []*FuncBudgetReport `json:"functions,omitempty"`
	Violations     []BudgetViolation   `json:"violations,omitempty"`
}

// Format renders a compact human-readable resource budget summary.
func (r *BudgetReport) Format() string {
	if r == nil {
		return "budgets: <nil>"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "budgets(%s): ok=%v peak_arena=%dB max_threads=%d violations=%d\n",
		r.Module, r.OK, r.PeakArenaBytes, r.MaxThreads, len(r.Violations))
	for _, v := range r.Violations {
		fmt.Fprintf(&sb, "  [%s] %s: %s\n", v.Kind, v.FuncName, v.Message)
	}
	return sb.String()
}

// ParseResourceBudget parses `@budget(arena=..., threads=..., disk_write=...)` from attributes.
func ParseResourceBudget(attrs []string) ResourceBudget {
	var b ResourceBudget
	for _, raw := range attrs {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if !strings.HasPrefix(s, "budget(") || !strings.HasSuffix(s, ")") {
			continue
		}
		inner := s[len("budget(") : len(s)-1]
		for _, part := range strings.Split(inner, ",") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			k := strings.ToLower(strings.TrimSpace(kv[0]))
			v := strings.TrimSpace(kv[1])
			switch k {
			case "arena", "arena_bytes":
				if n, ok := parseByteUnit(v); ok {
					b.HasArena = true
					b.ArenaBytes = n
				}
			case "threads", "max_threads":
				if n, err := strconv.Atoi(strings.ReplaceAll(v, "_", "")); err == nil && n >= 0 {
					b.HasThreads = true
					b.Threads = n
				}
			case "disk_write", "disk_write_bytes":
				if n, ok := parseByteUnit(v); ok {
					b.HasDiskWrite = true
					b.DiskWriteBytes = n
				}
			}
		}
	}
	return b
}

func parseByteUnit(raw string) (int64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if s == "" {
		return 0, false
	}
	split := len(s)
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			split = i
			break
		}
	}
	num, err := strconv.ParseInt(s[:split], 10, 64)
	if err != nil || num < 0 {
		return 0, false
	}
	unit := strings.ToLower(strings.TrimSpace(s[split:]))
	mult := int64(1)
	switch unit {
	case "", "b":
		mult = 1
	case "kb":
		mult = 1_000
	case "kib":
		mult = 1024
	case "mb":
		mult = 1_000_000
	case "mib":
		mult = 1024 * 1024
	case "gb":
		mult = 1_000_000_000
	case "gib":
		mult = 1024 * 1024 * 1024
	default:
		return 0, false
	}
	return num * mult, true
}

// VerifyResourceBudgets statically computes whole-module call-graph peak arena
// bytes, peak concurrent thread counts, mmap/fd leak checks, and disk-write caps.
func VerifyResourceBudgets(mod *ir.Module) *BudgetReport {
	rep := &BudgetReport{OK: true, MaxThreads: 1}
	if mod == nil {
		return rep
	}
	rep.Module = mod.Package

	fnByName := make(map[string]*ir.Func, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		fnByName[fn.Name] = fn
	}

	arenaMemo := make(map[string]int64, len(mod.Funcs))
	threadMemo := make(map[string]int, len(mod.Funcs))
	diskMemo := make(map[string]bool, len(mod.Funcs))

	var peakArenaFn func(fn *ir.Func, visiting map[string]bool) int64
	var peakArenaStmts func(stmts []ir.Stmt, visiting map[string]bool) int64
	var peakArenaExpr func(e ir.Expr, visiting map[string]bool) int64

	peakArenaExpr = func(e ir.Expr, visiting map[string]bool) int64 {
		if e == nil {
			return 0
		}
		var best int64
		switch x := e.(type) {
		case *ir.Call:
			for _, a := range x.Args {
				if v := peakArenaExpr(a, visiting); v > best {
					best = v
				}
			}
			if callee := fnByName[x.FuncName]; callee != nil {
				if v := peakArenaFn(callee, visiting); v > best {
					best = v
				}
			}
		case *ir.Unary:
			return peakArenaExpr(x.Operand, visiting)
		case *ir.Binary:
			l := peakArenaExpr(x.Left, visiting)
			r := peakArenaExpr(x.Right, visiting)
			if l > r {
				return l
			}
			return r
		case *ir.Cast:
			return peakArenaExpr(x.Src, visiting)
		case *ir.IndexGet:
			l := peakArenaExpr(x.Base, visiting)
			r := peakArenaExpr(x.Index, visiting)
			if l > r {
				return l
			}
			return r
		}
		return best
	}

	peakArenaStmts = func(stmts []ir.Stmt, visiting map[string]bool) int64 {
		var best int64
		for _, s := range stmts {
			var cur int64
			switch st := s.(type) {
			case *ir.ArenaBlock:
				own, _ := constIntValue(st.Capacity)
				if own < 0 {
					own = 0
				}
				inner := peakArenaStmts(st.Body, visiting)
				cur = own + inner
			case *ir.LocalSet:
				cur = peakArenaExpr(st.Val, visiting)
			case *ir.IndexSet:
				cur = max(peakArenaExpr(st.Base, visiting), max(peakArenaExpr(st.Index, visiting), peakArenaExpr(st.Val, visiting)))
			case *ir.Eval:
				cur = peakArenaExpr(st.Expr, visiting)
			case *ir.Return:
				cur = peakArenaExpr(st.Val, visiting)
			case *ir.If:
				cur = max(peakArenaExpr(st.Cond, visiting), max(peakArenaStmts(st.Then, visiting), peakArenaStmts(st.Else, visiting)))
			case *ir.ForRange:
				cur = peakArenaStmts(st.Body, visiting)
			case *ir.While:
				cur = max(peakArenaExpr(st.Cond, visiting), peakArenaStmts(st.Body, visiting))
			case *ir.RforkBlock:
				cur = peakArenaStmts(st.Body, visiting)
			case *ir.Defer:
				cur = peakArenaStmts(st.Body, visiting)
			case *ir.ParBlock:
				// Parallel branches hold their arenas concurrently!
				for _, br := range st.Branches {
					cur += peakArenaStmts(br, visiting)
				}
			case *ir.Switch:
				cur = peakArenaExpr(st.Scrutinee, visiting)
				for _, c := range st.Cases {
					cur = max(cur, peakArenaStmts(c.Body, visiting))
				}
				cur = max(cur, peakArenaStmts(st.Default, visiting))
			case *ir.AltBlock:
				for _, arm := range st.Arms {
					cur = max(cur, peakArenaStmts(arm.Body, visiting))
				}
			}
			if cur > best {
				best = cur
			}
		}
		return best
	}

	peakArenaFn = func(fn *ir.Func, visiting map[string]bool) int64 {
		if v, ok := arenaMemo[fn.Name]; ok {
			return v
		}
		if visiting[fn.Name] {
			return 0
		}
		visiting[fn.Name] = true
		p := peakArenaStmts(fn.Body, visiting)
		delete(visiting, fn.Name)
		arenaMemo[fn.Name] = p
		return p
	}

	var maxThreadsFn func(fn *ir.Func, visiting map[string]bool) int
	var maxThreadsStmts func(stmts []ir.Stmt, visiting map[string]bool) int
	var maxThreadsExpr func(e ir.Expr, visiting map[string]bool) int

	maxThreadsExpr = func(e ir.Expr, visiting map[string]bool) int {
		if e == nil {
			return 1
		}
		best := 1
		switch x := e.(type) {
		case *ir.Call:
			for _, a := range x.Args {
				if v := maxThreadsExpr(a, visiting); v > best {
					best = v
				}
			}
			if callee := fnByName[x.FuncName]; callee != nil {
				if v := maxThreadsFn(callee, visiting); v > best {
					best = v
				}
			}
		case *ir.Unary:
			return maxThreadsExpr(x.Operand, visiting)
		case *ir.Binary:
			return max(maxThreadsExpr(x.Left, visiting), maxThreadsExpr(x.Right, visiting))
		}
		return best
	}

	maxThreadsStmts = func(stmts []ir.Stmt, visiting map[string]bool) int {
		best := 1
		for _, s := range stmts {
			cur := 1
			switch st := s.(type) {
			case *ir.ParBlock:
				cur = 0
				for _, br := range st.Branches {
					cur += max(1, maxThreadsStmts(br, visiting))
				}
				if cur == 0 {
					cur = 1
				}
			case *ir.LocalSet:
				cur = maxThreadsExpr(st.Val, visiting)
			case *ir.Eval:
				cur = maxThreadsExpr(st.Expr, visiting)
			case *ir.Return:
				cur = maxThreadsExpr(st.Val, visiting)
			case *ir.If:
				cur = max(maxThreadsExpr(st.Cond, visiting), max(maxThreadsStmts(st.Then, visiting), maxThreadsStmts(st.Else, visiting)))
			case *ir.ForRange:
				cur = maxThreadsStmts(st.Body, visiting)
			case *ir.While:
				cur = max(maxThreadsExpr(st.Cond, visiting), maxThreadsStmts(st.Body, visiting))
			case *ir.ArenaBlock:
				cur = maxThreadsStmts(st.Body, visiting)
			case *ir.RforkBlock:
				cur = maxThreadsStmts(st.Body, visiting)
			case *ir.Defer:
				cur = maxThreadsStmts(st.Body, visiting)
			case *ir.Switch:
				for _, c := range st.Cases {
					cur = max(cur, maxThreadsStmts(c.Body, visiting))
				}
				cur = max(cur, maxThreadsStmts(st.Default, visiting))
			case *ir.AltBlock:
				for _, arm := range st.Arms {
					cur = max(cur, maxThreadsStmts(arm.Body, visiting))
				}
			}
			if cur > best {
				best = cur
			}
		}
		return best
	}
	// Fix while recursion cleanly using closure wrapper.
	maxThreadsFn = func(fn *ir.Func, visiting map[string]bool) int {
		if v, ok := threadMemo[fn.Name]; ok {
			return v
		}
		if visiting[fn.Name] {
			return 1
		}
		visiting[fn.Name] = true
		p := maxThreadsStmts(fn.Body, visiting)
		delete(visiting, fn.Name)
		threadMemo[fn.Name] = p
		return p
	}

	var fnDiskWrites func(fn *ir.Func, visiting map[string]bool) bool
	fnDiskWrites = func(fn *ir.Func, visiting map[string]bool) bool {
		if v, ok := diskMemo[fn.Name]; ok {
			return v
		}
		if visiting[fn.Name] {
			return false
		}
		visiting[fn.Name] = true
		found := false
		walkCalls(fn.Body, func(c *ir.Call) {
			if c.FuncName == "fs::write_file" || c.FuncName == "plan9::write_file" || c.FuncName == "fs::write" {
				found = true
			} else if callee := fnByName[c.FuncName]; callee != nil {
				if fnDiskWrites(callee, visiting) {
					found = true
				}
			}
		})
		delete(visiting, fn.Name)
		diskMemo[fn.Name] = found
		return found
	}

	for _, fn := range mod.Funcs {
		budget := ParseResourceBudget(fn.Attrs)
		peakArena := peakArenaFn(fn, map[string]bool{})
		maxThr := maxThreadsFn(fn, map[string]bool{})
		writesDisk := fnDiskWrites(fn, map[string]bool{})
		hasDiskCap := budget.HasDiskWrite
		var setDiskLimit int64
		hasSetDiskLimit := false
		var mmapCount, munmapCount int
		var openIDs = make(map[int]bool)
		var clunkIDs = make(map[int]bool)

		walkCalls(fn.Body, func(c *ir.Call) {
			switch c.FuncName {
			case "disk::set_write_budget":
				hasDiskCap = true
				if len(c.Args) >= 1 {
					if v, ok := constIntValue(c.Args[0]); ok {
						setDiskLimit = v
						hasSetDiskLimit = true
					}
				}
			case "fs::mmap_ro":
				mmapCount++
			case "fs::munmap":
				munmapCount++
			case "plan9::clunk", "p9::clunk":
				if len(c.Args) >= 1 {
					if lg, ok := c.Args[0].(*ir.LocalGet); ok {
						clunkIDs[lg.LocalID] = true
					}
				}
			}
		})
		walkLocalOpens(fn.Body, openIDs)
		fdLeak := false
		for id := range openIDs {
			if !clunkIDs[id] {
				fdLeak = true
				break
			}
		}
		mmapLeak := mmapCount > 0 && munmapCount < mmapCount

		frep := &FuncBudgetReport{
			FuncName:       fn.Name,
			Budget:         budget,
			PeakArenaBytes: peakArena,
			MaxThreads:     maxThr,
			DiskWrites:     writesDisk,
			HasDiskCap:     hasDiskCap,
			HasMmapLeak:    mmapLeak,
			HasFDLeak:      fdLeak,
			OK:             true,
		}
		addViol := func(v BudgetViolation) {
			frep.OK = false
			frep.Violations = append(frep.Violations, v)
			rep.OK = false
			rep.Violations = append(rep.Violations, v)
		}

		if budget.HasArena && peakArena > budget.ArenaBytes {
			addViol(BudgetViolation{
				FuncName: fn.Name,
				Kind:     "arena",
				Limit:    budget.ArenaBytes,
				Actual:   peakArena,
				Message:  fmt.Sprintf("call-graph peak arena %d B exceeds @budget(arena=%d B)", peakArena, budget.ArenaBytes),
			})
		}
		if budget.HasThreads && maxThr > budget.Threads {
			addViol(BudgetViolation{
				FuncName: fn.Name,
				Kind:     "threads",
				Limit:    int64(budget.Threads),
				Actual:   int64(maxThr),
				Message:  fmt.Sprintf("peak concurrent threads %d exceeds @budget(threads=%d)", maxThr, budget.Threads),
			})
		}
		if writesDisk && !hasDiskCap {
			addViol(BudgetViolation{
				FuncName: fn.Name,
				Kind:     "disk_write",
				Message:  fmt.Sprintf("function performs disk writes without @budget(disk_write=...) or disk::set_write_budget(...)"),
			})
		}
		if budget.HasDiskWrite && hasSetDiskLimit && setDiskLimit > budget.DiskWriteBytes {
			addViol(BudgetViolation{
				FuncName: fn.Name,
				Kind:     "disk_write",
				Limit:    budget.DiskWriteBytes,
				Actual:   setDiskLimit,
				Message:  fmt.Sprintf("disk::set_write_budget(%d B) exceeds @budget(disk_write=%d B)", setDiskLimit, budget.DiskWriteBytes),
			})
		}
		if mmapLeak {
			addViol(BudgetViolation{
				FuncName: fn.Name,
				Kind:     "mmap_leak",
				Limit:    int64(mmapCount),
				Actual:   int64(munmapCount),
				Message:  fmt.Sprintf("%d fs::mmap_ro call(s) with only %d matching fs::munmap call(s)", mmapCount, munmapCount),
			})
		}
		if fdLeak {
			addViol(BudgetViolation{
				FuncName: fn.Name,
				Kind:     "fd_leak",
				Message:  "opened Plan 9 Fid local is not clunked on all paths",
			})
		}

		if peakArena > rep.PeakArenaBytes {
			rep.PeakArenaBytes = peakArena
		}
		if maxThr > rep.MaxThreads {
			rep.MaxThreads = maxThr
		}
		rep.Functions = append(rep.Functions, frep)
	}

	sort.Slice(rep.Violations, func(i, j int) bool {
		if rep.Violations[i].FuncName != rep.Violations[j].FuncName {
			return rep.Violations[i].FuncName < rep.Violations[j].FuncName
		}
		return rep.Violations[i].Kind < rep.Violations[j].Kind
	})
	return rep
}

func walkCalls(stmts []ir.Stmt, visit func(*ir.Call)) {
	var walkExpr func(e ir.Expr)
	walkExpr = func(e ir.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ir.Call:
			visit(x)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *ir.Unary:
			walkExpr(x.Operand)
		case *ir.Binary:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *ir.Cast:
			walkExpr(x.Src)
		case *ir.IndexGet:
			walkExpr(x.Base)
			walkExpr(x.Index)
		case *ir.TryExpr:
			walkExpr(x.Operand)
		}
	}
	var walkStmts func(list []ir.Stmt)
	walkStmts = func(list []ir.Stmt) {
		for _, s := range list {
			switch st := s.(type) {
			case *ir.LocalSet:
				walkExpr(st.Val)
			case *ir.IndexSet:
				walkExpr(st.Base)
				walkExpr(st.Index)
				walkExpr(st.Val)
			case *ir.Eval:
				walkExpr(st.Expr)
			case *ir.Return:
				walkExpr(st.Val)
			case *ir.If:
				walkExpr(st.Cond)
				walkStmts(st.Then)
				walkStmts(st.Else)
			case *ir.ForRange:
				walkExpr(st.Start)
				walkExpr(st.End)
				walkStmts(st.Body)
			case *ir.While:
				walkExpr(st.Cond)
				walkStmts(st.Body)
			case *ir.ArenaBlock:
				walkStmts(st.Body)
			case *ir.RforkBlock:
				walkStmts(st.Body)
			case *ir.Defer:
				walkStmts(st.Body)
			case *ir.ParBlock:
				for _, br := range st.Branches {
					walkStmts(br)
				}
			case *ir.Switch:
				walkExpr(st.Scrutinee)
				for _, c := range st.Cases {
					walkStmts(c.Body)
				}
				walkStmts(st.Default)
			case *ir.AltBlock:
				for _, arm := range st.Arms {
					walkExpr(arm.Channel)
					walkExpr(arm.SendVal)
					walkStmts(arm.Body)
				}
			}
		}
	}
	walkStmts(stmts)
}

func walkLocalOpens(stmts []ir.Stmt, opened map[int]bool) {
	var walkStmts func(list []ir.Stmt)
	walkStmts = func(list []ir.Stmt) {
		for _, s := range list {
			switch st := s.(type) {
			case *ir.LocalSet:
				call, ok := st.Val.(*ir.Call)
				if !ok {
					if tr, okT := st.Val.(*ir.TryExpr); okT {
						call, ok = tr.Operand.(*ir.Call)
					}
				}
				if ok && (call.FuncName == "plan9::open" || call.FuncName == "p9::open") {
					opened[st.LocalID] = true
				}
			case *ir.If:
				walkStmts(st.Then)
				walkStmts(st.Else)
			case *ir.ForRange:
				walkStmts(st.Body)
			case *ir.While:
				walkStmts(st.Body)
			case *ir.ArenaBlock:
				walkStmts(st.Body)
			case *ir.RforkBlock:
				walkStmts(st.Body)
			case *ir.Defer:
				walkStmts(st.Body)
			case *ir.ParBlock:
				for _, br := range st.Branches {
					walkStmts(br)
				}
			case *ir.Switch:
				for _, c := range st.Cases {
					walkStmts(c.Body)
				}
				walkStmts(st.Default)
			}
		}
	}
	walkStmts(stmts)
}
