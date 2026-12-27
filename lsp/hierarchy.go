package lsp

import (
	"encoding/json"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
)

type CallHierarchyItem struct {
	Name           string `json:"name"`
	Kind           int    `json:"kind"`
	Detail         string `json:"detail,omitempty"`
	URI            string `json:"uri"`
	Range          Range  `json:"range"`
	SelectionRange Range  `json:"selectionRange"`
	Data           string `json:"data"`
}
type TypeHierarchyItem = CallHierarchyItem
type CallHierarchyIncomingCall struct {
	From       CallHierarchyItem `json:"from"`
	FromRanges []Range           `json:"fromRanges"`
}
type CallHierarchyOutgoingCall struct {
	To         CallHierarchyItem `json:"to"`
	FromRanges []Range           `json:"fromRanges"`
}

func (s *Server) hierarchyItem(d *check.DeclHIR) CallHierarchyItem {
	loc := s.fileByteSpanToLocationLocked(d.File, d.NameByte, d.NameEndB, d.NameLine)
	r := s.fileByteSpanToLocationLocked(d.File, d.StartByte, d.EndByte, d.StartLine).Range
	kind := declSymbolKind(d.Kind)
	if d.Receiver != nil || s.methodOwnerLocked(d) != nil {
		kind = 6
	}
	return CallHierarchyItem{d.Name, kind, d.Package, loc.URI, r, loc.Range, d.ID}
}

func (s *Server) navigation(method string, raw json.RawMessage) (any, *rpcError) {
	p, e := decodeRPC[struct {
		TextDocument docID
		Position     Position
		Positions    []Position
		Item         CallHierarchyItem
	}](raw)
	if e != nil {
		return nil, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch method {
	case "callHierarchy/incomingCalls", "callHierarchy/outgoingCalls":
		return s.callsLocked(p.Item, method == "callHierarchy/incomingCalls"), nil
	case "typeHierarchy/supertypes", "typeHierarchy/subtypes":
		return s.relatedTypesLocked(p.Item, method == "typeHierarchy/supertypes"), nil
	}
	doc := s.openDocs[p.TextDocument.URI]
	if doc == nil || doc.tree == nil {
		return []any{}, nil
	}
	switch method {
	case "textDocument/codeLens":
		return s.lensesLocked(doc.path), nil
	case "textDocument/foldingRange":
		return s.folds(doc), nil
	case "textDocument/selectionRange":
		return selections(doc, p.Positions), nil
	case "textDocument/documentHighlight":
		return s.highlightsLocked(doc, p.Position), nil
	case "textDocument/documentLink":
		return s.linksLocked(doc), nil
	}
	w := walk.NewWalker(s.lang, doc.tree.Source())
	target, n, _ := s.resolveTargetAtLocked(doc, p.Position)
	var d *check.DeclHIR
	if target != nil {
		d = target.decl
	}
	off := doc.treeByteForUTF16(doc.treeOffsetUTF16(p.Position))
	if method == "textDocument/prepareCallHierarchy" {
		if d == nil {
			if fi := s.fileIndexLocked(doc.path); fi != nil {
				for _, decl := range fi.Decls {
					if off >= decl.StartByte && off <= decl.EndByte {
						d = decl
					}
				}
			}
		}
		if d != nil && (d.Kind == check.KindFn || d.Kind == check.KindTest || d.Kind == check.KindVerify || d.Kind == check.KindExtern) {
			return []CallHierarchyItem{s.hierarchyItem(d)}, nil
		}
		return []CallHierarchyItem{}, nil
	}
	if n == nil {
		cu := doc.treeOffsetUTF16(p.Position)
		n = doc.tree.NamedDescendantForUTF16Range(cu, cu)
	}
	if method == "textDocument/implementation" {
		if fi := s.fileIndexLocked(doc.path); fi != nil {
			for _, decl := range fi.Decls {
				if decl.Kind == check.KindImpl && off >= decl.StartByte && off <= decl.EndByte && (len(decl.Methods) == 0 || off < decl.Methods[0].StartByte) {
					d = decl
				}
			}
		}
		return s.implementationsLocked(d), nil
	}
	if !isType(d) && n != nil {
		expr := n
		if par := n.Parent(); par != nil {
			switch w.Type(par) {
			case "field_expr", "scoped_identifier":
				if par.NamedChild(1) == n {
					expr = par
				}
			case "field_decl":
				expr = w.Field(par, "type")
			case "type_identifier":
				expr = par
			case "field_init":
				if w.Field(par, "name") != n {
					break
				}
				for cur := par.Parent(); cur != nil; cur = cur.Parent() {
					if w.Type(cur) == "struct_literal" || w.Type(cur) == "struct_expr" {
						if st := s.resolveFileTypeLocked(doc.path, s.inferExprTypeLocked(doc.path, curEnclosingDecl(n, w), cur, w)); st != nil {
							for _, field := range st.Fields {
								if field.Name == w.Text(n) {
									d = s.resolveFileTypeLocked(st.File, field.Type)
									expr = nil
								}
							}
						}
						break
					}
				}
			}
		}
		if expr != nil {
			if par := expr.Parent(); par != nil && w.Type(par) == "call_expr" && w.Field(par, "callee") == expr {
				expr = par
			}
			ty := s.inferExprTypeLocked(doc.path, curEnclosingDecl(n, w), expr, w)
			path := doc.path
			if w.Type(expr) == "call_expr" {
				if fn := s.calleeLocked(path, expr, w); fn != nil {
					path = fn.File
					ty = fn.ExplicitRet
					if ty == "" {
						ty = fn.InferredRet
					}
				}
			}
			if ty == "" {
				ty = w.Text(expr)
			}
			d = s.resolveFileTypeLocked(path, ty)
		}
	}
	if !isType(d) {
		return []any{}, nil
	}
	item := s.hierarchyItem(d)
	if method == "textDocument/typeDefinition" {
		return []Location{{item.URI, item.SelectionRange}}, nil
	}
	return []TypeHierarchyItem{item}, nil
}

func isType(d *check.DeclHIR) bool {
	return d != nil && (d.Kind == check.KindStruct || d.Kind == check.KindTrait || d.Kind == check.KindEnum || d.Kind == check.KindAlias)
}

func (s *Server) workspaceDeclsLocked() []*check.DeclHIR {
	var out []*check.DeclHIR
	for _, path := range s.workspacePathsLocked() {
		if fi := s.fileIndexLocked(path); fi != nil {
			out = append(out, fi.Decls...)
		}
	}
	return out
}

func (s *Server) relatedTypesLocked(item TypeHierarchyItem, super bool) []TypeHierarchyItem {
	out := []TypeHierarchyItem{}
	seen := map[string]bool{}
	for _, impl := range s.workspaceDeclsLocked() {
		if impl.Kind != check.KindImpl {
			continue
		}
		a, b := impl.TraitName, impl.TargetType
		if super {
			a, b = b, a
		}
		if t := s.resolveFileTypeLocked(impl.File, a); t != nil && t.ID == item.Data {
			if other := s.resolveFileTypeLocked(impl.File, b); isType(other) && !seen[other.ID] {
				seen[other.ID] = true
				out = append(out, s.hierarchyItem(other))
			}
		}
	}
	return out
}

func (s *Server) methodOwnerLocked(d *check.DeclHIR) *check.DeclHIR {
	if d != nil && d.Kind == check.KindFn {
		if fi := s.fileIndexLocked(d.File); fi != nil {
			for _, owner := range fi.Decls {
				for _, m := range owner.Methods {
					if m.ID == d.ID {
						return owner
					}
				}
			}
		}
	}
	return nil
}

func (s *Server) implementationsLocked(d *check.DeclHIR) []Location {
	out := []Location{}
	if d == nil {
		return out
	}
	method := ""
	if owner := s.methodOwnerLocked(d); owner != nil {
		method = d.Name
		d = owner
	}
	add := func(t *check.DeclHIR) {
		if t == nil {
			return
		}
		if method != "" {
			for _, m := range t.Methods {
				if m.Name == method {
					out = append(out, *s.fileByteSpanToLocationLocked(m.File, m.NameByte, m.NameEndB, m.NameLine))
				}
			}
			return
		}
		item := s.hierarchyItem(t)
		r := item.SelectionRange
		if t.Kind == check.KindImpl {
			r = item.Range
		}
		out = append(out, Location{item.URI, r})
	}
	if d.Kind == check.KindImpl {
		add(s.resolveFileTypeLocked(d.File, d.TraitName))
		return out
	}
	for _, impl := range s.workspaceDeclsLocked() {
		if impl.Kind != check.KindImpl {
			continue
		}
		name := impl.TargetType
		if d.Kind == check.KindTrait {
			name = impl.TraitName
		}
		if t := s.resolveFileTypeLocked(impl.File, name); t != nil && t.ID == d.ID {
			add(impl)
		}
	}
	return out
}

func (s *Server) withTreeLocked(path string, visit func(*gts.Tree)) {
	if doc := s.openDocs[s.uriLocked(path)]; doc != nil && doc.tree != nil {
		visit(doc.tree)
		return
	}
	if src, ok := s.fileSourceLocked(path); ok {
		tree, err := s.pool.Parse(frontend.InsertSemicolons(src))
		if err == nil && tree != nil {
			defer tree.Release()
			visit(tree)
		}
	}
}

func (s *Server) calleeLocked(path string, n *gts.Node, w *walk.Walker) *check.DeclHIR {
	c := w.Field(n, "callee")
	if c == nil {
		return nil
	}
	if w.Type(c) == "field_expr" {
		recv := w.Field(c, "target")
		ty := s.inferExprTypeLocked(path, curEnclosingDecl(n, w), recv, w)
		name := w.Text(w.Field(c, "field"))
		if ty != "" {
			return s.resolveFileMethodLocked(path, ty, name)
		}
		return s.resolveScopeExportLocked(path, w.Text(recv), name)
	}
	if w.Type(c) == "scoped_identifier" {
		return s.resolveScopeExportLocked(path, w.Text(w.Field(c, "scope")), w.Text(w.Field(c, "name")))
	}
	return s.resolveScopeExportLocked(path, "", w.Text(c))
}

// Keep indexed edges for unchanged callers. Resolve live call sites against
// the current imports and receiver types, grouping repeated calls by target.
func (s *Server) callsLocked(item CallHierarchyItem, incoming bool) any {
	decls := s.allDeclsLocked(false)
	byID := map[string]*check.DeclHIR{}
	for _, d := range decls {
		byID[d.ID] = d
	}
	focus := byID[item.Data]
	if focus == nil {
		return []any{}
	}
	edges := map[string][]Range{}
	if s.baseIdx != nil {
		ids := s.baseIdx.Callees[focus.ID]
		if incoming {
			ids = s.baseIdx.RevCallers[focus.ID]
		}
		for _, id := range ids {
			caller := focus
			if incoming {
				caller = byID[id]
			}
			if caller != nil && (s.liveRes == nil || s.liveRes.ModFiles[caller.File] == nil) {
				edges[id] = []Range{}
			}
		}
	}
	callers := []*check.DeclHIR{focus}
	if incoming {
		callers = decls
	}
	for _, from := range callers {
		_, candidate := edges[from.ID]
		for _, ref := range from.RawCalls {
			if incoming && ref.Name != focus.Name {
				continue
			}
			candidate = true
			if to := s.resolveScopeExportLocked(from.File, ref.Scope, ref.Name); to != nil && (!incoming || to.ID == focus.ID) {
				id := to.ID
				if incoming {
					id = from.ID
				}
				edges[id] = []Range{}
			}
		}
		if incoming && !candidate {
			continue
		}
		s.withTreeLocked(from.File, func(tree *gts.Tree) {
			w := walk.NewWalker(s.lang, tree.Source())
			gts.Walk(tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
				if n.StartByte() < from.StartByte || n.EndByte() > from.EndByte || w.Type(n) != "call_expr" {
					return gts.WalkContinue
				}
				to := s.calleeLocked(from.File, n, w)
				if to == nil || incoming && to.ID != focus.ID {
					return gts.WalkContinue
				}
				id := to.ID
				if incoming {
					id = from.ID
				}
				callee := w.Field(n, "callee")
				edges[id] = append(edges[id], byteRangeToUTF16Range(tree.Source(), tree, callee.StartByte(), callee.EndByte()))
				return gts.WalkContinue
			})
		})
	}
	ins := []CallHierarchyIncomingCall{}
	outs := []CallHierarchyOutgoingCall{}
	for _, d := range decls {
		ranges, ok := edges[d.ID]
		if !ok {
			continue
		}
		if incoming {
			ins = append(ins, CallHierarchyIncomingCall{s.hierarchyItem(d), ranges})
		} else {
			outs = append(outs, CallHierarchyOutgoingCall{s.hierarchyItem(d), ranges})
		}
	}
	if incoming {
		return ins
	}
	return outs
}
