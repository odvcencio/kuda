// Package entity identifies and merges Kuda declarations independently of
// their source locations. Only the frontend interprets Kuda syntax.
package entity

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

type FileModel struct {
	Package          string
	PkgDoc           string
	Imports          []ImportEntity
	Decls            []DeclEntity
	Shebang, Trailer string
	implicit         bool
}

type ImportEntity struct {
	Path, Alias, Doc string
	IsStr            bool
	Items            []string
}

type Use struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

// DeclEntity also represents named members. Methods have their own signatures,
// capability rows and bodies. Field and variant order is significant.
type DeclEntity struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	SigDigest  string   `json:"sig_digest"`
	BodyDigest string   `json:"body_digest"`
	Attrs      []string `json:"attrs"`
	Uses       []Use    `json:"uses"`
	File       string   `json:"file"`
	Line       int      `json:"line"`

	Doc     string       `json:"-"`
	Header  string       `json:"-"`
	Body    string       `json:"-"`
	Members []DeclEntity `json:"-"`
	Derives []string     `json:"-"`
	Wire    bool         `json:"-"`
	trailer string
}

// Extract records original locations, then reads spans from a single canonical
// formatting pass. This also expands grouped imports, constants and variables.
func Extract(filename string, src []byte) (*FileModel, error) {
	original, _, err := frontend.Parse(filename, src)
	if err != nil {
		return nil, err
	}
	canonical := frontend.FormatFile(original)
	f, _, err := frontend.Parse(filename, canonical)
	if err != nil {
		return nil, fmt.Errorf("format %s: %w", filename, err)
	}
	if len(f.Decls) != len(original.Decls) {
		return nil, fmt.Errorf("format %s changed the declaration count", filename)
	}
	m := &FileModel{Package: f.Package, implicit: f.PkgPos.Line == 0}
	if strings.HasPrefix(string(canonical), "#!") {
		m.Shebang, _, _ = strings.Cut(string(canonical), "\n")
	}
	m.PkgDoc = comments(f, 0, f.PkgPos.StartByte)
	prev := f.PkgPos.EndByte
	for i, decl := range f.Decls {
		doc := comments(f, prev, decl.DeclPos().StartByte)
		prev = decl.DeclEndPos().StartByte
		if x, ok := decl.(*frontend.ImportDecl); ok {
			m.Imports = append(m.Imports, ImportEntity{Path: x.Path, Alias: x.Alias, IsStr: x.IsStr, Items: x.Items, Doc: doc})
			continue
		}
		d, err := extractDecl(f, decl, doc)
		if err != nil {
			return nil, err
		}
		d.Line = original.Decls[i].DeclPos().Line
		m.Decls = append(m.Decls, d)
	}
	m.Trailer = comments(f, prev, uint32(len(canonical)))
	m.Imports = unionImports(nil, m.Imports, nil, nil)
	return m, nil
}

func comments(f *frontend.File, from, to uint32) string {
	i := sort.Search(len(f.Comments), func(i int) bool { return f.Comments[i].Pos.StartByte >= from })
	var lines []string
	for ; i < len(f.Comments) && f.Comments[i].Pos.StartByte < to; i++ {
		lines = append(lines, f.Comments[i].Text)
	}
	return strings.Join(lines, "\n")
}

func extractDecl(f *frontend.File, decl frontend.Decl, doc string) (DeclEntity, error) {
	pos := decl.DeclPos()
	d := DeclEntity{Doc: doc, Line: pos.Line, File: f.Filename, Attrs: []string{}, Uses: []Use{}}
	var attrs []frontend.Attr
	var uses []frontend.UsesDecl
	var block *frontend.Block
	var methods []*frontend.FnDecl
	var members []DeclEntity
	prev := pos.StartByte
	add := func(kind, name string, p ir.Pos) {
		members = append(members, DeclEntity{Kind: kind, Name: name, Doc: comments(f, prev, p.StartByte), Header: string(f.Src[p.StartByte:p.EndByte])})
		prev = p.EndByte
	}
	switch x := decl.(type) {
	case *frontend.StructDecl:
		d.Kind, d.Name, attrs = "struct", x.Name, x.Attrs
		for _, m := range x.Fields {
			add("field", m.Name, m.Pos)
		}
	case *frontend.EnumDecl:
		d.Kind, d.Name, attrs = "enum", x.Name, x.Attrs
		for _, m := range x.Variants {
			add("variant", m.Name, m.Pos)
		}
	case *frontend.TraitDecl:
		d.Kind, d.Name, attrs, methods = "trait", x.Name, x.Attrs, x.Methods
	case *frontend.ImplDecl:
		trait := "_"
		if x.Trait != nil {
			trait = x.Trait.String()
		}
		d.Kind, d.Name, attrs, methods = "impl", trait+"::"+x.Target.String(), x.Attrs, x.Methods
	case *frontend.CapDecl:
		d.Kind, d.Name, attrs = "cap", x.Name, x.Attrs
		for _, m := range x.Entries {
			add("entry", m.Name, m.Pos)
		}
	case *frontend.CapabilityDecl:
		d.Kind, d.Name, attrs = "capability", x.Name, x.Attrs
		for _, m := range x.Methods {
			add("method", m.Name, m.Pos)
		}
	case *frontend.FnDecl:
		d.Kind, d.Name, attrs, uses, block = "fn", x.Name, x.Attrs, x.Uses, x.Body
		if x.Receiver != nil {
			t := x.Receiver.TypeRef
			for t.Kind == "ptr" || t.Kind == "ref" {
				t = t.Elem
			}
			d.Name = t.String() + "." + x.Name
		}
	case *frontend.ExternDecl:
		d.Kind, d.Name, attrs, uses = "extern", x.Name, x.Attrs, x.Uses
	case *frontend.TypeAliasDecl:
		d.Kind, d.Name, attrs = "type", x.Name, x.Attrs
	case *frontend.ConstDecl:
		d.Kind, d.Name, attrs = "const", x.Name, x.Attrs
	case *frontend.GlobalDecl:
		d.Kind, d.Name, attrs = "var", x.Name, x.Attrs
	case *frontend.VerifyDecl:
		d.Kind, d.Name, attrs, uses, block = "verify", x.Name, x.Attrs, x.Uses, x.Body
		if x.IsTest {
			d.Kind = "test"
		}
	case *frontend.SuiteDecl:
		d.Kind, d.Name, attrs, uses = "suite", x.Name, x.Attrs, x.Uses
	case *frontend.TableDecl:
		d.Kind, d.Name, attrs, block = "table", x.Name, x.Attrs, x.Body
	case *frontend.PropertyDecl:
		d.Kind, d.Name, attrs, uses, block = "property", x.Name, x.Attrs, x.Uses, x.Body
	default:
		return d, fmt.Errorf("%s: unsupported declaration %T", pos, decl)
	}
	d.ID = f.Package + "::" + d.Kind + "::" + d.Name
	start := pos.StartByte
	for _, a := range attrs {
		d.Attrs = append(d.Attrs, string(f.Src[a.Pos.StartByte:a.Pos.EndByte]))
		start = a.Pos.EndByte
		switch a.Name {
		case "wire":
			d.Wire = true
		case "derive":
			for _, arg := range a.Args {
				d.Derives = append(d.Derives, string(f.Src[arg.Pos.StartByte:arg.Pos.EndByte]))
			}
		}
	}
	for _, m := range methods {
		method, err := extractDecl(f, m, comments(f, prev, m.Pos.StartByte))
		if err != nil {
			return d, err
		}
		// The enclosing block owns the file location. Moving it does not
		// count as an independent edit to each nested method.
		method.File = ""
		members = append(members, method)
		prev = m.EndPos.StartByte
	}
	end := decl.DeclEndPos().StartByte
	if block != nil {
		d.Body = string(f.Src[block.Pos.StartByte:block.Pos.EndByte])
		end = block.Pos.StartByte
	}
	d.Header = strings.TrimSpace(string(f.Src[start:end]))
	switch d.Kind {
	case "struct", "enum", "trait", "impl", "cap", "capability":
		d.Header, _, _ = strings.Cut(d.Header, " {\n")
		d.Members = append([]DeclEntity{}, members...)
		d.trailer = comments(f, prev, end)
		seen := map[string]bool{}
		for i := range d.Members {
			m := &d.Members[i]
			m.ID = d.ID + "::" + m.Name
			if seen[m.Name] {
				return d, fmt.Errorf("%s: duplicate member %s", pos, m.ID)
			}
			seen[m.Name] = true
		}
	case "suite":
		header, _, _ := strings.Cut(d.Header, "\n")
		i := strings.LastIndex(header, " {")
		if i < 0 {
			return d, fmt.Errorf("%s: missing suite body", pos)
		}
		d.Header, d.Body = d.Header[:i], d.Header[i+1:]
	case "const", "var":
		if i := strings.Index(d.Header, " = "); i >= 0 {
			d.Header, d.Body = d.Header[:i], d.Header[i+1:]
		}
	}
	if len(uses) > 0 {
		i := strings.LastIndex(d.Header, " uses ")
		if i < 0 {
			return d, fmt.Errorf("%s: missing uses clause", pos)
		}
		d.Header = d.Header[:i]
		for _, u := range uses {
			d.Uses = append(d.Uses, Use{Path: u.Path, Mode: u.Mode})
		}
	}
	d.BodyDigest = digest(d.source(false, "") + "\n")
	d.SigDigest = digest(d.source(true, ""))
	return d, nil
}

func digest(src string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(src))) }

func (d DeclEntity) source(signature bool, indent string) string {
	var b strings.Builder
	writeDoc := func(doc, prefix string) {
		if !signature && doc != "" {
			b.WriteString(prefix + strings.ReplaceAll(doc, "\n", "\n"+prefix) + "\n")
		}
	}
	writeDoc(d.Doc, indent)
	for _, a := range d.Attrs {
		b.WriteString(indent + a + "\n")
	}
	b.WriteString(indent + d.Header)
	for i, u := range d.Uses {
		if i == 0 {
			b.WriteString(" uses ")
		} else {
			b.WriteString(", ")
		}
		b.WriteString(u.Path + ":" + u.Mode)
	}
	if d.Members != nil {
		b.WriteString(" {\n")
		for i, m := range d.Members {
			b.WriteString(m.source(signature, indent+"    "))
			switch d.Kind {
			case "struct", "enum", "cap":
				b.WriteByte(',')
			case "capability":
				if i+1 < len(d.Members) {
					b.WriteByte(';')
				}
			}
			b.WriteByte('\n')
		}
		writeDoc(d.trailer, indent+"    ")
		b.WriteString(indent + "}")
	} else if d.Body != "" && !signature {
		b.WriteString(" " + d.Body)
	}
	return b.String()
}

func (i ImportEntity) path() string {
	if i.IsStr {
		return strconv.Quote(i.Path)
	}
	return i.Path
}

func (i ImportEntity) source() string {
	s := "import " + i.path()
	if len(i.Items) > 0 {
		s += ".{" + strings.Join(i.Items, ", ") + "}"
	}
	if i.Alias != "" {
		s += " as " + i.Alias
	}
	if i.Doc != "" {
		s = i.Doc + "\n" + s
	}
	return s
}

// Render emits declarations in model order. Merge supplies canonical ID order
// for concurrent additions and retains wire field order from the chosen layout.
func Render(m *FileModel) ([]byte, error) {
	return frontend.Format(m.render())
}

func (m *FileModel) render() []byte {
	var lines []string
	if m.Shebang != "" {
		lines = append(lines, m.Shebang)
	}
	if m.PkgDoc != "" {
		lines = append(lines, m.PkgDoc)
	}
	if !m.implicit && m.Package != "" {
		lines = append(lines, "pkg "+m.Package)
	}
	for _, imp := range m.Imports {
		lines = append(lines, imp.source())
	}
	for _, d := range m.Decls {
		lines = append(lines, d.source(false, ""))
	}
	if m.Trailer != "" {
		lines = append(lines, m.Trailer)
	}
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func union(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}
