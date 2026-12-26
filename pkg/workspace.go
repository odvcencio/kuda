package pkg

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// Workspace represents a loaded multi-member `[workspace]` Kuda project.
type Workspace struct {
	RootDir      string
	ManifestPath string
	Manifest     *Manifest
	Members      []*Project
	MemberByName map[string]*Project
	Order        []string
	CacheDir     string
}

// WorkspaceResult captures the compiled IR modules and cache hits for a workspace build.
type WorkspaceResult struct {
	Workspace *Workspace
	Modules   map[string]*ir.Module
	CacheHits map[string]bool
	Order     []string
	Elapsed   time.Duration
}

// LoadWorkspace reads a workspace root `kuda.toml`, loads every declared member
// project, enforces unique member names, detects inter-member dependency cycles,
// and computes a deterministic topological build order.
func LoadWorkspace(dirOrManifest string) (*Workspace, error) {
	info, err := os.Stat(dirOrManifest)
	if err != nil {
		return nil, fmt.Errorf("stat workspace %s: %w", dirOrManifest, err)
	}

	var rootDir, manifestPath string
	if info.IsDir() {
		rootDir = dirOrManifest
		manifestPath = filepath.Join(rootDir, DefaultManifestFile)
	} else {
		manifestPath = dirOrManifest
		rootDir = filepath.Dir(dirOrManifest)
	}

	absRoot, err := filepath.Abs(rootDir)
	if err == nil {
		rootDir = absRoot
	}
	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	if len(manifest.Workspace.Members) == 0 {
		return nil, fmt.Errorf("manifest %s does not define [workspace].members", manifestPath)
	}

	ws := &Workspace{
		RootDir:      rootDir,
		ManifestPath: manifestPath,
		Manifest:     manifest,
		MemberByName: make(map[string]*Project, len(manifest.Workspace.Members)),
		CacheDir:     filepath.Join(rootDir, ".kuda", "cache"),
	}

	memberByDir := make(map[string]string, len(manifest.Workspace.Members))
	for _, rel := range manifest.Workspace.Members {
		rel = strings.TrimSpace(rel)
		if rel == "" {
			return nil, fmt.Errorf("workspace %s contains an empty member path", manifestPath)
		}
		memberDir := rel
		if !filepath.IsAbs(memberDir) {
			memberDir = filepath.Join(rootDir, memberDir)
		}
		absMember, err := filepath.Abs(memberDir)
		if err == nil {
			memberDir = absMember
		}
		proj, err := LoadProject(memberDir)
		if err != nil {
			return nil, fmt.Errorf("load workspace member %q: %w", rel, err)
		}
		name := proj.Manifest.Package.Name
		if prev, exists := ws.MemberByName[name]; exists {
			return nil, fmt.Errorf("KD5011: duplicate workspace member name %q (%s and %s)", name, prev.RootDir, proj.RootDir)
		}
		ws.MemberByName[name] = proj
		memberByDir[proj.RootDir] = name
		ws.Members = append(ws.Members, proj)
	}

	// Build inter-member dependency edges from both resolved packages and manifest paths.
	deps := make(map[string][]string, len(ws.Members))
	for _, proj := range ws.Members {
		name := proj.Manifest.Package.Name
		seen := make(map[string]bool)
		addEdge := func(depName string) {
			if depName == "" || depName == name || seen[depName] {
				return
			}
			if _, isMember := ws.MemberByName[depName]; isMember {
				seen[depName] = true
				deps[name] = append(deps[name], depName)
			}
		}
		for _, lp := range proj.Packages {
			if lp.IsStd || lp.Name == name {
				continue
			}
			addEdge(lp.Name)
			if mName, ok := memberByDir[lp.RootDir]; ok {
				addEdge(mName)
			}
		}
		for depName, dep := range proj.Manifest.Dependencies {
			addEdge(depName)
			if dep.Path != "" {
				depDir := dep.Path
				if !filepath.IsAbs(depDir) {
					depDir = filepath.Join(proj.RootDir, depDir)
				}
				if absDep, err := filepath.Abs(depDir); err == nil {
					if mName, ok := memberByDir[absDep]; ok {
						addEdge(mName)
					}
				}
			}
		}
		sort.Strings(deps[name])
	}

	// Deterministic 3-color topological sort.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(ws.Members))
	var stack []string
	var visit func(string) error
	visit = func(name string) error {
		switch color[name] {
		case visited:
			return nil
		case visiting:
			start := 0
			for i, s := range stack {
				if s == name {
					start = i
					break
				}
			}
			cycle := append(append([]string(nil), stack[start:]...), name)
			return fmt.Errorf("KD5001: workspace dependency cycle detected: %s", strings.Join(cycle, " -> "))
		}
		color[name] = visiting
		stack = append(stack, name)
		for _, dep := range deps[name] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		color[name] = visited
		ws.Order = append(ws.Order, name)
		return nil
	}

	memberNames := make([]string, 0, len(ws.MemberByName))
	for name := range ws.MemberByName {
		memberNames = append(memberNames, name)
	}
	sort.Strings(memberNames)
	for _, name := range memberNames {
		if err := visit(name); err != nil {
			return nil, err
		}
	}

	// Order ws.Members to match topological ws.Order.
	ordered := make([]*Project, len(ws.Order))
	for i, name := range ws.Order {
		ordered[i] = ws.MemberByName[name]
	}
	ws.Members = ordered
	return ws, nil
}

// CompileWorkspace loads and compiles every member in topological dependency order,
// sharing a single `.kuda/cache/` directory rooted at the workspace.
func CompileWorkspace(dirOrManifest string, opts ...Options) (*WorkspaceResult, error) {
	t0 := time.Now()
	ws, err := LoadWorkspace(dirOrManifest)
	if err != nil {
		return nil, err
	}

	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.CacheDir == "" {
		opt.CacheDir = ws.CacheDir
	}

	res := &WorkspaceResult{
		Workspace: ws,
		Modules:   make(map[string]*ir.Module, len(ws.Order)),
		CacheHits: make(map[string]bool, len(ws.Order)),
		Order:     append([]string(nil), ws.Order...),
	}

	for _, name := range ws.Order {
		member := ws.MemberByName[name]
		mod, compiledProj, err := compileEntry(member.RootDir, opt)
		if err != nil {
			return nil, fmt.Errorf("compile workspace member %q: %w", name, err)
		}
		res.Modules[name] = mod
		res.CacheHits[name] = compiledProj.CacheHit
		ws.MemberByName[name] = compiledProj
	}
	res.Elapsed = time.Since(t0)
	return res, nil
}
