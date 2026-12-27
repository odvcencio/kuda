package frontend

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"

	"m31labs.dev/mdpp"
	mdppfmt "m31labs.dev/mdpp/fmt"
	mdpplint "m31labs.dev/mdpp/lint"
)

// MDPPRenderOptions configures Markdown++ HTML rendering through m31labs.dev/mdpp
// with Kuda code fences highlighted via frontend.HighlightHTML (gotreesitter + kuda.bin).
type MDPPRenderOptions struct {
	HeadingIDs       bool
	UniqueHeadingIDs bool
	HighlightCode    bool
	Slides           bool
	UnsafeHTML       bool
	GrammarBlobPath  string
	QueryPath        string
}

// MDPPKudaFence records a fenced ```kuda or ```kd code block extracted from Markdown++ source.
type MDPPKudaFence struct {
	Language  string `json:"language"`
	Meta      string `json:"meta,omitempty"`
	Source    string `json:"source"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

// MDPPDiagnostic is a lint finding returned by LintMDPP.
type MDPPDiagnostic struct {
	Line     int    `json:"line"`
	Col      int    `json:"col"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// RenderMDPP parses src as Markdown++ and renders safe HTML. Fenced code blocks
// tagged kuda, kd, or kdm are highlighted using Kuda's tree-sitter grammar and
// highlights.scm; all other languages delegate to mdpp's built-in highlighter.
func RenderMDPP(src []byte, opts MDPPRenderOptions) (string, error) {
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
				hl, herr := HighlightHTML([]byte(n.Literal), HighlightOptions{
					GrammarBlobPath: opts.GrammarBlobPath,
					QueryPath:       opts.QueryPath,
				})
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

// ResolveMDPPFilePath validates relPath against traversal or absolute escapes
// relative to baseFile's directory and returns the resolved path.
func ResolveMDPPFilePath(baseFile, relPath string) (string, error) {
	if strings.TrimSpace(relPath) == "" {
		return "", fmt.Errorf("mdpp_file path must not be empty")
	}
	if filepath.IsAbs(relPath) {
		return "", fmt.Errorf("mdpp_file path %q must be relative", relPath)
	}
	cleaned := filepath.Clean(relPath)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("mdpp_file path %q must not escape the source directory", relPath)
	}
	baseDir := filepath.Dir(baseFile)
	return filepath.Join(baseDir, cleaned), nil
}

// RenderMDPPFile safely resolves relPath relative to baseFile, reads the file,
// and renders it as HTML via RenderMDPP.
func RenderMDPPFile(baseFile, relPath string, opts MDPPRenderOptions) ([]byte, error) {
	full, err := ResolveMDPPFilePath(baseFile, relPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("read mdpp_file %q: %w", relPath, err)
	}
	rendered, err := RenderMDPP(raw, opts)
	if err != nil {
		return nil, fmt.Errorf("render mdpp_file %q: %w", relPath, err)
	}
	return []byte(rendered), nil
}

// ExtractMDPPKudaFences extracts all ```kuda and ```kd fenced code blocks from src,
// skipping fences whose info line / metadata contains no_check or ignore.
func ExtractMDPPKudaFences(src []byte) ([]MDPPKudaFence, error) {
	doc, err := mdpp.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("parse markdown++: %w", err)
	}
	lines := bytes.Split(doc.Source, []byte("\n"))
	var out []MDPPKudaFence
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
		out = append(out, MDPPKudaFence{
			Language:  lang,
			Meta:      meta,
			Source:    n.Literal,
			StartLine: n.Range.StartLine,
			EndLine:   n.Range.EndLine,
		})
	}
	return out, nil
}

// LintMDPP parses src as Markdown++ and returns structured mdpp lint diagnostics.
func LintMDPP(src []byte) ([]MDPPDiagnostic, error) {
	doc, err := mdpp.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("parse markdown++: %w", err)
	}
	raw := mdpplint.Lint(doc)
	out := make([]MDPPDiagnostic, 0, len(raw))
	for _, d := range raw {
		sev := "warning"
		switch d.Severity {
		case mdpplint.SeverityError:
			sev = "error"
		case mdpplint.SeverityInfo:
			sev = "info"
		}
		out = append(out, MDPPDiagnostic{
			Line:     d.Range.StartLine,
			Col:      d.Range.StartCol,
			Severity: sev,
			Code:     d.Code,
			Message:  d.Message,
		})
	}
	return out, nil
}

// FormatMDPP formats Markdown++ source using mdpp/fmt.
func FormatMDPP(src []byte) ([]byte, error) {
	return mdppfmt.Format(src)
}
