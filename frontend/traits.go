package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// TraitMethodSig describes a declared trait method signature and optional default body.
type TraitMethodSig struct {
	TraitName  string
	Name       string
	Receiver   *ParamDecl
	Params     []ParamDecl
	RetType    *TypeRef
	Uses       []UsesDecl
	DefaultFn  *FnDecl
	HasDefault bool
}

// TraitDef represents a validated trait definition.
type TraitDef struct {
	Decl    *TraitDecl
	Name    string
	Bounds  []string // direct supertraits
	Methods map[string]*TraitMethodSig
	Order   []string // deterministic declaration order
}

// ImplWitness represents one resolved `impl Trait for Target` witness.
type ImplWitness struct {
	Decl        *ImplDecl
	TraitName   string
	Target      *TypeRef
	TargetKey   string
	TypeParams  []string
	TypeSpecs   []TypeParam
	IsBlanket   bool
	Specialized bool
	Imported    bool
	Methods     map[string]*FnDecl
}

// TraitEnv holds all validated traits and lexically visible impl witnesses.
// Resolution is strictly lexical (zero global orphan table, zero vtables).
type TraitEnv struct {
	Traits  map[string]*TraitDef
	Impls   map[string][]*ImplWitness
	AllImpl []*ImplWitness
}

// CheckAndResolveTraits validates trait definitions, supertrait cycles (KD2806),
// impl completeness (KD2801), method signature compatibility (KD2805), lexical
// impl ambiguity (KD2803), and overlapping @specialize impls (KD2804).
func CheckAndResolveTraits(file *File) (*TraitEnv, []diag.Diagnostic) {
	return CheckAndResolveTraitsWithImports(file, nil)
}

// CheckAndResolveTraitsWithImports validates traits in file with explicit
// lexically imported impl witnesses (supporting orphan-free foreign impls).
func CheckAndResolveTraitsWithImports(file *File, importedImpls []*ImplDecl) (*TraitEnv, []diag.Diagnostic) {
	env := &TraitEnv{
		Traits: make(map[string]*TraitDef),
		Impls:  make(map[string][]*ImplWitness),
	}
	var diags []diag.Diagnostic
	if file == nil {
		return env, nil
	}

	// 1. Register all trait declarations.
	for _, td := range file.Traits {
		def := &TraitDef{
			Decl:    td,
			Name:    td.Name,
			Bounds:  append([]string(nil), td.Bounds...),
			Methods: make(map[string]*TraitMethodSig, len(td.Methods)),
		}
		for _, m := range td.Methods {
			sig := extractTraitMethodSig(td.Name, m)
			def.Methods[sig.Name] = sig
			def.Order = append(def.Order, sig.Name)
		}
		env.Traits[td.Name] = def
	}

	// 2. Detect supertrait bound cycles (KD2806) via deterministic 3-color DFS.
	state := make(map[string]int, len(env.Traits)) // 0=unvisited, 1=visiting, 2=done
	var stack []string
	var visitTrait func(name string)
	visitTrait = func(name string) {
		st := state[name]
		if st == 2 {
			return
		}
		td, ok := env.Traits[name]
		if !ok {
			return
		}
		state[name] = 1
		stack = append(stack, name)
		for _, bound := range td.Bounds {
			if state[bound] == 1 {
				cycle := formatTraitCycle(stack, bound)
				diags = append(diags, makeTraitDiag(td.Decl.Pos, "KD2806",
					fmt.Sprintf("recursive trait bound cycle detected: %s", cycle),
					"break the supertrait cycle so trait bounds form a strict DAG"))
				continue
			}
			visitTrait(bound)
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
	}
	for _, td := range file.Traits {
		visitTrait(td.Name)
	}

	// 3. Also inspect trait type-param bounds for self-referential generic trait cycles.
	for _, td := range file.Traits {
		for _, tp := range td.TypeParamSpecs {
			for _, b := range tp.Bounds {
				if b == td.Name || traitReaches(env.Traits, b, td.Name, make(map[string]bool)) {
					diags = append(diags, makeTraitDiag(tp.Pos, "KD2806",
						fmt.Sprintf("recursive trait bound cycle involving %s and %s", td.Name, b),
						"remove the cyclic bound on the trait type parameter"))
				}
			}
		}
	}

	// 4. Register local and lexically imported trait impl witnesses.
	registerImpl := func(id *ImplDecl, imported bool) {
		if id == nil || id.Trait == nil || id.Target == nil {
			return // inherent impl blocks stay untouched
		}
		traitName := id.Trait.Name
		tpSet := make(map[string]bool, len(id.TypeParams))
		for _, tp := range id.TypeParams {
			tpSet[tp] = true
		}
		targetKey := typeRefKey(id.Target)
		isBlanket := len(id.TypeParams) > 0 && typeRefMentionsAny(id.Target, tpSet)
		w := &ImplWitness{
			Decl:        id,
			TraitName:   traitName,
			Target:      id.Target,
			TargetKey:   targetKey,
			TypeParams:  append([]string(nil), id.TypeParams...),
			TypeSpecs:   append([]TypeParam(nil), id.TypeParamSpecs...),
			IsBlanket:   isBlanket,
			Specialized: hasAttrName(id.Attrs, "specialize"),
			Imported:    imported,
			Methods:     make(map[string]*FnDecl, len(id.Methods)),
		}
		for _, m := range id.Methods {
			w.Methods[m.Name] = m
		}

		// Validate required methods and signatures when the trait definition is visible.
		if tdef, ok := env.Traits[traitName]; ok {
			for _, mname := range tdef.Order {
				req := tdef.Methods[mname]
				implFn, exists := w.Methods[mname]
				if !exists {
					if !req.HasDefault {
						diags = append(diags, makeTraitDiag(id.Pos, "KD2801",
							fmt.Sprintf("impl %s for %s is missing required method %q", traitName, id.Target.String(), mname),
							fmt.Sprintf("implement %q on %s or add a default body on trait %s", mname, id.Target.String(), traitName)))
					}
					continue
				}
				diags = append(diags, checkImplMethodSig(tdef, req, w, implFn)...)
			}
		}

		// Check duplicates / overlaps among already-registered witnesses for this trait.
		for _, prev := range env.Impls[traitName] {
			if prev.IsBlanket != w.IsBlanket {
				// Concrete impl always beats blanket impl regardless of @specialize.
				continue
			}
			if !w.IsBlanket && prev.TargetKey != w.TargetKey {
				continue
			}
			if w.IsBlanket && !blanketPatternsEqual(prev, w) {
				continue
			}
			// Same target / equal specificity.
			if prev.Specialized && w.Specialized {
				diags = append(diags, makeTraitDiag(id.Pos, "KD2804",
					fmt.Sprintf("overlapping @specialize impl %s for %s", traitName, id.Target.String()),
					"keep at most one @specialize impl per concrete target type"))
			} else if !prev.Specialized && !w.Specialized {
				diags = append(diags, makeTraitDiag(id.Pos, "KD2803",
					fmt.Sprintf("ambiguous lexical impl witness for %s on %s", traitName, id.Target.String()),
					"keep a single unambiguous impl in scope or narrow the imported module"))
			}
		}

		env.Impls[traitName] = append(env.Impls[traitName], w)
		env.AllImpl = append(env.AllImpl, w)
	}

	for _, id := range file.Impls {
		registerImpl(id, false)
	}
	for _, id := range importedImpls {
		registerImpl(id, true)
	}

	return env, diags
}

// ResolveImpl selects the unique highest-specificity impl witness for traitName
// and concrete target type. Returns (nil, nil) if none matches; returns KD2803
// or KD2804 diagnostics if multiple equal-specificity witnesses match.
func (env *TraitEnv) ResolveImpl(traitName string, target *TypeRef, pos ir.Pos) (*ImplWitness, []diag.Diagnostic) {
	if env == nil || target == nil {
		return nil, nil
	}
	candidates := env.Impls[traitName]
	targetKey := typeRefKey(target)

	var best []*ImplWitness
	bestRank := -1
	for _, w := range candidates {
		matched := false
		if !w.IsBlanket {
			matched = w.TargetKey == targetKey
		} else {
			_, matched = matchTypeRefPattern(w.Target, target, w.TypeParams)
		}
		if !matched {
			continue
		}
		rank := implSpecificity(w)
		if rank > bestRank {
			bestRank = rank
			best = []*ImplWitness{w}
		} else if rank == bestRank {
			best = append(best, w)
		}
	}
	if len(best) == 0 {
		return nil, nil
	}
	if len(best) > 1 {
		if best[0].Specialized && best[1].Specialized {
			return nil, []diag.Diagnostic{makeTraitDiag(pos, "KD2804",
				fmt.Sprintf("overlapping @specialize impl witnesses for %s on %s", traitName, target.String()),
				"keep at most one @specialize impl per concrete target type")}
		}
		return nil, []diag.Diagnostic{makeTraitDiag(pos, "KD2803",
			fmt.Sprintf("ambiguous impl witnesses for %s on %s", traitName, target.String()),
			"narrow imports so a single impl witness is visible at the call site")}
	}
	return best[0], nil
}

// CheckSatisfiesBound verifies that concrete target implements traitName and all
// of its transitive supertraits. Reports KD2802 when any required impl is missing.
func (env *TraitEnv) CheckSatisfiesBound(traitName string, target *TypeRef, pos ir.Pos) (*ImplWitness, []diag.Diagnostic) {
	var diags []diag.Diagnostic
	w, rdiags := env.ResolveImpl(traitName, target, pos)
	if len(rdiags) > 0 {
		return nil, rdiags
	}
	if w == nil {
		return nil, []diag.Diagnostic{makeTraitDiag(pos, "KD2802",
			fmt.Sprintf("type %s does not satisfy trait bound %s", target.String(), traitName),
			fmt.Sprintf("define `impl %s for %s` in scope or import the module providing it", traitName, target.String()))}
	}
	if tdef, ok := env.Traits[traitName]; ok {
		for _, super := range tdef.Bounds {
			_, sdiags := env.CheckSatisfiesBound(super, target, pos)
			diags = append(diags, sdiags...)
		}
	}
	if len(diags) > 0 {
		return nil, diags
	}
	return w, nil
}

// WitnessFnName returns the deterministic static witness function name for
// (target, methodName), e.g. `Item__score` (zero vtable, direct static call).
func WitnessFnName(target *TypeRef, methodName string) string {
	return sanitizeIdent(typeRefMangle(target)) + "__" + sanitizeIdent(methodName)
}

func implSpecificity(w *ImplWitness) int {
	// Specificity lattice: concrete+@specialize (3) > concrete (2) > blanket+@specialize (1) > blanket (0).
	score := 0
	if !w.IsBlanket {
		score += 2
	}
	if w.Specialized {
		score++
	}
	return score
}

func extractTraitMethodSig(traitName string, fn *FnDecl) *TraitMethodSig {
	sig := &TraitMethodSig{
		TraitName:  traitName,
		Name:       fn.Name,
		RetType:    fn.RetType,
		Uses:       append([]UsesDecl(nil), fn.Uses...),
		DefaultFn:  fn,
		HasDefault: fn.Body != nil,
	}
	if fn.Receiver != nil {
		cp := *fn.Receiver
		sig.Receiver = &cp
		sig.Params = append([]ParamDecl(nil), fn.Params...)
	} else if len(fn.Params) > 0 && fn.Params[0].Name == "self" {
		cp := fn.Params[0]
		sig.Receiver = &cp
		sig.Params = append([]ParamDecl(nil), fn.Params[1:]...)
	} else {
		sig.Params = append([]ParamDecl(nil), fn.Params...)
	}
	return sig
}

func checkImplMethodSig(tdef *TraitDef, req *TraitMethodSig, w *ImplWitness, implFn *FnDecl) []diag.Diagnostic {
	var diags []diag.Diagnostic
	got := extractTraitMethodSig(tdef.Name, implFn)
	subst := map[string]*TypeRef{"Self": w.Target}

	// Check receiver presence, mutability, and type.
	if (req.Receiver == nil) != (got.Receiver == nil) {
		diags = append(diags, makeTraitDiag(implFn.Pos, "KD2805",
			fmt.Sprintf("method %s.%s receiver does not match trait %s.%s", w.Target.String(), implFn.Name, tdef.Name, req.Name),
			"match the trait method receiver presence and mutability exactly"))
	} else if req.Receiver != nil {
		wantRecv := cloneTypeRefSubst(req.Receiver.TypeRef, subst)
		if !typeRefStructEqual(wantRecv, got.Receiver.TypeRef) || req.Receiver.Mutable != got.Receiver.Mutable {
			diags = append(diags, makeTraitDiag(got.Receiver.Pos, "KD2805",
				fmt.Sprintf("method %s.%s receiver type %s does not match trait %s.%s expected %s",
					w.Target.String(), implFn.Name, got.Receiver.TypeRef.String(), tdef.Name, req.Name, wantRecv.String()),
				"match the trait method receiver type and mutability exactly"))
		}
	}

	// Check parameter count and types.
	if len(req.Params) != len(got.Params) {
		diags = append(diags, makeTraitDiag(implFn.Pos, "KD2805",
			fmt.Sprintf("method %s.%s expects %d parameter(s) to match trait %s.%s, got %d",
				w.Target.String(), implFn.Name, len(req.Params), tdef.Name, req.Name, len(got.Params)),
			"match the trait method parameter list exactly"))
	} else {
		for i := range req.Params {
			wantPT := cloneTypeRefSubst(req.Params[i].TypeRef, subst)
			if !typeRefStructEqual(wantPT, got.Params[i].TypeRef) {
				diags = append(diags, makeTraitDiag(got.Params[i].Pos, "KD2805",
					fmt.Sprintf("method %s.%s parameter %d has type %s, trait %s.%s requires %s",
						w.Target.String(), implFn.Name, i+1, got.Params[i].TypeRef.String(), tdef.Name, req.Name, wantPT.String()),
					"match the trait method parameter types exactly"))
			}
		}
	}

	// Check return type (nil and void are treated equivalently).
	wantRet := normalizeVoidTypeRef(cloneTypeRefSubst(req.RetType, subst))
	gotRet := normalizeVoidTypeRef(got.RetType)
	if !typeRefStructEqual(wantRet, gotRet) {
		diags = append(diags, makeTraitDiag(implFn.Pos, "KD2805",
			fmt.Sprintf("method %s.%s returns %s, trait %s.%s requires %s",
				w.Target.String(), implFn.Name, gotRet.String(), tdef.Name, req.Name, wantRet.String()),
			"match the trait method return type exactly"))
	}

	// Check capability effect compatibility: impl cannot require undeclared `uses`.
	if len(got.Uses) > len(req.Uses) && len(req.Uses) == 0 {
		diags = append(diags, makeTraitDiag(implFn.Pos, "KD2805",
			fmt.Sprintf("method %s.%s adds uses capability effect not declared by trait %s.%s",
				w.Target.String(), implFn.Name, tdef.Name, req.Name),
			"declare the required capability row on the trait method or keep the impl pure"))
	}

	return diags
}

func normalizeVoidTypeRef(tr *TypeRef) *TypeRef {
	if tr == nil {
		return &TypeRef{Kind: "prim", Name: "void"}
	}
	return tr
}

func typeRefStructEqual(a, b *TypeRef) bool {
	return typeRefKey(a) == typeRefKey(b)
}

func typeRefKey(tr *TypeRef) string {
	if tr == nil {
		return "void"
	}
	switch tr.Kind {
	case "prim", "named", "const_int":
		return tr.Name
	case "slice":
		if tr.Mutable {
			return "[]mut " + typeRefKey(tr.Elem)
		}
		return "[]" + typeRefKey(tr.Elem)
	case "array":
		if tr.ArrayLenConst != "" {
			return fmt.Sprintf("[%s]%s", tr.ArrayLenConst, typeRefKey(tr.Elem))
		}
		return fmt.Sprintf("[%d]%s", tr.ArrayLen, typeRefKey(tr.Elem))
	case "ptr":
		if tr.Mutable {
			return "*mut " + typeRefKey(tr.Elem)
		}
		return "*" + typeRefKey(tr.Elem)
	case "ref":
		if tr.Mutable {
			return "&mut " + typeRefKey(tr.Elem)
		}
		return "&" + typeRefKey(tr.Elem)
	case "opt":
		return "?" + typeRefKey(tr.Elem)
	case "err":
		return "!" + typeRefKey(tr.Elem)
	case "err_union":
		if tr.ErrUnion == nil {
			return "!" + typeRefKey(tr.Elem)
		}
		parts := make([]string, len(tr.ErrUnion.ErrTypes))
		for i, et := range tr.ErrUnion.ErrTypes {
			parts[i] = typeRefKey(et)
		}
		return fmt.Sprintf("%s!(%s)", typeRefKey(tr.ErrUnion.OkType), strings.Join(parts, "|"))
	case "chan":
		return "chan<" + typeRefKey(tr.Elem) + ">"
	case "generic":
		parts := make([]string, len(tr.Args))
		for i, arg := range tr.Args {
			parts[i] = typeRefKey(arg)
		}
		return fmt.Sprintf("%s<%s>", tr.Name, strings.Join(parts, ","))
	default:
		return tr.String()
	}
}

func typeRefMangle(tr *TypeRef) string {
	if tr == nil {
		return "void"
	}
	switch tr.Kind {
	case "prim", "named", "const_int":
		return sanitizeIdent(tr.Name)
	case "slice":
		if tr.Mutable {
			return "slice_mut_" + typeRefMangle(tr.Elem)
		}
		return "slice_" + typeRefMangle(tr.Elem)
	case "array":
		if tr.ArrayLenConst != "" {
			return "arr" + sanitizeIdent(tr.ArrayLenConst) + "_" + typeRefMangle(tr.Elem)
		}
		return fmt.Sprintf("arr%d_%s", tr.ArrayLen, typeRefMangle(tr.Elem))
	case "ptr":
		if tr.Mutable {
			return "ptr_mut_" + typeRefMangle(tr.Elem)
		}
		return "ptr_" + typeRefMangle(tr.Elem)
	case "ref":
		if tr.Mutable {
			return "ref_mut_" + typeRefMangle(tr.Elem)
		}
		return "ref_" + typeRefMangle(tr.Elem)
	case "opt":
		return "opt_" + typeRefMangle(tr.Elem)
	case "err":
		return "err_" + typeRefMangle(tr.Elem)
	case "chan":
		return "chan_" + typeRefMangle(tr.Elem)
	case "generic":
		parts := make([]string, len(tr.Args))
		for i, arg := range tr.Args {
			parts[i] = typeRefMangle(arg)
		}
		return sanitizeIdent(tr.Name) + "__" + strings.Join(parts, "__")
	default:
		return sanitizeIdent(tr.String())
	}
}

func typeRefMentionsAny(tr *TypeRef, set map[string]bool) bool {
	if tr == nil {
		return false
	}
	switch tr.Kind {
	case "named":
		return set[tr.Name]
	case "slice", "array", "ptr", "ref", "opt", "err", "chan":
		return typeRefMentionsAny(tr.Elem, set)
	case "generic":
		for _, a := range tr.Args {
			if typeRefMentionsAny(a, set) {
				return true
			}
		}
	case "err_union":
		if tr.ErrUnion != nil {
			if typeRefMentionsAny(tr.ErrUnion.OkType, set) {
				return true
			}
			for _, et := range tr.ErrUnion.ErrTypes {
				if typeRefMentionsAny(et, set) {
					return true
				}
			}
		}
	}
	return false
}

func matchTypeRefPattern(pat, actual *TypeRef, typeParams []string) (map[string]*TypeRef, bool) {
	tpSet := make(map[string]bool, len(typeParams))
	for _, tp := range typeParams {
		tpSet[tp] = true
	}
	subst := make(map[string]*TypeRef, len(typeParams))
	if !unifyTypeRefPat(pat, actual, tpSet, subst) {
		return nil, false
	}
	return subst, true
}

func unifyTypeRefPat(pat, actual *TypeRef, tpSet map[string]bool, subst map[string]*TypeRef) bool {
	if pat == nil || actual == nil {
		return pat == actual
	}
	if pat.Kind == "named" && tpSet[pat.Name] {
		if prev, exists := subst[pat.Name]; exists {
			return typeRefKey(prev) == typeRefKey(actual)
		}
		subst[pat.Name] = actual
		return true
	}
	if pat.Kind != actual.Kind {
		return false
	}
	switch pat.Kind {
	case "prim", "named", "const_int":
		return pat.Name == actual.Name
	case "slice", "ptr", "ref":
		return pat.Mutable == actual.Mutable && unifyTypeRefPat(pat.Elem, actual.Elem, tpSet, subst)
	case "array":
		return pat.ArrayLen == actual.ArrayLen && pat.ArrayLenConst == actual.ArrayLenConst &&
			unifyTypeRefPat(pat.Elem, actual.Elem, tpSet, subst)
	case "opt", "err", "chan":
		return unifyTypeRefPat(pat.Elem, actual.Elem, tpSet, subst)
	case "generic":
		if pat.Name != actual.Name || len(pat.Args) != len(actual.Args) {
			return false
		}
		for i := range pat.Args {
			if !unifyTypeRefPat(pat.Args[i], actual.Args[i], tpSet, subst) {
				return false
			}
		}
		return true
	default:
		return typeRefKey(pat) == typeRefKey(actual)
	}
}

func blanketPatternsEqual(a, b *ImplWitness) bool {
	if len(a.TypeParams) != len(b.TypeParams) {
		return false
	}
	// Normalize both blanket target patterns by alpha-renaming type params positionally.
	mapA := make(map[string]*TypeRef, len(a.TypeParams))
	mapB := make(map[string]*TypeRef, len(b.TypeParams))
	for i := range a.TypeParams {
		ph := &TypeRef{Kind: "named", Name: fmt.Sprintf("$T%d", i)}
		mapA[a.TypeParams[i]] = ph
		mapB[b.TypeParams[i]] = ph
	}
	return typeRefKey(cloneTypeRefSubst(a.Target, mapA)) == typeRefKey(cloneTypeRefSubst(b.Target, mapB))
}

func traitReaches(traits map[string]*TraitDef, start, target string, seen map[string]bool) bool {
	if seen[start] {
		return false
	}
	seen[start] = true
	td, ok := traits[start]
	if !ok {
		return false
	}
	for _, b := range td.Bounds {
		if b == target || traitReaches(traits, b, target, seen) {
			return true
		}
	}
	return false
}

func formatTraitCycle(stack []string, target string) string {
	idx := 0
	for i := range stack {
		if stack[i] == target {
			idx = i
			break
		}
	}
	parts := append(append([]string(nil), stack[idx:]...), target)
	return strings.Join(parts, " -> ")
}

func hasAttrName(attrs []Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

func makeTraitDiag(pos ir.Pos, code, msg, hint string) diag.Diagnostic {
	line := pos.Line
	if line <= 0 {
		line = 1
	}
	col := pos.Col
	if col <= 0 {
		col = 1
	}
	return diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     line,
		Col:      col,
		Message:  msg,
		Hint:     hint,
	}
}
