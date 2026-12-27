package lsp

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/verify"
)

type InlayHintConfig struct {
	Types      bool `json:"types"`
	Parameters bool `json:"parameters"`
	Sizes      bool `json:"sizes"`
	Uses       bool `json:"uses"`
	AllocFacts bool `json:"allocFacts"`
}

var defaultHints = InlayHintConfig{true, true, true, true, true}

func (s *Server) configureHints(raw json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.hints
	if json.Unmarshal(raw, &cfg) == nil {
		s.hints = cfg
	}
}

// Only show facts the verifier can establish for this document version.
func verifiedHints(doc *openDoc) map[string]*verify.FuncFreestandingInfo {
	file, diags, err := frontend.Parse(doc.path, doc.src)
	if err != nil || file == nil || len(diags) > 0 {
		return nil
	}
	checked, diags := frontend.Check(file)
	if checked == nil || len(diags) > 0 {
		return nil
	}
	mod, err := frontend.Lower(checked)
	if err != nil {
		return nil
	}
	report, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		return nil
	}
	facts := make(map[string]*verify.FuncFreestandingInfo)
	for _, info := range report.Functions {
		facts[info.Name] = info
	}
	for _, v := range report.Violations {
		delete(facts, v.Func)
	}
	return facts
}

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

	facts := sync.OnceValue(func() map[string]*verify.FuncFreestandingInfo { return verifiedHints(doc) })
	hints := make([]InlayHint, 0, 16)
	gts.Walk(doc.tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
		switch w.Type(n) {
		case "call_expr":
			if !s.hints.Parameters {
				break
			}
			target := s.calleeLocked(doc.path, n, w)
			if target == nil {
				break
			}
			j := 0
			for i := 1; i < n.NamedChildCount() && j < len(target.Params); i++ {
				arg := n.NamedChild(i)
				if strings.Contains(w.Type(arg), "comment") || w.Type(arg) == "type_args" {
					continue
				}
				name := target.Params[j].Name
				j++
				if name == "" || name == "_" || name == w.Text(arg) {
					continue
				}
				p := doc.nodeRange(arg).Start
				if inRange(p) {
					hints = append(hints, InlayHint{Position: p, Label: name + ":", Kind: 2, PaddingRight: true})
				}
			}
		case "var_spec":
			if !s.hints.Types {
				break
			}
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
			if !s.hints.Sizes {
				break
			}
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

			nm := w.Field(n, "name")
			body := w.Field(n, "body")
			if nm == nil || body == nil {
				return gts.WalkContinue
			}
			d := declByKey[string(check.KindFn)+":"+w.Text(nm)]
			if d != nil && s.hints.AllocFacts && (hasAttr(d, "@no_alloc") || hasAttr(d, "@budget")) {
				p := doc.nodeRange(nm).End
				if info := facts()[d.Name]; info != nil && inRange(p) {
					if hasAttr(d, "@no_alloc") && info.AllocBytes == 0 {
						hints = append(hints, InlayHint{Position: p, Label: "@no_alloc", PaddingLeft: true})
					}
					if info.HasStackBudget {
						hints = append(hints, InlayHint{Position: p, Label: fmt.Sprintf("stack ≤ %d B", info.StackBudgetBytes), PaddingLeft: true})
					}
				}
			}
			if !s.hints.Uses || w.Field(n, "uses") != nil || d == nil || len(d.EffUses) == 0 {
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
	if s.trustedWorkspace && s.profilePath == doc.path && s.profileSnapshot == s.snapshotIDLocked() {
		for _, h := range s.profileHints {
			if inRange(h.Position) {
				hints = append(hints, h)
			}
		}
	}
	return hints, nil
}
