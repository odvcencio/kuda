package frontend

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// mapIterKind describes a structurally recognized open-addressed map layout.
type mapIterKind uint8

const (
	mapIterNone mapIterKind = iota
	mapIterSlots
	mapIterSoA
)

type mapIterSpec struct {
	kind      mapIterKind
	structDef *ir.StructDef
	deref     bool // true when source is &Map / &mut Map
	keyTy     ir.Type
	valTy     ir.Type
	arrLen    uint32 // for SoA fixed-size maps
}

// resolveMapIter inspects ty structurally for open-addressed map iteration:
//   - AoS slice layout: struct { slots: []Slot } where Slot has { key: K, state: u8, value: V }
//   - SoA array layout: struct { keys: [N]K, vals: [N]V, state: [N]u8 }
func (cf *CheckedFile) resolveMapIter(ty ir.Type) (mapIterSpec, bool) {
	deref := false
	base := ty
	if base.Kind == ir.TypeRef && base.Elem != nil {
		deref = true
		base = *base.Elem
	}
	if base.Kind != ir.TypeStruct {
		return mapIterSpec{}, false
	}
	sd := cf.Structs[base.Name]
	if sd == nil {
		return mapIterSpec{}, false
	}
	// Layout 1: slots: []MapSlot{ key, state, value }
	if sf, ok := sd.ByName["slots"]; ok && (sf.Type.Kind == ir.TypeSlice || sf.Type.Kind == ir.TypeArray) && sf.Type.Elem != nil && sf.Type.Elem.Kind == ir.TypeStruct {
		slotDef := cf.Structs[sf.Type.Elem.Name]
		if slotDef != nil {
			kf, okK := slotDef.ByName["key"]
			stf, okS := slotDef.ByName["state"]
			vf, okV := slotDef.ByName["value"]
			if okK && okS && okV && stf.Type.IsInteger() {
				return mapIterSpec{
					kind:      mapIterSlots,
					structDef: sd,
					deref:     deref,
					keyTy:     kf.Type,
					valTy:     vf.Type,
					arrLen:    sf.Type.ArrayLen,
				}, true
			}
		}
	}
	// Layout 2: keys: [N]K, vals: [N]V, state: [N]u8
	kf, okK := sd.ByName["keys"]
	vf, okV := sd.ByName["vals"]
	stf, okS := sd.ByName["state"]
	if okK && okV && okS &&
		kf.Type.Kind == ir.TypeArray && vf.Type.Kind == ir.TypeArray && stf.Type.Kind == ir.TypeArray &&
		kf.Type.Elem != nil && vf.Type.Elem != nil && stf.Type.Elem != nil && stf.Type.Elem.IsInteger() &&
		kf.Type.ArrayLen == vf.Type.ArrayLen && kf.Type.ArrayLen == stf.Type.ArrayLen {
		return mapIterSpec{
			kind:      mapIterSoA,
			structDef: sd,
			deref:     deref,
			keyTy:     *kf.Type.Elem,
			valTy:     *vf.Type.Elem,
			arrLen:    kf.Type.ArrayLen,
		}, true
	}
	return mapIterSpec{}, false
}

// checkTuplePatternDuplicates validates arity >= 2 and unique non-wildcard bindings.
func (c *checker) checkTuplePatternNames(pat *TuplePattern) bool {
	if pat == nil || len(pat.Names) < 2 {
		c.errf(pat.Pos, "KD3304", "destructure at least two elements, e.g. `let (a, b) = pair;`",
			"tuple pattern must bind at least two elements")
		return false
	}
	seen := make(map[string]bool, len(pat.Names))
	ok := true
	for _, name := range pat.Names {
		if name == "_" {
			continue
		}
		if seen[name] {
			c.errf(pat.Pos, "KD3304", "rename duplicate tuple binding "+name,
				"duplicate binding %q in tuple pattern", name)
			ok = false
		}
		seen[name] = true
	}
	return ok
}

func (c *checker) typeContainsLinear(ty ir.Type) bool {
	if ty.IsLinear() {
		return true
	}
	switch ty.Kind {
	case ir.TypeTuple:
		for _, f := range ty.Fields {
			if c.typeContainsLinear(f) {
				return true
			}
		}
	case ir.TypeArray:
		if ty.Elem != nil {
			return c.typeContainsLinear(*ty.Elem)
		}
	case ir.TypeStruct:
		if sd := c.cf.Structs[ty.Name]; sd != nil {
			for _, f := range sd.Fields {
				if c.typeContainsLinear(f.Type) {
					return true
				}
			}
		}
	}
	return false
}

func (c *checker) checkLetTuple(ctx *fnCheckCtx, s *LetStmt) {
	c.checkTuplePatternNames(s.Pattern)
	if s.Value == nil {
		c.errf(s.Pos, "KD3304", "provide a tuple expression on the right-hand side of `let (a, b) = ...`",
			"tuple destructuring requires an initializer")
		return
	}
	valTy, valDepth := c.checkExprWithDepth(s.Value, ctx, ir.TyInvalid)
	if valTy.Kind != ir.TypeTuple {
		if valTy.Kind != ir.TypeInvalid {
			c.errf(s.Pos, "KD3304", "destructure a tuple value matching the binding count",
				"cannot destructure non-tuple type %s", valTy)
		}
		for _, name := range s.Pattern.Names {
			if name == "_" {
				continue
			}
			b := &varBinding{
				name:       name,
				ty:         ir.TyInvalid,
				mutable:    s.Mutable || s.IsVar,
				pos:        s.Pos,
				arenaDepth: valDepth,
				declDepth:  ctx.curArena,
				borrow:     NewBorrowBinding(name, ctx.scope.level, BorrowValue{}, nil, false),
			}
			ctx.scope.vars[name] = b
			ctx.scope.order = append(ctx.scope.order, b)
		}
		return
	}
	if len(valTy.Fields) != len(s.Pattern.Names) {
		c.errf(s.Pos, "KD3304",
			fmt.Sprintf("tuple has %d elements; provide %d bindings", len(valTy.Fields), len(valTy.Fields)),
			"tuple destructuring mismatch: pattern has %d bindings, value has %d elements",
			len(s.Pattern.Names), len(valTy.Fields))
	}
	for i, name := range s.Pattern.Names {
		elemTy := ir.TyInvalid
		if i < len(valTy.Fields) {
			elemTy = valTy.Fields[i]
		}
		if name == "_" {
			if c.typeContainsLinear(elemTy) {
				c.errf(s.Pos, "KD3303", "bind linear value to a named variable and consume it explicitly",
					"cannot discard linear type %s with `_`", elemTy)
			}
			continue
		}
		b := &varBinding{
			name:       name,
			ty:         elemTy,
			mutable:    s.Mutable || s.IsVar,
			pos:        s.Pos,
			arenaDepth: valDepth,
			declDepth:  ctx.curArena,
			borrow:     NewBorrowBinding(name, ctx.scope.level, ctx.borrows[s.Value], c.borrowShape(elemTy), false),
		}
		ctx.scope.vars[name] = b
		ctx.scope.order = append(ctx.scope.order, b)
	}
	c.consumeIfLinearMove(ctx, s.Value)
}

func (c *checker) checkForTuple(ctx *fnCheckCtx, s *ForStmt, sc *scope) {
	c.checkTuplePatternNames(s.Pattern)
	iter := s.Iter
	iterTy, depth := c.checkExprWithDepth(iter, ctx, ir.TyInvalid)
	if view := c.iterationView(ctx, s, iterTy, depth); view != nil {
		iter = view
		iterTy = c.cf.ExprTypes[view]
	}

	var elemTypes []ir.Type
	if ms, ok := c.cf.resolveMapIter(iterTy); ok {
		if len(s.Pattern.Names) != 2 {
			c.errf(s.Pos, "KD3304", "use `for (k, v) in map` to iterate over map entries",
				"map iteration requires 2 bindings, got %d", len(s.Pattern.Names))
		}
		elemTypes = []ir.Type{ms.keyTy, ms.valTy}
	} else if (iterTy.Kind == ir.TypeSlice || iterTy.Kind == ir.TypeArray) && iterTy.Elem != nil && iterTy.Elem.Kind == ir.TypeTuple {
		if len(s.Pattern.Names) != len(iterTy.Elem.Fields) {
			c.errf(s.Pos, "KD3304",
				fmt.Sprintf("tuple element has %d fields; provide %d bindings", len(iterTy.Elem.Fields), len(iterTy.Elem.Fields)),
				"tuple loop binding mismatch: pattern has %d bindings, element has %d fields",
				len(s.Pattern.Names), len(iterTy.Elem.Fields))
		}
		elemTypes = iterTy.Elem.Fields
	} else if iterTy.Kind != ir.TypeInvalid && iterTy.Kind != ir.TypeAny {
		c.errf(s.Pos, "KD3304", "use `for (a, b) in xs` with a slice/array of tuples or a map",
			"cannot tuple-destructure elements of %s", iterTy)
	}

	for i, name := range s.Pattern.Names {
		et := ir.TyInvalid
		if i < len(elemTypes) {
			et = elemTypes[i]
		}
		if name == "_" {
			if c.typeContainsLinear(et) {
				c.errf(s.Pos, "KD3303", "bind linear value to a named variable and consume it explicitly",
					"cannot discard linear type %s with `_`", et)
			}
			continue
		}
		b := &varBinding{
			name:       name,
			ty:         et,
			pos:        s.Pos,
			arenaDepth: ctx.curArena,
			declDepth:  ctx.curArena,
		}
		b.borrow = NewBorrowBinding(name, sc.level, ctx.borrows[iter].Element(iterTy.Kind == ir.TypeSlice), c.borrowShape(et), false)
		sc.vars[name] = b
		sc.order = append(sc.order, b)
	}

	lockName := rootIdent(iter)
	if lockName != "" {
		ctx.lockIter(lockName)
		defer ctx.unlockIter(lockName)
	}

	parent := ctx.parallel
	if s.IsPar {
		ctx.parallel = NewParallelLoop(parent, sc.level, nil)
	}
	prev := ctx.scope
	ctx.scope = sc
	for _, sub := range s.Body.Stmts {
		c.checkStmt(ctx, sub)
	}
	c.checkLinearScopeExit(sc)
	ctx.scope = prev
	ctx.parallel = parent
}

func (l *lowerer) tupleFieldOffset(tupTy ir.Type, idx uint32) uint32 {
	fields, _, _, ok := ir.TupleLayout(tupTy, l.cf.PtrSize, l.cf.Structs, l.cf.Enums)
	if !ok || int(idx) >= len(fields) {
		return 0
	}
	return fields[idx].Offset
}

func (l *lowerer) lowerLetTuple(fc *fnLowerCtx, s *LetStmt) []ir.Stmt {
	val := l.lowerExpr(fc, s.Value)
	tupTy := val.Type()
	var out []ir.Stmt
	if len(fc.preStmts) > 0 {
		out = append(out, fc.preStmts...)
		fc.preStmts = nil
	}
	tmpID := fc.allocLocal("__tup", tupTy, false)
	out = append(out, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: val})
	for i, name := range s.Pattern.Names {
		if name == "_" {
			continue
		}
		elemTy := ir.TyInvalid
		if tupTy.Kind == ir.TypeTuple && i < len(tupTy.Fields) {
			elemTy = tupTy.Fields[i]
		}
		off := l.tupleFieldOffset(tupTy, uint32(i))
		id := fc.allocLocal(name, elemTy, s.Mutable || s.IsVar)
		out = append(out, &ir.LocalSet{
			Pos:     s.Pos,
			LocalID: id,
			Val: &ir.TupleGet{
				Base:   &ir.LocalGet{LocalID: tmpID, Ty: tupTy},
				Index:  uint32(i),
				Offset: off,
				Ty:     elemTy,
			},
		})
	}
	return out
}

func (l *lowerer) lowerForTuple(fc *fnLowerCtx, s *ForStmt) []ir.Stmt {
	iter := s.Iter
	if view := l.cf.iterationViews[s]; view != nil {
		iter = view
	}
	iterExpr := l.lowerExpr(fc, iter)
	iterTy := iterExpr.Type()
	var pre []ir.Stmt
	if len(fc.preStmts) > 0 {
		pre = append(pre, fc.preStmts...)
		fc.preStmts = nil
	}

	// Map iteration: skip empty (0) and tombstone (2) slots; yield live (1) entries.
	if ms, ok := l.cf.resolveMapIter(iterTy); ok {
		mapRef := iterExpr
		if ms.deref {
			tmpID := fc.allocLocal("__map_ref", iterTy, false)
			pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: iterExpr})
			mapRef = &ir.Unary{Op: "*", Operand: &ir.LocalGet{LocalID: tmpID, Ty: iterTy}, Ty: ir.StructType(ms.structDef.Name)}
		} else {
			switch iter.(type) {
			case *IdentExpr, *FieldExpr:
			default:
				tmpID := fc.allocLocal("__map_val", iterTy, false)
				pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: iterExpr})
				mapRef = &ir.LocalGet{LocalID: tmpID, Ty: iterTy}
			}
		}
		idxID := fc.allocLocal("__map_idx", ir.TyUsize, false)
		var endExpr ir.Expr
		var body []ir.Stmt

		if ms.kind == mapIterSlots {
			slotsField := ms.structDef.ByName["slots"]
			slotsRef := ir.Expr(&ir.FieldGet{Base: mapRef, Field: "slots", Offset: slotsField.Offset, Ty: slotsField.Type})
			slotsID := fc.allocLocal("__map_slots", slotsField.Type, false)
			pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: slotsID, Val: slotsRef})
			slotsLocal := &ir.LocalGet{LocalID: slotsID, Ty: slotsField.Type}
			if slotsField.Type.Kind == ir.TypeArray {
				endExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(slotsField.Type.ArrayLen)}
			} else {
				endExpr = &ir.SliceLen{Slice: slotsLocal}
			}
			slotTy := *slotsField.Type.Elem
			slotDef := l.cf.Structs[slotTy.Name]
			slotID := fc.allocLocal("__map_slot", slotTy, false)
			body = append(body, &ir.LocalSet{
				Pos:     s.Pos,
				LocalID: slotID,
				Val:     &ir.IndexGet{Base: slotsLocal, Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Ty: slotTy},
			})
			stateF := slotDef.ByName["state"]
			body = append(body, &ir.If{
				Pos: s.Pos,
				Cond: &ir.Binary{
					Op:    "!=",
					Left:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: slotID, Ty: slotTy}, Field: "state", Offset: stateF.Offset, Ty: stateF.Type},
					Right: &ir.ConstInt{Ty: stateF.Type, Val: 1},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Continue{Pos: s.Pos}},
			})
			if len(s.Pattern.Names) >= 1 && s.Pattern.Names[0] != "_" {
				kf := slotDef.ByName["key"]
				kID := fc.allocLocal(s.Pattern.Names[0], kf.Type, false)
				body = append(body, &ir.LocalSet{
					Pos:     s.Pos,
					LocalID: kID,
					Val:     &ir.FieldGet{Base: &ir.LocalGet{LocalID: slotID, Ty: slotTy}, Field: "key", Offset: kf.Offset, Ty: kf.Type},
				})
			}
			if len(s.Pattern.Names) >= 2 && s.Pattern.Names[1] != "_" {
				vf := slotDef.ByName["value"]
				vID := fc.allocLocal(s.Pattern.Names[1], vf.Type, false)
				body = append(body, &ir.LocalSet{
					Pos:     s.Pos,
					LocalID: vID,
					Val:     &ir.FieldGet{Base: &ir.LocalGet{LocalID: slotID, Ty: slotTy}, Field: "value", Offset: vf.Offset, Ty: vf.Type},
				})
			}
		} else {
			// SoA fixed-size map: keys: [N]K, vals: [N]V, state: [N]u8
			stateF := ms.structDef.ByName["state"]
			keysF := ms.structDef.ByName["keys"]
			valsF := ms.structDef.ByName["vals"]
			endExpr = &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(ms.arrLen)}
			idxGet := &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}
			stateGet := &ir.IndexGet{
				Base:  &ir.FieldGet{Base: mapRef, Field: "state", Offset: stateF.Offset, Ty: stateF.Type},
				Index: idxGet,
				Ty:    *stateF.Type.Elem,
			}
			body = append(body, &ir.If{
				Pos: s.Pos,
				Cond: &ir.Binary{
					Op:    "!=",
					Left:  stateGet,
					Right: &ir.ConstInt{Ty: *stateF.Type.Elem, Val: 1},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Continue{Pos: s.Pos}},
			})
			if len(s.Pattern.Names) >= 1 && s.Pattern.Names[0] != "_" {
				kID := fc.allocLocal(s.Pattern.Names[0], ms.keyTy, false)
				body = append(body, &ir.LocalSet{
					Pos:     s.Pos,
					LocalID: kID,
					Val: &ir.IndexGet{
						Base:  &ir.FieldGet{Base: mapRef, Field: "keys", Offset: keysF.Offset, Ty: keysF.Type},
						Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
						Ty:    ms.keyTy,
					},
				})
			}
			if len(s.Pattern.Names) >= 2 && s.Pattern.Names[1] != "_" {
				vID := fc.allocLocal(s.Pattern.Names[1], ms.valTy, false)
				body = append(body, &ir.LocalSet{
					Pos:     s.Pos,
					LocalID: vID,
					Val: &ir.IndexGet{
						Base:  &ir.FieldGet{Base: mapRef, Field: "vals", Offset: valsF.Offset, Ty: valsF.Type},
						Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize},
						Ty:    ms.valTy,
					},
				})
			}
		}
		body = append(body, l.lowerBlock(fc, s.Body, false)...)
		return append(pre, &ir.ForRange{
			Pos:       s.Pos,
			ItemID:    idxID,
			Start:     &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
			End:       endExpr,
			Inclusive: false,
			Parallel:  s.IsPar,
			Body:      body,
		})
	}

	// Slice/array of tuples.
	iterRef := iterExpr
	if iterTy.Kind == ir.TypeArray {
		switch iter.(type) {
		case *IdentExpr, *FieldExpr:
		default:
			tmpID := fc.allocLocal("__for_tup_iter", iterTy, false)
			pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: iterExpr})
			iterRef = &ir.LocalGet{LocalID: tmpID, Ty: iterTy}
		}
	} else {
		tmpID := fc.allocLocal("__for_tup_iter", iterTy, false)
		pre = append(pre, &ir.LocalSet{Pos: s.Pos, LocalID: tmpID, Val: iterExpr})
		iterRef = &ir.LocalGet{LocalID: tmpID, Ty: iterTy}
	}
	idxID := fc.allocLocal("__for_tup_idx", ir.TyUsize, false)
	elemTy := ir.TyInvalid
	if iterTy.Elem != nil {
		elemTy = *iterTy.Elem
	}
	tupID := fc.allocLocal("__for_tup_el", elemTy, false)
	body := []ir.Stmt{
		&ir.LocalSet{
			Pos:     s.Pos,
			LocalID: tupID,
			Val:     &ir.IndexGet{Base: iterRef, Index: &ir.LocalGet{LocalID: idxID, Ty: ir.TyUsize}, Ty: elemTy},
		},
	}
	for i, name := range s.Pattern.Names {
		if name == "_" {
			continue
		}
		ft := ir.TyInvalid
		if elemTy.Kind == ir.TypeTuple && i < len(elemTy.Fields) {
			ft = elemTy.Fields[i]
		}
		id := fc.allocLocal(name, ft, false)
		body = append(body, &ir.LocalSet{
			Pos:     s.Pos,
			LocalID: id,
			Val: &ir.TupleGet{
				Base:   &ir.LocalGet{LocalID: tupID, Ty: elemTy},
				Index:  uint32(i),
				Offset: l.tupleFieldOffset(elemTy, uint32(i)),
				Ty:     ft,
			},
		})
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
}
