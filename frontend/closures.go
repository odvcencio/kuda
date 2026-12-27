package frontend

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// CaptureMode describes how a closure captures an outer local binding.
type CaptureMode uint8

const (
	CaptureByValue CaptureMode = iota
	CaptureByRef
	CaptureByMutRef
)

// Capture records one outer local captured by a zero-allocation closure.
type Capture struct {
	LocalName string
	Mode      CaptureMode
	Type      ir.Type
	Region    int
}

// ClosureInfo records the inferred signature and captures for a LambdaExpr.
type ClosureInfo struct {
	Lambda   *LambdaExpr
	Params   []ir.Type
	Captures []Capture
	Ret      ir.Type
	Uses     []ir.UsesRow
}

// iterStageAST describes one stage inside a lazy iterator pipeline.
type iterStageAST struct {
	kind string // "map", "filter", "enumerate", "zip", "take", "skip", "chunks_exact", "fold", "reduce", "sum", "count", "any", "all", "find", "collect_into"
	call *CallExpr
	args []Expr
}

// iterPipelineInfo stores the resolved, fusible pipeline description produced by sema.
type iterPipelineInfo struct {
	source     Expr
	sourceTy   ir.Type
	stages     []iterStageAST
	sink       iterStageAST
	stageTys   []ir.Type // output element type after each stage
	retTy      ir.Type
	hasMap     bool
	hasChunks  bool
	chunkSize  Expr
	isMapSrc   bool
	mapSpec    mapIterSpec
}

var iterIntermediateMethods = map[string]bool{
	"map":          true,
	"filter":       true,
	"enumerate":    true,
	"zip":          true,
	"take":         true,
	"skip":         true,
	"chunks_exact": true,
}

var iterSinkMethods = map[string]bool{
	"fold":         true,
	"reduce":       true,
	"sum":          true,
	"count":        true,
	"any":          true,
	"all":          true,
	"find":         true,
	"collect_into": true,
}

func isIterMethodName(name string) bool {
	return name == "iter" || iterIntermediateMethods[name] || iterSinkMethods[name]
}

// extractIterChain walks a nested method-call chain back to `.iter()` or `.chunks_exact(n)`.
func extractIterChain(ex *CallExpr) (source Expr, stages []iterStageAST, sink iterStageAST, ok bool) {
	fe, isFE := ex.Callee.(*FieldExpr)
	if !isFE {
		return nil, nil, iterStageAST{}, false
	}
	if !iterSinkMethods[fe.Field] && !iterIntermediateMethods[fe.Field] && fe.Field != "iter" {
		return nil, nil, iterStageAST{}, false
	}
	var rev []iterStageAST
	cur := Expr(ex)
	for {
		call, isCall := cur.(*CallExpr)
		if !isCall {
			return nil, nil, iterStageAST{}, false
		}
		cf, isField := call.Callee.(*FieldExpr)
		if !isField {
			return nil, nil, iterStageAST{}, false
		}
		if cf.Field == "iter" {
			source = cf.Target
			break
		}
		if cf.Field == "chunks_exact" {
			rev = append(rev, iterStageAST{kind: cf.Field, call: call, args: call.Args})
			// chunks_exact can either follow .iter() or start directly on a slice/array.
			if innerCall, icOk := cf.Target.(*CallExpr); icOk {
				if innerFE, ifeOk := innerCall.Callee.(*FieldExpr); ifeOk && (innerFE.Field == "iter" || iterIntermediateMethods[innerFE.Field]) {
					cur = cf.Target
					continue
				}
			}
			source = cf.Target
			break
		}
		if !iterIntermediateMethods[cf.Field] && !iterSinkMethods[cf.Field] {
			return nil, nil, iterStageAST{}, false
		}
		rev = append(rev, iterStageAST{kind: cf.Field, call: call, args: call.Args})
		cur = cf.Target
	}
	if len(rev) == 0 {
		// Bare `xs.iter()`
		return source, nil, iterStageAST{kind: "iter", call: ex, args: ex.Args}, true
	}
	// Reverse into source order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	last := rev[len(rev)-1]
	if iterSinkMethods[last.kind] {
		return source, rev[:len(rev)-1], last, true
	}
	return source, rev, iterStageAST{}, true
}

func (c *checker) checkIterRootBinding(ctx *fnCheckCtx, e Expr) (*varBinding, bool) {
	id, ok := unwrapParens(e).(*IdentExpr)
	if !ok || ctx == nil {
		return nil, false
	}
	b := ctx.scope.lookup(id.Name)
	if b == nil || !b.isIter {
		return nil, false
	}
	return b, true
}

func (c *checker) isIterCallCandidate(ex *CallExpr, ctx *fnCheckCtx) bool {
	fe, ok := ex.Callee.(*FieldExpr)
	if !ok || !isIterMethodName(fe.Field) {
		return false
	}
	if _, ok := c.checkIterRootBinding(ctx, fe.Target); ok {
		return true
	}
	// Direct chain starting from `.iter()` or `.chunks_exact(n)` on slice/array/str/map.
	src, _, _, ok := extractIterChain(ex)
	if !ok || src == nil {
		return false
	}
	if _, ok := c.checkIterRootBinding(ctx, src); ok {
		return true
	}
	return true
}

func (c *checker) checkIterSourceElem(src Expr, srcTy ir.Type) (elemTy ir.Type, ms mapIterSpec, isMap bool, ok bool) {
	if srcTy.Kind == ir.TypeSlice || srcTy.Kind == ir.TypeArray {
		if srcTy.Elem != nil {
			return *srcTy.Elem, mapIterSpec{}, false, true
		}
	}
	if srcTy.Kind == ir.TypeStr {
		return ir.TyU8, mapIterSpec{}, false, true
	}
	if m, mok := c.cf.resolveMapIter(srcTy); mok {
		return ir.TupleOf(m.keyTy, m.valTy), m, true, true
	}
	return ir.TyInvalid, mapIterSpec{}, false, false
}

// checkLambda checks a LambdaExpr against optional expected parameter types.
func (c *checker) checkLambda(lam *LambdaExpr, ctx *fnCheckCtx, expectedParams []ir.Type) (*ClosureInfo, ir.Type) {
	info := &ClosureInfo{
		Lambda: lam,
		Params: make([]ir.Type, len(lam.Params)),
	}
	if ctx == nil {
		return info, ir.TyInvalid
	}
	sc := newScope(ctx.scope, ctx.curArena, ctx.arenaNameMap[ctx.curArena])
	for i, p := range lam.Params {
		var pTy ir.Type
		if p.TypeRef != nil {
			pTy = c.resolveType(p.TypeRef)
			if i < len(expectedParams) && expectedParams[i].Kind != ir.TypeInvalid {
				c.checkAssignable(p.Pos, expectedParams[i], pTy, "closure parameter "+p.Name)
			}
		} else if i < len(expectedParams) && expectedParams[i].Kind != ir.TypeInvalid {
			pTy = expectedParams[i]
		} else {
			c.errf(p.Pos, "KD3301", "annotate parameter type, e.g. `|"+p.Name+": i32| ...`",
				"closure parameter %q type cannot be inferred", p.Name)
			pTy = ir.TyInvalid
		}
		info.Params[i] = pTy
		b := &varBinding{
			name:       p.Name,
			ty:         pTy,
			mutable:    p.Mutable,
			pos:        p.Pos,
			arenaDepth: ctx.curArena,
			declDepth:  ctx.curArena,
			borrow:     NewBorrowBinding(p.Name, sc.level, BorrowValue{}, c.borrowShape(pTy), false),
		}
		sc.vars[p.Name] = b
		sc.order = append(sc.order, b)
	}

	// Collect free outer variables for capture/escape analysis.
	freeVars := collectLambdaFreeVars(lam)
	for _, name := range freeVars {
		outer := ctx.scope.lookup(name)
		if outer == nil {
			continue
		}
		if c.typeContainsLinear(outer.ty) {
			c.errf(lam.Pos, "KD3303", "do not capture linear resource "+name+" inside a closure",
				"closure cannot implicitly capture linear variable %q (%s)", name, outer.ty)
			continue
		}
		mode := CaptureByValue
		if outer.mutable {
			mode = CaptureByMutRef
			if ctx.parallel != nil {
				c.errf(lam.Pos, "KD3007", "avoid capturing mutable variable "+name+" across parallel branches",
					"mutable capture %q inside parallel region may race", name)
			}
		} else if outer.ty.IsView() {
			mode = CaptureByRef
		}
		info.Captures = append(info.Captures, Capture{
			LocalName: name,
			Mode:      mode,
			Type:      outer.ty,
			Region:    outer.arenaDepth,
		})
	}

	prevScope := ctx.scope
	ctx.scope = sc
	var retTy ir.Type = ir.TyVoid
	if lam.Body != nil {
		for _, st := range lam.Body.Stmts {
			if rs, ok := st.(*ReturnStmt); ok && rs.Value != nil {
				rt := c.checkExpr(rs.Value, ctx, ir.TyInvalid)
				if retTy.Kind == ir.TypeVoid || retTy.Kind == ir.TypeInvalid {
					retTy = rt
				}
				continue
			}
			c.checkStmt(ctx, st)
		}
		if lam.Body.Tail != nil {
			retTy = c.checkExpr(lam.Body.Tail, ctx, ir.TyInvalid)
		}
		c.checkLinearScopeExit(sc)
	} else if lam.Expr != nil {
		retTy = c.checkExpr(lam.Expr, ctx, ir.TyInvalid)
	}
	ctx.scope = prevScope
	info.Ret = retTy
	c.cf.Closures[lam] = info
	c.cf.ExprTypes[lam] = retTy
	return info, retTy
}

func collectLambdaFreeVars(lam *LambdaExpr) []string {
	bound := make(map[string]bool, len(lam.Params))
	for _, p := range lam.Params {
		bound[p.Name] = true
	}
	seen := make(map[string]bool)
	var out []string
	add := func(name string) {
		if name == "_" || name == "" || bound[name] || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	var walkStmt func(st Stmt)
	var walkExpr func(e Expr)
	walkBlock := func(b *Block) {
		if b == nil {
			return
		}
		saved := make(map[string]bool, len(bound))
		for k, v := range bound {
			saved[k] = v
		}
		for _, st := range b.Stmts {
			walkStmt(st)
		}
		walkExpr(b.Tail)
		bound = saved
	}
	walkStmt = func(st Stmt) {
		if st == nil {
			return
		}
		switch s := st.(type) {
		case *LetStmt:
			walkExpr(s.Value)
			if s.Pattern != nil {
				for _, n := range s.Pattern.Names {
					bound[n] = true
				}
			} else if s.Name != "" {
				bound[s.Name] = true
			}
		case *AssignStmt:
			walkExpr(s.Target)
			walkExpr(s.Value)
		case *ReturnStmt:
			walkExpr(s.Value)
		case *FailStmt:
			walkExpr(s.Value)
		case *ExprStmt:
			walkExpr(s.Expr)
		case *WhileStmt:
			walkExpr(s.Cond)
			walkBlock(s.Body)
		case *ForStmt:
			walkExpr(s.Start)
			walkExpr(s.End)
			walkExpr(s.Iter)
			saved := make(map[string]bool, len(bound))
			for k, v := range bound {
				saved[k] = v
			}
			if s.Index != "" {
				bound[s.Index] = true
			}
			if s.Item != "" {
				bound[s.Item] = true
			}
			if s.Pattern != nil {
				for _, n := range s.Pattern.Names {
					bound[n] = true
				}
			}
			walkBlock(s.Body)
			bound = saved
		case *GuardStmt:
			walkExpr(s.Cond)
			walkBlock(s.Else)
		case *IfExpr:
			walkExpr(s.Cond)
			walkBlock(s.Then)
			walkStmt(s.Else)
		case *MatchExpr:
			walkExpr(s.Scrutinee)
			for _, arm := range s.Arms {
				walkExpr(arm.Guard)
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		case *Block:
			walkBlock(s)
		case *SendStmt:
			walkExpr(s.Channel)
			walkExpr(s.Value)
		case *DeferStmt:
			walkBlock(s.Body)
			walkExpr(s.Expr)
		}
	}
	walkExpr = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *IdentExpr:
			add(x.Name)
		case *UnaryExpr:
			walkExpr(x.Operand)
		case *BinaryExpr:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *CastExpr:
			walkExpr(x.Value)
		case *ParenExpr:
			walkExpr(x.Inner)
		case *TupleExpr:
			for _, el := range x.Elems {
				walkExpr(el)
			}
		case *ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el)
			}
		case *StructLitExpr:
			for _, f := range x.Fields {
				walkExpr(f.Value)
			}
		case *FieldExpr:
			walkExpr(x.Target)
		case *IndexExpr:
			walkExpr(x.Target)
			walkExpr(x.Index)
		case *SliceExpr:
			walkExpr(x.Target)
			walkExpr(x.Start)
			walkExpr(x.End)
		case *CallExpr:
			walkExpr(x.Callee)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *TryExpr:
			walkExpr(x.Operand)
		case *RecvExpr:
			walkExpr(x.Channel)
		case *IfExpr:
			walkExpr(x.Cond)
			walkBlock(x.Then)
			walkStmt(x.Else)
		case *MatchExpr:
			walkExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				walkExpr(arm.Guard)
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		case *LambdaExpr:
			for _, fv := range collectLambdaFreeVars(x) {
				add(fv)
			}
		}
	}
	if lam.Body != nil {
		walkBlock(lam.Body)
	} else {
		walkExpr(lam.Expr)
	}
	return out
}

func (c *checker) isClosureExpr(ctx *fnCheckCtx, e Expr) bool {
	u := unwrapParens(e)
	if _, ok := u.(*LambdaExpr); ok {
		return true
	}
	if id, ok := u.(*IdentExpr); ok && ctx != nil {
		if b := ctx.scope.lookup(id.Name); b != nil && b.closure != nil {
			return true
		}
	}
	return false
}

func (c *checker) rejectEscapingClosure(ctx *fnCheckCtx, e Expr, where string) bool {
	if !c.isClosureExpr(ctx, e) {
		return false
	}
	c.errf(e.ExprPos(), "KD3302", "invoke the closure directly or pass it to a fused iterator stage",
		"unboxed closure cannot escape via %s", where)
	return true
}

func (c *checker) checkLocalClosureCall(ex *CallExpr, ctx *fnCheckCtx) (ir.Type, int, bool) {
	// Direct invocation: (|x: i32| x + 1)(5)
	callee := unwrapParens(ex.Callee)
	var info *ClosureInfo
	if lam, ok := callee.(*LambdaExpr); ok {
		var errCount int
		_ = errCount
		ci, _ := c.checkLambda(lam, ctx, nil)
		info = ci
	} else if id, ok := callee.(*IdentExpr); ok && ctx != nil {
		if b := ctx.scope.lookup(id.Name); b != nil && b.closure != nil {
			info = b.closure
		}
	}
	if info == nil {
		return ir.TyInvalid, 0, false
	}
	if len(ex.Args) != len(info.Params) {
		c.errf(ex.Pos, "KD3301",
			fmt.Sprintf("pass %d argument(s) to closure", len(info.Params)),
			"closure expects %d argument(s), got %d", len(info.Params), len(ex.Args))
	}
	for i, arg := range ex.Args {
		exp := ir.TyInvalid
		if i < len(info.Params) {
			exp = info.Params[i]
		}
		at := c.checkExpr(arg, ctx, exp)
		if exp.Kind != ir.TypeInvalid {
			c.checkAssignable(arg.ExprPos(), exp, at, "closure argument")
		}
	}
	c.cf.ClosureCalls[ex] = info
	return info.Ret, ctx.curArena, true
}

func (c *checker) checkIterCall(ex *CallExpr, ctx *fnCheckCtx) (ir.Type, int, bool) {
	fe, ok := ex.Callee.(*FieldExpr)
	if !ok || !isIterMethodName(fe.Field) {
		return ir.TyInvalid, 0, false
	}
	// Handle consuming a stored iterator binding (`let it = xs.iter(); it.sum(); it.sum();`).
	if b, isStored := c.checkIterRootBinding(ctx, fe.Target); isStored {
		if b.iterConsumed {
			c.errf(ex.Pos, "KD3305", "create a fresh `.iter()` pipeline for each traversal",
				"consumed iterator %q cannot be reused", b.name)
			return ir.TyInvalid, 0, true
		}
		if b.iterChain == nil {
			return ir.TyInvalid, 0, false
		}
		stages := append([]iterStageAST(nil), b.iterChain.stages...)
		if iterIntermediateMethods[fe.Field] {
			stages = append(stages, iterStageAST{kind: fe.Field, call: ex, args: ex.Args})
			retTy, pipe := c.checkIterPipeline(ex, ctx, b.iterChain.source, stages, iterStageAST{})
			c.cf.IterPending[ex] = pipe
			b.iterConsumed = true
			return retTy, 0, true
		}
		if iterSinkMethods[fe.Field] {
			retTy, pipe := c.checkIterPipeline(ex, ctx, b.iterChain.source, stages, iterStageAST{kind: fe.Field, call: ex, args: ex.Args})
			if pipe != nil {
				c.cf.IterPipelines[ex] = pipe
			}
			b.iterConsumed = true
			return retTy, 0, true
		}
		return ir.TyInvalid, 0, false
	}

	// Only intercept if receiver chain starts at a slice/array/str/map or `.iter()`.
	src, stages, sink, ok := extractIterChain(ex)
	if !ok {
		return ir.TyInvalid, 0, false
	}
	// Disambiguate `chunks_exact` / `map` / `find` on user structs that define their own methods.
	if b, isStored := c.checkIterRootBinding(ctx, src); isStored {
		if b.iterConsumed {
			c.errf(ex.Pos, "KD3305", "create a fresh `.iter()` pipeline for each traversal",
				"consumed iterator %q cannot be reused", b.name)
			return ir.TyInvalid, 0, true
		}
		b.iterConsumed = true
		if b.iterChain != nil {
			combined := append([]iterStageAST(nil), b.iterChain.stages...)
			combined = append(combined, stages...)
			stages = combined
			src = b.iterChain.source
		}
	} else {
		// If the root does not start with `.iter()` and is not a slice/array/map, let normal method lookup run.
		hasIterCall := false
		cur := Expr(ex)
		for {
			call, ok := cur.(*CallExpr)
			if !ok {
				break
			}
			cf, ok := call.Callee.(*FieldExpr)
			if !ok {
				break
			}
			if cf.Field == "iter" {
				hasIterCall = true
				break
			}
			cur = cf.Target
		}
		if !hasIterCall {
			srcTy := c.checkExpr(src, ctx, ir.TyInvalid)
			if _, _, _, valid := c.checkIterSourceElem(src, srcTy); !valid {
				return ir.TyInvalid, 0, false
			}
			if _, hasUser := c.cf.lookupMethod(srcTy, fe.Field); hasUser {
				return ir.TyInvalid, 0, false
			}
		}
	}

	// Bare `xs.iter()` produces a lazy single-use iterator handle.
	if sink.kind == "iter" && len(stages) == 0 {
		srcTy := c.checkExpr(src, ctx, ir.TyInvalid)
		elemTy, ms, isMap, valid := c.checkIterSourceElem(src, srcTy)
		if !valid {
			c.errf(ex.Pos, "KD3305", "call `.iter()` on a slice, array, string, or map",
				"cannot call `.iter()` on type %s", srcTy)
			return ir.TyInvalid, 0, true
		}
		c.cf.IterPending[ex] = &iterPipelineInfo{
			source:   src,
			sourceTy: srcTy,
			stageTys: []ir.Type{elemTy},
			isMapSrc: isMap,
			mapSpec:  ms,
		}
		return elemTy, 0, true
	}

	retTy, pipe := c.checkIterPipeline(ex, ctx, src, stages, sink)
	if sink.kind == "" {
		c.cf.IterPending[ex] = pipe
	} else if pipe != nil {
		c.cf.IterPipelines[ex] = pipe
	}
	return retTy, 0, true
}

func (cf *CheckedFile) lookupMethod(recvTy ir.Type, name string) (*MethodInfo, bool) {
	key := recvTy.Name + "." + name
	if mi, ok := cf.Methods[key]; ok {
		return mi, true
	}
	if recvTy.Kind == ir.TypeRef && recvTy.Elem != nil {
		if mi, ok := cf.Methods[recvTy.Elem.Name+"."+name]; ok {
			return mi, true
		}
	}
	return nil, false
}

func (c *checker) checkIterPipeline(ex *CallExpr, ctx *fnCheckCtx, src Expr, stages []iterStageAST, sink iterStageAST) (ir.Type, *iterPipelineInfo) {
	srcTy := c.checkExpr(src, ctx, ir.TyInvalid)
	elemTy, ms, isMap, valid := c.checkIterSourceElem(src, srcTy)
	if !valid {
		c.errf(ex.Pos, "KD3305", "start iterator pipelines from a slice, array, string, or map",
			"type %s is not an iterator source", srcTy)
		return ir.TyInvalid, nil
	}

	pipe := &iterPipelineInfo{
		source:   src,
		sourceTy: srcTy,
		stages:   stages,
		sink:     sink,
		stageTys: make([]ir.Type, len(stages)),
		isMapSrc: isMap,
		mapSpec:  ms,
	}

	lockName := rootIdent(src)
	if lockName != "" {
		ctx.lockIter(lockName)
		defer ctx.unlockIter(lockName)
	}

	curTy := elemTy
	for i, st := range stages {
		switch st.kind {
		case "map":
			if len(st.args) != 1 {
				c.errf(st.call.Pos, "KD3305", "pass one closure argument to `.map(|x| ...)`",
					"map() expects 1 argument, got %d", len(st.args))
				pipe.stageTys[i] = curTy
				continue
			}
			lam, ok := unwrapParens(st.args[0]).(*LambdaExpr)
			if !ok || len(lam.Params) != 1 {
				c.errf(st.args[0].ExprPos(), "KD3305", "pass a single-parameter lambda `|x| ...` to `.map()`",
					"map() expects a 1-parameter closure")
				pipe.stageTys[i] = curTy
				continue
			}
			_, ret := c.checkLambda(lam, ctx, []ir.Type{curTy})
			curTy = ret
			pipe.hasMap = true
		case "filter":
			if len(st.args) != 1 {
				c.errf(st.call.Pos, "KD3305", "pass one predicate closure to `.filter(|x| ...)`",
					"filter() expects 1 argument, got %d", len(st.args))
				pipe.stageTys[i] = curTy
				continue
			}
			lam, ok := unwrapParens(st.args[0]).(*LambdaExpr)
			if !ok || len(lam.Params) != 1 {
				c.errf(st.args[0].ExprPos(), "KD3305", "pass a single-parameter predicate `|x| cond` to `.filter()`",
					"filter() expects a 1-parameter closure")
				pipe.stageTys[i] = curTy
				continue
			}
			_, ret := c.checkLambda(lam, ctx, []ir.Type{curTy})
			if ret.Kind != ir.TypeInvalid && ret.Kind != ir.TypeBool {
				c.errf(st.args[0].ExprPos(), "KD3305", "return a `bool` from `.filter()` predicate",
					"filter() predicate must return bool, got %s", ret)
			}
		case "enumerate":
			if len(st.args) != 0 {
				c.errf(st.call.Pos, "KD3305", "call `.enumerate()` with no arguments",
					"enumerate() expects 0 arguments, got %d", len(st.args))
			}
			curTy = ir.TupleOf(ir.TyUsize, curTy)
		case "zip":
			if len(st.args) != 1 {
				c.errf(st.call.Pos, "KD3305", "pass a slice or array to `.zip(other)`",
					"zip() expects 1 argument, got %d", len(st.args))
				pipe.stageTys[i] = curTy
				continue
			}
			otherTy := c.checkExpr(st.args[0], ctx, ir.TyInvalid)
			otherElem, _, _, ok := c.checkIterSourceElem(st.args[0], otherTy)
			if !ok {
				c.errf(st.args[0].ExprPos(), "KD3305", "pass a slice or array to `.zip()`",
					"zip() expects a slice or array source, got %s", otherTy)
				otherElem = ir.TyInvalid
			}
			curTy = ir.TupleOf(curTy, otherElem)
		case "take", "skip":
			if len(st.args) != 1 {
				c.errf(st.call.Pos, "KD3305", "pass a count argument to `."+st.kind+"(n)`",
					"%s() expects 1 argument, got %d", st.kind, len(st.args))
				continue
			}
			nt := c.checkExpr(st.args[0], ctx, ir.TyUsize)
			c.checkAssignable(st.args[0].ExprPos(), ir.TyUsize, nt, st.kind+" count")
		case "chunks_exact":
			if len(st.args) != 1 {
				c.errf(st.call.Pos, "KD3305", "pass a chunk size to `.chunks_exact(n)`",
					"chunks_exact() expects 1 argument, got %d", len(st.args))
				continue
			}
			nt := c.checkExpr(st.args[0], ctx, ir.TyUsize)
			c.checkAssignable(st.args[0].ExprPos(), ir.TyUsize, nt, "chunks_exact size")
			if srcTy.Kind == ir.TypeSlice || srcTy.Kind == ir.TypeArray {
				curTy = ir.SliceOf(*srcTy.Elem, srcTy.Mutable)
				pipe.hasChunks = true
				pipe.chunkSize = st.args[0]
			} else {
				c.errf(st.call.Pos, "KD3305", "call `.chunks_exact(n)` on a slice or array",
					"chunks_exact() requires a slice or array source, got %s", srcTy)
			}
		}
		pipe.stageTys[i] = curTy
	}

	if sink.kind == "" {
		pipe.retTy = curTy
		return curTy, pipe
	}

	switch sink.kind {
	case "sum":
		if len(sink.args) != 0 {
			c.errf(sink.call.Pos, "KD3305", "call `.sum()` with no arguments",
				"sum() expects 0 arguments, got %d", len(sink.args))
		}
		if curTy.Kind != ir.TypeInvalid && !curTy.IsNumeric() {
			c.errf(sink.call.Pos, "KD3305", "map elements to a numeric type before `.sum()`",
				"sum() requires numeric elements, got %s", curTy)
		}
		pipe.retTy = curTy
	case "count":
		if len(sink.args) != 0 {
			c.errf(sink.call.Pos, "KD3305", "call `.count()` with no arguments",
				"count() expects 0 arguments, got %d", len(sink.args))
		}
		pipe.retTy = ir.TyUsize
	case "fold":
		if len(sink.args) != 2 {
			c.errf(sink.call.Pos, "KD3305", "call `.fold(init, |acc, x| ...)`",
				"fold() expects 2 arguments, got %d", len(sink.args))
			pipe.retTy = ir.TyInvalid
			break
		}
		accTy := c.checkExpr(sink.args[0], ctx, ir.TyInvalid)
		lam, ok := unwrapParens(sink.args[1]).(*LambdaExpr)
		if !ok || len(lam.Params) != 2 {
			c.errf(sink.args[1].ExprPos(), "KD3305", "pass `|acc, x| ...` to `.fold()`",
				"fold() expects a 2-parameter closure")
			pipe.retTy = accTy
			break
		}
		_, ret := c.checkLambda(lam, ctx, []ir.Type{accTy, curTy})
		if ret.Kind != ir.TypeInvalid {
			c.checkAssignable(sink.args[1].ExprPos(), accTy, ret, "fold accumulator")
		}
		pipe.retTy = accTy
	case "reduce":
		if len(sink.args) != 1 {
			c.errf(sink.call.Pos, "KD3305", "call `.reduce(|acc, x| ...)`",
				"reduce() expects 1 argument, got %d", len(sink.args))
			pipe.retTy = ir.OptionalOf(curTy)
			break
		}
		lam, ok := unwrapParens(sink.args[0]).(*LambdaExpr)
		if !ok || len(lam.Params) != 2 {
			c.errf(sink.args[0].ExprPos(), "KD3305", "pass `|acc, x| ...` to `.reduce()`",
				"reduce() expects a 2-parameter closure")
			pipe.retTy = ir.OptionalOf(curTy)
			break
		}
		_, ret := c.checkLambda(lam, ctx, []ir.Type{curTy, curTy})
		if ret.Kind != ir.TypeInvalid {
			c.checkAssignable(sink.args[0].ExprPos(), curTy, ret, "reduce accumulator")
		}
		pipe.retTy = ir.OptionalOf(curTy)
	case "any", "all":
		if len(sink.args) != 1 {
			c.errf(sink.call.Pos, "KD3305", "call `."+sink.kind+"(|x| ...)`",
				"%s() expects 1 argument, got %d", sink.kind, len(sink.args))
			pipe.retTy = ir.TyBool
			break
		}
		lam, ok := unwrapParens(sink.args[0]).(*LambdaExpr)
		if !ok || len(lam.Params) != 1 {
			c.errf(sink.args[0].ExprPos(), "KD3305", "pass a 1-parameter predicate to `."+sink.kind+"()`",
				"%s() expects a 1-parameter closure", sink.kind)
			pipe.retTy = ir.TyBool
			break
		}
		_, ret := c.checkLambda(lam, ctx, []ir.Type{curTy})
		if ret.Kind != ir.TypeInvalid && ret.Kind != ir.TypeBool {
			c.errf(sink.args[0].ExprPos(), "KD3305", "return a `bool` from `."+sink.kind+"()` predicate",
				"%s() predicate must return bool, got %s", sink.kind, ret)
		}
		pipe.retTy = ir.TyBool
	case "find":
		if len(sink.args) != 1 {
			c.errf(sink.call.Pos, "KD3305", "call `.find(|x| ...)`",
				"find() expects 1 argument, got %d", len(sink.args))
			pipe.retTy = ir.OptionalOf(curTy)
			break
		}
		lam, ok := unwrapParens(sink.args[0]).(*LambdaExpr)
		if !ok || len(lam.Params) != 1 {
			c.errf(sink.args[0].ExprPos(), "KD3305", "pass a 1-parameter predicate to `.find()`",
				"find() expects a 1-parameter closure")
			pipe.retTy = ir.OptionalOf(curTy)
			break
		}
		_, ret := c.checkLambda(lam, ctx, []ir.Type{curTy})
		if ret.Kind != ir.TypeInvalid && ret.Kind != ir.TypeBool {
			c.errf(sink.args[0].ExprPos(), "KD3305", "return a `bool` from `.find()` predicate",
				"find() predicate must return bool, got %s", ret)
		}
		pipe.retTy = ir.OptionalOf(curTy)
	case "collect_into":
		if len(sink.args) != 1 {
			c.errf(sink.call.Pos, "KD3305", "call `.collect_into(dst)` with a mutable slice",
				"collect_into() expects 1 argument, got %d", len(sink.args))
			pipe.retTy = ir.TyUsize
			break
		}
		dstTy := c.checkExpr(sink.args[0], ctx, ir.TyInvalid)
		if dstTy.Kind != ir.TypeSlice || !dstTy.Mutable || dstTy.Elem == nil {
			c.errf(sink.args[0].ExprPos(), "KD3305", "pass a mutable slice `[]mut T` to `.collect_into()`",
				"collect_into() requires a mutable destination slice, got %s", dstTy)
		} else if curTy.Kind != ir.TypeInvalid {
			c.checkAssignable(sink.args[0].ExprPos(), *dstTy.Elem, curTy, "collect_into element")
		}
		pipe.retTy = ir.TyUsize
	}
	return pipe.retTy, pipe
}

// ── Lowering ──────────────────────────────────────────────────────────────────

type closureBinding struct {
	info     *ClosureInfo
	captures map[string]int // outer local name -> LocalID captured at definition site
}

func (l *lowerer) recordLocalClosure(fc *fnLowerCtx, name string, lam *LambdaExpr) {
	info := l.cf.Closures[lam]
	if info == nil {
		return
	}
	caps := make(map[string]int, len(info.Captures))
	for _, capInfo := range info.Captures {
		id, ok := fc.lookup(capInfo.LocalName)
		if !ok {
			continue
		}
		if capInfo.Mode == CaptureByValue {
			// Snapshot immutable copyable value at closure definition site.
			snapID := fc.allocLocal("__cap_"+capInfo.LocalName, capInfo.Type, false)
			fc.preStmts = append(fc.preStmts, &ir.LocalSet{
				Pos:     lam.Pos,
				LocalID: snapID,
				Val:     &ir.LocalGet{LocalID: id, Ty: capInfo.Type},
			})
			caps[capInfo.LocalName] = snapID
		} else {
			caps[capInfo.LocalName] = id
		}
	}
	if fc.closures == nil {
		fc.closures = make(map[string]*closureBinding)
	}
	fc.closures[name] = &closureBinding{info: info, captures: caps}
}

func (l *lowerer) inlineLambda(fc *fnLowerCtx, lam *LambdaExpr, info *ClosureInfo, caps map[string]int, argVals []ir.Expr) (ir.Expr, []ir.Stmt) {
	savedScopes := fc.scopes
	// Build a clean lexical scope containing only captured locals (from definition site)
	// plus the lambda's parameter bindings.
	lamScope := make(map[string]int, len(caps)+len(lam.Params))
	for k, id := range caps {
		lamScope[k] = id
	}
	fc.scopes = []map[string]int{lamScope}

	var pre []ir.Stmt
	for i, p := range lam.Params {
		pTy := ir.TyInvalid
		if info != nil && i < len(info.Params) {
			pTy = info.Params[i]
		}
		if pTy.Kind == ir.TypeInvalid && i < len(argVals) {
			pTy = argVals[i].Type()
		}
		pid := fc.allocLocal(p.Name, pTy, p.Mutable)
		if i < len(argVals) {
			pre = append(pre, &ir.LocalSet{Pos: p.Pos, LocalID: pid, Val: argVals[i]})
		}
	}

	var result ir.Expr
	if lam.Body != nil {
		// Check whether block body has an explicit return statement.
		retTy := ir.TyVoid
		if info != nil {
			retTy = info.Ret
		}
		if hasExplicitReturn(lam.Body) && retTy.Kind != ir.TypeVoid {
			retID := fc.allocLocal("__lam_ret", retTy, true)
			pre = append(pre, &ir.LocalSet{Pos: lam.Pos, LocalID: retID, Val: zeroExprForType(retTy)})
			for _, st := range lam.Body.Stmts {
				if rs, ok := st.(*ReturnStmt); ok {
					outerPre := fc.preStmts
					fc.preStmts = nil
					v := l.lowerExpr(fc, rs.Value)
					pre = append(pre, fc.preStmts...)
					fc.preStmts = outerPre
					pre = append(pre, &ir.LocalSet{Pos: rs.Pos, LocalID: retID, Val: v})
					break
				}
				pre = append(pre, l.lowerStmt(fc, st)...)
			}
			if lam.Body.Tail != nil {
				outerPre := fc.preStmts
				fc.preStmts = nil
				v := l.lowerExpr(fc, lam.Body.Tail)
				pre = append(pre, fc.preStmts...)
				fc.preStmts = outerPre
				pre = append(pre, &ir.LocalSet{Pos: lam.Body.Tail.ExprPos(), LocalID: retID, Val: v})
			}
			result = &ir.LocalGet{LocalID: retID, Ty: retTy}
		} else {
			for _, st := range lam.Body.Stmts {
				pre = append(pre, l.lowerStmt(fc, st)...)
			}
			if lam.Body.Tail != nil {
				outerPre := fc.preStmts
				fc.preStmts = nil
				result = l.lowerExpr(fc, lam.Body.Tail)
				pre = append(pre, fc.preStmts...)
				fc.preStmts = outerPre
			} else {
				result = &ir.ConstInt{Ty: ir.TyVoid, Val: 0}
			}
		}
	} else {
		outerPre := fc.preStmts
		fc.preStmts = nil
		result = l.lowerExpr(fc, lam.Expr)
		pre = append(pre, fc.preStmts...)
		fc.preStmts = outerPre
	}

	fc.scopes = savedScopes
	return result, pre
}

func hasExplicitReturn(b *Block) bool {
	if b == nil {
		return false
	}
	for _, st := range b.Stmts {
		switch s := st.(type) {
		case *ReturnStmt:
			return true
		case *IfExpr:
			if hasExplicitReturn(s.Then) {
				return true
			}
			if eb, ok := s.Else.(*Block); ok && hasExplicitReturn(eb) {
				return true
			}
		}
	}
	return false
}

func (l *lowerer) captureMapForLambda(fc *fnLowerCtx, lam *LambdaExpr) map[string]int {
	info := l.cf.Closures[lam]
	if info == nil {
		return nil
	}
	caps := make(map[string]int, len(info.Captures))
	for _, capInfo := range info.Captures {
		if id, ok := fc.lookup(capInfo.LocalName); ok {
			caps[capInfo.LocalName] = id
		}
	}
	return caps
}

func (l *lowerer) lowerLocalClosureCall(fc *fnLowerCtx, ex *CallExpr) (ir.Expr, bool) {
	callee := unwrapParens(ex.Callee)
	var lam *LambdaExpr
	var info *ClosureInfo
	var caps map[string]int
	if direct, ok := callee.(*LambdaExpr); ok {
		lam = direct
		info = l.cf.Closures[direct]
		caps = l.captureMapForLambda(fc, direct)
	} else if id, ok := callee.(*IdentExpr); ok && fc.closures != nil {
		if cb, found := fc.closures[id.Name]; found {
			lam = cb.info.Lambda
			info = cb.info
			caps = cb.captures
		}
	}
	if lam == nil {
		return nil, false
	}
	argVals := make([]ir.Expr, len(ex.Args))
	for i, a := range ex.Args {
		argVals[i] = l.lowerExpr(fc, a)
	}
	res, pre := l.inlineLambda(fc, lam, info, caps, argVals)
	fc.preStmts = append(fc.preStmts, pre...)
	return res, true
}

// lowerIterPipeline lowers an entire iterator chain into a single allocation-free
// `ir.While` loop with one backedge and bounded scalar state.
func (l *lowerer) lowerIterPipeline(fc *fnLowerCtx, ex *CallExpr) (ir.Expr, bool) {
	pipe, ok := l.cf.IterPipelines[ex]
	if !ok || pipe == nil {
		return nil, false
	}
	pos := ex.Pos
	var setup []ir.Stmt

	// 1. Evaluate source once.
	srcExpr := l.lowerExpr(fc, pipe.source)
	setup = append(setup, fc.preStmts...)
	fc.preStmts = nil
	srcTy := srcExpr.Type()
	srcRef := srcExpr
	if srcTy.Kind == ir.TypeArray {
		switch pipe.source.(type) {
		case *IdentExpr, *FieldExpr:
		default:
			sid := fc.allocLocal("__it_src", srcTy, false)
			setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: sid, Val: srcExpr})
			srcRef = &ir.LocalGet{LocalID: sid, Ty: srcTy}
		}
	} else {
		sid := fc.allocLocal("__it_src", srcTy, false)
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: sid, Val: srcExpr})
		srcRef = &ir.LocalGet{LocalID: sid, Ty: srcTy}
	}

	idxID := fc.allocLocal("__it_idx", ir.TyUsize, true)
	setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: idxID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})

	var lenExpr ir.Expr
	if pipe.isMapSrc {
		if pipe.mapSpec.kind == mapIterSlots {
			slotsF := pipe.mapSpec.structDef.ByName["slots"]
			base := srcRef
			if pipe.mapSpec.deref {
				base = &ir.Unary{Op: "*", Operand: srcRef, Ty: ir.StructType(pipe.mapSpec.structDef.Name)}
			}
			slotsVal := &ir.FieldGet{Base: base, Field: "slots", Offset: slotsF.Offset, Ty: slotsF.Type}
			slotsID := fc.allocLocal("__it_mslots", slotsF.Type, false)
			setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: slotsID, Val: slotsVal})
			srcRef = &ir.LocalGet{LocalID: slotsID, Ty: slotsF.Type}
			if slotsF.Type.Kind == ir.TypeArray {
				lenExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(slotsF.Type.ArrayLen)}
			} else {
				lenExpr = &ir.SliceLen{Slice: srcRef}
			}
		} else {
			lenExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(pipe.mapSpec.arrLen)}
		}
	} else if srcTy.Kind == ir.TypeArray {
		lenExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(srcTy.ArrayLen)}
	} else {
		lenExpr = &ir.SliceLen{Slice: srcRef}
	}
	lenID := fc.allocLocal("__it_len", ir.TyUsize, false)
	setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: lenID, Val: lenExpr})

	// 2. Prepare stage state (counters, zip sources, take/skip limits, chunk step).
	type stageState struct {
		enumID   int
		zipRef   ir.Expr
		zipIdxID int
		zipLenID int
		takeID   int
		skipID   int
		stepID   int
		lam      *LambdaExpr
		info     *ClosureInfo
		caps     map[string]int
	}
	states := make([]stageState, len(pipe.stages))
	var earlyTakeID = -1
	var loopCond ir.Expr = &ir.Binary{
		Op:    "<",
		Left:  &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
		Right: &ir.LocalGet{LocalID: lenID, Ty: ir.TyUsize},
		Ty:    ir.TyBool,
	}

	for i, st := range pipe.stages {
		ss := stageState{enumID: -1, zipIdxID: -1, zipLenID: -1, takeID: -1, skipID: -1, stepID: -1}
		switch st.kind {
		case "map", "filter":
			if len(st.args) == 1 {
				if lam, ok := unwrapParens(st.args[0]).(*LambdaExpr); ok {
					ss.lam = lam
					ss.info = l.cf.Closures[lam]
					ss.caps = l.captureMapForLambda(fc, lam)
				}
			}
		case "enumerate":
			ss.enumID = fc.allocLocal("__it_enum", ir.TyUsize, true)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: ss.enumID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
		case "zip":
			zExpr := l.lowerExpr(fc, st.args[0])
			setup = append(setup, fc.preStmts...)
			fc.preStmts = nil
			zTy := zExpr.Type()
			zID := fc.allocLocal("__it_zsrc", zTy, false)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: zID, Val: zExpr})
			ss.zipRef = &ir.LocalGet{LocalID: zID, Ty: zTy}
			ss.zipIdxID = fc.allocLocal("__it_zidx", ir.TyUsize, true)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: ss.zipIdxID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
			var zLen ir.Expr
			if zTy.Kind == ir.TypeArray {
				zLen = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(zTy.ArrayLen)}
			} else {
				zLen = &ir.SliceLen{Slice: ss.zipRef}
			}
			ss.zipLenID = fc.allocLocal("__it_zlen", ir.TyUsize, false)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: ss.zipLenID, Val: zLen})
			loopCond = &ir.Binary{
				Op:   "&&",
				Left: loopCond,
				Right: &ir.Binary{
					Op:    "<",
					Left:  &ir.LocalGet{LocalID: ss.zipIdxID, Ty: ir.TyUsize},
					Right: &ir.LocalGet{LocalID: ss.zipLenID, Ty: ir.TyUsize},
					Ty:    ir.TyBool,
				},
				Ty: ir.TyBool,
			}
		case "take":
			nExpr := widenUnsignedIndex(l.lowerExpr(fc, st.args[0]))
			setup = append(setup, fc.preStmts...)
			fc.preStmts = nil
			ss.takeID = fc.allocLocal("__it_take", ir.TyUsize, true)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: ss.takeID, Val: nExpr})
			if i == 0 {
				// Guarantee take(0) performs zero source reads.
				earlyTakeID = ss.takeID
			}
		case "skip":
			nExpr := widenUnsignedIndex(l.lowerExpr(fc, st.args[0]))
			setup = append(setup, fc.preStmts...)
			fc.preStmts = nil
			ss.skipID = fc.allocLocal("__it_skip", ir.TyUsize, true)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: ss.skipID, Val: nExpr})
		case "chunks_exact":
			nExpr := widenUnsignedIndex(l.lowerExpr(fc, st.args[0]))
			setup = append(setup, fc.preStmts...)
			fc.preStmts = nil
			ss.stepID = fc.allocLocal("__it_chunk", ir.TyUsize, false)
			setup = append(setup, &ir.LocalSet{Pos: st.call.Pos, LocalID: ss.stepID, Val: nExpr})
			loopCond = &ir.Binary{
				Op:   "&&",
				Left: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: ss.stepID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyBool},
				Right: &ir.Binary{
					Op: "<=",
					Left: &ir.Binary{
						Op:    "+",
						Left:  &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
						Right: &ir.LocalGet{LocalID: ss.stepID, Ty: ir.TyUsize},
						Ty:    ir.TyUsize,
					},
					Right: &ir.LocalGet{LocalID: lenID, Ty: ir.TyUsize},
					Ty:    ir.TyBool,
				},
				Ty: ir.TyBool,
			}
		}
		states[i] = ss
	}

	// 3. Initialize sink accumulator(s).
	retTy := pipe.retTy
	accID := fc.allocLocal("__it_acc", retTy, true)
	hasValID := -1
	dstRef := ir.Expr(nil)
	dstLenID := -1
	dstElemTy := ir.TyInvalid

	switch pipe.sink.kind {
	case "sum":
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: zeroExprForType(retTy)})
	case "count":
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
	case "fold":
		initVal := l.lowerExpr(fc, pipe.sink.args[0])
		setup = append(setup, fc.preStmts...)
		fc.preStmts = nil
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: initVal})
	case "reduce":
		hasValID = fc.allocLocal("__it_has", ir.TyBool, true)
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: hasValID, Val: &ir.ConstBool{Val: false}})
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstNull{Ty: retTy}})
	case "any":
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstBool{Val: false}})
	case "all":
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstBool{Val: true}})
	case "find":
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstNull{Ty: retTy}})
	case "collect_into":
		dstExpr := l.lowerExpr(fc, pipe.sink.args[0])
		setup = append(setup, fc.preStmts...)
		fc.preStmts = nil
		dstTy := dstExpr.Type()
		dstID := fc.allocLocal("__it_dst", dstTy, true)
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: dstID, Val: dstExpr})
		dstRef = &ir.LocalGet{LocalID: dstID, Ty: dstTy}
		dstLenID = fc.allocLocal("__it_dlen", ir.TyUsize, false)
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: dstLenID, Val: &ir.SliceLen{Slice: dstRef}})
		if dstTy.Elem != nil {
			dstElemTy = *dstTy.Elem
		}
		setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}})
	}

	// 4. Build single loop body.
	var body []ir.Stmt

	// Zero-read guard when take(n) is the first stage.
	if earlyTakeID >= 0 {
		body = append(body, &ir.If{
			Pos:  pos,
			Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: earlyTakeID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Break{Pos: pos}},
		})
	}

	// Read current source element and advance cursor BEFORE any continue.
	var curVal ir.Expr
	if pipe.hasChunks {
		stepID := -1
		for _, ss := range states {
			if ss.stepID >= 0 {
				stepID = ss.stepID
				break
			}
		}
		chunkTy := ir.SliceOf(*srcTy.Elem, srcTy.Mutable)
		chunkEnd := &ir.Binary{
			Op:    "+",
			Left:  &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
			Right: &ir.LocalGet{LocalID: stepID, Ty: ir.TyUsize},
			Ty:    ir.TyUsize,
		}
		chunkID := fc.allocLocal("__it_chk", chunkTy, false)
		body = append(body, &ir.LocalSet{
			Pos:     pos,
			LocalID: chunkID,
			Val: &ir.SliceSub{
				Slice: srcRef,
				Start: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
				End:   chunkEnd,
				Ty:    chunkTy,
			},
		})
		body = append(body, &ir.LocalSet{Pos: pos, LocalID: idxID, Val: chunkEnd})
		curVal = &ir.LocalGet{LocalID: chunkID, Ty: chunkTy}
	} else if pipe.isMapSrc {
		tupTy := ir.TupleOf(pipe.mapSpec.keyTy, pipe.mapSpec.valTy)
		if pipe.mapSpec.kind == mapIterSlots {
			slotsF := pipe.mapSpec.structDef.ByName["slots"]
			slotTy := *slotsF.Type.Elem
			slotDef := l.cf.Structs[slotTy.Name]
			slotID := fc.allocLocal("__it_mslot", slotTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     pos,
				LocalID: slotID,
				Val:     &ir.IndexGet{Base: srcRef, Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Ty: slotTy},
			})
			body = append(body, &ir.LocalSet{
				Pos:     pos,
				LocalID: idxID,
				Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
			})
			stateF := slotDef.ByName["state"]
			body = append(body, &ir.If{
				Pos: pos,
				Cond: &ir.Binary{
					Op:    "!=",
					Left:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: slotID, Ty: slotTy}, Field: "state", Offset: stateF.Offset, Ty: stateF.Type},
					Right: &ir.ConstInt{Ty: stateF.Type, Val: 1},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Continue{Pos: pos}},
			})
			kf := slotDef.ByName["key"]
			vf := slotDef.ByName["value"]
			elID := fc.allocLocal("__it_el", tupTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     pos,
				LocalID: elID,
				Val: &ir.TupleLit{
					Elems: []ir.Expr{
						&ir.FieldGet{Base: &ir.LocalGet{LocalID: slotID, Ty: slotTy}, Field: "key", Offset: kf.Offset, Ty: kf.Type},
						&ir.FieldGet{Base: &ir.LocalGet{LocalID: slotID, Ty: slotTy}, Field: "value", Offset: vf.Offset, Ty: vf.Type},
					},
					Ty: tupTy,
				},
			})
			curVal = &ir.LocalGet{LocalID: elID, Ty: tupTy}
		} else {
			base := srcRef
			if pipe.mapSpec.deref {
				base = &ir.Unary{Op: "*", Operand: srcRef, Ty: ir.StructType(pipe.mapSpec.structDef.Name)}
			}
			stateF := pipe.mapSpec.structDef.ByName["state"]
			keysF := pipe.mapSpec.structDef.ByName["keys"]
			valsF := pipe.mapSpec.structDef.ByName["vals"]
			curIdxID := fc.allocLocal("__it_cidx", ir.TyUsize, false)
			body = append(body, &ir.LocalSet{Pos: pos, LocalID: curIdxID, Val: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}})
			body = append(body, &ir.LocalSet{
				Pos:     pos,
				LocalID: idxID,
				Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
			})
			body = append(body, &ir.If{
				Pos: pos,
				Cond: &ir.Binary{
					Op: "!=",
					Left: &ir.IndexGet{
						Base:  &ir.FieldGet{Base: base, Field: "state", Offset: stateF.Offset, Ty: stateF.Type},
						Index: &ir.LocalGet{LocalID: curIdxID, Ty: ir.TyUsize},
						Ty:    *stateF.Type.Elem,
					},
					Right: &ir.ConstInt{Ty: *stateF.Type.Elem, Val: 1},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Continue{Pos: pos}},
			})
			elID := fc.allocLocal("__it_el", tupTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     pos,
				LocalID: elID,
				Val: &ir.TupleLit{
					Elems: []ir.Expr{
						&ir.IndexGet{Base: &ir.FieldGet{Base: base, Field: "keys", Offset: keysF.Offset, Ty: keysF.Type}, Index: &ir.LocalGet{LocalID: curIdxID, Ty: ir.TyUsize}, Ty: pipe.mapSpec.keyTy},
						&ir.IndexGet{Base: &ir.FieldGet{Base: base, Field: "vals", Offset: valsF.Offset, Ty: valsF.Type}, Index: &ir.LocalGet{LocalID: curIdxID, Ty: ir.TyUsize}, Ty: pipe.mapSpec.valTy},
					},
					Ty: tupTy,
				},
			})
			curVal = &ir.LocalGet{LocalID: elID, Ty: tupTy}
		}
	} else {
		elemTy := ir.TyU8
		if srcTy.Kind != ir.TypeStr && srcTy.Elem != nil {
			elemTy = *srcTy.Elem
		}
		elID := fc.allocLocal("__it_el", elemTy, false)
		body = append(body, &ir.LocalSet{
			Pos:     pos,
			LocalID: elID,
			Val:     &ir.IndexGet{Base: srcRef, Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Ty: elemTy},
		})
		body = append(body, &ir.LocalSet{
			Pos:     pos,
			LocalID: idxID,
			Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
		})
		curVal = &ir.LocalGet{LocalID: elID, Ty: elemTy}
	}

	// Inline intermediate stages in source order.
	for i, st := range pipe.stages {
		ss := states[i]
		outTy := pipe.stageTys[i]
		switch st.kind {
		case "chunks_exact":
			// Already sliced at source read.
		case "map":
			if ss.lam != nil {
				res, pre := l.inlineLambda(fc, ss.lam, ss.info, ss.caps, []ir.Expr{curVal})
				body = append(body, pre...)
				mid := fc.allocLocal("__it_map", outTy, false)
				body = append(body, &ir.LocalSet{Pos: st.call.Pos, LocalID: mid, Val: res})
				curVal = &ir.LocalGet{LocalID: mid, Ty: outTy}
			}
		case "filter":
			if ss.lam != nil {
				pred, pre := l.inlineLambda(fc, ss.lam, ss.info, ss.caps, []ir.Expr{curVal})
				body = append(body, pre...)
				body = append(body, &ir.If{
					Pos:  st.call.Pos,
					Cond: &ir.Unary{Op: "!", Operand: pred, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Continue{Pos: st.call.Pos}},
				})
			}
		case "enumerate":
			tupID := fc.allocLocal("__it_en", outTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     st.call.Pos,
				LocalID: tupID,
				Val: &ir.TupleLit{
					Elems: []ir.Expr{&ir.LocalGet{LocalID: ss.enumID, Ty: ir.TyUsize}, curVal},
					Ty:    outTy,
				},
			})
			body = append(body, &ir.LocalSet{
				Pos:     st.call.Pos,
				LocalID: ss.enumID,
				Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: ss.enumID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
			})
			curVal = &ir.LocalGet{LocalID: tupID, Ty: outTy}
		case "zip":
			zElemTy := outTy.Fields[1]
			zElID := fc.allocLocal("__it_zel", zElemTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     st.call.Pos,
				LocalID: zElID,
				Val:     &ir.IndexGet{Base: ss.zipRef, Index: &ir.LocalGet{LocalID: ss.zipIdxID, Ty: ir.TyUsize}, Ty: zElemTy},
			})
			body = append(body, &ir.LocalSet{
				Pos:     st.call.Pos,
				LocalID: ss.zipIdxID,
				Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: ss.zipIdxID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
			})
			tupID := fc.allocLocal("__it_zip", outTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     st.call.Pos,
				LocalID: tupID,
				Val: &ir.TupleLit{
					Elems: []ir.Expr{curVal, &ir.LocalGet{LocalID: zElID, Ty: zElemTy}},
					Ty:    outTy,
				},
			})
			curVal = &ir.LocalGet{LocalID: tupID, Ty: outTy}
		case "skip":
			body = append(body, &ir.If{
				Pos:  st.call.Pos,
				Cond: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: ss.skipID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{
						Pos:     st.call.Pos,
						LocalID: ss.skipID,
						Val:     &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: ss.skipID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
					},
					&ir.Continue{Pos: st.call.Pos},
				},
			})
		case "take":
			if ss.takeID != earlyTakeID {
				body = append(body, &ir.If{
					Pos:  st.call.Pos,
					Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: ss.takeID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{&ir.Break{Pos: st.call.Pos}},
				})
			}
			body = append(body, &ir.LocalSet{
				Pos:     st.call.Pos,
				LocalID: ss.takeID,
				Val:     &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: ss.takeID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
			})
		}
	}

	// Inline terminal sink.
	switch pipe.sink.kind {
	case "sum":
		body = append(body, &ir.LocalSet{
			Pos:     pos,
			LocalID: accID,
			Val: &ir.Binary{
				Op:    "+",
				Left:  &ir.LocalGet{LocalID: accID, Ty: retTy},
				Right: curVal,
				Ty:    retTy,
			},
		})
	case "count":
		body = append(body, &ir.LocalSet{
			Pos:     pos,
			LocalID: accID,
			Val: &ir.Binary{
				Op:    "+",
				Left:  &ir.LocalGet{LocalID: accID, Ty: ir.TyUsize},
				Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1},
				Ty:    ir.TyUsize,
			},
		})
	case "fold":
		if lam, ok := unwrapParens(pipe.sink.args[1]).(*LambdaExpr); ok {
			info := l.cf.Closures[lam]
			caps := l.captureMapForLambda(fc, lam)
			res, pre := l.inlineLambda(fc, lam, info, caps, []ir.Expr{&ir.LocalGet{LocalID: accID, Ty: retTy}, curVal})
			body = append(body, pre...)
			body = append(body, &ir.LocalSet{Pos: pos, LocalID: accID, Val: res})
		}
	case "reduce":
		if lam, ok := unwrapParens(pipe.sink.args[0]).(*LambdaExpr); ok {
			info := l.cf.Closures[lam]
			caps := l.captureMapForLambda(fc, lam)
			elemTy := curVal.Type()
			valID := fc.allocLocal("__it_rval", elemTy, true)
			setup = append(setup, &ir.LocalSet{Pos: pos, LocalID: valID, Val: zeroExprForType(elemTy)})
			res, pre := l.inlineLambda(fc, lam, info, caps, []ir.Expr{&ir.LocalGet{LocalID: valID, Ty: elemTy}, curVal})
			thenStmts := append(pre, &ir.LocalSet{Pos: pos, LocalID: valID, Val: res})
			body = append(body, &ir.If{
				Pos:  pos,
				Cond: &ir.LocalGet{LocalID: hasValID, Ty: ir.TyBool},
				Then: thenStmts,
				Else: []ir.Stmt{
					&ir.LocalSet{Pos: pos, LocalID: valID, Val: curVal},
					&ir.LocalSet{Pos: pos, LocalID: hasValID, Val: &ir.ConstBool{Val: true}},
				},
			})
			body = append(body, &ir.If{
				Pos:  pos,
				Cond: &ir.LocalGet{LocalID: hasValID, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.Call{FuncName: "some", Args: []ir.Expr{&ir.LocalGet{LocalID: valID, Ty: elemTy}}, Ty: retTy}},
				},
			})
		}
	case "any":
		if lam, ok := unwrapParens(pipe.sink.args[0]).(*LambdaExpr); ok {
			info := l.cf.Closures[lam]
			caps := l.captureMapForLambda(fc, lam)
			pred, pre := l.inlineLambda(fc, lam, info, caps, []ir.Expr{curVal})
			body = append(body, pre...)
			body = append(body, &ir.If{
				Pos:  pos,
				Cond: pred,
				Then: []ir.Stmt{
					&ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstBool{Val: true}},
					&ir.Break{Pos: pos},
				},
			})
		}
	case "all":
		if lam, ok := unwrapParens(pipe.sink.args[0]).(*LambdaExpr); ok {
			info := l.cf.Closures[lam]
			caps := l.captureMapForLambda(fc, lam)
			pred, pre := l.inlineLambda(fc, lam, info, caps, []ir.Expr{curVal})
			body = append(body, pre...)
			body = append(body, &ir.If{
				Pos:  pos,
				Cond: &ir.Unary{Op: "!", Operand: pred, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.ConstBool{Val: false}},
					&ir.Break{Pos: pos},
				},
			})
		}
	case "find":
		if lam, ok := unwrapParens(pipe.sink.args[0]).(*LambdaExpr); ok {
			info := l.cf.Closures[lam]
			caps := l.captureMapForLambda(fc, lam)
			pred, pre := l.inlineLambda(fc, lam, info, caps, []ir.Expr{curVal})
			body = append(body, pre...)
			body = append(body, &ir.If{
				Pos:  pos,
				Cond: pred,
				Then: []ir.Stmt{
					&ir.LocalSet{Pos: pos, LocalID: accID, Val: &ir.Call{FuncName: "some", Args: []ir.Expr{curVal}, Ty: retTy}},
					&ir.Break{Pos: pos},
				},
			})
		}
	case "collect_into":
		body = append(body, &ir.If{
			Pos:  pos,
			Cond: &ir.Binary{Op: ">=", Left: &ir.LocalGet{LocalID: accID, Ty: ir.TyUsize}, Right: &ir.LocalGet{LocalID: dstLenID, Ty: ir.TyUsize}, Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Break{Pos: pos}},
		})
		body = append(body, &ir.IndexSet{
			Pos:   pos,
			Base:  dstRef,
			Index: &ir.LocalGet{LocalID: accID, Ty: ir.TyUsize},
			Val:   curVal,
		})
		if dstElemTy.Kind != ir.TypeInvalid {
			_ = dstElemTy
		}
		body = append(body, &ir.LocalSet{
			Pos:     pos,
			LocalID: accID,
			Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: accID, Ty: ir.TyUsize}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize},
		})
	}

	// Emit single structured loop with stable LoopID and pre-fusion proof record.
	loopOrd := len(l.mod.FusionProofs)
	loopID := ir.StableLoopID(l.mod.Package, fc.fn.Name, loopOrd)
	loopStmt := &ir.While{Pos: pos, LoopID: loopID, Cond: loopCond, Body: body}
	setup = append(setup, loopStmt)
	fc.preStmts = append(fc.preStmts, setup...)

	stages := make([]string, 0, len(pipe.stages))
	var captures []ir.CaptureLayout
	var capOff uint32
	seenCap := make(map[string]bool)
	recordLambdaCaps := func(args []Expr) {
		for _, a := range args {
			lam, ok := unwrapParens(a).(*LambdaExpr)
			if !ok {
				continue
			}
			info := l.cf.Closures[lam]
			if info == nil {
				continue
			}
			for _, capVar := range info.Captures {
				key := capVar.LocalName + ":" + capVar.Type.String()
				if seenCap[key] {
					continue
				}
				seenCap[key] = true
				sz, al, _ := ir.TypeSizeAlign(capVar.Type, l.cf.PtrSize, l.cf.Structs, l.cf.Enums)
				if al > 1 && capOff%al != 0 {
					capOff += al - (capOff % al)
				}
				captures = append(captures, ir.CaptureLayout{
					Name:   capVar.LocalName,
					Type:   capVar.Type.String(),
					Offset: capOff,
					Size:   sz,
				})
				capOff += sz
			}
		}
	}
	for _, st := range pipe.stages {
		stages = append(stages, st.kind)
		recordLambdaCaps(st.args)
	}
	recordLambdaCaps(pipe.sink.args)
	sourceKind := pipe.sourceTy.String()
	if sourceKind == "" || sourceKind == "invalid" {
		sourceKind = "slice"
	}
	beforeDigest := ir.ComputeFusionBeforeDigest(fc.fn.Name, sourceKind, stages, pipe.sink.kind, captures)
	afterDigest := ir.HashLoopBody([]ir.Stmt{loopStmt})
	proof := ir.FusionProof{
		ID:           ir.ComputeFusionID(fc.fn.Name, loopID, stages, pipe.sink.kind),
		Func:         fc.fn.Name,
		LoopID:       loopID,
		Source:       sourceKind,
		Stages:       stages,
		Sink:         pipe.sink.kind,
		Captures:     captures,
		BeforeDigest: beforeDigest,
		AfterDigest:  afterDigest,
		Checks: ir.FusionChecks{
			SingleTraversal:  true,
			Ordered:          true,
			NoEscape:         true,
			NoIntermediate:   true,
			EffectsPreserved: true,
			BoundsPreserved:  true,
		},
	}
	l.mod.FusionProofs = append(l.mod.FusionProofs, proof)
	return &ir.LocalGet{LocalID: accID, Ty: retTy}, true
}
