package frontend

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// Rat is a reduced rational exponent (Num / Den, Den > 0).
type Rat struct {
	Num int64
	Den int64
}

func makeRat(num, den int64) Rat {
	if num == 0 {
		return Rat{Num: 0, Den: 1}
	}
	if den < 0 {
		num, den = -num, -den
	}
	g := ratGCD(absI64(num), den)
	return Rat{Num: num / g, Den: den / g}
}

func ratAdd(a, b Rat) Rat {
	return makeRat(a.Num*b.Den+b.Num*a.Den, a.Den*b.Den)
}

func ratSub(a, b Rat) Rat {
	return makeRat(a.Num*b.Den-b.Num*a.Den, a.Den*b.Den)
}

func ratMul(a, b Rat) Rat {
	return makeRat(a.Num*b.Num, a.Den*b.Den)
}

func ratGCD(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	if a == 0 {
		return 1
	}
	return a
}

func absI64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// UnitDim maps base unit symbols (e.g. "m", "s", "kg", "USD", "EUR", "bps") to
// non-zero reduced rational exponents. An empty map denotes dimensionless scalars.
type UnitDim map[string]Rat

// IsDimensionless reports whether d has zero unit exponents.
func (d UnitDim) IsDimensionless() bool { return len(d) == 0 }

// Equal reports exact structural dimensional equality.
func (d UnitDim) Equal(o UnitDim) bool {
	if len(d) != len(o) {
		return false
	}
	for k, v := range d {
		if ov, ok := o[k]; !ok || v != ov {
			return false
		}
	}
	return true
}

// Mul returns the product dimension (adding exponents).
func (d UnitDim) Mul(o UnitDim) UnitDim {
	out := make(UnitDim, len(d)+len(o))
	for k, v := range d {
		if v.Num != 0 {
			out[k] = v
		}
	}
	for k, v := range o {
		sum := ratAdd(kOrZero(k, out), v)
		if sum.Num == 0 {
			delete(out, k)
		} else {
			out[k] = sum
		}
	}
	return out
}

func kOrZero(k string, m UnitDim) Rat {
	if r, ok := m[k]; ok {
		return r
	}
	return Rat{Num: 0, Den: 1}
}

// Div returns the quotient dimension (subtracting exponents).
func (d UnitDim) Div(o UnitDim) UnitDim {
	out := make(UnitDim, len(d)+len(o))
	for k, v := range d {
		if v.Num != 0 {
			out[k] = v
		}
	}
	for k, v := range o {
		diff := ratSub(kOrZero(k, out), v)
		if diff.Num == 0 {
			delete(out, k)
		} else {
			out[k] = diff
		}
	}
	return out
}

// Pow raises d to rational exponent p.
func (d UnitDim) Pow(p Rat) UnitDim {
	out := make(UnitDim, len(d))
	if p.Num == 0 {
		return out
	}
	for k, v := range d {
		nv := ratMul(v, p)
		if nv.Num != 0 {
			out[k] = nv
		}
	}
	return out
}

// Sqrt returns d^(1/2) when every unit exponent has an even numerator.
func (d UnitDim) Sqrt() (UnitDim, bool) {
	out := make(UnitDim, len(d))
	for k, v := range d {
		if v.Num%2 != 0 {
			return nil, false
		}
		nv := makeRat(v.Num/2, v.Den)
		if nv.Num != 0 {
			out[k] = nv
		}
	}
	return out, true
}

// String renders d canonically, e.g. "m^1*s^-1", "kg^1*m^1*s^-2", or "USD^1".
func (d UnitDim) String() string {
	if len(d) == 0 {
		return ""
	}
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		r := d[k]
		if r.Den == 1 {
			parts[i] = fmt.Sprintf("%s^%d", k, r.Num)
		} else {
			parts[i] = fmt.Sprintf("%s^(%d/%d)", k, r.Num, r.Den)
		}
	}
	return strings.Join(parts, "*")
}

// StampIRType attaches d's canonical dimension string onto a copy of base with
// zero runtime representation change.
func StampIRType(base ir.Type, d UnitDim) ir.Type {
	base.UnitDim = d.String()
	return base
}

// ParseUnitDim parses `@unit(...)` dimension expressions such as `m/s`,
// `kg*m/s^2`, `USD`, `bps`, `1`, or `m^(1/2)`.
func ParseUnitDim(spec string) (UnitDim, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "1" || spec == "dimensionless" {
		return UnitDim{}, nil
	}
	p := &unitParser{toks: tokenizeUnit(spec)}
	d, err := p.parseProduct()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) {
		return nil, fmt.Errorf("unexpected token %q in @unit(%s)", p.toks[p.pos], spec)
	}
	return d, nil
}

func tokenizeUnit(s string) []string {
	var out []string
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch == ' ' || ch == '\t' {
			i++
			continue
		}
		if strings.ContainsRune("*/^()", rune(ch)) {
			out = append(out, string(ch))
			i++
			continue
		}
		j := i
		for j < len(s) && !strings.ContainsRune(" \t*/^()", rune(s[j])) {
			j++
		}
		out = append(out, s[i:j])
		i = j
	}
	return out
}

type unitParser struct {
	toks []string
	pos  int
}

func (p *unitParser) parseProduct() (UnitDim, error) {
	acc, err := p.parsePower()
	if err != nil {
		return nil, err
	}
	for p.pos < len(p.toks) && (p.toks[p.pos] == "*" || p.toks[p.pos] == "/") {
		op := p.toks[p.pos]
		p.pos++
		rhs, err := p.parsePower()
		if err != nil {
			return nil, err
		}
		if op == "*" {
			acc = acc.Mul(rhs)
		} else {
			acc = acc.Div(rhs)
		}
	}
	return acc, nil
}

func (p *unitParser) parsePower() (UnitDim, error) {
	base, err := p.parseAtom()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) && p.toks[p.pos] == "^" {
		p.pos++
		exp, err := p.parseRat()
		if err != nil {
			return nil, err
		}
		return base.Pow(exp), nil
	}
	return base, nil
}

func (p *unitParser) parseAtom() (UnitDim, error) {
	if p.pos >= len(p.toks) {
		return nil, fmt.Errorf("unexpected end of unit expression")
	}
	tok := p.toks[p.pos]
	if tok == "(" {
		p.pos++
		d, err := p.parseProduct()
		if err != nil {
			return nil, err
		}
		if p.pos >= len(p.toks) || p.toks[p.pos] != ")" {
			return nil, fmt.Errorf("unclosed '(' in unit expression")
		}
		p.pos++
		return d, nil
	}
	p.pos++
	if tok == "1" {
		return UnitDim{}, nil
	}
	return UnitDim{tok: {Num: 1, Den: 1}}, nil
}

func (p *unitParser) parseRat() (Rat, error) {
	if p.pos >= len(p.toks) {
		return Rat{}, fmt.Errorf("missing exponent after '^'")
	}
	if p.toks[p.pos] == "(" {
		p.pos++
		num, err := p.parseSignedInt()
		if err != nil {
			return Rat{}, err
		}
		den := int64(1)
		if p.pos < len(p.toks) && p.toks[p.pos] == "/" {
			p.pos++
			den, err = p.parseSignedInt()
			if err != nil || den == 0 {
				return Rat{}, fmt.Errorf("invalid rational denominator")
			}
		}
		if p.pos >= len(p.toks) || p.toks[p.pos] != ")" {
			return Rat{}, fmt.Errorf("unclosed '(' in exponent")
		}
		p.pos++
		return makeRat(num, den), nil
	}
	num, err := p.parseSignedInt()
	if err != nil {
		return Rat{}, err
	}
	return makeRat(num, 1), nil
}

func (p *unitParser) parseSignedInt() (int64, error) {
	if p.pos >= len(p.toks) {
		return 0, fmt.Errorf("expected integer exponent")
	}
	tok := p.toks[p.pos]
	p.pos++
	v, err := strconv.ParseInt(tok, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid exponent %q", tok)
	}
	return v, nil
}

// UnitEnv stores inferred and declared `@unit` dimensions for a file.
type UnitEnv struct {
	TypeDims  map[string]UnitDim
	NamedDims map[string]UnitDim
	ExprDims  map[Expr]UnitDim
}

// CheckUnitDimensions verifies rational-exponent `@unit(...)` dimensional algebra
// across aliases, constants, globals, structs, and functions (`KD2903` / `KD2904`).
func CheckUnitDimensions(file *File) (*UnitEnv, []diag.Diagnostic) {
	env := &UnitEnv{
		TypeDims: map[string]UnitDim{
			"Duration": {"s": {Num: 1, Den: 1}},
			"Bytes":    {"B": {Num: 1, Den: 1}},
			"Money":    {"USD": {Num: 1, Den: 1}},
		},
		NamedDims: make(map[string]UnitDim),
		ExprDims:  make(map[Expr]UnitDim),
	}
	if file == nil {
		return env, nil
	}
	uc := &unitChecker{
		env:   env,
		fns:   make(map[string]*FnDecl),
		fnRet: make(map[string]UnitDim),
	}

	// 1. Collect @unit attributes on type aliases, structs, consts, globals, and functions.
	for _, al := range file.Aliases {
		if d, ok := uc.extractUnitAttr(al.Attrs, al.Pos); ok {
			env.TypeDims[al.Name] = d
		} else if d, ok := uc.typeRefDim(al.TypeRef); ok {
			env.TypeDims[al.Name] = d
		}
	}
	for _, st := range file.Structs {
		for _, f := range st.Fields {
			if d, ok := uc.extractUnitAttr(f.Attrs, f.Pos); ok {
				env.NamedDims[st.Name+"."+f.Name] = d
			} else if d, ok := uc.typeRefDim(f.TypeRef); ok {
				env.NamedDims[st.Name+"."+f.Name] = d
			}
		}
	}
	for _, cd := range file.Consts {
		if d, ok := uc.extractUnitAttr(cd.Attrs, cd.Pos); ok {
			env.NamedDims[cd.Name] = d
		} else if d, ok := uc.typeRefDim(cd.TypeRef); ok {
			env.NamedDims[cd.Name] = d
		}
	}
	for _, g := range file.Globals {
		if d, ok := uc.extractUnitAttr(g.Attrs, g.Pos); ok {
			env.NamedDims[g.Name] = d
		} else if d, ok := uc.typeRefDim(g.TypeRef); ok {
			env.NamedDims[g.Name] = d
		}
	}
	for _, fn := range file.Funcs {
		uc.fns[fn.Name] = fn
		if d, ok := uc.extractUnitAttr(fn.Attrs, fn.Pos); ok {
			uc.fnRet[fn.Name] = d
			env.NamedDims[fn.Name] = d
		} else if d, ok := uc.typeRefDim(fn.RetType); ok {
			uc.fnRet[fn.Name] = d
		}
	}

	// 1b. Check top-level constant and global initializers (KD2903/KD2904).
	for _, cd := range file.Consts {
		if cd.Value == nil {
			continue
		}
		got, gotOK := uc.inferExpr(cd.Value, nil)
		if want, hasWant := env.NamedDims[cd.Name]; hasWant {
			if gotOK && !got.IsDimensionless() && !want.Equal(got) {
				uc.addDiag(cd.Pos, "KD2903",
					fmt.Sprintf("const %s has dimension %s, but initializer has dimension %s", cd.Name, dimLabel(want), dimLabel(got)),
					"Match the initializer's @unit dimension or update the @unit annotation on the constant.")
			}
		} else if gotOK && !got.IsDimensionless() {
			env.NamedDims[cd.Name] = got
		}
	}
	for _, g := range file.Globals {
		if g.Value == nil {
			continue
		}
		got, gotOK := uc.inferExpr(g.Value, nil)
		if want, hasWant := env.NamedDims[g.Name]; hasWant {
			if gotOK && !got.IsDimensionless() && !want.Equal(got) {
				uc.addDiag(g.Pos, "KD2903",
					fmt.Sprintf("global %s has dimension %s, but initializer has dimension %s", g.Name, dimLabel(want), dimLabel(got)),
					"Match the initializer's @unit dimension or update the @unit annotation on the global.")
			}
		} else if gotOK && !got.IsDimensionless() {
			env.NamedDims[g.Name] = got
		}
	}

	// 2. Check every function body.
	for _, fn := range file.Funcs {
		if fn.Body == nil {
			continue
		}
		vars := make(map[string]UnitDim)
		for _, p := range fn.Params {
			if d, ok := uc.typeRefDim(p.TypeRef); ok {
				vars[p.Name] = d
			}
		}
		retDim, hasRet := uc.fnRet[fn.Name]
		uc.checkBlock(fn.Body, vars, retDim, hasRet)
	}
	return env, uc.diags
}

type unitChecker struct {
	env   *UnitEnv
	fns   map[string]*FnDecl
	fnRet map[string]UnitDim
	diags []diag.Diagnostic
}

func (uc *unitChecker) addDiag(pos ir.Pos, code, msg, hint string) {
	uc.diags = append(uc.diags, diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     pos.Line,
		Col:      pos.Col,
		Message:  msg,
		Hint:     hint,
	})
}

func (uc *unitChecker) extractUnitAttr(attrs []Attr, pos ir.Pos) (UnitDim, bool) {
	for _, a := range attrs {
		if a.Name != "unit" {
			continue
		}
		var parts []string
		for _, arg := range a.Args {
			parts = append(parts, arg.Value)
		}
		raw := strings.Join(parts, "")
		d, err := ParseUnitDim(raw)
		if err != nil {
			uc.addDiag(pos, "KD2903", err.Error(), "Write unit expressions like `@unit(m/s)` or `@unit(\"kg*m/s^2\")`.")
			return nil, false
		}
		return d, true
	}
	return nil, false
}

func (uc *unitChecker) typeRefDim(tr *TypeRef) (UnitDim, bool) {
	if tr == nil {
		return nil, false
	}
	if d, ok := uc.env.TypeDims[tr.Name]; ok {
		return d, true
	}
	return nil, false
}

func (uc *unitChecker) checkBlock(b *Block, outer map[string]UnitDim, retDim UnitDim, hasRet bool) {
	if b == nil {
		return
	}
	vars := make(map[string]UnitDim, len(outer))
	for k, v := range outer {
		vars[k] = v
	}
	for _, st := range b.Stmts {
		switch s := st.(type) {
		case *LetStmt:
			rhs, hasRHS := uc.inferExpr(s.Value, vars)
			if decl, hasDecl := uc.typeRefDim(s.TypeRef); hasDecl {
				if hasRHS && !decl.Equal(rhs) {
					uc.addDiag(s.Pos, "KD2903",
						fmt.Sprintf("dimension mismatch in let %s: got %s, expected %s", s.Name, dimLabel(rhs), dimLabel(decl)),
						"Convert operands explicitly to matching @unit dimensions.")
				}
				vars[s.Name] = decl
			} else if hasRHS {
				vars[s.Name] = rhs
			}
		case *AssignStmt:
			lhs, hasLHS := uc.inferExpr(s.Target, vars)
			rhs, hasRHS := uc.inferExpr(s.Value, vars)
			if hasLHS && hasRHS && !lhs.Equal(rhs) {
				uc.addDiag(s.Pos, "KD2903",
					fmt.Sprintf("dimension mismatch in assignment: got %s, expected %s", dimLabel(rhs), dimLabel(lhs)),
					"Ensure both sides share identical @unit dimensions.")
			}
		case *ReturnStmt:
			if s.Value != nil {
				got, hasGot := uc.inferExpr(s.Value, vars)
				if hasRet && hasGot && !retDim.Equal(got) {
					uc.addDiag(s.Pos, "KD2903",
						fmt.Sprintf("return dimension mismatch: got %s, expected %s", dimLabel(got), dimLabel(retDim)),
						"Return a value matching the function's @unit dimension.")
				}
			}
		case *ExprStmt:
			uc.inferExpr(s.Expr, vars)
		case *WhileStmt:
			uc.inferExpr(s.Cond, vars)
			uc.checkBlock(s.Body, vars, retDim, hasRet)
		case *ForStmt:
			uc.checkBlock(s.Body, vars, retDim, hasRet)
		case *IfExpr:
			uc.inferExpr(s.Cond, vars)
			uc.checkBlock(s.Then, vars, retDim, hasRet)
			if blk, ok := s.Else.(*Block); ok {
				uc.checkBlock(blk, vars, retDim, hasRet)
			} else if elif, ok := s.Else.(*IfExpr); ok {
				uc.checkBlock(&Block{Stmts: []Stmt{elif}}, vars, retDim, hasRet)
			}
		}
	}
	if b.Tail != nil {
		got, hasGot := uc.inferExpr(b.Tail, vars)
		if hasRet && hasGot && !retDim.Equal(got) {
			uc.addDiag(b.Tail.ExprPos(), "KD2903",
				fmt.Sprintf("return dimension mismatch: got %s, expected %s", dimLabel(got), dimLabel(retDim)),
				"Return a value matching the function's @unit dimension.")
		}
	}
}

func dimLabel(d UnitDim) string {
	if len(d) == 0 {
		return "dimensionless"
	}
	return d.String()
}

func (uc *unitChecker) inferExpr(e Expr, vars map[string]UnitDim) (UnitDim, bool) {
	if e == nil {
		return nil, false
	}
	var res UnitDim
	var ok bool
	switch x := e.(type) {
	case *IntLitExpr, *FloatLitExpr:
		res, ok = UnitDim{}, true
	case *UnitLitExpr:
		switch x.Ty.Kind {
		case ir.TypeDuration:
			res, ok = UnitDim{"s": {Num: 1, Den: 1}}, true
		case ir.TypeBytes:
			res, ok = UnitDim{"B": {Num: 1, Den: 1}}, true
		case ir.TypeMoney:
			res, ok = UnitDim{"USD": {Num: 1, Den: 1}}, true
		}
	case *IdentExpr:
		if d, exists := vars[x.Name]; exists {
			res, ok = d, true
		} else if d, exists := uc.env.NamedDims[x.Name]; exists {
			res, ok = d, true
		}
	case *ParenExpr:
		res, ok = uc.inferExpr(x.Inner, vars)
	case *UnaryExpr:
		res, ok = uc.inferExpr(x.Operand, vars)
	case *CastExpr:
		_, _ = uc.inferExpr(x.Value, vars)
		if d, exists := uc.typeRefDim(x.TypeRef); exists {
			res, ok = d, true
		}
	case *BinaryExpr:
		l, lOK := uc.inferExpr(x.Left, vars)
		r, rOK := uc.inferExpr(x.Right, vars)
		switch x.Op {
		case "+", "-", "%":
			if lOK && rOK && !l.Equal(r) {
				uc.addDiag(x.Pos, "KD2903",
					fmt.Sprintf("incompatible dimensions for %q: %s vs %s", x.Op, dimLabel(l), dimLabel(r)),
					"Add, subtract, or compare only values with identical @unit dimensions.")
				return nil, false
			}
			if lOK {
				res, ok = l, true
			} else if rOK {
				res, ok = r, true
			}
		case "==", "!=", "<", "<=", ">", ">=":
			if lOK && rOK && !l.Equal(r) {
				uc.addDiag(x.Pos, "KD2903",
					fmt.Sprintf("incompatible dimensions for comparison %q: %s vs %s", x.Op, dimLabel(l), dimLabel(r)),
					"Compare only values with identical @unit dimensions.")
			}
			res, ok = UnitDim{}, true
		case "*":
			if lOK && rOK {
				res, ok = l.Mul(r), true
			}
		case "/":
			if lOK && rOK {
				res, ok = l.Div(r), true
			}
		}
	case *CallExpr:
		argDims := make([]UnitDim, len(x.Args))
		argOK := make([]bool, len(x.Args))
		for i, a := range x.Args {
			argDims[i], argOK[i] = uc.inferExpr(a, vars)
		}
		calleeName := ""
		switch c := x.Callee.(type) {
		case *IdentExpr:
			calleeName = c.Name
		case *ScopedIdentExpr:
			calleeName = c.Name
		}
		switch calleeName {
		case "sin", "cos", "tan", "asin", "acos", "atan", "sinh", "cosh", "tanh", "exp", "log", "log2", "log10", "ln":
			if len(x.Args) >= 1 && argOK[0] && !argDims[0].IsDimensionless() {
				uc.addDiag(x.Args[0].ExprPos(), "KD2904",
					fmt.Sprintf("transcendental function %s requires dimensionless argument, got %s", calleeName, argDims[0].String()),
					"Divide out the unit to obtain a dimensionless ratio before calling transcendental functions.")
			}
			res, ok = UnitDim{}, true
		case "sqrt":
			if len(x.Args) >= 1 && argOK[0] {
				if argDims[0].IsDimensionless() {
					res, ok = UnitDim{}, true
				} else if root, valid := argDims[0].Sqrt(); valid {
					res, ok = root, true
				} else {
					uc.addDiag(x.Args[0].ExprPos(), "KD2904",
						fmt.Sprintf("sqrt requires even unit exponents, got %s", argDims[0].String()),
						"Square or normalize the unit so every exponent is even before calling sqrt.")
				}
			}
		default:
			if fn, exists := uc.fns[calleeName]; exists {
				for i, p := range fn.Params {
					if i >= len(x.Args) || !argOK[i] {
						continue
					}
					if want, hasWant := uc.typeRefDim(p.TypeRef); hasWant && !want.Equal(argDims[i]) {
						uc.addDiag(x.Args[i].ExprPos(), "KD2903",
							fmt.Sprintf("argument %s to %s has dimension %s, expected %s", p.Name, calleeName, dimLabel(argDims[i]), dimLabel(want)),
							"Pass a value matching the parameter's @unit dimension.")
					}
				}
				if rd, hasRD := uc.fnRet[calleeName]; hasRD {
					res, ok = rd, true
				}
			}
		}
	}
	if ok {
		uc.env.ExprDims[e] = res
	}
	return res, ok
}
