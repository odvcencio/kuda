package frontend

import (
	"fmt"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// BorrowShape lists the views stored in a value, indexed by field path.
// Both the compiler and incremental checker use the same lifetime and range rules.
type BorrowShape []struct {
	Path      string
	Mutable   bool
	Reference bool
}

func (s BorrowShape) In(field string) BorrowShape {
	out := slices.Clone(s)
	for i := range out {
		out[i].Path = "." + field + out[i].Path
	}
	return out
}

func (s BorrowShape) HasFields() bool {
	for _, f := range s {
		if f.Path != "" {
			return true
		}
	}
	return false
}

func (c *checker) borrowShape(t ir.Type) BorrowShape {
	switch t.Kind {
	case ir.TypeRef, ir.TypeSlice:
		return BorrowShape{{Mutable: t.Mutable, Reference: t.Kind == ir.TypeRef}}
	case ir.TypeOptional, ir.TypeResult, ir.TypeArray:
		if t.Elem != nil {
			return c.borrowShape(*t.Elem)
		}
	case ir.TypeStruct:
		if sd := c.cf.Structs[t.Name]; sd != nil {
			// Invalid recursive declarations can reach checking after a layout error.
			if c.shapes == nil {
				c.shapes = make(map[string]BorrowShape)
			}
			if cached, ok := c.shapes[t.Name]; ok {
				return cached
			}
			c.shapes[t.Name] = nil
			var shape BorrowShape
			for _, f := range sd.Fields {
				shape = append(shape, c.borrowShape(f.Type).In(f.Name)...)
			}
			c.shapes[t.Name] = shape
			return shape
		}
	}
	return nil
}

// A root identifies storage, independently of shadowing and copies of a view.
// Level zero lives outside the function. Each block adds one level.
type borrowRoot struct {
	name         string
	level        int
	owner        *BorrowBinding
	addressTaken bool
}

type boundary struct {
	number uint64
	symbol *borrowRoot
	known  bool
}

func (a boundary) before(b boundary) bool {
	if !a.known || !b.known || a.symbol != b.symbol {
		return false
	}
	if a.symbol != nil {
		return !a.symbol.addressTaken
	}
	return a.number <= b.number
}

// Bounds use the coordinates of their parent slice. Never compare offsets
// measured from different starts, even if they share the same root.
type interval struct {
	parent *interval
	lo, hi boundary
}

func disjoint(a, b *interval) bool {
	for x := a; x != nil; x = x.parent {
		for y := b; y != nil; y = y.parent {
			if x.parent == y.parent && (x.hi.before(y.lo) || y.hi.before(x.lo)) {
				return true
			}
		}
	}
	return false
}

type loan struct {
	root  *borrowRoot
	path  string // field of the backing storage
	field string // field of the value carrying the view
	span  *interval
	mut   bool
	ref   bool
}

// BorrowValue separates the address of a binding from the views it holds.
// The zero value is an owned value with no known address.
type BorrowValue struct {
	places []loan
	views  []loan
	bound  boundary
}

// BorrowBinding is unique to a lexical declaration, including shadowed names.
type BorrowBinding struct {
	BorrowValue
	level int
}

func NewBorrowBinding(name string, level int, value BorrowValue, shape BorrowShape, parameter bool) *BorrowBinding {
	b := &BorrowBinding{level: level}
	root := &borrowRoot{name: name, level: level, owner: b}
	b.places = []loan{{root: root}}
	if level > 0 {
		b.bound = boundary{known: true, symbol: root}
	}
	b.views = slices.Clone(value.As(shape).views)
	if parameter || len(b.views) == 0 && !shape.HasFields() {
		if parameter {
			root = &borrowRoot{name: name}
		}
		for _, f := range shape {
			b.views = append(b.views, loan{root: root, path: f.Path, field: f.Path, mut: f.Mutable, ref: f.Reference})
		}
	}
	return b
}

// Read includes fields rebound since a reference to the struct was taken.
func (b *BorrowBinding) Read() BorrowValue {
	v := b.BorrowValue
	for _, addr := range b.views {
		if !addr.ref || addr.field != "" || addr.root.owner == nil {
			continue
		}
		for _, field := range addr.root.owner.views {
			if !strings.HasPrefix(field.field, addr.path+".") {
				continue
			}
			field.field = strings.TrimPrefix(field.field, addr.path)
			if !slices.Contains(v.views, field) {
				v.views = append(slices.Clip(v.views), field)
			}
		}
	}
	return v
}

func BorrowConstant(n uint64) BorrowValue {
	// The same proof must hold after conversion to a 32-bit usize.
	return BorrowValue{bound: boundary{known: n <= 1<<32-1, number: n}}
}

// As includes implicit array-to-slice conversion and immutable reborrows.
func (v BorrowValue) As(shape BorrowShape) BorrowValue {
	if len(shape) == 0 {
		return BorrowValue{}
	}
	// Dereferencing a parameter can expose fields whose storage is known
	// only to the caller. Give each field a stable path on that parameter.
	if len(v.views) == 0 && shape.HasFields() {
		for _, p := range v.places {
			if p.root.owner == nil {
				for _, f := range shape {
					v.views = append(v.views, loan{root: p.root, path: p.path + f.Path, field: f.Path, mut: f.Mutable, ref: f.Reference, span: p.span})
				}
			}
		}
	}
	if len(shape) == 1 && shape[0].Path == "" {
		views := v.views
		if len(views) == 0 {
			views = v.places
		}
		v.views = slices.Clone(views)
		for i := range v.views {
			if v.views[i].field == "" {
				v.views[i].mut = shape[0].Mutable
				v.views[i].ref = shape[0].Reference
			}
		}
	}
	return v
}

func (v BorrowValue) Address(mut bool) BorrowValue {
	// A saved endpoint cannot be reused after a possible indirect write.
	if mut && v.bound.symbol != nil {
		v.bound.symbol.addressTaken = true
	}
	out := BorrowValue{views: slices.Clone(v.places)}
	for i := range out.views {
		out.views[i].mut = mut
		out.views[i].ref = true
	}
	out.views = append(out.views, v.views...)
	return out
}

func (v BorrowValue) Field(name string, throughRef bool) BorrowValue {
	prefix := "." + name
	places := v.places
	if throughRef {
		places = v.views
	}
	out := BorrowValue{}
	for _, p := range places {
		if p.field == "" {
			p.path += prefix
			out.places = append(out.places, p)
		}
	}
	for _, p := range v.views {
		if p.field == prefix || strings.HasPrefix(p.field, prefix+".") {
			p.field = strings.TrimPrefix(p.field, prefix)
			out.views = append(out.views, p)
		}
	}
	return out
}

func (v BorrowValue) Element(throughView bool) BorrowValue {
	if throughView {
		var out BorrowValue
		for _, p := range v.views {
			if p.field == "" {
				out.places = append(out.places, p)
			} else {
				out.views = append(out.views, p)
			}
		}
		return out
	}
	return BorrowValue{places: v.places, views: v.views}
}

// ArrayElement starts a new coordinate system for a row of a nested array.
func (v BorrowValue) ArrayElement() BorrowValue {
	v.places = slices.Clone(v.places)
	for i, p := range v.places {
		v.places[i].span = &interval{parent: p.span}
	}
	return v
}

func (v BorrowValue) Slice(lo, hi BorrowValue, mutable bool) BorrowValue {
	v = v.As(BorrowShape{{Mutable: mutable}})
	for i := range v.views {
		p := &v.views[i]
		p.span = &interval{p.span, lo.bound, hi.bound}
	}
	return BorrowValue{views: v.views}
}

func (v BorrowValue) In(field string) BorrowValue {
	out := BorrowValue{views: slices.Clone(v.views)}
	for i := range out.views {
		out.views[i].field = "." + field + out.views[i].field
	}
	return out
}

// Join retains all possible origins across branches.
func (v *BorrowValue) Join(other BorrowValue) {
	for _, p := range other.views {
		if !slices.Contains(v.views, p) {
			v.views = append(v.views, p)
		}
	}
}

func (v BorrowValue) Escapes(level int) bool {
	for _, p := range v.views {
		if p.root.level > level {
			return true
		}
	}
	return false
}

func (v BorrowValue) conflictWith(a loan) string {
	for _, b := range v.views {
		if a.root == b.root && (a.mut || b.mut) && pathsOverlap(a.path, b.path) && !disjoint(a.span, b.span) {
			return fmt.Sprintf("cannot prove that the borrows of %q are disjoint", a.root.name)
		}
	}
	return ""
}

func (v BorrowValue) Conflict(other BorrowValue) string {
	for _, p := range other.views {
		if msg := v.conflictWith(p); msg != "" {
			return msg
		}
	}
	return ""
}

// CallConflict preserves the reference diagnostic for direct address arguments.
// Slice and aggregate conflicts report the failed disjointness proof.
func (v BorrowValue) CallConflict(other BorrowValue, directRef bool) (code, msg string) {
	msg = v.Conflict(other)
	if msg == "" {
		return "", ""
	}
	if directRef && len(v.views) == 1 && len(other.views) == 1 && v.views[0].ref && other.views[0].ref && v.views[0].field == "" && other.views[0].field == "" {
		return "KD3005", msg
	}
	return "KD3002", msg
}

// Store records every possible source of a later read. An assignment can be
// conditional, so dropping the old source here would lose a path through an if.
func (b *BorrowBinding) Store(target, value BorrowValue) string {
	level := b.level
	for _, place := range target.places {
		level = min(level, place.root.level)
	}
	if value.Escapes(level) {
		return "borrowed storage does not live as long as the destination"
	}
	// A direct write changes the index identity. Subsequent reads may still
	// serve as a shared boundary, unless an outstanding reference can write it.
	if sym := b.bound.symbol; sym != nil && !sym.addressTaken && len(target.places) == 1 && target.places[0].path == "" {
		b.bound.symbol = &borrowRoot{name: sym.name, level: sym.level}
	}
	for _, place := range target.places {
		dst := place.root.owner
		if dst == nil {
			dst = b
		}
		for _, old := range dst.views {
			if !pathsOverlap(place.path, old.field) {
				if msg := value.conflictWith(old); msg != "" {
					return msg
				}
			}
		}
		for _, p := range value.views {
			p.field = place.path + p.field
			if !slices.Contains(dst.views, p) {
				dst.views = append(dst.views, p)
			}
		}
	}
	return ""
}

// CheckViewOutput accounts for a call that can rebind fields through a
// mutable reference. A callee may store any compatible input in the destination.
func CheckViewOutput(shape BorrowShape, args []BorrowValue, index int) string {
	if !shape.HasFields() {
		return ""
	}
	var sources BorrowValue
	for i, arg := range args {
		if i != index {
			sources.Join(arg)
		}
	}
	if len(sources.views) == 0 {
		return ""
	}
	for _, dst := range args[index].views {
		if dst.field != "" || !dst.mut {
			continue
		}
		var stored BorrowValue
		for _, f := range shape {
			for _, p := range sources.views {
				if f.Reference != p.ref || f.Mutable && !p.mut {
					continue
				}
				p.field, p.mut = f.Path, f.Mutable
				p.span = &interval{parent: p.span}
				stored.views = append(stored.views, p)
			}
		}
		if stored.Escapes(dst.root.level) {
			return "a mutable view parameter could retain a shorter-lived borrow"
		}
		if owner := dst.root.owner; owner != nil {
			if msg := owner.Store(BorrowValue{places: []loan{dst}}, stored); msg != "" {
				return msg
			}
		}
	}
	return ""
}

// BorrowCallResult conservatively associates each returned view with all borrowed
// inputs. A callee may return a subslice at an unknown offset.
func BorrowCallResult(shape BorrowShape, args []BorrowValue) BorrowValue {
	var out BorrowValue
	for _, f := range shape {
		for _, arg := range args {
			for _, p := range arg.views {
				if f.Mutable && !p.mut {
					continue
				}
				p.field, p.mut, p.ref = f.Path, f.Mutable, f.Reference
				p.span = &interval{parent: p.span}
				out.views = append(out.views, p)
			}
		}
	}
	return out
}

// Allocations in one arena share its lifetime, but have distinct storage.
func (v BorrowValue) Allocation(shape BorrowShape) BorrowValue {
	level := 0
	for _, p := range v.views {
		level = max(level, p.root.level)
	}
	return NewBorrowBinding("allocation", level, BorrowValue{}, shape, false).BorrowValue
}

func (c *checker) recordBorrow(ctx *fnCheckCtx, e Expr, ty, expected ir.Type) {
	values := ctx.borrows
	var v BorrowValue
	switch x := e.(type) {
	case *IdentExpr:
		if b := ctx.scope.lookup(x.Name); b != nil {
			if b.borrow == nil {
				b.borrow = NewBorrowBinding(x.Name, ctx.scope.level, BorrowValue{}, c.borrowShape(ty), false)
			}
			v = b.borrow.Read()
		} else if c.cf.Globals[x.Name] != nil {
			if ctx.globals[x.Name] == nil {
				ctx.globals[x.Name] = NewBorrowBinding(x.Name, 0, BorrowValue{}, c.borrowShape(ty), false)
			}
			v = ctx.globals[x.Name].Read()
		} else if n, ok := c.evalConstInt(e); ok && n >= 0 {
			v = BorrowConstant(uint64(n))
		}
	case *IntLitExpr:
		v = BorrowConstant(x.Val)
	case *ParenExpr:
		v = values[x.Inner]
	case *UnaryExpr:
		switch x.Op {
		case "&", "&mut":
			v = values[x.Operand].Address(x.Op == "&mut")
		case "*":
			v = values[x.Operand].Element(true)
		}
	case *IndexExpr:
		v = values[x.Target].Element(c.cf.ExprTypes[x.Target].Kind == ir.TypeSlice)
		if ty.Kind == ir.TypeArray {
			v = v.ArrayElement()
		}
	case *FieldExpr:
		v = values[x.Target].Field(x.Field, c.cf.ExprTypes[x.Target].Kind == ir.TypeRef)
	case *SliceExpr:
		v = values[x.Target].Slice(values[x.Start], values[x.End], ty.Mutable)
	case *TryExpr:
		v = values[x.Operand]
	case *CastExpr:
		v = values[x.Value].As(c.borrowShape(ty))
	case *ArrayLitExpr:
		v.places = []loan{{root: &borrowRoot{name: "array literal", level: ctx.scope.level}}}
		for _, el := range x.Elems {
			v.Join(values[el])
		}
	case *StructLitExpr:
		if sd := c.cf.Structs[ty.Name]; sd != nil {
			for _, f := range x.Fields {
				field := values[f.Value].As(c.borrowShape(sd.ByName[f.Name].Type))
				if msg := v.Conflict(field); msg != "" {
					c.errf(f.Pos, "KD3002", "use disjoint views for mutable fields", "%s", msg)
				}
				v.Join(field.In(f.Name))
			}
		}
	case *CallExpr:
		v = c.callBorrows(ctx, x, ty)
	case *IfExpr:
		v.Join(values[x.Then.Tail])
		switch el := x.Else.(type) {
		case *Block:
			v.Join(values[el.Tail])
		case *IfExpr:
			v.Join(values[el])
		}
	case *MatchExpr:
		for _, arm := range x.Arms {
			if arm.Block != nil {
				v.Join(values[arm.Block.Tail])
			} else {
				v.Join(values[arm.Expr])
			}
		}
	case *ParExpr:
		v = values[x.Body.Tail]
	}
	if expected.Kind == ir.TypeSlice && ty.Kind == ir.TypeArray {
		v = v.As(c.borrowShape(expected))
	}
	if len(v.places) > 0 || len(v.views) > 0 || v.bound.known {
		values[e] = v
	}
}

func (c *checker) callBorrows(ctx *fnCheckCtx, call *CallExpr, ty ir.Type) BorrowValue {
	values := ctx.borrows
	args := make([]BorrowValue, 0, len(call.Args)+1)
	if sc, ok := call.Callee.(*ScopedIdentExpr); ok && sc.FullName() == "arena::alloc_bytes" && len(call.Args) > 0 {
		return values[call.Args[0]].Allocation(c.borrowShape(ty))
	}
	sig := c.cf.FnSigs[c.cf.CallTargets[call]]
	if id, ok := call.Callee.(*IdentExpr); ok && sig == nil {
		sig = c.cf.FnSigs[id.Name]
	}
	if fe, ok := call.Callee.(*FieldExpr); ok {
		recv := values[fe.Target]
		rt := c.cf.ExprTypes[fe.Target]
		if _, method := c.cf.MethodCalls[call]; !method && fe.Field == "as_bytes" && rt.IsByteArray() {
			return recv.Slice(BorrowConstant(0), BorrowConstant(uint64(rt.ArrayLen)), false)
		}
		if (rt.Kind == ir.TypeArray || rt.Kind == ir.TypeSlice) && len(call.Args) == 1 {
			switch fe.Field {
			case "split_at_mut_left":
				return recv.Slice(BorrowConstant(0), values[call.Args[0]], true)
			case "split_at_mut_right":
				return recv.Slice(values[call.Args[0]], BorrowValue{}, true)
			}
		}
		if (rt.Kind == ir.TypeArena || rt.Kind == ir.TypeRef && rt.Elem != nil && rt.Elem.Kind == ir.TypeArena) && ty.Kind == ir.TypeSlice {
			return recv.Allocation(c.borrowShape(ty))
		}
		if method, ok := c.cf.MethodCalls[call]; ok {
			sig = c.cf.FnSigs[method.Target]
			if method.SelfMode == "addr" || method.SelfMode == "addr_mut" {
				recv = recv.Address(method.SelfTy.Mutable)
			}
		}
		args = append(args, recv)
	}
	for _, arg := range call.Args {
		v := values[arg]
		at := c.cf.ExprTypes[arg]
		if sig != nil && len(args) < len(sig.Params) {
			param := sig.Params[len(args)].Type
			v = v.As(c.borrowShape(param))
			if id, ok := call.Callee.(*IdentExpr); ok && param.Kind == ir.TypeRef && param.Mutable && param.Elem != nil && c.borrowShape(*param.Elem).HasFields() && c.outputOnly(id.Name, len(args), 0) {
				v = v.OutputOnly()
			}
		}
		_, direct := unwrapParens(arg).(*UnaryExpr)
		for _, prev := range args {
			if code, msg := prev.CallConflict(v, direct && at.Kind == ir.TypeRef); msg != "" {
				c.errf(arg.ExprPos(), code, "pass disjoint fields or slices with a shared boundary", "%s", msg)
				break
			}
		}
		args = append(args, v)
	}
	if sig != nil && len(args) == len(sig.Params) {
		for i, param := range sig.Params {
			t := param.Type
			if t.Kind == ir.TypeRef && t.Mutable && t.Elem != nil {
				if msg := CheckViewOutput(c.borrowShape(*t.Elem), args, i); msg != "" {
					c.errf(call.Pos, "KD3002", "keep the destination and its views in the same scope", "%s", msg)
				}
			}
		}
	}
	return BorrowCallResult(c.borrowShape(ty), args)
}

func (c *checker) checkBorrowStore(ctx *fnCheckCtx, s *AssignStmt, ty ir.Type) {
	name := rootIdent(s.Target)
	b := ctx.scope.lookup(name)
	v := ctx.borrows[s.Value].As(c.borrowShape(ty))
	if b == nil {
		if len(v.views) > 0 && c.cf.Globals[name] != nil {
			c.errf(s.Pos, "KD3002", "keep the view in a local binding", "cannot store a borrowed view in global %q", name)
		}
		return
	}
	if b.borrow != nil {
		if msg := b.borrow.Store(ctx.borrows[s.Target], v); msg != "" {
			c.errf(s.Pos, "KD3002", "keep views local and mutable fields disjoint", "%s in assignment to %q", msg, name)
		}
	}
}

// OutputOnly borrows the destination itself. Its previous fields are never
// accessed by a function that only initializes them.
func (v BorrowValue) OutputOnly() BorrowValue {
	v.views = slices.DeleteFunc(slices.Clone(v.views), func(p loan) bool { return p.field != "" })
	return v
}

// Prove a parameter is used only for plain field stores or passed on to
// another initializer. A dereference, indexed write or other use loses proof.
func (c *checker) outputOnly(name string, index, depth int) bool {
	if depth > 8 {
		return false
	}
	var fn *FnDecl
	for _, f := range c.cf.File.Funcs {
		if f.Name == name && f.Receiver == nil {
			fn = f
			break
		}
	}
	if fn == nil || fn.Body == nil || index >= len(fn.Params) || fn.Body.Tail != nil {
		return false
	}
	param := fn.Params[index].Name
	directField := func(e Expr) bool {
		f, ok := e.(*FieldExpr)
		if !ok {
			return false
		}
		id, ok := f.Target.(*IdentExpr)
		return ok && id.Name == param
	}
	outer := map[string]ir.Type{param: ir.TyAny}
	access := map[string]*parAccess{}
	wrote := false
	for _, st := range fn.Body.Stmts {
		if s, ok := st.(*AssignStmt); ok && s.Op == "=" && directField(s.Target) {
			collectParExprAccess(s.Value, outer, nil, access)
			wrote = true
			continue
		}
		if s, ok := st.(*ExprStmt); ok {
			if call, ok := s.Expr.(*CallExpr); ok {
				if callee, ok := call.Callee.(*IdentExpr); ok {
					for i, a := range call.Args {
						addr, ok := a.(*UnaryExpr)
						if ok && addr.Op == "&mut" && directField(addr.Operand) && c.outputOnly(callee.Name, i, depth+1) {
							wrote = true
							continue
						}
						collectParExprAccess(a, outer, nil, access)
					}
					continue
				}
			}
		}
		collectParStmtAccess(st, outer, map[string]bool{}, access)
	}
	return wrote && access[param] == nil
}
