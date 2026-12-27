package lsp

import (
	"path/filepath"
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
)

type FoldingRange struct {
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Kind      string `json:"kind,omitempty"`
}
type SelectionRange struct {
	Range  Range           `json:"range"`
	Parent *SelectionRange `json:"parent,omitempty"`
}
type DocumentHighlight struct {
	Range Range `json:"range"`
	Kind  int   `json:"kind"`
}
type DocumentLink struct {
	Range  Range  `json:"range"`
	Target string `json:"target"`
}

func (d *openDoc) nodeRange(n *gts.Node) Range {
	r := byteRangeToUTF16Range(d.tree.Source(), d.tree, n.StartByte(), n.EndByte())
	// Synthetic statement terminators have no column in the editor.
	if r.End.Line < len(d.lineStarts) {
		end := len(d.units)
		if r.End.Line+1 < len(d.lineStarts) {
			end = int(d.lineStarts[r.End.Line+1]) - 1
		}
		r.End.Character = min(r.End.Character, end-int(d.lineStarts[r.End.Line]))
	}
	return r
}

func (s *Server) folds(doc *openDoc) []FoldingRange {
	out := []FoldingRange{}
	seen := map[FoldingRange]bool{}
	add := func(f FoldingRange) {
		if f.StartLine < f.EndLine && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	group := FoldingRange{StartLine: -1, EndLine: -1}
	w := walk.NewWalker(s.lang, doc.tree.Source())
	gts.Walk(doc.tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
		t := w.Type(n)
		f := FoldingRange{int(n.StartPoint().Row), int(n.EndPoint().Row), ""}
		switch t {
		case "block", "struct_decl", "enum_decl", "trait_decl", "impl_decl", "cap_decl", "fn_decl", "test_decl", "verify_decl", "match_expr", "alt_stmt", "alt_expr":
			add(f)
		case "import_decl", "comment", "line_comment", "block_comment", "doc_comment":
			f.Kind = "comment"
			if t == "import_decl" {
				f.Kind = "imports"
			}
			if group.Kind == f.Kind && group.EndLine+1 == f.StartLine {
				group.EndLine = f.EndLine
			} else {
				add(group)
				group = f
			}
		}
		return gts.WalkContinue
	})
	add(group)
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartLine < out[j].StartLine })
	return out
}

func selections(doc *openDoc, positions []Position) []*SelectionRange {
	out := make([]*SelectionRange, 0, len(positions))
	for _, p := range positions {
		cu := doc.treeOffsetUTF16(p)
		var first, last *SelectionRange
		add := func(r Range) {
			if last != nil && (last.Range == r || !containsRange(r, last.Range)) {
				return
			}
			next := &SelectionRange{Range: r}
			if first == nil {
				first = next
			} else {
				last.Parent = next
			}
			last = next
		}
		for n := doc.tree.NamedDescendantForUTF16Range(cu, cu); n != nil && n.Parent() != nil; n = n.Parent() {
			add(doc.nodeRange(n))
		}
		add(Range{End: doc.endPositionUTF16()})
		out = append(out, first)
	}
	return out
}

func (s *Server) highlightsLocked(doc *openDoc, pos Position) []DocumentHighlight {
	out := []DocumentHighlight{}
	target, node, _ := s.resolveTargetAtLocked(doc, pos)
	if node == nil {
		return out
	}
	w := walk.NewWalker(s.lang, doc.tree.Source())
	for _, loc := range s.referencesInLocked(target, true, []string{doc.path}) {
		if loc.URI != doc.uri {
			continue
		}
		kind := 2
		n := identNodeAtUTF16(doc, loc.Range.Start, w)
		if n != nil {
			if isLocalDeclNameNode(n, w) || isTopLevelDeclNameNode(n, w) {
				kind = 3
			}
			if p := n.Parent(); p != nil && w.Type(p) == "assign_stmt" && p.NamedChild(0) == n {
				kind = 3
			}
		}
		out = append(out, DocumentHighlight{loc.Range, kind})
	}
	if len(out) == 0 {
		out = append(out, DocumentHighlight{doc.nodeRange(node), 1})
	}
	return out
}

func (s *Server) linksLocked(doc *openDoc) []DocumentLink {
	out := []DocumentLink{}
	paths := s.workspacePathsLocked()
	files := map[string]bool{}
	for _, p := range paths {
		if strings.HasSuffix(p, ".kd") && strings.HasPrefix(s.uriLocked(p), "file://") {
			files[p] = true
		}
	}
	fi := s.fileIndexLocked(doc.path)
	w := walk.NewWalker(s.lang, doc.tree.Source())
	gts.Walk(doc.tree.RootNode(), func(n *gts.Node, _ int) gts.WalkAction {
		switch w.Type(n) {
		case "import_spec":
			if fi == nil {
				break
			}
			for _, im := range fi.Imports {
				if im.Line != int(n.StartPoint().Row)+1 {
					continue
				}
				for _, path := range paths {
					if f := s.fileIndexLocked(path); files[path] && f != nil && f.Package == im.Pkg {
						out = append(out, DocumentLink{doc.nodeRange(n), s.uriLocked(path)})
						break
					}
				}
			}
		case "string_literal":
			name := strings.Trim(w.Text(n), "\"`")
			path := filepath.Join(filepath.Dir(doc.path), name)
			if !files[path] {
				path = name
			}
			if files[path] {
				out = append(out, DocumentLink{doc.nodeRange(n), s.uriLocked(path)})
			}
		}
		return gts.WalkContinue
	})
	return out
}

func containsRange(outer, inner Range) bool {
	le := func(a, b Position) bool { return a.Line < b.Line || a.Line == b.Line && a.Character <= b.Character }
	return le(outer.Start, inner.Start) && le(inner.End, outer.End)
}
