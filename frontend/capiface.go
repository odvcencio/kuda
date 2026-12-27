package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// capIfaceEnv tracks validated Wave 4C capability interfaces and schema bindings.
type capIfaceEnv struct {
	interfaces  map[string]*ir.CapInterface
	ifaceOrder  []*ir.CapInterface
	bindings    []*ir.CapBinding
	byKey       map[string]*ir.CapBinding // "schema:iface" -> binding
	byOpener    map[string]*ir.CapBinding // "Schema_open_entry_as_Iface" -> binding
	bindingByID map[uint32]*ir.CapBinding
	nextID      uint32
}

func newCapIfaceEnv() *capIfaceEnv {
	return &capIfaceEnv{
		interfaces:  make(map[string]*ir.CapInterface),
		byKey:       make(map[string]*ir.CapBinding),
		byOpener:    make(map[string]*ir.CapBinding),
		bindingByID: make(map[uint32]*ir.CapBinding),
		nextID:      1,
	}
}

func (c *checker) checkAndRegisterCapInterfaces() {
	if c.cf.CapIfaces == nil {
		c.cf.CapIfaces = newCapIfaceEnv()
	}
	env := c.cf.CapIfaces

	// 1. Validate every `capability` declaration against the 7-verb contract.
	for _, decl := range c.cf.File.Capabilities {
		if decl == nil || decl.Name == "" {
			continue
		}
		ci := &ir.CapInterface{
			Name: decl.Name,
			Pub:  decl.Pub,
			Pos:  decl.Pos,
		}
		for _, m := range decl.Methods {
			verbMask, need, ok := ir.ParseCapVerb(m.Name)
			if !ok {
				c.errf(m.Pos, "KD4210", "use one of open, walk, read, write, ctl, stat, watch, or clunk",
					"unknown capability verb %q on interface %s", m.Name, decl.Name)
				continue
			}
			var params []ir.Local
			for i, p := range m.Params {
				params = append(params, ir.Local{
					ID:      i,
					Name:    p.Name,
					RawName: p.Name,
					Type:    c.resolveType(p.TypeRef),
					IsParam: true,
					Mutable: p.Mutable,
				})
			}
			retTy := c.resolveType(m.Ret)
			if !c.checkCapMethodSig(m.Pos, decl.Name, m.Name, params, retTy) {
				continue
			}
			ci.Methods = append(ci.Methods, ir.CapMethod{
				Verb:     m.Name,
				VerbMask: verbMask,
				Params:   params,
				Ret:      retTy,
				Need:     need,
				Pos:      m.Pos,
			})
		}
		env.interfaces[ci.Name] = ci
		env.ifaceOrder = append(env.ifaceOrder, ci)
	}

	// 2. Validate `impl Interface for Schema {}` capability bindings.
	srcFile := c.cf.Phase15OrigFile
	if srcFile == nil {
		srcFile = c.cf.File
	}
	for _, im := range srcFile.Impls {
		if im == nil || im.Trait == nil || im.Target == nil {
			continue
		}
		ifaceName := im.Trait.Name
		ci, isCapIface := env.interfaces[ifaceName]
		if !isCapIface {
			continue
		}
		schemaName := im.Target.Name
		cd, ok := c.cf.Caps[schemaName]
		if !ok {
			c.errf(im.Pos, "KD4211", "declare `cap "+schemaName+" at \"/...\" { ... }` before implementing "+ifaceName,
				"capability binding target %q is not a declared `cap` schema", schemaName)
			continue
		}
		// Enforce KD7004 schema bounds (<= 3 path segments, <= 16 entries).
		mount := capMountPath(cd)
		segs := countPathSegments(mount)
		if segs > 3 {
			c.errf(cd.Pos, "KD7004", "keep capability schema paths to 3 segments or fewer",
				"cap %s path %q has %d segments (max 3)", cd.Name, mount, segs)
		}
		if len(cd.Entries) > 16 {
			c.errf(cd.Pos, "KD7004", "keep capability schema entries to 16 or fewer",
				"cap %s declares %d entries (max 16)", cd.Name, len(cd.Entries))
		}

		// Resolve @entry("name") attribute.
		entryName := attrStringValue(im.Attrs, "entry")
		if entryName == "" {
			if len(cd.Entries) == 1 {
				entryName = cd.Entries[0].Name
			} else {
				c.errf(im.Pos, "KD4211", "annotate the binding with `@entry(\"<entry>\")`",
					"ambiguous capability binding for %s on %s: specify `@entry(\"...\")`", ifaceName, schemaName)
				continue
			}
		}
		var matched *ir.CapEntry
		for i := range cd.Entries {
			if cd.Entries[i].Name == entryName {
				matched = &cd.Entries[i]
				break
			}
		}
		if matched == nil {
			c.errf(im.Pos, "KD4211", "choose an entry declared inside `cap "+schemaName+"`",
				"cap schema %s has no entry %q for %s", schemaName, entryName, ifaceName)
			continue
		}

		// Verify entry mode subsumes every verb's required mode.
		reqMode := ci.MaxMode()
		if !matched.Mode.Subsumes(reqMode) {
			c.errf(im.Pos, "KD4211",
				fmt.Sprintf("grant mode %s (or stronger) on %s.%s or narrow the interface", reqMode, schemaName, entryName),
				"entry %s.%s mode %s does not subsume %s requirement %s",
				schemaName, entryName, matched.Mode, ifaceName, reqMode)
			continue
		}

		key := schemaName + ":" + ifaceName
		if _, dup := env.byKey[key]; dup {
			c.errf(im.Pos, "KD4211", "keep only one binding per (schema, interface) pair",
				"duplicate capability binding for %s on %s", ifaceName, schemaName)
			continue
		}

		fullPath := joinCapPath(mount, matched.Name)
		binding := &ir.CapBinding{
			ID:        env.nextID,
			Schema:    schemaName,
			Entry:     matched.Name,
			Interface: ifaceName,
			Path:      fullPath,
			Mode:      matched.Mode,
			VerbMask:  ci.VerbMask(),
			Pos:       im.Pos,
		}
		env.nextID++
		env.bindings = append(env.bindings, binding)
		env.byKey[key] = binding
		env.bindingByID[binding.ID] = binding

		// Synthesize Schema_open_<entry>_as_<Iface>() -> !Grant<Schema,Iface>.
		entIdent := sanitizeIdent(matched.Name)
		openerName := schemaName + "_open_" + entIdent + "_as_" + ifaceName
		grantTy := ir.GrantOf(schemaName, ifaceName)
		env.byOpener[openerName] = binding
		c.cf.FnSigs[openerName] = &FnSig{
			Name:    openerName,
			Targets: ir.TargetAll,
			Ret:     ir.ResultOf(grantTy, nil),
			Uses:    []ir.UsesRow{{Path: fullPath, Mode: matched.Mode, Pos: im.Pos}},
			Attrs:   []string{"cap_synth:" + schemaName},
			Pos:     im.Pos,
			EndPos:  im.EndPos,
		}
	}
}

func (c *checker) checkCapMethodSig(pos ir.Pos, ifaceName, verb string, params []ir.Local, ret ir.Type) bool {
	isResultUsize := ret.Kind == ir.TypeResult && ret.Elem != nil && ret.Elem.Kind == ir.TypeUsize
	switch verb {
	case "read", "stat", "watch":
		if len(params) != 1 || params[0].Type.Kind != ir.TypeSlice || !params[0].Type.Mutable ||
			params[0].Type.Elem == nil || params[0].Type.Elem.Kind != ir.TypeU8 || !isResultUsize {
			c.errf(pos, "KD4210", "use signature `"+verb+"(dst: []mut u8) -> !usize`",
				"capability %s.%s must have signature `([]mut u8) -> !usize`", ifaceName, verb)
			return false
		}
		return true
	case "write", "ctl":
		if len(params) != 1 || params[0].Type.Kind != ir.TypeSlice ||
			params[0].Type.Elem == nil || params[0].Type.Elem.Kind != ir.TypeU8 || !isResultUsize {
			c.errf(pos, "KD4210", "use signature `"+verb+"(src: []u8) -> !usize`",
				"capability %s.%s must have signature `([]u8) -> !usize`", ifaceName, verb)
			return false
		}
		return true
	case "clunk":
		if len(params) != 0 || ret.Kind != ir.TypeVoid {
			c.errf(pos, "KD4210", "use signature `clunk() -> void`",
				"capability %s.clunk must have signature `() -> void`", ifaceName)
			return false
		}
		return true
	case "open", "walk":
		return true
	default:
		c.errf(pos, "KD4210", "use one of the 7 Plan 9 verbs",
			"unknown capability verb %q on %s", verb, ifaceName)
		return false
	}
}

func countPathSegments(p string) int {
	trimmed := strings.Trim(strings.TrimSpace(p), "/")
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "/"))
}

func attrStringValue(attrs []Attr, name string) string {
	for _, a := range attrs {
		if a.Name != name {
			continue
		}
		for _, arg := range a.Args {
			if arg.Key == "" || arg.Key == "entry" || arg.Key == "name" {
				return unquoteString(arg.Value)
			}
		}
	}
	return ""
}

// resolveGrantTypeRef resolves `Grant<Schema, Iface>` generic type syntax to `ir.TypeGrant`.
func (c *checker) resolveGrantTypeRef(tr *TypeRef) (ir.Type, bool) {
	if tr == nil || tr.Kind != "generic" || tr.Name != "Grant" || len(tr.Args) != 2 {
		return ir.TyInvalid, false
	}
	schema := tr.Args[0].Name
	iface := tr.Args[1].Name
	return ir.GrantOf(schema, iface), true
}

// checkGrantCall checks `g.read(dst)`, `g.write(src)`, `delegate(&g)`, `revoke(&g)`, `clunk(g)`,
// and synthesized `Schema_open_<entry>_as_<Iface>()` calls.
func (c *checker) checkGrantCall(ex *CallExpr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int, bool) {
	env := c.cf.CapIfaces
	if env == nil {
		return ir.TyInvalid, 0, false
	}

	// 1. Synthesized opener: Schema_open_<entry>_as_<Iface>()
	if id, ok := ex.Callee.(*IdentExpr); ok {
		if binding, ok := env.byOpener[id.Name]; ok {
			if len(ex.Args) != 0 {
				c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", id.Name, len(ex.Args))
			}
			if ctx != nil {
				ctx.directCaps = append(ctx.directCaps, ir.UsesRow{
					Path: binding.Path,
					Mode: binding.Mode,
					Pos:  ex.Pos,
				})
			}
			c.cf.CapOpenerCalls[ex] = binding.ID
			return ir.ResultOf(ir.GrantOf(binding.Schema, binding.Interface), nil), 0, true
		}

		// 2. `delegate(&parent)` returning `!Grant<ChildSchema, ChildIface>`
		if id.Name == "delegate" && len(ex.Args) == 1 {
			argTy := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
			parentTy := argTy
			if parentTy.Kind == ir.TypeRef && parentTy.Elem != nil {
				parentTy = *parentTy.Elem
			}
			if parentTy.Kind == ir.TypeGrant {
				parentKey := parentTy.Name
				parentBind := env.byKey[parentKey]
				// Expected type may be `Grant<S, I>` or `!Grant<S, I>`.
				targetTy := expected
				if targetTy.Kind == ir.TypeResult && targetTy.Elem != nil {
					targetTy = *targetTy.Elem
				}
				if targetTy.Kind != ir.TypeGrant {
					c.errf(ex.Pos, "KD4211", "annotate destination as `Grant<Schema, Interface>`",
						"cannot infer target grant type for `delegate(&parent)`")
					return ir.TyInvalid, 0, true
				}
				childBind := env.byKey[targetTy.Name]
				if childBind == nil || parentBind == nil {
					c.errf(ex.Pos, "KD4211", "declare `@entry(...) impl Interface for Schema {}`",
						"missing capability binding for delegation from %s to %s", parentTy, targetTy)
					return ir.ResultOf(targetTy, nil), 0, true
				}
				// Check static revocation on parent.
				if pRoot := grantIdent(ex.Args[0]); pRoot != "" && ctx != nil {
					if b := ctx.scope.lookup(pRoot); b != nil && b.revoked {
						c.errf(ex.Pos, "KD4214", "do not delegate from a revoked grant",
							"cannot delegate from revoked grant %q", pRoot)
					}
				}
				// Check attenuation: equal or descendant path, subsumed mode, subset of verbs.
				if !ir.GrantCanAttenuate(parentBind.Path, parentBind.Mode, parentBind.VerbMask,
					childBind.Path, childBind.Mode, childBind.VerbMask) {
					c.errf(ex.Pos, "KD4212", "narrow the target capability mode, path, or verbs",
						"delegation from %s (%s %s [%s]) to %s (%s %s [%s]) widens authority",
						parentTy, parentBind.Path, parentBind.Mode, parentBind.VerbMask,
						targetTy, childBind.Path, childBind.Mode, childBind.VerbMask)
				}
				c.cf.CapDelegateCalls[ex] = childBind.ID
				return ir.ResultOf(targetTy, nil), 0, true
			}
		}

		// 3. `revoke(&grant)`
		if id.Name == "revoke" && len(ex.Args) == 1 {
			argTy := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
			innerTy := argTy
			if innerTy.Kind == ir.TypeRef && innerTy.Elem != nil {
				innerTy = *innerTy.Elem
			}
			if innerTy.Kind == ir.TypeGrant {
				if root := grantIdent(ex.Args[0]); root != "" && ctx != nil {
					if b := ctx.scope.lookup(root); b != nil {
						b.revoked = true
					}
				}
				c.cf.CapRevokeCalls[ex] = true
				return ir.TyVoid, 0, true
			}
		}

		// 4. `clunk(grant)` consumes even a revoked grant handle.
		if id.Name == "clunk" && len(ex.Args) == 1 {
			argTy := c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
			if argTy.Kind == ir.TypeGrant {
				c.consumeIfLinearMove(ctx, ex.Args[0])
				c.cf.CapClunkCalls[ex] = true
				return ir.TyVoid, 0, true
			}
		}
	}

	// 5. Verb method call on a Grant handle: `g.read(dst)`, `g.write(src)`, ...
	if fe, ok := ex.Callee.(*FieldExpr); ok {
		recvTy := c.checkExpr(fe.Target, ctx, ir.TyInvalid)
		grantTy := recvTy
		if grantTy.Kind == ir.TypeRef && grantTy.Elem != nil {
			grantTy = *grantTy.Elem
		}
		if grantTy.Kind != ir.TypeGrant {
			return ir.TyInvalid, 0, false
		}
		verbMask, needMode, isVerb := ir.ParseCapVerb(fe.Field)
		if !isVerb {
			c.errf(ex.Pos, "KD4210", "use one of read, write, ctl, stat, watch, or clunk",
				"unknown verb %q on %s", fe.Field, grantTy)
			return ir.TyInvalid, 0, true
		}
		if root := grantIdent(fe.Target); root != "" && ctx != nil {
			if b := ctx.scope.lookup(root); b != nil {
				if b.revoked {
					c.errf(ex.Pos, "KD4214", "clunk the revoked grant instead of invoking "+fe.Field,
						"cannot invoke %s on revoked grant %q", fe.Field, root)
				}
				if b.moved || b.consumed {
					c.errf(ex.Pos, "KD3004", "borrow the grant with `&` or stop using it after move",
						"use of moved/clunked grant %q", root)
				}
			}
		}
		ifaceName := ir.GrantInterface(grantTy)
		ci := env.interfaces[ifaceName]
		if ci == nil || ci.VerbMask()&verbMask == 0 {
			c.errf(ex.Pos, "KD4212", "use a grant interface that declares `"+fe.Field+"`",
				"grant %s does not authorize verb %q", grantTy, fe.Field)
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		if ctx != nil {
			if bind := env.byKey[grantTy.Name]; bind != nil {
				ctx.directCaps = append(ctx.directCaps, ir.UsesRow{
					Path: bind.Path,
					Mode: needMode,
					Pos:  ex.Pos,
				})
			}
		}
		if fe.Field == "clunk" {
			c.consumeIfLinearMove(ctx, fe.Target)
			c.cf.CapClunkCalls[ex] = true
			return ir.TyVoid, 0, true
		}
		c.cf.CapInvokeCalls[ex] = capInvokeInfo{verb: fe.Field, mask: verbMask}
		return ir.ResultOf(ir.TyUsize, nil), 0, true
	}

	return ir.TyInvalid, 0, false
}

func grantIdent(e Expr) string {
	for e != nil {
		switch x := e.(type) {
		case *ParenExpr:
			e = x.Inner
		case *UnaryExpr:
			if x.Op == "&" || x.Op == "&mut" || x.Op == "*" {
				e = x.Operand
			} else {
				return ""
			}
		case *IdentExpr:
			return x.Name
		default:
			return ""
		}
	}
	return ""
}

type capInvokeInfo struct {
	verb string
	mask ir.CapVerbMask
}

func (l *lowerer) synthesizeCapInterfaces() {
	if l.cf.CapIfaces == nil {
		return
	}
	l.mod.CapInterfaces = append(l.mod.CapInterfaces, l.cf.CapIfaces.ifaceOrder...)
	l.mod.CapBindings = append(l.mod.CapBindings, l.cf.CapIfaces.bindings...)
}

func (l *lowerer) lowerCapCall(fc *fnLowerCtx, ex *CallExpr, ty ir.Type) (ir.Expr, bool) {
	if bid, ok := l.cf.CapOpenerCalls[ex]; ok {
		return &ir.CapAcquire{BindingID: bid, Ty: ty}, true
	}
	if bid, ok := l.cf.CapDelegateCalls[ex]; ok {
		gExpr := l.lowerExpr(fc, ex.Args[0])
		if gExpr.Type().Kind == ir.TypeRef {
			gExpr = &ir.Unary{Op: "*", Operand: gExpr, Ty: *gExpr.Type().Elem}
		}
		return &ir.CapDelegate{Grant: gExpr, BindingID: bid, Ty: ty}, true
	}
	if inv, ok := l.cf.CapInvokeCalls[ex]; ok {
		fe := ex.Callee.(*FieldExpr)
		gExpr := l.lowerExpr(fc, fe.Target)
		if gExpr.Type().Kind == ir.TypeRef {
			gExpr = &ir.Unary{Op: "*", Operand: gExpr, Ty: *gExpr.Type().Elem}
		}
		args := l.operands(fc, ex.Pos, nil, ex.Args, nil)
		return &ir.CapInvoke{Grant: gExpr, Verb: inv.verb, VerbMask: inv.mask, Args: args, Ty: ty}, true
	}
	if l.cf.CapRevokeCalls[ex] {
		gExpr := l.lowerExpr(fc, ex.Args[0])
		if gExpr.Type().Kind == ir.TypeRef {
			gExpr = &ir.Unary{Op: "*", Operand: gExpr, Ty: *gExpr.Type().Elem}
		}
		fc.preStmts = append(fc.preStmts, &ir.CapRevoke{Pos: ex.Pos, Grant: gExpr})
		return &ir.ConstInt{Ty: ir.TyVoid, Val: 0}, true
	}
	if l.cf.CapClunkCalls[ex] {
		var gExpr ir.Expr
		if fe, ok := ex.Callee.(*FieldExpr); ok {
			gExpr = l.lowerExpr(fc, fe.Target)
		} else {
			gExpr = l.lowerExpr(fc, ex.Args[0])
		}
		if gExpr.Type().Kind == ir.TypeRef {
			gExpr = &ir.Unary{Op: "*", Operand: gExpr, Ty: *gExpr.Type().Elem}
		}
		fc.preStmts = append(fc.preStmts, &ir.CapClunk{Pos: ex.Pos, Grant: gExpr})
		return &ir.ConstInt{Ty: ir.TyVoid, Val: 0}, true
	}
	return nil, false
}
