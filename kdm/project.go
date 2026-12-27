package kdm

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

func needsProjection(fn *ir.Func) bool {
	for _, p := range fn.Params {
		if p.Type.Kind == ir.TypeStruct || p.Type.Kind == ir.TypeEnum {
			return true
		}
	}
	return fn.Ret.Kind == ir.TypeStruct || fn.Ret.Kind == ir.TypeResult || fn.Ret.Kind == ir.TypeEnum
}

func findEnum(mod *ir.Module, name string) *ir.EnumDef {
	for _, ed := range mod.Enums {
		if ed.Name == name {
			return ed
		}
	}
	return nil
}

// Aggregate values in MIRI refer to a single interpreter's allocation table.
// Materialize argument fields and project return fields inside that interpreter,
// never carrying an allocation ID from one EvalMIRI invocation to another.
type projection struct {
	mod    ir.Module
	params []ir.Local
	args   []verify.MiriValue
}

func (p *projection) argument(v Value, ty ir.Type) ir.Expr {
	switch ty.Kind {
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
				arg := p.argument(value, f.Type)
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
		if !ok || len(v.Payload) != len(variant.PayloadTypes) {
			return nil
		}
		lit := &ir.MakeEnum{Ty: ty, EnumName: ty.Name, Variant: v.Variant, Tag: variant.Discriminant}
		for i, val := range v.Payload {
			a := p.argument(val, variant.PayloadTypes[i])
			if a == nil {
				return nil
			}
			lit.Payload = append(lit.Payload, a)
		}
		return lit
	}
	id := len(p.args)
	p.params = append(p.params, ir.Local{ID: id, Type: ty, IsParam: true})
	p.args = append(p.args, valueToMiri(v, ty))
	return &ir.LocalGet{LocalID: id, Ty: ty}
}

func (p *projection) scalar(e ir.Expr) (Value, bool) {
	fn := &ir.Func{Name: "$project", Params: p.params, Ret: e.Type(), Body: []ir.Stmt{&ir.Return{Val: e}}}
	p.mod.Funcs[len(p.mod.Funcs)-1] = fn
	r, err := verify.EvalMIRI(&p.mod, fn.Name, p.args, verify.MiriConfig{MaxSteps: 100000})
	if err != nil || r == nil || !r.OK {
		return NullVal(), false
	}
	v := miriToValue(r.Value, e.Type())
	return v, v.Kind != ValNull
}

func (p *projection) value(e ir.Expr) (Value, bool) {
	ty := e.Type()
	switch ty.Kind {
	case ir.TypeStruct, ir.TypeResult:
		var names []string
		if ty.Kind == ir.TypeResult {
			names = []string{"err", "val"}
		} else {
			for _, sd := range p.mod.Structs {
				if sd.Name == ty.Name {
					for _, f := range sd.Fields {
						names = append(names, f.Name)
					}
				}
			}
		}
		fields := make(map[string]Value, len(names))
		for _, name := range names {
			t, off, ok := fieldType(&p.mod, ty, name)
			if !ok || t.Kind == ir.TypeVoid {
				continue
			}
			if ty.Kind == ir.TypeResult && name == "val" && fields["err"].Int != 0 {
				break
			}
			v, ok := p.value(&ir.FieldGet{Base: e, Field: name, Ty: t, Offset: off})
			if !ok {
				return NullVal(), false
			}
			fields[name] = v
		}
		return StructVal(fields), true
	case ir.TypeEnum:
		ed := findEnum(&p.mod, ty.Name)
		if ed == nil {
			return NullVal(), false
		}
		tag, ok := p.scalar(&ir.TagOf{Val: e, Ty: ir.TyI64})
		if !ok {
			return NullVal(), false
		}
		for _, variant := range ed.Variants {
			if variant.Discriminant != tag.Int {
				continue
			}
			payload := &ir.FieldGet{Base: &ir.FieldGet{Base: e, Field: "payload"}, Field: variant.Name}
			values := make([]Value, len(variant.PayloadTypes))
			for i, t := range variant.PayloadTypes {
				val, ok := p.value(&ir.FieldGet{Base: payload, Field: fmt.Sprintf("f%d", i), Ty: t})
				if !ok {
					return NullVal(), false
				}
				values[i] = val
			}
			return VariantVal(variant.Name, values...), true
		}
		return NullVal(), false
	}
	return p.scalar(e)
}

func evalProjected(km *KDModule, fn *ir.Func, args []Value) (Value, bool) {
	p := projection{mod: *km.Module}
	p.mod.Funcs = append(km.Module.Funcs[:len(km.Module.Funcs):len(km.Module.Funcs)], nil)
	call := &ir.Call{FuncName: fn.Name, Ty: fn.Ret}
	for i, v := range args {
		arg := p.argument(v, fn.Params[i].Type)
		if arg == nil {
			return NullVal(), false
		}
		call.Args = append(call.Args, arg)
	}
	return p.value(call)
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
		if !ok || len(v.PayloadTypes) != len(arm.BindVars) {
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
	structs := map[string]*ir.StructDef{}
	enums := map[string]*ir.EnumDef{}
	for _, def := range mod.Structs {
		structs[def.Name] = def
	}
	for _, def := range mod.Enums {
		enums[def.Name] = def
	}
	for _, arm := range node.Arms {
		variant := ed.ByName[arm.Variant]
		sub := *c
		sub.locals = map[string]localInfo{}
		var body []ir.Stmt
		var offset uint32
		for i, name := range arm.BindVars {
			t := variant.PayloadTypes[i]
			size, align, ok := ir.TypeSizeAlign(t, 4, structs, enums)
			if !ok {
				return nil, fmt.Errorf("unknown match payload layout for %s", name)
			}
			offset = ir.AlignUp(offset, align)
			union := &ir.FieldGet{Base: local, Field: "payload", Offset: ir.AlignUp(ed.TagSize, variant.PayloadAlign), Ty: t}
			data := &ir.FieldGet{Base: union, Field: variant.Name, Ty: t}
			id := len(fn.Locals)
			fn.Locals = append(fn.Locals, ir.Local{ID: id, Name: name, Type: t})
			sub.locals[name] = localInfo{id: id, ty: t}
			body = append(body, &ir.LocalSet{LocalID: id, Val: &ir.FieldGet{Base: data, Field: fmt.Sprintf("f%d", i), Offset: offset, Ty: t}})
			offset += size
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
