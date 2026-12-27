package check

import (
	"maps"
	"strings"

	"github.com/odvcencio/kuda/frontend"
)

// borrowCheck supplies resolved HIR types and lexical bindings to the same
// range and lifetime checks as the compiler. Nothing is cached across forks.
type borrowCheck struct {
	parallel  *frontend.ParallelLoop
	file      *FileIndex
	resolve   func(*FileIndex, string, string) (*DeclHIR, bool)
	emit      func(string, int, int, string, string)
	shapes    map[string]frontend.BorrowShape
	bindings  map[string]*frontend.BorrowBinding
	values    map[*ExprHIR]frontend.BorrowValue
	types     map[*ExprHIR]string
	receivers map[*ExprHIR]receiverBorrow
	level     int
}

// Method calls implicitly supply their receiver as the first argument.
// Keep this per check, since the same HIR may have a different binding in a fork.
type receiverBorrow struct {
	value     frontend.BorrowValue
	output    string
	viewField string
}

func (b *borrowCheck) receiver(e *ExprHIR, raw, base string, md *DeclHIR) {
	r := receiverBorrow{value: b.values[e.Left]}
	self := md.Receiver.Type
	mutable := strings.HasPrefix(self, "&mut ")
	if raw == base && strings.HasPrefix(self, "&") {
		r.value = r.value.Address(mutable)
	}
	if mutable {
		r.output = base
	}
	if name := accessorField(md); name != "" {
		if sd, ok := resolveTypeDecl(b.file, base, b.resolve); ok {
			for _, field := range sd.Fields {
				if field.Name == name && (field.Type == "str" || strings.HasPrefix(field.Type, "[]")) {
					r.viewField = name
				}
			}
		}
	}
	if b.receivers == nil {
		b.receivers = make(map[*ExprHIR]receiverBorrow)
	}
	b.receivers[e] = r
}

// Match frontend.directViewField. Inline arrays must keep their receiver
// address as a possible source, even if their elements are themselves views.
func accessorField(md *DeclHIR) string {
	if md.Receiver == nil || len(md.Body) != 1 || md.TailExpr != nil || md.Body[0].Kind != StmtReturn {
		return ""
	}
	e := md.Body[0].Expr
	if e != nil && e.Kind == ExprCall && e.Op == "." && len(e.Args) == 0 && (e.Name == "as_str" || e.Name == "bytes") {
		e = e.Left
	}
	if e != nil && e.Kind == ExprSlice {
		e = e.Left
	}
	if e != nil && e.Kind == ExprField && e.Left != nil && e.Left.Kind == ExprIdent && e.Left.Name == md.Receiver.Name {
		return e.Name
	}
	return ""
}

func newBorrowCheck(fi *FileIndex, resolve func(*FileIndex, string, string) (*DeclHIR, bool), emit func(string, int, int, string, string)) *borrowCheck {
	return &borrowCheck{
		file: fi, resolve: resolve, emit: emit, level: 1,
		shapes:   make(map[string]frontend.BorrowShape),
		bindings: make(map[string]*frontend.BorrowBinding),
		values:   make(map[*ExprHIR]frontend.BorrowValue),
		types:    make(map[*ExprHIR]string),
	}
}

func (b *borrowCheck) shape(t string) frontend.BorrowShape {
	if s, ok := b.shapes[t]; ok {
		return s
	}
	b.shapes[t] = nil
	ty := expandTypeAlias(b.file, unwrapResultOpt(t), b.resolve)
	var s frontend.BorrowShape
	switch {
	case ty == "str":
		s = frontend.BorrowShape{{String: true}}
	case strings.HasPrefix(ty, "[]"), strings.HasPrefix(ty, "&"):
		s = frontend.BorrowShape{{Reference: strings.HasPrefix(ty, "&"), Mutable: strings.HasPrefix(ty, "[]mut ") || strings.HasPrefix(ty, "&mut ")}}
		if s[0].Mutable {
			s[0].Contents = b.shape(strings.TrimPrefix(strings.TrimPrefix(ty, "&mut "), "[]mut "))
		}
	case fixedArrayElemType(ty) != "":
		s = b.shape(fixedArrayElemType(ty))
	case ty != "" && !isBuiltinType(ty):
		if sd, ok := resolveTypeDecl(b.file, ty, b.resolve); ok && sd.Kind == KindStruct {
			_, args := splitGenericType(ty)
			subst := make(map[string]string)
			for i, p := range sd.TypeParams {
				if i < len(args) {
					subst[p] = args[i]
				}
			}
			params := makeTypeParamSet(sd.TypeParams)
			scope := typeScope(ty)
			for _, f := range sd.Fields {
				// Resolve nested storage in its defining package before
				// substituting caller types, just as field access does.
				ft := qualifyType(f.Type, params, b.file, scope, b.resolve)
				ft = substGenericType(ft, params, subst)
				s = append(s, b.shape(ft).In(f.Name)...)
			}
		}
	}
	b.shapes[t] = s
	return s
}

func (b *borrowCheck) enter() func() {
	outer := b.bindings
	b.bindings = maps.Clone(outer)
	b.level++
	return func() { b.bindings = outer; b.level-- }
}

func (b *borrowCheck) isByteArray(t string) bool {
	elem := fixedArrayElemType(expandTypeAlias(b.file, t, b.resolve))
	return elem != "" && expandTypeAlias(b.file, elem, b.resolve) == "u8"
}

func (b *borrowCheck) checkMutableByteIndex(e *ExprHIR) {
	if e != nil && e.Kind == ExprIndex && expandTypeAlias(b.file, b.types[e.Left], b.resolve) == "[]u8" {
		b.emit("KD3005", e.Line, e.Col, "cannot mutate through immutable []u8", "use a []mut u8 destination")
	}
}

func (b *borrowCheck) record(e *ExprHIR, ty, expected string) {
	b.types[e] = ty
	left := b.values[e.Left]
	var v frontend.BorrowValue
	switch e.Kind {
	case ExprIdent:
		if binding := b.bindings[e.Name]; binding != nil {
			v = binding.Read()
		} else if d, ok := b.resolve(b.file, "", e.Name); ok && d.Kind == KindConst && d.ConstExpr != nil {
			if n, ok := parseCheckIntLit(d.ConstExpr.Text); ok {
				v = frontend.BorrowConstant(n)
			}
		}
	case ExprInt:
		if n, ok := parseCheckIntLit(e.Text); ok {
			v = frontend.BorrowConstant(n)
		}
	case ExprField:
		v = left.Field(e.Name, strings.HasPrefix(b.types[e.Left], "&"))
	case ExprIndex:
		v = left.Element(strings.HasPrefix(b.types[e.Left], "[]"))
		if fixedArrayElemType(ty) != "" {
			v = v.ArrayElement()
		}
	case ExprBytes:
		if e.Op == "array" {
			for _, el := range e.Args {
				v.Join(b.values[el])
			}
		}
	case ExprSlice:
		if ty == "str" {
			v = left.StringSlice(b.values[e.Right], b.values[e.Extra])
		} else {
			if fixedArrayElemType(b.types[e.Left]) != "" {
				left = left.ArrayStorage()
			}
			v = left.Slice(b.values[e.Right], b.values[e.Extra], strings.HasPrefix(ty, "[]mut "))
		}
	case ExprUnary:
		switch e.Op {
		case "&", "&mut":
			v = left.Address(e.Op == "&mut")
		case "*":
			v = left.Element(true)
		}
	case ExprTry, ExprCast:
		v = left.As(b.shape(ty))
	case ExprBinary:
		if e.Op == "??" {
			v.Join(left)
			v.Join(b.values[e.Right])
		}
	case ExprStructLit:
		sd, _ := resolveTypeDecl(b.file, ty, b.resolve)
		for _, f := range e.Fields {
			field := b.values[f.Value]
			if sd != nil {
				for _, fd := range sd.Fields {
					if fd.Name == f.Name {
						if sh := b.shape(fd.Type); len(sh) > 0 {
							field = field.As(sh)
						}
						break
					}
				}
			}
			if msg := v.Conflict(field); msg != "" {
				b.emit("KD3002", f.Line, f.Col, msg, "use disjoint views for mutable fields")
			}
			v.Join(field.In(f.Name))
		}
	case ExprCall:
		switch {
		case e.Op == "." && e.Name == "as_bytes" && b.isByteArray(b.types[e.Left]):
			v = left.Slice(frontend.BorrowConstant(0), frontend.BorrowValue{}, false)
		case e.Name == "split_at_mut_left" && len(e.Args) == 1 && e.Op == ".":
			v = left.Slice(frontend.BorrowConstant(0), b.values[e.Args[0]], true)
		case e.Name == "split_at_mut_right" && len(e.Args) == 1 && e.Op == ".":
			v = left.Slice(b.values[e.Args[0]], frontend.BorrowValue{}, true)
		case e.Name == "alloc_bytes" && len(e.Args) > 0 && b.types[e.Args[0]] == "Arena":
			v = b.values[e.Args[0]].Allocation(b.shape(ty))
		case b.types[e.Left] == "Arena":
			v = left.Allocation(b.shape(ty))
		default:
			var args []frontend.BorrowValue
			r, method := b.receivers[e]
			if method {
				args = append(args, r.value)
			} else if e.Op == "." && b.types[e.Left] != "" {
				args = append(args, left)
			}
			for i, a := range e.Args {
				arg := b.values[a]
				if dst, ok := strings.CutPrefix(b.types[a], "&mut "); ok && b.shape(dst).HasFields() && b.outputOnly(e, i, 0) {
					arg = arg.OutputOnly()
				}
				for _, prev := range args {
					if code, msg := prev.CallConflict(arg, a.Kind == ExprUnary && strings.HasPrefix(b.types[a], "&")); msg != "" {
						b.emit(code, a.Line, a.Col, msg, "pass disjoint fields or slices with a shared boundary")
						break
					}
				}
				args = append(args, arg)
			}
			if r.output != "" {
				if msg := frontend.CheckViewOutput(b.shape(r.output), args, 0); msg != "" {
					b.emit("KD3002", e.Line, e.Col, msg, "keep the receiver and its views in the same scope")
				}
			}
			for i, a := range e.Args {
				dst, ok := strings.CutPrefix(b.types[a], "&mut ")
				if !ok {
					dst, ok = strings.CutPrefix(b.types[a], "[]mut ")
				}
				if ok {
					if msg := frontend.CheckViewOutput(b.shape(dst), args, len(args)-len(e.Args)+i); msg != "" {
						b.emit("KD3002", e.Line, e.Col, msg, "keep the destination and its views in the same scope")
					}
				}
			}
			if r.viewField != "" && (ty == "str" || strings.HasPrefix(ty, "[]")) {
				args[0] = args[0].ViewSource(r.viewField)
			}
			v = frontend.BorrowCallResult(b.shape(ty), args)
		}
	case ExprIf:
		v.Join(b.values[e.Right])
		v.Join(b.values[e.Extra])
	case ExprMatch:
		for _, arm := range e.Arms {
			v.Join(b.values[arm.Value])
		}
	default:
		return
	}
	if fixedArrayElemType(ty) != "" {
		switch e.Kind {
		case ExprBytes, ExprCall, ExprIf, ExprMatch, ExprField, ExprIndex, ExprTry:
			v = v.WithArrayStorage(b.level)
		}
	}
	if strings.HasPrefix(expected, "[]") && fixedArrayElemType(ty) != "" {
		v = v.ArrayStorage()
	}
	if shape := b.shape(expected); len(shape) > 0 {
		v = v.As(shape)
	}
	b.values[e] = v
}

func (b *borrowCheck) store(s *StmtHIR, ty string) {
	root := s.Target
	for root != nil && root.Kind != ExprIdent {
		root = root.Left
	}
	if root == nil {
		return
	}
	if binding := b.bindings[root.Name]; binding != nil {
		if msg := binding.Store(b.values[s.Target], b.values[s.Expr].As(b.shape(ty))); msg != "" {
			b.emit("KD3002", s.Line, s.Col, msg+" in assignment to "+root.Name, "keep views local and mutable fields disjoint")
		}
	}
}

func (b *borrowCheck) returned(e *ExprHIR, ty string) {
	if e != nil && b.values[e].As(b.shape(ty)).Escapes(0) {
		b.emit("KD3002", e.Line, e.Col, "cannot return a view of local storage", "return an owned value or borrow caller storage")
	}
}

// Match the compiler's exception for initializers. Only direct field stores
// and forwarding a field to another proven initializer can ignore old views.
func (b *borrowCheck) outputOnly(call *ExprHIR, index, depth int) bool {
	if call.Op != "" || call.Scope != "" || depth > 8 {
		return false
	}
	fn, ok := b.resolve(b.file, "", call.Name)
	if !ok || fn.Kind != KindFn || fn.TailExpr != nil || index >= len(fn.Params) {
		return false
	}
	param := fn.Params[index].Name
	directField := func(e *ExprHIR) bool {
		return e != nil && e.Kind == ExprField && e.Left != nil && e.Left.Kind == ExprIdent && e.Left.Name == param
	}
	wrote := false
	for _, s := range fn.Body {
		if s.Kind == StmtAssign && s.Op == "=" && directField(s.Target) {
			if usesParam(s.Expr, param) {
				return false
			}
			wrote = true
			continue
		}
		if c := s.Expr; s.Kind == StmtExpr && c != nil && c.Kind == ExprCall && c.Op == "" {
			for i, a := range c.Args {
				if a != nil && a.Kind == ExprUnary && a.Op == "&mut" && directField(a.Left) && b.outputOnly(c, i, depth+1) {
					wrote = true
					continue
				}
				if usesParam(a, param) {
					return false
				}
			}
			continue
		}
		if stmtUsesParam(s, param) {
			return false
		}
	}
	return wrote
}

func stmtUsesParam(s *StmtHIR, param string) bool {
	for _, st := range s.Body {
		if stmtUsesParam(st, param) {
			return true
		}
	}
	for _, st := range s.Else {
		if stmtUsesParam(st, param) {
			return true
		}
	}
	return usesParam(s.Target, param) || usesParam(s.Expr, param)
}

func usesParam(e *ExprHIR, param string) bool {
	if e == nil {
		return false
	}
	if e.Kind == ExprIdent && e.Name == param || len(e.Arms) > 0 || usesParam(e.Left, param) || usesParam(e.Right, param) || usesParam(e.Extra, param) {
		return true
	}
	for _, a := range e.Args {
		if usesParam(a, param) {
			return true
		}
	}
	for _, f := range e.Fields {
		if usesParam(f.Value, param) {
			return true
		}
	}
	for _, st := range e.Then {
		if stmtUsesParam(st, param) {
			return true
		}
	}
	for _, st := range e.Else {
		if stmtUsesParam(st, param) {
			return true
		}
	}
	return false
}

// A caller can depend on whether a function reads the previous contents of
// an output struct. Ordinary body edits still only invalidate the edited decl.
func (b *borrowCheck) hasViewOutput(d *DeclHIR) bool {
	if d.Receiver != nil && (d.ExplicitRet == "str" || strings.HasPrefix(d.ExplicitRet, "[]")) {
		return true
	}
	for _, p := range d.Params {
		if dst, ok := strings.CutPrefix(p.Type, "&mut "); ok && b.shape(dst).HasFields() {
			return true
		}
	}
	return false
}

func (b *borrowCheck) checkParallelStore(s *StmtHIR) {
	var indices []frontend.ParallelIndex
	e := s.Target
path:
	for e != nil {
		switch e.Kind {
		case ExprField:
			if strings.HasPrefix(b.types[e.Left], "&") {
				break path
			}
		case ExprIndex:
			indices = append(indices, frontend.ParallelIndex{Base: b.values[e.Left], Index: b.values[e.Right]})
			if strings.HasPrefix(b.types[e.Left], "[]") {
				break path
			}
		default:
			break path
		}
		e = e.Left
	}
	if msg := b.parallel.CheckStore(b.values[s.Target], indices); msg != "" {
		b.emit("KD3007", s.Line, s.Col, msg, frontend.ParallelStoreHint)
	}
}
