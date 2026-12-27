package frontend

import (
	"fmt"
	"slices"

	"github.com/odvcencio/kuda/ir"
)

// ReceiverParameters binds a generic struct or enum's parameters in its
// methods. The owner spelling is sufficient. An explicit parameter list
// may rename the parameters, but must bind each slot once and in order.
// A concrete receiver such as Box<i64> declares an ordinary method.
func ReceiverParameters(owner, args, explicit []string) []string {
	if len(owner) == 0 || len(owner) != len(args) {
		return nil
	}
	names := owner
	if len(explicit) != 0 {
		names = explicit
	}
	if !slices.Equal(names, args) {
		return nil
	}
	for i, name := range names {
		if name == "" || slices.Contains(names[:i], name) {
			return nil
		}
	}
	return names
}

func (cf *CheckedFile) isTemplate(fn *FnDecl) bool {
	return len(fn.TypeParams) > 0 || cf.recvTemplates[fn]
}

// Check names in a template's signature even if no call instantiates it.
// Leave layout, substitution and const arguments to specialization.
func (c *checker) checkTemplateSignature(fn *FnDecl, params []string) {
	var visit func(*TypeRef)
	visit = func(t *TypeRef) {
		if t == nil {
			return
		}
		if t.Kind == "named" && t.Name != "Self" && !slices.Contains(params, t.Name) {
			c.resolveTypeInner(t)
		}
		if t.ErrUnion != nil {
			visit(t.ErrUnion.OkType)
			for _, e := range t.ErrUnion.ErrTypes {
				visit(e)
			}
			return
		}
		visit(t.Elem)
		for _, arg := range t.Args {
			visit(arg)
		}
		if t.Kind == "generic" {
			c.checkGenericName(t)
		}

	}
	for _, p := range fn.Params {
		visit(p.TypeRef)
	}
	visit(fn.RetType)
}

// Keep templates out of the global function namespace. Two collection
// types can both have a Get method, even if there is a free function Get.
func (c *checker) registerReceiverTemplate(fn *FnDecl) bool {
	if fn.Receiver == nil {
		return false
	}
	recv := stripRefTypeRef(fn.Receiver.TypeRef)
	if recv == nil {
		return false
	}
	var owner []string
	var ownerSpecs []TypeParam
	if sd := c.lookupGenericStruct(recv.Name, len(recv.Args)); sd != nil {
		owner = sd.TypeParams
		ownerSpecs = sd.TypeParamSpecs
	} else if ed := c.genericEnums[recv.Name]; ed != nil {
		owner = ed.TypeParams
		ownerSpecs = ed.TypeParamSpecs
	}
	if len(owner) == 0 && len(fn.TypeParams) == 0 {
		return false
	}
	params := receiverParams(owner, recv, fn.TypeParams)
	if len(params) == 0 {
		if len(fn.TypeParams) == 0 {
			return false
		}
		c.errf(fn.Pos, "KD2501", "bind each receiver parameter in declaration order", "method %s.%s has type parameters that cannot be inferred from its receiver", recv.Name, fn.Name)
		return true
	}
	c.checkTemplateSignature(fn, params)
	c.cf.recvTemplates[fn] = true
	key := genericArityKey(recv.Name, len(params)) + "." + fn.Name
	if c.genericMethods[key] != nil {
		c.errf(fn.Pos, "KD2001", "", "duplicate method %s", recv.Name+"."+fn.Name)
		return true
	}
	tmpl := cloneFnDeclShallow(fn)
	tmpl.TypeParams = slices.Clone(params)
	if len(ownerSpecs) == len(params) {
		specs := make([]TypeParam, len(params))
		for i, sp := range ownerSpecs {
			sp.Name = params[i]
			specs[i] = sp
		}
		tmpl.TypeParamSpecs = specs
	}
	tmpl.Params = append([]ParamDecl{*tmpl.Receiver}, tmpl.Params...)
	tmpl.Receiver = nil
	c.genericMethods[key] = tmpl
	return true
}

func (c *checker) receiverMethod(base ir.Type, field string, pos ir.Pos) *MethodInfo {
	key := base.Name + "." + field
	if m := c.cf.Methods[key]; m != nil {
		return m
	}
	info, ok := c.structMeta[base.Name]
	if !ok {
		info, ok = c.enumMeta[base.Name]
	}
	if !ok {
		return nil
	}
	tmpl := c.genericMethods[genericArityKey(info.base, len(info.args))+"."+field]
	if tmpl == nil {
		tmpl = c.genericMethods[info.base+"."+field]
	}
	if tmpl == nil {
		return nil
	}
	name := sanitizeIdent(base.Name) + "__" + field
	if c.cf.FnSigs[name] != nil {
		c.errf(pos, "KD2001", "rename the conflicting function", "method %s conflicts with function %s", key, name)
		return nil
	}
	argVals := info.argVals
	if len(argVals) == 0 && len(info.args) > 0 {
		argVals = resolvedFromTypes(info.args, pos)
	}
	sig, _ := c.instantiateTemplateArgs(tmpl, name, argVals, pos)
	if sig == nil {
		return nil
	}
	mi := &MethodInfo{FnName: name, SelfTy: sig.Params[0].Type, Sig: sig,
		viewField: directViewField(tmpl.Body, tmpl.Params[0].Name)}
	c.cf.Methods[key] = mi
	return mi
}

func receiverParams(owner []string, recv *TypeRef, explicit []string) []string {
	args := make([]string, len(recv.Args))
	for i, a := range recv.Args {
		args[i] = a.String()
	}
	return ReceiverParameters(owner, args, explicit)
}

// Iterate a borrowed view using the same method call, effect and lifetime
// checks as an explicit receiver.Items(). Leave the source AST untouched.
func (c *checker) iterationView(ctx *fnCheckCtx, s *ForStmt, recv ir.Type, depth int) *CallExpr {
	base := recv
	if (base.Kind == ir.TypeRef || base.Kind == ir.TypePtr) && base.Elem != nil {
		base = *base.Elem
	}
	if base.Kind != ir.TypeStruct && base.Kind != ir.TypeEnum {
		return nil
	}
	method := c.receiverMethod(base, "Items", s.Pos)
	if method == nil || method.SelfTy.Kind != ir.TypeRef || method.SelfTy.Mutable ||
		len(method.Sig.Params) != 1 || method.Sig.Ret.Kind != ir.TypeSlice || method.Sig.Ret.Mutable {
		return nil
	}
	p := s.Iter.ExprPos()
	field := &FieldExpr{Pos: p, Target: s.Iter, Field: "Items"}
	call := &CallExpr{Pos: p, Callee: field}
	ty, _ := c.checkReceiverCall(ctx, call, field, method, base, recv, depth)
	c.cf.ExprTypes[call] = ty
	c.cf.iterationViews[s] = call
	if ctx.borrows != nil {
		c.recordBorrow(ctx, call, ty, ir.TyInvalid)
	}
	return call
}

func (c *checker) checkReceiverCall(ctx *fnCheckCtx, ex *CallExpr, fe *FieldExpr, mi *MethodInfo, baseTy, recvTy ir.Type, recvDepth int) (ir.Type, int) {
	if ctx != nil {
		ctx.callees[mi.FnName] = true
	}
	wantArgs := len(mi.Sig.Params) - 1
	if len(ex.Args) != wantArgs {
		c.errf(ex.Pos, "KD2040", "", "method %s.%s expects %d argument(s), got %d", baseTy.Name, fe.Field, wantArgs, len(ex.Args))
	}
	selfMode := "as_is"
	switch {
	case mi.SelfTy.Kind == ir.TypeRef && mi.SelfTy.Mutable:
		if recvTy.Kind == ir.TypeRef || recvTy.Kind == ir.TypePtr {
			if !recvTy.Mutable {
				c.errf(ex.Pos, "KD2015", "borrow the receiver mutably as &mut",
					"cannot call &mut method %s.%s on immutable reference %s", baseTy.Name, fe.Field, recvTy)
			}
			selfMode = "as_is"
		} else {
			if root := rootIdent(fe.Target); root != "" && ctx != nil {
				if b := ctx.scope.lookup(root); b != nil && !b.mutable {
					c.errf(ex.Pos, "KD2015", "declare the receiver binding with `var`",
						"cannot call &mut method %s.%s on immutable binding %q", baseTy.Name, fe.Field, root)
				}
			}
			selfMode = "addr_mut"
		}
	case mi.SelfTy.Kind == ir.TypeRef && !mi.SelfTy.Mutable:
		if recvTy.Kind == ir.TypeRef || recvTy.Kind == ir.TypePtr {
			selfMode = "as_is"
		} else {
			selfMode = "addr"
		}
	default:
		if recvTy.Kind == ir.TypeRef || recvTy.Kind == ir.TypePtr {
			selfMode = "deref"
		} else {
			selfMode = "as_is"
		}
	}
	c.cf.MethodCalls[ex] = MethodCallInfo{
		Target:   mi.FnName,
		SelfMode: selfMode,
		SelfTy:   mi.SelfTy,
	}
	maxDepth := recvDepth
	for i, a := range ex.Args {
		var pty ir.Type
		if i+1 < len(mi.Sig.Params) {
			pty = mi.Sig.Params[i+1].Type
		}
		at, ad := c.checkExprWithDepth(a, ctx, pty)
		if ad > maxDepth {
			maxDepth = ad
		}
		if i+1 < len(mi.Sig.Params) {
			c.checkAssignable(a.ExprPos(), pty, at, fmt.Sprintf("argument %d of %s.%s", i+1, baseTy.Name, fe.Field))
		}
		if pty.Kind == ir.TypeFid {
			c.consumeIfLinearMove(ctx, a)
		}
	}
	retDepth := 0
	if len(c.borrowShape(mi.Sig.Ret)) != 0 {
		retDepth = maxDepth
	}
	return mi.Sig.Ret, retDepth
}
