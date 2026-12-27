package check

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

func declHasAttr(d *DeclHIR, name string) bool {
	if d == nil {
		return false
	}
	for _, a := range d.Attrs {
		trim := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(a), "@"))
		if trim == name || strings.HasPrefix(trim, name+"(") {
			return true
		}
	}
	return false
}

func fixedArrayElemType(t string) string {
	t = strings.TrimSpace(t)
	if !strings.HasPrefix(t, "[") || strings.HasPrefix(t, "[]") {
		return ""
	}
	idx := strings.IndexByte(t, ']')
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(t[idx+1:])
}

func parseCheckIntLit(raw string) (uint64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if s == "" {
		return 0, false
	}
	base := 10
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		base = 16
		s = s[2:]
	} else if strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") {
		base = 2
		s = s[2:]
	}
	v, err := strconv.ParseUint(s, base, 64)
	return v, err == nil
}

func checkIntLitRange(emit func(string, int, int, string, string), line, col int, val uint64, neg bool, ty string) {
	if neg {
		switch ty {
		case "u8", "u16", "u32", "u64", "usize":
			if val > 0 {
				emit("KD2004", line, col, fmt.Sprintf("integer literal -%d underflows unsigned type %s", val, ty),
					"use a non-negative value or a signed integer type")
			}
			return
		}
		var maxAbs uint64
		switch ty {
		case "i8":
			maxAbs = 128
		case "i16":
			maxAbs = 32768
		case "i32":
			maxAbs = 0x80000000
		case "i64", "isize":
			maxAbs = 0x8000000000000000
		default:
			return
		}
		if val > maxAbs {
			emit("KD2004", line, col, fmt.Sprintf("integer literal -%d overflows type %s", val, ty),
				fmt.Sprintf("use a value in range -%d..=%d or a wider integer type", maxAbs, maxAbs-1))
		}
		return
	}
	var maxVal uint64
	switch ty {
	case "u8":
		maxVal = 255
	case "u16":
		maxVal = 65535
	case "u32":
		maxVal = 0xFFFFFFFF
	case "u64", "usize":
		return
	case "i8":
		maxVal = 127
	case "i16":
		maxVal = 32767
	case "i32":
		maxVal = 0x7FFFFFFF
	case "i64", "isize":
		maxVal = 0x7FFFFFFFFFFFFFFF
	default:
		return
	}
	if val > maxVal {
		emit("KD2004", line, col, fmt.Sprintf("integer literal %d overflows type %s", val, ty),
			fmt.Sprintf("use a value in range 0..=%d or a wider integer type", maxVal))
	}
}

func checkStmtsDiverges(stmts []*StmtHIR) bool {
	for _, s := range stmts {
		switch s.Kind {
		case StmtReturn, StmtFail, StmtBreak, StmtContinue:
			return true
		case StmtPar:
			if checkStmtsDiverges(s.Body) {
				return true
			}
		case StmtExpr:
			if s.Expr != nil && s.Expr.Kind == ExprIf && (len(s.Expr.Else) > 0 || s.Expr.Extra != nil) {
				thenDiv := checkStmtsDiverges(s.Expr.Then)
				elseDiv := checkStmtsDiverges(s.Expr.Else)
				if !elseDiv && s.Expr.Extra != nil && s.Expr.Extra.Kind == ExprIf {
					elseDiv = checkStmtsDiverges(s.Expr.Extra.Then) && checkStmtsDiverges(s.Expr.Extra.Else)
				}
				if thenDiv && elseDiv {
					return true
				}
			}
		}
	}
	return false
}

func checkParForRacesHIR(fs *StmtHIR, outer map[string]string, emit func(string, int, int, string, string)) {
	idxVar := fs.Name
	if fs.IndexName != "" {
		idxVar = fs.IndexName
	}
	local := map[string]bool{fs.Name: true}
	if fs.IndexName != "" {
		local[fs.IndexName] = true
	}
	var walk func(stmts []*StmtHIR)
	walk = func(stmts []*StmtHIR) {
		for _, s := range stmts {
			switch s.Kind {
			case StmtLet:
				local[s.Name] = true
			case StmtAssign:
				tgt := s.Target
				for tgt != nil && tgt.Kind == ExprField {
					tgt = tgt.Left
				}
				if tgt == nil {
					continue
				}
				if tgt.Kind == ExprIdent {
					if _, isOuter := outer[tgt.Name]; isOuter && !local[tgt.Name] {
						emit("KD3007", s.Line, s.Col,
							fmt.Sprintf("data race in `par for`: plain write to captured outer variable %q", tgt.Name),
							"use atomic.* or write to an index keyed by the loop variable")
					}
				} else if tgt.Kind == ExprIndex && tgt.Left != nil && tgt.Left.Kind == ExprIdent {
					if _, isOuter := outer[tgt.Left.Name]; isOuter && !local[tgt.Left.Name] {
						if tgt.Right == nil || tgt.Right.Kind != ExprIdent || tgt.Right.Name != idxVar {
							emit("KD3007", s.Line, s.Col,
								fmt.Sprintf("data race in `par for`: non-loop-keyed write to outer array %q", tgt.Left.Name),
								"index outer arrays strictly by loop index `"+idxVar+"` inside `par for`")
						}
					}
				}
			case StmtGuard, StmtWhile, StmtFor, StmtArena, StmtRfork, StmtDefer, StmtPar:
				walk(s.Body)
			case StmtAlt:
				for _, arm := range s.Body {
					walk(arm.Body)
				}
			case StmtExpr:
				if s.Expr != nil && s.Expr.Kind == ExprIf {
					walk(s.Expr.Then)
					walk(s.Expr.Else)
				}
			}
		}
	}
	walk(fs.Body)
}

func lookupBuiltinMethodReturn(recvTy, method, expected string) (string, bool) {
	if strings.HasPrefix(recvTy, "?") {
		switch method {
		case "is_some", "is_none":
			return "bool", true
		case "unwrap_or":
			return strings.TrimSpace(strings.TrimPrefix(recvTy, "?")), true
		}
	}
	if recvTy == "Arena" {
		switch method {
		case "alloc", "alloc_zeroed", "buf":
			if expected != "" && expected != "void" {
				return expected, true
			}
			return "[]mut u8", true
		case "remaining":
			return "usize", true
		}
	}
	if recvTy == "str" {
		switch method {
		case "bytes", "as_bytes":
			return "[]u8", true
		case "trim":
			return "str", true
		case "contains", "starts_with", "ends_with":
			return "bool", true
		case "len":
			return "usize", true
		}
	}
	if recvTy == "[]u8" || recvTy == "[]mut u8" {
		if method == "as_str" {
			return "str", true
		}
	}
	switch method {
	case "as_u64":
		return "u64", true
	case "as_i64":
		return "i64", true
	case "as_u32":
		return "u32", true
	case "as_i32":
		return "i32", true
	case "as_usize":
		return "usize", true
	case "as_f32":
		return "f32", true
	case "as_f64":
		return "f64", true
	case "as_bytes":
		return "[]u8", true
	}
	return "", false
}

func checkUnusedImportsFile(fi *FileIndex, src []byte) []FileDiag {
	if fi == nil || len(fi.Imports) == 0 {
		return nil
	}
	usedScopes := make(map[string]bool)
	usedIdents := make(map[string]bool)
	hasExternalRef := false

	localDecls := make(map[string]bool, len(fi.Decls))
	for _, d := range fi.Decls {
		localDecls[d.Name] = true
	}
	for _, d := range fi.Decls {
		for _, cr := range d.RawCalls {
			if cr.Scope != "" {
				for _, seg := range strings.Split(strings.ReplaceAll(cr.Scope, "::", "."), ".") {
					usedScopes[seg] = true
					usedIdents[seg] = true
				}
			} else if cr.Name != "" {
				usedIdents[cr.Name] = true
				if !localDecls[cr.Name] && !isBuiltinFunc(cr.Name) {
					hasExternalRef = true
				}
			}
		}
		for _, rt := range d.RawTypes {
			if idx := strings.IndexByte(rt, '.'); idx > 0 {
				usedScopes[rt[:idx]] = true
			} else if rt != "" {
				usedIdents[rt] = true
				if _, isPrim := ir.LookupPrimitive(rt); !isPrim && !localDecls[rt] && !isKnownCheckType(rt) {
					hasExternalRef = true
				}
			}
		}
		var scanExpr func(e *ExprHIR)
		var scanStmts func(stmts []*StmtHIR)
		scanExpr = func(e *ExprHIR) {
			if e == nil {
				return
			}
			switch e.Kind {
			case ExprIdent:
				usedIdents[e.Name] = true
			case ExprScopedIdent:
				if e.Scope != "" {
					for _, seg := range strings.Split(strings.ReplaceAll(e.Scope, "::", "."), ".") {
						usedScopes[seg] = true
						usedIdents[seg] = true
					}
				}
				usedIdents[e.Name] = true
			case ExprField:
				if ch, ok := exprDotChain(e.Left); ok {
					for _, seg := range strings.Split(ch, ".") {
						usedScopes[seg] = true
					}
				}
				scanExpr(e.Left)
			case ExprStructLit:
				if idx := strings.IndexByte(e.Name, '.'); idx > 0 {
					usedScopes[e.Name[:idx]] = true
				} else if e.Name != "" {
					usedIdents[e.Name] = true
					if !localDecls[e.Name] {
						hasExternalRef = true
					}
				}
				for _, f := range e.Fields {
					scanExpr(f.Value)
				}
			case ExprCall:
				if e.Scope != "" {
					for _, seg := range strings.Split(strings.ReplaceAll(e.Scope, "::", "."), ".") {
						usedScopes[seg] = true
					}
				}
				scanExpr(e.Left)
				for _, a := range e.Args {
					scanExpr(a)
				}
			case ExprMatch:
				scanExpr(e.Left)
				for _, arm := range e.Arms {
					if arm.Enum != "" {
						for _, seg := range strings.Split(strings.ReplaceAll(arm.Enum, "::", "."), ".") {
							usedScopes[seg] = true
						}
					}
					scanExpr(arm.Guard)
					scanStmts(arm.Body)
					scanExpr(arm.Value)
				}
			case ExprIf:
				scanExpr(e.Left)
				scanStmts(e.Then)
				scanExpr(e.Right)
				scanStmts(e.Else)
				scanExpr(e.Extra)
			default:
				scanExpr(e.Left)
				scanExpr(e.Right)
				scanExpr(e.Extra)
				for _, a := range e.Args {
					scanExpr(a)
				}
			}
		}
		scanStmts = func(stmts []*StmtHIR) {
			for _, s := range stmts {
				scanExpr(s.Target)
				scanExpr(s.Expr)
				scanStmts(s.Body)
				scanStmts(s.Else)
			}
		}
		scanExpr(d.ConstExpr)
		scanStmts(d.Body)
		scanExpr(d.TailExpr)
	}

	var out []FileDiag
	for _, imp := range fi.Imports {
		if imp.Alias == "_" {
			continue
		}
		emitUnused := func(msg, hint string) {
			dg := diag.Diagnostic{Code: "KD2050", Severity: diag.SeverityError, Line: imp.Line, Col: imp.Col, Message: msg, Hint: hint}
			out = append(out, FileDiag{File: fi.Path, Diag: dg, Rendered: diag.Render(src, dg)})
		}
		if imp.ExplicitAlias {
			if !usedScopes[imp.Alias] && !usedIdents[imp.Alias] {
				emitUnused(fmt.Sprintf("imported alias %q from %q is not used", imp.Alias, imp.Pkg),
					"remove the unused import or prefix it with `as _`")
			}
			continue
		}
		if len(imp.Items) > 0 {
			for _, item := range imp.Items {
				if !usedIdents[item] && !usedScopes[item] {
					emitUnused(fmt.Sprintf("imported symbol %q from %q is not used", item, imp.Pkg),
						"remove unused imported symbol `"+item+"`")
				}
			}
			continue
		}
		last := imp.Alias
		if last != "" && !usedScopes[last] && !usedIdents[last] && !hasExternalRef {
			emitUnused(fmt.Sprintf("imported package %q is not used", imp.Pkg),
				"remove the unused import or use `import "+imp.Pkg+" as _`")
		}
	}
	return out
}

func isTypeParamName(tps []string, name string) bool {
	for _, tp := range tps {
		if tp == name {
			return true
		}
	}
	return false
}

func isKnownCheckType(t string) bool {
	switch t {
	case "Arena", "Fid", "Idx", "Duration", "Bytes", "Money", "Self", "void", "bool", "str", "vec4f", "vec4i", "vec16u8", "mat4f":
		return true
	}
	return false
}
