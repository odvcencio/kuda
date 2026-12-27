package testrun

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	f "github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

type suiteLevel struct {
	id    uint64
	hooks []*f.HookDecl
	body  *f.Block
}

func expandSuite(c DiscoveredCase, children []*f.ScenarioDecl) ([]DiscoveredCase, error) {
	if len(children) == 0 {
		return []DiscoveredCase{c}, nil
	}
	var out []DiscoveredCase
	for _, s := range children {
		if (s.Kind == "then") != (len(s.Scenarios) == 0) {
			return nil, fmt.Errorf("KD8201: expected terminal then at %s", s.Pos)
		}
		child := c
		child.Name += "/" + s.Name
		child.path = append(c.path[:len(c.path):len(c.path)], s.Name)
		child.ID = ir.DeterministicCaseID(c.Package, c.Kind, child.path...)
		child.OriginID = s.OriginID
		child.Line = s.Pos.Line
		child.inherit(s.Attrs)
		child.levels = append(c.levels[:len(c.levels):len(c.levels)], suiteLevel{s.OriginID, s.Hooks, &f.Block{Pos: s.Pos, Stmts: s.Stmts, Tail: s.Tail}})
		cases, err := expandSuite(child, s.Scenarios)
		if err != nil {
			return nil, err
		}
		out = append(out, cases...)
	}
	return out, nil
}

const (
	vkVoid = iota
	vkBool
	vkInt
	vkFloat
	vkStr
	vkArray
	vkStruct
)

type mirVal struct {
	kind   int
	tyName string
	u      uint64
	b      bool
	f      float64
	s      string
	fields bindings
	elems  []mirVal
}

func (v mirVal) sliceLen() int {
	if v.kind == vkStr {
		return len(v.s)
	}
	return len(v.elems)
}
func (v mirVal) format() string {
	switch v.kind {
	case vkBool:
		return strconv.FormatBool(v.b)
	case vkInt:
		return strconv.FormatInt(int64(v.u), 10)
	case vkFloat:
		return fmt.Sprint(v.f)
	case vkStr:
		return v.s
	case vkArray:
		return fmt.Sprint(v.elems)
	case vkStruct:
		return v.tyName
	default:
		return "()"
	}
}
func (v mirVal) number() ir.ConstDef {
	if v.kind == vkFloat {
		return ir.ConstDef{Type: ir.TyF64, ValF64: v.f}
	}
	return ir.ConstDef{Type: ir.TyU64, ValU64: v.u}
}
func valsEqual(a, b mirVal) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case vkVoid:
		return true
	case vkBool:
		return a.b == b.b
	case vkInt:
		return a.u == b.u
	case vkFloat:
		return a.f == b.f
	case vkStr:
		return a.s == b.s
	case vkArray:
		if len(a.elems) != len(b.elems) {
			return false
		}
		for i := range a.elems {
			if !valsEqual(a.elems[i], b.elems[i]) {
				return false
			}
		}
		return true
	case vkStruct:
		if len(a.fields) != len(b.fields) {
			return false
		}
		for k, av := range a.fields {
			bv, ok := b.fields[k]
			if !ok || !valsEqual(av, bv) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (v mirVal) truthy() bool {
	switch v.kind {
	case vkBool:
		return v.b
	case vkInt:
		return v.u != 0
	case vkFloat:
		return v.f != 0
	case vkStr:
		return v.s != ""
	default:
		return false
	}
}

func (v mirVal) asFloat() float64 {
	if v.kind == vkFloat {
		return v.f
	}
	return float64(v.u)
}

type bindings map[string]mirVal

func copyValue(v mirVal) mirVal {
	if v.fields != nil {
		v.fields = copyBindings(v.fields)
	}
	if v.elems != nil {
		v.elems = append([]mirVal(nil), v.elems...)
		for i, x := range v.elems {
			v.elems[i] = copyValue(x)
		}
	}
	return v
}
func copyBindings(src bindings) bindings {
	dst := bindings{}
	for k, v := range src {
		dst[k] = copyValue(v)
	}
	return dst
}

// The AST interpreter shares values, integer widths and binary operations with the MIR VM.
type evaluator struct {
	pkg      *testPackage
	scopes   []bindings
	deadline time.Time
	depth    int
	pos      ir.Pos
	tape     *verify.Tape
}
type caseFailure struct {
	pos                              ir.Pos
	id                               uint64
	message, actual, expected, delta string
	violated, rejected               bool
}
type returned struct{ value mirVal }

func (e *evaluator) tick(p ir.Pos) {
	e.pos = p
	if time.Now().After(e.deadline) {
		panic("KD8206: case timeout")
	}
}
func (e *evaluator) capture(fn func()) (failure *caseFailure) {
	defer func() {
		if x := recover(); x != nil {
			switch v := x.(type) {
			case *caseFailure:
				failure = v
			case returned:
				failure = &caseFailure{pos: e.pos, message: "unexpected return"}
			default:
				failure = &caseFailure{pos: e.pos, message: fmt.Sprint(v), rejected: x == verify.ErrTapeRejected || x == verify.ErrTapeExhausted}
			}
		}
	}()
	fn()
	return nil
}
func (e *evaluator) local() bindings { return e.scopes[len(e.scopes)-1] }
func (e *evaluator) find(k string) bindings {
	for i := len(e.scopes) - 1; i >= 0; i-- {
		if _, ok := e.scopes[i][k]; ok {
			return e.scopes[i]
		}
	}
	panic("unknown variable " + k)
}
func (e *evaluator) initial(ty *f.TypeRef, ex f.Expr) mirVal {
	if ex != nil {
		return e.expr(ex)
	}
	name := ty.String()
	switch name {
	case "bool":
		return mirVal{kind: vkBool}
	case "str":
		return mirVal{kind: vkStr}
	case "f32", "f64":
		return mirVal{kind: vkFloat}
	}
	if t, ok := ir.LookupPrimitive(name); ok && t.IsInteger() {
		return integer(0, name)
	}
	return mirVal{}
}
func (e *evaluator) init() {
	e.scopes = []bindings{{}}
	for _, file := range e.pkg.files {
		for _, d := range file.Consts {
			e.local()[d.Name] = e.initial(d.TypeRef, d.Value)
		}
		for _, d := range file.Globals {
			e.local()[d.Name] = e.initial(d.TypeRef, d.Value)
		}
	}
	e.scopes = append(e.scopes, bindings{})
}
func (e *evaluator) fork() *evaluator {
	child := *e
	child.scopes = nil
	for _, s := range e.scopes {
		child.scopes = append(child.scopes, copyBindings(s))
	}
	return &child
}
func (e *evaluator) hooks(l suiteLevel, timing, scope string) (first *caseFailure) {
	for _, h := range l.hooks {
		if h.Timing != timing || h.Scope != scope {
			continue
		}
		if fail := e.capture(func() { e.block(h.Body) }); fail != nil {
			if first == nil {
				first = fail
			}
			if timing == "before" {
				break
			}
		}
	}
	return
}
func (e *evaluator) scenario(levels []suiteLevel) (failure *caseFailure) {
	for _, l := range levels {
		e.scopes = append(e.scopes, bindings{})
		defer func() {
			if time.Now().After(e.deadline) {
				e.deadline = time.Now().Add(100 * time.Millisecond)
			}
			if cleanup := e.hooks(l, "after", "each"); cleanup != nil {
				if failure == nil {
					failure = cleanup
				} else {
					failure.message += "; " + cleanup.message
				}
			}
			e.scopes = e.scopes[:len(e.scopes)-1]
		}()
		if failure = e.hooks(l, "before", "each"); failure != nil {
			return
		}
		if failure = e.capture(func() { e.block(l.body) }); failure != nil {
			return
		}
	}
	return
}
func (e *evaluator) nested(b *f.Block) mirVal {
	e.scopes = append(e.scopes, bindings{})
	defer func() { e.scopes = e.scopes[:len(e.scopes)-1] }()
	return e.block(b)
}
func (e *evaluator) block(b *f.Block) mirVal {
	if b == nil {
		panic("missing body")
	}
	e.tick(b.Pos)
	for _, stmt := range b.Stmts {
		e.tick(stmt.StmtPos())
		switch s := stmt.(type) {
		case *f.LetStmt:
			e.local()[s.Name] = e.initial(s.TypeRef, s.Value)
		case *f.AssignStmt:
			var dst bindings
			var key string
			var a []mirVal
			var i int
			var old mirVal
			switch t := s.Target.(type) {
			case *f.IdentExpr:
				key = t.Name
				dst = e.find(key)
				old = dst[key]
			case *f.FieldExpr:
				dst = e.expr(t.Target).fields
				key = t.Field
				var ok bool
				old, ok = dst[key]
				if !ok {
					panic("unknown field " + key)
				}
			case *f.IndexExpr:
				a = e.expr(t.Target).elems
				i = int(e.expr(t.Index).u)
				old = a[i]
			default:
				panic("unsupported assignment")
			}
			v := e.expr(s.Value)
			if s.Op != "=" {
				v = caseBinary(strings.TrimSuffix(s.Op, "="), old, v)
			}
			if a != nil {
				a[i] = v
			} else {
				dst[key] = v
			}
		case *f.AssertStmt:
			e.assert(s)
		case *f.ReturnStmt:
			panic(returned{e.expr(s.Value)})
		case *f.FailStmt:
			panic(&caseFailure{pos: s.Pos, message: e.expr(s.Value).format(), violated: true})
		case *f.ExprStmt:
			e.expr(s.Expr)
		case *f.WhileStmt:
			for e.expr(s.Cond).truthy() {
				e.nested(s.Body)
			}
		case *f.Block:
			e.nested(s)
		case f.Expr:
			e.expr(s)
		default:
			panic(fmt.Sprintf("KD8208: unsupported statement %T", s))
		}
	}
	return e.expr(b.Tail)
}
func integer(v uint64, ty string) mirVal {
	if ty == "usize" {
		ty = "u64"
	} else if ty == "isize" {
		ty = "i64"
	}
	t, _ := ir.LookupPrimitive(ty)
	return mirVal{kind: vkInt, u: verify.DrawInteger(v, t), tyName: ty}
}
func caseBinary(op string, a, b mirVal) mirVal {
	if op == "&&" || op == "||" {
		if a.kind != vkBool || b.kind != vkBool {
			panic("expected boolean operands")
		}
		return mirVal{kind: vkBool, b: op == "&&" && a.b && b.b || op == "||" && (a.b || b.b)}
	}
	if op == "+" && a.kind == vkStr && b.kind == vkStr {
		return mirVal{kind: vkStr, s: a.s + b.s}
	}
	if op != "==" && op != "!=" && (a.kind != vkInt && a.kind != vkFloat || b.kind != vkInt && b.kind != vkFloat) {
		panic("expected numeric operands")
	}
	ty := a.tyName
	if ty == "" {
		ty = b.tyName
	}
	t, ok := ir.LookupPrimitive(ty)
	if !ok {
		t = ir.TyI64
	}
	if op == "==" || op == "!=" {
		return mirVal{kind: vkBool, b: valsEqual(a, b) == (op == "==")}
	}
	v, err := verify.EvalNumeric(op, a.number(), b.number(), t)
	if err != nil {
		panic(err)
	}
	switch v.Type.Kind {
	case ir.TypeBool:
		return mirVal{kind: vkBool, b: v.ValU64 != 0}
	case ir.TypeF64:
		return mirVal{kind: vkFloat, f: v.ValF64}
	default:
		return mirVal{kind: vkInt, u: v.ValU64, tyName: ty}
	}
}
func (e *evaluator) expr(ex f.Expr) mirVal {
	if ex == nil {
		return mirVal{}
	}
	e.tick(ex.ExprPos())
	switch x := ex.(type) {
	case *f.BoolLitExpr:
		return mirVal{kind: vkBool, b: x.Val}
	case *f.IntLitExpr:
		return integer(x.Val, x.Suffix)
	case *f.UnitLitExpr:
		return integer(uint64(x.Val), x.Ty.Name)
	case *f.FloatLitExpr:
		return mirVal{kind: vkFloat, f: x.Val}
	case *f.StringLitExpr:
		return mirVal{kind: vkStr, s: x.Val}
	case *f.NullLitExpr:
		return mirVal{}
	case *f.IdentExpr:
		return e.find(x.Name)[x.Name]
	case *f.ParenExpr:
		return e.expr(x.Inner)
	case *f.CastExpr:
		v := e.expr(x.Value)
		ty, ok := ir.LookupPrimitive(x.TypeRef.String())
		if !ok {
			panic("unsupported cast " + x.TypeRef.String())
		}
		if ty.IsFloat() {
			return mirVal{kind: vkFloat, f: v.asFloat()}
		}
		if v.kind == vkFloat {
			v.u = uint64(v.f)
		}
		return integer(v.u, ty.Name)
	case *f.BinaryExpr:
		a := e.expr(x.Left)
		if a.kind == vkBool && (x.Op == "&&" && !a.b || x.Op == "||" && a.b) {
			return a
		}
		return caseBinary(x.Op, a, e.expr(x.Right))
	case *f.UnaryExpr:
		v := e.expr(x.Operand)
		switch x.Op {
		case "!":
			return mirVal{kind: vkBool, b: !v.truthy()}
		case "-":
			return caseBinary("-", integer(0, ""), v)
		case "~":
			return integer(^v.u, v.tyName)
		case "&", "&mut", "*":
			return v
		}
	case *f.StructLitExpr:
		v := mirVal{kind: vkStruct, tyName: x.TypeName, fields: bindings{}}
		if d := e.pkg.structs[x.TypeName]; d != nil {
			for _, field := range d.Fields {
				v.fields[field.Name] = e.initial(field.TypeRef, field.Default)
			}
		}
		for _, field := range x.Fields {
			if _, ok := v.fields[field.Name]; !ok && e.pkg.structs[x.TypeName] != nil {
				panic("KD8202: unknown field " + field.Name)
			}
			v.fields[field.Name] = e.expr(field.Value)
		}
		return v
	case *f.ArrayLitExpr:
		v := mirVal{kind: vkArray}
		for _, el := range x.Elems {
			v.elems = append(v.elems, e.expr(el))
		}
		return v
	case *f.FieldExpr:
		v := e.expr(x.Target)
		if x.Field == "len" && (v.kind == vkStr || v.kind == vkArray) {
			return integer(uint64(v.sliceLen()), "")
		}
		if field, ok := v.fields[x.Field]; ok {
			return field
		}
		panic("KD8202: unknown field " + x.Field)
	case *f.IndexExpr:
		v := e.expr(x.Target)
		i := e.expr(x.Index).u
		if v.kind == vkStr {
			return integer(uint64(v.s[i]), "u8")
		}
		return v.elems[i]
	case *f.SliceExpr:
		v := e.expr(x.Target)
		lo, hi := 0, v.sliceLen()
		if x.Start != nil {
			lo = int(e.expr(x.Start).u)
		}
		if x.End != nil {
			hi = int(e.expr(x.End).u)
		}
		if v.kind == vkStr {
			v.s = v.s[lo:hi]
		} else {
			v.elems = v.elems[:len(v.elems):len(v.elems)][lo:hi]
		}
		return v
	case *f.IfExpr:
		if e.expr(x.Cond).truthy() {
			return e.nested(x.Then)
		}
		switch alt := x.Else.(type) {
		case *f.Block:
			return e.nested(alt)
		case *f.IfExpr:
			return e.expr(alt)
		}
		return mirVal{}
	case *f.MatchExpr:
		v := e.expr(x.Scrutinee)
		for _, arm := range x.Arms {
			if e.matches(arm.Pattern, v) && (arm.Guard == nil || e.expr(arm.Guard).truthy()) {
				if arm.Block != nil {
					return e.nested(arm.Block)
				}
				return e.expr(arm.Expr)
			}
		}
		panic("no matching arm")
	case *f.DotEnumExpr:
		return mirVal{kind: vkStr, s: "." + x.Variant}
	case *f.ScopedIdentExpr:
		return mirVal{kind: vkStr, s: "." + x.Name}
	case *f.CallExpr:
		return e.call(x, nil)
	}
	panic(fmt.Sprintf("KD8208: unsupported expression %T", ex))
}
func (e *evaluator) matches(p f.MatchPattern, v mirVal) bool {
	switch p.Kind {
	case "wildcard":
		return true
	case "lit":
		return valsEqual(e.expr(p.Lit), v)
	case "variant":
		return v.s == "."+p.Variant
	case "ident":
		return valsEqual(e.find(p.Ident)[p.Ident], v)
	case "or":
		for _, alt := range p.Alts {
			if e.matches(alt, v) {
				return true
			}
		}
	}
	return false
}
func (e *evaluator) call(c *f.CallExpr, args []mirVal) (result mirVal) {
	var name string
	var receiver *mirVal
	switch fn := c.Callee.(type) {
	case *f.IdentExpr:
		name = fn.Name
	case *f.ScopedIdentExpr:
		name = fn.FullName()
	case *f.FieldExpr:
		if id, ok := fn.Target.(*f.IdentExpr); ok && id.Name == "verify" {
			name = "verify." + fn.Field
		} else {
			v := e.expr(fn.Target)
			receiver = &v
			name = fn.Field
		}
	default:
		panic("unsupported callee")
	}
	for _, arg := range c.Args {
		args = append(args, e.expr(arg))
	}
	fn := e.pkg.funcs[name]
	if fn == nil {
		switch name {
		case "len":
			if receiver != nil {
				return integer(uint64(receiver.sliceLen()), "")
			}
			return integer(uint64(args[0].sliceLen()), "")
		case "assume", "verify.assume", "verify::assume":
			if e.tape == nil {
				panic("assume outside property")
			}
			e.tape.Assume(args[0].truthy())
			return
		case "assert", "verify.invariant", "verify::invariant":
			if !args[0].truthy() {
				msg := "assertion failed"
				if len(args) > 1 {
					msg = args[1].format()
				}
				panic(&caseFailure{pos: c.Pos, message: msg, violated: true})
			}
			return
		}
		panic("unknown function " + name)
	}
	if len(args) != len(fn.Params) {
		panic("wrong argument count for " + name)
	}
	if e.depth >= 256 {
		panic("KD8206: call depth exceeded")
	}
	locals := bindings{}
	if fn.Receiver != nil {
		if receiver == nil {
			panic("missing receiver")
		}
		locals[fn.Receiver.Name] = *receiver
	}
	for i, p := range fn.Params {
		locals[p.Name] = args[i]
	}
	saved := e.scopes
	e.scopes = []bindings{saved[0], locals}
	e.depth++
	defer func() {
		e.scopes = saved
		e.depth--
		if x := recover(); x != nil {
			if ret, ok := x.(returned); ok {
				result = ret.value
			} else {
				panic(x)
			}
		}
	}()
	return e.block(fn.Body)
}

func display(v mirVal) string {
	if v.kind == vkInt && strings.HasPrefix(v.tyName, "u") {
		return strconv.FormatUint(v.u, 10)
	}
	return v.format()
}
func (e *evaluator) assert(s *f.AssertStmt) {
	var actual, expected mirVal
	var pass bool
	msg := "expect"
	if s.Negated {
		msg = "reject"
	}
	if b, ok := s.Expr.(*f.BinaryExpr); ok && s.Pattern == nil && s.Matcher == nil &&
		(b.Op == "==" || b.Op == "!=" || b.Op == "<" || b.Op == ">" || b.Op == "<=" || b.Op == ">=") {
		actual = e.expr(b.Left)
		expected = e.expr(b.Right)
		pass = caseBinary(b.Op, actual, expected).b
		msg += " " + b.Op
	} else {
		actual = e.expr(s.Expr)
		expected = mirVal{kind: vkBool, b: !s.Negated}
		switch {
		case s.Pattern != nil:
			obj := actual
			pass = true
			seen := map[string]bool{}
			for _, field := range s.Pattern {
				val, ok := obj.fields[field.Name]
				if !ok || seen[field.Name] {
					panic("KD8202: unknown or duplicate field ." + field.Name)
				}
				seen[field.Name] = true
				want := e.expr(field.Value)
				if !valsEqual(val, want) && pass {
					pass = false
					actual = val
					expected = want
					msg += " matches ." + field.Name
				}
			}
		case s.Matcher != nil:
			pass = e.call(s.Matcher, []mirVal{actual}).truthy()
		default:
			if actual.kind != vkBool {
				panic("KD8202: expected a boolean predicate")
			}
			pass = actual.b
		}
	}
	if pass != s.Negated {
		return
	}
	for _, file := range e.pkg.files {
		if file.Filename == s.Pos.File && s.Pos.StartByte < s.EndPos.EndByte && int(s.EndPos.EndByte) <= len(file.Src) {
			msg = string(file.Src[s.Pos.StartByte:s.EndPos.EndByte]) + " (" + msg + ")"
			break
		}
	}
	fail := &caseFailure{pos: s.Pos, id: s.OriginID, message: msg + " failed", actual: display(actual), expected: display(expected), violated: true}
	if actual.kind == vkInt && expected.kind == vkInt {
		a, _ := new(big.Int).SetString(fail.actual, 10)
		b, _ := new(big.Int).SetString(fail.expected, 10)
		fail.delta = a.Sub(a, b).String()
	} else if actual.kind == vkFloat && expected.kind == vkFloat {
		fail.delta = fmt.Sprint(actual.f - expected.f)
	}
	panic(fail)
}
