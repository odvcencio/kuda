package verify

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

const (
	// DiagNoPanicViolated flags `@no_panic` (or freestanding) functions that can reach an unchecked panic/bounds/div0 op.
	DiagNoPanicViolated = "KD3204"
	// DiagStackBudget flags `@budget(stack = ...)` violations or unbounded recursion without `@stack_bound`.
	DiagStackBudget = "KD8003"
	// DiagStepBudget flags `@budget(steps = ...)` static WCET violations or unproven loops/recursion.
	DiagStepBudget = "KD8005"
	// DiagStepFuelExhaust flags dynamic fuel exhaustion when executing a metered `@budget(steps = ...)` body.
	DiagStepFuelExhaust = "KD8006"
)

// FreestandingViolation describes one static freestanding, `@no_panic`, stack, or WCET failure.
type FreestandingViolation struct {
	Code    string `json:"code"`
	Func    string `json:"func"`
	Callee  string `json:"callee,omitempty"`
	Message string `json:"message"`
	Limit   int64  `json:"limit,omitempty"`
	Actual  int64  `json:"actual,omitempty"`
	Pos     ir.Pos `json:"pos,omitempty"`
}

// FuncFreestandingInfo summarizes static stack, allocation, panic-freedom, and loop-fuel WCET for one function.
type FuncFreestandingInfo struct {
	Name             string   `json:"name"`
	LocalFrameBytes  int64    `json:"local_frame_bytes"`
	StackPeakBytes   int64    `json:"stack_peak_bytes"`
	HasStackBudget   bool     `json:"has_stack_budget,omitempty"`
	StackBudgetBytes int64    `json:"stack_budget_bytes,omitempty"`
	HasStackBound    bool     `json:"has_stack_bound,omitempty"`
	StackBoundBytes  int64    `json:"stack_bound_bytes,omitempty"`
	HasAllocBudget   bool     `json:"has_alloc_budget,omitempty"`
	AllocBudgetBytes int64    `json:"alloc_budget_bytes,omitempty"`
	AllocBytes       int64    `json:"alloc_bytes,omitempty"`
	NoPanicRequired  bool     `json:"no_panic_required,omitempty"`
	NoPanicProven    bool     `json:"no_panic_proven"`
	PanicSites       []string `json:"panic_sites,omitempty"`
	HasStepBudget    bool     `json:"has_step_budget,omitempty"`
	StepBudget       int64    `json:"step_budget,omitempty"`
	EstimatedSteps   int64    `json:"estimated_steps"`
	StepsProven      bool     `json:"steps_proven"`
	Recursive        bool     `json:"recursive,omitempty"`
	Callees          []string `json:"callees,omitempty"`
}

// FreestandingReport aggregates whole-module freestanding proof results.
type FreestandingReport struct {
	Passed         bool                    `json:"passed"`
	StackPeakBytes int64                   `json:"stack_peak_bytes"`
	AllocBytes     int64                   `json:"alloc_bytes"`
	NoPanicProven  bool                    `json:"no_panic_proven"`
	MaxSteps       int64                   `json:"max_steps"`
	Functions      []*FuncFreestandingInfo `json:"functions,omitempty"`
	Violations     []FreestandingViolation `json:"violations,omitempty"`
}

// Format returns a compact summary of the freestanding proof report.
func (r *FreestandingReport) Format() string {
	if r == nil {
		return "freestanding: <nil>"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "freestanding: passed=%v stack_peak=%dB alloc=%dB no_panic=%v max_steps=%d violations=%d\n",
		r.Passed, r.StackPeakBytes, r.AllocBytes, r.NoPanicProven, r.MaxSteps, len(r.Violations))
	for _, v := range r.Violations {
		fmt.Fprintf(&sb, "  %s %s: %s\n", v.Code, v.Func, v.Message)
	}
	return sb.String()
}

// CheckStepFuel enforces dynamic fuel metering for `@budget(steps = N)` execution paths.
func CheckStepFuel(used, limit int64) *FreestandingViolation {
	if limit > 0 && used > limit {
		return &FreestandingViolation{
			Code:    DiagStepFuelExhaust,
			Message: fmt.Sprintf("step fuel exhausted: used %d steps, limit %d", used, limit),
			Limit:   limit,
			Actual:  used,
		}
	}
	return nil
}

type fsBudgetAttrs struct {
	hasStack   bool
	stackBytes int64
	hasAlloc   bool
	allocBytes int64
	hasSteps   bool
	steps      int64
	hasBound   bool
	boundBytes int64
	loopBound  int64
	noPanic    bool
}

func parseFreestandingAttrs(attrs []string) fsBudgetAttrs {
	var out fsBudgetAttrs
	for _, raw := range attrs {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		switch {
		case s == "no_panic" || s == "no_panic()":
			out.noPanic = true
		case strings.HasPrefix(s, "stack_bound(") && strings.HasSuffix(s, ")"):
			inner := strings.TrimSpace(s[len("stack_bound(") : len(s)-1])
			if kv := strings.SplitN(inner, "=", 2); len(kv) == 2 {
				inner = strings.TrimSpace(kv[1])
			}
			if n, ok := parseByteUnit(inner); ok {
				out.hasBound = true
				out.boundBytes = n
			}
		case strings.HasPrefix(s, "stack_bound="):
			if n, ok := parseByteUnit(strings.TrimPrefix(s, "stack_bound=")); ok {
				out.hasBound = true
				out.boundBytes = n
			}
		case strings.HasPrefix(s, "loop_bound(") && strings.HasSuffix(s, ")"):
			inner := strings.TrimSpace(s[len("loop_bound(") : len(s)-1])
			if n, err := strconv.ParseInt(strings.ReplaceAll(inner, "_", ""), 10, 64); err == nil && n >= 0 {
				out.loopBound = n
			}
		case strings.HasPrefix(s, "step_bound(") && strings.HasSuffix(s, ")"):
			inner := strings.TrimSpace(s[len("step_bound(") : len(s)-1])
			if n, err := strconv.ParseInt(strings.ReplaceAll(inner, "_", ""), 10, 64); err == nil && n >= 0 {
				out.loopBound = n
			}
		case strings.HasPrefix(s, "budget(") && strings.HasSuffix(s, ")"):
			inner := s[len("budget(") : len(s)-1]
			for _, part := range strings.Split(inner, ",") {
				kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
				if len(kv) != 2 {
					continue
				}
				k := strings.ToLower(strings.TrimSpace(kv[0]))
				v := strings.TrimSpace(kv[1])
				switch k {
				case "stack", "stack_bytes":
					if n, ok := parseByteUnit(v); ok {
						out.hasStack = true
						out.stackBytes = n
					}
				case "alloc", "alloc_bytes":
					if n, ok := parseByteUnit(v); ok {
						out.hasAlloc = true
						out.allocBytes = n
					}
				case "steps", "max_steps", "fuel":
					if n, err := strconv.ParseInt(strings.ReplaceAll(v, "_", ""), 10, 64); err == nil && n >= 0 {
						out.hasSteps = true
						out.steps = n
					}
				}
			}
		}
	}
	return out
}

// AnalyzeFreestanding computes transitive call-graph worst-case stack bytes,
// dynamic allocation usage, `@no_panic` safety, and `@budget(steps = N)` loop-fuel
// WCET bounds for every function in mod. Pure in-memory; zero memfs or OS I/O.
func AnalyzeFreestanding(mod *ir.Module) (*FreestandingReport, error) {
	if mod == nil {
		return nil, fmt.Errorf("verify: nil module passed to AnalyzeFreestanding")
	}

	structs := make(map[string]*ir.StructDef, len(mod.Structs))
	for _, s := range mod.Structs {
		if s != nil {
			structs[s.Name] = s
		}
	}
	enums := make(map[string]*ir.EnumDef, len(mod.Enums))
	for _, e := range mod.Enums {
		if e != nil {
			enums[e.Name] = e
		}
	}
	funcsByName := make(map[string]*ir.Func, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		if fn != nil {
			funcsByName[fn.Name] = fn
		}
	}

	type rawFunc struct {
		fn              *ir.Func
		attrs           fsBudgetAttrs
		localFrameBytes int64
		callees         []string
		calleeSet       map[string]bool
		directPanic     []string
		directAlloc     int64
		directSteps     int64
		stepsUnproven   bool
	}

	raw := make(map[string]*rawFunc, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		attrs := parseFreestandingAttrs(fn.Attrs)
		frame := computeFuncFrameBytes(fn, structs, enums)
		rf := &rawFunc{
			fn:              fn,
			attrs:           attrs,
			localFrameBytes: frame,
			calleeSet:       make(map[string]bool),
		}
		sc := &fsScanner{
			structs:     structs,
			enums:       enums,
			funcsByName: funcsByName,
			loopBound:   attrs.loopBound,
			constInts:   make(map[int]int64),
			addCallee: func(name string) {
				if !rf.calleeSet[name] {
					rf.calleeSet[name] = true
					rf.callees = append(rf.callees, name)
				}
			},
			addPanic: func(site string) {
				rf.directPanic = append(rf.directPanic, site)
			},
			addAlloc: func(bytes int64) {
				rf.directAlloc = satAdd64(rf.directAlloc, bytes)
			},
			addFrame: func(bytes int64) {
				rf.localFrameBytes = satAdd64(rf.localFrameBytes, alignUp64(bytes, 16))
			},
		}
		st := sc.scanBlock(fn.Body)
		rf.directSteps = st.steps
		rf.stepsUnproven = st.unproven
		rf.localFrameBytes = alignUp64(rf.localFrameBytes, 16)
		raw[fn.Name] = rf
	}

	rep := &FreestandingReport{
		Passed:        true,
		NoPanicProven: true,
	}
	addViolation := func(v FreestandingViolation) {
		rep.Passed = false
		rep.Violations = append(rep.Violations, v)
	}

	// Memoized transitive analyses.
	infoByName := make(map[string]*FuncFreestandingInfo, len(raw))
	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		rf := raw[fn.Name]
		info := &FuncFreestandingInfo{
			Name:             fn.Name,
			LocalFrameBytes:  rf.localFrameBytes,
			HasStackBudget:   rf.attrs.hasStack,
			StackBudgetBytes: rf.attrs.stackBytes,
			HasStackBound:    rf.attrs.hasBound,
			StackBoundBytes:  rf.attrs.boundBytes,
			HasAllocBudget:   rf.attrs.hasAlloc,
			AllocBudgetBytes: rf.attrs.allocBytes,
			NoPanicRequired:  rf.attrs.noPanic,
			NoPanicProven:    len(rf.directPanic) == 0,
			HasStepBudget:    rf.attrs.hasSteps,
			StepBudget:       rf.attrs.steps,
			Callees:          append([]string(nil), rf.callees...),
		}
		infoByName[fn.Name] = info
	}

	// Transitive stack peak + cycle detection.
	stackDone := make(map[string]int64, len(raw))
	stackActive := make(map[string]bool, len(raw))
	var calcStack func(name string) (int64, bool, bool) // peak, recursive, boundedCycle
	calcStack = func(name string) (int64, bool, bool) {
		if v, ok := stackDone[name]; ok {
			return v, infoByName[name].Recursive, infoByName[name].HasStackBound
		}
		rf := raw[name]
		info := infoByName[name]
		if rf == nil {
			return 0, false, false
		}
		if stackActive[name] {
			info.Recursive = true
			if rf.attrs.hasBound {
				return rf.attrs.boundBytes, true, true
			}
			return rf.localFrameBytes, true, false
		}
		stackActive[name] = true
		defer delete(stackActive, name)

		maxCallee := int64(0)
		sawRec := false
		allRecBounded := true
		for _, callee := range rf.callees {
			cPeak, cRec, cBounded := calcStack(callee)
			if cRec {
				sawRec = true
				if !cBounded {
					allRecBounded = false
				}
			}
			if cPeak > maxCallee {
				maxCallee = cPeak
			}
		}
		peak := satAdd64(rf.localFrameBytes, maxCallee)
		if rf.attrs.hasBound && sawRec && peak < rf.attrs.boundBytes {
			peak = rf.attrs.boundBytes
		}
		if sawRec {
			info.Recursive = true
			if !rf.attrs.hasBound && !allRecBounded {
				// Leave unbounded recursion flagged via violation below.
				stackDone[name] = peak
				return peak, true, false
			}
		}
		stackDone[name] = peak
		return peak, sawRec, rf.attrs.hasBound || allRecBounded
	}

	// Transitive panic sites.
	panicDone := make(map[string][]string, len(raw))
	panicActive := make(map[string]bool, len(raw))
	var calcPanic func(name string) []string
	calcPanic = func(name string) []string {
		if sites, ok := panicDone[name]; ok {
			return sites
		}
		if panicActive[name] {
			return nil
		}
		panicActive[name] = true
		defer delete(panicActive, name)
		rf := raw[name]
		if rf == nil {
			return nil
		}
		seen := make(map[string]bool)
		var out []string
		for _, s := range rf.directPanic {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		for _, callee := range rf.callees {
			for _, cs := range calcPanic(callee) {
				entry := callee + " -> " + cs
				if !seen[entry] {
					seen[entry] = true
					out = append(out, entry)
				}
			}
		}
		panicDone[name] = out
		return out
	}

	// Transitive step WCET.
	type stepRes struct {
		steps    int64
		unproven bool
	}
	stepDone := make(map[string]stepRes, len(raw))
	stepActive := make(map[string]bool, len(raw))
	var calcSteps func(name string) stepRes
	calcSteps = func(name string) stepRes {
		if r, ok := stepDone[name]; ok {
			return r
		}
		if stepActive[name] {
			return stepRes{steps: 0, unproven: true}
		}
		rf := raw[name]
		if rf == nil {
			return stepRes{}
		}
		stepActive[name] = true
		defer delete(stepActive, name)

		st := rf.directSteps
		unproven := rf.stepsUnproven
		for _, callee := range rf.callees {
			cr := calcSteps(callee)
			if cr.unproven {
				unproven = true
			}
			st = satAdd64(st, cr.steps)
		}
		res := stepRes{steps: st, unproven: unproven}
		stepDone[name] = res
		return res
	}

	// Transitive heap/dynamic alloc bytes.
	allocDone := make(map[string]int64, len(raw))
	allocActive := make(map[string]bool, len(raw))
	var calcAlloc func(name string) int64
	calcAlloc = func(name string) int64 {
		if a, ok := allocDone[name]; ok {
			return a
		}
		if allocActive[name] {
			return 0
		}
		rf := raw[name]
		if rf == nil {
			return 0
		}
		allocActive[name] = true
		defer delete(allocActive, name)
		total := rf.directAlloc
		for _, callee := range rf.callees {
			total = satAdd64(total, calcAlloc(callee))
		}
		allocDone[name] = total
		return total
	}

	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		rf := raw[fn.Name]
		info := infoByName[fn.Name]

		peak, rec, bounded := calcStack(fn.Name)
		info.StackPeakBytes = peak
		if peak > rep.StackPeakBytes {
			rep.StackPeakBytes = peak
		}
		if rec && !bounded {
			if info.HasStackBudget || info.NoPanicRequired || info.HasAllocBudget {
				addViolation(FreestandingViolation{
					Code:    DiagStackBudget,
					Func:    fn.Name,
					Actual:  peak,
					Limit:   info.StackBudgetBytes,
					Pos:     fn.Pos,
					Message: fmt.Sprintf("unbounded recursion in %s without @stack_bound", fn.Name),
				})
			}
		}
		if info.HasStackBudget && peak > info.StackBudgetBytes {
			addViolation(FreestandingViolation{
				Code:    DiagStackBudget,
				Func:    fn.Name,
				Limit:   info.StackBudgetBytes,
				Actual:  peak,
				Pos:     fn.Pos,
				Message: fmt.Sprintf("call-graph peak stack %d B exceeds @budget(stack=%d B)", peak, info.StackBudgetBytes),
			})
		}

		alloc := calcAlloc(fn.Name)
		info.AllocBytes = alloc
		if alloc > rep.AllocBytes {
			rep.AllocBytes = alloc
		}
		if info.HasAllocBudget && alloc > info.AllocBudgetBytes {
			addViolation(FreestandingViolation{
				Code:    DiagStackBudget,
				Func:    fn.Name,
				Limit:   info.AllocBudgetBytes,
				Actual:  alloc,
				Pos:     fn.Pos,
				Message: fmt.Sprintf("dynamic allocation %d B exceeds @budget(alloc=%d B)", alloc, info.AllocBudgetBytes),
			})
		}

		panicSites := calcPanic(fn.Name)
		info.PanicSites = panicSites
		info.NoPanicProven = len(panicSites) == 0
		if !info.NoPanicProven {
			rep.NoPanicProven = false
			if info.NoPanicRequired {
				addViolation(FreestandingViolation{
					Code:    DiagNoPanicViolated,
					Func:    fn.Name,
					Pos:     fn.Pos,
					Message: fmt.Sprintf("@no_panic violated by: %s", strings.Join(panicSites, "; ")),
				})
			}
		}

		sr := calcSteps(fn.Name)
		info.EstimatedSteps = sr.steps
		info.StepsProven = !sr.unproven
		if sr.steps > rep.MaxSteps {
			rep.MaxSteps = sr.steps
		}
		if info.HasStepBudget {
			if sr.unproven {
				addViolation(FreestandingViolation{
					Code:    DiagStepBudget,
					Func:    fn.Name,
					Limit:   info.StepBudget,
					Actual:  sr.steps,
					Pos:     fn.Pos,
					Message: fmt.Sprintf("unproven loop or recursion step bound under @budget(steps=%d)", info.StepBudget),
				})
			} else if sr.steps > info.StepBudget {
				addViolation(FreestandingViolation{
					Code:    DiagStepBudget,
					Func:    fn.Name,
					Limit:   info.StepBudget,
					Actual:  sr.steps,
					Pos:     fn.Pos,
					Message: fmt.Sprintf("worst-case steps %d exceeds @budget(steps=%d)", sr.steps, info.StepBudget),
				})
			}
		}
		_ = rf
		rep.Functions = append(rep.Functions, info)
	}

	return rep, nil
}

func computeFuncFrameBytes(fn *ir.Func, structs map[string]*ir.StructDef, enums map[string]*ir.EnumDef) int64 {
	var off int64 = 16 // saved return address + frame pointer ABI overhead
	addSlot := func(t ir.Type) {
		sz, al, ok := ir.TypeSizeAlign(t, 8, structs, enums)
		if !ok || sz == 0 {
			if t.Kind == ir.TypeVoid {
				return
			}
			sz, al = 8, 8
		}
		if al == 0 {
			al = 8
		}
		off = alignUp64(off, int64(al)) + int64(sz)
	}
	for _, p := range fn.Params {
		addSlot(p.Type)
	}
	for _, l := range fn.Locals {
		addSlot(l.Type)
	}
	return alignUp64(off, 16)
}

func alignUp64(n, align int64) int64 {
	if align <= 1 {
		return n
	}
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

func satAdd64(a, b int64) int64 {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func satMul64(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > math.MaxInt64/b {
		return math.MaxInt64
	}
	return a * b
}

type fsScanState struct {
	steps    int64
	unproven bool
}

type fsScanner struct {
	structs     map[string]*ir.StructDef
	enums       map[string]*ir.EnumDef
	funcsByName map[string]*ir.Func
	loopBound   int64
	constInts   map[int]int64
	addCallee   func(string)
	addPanic    func(string)
	addAlloc    func(int64)
	addFrame    func(int64)
}

func (sc *fsScanner) scanBlock(stmts []ir.Stmt) fsScanState {
	var res fsScanState
	for _, st := range stmts {
		sr := sc.scanStmt(st)
		res.steps = satAdd64(res.steps, sr.steps)
		if sr.unproven {
			res.unproven = true
		}
	}
	return res
}

func (sc *fsScanner) scanStmt(st ir.Stmt) fsScanState {
	if st == nil {
		return fsScanState{}
	}
	res := fsScanState{steps: 1}
	merge := func(other fsScanState) {
		res.steps = satAdd64(res.steps, other.steps)
		if other.unproven {
			res.unproven = true
		}
	}
	switch s := st.(type) {
	case *ir.LocalSet:
		sc.scanExpr(s.Val, s.Pos)
		if ci, ok := s.Val.(*ir.ConstInt); ok && ci.Val <= math.MaxInt64 {
			sc.constInts[s.LocalID] = int64(ci.Val)
		} else {
			delete(sc.constInts, s.LocalID)
		}
	case *ir.GlobalSet:
		sc.scanExpr(s.Val, s.Pos)
	case *ir.FieldSet:
		sc.scanExpr(s.Base, s.Pos)
		sc.scanExpr(s.Val, s.Pos)
	case *ir.IndexSet:
		sc.scanExpr(s.Base, s.Pos)
		sc.scanExpr(s.Index, s.Pos)
		sc.scanExpr(s.Val, s.Pos)
		if !s.CheckElided && !isStaticArrayInBounds(s.Base, s.Index) {
			sc.addPanic(fmt.Sprintf("unchecked index store at line %d", s.Pos.Line))
		}
	case *ir.MemStore:
		sc.scanExpr(s.Addr, s.Pos)
		sc.scanExpr(s.Val, s.Pos)
	case *ir.MemCopy:
		sc.scanExpr(s.Dst, s.Pos)
		sc.scanExpr(s.Src, s.Pos)
		sc.scanExpr(s.Len, s.Pos)
	case *ir.MemZero:
		sc.scanExpr(s.Dst, s.Pos)
		sc.scanExpr(s.Len, s.Pos)
	case *ir.If:
		sc.scanExpr(s.Cond, s.Pos)
		t := sc.scanBlock(s.Then)
		e := sc.scanBlock(s.Else)
		if t.unproven || e.unproven {
			res.unproven = true
		}
		if t.steps >= e.steps {
			res.steps = satAdd64(res.steps, t.steps)
		} else {
			res.steps = satAdd64(res.steps, e.steps)
		}
	case *ir.Switch:
		sc.scanExpr(s.Scrutinee, s.Pos)
		var maxArm int64
		for _, c := range s.Cases {
			cr := sc.scanBlock(c.Body)
			if cr.unproven {
				res.unproven = true
			}
			if cr.steps > maxArm {
				maxArm = cr.steps
			}
		}
		dr := sc.scanBlock(s.Default)
		if dr.unproven {
			res.unproven = true
		}
		if dr.steps > maxArm {
			maxArm = dr.steps
		}
		res.steps = satAdd64(res.steps, maxArm)
	case *ir.ForRange:
		sc.scanExpr(s.Start, s.Pos)
		sc.scanExpr(s.End, s.Pos)
		body := sc.scanBlock(s.Body)
		if trips, ok := sc.constRangeTrips(s); ok {
			iterCost := satAdd64(1, body.steps)
			res.steps = satAdd64(res.steps, satMul64(trips, iterCost))
			if body.unproven {
				res.unproven = true
			}
		} else if sc.loopBound > 0 {
			iterCost := satAdd64(1, body.steps)
			res.steps = satAdd64(res.steps, satMul64(sc.loopBound, iterCost))
			if body.unproven {
				res.unproven = true
			}
		} else {
			res.unproven = true
		}
	case *ir.While:
		sc.scanExpr(s.Cond, s.Pos)
		body := sc.scanBlock(s.Body)
		if trips, ok := sc.proveSimpleWhileTrips(s); ok {
			iterCost := satAdd64(1, body.steps)
			res.steps = satAdd64(res.steps, satMul64(trips, iterCost))
			if body.unproven {
				res.unproven = true
			}
		} else if sc.loopBound > 0 {
			iterCost := satAdd64(1, body.steps)
			res.steps = satAdd64(res.steps, satMul64(sc.loopBound, iterCost))
			if body.unproven {
				res.unproven = true
			}
		} else {
			res.unproven = true
		}
	case *ir.Return:
		sc.scanExpr(s.Val, s.Pos)
	case *ir.Fail:
		sc.scanExpr(s.Val, s.Pos)
		if !ir.IsTypedErrorResult(s.Val.Type()) {
			sc.addPanic(fmt.Sprintf("fail at line %d", s.Pos.Line))
		}
	case *ir.TraceAppend:
		sc.scanExpr(s.Buffer, s.Pos)
	case *ir.Defer:
		merge(sc.scanBlock(s.Body))
	case *ir.ArenaBlock:
		sc.scanExpr(s.Capacity, s.Pos)
		if ci, ok := s.Capacity.(*ir.ConstInt); ok && ci.Val <= math.MaxInt64 {
			sc.addFrame(int64(ci.Val))
		}
		merge(sc.scanBlock(s.Body))
	case *ir.RforkBlock:
		sc.scanExpr(s.Flags, s.Pos)
		merge(sc.scanBlock(s.Body))
	case *ir.MountStmt:
		sc.scanExpr(s.Source, s.Pos)
		sc.scanExpr(s.Target, s.Pos)
		sc.scanExpr(s.Flags, s.Pos)
	case *ir.BindStmt:
		sc.scanExpr(s.Source, s.Pos)
		sc.scanExpr(s.Target, s.Pos)
		sc.scanExpr(s.Flags, s.Pos)
	case *ir.ParBlock:
		for _, br := range s.Branches {
			merge(sc.scanBlock(br))
		}
	case *ir.AltBlock:
		var maxArm int64
		for _, arm := range s.Arms {
			sc.scanExpr(arm.Channel, arm.Pos)
			sc.scanExpr(arm.SendVal, arm.Pos)
			ar := sc.scanBlock(arm.Body)
			if ar.unproven {
				res.unproven = true
			}
			if ar.steps > maxArm {
				maxArm = ar.steps
			}
		}
		res.steps = satAdd64(res.steps, maxArm)
	case *ir.SendStmt:
		sc.scanExpr(s.Channel, s.Pos)
		sc.scanExpr(s.Val, s.Pos)
	case *ir.CapRevoke:
		sc.scanExpr(s.Grant, s.Pos)
	case *ir.CapClunk:
		sc.scanExpr(s.Grant, s.Pos)
	case *ir.Eval:
		sc.scanExpr(s.Expr, s.Pos)
	case *ir.HostSetProp:
		sc.scanExpr(s.Val, s.Pos)
	case *ir.HostSetIndex:
		sc.scanExpr(s.Index, s.Pos)
		sc.scanExpr(s.Val, s.Pos)
	}
	return res
}

func (sc *fsScanner) scanExpr(ex ir.Expr, pos ir.Pos) {
	if ex == nil {
		return
	}
	switch x := ex.(type) {
	case *ir.Unary:
		sc.scanExpr(x.Operand, pos)
	case *ir.Binary:
		sc.scanExpr(x.Left, pos)
		sc.scanExpr(x.Right, pos)
		if (x.Op == "/" || x.Op == "%") && !x.CheckElided && !isNonZeroConst(x.Right) {
			sc.addPanic(fmt.Sprintf("unchecked %s at line %d", x.Op, pos.Line))
		}
	case *ir.Cast:
		sc.scanExpr(x.Src, pos)
	case *ir.FieldGet:
		sc.scanExpr(x.Base, pos)
	case *ir.IndexGet:
		sc.scanExpr(x.Base, pos)
		sc.scanExpr(x.Index, pos)
		if !x.CheckElided && !isStaticArrayInBounds(x.Base, x.Index) {
			sc.addPanic(fmt.Sprintf("unchecked index load at line %d", pos.Line))
		}
	case *ir.StructLit:
		for _, f := range x.Fields {
			sc.scanExpr(f.Val, pos)
		}
	case *ir.ArrayLit:
		for _, el := range x.Elems {
			sc.scanExpr(el, pos)
		}
	case *ir.TupleLit:
		for _, el := range x.Elems {
			sc.scanExpr(el, pos)
		}
	case *ir.TupleGet:
		sc.scanExpr(x.Base, pos)
	case *ir.CapAcquire:
	case *ir.CapInvoke:
		sc.scanExpr(x.Grant, pos)
		for _, a := range x.Args {
			sc.scanExpr(a, pos)
		}
	case *ir.CapDelegate:
		sc.scanExpr(x.Grant, pos)
	case *ir.MakeEnum:
		for _, p := range x.Payload {
			sc.scanExpr(p, pos)
		}
	case *ir.TagOf:
		sc.scanExpr(x.Val, pos)
	case *ir.MemLoad:
		sc.scanExpr(x.Addr, pos)
	case *ir.MemEq:
		sc.scanExpr(x.A, pos)
		sc.scanExpr(x.B, pos)
		sc.scanExpr(x.Len, pos)
	case *ir.SliceMake:
		sc.scanExpr(x.Ptr, pos)
		sc.scanExpr(x.Len, pos)
	case *ir.SlicePtr:
		sc.scanExpr(x.Slice, pos)
	case *ir.SliceLen:
		sc.scanExpr(x.Slice, pos)
	case *ir.SliceSub:
		sc.scanExpr(x.Slice, pos)
		sc.scanExpr(x.Start, pos)
		sc.scanExpr(x.End, pos)
	case *ir.SimdOp:
		for _, a := range x.Args {
			sc.scanExpr(a, pos)
		}
		sc.scanExpr(x.Active, pos)
	case *ir.MathUnary:
		sc.scanExpr(x.Arg, pos)
	case *ir.MathBinary:
		sc.scanExpr(x.A, pos)
		sc.scanExpr(x.B, pos)
	case *ir.MulHigh:
		sc.scanExpr(x.Left, pos)
		sc.scanExpr(x.Right, pos)
	case *ir.Call:
		for _, a := range x.Args {
			sc.scanExpr(a, pos)
		}
		if _, ok := sc.funcsByName[x.FuncName]; ok {
			sc.addCallee(x.FuncName)
		}
		if isPanickingCall(x.FuncName) {
			sc.addPanic(fmt.Sprintf("call %s at line %d", x.FuncName, pos.Line))
		}
		if alloc := detectDynamicAllocBytes(x); alloc > 0 {
			sc.addAlloc(alloc)
		}
	case *ir.ChanMake:
		sc.scanExpr(x.Cap, pos)
	case *ir.RecvExpr:
		sc.scanExpr(x.Channel, pos)
	case *ir.TryExpr:
		sc.scanExpr(x.Operand, pos)
		if x.TraceBuf != nil {
			sc.scanExpr(x.TraceBuf, pos)
		}
	case *ir.ResultMake:
		sc.scanExpr(x.Value, pos)
	case *ir.ResultTag:
		sc.scanExpr(x.Base, pos)
	case *ir.ResultPayload:
		sc.scanExpr(x.Base, pos)
	case *ir.HostGetProp:
		sc.scanExpr(x.Obj, pos)
	case *ir.HostGetIndex:
		sc.scanExpr(x.Obj, pos)
		sc.scanExpr(x.Index, pos)
	case *ir.HostCallMethod:
		sc.scanExpr(x.Obj, pos)
		for _, a := range x.Args {
			sc.scanExpr(a, pos)
		}
	case *ir.HostCallValue:
		sc.scanExpr(x.Callee, pos)
		for _, a := range x.Args {
			sc.scanExpr(a, pos)
		}
	}
}

func isStaticArrayInBounds(base, idx ir.Expr) bool {
	if base == nil || idx == nil {
		return false
	}
	bt := base.Type()
	if bt.Kind != ir.TypeArray {
		return false
	}
	ci, ok := idx.(*ir.ConstInt)
	if !ok {
		return false
	}
	return ci.Val < uint64(bt.ArrayLen)
}

func isNonZeroConst(ex ir.Expr) bool {
	switch c := ex.(type) {
	case *ir.ConstInt:
		return c.Val != 0
	case *ir.ConstInt128:
		return !c.Bits.IsZero()
	case *ir.ConstFloat:
		return c.Val != 0
	default:
		return false
	}
}

func isPanickingCall(name string) bool {
	switch name {
	case "panic", "abort", "unreachable", "unwrap", "expect", "assert", "core::panic", "std::panic":
		return true
	default:
		return false
	}
}

func detectDynamicAllocBytes(c *ir.Call) int64 {
	switch c.FuncName {
	case "malloc", "calloc", "heap::alloc", "alloc::bytes", "mem::alloc":
		if len(c.Args) > 0 {
			if ci, ok := c.Args[0].(*ir.ConstInt); ok && ci.Val > 0 && ci.Val <= math.MaxInt64 {
				return int64(ci.Val)
			}
		}
		return 64 // conservative non-zero sentinel when size is dynamic
	default:
		return 0
	}
}

func (sc *fsScanner) constRangeTrips(s *ir.ForRange) (int64, bool) {
	start, ok1 := constIntValue(s.Start)
	end, ok2 := constIntValue(s.End)
	if !ok1 || !ok2 {
		return 0, false
	}
	if end < start {
		return 0, true
	}
	trips := end - start
	if s.Inclusive {
		trips = satAdd64(trips, 1)
	}
	return trips, true
}

func (sc *fsScanner) proveSimpleWhileTrips(s *ir.While) (int64, bool) {
	bin, ok := s.Cond.(*ir.Binary)
	if !ok {
		return 0, false
	}
	lg, ok := bin.Left.(*ir.LocalGet)
	if !ok {
		return 0, false
	}
	start, hasStart := sc.constInts[lg.LocalID]
	bound, hasBound := constIntValue(bin.Right)
	if !hasStart || !hasBound {
		return 0, false
	}
	var step int64
	stepFound := false
	for _, st := range s.Body {
		ls, ok := st.(*ir.LocalSet)
		if !ok || ls.LocalID != lg.LocalID {
			continue
		}
		upd, ok := ls.Val.(*ir.Binary)
		if !ok {
			return 0, false
		}
		ul, ok := upd.Left.(*ir.LocalGet)
		if !ok || ul.LocalID != lg.LocalID {
			return 0, false
		}
		delta, ok := constIntValue(upd.Right)
		if !ok || delta <= 0 {
			return 0, false
		}
		switch upd.Op {
		case "+":
			step = satAdd64(step, delta)
			stepFound = true
		case "-":
			step = satAdd64(step, -delta)
			stepFound = true
		default:
			return 0, false
		}
	}
	if !stepFound {
		return 0, false
	}
	switch bin.Op {
	case "<":
		if step <= 0 {
			return 0, false
		}
		if start >= bound {
			return 0, true
		}
		diff := bound - start
		return (diff + step - 1) / step, true
	case "<=":
		if step <= 0 {
			return 0, false
		}
		if start > bound {
			return 0, true
		}
		diff := bound - start + 1
		return (diff + step - 1) / step, true
	case ">":
		if step >= 0 {
			return 0, false
		}
		if start <= bound {
			return 0, true
		}
		diff := start - bound
		dec := -step
		return (diff + dec - 1) / dec, true
	case ">=":
		if step >= 0 {
			return 0, false
		}
		if start < bound {
			return 0, true
		}
		diff := start - bound + 1
		dec := -step
		return (diff + dec - 1) / dec, true
	default:
		return 0, false
	}
}
