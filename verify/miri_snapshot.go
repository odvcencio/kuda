package verify

import (
	"maps"
	"slices"

	"github.com/odvcencio/kuda/ir"
)

// MiriSnapshot owns the result of one evaluation. Value carries the type,
// scalar value or enum tag. Fields contain only the active payload. Items
// contain the visible range of an array or slice. No VM address escapes.
type MiriSnapshot struct {
	Value  MiriValue
	Fields map[string]MiriSnapshot
	Items  []MiriSnapshot
}

// Copy while the interpreter still owns its allocations. Charge each node
// to the same step budget as the call. Reserve capacity for unvisited
// siblings before descending. A cycle must never allocate the entire
// remaining budget again at each level.
func (vm *miriVM) snapshot(fn *ir.Func, v MiriValue, depth, pending int) (MiriSnapshot, bool) {
	var out MiriSnapshot
	if !vm.tick(fn.Name, fn.Pos) || !vm.checkInitialized(fn.Name, fn.Pos, v, "return value") {
		return out, false
	}
	reject := func(reason string) (MiriSnapshot, bool) {
		vm.fail(DiagMIRIUB, "snapshot", fn.Name, fn.Pos, "cannot copy %s result: %s", v.Ty, reason)
		return MiriSnapshot{}, false
	}
	if depth > 128 {
		return reject("nested value exceeds 128 levels")
	}
	out.Value = MiriValue{Ty: v.Ty, Kind: v.Kind}
	switch v.Kind {
	case MiriBool, MiriInt, MiriUint, MiriFloat, MiriStr, MiriVoid:
		out.Value.Bool, out.Value.Int, out.Value.Uint, out.Value.Float, out.Value.Str = v.Bool, v.Int, v.Uint, v.Float, v.Str
		return out, true
	case MiriEnum:
		if !vm.checkEnumValid(fn.Name, fn.Pos, v.EnumName, v.Discrim) {
			return out, false
		}
		out.Value.EnumName, out.Value.Discrim, out.Value.Int = v.EnumName, v.Discrim, v.Discrim
		if v.AllocID == 0 {
			return out, true
		}
	case MiriPtr:
		switch v.Ty.Kind {
		case ir.TypeStruct, ir.TypeOptional, ir.TypeResult:
		default:
			return reject("pointer or reference")
		}
	case MiriSlice:
		if v.Ty.Kind != ir.TypeSlice && v.Ty.Kind != ir.TypeArray || v.Ty.Elem == nil {
			return reject("missing element type")
		}
	default:
		return reject("unsupported value")
	}
	a, ok := vm.checkAllocAlive(fn.Name, fn.Pos, v)
	if !ok || !vm.checkBorrowAccess(fn.Name, fn.Pos, a, v.BorrowTag, false) {
		return out, false
	}
	available := vm.cfg.MaxSteps - vm.steps - pending
	if v.Kind == MiriSlice {
		if v.Offset < 0 || v.Offset > a.size || v.SliceLen < 0 || v.SliceLen > a.size-v.Offset {
			return reject("slice outside its storage")
		}
		if v.SliceLen > int64(available) {
			return reject("slice exceeds remaining step budget")
		}
		out.Items = make([]MiriSnapshot, v.SliceLen)
		out.Value.SliceLen = v.SliceLen
		for j := range out.Items {
			i := v.Offset + int64(j)
			if !a.initBytes[i] {
				return reject("uninitialized element")
			}
			var elem MiriValue
			if a.slots != nil {
				elem = a.slots[i]
			} else {
				elem = castMiriValue(MiriValue{Kind: MiriInt, Int: a.data[i], Ty: ir.TyI64}, *v.Ty.Elem)
			}
			if out.Items[j], ok = vm.snapshot(fn, elem, depth+1, pending+len(out.Items)-j-1); !ok {
				return MiriSnapshot{}, false
			}
		}
		return out, true
	}
	if a.fields == nil {
		return reject("missing aggregate storage")
	}
	if len(a.fields) > available {
		return reject("fields exceed remaining step budget")
	}
	out.Fields = make(map[string]MiriSnapshot, len(a.fields))
	for i, name := range slices.Sorted(maps.Keys(a.fields)) {
		field, ok := vm.snapshot(fn, a.fields[name], depth+1, pending+len(a.fields)-i-1)
		if !ok {
			return MiriSnapshot{}, false
		}
		out.Fields[name] = field
	}
	return out, true
}
