package frontend

import (
	"fmt"
	"html"
	"os"
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/grammar"
)

// HighlightSpan describes one projected, non-overlapping syntax-highlighted byte range
// in the original (pre-ASI) source slice.
type HighlightSpan struct {
	Start   uint32 `json:"start"`
	End     uint32 `json:"end"`
	Capture string `json:"capture"`
	Class   string `json:"class"`
}

// HighlightOptions configures the grammar blob and tree-sitter highlight query used
// by HighlightSpans and HighlightHTML. Empty paths select the embedded grammar assets.
type HighlightOptions struct {
	GrammarBlobPath string
	QueryPath       string
}

// CaptureClass maps a tree-sitter capture name from grammar/highlights.scm to its
// HTML CSS token class. Unknown captures return "".
func CaptureClass(capture string) string {
	switch capture {
	case "comment":
		return "tk-com"
	case "keyword":
		return "tk-kw"
	case "keyword.modifier":
		return "tk-mod"
	case "type", "type.builtin", "type.definition", "type.parameter":
		return "tk-ty"
	case "function", "function.call", "function.method":
		return "tk-fn"
	case "attribute":
		return "tk-at"
	case "string.special.path":
		return "tk-path"
	case "constant", "constant.builtin":
		return "tk-const"
	case "boolean":
		return "tk-bool"
	case "string":
		return "tk-str"
	case "number", "number.float":
		return "tk-num"
	case "property":
		return "tk-prop"
	case "variable.parameter":
		return "tk-param"
	case "namespace":
		return "tk-ns"
	}
	switch {
	case strings.HasPrefix(capture, "keyword."):
		return "tk-kw"
	case strings.HasPrefix(capture, "type."):
		return "tk-ty"
	case strings.HasPrefix(capture, "function."):
		return "tk-fn"
	case strings.HasPrefix(capture, "string."):
		return "tk-str"
	case strings.HasPrefix(capture, "number."):
		return "tk-num"
	default:
		return ""
	}
}

func loadHighlightAssets(opts HighlightOptions) (*gts.Language, string, error) {
	var lang *gts.Language
	var err error
	if opts.GrammarBlobPath != "" {
		blob, rerr := os.ReadFile(opts.GrammarBlobPath)
		if rerr != nil {
			return nil, "", fmt.Errorf("read grammar blob %s: %w", opts.GrammarBlobPath, rerr)
		}
		lang, err = walk.LanguageFromBlob(grammar.LanguageName, blob)
		if err != nil {
			return nil, "", fmt.Errorf("load grammar blob %s: %w", opts.GrammarBlobPath, err)
		}
	} else {
		lang, err = grammar.Language()
		if err != nil {
			return nil, "", fmt.Errorf("load embedded grammar: %w", err)
		}
	}

	query := grammar.HighlightQuery()
	if opts.QueryPath != "" {
		raw, rerr := os.ReadFile(opts.QueryPath)
		if rerr != nil {
			return nil, "", fmt.Errorf("read highlight query %s: %w", opts.QueryPath, rerr)
		}
		query = string(raw)
	}
	return lang, query, nil
}

// HighlightSpans parses src with gotreesitter (after ASI projection), evaluates the
// highlight query, projects ranges back onto src, removes overlaps, and coalesces
// adjacent spans sharing the same CSS class.
func HighlightSpans(src []byte, opts HighlightOptions) ([]HighlightSpan, error) {
	if len(src) == 0 {
		return nil, nil
	}
	lang, query, err := loadHighlightAssets(opts)
	if err != nil {
		return nil, err
	}
	hl, err := gts.NewHighlighter(lang, query)
	if err != nil {
		return nil, fmt.Errorf("compile highlight query: %w", err)
	}

	asiSrc, asiMap := InsertSemicolonsWithMap(src)
	ranges := hl.Highlight(asiSrc)

	srcLen := uint32(len(src))
	projected := make([]HighlightSpan, 0, len(ranges))
	for _, r := range ranges {
		cls := CaptureClass(r.Capture)
		if cls == "" {
			continue
		}
		start, end := asiMap.ProjectRange(r.StartByte, r.EndByte)
		if end > srcLen {
			end = srcLen
		}
		if start >= end {
			continue
		}
		projected = append(projected, HighlightSpan{
			Start:   start,
			End:     end,
			Capture: r.Capture,
			Class:   cls,
		})
	}

	sort.Slice(projected, func(i, j int) bool {
		if projected[i].Start != projected[j].Start {
			return projected[i].Start < projected[j].Start
		}
		return projected[i].End < projected[j].End
	})

	out := make([]HighlightSpan, 0, len(projected))
	var prevEnd uint32
	for _, sp := range projected {
		if sp.Start < prevEnd {
			sp.Start = prevEnd
		}
		if sp.Start >= sp.End {
			continue
		}
		if n := len(out); n > 0 && out[n-1].End == sp.Start && out[n-1].Class == sp.Class {
			out[n-1].End = sp.End
		} else {
			out = append(out, sp)
		}
		prevEnd = sp.End
	}
	return out, nil
}

// HighlightHTML renders src as an HTML fragment using <span class="tk-*"> wrappers
// with all text escaped via html.EscapeString. Stripping the span tags and
// unescaping HTML reproduces string(src) byte-for-byte.
func HighlightHTML(src []byte, opts HighlightOptions) (string, error) {
	spans, err := HighlightSpans(src, opts)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(len(src) * 2)
	var cursor uint32
	for _, sp := range spans {
		if sp.Start > cursor {
			b.WriteString(html.EscapeString(string(src[cursor:sp.Start])))
		}
		b.WriteString(`<span class="`)
		b.WriteString(sp.Class)
		b.WriteString(`">`)
		b.WriteString(html.EscapeString(string(src[sp.Start:sp.End])))
		b.WriteString(`</span>`)
		cursor = sp.End
	}
	if int(cursor) < len(src) {
		b.WriteString(html.EscapeString(string(src[cursor:])))
	}
	return b.String(), nil
}
