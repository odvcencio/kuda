package frontend

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// Compile parses, type-checks, and lowers a Kuda source file to an *ir.Module.
func Compile(filename string, src []byte, opts ...CheckOption) (*ir.Module, []diag.Diagnostic, error) {
	file, diags, err := Parse(filename, src)
	if err != nil {
		return nil, diags, err
	}
	cf, checkDiags := Check(file, opts...)
	if len(checkDiags) > 0 {
		return nil, checkDiags, &DiagnosticError{Src: src, Diags: checkDiags}
	}
	mod, err := Lower(cf)
	if err != nil {
		return nil, nil, err
	}
	return mod, nil, nil
}

// CompileForTarget parses, checks, lowers, and applies target-aware DCE for target.
func CompileForTarget(filename string, src []byte, target ir.Target, onlyExports ...string) (*ir.Module, []diag.Diagnostic, error) {
	var opts []CheckOption
	if target == ir.TargetWasm32 {
		opts = append(opts, WithPtrSize(4))
	}
	file, diags, err := Parse(filename, src)
	if err != nil {
		return nil, diags, err
	}
	cf, checkDiags := Check(file, opts...)
	if len(checkDiags) > 0 {
		return nil, checkDiags, &DiagnosticError{Src: src, Diags: checkDiags}
	}
	mod, err := LowerForTarget(cf, target, onlyExports...)
	if err != nil {
		return nil, nil, err
	}
	return mod, nil, nil
}

// Lower lowers a checked AST into a frozen Typed MIR *ir.Module complete with
// two-tier span-independent SigDigest and BodyDigest SHA-256 hashes.
func Lower(cf *CheckedFile) (*ir.Module, error) {
	mod, err := lowerWithTarget(cf, 0)
	if err == nil {
		lowerTasks(cf, mod)
	}
	return mod, err
}

func lowerWithTarget(cf *CheckedFile, target ir.Target) (*ir.Module, error) {
	mod := ir.NewModule(cf.File.Package)
	mod.SourceFile = cf.File.Filename
	mod.Structs = append(mod.Structs, cf.StructOrder...)
	mod.Enums = append(mod.Enums, cf.EnumOrder...)
	mod.ErrorSets = append(mod.ErrorSets, cf.ErrorSetOrder...)
	mod.Caps = append(mod.Caps, cf.CapOrder...)
	mod.Consts = append(mod.Consts, cf.ConstOrder...)
	mod.Globals = append(mod.Globals, cf.GlobalOrder...)
	mod.Externs = append(mod.Externs, cf.ExternOrder...)

	l := &lowerer{cf: cf, mod: mod, target: target}

	for _, fn := range cf.File.Funcs {
		if fn.Body == nil || cf.isTemplate(fn) {
			continue
		}
		sigName := fn.Name
		if cf.FnMethodNames != nil {
			if m, ok := cf.FnMethodNames[fn]; ok && m != "" {
				sigName = m
			}
		}
		sig := cf.FnSigs[sigName]
		irFn := l.lowerFunc(sig, fn.Body)
		mod.Funcs = append(mod.Funcs, irFn)
	}

	for _, fn := range cf.MonoFuncs {
		if fn.Body == nil {
			continue
		}
		sigName := fn.Name
		if cf.FnMethodNames != nil {
			if m, ok := cf.FnMethodNames[fn]; ok && m != "" {
				sigName = m
			}
		}
		sig := cf.FnSigs[sigName]
		irFn := l.lowerFunc(sig, fn.Body)
		mod.Funcs = append(mod.Funcs, irFn)
	}

	l.synthesizeDeriveFuncs()
	l.synthesizeFSMFuncs()
	l.synthesizeCapFuncs()
	l.synthesizeCapInterfaces()
	if err := l.synthesizeGradFuncs(); err != nil {
		return nil, err
	}

	if len(cf.WireBitLayouts) > 0 {
		orig := cf.Phase15OrigFile
		if orig == nil {
			orig = cf.File
		}
		declsByName := make(map[string]*StructDecl, len(orig.Structs))
		for _, st := range orig.Structs {
			declsByName[st.Name] = st
		}
		for _, sd := range mod.Structs {
			layout, ok := cf.WireBitLayouts[sd.Name]
			if !ok {
				continue
			}
			ApplyWireBitLayout(sd, layout)
			validatorName := sd.Name + "__validate_view"
			if mod.FuncByName(validatorName) == nil {
				mod.Funcs = append(mod.Funcs, SynthesizeValidateViewMIR(declsByName[sd.Name], layout))
			}
		}
	}

	if orig := cf.Phase15OrigFile; orig != nil {
		InsertLIFODrops(orig, mod)
	} else {
		InsertLIFODrops(cf.File, mod)
	}

	for i, vd := range cf.File.Verifies {
		prefix := "__verify_"
		if vd.IsTest {
			prefix = "__test_"
		}
		fnName := fmt.Sprintf("%s%d_%s", prefix, i, sanitizeIdent(vd.Name))
		sig := cf.FnSigs[fnName]
		irFn := l.lowerFunc(sig, vd.Body)
		mod.Funcs = append(mod.Funcs, irFn)
		mod.Verifies = append(mod.Verifies, &ir.VerifySpec{
			Name:     vd.Name,
			FuncName: fnName,
			IsTest:   vd.IsTest,
			Params:   irFn.Params,
			Uses:     irFn.Uses,
			Seeds:    128,
			Pos:      vd.Pos,
		})
	}

	if err := l.linkNumeric(); err != nil {
		return nil, err
	}
	computeModuleDigests(mod)
	if l.hostErr != nil {
		return nil, l.hostErr
	}
	stripRealtimeTraces(mod)
	return mod, nil
}

// LowerForTarget lowers cf and specializes the resulting Module with DCE(target).
func LowerForTarget(cf *CheckedFile, target ir.Target, onlyExports ...string) (*ir.Module, error) {
	mod, err := lowerWithTarget(cf, target)
	if err != nil {
		return nil, err
	}
	mod = mod.DCE(target, onlyExports...)
	lowerTasks(cf, mod)
	return mod, nil
}

type lowerer struct {
	numeric map[string]string
	cf      *CheckedFile
	mod     *ir.Module
	target  ir.Target
	hostErr error
}

func (l *lowerer) failNonHost(fc *fnLowerCtx, pos ir.Pos, what string) {
	if fc != nil && fc.fn != nil && (fc.fn.IsVerify || fc.fn.IsTest) {
		return
	}
	if l.target == ir.TargetJS || l.target == ir.TargetWasm32 {
		if l.isHostInteropFile() {
			return
		}
	}
	if l.hostErr == nil {
		l.hostErr = fmt.Errorf("frontend/lower: %s:%d:%d: %s requires JS/WASM32 host interop target (refusing Host* fallback on native target)", pos.File, pos.Line, pos.Col, what)
	}
}

type fnLowerCtx struct {
	cf         *CheckedFile
	fn         *ir.Func
	scopes     []map[string]int
	nextID     int
	arenaDepth int
	ensures    []ContractCheck
	preStmts   []ir.Stmt
	closures   map[string]*closureBinding
	traceParam string
	isRealtime bool
}

func (fc *fnLowerCtx) pushScope() {
	fc.scopes = append(fc.scopes, make(map[string]int))
}

func (fc *fnLowerCtx) popScope() {
	fc.scopes = fc.scopes[:len(fc.scopes)-1]
}

func (fc *fnLowerCtx) lookup(name string) (int, bool) {
	for i := len(fc.scopes) - 1; i >= 0; i-- {
		if id, ok := fc.scopes[i][name]; ok {
			return id, true
		}
	}
	return -1, false
}

func (fc *fnLowerCtx) allocLocal(rawName string, ty ir.Type, mut bool) int {
	id := fc.nextID
	fc.nextID++
	loc := ir.Local{
		ID:         id,
		Name:       fmt.Sprintf("%s_%d", sanitizeIdent(rawName), id),
		RawName:    rawName,
		Type:       ty,
		Mutable:    mut,
		ArenaDepth: fc.arenaDepth,
	}
	fc.fn.Locals = append(fc.fn.Locals, loc)
	fc.scopes[len(fc.scopes)-1][rawName] = id
	return id
}

func (l *lowerer) lowerFunc(sig *FnSig, body *Block) *ir.Func {
	fn := &ir.Func{
		StepKey:     sig.stepKey,
		Spec:        sig.spec,
		Name:        sig.Name,
		ExportName:  sig.ExportName,
		Pub:         sig.Pub,
		Targets:     sig.Targets,
		Pos:         sig.Pos,
		EndPos:      sig.EndPos,
		Params:      append([]ir.Local(nil), sig.Params...),
		Ret:         sig.Ret,
		Uses:        append([]ir.UsesRow(nil), sig.Uses...),
		AssertFacts: append([]ir.AssertFact(nil), sig.AssertFacts...),
		Attrs:       append([]string(nil), sig.Attrs...),
		IsTest:      sig.IsTest,
		IsVerify:    sig.IsVerify,
	}

	fc := &fnLowerCtx{
		cf:     l.cf,
		fn:     fn,
		nextID: len(fn.Params),
	}
	for _, a := range sig.Attrs {
		if a == "realtime" || a == "realtime()" {
			fc.isRealtime = true
		} else if strings.HasPrefix(a, "trace(") && strings.HasSuffix(a, ")") {
			fc.traceParam = strings.TrimSuffix(strings.TrimPrefix(a, "trace("), ")")
		}
	}
	fc.pushScope()
	for _, p := range fn.Params {
		fc.scopes[0][p.RawName] = p.ID
	}

	var entry []ir.Stmt
	if contracts := l.cf.Contracts[sig.Name]; contracts != nil {
		fc.ensures = contracts.Ensures
		entry = l.emitContractAsserts(fc, contracts.Requires)
	}
	bodyStmts := l.lowerBlock(fc, body, sig.Ret.Kind != ir.TypeVoid)
	fn.Body = append(entry, bodyStmts...)
	if len(fc.ensures) > 0 && sig.Ret.Kind == ir.TypeVoid {
		endsWithRet := false
		if len(fn.Body) > 0 {
			_, endsWithRet = fn.Body[len(fn.Body)-1].(*ir.Return)
		}
		if !endsWithRet {
			fn.Body = append(fn.Body, l.emitContractAsserts(fc, fc.ensures)...)
		}
	}
	fn.SigDigest = computeFuncSigDigest(fn)
	fn.BodyDigest = computeFuncBodyDigest(fn)
	return fn
}

func (l *lowerer) lowerBlock(fc *fnLowerCtx, b *Block, implicitReturnTail bool) []ir.Stmt {
	if b == nil {
		return nil
	}
	fc.pushScope()
	defer fc.popScope()

	var out []ir.Stmt
	for _, st := range b.Stmts {
		out = append(out, l.lowerStmt(fc, st)...)
	}
	if b.Tail != nil {
		if implicitReturnTail {
			if me, ok := b.Tail.(*MatchExpr); ok {
				resID := fc.allocLocal("__match_val", fc.fn.Ret, true)
				outer := fc.preStmts
				fc.preStmts = nil
				sw := l.lowerMatchStmt(fc, me, resID)
				pre := fc.preStmts
				fc.preStmts = outer
				out = append(out, pre...)
				out = append(out, sw...)
				out = append(out, l.lowerReturnWithEnsures(fc, me.Pos, &ir.LocalGet{LocalID: resID, Ty: fc.fn.Ret})...)
			} else {
				outer := fc.preStmts
				fc.preStmts = nil
				ev := l.wrapResultReturn(fc, l.lowerExpr(fc, b.Tail))
				pre := fc.preStmts
				fc.preStmts = outer
				out = append(out, pre...)
				out = append(out, l.lowerReturnWithEnsures(fc, b.Tail.ExprPos(), ev)...)
			}
		} else {
			outer := fc.preStmts
			fc.preStmts = nil
			ev := l.lowerExpr(fc, b.Tail)
			pre := fc.preStmts
			fc.preStmts = outer
			out = append(out, pre...)
			out = append(out, &ir.Eval{Pos: b.Tail.ExprPos(), Expr: ev})
		}
	}
	return out
}

func (l *lowerer) lowerStmt(fc *fnLowerCtx, st Stmt) []ir.Stmt {
	outer := fc.preStmts
	fc.preStmts = nil
	body := l.lowerStmtInner(fc, st)
	pre := fc.preStmts
	fc.preStmts = outer
	if len(pre) > 0 {
		return append(pre, body...)
	}
	return body
}

func (l *lowerer) lowerStmtInner(fc *fnLowerCtx, st Stmt) []ir.Stmt {
	switch s := st.(type) {
	case *LetStmt:
		if s.Pattern != nil {
			return l.lowerLetTuple(fc, s)
		}
		if lam, ok := unwrapParens(s.Value).(*LambdaExpr); ok && s.TypeRef == nil {
			l.recordLocalClosure(fc, s.Name, lam)
			pre := fc.preStmts
			fc.preStmts = nil
			return pre
		}
		if _, isIter := l.cf.IterPending[s.Value]; isIter {
			return nil
		}
		if me, ok := s.Value.(*MatchExpr); ok {
			ty := l.cf.ExprTypes[me]
			if ty.Kind == ir.TypeInvalid {
				ty = ir.TyAny
			}
			if s.TypeRef != nil {
				if resolved := l.resolveTypeRef(s.TypeRef); resolved.Kind != ir.TypeInvalid {
					ty = resolved
				}
			}
			id := fc.allocLocal(s.Name, ty, s.Mutable || s.IsVar)
			return l.lowerMatchStmt(fc, me, id)
		}
		var val ir.Expr
		var ty ir.Type
		if s.Value == nil {
			if s.TypeRef != nil {
				ty = l.resolveTypeRef(s.TypeRef)
			} else {
				ty = ir.TyInvalid
			}
			val = zeroExprForType(ty)
		} else {
			val = l.lowerExpr(fc, s.Value)
			ty = val.Type()
			if s.TypeRef != nil {
				if resolved := l.resolveTypeRef(s.TypeRef); resolved.Kind != ir.TypeInvalid {
					ty = resolved
				}
			}
		}
		id := fc.allocLocal(s.Name, ty, s.Mutable || s.IsVar)
		return []ir.Stmt{&ir.LocalSet{Pos: s.Pos, LocalID: id, Val: val}}

	case *AssignStmt:
		target := unwrapParens(s.Target)
		if s.Op == "=" {
			if me, ok := s.Value.(*MatchExpr); ok {
				if tgt, ok := target.(*IdentExpr); ok {
					if id, ok := fc.lookup(tgt.Name); ok {
						return l.lowerMatchStmt(fc, me, id)
					}
				}
			}
		}
		if s.Op != "=" {
			op := strings.TrimSuffix(s.Op, "=")
			// Single-evaluation compound assign for indexed and field targets (`arr[f()] += 1`, `s.n += 1`).
			if ix, ok := target.(*IndexExpr); ok {
				base := l.lowerExpr(fc, ix.Target)
				idx := widenUnsignedIndex(l.lowerExpr(fc, ix.Index))
				var pre []ir.Stmt
				idxRef := idx
				if _, isConst := idx.(*ir.ConstInt); !isConst {
					if _, isLG := idx.(*ir.LocalGet); !isLG {
						idxID := fc.allocLocal("__ca_idx", ir.TyUsize, false)
						pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: idxID, Val: idx})
						idxRef = &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}
					}
				}
				baseRef := base
				if _, isLG := base.(*ir.LocalGet); !isLG {
					if _, isGG := base.(*ir.GlobalGet); !isGG && base.Type().Kind == ir.TypeSlice {
						bID := fc.allocLocal("__ca_base", base.Type(), true)
						pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: bID, Val: base})
						baseRef = &ir.LocalGet{LocalID: bID, Ty: base.Type()}
					}
				}
				elemTy := l.cf.ExprTypes[ix]
				if elemTy.Kind == ir.TypeInvalid && base.Type().Elem != nil {
					elemTy = *base.Type().Elem
				}
				rhs := l.lowerExpr(fc, s.Value)
				lhs := &ir.IndexGet{Base: baseRef, Index: idxRef, Ty: elemTy}
				if base.Type().Kind == ir.TypeAny {
					l.failNonHost(fc, s.Pos, "dynamic index assignment")
					lhsAny := &ir.HostGetIndex{Obj: baseRef, Index: idxRef, Ty: elemTy}
					if idExpr, ok := ix.Target.(*IdentExpr); ok {
						if lid, ok := fc.lookup(idExpr.Name); ok {
							return append(pre, &ir.HostSetIndex{Pos: s.Pos, ObjLocalID: lid, Index: idxRef, Val: &ir.Binary{Op: op, Left: lhsAny, Right: rhs, Ty: elemTy}})
						}
					}
				}
				return append(pre, &ir.IndexSet{Pos: s.Pos, Base: baseRef, Index: idxRef, Val: &ir.Binary{Op: op, Left: lhs, Right: rhs, Ty: elemTy}})
			}
			if fe, ok := target.(*FieldExpr); ok {
				var pre []ir.Stmt
				var baseRef ir.Expr
				if ix, ok := unwrapParens(fe.Target).(*IndexExpr); ok {
					arrBase := l.lowerExpr(fc, ix.Target)
					idx := widenUnsignedIndex(l.lowerExpr(fc, ix.Index))
					idxRef := idx
					if _, isConst := idx.(*ir.ConstInt); !isConst {
						if _, isLG := idx.(*ir.LocalGet); !isLG {
							idxID := fc.allocLocal("__ca_idx", ir.TyUsize, false)
							pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: idxID, Val: idx})
							idxRef = &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}
						}
					}
					arrRef := arrBase
					if _, isLG := arrBase.(*ir.LocalGet); !isLG {
						if _, isGG := arrBase.(*ir.GlobalGet); !isGG && arrBase.Type().Kind == ir.TypeSlice {
							bID := fc.allocLocal("__ca_base", arrBase.Type(), true)
							pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: bID, Val: arrBase})
							arrRef = &ir.LocalGet{LocalID: bID, Ty: arrBase.Type()}
						}
					}
					elemTy := l.cf.ExprTypes[ix]
					if elemTy.Kind == ir.TypeInvalid && arrBase.Type().Elem != nil {
						elemTy = *arrBase.Type().Elem
					}
					baseRef = &ir.IndexGet{Base: arrRef, Index: idxRef, Ty: elemTy}
				} else {
					rawBase := l.lowerExpr(fc, fe.Target)
					baseRef = rawBase
					if _, isLG := rawBase.(*ir.LocalGet); !isLG {
						if _, isGG := rawBase.(*ir.GlobalGet); !isGG && (rawBase.Type().Kind == ir.TypePtr || rawBase.Type().Kind == ir.TypeRef) {
							bID := fc.allocLocal("__ca_base", rawBase.Type(), true)
							pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: bID, Val: rawBase})
							baseRef = &ir.LocalGet{LocalID: bID, Ty: rawBase.Type()}
						}
					}
				}
				fieldTy := l.cf.ExprTypes[fe]
				if fieldTy.Kind == ir.TypeInvalid {
					bt := baseRef.Type()
					if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil {
						bt = *bt.Elem
					}
					if sd, ok := l.cf.Structs[bt.Name]; ok {
						if fl, ok := sd.ByName[fe.Field]; ok {
							fieldTy = fl.Type
						}
					}
				}
				rhs := l.lowerExpr(fc, s.Value)
				lhs := &ir.FieldGet{Base: baseRef, Field: fe.Field, Ty: fieldTy}
				if baseRef.Type().Kind == ir.TypeAny {
					l.failNonHost(fc, s.Pos, "dynamic field assignment `."+fe.Field+"`")
					if idExpr, ok := fe.Target.(*IdentExpr); ok {
						if lid, ok := fc.lookup(idExpr.Name); ok {
							return append(pre, &ir.HostSetProp{Pos: s.Pos, ObjLocalID: lid, Prop: fe.Field, Val: &ir.Binary{Op: op, Left: &ir.HostGetProp{Obj: baseRef, Prop: fe.Field, Ty: fieldTy}, Right: rhs, Ty: fieldTy}})
						}
					}
				}
				return append(pre, &ir.FieldSet{Pos: s.Pos, Base: baseRef, Field: fe.Field, Val: &ir.Binary{Op: op, Left: lhs, Right: rhs, Ty: fieldTy}})
			}
		}
		rhs := l.lowerExpr(fc, s.Value)
		if s.Op != "=" {
			lhs := l.lowerExpr(fc, target)
			rhs = &ir.Binary{
				Op:    strings.TrimSuffix(s.Op, "="),
				Left:  lhs,
				Right: rhs,
				Ty:    lhs.Type(),
			}
		}
		switch tgt := target.(type) {
		case *IdentExpr:
			if id, ok := fc.lookup(tgt.Name); ok {
				return []ir.Stmt{&ir.LocalSet{Pos: s.Pos, LocalID: id, Val: rhs}}
			}
			if g, ok := l.cf.Globals[tgt.Name]; ok {
				return []ir.Stmt{&ir.GlobalSet{Pos: s.Pos, GlobalID: g.ID, Val: rhs}}
			}
		case *FieldExpr:
			base := l.lowerExpr(fc, tgt.Target)
			if base.Type().Kind == ir.TypeAny {
				l.failNonHost(fc, s.Pos, "dynamic field assignment `."+tgt.Field+"`")
				if idExpr, ok := tgt.Target.(*IdentExpr); ok {
					if lid, ok := fc.lookup(idExpr.Name); ok {
						return []ir.Stmt{&ir.HostSetProp{Pos: s.Pos, ObjLocalID: lid, Prop: tgt.Field, Val: rhs}}
					}
				}
			}
			// If target is @at(Struct, addr).field, emit direct MemStore.
			if intr, ok := tgt.Target.(*IntrinsicExpr); ok && intr.Kind == "at" {
				if sd, ok := l.cf.Structs[intr.TypeName]; ok {
					if fl, ok := sd.ByName[tgt.Field]; ok {
						return []ir.Stmt{&ir.MemStore{
							Pos:    s.Pos,
							Kind:   fl.Type.EffectiveKind(),
							Addr:   l.lowerExpr(fc, intr.Arg),
							Offset: fl.Offset,
							Val:    rhs,
						}}
					}
				}
			}
			return []ir.Stmt{&ir.FieldSet{Pos: s.Pos, Base: base, Field: tgt.Field, Val: rhs}}
		case *IndexExpr:
			base := l.lowerExpr(fc, tgt.Target)
			idx := widenUnsignedIndex(l.lowerExpr(fc, tgt.Index))
			if base.Type().Kind == ir.TypeAny {
				l.failNonHost(fc, s.Pos, "dynamic index assignment")
				if idExpr, ok := tgt.Target.(*IdentExpr); ok {
					if lid, ok := fc.lookup(idExpr.Name); ok {
						return []ir.Stmt{&ir.HostSetIndex{Pos: s.Pos, ObjLocalID: lid, Index: idx, Val: rhs}}
					}
				}
			}
			return []ir.Stmt{&ir.IndexSet{Pos: s.Pos, Base: base, Index: idx, Val: rhs}}
		case *UnaryExpr:
			if tgt.Op == "*" {
				addr := l.lowerExpr(fc, tgt.Operand)
				if addrTy := addr.Type(); (addrTy.Kind == ir.TypeRef || addrTy.Kind == ir.TypePtr) && addrTy.Elem != nil {
					return []ir.Stmt{&ir.MemStore{
						Pos:    s.Pos,
						Kind:   addrTy.Elem.Kind,
						Addr:   addr,
						Offset: 0,
						Val:    rhs,
					}}
				}
			}
		}
		return []ir.Stmt{&ir.Eval{Pos: s.Pos, Expr: rhs}}

	case *ReturnStmt:
		if s.Value != nil {
			if me, ok := s.Value.(*MatchExpr); ok {
				resID := fc.allocLocal("__match_val", fc.fn.Ret, true)
				sw := l.lowerMatchStmt(fc, me, resID)
				return append(sw, l.lowerReturnWithEnsures(fc, s.Pos, &ir.LocalGet{LocalID: resID, Ty: fc.fn.Ret})...)
			}
			val := l.wrapResultReturn(fc, l.lowerExpr(fc, s.Value))
			return l.lowerReturnWithEnsures(fc, s.Pos, val)
		}
		if ir.IsTypedErrorResult(fc.fn.Ret) {
			return l.lowerReturnWithEnsures(fc, s.Pos, &ir.ResultMake{Ok: true, Member: 0, Ty: fc.fn.Ret})
		}
		return l.lowerReturnWithEnsures(fc, s.Pos, nil)

	case *FailStmt:
		val := l.lowerExpr(fc, s.Value)
		if ir.IsTypedErrorResult(fc.fn.Ret) {
			memberTag := uint32(1)
			if es := l.cf.ErrorSets[fc.fn.Ret.ErrType.Name]; es != nil {
				vt := val.Type()
				name := vt.String()
				if vt.Kind == ir.TypeEnum || vt.Kind == ir.TypeStruct {
					name = vt.Name
				} else if vt.IsInteger() {
					name = "Errno"
				}
				if tag, ok := es.MemberTag(name); ok {
					memberTag = tag
				}
			}
			return []ir.Stmt{&ir.Fail{Pos: s.Pos, Val: &ir.ResultMake{Ok: false, Member: memberTag, Value: val, Ty: fc.fn.Ret}}}
		}
		return []ir.Stmt{&ir.Fail{Pos: s.Pos, Val: val}}

	case *DeferStmt:
		var body []ir.Stmt
		if s.Body != nil {
			body = l.lowerBlock(fc, s.Body, false)
		} else if s.Expr != nil {
			expr := l.lowerExpr(fc, s.Expr)
			body = append(fc.preStmts, &ir.Eval{Pos: s.Pos, Expr: expr})
			fc.preStmts = nil
		}
		return []ir.Stmt{&ir.Defer{Pos: s.Pos, ErrOnly: s.ErrOnly, Body: body}}

	case *ArenaStmt:
		var capExpr ir.Expr
		if folded, ok := l.lowerConstExprIfFoldable(s.Capacity, ir.TyBytes); ok {
			capExpr = folded
		} else {
			capExpr = l.lowerExpr(fc, s.Capacity)
		}
		fc.arenaDepth++
		depth := fc.arenaDepth
		fc.pushScope()
		id := fc.allocLocal(s.Name, ir.TyArena, true)
		var body []ir.Stmt
		for _, sub := range s.Body.Stmts {
			body = append(body, l.lowerStmt(fc, sub)...)
		}
		if s.Body.Tail != nil {
			body = append(body, &ir.Eval{Pos: s.Body.Tail.ExprPos(), Expr: l.lowerExpr(fc, s.Body.Tail)})
		}
		fc.popScope()
		fc.arenaDepth--
		return []ir.Stmt{&ir.ArenaBlock{
			Pos:      s.Pos,
			LocalID:  id,
			Name:     s.Name,
			Capacity: capExpr,
			Depth:    depth,
			Body:     body,
		}}

	case *RforkStmt:
		return []ir.Stmt{&ir.RforkBlock{
			Pos:   s.Pos,
			Flags: l.lowerExpr(fc, s.Flags),
			Body:  l.lowerBlock(fc, s.Body, false),
		}}

	case *MountStmt:
		src := l.lowerExpr(fc, s.Source)
		tgt := l.lowerExpr(fc, s.Target)
		var fl ir.Expr
		if s.Flags != nil {
			fl = l.lowerExpr(fc, s.Flags)
		}
		if s.IsBind {
			return []ir.Stmt{&ir.BindStmt{Pos: s.Pos, Source: src, Target: tgt, Flags: fl}}
		}
		return []ir.Stmt{&ir.MountStmt{Pos: s.Pos, Source: src, Target: tgt, Flags: fl}}

	case *WhileStmt:
		cond, pre := l.operand(fc, s.Cond)
		body := l.lowerBlock(fc, s.Body, false)
		if len(pre) != 0 {
			// A continue must run the prerequisites again before the next test.
			pre = append(pre, &ir.If{Pos: s.Pos, Cond: &ir.Unary{Op: "!", Operand: cond, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Break{Pos: s.Pos}}})
			body = append(pre, body...)
			cond = &ir.ConstBool{Val: true}
		}
		return []ir.Stmt{&ir.While{Pos: s.Pos, Cond: cond, Body: body}}

	case *ForStmt:
		fc.pushScope()
		defer fc.popScope()
		if s.Pattern != nil {
			return l.lowerForTuple(fc, s)
		}
		if s.IsRange {
			bounds := l.operands(fc, s.Pos, nil, []Expr{s.Start, s.End}, nil)
			startExpr, endExpr := bounds[0], bounds[1]
			// Some targets use End directly in the loop condition. Freeze
			// observable bounds once, in order, before the body can change them.
			if fc.evaluation(endExpr) != 0 {
				startExpr = fc.snapshot(s.Pos, startExpr)
				endExpr = fc.snapshot(s.Pos, endExpr)
			}
			itemTy := ir.TyUsize
			if st := startExpr.Type(); st.IsInteger() {
				itemTy = st
			} else if et := endExpr.Type(); et.IsInteger() {
				itemTy = et
			}
			itemID := fc.allocLocal(s.Item, itemTy, false)
			body := l.lowerBlock(fc, s.Body, false)
			return []ir.Stmt{&ir.ForRange{
				Pos:       s.Pos,
				ItemID:    itemID,
				Start:     startExpr,
				End:       endExpr,
				Inclusive: s.Inclusive,
				Parallel:  s.IsPar,
				Body:      body,
			}}
		}
		// Element / indexed loop over []T, [N]T, or str (binds item: T = iter[idx]).
		iter := s.Iter
		if view := l.cf.iterationViews[s]; view != nil {
			iter = view
		}
		iterExpr := l.lowerExpr(fc, iter)
		iterTy := iterExpr.Type()
		var pre []ir.Stmt
		iterRef := iterExpr
		if iterTy.Kind == ir.TypeArray {
			// Avoid copying large arrays onto the stack when iterating an existing lvalue.
			switch iter.(type) {
			case *IdentExpr, *FieldExpr:
			default:
				tmpID := fc.allocLocal("__for_iter", iterTy, false)
				pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: iterExpr})
				iterRef = &ir.LocalGet{LocalID: tmpID, Ty: iterTy}
			}
		} else {
			tmpID := fc.allocLocal("__for_iter", iterTy, false)
			pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: iterExpr})
			iterRef = &ir.LocalGet{LocalID: tmpID, Ty: iterTy}
		}
		idxName := s.Index
		if idxName == "" {
			idxName = "__for_idx"
		}
		idxID := fc.allocLocal(idxName, ir.TyUsize, false)
		elemTy := ir.TyAny
		if iterTy.Kind == ir.TypeStr {
			elemTy = ir.TyU8
		} else if (iterTy.Kind == ir.TypeSlice || iterTy.Kind == ir.TypeArray) && iterTy.Elem != nil {
			elemTy = *iterTy.Elem
		}
		itemID := fc.allocLocal(s.Item, elemTy, false)
		body := []ir.Stmt{
			&ir.LocalSet{
				Pos:     s.Pos,
				LocalID: itemID,
				Val: &ir.IndexGet{
					Base:  iterRef,
					Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
					Ty:    elemTy,
				},
			},
		}
		body = append(body, l.lowerBlock(fc, s.Body, false)...)
		var endExpr ir.Expr
		if iterTy.Kind == ir.TypeArray {
			endExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(iterTy.ArrayLen)}
		} else {
			endExpr = &ir.SliceLen{Slice: iterRef}
		}
		return append(pre, &ir.ForRange{
			Pos:       s.Pos,
			ItemID:    idxID,
			Start:     &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
			End:       endExpr,
			Inclusive: false,
			Parallel:  s.IsPar,
			Body:      body,
		})

	case *GuardStmt:
		return []ir.Stmt{&ir.If{
			Pos:  s.Pos,
			Cond: &ir.Unary{Op: "!", Operand: l.lowerExpr(fc, s.Cond), Ty: ir.TyBool},
			Then: l.lowerBlock(fc, s.Else, false),
		}}

	case *AltStmt:
		ab := &ir.AltBlock{Pos: s.Pos}
		for _, arm := range s.Arms {
			fc.pushScope()
			ia := ir.AltArm{
				Pos:       arm.Pos,
				IsRecv:    arm.IsRecv,
				IsSend:    arm.IsSend,
				IsDefault: arm.IsDefault,
				BindID:    -1,
			}
			if arm.IsTimeout {
				ia.Channel = &ir.Call{
					FuncName: "timeout",
					IsExtern: false,
					Args:     []ir.Expr{l.lowerExpr(fc, arm.TimeoutDur)},
					Ty:       ir.TyDuration,
				}
			} else if arm.Channel != nil {
				ia.Channel = l.lowerExpr(fc, arm.Channel)
			}
			if arm.IsRecv && arm.Binding != "" && arm.Binding != "_" {
				et := ir.TyAny
				if ia.Channel != nil && ia.Channel.Type().Kind == ir.TypeChan && ia.Channel.Type().Elem != nil {
					et = *ia.Channel.Type().Elem
				}
				ia.BindID = fc.allocLocal(arm.Binding, et, false)
			}
			if arm.Value != nil {
				ia.SendVal = l.lowerExpr(fc, arm.Value)
			}
			ia.Body = l.lowerBlock(fc, arm.Body, false)
			fc.popScope()
			ab.Arms = append(ab.Arms, ia)
		}
		return []ir.Stmt{ab}

	case *IfExpr:
		thenBody := l.lowerBlock(fc, s.Then, false)
		var elseBody []ir.Stmt
		if s.Else != nil {
			switch el := s.Else.(type) {
			case *Block:
				elseBody = l.lowerBlock(fc, el, false)
			case *IfExpr:
				elseBody = l.lowerStmt(fc, el)
			}
		}
		return []ir.Stmt{&ir.If{Pos: s.Pos, Cond: l.lowerExpr(fc, s.Cond), Then: thenBody, Else: elseBody}}

	case *MatchExpr:
		return l.lowerMatchStmt(fc, s, -1)

	case *ParExpr:
		pb := &ir.ParBlock{Pos: s.Pos}
		if s.Body != nil {
			for _, sub := range s.Body.Stmts {
				if blk, ok := sub.(*Block); ok {
					pb.Branches = append(pb.Branches, l.lowerBlock(fc, blk, false))
				} else {
					pb.Branches = append(pb.Branches, l.lowerStmt(fc, sub))
				}
			}
		}
		return []ir.Stmt{pb}

	case *Block:
		return ir.ScopedBlock(s.Pos, l.lowerBlock(fc, s, false))

	case *SendStmt:
		return []ir.Stmt{&ir.SendStmt{
			Pos:     s.Pos,
			Channel: l.lowerExpr(fc, s.Channel),
			Val:     l.lowerExpr(fc, s.Value),
		}}

	case *BreakStmt:
		return []ir.Stmt{&ir.Break{Pos: s.Pos}}

	case *ContinueStmt:
		return []ir.Stmt{&ir.Continue{Pos: s.Pos}}

	case *ExprStmt:
		if call, ok := s.Expr.(*CallExpr); ok {
			if sc, ok := call.Callee.(*ScopedIdentExpr); ok && isPortableSimdScope(sc) && len(call.Args) == 4 {
				if sc.Name == "scatter" {
					args := l.operands(fc, call.Pos, nil, call.Args, nil)
					return []ir.Stmt{&ir.SimdStore{
						Pos:   s.Pos,
						Base:  args[0],
						Index: args[1],
						Value: args[2],
						Mask:  args[3],
					}}
				}
				if sc.Name == "store_masked" {
					args := l.operands(fc, call.Pos, nil, call.Args, nil)
					return []ir.Stmt{&ir.SimdStore{
						Pos:   s.Pos,
						Base:  args[0],
						Index: args[1],
						Value: args[2],
						Mask:  args[3],
					}}
				}
			}
		}
		return []ir.Stmt{&ir.Eval{Pos: s.Pos, Expr: l.lowerExpr(fc, s.Expr)}}
	}
	return nil
}

func (l *lowerer) lowerMatchStmt(fc *fnLowerCtx, me *MatchExpr, targetLocalID int) []ir.Stmt {
	scrut := l.lowerExpr(fc, me.Scrutinee)
	if ir.IsTypedErrorResult(scrut.Type()) {
		return l.lowerErrorResultMatchStmt(fc, me, scrut, targetLocalID)
	}
	enumName := scrut.Type().Name
	if override, ok := l.cf.MatchEnumTypes[me]; ok {
		enumName = override
	}
	var ed *ir.EnumDef
	if scrut.Type().Kind == ir.TypeEnum {
		ed = l.cf.Enums[enumName]
	}
	hasGuard := false
	for _, arm := range me.Arms {
		if arm.Guard != nil {
			hasGuard = true
			break
		}
	}
	// Bind a computed scrutinee once. A guard can inspect the tag
	// several times and payload bindings also need the original value.
	if hasGuard || (ed != nil && ed.HasPayload) {
		if _, local := scrut.(*ir.LocalGet); !local {
			id := fc.allocLocal("$match_input", scrut.Type(), false)
			fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: me.Pos, LocalID: id, Val: scrut})
			scrut = &ir.LocalGet{LocalID: id, Ty: scrut.Type()}
		}
	}
	tagScrut := scrut
	if ed != nil && ed.HasPayload {
		tagScrut = &ir.TagOf{Val: scrut, Ty: ir.Type{Kind: ed.Repr}}
	}
	if hasGuard {
		return l.lowerGuardedMatchStmt(fc, me, scrut, tagScrut, ed, enumName, targetLocalID)
	}

	sw := &ir.Switch{
		Pos:       me.Pos,
		Scrutinee: tagScrut,
	}
	for _, arm := range me.Arms {
		fc.pushScope()
		var body []ir.Stmt
		body = append(body, l.extractMatchBindings(fc, arm, scrut, ed)...)
		body = append(body, l.lowerMatchArmBody(fc, arm, targetLocalID)...)
		fc.popScope()

		tags, isDefault := l.patternTags(arm.Pattern, enumName)
		if isDefault {
			sw.Default = body
		} else {
			sw.Cases = append(sw.Cases, ir.SwitchCase{TagValues: tags, Body: body})
		}
	}
	if !ir.BreaksLoop([]ir.Stmt{sw}) {
		return []ir.Stmt{sw}
	}
	// Native switch statements in several target languages capture
	// break. Use the same tag comparisons as guarded matches here.
	id := fc.allocLocal("$match_tag", tagScrut.Type(), false)
	get := &ir.LocalGet{LocalID: id, Ty: tagScrut.Type()}
	arms := sw.Default
	for i := len(sw.Cases) - 1; i >= 0; i-- {
		arm := sw.Cases[i]
		if len(arm.TagValues) != 0 {
			arms = []ir.Stmt{&ir.If{Pos: me.Pos, Cond: matchTagCondition(get, arm.TagValues), Then: arm.Body, Else: arms}}
		}
	}
	return append([]ir.Stmt{&ir.LocalSet{Pos: me.Pos, LocalID: id, Val: tagScrut}}, arms...)
}

func (l *lowerer) extractMatchBindings(fc *fnLowerCtx, arm MatchArm, scrut ir.Expr, ed *ir.EnumDef) []ir.Stmt {
	var body []ir.Stmt
	if arm.Pattern.Kind == "variant" && len(arm.Pattern.Bindings) > 0 && ed != nil {
		if v, vok := ed.ByName[arm.Pattern.Variant]; vok {
			payOff := ed.PayloadOffset()
			vName := sanitizeIdent(v.Name)
			for idx, bname := range arm.Pattern.Bindings {
				field, ok := v.Binding(idx, bname)
				if bname == "_" || !ok {
					continue
				}
				bt, innerField, fOff := field.Type, sanitizeIdent(field.Name), field.Offset
				bid := fc.allocLocal(bname, bt, false)
				extract := &ir.FieldGet{
					Base: &ir.FieldGet{
						Base: &ir.FieldGet{
							Base:   scrut,
							Field:  "payload",
							Offset: payOff,
							Ty:     bt,
						},
						Field:  vName,
						Offset: 0,
						Ty:     bt,
					},
					Field:  innerField,
					Offset: fOff,
					Ty:     bt,
				}
				body = append(body, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: extract})
			}
		}
	}
	return body
}

func (l *lowerer) lowerMatchArmBody(fc *fnLowerCtx, arm MatchArm, targetLocalID int) []ir.Stmt {
	var body []ir.Stmt
	outer := fc.preStmts
	fc.preStmts = nil
	if arm.Block != nil {
		if targetLocalID >= 0 && arm.Block.Tail != nil {
			for _, sub := range arm.Block.Stmts {
				body = append(body, l.lowerStmt(fc, sub)...)
			}
			tailVal := l.lowerExpr(fc, arm.Block.Tail)
			body = append(body, fc.preStmts...)
			fc.preStmts = nil
			body = append(body, &ir.LocalSet{Pos: arm.Pos, LocalID: targetLocalID, Val: tailVal})
		} else {
			body = append(body, l.lowerBlock(fc, arm.Block, false)...)
		}
	} else if arm.Expr != nil {
		ev := l.lowerExpr(fc, arm.Expr)
		body = append(body, fc.preStmts...)
		fc.preStmts = nil
		if targetLocalID >= 0 {
			body = append(body, &ir.LocalSet{Pos: arm.Pos, LocalID: targetLocalID, Val: ev})
		} else {
			body = append(body, &ir.Eval{Pos: arm.Pos, Expr: ev})
		}
	}
	fc.preStmts = outer
	return body
}

func (l *lowerer) lowerGuardedMatchStmt(fc *fnLowerCtx, me *MatchExpr, scrut, tagScrut ir.Expr, ed *ir.EnumDef, enumName string, targetLocalID int) []ir.Stmt {
	doneID := fc.allocLocal("__match_done", ir.TyBool, true)
	stmts := []ir.Stmt{
		&ir.LocalSet{Pos: me.Pos, LocalID: doneID, Val: &ir.ConstBool{Val: false}},
	}
	for _, arm := range me.Arms {
		fc.pushScope()
		bindings := l.extractMatchBindings(fc, arm, scrut, ed)
		armBody := l.lowerMatchArmBody(fc, arm, targetLocalID)
		if !ir.BlockExits(armBody) {
			armBody = append(armBody, &ir.LocalSet{Pos: arm.Pos, LocalID: doneID, Val: &ir.ConstBool{Val: true}})
		}
		var inner []ir.Stmt
		inner = append(inner, bindings...)
		if arm.Guard != nil {
			outer := fc.preStmts
			fc.preStmts = nil
			gExpr := l.lowerExpr(fc, arm.Guard)
			inner = append(inner, fc.preStmts...)
			fc.preStmts = outer
			inner = append(inner, &ir.If{
				Pos:  arm.Pos,
				Cond: gExpr,
				Then: armBody,
			})
		} else {
			inner = append(inner, armBody...)
		}
		fc.popScope()

		cond := ir.Expr(&ir.Unary{Op: "!", Operand: &ir.LocalGet{LocalID: doneID, Ty: ir.TyBool}, Ty: ir.TyBool})
		tags, isDefault := l.patternTags(arm.Pattern, enumName)
		if !isDefault && len(tags) > 0 {
			tagCond := matchTagCondition(tagScrut, tags)
			cond = &ir.Binary{Op: "&&", Left: cond, Right: tagCond, Ty: ir.TyBool}
		}
		stmts = append(stmts, &ir.If{
			Pos:  arm.Pos,
			Cond: cond,
			Then: inner,
		})
	}
	return stmts
}

func matchTagCondition(tagScrut ir.Expr, tags []int64) ir.Expr {
	var tagCond ir.Expr
	for _, tv := range tags {
		eq := &ir.Binary{
			Op:    "==",
			Left:  tagScrut,
			Right: &ir.ConstInt{Ty: tagScrut.Type(), Val: uint64(tv)},
			Ty:    ir.TyBool,
		}
		if tagCond == nil {
			tagCond = eq
		} else {
			tagCond = &ir.Binary{Op: "||", Left: tagCond, Right: eq, Ty: ir.TyBool}
		}
	}
	return tagCond
}

func (l *lowerer) patternTags(pat MatchPattern, enumOverride string) ([]int64, bool) {
	switch pat.Kind {
	case "wildcard", "ident":
		return nil, true
	case "or":
		var out []int64
		for _, alt := range pat.Alts {
			t, def := l.patternTags(alt, enumOverride)
			if def {
				return nil, true
			}
			out = append(out, t...)
		}
		return out, false
	case "variant":
		if enumOverride != "" {
			if ed, ok := l.cf.Enums[enumOverride]; ok {
				if v, vok := ed.ByName[pat.Variant]; vok {
					return []int64{v.Discriminant}, false
				}
			}
		}
		if ed, ok := l.cf.Enums[pat.EnumName]; ok {
			if v, vok := ed.ByName[pat.Variant]; vok {
				return []int64{v.Discriminant}, false
			}
		}
		return []int64{0}, false
	case "lit":
		if il, ok := pat.Lit.(*IntLitExpr); ok {
			return []int64{int64(il.Val)}, false
		}
		if bl, ok := pat.Lit.(*BoolLitExpr); ok {
			if bl.Val {
				return []int64{1}, false
			}
			return []int64{0}, false
		}
	}
	return nil, true
}

func widenUnsignedIndex(idx ir.Expr) ir.Expr {
	switch idx.Type().Kind {
	case ir.TypeU8, ir.TypeU16, ir.TypeU32:
		return &ir.Cast{Src: idx, DstTy: ir.TyUsize}
	default:
		return idx
	}
}

func (l *lowerer) lowerExpr(fc *fnLowerCtx, e Expr) ir.Expr {
	if e == nil {
		return &ir.ConstInt{Ty: ir.TyVoid, Val: 0}
	}
	ty := l.cf.ExprTypes[e]
	if ty.Kind == ir.TypeInvalid {
		ty = ir.TyAny
	}

	switch ex := e.(type) {
	case *IntLitExpr:
		if ty.Is128Bit() {
			return &ir.ConstInt128{Ty: ty, Bits: ir.Uint128{Lo: ex.Val, Hi: ex.Hi}}
		}
		if ty.IsFloat() {
			if ex.Hi != 0 {
				return &ir.ConstFloat{Ty: ty, Val: ir.Uint128{Lo: ex.Val, Hi: ex.Hi}.Uint128ToFloat(ty)}
			}
			return &ir.ConstFloat{Ty: ty, Val: ir.FloatFromInt(ex.Val, false, ty)}
		}
		return &ir.ConstInt{Ty: ty, Val: ex.Val}
	case *FloatLitExpr:
		return &ir.ConstFloat{Ty: ty, Val: ex.valueAt(ty)}
	case *UnitLitExpr:
		return &ir.ConstInt{Ty: ex.Ty, Val: uint64(ex.Val)}
	case *BoolLitExpr:
		return &ir.ConstBool{Val: ex.Val}
	case *NullLitExpr:
		return &ir.ConstNull{Ty: ty}
	case *StringLitExpr:
		off := l.mod.AddData([]byte(ex.Val))
		if ex.IsBytes {
			return &ir.ConstBytes{Val: []byte(ex.Val), DataOff: off}
		}
		return &ir.ConstStr{Val: ex.Val, DataOff: off}
	case *IdentExpr:
		if id, ok := fc.lookup(ex.Name); ok {
			return &ir.LocalGet{LocalID: id, Ty: fc.fn.LocalByID(id).Type}
		}
		if cd, ok := l.cf.Consts[ex.Name]; ok {
			if cd.Type.IsFloat() {
				return &ir.ConstFloat{Ty: cd.Type, Val: cd.ValF64}
			}
			if cd.Type.Kind == ir.TypeStr {
				off := l.mod.AddData([]byte(cd.ValStr))
				return &ir.ConstStr{Val: cd.ValStr, DataOff: off}
			}
			if cd.Type.Is128Bit() {
				return &ir.ConstInt128{Ty: cd.Type, Bits: ir.Uint128{Lo: cd.ValU64, Hi: cd.ValU64Hi}}
			}
			return &ir.ConstInt{Ty: cd.Type, Val: cd.ValU64}
		}
		if gd, ok := l.cf.Globals[ex.Name]; ok {
			return &ir.GlobalGet{GlobalID: gd.ID, Ty: gd.Type}
		}
		return &ir.ConstInt{Ty: ty, Val: 0}
	case *ScopedIdentExpr:
		enumName := ex.Scope
		if override, ok := l.cf.EnumLitTypes[ex]; ok {
			enumName = override
		}
		if ed, ok := l.cf.Enums[enumName]; ok {
			if v, vok := ed.ByName[ex.Name]; vok {
				return &ir.MakeEnum{
					EnumName: ed.Name,
					Variant:  v.Name,
					Tag:      v.Discriminant,
					Ty:       ir.EnumType(ed.Name, ed.Repr),
				}
			}
		}
		return &ir.ConstInt{Ty: ty, Val: 0}
	case *DotEnumExpr:
		enumName := l.cf.DotEnumTypes[ex]
		if ed, ok := l.cf.Enums[enumName]; ok {
			if v, vok := ed.ByName[ex.Variant]; vok {
				return &ir.MakeEnum{
					EnumName: ed.Name,
					Variant:  v.Name,
					Tag:      v.Discriminant,
					Ty:       ir.EnumType(ed.Name, ed.Repr),
				}
			}
		}
		return &ir.ConstInt{Ty: ty, Val: 0}
	case *ParenExpr:
		return l.lowerExpr(fc, ex.Inner)
	case *UnaryExpr:
		if ex.Op == "-" {
			// Go constants have no negative zero. Preserve the sign through
			// constant folding and code generation with an explicit bit cast.
			if lit, ok := ex.Operand.(*FloatLitExpr); ok && lit.Val == 0 && ty.IsFloat() {
				bits, sign := ir.TyU64, uint64(1)<<63
				if ty.Kind == ir.TypeF32 {
					bits, sign = ir.TyU32, 1<<31
				}
				return &ir.MathUnary{Op: ty.String() + "_from_bits", Arg: &ir.ConstInt{Ty: bits, Val: sign}, Ty: ty}
			}
			if il, ok := ex.Operand.(*IntLitExpr); ok && (il.Suffix == "" || ty.IsSigned()) && ty.IsInteger() && !ty.IsUnit() && ty.Kind != ir.TypeEnum {
				if ty.Is128Bit() {
					return &ir.ConstInt128{Ty: ty, Bits: ir.Uint128{Lo: il.Val, Hi: il.Hi}.Neg()}
				}
				var v uint64
				if il.Val == uint64(1)<<63 {
					v = il.Val
				} else {
					v = uint64(-int64(il.Val))
				}
				return &ir.ConstInt{Ty: ty, Val: v}
			}
		}
		return &ir.Unary{Op: ex.Op, Operand: l.lowerExpr(fc, ex.Operand), Ty: ty}
	case *BinaryExpr:
		if ex.Op == "??" {
			left := l.lowerExpr(fc, ex.Left)
			right, pre := l.operand(fc, ex.Right)
			return fc.coalesce(ex.Pos, ty, left, right, pre)
		}
		left, right := l.binaryOperands(fc, ex)
		if right == nil {
			return left
		}
		// Pure-MIR content equality for []u8 == []u8 / []u8 != []u8 across all backends.
		if (ex.Op == "==" || ex.Op == "!=") &&
			left.Type().Kind == ir.TypeSlice && left.Type().Elem != nil && left.Type().Elem.Kind == ir.TypeU8 &&
			right.Type().Kind == ir.TypeSlice && right.Type().Elem != nil && right.Type().Elem.Kind == ir.TypeU8 {
			aID := fc.allocLocal("__beq_a", left.Type(), false)
			bID := fc.allocLocal("__beq_b", right.Type(), false)
			eqID := fc.allocLocal("__beq_res", ir.TyBool, true)
			iID := fc.allocLocal("__beq_i", ir.TyUsize, false)
			aRef := &ir.LocalGet{LocalID: aID, Ty: left.Type()}
			bRef := &ir.LocalGet{LocalID: bID, Ty: right.Type()}
			fc.preStmts = append(fc.preStmts,
				&ir.LocalSet{Pos: ex.Pos, LocalID: aID, Val: left},
				&ir.LocalSet{Pos: ex.Pos, LocalID: bID, Val: right},
				&ir.LocalSet{Pos: ex.Pos, LocalID: eqID, Val: &ir.ConstBool{Val: false}},
				&ir.If{
					Pos:  ex.Pos,
					Cond: &ir.Binary{Op: "==", Left: &ir.SliceLen{Slice: aRef}, Right: &ir.SliceLen{Slice: bRef}, Ty: ir.TyBool},
					Then: []ir.Stmt{
						&ir.LocalSet{Pos: ex.Pos, LocalID: eqID, Val: &ir.ConstBool{Val: true}},
						&ir.ForRange{
							Pos:    ex.Pos,
							ItemID: iID,
							Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
							End:    &ir.SliceLen{Slice: aRef},
							Body: []ir.Stmt{
								&ir.If{
									Pos: ex.Pos,
									Cond: &ir.Binary{
										Op:    "!=",
										Left:  &ir.IndexGet{Base: aRef, Index: &ir.LocalGet{LocalID: iID, Ty: ir.TyUsize}, Ty: ir.TyU8},
										Right: &ir.IndexGet{Base: bRef, Index: &ir.LocalGet{LocalID: iID, Ty: ir.TyUsize}, Ty: ir.TyU8},
										Ty:    ir.TyBool,
									},
									Then: []ir.Stmt{
										&ir.LocalSet{Pos: ex.Pos, LocalID: eqID, Val: &ir.ConstBool{Val: false}},
										&ir.Break{Pos: ex.Pos},
									},
								},
							},
						},
					},
				},
			)
			res := ir.Expr(&ir.LocalGet{LocalID: eqID, Ty: ir.TyBool})
			if ex.Op == "!=" {
				res = &ir.Unary{Op: "!", Operand: res, Ty: ir.TyBool}
			}
			return res
		}
		if left.Type().IsVector() && right.Type().IsVector() {
			switch ex.Op {
			case "+":
				return &ir.SimdOp{Op: "add", Args: []ir.Expr{left, right}, Ty: ty}
			case "-":
				return &ir.SimdOp{Op: "sub", Args: []ir.Expr{left, right}, Ty: ty}
			case "*":
				return &ir.SimdOp{Op: "mul", Args: []ir.Expr{left, right}, Ty: ty}
			case "/":
				return &ir.SimdOp{Op: "div", Args: []ir.Expr{left, right}, Ty: ty}
			case "==":
				return &ir.SimdOp{Op: "eq", Args: []ir.Expr{left, right}, Ty: ty}
			case "!=":
				return &ir.SimdOp{Op: "ne", Args: []ir.Expr{left, right}, Ty: ty}
			case "<":
				return &ir.SimdOp{Op: "lt", Args: []ir.Expr{left, right}, Ty: ty}
			case "<=":
				return &ir.SimdOp{Op: "le", Args: []ir.Expr{left, right}, Ty: ty}
			case ">":
				return &ir.SimdOp{Op: "gt", Args: []ir.Expr{left, right}, Ty: ty}
			case ">=":
				return &ir.SimdOp{Op: "ge", Args: []ir.Expr{left, right}, Ty: ty}
			}
		}
		if (left.Type().Kind == ir.TypeVec4f && right.Type().Kind == ir.TypeVec4f) ||
			(left.Type().Kind == ir.TypeVec4i && right.Type().Kind == ir.TypeVec4i) {
			switch ex.Op {
			case "+":
				return &ir.SimdOp{Op: "add", Args: []ir.Expr{left, right}, Ty: ty}
			case "-":
				return &ir.SimdOp{Op: "sub", Args: []ir.Expr{left, right}, Ty: ty}
			case "*":
				return &ir.SimdOp{Op: "mul", Args: []ir.Expr{left, right}, Ty: ty}
			case "/":
				return &ir.SimdOp{Op: "div", Args: []ir.Expr{left, right}, Ty: ty}
			}
		}
		if left.Type().Kind == ir.TypeMat4f && right.Type().Kind == ir.TypeVec4f && ex.Op == "*" {
			return &ir.SimdOp{Op: "mul", Args: []ir.Expr{left, right}, Ty: ir.TyVec4f}
		}
		return &ir.Binary{Op: ex.Op, Left: left, Right: right, Ty: ty}
	case *CastExpr:
		return &ir.Cast{Src: l.lowerExpr(fc, ex.Value), DstTy: ty}
	case *FieldExpr:
		if benchField(fc.fn.Params, fc.fn.Attrs, ex) == "N" {
			return &ir.LocalGet{LocalID: 0, Ty: ir.TyUsize}
		}
		// Lower `@at(Struct, addr).field` directly to MemLoad.
		if intr, ok := ex.Target.(*IntrinsicExpr); ok && intr.Kind == "at" {
			if sd, ok := l.cf.Structs[intr.TypeName]; ok {
				if fl, ok := sd.ByName[ex.Field]; ok {
					return &ir.MemLoad{
						Kind:   fl.Type.EffectiveKind(),
						Addr:   l.lowerExpr(fc, intr.Arg),
						Offset: fl.Offset,
						Ty:     fl.Type,
					}
				}
			}
		}
		base := l.lowerExpr(fc, ex.Target)
		if ex.Field == "len" {
			bt := base.Type()
			if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil && bt.Elem.Kind == ir.TypeArray {
				bt = *bt.Elem
				base = &ir.Unary{Op: "*", Operand: base, Ty: bt}
			}
			if bt.Kind == ir.TypeArray && bt.Elem != nil {
				n := &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(bt.ArrayLen)}
				switch base.(type) {
				case *ir.LocalGet, *ir.GlobalGet:
					return n
				}
				// Evaluate a computed base once, including any index checks.
				// A zero-copy view keeps those effects at the use site.
				return &ir.SliceLen{Slice: &ir.SliceSub{
					Slice: base, Start: &ir.ConstInt{Ty: ir.TyUsize}, End: n,
					Ty: ir.SliceOf(*bt.Elem, false),
				}}
			}
		}
		if (base.Type().Kind == ir.TypeSlice || base.Type().Kind == ir.TypeStr) && ex.Field == "len" {
			return &ir.SliceLen{Slice: base}
		}
		if (base.Type().Kind == ir.TypeSlice || base.Type().Kind == ir.TypeStr) && ex.Field == "ptr" {
			return &ir.SlicePtr{Slice: base, Ty: ty}
		}
		if base.Type().Kind == ir.TypeAny {
			l.failNonHost(fc, ex.Pos, "dynamic property access `."+ex.Field+"`")
			return &ir.HostGetProp{Obj: base, Prop: ex.Field, Ty: ty}
		}
		var off uint32
		bt := base.Type()
		if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil {
			bt = *bt.Elem
		}
		if bt.Kind == ir.TypeVec4f || bt.Kind == ir.TypeVec4i {
			switch ex.Field {
			case "x", "r":
				off = 0
			case "y", "g":
				off = 4
			case "z", "b":
				off = 8
			case "w", "a":
				off = 12
			}
		}
		if bt.Kind == ir.TypeStruct {
			if sd, ok := l.cf.Structs[bt.Name]; ok {
				if fl, ok := sd.ByName[ex.Field]; ok {
					off = fl.Offset
				}
			}
		}
		return fc.arrayValue(ex.Pos, &ir.FieldGet{Base: base, Field: ex.Field, Offset: off, Ty: ty})
	case *IndexExpr:
		base := l.lowerExpr(fc, ex.Target)
		index, pre := l.operand(fc, ex.Index)
		if len(pre) != 0 || fc.evaluation(index)&changes != 0 {
			want := base.Type()
			if want.Kind == ir.TypeArray && want.Elem != nil {
				want = ir.SliceOf(*want.Elem, false)
			}
			base = fc.beforeEffect(ex.Pos, base, want)
		}
		fc.preStmts = append(fc.preStmts, pre...)
		idx := widenUnsignedIndex(index)
		if base.Type().Kind == ir.TypeAny {
			l.failNonHost(fc, ex.Pos, "dynamic index access")
			return &ir.HostGetIndex{Obj: base, Index: idx, Ty: ty}
		}
		return &ir.IndexGet{Base: base, Index: idx, Ty: ty}
	case *SliceExpr:
		base := l.lowerExpr(fc, ex.Target)
		var bounds []Expr
		if ex.Start != nil {
			bounds = append(bounds, ex.Start)
		}
		if ex.End != nil {
			bounds = append(bounds, ex.End)
		}
		group := l.operands(fc, ex.Pos, base, bounds, []ir.Local{{Type: ty}})
		var start ir.Expr = &ir.ConstInt{Ty: ir.TyUsize}
		var end ir.Expr
		if ex.Start != nil {
			start = group[1]
		}
		if ex.End != nil {
			end = group[len(group)-1]
		}
		return &ir.SliceSub{Slice: group[0], Start: start, End: end, Ty: ty}
	case *TryExpr:
		opExpr := ex.Operand
		var traceText string
		hasTrace := false
		if ce, ok := opExpr.(*CallExpr); ok {
			if fe, fok := ce.Callee.(*FieldExpr); fok && fe.Field == "context" && len(ce.Args) == 1 {
				if lit, lok := ce.Args[0].(*StringLitExpr); lok {
					opExpr = fe.Target
					if !fc.isRealtime && fc.traceParam != "" {
						traceText = lit.Val
						hasTrace = true
					}
				}
			}
		}
		op := l.lowerExpr(fc, opExpr)
		tagMap := l.computeTagMap(op.Type(), fc.fn.Ret)
		tr := &ir.TryExpr{Operand: op, Ty: ty, TagMap: tagMap}
		if hasTrace {
			if tid, ok := fc.lookup(fc.traceParam); ok {
				off := l.mod.AddData([]byte(traceText))
				tr.TraceBuf = &ir.LocalGet{LocalID: tid, Ty: ir.RefOf(ir.StructType("ErrorTrace"), true)}
				tr.TraceTextOff = off
				tr.TraceTextLen = uint32(len(traceText))
				tr.TraceText = traceText
			}
		}
		return fc.arrayValue(ex.Pos, tr)
	case *RecvExpr:
		return &ir.RecvExpr{Channel: l.lowerExpr(fc, ex.Channel), Ty: ty}
	case *ChanExpr:
		var capExpr ir.Expr
		if ex.Capacity != nil {
			capExpr = l.lowerExpr(fc, ex.Capacity)
		} else {
			capExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: 0}
		}
		return &ir.ChanMake{Cap: capExpr, Ty: ty}
	case *StructLitExpr:
		if info, ok := l.cf.EnumStructLits[ex]; ok && info != nil {
			byName := make(map[string]Expr, len(ex.Fields))
			for _, f := range ex.Fields {
				byName[f.Name] = f.Value
			}
			values := make([]Expr, len(info.Fields))
			for i, fname := range info.Fields {
				values[i] = byName[fname]
			}
			return &ir.MakeEnum{
				EnumName: info.EnumName,
				Variant:  info.Variant,
				Tag:      info.Tag,
				Payload:  l.operands(fc, ex.Pos, nil, values, nil),
				Ty:       info.Ty,
			}
		}
		sName := ex.TypeName
		if override, ok := l.cf.StructLitTypes[ex]; ok {
			sName = override
		}
		sl := &ir.StructLit{StructName: sName, Ty: ir.StructType(sName)}
		values := make([]Expr, len(ex.Fields))
		for i, f := range ex.Fields {
			values[i] = f.Value
		}
		for i, v := range l.operands(fc, ex.Pos, nil, values, nil) {
			sl.Fields = append(sl.Fields, ir.StructLitField{Name: ex.Fields[i].Name, Val: v})
		}
		return sl
	case *ArrayLitExpr:
		return &ir.ArrayLit{Ty: ty, Elems: l.operands(fc, ex.Pos, nil, ex.Elems, nil)}
	case *TupleExpr:
		return &ir.TupleLit{Ty: ty, Elems: l.operands(fc, ex.Pos, nil, ex.Elems, nil)}
	case *LambdaExpr:
		// Transient closure nodes are always inlined at call sites or fused into iterator loops.
		return &ir.ConstInt{Ty: ir.TyVoid, Val: 0}
	case *CallExpr:
		return fc.arrayValue(ex.Pos, l.lowerCallExpr(fc, ex, ty))
	case *IntrinsicExpr:
		switch ex.Kind {
		case "sizeof":
			resolved := l.resolveTypeRef(ex.TypeRef)
			sz, _, _ := ir.TypeSizeAlign(resolved, l.cf.PtrSize, l.cf.Structs, l.cf.Enums)
			return &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(sz)}
		case "offsetof":
			var off uint32
			if sd, ok := l.cf.Structs[ex.TypeName]; ok {
				if fl, ok := sd.ByName[ex.Field]; ok {
					off = fl.Offset
				}
			}
			return &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(off)}
		case "bytes":
			off := l.mod.AddData([]byte(ex.StrVal))
			return &ir.ConstBytes{Val: []byte(ex.StrVal), DataOff: off}
		case "mdpp":
			rendered, rerr := RenderMDPP([]byte(ex.StrVal), MDPPRenderOptions{
				HeadingIDs:    true,
				HighlightCode: true,
			})
			if rerr != nil {
				if l.hostErr == nil {
					l.hostErr = fmt.Errorf("line %d:%d: @mdpp: %w", ex.Pos.Line, ex.Pos.Col, rerr)
				}
				return &ir.ConstBytes{}
			}
			raw := []byte(rendered)
			off := l.mod.AddData(raw)
			return &ir.ConstBytes{Val: raw, DataOff: off}
		case "mdpp_file":
			baseFile := ex.SourceFile
			if baseFile == "" && l.cf != nil && l.cf.File != nil {
				baseFile = l.cf.File.Filename
			}
			raw, rerr := RenderMDPPFile(baseFile, ex.StrVal, MDPPRenderOptions{
				HeadingIDs:    true,
				HighlightCode: true,
			})
			if rerr != nil {
				if l.hostErr == nil {
					l.hostErr = fmt.Errorf("line %d:%d: @mdpp_file: %w", ex.Pos.Line, ex.Pos.Col, rerr)
				}
				return &ir.ConstBytes{}
			}
			off := l.mod.AddData(raw)
			return &ir.ConstBytes{Val: raw, DataOff: off}
		case "embed_bytes":
			baseFile := ex.SourceFile
			if baseFile == "" && l.cf != nil && l.cf.File != nil {
				baseFile = l.cf.File.Filename
			}
			raw, rerr := ReadEmbedFile(baseFile, ex.StrVal)
			if rerr != nil {
				if l.hostErr == nil {
					l.hostErr = fmt.Errorf("line %d:%d: @embed_bytes: %w", ex.Pos.Line, ex.Pos.Col, rerr)
				}
				return &ir.ConstBytes{}
			}
			off := l.mod.AddData(raw)
			return &ir.ConstBytes{Val: raw, DataOff: off}
		case "embed_str":
			baseFile := ex.SourceFile
			if baseFile == "" && l.cf != nil && l.cf.File != nil {
				baseFile = l.cf.File.Filename
			}
			raw, rerr := ReadEmbedFile(baseFile, ex.StrVal)
			if rerr != nil {
				if l.hostErr == nil {
					l.hostErr = fmt.Errorf("line %d:%d: @embed_str: %w", ex.Pos.Line, ex.Pos.Col, rerr)
				}
				return &ir.ConstStr{}
			}
			off := l.mod.AddData(raw)
			return &ir.ConstStr{Val: string(raw), DataOff: off}
		case "at":
			return &ir.Cast{Src: l.lowerExpr(fc, ex.Arg), DstTy: ty}
		}
	case *MatchExpr:
		tmpID := fc.allocLocal("__match_val", ty, true)
		outer := fc.preStmts
		fc.preStmts = nil
		stmts := l.lowerMatchStmt(fc, ex, tmpID)
		nestedPre := fc.preStmts
		fc.preStmts = outer
		fc.preStmts = append(fc.preStmts, nestedPre...)
		fc.preStmts = append(fc.preStmts, stmts...)
		return &ir.LocalGet{LocalID: tmpID, Ty: ty}
	case *IfExpr:
		tmpID := fc.allocLocal("__if_val", ty, true)
		cond := l.lowerExpr(fc, ex.Cond)
		thenStmts := l.lowerValueBlock(fc, ex.Then, tmpID)
		var elseStmts []ir.Stmt
		switch el := ex.Else.(type) {
		case *Block:
			elseStmts = l.lowerValueBlock(fc, el, tmpID)
		case *IfExpr:
			outer := fc.preStmts
			fc.preStmts = nil
			ev := l.lowerExpr(fc, el)
			elseStmts = append(elseStmts, fc.preStmts...)
			fc.preStmts = outer
			elseStmts = append(elseStmts, &ir.LocalSet{Pos: el.Pos, LocalID: tmpID, Val: ev})
		}
		fc.preStmts = append(fc.preStmts, &ir.If{
			Pos:  ex.Pos,
			Cond: cond,
			Then: thenStmts,
			Else: elseStmts,
		})
		return &ir.LocalGet{LocalID: tmpID, Ty: ty}
	}
	return &ir.ConstInt{Ty: ty, Val: 0}
}

func (l *lowerer) lowerValueBlock(fc *fnLowerCtx, b *Block, targetLocalID int) []ir.Stmt {
	if b == nil {
		return nil
	}
	fc.pushScope()
	defer fc.popScope()
	outer := fc.preStmts
	fc.preStmts = nil
	var out []ir.Stmt
	for _, sub := range b.Stmts {
		out = append(out, l.lowerStmt(fc, sub)...)
	}
	if b.Tail != nil {
		ev := l.lowerExpr(fc, b.Tail)
		out = append(out, fc.preStmts...)
		fc.preStmts = nil
		out = append(out, &ir.LocalSet{Pos: b.Tail.ExprPos(), LocalID: targetLocalID, Val: ev})
	}
	fc.preStmts = outer
	return out
}

func (l *lowerer) lowerCallExpr(fc *fnLowerCtx, ex *CallExpr, ty ir.Type) ir.Expr {
	if res, ok := l.lowerLocalClosureCall(fc, ex); ok {
		return res
	}
	if res, ok := l.lowerIterPipeline(fc, ex); ok {
		return res
	}
	if res, ok := l.lowerCapCall(fc, ex, ty); ok {
		return res
	}
	if ic, ok := l.cf.InterpCalls[ex]; ok {
		off := l.mod.AddData([]byte(ic.Format))
		args := make([]ir.Expr, 1+len(ic.Args))
		args[0] = &ir.ConstStr{Val: ic.Format, DataOff: off}
		copy(args[1:], l.operands(fc, ex.Pos, nil, ic.Args, nil))
		if id, ok := ex.Callee.(*IdentExpr); ok {
			return &ir.Call{FuncName: id.Name, Args: args, Ty: ty}
		}
		if sc, ok := ex.Callee.(*ScopedIdentExpr); ok {
			return &ir.Call{FuncName: sc.FullName(), Args: args, Ty: ty}
		}
	}
	var obj ir.Expr
	if fe, ok := ex.Callee.(*FieldExpr); ok {
		obj = l.lowerExpr(fc, fe.Target)
		if fe.Field == "context" && obj.Type().Kind == ir.TypeResult && len(ex.Args) == 1 {
			if fc.isRealtime || fc.traceParam == "" {
				return obj
			}
			if lit, lok := ex.Args[0].(*StringLitExpr); lok {
				if tid, ok := fc.lookup(fc.traceParam); ok {
					resID := fc.allocLocal("__ctx_res", obj.Type(), false)
					fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: ex.Pos, LocalID: resID, Val: obj})
					resGet := &ir.LocalGet{LocalID: resID, Ty: obj.Type()}
					var isErr ir.Expr
					if ir.IsTypedErrorResult(obj.Type()) {
						es := l.cf.ErrorSets[obj.Type().ErrType.Name]
						tagTy := ir.TyU8
						if es != nil {
							tagTy = es.TagType()
						}
						isErr = &ir.Binary{
							Op:    "!=",
							Left:  &ir.ResultTag{Base: resGet, Ty: tagTy},
							Right: &ir.ConstInt{Ty: tagTy, Val: 0},
							Ty:    ir.TyBool,
						}
					} else {
						isErr = &ir.Binary{
							Op:    "!=",
							Left:  &ir.FieldGet{Base: resGet, Field: "err", Ty: ir.TyI32},
							Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0},
							Ty:    ir.TyBool,
						}
					}
					off := l.mod.AddData([]byte(lit.Val))
					fc.preStmts = append(fc.preStmts, &ir.If{
						Pos:  ex.Pos,
						Cond: isErr,
						Then: []ir.Stmt{&ir.TraceAppend{
							Pos:        ex.Pos,
							Buffer:     &ir.LocalGet{LocalID: tid, Ty: ir.RefOf(ir.StructType("ErrorTrace"), true)},
							TextOffset: off,
							TextLen:    uint32(len(lit.Val)),
							Text:       lit.Val,
						}},
					})
					return resGet
				}
			}
			return obj
		}
		if obj.Type().Kind == ir.TypeOptional && fe.Field == "unwrap_or" && len(ex.Args) == 1 {
			fallback, pre := l.operand(fc, ex.Args[0])
			if len(pre) != 0 {
				return fc.coalesce(ex.Pos, ty, obj, fallback, pre)
			}
			return &ir.Call{FuncName: "opt::unwrap_or", Args: []ir.Expr{obj, fallback}, Ty: ty}
		}
		if mc, ok := l.cf.MethodCalls[ex]; ok {
			switch mc.SelfMode {
			case "addr":
				obj = fc.borrow(ex.Pos, "&", obj, mc.SelfTy)
			case "addr_mut":
				obj = fc.borrow(ex.Pos, "&mut", obj, mc.SelfTy)
			case "deref":
				obj = &ir.Unary{Op: "*", Operand: obj, Ty: mc.SelfTy}
			}
			return &ir.Call{FuncName: mc.Target, Args: l.operands(fc, ex.Pos, obj, ex.Args, fc.callParams(ex)), Ty: ty}
		}
	}
	args := l.operands(fc, ex.Pos, obj, ex.Args, fc.callParams(ex))
	if obj != nil {
		obj, args = args[0], args[1:]
	}
	if dot, ok := ex.Callee.(*DotEnumExpr); ok {
		ed := l.cf.Enums[l.cf.DotEnumTypes[dot]]
		if ed != nil {
			v := ed.ByName[dot.Variant]
			return &ir.MakeEnum{EnumName: ed.Name, Variant: v.Name, Tag: v.Discriminant, Payload: args, Ty: ir.EnumType(ed.Name, ed.Repr)}
		}
	}
	if fe, ok := ex.Callee.(*FieldExpr); ok {
		if op := benchField(fc.fn.Params, fc.fn.Attrs, fe); op != "" {
			return &ir.Call{FuncName: "bench::" + op, Args: args, Ty: ir.TyVoid}
		}
		if (obj.Type().Kind == ir.TypeSlice || obj.Type().Kind == ir.TypeArray) && len(args) == 1 {
			switch fe.Field {
			case "split_at_mut_left":
				return &ir.SliceSub{Slice: obj, Start: &ir.ConstInt{Ty: ir.TyUsize}, End: args[0], Ty: ty}
			case "split_at_mut_right":
				// The length and pointer must come from the same evaluation.
				if _, local := obj.(*ir.LocalGet); !local && obj.Type().Kind == ir.TypeSlice {
					id := fc.allocLocal("__split", obj.Type(), false)
					fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: ex.Pos, LocalID: id, Val: obj})
					obj = &ir.LocalGet{LocalID: id, Ty: obj.Type()}
				}
				return &ir.SliceSub{Slice: obj, Start: args[0], Ty: ty}
			}
		}
		if _, ok := ir.IntegerSignature(fe.Field, obj.Type()); ok {
			return l.numericCall(fe.Field, append([]ir.Expr{obj}, args...), ty)
		}
		if obj.Type().Kind == ir.TypeStr {
			switch fe.Field {
			case "bytes":
				return &ir.Call{FuncName: "str::as_bytes", Args: []ir.Expr{obj}, Ty: ir.TySliceU8}
			case "contains":
				return &ir.Call{FuncName: "str::contains", Args: []ir.Expr{obj, args[0]}, Ty: ir.TyBool}
			case "starts_with":
				return &ir.Call{FuncName: "str::starts_with", Args: []ir.Expr{obj, args[0]}, Ty: ir.TyBool}
			case "ends_with":
				return l.lowerStrEndsWith(fc, ex.Pos, obj, args[0])
			case "trim":
				return l.lowerStrTrim(fc, ex.Pos, obj)
			}
		}
		if obj.Type().Kind == ir.TypeSlice && obj.Type().Elem != nil && obj.Type().Elem.Kind == ir.TypeU8 && fe.Field == "as_str" {
			return &ir.Call{FuncName: "str::from_bytes", Args: []ir.Expr{obj}, Ty: ir.TyStr}
		}
		switch fe.Field {
		case "as_u64", "as_i64", "as_u32", "as_usize":
			return &ir.Cast{Src: obj, DstTy: ty}
		}
		if obj.Type().Kind == ir.TypeOptional {
			switch fe.Field {
			case "is_some":
				return &ir.Call{FuncName: "opt::is_some", Args: []ir.Expr{obj}, Ty: ir.TyBool}
			case "is_none":
				return &ir.Call{FuncName: "opt::is_none", Args: []ir.Expr{obj}, Ty: ir.TyBool}
			}
		}
		if fe.Field == "as_bytes" && obj.Type().IsByteArray() {
			// A byte array already has byte stride. Borrow its storage as
			// a[..], with a read-only result even when a is mutable.
			return &ir.SliceSub{Slice: obj, Ty: ir.TySliceU8,
				Start: &ir.ConstInt{Ty: ir.TyUsize},
				End:   &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(obj.Type().ArrayLen)}}
		}
		if obj.Type().Kind == ir.TypeAny {
			l.failNonHost(fc, ex.Pos, "dynamic method call `."+fe.Field+"(...)`")
			return &ir.HostCallMethod{Obj: obj, Method: fe.Field, Args: args, Ty: ty}
		}
		return &ir.Call{FuncName: obj.Type().String() + "." + fe.Field, Args: append([]ir.Expr{obj}, args...), Ty: ty}
	}
	if sc, ok := ex.Callee.(*ScopedIdentExpr); ok {
		if target, ok := l.cf.CallTargets[ex]; ok {
			return &ir.Call{FuncName: target, IsExtern: true, Args: args, Ty: ty}
		}
		if sc.Scope == "math" && len(args) > 0 {
			if _, ok := ir.MathSignature(sc.Name, ty); ok {
				switch sc.Name {
				case "f32_bits", "f64_bits", "f32_from_bits", "f64_from_bits":
					return &ir.MathUnary{Op: sc.Name, Arg: args[0], Ty: ty}
				case "sqrt", "abs":
					arg := args[0]
					if arg.Type().IsFloat() && !arg.Type().Equal(ty) {
						arg = &ir.Cast{Src: arg, DstTy: ty}
					}
					return &ir.MathUnary{Op: ty.String() + "_" + sc.Name, Arg: arg, Ty: ty}
				}
				for i, a := range args {
					if a.Type().IsFloat() && ty.IsFloat() && !a.Type().Equal(ty) {
						args[i] = &ir.Cast{Src: a, DstTy: ty}
					}
				}
				return l.numericCall(sc.Name, args, ty)
			}
		}
		enumName := sc.Scope
		if override, ok := l.cf.EnumLitTypes[sc]; ok {
			enumName = override
		}
		if ed, ok := l.cf.Enums[enumName]; ok {
			if v, vok := ed.ByName[sc.Name]; vok {
				return &ir.MakeEnum{
					EnumName: ed.Name,
					Variant:  v.Name,
					Tag:      v.Discriminant,
					Payload:  args,
					Ty:       ir.EnumType(ed.Name, ed.Repr),
				}
			}
		}
		if sc.Scope == "simd" || sc.Scope == "std::simd" {
			sop := &ir.SimdOp{Op: sc.Name, Args: args, Ty: ty}
			switch sc.Name {
			case "shuffle":
				if len(ex.Args) == 3 {
					sop.Indices = extractShuffleIndices(ex.Args[2])
					sop.Args = args[:2]
				}
			case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
				sop.Ordered = true
			case "gather":
				if len(args) == 4 {
					sop.Active = args[2]
				}
			}
			return sop
		}
		if _, ok := socketBuiltins[sc.FullName()]; ok {
			return &ir.Call{FuncName: sc.FullName(), Args: args, Ty: ty}
		}
		switch sc.FullName() {
		case "str::eq", "str::starts_with", "str::contains", "str::index_of", "str::len", "str::parse_i64",
			"str::slice", "str::split_line", "str::from_bytes", "str::as_bytes",
			"arena::alloc_bytes", "arena::remaining", "money::mul_bps",
			"os::argc", "os::argv", "os::env", "os::exit", "os::cpu_count", "sys::cpu_count", "par::cpu_count",
			"fs::read_file", "fs::write_file", "fs::create_executable", "fs::exists", "fs::mmap_ro", "fs::munmap",
			"fs::open_append", "fs::open_rw", "fs::open_ro", "fs::pread", "fs::pwrite",
			"fs::append", "fs::fsync", "fs::fsize", "fs::truncate", "fs::rename",
			"fs::sync_dir", "fs::mkdir_all", "fs::close",
			"net::close",
			"io::read_stdin", "clock::mono_ns", "clock::wall_ns", "rand::u64",
			"atomic::load_i64", "atomic::store_i64", "atomic::add_i64", "atomic::sub_i64",
			"atomic::cas_i64", "atomic::xchg_i64", "atomic::fence",
			"cancel::token", "cancel::trigger", "cancel::is_cancelled",
			"mem::rss_bytes", "disk::set_write_budget", "disk::bytes_written":
			return &ir.Call{FuncName: sc.FullName(), IsExtern: false, Args: args, Ty: ty}
		}
		return &ir.Call{FuncName: sc.FullName(), IsExtern: true, Args: args, Ty: ty}
	}
	if id, ok := ex.Callee.(*IdentExpr); ok {
		if target, ok := l.cf.CallTargets[ex]; ok {
			return &ir.Call{FuncName: target, Args: args, Ty: ty}
		}
		switch id.Name {
		case "vec4f", "vec4i", "vec16u8":
			op := "make"
			if len(args) == 1 {
				op = "splat"
			}
			vty := ir.TyVec4f
			if id.Name == "vec4i" {
				vty = ir.TyVec4i
			} else if id.Name == "vec16u8" {
				vty = ir.TyVec16u8
			}
			return &ir.SimdOp{Op: op, Args: args, Ty: vty}
		case "sizeof":
			if len(ex.Args) == 1 {
				if tr := exprAsTypeRef(ex.Args[0]); tr != nil {
					resolved := l.resolveTypeRef(tr)
					sz, _, _ := ir.TypeSizeAlign(resolved, l.cf.PtrSize, l.cf.Structs, l.cf.Enums)
					return &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(sz)}
				}
			}
		case "money_mul_bps":
			return &ir.Call{FuncName: "money_mul_bps", IsExtern: false, Args: args, Ty: ir.TyMoney}
		case "timeout":
			return &ir.Call{FuncName: "timeout", IsExtern: false, Args: args, Ty: ir.TyDuration}
		case "mul_hi":
			if len(args) == 2 {
				return &ir.MulHigh{Left: args[0], Right: args[1], Ty: ty}
			}
		case "mul_wide":
			if len(args) == 2 {
				if ty.Kind == ir.TypeU128 || ty.Kind == ir.TypeI128 {
					return &ir.Binary{
						Op:    "*",
						Left:  &ir.Cast{Src: args[0], DstTy: ty},
						Right: &ir.Cast{Src: args[1], DstTy: ty},
						Ty:    ty,
					}
				}
			}
		}
		_, isExt := l.cf.Externs[id.Name]
		return &ir.Call{FuncName: id.Name, IsExtern: isExt, Args: args, Ty: ty}
	}
	l.failNonHost(fc, ex.Pos, "dynamic indirect call")
	return &ir.HostCallValue{Callee: l.lowerExpr(fc, ex.Callee), Args: args, Ty: ty}
}

func (l *lowerer) lowerStrTrim(fc *fnLowerCtx, pos ir.Pos, obj ir.Expr) ir.Expr {
	sID := fc.allocLocal("__tr_s", ir.TyStr, false)
	loID := fc.allocLocal("__tr_lo", ir.TyUsize, true)
	hiID := fc.allocLocal("__tr_hi", ir.TyUsize, true)
	cID := fc.allocLocal("__tr_c", ir.TyU8, true)
	sRef := &ir.LocalGet{LocalID: sID, Ty: ir.TyStr}
	loRef := &ir.LocalGet{LocalID: loID, Ty: ir.TyUsize}
	hiRef := &ir.LocalGet{LocalID: hiID, Ty: ir.TyUsize}
	cRef := &ir.LocalGet{LocalID: cID, Ty: ir.TyU8}
	isWS := func(ch ir.Expr) ir.Expr {
		eq := func(v uint64) ir.Expr {
			return &ir.Binary{Op: "==", Left: ch, Right: &ir.ConstInt{Ty: ir.TyU8, Val: v}, Ty: ir.TyBool}
		}
		return &ir.Binary{
			Op:    "||",
			Left:  &ir.Binary{Op: "||", Left: eq(' '), Right: eq('\t'), Ty: ir.TyBool},
			Right: &ir.Binary{Op: "||", Left: eq('\r'), Right: eq('\n'), Ty: ir.TyBool},
			Ty:    ir.TyBool,
		}
	}
	fc.preStmts = append(fc.preStmts,
		&ir.LocalSet{Pos: pos, LocalID: sID, Val: obj},
		&ir.LocalSet{Pos: pos, LocalID: loID, Val: &ir.ConstInt{Ty: ir.TyUsize, Val: 0}},
		&ir.LocalSet{Pos: pos, LocalID: hiID, Val: &ir.SliceLen{Slice: sRef}},
		&ir.While{
			Pos:  pos,
			Cond: &ir.Binary{Op: "<", Left: loRef, Right: hiRef, Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.LocalSet{Pos: pos, LocalID: cID, Val: &ir.IndexGet{Base: sRef, Index: loRef, Ty: ir.TyU8}},
				&ir.If{
					Pos:  pos,
					Cond: isWS(cRef),
					Then: []ir.Stmt{&ir.LocalSet{Pos: pos, LocalID: loID, Val: &ir.Binary{Op: "+", Left: loRef, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}}},
					Else: []ir.Stmt{&ir.Break{Pos: pos}},
				},
			},
		},
		&ir.While{
			Pos:  pos,
			Cond: &ir.Binary{Op: ">", Left: hiRef, Right: loRef, Ty: ir.TyBool},
			Body: []ir.Stmt{
				&ir.LocalSet{Pos: pos, LocalID: cID, Val: &ir.IndexGet{Base: sRef, Index: &ir.Binary{Op: "-", Left: hiRef, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}, Ty: ir.TyU8}},
				&ir.If{
					Pos:  pos,
					Cond: isWS(cRef),
					Then: []ir.Stmt{&ir.LocalSet{Pos: pos, LocalID: hiID, Val: &ir.Binary{Op: "-", Left: hiRef, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 1}, Ty: ir.TyUsize}}},
					Else: []ir.Stmt{&ir.Break{Pos: pos}},
				},
			},
		},
	)
	return &ir.SliceSub{Slice: sRef, Start: loRef, End: hiRef, Ty: ir.TyStr}
}

func (l *lowerer) lowerStrEndsWith(fc *fnLowerCtx, pos ir.Pos, sObj, sufObj ir.Expr) ir.Expr {
	sID := fc.allocLocal("__ew_s", ir.TyStr, false)
	sufID := fc.allocLocal("__ew_suf", ir.TyStr, false)
	okID := fc.allocLocal("__ew_ok", ir.TyBool, true)
	offID := fc.allocLocal("__ew_off", ir.TyUsize, false)
	iID := fc.allocLocal("__ew_i", ir.TyUsize, false)
	sRef := &ir.LocalGet{LocalID: sID, Ty: ir.TyStr}
	sufRef := &ir.LocalGet{LocalID: sufID, Ty: ir.TyStr}
	offRef := &ir.LocalGet{LocalID: offID, Ty: ir.TyUsize}
	iRef := &ir.LocalGet{LocalID: iID, Ty: ir.TyUsize}
	fc.preStmts = append(fc.preStmts,
		&ir.LocalSet{Pos: pos, LocalID: sID, Val: sObj},
		&ir.LocalSet{Pos: pos, LocalID: sufID, Val: sufObj},
		&ir.LocalSet{Pos: pos, LocalID: okID, Val: &ir.ConstBool{Val: false}},
		&ir.If{
			Pos:  pos,
			Cond: &ir.Binary{Op: ">=", Left: &ir.SliceLen{Slice: sRef}, Right: &ir.SliceLen{Slice: sufRef}, Ty: ir.TyBool},
			Then: []ir.Stmt{
				&ir.LocalSet{Pos: pos, LocalID: offID, Val: &ir.Binary{Op: "-", Left: &ir.SliceLen{Slice: sRef}, Right: &ir.SliceLen{Slice: sufRef}, Ty: ir.TyUsize}},
				&ir.LocalSet{Pos: pos, LocalID: okID, Val: &ir.ConstBool{Val: true}},
				&ir.ForRange{
					Pos:    pos,
					ItemID: iID,
					Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
					End:    &ir.SliceLen{Slice: sufRef},
					Body: []ir.Stmt{
						&ir.If{
							Pos: pos,
							Cond: &ir.Binary{
								Op:    "!=",
								Left:  &ir.IndexGet{Base: sRef, Index: &ir.Binary{Op: "+", Left: offRef, Right: iRef, Ty: ir.TyUsize}, Ty: ir.TyU8},
								Right: &ir.IndexGet{Base: sufRef, Index: iRef, Ty: ir.TyU8},
								Ty:    ir.TyBool,
							},
							Then: []ir.Stmt{
								&ir.LocalSet{Pos: pos, LocalID: okID, Val: &ir.ConstBool{Val: false}},
								&ir.Break{Pos: pos},
							},
						},
					},
				},
			},
		},
	)
	return &ir.LocalGet{LocalID: okID, Ty: ir.TyBool}
}

func zeroExprForType(ty ir.Type) ir.Expr {
	switch {
	case ty.IsInteger() || ty.IsUnit() || ty.Kind == ir.TypeEnum:
		return &ir.ConstInt{Ty: ty, Val: 0}
	case ty.IsFloat():
		return &ir.ConstFloat{Ty: ty, Val: 0}
	case ty.Kind == ir.TypeBool:
		return &ir.ConstBool{Val: false}
	case ty.Kind == ir.TypeStr:
		return &ir.ConstStr{Val: ""}
	default:
		return &ir.ConstNull{Ty: ty}
	}
}

func (l *lowerer) isHostInteropFile() bool {
	if l.cf == nil || l.cf.File == nil {
		return false
	}
	for _, ex := range l.cf.File.Externs {
		if strings.EqualFold(ex.ABI, "js") || strings.EqualFold(ex.ABI, "host") {
			return true
		}
	}
	for _, imp := range l.cf.File.Imports {
		p := strings.ReplaceAll(strings.ToLower(imp.Path), "::", ".")
		if p == "dom" || p == "js" || strings.HasSuffix(p, ".dom") || strings.HasSuffix(p, ".js") {
			return true
		}
	}
	return false
}

func (l *lowerer) resolveTypeRef(tr *TypeRef) ir.Type {
	if tr == nil {
		return ir.TyVoid
	}
	if l.cf.ResolvedTypeRefs != nil {
		if t, ok := l.cf.ResolvedTypeRefs[tr]; ok {
			return t
		}
	}
	c := &checker{cf: l.cf}
	return c.resolveType(tr)
}

// ── Span-Independent Two-Tier Merkle Hashing (SigDigest & BodyDigest) ─────────

func computeFuncSigDigest(fn *ir.Func) string {
	var b strings.Builder
	fmt.Fprintf(&b, "kuda.sig.v1|%s|pub=%v|exp=%s|targets=%s|ret=%s|",
		fn.Name, fn.Pub, fn.ExportName, fn.Targets, fn.Ret)
	for _, p := range fn.Params {
		fmt.Fprintf(&b, "p:%s:%s:%v,", p.RawName, p.Type, p.Mutable)
	}
	uses := make([]string, len(fn.Uses))
	for i, u := range fn.Uses {
		uses[i] = u.String()
	}
	sort.Strings(uses)
	fmt.Fprintf(&b, "|uses=%s|", strings.Join(uses, ","))
	for _, attr := range fn.Attrs {
		if attr == "fastmath" || attr == "deterministic" {
			fmt.Fprintf(&b, "fp:%s|", attr)
		}
	}
	for _, af := range fn.AssertFacts {
		fmt.Fprintf(&b, "af:%s%s%s,", af.Field, af.Op, af.Value)
	}
	if fn.Spec != nil {
		fmt.Fprintf(&b, "|spec=%s", fn.Spec.DigestKey())
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func computeFuncBodyDigest(fn *ir.Func) string {
	var b strings.Builder
	b.WriteString("kuda.body.v1|")
	b.WriteString(fn.SigDigest)
	b.WriteByte('|')
	hashStmts(&b, fn.Body)
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func computeModuleDigests(mod *ir.Module) {
	var sb, bb strings.Builder
	fmt.Fprintf(&sb, "kuda.mod.sig.v1|%s|", mod.Package)
	for _, s := range mod.Structs {
		fmt.Fprintf(&sb, "S:%s:%s:%d:%d:%s(", s.Name, s.Repr, s.Size, s.Align, s.Spec.DigestKey())
		for _, f := range s.Fields {
			fmt.Fprintf(&sb, "%s:%s@%d,", f.Name, f.Type, f.Offset)
		}
		sb.WriteString(");")
	}
	for _, e := range mod.Enums {
		fmt.Fprintf(&sb, "E:%s:%s:%d:%s(", e.Name, e.Repr, e.Size, e.Spec.DigestKey())
		for _, v := range e.Variants {
			fmt.Fprintf(&sb, "%s=%d,", v.Name, v.Discriminant)
		}
		sb.WriteString(");")
	}
	for _, c := range mod.Caps {
		fmt.Fprintf(&sb, "C:%s@%s;", c.Name, c.MountPath)
	}
	for _, fn := range mod.Funcs {
		fmt.Fprintf(&sb, "F:%s=%s;", fn.Name, fn.SigDigest)
	}
	sSum := sha256.Sum256([]byte(sb.String()))
	mod.SigDigest = "sha256:" + hex.EncodeToString(sSum[:])

	fmt.Fprintf(&bb, "kuda.mod.body.v1|%s|", mod.SigDigest)
	for _, fn := range mod.Funcs {
		fmt.Fprintf(&bb, "F:%s=%s;", fn.Name, fn.BodyDigest)
	}
	bSum := sha256.Sum256([]byte(bb.String()))
	mod.BodyDigest = "sha256:" + hex.EncodeToString(bSum[:])
}

func hashStmts(b *strings.Builder, stmts []ir.Stmt) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			fmt.Fprintf(b, "LS(%d=", s.LocalID)
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.GlobalSet:
			fmt.Fprintf(b, "GS(%d=", s.GlobalID)
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.FieldSet:
			b.WriteString("FS(")
			hashExpr(b, s.Base)
			fmt.Fprintf(b, ".%s=", s.Field)
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.IndexSet:
			b.WriteString("IS(")
			hashExpr(b, s.Base)
			b.WriteByte('[')
			hashExpr(b, s.Index)
			b.WriteString("]=")
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.MemStore:
			fmt.Fprintf(b, "MS(%s+%d,", s.Kind, s.Offset)
			hashExpr(b, s.Addr)
			b.WriteByte(',')
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.If:
			b.WriteString("IF(")
			hashExpr(b, s.Cond)
			b.WriteByte('{')
			hashStmts(b, s.Then)
			b.WriteString("}{")
			hashStmts(b, s.Else)
			b.WriteString("});")
		case *ir.While:
			b.WriteString("WH(")
			hashExpr(b, s.Cond)
			b.WriteByte('{')
			hashStmts(b, s.Body)
			b.WriteString("});")
		case *ir.ForRange:
			fmt.Fprintf(b, "FR(%d,", s.ItemID)
			hashExpr(b, s.Start)
			b.WriteByte(',')
			hashExpr(b, s.End)
			b.WriteByte('{')
			hashStmts(b, s.Body)
			b.WriteString("});")
		case *ir.Switch:
			b.WriteString("SW(")
			hashExpr(b, s.Scrutinee)
			for _, c := range s.Cases {
				fmt.Fprintf(b, "|%v:", c.TagValues)
				hashStmts(b, c.Body)
			}
			b.WriteString("|def:")
			hashStmts(b, s.Default)
			b.WriteString(");")
		case *ir.Return:
			b.WriteString("RET(")
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.Fail:
			b.WriteString("FAIL(")
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.TraceAppend:
			fmt.Fprintf(b, "TRACE(%d,%d,", s.TextOffset, s.TextLen)
			hashExpr(b, s.Buffer)
			b.WriteString(");")
		case *ir.Defer:
			b.WriteString("DEF{")
			hashStmts(b, s.Body)
			b.WriteString("};")
		case *ir.ArenaBlock:
			fmt.Fprintf(b, "AR(%s,", s.Name)
			hashExpr(b, s.Capacity)
			b.WriteByte('{')
			hashStmts(b, s.Body)
			b.WriteString("});")
		case *ir.RforkBlock:
			b.WriteString("RF(")
			hashExpr(b, s.Flags)
			b.WriteByte('{')
			hashStmts(b, s.Body)
			b.WriteString("});")
		case *ir.MountStmt:
			b.WriteString("MNT(")
			hashExpr(b, s.Source)
			b.WriteByte(',')
			hashExpr(b, s.Target)
			b.WriteString(");")
		case *ir.BindStmt:
			b.WriteString("BND(")
			hashExpr(b, s.Source)
			b.WriteByte(',')
			hashExpr(b, s.Target)
			b.WriteString(");")
		case *ir.ParBlock:
			b.WriteString("PAR{")
			for _, br := range s.Branches {
				b.WriteByte('{')
				hashStmts(b, br)
				b.WriteByte('}')
			}
			b.WriteString("};")
		case *ir.AltBlock:
			b.WriteString("ALT{")
			for _, arm := range s.Arms {
				fmt.Fprintf(b, "(%v,%v,", arm.IsRecv, arm.IsSend)
				hashExpr(b, arm.Channel)
				b.WriteByte('{')
				hashStmts(b, arm.Body)
				b.WriteString("})")
			}
			b.WriteString("};")
		case *ir.SendStmt:
			b.WriteString("SND(")
			hashExpr(b, s.Channel)
			b.WriteString("<-")
			hashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.CapRevoke:
			b.WriteString("CREV(")
			hashExpr(b, s.Grant)
			b.WriteString(");")
		case *ir.CapClunk:
			b.WriteString("CCLK(")
			hashExpr(b, s.Grant)
			b.WriteString(");")
		case *ir.Break:
			b.WriteString("BRK;")
		case *ir.Continue:
			b.WriteString("CNT;")
		case *ir.Eval:
			b.WriteString("EV(")
			hashExpr(b, s.Expr)
			b.WriteString(");")
		}
	}
}

func hashExpr(b *strings.Builder, e ir.Expr) {
	if e == nil {
		b.WriteString("nil")
		return
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		fmt.Fprintf(b, "I(%s:%d)", x.Ty, x.Val)
	case *ir.ConstInt128:
		fmt.Fprintf(b, "I128(%s:%d:%d)", x.Ty, x.Bits.Lo, x.Bits.Hi)
	case *ir.MulHigh:
		b.WriteString("MH(")
		hashExpr(b, x.Left)
		b.WriteByte(',')
		hashExpr(b, x.Right)
		fmt.Fprintf(b, ":%s)", x.Ty)
	case *ir.ConstFloat:
		fmt.Fprintf(b, "F(%s:%g)", x.Ty, x.Val)
	case *ir.ConstBool:
		fmt.Fprintf(b, "B(%v)", x.Val)
	case *ir.ConstStr:
		fmt.Fprintf(b, "S(%q)", x.Val)
	case *ir.ConstBytes:
		fmt.Fprintf(b, "BY(%x)", x.Val)
	case *ir.ConstNull:
		b.WriteString("NULL")
	case *ir.LocalGet:
		fmt.Fprintf(b, "LG(%d)", x.LocalID)
	case *ir.GlobalGet:
		fmt.Fprintf(b, "GG(%d)", x.GlobalID)
	case *ir.Unary:
		fmt.Fprintf(b, "U(%s,", x.Op)
		hashExpr(b, x.Operand)
		b.WriteByte(')')
	case *ir.Binary:
		fmt.Fprintf(b, "BI(%s,", x.Op)
		hashExpr(b, x.Left)
		b.WriteByte(',')
		hashExpr(b, x.Right)
		b.WriteByte(')')
	case *ir.Cast:
		b.WriteString("CA(")
		hashExpr(b, x.Src)
		fmt.Fprintf(b, "->%s)", x.DstTy)
	case *ir.FieldGet:
		b.WriteString("FG(")
		hashExpr(b, x.Base)
		fmt.Fprintf(b, ".%s@%d)", x.Field, x.Offset)
	case *ir.IndexGet:
		b.WriteString("IG(")
		hashExpr(b, x.Base)
		b.WriteByte('[')
		hashExpr(b, x.Index)
		b.WriteString("])")
	case *ir.StructLit:
		fmt.Fprintf(b, "SL(%s{", x.StructName)
		for _, f := range x.Fields {
			fmt.Fprintf(b, "%s:", f.Name)
			hashExpr(b, f.Val)
			b.WriteByte(',')
		}
		b.WriteString("})")
	case *ir.ArrayLit:
		b.WriteString("AL[")
		for _, el := range x.Elems {
			hashExpr(b, el)
			b.WriteByte(',')
		}
		b.WriteByte(']')
	case *ir.TupleLit:
		b.WriteString("TL(")
		for _, el := range x.Elems {
			hashExpr(b, el)
			b.WriteByte(',')
		}
		b.WriteByte(')')
	case *ir.TupleGet:
		b.WriteString("TG(")
		hashExpr(b, x.Base)
		fmt.Fprintf(b, ".%d@%d)", x.Index, x.Offset)
	case *ir.CapAcquire:
		fmt.Fprintf(b, "CACQ(%d)", x.BindingID)
	case *ir.CapInvoke:
		fmt.Fprintf(b, "CINV(%s,", x.Verb)
		hashExpr(b, x.Grant)
		for _, a := range x.Args {
			b.WriteByte(',')
			hashExpr(b, a)
		}
		b.WriteByte(')')
	case *ir.CapDelegate:
		fmt.Fprintf(b, "CDEL(%d,", x.BindingID)
		hashExpr(b, x.Grant)
		b.WriteByte(')')
	case *ir.MakeEnum:
		fmt.Fprintf(b, "ME(%s::%s=%d(", x.EnumName, x.Variant, x.Tag)
		for _, p := range x.Payload {
			hashExpr(b, p)
			b.WriteByte(',')
		}
		b.WriteString("))")
	case *ir.TagOf:
		b.WriteString("TAG(")
		hashExpr(b, x.Val)
		b.WriteByte(')')
	case *ir.MemLoad:
		fmt.Fprintf(b, "ML(%s+%d,", x.Kind, x.Offset)
		hashExpr(b, x.Addr)
		b.WriteByte(')')
	case *ir.SliceLen:
		b.WriteString("SLEN(")
		hashExpr(b, x.Slice)
		b.WriteByte(')')
	case *ir.SlicePtr:
		b.WriteString("SPTR(")
		hashExpr(b, x.Slice)
		b.WriteByte(')')
	case *ir.SliceSub:
		b.WriteString("SSUB(")
		hashExpr(b, x.Slice)
		b.WriteByte(',')
		hashExpr(b, x.Start)
		b.WriteByte(',')
		hashExpr(b, x.End)
		b.WriteByte(')')
	case *ir.SimdOp:
		fmt.Fprintf(b, "SIMD(%s,%v,%v(", x.Op, x.Ordered, x.Indices)
		for _, a := range x.Args {
			hashExpr(b, a)
			b.WriteByte(',')
		}
		if x.Active != nil {
			hashExpr(b, x.Active)
		}
		b.WriteString("))")
	case *ir.MathUnary:
		fmt.Fprintf(b, "M(%s,", x.Op)
		hashExpr(b, x.Arg)
		b.WriteByte(')')
	case *ir.Call:
		fmt.Fprintf(b, "C(%s(", x.FuncName)
		for _, a := range x.Args {
			hashExpr(b, a)
			b.WriteByte(',')
		}
		b.WriteString("))")
	case *ir.ChanMake:
		b.WriteString("CH(")
		hashExpr(b, x.Cap)
		b.WriteByte(')')
	case *ir.RecvExpr:
		b.WriteString("RV(")
		hashExpr(b, x.Channel)
		b.WriteByte(')')
	case *ir.TryExpr:
		b.WriteString("TRY(")
		hashExpr(b, x.Operand)
		if len(x.TagMap) > 0 {
			fmt.Fprintf(b, ",tm=%v", x.TagMap)
		}
		if x.TraceBuf != nil {
			fmt.Fprintf(b, ",tb=%d:%d:", x.TraceTextOff, x.TraceTextLen)
			hashExpr(b, x.TraceBuf)
		}
		b.WriteByte(')')
	case *ir.ResultMake:
		fmt.Fprintf(b, "RM(%v,%d,%s,", x.Ok, x.Member, x.Ty)
		hashExpr(b, x.Value)
		b.WriteByte(')')
	case *ir.ResultTag:
		fmt.Fprintf(b, "RT(%s,", x.Ty)
		hashExpr(b, x.Base)
		b.WriteByte(')')
	case *ir.ResultPayload:
		fmt.Fprintf(b, "RP(%d,%s,", x.Member, x.Ty)
		hashExpr(b, x.Base)
		b.WriteByte(')')
	default:
		fmt.Fprintf(b, "%T", e)
	}
}

func (l *lowerer) computeTagMap(srcTy, dstTy ir.Type) []uint32 {
	if !ir.IsTypedErrorResult(dstTy) {
		return nil
	}
	dstES := l.cf.ErrorSets[dstTy.ErrType.Name]
	if dstES == nil {
		return nil
	}
	// Legacy !T errno -> typed error set with Errno member.
	if srcTy.Kind == ir.TypeResult && !ir.IsTypedErrorResult(srcTy) {
		if errnoTag, ok := dstES.MemberTag("Errno"); ok {
			return []uint32{0, errnoTag}
		}
		return nil
	}
	if !ir.IsTypedErrorResult(srcTy) {
		return nil
	}
	if srcTy.ErrType.Name == dstTy.ErrType.Name {
		return nil
	}
	srcES := l.cf.ErrorSets[srcTy.ErrType.Name]
	if srcES == nil {
		return nil
	}
	tagMap := make([]uint32, len(srcES.Members)+1)
	isIdentity := true
	for i, m := range srcES.Members {
		srcTag := srcES.Tags[i]
		dstTag, ok := dstES.MemberTag(m.String())
		if !ok {
			dstTag, ok = dstES.MemberTag(m.Name)
		}
		if !ok {
			dstTag = srcTag
		}
		if int(srcTag) < len(tagMap) {
			tagMap[srcTag] = dstTag
		}
		if dstTag != srcTag {
			isIdentity = false
		}
	}
	if isIdentity {
		return nil
	}
	return tagMap
}

func (l *lowerer) wrapResultReturn(fc *fnLowerCtx, val ir.Expr) ir.Expr {
	if !ir.IsTypedErrorResult(fc.fn.Ret) {
		return val
	}
	if val == nil {
		return &ir.ResultMake{Ok: true, Member: 0, Ty: fc.fn.Ret}
	}
	if val.Type().Kind != ir.TypeResult {
		if tr, ok := val.(*ir.TryExpr); ok {
			if tr.Ty.Kind == ir.TypeVoid {
				fc.preStmts = append(fc.preStmts, &ir.Eval{Expr: tr})
				return &ir.ResultMake{Ok: true, Member: 0, Ty: fc.fn.Ret}
			}
			tid := fc.allocLocal("__try_ret", tr.Ty, false)
			fc.preStmts = append(fc.preStmts, &ir.LocalSet{LocalID: tid, Val: tr})
			val = &ir.LocalGet{LocalID: tid, Ty: tr.Ty}
		}
		return &ir.ResultMake{Ok: true, Member: 0, Value: val, Ty: fc.fn.Ret}
	}
	if val.Type().Equal(fc.fn.Ret) {
		return val
	}
	tagMap := l.computeTagMap(val.Type(), fc.fn.Ret)
	if len(tagMap) == 0 {
		return val
	}
	srcID := fc.allocLocal("__ret_res", val.Type(), false)
	dstID := fc.allocLocal("__ret_widen", fc.fn.Ret, true)
	srcGet := &ir.LocalGet{LocalID: srcID, Ty: val.Type()}
	fc.preStmts = append(fc.preStmts, &ir.LocalSet{LocalID: srcID, Val: val})
	srcES := l.cf.ErrorSets[val.Type().ErrType.Name]
	tagTy := ir.TyU8
	if srcES != nil {
		tagTy = srcES.TagType()
	}
	sw := &ir.Switch{
		Scrutinee: &ir.ResultTag{Base: srcGet, Ty: tagTy},
	}
	okTy := ir.TyVoid
	if val.Type().Elem != nil {
		okTy = *val.Type().Elem
	}
	var okVal ir.Expr
	if okTy.Kind != ir.TypeVoid {
		okVal = &ir.ResultPayload{Base: srcGet, Member: 0, Ty: okTy}
	}
	sw.Cases = append(sw.Cases, ir.SwitchCase{
		TagValues: []int64{0},
		Body: []ir.Stmt{&ir.LocalSet{
			LocalID: dstID,
			Val:     &ir.ResultMake{Ok: true, Member: 0, Value: okVal, Ty: fc.fn.Ret},
		}},
	})
	if srcES != nil {
		for i, m := range srcES.Members {
			srcTag := srcES.Tags[i]
			dstTag := tagMap[srcTag]
			sw.Cases = append(sw.Cases, ir.SwitchCase{
				TagValues: []int64{int64(srcTag)},
				Body: []ir.Stmt{&ir.LocalSet{
					LocalID: dstID,
					Val: &ir.ResultMake{
						Ok:     false,
						Member: dstTag,
						Value:  &ir.ResultPayload{Base: srcGet, Member: srcTag, Ty: m},
						Ty:     fc.fn.Ret,
					},
				}},
			})
		}
	}
	fc.preStmts = append(fc.preStmts, sw)
	return &ir.LocalGet{LocalID: dstID, Ty: fc.fn.Ret}
}

func (l *lowerer) lowerErrorResultMatchStmt(fc *fnLowerCtx, me *MatchExpr, scrut ir.Expr, targetLocalID int) []ir.Stmt {
	es := l.cf.ErrorSets[scrut.Type().ErrType.Name]
	if es == nil {
		return nil
	}
	if _, local := scrut.(*ir.LocalGet); !local {
		id := fc.allocLocal("$match_res", scrut.Type(), false)
		fc.preStmts = append(fc.preStmts, &ir.LocalSet{Pos: me.Pos, LocalID: id, Val: scrut})
		scrut = &ir.LocalGet{LocalID: id, Ty: scrut.Type()}
	}
	tagTy := es.TagType()
	tagExpr := &ir.ResultTag{Base: scrut, Ty: tagTy}
	okTy := ir.TyVoid
	if scrut.Type().Elem != nil {
		okTy = *scrut.Type().Elem
	}

	hasGuard := false
	for _, arm := range me.Arms {
		if arm.Guard != nil {
			hasGuard = true
			break
		}
	}

	// If any arm has a guard or breaks an enclosing loop, emit a clean top-to-bottom If chain
	// so failing guards fall through to subsequent arms.
	if hasGuard {
		tagID := fc.allocLocal("$match_rtag", tagTy, false)
		tagGet := &ir.LocalGet{LocalID: tagID, Ty: tagTy}
		var chain []ir.Stmt
		for i := len(me.Arms) - 1; i >= 0; i-- {
			arm := me.Arms[i]
			fc.pushScope()
			cond, binds := l.buildErrorArmCondAndBinds(fc, arm, scrut, tagGet, es, okTy)
			body := append(binds, l.lowerMatchArmBody(fc, arm, targetLocalID)...)
			if arm.Guard != nil {
				g := l.lowerExpr(fc, arm.Guard)
				if cond == nil {
					cond = g
				} else {
					cond = &ir.Binary{Op: "&&", Left: cond, Right: g, Ty: ir.TyBool}
				}
			}
			fc.popScope()
			if cond == nil {
				chain = body
			} else {
				chain = []ir.Stmt{&ir.If{Pos: arm.Pos, Cond: cond, Then: body, Else: chain}}
			}
		}
		return append([]ir.Stmt{&ir.LocalSet{Pos: me.Pos, LocalID: tagID, Val: tagExpr}}, chain...)
	}

	// Group unguarded arms by outer tag (0 = Ok, 1..N = error members).
	var okBody []ir.Stmt
	hasOk := false
	type memberArmGroup struct {
		tag      uint32
		memberTy ir.Type
		arms     []MatchArm
	}
	var memberOrder []uint32
	memberGroups := make(map[uint32]*memberArmGroup)
	var defaultBody []ir.Stmt
	hasDefault := false

	for _, arm := range me.Arms {
		pat := arm.Pattern
		switch pat.Kind {
		case "wildcard":
			fc.pushScope()
			defaultBody = l.lowerMatchArmBody(fc, arm, targetLocalID)
			fc.popScope()
			hasDefault = true
		case "ident":
			if pat.Ident == "_" {
				fc.pushScope()
				defaultBody = l.lowerMatchArmBody(fc, arm, targetLocalID)
				fc.popScope()
				hasDefault = true
			} else if tag, ok := es.MemberTag(pat.Ident); ok {
				mt, _ := es.MemberByTag(tag)
				if _, exists := memberGroups[tag]; !exists {
					memberOrder = append(memberOrder, tag)
					memberGroups[tag] = &memberArmGroup{tag: tag, memberTy: mt}
				}
				memberGroups[tag].arms = append(memberGroups[tag].arms, arm)
			}
		case "variant":
			normEnum := strings.ReplaceAll(pat.EnumName, "::", ".")
			if (normEnum == "Result" && pat.Variant == "Ok") || (normEnum == "" && pat.Variant == "Ok") {
				fc.pushScope()
				var body []ir.Stmt
				if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && okTy.Kind != ir.TypeVoid {
					bid := fc.allocLocal(pat.Bindings[0], okTy, false)
					body = append(body, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: &ir.ResultPayload{Base: scrut, Member: 0, Ty: okTy}})
				}
				body = append(body, l.lowerMatchArmBody(fc, arm, targetLocalID)...)
				fc.popScope()
				okBody = body
				hasOk = true
			} else if (normEnum == "Result" && pat.Variant == "Err") || normEnum == "Err" || (normEnum == "" && pat.Variant == "Err") {
				fc.pushScope()
				var body []ir.Stmt
				if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && len(es.Members) == 1 {
					bid := fc.allocLocal(pat.Bindings[0], es.Members[0], false)
					body = append(body, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: &ir.ResultPayload{Base: scrut, Member: es.Tags[0], Ty: es.Members[0]}})
				}
				body = append(body, l.lowerMatchArmBody(fc, arm, targetLocalID)...)
				fc.popScope()
				defaultBody = body
				hasDefault = true
			} else if tag, ok := es.MemberTag(normEnum); ok {
				mt, _ := es.MemberByTag(tag)
				if _, exists := memberGroups[tag]; !exists {
					memberOrder = append(memberOrder, tag)
					memberGroups[tag] = &memberArmGroup{tag: tag, memberTy: mt}
				}
				memberGroups[tag].arms = append(memberGroups[tag].arms, arm)
			} else if normEnum == "" {
				if tag, ok := es.MemberTag(pat.Variant); ok {
					mt, _ := es.MemberByTag(tag)
					if _, exists := memberGroups[tag]; !exists {
						memberOrder = append(memberOrder, tag)
						memberGroups[tag] = &memberArmGroup{tag: tag, memberTy: mt}
					}
					memberGroups[tag].arms = append(memberGroups[tag].arms, arm)
				}
			}
		case "or":
			for _, alt := range pat.Alts {
				sub := arm
				sub.Pattern = alt
				normEnum := strings.ReplaceAll(alt.EnumName, "::", ".")
				if (normEnum == "Result" && alt.Variant == "Ok") || (normEnum == "" && alt.Variant == "Ok") {
					fc.pushScope()
					okBody = l.lowerMatchArmBody(fc, sub, targetLocalID)
					fc.popScope()
					hasOk = true
				} else if tag, ok := es.MemberTag(normEnum); ok {
					mt, _ := es.MemberByTag(tag)
					if _, exists := memberGroups[tag]; !exists {
						memberOrder = append(memberOrder, tag)
						memberGroups[tag] = &memberArmGroup{tag: tag, memberTy: mt}
					}
					memberGroups[tag].arms = append(memberGroups[tag].arms, sub)
				}
			}
		}
	}

	sw := &ir.Switch{Pos: me.Pos, Scrutinee: tagExpr}
	if hasOk {
		sw.Cases = append(sw.Cases, ir.SwitchCase{TagValues: []int64{0}, Body: okBody})
	}
	for _, tag := range memberOrder {
		grp := memberGroups[tag]
		errVal := &ir.ResultPayload{Base: scrut, Member: tag, Ty: grp.memberTy}
		if grp.memberTy.Kind == ir.TypeEnum {
			ed := l.cf.Enums[grp.memberTy.Name]
			if ed != nil {
				errID := fc.allocLocal("$match_err", grp.memberTy, false)
				errGet := &ir.LocalGet{LocalID: errID, Ty: grp.memberTy}
				var inner ir.Expr = errGet
				if ed.HasPayload {
					inner = &ir.TagOf{Val: errGet, Ty: ir.Type{Kind: ed.Repr}}
				}
				innerSW := &ir.Switch{Pos: me.Pos, Scrutinee: inner}
				for _, arm := range grp.arms {
					fc.pushScope()
					var abody []ir.Stmt
					abody = append(abody, l.extractErrorEnumBindings(fc, arm, errGet, ed)...)
					abody = append(abody, l.lowerMatchArmBody(fc, arm, targetLocalID)...)
					fc.popScope()
					if arm.Pattern.Kind == "variant" && arm.Pattern.Variant != "" {
						if ev, ok := ed.ByName[arm.Pattern.Variant]; ok {
							innerSW.Cases = append(innerSW.Cases, ir.SwitchCase{TagValues: []int64{ev.Discriminant}, Body: abody})
							continue
						}
					}
					innerSW.Default = abody
				}
				sw.Cases = append(sw.Cases, ir.SwitchCase{
					TagValues: []int64{int64(tag)},
					Body: []ir.Stmt{
						&ir.LocalSet{Pos: me.Pos, LocalID: errID, Val: errVal},
						innerSW,
					},
				})
				continue
			}
		}
		// Non-enum error member (e.g., Errno / i32 or struct error).
		arm := grp.arms[0]
		fc.pushScope()
		var abody []ir.Stmt
		if arm.Pattern.Kind == "variant" && len(arm.Pattern.Bindings) == 1 && arm.Pattern.Bindings[0] != "_" {
			bid := fc.allocLocal(arm.Pattern.Bindings[0], grp.memberTy, false)
			abody = append(abody, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: errVal})
		}
		abody = append(abody, l.lowerMatchArmBody(fc, arm, targetLocalID)...)
		fc.popScope()
		sw.Cases = append(sw.Cases, ir.SwitchCase{TagValues: []int64{int64(tag)}, Body: abody})
	}
	if hasDefault {
		sw.Default = defaultBody
	}
	return []ir.Stmt{sw}
}

func (l *lowerer) buildErrorArmCondAndBinds(fc *fnLowerCtx, arm MatchArm, scrut, tagGet ir.Expr, es *ir.ErrorSetDef, okTy ir.Type) (ir.Expr, []ir.Stmt) {
	pat := arm.Pattern
	switch pat.Kind {
	case "wildcard":
		return nil, nil
	case "ident":
		if pat.Ident == "_" {
			return nil, nil
		}
		if tag, ok := es.MemberTag(pat.Ident); ok {
			return &ir.Binary{Op: "==", Left: tagGet, Right: &ir.ConstInt{Ty: tagGet.Type(), Val: uint64(tag)}, Ty: ir.TyBool}, nil
		}
		return nil, nil
	case "variant":
		normEnum := strings.ReplaceAll(pat.EnumName, "::", ".")
		if (normEnum == "Result" && pat.Variant == "Ok") || (normEnum == "" && pat.Variant == "Ok") {
			cond := &ir.Binary{Op: "==", Left: tagGet, Right: &ir.ConstInt{Ty: tagGet.Type(), Val: 0}, Ty: ir.TyBool}
			var binds []ir.Stmt
			if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && okTy.Kind != ir.TypeVoid {
				bid := fc.allocLocal(pat.Bindings[0], okTy, false)
				binds = append(binds, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: &ir.ResultPayload{Base: scrut, Member: 0, Ty: okTy}})
			}
			return cond, binds
		}
		if (normEnum == "Result" && pat.Variant == "Err") || normEnum == "Err" || (normEnum == "" && pat.Variant == "Err") {
			cond := &ir.Binary{Op: "!=", Left: tagGet, Right: &ir.ConstInt{Ty: tagGet.Type(), Val: 0}, Ty: ir.TyBool}
			var binds []ir.Stmt
			if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && len(es.Members) == 1 {
				bid := fc.allocLocal(pat.Bindings[0], es.Members[0], false)
				binds = append(binds, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: &ir.ResultPayload{Base: scrut, Member: es.Tags[0], Ty: es.Members[0]}})
			}
			return cond, binds
		}
		if tag, ok := es.MemberTag(normEnum); ok {
			mt, _ := es.MemberByTag(tag)
			outerCond := &ir.Binary{Op: "==", Left: tagGet, Right: &ir.ConstInt{Ty: tagGet.Type(), Val: uint64(tag)}, Ty: ir.TyBool}
			errVal := &ir.ResultPayload{Base: scrut, Member: tag, Ty: mt}
			if ed := l.cf.Enums[normEnum]; ed != nil {
				ev, vok := ed.ByName[pat.Variant]
				if vok {
					errID := fc.allocLocal("$match_err", mt, false)
					errGet := &ir.LocalGet{LocalID: errID, Ty: mt}
					var tagCmp ir.Expr = errGet
					if ed.HasPayload {
						tagCmp = &ir.TagOf{Val: errGet, Ty: ir.Type{Kind: ed.Repr}}
					}
					cond := &ir.Binary{
						Op:    "&&",
						Left:  outerCond,
						Right: &ir.Binary{Op: "==", Left: tagCmp, Right: &ir.ConstInt{Ty: tagCmp.Type(), Val: uint64(ev.Discriminant)}, Ty: ir.TyBool},
						Ty:    ir.TyBool,
					}
					binds := []ir.Stmt{&ir.LocalSet{Pos: arm.Pos, LocalID: errID, Val: errVal}}
					binds = append(binds, l.extractErrorEnumBindings(fc, arm, errGet, ed)...)
					return cond, binds
				}
			}
			return outerCond, nil
		}
		if normEnum == "" {
			if tag, ok := es.MemberTag(pat.Variant); ok {
				mt, _ := es.MemberByTag(tag)
				cond := &ir.Binary{Op: "==", Left: tagGet, Right: &ir.ConstInt{Ty: tagGet.Type(), Val: uint64(tag)}, Ty: ir.TyBool}
				var binds []ir.Stmt
				if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" {
					bid := fc.allocLocal(pat.Bindings[0], mt, false)
					binds = append(binds, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: &ir.ResultPayload{Base: scrut, Member: tag, Ty: mt}})
				}
				return cond, binds
			}
		}
	}
	return nil, nil
}

func (l *lowerer) extractErrorEnumBindings(fc *fnLowerCtx, arm MatchArm, errGet ir.Expr, ed *ir.EnumDef) []ir.Stmt {
	var body []ir.Stmt
	if arm.Pattern.Kind != "variant" || len(arm.Pattern.Bindings) == 0 || ed == nil {
		return nil
	}
	ev, ok := ed.ByName[arm.Pattern.Variant]
	if !ok {
		return nil
	}
	payOff := ed.PayloadOffset()
	vName := sanitizeIdent(ev.Name)
	for idx, bname := range arm.Pattern.Bindings {
		if bname == "_" {
			continue
		}
		var field ir.FieldLayout
		var found bool
		if arm.Pattern.Record {
			for _, pf := range ev.PayloadFields {
				if pf.Name == bname {
					field = pf
					found = true
					break
				}
			}
		} else {
			field, found = ev.Binding(idx, bname)
		}
		if !found {
			continue
		}
		bid := fc.allocLocal(bname, field.Type, false)
		extract := &ir.FieldGet{
			Base: &ir.FieldGet{
				Base: &ir.FieldGet{
					Base:   errGet,
					Field:  "payload",
					Offset: payOff,
					Ty:     field.Type,
				},
				Field:  vName,
				Offset: 0,
				Ty:     field.Type,
			},
			Field:  sanitizeIdent(field.Name),
			Offset: field.Offset,
			Ty:     field.Type,
		}
		body = append(body, &ir.LocalSet{Pos: arm.Pos, LocalID: bid, Val: extract})
	}
	return body
}

// stripRealtimeTraces erases TraceAppend statements and TryExpr trace metadata
// transitively from @realtime functions (specializing shared callees into __rt clones
// when a non-realtime caller also calls them).
func stripRealtimeTraces(mod *ir.Module) {
	if mod == nil {
		return
	}
	isRT := func(fn *ir.Func) bool {
		for _, a := range fn.Attrs {
			if a == "realtime" || a == "realtime()" {
				return true
			}
		}
		return false
	}
	byName := make(map[string]*ir.Func, len(mod.Funcs))
	rtSet := make(map[string]bool)
	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		byName[fn.Name] = fn
		if isRT(fn) {
			rtSet[fn.Name] = true
		}
	}
	if len(rtSet) == 0 {
		return
	}
	// Strip directly inside every @realtime function.
	for _, fn := range mod.Funcs {
		if fn != nil && rtSet[fn.Name] {
			fn.Body = stripTraceStmts(fn.Body)
		}
	}
	// Ensure no callee reachable from @realtime retains trace ops.
	// If a callee is called from @realtime and has trace ops, strip in place if not called by non-RT.
	nonRTCalls := make(map[string]bool)
	var collectCalls func([]ir.Stmt, map[string]bool)
	var collectExprCalls func(ir.Expr, map[string]bool)
	collectExprCalls = func(e ir.Expr, out map[string]bool) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ir.Call:
			if !x.IsExtern {
				out[x.FuncName] = true
			}
			for _, a := range x.Args {
				collectExprCalls(a, out)
			}
		case *ir.Unary:
			collectExprCalls(x.Operand, out)
		case *ir.Binary:
			collectExprCalls(x.Left, out)
			collectExprCalls(x.Right, out)
		case *ir.Cast:
			collectExprCalls(x.Src, out)
		case *ir.TryExpr:
			collectExprCalls(x.Operand, out)
		case *ir.ResultMake:
			collectExprCalls(x.Value, out)
		case *ir.ResultTag:
			collectExprCalls(x.Base, out)
		case *ir.ResultPayload:
			collectExprCalls(x.Base, out)
		}
	}
	collectCalls = func(stmts []ir.Stmt, out map[string]bool) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				collectExprCalls(s.Val, out)
			case *ir.Return:
				collectExprCalls(s.Val, out)
			case *ir.Fail:
				collectExprCalls(s.Val, out)
			case *ir.Eval:
				collectExprCalls(s.Expr, out)
			case *ir.If:
				collectExprCalls(s.Cond, out)
				collectCalls(s.Then, out)
				collectCalls(s.Else, out)
			case *ir.While:
				collectExprCalls(s.Cond, out)
				collectCalls(s.Body, out)
			case *ir.ForRange:
				collectCalls(s.Body, out)
			case *ir.Switch:
				collectExprCalls(s.Scrutinee, out)
				for _, c := range s.Cases {
					collectCalls(c.Body, out)
				}
				collectCalls(s.Default, out)
			case *ir.Defer:
				collectCalls(s.Body, out)
			}
		}
	}
	for _, fn := range mod.Funcs {
		if fn != nil && !rtSet[fn.Name] {
			collectCalls(fn.Body, nonRTCalls)
		}
	}
	var queue []string
	for name := range rtSet {
		queue = append(queue, name)
	}
	visited := make(map[string]bool)
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		fn := byName[cur]
		if fn == nil {
			continue
		}
		callees := make(map[string]bool)
		collectCalls(fn.Body, callees)
		for cname := range callees {
			callee := byName[cname]
			if callee == nil || rtSet[cname] {
				continue
			}
			if !nonRTCalls[cname] {
				callee.Body = stripTraceStmts(callee.Body)
				rtSet[cname] = true
				queue = append(queue, cname)
			}
		}
	}
}

func stripTraceStmts(stmts []ir.Stmt) []ir.Stmt {
	out := make([]ir.Stmt, 0, len(stmts))
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.TraceAppend:
			continue
		case *ir.LocalSet:
			s.Val = stripTraceExpr(s.Val)
			out = append(out, s)
		case *ir.Return:
			s.Val = stripTraceExpr(s.Val)
			out = append(out, s)
		case *ir.Fail:
			s.Val = stripTraceExpr(s.Val)
			out = append(out, s)
		case *ir.Eval:
			s.Expr = stripTraceExpr(s.Expr)
			out = append(out, s)
		case *ir.If:
			s.Cond = stripTraceExpr(s.Cond)
			s.Then = stripTraceStmts(s.Then)
			s.Else = stripTraceStmts(s.Else)
			out = append(out, s)
		case *ir.While:
			s.Cond = stripTraceExpr(s.Cond)
			s.Body = stripTraceStmts(s.Body)
			out = append(out, s)
		case *ir.ForRange:
			s.Start = stripTraceExpr(s.Start)
			s.End = stripTraceExpr(s.End)
			s.Body = stripTraceStmts(s.Body)
			out = append(out, s)
		case *ir.Switch:
			s.Scrutinee = stripTraceExpr(s.Scrutinee)
			for i := range s.Cases {
				s.Cases[i].Body = stripTraceStmts(s.Cases[i].Body)
			}
			s.Default = stripTraceStmts(s.Default)
			out = append(out, s)
		case *ir.Defer:
			s.Body = stripTraceStmts(s.Body)
			out = append(out, s)
		default:
			out = append(out, st)
		}
	}
	return out
}

func stripTraceExpr(e ir.Expr) ir.Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *ir.TryExpr:
		x.Operand = stripTraceExpr(x.Operand)
		x.TraceBuf = nil
		x.TraceTextOff = 0
		x.TraceTextLen = 0
		x.TraceText = ""
		return x
	case *ir.Unary:
		x.Operand = stripTraceExpr(x.Operand)
	case *ir.Binary:
		x.Left = stripTraceExpr(x.Left)
		x.Right = stripTraceExpr(x.Right)
	case *ir.Cast:
		x.Src = stripTraceExpr(x.Src)
	case *ir.Call:
		for i := range x.Args {
			x.Args[i] = stripTraceExpr(x.Args[i])
		}
	case *ir.ResultMake:
		x.Value = stripTraceExpr(x.Value)
	case *ir.ResultTag:
		x.Base = stripTraceExpr(x.Base)
	case *ir.ResultPayload:
		x.Base = stripTraceExpr(x.Base)
	}
	return e
}
