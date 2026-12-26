package arbiter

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
	tokMoney
	tokDuration
	tokString
	tokLBrace
	tokRBrace
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokColon
	tokComma
	tokDot
	tokEq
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
	kind  tokKind
	lex   string
	span  Span
	numI  int64
	numF  float64
	cur   string
	nanos int64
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
	if idx >= len(l.src) {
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
		return token{kind: tokDot, lex: ".", span: sp}, nil
	case '+':
		l.advance()
		return token{kind: tokPlus, lex: "+", span: sp}, nil
	case '-':
		l.advance()
		return token{kind: tokMinus, lex: "-", span: sp}, nil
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
	case '$':
		return l.scanDollarMoney(sp)
	}

	if c >= '0' && c <= '9' {
		return l.scanNumberOrDuration(sp)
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
	l.advance() // opening "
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

func parseMicros(raw string) (int64, bool) {
	clean := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if clean == "" {
		return 0, false
	}
	neg := false
	if strings.HasPrefix(clean, "-") {
		neg = true
		clean = clean[1:]
	}
	parts := strings.Split(clean, ".")
	if len(parts) > 2 {
		return 0, false
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	var frac int64
	if len(parts) == 2 {
		fs := parts[1]
		if len(fs) > 6 {
			fs = fs[:6]
		}
		for len(fs) < 6 {
			fs += "0"
		}
		frac, err = strconv.ParseInt(fs, 10, 64)
		if err != nil {
			return 0, false
		}
	}
	if whole > math.MaxInt64/Dec128MicroScale {
		return 0, false
	}
	val := whole*Dec128MicroScale + frac
	if neg {
		val = -val
	}
	return val, true
}

func (l *lexer) scanDollarMoney(sp Span) (token, error) {
	l.advance() // '$'
	start := l.pos
	hasDot := false
	for l.pos < len(l.src) {
		c := l.peek()
		if (c >= '0' && c <= '9') || c == '_' {
			l.advance()
		} else if c == '.' && !hasDot && l.peekAt(1) >= '0' && l.peekAt(1) <= '9' {
			hasDot = true
			l.advance()
		} else {
			break
		}
	}
	raw := l.src[start:l.pos]
	micros, ok := parseMicros(raw)
	if !ok {
		return token{}, fmt.Errorf("%s: invalid currency literal $%s", sp, raw)
	}
	return token{kind: tokMoney, lex: "$" + raw, numI: micros, cur: "USD", span: sp}, nil
}

func durationMult(unit string) (int64, bool) {
	switch unit {
	case "ns":
		return 1, true
	case "us":
		return 1_000, true
	case "ms":
		return 1_000_000, true
	case "s":
		return 1_000_000_000, true
	case "m":
		return 60 * 1_000_000_000, true
	case "h", "hr":
		return 3600 * 1_000_000_000, true
	case "d":
		return 24 * 3600 * 1_000_000_000, true
	default:
		return 0, false
	}
}

func (l *lexer) scanNumberOrDuration(sp Span) (token, error) {
	start := l.pos
	isFloat := false
	for l.pos < len(l.src) {
		c := l.peek()
		if (c >= '0' && c <= '9') || c == '_' {
			l.advance()
		} else if c == '.' && !isFloat && l.peekAt(1) >= '0' && l.peekAt(1) <= '9' {
			isFloat = true
			l.advance()
		} else {
			break
		}
	}
	numRaw := l.src[start:l.pos]
	clean := strings.ReplaceAll(numRaw, "_", "")

	// Check attached duration suffix (`500ms`, `30s`, `5m`, `1h`, `1hr`, `7d`, `10ns`, `50us`).
	if !isFloat && isIdentStart(l.peek()) {
		uStart := l.pos
		for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
			l.advance()
		}
		unit := l.src[uStart:l.pos]
		if mult, ok := durationMult(unit); ok {
			n, err := strconv.ParseInt(clean, 10, 64)
			if err != nil || (mult > 1 && n > math.MaxInt64/mult) {
				return token{}, fmt.Errorf("%s: invalid duration %s%s", sp, numRaw, unit)
			}
			return token{kind: tokDuration, lex: numRaw + unit, nanos: n * mult, span: sp}, nil
		}
		// Roll back unknown identifier suffix.
		l.col -= (l.pos - uStart)
		l.pos = uStart
	}

	if isFloat {
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			return token{}, fmt.Errorf("%s: invalid float %s", sp, numRaw)
		}
		micros, _ := parseMicros(clean)
		return token{kind: tokFloat, lex: numRaw, numF: f, numI: micros, span: sp}, nil
	}
	n, err := strconv.ParseInt(clean, 10, 64)
	if err != nil {
		return token{}, fmt.Errorf("%s: invalid integer %s", sp, numRaw)
	}
	return token{kind: tokInt, lex: numRaw, numI: n, span: sp}, nil
}

// ── Recursive-Descent Parser ──────────────────────────────────────────────────

// Parse parses an Arbiter `.arb` source document into a typed *Policy AST.
func Parse(filename string, src []byte) (*Policy, []Diagnostic, error) {
	lex := newLexer(filename, string(src))
	var toks []token
	var diags []Diagnostic
	for {
		tk, err := lex.next()
		if err != nil {
			diags = append(diags, Diagnostic{Severity: "error", Message: err.Error(), Span: Span{File: filename, Line: lex.line, Col: lex.col}})
			return nil, diags, err
		}
		toks = append(toks, tk)
		if tk.kind == tokEOF {
			break
		}
	}

	p := &parser{
		file: filename,
		toks: toks,
		pol: &Policy{
			Name:       inferPolicyName(filename),
			SourceFile: filename,
		},
	}
	p.parseTopLevel()
	if len(p.diags) > 0 {
		return p.pol, p.diags, p.diags[0]
	}
	return p.pol, nil, nil
}

// ParseString parses `.arb` source text directly.
func ParseString(name, src string) (*Policy, []Diagnostic, error) {
	return Parse(name, []byte(src))
}

func inferPolicyName(filename string) string {
	base := filename
	if idx := strings.LastIndexAny(base, "/\\"); idx >= 0 {
		base = base[idx+1:]
	}
	base = strings.TrimSuffix(base, ".arb")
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
		return "arb_policy"
	}
	return out
}

type parser struct {
	file  string
	toks  []token
	pos   int
	pol   *Policy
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

func (p *parser) skipComma() {
	if p.cur().kind == tokComma {
		p.advance()
	}
}

func (p *parser) parseTopLevel() {
	for p.cur().kind != tokEOF {
		tk := p.cur()
		if tk.kind != tokIdent {
			p.errorAt(tk.span, "unexpected token %q at top level", tk.lex)
			p.advance()
			continue
		}
		switch tk.lex {
		case "policy":
			p.advance()
			if name, ok := p.expect(tokIdent, "policy name"); ok {
				p.pol.Name = name.lex
			}
			// Optional `{ ... }` wrapper around policy body.
			if p.cur().kind == tokLBrace {
				p.advance()
				for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
					p.parseDecl()
				}
				p.expect(tokRBrace, "'}'")
			}
		default:
			p.parseDecl()
		}
	}
}

func (p *parser) parseDecl() {
	tk := p.cur()
	if tk.kind != tokIdent {
		p.errorAt(tk.span, "unexpected token %q in declaration", tk.lex)
		p.advance()
		return
	}
	switch tk.lex {
	case "feature":
		p.parseFeature()
	case "input":
		p.parseInput()
	case "fact":
		p.parseSchema(true)
	case "outcome":
		p.parseSchema(false)
	case "const":
		p.parseConst()
	case "segment":
		p.parseSegment()
	case "rule":
		p.parseRule()
	case "strategy":
		p.parseStrategy()
	case "flag":
		p.parseFlag()
	case "expert":
		p.parseExpertRule()
	case "arbiter":
		p.parseArbiter()
	case "tag", "tags":
		p.advance()
		if s, ok := p.expect(tokString, "tag string"); ok {
			for _, part := range strings.Split(s.lex, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					p.pol.Tags = append(p.pol.Tags, trimmed)
				}
			}
		}
	default:
		p.errorAt(tk.span, "unsupported declaration %q", tk.lex)
		p.advance()
	}
}

func (p *parser) parseSchemaFields() []InputField {
	var fields []InputField
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return nil
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		nameTk, ok := p.expect(tokIdent, "field name")
		if !ok {
			p.advance()
			continue
		}
		opt := false
		if p.cur().lex == "?" {
			opt = true
			p.advance()
		}
		if _, ok := p.expect(tokColon, "':'"); !ok {
			continue
		}
		tyParts := []string{}
		for p.cur().kind != tokEOF && p.cur().kind != tokRBrace && p.cur().kind != tokComma {
			if p.cur().kind == tokIdent && p.peek(1).kind == tokColon {
				break
			}
			t := p.advance()
			tyParts = append(tyParts, t.lex)
			if t.kind == tokGt {
				break
			}
			if t.kind == tokIdent && p.cur().kind != tokLt && p.cur().kind != tokGt && p.cur().kind != tokDot {
				break
			}
		}
		p.skipComma()
		fields = append(fields, InputField{
			Name:     nameTk.lex,
			Type:     strings.Join(tyParts, ""),
			Optional: opt,
			Span:     nameTk.span,
		})
	}
	p.expect(tokRBrace, "'}'")
	return fields
}

func (p *parser) parseFeature() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "feature name")
	if !ok {
		return
	}
	src := ""
	if p.isKw("from") {
		p.advance()
		if st, ok := p.expect(tokString, "feature source string"); ok {
			src = st.lex
		}
	}
	fields := p.parseSchemaFields()
	p.pol.Features = append(p.pol.Features, FeatureDecl{Name: name.lex, Source: src, Fields: fields, Span: kw.span})
}

func (p *parser) parseInput() {
	p.advance()
	if p.isKw("from") {
		// Skip `input from proto/go ...` header tokens gracefully.
		p.advance()
		for p.cur().kind != tokEOF && !isTopLevelKw(p.cur().lex) {
			p.advance()
		}
		return
	}
	p.pol.Inputs = append(p.pol.Inputs, p.parseSchemaFields()...)
}

func isTopLevelKw(s string) bool {
	switch s {
	case "feature", "input", "fact", "outcome", "const", "segment", "rule", "strategy", "flag", "expert", "arbiter", "tag", "tags", "policy":
		return true
	}
	return false
}

func (p *parser) parseSchema(isFact bool) {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "schema name")
	if !ok {
		return
	}
	fields := p.parseSchemaFields()
	decl := SchemaDecl{Name: name.lex, IsFact: isFact, Fields: fields, Span: kw.span}
	if isFact {
		p.pol.Facts = append(p.pol.Facts, decl)
	} else {
		p.pol.Outcomes = append(p.pol.Outcomes, decl)
	}
}

func (p *parser) parseConst() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "const name")
	if !ok {
		return
	}
	if _, ok := p.expect(tokEq, "'='"); !ok {
		return
	}
	val := p.parseExpr()
	p.pol.Consts = append(p.pol.Consts, ConstDecl{Name: name.lex, Value: val, Span: kw.span})
}

func (p *parser) parseSegment() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "segment name")
	if !ok {
		return
	}
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	cond := p.parseExpr()
	p.expect(tokRBrace, "'}'")
	p.pol.Segments = append(p.pol.Segments, SegmentDecl{Name: name.lex, Cond: cond, Span: kw.span})
}

func (p *parser) parseRollout() RolloutSpec {
	var r RolloutSpec
	r.Enabled = true
	p.advance() // rollout
	if p.isKw("percent") {
		p.advance()
	}
	if p.cur().kind == tokInt {
		r.Percent = int(p.advance().numI)
	}
	if p.isKw("by") {
		p.advance()
		r.By = p.parseDottedPath()
	}
	if p.isKw("namespace") {
		p.advance()
		if s, ok := p.expect(tokString, "rollout namespace"); ok {
			r.Namespace = s.lex
		}
	}
	return r
}

func (p *parser) parseActionBindings() []ActionBinding {
	var out []ActionBinding
	if p.cur().kind != tokLBrace {
		return nil
	}
	p.advance()
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		if p.isKw("let") {
			p.advance()
			p.advance() // var
			if p.cur().kind == tokEq {
				p.advance()
				_ = p.parseExpr()
			}
			p.skipComma()
			continue
		}
		kTk, ok := p.expect(tokIdent, "binding key")
		if !ok {
			p.advance()
			continue
		}
		if _, ok := p.expect(tokColon, "':'"); !ok {
			continue
		}
		v := p.parseExpr()
		out = append(out, ActionBinding{Key: kTk.lex, Value: v})
		p.skipComma()
	}
	p.expect(tokRBrace, "'}'")
	return out
}

func (p *parser) parseActionClause(isExpert bool) ActionClause {
	sp := p.cur().span
	var ac ActionClause
	ac.Span = sp
	if isExpert && p.cur().kind == tokIdent {
		switch p.cur().lex {
		case "assert", "emit", "retract", "modify":
			ac.Verb = p.advance().lex
		}
	}
	if p.cur().kind == tokIdent {
		ac.Name = p.advance().lex
	}
	if ac.Verb != "" {
		ac.Kind = ClassifyAction(ac.Verb)
	} else {
		ac.Kind = ClassifyAction(ac.Name)
	}
	if p.cur().kind == tokLBrace {
		p.advance()
		for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
			if ac.Verb == "modify" && p.isKw("set") {
				p.advance()
				ac.SetBlock = append(ac.SetBlock, p.parseActionBindings()...)
				p.skipComma()
				continue
			}
			if p.isKw("let") {
				p.advance()
				p.advance()
				if p.cur().kind == tokEq {
					p.advance()
					_ = p.parseExpr()
				}
				p.skipComma()
				continue
			}
			kTk, ok := p.expect(tokIdent, "action field")
			if !ok {
				p.advance()
				continue
			}
			if _, ok := p.expect(tokColon, "':'"); !ok {
				continue
			}
			val := p.parseExpr()
			ac.Bindings = append(ac.Bindings, ActionBinding{Key: kTk.lex, Value: val})
			p.skipComma()
		}
		p.expect(tokRBrace, "'}'")
	}
	return ac
}

func (p *parser) parseTagsClause(dst *[]string) {
	p.advance() // tag | tags
	if p.cur().kind == tokString {
		for _, part := range strings.Split(p.advance().lex, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				*dst = append(*dst, trimmed)
			}
		}
	}
}

func (p *parser) parseRule() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "rule name")
	if !ok {
		return
	}
	r := RuleDecl{Name: name.lex, Span: kw.span}
	for p.cur().kind != tokLBrace && p.cur().kind != tokEOF {
		if p.isKw("priority") {
			p.advance()
			if p.cur().kind == tokMinus {
				p.advance()
				if n, ok := p.expect(tokInt, "priority integer"); ok {
					r.Priority = -int(n.numI)
				}
			} else if n, ok := p.expect(tokInt, "priority integer"); ok {
				r.Priority = int(n.numI)
			}
		} else if p.isKw("tag") || p.isKw("tags") {
			p.parseTagsClause(&r.Tags)
		} else {
			break
		}
	}
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		switch {
		case p.isKw("kill_switch"):
			p.advance()
			r.KillSwitch = true
			if p.isKw("on") || p.isKw("true") {
				p.advance()
			} else if p.isKw("off") || p.isKw("false") {
				p.advance()
				r.KillSwitch = false
			}
		case p.isKw("requires"):
			p.advance()
			if id, ok := p.expect(tokIdent, "required rule"); ok {
				r.Requires = append(r.Requires, id.lex)
			}
		case p.isKw("excludes"):
			p.advance()
			if id, ok := p.expect(tokIdent, "excluded rule"); ok {
				r.Excludes = append(r.Excludes, id.lex)
			}
		case p.isKw("rollout"):
			r.Rollout = p.parseRollout()
		case p.isKw("when"):
			p.advance()
			if p.isKw("segment") {
				p.advance()
				if seg, ok := p.expect(tokIdent, "segment name"); ok {
					r.Segment = seg.lex
				}
			}
			if p.cur().kind == tokLBrace {
				p.advance()
				r.Cond = p.parseBlockExpr()
				p.expect(tokRBrace, "'}'")
			} else if r.Segment == "" {
				r.Cond = p.parseExpr()
			}
		case p.isKw("then"):
			p.advance()
			r.Then = p.parseActionClause(false)
		case p.isKw("otherwise"):
			p.advance()
			ac := p.parseActionClause(false)
			r.Otherwise = &ac
		default:
			p.errorAt(p.cur().span, "unexpected token %q in rule %s", p.cur().lex, r.Name)
			p.advance()
		}
	}
	p.expect(tokRBrace, "'}'")
	p.pol.Rules = append(p.pol.Rules, r)
}

func (p *parser) parseStrategy() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "strategy name")
	if !ok {
		return
	}
	st := StrategyDecl{Name: name.lex, Span: kw.span}
	if p.isKw("returns") {
		p.advance()
		if id, ok := p.expect(tokIdent, "return outcome schema"); ok {
			st.Returns = id.lex
		}
	}
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		var cand StrategyCandidate
		cand.Span = p.cur().span
		for p.isKw("kill_switch") || p.isKw("rollout") {
			if p.isKw("kill_switch") {
				p.advance()
				cand.KillSwitch = true
				if p.isKw("on") || p.isKw("true") {
					p.advance()
				} else if p.isKw("off") || p.isKw("false") {
					p.advance()
					cand.KillSwitch = false
				}
			} else {
				cand.Rollout = p.parseRollout()
			}
		}
		if p.isKw("else") {
			p.advance()
			cand.IsElse = true
			cand.Then = p.parseActionClause(false)
			st.Candidates = append(st.Candidates, cand)
			continue
		}
		if p.isKw("when") {
			p.advance()
			if p.isKw("segment") {
				p.advance()
				if seg, ok := p.expect(tokIdent, "segment name"); ok {
					cand.Segment = seg.lex
				}
			}
			if p.cur().kind == tokLBrace {
				p.advance()
				cand.Cond = p.parseBlockExpr()
				p.expect(tokRBrace, "'}'")
			} else if cand.Segment == "" {
				cand.Cond = p.parseExpr()
			}
			if p.isKw("then") {
				p.advance()
			}
			cand.Then = p.parseActionClause(false)
			st.Candidates = append(st.Candidates, cand)
			continue
		}
		p.errorAt(p.cur().span, "unexpected token %q in strategy %s", p.cur().lex, st.Name)
		p.advance()
	}
	p.expect(tokRBrace, "'}'")
	p.pol.Strategies = append(p.pol.Strategies, st)
}

func (p *parser) parseFlag() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "flag name")
	if !ok {
		return
	}
	fl := FlagDecl{Name: name.lex, FlagType: "boolean", Default: "false", Meta: map[string]string{}, Span: kw.span}
	for p.cur().kind != tokLBrace && p.cur().kind != tokEOF {
		switch {
		case p.isKw("type"):
			p.advance()
			if id, ok := p.expect(tokIdent, "flag type"); ok {
				fl.FlagType = id.lex
			}
		case p.isKw("default"):
			p.advance()
			tk := p.advance()
			fl.Default = tk.lex
		case p.isKw("kill_switch"):
			p.advance()
			fl.KillSwitch = true
			if p.isKw("on") || p.isKw("true") {
				p.advance()
			} else if p.isKw("off") || p.isKw("false") {
				p.advance()
				fl.KillSwitch = false
			}
		default:
			goto body
		}
	}
body:
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		switch {
		case p.isKw("requires"):
			p.advance()
			if id, ok := p.expect(tokIdent, "required flag"); ok {
				fl.Requires = append(fl.Requires, id.lex)
			}
		case p.isKw("variant"):
			vsp := p.advance().span
			vName := p.advance().lex
			bindings := p.parseActionBindings()
			fl.Variants = append(fl.Variants, FlagVariant{Name: vName, Bindings: bindings, Span: vsp})
		case p.isKw("defaults"):
			p.advance()
			fl.Defaults = append(fl.Defaults, p.parseActionBindings()...)
		case p.isKw("else") || p.isKw("rollout") || p.isKw("when"):
			var fr FlagRule
			fr.Span = p.cur().span
			if p.isKw("else") {
				p.advance()
				fr.IsElse = true
			}
			if p.isKw("rollout") {
				fr.Rollout = p.parseRollout()
			}
			if p.isKw("when") {
				p.advance()
				if p.isKw("segment") {
					p.advance()
					if seg, ok := p.expect(tokIdent, "segment name"); ok {
						fr.Segment = seg.lex
					}
				} else if p.cur().kind == tokIdent && p.peek(1).kind != tokDot {
					fr.Segment = p.advance().lex
				}
				if p.cur().kind == tokLBrace {
					p.advance()
					fr.Cond = p.parseBlockExpr()
					p.expect(tokRBrace, "'}'")
				}
			}
			if p.isKw("then") {
				p.advance()
				fr.Variant = p.advance().lex
			} else if p.isKw("split") {
				p.advance()
				if p.isKw("by") {
					p.advance()
					_ = p.parseDottedPath()
				}
				if p.isKw("namespace") {
					p.advance()
					p.advance()
				}
				if p.cur().kind == tokLBrace {
					p.advance()
					for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
						vn := p.advance().lex
						p.expect(tokColon, "':'")
						w := 0
						if p.cur().kind == tokInt {
							w = int(p.advance().numI)
						}
						fr.Split = append(fr.Split, SplitWeight{Variant: vn, Weight: w})
						p.skipComma()
					}
					p.expect(tokRBrace, "'}'")
				}
			}
			fl.Rules = append(fl.Rules, fr)
		default:
			// Metadata entry `owner: "growth"`.
			if p.cur().kind == tokIdent && p.peek(1).kind == tokColon {
				k := p.advance().lex
				p.advance() // ':'
				v := p.advance().lex
				fl.Meta[k] = v
				p.skipComma()
				continue
			}
			p.errorAt(p.cur().span, "unexpected token %q in flag %s", p.cur().lex, fl.Name)
			p.advance()
		}
	}
	p.expect(tokRBrace, "'}'")
	p.pol.Flags = append(p.pol.Flags, fl)
}

func (p *parser) parseExpertRule() {
	kw := p.advance() // expert
	if !p.isKw("rule") {
		p.errorAt(p.cur().span, "expected 'rule' after 'expert'")
		return
	}
	p.advance()
	name, ok := p.expect(tokIdent, "expert rule name")
	if !ok {
		return
	}
	er := ExpertRuleDecl{Name: name.lex, Span: kw.span}
	for p.cur().kind != tokLBrace && p.cur().kind != tokEOF {
		switch {
		case p.isKw("priority"):
			p.advance()
			if n, ok := p.expect(tokInt, "priority integer"); ok {
				er.Priority = int(n.numI)
			}
		case p.isKw("per_fact"):
			p.advance()
			er.PerFact = true
		case p.isKw("cooldown"):
			p.advance()
			if p.cur().kind == tokDuration {
				er.CooldownNs = p.advance().nanos
			}
		case p.isKw("debounce"):
			p.advance()
			if p.cur().kind == tokDuration {
				er.DebounceNs = p.advance().nanos
			}
		case p.isKw("tag") || p.isKw("tags"):
			p.parseTagsClause(&er.Tags)
		default:
			goto body
		}
	}
body:
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		switch {
		case p.isKw("kill_switch"):
			p.advance()
			er.KillSwitch = true
		case p.isKw("no_loop"):
			p.advance()
			er.NoLoop = true
		case p.isKw("stable"):
			p.advance()
			er.Stable = true
		case p.isKw("requires"):
			p.advance()
			if id, ok := p.expect(tokIdent, "required rule"); ok {
				er.Requires = append(er.Requires, id.lex)
			}
		case p.isKw("excludes"):
			p.advance()
			if id, ok := p.expect(tokIdent, "excluded rule"); ok {
				er.Excludes = append(er.Excludes, id.lex)
			}
		case p.isKw("activation_group"):
			p.advance()
			if id, ok := p.expect(tokIdent, "activation group"); ok {
				er.ActivationGroup = id.lex
			}
		case p.isKw("when"):
			p.advance()
			if p.isKw("segment") {
				p.advance()
				if seg, ok := p.expect(tokIdent, "segment name"); ok {
					er.Segment = seg.lex
				}
			}
			if p.cur().kind == tokLBrace {
				p.advance()
				er.Cond = p.parseBlockExpr()
				p.expect(tokRBrace, "'}'")
			}
			if af, ok := er.Cond.(*AnyFactExpr); ok {
				er.AnyFactVar = af.Var
				er.AnyFactSchema = af.Schema
				er.AnyFactPred = af.Pred
			}
			if p.isKw("for") {
				p.advance()
				if p.cur().kind == tokDuration {
					er.ForNs = p.advance().nanos
				}
			} else if p.isKw("within") {
				p.advance()
				if p.cur().kind == tokDuration {
					er.WithinNs = p.advance().nanos
				}
			} else if p.isKw("stable_for") {
				p.advance()
				if p.cur().kind == tokInt {
					er.StableForCycles = int(p.advance().numI)
				}
				if p.isKw("cycles") || p.isKw("cycle") {
					p.advance()
				}
			}
		case p.isKw("then"):
			p.advance()
			er.Then = p.parseActionClause(true)
		default:
			p.errorAt(p.cur().span, "unexpected token %q in expert rule %s", p.cur().lex, er.Name)
			p.advance()
		}
	}
	p.expect(tokRBrace, "'}'")
	p.pol.Experts = append(p.pol.Experts, er)
}

func (p *parser) parseArbiter() {
	kw := p.advance()
	name, ok := p.expect(tokIdent, "arbiter name")
	if !ok {
		return
	}
	ad := ArbiterDecl{Name: name.lex, Span: kw.span}
	if _, ok := p.expect(tokLBrace, "'{'"); !ok {
		return
	}
	for p.cur().kind != tokRBrace && p.cur().kind != tokEOF {
		switch {
		case p.isKw("poll") || p.isKw("stream") || p.isKw("schedule"):
			kind := p.advance().lex
			val := p.advance().lex
			ad.Trigger = kind + " " + val
		case p.isKw("source"):
			p.advance()
			ad.Sources = append(ad.Sources, p.advance().lex)
		case p.isKw("on"):
			osp := p.advance().span
			outcome := p.advance().lex
			kind := p.advance().lex
			target := ""
			if p.cur().kind != tokRBrace && !p.isKw("on") && !p.isKw("source") && !p.isKw("poll") && !p.isKw("stream") && !p.isKw("schedule") && !p.isKw("checkpoint") {
				var parts []string
				for p.cur().kind != tokRBrace && !p.isKw("on") && !p.isKw("source") && !p.isKw("checkpoint") {
					parts = append(parts, p.advance().lex)
				}
				target = strings.Join(parts, "")
			}
			ad.Handlers = append(ad.Handlers, ArbiterHandler{Outcome: outcome, Kind: kind, Target: target, Span: osp})
		default:
			p.advance()
		}
	}
	p.expect(tokRBrace, "'}'")
	p.pol.Arbiters = append(p.pol.Arbiters, ad)
}

// ── Expressions ───────────────────────────────────────────────────────────────

func (p *parser) parseBlockExpr() Expr {
	for p.isKw("let") {
		p.advance()
		p.advance() // name
		if p.cur().kind == tokEq {
			p.advance()
			_ = p.parseExpr()
		}
	}
	return p.parseExpr()
}

func (p *parser) parseExpr() Expr {
	return p.parseOr()
}

func (p *parser) parseOr() Expr {
	left := p.parseAnd()
	for p.isKw("or") || p.cur().kind == tokOrOr {
		sp := p.advance().span
		right := p.parseAnd()
		left = &BinaryExpr{Op: "or", Left: left, Right: right, Span: sp}
	}
	return left
}

func (p *parser) parseAnd() Expr {
	left := p.parseUnary()
	for p.isKw("and") || p.cur().kind == tokAndAnd {
		sp := p.advance().span
		right := p.parseUnary()
		left = &BinaryExpr{Op: "and", Left: left, Right: right, Span: sp}
	}
	return left
}

func (p *parser) parseUnary() Expr {
	if p.cur().kind == tokBang || p.isKw("not") {
		tk := p.advance()
		return &UnaryExpr{Op: "not", Operand: p.parseUnary(), Span: tk.span}
	}
	return p.parseCompare()
}

func (p *parser) parseCompare() Expr {
	left := p.parseAdd()
	tk := p.cur()
	switch {
	case tk.kind == tokEqEq, tk.kind == tokNeq, tk.kind == tokLt, tk.kind == tokLe, tk.kind == tokGt, tk.kind == tokGe:
		op := p.advance().lex
		right := p.parseAdd()
		return &BinaryExpr{Op: op, Left: left, Right: right, Span: tk.span}
	case p.isKw("in"):
		p.advance()
		right := p.parseAdd()
		return &BinaryExpr{Op: "in", Left: left, Right: right, Span: tk.span}
	case p.isKw("not") && p.peek(1).kind == tokIdent && p.peek(1).lex == "in":
		p.advance()
		p.advance()
		right := p.parseAdd()
		return &BinaryExpr{Op: "not in", Left: left, Right: right, Span: tk.span}
	case p.isKw("starts_with") || p.isKw("ends_with"):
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
	left := p.parsePrimary()
	for p.cur().kind == tokStar || p.cur().kind == tokSlash || p.cur().kind == tokPercent {
		tk := p.advance()
		right := p.parsePrimary()
		left = &BinaryExpr{Op: tk.lex, Left: left, Right: right, Span: tk.span}
	}
	return left
}

func (p *parser) parseDottedPath() string {
	var parts []string
	if p.cur().kind == tokIdent {
		parts = append(parts, p.advance().lex)
	}
	for p.cur().kind == tokDot {
		p.advance()
		if p.cur().kind == tokIdent {
			parts = append(parts, p.advance().lex)
		}
	}
	return strings.Join(parts, ".")
}

func (p *parser) parsePrimary() Expr {
	tk := p.cur()
	switch tk.kind {
	case tokLParen:
		p.advance()
		e := p.parseExpr()
		p.expect(tokRParen, "')'")
		return e
	case tokMinus:
		p.advance()
		sub := p.parsePrimary()
		return &UnaryExpr{Op: "-", Operand: sub, Span: tk.span}
	case tokLBracket:
		p.advance()
		var elems []Expr
		for p.cur().kind != tokRBracket && p.cur().kind != tokEOF {
			elems = append(elems, p.parseExpr())
			p.skipComma()
		}
		p.expect(tokRBracket, "']'")
		return &ListLit{Elems: elems, Span: tk.span}
	case tokString:
		p.advance()
		return &StringLit{Val: tk.lex, Span: tk.span}
	case tokMoney:
		p.advance()
		return &MoneyLit{Micros: tk.numI, Currency: tk.cur, Raw: tk.lex, Span: tk.span}
	case tokDuration:
		p.advance()
		return &DurationLit{Nanos: tk.nanos, Raw: tk.lex, Span: tk.span}
	case tokFloat:
		p.advance()
		if isCurrencyOrBps(p.cur()) {
			u := p.advance().lex
			if u == "bps" {
				return &BpsLit{Bps: int64(math.Round(tk.numF)), Span: tk.span}
			}
			return &MoneyLit{Micros: tk.numI, Currency: strings.ToUpper(u), Raw: tk.lex + " " + u, Span: tk.span}
		}
		return &FloatLit{Val: tk.numF, Micros: tk.numI, Raw: tk.lex, Span: tk.span}
	case tokInt:
		p.advance()
		if isCurrencyOrBps(p.cur()) {
			u := p.advance().lex
			if u == "bps" {
				return &BpsLit{Bps: tk.numI, Span: tk.span}
			}
			return &MoneyLit{Micros: tk.numI * Dec128MicroScale, Currency: strings.ToUpper(u), Raw: tk.lex + " " + u, Span: tk.span}
		}
		return &IntLit{Val: tk.numI, Span: tk.span}
	case tokIdent:
		if tk.lex == "true" {
			p.advance()
			return &BoolLit{Val: true, Span: tk.span}
		}
		if tk.lex == "false" {
			p.advance()
			return &BoolLit{Val: false, Span: tk.span}
		}
		if tk.lex == "any" && p.peek(1).kind == tokIdent && p.peek(2).kind == tokIdent && p.peek(2).lex == "in" {
			p.advance() // any
			vName := p.advance().lex
			p.advance() // in
			schema := p.parseDottedPath()
			schema = strings.TrimPrefix(schema, "facts.")
			var pred Expr = &BoolLit{Val: true, Span: tk.span}
			if p.cur().kind == tokLBrace {
				p.advance()
				pred = p.parseBlockExpr()
				p.expect(tokRBrace, "'}'")
			}
			return &AnyFactExpr{Var: vName, Schema: schema, Pred: pred, Span: tk.span}
		}
		path := p.parseDottedPath()
		return &FieldRef{Path: path, Span: tk.span}
	default:
		p.errorAt(tk.span, "unexpected token %q in expression", tk.lex)
		p.advance()
		return &BoolLit{Val: false, Span: tk.span}
	}
}

func isCurrencyOrBps(tk token) bool {
	if tk.kind != tokIdent {
		return false
	}
	switch strings.ToUpper(tk.lex) {
	case "USD", "EUR", "GBP", "JPY", "CAD", "AUD", "CHF", "BPS":
		return true
	}
	return false
}
