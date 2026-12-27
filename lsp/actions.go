package lsp

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
)

type CodeActionContext struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
	Only        []string     `json:"only,omitempty"`
}

type CodeActionParams struct {
	TextDocument docID             `json:"textDocument"`
	Range        Range             `json:"range"`
	Context      CodeActionContext `json:"context"`
}

type CodeAction struct {
	Title       string         `json:"title"`
	Kind        string         `json:"kind"`
	Diagnostics []Diagnostic   `json:"diagnostics,omitempty"`
	IsPreferred bool           `json:"isPreferred"`
	Edit        *WorkspaceEdit `json:"edit,omitempty"`
}

var (
	reHintUsesCap = regexp.MustCompile(`uses\s+(/[A-Za-z0-9_./:-]+)`)
	reQuotedCap   = regexp.MustCompile(`"(/[A-Za-z0-9_./-]+(?::[a-z]+)?)"`)
	reMissingPkg  = regexp.MustCompile(`package\s+"([^"]+)"\s+is\s+not\s+imported`)
)

func (s *Server) formatting(uri string) ([]TextEdit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return kdmFormat(doc)
	}
	src := doc.src
	if len(src) == 0 {
		src = doc.tree.Source()
	}
	formatted, err := frontend.Format(src)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(src, formatted) {
		return []TextEdit{}, nil
	}
	return []TextEdit{{
		Range:   Range{Start: Position{Line: 0, Character: 0}, End: doc.endPositionUTF16()},
		NewText: string(formatted),
	}}, nil
}

func (s *Server) codeAction(params CodeActionParams) ([]CodeAction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[params.TextDocument.URI]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", params.TextDocument.URI)
	}
	if doc.isKDM {
		return kdmCodeAction(doc), nil
	}
	src := doc.tree.Source()
	actions := make([]CodeAction, 0, 4)
	seenTitles := make(map[string]bool)

	diags := params.Context.Diagnostics
	if len(diags) == 0 && s.liveRes != nil {
		for _, fd := range s.liveRes.Diagnostics {
			if fd.File != doc.path {
				continue
			}
			p := lineCol1ToUTF16Pos(src, doc.tree, fd.Diag.Line, fd.Diag.Col)
			if p.Line >= params.Range.Start.Line && p.Line <= params.Range.End.Line {
				diags = append(diags, Diagnostic{
					Range:    Range{Start: p, End: Position{Line: p.Line, Character: p.Character + 1}},
					Severity: 1,
					Code:     fd.Diag.Code,
					Source:   "kuda-check",
					Message:  fd.Diag.Message,
					Hint:     fd.Diag.Hint,
					Rendered: fd.Rendered,
				})
			}
		}
	}

	for _, dg := range diags {
		switch {
		case strings.HasPrefix(dg.Code, "KD4"):
			capSpec := extractCapabilitySpec(dg, s.liveRes, doc.path)
			if capSpec == "" {
				continue
			}
			if edit, fnName, ok := buildAddUsesEdit(doc, src, s.lang, dg.Range.Start, capSpec); ok {
				title := fmt.Sprintf("Add uses %s to %s", capSpec, fnName)
				if !seenTitles[title] {
					seenTitles[title] = true
					actions = append(actions, CodeAction{
						Title:       title,
						Kind:        "quickfix",
						Diagnostics: []Diagnostic{dg},
						IsPreferred: true,
						Edit:        &WorkspaceEdit{Changes: map[string][]TextEdit{doc.uri: {edit}}},
					})
				}
			}
		case dg.Code == "KD2005":
			if m := reMissingPkg.FindStringSubmatch(dg.Message); len(m) == 2 {
				pkgName := m[1]
				if edit, ok := buildAddImportEdit(doc, src, s.lang, pkgName); ok {
					title := fmt.Sprintf("Add import %s", pkgName)
					if !seenTitles[title] {
						seenTitles[title] = true
						actions = append(actions, CodeAction{
							Title:       title,
							Kind:        "quickfix",
							Diagnostics: []Diagnostic{dg},
							IsPreferred: true,
							Edit:        &WorkspaceEdit{Changes: map[string][]TextEdit{doc.uri: {edit}}},
						})
					}
				}
			}
		case dg.Code == "KD2002":
			if idx := strings.IndexByte(dg.Message, '"'); idx >= 0 {
				rest := dg.Message[idx+1:]
				if end := strings.IndexByte(rest, '"'); end > 0 {
					ident := rest[:end]
					cat := s.getStdlibLocked()
					for _, mod := range cat.order {
						pkgName := "std." + mod
						if exp := cat.exports[pkgName]; exp != nil && exp[ident] != "" {
							if edit, ok := buildAddImportEdit(doc, src, s.lang, pkgName); ok {
								title := fmt.Sprintf("Add import %s", pkgName)
								if !seenTitles[title] {
									seenTitles[title] = true
									actions = append(actions, CodeAction{
										Title:       title,
										Kind:        "quickfix",
										Diagnostics: []Diagnostic{dg},
										Edit:        &WorkspaceEdit{Changes: map[string][]TextEdit{doc.uri: {edit}}},
									})
								}
							}
						}
					}
				}
			}
		}
	}

	actions = append(actions, s.sourceActionsLocked(doc, params.Range, diags)...)
	// Offer canonical `kuda fmt` quick-fix whenever document differs from formatted output.
	rawSrc := doc.src
	if len(rawSrc) == 0 {
		rawSrc = src
	}
	if formatted, err := frontend.Format(rawSrc); err == nil && !bytes.Equal(rawSrc, formatted) {
		actions = append(actions, CodeAction{
			Title: "Format document with kuda fmt",
			Kind:  "source.formatDocument",
			Edit: &WorkspaceEdit{
				Changes: map[string][]TextEdit{
					doc.uri: {{
						Range:   Range{Start: Position{Line: 0, Character: 0}, End: doc.endPositionUTF16()},
						NewText: string(formatted),
					}},
				},
			},
		})
	}
	return actions, nil
}

func extractCapabilitySpec(dg Diagnostic, liveRes *check.CheckResult, docPath string) string {
	if m := reHintUsesCap.FindStringSubmatch(dg.Hint); len(m) == 2 {
		return ensureCapMode(m[1], dg.Message)
	}
	if m := reHintUsesCap.FindStringSubmatch(dg.Rendered); len(m) == 2 {
		return ensureCapMode(m[1], dg.Message)
	}
	if liveRes != nil {
		for _, fd := range liveRes.Diagnostics {
			if fd.File == docPath && fd.Diag.Code == dg.Code && fd.Diag.Line-1 == dg.Range.Start.Line {
				if m := reHintUsesCap.FindStringSubmatch(fd.Diag.Hint); len(m) == 2 {
					return ensureCapMode(m[1], fd.Diag.Message)
				}
				if m := reQuotedCap.FindStringSubmatch(fd.Diag.Message); len(m) == 2 {
					return ensureCapMode(m[1], fd.Diag.Message)
				}
			}
		}
	}
	if m := reQuotedCap.FindStringSubmatch(dg.Message); len(m) == 2 {
		return ensureCapMode(m[1], dg.Message)
	}
	return ""
}

func ensureCapMode(spec, msg string) string {
	if strings.Contains(spec, ":") {
		return spec
	}
	if strings.Contains(strings.ToLower(msg), "mount") || strings.Contains(strings.ToLower(msg), "bind") || strings.Contains(strings.ToLower(msg), "write") {
		return spec + ":rw"
	}
	return spec + ":ro"
}

func buildAddUsesEdit(doc *openDoc, src []byte, lang *gts.Language, pos Position, capSpec string) (TextEdit, string, bool) {
	cu := doc.treeOffsetUTF16(pos)
	node := doc.tree.NamedDescendantForUTF16Range(cu, cu)
	if node == nil && cu > 0 {
		node = doc.tree.NamedDescendantForUTF16Range(cu-1, cu-1)
	}
	w := walk.NewWalker(lang, src)
	fnNode := curEnclosingDecl(node, w)
	if fnNode == nil {
		return TextEdit{}, "", false
	}
	fnName := "function"
	if nm := w.Field(fnNode, "name"); nm != nil {
		fnName = w.Text(nm)
	}
	// Avoid duplicating an identical capability entry if already present.
	if usesNode := w.Field(fnNode, "uses"); usesNode != nil {
		if strings.Contains(w.Text(usesNode), capSpec) {
			return TextEdit{}, fnName, false
		}
		insertB := usesNode.EndByte()
		p := byteOffsetToUTF16Pos(src, int(insertB))
		return TextEdit{Range: Range{Start: p, End: p}, NewText: ", " + capSpec}, fnName, true
	}
	bodyNode := w.Field(fnNode, "body")
	if bodyNode == nil {
		return TextEdit{}, fnName, false
	}
	insertB := int(bodyNode.StartByte())
	for insertB > 0 && (src[insertB-1] == ' ' || src[insertB-1] == '\t') {
		insertB--
	}
	p := byteOffsetToUTF16Pos(src, insertB)
	return TextEdit{Range: Range{Start: p, End: p}, NewText: " uses " + capSpec}, fnName, true
}

func buildAddImportEdit(doc *openDoc, src []byte, lang *gts.Language, pkgName string) (TextEdit, bool) {
	root := doc.tree.RootNode()
	w := walk.NewWalker(lang, src)
	var lastImportEnd, pkgEnd uint32
	for i := 0; i < root.NamedChildCount(); i++ {
		c := root.NamedChild(i)
		switch w.Type(c) {
		case "pkg_decl":
			pkgEnd = c.EndByte()
		case "import_decl":
			if strings.Contains(w.Text(c), pkgName) {
				return TextEdit{}, false
			}
			lastImportEnd = c.EndByte()
		}
	}
	insertLine := 0
	if lastImportEnd > 0 {
		insertLine = byteOffsetToUTF16Pos(src, int(lastImportEnd)).Line + 1
	} else if pkgEnd > 0 {
		insertLine = byteOffsetToUTF16Pos(src, int(pkgEnd)).Line + 1
	}
	p := Position{Line: insertLine, Character: 0}
	return TextEdit{Range: Range{Start: p, End: p}, NewText: "import " + pkgName + "\n"}, true
}

func insertAt(p Position, text string) TextEdit { return TextEdit{Range{p, p}, text} }

func indentAt(doc *openDoc, p Position) string {
	prefix := doc.linePrefixAtUTF16(p)
	return prefix[:len(prefix)-len(strings.TrimLeft(prefix, " \t"))]
}

func (s *Server) sourceActionsLocked(doc *openDoc, r Range, diags []Diagnostic) []CodeAction {
	var out []CodeAction
	add := func(title, kind string, edits ...TextEdit) {
		out = append(out, CodeAction{Title: title, Kind: kind, Edit: &WorkspaceEdit{Changes: map[string][]TextEdit{doc.uri: edits}}})
	}
	w := walk.NewWalker(s.lang, doc.tree.Source())
	gts.Walk(doc.tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
		switch w.Type(n) {
		case "import_decl":
			for _, dg := range diags {
				if dg.Code == "KD2050" && containsRange(doc.nodeRange(n), Range{dg.Range.Start, dg.Range.Start}) {
					if edit, ok := unusedImportEdit(doc, n, w, dg); ok {
						add("Remove unused import", "quickfix", edit)
					}
				}
			}
		case "match_expr":
			if containsRange(doc.nodeRange(n), r) {
				if edit, ok := s.matchEdit(doc, n, w); ok {
					add("Fill exhaustive match", "quickfix", edit)
				}
			}
		case "let_stmt", "var_stmt":
			if containsRange(doc.nodeRange(n), r) {
				if edit, ok := clunkEdit(doc, n, w); ok {
					add("Add defer plan9.clunk", "quickfix", edit)
				}
			}
		}
		return gts.WalkContinue
	})
	if r.Start == r.End || !containsRange(Range{End: doc.endPositionUTF16()}, r) {
		return out
	}
	start, end := doc.treeOffsetUTF16(r.Start), doc.treeOffsetUTF16(r.End)
	if start >= end {
		return out
	}
	n := doc.tree.NamedDescendantForUTF16Range(start, end)
	f := curEnclosingDecl(n, w)
	if f == nil || w.Type(f) != "fn_decl" {
		return out
	}
	text := string(doc.src[doc.byteForUTF16(doc.offsetUTF16(r.Start)):doc.byteForUTF16(doc.offsetUTF16(r.End))])
	name := ""
	for i := 1; ; i++ {
		name = fmt.Sprintf("extracted_%d", i)
		if !bytes.Contains(doc.src, []byte(name)) && s.resolveScopeExportLocked(doc.path, "", name) == nil {
			break
		}
	}
	if doc.nodeRange(n) == r && expressionNode(n, w) {
		stmt := n
		for stmt.Parent() != nil && w.Type(stmt.Parent()) != "block" && stmt != f {
			stmt = stmt.Parent()
		}
		if stmt != f && stmt.Parent() != nil {
			p := doc.nodeRange(stmt).Start
			if p != r.Start {
				add("Extract var", "refactor.extract", insertAt(p, "let "+name+" = "+text+"\n"+indentAt(doc, p)), TextEdit{r, name})
			}
		}
	}
	if edits := s.extractFunc(doc, w, f, n, r, name, text); edits != nil {
		add("Extract func", "refactor.extract", edits...)
	}
	return out
}

func unusedImportEdit(doc *openDoc, n *gts.Node, w *walk.Walker, dg Diagnostic) (TextEdit, bool) {
	r := doc.nodeRange(n)
	spec := n.NamedChild(0)
	if spec == nil {
		return TextEdit{}, false
	}
	path := spec.NamedChild(0)
	if path != nil && strings.Contains(w.Text(path), "{") {
		var items []*gts.Node
		for i := 0; i < path.NamedChildCount(); i++ {
			c := path.NamedChild(i)
			if w.Type(c) == "identifier" && strings.Contains(string(doc.tree.Source()[path.StartByte():c.StartByte()]), "{") {
				items = append(items, c)
			}
		}
		if len(items) > 1 {
			for i, c := range items {
				cr := doc.nodeRange(c)
				if !containsRange(cr, Range{dg.Range.Start, dg.Range.Start}) && !strings.Contains(dg.Message, "\""+w.Text(c)+"\"") {
					continue
				}
				if i+1 < len(items) {
					cr.End = doc.nodeRange(items[i+1]).Start
				} else {
					cr.Start = doc.nodeRange(items[i-1]).End
				}
				span := doc.src[doc.byteForUTF16(doc.offsetUTF16(cr.Start)):doc.byteForUTF16(doc.offsetUTF16(cr.End))]
				if bytes.Contains(span, []byte("/")) {
					return TextEdit{}, false
				}
				return TextEdit{Range: cr}, true
			}
			return TextEdit{}, false
		}
	}
	if r.Start.Line != r.End.Line {
		return TextEdit{}, false
	}
	line := r.End.Line
	end := doc.endPositionUTF16()
	if line+1 < len(doc.lineStarts) {
		end = Position{Line: line + 1}
	}
	tail := doc.src[doc.byteForUTF16(doc.offsetUTF16(r.End)):doc.byteForUTF16(doc.offsetUTF16(end))]
	if len(bytes.TrimSpace(tail)) == 0 && strings.TrimSpace(doc.linePrefixAtUTF16(r.Start)) == "" {
		r.Start.Character = 0
		r.End = end
	}
	return TextEdit{Range: r}, true
}

func (s *Server) matchEdit(doc *openDoc, n *gts.Node, w *walk.Walker) (TextEdit, bool) {
	subject := n.NamedChild(0)
	if subject == nil || !strings.HasSuffix(w.Text(n), "}") {
		return TextEdit{}, false
	}
	ty := s.inferExprTypeLocked(doc.path, curEnclosingDecl(n, w), subject, w)
	d := s.resolveFileTypeLocked(doc.path, ty)
	if d == nil || d.Kind != check.KindEnum {
		return TextEdit{}, false
	}
	seen := map[string]bool{}
	for i := 1; i < n.NamedChildCount(); i++ {
		arm := n.NamedChild(i)
		if w.Type(arm) != "match_arm" {
			continue
		}
		pat := arm.NamedChild(0)
		if pat == nil {
			return TextEdit{}, false
		}
		key, _, _ := strings.Cut(w.Text(pat), "(")
		if key == "_" {
			return TextEdit{}, false
		}
		seen[key[strings.LastIndex(key, ".")+1:]] = true
	}
	pos := byteOffsetToUTF16Pos(doc.tree.Source(), int(n.EndByte()-1))
	indent := indentAt(doc, pos)
	var arms strings.Builder
	for _, v := range d.Variants {
		if seen[v.Name] {
			continue
		}
		payload := ""
		if v.Type != "" {
			payload = "(_)"
		}
		fmt.Fprintf(&arms, "\n%s    %s.%s%s => {\n%s        // TODO\n%s    }", indent, d.Name, v.Name, payload, indent, indent)
	}
	if arms.Len() == 0 {
		return TextEdit{}, false
	}
	return insertAt(pos, arms.String()+"\n"+indent), true
}

func clunkEdit(doc *openDoc, n *gts.Node, w *walk.Walker) (TextEdit, bool) {
	spec := n.NamedChild(0)
	block := n.Parent()
	if spec == nil || block == nil || w.Type(block) != "block" {
		return TextEdit{}, false
	}
	val, nm := w.Field(spec, "value"), w.Field(spec, "name")
	if val == nil || nm == nil || w.Type(val) != "call_expr" || w.Text(nm) == "_" {
		return TextEdit{}, false
	}
	callee := w.Text(w.Field(val, "callee"))
	if callee != "plan9.open" && callee != "sys.plan9.open" {
		return TextEdit{}, false
	}
	for i := 0; i < block.NamedChildCount(); i++ {
		stmt := block.NamedChild(i)
		if w.Type(stmt) != "defer_stmt" {
			continue
		}
		call := stmt.NamedChild(0)
		if call != nil && w.Type(call) == "call_expr" && call.NamedChildCount() == 2 && w.Text(call.NamedChild(1)) == w.Text(nm) {
			switch w.Text(call.NamedChild(0)) {
			case "clunk", "plan9.clunk", "sys.plan9.clunk":
				return TextEdit{}, false
			}
		}
	}
	p := doc.nodeRange(n).End
	return insertAt(p, "\n"+indentAt(doc, p)+"defer plan9.clunk("+w.Text(nm)+")"), true
}

func expressionNode(n *gts.Node, w *walk.Walker) bool {
	t := w.Type(n)
	if !(strings.HasSuffix(t, "_expr") || strings.HasSuffix(t, "_literal") || t == "identifier") {
		return false
	}
	if isLocalDeclNameNode(n, w) || isNonBindingRefParent(n, w) {
		return false
	}
	if p := n.Parent(); p != nil {
		switch w.Type(p) {
		case "assign_stmt", "call_expr":
			return p.NamedChild(0) != n
		case "type_identifier", "variant_pattern", "scoped_identifier":
			return false
		}
	}
	return true
}

// Only move complete statements with typed, read-only inputs and no escaping locals.
func (s *Server) extractFunc(doc *openDoc, w *walk.Walker, f, n *gts.Node, r Range, name, text string) []TextEdit {
	if w.Type(f.Parent()) != "annotated_item" || w.Field(f, "uses") != nil {
		return nil
	}
	block := n
	for block != nil && w.Type(block) != "block" {
		block = block.Parent()
	}
	if block == nil {
		return nil
	}
	var stmts []*gts.Node
	for i := 0; i < block.NamedChildCount(); i++ {
		stmt := block.NamedChild(i)
		sr := doc.nodeRange(stmt)
		if sr.Start.Line < r.Start.Line || sr.Start.Line > r.End.Line || !containsRange(r, Range{sr.Start, sr.Start}) || sr.Start == r.End {
			continue
		}
		if !containsRange(r, sr) {
			return nil
		}
		switch w.Type(stmt) {
		case "let_stmt", "var_stmt", "expr_stmt", "call_expr":
		default:
			return nil
		}
		stmts = append(stmts, stmt)
	}
	if len(stmts) == 0 || doc.nodeRange(stmts[0]).Start != r.Start || doc.nodeRange(stmts[len(stmts)-1]).End != r.End {
		return nil
	}
	var args, params []string
	seen := map[string]bool{}
	safe := true
	for _, stmt := range stmts {
		gts.Walk(stmt, func(c *gts.Node, _ int) gts.WalkAction {
			switch w.Type(c) {
			case "block", "try_expr", "return_stmt":
				safe = false
			case "identifier":
				if isNonBindingRefParent(c, w) {
					break
				}
				key := w.Text(c)
				def, val, ty := findLocalBindingNode(f, key, c.StartByte(), w)
				if def == nil || seen[key] {
					break
				}
				seen[key] = true
				if def.StartByte() >= stmts[0].StartByte() {
					if bytes.Contains(doc.tree.Source()[stmts[len(stmts)-1].EndByte():f.EndByte()], []byte(key)) {
						safe = false
					}
					break
				}
				if ty == "" && val != nil {
					ty = s.inferExprTypeLocked(doc.path, f, val, w)
				}
				if ty == "" || ty == "any" || ty == "void" {
					safe = false
				}
				args = append(args, key)
				params = append(params, key+": "+ty)
			}
			return gts.WalkContinue
		})
	}
	if !safe {
		return nil
	}
	helper := "\n\nfunc " + name + "(" + strings.Join(params, ", ") + ") {\n    " + text + "\n}"
	return []TextEdit{{r, name + "(" + strings.Join(args, ", ") + ")"}, insertAt(doc.nodeRange(f).End, helper)}
}
