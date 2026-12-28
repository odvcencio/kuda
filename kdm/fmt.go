package kdm

import (
	"bytes"
	"strings"
)

// FormatKDM parses src and returns deterministically formatted canonical .kdm source.
func FormatKDM(src []byte) ([]byte, error) {
	file, diags := Parse("format.kdm", src)
	if HasErrors(diags) {
		return nil, &formatError{msg: RenderDiagnostics(diags)}
	}
	var b bytes.Buffer
	if file.Package != "" {
		b.WriteString("package ")
		b.WriteString(file.Package)
		b.WriteByte('\n')
	}
	if len(file.Imports) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		for _, imp := range file.Imports {
			b.WriteString("import ")
			if imp.IsModule {
				b.WriteString(imp.Path)
				if imp.Alias != "" && imp.Alias != defaultImportAlias(imp.Path, true) {
					b.WriteString(" as ")
					b.WriteString(imp.Alias)
				}
			} else {
				if imp.Alias != "" && imp.Alias != defaultImportAlias(imp.Path, false) {
					b.WriteString(imp.Alias)
					b.WriteString(" = ")
				}
				b.WriteString(quoteStr(imp.Path))
			}
			b.WriteByte('\n')
		}
	}
	if len(file.Uses) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("uses ")
		for i, u := range file.Uses {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(u.String())
		}
		b.WriteByte('\n')
	}
	for _, decl := range file.KudaDecls {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(decl)
		b.WriteByte('\n')
	}
	for _, act := range file.Actions {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		writeFmtAction(&b, act)
	}
	for _, sb := range file.Styles {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		writeFmtStyle(&b, sb.RawCSS, 0)
	}
	for _, comp := range file.Components {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		writeFmtComponent(&b, comp)
	}
	return b.Bytes(), nil
}

type formatError struct{ msg string }

func (e *formatError) Error() string { return "kdm fmt: " + e.msg }

func writeFmtAction(b *bytes.Buffer, act *ActionDecl) {
	b.WriteString("@action func ")
	b.WriteString(act.Name)
	b.WriteByte('(')
	for i, p := range act.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(p.Name)
		if p.TypeName != "" {
			b.WriteString(": ")
			b.WriteString(p.TypeName)
		}
	}
	b.WriteByte(')')
	if act.RetType != "" {
		b.WriteString(" -> ")
		b.WriteString(act.RetType)
	} else if act.Fallible {
		b.WriteString(" !")
	}
	if len(act.Uses) > 0 {
		b.WriteString(" uses ")
		for i, u := range act.Uses {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(u.String())
		}
	}
	b.WriteString(" {\n")
	for _, st := range act.Body {
		writeFmtStmt(b, st, 1)
	}
	b.WriteString("}\n")
}

func writeFmtComponent(b *bytes.Buffer, comp *ComponentDecl) {
	if comp.Stream {
		b.WriteString("@stream ")
	}
	if comp.Island {
		b.WriteString("@island ")
	}
	b.WriteString("component ")
	b.WriteString(comp.Name)
	b.WriteByte('(')
	for i, p := range comp.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(p.Name)
		if p.TypeName != "" {
			b.WriteString(": ")
			b.WriteString(p.TypeName)
		}
		if p.Default != nil {
			b.WriteString(" = ")
			b.WriteString(FormatExpr(p.Default))
		}
	}
	b.WriteByte(')')
	if len(comp.Uses) > 0 {
		b.WriteString(" uses ")
		for i, u := range comp.Uses {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(u.String())
		}
	}
	b.WriteString(" {\n")
	for _, d := range comp.Decls {
		writeFmtDecl(b, d, 1)
	}
	if len(comp.Decls) > 0 && (len(comp.Styles) > 0 || len(comp.Body) > 0) {
		b.WriteByte('\n')
	}
	for _, sb := range comp.Styles {
		writeFmtStyle(b, sb.RawCSS, 1)
	}
	if len(comp.Styles) > 0 && len(comp.Body) > 0 {
		b.WriteByte('\n')
	}
	for _, n := range comp.Body {
		writeFmtNode(b, n, 1)
	}
	b.WriteString("}\n")
}

func writeFmtDecl(b *bytes.Buffer, d IslandDecl, indent int) {
	ind := strings.Repeat("  ", indent)
	switch x := d.(type) {
	case *SignalDecl:
		b.WriteString(ind)
		b.WriteString("signal ")
		b.WriteString(x.Name)
		if x.TypeName != "" {
			b.WriteString(": ")
			b.WriteString(x.TypeName)
		}
		if x.Init != nil {
			b.WriteString(" = ")
			b.WriteString(FormatExpr(x.Init))
		}
		b.WriteByte('\n')
	case *DerivedDecl:
		b.WriteString(ind)
		b.WriteString("derived ")
		b.WriteString(x.Name)
		if x.TypeName != "" {
			b.WriteString(": ")
			b.WriteString(x.TypeName)
		}
		b.WriteString(" = ")
		b.WriteString(FormatExpr(x.Expr))
		b.WriteByte('\n')
	case *InvariantDecl:
		b.WriteString(ind)
		b.WriteString("@invariant(")
		b.WriteString(FormatExpr(x.Expr))
		b.WriteString(")\n")
	case *EventuallyDecl:
		b.WriteString(ind)
		b.WriteString("@eventually(")
		b.WriteString(FormatExpr(x.Expr))
		b.WriteString(")\n")
	case *FairDecl:
		b.WriteString(ind)
		b.WriteString("@fair(")
		b.WriteString(x.Handler)
		b.WriteString(")\n")
	case *FnDecl:
		for _, sp := range x.Specs {
			b.WriteString(ind)
			b.WriteByte('@')
			b.WriteString(sp.Kind)
			b.WriteByte('(')
			b.WriteString(FormatExpr(sp.Expr))
			b.WriteString(")\n")
		}
		b.WriteString(ind)
		b.WriteString("func ")
		b.WriteString(x.Name)
		b.WriteByte('(')
		for i, p := range x.Params {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(p.Name)
			if p.TypeName != "" {
				b.WriteString(": ")
				b.WriteString(p.TypeName)
			}
		}
		b.WriteByte(')')
		if x.RetType != "" {
			b.WriteString(" -> ")
			b.WriteString(x.RetType)
		} else if x.Fallible {
			b.WriteString(" !")
		}
		if len(x.Uses) > 0 {
			b.WriteString(" uses ")
			for i, u := range x.Uses {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(u.String())
			}
		}
		b.WriteString(" {\n")
		for _, st := range x.Body {
			writeFmtStmt(b, st, indent+1)
		}
		b.WriteString(ind)
		b.WriteString("}\n")
	}
}

func writeFmtStmt(b *bytes.Buffer, st Stmt, indent int) {
	ind := strings.Repeat("  ", indent)
	switch x := st.(type) {
	case *LetStmt:
		b.WriteString(ind)
		if x.Mutable {
			b.WriteString("var ")
		} else {
			b.WriteString("let ")
		}
		b.WriteString(x.Name)
		if x.TypeName != "" {
			b.WriteString(": ")
			b.WriteString(x.TypeName)
		}
		if x.Init != nil {
			b.WriteString(" = ")
			b.WriteString(FormatExpr(x.Init))
		}
		b.WriteByte('\n')
	case *GuardStmt:
		b.WriteString(ind)
		b.WriteString("guard ")
		b.WriteString(FormatExpr(x.Cond))
		b.WriteString(" else {\n")
		for _, s := range x.Else {
			writeFmtStmt(b, s, indent+1)
		}
		b.WriteString(ind)
		b.WriteString("}\n")
	case *AssignStmt:
		b.WriteString(ind)
		b.WriteString(x.Target)
		b.WriteByte(' ')
		b.WriteString(x.Op)
		b.WriteByte(' ')
		b.WriteString(FormatExpr(x.Val))
		b.WriteByte('\n')
	case *IfStmt:
		b.WriteString(ind)
		writeFmtIfStmt(b, x, indent)
		b.WriteByte('\n')
	case *ReturnStmt:
		b.WriteString(ind)
		b.WriteString("return")
		if x.Val != nil {
			b.WriteByte(' ')
			b.WriteString(FormatExpr(x.Val))
		}
		b.WriteByte('\n')
	case *ExprStmt:
		b.WriteString(ind)
		b.WriteString(FormatExpr(x.Expr))
		b.WriteByte('\n')
	}
}

func writeFmtIfStmt(b *bytes.Buffer, x *IfStmt, indent int) {
	ind := strings.Repeat("  ", indent)
	b.WriteString("if (")
	b.WriteString(FormatExpr(x.Cond))
	b.WriteString(") {\n")
	for _, s := range x.Then {
		writeFmtStmt(b, s, indent+1)
	}
	b.WriteString(ind)
	b.WriteByte('}')
	if len(x.Else) == 1 {
		if elif, ok := x.Else[0].(*IfStmt); ok {
			b.WriteString(" else ")
			writeFmtIfStmt(b, elif, indent)
			return
		}
	}
	if len(x.Else) > 0 {
		b.WriteString(" else {\n")
		for _, s := range x.Else {
			writeFmtStmt(b, s, indent+1)
		}
		b.WriteString(ind)
		b.WriteByte('}')
	}
}

func writeFmtStyle(b *bytes.Buffer, rawCSS string, indent int) {
	ind := strings.Repeat("  ", indent)
	innerInd := strings.Repeat("  ", indent+1)
	b.WriteString(ind)
	b.WriteString("<style>\n")
	for _, line := range strings.Split(strings.TrimSpace(rawCSS), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		b.WriteString(innerInd)
		b.WriteString(trimmed)
		b.WriteByte('\n')
	}
	b.WriteString(ind)
	b.WriteString("</style>\n")
}

func writeFmtNode(b *bytes.Buffer, n Node, indent int) {
	ind := strings.Repeat("  ", indent)
	switch x := n.(type) {
	case *TextNode:
		b.WriteString(ind)
		b.WriteString(x.Text)
		b.WriteByte('\n')
	case *ExprNode:
		b.WriteString(ind)
		b.WriteByte('{')
		b.WriteString(FormatExpr(x.Expr))
		b.WriteString("}\n")
	case *StyleBlock:
		writeFmtStyle(b, x.RawCSS, indent)
	case *ElemNode:
		b.WriteString(ind)
		b.WriteByte('<')
		b.WriteString(x.Tag)
		for _, a := range x.Attrs {
			b.WriteByte(' ')
			if a.IsEvent {
				b.WriteByte('@')
			}
			b.WriteString(a.Name)
			for _, m := range a.Modifiers {
				b.WriteByte('.')
				b.WriteString(m)
			}
			if a.IsBool {
				continue
			}
			b.WriteByte('=')
			if a.IsExpr {
				b.WriteByte('{')
				b.WriteString(FormatExpr(a.ExprVal))
				b.WriteByte('}')
			} else {
				b.WriteString(quoteStr(a.StrVal))
			}
		}
		if x.SelfClosing || (len(x.Children) == 0 && (IsComponentTag(x.Tag) || isHTMLVoidTag(strings.ToLower(x.Tag)))) {
			b.WriteString(" />\n")
			return
		}
		b.WriteByte('>')
		// Inline compact text/expr-only children (e.g. `<p>Member: {user}</p>`).
		if allInlineContent(x.Children) && len(x.Children) > 0 {
			for _, ch := range x.Children {
				switch c := ch.(type) {
				case *TextNode:
					b.WriteString(c.Text)
				case *ExprNode:
					b.WriteByte('{')
					b.WriteString(FormatExpr(c.Expr))
					b.WriteByte('}')
				}
			}
			b.WriteString("</")
			b.WriteString(x.Tag)
			b.WriteString(">\n")
			return
		}
		if len(x.Children) == 0 {
			b.WriteString("</")
			b.WriteString(x.Tag)
			b.WriteString(">\n")
			return
		}
		b.WriteByte('\n')
		for _, ch := range x.Children {
			writeFmtNode(b, ch, indent+1)
		}
		b.WriteString(ind)
		b.WriteString("</")
		b.WriteString(x.Tag)
		b.WriteString(">\n")
	case *IfNode:
		for i, br := range x.Branches {
			if i == 0 {
				b.WriteString(ind)
				b.WriteString("@if (")
			} else {
				b.WriteString(" @else if (")
			}
			b.WriteString(FormatExpr(br.Cond))
			b.WriteString(") {\n")
			for _, ch := range br.Body {
				writeFmtNode(b, ch, indent+1)
			}
			b.WriteString(ind)
			b.WriteByte('}')
		}
		if len(x.Else) > 0 {
			b.WriteString(" @else {\n")
			for _, ch := range x.Else {
				writeFmtNode(b, ch, indent+1)
			}
			b.WriteString(ind)
			b.WriteByte('}')
		}
		b.WriteByte('\n')
	case *ForNode:
		b.WriteString(ind)
		b.WriteString("@for (")
		b.WriteString(x.ItemVar)
		if x.IndexVar != "" {
			b.WriteString(", ")
			b.WriteString(x.IndexVar)
		}
		b.WriteString(" in ")
		b.WriteString(FormatExpr(x.Iter))
		b.WriteByte(')')
		if x.Key != nil {
			b.WriteString(" key={")
			b.WriteString(FormatExpr(x.Key))
			b.WriteByte('}')
		}
		b.WriteString(" {\n")
		for _, ch := range x.Body {
			writeFmtNode(b, ch, indent+1)
		}
		b.WriteString(ind)
		b.WriteString("}\n")
	case *MatchNode:
		b.WriteString(ind)
		b.WriteString("@match (")
		b.WriteString(FormatExpr(x.Expr))
		b.WriteString(") {\n")
		armInd := strings.Repeat("  ", indent+1)
		for _, arm := range x.Arms {
			b.WriteString(armInd)
			if arm.Wildcard {
				b.WriteByte('_')
			} else if arm.Literal != nil {
				b.WriteString(FormatExpr(arm.Literal))
			} else {
				b.WriteString(arm.Variant)
				if len(arm.BindVars) > 0 {
					b.WriteByte('(')
					b.WriteString(strings.Join(arm.BindVars, ", "))
					b.WriteByte(')')
				}
			}
			b.WriteString(" => {\n")
			for _, ch := range arm.Body {
				writeFmtNode(b, ch, indent+2)
			}
			b.WriteString(armInd)
			b.WriteString("}\n")
		}
		b.WriteString(ind)
		b.WriteString("}\n")
	}
}

func allInlineContent(nodes []Node) bool {
	for _, n := range nodes {
		switch n.(type) {
		case *TextNode, *ExprNode:
		default:
			return false
		}
	}
	return true
}

func quoteStr(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}
