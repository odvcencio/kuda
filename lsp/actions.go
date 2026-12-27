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
	IsPreferred bool           `json:"isPreferred,omitempty"`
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
