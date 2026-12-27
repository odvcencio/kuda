package lsp

import (
	"fmt"
	"sort"
	"strings"
)

// SemanticTokens legend advertised in `initialize` (LSP 3.17).
var semanticTokenTypes = []string{
	"comment",       // 0
	"keyword",       // 1
	"type",          // 2
	"class",         // 3
	"enum",          // 4
	"interface",     // 5
	"struct",        // 6
	"typeParameter", // 7
	"parameter",     // 8
	"variable",      // 9
	"property",      // 10
	"enumMember",    // 11
	"function",      // 12
	"method",        // 13
	"macro",         // 14
	"string",        // 15
	"number",        // 16
	"operator",      // 17
}

var semanticTokenModifiers = []string{
	"declaration",    // 1 << 0
	"definition",     // 1 << 1
	"readonly",       // 1 << 2
	"defaultLibrary", // 1 << 3
	"modification",   // 1 << 4
}

const (
	semModDeclaration    = 1 << 0
	semModDefinition     = 1 << 1
	semModReadonly       = 1 << 2
	semModDefaultLibrary = 1 << 3
)

type SemanticTokens struct {
	ResultID string   `json:"resultId"`
	Data     []uint32 `json:"data"`
}

func captureToSemanticToken(capture string) (tokType uint32, mods uint32, ok bool) {
	switch capture {
	case "comment":
		return 0, 0, true
	case "keyword":
		return 1, 0, true
	case "keyword.modifier":
		return 1, semModReadonly, true
	case "type.builtin":
		return 2, semModDefaultLibrary, true
	case "type.definition":
		return 2, semModDeclaration | semModDefinition, true
	case "type":
		return 2, 0, true
	case "variable.parameter":
		return 8, semModDeclaration, true
	case "property":
		return 10, 0, true
	case "constant":
		return 11, 0, true
	case "constant.builtin", "boolean":
		return 1, semModDefaultLibrary, true
	case "function":
		return 12, semModDeclaration | semModDefinition, true
	case "function.call":
		return 12, 0, true
	case "attribute":
		return 14, 0, true
	case "string", "string.special.path":
		return 15, 0, true
	case "number", "number.float":
		return 16, 0, true
	default:
		if strings.HasPrefix(capture, "keyword") {
			return 1, 0, true
		}
		if strings.HasPrefix(capture, "type") {
			return 2, 0, true
		}
		if strings.HasPrefix(capture, "function") {
			return 12, 0, true
		}
		if strings.HasPrefix(capture, "string") {
			return 15, 0, true
		}
		if strings.HasPrefix(capture, "number") {
			return 16, 0, true
		}
		return 0, 0, false
	}
}

type absSemanticToken struct {
	line, start, length, tokType, mods uint32
}

func (s *Server) semanticTokens(uri, previous string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	full, err := s.tokensLocked(uri)
	if err != nil {
		return nil, err
	}
	s.tokenSeq++
	full.ResultID = fmt.Sprintf("st-%d", s.tokenSeq)
	var result any = full
	for _, entry := range s.tokenCache {
		if entry.uri == uri && entry.ResultID == previous {
			result = SemanticTokensDelta{full.ResultID, tokenEdits(entry.Data, full.Data)}
			break
		}
	}
	if len(s.tokenCache) == 32 {
		copy(s.tokenCache, s.tokenCache[1:])
		s.tokenCache = s.tokenCache[:31]
	}
	s.tokenCache = append(s.tokenCache, tokenEntry{uri, *full})
	return result, nil
}

type tokenEntry struct {
	uri string
	SemanticTokens
}

type SemanticTokensDelta struct {
	ResultID string               `json:"resultId"`
	Edits    []SemanticTokensEdit `json:"edits"`
}

type SemanticTokensEdit struct {
	Start       int      `json:"start"`
	DeleteCount int      `json:"deleteCount"`
	Data        []uint32 `json:"data"`
}

func tokenEdits(a, b []uint32) []SemanticTokensEdit {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if i == len(a) && i == len(b) {
		return []SemanticTokensEdit{}
	}
	for len(a) > i && len(b) > i && a[len(a)-1] == b[len(b)-1] {
		a = a[:len(a)-1]
		b = b[:len(b)-1]
	}
	return []SemanticTokensEdit{{i, len(a) - i, b[i:]}}
}

func (s *Server) tokensLocked(uri string) (*SemanticTokens, error) {
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return &SemanticTokens{Data: []uint32{}}, nil
	}
	ranges := s.highlighter.HighlightTreeUTF16(doc.tree)
	var toks []absSemanticToken
	for _, r := range ranges {
		tokType, mods, ok := captureToSemanticToken(r.Capture)
		if !ok {
			continue
		}
		startLine, endLine := int(r.StartPoint.Row), int(r.EndPoint.Row)
		if startLine == endLine {
			if r.EndPoint.Column > r.StartPoint.Column {
				toks = append(toks, absSemanticToken{
					line:    uint32(startLine),
					start:   r.StartPoint.Column,
					length:  r.EndPoint.Column - r.StartPoint.Column,
					tokType: tokType,
					mods:    mods,
				})
			}
			continue
		}
		// Split multi-line captures (e.g. block comments) per LSP line rules.
		for ln := startLine; ln <= endLine && ln < len(doc.lineStarts); ln++ {
			lineStart := doc.lineStarts[ln]
			lineEnd := uint32(len(doc.units))
			if ln+1 < len(doc.lineStarts) {
				lineEnd = doc.lineStarts[ln+1] - 1 // exclude '\n'
			}
			var segStart, segEnd uint32
			if ln == startLine {
				segStart = lineStart + r.StartPoint.Column
				segEnd = lineEnd
			} else if ln == endLine {
				segStart = lineStart
				segEnd = min(lineEnd, lineStart+r.EndPoint.Column)
			} else {
				segStart = lineStart
				segEnd = lineEnd
			}
			if segEnd > segStart {
				toks = append(toks, absSemanticToken{
					line:    uint32(ln),
					start:   segStart - lineStart,
					length:  segEnd - segStart,
					tokType: tokType,
					mods:    mods,
				})
			}
		}
	}

	sort.Slice(toks, func(i, j int) bool {
		if toks[i].line != toks[j].line {
			return toks[i].line < toks[j].line
		}
		if toks[i].start != toks[j].start {
			return toks[i].start < toks[j].start
		}
		return toks[i].length < toks[j].length
	})

	data := make([]uint32, 0, len(toks)*5)
	var prevLine, prevStart, prevEnd uint32
	first := true
	for _, tk := range toks {
		if tk.length == 0 {
			continue
		}
		if !first && tk.line == prevLine && tk.start < prevEnd {
			// Skip overlapping spans to keep LSP delta encoding strictly valid.
			continue
		}
		deltaLine := tk.line - prevLine
		deltaStart := tk.start
		if !first && deltaLine == 0 {
			deltaStart = tk.start - prevStart
		}
		data = append(data, deltaLine, deltaStart, tk.length, tk.tokType, tk.mods)
		prevLine, prevStart, prevEnd = tk.line, tk.start, tk.start+tk.length
		first = false
	}
	return &SemanticTokens{Data: data}, nil
}
