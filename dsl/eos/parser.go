package eos

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokIdent
	tokInt
	tokFloat
	tokString
	tokAt
	tokLBrace
	tokRBrace
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokColon
	tokComma
	tokDot
	tokDotDot
	tokArrow
	tokEq
	tokFatArrow
	tokEqEq
	tokNeq
	tokLt
	tokLe
	tokGt
	tokGe
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokPercent
	tokBang
	tokAndAnd
	tokOrOr
)

type token struct {
	kind tokKind
	lex  string
	span Span
	numI int64
	numF float64
}

type lexer struct {
	file string
	src  string
	pos  int
	line int
	col  int
}

func newLexer(file, src string) *lexer {
	return &lexer{file: file, src: src, line: 1, col: 1}
}

func (l *lexer) peek() byte {
	if l.pos >= len(l.src) {
		return 0
	}
	return l.src[l.pos]
}

func (l *lexer) peekAt(off int) byte {
	idx := l.pos + off
	if idx < 0 || idx >= len(l.src) {
		return 0
	}
	return l.src[idx]
}

func (l *lexer) advance() byte {
	if l.pos >= len(l.src) {
		return 0
	}
	c := l.src[l.pos]
	l.pos++
	if c == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return c
}

func (l *lexer) skipWSAndComments() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ';' {
			l.advance()
			continue
		}
		if c == '#' {
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.advance()
			}
			continue
		}
		if c == '/' && l.peekAt(1) == '/' {
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.advance()
			}
			continue
		}
		if c == '/' && l.peekAt(1) == '*' {
			l.advance()
			l.advance()
			for l.pos < len(l.src) {
				if l.src[l.pos] == '*' && l.peekAt(1) == '/' {
					l.advance()
					l.advance()
					break
				}
				l.advance()
			}
			continue
		}
		break
	}
}

func (l *lexer) next() (token, error) {
	l.skipWSAndComments()
	sp := Span{File: l.file, Line: l.line, Col: l.col}
	if l.pos >= len(l.src) {
		return token{kind: tokEOF, span: sp}, nil
	}
	c := l.peek()
	switch c {
	case '@':
		l.advance()
		return token{kind: tokAt, lex: "@", span: sp}, nil
	case '{':
		l.advance()
		return token{kind: tokLBrace, lex: "{", span: sp}, nil
	case '}':
		l.advance()
		return token{kind: tokRBrace, lex: "}", span: sp}, nil
	case '(':
		l.advance()
		return token{kind: tokLParen, lex: "(", span: sp}, nil
	case ')':
		l.advance()
		return token{kind: tokRParen, lex: ")", span: sp}, nil
	case '[':
		l.advance()
		return token{kind: tokLBracket, lex: "[", span: sp}, nil
	case ']':
		l.advance()
		return token{kind: tokRBracket, lex: "]", span: sp}, nil
	case ':':
		l.advance()
		return token{kind: tokColon, lex: ":", span: sp}, nil
	case ',':
		l.advance()
		return token{kind: tokComma, lex: ",", span: sp}, nil
	case '.':
		l.advance()
		if l.peek() == '.' {
			l.advance()
			return token{kind: tokDotDot, lex: "..", span: sp}, nil
		}
		return token{kind: tokDot, lex: ".", span: sp}, nil
	case '-':
		l.advance()
		if l.peek() == '>' {
			l.advance()
			return token{kind: tokArrow, lex: "->", span: sp}, nil
		}
		return token{kind: tokMinus, lex: "-", span: sp}, nil
	case '+':
		l.advance()
		return token{kind: tokPlus, lex: "+", span: sp}, nil
	case '*':
		l.advance()
		return token{kind: tokStar, lex: "*", span: sp}, nil
	case '/':
		l.advance()
		return token{kind: tokSlash, lex: "/", span: sp}, nil
	case '%':
		l.advance()
		return token{kind: tokPercent, lex: "%", span: sp}, nil
	case '=':
		l.advance()
		if l.peek() == '=' {
			l.advance()
			return token{kind: tokEqEq, lex: "==", span: sp}, nil
		}
		if l.peek() == '>' {
			l.advance()
			return token{kind: tokFatArrow, lex: "=>", span: sp}, nil
		}
		return token{kind: tokEq, lex: "=", span: sp}, nil
	case '!':
		l.advance()
		if l.peek() == '=' {
			l.advance()
			return token{kind: tokNeq, lex: "!=", span: sp}, nil
		}
		return token{kind: tokBang, lex: "!", span: sp}, nil
	case '<':
		l.advance()
		if l.peek() == '=' {
			l.advance()
			return token{kind: tokLe, lex: "<=", span: sp}, nil
		}
		return token{kind: tokLt, lex: "<", span: sp}, nil
	case '>':
		l.advance()
		if l.peek() == '=' {
			l.advance()
			return token{kind: tokGe, lex: ">=", span: sp}, nil
		}
		return token{kind: tokGt, lex: ">", span: sp}, nil
	case '&':
		l.advance()
		if l.peek() == '&' {
			l.advance()
			return token{kind: tokAndAnd, lex: "&&", span: sp}, nil
		}
		return token{}, fmt.Errorf("%s: unexpected '&'", sp)
	case '|':
		l.advance()
		if l.peek() == '|' {
			l.advance()
			return token{kind: tokOrOr, lex: "||", span: sp}, nil
		}
		return token{}, fmt.Errorf("%s: unexpected '|'", sp)
	case '"':
		return l.scanString(sp)
	}
	if c >= '0' && c <= '9' {
		return l.scanNumber(sp)
	}
	if isIdentStart(c) {
		start := l.pos
		for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
			l.advance()
		}
		return token{kind: tokIdent, lex: l.src[start:l.pos], span: sp}, nil
	}
	l.advance()
	return token{}, fmt.Errorf("%s: unexpected character %q", sp, c)
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func (l *lexer) scanString(sp Span) (token, error) {
	l.advance()
	var sb strings.Builder
	for l.pos < len(l.src) {
		c := l.advance()
		if c == '"' {
			return token{kind: tokString, lex: sb.String(), span: sp}, nil
		}
		if c == '\\' && l.pos < len(l.src) {
			esc := l.advance()
			switch esc {
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case '"':
				sb.WriteByte('"')
			case '\\':
				sb.WriteByte('\\')
			default:
				sb.WriteByte(esc)
			}
			continue
		}
		sb.WriteByte(c)
	}
	return token{}, fmt.Errorf("%s: unterminated string literal", sp)
}

func (l *lexer) scanNumber(sp Span) (token, error) {
	start := l.pos
	isFloat := false
	for l.pos < len(l.src) {
		c := l.peek()
		if (c >= '0' && c <= '9') || c == '_' {
			l.advance()
		} else if c == '.' && l.peekAt(1) != '.' && l.peekAt(1) >= '0' && l.peekAt(1) <= '9' {
			isFloat = true
			l.advance()
		} else if (c == 'e' || c == 'E') && (l.peekAt(1) == '+' || l.peekAt(1) == '-' || (l.peekAt(1) >= '0' && l.peekAt(1) <= '9')) {
			isFloat = true
			l.advance()
			if l.peek() == '+' || l.peek() == '-' {
				l.advance()
			}
		} else {
			break
		}
	}
	raw := l.src[start:l.pos]
	clean := strings.ReplaceAll(raw, "_", "")

	// Handle unit byte suffixes (e.g. `16GiB`, `512MiB`, `64KiB`, `8GB`, `256MB`).
	if !isFloat && isIdentStart(l.peek()) {
		uStart := l.pos
		for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
			l.advance()
		}
		unit := l.src[uStart:l.pos]
		if mult, ok := byteUnitMult(unit); ok {
			n, err := strconv.ParseInt(clean, 10, 64)
			if err != nil || (mult > 1 && n > math.MaxInt64/mult) {
				return token{}, fmt.Errorf("%s: invalid byte literal %s%s", sp, raw, unit)
			}
			return token{kind: tokInt, lex: raw + unit, numI: n * mult, span: sp}, nil
		}
		l.col -= (l.pos - uStart)
		l.pos = uStart
	}

	if isFloat {
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			return token{}, fmt.Errorf("%s: invalid float %s", sp, raw)
		}
		return token{kind: tokFloat, lex: raw, numF: f, span: sp}, nil
	}
	n, err := strconv.ParseInt(clean, 10, 64)
	if err != nil {
		return token{}, fmt.Errorf("%s: invalid integer %s", sp, raw)
	}
	return token{kind: tokInt, lex: raw, numI: n, span: sp}, nil
}

func byteUnitMult(u string) (int64, bool) {
	switch u {
	case "B":
		return 1, true
	case "KB":
		return 1_000, true
	case "KiB":
		return 1024, true
	case "MB":
		return 1_000_000, true
	case "MiB":
		return 1024 * 1024, true
	case "GB":
		return 1_000_000_000, true
	case "GiB":
		return 1024 * 1024 * 1024, true
	default:
		return 0, false
	}
}

// ParseByteSize parses human-readable byte strings ("16GiB", "512MiB", "65536", "4GB").
func ParseByteSize(raw string) (int64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(strings.Trim(raw, "\"")), "_", "")
	if s == "" {
		return 0, false
	}
	for _, u := range []struct {
		suffix string
		mult   int64
	}{
		{"GiB", 1024 * 1024 * 1024},
		{"MiB", 1024 * 1024},
		{"KiB", 1024},
		{"GB", 1_000_000_000},
		{"MB", 1_000_000},
		{"KB", 1_000},
		{"B", 1},
	} {
		if strings.HasSuffix(s, u.suffix) {
			num := strings.TrimSpace(strings.TrimSuffix(s, u.suffix))
			if strings.Contains(num, ".") {
				f, err := strconv.ParseFloat(num, 64)
				if err != nil || f < 0 {
					return 0, false
				}
				return int64(f * float64(u.mult)), true
			}
			n, err := strconv.ParseInt(num, 10, 64)
			if err != nil || n < 0 || (u.mult > 1 && n > math.MaxInt64/u.mult) {
				return 0, false
			}
			return n * u.mult, true
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// ── Recursive-Descent Parser ──────────────────────────────────────────────────

// Parse parses an `.eos` source buffer into a typed *Program AST.
func Parse(filename string, src []byte) (*Program, []Diagnostic, error) {
	lex := newLexer(filename, string(src))
	var toks []token
	var diags []Diagnostic
	for {
		tk, err := lex.next()
		if err != nil {
			d := Diagnostic{Severity: "error", Code: "EOS1001", Message: err.Error(), Span: Span{File: filename, Line: lex.line, Col: lex.col}}
			return nil, append(diags, d), d
		}
		toks = append(toks, tk)
		if tk.kind == tokEOF {
			break
		}
	}
	p := &parser{
		file: filename,
		toks: toks,
		prog: &Program{
			Name:       inferProgName(filename),
			SourceFile: filename,
		},
	}
	p.parseTopLevel()
	if len(p.diags) > 0 {
		return p.prog, p.diags, p.diags[0]
	}
	return p.prog, nil, nil
}

// ParseString parses `.eos` source text directly.
func ParseString(name, src string) (*Program, []Diagnostic, error) {
	return Parse(name, []byte(src))
}

func inferProgName(filename string) string {
	base := filename
	if idx := strings.LastIndexAny(base, "/\\"); idx >= 0 {
		base = base[idx+1:]
	}
	base = strings.TrimSuffix(base, ".eos")
	var sb strings.Builder
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			sb.WriteRune(unicode.ToLower(r))
		} else {
			sb.WriteByte('_')
		}
	}
	out := strings.Trim(sb.String(), "_")
	if out == "" {
		return "eos_prog"
	}
	return out
}

type parser struct {
	file  string
	toks  []token
	pos   int
	prog  *Program
	diags []Diagnostic
}

func (p *parser) cur() token {
	if p.pos >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.pos]
}

func (p *parser) peek(off int) token {
	idx := p.pos + off
	if idx < 0 || idx >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[idx]
}

func (p *parser) advance() token {
	tk := p.cur()
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return tk
}

func (p *parser) errorAt(sp Span, format string, args ...any) {
	p.diags = append(p.diags, Diagnostic{
		Severity: "error",
		Code:     "EOS1002",
		Message:  fmt.Sprintf(format, args...),
		Span:     sp,
	})
}

func (p *parser) expect(kind tokKind, desc string) (token, bool) {
	tk := p.cur()
	if tk.kind != kind {
		p.errorAt(tk.span, "expected %s, got %q", desc, tk.lex)
		return tk, false
	}
	return p.advance(), true
}

func (p *parser) isKw(kw string) bool {
	tk := p.cur()
	return tk.kind == tokIdent && tk.lex == kw
}

func (p *parser) parseAttrs() []Attr {
	var out []Attr
	for p.cur().kind == tokAt {
		atTk := p.advance()
		nameTk, ok := p.expect(tokIdent, "attribute name")
		if !ok {
			continue
		}
		a := Attr{Name: nameTk.lex, Pos: atTk.span, KV: make(map[string]string)}
		if p.cur().kind == tokLParen {
			p.advance()
			for p.cur().kind != tokRParen && p.cur().kind != tokEOF {
				if p.cur().kind == tokIdent && p.peek(1).kind == tokEq {
					k := p.advance().lex
					p.advance() // '='
					var valParts []string
					for p.cur().kind != tokComma && p.cur().kind != tokRParen && p.cur().kind != tokEOF {
						valParts = append(valParts, p.advance().lex)
					}
					a.KV[k] = strings.Join(valParts, "")
				} else {
					var valParts []string
					for p.cur().kind != tokComma && p.cur().kind != tokRParen && p.cur().kind != tokEOF {
						valParts = append(valParts, p.advance().lex)
					}
					a.Args = append(a.Args, strings.Join(valParts, ""))
				}
				if p.cur().kind == tokComma {
					p.advance()
				}
			}
			p.expect(tokRParen, "')'")
		}
		out = append(out, a)
	}
	return out
}

func (p *parser) parseTopLevel() {
	for p.cur().kind != tokEOF {
		attrs := p.parseAttrs()
		tk := p.cur()
		if tk.kind == tokEOF {
			p.prog.Attrs = append(p.prog.Attrs, attrs...)
			break
		}
		if tk.kind != tokIdent {
			p.errorAt(tk.span, "unexpected token %q at top level", tk.lex)
			p.advance()
			continue
		}
		switch tk.lex {
		case "config":
			p.parseConfig()
		case "const":
			p.parseConst()
		case "type":
			p.parseTypeDecl()
		case "param":
			p.parseParam(attrs)
		case "state":
			p.parseState()
		case "pipeline", "kernel", "layer", "graph", "block":
			p.parsePipeline(attrs)
		default:
			if len(attrs) > 0 {
				p.prog.Attrs = append(p.prog.Attrs, attrs...)
				continue
			}
			p.errorAt(tk.span, "unsupported top-level declaration %q", tk.lex)
			p.advance()
		}
	}
}

func (p *parser) parseConfig() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "config name")
	if !ok {
		return
	}
	cd := ConfigDecl{Name: name.lex, Span: kw.span}
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		fTk, ok := p.expect(tokIdent, "config field name")
		if !ok {
			p.advance()
			continue
		}
		if _, ok := p.expect(tokColon, "':'"); !ok {
			continue
		}
		cf := ConfigField{Name: fTk.lex, Span: fTk.span}
		if p.isKw("pattern") {
			p.advance()
			cf.Type = "pattern"
			if p.cur().kind == tokLBrace {
				p.advance()
				for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
					id := p.advance().lex
					cf.PatternNames = append(cf.PatternNames, id)
					if p.cur().kind == tokEq {
						p.advance()
						p.advance()
					}
					if p.cur().kind == tokComma {
						p.advance()
					}
				}
				p.expect(tokRBrace, "'}'")
			}
		} else {
			tyParts := []string{p.advance().lex}
			if p.cur().kind == tokLBracket {
				p.advance()
				tyParts = append(tyParts, "[")
				for p.cur().kind != tokRBracket && p.cur().kind != tokEOF {
					tyParts = append(tyParts, p.advance().lex)
				}
				p.expect(tokRBracket, "']'")
				tyParts = append(tyParts, "]")
			}
			cf.Type = strings.Join(tyParts, "")
		}
		if p.cur().kind == tokEq {
			p.advance()
			if s, ok := p.expect(tokString, "config key string"); ok {
				cf.Key = s.lex
			}
		}
		if p.isKw("default") {
			p.advance()
			cf.Default = p.parseExpr()
		}
		if p.cur().kind == tokComma {
			p.advance()
		}
		cd.Fields = append(cd.Fields, cf)
	}
	p.expect(tokRBrace, "'}'")
	p.prog.Configs = append(p.prog.Configs, cd)
}

func (p *parser) parseConst() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "const name")
	if !ok {
		return
	}
	cd := ConstDecl{Name: name.lex, Span: kw.span}
	if p.cur().kind == tokColon {
		p.advance()
		cd.Type = p.advance().lex
	}
	if _, ok := p.expect(tokEq, "'='"); !ok {
		return
	}
	cd.Value = p.parseExpr()
	p.prog.Consts = append(p.prog.Consts, cd)
}

func (p *parser) parseTypeDecl() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "type name")
	if !ok {
		return
	}
	if _, ok := p.expect(tokEq, "'='"); !ok {
		return
	}
	ty := p.parseTensorType()
	p.prog.Types = append(p.prog.Types, TypeDecl{Name: name.lex, Target: ty, Span: kw.span})
}

func (p *parser) parseIndexRange() *IndexRange {
	if p.cur().kind != tokLBracket {
		return nil
	}
	p.advance()
	vTk, ok := p.expect(tokIdent, "range variable")
	if !ok {
		return nil
	}
	if !p.isKw("in") {
		p.errorAt(p.cur().span, "expected 'in' in index range")
		return nil
	}
	p.advance()
	irng := &IndexRange{Var: vTk.lex}
	irng.Low = p.parseAdd()
	if _, ok := p.expect(tokDotDot, "'..'"); ok {
		irng.High = p.parseAdd()
	}
	if p.isKw("if") {
		p.advance()
		irng.Cond = p.parseExpr()
	}
	p.expect(tokRBracket, "']'")
	return irng
}

func (p *parser) parseTensorType() TensorType {
	sp := p.cur().span
	tt := TensorType{Span: sp}
	if p.cur().kind == tokIdent {
		tt.DType = p.advance().lex
	}
	if p.cur().kind == tokLBracket {
		p.advance()
		for p.cur().kind != tokRBracket && p.cur().kind != tokEOF {
			dim := p.parseExpr()
			tt.Shape = append(tt.Shape, dim)
			tt.ShapeText = append(tt.ShapeText, FormatExpr(dim))
			if p.cur().kind == tokComma {
				p.advance()
			}
		}
		p.expect(tokRBracket, "']'")
	}
	return tt
}

func (p *parser) parseParam(leadingAttrs []Attr) {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "param name")
	if !ok {
		return
	}
	pd := ParamDecl{Name: name.lex, Span: kw.span, Attrs: append([]Attr(nil), leadingAttrs...)}
	if p.cur().kind == tokLBracket {
		pd.Range = p.parseIndexRange()
	}
	if _, ok := p.expect(tokColon, "':'"); !ok {
		return
	}
	pd.Type = p.parseTensorType()
	pd.Attrs = append(pd.Attrs, p.parseAttrs()...)

	if a, ok := HasAttr(pd.Attrs, "weight"); ok && len(a.Args) > 0 {
		pd.WeightKey = strings.Trim(a.Args[0], "\"")
	}
	if _, ok := HasAttr(pd.Attrs, "trainable"); ok {
		pd.Trainable = true
	}
	if _, ok := HasAttr(pd.Attrs, "frozen"); ok {
		pd.Frozen = true
	}
	if a, ok := HasAttr(pd.Attrs, "lora"); ok {
		if r, err := strconv.Atoi(a.KV["rank"]); err == nil {
			pd.LoRARank = r
		}
		if al, err := strconv.Atoi(a.KV["alpha"]); err == nil {
			pd.LoRAAlpha = al
		}
	}
	p.prog.Params = append(p.prog.Params, pd)
}

func (p *parser) parseState() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "state name")
	if !ok {
		return
	}
	sd := StateDecl{Name: name.lex, Span: kw.span}
	if p.cur().kind == tokLBracket {
		sd.Range = p.parseIndexRange()
	}
	if _, ok := p.expect(tokColon, "':'"); !ok {
		return
	}
	if p.isKw("append") || p.isKw("cell") {
		sd.Kind = p.advance().lex
	}
	sd.Type = p.parseTensorType()
	sd.Type.StateKind = sd.Kind
	p.prog.States = append(p.prog.States, sd)
}

func (p *parser) parsePipeline(leadingAttrs []Attr) {
	kw := p.advance()
	name, ok := p.expect(tokIdent, kw.lex+" name")
	if !ok {
		return
	}
	pd := PipelineDecl{Kind: kw.lex, Name: name.lex, Span: kw.span, Attrs: append([]Attr(nil), leadingAttrs...)}
	if _, ok := p.expect(tokLParen, "'('"); !ok {
		return
	}
	for p.cur().kind != tokRParen && p.cur().kind != tokEOF {
		pName, ok := p.expect(tokIdent, "parameter name")
		if !ok {
			p.advance()
			continue
		}
		if _, ok := p.expect(tokColon, "':'"); !ok {
			continue
		}
		pTy := p.parseTensorType()
		pd.Params = append(pd.Params, PipeParam{Name: pName.lex, Type: pTy, Span: pName.span})
		if p.cur().kind == tokComma {
			p.advance()
		}
	}
	p.expect(tokRParen, "')'")
	if p.cur().kind == tokArrow {
		p.advance()
		if p.cur().kind == tokLParen {
			p.advance()
			for p.cur().kind != tokRParen && p.cur().kind != tokEOF {
				var item ReturnItem
				if p.cur().kind == tokIdent && p.peek(1).kind == tokColon {
					item.Name = p.advance().lex
					p.advance()
				}
				item.Type = p.parseTensorType()
				pd.Returns = append(pd.Returns, item)
				if p.cur().kind == tokComma {
					p.advance()
				}
			}
			p.expect(tokRParen, "')'")
		} else {
			pd.Returns = append(pd.Returns, ReturnItem{Type: p.parseTensorType()})
		}
	}
	pd.Attrs = append(pd.Attrs, p.parseAttrs()...)
	if _, ok := HasAttr(pd.Attrs, "grad"); ok {
		pd.Trainable = true
	}
	if _, ok := HasAttr(pd.Attrs, "trainable"); ok {
		pd.Trainable = true
	}
	if p.cur().kind == tokLBrace {
		pd.Body = p.parseBlock()
	}
	p.prog.Pipelines = append(p.prog.Pipelines, pd)
}

func (p *parser) parseBlock() []Stmt {
	var out []Stmt
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return nil
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		out = append(out, p.parseStmt())
	}
	p.expect(tokRBrace, "'}'")
	return out
}

func (p *parser) parseStmt() Stmt {
	tk := p.cur()
	switch {
	case p.isKw("let") || p.isKw("var"):
		kw := p.advance()
		name, ok := p.expect(tokIdent, "binding name")
		if !ok {
			return &ExprStmt{Span: kw.span}
		}
		ls := &LetStmt{Name: name.lex, Mutable: kw.lex == "var", Span: kw.span}
		if p.cur().kind == tokColon {
			p.advance()
			ty := p.parseTensorType()
			ls.Type = &ty
		}
		if _, ok := p.expect(tokEq, "'='"); ok {
			ls.Value = p.parseExpr()
		}
		return ls

	case p.isKw("for"):
		kw := p.advance()
		vTk, _ := p.expect(tokIdent, "loop variable")
		if p.isKw("in") {
			p.advance()
		}
		lo := p.parseAdd()
		p.expect(tokDotDot, "'..'")
		hi := p.parseAdd()
		body := p.parseBlock()
		return &ForStmt{Var: vTk.lex, Low: lo, High: hi, Body: body, Span: kw.span}

	case p.isKw("return"):
		kw := p.advance()
		rs := &ReturnStmt{Span: kw.span}
		if p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
			rs.Values = append(rs.Values, p.parseExpr())
			for p.cur().kind == tokComma {
				p.advance()
				rs.Values = append(rs.Values, p.parseExpr())
			}
		}
		return rs

	default:
		expr := p.parseExpr()
		if p.cur().kind == tokEq {
			eqTk := p.advance()
			rhs := p.parseExpr()
			return &AssignStmt{Target: expr, Value: rhs, Span: eqTk.span}
		}
		return &ExprStmt{Expr: expr, Span: tk.span}
	}
}

func (p *parser) parseExpr() Expr {
	return p.parseOr()
}

func (p *parser) parseOr() Expr {
	left := p.parseAnd()
	for p.cur().kind == tokOrOr {
		tk := p.advance()
		right := p.parseAnd()
		left = &BinaryExpr{Op: "||", Left: left, Right: right, Span: tk.span}
	}
	return left
}

func (p *parser) parseAnd() Expr {
	left := p.parseCompare()
	for p.cur().kind == tokAndAnd {
		tk := p.advance()
		right := p.parseCompare()
		left = &BinaryExpr{Op: "&&", Left: left, Right: right, Span: tk.span}
	}
	return left
}

func (p *parser) parseCompare() Expr {
	left := p.parseAdd()
	tk := p.cur()
	switch tk.kind {
	case tokEqEq, tokNeq, tokLt, tokLe, tokGt, tokGe:
		op := p.advance().lex
		right := p.parseAdd()
		return &BinaryExpr{Op: op, Left: left, Right: right, Span: tk.span}
	}
	return left
}

func (p *parser) parseAdd() Expr {
	left := p.parseMul()
	for p.cur().kind == tokPlus || p.cur().kind == tokMinus {
		tk := p.advance()
		right := p.parseMul()
		left = &BinaryExpr{Op: tk.lex, Left: left, Right: right, Span: tk.span}
	}
	return left
}

func (p *parser) parseMul() Expr {
	left := p.parseUnary()
	for p.cur().kind == tokStar || p.cur().kind == tokSlash || p.cur().kind == tokPercent {
		tk := p.advance()
		right := p.parseUnary()
		left = &BinaryExpr{Op: tk.lex, Left: left, Right: right, Span: tk.span}
	}
	return left
}

func (p *parser) parseUnary() Expr {
	if p.cur().kind == tokMinus || p.cur().kind == tokBang {
		tk := p.advance()
		return &UnaryExpr{Op: tk.lex, Operand: p.parseUnary(), Span: tk.span}
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() Expr {
	expr := p.parsePrimary()
	for {
		switch p.cur().kind {
		case tokDot:
			p.advance()
			if p.cur().kind == tokIdent {
				f := p.advance()
				expr = &FieldExpr{Base: expr, Field: f.lex, Span: f.span}
			}
		case tokLBracket:
			lb := p.advance()
			var parts []Expr
			for p.cur().kind != tokRBracket && p.cur().kind != tokEOF {
				if p.cur().kind == tokColon {
					p.advance()
					parts = append(parts, &IdentExpr{Name: ":", Span: lb.span})
					if p.cur().kind == tokComma {
						p.advance()
					}
					continue
				}
				parts = append(parts, p.parseExpr())
				if p.cur().kind == tokComma {
					p.advance()
				} else if p.cur().kind == tokColon {
					p.advance()
				}
			}
			p.expect(tokRBracket, "']'")
			var idx Expr
			if len(parts) > 0 {
				idx = parts[0]
			}
			expr = &IndexExpr{Base: expr, Index: idx, Span: lb.span}
		default:
			return expr
		}
	}
}

func (p *parser) parseCallArgs() ([]Expr, []NamedArg) {
	var args []Expr
	var named []NamedArg
	p.expect(tokLParen, "'('")
	for p.cur().kind != tokRParen && p.cur().kind != tokEOF {
		if p.cur().kind == tokIdent && p.peek(1).kind == tokEq {
			k := p.advance().lex
			p.advance()
			v := p.parseExpr()
			named = append(named, NamedArg{Name: k, Val: v})
		} else {
			args = append(args, p.parseExpr())
		}
		if p.cur().kind == tokComma {
			p.advance()
		}
	}
	p.expect(tokRParen, "')'")
	return args, named
}

func (p *parser) parsePrimary() Expr {
	tk := p.cur()
	switch tk.kind {
	case tokLParen:
		p.advance()
		e := p.parseExpr()
		p.expect(tokRParen, "')'")
		return e
	case tokLBracket:
		p.advance()
		var elems []Expr
		for p.cur().kind != tokRBracket && p.cur().kind != tokEOF {
			elems = append(elems, p.parseExpr())
			if p.cur().kind == tokComma {
				p.advance()
			}
		}
		p.expect(tokRBracket, "']'")
		return &ArrayLitExpr{Elems: elems, Span: tk.span}
	case tokAt:
		p.advance()
		id, _ := p.expect(tokIdent, "builtin name")
		if p.cur().kind == tokLParen {
			args, named := p.parseCallArgs()
			return &CallExpr{Name: id.lex, AtBuiltin: true, Args: args, NamedArgs: named, Span: tk.span}
		}
		return &IdentExpr{Name: "@" + id.lex, Span: tk.span}
	case tokInt:
		p.advance()
		return &IntLitExpr{Val: tk.numI, Raw: tk.lex, Span: tk.span}
	case tokFloat:
		p.advance()
		return &FloatLitExpr{Val: tk.numF, Raw: tk.lex, Span: tk.span}
	case tokString:
		p.advance()
		return &StringLitExpr{Val: tk.lex, Span: tk.span}
	case tokIdent:
		if tk.lex == "true" {
			p.advance()
			return &BoolLitExpr{Val: true, Span: tk.span}
		}
		if tk.lex == "false" {
			p.advance()
			return &BoolLitExpr{Val: false, Span: tk.span}
		}
		if tk.lex == "inf" {
			p.advance()
			return &FloatLitExpr{Val: math.Inf(1), Raw: "inf", Span: tk.span}
		}
		if tk.lex == "match" {
			p.advance()
			scrut := p.parseExpr()
			p.expect(tokLBrace, "'{'")
			for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
				_ = p.parseExpr() // pattern
				if p.cur().kind == tokFatArrow {
					p.advance()
				}
				_ = p.parseExpr() // arm body
				if p.cur().kind == tokComma {
					p.advance()
				}
			}
			p.expect(tokRBrace, "'}'")
			return &CallExpr{Name: "match", Args: []Expr{scrut}, Span: tk.span}
		}
		if tk.lex == "sum" && p.peek(1).kind == tokLParen {
			// Check if `sum (e, w) in zip(...) { body }` comprehension vs normal `sum(args)` call.
			depth := 0
			j := 1
			for p.pos+j < len(p.toks) {
				switch p.peek(j).kind {
				case tokLParen:
					depth++
				case tokRParen:
					depth--
				}
				j++
				if depth == 0 {
					break
				}
			}
			if p.peek(j).kind == tokIdent && p.peek(j).lex == "in" {
				p.advance() // sum
				p.advance() // '('
				for p.cur().kind != tokRParen && p.cur().kind != tokEOF {
					p.advance()
				}
				p.expect(tokRParen, "')'")
				p.advance() // 'in'
				iter := p.parseExpr()
				_ = p.parseBlock()
				return &CallExpr{Name: "sum_reduce", Args: []Expr{iter}, Span: tk.span}
			}
		}
		if tk.lex == "if" {
			p.advance()
			cond := p.parseExpr()
			thenBody := p.parseBlock()
			var elseBody []Stmt
			if p.isKw("else") {
				p.advance()
				elseBody = p.parseBlock()
			}
			return &IfExpr{Cond: cond, Then: thenBody, Else: elseBody, Span: tk.span}
		}
		id := p.advance()
		if p.cur().kind == tokLParen {
			args, named := p.parseCallArgs()
			return &CallExpr{Name: id.lex, Args: args, NamedArgs: named, Span: id.span}
		}
		return &IdentExpr{Name: id.lex, Span: id.span}
	default:
		p.errorAt(tk.span, "unexpected token %q in expression", tk.lex)
		p.advance()
		return &IntLitExpr{Val: 0, Raw: "0", Span: tk.span}
	}
}
