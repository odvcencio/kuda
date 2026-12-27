package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/mdppdoc"
)

type docItem struct {
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	Pub       bool     `json:"pub,omitempty"`
	Line      int      `json:"line"`
	Signature string   `json:"signature"`
	Doc       string   `json:"doc,omitempty"`
	Attrs     []string `json:"attrs,omitempty"`
	Uses      []string `json:"uses,omitempty"`
	Fields    []string `json:"fields,omitempty"`
}

type docFile struct {
	File    string    `json:"file"`
	Package string    `json:"package"`
	Items   []docItem `json:"items"`
}

func cmdDoc(args []string) error {
	fs := flag.NewFlagSet("doc", flag.ContinueOnError)
	format := fs.String("format", "md", "output format: md, mdpp, html, or json")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	target := "."
	if len(pos) > 0 {
		target = pos[0]
	}
	files, err := collectLCFiles(target)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no .kd files found in %s", target)
	}

	var docs []docFile
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		astFile, _, err := frontend.Parse(f, src)
		if err != nil {
			return err
		}
		df := docFile{
			File:    f,
			Package: astFile.Package,
		}
		for _, d := range astFile.Decls {
			if _, isImp := d.(*frontend.ImportDecl); isImp {
				continue
			}
			item, ok := extractDocItem(astFile, d)
			if ok {
				df.Items = append(df.Items, item)
			}
		}
		docs = append(docs, df)
	}

	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "json":
		raw, err := json.MarshalIndent(docs, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	case "md", "markdown":
		fmt.Print(renderDocsMarkdown(docs))
		return nil
	case "mdpp":
		md := renderDocsMDPP(docs)
		formatted, ferr := mdppdoc.Format([]byte(md))
		if ferr != nil {
			return ferr
		}
		_, err = os.Stdout.Write(formatted)
		return err
	case "html":
		md := renderDocsMDPP(docs)
		rendered, rerr := mdppdoc.Render([]byte(md), frontend.MDPPRenderOptions{
			HeadingIDs:    true,
			HighlightCode: true,
		})
		if rerr != nil {
			return rerr
		}
		fmt.Print(rendered)
		return nil
	default:
		return fmt.Errorf("unknown --format=%q (expected md, mdpp, html, or json)", *format)
	}
}

func leadingDocComment(file *frontend.File, declLine int) string {
	if declLine <= 1 || len(file.Comments) == 0 {
		return ""
	}
	var rev []string
	expectLine := declLine - 1
	for i := len(file.Comments) - 1; i >= 0; i-- {
		c := file.Comments[i]
		if c.Pos.Line > expectLine {
			continue
		}
		if c.Pos.Line == expectLine {
			txt := strings.TrimSpace(c.Text)
			txt = strings.TrimPrefix(txt, "///")
			txt = strings.TrimPrefix(txt, "//")
			txt = strings.TrimPrefix(txt, "/*")
			txt = strings.TrimSuffix(txt, "*/")
			rev = append(rev, strings.TrimSpace(txt))
			expectLine--
		} else {
			break
		}
	}
	if len(rev) == 0 {
		return ""
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return strings.Join(rev, " ")
}

func formatAttrsBrief(attrs []frontend.Attr) []string {
	if len(attrs) == 0 {
		return nil
	}
	out := make([]string, 0, len(attrs))
	for _, a := range attrs {
		if len(a.Args) == 0 {
			out = append(out, "@"+a.Name)
			continue
		}
		var parts []string
		for _, arg := range a.Args {
			if arg.Key != "" {
				parts = append(parts, arg.Key+arg.Op+arg.Value)
			} else {
				parts = append(parts, arg.Value)
			}
		}
		out = append(out, "@"+a.Name+"("+strings.Join(parts, ", ")+")")
	}
	return out
}

func formatUsesList(uses []frontend.UsesDecl) []string {
	if len(uses) == 0 {
		return nil
	}
	out := make([]string, 0, len(uses))
	for _, u := range uses {
		if u.Mode != "" {
			out = append(out, u.Path+":"+u.Mode)
		} else {
			out = append(out, u.Path)
		}
	}
	return out
}

func extractDocItem(file *frontend.File, d frontend.Decl) (docItem, bool) {
	switch x := d.(type) {
	case *frontend.FnDecl:
		vis := "func"
		if x.Pub {
			vis = "func"
		}
		tp := ""
		if len(x.TypeParams) > 0 {
			tp = "<" + strings.Join(x.TypeParams, ", ") + ">"
		}
		params := make([]string, len(x.Params))
		for i, p := range x.Params {
			m := ""
			if p.Mutable {
				m = "mut "
			}
			params[i] = fmt.Sprintf("%s%s: %s", m, p.Name, p.TypeRef.String())
		}
		ret := ""
		if x.RetType != nil {
			ret = " -> " + x.RetType.String()
		}
		uses := formatUsesList(x.Uses)
		usesStr := ""
		if len(uses) > 0 {
			usesStr = " uses " + strings.Join(uses, ", ")
		}
		return docItem{
			Kind:      "fn",
			Name:      x.Name,
			Pub:       x.Pub,
			Line:      x.Pos.Line,
			Signature: fmt.Sprintf("%s %s%s(%s)%s%s", vis, x.Name, tp, strings.Join(params, ", "), ret, usesStr),
			Doc:       leadingDocComment(file, x.Pos.Line),
			Attrs:     formatAttrsBrief(x.Attrs),
			Uses:      uses,
		}, true

	case *frontend.StructDecl:
		tp := ""
		if len(x.TypeParams) > 0 {
			tp = "<" + strings.Join(x.TypeParams, ", ") + ">"
		}
		fields := make([]string, 0, len(x.Fields))
		for _, f := range x.Fields {
			fields = append(fields, fmt.Sprintf("%s: %s", f.Name, f.TypeRef.String()))
		}
		vis := "struct"
		if x.Pub {
			vis = "struct"
		}
		return docItem{
			Kind:      "struct",
			Name:      x.Name,
			Pub:       x.Pub,
			Line:      x.Pos.Line,
			Signature: fmt.Sprintf("%s %s%s", vis, x.Name, tp),
			Doc:       leadingDocComment(file, x.Pos.Line),
			Attrs:     formatAttrsBrief(x.Attrs),
			Fields:    fields,
		}, true

	case *frontend.EnumDecl:
		tp := ""
		if len(x.TypeParams) > 0 {
			tp = "<" + strings.Join(x.TypeParams, ", ") + ">"
		}
		vars := make([]string, 0, len(x.Variants))
		for _, v := range x.Variants {
			vars = append(vars, v.Name)
		}
		vis := "enum"
		if x.Pub {
			vis = "enum"
		}
		repr := ""
		if x.Repr != "" {
			repr = " : " + x.Repr
		}
		return docItem{
			Kind:      "enum",
			Name:      x.Name,
			Pub:       x.Pub,
			Line:      x.Pos.Line,
			Signature: fmt.Sprintf("%s %s%s%s", vis, x.Name, tp, repr),
			Doc:       leadingDocComment(file, x.Pos.Line),
			Attrs:     formatAttrsBrief(x.Attrs),
			Fields:    vars,
		}, true

	case *frontend.CapDecl:
		entries := make([]string, 0, len(x.Entries))
		for _, e := range x.Entries {
			entries = append(entries, fmt.Sprintf("%s %q: %s %s", e.Kind, e.Name, e.Mode, e.TypeRef.String()))
		}
		vis := "cap"
		if x.Pub {
			vis = "cap"
		}
		at := ""
		if x.MountPath != "" {
			at = fmt.Sprintf(" at %q", x.MountPath)
		}
		return docItem{
			Kind:      "cap",
			Name:      x.Name,
			Pub:       x.Pub,
			Line:      x.Pos.Line,
			Signature: fmt.Sprintf("%s %s%s", vis, x.Name, at),
			Doc:       leadingDocComment(file, x.Pos.Line),
			Attrs:     formatAttrsBrief(x.Attrs),
			Fields:    entries,
		}, true

	case *frontend.ConstDecl:
		vis := "const"
		if x.Pub {
			vis = "const"
		}
		return docItem{
			Kind:      "const",
			Name:      x.Name,
			Pub:       x.Pub,
			Line:      x.Pos.Line,
			Signature: fmt.Sprintf("%s %s: %s", vis, x.Name, x.TypeRef.String()),
			Doc:       leadingDocComment(file, x.Pos.Line),
			Attrs:     formatAttrsBrief(x.Attrs),
		}, true

	case *frontend.VerifyDecl:
		kind := "verify"
		if x.IsTest {
			kind = "test"
		}
		return docItem{
			Kind:      kind,
			Name:      x.Name,
			Line:      x.Pos.Line,
			Signature: fmt.Sprintf("%s %q", kind, x.Name),
			Doc:       leadingDocComment(file, x.Pos.Line),
			Attrs:     formatAttrsBrief(x.Attrs),
			Uses:      formatUsesList(x.Uses),
		}, true

	default:
		return docItem{}, false
	}
}

func renderDocsMarkdown(docs []docFile) string {
	var b strings.Builder
	for _, df := range docs {
		fmt.Fprintf(&b, "# Package `%s` (`%s`)\n\n", df.Package, df.File)
		for _, it := range df.Items {
			fmt.Fprintf(&b, "## `%s` (line %d)\n", it.Signature, it.Line)
			if len(it.Attrs) > 0 {
				fmt.Fprintf(&b, "- Attributes: `%s`\n", strings.Join(it.Attrs, "`, `"))
			}
			if it.Doc != "" {
				fmt.Fprintf(&b, "\n%s\n", it.Doc)
			}
			if len(it.Uses) > 0 {
				fmt.Fprintf(&b, "- Capabilities (`uses`): `%s`\n", strings.Join(it.Uses, "`, `"))
			}
			if len(it.Fields) > 0 {
				fmt.Fprintf(&b, "- Members: `%s`\n", strings.Join(it.Fields, "`, `"))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func renderDocsMDPP(docs []docFile) string {
	var b strings.Builder
	for _, df := range docs {
		fmt.Fprintf(&b, "# Package `%s` (`%s`)\n\n", df.Package, df.File)
		for _, it := range df.Items {
			fmt.Fprintf(&b, "## `%s` (line %d)\n\n", it.Name, it.Line)
			fmt.Fprintf(&b, "```kuda\n%s\n```\n\n", it.Signature)
			if len(it.Attrs) > 0 {
				fmt.Fprintf(&b, "- Attributes: `%s`\n", strings.Join(it.Attrs, "`, `"))
			}
			if it.Doc != "" {
				fmt.Fprintf(&b, "\n%s\n", it.Doc)
			}
			if len(it.Uses) > 0 {
				fmt.Fprintf(&b, "- Capabilities (`uses`): `%s`\n", strings.Join(it.Uses, "`, `"))
			}
			if len(it.Fields) > 0 {
				fmt.Fprintf(&b, "- Members: `%s`\n", strings.Join(it.Fields, "`, `"))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}
