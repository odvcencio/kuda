package lsp

import (
	"fmt"
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
)

type PrepareRenameResult struct {
	Range       Range  `json:"range"`
	Placeholder string `json:"placeholder"`
}

type SymbolInformation struct {
	Name          string   `json:"name"`
	Kind          int      `json:"kind"`
	Location      Location `json:"location"`
	ContainerName string   `json:"containerName,omitempty"`
}

type resolvedTarget struct {
	isLocal  bool
	name     string
	docURI   string
	docPath  string
	fnStartB uint32
	fnEndB   uint32
	decl     *check.DeclHIR
}

func (s *Server) resolveTargetAtLocked(doc *openDoc, pos Position) (*resolvedTarget, *gts.Node, error) {
	w := walk.NewWalker(s.lang, doc.tree.Source())
	node := identNodeAtUTF16(doc, pos, w)
	if node == nil {
		return nil, nil, nil
	}
	ident := w.Text(node)

	// 1. Scoped or qualified identifier (`pkg.func` or `Enum.Variant`).
	if parent := node.Parent(); parent != nil {
		pt := w.Type(parent)
		if pt == "scoped_identifier" || pt == "field_expr" {
			var sc, nm *gts.Node
			if pt == "scoped_identifier" {
				sc, nm = w.Field(parent, "scope"), w.Field(parent, "name")
			} else {
				sc, nm = w.Field(parent, "target"), w.Field(parent, "field")
			}
			if nm == node && sc != nil {
				scopeStr := strings.TrimSpace(w.Text(sc))
				isLocalShadow := false
				if pt == "field_expr" && w.Type(sc) == "identifier" {
					if fnNode := curEnclosingDecl(node, w); fnNode != nil {
						if defNode, _ := findLocalInFn(fnNode, scopeStr, sc.StartByte(), w); defNode != nil {
							isLocalShadow = true
						}
					}
				}
				if !isLocalShadow {
					if target := s.resolveScopeExportLocked(doc.path, scopeStr, ident); target != nil {
						return &resolvedTarget{name: target.Name, decl: target}, node, nil
					}
				}
				if pt == "scoped_identifier" {
					return nil, node, nil
				}
			}
		}
	}

	// 2. Skip struct field accesses when resolving standalone identifiers.
	if parent := node.Parent(); parent != nil {
		if (w.Type(parent) == "field_expr" && w.Field(parent, "field") == node) ||
			(w.Type(parent) == "field_init" && w.Field(parent, "name") == node) {
			return nil, node, nil
		}
	}

	// 3. Direct top-level declaration name in this file.
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		for _, d := range fi.Decls {
			if d.Name == ident && node.StartByte() >= d.NameByte && node.EndByte() <= d.NameEndB {
				return &resolvedTarget{name: d.Name, decl: d}, node, nil
			}
		}
	}

	// 4. Local binding inside the enclosing function/test/verify.
	if fnNode := curEnclosingDecl(node, w); fnNode != nil {
		if defNode, _ := findLocalInFn(fnNode, ident, node.StartByte(), w); defNode != nil {
			return &resolvedTarget{
				isLocal:  true,
				name:     ident,
				docURI:   doc.uri,
				docPath:  doc.path,
				fnStartB: fnNode.StartByte(),
				fnEndB:   fnNode.EndByte(),
			}, node, nil
		}
	}

	// 5. Same-package or imported declaration.
	if target := s.resolveScopeExportLocked(doc.path, "", ident); target != nil {
		return &resolvedTarget{name: target.Name, decl: target}, node, nil
	}
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		for _, im := range fi.Imports {
			if target := s.resolveScopeExportLocked(doc.path, im.Alias, ident); target != nil {
				return &resolvedTarget{name: target.Name, decl: target}, node, nil
			}
		}
	}
	return nil, node, nil
}

func (s *Server) collectReferencesLocked(target *resolvedTarget, includeDecl bool) []Location {
	if target == nil {
		return []Location{}
	}
	var out []Location
	if target.isLocal {
		od, ok := s.openDocs[target.docURI]
		if !ok || od.tree == nil {
			return []Location{}
		}
		src := od.tree.Source()
		w := walk.NewWalker(s.lang, src)
		root := od.tree.RootNode()
		gts.Walk(root, func(n *gts.Node, _ int) gts.WalkAction {
			if n.StartByte() < target.fnStartB || n.EndByte() > target.fnEndB {
				return gts.WalkContinue
			}
			if w.Type(n) != "identifier" || w.Text(n) != target.name {
				return gts.WalkContinue
			}
			if isNonBindingRefParent(n, w) {
				return gts.WalkContinue
			}
			if !includeDecl && isLocalDeclNameNode(n, w) {
				return gts.WalkContinue
			}
			out = append(out, Location{URI: od.uri, Range: byteRangeToUTF16Range(src, od.tree, n.StartByte(), n.EndByte())})
			return gts.WalkContinue
		})
		return out
	}

	if target.decl == nil {
		return []Location{}
	}
	td := target.decl
	for _, path := range s.workspacePathsLocked() {
		src, ok := s.fileSourceLocked(path)
		if !ok {
			continue
		}
		uri := pathToURI(path)
		var tree *gts.Tree
		release := false
		if od, open := s.openDocs[uri]; open && od.tree != nil {
			tree = od.tree
			src = od.tree.Source()
		} else {
			var err error
			src = frontend.InsertSemicolons(src)
			tree, err = s.pool.Parse(src)
			if err != nil || tree == nil {
				continue
			}
			release = true
		}
		fi := s.fileIndexLocked(path)
		samePkg := fi != nil && fi.Package == td.Package
		var pkgAliases []string
		if fi != nil {
			for _, im := range fi.Imports {
				if im.Pkg == td.Package {
					pkgAliases = append(pkgAliases, im.Alias, im.Pkg)
				}
			}
		}
		w := walk.NewWalker(s.lang, src)
		gts.Walk(tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
			if w.Type(n) != "identifier" || w.Text(n) != td.Name {
				return gts.WalkContinue
			}
			parent := n.Parent()
			if parent != nil {
				pt := w.Type(parent)
				if (pt == "scoped_identifier" && w.Field(parent, "name") == n) ||
					(pt == "field_expr" && w.Field(parent, "field") == n) {
					var scNode *gts.Node
					if pt == "scoped_identifier" {
						scNode = w.Field(parent, "scope")
					} else {
						scNode = w.Field(parent, "target")
					}
					if scNode == nil {
						return gts.WalkContinue
					}
					sc := strings.TrimSpace(w.Text(scNode))
					matched := sc == td.Package
					for _, al := range pkgAliases {
						if sc == al {
							matched = true
							break
						}
					}
					if !matched {
						return gts.WalkContinue
					}
					out = append(out, Location{URI: uri, Range: byteRangeToUTF16Range(src, tree, n.StartByte(), n.EndByte())})
					return gts.WalkContinue
				}
			}
			if isNonBindingRefParent(n, w) {
				return gts.WalkContinue
			}
			// Check declaration site.
			if path == td.File && n.StartByte() >= td.NameByte && n.EndByte() <= td.NameEndB {
				if includeDecl {
					out = append(out, Location{URI: uri, Range: byteRangeToUTF16Range(src, tree, n.StartByte(), n.EndByte())})
				}
				return gts.WalkContinue
			}
			// Skip unrelated declarations of the same name.
			if isTopLevelDeclNameNode(n, w) {
				return gts.WalkContinue
			}
			if !samePkg {
				return gts.WalkContinue
			}
			// Skip identifiers shadowed by a local binding inside the enclosing function.
			if fnNode := curEnclosingDecl(n, w); fnNode != nil {
				if defNode, _ := findLocalInFn(fnNode, td.Name, n.StartByte(), w); defNode != nil {
					return gts.WalkContinue
				}
			}
			out = append(out, Location{URI: uri, Range: byteRangeToUTF16Range(src, tree, n.StartByte(), n.EndByte())})
			return gts.WalkContinue
		})
		if release {
			tree.Release()
		}
	}
	return out
}

func isNonBindingRefParent(n *gts.Node, w *walk.Walker) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	switch w.Type(p) {
	case "field_expr":
		return w.Field(p, "field") == n
	case "field_init":
		return w.Field(p, "name") == n
	case "field_decl":
		return w.Field(p, "name") == n
	case "attribute":
		return w.Field(p, "name") == n
	case "pkg_decl", "import_decl":
		return true
	}
	return false
}

func isLocalDeclNameNode(n *gts.Node, w *walk.Walker) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	switch w.Type(p) {
	case "param", "arena_stmt":
		return w.Field(p, "name") == n
	case "var_spec":
		pp := p.Parent()
		return pp != nil && (w.Type(pp) == "let_stmt" || w.Type(pp) == "var_stmt") && w.Field(p, "name") == n
	case "for_stmt":
		return w.Field(p, "item") == n
	case "alt_arm":
		return w.Field(p, "binding") == n
	}
	return false
}

func isTopLevelDeclNameNode(n *gts.Node, w *walk.Walker) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	switch w.Type(p) {
	case "fn_decl", "extern_decl", "struct_decl", "enum_decl", "cap_decl", "type_alias_decl":
		return w.Field(p, "name") == n
	case "const_spec":
		pp := p.Parent()
		return pp != nil && w.Type(pp) == "const_decl" && w.Field(p, "name") == n
	case "var_spec":
		pp := p.Parent()
		return pp != nil && w.Type(pp) == "global_decl" && w.Field(p, "name") == n
	}
	return false
}

func (s *Server) references(uri string, pos Position, includeDecl bool) ([]Location, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return []Location{}, nil
	}
	target, _, err := s.resolveTargetAtLocked(doc, pos)
	if err != nil {
		return nil, err
	}
	return s.collectReferencesLocked(target, includeDecl), nil
}

func (s *Server) prepareRename(uri string, pos Position) (*PrepareRenameResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return nil, fmt.Errorf("rename not yet supported for .kdm documents")
	}
	target, node, err := s.resolveTargetAtLocked(doc, pos)
	if err != nil {
		return nil, err
	}
	if target == nil || node == nil {
		return nil, fmt.Errorf("symbol cannot be renamed")
	}
	if target.decl != nil && strings.HasPrefix(target.decl.File, "stdlib/") {
		return nil, fmt.Errorf("cannot rename embedded stdlib symbol %q", target.name)
	}
	r := byteRangeToUTF16Range(doc.tree.Source(), doc.tree, node.StartByte(), node.EndByte())
	return &PrepareRenameResult{Range: r, Placeholder: target.name}, nil
}

func (s *Server) rename(uri string, pos Position, newName string) (*WorkspaceEdit, error) {
	if !isValidIdent(newName) {
		return nil, fmt.Errorf("invalid Kuda identifier: %q", newName)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return nil, fmt.Errorf("rename not yet supported for .kdm documents")
	}
	target, _, err := s.resolveTargetAtLocked(doc, pos)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, fmt.Errorf("symbol cannot be renamed")
	}
	if target.decl != nil && strings.HasPrefix(target.decl.File, "stdlib/") {
		return nil, fmt.Errorf("cannot rename embedded stdlib symbol %q", target.name)
	}
	locs := s.collectReferencesLocked(target, true)
	changes := make(map[string][]TextEdit)
	for _, loc := range locs {
		changes[loc.URI] = append(changes[loc.URI], TextEdit{Range: loc.Range, NewText: newName})
	}
	return &WorkspaceEdit{Changes: changes}, nil
}

func (s *Server) workspaceSymbols(query string) []SymbolInformation {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		score int
		info  SymbolInformation
	}
	var hits []scored
	for _, d := range s.allDeclsLocked(true) {
		sc, ok := fuzzyScore(strings.ToLower(d.Name), q)
		if !ok {
			if fullSc, ok2 := fuzzyScore(strings.ToLower(d.Package+"."+d.Name), q); ok2 {
				sc = fullSc + 100
			} else {
				continue
			}
		}
		hits = append(hits, scored{
			score: sc,
			info: SymbolInformation{
				Name:          d.Name,
				Kind:          declSymbolKind(d.Kind),
				ContainerName: d.Package,
				Location:      *s.fileByteSpanToLocationLocked(d.File, d.NameByte, d.NameEndB, d.NameLine),
			},
		})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score < hits[j].score
		}
		if hits[i].info.Name != hits[j].info.Name {
			return hits[i].info.Name < hits[j].info.Name
		}
		return hits[i].info.Location.URI < hits[j].info.Location.URI
	})
	const maxItems = 200
	if len(hits) > maxItems {
		hits = hits[:maxItems]
	}
	out := make([]SymbolInformation, len(hits))
	for i, h := range hits {
		out[i] = h.info
	}
	return out
}

func declSymbolKind(k check.DeclKind) int {
	switch k {
	case check.KindFn, check.KindExtern:
		return 12
	case check.KindStruct:
		return 23
	case check.KindEnum:
		return 10
	case check.KindCap:
		return 11
	case check.KindConst:
		return 14
	case check.KindGlobal:
		return 13
	case check.KindAlias:
		return 23
	default:
		return 12
	}
}

func fuzzyScore(candidate, query string) (int, bool) {
	if query == "" {
		return 0, true
	}
	if candidate == query {
		return 0, true
	}
	if idx := strings.Index(candidate, query); idx >= 0 {
		return 1 + idx, true
	}
	// Subsequence fuzzy match.
	qi := 0
	gapScore := 0
	last := -1
	for ci := 0; ci < len(candidate) && qi < len(query); ci++ {
		if candidate[ci] == query[qi] {
			if last >= 0 {
				gapScore += ci - last - 1
			}
			last = ci
			qi++
		}
	}
	if qi == len(query) {
		return 50 + gapScore, true
	}
	return 0, false
}
