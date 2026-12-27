package frontend

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// ContractCheck holds one parsed and typechecked @requires or @ensures condition.
type ContractCheck struct {
	Kind string // "requires" or "ensures"
	Raw  string // canonical condition expression text
	Pos  ir.Pos
	Expr Expr
}

// FnContracts holds all checked preconditions and postconditions attached to a function.
type FnContracts struct {
	Requires []ContractCheck
	Ensures  []ContractCheck
}

func formatContractAttrArg(arg AttrArg) (string, bool) {
	if arg.Key != "" {
		op := arg.Op
		val := arg.Value
		if arg.IsStr {
			val = strconv.Quote(val)
		}
		if strings.TrimSpace(val) == "" {
			return "", false
		}
		return arg.Key + " " + op + " " + val, true
	}
	raw := strings.TrimSpace(arg.Value)
	if raw == "" {
		return "", false
	}
	return raw, true
}

func parseContractExpr(filename, raw string) (Expr, error) {
	wrapped := "pkg __contract\nfunc __check() -> bool {\n    return (" + raw + ");\n}\n"
	file, _, err := Parse(filename, []byte(wrapped))
	if err != nil || file == nil || len(file.Funcs) == 0 || file.Funcs[0].Body == nil {
		return nil, fmt.Errorf("invalid contract expression %q", raw)
	}
	stmts := file.Funcs[0].Body.Stmts
	if len(stmts) != 1 {
		return nil, fmt.Errorf("contract expression %q must be a single boolean expression", raw)
	}
	rs, ok := stmts[0].(*ReturnStmt)
	if !ok || rs.Value == nil {
		return nil, fmt.Errorf("contract expression %q must be a single boolean expression", raw)
	}
	expr := rs.Value
	for {
		if pe, ok := expr.(*ParenExpr); ok && pe.Inner != nil {
			expr = pe.Inner
			continue
		}
		break
	}
	return expr, nil
}

// checkFnContracts parses and typechecks every @requires(...) and @ensures(...)
// attribute attached to fn, storing validated checks in c.cf.Contracts[fn.Name].
// Preconditions may reference function parameters (plus consts/globals);
// postconditions may additionally reference `result` (for non-void functions).
func (c *checker) checkFnContracts(fn *FnDecl, sig *FnSig) {
	if fn == nil || sig == nil {
		return
	}
	var fc FnContracts
	for _, attr := range fn.Attrs {
		if attr.Name != "requires" && attr.Name != "ensures" {
			continue
		}
		if len(attr.Args) == 0 {
			c.errf(attr.Pos, "KD2601", "provide a boolean condition such as @%s(n > 0) or @%s(\"n > 0 && n <= 10\")", attr.Name, attr.Name)
			continue
		}
		for _, arg := range attr.Args {
			raw, ok := formatContractAttrArg(arg)
			if !ok {
				c.errf(arg.Pos, "KD2601", "provide a non-empty boolean condition expression",
					"empty @%s contract condition on function %s", attr.Name, fn.Name)
				continue
			}
			expr, err := parseContractExpr(fn.Pos.File, raw)
			if err != nil {
				c.errf(arg.Pos, "KD2601", "use a valid boolean expression (quote compound expressions, e.g. @requires(\"a > 0 && b != 0\"))",
					"invalid @%s contract on function %s: %v", attr.Name, fn.Name, err)
				continue
			}

			allowResult := attr.Name == "ensures"
			if allowResult && sig.Ret.Kind == ir.TypeVoid && exprReferencesIdent(expr, "result") {
				c.errf(arg.Pos, "KD2601", "remove `result` from @ensures on void functions",
					"@ensures on void function %s cannot reference `result`", fn.Name)
				continue
			}
			if !allowResult && exprReferencesIdent(expr, "result") {
				c.errf(arg.Pos, "KD2601", "use `result` only inside @ensures(...)",
					"@requires on function %s cannot reference `result`", fn.Name)
				continue
			}

			// Build contract scope: params only (+ `result` for @ensures on non-void fns).
			sc := newScope(nil, 0, "")
			for _, p := range sig.Params {
				b := &varBinding{
					name:    p.RawName,
					ty:      p.Type,
					mutable: false,
					pos:     arg.Pos,
				}
				sc.vars[p.RawName] = b
				sc.order = append(sc.order, b)
			}
			if allowResult && sig.Ret.Kind != ir.TypeVoid {
				b := &varBinding{
					name:    "result",
					ty:      sig.Ret,
					mutable: false,
					pos:     arg.Pos,
				}
				sc.vars["result"] = b
				sc.order = append(sc.order, b)
			}

			if badName := firstUnboundContractIdent(expr, sc, c.cf); badName != "" {
				c.errf(arg.Pos, "KD2601", "reference only function parameters, constants, globals, or `result` (in @ensures)",
					"unknown identifier %q in @%s contract on function %s", badName, attr.Name, fn.Name)
				continue
			}

			// Typecheck in isolated checker so diagnostics anchor cleanly at arg.Pos.
			sub := &checker{
				cf:             c.cf,
				genericStructs: c.genericStructs,
				genericEnums:   c.genericEnums,
				genericAliases: c.genericAliases,
				genericFuncs:   c.genericFuncs,
				structMeta:     c.structMeta,
				enumMeta:       c.enumMeta,
				instantiating:  c.instantiating,
			}
			ctx := &fnCheckCtx{
				sig:          sig,
				scope:        sc,
				arenaNameMap: map[int]string{0: "contract"},
				callees:      make(map[string]bool),
			}
			condTy := sub.checkExpr(expr, ctx, ir.TyBool)
			if len(sub.diags) > 0 {
				for _, d := range sub.diags {
					code := d.Code
					if code == "" {
						code = "KD2601"
					}
					c.errf(arg.Pos, code, d.Hint, "invalid @%s contract on function %s: %s", attr.Name, fn.Name, d.Message)
				}
				continue
			}
			if condTy.Kind != ir.TypeBool {
				c.errf(arg.Pos, "KD2601", "contract conditions must evaluate to bool",
					"@%s contract on function %s must have type bool, got %s", attr.Name, fn.Name, condTy)
				continue
			}

			chk := ContractCheck{
				Kind: attr.Name,
				Raw:  raw,
				Pos:  arg.Pos,
				Expr: expr,
			}
			if attr.Name == "requires" {
				fc.Requires = append(fc.Requires, chk)
			} else {
				fc.Ensures = append(fc.Ensures, chk)
			}
		}
	}
	if len(fc.Requires) > 0 || len(fc.Ensures) > 0 {
		if c.cf.Contracts == nil {
			c.cf.Contracts = make(map[string]*FnContracts)
		}
		c.cf.Contracts[fn.Name] = &fc
	}
}

func exprReferencesIdent(e Expr, name string) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *IdentExpr:
		return x.Name == name
	case *ParenExpr:
		return exprReferencesIdent(x.Inner, name)
	case *UnaryExpr:
		return exprReferencesIdent(x.Operand, name)
	case *BinaryExpr:
		return exprReferencesIdent(x.Left, name) || exprReferencesIdent(x.Right, name)
	case *CastExpr:
		return exprReferencesIdent(x.Value, name)
	case *FieldExpr:
		return exprReferencesIdent(x.Target, name)
	case *IndexExpr:
		return exprReferencesIdent(x.Target, name) || exprReferencesIdent(x.Index, name)
	case *CallExpr:
		if exprReferencesIdent(x.Callee, name) {
			return true
		}
		for _, a := range x.Args {
			if exprReferencesIdent(a, name) {
				return true
			}
		}
	}
	return false
}

func firstUnboundContractIdent(e Expr, sc *scope, cf *CheckedFile) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *IdentExpr:
		if sc.lookup(x.Name) != nil {
			return ""
		}
		if _, ok := cf.Consts[x.Name]; ok {
			return ""
		}
		if _, ok := cf.Globals[x.Name]; ok {
			return ""
		}
		if _, ok := cf.FnSigs[x.Name]; ok {
			return ""
		}
		return x.Name
	case *ParenExpr:
		return firstUnboundContractIdent(x.Inner, sc, cf)
	case *UnaryExpr:
		return firstUnboundContractIdent(x.Operand, sc, cf)
	case *BinaryExpr:
		if bad := firstUnboundContractIdent(x.Left, sc, cf); bad != "" {
			return bad
		}
		return firstUnboundContractIdent(x.Right, sc, cf)
	case *CastExpr:
		return firstUnboundContractIdent(x.Value, sc, cf)
	case *FieldExpr:
		return firstUnboundContractIdent(x.Target, sc, cf)
	case *IndexExpr:
		if bad := firstUnboundContractIdent(x.Target, sc, cf); bad != "" {
			return bad
		}
		return firstUnboundContractIdent(x.Index, sc, cf)
	case *CallExpr:
		if id, ok := x.Callee.(*IdentExpr); ok {
			if isContractBuiltinCall(id.Name) {
				for _, a := range x.Args {
					if bad := firstUnboundContractIdent(a, sc, cf); bad != "" {
						return bad
					}
				}
				return ""
			}
		}
		if fe, ok := x.Callee.(*FieldExpr); ok {
			if bad := firstUnboundContractIdent(fe.Target, sc, cf); bad != "" {
				return bad
			}
			for _, a := range x.Args {
				if bad := firstUnboundContractIdent(a, sc, cf); bad != "" {
					return bad
				}
			}
			return ""
		}
		if _, ok := x.Callee.(*ScopedIdentExpr); ok {
			for _, a := range x.Args {
				if bad := firstUnboundContractIdent(a, sc, cf); bad != "" {
					return bad
				}
			}
			return ""
		}
		if bad := firstUnboundContractIdent(x.Callee, sc, cf); bad != "" {
			return bad
		}
		for _, a := range x.Args {
			if bad := firstUnboundContractIdent(a, sc, cf); bad != "" {
				return bad
			}
		}
	}
	return ""
}

func isContractBuiltinCall(name string) bool {
	switch name {
	case "money_mul_bps", "sizeof", "vec4f", "vec4i", "vec16u8", "some",
		"exp", "log", "sin", "cos", "sqrt", "relu", "tanh", "sigmoid", "abs", "min", "max":
		return true
	default:
		return false
	}
}

func (l *lowerer) emitContractAsserts(fc *fnLowerCtx, checks []ContractCheck) []ir.Stmt {
	if len(checks) == 0 {
		return nil
	}
	out := make([]ir.Stmt, 0, len(checks))
	for _, chk := range checks {
		cond := l.lowerExpr(fc, chk.Expr)
		out = append(out, &ir.Eval{
			Pos: chk.Pos,
			Expr: &ir.Call{
				FuncName: "assert",
				Args:     []ir.Expr{cond},
				Ty:       ir.TyVoid,
			},
		})
	}
	return out
}

// lowerReturnWithEnsures lowers a return statement, preserving the exact return
// value inside a temporary local when @ensures postconditions are present.
func (l *lowerer) lowerReturnWithEnsures(fc *fnLowerCtx, pos ir.Pos, val ir.Expr) []ir.Stmt {
	if len(fc.ensures) == 0 {
		return []ir.Stmt{&ir.Return{Pos: pos, Val: val}}
	}
	if fc.fn.Ret.Kind == ir.TypeVoid || val == nil {
		stmts := l.emitContractAsserts(fc, fc.ensures)
		return append(stmts, &ir.Return{Pos: pos})
	}
	resID := fc.allocLocal("__contract_result", fc.fn.Ret, false)
	stmts := []ir.Stmt{&ir.LocalSet{Pos: pos, LocalID: resID, Val: val}}
	fc.pushScope()
	fc.scopes[len(fc.scopes)-1]["result"] = resID
	stmts = append(stmts, l.emitContractAsserts(fc, fc.ensures)...)
	fc.popScope()
	stmts = append(stmts, &ir.Return{Pos: pos, Val: &ir.LocalGet{LocalID: resID, Ty: fc.fn.Ret}})
	return stmts
}
