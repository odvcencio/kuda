package frontend

import (
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
)

// Parse parses Kuda source bytes via `taproot/walk.ParseFromBlob` using the
// embedded `grammar/kuda.bin` blob, returning the AST File and any structured
// `taproot/diag` syntax diagnostics.
func Parse(filename string, src []byte) (*File, []diag.Diagnostic, error) {
	file, _, diags, err := parseInternal(filename, src, false)
	return file, diags, err
}

func parseForFormat(src []byte) (*File, []Comment, error) {
	file, comments, _, err := parseInternal("<fmt>", src, true)
	return file, comments, err
}

func collectAllComments(p *parser, n *gts.Node, out *[]Comment) {
	if n == nil {
		return
	}
	if p.w.Type(n) == "comment" {
		*out = append(*out, Comment{Pos: p.pos(n), Text: p.w.Text(n)})
		return
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectAllComments(p, n.Child(i), out)
	}
}

func parseInternal(filename string, src []byte, allComments bool) (*File, []Comment, []diag.Diagnostic, error) {
	origSrc := src
	asiSrc, mapping := InsertSemicolonsWithMap(src)
	root, w, parseErr := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), asiSrc)
	if root == nil || w == nil {
		d := diag.Diagnostic{
			Code:     "KD1000",
			Severity: diag.SeverityError,
			Line:     1,
			Col:      1,
			Message:  fmt.Sprintf("parse failed: %v", parseErr),
		}
		return nil, nil, []diag.Diagnostic{d}, &DiagnosticError{Src: origSrc, Diags: []diag.Diagnostic{d}}
	}

	p := &parser{
		filename: filename,
		src:      origSrc,
		mapping:  mapping,
		w:        w,
	}

	if root.HasError() || root.HasErrorOrMissing() {
		p.collectSyntaxDiags(root)
		if len(p.diags) == 0 && parseErr != nil {
			p.diags = append(p.diags, diag.Diagnostic{
				Code:     "KD1001",
				Severity: diag.SeverityError,
				Line:     1,
				Col:      1,
				Message:  parseErr.Error(),
			})
		}
		return nil, nil, p.diags, &DiagnosticError{Src: origSrc, Diags: p.diags}
	}

	if ds := CheckSourceCoverage(src, mapping, root, w, nil); len(ds) > 0 {
		return nil, nil, ds, &DiagnosticError{Src: src, Diags: ds}
	}
	file := p.parseSourceFile(root)
	var comments []Comment
	if allComments {
		collectAllComments(p, root, &comments)
	}
	if len(p.diags) > 0 {
		return file, comments, p.diags, &DiagnosticError{Src: origSrc, Diags: p.diags}
	}
	return file, comments, nil, nil
}

type parser struct {
	filename string
	src      []byte
	mapping  ASIMap
	w        *walk.Walker
	diags    []diag.Diagnostic
}

func (p *parser) pos(n *gts.Node) ir.Pos {
	if n == nil {
		return ir.Pos{File: p.filename, Line: 1, Col: 1}
	}
	sp, ep := n.StartPoint(), n.EndPoint()
	start, end := p.mapping.ProjectRange(n.StartByte(), n.EndByte())
	return ir.Pos{File: p.filename, Line: int(sp.Row) + 1, Col: p.column(n.StartByte(), sp.Column),
		EndLine: int(ep.Row) + 1, EndCol: p.column(n.EndByte(), ep.Column), StartByte: start, EndByte: end}
}

// ASI preserves line numbers but may shift later tokens on the same line.
func (p *parser) column(off, col uint32) int {
	return int(p.mapping.ProjectOffset(off)-p.mapping.ProjectOffset(off-col)) + 1
}

func (p *parser) endPos(n *gts.Node) ir.Pos {
	if n == nil {
		return p.pos(nil)
	}
	ep := n.EndPoint()
	off := p.mapping.ProjectOffset(n.EndByte())
	col := p.column(n.EndByte(), ep.Column)
	return ir.Pos{File: p.filename, Line: int(ep.Row) + 1, Col: col, EndLine: int(ep.Row) + 1, EndCol: col, StartByte: off, EndByte: off}
}

// Identify a node by its file, syntax kind and original byte range.
func (p *parser) origin(n *gts.Node) uint64 {
	start, end := p.mapping.ProjectRange(n.StartByte(), n.EndByte())
	h := fnv.New64a()
	fmt.Fprintf(h, "%s\x00%s:%d:%d", p.filename, p.w.Type(n), start, end)
	return h.Sum64()
}

func (p *parser) addErr(n *gts.Node, code, msg, hint string) {
	pos := p.pos(n)
	p.diags = append(p.diags, diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     pos.Line,
		Col:      pos.Col,
		Message:  msg,
		Hint:     hint,
	})
}

func (p *parser) collectSyntaxDiags(root *gts.Node) {
	var visit func(n *gts.Node)
	visit = func(n *gts.Node) {
		if n == nil {
			return
		}
		bad := p.w.Type(n) == "ERROR" || n.IsError() || n.IsMissing()
		childBad := false
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c != nil && (c.HasError() || c.IsError() || c.IsMissing() || p.w.Type(c) == "ERROR") {
				childBad = true
				visit(c)
			}
		}
		if bad && !childBad {
			pos := p.pos(n)
			if n.IsMissing() {
				p.diags = append(p.diags, diag.Diagnostic{
					Code:     "KD1002",
					Severity: diag.SeverityError,
					Line:     pos.Line,
					Col:      pos.Col,
					Message:  fmt.Sprintf("syntax error: expected %s", p.w.Type(n)),
					Hint:     "check for a missing delimiter or semicolon",
				})
			} else {
				near := strings.TrimSpace(p.w.Text(n))
				if len(near) > 32 {
					near = near[:32] + "..."
				}
				p.diags = append(p.diags, diag.Diagnostic{
					Code:     "KD1001",
					Severity: diag.SeverityError,
					Line:     pos.Line,
					Col:      pos.Col,
					Message:  fmt.Sprintf("syntax error near %q", near),
					Hint:     "use Swift/Go Kuda syntax (`func`, `.`, `let`/`var`, and `Type.{ ... }`)",
				})
			}
		}
	}
	visit(root)
}

func (p *parser) parseSourceFile(root *gts.Node) *File {
	f := &File{
		Filename: p.filename,
		Src:      p.src,
		Package:  "main",
	}
	for i := 0; i < root.ChildCount(); i++ {
		c := root.Child(i)
		switch p.w.Type(c) {
		case "comment":
			f.Comments = append(f.Comments, Comment{Pos: p.pos(c), Text: p.w.Text(c)})
		case "pkg_decl":
			if name := p.w.Field(c, "name"); name != nil {
				f.Package = strings.TrimSpace(p.w.Text(name))
				f.PkgPos = p.pos(c)
			}
		case "import_decl":
			for _, imp := range p.parseImportDecl(c) {
				f.Imports = append(f.Imports, imp)
				f.Decls = append(f.Decls, imp)
			}
		case "annotated_item":
			p.parseAnnotatedItem(f, c)
		}
	}
	return f
}

func (p *parser) parseImportDecl(n *gts.Node) []*ImportDecl {
	var out []*ImportDecl
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "import_spec" {
			out = append(out, p.parseImport(c))
		}
	}
	return out
}

func (p *parser) parseImport(n *gts.Node) *ImportDecl {
	imp := &ImportDecl{Pos: p.pos(n), EndPos: p.endPos(n)}
	if pathNode := p.w.Field(n, "path"); pathNode != nil {
		switch p.w.Type(pathNode) {
		case "string_literal":
			imp.IsStr = true
			imp.Path = unquoteString(p.w.Text(pathNode))
		case "import_path":
			raw := p.w.Text(pathNode)
			if idx := strings.Index(raw, ".{"); idx >= 0 {
				imp.Path = strings.TrimSpace(raw[:idx])
				inner := strings.TrimSuffix(strings.TrimPrefix(raw[idx+1:], "{"), "}")
				for _, part := range strings.Split(inner, ",") {
					part = strings.TrimSpace(part)
					if part != "" {
						imp.Items = append(imp.Items, part)
					}
				}
			} else {
				imp.Path = strings.TrimSpace(raw)
			}
		default:
			imp.Path = strings.TrimSpace(p.w.Text(pathNode))
		}
	}
	if alias := p.w.Field(n, "alias"); alias != nil {
		imp.Alias = p.w.Text(alias)
	}
	return imp
}

func (p *parser) attributes(n *gts.Node) []Attr {
	var attrs []Attr
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "attribute" {
			attrs = append(attrs, p.parseAttribute(c))
		}
	}
	return attrs
}

func (p *parser) parseAnnotatedItem(f *File, n *gts.Node) {
	attrs := p.attributes(n)
	decl := p.w.Field(n, "decl")
	if decl == nil {
		return
	}
	switch p.w.Type(decl) {
	case "const_decl":
		var specs []*gts.Node
		for i := 0; i < decl.ChildCount(); i++ {
			sc := decl.Child(i)
			if p.w.Type(sc) == "const_spec" {
				specs = append(specs, sc)
			}
		}
		for i, sc := range specs {
			name := p.w.Text(p.w.Field(sc, "name"))
			pos := p.pos(sc)
			endPos := p.endPos(sc)
			if len(specs) == 1 {
				pos = p.pos(n)
				endPos = p.endPos(n)
			} else if i == 0 {
				pos = p.pos(n)
			}
			d := &ConstDecl{
				Pos:     pos,
				EndPos:  endPos,
				Attrs:   attrs,
				Pub:     IsExportedName(name),
				Name:    name,
				TypeRef: p.parseTypeRef(p.w.Field(sc, "type")),
				Value:   p.parseExpr(p.w.Field(sc, "value")),
			}
			f.Consts = append(f.Consts, d)
			f.Decls = append(f.Decls, d)
		}
	case "global_decl":
		var specs []*gts.Node
		for i := 0; i < decl.ChildCount(); i++ {
			sc := decl.Child(i)
			if p.w.Type(sc) == "var_spec" {
				specs = append(specs, sc)
			}
		}
		for i, sc := range specs {
			name := p.w.Text(p.w.Field(sc, "name"))
			pos := p.pos(sc)
			endPos := p.endPos(sc)
			if len(specs) == 1 {
				pos = p.pos(n)
				endPos = p.endPos(n)
			} else if i == 0 {
				pos = p.pos(n)
			}
			d := &GlobalDecl{
				Pos:     pos,
				EndPos:  endPos,
				Attrs:   attrs,
				Pub:     IsExportedName(name),
				Name:    name,
				TypeRef: p.parseTypeRef(p.w.Field(sc, "type")),
				Value:   p.parseExpr(p.w.Field(sc, "value")),
			}
			f.Globals = append(f.Globals, d)
			f.Decls = append(f.Decls, d)
		}
	case "type_alias_decl":
		tpNames, tpSpecs := p.parseTypeParams(p.w.Field(decl, "type_params"))
		name := p.w.Text(p.w.Field(decl, "name"))
		d := &TypeAliasDecl{
			Pos:            p.pos(n),
			EndPos:         p.endPos(n),
			Attrs:          attrs,
			Pub:            IsExportedName(name),
			Name:           name,
			TypeParams:     tpNames,
			TypeParamSpecs: tpSpecs,
			TypeRef:        p.parseTypeRef(p.w.Field(decl, "type")),
		}
		f.Aliases = append(f.Aliases, d)
		f.Decls = append(f.Decls, d)
	case "cap_decl":
		d := p.parseCapDecl(n, decl, attrs)
		f.Caps = append(f.Caps, d)
		f.Decls = append(f.Decls, d)
	case "capability_decl":
		d := p.parseCapabilityDecl(n, decl, attrs)
		f.Capabilities = append(f.Capabilities, d)
		f.Decls = append(f.Decls, d)
	case "struct_decl":
		d := p.parseStructDecl(n, decl, attrs)
		f.Structs = append(f.Structs, d)
		f.Decls = append(f.Decls, d)
	case "enum_decl":
		d := p.parseEnumDecl(n, decl, attrs)
		f.Enums = append(f.Enums, d)
		f.Decls = append(f.Decls, d)
	case "trait_decl":
		d := p.parseTraitDecl(n, decl, attrs)
		f.Traits = append(f.Traits, d)
		f.Decls = append(f.Decls, d)
	case "impl_decl":
		d := p.parseImplDecl(n, decl, attrs)
		f.Impls = append(f.Impls, d)
		f.Decls = append(f.Decls, d)
	case "extern_decl":
		d := p.parseExternDecl(n, decl, attrs)
		f.Externs = append(f.Externs, d)
		f.Decls = append(f.Decls, d)
	case "fn_decl", "bench_decl":
		d := p.parseFnDecl(n, decl, attrs)
		if p.w.Type(decl) == "bench_decl" {
			d.BenchName = unquoteString(d.Name)
			if d.BenchName == "" {
				p.addErr(decl, "KD8208", "A benchmark needs a name", "Use a nonempty benchmark description.")
			}
			d.Name = fmt.Sprintf("__bench_%x", d.BenchName)
			d.Pub = false
		}
		f.Funcs = append(f.Funcs, d)
		f.Decls = append(f.Decls, d)
	case "suite_decl":
		d := &SuiteDecl{Pos: p.pos(n), EndPos: p.endPos(n), OriginID: p.origin(decl), Attrs: attrs,
			Tier: p.fieldText(decl, "tier"), Name: unquoteString(p.fieldText(decl, "name")), Uses: p.parseUses(p.w.Field(decl, "uses"))}
		d.Hooks, d.Scenarios, d.Stmts, d.Tail = p.parseSuiteBody(p.w.Field(decl, "body"))
		f.Suites = append(f.Suites, d)
		f.Decls = append(f.Decls, d)
	case "table_decl":
		d := &TableDecl{Pos: p.pos(n), EndPos: p.endPos(n), OriginID: p.origin(decl), Attrs: attrs,
			Name: unquoteString(p.fieldText(decl, "name")), RowParam: p.fieldText(decl, "row"), Body: p.parseBlock(p.w.Field(decl, "body"))}
		for i := 0; i < decl.ChildCount(); i++ {
			c := decl.Child(i)
			if p.w.Type(c) == "table_row" {
				d.Rows = append(d.Rows, TableRow{Pos: p.pos(c), EndPos: p.endPos(c), OriginID: p.origin(c), Fields: p.parseFields(c)})
			}
		}
		f.Tables = append(f.Tables, d)
		f.Decls = append(f.Decls, d)
	case "property_decl":
		d := &PropertyDecl{Pos: p.pos(n), EndPos: p.endPos(n), OriginID: p.origin(decl), Attrs: attrs,
			Name: unquoteString(p.fieldText(decl, "name")), Params: p.parseParams(p.w.Field(decl, "params")),
			Uses: p.parseUses(p.w.Field(decl, "uses")), Body: p.parseBlock(p.w.Field(decl, "body"))}
		f.Properties = append(f.Properties, d)
		f.Decls = append(f.Decls, d)
	case "verify_decl":
		d := p.parseVerifyDecl(n, decl, attrs, false)
		f.Verifies = append(f.Verifies, d)
		f.Decls = append(f.Decls, d)
	case "test_decl":
		d := p.parseVerifyDecl(n, decl, attrs, true)
		f.Verifies = append(f.Verifies, d)
		f.Decls = append(f.Decls, d)
	}
}

func (p *parser) parseAttribute(n *gts.Node) Attr {
	a := Attr{
		Pos:  p.pos(n),
		Name: p.w.Text(p.w.Field(n, "name")),
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "attr_arg" {
			a.Args = append(a.Args, p.parseAttrArg(c))
		}
	}
	return a
}

func (p *parser) parseAttrArg(n *gts.Node) AttrArg {
	arg := AttrArg{Pos: p.pos(n)}
	if key := p.w.Field(n, "key"); key != nil {
		arg.Key = p.w.Text(key)
		if op := p.w.Field(n, "op"); op != nil {
			arg.Op = p.w.Text(op)
		}
		if val := p.w.Field(n, "value"); val != nil {
			p.fillAttrVal(&arg, val)
		}
		return arg
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c.IsNamed() {
			p.fillAttrVal(&arg, c)
			break
		}
	}
	return arg
}

func (p *parser) fillAttrVal(arg *AttrArg, n *gts.Node) {
	switch p.w.Type(n) {
	case "string_literal":
		arg.IsStr = true
		arg.Value = unquoteString(p.w.Text(n))
	case "int_literal":
		arg.IsInt = true
		arg.Value = p.w.Text(n)
	case "cap_path":
		arg.IsPath = true
		arg.Value = p.w.Text(n)
	case "identifier":
		arg.IsIdent = true
		arg.Value = p.w.Text(n)
	default:
		arg.Value = p.w.Text(n)
	}
}

func (p *parser) parseTypeParams(n *gts.Node) ([]string, []TypeParam) {
	if n == nil {
		return nil, nil
	}
	var names []string
	var specs []TypeParam
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		switch p.w.Type(c) {
		case "type_param":
			nameNode := p.w.Field(c, "name")
			tp := TypeParam{
				Pos:  p.pos(c),
				Name: p.w.Text(nameNode),
			}
			if ct := p.w.Field(c, "const_type"); ct != nil {
				tp.IsConst = true
				tp.ConstType = p.parseTypeRef(ct)
			} else {
				for j := 0; j < c.ChildCount(); j++ {
					bc := c.Child(j)
					if bc == nameNode || !bc.IsNamed() {
						continue
					}
					switch p.w.Type(bc) {
					case "identifier", "scoped_identifier":
						tp.Bounds = append(tp.Bounds, p.w.Text(bc))
					}
				}
			}
			names = append(names, tp.Name)
			specs = append(specs, tp)
		case "identifier":
			name := p.w.Text(c)
			names = append(names, name)
			specs = append(specs, TypeParam{Pos: p.pos(c), Name: name})
		}
	}
	return names, specs
}

func (p *parser) parseCapabilityDecl(outer, n *gts.Node, attrs []Attr) *CapabilityDecl {
	name := p.w.Text(p.w.Field(n, "name"))
	d := &CapabilityDecl{
		Pos:    p.pos(outer),
		EndPos: p.endPos(outer),
		Attrs:  attrs,
		Pub:    IsExportedName(name),
		Name:   name,
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) != "cap_method" {
			continue
		}
		d.Methods = append(d.Methods, CapabilityMethod{
			Pos:    p.pos(c),
			Name:   p.w.Text(p.w.Field(c, "name")),
			Params: p.parseParams(p.w.Field(c, "params")),
			Ret:    p.parseTypeRef(p.w.Field(c, "return_type")),
		})
	}
	return d
}

func (p *parser) parseCapDecl(outer, n *gts.Node, attrs []Attr) *CapDecl {
	name := p.w.Text(p.w.Field(n, "name"))
	d := &CapDecl{
		Pos:    p.pos(outer),
		EndPos: p.endPos(outer),
		Attrs:  attrs,
		Pub:    IsExportedName(name),
		Name:   name,
	}
	if mp := p.w.Field(n, "mount_path"); mp != nil {
		d.MountPath = unquoteString(p.w.Text(mp))
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "cap_entry" {
			nameNode := p.w.Field(c, "name")
			name := p.w.Text(nameNode)
			if p.w.Type(nameNode) == "string_literal" {
				name = unquoteString(name)
			}
			mode := "ro"
			if mn := p.w.Field(c, "mode"); mn != nil {
				mode = p.w.Text(mn)
			}
			d.Entries = append(d.Entries, CapEntryDecl{
				Pos:     p.pos(c),
				Kind:    p.w.Text(p.w.Field(c, "kind")),
				Name:    name,
				Mode:    mode,
				TypeRef: p.parseTypeRef(p.w.Field(c, "type")),
			})
		}
	}
	return d
}

func (p *parser) parseStructDecl(outer, n *gts.Node, attrs []Attr) *StructDecl {
	tpNames, tpSpecs := p.parseTypeParams(p.w.Field(n, "type_params"))
	name := p.w.Text(p.w.Field(n, "name"))
	d := &StructDecl{
		Pos:            p.pos(outer),
		EndPos:         p.endPos(outer),
		Attrs:          attrs,
		Pub:            IsExportedName(name),
		IsLinear:       p.w.Field(n, "linear") != nil,
		Name:           name,
		TypeParams:     tpNames,
		TypeParamSpecs: tpSpecs,
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "field_decl" {
			d.Fields = append(d.Fields, p.parseFieldDecl(c))
		}
	}
	return d
}

func (p *parser) parseFieldDecl(n *gts.Node) FieldDecl {
	name := p.w.Text(p.w.Field(n, "name"))
	fd := FieldDecl{
		Pos:     p.pos(n),
		Pub:     IsExportedName(name),
		Name:    name,
		TypeRef: p.parseTypeRef(p.w.Field(n, "type")),
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "attribute" {
			fd.Attrs = append(fd.Attrs, p.parseAttribute(c))
		}
	}
	if def := p.w.Field(n, "default"); def != nil {
		fd.Default = p.parseExpr(def)
	}
	return fd
}

func (p *parser) parseEnumDecl(outer, n *gts.Node, attrs []Attr) *EnumDecl {
	tpNames, tpSpecs := p.parseTypeParams(p.w.Field(n, "type_params"))
	name := p.w.Text(p.w.Field(n, "name"))
	d := &EnumDecl{
		Pos:            p.pos(outer),
		EndPos:         p.endPos(outer),
		Attrs:          attrs,
		Pub:            IsExportedName(name),
		IsLinear:       p.w.Field(n, "linear") != nil,
		Name:           name,
		TypeParams:     tpNames,
		TypeParamSpecs: tpSpecs,
	}
	if repr := p.w.Field(n, "repr"); repr != nil {
		d.Repr = p.w.Text(repr)
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "enum_variant" {
			d.Variants = append(d.Variants, p.parseEnumVariant(c))
		}
	}
	return d
}

func (p *parser) parseTraitDecl(outer, n *gts.Node, attrs []Attr) *TraitDecl {
	nameNode := p.w.Field(n, "name")
	tpNode := p.w.Field(n, "type_params")
	tpNames, tpSpecs := p.parseTypeParams(tpNode)
	name := p.w.Text(nameNode)
	d := &TraitDecl{
		Pos:            p.pos(outer),
		EndPos:         p.endPos(outer),
		Attrs:          attrs,
		Pub:            IsExportedName(name),
		Name:           name,
		TypeParams:     tpNames,
		TypeParamSpecs: tpSpecs,
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nameNode || c == tpNode || !c.IsNamed() {
			continue
		}
		switch p.w.Type(c) {
		case "identifier", "scoped_identifier":
			d.Bounds = append(d.Bounds, p.w.Text(c))
		case "trait_method":
			var mAttrs []Attr
			for j := 0; j < c.ChildCount(); j++ {
				mc := c.Child(j)
				if p.w.Type(mc) == "attribute" {
					mAttrs = append(mAttrs, p.parseAttribute(mc))
				}
			}
			if fnNode := p.w.Field(c, "decl"); fnNode != nil {
				d.Methods = append(d.Methods, p.parseFnDecl(c, fnNode, mAttrs))
			}
		}
	}
	return d
}

func (p *parser) parseImplDecl(outer, n *gts.Node, attrs []Attr) *ImplDecl {
	tpNames, tpSpecs := p.parseTypeParams(p.w.Field(n, "type_params"))
	d := &ImplDecl{
		Pos:            p.pos(outer),
		EndPos:         p.endPos(outer),
		Attrs:          attrs,
		TypeParams:     tpNames,
		TypeParamSpecs: tpSpecs,
	}
	traitNode := p.w.Field(n, "trait")
	targetNode := p.w.Field(n, "target")
	if targetNode != nil {
		d.Trait = p.parseTypeRef(traitNode)
		d.Target = p.parseTypeRef(targetNode)
	} else {
		d.Target = p.parseTypeRef(traitNode)
	}
	if d.Target != nil {
		d.Pub = IsExportedName(d.Target.Name)
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "impl_method" {
			var mAttrs []Attr
			for j := 0; j < c.ChildCount(); j++ {
				mc := c.Child(j)
				if p.w.Type(mc) == "attribute" {
					mAttrs = append(mAttrs, p.parseAttribute(mc))
				}
			}
			if fnNode := p.w.Field(c, "decl"); fnNode != nil {
				d.Methods = append(d.Methods, p.parseFnDecl(c, fnNode, mAttrs))
			}
		}
	}
	return d
}

func (p *parser) parseEnumVariant(n *gts.Node) EnumVariantDecl {
	v := EnumVariantDecl{
		Pos:  p.pos(n),
		Name: p.w.Text(p.w.Field(n, "name")),
	}
	if disc := p.w.Field(n, "discriminant"); disc != nil {
		v.Discriminant = p.parseExpr(disc)
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		switch p.w.Type(c) {
		case "attribute":
			v.Attrs = append(v.Attrs, p.parseAttribute(c))
		case "field_decl":
			v.RecordFields = append(v.RecordFields, p.parseFieldDecl(c))
		case "primitive_type", "pointer_type", "ref_type", "optional_type", "error_type", "error_union_type",
			"slice_type", "array_type", "chan_type", "type_identifier", "generic_type":
			v.TupleTypes = append(v.TupleTypes, p.parseTypeRef(c))
		}
	}
	return v
}

func (p *parser) parseParams(n *gts.Node) []ParamDecl {
	if n == nil {
		return nil
	}
	var out []ParamDecl
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "param" {
			out = append(out, ParamDecl{
				Pos:     p.pos(c),
				Mutable: p.w.Field(c, "mutable") != nil,
				Name:    p.w.Text(p.w.Field(c, "name")),
				TypeRef: p.parseTypeRef(p.w.Field(c, "type")),
			})
		}
	}
	return out
}

func (p *parser) parseUses(n *gts.Node) []UsesDecl {
	if n == nil {
		return nil
	}
	var out []UsesDecl
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "uses_entry" {
			u := UsesDecl{
				Pos:  p.pos(c),
				Path: p.w.Text(p.w.Field(c, "path")),
				Mode: "ro",
			}
			if mn := p.w.Field(c, "mode"); mn != nil {
				u.Mode = p.w.Text(mn)
			}
			out = append(out, u)
		}
	}
	return out
}

func (p *parser) parseExternDecl(outer, n *gts.Node, attrs []Attr) *ExternDecl {
	name := p.w.Text(p.w.Field(n, "name"))
	d := &ExternDecl{
		Pos:     p.pos(outer),
		EndPos:  p.endPos(outer),
		Attrs:   attrs,
		Pub:     IsExportedName(name),
		ABI:     "c",
		Name:    name,
		Params:  p.parseParams(p.w.Field(n, "params")),
		RetType: p.parseTypeRef(p.w.Field(n, "return_type")),
		Uses:    p.parseUses(p.w.Field(n, "uses")),
	}
	if abi := p.w.Field(n, "abi"); abi != nil {
		d.ABI = unquoteString(p.w.Text(abi))
	}
	return d
}

func (p *parser) parseFnDecl(outer, n *gts.Node, attrs []Attr) *FnDecl {
	tpNames, tpSpecs := p.parseTypeParams(p.w.Field(n, "type_params"))
	name := p.w.Text(p.w.Field(n, "name"))
	d := &FnDecl{
		Pos:            p.pos(outer),
		EndPos:         p.endPos(outer),
		Attrs:          attrs,
		Pub:            IsExportedName(name),
		Name:           name,
		TypeParams:     tpNames,
		TypeParamSpecs: tpSpecs,
		Params:         p.parseParams(p.w.Field(n, "params")),
		RetType:        p.parseTypeRef(p.w.Field(n, "return_type")),
		Uses:           p.parseUses(p.w.Field(n, "uses")),
	}
	if rn := p.w.Field(n, "receiver"); rn != nil {
		d.Receiver = &ParamDecl{
			Pos:     p.pos(rn),
			Mutable: p.w.Field(rn, "mutable") != nil,
			Name:    p.w.Text(p.w.Field(rn, "name")),
			TypeRef: p.parseTypeRef(p.w.Field(rn, "type")),
		}
	}
	if p.w.Field(n, "fallible") != nil {
		d.Fallible = true
		d.RetType = &TypeRef{
			Pos:  p.pos(n),
			Kind: "err",
			Elem: &TypeRef{Pos: p.pos(n), Kind: "prim", Name: "void"},
		}
	}
	if body := p.w.Field(n, "body"); body != nil {
		d.Body = p.parseBlock(body)
	}
	return d
}

func (p *parser) parseVerifyDecl(outer, n *gts.Node, attrs []Attr, isTest bool) *VerifyDecl {
	nameNode := p.w.Field(n, "name")
	name := p.w.Text(nameNode)
	if p.w.Type(nameNode) == "string_literal" {
		name = unquoteString(name)
	}
	return &VerifyDecl{
		Pos:    p.pos(outer),
		EndPos: p.endPos(outer),
		Attrs:  attrs,
		Pub:    false,
		IsTest: isTest,
		Name:   name,
		Params: p.parseParams(p.w.Field(n, "params")),
		Uses:   p.parseUses(p.w.Field(n, "uses")),
		Body:   p.parseBlock(p.w.Field(n, "body")),
	}
}

func (p *parser) parseTypeRef(n *gts.Node) *TypeRef {
	if n == nil {
		return nil
	}
	switch p.w.Type(n) {
	case "primitive_type":
		return &TypeRef{Pos: p.pos(n), Kind: "prim", Name: p.w.Text(n)}
	case "type_identifier", "identifier", "scoped_identifier":
		return &TypeRef{Pos: p.pos(n), Kind: "named", Name: p.w.Text(n)}
	case "slice_type":
		return &TypeRef{
			Pos:     p.pos(n),
			Kind:    "slice",
			Mutable: p.w.Field(n, "mutable") != nil,
			Elem:    p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "array_type":
		var length uint32
		var lenConst string
		var lenExpr Expr
		if ln := p.w.Field(n, "length"); ln != nil {
			switch p.w.Type(ln) {
			case "identifier":
				lenConst = p.w.Text(ln)
			case "int_literal":
				v, _ := parseIntLiteral(p.w.Text(ln))
				length = uint32(v)
			default:
				lenExpr = p.parseDimExpr(ln)
			}
		}
		return &TypeRef{
			Pos:           p.pos(n),
			Kind:          "array",
			ArrayLen:      length,
			ArrayLenConst: lenConst,
			ArrayLenExpr:  lenExpr,
			Elem:          p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "pointer_type":
		return &TypeRef{
			Pos:     p.pos(n),
			Kind:    "ptr",
			Mutable: p.w.Field(n, "mutable") != nil,
			Elem:    p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "ref_type":
		return &TypeRef{
			Pos:     p.pos(n),
			Kind:    "ref",
			Mutable: p.w.Field(n, "mutable") != nil,
			Elem:    p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "optional_type":
		return &TypeRef{
			Pos:  p.pos(n),
			Kind: "opt",
			Elem: p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "error_type":
		return &TypeRef{
			Pos:  p.pos(n),
			Kind: "err",
			Elem: p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "error_union_type":
		okNode := p.w.Field(n, "ok")
		okType := p.parseTypeRef(okNode)
		var errTypes []*TypeRef
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == okNode || !c.IsNamed() || p.w.Type(c) == "comment" {
				continue
			}
			errTypes = append(errTypes, p.parseTypeRef(c))
		}
		eu := &ErrorUnionType{
			Pos:      p.pos(n),
			OkType:   okType,
			ErrTypes: errTypes,
		}
		return &TypeRef{
			Pos:      p.pos(n),
			Kind:     "err_union",
			Elem:     okType,
			ErrUnion: eu,
		}
	case "chan_type":
		return &TypeRef{
			Pos:  p.pos(n),
			Kind: "chan",
			Elem: p.parseTypeRef(p.w.Field(n, "elem")),
		}
	case "tuple_type":
		tr := &TypeRef{
			Pos:  p.pos(n),
			Kind: "tuple",
		}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.IsNamed() && p.w.Type(c) != "comment" {
				tr.Args = append(tr.Args, p.parseTypeRef(c))
			}
		}
		return tr
	case "generic_type":
		tr := &TypeRef{
			Pos:  p.pos(n),
			Kind: "generic",
			Name: p.w.Text(p.w.Field(n, "base")),
		}
		baseNode := p.w.Field(n, "base")
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == baseNode || !c.IsNamed() || p.w.Type(c) == "comment" {
				continue
			}
			if p.w.Type(c) == "int_literal" {
				raw := p.w.Text(c)
				v, _ := parseIntLiteral(raw)
				tr.Args = append(tr.Args, &TypeRef{
					Pos:      p.pos(c),
					Kind:     "const_int",
					Name:     raw,
					ArrayLen: uint32(v),
					ConstVal: v,
				})
				continue
			}
			if p.w.Type(c) == "const_expr_arg" {
				exprNode := p.w.Field(c, "expr")
				dimExpr := p.parseDimExpr(exprNode)
				tr.Args = append(tr.Args, &TypeRef{
					Pos:       p.pos(c),
					Kind:      "const_int",
					Name:      p.w.Text(c),
					ConstExpr: dimExpr,
				})
				continue
			}
			tr.Args = append(tr.Args, p.parseTypeRef(c))
		}
		return tr
	default:
		return &TypeRef{Pos: p.pos(n), Kind: "named", Name: p.w.Text(n)}
	}
}

func (p *parser) parseDimExpr(n *gts.Node) Expr {
	if n == nil {
		return nil
	}
	switch p.w.Type(n) {
	case "int_literal":
		raw := p.w.Text(n)
		v, suf := parseIntLiteral(raw)
		return &IntLitExpr{Pos: p.pos(n), Raw: raw, Val: v, Suffix: suf}
	case "identifier":
		return &IdentExpr{Pos: p.pos(n), Name: p.w.Text(n)}
	case "dim_paren_expr":
		return &ParenExpr{Pos: p.pos(n), Inner: p.parseDimExpr(p.w.Field(n, "inner"))}
	case "dim_sum_expr", "dim_prod_expr":
		return &BinaryExpr{
			Pos:   p.pos(n),
			Op:    strings.TrimSpace(p.w.Text(p.w.Field(n, "op"))),
			Left:  p.parseDimExpr(p.w.Field(n, "left")),
			Right: p.parseDimExpr(p.w.Field(n, "right")),
		}
	default:
		if n.NamedChildCount() == 1 {
			return p.parseDimExpr(n.NamedChild(0))
		}
		return &IdentExpr{Pos: p.pos(n), Name: p.w.Text(n)}
	}
}

func (p *parser) fieldText(n *gts.Node, field string) string {
	return p.w.Text(p.w.Field(n, field))
}

func (p *parser) parseSuiteBody(n *gts.Node) (hooks []*HookDecl, scenarios []*ScenarioDecl, stmts []Stmt, tail Expr) {
	tailNode := p.w.Field(n, "tail")
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if !c.IsNamed() || p.w.Type(c) == "comment" {
			continue
		}
		if c == tailNode {
			tail = p.parseExpr(c)
			continue
		}
		switch p.w.Type(c) {
		case "hook_decl":
			hooks = append(hooks, &HookDecl{Pos: p.pos(c), EndPos: p.endPos(c), OriginID: p.origin(c),
				Timing: p.fieldText(c, "timing"), Scope: p.fieldText(c, "scope"), Body: p.parseBlock(p.w.Field(c, "body"))})
		case "scenario_decl":
			d := &ScenarioDecl{Pos: p.pos(c), EndPos: p.endPos(c), OriginID: p.origin(c), Attrs: p.attributes(c),
				Kind: p.fieldText(c, "kind"), Name: unquoteString(p.fieldText(c, "name"))}
			d.Hooks, d.Scenarios, d.Stmts, d.Tail = p.parseSuiteBody(p.w.Field(c, "body"))
			scenarios = append(scenarios, d)
		default:
			ss := p.parseStmts(c)
			if len(ss) == 0 {
				p.addErr(c, "KD8208", "Unrecognized suite member", "Check the suite body.")
			}
			stmts = append(stmts, ss...)
		}
	}
	return
}

func (p *parser) parseFields(n *gts.Node) []FieldInit {
	var fields []FieldInit
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "field_init" {
			fields = append(fields, FieldInit{Pos: p.pos(c), Name: p.fieldText(c, "name"), Value: p.parseExpr(p.w.Field(c, "value"))})
		}
	}
	return fields
}

func (p *parser) parseBlock(n *gts.Node) *Block {
	if n == nil {
		return nil
	}
	b := &Block{Pos: p.pos(n)}
	tailNode := p.w.Field(n, "tail")
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if !c.IsNamed() || p.w.Type(c) == "comment" {
			continue
		}
		if c == tailNode {
			b.Tail = p.parseExpr(c)
			continue
		}
		if sts := p.parseStmts(c); len(sts) > 0 {
			b.Stmts = append(b.Stmts, sts...)
		}
	}
	return b
}

func (p *parser) parseStmts(n *gts.Node) []Stmt {
	if n == nil {
		return nil
	}
	switch p.w.Type(n) {
	case "let_stmt", "var_stmt":
		isVar := p.w.Type(n) == "var_stmt"
		if patNode := p.w.Field(n, "pattern"); patNode != nil {
			return []Stmt{&LetStmt{
				Pos:     p.pos(n),
				Mutable: isVar,
				IsVar:   isVar,
				Pattern: p.parseTuplePattern(patNode),
				Value:   p.parseExpr(p.w.Field(n, "value")),
			}}
		}
		var out []Stmt
		for i := 0; i < n.ChildCount(); i++ {
			sc := n.Child(i)
			if p.w.Type(sc) != "var_spec" {
				continue
			}
			out = append(out, &LetStmt{
				Pos:     p.pos(sc),
				Mutable: isVar,
				IsVar:   isVar,
				Name:    p.w.Text(p.w.Field(sc, "name")),
				TypeRef: p.parseTypeRef(p.w.Field(sc, "type")),
				Value:   p.parseExpr(p.w.Field(sc, "value")),
			})
		}
		return out
	default:
		if st := p.parseStmt(n); st != nil {
			return []Stmt{st}
		}
		return nil
	}
}

func (p *parser) parseStmt(n *gts.Node) Stmt {
	if n == nil {
		return nil
	}
	switch p.w.Type(n) {
	case "let_stmt", "var_stmt":
		if sts := p.parseStmts(n); len(sts) > 0 {
			return sts[0]
		}
		return nil
	case "assertion_stmt":
		a := &AssertStmt{Pos: p.pos(n), EndPos: p.endPos(n), OriginID: p.origin(n),
			Negated: p.fieldText(n, "kind") == "reject", Expr: p.parseExpr(p.w.Field(n, "expr"))}
		if tail := p.w.ChildByType(n, "assertion_tail"); tail != nil {
			if pat := p.w.Field(tail, "pattern"); pat != nil {
				a.Pattern = p.parseFields(pat)
			} else {
				a.Matcher = p.parseExpr(p.w.Field(tail, "matcher")).(*CallExpr)
			}
		}
		return a
	case "return_stmt":
		return &ReturnStmt{
			Pos:   p.pos(n),
			Value: p.parseExpr(p.w.Field(n, "value")),
		}
	case "fail_stmt":
		return &FailStmt{
			Pos:   p.pos(n),
			Value: p.parseExpr(p.w.Field(n, "value")),
		}
	case "defer_stmt", "errdefer_stmt":
		return &DeferStmt{
			ErrOnly: p.w.Type(n) == "errdefer_stmt",
			Pos:     p.pos(n),
			Body:    p.parseBlock(p.w.Field(n, "body")),
			Expr:    p.parseExpr(p.w.Field(n, "expr")),
		}
	case "arena_stmt":
		return &ArenaStmt{
			Pos:      p.pos(n),
			Name:     p.w.Text(p.w.Field(n, "name")),
			Capacity: p.parseExpr(p.w.Field(n, "capacity")),
			Body:     p.parseBlock(p.w.Field(n, "body")),
		}
	case "rfork_stmt":
		return &RforkStmt{
			Pos:   p.pos(n),
			Flags: p.parseExpr(p.w.Field(n, "flags")),
			Body:  p.parseBlock(p.w.Field(n, "body")),
		}
	case "mount_stmt":
		return &MountStmt{
			Pos:    p.pos(n),
			IsBind: false,
			Source: p.parseExpr(p.w.Field(n, "source")),
			Target: p.parseExpr(p.w.Field(n, "target")),
			Flags:  p.parseExpr(p.w.Field(n, "flags")),
		}
	case "bind_stmt":
		return &MountStmt{
			Pos:    p.pos(n),
			IsBind: true,
			Source: p.parseExpr(p.w.Field(n, "source")),
			Target: p.parseExpr(p.w.Field(n, "target")),
			Flags:  p.parseExpr(p.w.Field(n, "flags")),
		}
	case "while_stmt":
		return &WhileStmt{
			Pos:  p.pos(n),
			Cond: p.parseExpr(p.w.Field(n, "condition")),
			Body: p.parseBlock(p.w.Field(n, "body")),
		}
	case "for_stmt":
		fs := &ForStmt{
			Pos:   p.pos(n),
			Index: p.w.Text(p.w.Field(n, "index")),
			Item:  p.w.Text(p.w.Field(n, "item")),
			Body:  p.parseBlock(p.w.Field(n, "body")),
		}
		if patNode := p.w.Field(n, "pattern"); patNode != nil {
			fs.Pattern = p.parseTuplePattern(patNode)
		}
		if rop := p.w.Field(n, "range_op"); rop != nil {
			fs.IsRange = true
			fs.Inclusive = p.w.Text(rop) == "..="
			fs.Start = p.parseExpr(p.w.Field(n, "start"))
			fs.End = p.parseExpr(p.w.Field(n, "end"))
		} else {
			fs.Iter = p.parseExpr(p.w.Field(n, "iter"))
		}
		return fs
	case "par_for_stmt":
		if lp := p.parseStmt(p.w.Field(n, "loop")); lp != nil {
			if fs, ok := lp.(*ForStmt); ok {
				fs.IsPar = true
				return fs
			}
		}
		return nil
	case "guard_stmt":
		return &GuardStmt{
			Pos:  p.pos(n),
			Cond: p.parseExpr(p.w.Field(n, "condition")),
			Else: p.parseBlock(p.w.Field(n, "alternative")),
		}
	case "break_stmt":
		return &BreakStmt{Pos: p.pos(n)}
	case "continue_stmt":
		return &ContinueStmt{Pos: p.pos(n)}
	case "assign_stmt":
		return &AssignStmt{
			Pos:    p.pos(n),
			Target: p.parseExpr(p.w.Field(n, "target")),
			Op:     p.w.Text(p.w.Field(n, "operator")),
			Value:  p.parseExpr(p.w.Field(n, "value")),
		}
	case "send_stmt":
		return &SendStmt{
			Pos:     p.pos(n),
			Channel: p.parseExpr(p.w.Field(n, "channel")),
			Value:   p.parseExpr(p.w.Field(n, "value")),
		}
	case "alt_stmt":
		as := &AltStmt{Pos: p.pos(n)}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if p.w.Type(c) == "alt_arm" {
				arm := AltArm{
					Pos:  p.pos(c),
					Body: p.parseBlock(p.w.Field(c, "body")),
				}
				if bnd := p.w.Field(c, "binding"); bnd != nil {
					arm.IsRecv = true
					arm.Binding = p.w.Text(bnd)
					arm.Channel = p.parseExpr(p.w.Field(c, "channel"))
				} else if td := p.w.Field(c, "timeout_dur"); td != nil {
					arm.IsTimeout = true
					arm.TimeoutDur = p.parseExpr(td)
				} else if val := p.w.Field(c, "value"); val != nil {
					arm.IsSend = true
					arm.Channel = p.parseExpr(p.w.Field(c, "channel"))
					arm.Value = p.parseExpr(val)
				} else {
					arm.IsDefault = true
				}
				as.Arms = append(as.Arms, arm)
			}
		}
		return as
	case "if_expr":
		return p.parseIfExpr(n)
	case "match_expr":
		return p.parseMatchExpr(n)
	case "par_expr":
		return &ParExpr{Pos: p.pos(n), Body: p.parseBlock(p.w.Field(n, "body"))}
	case "block":
		return p.parseBlock(n)
	case "expr_stmt":
		return &ExprStmt{Pos: p.pos(n), Expr: p.parseExpr(p.w.Field(n, "expr"))}
	default:
		return nil
	}
}

func (p *parser) parseTuplePattern(n *gts.Node) *TuplePattern {
	if n == nil {
		return nil
	}
	tp := &TuplePattern{Pos: p.pos(n)}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c.IsNamed() && p.w.Type(c) != "comment" {
			tp.Names = append(tp.Names, p.w.Text(c))
		}
	}
	return tp
}

func (p *parser) parseIfExpr(n *gts.Node) *IfExpr {
	ie := &IfExpr{
		Pos:  p.pos(n),
		Cond: p.parseExpr(p.w.Field(n, "condition")),
		Then: p.parseBlock(p.w.Field(n, "consequence")),
	}
	if alt := p.w.Field(n, "alternative"); alt != nil {
		if p.w.Type(alt) == "if_expr" {
			ie.Else = p.parseIfExpr(alt)
		} else {
			ie.Else = p.parseBlock(alt)
		}
	}
	return ie
}

func (p *parser) parseMatchExpr(n *gts.Node) *MatchExpr {
	me := &MatchExpr{
		Pos:       p.pos(n),
		Scrutinee: p.parseExpr(p.w.Field(n, "scrutinee")),
	}
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if p.w.Type(c) == "match_arm" {
			arm := MatchArm{
				Pos:     p.pos(c),
				Pattern: p.parsePattern(p.w.Field(c, "pattern")),
				Guard:   p.parseExpr(p.w.Field(c, "guard")),
			}
			// Value can be block or non-block expr (field "value" may wrap block or expr)
			if valNode := p.w.Field(c, "value"); valNode != nil {
				if p.w.Type(valNode) == "block" {
					arm.Block = p.parseBlock(valNode)
				} else {
					arm.Expr = p.parseExpr(valNode)
				}
			} else {
				// Fallback scan after =>
				seenArrow := false
				for j := 0; j < c.ChildCount(); j++ {
					ch := c.Child(j)
					if p.w.Text(ch) == "=>" {
						seenArrow = true
						continue
					}
					if seenArrow && ch.IsNamed() {
						if p.w.Type(ch) == "block" {
							arm.Block = p.parseBlock(ch)
						} else {
							arm.Expr = p.parseExpr(ch)
						}
						break
					}
				}
			}
			me.Arms = append(me.Arms, arm)
		}
	}
	return me
}

func (p *parser) parsePattern(n *gts.Node) MatchPattern {
	if n == nil {
		return MatchPattern{Kind: "wildcard"}
	}
	switch p.w.Type(n) {
	case "wildcard_pattern":
		return MatchPattern{Pos: p.pos(n), Kind: "wildcard"}
	case "or_pattern":
		mp := MatchPattern{Pos: p.pos(n), Kind: "or"}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.IsNamed() {
				sub := p.parsePattern(c)
				if sub.Kind == "or" {
					mp.Alts = append(mp.Alts, sub.Alts...)
				} else {
					mp.Alts = append(mp.Alts, sub)
				}
			}
		}
		return mp
	case "variant_pattern":
		mp := MatchPattern{Pos: p.pos(n), Kind: "variant"}
		vNode := p.w.Field(n, "variant")
		if vNode != nil {
			if p.w.Type(vNode) == "dot_enum_expr" {
				mp.EnumName = ""
				mp.Variant = p.w.Text(p.w.Field(vNode, "variant"))
			} else {
				mp.EnumName = p.w.Text(p.w.Field(vNode, "scope"))
				mp.Variant = p.w.Text(p.w.Field(vNode, "name"))
			}
		}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == vNode {
				continue
			}
			if !c.IsNamed() {
				if p.w.Text(c) == "{" {
					mp.Record = true
				}
				continue
			}
			if p.w.Type(c) == "identifier" {
				mp.Bindings = append(mp.Bindings, p.w.Text(c))
			} else if p.w.Type(c) == "wildcard_pattern" {
				mp.Bindings = append(mp.Bindings, "_")
			}
		}
		return mp
	case "identifier":
		return MatchPattern{Pos: p.pos(n), Kind: "ident", Ident: p.w.Text(n)}
	default:
		return MatchPattern{Pos: p.pos(n), Kind: "lit", Lit: p.parseExpr(n)}
	}
}

func (p *parser) parseExpr(n *gts.Node) Expr {
	if n == nil {
		return nil
	}
	switch p.w.Type(n) {
	case "identifier":
		return &IdentExpr{Pos: p.pos(n), Name: p.w.Text(n)}
	case "dot_enum_expr":
		return &DotEnumExpr{Pos: p.pos(n), Variant: p.w.Text(p.w.Field(n, "variant"))}
	case "scoped_identifier":
		return &ScopedIdentExpr{
			Pos:   p.pos(n),
			Scope: strings.ReplaceAll(p.w.Text(p.w.Field(n, "scope")), ".", "::"),
			Name:  p.w.Text(p.w.Field(n, "name")),
		}
	case "int_literal":
		raw := p.w.Text(n)
		lo, hi, suf, ok := ParseIntLiteral128(raw)
		if !ok {
			p.addErr(n, "KD2401", fmt.Sprintf("integer literal %q exceeds 128-bit range", raw), "use a literal that fits in u128")
		}
		return &IntLitExpr{Pos: p.pos(n), Raw: raw, Val: lo, Hi: hi, Suffix: suf}
	case "float_literal":
		raw := p.w.Text(n)
		v, suf := parseFloatLiteral(raw)
		return &FloatLitExpr{Pos: p.pos(n), Raw: raw, Val: v, Suffix: suf}
	case "unit_literal":
		raw := p.w.Text(n)
		val, ty, ok := ir.ParseUnitLiteral(raw)
		if !ok {
			p.addErr(n, "KD1003", fmt.Sprintf("invalid physical unit literal %q", raw), "use e.g. 10ms, 64KiB, $2.50")
		}
		return &UnitLitExpr{Pos: p.pos(n), Raw: raw, Val: val, Ty: ty}
	case "multiline_string_literal":
		raw := p.w.Text(n)
		return &StringLitExpr{Pos: p.pos(n), Raw: raw, Val: p.unquoteMultilineString(n, raw), IsBytes: false}
	case "string_literal":
		raw := p.w.Text(n)
		return &StringLitExpr{Pos: p.pos(n), Raw: raw, Val: unquoteString(raw), IsBytes: false}
	case "byte_string_literal":
		raw := p.w.Text(n)
		inner := strings.TrimPrefix(raw, "b")
		return &StringLitExpr{Pos: p.pos(n), Raw: raw, Val: unquoteString(inner), IsBytes: true}
	case "bool_literal":
		return &BoolLitExpr{Pos: p.pos(n), Val: p.w.Text(n) == "true"}
	case "null_literal":
		return &NullLitExpr{Pos: p.pos(n), Raw: p.w.Text(n)}
	case "unary_expr":
		operand := p.w.Field(n, "operand")
		var opBuf strings.Builder
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == operand {
				break
			}
			if p.w.Type(c) == "comment" {
				continue
			}
			opBuf.WriteString(strings.TrimSpace(p.w.Text(c)))
		}
		return &UnaryExpr{
			Pos:     p.pos(n),
			Op:      opBuf.String(),
			Operand: p.parseExpr(operand),
		}
	case "binary_expr":
		return &BinaryExpr{
			Pos:   p.pos(n),
			Op:    p.w.Text(p.w.Field(n, "operator")),
			Left:  p.parseExpr(p.w.Field(n, "left")),
			Right: p.parseExpr(p.w.Field(n, "right")),
		}
	case "cast_expr":
		return &CastExpr{
			Pos:     p.pos(n),
			Value:   p.parseExpr(p.w.Field(n, "value")),
			TypeRef: p.parseTypeRef(p.w.Field(n, "type")),
		}
	case "call_expr":
		callee := p.w.Field(n, "callee")
		ce := &CallExpr{Pos: p.pos(n), Callee: p.parseExpr(callee)}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == callee || !c.IsNamed() || p.w.Type(c) == "comment" {
				continue
			}
			ce.Args = append(ce.Args, p.parseExpr(c))
		}
		return ce
	case "field_expr":
		return &FieldExpr{
			Pos:    p.pos(n),
			Target: p.parseExpr(p.w.Field(n, "target")),
			Field:  p.w.Text(p.w.Field(n, "field")),
		}
	case "index_expr":
		return &IndexExpr{
			Pos:    p.pos(n),
			Target: p.parseExpr(p.w.Field(n, "target")),
			Index:  p.parseExpr(p.w.Field(n, "index")),
		}
	case "slice_expr":
		return &SliceExpr{
			Pos:    p.pos(n),
			Target: p.parseExpr(p.w.Field(n, "target")),
			Start:  p.parseExpr(p.w.Field(n, "start")),
			End:    p.parseExpr(p.w.Field(n, "end")),
		}
	case "try_expr":
		return &TryExpr{
			Pos:     p.pos(n),
			Operand: p.parseExpr(p.w.Field(n, "operand")),
		}
	case "recv_expr":
		return &RecvExpr{
			Pos:     p.pos(n),
			Channel: p.parseExpr(p.w.Field(n, "channel")),
		}
	case "chan_expr":
		return &ChanExpr{
			Pos:      p.pos(n),
			ElemType: p.parseTypeRef(p.w.Field(n, "elem")),
			Capacity: p.parseExpr(p.w.Field(n, "capacity")),
		}
	case "struct_literal":
		sl := &StructLitExpr{
			Pos:      p.pos(n),
			TypeName: p.w.Text(p.w.Field(n, "type")),
		}
		sl.Fields = p.parseFields(n)
		return sl
	case "array_literal":
		al := &ArrayLitExpr{Pos: p.pos(n)}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.IsNamed() && p.w.Type(c) != "comment" {
				al.Elems = append(al.Elems, p.parseExpr(c))
			}
		}
		return al
	case "tuple_expr":
		te := &TupleExpr{Pos: p.pos(n)}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c.IsNamed() && p.w.Type(c) != "comment" {
				te.Elems = append(te.Elems, p.parseExpr(c))
			}
		}
		return te
	case "lambda_expr":
		le := &LambdaExpr{Pos: p.pos(n)}
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if !c.IsNamed() || p.w.Type(c) == "comment" {
				continue
			}
			if p.w.Type(c) == "lambda_param" {
				le.Params = append(le.Params, ParamDecl{
					Pos:     p.pos(c),
					Name:    p.w.Text(p.w.Field(c, "name")),
					TypeRef: p.parseTypeRef(p.w.Field(c, "type")),
				})
				continue
			}
			if p.w.Type(c) == "block" {
				le.Body = p.parseBlock(c)
			} else {
				le.Expr = p.parseExpr(c)
			}
		}
		return le
	case "paren_expr":
		return &ParenExpr{Pos: p.pos(n), Inner: p.parseExpr(p.w.Field(n, "inner"))}
	case "if_expr":
		return p.parseIfExpr(n)
	case "match_expr":
		return p.parseMatchExpr(n)
	case "par_expr":
		return &ParExpr{Pos: p.pos(n), Body: p.parseBlock(p.w.Field(n, "body"))}
	case "at_expr":
		return &IntrinsicExpr{
			Pos:      p.pos(n),
			Kind:     "at",
			TypeName: p.w.Text(p.w.Field(n, "type")),
			Arg:      p.parseExpr(p.w.Field(n, "addr")),
		}
	case "sizeof_expr":
		return &IntrinsicExpr{
			Pos:     p.pos(n),
			Kind:    "sizeof",
			TypeRef: p.parseTypeRef(p.w.Field(n, "type")),
		}
	case "offsetof_expr":
		return &IntrinsicExpr{
			Pos:      p.pos(n),
			Kind:     "offsetof",
			TypeName: p.w.Text(p.w.Field(n, "type")),
			Field:    p.w.Text(p.w.Field(n, "field")),
		}
	case "bytes_expr":
		return &IntrinsicExpr{
			Pos:    p.pos(n),
			Kind:   "bytes",
			StrVal: unquoteString(p.w.Text(p.w.Field(n, "value"))),
		}
	case "mdpp_expr":
		srcNode := p.w.Field(n, "source")
		raw := p.w.Text(srcNode)
		val := unquoteString(raw)
		if p.w.Type(srcNode) == "multiline_string_literal" {
			val = p.unquoteMultilineString(srcNode, raw)
		}
		return &IntrinsicExpr{
			Pos:    p.pos(n),
			Kind:   "mdpp",
			StrVal: val,
		}
	case "mdpp_file_expr":
		return &IntrinsicExpr{
			Pos:        p.pos(n),
			Kind:       "mdpp_file",
			StrVal:     unquoteString(p.w.Text(p.w.Field(n, "path"))),
			SourceFile: p.filename,
		}
	case "embed_bytes_expr":
		return &IntrinsicExpr{
			Pos:        p.pos(n),
			Kind:       "embed_bytes",
			StrVal:     unquoteString(p.w.Text(p.w.Field(n, "path"))),
			SourceFile: p.filename,
		}
	case "embed_str_expr":
		return &IntrinsicExpr{
			Pos:        p.pos(n),
			Kind:       "embed_str",
			StrVal:     unquoteString(p.w.Text(p.w.Field(n, "path"))),
			SourceFile: p.filename,
		}
	default:
		return nil
	}
}

// ParseIntLiteral128 parses a decimal, 0x-hex, or 0b-binary integer literal
// (with optional underscores and integer type suffix) into little-endian
// 128-bit limbs (lo, hi). Returns ok=false on overflow past 2^128-1 or invalid syntax.
func ParseIntLiteral128(raw string) (lo, hi uint64, suffix string, ok bool) {
	s := strings.ReplaceAll(raw, "_", "")
	suffixes := []string{"usize", "isize", "u128", "i128", "u64", "i64", "u32", "i32", "u16", "i16", "u8", "i8"}
	for _, candidate := range suffixes {
		if strings.HasSuffix(s, candidate) && len(s) > len(candidate) {
			suffix = candidate
			s = strings.TrimSuffix(s, candidate)
			break
		}
	}
	base := uint64(10)
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		base = 16
		s = s[2:]
	} else if strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") {
		base = 2
		s = s[2:]
	}
	if s == "" {
		return 0, 0, suffix, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint64(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint64(c-'A') + 10
		default:
			return 0, 0, suffix, false
		}
		if d >= base {
			return 0, 0, suffix, false
		}
		// Multiply (hi, lo) by base and add d with 128-bit overflow check.
		loMul := lo * base
		hiCarry := uint64(0)
		if base == 16 {
			hiCarry = lo >> 60
		} else if base == 2 {
			hiCarry = lo >> 63
		} else {
			// Exact high word of lo * 10.
			hiCarry = mulHi64(lo, base)
		}
		if hi > (^uint64(0))/base {
			return 0, 0, suffix, false
		}
		newHi := hi*base + hiCarry
		if newHi < hi*base {
			return 0, 0, suffix, false
		}
		newLo := loMul + d
		if newLo < loMul {
			if newHi == ^uint64(0) {
				return 0, 0, suffix, false
			}
			newHi++
		}
		lo = newLo
		hi = newHi
	}
	return lo, hi, suffix, true
}

func mulHi64(a, b uint64) uint64 {
	al, ah := a&0xffffffff, a>>32
	bl, bh := b&0xffffffff, b>>32
	mid := ah*bl + ((al * bl) >> 32)
	return ah*bh + (mid >> 32) + (((mid & 0xffffffff) + al*bh) >> 32)
}

func parseIntLiteral(raw string) (uint64, string) {
	lo, hi, suf, ok := ParseIntLiteral128(raw)
	if !ok || hi != 0 {
		return 0, suf
	}
	return lo, suf
}

func parseFloatLiteral(raw string) (float64, string) {
	return parseFloatAt(raw, 64)
}

// Parse the original decimal at the chosen precision. Using the f64
// value first can erase a digit that breaks a tie between two f32s.
func (e *FloatLitExpr) valueAt(t ir.Type) float64 {
	if t.Kind == ir.TypeF32 && e.Raw != "" {
		v, _ := parseFloatAt(e.Raw, 32)
		return v
	}
	return ir.RoundFloat(e.Val, t)
}

func parseFloatAt(raw string, bits int) (float64, string) {
	s := strings.ReplaceAll(raw, "_", "")
	suf := ""
	if strings.HasSuffix(s, "f32") {
		suf = "f32"
		s = strings.TrimSuffix(s, "f32")
	} else if strings.HasSuffix(s, "f64") {
		suf = "f64"
		s = strings.TrimSuffix(s, "f64")
	}
	v, _ := strconv.ParseFloat(s, bits)
	return v, suf
}

func isHorizWS(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return true
}

func (p *parser) unquoteMultilineString(n *gts.Node, raw string) string {
	if len(raw) < 6 || !strings.HasPrefix(raw, `"""`) || !strings.HasSuffix(raw, `"""`) {
		return raw
	}
	inner := raw[3 : len(raw)-3]
	if strings.HasPrefix(inner, "\r\n") {
		inner = inner[2:]
	} else if strings.HasPrefix(inner, "\n") {
		inner = inner[1:]
	}
	lastNL := strings.LastIndexByte(inner, '\n')
	if lastNL < 0 {
		if !isHorizWS(inner) {
			p.addErr(n, "KD1001", "closing `\"\"\"` of multi-line string literal must be on its own line",
				"move closing `\"\"\"` onto a new line with matching indentation")
		}
		return ""
	}
	prefix := inner[lastNL+1:]
	if !isHorizWS(prefix) {
		p.addErr(n, "KD1001", "closing `\"\"\"` of multi-line string literal must be on its own line",
			"move closing `\"\"\"` onto a new line with matching indentation")
		return unescapeStringBody(strings.ReplaceAll(inner, "\r\n", "\n"))
	}
	body := strings.TrimSuffix(inner[:lastNL], "\r")
	if body == "" {
		return ""
	}
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if isHorizWS(line) {
			lines[i] = ""
			continue
		}
		if !strings.HasPrefix(line, prefix) {
			p.addErr(n, "KD1001", fmt.Sprintf("insufficient indentation on line %d of multi-line string literal", i+1),
				"indent every non-empty line at least as far as the closing `\"\"\"`")
			lines[i] = line
			continue
		}
		lines[i] = line[len(prefix):]
	}
	return unescapeStringBody(strings.Join(lines, "\n"))
}

func unquoteString(raw string) string {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return raw
	}
	return unescapeStringBody(raw[1 : len(raw)-1])
}

func unescapeStringBody(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '0':
				b.WriteByte(0)
			case '\\':
				b.WriteByte('\\')
			case '"':
				b.WriteByte('"')
			case 'x':
				if i+2 < len(s) {
					if v, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
						b.WriteByte(byte(v))
						i += 2
						continue
					}
				}
				b.WriteString(`\x`)
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
