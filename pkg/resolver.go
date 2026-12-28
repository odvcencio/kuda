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
	"github.com/odvcencio/kuda/internal/embedded"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/x"
)

// Options configures package/project compilation and caching.
type Options struct {
	Target          ir.Target
	PtrSize         uint32
	CacheDir        string
	DisableCache    bool
	CompilerVersion string
	// IncludeTests includes `*_test.kd` files from the entry package directory.
	IncludeTests bool
	// EnforceCapabilities fails compilation if any function's `uses` row exceeds
	// the capabilities listed under `[capabilities]` in `kuda.toml`.
	EnforceCapabilities bool
	// Locked requires and verifies `kuda.lock` before compiling or serving from cache.
	Locked bool
	// AllowCapDiff approves capability/contract envelope changes (KD4305/KD4306)
	// for the named packages during locked verification.
	AllowCapDiff map[string]bool
}

// LoadedPackage represents a single resolved package (entry, local subpackage/dep, or embedded module).
type LoadedPackage struct {
	Name           string
	DeclaredPkg    string
	Version        string
	RootDir        string
	Dir            string
	ManifestSHA256 string
	IsStd          bool // Embedded std.* or x.* module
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
	EntryDir     string
	EntryPackage string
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

// FindModuleRoot walks upward from path looking for the nearest `kuda.toml` module root.
func FindModuleRoot(path string) (rootDir, manifestPath string, ok bool) {
	start := path
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		start = filepath.Dir(path)
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", "", false
	}
	dir := abs
	for {
		cand := filepath.Join(dir, DefaultManifestFile)
		if info, serr := os.Stat(cand); serr == nil && !info.IsDir() {
			return dir, cand, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", false
		}
		dir = parent
	}
}

func resolveProjectRoot(dirOrManifest string) (rootDir, entryDir, manifestPath string, manifest *Manifest, err error) {
	info, err := os.Stat(dirOrManifest)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("stat %s: %w", dirOrManifest, err)
	}
	if !info.IsDir() {
		manifestPath = dirOrManifest
		rootDir = filepath.Dir(dirOrManifest)
		if abs, aerr := filepath.Abs(rootDir); aerr == nil {
			rootDir = abs
		}
		manifest, err = LoadManifest(manifestPath)
		if err != nil {
			return "", "", "", nil, err
		}
		return rootDir, rootDir, manifestPath, manifest, nil
	}

	absDir, aerr := filepath.Abs(dirOrManifest)
	if aerr != nil {
		absDir = dirOrManifest
	}
	entryDir = absDir
	if mRoot, mPath, found := FindModuleRoot(absDir); found {
		m, merr := LoadManifest(mPath)
		if merr != nil {
			return "", "", "", nil, merr
		}
		// Keep workspace root manifests separate from member subpackages.
		if len(m.Workspace.Members) > 0 && absDir != mRoot {
			return absDir, absDir, "", DefaultManifest(absDir), nil
		}
		return mRoot, entryDir, mPath, m, nil
	}
	return absDir, absDir, "", DefaultManifest(absDir), nil
}

func packageNameForDir(modRoot, pkgDir string, modManifest *Manifest) string {
	modName := modManifest.Package.Name
	rel, err := filepath.Rel(modRoot, pkgDir)
	if err != nil || rel == "." || rel == "" {
		return modName
	}
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(rel, "..") {
		return modName
	}
	return modName + "." + strings.ReplaceAll(rel, "/", ".")
}

// LoadProject loads a `kuda.toml` project or Go-style flat package directory, resolves
// all `std.*`, `x.*`, module-rooted, and `[dependencies]` imports, parses `.kd` files directly
// in each package directory (skipping `*_test.kd`), enforces `internal/` visibility
// (`KD5004`) and single-package-per-directory (`KD5005`), and checks for cycles (`KD5001`).
func LoadProject(dirOrManifest string) (*Project, error) {
	return loadProjectWithTests(dirOrManifest, false)
}

type testSelection struct {
	all  bool
	name string
}

func loadProjectWithTests(dirOrManifest string, includeTests bool) (*Project, error) {
	// Explicit test programs need regular siblings and local imports. Never
	// select another test entry point or pull in tests from dependencies.
	tests := testSelection{all: includeTests}
	if strings.HasSuffix(dirOrManifest, "_test.kd") {
		info, err := os.Stat(dirOrManifest)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			tests.name = filepath.Base(dirOrManifest)
			dirOrManifest = filepath.Dir(dirOrManifest)
		}
	}
	rootDir, entryDir, manifestPath, manifest, err := resolveProjectRoot(dirOrManifest)
	if err != nil {
		return nil, err
	}
	entryPkg := packageNameForDir(rootDir, entryDir, manifest)

	proj := &Project{
		RootDir:      rootDir,
		EntryDir:     entryDir,
		EntryPackage: entryPkg,
		ManifestPath: manifestPath,
		Manifest:     manifest,
		PkgByName:    make(map[string]*LoadedPackage),
	}
	return loadPackageGraph(proj, tests, nil)
}

// CompileGoPkgFile compiles one standalone source with its embedded imports.
// Use CompilePackage for sibling files and disk dependencies.
func CompileGoPkgFile(filename string, src []byte) (*ir.Module, []diag.Diagnostic, error) {
	return CompileFileForTarget(filename, src, ir.TargetGoPkg)
}

// CompileFileForTarget links a single source with its embedded std.* and x.*
// dependencies in memory. Other imports stay visible to the frontend (e.g.
// host interop). Only project builds load siblings or dependencies from disk.
// Target zero retains all verification and test roots for the interpreter.
func CompileFileForTarget(filename string, src []byte, target ir.Target) (*ir.Module, []diag.Diagnostic, error) {
	file, diags, err := frontend.Parse(filename, src)
	if err != nil {
		return nil, diags, err
	}
	var imports, external []*frontend.ImportDecl
	for _, imp := range file.Imports {
		if embedded.IsImport(resolveImportDeclPkg(imp, nil, nil)) {
			imports = append(imports, imp)
		} else {
			external = append(external, imp)
		}
	}
	if len(imports) != 0 {
		file.Imports = imports
		proj := &Project{EntryPackage: file.Package, PkgByName: make(map[string]*LoadedPackage)}
		if _, err := loadPackageGraph(proj, testSelection{}, file); err != nil {
			return nil, nil, err
		}
		file, err = mergeForTarget(proj, target)
		if err != nil {
			return nil, nil, err
		}
		file.Filename, file.Src, file.Imports = filename, src, external
	}
	var opts []frontend.CheckOption
	if target == ir.TargetWasm32 {
		opts = append(opts, frontend.WithPtrSize(4))
	}
	cf, diags := frontend.Check(file, opts...)
	if len(diags) != 0 {
		return nil, diags, &frontend.DiagnosticError{Src: src, Diags: diags}
	}
	if target == 0 {
		mod, err := frontend.Lower(cf)
		return mod, nil, err
	}
	mod, err := frontend.LowerForTarget(cf, target)
	return mod, nil, err
}

func loadPackageGraph(proj *Project, tests testSelection, standalone *frontend.File) (*Project, error) {
	rootDir, entryDir, entryPkg, manifest := proj.RootDir, proj.EntryDir, proj.EntryPackage, proj.Manifest

	// Build loader state with 3-color cycle detection.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int)
	var stack []string

	var loadPkg func(name, dir, modRoot string, isStd bool, withTests testSelection, m *Manifest) error
	loadPkg = func(name, dir, modRoot string, isStd bool, withTests testSelection, m *Manifest) error {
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
		if standalone != nil && name == entryPkg {
			lp = &LoadedPackage{Name: name, ASTs: []*frontend.File{standalone}}
		} else if isStd && strings.HasPrefix(name, "x.") {
			lp, err = loadXPackage(name)
		} else if isStd {
			lp, err = loadStdPackage(name)
		} else {
			lp, err = loadDiskPackage(name, dir, m, withTests)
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
				depName, depDir, depRoot, canonDepPkg, depStd, depManifest, ok, rerr := resolveImportTarget(imp, name, dir, modRoot, m, manifest, rootDir)
				if rerr != nil {
					return rerr
				}
				if !ok || depName == name {
					continue
				}
				if !depStd {
					canonImporter := canonicalPkgName(modRoot, dir, m, name)
					if ierr := checkInternalVisibility(name, depName); ierr != nil {
						return ierr
					}
					if ierr := checkInternalVisibility(name, canonDepPkg); ierr != nil {
						return ierr
					}
					if ierr := checkInternalVisibility(canonImporter, depName); ierr != nil {
						return ierr
					}
					if ierr := checkInternalVisibility(canonImporter, canonDepPkg); ierr != nil {
						return ierr
					}
				}
				if !seenDep[depName] {
					seenDep[depName] = true
					imports = append(imports, depName)
				}
				if err := loadPkg(depName, depDir, depRoot, depStd, testSelection{}, depManifest); err != nil {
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

	if err := loadPkg(entryPkg, entryDir, rootDir, false, tests, manifest); err != nil {
		return nil, err
	}
	return proj, nil
}

// The same cached MIR can be read by tools and by permission-checked builds.
func enforceManifestCapabilities(mod *ir.Module, proj *Project, opt Options) error {
	if opt.EnforceCapabilities {
		if capErrs := ValidateCapabilities(mod, proj.Manifest); len(capErrs) > 0 {
			msgs := make([]string, len(capErrs))
			for i, e := range capErrs {
				msgs[i] = e.Error()
			}
			return fmt.Errorf("%s", strings.Join(msgs, "\n"))
		}
	}
	return nil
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

	proj, err := loadProjectWithTests(dirOrManifest, opt.IncludeTests)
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
	extraKey := proj.EntryPackage
	if opt.Target != 0 {
		extraKey += "|private-embedded"
	}
	if opt.IncludeTests {
		extraKey += "|tests"
	}
	key := CacheKey(projectSourceHashes(proj), proj.Manifest.Hash()+"|"+extraKey, opt.Target, opt.PtrSize, opt.CompilerVersion)
	proj.CacheKey = key

	var cache *BuildCache
	if !opt.DisableCache {
		if c, err := OpenCache(cacheDir); err == nil {
			cache = c
			if cachedMod, hit := cache.Get(key); hit {
				if err := enforceManifestCapabilities(cachedMod, proj, opt); err != nil {
					return nil, proj, err
				}
				proj.Module = cachedMod
				proj.CacheHit = true
				proj.Elapsed = time.Since(t0)
				return cachedMod, proj, nil
			}
		}
	}

	merged, err := mergeForTarget(proj, opt.Target)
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
	if err := enforceManifestCapabilities(mod, proj, opt); err != nil {
		return nil, proj, err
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
	return loadEmbeddedPackage(name, "std", src)
}

func loadXPackage(name string) (*LoadedPackage, error) {
	src, ok := x.Source(name)
	if !ok {
		return nil, fmt.Errorf("KD5002: unknown x module %q (available: %s)", name, strings.Join(x.Modules(), ", "))
	}
	return loadEmbeddedPackage(name, "x", src)
}

func loadEmbeddedPackage(name, namespace string, src []byte) (*LoadedPackage, error) {
	short := strings.TrimPrefix(name, namespace+".")
	dir := namespace + "://" + short
	fname := short + ".kd"
	astFile, _, err := frontend.Parse(name+"/"+fname, src)
	if err != nil {
		return nil, fmt.Errorf("parse embedded module %s: %w", name, err)
	}
	hash := HashBytes(src)
	return &LoadedPackage{
		Name:           name,
		DeclaredPkg:    astFile.Package,
		Version:        CompilerVersion,
		RootDir:        dir,
		Dir:            dir,
		ManifestSHA256: hash,
		IsStd:          true,
		Files:          []string{fname},
		Sources:        map[string][]byte{fname: src},
		ASTs:           []*frontend.File{astFile},
		Hash:           hash,
	}, nil
}

// loadDiskPackage reads `.kd` files directly from dir (one directory = one package,
// no `src/` auto-nesting), including only selected entry-package tests, and
// enforcing a single `pkg` declaration across all files in dir (KD5005).
func loadDiskPackage(name, dir string, m *Manifest, tests testSelection) (*LoadedPackage, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read package dir %s: %w", dir, err)
	}

	var files []string
	var kdmFiles []string
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		fn := de.Name()
		if strings.HasSuffix(fn, ".kdm") {
			kdmFiles = append(kdmFiles, fn)
			continue
		}
		if !strings.HasSuffix(fn, ".kd") {
			continue
		}
		if !tests.all && fn != tests.name && strings.HasSuffix(fn, "_test.kd") {
			continue
		}
		files = append(files, fn)
	}
	sort.Strings(files)
	sort.Strings(kdmFiles)
	if len(files) == 0 && len(kdmFiles) == 0 {
		return nil, fmt.Errorf("package %q in %s contains no .kd source files", name, dir)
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
		Dir:            dir,
		ManifestSHA256: manifestHash,
		Files:          files,
		Sources:        make(map[string][]byte, len(files)),
	}
	var combined strings.Builder
	var declaredPkg string
	var declaredPkgFile string
	for _, fname := range files {
		full := filepath.Join(dir, fname)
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
		if pkgDecl := strings.TrimSpace(astFile.Package); pkgDecl != "" {
			if declaredPkg == "" {
				declaredPkg = pkgDecl
				declaredPkgFile = fname
			} else if declaredPkg != pkgDecl {
				return nil, fmt.Errorf("KD5005: mixed package declarations in %s: %s declares %q, %s declares %q",
					dir, declaredPkgFile, declaredPkg, fname, pkgDecl)
			}
		}
		lp.ASTs = append(lp.ASTs, astFile)
	}
	for _, kfn := range kdmFiles {
		full := filepath.Join(dir, kfn)
		raw, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", full, err)
		}
		lowered, err := kdm.EmitKD(full, raw)
		if err != nil {
			return nil, fmt.Errorf("compile %s: %w", full, err)
		}
		virtName := kfn + ".kd"
		lp.Files = append(lp.Files, virtName)
		lp.Sources[virtName] = lowered
		combined.WriteString(kfn)
		combined.WriteByte(':')
		combined.WriteString(HashBytes(raw))
		combined.WriteByte('\n')

		astFile, diags, err := frontend.Parse(full+".kd", lowered)
		if err != nil {
			lp.Diags = append(lp.Diags, diags...)
			return nil, fmt.Errorf("parse lowered %s: %w", full, err)
		}
		if pkgDecl := strings.TrimSpace(astFile.Package); pkgDecl != "" {
			if declaredPkg == "" {
				declaredPkg = pkgDecl
				declaredPkgFile = kfn
			} else if declaredPkg != pkgDecl {
				return nil, fmt.Errorf("KD5005: mixed package declarations in %s: %s declares %q, %s declares %q",
					dir, declaredPkgFile, declaredPkg, kfn, pkgDecl)
			}
		}
		lp.ASTs = append(lp.ASTs, astFile)
	}
	lp.DeclaredPkg = declaredPkg
	lp.Hash = HashBytes([]byte(combined.String()))
	return lp, nil
}

func checkInternalVisibility(importerPkg, targetPkg string) error {
	segs := strings.Split(targetPkg, ".")
	for i, seg := range segs {
		if seg != "internal" {
			continue
		}
		if i == 0 {
			if importerPkg == "" || (importerPkg != "internal" && !strings.HasPrefix(importerPkg, "internal.")) {
				return fmt.Errorf("KD5004: use of internal package %s is not allowed from %s", targetPkg, importerPkg)
			}
			continue
		}
		allowedParent := strings.Join(segs[:i], ".")
		if importerPkg != allowedParent && !strings.HasPrefix(importerPkg, allowedParent+".") {
			return fmt.Errorf("KD5004: use of internal package %s is not allowed from %s", targetPkg, importerPkg)
		}
	}
	return nil
}

func isCompilerPseudoImport(p string) bool {
	switch p {
	case "sys.plan9", "sys.clock", "sys.gpu", "sys.dom", "sys.net",
		"sys::plan9", "sys::clock", "sys::gpu", "sys::dom", "sys::net",
		"simd", "std.simd", "std::simd",
		"io", "fmt", "gpu", "dom", "net", "cells", "arena", "OpenMode",
		"os", "fs", "clock", "rand", "atomic", "mem", "disk", "cancel",
		"p9", "plan9", "str", "math", "money":
		return true
	}
	return false
}

func canonicalPkgName(modRoot, dir string, m *Manifest, fallback string) string {
	if m == nil || modRoot == "" || dir == "" {
		return fallback
	}
	realRoot, err := filepath.EvalSymlinks(modRoot)
	if err != nil {
		return fallback
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fallback
	}
	rel, err := filepath.Rel(realRoot, realDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fallback
	}
	if rel == "." || rel == "" {
		return m.Package.Name
	}
	return m.Package.Name + "." + strings.ReplaceAll(filepath.ToSlash(rel), "/", ".")
}

func validateContainedDir(modRoot, targetDir string, m *Manifest, importPath, curPkg string) (realRoot, realTarget, canonicalPkg string, err error) {
	realRoot, err = filepath.EvalSymlinks(modRoot)
	if err != nil {
		return "", "", "", fmt.Errorf("KD5003: resolve module root %s for import %q from %s: %w", modRoot, importPath, curPkg, err)
	}
	realTarget, err = filepath.EvalSymlinks(targetDir)
	if err != nil {
		return "", "", "", fmt.Errorf("KD5003: resolve imported package %q from %s at %s: %w", importPath, curPkg, targetDir, err)
	}
	rel, rerr := filepath.Rel(realRoot, realTarget)
	if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", "", "", fmt.Errorf("KD5003: imported package %q from %s escapes module root %s via symlink", importPath, curPkg, modRoot)
	}
	if m != nil && m.Package.Name != "" {
		if rel == "." || rel == "" {
			canonicalPkg = m.Package.Name
		} else {
			canonicalPkg = m.Package.Name + "." + strings.ReplaceAll(filepath.ToSlash(rel), "/", ".")
		}
	}
	return realRoot, realTarget, canonicalPkg, nil
}

func resolveImportTarget(
	imp *frontend.ImportDecl,
	curPkg, curDir, curModRoot string,
	curManifest, rootManifest *Manifest,
	rootDir string,
) (depName, depDir, depRoot, canonDepPkg string, isStd bool, depManifest *Manifest, ok bool, err error) {
	p := strings.TrimSpace(imp.Path)
	if p == "" {
		return "", "", "", "", false, nil, false, nil
	}
	pNorm := strings.ReplaceAll(p, "::", ".")

	// 1. Embedded imports take precedence over disk packages.
	if embedded.IsImport(pNorm) {
		name := resolveImportDeclPkg(imp, curManifest, rootManifest)
		if name == "std.simd" {
			return "", "", "", "", false, nil, false, nil
		}
		return name, "", "", name, true, nil, true, nil
	}

	// 2. Reject quoted relative imports (`import "../foo"` / `import "./foo"`).
	if imp.IsStr {
		modExample := "app"
		if rootManifest != nil && rootManifest.Package.Name != "" {
			modExample = rootManifest.Package.Name
		}
		return "", "", "", "", false, nil, false, fmt.Errorf("KD5003: relative quoted import %q from %s is not supported; use module-rooted dotted imports (e.g. import %s.<pkg>)", p, curPkg, modExample)
	}

	// 3. Explicit `[dependencies]` lookup (current module manifest first, then root manifest).
	rootName := pNorm
	var subSegs []string
	if idx := strings.IndexByte(pNorm, '.'); idx >= 0 {
		rootName = pNorm[:idx]
		subSegs = strings.Split(pNorm[idx+1:], ".")
	}
	lookupDep := func(m *Manifest, baseDir string) (string, string, string, *Manifest, bool, error) {
		if m == nil {
			return "", "", "", nil, false, nil
		}
		dep, found := m.Dependencies[rootName]
		if !found || dep.Path == "" {
			return "", "", "", nil, false, nil
		}
		depModRoot := dep.Path
		if !filepath.IsAbs(depModRoot) {
			depModRoot = filepath.Join(baseDir, depModRoot)
		}
		if abs, aerr := filepath.Abs(depModRoot); aerr == nil {
			depModRoot = abs
		}
		dm, merr := maybeLoadManifest(depModRoot)
		if merr != nil {
			return "", "", "", nil, false, merr
		}
		targetDir := depModRoot
		if len(subSegs) > 0 {
			targetDir = filepath.Join(append([]string{depModRoot}, subSegs...)...)
		}
		if info, serr := os.Stat(targetDir); serr != nil || !info.IsDir() {
			return "", "", "", nil, false, fmt.Errorf("KD5003: imported package %q from %s not found at %s", p, curPkg, targetDir)
		}
		realDepRoot, realTargetDir, canonPkg, verr := validateContainedDir(depModRoot, targetDir, dm, p, curPkg)
		if verr != nil {
			return "", "", "", nil, false, verr
		}
		if canonPkg == "" {
			canonPkg = pNorm
		}
		return realTargetDir, realDepRoot, canonPkg, dm, true, nil
	}

	if targetDir, depModRoot, canonPkg, dm, found, derr := lookupDep(curManifest, curModRoot); derr != nil {
		return "", "", "", "", false, nil, false, derr
	} else if found {
		return pNorm, targetDir, depModRoot, canonPkg, false, dm, true, nil
	}
	if rootManifest != nil && rootManifest != curManifest {
		if targetDir, depModRoot, canonPkg, dm, found, derr := lookupDep(rootManifest, rootDir); derr != nil {
			return "", "", "", "", false, nil, false, derr
		} else if found {
			return pNorm, targetDir, depModRoot, canonPkg, false, dm, true, nil
		}
	}

	// 4. Module-rooted dotted import (`import <module>.<subpkg>...`).
	checkModRoot := func(m *Manifest, mRoot string) (string, string, string, *Manifest, bool, error) {
		if m == nil || m.Package.Name == "" {
			return "", "", "", nil, false, nil
		}
		mName := m.Package.Name
		targetDir := ""
		if pNorm == mName {
			targetDir = mRoot
		} else if strings.HasPrefix(pNorm, mName+".") {
			sub := strings.TrimPrefix(pNorm, mName+".")
			targetDir = filepath.Join(append([]string{mRoot}, strings.Split(sub, ".")...)...)
			if info, serr := os.Stat(targetDir); serr != nil || !info.IsDir() {
				return "", "", "", nil, false, fmt.Errorf("KD5003: imported package %q from %s not found at %s", p, curPkg, targetDir)
			}
		} else {
			return "", "", "", nil, false, nil
		}
		realRoot, realTargetDir, canonPkg, verr := validateContainedDir(mRoot, targetDir, m, p, curPkg)
		if verr != nil {
			return "", "", "", nil, false, verr
		}
		if canonPkg == "" {
			canonPkg = pNorm
		}
		return realTargetDir, realRoot, canonPkg, m, true, nil
	}

	if targetDir, depModRoot, canonPkg, dm, found, merr := checkModRoot(curManifest, curModRoot); merr != nil {
		return "", "", "", "", false, nil, false, merr
	} else if found {
		return pNorm, targetDir, depModRoot, canonPkg, false, dm, true, nil
	}
	if rootManifest != nil && rootManifest != curManifest {
		if targetDir, depModRoot, canonPkg, dm, found, merr := checkModRoot(rootManifest, rootDir); merr != nil {
			return "", "", "", "", false, nil, false, merr
		} else if found {
			return pNorm, targetDir, depModRoot, canonPkg, false, dm, true, nil
		}
	}

	// 5. Built-in compiler pseudo-imports (e.g. `sys.plan9`, `sys.clock`).
	if isCompilerPseudoImport(p) || isCompilerPseudoImport(pNorm) {
		return "", "", "", "", false, nil, false, nil
	}

	return "", "", "", "", false, nil, false, fmt.Errorf("KD5003: imported package %q from %s not found (use module-rooted dotted imports)", p, curPkg)
}

func maybeLoadManifest(dir string) (*Manifest, error) {
	cand := filepath.Join(dir, DefaultManifestFile)
	if _, err := os.Stat(cand); err == nil {
		return LoadManifest(cand)
	}
	return DefaultManifest(dir), nil
}

type pkgSymInfo struct {
	mangled string
	isPub   bool
	isEnum  bool
}

var synthHelperSuffixes = []string{
	"_wire_align",
	"_wire_size",
	"_debug_fields",
	"_json_schema",
	"_state_count",
	"_is_terminal",
	"_can_transition",
	"_transition",
	"_to_json",
	"_initial",
	"_debug",
	"_eq",
}

func manglePkgPrefix(name string, used map[string]bool) string {
	base := strings.ReplaceAll(strings.ReplaceAll(name, "::", "_"), ".", "_")
	base = strings.ReplaceAll(base, "-", "_")
	if !used[base] {
		used[base] = true
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if !used[cand] {
			used[cand] = true
			return cand
		}
	}
}

func importAliasForDecl(imp *frontend.ImportDecl) string {
	if imp.Alias != "" {
		return imp.Alias
	}
	p := strings.ReplaceAll(imp.Path, "::", ".")
	if idx := strings.LastIndexByte(p, '.'); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

// resolveImportDeclPkg maps a file's ImportDecl to its loaded Package.Name in proj.
func resolveImportDeclPkg(imp *frontend.ImportDecl, curManifest, rootManifest *Manifest) string {
	p := strings.ReplaceAll(strings.TrimSpace(imp.Path), "::", ".")
	if ns, rest, ok := strings.Cut(p, "."); ok && (ns == "std" || ns == "x") {
		mod, _, _ := strings.Cut(rest, ".")
		return ns + "." + mod
	}
	return p
}

func mergeProjectASTs(proj *Project) (*frontend.File, error) {
	return mergeForTarget(proj, 0)
}

// mergeForTarget merges all resolved packages in topological dependency-first order
// into one unified *frontend.File. Non-entry packages have their top-level symbols
// isolated with unique `<pkg_mangle>__<sym>` prefixes so distinct packages can share
// identical symbol names (e.g. `storage.Open` & `raft.Open`, `wire.Header` & `raft.Header`)
// without collision, while enforcing Go-style capitalization visibility across packages.
func mergeForTarget(proj *Project, target ir.Target) (*frontend.File, error) {
	entryPkg := proj.EntryPackage
	if entryPkg == "" {
		entryPkg = proj.Manifest.Package.Name
	}
	merged := &frontend.File{
		Filename: entryPkg,
		Package:  entryPkg,
	}

	usedPrefixes := make(map[string]bool)
	pkgSyms := make(map[string]map[string]pkgSymInfo, len(proj.Packages))
	allEnums := make(map[string]bool)

	for _, lp := range proj.Packages {
		isEntry := lp.Name == entryPkg
		prefix := ""
		if !isEntry {
			prefix = manglePkgPrefix(lp.Name, usedPrefixes)
		}
		syms := make(map[string]pkgSymInfo)
		register := func(name string, pub, isEnum bool) {
			if name == "" {
				return
			}
			mangled := name
			if !isEntry {
				mangled = prefix + "__" + name
			}
			syms[name] = pkgSymInfo{mangled: mangled, isPub: frontend.IsExportedName(name), isEnum: isEnum}
			if isEnum {
				allEnums[mangled] = true
			}
		}
		for _, af := range lp.ASTs {
			for _, cd := range af.Caps {
				register(cd.Name, cd.Pub, false)
			}
			for _, cd := range af.Consts {
				register(cd.Name, cd.Pub, false)
			}
			for _, gd := range af.Globals {
				register(gd.Name, gd.Pub, false)
			}
			for _, ad := range af.Aliases {
				register(ad.Name, ad.Pub, false)
			}
			for _, sd := range af.Structs {
				register(sd.Name, sd.Pub, false)
			}
			for _, ed := range af.Enums {
				register(ed.Name, ed.Pub, true)
			}
			for _, td := range af.Traits {
				register(td.Name, td.Pub, false)
			}
			for _, ex := range af.Externs {
				register(ex.Name, ex.Pub, false)
			}
			for _, fn := range af.Funcs {
				if fn.Receiver != nil {
					continue
				}
				register(fn.Name, fn.Pub, false)
			}
		}
		pkgSyms[lp.Name] = syms
	}

	for _, lp := range proj.Packages {
		isEntry := lp.Name == entryPkg
		ownSyms := pkgSyms[lp.Name]
		for _, af := range lp.ASTs {
			importAliases := make(map[string]string)
			directImports := make(map[string]pkgSymInfo)
			for _, imp := range af.Imports {
				depPkg := resolveImportDeclPkg(imp, nil, proj.Manifest)
				depSyms, ok := pkgSyms[depPkg]
				if !ok {
					continue
				}
				alias := importAliasForDecl(imp)
				if alias != "" && alias != "_" {
					importAliases[alias] = depPkg
				}
				if len(imp.Items) > 0 {
					for _, item := range imp.Items {
						if ps, found := lookupPkgSymOrHelper(depSyms, item); found {
							if !ps.isPub {
								return nil, fmt.Errorf("cannot import unexported symbol %s.%s from package %s (capitalize first letter to export)", depPkg, item, lp.Name)
							}
							directImports[item] = ps
						}
					}
				}
			}

			if err := rewritePackageFile(af, lp.Name, !isEntry, ownSyms, importAliases, directImports, pkgSyms, allEnums, target); err != nil {
				return nil, err
			}
			// Visibility was recorded before mangling. Keep embedded functions
			// private to each build so DCE follows only reachable calls.
			if target != 0 && lp.IsStd {
				for _, fn := range af.Funcs {
					fn.Pub = false
				}
			}

			merged.Caps = append(merged.Caps, af.Caps...)
			merged.Consts = append(merged.Consts, af.Consts...)
			merged.Globals = append(merged.Globals, af.Globals...)
			merged.Aliases = append(merged.Aliases, af.Aliases...)
			merged.Structs = append(merged.Structs, af.Structs...)
			merged.Enums = append(merged.Enums, af.Enums...)
			merged.Traits = append(merged.Traits, af.Traits...)
			merged.Impls = append(merged.Impls, af.Impls...)
			merged.Externs = append(merged.Externs, af.Externs...)
			merged.Funcs = append(merged.Funcs, af.Funcs...)
			if isEntry {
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

func lookupPkgSymOrHelper(syms map[string]pkgSymInfo, name string) (pkgSymInfo, bool) {
	if ps, ok := syms[name]; ok {
		return ps, true
	}
	for _, suf := range synthHelperSuffixes {
		if strings.HasSuffix(name, suf) {
			base := strings.TrimSuffix(name, suf)
			if ps, ok := syms[base]; ok {
				return pkgSymInfo{mangled: ps.mangled + suf, isPub: ps.isPub}, true
			}
		}
	}
	return pkgSymInfo{}, false
}

func isIntrinsicNS(s string) bool {
	switch s {
	case "sys.plan9", "sys.clock", "sys::plan9", "sys::clock", "simd", "std.simd", "std::simd",
		"io", "fmt", "gpu", "sys.gpu", "sys::gpu", "dom", "sys.dom", "sys::dom", "net", "sys.net", "sys::net",
		"cells", "arena", "OpenMode", "wire", "plan9", "clock", "os", "fs", "rand", "atomic",
		"mem", "disk", "cancel", "p9", "str", "math", "money", "memfs", "simclock", "verify":
		return true
	}
	return false
}

func rewritePackageFile(
	f *frontend.File,
	curPkg string,
	mangleOwn bool,
	ownSyms map[string]pkgSymInfo,
	importAliases map[string]string,
	directImports map[string]pkgSymInfo,
	pkgSyms map[string]map[string]pkgSymInfo,
	allEnums map[string]bool,
	target ir.Target,
) error {
	var firstErr error
	setErr := func(err error) {
		if firstErr == nil && err != nil {
			firstErr = err
		}
	}

	resolveQualified := func(scope, sym string) (string, bool) {
		depPkg, ok := importAliases[scope]
		if !ok {
			return "", false
		}
		depSyms := pkgSyms[depPkg]
		if ps, found := lookupPkgSymOrHelper(depSyms, sym); found {
			if !ps.isPub {
				setErr(fmt.Errorf("cannot access unexported symbol %s.%s from package %s (capitalize first letter to export)", scope, sym, curPkg))
				return "", false
			}
			return ps.mangled, true
		}
		// Lowercase intrinsic calls such as math.sqrt belong to the
		// frontend. A missing library export must not become a host call.
		if isIntrinsicNS(scope) && !frontend.IsExportedName(sym) {
			return "", false
		}
		if target != 0 && embedded.IsImport(depPkg) {
			setErr(fmt.Errorf("package %s has no symbol %s.%s", depPkg, scope, sym))
		}
		return "", false
	}

	resolveUnqualified := func(name string, shadowed map[string]bool) (string, bool) {
		if shadowed[name] {
			return "", false
		}
		if mangleOwn {
			if ps, ok := lookupPkgSymOrHelper(ownSyms, name); ok {
				return ps.mangled, true
			}
		}
		if ps, ok := directImports[name]; ok {
			return ps.mangled, true
		}
		return "", false
	}

	resolveTypeName := func(raw string) string {
		if raw == "" {
			return ""
		}
		norm := strings.ReplaceAll(raw, "::", ".")
		if idx := strings.LastIndexByte(norm, '.'); idx >= 0 {
			scope := norm[:idx]
			sym := norm[idx+1:]
			if m, ok := resolveQualified(scope, sym); ok {
				return m
			}
			return raw
		}
		if m, ok := resolveUnqualified(raw, nil); ok {
			return m
		}
		return raw
	}

	var rwType func(tr *frontend.TypeRef)
	rwType = func(tr *frontend.TypeRef) {
		if tr == nil {
			return
		}
		if tr.Kind == "named" || tr.Kind == "generic" {
			tr.Name = resolveTypeName(tr.Name)
		}
		rwType(tr.Elem)
		for _, a := range tr.Args {
			rwType(a)
		}
		if tr.ErrUnion != nil {
			for _, et := range tr.ErrUnion.ErrTypes {
				rwType(et)
			}
		}
	}

	cloneShadow := func(s map[string]bool) map[string]bool {
		out := make(map[string]bool, len(s)+4)
		for k, v := range s {
			out[k] = v
		}
		return out
	}

	var addPatBindings func(p frontend.MatchPattern, s map[string]bool)
	addPatBindings = func(p frontend.MatchPattern, s map[string]bool) {
		if p.Ident != "" && p.Ident != "_" {
			s[p.Ident] = true
		}
		for _, b := range p.Bindings {
			if b != "" && b != "_" {
				s[b] = true
			}
		}
		for _, alt := range p.Alts {
			addPatBindings(alt, s)
		}
	}

	var rwPattern func(p *frontend.MatchPattern)
	rwPattern = func(p *frontend.MatchPattern) {
		if p.EnumName != "" {
			p.EnumName = resolveTypeName(p.EnumName)
		}
		for i := range p.Alts {
			rwPattern(&p.Alts[i])
		}
	}

	var rwExpr func(e frontend.Expr, sh map[string]bool) frontend.Expr
	var rwBlock func(b *frontend.Block, sh map[string]bool)
	var rwStmt func(st frontend.Stmt, sh map[string]bool)

	rwExpr = func(e frontend.Expr, sh map[string]bool) frontend.Expr {
		if e == nil {
			return nil
		}
		switch x := e.(type) {
		case *frontend.IdentExpr:
			if m, ok := resolveUnqualified(x.Name, sh); ok {
				return &frontend.IdentExpr{Pos: x.Pos, Name: m}
			}
			return x
		case *frontend.ScopedIdentExpr:
			if !sh[x.Scope] {
				if m, ok := resolveQualified(x.Scope, x.Name); ok {
					return &frontend.IdentExpr{Pos: x.Pos, Name: m}
				}
				if strings.Contains(x.Scope, "::") || strings.Contains(x.Scope, ".") {
					norm := strings.ReplaceAll(x.Scope, "::", ".")
					if idx := strings.IndexByte(norm, '.'); idx >= 0 {
						alias := norm[:idx]
						rest := norm[idx+1:]
						if !sh[alias] {
							if m, ok := resolveQualified(alias, rest); ok && allEnums[m] {
								return &frontend.ScopedIdentExpr{Pos: x.Pos, Scope: m, Name: x.Name}
							}
						}
					}
				}
				if mangleOwn {
					if ps, ok := ownSyms[x.Scope]; ok && ps.isEnum {
						x.Scope = ps.mangled
					}
				}
			}
			return x
		case *frontend.FieldExpr:
			if ident, ok := x.Target.(*frontend.IdentExpr); ok && !sh[ident.Name] {
				if m, ok := resolveQualified(ident.Name, x.Field); ok {
					return &frontend.IdentExpr{Pos: x.Pos, Name: m}
				}
			}
			x.Target = rwExpr(x.Target, sh)
			return x
		case *frontend.UnaryExpr:
			x.Operand = rwExpr(x.Operand, sh)
		case *frontend.BinaryExpr:
			x.Left = rwExpr(x.Left, sh)
			x.Right = rwExpr(x.Right, sh)
		case *frontend.CastExpr:
			x.Value = rwExpr(x.Value, sh)
			rwType(x.TypeRef)
		case *frontend.CallExpr:
			x.Callee = rwExpr(x.Callee, sh)
			for i, a := range x.Args {
				x.Args[i] = rwExpr(a, sh)
			}
		case *frontend.IndexExpr:
			x.Target = rwExpr(x.Target, sh)
			x.Index = rwExpr(x.Index, sh)
		case *frontend.SliceExpr:
			x.Target = rwExpr(x.Target, sh)
			x.Start = rwExpr(x.Start, sh)
			x.End = rwExpr(x.End, sh)
		case *frontend.TryExpr:
			x.Operand = rwExpr(x.Operand, sh)
		case *frontend.RecvExpr:
			x.Channel = rwExpr(x.Channel, sh)
		case *frontend.ChanExpr:
			rwType(x.ElemType)
			x.Capacity = rwExpr(x.Capacity, sh)
		case *frontend.StructLitExpr:
			x.TypeName = resolveTypeName(x.TypeName)
			for i := range x.Fields {
				x.Fields[i].Value = rwExpr(x.Fields[i].Value, sh)
			}
		case *frontend.ArrayLitExpr:
			for i, el := range x.Elems {
				x.Elems[i] = rwExpr(el, sh)
			}
		case *frontend.ParenExpr:
			x.Inner = rwExpr(x.Inner, sh)
		case *frontend.IfExpr:
			x.Cond = rwExpr(x.Cond, sh)
			rwBlock(x.Then, cloneShadow(sh))
			if x.Else != nil {
				rwStmt(x.Else, cloneShadow(sh))
			}
		case *frontend.MatchExpr:
			x.Scrutinee = rwExpr(x.Scrutinee, sh)
			for i := range x.Arms {
				rwPattern(&x.Arms[i].Pattern)
				armSh := cloneShadow(sh)
				addPatBindings(x.Arms[i].Pattern, armSh)
				x.Arms[i].Guard = rwExpr(x.Arms[i].Guard, armSh)
				rwBlock(x.Arms[i].Block, armSh)
				x.Arms[i].Expr = rwExpr(x.Arms[i].Expr, armSh)
			}
		case *frontend.ParExpr:
			rwBlock(x.Body, cloneShadow(sh))
		case *frontend.IntrinsicExpr:
			x.TypeName = resolveTypeName(x.TypeName)
			rwType(x.TypeRef)
			x.Arg = rwExpr(x.Arg, sh)
		}
		return e
	}

	rwStmt = func(st frontend.Stmt, sh map[string]bool) {
		if st == nil {
			return
		}
		switch s := st.(type) {
		case *frontend.LetStmt:
			rwType(s.TypeRef)
			s.Value = rwExpr(s.Value, sh)
			if s.Name != "" && s.Name != "_" {
				sh[s.Name] = true
			}
		case *frontend.GuardStmt:
			s.Cond = rwExpr(s.Cond, sh)
			rwBlock(s.Else, cloneShadow(sh))
		case *frontend.ReturnStmt:
			s.Value = rwExpr(s.Value, sh)
		case *frontend.FailStmt:
			s.Value = rwExpr(s.Value, sh)
		case *frontend.DeferStmt:
			rwBlock(s.Body, cloneShadow(sh))
			s.Expr = rwExpr(s.Expr, sh)
		case *frontend.ArenaStmt:
			s.Capacity = rwExpr(s.Capacity, sh)
			ash := cloneShadow(sh)
			if s.Name != "" && s.Name != "_" {
				ash[s.Name] = true
			}
			rwBlock(s.Body, ash)
		case *frontend.RforkStmt:
			s.Flags = rwExpr(s.Flags, sh)
			rwBlock(s.Body, cloneShadow(sh))
		case *frontend.MountStmt:
			s.Source = rwExpr(s.Source, sh)
			s.Target = rwExpr(s.Target, sh)
			s.Flags = rwExpr(s.Flags, sh)
		case *frontend.WhileStmt:
			s.Cond = rwExpr(s.Cond, sh)
			rwBlock(s.Body, cloneShadow(sh))
		case *frontend.ForStmt:
			s.Start = rwExpr(s.Start, sh)
			s.End = rwExpr(s.End, sh)
			s.Iter = rwExpr(s.Iter, sh)
			fsh := cloneShadow(sh)
			if s.Index != "" && s.Index != "_" {
				fsh[s.Index] = true
			}
			if s.Item != "" && s.Item != "_" {
				fsh[s.Item] = true
			}
			rwBlock(s.Body, fsh)
		case *frontend.AssignStmt:
			s.Target = rwExpr(s.Target, sh)
			s.Value = rwExpr(s.Value, sh)
		case *frontend.SendStmt:
			s.Channel = rwExpr(s.Channel, sh)
			s.Value = rwExpr(s.Value, sh)
		case *frontend.AltStmt:
			for i := range s.Arms {
				s.Arms[i].Channel = rwExpr(s.Arms[i].Channel, sh)
				s.Arms[i].Value = rwExpr(s.Arms[i].Value, sh)
				s.Arms[i].TimeoutDur = rwExpr(s.Arms[i].TimeoutDur, sh)
				ash := cloneShadow(sh)
				if s.Arms[i].Binding != "" && s.Arms[i].Binding != "_" {
					ash[s.Arms[i].Binding] = true
				}
				rwBlock(s.Arms[i].Body, ash)
			}
		case *frontend.IfExpr:
			rwExpr(s, sh)
		case *frontend.MatchExpr:
			rwExpr(s, sh)
		case *frontend.ParExpr:
			rwBlock(s.Body, cloneShadow(sh))
		case *frontend.Block:
			rwBlock(s, cloneShadow(sh))
		case *frontend.ExprStmt:
			s.Expr = rwExpr(s.Expr, sh)
		}
	}

	rwBlock = func(b *frontend.Block, sh map[string]bool) {
		if b == nil {
			return
		}
		for _, st := range b.Stmts {
			rwStmt(st, sh)
		}
		b.Tail = rwExpr(b.Tail, sh)
	}

	rwFn := func(fn *frontend.FnDecl, mangleName bool) {
		sh := make(map[string]bool)
		if mangleName && fn.Receiver == nil {
			if ps, ok := ownSyms[fn.Name]; ok {
				fn.Name = ps.mangled
			}
		}
		if fn.Receiver != nil {
			rwType(fn.Receiver.TypeRef)
			if fn.Receiver.Name != "" && fn.Receiver.Name != "_" {
				sh[fn.Receiver.Name] = true
			}
		}
		for i := range fn.Params {
			rwType(fn.Params[i].TypeRef)
			if fn.Params[i].Name != "" && fn.Params[i].Name != "_" {
				sh[fn.Params[i].Name] = true
			}
		}
		rwType(fn.RetType)
		rwBlock(fn.Body, sh)
	}

	// Rename own declarations & rewrite all type/expression references.
	for _, c := range f.Caps {
		if mangleOwn {
			if ps, ok := ownSyms[c.Name]; ok {
				c.Name = ps.mangled
			}
		}
		for i := range c.Entries {
			rwType(c.Entries[i].TypeRef)
		}
	}
	for _, c := range f.Consts {
		if mangleOwn {
			if ps, ok := ownSyms[c.Name]; ok {
				c.Name = ps.mangled
			}
		}
		rwType(c.TypeRef)
		c.Value = rwExpr(c.Value, nil)
	}
	for _, g := range f.Globals {
		if mangleOwn {
			if ps, ok := ownSyms[g.Name]; ok {
				g.Name = ps.mangled
			}
		}
		rwType(g.TypeRef)
		g.Value = rwExpr(g.Value, nil)
	}
	for _, a := range f.Aliases {
		if mangleOwn {
			if ps, ok := ownSyms[a.Name]; ok {
				a.Name = ps.mangled
			}
		}
		rwType(a.TypeRef)
	}
	for _, s := range f.Structs {
		if mangleOwn {
			if ps, ok := ownSyms[s.Name]; ok {
				s.Name = ps.mangled
			}
		}
		for i := range s.Fields {
			rwType(s.Fields[i].TypeRef)
			s.Fields[i].Default = rwExpr(s.Fields[i].Default, nil)
		}
	}
	for _, e := range f.Enums {
		if mangleOwn {
			if ps, ok := ownSyms[e.Name]; ok {
				e.Name = ps.mangled
			}
		}
		for i := range e.Variants {
			for _, tt := range e.Variants[i].TupleTypes {
				rwType(tt)
			}
			for j := range e.Variants[i].RecordFields {
				rwType(e.Variants[i].RecordFields[j].TypeRef)
			}
		}
	}
	for _, tr := range f.Traits {
		if mangleOwn {
			if ps, ok := ownSyms[tr.Name]; ok {
				tr.Name = ps.mangled
			}
		}
		for _, m := range tr.Methods {
			rwFn(m, false)
		}
	}
	for _, im := range f.Impls {
		rwType(im.Trait)
		rwType(im.Target)
		for _, m := range im.Methods {
			rwFn(m, false)
		}
	}
	for _, ex := range f.Externs {
		if mangleOwn {
			if ps, ok := ownSyms[ex.Name]; ok {
				ex.Name = ps.mangled
			}
		}
		for i := range ex.Params {
			rwType(ex.Params[i].TypeRef)
		}
		rwType(ex.RetType)
	}
	for _, fn := range f.Funcs {
		rwFn(fn, mangleOwn)
	}
	for _, v := range f.Verifies {
		sh := make(map[string]bool)
		for i := range v.Params {
			rwType(v.Params[i].TypeRef)
			if v.Params[i].Name != "" && v.Params[i].Name != "_" {
				sh[v.Params[i].Name] = true
			}
		}
		rwBlock(v.Body, sh)
	}
	return firstErr
}
