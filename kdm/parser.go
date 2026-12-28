package kdm

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odvcencio/kuda/ir"
)

// Parse parses a .kdm source file into an exact-span *File AST.
// Syntax errors are returned as structured KD6000 diagnostics.
func Parse(filename string, src []byte) (*File, []Diagnostic) {
	p := &parser{
		filename: filename,
		src:      string(src),
	}
	file := p.parseFile()
	if len(file.KudaDecls) != 0 && !HasErrors(p.diags) {
		p.diags = append(p.diags, compileDeclarations(file)...)
	}
	return file, p.diags
}

type parser struct {
	filename   string
	src        string
	pos        int
	parenDepth int
	diags      []Diagnostic
}

func (p *parser) lineCol(off int) (int, int) {
	if off < 0 {
		off = 0
	}
	if off > len(p.src) {
		off = len(p.src)
	}
	line, col := 1, 1
	for i := 0; i < off; i++ {
		if p.src[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

func (p *parser) span(start, end int) ir.Pos {
	sl, sc := p.lineCol(start)
	el, ec := p.lineCol(end)
	return ir.Pos{
		File:      p.filename,
		Line:      sl,
		Col:       sc,
		EndLine:   el,
		EndCol:    ec,
		StartByte: uint32(start),
		EndByte:   uint32(end),
	}
}

func (p *parser) errAt(start, end int, msg, hint string) {
	p.diags = append(p.diags, Diagnostic{
		Code:     "KD6000",
		Severity: "error",
		Message:  msg,
		Hint:     hint,
		Pos:      p.span(start, end),
	})
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) peek() byte {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *parser) startsWith(s string) bool {
	return strings.HasPrefix(p.src[p.pos:], s)
}

func (p *parser) skipWSComments() {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			p.pos++
			continue
		}
		if c == '/' && p.pos+1 < len(p.src) {
			if p.src[p.pos+1] == '/' {
				p.pos += 2
				for p.pos < len(p.src) && p.src[p.pos] != '\n' {
					p.pos++
				}
				continue
			}
			if p.src[p.pos+1] == '*' {
				p.pos += 2
				for p.pos+1 < len(p.src) && !(p.src[p.pos] == '*' && p.src[p.pos+1] == '/') {
					p.pos++
				}
				if p.pos+1 < len(p.src) {
					p.pos += 2
				} else {
					p.pos = len(p.src)
				}
				continue
			}
		}
		break
	}
}

func (p *parser) parseFile() *File {
	f := &File{Filename: p.filename}
	start := 0
	for {
		p.skipWSComments()
		if p.eof() {
			break
		}
		posBefore := p.pos
		if p.matchKeyword("package") || p.matchKeyword("pkg") {
			p.skipWSComments()
			name, ok := p.readDottedIdent()
			if !ok {
				p.errAt(p.pos, p.pos, "expected package name", "Example: pkg app")
				p.skipToSync()
				continue
			}
			f.Package = name
			p.skipWSComments()
			if p.peek() == ';' {
				p.pos++
			}
			continue
		}
		if p.matchKeyword("import") {
			imp := p.parseImport(posBefore)
			if imp != nil {
				f.Imports = append(f.Imports, *imp)
			}
			continue
		}
		if p.matchKeyword("uses") {
			rows := p.parseUsesRows()
			f.Uses = append(f.Uses, rows...)
			p.skipWSComments()
			if p.peek() == ';' {
				p.pos++
			}
			continue
		}
		if p.startsWith("<style") && isTagBoundary(p.src, p.pos+6) {
			sb := p.parseStyleBlock()
			if sb != nil {
				f.Styles = append(f.Styles, sb)
			}
			continue
		}
		if p.peekKeyword("struct") || p.peekKeyword("enum") || p.peekKeyword("func") {
			f.KudaDecls = append(f.KudaDecls, p.readKudaDecl())
			continue
		}
		island := false
		stream := false
		action := false
		if p.matchKeyword("pub") {
			p.errAt(posBefore, p.pos, "keyword 'pub' has been removed", "Export symbols by capitalizing their name (Go-style capitalization), e.g. `component Name` or `func Foo`.")
			p.skipWSComments()
		}
		for {
			if p.matchKeyword("@action") {
				action = true
				p.skipWSComments()
				if p.matchKeyword("pub") {
					p.errAt(p.pos-3, p.pos, "keyword 'pub' has been removed", "Export actions by capitalizing their name, e.g. `@action func CreateOrder(...)`.")
					p.skipWSComments()
				}
				break
			}
			if p.matchKeyword("@island") {
				island = true
				p.skipWSComments()
				continue
			}
			if p.matchKeyword("@stream") {
				stream = true
				p.skipWSComments()
				continue
			}
			break
		}
		if (island || stream) && p.matchKeyword("pub") {
			p.errAt(p.pos-3, p.pos, "keyword 'pub' has been removed", "Export components by capitalizing their name, e.g. `@island component Name(...)`.")
			p.skipWSComments()
		}
		if action {
			if p.peekKeyword("func") {
				fn := p.parseFnDecl()
				if fn != nil {
					f.Actions = append(f.Actions, &ActionDecl{
						Pub:      fn.Pub,
						Name:     fn.Name,
						Params:   fn.Params,
						RetType:  fn.RetType,
						Fallible: fn.Fallible,
						Uses:     fn.Uses,
						Body:     fn.Body,
						Span:     p.span(posBefore, int(fn.Span.EndByte)),
					})
				}
			} else {
				p.errAt(posBefore, p.pos, "expected 'func' after @action", "Declare server actions as `@action func CreateOrder(...) uses /fs/orders:rw { ... }`.")
				p.skipToSync()
			}
			continue
		}
		if p.matchKeyword("component") {
			comp := p.parseComponent(posBefore, island)
			if comp != nil {
				comp.Stream = stream
				f.Components = append(f.Components, comp)
			}
			continue
		}
		if island || stream {
			p.errAt(posBefore, p.pos, "expected 'component' after modifier", "Declare components as `component Name(...) { ... }` or `@island component Name(...) uses /dom/...:rw { ... }`.")
			p.skipToSync()
			continue
		}
		p.errAt(p.pos, p.pos+1, fmt.Sprintf("unexpected token %q at top level", string(p.peek())), "Expected `package`, `import`, `uses`, `@action func`, `component`, `@island component`, or `<style>`.")
		p.skipToSync()
		if p.pos == posBefore {
			p.pos++
		}
	}
	f.Span = p.span(start, len(p.src))
	return f
}

func (p *parser) parseImport(start int) *ImportDecl {
	p.skipWSComments()
	imp := &ImportDecl{}
	if p.peek() == '"' || p.peek() == '\'' {
		s, err := p.readString()
		if err != nil {
			p.errAt(start, p.pos, err.Error(), "")
			return nil
		}
		imp.Path = s
		imp.Alias = defaultImportAlias(s, false)
	} else {
		first, ok := p.readIdent()
		if !ok {
			p.errAt(p.pos, p.pos, "expected import path or alias", `Example: import "./model.kd" or import std.decimal`)
			p.skipToSync()
			return nil
		}
		p.skipWSComments()
		if p.peek() == '=' {
			p.pos++
			p.skipWSComments()
			s, err := p.readString()
			if err != nil {
				p.errAt(p.pos, p.pos, err.Error(), `Example: import Card = "./components/task_card.kdm"`)
				p.skipToSync()
				return nil
			}
			imp.Alias = first
			imp.Path = s
		} else {
			path := first
			for p.peek() == '.' {
				p.pos++
				seg, ok2 := p.readIdent()
				if !ok2 {
					p.errAt(p.pos, p.pos, "expected module segment after '.'", "Example: import std.decimal")
					p.skipToSync()
					return nil
				}
				path += "." + seg
			}
			imp.Path = path
			imp.IsModule = true
			imp.Alias = defaultImportAlias(path, true)
			p.skipWSComments()
			if p.matchKeyword("as") {
				p.skipWSComments()
				alias, ok2 := p.readIdent()
				if !ok2 {
					p.errAt(p.pos, p.pos, "expected alias identifier after 'as'", "Example: import std.decimal as dec")
					p.skipToSync()
					return nil
				}
				imp.Alias = alias
			}
		}
	}
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	imp.Span = p.span(start, p.pos)
	return imp
}

func (p *parser) parseUsesRows() []ir.UsesRow {
	var rows []ir.UsesRow
	for {
		p.skipWSComments()
		rStart := p.pos
		if p.peek() != '/' {
			if len(rows) == 0 {
				p.errAt(p.pos, p.pos, "expected capability path starting with '/' after 'uses'", "Example: uses /dom/counter:rw, /nav:ctl")
			}
			break
		}
		pathStart := p.pos
		for !p.eof() {
			c := p.src[p.pos]
			if isIdentChar(c) || c == '/' || c == '-' || c == '.' || c == '*' {
				p.pos++
			} else {
				break
			}
		}
		capPath := p.src[pathStart:p.pos]
		mode := ir.CapRO
		if p.peek() == ':' {
			p.pos++
			mStart := p.pos
			for !p.eof() && isIdentChar(p.src[p.pos]) {
				p.pos++
			}
			mStr := p.src[mStart:p.pos]
			parsed, ok := ir.ParseCapMode(mStr)
			if !ok {
				p.errAt(mStart, p.pos, fmt.Sprintf("invalid capability mode %q", mStr), "Valid modes: none, stat, ro, wo, rw, ctl.")
			} else {
				mode = parsed
			}
		}
		rows = append(rows, ir.UsesRow{
			Path: capPath,
			Mode: mode,
			Pos:  p.span(rStart, p.pos),
		})
		p.skipWSComments()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		break
	}
	return rows
}

func (p *parser) parseComponent(start int, island bool) *ComponentDecl {
	p.skipWSComments()
	name, ok := p.readIdent()
	if !ok {
		p.errAt(p.pos, p.pos, "expected component name", "")
		p.skipToSync()
		return nil
	}
	comp := &ComponentDecl{
		Pub:    isExportedKDMName(name),
		Island: island,
		Name:   name,
	}
	p.skipWSComments()
	if p.peek() == '(' {
		comp.Params = p.parseParams()
	}
	p.skipWSComments()
	if p.matchKeyword("uses") {
		comp.Uses = p.parseUsesRows()
	}
	p.skipWSComments()
	if p.peek() != '{' {
		p.errAt(p.pos, p.pos, fmt.Sprintf("expected '{' to start component %s body", name), "")
		p.skipToSync()
		return nil
	}
	p.pos++ // '{'

	for {
		p.skipMarkupWS()
		if p.eof() {
			p.errAt(start, p.pos, fmt.Sprintf("unclosed component %s body", name), "Add matching '}'.")
			break
		}
		if p.peek() == '}' {
			p.pos++
			break
		}
		// Inside component root, accept reactive decls, inline func, <style>, and markup.
		if p.peekKeyword("signal") {
			if d := p.parseSignalDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if p.peekKeyword("derived") {
			if d := p.parseDerivedDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if p.startsWith("@invariant") && !isIdentChar(byteAt(p.src, p.pos+len("@invariant"))) {
			if d := p.parseInvariantDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if p.startsWith("@eventually") && !isIdentChar(byteAt(p.src, p.pos+len("@eventually"))) {
			if d := p.parseEventuallyDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if p.startsWith("@fair") && !isIdentChar(byteAt(p.src, p.pos+len("@fair"))) {
			if d := p.parseFairDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if (p.startsWith("@requires") && !isIdentChar(byteAt(p.src, p.pos+len("@requires")))) ||
			(p.startsWith("@ensures") && !isIdentChar(byteAt(p.src, p.pos+len("@ensures")))) {
			specs := p.parseContractSpecs()
			p.skipWSComments()
			if p.matchKeyword("pub") {
				p.errAt(p.pos-3, p.pos, "keyword 'pub' has been removed", "Export functions by capitalizing their name (Go-style capitalization).")
				p.skipWSComments()
			}
			if p.peekKeyword("func") {
				if d := p.parseFnDecl(); d != nil {
					d.Specs = append(specs, d.Specs...)
					comp.Decls = append(comp.Decls, d)
				}
			} else if p.peekKeyword("fn") {
				p.errAt(p.pos, p.pos+2, "legacy 'fn' keyword has been removed", "Use 'func' instead of 'fn'.")
				p.matchKeyword("fn")
				_ = p.parseFnDeclBody(p.pos - 2)
			} else {
				p.errAt(p.pos, p.pos, "expected 'func' after @requires/@ensures annotation", "Attach @requires(...) / @ensures(...) directly before a component `func` handler.")
			}
			continue
		}
		if p.peekKeyword("pub") && p.peekAfterKeyword("pub", "func") {
			p.matchKeyword("pub")
			p.errAt(p.pos-3, p.pos, "keyword 'pub' has been removed", "Export functions by capitalizing their name (Go-style capitalization).")
			p.skipWSComments()
			if d := p.parseFnDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if p.peekKeyword("pub") && p.peekAfterKeyword("pub", "fn") {
			p.matchKeyword("pub")
			p.errAt(p.pos-3, p.pos, "keyword 'pub' has been removed", "Export functions by capitalizing their name (Go-style capitalization).")
			p.skipWSComments()
			p.errAt(p.pos, p.pos+2, "legacy 'fn' keyword has been removed", "Use 'func' instead of 'fn'.")
			p.matchKeyword("fn")
			_ = p.parseFnDeclBody(p.pos - 2)
			continue
		}
		if p.peekKeyword("func") {
			if d := p.parseFnDecl(); d != nil {
				comp.Decls = append(comp.Decls, d)
			}
			continue
		}
		if p.peekKeyword("fn") {
			p.errAt(p.pos, p.pos+2, "legacy 'fn' keyword has been removed", "Use 'func' instead of 'fn'.")
			p.matchKeyword("fn")
			_ = p.parseFnDeclBody(p.pos - 2)
			continue
		}
		if p.startsWith("<style") && isTagBoundary(p.src, p.pos+6) {
			if sb := p.parseStyleBlock(); sb != nil {
				comp.Styles = append(comp.Styles, sb)
			}
			continue
		}
		node := p.parseMarkupNode()
		if node != nil {
			if sb, ok := node.(*StyleBlock); ok {
				comp.Styles = append(comp.Styles, sb)
			} else {
				comp.Body = append(comp.Body, node)
			}
		} else {
			p.pos++
		}
	}

	comp.Span = p.span(start, p.pos)
	return comp
}

func (p *parser) parseParams() []Param {
	var params []Param
	if p.peek() != '(' {
		return nil
	}
	p.pos++
	for {
		p.skipWSComments()
		if p.eof() {
			p.errAt(p.pos, p.pos, "unclosed parameter list", "")
			return params
		}
		if p.peek() == ')' {
			p.pos++
			return params
		}
		ps := p.pos
		name, ok := p.readIdent()
		if !ok {
			p.errAt(p.pos, p.pos, "expected parameter name", "")
			for !p.eof() && p.peek() != ')' && p.peek() != ',' {
				p.pos++
			}
			if p.peek() == ',' {
				p.pos++
				continue
			}
			if p.peek() == ')' {
				p.pos++
			}
			return params
		}
		typeName := "any"
		p.skipWSComments()
		if p.peek() == ':' {
			p.pos++
			p.skipWSComments()
			typeName = p.readTypeName()
		}
		var def Expr
		p.skipWSComments()
		if p.peek() == '=' {
			p.pos++
			def = p.parseExpr()
		}
		params = append(params, Param{
			Name:     name,
			TypeName: typeName,
			Default:  def,
			Span:     p.span(ps, p.pos),
		})
		p.skipWSComments()
		if p.peek() == ',' {
			p.pos++
			continue
		}
		if p.peek() == ')' {
			p.pos++
			return params
		}
		p.errAt(p.pos, p.pos, "expected ',' or ')' in parameter list", "")
		return params
	}
}

func (p *parser) readTypeName() string {
	start := p.pos
	depth := 0
	for !p.eof() {
		c := p.src[p.pos]
		if c == '<' || c == '[' {
			depth++
			p.pos++
			continue
		}
		if c == '>' || c == ']' {
			if depth > 0 {
				depth--
				p.pos++
				continue
			}
			break
		}
		if depth == 0 && (c == ',' || c == ')' || c == '=' || c == ';' || c == '{' || c == ' ' || c == '\t' || c == '\n' || c == '\r') {
			break
		}
		p.pos++
	}
	return strings.TrimSpace(p.src[start:p.pos])
}

func (p *parser) parseSignalDecl() *SignalDecl {
	start := p.pos
	p.matchKeyword("signal")
	p.skipWSComments()
	name, ok := p.readIdent()
	if !ok {
		p.errAt(p.pos, p.pos, "expected signal name", "Example: signal count: i64 = initial")
		return nil
	}
	typeName := "i64"
	p.skipWSComments()
	if p.peek() == ':' {
		p.pos++
		p.skipWSComments()
		typeName = p.readTypeName()
	}
	var init Expr
	p.skipWSComments()
	if p.peek() == '=' {
		p.pos++
		init = p.parseExpr()
	}
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	return &SignalDecl{Name: name, TypeName: typeName, Init: init, Span: p.span(start, p.pos)}
}

func (p *parser) parseDerivedDecl() *DerivedDecl {
	start := p.pos
	p.matchKeyword("derived")
	p.skipWSComments()
	name, ok := p.readIdent()
	if !ok {
		p.errAt(p.pos, p.pos, "expected derived binding name", "Example: derived doubled: i64 = count * 2")
		return nil
	}
	typeName := "i64"
	p.skipWSComments()
	if p.peek() == ':' {
		p.pos++
		p.skipWSComments()
		typeName = p.readTypeName()
	}
	p.skipWSComments()
	if p.peek() == '=' {
		p.pos++
	} else {
		p.errAt(p.pos, p.pos, "expected '=' in derived declaration", "")
	}
	expr := p.parseExpr()
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	return &DerivedDecl{Name: name, TypeName: typeName, Expr: expr, Span: p.span(start, p.pos)}
}

func (p *parser) parseInvariantDecl() *InvariantDecl {
	start := p.pos
	p.pos += len("@invariant")
	p.skipWSComments()
	expr := p.parseParenExprOpt()
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	return &InvariantDecl{Expr: expr, Span: p.span(start, p.pos)}
}

func (p *parser) parseEventuallyDecl() *EventuallyDecl {
	start := p.pos
	p.pos += len("@eventually")
	p.skipWSComments()
	expr := p.parseParenExprOpt()
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	return &EventuallyDecl{Expr: expr, Span: p.span(start, p.pos)}
}

func (p *parser) parseFairDecl() *FairDecl {
	start := p.pos
	p.pos += len("@fair")
	p.skipWSComments()
	hasParen := false
	if p.peek() == '(' {
		hasParen = true
		p.pos++
		p.skipWSComments()
	}
	name, ok := p.readIdent()
	if !ok {
		p.errAt(p.pos, p.pos, "expected handler name in @fair(...)", "Example: @fair(on_ok)")
	}
	p.skipWSComments()
	if hasParen && p.peek() == ')' {
		p.pos++
	}
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	return &FairDecl{Handler: name, Span: p.span(start, p.pos)}
}

func (p *parser) parseContractSpecs() []ContractSpec {
	var specs []ContractSpec
	for {
		p.skipWSComments()
		start := p.pos
		kind := ""
		if p.startsWith("@requires") && !isIdentChar(byteAt(p.src, p.pos+len("@requires"))) {
			kind = "requires"
			p.pos += len("@requires")
		} else if p.startsWith("@ensures") && !isIdentChar(byteAt(p.src, p.pos+len("@ensures"))) {
			kind = "ensures"
			p.pos += len("@ensures")
		} else {
			break
		}
		p.skipWSComments()
		expr := p.parseParenExprOpt()
		p.skipWSComments()
		if p.peek() == ';' {
			p.pos++
		}
		specs = append(specs, ContractSpec{
			Kind: kind,
			Expr: expr,
			Span: p.span(start, p.pos),
		})
	}
	return specs
}

func isExportedKDMName(name string) bool {
	if name == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

func (p *parser) parseFnDecl() *FnDecl {
	start := p.pos
	p.matchKeyword("func")
	return p.parseFnDeclBody(start)
}

func (p *parser) parseFnDeclBody(start int) *FnDecl {
	p.skipWSComments()
	name, ok := p.readIdent()
	if !ok {
		p.errAt(p.pos, p.pos, "expected function name", "")
		return nil
	}
	fn := &FnDecl{Pub: isExportedKDMName(name), Name: name}
	p.skipWSComments()
	if p.peek() == '(' {
		fn.Params = p.parseParams()
	}
	p.skipWSComments()
	if p.startsWith("->") {
		p.pos += 2
		p.skipWSComments()
		fn.RetType = p.readTypeName()
	} else if p.peek() == '!' && !p.startsWith("!=") {
		p.pos++
		fn.Fallible = true
	}
	p.skipWSComments()
	if p.matchKeyword("uses") {
		fn.Uses = p.parseUsesRows()
	}
	p.skipWSComments()
	if p.peek() != '{' {
		p.errAt(p.pos, p.pos, fmt.Sprintf("expected '{' to start func %s body", name), "")
		return fn
	}
	fn.Body = p.parseStmtBlock()
	fn.Span = p.span(start, p.pos)
	return fn
}

func (p *parser) parseStmtBlock() []Stmt {
	var stmts []Stmt
	if p.peek() != '{' {
		return nil
	}
	p.pos++
	for {
		p.skipWSComments()
		if p.eof() {
			p.errAt(p.pos, p.pos, "unclosed '{' in function body", "")
			break
		}
		if p.peek() == '}' {
			p.pos++
			break
		}
		st := p.parseStmt()
		if st != nil {
			stmts = append(stmts, st)
		}
	}
	return stmts
}

func (p *parser) parseStmt() Stmt {
	p.skipWSComments()
	start := p.pos
	isLet := p.matchKeyword("let")
	isVar := !isLet && p.matchKeyword("var")
	if isLet || isVar {
		kw := "let"
		if isVar {
			kw = "var"
		}
		p.skipWSComments()
		if isLet && p.peekKeyword("mut") {
			p.errAt(p.pos, p.pos+3, "legacy 'let mut' has been removed", "Use 'var' instead of 'let mut'.")
			p.matchKeyword("mut")
			p.skipWSComments()
		}
		name, ok := p.readIdent()
		if !ok {
			p.errAt(p.pos, p.pos, fmt.Sprintf("expected variable name after '%s'", kw), "")
			return nil
		}
		ty := ""
		p.skipWSComments()
		if p.peek() == ':' {
			p.pos++
			p.skipWSComments()
			ty = p.readTypeName()
		}
		var init Expr
		p.skipHorizWS()
		if p.peek() == '=' {
			p.pos++
			init = p.parseExpr()
		}
		p.skipHorizWS()
		if p.peek() == ';' {
			p.pos++
		}
		return &LetStmt{Mutable: isVar, Name: name, TypeName: ty, Init: init, Span: p.span(start, p.pos)}
	}
	if p.matchKeyword("guard") {
		p.skipWSComments()
		cond := p.parseExpr()
		p.skipWSComments()
		if !p.matchKeyword("else") {
			p.errAt(p.pos, p.pos, "expected 'else' after guard condition", "Example: guard x > 0 else { return }")
		}
		p.skipWSComments()
		elseB := p.parseStmtBlock()
		return &GuardStmt{Cond: cond, Else: elseB, Span: p.span(start, p.pos)}
	}
	if p.matchKeyword("if") {
		p.skipWSComments()
		hasParen := false
		if p.peek() == '(' {
			hasParen = true
			p.pos++
		}
		cond := p.parseExpr()
		p.skipWSComments()
		if hasParen && p.peek() == ')' {
			p.pos++
		}
		p.skipWSComments()
		thenB := p.parseStmtBlock()
		var elseB []Stmt
		p.skipWSComments()
		if p.matchKeyword("else") {
			p.skipWSComments()
			if p.peekKeyword("if") {
				elseB = []Stmt{p.parseStmt()}
			} else {
				elseB = p.parseStmtBlock()
			}
		}
		return &IfStmt{Cond: cond, Then: thenB, Else: elseB, Span: p.span(start, p.pos)}
	}
	if p.matchKeyword("return") {
		p.skipHorizWS()
		var val Expr
		if p.peek() != '\n' && p.peek() != ';' && p.peek() != '}' && !p.eof() && !p.startsWith("//") && !p.startsWith("/*") {
			val = p.parseExpr()
		}
		p.skipHorizWS()
		if p.peek() == ';' {
			p.pos++
		}
		return &ReturnStmt{Val: val, Span: p.span(start, p.pos)}
	}

	// Check assignment `ident (= | += | -= | *= | /=) expr`
	save := p.pos
	if ident, ok := p.readIdent(); ok {
		p.skipWSComments()
		op := ""
		switch {
		case p.startsWith("+="):
			op = "+="
		case p.startsWith("-="):
			op = "-="
		case p.startsWith("*="):
			op = "*="
		case p.startsWith("/="):
			op = "/="
		case p.peek() == '=' && !p.startsWith("=="):
			op = "="
		}
		if op != "" {
			p.pos += len(op)
			val := p.parseExpr()
			p.skipWSComments()
			if p.peek() == ';' {
				p.pos++
			}
			return &AssignStmt{Target: ident, Op: op, Val: val, Span: p.span(start, p.pos)}
		}
	}
	p.pos = save
	expr := p.parseExpr()
	if expr == nil {
		p.errAt(p.pos, p.pos+1, "unexpected token in statement", "")
		p.pos++
		return nil
	}
	p.skipWSComments()
	if p.peek() == ';' {
		p.pos++
	}
	return &ExprStmt{Expr: expr, Span: p.span(start, p.pos)}
}

func (p *parser) parseMarkupChildren(stopTag string) []Node {
	var nodes []Node
	for {
		p.skipMarkupCommentsOnly()
		if p.eof() {
			if stopTag != "" {
				p.errAt(p.pos, p.pos, fmt.Sprintf("unclosed <%s> element", stopTag), fmt.Sprintf("Add matching </%s>.", stopTag))
			}
			break
		}
		if stopTag != "" && p.startsWith("</") {
			save := p.pos
			p.pos += 2
			p.skipWSComments()
			ctag := p.readTagName()
			p.skipWSComments()
			if p.peek() == '>' {
				p.pos++
			}
			if ctag == stopTag {
				break
			}
			p.errAt(save, p.pos, fmt.Sprintf("mismatched closing tag </%s>, expected </%s>", ctag, stopTag), "")
			break
		}
		if stopTag == "" && p.peek() == '}' {
			break
		}
		start := p.pos
		n := p.parseMarkupNode()
		if n != nil {
			nodes = append(nodes, n)
		} else if !p.eof() && p.pos == start {
			p.pos++
		}
	}
	// Trim whitespace-only leading/trailing text nodes for clean output.
	return trimBlankEdgeText(nodes)
}

func (p *parser) parseMarkupNode() Node {
	if p.eof() {
		return nil
	}
	if p.startsWith("<!--") {
		end := strings.Index(p.src[p.pos+4:], "-->")
		if end >= 0 {
			p.pos += 4 + end + 3
		} else {
			p.pos = len(p.src)
		}
		return nil
	}
	if p.startsWith("@if") && !isIdentChar(byteAt(p.src, p.pos+3)) {
		if n := p.parseIfNode(); n != nil {
			return n
		}
		return nil
	}
	if p.startsWith("@for") && !isIdentChar(byteAt(p.src, p.pos+4)) {
		if n := p.parseForNode(); n != nil {
			return n
		}
		return nil
	}
	if p.startsWith("@match") && !isIdentChar(byteAt(p.src, p.pos+6)) {
		if n := p.parseMatchNode(); n != nil {
			return n
		}
		return nil
	}
	if p.peek() == '{' {
		start := p.pos
		p.pos++
		expr := p.parseExpr()
		p.skipWSComments()
		if p.peek() == '}' {
			p.pos++
		} else {
			p.errAt(start, p.pos, "unclosed '{' in markup interpolation", "")
		}
		return &ExprNode{Expr: expr, Span: p.span(start, p.pos)}
	}
	if p.peek() == '<' {
		if p.startsWith("<style") && isTagBoundary(p.src, p.pos+6) {
			if sb := p.parseStyleBlock(); sb != nil {
				return sb
			}
			return nil
		}
		if el := p.parseElement(); el != nil {
			return el
		}
		return nil
	}
	// Plain text node up to '<', '{', '}', or '@if'/'@for'/'@match'.
	start := p.pos
	for !p.eof() {
		c := p.src[p.pos]
		if c == '<' || c == '{' || c == '}' {
			break
		}
		if c == '@' && (p.startsWith("@if") && !isIdentChar(byteAt(p.src, p.pos+3)) ||
			p.startsWith("@for") && !isIdentChar(byteAt(p.src, p.pos+4)) ||
			p.startsWith("@match") && !isIdentChar(byteAt(p.src, p.pos+6))) {
			break
		}
		p.pos++
	}
	txt := normalizeMarkupText(p.src[start:p.pos])
	if txt == "" {
		return nil
	}
	return &TextNode{Text: txt, Span: p.span(start, p.pos)}
}

func (p *parser) parseStyleBlock() *StyleBlock {
	start := p.pos
	// Advance past `<style ...>`.
	p.pos += len("<style")
	for !p.eof() && p.src[p.pos] != '>' {
		p.pos++
	}
	if !p.eof() {
		p.pos++
	}
	cssStart := p.pos
	// Case-insensitive search for `</style>`.
	restLow := strings.ToLower(p.src[cssStart:])
	idx := strings.Index(restLow, "</style")
	if idx < 0 {
		p.errAt(start, len(p.src), "unclosed <style> block", "Add matching </style>.")
		raw := p.src[cssStart:]
		p.pos = len(p.src)
		return &StyleBlock{RawCSS: raw, Span: p.span(start, p.pos)}
	}
	raw := p.src[cssStart : cssStart+idx]
	p.pos = cssStart + idx + len("</style")
	p.skipWSComments()
	if p.peek() == '>' {
		p.pos++
	}
	return &StyleBlock{RawCSS: raw, Span: p.span(start, p.pos)}
}

func (p *parser) parseElement() *ElemNode {
	start := p.pos
	p.pos++ // '<'
	tag := p.readTagName()
	if tag == "" {
		p.errAt(start, p.pos, "expected element tag name after '<'", "")
		return nil
	}
	el := &ElemNode{Tag: tag}
	for {
		p.skipWSComments()
		if p.eof() {
			p.errAt(start, p.pos, fmt.Sprintf("unclosed <%s> opening tag", tag), "")
			el.Span = p.span(start, p.pos)
			return el
		}
		if p.startsWith("/>") {
			p.pos += 2
			el.SelfClosing = true
			el.Span = p.span(start, p.pos)
			return el
		}
		if p.peek() == '>' {
			p.pos++
			break
		}
		attr := p.parseAttr()
		if attr != nil {
			el.Attrs = append(el.Attrs, *attr)
		} else if !p.eof() {
			p.pos++
		}
	}
	if !IsComponentTag(tag) && isHTMLVoidTag(strings.ToLower(tag)) {
		el.SelfClosing = true
		el.Span = p.span(start, p.pos)
		return el
	}
	el.Children = p.parseMarkupChildren(tag)
	el.Span = p.span(start, p.pos)
	return el
}

func (p *parser) parseAttr() *Attr {
	start := p.pos
	isEvent := false
	if p.peek() == '@' {
		isEvent = true
		p.pos++
	}
	nameStart := p.pos
	for !p.eof() {
		c := p.src[p.pos]
		if isIdentChar(c) || c == '-' || c == ':' {
			p.pos++
		} else {
			break
		}
	}
	name := p.src[nameStart:p.pos]
	if name == "" {
		return nil
	}
	var mods []string
	for p.peek() == '.' {
		p.pos++
		ms := p.pos
		for !p.eof() && (isIdentChar(p.src[p.pos]) || p.src[p.pos] == '-') {
			p.pos++
		}
		if p.pos > ms {
			mods = append(mods, p.src[ms:p.pos])
		}
	}
	attr := &Attr{
		Name:      name,
		Modifiers: mods,
		IsEvent:   isEvent,
	}
	if !isEvent && isRawOnEventAttr(name) {
		attr.IsRawEvent = true
	}
	p.skipWSComments()
	if p.peek() != '=' {
		attr.IsBool = true
		attr.Span = p.span(start, p.pos)
		return attr
	}
	p.pos++ // '='
	p.skipWSComments()
	switch p.peek() {
	case '"', '\'':
		s, err := p.readString()
		if err != nil {
			p.errAt(start, p.pos, err.Error(), "")
		}
		attr.StrVal = s
	case '{':
		p.pos++
		attr.IsExpr = true
		attr.ExprVal = p.parseExpr()
		p.skipWSComments()
		if p.peek() == '}' {
			p.pos++
		} else {
			p.errAt(start, p.pos, "unclosed '{' in attribute expression", "")
		}
	default:
		// Unquoted bare value fallback (e.g. `tabindex=0`).
		vs := p.pos
		for !p.eof() && !isSpaceByte(p.src[p.pos]) && p.src[p.pos] != '>' && !p.startsWith("/>") {
			p.pos++
		}
		attr.StrVal = p.src[vs:p.pos]
	}
	attr.Span = p.span(start, p.pos)
	return attr
}

func (p *parser) parseIfNode() *IfNode {
	start := p.pos
	node := &IfNode{}
	for {
		bStart := p.pos
		if len(node.Branches) == 0 {
			p.pos += len("@if")
		} else {
			p.pos += len("@else")
			p.skipWSComments()
			p.pos += len("if")
		}
		p.skipWSComments()
		cond := p.parseParenExprOpt()
		p.skipWSComments()
		body := p.parseMarkupBlock()
		node.Branches = append(node.Branches, IfBranch{
			Cond: cond,
			Body: body,
			Span: p.span(bStart, p.pos),
		})
		p.skipWSComments()
		if !p.startsWith("@else") || isIdentChar(byteAt(p.src, p.pos+5)) {
			break
		}
		save := p.pos
		p.pos += len("@else")
		p.skipWSComments()
		if p.matchKeyword("if") {
			p.pos = save
			continue
		}
		node.Else = p.parseMarkupBlock()
		break
	}
	node.Span = p.span(start, p.pos)
	return node
}

func (p *parser) parseForNode() *ForNode {
	start := p.pos
	p.pos += len("@for")
	p.skipWSComments()
	if p.peek() == '(' {
		p.pos++
	}
	p.skipWSComments()
	itemVar, ok := p.readIdent()
	if !ok {
		p.errAt(p.pos, p.pos, "expected loop variable name in @for", "Example: @for (item in items) key={item.id} { ... }")
	}
	idxVar := ""
	p.skipWSComments()
	if p.peek() == ',' {
		p.pos++
		p.skipWSComments()
		idxVar, _ = p.readIdent()
		p.skipWSComments()
	}
	if !p.matchKeyword("in") {
		p.errAt(p.pos, p.pos, "expected 'in' in @for header", "Example: @for (item in items) key={item.id} { ... }")
	}
	iter := p.parseExpr()
	p.skipWSComments()
	if p.peek() == ')' {
		p.pos++
	}
	var key Expr
	p.skipWSComments()
	if p.matchKeyword("key") {
		p.skipWSComments()
		if p.peek() == '=' {
			p.pos++
			p.skipWSComments()
		}
		if p.peek() == '{' {
			p.pos++
			key = p.parseExpr()
			p.skipWSComments()
			if p.peek() == '}' {
				p.pos++
			}
		} else {
			key = p.parseExpr()
		}
	}
	p.skipWSComments()
	body := p.parseMarkupBlock()
	return &ForNode{
		ItemVar:  itemVar,
		IndexVar: idxVar,
		Iter:     iter,
		Key:      key,
		Body:     body,
		Span:     p.span(start, p.pos),
	}
}

func (p *parser) parseMatchNode() *MatchNode {
	start := p.pos
	p.pos += len("@match")
	p.skipWSComments()
	subj := p.parseParenExprOpt()
	p.skipWSComments()
	node := &MatchNode{Expr: subj}
	if p.peek() != '{' {
		p.errAt(p.pos, p.pos, "expected '{' in @match expression", "")
		node.Span = p.span(start, p.pos)
		return node
	}
	p.pos++
	for {
		p.skipWSComments()
		if p.eof() {
			p.errAt(start, p.pos, "unclosed @match block", "")
			break
		}
		if p.peek() == '}' {
			p.pos++
			break
		}
		aStart := p.pos
		arm := MatchArm{}
		if p.peek() == '_' && !isIdentChar(byteAt(p.src, p.pos+1)) {
			p.pos++
			arm.Wildcard = true
		} else if p.peek() == '"' || p.peek() == '\'' {
			s, err := p.readString()
			if err != nil {
				p.errAt(aStart, p.pos, err.Error(), "")
			}
			arm.Literal = &StrLitExpr{Val: s, Span: p.span(aStart, p.pos)}
		} else if isDigit(p.peek()) || (p.peek() == '-' && isDigit(byteAt(p.src, p.pos+1))) {
			arm.Literal = p.parseNumber()
		} else {
			v, ok := p.readIdent()
			if !ok {
				p.errAt(p.pos, p.pos+1, "expected variant name or '_' in @match arm", "")
				p.pos++
				continue
			}
			if v == "true" || v == "false" {
				arm.Literal = &BoolLitExpr{Val: v == "true", Span: p.span(aStart, p.pos)}
			} else {
				arm.Variant = v
				p.skipWSComments()
				if p.peek() == '(' {
					p.pos++
					for {
						p.skipWSComments()
						if p.eof() || p.peek() == ')' {
							if p.peek() == ')' {
								p.pos++
							}
							break
						}
						bv, ok := p.readIdent()
						if ok {
							arm.BindVars = append(arm.BindVars, bv)
						}
						p.skipWSComments()
						if p.peek() == ',' {
							p.pos++
							continue
						}
						if p.peek() == ')' {
							p.pos++
							break
						}
						break
					}
				}
			}
		}
		p.skipWSComments()
		if !p.startsWith("=>") {
			p.errAt(p.pos, p.pos, "expected '=>' in @match arm", "Example: Variant(x) => { ... }")
		} else {
			p.pos += 2
		}
		p.skipWSComments()
		if p.peek() == '{' {
			arm.Body = p.parseMarkupBlock()
		} else {
			if n := p.parseMarkupNode(); n != nil {
				arm.Body = []Node{n}
			}
		}
		arm.Span = p.span(aStart, p.pos)
		node.Arms = append(node.Arms, arm)
		p.skipWSComments()
		if p.peek() == ',' {
			p.pos++
		}
	}
	node.Span = p.span(start, p.pos)
	return node
}

func (p *parser) parseParenExprOpt() Expr {
	hasParen := false
	if p.peek() == '(' {
		hasParen = true
		p.pos++
		p.parenDepth++
	}
	e := p.parseExpr()
	p.skipWSComments()
	if hasParen {
		p.parenDepth--
		if p.peek() == ')' {
			p.pos++
		}
	}
	return e
}

func (p *parser) parseMarkupBlock() []Node {
	if p.peek() != '{' {
		p.errAt(p.pos, p.pos, "expected '{' to start markup block", "")
		return nil
	}
	p.pos++
	body := p.parseMarkupChildren("")
	p.skipWSComments()
	if p.peek() == '}' {
		p.pos++
	} else {
		p.errAt(p.pos, p.pos, "expected '}' to close markup block", "")
	}
	return body
}

// ── Expression parser (precedence climbing) ───────────────────────────────────

func (p *parser) parseExpr() Expr {
	return p.parseBinExpr(1)
}

func (p *parser) parseBinExpr(minPrec int) Expr {
	left := p.parseUnary()
	if left == nil {
		return nil
	}
	for {
		if p.parenDepth > 0 {
			p.skipWSComments()
		} else {
			p.skipHorizWS()
		}
		op, prec := p.peekBinOp()
		if op == "" || prec < minPrec {
			break
		}
		p.pos += len(op)
		right := p.parseBinExpr(prec + 1)
		if right == nil {
			p.errAt(p.pos, p.pos, fmt.Sprintf("expected expression after %q", op), "")
			return left
		}
		start := int(left.ExprSpan().StartByte)
		end := int(right.ExprSpan().EndByte)
		left = &BinaryExpr{Op: op, Left: left, Right: right, Span: p.span(start, end)}
	}
	return left
}

func (p *parser) peekBinOp() (string, int) {
	switch {
	case p.startsWith("||"):
		return "||", 1
	case p.startsWith("&&"):
		return "&&", 2
	case p.startsWith("=="):
		return "==", 3
	case p.startsWith("!="):
		return "!=", 3
	case p.startsWith("<="):
		return "<=", 4
	case p.startsWith(">="):
		return ">=", 4
	case p.peek() == '<' && !p.startsWith("<<"):
		return "<", 4
	case p.peek() == '>' && !p.startsWith(">>"):
		return ">", 4
	case p.peek() == '+' && !p.startsWith("+="):
		return "+", 5
	case p.peek() == '-' && !p.startsWith("-="):
		return "-", 5
	case p.peek() == '*' && !p.startsWith("*="):
		return "*", 6
	case p.peek() == '/' && !p.startsWith("/=") && !p.startsWith("//") && !p.startsWith("/*"):
		return "/", 6
	case p.peek() == '%':
		return "%", 6
	}
	return "", 0
}

func (p *parser) parseUnary() Expr {
	p.skipWSComments()
	start := p.pos
	if p.peek() == '!' && !p.startsWith("!=") {
		p.pos++
		op := p.parseUnary()
		return &UnaryExpr{Op: "!", Operand: op, Span: p.span(start, p.pos)}
	}
	if p.peek() == '-' && !isDigit(byteAt(p.src, p.pos+1)) && !p.startsWith("-=") {
		p.pos++
		op := p.parseUnary()
		return &UnaryExpr{Op: "-", Operand: op, Span: p.span(start, p.pos)}
	}
	return p.parsePostfix()
}

func (p *parser) parsePostfix() Expr {
	expr := p.parsePrimary()
	if expr == nil {
		return nil
	}
	for {
		save := p.pos
		if p.parenDepth > 0 {
			p.skipWSComments()
		} else {
			p.skipHorizWS()
		}
		start := int(expr.ExprSpan().StartByte)
		if p.peek() == '?' && !p.startsWith("??") {
			p.pos++
			expr = &UnaryExpr{Op: "?", Operand: expr, Span: p.span(start, p.pos)}
			continue
		}
		if p.peek() == '.' {
			p.pos++
			field, ok := p.readIdent()
			if !ok {
				p.errAt(p.pos, p.pos, "expected field name after '.'", "")
				return expr
			}
			expr = &MemberExpr{Base: expr, Field: field, Span: p.span(start, p.pos)}
			continue
		}
		if p.peek() == '[' {
			p.pos++
			p.parenDepth++
			idx := p.parseExpr()
			p.skipWSComments()
			p.parenDepth--
			if p.peek() == ']' {
				p.pos++
			}
			expr = &IndexExpr{Base: expr, Index: idx, Span: p.span(start, p.pos)}
			continue
		}
		if p.peek() == '(' {
			p.pos++
			p.parenDepth++
			var args []Expr
			for {
				p.skipWSComments()
				if p.eof() || p.peek() == ')' {
					if p.peek() == ')' {
						p.pos++
					}
					break
				}
				a := p.parseExpr()
				if a != nil {
					args = append(args, a)
				}
				p.skipWSComments()
				if p.peek() == ',' {
					p.pos++
					continue
				}
				if p.peek() == ')' {
					p.pos++
					break
				}
				break
			}
			p.parenDepth--
			expr = &CallExpr{Callee: expr, Args: args, Span: p.span(start, p.pos)}
			continue
		}
		if p.parenDepth == 0 {
			p.skipWSComments()
			if p.peek() == '.' {
				p.pos++
				field, ok := p.readIdent()
				if !ok {
					p.errAt(p.pos, p.pos, "expected field name after '.'", "")
					return expr
				}
				expr = &MemberExpr{Base: expr, Field: field, Span: p.span(start, p.pos)}
				continue
			}
		}
		p.pos = save
		break
	}
	return expr
}

func (p *parser) parsePrimary() Expr {
	p.skipWSComments()
	start := p.pos
	if p.eof() {
		return nil
	}
	c := p.peek()
	if c == '(' {
		p.pos++
		p.parenDepth++
		inner := p.parseExpr()
		p.skipWSComments()
		p.parenDepth--
		if p.peek() == ')' {
			p.pos++
		}
		return &ParenExpr{Inner: inner, Span: p.span(start, p.pos)}
	}
	if c == '"' || c == '\'' {
		s, err := p.readString()
		if err != nil {
			p.errAt(start, p.pos, err.Error(), "")
		}
		return &StrLitExpr{Val: s, Span: p.span(start, p.pos)}
	}
	if isDigit(c) || (c == '-' && isDigit(byteAt(p.src, p.pos+1))) {
		return p.parseNumber()
	}
	if ident, ok := p.readIdent(); ok {
		if ident == "true" || ident == "false" {
			return &BoolLitExpr{Val: ident == "true", Span: p.span(start, p.pos)}
		}
		return &IdentExpr{Name: ident, Span: p.span(start, p.pos)}
	}
	return nil
}

func (p *parser) parseNumber() Expr {
	start := p.pos
	if p.peek() == '-' {
		p.pos++
	}
	isFloat := false
	isHex := false
	if p.startsWith("0x") || p.startsWith("0X") {
		isHex = true
		p.pos += 2
		for !p.eof() && (isHexDigit(p.src[p.pos]) || p.src[p.pos] == '_') {
			p.pos++
		}
	} else {
		for !p.eof() && (isDigit(p.src[p.pos]) || p.src[p.pos] == '_') {
			p.pos++
		}
		if p.peek() == '.' && isDigit(byteAt(p.src, p.pos+1)) {
			isFloat = true
			p.pos++
			for !p.eof() && (isDigit(p.src[p.pos]) || p.src[p.pos] == '_') {
				p.pos++
			}
		}
	}
	raw := p.src[start:p.pos]
	cleaned := strings.ReplaceAll(raw, "_", "")
	if isFloat {
		v, _ := strconv.ParseFloat(cleaned, 64)
		return &FloatLitExpr{Raw: raw, Val: v, Span: p.span(start, p.pos)}
	}
	if isHex {
		v, _ := strconv.ParseInt(cleaned, 0, 64)
		return &IntLitExpr{Raw: raw, Val: v, Span: p.span(start, p.pos)}
	}
	v, _ := strconv.ParseInt(cleaned, 10, 64)
	return &IntLitExpr{Raw: raw, Val: v, Span: p.span(start, p.pos)}
}

// ── Low-level lexer helpers ───────────────────────────────────────────────────

func (p *parser) readIdent() (string, bool) {
	if p.eof() || !isIdentStart(p.src[p.pos]) {
		return "", false
	}
	start := p.pos
	p.pos++
	for !p.eof() && isIdentChar(p.src[p.pos]) {
		p.pos++
	}
	return p.src[start:p.pos], true
}

func (p *parser) skipHorizWS() {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == ' ' || c == '\t' || c == '\r' {
			p.pos++
			continue
		}
		break
	}
}

func (p *parser) readDottedIdent() (string, bool) {
	first, ok := p.readIdent()
	if !ok {
		return "", false
	}
	var b strings.Builder
	b.WriteString(first)
	for p.peek() == '.' {
		save := p.pos
		p.pos++
		next, ok2 := p.readIdent()
		if !ok2 {
			p.pos = save
			break
		}
		b.WriteByte('.')
		b.WriteString(next)
	}
	return b.String(), true
}

func (p *parser) readTagName() string {
	start := p.pos
	for !p.eof() {
		c := p.src[p.pos]
		if isIdentChar(c) || c == '-' || c == '.' || c == ':' {
			p.pos++
		} else {
			break
		}
	}
	return p.src[start:p.pos]
}

func (p *parser) readString() (string, error) {
	quote := p.peek()
	if quote != '"' && quote != '\'' {
		return "", fmt.Errorf("expected string literal")
	}
	p.pos++
	var b strings.Builder
	for !p.eof() {
		c := p.src[p.pos]
		p.pos++
		if c == quote {
			return b.String(), nil
		}
		if c == '\\' && !p.eof() {
			esc := p.src[p.pos]
			p.pos++
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\':
				b.WriteByte('\\')
			case '"':
				b.WriteByte('"')
			case '\'':
				b.WriteByte('\'')
			default:
				b.WriteByte(esc)
			}
			continue
		}
		b.WriteByte(c)
	}
	return b.String(), fmt.Errorf("unterminated string literal")
}

func (p *parser) matchKeyword(kw string) bool {
	if !strings.HasPrefix(p.src[p.pos:], kw) {
		return false
	}
	next := byteAt(p.src, p.pos+len(kw))
	if isIdentChar(next) {
		return false
	}
	p.pos += len(kw)
	return true
}

func (p *parser) peekKeyword(kw string) bool {
	if !strings.HasPrefix(p.src[p.pos:], kw) {
		return false
	}
	return !isIdentChar(byteAt(p.src, p.pos+len(kw)))
}

func (p *parser) peekAfterKeyword(first, second string) bool {
	save := p.pos
	defer func() { p.pos = save }()
	if !p.matchKeyword(first) {
		return false
	}
	p.skipWSComments()
	return p.peekKeyword(second)
}

func (p *parser) skipMarkupWS() {
	p.skipWSComments()
	for p.startsWith("<!--") {
		end := strings.Index(p.src[p.pos+4:], "-->")
		if end >= 0 {
			p.pos += 4 + end + 3
		} else {
			p.pos = len(p.src)
		}
		p.skipWSComments()
	}
}

func (p *parser) skipMarkupCommentsOnly() {
	for {
		save := p.pos
		for !p.eof() && isSpaceByte(p.src[p.pos]) {
			p.pos++
		}
		if p.startsWith("<!--") {
			end := strings.Index(p.src[p.pos+4:], "-->")
			if end >= 0 {
				p.pos += 4 + end + 3
			} else {
				p.pos = len(p.src)
			}
			continue
		}
		// Keep whitespace only if next char is text or `{expr}` (not '<', '}', '@if', '@for', '@match').
		if p.eof() || p.peek() == '<' || p.peek() == '}' ||
			(p.startsWith("@if") && !isIdentChar(byteAt(p.src, p.pos+3))) ||
			(p.startsWith("@for") && !isIdentChar(byteAt(p.src, p.pos+4))) ||
			(p.startsWith("@match") && !isIdentChar(byteAt(p.src, p.pos+6))) {
			return
		}
		p.pos = save
		return
	}
}

func (p *parser) skipToSync() {
	for !p.eof() {
		c := p.src[p.pos]
		if c == ';' || c == '}' {
			p.pos++
			return
		}
		p.pos++
	}
}

func normalizeMarkupText(s string) string {
	// Collapse runs of whitespace to single spaces while preserving a single
	// leading or trailing space so `Member: {user}` renders with spacing.
	if s == "" {
		return ""
	}
	leadSpace := isSpaceByte(s[0])
	trailSpace := isSpaceByte(s[len(s)-1])
	var b strings.Builder
	b.Grow(len(s))
	inSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isSpaceByte(c) {
			inSpace = true
			continue
		}
		if inSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		inSpace = false
		b.WriteByte(c)
	}
	if b.Len() == 0 {
		return ""
	}
	out := b.String()
	if leadSpace {
		out = " " + out
	}
	if trailSpace {
		out = out + " "
	}
	return out
}

func trimBlankEdgeText(nodes []Node) []Node {
	for len(nodes) > 0 {
		if t, ok := nodes[0].(*TextNode); ok {
			t.Text = strings.TrimLeft(t.Text, " \t\r\n")
			if t.Text == "" {
				nodes = nodes[1:]
				continue
			}
		}
		break
	}
	for len(nodes) > 0 {
		if t, ok := nodes[len(nodes)-1].(*TextNode); ok {
			t.Text = strings.TrimRight(t.Text, " \t\r\n")
			if t.Text == "" {
				nodes = nodes[:len(nodes)-1]
				continue
			}
		}
		break
	}
	return nodes
}

func isRawOnEventAttr(name string) bool {
	if len(name) <= 2 {
		return false
	}
	low := strings.ToLower(name)
	if !strings.HasPrefix(low, "on") {
		return false
	}
	c := low[2]
	return c >= 'a' && c <= 'z'
}

func isHTMLVoidTag(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

func isTagBoundary(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	c := s[idx]
	return isSpaceByte(c) || c == '>' || c == '/'
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentChar(c byte) bool {
	return isIdentStart(c) || isDigit(c)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func byteAt(s string, i int) byte {
	if i < 0 || i >= len(s) {
		return 0
	}
	return s[i]
}
