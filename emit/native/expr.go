package native

import (
	"math"

	"github.com/odvcencio/kuda/ir"
)

// Every aggregate is a value in its MIR layout. A temporary lives until
// its parent expression is complete. Reuse scratch space across statements.
func (g *compiler) tempValue(x ir.Expr) int {
	off := g.slot(x.Type())
	g.put(x, off)
	return off
}

func (g *compiler) put(x ir.Expr, out int) {
	mark := g.stack
	defer func() { g.stack = mark }()
	t := x.Type()
	n := g.size(t)
	switch v := x.(type) {
	case *ir.ChanMake:
		g.makeChannel(v, out)
		return
	case *ir.RecvExpr:
		g.communicate(v.Channel, nil, out)
		return
	case *ir.Call:
		g.invoke(v, out)
		return
	case *ir.TryExpr:
		g.propagate(v, out)
		return
	case *ir.ConstNull:
		g.zero(out, t)
		return
	case *ir.ConstStr:
		g.stringAt(out, v.Val)
		return
	case *ir.ConstBytes:
		g.stringAt(out, string(v.Val))
		return
	case *ir.StructLit:
		g.record(v, out)
		return
	case *ir.TupleLit:
		fields, _, _, ok := ir.TupleLayout(t, 8, g.structs, g.enums)
		if !ok {
			g.fail("invalid tuple layout %s", t)
		}
		g.clear(out, n)
		for i, el := range v.Elems {
			if i >= len(fields) {
				break
			}
			g.assign(el, out+int(fields[i].Offset), fields[i].Type)
		}
		return
	case *ir.MakeEnum:
		g.variant(v, out)
		return
	case *ir.ArrayLit:
		if t.Elem == nil || len(v.Elems) > int(t.ArrayLen) {
			g.fail("invalid array literal")
		}
		stride := g.size(*t.Elem)
		if len(v.Elems) < int(t.ArrayLen) {
			g.clear(out, n)
		}
		for i, el := range v.Elems {
			g.assign(el, out+i*stride, *t.Elem)
		}
		return
	case *ir.SliceMake:
		g.value(v.Ptr)
		g.store(a, fp, out, 8)
		g.value(v.Len)
		g.store(a, fp, out+8, 8)
		return
	case *ir.SliceSub:
		g.subslice(v, out)
		return
	case *ir.Cast:
		if aggregate(t) {
			from := v.Src.Type()
			if t.Kind == ir.TypeEnum && from.IsInteger() && !aggregate(from) {
				en := g.enums[t.Name]
				if en == nil || en.HasPayload {
					g.fail("cannot cast %s to %s", from, t)
				}
				g.value(v.Src)
				g.store(a, fp, out, int(en.TagSize))
			} else if from.Kind == ir.TypeArray && t.Kind == ir.TypeSlice {
				g.addr(v.Src)
				g.store(a, fp, out, 8)
				g.imm(a, uint64(from.ArrayLen))
				g.store(a, fp, out+8, 8)
			} else if (isSlice(t) && isSlice(from)) || t.Equal(from) {
				g.put(v.Src, out)
			} else {
				g.fail("unsupported conversion from %s to %s", from, t)
			}
			return
		}
	}
	if aggregate(t) {
		if v, ok := x.(*ir.ConstInt); ok && t.Kind == ir.TypeEnum {
			g.clear(out, n)
			g.imm(a, v.Val)
			g.store(a, fp, out, int(g.enums[t.Name].TagSize))
			return
		}
		switch v := x.(type) {
		case *ir.LocalGet, *ir.GlobalGet, *ir.IndexGet, *ir.FieldGet, *ir.Unary:
			g.addr(x)
		case *ir.MemLoad:
			g.value(v.Addr)
			g.lea(a, a, int(v.Offset))
		default:
			g.fail("unsupported aggregate %T (%s)", x, t)
		}
		g.mov(src, a)
		g.lea(dst, fp, out)
		g.copyN(n)
		return
	}
	g.value(x)
	g.store(a, fp, out, g.width(t))
}

// assign accounts for the contextual type of literals and widened scalars.
func (g *compiler) assign(x ir.Expr, out int, t ir.Type) {
	if x.Type().Equal(t) {
		g.put(x, out)
		return
	}
	if aggregate(t) || aggregate(x.Type()) {
		if _, ok := x.(*ir.ConstNull); ok {
			g.zero(out, t)
			return
		}
		if x.Type().Kind == ir.TypeArray && t.Kind == ir.TypeSlice {
			g.put(&ir.Cast{Src: x, DstTy: t}, out)
			return
		}
		if isSlice(x.Type()) && isSlice(t) {
			g.put(x, out)
			return
		}
		g.fail("cannot assign %s to %s", x.Type(), t)
	}
	g.value(x)
	g.convert(x.Type(), t)
	g.store(a, fp, out, g.width(t))
}

func (g *compiler) width(t ir.Type) int {
	n := g.size(t)
	if n != 1 && n != 2 && n != 4 && n != 8 {
		g.fail("expected scalar, got %s", t)
	}
	return n
}
func (g *compiler) scalar(base reg, off int, t ir.Type) {
	g.load(a, base, off, g.width(t), t.IsSigned())
}
func (g *compiler) value(x ir.Expr) {
	mark := g.stack
	defer func() { g.stack = mark }()
	t := x.Type()
	if aggregate(t) {
		g.fail("expected scalar, got %s (%T)", t, x)
	}
	if t.Is128Bit() {
		g.fail("unsupported 128-bit integer type %s on native target", t)
	}
	switch v := x.(type) {
	case *ir.ConstInt128, *ir.MulHigh:
		g.fail("unsupported wide integer expression %T on native target", x)
	case *ir.ConstInt:
		if t.IsFloat() {
			g.imm(a, floatBits(float64(v.Val), t))
			return
		}
		g.imm(a, v.Val)
		g.extend(g.width(t), t.IsSigned())
	case *ir.ConstBool:
		if v.Val {
			g.imm(a, 1)
		} else {
			g.imm(a, 0)
		}
	case *ir.ConstFloat:
		g.imm(a, floatBits(v.Val, t))
	case *ir.ConstNull:
		g.imm(a, 0)
	case *ir.LocalGet:
		g.getLocal(a, v.LocalID, t)
	case *ir.GlobalGet:
		g.globalAddr(v.GlobalID)
		g.scalar(a, 0, t)
	case *ir.FieldGet, *ir.IndexGet:
		if f, ok := v.(*ir.FieldGet); ok && f.Base.Type().Kind == ir.TypeArray && f.Field == "len" {
			g.addr(f.Base)
			g.imm(a, uint64(f.Base.Type().ArrayLen))
			return
		}
		if f, ok := v.(*ir.FieldGet); ok && f.Base.Type().Kind == ir.TypeOptional && f.Field == "has_val" {
			g.present(f.Base)
			g.flag(notEqual)
			return
		}
		g.addr(x)
		g.scalar(a, 0, t)
		if t.IsBigEndian() {
			g.reverse(g.width(t))
			g.extend(g.width(t), t.IsSigned())
		}
	case *ir.TagOf:
		ty := v.Val.Type()
		en := g.enums[ty.Name]
		if en == nil {
			g.fail("unknown enum %s", ty)
		}
		g.addr(v.Val)
		g.load(a, a, 0, int(en.TagSize), (ir.Type{Kind: en.Repr}).IsSigned())
	case *ir.MemLoad:
		g.value(v.Addr)
		g.scalar(a, int(v.Offset), ir.Type{Kind: v.Kind})
	case *ir.MemEq:
		g.value(v.A)
		p := g.save(a)
		g.value(v.B)
		q := g.save(a)
		g.value(v.Len)
		g.mov(c, a)
		g.reload(src, p)
		g.reload(dst, q)
		g.equalBytes()
	case *ir.SliceLen:
		if g.simpleOperand(v, a) {
			return
		}
		if v.Slice.Type().Kind == ir.TypeArray {
			g.addr(v.Slice)
			g.imm(a, uint64(v.Slice.Type().ArrayLen))
			return
		}
		g.addr(v.Slice)
		g.load(a, a, 8, 8, false)
	case *ir.SlicePtr:
		if l, ok := v.Slice.(*ir.LocalGet); ok && isSlice(l.Ty) {
			g.localWord(a, l.LocalID, 0)
			return
		}
		g.addr(v.Slice)
		if v.Slice.Type().Kind != ir.TypeArray {
			g.load(a, a, 0, 8, false)
		}
	case *ir.Call, *ir.TryExpr, *ir.RecvExpr, *ir.ChanMake:
		if call, ok := x.(*ir.Call); ok && !call.IsExtern {
			if fn := g.functions[call.FuncName]; fn != nil && fn.block.regResult {
				g.invoke(call, 0)
				return
			}
		}
		off := g.tempValue(x)
		g.scalar(fp, off, t)
	case *ir.Cast:
		if from := v.Src.Type(); from.Kind == ir.TypeEnum {
			en := g.enums[from.Name]
			if en == nil || en.HasPayload {
				g.fail("cannot cast %s to %s", from, t)
			}
			repr := ir.Type{Kind: en.Repr}
			g.value(&ir.TagOf{Val: v.Src, Ty: repr})
			g.convert(repr, t)
			return
		}
		g.value(v.Src)
		g.convert(v.Src.Type(), t)
	case *ir.Unary:
		switch v.Op {
		case "&", "&mut":
			g.addr(v.Operand)
			return
		case "*":
			g.value(v.Operand)
			g.scalar(a, 0, t)
			return
		}
		g.value(v.Operand)
		switch v.Op {
		case "-":
			if t.IsFloat() {
				g.imm(b, 1<<uint(g.width(t)*8-1))
				g.bitwise("^")
			} else {
				g.negate(a)
			}
		case "+":
			return
		case "!":
			g.test(a)
			g.flag(equal)
		case "~":
			g.imm(b, math.MaxUint64)
			g.bitwise("^")
		default:
			g.fail("unsupported unary %q", v.Op)
		}
		g.extend(g.width(t), t.IsSigned())
	case *ir.Binary:
		g.binary(v)
	case *ir.MathUnary:
		g.value(v.Arg)
		g.floatUnary(v.Op, v.Ty)
	case *ir.MathBinary:
		g.operands(v.A, v.B)
		g.floatBinary(v.Op, v.Ty)
	default:
		g.fail("unsupported expression %T", x)
	}
}

// addr returns a pointer into the original place for writes and borrows.
// For a computed aggregate it materializes a temporary in the current scope.
func (g *compiler) addr(x ir.Expr) {
	switch v := x.(type) {
	case *ir.LocalGet:
		g.localAddress(a, v.LocalID)
	case *ir.GlobalGet:
		g.globalAddr(v.GlobalID)
	case *ir.FieldGet:
		// Match bindings come from three MIR projections with offsets
		// computed by the frontend. The two intermediate types are
		// synthetic and have no record definitions of their own.
		if variant, ok := v.Base.(*ir.FieldGet); ok {
			if payload, ok := variant.Base.(*ir.FieldGet); ok && payload.Field == "payload" && payload.Base.Type().Kind == ir.TypeEnum {
				t := payload.Base.Type()
				// The tag is followed by a union. Its alignment comes
				// from the widest variant, including on a narrow match.
				en := g.enums[t.Name]
				if en == nil {
					g.fail("unknown enum %s", t)
				}
				field, ok := en.Member(variant.Field, v.Field)
				if !ok {
					g.fail("unknown field %s.%s.%s", t, variant.Field, v.Field)
				}
				off := uint64(en.PayloadOffset()) + uint64(field.Offset)
				if off+uint64(g.size(v.Ty)) > uint64(g.size(t)) {
					g.fail("invalid payload field %s.%s", t, v.Field)
				}
				g.addr(payload.Base)
				g.lea(a, a, int(off))
				return
			}
		}
		g.fieldAddr(v.Base, v.Field)
	case *ir.IndexGet:
		g.indexAddr(v.Base, v.Index, v.CheckElided)
	case *ir.Unary:
		if v.Op != "*" {
			g.fail("cannot take address of unary %q", v.Op)
		}
		g.value(v.Operand)
	default:
		p := g.tempValue(x)
		g.lea(a, fp, p)
	}
}

func isSlice(t ir.Type) bool { return t.Kind == ir.TypeSlice || t.Kind == ir.TypeStr }
func pointer(t ir.Type) bool { return t.Kind == ir.TypeRef || t.Kind == ir.TypePtr }
func (g *compiler) place(x ir.Expr) ir.Type {
	t := x.Type()
	if pointer(t) && t.Elem != nil {
		g.value(x)
		return *t.Elem
	}
	g.addr(x)
	return t
}
func (g *compiler) field(t ir.Type, name string) ir.FieldLayout {
	if t.Kind == ir.TypeResult && name == "err" {
		return ir.FieldLayout{Name: name, Type: g.errorType(t)}
	}
	if t.Kind == ir.TypeResult && name == "val" && t.Elem != nil {
		return ir.FieldLayout{Name: name, Type: *t.Elem, Offset: uint32(g.valueOffset(t))}
	}
	if t.Kind == ir.TypeOptional && name == "val" && t.Elem != nil {
		offset, _ := g.optionalLayout(t)
		return ir.FieldLayout{Name: name, Type: *t.Elem, Offset: uint32(offset)}
	}
	if isSlice(t) && (name == "len" || name == "ptr") {
		var off uint32
		if name == "len" {
			off = 8
		}
		return ir.FieldLayout{Name: name, Offset: off, Type: ir.TyUsize, Size: 8}
	}
	if s := g.structs[t.Name]; s != nil {
		for _, fld := range s.Fields {
			if fld.Name == name {
				if fld.BitWidth != 0 {
					g.fail("bitfield %s.%s", s.Name, name)
				}
				return fld
			}
		}
	}
	g.fail("unknown field %s.%s", t, name)
	return ir.FieldLayout{}
}
func (g *compiler) fieldAddr(base ir.Expr, name string) ir.Type {
	fld := g.field(g.place(base), name)
	g.lea(a, a, int(fld.Offset))
	return fld.Type
}

func (g *compiler) bounds(base ir.Expr) (ptr, length int, elem ir.Type) {
	if base.Type().Kind == ir.TypePtr {
		return g.objectBounds(base)
	}
	t := g.place(base)
	switch t.Kind {
	case ir.TypeArray:
		if t.Elem == nil {
			g.fail("invalid array")
		}
		elem = *t.Elem
		ptr = g.save(a)
		g.imm(a, uint64(t.ArrayLen))
		length = g.save(a)
	case ir.TypeSlice, ir.TypeStr:
		elem = ir.TyU8
		if t.Elem != nil {
			elem = *t.Elem
		}
		g.load(b, a, 8, 8, false)
		g.load(a, a, 0, 8, false)
		ptr = g.save(a)
		length = g.save(b)
	default:
		g.fail("expected a slice or array, got %s", t)
	}
	return
}
func (g *compiler) indexAddr(base, index ir.Expr, elided bool) ir.Type {
	if l, ok := base.(*ir.LocalGet); ok && isSlice(l.Ty) && g.simpleOperand(index, a) {
		if !elided {
			g.localWord(b, l.LocalID, 8)
			g.cmp(a, b)
			g.branch(aboveEq, &g.trap)
		}
		elem := ir.TyU8
		if l.Ty.Elem != nil {
			elem = *l.Ty.Elem
		}
		if stride := g.size(elem); stride != 1 {
			g.imm(b, uint64(stride))
			g.mul(a, b)
		}
		g.localWord(b, l.LocalID, 0)
		g.add(a, b)
		return elem
	}
	ptr, n, el := g.bounds(base)
	g.value(index)
	if !elided || base.Type().Kind == ir.TypePtr {
		g.reload(b, n)
		g.cmp(a, b)
		g.branch(aboveEq, &g.trap)
	}
	if stride := g.size(el); stride != 1 {
		g.imm(b, uint64(stride))
		g.mul(a, b)
	}
	g.reload(b, ptr)
	g.add(a, b)
	return el
}
func (g *compiler) subslice(v *ir.SliceSub, out int) {
	ptr, n, el := g.bounds(v.Slice)
	if v.Start != nil {
		g.value(v.Start)
	} else {
		g.imm(a, 0)
	}
	lo := g.save(a)
	if !v.UsesBaseLength() {
		g.value(v.End)
	} else {
		g.reload(a, n)
	}
	g.reload(b, n)
	if !v.IsFullArrayView() {
		// Apply ir.SliceBounds before scaling either endpoint to bytes.
		if !v.UsesBaseLength() {
			ok := new(label)
			g.cmp(a, b)
			g.branch(belowEq, ok)
			g.mov(a, b)
			g.mark(ok)
		}
		g.reload(c, lo)
		startOK, endOK := new(label), new(label)
		g.cmp(c, b)
		g.branch(belowEq, startOK)
		g.mov(c, b)
		g.mark(startOK)
		g.mov(b, c)
		g.cmp(a, b)
		g.branch(aboveEq, endOK)
		g.mov(a, b)
		g.mark(endOK)
	} else {
		g.imm(b, 0)
	}
	g.sub(a, b)
	g.store(a, fp, out+8, 8)
	if stride := g.size(el); stride != 1 {
		g.imm(a, uint64(stride))
		g.mul(b, a)
	}
	g.reload(a, ptr)
	g.add(a, b)
	g.store(a, fp, out, 8)
}

func (g *compiler) record(v *ir.StructLit, out int) {
	s := g.structs[v.StructName]
	if s == nil {
		g.fail("unknown record %s", v.StructName)
	}
	g.clear(out, int(s.Size))
	for _, fld := range s.Fields {
		if !fld.HasDefault {
			continue
		}
		pos := out + int(fld.Offset)
		if len(fld.DefaultBytes) > 0 {
			if len(fld.DefaultBytes) > int(fld.Size) {
				g.fail("invalid default for %s", fld.Name)
			}
			g.lea(dst, fp, pos)
			g.address(src, g.literal(string(fld.DefaultBytes)))
			g.copyN(len(fld.DefaultBytes))
		} else if fld.DefaultU64 != 0 {
			g.imm(a, fld.DefaultU64)
			if fld.Type.IsBigEndian() {
				g.reverse(g.width(fld.Type))
			}
			g.store(a, fp, pos, g.width(fld.Type))
		}
	}
	for _, init := range v.Fields {
		fld := g.field(v.Type(), init.Name)
		off := out + int(fld.Offset)
		g.assign(init.Val, off, fld.Type)
		if fld.Type.IsBigEndian() {
			g.scalar(fp, off, fld.Type)
			g.reverse(g.width(fld.Type))
			g.store(a, fp, off, g.width(fld.Type))
		}
	}
}
func (g *compiler) variant(v *ir.MakeEnum, out int) {
	en := g.enums[v.EnumName]
	if en == nil {
		g.fail("unknown enum %s", v.EnumName)
	}
	g.clear(out, int(en.Size))
	g.imm(a, uint64(v.Tag))
	g.store(a, fp, out, int(en.TagSize))
	if len(v.Payload) == 0 {
		return
	}
	desc, ok := en.ByName[v.Variant]
	if !ok {
		g.fail("unknown variant %s", v.Variant)
	}
	members := desc.Members()
	if len(v.Payload) != len(members) {
		g.fail("wrong number of fields for %s", v.Variant)
	}
	for i, arg := range v.Payload {
		f := members[i]
		off := int(en.PayloadOffset()) + int(f.Offset)
		if off+int(f.Size) > int(en.Size) {
			g.fail("invalid layout for %s", v.Variant)
		}
		g.assign(arg, out+off, f.Type)
	}
}

// A raw pointer carries no length in the ABI. Keep a compile-time extent
// only for storage reached through a typed address and immutable copies.
// Pointer casts may change the stride, never the byte extent or permissions.
type objectExtent struct {
	bytes   int
	mutable bool
}

func (g *compiler) extent(x ir.Expr) (objectExtent, bool) {
	switch v := x.(type) {
	case *ir.LocalGet:
		if n, ok := g.fn.extents[v.LocalID]; ok {
			return n, true
		}
		// A reference parameter guarantees one object of its declared
		// type. Casts may narrow permissions or change the stride, but
		// raw pointer parameters still have no proven length.
		param := g.fn.fn.LocalByID(v.LocalID)
		if param.IsParam && param.Type.Kind == ir.TypeRef && param.Type.Elem != nil {
			return objectExtent{bytes: g.size(*param.Type.Elem), mutable: param.Type.Mutable}, true
		}
	case *ir.Unary:
		if v.Op == "&" || v.Op == "&mut" {
			n := objectExtent{bytes: g.size(v.Operand.Type()), mutable: v.Op == "&mut"}
			if !g.provenPlace(v.Operand, n.mutable) {
				return objectExtent{}, false
			}
			return n, true
		}
	case *ir.Cast:
		if pointer(v.DstTy) && pointer(v.Src.Type()) {
			n, ok := g.extent(v.Src)
			n.mutable = n.mutable && v.DstTy.Mutable
			return n, ok
		}
	}
	return objectExtent{}, false
}

// Taking an address of a subobject must not manufacture storage. In
// particular, a cast to *Wide followed by &p.tail is valid only when the
// original allocation contains a complete Wide.
func (g *compiler) provenPlace(x ir.Expr, write bool) bool {
	switch v := x.(type) {
	case *ir.FieldGet:
		if pointer(v.Base.Type()) {
			return g.provenPointee(v.Base, write)
		}
		return g.provenPlace(v.Base, write)
	case *ir.IndexGet:
		// indexAddr checks the actual index against the complete elements.
		if pointer(v.Base.Type()) {
			return g.provenPointee(v.Base, write)
		}
		return g.provenPlace(v.Base, write)
	case *ir.Unary:
		if v.Op == "*" {
			return g.provenPointee(v.Operand, write)
		}
	}
	return true
}

func (g *compiler) provenPointee(x ir.Expr, write bool) bool {
	t := x.Type()
	if t.Elem == nil || write && !t.Mutable {
		return false
	}
	n, known := g.extent(x)
	if !known {
		return t.Kind == ir.TypeRef
	}
	return n.bytes >= g.size(*t.Elem) && (!write || n.mutable)
}

func (g *compiler) objectBounds(base ir.Expr) (ptr, length int, elem ir.Type) {
	extent, ok := g.extent(base)
	t := base.Type()
	if !ok || t.Elem == nil {
		g.fail("cannot prove storage extent for %s indexing, pass a slice with a length", t)
	}
	if t.Mutable && !extent.mutable {
		g.fail("cannot make a mutable pointer to read-only storage")
	}
	elem = *t.Elem
	stride := g.size(elem)
	if stride == 0 {
		g.fail("cannot index pointer to zero-sized %s", elem)
	}
	g.value(base)
	g.test(a)
	g.branch(equal, &g.trap)
	ptr = g.save(a)
	g.imm(a, uint64(extent.bytes/stride))
	length = g.save(a)
	return
}
