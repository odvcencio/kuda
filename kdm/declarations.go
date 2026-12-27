package kdm

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// Only find declaration boundaries here. Type checking, monomorphization,
// match exhaustiveness and error propagation belong to the Kuda frontend.
func (p *parser) readKudaDecl() string {
	start, depth := p.pos, 0
	for !p.eof() {
		p.skipWSComments()
		if p.eof() {
			break
		}
		switch p.peek() {
		case '"', '\'':
			if _, err := p.readString(); err != nil {
				p.errAt(start, p.pos, err.Error(), "")
				return ""
			}
			continue
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				p.pos++
				return p.src[start:p.pos]
			}
		}
		p.pos++
	}
	p.errAt(start, p.pos, "unclosed Kuda declaration", "Close the declaration before the next component.")
	return ""
}

// A non-identifier key isolates local helpers when a child and parent use
// the same function name. The key never appears in rendered HTML.
func localModuleName(path string) string {
	return fmt.Sprintf("$local%x", sha256.Sum256([]byte(path)))[:18]
}

func compileDeclarations(file *File) []Diagnostic {
	src := []byte("pkg component\n" + strings.Join(file.KudaDecls, "\n") + "\n")
	alias := localModuleName(file.Filename)
	state := resolveState{kdCache: map[string]*KDModule{}}
	km, diags, err := state.loadKDModule(file.Filename, alias, src)
	if err != nil {
		if len(diags) == 0 {
			return []Diagnostic{{Code: "KD6009", Severity: "error", Pos: file.Span, Message: err.Error()}}
		}
		return diags
	}
	if file.KDModules == nil {
		file.KDModules = make(map[string]*KDModule)
	}
	file.KDModules[alias] = km
	// Check that local helpers lower to the same operations on the client.
	linker := newKDImportLinker(ir.NewModule("check"), file.KDModules)
	for _, fn := range km.Module.Funcs {
		if _, _, err := linker.ensureFunc(alias, fn.Name); err != nil {
			return []Diagnostic{{Code: "KD6009", Severity: "error", Pos: file.Span, Message: err.Error()}}
		}
	}
	return nil
}

func visibleKD(km *KDModule, fn *ir.Func, callee Expr) bool {
	if km.bound[callee] == fn.Name {
		return true
	}
	if fn.Pub {
		return true
	}
	id, ok := callee.(*IdentExpr)
	return ok && km.Alias == localModuleName(id.Span.File)
}

func (c *checkCtx) checkEvent(a Attr) {
	var args []Expr
	callee := a.ExprVal
	if call, ok := callee.(*CallExpr); ok {
		args = call.Args
		callee = call.Callee
	}
	id, ok := callee.(*IdentExpr)
	if !ok {
		c.add("KD6006", "error", a.Span, "event binding requires an island handler", "Use @click={handler} or @click={handler(value)}.")
		return
	}
	fn := c.fns[id.Name]
	if fn == nil {
		return
	} // the binding check diagnoses unknown names
	if len(args) != len(fn.Params) {
		c.add("KD6006", "error", a.Span, fmt.Sprintf("event handler %s expects %d arguments, got %d", fn.Name, len(fn.Params), len(args)), "Bind each typed parameter to a value.")
		return
	}
	for i, arg := range args {
		checkExprKDCaps(fn.Name, arg, c.compUses, c.file.KDModules, c.add, c.varTypes)
		want, got := fn.Params[i].TypeName, c.inferExprType(arg)
		if got == "" || !kdmTypesCompatible(want, got) {
			c.add("KD6006", "error", arg.ExprSpan(), fmt.Sprintf("event handler %s argument %d expects %s, got %s", fn.Name, i+1, want, got), "Pass a value of the declared type.")
		}
	}
}

// Hydration invokes a zero-argument export. Evaluate the bound arguments
// on each dispatch so reads see the current signals. Only the callee emits
// the fused patch frame.
func (c *mirLowerCtx) bindEvent(b EventBinding, mod *ir.Module) (*ir.Func, error) {
	name := b.call.Callee.(*IdentExpr).Name
	var target *ir.Func
	for _, fn := range mod.Funcs {
		if fn.Name == b.Handler {
			return nil, fmt.Errorf("event export %q already defined", b.Handler)
		}
		if fn.Name == name {
			target = fn
		}
	}
	if target == nil || len(target.Params) != len(b.call.Args) {
		return nil, fmt.Errorf("invalid event binding %q", name)
	}
	call := &ir.Call{FuncName: name, Ty: target.Ret}
	for i, a := range b.call.Args {
		call.Args = append(call.Args, coerceIRType(c.lowerExpr(a, 0), target.Params[i].Type))
		if c.err != nil {
			return nil, c.err
		}
	}
	var st ir.Stmt = &ir.Return{Val: call}
	if target.Ret.Kind == ir.TypeVoid {
		st = &ir.Eval{Expr: call}
	}
	return &ir.Func{Name: b.Handler, ExportName: b.Handler, Pub: true, Targets: ir.TargetWasm32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Uses:        target.Uses, Ret: target.Ret, Body: []ir.Stmt{st}}, nil
}

// The wasm emitter and MIRI both implement result field projection. Keep
// the exact field type until the caller requests a numeric conversion.
func fieldType(mod *ir.Module, ty ir.Type, field string) (ir.Type, uint32, bool) {
	if ty.Kind == ir.TypeResult {
		if field == "err" {
			if ty.ErrType != nil {
				return *ty.ErrType, 0, true
			}
			return ir.TyI32, 0, true
		}
		if field == "val" && ty.Elem != nil {
			return *ty.Elem, 0, true
		}
	}
	if ty.Kind == ir.TypeStruct {
		for _, sd := range mod.Structs {
			if sd.Name != ty.Name {
				continue
			}
			for _, f := range sd.Fields {
				if f.Name == field {
					return f.Type, f.Offset, true
				}
			}
		}
	}
	return ir.TyInvalid, 0, false
}

// Ask the ordinary frontend to infer and monomorphize a generic call from
// the component argument types. Never guess its mangled name. The typed
// probe has no runtime callers and never enters the island's linked graph.
func (c *checkCtx) specialize(km *KDModule, call *CallExpr, name string) (*ir.Func, error) {
	if !frontend.IsExportedName(name) && km.Alias != localModuleName(call.Span.File) {
		return nil, fmt.Errorf("generic function %s is private", name)
	}
	var params, names []string
	for i, a := range call.Args {
		ty := c.inferExprType(a)
		ty = strings.TrimPrefix(ty, km.Alias+".")
		valid := isIntTypeName(ty) || isFloatTypeName(ty) || ty == "bool" || ty == "str"
		for _, sd := range km.Module.Structs {
			if sd.Name == ty {
				valid = true
			}
		}
		if !valid && findEnum(km.Module, ty) == nil {
			return nil, fmt.Errorf("cannot infer argument %d of %s", i+1, name)
		}
		arg := fmt.Sprintf("a%d", i)
		names = append(names, arg)
		params = append(params, arg+": "+ty)
	}
	key := name + "(" + strings.Join(params, ", ") + ")"
	if target := km.instances[key]; target != "" {
		km.bound[call.Callee] = target
		return km.Funcs[target], nil
	}
	if len(km.instances) >= 256 {
		return nil, fmt.Errorf("generic instantiation limit exceeded for %s", name)
	}
	marker := fmt.Sprintf("kdm_infer_%x", sha256.Sum256([]byte(key)))[:24]
	extra := fmt.Sprintf("\nfunc %s(%s) { let result = %s(%s); }\n", marker, strings.Join(params, ", "), name, strings.Join(names, ", "))
	src := []byte(string(km.Source) + km.probes + extra)
	mod, ds, err := frontend.Compile(km.Path, src, frontend.WithPtrSize(4))
	if err != nil {
		return nil, fmt.Errorf("cannot specialize %s: %s", name, frontend.RenderDiagnostics(src, ds))
	}
	funcs := make(map[string]*ir.Func)
	var target string
	for _, fn := range mod.Funcs {
		funcs[fn.Name] = fn
		if fn.Name == marker && len(fn.Body) == 1 {
			if set, ok := fn.Body[0].(*ir.LocalSet); ok {
				if invoke, ok := set.Val.(*ir.Call); ok {
					target = invoke.FuncName
				}
			}
		}
	}
	if funcs[target] == nil {
		return nil, fmt.Errorf("missing specialization for %s", name)
	}
	if km.bound == nil {
		km.bound = map[Expr]string{}
		km.instances = map[string]string{}
	}
	km.bound[call.Callee] = target
	km.instances[key] = target
	km.probes += extra
	km.Module, km.Funcs = mod, funcs
	return funcs[target], nil
}

// Use the same pure helper evaluation as SSR when computing the initial
// integer state for the WASM globals, the state explorer and Lean.
func initialSignal(s *SignalDecl, env map[string]int64, modules map[string]*KDModule) (int64, error) {
	value, ok := evalConstInt(s.Init, env)
	if !ok && s.Init != nil {
		scope := &envFrame{vars: Props{}, kdModules: modules}
		for k, v := range env {
			scope.vars[k] = IntVal(v)
		}
		v := evalExpr(s.Init, scope)
		if scope.err != nil {
			return 0, scope.err
		}
		value = v.Int
		if v.Kind == ValBool && v.Bool {
			value = 1
		}
	}
	env[s.Name] = value
	return value, nil
}
