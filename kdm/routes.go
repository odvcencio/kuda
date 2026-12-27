package kdm

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// RouteEntry represents one compiled .kdm page, layout, or 404 route inside a RouteTree.
type RouteEntry struct {
	URLPattern string
	Segments   []string
	FilePath   string
	RelPath    string
	DirKey     string
	IsDynamic  bool
	ParamNames []string
	IsLayout   bool
	IsNotFound bool
	Component  string
	Program    *Program
	Source     []byte
	Actions    []*ActionDecl
	Islands    []*IslandArtifact
}

// RouteMatch holds the resolved route, ancestor layout, extracted URL params,
// and HTTP status (200 or 404) returned by RouteTree.Match.
type RouteMatch struct {
	Route  *RouteEntry
	Layout *RouteEntry
	Params map[string]string
	Status int
}

// SiteVerifyReport aggregates formal verification proofs across every route's
// @island components.
type SiteVerifyReport struct {
	Verified    bool                     `json:"verified"`
	Routes      map[string]*VerifyReport `json:"routes"`
	Receipts    map[string]ProofReceipt  `json:"receipts"`
	Diagnostics []Diagnostic             `json:"diagnostics,omitempty"`
}

// RouteTree is a zero-config file-based multi-page .kdm router discovered from a directory.
type RouteTree struct {
	Dir      string
	Routes   []*RouteEntry
	Layouts  map[string]*RouteEntry
	NotFound *RouteEntry
	Actions  map[string]*ActionDecl
	Islands  map[string]*IslandArtifact
	Assets   map[string][]byte // e.g. "/assets/Checkout.wasm" -> raw freestanding .wasm bytes
}

// LoadRoutesDir walks dir, compiles every .kdm file, discovers layout.kdm,
// index.kdm, static pages, dynamic [param].kdm routes, and optional 404.kdm,
// and builds all @action definitions and freestanding < 2 KiB @island WASM bundles.
func LoadRoutesDir(dir string) (*RouteTree, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("kdm routes: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("kdm routes: %s is not a directory", dir)
	}

	tree := &RouteTree{
		Dir:     dir,
		Layouts: make(map[string]*RouteEntry),
		Actions: make(map[string]*ActionDecl),
		Islands: make(map[string]*IslandArtifact),
		Assets:  make(map[string][]byte),
	}

	var kdmPaths []string
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			base := d.Name()
			if base != "." && (strings.HasPrefix(base, ".") || base == "node_modules" || base == "components") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".kdm") {
			kdmPaths = append(kdmPaths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("kdm routes: walk %s: %w", dir, err)
	}
	sort.Strings(kdmPaths)

	for _, fullPath := range kdmPaths {
		src, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("kdm routes: read %s: %w", fullPath, err)
		}
		rel, err := filepath.Rel(dir, fullPath)
		if err != nil {
			return nil, err
		}
		relSlash := filepath.ToSlash(rel)
		prog, diags, err := CompileWithOptions(relSlash, src, CompileOptions{
			BaseDir: filepath.Dir(fullPath),
			RootDir: dir,
		})
		if err != nil || HasErrors(diags) {
			return nil, fmt.Errorf("kdm routes: compile %s: %s", relSlash, RenderDiagnostics(diags))
		}
		bundle, err := CompileBundle(prog)
		if err != nil {
			return nil, fmt.Errorf("kdm routes: bundle %s: %w", relSlash, err)
		}

		entryComp := pickEntryComponent(prog)
		if entryComp == "" {
			return nil, fmt.Errorf("kdm routes: %s declares no components", relSlash)
		}
		dirKey := filepath.ToSlash(filepath.Dir(rel))
		if dirKey == "." {
			dirKey = ""
		}

		entry := &RouteEntry{
			FilePath:  fullPath,
			RelPath:   relSlash,
			DirKey:    dirKey,
			Component: entryComp,
			Program:   prog,
			Source:    src,
			Actions:   prog.File.Actions,
			Islands:   bundle.Islands,
		}

		for _, act := range entry.Actions {
			if _, dup := tree.Actions[act.Name]; dup {
				return nil, fmt.Errorf("kdm routes: duplicate @action %q in %s", act.Name, relSlash)
			}
			tree.Actions[act.Name] = act
		}
		for _, isl := range bundle.Islands {
			tree.Islands[isl.Name] = isl
			tree.Assets["/assets/"+isl.Name+".wasm"] = isl.Wasm
		}

		baseNoExt := strings.TrimSuffix(filepath.Base(relSlash), ".kdm")
		switch baseNoExt {
		case "layout":
			entry.IsLayout = true
			tree.Layouts[dirKey] = entry
		case "404":
			entry.IsNotFound = true
			tree.NotFound = entry
		default:
			pattern, segs, paramNames, isDyn := buildRoutePattern(relSlash)
			entry.URLPattern = pattern
			entry.Segments = segs
			entry.ParamNames = paramNames
			entry.IsDynamic = isDyn
			tree.Routes = append(tree.Routes, entry)
		}
	}

	// Sort static routes before dynamic routes, then lexicographically by pattern.
	sort.Slice(tree.Routes, func(i, j int) bool {
		a, b := tree.Routes[i], tree.Routes[j]
		if a.IsDynamic != b.IsDynamic {
			return !a.IsDynamic
		}
		if len(a.Segments) != len(b.Segments) {
			return len(a.Segments) < len(b.Segments)
		}
		return a.URLPattern < b.URLPattern
	})
	return tree, nil
}

// Match resolves urlPath against static routes first, then dynamic [param] routes,
// falling back to 404.kdm (Status=404) when present.
func (t *RouteTree) Match(urlPath string) (*RouteMatch, bool) {
	if t == nil {
		return nil, false
	}
	clean := normalizeURLPath(urlPath)
	reqSegs := splitURLSegments(clean)

	for _, r := range t.Routes {
		if params, ok := matchRouteSegments(r.Segments, reqSegs); ok {
			return &RouteMatch{
				Route:  r,
				Layout: t.findLayout(r.DirKey),
				Params: params,
				Status: 200,
			}, true
		}
	}
	if t.NotFound != nil {
		return &RouteMatch{
			Route:  t.NotFound,
			Layout: t.findLayout(t.NotFound.DirKey),
			Params: map[string]string{},
			Status: 404,
		}, false
	}
	return nil, false
}

// VerifyAll formally verifies every @island component across all routes, layouts, and 404.kdm.
func (t *RouteTree) VerifyAll(opts ...VerifyOptions) *SiteVerifyReport {
	rep := &SiteVerifyReport{
		Verified: true,
		Routes:   make(map[string]*VerifyReport),
		Receipts: make(map[string]ProofReceipt),
	}
	if t == nil {
		return rep
	}
	var allEntries []*RouteEntry
	allEntries = append(allEntries, t.Routes...)
	for _, l := range t.Layouts {
		allEntries = append(allEntries, l)
	}
	if t.NotFound != nil {
		allEntries = append(allEntries, t.NotFound)
	}
	sort.Slice(allEntries, func(i, j int) bool { return allEntries[i].RelPath < allEntries[j].RelPath })

	baseOpt := normalizeVerifyOptions(opts)
	for _, entry := range allEntries {
		if entry.Program.Stats.Islands == 0 {
			continue
		}
		entryOpt := baseOpt
		if len(entry.Islands) > 0 {
			wmap := make(map[string]*IslandArtifact, len(entry.Islands))
			for _, isl := range entry.Islands {
				wmap[isl.Name] = isl
			}
			entryOpt.WasmArtifacts = wmap
		}
		vrep := VerifyProgram(entry.Program, entry.Source, entryOpt)
		rep.Routes[entry.RelPath] = vrep
		rep.Diagnostics = append(rep.Diagnostics, vrep.Diagnostics...)
		for _, cp := range vrep.Components {
			rep.Receipts[entry.RelPath+":"+cp.Component] = cp.Receipt
		}
		if !vrep.Verified {
			rep.Verified = false
		}
	}
	return rep
}

// RenderRoute renders the matched route (or 404.kdm) wrapped inside its nearest
// ancestor layout.kdm via <Slot />, injecting route params into Props and CSRFToken
// into progressive <Form> elements.
func (t *RouteTree) RenderRoute(w io.Writer, urlPath string, opts PageOptions) (*PageResult, error) {
	match, _ := t.Match(urlPath)
	if match == nil || match.Route == nil {
		return nil, fmt.Errorf("kdm routes: no route or 404.kdm for %q", urlPath)
	}
	route := match.Route
	props := make(Props, len(match.Params)+1)
	paramFields := make(map[string]Value, len(match.Params))
	for k, v := range match.Params {
		props[k] = StrVal(v)
		paramFields[k] = StrVal(v)
	}
	props["params"] = StructVal(paramFields)

	pageOpts := opts
	if len(route.Islands) > 0 {
		pageOpts.HasIslands = true
		if pageOpts.WasmURL == "" {
			pageOpts.WasmURL = "/assets/" + route.Islands[0].Name + ".wasm"
		}
		if pageOpts.WasmSRI == "" {
			pageOpts.WasmSRI = route.Islands[0].SRI
		}
		if pageOpts.ClientWasmBytes == 0 {
			for _, isl := range route.Islands {
				pageOpts.ClientWasmBytes += isl.WasmBytes
			}
		}
	}

	if match.Layout == nil {
		return RenderPage(w, route.Program, route.Component, props, pageOpts)
	}

	// Render child route into a pre-escaped slot plan wrapped by layout.kdm.
	var childBuf bytes.Buffer
	if err := RenderSSR(&childBuf, route.Program, route.Component, props, &SSROptions{CSRFToken: opts.CSRFToken}); err != nil {
		return nil, fmt.Errorf("kdm routes: render %s: %w", route.RelPath, err)
	}
	pageOpts.DefaultSlot = &ComponentPlan{Chunks: [][]byte{childBuf.Bytes()}}
	if route.Program.AllCSS != "" {
		pageOpts.ExtraCSS = pageOpts.ExtraCSS + route.Program.AllCSS
	}
	if match.Layout.Program.Stats.Islands > 0 {
		pageOpts.HasIslands = true
	}
	return RenderPage(w, match.Layout.Program, match.Layout.Component, props, pageOpts)
}

func (t *RouteTree) findLayout(dirKey string) *RouteEntry {
	cur := dirKey
	for {
		if l, ok := t.Layouts[cur]; ok {
			return l
		}
		if cur == "" {
			return nil
		}
		parent := filepath.ToSlash(filepath.Dir(cur))
		if parent == "." || parent == cur {
			cur = ""
		} else {
			cur = parent
		}
	}
}

func pickEntryComponent(prog *Program) string {
	for _, name := range prog.Order {
		if prog.Components[name].Pub {
			return name
		}
	}
	if len(prog.Order) > 0 {
		return prog.Order[0]
	}
	return ""
}

func buildRoutePattern(relSlash string) (pattern string, segs []string, paramNames []string, isDynamic bool) {
	trimmed := strings.TrimSuffix(relSlash, ".kdm")
	rawSegs := strings.Split(trimmed, "/")
	var patSegs []string
	for _, seg := range rawSegs {
		if seg == "" || seg == "index" {
			continue
		}
		if strings.HasPrefix(seg, "[") && strings.HasSuffix(seg, "]") && len(seg) > 2 {
			param := seg[1 : len(seg)-1]
			isDynamic = true
			paramNames = append(paramNames, param)
			segs = append(segs, ":"+param)
			patSegs = append(patSegs, ":"+param)
		} else {
			segs = append(segs, seg)
			patSegs = append(patSegs, seg)
		}
	}
	if len(patSegs) == 0 {
		return "/", nil, nil, false
	}
	return "/" + strings.Join(patSegs, "/"), segs, paramNames, isDynamic
}

func normalizeURLPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func splitURLSegments(clean string) []string {
	if clean == "/" || clean == "" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(clean, "/"), "/")
}

func matchRouteSegments(pattern, req []string) (map[string]string, bool) {
	if len(pattern) != len(req) {
		return nil, false
	}
	var params map[string]string
	for i := range pattern {
		ps := pattern[i]
		if strings.HasPrefix(ps, ":") {
			if params == nil {
				params = make(map[string]string)
			}
			params[ps[1:]] = req[i]
		} else if ps != req[i] {
			return nil, false
		}
	}
	return params, true
}
