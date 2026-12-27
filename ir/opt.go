package ir

import (
	"fmt"
	"math"
	"strings"
)

// ElisionProof attaches a static safety proof from an external verifier to a MIR site.
// BranchConst, when non-zero on a `cond#N` site, marks a proven-constant branch
// (+1 always true, -1 always false) so OptimizeModule folds the guard branch away.
type ElisionProof struct {
	Op              string `json:"op"`
	Site            string `json:"site"`
	ProofMethod     string `json:"proof_method"`
	LeanTheoremHash string `json:"lean_theorem_hash,omitempty"`
	BranchConst     int8   `json:"branch_const,omitempty"`
}

// ElisionSiteKey returns the canonical map key used in OptOptions.ElisionHints.
func ElisionSiteKey(fnName, site string) string {
	return fnName + ":" + site
}

// OptOptions configures the pure in-memory Typed MIR optimizer.
type OptOptions struct {
	MaxPasses    int                     // Maximum fixed-point iterations (defaults to 8 when <= 0).
	EnableDCE    bool                    // Enables call-graph dead-function elimination for unreachable private helpers.
	KeepFuncs    map[string]bool         // Additional root function names preserved when EnableDCE is true.
	ElisionHints map[string]ElisionProof // Optional verifier-supplied check-elision proofs keyed by ElisionSiteKey.
}

// OptStats summarizes deterministic optimizations performed by OptimizeModule.
type OptStats struct {
	Passes           int `json:"passes"`
	FoldedExprs      int `json:"folded_exprs"`
	PrunedBranches   int `json:"pruned_branches"`
	EliminatedStmts  int `json:"eliminated_stmts"`
	EliminatedFuncs  int `json:"eliminated_funcs"`
	PropagatedCopies int `json:"propagated_copies"`
	GuardsElided     int `json:"guards_elided"`
	ProvenBounds     int `json:"proven_bounds"`
}

func (s OptStats) totalChanges() int {
	return s.FoldedExprs + s.PrunedBranches + s.EliminatedStmts + s.EliminatedFuncs + s.PropagatedCopies + s.GuardsElided
}

// OptimizeModule runs pure deterministic fixed-point optimizations over mod in place.
// It performs no I/O, preserves side effects, wrapping integer semantics, Plan 9 `Uses`
// capability rows, `@requires`/`@ensures` guards, `AssertFacts`, `Defer`, `ArenaBlock`,
// `RforkBlock`, `ParBlock`, and `AltBlock` boundaries.
func OptimizeModule(mod *Module, opts ...OptOptions) OptStats {
	var stats OptStats
	if mod == nil {
		return stats
	}
	var opt OptOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	maxPasses := opt.MaxPasses
	if maxPasses <= 0 {
		maxPasses = 8
	}

	// Stamp verifier check-elision hints once against original pre-opt site indices
	// so fixed-point pruning cannot shift occurrence counters on subsequent passes.
	if len(opt.ElisionHints) > 0 {
		for _, fn := range mod.Funcs {
			if fn == nil || len(fn.Body) == 0 {
				continue
			}
			applyElisionHints(fn, opt.ElisionHints, &stats)
		}
	}

	for pass := 0; pass < maxPasses; pass++ {
		before := stats.totalChanges()
		stats.Passes++

		for _, fn := range mod.Funcs {
			if fn == nil || len(fn.Body) == 0 {
				continue
			}
			fopt := newFuncOpt(fn, &stats)
			fn.Body = fopt.optBlock(fn.Body, newPropEnv())
		}

		if opt.EnableDCE {
			removed := eliminateDeadFuncs(mod, opt.KeepFuncs)
			stats.EliminatedFuncs += removed
		}

		if stats.totalChanges() == before {
			break
		}
	}
	return stats
}

type propEnv struct {
	vals map[int]Expr
	deps map[int]map[int]struct{} // srcLocalID -> set of dstLocalIDs aliased to LocalGet{srcLocalID}
}

func newPropEnv() propEnv {
	return propEnv{
		vals: make(map[int]Expr),
		deps: make(map[int]map[int]struct{}),
	}
}

func (e propEnv) clone() propEnv {
	out := propEnv{
		vals: make(map[int]Expr, len(e.vals)),
		deps: make(map[int]map[int]struct{}, len(e.deps)),
	}
	for k, v := range e.vals {
		out.vals[k] = v
	}
	for src, dsts := range e.deps {
		cp := make(map[int]struct{}, len(dsts))
		for d := range dsts {
			cp[d] = struct{}{}
		}
		out.deps[src] = cp
	}
	return out
}

func (e propEnv) set(dst int, val Expr) {
	if prev, ok := e.vals[dst]; ok {
		if lg, ok2 := prev.(*LocalGet); ok2 {
			if ds := e.deps[lg.LocalID]; ds != nil {
				delete(ds, dst)
				if len(ds) == 0 {
					delete(e.deps, lg.LocalID)
				}
			}
		}
	}
	e.vals[dst] = val
	if lg, ok := val.(*LocalGet); ok {
		ds := e.deps[lg.LocalID]
		if ds == nil {
			ds = make(map[int]struct{})
			e.deps[lg.LocalID] = ds
		}
		ds[dst] = struct{}{}
	}
}

func (e propEnv) clear() {
	clear(e.vals)
	clear(e.deps)
}

func (e propEnv) invalidateLocal(id int) {
	if prev, ok := e.vals[id]; ok {
		delete(e.vals, id)
		if lg, ok2 := prev.(*LocalGet); ok2 {
			if ds := e.deps[lg.LocalID]; ds != nil {
				delete(ds, id)
				if len(ds) == 0 {
					delete(e.deps, lg.LocalID)
				}
			}
		}
	}
	if ds := e.deps[id]; ds != nil {
		for dst := range ds {
			delete(e.vals, dst)
		}
		delete(e.deps, id)
	}
}

func isCopyPropScalarType(t Type) bool {
	switch t.EffectiveKind() {
	case TypeBool,
		TypeU8, TypeI8, TypeU16, TypeI16,
		TypeU32, TypeI32, TypeU64, TypeI64,
		TypeU128, TypeI128,
		TypeUsize, TypeIsize,
		TypeF32, TypeF64,
		TypeDuration, TypeBytes, TypeMoney,
		TypeStr:
		return true
	default:
		// Never copy-prop structs, arrays, slices, pointers, refs, enums, or vectors
		// so aggregate mutations (e.g. `b = a; b.field = 1`) cannot redirect writes to `a`.
		return false
	}
}

type funcOpt struct {
	fn        *Func
	stats     *OptStats
	addrTaken map[int]bool
	nonProp   map[int]bool // params, loop vars, alt bindings, arena vars, par-mutated vars
	defCounts map[int]int
}

func newFuncOpt(fn *Func, stats *OptStats) *funcOpt {
	fo := &funcOpt{
		fn:        fn,
		stats:     stats,
		addrTaken: make(map[int]bool),
		nonProp:   make(map[int]bool),
		defCounts: make(map[int]int),
	}
	for _, p := range fn.Params {
		fo.nonProp[p.ID] = true
	}
	fo.scanStmts(fn.Body, false)
	return fo
}

func (fo *funcOpt) scanStmts(stmts []Stmt, inConcurrentOrDefer bool) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *LocalSet:
			fo.defCounts[s.LocalID]++
			if inConcurrentOrDefer {
				fo.nonProp[s.LocalID] = true
			}
			fo.scanExpr(s.Val)
		case *GlobalSet:
			fo.scanExpr(s.Val)
		case *FieldSet:
			fo.scanExpr(s.Base)
			fo.scanExpr(s.Val)
		case *IndexSet:
			fo.scanExpr(s.Base)
			fo.scanExpr(s.Index)
			fo.scanExpr(s.Val)
		case *MemStore:
			fo.scanExpr(s.Addr)
			fo.scanExpr(s.Val)
		case *SimdStore:
			fo.scanExpr(s.Base)
			fo.scanExpr(s.Index)
			fo.scanExpr(s.Value)
			fo.scanExpr(s.Mask)
		case *MemCopy:
			fo.scanExpr(s.Dst)
			fo.scanExpr(s.Src)
			fo.scanExpr(s.Len)
		case *MemZero:
			fo.scanExpr(s.Dst)
			fo.scanExpr(s.Len)
		case *HostSetProp:
			fo.addrTaken[s.ObjLocalID] = true
			fo.nonProp[s.ObjLocalID] = true
			fo.scanExpr(s.Val)
		case *HostSetIndex:
			fo.addrTaken[s.ObjLocalID] = true
			fo.nonProp[s.ObjLocalID] = true
			fo.scanExpr(s.Index)
			fo.scanExpr(s.Val)
		case *If:
			fo.scanExpr(s.Cond)
			fo.scanStmts(s.Then, inConcurrentOrDefer)
			fo.scanStmts(s.Else, inConcurrentOrDefer)
		case *While:
			fo.scanExpr(s.Cond)
			fo.scanStmts(s.Body, inConcurrentOrDefer)
		case *ForRange:
			fo.nonProp[s.ItemID] = true
			fo.scanExpr(s.Start)
			fo.scanExpr(s.End)
			fo.scanStmts(s.Body, inConcurrentOrDefer)
		case *Switch:
			fo.scanExpr(s.Scrutinee)
			for _, c := range s.Cases {
				fo.scanStmts(c.Body, inConcurrentOrDefer)
			}
			fo.scanStmts(s.Default, inConcurrentOrDefer)
		case *Return:
			fo.scanExpr(s.Val)
		case *Fail:
			fo.scanExpr(s.Val)
		case *Defer:
			fo.scanStmts(s.Body, true)
		case *ArenaBlock:
			if s.LocalID >= 0 {
				fo.nonProp[s.LocalID] = true
			}
			fo.scanExpr(s.Capacity)
			fo.scanStmts(s.Body, inConcurrentOrDefer)
		case *RforkBlock:
			fo.scanExpr(s.Flags)
			fo.scanStmts(s.Body, inConcurrentOrDefer)
		case *MountStmt:
			fo.scanExpr(s.Source)
			fo.scanExpr(s.Target)
			fo.scanExpr(s.Flags)
		case *BindStmt:
			fo.scanExpr(s.Source)
			fo.scanExpr(s.Target)
			fo.scanExpr(s.Flags)
		case *ParBlock:
			for _, br := range s.Branches {
				fo.scanStmts(br, true)
			}
		case *AltBlock:
			for _, arm := range s.Arms {
				if arm.BindID >= 0 {
					fo.nonProp[arm.BindID] = true
				}
				fo.scanExpr(arm.Channel)
				fo.scanExpr(arm.SendVal)
				fo.scanStmts(arm.Body, true)
			}
		case *SendStmt:
			fo.scanExpr(s.Channel)
			fo.scanExpr(s.Val)
		case *CapRevoke:
			fo.scanExpr(s.Grant)
		case *CapClunk:
			fo.scanExpr(s.Grant)
		case *Eval:
			fo.scanExpr(s.Expr)
		}
	}
}

func (fo *funcOpt) scanExpr(e Expr) {
	if e == nil {
		return
	}
	switch ex := e.(type) {
	case *Unary:
		if ex.Op == "&" || ex.Op == "&mut" {
			if lg, ok := ex.Operand.(*LocalGet); ok {
				fo.addrTaken[lg.LocalID] = true
				fo.nonProp[lg.LocalID] = true
			}
		}
		fo.scanExpr(ex.Operand)
	case *Binary:
		fo.scanExpr(ex.Left)
		fo.scanExpr(ex.Right)
	case *Cast:
		fo.scanExpr(ex.Src)
	case *FieldGet:
		fo.scanExpr(ex.Base)
	case *IndexGet:
		fo.scanExpr(ex.Base)
		fo.scanExpr(ex.Index)
	case *StructLit:
		for _, f := range ex.Fields {
			fo.scanExpr(f.Val)
		}
	case *ArrayLit:
		for _, el := range ex.Elems {
			fo.scanExpr(el)
		}
	case *TupleLit:
		for _, el := range ex.Elems {
			fo.scanExpr(el)
		}
	case *TupleGet:
		fo.scanExpr(ex.Base)
	case *CapAcquire:
	case *CapInvoke:
		fo.scanExpr(ex.Grant)
		for _, a := range ex.Args {
			fo.scanExpr(a)
		}
	case *CapDelegate:
		fo.scanExpr(ex.Grant)
	case *MakeEnum:
		for _, p := range ex.Payload {
			fo.scanExpr(p)
		}
	case *TagOf:
		fo.scanExpr(ex.Val)
	case *MemLoad:
		fo.scanExpr(ex.Addr)
	case *MemEq:
		fo.scanExpr(ex.A)
		fo.scanExpr(ex.B)
		fo.scanExpr(ex.Len)
	case *SliceMake:
		fo.scanExpr(ex.Ptr)
		fo.scanExpr(ex.Len)
	case *SlicePtr:
		fo.scanExpr(ex.Slice)
	case *SliceLen:
		fo.scanExpr(ex.Slice)
	case *SliceSub:
		fo.scanExpr(ex.Slice)
		fo.scanExpr(ex.Start)
		fo.scanExpr(ex.End)
	case *SimdOp:
		for _, a := range ex.Args {
			fo.scanExpr(a)
		}
		fo.scanExpr(ex.Active)
	case *MathUnary:
		fo.scanExpr(ex.Arg)
	case *MathBinary:
		fo.scanExpr(ex.A)
		fo.scanExpr(ex.B)
	case *MulHigh:
		fo.scanExpr(ex.Left)
		fo.scanExpr(ex.Right)
	case *Call:
		for _, a := range ex.Args {
			fo.scanExpr(a)
		}
	case *ChanMake:
		fo.scanExpr(ex.Cap)
	case *RecvExpr:
		fo.scanExpr(ex.Channel)
	case *TryExpr:
		fo.scanExpr(ex.Operand)
		fo.scanExpr(ex.TraceBuf)
	case *ResultMake:
		fo.scanExpr(ex.Value)
	case *ResultTag:
		fo.scanExpr(ex.Base)
	case *ResultPayload:
		fo.scanExpr(ex.Base)
	case *HostGetProp:
		fo.scanExpr(ex.Obj)
	case *HostGetIndex:
		fo.scanExpr(ex.Obj)
		fo.scanExpr(ex.Index)
	case *HostCallMethod:
		fo.scanExpr(ex.Obj)
		for _, a := range ex.Args {
			fo.scanExpr(a)
		}
	case *HostCallValue:
		fo.scanExpr(ex.Callee)
		for _, a := range ex.Args {
			fo.scanExpr(a)
		}
	case *JSIntrinsic:
		for _, a := range ex.Args {
			fo.scanExpr(a)
		}
	}
}

func (fo *funcOpt) canPropagate(id int, val Expr) bool {
	if fo.addrTaken[id] || fo.nonProp[id] || fo.defCounts[id] != 1 {
		return false
	}
	loc := fo.fn.LocalByID(id)
	if !isCopyPropScalarType(loc.Type) || !loc.Type.Equal(val.Type()) {
		return false
	}
	switch v := val.(type) {
	case *ConstInt, *ConstInt128, *ConstFloat, *ConstBool, *ConstStr:
		return true
	case *LocalGet:
		return !fo.addrTaken[v.LocalID] && !fo.nonProp[v.LocalID] && v.LocalID != id && isCopyPropScalarType(v.Ty)
	default:
		return false
	}
}

func (fo *funcOpt) optBlock(stmts []Stmt, env propEnv) []Stmt {
	out := make([]Stmt, 0, len(stmts))
	for i, st := range stmts {
		switch s := st.(type) {
		case *LocalSet:
			s.Val = fo.optExpr(s.Val, env)
			env.invalidateLocal(s.LocalID)
			if fo.canPropagate(s.LocalID, s.Val) {
				env.set(s.LocalID, cloneConstOrLocal(s.Val))
			}
			out = append(out, s)

		case *GlobalSet:
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)

		case *FieldSet:
			// Never rewrite write-destination base through copy propagation.
			if lg, ok := s.Base.(*LocalGet); ok {
				env.invalidateLocal(lg.LocalID)
			} else {
				s.Base = fo.optExpr(s.Base, env)
			}
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)

		case *IndexSet:
			if lg, ok := s.Base.(*LocalGet); ok {
				env.invalidateLocal(lg.LocalID)
			} else {
				s.Base = fo.optExpr(s.Base, env)
			}
			s.Index = fo.optExpr(s.Index, env)
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)

		case *MemStore:
			s.Addr = fo.optExpr(s.Addr, env)
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)

		case *SimdStore:
			s.Base = fo.optExpr(s.Base, env)
			s.Index = fo.optExpr(s.Index, env)
			s.Value = fo.optExpr(s.Value, env)
			s.Mask = fo.optExpr(s.Mask, env)
			out = append(out, s)

		case *MemCopy:
			s.Dst = fo.optExpr(s.Dst, env)
			s.Src = fo.optExpr(s.Src, env)
			s.Len = fo.optExpr(s.Len, env)
			out = append(out, s)

		case *MemZero:
			s.Dst = fo.optExpr(s.Dst, env)
			s.Len = fo.optExpr(s.Len, env)
			out = append(out, s)

		case *HostSetProp:
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)

		case *HostSetIndex:
			s.Index = fo.optExpr(s.Index, env)
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)

		case *If:
			s.Cond = fo.optExpr(s.Cond, env)
			if cb, ok := s.Cond.(*ConstBool); ok && !(cb.Val && len(s.Else) == 0 && HasDirectDefer(s.Then)) {
				fo.stats.PrunedBranches++
				var chosen []Stmt
				if cb.Val {
					fo.stats.EliminatedStmts += len(s.Else)
					chosen = fo.optBlock(s.Then, env)
				} else {
					fo.stats.EliminatedStmts += len(s.Then)
					chosen = fo.optBlock(s.Else, env)
				}
				out = append(out, ScopedBlock(s.Pos, chosen)...)
				if BlockExits(chosen) {
					if rem := len(stmts) - i - 1; rem > 0 {
						fo.stats.EliminatedStmts += rem
					}
					return out
				}
				continue
			}
			s.Then = fo.optBlock(s.Then, env.clone())
			s.Else = fo.optBlock(s.Else, env.clone())
			out = append(out, s)
			// Conservatively clear env after non-trivial branching.
			env.clear()

		case *While:
			// The condition runs again after every iteration. A copy of a
			// mutable local keeps its value from before the loop, even when
			// the body writes the source through a nested branch.
			for src := range env.deps {
				if fo.defCounts[src] != 1 || fo.fn.LocalByID(src).Mutable {
					env.invalidateLocal(src)
				}
			}
			s.Cond = fo.optExpr(s.Cond, env)
			if cb, ok := s.Cond.(*ConstBool); ok && !cb.Val {
				fo.stats.PrunedBranches++
				fo.stats.EliminatedStmts += 1 + len(s.Body)
				continue
			}
			// Do not propagate outer linear-block copies through loop mutations.
			s.Body = fo.optBlock(s.Body, newPropEnv())
			out = append(out, s)
			env.clear()

		case *ForRange:
			s.Start = fo.optExpr(s.Start, env)
			s.End = fo.optExpr(s.End, env)
			if emptyForRange(s) {
				fo.stats.PrunedBranches++
				fo.stats.EliminatedStmts += 1 + len(s.Body)
				continue
			}
			s.Body = fo.optBlock(s.Body, newPropEnv())
			out = append(out, s)
			env.clear()

		case *Switch:
			s.Scrutinee = fo.optExpr(s.Scrutinee, env)
			if ci, ok := s.Scrutinee.(*ConstInt); ok {
				sv := intConstSignedVal(ci)
				var chosen []Stmt
				matched := false
				for _, c := range s.Cases {
					armMatch := false
					for _, tv := range c.TagValues {
						if tv == sv {
							armMatch = true
							break
						}
					}
					if !matched && armMatch {
						chosen = c.Body
						matched = true
					} else {
						fo.stats.EliminatedStmts += len(c.Body)
					}
				}
				if !matched {
					chosen = s.Default
				} else {
					fo.stats.EliminatedStmts += len(s.Default)
				}
				fo.stats.PrunedBranches++
				chosenOpt := fo.optBlock(chosen, env)
				out = append(out, ScopedBlock(s.Pos, chosenOpt)...)
				if BlockExits(chosenOpt) {
					if rem := len(stmts) - i - 1; rem > 0 {
						fo.stats.EliminatedStmts += rem
					}
					return out
				}
				continue
			}
			for ci := range s.Cases {
				s.Cases[ci].Body = fo.optBlock(s.Cases[ci].Body, env.clone())
			}
			s.Default = fo.optBlock(s.Default, env.clone())
			out = append(out, s)
			env.clear()

		case *Return:
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)
			if rem := len(stmts) - i - 1; rem > 0 {
				fo.stats.EliminatedStmts += rem
			}
			return out

		case *Fail:
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)
			if rem := len(stmts) - i - 1; rem > 0 {
				fo.stats.EliminatedStmts += rem
			}
			return out

		case *TraceAppend:
			s.Buffer = fo.optExpr(s.Buffer, env)
			out = append(out, s)

		case *Break, *Continue:
			out = append(out, s)
			if rem := len(stmts) - i - 1; rem > 0 {
				fo.stats.EliminatedStmts += rem
			}
			return out

		case *Defer:
			s.Body = fo.optBlock(s.Body, newPropEnv())
			out = append(out, s)

		case *ArenaBlock:
			s.Capacity = fo.optExpr(s.Capacity, env)
			s.Body = fo.optBlock(s.Body, env.clone())
			out = append(out, s)
			env.clear()

		case *RforkBlock:
			s.Flags = fo.optExpr(s.Flags, env)
			s.Body = fo.optBlock(s.Body, env.clone())
			out = append(out, s)
			env.clear()

		case *MountStmt:
			s.Source = fo.optExpr(s.Source, env)
			s.Target = fo.optExpr(s.Target, env)
			s.Flags = fo.optExpr(s.Flags, env)
			out = append(out, s)

		case *BindStmt:
			s.Source = fo.optExpr(s.Source, env)
			s.Target = fo.optExpr(s.Target, env)
			s.Flags = fo.optExpr(s.Flags, env)
			out = append(out, s)

		case *ParBlock:
			for bi := range s.Branches {
				s.Branches[bi] = fo.optBlock(s.Branches[bi], newPropEnv())
			}
			out = append(out, s)
			env.clear()

		case *AltBlock:
			for ai := range s.Arms {
				s.Arms[ai].Channel = fo.optExpr(s.Arms[ai].Channel, env)
				s.Arms[ai].SendVal = fo.optExpr(s.Arms[ai].SendVal, env)
				s.Arms[ai].Body = fo.optBlock(s.Arms[ai].Body, newPropEnv())
			}
			out = append(out, s)
			env.clear()

		case *SendStmt:
			s.Channel = fo.optExpr(s.Channel, env)
			s.Val = fo.optExpr(s.Val, env)
			out = append(out, s)
		case *CapRevoke:
			s.Grant = fo.optExpr(s.Grant, env)
			out = append(out, s)
		case *CapClunk:
			s.Grant = fo.optExpr(s.Grant, env)
			out = append(out, s)

		case *Eval:
			s.Expr = fo.optExpr(s.Expr, env)
			if isTriviallyDeadEval(s.Expr) {
				fo.stats.EliminatedStmts++
				continue
			}
			out = append(out, s)

		default:
			out = append(out, st)
		}
	}
	return out
}

func (fo *funcOpt) optExpr(e Expr, env propEnv) Expr {
	if e == nil {
		return nil
	}
	switch ex := e.(type) {
	case *LocalGet:
		if repl, ok := env.vals[ex.LocalID]; ok && repl.Type().Equal(ex.Ty) {
			fo.stats.PropagatedCopies++
			return cloneConstOrLocal(repl)
		}
		return ex

	case *Unary:
		ex.Operand = fo.optExpr(ex.Operand, env)
		// Double boolean negation: !!b -> b.
		if ex.Op == "!" && ex.Ty.Kind == TypeBool {
			if inner, ok := ex.Operand.(*Unary); ok && inner.Op == "!" && inner.Operand.Type().Kind == TypeBool {
				fo.stats.FoldedExprs++
				return inner.Operand
			}
			if cb, ok := ex.Operand.(*ConstBool); ok {
				fo.stats.FoldedExprs++
				return &ConstBool{Val: !cb.Val}
			}
		}
		if ex.Op == "-" {
			if ci, ok := ex.Operand.(*ConstInt); ok {
				if bits, wOK := constFoldWidth(ex.Ty); wOK {
					fo.stats.FoldedExprs++
					return &ConstInt{Ty: ex.Ty, Val: maskBits(0-ci.Val, bits)}
				}
			}
			if cf, ok := ex.Operand.(*ConstFloat); ok && !math.IsNaN(cf.Val) && !math.IsInf(cf.Val, 0) {
				fo.stats.FoldedExprs++
				return &ConstFloat{Ty: ex.Ty, Val: -cf.Val}
			}
		}
		if ex.Op == "~" {
			if ci, ok := ex.Operand.(*ConstInt); ok {
				if bits, wOK := constFoldWidth(ex.Ty); wOK {
					fo.stats.FoldedExprs++
					return &ConstInt{Ty: ex.Ty, Val: maskBits(^ci.Val, bits)}
				}
			}
		}
		return ex

	case *Binary:
		ex.Left = fo.optExpr(ex.Left, env)
		ex.Right = fo.optExpr(ex.Right, env)

		// Boolean short-circuit simplification (always valid regardless of RHS side effects).
		if ex.Op == "&&" && ex.Ty.Kind == TypeBool {
			if lb, ok := ex.Left.(*ConstBool); ok {
				fo.stats.FoldedExprs++
				if !lb.Val {
					return &ConstBool{Val: false}
				}
				return ex.Right
			}
			if rb, ok := ex.Right.(*ConstBool); ok && rb.Val {
				fo.stats.FoldedExprs++
				return ex.Left
			}
		}
		if ex.Op == "||" && ex.Ty.Kind == TypeBool {
			if lb, ok := ex.Left.(*ConstBool); ok {
				fo.stats.FoldedExprs++
				if lb.Val {
					return &ConstBool{Val: true}
				}
				return ex.Right
			}
			if rb, ok := ex.Right.(*ConstBool); ok && !rb.Val {
				fo.stats.FoldedExprs++
				return ex.Left
			}
		}

		// Constant folding.
		if folded, ok := foldBinaryConst(ex); ok {
			fo.stats.FoldedExprs++
			return folded
		}

		// Algebraic identities on integer expressions.
		if simp, ok := simplifyBinaryIdentity(ex); ok {
			fo.stats.FoldedExprs++
			return simp
		}
		return ex

	case *Cast:
		ex.Src = fo.optExpr(ex.Src, env)
		if folded, ok := foldCastConst(ex); ok {
			fo.stats.FoldedExprs++
			return folded
		}
		return ex

	case *FieldGet:
		ex.Base = fo.optExpr(ex.Base, env)
		return ex
	case *IndexGet:
		ex.Base = fo.optExpr(ex.Base, env)
		ex.Index = fo.optExpr(ex.Index, env)
		return ex
	case *StructLit:
		for i := range ex.Fields {
			ex.Fields[i].Val = fo.optExpr(ex.Fields[i].Val, env)
		}
		return ex
	case *ArrayLit:
		for i := range ex.Elems {
			ex.Elems[i] = fo.optExpr(ex.Elems[i], env)
		}
		return ex
	case *TupleLit:
		for i := range ex.Elems {
			ex.Elems[i] = fo.optExpr(ex.Elems[i], env)
		}
		return ex
	case *TupleGet:
		ex.Base = fo.optExpr(ex.Base, env)
		return ex
	case *CapAcquire:
		return ex
	case *CapInvoke:
		ex.Grant = fo.optExpr(ex.Grant, env)
		for i := range ex.Args {
			ex.Args[i] = fo.optExpr(ex.Args[i], env)
		}
		return ex
	case *CapDelegate:
		ex.Grant = fo.optExpr(ex.Grant, env)
		return ex
	case *MakeEnum:
		for i := range ex.Payload {
			ex.Payload[i] = fo.optExpr(ex.Payload[i], env)
		}
		return ex
	case *TagOf:
		ex.Val = fo.optExpr(ex.Val, env)
		return ex
	case *MemLoad:
		ex.Addr = fo.optExpr(ex.Addr, env)
		return ex
	case *MemEq:
		ex.A = fo.optExpr(ex.A, env)
		ex.B = fo.optExpr(ex.B, env)
		ex.Len = fo.optExpr(ex.Len, env)
		return ex
	case *SliceMake:
		ex.Ptr = fo.optExpr(ex.Ptr, env)
		ex.Len = fo.optExpr(ex.Len, env)
		return ex
	case *SlicePtr:
		ex.Slice = fo.optExpr(ex.Slice, env)
		return ex
	case *SliceLen:
		ex.Slice = fo.optExpr(ex.Slice, env)
		return ex
	case *SliceSub:
		ex.Slice = fo.optExpr(ex.Slice, env)
		ex.Start = fo.optExpr(ex.Start, env)
		ex.End = fo.optExpr(ex.End, env)
		return ex
	case *SimdOp:
		for i := range ex.Args {
			ex.Args[i] = fo.optExpr(ex.Args[i], env)
		}
		if ex.Active != nil {
			ex.Active = fo.optExpr(ex.Active, env)
		}
		return ex
	case *MathUnary:
		ex.Arg = fo.optExpr(ex.Arg, env)
		return ex
	case *MathBinary:
		ex.A = fo.optExpr(ex.A, env)
		ex.B = fo.optExpr(ex.B, env)
		return ex
	case *MulHigh:
		ex.Left = fo.optExpr(ex.Left, env)
		ex.Right = fo.optExpr(ex.Right, env)
		if l, okL := ex.Left.(*ConstInt128); okL {
			if r, okR := ex.Right.(*ConstInt128); okR {
				if ex.Ty.IsSigned() {
					return &ConstInt128{Ty: ex.Ty, Bits: l.Bits.MulHighS(r.Bits)}
				}
				return &ConstInt128{Ty: ex.Ty, Bits: l.Bits.MulHighU(r.Bits)}
			}
		}
		if l, okL := ex.Left.(*ConstInt); okL {
			if r, okR := ex.Right.(*ConstInt); okR && ex.Ty.EffectiveKind() == TypeU64 {
				// 64-bit unsigned high multiply can fold via Uint128 too if needed; keep safe.
				_ = l
				_ = r
			}
		}
		return ex
	case *Call:
		for i := range ex.Args {
			ex.Args[i] = fo.optExpr(ex.Args[i], env)
		}
		return ex
	case *ChanMake:
		ex.Cap = fo.optExpr(ex.Cap, env)
		return ex
	case *RecvExpr:
		ex.Channel = fo.optExpr(ex.Channel, env)
		return ex
	case *TryExpr:
		ex.Operand = fo.optExpr(ex.Operand, env)
		ex.TraceBuf = fo.optExpr(ex.TraceBuf, env)
		return ex
	case *ResultMake:
		ex.Value = fo.optExpr(ex.Value, env)
		return ex
	case *ResultTag:
		ex.Base = fo.optExpr(ex.Base, env)
		return ex
	case *ResultPayload:
		ex.Base = fo.optExpr(ex.Base, env)
		return ex
	case *HostGetProp:
		ex.Obj = fo.optExpr(ex.Obj, env)
		return ex
	case *HostGetIndex:
		ex.Obj = fo.optExpr(ex.Obj, env)
		ex.Index = fo.optExpr(ex.Index, env)
		return ex
	case *HostCallMethod:
		ex.Obj = fo.optExpr(ex.Obj, env)
		for i := range ex.Args {
			ex.Args[i] = fo.optExpr(ex.Args[i], env)
		}
		return ex
	case *HostCallValue:
		ex.Callee = fo.optExpr(ex.Callee, env)
		for i := range ex.Args {
			ex.Args[i] = fo.optExpr(ex.Args[i], env)
		}
		return ex
	case *JSIntrinsic:
		for i := range ex.Args {
			ex.Args[i] = fo.optExpr(ex.Args[i], env)
		}
		return ex
	default:
		return e
	}
}

// The parser stores literals in float64. Round typed operands before
// folding arithmetic, comparisons and casts. Keep the original literal
// for the target when rounding overflows f32 and we decline the fold.
func foldFloatOperand(c *ConstFloat) float64 {
	return RoundFloat(c.Val, c.Ty)
}

func foldBinaryConst(ex *Binary) (Expr, bool) {
	// Boolean comparisons.
	if lb, okL := ex.Left.(*ConstBool); okL {
		if rb, okR := ex.Right.(*ConstBool); okR {
			switch ex.Op {
			case "==":
				return &ConstBool{Val: lb.Val == rb.Val}, true
			case "!=":
				return &ConstBool{Val: lb.Val != rb.Val}, true
			}
		}
	}

	// Finite float folding.
	if lf, okL := ex.Left.(*ConstFloat); okL {
		if rf, okR := ex.Right.(*ConstFloat); okR {
			left, right := foldFloatOperand(lf), foldFloatOperand(rf)
			if math.IsNaN(left) || math.IsInf(left, 0) || math.IsNaN(right) || math.IsInf(right, 0) {
				return nil, false
			}
			switch ex.Op {
			case "+", "-", "*", "/":
				var res float64
				switch ex.Op {
				case "+":
					res = left + right
				case "-":
					res = left - right
				case "*":
					res = left * right
				case "/":
					if right == 0 {
						return nil, false
					}
					res = left / right
				}
				if ex.Ty.Kind == TypeF32 {
					res = float64(float32(res))
				}
				if math.IsNaN(res) || math.IsInf(res, 0) {
					return nil, false
				}
				return &ConstFloat{Ty: ex.Ty, Val: res}, true
			case "==", "!=", "<", "<=", ">", ">=":
				switch ex.Op {
				case "==":
					return &ConstBool{Val: left == right}, true
				case "!=":
					return &ConstBool{Val: left != right}, true
				case "<":
					return &ConstBool{Val: left < right}, true
				case "<=":
					return &ConstBool{Val: left <= right}, true
				case ">":
					return &ConstBool{Val: left > right}, true
				case ">=":
					return &ConstBool{Val: left >= right}, true
				}
			}
		}
	}

	li, okL := ex.Left.(*ConstInt)
	ri, okR := ex.Right.(*ConstInt)
	if !okL || !okR {
		return nil, false
	}

	// Comparisons.
	if ex.Ty.Kind == TypeBool {
		if li.Ty.EffectiveKind() != ri.Ty.EffectiveKind() {
			return nil, false
		}
		cmpTy := li.Ty
		bits, wOK := constFoldWidth(cmpTy)
		if !wOK {
			return nil, false
		}
		if cmpTy.IsSigned() {
			ls, rs := signExt(li.Val, bits), signExt(ri.Val, bits)
			switch ex.Op {
			case "==":
				return &ConstBool{Val: ls == rs}, true
			case "!=":
				return &ConstBool{Val: ls != rs}, true
			case "<":
				return &ConstBool{Val: ls < rs}, true
			case "<=":
				return &ConstBool{Val: ls <= rs}, true
			case ">":
				return &ConstBool{Val: ls > rs}, true
			case ">=":
				return &ConstBool{Val: ls >= rs}, true
			}
		} else {
			lu, ru := maskBits(li.Val, bits), maskBits(ri.Val, bits)
			switch ex.Op {
			case "==":
				return &ConstBool{Val: lu == ru}, true
			case "!=":
				return &ConstBool{Val: lu != ru}, true
			case "<":
				return &ConstBool{Val: lu < ru}, true
			case "<=":
				return &ConstBool{Val: lu <= ru}, true
			case ">":
				return &ConstBool{Val: lu > ru}, true
			case ">=":
				return &ConstBool{Val: lu >= ru}, true
			}
		}
		return nil, false
	}

	bits, wOK := constFoldWidth(ex.Ty)
	if !wOK {
		return nil, false
	}
	lu := maskBits(li.Val, bits)
	ru := maskBits(ri.Val, bits)

	switch ex.Op {
	case "+":
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu+ru, bits)}, true
	case "-":
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu-ru, bits)}, true
	case "*":
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu*ru, bits)}, true
	case "&":
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu&ru, bits)}, true
	case "|":
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu|ru, bits)}, true
	case "^":
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu^ru, bits)}, true
	case "<<":
		if ru >= uint64(bits) {
			return nil, false
		}
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu<<ru, bits)}, true
	case ">>":
		if ru >= uint64(bits) {
			return nil, false
		}
		if ex.Ty.IsSigned() {
			return &ConstInt{Ty: ex.Ty, Val: maskBits(uint64(signExt(lu, bits)>>ru), bits)}, true
		}
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu>>ru, bits)}, true
	case "/":
		if ru == 0 {
			return nil, false
		}
		if ex.Ty.IsSigned() {
			ls, rs := signExt(lu, bits), signExt(ru, bits)
			minVal := int64(-1) << (bits - 1)
			if ls == minVal && rs == -1 {
				return nil, false
			}
			return &ConstInt{Ty: ex.Ty, Val: maskBits(uint64(ls/rs), bits)}, true
		}
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu/ru, bits)}, true
	case "%":
		if ru == 0 {
			return nil, false
		}
		if ex.Ty.IsSigned() {
			ls, rs := signExt(lu, bits), signExt(ru, bits)
			minVal := int64(-1) << (bits - 1)
			if ls == minVal && rs == -1 {
				return nil, false
			}
			return &ConstInt{Ty: ex.Ty, Val: maskBits(uint64(ls%rs), bits)}, true
		}
		return &ConstInt{Ty: ex.Ty, Val: maskBits(lu%ru, bits)}, true
	}
	return nil, false
}

func simplifyBinaryIdentity(ex *Binary) (Expr, bool) {
	if !ex.Ty.IsInteger() {
		return nil, false
	}
	lConst, lOK := ex.Left.(*ConstInt)
	rConst, rOK := ex.Right.(*ConstInt)

	sameType := func(e Expr) bool { return e.Type().Equal(ex.Ty) }

	switch ex.Op {
	case "+":
		if rOK && rConst.Val == 0 && sameType(ex.Left) {
			return ex.Left, true
		}
		if lOK && lConst.Val == 0 && sameType(ex.Right) {
			return ex.Right, true
		}
	case "-":
		if rOK && rConst.Val == 0 && sameType(ex.Left) {
			return ex.Left, true
		}
	case "*":
		if rOK && rConst.Val == 1 && sameType(ex.Left) {
			return ex.Left, true
		}
		if lOK && lConst.Val == 1 && sameType(ex.Right) {
			return ex.Right, true
		}
		if rOK && rConst.Val == 0 && isPureExpr(ex.Left) {
			return &ConstInt{Ty: ex.Ty, Val: 0}, true
		}
		if lOK && lConst.Val == 0 && isPureExpr(ex.Right) {
			return &ConstInt{Ty: ex.Ty, Val: 0}, true
		}
		// Strength reduction x * 2^k -> x << k strictly on fixed-width unsigned integers.
		if ex.Ty.IsUnsigned() {
			if bits, wOK := constFoldWidth(ex.Ty); wOK {
				if rOK && sameType(ex.Left) {
					rv := maskBits(rConst.Val, bits)
					if rv > 1 && rv&(rv-1) == 0 {
						if k := pow2Shift(rv); k > 0 && k < bits {
							return &Binary{Op: "<<", Left: ex.Left, Right: &ConstInt{Ty: ex.Ty, Val: uint64(k)}, Ty: ex.Ty}, true
						}
					}
				}
				if lOK && sameType(ex.Right) {
					lv := maskBits(lConst.Val, bits)
					if lv > 1 && lv&(lv-1) == 0 {
						if k := pow2Shift(lv); k > 0 && k < bits {
							return &Binary{Op: "<<", Left: ex.Right, Right: &ConstInt{Ty: ex.Ty, Val: uint64(k)}, Ty: ex.Ty}, true
						}
					}
				}
			}
		}
	case "/":
		if rOK && rConst.Val == 1 && sameType(ex.Left) {
			return ex.Left, true
		}
	case "|", "^":
		if rOK && rConst.Val == 0 && sameType(ex.Left) {
			return ex.Left, true
		}
		if lOK && lConst.Val == 0 && sameType(ex.Right) {
			return ex.Right, true
		}
	case "&":
		if rOK && rConst.Val == 0 && isPureExpr(ex.Left) {
			return &ConstInt{Ty: ex.Ty, Val: 0}, true
		}
		if lOK && lConst.Val == 0 && isPureExpr(ex.Right) {
			return &ConstInt{Ty: ex.Ty, Val: 0}, true
		}
	case "<<", ">>":
		if rOK && rConst.Val == 0 && sameType(ex.Left) {
			return ex.Left, true
		}
	}
	return nil, false
}

func foldCastConst(ex *Cast) (Expr, bool) {
	switch src := ex.Src.(type) {
	case *ConstInt128:
		if ex.DstTy.Kind == TypeBool {
			return &ConstBool{Val: !src.Bits.IsZero()}, true
		}
		if ex.DstTy.Is128Bit() {
			return &ConstInt128{Ty: ex.DstTy, Bits: src.Bits}, true
		}
		if bits, ok := constFoldWidth(ex.DstTy); ok {
			return &ConstInt{Ty: ex.DstTy, Val: maskBits(src.Bits.Lo, bits)}, true
		}
		if ex.DstTy.IsFloat() {
			var f float64
			if src.Ty.IsSigned() {
				f = src.Bits.Int128ToFloat(ex.DstTy)
			} else {
				f = src.Bits.Uint128ToFloat(ex.DstTy)
			}
			if !math.IsNaN(f) && !math.IsInf(f, 0) {
				return &ConstFloat{Ty: ex.DstTy, Val: f}, true
			}
		}
	case *ConstInt:
		if ex.DstTy.Kind == TypeBool {
			return &ConstBool{Val: src.Val != 0}, true
		}
		if ex.DstTy.Is128Bit() {
			srcBits, sOK := constFoldWidth(src.Ty)
			if !sOK {
				return nil, false
			}
			v := maskBits(src.Val, srcBits)
			var hi uint64
			if src.Ty.IsSigned() {
				sv := signExt(v, srcBits)
				v = uint64(sv)
				if sv < 0 {
					hi = ^uint64(0)
				}
			}
			return &ConstInt128{Ty: ex.DstTy, Bits: Uint128{Lo: v, Hi: hi}}, true
		}
		if bits, ok := constFoldWidth(ex.DstTy); ok {
			srcBits, sOK := constFoldWidth(src.Ty)
			if !sOK {
				return nil, false
			}
			v := maskBits(src.Val, srcBits)
			if src.Ty.IsSigned() {
				v = uint64(signExt(v, srcBits))
			}
			return &ConstInt{Ty: ex.DstTy, Val: maskBits(v, bits)}, true
		}
		if ex.DstTy.IsFloat() {
			srcBits, sOK := constFoldWidth(src.Ty)
			if !sOK {
				return nil, false
			}
			v := maskBits(src.Val, srcBits)
			if src.Ty.IsSigned() {
				v = uint64(signExt(v, srcBits))
			}
			f := FloatFromInt(v, src.Ty.IsSigned(), ex.DstTy)
			if !math.IsNaN(f) && !math.IsInf(f, 0) {
				return &ConstFloat{Ty: ex.DstTy, Val: f}, true
			}
		}
	case *ConstBool:
		if ex.DstTy.IsInteger() {
			var v uint64
			if src.Val {
				v = 1
			}
			return &ConstInt{Ty: ex.DstTy, Val: v}, true
		}
	case *ConstFloat:
		if ex.DstTy.IsFloat() {
			f := foldFloatOperand(src)
			if ex.DstTy.Kind == TypeF32 {
				f = float64(float32(f))
			}
			if !math.IsNaN(f) && !math.IsInf(f, 0) {
				return &ConstFloat{Ty: ex.DstTy, Val: f}, true
			}
		}
	}
	return nil, false
}

func constFoldWidth(t Type) (uint, bool) {
	switch t.EffectiveKind() {
	case TypeU8, TypeI8:
		return 8, true
	case TypeU16, TypeI16:
		return 16, true
	case TypeU32, TypeI32:
		return 32, true
	case TypeU64, TypeI64:
		return 64, true
	default:
		// Exclude platform-dependent usize/isize from width-sensitive wrapping folds.
		return 0, false
	}
}

func maskBits(v uint64, bits uint) uint64 {
	if bits >= 64 {
		return v
	}
	return v & ((uint64(1) << bits) - 1)
}

func signExt(v uint64, bits uint) int64 {
	if bits >= 64 {
		return int64(v)
	}
	shift := 64 - bits
	return int64(v<<shift) >> shift
}

func pow2Shift(v uint64) uint {
	var k uint
	for v > 1 {
		v >>= 1
		k++
	}
	return k
}

func intConstSignedVal(ci *ConstInt) int64 {
	if bits, ok := constFoldWidth(ci.Ty); ok && ci.Ty.IsSigned() {
		return signExt(ci.Val, bits)
	}
	return int64(ci.Val)
}

func emptyForRange(s *ForRange) bool {
	ls, okL := s.Start.(*ConstInt)
	rs, okR := s.End.(*ConstInt)
	if !okL || !okR {
		return false
	}
	if ls.Ty.IsSigned() != rs.Ty.IsSigned() {
		return false
	}
	lBits, ok := constFoldWidth(ls.Ty)
	if !ok {
		return false
	}
	rBits, ok := constFoldWidth(rs.Ty)
	if !ok {
		return false
	}
	if ls.Ty.IsSigned() {
		a, b := intConstSignedVal(ls), intConstSignedVal(rs)
		if s.Inclusive {
			return a > b
		}
		return a >= b
	}
	lu, ru := maskBits(ls.Val, lBits), maskBits(rs.Val, rBits)
	if s.Inclusive {
		return lu > ru
	}
	return lu >= ru
}

func isPureExpr(e Expr) bool {
	if e == nil {
		return true
	}
	switch ex := e.(type) {
	case *ConstInt, *ConstInt128, *ConstFloat, *ConstBool, *ConstStr, *ConstBytes, *ConstNull, *LocalGet, *GlobalGet:
		return true
	case *Unary:
		if ex.Op == "*" {
			return false
		}
		return isPureExpr(ex.Operand)
	case *Binary:
		if ex.Op == "/" || ex.Op == "%" || ex.Op == "<<" || ex.Op == ">>" {
			return false // May trap on div-by-zero or invoke UB on shift >= width.
		}
		return isPureExpr(ex.Left) && isPureExpr(ex.Right)
	case *MulHigh:
		return isPureExpr(ex.Left) && isPureExpr(ex.Right)
	case *Cast:
		return isPureExpr(ex.Src)
	default:
		return false
	}
}

func isTriviallyDeadEval(e Expr) bool {
	switch e.(type) {
	case *ConstInt, *ConstInt128, *ConstFloat, *ConstBool, *ConstStr, *ConstNull, *LocalGet:
		return true
	default:
		return false
	}
}

func cloneConstOrLocal(e Expr) Expr {
	switch v := e.(type) {
	case *ConstInt:
		c := *v
		return &c
	case *ConstInt128:
		c := *v
		return &c
	case *ConstFloat:
		c := *v
		return &c
	case *ConstBool:
		c := *v
		return &c
	case *ConstStr:
		c := *v
		return &c
	case *LocalGet:
		c := *v
		return &c
	default:
		return e
	}
}

func eliminateDeadFuncs(mod *Module, keep map[string]bool) int {
	if len(mod.Funcs) == 0 {
		return 0
	}
	byName := make(map[string]*Func, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		if fn != nil {
			byName[fn.Name] = fn
		}
	}

	live := make(map[string]bool)
	var queue []string
	mark := func(name string) {
		if name == "" || live[name] {
			return
		}
		if _, ok := byName[name]; ok {
			live[name] = true
			queue = append(queue, name)
		}
	}

	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		isRoot := fn.Pub || fn.ExportName != "" || fn.Name == "main" ||
			fn.IsTest || fn.IsVerify ||
			strings.HasPrefix(fn.Name, "test_") ||
			strings.HasPrefix(fn.Name, "__test_") ||
			strings.HasPrefix(fn.Name, "__verify_") ||
			(keep != nil && (keep[fn.Name] || (fn.ExportName != "" && keep[fn.ExportName])))
		if !isRoot {
			for _, attr := range fn.Attrs {
				if attr == "island" || attr == "export" || strings.HasPrefix(attr, "export(") || strings.HasPrefix(attr, "grad_of:") {
					isRoot = true
					break
				}
			}
		}
		if isRoot {
			mark(fn.Name)
		}
	}
	for _, v := range mod.Verifies {
		if v != nil {
			mark(v.FuncName)
		}
	}

	for len(queue) > 0 {
		cur := byName[queue[0]]
		queue = queue[1:]
		for _, callee := range cur.DirectCallees() {
			mark(callee)
		}
	}

	kept := make([]*Func, 0, len(mod.Funcs))
	removed := 0
	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		if live[fn.Name] {
			kept = append(kept, fn)
		} else {
			removed++
		}
	}
	if removed > 0 {
		mod.Funcs = kept
	}
	return removed
}

// ── Proof-Guided Check-Elision Site Traversal ─────────────────────────────────

type elisionCounters struct {
	bounds    int
	boundsSet int
	divNZ     int
	overflow  int
	cond      int
}

func (c *elisionCounters) next(prefix string) string {
	switch prefix {
	case "bounds":
		s := fmt.Sprintf("bounds#%d", c.bounds)
		c.bounds++
		return s
	case "bounds_set":
		s := fmt.Sprintf("bounds_set#%d", c.boundsSet)
		c.boundsSet++
		return s
	case "div_nz":
		s := fmt.Sprintf("div_nz#%d", c.divNZ)
		c.divNZ++
		return s
	case "overflow":
		s := fmt.Sprintf("overflow#%d", c.overflow)
		c.overflow++
		return s
	case "cond":
		s := fmt.Sprintf("cond#%d", c.cond)
		c.cond++
		return s
	default:
		return prefix
	}
}

func walkElisionSites(fn *Func, visit func(site, op string, node any)) {
	if fn == nil || len(fn.Body) == 0 {
		return
	}
	var cnt elisionCounters
	var walkE func(Expr)
	var walkS func([]Stmt)

	walkE = func(e Expr) {
		if e == nil {
			return
		}
		switch ex := e.(type) {
		case *IndexGet:
			visit(cnt.next("bounds"), "slice_bounds", ex)
			walkE(ex.Base)
			walkE(ex.Index)
		case *Binary:
			if ex.Op == "/" || ex.Op == "%" {
				visit(cnt.next("div_nz"), "div_non_zero", ex)
			} else if ex.Op == "+" || ex.Op == "-" || ex.Op == "*" {
				if _, ok := constFoldWidth(ex.Ty); ok {
					visit(cnt.next("overflow"), "overflow", ex)
				}
			}
			walkE(ex.Left)
			walkE(ex.Right)
		case *Unary:
			walkE(ex.Operand)
		case *Cast:
			walkE(ex.Src)
		case *FieldGet:
			walkE(ex.Base)
		case *StructLit:
			for _, f := range ex.Fields {
				walkE(f.Val)
			}
		case *ArrayLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *TupleLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *TupleGet:
			walkE(ex.Base)
		case *CapAcquire:
		case *CapInvoke:
			walkE(ex.Grant)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *CapDelegate:
			walkE(ex.Grant)
		case *MakeEnum:
			for _, p := range ex.Payload {
				walkE(p)
			}
		case *TagOf:
			walkE(ex.Val)
		case *MemLoad:
			walkE(ex.Addr)
		case *MemEq:
			walkE(ex.A)
			walkE(ex.B)
			walkE(ex.Len)
		case *SliceMake:
			walkE(ex.Ptr)
			walkE(ex.Len)
		case *SlicePtr:
			walkE(ex.Slice)
		case *SliceLen:
			walkE(ex.Slice)
		case *SliceSub:
			walkE(ex.Slice)
			walkE(ex.Start)
			walkE(ex.End)
		case *SimdOp:
			for _, a := range ex.Args {
				walkE(a)
			}
			walkE(ex.Active)
		case *MathUnary:
			walkE(ex.Arg)
		case *MathBinary:
			walkE(ex.A)
			walkE(ex.B)
		case *MulHigh:
			walkE(ex.Left)
			walkE(ex.Right)
		case *Call:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ChanMake:
			walkE(ex.Cap)
		case *RecvExpr:
			walkE(ex.Channel)
		case *TryExpr:
			walkE(ex.Operand)
			walkE(ex.TraceBuf)
		case *ResultMake:
			walkE(ex.Value)
		case *ResultTag:
			walkE(ex.Base)
		case *ResultPayload:
			walkE(ex.Base)
		case *HostGetProp:
			walkE(ex.Obj)
		case *HostGetIndex:
			walkE(ex.Obj)
			walkE(ex.Index)
		case *HostCallMethod:
			walkE(ex.Obj)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *HostCallValue:
			walkE(ex.Callee)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *JSIntrinsic:
			for _, a := range ex.Args {
				walkE(a)
			}
		}
	}

	walkS = func(stmts []Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *LocalSet:
				walkE(s.Val)
			case *GlobalSet:
				walkE(s.Val)
			case *FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
				visit(cnt.next("bounds_set"), "slice_bounds", s)
			case *MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *SimdStore:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Value)
				walkE(s.Mask)
			case *MemCopy:
				walkE(s.Dst)
				walkE(s.Src)
				walkE(s.Len)
			case *MemZero:
				walkE(s.Dst)
				walkE(s.Len)
			case *HostSetProp:
				walkE(s.Val)
			case *HostSetIndex:
				walkE(s.Index)
				walkE(s.Val)
			case *If:
				visit(cnt.next("cond"), "cond_guard", s)
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ForRange:
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *Return:
				walkE(s.Val)
			case *Fail:
				walkE(s.Val)
			case *TraceAppend:
				walkE(s.Buffer)
			case *Defer:
				walkS(s.Body)
			case *ArenaBlock:
				walkE(s.Capacity)
				walkS(s.Body)
			case *RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ParBlock:
				for _, br := range s.Branches {
					walkS(br)
				}
			case *AltBlock:
				for _, arm := range s.Arms {
					walkE(arm.Channel)
					walkE(arm.SendVal)
					walkS(arm.Body)
				}
			case *SendStmt:
				walkE(s.Channel)
				walkE(s.Val)
			case *CapRevoke:
				walkE(s.Grant)
			case *CapClunk:
				walkE(s.Grant)
			case *Eval:
				walkE(s.Expr)
			}
		}
	}

	walkS(fn.Body)
}

func applyElisionHints(fn *Func, hints map[string]ElisionProof, stats *OptStats) {
	walkElisionSites(fn, func(site, op string, node any) {
		proof, ok := hints[ElisionSiteKey(fn.Name, site)]
		if !ok {
			return
		}
		method := proof.ProofMethod
		if method == "" {
			method = "interval"
		}
		switch n := node.(type) {
		case *IndexGet:
			if !n.CheckElided {
				n.CheckElided = true
				n.ProofMethod = method
				n.LeanTheoremHash = proof.LeanTheoremHash
				stats.GuardsElided++
				stats.ProvenBounds++
			}
		case *IndexSet:
			if !n.CheckElided {
				n.CheckElided = true
				n.ProofMethod = method
				n.LeanTheoremHash = proof.LeanTheoremHash
				stats.GuardsElided++
				stats.ProvenBounds++
			}
		case *Binary:
			if !n.CheckElided {
				n.CheckElided = true
				n.ProofMethod = method
				n.LeanTheoremHash = proof.LeanTheoremHash
				stats.GuardsElided++
			}
		case *If:
			if proof.BranchConst != 0 {
				if _, alreadyConst := n.Cond.(*ConstBool); !alreadyConst {
					n.Cond = &ConstBool{Val: proof.BranchConst > 0}
					stats.GuardsElided++
					if strings.Contains(proof.Op, "bounds") {
						stats.ProvenBounds++
					}
				}
			}
		}
	})
}

func collectProofElisions(fn *Func) []ProofElisionRecord {
	var out []ProofElisionRecord
	walkElisionSites(fn, func(site, op string, node any) {
		switch n := node.(type) {
		case *IndexGet:
			if n.CheckElided {
				out = append(out, ProofElisionRecord{
					Func:            fn.Name,
					Op:              op,
					Site:            site,
					ProofMethod:     n.ProofMethod,
					LeanTheoremHash: n.LeanTheoremHash,
				})
			}
		case *IndexSet:
			if n.CheckElided {
				out = append(out, ProofElisionRecord{
					Func:            fn.Name,
					Op:              op,
					Site:            site,
					ProofMethod:     n.ProofMethod,
					LeanTheoremHash: n.LeanTheoremHash,
				})
			}
		case *Binary:
			if n.CheckElided {
				out = append(out, ProofElisionRecord{
					Func:            fn.Name,
					Op:              op,
					Site:            site,
					ProofMethod:     n.ProofMethod,
					LeanTheoremHash: n.LeanTheoremHash,
				})
			}
		}
	})
	return out
}
