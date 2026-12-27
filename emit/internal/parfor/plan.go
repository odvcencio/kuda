// Package parfor shares capture analysis and worker limits between native emitters.
package parfor

import (
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Workers caps stack use even when a very large thread budget is declared.
func Workers(fn *ir.Func) int {
	for _, attr := range fn.Attrs {
		budget, ok := strings.CutPrefix(strings.TrimPrefix(attr, "@"), "budget(")
		if !ok {
			continue
		}
		for _, field := range strings.Split(strings.TrimSuffix(budget, ")"), ",") {
			key, value, _ := strings.Cut(field, "=")
			if strings.TrimSpace(key) == "threads" {
				if n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64); err == nil && n > 0 {
					return int(min(n, 64))
				}
			}
		}
	}
	return 4
}

type Plan struct {
	Captured, Private []ir.Local
	Serial            bool
	Addressed         map[int]bool
}

// Analyze relies on KD3007 for disjoint indexed writes. Retain sequential
// semantics for nonlocal exits and direct accumulator updates in hand-built MIR.
func Analyze(fn *ir.Func, loop *ir.ForRange) Plan {
	outer, used := map[int]bool{}, map[int]bool{}
	for _, p := range fn.Params {
		outer[p.ID] = true
	}
	Collect(fn.Body, loop, outer)
	plan := Plan{Addressed: make(map[int]bool)}
	plan.Serial = collect(loop.Body, nil, used, outer, plan.Addressed)
	for _, list := range [][]ir.Local{fn.Params, fn.Locals} {
		for _, l := range list {
			if !used[l.ID] || l.ID == loop.ItemID || l.Type.Kind == ir.TypeVoid || l.Type.Kind == ir.TypeInvalid {
				continue
			}
			if outer[l.ID] {
				plan.Captured = append(plan.Captured, l)
			} else {
				plan.Private = append(plan.Private, l)
			}
		}
	}
	return plan
}

// Collect gathers local IDs except inside skip.
func Collect(stmts []ir.Stmt, skip ir.Stmt, out map[int]bool) {
	collect(stmts, skip, out, nil, nil)
}

// collect also flags nonlocal exits and writes to outer state.
func collect(stmts []ir.Stmt, skip ir.Stmt, out, outer, addressed map[int]bool) (serial bool) {
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(ex ir.Expr) {
		if ex == nil {
			return
		}
		switch x := ex.(type) {
		case *ir.LocalGet:
			out[x.LocalID] = true
		case *ir.Unary:
			if addressed != nil && (x.Op == "&" || x.Op == "&mut") {
				if l, ok := x.Operand.(*ir.LocalGet); ok {
					addressed[l.LocalID] = true
				}
			}
			walkE(x.Operand)
		case *ir.Binary:
			walkE(x.Left)
			walkE(x.Right)
		case *ir.Cast:
			walkE(x.Src)
		case *ir.FieldGet:
			walkE(x.Base)
		case *ir.IndexGet:
			walkE(x.Base)
			walkE(x.Index)
		case *ir.StructLit:
			for _, f := range x.Fields {
				walkE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				walkE(el)
			}
		case *ir.TupleLit:
			for _, el := range x.Elems {
				walkE(el)
			}
		case *ir.TupleGet:
			walkE(x.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkE(x.Grant)
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.CapDelegate:
			walkE(x.Grant)
		case *ir.MakeEnum:
			for _, p := range x.Payload {
				walkE(p)
			}
		case *ir.TagOf:
			walkE(x.Val)
		case *ir.MemLoad:
			walkE(x.Addr)
		case *ir.MemEq:
			walkE(x.A)
			walkE(x.B)
			walkE(x.Len)
		case *ir.SliceMake:
			walkE(x.Ptr)
			walkE(x.Len)
		case *ir.SlicePtr:
			walkE(x.Slice)
		case *ir.SliceLen:
			walkE(x.Slice)
		case *ir.SliceSub:
			walkE(x.Slice)
			walkE(x.Start)
			walkE(x.End)
		case *ir.SimdOp:
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.MathUnary:
			walkE(x.Arg)
		case *ir.MathBinary:
			walkE(x.A)
			walkE(x.B)
		case *ir.Call:
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.ChanMake:
			walkE(x.Cap)
		case *ir.RecvExpr:
			walkE(x.Channel)
		case *ir.TryExpr:
			serial = true
			walkE(x.Operand)
		}
	}
	walkS = func(list []ir.Stmt) {
		for _, st := range list {
			if st == skip {
				continue
			}
			switch s := st.(type) {
			case *ir.LocalSet:
				if outer[s.LocalID] {
					serial = true
				}
				out[s.LocalID] = true
				walkE(s.Val)
			case *ir.GlobalSet:
				serial = true
				walkE(s.Val)
			case *ir.FieldSet:
				if base, ok := s.Base.(*ir.LocalGet); ok && outer[base.LocalID] {
					serial = true
				}
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *ir.MemCopy:
				walkE(s.Dst)
				walkE(s.Src)
				walkE(s.Len)
			case *ir.MemZero:
				walkE(s.Dst)
				walkE(s.Len)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				out[s.ItemID] = true
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *ir.Break:
				serial = true
			case *ir.Return:
				serial = true
				walkE(s.Val)
			case *ir.Fail:
				serial = true
				walkE(s.Val)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.ArenaBlock:
				if s.LocalID >= 0 {
					out[s.LocalID] = true
				}
				walkE(s.Capacity)
				walkS(s.Body)
			case *ir.RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *ir.MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					walkS(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					if arm.BindID >= 0 {
						out[arm.BindID] = true
					}
					walkE(arm.Channel)
					walkE(arm.SendVal)
					walkS(arm.Body)
				}
			case *ir.SendStmt:
				walkE(s.Channel)
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(stmts)
	return serial
}
