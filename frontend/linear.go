package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

type linearState uint8

const (
	linearLive linearState = iota
	linearMoved
)

type linearBinding struct {
	name     string
	typeName string
	pos      ir.Pos
	state    linearState
	hasDrop  bool
	tsEnum   string // non-empty when binding is a typestate @fsm linear handle
	tsState  string // current @fsm state name
	consumed bool   // moved out via return/call/assign
	reported bool   // avoid duplicate diagnostics for the same binding exit
}

type linearEnv struct {
	file          *File
	diags         []diag.Diagnostic
	linearTypes   map[string]bool
	dropMethods   map[string]*FnDecl
	fsmSpecs      map[string]*FSMSpec
	typestates    map[string]*typestateTypeInfo
	fnSigs        map[string]*FnDecl
	scopes        [][]linearBinding
	currentFn     string
	currentIsDrop bool
	inAtomicStep  bool
}

func (e *linearEnv) errf(pos ir.Pos, code, hint, format string, args ...any) {
	e.diags = append(e.diags, diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     pos.Line,
		Col:      pos.Col,
		Message:  fmt.Sprintf(format, args...),
		Hint:     hint,
	})
}

func linearHasAttr(attrs []Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

func baseTypeName(tr *TypeRef) (name string, isBorrow bool) {
	if tr == nil {
		return "", false
	}
	for tr != nil {
		switch tr.Kind {
		case "ref", "ptr":
			isBorrow = true
			tr = tr.Elem
		case "opt", "err", "err_union":
			return "", isBorrow
		case "generic":
			return tr.Name, isBorrow
		case "named":
			return tr.Name, isBorrow
		default:
			return tr.Name, isBorrow
		}
	}
	return "", isBorrow
}

func collectDropMethods(file *File) map[string]*FnDecl {
	out := make(map[string]*FnDecl)
	register := func(target string, fn *FnDecl) {
		if target == "" || fn == nil || fn.Name != "drop" {
			return
		}
		out[target] = fn
	}
	for _, fn := range file.Funcs {
		if fn.Name != "drop" {
			continue
		}
		if fn.Receiver != nil {
			base, _ := baseTypeName(fn.Receiver.TypeRef)
			register(base, fn)
		}
	}
	for _, imp := range file.Impls {
		if imp.Target == nil {
			continue
		}
		base, _ := baseTypeName(imp.Target)
		for _, m := range imp.Methods {
			if m.Name == "drop" {
				register(base, m)
			}
		}
	}
	return out
}

// CheckLinearAndCancelSafety validates general `linear` types (KD3101/KD3102),
// `@fsm` typestate linear handles (KD3103/KD3104), static `alt` cancellation
// safety (KD3105), and `@no_drop_alloc` / `@no_panic` destructors (KD3106).
func CheckLinearAndCancelSafety(file *File) []diag.Diagnostic {
	if file == nil {
		return nil
	}
	linearTypes := make(map[string]bool)
	for _, sd := range file.Structs {
		if sd.IsLinear {
			linearTypes[sd.Name] = true
		}
	}
	for _, ed := range file.Enums {
		if ed.IsLinear {
			linearTypes[ed.Name] = true
		}
	}
	fsmSpecs := collectFSMSpecsFromAST(file)
	typestates := collectTypestateTypes(file, linearTypes, fsmSpecs)
	dropMethods := collectDropMethods(file)

	fnSigs := make(map[string]*FnDecl, len(file.Funcs))
	for _, fn := range file.Funcs {
		key := fn.Name
		if fn.Receiver != nil {
			if base, _ := baseTypeName(fn.Receiver.TypeRef); base != "" {
				key = base + "__" + fn.Name
			}
		}
		fnSigs[key] = fn
	}
	for _, imp := range file.Impls {
		if imp.Target == nil {
			continue
		}
		base, _ := baseTypeName(imp.Target)
		for _, m := range imp.Methods {
			fnSigs[base+"__"+m.Name] = m
		}
	}

	env := &linearEnv{
		file:        file,
		linearTypes: linearTypes,
		dropMethods: dropMethods,
		fsmSpecs:    fsmSpecs,
		typestates:  typestates,
		fnSigs:      fnSigs,
	}

	// KD3106: check all drop methods regardless of whether they belong to a linear type.
	for _, fn := range dropMethods {
		env.checkDropSafety(fn)
	}

	// Check top-level functions and impl methods.
	for _, fn := range file.Funcs {
		if fn.Body == nil {
			continue
		}
		env.checkFn(fn, "")
	}
	for _, imp := range file.Impls {
		targetBase := ""
		if imp.Target != nil {
			targetBase, _ = baseTypeName(imp.Target)
		}
		for _, m := range imp.Methods {
			if m.Body == nil {
				continue
			}
			env.checkFn(m, targetBase)
		}
	}
	for _, vd := range file.Verifies {
		if vd.Body == nil {
			continue
		}
		env.scopes = nil
		env.currentFn = vd.Name
		env.currentIsDrop = false
		env.inAtomicStep = linearHasAttr(vd.Attrs, "atomic_step")
		env.pushScope()
		for _, p := range vd.Params {
			env.declareParam(p)
		}
		env.checkBlock(vd.Body, false)
		env.popScope(true)
	}
	return env.diags
}

func (e *linearEnv) checkDropSafety(fn *FnDecl) {
	if fn == nil || fn.Body == nil {
		return
	}
	var walkBlock func(*Block)
	var walkStmt func(Stmt)
	var walkExpr func(Expr)

	walkBlock = func(b *Block) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			walkStmt(s)
		}
		walkExpr(b.Tail)
	}
	walkStmt = func(s Stmt) {
		if s == nil {
			return
		}
		switch x := s.(type) {
		case *ArenaStmt:
			e.errf(x.Pos, "KD3106",
				"remove arena allocation from drop(); keep destructors non-allocating and panic-free",
				"drop method %q allocates an arena, violating @no_drop_alloc", fn.Name)
			walkBlock(x.Body)
		case *FailStmt:
			e.errf(x.Pos, "KD3106",
				"remove fail from drop(); surface fallible cleanup via an explicit consuming close(self) method",
				"drop method %q executes fail, violating @no_panic", fn.Name)
			walkExpr(x.Value)
		case *LetStmt:
			walkExpr(x.Value)
		case *ReturnStmt:
			walkExpr(x.Value)
		case *DeferStmt:
			walkBlock(x.Body)
			walkExpr(x.Expr)
		case *RforkStmt:
			walkExpr(x.Flags)
			walkBlock(x.Body)
		case *MountStmt:
			walkExpr(x.Source)
			walkExpr(x.Target)
			walkExpr(x.Flags)
		case *WhileStmt:
			walkExpr(x.Cond)
			walkBlock(x.Body)
		case *ForStmt:
			walkExpr(x.Start)
			walkExpr(x.End)
			walkExpr(x.Iter)
			walkBlock(x.Body)
		case *AssignStmt:
			walkExpr(x.Target)
			walkExpr(x.Value)
		case *SendStmt:
			walkExpr(x.Channel)
			walkExpr(x.Value)
		case *AltStmt:
			for _, arm := range x.Arms {
				walkExpr(arm.Channel)
				walkExpr(arm.Value)
				walkBlock(arm.Body)
			}
		case *ExprStmt:
			walkExpr(x.Expr)
		case *IfExpr:
			walkExpr(x)
		case *ParExpr:
			walkBlock(x.Body)
		case *MatchExpr:
			walkExpr(x)
		}
	}
	walkExpr = func(ex Expr) {
		if ex == nil {
			return
		}
		switch x := ex.(type) {
		case *TryExpr:
			e.errf(x.Pos, "KD3106",
				"remove '?' error propagation from drop(); handle fallible teardown in close(self)",
				"drop method %q propagates errors with '?', violating @no_panic", fn.Name)
			walkExpr(x.Operand)
		case *CallExpr:
			nm := exprCalleeName(x.Callee)
			if isForbiddenDropCall(nm) {
				e.errf(x.Pos, "KD3106",
					"keep drop() strictly non-allocating and panic-free; move fallible work to close(self)",
					"drop method %q calls %q, violating @no_drop_alloc / @no_panic", fn.Name, nm)
			}
			walkExpr(x.Callee)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *UnaryExpr:
			walkExpr(x.Operand)
		case *BinaryExpr:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *CastExpr:
			walkExpr(x.Value)
		case *FieldExpr:
			walkExpr(x.Target)
		case *IndexExpr:
			walkExpr(x.Target)
			walkExpr(x.Index)
		case *SliceExpr:
			walkExpr(x.Target)
			walkExpr(x.Start)
			walkExpr(x.End)
		case *RecvExpr:
			walkExpr(x.Channel)
		case *ChanExpr:
			walkExpr(x.Capacity)
		case *StructLitExpr:
			for _, fi := range x.Fields {
				walkExpr(fi.Value)
			}
		case *ArrayLitExpr:
			for _, el := range x.Elems {
				walkExpr(el)
			}
		case *ParenExpr:
			walkExpr(x.Inner)
		case *IfExpr:
			walkExpr(x.Cond)
			walkBlock(x.Then)
			walkStmt(x.Else)
		case *ParExpr:
			walkBlock(x.Body)
		case *MatchExpr:
			walkExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				walkExpr(arm.Guard)
				walkBlock(arm.Block)
				walkExpr(arm.Expr)
			}
		case *IntrinsicExpr:
			walkExpr(x.Arg)
		}
	}
	walkBlock(fn.Body)
}

func isForbiddenDropCall(name string) bool {
	if name == "" {
		return false
	}
	switch name {
	case "arena::alloc", "arena::alloc_bytes", "malloc", "calloc", "realloc", "alloc",
		"panic", "assert", "os::exit", "exit", "abort", "unreachable":
		return true
	}
	return strings.HasSuffix(name, ".unwrap") || strings.HasSuffix(name, ".expect") ||
		strings.HasPrefix(name, "arena::alloc")
}

func exprCalleeName(ex Expr) string {
	switch c := ex.(type) {
	case *ScopedIdentExpr:
		return c.FullName()
	case *IdentExpr:
		return c.Name
	case *FieldExpr:
		return exprCalleeName(c.Target) + "." + c.Field
	default:
		return ""
	}
}

func (e *linearEnv) checkFn(fn *FnDecl, _ string) {
	e.scopes = nil
	e.currentFn = fn.Name
	e.currentIsDrop = fn.Name == "drop"
	e.inAtomicStep = linearHasAttr(fn.Attrs, "atomic_step")
	e.pushScope()
	if fn.Receiver != nil {
		e.declareParam(*fn.Receiver)
	}
	for _, p := range fn.Params {
		e.declareParam(p)
	}
	e.checkBlock(fn.Body, false)
	e.popScope(true)
}

func (e *linearEnv) pushScope() {
	e.scopes = append(e.scopes, nil)
}

func (e *linearEnv) popScope(checkUnconsumed bool) {
	n := len(e.scopes) - 1
	scope := e.scopes[n]
	e.scopes = e.scopes[:n]
	if !checkUnconsumed {
		return
	}
	for i := range scope {
		b := &scope[i]
		e.checkBindingExit(b, b.pos)
	}
}

func (e *linearEnv) checkBindingExit(b *linearBinding, exitPos ir.Pos) {
	if b.state != linearLive || b.reported {
		return
	}
	if b.tsEnum != "" {
		spec := e.fsmSpecs[b.tsEnum]
		if spec != nil && b.tsState != "" && !spec.isTerminal(b.tsState) {
			b.reported = true
			e.errf(exitPos, "KD3104",
				fmt.Sprintf("transition %s to a terminal state (%s) before leaving scope", b.name, strings.Join(spec.Terminals, " | ")),
				"typestate handle %q (%s) dropped in non-terminal state %s::%s", b.name, b.typeName, b.tsEnum, b.tsState)
			return
		}
		if b.hasDrop {
			return
		}
	}
	if !b.hasDrop {
		b.reported = true
		e.errf(exitPos, "KD3101",
			fmt.Sprintf("consume %q on all paths or implement fn (self: &mut %s) drop()", b.name, b.typeName),
			"unconsumed linear value %q of type %s at scope exit", b.name, b.typeName)
	}
}

func (e *linearEnv) checkAllLiveAtExit(exitPos ir.Pos) {
	for i := len(e.scopes) - 1; i >= 0; i-- {
		for j := range e.scopes[i] {
			e.checkBindingExit(&e.scopes[i][j], exitPos)
		}
	}
}

func (e *linearEnv) declareParam(p ParamDecl) {
	base, isBorrow := baseTypeName(p.TypeRef)
	if isBorrow || !e.linearTypes[base] {
		return
	}
	tsEnum, tsState := e.initialTypestate(base, p.TypeRef)
	e.declareBinding(linearBinding{
		name:     p.Name,
		typeName: base,
		pos:      p.Pos,
		state:    linearLive,
		hasDrop:  e.dropMethods[base] != nil,
		tsEnum:   tsEnum,
		tsState:  tsState,
	})
}

func (e *linearEnv) declareBinding(b linearBinding) {
	if b.name == "" || b.name == "_" {
		return
	}
	top := len(e.scopes) - 1
	e.scopes[top] = append(e.scopes[top], b)
}

func (e *linearEnv) lookup(name string) *linearBinding {
	for i := len(e.scopes) - 1; i >= 0; i-- {
		for j := len(e.scopes[i]) - 1; j >= 0; j-- {
			if e.scopes[i][j].name == name {
				return &e.scopes[i][j]
			}
		}
	}
	return nil
}

func (e *linearEnv) snapshot() [][]linearBinding {
	cp := make([][]linearBinding, len(e.scopes))
	for i, s := range e.scopes {
		cs := make([]linearBinding, len(s))
		copy(cs, s)
		cp[i] = cs
	}
	return cp
}

func (e *linearEnv) restore(snap [][]linearBinding) {
	e.scopes = snap
}

func (e *linearEnv) initialTypestate(typeName string, tr *TypeRef) (tsEnum, tsState string) {
	ti := e.typestates[typeName]
	if ti == nil {
		return "", ""
	}
	if tr != nil && tr.Kind == "generic" && ti.stateParamIdx >= 0 && ti.stateParamIdx < len(tr.Args) {
		argName, _ := baseTypeName(tr.Args[ti.stateParamIdx])
		if argName != "" {
			return ti.fsmEnum, argName
		}
	}
	if spec := e.fsmSpecs[ti.fsmEnum]; spec != nil {
		return ti.fsmEnum, spec.Initial
	}
	return ti.fsmEnum, ""
}

// inferLinearExpr returns (typeName, tsEnum, tsState, ok) if ex yields an owned linear value.
func (e *linearEnv) inferLinearExpr(ex Expr) (typeName, tsEnum, tsState string, ok bool) {
	for ex != nil {
		if p, isP := ex.(*ParenExpr); isP {
			ex = p.Inner
			continue
		}
		break
	}
	switch x := ex.(type) {
	case *StructLitExpr:
		if e.linearTypes[x.TypeName] {
			en, st := e.initialTypestate(x.TypeName, nil)
			return x.TypeName, en, st, true
		}
	case *IdentExpr:
		if b := e.lookup(x.Name); b != nil {
			return b.typeName, b.tsEnum, b.tsState, true
		}
	case *CallExpr:
		// Check typestate transition method calls first: c.transition() / advance(c).
		if fe, isField := x.Callee.(*FieldExpr); isField {
			if recvID, isID := fe.Target.(*IdentExpr); isID {
				if b := e.lookup(recvID.Name); b != nil {
					if fn := e.fnSigs[b.typeName+"__"+fe.Field]; fn != nil && fn.RetType != nil {
						rt, isBorrow := baseTypeName(fn.RetType)
						if !isBorrow && e.linearTypes[rt] {
							en, st := e.initialTypestate(rt, fn.RetType)
							if en == "" && b.tsEnum != "" {
								en = b.tsEnum
							}
							if _, to, okEdge := extractTransitionAttr(fn.Attrs); okEdge {
								st = to
							}
							return rt, en, st, true
						}
					}
				}
			}
		}
		if nm := exprCalleeName(x.Callee); nm != "" {
			key := strings.ReplaceAll(nm, "::", "__")
			fn := e.fnSigs[key]
			if fn == nil {
				fn = e.fnSigs[nm]
			}
			if fn != nil && fn.RetType != nil {
				rt, isBorrow := baseTypeName(fn.RetType)
				if !isBorrow && e.linearTypes[rt] {
					en, st := e.initialTypestate(rt, fn.RetType)
					if _, to, okEdge := extractTransitionAttr(fn.Attrs); okEdge {
						st = to
					}
					return rt, en, st, true
				}
			}
		}
	}
	return "", "", "", false
}

func (e *linearEnv) useOrMoveBinding(id *IdentExpr, consume bool) {
	b := e.lookup(id.Name)
	if b == nil {
		return
	}
	if b.state == linearMoved {
		e.errf(id.Pos, "KD3102",
			fmt.Sprintf("use %q before moving it, or borrow it with &%s before the final consuming call", id.Name, id.Name),
			"use after move of linear value %q (%s)", id.Name, b.typeName)
		return
	}
	if consume {
		b.state = linearMoved
		b.consumed = true
	}
}

func (e *linearEnv) checkBlock(blk *Block, keepOpen bool) {
	if blk == nil {
		return
	}
	if !keepOpen {
		e.pushScope()
	}
	for _, s := range blk.Stmts {
		e.checkStmt(s)
	}
	if blk.Tail != nil {
		e.checkExpr(blk.Tail, true)
	}
	if !keepOpen {
		e.popScope(true)
	}
}

func (e *linearEnv) checkStmt(s Stmt) {
	if s == nil {
		return
	}
	switch x := s.(type) {
	case *LetStmt:
		// Check typestate transition edge before consuming source handle.
		e.checkCallTransition(x.Value)
		// Evaluating the RHS consumes any linear identifier moved directly into this binding.
		e.checkExpr(x.Value, true)
		var tyName, tsEnum, tsState string
		var isLin bool
		if x.TypeRef != nil {
			base, isBorrow := baseTypeName(x.TypeRef)
			if !isBorrow && e.linearTypes[base] {
				tyName = base
				tsEnum, tsState = e.initialTypestate(base, x.TypeRef)
				isLin = true
			}
		}
		if infTy, infEn, infSt, ok := e.inferLinearExpr(x.Value); ok {
			if !isLin {
				tyName = infTy
				isLin = true
			}
			if tsEnum == "" {
				tsEnum = infEn
			}
			if infSt != "" {
				tsState = infSt
			}
		}
		if isLin {
			e.declareBinding(linearBinding{
				name:     x.Name,
				typeName: tyName,
				pos:      x.Pos,
				state:    linearLive,
				hasDrop:  e.dropMethods[tyName] != nil,
				tsEnum:   tsEnum,
				tsState:  tsState,
			})
		}

	case *AssignStmt:
		e.checkCallTransition(x.Value)
		e.checkExpr(x.Value, true)
		if id, ok := x.Target.(*IdentExpr); ok {
			if b := e.lookup(id.Name); b != nil {
				if x.Op == "=" {
					// Overwriting a still-live linear handle without consuming/dropping leaks it.
					if b.state == linearLive {
						if b.tsEnum != "" {
							e.checkBindingExit(b, x.Pos)
						} else if !b.hasDrop {
							b.reported = true
							e.errf(x.Pos, "KD3101",
								fmt.Sprintf("consume %q before overwriting it or implement drop()", id.Name),
								"linear value %q (%s) overwritten without being consumed", id.Name, b.typeName)
						}
					}
					if _, infEn, infSt, okLin := e.inferLinearExpr(x.Value); okLin {
						b.state = linearLive
						b.reported = false
						if infEn != "" {
							b.tsEnum = infEn
						}
						if infSt != "" {
							b.tsState = infSt
						}
					}
					return
				}
				e.useOrMoveBinding(id, false)
				return
			}
		}
		e.checkExpr(x.Target, false)

	case *ReturnStmt:
		if x.Value != nil {
			e.checkCallTransition(x.Value)
			e.checkExpr(x.Value, true)
		}
		e.checkAllLiveAtExit(x.Pos)

	case *FailStmt:
		if x.Value != nil {
			e.checkExpr(x.Value, true)
		}
		e.checkAllLiveAtExit(x.Pos)

	case *DeferStmt:
		if x.ErrOnly {
			defer e.restore(e.snapshot())
		}
		e.checkBlock(x.Body, false)
		if x.Expr != nil {
			e.checkExpr(x.Expr, false)
		}

	case *ArenaStmt:
		e.checkExpr(x.Capacity, false)
		e.checkBlock(x.Body, false)

	case *RforkStmt:
		e.checkExpr(x.Flags, false)
		e.checkBlock(x.Body, false)

	case *MountStmt:
		e.checkExpr(x.Source, false)
		e.checkExpr(x.Target, false)
		e.checkExpr(x.Flags, false)

	case *WhileStmt:
		e.checkExpr(x.Cond, false)
		before := e.snapshot()
		e.checkBlock(x.Body, false)
		e.rejectLoopLinearMoves(before, x.Pos)

	case *ForStmt:
		e.checkExpr(x.Start, false)
		e.checkExpr(x.End, false)
		e.checkExpr(x.Iter, false)
		before := e.snapshot()
		e.checkBlock(x.Body, false)
		e.rejectLoopLinearMoves(before, x.Pos)

	case *SendStmt:
		e.checkExpr(x.Channel, false)
		e.checkExpr(x.Value, true)

	case *AltStmt:
		e.checkAltCancelSafety(x)
		for _, arm := range x.Arms {
			if arm.Channel != nil {
				e.checkExpr(arm.Channel, false)
			}
			if arm.Value != nil {
				e.checkExpr(arm.Value, true)
			}
			if arm.TimeoutDur != nil {
				e.checkExpr(arm.TimeoutDur, false)
			}
			e.checkBlock(arm.Body, false)
		}

	case *ExprStmt:
		e.checkCallTransition(x.Expr)
		e.checkExpr(x.Expr, false)

	case *IfExpr:
		e.checkIf(x)

	case *ParExpr:
		e.checkBlock(x.Body, false)

	case *MatchExpr:
		e.checkMatch(x)
	}
}

func (e *linearEnv) checkIf(x *IfExpr) {
	e.checkExpr(x.Cond, false)
	base := e.snapshot()
	e.checkBlock(x.Then, false)
	thenSnap := e.snapshot()
	var elseSnap [][]linearBinding
	if x.Else != nil {
		e.restore(base)
		e.checkStmt(x.Else)
		elseSnap = e.snapshot()
	} else {
		elseSnap = base
	}
	e.restore(e.mergeLinearSnapshots(x.Pos, base, [][][]linearBinding{thenSnap, elseSnap}))
}

func (e *linearEnv) checkMatch(x *MatchExpr) {
	e.checkExpr(x.Scrutinee, false)
	if len(x.Arms) == 0 {
		return
	}
	base := e.snapshot()
	snaps := make([][][]linearBinding, 0, len(x.Arms))
	for _, arm := range x.Arms {
		e.restore(base)
		if arm.Guard != nil {
			e.checkExpr(arm.Guard, false)
		}
		if arm.Block != nil {
			e.checkBlock(arm.Block, false)
		}
		if arm.Expr != nil {
			e.checkExpr(arm.Expr, true)
		}
		snaps = append(snaps, e.snapshot())
	}
	e.restore(e.mergeLinearSnapshots(x.Pos, base, snaps))
}

func (e *linearEnv) rejectLoopLinearMoves(before [][]linearBinding, pos ir.Pos) {
	for i := range before {
		if i >= len(e.scopes) {
			break
		}
		for j := range before[i] {
			if j >= len(e.scopes[i]) {
				break
			}
			if before[i][j].state == linearLive && e.scopes[i][j].state == linearMoved {
				if !e.scopes[i][j].reported {
					e.errf(pos, "KD3102",
						"borrow the linear binding with &T inside the loop or move it after the loop",
						"linear binding %q cannot be moved inside a loop body (would move more than once across iterations)",
						e.scopes[i][j].name)
				}
				e.scopes[i][j].state = linearMoved
				e.scopes[i][j].consumed = true
				e.scopes[i][j].reported = true
			}
		}
	}
}

func (e *linearEnv) mergeLinearSnapshots(pos ir.Pos, base [][]linearBinding, branches [][][]linearBinding) [][]linearBinding {
	merged := make([][]linearBinding, len(base))
	for i := range base {
		merged[i] = make([]linearBinding, len(base[i]))
		copy(merged[i], base[i])
		for j := range merged[i] {
			allMoved := true
			anyMoved := false
			anyReported := false
			for _, br := range branches {
				if i < len(br) && j < len(br[i]) {
					if br[i][j].state == linearMoved {
						anyMoved = true
					} else {
						allMoved = false
					}
					if br[i][j].reported {
						anyReported = true
					}
				} else {
					allMoved = false
				}
			}
			if allMoved {
				merged[i][j].state = linearMoved
				merged[i][j].consumed = true
			} else if anyMoved && base[i][j].state == linearLive {
				if !anyReported {
					e.errf(pos, "KD3101",
						"consume linear binding "+base[i][j].name+" on every branch, or borrow it instead",
						"partial move of linear binding %q across branches",
						base[i][j].name)
				}
				merged[i][j].state = linearMoved
				merged[i][j].consumed = true
				anyReported = true
			} else {
				merged[i][j].state = linearLive
			}
			merged[i][j].reported = anyReported
		}
	}
	return merged
}

func (e *linearEnv) checkExpr(ex Expr, consumeIdent bool) {
	if ex == nil {
		return
	}
	switch x := ex.(type) {
	case *IdentExpr:
		e.useOrMoveBinding(x, consumeIdent)
	case *UnaryExpr:
		if x.Op == "&" || x.Op == "&mut" {
			// Borrowing checks the binding wasn't already moved, without moving it.
			e.checkExpr(x.Operand, false)
			return
		}
		e.checkExpr(x.Operand, false)
	case *BinaryExpr:
		e.checkExpr(x.Left, false)
		e.checkExpr(x.Right, false)
	case *CastExpr:
		e.checkExpr(x.Value, false)
	case *CallExpr:
		e.checkCall(x)
	case *FieldExpr:
		e.checkExpr(x.Target, false)
	case *IndexExpr:
		e.checkExpr(x.Target, false)
		e.checkExpr(x.Index, false)
	case *SliceExpr:
		e.checkExpr(x.Target, false)
		e.checkExpr(x.Start, false)
		e.checkExpr(x.End, false)
	case *TryExpr:
		e.checkExpr(x.Operand, consumeIdent)
		// Early error return through `?` leaks any still-live linear binding without drop().
		e.checkAllLiveAtExit(x.Pos)
	case *RecvExpr:
		e.checkExpr(x.Channel, false)
	case *ChanExpr:
		e.checkExpr(x.Capacity, false)
	case *StructLitExpr:
		for _, fi := range x.Fields {
			e.checkExpr(fi.Value, true)
		}
	case *ArrayLitExpr:
		for _, el := range x.Elems {
			e.checkExpr(el, true)
		}
	case *ParenExpr:
		e.checkExpr(x.Inner, consumeIdent)
	case *IfExpr:
		e.checkIf(x)
	case *ParExpr:
		e.checkBlock(x.Body, false)
	case *MatchExpr:
		e.checkMatch(x)
	case *IntrinsicExpr:
		e.checkExpr(x.Arg, false)
	}
}

func (e *linearEnv) checkCall(call *CallExpr) {
	var sig *FnDecl
	if fe, isField := call.Callee.(*FieldExpr); isField {
		if recvID, ok := fe.Target.(*IdentExpr); ok {
			if b := e.lookup(recvID.Name); b != nil {
				sig = e.fnSigs[b.typeName+"__"+fe.Field]
				consumeRecv := true
				if sig != nil && sig.Receiver != nil {
					_, isBorrow := baseTypeName(sig.Receiver.TypeRef)
					consumeRecv = !isBorrow
				} else if sig == nil {
					// Unknown method: still check use-after-move, conservatively borrow.
					consumeRecv = false
				}
				e.useOrMoveBinding(recvID, consumeRecv)
			} else {
				e.checkExpr(fe.Target, false)
			}
		} else {
			e.checkExpr(fe.Target, false)
		}
	} else {
		nm := exprCalleeName(call.Callee)
		if nm != "" {
			sig = e.fnSigs[strings.ReplaceAll(nm, "::", "__")]
			if sig == nil {
				sig = e.fnSigs[nm]
			}
		}
		e.checkExpr(call.Callee, false)
	}

	for i, arg := range call.Args {
		consume := true
		if sig != nil && i < len(sig.Params) {
			if _, isBorrow := baseTypeName(sig.Params[i].TypeRef); isBorrow {
				consume = false
			}
		}
		e.checkExpr(arg, consume)
	}
}

// checkAltCancelSafety enforces KD3105: inside a racing `alt` block (multiple arms
// or timeout), mutating outer state or consuming an outer linear handle across a
// blocking op requires a `defer` rollback handler or `@atomic_step` on the enclosing fn.
func (e *linearEnv) checkAltCancelSafety(alt *AltStmt) {
	if e.inAtomicStep || alt == nil {
		return
	}
	hasTimeout := false
	for _, arm := range alt.Arms {
		if arm.IsTimeout {
			hasTimeout = true
			break
		}
	}
	if len(alt.Arms) < 2 && !hasTimeout {
		return
	}

	for _, arm := range alt.Arms {
		if arm.Body == nil {
			continue
		}
		armLocals := make(map[string]bool)
		if arm.Binding != "" {
			armLocals[arm.Binding] = true
		}
		hasDefer := false
		hasBlocking := arm.IsRecv || arm.IsSend || arm.IsTimeout
		var badOuterAssign *AssignStmt
		var badOuterLinear *IdentExpr

		var walkBlock func(*Block)
		var walkStmt func(Stmt)
		var walkExpr func(Expr)

		walkBlock = func(b *Block) {
			if b == nil {
				return
			}
			for _, s := range b.Stmts {
				walkStmt(s)
			}
			walkExpr(b.Tail)
		}
		walkStmt = func(s Stmt) {
			if s == nil {
				return
			}
			switch x := s.(type) {
			case *DeferStmt:
				hasDefer = hasDefer || !x.ErrOnly
				walkBlock(x.Body)
				walkExpr(x.Expr)
			case *LetStmt:
				walkExpr(x.Value)
				if x.Name != "" {
					armLocals[x.Name] = true
				}
			case *AssignStmt:
				if id, ok := x.Target.(*IdentExpr); ok && !armLocals[id.Name] {
					if badOuterAssign == nil {
						badOuterAssign = x
					}
				} else if fe, ok := x.Target.(*FieldExpr); ok {
					if rootID, okID := linearRootIdent(fe.Target); okID && !armLocals[rootID.Name] {
						if badOuterAssign == nil {
							badOuterAssign = x
						}
					}
				}
				walkExpr(x.Value)
			case *SendStmt:
				hasBlocking = true
				walkExpr(x.Channel)
				walkExpr(x.Value)
			case *ReturnStmt:
				walkExpr(x.Value)
			case *FailStmt:
				walkExpr(x.Value)
			case *WhileStmt:
				walkExpr(x.Cond)
				walkBlock(x.Body)
			case *ForStmt:
				walkExpr(x.Start)
				walkExpr(x.End)
				walkExpr(x.Iter)
				walkBlock(x.Body)
			case *ArenaStmt:
				walkExpr(x.Capacity)
				walkBlock(x.Body)
			case *RforkStmt:
				walkExpr(x.Flags)
				walkBlock(x.Body)
			case *AltStmt:
				for _, sub := range x.Arms {
					walkBlock(sub.Body)
				}
			case *ExprStmt:
				walkExpr(x.Expr)
			case *IfExpr:
				walkExpr(x)
			case *ParExpr:
				walkBlock(x.Body)
			case *MatchExpr:
				walkExpr(x)
			}
		}
		walkExpr = func(ex Expr) {
			if ex == nil {
				return
			}
			switch x := ex.(type) {
			case *RecvExpr:
				hasBlocking = true
				walkExpr(x.Channel)
			case *CallExpr:
				nm := exprCalleeName(x.Callee)
				if nm == "chan::send" || nm == "chan::recv" || nm == "timeout" {
					hasBlocking = true
				}
				for _, a := range x.Args {
					if id, ok := a.(*IdentExpr); ok && !armLocals[id.Name] && e.lookup(id.Name) != nil {
						if badOuterLinear == nil {
							badOuterLinear = id
						}
					}
					walkExpr(a)
				}
				walkExpr(x.Callee)
			case *UnaryExpr:
				walkExpr(x.Operand)
			case *BinaryExpr:
				walkExpr(x.Left)
				walkExpr(x.Right)
			case *CastExpr:
				walkExpr(x.Value)
			case *FieldExpr:
				walkExpr(x.Target)
			case *IndexExpr:
				walkExpr(x.Target)
				walkExpr(x.Index)
			case *SliceExpr:
				walkExpr(x.Target)
				walkExpr(x.Start)
				walkExpr(x.End)
			case *TryExpr:
				walkExpr(x.Operand)
			case *StructLitExpr:
				for _, fi := range x.Fields {
					walkExpr(fi.Value)
				}
			case *ArrayLitExpr:
				for _, el := range x.Elems {
					walkExpr(el)
				}
			case *ParenExpr:
				walkExpr(x.Inner)
			case *IfExpr:
				walkExpr(x.Cond)
				walkBlock(x.Then)
				walkStmt(x.Else)
			case *ParExpr:
				walkBlock(x.Body)
			case *MatchExpr:
				walkExpr(x.Scrutinee)
				for _, m := range x.Arms {
					walkExpr(m.Guard)
					walkBlock(m.Block)
					walkExpr(m.Expr)
				}
			case *IntrinsicExpr:
				walkExpr(x.Arg)
			}
		}

		walkBlock(arm.Body)
		if hasDefer || !hasBlocking {
			continue
		}
		if badOuterAssign != nil {
			e.errf(badOuterAssign.Pos, "KD3105",
				"add a defer rollback handler, keep mutations arm-local, or annotate the enclosing function @atomic_step",
				"cancellation-unsafe mutation of outer state inside alt arm of %q", e.currentFn)
		} else if badOuterLinear != nil {
			e.errf(badOuterLinear.Pos, "KD3105",
				"add a defer rollback handler or annotate the enclosing function @atomic_step before consuming linear handle in alt arm",
				"cancellation-unsafe consumption of linear handle %q inside alt arm of %q", badOuterLinear.Name, e.currentFn)
		}
	}
}

func linearRootIdent(ex Expr) (*IdentExpr, bool) {
	for ex != nil {
		switch x := ex.(type) {
		case *IdentExpr:
			return x, true
		case *FieldExpr:
			ex = x.Target
		case *IndexExpr:
			ex = x.Target
		case *ParenExpr:
			ex = x.Inner
		default:
			return nil, false
		}
	}
	return nil, false
}

// ── Deterministic LIFO Drop MIR Insertion Pass ────────────────────────────────

type dropTargetInfo struct {
	typeName string
	dropFn   string
	selfTy   ir.Type
	byRef    bool
}

// InsertLIFODrops inserts deterministic reverse-declaration-order calls to
// `<Type>__drop(&mut local)` (or `<Type>__drop(&local)` / `<Type>__drop(local)`)
// on scope exits, early returns, and breaks for live linear locals that define drop().
// Returns the total number of drop calls inserted.
func InsertLIFODrops(file *File, mod *ir.Module) int {
	if file == nil || mod == nil {
		return 0
	}
	linearTypes := make(map[string]bool)
	for _, sd := range file.Structs {
		if sd.IsLinear {
			linearTypes[sd.Name] = true
		}
	}
	for _, ed := range file.Enums {
		if ed.IsLinear {
			linearTypes[ed.Name] = true
		}
	}
	if len(linearTypes) == 0 {
		return 0
	}

	drops := make(map[string]dropTargetInfo)
	dropFnSet := make(map[string]bool)
	for _, fn := range mod.Funcs {
		idx := strings.LastIndex(fn.Name, "__drop")
		if idx <= 0 || idx+len("__drop") != len(fn.Name) {
			continue
		}
		tyName := fn.Name[:idx]
		if !linearTypes[tyName] {
			continue
		}
		info := dropTargetInfo{
			typeName: tyName,
			dropFn:   fn.Name,
		}
		if len(fn.Params) > 0 {
			info.selfTy = fn.Params[0].Type
			if info.selfTy.Kind == ir.TypeRef || info.selfTy.Kind == ir.TypePtr {
				info.byRef = true
			}
		}
		drops[tyName] = info
		dropFnSet[fn.Name] = true
	}
	if len(drops) == 0 {
		return 0
	}

	totalInserted := 0
	for _, fn := range mod.Funcs {
		if dropFnSet[fn.Name] || len(fn.Body) == 0 || irFuncHasAttr(fn, "lifo_drops_inserted") {
			continue
		}
		localTypes := make(map[int]ir.Type, len(fn.Params)+len(fn.Locals))
		for _, p := range fn.Params {
			localTypes[p.ID] = p.Type
		}
		for _, l := range fn.Locals {
			localTypes[l.ID] = l.Type
		}

		// Track parameter-by-value linear locals declared at function entry.
		var fnEntryLive []int
		for _, p := range fn.Params {
			if p.Type.Kind == ir.TypeRef || p.Type.Kind == ir.TypePtr {
				continue
			}
			if _, ok := drops[p.Type.Name]; ok {
				fnEntryLive = append(fnEntryLive, p.ID)
			}
		}

		ins := &lifoDropInserter{
			fn:         fn,
			drops:      drops,
			localTypes: localTypes,
			moved:      make(map[int]bool),
		}
		ins.scopes = append(ins.scopes, fnEntryLive)
		fn.Body = ins.rewriteBlock(fn.Body, false, true)
		ins.scopes = ins.scopes[:len(ins.scopes)-1]
		if ins.inserted > 0 {
			fn.Attrs = append(fn.Attrs, "lifo_drops_inserted")
		}
		totalInserted += ins.inserted
	}
	return totalInserted
}

func irFuncHasAttr(fn *ir.Func, name string) bool {
	for _, a := range fn.Attrs {
		if a == name {
			return true
		}
	}
	return false
}

type lifoDropInserter struct {
	fn         *ir.Func
	drops      map[string]dropTargetInfo
	localTypes map[int]ir.Type
	scopes     [][]int // stack of declared linear local IDs in declaration order
	moved      map[int]bool
	inserted   int
}

func (li *lifoDropInserter) nextLocalID() int {
	maxID := -1
	for _, p := range li.fn.Params {
		if p.ID > maxID {
			maxID = p.ID
		}
	}
	for _, l := range li.fn.Locals {
		if l.ID > maxID {
			maxID = l.ID
		}
	}
	return maxID + 1
}

func (li *lifoDropInserter) isTracked(id int) (dropTargetInfo, bool) {
	ty, ok := li.localTypes[id]
	if !ok || ty.Kind == ir.TypeRef || ty.Kind == ir.TypePtr {
		return dropTargetInfo{}, false
	}
	info, ok := li.drops[ty.Name]
	return info, ok
}

func (li *lifoDropInserter) makeDropCall(id int, pos ir.Pos) *ir.Eval {
	info, ok := li.isTracked(id)
	if !ok {
		return nil
	}
	ty := li.localTypes[id]
	var arg ir.Expr = &ir.LocalGet{LocalID: id, Ty: ty}
	if info.byRef {
		op := "&"
		if info.selfTy.Mutable {
			op = "&mut"
		}
		arg = &ir.Unary{Op: op, Operand: arg, Ty: info.selfTy}
	}
	li.inserted++
	return &ir.Eval{
		Pos: pos,
		Expr: &ir.Call{
			FuncName: info.dropFn,
			Args:     []ir.Expr{arg},
			Ty:       ir.TyVoid,
		},
	}
}

func (li *lifoDropInserter) emitDropsForSlice(ids []int, skipID int, pos ir.Pos) []ir.Stmt {
	var out []ir.Stmt
	for i := len(ids) - 1; i >= 0; i-- {
		id := ids[i]
		if id == skipID || li.moved[id] {
			continue
		}
		if d := li.makeDropCall(id, pos); d != nil {
			out = append(out, d)
		}
	}
	return out
}

func (li *lifoDropInserter) emitAllDrops(skipID int, pos ir.Pos) []ir.Stmt {
	var out []ir.Stmt
	for s := len(li.scopes) - 1; s >= 0; s-- {
		out = append(out, li.emitDropsForSlice(li.scopes[s], skipID, pos)...)
	}
	return out
}

func (li *lifoDropInserter) declareLocal(id int) {
	if _, ok := li.isTracked(id); !ok {
		return
	}
	top := len(li.scopes) - 1
	for _, existing := range li.scopes[top] {
		if existing == id {
			return
		}
	}
	li.scopes[top] = append(li.scopes[top], id)
}

func (li *lifoDropInserter) markMovedExpr(ex ir.Expr) {
	if lg, ok := ex.(*ir.LocalGet); ok {
		if _, tracked := li.isTracked(lg.LocalID); tracked {
			li.moved[lg.LocalID] = true
		}
	}
}

func isPureReturnConst(ex ir.Expr) bool {
	switch ex.(type) {
	case *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool, *ir.ConstStr, *ir.ConstBytes:
		return true
	default:
		return false
	}
}

func (li *lifoDropInserter) rewriteBlock(stmts []ir.Stmt, push bool, isFnRoot bool) []ir.Stmt {
	if push {
		li.scopes = append(li.scopes, nil)
	}
	var out []ir.Stmt
	terminated := false
	for _, s := range stmts {
		switch x := s.(type) {
		case *ir.LocalSet:
			li.markMovedExpr(x.Val)
			out = append(out, x)
			li.declareLocal(x.LocalID)
		case *ir.Return:
			skipID := -1
			if lg, ok := x.Val.(*ir.LocalGet); ok {
				if _, tracked := li.isTracked(lg.LocalID); tracked {
					skipID = lg.LocalID
				}
			}
			dropStmts := li.emitAllDrops(skipID, x.Pos)
			if len(dropStmts) > 0 && x.Val != nil && skipID < 0 && !isPureReturnConst(x.Val) && li.fn.Ret.Kind != ir.TypeVoid {
				// Evaluate return expression before running LIFO destructors so
				// drop() mutating fields cannot corrupt the returned value.
				tmpID := li.nextLocalID()
				li.fn.Locals = append(li.fn.Locals, ir.Local{
					ID:   tmpID,
					Name: fmt.Sprintf("__drop_ret_%d", tmpID),
					Type: li.fn.Ret,
				})
				li.localTypes[tmpID] = li.fn.Ret
				out = append(out, &ir.LocalSet{Pos: x.Pos, LocalID: tmpID, Val: x.Val})
				out = append(out, dropStmts...)
				out = append(out, &ir.Return{Pos: x.Pos, Val: &ir.LocalGet{LocalID: tmpID, Ty: li.fn.Ret}})
			} else {
				out = append(out, dropStmts...)
				out = append(out, x)
			}
			terminated = true
		case *ir.Break:
			top := li.scopes[len(li.scopes)-1]
			out = append(out, li.emitDropsForSlice(top, -1, x.Pos)...)
			out = append(out, x)
			terminated = true
		case *ir.If:
			saved := make(map[int]bool, len(li.moved))
			for k, v := range li.moved {
				saved[k] = v
			}
			x.Then = li.rewriteBlock(x.Then, true, false)
			thenMoved := li.moved
			li.moved = saved
			if len(x.Else) > 0 {
				x.Else = li.rewriteBlock(x.Else, true, false)
				for id := range thenMoved {
					if !li.moved[id] {
						delete(li.moved, id)
					}
				}
			} else {
				li.moved = saved
			}
			out = append(out, x)
		case *ir.While:
			x.Body = li.rewriteBlock(x.Body, true, false)
			out = append(out, x)
		case *ir.ForRange:
			x.Body = li.rewriteBlock(x.Body, true, false)
			out = append(out, x)
		case *ir.ArenaBlock:
			x.Body = li.rewriteBlock(x.Body, true, false)
			out = append(out, x)
		case *ir.RforkBlock:
			x.Body = li.rewriteBlock(x.Body, true, false)
			out = append(out, x)
		case *ir.Switch:
			for ci := range x.Cases {
				x.Cases[ci].Body = li.rewriteBlock(x.Cases[ci].Body, true, false)
			}
			if len(x.Default) > 0 {
				x.Default = li.rewriteBlock(x.Default, true, false)
			}
			out = append(out, x)
		default:
			out = append(out, x)
		}
	}
	if !terminated {
		if isFnRoot {
			out = append(out, li.emitAllDrops(-1, ir.Pos{})...)
		} else {
			top := li.scopes[len(li.scopes)-1]
			out = append(out, li.emitDropsForSlice(top, -1, ir.Pos{})...)
		}
	}
	if push {
		li.scopes = li.scopes[:len(li.scopes)-1]
	}
	return out
}
