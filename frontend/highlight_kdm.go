package frontend

import (
	"html"
	"strings"
	"unicode"
)

type kdmHighlighter struct {
	s   string
	n   int
	pos int
	b   strings.Builder
}

func (h *kdmHighlighter) emit(cls, text string) {
	if text == "" {
		return
	}
	if cls == "" {
		h.b.WriteString(html.EscapeString(text))
		return
	}
	h.b.WriteString(`<span class="`)
	h.b.WriteString(cls)
	h.b.WriteString(`">`)
	h.b.WriteString(html.EscapeString(text))
	h.b.WriteString(`</span>`)
}

// HighlightKDMHTML renders Kuda Markup (.kdm) source as an HTML fragment with
// <span class="tk-*"> token wrappers. It is pure Go with zero aggregate grammar
// catalog dependencies. Stripping span tags and unescaping HTML reproduces
// string(src) byte-for-byte.
func HighlightKDMHTML(src []byte, _ HighlightOptions) (string, error) {
	if len(src) == 0 {
		return "", nil
	}
	h := &kdmHighlighter{
		s: string(src),
		n: len(src),
	}
	h.b.Grow(len(src) * 2)
	h.scanTopLevel()
	return h.b.String(), nil
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentCont(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

func isKDMKeyword(w string) bool {
	switch w {
	case "package", "pkg", "import", "as", "component", "signal", "derived",
		"func", "fn", "let", "var", "const", "return", "uses", "in", "key",
		"if", "else", "for", "while", "loop", "match", "switch", "case", "default",
		"break", "continue", "defer", "errdefer", "guard", "struct", "enum",
		"trait", "impl", "cap", "capability", "linear", "spawn", "par", "alt",
		"arena", "rfork", "test", "verify", "unit", "integration", "e2e",
		"table", "property", "bench", "async", "await", "mut", "type":
		return true
	}
	return false
}

func isKDMType(w string) bool {
	switch w {
	case "str", "bool", "void", "any", "char", "usize", "isize",
		"i8", "i16", "i32", "i64", "i128",
		"u8", "u16", "u32", "u64", "u128",
		"f32", "f64",
		"u16le", "u32le", "u64le", "u16be", "u32be", "u64be",
		"i16le", "i32le", "i64le", "i16be", "i32be", "i64be",
		"Duration", "Bytes", "Money", "Arena", "Fid", "Idx",
		"Grant", "Vec", "Mask", "Self", "vec4f", "vec4i", "vec16u8", "mat4f":
		return true
	}
	return false
}

func (h *kdmHighlighter) peekWord(i int) (string, int) {
	if i >= h.n || !isIdentStart(h.s[i]) {
		return "", i
	}
	j := i + 1
	for j < h.n && isIdentCont(h.s[j]) {
		j++
	}
	return h.s[i:j], j
}

func (h *kdmHighlighter) skipWSAndCommentsPeek(i int) int {
	for i < h.n {
		if h.s[i] == ' ' || h.s[i] == '\t' || h.s[i] == '\r' || h.s[i] == '\n' {
			i++
			continue
		}
		if i+1 < h.n && h.s[i] == '/' && h.s[i+1] == '/' {
			i += 2
			for i < h.n && h.s[i] != '\n' {
				i++
			}
			continue
		}
		break
	}
	return i
}

func (h *kdmHighlighter) emitLineComment() {
	start := h.pos
	h.pos += 2
	for h.pos < h.n && h.s[h.pos] != '\n' {
		h.pos++
	}
	h.emit("tk-com", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitBlockComment() {
	start := h.pos
	h.pos += 2
	for h.pos+1 < h.n && !(h.s[h.pos] == '*' && h.s[h.pos+1] == '/') {
		h.pos++
	}
	if h.pos+1 < h.n {
		h.pos += 2
	} else {
		h.pos = h.n
	}
	h.emit("tk-com", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitHTMLComment() {
	start := h.pos
	h.pos += 4
	for h.pos+2 < h.n && !(h.s[h.pos] == '-' && h.s[h.pos+1] == '-' && h.s[h.pos+2] == '>') {
		h.pos++
	}
	if h.pos+2 < h.n {
		h.pos += 3
	} else {
		h.pos = h.n
	}
	h.emit("tk-com", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitString(quote byte) {
	start := h.pos
	h.pos++
	for h.pos < h.n {
		ch := h.s[h.pos]
		if ch == '\\' && h.pos+1 < h.n {
			h.pos += 2
			continue
		}
		h.pos++
		if ch == quote {
			break
		}
	}
	h.emit("tk-str", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitTripleString() {
	start := h.pos
	h.pos += 3
	for h.pos+2 < h.n && h.s[h.pos:h.pos+3] != `"""` {
		if h.s[h.pos] == '\\' && h.pos+1 < h.n {
			h.pos += 2
			continue
		}
		h.pos++
	}
	if h.pos+2 < h.n {
		h.pos += 3
	} else {
		h.pos = h.n
	}
	h.emit("tk-str", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitNumber() {
	start := h.pos
	if h.s[h.pos] == '0' && h.pos+1 < h.n && (h.s[h.pos+1] == 'x' || h.s[h.pos+1] == 'X' || h.s[h.pos+1] == 'b' || h.s[h.pos+1] == 'o') {
		h.pos += 2
		for h.pos < h.n && (isIdentCont(h.s[h.pos])) {
			h.pos++
		}
		h.emit("tk-num", h.s[start:h.pos])
		return
	}
	for h.pos < h.n && ((h.s[h.pos] >= '0' && h.s[h.pos] <= '9') || h.s[h.pos] == '_') {
		h.pos++
	}
	if h.pos+1 < h.n && h.s[h.pos] == '.' && h.s[h.pos+1] >= '0' && h.s[h.pos+1] <= '9' {
		h.pos++
		for h.pos < h.n && ((h.s[h.pos] >= '0' && h.s[h.pos] <= '9') || h.s[h.pos] == '_') {
			h.pos++
		}
	}
	// Unit suffixes (ns, ms, KiB, etc.)
	for h.pos < h.n && ((h.s[h.pos] >= 'a' && h.s[h.pos] <= 'z') || (h.s[h.pos] >= 'A' && h.s[h.pos] <= 'Z')) {
		h.pos++
	}
	h.emit("tk-num", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitDirective() {
	start := h.pos
	h.pos++
	for h.pos < h.n && (isIdentCont(h.s[h.pos]) || h.s[h.pos] == ':' || h.s[h.pos] == '-' || h.s[h.pos] == '.') {
		h.pos++
	}
	h.emit("tk-at", h.s[start:h.pos])
}

func (h *kdmHighlighter) emitCapPath() {
	start := h.pos
	for h.pos < h.n {
		ch := h.s[h.pos]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == ',' || ch == '{' || ch == '}' || ch == ')' || ch == ';' {
			break
		}
		h.pos++
	}
	h.emit("tk-path", h.s[start:h.pos])
}

// scanTopLevel scans package/import/component/func/struct/style declarations.
func (h *kdmHighlighter) scanTopLevel() {
	inUses := false
	inParamList := 0
	expectName := false
	for h.pos < h.n {
		ch := h.s[h.pos]
		if ch == ' ' || ch == '\t' || ch == '\r' {
			h.emit("", h.s[h.pos:h.pos+1])
			h.pos++
			continue
		}
		if ch == '\n' {
			h.emit("", "\n")
			h.pos++
			inUses = false
			continue
		}
		if ch == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '/' {
			h.emitLineComment()
			continue
		}
		if ch == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '*' {
			h.emitBlockComment()
			continue
		}
		if strings.HasPrefix(h.s[h.pos:], "<!--") {
			h.emitHTMLComment()
			continue
		}
		if strings.HasPrefix(h.s[h.pos:], "<style") && (h.pos+6 == h.n || !isIdentCont(h.s[h.pos+6])) {
			h.scanStyleBlock()
			continue
		}
		if ch == '@' {
			h.emitDirective()
			continue
		}
		if inUses && ch == '/' {
			h.emitCapPath()
			continue
		}
		if ch == '(' {
			inParamList++
			h.emit("", "(")
			h.pos++
			continue
		}
		if ch == ')' {
			if inParamList > 0 {
				inParamList--
			}
			h.emit("", ")")
			h.pos++
			continue
		}
		if ch == '{' {
			inUses = false
			h.emit("", "{")
			h.pos++
			// Inside component bodies we allow markup; inside func bodies we highlight Kuda code.
			h.scanBraceBody(h.looksLikeMarkupBody(h.pos))
			continue
		}
		if ch == '"' {
			if strings.HasPrefix(h.s[h.pos:], `"""`) {
				h.emitTripleString()
			} else {
				h.emitString('"')
			}
			continue
		}
		if ch == '\'' {
			h.emitString('\'')
			continue
		}
		if ch >= '0' && ch <= '9' {
			h.emitNumber()
			continue
		}
		if isIdentStart(ch) {
			w, next := h.peekWord(h.pos)
			h.pos = next
			if expectName {
				h.emit("tk-fn", w)
				expectName = false
				continue
			}
			if w == "uses" {
				h.emit("tk-kw", w)
				inUses = true
				continue
			}
			if w == "component" || w == "func" || w == "fn" {
				h.emit("tk-kw", w)
				expectName = true
				continue
			}
			if w == "true" || w == "false" {
				h.emit("tk-bool", w)
				continue
			}
			if w == "none" {
				h.emit("tk-const", w)
				continue
			}
			if isKDMKeyword(w) {
				h.emit("tk-kw", w)
				continue
			}
			if isKDMType(w) {
				h.emit("tk-ty", w)
				continue
			}
			if inParamList > 0 {
				after := h.skipWSAndCommentsPeek(h.pos)
				if after < h.n && h.s[after] == ':' {
					h.emit("tk-param", w)
					continue
				}
			}
			if unicode.IsUpper(rune(w[0])) {
				h.emit("tk-ty", w)
				continue
			}
			after := h.skipWSAndCommentsPeek(h.pos)
			if after < h.n && h.s[after] == '(' {
				h.emit("tk-fn", w)
				continue
			}
			h.emit("", w)
			continue
		}
		if ch == '.' {
			h.emit("", ".")
			h.pos++
			if w, next := h.peekWord(h.pos); w != "" {
				h.pos = next
				h.emit("tk-prop", w)
			}
			continue
		}
		if ch == '=' || ch == '-' || ch == '+' || ch == '*' || ch == '/' || ch == '<' || ch == '>' || ch == '!' || ch == '&' || ch == '|' || ch == '?' {
			start := h.pos
			h.pos++
			for h.pos < h.n && strings.IndexByte("=->!&|?", h.s[h.pos]) >= 0 {
				if h.s[h.pos] == '/' || h.s[h.pos] == '<' {
					break
				}
				h.pos++
			}
			h.emit("tk-op", h.s[start:h.pos])
			continue
		}
		h.emit("", h.s[h.pos:h.pos+1])
		h.pos++
	}
}

// looksLikeMarkupBody returns true if a brace body appears to be a KDM
// component or control-flow template body containing markup, signal/derived
// declarations, @if/@for/@island, or <style>.
func (h *kdmHighlighter) looksLikeMarkupBody(start int) bool {
	depth := 1
	for i := start; i < h.n && depth > 0; i++ {
		ch := h.s[i]
		if ch == '"' {
			i++
			for i < h.n && h.s[i] != '"' {
				if h.s[i] == '\\' {
					i++
				}
				i++
			}
			continue
		}
		if ch == '{' {
			depth++
		} else if ch == '}' {
			depth--
		} else if depth == 1 && ch == '<' && i+1 < h.n && (isIdentStart(h.s[i+1]) || h.s[i+1] == '/' || h.s[i+1] == '!') {
			return true
		} else if depth == 1 && ch == '@' {
			w, _ := h.peekWord(i + 1)
			if w == "if" || w == "for" || w == "else" || w == "island" {
				return true
			}
		} else if depth == 1 && (ch == 's' || ch == 'd') {
			w, _ := h.peekWord(i)
			if (w == "signal" || w == "derived") && (i == 0 || !isIdentCont(h.s[i-1])) {
				return true
			}
		}
	}
	return false
}

// scanBraceBody scans inside `{ ... }` up to and including the matching `}`.
func (h *kdmHighlighter) scanBraceBody(markup bool) {
	inUses := false
	inParamList := 0
	expectName := false
	prevDot := false
	for h.pos < h.n {
		ch := h.s[h.pos]
		if ch == '}' {
			h.emit("", "}")
			h.pos++
			return
		}
		if ch == ' ' || ch == '\t' || ch == '\r' {
			h.emit("", h.s[h.pos:h.pos+1])
			h.pos++
			continue
		}
		if ch == '\n' {
			h.emit("", "\n")
			h.pos++
			inUses = false
			prevDot = false
			continue
		}
		if ch == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '/' {
			h.emitLineComment()
			continue
		}
		if ch == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '*' {
			h.emitBlockComment()
			continue
		}
		if strings.HasPrefix(h.s[h.pos:], "<!--") {
			h.emitHTMLComment()
			continue
		}
		if markup && strings.HasPrefix(h.s[h.pos:], "<style") && (h.pos+6 == h.n || !isIdentCont(h.s[h.pos+6])) {
			h.scanStyleBlock()
			continue
		}
		if markup && ch == '<' && h.pos+1 < h.n && (isIdentStart(h.s[h.pos+1]) || h.s[h.pos+1] == '/') {
			h.scanMarkupTag()
			continue
		}
		if ch == '@' {
			h.emitDirective()
			prevDot = false
			continue
		}
		if inUses && ch == '/' {
			h.emitCapPath()
			continue
		}
		if ch == '(' {
			inParamList++
			h.emit("", "(")
			h.pos++
			prevDot = false
			continue
		}
		if ch == ')' {
			if inParamList > 0 {
				inParamList--
			}
			h.emit("", ")")
			h.pos++
			prevDot = false
			continue
		}
		if ch == '{' {
			inUses = false
			h.emit("", "{")
			h.pos++
			h.scanBraceBody(markup && h.looksLikeMarkupBody(h.pos))
			prevDot = false
			continue
		}
		if ch == '"' {
			if strings.HasPrefix(h.s[h.pos:], `"""`) {
				h.emitTripleString()
			} else {
				h.emitString('"')
			}
			prevDot = false
			continue
		}
		if ch == '\'' {
			h.emitString('\'')
			prevDot = false
			continue
		}
		if ch >= '0' && ch <= '9' {
			h.emitNumber()
			prevDot = false
			continue
		}
		if ch == '.' {
			h.emit("", ".")
			h.pos++
			prevDot = true
			continue
		}
		if isIdentStart(ch) {
			w, next := h.peekWord(h.pos)
			h.pos = next
			if prevDot {
				prevDot = false
				after := h.skipWSAndCommentsPeek(h.pos)
				if after < h.n && h.s[after] == '(' {
					h.emit("tk-fn", w)
				} else {
					h.emit("tk-prop", w)
				}
				continue
			}
			if expectName {
				h.emit("tk-fn", w)
				expectName = false
				continue
			}
			if w == "uses" {
				h.emit("tk-kw", w)
				inUses = true
				continue
			}
			if w == "func" || w == "fn" || w == "component" {
				h.emit("tk-kw", w)
				expectName = true
				continue
			}
			if w == "true" || w == "false" {
				h.emit("tk-bool", w)
				continue
			}
			if w == "none" {
				h.emit("tk-const", w)
				continue
			}
			if isKDMKeyword(w) {
				h.emit("tk-kw", w)
				continue
			}
			if isKDMType(w) {
				h.emit("tk-ty", w)
				continue
			}
			if inParamList > 0 {
				after := h.skipWSAndCommentsPeek(h.pos)
				if after < h.n && h.s[after] == ':' {
					h.emit("tk-param", w)
					continue
				}
			}
			after := h.skipWSAndCommentsPeek(h.pos)
			if after < h.n && h.s[after] == '(' {
				h.emit("tk-fn", w)
				continue
			}
			if unicode.IsUpper(rune(w[0])) {
				h.emit("tk-ty", w)
				continue
			}
			h.emit("", w)
			continue
		}
		prevDot = false
		if ch == '=' || ch == '-' || ch == '+' || ch == '*' || ch == '/' || ch == '<' || ch == '>' || ch == '!' || ch == '&' || ch == '|' || ch == '?' {
			start := h.pos
			h.pos++
			for h.pos < h.n && strings.IndexByte("=->!&|?", h.s[h.pos]) >= 0 {
				if h.s[h.pos] == '/' || h.s[h.pos] == '<' {
					break
				}
				h.pos++
			}
			h.emit("tk-op", h.s[start:h.pos])
			continue
		}
		h.emit("", h.s[h.pos:h.pos+1])
		h.pos++
	}
}

// scanMarkupTag highlights <tag attr="val" @click={fn}> ... </tag>.
func (h *kdmHighlighter) scanMarkupTag() {
	h.emit("", "<")
	h.pos++
	isClose := false
	if h.pos < h.n && h.s[h.pos] == '/' {
		isClose = true
		h.emit("", "/")
		h.pos++
	}
	// Tag name.
	nameStart := h.pos
	for h.pos < h.n && (isIdentCont(h.s[h.pos]) || h.s[h.pos] == '-' || h.s[h.pos] == ':') {
		h.pos++
	}
	tagName := h.s[nameStart:h.pos]
	if tagName != "" {
		if unicode.IsUpper(rune(tagName[0])) {
			h.emit("tk-ty", tagName)
		} else {
			h.emit("tk-tag", tagName)
		}
	}
	if isClose {
		for h.pos < h.n && h.s[h.pos] != '>' {
			h.emit("", h.s[h.pos:h.pos+1])
			h.pos++
		}
		if h.pos < h.n && h.s[h.pos] == '>' {
			h.emit("", ">")
			h.pos++
		}
		return
	}
	// Attributes until '>' or '/>'.
	for h.pos < h.n {
		ch := h.s[h.pos]
		if ch == '>' {
			h.emit("", ">")
			h.pos++
			return
		}
		if ch == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '>' {
			h.emit("", "/>")
			h.pos += 2
			return
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			h.emit("", h.s[h.pos:h.pos+1])
			h.pos++
			continue
		}
		if ch == '@' {
			h.emitDirective()
		} else if isIdentStart(ch) {
			aStart := h.pos
			for h.pos < h.n && (isIdentCont(h.s[h.pos]) || h.s[h.pos] == '-' || h.s[h.pos] == ':') {
				h.pos++
			}
			// Attributes are ALWAYS tk-param (never tk-kw even for `type=`).
			h.emit("tk-param", h.s[aStart:h.pos])
		} else {
			h.emit("", h.s[h.pos:h.pos+1])
			h.pos++
			continue
		}
		// Optional `=value`
		wsStart := h.pos
		for h.pos < h.n && (h.s[h.pos] == ' ' || h.s[h.pos] == '\t') {
			h.pos++
		}
		h.emit("", h.s[wsStart:h.pos])
		if h.pos < h.n && h.s[h.pos] == '=' {
			h.emit("tk-op", "=")
			h.pos++
			for h.pos < h.n && (h.s[h.pos] == ' ' || h.s[h.pos] == '\t') {
				h.emit("", h.s[h.pos:h.pos+1])
				h.pos++
			}
			if h.pos < h.n {
				switch h.s[h.pos] {
				case '"':
					h.emitString('"')
				case '\'':
					h.emitString('\'')
				case '{':
					h.emit("", "{")
					h.pos++
					h.scanBraceBody(false)
				}
			}
		}
	}
}

// scanStyleBlock highlights <style ...> ... </style> with CSS tokens.
func (h *kdmHighlighter) scanStyleBlock() {
	h.scanMarkupTag()
	inRule := false
	expectValue := false
	for h.pos < h.n {
		if strings.HasPrefix(h.s[h.pos:], "</style") {
			h.scanMarkupTag()
			return
		}
		ch := h.s[h.pos]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			h.emit("", h.s[h.pos:h.pos+1])
			h.pos++
			continue
		}
		if ch == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '*' {
			h.emitBlockComment()
			continue
		}
		if ch == '{' {
			h.emit("", "{")
			h.pos++
			inRule = true
			expectValue = false
			continue
		}
		if ch == '}' {
			h.emit("", "}")
			h.pos++
			inRule = false
			expectValue = false
			continue
		}
		if ch == ';' {
			h.emit("", ";")
			h.pos++
			expectValue = false
			continue
		}
		if ch == ':' && inRule {
			h.emit("", ":")
			h.pos++
			expectValue = true
			continue
		}
		if ch == '"' || ch == '\'' {
			h.emitString(ch)
			continue
		}
		if !inRule {
			// Selector token (.shell, #id, element, pseudo, combinator).
			start := h.pos
			for h.pos < h.n && h.s[h.pos] != '{' && h.s[h.pos] != ',' && h.s[h.pos] != ' ' && h.s[h.pos] != '\t' && h.s[h.pos] != '\n' && h.s[h.pos] != '\r' {
				if h.s[h.pos] == '/' && h.pos+1 < h.n && h.s[h.pos+1] == '*' {
					break
				}
				h.pos++
			}
			h.emit("tk-fn", h.s[start:h.pos])
			if h.pos < h.n && h.s[h.pos] == ',' {
				h.emit("", ",")
				h.pos++
			}
			continue
		}
		if !expectValue {
			// CSS property name.
			start := h.pos
			for h.pos < h.n && (isIdentCont(h.s[h.pos]) || h.s[h.pos] == '-') {
				h.pos++
			}
			if h.pos > start {
				h.emit("tk-prop", h.s[start:h.pos])
				continue
			}
		} else {
			// CSS value tokens.
			if (ch >= '0' && ch <= '9') || (ch == '-' && h.pos+1 < h.n && h.s[h.pos+1] >= '0' && h.s[h.pos+1] <= '9') {
				start := h.pos
				h.pos++
				for h.pos < h.n && ((h.s[h.pos] >= '0' && h.s[h.pos] <= '9') || h.s[h.pos] == '.' || (h.s[h.pos] >= 'a' && h.s[h.pos] <= 'z') || (h.s[h.pos] >= 'A' && h.s[h.pos] <= 'Z') || h.s[h.pos] == '%') {
					h.pos++
				}
				h.emit("tk-num", h.s[start:h.pos])
				continue
			}
			if ch == '#' {
				start := h.pos
				h.pos++
				for h.pos < h.n && isIdentCont(h.s[h.pos]) {
					h.pos++
				}
				h.emit("tk-num", h.s[start:h.pos])
				continue
			}
			if isIdentStart(ch) {
				start := h.pos
				for h.pos < h.n && (isIdentCont(h.s[h.pos]) || h.s[h.pos] == '-') {
					h.pos++
				}
				h.emit("tk-const", h.s[start:h.pos])
				continue
			}
		}
		h.emit("", h.s[h.pos:h.pos+1])
		h.pos++
	}
}
