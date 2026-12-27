package lsp

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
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
	name, path string
	binding    uint32
	alias      bool
	decl       *check.DeclHIR
}

func (s *Server) resolveTargetAtLocked(doc *openDoc, pos Position) (*resolvedTarget, *gts.Node, error) {
	w := walk.NewWalker(s.lang, doc.tree.Source())
	n := identNodeAtUTF16(doc, pos, w)
	// The enclosing declaration can supply an identifier outside the cursor.
	if n == nil || !containsRange(doc.nodeRange(n), Range{pos, pos}) {
		return nil, nil, nil
	}
	return s.resolveNodeLocked(doc.path, n, w), n, nil
}

func (s *Server) resolveNodeLocked(path string, n *gts.Node, w *walk.Walker) *resolvedTarget {
	name := w.Text(n)
	ref := func(d *check.DeclHIR) *resolvedTarget {
		if d == nil {
			return nil
		}
		return &resolvedTarget{name: name, path: d.File, decl: d}
	}
	p := n.Parent()
	if p == nil {
		return nil
	}
	fi := s.fileIndexLocked(path)
	if fi == nil {
		return nil
	}
	if (w.Type(p) == "field_expr" || w.Type(p) == "scoped_identifier") && p.NamedChild(1) == n {
		sc := p.NamedChild(0)
		if sc == nil {
			return nil
		}
		f := curEnclosingDecl(n, w)
		if binding, _ := findLocalInFn(f, w.Text(sc), sc.StartByte(), w); binding != nil || w.Type(sc) != "identifier" {
			ty := s.inferExprTypeLocked(path, f, sc, w)
			return ref(s.resolveFileMethodLocked(path, ty, name))
		}
		return ref(s.resolveScopeExportLocked(path, w.Text(sc), name))
	}
	if isNonBindingRefParent(n, w) {
		return nil
	}
	for _, d := range fi.Decls {
		if d.NameByte == n.StartByte() && d.Name == name {
			return ref(d)
		}
		for _, m := range d.Methods {
			if m.NameByte == n.StartByte() && m.Name == name {
				return ref(m)
			}
		}
	}
	if f := curEnclosingDecl(n, w); f != nil && w.Type(p) != "type_identifier" {
		if def, _ := findLocalInFn(f, name, n.StartByte(), w); def != nil {
			return &resolvedTarget{name: name, path: path, binding: def.StartByte()}
		}
	}
	for _, im := range fi.Imports {
		if im.ExplicitAlias && im.Alias == name && (w.Type(p) == "import_spec" || w.Type(p) == "field_expr" || w.Type(p) == "scoped_identifier" || w.Type(p) == "type_identifier") {
			return &resolvedTarget{name: name, path: path, alias: true}
		}
		if slices.Contains(im.Items, name) {
			return ref(s.lookupPkgExportLocked(im.Pkg, name))
		}
	}
	if w.Type(p) == "import_path" {
		return nil
	}
	return ref(s.resolveScopeExportLocked(path, "", name))
}

func (s *Server) symbolID(t *resolvedTarget) string {
	if owner := s.methodOwnerLocked(t.decl); owner != nil && owner.Kind == check.KindImpl {
		if trait := s.resolveFileTypeLocked(owner.File, owner.TraitName); trait != nil {
			for _, m := range trait.Methods {
				if m.Name == t.name {
					return m.ID
				}
			}
		}
	}
	return t.decl.ID
}

func (s *Server) collectReferencesLocked(target *resolvedTarget, includeDecl bool) []Location {
	if target == nil {
		return []Location{}
	}
	paths := []string{target.path}
	if target.decl != nil {
		paths = s.workspacePathsLocked()
	}
	return s.referencesInLocked(target, includeDecl, paths)
}

func (s *Server) referencesInLocked(target *resolvedTarget, includeDecl bool, paths []string) []Location {
	out := []Location{}
	if target == nil {
		return out
	}
	key := ""
	if target.decl != nil {
		key = s.symbolID(target)
	}
	for _, path := range paths {
		s.withTreeLocked(path, func(tree *gts.Tree) {
			w := walk.NewWalker(s.lang, tree.Source())
			gts.Walk(tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
				if w.Type(n) != "identifier" || w.Text(n) != target.name {
					return gts.WalkContinue
				}
				t := s.resolveNodeLocked(path, n, w)
				if t == nil {
					return gts.WalkContinue
				}
				decl := n.StartByte() == target.binding
				if target.decl != nil {
					if t.decl == nil || s.symbolID(t) != key {
						return gts.WalkContinue
					}
					decl = t.decl.File == path && n.StartByte() == t.decl.NameByte
				} else if *t != *target {
					return gts.WalkContinue
				} else if target.alias {
					decl = w.Type(n.Parent()) == "import_spec"
				}
				if includeDecl || !decl {
					out = append(out, Location{s.uriLocked(path), byteRangeToUTF16Range(tree.Source(), tree, n.StartByte(), n.EndByte())})
				}
				return gts.WalkContinue
			})
		})
	}
	return out
}

func (s *Server) renameConflictLocked(target *resolvedTarget, name string, locs []Location) bool {
	if name == target.name {
		return false
	}
	fi := s.fileIndexLocked(target.path)
	if fi == nil {
		return true
	}
	owner := s.methodOwnerLocked(target.decl)
	for _, d := range s.workspaceDeclsLocked() {
		if d.Package == fi.Package && d.Name == name {
			return true
		}
		if owner != nil {
			for _, m := range d.Methods {
				if m.Name == name && d.Package == fi.Package {
					return true
				}
			}
		}
	}
	byPath := map[string][]Range{}
	for _, loc := range locs {
		path := s.resolveWorkspacePathLocked(loc.URI)
		byPath[path] = append(byPath[path], loc.Range)
	}
	for path, refs := range byPath {
		if f := s.fileIndexLocked(path); f != nil {
			for _, im := range f.Imports {
				if im.Alias == name || slices.Contains(im.Items, name) {
					return true
				}
			}
		}
		conflict := false
		s.withTreeLocked(path, func(tree *gts.Tree) {
			w := walk.NewWalker(s.lang, tree.Source())
			gts.Walk(tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
				if w.Type(n) == "identifier" && w.Text(n) == name && isLocalDeclNameNode(n, w) {
					if f := curEnclosingDecl(n, w); f != nil {
						r := byteRangeToUTF16Range(tree.Source(), tree, f.StartByte(), f.EndByte())
						for _, ref := range refs {
							if containsRange(r, ref) {
								conflict = true
							}
						}
					}
				}
				return gts.WalkContinue
			})
		})
		if conflict {
			return true
		}
	}
	return false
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
	case "param", "receiver", "arena_stmt":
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
	if strings.HasPrefix(doc.path, "stdlib/") || strings.HasPrefix(uri, "kuda://stdlib/") {
		return nil, fmt.Errorf("cannot rename embedded stdlib symbols")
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
	if strings.HasPrefix(doc.path, "stdlib/") || strings.HasPrefix(uri, "kuda://stdlib/") {
		return nil, fmt.Errorf("cannot rename embedded stdlib symbols")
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
	if s.renameConflictLocked(target, newName, locs) {
		return nil, fmt.Errorf("rename conflicts with existing binding %q", newName)
	}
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
	case check.KindImpl:
		return 5
	case check.KindTrait, check.KindCap:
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
