// Package netplay provides deterministic @step rollback netcode validation,
// zero-allocation flat-slab rollback rings, bit-packed wire packets, and the
// minimal 7-verb Plan 9 /net/rtc WebRTC DataChannel capability boundary.
//
// Pure rollback algorithms perform zero I/O and zero memfs calls (KD7003).
package netplay

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// StepAudit summarizes static deterministic-rollback invariant checks for an @step function.
type StepAudit struct {
	FuncName       string   `json:"func_name"`
	Valid          bool     `json:"valid"`
	Hz             int      `json:"hz"`
	RollbackFrames int      `json:"rollback_frames"`
	UsesEmpty      bool     `json:"uses_empty"`
	FlatState      bool     `json:"flat_state"`
	NoPanic        bool     `json:"no_panic"`
	Violations     []string `json:"violations,omitempty"`
}

// ValidateStepFunc checks all four hard deterministic-rollback invariants on fnName:
//  1. Empty `Uses` (no /clock, /rand, /fs, /net, /unsafe ambient desync).
//  2. Flat relocatable state structs (zero pointers/refs/slices/strings/fids/chans/arenas).
//  3. Zero-alloc / @no_panic body (no Fail, assert, or extern calls).
//  4. Valid hz (1..1000) and rollback window (1..256).
func ValidateStepFunc(mod *ir.Module, fnName string) (*StepAudit, error) {
	if mod == nil {
		return nil, fmt.Errorf("netplay: nil ir.Module")
	}
	fn := mod.FuncByName(fnName)
	if fn == nil {
		return nil, fmt.Errorf("netplay: function %q not found", fnName)
	}

	audit := &StepAudit{
		FuncName:       fn.Name,
		Hz:             60,
		RollbackFrames: 8,
		UsesEmpty:      len(fn.Uses) == 0,
		FlatState:      true,
		NoPanic:        true,
	}

	// Parse optional @step(hz=N, rollback=K) attribute.
	for _, attr := range fn.Attrs {
		t := strings.TrimSpace(attr)
		if !strings.HasPrefix(t, "@step") && !strings.HasPrefix(t, "step") {
			continue
		}
		if lp := strings.IndexByte(t, '('); lp >= 0 {
			if rp := strings.LastIndexByte(t, ')'); rp > lp {
				hz, rb := parseStepArgs(t[lp+1 : rp])
				if hz != 0 {
					audit.Hz = hz
				}
				if rb != 0 {
					audit.RollbackFrames = rb
				}
			}
		}
	}

	if audit.Hz < 1 || audit.Hz > 1000 {
		audit.Violations = append(audit.Violations, fmt.Sprintf("@step hz=%d out of range [1, 1000]", audit.Hz))
	}
	if audit.RollbackFrames < 1 || audit.RollbackFrames > 256 {
		audit.Violations = append(audit.Violations, fmt.Sprintf("@step rollback=%d out of range [1, 256]", audit.RollbackFrames))
	}

	// 1. Ambient determinism: empty Uses.
	if !audit.UsesEmpty {
		audit.Violations = append(audit.Violations, fmt.Sprintf("@step function %q must have empty uses (found %d capability rows)", fn.Name, len(fn.Uses)))
	}

	// 2. Flat relocatable state structs (safe for single-memcpy rollback).
	visited := make(map[string]bool)
	for _, p := range fn.Params {
		if reason := checkFlatType(mod, p.Type, visited); reason != "" {
			audit.FlatState = false
			audit.Violations = append(audit.Violations, fmt.Sprintf("param %q is not flat relocatable state: %s", p.Name, reason))
		}
	}

	// 3. Zero-alloc / no-panic body check.
	if reason := scanStepBodyNoPanic(mod, fn.Body); reason != "" {
		audit.NoPanic = false
		audit.Violations = append(audit.Violations, fmt.Sprintf("body violates @no_panic/zero-alloc invariant: %s", reason))
	}

	audit.Valid = len(audit.Violations) == 0
	return audit, nil
}

func parseStepArgs(inner string) (hz, rollback int) {
	parts := strings.Split(inner, ",")
	for idx, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if k, v, ok := strings.Cut(p, "="); ok {
			k = strings.TrimSpace(k)
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				continue
			}
			switch k {
			case "hz":
				hz = n
			case "rollback":
				rollback = n
			}
			continue
		}
		if n, err := strconv.Atoi(p); err == nil {
			if idx == 0 {
				hz = n
			} else if idx == 1 {
				rollback = n
			}
		}
	}
	return hz, rollback
}

func checkFlatType(mod *ir.Module, t ir.Type, visited map[string]bool) string {
	switch t.Kind {
	case ir.TypePtr, ir.TypeRef, ir.TypeSlice, ir.TypeStr, ir.TypeFid, ir.TypeChan, ir.TypeArena, ir.TypeAny:
		return fmt.Sprintf("contains non-relocatable %s", t)
	case ir.TypeArray:
		if t.Elem != nil {
			return checkFlatType(mod, *t.Elem, visited)
		}
		return ""
	case ir.TypeStruct:
		if visited[t.Name] {
			return ""
		}
		visited[t.Name] = true
		sd := mod.StructByName(t.Name)
		if sd == nil {
			return ""
		}
		for _, fl := range sd.Fields {
			if reason := checkFlatType(mod, fl.Type, visited); reason != "" {
				return fmt.Sprintf("field %s.%s %s", sd.Name, fl.Name, reason)
			}
		}
		return ""
	case ir.TypeEnum:
		ed := mod.EnumByName(t.Name)
		if ed == nil || !ed.HasPayload {
			return ""
		}
		for _, v := range ed.Variants {
			for _, pt := range v.PayloadTypes {
				if reason := checkFlatType(mod, pt, visited); reason != "" {
					return fmt.Sprintf("enum %s.%s %s", ed.Name, v.Name, reason)
				}
			}
			for _, pf := range v.PayloadFields {
				if reason := checkFlatType(mod, pf.Type, visited); reason != "" {
					return fmt.Sprintf("enum %s.%s.%s %s", ed.Name, v.Name, pf.Name, reason)
				}
			}
		}
		return ""
	default:
		return ""
	}
}

func scanStepBodyNoPanic(mod *ir.Module, stmts []ir.Stmt) string {
	var reason string
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)

	walkE = func(e ir.Expr) {
		if e == nil || reason != "" {
			return
		}
		switch x := e.(type) {
		case *ir.Unary:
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
		case *ir.Call:
			if x.FuncName == "assert" || x.FuncName == "panic" || strings.Contains(x.FuncName, "alloc") {
				reason = fmt.Sprintf("forbidden call %q", x.FuncName)
				return
			}
			if x.IsExtern || mod.ExternByName(x.FuncName) != nil {
				reason = fmt.Sprintf("extern call %q", x.FuncName)
				return
			}
			if callee := mod.FuncByName(x.FuncName); callee != nil && !callee.IsPure() {
				reason = fmt.Sprintf("impure callee %q", x.FuncName)
				return
			}
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.TryExpr:
			walkE(x.Operand)
		case *ir.SimdOp:
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.MathUnary:
			walkE(x.Arg)
		case *ir.MathBinary:
			walkE(x.A)
			walkE(x.B)
		}
	}

	walkS = func(ss []ir.Stmt) {
		for _, s := range ss {
			if reason != "" {
				return
			}
			switch x := s.(type) {
			case *ir.Fail:
				reason = "contains fail statement"
				return
			case *ir.LocalSet:
				walkE(x.Val)
			case *ir.GlobalSet:
				walkE(x.Val)
			case *ir.FieldSet:
				walkE(x.Base)
				walkE(x.Val)
			case *ir.IndexSet:
				walkE(x.Base)
				walkE(x.Index)
				walkE(x.Val)
			case *ir.MemStore:
				walkE(x.Addr)
				walkE(x.Val)
			case *ir.If:
				walkE(x.Cond)
				walkS(x.Then)
				walkS(x.Else)
			case *ir.While:
				walkE(x.Cond)
				walkS(x.Body)
			case *ir.ForRange:
				walkE(x.Start)
				walkE(x.End)
				walkS(x.Body)
			case *ir.Switch:
				walkE(x.Scrutinee)
				for _, cs := range x.Cases {
					walkS(cs.Body)
				}
				walkS(x.Default)
			case *ir.Return:
				walkE(x.Val)
			case *ir.Defer:
				walkS(x.Body)
			case *ir.ArenaBlock:
				walkS(x.Body)
			case *ir.Eval:
				walkE(x.Expr)
			}
		}
	}
	walkS(stmts)
	return reason
}
