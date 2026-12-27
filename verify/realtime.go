package verify

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// RealtimeViolation records a witness from an annotated root. Intrinsics
// are effects of their caller, so the chain ends at the offending function.
type RealtimeViolation struct {
	Chain   []string `json:"chain"`
	Reason  string   `json:"reason"`
	Message string   `json:"message"`
}

func (v RealtimeViolation) Error() string { return v.Message }

type RealtimeReport struct {
	CheckedFuncs int                 `json:"checked_funcs"`
	Passed       bool                `json:"passed"`
	Violations   []RealtimeViolation `json:"violations,omitempty"`
}

func (r *RealtimeReport) Format() string {
	lines := make([]string, len(r.Violations))
	for i, v := range r.Violations {
		lines[i] = v.Message
	}
	return strings.Join(lines, "\n")
}

const (
	rtFS       = "blocking filesystem access"
	rtNet      = "blocking network access"
	rtHeap     = "heap allocation"
	rtBlock    = "blocking syscall"
	rtLock     = "unbounded lock acquisition"
	rtSpawn    = "fiber creation"
	rtIndirect = "unverified indirect dispatch"
	rtInit     = "hidden runtime initialization"
	rtChannel  = "blocking channel operation"
)

type rtNode struct {
	fn           *ir.Func
	frame, arena int64
	edges        map[string]int64 // peak arena bytes live at each call site
	effects      map[string]bool
}

// VerifyRealtime analyzes the reachable MIR of each @realtime entry.
// It neither executes the program nor trusts allocation assertions. Stack
// witnesses use the same 64-bit frame layout as AnalyzeFreestanding. This
// checks structural hazards, not wall-clock deadlines or final machine code.
func VerifyRealtime(mod *ir.Module) (*RealtimeReport, error) {
	if mod == nil {
		return nil, fmt.Errorf("verify: nil module passed to VerifyRealtime")
	}
	structs := map[string]*ir.StructDef{}
	enums := map[string]*ir.EnumDef{}
	for _, s := range mod.Structs {
		if s != nil {
			structs[s.Name] = s
		}
	}
	for _, e := range mod.Enums {
		if e != nil {
			enums[e.Name] = e
		}
	}
	graph := map[string]*rtNode{}
	externs := map[string]*ir.ExternDecl{}
	for _, e := range mod.Externs {
		if e != nil {
			externs[e.Name] = e
		}
	}
	var roots []string
	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		if graph[fn.Name] != nil {
			return nil, fmt.Errorf("verify: ambiguous realtime callee %q", fn.Name)
		}
		graph[fn.Name] = &rtNode{fn: fn, frame: computeFuncFrameBytes(fn, structs, enums), edges: map[string]int64{}, effects: map[string]bool{}}
		for _, at := range fn.Attrs {
			switch strings.TrimPrefix(strings.TrimSpace(at), "@") {
			case "realtime", "realtime()":
				roots = append(roots, fn.Name)
			}
		}
	}
	scan := rtScan{graph: graph, externs: externs}
	for _, n := range graph {
		scan.n = n
		scan.block(n.fn.Body, 0)
	}
	rep := &RealtimeReport{Passed: true}
	sort.Strings(roots)
	checked := map[string]bool{}
	for _, root := range roots {
		type summary struct {
			peak              int64
			next              string
			fs, net, blocking bool
		}
		done := map[string]summary{}
		active := map[string]bool{}
		var path []string
		report := func(chain []string, reason string) {
			v := RealtimeViolation{Chain: append([]string(nil), chain...), Reason: reason,
				Message: "realtime contract violation: " + strings.Join(chain, " -> ") + " (" + reason + ")"}
			rep.Passed = false
			rep.Violations = append(rep.Violations, v)
		}
		var visit func(string) summary
		visit = func(name string) summary {
			if s, ok := done[name]; ok {
				return s
			}
			if active[name] {
				report(append(path, name), "recursion cycle")
				return summary{}
			}
			active[name], checked[name] = true, true
			path = append(path, name)
			n := graph[name]
			s := summary{peak: satAdd64(n.frame, n.arena)}
			var children []string
			for child := range n.edges {
				children = append(children, child)
			}
			sort.Strings(children)
			for _, child := range children {
				c := visit(child)
				s.blocking = s.blocking || c.blocking
				s.fs, s.net = s.fs || c.fs, s.net || c.net
				peak := satAdd64(satAdd64(n.frame, n.edges[child]), c.peak)
				if peak > s.peak && c.peak != 0 {
					s.peak, s.next = peak, child
				}
			}
			// A caller may repeat its callee's capability in its signature.
			// Diagnose the concrete operation or the deepest declaration once.
			for effect := range n.effects {
				report(path, effect)
			}
			s.blocking = s.blocking || n.effects[rtBlock]
			s.fs, s.net = s.fs || n.effects[rtFS], s.net || n.effects[rtNet]
			for _, u := range n.fn.Uses {
				switch rtCapability(u.Path) {
				case rtBlock:
					if !s.blocking {
						report(path, rtBlock)
						s.blocking = true
					}
				case rtFS:
					if !s.fs {
						report(path, rtFS)
						s.fs = true
					}
				case rtNet:
					if !s.net {
						report(path, rtNet)
						s.net = true
					}
				}
			}
			budget := parseFreestandingAttrs(n.fn.Attrs)
			if budget.hasStack && s.peak > budget.stackBytes {
				chain := append([]string(nil), path...)
				for next := s.next; next != ""; next = done[next].next {
					chain = append(chain, next)
				}
				report(chain, fmt.Sprintf("stack budget exceeded: %d B > %d B", s.peak, budget.stackBytes))
			}
			path = path[:len(path)-1]
			delete(active, name)
			done[name] = s
			return s
		}
		visit(root)
	}
	rep.CheckedFuncs = len(checked)
	sort.Slice(rep.Violations, func(i, j int) bool { return rep.Violations[i].Message < rep.Violations[j].Message })
	return rep, nil
}

func rtCapability(path string) string {
	switch {
	case path == "/fs" || strings.HasPrefix(path, "/fs/"):
		return rtFS
	case path == "/rand" || strings.HasPrefix(path, "/rand/"):
		return rtBlock
	case path == "/net" || strings.HasPrefix(path, "/net/"):
		return rtNet
	case path == "/proc" || strings.HasPrefix(path, "/proc/"):
		return rtBlock
	}
	return ""
}

type rtScan struct {
	n       *rtNode
	graph   map[string]*rtNode
	externs map[string]*ir.ExternDecl
}

func (s *rtScan) call(c *ir.Call, live int64) {
	name := c.FuncName
	if !c.IsExtern && s.graph[name] != nil {
		if last, ok := s.n.edges[name]; !ok || live > last {
			s.n.edges[name] = live
		}
		return
	}
	if ext := s.externs[name]; ext != nil {
		hasIO := false
		for _, u := range ext.Uses {
			if effect := rtCapability(u.Path); effect != "" {
				s.n.effects[effect] = true
				hasIO = true
			}
		}
		if hasIO {
			return
		}
		if ext.ImportName != "" {
			name = ext.ImportName
		}
	}
	name = strings.ReplaceAll(name, "::", ".")
	if (name == "p9.open" || name == "plan9.open" || name == "sys.plan9.open" || name == "p9_open" || name == "open") && len(c.Args) > 0 {
		if lit, ok := c.Args[0].(*ir.ConstStr); ok {
			if effect := rtCapability(lit.Val); effect != "" {
				s.n.effects[effect] = true
				return
			}
		}
	}
	var reason string
	switch name {
	case "malloc", "calloc", "realloc", "aligned_alloc", "strdup", "new", "alloc", "heap.alloc", "heap.realloc", "mem.alloc", "alloc.bytes", "runtime.mallocgc":
		reason = rtHeap
	case "mutex.lock", "sync.lock", "sync.mutex.lock", "lock", "pthread_mutex_lock", "pthread_rwlock_rdlock", "pthread_rwlock_wrlock", "sem_wait", "spin.lock":
		reason = rtLock
	case "spawn", "par.spawn", "fiber.spawn", "fiber.create", "task.spawn", "pthread_create", "runtime.newproc":
		reason = rtSpawn
	case "runtime.init", "runtime.ensure_init", "__runtime_init", "__kuda_init", "pthread_once", "sync.once", "lazy.init":
		reason = rtInit
	case "sleep", "usleep", "nanosleep", "poll", "epoll_wait", "select", "wait", "syscall", "read", "write", "open", "fopen", "fread", "fwrite", "printf", "print", "println", "eprint", "eprintln", "timeout", "rand.u64", "rand.fill", "sys.rand.fill", "mem.rss_bytes", "proc.run", "sys.proc.run":
		reason = rtBlock
	case "accept", "connect", "recv", "send", "socket":
		reason = rtNet
	case "", "call_indirect", "indirect":
		reason = rtIndirect
	case "str.eq", "str.starts_with", "str.contains", "str.index_of", "str.len", "str.parse_i64", "str.slice", "str.split_line", "str.from_bytes", "str.as_bytes",
		"atomic.load_i64", "atomic.store_i64", "atomic.add_i64", "atomic.sub_i64", "atomic.cas_i64", "atomic.xchg_i64", "atomic.fence",
		"arena.alloc_bytes", "arena.remaining", "money.mul_bps", "money_mul_bps", "cancel.is_cancelled", "clock.mono_ns":
		if !c.IsExtern && s.externs[c.FuncName] == nil {
			return
		}
		reason = "unverified external call: " + name
	default:
		switch {
		case strings.HasPrefix(name, "fs."), strings.HasPrefix(name, "sys.fs."):
			reason = rtFS
		case strings.HasPrefix(name, "net."), strings.HasPrefix(name, "sys.net."):
			reason = rtNet
		case strings.HasPrefix(name, "p9."), strings.HasPrefix(name, "plan9."), strings.HasPrefix(name, "sys.plan9."), strings.HasPrefix(name, "io."), strings.HasPrefix(name, "syscall."):
			reason = rtBlock
		default:
			reason = "unverified callee: " + name
		}
	}
	s.n.effects[reason] = true
}

func (s *rtScan) block(stmts []ir.Stmt, live int64) {
	expr := func(es ...ir.Expr) { s.exprs(live, es...) }
	for _, st := range stmts {
		switch x := st.(type) {
		case nil, *ir.Break, *ir.Continue:
		case *ir.LocalSet:
			expr(x.Val)
		case *ir.GlobalSet:
			expr(x.Val)
		case *ir.FieldSet:
			expr(x.Base, x.Val)
		case *ir.IndexSet:
			expr(x.Base, x.Index, x.Val)
		case *ir.MemStore:
			expr(x.Addr, x.Val)
		case *ir.MemCopy:
			expr(x.Dst, x.Src, x.Len)
		case *ir.MemZero:
			expr(x.Dst, x.Len)
		case *ir.HostSetProp:
			s.n.effects[rtIndirect] = true
			expr(x.Val)
		case *ir.HostSetIndex:
			s.n.effects[rtIndirect] = true
			expr(x.Index, x.Val)
		case *ir.If:
			expr(x.Cond)
			s.block(x.Then, live)
			s.block(x.Else, live)
		case *ir.While:
			expr(x.Cond)
			s.block(x.Body, live)
		case *ir.ForRange:
			if x.Parallel {
				s.n.effects[rtSpawn] = true
			}
			expr(x.Start, x.End)
			s.block(x.Body, live)
		case *ir.Switch:
			expr(x.Scrutinee)
			for _, c := range x.Cases {
				s.block(c.Body, live)
			}
			s.block(x.Default, live)
		case *ir.Return:
			expr(x.Val)
		case *ir.Fail:
			expr(x.Val)
		case *ir.TraceAppend:
			s.n.effects["KD3209: trace operation survives @realtime specialization"] = true
			expr(x.Buffer)
		case *ir.Defer:
			s.block(x.Body, live)
		case *ir.ArenaBlock:
			expr(x.Capacity)
			bytes := live
			if cap, ok := x.Capacity.(*ir.ConstInt); ok && cap.Val <= math.MaxInt64 {
				bytes = satAdd64(live, int64(cap.Val))
				s.n.arena = max(s.n.arena, bytes)
			} else {
				s.n.effects["unbounded arena capacity"] = true
			}
			s.block(x.Body, bytes)
		case *ir.RforkBlock:
			s.n.effects[rtSpawn] = true
			expr(x.Flags)
			s.block(x.Body, live)
		case *ir.BindStmt:
			s.n.effects[rtBlock] = true
			expr(x.Source, x.Target, x.Flags)
		case *ir.MountStmt:
			s.n.effects[rtBlock] = true
			expr(x.Source, x.Target, x.Flags)
		case *ir.ParBlock:
			s.n.effects[rtSpawn] = true
			for _, b := range x.Branches {
				s.block(b, live)
			}
		case *ir.AltBlock:
			nonblocking := false
			for _, a := range x.Arms {
				nonblocking = nonblocking || a.IsDefault
				expr(a.Channel, a.SendVal)
				s.block(a.Body, live)
			}
			if !nonblocking {
				s.n.effects[rtChannel] = true
			}
		case *ir.SendStmt:
			s.n.effects[rtChannel] = true
			expr(x.Channel, x.Val)
		case *ir.CapRevoke:
			expr(x.Grant)
		case *ir.CapClunk:
			expr(x.Grant)
		case *ir.CounterAdd:
			s.n.effects["KD3402: profiling counter inside @realtime"] = true
		case *ir.Eval:
			expr(x.Expr)
		default:
			s.n.effects[fmt.Sprintf("unverified statement %T", st)] = true
		}
	}
}

func (s *rtScan) exprs(live int64, es ...ir.Expr) {
	walk := func(args ...ir.Expr) { s.exprs(live, args...) }
	for _, e := range es {
		switch v := e.(type) {
		case nil, *ir.ConstInt, *ir.ConstInt128, *ir.ConstBool, *ir.ConstFloat, *ir.ConstStr, *ir.ConstBytes, *ir.ConstNull, *ir.LocalGet, *ir.GlobalGet:
		case *ir.Call:
			walk(v.Args...)
			s.call(v, live)
		case *ir.Unary:
			walk(v.Operand)
		case *ir.Binary:
			walk(v.Left, v.Right)
		case *ir.Cast:
			walk(v.Src)
		case *ir.FieldGet:
			walk(v.Base)
		case *ir.IndexGet:
			walk(v.Base, v.Index)
		case *ir.StructLit:
			for _, f := range v.Fields {
				walk(f.Val)
			}
		case *ir.ArrayLit:
			walk(v.Elems...)
		case *ir.TupleLit:
			walk(v.Elems...)
		case *ir.TupleGet:
			walk(v.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walk(v.Grant)
			walk(v.Args...)
		case *ir.CapDelegate:
			walk(v.Grant)
		case *ir.MakeEnum:
			walk(v.Payload...)
		case *ir.TagOf:
			walk(v.Val)
		case *ir.MemLoad:
			walk(v.Addr)
		case *ir.MemEq:
			walk(v.A, v.B, v.Len)
		case *ir.SliceMake:
			walk(v.Ptr, v.Len)
		case *ir.SlicePtr:
			walk(v.Slice)
		case *ir.SliceLen:
			walk(v.Slice)
		case *ir.SliceSub:
			walk(v.Slice, v.Start, v.End)
		case *ir.MathUnary:
			walk(v.Arg)
		case *ir.MathBinary:
			walk(v.A, v.B)
		case *ir.MulHigh:
			walk(v.Left, v.Right)
		case *ir.SimdOp:
			walk(v.Args...)
			walk(v.Active)
		case *ir.ChanMake:
			s.n.effects[rtInit] = true
			walk(v.Cap)
		case *ir.RecvExpr:
			s.n.effects[rtChannel] = true
			walk(v.Channel)
		case *ir.TryExpr:
			if v.TraceBuf != nil || v.TraceTextLen > 0 || v.TraceText != "" {
				s.n.effects["KD3209: trace operation survives @realtime specialization"] = true
				walk(v.TraceBuf)
			}
			walk(v.Operand)
		case *ir.ResultMake:
			walk(v.Value)
		case *ir.ResultTag:
			walk(v.Base)
		case *ir.ResultPayload:
			walk(v.Base)
		case *ir.HostGetProp:
			s.n.effects[rtIndirect] = true
			walk(v.Obj)
		case *ir.HostGetIndex:
			s.n.effects[rtIndirect] = true
			walk(v.Obj, v.Index)
		case *ir.HostCallMethod:
			s.n.effects[rtIndirect] = true
			walk(v.Obj)
			walk(v.Args...)
		case *ir.HostCallValue:
			s.n.effects[rtIndirect] = true
			walk(v.Callee)
			walk(v.Args...)
		case *ir.JSIntrinsic:
			s.n.effects[rtIndirect] = true
			walk(v.Args...)
		default:
			s.n.effects[fmt.Sprintf("unverified expression %T", e)] = true
		}
	}
}
