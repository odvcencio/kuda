package ptx

import (
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Top-k kernels rank with a key but return the associated score. Only
// the control flow is fixed. Lower the score, key and output transform
// with the normal scalar emitter, with a different read set in each phase.
type topKMatch struct {
	fn                                       *ir.Func
	used                                     map[int]bool
	bound, maximum, total, score, item, rank int
	scoreExpr, keyExpr, resultExpr           ir.Expr
}

// The emitter also accepts MIR from callers other than the frontend.
// Require distinct local slots, and verify types at each use.
func (m *topKMatch) bind(id int, t ir.Type) bool {
	l := m.fn.LocalByID(id)
	if id < len(m.fn.Params) || m.used[id] || l.ID != id || !l.Type.Equal(t) {
		return false
	}
	m.used[id] = true
	return true
}

type topKExpr func(ir.Expr) bool

func (m *topKMatch) local(id int) topKExpr {
	return func(e ir.Expr) bool {
		x, ok := e.(*ir.LocalGet)
		return ok && x != nil && x.LocalID == id && x.Ty.Equal(m.fn.LocalByID(id).Type)
	}
}

func (m *topKMatch) size(id int) topKExpr {
	return func(e ir.Expr) bool {
		x, ok := e.(*ir.SliceLen)
		return ok && x != nil && m.local(id)(x.Slice)
	}
}

func (m *topKMatch) read(id, index int) topKExpr {
	return func(e ir.Expr) bool {
		x, ok := e.(*ir.IndexGet)
		return ok && x != nil && x.Ty.Equal(*m.fn.Params[id].Type.Elem) && m.local(id)(x.Base) && m.local(index)(x.Index)
	}
}

func topKBinary(op string, t ir.Type, a, b topKExpr) topKExpr {
	return func(e ir.Expr) bool {
		v, ok := e.(*ir.Binary)
		return ok && v != nil && v.Ty.Equal(t) && v.Op == op && a(v.Left) && b(v.Right)
	}
}

func topKCast(from topKExpr) topKExpr {
	return func(e ir.Expr) bool {
		v, ok := e.(*ir.Cast)
		return ok && v != nil && v.DstTy.Equal(ir.TyU32) && from(v.Src)
	}
}

func topKZero(e ir.Expr) bool {
	v, ok := e.(*ir.ConstFloat)
	return ok && v != nil && v.Ty.Equal(ir.TyF32) && math.Float32bits(float32(v.Val)) == 0
}

func topKSet(s ir.Stmt, id int, rhs topKExpr) bool {
	v, ok := s.(*ir.LocalSet)
	return ok && v != nil && v.LocalID == id && rhs(v.Val)
}

func (m *topKMatch) loop(s ir.Stmt, end topKExpr, n int) *ir.ForRange {
	v, ok := s.(*ir.ForRange)
	if !ok || v == nil || v.Inclusive || v.Parallel || len(v.Body) != n || !m.bind(v.ItemID, ir.TyUsize) || !end(v.End) {
		return nil
	}
	start, ok := v.Start.(*ir.ConstInt)
	if !ok || start == nil || !start.Ty.Equal(ir.TyUsize) || start.Val != 0 {
		return nil
	}
	return v
}

func topKIf(s ir.Stmt, cond topKExpr, n int) []ir.Stmt {
	v, ok := s.(*ir.If)
	if !ok || v == nil || len(v.Then) != n || len(v.Else) != 0 || !cond(v.Cond) {
		return nil
	}
	return v.Then
}

// if x.len > limit || ids.len > 32 || ids.len > x.len { return }
func (m *topKMatch) guard(s ir.Stmt) bool {
	limit := func(e ir.Expr) bool {
		x, ok := e.(*ir.ConstInt)
		if !ok || x == nil || !x.Ty.Equal(ir.TyUsize) || x.Val == 0 || x.Val > 256 {
			return false
		}
		m.bound = int(x.Val)
		return true
	}
	lanes := func(e ir.Expr) bool {
		x, ok := e.(*ir.ConstInt)
		return ok && x != nil && x.Ty.Equal(ir.TyUsize) && x.Val == 32
	}
	n, k := m.size(0), m.size(2)
	oversize := topKBinary("||", ir.TyBool, topKBinary(">", ir.TyBool, n, limit), topKBinary(">", ir.TyBool, k, lanes))
	body := topKIf(s, topKBinary("||", ir.TyBool, oversize, topKBinary(">", ir.TyBool, k, n)), 1)
	if body == nil {
		return false
	}
	ret, ok := body[0].(*ir.Return)
	return ok && ret != nil && ret.Val == nil
}

func (m *topKMatch) maxPrefix(init, scan ir.Stmt) bool {
	set, ok := init.(*ir.LocalSet)
	if !ok || set == nil || !m.bind(set.LocalID, ir.TyF32) {
		return false
	}
	neg, ok := set.Val.(*ir.MathUnary)
	if !ok || neg == nil || neg.Op != "f32_from_bits" || !neg.Type().Equal(ir.TyF32) {
		return false
	}
	bits, ok := neg.Arg.(*ir.ConstInt)
	if !ok || bits == nil || !bits.Ty.Equal(ir.TyU32) || bits.Val != 0xff800000 {
		return false
	}
	loop := m.loop(scan, m.size(0), 1)
	if loop == nil {
		return false
	}
	m.maximum = set.LocalID
	x := m.read(0, loop.ItemID)
	body := topKIf(loop.Body[0], topKBinary(">", ir.TyBool, x, m.local(m.maximum)), 1)
	return body != nil && topKSet(body[0], m.maximum, x)
}

// Optimization can substitute a local copy or literal at each use of
// score and key. Compare only the initializer forms that can propagate.
// The candidate emitter still checks the initializer's permitted reads.
func (m *topKMatch) valueOf(set *ir.LocalSet) topKExpr {
	return func(e ir.Expr) bool {
		if m.local(set.LocalID)(e) {
			return true
		}
		switch init := set.Val.(type) {
		case *ir.LocalGet:
			return init != nil && init.Ty.Equal(ir.TyF32) && m.local(init.LocalID)(e)
		case *ir.ConstFloat:
			v, ok := e.(*ir.ConstFloat)
			return ok && v != nil && init != nil && v.Ty.Equal(ir.TyF32) && init.Ty.Equal(ir.TyF32) && math.Float64bits(init.Val) == math.Float64bits(v.Val)
		case *ir.ConstInt:
			v, ok := e.(*ir.ConstInt)
			return ok && v != nil && init != nil && v.Ty.Equal(ir.TyF32) && init.Ty.Equal(ir.TyF32) && init.Val == v.Val
		}
		return false
	}
}

// Each candidate starts available and is eliminated by any of
// ids[0..rank]. A different scan or a non-strict comparison would
// change which index wins on tied or unordered keys.
func (m *topKMatch) candidates(scan *ir.ForRange, rank, best, bestKey, bestScore int) bool {
	m.item = scan.ItemID
	flag, ok := scan.Body[0].(*ir.LocalSet)
	if !ok || flag == nil || !m.bind(flag.LocalID, ir.TyBool) {
		return false
	}
	init, ok := flag.Val.(*ir.ConstBool)
	if !ok || init == nil || !init.Val {
		return false
	}
	prior := m.loop(scan.Body[1], m.local(rank), 1)
	if prior == nil {
		return false
	}
	taken := topKBinary("==", ir.TyBool, m.read(2, prior.ItemID), topKCast(m.local(m.item)))
	clearFlag := topKIf(prior.Body[0], taken, 1)
	if clearFlag == nil || !topKSet(clearFlag[0], flag.LocalID, func(e ir.Expr) bool {
		x, ok := e.(*ir.ConstBool)
		return ok && x != nil && !x.Val
	}) {
		return false
	}
	body := topKIf(scan.Body[2], m.local(flag.LocalID), 3)
	if body == nil {
		return false
	}
	score, a := body[0].(*ir.LocalSet)
	key, b := body[1].(*ir.LocalSet)
	if !a || !b || score == nil || key == nil || !m.bind(score.LocalID, ir.TyF32) || !m.bind(key.LocalID, ir.TyF32) {
		return false
	}
	first := topKBinary("==", ir.TyBool, m.local(best), m.size(0))
	better := topKBinary(">", ir.TyBool, m.valueOf(key), m.local(bestKey))
	update := topKIf(body[2], topKBinary("||", ir.TyBool, first, better), 3)
	m.score, m.scoreExpr, m.keyExpr = score.LocalID, score.Val, key.Val
	return update != nil && topKSet(update[0], best, m.local(m.item)) &&
		topKSet(update[1], bestKey, m.valueOf(key)) && topKSet(update[2], bestScore, m.valueOf(score))
}

func (m *topKMatch) selection(s ir.Stmt) bool {
	outer := m.loop(s, m.size(2), 7)
	if outer == nil {
		return false
	}
	body := outer.Body
	best, a := body[0].(*ir.LocalSet)
	key, b := body[1].(*ir.LocalSet)
	score, c := body[2].(*ir.LocalSet)
	if !a || !b || !c || best == nil || key == nil || score == nil || !m.bind(best.LocalID, ir.TyUsize) ||
		!m.bind(key.LocalID, ir.TyF32) || !m.bind(score.LocalID, ir.TyF32) ||
		!m.size(0)(best.Val) || !topKZero(key.Val) || !topKZero(score.Val) {
		return false
	}
	scan := m.loop(body[3], m.size(0), 3)
	if scan == nil || !m.candidates(scan, outer.ItemID, best.LocalID, key.LocalID, score.LocalID) {
		return false
	}
	store := func(s ir.Stmt, id int, val topKExpr) bool {
		st, ok := s.(*ir.IndexSet)
		return ok && st != nil && m.local(id)(st.Base) && m.local(outer.ItemID)(st.Index) && val(st.Val)
	}
	add := topKBinary("+", ir.TyF32, m.local(m.total), m.local(score.LocalID))
	return store(body[4], 2, topKCast(m.local(best.LocalID))) && store(body[5], 3, m.local(score.LocalID)) &&
		topKSet(body[6], m.total, add)
}

func matchTopK(fn *ir.Func, body []ir.Stmt) *topKMatch {
	if len(fn.Params) != 5 || (len(body) != 4 && len(body) != 6) {
		return nil
	}
	for i, t := range []ir.Type{ir.SliceOf(ir.TyF32, false), ir.SliceOf(ir.TyF32, false), ir.SliceOf(ir.TyU32, true), ir.SliceOf(ir.TyF32, true), ir.TyF32} {
		if !fn.Params[i].Type.Equal(t) {
			return nil
		}
	}
	m := &topKMatch{fn: fn, maximum: -1, used: map[int]bool{}}
	if !m.guard(body[0]) {
		return nil
	}
	if len(body) == 6 {
		if !m.maxPrefix(body[1], body[2]) {
			return nil
		}
		body = body[2:]
	}
	init, ok := body[1].(*ir.LocalSet)
	if !ok || init == nil || !m.bind(init.LocalID, ir.TyF32) || !topKZero(init.Val) {
		return nil
	}
	m.total = init.LocalID
	if !m.selection(body[2]) {
		return nil
	}
	scale := m.loop(body[3], m.size(2), 1)
	if scale == nil {
		return nil
	}
	set, ok := scale.Body[0].(*ir.IndexSet)
	if !ok || set == nil || !m.local(3)(set.Base) || !m.local(scale.ItemID)(set.Index) {
		return nil
	}
	m.rank, m.resultExpr = scale.ItemID, set.Val
	return m
}

func (m *topKMatch) load(x *ir.IndexGet, index int) (string, error) {
	switch {
	case index == m.item && m.read(0, index)(x):
		return "%input", nil
	case index == m.item && m.read(1, index)(x):
		return "%bias", nil
	case index == m.rank && m.read(3, index)(x):
		return "%result", nil
	}
	return "", fmt.Errorf("top-k requires inputs at the candidate index or output scores at the final rank")
}

// Check nodes before asking them for Type. Direct MIR can contain
// typed nil pointers. Field loads are never valid for these scalar slices.
func topKScalar(e ir.Expr) bool {
	switch v := e.(type) {
	case *ir.ConstInt:
		return v != nil && v.Ty.Equal(ir.TyF32)
	case *ir.ConstFloat:
		return v != nil && v.Ty.Equal(ir.TyF32)
	case *ir.LocalGet:
		return v != nil && v.Ty.Equal(ir.TyF32)
	case *ir.IndexGet:
		return v != nil && v.Ty.Equal(ir.TyF32)
	case *ir.Unary:
		return v != nil && v.Ty.Equal(ir.TyF32) && topKScalar(v.Operand)
	case *ir.Binary:
		return v != nil && v.Ty.Equal(ir.TyF32) && topKScalar(v.Left) && topKScalar(v.Right)
	case *ir.Call:
		return v != nil && v.Ty.Equal(ir.TyF32) && len(v.Args) == 1 && topKScalar(v.Args[0])
	case *ir.MathUnary:
		if v == nil || !v.Ty.Equal(ir.TyF32) {
			return false
		}
		if v.Op == "f32_from_bits" {
			bits, ok := v.Arg.(*ir.ConstInt)
			return ok && bits != nil && bits.Ty.Equal(ir.TyU32)
		}
		return topKScalar(v.Arg)
	}
	return false
}

// Each candidate is scored once before ranking. Neither expression
// may depend on previous selections, running totals or other candidates.
// No user function calls or control flow may escape the repeated fragment.
func (m *topKMatch) emit(k *kernel, out *strings.Builder) error {
	if !topKScalar(m.scoreExpr) || !topKScalar(m.keyExpr) || !topKScalar(m.resultExpr) {
		return fmt.Errorf("top-k requires scalar f32 expressions")
	}
	p := &topKPlan{match: m}
	part := &kernel{fn: k.fn, grouped: p, index: m.item, values: map[int]string{4: "%scale"}}
	if m.maximum >= 0 {
		part.values[m.maximum] = "%mx"
	}
	score, err := part.value(m.scoreExpr)
	if err != nil {
		return fmt.Errorf("top-k score: %w", err)
	}
	part.line("mov.f32 %%value, %s;", score)
	part.values[m.score] = "%value"
	key, err := part.value(m.keyExpr)
	if err != nil {
		return fmt.Errorf("top-k key: %w", err)
	}
	part.line("mov.f32 %%key, %s;", key)
	p.candidate = part.body.String()
	part.body.Reset()
	part.index = m.rank
	part.values = map[int]string{m.total: "%total", 4: "%scale"}
	result, err := part.value(m.resultExpr)
	if err != nil {
		return fmt.Errorf("top-k result: %w", err)
	}
	part.line("mov.f32 %%result, %s;", result)
	part.line("st.global.f32 [%%weights], %%result;")
	p.finish = part.body.String()
	p.floats = part.floats

	for _, reg := range []string{"%x", "%biases", "%ids", "%weights"} {
		p.addArg("u64", reg, 8)
	}
	p.addArg("f32", "%scale", 4)
	p.addArg("u32", "%n", 4)
	p.addArg("u32", "%k", 4)
	k.grouped = p
	fmt.Fprintf(out, "\n.visible .entry %s(\n", k.fn.ExportName)
	p.writeKernel(k, out, 0)
	return nil
}
