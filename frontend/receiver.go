package frontend

import (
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
	if sd := c.genericStructs[recv.Name]; sd != nil {
		owner = sd.TypeParams
	} else if ed := c.genericEnums[recv.Name]; ed != nil {
		owner = ed.TypeParams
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
	key := recv.Name + "." + fn.Name
	if c.genericMethods[key] != nil {
		c.errf(fn.Pos, "KD2001", "", "duplicate method %s", key)
		return true
	}
	tmpl := cloneFnDeclShallow(fn)
	tmpl.TypeParams = slices.Clone(params)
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
	tmpl := c.genericMethods[info.base+"."+field]
	if tmpl == nil {
		return nil
	}
	name := sanitizeIdent(base.Name) + "__" + field
	if c.cf.FnSigs[name] != nil {
		c.errf(pos, "KD2001", "rename the conflicting function", "method %s conflicts with function %s", key, name)
		return nil
	}
	sig, _ := c.instantiateTemplate(tmpl, name, info.args, pos)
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
