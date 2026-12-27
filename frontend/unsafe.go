package frontend

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// Hierarchical Plan 9 `/unsafe` effect capability paths.
// `/unsafe` subsumes all four child capabilities.
const (
	UnsafeRoot = "/unsafe"
	UnsafeRaw  = "/unsafe/raw"
	UnsafeFFI  = "/unsafe/ffi"
	UnsafeMMIO = "/unsafe/mmio"
	UnsafeASM  = "/unsafe/asm"
)

type unsafeReq struct {
	path   string
	code   string
	mode   ir.CapMode
	reason string
	pos    ir.Pos
}

// CheckUnsafeLattice enforces Kuda's hierarchical `/unsafe:{raw,ffi,mmio,asm}`
// capability lattice across direct operations and transitive call chains:
//   - Raw pointer deref / `raw::*` without `/unsafe/raw` (or `/unsafe`) -> KD4301
//   - `extern "C"` call / `ffi::*` without `/unsafe/ffi` (or `/unsafe`) -> KD4302
//   - `volatile_load` / `volatile_store` / `mmio::*` without `/unsafe/mmio` -> KD4303
//   - `asm::*` / `asm!` without `/unsafe/asm` -> KD4304
//
// Functions annotated with `@audited_unsafe` encapsulate unsafe callees for
// safe callers while still having to declare their own `/unsafe/*` rows.
func CheckUnsafeLattice(file *File) []diag.Diagnostic {
	if file == nil {
		return nil
	}
	file = desugarDotScopes(file)
	externC := make(map[string]bool)
	for _, ex := range file.Externs {
		if strings.EqualFold(ex.ABI, "c") || ex.ABI == "" {
			externC[ex.Name] = true
		}
	}

	allFns := collectAllFileFuncs(file)
	fnMap := make(map[string]*FnDecl, len(allFns))
	direct := make(map[string]map[string]unsafeReq, len(allFns))
	callees := make(map[string][]callSite, len(allFns))
	audited := make(map[string]bool, len(allFns))

	for _, fn := range allFns {
		fnMap[fn.Name] = fn
		audited[fn.Name] = hasSimpleAttr(fn.Attrs, "audited_unsafe")
		reqs := make(map[string]unsafeReq)
		var calls []callSite
		ptrVars := make(map[string]bool)
		refVars := make(map[string]bool)
		for _, p := range fn.Params {
			if p.TypeRef != nil {
				switch p.TypeRef.Kind {
				case "ptr":
					ptrVars[p.Name] = true
				case "ref":
					refVars[p.Name] = true
				}
			}
		}
		collectUnsafeFromBlock(fn.Body, externC, ptrVars, refVars, reqs, &calls)
		direct[fn.Name] = reqs
		callees[fn.Name] = calls
	}

	var diags []diag.Diagnostic
	emit := func(pos ir.Pos, code, hint, msg string) {
		diags = append(diags, diag.Diagnostic{
			Code:     code,
			Severity: diag.SeverityError,
			Line:     pos.Line,
			Col:      pos.Col,
			Message:  msg,
			Hint:     hint,
		})
	}

	// 1. Validate direct unsafe requirements on every function (including @audited_unsafe itself).
	for _, fn := range allFns {
		for _, req := range sortedReqs(direct[fn.Name]) {
			if !unsafeUsesSubsumes(fn.Uses, req.path, req.mode) {
				emit(req.pos, req.code,
					fmt.Sprintf("add `uses %s:%s` (or `uses /unsafe`) to `%s`", req.path, req.mode, fn.Name),
					fmt.Sprintf("function `%s` %s without `%s:%s` capability", fn.Name, req.reason, req.path, req.mode))
			}
		}
	}

	// 2. Transitive caller propagation (stopping at explicit @audited_unsafe safe wrappers).
	// Seed effective unsafe requirements from declared rows + direct needs for non-audited fns.
	eff := make(map[string]map[string]unsafeReq, len(allFns))
	for _, fn := range allFns {
		if audited[fn.Name] {
			continue
		}
		m := make(map[string]unsafeReq)
		for k, r := range direct[fn.Name] {
			m[k] = r
		}
		// Also propagate any declared /unsafe/* rows so callers cannot silently bypass them.
		for _, u := range fn.Uses {
			if !strings.HasPrefix(u.Path, UnsafeRoot) {
				continue
			}
			mode, explicit := parseUnsafeUsesMode(u.Mode)
			if !explicit {
				mode = ir.CapRO
			}
			if u.Path == UnsafeRoot {
				for _, child := range []struct {
					p, c string
				}{
					{UnsafeRaw, "KD4301"},
					{UnsafeFFI, "KD4302"},
					{UnsafeMMIO, "KD4303"},
					{UnsafeASM, "KD4304"},
				} {
					cm := mode
					if !explicit && (child.p == UnsafeFFI || child.p == UnsafeASM) {
						cm = ir.CapCtl
					}
					key := child.p + ":" + cm.String()
					if _, ok := m[key]; !ok {
						m[key] = unsafeReq{path: child.p, code: child.c, mode: cm, reason: "calls `/unsafe` callee `" + fn.Name + "`", pos: fn.Pos}
					}
				}
				continue
			}
			code := unsafeCodeForPath(u.Path)
			key := u.Path + ":" + mode.String()
			if _, ok := m[key]; !ok {
				m[key] = unsafeReq{path: u.Path, code: code, mode: mode, reason: "calls `" + u.Path + "` callee `" + fn.Name + "`", pos: fn.Pos}
			}
		}
		eff[fn.Name] = m
	}

	// Fixed-point closure across non-audited callees.
	changed := true
	for changed {
		changed = false
		for _, fn := range allFns {
			if audited[fn.Name] {
				continue
			}
			dst := eff[fn.Name]
			for _, cs := range callees[fn.Name] {
				if audited[cs.name] {
					continue
				}
				src := eff[cs.name]
				for k, r := range src {
					if _, exists := dst[k]; !exists {
						dst[k] = unsafeReq{
							path:   r.path,
							code:   r.code,
							mode:   r.mode,
							reason: fmt.Sprintf("transitively invokes `%s` requiring `%s:%s`", cs.name, r.path, r.mode),
							pos:    cs.pos,
						}
						changed = true
					}
				}
			}
		}
	}

	// Report any missing transitive unsafe row on callers (avoiding duplicate direct findings).
	for _, fn := range allFns {
		if audited[fn.Name] {
			continue
		}
		for _, cs := range callees[fn.Name] {
			if audited[cs.name] {
				continue
			}
			calleeReqs := eff[cs.name]
			for _, req := range sortedReqs(calleeReqs) {
				if unsafeUsesSubsumes(fn.Uses, req.path, req.mode) {
					continue
				}
				// Skip if already reported directly on the same line/code.
				if _, hasDirect := direct[fn.Name][req.path+":"+req.mode.String()]; hasDirect {
					continue
				}
				emit(cs.pos, req.code,
					fmt.Sprintf("add `uses %s:%s` to `%s`, or encapsulate `%s` behind `@audited_unsafe`", req.path, req.mode, fn.Name, cs.name),
					fmt.Sprintf("function `%s` calls `%s` which requires `%s:%s`", fn.Name, cs.name, req.path, req.mode))
			}
		}
	}

	return diags
}

type callSite struct {
	name string
	pos  ir.Pos
}

func collectUnsafeFromBlock(b *Block, externC map[string]bool, ptrVars, refVars map[string]bool, reqs map[string]unsafeReq, calls *[]callSite) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		collectUnsafeFromStmt(st, externC, ptrVars, refVars, reqs, calls)
	}
	if b.Tail != nil {
		collectUnsafeFromExpr(b.Tail, false, externC, ptrVars, refVars, reqs, calls)
	}
}

func collectUnsafeFromStmt(st Stmt, externC map[string]bool, ptrVars, refVars map[string]bool, reqs map[string]unsafeReq, calls *[]callSite) {
	switch s := st.(type) {
	case *LetStmt:
		if s.TypeRef != nil {
			switch s.TypeRef.Kind {
			case "ptr":
				ptrVars[s.Name] = true
			case "ref":
				refVars[s.Name] = true
			}
		} else if ue, ok := s.Value.(*UnaryExpr); ok && (ue.Op == "&" || ue.Op == "&mut") {
			refVars[s.Name] = true
		} else if id, ok := s.Value.(*IdentExpr); ok {
			if ptrVars[id.Name] {
				ptrVars[s.Name] = true
			} else if refVars[id.Name] {
				refVars[s.Name] = true
			}
		}
		collectUnsafeFromExpr(s.Value, false, externC, ptrVars, refVars, reqs, calls)
	case *AssignStmt:
		collectUnsafeFromExpr(s.Target, true, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(s.Value, false, externC, ptrVars, refVars, reqs, calls)
	case *ReturnStmt:
		collectUnsafeFromExpr(s.Value, false, externC, ptrVars, refVars, reqs, calls)
	case *FailStmt:
		collectUnsafeFromExpr(s.Value, false, externC, ptrVars, refVars, reqs, calls)
	case *DeferStmt:
		collectUnsafeFromBlock(s.Body, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(s.Expr, false, externC, ptrVars, refVars, reqs, calls)
	case *ArenaStmt:
		collectUnsafeFromBlock(s.Body, externC, ptrVars, refVars, reqs, calls)
	case *RforkStmt:
		collectUnsafeFromBlock(s.Body, externC, ptrVars, refVars, reqs, calls)
	case *WhileStmt:
		collectUnsafeFromExpr(s.Cond, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromBlock(s.Body, externC, ptrVars, refVars, reqs, calls)
	case *ForStmt:
		collectUnsafeFromExpr(s.Start, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(s.End, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(s.Iter, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromBlock(s.Body, externC, ptrVars, refVars, reqs, calls)
	case *IfExpr:
		collectUnsafeFromExpr(s.Cond, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromBlock(s.Then, externC, ptrVars, refVars, reqs, calls)
		if s.Else != nil {
			collectUnsafeFromStmt(s.Else, externC, ptrVars, refVars, reqs, calls)
		}
	case *MatchExpr:
		collectUnsafeFromExpr(s.Scrutinee, false, externC, ptrVars, refVars, reqs, calls)
		for _, arm := range s.Arms {
			collectUnsafeFromExpr(arm.Guard, false, externC, ptrVars, refVars, reqs, calls)
			collectUnsafeFromBlock(arm.Block, externC, ptrVars, refVars, reqs, calls)
			collectUnsafeFromExpr(arm.Expr, false, externC, ptrVars, refVars, reqs, calls)
		}
	case *ParExpr:
		collectUnsafeFromBlock(s.Body, externC, ptrVars, refVars, reqs, calls)
	case *AltStmt:
		for _, arm := range s.Arms {
			collectUnsafeFromBlock(arm.Body, externC, ptrVars, refVars, reqs, calls)
		}
	case *SendStmt:
		collectUnsafeFromExpr(s.Channel, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(s.Value, false, externC, ptrVars, refVars, reqs, calls)
	case *Block:
		collectUnsafeFromBlock(s, externC, ptrVars, refVars, reqs, calls)
	case *ExprStmt:
		collectUnsafeFromExpr(s.Expr, false, externC, ptrVars, refVars, reqs, calls)
	}
}

func collectUnsafeFromExpr(e Expr, isWriteTarget bool, externC map[string]bool, ptrVars, refVars map[string]bool, reqs map[string]unsafeReq, calls *[]callSite) {
	if e == nil {
		return
	}
	addReq := func(path, code string, mode ir.CapMode, reason string, pos ir.Pos) {
		k := path + ":" + mode.String()
		if _, exists := reqs[k]; !exists {
			reqs[k] = unsafeReq{path: path, code: code, mode: mode, reason: reason, pos: pos}
		}
	}
	switch x := e.(type) {
	case *UnaryExpr:
		if x.Op == "*" {
			mode := ir.CapRO
			reason := "dereferences raw pointer"
			if isWriteTarget {
				mode = ir.CapRW
				reason = "writes through raw pointer"
			}
			// Require /unsafe/raw for raw pointers (regardless of variable name!) and unknown expressions.
			id, isIdent := x.Operand.(*IdentExpr)
			if !isIdent || ptrVars[id.Name] || !refVars[id.Name] {
				addReq(UnsafeRaw, "KD4301", mode, reason, x.Pos)
			}
		}
		collectUnsafeFromExpr(x.Operand, false, externC, ptrVars, refVars, reqs, calls)
	case *CallExpr:
		name := callExprName(x.Callee)
		if name != "" {
			*calls = append(*calls, callSite{name: name, pos: x.Pos})
			switch {
			case externC[name] || strings.HasPrefix(name, "ffi::"):
				addReq(UnsafeFFI, "KD4302", ir.CapCtl, fmt.Sprintf("calls extern \"C\" / FFI symbol `%s`", name), x.Pos)
			case strings.HasPrefix(name, "raw::"):
				mode := ir.CapRO
				if strings.Contains(name, "write") || strings.Contains(name, "store") || strings.Contains(name, "set") {
					mode = ir.CapRW
				}
				addReq(UnsafeRaw, "KD4301", mode, fmt.Sprintf("calls raw pointer helper `%s`", name), x.Pos)
			case name == "volatile_load" || strings.HasPrefix(name, "volatile_load_") ||
				name == "mmio::read" || strings.HasPrefix(name, "mmio::load"):
				addReq(UnsafeMMIO, "KD4303", ir.CapRO, fmt.Sprintf("performs volatile MMIO read `%s`", name), x.Pos)
			case name == "volatile_store" || strings.HasPrefix(name, "volatile_store_") ||
				strings.HasPrefix(name, "mmio::"):
				addReq(UnsafeMMIO, "KD4303", ir.CapRW, fmt.Sprintf("performs volatile MMIO access `%s`", name), x.Pos)
			case name == "asm" || strings.HasPrefix(name, "asm::"):
				addReq(UnsafeASM, "KD4304", ir.CapCtl, fmt.Sprintf("executes inline assembly `%s`", name), x.Pos)
			}
		}
		collectUnsafeFromExpr(x.Callee, false, externC, ptrVars, refVars, reqs, calls)
		for _, a := range x.Args {
			collectUnsafeFromExpr(a, false, externC, ptrVars, refVars, reqs, calls)
		}
	case *BinaryExpr:
		collectUnsafeFromExpr(x.Left, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(x.Right, false, externC, ptrVars, refVars, reqs, calls)
	case *CastExpr:
		collectUnsafeFromExpr(x.Value, false, externC, ptrVars, refVars, reqs, calls)
	case *FieldExpr:
		collectUnsafeFromExpr(x.Target, isWriteTarget, externC, ptrVars, refVars, reqs, calls)
	case *IndexExpr:
		collectUnsafeFromExpr(x.Target, isWriteTarget, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(x.Index, false, externC, ptrVars, refVars, reqs, calls)
	case *SliceExpr:
		collectUnsafeFromExpr(x.Target, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(x.Start, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromExpr(x.End, false, externC, ptrVars, refVars, reqs, calls)
	case *TryExpr:
		collectUnsafeFromExpr(x.Operand, false, externC, ptrVars, refVars, reqs, calls)
	case *ParenExpr:
		collectUnsafeFromExpr(x.Inner, isWriteTarget, externC, ptrVars, refVars, reqs, calls)
	case *StructLitExpr:
		for _, fi := range x.Fields {
			collectUnsafeFromExpr(fi.Value, false, externC, ptrVars, refVars, reqs, calls)
		}
	case *ArrayLitExpr:
		for _, el := range x.Elems {
			collectUnsafeFromExpr(el, false, externC, ptrVars, refVars, reqs, calls)
		}
	case *IfExpr:
		collectUnsafeFromExpr(x.Cond, false, externC, ptrVars, refVars, reqs, calls)
		collectUnsafeFromBlock(x.Then, externC, ptrVars, refVars, reqs, calls)
		if x.Else != nil {
			collectUnsafeFromStmt(x.Else, externC, ptrVars, refVars, reqs, calls)
		}
	case *MatchExpr:
		collectUnsafeFromExpr(x.Scrutinee, false, externC, ptrVars, refVars, reqs, calls)
		for _, arm := range x.Arms {
			collectUnsafeFromExpr(arm.Guard, false, externC, ptrVars, refVars, reqs, calls)
			collectUnsafeFromBlock(arm.Block, externC, ptrVars, refVars, reqs, calls)
			collectUnsafeFromExpr(arm.Expr, false, externC, ptrVars, refVars, reqs, calls)
		}
	case *IntrinsicExpr:
		if x.Kind == "asm" {
			addReq(UnsafeASM, "KD4304", ir.CapCtl, "executes inline assembly intrinsic", x.Pos)
		}
		collectUnsafeFromExpr(x.Arg, false, externC, ptrVars, refVars, reqs, calls)
	}
}

func unsafeUsesSubsumes(have []UsesDecl, needPath string, needMode ir.CapMode) bool {
	for _, h := range have {
		if !ir.CapPrefixSubsumes(h.Path, needPath) {
			continue
		}
		// Bare `uses /unsafe` (no explicit mode) grants all four child capabilities.
		if strings.TrimSpace(h.Mode) == "" && h.Path == UnsafeRoot {
			return true
		}
		hm, ok := ir.ParseCapMode(h.Mode)
		if !ok {
			continue
		}
		if hm.Subsumes(needMode) {
			return true
		}
	}
	return false
}

func parseUnsafeUsesMode(raw string) (ir.CapMode, bool) {
	if strings.TrimSpace(raw) == "" {
		return ir.CapNone, false
	}
	return ir.ParseCapMode(raw)
}

func unsafeCodeForPath(path string) string {
	switch {
	case ir.CapPrefixSubsumes(UnsafeRaw, path):
		return "KD4301"
	case ir.CapPrefixSubsumes(UnsafeFFI, path):
		return "KD4302"
	case ir.CapPrefixSubsumes(UnsafeMMIO, path):
		return "KD4303"
	case ir.CapPrefixSubsumes(UnsafeASM, path):
		return "KD4304"
	default:
		return "KD4301"
	}
}

func sortedReqs(m map[string]unsafeReq) []unsafeReq {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]unsafeReq, len(keys))
	for i, k := range keys {
		out[i] = m[k]
	}
	return out
}

func hasSimpleAttr(attrs []Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}
