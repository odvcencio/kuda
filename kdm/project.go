package kdm

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func needsProjection(fn *ir.Func) bool {
	aggregate := func(t ir.Type) bool {
		switch t.Kind {
		case ir.TypeStruct, ir.TypeEnum, ir.TypeArray, ir.TypeSlice, ir.TypeResult, ir.TypeOptional:
			return true
		}
		return false
	}
	for _, p := range fn.Params {
		if aggregate(p.Type) {
			return true
		}
	}
	return aggregate(fn.Ret)
}

func findEnum(mod *ir.Module, name string) *ir.EnumDef {
	for _, ed := range mod.Enums {
		if ed.Name == name {
			return ed
		}
	}
	return nil
}

// Build the arguments inside the same evaluation as the call. Only
// scalar inputs and an owned result tree cross the interpreter boundary.
type projection struct {
	mod       ir.Module
	params    []ir.Local
	args      []verify.MiriValue
	remaining int
}

// Bound the work before building literals. Props may contain large lists
// or recursive host data. The interpreter separately meters execution
// and the copy of its result.
func (p *projection) argument(v Value, ty ir.Type, depth int) ir.Expr {
	if p.remaining <= 0 || depth > 128 {
		return nil
	}
	p.remaining--
	switch ty.Kind {
	case ir.TypeArray, ir.TypeSlice:
		if v.Kind != ValList || ty.Elem == nil || ty.Mutable || len(v.List) > p.remaining ||
			ty.Kind == ir.TypeArray && uint64(ty.ArrayLen) != uint64(len(v.List)) {
			return nil
		}
		lit := &ir.ArrayLit{Ty: ir.ArrayOf(*ty.Elem, uint32(len(v.List))), Elems: make([]ir.Expr, 0, len(v.List))}
		for _, child := range v.List {
			arg := p.argument(child, *ty.Elem, depth+1)
			if arg == nil {
				return nil
			}
			lit.Elems = append(lit.Elems, arg)
		}
		if ty.Kind == ir.TypeSlice {
			return &ir.SliceSub{Slice: lit, Start: &ir.ConstInt{Ty: ir.TyUsize}, Ty: ty}
		}
		return lit
	case ir.TypeResult, ir.TypeOptional, ir.TypeRef, ir.TypePtr:
		return nil
	case ir.TypeStruct:
		if v.Kind != ValFields {
			return nil
		}
		for _, sd := range p.mod.Structs {
			if sd.Name != ty.Name {
				continue
			}
			lit := &ir.StructLit{StructName: sd.Name, Ty: ty}
			for _, f := range sd.Fields {
				value, ok := v.Fields[f.Name]
				if !ok {
					return nil
				}
				arg := p.argument(value, f.Type, depth+1)
				if arg == nil {
					return nil
				}
				lit.Fields = append(lit.Fields, ir.StructLitField{Name: f.Name, Val: arg})
			}
			return lit
		}
		return nil
	case ir.TypeEnum:
		ed := findEnum(&p.mod, ty.Name)
		if ed == nil || v.Kind != ValVariant {
			return nil
		}
		variant, ok := ed.ByName[v.Variant]
		if !ok {
			return nil
		}
		members := variant.Members()
		if len(v.Payload) != len(members) {
			return nil
		}
		lit := &ir.MakeEnum{Ty: ty, EnumName: ty.Name, Variant: v.Variant, Tag: variant.Discriminant}
		for i, val := range v.Payload {
			a := p.argument(val, members[i].Type, depth+1)
			if a == nil {
				return nil
			}
			lit.Payload = append(lit.Payload, a)
		}
		return lit
	}
	if v.Kind == ValFields || v.Kind == ValList || v.Kind == ValVariant {
		return nil
	}
	id := len(p.args)
	p.params = append(p.params, ir.Local{ID: id, Type: ty, IsParam: true})
	p.args = append(p.args, valueToMiri(v, ty))
	return &ir.LocalGet{LocalID: id, Ty: ty}
}

// Reconstruct KDM values from one completed call. Enum payloads use
// their declared names when present, otherwise their positional names.
func projectedValue(mod *ir.Module, data verify.MiriSnapshot) (Value, bool) {
	ty := data.Value.Ty
	switch ty.Kind {
	case ir.TypeStruct, ir.TypeResult, ir.TypeOptional:
		fields := make(map[string]Value, len(data.Fields))
		for name, item := range data.Fields {
			if item.Value.Kind == verify.MiriVoid {
				continue
			}
			child, ok := projectedValue(mod, item)
			if !ok {
				return NullVal(), false
			}
			fields[name] = child
		}
		return StructVal(fields), true
	case ir.TypeEnum:
		ed := findEnum(mod, ty.Name)
		if ed == nil {
			return NullVal(), false
		}
		for _, variant := range ed.Variants {
			if variant.Discriminant != data.Value.Discrim {
				continue
			}
			members := variant.Members()
			values := make([]Value, len(members))
			for i := range values {
				name := members[i].Name
				item, ok := data.Fields[name]
				if !ok {
					return NullVal(), false
				}
				if values[i], ok = projectedValue(mod, item); !ok {
					return NullVal(), false
				}
			}
			return VariantVal(variant.Name, values...), true
		}
		return NullVal(), false
	case ir.TypeArray, ir.TypeSlice:
		items := make([]Value, len(data.Items))
		for i, elem := range data.Items {
			v, ok := projectedValue(mod, elem)
			if !ok {
				return NullVal(), false
			}
			items[i] = v
		}
		return ListVal(items...), true
	}
	v := miriToValue(data.Value, ty)
	return v, v.Kind != ValNull
}

func evalProjected(km *KDModule, fn *ir.Func, args []Value) (Value, bool) {
	p := projection{mod: *km.Module, remaining: kdCallBudget}
	call := &ir.Call{FuncName: fn.Name, Ty: fn.Ret}
	for i, v := range args {
		arg := p.argument(v, fn.Params[i].Type, 0)
		if arg == nil {
			return NullVal(), false
		}
		call.Args = append(call.Args, arg)
	}
	entry := &ir.Func{Name: "$project", Params: p.params, Ret: fn.Ret, Body: []ir.Stmt{&ir.Return{Val: call}}}
	p.mod.Funcs = append(km.Module.Funcs[:len(km.Module.Funcs):len(km.Module.Funcs)], entry)
	res, err := verify.EvalMIRI(&p.mod, entry.Name, p.args, verify.MiriConfig{MaxSteps: kdCallBudget, CopyResult: true})
	if err != nil || res == nil || !res.OK || res.Snapshot == nil {
		return NullVal(), false
	}
	return projectedValue(&p.mod, *res.Snapshot)
}

func (c *checkCtx) checkEnumMatch(n *MatchNode) {
	var ed *ir.EnumDef
	if call, ok := n.Expr.(*CallExpr); ok {
		if km, fn, ok := lookupKDCall(c.file.KDModules, call.Callee); ok && fn.Ret.Kind == ir.TypeEnum {
			ed = findEnum(km.Module, fn.Ret.Name)
		}
	}
	if ed == nil {
		typ := c.inferExprType(n.Expr)
		alias, name, qualified := strings.Cut(typ, ".")
		if !qualified {
			name = typ
			alias = localModuleName(n.Span.File)
		}
		if km := c.file.KDModules[alias]; km != nil {
			ed = findEnum(km.Module, name)
		}
	}
	if ed == nil {
		return
	}
	n.enum = ed
	seen := map[string]bool{}
	wildcard := false
	for _, arm := range n.Arms {
		if wildcard || seen[arm.Variant] {
			c.add("KD6009", "error", arm.Span, "unreachable match arm", "Remove the duplicate arm or put the wildcard last.")
			continue
		}
		if arm.Wildcard {
			wildcard = true
			continue
		}
		v, ok := ed.ByName[arm.Variant]
		if !ok || len(v.Members()) != len(arm.BindVars) {
			c.add("KD6009", "error", arm.Span, fmt.Sprintf("invalid %s pattern %q", ed.Name, arm.Variant), "Match the declared variant and payload.")
		}
		seen[arm.Variant] = true
	}
	if wildcard {
		return
	}
	for _, v := range ed.Variants {
		if !seen[v.Name] {
			c.add("KD6009", "error", n.Span, fmt.Sprintf("non-exhaustive match on %s, missing %s", ed.Name, v.Name), "Add the missing arm or a final wildcard.")
		}
	}
}

// A reactive text match is one patch binding regardless of arm count.
// Evaluate the scrutinee once, then load only the selected tuple payload.
func (c *mirLowerCtx) matchText(binding IslandBinding, subject ir.Expr) (ir.Expr, error) {
	mod := c.linker.islandMod
	node := binding.match
	ed := node.enum
	if subject.Type().Kind != ir.TypeEnum || subject.Type().Name != ed.Name {
		return nil, fmt.Errorf("expected enum %s in reactive match", ed.Name)
	}
	fn := &ir.Func{Name: fmt.Sprintf("__kd_match_%d", binding.Index), Targets: ir.TargetWasm32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Locals:      []ir.Local{{ID: 0, Name: "subject", Type: subject.Type()}}}
	local := &ir.LocalGet{LocalID: 0, Ty: subject.Type()}
	sw := &ir.Switch{Scrutinee: &ir.TagOf{Val: local, Ty: ir.Type{Kind: ed.Repr}}}
	fn.Body = []ir.Stmt{&ir.LocalSet{LocalID: 0, Val: subject}, sw}
	for _, arm := range node.Arms {
		variant := ed.ByName[arm.Variant]
		sub := *c
		sub.locals = map[string]localInfo{}
		var body []ir.Stmt
		fields := variant.Members()
		for i, name := range arm.BindVars {
			if i >= len(fields) {
				return nil, fmt.Errorf("unknown match payload layout for %s", name)
			}
			t, offset := fields[i].Type, fields[i].Offset
			union := &ir.FieldGet{Base: local, Field: "payload", Offset: ed.PayloadOffset(), Ty: t}
			data := &ir.FieldGet{Base: union, Field: variant.Name, Ty: t}
			id := len(fn.Locals)
			fn.Locals = append(fn.Locals, ir.Local{ID: id, Name: name, Type: t})
			sub.locals[name] = localInfo{id: id, ty: t}
			body = append(body, &ir.LocalSet{LocalID: id, Val: &ir.FieldGet{Base: data, Field: fields[i].Name, Offset: offset, Ty: t}})
		}
		var val ir.Expr
		if len(arm.Body) == 1 {
			switch x := arm.Body[0].(type) {
			case *TextNode:
				val = &ir.ConstStr{Val: x.Text}
			case *ExprNode:
				val = sub.lowerExpr(x.Expr, 0)
			}
		}
		if sub.err != nil {
			return nil, sub.err
		}
		if val == nil {
			return nil, fmt.Errorf("reactive @match arms must each render one text value")
		}
		if val.Type().Kind != ir.TypeStr && val.Type().Kind != ir.TypeBool {
			val = coerceIRType(val, ir.TyI64)
		}
		if fn.Ret.Kind != ir.TypeInvalid && fn.Ret.Kind != val.Type().Kind {
			return nil, fmt.Errorf("inconsistent reactive @match arm types")
		}
		fn.Ret = val.Type()
		body = append(body, &ir.Return{Val: val})
		if arm.Wildcard {
			sw.Default = body
		} else {
			sw.Cases = append(sw.Cases, ir.SwitchCase{TagValues: []int64{variant.Discriminant}, Body: body})
		}
	}
	mod.Funcs = append(mod.Funcs, fn)
	return &ir.Call{FuncName: fn.Name, Ty: fn.Ret}, nil
}
