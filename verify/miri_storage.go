package verify

import "github.com/odvcencio/kuda/ir"

// A value assignment owns its records and arrays. A borrowed view copies
// only its descriptor. Preserve prior storage for aliases to the destination.
func (vm *miriVM) store(old, v MiriValue, t ir.Type) MiriValue {
	if v.Kind == MiriUninit {
		return v
	}
	if !miriAggregate(t) {
		if t.IsFloat() && (v.Kind == MiriInt || v.Kind == MiriUint || v.Kind == MiriFloat) {
			return castMiriValue(v, t)
		}
		if t.Kind != ir.TypeInvalid && t.Kind != ir.TypeAny {
			v.Ty = t
		}
		return v
	}
	src := vm.allocs[v.AllocID]
	if src == nil || src.freed || v.AllocID == old.AllocID {
		return v
	}
	dst := vm.allocs[old.AllocID]
	if dst == nil || dst.freed || dst.size != src.size || !old.Ty.Equal(t) {
		dst = vm.newAlloc(src.size, 0, true)
	}
	copy(dst.data, src.data)
	copy(dst.initBytes, src.initBytes)
	if src.slots != nil {
		if len(dst.slots) != len(src.slots) {
			dst.slots = make([]MiriValue, len(src.slots))
		}
		for i, elem := range src.slots {
			dst.slots[i] = vm.store(dst.slots[i], elem, elem.Ty)
		}
	}
	if src.fields != nil {
		if dst.fields == nil {
			dst.fields = make(map[string]MiriValue, len(src.fields))
		}
		for name := range dst.fields {
			if _, ok := src.fields[name]; !ok {
				delete(dst.fields, name)
			}
		}
		for name, field := range src.fields {
			dst.fields[name] = vm.store(dst.fields[name], field, field.Ty)
		}
	}
	v.AllocID = dst.id
	v.ArenaGen = dst.arenaGen
	v.BorrowTag = dst.borrows[0].tag
	v.Ty = t
	return v
}

// Initialize a global on first access. Evaluations get separate storage,
// while calls within one evaluation see each other's updates.
func (vm *miriVM) global(id int, fn string, pos ir.Pos) (MiriValue, bool) {
	if v, ok := vm.slot(&vm.globals, id); ok {
		return v, true
	}
	for _, g := range vm.mod.Globals {
		if g.ID != id {
			continue
		}
		t := g.Type
		if t.Kind == ir.TypeSlice && t.Elem != nil && t.Elem.Kind == ir.TypeU8 && len(g.InitBytes) != 0 {
			v := vm.byteView(g.InitBytes, t)
			vm.globals.locals[id] = v
			return v, true
		}
		v := vm.zeroValue(t)
		switch {
		case t.Kind == ir.TypeBool:
			v.Bool = g.InitU64 != 0
		case t.IsFloat():
			v = miriFloat(g.InitF64, t)
		case t.Kind == ir.TypeStr:
			v.Str = g.InitStr
		case t.IsInteger() || t.IsUnit():
			v = castMiriValue(MiriValue{Kind: MiriUint, Uint: g.InitU64}, t)
		}
		vm.globals.locals[id] = v
		return v, true
	}
	vm.fail(DiagMIRIUB, "unknown_global", fn, pos, "unknown global %d", id)
	return MiriValue{}, false
}

func miriAggregate(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeArray, ir.TypeStruct, ir.TypeResult, ir.TypeOptional, ir.TypeEnum:
		return true
	}
	return false
}

// Use the destination type for implicit array-to-slice conversions.
func (vm *miriVM) storeSlot(old, v MiriValue) MiriValue {
	t := old.Ty
	if t.Kind == ir.TypeInvalid {
		t = v.Ty
	}
	return vm.store(old, v, t)
}

func (vm *miriVM) checkWrite(fn string, pos ir.Pos, a *miriAlloc, v MiriValue) bool {
	if vm.cfg.StrictAliasing && v.Ty.Kind == ir.TypeRef && (!v.IsMut || !v.Ty.Mutable) {
		vm.fail(DiagMIRIAlias, "aliasing_violation", fn, pos, "write through shared reference on allocation %d", a.id)
		return false
	}
	return vm.checkBorrowAccess(fn, pos, a, v.BorrowTag, true)
}

// Once a scalar is borrowed, reads through the binding and through its
// address must continue to see the same storage.
func (vm *miriVM) slot(fr *miriFrame, id int) (MiriValue, bool) {
	if aid, ok := fr.boxes[id]; ok {
		a := vm.allocs[aid]
		if a == nil || len(a.slots) == 0 || !a.initBytes[0] {
			return MiriValue{}, false
		}
		return a.slots[0], true
	}
	v, ok := fr.locals[id]
	return v, ok
}

func (vm *miriVM) assign(fr *miriFrame, id int, v MiriValue) {
	fr.locals[id] = v
	if aid, ok := fr.boxes[id]; ok {
		a := vm.allocs[aid]
		a.data[0] = asInt64(v)
		a.slots[0] = v
		a.initBytes[0] = v.Kind != MiriUninit
	}
}

func (vm *miriVM) byteView(data []byte, t ir.Type) MiriValue {
	a := vm.newAlloc(int64(len(data)), 0, true)
	a.slots = make([]MiriValue, len(data))
	for i, b := range data {
		a.data[i] = int64(b)
		a.slots[i] = MiriValue{Kind: MiriUint, Uint: uint64(b), Int: int64(b), Ty: ir.TyU8}
	}
	return MiriValue{Kind: MiriSlice, AllocID: a.id, SliceLen: a.size, BorrowTag: a.borrows[0].tag, IsMut: t.Mutable, Ty: t}
}
