package frontend

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// CollectFormatFiles expands file, directory, and `/...` targets into a sorted,
// deduplicated list of `.kd` and `.kdm` files, skipping build/cache directories.
func CollectFormatFiles(targets []string) ([]string, bool, error) {
	seen := make(map[string]bool)
	var files []string
	anyDir := false
	for _, raw := range targets {
		p := raw
		if p == "..." || p == "./..." {
			p, anyDir = ".", true
		} else if strings.HasSuffix(p, "/...") {
			p, anyDir = strings.TrimSuffix(p, "/..."), true
		}
		info, err := os.Stat(p)
		if err != nil {
			return nil, false, fmt.Errorf("stat %s: %w", raw, err)
		}
		if !info.IsDir() {
			if c := filepath.Clean(p); !seen[c] {
				seen[c] = true
				files = append(files, c)
			}
			continue
		}
		anyDir = true
		if err := filepath.WalkDir(p, func(cur string, d os.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", ".kuda", "dist", "node_modules", "vendor", ".cache":
					if cur != p {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if ext := strings.ToLower(filepath.Ext(cur)); ext == ".kd" || ext == ".kdm" {
				if c := filepath.Clean(cur); !seen[c] {
					seen[c] = true
					files = append(files, c)
				}
			}
			return nil
		}); err != nil {
			return nil, false, fmt.Errorf("walk %s: %w", raw, err)
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, anyDir, fmt.Errorf("no .kd or .kdm files found")
	}
	return files, anyDir, nil
}

// Format parses Kuda source and emits canonical, zero-configuration formatted
// Kuda source (`kuda fmt`). Formatting is strictly deterministic and idempotent:
// Format(Format(src)) == Format(src).
func Format(src []byte) ([]byte, error) {
	var shebang string
	if bytes.HasPrefix(src, []byte("#!")) {
		end := bytes.IndexByte(src, '\n')
		if end < 0 {
			end = len(src)
		}
		shebang = strings.TrimRight(string(src[:end]), "\r \t")
	}
	file, comments, err := parseForFormat(src)
	if err != nil {
		return nil, err
	}
	f := &formatter{file: file, comments: comments}
	f.formatFile()
	body := f.b.String()
	if shebang != "" {
		if body == "" {
			return []byte(shebang + "\n"), nil
		}
		return []byte(shebang + "\n\n" + body), nil
	}
	return []byte(body), nil
}

type formatter struct {
	file       *File
	comments   []Comment
	b          strings.Builder
	indent     int
	commentIdx int
}

func (f *formatter) writeIndent() {
	for i := 0; i < f.indent; i++ {
		f.b.WriteString("    ")
	}
}

func (f *formatter) emitCommentsBefore(line int) {
	for f.commentIdx < len(f.comments) {
		cm := f.comments[f.commentIdx]
		if line > 0 && cm.Pos.Line >= line {
			break
		}
		f.writeIndent()
		f.b.WriteString(strings.TrimRight(cm.Text, " \t"))
		f.b.WriteByte('\n')
		f.commentIdx++
	}
}

func (f *formatter) emitTrailingComment(line int) {
	if line > 0 && f.commentIdx < len(f.comments) && f.comments[f.commentIdx].Pos.Line == line {
		f.b.WriteByte(' ')
		f.b.WriteString(strings.TrimRight(f.comments[f.commentIdx].Text, " \t"))
		f.commentIdx++
	}
}

func (f *formatter) endLine(line int) {
	f.emitTrailingComment(line)
	f.b.WriteByte('\n')
}

func (f *formatter) formatFile() {
	if f.file.Package != "" && f.file.PkgPos.Line > 0 {
		f.emitCommentsBefore(f.file.PkgPos.Line)
		fmt.Fprintf(&f.b, "pkg %s", f.file.Package)
		f.endLine(f.file.PkgPos.Line)
		if len(f.file.Decls) > 0 {
			f.b.WriteByte('\n')
		}
	}

	for i := 0; i < len(f.file.Decls); i++ {
		d := f.file.Decls[i]
		imp, isImp := d.(*ImportDecl)
		if i > 0 { f.b.WriteByte('\n') }
		if isImp {
			j := i + 1
			for ; j < len(f.file.Decls); j++ {
				if _, ok := f.file.Decls[j].(*ImportDecl); !ok { break }
			}
			if j-i >= 2 {
				f.emitCommentsBefore(imp.DeclPos().Line)
				f.b.WriteString("import (\n")
				f.indent++
				for k := i; k < j; k++ {
					ik := f.file.Decls[k].(*ImportDecl)
					f.emitCommentsBefore(ik.DeclPos().Line)
					f.writeIndent()
					f.formatImportSpec(ik)
					f.endLine(ik.EndPos.Line)
				}
				f.indent--
				f.b.WriteString(")\n")
				i = j - 1
				continue
			}
		}
		f.emitCommentsBefore(d.DeclPos().Line)
		f.formatDecl(d)
	}

	// Flush any trailing file comments.
	if f.commentIdx < len(f.comments) {
		if f.b.Len() > 0 {
			f.b.WriteByte('\n')
		}
		f.emitCommentsBefore(0)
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

func (f *formatter) formatImportSpec(x *ImportDecl) {
	if x.IsStr {
		fmt.Fprintf(&f.b, "%q", x.Path)
	} else if len(x.Items) > 0 {
		fmt.Fprintf(&f.b, "%s.{%s}", strings.ReplaceAll(x.Path, "::", "."), strings.Join(x.Items, ", "))
	} else {
		f.b.WriteString(strings.ReplaceAll(x.Path, "::", "."))
	}
	if x.Alias != "" {
		fmt.Fprintf(&f.b, " as %s", x.Alias)
	}
}

func (f *formatter) formatDecl(d Decl) {
	switch x := d.(type) {
	case *ImportDecl:
		f.b.WriteString("import ")
		f.formatImportSpec(x)
		f.endLine(x.EndPos.Line)

	case *ConstDecl:
		f.formatAttrs(x.Attrs)
		if x.TypeRef != nil {
			fmt.Fprintf(&f.b, "const %s: %s = %s", x.Name, x.TypeRef.String(), formatExpr(x.Value))
		} else {
			fmt.Fprintf(&f.b, "const %s = %s", x.Name, formatExpr(x.Value))
		}
		f.endLine(x.EndPos.Line)

	case *GlobalDecl:
		f.formatAttrs(x.Attrs)
		if x.Value != nil {
			fmt.Fprintf(&f.b, "var %s: %s = %s", x.Name, x.TypeRef.String(), formatExpr(x.Value))
		} else {
			fmt.Fprintf(&f.b, "var %s: %s", x.Name, x.TypeRef.String())
		}
		f.endLine(x.EndPos.Line)

	case *TypeAliasDecl:
		f.formatAttrs(x.Attrs)
		tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
		fmt.Fprintf(&f.b, "type %s%s = %s", x.Name, tp, x.TypeRef.String())
		f.endLine(x.EndPos.Line)

	case *CapDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "cap %s", x.Name)
		if x.MountPath != "" {
			fmt.Fprintf(&f.b, " at %q", x.MountPath)
		}
		f.b.WriteString(" {\n")
		f.indent++
		for _, e := range x.Entries {
			f.emitCommentsBefore(e.Pos.Line)
			f.writeIndent()
			fmt.Fprintf(&f.b, "%s %q: %s %s,", e.Kind, e.Name, e.Mode, e.TypeRef.String())
			f.endLine(e.Pos.Line)
		}
		f.emitCommentsBefore(x.EndPos.Line)
		f.indent--
		f.b.WriteString("}\n")

	case *CapabilityDecl:
		f.formatAttrs(x.Attrs)
		fmt.Fprintf(&f.b, "capability %s {\n", x.Name)
		f.indent++
		for i, m := range x.Methods {
			f.emitCommentsBefore(m.Pos.Line)
			f.writeIndent()
			var ps []string
			for _, p := range m.Params {
				ps = append(ps, p.Name+": "+p.TypeRef.String())
			}
			semi := ";"
			if i == len(x.Methods)-1 {
				semi = ""
			}
			fmt.Fprintf(&f.b, "%s(%s) -> %s%s", m.Name, strings.Join(ps, ", "), m.Ret.String(), semi)
			f.endLine(m.Pos.Line)
		}
		f.emitCommentsBefore(x.EndPos.Line)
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
			f.emitCommentsBefore(fld.Pos.Line)
			f.formatAttrs(fld.Attrs)
			f.writeIndent()
			fmt.Fprintf(&f.b, "%s: %s", fld.Name, fld.TypeRef.String())
			if fld.Default != nil {
				fmt.Fprintf(&f.b, " = %s", formatExpr(fld.Default))
			}
			f.b.WriteByte(',')
			f.endLine(fld.Pos.Line)
		}
		f.emitCommentsBefore(x.EndPos.Line)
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
			f.emitCommentsBefore(v.Pos.Line)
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
			f.b.WriteByte(',')
			f.endLine(v.Pos.Line)
		}
		f.emitCommentsBefore(x.EndPos.Line)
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
			f.emitCommentsBefore(m.Pos.Line)
			f.formatFnDecl(m)
		}
		f.emitCommentsBefore(x.EndPos.Line)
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
			f.emitCommentsBefore(m.Pos.Line)
			f.formatFnDecl(m)
		}
		f.emitCommentsBefore(x.EndPos.Line)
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
	if b == nil || (len(b.Stmts) == 0 && b.Tail == nil) {
		f.b.WriteString("{}")
		return
	}
	f.b.WriteString("{\n")
	f.indent++
	for _, st := range b.Stmts {
		f.emitCommentsBefore(st.StmtPos().Line)
		f.formatStmt(st)
	}
	if b.Tail != nil {
		f.emitCommentsBefore(b.Tail.ExprPos().Line)
		f.writeIndent()
		f.b.WriteString(formatExpr(b.Tail))
		f.endLine(b.Tail.ExprPos().Line)
	}
	if b.Pos.EndLine > 0 {
		f.emitCommentsBefore(b.Pos.EndLine)
	}
	f.indent--
	f.writeIndent()
	f.b.WriteByte('}')
}

func (f *formatter) formatStmt(st Stmt) {
	f.writeIndent()
	line := st.StmtPos().Line
	switch s := st.(type) {
	case *LetStmt:
		if s.IsVar || s.Mutable {
			f.b.WriteString("var ")
		} else {
			f.b.WriteString("let ")
		}
		if s.Pattern != nil {
			fmt.Fprintf(&f.b, "(%s) = %s", strings.Join(s.Pattern.Names, ", "), formatExpr(s.Value))
			f.endLine(line)
			return
		}
		f.b.WriteString(s.Name)
		if s.TypeRef != nil {
			fmt.Fprintf(&f.b, ": %s", s.TypeRef.String())
		}
		if s.Value != nil {
			fmt.Fprintf(&f.b, " = %s", formatExpr(s.Value))
		}
		f.endLine(line)
	case *AssignStmt:
		fmt.Fprintf(&f.b, "%s %s %s", formatExpr(s.Target), s.Op, formatExpr(s.Value))
		f.endLine(line)
	case *ReturnStmt:
		if s.Value != nil {
			fmt.Fprintf(&f.b, "return %s", formatExpr(s.Value))
		} else {
			f.b.WriteString("return")
		}
		f.endLine(line)
	case *FailStmt:
		fmt.Fprintf(&f.b, "fail %s", formatExpr(s.Value))
		f.endLine(line)
	case *DeferStmt:
		if s.ErrOnly {
			f.b.WriteString("err")
		}
		if s.Body != nil {
			f.b.WriteString("defer ")
			f.formatBlock(s.Body)
			f.endLine(s.Body.Pos.EndLine)
		} else {
			fmt.Fprintf(&f.b, "defer %s", formatExpr(s.Expr))
			f.endLine(line)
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
			fmt.Fprintf(&f.b, "%s(%s, %s, %s)", kw, formatExpr(s.Source), formatExpr(s.Target), formatExpr(s.Flags))
		} else {
			fmt.Fprintf(&f.b, "%s(%s, %s)", kw, formatExpr(s.Source), formatExpr(s.Target))
		}
		f.endLine(line)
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
		f.endLine(s.Else.Pos.EndLine)
	case *BreakStmt:
		f.b.WriteString("break")
		f.endLine(line)
	case *ContinueStmt:
		f.b.WriteString("continue")
		f.endLine(line)
	case *SendStmt:
		fmt.Fprintf(&f.b, "%s <- %s", formatExpr(s.Channel), formatExpr(s.Value))
		f.endLine(line)
	case *AltStmt:
		f.b.WriteString("alt {\n")
		f.indent++
		for _, arm := range s.Arms {
			f.emitCommentsBefore(arm.Pos.Line)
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
			f.endLine(arm.Pos.Line)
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
		fmt.Fprintf(&f.b, "%s", formatExpr(s.Expr))
		f.endLine(line)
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
		f.emitCommentsBefore(arm.Pos.Line)
		f.writeIndent()
		f.b.WriteString(formatPattern(arm.Pattern))
		if arm.Guard != nil {
			fmt.Fprintf(&f.b, " if %s", formatExpr(arm.Guard))
		}
		f.b.WriteString(" => ")
		if arm.Block != nil {
			f.formatBlock(arm.Block)
			f.b.WriteByte(',')
			f.endLine(arm.Pos.Line)
		} else {
			fmt.Fprintf(&f.b, "%s,", formatExpr(arm.Expr))
			f.endLine(arm.Pos.Line)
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
