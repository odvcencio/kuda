package verify

import (
	"errors"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// DiagConstantTimeViolation is emitted when secret-tainted data reaches a
// branch, table index, loop bound, or variable-time division/modulo inside a
// `@constant_time` or `secret`-annotated function.
const DiagConstantTimeViolation = "KD4401"

// ConstTimeViolation describes one timing or cache side-channel violation.
// Kind is one of: "secret_branch", "secret_index", "secret_div_mod", "secret_loop_cond".
type ConstTimeViolation struct {
	Code   string `json:"code"`
	Func   string `json:"func"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// ConstTimeReport summarizes static constant-time verification over a module.
type ConstTimeReport struct {
	CheckedFuncs int                  `json:"checked_funcs"`
	Passed       bool                 `json:"passed"`
	Violations   []ConstTimeViolation `json:"violations,omitempty"`
}

// VerifyConstantTime runs fixed-point forward taint propagation over every
// function in mod carrying `@constant_time` or `secret`-named/`@secret`
// parameters or locals, failing closed with KD4401 if secret-tainted data
// controls control flow, memory indexing, loop bounds, or `/` / `%`.
//
// Slice lengths (`*ir.SliceLen`) are modeled as public metadata so constant-time
// buffer comparisons like `ct_eq_bytes` validate without false positives while
// still tainting element reads (`a[i]`).
//
// Pure in-memory: performs zero filesystem or memfs access.
func VerifyConstantTime(mod *ir.Module) (*ConstTimeReport, error) {
	if mod == nil {
		return nil, errors.New("verify: nil module passed to VerifyConstantTime")
	}
	rep := &ConstTimeReport{Passed: true}
	for _, fn := range mod.Funcs {
		if fn == nil || len(fn.Body) == 0 {
			continue
		}
		seed, shouldCheck := seedSecretTaints(fn)
		if !shouldCheck {
			continue
		}
		rep.CheckedFuncs++

		tainted := make(map[int]bool, len(seed))
		for id := range seed {
			tainted[id] = true
		}
		taintedGlobals := make(map[int]bool)

		// Fixed-point forward taint propagation.
		maxIters := len(fn.Params) + len(fn.Locals) + 4
		for iter := 0; iter < maxIters; iter++ {
			changed := ctPropagateBlock(fn.Body, tainted, taintedGlobals, false)
			if !changed {
				break
			}
		}

		// Collect violations deterministically once taint reaches fixed point.
		ctCheckBlock(fn.Name, fn.Body, tainted, taintedGlobals, &rep.Violations)
	}
	rep.Passed = len(rep.Violations) == 0
	return rep, nil
}

// VerifyConstantTimeAfterOpt runs VerifyConstantTime both before and after
// ir.OptimizeModule(mod) to prove the optimizer introduces no secret-dependent
// branch, lookup, loop bound, or division/modulo.
func VerifyConstantTimeAfterOpt(mod *ir.Module) (*ConstTimeReport, error) {
	if mod == nil {
		return nil, errors.New("verify: nil module passed to VerifyConstantTimeAfterOpt")
	}
	pre, err := VerifyConstantTime(mod)
	if err != nil {
		return nil, err
	}
	if !pre.Passed {
		return pre, nil
	}
	ir.OptimizeModule(mod)
	return VerifyConstantTime(mod)
}

func seedSecretTaints(fn *ir.Func) (map[int]bool, bool) {
	isCT := false
	namedSecrets := make(map[string]bool)
	for _, raw := range fn.Attrs {
		a := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		low := strings.ToLower(a)
		switch {
		case low == "constant_time":
			isCT = true
		case low == "secret":
			// Bare @secret on a function treats all parameters as secret.
			for _, p := range fn.Params {
				namedSecrets[strings.ToLower(p.Name)] = true
				namedSecrets[strings.ToLower(p.RawName)] = true
			}
		case strings.HasPrefix(low, "secret(") && strings.HasSuffix(low, ")"):
			inner := strings.TrimSpace(low[len("secret(") : len(low)-1])
			for _, part := range strings.Split(inner, ",") {
				name := strings.TrimSpace(part)
				if name != "" {
					namedSecrets[name] = true
				}
			}
		}
	}

	tainted := make(map[int]bool)
	checkLocal := func(loc ir.Local) {
		n := strings.ToLower(loc.Name)
		rn := strings.ToLower(loc.RawName)
		if strings.HasPrefix(n, "secret") || strings.HasPrefix(rn, "secret") ||
			namedSecrets[n] || namedSecrets[rn] {
			tainted[loc.ID] = true
		}
	}
	for _, p := range fn.Params {
		checkLocal(p)
	}
	for _, l := range fn.Locals {
		checkLocal(l)
	}

	// If annotated @constant_time without explicit secret names, treat all params
	// as secret-bearing inputs (SliceLen remains public metadata).
	if isCT && len(tainted) == 0 {
		for _, p := range fn.Params {
			tainted[p.ID] = true
		}
	}
	return tainted, isCT || len(tainted) > 0
}

func ctExprTainted(e ir.Expr, tainted, taintedGlobals map[int]bool) bool {
	if e == nil {
		return false
	}
	switch ex := e.(type) {
	case *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool, *ir.ConstStr, *ir.ConstBytes, *ir.ConstNull:
		return false
	case *ir.LocalGet:
		return tainted[ex.LocalID]
	case *ir.GlobalGet:
		return taintedGlobals[ex.GlobalID]
	case *ir.SliceLen:
		// Slice lengths are public metadata so constant-time loops over buffers pass cleanly.
		return false
	case *ir.SlicePtr:
		return ctExprTainted(ex.Slice, tainted, taintedGlobals)
	case *ir.SliceMake:
		return ctExprTainted(ex.Ptr, tainted, taintedGlobals) || ctExprTainted(ex.Len, tainted, taintedGlobals)
	case *ir.SliceSub:
		return ctExprTainted(ex.Slice, tainted, taintedGlobals) ||
			ctExprTainted(ex.Start, tainted, taintedGlobals) ||
			ctExprTainted(ex.End, tainted, taintedGlobals)
	case *ir.Unary:
		return ctExprTainted(ex.Operand, tainted, taintedGlobals)
	case *ir.Binary:
		return ctExprTainted(ex.Left, tainted, taintedGlobals) || ctExprTainted(ex.Right, tainted, taintedGlobals)
	case *ir.Cast:
		return ctExprTainted(ex.Src, tainted, taintedGlobals)
	case *ir.FieldGet:
		return ctExprTainted(ex.Base, tainted, taintedGlobals)
	case *ir.IndexGet:
		return ctExprTainted(ex.Base, tainted, taintedGlobals) || ctExprTainted(ex.Index, tainted, taintedGlobals)
	case *ir.StructLit:
		for _, f := range ex.Fields {
			if ctExprTainted(f.Val, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.ArrayLit:
		for _, el := range ex.Elems {
			if ctExprTainted(el, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.MakeEnum:
		for _, p := range ex.Payload {
			if ctExprTainted(p, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.TagOf:
		return ctExprTainted(ex.Val, tainted, taintedGlobals)
	case *ir.MemLoad:
		return ctExprTainted(ex.Addr, tainted, taintedGlobals)
	case *ir.MemEq:
		return ctExprTainted(ex.A, tainted, taintedGlobals) ||
			ctExprTainted(ex.B, tainted, taintedGlobals) ||
			ctExprTainted(ex.Len, tainted, taintedGlobals)
	case *ir.SimdOp:
		for _, a := range ex.Args {
			if ctExprTainted(a, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.MathUnary:
		return ctExprTainted(ex.Arg, tainted, taintedGlobals)
	case *ir.MathBinary:
		return ctExprTainted(ex.A, tainted, taintedGlobals) || ctExprTainted(ex.B, tainted, taintedGlobals)
	case *ir.Call:
		for _, a := range ex.Args {
			if ctExprTainted(a, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.ChanMake:
		return ctExprTainted(ex.Cap, tainted, taintedGlobals)
	case *ir.RecvExpr:
		return ctExprTainted(ex.Channel, tainted, taintedGlobals)
	case *ir.TryExpr:
		return ctExprTainted(ex.Operand, tainted, taintedGlobals)
	case *ir.HostGetProp:
		return ctExprTainted(ex.Obj, tainted, taintedGlobals)
	case *ir.HostGetIndex:
		return ctExprTainted(ex.Obj, tainted, taintedGlobals) || ctExprTainted(ex.Index, tainted, taintedGlobals)
	case *ir.HostCallMethod:
		if ctExprTainted(ex.Obj, tainted, taintedGlobals) {
			return true
		}
		for _, a := range ex.Args {
			if ctExprTainted(a, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.HostCallValue:
		if ctExprTainted(ex.Callee, tainted, taintedGlobals) {
			return true
		}
		for _, a := range ex.Args {
			if ctExprTainted(a, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	case *ir.JSIntrinsic:
		for _, a := range ex.Args {
			if ctExprTainted(a, tainted, taintedGlobals) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func ctPropagateBlock(stmts []ir.Stmt, tainted, taintedGlobals map[int]bool, ctrlTainted bool) bool {
	changed := false
	markLocal := func(id int) {
		if !tainted[id] {
			tainted[id] = true
			changed = true
		}
	}
	markGlobal := func(id int) {
		if !taintedGlobals[id] {
			taintedGlobals[id] = true
			changed = true
		}
	}

	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			if ctrlTainted || ctExprTainted(s.Val, tainted, taintedGlobals) {
				markLocal(s.LocalID)
			}
		case *ir.GlobalSet:
			if ctrlTainted || ctExprTainted(s.Val, tainted, taintedGlobals) {
				markGlobal(s.GlobalID)
			}
		case *ir.FieldSet:
			if lg, ok := s.Base.(*ir.LocalGet); ok && (ctrlTainted || ctExprTainted(s.Val, tainted, taintedGlobals)) {
				markLocal(lg.LocalID)
			}
		case *ir.IndexSet:
			if lg, ok := s.Base.(*ir.LocalGet); ok && (ctrlTainted || ctExprTainted(s.Index, tainted, taintedGlobals) || ctExprTainted(s.Val, tainted, taintedGlobals)) {
				markLocal(lg.LocalID)
			}
		case *ir.If:
			sub := ctrlTainted || ctExprTainted(s.Cond, tainted, taintedGlobals)
			if ctPropagateBlock(s.Then, tainted, taintedGlobals, sub) {
				changed = true
			}
			if ctPropagateBlock(s.Else, tainted, taintedGlobals, sub) {
				changed = true
			}
		case *ir.While:
			sub := ctrlTainted || ctExprTainted(s.Cond, tainted, taintedGlobals)
			if ctPropagateBlock(s.Body, tainted, taintedGlobals, sub) {
				changed = true
			}
		case *ir.ForRange:
			boundTainted := ctrlTainted || ctExprTainted(s.Start, tainted, taintedGlobals) || ctExprTainted(s.End, tainted, taintedGlobals)
			if boundTainted {
				markLocal(s.ItemID)
			}
			if ctPropagateBlock(s.Body, tainted, taintedGlobals, boundTainted) {
				changed = true
			}
		case *ir.Switch:
			sub := ctrlTainted || ctExprTainted(s.Scrutinee, tainted, taintedGlobals)
			for _, c := range s.Cases {
				if ctPropagateBlock(c.Body, tainted, taintedGlobals, sub) {
					changed = true
				}
			}
			if ctPropagateBlock(s.Default, tainted, taintedGlobals, sub) {
				changed = true
			}
		case *ir.Defer:
			if ctPropagateBlock(s.Body, tainted, taintedGlobals, ctrlTainted) {
				changed = true
			}
		case *ir.ArenaBlock:
			if ctPropagateBlock(s.Body, tainted, taintedGlobals, ctrlTainted) {
				changed = true
			}
		case *ir.RforkBlock:
			if ctPropagateBlock(s.Body, tainted, taintedGlobals, ctrlTainted) {
				changed = true
			}
		case *ir.ParBlock:
			for _, br := range s.Branches {
				if ctPropagateBlock(br, tainted, taintedGlobals, ctrlTainted) {
					changed = true
				}
			}
		case *ir.AltBlock:
			for _, arm := range s.Arms {
				if ctPropagateBlock(arm.Body, tainted, taintedGlobals, ctrlTainted) {
					changed = true
				}
			}
		}
	}
	return changed
}

func ctCheckBlock(fnName string, stmts []ir.Stmt, tainted, taintedGlobals map[int]bool, out *[]ConstTimeViolation) {
	add := func(kind, detail string) {
		*out = append(*out, ConstTimeViolation{
			Code:   DiagConstantTimeViolation,
			Func:   fnName,
			Kind:   kind,
			Detail: detail,
		})
	}

	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.GlobalSet:
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.FieldSet:
			ctCheckExpr(fnName, s.Base, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.IndexSet:
			ctCheckExpr(fnName, s.Base, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Index, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
			if ctExprTainted(s.Index, tainted, taintedGlobals) {
				add("secret_index", fmt.Sprintf("secret-tainted write index at line %d", s.Pos.Line))
			}
		case *ir.MemStore:
			ctCheckExpr(fnName, s.Addr, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
			if ctExprTainted(s.Addr, tainted, taintedGlobals) {
				add("secret_index", fmt.Sprintf("secret-tainted memory store address at line %d", s.Pos.Line))
			}
		case *ir.MemCopy:
			ctCheckExpr(fnName, s.Dst, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Src, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Len, tainted, taintedGlobals, out)
			if ctExprTainted(s.Dst, tainted, taintedGlobals) || ctExprTainted(s.Src, tainted, taintedGlobals) {
				add("secret_index", fmt.Sprintf("secret-tainted memcopy address at line %d", s.Pos.Line))
			}
		case *ir.MemZero:
			ctCheckExpr(fnName, s.Dst, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Len, tainted, taintedGlobals, out)
			if ctExprTainted(s.Dst, tainted, taintedGlobals) {
				add("secret_index", fmt.Sprintf("secret-tainted memzero address at line %d", s.Pos.Line))
			}
		case *ir.HostSetIndex:
			ctCheckExpr(fnName, s.Index, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
			if ctExprTainted(s.Index, tainted, taintedGlobals) {
				add("secret_index", fmt.Sprintf("secret-tainted host index write at line %d", s.Pos.Line))
			}
		case *ir.HostSetProp:
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.If:
			ctCheckExpr(fnName, s.Cond, tainted, taintedGlobals, out)
			if ctExprTainted(s.Cond, tainted, taintedGlobals) {
				add("secret_branch", fmt.Sprintf("secret-tainted if condition at line %d", s.Pos.Line))
			}
			ctCheckBlock(fnName, s.Then, tainted, taintedGlobals, out)
			ctCheckBlock(fnName, s.Else, tainted, taintedGlobals, out)
		case *ir.While:
			ctCheckExpr(fnName, s.Cond, tainted, taintedGlobals, out)
			if ctExprTainted(s.Cond, tainted, taintedGlobals) {
				add("secret_loop_cond", fmt.Sprintf("secret-tainted while condition at line %d", s.Pos.Line))
			}
			ctCheckBlock(fnName, s.Body, tainted, taintedGlobals, out)
		case *ir.ForRange:
			ctCheckExpr(fnName, s.Start, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.End, tainted, taintedGlobals, out)
			if ctExprTainted(s.Start, tainted, taintedGlobals) || ctExprTainted(s.End, tainted, taintedGlobals) {
				add("secret_loop_cond", fmt.Sprintf("secret-tainted for-range bound at line %d", s.Pos.Line))
			}
			ctCheckBlock(fnName, s.Body, tainted, taintedGlobals, out)
		case *ir.Switch:
			ctCheckExpr(fnName, s.Scrutinee, tainted, taintedGlobals, out)
			if ctExprTainted(s.Scrutinee, tainted, taintedGlobals) {
				add("secret_branch", fmt.Sprintf("secret-tainted switch scrutinee at line %d", s.Pos.Line))
			}
			for _, c := range s.Cases {
				ctCheckBlock(fnName, c.Body, tainted, taintedGlobals, out)
			}
			ctCheckBlock(fnName, s.Default, tainted, taintedGlobals, out)
		case *ir.Return:
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.Fail:
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.Defer:
			ctCheckBlock(fnName, s.Body, tainted, taintedGlobals, out)
		case *ir.ArenaBlock:
			ctCheckExpr(fnName, s.Capacity, tainted, taintedGlobals, out)
			ctCheckBlock(fnName, s.Body, tainted, taintedGlobals, out)
		case *ir.RforkBlock:
			ctCheckExpr(fnName, s.Flags, tainted, taintedGlobals, out)
			ctCheckBlock(fnName, s.Body, tainted, taintedGlobals, out)
		case *ir.ParBlock:
			for _, br := range s.Branches {
				ctCheckBlock(fnName, br, tainted, taintedGlobals, out)
			}
		case *ir.AltBlock:
			for _, arm := range s.Arms {
				ctCheckExpr(fnName, arm.Channel, tainted, taintedGlobals, out)
				ctCheckExpr(fnName, arm.SendVal, tainted, taintedGlobals, out)
				ctCheckBlock(fnName, arm.Body, tainted, taintedGlobals, out)
			}
		case *ir.SendStmt:
			ctCheckExpr(fnName, s.Channel, tainted, taintedGlobals, out)
			ctCheckExpr(fnName, s.Val, tainted, taintedGlobals, out)
		case *ir.Eval:
			ctCheckExpr(fnName, s.Expr, tainted, taintedGlobals, out)
		}
	}
}

func ctCheckExpr(fnName string, e ir.Expr, tainted, taintedGlobals map[int]bool, out *[]ConstTimeViolation) {
	if e == nil {
		return
	}
	add := func(kind, detail string) {
		*out = append(*out, ConstTimeViolation{
			Code:   DiagConstantTimeViolation,
			Func:   fnName,
			Kind:   kind,
			Detail: detail,
		})
	}
	switch ex := e.(type) {
	case *ir.Binary:
		ctCheckExpr(fnName, ex.Left, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.Right, tainted, taintedGlobals, out)
		if (ex.Op == "/" || ex.Op == "%") &&
			(ctExprTainted(ex.Left, tainted, taintedGlobals) || ctExprTainted(ex.Right, tainted, taintedGlobals)) {
			add("secret_div_mod", fmt.Sprintf("secret-tainted operand in variable-time %q", ex.Op))
		}
	case *ir.IndexGet:
		ctCheckExpr(fnName, ex.Base, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.Index, tainted, taintedGlobals, out)
		if ctExprTainted(ex.Index, tainted, taintedGlobals) {
			add("secret_index", "secret-tainted table lookup index")
		}
	case *ir.SliceSub:
		ctCheckExpr(fnName, ex.Slice, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.Start, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.End, tainted, taintedGlobals, out)
		if ctExprTainted(ex.Start, tainted, taintedGlobals) || ctExprTainted(ex.End, tainted, taintedGlobals) {
			add("secret_index", "secret-tainted subslice bound")
		}
	case *ir.MemLoad:
		ctCheckExpr(fnName, ex.Addr, tainted, taintedGlobals, out)
		if ctExprTainted(ex.Addr, tainted, taintedGlobals) {
			add("secret_index", "secret-tainted memory load address")
		}
	case *ir.HostGetIndex:
		ctCheckExpr(fnName, ex.Obj, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.Index, tainted, taintedGlobals, out)
		if ctExprTainted(ex.Index, tainted, taintedGlobals) {
			add("secret_index", "secret-tainted host index lookup")
		}
	case *ir.Unary:
		ctCheckExpr(fnName, ex.Operand, tainted, taintedGlobals, out)
	case *ir.Cast:
		ctCheckExpr(fnName, ex.Src, tainted, taintedGlobals, out)
	case *ir.FieldGet:
		ctCheckExpr(fnName, ex.Base, tainted, taintedGlobals, out)
	case *ir.StructLit:
		for _, f := range ex.Fields {
			ctCheckExpr(fnName, f.Val, tainted, taintedGlobals, out)
		}
	case *ir.ArrayLit:
		for _, el := range ex.Elems {
			ctCheckExpr(fnName, el, tainted, taintedGlobals, out)
		}
	case *ir.MakeEnum:
		for _, p := range ex.Payload {
			ctCheckExpr(fnName, p, tainted, taintedGlobals, out)
		}
	case *ir.TagOf:
		ctCheckExpr(fnName, ex.Val, tainted, taintedGlobals, out)
	case *ir.MemEq:
		ctCheckExpr(fnName, ex.A, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.B, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.Len, tainted, taintedGlobals, out)
	case *ir.SliceMake:
		ctCheckExpr(fnName, ex.Ptr, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.Len, tainted, taintedGlobals, out)
	case *ir.SlicePtr:
		ctCheckExpr(fnName, ex.Slice, tainted, taintedGlobals, out)
	case *ir.SliceLen:
		ctCheckExpr(fnName, ex.Slice, tainted, taintedGlobals, out)
	case *ir.SimdOp:
		for _, a := range ex.Args {
			ctCheckExpr(fnName, a, tainted, taintedGlobals, out)
		}
	case *ir.MathUnary:
		ctCheckExpr(fnName, ex.Arg, tainted, taintedGlobals, out)
	case *ir.MathBinary:
		ctCheckExpr(fnName, ex.A, tainted, taintedGlobals, out)
		ctCheckExpr(fnName, ex.B, tainted, taintedGlobals, out)
	case *ir.Call:
		for _, a := range ex.Args {
			ctCheckExpr(fnName, a, tainted, taintedGlobals, out)
		}
	case *ir.ChanMake:
		ctCheckExpr(fnName, ex.Cap, tainted, taintedGlobals, out)
	case *ir.RecvExpr:
		ctCheckExpr(fnName, ex.Channel, tainted, taintedGlobals, out)
	case *ir.TryExpr:
		ctCheckExpr(fnName, ex.Operand, tainted, taintedGlobals, out)
	case *ir.HostGetProp:
		ctCheckExpr(fnName, ex.Obj, tainted, taintedGlobals, out)
	case *ir.HostCallMethod:
		ctCheckExpr(fnName, ex.Obj, tainted, taintedGlobals, out)
		for _, a := range ex.Args {
			ctCheckExpr(fnName, a, tainted, taintedGlobals, out)
		}
	case *ir.HostCallValue:
		ctCheckExpr(fnName, ex.Callee, tainted, taintedGlobals, out)
		for _, a := range ex.Args {
			ctCheckExpr(fnName, a, tainted, taintedGlobals, out)
		}
	case *ir.JSIntrinsic:
		for _, a := range ex.Args {
			ctCheckExpr(fnName, a, tainted, taintedGlobals, out)
		}
	}
}
