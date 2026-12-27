package pkg

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/stdlib"
)

// Options configures package/project compilation and caching.
type Options struct {
	Target          ir.Target
	PtrSize         uint32
	CacheDir        string
	DisableCache    bool
	CompilerVersion string
	// EnforceCapabilities fails compilation if any function's `uses` row exceeds
	// the capabilities listed under `[capabilities]` in `kuda.toml`.
	EnforceCapabilities bool
	// Locked requires and verifies `kuda.lock` before compiling or serving from cache.
	Locked bool
	// AllowCapDiff approves capability/contract envelope changes (KD4305/KD4306)
	// for the named packages during locked verification.
	AllowCapDiff map[string]bool
}

// LoadedPackage represents a single resolved package (root, local dep, or stdlib module).
type LoadedPackage struct {
	Name           string
	Version        string
	RootDir        string
	Dir            string
	ManifestSHA256 string
	IsStd          bool
	Files          []string
	Sources        map[string][]byte
	ASTs           []*frontend.File
	Imports        []string
	Hash           string
	Diags          []diag.Diagnostic
}

// Project represents a loaded multi-file Kuda project with topological package order.
type Project struct {
	RootDir      string
	ManifestPath string
	Manifest     *Manifest
	Packages     []*LoadedPackage
	PkgByName    map[string]*LoadedPackage
	Order        []string
	Module       *ir.Module
	CacheHit     bool
	CacheKey     string
	Elapsed      time.Duration
}

// LoadProject loads a `kuda.toml` project or single-package directory, resolves
// all `std::*` and local path dependencies, parses all `.kd` files, and checks
// the import DAG for cycles.
func LoadProject(dirOrManifest string) (*Project, error) {
	info, err := os.Stat(dirOrManifest)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", dirOrManifest, err)
	}

	var rootDir, manifestPath string
	var manifest *Manifest
	if info.IsDir() {
		rootDir = dirOrManifest
		cand := filepath.Join(rootDir, DefaultManifestFile)
		if _, err := os.Stat(cand); err == nil {
			manifestPath = cand
			manifest, err = LoadManifest(cand)
			if err != nil {
				return nil, err
			}
		} else {
			manifest = DefaultManifest(rootDir)
		}
	} else {
		manifestPath = dirOrManifest
		rootDir = filepath.Dir(dirOrManifest)
		manifest, err = LoadManifest(manifestPath)
		if err != nil {
			return nil, err
		}
	}

	absRoot, err := filepath.Abs(rootDir)
	if err == nil {
		rootDir = absRoot
	}

	proj := &Project{
		RootDir:      rootDir,
		ManifestPath: manifestPath,
		Manifest:     manifest,
		PkgByName:    make(map[string]*LoadedPackage),
	}

	// Build loader state with 3-color cycle detection.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int)
	var stack []string

	var loadPkg func(name, dir string, isStd bool, m *Manifest) error
	loadPkg = func(name, dir string, isStd bool, m *Manifest) error {
		switch color[name] {
		case visited:
			return nil
		case visiting:
			cycleStart := 0
			for i, s := range stack {
				if s == name {
					cycleStart = i
					break
				}
			}
			cycle := append(append([]string(nil), stack[cycleStart:]...), name)
			return fmt.Errorf("KD5001: import cycle detected: %s", strings.Join(cycle, " -> "))
		}

		color[name] = visiting
		stack = append(stack, name)
		defer func() {
			stack = stack[:len(stack)-1]
			color[name] = visited
		}()

		var lp *LoadedPackage
		var err error
		if isStd {
			lp, err = loadStdPackage(name)
		} else {
			lp, err = loadDiskPackage(name, dir, m)
		}
		if err != nil {
			return err
		}
		proj.PkgByName[name] = lp

		// Resolve all imports declared by files in this package.
		seenDep := make(map[string]bool)
		var imports []string
		for _, astFile := range lp.ASTs {
			for _, imp := range astFile.Imports {
				depName, depDir, depStd, depManifest, ok, rerr := resolveImportTarget(imp, name, dir, rootDir, m, manifest)
				if rerr != nil {
					return rerr
				}
				if !ok || depName == name {
					continue
				}
				if !seenDep[depName] {
					seenDep[depName] = true
					imports = append(imports, depName)
				}
				if err := loadPkg(depName, depDir, depStd, depManifest); err != nil {
					return err
				}
			}
		}
		sort.Strings(imports)
		lp.Imports = imports

		proj.Order = append(proj.Order, name)
		proj.Packages = append(proj.Packages, lp)
		return nil
	}

	if err := loadPkg(manifest.Package.Name, rootDir, false, manifest); err != nil {
		return nil, err
	}
	return proj, nil
}

// CompilePackage discovers, resolves, caches, checks, and lowers a Kuda package directory.
func CompilePackage(dir string, opts ...Options) (*ir.Module, *Project, error) {
	return compileEntry(dir, opts...)
}

// CompileProject loads a `kuda.toml` manifest path (or directory), resolves all
// dependencies, checks the content-addressed `.kuda/cache/`, and returns the merged ir.Module.
func CompileProject(manifestPath string, opts ...Options) (*ir.Module, *Project, error) {
	return compileEntry(manifestPath, opts...)
}

func compileEntry(dirOrManifest string, opts ...Options) (*ir.Module, *Project, error) {
	t0 := time.Now()
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.PtrSize == 0 {
		if opt.Target == ir.TargetWasm32 {
			opt.PtrSize = 4
		} else {
			opt.PtrSize = 8
		}
	}

	proj, err := LoadProject(dirOrManifest)
	if err != nil {
		return nil, nil, err
	}

	if opt.Locked {
		lockPath := filepath.Join(proj.RootDir, DefaultLockFile)
		lock, err := ReadLockfile(lockPath)
		if err != nil {
			return nil, proj, fmt.Errorf("KD5010: locked build failed: %w", err)
		}
		if err := verifyLockfileWithOptions(proj, lock, opt.AllowCapDiff); err != nil {
			return nil, proj, err
		}
	}

	if err := CheckDependencyCeilings(proj); err != nil {
		return nil, proj, err
	}

	cacheDir := opt.CacheDir
	if cacheDir == "" {
		cacheDir = filepath.Join(proj.RootDir, ".kuda", "cache")
	}
	key := CacheKey(projectSourceHashes(proj), proj.Manifest.Hash(), opt.Target, opt.PtrSize, opt.CompilerVersion)
	proj.CacheKey = key

	var cache *BuildCache
	if !opt.DisableCache {
		if c, err := OpenCache(cacheDir); err == nil {
			cache = c
			if cachedMod, hit := cache.Get(key); hit {
				proj.Module = cachedMod
				proj.CacheHit = true
				proj.Elapsed = time.Since(t0)
				return cachedMod, proj, nil
			}
		}
	}

	merged, err := mergeProjectASTs(proj)
	if err != nil {
		return nil, proj, err
	}

	cf, diags := frontend.Check(merged, frontend.WithPtrSize(opt.PtrSize))
	if len(diags) > 0 {
		return nil, proj, &frontend.DiagnosticError{Src: merged.Src, Diags: diags}
	}

	mod, err := frontend.Lower(cf)
	if err != nil {
		return nil, proj, err
	}
	if opt.Target != 0 {
		mod = mod.DCE(opt.Target)
	}
	if opt.EnforceCapabilities {
		if capErrs := ValidateCapabilities(mod, proj.Manifest); len(capErrs) > 0 {
			msgs := make([]string, len(capErrs))
			for i, e := range capErrs {
				msgs[i] = e.Error()
			}
			return nil, proj, fmt.Errorf("%s", strings.Join(msgs, "\n"))
		}
	}

	if cache != nil {
		_ = cache.Put(key, mod)
	}
	proj.Module = mod
	proj.CacheHit = false
	proj.Elapsed = time.Since(t0)
	return mod, proj, nil
}

func loadStdPackage(name string) (*LoadedPackage, error) {
	src, ok := stdlib.Source(name)
	if !ok {
		return nil, fmt.Errorf("KD5002: unknown stdlib module %q (available: %s)", name, strings.Join(stdlib.Modules(), ", "))
	}
	short := strings.TrimPrefix(strings.TrimPrefix(name, "std::"), "std.")
	fname := short + ".kd"
	astFile, _, err := frontend.Parse(name+"/"+fname, src)
	if err != nil {
		return nil, fmt.Errorf("parse stdlib module %s: %w", name, err)
	}
	return &LoadedPackage{
		Name:           name,
		Version:        CompilerVersion,
		RootDir:        "std://" + short,
		Dir:            "std://" + short,
		ManifestSHA256: HashBytes(src),
		IsStd:          true,
		Files:          []string{fname},
		Sources:        map[string][]byte{fname: src},
		ASTs:           []*frontend.File{astFile},
		Hash:           HashBytes(src),
	}, nil
}

func loadDiskPackage(name, dir string, m *Manifest) (*LoadedPackage, error) {
	srcDir := dir
	if m != nil && m.Package.SrcDir != "" {
		cand := filepath.Join(dir, m.Package.SrcDir)
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			srcDir = cand
		}
	} else {
		cand := filepath.Join(dir, "src")
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			srcDir = cand
		}
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return nil, fmt.Errorf("read package dir %s: %w", srcDir, err)
	}

	var files []string
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		if strings.HasSuffix(de.Name(), ".kd") {
			files = append(files, de.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("package %q in %s contains no .kd source files", name, srcDir)
	}

	ver := "0.1.0"
	manifestHash := ""
	if m != nil {
		if m.Package.Version != "" {
			ver = m.Package.Version
		}
		manifestPath := filepath.Join(dir, DefaultManifestFile)
		if raw, err := os.ReadFile(manifestPath); err == nil {
			manifestHash = HashBytes(raw)
		} else {
			manifestHash = m.Hash()
		}
	}

	lp := &LoadedPackage{
		Name:           name,
		Version:        ver,
		RootDir:        dir,
		Dir:            srcDir,
		ManifestSHA256: manifestHash,
		Files:          files,
		Sources:        make(map[string][]byte, len(files)),
	}
	var combined strings.Builder
	for _, fname := range files {
		full := filepath.Join(srcDir, fname)
		src, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", full, err)
		}
		lp.Sources[fname] = src
		combined.WriteString(fname)
		combined.WriteByte(':')
		combined.WriteString(HashBytes(src))
		combined.WriteByte('\n')

		astFile, diags, err := frontend.Parse(full, src)
		if err != nil {
			lp.Diags = append(lp.Diags, diags...)
			return nil, fmt.Errorf("parse %s: %w", full, err)
		}
		lp.ASTs = append(lp.ASTs, astFile)
	}
	lp.Hash = HashBytes([]byte(combined.String()))
	return lp, nil
}

func resolveImportTarget(
	imp *frontend.ImportDecl,
	curPkg, curDir, rootDir string,
	curManifest, rootManifest *Manifest,
) (depName, depDir string, isStd bool, depManifest *Manifest, ok bool, err error) {
	p := strings.TrimSpace(imp.Path)
	if p == "" {
		return "", "", false, nil, false, nil
	}

	// 1. Embedded stdlib: `import std.core`, `import std.crypto.{...}`, etc.
	if strings.HasPrefix(p, "std.") || strings.HasPrefix(p, "std::") {
		mod := strings.TrimPrefix(strings.TrimPrefix(p, "std."), "std::")
		if idx := strings.Index(mod, "::"); idx >= 0 {
			mod = mod[:idx]
		} else if idx := strings.IndexByte(mod, '.'); idx >= 0 {
			mod = mod[:idx]
		}
		stdName := "std." + mod
		if _, found := stdlib.Source(mod); found {
			return stdName, "", true, nil, true, nil
		}
		return "", "", false, nil, false, fmt.Errorf("KD5002: unknown stdlib module %q imported by %s", p, curPkg)
	}

	// 2. Quoted relative path import: `import "../common"` or `import "./math"`.
	if imp.IsStr {
		target := p
		if !filepath.IsAbs(target) {
			target = filepath.Join(curDir, target)
		}
		if info, statErr := os.Stat(target); statErr == nil && info.IsDir() {
			dm, merr := maybeLoadManifest(target)
			if merr != nil {
				return "", "", false, nil, false, merr
			}
			return dm.Package.Name, target, false, dm, true, nil
		}
		// Check sibling `<rootDir>/<name>`.
		return "", "", false, nil, false, fmt.Errorf("KD5003: imported path %q from %s not found", p, curPkg)
	}

	// 3. Explicit `[dependencies]` lookup (local manifest first, then root manifest).
	rootName := p
	if idx := strings.Index(rootName, "::"); idx >= 0 {
		rootName = rootName[:idx]
	} else if idx := strings.IndexByte(rootName, '.'); idx >= 0 {
		rootName = rootName[:idx]
	}
	if curManifest != nil {
		if dep, found := curManifest.Dependencies[rootName]; found && dep.Path != "" {
			depPath := dep.Path
			if !filepath.IsAbs(depPath) {
				depPath = filepath.Join(curDir, depPath)
			}
			dm, merr := maybeLoadManifest(depPath)
			if merr != nil {
				return "", "", false, nil, false, merr
			}
			return rootName, depPath, false, dm, true, nil
		}
	}
	if rootManifest != nil && rootManifest != curManifest {
		if dep, found := rootManifest.Dependencies[rootName]; found && dep.Path != "" {
			depPath := dep.Path
			if !filepath.IsAbs(depPath) {
				depPath = filepath.Join(rootDir, depPath)
			}
			dm, merr := maybeLoadManifest(depPath)
			if merr != nil {
				return "", "", false, nil, false, merr
			}
			return rootName, depPath, false, dm, true, nil
		}
	}

	// 4. Local subpackage directory inside current package (`src/<subpkg>` or `<dir>/<subpkg>`).
	candidates := []string{
		filepath.Join(curDir, rootName),
		filepath.Join(curDir, "src", rootName),
		filepath.Join(rootDir, rootName),
		filepath.Join(rootDir, "src", rootName),
	}
	for _, cand := range candidates {
		if info, statErr := os.Stat(cand); statErr == nil && info.IsDir() {
			dm, merr := maybeLoadManifest(cand)
			if merr != nil {
				return "", "", false, nil, false, merr
			}
			return rootName, cand, false, dm, true, nil
		}
	}

	// External pseudo-imports (e.g. `sys::plan9`, `sys::clock`) are handled as compiler intrinsics.
	return "", "", false, nil, false, nil
}

func maybeLoadManifest(dir string) (*Manifest, error) {
	cand := filepath.Join(dir, DefaultManifestFile)
	if _, err := os.Stat(cand); err == nil {
		return LoadManifest(cand)
	}
	return DefaultManifest(dir), nil
}

// mergeProjectASTs merges all resolved packages in topological dependency-first order
// into one unified *frontend.File, rewriting qualified `pkg::sym` / `alias::sym`
// references to imported non-enum symbols so cross-package calls typecheck cleanly.
func mergeProjectASTs(proj *Project) (*frontend.File, error) {
	merged := &frontend.File{
		Filename: proj.Manifest.Package.Name,
		Package:  proj.Manifest.Package.Name,
	}

	enumNames := make(map[string]bool)
	pkgNames := make(map[string]bool)
	declaredSyms := make(map[string]bool)
	for _, lp := range proj.Packages {
		pkgNames[lp.Name] = true
		if strings.HasPrefix(lp.Name, "std::") {
			pkgNames[strings.TrimPrefix(lp.Name, "std::")] = true
		} else if strings.HasPrefix(lp.Name, "std.") {
			pkgNames[strings.TrimPrefix(lp.Name, "std.")] = true
		}
		for _, af := range lp.ASTs {
			for _, ed := range af.Enums {
				enumNames[ed.Name] = true
				declaredSyms[ed.Name] = true
			}
			for _, sd := range af.Structs {
				declaredSyms[sd.Name] = true
			}
			for _, cd := range af.Consts {
				declaredSyms[cd.Name] = true
			}
			for _, ad := range af.Aliases {
				declaredSyms[ad.Name] = true
			}
			for _, fn := range af.Funcs {
				declaredSyms[fn.Name] = true
			}
		}
	}

	for _, lp := range proj.Packages {
		isDep := lp.Name != proj.Manifest.Package.Name
		for _, af := range lp.ASTs {
			aliases := make(map[string]bool)
			for k := range pkgNames {
				aliases[k] = true
			}
			for _, imp := range af.Imports {
				if imp.Alias != "" {
					aliases[imp.Alias] = true
				}
				aliases[imp.Path] = true
				if strings.HasPrefix(imp.Path, "std::") {
					aliases[strings.TrimPrefix(imp.Path, "std::")] = true
				} else if strings.HasPrefix(imp.Path, "std.") {
					aliases[strings.TrimPrefix(imp.Path, "std.")] = true
				}
			}

			rewriteFileImports(af, aliases, enumNames, declaredSyms)

			merged.Caps = append(merged.Caps, af.Caps...)
			merged.Consts = append(merged.Consts, af.Consts...)
			merged.Globals = append(merged.Globals, af.Globals...)
			merged.Aliases = append(merged.Aliases, af.Aliases...)
			merged.Structs = append(merged.Structs, af.Structs...)
			merged.Enums = append(merged.Enums, af.Enums...)
			merged.Externs = append(merged.Externs, af.Externs...)
			merged.Funcs = append(merged.Funcs, af.Funcs...)
			if !isDep {
				merged.Verifies = append(merged.Verifies, af.Verifies...)
			}
			for _, d := range af.Decls {
				if _, isImp := d.(*frontend.ImportDecl); isImp {
					continue
				}
				merged.Decls = append(merged.Decls, d)
			}
		}
	}
	return merged, nil
}

// rewriteFileImports unwraps qualified `dep::fn` / `alias::Type` references
// into direct symbol references when `dep`/`alias` refers to an imported package
// (preserving `Enum::Variant` and built-in `plan9::`/`clock::`/`simd::`/`wire::`).
func rewriteFileImports(f *frontend.File, aliases, enumNames, declaredSyms map[string]bool) {
	isIntrinsicNS := func(s string) bool {
		switch s {
		case "sys.plan9", "sys.clock", "sys::plan9", "sys::clock", "simd", "std.simd", "std::simd",
			"io", "fmt", "gpu", "sys.gpu", "sys::gpu", "dom", "sys.dom", "sys::dom", "net", "sys.net", "sys::net",
			"cells", "arena", "OpenMode":
			return true
		default:
			return false
		}
	}
	shouldUnwrap := func(scope, sym string) bool {
		if scope == "" || enumNames[scope] || !aliases[scope] {
			return false
		}
		// Unwrap real declared functions/types/consts even if the package shares a name
		// with an intrinsic namespace (e.g. `wire::gsxm_header_valid` vs `wire::read_u32le`).
		if declaredSyms[sym] {
			return true
		}
		if isIntrinsicNS(scope) || scope == "wire" || scope == "plan9" || scope == "clock" {
			return false
		}
		return true
	}

	var rwType func(tr *frontend.TypeRef)
	rwType = func(tr *frontend.TypeRef) {
		if tr == nil {
			return
		}
		if tr.Kind == "named" {
			if idx := strings.LastIndex(tr.Name, "::"); idx >= 0 {
				scope := tr.Name[:idx]
				sym := tr.Name[idx+2:]
				if shouldUnwrap(scope, sym) {
					tr.Name = sym
				}
			} else if idx := strings.LastIndexByte(tr.Name, '.'); idx >= 0 {
				scope := tr.Name[:idx]
				sym := tr.Name[idx+1:]
				if shouldUnwrap(scope, sym) {
					tr.Name = sym
				}
			}
		}
		rwType(tr.Elem)
		for _, a := range tr.Args {
			rwType(a)
		}
	}

	var rwExpr func(e frontend.Expr) frontend.Expr
	var rwBlock func(b *frontend.Block)
	var rwStmt func(st frontend.Stmt)

	rwExpr = func(e frontend.Expr) frontend.Expr {
		if e == nil {
			return nil
		}
		switch x := e.(type) {
		case *frontend.ScopedIdentExpr:
			if shouldUnwrap(x.Scope, x.Name) {
				return &frontend.IdentExpr{Pos: x.Pos, Name: x.Name}
			}
			return x
		case *frontend.UnaryExpr:
			x.Operand = rwExpr(x.Operand)
		case *frontend.BinaryExpr:
			x.Left = rwExpr(x.Left)
			x.Right = rwExpr(x.Right)
		case *frontend.CastExpr:
			x.Value = rwExpr(x.Value)
			rwType(x.TypeRef)
		case *frontend.CallExpr:
			x.Callee = rwExpr(x.Callee)
			for i, a := range x.Args {
				x.Args[i] = rwExpr(a)
			}
		case *frontend.FieldExpr:
			if ident, ok := x.Target.(*frontend.IdentExpr); ok && shouldUnwrap(ident.Name, x.Field) {
				return &frontend.IdentExpr{Pos: x.Pos, Name: x.Field}
			}
			x.Target = rwExpr(x.Target)
		case *frontend.IndexExpr:
			x.Target = rwExpr(x.Target)
			x.Index = rwExpr(x.Index)
		case *frontend.SliceExpr:
			x.Target = rwExpr(x.Target)
			x.Start = rwExpr(x.Start)
			x.End = rwExpr(x.End)
		case *frontend.TryExpr:
			x.Operand = rwExpr(x.Operand)
		case *frontend.RecvExpr:
			x.Channel = rwExpr(x.Channel)
		case *frontend.ChanExpr:
			rwType(x.ElemType)
			x.Capacity = rwExpr(x.Capacity)
		case *frontend.StructLitExpr:
			if idx := strings.LastIndex(x.TypeName, "::"); idx >= 0 {
				if shouldUnwrap(x.TypeName[:idx], x.TypeName[idx+2:]) {
					x.TypeName = x.TypeName[idx+2:]
				}
			} else if idx := strings.LastIndexByte(x.TypeName, '.'); idx >= 0 {
				if shouldUnwrap(x.TypeName[:idx], x.TypeName[idx+1:]) {
					x.TypeName = x.TypeName[idx+1:]
				}
			}
			for i := range x.Fields {
				x.Fields[i].Value = rwExpr(x.Fields[i].Value)
			}
		case *frontend.ArrayLitExpr:
			for i, el := range x.Elems {
				x.Elems[i] = rwExpr(el)
			}
		case *frontend.ParenExpr:
			x.Inner = rwExpr(x.Inner)
		case *frontend.IfExpr:
			x.Cond = rwExpr(x.Cond)
			rwBlock(x.Then)
			if x.Else != nil {
				rwStmt(x.Else)
			}
		case *frontend.MatchExpr:
			x.Scrutinee = rwExpr(x.Scrutinee)
			for i := range x.Arms {
				x.Arms[i].Guard = rwExpr(x.Arms[i].Guard)
				rwBlock(x.Arms[i].Block)
				x.Arms[i].Expr = rwExpr(x.Arms[i].Expr)
			}
		case *frontend.ParExpr:
			rwBlock(x.Body)
		case *frontend.IntrinsicExpr:
			rwType(x.TypeRef)
			x.Arg = rwExpr(x.Arg)
		}
		return e
	}

	rwStmt = func(st frontend.Stmt) {
		if st == nil {
			return
		}
		switch s := st.(type) {
		case *frontend.LetStmt:
			rwType(s.TypeRef)
			s.Value = rwExpr(s.Value)
		case *frontend.ReturnStmt:
			s.Value = rwExpr(s.Value)
		case *frontend.FailStmt:
			s.Value = rwExpr(s.Value)
		case *frontend.DeferStmt:
			rwBlock(s.Body)
			s.Expr = rwExpr(s.Expr)
		case *frontend.ArenaStmt:
			s.Capacity = rwExpr(s.Capacity)
			rwBlock(s.Body)
		case *frontend.RforkStmt:
			s.Flags = rwExpr(s.Flags)
			rwBlock(s.Body)
		case *frontend.MountStmt:
			s.Source = rwExpr(s.Source)
			s.Target = rwExpr(s.Target)
			s.Flags = rwExpr(s.Flags)
		case *frontend.WhileStmt:
			s.Cond = rwExpr(s.Cond)
			rwBlock(s.Body)
		case *frontend.ForStmt:
			s.Start = rwExpr(s.Start)
			s.End = rwExpr(s.End)
			s.Iter = rwExpr(s.Iter)
			rwBlock(s.Body)
		case *frontend.AssignStmt:
			s.Target = rwExpr(s.Target)
			s.Value = rwExpr(s.Value)
		case *frontend.SendStmt:
			s.Channel = rwExpr(s.Channel)
			s.Value = rwExpr(s.Value)
		case *frontend.AltStmt:
			for i := range s.Arms {
				s.Arms[i].Channel = rwExpr(s.Arms[i].Channel)
				s.Arms[i].Value = rwExpr(s.Arms[i].Value)
				rwBlock(s.Arms[i].Body)
			}
		case *frontend.IfExpr:
			rwExpr(s)
		case *frontend.MatchExpr:
			rwExpr(s)
		case *frontend.ParExpr:
			rwBlock(s.Body)
		case *frontend.Block:
			rwBlock(s)
		case *frontend.ExprStmt:
			s.Expr = rwExpr(s.Expr)
		}
	}

	rwBlock = func(b *frontend.Block) {
		if b == nil {
			return
		}
		for _, st := range b.Stmts {
			rwStmt(st)
		}
		b.Tail = rwExpr(b.Tail)
	}

	for _, c := range f.Consts {
		rwType(c.TypeRef)
		c.Value = rwExpr(c.Value)
	}
	for _, g := range f.Globals {
		rwType(g.TypeRef)
		g.Value = rwExpr(g.Value)
	}
	for _, a := range f.Aliases {
		rwType(a.TypeRef)
	}
	for _, s := range f.Structs {
		for i := range s.Fields {
			rwType(s.Fields[i].TypeRef)
			s.Fields[i].Default = rwExpr(s.Fields[i].Default)
		}
	}
	for _, e := range f.Enums {
		for i := range e.Variants {
			for _, tt := range e.Variants[i].TupleTypes {
				rwType(tt)
			}
			for j := range e.Variants[i].RecordFields {
				rwType(e.Variants[i].RecordFields[j].TypeRef)
			}
		}
	}
	for _, ex := range f.Externs {
		for i := range ex.Params {
			rwType(ex.Params[i].TypeRef)
		}
		rwType(ex.RetType)
	}
	for _, fn := range f.Funcs {
		for i := range fn.Params {
			rwType(fn.Params[i].TypeRef)
		}
		rwType(fn.RetType)
		rwBlock(fn.Body)
	}
	for _, v := range f.Verifies {
		for i := range v.Params {
			rwType(v.Params[i].TypeRef)
		}
		rwBlock(v.Body)
	}
}
