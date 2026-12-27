package frontend

import (
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

const frontendGradMaxUnroll = 256

func hasGradAttr(attrs []Attr) bool {
	for _, a := range attrs {
		if a.Name == "grad" {
			return true
		}
	}
	return false
}

func sigHasGradAttr(attrs []string) bool {
	for _, a := range attrs {
		if a == "grad" || strings.HasPrefix(a, "grad(") {
			return true
		}
	}
	return false
}

// registerGradSigs validates `@grad` functions and registers their synthesized
// `<fn>_grad` signatures so normal `.kd` files can call `<fn>_grad(...)` directly
// with full static type checking.
func (c *checker) registerGradSigs() {
	for _, fn := range c.cf.File.Funcs {
		if len(fn.TypeParams) > 0 || !hasGradAttr(fn.Attrs) {
			continue
		}
		sig := c.cf.FnSigs[fn.Name]
		if sig == nil {
			continue
		}
		if len(sig.Uses) > 0 {
			c.errf(fn.Pos, "KD2602", "remove `uses` capability rows or move side effects out of the @grad function",
				"@grad function %s must be pure (found uses %v)", fn.Name, sig.Uses)
			continue
		}
		if sig.Ret.Kind != ir.TypeF64 && sig.Ret.Kind != ir.TypeF32 {
			c.errf(fn.Pos, "KD2602", "return scalar f64 or f32 loss from @grad functions",
				"@grad function %s returns %s; expected f64 or f32", fn.Name, sig.Ret)
			continue
		}
		gradName := fn.Name + "_grad"
		if _, exists := c.cf.FnSigs[gradName]; exists {
			continue
		}
		params := make([]ir.Local, 0, len(sig.Params)*2)
		for i, p := range sig.Params {
			cp := p
			cp.ID = i
			cp.IsParam = true
			params = append(params, cp)
		}
		for _, p := range sig.Params {
			switch {
			case isGradFloatScalar(p.Type):
				id := len(params)
				params = append(params, ir.Local{
					ID:      id,
					Name:    "d_" + p.Name,
					RawName: "d_" + p.RawName,
					Type:    ir.SliceOf(p.Type, true),
					IsParam: true,
				})
			case isGradFloatSlice(p.Type):
				id := len(params)
				params = append(params, ir.Local{
					ID:      id,
					Name:    "d_" + p.Name,
					RawName: "d_" + p.RawName,
					Type:    ir.SliceOf(*p.Type.Elem, true),
					IsParam: true,
				})
			}
		}
		c.cf.FnSigs[gradName] = &FnSig{
			Name:       gradName,
			ExportName: gradName,
			Pub:        sig.Pub,
			Targets:    sig.Targets,
			Params:     params,
			Ret:        sig.Ret,
			AssertFacts: []ir.AssertFact{
				{Field: "allocates", Op: "==", Value: "none"},
			},
			Attrs:  []string{"grad_of:" + fn.Name},
			Pos:    fn.Pos,
			EndPos: fn.EndPos,
		}
	}
}

// synthesizeGradFuncs synthesizes pure, zero-alloc reverse-mode gradient
// companion functions (`<fn>_grad`) right inside frontend.Lower for every
// `@grad`-annotated function in l.mod.
func (l *lowerer) synthesizeGradFuncs() error {
	orig := append([]*ir.Func(nil), l.mod.Funcs...)
	for _, primal := range orig {
		if !sigHasGradAttr(primal.Attrs) {
			continue
		}
		targetName := primal.Name + "_grad"
		if l.mod.FuncByName(targetName) != nil {
			continue
		}
		gfn, err := buildGradFunc(l.mod, primal, targetName)
		if err != nil {
			return err
		}
		gfn.SigDigest = computeFuncSigDigest(gfn)
		gfn.BodyDigest = computeFuncBodyDigest(gfn)
		l.mod.Funcs = append(l.mod.Funcs, gfn)
	}
	return nil
}

type gradNode struct {
	id        int
	ty        ir.Type
	valID     int
	adjID     int
	constVal  ir.Expr
	isParam   bool
	paramID   int
	loopAdjID int
}

type gradFrame struct {
	fwd []ir.Stmt
	rev [][]ir.Stmt
}

func (f *gradFrame) pushRev(stmts ...ir.Stmt) {
	if len(stmts) > 0 {
		f.rev = append(f.rev, stmts)
	}
}

func (f *gradFrame) emitReverse() []ir.Stmt {
	var out []ir.Stmt
	for i := len(f.rev) - 1; i >= 0; i-- {
		out = append(out, f.rev[i]...)
	}
	return out
}

type gradSynth struct {
	mod            *ir.Module
	primal         *ir.Func
	fn             *ir.Func
	retTy          ir.Type
	nextLocalID    int
	nodes          []gradNode
	varEnv         map[int]int
	nonDiffLocals  map[int]int
	paramNodes     map[int]int
	sliceGradParam map[int]int
	scalarGradOut  map[int]int
	mathHelpers    map[string]bool
	primalTyByID   map[int]ir.Type
	sliceAdjs      []gradSliceAdj
	hasRet         bool
	retValID       int
	retAdjID       int
}

type gradSliceAdj struct {
	paramID int
	idxExpr ir.Expr
	adjID   int
	elemTy  ir.Type
}

func buildGradFunc(mod *ir.Module, primal *ir.Func, gradName string) (*ir.Func, error) {
	if !primal.IsPure() {
		return nil, fmt.Errorf("grad: function %q has Plan 9 capabilities (%v); @grad requires a pure function", primal.Name, primal.Uses)
	}
	if primal.Ret.Kind != ir.TypeF64 && primal.Ret.Kind != ir.TypeF32 {
		return nil, fmt.Errorf("grad: function %q returns %s; @grad requires scalar f64 or f32 loss", primal.Name, primal.Ret)
	}

	g := &gradSynth{
		mod:            mod,
		primal:         primal,
		retTy:          primal.Ret,
		varEnv:         make(map[int]int),
		nonDiffLocals:  make(map[int]int),
		paramNodes:     make(map[int]int),
		sliceGradParam: make(map[int]int),
		scalarGradOut:  make(map[int]int),
		mathHelpers:    make(map[string]bool),
		primalTyByID:   make(map[int]ir.Type),
		retValID:       -1,
		retAdjID:       -1,
	}

	g.fn = &ir.Func{
		Name:       gradName,
		ExportName: gradName,
		Pub:        primal.Pub,
		Targets:    primal.Targets,
		Pos:        primal.Pos,
		EndPos:     primal.EndPos,
		Ret:        primal.Ret,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
		},
		Attrs: []string{"grad_of:" + primal.Name},
	}

	for i, p := range primal.Params {
		cp := p
		cp.ID = i
		cp.IsParam = true
		g.fn.Params = append(g.fn.Params, cp)
		g.primalTyByID[p.ID] = p.Type
	}
	for _, loc := range primal.Locals {
		g.primalTyByID[loc.ID] = loc.Type
	}
	g.nextLocalID = len(g.fn.Params)

	for _, p := range primal.Params {
		switch {
		case isGradFloatScalar(p.Type):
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
		case isGradFloatSlice(p.Type):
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

	var body []ir.Stmt
	for _, p := range primal.Params {
		if outID, ok := g.sliceGradParam[p.ID]; ok {
			elemTy := *p.Type.Elem
			idxID := g.newLocal("zidx", ir.TyI64, true)
			outSl := ir.SliceOf(elemTy, true)
			body = append(body, &ir.ForRange{
				Pos:    primal.Pos,
				ItemID: idxID,
				Start:  gradIntI64(0),
				End:    &ir.Cast{Src: &ir.SliceLen{Slice: gradLocal(outID, outSl)}, DstTy: ir.TyI64},
				Body: []ir.Stmt{
					&ir.IndexSet{
						Pos:   primal.Pos,
						Base:  gradLocal(outID, outSl),
						Index: gradLocal(idxID, ir.TyI64),
						Val:   gradFloat(elemTy, 0),
					},
				},
			})
		}
		if outID, ok := g.scalarGradOut[p.ID]; ok {
			outSl := ir.SliceOf(p.Type, true)
			body = append(body, &ir.If{
				Pos: primal.Pos,
				Cond: &ir.Binary{
					Op:    ">",
					Left:  &ir.Cast{Src: &ir.SliceLen{Slice: gradLocal(outID, outSl)}, DstTy: ir.TyI64},
					Right: gradIntI64(0),
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.IndexSet{
						Pos:   primal.Pos,
						Base:  gradLocal(outID, outSl),
						Index: gradIntI64(0),
						Val:   gradFloat(p.Type, 0),
					},
				},
			})
		}
	}

	for _, p := range primal.Params {
		if isGradFloatScalar(p.Type) {
			nid := len(g.nodes)
			adjID := g.newLocal("adj_p_"+p.RawName, p.Type, true)
			body = append(body, &ir.LocalSet{Pos: primal.Pos, LocalID: adjID, Val: gradFloat(p.Type, 0)})
			g.nodes = append(g.nodes, gradNode{
				id: nid, ty: p.Type, valID: p.ID, adjID: adjID, isParam: true, paramID: p.ID, loopAdjID: -1,
			})
			g.paramNodes[p.ID] = nid
			g.varEnv[p.ID] = nid
		}
	}

	root := &gradFrame{}
	lossNID, returned, err := g.emitBlock(primal.Body, root)
	if err != nil {
		return nil, err
	}
	if !returned && lossNID < 0 {
		return nil, fmt.Errorf("grad: function %q has no return statement", primal.Name)
	}

	body = append(body, root.fwd...)

	var lossValExpr ir.Expr
	if g.retValID >= 0 {
		lossValExpr = gradLocal(g.retValID, g.retTy)
		if g.retAdjID >= 0 {
			body = append(body, &ir.LocalSet{Pos: primal.Pos, LocalID: g.retAdjID, Val: gradFloat(g.retTy, 1.0)})
		}
	} else {
		ln := g.nodes[lossNID]
		lossValExpr = g.nodeVal(lossNID)
		if ln.adjID >= 0 {
			body = append(body, &ir.LocalSet{Pos: primal.Pos, LocalID: ln.adjID, Val: gradFloat(ln.ty, 1.0)})
		}
	}

	body = append(body, root.emitReverse()...)

	// Flush accumulated slice element adjoints.
	for _, sa := range g.sliceAdjs {
		outID, ok := g.sliceGradParam[sa.paramID]
		if !ok {
			continue
		}
		outSl := ir.SliceOf(sa.elemTy, true)
		body = append(body, &ir.IndexSet{
			Pos:   primal.Pos,
			Base:  gradLocal(outID, outSl),
			Index: sa.idxExpr,
			Val: gradAdd(sa.elemTy,
				&ir.IndexGet{Base: gradLocal(outID, outSl), Index: sa.idxExpr, Ty: sa.elemTy},
				gradLocal(sa.adjID, sa.elemTy),
			),
		})
	}

	// Flush scalar parameter adjoints into d_<param>[0].
	for _, p := range primal.Params {
		outID, ok := g.scalarGradOut[p.ID]
		if !ok {
			continue
		}
		pn := g.nodes[g.paramNodes[p.ID]]
		outSl := ir.SliceOf(p.Type, true)
		body = append(body, &ir.If{
			Pos: primal.Pos,
			Cond: &ir.Binary{
				Op:    ">",
				Left:  &ir.Cast{Src: &ir.SliceLen{Slice: gradLocal(outID, outSl)}, DstTy: ir.TyI64},
				Right: gradIntI64(0),
				Ty:    ir.TyBool,
			},
			Then: []ir.Stmt{
				&ir.IndexSet{
					Pos:   primal.Pos,
					Base:  gradLocal(outID, outSl),
					Index: gradIntI64(0),
					Val:   gradLocal(pn.adjID, p.Type),
				},
			},
		})
	}

	body = append(body, &ir.Return{Pos: primal.Pos, Val: lossValExpr})
	g.fn.Body = body

	g.installMathHelpers()
	g.rewritePrimalMathCalls(primal)
	return g.fn, nil
}

func (g *gradSynth) newLocal(prefix string, ty ir.Type, mut bool) int {
	id := g.nextLocalID
	g.nextLocalID++
	name := fmt.Sprintf("__%s_%d", sanitizeIdent(prefix), id)
	g.fn.Locals = append(g.fn.Locals, ir.Local{
		ID:      id,
		Name:    name,
		RawName: name,
		Type:    ty,
		Mutable: mut,
	})
	return id
}

func (g *gradSynth) newConstNode(val ir.Expr) int {
	nid := len(g.nodes)
	g.nodes = append(g.nodes, gradNode{
		id: nid, ty: val.Type(), valID: -1, adjID: -1, constVal: val, loopAdjID: -1,
	})
	return nid
}

func (g *gradSynth) newValueNode(frame *gradFrame, ty ir.Type, expr ir.Expr) int {
	nid := len(g.nodes)
	valID := g.newLocal("v", ty, false)
	adjID := g.newLocal("dv", ty, true)
	frame.fwd = append(frame.fwd,
		&ir.LocalSet{Pos: g.primal.Pos, LocalID: valID, Val: expr},
		&ir.LocalSet{Pos: g.primal.Pos, LocalID: adjID, Val: gradFloat(ty, 0)},
	)
	g.nodes = append(g.nodes, gradNode{
		id: nid, ty: ty, valID: valID, adjID: adjID, loopAdjID: -1,
	})
	return nid
}

func (g *gradSynth) nodeVal(nid int) ir.Expr {
	n := g.nodes[nid]
	if n.constVal != nil {
		return n.constVal
	}
	return gradLocal(n.valID, n.ty)
}

func (g *gradSynth) addGrad(dstNID int, delta ir.Expr) []ir.Stmt {
	dn := g.nodes[dstNID]
	if dn.adjID < 0 {
		return nil
	}
	return []ir.Stmt{
		&ir.LocalSet{
			Pos:     g.primal.Pos,
			LocalID: dn.adjID,
			Val:     gradAdd(dn.ty, gradLocal(dn.adjID, dn.ty), delta),
		},
	}
}

func (g *gradSynth) subGrad(dstNID int, delta ir.Expr) []ir.Stmt {
	dn := g.nodes[dstNID]
	if dn.adjID < 0 {
		return nil
	}
	return []ir.Stmt{
		&ir.LocalSet{
			Pos:     g.primal.Pos,
			LocalID: dn.adjID,
			Val:     gradSub(dn.ty, gradLocal(dn.adjID, dn.ty), delta),
		},
	}
}

func (g *gradSynth) emitBlock(stmts []ir.Stmt, frame *gradFrame) (int, bool, error) {
	lastNID := -1
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			locTy := g.primalTyByID[s.LocalID]
			if !isGradFloatScalar(locTy) && s.Val != nil && !isGradFloatScalar(g.inferType(s.Val)) {
				nd, err := g.emitNonDiff(s.Val)
				if err != nil {
					return -1, false, err
				}
				nid, exists := g.nonDiffLocals[s.LocalID]
				if !exists {
					if locTy.Kind == ir.TypeInvalid {
						locTy = nd.Type()
					}
					nid = g.newLocal("nd", locTy, true)
					g.nonDiffLocals[s.LocalID] = nid
				}
				frame.fwd = append(frame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: nid, Val: nd})
				continue
			}
			expTy := locTy
			if !isGradFloatScalar(expTy) {
				expTy = g.retTy
			}
			nid, err := g.emitDiffExpr(s.Val, frame, expTy)
			if err != nil {
				return -1, false, err
			}
			if g.nodes[nid].ty.Kind != expTy.Kind {
				nid = g.emitCast(nid, expTy, frame)
			}
			// Fresh adjoint slot on reassignment preserves SSA-like reverse accumulation!
			if prev, exists := g.varEnv[s.LocalID]; exists && prev != nid && g.nodes[nid].constVal != nil {
				nid = g.newValueNode(frame, expTy, g.nodeVal(nid))
			}
			g.varEnv[s.LocalID] = nid
			lastNID = nid

		case *ir.Return:
			nid, err := g.emitDiffExpr(s.Val, frame, g.retTy)
			if err != nil {
				return -1, false, err
			}
			if g.nodes[nid].ty.Kind != g.retTy.Kind {
				nid = g.emitCast(nid, g.retTy, frame)
			}
			return nid, true, nil

		case *ir.If:
			retNID, hasRet, err := g.emitIf(s, frame)
			if err != nil {
				return -1, false, err
			}
			if hasRet {
				return retNID, true, nil
			}

		case *ir.ForRange:
			if err := g.emitForRange(s, frame); err != nil {
				return -1, false, err
			}

		case *ir.Eval:
			// Pure no-op statements (e.g., `let _ = ...;`) are ignored in AD.
			continue

		default:
			return -1, false, fmt.Errorf("grad: unsupported statement %T in @grad function %q", st, g.primal.Name)
		}
	}
	return lastNID, false, nil
}

func (g *gradSynth) emitIf(s *ir.If, frame *gradFrame) (int, bool, error) {
	condExpr, err := g.emitNonDiff(s.Cond)
	if err != nil {
		return -1, false, err
	}
	condID := g.newLocal("cond", ir.TyBool, false)
	frame.fwd = append(frame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: condID, Val: condExpr})

	baseEnv := copyIntMap(g.varEnv)
	thenFrame := &gradFrame{}
	thenRet, thenHasRet, err := g.emitBlock(s.Then, thenFrame)
	if err != nil {
		return -1, false, err
	}
	thenEnv := copyIntMap(g.varEnv)

	g.varEnv = copyIntMap(baseEnv)
	elseFrame := &gradFrame{}
	elseRet, elseHasRet, err := g.emitBlock(s.Else, elseFrame)
	if err != nil {
		return -1, false, err
	}
	elseEnv := copyIntMap(g.varEnv)

	if thenHasRet != elseHasRet {
		return -1, false, fmt.Errorf("grad: asymmetric return in if/else branch in @grad function %q", g.primal.Name)
	}

	if thenHasRet && elseHasRet {
		outValID := g.newLocal("if_ret", g.retTy, true)
		outAdjID := g.newLocal("if_dret", g.retTy, true)
		frame.fwd = append(frame.fwd,
			&ir.LocalSet{Pos: s.Pos, LocalID: outAdjID, Val: gradFloat(g.retTy, 0)},
			&ir.If{
				Pos:  s.Pos,
				Cond: gradLocal(condID, ir.TyBool),
				Then: append(thenFrame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: outValID, Val: g.nodeVal(thenRet)}),
				Else: append(elseFrame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: outValID, Val: g.nodeVal(elseRet)}),
			},
		)
		var revThen, revElse []ir.Stmt
		revThen = append(revThen, g.addGrad(thenRet, gradLocal(outAdjID, g.retTy))...)
		revThen = append(revThen, thenFrame.emitReverse()...)
		revElse = append(revElse, g.addGrad(elseRet, gradLocal(outAdjID, g.retTy))...)
		revElse = append(revElse, elseFrame.emitReverse()...)
		frame.pushRev(&ir.If{
			Pos:  s.Pos,
			Cond: gradLocal(condID, ir.TyBool),
			Then: revThen,
			Else: revElse,
		})
		g.retValID = outValID
		g.retAdjID = outAdjID
		outNID := len(g.nodes)
		g.nodes = append(g.nodes, gradNode{
			id: outNID, ty: g.retTy, valID: outValID, adjID: outAdjID, loopAdjID: -1,
		})
		g.varEnv = baseEnv
		return outNID, true, nil
	}

	fwdIf := &ir.If{
		Pos:  s.Pos,
		Cond: gradLocal(condID, ir.TyBool),
		Then: thenFrame.fwd,
		Else: elseFrame.fwd,
	}
	frame.fwd = append(frame.fwd, fwdIf)

	// Merge locals mutated in either branch via phi-like locals.
	merged := copyIntMap(baseEnv)
	var revThen, revElse []ir.Stmt
	seen := make(map[int]bool)
	for k := range thenEnv {
		seen[k] = true
	}
	for k := range elseEnv {
		seen[k] = true
	}
	for locID := range seen {
		tn, inT := thenEnv[locID]
		en, inE := elseEnv[locID]
		bn, inB := baseEnv[locID]
		if (!inT && !inE) || (inT && inE && tn == en) {
			continue
		}
		if !inT {
			tn = bn
		}
		if !inE {
			en = bn
		}
		if !inB && tn != en {
			continue
		}
		ty := g.nodes[tn].ty
		valID := g.newLocal("phi", ty, true)
		adjID := g.newLocal("dphi", ty, true)
		frame.fwd = append(frame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: adjID, Val: gradFloat(ty, 0)})
		fwdIf.Then = append(fwdIf.Then, &ir.LocalSet{Pos: s.Pos, LocalID: valID, Val: g.nodeVal(tn)})
		fwdIf.Else = append(fwdIf.Else, &ir.LocalSet{Pos: s.Pos, LocalID: valID, Val: g.nodeVal(en)})
		revThen = append(revThen, g.addGrad(tn, gradLocal(adjID, ty))...)
		revElse = append(revElse, g.addGrad(en, gradLocal(adjID, ty))...)
		phiNID := len(g.nodes)
		g.nodes = append(g.nodes, gradNode{id: phiNID, ty: ty, valID: valID, adjID: adjID, loopAdjID: -1})
		merged[locID] = phiNID
	}
	revThen = append(revThen, thenFrame.emitReverse()...)
	revElse = append(revElse, elseFrame.emitReverse()...)
	frame.pushRev(&ir.If{
		Pos:  s.Pos,
		Cond: gradLocal(condID, ir.TyBool),
		Then: revThen,
		Else: revElse,
	})
	g.varEnv = merged
	return -1, false, nil
}

func (g *gradSynth) emitForRange(s *ir.ForRange, frame *gradFrame) error {
	start, sOK := evalGradConstInt(s.Start)
	end, eOK := evalGradConstInt(s.End)
	if sOK && eOK {
		limit := end
		if s.Inclusive {
			limit++
		}
		if limit-start > frontendGradMaxUnroll {
			return fmt.Errorf("grad: constant for loop bound %d..%d exceeds max unroll %d", start, limit, frontendGradMaxUnroll)
		}
		for i := start; i < limit; i++ {
			idxID := g.newLocal("unroll_i", ir.TyI64, false)
			g.nonDiffLocals[s.ItemID] = idxID
			frame.fwd = append(frame.fwd, &ir.LocalSet{Pos: s.Pos, LocalID: idxID, Val: gradIntI64(i)})
			_, hasRet, err := g.emitBlock(s.Body, frame)
			if err != nil {
				return err
			}
			if hasRet {
				return fmt.Errorf("grad: return inside unrolled for loop is not supported in @grad function %q", g.primal.Name)
			}
		}
		delete(g.nonDiffLocals, s.ItemID)
		return nil
	}

	// Dynamic additive reduction loop: e.g. `for i in 0..w.len { z = z + w[i] * x[i]; }`
	if len(s.Body) == 0 {
		return nil
	}
	startExpr, err := g.emitNonDiff(s.Start)
	if err != nil {
		return err
	}
	endExpr, err := g.emitNonDiff(s.End)
	if err != nil {
		return err
	}
	idxID := g.newLocal("loop_i", ir.TyI64, true)
	prevNonDiff, hadPrev := g.nonDiffLocals[s.ItemID]
	g.nonDiffLocals[s.ItemID] = idxID
	defer func() {
		if hadPrev {
			g.nonDiffLocals[s.ItemID] = prevNonDiff
		} else {
			delete(g.nonDiffLocals, s.ItemID)
		}
	}()

	type redTerm struct {
		accLocID int
		accNID   int
		delta    ir.Expr
		ty       ir.Type
	}
	var terms []redTerm
	for _, st := range s.Body {
		ls, ok := st.(*ir.LocalSet)
		if !ok {
			return fmt.Errorf("grad: dynamic loop in @grad supports scalar additive updates (got %T)", st)
		}
		bin, ok := ls.Val.(*ir.Binary)
		if !ok || (bin.Op != "+" && bin.Op != "-") {
			return fmt.Errorf("grad: dynamic loop in @grad requires additive update (+ or -)")
		}
		var delta ir.Expr
		if lg, ok := bin.Left.(*ir.LocalGet); ok && lg.LocalID == ls.LocalID {
			delta = bin.Right
		} else if bin.Op == "+" {
			if lg, ok := bin.Right.(*ir.LocalGet); ok && lg.LocalID == ls.LocalID {
				delta = bin.Left
			}
		}
		if delta == nil {
			return fmt.Errorf("grad: dynamic loop update must accumulate into same local")
		}
		accNID, ok := g.varEnv[ls.LocalID]
		if !ok {
			return fmt.Errorf("grad: dynamic loop accumulator local %d not bound", ls.LocalID)
		}
		ty := g.nodes[accNID].ty
		if bin.Op == "-" {
			delta = &ir.Unary{Op: "-", Operand: delta, Ty: ty}
		}
		terms = append(terms, redTerm{accLocID: ls.LocalID, accNID: accNID, delta: delta, ty: ty})
	}

	// Forward loop accumulates directly into new value locals initialized from entry acc.
	fwdLoopBody := make([]ir.Stmt, 0, len(terms))
	savedSliceAdjs := len(g.sliceAdjs)
	revLoopBody := make([]ir.Stmt, 0)
	for _, t := range terms {
		// Always allocate a fresh accumulator value/adjoint slot so param values
		// (e.g. `let mut z = bias; for i in 0..w.len { z = z + w[i]*x[i]; }`)
		// are never mutated in place and downstream gradients flow back cleanly.
		oldAccNID := t.accNID
		newNID := g.newValueNode(frame, t.ty, g.nodeVal(oldAccNID))
		accValID := g.nodes[newNID].valID
		accAdjID := g.nodes[newNID].adjID
		g.varEnv[t.accLocID] = newNID
		frame.pushRev(g.addGrad(oldAccNID, gradLocal(accAdjID, t.ty))...)

		fwdDelta, err := g.emitNonDiff(t.delta)
		if err != nil {
			return err
		}
		fwdLoopBody = append(fwdLoopBody, &ir.LocalSet{
			Pos:     s.Pos,
			LocalID: accValID,
			Val:     gradAdd(t.ty, gradLocal(accValID, t.ty), fwdDelta),
		})

		// Reverse loop body differentiates delta with respect to loop_i, seeded with accAdjID!
		iterFrame := &gradFrame{}
		dNID, err := g.emitDiffExpr(t.delta, iterFrame, t.ty)
		if err != nil {
			return err
		}
		revLoopBody = append(revLoopBody, iterFrame.fwd...)
		revLoopBody = append(revLoopBody, g.addGrad(dNID, gradLocal(accAdjID, t.ty))...)
		revLoopBody = append(revLoopBody, iterFrame.emitReverse()...)
	}

	// Any slice adjoints created inside the dynamic loop body must flush INSIDE the reverse loop!
	innerSliceAdjs := append([]gradSliceAdj(nil), g.sliceAdjs[savedSliceAdjs:]...)
	g.sliceAdjs = g.sliceAdjs[:savedSliceAdjs]
	for _, sa := range innerSliceAdjs {
		outID, ok := g.sliceGradParam[sa.paramID]
		if !ok {
			continue
		}
		outSl := ir.SliceOf(sa.elemTy, true)
		revLoopBody = append(revLoopBody, &ir.IndexSet{
			Pos:   s.Pos,
			Base:  gradLocal(outID, outSl),
			Index: gradLocal(idxID, ir.TyI64),
			Val: gradAdd(sa.elemTy,
				&ir.IndexGet{Base: gradLocal(outID, outSl), Index: gradLocal(idxID, ir.TyI64), Ty: sa.elemTy},
				gradLocal(sa.adjID, sa.elemTy),
			),
		})
	}

	frame.fwd = append(frame.fwd, &ir.ForRange{
		Pos:       s.Pos,
		ItemID:    idxID,
		Start:     startExpr,
		End:       endExpr,
		Inclusive: s.Inclusive,
		Body:      fwdLoopBody,
	})
	frame.pushRev(&ir.ForRange{
		Pos:       s.Pos,
		ItemID:    idxID,
		Start:     startExpr,
		End:       endExpr,
		Inclusive: s.Inclusive,
		Body:      revLoopBody,
	})
	return nil
}

func (g *gradSynth) emitDiffExpr(e ir.Expr, frame *gradFrame, expected ir.Type) (int, error) {
	if e == nil {
		return g.newConstNode(gradFloat(expected, 0)), nil
	}
	switch x := e.(type) {
	case *ir.ConstFloat:
		ty := x.Ty
		if !isGradFloatScalar(ty) {
			ty = expected
		}
		return g.newConstNode(gradFloat(ty, x.Val)), nil
	case *ir.ConstInt:
		if x.Ty.IsFloat() {
			expected = x.Ty
		}
		return g.newConstNode(gradFloat(expected, float64(x.Val))), nil
	case *ir.LocalGet:
		if nid, ok := g.varEnv[x.LocalID]; ok {
			return nid, nil
		}
		if nid, ok := g.nonDiffLocals[x.LocalID]; ok {
			return -1, g.nonDiffErr(nid)
		}
		return -1, fmt.Errorf("grad: unbound local %d in @grad function %q", x.LocalID, g.primal.Name)
	case *ir.IndexGet:
		baseLG, ok := x.Base.(*ir.LocalGet)
		if !ok {
			return -1, fmt.Errorf("grad: slice IndexGet base must be a parameter local in @grad")
		}
		idxExpr, err := g.emitNonDiff(x.Index)
		if err != nil {
			return -1, err
		}
		elemTy := x.Ty
		if !isGradFloatScalar(elemTy) {
			if pty, ok := g.primalTyByID[baseLG.LocalID]; ok && isGradFloatSlice(pty) {
				elemTy = *pty.Elem
			} else {
				elemTy = expected
			}
		}
		valExpr := &ir.IndexGet{Base: gradLocal(baseLG.LocalID, g.primalTyByID[baseLG.LocalID]), Index: idxExpr, Ty: elemTy}
		nid := g.newValueNode(frame, elemTy, valExpr)
		if _, diffSlice := g.sliceGradParam[baseLG.LocalID]; diffSlice {
			g.sliceAdjs = append(g.sliceAdjs, gradSliceAdj{
				paramID: baseLG.LocalID,
				idxExpr: idxExpr,
				adjID:   g.nodes[nid].adjID,
				elemTy:  elemTy,
			})
		}
		return nid, nil
	case *ir.Cast:
		sn, err := g.emitDiffExpr(x.Src, frame, expected)
		if err != nil {
			return -1, err
		}
		if !isGradFloatScalar(x.DstTy) {
			return -1, fmt.Errorf("grad: unsupported non-float cast to %s", x.DstTy)
		}
		return g.emitCast(sn, x.DstTy, frame), nil
	case *ir.Unary:
		an, err := g.emitDiffExpr(x.Operand, frame, expected)
		if err != nil {
			return -1, err
		}
		if x.Op == "-" {
			ty := g.nodes[an].ty
			out := g.newValueNode(frame, ty, &ir.Unary{Op: "-", Operand: g.nodeVal(an), Ty: ty})
			frame.pushRev(g.subGrad(an, gradLocal(g.nodes[out].adjID, ty))...)
			return out, nil
		}
		return -1, fmt.Errorf("grad: unsupported unary op %q in @grad", x.Op)
	case *ir.Binary:
		ln, err := g.emitDiffExpr(x.Left, frame, expected)
		if err != nil {
			return -1, err
		}
		rn, err := g.emitDiffExpr(x.Right, frame, g.nodes[ln].ty)
		if err != nil {
			return -1, err
		}
		ty := g.nodes[ln].ty
		if g.nodes[rn].ty.Kind == ir.TypeF64 {
			ty = ir.TyF64
		}
		if g.nodes[ln].ty.Kind != ty.Kind {
			ln = g.emitCast(ln, ty, frame)
		}
		if g.nodes[rn].ty.Kind != ty.Kind {
			rn = g.emitCast(rn, ty, frame)
		}
		lv, rv := g.nodeVal(ln), g.nodeVal(rn)
		switch x.Op {
		case "+":
			out := g.newValueNode(frame, ty, gradAdd(ty, lv, rv))
			dout := gradLocal(g.nodes[out].adjID, ty)
			frame.pushRev(append(g.addGrad(ln, dout), g.addGrad(rn, dout)...)...)
			return out, nil
		case "-":
			out := g.newValueNode(frame, ty, gradSub(ty, lv, rv))
			dout := gradLocal(g.nodes[out].adjID, ty)
			frame.pushRev(append(g.addGrad(ln, dout), g.subGrad(rn, dout)...)...)
			return out, nil
		case "*":
			out := g.newValueNode(frame, ty, gradMul(ty, lv, rv))
			dout := gradLocal(g.nodes[out].adjID, ty)
			frame.pushRev(append(
				g.addGrad(ln, gradMul(ty, dout, rv)),
				g.addGrad(rn, gradMul(ty, dout, lv))...,
			)...)
			return out, nil
		case "/":
			out := g.newValueNode(frame, ty, gradDiv(ty, lv, rv))
			dout := gradLocal(g.nodes[out].adjID, ty)
			inv := gradDiv(ty, dout, rv)
			frame.pushRev(append(
				g.addGrad(ln, inv),
				g.subGrad(rn, gradDiv(ty, gradMul(ty, dout, g.nodeVal(out)), rv))...,
			)...)
			return out, nil
		default:
			return -1, fmt.Errorf("grad: unsupported binary op %q in @grad", x.Op)
		}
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
		return g.emitMathUnary(op, an, frame)
	case *ir.Call:
		op := normalizeGradMathName(x.FuncName)
		helper := ""
		if bound := mathcall.GradBound(x); bound != "" {
			op, helper = bound, x.FuncName
		}
		if op == "" {
			return -1, fmt.Errorf("grad: unsupported call %q in @grad", x.FuncName)
		}
		if len(x.Args) == 1 {
			an, err := g.emitDiffExpr(x.Args[0], frame, expected)
			if err != nil {
				return -1, err
			}
			return g.emitMathUnary(op, an, frame)
		}
		if len(x.Args) == 2 && (op == "min" || op == "max") {
			if x.Ty.IsFloat() {
				expected = x.Ty
			}
			ln, err := g.emitDiffExpr(x.Args[0], frame, expected)
			if err != nil {
				return -1, err
			}
			rn, err := g.emitDiffExpr(x.Args[1], frame, g.nodes[ln].ty)
			if err != nil {
				return -1, err
			}
			ln = g.emitCast(ln, expected, frame)
			rn = g.emitCast(rn, expected, frame)
			return g.emitMathBinary(op, helper, ln, rn, frame)
		}
		return -1, fmt.Errorf("grad: invalid arity for math call %q in @grad", x.FuncName)
	default:
		return -1, fmt.Errorf("grad: unsupported expression %T in @grad", e)
	}
}

func (g *gradSynth) nonDiffErr(id int) error {
	return fmt.Errorf("grad: cannot differentiate non-float local %d", id)
}

func (g *gradSynth) emitCast(sn int, dstTy ir.Type, frame *gradFrame) int {
	if g.nodes[sn].ty.Kind == dstTy.Kind {
		return sn
	}
	srcTy := g.nodes[sn].ty
	out := g.newValueNode(frame, dstTy, &ir.Cast{Src: g.nodeVal(sn), DstTy: dstTy})
	frame.pushRev(g.addGrad(sn, &ir.Cast{Src: gradLocal(g.nodes[out].adjID, dstTy), DstTy: srcTy})...)
	return out
}

func (g *gradSynth) emitMathUnary(op string, an int, frame *gradFrame) (int, error) {
	ty := g.nodes[an].ty
	av := g.nodeVal(an)
	one := gradFloat(ty, 1.0)
	zero := gradFloat(ty, 0.0)
	switch op {
	case "exp":
		helper := g.useMathHelper("exp", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		frame.pushRev(g.addGrad(an, gradMul(ty, dout, g.nodeVal(out)))...)
		return out, nil
	case "log":
		helper := g.useMathHelper("log", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		frame.pushRev(g.addGrad(an, gradDiv(ty, dout, av))...)
		return out, nil
	case "sin":
		sinH := g.useMathHelper("sin", ty)
		cosH := g.useMathHelper("cos", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: sinH, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		frame.pushRev(g.addGrad(an, gradMul(ty, dout, &ir.Call{FuncName: cosH, Args: []ir.Expr{av}, Ty: ty}))...)
		return out, nil
	case "cos":
		sinH := g.useMathHelper("sin", ty)
		cosH := g.useMathHelper("cos", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: cosH, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		frame.pushRev(g.subGrad(an, gradMul(ty, dout, &ir.Call{FuncName: sinH, Args: []ir.Expr{av}, Ty: ty}))...)
		return out, nil
	case "sqrt":
		mop := "f64_sqrt"
		if ty.Kind == ir.TypeF32 {
			mop = "f32_sqrt"
		}
		out := g.newValueNode(frame, ty, &ir.MathUnary{Op: mop, Arg: av, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		denom := gradMul(ty, gradFloat(ty, 2.0), g.nodeVal(out))
		frame.pushRev(g.addGrad(an, gradDiv(ty, dout, denom))...)
		return out, nil
	case "relu":
		helper := g.useMathHelper("relu", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		frame.pushRev(&ir.If{
			Pos:  g.primal.Pos,
			Cond: &ir.Binary{Op: ">", Left: av, Right: zero, Ty: ir.TyBool},
			Then: g.addGrad(an, dout),
		})
		return out, nil
	case "tanh":
		helper := g.useMathHelper("tanh", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		yv := g.nodeVal(out)
		frame.pushRev(g.addGrad(an, gradMul(ty, dout, gradSub(ty, one, gradMul(ty, yv, yv))))...)
		return out, nil
	case "sigmoid":
		helper := g.useMathHelper("sigmoid", ty)
		out := g.newValueNode(frame, ty, &ir.Call{FuncName: helper, Args: []ir.Expr{av}, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		yv := g.nodeVal(out)
		frame.pushRev(g.addGrad(an, gradMul(ty, dout, gradMul(ty, yv, gradSub(ty, one, yv))))...)
		return out, nil
	case "abs":
		mop := "f64_abs"
		if ty.Kind == ir.TypeF32 {
			mop = "f32_abs"
		}
		out := g.newValueNode(frame, ty, &ir.MathUnary{Op: mop, Arg: av, Ty: ty})
		dout := gradLocal(g.nodes[out].adjID, ty)
		frame.pushRev(&ir.If{
			Pos:  g.primal.Pos,
			Cond: &ir.Binary{Op: ">=", Left: av, Right: zero, Ty: ir.TyBool},
			Then: g.addGrad(an, dout),
			Else: g.subGrad(an, dout),
		})
		return out, nil
	default:
		return -1, fmt.Errorf("grad: unsupported math op %q in @grad", op)
	}
}

func (g *gradSynth) emitMathBinary(op, helper string, ln, rn int, frame *gradFrame) (int, error) {
	ty := g.nodes[ln].ty
	lv, rv := g.nodeVal(ln), g.nodeVal(rn)
	cmpOp := "<="
	if op == "max" {
		cmpOp = ">="
	}
	out := g.newValueNode(frame, ty, mathcall.GradBoundValue(op, helper, lv, rv))
	dout := gradLocal(g.nodes[out].adjID, ty)
	frame.pushRev(&ir.If{
		Pos:  g.primal.Pos,
		Cond: &ir.Binary{Op: cmpOp, Left: lv, Right: rv, Ty: ir.TyBool},
		Then: g.addGrad(ln, dout),
		Else: g.addGrad(rn, dout),
	})
	return out, nil
}

func (g *gradSynth) emitNonDiff(e ir.Expr) (ir.Expr, error) {
	if e == nil {
		return nil, nil
	}
	switch x := e.(type) {
	case *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool, *ir.ConstStr, *ir.ConstBytes, *ir.ConstNull:
		return x, nil
	case *ir.LocalGet:
		if nid, ok := g.nonDiffLocals[x.LocalID]; ok {
			loc := g.fn.LocalByID(nid)
			ty := loc.Type
			if ty.Kind == ir.TypeInvalid {
				ty = x.Ty
			}
			return gradLocal(nid, ty), nil
		}
		if nid, ok := g.varEnv[x.LocalID]; ok {
			return g.nodeVal(nid), nil
		}
		return x, nil
	case *ir.Unary:
		opd, err := g.emitNonDiff(x.Operand)
		if err != nil {
			return nil, err
		}
		return &ir.Unary{Op: x.Op, Operand: opd, Ty: x.Ty}, nil
	case *ir.MathUnary:
		arg, err := g.emitNonDiff(x.Arg)
		if err != nil {
			return nil, err
		}
		return &ir.MathUnary{Op: x.Op, Arg: arg, Ty: x.Ty}, nil
	case *ir.Binary:
		l, err := g.emitNonDiff(x.Left)
		if err != nil {
			return nil, err
		}
		r, err := g.emitNonDiff(x.Right)
		if err != nil {
			return nil, err
		}
		return &ir.Binary{Op: x.Op, Left: l, Right: r, Ty: x.Ty}, nil
	case *ir.Cast:
		src, err := g.emitNonDiff(x.Src)
		if err != nil {
			return nil, err
		}
		return &ir.Cast{Src: src, DstTy: x.DstTy}, nil
	case *ir.IndexGet:
		b, err := g.emitNonDiff(x.Base)
		if err != nil {
			return nil, err
		}
		idx, err := g.emitNonDiff(x.Index)
		if err != nil {
			return nil, err
		}
		return &ir.IndexGet{Base: b, Index: idx, Ty: x.Ty}, nil
	case *ir.SliceLen:
		sl, err := g.emitNonDiff(x.Slice)
		if err != nil {
			return nil, err
		}
		return &ir.SliceLen{Slice: sl}, nil
	case *ir.Call:
		args := make([]ir.Expr, len(x.Args))
		for i, a := range x.Args {
			na, err := g.emitNonDiff(a)
			if err != nil {
				return nil, err
			}
			args[i] = na
		}
		if op := normalizeGradMathName(x.FuncName); op != "" && len(args) == 1 {
			ty := args[0].Type()
			if !isGradFloatScalar(ty) {
				ty = x.Ty
			}
			if op == "sqrt" {
				mop := "f64_sqrt"
				if ty.Kind == ir.TypeF32 {
					mop = "f32_sqrt"
				}
				return &ir.MathUnary{Op: mop, Arg: args[0], Ty: ty}, nil
			}
			if op == "abs" {
				mop := "f64_abs"
				if ty.Kind == ir.TypeF32 {
					mop = "f32_abs"
				}
				return &ir.MathUnary{Op: mop, Arg: args[0], Ty: ty}, nil
			}
			return &ir.Call{FuncName: g.useMathHelper(op, ty), Args: args, Ty: ty}, nil
		}
		call := *x
		call.Args = args
		return &call, nil
	default:
		return e, nil
	}
}

func (g *gradSynth) inferType(e ir.Expr) ir.Type {
	if e == nil {
		return ir.TyInvalid
	}
	return e.Type()
}

func normalizeGradMathName(name string) string {
	switch name {
	case "exp", "math::exp", "sci::exp", "__kuda_ad_exp_f64", "__kuda_ad_exp_f32":
		return "exp"
	case "log", "math::log", "sci::log", "__kuda_ad_log_f64", "__kuda_ad_log_f32":
		return "log"
	case "sin", "math::sin", "sci::sin", "__kuda_ad_sin_f64", "__kuda_ad_sin_f32":
		return "sin"
	case "cos", "math::cos", "sci::cos", "__kuda_ad_cos_f64", "__kuda_ad_cos_f32":
		return "cos"
	case "sqrt", "math::sqrt", "sci::sqrt":
		return "sqrt"
	case "relu", "math::relu", "sci::relu", "__kuda_ad_relu_f64", "__kuda_ad_relu_f32":
		return "relu"
	case "tanh", "math::tanh", "sci::tanh", "__kuda_ad_tanh_f64", "__kuda_ad_tanh_f32":
		return "tanh"
	case "sigmoid", "math::sigmoid", "sci::sigmoid", "__kuda_ad_sigmoid_f64", "__kuda_ad_sigmoid_f32":
		return "sigmoid"
	case "abs", "math::abs", "sci::abs":
		return "abs"
	case "min", "math::min", "sci::min":
		return "min"
	case "max", "math::max", "sci::max":
		return "max"
	default:
		return ""
	}
}

func (g *gradSynth) useMathHelper(op string, ty ir.Type) string {
	sfx := "_f64"
	if ty.Kind == ir.TypeF32 {
		sfx = "_f32"
	}
	name := "__kuda_ad_" + op + sfx
	g.mathHelpers[name] = true
	if ty.Kind == ir.TypeF32 {
		g.mathHelpers["__kuda_ad_"+op+"_f64"] = true
	}
	if op == "tanh" || op == "sigmoid" {
		g.mathHelpers["__kuda_ad_exp_f64"] = true
	}
	return name
}

func (g *gradSynth) installMathHelpers() {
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
			fn = gradBuildExpF64(g.primal.Targets)
		case "__kuda_ad_log_f64":
			fn = gradBuildLogF64(g.primal.Targets)
		case "__kuda_ad_sin_f64":
			fn = gradBuildTrigF64(name, false, g.primal.Targets)
		case "__kuda_ad_cos_f64":
			fn = gradBuildTrigF64(name, true, g.primal.Targets)
		case "__kuda_ad_tanh_f64":
			fn = gradBuildTanhF64(g.primal.Targets)
		case "__kuda_ad_sigmoid_f64":
			fn = gradBuildSigmoidF64(g.primal.Targets)
		case "__kuda_ad_relu_f64":
			fn = gradBuildReluF64(g.primal.Targets)
		default:
			op := strings.TrimSuffix(strings.TrimPrefix(name, "__kuda_ad_"), "_f32")
			fn = gradBuildF32Wrap(name, "__kuda_ad_"+op+"_f64", g.primal.Targets)
		}
		fn.SigDigest = computeFuncSigDigest(fn)
		fn.BodyDigest = computeFuncBodyDigest(fn)
		g.mod.Funcs = append(g.mod.Funcs, fn)
	}
}

func (g *gradSynth) rewritePrimalMathCalls(primal *ir.Func) {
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
		case *ir.Binary:
			x.Left = rwExpr(x.Left)
			x.Right = rwExpr(x.Right)
		case *ir.Cast:
			x.Src = rwExpr(x.Src)
		case *ir.Call:
			for i := range x.Args {
				x.Args[i] = rwExpr(x.Args[i])
			}
			op := normalizeGradMathName(x.FuncName)
			if op != "" && len(x.Args) == 1 {
				ty := x.Ty
				if !isGradFloatScalar(ty) {
					ty = x.Args[0].Type()
				}
				if op == "sqrt" {
					mop := "f64_sqrt"
					if ty.Kind == ir.TypeF32 {
						mop = "f32_sqrt"
					}
					return &ir.MathUnary{Op: mop, Arg: x.Args[0], Ty: ty}
				}
				if op == "abs" {
					mop := "f64_abs"
					if ty.Kind == ir.TypeF32 {
						mop = "f32_abs"
					}
					return &ir.MathUnary{Op: mop, Arg: x.Args[0], Ty: ty}
				}
				x.FuncName = g.useMathHelper(op, ty)
				x.IsExtern = false
				x.Ty = ty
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
	g.installMathHelpers()
}

// ── Zero-libm pure MIR elementary math helpers (full f64 accuracy) ────────────

func gradBuildF32Wrap(name, callee string, targets ir.Target) *ir.Func {
	return &ir.Func{
		Name:    name,
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF32, IsParam: true}},
		Ret:     ir.TyF32,
		Body: []ir.Stmt{
			&ir.Return{Val: &ir.Cast{
				Src:   &ir.Call{FuncName: callee, Args: []ir.Expr{&ir.Cast{Src: gradLocal(0, ir.TyF32), DstTy: ir.TyF64}}, Ty: ir.TyF64},
				DstTy: ir.TyF32,
			}},
		},
	}
}

func gradBuildReluF64(targets ir.Target) *ir.Func {
	x := gradLocal(0, ir.TyF64)
	return &ir.Func{
		Name:    "__kuda_ad_relu_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: ir.TyF64, IsParam: true}},
		Ret:     ir.TyF64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: x, Right: gradF64(0), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: x}},
			},
			&ir.Return{Val: gradF64(0)},
		},
	}
}

// exp(x) via range reduction x = k*ln(2) + r (|r| <= ln(2)/2) and degree-13 Taylor series.
func gradBuildExpF64(targets ir.Target) *ir.Func {
	f64 := ir.TyF64
	i64 := ir.TyI64
	x := gradLocal(0, f64)
	k, r, term, sum, scale, i := gradLocal(1, i64), gradLocal(2, f64), gradLocal(3, f64), gradLocal(4, f64), gradLocal(5, f64), gradLocal(6, i64)
	return &ir.Func{
		Name:    "__kuda_ad_exp_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: f64, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "k", RawName: "k", Type: i64, Mutable: true},
			{ID: 2, Name: "r", RawName: "r", Type: f64, Mutable: true},
			{ID: 3, Name: "term", RawName: "term", Type: f64, Mutable: true},
			{ID: 4, Name: "sum", RawName: "sum", Type: f64, Mutable: true},
			{ID: 5, Name: "scale", RawName: "scale", Type: f64, Mutable: true},
			{ID: 6, Name: "i", RawName: "i", Type: i64, Mutable: true},
		},
		Ret: f64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: x, Right: gradF64(700), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: gradF64(math.Exp(700))}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: x, Right: gradF64(-700), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: gradF64(0)}},
			},
			&ir.LocalSet{LocalID: 1, Val: &ir.Cast{Src: gradMul(f64, x, gradF64(math.Log2E)), DstTy: i64}},
			&ir.LocalSet{LocalID: 2, Val: gradSub(f64, x, gradMul(f64, &ir.Cast{Src: k, DstTy: f64}, gradF64(math.Ln2)))},
			&ir.LocalSet{LocalID: 3, Val: gradF64(1)},
			&ir.LocalSet{LocalID: 4, Val: gradF64(1)},
			&ir.ForRange{
				ItemID: 6,
				Start:  gradIntI64(1),
				End:    gradIntI64(16),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: gradDiv(f64, gradMul(f64, term, r), &ir.Cast{Src: i, DstTy: f64})},
					&ir.LocalSet{LocalID: 4, Val: gradAdd(f64, sum, term)},
				},
			},
			&ir.LocalSet{LocalID: 5, Val: gradF64(1)},
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: k, Right: gradIntI64(0), Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.ForRange{
						ItemID: 6,
						Start:  gradIntI64(0),
						End:    k,
						Body:   []ir.Stmt{&ir.LocalSet{LocalID: 5, Val: gradMul(f64, scale, gradF64(2))}},
					},
				},
				Else: []ir.Stmt{
					&ir.ForRange{
						ItemID: 6,
						Start:  k,
						End:    gradIntI64(0),
						Body:   []ir.Stmt{&ir.LocalSet{LocalID: 5, Val: gradMul(f64, scale, gradF64(0.5))}},
					},
				},
			},
			&ir.Return{Val: gradMul(f64, sum, scale)},
		},
	}
}

// log(x) via power-of-2 reduction and atanh series: ln(m) = 2*(y + y^3/3 + ...), y=(m-1)/(m+1).
func gradBuildLogF64(targets ir.Target) *ir.Func {
	f64 := ir.TyF64
	i64 := ir.TyI64
	m, k, y, y2, term, sum, i := gradLocal(1, f64), gradLocal(2, i64), gradLocal(3, f64), gradLocal(4, f64), gradLocal(5, f64), gradLocal(6, f64), gradLocal(7, i64)
	return &ir.Func{
		Name:    "__kuda_ad_log_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: f64, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "m", RawName: "m", Type: f64, Mutable: true},
			{ID: 2, Name: "k", RawName: "k", Type: i64, Mutable: true},
			{ID: 3, Name: "y", RawName: "y", Type: f64, Mutable: true},
			{ID: 4, Name: "y2", RawName: "y2", Type: f64, Mutable: true},
			{ID: 5, Name: "term", RawName: "term", Type: f64, Mutable: true},
			{ID: 6, Name: "sum", RawName: "sum", Type: f64, Mutable: true},
			{ID: 7, Name: "i", RawName: "i", Type: i64, Mutable: true},
		},
		Ret: f64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<=", Left: gradLocal(0, f64), Right: gradF64(0), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: gradF64(math.Log(1e-300))}},
			},
			&ir.LocalSet{LocalID: 1, Val: gradLocal(0, f64)},
			&ir.LocalSet{LocalID: 2, Val: gradIntI64(0)},
			&ir.While{
				Cond: &ir.Binary{Op: ">=", Left: m, Right: gradF64(2), Ty: ir.TyBool},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: gradMul(f64, m, gradF64(0.5))},
					&ir.LocalSet{LocalID: 2, Val: gradAdd(i64, k, gradIntI64(1))},
				},
			},
			&ir.While{
				Cond: &ir.Binary{Op: "<", Left: m, Right: gradF64(1), Ty: ir.TyBool},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: gradMul(f64, m, gradF64(2))},
					&ir.LocalSet{LocalID: 2, Val: gradSub(i64, k, gradIntI64(1))},
				},
			},
			&ir.LocalSet{LocalID: 3, Val: gradDiv(f64, gradSub(f64, m, gradF64(1)), gradAdd(f64, m, gradF64(1)))},
			&ir.LocalSet{LocalID: 4, Val: gradMul(f64, y, y)},
			&ir.LocalSet{LocalID: 5, Val: y},
			&ir.LocalSet{LocalID: 6, Val: y},
			&ir.ForRange{
				ItemID: 7,
				Start:  gradIntI64(1),
				End:    gradIntI64(20),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 5, Val: gradMul(f64, term, y2)},
					&ir.LocalSet{LocalID: 6, Val: gradAdd(f64, sum, gradDiv(f64, term, &ir.Cast{Src: gradAdd(i64, gradMul(i64, gradIntI64(2), i), gradIntI64(1)), DstTy: f64}))},
				},
			},
			&ir.Return{Val: gradAdd(f64, gradMul(f64, gradF64(2), sum), gradMul(f64, &ir.Cast{Src: k, DstTy: f64}, gradF64(math.Ln2)))},
		},
	}
}

// sin/cos via modulo 2*pi reduction and degree-24 Taylor series.
func gradBuildTrigF64(name string, isCos bool, targets ir.Target) *ir.Func {
	f64 := ir.TyF64
	i64 := ir.TyI64
	twoPi := 2 * math.Pi
	x := gradLocal(0, f64)
	r, x2, term, sum, i := gradLocal(1, f64), gradLocal(2, f64), gradLocal(3, f64), gradLocal(4, f64), gradLocal(5, i64)
	initTerm := ir.Expr(r)
	denomExpr := func() ir.Expr {
		twoI := gradMul(i64, gradIntI64(2), i)
		return gradMul(f64, &ir.Cast{Src: twoI, DstTy: f64}, &ir.Cast{Src: gradAdd(i64, twoI, gradIntI64(1)), DstTy: f64})
	}
	if isCos {
		initTerm = gradF64(1)
		denomExpr = func() ir.Expr {
			twoI := gradMul(i64, gradIntI64(2), i)
			return gradMul(f64, &ir.Cast{Src: gradSub(i64, twoI, gradIntI64(1)), DstTy: f64}, &ir.Cast{Src: twoI, DstTy: f64})
		}
	}
	return &ir.Func{
		Name:    name,
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: f64, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "r", RawName: "r", Type: f64, Mutable: true},
			{ID: 2, Name: "x2", RawName: "x2", Type: f64, Mutable: true},
			{ID: 3, Name: "term", RawName: "term", Type: f64, Mutable: true},
			{ID: 4, Name: "sum", RawName: "sum", Type: f64, Mutable: true},
			{ID: 5, Name: "i", RawName: "i", Type: i64, Mutable: true},
		},
		Ret: f64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: x},
			&ir.While{
				Cond: &ir.Binary{Op: ">", Left: r, Right: gradF64(math.Pi), Ty: ir.TyBool},
				Body: []ir.Stmt{&ir.LocalSet{LocalID: 1, Val: gradSub(f64, r, gradF64(twoPi))}},
			},
			&ir.While{
				Cond: &ir.Binary{Op: "<", Left: r, Right: gradF64(-math.Pi), Ty: ir.TyBool},
				Body: []ir.Stmt{&ir.LocalSet{LocalID: 1, Val: gradAdd(f64, r, gradF64(twoPi))}},
			},
			&ir.LocalSet{LocalID: 2, Val: gradMul(f64, r, r)},
			&ir.LocalSet{LocalID: 3, Val: initTerm},
			&ir.LocalSet{LocalID: 4, Val: term},
			&ir.ForRange{
				ItemID: 5,
				Start:  gradIntI64(1),
				End:    gradIntI64(14),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: &ir.Unary{Op: "-", Operand: gradDiv(f64, gradMul(f64, term, x2), denomExpr()), Ty: f64}},
					&ir.LocalSet{LocalID: 4, Val: gradAdd(f64, sum, term)},
				},
			},
			&ir.Return{Val: sum},
		},
	}
}

func gradBuildTanhF64(targets ir.Target) *ir.Func {
	f64 := ir.TyF64
	x, e := gradLocal(0, f64), gradLocal(1, f64)
	return &ir.Func{
		Name:    "__kuda_ad_tanh_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: f64, IsParam: true}},
		Locals:  []ir.Local{{ID: 1, Name: "e", RawName: "e", Type: f64, Mutable: true}},
		Ret:     f64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: x, Right: gradF64(20), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: gradF64(1)}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: x, Right: gradF64(-20), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: gradF64(-1)}},
			},
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{gradMul(f64, gradF64(2), x)}, Ty: f64}},
			&ir.Return{Val: gradDiv(f64, gradSub(f64, e, gradF64(1)), gradAdd(f64, e, gradF64(1)))},
		},
	}
}

func gradBuildSigmoidF64(targets ir.Target) *ir.Func {
	f64 := ir.TyF64
	x, e := gradLocal(0, f64), gradLocal(1, f64)
	return &ir.Func{
		Name:    "__kuda_ad_sigmoid_f64",
		Targets: targets,
		Params:  []ir.Local{{ID: 0, Name: "x", RawName: "x", Type: f64, IsParam: true}},
		Locals:  []ir.Local{{ID: 1, Name: "e", RawName: "e", Type: f64, Mutable: true}},
		Ret:     f64,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: ">=", Left: x, Right: gradF64(0), Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{&ir.Unary{Op: "-", Operand: x, Ty: f64}}, Ty: f64}},
					&ir.Return{Val: gradDiv(f64, gradF64(1), gradAdd(f64, gradF64(1), e))},
				},
			},
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "__kuda_ad_exp_f64", Args: []ir.Expr{x}, Ty: f64}},
			&ir.Return{Val: gradDiv(f64, e, gradAdd(f64, gradF64(1), e))},
		},
	}
}

func isGradFloatScalar(t ir.Type) bool { return t.Kind == ir.TypeF64 || t.Kind == ir.TypeF32 }

func isGradFloatSlice(t ir.Type) bool {
	return t.Kind == ir.TypeSlice && t.Elem != nil && isGradFloatScalar(*t.Elem)
}

func gradLocal(id int, ty ir.Type) *ir.LocalGet { return &ir.LocalGet{LocalID: id, Ty: ty} }
func gradIntI64(v int64) *ir.ConstInt           { return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(v)} }
func gradF64(v float64) *ir.ConstFloat          { return &ir.ConstFloat{Ty: ir.TyF64, Val: v} }
func gradFloat(ty ir.Type, v float64) *ir.ConstFloat {
	if ty.Kind == ir.TypeF32 {
		return &ir.ConstFloat{Ty: ir.TyF32, Val: float64(float32(v))}
	}
	return &ir.ConstFloat{Ty: ir.TyF64, Val: v}
}
func gradAdd(ty ir.Type, l, r ir.Expr) *ir.Binary {
	return &ir.Binary{Op: "+", Left: l, Right: r, Ty: ty}
}
func gradSub(ty ir.Type, l, r ir.Expr) *ir.Binary {
	return &ir.Binary{Op: "-", Left: l, Right: r, Ty: ty}
}
func gradMul(ty ir.Type, l, r ir.Expr) *ir.Binary {
	return &ir.Binary{Op: "*", Left: l, Right: r, Ty: ty}
}
func gradDiv(ty ir.Type, l, r ir.Expr) *ir.Binary {
	return &ir.Binary{Op: "/", Left: l, Right: r, Ty: ty}
}

func copyIntMap(m map[int]int) map[int]int {
	out := make(map[int]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func evalGradConstInt(e ir.Expr) (int64, bool) {
	switch x := e.(type) {
	case *ir.ConstInt:
		return int64(x.Val), true
	case *ir.Unary:
		if x.Op == "-" {
			v, ok := evalGradConstInt(x.Operand)
			return -v, ok
		}
	case *ir.Cast:
		return evalGradConstInt(x.Src)
	}
	return 0, false
}
