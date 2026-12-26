package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Canonical CSS Cascade Layer order emitted by ScopedStyle.
const (
	LayerReset      = "reset"
	LayerTokens     = "tokens"
	LayerBase       = "base"
	LayerComponents = "components"
	LayerUtilities  = "utilities"
)

// StyleDecl is a deterministic CSS property:value declaration.
type StyleDecl struct {
	Prop  string
	Value string
}

// StyleRule defines one scoped CSS rule block.
type StyleRule struct {
	Selector string
	Decls    []StyleDecl
}

// ScopedStyle provides collision-free deterministic `[data-kd-s="<hash>"]` CSS
// scoping with explicit Cascade Layers and light/dark theme tokens.
type ScopedStyle struct {
	Name       string
	Scope      string // Deterministic 8-hex SHA-256 scope hash.
	Layer      string // One of reset, tokens, base, components, utilities.
	Tokens     []CSSToken
	DarkTokens []CSSToken
	Rules      []StyleRule
}

// NewScopedStyle constructs a validated ScopedStyle with a deterministic 8-hex hash.
func NewScopedStyle(name, layer string, rules ...StyleRule) (*ScopedStyle, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("web: ScopedStyle requires non-empty name")
	}
	layer = strings.TrimSpace(layer)
	if layer == "" {
		layer = LayerComponents
	}
	if !isValidLayer(layer) {
		return nil, fmt.Errorf("web: invalid CSS layer %q", layer)
	}
	s := &ScopedStyle{
		Name:  name,
		Layer: layer,
		Rules: append([]StyleRule(nil), rules...),
	}
	if _, err := s.validateAndHash(); err != nil {
		return nil, err
	}
	return s, nil
}

// WithTokens attaches light/default and optional dark-mode `--kd-*` design tokens.
func (s *ScopedStyle) WithTokens(light, dark []CSSToken) (*ScopedStyle, error) {
	if s == nil {
		return nil, fmt.Errorf("web: nil ScopedStyle")
	}
	s.Tokens = append([]CSSToken(nil), light...)
	s.DarkTokens = append([]CSSToken(nil), dark...)
	if _, err := s.validateAndHash(); err != nil {
		return nil, err
	}
	return s, nil
}

// ScopeAttr returns the scoping attribute `data-kd-s="<hash>"`.
func (s *ScopedStyle) ScopeAttr() Attr {
	return A("data-kd-s", s.Scope)
}

// ApplyTo attaches `data-kd-s="<hash>"` to a root element node (copying attrs slice).
func (s *ScopedStyle) ApplyTo(n Node) Node {
	if s == nil || s.Scope == "" || n.Kind != NodeElement && n.Kind != NodeIsland && n.Kind != NodeCanvas3D {
		return n
	}
	cp := n
	cp.Attrs = append([]Attr(nil), n.Attrs...)
	cp.Attrs = setOrReplaceAttr(cp.Attrs, "data-kd-s", s.Scope)
	return cp
}

// RenderCSS emits validated, cascade-layered, deterministically scoped CSS with
// light/dark `prefers-color-scheme` and `[data-theme="dark"]` token blocks.
func (s *ScopedStyle) RenderCSS() (string, error) {
	if s == nil {
		return "", nil
	}
	if _, err := s.validateAndHash(); err != nil {
		return "", err
	}
	scopeSel := fmt.Sprintf(`[data-kd-s="%s"]`, s.Scope)

	var sb strings.Builder
	sb.WriteString("@layer reset, tokens, base, components, utilities;")

	if len(s.Tokens) > 0 || len(s.DarkTokens) > 0 {
		sb.WriteString("@layer tokens{")
		if len(s.Tokens) > 0 {
			sb.WriteString(scopeSel)
			sb.WriteByte('{')
			for _, tok := range s.Tokens {
				sb.WriteString(tok.Name)
				sb.WriteByte(':')
				sb.WriteString(strings.TrimSpace(tok.Value))
				sb.WriteByte(';')
			}
			sb.WriteByte('}')
		}
		if len(s.DarkTokens) > 0 {
			var darkDecls strings.Builder
			for _, tok := range s.DarkTokens {
				darkDecls.WriteString(tok.Name)
				darkDecls.WriteByte(':')
				darkDecls.WriteString(strings.TrimSpace(tok.Value))
				darkDecls.WriteByte(';')
			}
			// Respect both OS preference and explicit theme toggle attribute.
			sb.WriteString("@media (prefers-color-scheme:dark){")
			sb.WriteString(scopeSel)
			sb.WriteByte('{')
			sb.WriteString(darkDecls.String())
			sb.WriteString("}}")
			sb.WriteString(`[data-theme="dark"]`)
			sb.WriteString(scopeSel)
			sb.WriteByte('{')
			sb.WriteString(darkDecls.String())
			sb.WriteByte('}')
		}
		sb.WriteByte('}')
	}

	if len(s.Rules) > 0 {
		sb.WriteString("@layer ")
		sb.WriteString(s.Layer)
		sb.WriteByte('{')
		for _, r := range s.Rules {
			if len(r.Decls) == 0 {
				continue
			}
			scopedSel := scopeSelectorList(r.Selector, scopeSel)
			sb.WriteString(scopedSel)
			sb.WriteByte('{')
			for _, d := range r.Decls {
				sb.WriteString(strings.TrimSpace(d.Prop))
				sb.WriteByte(':')
				sb.WriteString(strings.TrimSpace(d.Value))
				sb.WriteByte(';')
			}
			sb.WriteByte('}')
		}
		sb.WriteByte('}')
	}

	css := sb.String()
	if err := SanitizeCSS(css); err != nil {
		return "", err
	}
	return css, nil
}

func (s *ScopedStyle) validateAndHash() (string, error) {
	if !isValidLayer(s.Layer) {
		return "", fmt.Errorf("web: invalid CSS layer %q", s.Layer)
	}
	h := sha256.New()
	_, _ = h.Write([]byte("kd-style\x00" + s.Name + "\x00" + s.Layer + "\x00"))
	for _, tok := range s.Tokens {
		if !strings.HasPrefix(tok.Name, "--kd-") || !isSafeCSSIdent(tok.Name) {
			return "", fmt.Errorf("%w: token %q must start with --kd-", ErrUnsafeCSS, tok.Name)
		}
		if !isSafeCSSValue(tok.Value) {
			return "", fmt.Errorf("%w: unsafe token value for %q: %q", ErrUnsafeCSS, tok.Name, tok.Value)
		}
		_, _ = h.Write([]byte("T:" + tok.Name + "=" + strings.TrimSpace(tok.Value) + "\x00"))
	}
	for _, tok := range s.DarkTokens {
		if !strings.HasPrefix(tok.Name, "--kd-") || !isSafeCSSIdent(tok.Name) {
			return "", fmt.Errorf("%w: dark token %q must start with --kd-", ErrUnsafeCSS, tok.Name)
		}
		if !isSafeCSSValue(tok.Value) {
			return "", fmt.Errorf("%w: unsafe dark token value for %q: %q", ErrUnsafeCSS, tok.Name, tok.Value)
		}
		_, _ = h.Write([]byte("D:" + tok.Name + "=" + strings.TrimSpace(tok.Value) + "\x00"))
	}
	for _, r := range s.Rules {
		sel := strings.TrimSpace(r.Selector)
		if sel == "" || strings.ContainsAny(sel, "{}<>;\\") || strings.Contains(strings.ToLower(sel), "@import") || strings.Contains(sel, "/*") || strings.Contains(sel, "*/") {
			return "", fmt.Errorf("%w: unsafe selector %q", ErrUnsafeCSS, r.Selector)
		}
		_, _ = h.Write([]byte("S:" + sel + "\x00"))
		for _, d := range r.Decls {
			prop := strings.TrimSpace(d.Prop)
			if !isSafeCSSIdent(prop) {
				return "", fmt.Errorf("%w: unsafe property %q", ErrUnsafeCSS, d.Prop)
			}
			if !isSafeCSSValue(d.Value) {
				return "", fmt.Errorf("%w: unsafe value for %q: %q", ErrUnsafeCSS, prop, d.Value)
			}
			_, _ = h.Write([]byte("P:" + prop + "=" + strings.TrimSpace(d.Value) + "\x00"))
		}
	}
	sum := h.Sum(nil)
	s.Scope = hex.EncodeToString(sum[:4])
	return s.Scope, nil
}

func isValidLayer(layer string) bool {
	switch layer {
	case LayerReset, LayerTokens, LayerBase, LayerComponents, LayerUtilities:
		return true
	default:
		return false
	}
}

func scopeSelectorList(list, scopeSel string) string {
	parts := strings.Split(list, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		sel := strings.TrimSpace(p)
		if sel == "" {
			continue
		}
		if sel == ":scope" || sel == "&" {
			out = append(out, scopeSel)
		} else if strings.HasPrefix(sel, "&") {
			out = append(out, scopeSel+sel[1:])
		} else {
			out = append(out, scopeSel+" "+sel)
		}
	}
	return strings.Join(out, ",")
}

var (
	cssAtImportRe    = regexp.MustCompile(`(?i)@import\b`)
	cssDangerousFnRe = regexp.MustCompile(`(?i)(?:expression\s*\(|url\s*\(\s*["']?\s*(?:javascript|vbscript|data\s*:\s*text/html)|(?:^|[;{\s])behavior\s*:|-moz-binding\s*:|javascript\s*:|vbscript\s*:|</style)`)
)

// SanitizeCSS rejects dangerous CSS constructs (`@import`, `javascript:`,
// `vbscript:`, `data:text/html`, `expression(`, `behavior:`, `-moz-binding:`,
// `</style`, unclosed `/*` comments, and unbalanced `{}` braces).
func SanitizeCSS(raw string) error {
	// Strip ASCII control characters when checking obfuscated keywords.
	var compact strings.Builder
	compact.Grow(len(raw))
	depth := 0
	inComment := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inComment {
			if c == '*' && i+1 < len(raw) && raw[i+1] == '/' {
				inComment = false
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '*' {
			inComment = true
			i++
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth < 0 {
				return fmt.Errorf("%w: unbalanced closing brace", ErrUnsafeCSS)
			}
		}
		if c >= 0x20 && c != 0x7f {
			compact.WriteByte(c)
		}
	}
	if inComment {
		return fmt.Errorf("%w: unclosed CSS comment", ErrUnsafeCSS)
	}
	if depth != 0 {
		return fmt.Errorf("%w: unbalanced CSS braces (depth=%d)", ErrUnsafeCSS, depth)
	}
	norm := compact.String()
	if cssAtImportRe.MatchString(norm) {
		return fmt.Errorf("%w: @import is disallowed", ErrUnsafeCSS)
	}
	if cssDangerousFnRe.MatchString(norm) {
		return fmt.Errorf("%w: forbidden CSS function or scheme", ErrUnsafeCSS)
	}
	return nil
}

// ContrastResult reports exact WCAG 2.1 relative-luminance contrast metrics.
type ContrastResult struct {
	Foreground string  `json:"foreground"`
	Background string  `json:"background"`
	Ratio      float64 `json:"ratio"`
	AANormal   bool    `json:"aa_normal"`  // >= 4.5:1
	AALarge    bool    `json:"aa_large"`   // >= 3.0:1
	AAANormal  bool    `json:"aaa_normal"` // >= 7.0:1
	AAALarge   bool    `json:"aaa_large"`  // >= 4.5:1
}

// AuditContrast computes the WCAG 2.1 contrast ratio between two opaque CSS hex
// colors (`#rgb` or `#rrggbb`).
func AuditContrast(fgHex, bgHex string) (ContrastResult, error) {
	fr, fg, fb, err := parseHexRGB(fgHex)
	if err != nil {
		return ContrastResult{}, fmt.Errorf("web: foreground color: %w", err)
	}
	br, bg, bb, err := parseHexRGB(bgHex)
	if err != nil {
		return ContrastResult{}, fmt.Errorf("web: background color: %w", err)
	}
	l1 := relLuminance(fr, fg, fb)
	l2 := relLuminance(br, bg, bb)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	ratio := (l1 + 0.05) / (l2 + 0.05)
	return ContrastResult{
		Foreground: strings.ToLower(strings.TrimSpace(fgHex)),
		Background: strings.ToLower(strings.TrimSpace(bgHex)),
		Ratio:      ratio,
		AANormal:   ratio >= 4.5,
		AALarge:    ratio >= 3.0,
		AAANormal:  ratio >= 7.0,
		AAALarge:   ratio >= 4.5,
	}, nil
}

// AuditTokenContrast resolves fgToken and bgToken from ts and audits their WCAG 2.1 contrast.
func AuditTokenContrast(ts *TokenSheet, fgToken, bgToken string) (ContrastResult, error) {
	if ts == nil {
		return ContrastResult{}, fmt.Errorf("web: nil TokenSheet")
	}
	var fg, bg string
	for _, tok := range ts.Tokens {
		if tok.Name == fgToken {
			fg = tok.Value
		}
		if tok.Name == bgToken {
			bg = tok.Value
		}
	}
	if fg == "" {
		return ContrastResult{}, fmt.Errorf("web: token %q not found", fgToken)
	}
	if bg == "" {
		return ContrastResult{}, fmt.Errorf("web: token %q not found", bgToken)
	}
	return AuditContrast(fg, bg)
}

func parseHexRGB(s string) (uint8, uint8, uint8, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "#") {
		return 0, 0, 0, fmt.Errorf("expected #rgb or #rrggbb, got %q", s)
	}
	hx := s[1:]
	if len(hx) == 3 {
		hx = string([]byte{hx[0], hx[0], hx[1], hx[1], hx[2], hx[2]})
	}
	if len(hx) != 6 {
		return 0, 0, 0, fmt.Errorf("expected 3 or 6 hex digits, got %q", s)
	}
	v, err := strconv.ParseUint(hx, 16, 32)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("invalid hex color %q: %w", s, err)
	}
	return uint8((v >> 16) & 0xff), uint8((v >> 8) & 0xff), uint8(v & 0xff), nil
}

func relLuminance(r, g, b uint8) float64 {
	lin := func(c uint8) float64 {
		s := float64(c) / 255.0
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
