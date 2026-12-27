package lsp

import (
	"fmt"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
)

type InlayHint struct {
	Position     Position `json:"position"`
	Label        string   `json:"label"`
	Kind         int      `json:"kind,omitempty"`
	PaddingLeft  bool     `json:"paddingLeft,omitempty"`
	PaddingRight bool     `json:"paddingRight,omitempty"`
}

func (s *Server) inlayHints(uri string, rng *Range) ([]InlayHint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return []InlayHint{}, nil
	}
	src := doc.tree.Source()
	w := walk.NewWalker(s.lang, src)
	inRange := func(p Position) bool {
		if rng == nil {
			return true
		}
		if p.Line < rng.Start.Line || p.Line > rng.End.Line {
			return false
		}
		if p.Line == rng.Start.Line && p.Character < rng.Start.Character {
			return false
		}
		if p.Line == rng.End.Line && p.Character > rng.End.Character {
			return false
		}
		return true
	}

	fi := s.fileIndexLocked(doc.path)
	declByKey := make(map[string]*check.DeclHIR)
	if fi != nil {
		for _, d := range fi.Decls {
			declByKey[string(d.Kind)+":"+d.Name] = d
		}
	}

	hints := make([]InlayHint, 0, 16)
	gts.Walk(doc.tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
		switch w.Type(n) {
		case "var_spec":
			if p := n.Parent(); p == nil || (w.Type(p) != "let_stmt" && w.Type(p) != "var_stmt") {
				return gts.WalkContinue
			}
			if w.Field(n, "type") != nil {
				return gts.WalkContinue
			}
			nm := w.Field(n, "name")
			val := w.Field(n, "value")
			if nm == nil || val == nil {
				return gts.WalkContinue
			}
			ty := s.inferExprTypeLocked(doc.path, curEnclosingDecl(n, w), val, w)
			if ty == "" || ty == "void" || ty == "any" {
				return gts.WalkContinue
			}
			p := byteRangeToUTF16Range(src, doc.tree, nm.StartByte(), nm.EndByte()).End
			if inRange(p) {
				hints = append(hints, InlayHint{
					Position: p,
					Label:    ": " + ty,
					Kind:     1, // InlayHintKind.Type
				})
			}
		case "struct_decl":
			nm := w.Field(n, "name")
			if nm == nil {
				return gts.WalkContinue
			}
			d := declByKey["struct:"+w.Text(nm)]
			if d == nil {
				return gts.WalkContinue
			}
			var size uint32
			hasSize := false
			if d.HasWireSize {
				size, hasSize = d.WireSize, true
			} else if len(d.Fields) > 0 {
				allFixed := true
				for _, f := range d.Fields {
					if sz, ok := fixedWireSize(f.Type); ok {
						size += sz
					} else {
						allFixed = false
						break
					}
				}
				hasSize = allFixed
			}
			if hasSize {
				p := byteRangeToUTF16Range(src, doc.tree, nm.StartByte(), nm.EndByte()).End
				if inRange(p) {
					hints = append(hints, InlayHint{
						Position:    p,
						Label:       fmt.Sprintf("(%d B)", size),
						PaddingLeft: true,
					})
				}
			}
		case "fn_decl":
			if w.Field(n, "uses") != nil {
				return gts.WalkContinue
			}
			nm := w.Field(n, "name")
			body := w.Field(n, "body")
			if nm == nil || body == nil {
				return gts.WalkContinue
			}
			d := declByKey[string(check.KindFn)+":"+w.Text(nm)]
			if d == nil || len(d.EffUses) == 0 {
				return gts.WalkContinue
			}
			posB := int(body.StartByte())
			for posB > 0 && (src[posB-1] == ' ' || src[posB-1] == '\t') {
				posB--
			}
			p := byteOffsetToUTF16Pos(src, posB)
			if inRange(p) {
				hints = append(hints, InlayHint{
					Position:     p,
					Label:        "uses " + strings.Join(d.UsesStrings(), ", "),
					PaddingLeft:  true,
					PaddingRight: true,
				})
			}
		}
		return gts.WalkContinue
	})
	return hints, nil
}
