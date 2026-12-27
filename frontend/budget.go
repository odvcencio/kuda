package frontend

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// FnBudget holds validated compile-time resource budgets declared via
// `@budget(arena = ..., threads = ..., disk_write = ..., stack = ..., alloc = ..., steps = ...)`.
type FnBudget struct {
	HasArena     bool
	ArenaBytes   uint64
	HasThreads   bool
	MaxThreads   uint64
	HasDiskWrite bool
	DiskWrite    uint64
	HasStack     bool
	StackBytes   uint64
	HasAlloc     bool
	AllocBytes   uint64
	HasSteps     bool
	MaxSteps     uint64
	Pos          ir.Pos
}

func formatBudgetAttr(b *FnBudget) string {
	var parts []string
	if b.HasArena {
		parts = append(parts, fmt.Sprintf("arena=%d", b.ArenaBytes))
	}
	if b.HasThreads {
		parts = append(parts, fmt.Sprintf("threads=%d", b.MaxThreads))
	}
	if b.HasDiskWrite {
		parts = append(parts, fmt.Sprintf("disk_write=%d", b.DiskWrite))
	}
	if b.HasStack {
		parts = append(parts, fmt.Sprintf("stack=%d", b.StackBytes))
	}
	if b.HasAlloc {
		parts = append(parts, fmt.Sprintf("alloc=%d", b.AllocBytes))
	}
	if b.HasSteps {
		parts = append(parts, fmt.Sprintf("steps=%d", b.MaxSteps))
	}
	if len(parts) == 0 {
		return "budget"
	}
	return "budget(" + strings.Join(parts, ",") + ")"
}

// checkFnBudget parses and statically enforces `@budget(...)` on fn.
// It checks peak nested lexical arena capacity and peak concurrent `par`
// thread count inside fn.Body, reporting KD3006 on violations and recording
// canonical `budget(arena=...,threads=...,disk_write=...)` in sig.Attrs.
func (c *checker) checkFnBudget(fn *FnDecl, sig *FnSig) {
	if fn == nil || sig == nil {
		return
	}
	var fb *FnBudget
	for _, attr := range fn.Attrs {
		if attr.Name != "budget" {
			continue
		}
		if len(attr.Args) == 0 {
			c.errf(attr.Pos, "KD3006", "specify at least one limit, e.g. @budget(arena = 64KiB, threads = 4, disk_write = 1MiB)",
				"empty @budget attribute on function %s", fn.Name)
			continue
		}
		if fb == nil {
			fb = &FnBudget{Pos: attr.Pos}
		}
		for _, arg := range attr.Args {
			if arg.Key == "" {
				c.errf(arg.Pos, "KD3006", "use key = value syntax such as @budget(arena = 64KiB, threads = 4)",
					"invalid @budget argument %q on function %s", arg.Value, fn.Name)
				continue
			}
			val, ok := c.parseBudgetValue(arg.Value)
			if !ok {
				c.errf(arg.Pos, "KD3006", "use a non-negative integer or Bytes literal such as 64KiB or 1MiB",
					"invalid @budget %s value %q on function %s", arg.Key, arg.Value, fn.Name)
				continue
			}
			switch arg.Key {
			case "arena":
				fb.HasArena = true
				fb.ArenaBytes = val
			case "threads":
				if val == 0 {
					c.errf(arg.Pos, "KD3006", "threads budget must be at least 1",
						"invalid @budget threads = 0 on function %s", fn.Name)
					continue
				}
				fb.HasThreads = true
				fb.MaxThreads = val
			case "disk_write":
				fb.HasDiskWrite = true
				fb.DiskWrite = val
			case "stack":
				fb.HasStack = true
				fb.StackBytes = val
			case "alloc":
				fb.HasAlloc = true
				fb.AllocBytes = val
			case "steps":
				if val == 0 {
					c.errf(arg.Pos, "KD3006", "steps budget must be at least 1",
						"invalid @budget steps = 0 on function %s", fn.Name)
					continue
				}
				fb.HasSteps = true
				fb.MaxSteps = val
			default:
				c.errf(arg.Pos, "KD3006", "supported @budget keys: arena, threads, disk_write, stack, alloc, steps",
					"unknown @budget key %q on function %s", arg.Key, fn.Name)
			}
		}
	}
	if fb == nil {
		return
	}

	if c.cf.Budgets == nil {
		c.cf.Budgets = make(map[string]*FnBudget)
	}
	c.cf.Budgets[fn.Name] = fb

	// Replace plain "budget" attr entry (if any) with canonical folded form.
	canon := formatBudgetAttr(fb)
	replaced := false
	for i, a := range sig.Attrs {
		if a == "budget" {
			sig.Attrs[i] = canon
			replaced = true
			break
		}
	}
	if !replaced {
		sig.Attrs = append(sig.Attrs, canon)
	}

	if fn.Body == nil {
		return
	}

	if fb.HasArena {
		peakArena, badPos := c.peakBlockArenaBytes(fn.Body)
		if peakArena > fb.ArenaBytes {
			c.errf(badPos, "KD3006",
				fmt.Sprintf("reduce nested arena capacities or raise @budget(arena = %dB)", peakArena),
				"@budget exceeded in %s: peak lexical arena usage %d B > budget %d B",
				fn.Name, peakArena, fb.ArenaBytes)
		}
	}
	if fb.HasThreads {
		peakThreads, badPos := peakBlockThreads(fn.Body)
		if peakThreads > fb.MaxThreads {
			c.errf(badPos, "KD3006",
				fmt.Sprintf("reduce concurrent par branches or raise @budget(threads = %d)", peakThreads),
				"@budget exceeded in %s: peak concurrent par threads %d > budget %d",
				fn.Name, peakThreads, fb.MaxThreads)
		}
	}
}

func (c *checker) parseBudgetValue(raw string) (uint64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, false
	}
	if v, ty, ok := ir.ParseUnitLiteral(s); ok {
		if ty.Kind != ir.TypeBytes || v < 0 {
			return 0, false
		}
		return uint64(v), true
	}
	if cd, ok := c.cf.Consts[s]; ok && (cd.Type.IsInteger() || cd.Type.Kind == ir.TypeBytes) && cd.ValI64 >= 0 {
		return uint64(cd.ValI64), true
	}
	clean := strings.ReplaceAll(s, "_", "")
	for _, suf := range []string{"usize", "isize", "u64", "i64", "u32", "i32", "u16", "i16", "u8", "i8"} {
		if strings.HasSuffix(clean, suf) && len(clean) > len(suf) {
			clean = strings.TrimSuffix(clean, suf)
			break
		}
	}
	v, err := strconv.ParseUint(clean, 0, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func (c *checker) peakBlockArenaBytes(b *Block) (uint64, ir.Pos) {
	if b == nil {
		return 0, ir.Pos{}
	}
	var peak uint64
	var peakPos ir.Pos
	for _, st := range b.Stmts {
		sub, pos := c.peakStmtArenaBytes(st)
		if sub > peak {
			peak = sub
			peakPos = pos
		}
	}
	return peak, peakPos
}

func (c *checker) peakStmtArenaBytes(st Stmt) (uint64, ir.Pos) {
	switch s := st.(type) {
	case *ArenaStmt:
		var own uint64
		if cv, ok := c.evalConstExpr(s.Capacity, 0); ok && cv.kind == constInt && cv.i64 > 0 {
			own = uint64(cv.i64)
		}
		inner, _ := c.peakBlockArenaBytes(s.Body)
		return own + inner, s.Pos
	case *Block:
		return c.peakBlockArenaBytes(s)
	case *IfExpr:
		p, pos := c.peakBlockArenaBytes(s.Then)
		if s.Else != nil {
			ep, epos := c.peakStmtArenaBytes(s.Else)
			if ep > p {
				p = ep
				pos = epos
			}
		}
		return p, pos
	case *WhileStmt:
		return c.peakBlockArenaBytes(s.Body)
	case *ForStmt:
		return c.peakBlockArenaBytes(s.Body)
	case *RforkStmt:
		return c.peakBlockArenaBytes(s.Body)
	case *ParExpr:
		return c.peakBlockArenaBytes(s.Body)
	case *MatchExpr:
		var peak uint64
		var peakPos ir.Pos
		for _, arm := range s.Arms {
			ap, apos := c.peakBlockArenaBytes(arm.Block)
			if ap > peak {
				peak = ap
				peakPos = apos
			}
		}
		return peak, peakPos
	case *AltStmt:
		var peak uint64
		var peakPos ir.Pos
		for _, arm := range s.Arms {
			ap, apos := c.peakBlockArenaBytes(arm.Body)
			if ap > peak {
				peak = ap
				peakPos = apos
			}
		}
		return peak, peakPos
	}
	return 0, ir.Pos{}
}

func peakBlockThreads(b *Block) (uint64, ir.Pos) {
	if b == nil {
		return 1, ir.Pos{}
	}
	var peak uint64 = 1
	var peakPos ir.Pos
	for _, st := range b.Stmts {
		sub, pos := peakStmtThreads(st)
		if sub > peak {
			peak = sub
			peakPos = pos
		}
	}
	return peak, peakPos
}

func peakStmtThreads(st Stmt) (uint64, ir.Pos) {
	switch s := st.(type) {
	case *ParExpr:
		if s.Body == nil || len(s.Body.Stmts) == 0 {
			return 1, s.Pos
		}
		base := uint64(len(s.Body.Stmts))
		peak := base
		for _, br := range s.Body.Stmts {
			sub, _ := peakStmtThreads(br)
			total := (base - 1) + sub
			if total > peak {
				peak = total
			}
		}
		return peak, s.Pos
	case *Block:
		return peakBlockThreads(s)
	case *IfExpr:
		p, pos := peakBlockThreads(s.Then)
		if s.Else != nil {
			ep, epos := peakStmtThreads(s.Else)
			if ep > p {
				p = ep
				pos = epos
			}
		}
		return p, pos
	case *WhileStmt:
		return peakBlockThreads(s.Body)
	case *ForStmt:
		return peakBlockThreads(s.Body)
	case *ArenaStmt:
		return peakBlockThreads(s.Body)
	case *RforkStmt:
		return peakBlockThreads(s.Body)
	case *MatchExpr:
		var peak uint64 = 1
		var peakPos ir.Pos
		for _, arm := range s.Arms {
			ap, apos := peakBlockThreads(arm.Block)
			if ap > peak {
				peak = ap
				peakPos = apos
			}
		}
		return peak, peakPos
	case *AltStmt:
		var peak uint64 = 1
		var peakPos ir.Pos
		for _, arm := range s.Arms {
			ap, apos := peakBlockThreads(arm.Body)
			if ap > peak {
				peak = ap
				peakPos = apos
			}
		}
		return peak, peakPos
	}
	return 1, ir.Pos{}
}
