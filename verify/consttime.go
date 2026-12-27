package verify

import (
	"errors"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// DiagConstantTimeViolation is emitted when secret-tainted data reaches a
// branch, table index, loop bound, or variable-time division/modulo inside a
// `@constant_time` or `secret`-annotated function (or any intra-module helper,
// global, or memory location reachable by secret taint).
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

type ctModuleState struct {
	byName         map[string]*ir.Func
	active         map[string]bool
	localTaint     map[string]map[int]bool
	retTaint       map[string]bool
	memTaint       map[string]bool
	taintedGlobals map[int]bool
}

func (ms *ctModuleState) markLocal(fnName string, id int) bool {
	m := ms.localTaint[fnName]
	if m == nil {
		m = make(map[int]bool)
		ms.localTaint[fnName] = m
	}
	if m[id] {
		return false
	}
	m[id] = true
	return true
}

func (ms *ctModuleState) markActive(fnName string) bool {
	if ms.active[fnName] {
		return false
	}
	ms.active[fnName] = true
	return true
}

func (ms *ctModuleState) markGlobal(gid int) bool {
	if ms.taintedGlobals[gid] {
		return false
	}
	ms.taintedGlobals[gid] = true
	return true
}

func (ms *ctModuleState) markRet(fnName string) bool {
	if ms.retTaint[fnName] {
		return false
	}
	ms.retTaint[fnName] = true
	return true
}

func (ms *ctModuleState) markMem(fnName string) bool {
	if ms.memTaint[fnName] {
		return false
	}
	ms.memTaint[fnName] = true
	return true
}

// VerifyConstantTime runs module-wide fixed-point interprocedural forward taint
// propagation across `@constant_time`, `@secret`/`@secret(...)`, and `secret*`
// functions, propagating secrecy through unmarked intra-module callees, return
// values, globals, and memory stores so secrets cannot be laundered past KD4401.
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
	ms := &ctModuleState{
		byName:         make(map[string]*ir.Func, len(mod.Funcs)),
		active:         make(map[string]bool),
		localTaint:     make(map[string]map[int]bool, len(mod.Funcs)),
		retTaint:       make(map[string]bool),
		memTaint:       make(map[string]bool),
		taintedGlobals: make(map[int]bool),
	}

	for _, fn := range mod.Funcs {
		if fn == nil || len(fn.Body) == 0 {
			continue
		}
		ms.byName[fn.Name] = fn
		seed, shouldCheck := seedSecretTaints(fn)
		if !shouldCheck {
			continue
		}
		ms.active[fn.Name] = true
		for id := range seed {
			ms.markLocal(fn.Name, id)
		}
	}

	// Module-wide fixed-point interprocedural propagation.
	maxIters := len(mod.Funcs)*4 + 8
	for iter := 0; iter < maxIters; iter++ {
		changed := false
		for _, fn := range mod.Funcs {
			if fn == nil || len(fn.Body) == 0 {
				continue
			}
			// Any function reading a tainted global joins the active checking set.
			if len(ms.taintedGlobals) > 0 && !ms.active[fn.Name] && ctBlockReadsAnyGlobal(fn.Body, ms.taintedGlobals) {
				if ms.markActive(fn.Name) {
					changed = true
				}
			}
			if !ms.active[fn.Name] {
				continue
			}
			if ctPropagateBlock(ms, fn.Name, fn.Body, false) {
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	rep := &ConstTimeReport{Passed: true}
	for _, fn := range mod.Funcs {
		if fn == nil || len(fn.Body) == 0 || !ms.active[fn.Name] {
			continue
		}
		rep.CheckedFuncs++
		tainted := ms.localTaint[fn.Name]
		ctCheckBlock(ms, fn.Name, fn.Body, tainted, &rep.Violations)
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

	if isCT && len(tainted) == 0 {
		for _, p := range fn.Params {
			tainted[p.ID] = true
		}
	}
	return tainted, isCT || len(tainted) > 0
}

func ctBlockReadsAnyGlobal(stmts []ir.Stmt, taintedGlobals map[int]bool) bool {
	found := false
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch ex := e.(type) {
		case *ir.GlobalGet:
			if taintedGlobals[ex.GlobalID] {
				found = true
			}
		case *ir.Unary:
			walkE(ex.Operand)
		case *ir.Binary:
			walkE(ex.Left)
			walkE(ex.Right)
		case *ir.Cast:
			walkE(ex.Src)
		case *ir.FieldGet:
			walkE(ex.Base)
		case *ir.IndexGet:
			walkE(ex.Base)
			walkE(ex.Index)
		case *ir.StructLit:
			for _, f := range ex.Fields {
				walkE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleGet:
			walkE(ex.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkE(ex.Grant)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.CapDelegate:
			walkE(ex.Grant)
		case *ir.MakeEnum:
			for _, p := range ex.Payload {
				walkE(p)
			}
		case *ir.TagOf:
			walkE(ex.Val)
		case *ir.MemLoad:
			walkE(ex.Addr)
		case *ir.SliceSub:
			walkE(ex.Slice)
			walkE(ex.Start)
			walkE(ex.End)
		case *ir.Call:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.TryExpr:
			walkE(ex.Operand)
			walkE(ex.TraceBuf)
		case *ir.ResultMake:
			walkE(ex.Value)
		case *ir.ResultTag:
			walkE(ex.Base)
		case *ir.ResultPayload:
			walkE(ex.Base)
		}
	}
	walkS = func(ss []ir.Stmt) {
		for _, st := range ss {
			if found {
				return
			}
			switch s := st.(type) {
			case *ir.LocalSet:
				walkE(s.Val)
			case *ir.GlobalSet:
				walkE(s.Val)
			case *ir.FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Fail:
				walkE(s.Val)
			case *ir.TraceAppend:
				walkE(s.Buffer)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.ArenaBlock:
				walkE(s.Capacity)
				walkS(s.Body)
			case *ir.RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(stmts)
	return found
}

func ctExprTainted(ms *ctModuleState, fnName string, e ir.Expr) bool {
	if e == nil {
		return false
	}
	tainted := ms.localTaint[fnName]
	switch ex := e.(type) {
	case *ir.ConstInt, *ir.ConstInt128, *ir.ConstFloat, *ir.ConstBool, *ir.ConstStr, *ir.ConstBytes, *ir.ConstNull:
		return false
	case *ir.LocalGet:
		return tainted[ex.LocalID]
	case *ir.GlobalGet:
		return ms.taintedGlobals[ex.GlobalID]
	case *ir.SliceLen:
		// Slice lengths are public metadata so constant-time loops over buffers pass cleanly.
		return false
	case *ir.SlicePtr:
		return ctExprTainted(ms, fnName, ex.Slice)
	case *ir.SliceMake:
		return ctExprTainted(ms, fnName, ex.Ptr) || ctExprTainted(ms, fnName, ex.Len)
	case *ir.SliceSub:
		return ctExprTainted(ms, fnName, ex.Slice) ||
			ctExprTainted(ms, fnName, ex.Start) ||
			ctExprTainted(ms, fnName, ex.End)
	case *ir.Unary:
		return ctExprTainted(ms, fnName, ex.Operand)
	case *ir.Binary:
		return ctExprTainted(ms, fnName, ex.Left) || ctExprTainted(ms, fnName, ex.Right)
	case *ir.Cast:
		return ctExprTainted(ms, fnName, ex.Src)
	case *ir.FieldGet:
		return ctExprTainted(ms, fnName, ex.Base)
	case *ir.IndexGet:
		return ctExprTainted(ms, fnName, ex.Base) || ctExprTainted(ms, fnName, ex.Index)
	case *ir.StructLit:
		for _, f := range ex.Fields {
			if ctExprTainted(ms, fnName, f.Val) {
				return true
			}
		}
		return false
	case *ir.ArrayLit:
		for _, el := range ex.Elems {
			if ctExprTainted(ms, fnName, el) {
				return true
			}
		}
		return false
	case *ir.TupleLit:
		for _, el := range ex.Elems {
			if ctExprTainted(ms, fnName, el) {
				return true
			}
		}
		return false
	case *ir.TupleGet:
		return ctExprTainted(ms, fnName, ex.Base)
	case *ir.CapAcquire:
		return false
	case *ir.CapInvoke:
		if ctExprTainted(ms, fnName, ex.Grant) {
			return true
		}
		for _, a := range ex.Args {
			if ctExprTainted(ms, fnName, a) {
				return true
			}
		}
		return false
	case *ir.CapDelegate:
		return ctExprTainted(ms, fnName, ex.Grant)
	case *ir.MakeEnum:
		for _, p := range ex.Payload {
			if ctExprTainted(ms, fnName, p) {
				return true
			}
		}
		return false
	case *ir.TagOf:
		return ctExprTainted(ms, fnName, ex.Val)
	case *ir.MemLoad:
		return ms.memTaint[fnName] || ctExprTainted(ms, fnName, ex.Addr)
	case *ir.MemEq:
		return ctExprTainted(ms, fnName, ex.A) ||
			ctExprTainted(ms, fnName, ex.B) ||
			ctExprTainted(ms, fnName, ex.Len)
	case *ir.SimdOp:
		for _, a := range ex.Args {
			if ctExprTainted(ms, fnName, a) {
				return true
			}
		}
		return ctExprTainted(ms, fnName, ex.Active)
	case *ir.MathUnary:
		return ctExprTainted(ms, fnName, ex.Arg)
	case *ir.MathBinary:
		return ctExprTainted(ms, fnName, ex.A) || ctExprTainted(ms, fnName, ex.B)
	case *ir.MulHigh:
		return ctExprTainted(ms, fnName, ex.Left) || ctExprTainted(ms, fnName, ex.Right)
	case *ir.Call:
		if ms.retTaint[ex.FuncName] {
			return true
		}
		for _, a := range ex.Args {
			if ctExprTainted(ms, fnName, a) {
				return true
			}
		}
		return false
	case *ir.ChanMake:
		return ctExprTainted(ms, fnName, ex.Cap)
	case *ir.RecvExpr:
		return ctExprTainted(ms, fnName, ex.Channel)
	case *ir.TryExpr:
		return ctExprTainted(ms, fnName, ex.Operand)
	case *ir.HostGetProp:
		return ctExprTainted(ms, fnName, ex.Obj)
	case *ir.HostGetIndex:
		return ctExprTainted(ms, fnName, ex.Obj) || ctExprTainted(ms, fnName, ex.Index)
	case *ir.HostCallMethod:
		if ctExprTainted(ms, fnName, ex.Obj) {
			return true
		}
		for _, a := range ex.Args {
			if ctExprTainted(ms, fnName, a) {
				return true
			}
		}
		return false
	case *ir.HostCallValue:
		if ctExprTainted(ms, fnName, ex.Callee) {
			return true
		}
		for _, a := range ex.Args {
			if ctExprTainted(ms, fnName, a) {
				return true
			}
		}
		return false
	case *ir.JSIntrinsic:
		for _, a := range ex.Args {
			if ctExprTainted(ms, fnName, a) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func ctPropagateCallsInExpr(ms *ctModuleState, fnName string, e ir.Expr) bool {
	if e == nil {
		return false
	}
	changed := false
	switch ex := e.(type) {
	case *ir.Call:
		if callee := ms.byName[ex.FuncName]; callee != nil {
			for i, a := range ex.Args {
				if ctPropagateCallsInExpr(ms, fnName, a) {
					changed = true
				}
				if i < len(callee.Params) && ctExprTainted(ms, fnName, a) {
					if ms.markActive(callee.Name) {
						changed = true
					}
					if ms.markLocal(callee.Name, callee.Params[i].ID) {
						changed = true
					}
				}
			}
		} else {
			for _, a := range ex.Args {
				if ctPropagateCallsInExpr(ms, fnName, a) {
					changed = true
				}
			}
		}
	case *ir.Unary:
		return ctPropagateCallsInExpr(ms, fnName, ex.Operand)
	case *ir.Binary:
		c1 := ctPropagateCallsInExpr(ms, fnName, ex.Left)
		c2 := ctPropagateCallsInExpr(ms, fnName, ex.Right)
		return c1 || c2
	case *ir.Cast:
		return ctPropagateCallsInExpr(ms, fnName, ex.Src)
	case *ir.FieldGet:
		return ctPropagateCallsInExpr(ms, fnName, ex.Base)
	case *ir.IndexGet:
		c1 := ctPropagateCallsInExpr(ms, fnName, ex.Base)
		c2 := ctPropagateCallsInExpr(ms, fnName, ex.Index)
		return c1 || c2
	case *ir.StructLit:
		for _, f := range ex.Fields {
			if ctPropagateCallsInExpr(ms, fnName, f.Val) {
				changed = true
			}
		}
	case *ir.ArrayLit:
		for _, el := range ex.Elems {
			if ctPropagateCallsInExpr(ms, fnName, el) {
				changed = true
			}
		}
	case *ir.TupleLit:
		for _, el := range ex.Elems {
			if ctPropagateCallsInExpr(ms, fnName, el) {
				changed = true
			}
		}
	case *ir.TupleGet:
		return ctPropagateCallsInExpr(ms, fnName, ex.Base)
	case *ir.CapAcquire:
		return false
	case *ir.CapInvoke:
		c1 := ctPropagateCallsInExpr(ms, fnName, ex.Grant)
		for _, a := range ex.Args {
			if ctPropagateCallsInExpr(ms, fnName, a) {
				c1 = true
			}
		}
		return c1
	case *ir.CapDelegate:
		return ctPropagateCallsInExpr(ms, fnName, ex.Grant)
	case *ir.MakeEnum:
		for _, p := range ex.Payload {
			if ctPropagateCallsInExpr(ms, fnName, p) {
				changed = true
			}
		}
	case *ir.TagOf:
		return ctPropagateCallsInExpr(ms, fnName, ex.Val)
	case *ir.MemLoad:
		return ctPropagateCallsInExpr(ms, fnName, ex.Addr)
	case *ir.TryExpr:
		changed := ctPropagateCallsInExpr(ms, fnName, ex.Operand)
		if ex.TraceBuf != nil && ctPropagateCallsInExpr(ms, fnName, ex.TraceBuf) {
			changed = true
		}
		return changed
	case *ir.ResultMake:
		return ctPropagateCallsInExpr(ms, fnName, ex.Value)
	case *ir.ResultTag:
		return ctPropagateCallsInExpr(ms, fnName, ex.Base)
	case *ir.ResultPayload:
		return ctPropagateCallsInExpr(ms, fnName, ex.Base)
	}
	return changed
}

func ctPropagateRootTarget(ms *ctModuleState, fnName string, target ir.Expr) bool {
	for target != nil {
		switch t := target.(type) {
		case *ir.LocalGet:
			return ms.markLocal(fnName, t.LocalID)
		case *ir.GlobalGet:
			return ms.markGlobal(t.GlobalID)
		case *ir.FieldGet:
			target = t.Base
		case *ir.IndexGet:
			target = t.Base
		case *ir.Unary:
			if t.Op == "*" {
				return ms.markMem(fnName)
			}
			target = t.Operand
		default:
			return ms.markMem(fnName)
		}
	}
	return false
}

func ctPropagateBlock(ms *ctModuleState, fnName string, stmts []ir.Stmt, ctrlTainted bool) bool {
	changed := false
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			if ctPropagateCallsInExpr(ms, fnName, s.Val) {
				changed = true
			}
			if ctrlTainted || ctExprTainted(ms, fnName, s.Val) {
				if ms.markLocal(fnName, s.LocalID) {
					changed = true
				}
			}
		case *ir.GlobalSet:
			if ctPropagateCallsInExpr(ms, fnName, s.Val) {
				changed = true
			}
			if ctrlTainted || ctExprTainted(ms, fnName, s.Val) {
				if ms.markGlobal(s.GlobalID) {
					changed = true
				}
			}
		case *ir.FieldSet:
			if ctPropagateCallsInExpr(ms, fnName, s.Val) {
				changed = true
			}
			if ctrlTainted || ctExprTainted(ms, fnName, s.Val) {
				if ctPropagateRootTarget(ms, fnName, s.Base) {
					changed = true
				}
			}
		case *ir.IndexSet:
			if ctPropagateCallsInExpr(ms, fnName, s.Index) || ctPropagateCallsInExpr(ms, fnName, s.Val) {
				changed = true
			}
			if ctrlTainted || ctExprTainted(ms, fnName, s.Index) || ctExprTainted(ms, fnName, s.Val) {
				if ctPropagateRootTarget(ms, fnName, s.Base) {
					changed = true
				}
			}
		case *ir.MemStore:
			if ctPropagateCallsInExpr(ms, fnName, s.Addr) || ctPropagateCallsInExpr(ms, fnName, s.Val) {
				changed = true
			}
			if ctrlTainted || ctExprTainted(ms, fnName, s.Val) {
				if ms.markMem(fnName) {
					changed = true
				}
				if ctPropagateRootTarget(ms, fnName, s.Addr) {
					changed = true
				}
			}
		case *ir.MemCopy:
			if ctrlTainted || ctExprTainted(ms, fnName, s.Src) {
				if ms.markMem(fnName) {
					changed = true
				}
				if ctPropagateRootTarget(ms, fnName, s.Dst) {
					changed = true
				}
			}
		case *ir.If:
			if ctPropagateCallsInExpr(ms, fnName, s.Cond) {
				changed = true
			}
			sub := ctrlTainted || ctExprTainted(ms, fnName, s.Cond)
			if ctPropagateBlock(ms, fnName, s.Then, sub) {
				changed = true
			}
			if ctPropagateBlock(ms, fnName, s.Else, sub) {
				changed = true
			}
		case *ir.While:
			if ctPropagateCallsInExpr(ms, fnName, s.Cond) {
				changed = true
			}
			sub := ctrlTainted || ctExprTainted(ms, fnName, s.Cond)
			if ctPropagateBlock(ms, fnName, s.Body, sub) {
				changed = true
			}
		case *ir.ForRange:
			if ctPropagateCallsInExpr(ms, fnName, s.Start) || ctPropagateCallsInExpr(ms, fnName, s.End) {
				changed = true
			}
			boundTainted := ctrlTainted || ctExprTainted(ms, fnName, s.Start) || ctExprTainted(ms, fnName, s.End)
			if boundTainted {
				if ms.markLocal(fnName, s.ItemID) {
					changed = true
				}
			}
			if ctPropagateBlock(ms, fnName, s.Body, boundTainted) {
				changed = true
			}
		case *ir.Switch:
			if ctPropagateCallsInExpr(ms, fnName, s.Scrutinee) {
				changed = true
			}
			sub := ctrlTainted || ctExprTainted(ms, fnName, s.Scrutinee)
			for _, c := range s.Cases {
				if ctPropagateBlock(ms, fnName, c.Body, sub) {
					changed = true
				}
			}
			if ctPropagateBlock(ms, fnName, s.Default, sub) {
				changed = true
			}
		case *ir.Return:
			if ctPropagateCallsInExpr(ms, fnName, s.Val) {
				changed = true
			}
			if ctrlTainted || ctExprTainted(ms, fnName, s.Val) {
				if ms.markRet(fnName) {
					changed = true
				}
			}
		case *ir.Eval:
			if ctPropagateCallsInExpr(ms, fnName, s.Expr) {
				changed = true
			}
		case *ir.Defer:
			if ctPropagateBlock(ms, fnName, s.Body, ctrlTainted) {
				changed = true
			}
		case *ir.ArenaBlock:
			if ctPropagateBlock(ms, fnName, s.Body, ctrlTainted) {
				changed = true
			}
		case *ir.RforkBlock:
			if ctPropagateBlock(ms, fnName, s.Body, ctrlTainted) {
				changed = true
			}
		case *ir.ParBlock:
			for _, br := range s.Branches {
				if ctPropagateBlock(ms, fnName, br, ctrlTainted) {
					changed = true
				}
			}
		case *ir.AltBlock:
			for _, arm := range s.Arms {
				if ctPropagateBlock(ms, fnName, arm.Body, ctrlTainted) {
					changed = true
				}
			}
		}
	}
	return changed
}

func ctCheckBlock(ms *ctModuleState, fnName string, stmts []ir.Stmt, tainted map[int]bool, out *[]ConstTimeViolation) {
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
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.GlobalSet:
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.FieldSet:
			ctCheckExpr(ms, fnName, s.Base, out)
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.IndexSet:
			ctCheckExpr(ms, fnName, s.Base, out)
			ctCheckExpr(ms, fnName, s.Index, out)
			ctCheckExpr(ms, fnName, s.Val, out)
			if ctExprTainted(ms, fnName, s.Index) {
				add("secret_index", fmt.Sprintf("secret-tainted write index at line %d", s.Pos.Line))
			}
		case *ir.MemStore:
			ctCheckExpr(ms, fnName, s.Addr, out)
			ctCheckExpr(ms, fnName, s.Val, out)
			if ctExprTainted(ms, fnName, s.Addr) {
				add("secret_index", fmt.Sprintf("secret-tainted memory store address at line %d", s.Pos.Line))
			}
		case *ir.MemCopy:
			ctCheckExpr(ms, fnName, s.Dst, out)
			ctCheckExpr(ms, fnName, s.Src, out)
			ctCheckExpr(ms, fnName, s.Len, out)
			if ctExprTainted(ms, fnName, s.Dst) || ctExprTainted(ms, fnName, s.Src) {
				add("secret_index", fmt.Sprintf("secret-tainted memcopy address at line %d", s.Pos.Line))
			}
		case *ir.MemZero:
			ctCheckExpr(ms, fnName, s.Dst, out)
			ctCheckExpr(ms, fnName, s.Len, out)
			if ctExprTainted(ms, fnName, s.Dst) {
				add("secret_index", fmt.Sprintf("secret-tainted memzero address at line %d", s.Pos.Line))
			}
		case *ir.HostSetIndex:
			ctCheckExpr(ms, fnName, s.Index, out)
			ctCheckExpr(ms, fnName, s.Val, out)
			if ctExprTainted(ms, fnName, s.Index) {
				add("secret_index", fmt.Sprintf("secret-tainted host index write at line %d", s.Pos.Line))
			}
		case *ir.HostSetProp:
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.If:
			ctCheckExpr(ms, fnName, s.Cond, out)
			if ctExprTainted(ms, fnName, s.Cond) {
				add("secret_branch", fmt.Sprintf("secret-tainted if condition at line %d", s.Pos.Line))
			}
			ctCheckBlock(ms, fnName, s.Then, tainted, out)
			ctCheckBlock(ms, fnName, s.Else, tainted, out)
		case *ir.While:
			ctCheckExpr(ms, fnName, s.Cond, out)
			if ctExprTainted(ms, fnName, s.Cond) {
				add("secret_loop_cond", fmt.Sprintf("secret-tainted while condition at line %d", s.Pos.Line))
			}
			ctCheckBlock(ms, fnName, s.Body, tainted, out)
		case *ir.ForRange:
			ctCheckExpr(ms, fnName, s.Start, out)
			ctCheckExpr(ms, fnName, s.End, out)
			if ctExprTainted(ms, fnName, s.Start) || ctExprTainted(ms, fnName, s.End) {
				add("secret_loop_cond", fmt.Sprintf("secret-tainted for-range bound at line %d", s.Pos.Line))
			}
			ctCheckBlock(ms, fnName, s.Body, tainted, out)
		case *ir.Switch:
			ctCheckExpr(ms, fnName, s.Scrutinee, out)
			if ctExprTainted(ms, fnName, s.Scrutinee) {
				add("secret_branch", fmt.Sprintf("secret-tainted switch scrutinee at line %d", s.Pos.Line))
			}
			for _, c := range s.Cases {
				ctCheckBlock(ms, fnName, c.Body, tainted, out)
			}
			ctCheckBlock(ms, fnName, s.Default, tainted, out)
		case *ir.Return:
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.Fail:
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.Defer:
			ctCheckBlock(ms, fnName, s.Body, tainted, out)
		case *ir.ArenaBlock:
			ctCheckExpr(ms, fnName, s.Capacity, out)
			ctCheckBlock(ms, fnName, s.Body, tainted, out)
		case *ir.RforkBlock:
			ctCheckExpr(ms, fnName, s.Flags, out)
			ctCheckBlock(ms, fnName, s.Body, tainted, out)
		case *ir.ParBlock:
			for _, br := range s.Branches {
				ctCheckBlock(ms, fnName, br, tainted, out)
			}
		case *ir.AltBlock:
			for _, arm := range s.Arms {
				ctCheckExpr(ms, fnName, arm.Channel, out)
				ctCheckExpr(ms, fnName, arm.SendVal, out)
				ctCheckBlock(ms, fnName, arm.Body, tainted, out)
			}
		case *ir.SendStmt:
			ctCheckExpr(ms, fnName, s.Channel, out)
			ctCheckExpr(ms, fnName, s.Val, out)
		case *ir.CapRevoke:
			ctCheckExpr(ms, fnName, s.Grant, out)
		case *ir.CapClunk:
			ctCheckExpr(ms, fnName, s.Grant, out)
		case *ir.Eval:
			ctCheckExpr(ms, fnName, s.Expr, out)
		}
	}
}

func ctCheckExpr(ms *ctModuleState, fnName string, e ir.Expr, out *[]ConstTimeViolation) {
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
		ctCheckExpr(ms, fnName, ex.Left, out)
		ctCheckExpr(ms, fnName, ex.Right, out)
		if (ex.Op == "/" || ex.Op == "%") &&
			(ctExprTainted(ms, fnName, ex.Left) || ctExprTainted(ms, fnName, ex.Right)) {
			add("secret_div_mod", fmt.Sprintf("secret-tainted operand in variable-time %q", ex.Op))
		}
	case *ir.IndexGet:
		ctCheckExpr(ms, fnName, ex.Base, out)
		ctCheckExpr(ms, fnName, ex.Index, out)
		if ctExprTainted(ms, fnName, ex.Index) {
			add("secret_index", "secret-tainted table lookup index")
		}
	case *ir.SliceSub:
		ctCheckExpr(ms, fnName, ex.Slice, out)
		ctCheckExpr(ms, fnName, ex.Start, out)
		ctCheckExpr(ms, fnName, ex.End, out)
		if ctExprTainted(ms, fnName, ex.Start) || ctExprTainted(ms, fnName, ex.End) {
			add("secret_index", "secret-tainted subslice bound")
		}
	case *ir.MemLoad:
		ctCheckExpr(ms, fnName, ex.Addr, out)
		if ctExprTainted(ms, fnName, ex.Addr) {
			add("secret_index", "secret-tainted memory load address")
		}
	case *ir.HostGetIndex:
		ctCheckExpr(ms, fnName, ex.Obj, out)
		ctCheckExpr(ms, fnName, ex.Index, out)
		if ctExprTainted(ms, fnName, ex.Index) {
			add("secret_index", "secret-tainted host index lookup")
		}
	case *ir.Unary:
		ctCheckExpr(ms, fnName, ex.Operand, out)
	case *ir.Cast:
		ctCheckExpr(ms, fnName, ex.Src, out)
	case *ir.FieldGet:
		ctCheckExpr(ms, fnName, ex.Base, out)
	case *ir.StructLit:
		for _, f := range ex.Fields {
			ctCheckExpr(ms, fnName, f.Val, out)
		}
	case *ir.ArrayLit:
		for _, el := range ex.Elems {
			ctCheckExpr(ms, fnName, el, out)
		}
	case *ir.TupleLit:
		for _, el := range ex.Elems {
			ctCheckExpr(ms, fnName, el, out)
		}
	case *ir.TupleGet:
		ctCheckExpr(ms, fnName, ex.Base, out)
	case *ir.CapAcquire:
	case *ir.CapInvoke:
		ctCheckExpr(ms, fnName, ex.Grant, out)
		for _, a := range ex.Args {
			ctCheckExpr(ms, fnName, a, out)
		}
	case *ir.CapDelegate:
		ctCheckExpr(ms, fnName, ex.Grant, out)
	case *ir.MakeEnum:
		for _, p := range ex.Payload {
			ctCheckExpr(ms, fnName, p, out)
		}
	case *ir.TagOf:
		ctCheckExpr(ms, fnName, ex.Val, out)
	case *ir.MemEq:
		ctCheckExpr(ms, fnName, ex.A, out)
		ctCheckExpr(ms, fnName, ex.B, out)
		ctCheckExpr(ms, fnName, ex.Len, out)
	case *ir.SliceMake:
		ctCheckExpr(ms, fnName, ex.Ptr, out)
		ctCheckExpr(ms, fnName, ex.Len, out)
	case *ir.SlicePtr:
		ctCheckExpr(ms, fnName, ex.Slice, out)
	case *ir.SliceLen:
		ctCheckExpr(ms, fnName, ex.Slice, out)
	case *ir.SimdOp:
		for _, a := range ex.Args {
			ctCheckExpr(ms, fnName, a, out)
		}
	case *ir.MathUnary:
		ctCheckExpr(ms, fnName, ex.Arg, out)
	case *ir.MathBinary:
		ctCheckExpr(ms, fnName, ex.A, out)
		ctCheckExpr(ms, fnName, ex.B, out)
	case *ir.MulHigh:
		ctCheckExpr(ms, fnName, ex.Left, out)
		ctCheckExpr(ms, fnName, ex.Right, out)
	case *ir.Call:
		for _, a := range ex.Args {
			ctCheckExpr(ms, fnName, a, out)
		}
	case *ir.ChanMake:
		ctCheckExpr(ms, fnName, ex.Cap, out)
	case *ir.RecvExpr:
		ctCheckExpr(ms, fnName, ex.Channel, out)
	case *ir.TryExpr:
		ctCheckExpr(ms, fnName, ex.Operand, out)
		if ex.TraceBuf != nil {
			ctCheckExpr(ms, fnName, ex.TraceBuf, out)
		}
	case *ir.ResultMake:
		ctCheckExpr(ms, fnName, ex.Value, out)
	case *ir.ResultTag:
		ctCheckExpr(ms, fnName, ex.Base, out)
	case *ir.ResultPayload:
		ctCheckExpr(ms, fnName, ex.Base, out)
	case *ir.HostGetProp:
		ctCheckExpr(ms, fnName, ex.Obj, out)
	case *ir.HostCallMethod:
		ctCheckExpr(ms, fnName, ex.Obj, out)
		for _, a := range ex.Args {
			ctCheckExpr(ms, fnName, a, out)
		}
	case *ir.HostCallValue:
		ctCheckExpr(ms, fnName, ex.Callee, out)
		for _, a := range ex.Args {
			ctCheckExpr(ms, fnName, a, out)
		}
	case *ir.JSIntrinsic:
		for _, a := range ex.Args {
			ctCheckExpr(ms, fnName, a, out)
		}
	}
}
