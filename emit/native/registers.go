package native

import (
	"slices"

	"github.com/odvcencio/kuda/ir"
)

// Allocate frequently used scalar locals to callee-saved registers.
// A binding lasts for the function. An addressable local, select binding,
// or frame shared by parallel branches retains its ordinary memory home.
// The private scheduler uses only volatile registers.
type binding struct {
	id, score, saved int
	r                reg
}

func (g *compiler) allocateLocals(fn *ir.Func) []binding {
	g.registers = nil
	if g.private || g.target.OS != "linux" {
		return nil
	}
	score := make(map[int]int)
	memory := make(map[int]bool)
	shared := false
	visitStatements(fn.Body, func(st ir.Stmt) {
		switch v := st.(type) {
		case *ir.ParBlock:
			shared = true
		case *ir.ForRange:
			if v.Parallel {
				shared = true
			}
			score[v.ItemID] += 6
		case *ir.AltBlock:
			for _, arm := range v.Arms {
				memory[arm.BindID] = true
			}
		}
	})
	if shared {
		return nil
	}
	fn.WalkExpressions(func(x ir.Expr) {
		switch v := x.(type) {
		case *ir.LocalGet:
			score[v.LocalID]++
		case *ir.Unary:
			if v.Op == "&" || v.Op == "&mut" {
				if local, ok := v.Operand.(*ir.LocalGet); ok {
					memory[local.LocalID] = true
				}
			}
		}
	})
	var chosen []binding
	for id, n := range score {
		if n < 3 || memory[id] {
			continue
		}
		value := fn.LocalByID(id)
		t := value.Type
		if (t.IsInteger() || t.Kind == ir.TypeBool || pointer(t)) && !t.Is128Bit() && !aggregate(t) && !t.IsBigEndian() {
			chosen = append(chosen, binding{id: id, score: n})
		}
	}
	slices.SortFunc(chosen, func(x, y binding) int {
		if x.score != y.score {
			return y.score - x.score
		}
		return x.id - y.id
	})
	chosen = chosen[:min(len(chosen), savedRegs)]
	if len(chosen) > 0 {
		g.registers = make(map[int]reg)
	}
	for i := range chosen {
		r := saved0 + reg(i)
		chosen[i].r = r
		chosen[i].saved = g.save(r)
		g.registers[chosen[i].id] = r
	}
	return chosen
}

func (g *compiler) getLocal(to reg, id int, t ir.Type) {
	if r, ok := g.registers[id]; ok {
		g.mov(to, r)
		return
	}
	g.load(to, fp, g.local(id), g.width(t), t.IsSigned())
}

// Load a simple right operand without spilling the left or reordering
// any effects. Literal truncation and sign extension match g.value.
func (g *compiler) simpleOperand(x ir.Expr, to reg) bool {
	switch v := x.(type) {
	case *ir.LocalGet:
		if aggregate(v.Ty) || v.Ty.Is128Bit() {
			return false
		}
		g.getLocal(to, v.LocalID, v.Ty)
	case *ir.ConstInt:
		if v.Ty.IsFloat() || v.Ty.Is128Bit() {
			return false
		}
		value := v.Val
		shift := 64 - 8*g.width(v.Ty)
		if v.Ty.IsSigned() {
			value = uint64(int64(value<<shift) >> shift)
		} else {
			value = value << shift >> shift
		}
		g.imm(to, value)
	case *ir.ConstBool:
		if v.Val {
			g.imm(to, 1)
		} else {
			g.imm(to, 0)
		}
	case *ir.SliceLen:
		l, ok := v.Slice.(*ir.LocalGet)
		if !ok || !isSlice(l.Ty) {
			return false
		}
		g.localWord(to, l.LocalID, 8)
	default:
		return false
	}
	return true
}

// Branch on integer flags directly. Keep the original left-to-right
// short-circuit behavior even when either operand has side effects.
func (g *compiler) condition(x ir.Expr, truth bool, target *label) {
	switch v := x.(type) {
	case *ir.Unary:
		if v.Op == "!" {
			g.condition(v.Operand, !truth, target)
			return
		}
	case *ir.Binary:
		if v.Op == "&&" || v.Op == "||" {
			if (v.Op == "||") == truth {
				g.condition(v.Left, truth, target)
				g.condition(v.Right, truth, target)
			} else {
				skip := new(label)
				g.condition(v.Left, !truth, skip)
				g.condition(v.Right, truth, target)
				g.mark(skip)
			}
			return
		}
		t := v.Left.Type()
		if cc, ok := compare(v.Op, t.IsSigned()); ok && !aggregate(t) && !t.IsFloat() && !t.Is128Bit() {
			mark := g.stack
			g.operands(v.Left, v.Right)
			g.stack = mark
			g.cmp(a, b)
			if !truth {
				cc ^= 1
			}
			g.branch(cc, target)
			return
		}
	}
	g.value(x)
	g.test(a)
	if truth {
		g.branch(notEqual, target)
	} else {
		g.branch(equal, target)
	}
}
