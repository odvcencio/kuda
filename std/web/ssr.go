package web

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/url"
	"strings"
)

// CSSToken defines one typed CSS custom property (--kd-*).
type CSSToken struct {
	Name  string // Must start with "--kd-".
	Value string
}

// TokenSheet renders typed CSS custom properties into a safe <style> block.
type TokenSheet struct {
	Selector string // Defaults to ":root".
	Tokens   []CSSToken
}

// RenderCSS validates all token names/values against CSS breakout and emits CSS text.
func (ts *TokenSheet) RenderCSS() (string, error) {
	if ts == nil || len(ts.Tokens) == 0 {
		return "", nil
	}
	sel := strings.TrimSpace(ts.Selector)
	if sel == "" {
		sel = ":root"
	}
	if strings.ContainsAny(sel, "{}<>;") {
		return "", fmt.Errorf("web: unsafe CSS selector %q", sel)
	}
	var sb strings.Builder
	sb.WriteString(sel)
	sb.WriteByte('{')
	for _, tok := range ts.Tokens {
		if !strings.HasPrefix(tok.Name, "--kd-") || !isSafeCSSIdent(tok.Name) {
			return "", fmt.Errorf("web: CSS token %q must start with --kd- and use safe identifier characters", tok.Name)
		}
		if !isSafeCSSValue(tok.Value) {
			return "", fmt.Errorf("web: unsafe CSS value for token %q: %q", tok.Name, tok.Value)
		}
		sb.WriteString(tok.Name)
		sb.WriteByte(':')
		sb.WriteString(strings.TrimSpace(tok.Value))
		sb.WriteByte(';')
	}
	sb.WriteByte('}')
	return sb.String(), nil
}

// PageSpec configures full-document zero-JS-by-default SSR rendering.
type PageSpec struct {
	Title          string
	Lang           string // Defaults to "en".
	Description    string
	Tokens         *TokenSheet
	Body           Node
	Slots          map[string]Node
	NavLoaderURL   string // Emitted ONLY when Body.HasManagedNav() or explicit.
	InlineNavJS    string // Optional inline < 1.5 KiB nav_loader.min.js.
	NavLoaderSRI   string // Optional W3C SRI `sha384-...` integrity hash for NavLoaderURL.
	HostBridgeURL  string // Emitted ONLY when Body.HasIslands() || Body.HasCanvas3D().
	HostBridgeSRI  string // Optional W3C SRI `sha384-...` integrity hash for HostBridgeURL.
	WasmURL        string
	WasmAssetHash  string
	WasmSRI        string      // Optional W3C SRI `sha384-...` integrity hash for WasmURL.
	Nonce          ScriptNonce // Optional CSP Level 3 nonce attached to inline <script>/<style>.
	CSP            *CSPPolicy  // Optional CSP policy metadata (callers apply header via SecurityHeaders.Apply).
	ForceNoScripts bool        // Guarantees zero <script> tags even when interactive nodes exist.
}

var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

var urlAttrs = map[string]bool{
	"href": true, "xlink:href": true, "src": true, "action": true, "formaction": true,
	"data-gosx-action": true, "data-kd-wasm": true, "poster": true,
	"cite": true, "background": true,
}

// SafeURL enforces a strict URL scheme allowlist, rejecting javascript:,
// vbscript:, data:text/html, and control-character obfuscation attempts.
func SafeURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	// Strip ASCII control chars & whitespace used in browser scheme smuggling
	// (e.g. "java\tscript:alert(1)") when inspecting scheme prefixes.
	var probe strings.Builder
	probe.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		probe.WriteByte(c)
	}
	p := probe.String()
	// Relative paths, fragments, and query URLs are always allowed.
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") ||
		strings.HasPrefix(p, "#") || strings.HasPrefix(p, "?") {
		// Reject protocol-relative only if containing dangerous control chars.
		return trimmed, true
	}
	colon := strings.IndexByte(p, ':')
	if colon < 0 {
		return trimmed, true
	}
	// A colon appearing after '/', '?', or '#' is part of path/query/fragment, not a scheme.
	if idx := strings.IndexAny(p, "/?#"); idx >= 0 && idx < colon {
		return trimmed, true
	}
	scheme := strings.ToLower(p[:colon])
	switch scheme {
	case "http", "https", "mailto", "tel":
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", false
		}
		if strings.ToLower(u.Scheme) != scheme {
			return "", false
		}
		return trimmed, true
	default:
		// Blocks javascript:, vbscript:, data:text/html, data:image/svg+xml, file:, etc.
		return "", false
	}
}

// RenderHTML streams an XSS-escaped HTML fragment for n into w.
func RenderHTML(w io.Writer, n Node) error {
	return renderNode(w, n, nil)
}

// RenderHTMLString renders n to an HTML string.
func RenderHTMLString(n Node) (string, error) {
	var buf bytes.Buffer
	if err := RenderHTML(&buf, n); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// RenderPage streams a full HTML5 document into w. Pure static pages (no managed
// nav/forms, no islands, no Canvas3D) emit strictly zero <script> tags.
func RenderPage(w io.Writer, page PageSpec) error {
	lang := page.Lang
	if lang == "" {
		lang = "en"
	}
	if _, err := io.WriteString(w, "<!doctype html><html lang=\""); err != nil {
		return err
	}
	if _, err := io.WriteString(w, html.EscapeString(lang)); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">"); err != nil {
		return err
	}
	if page.Title != "" {
		if _, err := fmt.Fprintf(w, "<title>%s</title>", html.EscapeString(page.Title)); err != nil {
			return err
		}
	}
	if page.Description != "" {
		if _, err := fmt.Fprintf(w, "<meta name=\"description\" content=\"%s\">", html.EscapeString(page.Description)); err != nil {
			return err
		}
	}
	if page.Tokens != nil && len(page.Tokens.Tokens) > 0 {
		css, err := page.Tokens.RenderCSS()
		if err != nil {
			return err
		}
		nonceAttr := ""
		if page.Nonce.val != "" {
			nonceAttr = fmt.Sprintf(` nonce="%s"`, html.EscapeString(page.Nonce.val))
		}
		if _, err := fmt.Fprintf(w, "<style%s>%s</style>", nonceAttr, escapeInlineStyle(css)); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, "</head><body>"); err != nil {
		return err
	}
	body := page.Body
	if page.WasmAssetHash != "" || page.WasmURL != "" {
		body = body.cloneWithIslandMeta(page.WasmAssetHash, page.WasmURL)
	}
	if err := renderNode(w, body, page.Slots); err != nil {
		return err
	}

	if !page.ForceNoScripts {
		needNav := body.HasManagedNav()
		needBridge := body.HasIslands() || body.HasCanvas3D()
		if needNav {
			if page.InlineNavJS != "" {
				nonceAttr := ""
				if page.Nonce.val != "" {
					nonceAttr = fmt.Sprintf(` nonce="%s"`, html.EscapeString(page.Nonce.val))
				}
				if _, err := fmt.Fprintf(w, "<script%s>", nonceAttr); err != nil {
					return err
				}
				if _, err := io.WriteString(w, escapeInlineScript(page.InlineNavJS)); err != nil {
					return err
				}
				if _, err := io.WriteString(w, "</script>"); err != nil {
					return err
				}
			} else if page.NavLoaderURL != "" {
				safe, ok := SafeURL(page.NavLoaderURL)
				if !ok {
					return fmt.Errorf("web: unsafe NavLoaderURL %q", page.NavLoaderURL)
				}
				rtAttr := ""
				if needBridge && page.HostBridgeURL != "" {
					if sb, ok2 := SafeURL(page.HostBridgeURL); ok2 {
						rtAttr = fmt.Sprintf(" data-gosx-runtime-url=\"%s\"", html.EscapeString(sb))
					}
				}
				sriAttr := ""
				if page.NavLoaderSRI != "" {
					sriAttr = fmt.Sprintf(` integrity="%s" crossorigin="anonymous"`, html.EscapeString(page.NavLoaderSRI))
				}
				nonceAttr := ""
				if page.Nonce.val != "" {
					nonceAttr = fmt.Sprintf(` nonce="%s"`, html.EscapeString(page.Nonce.val))
				}
				if _, err := fmt.Fprintf(w, "<script defer src=\"%s\"%s%s%s></script>", html.EscapeString(safe), rtAttr, sriAttr, nonceAttr); err != nil {
					return err
				}
			}
		}
		if needBridge && page.HostBridgeURL != "" {
			safe, ok := SafeURL(page.HostBridgeURL)
			if !ok {
				return fmt.Errorf("web: unsafe HostBridgeURL %q", page.HostBridgeURL)
			}
			hashAttr := ""
			if page.WasmAssetHash != "" {
				hashAttr = fmt.Sprintf(" data-kd-wasm-hash=\"%s\"", html.EscapeString(page.WasmAssetHash))
			}
			wasmSRIAttr := ""
			if page.WasmSRI != "" {
				wasmSRIAttr = fmt.Sprintf(" data-kd-wasm-sri=\"%s\"", html.EscapeString(page.WasmSRI))
			}
			wasmAttr := ""
			if page.WasmURL != "" {
				if sw, ok2 := SafeURL(page.WasmURL); ok2 {
					wasmAttr = fmt.Sprintf(" data-kd-wasm=\"%s\"", html.EscapeString(sw))
				}
			}
			sriAttr := ""
			if page.HostBridgeSRI != "" {
				sriAttr = fmt.Sprintf(` integrity="%s" crossorigin="anonymous"`, html.EscapeString(page.HostBridgeSRI))
			}
			nonceAttr := ""
			if page.Nonce.val != "" {
				nonceAttr = fmt.Sprintf(` nonce="%s"`, html.EscapeString(page.Nonce.val))
			}
			if _, err := fmt.Fprintf(w, "<script type=\"module\" src=\"%s\"%s%s%s%s%s></script>", html.EscapeString(safe), wasmAttr, hashAttr, wasmSRIAttr, sriAttr, nonceAttr); err != nil {
				return err
			}
		}
	}

	_, err := io.WriteString(w, "</body></html>")
	return err
}

func renderNode(w io.Writer, n Node, slots map[string]Node) error {
	switch n.Kind {
	case NodeText:
		_, err := io.WriteString(w, html.EscapeString(n.Text))
		return err
	case NodeFragment:
		for _, c := range n.Children {
			if err := renderNode(w, c, slots); err != nil {
				return err
			}
		}
		return nil
	case NodeSlot:
		if slots != nil {
			if sub, ok := slots[n.SlotName]; ok {
				return renderNode(w, sub, slots)
			}
		}
		for _, c := range n.Children {
			if err := renderNode(w, c, slots); err != nil {
				return err
			}
		}
		return nil
	case NodeElement, NodeIsland, NodeCanvas3D:
		tag := strings.ToLower(n.Tag)
		if !isSafeTagName(tag) {
			return fmt.Errorf("web: invalid HTML tag %q", n.Tag)
		}
		if _, err := io.WriteString(w, "<"+tag); err != nil {
			return err
		}
		for _, attr := range n.Attrs {
			if err := renderAttr(w, attr); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(w, ">"); err != nil {
			return err
		}
		if voidElements[tag] {
			return nil
		}
		// Never allow unescaped script/style breakout via element text children.
		if tag == "style" || tag == "script" {
			return fmt.Errorf("web: raw <%s> elements are disallowed in typed SSR; use TokenSheet or PageSpec", tag)
		}
		for _, c := range n.Children {
			if err := renderNode(w, c, slots); err != nil {
				return err
			}
		}
		_, err := io.WriteString(w, "</"+tag+">")
		return err
	default:
		return nil
	}
}

func renderAttr(w io.Writer, attr Attr) error {
	name := strings.ToLower(attr.Name)
	if !isSafeAttrName(name) {
		return fmt.Errorf("web: invalid HTML attribute name %q", attr.Name)
	}
	if strings.HasPrefix(name, "on") {
		return fmt.Errorf("web: inline event handler attribute %q is disallowed; use declarative islands/actions", attr.Name)
	}
	if name == "srcdoc" {
		return fmt.Errorf("web: srcdoc attribute is disallowed in typed SSR")
	}
	if attr.Bool {
		if !attr.True {
			return nil
		}
		_, err := io.WriteString(w, " "+name)
		return err
	}
	val := attr.Value
	if urlAttrs[name] {
		safe, ok := SafeURL(val)
		if !ok {
			return fmt.Errorf("web: rejected unsafe URL in attribute %q: %q", name, val)
		}
		val = safe
	}
	_, err := fmt.Fprintf(w, " %s=\"%s\"", name, html.EscapeString(val))
	return err
}

func isSafeTagName(s string) bool {
	if s == "" || !(s[0] >= 'a' && s[0] <= 'z') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func isSafeAttrName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == ':' || c == '.'
		if i == 0 {
			ok = (c >= 'a' && c <= 'z') || c == '_' || c == ':'
		}
		if !ok {
			return false
		}
	}
	return true
}

func isSafeCSSIdent(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return false
		}
	}
	return len(s) > 0
}

func isSafeCSSValue(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	if strings.ContainsAny(trimmed, ";{}<>\\") {
		return false
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "javascript:") || strings.Contains(low, "vbscript:") || strings.Contains(low, "expression(") || strings.Contains(low, "@import") || strings.Contains(low, "behavior:") || strings.Contains(low, "-moz-binding") || strings.Contains(low, "</style") || strings.Contains(low, "data:text/html") {
		return false
	}
	return true
}
