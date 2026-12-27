package sci

import (
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// GradOptions configures compile-time reverse-mode MIR differentiation.
type GradOptions struct {
	// Suffix appended to the primal function name for the synthesized gradient function.
	// Defaults to "_grad".
	Suffix string
	// MaxUnroll caps compile-time unrolling of constant-bound ForRange loops.
	// Defaults to 256.
	MaxUnroll int
	// RewritePrimalMath rewrites recognized elementary math calls (exp, log, sin, cos,
	// tanh, sigmoid, relu, sqrt, abs, min, max) inside the primal function to the same
	// pure zero-libm Kuda helpers used by the gradient function so both emit cleanly
	// on freestanding C23 and wasm32 backends. Defaults to true when nil/unset via helper.
	KeepPrimalCalls bool
}

// DifferentiateFunc compiles a pure reverse-mode automatic differentiation gradient
// function (`<fnName>_grad`) directly from `fnName`'s Typed MIR inside `mod`.
//
// Differentiable parameters are scalar `f64`/`f32` and slice `[]f64`/`[]f32` parameters.
// The synthesized function keeps every original parameter in place and appends one
// mutable output gradient slice (`d_<name>: []mut T`) per differentiable parameter:
//   - Scalar `x: f64` writes `dL/dx` into `d_x[0]`.
//   - Slice  `w: []f64` zeroes `d_w[0..len(w)]` and accumulates `dL/dw[i]`.
//   - Returns the primal scalar loss `L` (`f64` or `f32`) in the same fused pass.
//
// All synthesized functions are pure (`Uses == nil`), zero-allocation
// (`@assert_fact(allocates == none)`), and emit cleanly through BOTH `emit/c23`
// (`ftlc -O3 --facts`) and freestanding `emit/wasm32` (zero libm, zero WASI imports).
func DifferentiateFunc(mod *ir.Module, fnName string, opts ...GradOptions) (*ir.Func, error) {
	if mod == nil {
		return nil, fmt.Errorf("grad_mir: nil module")
	}
	primal := mod.FuncByName(fnName)
	if primal == nil {
		return nil, fmt.Errorf("grad_mir: function %q not found", fnName)
	}
	if !primal.IsPure() {
		return nil, fmt.Errorf("grad_mir: function %q has Plan 9 capabilities (%v); @grad requires a pure function", fnName, primal.Uses)
	}
	if primal.Ret.Kind != ir.TypeF64 && primal.Ret.Kind != ir.TypeF32 {
		return nil, fmt.Errorf("grad_mir: function %q returns %s; @grad requires scalar f64 or f32 loss", fnName, primal.Ret)
	}

	var opt GradOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Suffix == "" {
		opt.Suffix = "_grad"
	}
	if opt.MaxUnroll <= 0 {
		opt.MaxUnroll = 256
	}

	gradName := fnName + opt.Suffix
	g := &gradBuilder{
		mod:            mod,
		primal:         primal,
		gradName:       gradName,
		retTy:          primal.Ret,
		maxUnroll:      opt.MaxUnroll,
		varEnv:         make(map[int]int),
		nonDiffLocals:  make(map[int]int),
		sliceGradParam: make(map[int]int),
		scalarGradOut:  make(map[int]int),
		mathHelpers:    make(map[string]bool),
		primalTyByID:   make(map[int]ir.Type),
	}

	g.fn = &ir.Func{
		Name:       gradName,
		ExportName: gradName,
		Pub:        true,
		Targets:    primal.Targets,
		Pos:        primal.Pos,
		EndPos:     primal.EndPos,
		Ret:        primal.Ret,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
		},
		Attrs: []string{"grad_of:" + fnName},
	}

	// 1. Copy original parameters into grad function signature.
	for i, p := range primal.Params {
		cp := p
		cp.ID = i
		cp.IsParam = true
		g.fn.Params = append(g.fn.Params, cp)
		g.primalTyByID[p.ID] = p.Type
	}
	for _, l := range primal.Locals {
		g.primalTyByID[l.ID] = l.Type
	}
	g.nextLocalID = len(g.fn.Params)

	// 2. Append one mutable gradient output slice per differentiable parameter.
	for _, p := range primal.Params {
		switch {
		case isFloatScalar(p.Type):
			outID := len(g.fn.Params)
			g.fn.Params = append(g.fn.Params, ir.Local{
				ID:      outID,
				Name:    "d_" + p.Name,
				RawName: "d_" + p.RawName,
				Type:    ir.SliceOf(p.Type, true),
				IsParam: true,
			})
			g.nextLocalID = len(g.fn.Params)
			g.scalarGradOut[p.ID] = outID
		case isFloatSlice(p.Type):
			outID := len(g.fn.Params)
			g.fn.Params = append(g.fn.Params, ir.Local{
				ID:      outID,
				Name:    "d_" + p.Name,
				RawName: "d_" + p.RawName,
				Type:    ir.SliceOf(*p.Type.Elem, true),
				IsParam: true,
			})
			g.nextLocalID = len(g.fn.Params)
			g.sliceGradParam[p.ID] = outID
		}
	}

	// 3. Zero-initialize output gradient slices at function entry.
	var initStmts []ir.Stmt
	for _, p := range primal.Params {
		if outID, ok := g.sliceGradParam[p.ID]; ok {
			elemTy := *p.Type.Elem
			idxID := g.newLocal("zidx", ir.TyI64, true)
			initStmts = append(initStmts, &ir.ForRange{
				Pos:   primal.Pos,
				ItemID: idxID,
				Start: intConstI64(0),
				End:   &ir.Cast{Src: &ir.SliceLen{Slice: localGet(outID, ir.SliceOf(elemTy, true))}, DstTy: ir.TyI64},
				Body: []ir.Stmt{
					&ir.IndexSet{
						Pos:   primal.Pos,
						Base:  localGet(outID, ir.SliceOf(elemTy, true)),
						Index: localGet(idxID, ir.TyI64),
						Val:   floatConst(elemTy, 0),
					},
				},
			})
		}
		if outID, ok := g.scalarGradOut[p.ID]; ok {
			initStmts = append(initStmts, &ir.IndexSet{
				Pos:   primal.Pos,
				Base:  localGet(outID, ir.SliceOf(p.Type, true)),
				Index: intConstI64(0),
				Val:   floatConst(p.Type, 0),
			})
		}
	}

	// 4. Register differentiable scalar parameters as root AD nodes.
	for _, p := range primal.Params {
		if isFloatScalar(p.Type) {
			nid := g.newParamNode(p.ID, p.Type)
			g.varEnv[p.ID] = nid
		} else if !isFloatSlice(p.Type) {
			g.nonDiffLocals[p.ID] = p.ID
		}
	}

	// 5. Lower primal body into forward statements + reverse adjoint tape entries.
	rootFrame := &adFrame{}
	lossNode, returned, err := g.emitBlock(primal.Body, rootFrame)
	if err != nil {
		return nil, fmt.Errorf("grad_mir(%s): %w", fnName, err)
	}
	if !returned {
		return nil, fmt.Errorf("grad_mir(%s): function does not end with a differentiable return expression", fnName)
	}

	// 6. Initialize all node adjoint locals to 0.0 (guarantees clean entry even on early branches).
	for _, n := range g.nodes {
		if n.adjID >= 0 {
			initStmts = append(initStmts, &ir.LocalSet{
				Pos:     primal.Pos,
				LocalID: n.adjID,
				Val:     floatConst(n.ty, 0),
			})
		}
	}

	// 7. Assemble function body: init -> forward -> seed dLoss/dLoss = 1 -> reverse -> write scalar grads -> return loss.
	var body []ir.Stmt
	body = append(body, initStmts...)
	body = append(body, rootFrame.fwd...)

	lossNd := g.nodes[lossNode]
	if lossNd.adjID >= 0 {
		body = append(body, &ir.LocalSet{
			Pos:     primal.Pos,
			LocalID: lossNd.adjID,
			Val:     floatConst(lossNd.ty, 1.0),
		})
	}
	body = append(body, rootFrame.emitReverse()...)

	// Store scalar parameter partial derivatives into d_<param>[0].
	for _, p := range primal.Params {
		if outID, ok := g.scalarGradOut[p.ID]; ok {
			nid := g.paramNodeID(p.ID)
			nd := g.nodes[nid]
			body = append(body, &ir.IndexSet{
				Pos:   primal.Pos,
				Base:  localGet(outID, ir.SliceOf(p.Type, true)),
				Index: intConstI64(0),
				Val:   localGet(nd.adjID, p.Type),
			})
		}
	}
	body = append(body, &ir.Return{
		Pos: primal.Pos,
		Val: g.nodeValExpr(lossNode),
	})

	g.fn.Body = body

	// 8. Inject any needed pure zero-libm math helpers into mod (and optionally rewrite primal calls).
	g.installMathHelpers()
	if !opt.KeepPrimalCalls {
		g.rewritePrimalMathCalls(primal)
	}

	return g.fn, nil
}

// ExpandGradAttrs scans mod.Funcs for `@grad` attributes, synthesizes `<fn>_grad`
// via DifferentiateFunc, appends each generated function to mod.Funcs (if not already
// present), and returns the names of the synthesized gradient functions.
func ExpandGradAttrs(mod *ir.Module, opts ...GradOptions) ([]string, error) {
	if mod == nil {
		return nil, fmt.Errorf("grad_mir: nil module")
	}
	var opt GradOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Suffix == "" {
		opt.Suffix = "_grad"
	}

	// Snapshot original functions so appending doesn't re-scan generated funcs.
	orig := append([]*ir.Func(nil), mod.Funcs...)
	var created []string
	for _, fn := range orig {
		hasGrad := false
		for _, attr := range fn.Attrs {
			if attr == "grad" || strings.HasPrefix(attr, "grad(") {
				hasGrad = true
				break
			}
		}
		if !hasGrad {
			continue
		}
		targetName := fn.Name + opt.Suffix
		if mod.FuncByName(targetName) != nil {
			continue
		}
		gfn, err := DifferentiateFunc(mod, fn.Name, opt)
		if err != nil {
			return created, err
		}
		mod.Funcs = append(mod.Funcs, gfn)
		created = append(created, gfn.Name)
	}
	return created, nil
}

// ── Internal Reverse-Mode Symbolic Builder ────────────────────────────────────

type adNode struct {
	id        int
	ty        ir.Type
	valID     int // >= 0 if stored in a primal ir.Local; -1 for inline constants
	adjID     int // >= 0 if backed by an adjoint ir.Local; -1 for constants
	constVal  ir.Expr
	isParam   bool
	paramID   int
	loopAdjID int // >= 0 if adjoint comes from a persistent loop-carried adjoint local
}

type adFrame struct {
	fwd []ir.Stmt
	rev [][]ir.Stmt // pushed in forward order; emitted in reverse order
}

func (f *adFrame) pushRev(stmts ...ir.Stmt) {
	if len(stmts) > 0 {
		f.rev = append(f.rev, stmts)
	}
}

func (f *adFrame) emitReverse() []ir.Stmt {
	var out []ir.Stmt
	for i := len(f.rev) - 1; i >= 0; i-- {
		out = append(out, f.rev[i]...)
	}
	return out
}

type gradBuilder struct {
	mod            *ir.Module
	primal         *ir.Func
	fn             *ir.Func
	gradName       string
	retTy          ir.Type
	maxUnroll      int
	nextLocalID    int
	nodes          []adNode
	varEnv         map[int]int   // primal localID -> adNode id
	nonDiffLocals  map[int]int   // primal non-diff localID -> grad localID
	sliceGradParam map[int]int   // primal slice param ID -> grad output slice param ID
	scalarGradOut  map[int]int   // primal scalar param ID -> grad output slice param ID
	primalTyByID   map[int]ir.Type
	mathHelpers    map[string]bool
	seq            int
	// Loop context for checkpointed additive reverse loops:
	inAdditiveRev bool
	carriedAdj    map[int]int // primal localID -> persistent loop-carried adjoint localID
}

func (g *gradBuilder) newLocal(prefix string, ty ir.Type, mut bool) int {
	g.seq++
	id := g.nextLocalID
	g.nextLocalID++
	name := fmt.Sprintf("_ad_%s_%d", prefix, g.seq)
	g.fn.Locals = append(g.fn.Locals, ir.Local{
		ID:      id,
		Name:    name,
		RawName: name,
		Type:    ty,
		Mutable: mut,
	})
	return id
}

func (g *gradBuilder) newConstNode(val ir.Expr) int {
	id := len(g.nodes)
	g.nodes = append(g.nodes, adNode{
		id: id, ty: val.Type(), valID: -1, adjID: -1, constVal: val, paramID: -1, loopAdjID: -1,
	})
	return id
}

func (g *gradBuilder) newParamNode(paramID int, ty ir.Type) int {
	id := len(g.nodes)
	adjID := g.newLocal("gp", ty, true)
	g.nodes = append(g.nodes, adNode{
		id: id, ty: ty, valID: paramID, adjID: adjID, isParam: true, paramID: paramID, loopAdjID: -1,
	})
	return id
}

func (g *gradBuilder) paramNodeID(paramID int) int {
	for i := range g.nodes {
		if g.nodes[i].isParam && g.nodes[i].paramID == paramID {
			return i
		}
	}
	return -1
}

func (g *gradBuilder) newValueNode(frame *adFrame, ty ir.Type, expr ir.Expr) int {
	valID := g.newLocal("v", ty, false)
	adjID := g.newLocal("g", ty, true)
	frame.fwd = append(frame.fwd, &ir.LocalSet{
		Pos:     g.primal.Pos,
		LocalID: valID,
		Val:     expr,
	})
	id := len(g.nodes)
	g.nodes = append(g.nodes, adNode{
		id: id, ty: ty, valID: valID, adjID: adjID, paramID: -1, loopAdjID: -1,
	})
	return id
}

func (g *gradBuilder) newAliasNode(valID, adjID int, ty ir.Type) int {
	id := len(g.nodes)
	g.nodes = append(g.nodes, adNode{
		id: id, ty: ty, valID: valID, adjID: adjID, paramID: -1, loopAdjID: -1,
	})
	return id
}

func (g *gradBuilder) nodeValExpr(nid int) ir.Expr {
	nd := g.nodes[nid]
	if nd.constVal != nil {
		return nd.constVal
	}
	return localGet(nd.valID, nd.ty)
}

func (g *gradBuilder) addGradStmt(dstNID int, delta ir.Expr) []ir.Stmt {
	nd := g.nodes[dstNID]
	if nd.adjID < 0 {
		return nil
	}
	return []ir.Stmt{
		&ir.LocalSet{
			Pos:     g.primal.Pos,
			LocalID: nd.adjID,
			Val:     binAdd(nd.ty, localGet(nd.adjID, nd.ty), delta),
		},
	}
}

func (g *gradBuilder) subGradStmt(dstNID int, delta ir.Expr) []ir.Stmt {
	nd := g.nodes[dstNID]
	if nd.adjID < 0 {
		return nil
	}
	return []ir.Stmt{
		&ir.LocalSet{
			Pos:     g.primal.Pos,
			LocalID: nd.adjID,
			Val:     binSub(nd.ty, localGet(nd.adjID, nd.ty), delta),
		},
	}
}

func (g *gradBuilder) emitBlock(stmts []ir.Stmt, frame *adFrame) (lossNode int, returned bool, err error) {
	lossNode = -1
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			ty := g.primalTyByID[s.LocalID]
			if ty.Kind == ir.TypeInvalid || ty.Kind == ir.TypeAny {
				ty = s.Val.Type()
				if ty.Kind == ir.TypeInvalid || ty.Kind == ir.TypeAny {
					ty = g.inferExprType(s.Val)
				}
				g.primalTyByID[s.LocalID] = ty
			}
			if isFloatScalar(ty) {
				nid, err := g.emitDiffExpr(s.Val, frame, ty)
				if err != nil {
					return -1, false, err
				}
				g.varEnv[s.LocalID] = nid
			} else {
				// Non-differentiable local (loop index, length, bool flag).
				gid, ok := g.nonDiffLocals[s.LocalID]
				if !ok {
					gid = g.newLocal("nd", ty, true)
					g.nonDiffLocals[s.LocalID] = gid
				}
				valExpr, err := g.emitNonDiffExpr(s.Val)
				if err != nil {
					return -1, false, err
				}
				frame.fwd = append(frame.fwd, &ir.LocalSet{
					Pos: s.Pos, LocalID: gid, Val: valExpr,
				})
			}

		case *ir.Return:
			if s.Val == nil {
				return -1, false, fmt.Errorf("void return in differentiable function")
			}
			nid, err := g.emitDiffExpr(s.Val, frame, g.retTy)
			if err != nil {
				return -1, false, err
			}
			lossNode = nid
			returned = true
			return lossNode, true, nil

		case *ir.If:
			retNode, hasRet, err := g.emitIf(s, frame)
			if err != nil {
				return -1, false, err
			}
			if hasRet {
				return retNode, true, nil
			}

		case *ir.ForRange:
			if err := g.emitForRange(s, frame); err != nil {
				return -1, false, err
			}

		case *ir.Eval:
			// Ignore pure side-effect-free expressions; disallow mutations.
			continue

		default:
			return -1, false, fmt.Errorf("unsupported MIR statement %T in @grad function", st)
		}
	}
	return lossNode, returned, nil
}

func (g *gradBuilder) emitIf(s *ir.If, frame *adFrame) (retNode int, hasRet bool, err error) {
	condExpr, err := g.emitNonDiffExpr(s.Cond)
	if err != nil {
		return -1, false, err
	}
	condID := g.newLocal("cond", ir.TyBool, false)
	frame.fwd = append(frame.fwd, &ir.LocalSet{
		Pos: s.Pos, LocalID: condID, Val: condExpr,
	})

	// Snapshot incoming env so both branches see identical bindings.
	envBefore := copyIntMap(g.varEnv)
	ndBefore := copyIntMap(g.nonDiffLocals)

	thenFrame := &adFrame{}
	g.varEnv = copyIntMap(envBefore)
	g.nonDiffLocals = copyIntMap(ndBefore)
	thenRet, thenHasRet, err := g.emitBlock(s.Then, thenFrame)
	if err != nil {
		return -1, false, err
	}
	thenEnv := copyIntMap(g.varEnv)
	thenND := copyIntMap(g.nonDiffLocals)

	elseFrame := &adFrame{}
	g.varEnv = copyIntMap(envBefore)
	g.nonDiffLocals = copyIntMap(ndBefore)
	elseRet, elseHasRet, err := g.emitBlock(s.Else, elseFrame)
	if err != nil {
		return -1, false, err
	}
	elseEnv := copyIntMap(g.varEnv)
	elseND := copyIntMap(g.nonDiffLocals)

	// Restore merged non-diff locals.
	g.nonDiffLocals = ndBefore
	for k, v := range thenND {
		if _, exists := g.nonDiffLocals[k]; !exists {
			g.nonDiffLocals[k] = v
		}
	}
	for k, v := range elseND {
		if _, exists := g.nonDiffLocals[k]; !exists {
			g.nonDiffLocals[k] = v
		}
	}

	// Early-return if/else (e.g., if x > 0 { return a } else { return b }).
	if thenHasRet && elseHasRet {
		mergeVal := g.newLocal("mv", g.retTy, true)
		mergeAdj := g.newLocal("mg", g.retTy, true)
		thenFrame.fwd = append(thenFrame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: mergeVal, Val: g.nodeValExpr(thenRet)})
		elseFrame.fwd = append(elseFrame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: mergeVal, Val: g.nodeValExpr(elseRet)})
		frame.fwd = append(frame.fwd, &ir.If{
			Pos: s.Pos, Cond: localGet(condID, ir.TyBool), Then: thenFrame.fwd, Else: elseFrame.fwd,
		})
		var revThen, revElse []ir.Stmt
		if tn := g.nodes[thenRet]; tn.adjID >= 0 {
			revThen = append(revThen, &ir.LocalSet{Pos: s.Pos, LocalID: tn.adjID, Val: binAdd(g.retTy, localGet(tn.adjID, g.retTy), localGet(mergeAdj, g.retTy))})
		}
		revThen = append(revThen, thenFrame.emitReverse()...)
		if en := g.nodes[elseRet]; en.adjID >= 0 {
			revElse = append(revElse, &ir.LocalSet{Pos: s.Pos, LocalID: en.adjID, Val: binAdd(g.retTy, localGet(en.adjID, g.retTy), localGet(mergeAdj, g.retTy))})
		}
		revElse = append(revElse, elseFrame.emitReverse()...)
		frame.pushRev(&ir.If{
			Pos: s.Pos, Cond: localGet(condID, ir.TyBool), Then: revThen, Else: revElse,
		})
		return g.newAliasNode(mergeVal, mergeAdj, g.retTy), true, nil
	}
	if thenHasRet || elseHasRet {
		return -1, false, fmt.Errorf("asymmetric return in if/else branch is not supported in @grad")
	}

	// Merge mutated differentiable locals via phi locals.
	type phiInfo struct {
		localID  int
		ty       ir.Type
		mergeVal int
		mergeAdj int
		thenNID  int
		elseNID  int
	}
	var phis []phiInfo
	g.varEnv = copyIntMap(envBefore)
	for lid, origNID := range envBefore {
		tNID, tOK := thenEnv[lid]
		eNID, eOK := elseEnv[lid]
		if !tOK {
			tNID = origNID
		}
		if !eOK {
			eNID = origNID
		}
		if tNID == origNID && eNID == origNID {
			continue
		}
		ty := g.nodes[origNID].ty
		mv := g.newLocal("pv", ty, true)
		mg := g.newLocal("pg", ty, true)
		thenFrame.fwd = append(thenFrame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: mv, Val: g.nodeValExpr(tNID)})
		elseFrame.fwd = append(elseFrame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: mv, Val: g.nodeValExpr(eNID)})
		phis = append(phis, phiInfo{localID: lid, ty: ty, mergeVal: mv, mergeAdj: mg, thenNID: tNID, elseNID: eNID})
		g.varEnv[lid] = g.newAliasNode(mv, mg, ty)
	}

	frame.fwd = append(frame.fwd, &ir.If{
		Pos: s.Pos, Cond: localGet(condID, ir.TyBool), Then: thenFrame.fwd, Else: elseFrame.fwd,
	})

	// Reverse pass: route mergeAdj into whichever branch executed, then reverse that branch.
	var revThen, revElse []ir.Stmt
	for _, ph := range phis {
		if tn := g.nodes[ph.thenNID]; tn.adjID >= 0 {
			revThen = append(revThen, &ir.LocalSet{Pos: s.Pos, LocalID: tn.adjID, Val: binAdd(ph.ty, localGet(tn.adjID, ph.ty), localGet(ph.mergeAdj, ph.ty))})
		}
		if en := g.nodes[ph.elseNID]; en.adjID >= 0 {
			revElse = append(revElse, &ir.LocalSet{Pos: s.Pos, LocalID: en.adjID, Val: binAdd(ph.ty, localGet(en.adjID, ph.ty), localGet(ph.mergeAdj, ph.ty))})
		}
	}
	revThen = append(revThen, thenFrame.emitReverse()...)
	revElse = append(revElse, elseFrame.emitReverse()...)
	frame.pushRev(&ir.If{
		Pos: s.Pos, Cond: localGet(condID, ir.TyBool), Then: revThen, Else: revElse,
	})
	return -1, false, nil
}

func (g *gradBuilder) emitForRange(s *ir.ForRange, frame *adFrame) error {
	startVal, startConst := evalConstInt(s.Start)
	endVal, endConst := evalConstInt(s.End)

	// Path A: Constant-bound ForRange -> compile-time unroll (handles arbitrary nonlinear recurrences & nesting!).
	if startConst && endConst {
		limit := endVal
		if s.Inclusive {
			limit++
		}
		trip := limit - startVal
		if trip <= 0 {
			return nil
		}
		if trip > int64(g.maxUnroll) {
			return fmt.Errorf("constant loop trip count %d exceeds MaxUnroll=%d", trip, g.maxUnroll)
		}
		itemTy := g.primalTyByID[s.ItemID]
		if itemTy.Kind == ir.TypeInvalid {
			itemTy = ir.TyI64
			g.primalTyByID[s.ItemID] = itemTy
		}
		for idx := startVal; idx < limit; idx++ {
			iterID := g.newLocal("li", itemTy, false)
			g.nonDiffLocals[s.ItemID] = iterID
			frame.fwd = append(frame.fwd, &ir.LocalSet{
				Pos: s.Pos, LocalID: iterID, Val: &ir.ConstInt{Ty: itemTy, Val: uint64(idx)},
			})
			if _, hasRet, err := g.emitBlock(s.Body, frame); err != nil {
				return err
			} else if hasRet {
				return fmt.Errorf("return inside unrolled loop is not supported in @grad")
			}
		}
		return nil
	}

	// Path B: Dynamic-bound ForRange -> zero-alloc checkpointed reverse loop for additive accumulators.
	// Example: `for i in 0..n { acc = acc + w[i] * x[i]; }`
	// Because d(acc_next)/d(acc_prev) == 1 and the delta does not depend on acc,
	// recomputing each iteration's forward delta in reverse order yields exact gradients
	// for arbitrary dynamic n with O(1) memory and 0 heap allocations!
	startExpr, err := g.emitNonDiffExpr(s.Start)
	if err != nil {
		return err
	}
	endExpr, err := g.emitNonDiffExpr(s.End)
	if err != nil {
		return err
	}
	loID := g.newLocal("lo", ir.TyI64, false)
	hiID := g.newLocal("hi", ir.TyI64, false)
	frame.fwd = append(frame.fwd,
		&ir.LocalSet{Pos: s.Pos, LocalID: loID, Val: castToI64(startExpr)},
		&ir.LocalSet{Pos: s.Pos, LocalID: hiID, Val: castToI64(endExpr)},
	)
	if s.Inclusive {
		frame.fwd = append(frame.fwd, &ir.LocalSet{
			Pos: s.Pos, LocalID: hiID,
			Val: &ir.Binary{Op: "+", Left: localGet(hiID, ir.TyI64), Right: intConstI64(1), Ty: ir.TyI64},
		})
	}

	// Identify loop-carried additive accumulators modified by body.
	type addUpdate struct {
		accLocalID int
		accTy      ir.Type
		sign       float64 // +1 for acc+delta, -1 for acc-delta
		deltaExpr  ir.Expr
		preNodeID  int
		accValID   int
		accAdjID   int
	}
	var updates []addUpdate
	for _, st := range s.Body {
		ls, ok := st.(*ir.LocalSet)
		if !ok {
			return fmt.Errorf("dynamic loop in @grad currently supports scalar additive updates (got %T)", st)
		}
		preNID, exists := g.varEnv[ls.LocalID]
		if !exists {
			// Local scratch inside the loop body (handled in iteration pass below).
			continue
		}
		bin, isBin := ls.Val.(*ir.Binary)
		if !isBin || (bin.Op != "+" && bin.Op != "-") {
			return fmt.Errorf("dynamic loop accumulator update must be additive (`acc = acc +/- expr`); use constant bounds for nonlinear recurrences")
		}
		lg, isLG := bin.Left.(*ir.LocalGet)
		if !isLG || lg.LocalID != ls.LocalID {
			return fmt.Errorf("dynamic loop accumulator update must have accumulator on LHS (`acc = acc +/- expr`)")
		}
		if exprUsesLocal(bin.Right, ls.LocalID) {
			return fmt.Errorf("dynamic loop additive delta references accumulator %d; use constant bounds for nonlinear recurrences", ls.LocalID)
		}
		sign := 1.0
		if bin.Op == "-" {
			sign = -1.0
		}
		ty := g.nodes[preNID].ty
		accValID := g.newLocal("lcv", ty, true)
		accAdjID := g.newLocal("lcg", ty, true)
		updates = append(updates, addUpdate{
			accLocalID: ls.LocalID,
			accTy:      ty,
			sign:       sign,
			deltaExpr:  bin.Right,
			preNodeID:  preNID,
			accValID:   accValID,
			accAdjID:   accAdjID,
		})
	}
	if len(updates) == 0 {
		return fmt.Errorf("dynamic loop in @grad updates no outer accumulator")
	}

	// Build forward loop.
	fwdIdx := g.newLocal("fi", ir.TyI64, true)
	revIdx := g.newLocal("ri", ir.TyI64, true)
	g.nonDiffLocals[s.ItemID] = fwdIdx
	var fwdBody []ir.Stmt

	for _, u := range updates {
		frame.fwd = append(frame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: u.accValID, Val: g.nodeValExpr(u.preNodeID)})
	}

	savedEnv := copyIntMap(g.varEnv)
	savedNodesLen := len(g.nodes)
	tmpFrame := &adFrame{}
	for _, st := range s.Body {
		ls := st.(*ir.LocalSet)
		isAcc := false
		for _, u := range updates {
			if u.accLocalID == ls.LocalID {
				dExpr, err := g.emitNonDiffExpr(u.deltaExpr)
				if err != nil {
					return err
				}
				op := "+"
				if u.sign < 0 {
					op = "-"
				}
				fwdBody = append(fwdBody, &ir.LocalSet{
					Pos: s.Pos, LocalID: u.accValID,
					Val: &ir.Binary{Op: op, Left: localGet(u.accValID, u.accTy), Right: dExpr, Ty: u.accTy},
				})
				isAcc = true
				break
			}
		}
		if !isAcc {
			valE, err := g.emitNonDiffExpr(ls.Val)
			if err != nil {
				return err
			}
			ty := g.primalTyByID[ls.LocalID]
			if ty.Kind == ir.TypeInvalid || ty.Kind == ir.TypeAny {
				ty = ls.Val.Type()
				g.primalTyByID[ls.LocalID] = ty
			}
			lid := g.newLocal("fl", ty, true)
			g.nonDiffLocals[ls.LocalID] = lid
			fwdBody = append(fwdBody, &ir.LocalSet{Pos: s.Pos, LocalID: lid, Val: valE})
		}
	}
	_ = tmpFrame
	_ = savedNodesLen

	frame.fwd = append(frame.fwd, &ir.ForRange{
		Pos:    s.Pos,
		ItemID: fwdIdx,
		Start:  localGet(loID, ir.TyI64),
		End:    localGet(hiID, ir.TyI64),
		Body:   fwdBody,
	})

	// Build checkpointed reverse loop (recomputing scalar deltas with revIdx from hi-1 down to lo).
	var revLoopStmts []ir.Stmt
	g.nonDiffLocals[s.ItemID] = revIdx
	g.varEnv = copyIntMap(savedEnv)
	revBodyFrame := &adFrame{}
	var revLocalZero []ir.Stmt
	startRevNodeIdx := len(g.nodes)

	for _, st := range s.Body {
		ls := st.(*ir.LocalSet)
		handledAcc := false
		for _, u := range updates {
			if u.accLocalID == ls.LocalID {
				dnid, err := g.emitDiffExpr(u.deltaExpr, revBodyFrame, u.accTy)
				if err != nil {
					return err
				}
				if u.sign > 0 {
					revBodyFrame.pushRev(g.addGradStmt(dnid, localGet(u.accAdjID, u.accTy))...)
				} else {
					revBodyFrame.pushRev(g.subGradStmt(dnid, localGet(u.accAdjID, u.accTy))...)
				}
				handledAcc = true
				break
			}
		}
		if !handledAcc {
			ty := g.primalTyByID[ls.LocalID]
			nid, err := g.emitDiffExpr(ls.Val, revBodyFrame, ty)
			if err != nil {
				return err
			}
			g.varEnv[ls.LocalID] = nid
		}
	}
	// Reset iteration-local adjoints on every reverse iteration!
	for ni := startRevNodeIdx; ni < len(g.nodes); ni++ {
		if g.nodes[ni].adjID >= 0 {
			revLocalZero = append(revLocalZero, &ir.LocalSet{
				Pos: s.Pos, LocalID: g.nodes[ni].adjID, Val: floatConst(g.nodes[ni].ty, 0),
			})
		}
	}
	// Zero any parameter/outer node adjoints touched? No — only nodes created inside the reverse iteration!
	var revIterBody []ir.Stmt
	revIterBody = append(revIterBody, revLocalZero...)
	revIterBody = append(revIterBody, revBodyFrame.fwd...)
	revIterBody = append(revIterBody, revBodyFrame.emitReverse()...)

	revLoopStmts = append(revLoopStmts, &ir.ForRange{
		Pos:    s.Pos,
		ItemID: revIdx,
		Start:  localGet(loID, ir.TyI64),
		End:    localGet(hiID, ir.TyI64),
		Body:   revIterBody,
	})
	// Route post-loop accumulator adjoint back into pre-loop accumulator node.
	for _, u := range updates {
		revLoopStmts = append(revLoopStmts, g.addGradStmt(u.preNodeID, localGet(u.accAdjID, u.accTy))...)
	}
	frame.pushRev(revLoopStmts...)

	// Update outer varEnv to post-loop accumulator alias nodes.
	g.varEnv = copyIntMap(savedEnv)
	for _, u := range updates {
		g.varEnv[u.accLocalID] = g.newAliasNode(u.accValID, u.accAdjID, u.accTy)
	}
	return nil
}

func (g *gradBuilder) emitDiffExpr(e ir.Expr, frame *adFrame, expected ir.Type) (int, error) {
	if e == nil {
		return -1, fmt.Errorf("nil expression")
	}
	switch x := e.(type) {
	case *ir.ConstFloat:
		ty := x.Ty
		if ty.Kind != ir.TypeF64 && ty.Kind != ir.TypeF32 {
			ty = expected
		}
		if ty.Kind != ir.TypeF64 && ty.Kind != ir.TypeF32 {
			ty = ir.TyF64
		}
		return g.newConstNode(floatConst(ty, x.Val)), nil

	case *ir.ConstInt:
		ty := resolveFloatType(x.Ty, expected)
		return g.newConstNode(floatConst(ty, float64(x.Val))), nil

	case *ir.LocalGet:
		if nid, ok := g.varEnv[x.LocalID]; ok {
			return nid, nil
		}
		return -1, fmt.Errorf("local %d is not tracked as a differentiable float value", x.LocalID)

	case *ir.IndexGet:
		lg, ok := x.Base.(*ir.LocalGet)
		if !ok {
			return -1, fmt.Errorf("slice IndexGet base must be a parameter local in @grad")
		}
		dSliceID, isDiffSlice := g.sliceGradParam[lg.LocalID]
		elemTy := x.Ty
		if !isFloatScalar(elemTy) && x.Base.Type().Elem != nil {
			elemTy = *x.Base.Type().Elem
		}
		idxExpr, err := g.emitNonDiffExpr(x.Index)
		if err != nil {
			return -1, err
		}
		idxTmp := g.newLocal("idx", ir.TyI64, false)
		frame.fwd = append(frame.fwd, &ir.LocalSet{
			Pos: g.primal.Pos, LocalID: idxTmp, Val: castToI64(idxExpr),
		})
		loadExpr := &ir.IndexGet{
			Base:  localGet(lg.LocalID, g.primalTyByID[lg.LocalID]),
			Index: localGet(idxTmp, ir.TyI64),
			Ty:    elemTy,
		}
		nid := g.newValueNode(frame, elemTy, loadExpr)
		if isDiffSlice {
			nd := g.nodes[nid]
			dSliceTy := ir.SliceOf(elemTy, true)
			frame.pushRev(&ir.IndexSet{
				Pos:   g.primal.Pos,
				Base:  localGet(dSliceID, dSliceTy),
				Index: localGet(idxTmp, ir.TyI64),
				Val: binAdd(elemTy,
					&ir.IndexGet{Base: localGet(dSliceID, dSliceTy), Index: localGet(idxTmp, ir.TyI64), Ty: elemTy},
					localGet(nd.adjID, elemTy)),
			})
		}
		return nid, nil

	case *ir.Unary:
		if x.Op == "-" {
			opTy := resolveFloatType(x.Ty, expected)
			an, err := g.emitDiffExpr(x.Operand, frame, opTy)
			if err != nil {
				return -1, err
			}
			ty := g.nodes[an].ty
			nid := g.newValueNode(frame, ty, &ir.Unary{Op: "-", Operand: g.nodeValExpr(an), Ty: ty})
			frame.pushRev(g.subGradStmt(an, localGet(g.nodes[nid].adjID, ty))...)
			return nid, nil
		}
		return -1, fmt.Errorf("unsupported unary op %q in @grad", x.Op)

	case *ir.Binary:
		opTy := resolveFloatType(x.Ty, expected)
		ln, err := g.emitDiffExpr(x.Left, frame, opTy)
		if err != nil {
			return -1, err
		}
		rn, err := g.emitDiffExpr(x.Right, frame, g.nodes[ln].ty)
		if err != nil {
			return -1, err
		}
		ty := g.nodes[ln].ty
		if g.nodes[rn].ty.Kind != ty.Kind {
			rn = g.emitCastNode(rn, ty, frame)
		}
		expr := &ir.Binary{Op: x.Op, Left: g.nodeValExpr(ln), Right: g.nodeValExpr(rn), Ty: ty}
		nid := g.newValueNode(frame, ty, expr)
		gn := localGet(g.nodes[nid].adjID, ty)

		switch x.Op {
		case "+":
			var rev []ir.Stmt
			rev = append(rev, g.addGradStmt(ln, gn)...)
			rev = append(rev, g.addGradStmt(rn, gn)...)
			frame.pushRev(rev...)
		case "-":
			var rev []ir.Stmt
			rev = append(rev, g.addGradStmt(ln, gn)...)
			rev = append(rev, g.subGradStmt(rn, gn)...)
			frame.pushRev(rev...)
		case "*":
			var rev []ir.Stmt
			rev = append(rev, g.addGradStmt(ln, binMul(ty, gn, g.nodeValExpr(rn)))...)
			rev = append(rev, g.addGradStmt(rn, binMul(ty, gn, g.nodeValExpr(ln)))...)
			frame.pushRev(rev...)
		case "/":
			// d(a/b)/da = 1/b, d(a/b)/db = -(a/b)/b = -v/b
			var rev []ir.Stmt
			rev = append(rev, g.addGradStmt(ln, binDiv(ty, gn, g.nodeValExpr(rn)))...)
			rev = append(rev, g.subGradStmt(rn, binDiv(ty, binMul(ty, gn, g.nodeValExpr(nid)), g.nodeValExpr(rn)))...)
			frame.pushRev(rev...)
		default:
			return -1, fmt.Errorf("unsupported binary op %q in @grad", x.Op)
		}
		return nid, nil

	case *ir.Cast:
		dstTy := x.DstTy
		if !isFloatScalar(dstTy) {
			return -1, fmt.Errorf("unsupported non-float cast to %s in @grad", dstTy)
		}
		srcTy := x.Src.Type()
		if !isFloatScalar(srcTy) {
			// Constant integer cast -> zero-derivative constant float.
			ce, err := g.emitNonDiffExpr(x.Src)
			if err != nil {
				return -1, err
			}
			nid := g.newValueNode(frame, dstTy, &ir.Cast{Src: ce, DstTy: dstTy})
			return nid, nil
		}
		sn, err := g.emitDiffExpr(x.Src, frame, srcTy)
		if err != nil {
			return -1, err
		}
		return g.emitCastNode(sn, dstTy, frame), nil

	case *ir.MathUnary:
		op, err := mathcall.GradUnary(x)
		if err != nil {
			return -1, err
		}
		if op == "from_bits" {
			return g.newConstNode(x), nil
		}
		an, err := g.emitDiffExpr(x.Arg, frame, x.Ty)
		if err != nil {
			return -1, err
		}
		return g.emitElementaryUnary(op, an, frame)

	case *ir.MathBinary:
		ty := resolveFloatType(x.Ty, expected)
		ln, err := g.emitDiffExpr(x.A, frame, ty)
		if err != nil {
			return -1, err
		}
		rn, err := g.emitDiffExpr(x.B, frame, g.nodes[ln].ty)
		if err != nil {
			return -1, err
		}
		return g.emitElementaryBinary(x.Op, "", ln, rn, frame)

	case *ir.Call:
		ty := resolveFloatType(x.Ty, expected)
		if len(x.Args) == 1 {
			op := normalizeMathName(x.FuncName)
			if op != "" {
				an, err := g.emitDiffExpr(x.Args[0], frame, ty)
				if err != nil {
					return -1, err
				}
				return g.emitElementaryUnary(op, an, frame)
			}
		}
		if len(x.Args) == 2 {
			op := normalizeMathName(x.FuncName)
			helper := ""
			if bound := mathcall.GradBound(x); bound != "" {
				op, helper = bound, x.FuncName
			}
			if op == "min" || op == "max" {
				ln, err := g.emitDiffExpr(x.Args[0], frame, ty)
				if err != nil {
					return -1, err
				}
				rn, err := g.emitDiffExpr(x.Args[1], frame, g.nodes[ln].ty)
				if err != nil {
					return -1, err
				}
				ln = g.emitCastNode(ln, ty, frame)
				rn = g.emitCastNode(rn, ty, frame)
				return g.emitElementaryBinary(op, helper, ln, rn, frame)
			}
		}
		return -1, fmt.Errorf("unsupported call %q in @grad (supported: exp, log, sin, cos, tanh, sigmoid, relu, sqrt, abs, min, max)", x.FuncName)

	default:
		return -1, fmt.Errorf("unsupported expression %T in @grad", e)
	}
}

func (g *gradBuilder) emitCastNode(sn int, dstTy ir.Type, frame *adFrame) int {
	srcTy := g.nodes[sn].ty
	if srcTy.Kind == dstTy.Kind {
		return sn
	}
	nid := g.newValueNode(frame, dstTy, &ir.Cast{Src: g.nodeValExpr(sn), DstTy: dstTy})
	frame.pushRev(g.addGradStmt(sn, &ir.Cast{Src: localGet(g.nodes[nid].adjID, dstTy), DstTy: srcTy})...)
	return nid
}

func (g *gradBuilder) emitElementaryUnary(op string, an int, frame *adFrame) (int, error) {
	op = strings.TrimPrefix(strings.TrimPrefix(op, "f64_"), "f32_")
	ty := g.nodes[an].ty
	aVal := g.nodeValExpr(an)

	switch op {
	case "sqrt":
		mop := "f64_sqrt"
		if ty.Kind == ir.TypeF32 {
			mop = "f32_sqrt"
		}
		nid := g.newValueNode(frame, ty, &ir.MathUnary{Op: mop, Arg: aVal, Ty: ty})
		v := g.nodeValExpr(nid)
		gn := localGet(g.nodes[nid].adjID, ty)
		delta := binMul(ty, gn, binDiv(ty, floatConst(ty, 0.5), v))
		frame.pushRev(&ir.If{
			Pos:  g.primal.Pos,
			Cond: &ir.Binary{Op: ">", Left: v, Right: floatConst(ty, 0), Ty: ir.TyBool},
			Then: g.addGradStmt(an, delta),
		})
		return nid, nil

	case "abs", "fabs":
		mop := "f64_abs"
		if ty.Kind == ir.TypeF32 {
			mop = "f32_abs"
		}
		nid := g.newValueNode(frame, ty, &ir.MathUnary{Op: mop, Arg: aVal, Ty: ty})
		gn := localGet(g.nodes[nid].adjID, ty)
		frame.pushRev(&ir.If{
			Pos:  g.primal.Pos,
			Cond: &ir.Binary{Op: ">", Left: aVal, Right: floatConst(ty, 0), Ty: ir.TyBool},
			Then: g.addGradStmt(an, gn),
			Else: []ir.Stmt{
				&ir.If{
					Pos:  g.primal.Pos,
					Cond: &ir.Binary{Op: "<", Left: aVal, Right: floatConst(ty, 0), Ty: ir.TyBool},
					Then: g.subGradStmt(an, gn),
				},
			},
		})
		return nid, nil

	case "relu":
		valID := g.newLocal("relu", ty, true)
		adjID := g.newLocal("grelu", ty, true)
		frame.fwd = append(frame.fwd, &ir.If{
			Pos:  g.primal.Pos,
			Cond: &ir.Binary{Op: ">", Left: aVal, Right: floatConst(ty, 0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.LocalSet{Pos: g.primal.Pos, LocalID: valID, Val: aVal}},
			Else: []ir.Stmt{&ir.LocalSet{Pos: g.primal.Pos, LocalID: valID, Val: floatConst(ty, 0)}},
		})
		nid := g.newAliasNode(valID, adjID, ty)
		frame.pushRev(&ir.If{
			Pos:  g.primal.Pos,
			Cond: &ir.Binary{Op: ">", Left: aVal, Right: floatConst(ty, 0), Ty: ir.TyBool},
			Then: g.addGradStmt(an, localGet(adjID, ty)),
		})
		return nid, nil

	case "exp":
		helper := g.useMathHelper("exp", ty)
		nid := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{aVal}, Ty: ty})
		gn := localGet(g.nodes[nid].adjID, ty)
		frame.pushRev(g.addGradStmt(an, binMul(ty, gn, g.nodeValExpr(nid)))...)
		return nid, nil

	case "log":
		helper := g.useMathHelper("log", ty)
		nid := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{aVal}, Ty: ty})
		gn := localGet(g.nodes[nid].adjID, ty)
		frame.pushRev(g.addGradStmt(an, binDiv(ty, gn, aVal))...)
		return nid, nil

	case "sin":
		sinH := g.useMathHelper("sin", ty)
		cosH := g.useMathHelper("cos", ty)
		nid := g.newValueNode(frame, ty, &ir.Call{FuncName: sinH, Args: []ir.Expr{aVal}, Ty: ty})
		gn := localGet(g.nodes[nid].adjID, ty)
		frame.pushRev(g.addGradStmt(an, binMul(ty, gn, &ir.Call{FuncName: cosH, Args: []ir.Expr{aVal}, Ty: ty}))...)
		return nid, nil

	case "cos":
		cosH := g.useMathHelper("cos", ty)
		sinH := g.useMathHelper("sin", ty)
		nid := g.newValueNode(frame, ty, &ir.Call{FuncName: cosH, Args: []ir.Expr{aVal}, Ty: ty})
		gn := localGet(g.nodes[nid].adjID, ty)
		frame.pushRev(g.subGradStmt(an, binMul(ty, gn, &ir.Call{FuncName: sinH, Args: []ir.Expr{aVal}, Ty: ty}))...)
		return nid, nil

	case "tanh":
		helper := g.useMathHelper("tanh", ty)
		nid := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{aVal}, Ty: ty})
		v := g.nodeValExpr(nid)
		gn := localGet(g.nodes[nid].adjID, ty)
		deriv := binSub(ty, floatConst(ty, 1.0), binMul(ty, v, v))
		frame.pushRev(g.addGradStmt(an, binMul(ty, gn, deriv))...)
		return nid, nil

	case "sigmoid":
		helper := g.useMathHelper("sigmoid", ty)
		nid := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{aVal}, Ty: ty})
		v := g.nodeValExpr(nid)
		gn := localGet(g.nodes[nid].adjID, ty)
		deriv := binMul(ty, v, binSub(ty, floatConst(ty, 1.0), v))
		frame.pushRev(g.addGradStmt(an, binMul(ty, gn, deriv))...)
		return nid, nil

	default:
		return -1, fmt.Errorf("unsupported elementary math op %q in @grad", op)
	}
}

func (g *gradBuilder) emitElementaryBinary(op, helper string, ln, rn int, frame *adFrame) (int, error) {
	op = strings.TrimPrefix(strings.TrimPrefix(op, "f64_"), "f32_")
	if op != "min" && op != "max" {
		return -1, fmt.Errorf("unsupported binary math op %q in @grad", op)
	}
	ty := g.nodes[ln].ty
	if g.nodes[rn].ty.Kind != ty.Kind {
		rn = g.emitCastNode(rn, ty, frame)
	}
	lVal := g.nodeValExpr(ln)
	rVal := g.nodeValExpr(rn)
	nid := g.newValueNode(frame, ty, mathcall.GradBoundValue(op, helper, lVal, rVal))
	gn := localGet(g.nodes[nid].adjID, ty)
	cmp := "<="
	if op == "max" {
		cmp = ">="
	}
	frame.pushRev(&ir.If{
		Pos:  g.primal.Pos,
		Cond: &ir.Binary{Op: cmp, Left: lVal, Right: rVal, Ty: ir.TyBool},
		Then: g.addGradStmt(ln, gn),
		Else: g.addGradStmt(rn, gn),
	})
	return nid, nil
}

func (g *gradBuilder) emitNonDiffExpr(e ir.Expr) (ir.Expr, error) {
	switch x := e.(type) {
	case *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool:
		return x, nil
	case *ir.LocalGet:
		if nid, ok := g.varEnv[x.LocalID]; ok {
			return g.nodeValExpr(nid), nil
		}
		if gid, ok := g.nonDiffLocals[x.LocalID]; ok {
			ty := g.fn.LocalByID(gid).Type
			if ty.Kind == ir.TypeInvalid || ty.Kind == ir.TypeAny {
				ty = x.Ty
			}
			return localGet(gid, ty), nil
		}
		return localGet(x.LocalID, x.Ty), nil
	case *ir.Unary:
		op, err := g.emitNonDiffExpr(x.Operand)
		if err != nil {
			return nil, err
		}
		return &ir.Unary{Op: x.Op, Operand: op, Ty: x.Ty}, nil
	case *ir.Binary:
		l, err := g.emitNonDiffExpr(x.Left)
		if err != nil {
			return nil, err
		}
		r, err := g.emitNonDiffExpr(x.Right)
		if err != nil {
			return nil, err
		}
		return &ir.Binary{Op: x.Op, Left: l, Right: r, Ty: x.Ty}, nil
	case *ir.Cast:
		s, err := g.emitNonDiffExpr(x.Src)
		if err != nil {
			return nil, err
		}
		return &ir.Cast{Src: s, DstTy: x.DstTy}, nil
	case *ir.IndexGet:
		b, err := g.emitNonDiffExpr(x.Base)
		if err != nil {
			return nil, err
		}
		idx, err := g.emitNonDiffExpr(x.Index)
		if err != nil {
			return nil, err
		}
		return &ir.IndexGet{Base: b, Index: idx, Ty: x.Ty}, nil
	case *ir.SliceLen:
		s, err := g.emitNonDiffExpr(x.Slice)
		if err != nil {
			return nil, err
		}
		return &ir.SliceLen{Slice: s}, nil
	case *ir.MathUnary:
		a, err := g.emitNonDiffExpr(x.Arg)
		if err != nil {
			return nil, err
		}
		return &ir.MathUnary{Op: x.Op, Arg: a, Ty: x.Ty}, nil
	case *ir.MathBinary:
		a, err := g.emitNonDiffExpr(x.A)
		if err != nil {
			return nil, err
		}
		b, err := g.emitNonDiffExpr(x.B)
		if err != nil {
			return nil, err
		}
		return &ir.MathBinary{Op: x.Op, A: a, B: b, Ty: x.Ty}, nil
	case *ir.Call:
		args := make([]ir.Expr, len(x.Args))
		for i, a := range x.Args {
			ae, err := g.emitNonDiffExpr(a)
			if err != nil {
				return nil, err
			}
			args[i] = ae
		}
		op := normalizeMathName(x.FuncName)
		if op != "" && len(args) == 1 {
			ty := x.Ty
			if !isFloatScalar(ty) {
				ty = args[0].Type()
			}
			if !isFloatScalar(ty) {
				ty = ir.TyF64
			}
			switch op {
			case "sqrt":
				mop := "f64_sqrt"
				if ty.Kind == ir.TypeF32 {
					mop = "f32_sqrt"
				}
				return &ir.MathUnary{Op: mop, Arg: args[0], Ty: ty}, nil
			case "abs", "fabs":
				mop := "f64_abs"
				if ty.Kind == ir.TypeF32 {
					mop = "f32_abs"
				}
				return &ir.MathUnary{Op: mop, Arg: args[0], Ty: ty}, nil
			default:
				h := g.useMathHelper(op, ty)
				return &ir.Call{FuncName: h, Args: args, Ty: ty}, nil
			}
		}
		if (op == "min" || op == "max") && len(args) == 2 {
			ty := x.Ty
			if !isFloatScalar(ty) {
				ty = args[0].Type()
			}
			mop := "f64_" + op
			if ty.Kind == ir.TypeF32 {
				mop = "f32_" + op
			}
			return &ir.MathBinary{Op: mop, A: args[0], B: args[1], Ty: ty}, nil
		}
		call := *x
		call.Args = args
		return &call, nil
	default:
		return nil, fmt.Errorf("unsupported non-diff expression %T", e)
	}
}

func (g *gradBuilder) inferExprType(e ir.Expr) ir.Type {
	switch x := e.(type) {
	case *ir.ConstFloat:
		return x.Ty
	case *ir.ConstInt:
		return x.Ty
	case *ir.ConstBool:
		return ir.TyBool
	case *ir.LocalGet:
		if t, ok := g.primalTyByID[x.LocalID]; ok && t.Kind != ir.TypeInvalid && t.Kind != ir.TypeAny {
			return t
		}
		return x.Ty
	case *ir.IndexGet:
		if bt := x.Base.Type(); bt.Elem != nil {
			return *bt.Elem
		}
		return x.Ty
	case *ir.Binary:
		if isFloatScalar(x.Ty) {
			return x.Ty
		}
		return g.inferExprType(x.Left)
	case *ir.Call:
		if len(x.Args) > 0 && normalizeMathName(x.FuncName) != "" {
			return g.inferExprType(x.Args[0])
		}
		return x.Ty
	default:
		return e.Type()
	}
}

// ── Pure Zero-Libm Math Helper Synthesis (Exact on C23 & WASM32) ──────────────

func normalizeMathName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.TrimPrefix(n, "std::math::")
	n = strings.TrimPrefix(n, "math::")
	n = strings.TrimPrefix(n, "f64_")
	n = strings.TrimPrefix(n, "f32_")
	switch n {
	case "exp", "log", "sin", "cos", "tanh", "sigmoid", "relu", "sqrt", "abs", "fabs", "min", "max":
		return n
	default:
		return ""
	}
}

func (g *gradBuilder) useMathHelper(op string, ty ir.Type) string {
	suffix := "_f64"
	if ty.Kind == ir.TypeF32 {
		suffix = "_f32"
	}
	name := "__kuda_ad_" + op + suffix
	g.mathHelpers[name] = true
	if ty.Kind == ir.TypeF32 {
		g.mathHelpers["__kuda_ad_"+op+"_f64"] = true
	}
	if op == "tanh" || op == "sigmoid" {
		g.mathHelpers["__kuda_ad_exp_f64"] = true
	}
	if op == "sin" || op == "cos" {
		g.mathHelpers["__kuda_ad_sin_f64"] = true
		g.mathHelpers["__kuda_ad_cos_f64"] = true
	}
	return name
}

func (g *gradBuilder) installMathHelpers() {
	order := []string{
		"__kuda_ad_exp_f64",
		"__kuda_ad_log_f64",
		"__kuda_ad_sin_f64",
		"__kuda_ad_cos_f64",
		"__kuda_ad_tanh_f64",
		"__kuda_ad_sigmoid_f64",
		"__kuda_ad_relu_f64",
		"__kuda_ad_exp_f32",
		"__kuda_ad_log_f32",
		"__kuda_ad_sin_f32",
		"__kuda_ad_cos_f32",
		"__kuda_ad_tanh_f32",
		"__kuda_ad_sigmoid_f32",
		"__kuda_ad_relu_f32",
	}
	for _, name := range order {
		if !g.mathHelpers[name] || g.mod.FuncByName(name) != nil {
			continue
		}
		var fn *ir.Func
		switch name {
		case "__kuda_ad_exp_f64":
			fn = buildExpF64Helper(g.primal.Targets)
		case "__kuda_ad_log_f64":
			fn = buildLogF64Helper(g.primal.Targets)
		case "__kuda_ad_sin_f64":
			fn = buildSinCosF64Helper("__kuda_ad_sin_f64", false, g.primal.Targets)
		case "__kuda_ad_cos_f64":
			fn = buildSinCosF64Helper("__kuda_ad_cos_f64", true, g.primal.Targets)
		case "__kuda_ad_tanh_f64":
			fn = buildTanhF64Helper(g.primal.Targets)
		case "__kuda_ad_sigmoid_f64":
			fn = buildSigmoidF64Helper(g.primal.Targets)
		case "__kuda_ad_relu_f64":
			fn = buildReluF64Helper(g.primal.Targets)
		default:
			// f32 thin wrapper delegating to exact f64 helper.
			op := strings.TrimSuffix(strings.TrimPrefix(name, "__kuda_ad_"), "_f32")
			fn = buildF32MathWrapper(name, "__kuda_ad_"+op+"_f64", g.primal.Targets)
		}
		g.mod.Funcs = append(g.mod.Funcs, fn)
	}
}

func (g *gradBuilder) rewritePrimalMathCalls(primal *ir.Func) {
	var rwExpr func(ir.Expr) ir.Expr
	var rwStmts func([]ir.Stmt)
	rwExpr = func(e ir.Expr) ir.Expr {
		if e == nil {
			return nil
		}
		switch x := e.(type) {
		case *ir.Unary:
			x.Operand = rwExpr(x.Operand)
		case *ir.MathUnary:
			x.Arg = rwExpr(x.Arg)
		case *ir.MathBinary:
			x.A = rwExpr(x.A)
			x.B = rwExpr(x.B)
		case *ir.Binary:
			x.Left = rwExpr(x.Left)
			x.Right = rwExpr(x.Right)
		case *ir.Cast:
			x.Src = rwExpr(x.Src)
		case *ir.IndexGet:
			x.Base = rwExpr(x.Base)
			x.Index = rwExpr(x.Index)
		case *ir.Call:
			for i := range x.Args {
				x.Args[i] = rwExpr(x.Args[i])
			}
			op := normalizeMathName(x.FuncName)
			if op != "" && len(x.Args) == 1 {
				ty := x.Ty
				if !isFloatScalar(ty) {
					ty = g.inferExprType(x.Args[0])
				}
				if !isFloatScalar(ty) {
					ty = ir.TyF64
				}
				switch op {
				case "sqrt":
					mop := "f64_sqrt"
					if ty.Kind == ir.TypeF32 {
						mop = "f32_sqrt"
					}
					return &ir.MathUnary{Op: mop, Arg: x.Args[0], Ty: ty}
				case "abs", "fabs":
					mop := "f64_abs"
					if ty.Kind == ir.TypeF32 {
						mop = "f32_abs"
					}
					return &ir.MathUnary{Op: mop, Arg: x.Args[0], Ty: ty}
				default:
					h := g.useMathHelper(op, ty)
					x.FuncName = h
					x.IsExtern = false
					x.Ty = ty
				}
			} else if (op == "min" || op == "max") && len(x.Args) == 2 {
				ty := x.Ty
				if !isFloatScalar(ty) {
					ty = g.inferExprType(x.Args[0])
				}
				mop := "f64_" + op
				if ty.Kind == ir.TypeF32 {
					mop = "f32_" + op
				}
				return &ir.MathBinary{Op: mop, A: x.Args[0], B: x.Args[1], Ty: ty}
			}
		}
		return e
	}
	rwStmts = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				s.Val = rwExpr(s.Val)
			case *ir.Return:
				s.Val = rwExpr(s.Val)
			case *ir.If:
				s.Cond = rwExpr(s.Cond)
				rwStmts(s.Then)
				rwStmts(s.Else)
			case *ir.ForRange:
				s.Start = rwExpr(s.Start)
				s.End = rwExpr(s.End)
				rwStmts(s.Body)
			case *ir.While:
				s.Cond = rwExpr(s.Cond)
				rwStmts(s.Body)
			case *ir.Eval:
				s.Expr = rwExpr(s.Expr)
			}
		}
	}
	rwStmts(primal.Body)
	// Ensure any newly referenced math helpers inside primal are also installed.
	g.installMathHelpers()
}

func buildF32MathWrapper(name, callee string, targets ir.Target) *ir.Func {
	return &ir.Func{
		Name:    name,
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF32, IsParam: true}},
		Ret:     ir.TyF32,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Cast{
				Src:   &ir.Call{FuncName: callee, Args: []ir.Expr{&ir.Cast{Src: localGet(0, ir.TyF32), DstTy: ir.TyF64}}, Ty: ir.TyF64},
				DstTy: ir.TyF32,
			}},
		},
	}
}

func buildReluF64Helper(targets ir.Target) *ir.Func {
	x := localGet(0, ir.TyF64)
	return &ir.Func{
		Name:    "__kuda_ad_relu_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Ret:     ir.TyF64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: x, Right: f64Const(0), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: x}},
				Else: []ir.Stmt{&ir.Return{Val: f64Const(0)}},
			},
		},
	}
}

// buildExpF64Helper synthesizes bit-exact pure-f64 exp(x) using Cody-Waite reduction
// and binary exponentiation for 2^k (zero libm, zero bitcast, |rel err| < 1e-15).
func buildExpF64Helper(targets ir.Target) *ir.Func {
	const (
		invLn2 = 1.44269504088896340736
		ln2Hi  = 0.69314718036912381649
		ln2Lo  = 1.90821492927058770002e-10
	)
	x := localGet(0, ir.TyF64)
	fn := &ir.Func{
		Name:    "__kuda_ad_exp_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "k", RawName: "k", Type: ir.TyI64, Mutable: true},
			{ID: 2, Name: "r", RawName: "r", Type: ir.TyF64, Mutable: true},
			{ID: 3, Name: "p", RawName: "p", Type: ir.TyF64, Mutable: true},
			{ID: 4, Name: "pow2", RawName: "pow2", Type: ir.TyF64, Mutable: true},
			{ID: 5, Name: "base", RawName: "base", Type: ir.TyF64, Mutable: true},
			{ID: 6, Name: "neg", RawName: "neg", Type: ir.TyBool, Mutable: true},
		},
		Ret: ir.TyF64,
	}
	k, r, p, pow2, base, neg := localGet(1, ir.TyI64), localGet(2, ir.TyF64), localGet(3, ir.TyF64), localGet(4, ir.TyF64), localGet(5, ir.TyF64), localGet(6, ir.TyBool)

	// Horner polynomial for exp(r) on |r| <= ln(2)/2 (degree 11 -> < 1e-15).
	coeffs := []float64{
		2.50521083854417202e-8,
		2.75573192239858925e-7,
		2.75573192239858925e-6,
		2.48015873015873016e-5,
		1.98412698412698413e-4,
		1.38888888888888894e-3,
		8.33333333333333322e-3,
		4.16666666666666644e-2,
		1.66666666666666657e-1,
		0.5,
		1.0,
		1.0,
	}
	var poly ir.Expr = f64Const(coeffs[0])
	for _, c := range coeffs[1:] {
		poly = binAdd(ir.TyF64, binMul(ir.TyF64, poly, r), f64Const(c))
	}

	fn.Body = []ir.Stmt{
		&ir.If{
			Cond: &ir.Binary{Op: ">", Left: x, Right: f64Const(709.0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: f64Const(math.MaxFloat64)}},
		},
		&ir.If{
			Cond: &ir.Binary{Op: "<", Left: x, Right: f64Const(-708.0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: f64Const(0.0)}},
		},
		&ir.If{
			Cond: &ir.Binary{Op: ">=", Left: x, Right: f64Const(0.0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.LocalSet{LocalID: 1, Val: &ir.Cast{Src: binAdd(ir.TyF64, binMul(ir.TyF64, x, f64Const(invLn2)), f64Const(0.5)), DstTy: ir.TyI64}}},
			Else: []ir.Stmt{&ir.LocalSet{LocalID: 1, Val: &ir.Cast{Src: binSub(ir.TyF64, binMul(ir.TyF64, x, f64Const(invLn2)), f64Const(0.5)), DstTy: ir.TyI64}}},
		},
		&ir.LocalSet{LocalID: 2, Val: binSub(ir.TyF64, binSub(ir.TyF64, x, binMul(ir.TyF64, &ir.Cast{Src: k, DstTy: ir.TyF64}, f64Const(ln2Hi))), binMul(ir.TyF64, &ir.Cast{Src: k, DstTy: ir.TyF64}, f64Const(ln2Lo)))},
		&ir.LocalSet{LocalID: 3, Val: poly},
		&ir.LocalSet{LocalID: 6, Val: &ir.Binary{Op: "<", Left: k, Right: intConstI64(0), Ty: ir.TyBool}},
		&ir.If{
			Cond: neg,
			Then: []ir.Stmt{
				&ir.LocalSet{LocalID: 1, Val: &ir.Unary{Op: "-", Operand: k, Ty: ir.TyI64}},
				&ir.LocalSet{LocalID: 5, Val: f64Const(0.5)},
			},
			Else: []ir.Stmt{
				&ir.LocalSet{LocalID: 5, Val: f64Const(2.0)},
			},
		},
		&ir.LocalSet{LocalID: 4, Val: f64Const(1.0)},
		&ir.While{
			Cond: &ir.Binary{Op: ">", Left: k, Right: intConstI64(0), Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.If{
					Cond: &ir.Binary{Op: "!=", Left: &ir.Binary{Op: "&", Left: k, Right: intConstI64(1), Ty: ir.TyI64}, Right: intConstI64(0), Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.LocalSet{LocalID: 4, Val: binMul(ir.TyF64, pow2, base)}},
				},
				&ir.LocalSet{LocalID: 5, Val: binMul(ir.TyF64, base, base)},
				&ir.LocalSet{LocalID: 1, Val: &ir.Binary{Op: ">>", Left: k, Right: intConstI64(1), Ty: ir.TyI64}},
			},
		},
		&ir.Return{Val: binMul(ir.TyF64, p, pow2)},
	}
	return fn
}

// buildLogF64Helper synthesizes pure-f64 log(x) via exact power-of-two scaling
// into [1/sqrt(2), sqrt(2)] + odd-degree atanh series (zero libm, zero bitcast).
func buildLogF64Helper(targets ir.Target) *ir.Func {
	x := localGet(0, ir.TyF64)
	fn := &ir.Func{
		Name:    "__kuda_ad_log_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "m", RawName: "m", Type: ir.TyF64, Mutable: true},
			{ID: 2, Name: "e", RawName: "e", Type: ir.TyI64, Mutable: true},
			{ID: 3, Name: "t", RawName: "t", Type: ir.TyF64, Mutable: true},
			{ID: 4, Name: "t2", RawName: "t2", Type: ir.TyF64, Mutable: true},
		},
		Ret: ir.TyF64,
	}
	m, e, t, t2 := localGet(1, ir.TyF64), localGet(2, ir.TyI64), localGet(3, ir.TyF64), localGet(4, ir.TyF64)
	var poly ir.Expr = f64Const(1.0 / 19.0)
	for _, d := range []float64{17, 15, 13, 11, 9, 7, 5, 3, 1} {
		poly = binAdd(ir.TyF64, binMul(ir.TyF64, poly, t2), f64Const(1.0/d))
	}
	fn.Body = []ir.Stmt{
		&ir.If{
			Cond: &ir.Binary{Op: "<=", Left: x, Right: f64Const(0.0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: f64Const(-1e300)}},
		},
		&ir.LocalSet{LocalID: 1, Val: x},
		&ir.LocalSet{LocalID: 2, Val: intConstI64(0)},
		&ir.While{
			Cond: &ir.Binary{Op: ">=", Left: m, Right: f64Const(16.0), Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 1, Val: binMul(ir.TyF64, m, f64Const(0.0625))},
				&ir.LocalSet{LocalID: 2, Val: &ir.Binary{Op: "+", Left: e, Right: intConstI64(4), Ty: ir.TyI64}},
			},
		},
		&ir.While{
			Cond: &ir.Binary{Op: ">", Left: m, Right: f64Const(1.4142135623730950488), Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 1, Val: binMul(ir.TyF64, m, f64Const(0.5))},
				&ir.LocalSet{LocalID: 2, Val: &ir.Binary{Op: "+", Left: e, Right: intConstI64(1), Ty: ir.TyI64}},
			},
		},
		&ir.While{
			Cond: &ir.Binary{Op: "<=", Left: m, Right: f64Const(0.0625), Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 1, Val: binMul(ir.TyF64, m, f64Const(16.0))},
				&ir.LocalSet{LocalID: 2, Val: &ir.Binary{Op: "-", Left: e, Right: intConstI64(4), Ty: ir.TyI64}},
			},
		},
		&ir.While{
			Cond: &ir.Binary{Op: "<", Left: m, Right: f64Const(0.7071067811865475244), Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 1, Val: binMul(ir.TyF64, m, f64Const(2.0))},
				&ir.LocalSet{LocalID: 2, Val: &ir.Binary{Op: "-", Left: e, Right: intConstI64(1), Ty: ir.TyI64}},
			},
		},
		&ir.LocalSet{LocalID: 3, Val: binDiv(ir.TyF64, binSub(ir.TyF64, m, f64Const(1.0)), binAdd(ir.TyF64, m, f64Const(1.0)))},
		&ir.LocalSet{LocalID: 4, Val: binMul(ir.TyF64, t, t)},
		&ir.Return{Val: binAdd(ir.TyF64,
			binMul(ir.TyF64, binMul(ir.TyF64, f64Const(2.0), t), poly),
			binMul(ir.TyF64, &ir.Cast{Src: e, DstTy: ir.TyF64}, f64Const(0.69314718055994530942)),
		)},
	}
	return fn
}

// buildSinCosF64Helper synthesizes Cody-Waite reduced sin/cos on [-pi/4, pi/4] (< 2e-16 err).
func buildSinCosF64Helper(name string, isCos bool, targets ir.Target) *ir.Func {
	const (
		invHalfPi = 0.63661977236758134308
		halfPiHi  = 1.57079632673412561417
		halfPiLo  = 6.07710050650619224932e-11
	)
	x := localGet(0, ir.TyF64)
	fn := &ir.Func{
		Name:    name,
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "q", RawName: "q", Type: ir.TyI64, Mutable: true},
			{ID: 2, Name: "r", RawName: "r", Type: ir.TyF64, Mutable: true},
			{ID: 3, Name: "r2", RawName: "r2", Type: ir.TyF64, Mutable: true},
			{ID: 4, Name: "s", RawName: "s", Type: ir.TyF64, Mutable: true},
			{ID: 5, Name: "c", RawName: "c", Type: ir.TyF64, Mutable: true},
			{ID: 6, Name: "quad", RawName: "quad", Type: ir.TyI64, Mutable: true},
		},
		Ret: ir.TyF64,
	}
	q, r, r2, s, c, quad := localGet(1, ir.TyI64), localGet(2, ir.TyF64), localGet(3, ir.TyF64), localGet(4, ir.TyF64), localGet(5, ir.TyF64), localGet(6, ir.TyI64)

	var sPoly ir.Expr = f64Const(-7.64716373181981641e-13)
	for _, k := range []float64{1.60590438368216133e-10, -2.50521083854417202e-8, 2.75573192239858925e-6, -1.98412698412698413e-4, 8.33333333333333322e-3, -1.66666666666666657e-1, 1.0} {
		sPoly = binAdd(ir.TyF64, binMul(ir.TyF64, sPoly, r2), f64Const(k))
	}
	var cPoly ir.Expr = f64Const(4.77947733238738525e-14)
	for _, k := range []float64{-1.14707455977297245e-11, 2.08767569878681002e-9, -2.75573192239858925e-7, 2.48015873015873016e-5, -1.38888888888888894e-3, 4.16666666666666644e-2, -0.5, 1.0} {
		cPoly = binAdd(ir.TyF64, binMul(ir.TyF64, cPoly, r2), f64Const(k))
	}
	qOffset := intConstI64(0)
	if isCos {
		qOffset = intConstI64(1)
	}
	fn.Body = []ir.Stmt{
		&ir.If{
			Cond: &ir.Binary{Op: ">=", Left: x, Right: f64Const(0.0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.LocalSet{LocalID: 1, Val: &ir.Cast{Src: binAdd(ir.TyF64, binMul(ir.TyF64, x, f64Const(invHalfPi)), f64Const(0.5)), DstTy: ir.TyI64}}},
			Else: []ir.Stmt{&ir.LocalSet{LocalID: 1, Val: &ir.Cast{Src: binSub(ir.TyF64, binMul(ir.TyF64, x, f64Const(invHalfPi)), f64Const(0.5)), DstTy: ir.TyI64}}},
		},
		&ir.LocalSet{LocalID: 2, Val: binSub(ir.TyF64, binSub(ir.TyF64, x, binMul(ir.TyF64, &ir.Cast{Src: q, DstTy: ir.TyF64}, f64Const(halfPiHi))), binMul(ir.TyF64, &ir.Cast{Src: q, DstTy: ir.TyF64}, f64Const(halfPiLo)))},
		&ir.LocalSet{LocalID: 3, Val: binMul(ir.TyF64, r, r)},
		&ir.LocalSet{LocalID: 4, Val: binMul(ir.TyF64, r, sPoly)},
		&ir.LocalSet{LocalID: 5, Val: cPoly},
		&ir.LocalSet{LocalID: 6, Val: &ir.Binary{Op: "&", Left: &ir.Binary{Op: "+", Left: q, Right: qOffset, Ty: ir.TyI64}, Right: intConstI64(3), Ty: ir.TyI64}},
		&ir.If{
			Cond: &ir.Binary{Op: "==", Left: quad, Right: intConstI64(0), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: s}},
		},
		&ir.If{
			Cond: &ir.Binary{Op: "==", Left: quad, Right: intConstI64(1), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: c}},
		},
		&ir.If{
			Cond: &ir.Binary{Op: "==", Left: quad, Right: intConstI64(2), Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: &ir.Unary{Op: "-", Operand: s, Ty: ir.TyF64}}},
		},
		&ir.Return{Val: &ir.Unary{Op: "-", Operand: c, Ty: ir.TyF64}},
	}
	return fn
}

func buildTanhF64Helper(targets ir.Target) *ir.Func {
	x := localGet(0, ir.TyF64)
	e := localGet(1, ir.TyF64)
	return &ir.Func{
		Name:    "__kuda_ad_tanh_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Locals:  []ir.Local{{ID: 1, Name: "e", RawName: "e", Type: ir.TyF64, Mutable: true}},
		Ret:     ir.TyF64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: x, Right: f64Const(20.0), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: f64Const(1.0)}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: x, Right: f64Const(-20.0), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: f64Const(-1.0)}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: ">=", Left: x, Right: f64Const(0.0), Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{binMul(ir.TyF64, f64Const(-2.0), x)}, Ty: ir.TyF64}},
					&ir.Return{Val: binDiv(ir.TyF64, binSub(ir.TyF64, f64Const(1.0), e), binAdd(ir.TyF64, f64Const(1.0), e))},
				},
				Else: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{binMul(ir.TyF64, f64Const(2.0), x)}, Ty: ir.TyF64}},
					&ir.Return{Val: binDiv(ir.TyF64, binSub(ir.TyF64, e, f64Const(1.0)), binAdd(ir.TyF64, e, f64Const(1.0)))},
				},
			},
		},
	}
}

func buildSigmoidF64Helper(targets ir.Target) *ir.Func {
	x := localGet(0, ir.TyF64)
	e := localGet(1, ir.TyF64)
	return &ir.Func{
		Name:    "__kuda_ad_sigmoid_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Locals:  []ir.Local{{ID: 1, Name: "e", RawName: "e", Type: ir.TyF64, Mutable: true}},
		Ret:     ir.TyF64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">=", Left: x, Right: f64Const(0.0), Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{&ir.Unary{Op: "-", Operand: x, Ty: ir.TyF64}}, Ty: ir.TyF64}},
					&ir.Return{Val: binDiv(ir.TyF64, f64Const(1.0), binAdd(ir.TyF64, f64Const(1.0), e))},
				},
				Else: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{x}, Ty: ir.TyF64}},
					&ir.Return{Val: binDiv(ir.TyF64, e, binAdd(ir.TyF64, f64Const(1.0), e))},
				},
			},
		},
	}
}

// ── Small MIR Construction Helpers ────────────────────────────────────────────

func isFloatScalar(t ir.Type) bool { return t.Kind == ir.TypeF64 || t.Kind == ir.TypeF32 }
func isFloatSlice(t ir.Type) bool {
	return t.Kind == ir.TypeSlice && t.Elem != nil && isFloatScalar(*t.Elem)
}
func resolveFloatType(a, b ir.Type) ir.Type {
	if isFloatScalar(a) {
		return a
	}
	if isFloatScalar(b) {
		return b
	}
	return ir.TyF64
}
func localGet(id int, ty ir.Type) *ir.LocalGet { return &ir.LocalGet{LocalID: id, Ty: ty} }
func intConstI64(v int64) *ir.ConstInt       { return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(v)} }
func f64Const(v float64) *ir.ConstFloat      { return &ir.ConstFloat{Ty: ir.TyF64, Val: v} }
func floatConst(ty ir.Type, v float64) *ir.ConstFloat {
	if ty.Kind == ir.TypeF32 {
		return &ir.ConstFloat{Ty: ir.TyF32, Val: float64(float32(v))}
	}
	return &ir.ConstFloat{Ty: ir.TyF64, Val: v}
}
func binAdd(ty ir.Type, l, r ir.Expr) *ir.Binary { return &ir.Binary{Op: "+", Left: l, Right: r, Ty: ty} }
func binSub(ty ir.Type, l, r ir.Expr) *ir.Binary { return &ir.Binary{Op: "-", Left: l, Right: r, Ty: ty} }
func binMul(ty ir.Type, l, r ir.Expr) *ir.Binary { return &ir.Binary{Op: "*", Left: l, Right: r, Ty: ty} }
func binDiv(ty ir.Type, l, r ir.Expr) *ir.Binary { return &ir.Binary{Op: "/", Left: l, Right: r, Ty: ty} }
func castToI64(e ir.Expr) ir.Expr {
	if e.Type().Kind == ir.TypeI64 {
		return e
	}
	return &ir.Cast{Src: e, DstTy: ir.TyI64}
}
func copyIntMap(m map[int]int) map[int]int {
	out := make(map[int]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
func evalConstInt(e ir.Expr) (int64, bool) {
	switch x := e.(type) {
	case *ir.ConstInt:
		return int64(x.Val), true
	case *ir.Unary:
		if x.Op == "-" {
			if v, ok := evalConstInt(x.Operand); ok {
				return -v, true
			}
		}
	case *ir.Cast:
		return evalConstInt(x.Src)
	}
	return 0, false
}
func exprUsesLocal(e ir.Expr, id int) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *ir.LocalGet:
		return x.LocalID == id
	case *ir.Unary:
		return exprUsesLocal(x.Operand, id)
	case *ir.Binary:
		return exprUsesLocal(x.Left, id) || exprUsesLocal(x.Right, id)
	case *ir.Cast:
		return exprUsesLocal(x.Src, id)
	case *ir.IndexGet:
		return exprUsesLocal(x.Base, id) || exprUsesLocal(x.Index, id)
	case *ir.MathUnary:
		return exprUsesLocal(x.Arg, id)
	case *ir.MathBinary:
		return exprUsesLocal(x.A, id) || exprUsesLocal(x.B, id)
	case *ir.Call:
		for _, a := range x.Args {
			if exprUsesLocal(a, id) {
				return true
			}
		}
	}
	return false
}
