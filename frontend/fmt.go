package frontend

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Format parses Kuda source and emits canonical, zero-configuration formatted
// Kuda source (`kuda fmt`). Formatting is strictly deterministic and idempotent:
// Format(Format(src)) == Format(src).
func Format(src []byte) ([]byte, error) {
	file, _, err := Parse("<fmt>", src)
	if err != nil {
		return nil, err
	}
	return FormatFile(file), nil
}

// FormatFile formats a parsed file, using its original positions for comments.
func FormatFile(file *File) []byte {
	f := &formatter{file: file}
	f.formatFile()
	return []byte(f.b.String())
}

type formatter struct {
	file       *File
	b          strings.Builder
	indent     int
	commentIdx int
}

func (f *formatter) writeIndent() {
	for i := 0; i < f.indent; i++ {
		f.b.WriteString("    ")
	}
}

func (f *formatter) emitCommentsBefore(offset uint32) {
	if f.file == nil {
		return
	}
	for f.commentIdx < len(f.file.Comments) {
		cm := f.file.Comments[f.commentIdx]
		if cm.Pos.StartByte >= offset {
			break
		}
		f.writeIndent()
		f.b.WriteString(strings.TrimRight(cm.Text, " \t"))
		f.b.WriteByte('\n')
		f.commentIdx++
	}
}

// Canonicalize inline member docs as leading docs. A comma or semicolon
// separating the member from its comment belongs to the enclosing list.
func (f *formatter) memberComments(pos ir.Pos) {
	f.emitCommentsBefore(pos.EndByte)
	if f.commentIdx < len(f.file.Comments) {
		c := f.file.Comments[f.commentIdx]
		if c.Pos.Line == pos.EndLine && len(strings.Trim(string(f.file.Src[pos.EndByte:c.Pos.StartByte]), " ,;\t")) == 0 {
			f.emitCommentsBefore(c.Pos.EndByte)
		}
	}
}

func (f *formatter) formatFile() {
	if strings.HasPrefix(string(f.file.Src), "#!") {
		line, _, _ := strings.Cut(string(f.file.Src), "\n")
		f.b.WriteString(line + "\n")
	}
	if f.file.Package != "" && f.file.PkgPos.Line > 0 {
		f.emitCommentsBefore(f.file.PkgPos.StartByte)
		fmt.Fprintf(&f.b, "pkg %s\n", f.file.Package)
		if len(f.file.Decls) > 0 {
			f.b.WriteByte('\n')
		}
	}

	prevWasImport := false
	for i, d := range f.file.Decls {
		_, isImp := d.(*ImportDecl)
		if i > 0 {
			if !(prevWasImport && isImp) {
				f.b.WriteByte('\n')
			}
		}
		f.emitCommentsBefore(d.DeclPos().StartByte)
		f.formatDecl(d)
		prevWasImport = isImp
	}

	// Flush any trailing file comments.
	if f.commentIdx < len(f.file.Comments) {
		if f.b.Len() > 0 {
			f.b.WriteByte('\n')
		}
		f.emitCommentsBefore(^uint32(0))
	}
}

func (f *formatter) formatAttrs(attrs []Attr) {
	for _, a := range attrs {
		f.writeIndent()
		f.b.WriteByte('@')
		f.b.WriteString(a.Name)
		if len(a.Args) > 0 {
			f.b.WriteByte('(')
			for i, arg := range a.Args {
				if i > 0 {
					f.b.WriteString(", ")
				}
				if arg.Key != "" {
					fmt.Fprintf(&f.b, "%s %s %s", arg.Key, arg.Op, formatAttrVal(arg))
				} else {
					f.b.WriteString(formatAttrVal(arg))
				}
			}
			f.b.WriteByte(')')
		}
		f.b.WriteByte('\n')
	}
}

func formatTypeParams(names []string, specs []TypeParam) string {
	if len(specs) > 0 {
		parts := make([]string, len(specs))
		for i, sp := range specs {
			parts[i] = sp.String()
		}
		return "<" + strings.Join(parts, ", ") + ">"
	}
	if len(names) > 0 {
		return "<" + strings.Join(names, ", ") + ">"
	}
	return ""
}

func formatAttrVal(arg AttrArg) string {
	if arg.IsStr {
		return fmt.Sprintf("%q", arg.Value)
	}
	return arg.Value
}

func (f *formatter) formatDecl(d Decl) {
	switch x := d.(type) {
	case *ImportDecl:
		if x.IsStr {
			fmt.Fprintf(&f.b, "import %q", x.Path)
		} else if len(x.Items) > 0 {
			fmt.Fprintf(&f.b, "import %s.{%s}", strings.ReplaceAll(x.Path, "::", "."), strings.Join(x.Items, ", "))
		} else {
			fmt.Fprintf(&f.b, "import %s", strings.ReplaceAll(x.Path, "::", "."))
		}
		if x.Alias != "" {
			fmt.Fprintf(&f.b, " as %s", x.Alias)
		}
		f.b.WriteByte('\n')

	case *ConstDecl:
		f.formatAttrs(x.Attrs)
		if x.TypeRef != nil {
			fmt.Fprintf(&f.b, "const %s: %s = %s\n", x.Name, x.TypeRef.String(), formatExpr(x.Value))
		} else {
			fmt.Fprintf(&f.b, "const %s = %s\n", x.Name, formatExpr(x.Value))
		}

	case *GlobalDecl:
		f.formatAttrs(x.Attrs)
		if x.Value != nil {
			fmt.Fprintf(&f.b, "var %s: %s = %s\n", x.Name, x.TypeRef.String(), formatExpr(x.Value))
		} else {
			fmt.Fprintf(&f.b, "var %s: %s\n", x.Name, x.TypeRef.String())
		}

	case *TypeAliasDecl:
		f.formatAttrs(x.Attrs)
		tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
		fmt.Fprintf(&f.b, "type %s%s = %s\n", x.Name, tp, x.TypeRef.String())

	case *CapDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "cap %s", x.Name)
		if x.MountPath != "" {
			fmt.Fprintf(&f.b, " at %q", x.MountPath)
		}
		f.b.WriteString(" {\n")
		f.indent++
		for _, e := range x.Entries {
			f.memberComments(e.Pos)
			f.writeIndent()
			fmt.Fprintf(&f.b, "%s %q: %s %s,\n", e.Kind, e.Name, e.Mode, e.TypeRef.String())
		}
		f.emitCommentsBefore(x.EndPos.StartByte)
		f.indent--
		f.b.WriteString("}\n")

	case *CapabilityDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "capability %s {\n", x.Name)
		f.indent++
		for i, m := range x.Methods {
			f.memberComments(m.Pos)
			f.writeIndent()
			var ps []string
			for _, p := range m.Params {
				ps = append(ps, p.Name+": "+p.TypeRef.String())
			}
			semi := ";"
			if i == len(x.Methods)-1 {
				semi = ""
			}
			fmt.Fprintf(&f.b, "%s(%s) -> %s%s\n", m.Name, strings.Join(ps, ", "), m.Ret.String(), semi)
		}
		f.emitCommentsBefore(x.EndPos.StartByte)
		f.indent--
		f.b.WriteString("}\n")

	case *StructDecl:
		f.formatAttrs(x.Attrs)
		if x.IsLinear {
			f.b.WriteString("linear ")
		}
		tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
		fmt.Fprintf(&f.b, "struct %s%s {\n", x.Name, tp)
		f.indent++
		for _, fld := range x.Fields {
			f.memberComments(fld.Pos)
			f.formatAttrs(fld.Attrs)
			f.writeIndent()
			fmt.Fprintf(&f.b, "%s: %s", fld.Name, fld.TypeRef.String())
			if fld.Default != nil {
				fmt.Fprintf(&f.b, " = %s", formatExpr(fld.Default))
			}
			f.b.WriteString(",\n")
		}
		f.emitCommentsBefore(x.EndPos.StartByte)
		f.indent--
		f.b.WriteString("}\n")

	case *EnumDecl:
		f.formatAttrs(x.Attrs)
		if x.IsLinear {
			f.b.WriteString("linear ")
		}
		tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
		fmt.Fprintf(&f.b, "enum %s%s", x.Name, tp)
		if x.Repr != "" {
			fmt.Fprintf(&f.b, " : %s", x.Repr)
		}
		f.b.WriteString(" {\n")
		f.indent++
		for _, v := range x.Variants {
			f.memberComments(v.Pos)
			f.formatAttrs(v.Attrs)
			f.writeIndent()
			f.b.WriteString(v.Name)
			if len(v.TupleTypes) > 0 {
				parts := make([]string, len(v.TupleTypes))
				for i, t := range v.TupleTypes {
					parts[i] = t.String()
				}
				fmt.Fprintf(&f.b, "(%s)", strings.Join(parts, ", "))
			} else if len(v.RecordFields) > 0 {
				f.b.WriteString(" { ")
				for i, rf := range v.RecordFields {
					if i > 0 {
						f.b.WriteString(", ")
					}
					fmt.Fprintf(&f.b, "%s: %s", rf.Name, rf.TypeRef.String())
				}
				f.b.WriteString(" }")
			} else if v.Discriminant != nil {
				fmt.Fprintf(&f.b, " = %s", formatExpr(v.Discriminant))
			}
			f.b.WriteString(",\n")
		}
		f.emitCommentsBefore(x.EndPos.StartByte)
		f.indent--
		f.b.WriteString("}\n")

	case *TraitDecl:
		f.formatAttrs(x.Attrs)
		tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
		fmt.Fprintf(&f.b, "trait %s%s", x.Name, tp)
		if len(x.Bounds) > 0 {
			fmt.Fprintf(&f.b, ": %s", strings.Join(x.Bounds, " + "))
		}
		f.b.WriteString(" {\n")
		f.indent++
		for _, m := range x.Methods {
			f.emitCommentsBefore(m.Pos.StartByte)
			f.formatFnDecl(m)
		}
		f.emitCommentsBefore(x.EndPos.StartByte)
		f.indent--
		f.b.WriteString("}\n")

	case *ImplDecl:
		f.formatAttrs(x.Attrs)
		tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
		if x.Trait != nil {
			fmt.Fprintf(&f.b, "impl%s %s for %s {\n", tp, x.Trait.String(), x.Target.String())
		} else {
			fmt.Fprintf(&f.b, "impl%s %s {\n", tp, x.Target.String())
		}
		f.indent++
		for _, m := range x.Methods {
			f.emitCommentsBefore(m.Pos.StartByte)
			f.formatFnDecl(m)
		}
		f.emitCommentsBefore(x.EndPos.StartByte)
		f.indent--
		f.b.WriteString("}\n")

	case *ExternDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "extern %q func %s(%s)", x.ABI, x.Name, formatParams(x.Params))
		if x.RetType != nil {
			fmt.Fprintf(&f.b, " -> %s", x.RetType.String())
		}
		if len(x.Uses) > 0 {
			fmt.Fprintf(&f.b, " uses %s", formatUses(x.Uses))
		}
		f.b.WriteByte('\n')

	case *FnDecl:
		f.formatFnDecl(x)

	case *SuiteDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "%s %q", x.Tier, x.Name)
		if len(x.Uses) > 0 {
			fmt.Fprintf(&f.b, " uses %s", formatUses(x.Uses))
		}
		f.formatSuite(x.Hooks, x.Scenarios, x.Stmts, x.Tail, x.EndPos.StartByte)

	case *TableDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "table %q [", x.Name)
		for i, row := range x.Rows {
			if i > 0 {
				f.b.WriteString(", ")
			}
			f.formatRow(row.Fields)
		}
		fmt.Fprintf(&f.b, "] |%s| ", x.RowParam)
		f.formatBlock(x.Body)
		f.b.WriteByte('\n')

	case *PropertyDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "property %q(%s)", x.Name, formatParams(x.Params))
		if len(x.Uses) > 0 {
			fmt.Fprintf(&f.b, " uses %s", formatUses(x.Uses))
		}
		f.b.WriteByte(' ')
		f.formatBlock(x.Body)
		f.b.WriteByte('\n')

	case *VerifyDecl:
		f.formatAttrs(x.Attrs)
		kw := "verify"
		if x.IsTest {
			kw = "test"
		}
		fmt.Fprintf(&f.b, "%s %q", kw, x.Name)
		if len(x.Params) > 0 {
			fmt.Fprintf(&f.b, "(%s)", formatParams(x.Params))
		}
		if len(x.Uses) > 0 {
			fmt.Fprintf(&f.b, " uses %s", formatUses(x.Uses))
		}
		f.b.WriteByte(' ')
		f.formatBlock(x.Body)
		f.b.WriteByte('\n')
	}
}

func (f *formatter) formatRow(fields []FieldInit) {
	f.b.WriteString("{ ")
	for i, fld := range fields {
		if i > 0 {
			f.b.WriteString(", ")
		}
		fmt.Fprintf(&f.b, "%s: %s", fld.Name, formatExpr(fld.Value))
	}
	f.b.WriteString(" }")
}

// Hooks, scenarios and statements share a source order in a suite.
func (f *formatter) formatSuite(hooks []*HookDecl, scenarios []*ScenarioDecl, stmts []Stmt, tail Expr, end uint32) {
	type member struct {
		offset uint32
		write  func()
	}
	var members []member
	for _, hook := range hooks {
		members = append(members, member{hook.Pos.StartByte, func() {
			f.writeIndent()
			fmt.Fprintf(&f.b, "%s %s ", hook.Timing, hook.Scope)
			f.formatBlock(hook.Body)
			f.b.WriteByte('\n')
		}})
	}
	for _, sc := range scenarios {
		members = append(members, member{sc.Pos.StartByte, func() {
			f.formatAttrs(sc.Attrs)
			f.writeIndent()
			fmt.Fprintf(&f.b, "%s %q", sc.Kind, sc.Name)
			f.formatSuite(sc.Hooks, sc.Scenarios, sc.Stmts, sc.Tail, sc.EndPos.StartByte)
		}})
	}
	for _, st := range stmts {
		members = append(members, member{st.StmtPos().StartByte, func() { f.formatStmt(st) }})
	}
	sort.SliceStable(members, func(i, j int) bool { return members[i].offset < members[j].offset })
	f.b.WriteString(" {\n")
	f.indent++
	for _, m := range members {
		f.emitCommentsBefore(m.offset)
		m.write()
	}
	if tail != nil {
		f.emitCommentsBefore(tail.ExprPos().StartByte)
		f.writeIndent()
		fmt.Fprintln(&f.b, formatExpr(tail))
	}
	f.emitCommentsBefore(end)
	f.indent--
	f.writeIndent()
	f.b.WriteString("}\n")
}

func (f *formatter) formatFnDecl(x *FnDecl) {
	f.formatAttrs(x.Attrs)
	f.writeIndent()
	tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
	if x.BenchName != "" {
		fmt.Fprintf(&f.b, "bench %q", x.BenchName)
		if len(x.Params) > 0 {
			fmt.Fprintf(&f.b, " (%s)", formatParams(x.Params))
		}
	} else if x.Receiver != nil {
		fmt.Fprintf(&f.b, "func (%s) %s%s(%s)", formatParams([]ParamDecl{*x.Receiver}), x.Name, tp, formatParams(x.Params))
	} else {
		fmt.Fprintf(&f.b, "func %s%s(%s)", x.Name, tp, formatParams(x.Params))
	}
	if x.Fallible {
		f.b.WriteString(" !")
	} else if x.RetType != nil {
		fmt.Fprintf(&f.b, " -> %s", x.RetType.String())
	}
	if len(x.Uses) > 0 {
		fmt.Fprintf(&f.b, " uses %s", formatUses(x.Uses))
	}
	if x.Body == nil {
		f.b.WriteByte('\n')
	} else {
		f.b.WriteByte(' ')
		f.formatBlock(x.Body)
		f.b.WriteByte('\n')
	}
}

func formatParams(params []ParamDecl) string {
	parts := make([]string, len(params))
	for i, p := range params {
		if p.Mutable {
			parts[i] = fmt.Sprintf("mut %s: %s", p.Name, p.TypeRef.String())
		} else {
			parts[i] = fmt.Sprintf("%s: %s", p.Name, p.TypeRef.String())
		}
	}
	return strings.Join(parts, ", ")
}

func formatUses(uses []UsesDecl) string {
	parts := make([]string, len(uses))
	for i, u := range uses {
		if u.Mode != "" {
			parts[i] = u.Path + ":" + u.Mode
		} else {
			parts[i] = u.Path
		}
	}
	return strings.Join(parts, ", ")
}

func (f *formatter) formatBlock(b *Block) {
	hasComment := b != nil && f.file != nil && f.commentIdx < len(f.file.Comments) && f.file.Comments[f.commentIdx].Pos.StartByte < b.Pos.EndByte
	if b == nil || (len(b.Stmts) == 0 && b.Tail == nil && !hasComment) {
		f.b.WriteString("{}")
		return
	}
	f.b.WriteString("{\n")
	f.indent++
	for _, st := range b.Stmts {
		f.emitCommentsBefore(st.StmtPos().StartByte)
		f.formatStmt(st)
	}
	if b.Tail != nil {
		f.emitCommentsBefore(b.Tail.ExprPos().StartByte)
		f.writeIndent()
		f.b.WriteString(formatExpr(b.Tail))
		f.b.WriteByte('\n')
	}
	f.emitCommentsBefore(b.Pos.EndByte)
	f.indent--
	f.writeIndent()
	f.b.WriteByte('}')
}

func (f *formatter) formatStmt(st Stmt) {
	f.writeIndent()
	switch s := st.(type) {
	case *AssertStmt:
		if s.Negated {
			f.b.WriteString("reject ")
		} else {
			f.b.WriteString("expect ")
		}
		f.b.WriteString(formatExpr(s.Expr))
		if s.Matcher != nil {
			f.b.WriteString(" matches " + formatExpr(s.Matcher))
		} else if len(s.Pattern) != 0 {
			f.b.WriteString(" matches ")
			f.formatRow(s.Pattern)
		}
		f.b.WriteByte('\n')
	case *LetStmt:
		if s.IsVar || s.Mutable {
			f.b.WriteString("var ")
		} else {
			f.b.WriteString("let ")
		}
		if s.Pattern != nil {
			fmt.Fprintf(&f.b, "(%s) = %s\n", strings.Join(s.Pattern.Names, ", "), formatExpr(s.Value))
			return
		}
		f.b.WriteString(s.Name)
		if s.TypeRef != nil {
			fmt.Fprintf(&f.b, ": %s", s.TypeRef.String())
		}
		if s.Value != nil {
			fmt.Fprintf(&f.b, " = %s\n", formatExpr(s.Value))
		} else {
			f.b.WriteByte('\n')
		}
	case *AssignStmt:
		fmt.Fprintf(&f.b, "%s %s %s\n", formatExpr(s.Target), s.Op, formatExpr(s.Value))
	case *ReturnStmt:
		if s.Value != nil {
			fmt.Fprintf(&f.b, "return %s\n", formatExpr(s.Value))
		} else {
			f.b.WriteString("return\n")
		}
	case *FailStmt:
		fmt.Fprintf(&f.b, "fail %s\n", formatExpr(s.Value))
	case *DeferStmt:
		if s.ErrOnly {
			f.b.WriteString("err")
		}
		if s.Body != nil {
			f.b.WriteString("defer ")
			f.formatBlock(s.Body)
			f.b.WriteByte('\n')
		} else {
			fmt.Fprintf(&f.b, "defer %s\n", formatExpr(s.Expr))
		}
	case *ArenaStmt:
		fmt.Fprintf(&f.b, "arena %s(%s) ", s.Name, formatExpr(s.Capacity))
		f.formatBlock(s.Body)
		f.b.WriteByte('\n')
	case *RforkStmt:
		fmt.Fprintf(&f.b, "rfork(%s) ", formatExpr(s.Flags))
		f.formatBlock(s.Body)
		f.b.WriteByte('\n')
	case *MountStmt:
		kw := "mount"
		if s.IsBind {
			kw = "bind"
		}
		if s.Flags != nil {
			fmt.Fprintf(&f.b, "%s(%s, %s, %s)\n", kw, formatExpr(s.Source), formatExpr(s.Target), formatExpr(s.Flags))
		} else {
			fmt.Fprintf(&f.b, "%s(%s, %s)\n", kw, formatExpr(s.Source), formatExpr(s.Target))
		}
	case *WhileStmt:
		fmt.Fprintf(&f.b, "while %s ", formatExpr(s.Cond))
		f.formatBlock(s.Body)
		f.b.WriteByte('\n')
	case *ForStmt:
		if s.IsPar {
			f.b.WriteString("par ")
		}
		if s.IsRange {
			op := ".."
			if s.Inclusive {
				op = "..="
			}
			fmt.Fprintf(&f.b, "for %s in %s%s%s ", s.Item, formatExpr(s.Start), op, formatExpr(s.End))
		} else if s.Pattern != nil {
			fmt.Fprintf(&f.b, "for (%s) in %s ", strings.Join(s.Pattern.Names, ", "), formatExpr(s.Iter))
		} else if s.Index != "" {
			fmt.Fprintf(&f.b, "for %s, %s in %s ", s.Index, s.Item, formatExpr(s.Iter))
		} else {
			fmt.Fprintf(&f.b, "for %s in %s ", s.Item, formatExpr(s.Iter))
		}
		f.formatBlock(s.Body)
		f.b.WriteByte('\n')
	case *GuardStmt:
		fmt.Fprintf(&f.b, "guard %s else ", formatExpr(s.Cond))
		f.formatBlock(s.Else)
		f.b.WriteByte('\n')
	case *BreakStmt:
		f.b.WriteString("break\n")
	case *ContinueStmt:
		f.b.WriteString("continue\n")
	case *SendStmt:
		fmt.Fprintf(&f.b, "%s <- %s\n", formatExpr(s.Channel), formatExpr(s.Value))
	case *AltStmt:
		f.b.WriteString("alt {\n")
		f.indent++
		for _, arm := range s.Arms {
			f.writeIndent()
			if arm.IsRecv {
				fmt.Fprintf(&f.b, "%s := <-%s => ", arm.Binding, formatExpr(arm.Channel))
			} else if arm.IsSend {
				fmt.Fprintf(&f.b, "%s <- %s => ", formatExpr(arm.Channel), formatExpr(arm.Value))
			} else if arm.IsTimeout {
				fmt.Fprintf(&f.b, "timeout(%s) => ", formatExpr(arm.TimeoutDur))
			} else {
				f.b.WriteString("_ => ")
			}
			f.formatBlock(arm.Body)
			f.b.WriteByte('\n')
		}
		f.indent--
		f.writeIndent()
		f.b.WriteString("}\n")
	case *IfExpr:
		f.formatIf(s)
		f.b.WriteByte('\n')
	case *MatchExpr:
		f.formatMatch(s)
		f.b.WriteByte('\n')
	case *ParExpr:
		f.b.WriteString("par ")
		f.formatBlock(s.Body)
		f.b.WriteByte('\n')
	case *Block:
		f.formatBlock(s)
		f.b.WriteByte('\n')
	case *ExprStmt:
		fmt.Fprintf(&f.b, "%s\n", formatExpr(s.Expr))
	}
}

func (f *formatter) formatIf(ie *IfExpr) {
	fmt.Fprintf(&f.b, "if %s ", formatExpr(ie.Cond))
	f.formatBlock(ie.Then)
	if ie.Else != nil {
		f.b.WriteString(" else ")
		switch el := ie.Else.(type) {
		case *Block:
			f.formatBlock(el)
		case *IfExpr:
			f.formatIf(el)
		}
	}
}

func (f *formatter) formatMatch(me *MatchExpr) {
	fmt.Fprintf(&f.b, "match %s {\n", formatExpr(me.Scrutinee))
	f.indent++
	for _, arm := range me.Arms {
		f.writeIndent()
		f.b.WriteString(formatPattern(arm.Pattern))
		if arm.Guard != nil {
			fmt.Fprintf(&f.b, " if %s", formatExpr(arm.Guard))
		}
		f.b.WriteString(" => ")
		if arm.Block != nil {
			f.formatBlock(arm.Block)
			f.b.WriteString(",\n")
		} else {
			fmt.Fprintf(&f.b, "%s,\n", formatExpr(arm.Expr))
		}
	}
	f.indent--
	f.writeIndent()
	f.b.WriteByte('}')
}

func formatPattern(p MatchPattern) string {
	switch p.Kind {
	case "wildcard":
		return "_"
	case "ident":
		return p.Ident
	case "lit":
		return formatExpr(p.Lit)
	case "or":
		parts := make([]string, len(p.Alts))
		for i, a := range p.Alts {
			parts[i] = formatPattern(a)
		}
		return strings.Join(parts, " | ")
	case "variant":
		var s string
		if p.EnumName != "" {
			s = strings.ReplaceAll(p.EnumName, "::", ".") + "." + p.Variant
		} else {
			s = "." + p.Variant
		}
		if len(p.Bindings) > 0 {
			if p.Record {
				s += " { " + strings.Join(p.Bindings, ", ") + " }"
			} else {
				s += "(" + strings.Join(p.Bindings, ", ") + ")"
			}
		}
		return s
	default:
		return "_"
	}
}

func formatExpr(e Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *IdentExpr:
		return x.Name
	case *ScopedIdentExpr:
		return strings.ReplaceAll(x.Scope, "::", ".") + "." + x.Name
	case *DotEnumExpr:
		return "." + x.Variant
	case *IntLitExpr:
		return x.Raw
	case *FloatLitExpr:
		return x.Raw
	case *UnitLitExpr:
		return x.Raw
	case *StringLitExpr:
		if strings.HasPrefix(x.Raw, `"""`) {
			return x.Raw
		}
		if !x.IsBytes && strings.ContainsRune(x.Raw, '\n') {
			return "\"\"\"\n" + x.Raw + "\n\"\"\""
		}
		return x.Raw
	case *BoolLitExpr:
		if x.Val {
			return "true"
		}
		return "false"
	case *NullLitExpr:
		return x.Raw
	case *ParenExpr:
		return "(" + formatExpr(x.Inner) + ")"
	case *TupleExpr:
		parts := make([]string, len(x.Elems))
		for i, e := range x.Elems {
			parts[i] = formatExpr(e)
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case *LambdaExpr:
		params := make([]string, len(x.Params))
		for i, p := range x.Params {
			if p.TypeRef != nil {
				params[i] = p.Name + ": " + p.TypeRef.String()
			} else {
				params[i] = p.Name
			}
		}
		if x.Body != nil {
			var fb formatter
			fb.formatBlock(x.Body)
			return fmt.Sprintf("|%s| %s", strings.Join(params, ", "), fb.b.String())
		}
		return fmt.Sprintf("|%s| %s", strings.Join(params, ", "), formatExpr(x.Expr))
	case *UnaryExpr:
		if x.Op == "&mut" {
			return "&mut " + formatExpr(x.Operand)
		}
		return x.Op + formatExpr(x.Operand)
	case *BinaryExpr:
		return fmt.Sprintf("%s %s %s", formatExpr(x.Left), x.Op, formatExpr(x.Right))
	case *CastExpr:
		return fmt.Sprintf("%s as %s", formatExpr(x.Value), x.TypeRef.String())
	case *CallExpr:
		args := make([]string, len(x.Args))
		for i, a := range x.Args {
			args[i] = formatExpr(a)
		}
		return fmt.Sprintf("%s(%s)", formatExpr(x.Callee), strings.Join(args, ", "))
	case *FieldExpr:
		return formatExpr(x.Target) + "." + x.Field
	case *IndexExpr:
		return fmt.Sprintf("%s[%s]", formatExpr(x.Target), formatExpr(x.Index))
	case *SliceExpr:
		return fmt.Sprintf("%s[%s..%s]", formatExpr(x.Target), formatExpr(x.Start), formatExpr(x.End))
	case *TryExpr:
		return formatExpr(x.Operand) + "?"
	case *RecvExpr:
		return "<-" + formatExpr(x.Channel)
	case *ChanExpr:
		if x.Capacity != nil {
			return fmt.Sprintf("chan<%s>(%s)", x.ElemType.String(), formatExpr(x.Capacity))
		}
		return fmt.Sprintf("chan<%s>()", x.ElemType.String())
	case *StructLitExpr:
		parts := make([]string, len(x.Fields))
		for i, fi := range x.Fields {
			parts[i] = fmt.Sprintf("%s: %s", fi.Name, formatExpr(fi.Value))
		}
		return fmt.Sprintf("%s.{ %s }", x.TypeName, strings.Join(parts, ", "))
	case *ArrayLitExpr:
		parts := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			parts[i] = formatExpr(el)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *IntrinsicExpr:
		switch x.Kind {
		case "sizeof":
			return fmt.Sprintf("@sizeof(%s)", x.TypeRef.String())
		case "offsetof":
			return fmt.Sprintf("@offsetof(%s, %s)", x.TypeName, x.Field)
		case "at":
			return fmt.Sprintf("@at(%s, %s)", x.TypeName, formatExpr(x.Arg))
		case "bytes":
			return fmt.Sprintf("@bytes(%q)", x.StrVal)
		case "mdpp":
			return fmt.Sprintf("@mdpp(%q)", x.StrVal)
		case "mdpp_file":
			return fmt.Sprintf("@mdpp_file(%q)", x.StrVal)
		case "embed_bytes":
			return fmt.Sprintf("@embed_bytes(%q)", x.StrVal)
		case "embed_str":
			return fmt.Sprintf("@embed_str(%q)", x.StrVal)
		}
	case *MatchExpr:
		var tmp formatter
		tmp.formatMatch(x)
		return tmp.b.String()
	case *IfExpr:
		var tmp formatter
		tmp.formatIf(x)
		return tmp.b.String()
	case *ParExpr:
		var tmp formatter
		tmp.b.WriteString("par ")
		tmp.formatBlock(x.Body)
		return tmp.b.String()
	}
	return ""
}
