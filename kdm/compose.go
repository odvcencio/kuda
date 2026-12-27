package kdm

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/embedded"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

// CompileOptions configures filesystem import resolution for .kdm compilation.
type CompileOptions struct {
	BaseDir string
	RootDir string
}

// KDModule holds a compiled pure-Kuda .kd module imported by a .kdm component.
type KDModule struct {
	Alias     string
	Path      string
	Source    []byte
	Module    *ir.Module
	Funcs     map[string]*ir.Func
	PubFns    map[string]*ir.Func
	generics  map[string]bool
	bound     map[Expr]string
	instances map[string]string
	probes    string
}

func defaultImportAlias(path string, isModule bool) string {
	p := strings.TrimSpace(path)
	if isModule {
		if idx := strings.LastIndexByte(p, '.'); idx >= 0 && idx+1 < len(p) {
			return p[idx+1:]
		}
		return p
	}
	base := filepath.Base(filepath.FromSlash(p))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return base
}

// CompileFile reads and compiles a .kdm file from disk, resolving all imported
// .kd helper modules and child .kdm components relative to its directory.
func CompileFile(path string) (*Program, []Diagnostic, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("kdm: abs %s: %w", path, err)
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, nil, fmt.Errorf("kdm: read %s: %w", abs, err)
	}
	return CompileWithOptions(filepath.Base(abs), src, CompileOptions{
		BaseDir: filepath.Dir(abs),
	})
}

// CompileWithOptions parses, resolves imported .kd and child .kdm modules,
// checks safety/capabilities/props, scopes CSS, and fuses a .kdm unit into a
// zero-VDOM *Program. When BaseDir is empty, behaves identically to Compile.
func CompileWithOptions(filename string, src []byte, opts CompileOptions) (*Program, []Diagnostic, error) {
	if opts.BaseDir == "" && opts.RootDir == "" {
		return Compile(filename, src)
	}
	state := &resolveState{
		rootDir:   cleanAbsOrEmpty(opts.RootDir),
		kdCache:   make(map[string]*KDModule),
		kdmCache:  make(map[string]*File),
		inStack:   make(map[string]bool),
		mergedKDM: make(map[string]bool),
	}
	var startKey string
	if opts.BaseDir != "" && filename != "" {
		baseAbs, err := filepath.Abs(opts.BaseDir)
		if err == nil {
			cand := filepath.Clean(filepath.Join(baseAbs, filepath.FromSlash(filename)))
			if _, serr := os.Stat(cand); serr == nil {
				startKey = cand
			} else {
				startKey = filepath.Clean(filepath.Join(baseAbs, filepath.Base(filename)))
			}
		}
	}
	file, parseDiags := Parse(filename, src)
	var allDiags []Diagnostic
	allDiags = append(allDiags, parseDiags...)
	if startKey != "" {
		state.inStack[startKey] = true
		defer delete(state.inStack, startKey)
	}
	if !HasErrors(parseDiags) {
		resDiags := state.resolveFileImports(file, opts.BaseDir)
		allDiags = append(allDiags, resDiags...)
	}
	checkDiags := Check(file)
	allDiags = append(allDiags, checkDiags...)
	if HasErrors(allDiags) {
		return nil, allDiags, fmt.Errorf("kdm: %s failed with %d diagnostic(s):\n%s",
			filename, len(allDiags), RenderDiagnostics(allDiags))
	}
	prog := compileFile(file)
	return prog, allDiags, nil
}

type resolveState struct {
	rootDir   string
	kdCache   map[string]*KDModule
	kdmCache  map[string]*File
	inStack   map[string]bool
	mergedKDM map[string]bool
}

func cleanAbsOrEmpty(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if realP, rerr := filepath.EvalSymlinks(abs); rerr == nil {
		return filepath.Clean(realP)
	}
	return filepath.Clean(abs)
}

func (rs *resolveState) withinRoot(absPath string) (string, bool) {
	realPath := filepath.Clean(absPath)
	if rs.rootDir == "" {
		if rp, err := filepath.EvalSymlinks(realPath); err == nil {
			return filepath.Clean(rp), true
		}
		return realPath, true
	}
	rp, err := filepath.EvalSymlinks(realPath)
	if err != nil {
		return "", false
	}
	rp = filepath.Clean(rp)
	rel, err := filepath.Rel(rs.rootDir, rp)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rp, true
}

func (rs *resolveState) resolveFileImports(file *File, baseDir string) []Diagnostic {
	if file == nil || len(file.Imports) == 0 {
		return nil
	}
	if file.KDModules == nil {
		file.KDModules = make(map[string]*KDModule)
	}
	var diags []Diagnostic
	addErr := func(pos ir.Pos, msg, hint string) {
		diags = append(diags, Diagnostic{
			Code:     "KD6009",
			Severity: "error",
			Message:  msg,
			Hint:     hint,
			Pos:      pos,
		})
	}

	var importedComps []*ComponentDecl
	var importedStyles []*StyleBlock

	for _, imp := range file.Imports {
		resolvedPath, kind, stdSrc, err := rs.locateImport(baseDir, imp)
		if err != nil {
			addErr(imp.Span, fmt.Sprintf("cannot resolve import %q: %v", imp.Path, err), "Check that the imported .kd or .kdm file exists and stays within the project root.")
			continue
		}
		switch kind {
		case "kd":
			alias := imp.Alias
			if alias == "" {
				alias = defaultImportAlias(imp.Path, imp.IsModule)
			}
			km, kdiags, kerr := rs.loadKDModule(resolvedPath, alias, stdSrc)
			if kerr != nil {
				diags = append(diags, kdiags...)
				addErr(imp.Span, fmt.Sprintf("failed to compile imported .kd module %q: %v", imp.Path, kerr), "Fix compile errors in the imported .kd module.")
				continue
			}
			// Keep a per-alias view if the same file is imported under different aliases.
			cp := *km
			cp.Alias = alias
			file.KDModules[alias] = &cp

		case "kdm":
			if rs.inStack[resolvedPath] {
				addErr(imp.Span, fmt.Sprintf("cyclic .kdm import involving %q", imp.Path), "Break the cycle between parent and child .kdm components.")
				continue
			}
			child, cdiags, cerr := rs.loadKDMFile(resolvedPath)
			diags = append(diags, cdiags...)
			if cerr != nil {
				addErr(imp.Span, fmt.Sprintf("failed to load imported .kdm component %q: %v", imp.Path, cerr), "Fix parse/import errors in the child .kdm component.")
				continue
			}
			// Propagate child's .kd modules if any, without clobbering parent aliases.
			for k, v := range child.KDModules {
				if _, exists := file.KDModules[k]; !exists {
					file.KDModules[k] = v
				}
			}
			if rs.mergedKDM[resolvedPath] {
				continue
			}
			rs.mergedKDM[resolvedPath] = true
			for _, sb := range child.Styles {
				sbCopy := *sb
				importedStyles = append(importedStyles, &sbCopy)
			}
			childPubCount := 0
			var singlePub *ComponentDecl
			for _, cc := range child.Components {
				if cc.Pub {
					childPubCount++
					singlePub = cc
				}
			}
			for _, cc := range child.Components {
				clone := *cc
				clone.imported = true
				clone.sourcePkg = child.Package
				importedComps = append(importedComps, &clone)
			}
			// If caller explicitly aliased a single-pub component with an uppercase alias,
			// register an alias copy so `<MyAlias ... />` renders cleanly too.
			if imp.Alias != "" && IsComponentTag(imp.Alias) && childPubCount == 1 && singlePub != nil && imp.Alias != singlePub.Name {
				aliasClone := *singlePub
				aliasClone.Name = imp.Alias
				aliasClone.imported = true
				aliasClone.sourcePkg = child.Package
				importedComps = append(importedComps, &aliasClone)
			}
		}
	}

	// Keep the current file's own components FIRST so pickEntryComponent always
	// selects the route's own entry component rather than an imported child.
	if len(importedComps) > 0 {
		existing := make(map[string]bool, len(file.Components))
		for _, c := range file.Components {
			existing[c.Name] = true
		}
		for _, ic := range importedComps {
			if existing[ic.Name] {
				// Own declaration wins on re-import, or duplicate check triggers only for non-imported duplicates.
				continue
			}
			existing[ic.Name] = true
			file.Components = append(file.Components, ic)
		}
	}
	if len(importedStyles) > 0 {
		file.Styles = append(importedStyles, file.Styles...)
	}
	return diags
}

func (rs *resolveState) locateImport(baseDir string, imp ImportDecl) (resolved, kind string, stdSrc []byte, err error) {
	if strings.ContainsRune(imp.Path, 0) {
		return "", "", nil, fmt.Errorf("invalid NUL byte in import path")
	}
	if imp.IsModule {
		if embedded.IsImport(imp.Path) {
			raw, ok := embedded.Source(imp.Path)
			if !ok {
				return "", "", nil, fmt.Errorf("unknown embedded module %s", imp.Path)
			}
			return imp.Path, "kd", raw, nil
		}
		rel := strings.ReplaceAll(imp.Path, ".", string(filepath.Separator))
		var roots []string
		if baseDir != "" {
			roots = append(roots, baseDir)
		}
		if rs.rootDir != "" && rs.rootDir != baseDir {
			roots = append(roots, rs.rootDir)
		}
		for _, r := range roots {
			for _, ext := range []string{".kd", ".kdm"} {
				cand := filepath.Clean(filepath.Join(r, rel+ext))
				abs, aerr := filepath.Abs(cand)
				if aerr != nil {
					continue
				}
				if st, serr := os.Stat(abs); serr == nil && !st.IsDir() {
					realAbs, ok := rs.withinRoot(abs)
					if !ok {
						return "", "", nil, fmt.Errorf("import %s escapes project root %s via symlink", imp.Path, rs.rootDir)
					}
					return realAbs, strings.TrimPrefix(ext, "."), nil, nil
				}
			}
		}
		return "", "", nil, fmt.Errorf("module %s not found", imp.Path)
	}

	if filepath.IsAbs(imp.Path) {
		return "", "", nil, fmt.Errorf("absolute import paths are not allowed")
	}
	cand := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(imp.Path)))
	abs, err := filepath.Abs(cand)
	if err != nil {
		return "", "", nil, err
	}
	ext := strings.ToLower(filepath.Ext(abs))
	if ext != ".kd" && ext != ".kdm" {
		return "", "", nil, fmt.Errorf("unsupported import extension %q (expected .kd or .kdm)", ext)
	}
	if st, serr := os.Stat(abs); serr != nil || st.IsDir() {
		return "", "", nil, fmt.Errorf("file not found: %s", imp.Path)
	}
	realAbs, ok := rs.withinRoot(abs)
	if !ok {
		return "", "", nil, fmt.Errorf("import escapes project root %s", rs.rootDir)
	}
	return realAbs, strings.TrimPrefix(ext, "."), nil, nil
}

func (rs *resolveState) loadKDModule(resolvedPath, alias string, stdSrc []byte) (*KDModule, []Diagnostic, error) {
	if cached, ok := rs.kdCache[resolvedPath]; ok {
		return cached, nil, nil
	}
	src := stdSrc
	var err error
	if len(src) == 0 {
		src, err = os.ReadFile(resolvedPath)
		if err != nil {
			return nil, nil, err
		}
	}
	mod, fdiags, err := frontend.Compile(resolvedPath, src, frontend.WithPtrSize(4))
	if err != nil {
		var out []Diagnostic
		for _, d := range fdiags {
			sev := "warning"
			if strings.EqualFold(string(d.Severity), "error") {
				sev = "error"
			}
			out = append(out, Diagnostic{
				Code:     d.Code,
				Severity: sev,
				Message:  d.Message,
				Hint:     d.Hint,
				Pos:      ir.Pos{File: resolvedPath, Line: d.Line, Col: d.Col},
			})
		}
		return nil, out, err
	}
	funcs := make(map[string]*ir.Func, len(mod.Funcs))
	pubFns := make(map[string]*ir.Func)
	for _, fn := range mod.Funcs {
		funcs[fn.Name] = fn
		if fn.Pub {
			pubFns[fn.Name] = fn
		}
	}
	km := &KDModule{
		Alias:  alias,
		Path:   resolvedPath,
		Source: src,
		Module: mod,
		Funcs:  funcs,
		PubFns: pubFns,
	}
	if strings.Contains(string(src), "<") {
		if ast, _, err := frontend.Parse(resolvedPath, src); err == nil {
			for _, fn := range ast.Funcs {
				if len(fn.TypeParams) > 0 {
					if km.generics == nil {
						km.generics = map[string]bool{}
					}
					km.generics[fn.Name] = true
				}
			}
		}
	}
	rs.kdCache[resolvedPath] = km
	return km, nil, nil
}

func (rs *resolveState) loadKDMFile(absPath string) (*File, []Diagnostic, error) {
	if cached, ok := rs.kdmCache[absPath]; ok {
		return cached, nil, nil
	}
	src, err := os.ReadFile(absPath)
	if err != nil {
		return nil, nil, err
	}
	rs.inStack[absPath] = true
	defer delete(rs.inStack, absPath)

	relName := filepath.Base(absPath)
	if rs.rootDir != "" {
		if rel, rerr := filepath.Rel(rs.rootDir, absPath); rerr == nil {
			relName = filepath.ToSlash(rel)
		}
	}
	child, pdiags := Parse(relName, src)
	var all []Diagnostic
	all = append(all, pdiags...)
	if HasErrors(pdiags) {
		return nil, all, fmt.Errorf("parse error in %s", relName)
	}
	rdiags := rs.resolveFileImports(child, filepath.Dir(absPath))
	all = append(all, rdiags...)
	if HasErrors(rdiags) {
		return nil, all, fmt.Errorf("import error in %s", relName)
	}
	rs.kdmCache[absPath] = child
	return child, all, nil
}

// lookupKDModuleAlias resolves the receiver of `alias.fnName` against kdModules.
// It returns matched=true whenever `alias` names an imported KDModule, even if
// the requested function does not exist (so checkers and lowerers fail closed).
func lookupKDModuleAlias(kdModules map[string]*KDModule, e Expr) (*KDModule, *ir.Func, bool) {
	if len(kdModules) == 0 {
		return nil, nil, false
	}
	if id, ok := e.(*IdentExpr); ok {
		if km := kdModules[localModuleName(id.Span.File)]; km != nil {
			if name := km.bound[e]; name != "" {
				return km, km.Funcs[name], true
			}
			if fn := km.Funcs[id.Name]; fn != nil || km.generics[id.Name] {
				return km, fn, true
			}
		}
	}
	me, ok := e.(*MemberExpr)
	if !ok {
		return nil, nil, false
	}
	id, ok := me.Base.(*IdentExpr)
	if !ok {
		return nil, nil, false
	}
	km, ok := kdModules[id.Name]
	if !ok || km == nil {
		return nil, nil, false
	}
	if name := km.bound[e]; name != "" {
		return km, km.Funcs[name], true
	}
	return km, km.Funcs[me.Field], true
}

// lookupKDCall resolves `alias.fnName` against kdModules, returning ok=true only
// when both the module alias and target function exist.
func lookupKDCall(kdModules map[string]*KDModule, e Expr) (*KDModule, *ir.Func, bool) {
	km, fn, matched := lookupKDModuleAlias(kdModules, e)
	return km, fn, matched && fn != nil
}

// evalKDCall executes an imported pure-Kuda .kd function via the MIRI interpreter,
// falling back to a minimal step-bounded pure-MIR evaluator for enum/tag expressions
// (ir.MakeEnum / ir.TagOf) not yet modeled in verify.EvalMIRI.
func evalKDCall(kdModules map[string]*KDModule, callee Expr, args []Value) (Value, bool) {
	km, fn, ok := lookupKDCall(kdModules, callee)
	if !ok || fn == nil || !visibleKD(km, fn, callee) || len(args) != len(fn.Params) {
		return NullVal(), false
	}
	if needsProjection(fn) {
		return evalProjected(km, fn, args)
	}
	margs := make([]verify.MiriValue, len(args))
	for i, a := range args {
		margs[i] = valueToMiri(a, fn.Params[i].Type)
	}
	res, err := verify.EvalMIRI(km.Module, fn.Name, margs, verify.MiriConfig{MaxSteps: 100000})
	if err == nil && res != nil && len(res.Violations) == 0 {
		return miriToValue(res.Value, fn.Ret), true
	}
	if res != nil && len(res.Violations) > 0 {
		onlyUnsupported := true
		for _, v := range res.Violations {
			if !strings.Contains(v.Message, "unsupported MIR expression") {
				onlyUnsupported = false
				break
			}
		}
		if onlyUnsupported {
			return evalKDMIRFunc(km, fn, args)
		}
	}
	return NullVal(), false
}

func evalKDMIRFunc(km *KDModule, fn *ir.Func, args []Value) (Value, bool) {
	steps := 0
	const maxSteps = 100000
	globals := make(map[int]int64, len(km.Module.Globals))
	for _, g := range km.Module.Globals {
		globals[g.ID] = int64(g.InitU64)
	}
	var callFn func(f *ir.Func, fargs []int64, depth int) (int64, bool, bool)
	var evalExpr func(f *ir.Func, e ir.Expr, locals map[int]int64, depth int) (int64, bool)
	var execStmts func(f *ir.Func, ss []ir.Stmt, locals map[int]int64, depth int) (int64, bool, bool)

	evalExpr = func(f *ir.Func, e ir.Expr, locals map[int]int64, depth int) (int64, bool) {
		if e == nil || depth > 32 {
			return 0, false
		}
		steps++
		if steps > maxSteps {
			return 0, false
		}
		switch x := e.(type) {
		case *ir.ConstInt:
			return int64(x.Val), true
		case *ir.ConstBool:
			if x.Val {
				return 1, true
			}
			return 0, true
		case *ir.ConstNull:
			return 0, true
		case *ir.MakeEnum:
			return x.Tag, true
		case *ir.TagOf:
			return evalExpr(f, x.Val, locals, depth)
		case *ir.LocalGet:
			return locals[x.LocalID], true
		case *ir.GlobalGet:
			return globals[x.GlobalID], true
		case *ir.Cast:
			return evalExpr(f, x.Src, locals, depth)
		case *ir.Unary:
			v, ok := evalExpr(f, x.Operand, locals, depth)
			if !ok {
				return 0, false
			}
			switch x.Op {
			case "-":
				return -v, true
			case "~":
				return ^v, true
			case "!":
				if v == 0 {
					return 1, true
				}
				return 0, true
			}
			return 0, false
		case *ir.Binary:
			if x.Op == "&&" {
				l, ok := evalExpr(f, x.Left, locals, depth)
				if !ok || l == 0 {
					return 0, ok
				}
				r, ok := evalExpr(f, x.Right, locals, depth)
				if !ok || r == 0 {
					return 0, ok
				}
				return 1, true
			}
			if x.Op == "||" {
				l, ok := evalExpr(f, x.Left, locals, depth)
				if !ok {
					return 0, false
				}
				if l != 0 {
					return 1, true
				}
				r, ok := evalExpr(f, x.Right, locals, depth)
				if !ok || r == 0 {
					return 0, ok
				}
				return 1, true
			}
			l, ok1 := evalExpr(f, x.Left, locals, depth)
			r, ok2 := evalExpr(f, x.Right, locals, depth)
			if !ok1 || !ok2 {
				return 0, false
			}
			switch x.Op {
			case "+":
				return l + r, true
			case "-":
				return l - r, true
			case "*":
				return l * r, true
			case "/":
				if r == 0 {
					return 0, false
				}
				return l / r, true
			case "%":
				if r == 0 {
					return 0, false
				}
				return l % r, true
			case "&":
				return l & r, true
			case "|":
				return l | r, true
			case "^":
				return l ^ r, true
			case "<<":
				return l << uint(r&63), true
			case ">>":
				return l >> uint(r&63), true
			case "==":
				return b2i(l == r), true
			case "!=":
				return b2i(l != r), true
			case "<":
				return b2i(l < r), true
			case "<=":
				return b2i(l <= r), true
			case ">":
				return b2i(l > r), true
			case ">=":
				return b2i(l >= r), true
			}
			return 0, false
		case *ir.Call:
			if x.IsExtern {
				return 0, false
			}
			callee, ok := km.Funcs[x.FuncName]
			if !ok || callee == nil {
				return 0, false
			}
			cargs := make([]int64, len(x.Args))
			for i, a := range x.Args {
				v, ok := evalExpr(f, a, locals, depth+1)
				if !ok {
					return 0, false
				}
				cargs[i] = v
			}
			rv, _, ok := callFn(callee, cargs, depth+1)
			return rv, ok
		}
		return 0, false
	}

	execStmts = func(f *ir.Func, ss []ir.Stmt, locals map[int]int64, depth int) (int64, bool, bool) {
		for _, s := range ss {
			steps++
			if steps > maxSteps {
				return 0, false, false
			}
			switch x := s.(type) {
			case *ir.LocalSet:
				v, ok := evalExpr(f, x.Val, locals, depth)
				if !ok {
					return 0, false, false
				}
				locals[x.LocalID] = v
			case *ir.GlobalSet:
				v, ok := evalExpr(f, x.Val, locals, depth)
				if !ok {
					return 0, false, false
				}
				globals[x.GlobalID] = v
			case *ir.If:
				cond, ok := evalExpr(f, x.Cond, locals, depth)
				if !ok {
					return 0, false, false
				}
				branch := x.Else
				if cond != 0 {
					branch = x.Then
				}
				rv, ret, ok := execStmts(f, branch, locals, depth)
				if !ok || ret {
					return rv, ret, ok
				}
			case *ir.Switch:
				sc, ok := evalExpr(f, x.Scrutinee, locals, depth)
				if !ok {
					return 0, false, false
				}
				matched := false
				for _, cs := range x.Cases {
					for _, tv := range cs.TagValues {
						if sc == tv {
							matched = true
							rv, ret, ok := execStmts(f, cs.Body, locals, depth)
							if !ok || ret {
								return rv, ret, ok
							}
							break
						}
					}
					if matched {
						break
					}
				}
				if !matched && len(x.Default) > 0 {
					rv, ret, ok := execStmts(f, x.Default, locals, depth)
					if !ok || ret {
						return rv, ret, ok
					}
				}
			case *ir.While:
				for {
					cond, ok := evalExpr(f, x.Cond, locals, depth)
					if !ok {
						return 0, false, false
					}
					if cond == 0 {
						break
					}
					rv, ret, ok := execStmts(f, x.Body, locals, depth)
					if !ok || ret {
						return rv, ret, ok
					}
				}
			case *ir.ForRange:
				st, ok1 := evalExpr(f, x.Start, locals, depth)
				en, ok2 := evalExpr(f, x.End, locals, depth)
				if !ok1 || !ok2 {
					return 0, false, false
				}
				if x.Inclusive {
					en++
				}
				for i := st; i < en; i++ {
					locals[x.ItemID] = i
					rv, ret, ok := execStmts(f, x.Body, locals, depth)
					if !ok || ret {
						return rv, ret, ok
					}
				}
			case *ir.Eval:
				if _, ok := evalExpr(f, x.Expr, locals, depth); !ok {
					return 0, false, false
				}
			case *ir.Return:
				if x.Val == nil {
					return 0, true, true
				}
				rv, ok := evalExpr(f, x.Val, locals, depth)
				return rv, true, ok
			}
		}
		return 0, false, true
	}

	callFn = func(f *ir.Func, fargs []int64, depth int) (int64, bool, bool) {
		if depth > 32 {
			return 0, false, false
		}
		locals := make(map[int]int64, len(f.Params)+len(f.Locals))
		for i, p := range f.Params {
			if i < len(fargs) {
				locals[p.ID] = fargs[i]
			}
		}
		return execStmts(f, f.Body, locals, depth)
	}

	initArgs := make([]int64, len(args))
	for i, a := range args {
		if a.Kind == ValBool {
			if a.Bool {
				initArgs[i] = 1
			}
		} else {
			initArgs[i] = a.Int
		}
	}
	rv, _, ok := callFn(fn, initArgs, 0)
	if !ok {
		return NullVal(), false
	}
	if fn.Ret.Kind == ir.TypeBool {
		return BoolVal(rv != 0), true
	}
	return IntVal(rv), true
}

func valueToMiri(v Value, ty ir.Type) verify.MiriValue {
	switch ty.Kind {
	case ir.TypeBool:
		return verify.MiriValue{Kind: verify.MiriBool, Bool: valueTruthy(v)}
	case ir.TypeF32, ir.TypeF64:
		return verify.MiriValue{Kind: verify.MiriFloat, Float: toFloat(v)}
	case ir.TypeStr:
		return verify.MiriValue{Kind: verify.MiriStr, Str: valueToString(v)}
	case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize, ir.TypeU16LE, ir.TypeU32LE, ir.TypeU64LE, ir.TypeU16BE, ir.TypeU32BE, ir.TypeU64BE:
		switch v.Kind {
		case ValBool:
			if v.Bool {
				return verify.MiriValue{Kind: verify.MiriUint, Uint: 1}
			}
			return verify.MiriValue{Kind: verify.MiriUint, Uint: 0}
		case ValFloat:
			return verify.MiriValue{Kind: verify.MiriUint, Uint: uint64(v.Float)}
		default:
			return verify.MiriValue{Kind: verify.MiriUint, Uint: uint64(v.Int)}
		}
	default:
		switch v.Kind {
		case ValBool:
			if v.Bool {
				return verify.MiriValue{Kind: verify.MiriInt, Int: 1}
			}
			return verify.MiriValue{Kind: verify.MiriInt, Int: 0}
		case ValFloat:
			return verify.MiriValue{Kind: verify.MiriInt, Int: int64(v.Float)}
		default:
			return verify.MiriValue{Kind: verify.MiriInt, Int: v.Int}
		}
	}
}

func miriToValue(v verify.MiriValue, ret ir.Type) Value {
	switch v.Kind {
	case verify.MiriBool:
		return BoolVal(v.Bool)
	case verify.MiriUint:
		if ret.Kind == ir.TypeBool {
			return BoolVal(v.Uint != 0)
		}
		return IntVal(int64(v.Uint))
	case verify.MiriInt:
		if ret.Kind == ir.TypeBool {
			return BoolVal(v.Int != 0)
		}
		return IntVal(v.Int)
	case verify.MiriFloat:
		return FloatVal(v.Float)
	case verify.MiriStr:
		return StrVal(v.Str)
	default:
		return NullVal()
	}
}

// kdImportLinker transitively links called .kd functions (and their globals)
// into a single freestanding WASM32 island ir.Module.
type kdImportLinker struct {
	islandMod  *ir.Module
	kdModules  map[string]*KDModule
	funcMap    map[string]string // "<alias>.<fn>" -> mangled name in islandMod
	globalMap  map[string]int    // "<alias>.<globalID>" -> global ID in islandMod
	inProgress map[string]bool
}

func newKDImportLinker(islandMod *ir.Module, kdModules map[string]*KDModule) *kdImportLinker {
	return &kdImportLinker{
		islandMod:  islandMod,
		kdModules:  kdModules,
		funcMap:    make(map[string]string),
		globalMap:  make(map[string]int),
		inProgress: make(map[string]bool),
	}
}

func (l *kdImportLinker) ensureFunc(alias, fnName string) (string, *ir.Func, error) {
	key := alias + "." + fnName
	km, ok := l.kdModules[alias]
	if !ok || km == nil {
		return "", nil, fmt.Errorf("unknown .kd module %q", alias)
	}
	srcFn, ok := km.Funcs[fnName]
	if !ok || srcFn == nil {
		return "", nil, fmt.Errorf("unknown function %s.%s", alias, fnName)
	}
	if mangled, done := l.funcMap[key]; done {
		return mangled, srcFn, nil
	}
	mangled := "__kdmod_" + sanitizeProofIdent(alias) + "_" + sanitizeProofIdent(fnName)
	l.funcMap[key] = mangled
	if l.inProgress[key] {
		return mangled, srcFn, nil
	}
	l.inProgress[key] = true
	defer delete(l.inProgress, key)

	// Ensure imported module struct/enum definitions exist in islandMod (deduped by name).
	if km.Module != nil {
		if len(km.Module.Structs) > 0 {
			seenS := make(map[string]bool, len(l.islandMod.Structs))
			for _, sd := range l.islandMod.Structs {
				seenS[sd.Name] = true
			}
			for _, sd := range km.Module.Structs {
				if !seenS[sd.Name] {
					seenS[sd.Name] = true
					l.islandMod.Structs = append(l.islandMod.Structs, sd)
				}
			}
		}
		if len(km.Module.Enums) > 0 {
			seenE := make(map[string]bool, len(l.islandMod.Enums))
			for _, ed := range l.islandMod.Enums {
				seenE[ed.Name] = true
			}
			for _, ed := range km.Module.Enums {
				if !seenE[ed.Name] {
					seenE[ed.Name] = true
					l.islandMod.Enums = append(l.islandMod.Enums, ed)
				}
			}
		}
	}

	// Collect and remap globals referenced by this function.
	fnByName := km.Funcs
	gRemap := make(map[int]int)
	var remapStmt func(s ir.Stmt) (ir.Stmt, error)
	var remapExpr func(e ir.Expr) (ir.Expr, error)

	ensureGlobal := func(gid int) int {
		if ng, ok := gRemap[gid]; ok {
			return ng
		}
		gkey := fmt.Sprintf("%s.%d", alias, gid)
		if ng, ok := l.globalMap[gkey]; ok {
			gRemap[gid] = ng
			return ng
		}
		for _, g := range km.Module.Globals {
			if g.ID == gid {
				ng := len(l.islandMod.Globals)
				gc := *g
				gc.ID = ng
				gc.Name = "__kdmod_" + sanitizeProofIdent(alias) + "_" + sanitizeProofIdent(g.Name)
				gc.Targets = ir.TargetWasm32
				l.islandMod.Globals = append(l.islandMod.Globals, &gc)
				l.globalMap[gkey] = ng
				gRemap[gid] = ng
				return ng
			}
		}
		return gid
	}

	remapExprs := func(es []ir.Expr) ([]ir.Expr, error) {
		if len(es) == 0 {
			return nil, nil
		}
		out := make([]ir.Expr, len(es))
		for i, a := range es {
			ra, err := remapExpr(a)
			if err != nil {
				return nil, err
			}
			out[i] = ra
		}
		return out, nil
	}

	remapExpr = func(e ir.Expr) (ir.Expr, error) {
		if e == nil {
			return nil, nil
		}
		switch x := e.(type) {
		case *ir.ConstInt, *ir.ConstFloat, *ir.ConstBool, *ir.ConstNull, *ir.LocalGet:
			return x, nil
		case *ir.ConstStr:
			cp := *x
			cp.DataOff = 0
			return &cp, nil
		case *ir.ConstBytes:
			cp := *x
			cp.DataOff = 0
			return &cp, nil
		case *ir.GlobalGet:
			cp := *x
			cp.GlobalID = ensureGlobal(x.GlobalID)
			return &cp, nil
		case *ir.Unary:
			op, err := remapExpr(x.Operand)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Operand = op
			return &cp, nil
		case *ir.Binary:
			left, err := remapExpr(x.Left)
			if err != nil {
				return nil, err
			}
			right, err := remapExpr(x.Right)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Left = left
			cp.Right = right
			return &cp, nil
		case *ir.Cast:
			src, err := remapExpr(x.Src)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Src = src
			return &cp, nil
		case *ir.Call:
			if x.IsExtern {
				return nil, fmt.Errorf("imported function %s.%s calls extern %q (not supported inside pure WASM32 island)", alias, fnName, x.FuncName)
			}
			args, err := remapExprs(x.Args)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Args = args
			if _, exists := fnByName[x.FuncName]; exists {
				cm, _, err := l.ensureFunc(alias, x.FuncName)
				if err != nil {
					return nil, err
				}
				cp.FuncName = cm
			}
			return &cp, nil
		case *ir.FieldGet:
			base, err := remapExpr(x.Base)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Base = base
			return &cp, nil
		case *ir.IndexGet:
			base, err := remapExpr(x.Base)
			if err != nil {
				return nil, err
			}
			idx, err := remapExpr(x.Index)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Base = base
			cp.Index = idx
			return &cp, nil
		case *ir.StructLit:
			fields := make([]ir.StructLitField, len(x.Fields))
			for i, f := range x.Fields {
				rv, err := remapExpr(f.Val)
				if err != nil {
					return nil, err
				}
				fields[i] = ir.StructLitField{Name: f.Name, Val: rv}
			}
			cp := *x
			cp.Fields = fields
			return &cp, nil
		case *ir.ArrayLit:
			elems, err := remapExprs(x.Elems)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Elems = elems
			return &cp, nil
		case *ir.TagOf:
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Val = v
			return &cp, nil
		case *ir.MakeEnum:
			args, err := remapExprs(x.Payload)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Payload = args
			return &cp, nil
		case *ir.MemLoad:
			addr, err := remapExpr(x.Addr)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Addr = addr
			return &cp, nil
		case *ir.MemEq:
			a, err := remapExpr(x.A)
			if err != nil {
				return nil, err
			}
			b, err := remapExpr(x.B)
			if err != nil {
				return nil, err
			}
			ln, err := remapExpr(x.Len)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.A = a
			cp.B = b
			cp.Len = ln
			return &cp, nil
		case *ir.SliceMake:
			ptr, err := remapExpr(x.Ptr)
			if err != nil {
				return nil, err
			}
			ln, err := remapExpr(x.Len)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Ptr = ptr
			cp.Len = ln
			return &cp, nil
		case *ir.SlicePtr:
			sl, err := remapExpr(x.Slice)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Slice = sl
			return &cp, nil
		case *ir.SliceLen:
			sl, err := remapExpr(x.Slice)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Slice = sl
			return &cp, nil
		case *ir.SliceSub:
			sl, err := remapExpr(x.Slice)
			if err != nil {
				return nil, err
			}
			st, err := remapExpr(x.Start)
			if err != nil {
				return nil, err
			}
			en, err := remapExpr(x.End)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Slice = sl
			cp.Start = st
			cp.End = en
			return &cp, nil
		case *ir.SimdOp:
			args, err := remapExprs(x.Args)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Args = args
			return &cp, nil
		case *ir.MathUnary:
			arg, err := remapExpr(x.Arg)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Arg = arg
			return &cp, nil
		case *ir.MathBinary:
			a, err := remapExpr(x.A)
			if err != nil {
				return nil, err
			}
			b, err := remapExpr(x.B)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.A = a
			cp.B = b
			return &cp, nil
		case *ir.ChanMake:
			c, err := remapExpr(x.Cap)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Cap = c
			return &cp, nil
		case *ir.RecvExpr:
			ch, err := remapExpr(x.Channel)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Channel = ch
			return &cp, nil
		case *ir.TryExpr:
			if x.Operand.Type().Kind == ir.TypeResult && srcFn.Ret.Kind != ir.TypeResult {
				return nil, fmt.Errorf("%s propagates an error with ? but does not return !T", fnName)
			}
			op, err := remapExpr(x.Operand)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Operand = op
			return &cp, nil
		case *ir.HostGetProp:
			obj, err := remapExpr(x.Obj)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Obj = obj
			return &cp, nil
		case *ir.HostGetIndex:
			obj, err := remapExpr(x.Obj)
			if err != nil {
				return nil, err
			}
			idx, err := remapExpr(x.Index)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Obj = obj
			cp.Index = idx
			return &cp, nil
		case *ir.HostCallMethod:
			obj, err := remapExpr(x.Obj)
			if err != nil {
				return nil, err
			}
			args, err := remapExprs(x.Args)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Obj = obj
			cp.Args = args
			return &cp, nil
		case *ir.HostCallValue:
			callee, err := remapExpr(x.Callee)
			if err != nil {
				return nil, err
			}
			args, err := remapExprs(x.Args)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Callee = callee
			cp.Args = args
			return &cp, nil
		case *ir.JSIntrinsic:
			args, err := remapExprs(x.Args)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Args = args
			return &cp, nil
		default:
			return nil, fmt.Errorf("imported function %s.%s contains unsupported MIR expression %T", alias, fnName, e)
		}
	}

	remapList := func(ss []ir.Stmt) ([]ir.Stmt, error) {
		out := make([]ir.Stmt, 0, len(ss))
		for _, s := range ss {
			rs, err := remapStmt(s)
			if err != nil {
				return nil, err
			}
			out = append(out, rs)
		}
		return out, nil
	}

	remapStmt = func(s ir.Stmt) (ir.Stmt, error) {
		switch x := s.(type) {
		case *ir.LocalSet:
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Val = v
			return &cp, nil
		case *ir.GlobalSet:
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.GlobalID = ensureGlobal(x.GlobalID)
			cp.Val = v
			return &cp, nil
		case *ir.FieldSet:
			base, err := remapExpr(x.Base)
			if err != nil {
				return nil, err
			}
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Base = base
			cp.Val = v
			return &cp, nil
		case *ir.IndexSet:
			base, err := remapExpr(x.Base)
			if err != nil {
				return nil, err
			}
			idx, err := remapExpr(x.Index)
			if err != nil {
				return nil, err
			}
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Base = base
			cp.Index = idx
			cp.Val = v
			return &cp, nil
		case *ir.MemStore:
			addr, err := remapExpr(x.Addr)
			if err != nil {
				return nil, err
			}
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Addr = addr
			cp.Val = v
			return &cp, nil
		case *ir.MemCopy:
			dst, err := remapExpr(x.Dst)
			if err != nil {
				return nil, err
			}
			src, err := remapExpr(x.Src)
			if err != nil {
				return nil, err
			}
			ln, err := remapExpr(x.Len)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Dst = dst
			cp.Src = src
			cp.Len = ln
			return &cp, nil
		case *ir.MemZero:
			dst, err := remapExpr(x.Dst)
			if err != nil {
				return nil, err
			}
			ln, err := remapExpr(x.Len)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Dst = dst
			cp.Len = ln
			return &cp, nil
		case *ir.HostSetProp:
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Val = v
			return &cp, nil
		case *ir.HostSetIndex:
			idx, err := remapExpr(x.Index)
			if err != nil {
				return nil, err
			}
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Index = idx
			cp.Val = v
			return &cp, nil
		case *ir.If:
			cond, err := remapExpr(x.Cond)
			if err != nil {
				return nil, err
			}
			th, err := remapList(x.Then)
			if err != nil {
				return nil, err
			}
			el, err := remapList(x.Else)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Cond = cond
			cp.Then = th
			cp.Else = el
			return &cp, nil
		case *ir.While:
			cond, err := remapExpr(x.Cond)
			if err != nil {
				return nil, err
			}
			body, err := remapList(x.Body)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Cond = cond
			cp.Body = body
			return &cp, nil
		case *ir.ForRange:
			st, err := remapExpr(x.Start)
			if err != nil {
				return nil, err
			}
			en, err := remapExpr(x.End)
			if err != nil {
				return nil, err
			}
			body, err := remapList(x.Body)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Start = st
			cp.End = en
			cp.Body = body
			return &cp, nil
		case *ir.Switch:
			tag, err := remapExpr(x.Scrutinee)
			if err != nil {
				return nil, err
			}
			cases := make([]ir.SwitchCase, len(x.Cases))
			for i, sc := range x.Cases {
				body, err := remapList(sc.Body)
				if err != nil {
					return nil, err
				}
				cases[i] = ir.SwitchCase{TagValues: sc.TagValues, Body: body}
			}
			def, err := remapList(x.Default)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Scrutinee = tag
			cp.Cases = cases
			cp.Default = def
			return &cp, nil
		case *ir.Break, *ir.Continue:
			return x, nil
		case *ir.Return:
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Val = v
			return &cp, nil
		case *ir.Fail:
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Val = v
			return &cp, nil
		case *ir.Defer:
			body, err := remapList(x.Body)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Body = body
			return &cp, nil
		case *ir.ArenaBlock:
			capExpr, err := remapExpr(x.Capacity)
			if err != nil {
				return nil, err
			}
			body, err := remapList(x.Body)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Capacity = capExpr
			cp.Body = body
			return &cp, nil
		case *ir.RforkBlock:
			flags, err := remapExpr(x.Flags)
			if err != nil {
				return nil, err
			}
			body, err := remapList(x.Body)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Flags = flags
			cp.Body = body
			return &cp, nil
		case *ir.MountStmt:
			src, err := remapExpr(x.Source)
			if err != nil {
				return nil, err
			}
			tgt, err := remapExpr(x.Target)
			if err != nil {
				return nil, err
			}
			fl, err := remapExpr(x.Flags)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Source = src
			cp.Target = tgt
			cp.Flags = fl
			return &cp, nil
		case *ir.BindStmt:
			src, err := remapExpr(x.Source)
			if err != nil {
				return nil, err
			}
			tgt, err := remapExpr(x.Target)
			if err != nil {
				return nil, err
			}
			fl, err := remapExpr(x.Flags)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Source = src
			cp.Target = tgt
			cp.Flags = fl
			return &cp, nil
		case *ir.ParBlock:
			branches := make([][]ir.Stmt, len(x.Branches))
			for i, br := range x.Branches {
				rb, err := remapList(br)
				if err != nil {
					return nil, err
				}
				branches[i] = rb
			}
			cp := *x
			cp.Branches = branches
			return &cp, nil
		case *ir.AltBlock:
			arms := make([]ir.AltArm, len(x.Arms))
			for i, a := range x.Arms {
				ch, err := remapExpr(a.Channel)
				if err != nil {
					return nil, err
				}
				sv, err := remapExpr(a.SendVal)
				if err != nil {
					return nil, err
				}
				body, err := remapList(a.Body)
				if err != nil {
					return nil, err
				}
				ac := a
				ac.Channel = ch
				ac.SendVal = sv
				ac.Body = body
				arms[i] = ac
			}
			cp := *x
			cp.Arms = arms
			return &cp, nil
		case *ir.SendStmt:
			ch, err := remapExpr(x.Channel)
			if err != nil {
				return nil, err
			}
			v, err := remapExpr(x.Val)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Channel = ch
			cp.Val = v
			return &cp, nil
		case *ir.Eval:
			v, err := remapExpr(x.Expr)
			if err != nil {
				return nil, err
			}
			cp := *x
			cp.Expr = v
			return &cp, nil
		default:
			return nil, fmt.Errorf("imported function %s.%s contains unsupported MIR statement %T", alias, fnName, s)
		}
	}

	body, err := remapList(srcFn.Body)
	if err != nil {
		return "", nil, err
	}
	clone := &ir.Func{
		Name:        mangled,
		Targets:     ir.TargetWasm32,
		Params:      append([]ir.Local(nil), srcFn.Params...),
		Locals:      append([]ir.Local(nil), srcFn.Locals...),
		Ret:         srcFn.Ret,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body:        body,
	}
	l.islandMod.Funcs = append(l.islandMod.Funcs, clone)
	return mangled, srcFn, nil
}

func irTypeToKDMType(ty ir.Type) string {
	switch ty.Kind {
	case ir.TypeBool:
		return "bool"
	case ir.TypeF32:
		return "f32"
	case ir.TypeF64:
		return "f64"
	case ir.TypeStr:
		return "str"
	case ir.TypeStruct, ir.TypeEnum:
		return ty.Name
	case ir.TypeResult:
		if ty.Elem != nil {
			return "!" + irTypeToKDMType(*ty.Elem)
		}
		return "!"
	case ir.TypeVoid:
		return "void"
	case ir.TypeI8, ir.TypeI16, ir.TypeI32, ir.TypeI64, ir.TypeIsize:
		return "i64"
	case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize:
		return "u64"
	default:
		return "any"
	}
}

func isIntTypeName(t string) bool {
	switch t {
	case "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize", "Duration", "Money", "Bytes":
		return true
	}
	return false
}

func isFloatTypeName(t string) bool {
	return t == "f32" || t == "f64"
}

func kdmTypesCompatible(want, got string) bool {
	if want == "" || got == "" || want == "any" || got == "any" {
		return true
	}
	if want == got {
		return true
	}
	if isIntTypeName(want) && isIntTypeName(got) {
		return true
	}
	if isFloatTypeName(want) && isFloatTypeName(got) {
		return true
	}
	return false
}

func (c *checkCtx) inferExprType(e Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *IntLitExpr:
		return "i64"
	case *FloatLitExpr:
		return "f64"
	case *StrLitExpr:
		return "str"
	case *BoolLitExpr:
		return "bool"
	case *ParenExpr:
		return c.inferExprType(x.Inner)
	case *IdentExpr:
		if t, ok := c.varTypes[x.Name]; ok {
			return t
		}
		return ""
	case *UnaryExpr:
		if x.Op == "?" {
			return strings.TrimPrefix(c.inferExprType(x.Operand), "!")
		}
		if x.Op == "!" {
			return "bool"
		}
		return c.inferExprType(x.Operand)
	case *BinaryExpr:
		switch x.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return "bool"
		case "+":
			lt := c.inferExprType(x.Left)
			rt := c.inferExprType(x.Right)
			if lt == "str" || rt == "str" {
				return "str"
			}
			if isFloatTypeName(lt) || isFloatTypeName(rt) {
				return "f64"
			}
			if isIntTypeName(lt) && isIntTypeName(rt) {
				return "i64"
			}
			return ""
		case "-", "*", "/", "%":
			lt := c.inferExprType(x.Left)
			rt := c.inferExprType(x.Right)
			if isFloatTypeName(lt) || isFloatTypeName(rt) {
				return "f64"
			}
			return "i64"
		}
	case *CallExpr:
		if _, fn, ok := lookupKDCall(c.file.KDModules, x.Callee); ok && fn != nil {
			return irTypeToKDMType(fn.Ret)
		}
		if id, ok := x.Callee.(*IdentExpr); ok && id.Name == "len" {
			return "i64"
		}
	}
	return ""
}

func (c *checkCtx) checkComponentProps(el *ElemNode) {
	if el.Tag == "Slot" || el.Tag == "Link" || el.Tag == "Form" || el.Tag == "CanvasBoard" {
		return
	}
	target, ok := c.compDecls[el.Tag]
	if !ok || target == nil {
		return
	}
	paramMap := make(map[string]Param, len(target.Params))
	for _, p := range target.Params {
		paramMap[p.Name] = p
	}
	seen := make(map[string]bool, len(el.Attrs))
	for _, a := range el.Attrs {
		if a.Name == "slot" || a.IsEvent || a.IsRawEvent {
			continue
		}
		p, exists := paramMap[a.Name]
		if !exists {
			var known []string
			for _, tp := range target.Params {
				known = append(known, tp.Name)
			}
			sort.Strings(known)
			hint := fmt.Sprintf("Remove prop %q.", a.Name)
			if len(known) > 0 {
				hint = fmt.Sprintf("Valid props on <%s>: %s.", target.Name, strings.Join(known, ", "))
			}
			c.add("KD6010", "error", a.Span,
				fmt.Sprintf("unknown prop %q passed to <%s>", a.Name, target.Name), hint)
			continue
		}
		seen[a.Name] = true
		var gotType string
		if a.IsBool {
			gotType = "bool"
		} else if a.IsExpr {
			gotType = c.inferExprType(a.ExprVal)
		} else {
			gotType = "str"
		}
		if !kdmTypesCompatible(p.TypeName, gotType) {
			c.add("KD6010", "error", a.Span,
				fmt.Sprintf("prop %q of <%s> expects %s, got %s", a.Name, target.Name, p.TypeName, gotType),
				fmt.Sprintf("Pass a value of type %s to prop %q.", p.TypeName, a.Name))
		}
	}
	for _, p := range target.Params {
		if p.Default == nil && !seen[p.Name] {
			c.add("KD6010", "error", el.Span,
				fmt.Sprintf("missing required prop %q on <%s>", p.Name, target.Name),
				fmt.Sprintf("Pass %s={...} to <%s>.", p.Name, target.Name))
		}
	}
}
