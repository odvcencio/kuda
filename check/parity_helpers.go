package check

import (
	"fmt"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/frontend"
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
	lo, hi, _, ok := frontend.ParseIntLiteral128(strings.TrimSpace(raw))
	return lo, ok && hi == 0
}

func parseCheckIntLit128(raw string) (lo, hi uint64, suffix string, ok bool) {
	return frontend.ParseIntLiteral128(strings.TrimSpace(raw))
}

func checkIntLitRange(emit func(string, int, int, string, string), line, col int, val uint64, neg bool, ty string) {
	checkIntLitRange128(emit, line, col, val, 0, neg, ty)
}

func checkIntLitRange128(emit func(string, int, int, string, string), line, col int, lo, hi uint64, neg bool, ty string) {
	code := "KD2004"
	if ty == "i128" || ty == "u128" || hi != 0 {
		code = "KD2401"
	}
	if neg {
		switch ty {
		case "u8", "u16", "u32", "u64", "u128", "usize":
			if lo != 0 || hi != 0 {
				emit(code, line, col, fmt.Sprintf("integer literal -%s underflows unsigned type %s", ir.Uint128{Lo: lo, Hi: hi}.FormatUint128(), ty),
					"use a non-negative value or a signed integer type")
			}
			return
		}
		var maxAbs ir.Uint128
		switch ty {
		case "i8":
			maxAbs = ir.Uint128{Lo: 128}
		case "i16":
			maxAbs = ir.Uint128{Lo: 32768}
		case "i32":
			maxAbs = ir.Uint128{Lo: 0x80000000}
		case "i64", "isize":
			maxAbs = ir.Uint128{Lo: 0x8000000000000000}
		case "i128":
			maxAbs = ir.MinInt128
		default:
			return
		}
		if (ir.Uint128{Lo: lo, Hi: hi}).CmpU(maxAbs) > 0 {
			emit(code, line, col, fmt.Sprintf("integer literal -%s overflows type %s", ir.Uint128{Lo: lo, Hi: hi}.FormatUint128(), ty),
				fmt.Sprintf("use a value in range -%s..=%s or a wider integer type", maxAbs.FormatUint128(), maxAbs.Sub(ir.Uint128{Lo: 1}).FormatUint128()))
		}
		return
	}
	var maxVal ir.Uint128
	switch ty {
	case "u8":
		maxVal = ir.Uint128{Lo: 255}
	case "u16":
		maxVal = ir.Uint128{Lo: 65535}
	case "u32":
		maxVal = ir.Uint128{Lo: 0xFFFFFFFF}
	case "u64", "usize":
		maxVal = ir.Uint128{Lo: ^uint64(0)}
	case "u128":
		return
	case "i8":
		maxVal = ir.Uint128{Lo: 127}
	case "i16":
		maxVal = ir.Uint128{Lo: 32767}
	case "i32":
		maxVal = ir.Uint128{Lo: 0x7FFFFFFF}
	case "i64", "isize":
		maxVal = ir.Uint128{Lo: 0x7FFFFFFFFFFFFFFF}
	case "i128":
		maxVal = ir.MaxInt128
	default:
		return
	}
	if (ir.Uint128{Lo: lo, Hi: hi}).CmpU(maxVal) > 0 {
		emit(code, line, col, fmt.Sprintf("integer literal %s overflows type %s", ir.Uint128{Lo: lo, Hi: hi}.FormatUint128(), ty),
			fmt.Sprintf("use a value in range 0..=%s or a wider integer type", maxVal.FormatUint128()))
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
	if recvTy == "Bench" {
		switch method {
		case "ResetTimer", "StartTimer", "StopTimer", "Consume":
			return "void", true
		}
	}
	if strings.HasPrefix(recvTy, "Grant<") {
		switch method {
		case "delegate":
			if expected != "" && expected != "void" {
				return expected, true
			}
			return "!" + recvTy, true
		case "revoke", "clunk":
			return "void", true
		}
	}
	if strings.HasPrefix(recvTy, "[]") || fixedArrayElemType(recvTy) != "" {
		elem := fixedArrayElemType(recvTy)
		if elem == "" {
			elem = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(recvTy, "[]mut "), "[]"))
		}
		if method == "iter" {
			return "Iter<" + elem + ">", true
		}
		if method == "as_str" && (elem == "u8") {
			return "str", true
		}
	}
	if strings.HasPrefix(recvTy, "Iter<") {
		base, args := splitGenericType(recvTy)
		if base == "Iter" && len(args) == 1 {
			elem := args[0]
			switch method {
			case "map":
				return "Iter<any>", true
			case "filter", "take", "skip", "chunks", "windows":
				return "Iter<" + elem + ">", true
			case "enumerate":
				return "Iter<(usize, " + elem + ")>", true
			case "zip":
				return "Iter<(" + elem + ", any)>", true
			case "sum":
				return elem, true
			case "count":
				return "usize", true
			case "fold", "reduce":
				if expected != "" && expected != "void" {
					return expected, true
				}
				return elem, true
			case "any", "all":
				return "bool", true
			case "find":
				return "?" + elem, true
			}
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
	case "Arena", "Fid", "Idx", "Duration", "Bytes", "Money", "Self", "void", "bool", "str", "vec4f", "vec4i", "vec16u8", "mat4f", "Vec", "Mask", "Grant", "Bench", "Iter":
		return true
	}
	return false
}

func canonicalSIMDVec(t string) string {
	switch strings.TrimSpace(t) {
	case "vec4f", "Vec<f32, 4>", "Vec<f32,4>":
		return "Vec<f32, 4>"
	case "vec4i", "Vec<i32, 4>", "Vec<i32,4>":
		return "Vec<i32, 4>"
	case "vec16u8", "Vec<u8, 16>", "Vec<u8,16>":
		return "Vec<u8, 16>"
	default:
		return strings.TrimSpace(t)
	}
}

func isSIMDVecCompat(a, b string) bool {
	ca, cb := canonicalSIMDVec(a), canonicalSIMDVec(b)
	return ca == cb && strings.HasPrefix(ca, "Vec<")
}
