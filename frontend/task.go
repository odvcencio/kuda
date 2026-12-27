package frontend

import (
	"math"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

const taskEnvLimit = 65536 - 152

func (c *checker) checkStepKeys(fn *FnDecl, sig *FnSig) {
	for _, attr := range fn.Attrs {
		if attr.Name != "step" {
			continue
		}
		// Named arguments configure the simulation rate and rollback window.
		if len(attr.Args) > 0 && !slices.ContainsFunc(attr.Args, func(a AttrArg) bool { return a.Key == "" }) {
			continue
		}
		if len(attr.Args) != 1 || !attr.Args[0].IsStr || strings.TrimSpace(attr.Args[0].Value) == "" || (sig != nil && sig.stepKey != "") {
			c.errf(attr.Pos, "KD2004", `use @step("load-input")`, "@step requires one non-empty string key")
		} else if sig != nil {
			sig.stepKey = attr.Args[0].Value
		}
	}
}

func (c *checker) checkTasks() {
	for _, ex := range c.cf.File.Externs {
		if hasAttrName(ex.Attrs, "task") {
			c.errf(ex.Pos, "KD8105", "provide a function body", "external function %s cannot be an @task entry", ex.Name)
		}
	}
	classes := make(map[string]bool)
	for _, fn := range c.cf.File.Funcs {
		sig := c.cf.FnSigs[c.fnSigName(fn)]
		c.checkStepKeys(fn, sig)
		if !hasAttrName(fn.Attrs, "task") {
			continue
		}
		if len(fn.TypeParams) != 0 || fn.Receiver != nil || fn.Body == nil || sig == nil || len(sig.Params) != 1 {
			c.errf(fn.Pos, "KD8105", "use a concrete function with one @wire parameter", "invalid @task entry %s", fn.Name)
			continue
		}
		env := sig.Params[0].Type
		sd := c.cf.Structs[env.Name]
		if env.Kind != ir.TypeStruct || sd == nil || sd.Repr != ir.ReprWire {
			c.errf(fn.Pos, "KD8105", "pass one @wire record", "invalid @task environment %s", env)
		} else if sd.Size > taskEnvLimit {
			c.errf(fn.Pos, "KD8106", "reduce the environment to 65,384 bytes", "@task environment needs %d bytes", sd.Size)
		}
		seen := make(map[string]bool)
		c.checkTaskType(fn.Pos, env, seen)
		if sig.Ret.Kind != ir.TypeVoid {
			c.checkTaskType(fn.Pos, sig.Ret, seen)
		}
		for _, u := range sig.Uses {
			if !classes[u.String()] && len(classes) == 64 {
				c.errf(fn.Pos, "KD8108", "use at most 64 distinct capability classes", "KDT1 UsesMask cannot represent %s", u.String())
			}
			classes[u.String()] = true
		}
	}
}

// Walk resolved types so aliases cannot hide borrowed or linear fields.
func (c *checker) checkTaskType(pos ir.Pos, t ir.Type, seen map[string]bool) {
	key := t.String()
	if seen[key] {
		return
	}
	seen[key] = true
	linear := t.IsLinear()
	_, _, ok := ir.TypeSizeAlign(t, c.cf.PtrSize, c.cf.Structs, c.cf.Enums)
	copyable := true
	switch t.Kind {
	case ir.TypePtr, ir.TypeRef, ir.TypeSlice, ir.TypeStr, ir.TypeAny, ir.TypeArena, ir.TypeChan, ir.TypeVoid:
		copyable = false
	case ir.TypeArray, ir.TypeOptional, ir.TypeResult:
		if t.Elem != nil {
			c.checkTaskType(pos, *t.Elem, seen)
			size, _, _ := ir.TypeSizeAlign(*t.Elem, c.cf.PtrSize, c.cf.Structs, c.cf.Enums)
			if t.Kind == ir.TypeArray && uint64(size)*uint64(t.ArrayLen) > math.MaxUint32 {
				ok = false
			}
		}
		if t.ErrType != nil {
			c.checkTaskType(pos, *t.ErrType, seen)
		}
	case ir.TypeStruct:
		for _, d := range c.cf.File.Structs {
			if d.Name == t.Name {
				linear = d.IsLinear
				break
			}
		}
		if s := c.cf.Structs[t.Name]; s != nil {
			copyable = s.Repr == ir.ReprWire
			var total uint64
			for _, f := range s.Fields {
				total += uint64(f.Size)
				c.checkTaskType(pos, f.Type, seen)
			}
			ok = ok && total <= math.MaxUint32
		}
	case ir.TypeEnum:
		for _, d := range c.cf.File.Enums {
			if d.Name == t.Name {
				linear = d.IsLinear
				break
			}
		}
		e := c.cf.Enums[t.Name]
		if e == nil || e.Align == 0 {
			ok = false
			break
		}
		for _, v := range e.Variants {
			for _, p := range v.PayloadTypes {
				c.checkTaskType(pos, p, seen)
			}
			for _, f := range v.PayloadFields {
				c.checkTaskType(pos, f.Type, seen)
			}
		}
	}
	if linear {
		c.errf(pos, "KD8103", "consume the resource to produce a descriptor", "linear value %s cannot cross an @task boundary", t)
	}
	if !copyable {
		c.errf(pos, "KD8102", "use fixed-size @wire data", "cannot serialize %s for @task", t)
	}
	if !ok {
		c.errf(pos, "KD8105", "resolve all field and result layouts", "unresolved @task layout for %s", t)
	}
}

// Keep the ordinary budget proof intact. Timeout is specific to KDT1.
func (c *checker) checkTaskBudget(fn *FnDecl, sig *FnSig) {
	b := &ir.TaskBudget{MaxThreads: 1, TimeoutMillis: 1000}
	sig.taskBudget = b
	ordinary := *fn
	ordinary.Attrs = nil
	for _, a := range fn.Attrs {
		if a.Name != "budget" {
			continue
		}
		args := a.Args
		a.Args = nil
		for _, arg := range args {
			val, ok := c.parseBudgetValue(arg.Value)
			timeout := arg.Key == "timeout" || arg.Key == "timeout_ms"
			if timeout {
				if ns, ty, valid := ir.ParseUnitLiteral(arg.Value); valid && ty.Kind == ir.TypeDuration && ns > 0 && ns%1_000_000 == 0 {
					val, ok = uint64(ns/1_000_000), true
				}
			}
			if !ok || arg.IsStr || arg.Op != "=" || ((timeout || arg.Key == "threads" || arg.Key == "steps") && val == 0) {
				c.errf(arg.Pos, "KD8107", "use finite limits with positive threads and timeout", "invalid task budget %s = %s", arg.Key, arg.Value)
			}
			if timeout {
				b.TimeoutMillis = val
				continue
			}
			a.Args = append(a.Args, arg)
		}
		if len(a.Args) > 0 || len(args) == 0 {
			ordinary.Attrs = append(ordinary.Attrs, a)
		}
	}
	c.checkFnBudget(&ordinary, sig)
	if fb := c.cf.Budgets[fn.Name]; fb != nil {
		if fb.HasThreads {
			b.MaxThreads = fb.MaxThreads
		}
		b.ArenaBytes = fb.ArenaBytes
		b.DiskWriteBytes = fb.DiskWrite
		b.StackBytes = fb.StackBytes
		b.AllocBytes = fb.AllocBytes
		b.MaxSteps = fb.MaxSteps
	}
}
