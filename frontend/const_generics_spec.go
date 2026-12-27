package frontend

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

func genericArityKey(name string, arity int) string {
	return name + "#" + strconv.Itoa(arity)
}

func (c *checker) lookupGenericStruct(name string, arity int) *StructDecl {
	if c.genericStructOverloads != nil {
		if sd := c.genericStructOverloads[genericArityKey(name, arity)]; sd != nil {
			return sd
		}
	}
	return c.genericStructs[name]
}

// maxConstSpecializations limits distinct const-generic function specializations
// per compilation unit (Blueprint 3B step 9).
const maxConstSpecializations = 256

// resolvedGenericArg carries either a concrete type argument or a validated
// compile-time integer constant argument across generic instantiation.
type resolvedGenericArg struct {
	isConst  bool
	ty       ir.Type // concrete type when !isConst; declared const int type when isConst
	constVal int64   // evaluated integer value when isConst
	pos      ir.Pos
}

func hasConstParams(specs []TypeParam) bool {
	for _, sp := range specs {
		if sp.IsConst {
			return true
		}
	}
	return false
}

func hasAnyConstArg(args []resolvedGenericArg) bool {
	for _, a := range args {
		if a.isConst {
			return true
		}
	}
	return false
}

func typeArgsFromResolved(args []resolvedGenericArg) []ir.Type {
	out := make([]ir.Type, len(args))
	for i, a := range args {
		out[i] = a.ty
	}
	return out
}

func resolvedFromTypes(args []ir.Type, pos ir.Pos) []resolvedGenericArg {
	out := make([]resolvedGenericArg, len(args))
	for i, t := range args {
		out[i] = resolvedGenericArg{ty: t, pos: pos}
	}
	return out
}

// mangleGenericArgs produces a deterministic, C-identifier-safe mangled name.
// When no argument is a const integer, it matches mangleGenericName exactly.
func mangleGenericArgs(base string, args []resolvedGenericArg) string {
	if !hasAnyConstArg(args) {
		return mangleGenericName(base, typeArgsFromResolved(args))
	}
	parts := make([]string, len(args))
	for i, a := range args {
		if a.isConst {
			if a.constVal < 0 {
				parts[i] = "neg" + strconv.FormatUint(uint64(-a.constVal), 10)
			} else {
				parts[i] = strconv.FormatInt(a.constVal, 10)
			}
		} else {
			parts[i] = mangleType(a.ty)
		}
	}
	return sanitizeIdent(base) + "__" + strings.Join(parts, "__")
}

// buildSpecialization creates an ir.Specialization record for a monomorphized
// struct, enum, or function.
func buildSpecialization(base string, args []resolvedGenericArg, specs []TypeParam) *ir.Specialization {
	if len(args) == 0 {
		return nil
	}
	spec := &ir.Specialization{Origin: base}
	for i, a := range args {
		if a.isConst {
			name := ""
			if i < len(specs) {
				name = specs[i].Name
			}
			var hi uint64
			if a.constVal < 0 && a.ty.IsSigned() {
				hi = math.MaxUint64
			}
			spec.Consts = append(spec.Consts, ir.ConstArg{
				Name: name,
				Ty:   a.ty.Kind,
				Bits: ir.Uint128{Lo: uint64(a.constVal), Hi: hi},
			})
		} else {
			spec.Types = append(spec.Types, a.ty)
		}
	}
	return spec
}

func checkConstSpecLimit(count int, name string, pos ir.Pos, diags *[]diag.Diagnostic) bool {
	if count >= maxConstSpecializations {
		*diags = append(*diags, makeTraitDiag(
			pos,
			"KD2504",
			fmt.Sprintf("const-generic function specialization count exceeds %d for %.96s", maxConstSpecializations, name),
			"reduce the number of distinct const-generic function instantiations in this compilation unit",
		))
		return false
	}
	return true
}

func dimExprUsesScope(e Expr, scope map[string]TypeParam) bool {
	if e == nil || len(scope) == 0 {
		return false
	}
	switch x := e.(type) {
	case *IdentExpr:
		_, ok := scope[x.Name]
		return ok
	case *ParenExpr:
		return dimExprUsesScope(x.Inner, scope)
	case *UnaryExpr:
		return dimExprUsesScope(x.Operand, scope)
	case *BinaryExpr:
		return dimExprUsesScope(x.Left, scope) || dimExprUsesScope(x.Right, scope)
	default:
		return false
	}
}

func evalDimExprChecked(e Expr, consts map[string]int64, depth int) (int64, string, string) {
	if e == nil || depth > maxConstEvalDepth {
		return 0, "KD2901", "invalid or overly nested const dimension expression"
	}
	switch x := e.(type) {
	case *IntLitExpr:
		if x.Val > math.MaxInt64 {
			return 0, "KD2902", fmt.Sprintf("integer literal %s overflows signed 64-bit const range", x.Raw)
		}
		return int64(x.Val), "", ""
	case *IdentExpr:
		if v, ok := consts[x.Name]; ok {
			return v, "", ""
		}
		return 0, "KD2901", fmt.Sprintf("unknown const identifier %q", x.Name)
	case *ParenExpr:
		return evalDimExprChecked(x.Inner, consts, depth+1)
	case *UnaryExpr:
		v, code, msg := evalDimExprChecked(x.Operand, consts, depth+1)
		if code != "" {
			return 0, code, msg
		}
		switch x.Op {
		case "-":
			if v == math.MinInt64 {
				return 0, "KD2902", "const unary negation overflow on i64 min"
			}
			return -v, "", ""
		case "+":
			return v, "", ""
		default:
			return 0, "KD2901", fmt.Sprintf("unsupported const unary operator %q", x.Op)
		}
	case *BinaryExpr:
		l, lc, lm := evalDimExprChecked(x.Left, consts, depth+1)
		if lc != "" {
			return 0, lc, lm
		}
		r, rc, rm := evalDimExprChecked(x.Right, consts, depth+1)
		if rc != "" {
			return 0, rc, rm
		}
		return evalCheckedIntOp(x.Op, l, r)
	default:
		return 0, "KD2901", "expression is not a compile-time integer constant"
	}
}

func (c *checker) constIntMap() map[string]int64 {
	m := make(map[string]int64, len(c.cf.Consts)+len(c.constParamEnv))
	for name, cd := range c.cf.Consts {
		if cd != nil && cd.Type.IsInteger() && !cd.Type.IsUnit() {
			m[name] = cd.ValI64
		}
	}
	for name, v := range c.constParamEnv {
		m[name] = v
	}
	return m
}

func (c *checker) evalConstDimExpr(e Expr, pos ir.Pos) (uint32, bool) {
	val, code, msg := evalDimExprChecked(e, c.constIntMap(), 0)
	if code != "" {
		hint := "Use a compile-time integer constant expression."
		if code == "KD2902" {
			hint = "Fix the constant dimension expression to avoid overflow or division by zero."
		}
		c.errf(pos, code, hint, "%s", msg)
		return 0, false
	}
	if val <= 0 || val > math.MaxUint32 {
		c.errf(pos, "KD2902", "specify a dimension in 1..4294967295",
			"array length %d out of valid range (1..%d)", val, uint64(math.MaxUint32))
		return 0, false
	}
	return uint32(val), true
}

func fitsConstIRType(v int64, ty ir.Type) bool {
	switch ty.EffectiveKind() {
	case ir.TypeU8:
		return v >= 0 && v <= math.MaxUint8
	case ir.TypeU16:
		return v >= 0 && v <= math.MaxUint16
	case ir.TypeU32:
		return v >= 0 && v <= math.MaxUint32
	case ir.TypeU64, ir.TypeUsize:
		return v >= 0
	case ir.TypeI8:
		return v >= math.MinInt8 && v <= math.MaxInt8
	case ir.TypeI16:
		return v >= math.MinInt16 && v <= math.MaxInt16
	case ir.TypeI32:
		return v >= math.MinInt32 && v <= math.MaxInt32
	default:
		return true
	}
}

func (c *checker) resolveGenericArgs(rawArgs []*TypeRef, specs []TypeParam, names []string, pos ir.Pos) ([]resolvedGenericArg, bool) {
	want := len(names)
	if len(specs) > want {
		want = len(specs)
	}
	if len(rawArgs) != want {
		code := "KD2501"
		if hasConstParams(specs) {
			code = "KD2501"
		}
		c.errf(pos, code, "", "generic type expects %d argument(s), got %d", want, len(rawArgs))
		return nil, false
	}
	consts := c.constIntMap()
	out := make([]resolvedGenericArg, len(rawArgs))
	okAll := true
	for i, a := range rawArgs {
		if i < len(specs) && specs[i].IsConst {
			ct := ir.TyUsize
			if specs[i].ConstType != nil {
				ct = c.resolveType(specs[i].ConstType)
			}
			val, code, msg := evalConstTypeArg(a, consts)
			if code != "" {
				c.errf(a.Pos, code, "Supply a compile-time integer constant for this const generic parameter.", "%s", msg)
				okAll = false
				continue
			}
			if !fitsConstIRType(val, ct) {
				c.errf(a.Pos, "KD2902", "Keep const generic values within the declared integer bounds.",
					"const generic argument %s=%d out of range for %s", specs[i].Name, val, ct)
				okAll = false
				continue
			}
			out[i] = resolvedGenericArg{isConst: true, ty: ct, constVal: val, pos: a.Pos}
		} else {
			if a.Kind == "const_int" {
				c.errf(a.Pos, "KD2901", "Pass a type argument for non-const generic parameters.",
					"expected type argument, got const integer %s", a.Name)
				okAll = false
				continue
			}
			out[i] = resolvedGenericArg{ty: c.resolveType(a), pos: a.Pos}
		}
	}
	return out, okAll
}

func evalConstTypeArg(arg *TypeRef, consts map[string]int64) (int64, string, string) {
	if arg == nil {
		return 0, "KD2901", "missing const generic argument"
	}
	if arg.Kind == "const_int" {
		if arg.ConstExpr != nil {
			return evalDimExprChecked(arg.ConstExpr, consts, 0)
		}
		if arg.ConstVal > math.MaxInt64 {
			return 0, "KD2902", fmt.Sprintf("const integer literal %s overflows i64", arg.Name)
		}
		return int64(arg.ConstVal), "", ""
	}
	if arg.Kind == "named" || arg.Kind == "prim" {
		if v, ok := consts[arg.Name]; ok {
			return v, "", ""
		}
		if strings.ContainsAny(arg.Name, "+-*/%") {
			cg := &constGenericChecker{env: &ConstGenericEnv{Consts: consts}}
			return cg.evalConstStringStrict(arg.Name, nil)
		}
		return 0, "KD2901", fmt.Sprintf("expected integer const for generic argument, got %q", arg.Name)
	}
	return 0, "KD2901", fmt.Sprintf("expected integer const for generic argument, got %s", arg.String())
}

// evalConstAttrRequires evaluates const-only `@requires(N >= 1)` attributes during
// specialization. True predicates are erased; false predicates emit KD2906.
func evalConstAttrRequires(attrs []Attr, constEnv map[string]int64, pos ir.Pos) ([]Attr, []diag.Diagnostic) {
	if len(attrs) == 0 || len(constEnv) == 0 {
		return attrs, nil
	}
	cg := &constGenericChecker{env: &ConstGenericEnv{Consts: constEnv}}
	var kept []Attr
	var diags []diag.Diagnostic
	for _, a := range attrs {
		if a.Name != "requires" || len(a.Args) == 0 {
			kept = append(kept, a)
			continue
		}
		allConst := true
		failed := false
		for _, arg := range a.Args {
			if arg.Key == "" || arg.Op == "" {
				allConst = false
				break
			}
			lv, lcode, _ := cg.evalConstStringStrict(arg.Key, nil)
			if lcode != "" {
				allConst = false
				break
			}
			rv, rcode, _ := cg.evalConstStringStrict(arg.Value, nil)
			if rcode != "" {
				allConst = false
				break
			}
			var ok bool
			switch arg.Op {
			case "==":
				ok = lv == rv
			case "!=":
				ok = lv != rv
			case "<":
				ok = lv < rv
			case "<=":
				ok = lv <= rv
			case ">":
				ok = lv > rv
			case ">=":
				ok = lv >= rv
			default:
				allConst = false
			}
			if !allConst {
				break
			}
			if !ok {
				failed = true
				at := pos
				if arg.Pos.Line > 0 {
					at = arg.Pos
				}
				diags = append(diags, makeTraitDiag(
					at,
					"KD2906",
					fmt.Sprintf("const parameter bound failed: @requires(%s %s %s) evaluated to false (%d %s %d)",
						arg.Key, arg.Op, arg.Value, lv, arg.Op, rv),
					"supply const generic arguments that satisfy the @requires constraint",
				))
			}
		}
		if allConst && !failed {
			// Proven compile-time predicate: erase before lowering.
			continue
		}
		kept = append(kept, a)
	}
	return kept, diags
}

func isLayoutOverflowErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "32-bit layout") || strings.Contains(msg, "exceeds") || strings.Contains(msg, "cannot compute layout")
}

func substConstExpr(e Expr, constSubst map[string]int64, shadowed map[string]bool) Expr {
	if e == nil || len(constSubst) == 0 {
		return e
	}
	switch x := e.(type) {
	case *IdentExpr:
		if shadowed[x.Name] {
			return x
		}
		if v, ok := constSubst[x.Name]; ok {
			return intExprFromConst(v, x.Pos)
		}
		return x
	default:
		return e
	}
}

func intExprFromConst(v int64, pos ir.Pos) Expr {
	if v < 0 {
		mag := uint64(-v)
		raw := strconv.FormatUint(mag, 10)
		return &UnaryExpr{Pos: pos, Op: "-", Operand: &IntLitExpr{Pos: pos, Raw: raw, Val: mag}}
	}
	raw := strconv.FormatInt(v, 10)
	return &IntLitExpr{Pos: pos, Raw: raw, Val: uint64(v)}
}

func cloneDimExprSubst(e Expr, constSubst map[string]int64) Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *IdentExpr:
		if v, ok := constSubst[x.Name]; ok {
			return intExprFromConst(v, x.Pos)
		}
		cp := *x
		return &cp
	case *IntLitExpr:
		cp := *x
		return &cp
	case *ParenExpr:
		return &ParenExpr{Pos: x.Pos, Inner: cloneDimExprSubst(x.Inner, constSubst)}
	case *UnaryExpr:
		return &UnaryExpr{Pos: x.Pos, Op: x.Op, Operand: cloneDimExprSubst(x.Operand, constSubst)}
	case *BinaryExpr:
		return &BinaryExpr{
			Pos:   x.Pos,
			Op:    x.Op,
			Left:  cloneDimExprSubst(x.Left, constSubst),
			Right: cloneDimExprSubst(x.Right, constSubst),
		}
	default:
		return cloneExprSubst(e, nil)
	}
}

func cloneShadowMap(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func markShadow(m map[string]bool, name string) map[string]bool {
	if name == "" {
		return m
	}
	if m == nil {
		m = make(map[string]bool, 4)
	}
	m[name] = true
	return m
}
