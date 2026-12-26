package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// genericInstInfo tracks the template base name and concrete type arguments
// from which a monomorphized struct or enum was instantiated.
type genericInstInfo struct {
	base string
	args []ir.Type
}

// mangleType produces a deterministic, C-identifier-safe name segment for t.
func mangleType(t ir.Type) string {
	switch t.Kind {
	case ir.TypeSlice:
		if t.Elem == nil {
			return "slice_void"
		}
		if t.Mutable {
			return "slice_mut_" + mangleType(*t.Elem)
		}
		return "slice_" + mangleType(*t.Elem)
	case ir.TypeArray:
		if t.Elem == nil {
			return fmt.Sprintf("arr%d_void", t.ArrayLen)
		}
		return fmt.Sprintf("arr%d_%s", t.ArrayLen, mangleType(*t.Elem))
	case ir.TypePtr:
		if t.Elem == nil {
			return "ptr_void"
		}
		if t.Mutable {
			return "ptr_mut_" + mangleType(*t.Elem)
		}
		return "ptr_" + mangleType(*t.Elem)
	case ir.TypeRef:
		if t.Elem == nil {
			return "ref_void"
		}
		if t.Mutable {
			return "ref_mut_" + mangleType(*t.Elem)
		}
		return "ref_" + mangleType(*t.Elem)
	case ir.TypeOptional:
		if t.Elem == nil {
			return "opt_void"
		}
		return "opt_" + mangleType(*t.Elem)
	case ir.TypeResult:
		if t.Elem == nil {
			return "res_void"
		}
		s := "res_" + mangleType(*t.Elem)
		if t.ErrType != nil {
			s += "_" + mangleType(*t.ErrType)
		}
		return s
	case ir.TypeIdx:
		if t.Elem == nil {
			return "idx_void"
		}
		return "idx_" + mangleType(*t.Elem)
	case ir.TypeChan:
		if t.Elem == nil {
			return "chan_void"
		}
		return "chan_" + mangleType(*t.Elem)
	case ir.TypeStruct, ir.TypeEnum:
		return sanitizeIdent(t.Name)
	default:
		if t.Name != "" {
			return sanitizeIdent(t.Name)
		}
		return sanitizeIdent(t.Kind.String())
	}
}

func mangleGenericName(base string, args []ir.Type) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = mangleType(a)
	}
	return sanitizeIdent(base) + "__" + strings.Join(parts, "__")
}

// typeToTypeRef converts a resolved ir.Type back into an AST TypeRef for
// template AST substitution during monomorphization.
func typeToTypeRef(t ir.Type, pos ir.Pos) *TypeRef {
	switch t.Kind {
	case ir.TypeSlice:
		if t.Elem != nil {
			return &TypeRef{Pos: pos, Kind: "slice", Mutable: t.Mutable, Elem: typeToTypeRef(*t.Elem, pos)}
		}
		return &TypeRef{Pos: pos, Kind: "slice", Mutable: t.Mutable, Elem: &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}}
	case ir.TypeArray:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}
		}
		return &TypeRef{Pos: pos, Kind: "array", ArrayLen: t.ArrayLen, Elem: elem}
	case ir.TypePtr:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}
		}
		return &TypeRef{Pos: pos, Kind: "ptr", Mutable: t.Mutable, Elem: elem}
	case ir.TypeRef:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}
		}
		return &TypeRef{Pos: pos, Kind: "ref", Mutable: t.Mutable, Elem: elem}
	case ir.TypeOptional:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}
		}
		return &TypeRef{Pos: pos, Kind: "opt", Elem: elem}
	case ir.TypeResult:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "void"}
		}
		return &TypeRef{Pos: pos, Kind: "err", Elem: elem}
	case ir.TypeIdx:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}
		}
		return &TypeRef{Pos: pos, Kind: "generic", Name: "Idx", Args: []*TypeRef{elem}}
	case ir.TypeChan:
		var elem *TypeRef
		if t.Elem != nil {
			elem = typeToTypeRef(*t.Elem, pos)
		} else {
			elem = &TypeRef{Pos: pos, Kind: "prim", Name: "u8"}
		}
		return &TypeRef{Pos: pos, Kind: "chan", Elem: elem}
	case ir.TypeStruct, ir.TypeEnum:
		return &TypeRef{Pos: pos, Kind: "named", Name: t.Name}
	default:
		name := t.Name
		if name == "" {
			name = t.Kind.String()
		}
		return &TypeRef{Pos: pos, Kind: "prim", Name: name}
	}
}

func (c *checker) instantiateGenericStruct(name string, args []ir.Type, pos ir.Pos) ir.Type {
	sd, ok := c.genericStructs[name]
	if !ok {
		return ir.StructType(name)
	}
	if len(args) != len(sd.TypeParams) {
		c.errf(pos, "KD2501", "", "generic struct %s expects %d type argument(s), got %d", name, len(sd.TypeParams), len(args))
		return ir.TyInvalid
	}
	mangled := mangleGenericName(name, args)
	if _, exists := c.cf.Structs[mangled]; exists {
		return ir.StructType(mangled)
	}
	// Cycle guard for recursive instantiations.
	if c.instantiating[mangled] {
		c.errf(pos, "KD2504", "break recursive value cycles using Idx<T> or *T",
			"infinite generic struct instantiation cycle for %s", mangled)
		return ir.TyInvalid
	}
	c.instantiating[mangled] = true
	defer delete(c.instantiating, mangled)

	subst := make(map[string]ir.Type, len(sd.TypeParams))
	for i, tp := range sd.TypeParams {
		subst[tp] = args[i]
	}

	repr, wireSize, wireAlign := c.parseStructRepr(sd)
	def := &ir.StructDef{
		Name:      mangled,
		Pub:       sd.Pub,
		Pos:       sd.Pos,
		Repr:      repr,
		WireSize:  wireSize,
		WireAlign: wireAlign,
		Derives:   extractDerives(sd.Attrs),
	}
	c.cf.Structs[mangled] = def
	c.cf.StructOrder = append(c.cf.StructOrder, def)
	c.structMeta[mangled] = genericInstInfo{base: name, args: append([]ir.Type(nil), args...)}

	prevEnv := c.typeParamEnv
	c.typeParamEnv = subst
	seen := make(map[string]bool, len(sd.Fields))
	for _, fd := range sd.Fields {
		if seen[fd.Name] {
			c.errf(fd.Pos, "KD2004", "", "duplicate field %q in struct %s", fd.Name, mangled)
			continue
		}
		seen[fd.Name] = true
		ft := c.resolveType(fd.TypeRef)
		if ft.Kind == ir.TypeRef {
			c.errf(fd.Pos, "KD3001", "use owned values, 4-byte Idx<T> slab indices, or pass &T as a function parameter instead",
				"second-class borrowed reference %s cannot be stored in struct field %s.%s", ft, mangled, fd.Name)
		}
		fl := ir.FieldLayout{
			Name: fd.Name,
			Pub:  fd.Pub,
			Type: ft,
		}
		if fd.Default != nil {
			fl.HasDefault = true
			if v, ok := c.evalConstInt(fd.Default); ok {
				fl.DefaultU64 = uint64(v)
			} else if sl, ok := fd.Default.(*StringLitExpr); ok {
				fl.DefaultBytes = []byte(sl.Val)
			}
		}
		def.Fields = append(def.Fields, fl)
	}
	c.typeParamEnv = prevEnv

	if err := def.ComputeLayout(c.cf.PtrSize, c.cf.Structs, c.cf.Enums); err != nil {
		c.errf(pos, "KD2201", "", "%v", err)
	}
	c.registerStructDeriveSigs(def)
	return ir.StructType(mangled)
}

func (c *checker) instantiateGenericEnum(name string, args []ir.Type, pos ir.Pos) ir.Type {
	ed, ok := c.genericEnums[name]
	if !ok {
		return ir.EnumType(name, ir.TypeU8)
	}
	if len(args) != len(ed.TypeParams) {
		c.errf(pos, "KD2501", "", "generic enum %s expects %d type argument(s), got %d", name, len(ed.TypeParams), len(args))
		return ir.TyInvalid
	}
	mangled := mangleGenericName(name, args)
	if existing, exists := c.cf.Enums[mangled]; exists {
		return ir.EnumType(mangled, existing.Repr)
	}
	if c.instantiating[mangled] {
		c.errf(pos, "KD2504", "break recursive enum cycles using Idx<T> or *T",
			"infinite generic enum instantiation cycle for %s", mangled)
		return ir.TyInvalid
	}
	c.instantiating[mangled] = true
	defer delete(c.instantiating, mangled)

	repr := ir.TypeU8
	if ed.Repr != "" {
		if t, ok := ir.LookupPrimitive(ed.Repr); ok && t.IsInteger() {
			repr = t.Kind
		}
	}
	for _, a := range ed.Attrs {
		if a.Name == "repr" && len(a.Args) > 0 {
			if t, ok := ir.LookupPrimitive(a.Args[0].Value); ok && t.IsInteger() {
				repr = t.Kind
			}
		}
	}

	def := &ir.EnumDef{
		Name:    mangled,
		Pub:     ed.Pub,
		Pos:     ed.Pos,
		Repr:    repr,
		Derives: extractDerives(ed.Attrs),
	}
	c.cf.Enums[mangled] = def
	c.cf.EnumOrder = append(c.cf.EnumOrder, def)
	c.enumMeta[mangled] = genericInstInfo{base: name, args: append([]ir.Type(nil), args...)}

	subst := make(map[string]ir.Type, len(ed.TypeParams))
	for i, tp := range ed.TypeParams {
		subst[tp] = args[i]
	}

	prevEnv := c.typeParamEnv
	c.typeParamEnv = subst
	var nextDisc int64
	for _, vd := range ed.Variants {
		disc := nextDisc
		if vd.Discriminant != nil {
			if v, ok := c.evalConstInt(vd.Discriminant); ok {
				disc = v
			} else {
				c.errf(vd.Pos, "KD2003", "", "enum %s::%s discriminant must be a constant integer", mangled, vd.Name)
			}
		}
		nextDisc = disc + 1
		v := ir.EnumVariant{Name: vd.Name, Discriminant: disc}
		for _, tt := range vd.TupleTypes {
			pt := c.resolveType(tt)
			if pt.Kind == ir.TypeRef {
				c.errf(tt.Pos, "KD3001", "store owned values, Arena indices Idx<T>, or copy scalars instead",
					"second-class reference %s cannot be stored inside enum %s::%s", pt, mangled, vd.Name)
			}
			v.PayloadTypes = append(v.PayloadTypes, pt)
		}
		for _, rf := range vd.RecordFields {
			ft := c.resolveType(rf.TypeRef)
			if ft.Kind == ir.TypeRef {
				c.errf(rf.Pos, "KD3001", "store owned values or Idx<T> instead of borrowed references in enums",
					"second-class reference %s cannot be stored in field %s of %s::%s", ft, rf.Name, mangled, vd.Name)
			}
			v.PayloadFields = append(v.PayloadFields, ir.FieldLayout{Name: rf.Name, Pub: rf.Pub, Type: ft})
		}
		def.Variants = append(def.Variants, v)
	}
	c.typeParamEnv = prevEnv

	if err := def.ComputeLayout(c.cf.PtrSize, c.cf.Structs, c.cf.Enums); err != nil {
		c.errf(pos, "KD2203", "", "%v", err)
	}
	c.registerEnumDeriveSigs(def)
	return ir.EnumType(mangled, def.Repr)
}

func (c *checker) instantiateGenericAlias(name string, args []ir.Type, pos ir.Pos) ir.Type {
	ad, ok := c.genericAliases[name]
	if !ok {
		return ir.StructType(name)
	}
	if len(args) != len(ad.TypeParams) {
		c.errf(pos, "KD2501", "", "generic type alias %s expects %d type argument(s), got %d", name, len(ad.TypeParams), len(args))
		return ir.TyInvalid
	}
	subst := make(map[string]ir.Type, len(ad.TypeParams))
	for i, tp := range ad.TypeParams {
		subst[tp] = args[i]
	}
	prevEnv := c.typeParamEnv
	c.typeParamEnv = subst
	res := c.resolveType(ad.TypeRef)
	c.typeParamEnv = prevEnv
	return res
}

// unifyTypeRef infers bindings for typeParams by structurally unifying template pat
// against concrete type actual. Conflicts are reported as KD2502.
func (c *checker) unifyTypeRef(pat *TypeRef, actual ir.Type, paramSet map[string]bool, bindings map[string]ir.Type, pos ir.Pos) {
	if pat == nil || actual.Kind == ir.TypeInvalid || actual.Kind == ir.TypeAny {
		return
	}
	switch pat.Kind {
	case "named":
		if paramSet[pat.Name] {
			if prev, exists := bindings[pat.Name]; exists {
				if !prev.Equal(actual) {
					// Keep integer/float precision refinement if one side is default literal type?
					// Only treat mismatched distinct types as conflict.
					if prev.IsInteger() && actual.IsInteger() {
						return
					}
					if prev.IsFloat() && actual.IsFloat() {
						return
					}
					c.errf(pos, "KD2502", "ensure all arguments for type parameter "+pat.Name+" share the same type",
						"conflicting inferred types for type parameter %s: %s vs %s", pat.Name, prev, actual)
				}
				return
			}
			bindings[pat.Name] = actual
		}
	case "slice":
		if actual.Kind == ir.TypeSlice && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		} else if actual.Kind == ir.TypeArray && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "array":
		if actual.Kind == ir.TypeArray && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "ptr":
		if actual.Kind == ir.TypePtr && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "ref":
		if actual.Kind == ir.TypeRef && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "opt":
		if actual.Kind == ir.TypeOptional && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "err":
		if actual.Kind == ir.TypeResult && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "chan":
		if actual.Kind == ir.TypeChan && actual.Elem != nil {
			c.unifyTypeRef(pat.Elem, *actual.Elem, paramSet, bindings, pos)
		}
	case "generic":
		if pat.Name == "Idx" && len(pat.Args) == 1 && actual.Kind == ir.TypeIdx && actual.Elem != nil {
			c.unifyTypeRef(pat.Args[0], *actual.Elem, paramSet, bindings, pos)
			return
		}
		if actual.Kind == ir.TypeStruct {
			if info, ok := c.structMeta[actual.Name]; ok && info.base == pat.Name && len(info.args) == len(pat.Args) {
				for i := range pat.Args {
					c.unifyTypeRef(pat.Args[i], info.args[i], paramSet, bindings, pos)
				}
			}
		} else if actual.Kind == ir.TypeEnum {
			if info, ok := c.enumMeta[actual.Name]; ok && info.base == pat.Name && len(info.args) == len(pat.Args) {
				for i := range pat.Args {
					c.unifyTypeRef(pat.Args[i], info.args[i], paramSet, bindings, pos)
				}
			}
		}
	}
}

// instantiateGenericFn clones a generic FnDecl template with concrete type
// arguments, registers its concrete FnSig, and queues its body for full
// semantic + 3-rule memory checking.
func (c *checker) instantiateGenericFn(baseName string, args []ir.Type, pos ir.Pos) (*FnSig, string) {
	tmpl, ok := c.genericFuncs[baseName]
	if !ok {
		return nil, ""
	}
	if len(args) != len(tmpl.TypeParams) {
		c.errf(pos, "KD2501", "", "generic function %s expects %d type argument(s), got %d", baseName, len(tmpl.TypeParams), len(args))
		return nil, ""
	}
	mangled := mangleGenericName(baseName, args)
	if sig, exists := c.cf.FnSigs[mangled]; exists {
		return sig, mangled
	}
	if len(c.cf.MonoFuncs) > 256 {
		c.errf(pos, "KD2504", "check for unbounded recursive generic instantiation",
			"generic instantiation limit exceeded while instantiating %s", mangled)
		return nil, ""
	}

	subst := make(map[string]*TypeRef, len(tmpl.TypeParams))
	irSubst := make(map[string]ir.Type, len(tmpl.TypeParams))
	for i, tp := range tmpl.TypeParams {
		subst[tp] = typeToTypeRef(args[i], pos)
		irSubst[tp] = args[i]
	}

	cloned := &FnDecl{
		Pos:     tmpl.Pos,
		EndPos:  tmpl.EndPos,
		Attrs:   append([]Attr(nil), tmpl.Attrs...),
		Pub:     false, // keep monomorphized instances private so DCE strips unused ones
		Name:    mangled,
		Params:  make([]ParamDecl, len(tmpl.Params)),
		RetType: cloneTypeRefSubst(tmpl.RetType, subst),
		Uses:    append([]UsesDecl(nil), tmpl.Uses...),
		Body:    cloneBlockSubst(tmpl.Body, subst),
	}
	for i, p := range tmpl.Params {
		cloned.Params[i] = ParamDecl{
			Pos:     p.Pos,
			Mutable: p.Mutable,
			Name:    p.Name,
			TypeRef: cloneTypeRefSubst(p.TypeRef, subst),
		}
	}

	targets, _, facts, attrNames := c.parseFnAttrs(cloned.Attrs, mangled)
	prevEnv := c.typeParamEnv
	c.typeParamEnv = irSubst
	params := make([]ir.Local, len(cloned.Params))
	for i, p := range cloned.Params {
		params[i] = ir.Local{
			ID:      i,
			Name:    p.Name,
			RawName: p.Name,
			Type:    c.resolveType(p.TypeRef),
			IsParam: true,
			Mutable: p.Mutable,
		}
	}
	ret := ir.TyVoid
	if cloned.RetType != nil {
		ret = c.resolveType(cloned.RetType)
	}
	c.typeParamEnv = prevEnv

	sig := &FnSig{
		Name:        mangled,
		Pub:         false,
		Targets:     targets,
		Params:      params,
		Ret:         ret,
		Uses:        c.resolveUses(cloned.Uses),
		AssertFacts: facts,
		Attrs:       attrNames,
		Pos:         cloned.Pos,
		EndPos:      cloned.EndPos,
	}
	c.cf.FnSigs[mangled] = sig
	c.cf.MonoFuncs = append(c.cf.MonoFuncs, cloned)
	c.monoQueue = append(c.monoQueue, monoWorkItem{decl: cloned, sig: sig})
	return sig, mangled
}

func (c *checker) tryResolveGenericCall(ex *CallExpr, id *IdentExpr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int, bool) {
	tmpl, ok := c.genericFuncs[id.Name]
	if !ok {
		return ir.TyInvalid, 0, false
	}
	if len(ex.Args) != len(tmpl.Params) {
		c.errf(ex.Pos, "KD2040", "", "generic function %s expects %d argument(s), got %d", id.Name, len(tmpl.Params), len(ex.Args))
		return ir.TyInvalid, 0, true
	}

	paramSet := make(map[string]bool, len(tmpl.TypeParams))
	for _, tp := range tmpl.TypeParams {
		paramSet[tp] = true
	}
	bindings := make(map[string]ir.Type, len(tmpl.TypeParams))

	argTypes := make([]ir.Type, len(ex.Args))
	maxDepth := 0
	for i, arg := range ex.Args {
		var argExp ir.Type
		if tmpl.Params[i].TypeRef != nil {
			if b, ok := bindings[tmpl.Params[i].TypeRef.Name]; ok && tmpl.Params[i].TypeRef.Kind == "named" {
				argExp = b
			}
		}
		if argExp.Kind == ir.TypeInvalid && tmpl.Params[i].TypeRef != nil && tmpl.RetType != nil &&
			tmpl.Params[i].TypeRef.Kind == "named" && tmpl.RetType.Kind == "named" &&
			tmpl.Params[i].TypeRef.Name == tmpl.RetType.Name && expected.Kind != ir.TypeInvalid && expected.Kind != ir.TypeAny {
			argExp = expected
		}
		at, ad := c.checkExprWithDepth(arg, ctx, argExp)
		argTypes[i] = at
		if ad > maxDepth {
			maxDepth = ad
		}
		c.unifyTypeRef(tmpl.Params[i].TypeRef, at, paramSet, bindings, arg.ExprPos())
	}

	// Fill any remaining type parameters from expected return type.
	if tmpl.RetType != nil && expected.Kind != ir.TypeInvalid && expected.Kind != ir.TypeAny {
		c.unifyTypeRef(tmpl.RetType, expected, paramSet, bindings, ex.Pos)
	}

	args := make([]ir.Type, len(tmpl.TypeParams))
	for i, tp := range tmpl.TypeParams {
		t, bound := bindings[tp]
		if !bound {
			c.errf(ex.Pos, "KD2503", "add a type annotation on the binding or arguments",
				"cannot infer type parameter %s for generic function %s", tp, tmpl.Name)
			return ir.TyInvalid, 0, true
		}
		args[i] = t
	}

	sig, mangled := c.instantiateGenericFn(tmpl.Name, args, ex.Pos)
	if sig == nil {
		return ir.TyInvalid, 0, true
	}
	c.cf.CallTargets[ex] = mangled
	if ctx != nil {
		ctx.callees[mangled] = true
	}
	for i, arg := range ex.Args {
		if i < len(sig.Params) {
			c.checkAssignable(arg.ExprPos(), sig.Params[i].Type, argTypes[i], fmt.Sprintf("argument %d of %s", i+1, mangled))
			if sig.Params[i].Type.Kind == ir.TypeFid {
				c.consumeIfLinearMove(ctx, arg)
			}
		}
	}
	retDepth := 0
	if sig.Ret.IsView() {
		retDepth = maxDepth
	}
	return sig.Ret, retDepth, true
}

func (c *checker) tryResolveGenericStructLit(ex *StructLitExpr, ctx *fnCheckCtx, expected ir.Type) (string, bool) {
	// 1. Expected type directly names an already-instantiated generic struct (e.g. `let b: Box<i64> = Box.{ val: 42 };`).
	if expected.Kind == ir.TypeStruct {
		if info, ok := c.structMeta[expected.Name]; ok && info.base == ex.TypeName {
			return expected.Name, true
		}
	}
	// 2. Otherwise infer type args from field value types.
	sd, ok := c.genericStructs[ex.TypeName]
	if !ok {
		return "", false
	}
	paramSet := make(map[string]bool, len(sd.TypeParams))
	for _, tp := range sd.TypeParams {
		paramSet[tp] = true
	}
	fieldByName := make(map[string]FieldDecl, len(sd.Fields))
	for _, fd := range sd.Fields {
		fieldByName[fd.Name] = fd
	}
	bindings := make(map[string]ir.Type, len(sd.TypeParams))
	for _, fi := range ex.Fields {
		ft, _ := c.checkExprWithDepth(fi.Value, ctx, ir.TyInvalid)
		if fd, fok := fieldByName[fi.Name]; fok {
			c.unifyTypeRef(fd.TypeRef, ft, paramSet, bindings, fi.Pos)
		}
	}
	args := make([]ir.Type, len(sd.TypeParams))
	for i, tp := range sd.TypeParams {
		t, bound := bindings[tp]
		if !bound {
			c.errf(ex.Pos, "KD2503", "annotate the binding, e.g. `let x: "+ex.TypeName+"<i64> = "+ex.TypeName+".{ ... };`",
				"cannot infer type parameter %s for generic struct %s", tp, ex.TypeName)
			return "", true
		}
		args[i] = t
	}
	inst := c.instantiateGenericStruct(ex.TypeName, args, ex.Pos)
	if inst.Kind == ir.TypeStruct {
		return inst.Name, true
	}
	return "", true
}

// ── Deep AST cloning with type-parameter substitution ─────────────────────────

func cloneTypeRefSubst(tr *TypeRef, subst map[string]*TypeRef) *TypeRef {
	if tr == nil {
		return nil
	}
	switch tr.Kind {
	case "named":
		if repl, ok := subst[tr.Name]; ok {
			out := *repl
			out.Pos = tr.Pos
			return &out
		}
		out := *tr
		return &out
	case "prim":
		out := *tr
		return &out
	case "slice", "array", "ptr", "ref", "opt", "err", "chan":
		out := *tr
		out.Elem = cloneTypeRefSubst(tr.Elem, subst)
		return &out
	case "generic":
		out := *tr
		out.Args = make([]*TypeRef, len(tr.Args))
		for i, a := range tr.Args {
			out.Args[i] = cloneTypeRefSubst(a, subst)
		}
		return &out
	default:
		out := *tr
		return &out
	}
}

func cloneBlockSubst(b *Block, subst map[string]*TypeRef) *Block {
	if b == nil {
		return nil
	}
	out := &Block{
		Pos:   b.Pos,
		Stmts: make([]Stmt, len(b.Stmts)),
		Tail:  cloneExprSubst(b.Tail, subst),
	}
	for i, st := range b.Stmts {
		out.Stmts[i] = cloneStmtSubst(st, subst)
	}
	return out
}

func cloneStmtSubst(st Stmt, subst map[string]*TypeRef) Stmt {
	if st == nil {
		return nil
	}
	switch s := st.(type) {
	case *LetStmt:
		return &LetStmt{
			Pos:     s.Pos,
			Mutable: s.Mutable,
			IsVar:   s.IsVar,
			Name:    s.Name,
			TypeRef: cloneTypeRefSubst(s.TypeRef, subst),
			Value:   cloneExprSubst(s.Value, subst),
		}
	case *ReturnStmt:
		return &ReturnStmt{Pos: s.Pos, Value: cloneExprSubst(s.Value, subst)}
	case *FailStmt:
		return &FailStmt{Pos: s.Pos, Value: cloneExprSubst(s.Value, subst)}
	case *DeferStmt:
		return &DeferStmt{Pos: s.Pos, Body: cloneBlockSubst(s.Body, subst), Expr: cloneExprSubst(s.Expr, subst)}
	case *ArenaStmt:
		return &ArenaStmt{Pos: s.Pos, Name: s.Name, Capacity: cloneExprSubst(s.Capacity, subst), Body: cloneBlockSubst(s.Body, subst)}
	case *RforkStmt:
		return &RforkStmt{Pos: s.Pos, Flags: cloneExprSubst(s.Flags, subst), Body: cloneBlockSubst(s.Body, subst)}
	case *MountStmt:
		return &MountStmt{
			Pos: s.Pos, IsBind: s.IsBind,
			Source: cloneExprSubst(s.Source, subst),
			Target: cloneExprSubst(s.Target, subst),
			Flags:  cloneExprSubst(s.Flags, subst),
		}
	case *WhileStmt:
		return &WhileStmt{Pos: s.Pos, Cond: cloneExprSubst(s.Cond, subst), Body: cloneBlockSubst(s.Body, subst)}
	case *ForStmt:
		return &ForStmt{
			Pos: s.Pos, Item: s.Item, IsRange: s.IsRange, Inclusive: s.Inclusive,
			Start: cloneExprSubst(s.Start, subst),
			End:   cloneExprSubst(s.End, subst),
			Iter:  cloneExprSubst(s.Iter, subst),
			Body:  cloneBlockSubst(s.Body, subst),
		}
	case *BreakStmt:
		return &BreakStmt{Pos: s.Pos}
	case *ContinueStmt:
		return &ContinueStmt{Pos: s.Pos}
	case *AssignStmt:
		return &AssignStmt{Pos: s.Pos, Target: cloneExprSubst(s.Target, subst), Op: s.Op, Value: cloneExprSubst(s.Value, subst)}
	case *SendStmt:
		return &SendStmt{Pos: s.Pos, Channel: cloneExprSubst(s.Channel, subst), Value: cloneExprSubst(s.Value, subst)}
	case *AltStmt:
		arms := make([]AltArm, len(s.Arms))
		for i, a := range s.Arms {
			arms[i] = AltArm{
				Pos: a.Pos, IsRecv: a.IsRecv, IsSend: a.IsSend, IsTimeout: a.IsTimeout, IsDefault: a.IsDefault,
				Binding: a.Binding, Channel: cloneExprSubst(a.Channel, subst),
				Value: cloneExprSubst(a.Value, subst), TimeoutDur: cloneExprSubst(a.TimeoutDur, subst),
				Body: cloneBlockSubst(a.Body, subst),
			}
		}
		return &AltStmt{Pos: s.Pos, Arms: arms}
	case *IfExpr:
		return cloneIfSubst(s, subst)
	case *MatchExpr:
		return cloneMatchSubst(s, subst)
	case *ParExpr:
		return &ParExpr{Pos: s.Pos, Body: cloneBlockSubst(s.Body, subst)}
	case *Block:
		return cloneBlockSubst(s, subst)
	case *ExprStmt:
		return &ExprStmt{Pos: s.Pos, Expr: cloneExprSubst(s.Expr, subst)}
	default:
		return st
	}
}

func cloneIfSubst(ie *IfExpr, subst map[string]*TypeRef) *IfExpr {
	if ie == nil {
		return nil
	}
	var el Stmt
	if ie.Else != nil {
		el = cloneStmtSubst(ie.Else, subst)
	}
	return &IfExpr{
		Pos:  ie.Pos,
		Cond: cloneExprSubst(ie.Cond, subst),
		Then: cloneBlockSubst(ie.Then, subst),
		Else: el,
	}
}

func cloneMatchSubst(me *MatchExpr, subst map[string]*TypeRef) *MatchExpr {
	if me == nil {
		return nil
	}
	arms := make([]MatchArm, len(me.Arms))
	for i, a := range me.Arms {
		arms[i] = MatchArm{
			Pos:     a.Pos,
			Pattern: a.Pattern,
			Guard:   cloneExprSubst(a.Guard, subst),
			Block:   cloneBlockSubst(a.Block, subst),
			Expr:    cloneExprSubst(a.Expr, subst),
		}
	}
	return &MatchExpr{
		Pos:       me.Pos,
		Scrutinee: cloneExprSubst(me.Scrutinee, subst),
		Arms:      arms,
	}
}

func cloneExprSubst(e Expr, subst map[string]*TypeRef) Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *IdentExpr:
		return &IdentExpr{Pos: x.Pos, Name: x.Name}
	case *ScopedIdentExpr:
		return &ScopedIdentExpr{Pos: x.Pos, Scope: x.Scope, Name: x.Name}
	case *IntLitExpr:
		return &IntLitExpr{Pos: x.Pos, Raw: x.Raw, Val: x.Val, Suffix: x.Suffix}
	case *FloatLitExpr:
		return &FloatLitExpr{Pos: x.Pos, Raw: x.Raw, Val: x.Val, Suffix: x.Suffix}
	case *UnitLitExpr:
		return &UnitLitExpr{Pos: x.Pos, Raw: x.Raw, Val: x.Val, Ty: x.Ty}
	case *StringLitExpr:
		return &StringLitExpr{Pos: x.Pos, Raw: x.Raw, Val: x.Val, IsBytes: x.IsBytes}
	case *BoolLitExpr:
		return &BoolLitExpr{Pos: x.Pos, Val: x.Val}
	case *NullLitExpr:
		return &NullLitExpr{Pos: x.Pos, Raw: x.Raw}
	case *UnaryExpr:
		return &UnaryExpr{Pos: x.Pos, Op: x.Op, Operand: cloneExprSubst(x.Operand, subst)}
	case *BinaryExpr:
		return &BinaryExpr{Pos: x.Pos, Op: x.Op, Left: cloneExprSubst(x.Left, subst), Right: cloneExprSubst(x.Right, subst)}
	case *CastExpr:
		return &CastExpr{Pos: x.Pos, Value: cloneExprSubst(x.Value, subst), TypeRef: cloneTypeRefSubst(x.TypeRef, subst)}
	case *CallExpr:
		args := make([]Expr, len(x.Args))
		for i, a := range x.Args {
			args[i] = cloneExprSubst(a, subst)
		}
		return &CallExpr{Pos: x.Pos, Callee: cloneExprSubst(x.Callee, subst), Args: args}
	case *FieldExpr:
		return &FieldExpr{Pos: x.Pos, Target: cloneExprSubst(x.Target, subst), Field: x.Field}
	case *IndexExpr:
		return &IndexExpr{Pos: x.Pos, Target: cloneExprSubst(x.Target, subst), Index: cloneExprSubst(x.Index, subst)}
	case *SliceExpr:
		return &SliceExpr{Pos: x.Pos, Target: cloneExprSubst(x.Target, subst), Start: cloneExprSubst(x.Start, subst), End: cloneExprSubst(x.End, subst)}
	case *TryExpr:
		return &TryExpr{Pos: x.Pos, Operand: cloneExprSubst(x.Operand, subst)}
	case *RecvExpr:
		return &RecvExpr{Pos: x.Pos, Channel: cloneExprSubst(x.Channel, subst)}
	case *ChanExpr:
		return &ChanExpr{Pos: x.Pos, ElemType: cloneTypeRefSubst(x.ElemType, subst), Capacity: cloneExprSubst(x.Capacity, subst)}
	case *StructLitExpr:
		fields := make([]FieldInit, len(x.Fields))
		for i, f := range x.Fields {
			fields[i] = FieldInit{Pos: f.Pos, Name: f.Name, Value: cloneExprSubst(f.Value, subst)}
		}
		return &StructLitExpr{Pos: x.Pos, TypeName: x.TypeName, Fields: fields}
	case *ArrayLitExpr:
		elems := make([]Expr, len(x.Elems))
		for i, el := range x.Elems {
			elems[i] = cloneExprSubst(el, subst)
		}
		return &ArrayLitExpr{Pos: x.Pos, Elems: elems}
	case *ParenExpr:
		return &ParenExpr{Pos: x.Pos, Inner: cloneExprSubst(x.Inner, subst)}
	case *IfExpr:
		return cloneIfSubst(x, subst)
	case *MatchExpr:
		return cloneMatchSubst(x, subst)
	case *ParExpr:
		return &ParExpr{Pos: x.Pos, Body: cloneBlockSubst(x.Body, subst)}
	case *IntrinsicExpr:
		return &IntrinsicExpr{
			Pos: x.Pos, Kind: x.Kind, TypeName: x.TypeName,
			TypeRef: cloneTypeRefSubst(x.TypeRef, subst),
			Field:   x.Field, Arg: cloneExprSubst(x.Arg, subst), StrVal: x.StrVal,
		}
	default:
		return e
	}
}
