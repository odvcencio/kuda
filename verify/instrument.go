package verify

import (
	"fmt"
	"slices"

	"github.com/odvcencio/kuda/ir"
)

// InstrumentCounts attaches deterministic, fixed-slot saturating u64 execution
// counters to mod when mode == "counts". Leaves mod untouched when mode is "" or "none".
// Rejects unsupported modes or @realtime functions with KD3402.
func InstrumentCounts(mod *ir.Module, mode string) (*ir.CounterTable, error) {
	if mode == "" || mode == "none" {
		return nil, nil
	}
	if mode != "counts" {
		return nil, fmt.Errorf("%s: unsupported instrumentation mode %q (expected counts)", DiagInstrumentBad, mode)
	}
	if mod == nil {
		return nil, fmt.Errorf("%s: nil module", DiagInstrumentBad)
	}

	// Refuse to inject profiling counters into @realtime functions.
	for _, fn := range mod.Funcs {
		if slices.Contains(fn.Attrs, "realtime") {
			return nil, fmt.Errorf("%s: cannot instrument @realtime function %s", DiagInstrumentBad, fn.Name)
		}
	}

	ct := &ir.CounterTable{}
	addSite := func(fnName string, kind ir.CounterEventKind, line int, ord int) uint32 {
		id := uint32(len(ct.Sites))
		ct.Sites = append(ct.Sites, ir.CounterSite{
			ID:      id,
			SiteKey: fmt.Sprintf("%s.%s:%s#%d", mod.Package, fnName, kind, ord),
			Func:    fnName,
			Kind:    kind,
			Line:    line,
		})
		return id
	}

	for _, fn := range mod.Funcs {
		if fn.IsTest || fn.IsVerify {
			continue
		}
		callID := addSite(fn.Name, ir.CounterCall, fn.Pos.Line, 0)
		fn.Body = append([]ir.Stmt{&ir.CounterAdd{Pos: fn.Pos, CounterID: callID, Delta: 1}}, fn.Body...)

		loopOrd := 0
		var walk func([]ir.Stmt) []ir.Stmt
		walk = func(stmts []ir.Stmt) []ir.Stmt {
			out := make([]ir.Stmt, 0, len(stmts))
			for _, st := range stmts {
				switch s := st.(type) {
				case *ir.While:
					leID := addSite(fn.Name, ir.CounterLoopEntry, s.Pos.Line, loopOrd)
					elID := addSite(fn.Name, ir.CounterSourceElem, s.Pos.Line, loopOrd)
					loopOrd++
					s.Body = walk(s.Body)
					s.Body = append([]ir.Stmt{&ir.CounterAdd{Pos: s.Pos, CounterID: elID, Delta: 1}}, s.Body...)
					out = append(out, &ir.CounterAdd{Pos: s.Pos, CounterID: leID, Delta: 1})
					out = append(out, s)
				case *ir.ForRange:
					leID := addSite(fn.Name, ir.CounterLoopEntry, s.Pos.Line, loopOrd)
					elID := addSite(fn.Name, ir.CounterSourceElem, s.Pos.Line, loopOrd)
					loopOrd++
					s.Body = walk(s.Body)
					s.Body = append([]ir.Stmt{&ir.CounterAdd{Pos: s.Pos, CounterID: elID, Delta: 1}}, s.Body...)
					out = append(out, &ir.CounterAdd{Pos: s.Pos, CounterID: leID, Delta: 1})
					out = append(out, s)
				case *ir.If:
					s.Then = walk(s.Then)
					s.Else = walk(s.Else)
					out = append(out, s)
				case *ir.Switch:
					for i := range s.Cases {
						s.Cases[i].Body = walk(s.Cases[i].Body)
					}
					s.Default = walk(s.Default)
					out = append(out, s)
				case *ir.Defer:
					s.Body = walk(s.Body)
					out = append(out, s)
				case *ir.ArenaBlock:
					s.Body = walk(s.Body)
					out = append(out, s)
				case *ir.RforkBlock:
					s.Body = walk(s.Body)
					out = append(out, s)
				default:
					out = append(out, s)
				}
			}
			return out
		}
		fn.Body = walk(fn.Body)
	}
	mod.CounterTable = ct
	return ct, nil
}
