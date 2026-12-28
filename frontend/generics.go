package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// genericInstInfo tracks the template base name and concrete type/const arguments
// from which a monomorphized struct or enum was instantiated.
type genericInstInfo struct {
	base    string
	args    []ir.Type
	argVals []resolvedGenericArg
	spec    *ir.Specialization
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
	return c.instantiateGenericStructArgs(name, resolvedFromTypes(args, pos), pos)
}

func (c *checker) instantiateGenericStructArgs(name string, args []resolvedGenericArg, pos ir.Pos) ir.Type {
	sd := c.lookupGenericStruct(name, len(args))
	if sd == nil {
		return ir.StructType(name)
	}
	if len(args) != len(sd.TypeParams) {
		c.errf(pos, "KD2501", "", "generic struct %s expects %d type argument(s), got %d", name, len(sd.TypeParams), len(args))
		return ir.TyInvalid
	}
	mangled := mangleGenericArgs(name, args)
	if _, exists := c.cf.Structs[mangled]; exists {
		return ir.StructType(mangled)
	}
	if !c.beginGenericType(mangled, pos) {
		return ir.TyInvalid
	}
	defer delete(c.instantiating, mangled)

	subst := make(map[string]ir.Type, len(sd.TypeParams))
	constSubst := make(map[string]int64)
	for i, tp := range sd.TypeParams {
		if args[i].isConst {
			constSubst[tp] = args[i].constVal
		} else {
			subst[tp] = args[i].ty
		}
	}

	keptAttrs := sd.Attrs
	if len(constSubst) > 0 {
		var rdiags []diag.Diagnostic
		keptAttrs, rdiags = evalConstAttrRequires(sd.Attrs, constSubst, pos)
		c.diags = append(c.diags, rdiags...)
	}
	sdClone := *sd
	sdClone.Attrs = keptAttrs
	spec := buildSpecialization(name, args, sd.TypeParamSpecs)

	repr, wireSize, wireAlign := c.parseStructRepr(&sdClone)
	def := &ir.StructDef{
		Name:      mangled,
		Pub:       sd.Pub,
		Pos:       sd.Pos,
		Repr:      repr,
		WireSize:  wireSize,
		WireAlign: wireAlign,
		Derives:   extractDerives(keptAttrs),
		Spec:      spec,
	}
	c.cf.Structs[mangled] = def
	c.cf.StructOrder = append(c.cf.StructOrder, def)
	c.structMeta[mangled] = genericInstInfo{
		base:    name,
		args:    typeArgsFromResolved(args),
		argVals: append([]resolvedGenericArg(nil), args...),
		spec:    spec,
	}

	prevEnv := c.typeParamEnv
	prevConstEnv := c.constParamEnv
	c.typeParamEnv = subst
	if len(constSubst) > 0 {
		c.constParamEnv = constSubst
	}
	seen := make(map[string]bool, len(sd.Fields))
	for _, fd := range sd.Fields {
		if seen[fd.Name] {
			c.errf(fd.Pos, "KD2004", "", "duplicate field %q in struct %s", fd.Name, mangled)
			continue
		}
		seen[fd.Name] = true
		ft := c.resolveType(fd.TypeRef)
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
	c.constParamEnv = prevConstEnv

	if err := def.ComputeLayout(c.cf.PtrSize, c.cf.Structs, c.cf.Enums); err != nil {
		code := "KD2201"
		if len(constSubst) > 0 && isLayoutOverflowErr(err) {
			code = "KD2907"
		}
		c.errf(pos, code, "", "%v", err)
	}
	c.registerStructDeriveSigs(def)
	return ir.StructType(mangled)
}

func (c *checker) instantiateGenericEnum(name string, args []ir.Type, pos ir.Pos) ir.Type {
	return c.instantiateGenericEnumArgs(name, resolvedFromTypes(args, pos), pos)
}

func (c *checker) instantiateGenericEnumArgs(name string, args []resolvedGenericArg, pos ir.Pos) ir.Type {
	ed, ok := c.genericEnums[name]
	if !ok {
		return ir.EnumType(name, ir.TypeU8)
	}
	if len(args) != len(ed.TypeParams) {
		c.errf(pos, "KD2501", "", "generic enum %s expects %d type argument(s), got %d", name, len(ed.TypeParams), len(args))
		return ir.TyInvalid
	}
	mangled := mangleGenericArgs(name, args)
	if existing, exists := c.cf.Enums[mangled]; exists {
		return ir.EnumType(mangled, existing.Repr)
	}
	if !c.beginGenericType(mangled, pos) {
		return ir.TyInvalid
	}
	defer delete(c.instantiating, mangled)

	subst := make(map[string]ir.Type, len(ed.TypeParams))
	constSubst := make(map[string]int64)
	for i, tp := range ed.TypeParams {
		if args[i].isConst {
			constSubst[tp] = args[i].constVal
		} else {
			subst[tp] = args[i].ty
		}
	}

	keptAttrs := ed.Attrs
	if len(constSubst) > 0 {
		var rdiags []diag.Diagnostic
		keptAttrs, rdiags = evalConstAttrRequires(ed.Attrs, constSubst, pos)
		c.diags = append(c.diags, rdiags...)
	}
	spec := buildSpecialization(name, args, ed.TypeParamSpecs)

	repr := ir.TypeU8
	if ed.Repr != "" {
		if t, ok := ir.LookupPrimitive(ed.Repr); ok && t.IsInteger() {
			repr = t.Kind
		}
	}
	for _, a := range keptAttrs {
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
		Derives: extractDerives(keptAttrs),
		Spec:    spec,
	}
	c.cf.Enums[mangled] = def
	c.cf.EnumOrder = append(c.cf.EnumOrder, def)
	c.enumMeta[mangled] = genericInstInfo{
		base:    name,
		args:    typeArgsFromResolved(args),
		argVals: append([]resolvedGenericArg(nil), args...),
		spec:    spec,
	}

	prevEnv := c.typeParamEnv
	prevConstEnv := c.constParamEnv
	c.typeParamEnv = subst
	if len(constSubst) > 0 {
		c.constParamEnv = constSubst
	}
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
	c.constParamEnv = prevConstEnv

	if err := def.ComputeLayout(c.cf.PtrSize, c.cf.Structs, c.cf.Enums); err != nil {
		code := "KD2203"
		if len(constSubst) > 0 && isLayoutOverflowErr(err) {
			code = "KD2907"
		}
		c.errf(pos, code, "", "%v", err)
	}
	c.registerEnumDeriveSigs(def)
	return ir.EnumType(mangled, def.Repr)
}

func (c *checker) instantiateGenericAlias(name string, args []ir.Type, pos ir.Pos) ir.Type {
	return c.instantiateGenericAliasArgs(name, resolvedFromTypes(args, pos), pos)
}

func (c *checker) instantiateGenericAliasArgs(name string, args []resolvedGenericArg, pos ir.Pos) ir.Type {
	ad, ok := c.genericAliases[name]
	if !ok {
		return ir.StructType(name)
	}
	if len(args) != len(ad.TypeParams) {
		c.errf(pos, "KD2501", "", "generic type alias %s expects %d type argument(s), got %d", name, len(ad.TypeParams), len(args))
		return ir.TyInvalid
	}
	mangled := mangleGenericArgs(name, args)
	if !c.beginGenericType(mangled, pos) {
		return ir.TyInvalid
	}
	defer delete(c.instantiating, mangled)
	subst := make(map[string]ir.Type, len(ad.TypeParams))
	constSubst := make(map[string]int64)
	for i, tp := range ad.TypeParams {
		if args[i].isConst {
			constSubst[tp] = args[i].constVal
		} else {
			subst[tp] = args[i].ty
		}
	}
	if len(constSubst) > 0 {
		_, rdiags := evalConstAttrRequires(ad.Attrs, constSubst, pos)
		c.diags = append(c.diags, rdiags...)
	}
	prevEnv := c.typeParamEnv
	prevConstEnv := c.constParamEnv
	c.typeParamEnv = subst
	if len(constSubst) > 0 {
		c.constParamEnv = constSubst
	}
	res := c.resolveType(ad.TypeRef)
	c.typeParamEnv = prevEnv
	c.constParamEnv = prevConstEnv
	return res
}

// unifyTypeRef infers bindings for typeParams by structurally unifying template pat
// against concrete type actual. Conflicts are reported as KD2502.
func (c *checker) unifyTypeRef(pat *TypeRef, actual ir.Type, paramSet map[string]bool, bindings map[string]ir.Type, pos ir.Pos) {
	c.unifyTypeRefWithConsts(pat, actual, paramSet, nil, bindings, nil, pos)
}

func (c *checker) unifyTypeRefWithConsts(
	pat *TypeRef,
	actual ir.Type,
	paramSet map[string]bool,
	constParamSet map[string]bool,
	bindings map[string]ir.Type,
	constBindings map[string]int64,
	pos ir.Pos,
) {
	if pat == nil || actual.Kind == ir.TypeInvalid || actual.Kind == ir.TypeAny {
		return
	}
	switch pat.Kind {
	case "named":
		if paramSet[pat.Name] {
			if prev, exists := bindings[pat.Name]; exists {
				if !prev.Equal(actual) {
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
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		} else if actual.Kind == ir.TypeArray && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "array":
		if actual.Kind == ir.TypeArray && actual.Elem != nil {
			if pat.ArrayLenConst != "" && constParamSet[pat.ArrayLenConst] && constBindings != nil {
				av := int64(actual.ArrayLen)
				if prev, exists := constBindings[pat.ArrayLenConst]; exists && prev != av {
					c.errf(pos, "KD2901", "ensure array lengths match for const parameter "+pat.ArrayLenConst,
						"conflicting inferred values for const parameter %s: %d vs %d", pat.ArrayLenConst, prev, av)
				} else {
					constBindings[pat.ArrayLenConst] = av
				}
			}
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "ptr":
		if actual.Kind == ir.TypePtr && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "ref":
		if actual.Kind == ir.TypeRef && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "opt":
		if actual.Kind == ir.TypeOptional && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "err":
		if actual.Kind == ir.TypeResult && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "chan":
		if actual.Kind == ir.TypeChan && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Elem, *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
		}
	case "generic":
		if pat.Name == "Idx" && len(pat.Args) == 1 && actual.Kind == ir.TypeIdx && actual.Elem != nil {
			c.unifyTypeRefWithConsts(pat.Args[0], *actual.Elem, paramSet, constParamSet, bindings, constBindings, pos)
			return
		}
		if actual.Kind == ir.TypeStruct {
			if info, ok := c.structMeta[actual.Name]; ok && info.base == pat.Name && len(info.args) == len(pat.Args) {
				for i := range pat.Args {
					if i < len(info.argVals) && info.argVals[i].isConst {
						pa := pat.Args[i]
						if pa != nil && (pa.Kind == "named" || pa.Kind == "prim") && constParamSet[pa.Name] && constBindings != nil {
							av := info.argVals[i].constVal
							if prev, exists := constBindings[pa.Name]; exists && prev != av {
								c.errf(pos, "KD2901", "align const generic dimensions for "+pa.Name,
									"conflicting inferred values for const parameter %s: %d vs %d", pa.Name, prev, av)
							} else {
								constBindings[pa.Name] = av
							}
						}
						continue
					}
					c.unifyTypeRefWithConsts(pat.Args[i], info.args[i], paramSet, constParamSet, bindings, constBindings, pos)
				}
			}
		} else if actual.Kind == ir.TypeEnum {
			if info, ok := c.enumMeta[actual.Name]; ok && info.base == pat.Name && len(info.args) == len(pat.Args) {
				for i := range pat.Args {
					if i < len(info.argVals) && info.argVals[i].isConst {
						pa := pat.Args[i]
						if pa != nil && (pa.Kind == "named" || pa.Kind == "prim") && constParamSet[pa.Name] && constBindings != nil {
							av := info.argVals[i].constVal
							if prev, exists := constBindings[pa.Name]; exists && prev != av {
								c.errf(pos, "KD2901", "align const generic dimensions for "+pa.Name,
									"conflicting inferred values for const parameter %s: %d vs %d", pa.Name, prev, av)
							} else {
								constBindings[pa.Name] = av
							}
						}
						continue
					}
					c.unifyTypeRefWithConsts(pat.Args[i], info.args[i], paramSet, constParamSet, bindings, constBindings, pos)
				}
			}
		}
	}
}

// instantiateGenericFn clones a generic FnDecl template with concrete type
// arguments, registers its concrete FnSig, and queues its body for full
// semantic + 3-rule memory checking.
func (c *checker) instantiateGenericFn(baseName string, args []ir.Type, pos ir.Pos) (*FnSig, string) {
	return c.instantiateGenericFnArgs(baseName, resolvedFromTypes(args, pos), pos)
}

func (c *checker) instantiateGenericFnArgs(baseName string, args []resolvedGenericArg, pos ir.Pos) (*FnSig, string) {
	tmpl, ok := c.genericFuncs[baseName]
	if !ok {
		return nil, ""
	}
	if len(args) != len(tmpl.TypeParams) {
		c.errf(pos, "KD2501", "", "generic function %s expects %d type argument(s), got %d", baseName, len(tmpl.TypeParams), len(args))
		return nil, ""
	}
	return c.instantiateTemplateArgs(tmpl, mangleGenericArgs(baseName, args), args, pos)
}

func (c *checker) instantiateTemplate(tmpl *FnDecl, mangled string, args []ir.Type, pos ir.Pos) (*FnSig, string) {
	return c.instantiateTemplateArgs(tmpl, mangled, resolvedFromTypes(args, pos), pos)
}

// Both free functions and inherent methods use the same substitution,
// worklist and recursion limits. Receiver methods supply self as parameter 0.
func (c *checker) instantiateTemplateArgs(tmpl *FnDecl, mangled string, args []resolvedGenericArg, pos ir.Pos) (*FnSig, string) {
	if sig, exists := c.cf.FnSigs[mangled]; exists {
		return sig, mangled
	}
	isConstFn := hasAnyConstArg(args) || hasConstParams(tmpl.TypeParamSpecs)
	if isConstFn && !checkConstSpecLimit(c.constSpecCount, mangled, pos, &c.diags) {
		return nil, ""
	}
	work := c.specializations()
	if !work.reserve(mangled, pos, &c.diags) {
		return nil, ""
	}
	if isConstFn {
		c.constSpecCount++
	}

	subst := make(map[string]*TypeRef, len(tmpl.TypeParams))
	irSubst := make(map[string]ir.Type, len(tmpl.TypeParams))
	constSubst := make(map[string]int64)
	for i, tp := range tmpl.TypeParams {
		if args[i].isConst {
			constSubst[tp] = args[i].constVal
			raw := fmt.Sprintf("%d", args[i].constVal)
			subst[tp] = &TypeRef{Pos: pos, Kind: "const_int", Name: raw, ConstVal: uint64(args[i].constVal), ArrayLen: uint32(args[i].constVal)}
		} else {
			subst[tp] = typeToTypeRef(args[i].ty, pos)
			irSubst[tp] = args[i].ty
		}
	}

	keptAttrs := append([]Attr(nil), tmpl.Attrs...)
	if len(constSubst) > 0 {
		var rdiags []diag.Diagnostic
		keptAttrs, rdiags = evalConstAttrRequires(keptAttrs, constSubst, pos)
		c.diags = append(c.diags, rdiags...)
	}

	var shadowed map[string]bool
	for _, p := range tmpl.Params {
		shadowed = markShadow(shadowed, p.Name)
	}

	cloned := &FnDecl{
		Pos:     tmpl.Pos,
		EndPos:  tmpl.EndPos,
		Attrs:   keptAttrs,
		Pub:     tmpl.Pub, // retain the source capability boundary. The concrete signature stays private.
		Name:    mangled,
		Params:  make([]ParamDecl, len(tmpl.Params)),
		RetType: cloneTypeRefSubstConst(tmpl.RetType, subst, constSubst),
		Uses:    append([]UsesDecl(nil), tmpl.Uses...),
		Body:    cloneBlockSubstConst(tmpl.Body, subst, constSubst, shadowed),
	}
	for i, p := range tmpl.Params {
		cloned.Params[i] = ParamDecl{
			Pos:     p.Pos,
			Mutable: p.Mutable,
			Name:    p.Name,
			TypeRef: cloneTypeRefSubstConst(p.TypeRef, subst, constSubst),
		}
	}

	targets, _, facts, attrNames := c.parseFnAttrs(cloned.Attrs, mangled)
	prevEnv := c.typeParamEnv
	prevConstEnv := c.constParamEnv
	c.typeParamEnv = irSubst
	if len(constSubst) > 0 {
		c.constParamEnv = constSubst
	}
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
	c.constParamEnv = prevConstEnv

	sig := &FnSig{
		spec:        buildSpecialization(tmpl.Name, args, tmpl.TypeParamSpecs),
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
	if m := c.traits; m != nil && len(args) > 0 {
		parent := work.depth
		work.depth = work.levels[mangled]
		defer func() { work.depth = parent }()
		for _, tp := range tmpl.TypeParamSpecs {
			if tp.IsConst {
				continue
			}
			for _, bound := range tp.Bounds {
				_, ds := m.env.CheckSatisfiesBound(bound, subst[tp.Name], pos)
				c.diags = append(c.diags, ds...)
			}
		}
		// A blanket implementation and a specialization can both apply to
		// the same source body. Resolve only on its private, substituted AST.
		if cloned.Body != nil {
			cloned.Body = m.rewriteBlock(cloned.Body, m.scopeForFn(cloned, nil), nil)
		}
		for _, fn := range m.drain() {
			c.instantiateTemplate(fn, fn.Name, nil, fn.Pos)
		}
		c.diags = append(c.diags, m.diags...)
		m.diags = nil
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
	constParamSet := make(map[string]bool)
	for i, tp := range tmpl.TypeParams {
		if i < len(tmpl.TypeParamSpecs) && tmpl.TypeParamSpecs[i].IsConst {
			constParamSet[tp] = true
		} else {
			paramSet[tp] = true
		}
	}
	bindings := make(map[string]ir.Type, len(tmpl.TypeParams))
	constBindings := make(map[string]int64, len(constParamSet))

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
		c.unifyTypeRefWithConsts(tmpl.Params[i].TypeRef, at, paramSet, constParamSet, bindings, constBindings, arg.ExprPos())
	}

	// Fill any remaining type or const parameters from expected return type.
	if tmpl.RetType != nil && expected.Kind != ir.TypeInvalid && expected.Kind != ir.TypeAny {
		c.unifyTypeRefWithConsts(tmpl.RetType, expected, paramSet, constParamSet, bindings, constBindings, ex.Pos)
	}

	args := make([]resolvedGenericArg, len(tmpl.TypeParams))
	for i, tp := range tmpl.TypeParams {
		if constParamSet[tp] {
			v, bound := constBindings[tp]
			if !bound {
				c.errf(ex.Pos, "KD2503", "add a type annotation on the binding or arguments",
					"cannot infer const parameter %s for generic function %s", tp, tmpl.Name)
				return ir.TyInvalid, 0, true
			}
			ct := ir.TyUsize
			if i < len(tmpl.TypeParamSpecs) && tmpl.TypeParamSpecs[i].ConstType != nil {
				ct = c.resolveType(tmpl.TypeParamSpecs[i].ConstType)
			}
			args[i] = resolvedGenericArg{isConst: true, ty: ct, constVal: v, pos: ex.Pos}
			continue
		}
		t, bound := bindings[tp]
		if !bound {
			c.errf(ex.Pos, "KD2503", "add a type annotation on the binding or arguments",
				"cannot infer type parameter %s for generic function %s", tp, tmpl.Name)
			return ir.TyInvalid, 0, true
		}
		args[i] = resolvedGenericArg{ty: t, pos: ex.Pos}
	}

	sig, mangled := c.instantiateGenericFnArgs(tmpl.Name, args, ex.Pos)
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
	if len(c.borrowShape(sig.Ret)) > 0 {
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
	return cloneTypeRefSubstConst(tr, subst, nil)
}

func cloneTypeRefSubstConst(tr *TypeRef, subst map[string]*TypeRef, constSubst map[string]int64) *TypeRef {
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
	case "array":
		out := *tr
		if len(constSubst) > 0 {
			if out.ArrayLenExpr != nil {
				out.ArrayLenExpr = cloneDimExprSubst(out.ArrayLenExpr, constSubst)
			} else if out.ArrayLenConst != "" {
				if v, ok := constSubst[out.ArrayLenConst]; ok {
					out.ArrayLenConst = ""
					out.ArrayLen = uint32(v)
				}
			}
		}
		out.Elem = cloneTypeRefSubstConst(tr.Elem, subst, constSubst)
		return &out
	case "const_int":
		out := *tr
		if len(constSubst) > 0 && out.ConstExpr != nil {
			out.ConstExpr = cloneDimExprSubst(out.ConstExpr, constSubst)
		}
		return &out
	case "slice", "ptr", "ref", "opt", "err", "chan":
		out := *tr
		out.Elem = cloneTypeRefSubstConst(tr.Elem, subst, constSubst)
		return &out
	case "generic":
		out := *tr
		out.Args = make([]*TypeRef, len(tr.Args))
		for i, a := range tr.Args {
			out.Args[i] = cloneTypeRefSubstConst(a, subst, constSubst)
		}
		return &out
	case "err_union":
		out := *tr
		if tr.ErrUnion != nil {
			eu := &ErrorUnionType{
				Pos:      tr.ErrUnion.Pos,
				OkType:   cloneTypeRefSubstConst(tr.ErrUnion.OkType, subst, constSubst),
				ErrTypes: make([]*TypeRef, len(tr.ErrUnion.ErrTypes)),
			}
			for i, et := range tr.ErrUnion.ErrTypes {
				eu.ErrTypes[i] = cloneTypeRefSubstConst(et, subst, constSubst)
			}
			out.ErrUnion = eu
			out.Elem = eu.OkType
		} else {
			out.Elem = cloneTypeRefSubstConst(tr.Elem, subst, constSubst)
		}
		return &out
	default:
		out := *tr
		return &out
	}
}

// MonomorphizeWithTraits resolves bounded generic calls (`fn f<T: Trait>(...)`)
// and trait method calls (`x.method(...)`) against the lexically visible
// TraitEnv, emitting zero-vtable concrete static witness functions
// (`Target__method`) and monomorphized concrete functions without mutating file.
func MonomorphizeWithTraits(file *File, env *TraitEnv) (*File, []diag.Diagnostic) {
	out, _, ds := prepareTraits(file, env)
	return out, ds
}

// Keep witness selection available after the first pass. Unbounded generics
// can contain trait calls whose receiver is known only at instantiation.
func prepareTraits(file *File, env *TraitEnv) (*File, *traitMono, []diag.Diagnostic) {
	if file == nil {
		return nil, nil, nil
	}
	if env == nil {
		var diags []diag.Diagnostic
		env, diags = CheckAndResolveTraits(file)
		if len(diags) > 0 {
			return nil, nil, diags
		}
	}

	m := &traitMono{
		file:         file,
		env:          env,
		templates:    make(map[string]*FnDecl),
		structFields: make(map[string]map[string]*TypeRef),
		structDefs:   make(map[string]*StructDecl),
		enumDefs:     make(map[string]*EnumDecl),
		emittedFn:    make(map[string]bool),
		witnessNames: make(map[string]string),
		monoFuncs:    make(map[string]bool),
		varTypes:     make(map[string]*TypeRef),
		fnRetTypes:   make(map[string]*TypeRef),
	}

	for _, sd := range file.Structs {
		m.structDefs[sd.Name] = sd
		fm := make(map[string]*TypeRef, len(sd.Fields))
		for _, fd := range sd.Fields {
			fm[fd.Name] = fd.TypeRef
		}
		m.structFields[sd.Name] = fm
	}
	for _, ed := range file.Enums {
		m.enumDefs[ed.Name] = ed
	}
	for _, fn := range file.Funcs {
		if fn.Receiver == nil {
			m.fnRetTypes[fn.Name] = fn.RetType
			if len(fn.TypeParams) != 0 {
				m.templates[fn.Name] = fn
			}
			if !fnHasTraitBounds(fn) {
				m.emittedFn[fn.Name] = true
			}
		}
	}

	out := &File{
		Filename: file.Filename,
		Src:      file.Src,
		Package:  file.Package,
		PkgPos:   file.PkgPos,
		Comments: append([]Comment(nil), file.Comments...),
		Imports:  append([]*ImportDecl(nil), file.Imports...),
		Caps:         append([]*CapDecl(nil), file.Caps...),
		Capabilities: append([]*CapabilityDecl(nil), file.Capabilities...),
		Consts:   append([]*ConstDecl(nil), file.Consts...),
		Globals:  append([]*GlobalDecl(nil), file.Globals...),
		Aliases:  append([]*TypeAliasDecl(nil), file.Aliases...),
		Structs:  append([]*StructDecl(nil), file.Structs...),
		Enums:    append([]*EnumDecl(nil), file.Enums...),
		Externs:  append([]*ExternDecl(nil), file.Externs...),
		Verifies: make([]*VerifyDecl, 0, len(file.Verifies)),
	}

	// Copy non-bounded functions (rewriting calls inside cloned bodies so input file stays immutable).
	for _, fn := range file.Funcs {
		if fn.Receiver == nil && fnHasTraitBounds(fn) {
			continue
		}
		cp := cloneFnDeclShallow(fn)
		if fn.Body != nil {
			cp.Body = cloneBlockSubst(fn.Body, nil)
		}
		out.Funcs = append(out.Funcs, cp)
	}

	// Clone verify/test blocks so call rewrites never mutate the input AST.
	for _, vd := range file.Verifies {
		vcp := *vd
		if vd.Body != nil {
			vcp.Body = cloneBlockSubst(vd.Body, nil)
		}
		out.Verifies = append(out.Verifies, &vcp)
	}

	// Rewrite existing non-bounded functions & verifications, collecting demanded witnesses and mono fns.
	for _, fn := range out.Funcs {
		if fn.Body == nil || len(fn.TypeParams) != 0 || m.genericReceiver(fn) {
			continue
		}
		scope := m.scopeForFn(fn, nil)
		fn.Body = m.rewriteBlock(fn.Body, scope, nil)
	}
	for _, vd := range out.Verifies {
		if vd.Body == nil {
			continue
		}
		scope := make(map[string]*TypeRef)
		for _, p := range vd.Params {
			scope[p.Name] = p.TypeRef
		}
		vd.Body = m.rewriteBlock(vd.Body, scope, nil)
	}

	out.Funcs = append(out.Funcs, m.drain()...)

	// Rebuild Decls cleanly in deterministic order.
	for _, d := range out.Imports {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Caps {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Consts {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Globals {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Aliases {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Structs {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Enums {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Externs {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Funcs {
		out.Decls = append(out.Decls, d)
	}
	for _, d := range out.Verifies {
		out.Decls = append(out.Decls, d)
	}

	return out, m, m.diags
}

func (m *traitMono) drain() []*FnDecl {
	var materialized []*FnDecl
	parent := m.work.depth
	defer func() { m.work.depth = parent }()
	// Drain queued witness functions and monomorphized bounded generic functions until fixed point.
	for len(m.queue) > 0 {
		item := m.queue[0]
		m.queue = m.queue[1:]
		m.work.depth = m.work.levels[item.fn.Name]
		if item.fn.Body != nil {
			scope := m.scopeForFn(item.fn, nil)
			item.fn.Body = m.rewriteBlock(item.fn.Body, scope, item.activeTrait)
		}
		materialized = append(materialized, item.fn)
	}

	return materialized
}

func (m *traitMono) genericReceiver(fn *FnDecl) bool {
	if fn.Receiver == nil {
		return false
	}
	r := stripRefTypeRef(fn.Receiver.TypeRef)
	if r == nil || len(r.Args) == 0 {
		return false
	}
	var owner []string
	if sd := m.structDefs[r.Name]; sd != nil {
		owner = sd.TypeParams
	} else if ed := m.enumDefs[r.Name]; ed != nil {
		owner = ed.TypeParams
	}
	return len(receiverParams(owner, r, fn.TypeParams)) != 0
}

type monoTraitItem struct {
	fn          *FnDecl
	activeTrait *TraitDef
}

type traitMono struct {
	file         *File
	env          *TraitEnv
	templates    map[string]*FnDecl
	structFields map[string]map[string]*TypeRef
	structDefs   map[string]*StructDecl
	enumDefs     map[string]*EnumDecl
	emittedFn    map[string]bool
	witnessNames map[string]string // trait|targetKey|method -> fnName
	monoFuncs    map[string]bool
	work         specializationWork
	varTypes     map[string]*TypeRef
	fnRetTypes   map[string]*TypeRef
	queue        []monoTraitItem
	diags        []diag.Diagnostic
}

func fnHasTraitBounds(fn *FnDecl) bool {
	if fn == nil {
		return false
	}
	for _, tp := range fn.TypeParamSpecs {
		if len(tp.Bounds) > 0 {
			return true
		}
	}
	return false
}

func cloneFnDeclShallow(fn *FnDecl) *FnDecl {
	cp := *fn
	cp.Attrs = append([]Attr(nil), fn.Attrs...)
	cp.TypeParams = append([]string(nil), fn.TypeParams...)
	cp.TypeParamSpecs = append([]TypeParam(nil), fn.TypeParamSpecs...)
	cp.Params = append([]ParamDecl(nil), fn.Params...)
	cp.Uses = append([]UsesDecl(nil), fn.Uses...)
	if fn.Receiver != nil {
		rcp := *fn.Receiver
		cp.Receiver = &rcp
	}
	return &cp
}

func (m *traitMono) scopeForFn(fn *FnDecl, extra map[string]*TypeRef) map[string]*TypeRef {
	scope := make(map[string]*TypeRef, len(fn.Params)+len(extra)+2)
	if fn.Receiver != nil {
		scope[fn.Receiver.Name] = fn.Receiver.TypeRef
	}
	for _, p := range fn.Params {
		scope[p.Name] = p.TypeRef
	}
	for k, v := range extra {
		scope[k] = v
	}
	return scope
}

func (m *traitMono) ensureWitness(traitName string, target *TypeRef, methodName string, pos ir.Pos) (string, *TraitMethodSig, bool) {
	if target == nil {
		return "", nil, false
	}
	baseTarget := stripRefTypeRef(target)
	wkey := traitName + "|" + typeRefKey(baseTarget) + "|" + methodName
	if name, ok := m.witnessNames[wkey]; ok {
		var sig *TraitMethodSig
		if td, tok := m.env.Traits[traitName]; tok {
			sig = td.Methods[methodName]
		}
		return name, sig, true
	}

	w, rdiags := m.env.ResolveImpl(traitName, baseTarget, pos)
	if len(rdiags) > 0 {
		m.diags = append(m.diags, rdiags...)
		return "", nil, false
	}
	if w == nil {
		return "", nil, false
	}

	// Build substitution map: Self -> baseTarget, plus blanket impl type params -> matched concrete types.
	subst := map[string]*TypeRef{"Self": baseTarget}
	if w.IsBlanket {
		if matched, ok := matchTypeRefPattern(w.Target, baseTarget, w.TypeParams); ok {
			for k, v := range matched {
				subst[k] = v
			}
		}
	}

	var tdef *TraitDef
	var tsig *TraitMethodSig
	if td, ok := m.env.Traits[traitName]; ok {
		tdef = td
		tsig = td.Methods[methodName]
	}

	var srcFn *FnDecl
	if fn, ok := w.Methods[methodName]; ok {
		srcFn = fn
	} else if tsig != nil && tsig.HasDefault {
		srcFn = tsig.DefaultFn
	} else {
		return "", tsig, false
	}

	fnName := WitnessFnName(baseTarget, methodName)
	if m.emittedFn[fnName] {
		fnName = sanitizeIdent(traitName) + "__" + fnName
	}
	if !m.work.reserve(fnName, pos, &m.diags) {
		return "", nil, false
	}
	m.witnessNames[wkey] = fnName
	m.emittedFn[fnName] = true

	// Flatten receiver + params into a plain free static function (zero vtable!).
	sigInfo := extractTraitMethodSig(traitName, srcFn)
	var params []ParamDecl
	if sigInfo.Receiver != nil {
		params = append(params, ParamDecl{
			Pos:     sigInfo.Receiver.Pos,
			Mutable: sigInfo.Receiver.Mutable,
			Name:    sigInfo.Receiver.Name,
			TypeRef: cloneTypeRefSubst(sigInfo.Receiver.TypeRef, subst),
		})
	}
	for _, p := range sigInfo.Params {
		params = append(params, ParamDecl{
			Pos:     p.Pos,
			Mutable: p.Mutable,
			Name:    p.Name,
			TypeRef: cloneTypeRefSubst(p.TypeRef, subst),
		})
	}
	var ret *TypeRef
	if srcFn.RetType != nil {
		ret = cloneTypeRefSubst(srcFn.RetType, subst)
	}
	if tsig == nil {
		tsig = sigInfo
	}
	// Substitute Self in returned trait sig copy for auto-borrow decisions.
	subSig := &TraitMethodSig{
		TraitName: traitName,
		Name:      methodName,
		RetType:   ret,
	}
	if sigInfo.Receiver != nil {
		rcp := params[0]
		subSig.Receiver = &rcp
	}

	emitted := &FnDecl{
		Pos:     srcFn.Pos,
		EndPos:  srcFn.EndPos,
		Attrs:   filterOutAttr(srcFn.Attrs, "specialize"),
		Pub:     false,
		Name:    fnName,
		Params:  params,
		RetType: ret,
		Uses:    append([]UsesDecl(nil), srcFn.Uses...),
		Body:    cloneBlockSubst(srcFn.Body, subst),
	}
	m.fnRetTypes[fnName] = ret
	m.queue = append(m.queue, monoTraitItem{fn: emitted, activeTrait: tdef})
	return fnName, subSig, true
}

func (m *traitMono) instantiateBoundedFn(tmpl *FnDecl, typeArgs map[string]*TypeRef, pos ir.Pos) (string, *TypeRef, bool) {
	// Verify all type params bound and satisfy declared trait bounds (KD2802/KD2803/KD2804).
	mangleParts := make([]string, len(tmpl.TypeParamSpecs))
	for i, tp := range tmpl.TypeParamSpecs {
		arg, ok := typeArgs[tp.Name]
		if !ok || arg == nil {
			m.diags = append(m.diags, makeTraitDiag(pos, "KD2503",
				fmt.Sprintf("cannot infer type parameter %s for bounded generic function %s", tp.Name, tmpl.Name),
				"add a concrete type annotation on the binding or arguments"))
			return "", nil, false
		}
		mangleParts[i] = typeRefMangle(arg)
		for _, bound := range tp.Bounds {
			if _, bdiags := m.env.CheckSatisfiesBound(bound, arg, pos); len(bdiags) > 0 {
				m.diags = append(m.diags, bdiags...)
				return "", nil, false
			}
		}
	}

	mangled := sanitizeIdent(tmpl.Name) + "__" + strings.Join(mangleParts, "__")
	ret := cloneTypeRefSubst(tmpl.RetType, typeArgs)
	if m.monoFuncs[mangled] {
		return mangled, ret, true
	}
	if !m.work.reserve(mangled, pos, &m.diags) {
		return "", nil, false
	}
	m.monoFuncs[mangled] = true
	m.emittedFn[mangled] = true

	cloned := &FnDecl{
		Pos:     tmpl.Pos,
		EndPos:  tmpl.EndPos,
		Attrs:   append([]Attr(nil), tmpl.Attrs...),
		Pub:     false,
		Name:    mangled,
		Params:  make([]ParamDecl, len(tmpl.Params)),
		RetType: ret,
		Uses:    append([]UsesDecl(nil), tmpl.Uses...),
		Body:    cloneBlockSubst(tmpl.Body, typeArgs),
	}
	for i, p := range tmpl.Params {
		cloned.Params[i] = ParamDecl{
			Pos:     p.Pos,
			Mutable: p.Mutable,
			Name:    p.Name,
			TypeRef: cloneTypeRefSubst(p.TypeRef, typeArgs),
		}
	}
	m.fnRetTypes[mangled] = ret
	m.queue = append(m.queue, monoTraitItem{fn: cloned})
	return mangled, ret, true
}

func (m *traitMono) rewriteBlock(b *Block, scope map[string]*TypeRef, activeTrait *TraitDef) *Block {
	if b == nil {
		return nil
	}
	local := make(map[string]*TypeRef, len(scope))
	for k, v := range scope {
		local[k] = v
	}
	for i, st := range b.Stmts {
		b.Stmts[i] = m.rewriteStmt(st, local, activeTrait)
	}
	if b.Tail != nil {
		b.Tail = m.rewriteExpr(b.Tail, local, activeTrait)
	}
	return b
}

func (m *traitMono) rewriteStmt(st Stmt, scope map[string]*TypeRef, activeTrait *TraitDef) Stmt {
	switch s := st.(type) {
	case *LetStmt:
		s.Value = m.rewriteExpr(s.Value, scope, activeTrait)
		if s.TypeRef != nil {
			scope[s.Name] = s.TypeRef
		} else if inf := m.inferExprType(s.Value, scope); inf != nil {
			scope[s.Name] = inf
		}
	case *ReturnStmt:
		s.Value = m.rewriteExpr(s.Value, scope, activeTrait)
	case *FailStmt:
		s.Value = m.rewriteExpr(s.Value, scope, activeTrait)
	case *DeferStmt:
		if s.Body != nil {
			s.Body = m.rewriteBlock(s.Body, scope, activeTrait)
		}
		s.Expr = m.rewriteExpr(s.Expr, scope, activeTrait)
	case *ArenaStmt:
		s.Capacity = m.rewriteExpr(s.Capacity, scope, activeTrait)
		s.Body = m.rewriteBlock(s.Body, scope, activeTrait)
	case *RforkStmt:
		s.Flags = m.rewriteExpr(s.Flags, scope, activeTrait)
		s.Body = m.rewriteBlock(s.Body, scope, activeTrait)
	case *MountStmt:
		s.Source = m.rewriteExpr(s.Source, scope, activeTrait)
		s.Target = m.rewriteExpr(s.Target, scope, activeTrait)
		s.Flags = m.rewriteExpr(s.Flags, scope, activeTrait)
	case *GuardStmt:
		s.Cond = m.rewriteExpr(s.Cond, scope, activeTrait)
		s.Else = m.rewriteBlock(s.Else, scope, activeTrait)
	case *WhileStmt:
		s.Cond = m.rewriteExpr(s.Cond, scope, activeTrait)
		s.Body = m.rewriteBlock(s.Body, scope, activeTrait)
	case *ForStmt:
		s.Start = m.rewriteExpr(s.Start, scope, activeTrait)
		s.End = m.rewriteExpr(s.End, scope, activeTrait)
		s.Iter = m.rewriteExpr(s.Iter, scope, activeTrait)
		loopScope := make(map[string]*TypeRef, len(scope)+2)
		for k, v := range scope {
			loopScope[k] = v
		}
		if s.Index != "" {
			loopScope[s.Index] = &TypeRef{Kind: "prim", Name: "usize"}
		}
		if s.IsRange {
			loopScope[s.Item] = &TypeRef{Kind: "prim", Name: "i64"}
		} else if it := m.inferExprType(s.Iter, scope); it != nil && (it.Kind == "slice" || it.Kind == "array") {
			loopScope[s.Item] = it.Elem
		}
		s.Body = m.rewriteBlock(s.Body, loopScope, activeTrait)
	case *AssignStmt:
		s.Target = m.rewriteExpr(s.Target, scope, activeTrait)
		s.Value = m.rewriteExpr(s.Value, scope, activeTrait)
	case *SendStmt:
		s.Channel = m.rewriteExpr(s.Channel, scope, activeTrait)
		s.Value = m.rewriteExpr(s.Value, scope, activeTrait)
	case *AltStmt:
		for i := range s.Arms {
			s.Arms[i].Channel = m.rewriteExpr(s.Arms[i].Channel, scope, activeTrait)
			s.Arms[i].Value = m.rewriteExpr(s.Arms[i].Value, scope, activeTrait)
			s.Arms[i].TimeoutDur = m.rewriteExpr(s.Arms[i].TimeoutDur, scope, activeTrait)
			s.Arms[i].Body = m.rewriteBlock(s.Arms[i].Body, scope, activeTrait)
		}
	case *IfExpr:
		s.Cond = m.rewriteExpr(s.Cond, scope, activeTrait)
		s.Then = m.rewriteBlock(s.Then, scope, activeTrait)
		if s.Else != nil {
			s.Else = m.rewriteStmt(s.Else, scope, activeTrait)
		}
	case *MatchExpr:
		s.Scrutinee = m.rewriteExpr(s.Scrutinee, scope, activeTrait)
		for i := range s.Arms {
			s.Arms[i].Guard = m.rewriteExpr(s.Arms[i].Guard, scope, activeTrait)
			s.Arms[i].Block = m.rewriteBlock(s.Arms[i].Block, scope, activeTrait)
			s.Arms[i].Expr = m.rewriteExpr(s.Arms[i].Expr, scope, activeTrait)
		}
	case *ParExpr:
		s.Body = m.rewriteBlock(s.Body, scope, activeTrait)
	case *Block:
		return m.rewriteBlock(s, scope, activeTrait)
	case *ExprStmt:
		s.Expr = m.rewriteExpr(s.Expr, scope, activeTrait)
	}
	return st
}

func (m *traitMono) callBindings(tmpl *FnDecl, args []Expr, scope map[string]*TypeRef) map[string]*TypeRef {
	params := make(map[string]bool, len(tmpl.TypeParams))
	for _, tp := range tmpl.TypeParams {
		params[tp] = true
	}
	subst := make(map[string]*TypeRef, len(tmpl.TypeParams))
	for i, a := range args {
		if i >= len(tmpl.Params) {
			break
		}
		if at := m.inferExprType(a, scope); at != nil {
			unifyTypeRefPat(tmpl.Params[i].TypeRef, at, params, subst)
		}
	}
	return subst
}

func (m *traitMono) rewriteExpr(e Expr, scope map[string]*TypeRef, activeTrait *TraitDef) Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *CallExpr:
		for i, a := range x.Args {
			x.Args[i] = m.rewriteExpr(a, scope, activeTrait)
		}
		// Case 1: bounded generic free call `sum_all(items)`.
		if id, ok := x.Callee.(*IdentExpr); ok {
			if tmpl := m.templates[id.Name]; fnHasTraitBounds(tmpl) {
				subst := m.callBindings(tmpl, x.Args, scope)
				if mangled, _, ok := m.instantiateBoundedFn(tmpl, subst, x.Pos); ok {
					x.Callee = &IdentExpr{Pos: id.Pos, Name: mangled}
				}
				return x
			}
		}
		// Case 2: method call `recv.method(args...)` resolving to a visible trait witness.
		if fe, ok := x.Callee.(*FieldExpr); ok {
			fe.Target = m.rewriteExpr(fe.Target, scope, activeTrait)
			recvType := m.inferExprType(fe.Target, scope)
			if recvType != nil {
				baseType := stripRefTypeRef(recvType)
				if traitName, ok := m.findTraitForMethod(baseType, fe.Field, activeTrait); ok {
					if wfn, sig, wok := m.ensureWitness(traitName, baseType, fe.Field, x.Pos); wok {
						recvArg := adaptRecvArg(fe.Target, recvType, sig, x.Pos)
						newArgs := make([]Expr, 0, len(x.Args)+1)
						newArgs = append(newArgs, recvArg)
						newArgs = append(newArgs, x.Args...)
						return &CallExpr{
							Pos:    x.Pos,
							Callee: &IdentExpr{Pos: fe.Pos, Name: wfn},
							Args:   newArgs,
						}
					}
				}
			}
			return x
		}
		x.Callee = m.rewriteExpr(x.Callee, scope, activeTrait)
		return x
	case *BinaryExpr:
		x.Left = m.rewriteExpr(x.Left, scope, activeTrait)
		x.Right = m.rewriteExpr(x.Right, scope, activeTrait)
	case *UnaryExpr:
		x.Operand = m.rewriteExpr(x.Operand, scope, activeTrait)
	case *CastExpr:
		x.Value = m.rewriteExpr(x.Value, scope, activeTrait)
	case *FieldExpr:
		x.Target = m.rewriteExpr(x.Target, scope, activeTrait)
	case *IndexExpr:
		x.Target = m.rewriteExpr(x.Target, scope, activeTrait)
		x.Index = m.rewriteExpr(x.Index, scope, activeTrait)
	case *SliceExpr:
		x.Target = m.rewriteExpr(x.Target, scope, activeTrait)
		x.Start = m.rewriteExpr(x.Start, scope, activeTrait)
		x.End = m.rewriteExpr(x.End, scope, activeTrait)
	case *TryExpr:
		x.Operand = m.rewriteExpr(x.Operand, scope, activeTrait)
	case *RecvExpr:
		x.Channel = m.rewriteExpr(x.Channel, scope, activeTrait)
	case *ChanExpr:
		x.Capacity = m.rewriteExpr(x.Capacity, scope, activeTrait)
	case *StructLitExpr:
		for i := range x.Fields {
			x.Fields[i].Value = m.rewriteExpr(x.Fields[i].Value, scope, activeTrait)
		}
	case *ArrayLitExpr:
		for i := range x.Elems {
			x.Elems[i] = m.rewriteExpr(x.Elems[i], scope, activeTrait)
		}
	case *ParenExpr:
		x.Inner = m.rewriteExpr(x.Inner, scope, activeTrait)
	case *IfExpr:
		x.Cond = m.rewriteExpr(x.Cond, scope, activeTrait)
		x.Then = m.rewriteBlock(x.Then, scope, activeTrait)
		if x.Else != nil {
			x.Else = m.rewriteStmt(x.Else, scope, activeTrait)
		}
	case *MatchExpr:
		x.Scrutinee = m.rewriteExpr(x.Scrutinee, scope, activeTrait)
		for i := range x.Arms {
			x.Arms[i].Guard = m.rewriteExpr(x.Arms[i].Guard, scope, activeTrait)
			x.Arms[i].Block = m.rewriteBlock(x.Arms[i].Block, scope, activeTrait)
			x.Arms[i].Expr = m.rewriteExpr(x.Arms[i].Expr, scope, activeTrait)
		}
	case *ParExpr:
		x.Body = m.rewriteBlock(x.Body, scope, activeTrait)
	case *IntrinsicExpr:
		x.Arg = m.rewriteExpr(x.Arg, scope, activeTrait)
	}
	return e
}

func (m *traitMono) findTraitForMethod(baseType *TypeRef, method string, activeTrait *TraitDef) (string, bool) {
	if baseType == nil {
		return "", false
	}
	// Do not hijack inherent receiver methods declared directly on baseType.
	for _, fn := range m.file.Funcs {
		if fn.Receiver != nil && fn.Name == method {
			r := stripRefTypeRef(fn.Receiver.TypeRef)
			if typeRefKey(r) == typeRefKey(baseType) || r != nil && r.Name == baseType.Name && m.genericReceiver(fn) {
				return "", false
			}
		}
	}
	// Prefer active trait (and its supertraits) when rewriting inside a default/witness body.
	if activeTrait != nil {
		if _, ok := activeTrait.Methods[method]; ok {
			return activeTrait.Name, true
		}
		for _, super := range activeTrait.Bounds {
			if td, ok := m.env.Traits[super]; ok {
				if _, mok := td.Methods[method]; mok {
					return super, true
				}
			}
		}
	}
	// Search all traits declaring `method` for which `baseType` has a matching witness.
	var matches []string
	for _, td := range m.env.Traits {
		if _, ok := td.Methods[method]; !ok {
			continue
		}
		if w, rdiags := m.env.ResolveImpl(td.Name, baseType, ir.Pos{}); len(rdiags) > 0 || w != nil {
			matches = append(matches, td.Name)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	// Check witness methods even if trait definition lives outside this file (imported impls).
	if len(matches) == 0 {
		for traitName, impls := range m.env.Impls {
			for _, w := range impls {
				if _, ok := w.Methods[method]; ok {
					matches = append(matches, traitName)
					break
				}
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return "", false
}

func (m *traitMono) inferExprType(e Expr, scope map[string]*TypeRef) *TypeRef {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *IdentExpr:
		return scope[x.Name]
	case *ParenExpr:
		return m.inferExprType(x.Inner, scope)
	case *UnaryExpr:
		opTy := m.inferExprType(x.Operand, scope)
		if opTy == nil {
			return nil
		}
		if x.Op == "&" {
			return &TypeRef{Kind: "ref", Mutable: false, Elem: opTy}
		}
		if x.Op == "&mut" {
			return &TypeRef{Kind: "ref", Mutable: true, Elem: opTy}
		}
		if (x.Op == "*" || x.Op == "") && (opTy.Kind == "ref" || opTy.Kind == "ptr") {
			return opTy.Elem
		}
		return opTy
	case *StructLitExpr:
		return &TypeRef{Kind: "named", Name: x.TypeName}
	case *ArrayLitExpr:
		if len(x.Elems) > 0 {
			if el := m.inferExprType(x.Elems[0], scope); el != nil {
				return &TypeRef{Kind: "array", ArrayLen: uint32(len(x.Elems)), Elem: el}
			}
		}
	case *SliceExpr:
		return m.inferExprType(x.Target, scope)
	case *IndexExpr:
		if tt := m.inferExprType(x.Target, scope); tt != nil && (tt.Kind == "slice" || tt.Kind == "array") {
			return tt.Elem
		}
	case *FieldExpr:
		if tt := stripRefTypeRef(m.inferExprType(x.Target, scope)); tt != nil {
			field := m.structFields[tt.Name][x.Field]
			if field == nil || len(tt.Args) == 0 {
				return field
			}
			owner := m.structDefs[tt.Name]
			if owner == nil || len(owner.TypeParams) != len(tt.Args) {
				return nil
			}
			// Use the field's concrete type for trait dispatch on self.item.
			bindings := make(map[string]*TypeRef, len(tt.Args))
			for i, name := range owner.TypeParams {
				bindings[name] = tt.Args[i]
			}
			return cloneTypeRefSubst(field, bindings)
		}
	case *IntLitExpr:
		if x.Suffix != "" {
			return &TypeRef{Kind: "prim", Name: x.Suffix}
		}
		return &TypeRef{Kind: "prim", Name: "i64"}
	case *FloatLitExpr:
		if x.Suffix != "" {
			return &TypeRef{Kind: "prim", Name: x.Suffix}
		}
		return &TypeRef{Kind: "prim", Name: "f64"}
	case *BoolLitExpr:
		return &TypeRef{Kind: "prim", Name: "bool"}
	case *StringLitExpr:
		return &TypeRef{Kind: "prim", Name: "str"}
	case *CastExpr:
		return x.TypeRef
	case *CallExpr:
		if id, ok := x.Callee.(*IdentExpr); ok {
			if rt, ok := m.fnRetTypes[id.Name]; ok {
				// A nested free call can feed a trait-bound argument. Use
				// the concrete result type of id(x) to select its witness.
				if tmpl := m.templates[id.Name]; tmpl != nil {
					return cloneTypeRefSubst(rt, m.callBindings(tmpl, x.Args, scope))
				}
				return rt
			}
		}
		if fe, ok := x.Callee.(*FieldExpr); ok {
			if recvTy := stripRefTypeRef(m.inferExprType(fe.Target, scope)); recvTy != nil {
				if traitName, ok := m.findTraitForMethod(recvTy, fe.Field, nil); ok {
					if td, ok := m.env.Traits[traitName]; ok {
						if ms, ok := td.Methods[fe.Field]; ok {
							return cloneTypeRefSubst(ms.RetType, map[string]*TypeRef{"Self": recvTy})
						}
					}
				}
			}
		}
	}
	return nil
}

func stripRefTypeRef(tr *TypeRef) *TypeRef {
	for tr != nil && tr.Kind == "ref" {
		tr = tr.Elem
	}
	return tr
}

func adaptRecvArg(recv Expr, recvType *TypeRef, sig *TraitMethodSig, pos ir.Pos) Expr {
	if sig == nil || sig.Receiver == nil || sig.Receiver.TypeRef == nil {
		return recv
	}
	wantRef := sig.Receiver.TypeRef.Kind == "ref"
	haveRef := recvType != nil && recvType.Kind == "ref"
	if wantRef && !haveRef {
		op := "&"
		if sig.Receiver.TypeRef.Mutable {
			op = "&mut"
		}
		return &UnaryExpr{Pos: pos, Op: op, Operand: recv}
	}
	if !wantRef && haveRef {
		return &UnaryExpr{Pos: pos, Op: "*", Operand: recv}
	}
	return recv
}

func filterOutAttr(attrs []Attr, name string) []Attr {
	var out []Attr
	for _, a := range attrs {
		if a.Name != name {
			out = append(out, a)
		}
	}
	return out
}

func cloneBlockSubst(b *Block, subst map[string]*TypeRef) *Block {
	return cloneBlockSubstConst(b, subst, nil, nil)
}

func cloneBlockSubstConst(b *Block, subst map[string]*TypeRef, constSubst map[string]int64, shadowed map[string]bool) *Block {
	if b == nil {
		return nil
	}
	localShadow := cloneShadowMap(shadowed)
	out := &Block{
		Pos:   b.Pos,
		Stmts: make([]Stmt, len(b.Stmts)),
	}
	for i, st := range b.Stmts {
		out.Stmts[i] = cloneStmtSubstConst(st, subst, constSubst, localShadow)
		if ls, ok := st.(*LetStmt); ok && len(constSubst) > 0 {
			localShadow = markShadow(localShadow, ls.Name)
		}
	}
	out.Tail = cloneExprSubstConst(b.Tail, subst, constSubst, localShadow)
	return out
}

func cloneStmtSubst(st Stmt, subst map[string]*TypeRef) Stmt {
	return cloneStmtSubstConst(st, subst, nil, nil)
}

func cloneStmtSubstConst(st Stmt, subst map[string]*TypeRef, constSubst map[string]int64, shadowed map[string]bool) Stmt {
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
			TypeRef: cloneTypeRefSubstConst(s.TypeRef, subst, constSubst),
			Value:   cloneExprSubstConst(s.Value, subst, constSubst, shadowed),
		}
	case *ReturnStmt:
		return &ReturnStmt{Pos: s.Pos, Value: cloneExprSubstConst(s.Value, subst, constSubst, shadowed)}
	case *FailStmt:
		return &FailStmt{Pos: s.Pos, Value: cloneExprSubstConst(s.Value, subst, constSubst, shadowed)}
	case *DeferStmt:
		return &DeferStmt{Pos: s.Pos, ErrOnly: s.ErrOnly, Body: cloneBlockSubstConst(s.Body, subst, constSubst, shadowed), Expr: cloneExprSubstConst(s.Expr, subst, constSubst, shadowed)}
	case *ArenaStmt:
		bodyShadow := markShadow(cloneShadowMap(shadowed), s.Name)
		return &ArenaStmt{Pos: s.Pos, Name: s.Name, Capacity: cloneExprSubstConst(s.Capacity, subst, constSubst, shadowed), Body: cloneBlockSubstConst(s.Body, subst, constSubst, bodyShadow)}
	case *RforkStmt:
		return &RforkStmt{Pos: s.Pos, Flags: cloneExprSubstConst(s.Flags, subst, constSubst, shadowed), Body: cloneBlockSubstConst(s.Body, subst, constSubst, shadowed)}
	case *MountStmt:
		return &MountStmt{
			Pos: s.Pos, IsBind: s.IsBind,
			Source: cloneExprSubstConst(s.Source, subst, constSubst, shadowed),
			Target: cloneExprSubstConst(s.Target, subst, constSubst, shadowed),
			Flags:  cloneExprSubstConst(s.Flags, subst, constSubst, shadowed),
		}
	case *WhileStmt:
		return &WhileStmt{Pos: s.Pos, Cond: cloneExprSubstConst(s.Cond, subst, constSubst, shadowed), Body: cloneBlockSubstConst(s.Body, subst, constSubst, shadowed)}
	case *ForStmt:
		// Preserve the optional index binding and scheduling flags.
		loop := *s
		loop.Start = cloneExprSubstConst(s.Start, subst, constSubst, shadowed)
		loop.End = cloneExprSubstConst(s.End, subst, constSubst, shadowed)
		loop.Iter = cloneExprSubstConst(s.Iter, subst, constSubst, shadowed)
		bodyShadow := cloneShadowMap(shadowed)
		if len(constSubst) > 0 {
			bodyShadow = markShadow(bodyShadow, s.Item)
			bodyShadow = markShadow(bodyShadow, s.Index)
		}
		loop.Body = cloneBlockSubstConst(s.Body, subst, constSubst, bodyShadow)
		return &loop
	case *GuardStmt:
		return &GuardStmt{Pos: s.Pos, Cond: cloneExprSubstConst(s.Cond, subst, constSubst, shadowed), Else: cloneBlockSubstConst(s.Else, subst, constSubst, shadowed)}
	case *BreakStmt:
		return &BreakStmt{Pos: s.Pos}
	case *ContinueStmt:
		return &ContinueStmt{Pos: s.Pos}
	case *AssignStmt:
		return &AssignStmt{Pos: s.Pos, Target: cloneExprSubstConst(s.Target, subst, constSubst, shadowed), Op: s.Op, Value: cloneExprSubstConst(s.Value, subst, constSubst, shadowed)}
	case *SendStmt:
		return &SendStmt{Pos: s.Pos, Channel: cloneExprSubstConst(s.Channel, subst, constSubst, shadowed), Value: cloneExprSubstConst(s.Value, subst, constSubst, shadowed)}
	case *AltStmt:
		arms := make([]AltArm, len(s.Arms))
		for i, a := range s.Arms {
			armShadow := markShadow(cloneShadowMap(shadowed), a.Binding)
			arms[i] = AltArm{
				Pos: a.Pos, IsRecv: a.IsRecv, IsSend: a.IsSend, IsTimeout: a.IsTimeout, IsDefault: a.IsDefault,
				Binding: a.Binding, Channel: cloneExprSubstConst(a.Channel, subst, constSubst, shadowed),
				Value: cloneExprSubstConst(a.Value, subst, constSubst, shadowed), TimeoutDur: cloneExprSubstConst(a.TimeoutDur, subst, constSubst, shadowed),
				Body: cloneBlockSubstConst(a.Body, subst, constSubst, armShadow),
			}
		}
		return &AltStmt{Pos: s.Pos, Arms: arms}
	case *IfExpr:
		return cloneIfSubstConst(s, subst, constSubst, shadowed)
	case *MatchExpr:
		return cloneMatchSubstConst(s, subst, constSubst, shadowed)
	case *ParExpr:
		return &ParExpr{Pos: s.Pos, Body: cloneBlockSubstConst(s.Body, subst, constSubst, shadowed)}
	case *Block:
		return cloneBlockSubstConst(s, subst, constSubst, shadowed)
	case *ExprStmt:
		return &ExprStmt{Pos: s.Pos, Expr: cloneExprSubstConst(s.Expr, subst, constSubst, shadowed)}
	default:
		return st
	}
}

func cloneIfSubst(ie *IfExpr, subst map[string]*TypeRef) *IfExpr {
	return cloneIfSubstConst(ie, subst, nil, nil)
}

func cloneIfSubstConst(ie *IfExpr, subst map[string]*TypeRef, constSubst map[string]int64, shadowed map[string]bool) *IfExpr {
	if ie == nil {
		return nil
	}
	var el Stmt
	if ie.Else != nil {
		el = cloneStmtSubstConst(ie.Else, subst, constSubst, shadowed)
	}
	return &IfExpr{
		Pos:  ie.Pos,
		Cond: cloneExprSubstConst(ie.Cond, subst, constSubst, shadowed),
		Then: cloneBlockSubstConst(ie.Then, subst, constSubst, shadowed),
		Else: el,
	}
}

func cloneMatchSubst(me *MatchExpr, subst map[string]*TypeRef) *MatchExpr {
	return cloneMatchSubstConst(me, subst, nil, nil)
}

func cloneMatchSubstConst(me *MatchExpr, subst map[string]*TypeRef, constSubst map[string]int64, shadowed map[string]bool) *MatchExpr {
	if me == nil {
		return nil
	}
	arms := make([]MatchArm, len(me.Arms))
	for i, a := range me.Arms {
		arms[i] = MatchArm{
			Pos:     a.Pos,
			Pattern: a.Pattern,
			Guard:   cloneExprSubstConst(a.Guard, subst, constSubst, shadowed),
			Block:   cloneBlockSubstConst(a.Block, subst, constSubst, shadowed),
			Expr:    cloneExprSubstConst(a.Expr, subst, constSubst, shadowed),
		}
	}
	return &MatchExpr{
		Pos:       me.Pos,
		Scrutinee: cloneExprSubstConst(me.Scrutinee, subst, constSubst, shadowed),
		Arms:      arms,
	}
}

func cloneExprSubst(e Expr, subst map[string]*TypeRef) Expr {
	return cloneExprSubstConst(e, subst, nil, nil)
}

func cloneExprSubstConst(e Expr, subst map[string]*TypeRef, constSubst map[string]int64, shadowed map[string]bool) Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *IdentExpr:
		if len(constSubst) > 0 && !shadowed[x.Name] {
			if v, ok := constSubst[x.Name]; ok {
				return intExprFromConst(v, x.Pos)
			}
		}
		return &IdentExpr{Pos: x.Pos, Name: x.Name}
	case *DotEnumExpr:
		copy := *x
		return &copy
	case *ScopedIdentExpr:
		return &ScopedIdentExpr{Pos: x.Pos, Scope: x.Scope, Name: x.Name}
	case *IntLitExpr:
		return &IntLitExpr{Pos: x.Pos, Raw: x.Raw, Val: x.Val, Hi: x.Hi, Suffix: x.Suffix}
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
		return &UnaryExpr{Pos: x.Pos, Op: x.Op, Operand: cloneExprSubstConst(x.Operand, subst, constSubst, shadowed)}
	case *BinaryExpr:
		return &BinaryExpr{Pos: x.Pos, Op: x.Op, Left: cloneExprSubstConst(x.Left, subst, constSubst, shadowed), Right: cloneExprSubstConst(x.Right, subst, constSubst, shadowed)}
	case *CastExpr:
		return &CastExpr{Pos: x.Pos, Value: cloneExprSubstConst(x.Value, subst, constSubst, shadowed), TypeRef: cloneTypeRefSubstConst(x.TypeRef, subst, constSubst)}
	case *CallExpr:
		args := make([]Expr, len(x.Args))
		for i, a := range x.Args {
			args[i] = cloneExprSubstConst(a, subst, constSubst, shadowed)
		}
		return &CallExpr{Pos: x.Pos, Callee: cloneExprSubstConst(x.Callee, subst, constSubst, shadowed), Args: args}
	case *FieldExpr:
		return &FieldExpr{Pos: x.Pos, Target: cloneExprSubstConst(x.Target, subst, constSubst, shadowed), Field: x.Field}
	case *IndexExpr:
		return &IndexExpr{Pos: x.Pos, Target: cloneExprSubstConst(x.Target, subst, constSubst, shadowed), Index: cloneExprSubstConst(x.Index, subst, constSubst, shadowed)}
	case *SliceExpr:
		return &SliceExpr{Pos: x.Pos, Target: cloneExprSubstConst(x.Target, subst, constSubst, shadowed), Start: cloneExprSubstConst(x.Start, subst, constSubst, shadowed), End: cloneExprSubstConst(x.End, subst, constSubst, shadowed)}
	case *TryExpr:
		return &TryExpr{Pos: x.Pos, Operand: cloneExprSubstConst(x.Operand, subst, constSubst, shadowed)}
	case *RecvExpr:
		return &RecvExpr{Pos: x.Pos, Channel: cloneExprSubstConst(x.Channel, subst, constSubst, shadowed)}
	case *ChanExpr:
		return &ChanExpr{Pos: x.Pos, ElemType: cloneTypeRefSubstConst(x.ElemType, subst, constSubst), Capacity: cloneExprSubstConst(x.Capacity, subst, constSubst, shadowed)}
	case *StructLitExpr:
		fields := make([]FieldInit, len(x.Fields))
		for i, f := range x.Fields {
			fields[i] = FieldInit{Pos: f.Pos, Name: f.Name, Value: cloneExprSubstConst(f.Value, subst, constSubst, shadowed)}
		}
		return &StructLitExpr{Pos: x.Pos, TypeName: x.TypeName, Fields: fields}
	case *ArrayLitExpr:
		elems := make([]Expr, len(x.Elems))
		for i, el := range x.Elems {
			elems[i] = cloneExprSubstConst(el, subst, constSubst, shadowed)
		}
		return &ArrayLitExpr{Pos: x.Pos, Elems: elems}
	case *ParenExpr:
		return &ParenExpr{Pos: x.Pos, Inner: cloneExprSubstConst(x.Inner, subst, constSubst, shadowed)}
	case *IfExpr:
		return cloneIfSubstConst(x, subst, constSubst, shadowed)
	case *MatchExpr:
		return cloneMatchSubstConst(x, subst, constSubst, shadowed)
	case *ParExpr:
		return &ParExpr{Pos: x.Pos, Body: cloneBlockSubstConst(x.Body, subst, constSubst, shadowed)}
	case *IntrinsicExpr:
		return &IntrinsicExpr{
			Pos: x.Pos, Kind: x.Kind, TypeName: x.TypeName,
			TypeRef: cloneTypeRefSubstConst(x.TypeRef, subst, constSubst),
			Field:      x.Field,
			Arg:        cloneExprSubstConst(x.Arg, subst, constSubst, shadowed),
			StrVal:     x.StrVal,
			SourceFile: x.SourceFile,
		}
	default:
		return e
	}
}
