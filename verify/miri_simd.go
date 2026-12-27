package verify

import (
	"math"

	"github.com/odvcencio/kuda/ir"
)

func (vm *miriVM) allocVecSlots(n int, ty ir.Type, vals []MiriValue) MiriValue {
	a := vm.newAlloc(int64(n), 0, true)
	a.slots = make([]MiriValue, n)
	for i := 0; i < n; i++ {
		if i < len(vals) {
			a.slots[i] = vals[i]
		}
	}
	return MiriValue{
		Kind:      MiriSlice,
		AllocID:   a.id,
		SliceLen:  int64(n),
		BorrowTag: a.borrows[0].tag,
		IsMut:     true,
		Ty:        ty,
	}
}

func (vm *miriVM) miriVecElemVal(elem ir.Type, v MiriValue) MiriValue {
	switch elem.Kind {
	case ir.TypeF32:
		return MiriValue{Kind: MiriFloat, Float: float64(float32(asFloat64(v))), Ty: elem}
	case ir.TypeF64:
		return MiriValue{Kind: MiriFloat, Float: asFloat64(v), Ty: elem}
	case ir.TypeI8:
		x := int8(asInt64(v))
		return MiriValue{Kind: MiriInt, Int: int64(x), Ty: elem}
	case ir.TypeU8:
		x := uint8(asUint64(v))
		return MiriValue{Kind: MiriUint, Uint: uint64(x), Int: int64(x), Ty: elem}
	case ir.TypeI16:
		x := int16(asInt64(v))
		return MiriValue{Kind: MiriInt, Int: int64(x), Ty: elem}
	case ir.TypeU16:
		x := uint16(asUint64(v))
		return MiriValue{Kind: MiriUint, Uint: uint64(x), Int: int64(x), Ty: elem}
	case ir.TypeI32:
		x := int32(asInt64(v))
		return MiriValue{Kind: MiriInt, Int: int64(x), Ty: elem}
	case ir.TypeU32:
		x := uint32(asUint64(v))
		return MiriValue{Kind: MiriUint, Uint: uint64(x), Int: int64(x), Ty: elem}
	case ir.TypeI64:
		return MiriValue{Kind: MiriInt, Int: asInt64(v), Ty: elem}
	case ir.TypeU64:
		u := asUint64(v)
		return MiriValue{Kind: MiriUint, Uint: u, Int: int64(u), Ty: elem}
	default:
		return v
	}
}

func asUint64(v MiriValue) uint64 {
	if v.Kind == MiriUint {
		return v.Uint
	}
	if v.Kind == MiriFloat {
		return uint64(v.Float)
	}
	return uint64(v.Int)
}

func asFloat64(v MiriValue) float64 {
	if v.Kind == MiriFloat {
		return v.Float
	}
	if v.Kind == MiriUint {
		return float64(v.Uint)
	}
	return float64(v.Int)
}

func miriFloatMin(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	if a == 0 && b == 0 {
		if math.Signbit(a) || math.Signbit(b) {
			return math.Copysign(0, -1)
		}
		return 0
	}
	if b < a {
		return b
	}
	return a
}

func miriFloatMax(a, b float64) float64 {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	if a == 0 && b == 0 {
		if math.Signbit(a) && math.Signbit(b) {
			return math.Copysign(0, -1)
		}
		return 0
	}
	if b > a {
		return b
	}
	return a
}

func miriSatOp(elem ir.Type, op string, a, b MiriValue) MiriValue {
	if elem.IsSigned() {
		ai, bi := asInt64(a), asInt64(b)
		var lo, hi int64
		switch elem.Kind {
		case ir.TypeI8:
			lo, hi = math.MinInt8, math.MaxInt8
		case ir.TypeI16:
			lo, hi = math.MinInt16, math.MaxInt16
		case ir.TypeI32:
			lo, hi = math.MinInt32, math.MaxInt32
		case ir.TypeI64:
			lo, hi = math.MinInt64, math.MaxInt64
		}
		var r int64
		switch op {
		case "sat_add":
			if bi > 0 && ai > hi-bi {
				r = hi
			} else if bi < 0 && ai < lo-bi {
				r = lo
			} else {
				r = ai + bi
			}
		case "sat_sub":
			if bi < 0 && ai > hi+bi {
				r = hi
			} else if bi > 0 && ai < lo+bi {
				r = lo
			} else {
				r = ai - bi
			}
		case "sat_mul":
			if ai != 0 && bi != 0 {
				if (ai == math.MinInt64 && bi == -1) || (bi == math.MinInt64 && ai == -1) {
					r = hi
				} else {
					p := ai * bi
					if p/ai != bi || p < lo || p > hi {
						if (ai < 0) != (bi < 0) {
							r = lo
						} else {
							r = hi
						}
					} else {
						r = p
					}
				}
			}
		}
		return MiriValue{Kind: MiriInt, Int: r, Ty: elem}
	}
	au, bu := asUint64(a), asUint64(b)
	var hi uint64
	switch elem.Kind {
	case ir.TypeU8:
		hi = math.MaxUint8
	case ir.TypeU16:
		hi = math.MaxUint16
	case ir.TypeU32:
		hi = math.MaxUint32
	case ir.TypeU64:
		hi = math.MaxUint64
	}
	var r uint64
	switch op {
	case "sat_add":
		if au > hi-bu {
			r = hi
		} else {
			r = au + bu
		}
	case "sat_sub":
		if au < bu {
			r = 0
		} else {
			r = au - bu
		}
	case "sat_mul":
		if au != 0 && bu > hi/au {
			r = hi
		} else {
			r = au * bu
		}
	}
	return MiriValue{Kind: MiriUint, Uint: r, Int: int64(r), Ty: elem}
}

func (vm *miriVM) miriReadSlot(a *miriAlloc, idx int64, ty ir.Type) MiriValue {
	if a.slots != nil {
		return a.slots[idx]
	}
	if ty.IsUnsigned() {
		return MiriValue{Kind: MiriUint, Uint: uint64(a.data[idx]), Int: a.data[idx], Ty: ty}
	}
	return MiriValue{Kind: MiriInt, Int: a.data[idx], Ty: ty}
}

func (vm *miriVM) evalSimdOp(fr *miriFrame, x *ir.SimdOp, pos ir.Pos) (MiriValue, bool) {
	fn := fr.fn
	args := make([]MiriValue, len(x.Args))
	for i, a := range x.Args {
		v, ok := vm.evalExpr(fr, a, pos)
		if !ok {
			return MiriValue{}, false
		}
		args[i] = v
	}
	switch x.Op {
	case "splat":
		if !x.Ty.IsVector() {
			return MiriValue{Kind: MiriFloat, Float: asFloat64(args[0]), Ty: x.Ty}, true
		}
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		lane := vm.miriVecElemVal(elem, args[0])
		vals := make([]MiriValue, n)
		for i := range vals {
			vals[i] = lane
		}
		return vm.allocVecSlots(n, x.Ty, vals), true

	case "make":
		if !x.Ty.IsVector() {
			return MiriValue{Ty: x.Ty}, true
		}
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		vals := make([]MiriValue, n)
		for i := 0; i < n && i < len(args); i++ {
			vals[i] = vm.miriVecElemVal(elem, args[i])
		}
		return vm.allocVecSlots(n, x.Ty, vals), true

	case "load":
		if !x.Ty.IsVector() {
			return MiriValue{Ty: x.Ty}, true
		}
		src, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		off := asInt64(args[1])
		n := int64(x.Ty.ArrayLen)
		limit := src.size
		if args[0].Kind == MiriSlice && args[0].SliceLen < limit {
			limit = args[0].SliceLen
		}
		if off < 0 || off+n > limit {
			vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "KD8001: simd.load [%d..%d) out of bounds [0, %d)", off, off+n, limit)
			return MiriValue{}, false
		}
		elem := *x.Ty.Elem
		vals := make([]MiriValue, n)
		for i := int64(0); i < n; i++ {
			vals[i] = vm.miriReadSlot(src, args[0].Offset+off+i, elem)
		}
		return vm.allocVecSlots(int(n), x.Ty, vals), true

	case "store":
		dst, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		off := asInt64(args[1])
		valA, ok := vm.checkAllocAlive(fn.Name, pos, args[2])
		if !ok {
			return MiriValue{}, false
		}
		n := valA.size
		limit := dst.size
		if args[0].Kind == MiriSlice && args[0].SliceLen < limit {
			limit = args[0].SliceLen
		}
		if off < 0 || off+n > limit {
			vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "KD8001: simd.store [%d..%d) out of bounds [0, %d)", off, off+n, limit)
			return MiriValue{}, false
		}
		for i := int64(0); i < n; i++ {
			abs := args[0].Offset + off + i
			dst.initBytes[abs] = true
			if dst.slots != nil {
				dst.slots[abs] = valA.slots[i]
			} else {
				dst.data[abs] = asInt64(valA.slots[i])
			}
		}
		return MiriValue{Kind: MiriVoid, Ty: ir.TyVoid}, true

	case "add", "sub", "mul", "div", "sat_add", "sat_sub", "sat_mul":
		if !x.Ty.IsVector() {
			return MiriValue{Ty: x.Ty}, true
		}
		aA, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		bA, ok := vm.checkAllocAlive(fn.Name, pos, args[1])
		if !ok {
			return MiriValue{}, false
		}
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		vals := make([]MiriValue, n)
		for i := 0; i < n; i++ {
			av, bv := aA.slots[i], bA.slots[i]
			if len(x.Op) > 4 && x.Op[:4] == "sat_" {
				vals[i] = miriSatOp(elem, x.Op, av, bv)
				continue
			}
			if elem.IsFloat() {
				af, bf := asFloat64(av), asFloat64(bv)
				var rf float64
				switch x.Op {
				case "add":
					rf = af + bf
				case "sub":
					rf = af - bf
				case "mul":
					rf = af * bf
				case "div":
					rf = af / bf
				}
				vals[i] = vm.miriVecElemVal(elem, MiriValue{Kind: MiriFloat, Float: rf, Ty: elem})
			} else {
				if x.Op == "div" && asInt64(bv) == 0 {
					vm.fail(DiagMIRIUB, "div_zero", fn.Name, pos, "division by zero in SIMD lane %d", i)
					return MiriValue{}, false
				}
				var r MiriValue
				if elem.IsUnsigned() {
					au, bu := asUint64(av), asUint64(bv)
					switch x.Op {
					case "add":
						r = MiriValue{Kind: MiriUint, Uint: au + bu, Ty: elem}
					case "sub":
						r = MiriValue{Kind: MiriUint, Uint: au - bu, Ty: elem}
					case "mul":
						r = MiriValue{Kind: MiriUint, Uint: au * bu, Ty: elem}
					case "div":
						r = MiriValue{Kind: MiriUint, Uint: au / bu, Ty: elem}
					}
				} else {
					ai, bi := asInt64(av), asInt64(bv)
					switch x.Op {
					case "add":
						r = MiriValue{Kind: MiriInt, Int: ai + bi, Ty: elem}
					case "sub":
						r = MiriValue{Kind: MiriInt, Int: ai - bi, Ty: elem}
					case "mul":
						r = MiriValue{Kind: MiriInt, Int: ai * bi, Ty: elem}
					case "div":
						r = MiriValue{Kind: MiriInt, Int: ai / bi, Ty: elem}
					}
				}
				vals[i] = vm.miriVecElemVal(elem, r)
			}
		}
		return vm.allocVecSlots(n, x.Ty, vals), true

	case "eq", "ne", "lt", "le", "gt", "ge":
		aA, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		bA, ok := vm.checkAllocAlive(fn.Name, pos, args[1])
		if !ok {
			return MiriValue{}, false
		}
		n := int(x.Ty.ArrayLen)
		elem := *x.Args[0].Type().Elem
		vals := make([]MiriValue, n)
		for i := 0; i < n; i++ {
			var hit bool
			if elem.IsFloat() {
				af, bf := asFloat64(aA.slots[i]), asFloat64(bA.slots[i])
				switch x.Op {
				case "eq":
					hit = af == bf
				case "ne":
					hit = af != bf
				case "lt":
					hit = af < bf
				case "le":
					hit = af <= bf
				case "gt":
					hit = af > bf
				case "ge":
					hit = af >= bf
				}
			} else if elem.IsUnsigned() {
				au, bu := asUint64(aA.slots[i]), asUint64(bA.slots[i])
				switch x.Op {
				case "eq":
					hit = au == bu
				case "ne":
					hit = au != bu
				case "lt":
					hit = au < bu
				case "le":
					hit = au <= bu
				case "gt":
					hit = au > bu
				case "ge":
					hit = au >= bu
				}
			} else {
				ai, bi := asInt64(aA.slots[i]), asInt64(bA.slots[i])
				switch x.Op {
				case "eq":
					hit = ai == bi
				case "ne":
					hit = ai != bi
				case "lt":
					hit = ai < bi
				case "le":
					hit = ai <= bi
				case "gt":
					hit = ai > bi
				case "ge":
					hit = ai >= bi
				}
			}
			var byteVal uint64
			if hit {
				byteVal = 0xff
			}
			vals[i] = MiriValue{Kind: MiriUint, Uint: byteVal, Int: int64(byteVal), Ty: ir.TyU8}
		}
		return vm.allocVecSlots(n, x.Ty, vals), true

	case "select":
		mA, ok1 := vm.checkAllocAlive(fn.Name, pos, args[0])
		aA, ok2 := vm.checkAllocAlive(fn.Name, pos, args[1])
		bA, ok3 := vm.checkAllocAlive(fn.Name, pos, args[2])
		if !ok1 || !ok2 || !ok3 {
			return MiriValue{}, false
		}
		n := int(x.Ty.ArrayLen)
		vals := make([]MiriValue, n)
		for i := 0; i < n; i++ {
			if asUint64(mA.slots[i]) != 0 {
				vals[i] = aA.slots[i]
			} else {
				vals[i] = bA.slots[i]
			}
		}
		return vm.allocVecSlots(n, x.Ty, vals), true

	case "any":
		mA, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		for i := int64(0); i < mA.size; i++ {
			if asUint64(mA.slots[i]) != 0 {
				return MiriValue{Kind: MiriBool, Bool: true, Ty: ir.TyBool}, true
			}
		}
		return MiriValue{Kind: MiriBool, Bool: false, Ty: ir.TyBool}, true

	case "all":
		mA, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		for i := int64(0); i < mA.size; i++ {
			if asUint64(mA.slots[i]) == 0 {
				return MiriValue{Kind: MiriBool, Bool: false, Ty: ir.TyBool}, true
			}
		}
		return MiriValue{Kind: MiriBool, Bool: true, Ty: ir.TyBool}, true

	case "count":
		mA, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		var cnt uint64
		for i := int64(0); i < mA.size; i++ {
			if asUint64(mA.slots[i]) != 0 {
				cnt++
			}
		}
		return MiriValue{Kind: MiriUint, Uint: cnt, Int: int64(cnt), Ty: ir.TyU32}, true

	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		vA, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
		if !ok {
			return MiriValue{}, false
		}
		elem := *x.Args[0].Type().Elem
		acc := vA.slots[0]
		for i := int64(1); i < vA.size; i++ {
			cur := vA.slots[i]
			switch x.Op {
			case "reduce_add":
				if elem.IsFloat() {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriFloat, Float: asFloat64(acc) + asFloat64(cur), Ty: elem})
				} else if elem.IsUnsigned() {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriUint, Uint: asUint64(acc) + asUint64(cur), Ty: elem})
				} else {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriInt, Int: asInt64(acc) + asInt64(cur), Ty: elem})
				}
			case "reduce_mul":
				if elem.IsFloat() {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriFloat, Float: asFloat64(acc) * asFloat64(cur), Ty: elem})
				} else if elem.IsUnsigned() {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriUint, Uint: asUint64(acc) * asUint64(cur), Ty: elem})
				} else {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriInt, Int: asInt64(acc) * asInt64(cur), Ty: elem})
				}
			case "reduce_min":
				if elem.IsFloat() {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriFloat, Float: miriFloatMin(asFloat64(acc), asFloat64(cur)), Ty: elem})
				} else if elem.IsUnsigned() {
					if asUint64(cur) < asUint64(acc) {
						acc = cur
					}
				} else {
					if asInt64(cur) < asInt64(acc) {
						acc = cur
					}
				}
			case "reduce_max":
				if elem.IsFloat() {
					acc = vm.miriVecElemVal(elem, MiriValue{Kind: MiriFloat, Float: miriFloatMax(asFloat64(acc), asFloat64(cur)), Ty: elem})
				} else if elem.IsUnsigned() {
					if asUint64(cur) > asUint64(acc) {
						acc = cur
					}
				} else {
					if asInt64(cur) > asInt64(acc) {
						acc = cur
					}
				}
			}
		}
		return acc, true

	case "gather":
		xsA, ok1 := vm.checkAllocAlive(fn.Name, pos, args[0])
		ixA, ok2 := vm.checkAllocAlive(fn.Name, pos, args[1])
		mA, ok3 := vm.checkAllocAlive(fn.Name, pos, args[2])
		fA, ok4 := vm.checkAllocAlive(fn.Name, pos, args[3])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return MiriValue{}, false
		}
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		limit := xsA.size
		if args[0].Kind == MiriSlice && args[0].SliceLen < limit {
			limit = args[0].SliceLen
		}
		vals := make([]MiriValue, n)
		for i := 0; i < n; i++ {
			if asUint64(mA.slots[i]) != 0 {
				idx := int64(asUint64(vm.miriReadSlot(ixA, int64(i), ir.TyU32)))
				if idx < 0 || idx >= limit {
					vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "KD8001: simd.gather index %d out of bounds [0, %d)", idx, limit)
					return MiriValue{}, false
				}
				vals[i] = vm.miriReadSlot(xsA, args[0].Offset+idx, elem)
			} else {
				vals[i] = fA.slots[i]
			}
		}
		return vm.allocVecSlots(n, x.Ty, vals), true

	case "shuffle":
		aA, ok1 := vm.checkAllocAlive(fn.Name, pos, args[0])
		bA, ok2 := vm.checkAllocAlive(fn.Name, pos, args[1])
		if !ok1 || !ok2 {
			return MiriValue{}, false
		}
		n := int(x.Ty.ArrayLen)
		vals := make([]MiriValue, n)
		for i := 0; i < n; i++ {
			lane := 0
			if i < len(x.Indices) {
				lane = int(x.Indices[i])
			}
			if lane < n {
				vals[i] = aA.slots[lane]
			} else {
				vals[i] = bA.slots[lane-n]
			}
		}
		return vm.allocVecSlots(n, x.Ty, vals), true
	}
	return MiriValue{Ty: x.Ty}, true
}

func (vm *miriVM) execSimdStore(fr *miriFrame, st *ir.SimdStore) bool {
	fn := fr.fn
	base, ok1 := vm.evalExpr(fr, st.Base, st.Pos)
	idxV, ok2 := vm.evalExpr(fr, st.Index, st.Pos)
	valV, ok3 := vm.evalExpr(fr, st.Value, st.Pos)
	maskV, ok4 := vm.evalExpr(fr, st.Mask, st.Pos)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return false
	}
	dst, ok1 := vm.checkAllocAlive(fn.Name, st.Pos, base)
	valA, ok2 := vm.checkAllocAlive(fn.Name, st.Pos, valV)
	mA, ok3 := vm.checkAllocAlive(fn.Name, st.Pos, maskV)
	if !ok1 || !ok2 || !ok3 {
		return false
	}
	n := valA.size
	limit := dst.size
	if base.Kind == MiriSlice && base.SliceLen < limit {
		limit = base.SliceLen
	}
	if st.Index.Type().Kind == ir.TypeArray {
		ixA, ok := vm.checkAllocAlive(fn.Name, st.Pos, idxV)
		if !ok {
			return false
		}
		// Pass 1: validate all active indices before writing!
		for i := int64(0); i < n; i++ {
			if asUint64(mA.slots[i]) != 0 {
				idx := int64(asUint64(vm.miriReadSlot(ixA, i, ir.TyU32)))
				if idx < 0 || idx >= limit {
					vm.fail(DiagMIRIUB, "oob", fn.Name, st.Pos, "KD8001: simd.scatter index %d out of bounds [0, %d)", idx, limit)
					return false
				}
			}
		}
		// Pass 2: ascending write so highest active lane wins duplicates.
		for i := int64(0); i < n; i++ {
			if asUint64(mA.slots[i]) != 0 {
				idx := int64(asUint64(vm.miriReadSlot(ixA, i, ir.TyU32)))
				abs := base.Offset + idx
				dst.initBytes[abs] = true
				if dst.slots != nil {
					dst.slots[abs] = valA.slots[i]
				} else {
					dst.data[abs] = asInt64(valA.slots[i])
				}
			}
		}
		return true
	}
	off := asInt64(idxV)
	for i := int64(0); i < n; i++ {
		if asUint64(mA.slots[i]) != 0 && (off+i < 0 || off+i >= limit) {
			vm.fail(DiagMIRIUB, "oob", fn.Name, st.Pos, "KD8001: simd.store_masked index %d out of bounds [0, %d)", off+i, limit)
			return false
		}
	}
	for i := int64(0); i < n; i++ {
		if asUint64(mA.slots[i]) != 0 {
			abs := base.Offset + off + i
			dst.initBytes[abs] = true
			if dst.slots != nil {
				dst.slots[abs] = valA.slots[i]
			} else {
				dst.data[abs] = asInt64(valA.slots[i])
			}
		}
	}
	return true
}
