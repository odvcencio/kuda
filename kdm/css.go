package kdm

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// computeScopeHash returns a deterministic 8-hex scope token for a component.
func computeScopeHash(pkg, compName, rawCSS string) string {
	h := sha256.New()
	h.Write([]byte(pkg))
	h.Write([]byte{0})
	h.Write([]byte(compName))
	h.Write([]byte{0})
	h.Write([]byte(strings.TrimSpace(rawCSS)))
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:4])
}

// SanitizeAndScopeCSS validates rawCSS against injection/breakout attacks
// (KD6005) and deterministically scopes selectors with `[data-kd-s="<hash>"]`
// inside `@layer components { ... }`.
func SanitizeAndScopeCSS(rawCSS, scopeHash string) (string, error) {
	if strings.TrimSpace(rawCSS) == "" {
		return "", nil
	}
	if err := validateCSS(rawCSS); err != nil {
		return "", err
	}
	scoped, err := scopeCSSBlock(rawCSS, scopeHash)
	if err != nil {
		return "", err
	}
	scoped = strings.TrimSpace(scoped)
	if scoped == "" {
		return "", nil
	}
	if strings.HasPrefix(scoped, "@layer ") {
		return scoped, nil
	}
	return "@layer components {" + scoped + "}", nil
}

// validateCSS checks rawCSS for unsafe constructs, obfuscated URL schemes,
// style-tag breakouts, unbalanced braces, and unclosed comments/strings.
func validateCSS(raw string) error {
	// Reject </style breakout regardless of case or whitespace.
	low := strings.ToLower(raw)
	if strings.Contains(low, "</style") {
		return fmt.Errorf("CSS contains forbidden </style breakout sequence")
	}

	// Scan comments, strings, and brace balance strictly.
	var stripped strings.Builder
	stripped.Grow(len(raw))
	braceDepth := 0
	var quote byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			stripped.WriteByte(c)
			if c == '\\' && i+1 < len(raw) {
				i++
				stripped.WriteByte(raw[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '*' {
			end := strings.Index(raw[i+2:], "*/")
			if end < 0 {
				return fmt.Errorf("CSS contains unclosed block comment")
			}
			i += 2 + end + 1
			stripped.WriteByte(' ')
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			stripped.WriteByte(c)
			continue
		}
		if c == '{' {
			braceDepth++
		} else if c == '}' {
			braceDepth--
			if braceDepth < 0 {
				return fmt.Errorf("CSS has unbalanced closing brace '}'")
			}
		}
		stripped.WriteByte(c)
	}
	if quote != 0 {
		return fmt.Errorf("CSS contains unclosed string literal")
	}
	if braceDepth != 0 {
		return fmt.Errorf("CSS has unbalanced braces (depth=%d)", braceDepth)
	}

	// Decode CSS backslash hex escapes (e.g. \6a -> j) and strip whitespace/controls
	// to defeat obfuscation like `url(\6a avascript:alert(1))` or `java\tscript:`.
	clean := stripped.String()
	cleanLow := strings.ToLower(clean)
	decodedLow := strings.ToLower(decodeCSSEscapes(clean))

	for _, probe := range []string{cleanLow, decodedLow} {
		compact := stripControlsAndSpaces(probe)
		if strings.Contains(compact, "@import") {
			return fmt.Errorf("CSS @import is forbidden in scoped .kdm <style> blocks")
		}
		if strings.Contains(compact, "expression(") {
			return fmt.Errorf("CSS expression() is forbidden")
		}
		if strings.Contains(compact, "behavior:") {
			return fmt.Errorf("CSS behavior: is forbidden")
		}
		if strings.Contains(compact, "-moz-binding:") {
			return fmt.Errorf("CSS -moz-binding: is forbidden")
		}
		if strings.Contains(compact, "javascript:") {
			return fmt.Errorf("CSS javascript: URL scheme is forbidden")
		}
		if strings.Contains(compact, "vbscript:") {
			return fmt.Errorf("CSS vbscript: URL scheme is forbidden")
		}
		if strings.Contains(compact, "data:text/html") {
			return fmt.Errorf("CSS data:text/html URL is forbidden")
		}
		if strings.Contains(compact, "data:image/svg+xml") {
			return fmt.Errorf("CSS data:image/svg+xml URL is forbidden")
		}
		if strings.Contains(probe, "</style") {
			return fmt.Errorf("CSS contains forbidden </style breakout sequence")
		}
	}

	return nil
}

// decodeCSSEscapes decodes simple CSS \xx.. hex escapes and single-char escapes.
func decodeCSSEscapes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		j := i + 1
		hexStart := j
		for j < len(s) && j-hexStart < 6 && isHexDigit(s[j]) {
			j++
		}
		if j > hexStart {
			if v, err := strconv.ParseUint(s[hexStart:j], 16, 32); err == nil && v > 0 && v <= 0x10ffff {
				b.WriteRune(rune(v))
				if j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
					j++
				}
				i = j - 1
				continue
			}
		}
		b.WriteByte(s[i+1])
		i++
	}
	return b.String()
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func stripControlsAndSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// scopeCSSBlock rewrites selectors in a CSS block to include [data-kd-s="<hash>"].
// Comments are stripped and whitespace normalized deterministically.
func scopeCSSBlock(css, scopeHash string) (string, error) {
	css = stripCSSComments(css)
	var out strings.Builder
	attrSel := `[data-kd-s="` + scopeHash + `"]`
	i := 0
	for i < len(css) {
		// Skip whitespace.
		for i < len(css) && isCSSSpace(css[i]) {
			i++
		}
		if i >= len(css) {
			break
		}
		// Find selector / at-rule header up to '{' or ';'.
		hdrStart := i
		var quote byte
		for i < len(css) {
			c := css[i]
			if quote != 0 {
				if c == '\\' && i+1 < len(css) {
					i += 2
					continue
				}
				if c == quote {
					quote = 0
				}
				i++
				continue
			}
			if c == '\'' || c == '"' {
				quote = c
				i++
				continue
			}
			if c == '{' || c == ';' {
				break
			}
			i++
		}
		hdr := strings.TrimSpace(css[hdrStart:i])
		if i >= len(css) {
			if hdr != "" {
				return "", fmt.Errorf("CSS unexpected trailing tokens %q", hdr)
			}
			break
		}
		if css[i] == ';' {
			// Statement at-rule (e.g. @charset or @layer reset, tokens;).
			if hdr != "" {
				out.WriteString(collapseSpaces(hdr))
				out.WriteByte(';')
			}
			i++
			continue
		}
		// Matched '{' ... '}' block.
		blockStart := i + 1
		depth := 1
		i++
		quote = 0
		for i < len(css) && depth > 0 {
			c := css[i]
			if quote != 0 {
				if c == '\\' && i+1 < len(css) {
					i += 2
					continue
				}
				if c == quote {
					quote = 0
				}
				i++
				continue
			}
			if c == '\'' || c == '"' {
				quote = c
				i++
				continue
			}
			if c == '{' {
				depth++
			} else if c == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
			i++
		}
		if depth != 0 {
			return "", fmt.Errorf("CSS unbalanced braces")
		}
		body := strings.TrimSpace(css[blockStart:i])
		i++ // consume '}'

		if strings.HasPrefix(hdr, "@") {
			hdrLow := strings.ToLower(hdr)
			if strings.HasPrefix(hdrLow, "@keyframes") || strings.HasPrefix(hdrLow, "@font-face") {
				out.WriteString(collapseSpaces(hdr))
				out.WriteByte('{')
				out.WriteString(normalizeCSSDecls(body))
				out.WriteByte('}')
				continue
			}
			// Recursive conditional at-rule (@media, @supports, @container, @layer).
			inner, err := scopeCSSBlock(body, scopeHash)
			if err != nil {
				return "", err
			}
			out.WriteString(collapseSpaces(hdr))
			out.WriteByte('{')
			out.WriteString(inner)
			out.WriteByte('}')
			continue
		}

		// Regular rule: scope each comma-separated selector.
		sels := splitTopLevelComma(hdr)
		for si, sel := range sels {
			if si > 0 {
				out.WriteByte(',')
			}
			out.WriteString(scopeSingleSelector(strings.TrimSpace(sel), attrSel))
		}
		out.WriteByte('{')
		out.WriteString(normalizeCSSDecls(body))
		out.WriteByte('}')
	}
	return out.String(), nil
}

func scopeSingleSelector(sel, attrSel string) string {
	sel = collapseSpaces(sel)
	if sel == "" || attrSel == "" {
		return sel
	}
	// Preserve document root selectors untouched.
	if sel == ":root" || sel == "html" || sel == "body" || strings.HasPrefix(sel, ":root ") {
		return sel
	}
	// Scope each simple/compound part, attaching [data-kd-s="..."] before any pseudo-element/class.
	if strings.Contains(sel, attrSel) {
		return sel
	}
	parts := splitSelectorCombinators(sel)
	var b strings.Builder
	for _, p := range parts {
		if p.isComb {
			b.WriteString(p.text)
			continue
		}
		t := p.text
		if t == "" {
			continue
		}
		// Insert before first `:` or `::` (outside brackets/parens).
		idx := findPseudoStart(t)
		if idx == 0 {
			b.WriteString(attrSel)
			b.WriteString(t)
		} else if idx > 0 {
			b.WriteString(t[:idx])
			b.WriteString(attrSel)
			b.WriteString(t[idx:])
		} else {
			b.WriteString(t)
			b.WriteString(attrSel)
		}
	}
	return b.String()
}

type selPart struct {
	text   string
	isComb bool
}

func splitSelectorCombinators(sel string) []selPart {
	var parts []selPart
	var cur strings.Builder
	paren, bracket := 0, 0
	var quote byte
	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, selPart{text: cur.String()})
			cur.Reset()
		}
	}
	for i := 0; i < len(sel); i++ {
		c := sel[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == '\\' && i+1 < len(sel) {
				i++
				cur.WriteByte(sel[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '(':
			paren++
			cur.WriteByte(c)
		case ')':
			if paren > 0 {
				paren--
			}
			cur.WriteByte(c)
		case '[':
			bracket++
			cur.WriteByte(c)
		case ']':
			if bracket > 0 {
				bracket--
			}
			cur.WriteByte(c)
		case ' ', '>', '+', '~':
			if paren == 0 && bracket == 0 {
				flush()
				if c == ' ' {
					// Peek ahead for explicit combinator surrounded by spaces.
					j := i
					for j < len(sel) && sel[j] == ' ' {
						j++
					}
					if j < len(sel) && (sel[j] == '>' || sel[j] == '+' || sel[j] == '~') {
						k := j + 1
						for k < len(sel) && sel[k] == ' ' {
							k++
						}
						parts = append(parts, selPart{text: " " + string(sel[j]) + " ", isComb: true})
						i = k - 1
					} else {
						parts = append(parts, selPart{text: " ", isComb: true})
						i = j - 1
					}
				} else {
					parts = append(parts, selPart{text: string(c), isComb: true})
				}
				continue
			}
			cur.WriteByte(c)
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return parts
}

func findPseudoStart(s string) int {
	bracket, paren := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		switch c {
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case ':':
			if bracket == 0 && paren == 0 {
				return i
			}
		}
	}
	return -1
}

func splitTopLevelComma(s string) []string {
	var out []string
	start := 0
	paren, bracket := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			continue
		}
		switch c {
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case ',':
			if paren == 0 && bracket == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func stripCSSComments(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	var quote byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(raw) {
				i++
				b.WriteByte(raw[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '/' && i+1 < len(raw) && raw[i+1] == '*' {
			end := strings.Index(raw[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 1
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
		}
		b.WriteByte(c)
	}
	return b.String()
}

func normalizeCSSDecls(body string) string {
	// Collapse redundant whitespace outside quotes and trim trailing spaces around ; and :.
	var b strings.Builder
	b.Grow(len(body))
	var quote byte
	inSpace := false
	for i := 0; i < len(body); i++ {
		c := body[i]
		if quote != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(body) {
				i++
				b.WriteByte(body[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			if inSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			inSpace = false
			quote = c
			b.WriteByte(c)
			continue
		}
		if isCSSSpace(c) {
			inSpace = true
			continue
		}
		if inSpace && b.Len() > 0 {
			prev := b.String()[b.Len()-1]
			if prev != ':' && prev != ';' && prev != '{' && prev != '}' && prev != ',' &&
				c != ':' && c != ';' && c != '{' && c != '}' && c != ',' {
				b.WriteByte(' ')
			}
		}
		inSpace = false
		b.WriteByte(c)
	}
	return strings.TrimSpace(b.String())
}

func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isCSSSpace(c) {
			inSpace = true
			continue
		}
		if inSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		inSpace = false
		b.WriteByte(c)
	}
	return b.String()
}

func isCSSSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}
