// Package mdppdoc adapts m31labs.dev/mdpp for Kuda's compile-time @mdpp /
// @mdpp_file intrinsics and `kuda md` CLI. It lives outside frontend so
// packages that import frontend (verify, legacy, kdm) never transitively depend
// on the aggregate gotreesitter/grammars catalog imported by mdpp.
package mdppdoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"m31labs.dev/mdpp"
	mdppfmt "m31labs.dev/mdpp/fmt"
	mdpplint "m31labs.dev/mdpp/lint"
)

func init() {
	frontend.RegisterMDPPRenderer(Render)
}

// Render parses src as Markdown++ and renders safe HTML. Fenced code blocks
// tagged kuda, kd, or kdm are highlighted using Kuda's tree-sitter grammar and
// highlights.scm; all other languages delegate to mdpp's built-in highlighter.
func Render(src []byte, opts frontend.MDPPRenderOptions) (string, error) {
	doc, err := mdpp.Parse(src)
	if err != nil {
		return "", fmt.Errorf("parse markdown++: %w", err)
	}
	if opts.Slides {
		doc = mdpp.SplitSlides(doc)
	}

	var highlightErr error
	ropts := mdpp.RenderOptions{
		HighlightCode:    opts.HighlightCode,
		HeadingIDs:       opts.HeadingIDs,
		UniqueHeadingIDs: opts.UniqueHeadingIDs,
		UnsafeHTML:       opts.UnsafeHTML,
	}
	if opts.HighlightCode {
		ropts.NodeRenderers = map[mdpp.NodeType]mdpp.NodeRenderer{
			mdpp.NodeCodeBlock: func(_ *mdpp.Renderer, b *strings.Builder, n *mdpp.Node) bool {
				lang := strings.ToLower(strings.TrimSpace(n.Attr("language")))
				if lang != "kuda" && lang != "kd" && lang != "kdm" {
					return false
				}
				var (
					hl   string
					herr error
				)
				if lang == "kdm" {
					hl, herr = frontend.HighlightKDMHTML([]byte(n.Literal), frontend.HighlightOptions{
						GrammarBlobPath: opts.GrammarBlobPath,
						QueryPath:       opts.QueryPath,
					})
				} else {
					hl, herr = frontend.HighlightHTML([]byte(n.Literal), frontend.HighlightOptions{
						GrammarBlobPath: opts.GrammarBlobPath,
						QueryPath:       opts.QueryPath,
					})
				}
				if herr != nil {
					highlightErr = herr
					return false
				}
				b.WriteString(`<pre class="code-block"><code class="language-`)
				b.WriteString(html.EscapeString(lang))
				b.WriteString(`">`)
				b.WriteString(hl)
				b.WriteString("</code></pre>\n")
				return true
			},
		}
	}

	out, err := mdpp.Render(doc, ropts)
	if highlightErr != nil {
		return "", fmt.Errorf("highlight kuda fence: %w", highlightErr)
	}
	if err != nil {
		return "", fmt.Errorf("render markdown++: %w", err)
	}
	return string(out), nil
}

// ExtractKudaFences extracts all ```kuda and ```kd fenced code blocks from src,
// skipping fences whose info line / metadata contains no_check or ignore.
func ExtractKudaFences(src []byte) ([]frontend.MDPPKudaFence, error) {
	doc, err := mdpp.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("parse markdown++: %w", err)
	}
	lines := bytes.Split(doc.Source, []byte("\n"))
	var out []frontend.MDPPKudaFence
	for _, n := range doc.Root.Find(mdpp.NodeCodeBlock) {
		lang := strings.ToLower(strings.TrimSpace(n.Attr("language")))
		if lang != "kuda" && lang != "kd" {
			continue
		}
		meta := ""
		if n.Range.StartLine >= 1 && n.Range.StartLine <= len(lines) {
			opening := strings.TrimSpace(string(lines[n.Range.StartLine-1]))
			trimmed := strings.TrimLeft(opening, "`~")
			trimmed = strings.TrimSpace(trimmed)
			if sp := strings.IndexAny(trimmed, " \t"); sp >= 0 {
				meta = strings.TrimSpace(trimmed[sp+1:])
			}
		}
		if hl := strings.TrimSpace(n.Attr("highlights")); hl != "" && meta == "" {
			meta = hl
		}
		if strings.Contains(meta, "no_check") || strings.Contains(meta, "ignore") {
			continue
		}
		out = append(out, frontend.MDPPKudaFence{
			Language:  lang,
			Meta:      meta,
			Source:    n.Literal,
			StartLine: n.Range.StartLine,
			EndLine:   n.Range.EndLine,
		})
	}
	return out, nil
}

// Lint parses src as Markdown++ and returns structured mdpp lint diagnostics.
func Lint(src []byte) ([]frontend.MDPPDiagnostic, error) {
	doc, err := mdpp.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("parse markdown++: %w", err)
	}
	raw := mdpplint.Lint(doc)
	out := make([]frontend.MDPPDiagnostic, 0, len(raw))
	for _, d := range raw {
		sev := "warning"
		switch d.Severity {
		case mdpplint.SeverityError:
			sev = "error"
		case mdpplint.SeverityInfo:
			sev = "info"
		}
		out = append(out, frontend.MDPPDiagnostic{
			Line:     d.Range.StartLine,
			Col:      d.Range.StartCol,
			Severity: sev,
			Code:     d.Code,
			Message:  d.Message,
		})
	}
	return out, nil
}

// Format formats Markdown++ source using mdpp/fmt.
func Format(src []byte) ([]byte, error) {
	return mdppfmt.Format(src)
}

// ParseJSON parses src as Markdown++ and returns the indented AST summary JSON.
func ParseJSON(src []byte) ([]byte, error) {
	doc, err := mdpp.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("parse markdown++: %w", err)
	}
	type nodeJSON struct {
		Type     string            `json:"type"`
		Attrs    map[string]string `json:"attrs,omitempty"`
		Literal  string            `json:"literal,omitempty"`
		Line     int               `json:"line,omitempty"`
		Children []nodeJSON        `json:"children,omitempty"`
	}
	var convert func(*mdpp.Node) nodeJSON
	convert = func(n *mdpp.Node) nodeJSON {
		out := nodeJSON{
			Type:    n.Type.String(),
			Attrs:   n.Attrs,
			Literal: n.Literal,
			Line:    n.Range.StartLine,
		}
		for _, ch := range n.Children {
			out.Children = append(out.Children, convert(ch))
		}
		return out
	}
	return json.MarshalIndent(convert(doc.Root), "", "  ")
}
