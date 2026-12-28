package native

import "github.com/odvcencio/kuda/ir"

// The caller already constructed an isolated value in the argument
// block. Its lifetime includes every defer and every child of this call.
// Reuse that home for aggregate parameters that are not rebound.
func (g *compiler) parameterHomes(fn *routine) map[int]int {
	home := map[int]int{}
	for i, p := range fn.fn.Params {
		if aggregate(p.Type) {
			home[p.ID] = fn.block.params[i]
		}
	}
	if len(home) > 0 {
		visitStatements(fn.fn.Body, func(st ir.Stmt) {
			if v, ok := st.(*ir.LocalSet); ok {
				delete(home, v.LocalID)
			}
		})
	}
	return home
}

func (g *compiler) localAddress(to reg, id int) {
	if off, ok := g.homes[id]; ok {
		g.reload(to, g.incoming)
		g.lea(to, to, off)
		return
	}
	g.lea(to, fp, g.local(id))
}

func (g *compiler) localWord(to reg, id, off int) {
	if start, ok := g.homes[id]; ok {
		g.reload(to, g.incoming)
		g.load(to, to, start+off, 8, false)
		return
	}
	g.reload(to, g.local(id)+off)
}

// These expressions finish reading inputs before writing their result.
// Record and array constructors may read their own destination and must
// still materialize a temporary.
func (g *compiler) directAssignment(x ir.Expr) bool {
	switch v := x.(type) {
	case *ir.LocalGet, *ir.GlobalGet, *ir.ConstNull, *ir.ConstStr, *ir.ConstBytes, *ir.SliceSub, *ir.TryExpr:
		return true
	case *ir.Call:
		return !v.IsExtern && g.functions[v.FuncName] != nil
	}
	return false
}

// An ordinary byte-copy range has no calls or other effects. Check both
// ends before replacing its per-byte checks with a forward copy. Preserve
// sequential writes even when the destination overlaps the source.
func (g *compiler) byteRange(v *ir.ForRange) bool {
	if v.Parallel || v.Inclusive || len(v.Body) != 1 || g.fn.fn.LocalByID(v.ItemID).Type.Kind != ir.TypeUsize {
		return false
	}
	start, ok := v.Start.(*ir.ConstInt)
	if !ok || start.Val != 0 {
		return false
	}
	st, ok := v.Body[0].(*ir.IndexSet)
	if !ok {
		return false
	}
	read, ok := st.Val.(*ir.IndexGet)
	if !ok || read.Ty.Kind != ir.TypeU8 {
		return false
	}
	localSlice := func(x ir.Expr) (int, bool) {
		l, ok := x.(*ir.LocalGet)
		if !ok || l.Ty.Kind != ir.TypeSlice || l.Ty.Elem == nil || l.Ty.Elem.Kind != ir.TypeU8 {
			return 0, false
		}
		return l.LocalID, true
	}
	input, ok := localSlice(read.Base)
	if !ok {
		return false
	}
	output, ok := localSlice(st.Base)
	if !ok {
		return false
	}
	var lengthBase ir.Expr
	switch end := v.End.(type) {
	case *ir.SliceLen:
		lengthBase = end.Slice
	case *ir.FieldGet:
		if end.Field == "len" {
			lengthBase = end.Base
		}
	}
	if id, ok := localSlice(lengthBase); !ok || id != input {
		return false
	}
	isItem := func(x ir.Expr) bool { l, ok := x.(*ir.LocalGet); return ok && l.LocalID == v.ItemID }
	if !isItem(read.Index) {
		return false
	}
	var offset ir.Expr
	if !isItem(st.Index) {
		add, ok := st.Index.(*ir.Binary)
		if !ok || add.Op != "+" || !isItem(add.Right) || add.Ty.Kind != ir.TypeUsize {
			return false
		}
		offset = add.Left
		if isItem(offset) {
			return false
		}
		switch val := offset.(type) {
		case *ir.LocalGet:
			if val.Ty.Kind != ir.TypeUsize {
				return false
			}
		case *ir.SliceLen:
			if id, ok := localSlice(val.Slice); !ok || id == v.ItemID {
				return false
			}
		default:
			return false
		}
	}
	g.localWord(c, input, 8)
	done := new(label)
	g.test(c)
	g.branch(equal, done)
	g.localWord(src, input, 0)
	g.localWord(dst, output, 0)
	g.localWord(b, output, 8)
	if offset != nil {
		g.simpleOperand(offset, a)
		g.cmp(a, b)
		g.branch(above, &g.trap)
		g.sub(b, a)
		g.add(dst, a)
	}
	g.cmp(c, b)
	g.branch(above, &g.trap)
	if g.arm {
		// A forward overlap of less than a word must observe each byte
		// just stored. The wider copy is safe at all other distances.
		wide, loop := new(label), new(label)
		g.mov(a, dst)
		g.sub(a, src)
		g.imm(b, 8)
		g.cmp(a, b)
		g.branch(aboveEq, wide)
		g.mark(loop)
		g.load(a, src, 0, 1, false)
		g.store(a, dst, 0, 1)
		g.lea(src, src, 1)
		g.lea(dst, dst, 1)
		g.lea(c, c, -1)
		g.test(c)
		g.branch(notEqual, loop)
		g.jump(done)
		g.mark(wide)
	}
	g.forward(false)
	g.mark(done)
	g.loopFacts = append(g.loopFacts, ir.LoopFact{At: v.Pos.String(), Line: v.Pos.Line, How: "forward-copy", Why: "checked contiguous byte range"})
	return true
}
