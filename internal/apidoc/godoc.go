// Package apidoc extracts truth-first cross-file GoDoc documentation from Kuda
// (.kd) sources, resolves [Symbol] cross-references across packages and the
// embedded std.* / x.* catalog, and provides the offline agent-first API
// reference served by `kuda api`, `kuda doc`, LSP hover, and MCP.
//
// This package imports only the Go standard library plus frontend, stdlib, and
// x. It must never import gotreesitter/grammars or internal/mdppdoc.
package apidoc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/frontend"
)

// DocRef is a resolved [Symbol] cross-reference link found inside a GoDoc comment.
type DocRef struct {
	Raw       string `json:"raw"`
	Package   string `json:"package"`
	Symbol    string `json:"symbol"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Signature string `json:"signature,omitempty"`
	Summary   string `json:"summary,omitempty"`
}

// MemberDoc documents a struct field, enum variant, cap entry, or capability verb.
type MemberDoc struct {
	Name      string `json:"name"`
	Type      string `json:"type,omitempty"`
	Signature string `json:"signature"`
	Line      int    `json:"line"`
	Summary   string `json:"summary,omitempty"`
	Doc       string `json:"doc,omitempty"`
}

// SymbolDoc documents one Kuda declaration with compiler-extracted facts first.
type SymbolDoc struct {
	Kind       string       `json:"kind"`
	Name       string       `json:"name"`
	Package    string       `json:"package"`
	Signature  string       `json:"signature"`
	Attrs      []string     `json:"attrs,omitempty"`
	Uses       []string     `json:"uses,omitempty"`
	Fields     []MemberDoc  `json:"fields,omitempty"`
	Variants   []MemberDoc  `json:"variants,omitempty"`
	Methods    []*SymbolDoc `json:"methods,omitempty"`
	File       string       `json:"file"`
	Line       int          `json:"line"`
	Summary    string       `json:"summary,omitempty"`
	Doc        string       `json:"doc,omitempty"`
	References []DocRef     `json:"references,omitempty"`
}

// PackageDoc merges all .kd files belonging to one Kuda package.
type PackageDoc struct {
	Name    string       `json:"name"`
	Dir     string       `json:"dir,omitempty"`
	Summary string       `json:"summary,omitempty"`
	Doc     string       `json:"doc,omitempty"`
	Files   []string     `json:"files,omitempty"`
	Imports []string     `json:"imports,omitempty"`
	Symbols []*SymbolDoc `json:"symbols,omitempty"`
}

// Workspace holds one or more extracted PackageDocs for cross-package lookup.
type Workspace struct {
	Packages map[string]*PackageDoc
}

// NewWorkspace returns an initialized empty Workspace.
func NewWorkspace() *Workspace {
	return &Workspace{Packages: make(map[string]*PackageDoc)}
}

var docLinkRe = regexp.MustCompile(`\[([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)\]`)

func isDirectiveComment(trimmed string) bool {
	return strings.HasPrefix(trimmed, "kuda:") ||
		strings.HasPrefix(trimmed, "go:") ||
		strings.HasPrefix(trimmed, "nolint:") ||
		strings.HasPrefix(trimmed, "nolint ")
}

func cleanCommentText(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if strings.HasPrefix(t, "///") {
		t = strings.TrimSpace(strings.TrimPrefix(t, "///"))
	} else if strings.HasPrefix(t, "//") {
		t = strings.TrimSpace(strings.TrimPrefix(t, "//"))
	} else if strings.HasPrefix(t, "/*") && strings.HasSuffix(t, "*/") {
		t = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(t, "/*"), "*/"))
	} else {
		return "", false
	}
	if isDirectiveComment(t) {
		return "", false
	}
	return t, true
}

// LeadingDocComment extracts contiguous // or /// comment lines immediately
// preceding 1-indexed line1. Stops at any blank line and skips directive lines
// (//kuda:, //go:, //nolint:).
func LeadingDocComment(src []byte, line1 int) string {
	if len(src) == 0 || line1 <= 1 {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	i := line1 - 2
	if i >= len(lines) {
		i = len(lines) - 1
	}
	var rev []string
	for ; i >= 0; i-- {
		raw := strings.TrimSpace(lines[i])
		if raw == "" {
			break
		}
		if !strings.HasPrefix(raw, "//") {
			break
		}
		txt, ok := cleanCommentText(raw)
		if !ok {
			// Skip directives without breaking contiguous comment blocks.
			continue
		}
		rev = append(rev, txt)
	}
	if len(rev) == 0 {
		return ""
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return strings.TrimSpace(strings.Join(rev, "\n"))
}

// FieldOrVariantDocComment extracts a field or enum variant's doc comment from
// either its contiguous leading comment lines or a trailing inline // comment
// on the same line.
func FieldOrVariantDocComment(src []byte, line1 int) string {
	if len(src) == 0 || line1 <= 0 {
		return ""
	}
	leading := LeadingDocComment(src, line1)
	lines := strings.Split(string(src), "\n")
	inline := ""
	if line1-1 < len(lines) {
		line := lines[line1-1]
		if idx := findInlineComment(line); idx >= 0 {
			if txt, ok := cleanCommentText(line[idx:]); ok && txt != "" {
				inline = txt
			}
		}
	}
	switch {
	case leading != "" && inline != "":
		return leading + "\n" + inline
	case leading != "":
		return leading
	default:
		return inline
	}
}

func findInlineComment(line string) int {
	inStr := false
	for i := 0; i < len(line)-1; i++ {
		c := line[i]
		if inStr {
			if c == '\\' {
				i++
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			continue
		}
		if c == '/' && line[i+1] == '/' {
			return i
		}
	}
	return -1
}

// PackageDocComment extracts the GoDoc comment immediately preceding the
// package / pkg declaration in src.
func PackageDocComment(src []byte) string {
	if len(src) == 0 {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "pkg ") || strings.HasPrefix(t, "package ") {
			return LeadingDocComment(src, i+1)
		}
	}
	return ""
}

func firstSummaryLine(doc string) string {
	doc = strings.TrimSpace(doc)
	if doc == "" {
		return ""
	}
	if nl := strings.IndexByte(doc, '\n'); nl >= 0 {
		doc = doc[:nl]
	}
	doc = strings.TrimSpace(doc)
	if idx := strings.Index(doc, ". "); idx > 0 {
		doc = doc[:idx+1]
	}
	return doc
}

// ExtractDocLinks returns deduplicated [Symbol] cross-reference targets found
// in doc outside inline backtick code spans.
func ExtractDocLinks(doc string) []string {
	if !strings.Contains(doc, "[") {
		return nil
	}
	var b strings.Builder
	inTick := false
	for i := 0; i < len(doc); i++ {
		if doc[i] == '`' {
			inTick = !inTick
			continue
		}
		if !inTick {
			b.WriteByte(doc[i])
		} else {
			b.WriteByte(' ')
		}
	}
	matches := docLinkRe.FindAllStringSubmatch(b.String(), -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	var out []string
	for _, m := range matches {
		target := m[1]
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		out = append(out, target)
	}
	return out
}

func formatAttrs(attrs []frontend.Attr) []string {
	if len(attrs) == 0 {
		return nil
	}
	out := make([]string, 0, len(attrs))
	for _, a := range attrs {
		if len(a.Args) == 0 {
			out = append(out, "@"+a.Name)
			continue
		}
		parts := make([]string, 0, len(a.Args))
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

func formatUses(uses []frontend.UsesDecl) []string {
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

func formatParams(params []frontend.ParamDecl) string {
	parts := make([]string, len(params))
	for i, p := range params {
		mut := ""
		if p.Mutable {
			mut = "mut "
		}
		parts[i] = fmt.Sprintf("%s%s: %s", mut, p.Name, p.TypeRef.String())
	}
	return strings.Join(parts, ", ")
}

func formatTypeParams(tps []string, specs []frontend.TypeParam) string {
	if len(specs) > 0 {
		parts := make([]string, len(specs))
		for i, sp := range specs {
			parts[i] = sp.String()
		}
		return "<" + strings.Join(parts, ", ") + ">"
	}
	if len(tps) > 0 {
		return "<" + strings.Join(tps, ", ") + ">"
	}
	return ""
}

func declDocLine(attrs []frontend.Attr, declLine int) int {
	minLine := declLine
	for _, a := range attrs {
		if a.Pos.Line > 0 && a.Pos.Line < minLine {
			minLine = a.Pos.Line
		}
	}
	return minLine
}

func fnSymbolDoc(pkgName, fileName string, src []byte, fn *frontend.FnDecl, receiverOverride string) *SymbolDoc {
	recvStr := ""
	if fn.Receiver != nil {
		m := ""
		if fn.Receiver.Mutable {
			m = "mut "
		}
		recvStr = fmt.Sprintf("(%s%s: %s) ", m, fn.Receiver.Name, fn.Receiver.TypeRef.String())
	} else if receiverOverride != "" {
		recvStr = fmt.Sprintf("(self: %s) ", receiverOverride)
	}
	tp := formatTypeParams(fn.TypeParams, fn.TypeParamSpecs)
	ret := ""
	if fn.RetType != nil {
		ret = " -> " + fn.RetType.String()
	} else if fn.Fallible {
		ret = " !"
	}
	uses := formatUses(fn.Uses)
	usesStr := ""
	if len(uses) > 0 {
		usesStr = " uses " + strings.Join(uses, ", ")
	}
	doc := LeadingDocComment(src, declDocLine(fn.Attrs, fn.Pos.Line))
	kind := "func"
	if fn.Receiver != nil || receiverOverride != "" {
		kind = "method"
	}
	return &SymbolDoc{
		Kind:      kind,
		Name:      fn.Name,
		Package:   pkgName,
		Signature: fmt.Sprintf("func %s%s%s(%s)%s%s", recvStr, fn.Name, tp, formatParams(fn.Params), ret, usesStr),
		Attrs:     formatAttrs(fn.Attrs),
		Uses:      uses,
		File:      fileName,
		Line:      fn.Pos.Line,
		Summary:   firstSummaryLine(doc),
		Doc:       doc,
	}
}

func baseTypeName(t *frontend.TypeRef) string {
	if t == nil {
		return ""
	}
	s := t.String()
	for _, pfx := range []string{"&mut ", "&", "*mut ", "*"} {
		s = strings.TrimPrefix(s, pfx)
	}
	if idx := strings.IndexByte(s, '<'); idx > 0 {
		s = s[:idx]
	}
	if idx := strings.LastIndexByte(s, '.'); idx >= 0 {
		s = s[idx+1:]
	}
	return strings.TrimSpace(s)
}

// ExtractFile parses a single .kd source buffer into a PackageDoc.
func ExtractFile(filename string, src []byte) (*PackageDoc, error) {
	return ExtractPackage("", map[string][]byte{filename: src})
}

// ExtractPackage parses one or more .kd source buffers belonging to a single
// package, merges declarations, attaches impl/receiver methods onto their target
// struct/enum types across files, and extracts GoDoc comments.
func ExtractPackage(pkgName string, files map[string][]byte) (*PackageDoc, error) {
	names := make([]string, 0, len(files))
	for k := range files {
		names = append(names, k)
	}
	sort.Strings(names)

	pd := &PackageDoc{Name: pkgName, Files: names}
	typeByName := make(map[string]*SymbolDoc)
	importSeen := make(map[string]bool)
	type pendingMethod struct {
		target string
		doc    *SymbolDoc
	}
	var pending []pendingMethod

	for _, fname := range names {
		src := files[fname]
		astFile, diags, err := frontend.Parse(fname, src)
		if err != nil {
			if len(diags) > 0 {
				return nil, fmt.Errorf("parse %s: %w\n%s", fname, err, frontend.RenderDiagnostics(src, diags))
			}
			return nil, fmt.Errorf("parse %s: %w", fname, err)
		}
		if len(diags) > 0 {
			return nil, fmt.Errorf("parse %s:\n%s", fname, frontend.RenderDiagnostics(src, diags))
		}
		if pd.Name == "" && astFile.Package != "" {
			pd.Name = astFile.Package
		}
		if pd.Doc == "" {
			if pdoc := PackageDocComment(src); pdoc != "" {
				pd.Doc = pdoc
				pd.Summary = firstSummaryLine(pdoc)
			}
		}
		for _, imp := range astFile.Imports {
			if imp.Path != "" && !importSeen[imp.Path] {
				importSeen[imp.Path] = true
				pd.Imports = append(pd.Imports, imp.Path)
			}
		}

		for _, d := range astFile.Decls {
			switch x := d.(type) {
			case *frontend.ImportDecl:
				continue
			case *frontend.StructDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				lin := ""
				if x.IsLinear {
					lin = "linear "
				}
				tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
				sd := &SymbolDoc{
					Kind:      "struct",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("%sstruct %s%s", lin, x.Name, tp),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				}
				for _, f := range x.Fields {
					fdoc := FieldOrVariantDocComment(src, f.Pos.Line)
					sd.Fields = append(sd.Fields, MemberDoc{
						Name:      f.Name,
						Type:      f.TypeRef.String(),
						Signature: fmt.Sprintf("%s: %s", f.Name, f.TypeRef.String()),
						Line:      f.Pos.Line,
						Summary:   firstSummaryLine(fdoc),
						Doc:       fdoc,
					})
				}
				pd.Symbols = append(pd.Symbols, sd)
				typeByName[sd.Name] = sd

			case *frontend.EnumDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				lin := ""
				if x.IsLinear {
					lin = "linear "
				}
				tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
				repr := ""
				if x.Repr != "" {
					repr = " : " + x.Repr
				}
				ed := &SymbolDoc{
					Kind:      "enum",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("%senum %s%s%s", lin, x.Name, tp, repr),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				}
				for _, v := range x.Variants {
					vdoc := FieldOrVariantDocComment(src, v.Pos.Line)
					sig := v.Name
					if len(v.TupleTypes) > 0 {
						ts := make([]string, len(v.TupleTypes))
						for i, tt := range v.TupleTypes {
							ts[i] = tt.String()
						}
						sig = fmt.Sprintf("%s(%s)", v.Name, strings.Join(ts, ", "))
					} else if len(v.RecordFields) > 0 {
						fs := make([]string, len(v.RecordFields))
						for i, rf := range v.RecordFields {
							fs[i] = fmt.Sprintf("%s: %s", rf.Name, rf.TypeRef.String())
						}
						sig = fmt.Sprintf("%s { %s }", v.Name, strings.Join(fs, ", "))
					}
					ed.Variants = append(ed.Variants, MemberDoc{
						Name:      v.Name,
						Signature: sig,
						Line:      v.Pos.Line,
						Summary:   firstSummaryLine(vdoc),
						Doc:       vdoc,
					})
				}
				pd.Symbols = append(pd.Symbols, ed)
				typeByName[ed.Name] = ed

			case *frontend.TraitDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
				td := &SymbolDoc{
					Kind:      "trait",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("trait %s%s", x.Name, tp),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				}
				for _, m := range x.Methods {
					td.Methods = append(td.Methods, fnSymbolDoc(pd.Name, fname, src, m, ""))
				}
				pd.Symbols = append(pd.Symbols, td)
				typeByName[td.Name] = td

			case *frontend.ImplDecl:
				target := baseTypeName(x.Target)
				for _, m := range x.Methods {
					md := fnSymbolDoc(pd.Name, fname, src, m, target)
					pending = append(pending, pendingMethod{target: target, doc: md})
				}

			case *frontend.CapDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				at := ""
				if x.MountPath != "" {
					at = fmt.Sprintf(" at %q", x.MountPath)
				}
				cd := &SymbolDoc{
					Kind:      "cap",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("cap %s%s", x.Name, at),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				}
				for _, e := range x.Entries {
					edoc := FieldOrVariantDocComment(src, e.Pos.Line)
					cd.Fields = append(cd.Fields, MemberDoc{
						Name:      e.Name,
						Type:      e.TypeRef.String(),
						Signature: fmt.Sprintf("%s %q: %s %s", e.Kind, e.Name, e.Mode, e.TypeRef.String()),
						Line:      e.Pos.Line,
						Summary:   firstSummaryLine(edoc),
						Doc:       edoc,
					})
				}
				pd.Symbols = append(pd.Symbols, cd)
				typeByName[cd.Name] = cd

			case *frontend.CapabilityDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				cd := &SymbolDoc{
					Kind:      "capability",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("capability %s", x.Name),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				}
				for _, m := range x.Methods {
					mdoc := FieldOrVariantDocComment(src, m.Pos.Line)
					ret := ""
					if m.Ret != nil {
						ret = " -> " + m.Ret.String()
					}
					cd.Fields = append(cd.Fields, MemberDoc{
						Name:      m.Name,
						Signature: fmt.Sprintf("%s(%s)%s", m.Name, formatParams(m.Params), ret),
						Line:      m.Pos.Line,
						Summary:   firstSummaryLine(mdoc),
						Doc:       mdoc,
					})
				}
				pd.Symbols = append(pd.Symbols, cd)
				typeByName[cd.Name] = cd

			case *frontend.TypeAliasDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				tp := formatTypeParams(x.TypeParams, x.TypeParamSpecs)
				rhs := ""
				if x.TypeRef != nil {
					rhs = " = " + x.TypeRef.String()
				}
				pd.Symbols = append(pd.Symbols, &SymbolDoc{
					Kind:      "type",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("type %s%s%s", x.Name, tp, rhs),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				})

			case *frontend.ConstDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				pd.Symbols = append(pd.Symbols, &SymbolDoc{
					Kind:      "const",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("const %s: %s", x.Name, x.TypeRef.String()),
					Attrs:     formatAttrs(x.Attrs),
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				})

			case *frontend.ExternDecl:
				doc := LeadingDocComment(src, declDocLine(x.Attrs, x.Pos.Line))
				ret := ""
				if x.RetType != nil {
					ret = " -> " + x.RetType.String()
				}
				uses := formatUses(x.Uses)
				usesStr := ""
				if len(uses) > 0 {
					usesStr = " uses " + strings.Join(uses, ", ")
				}
				pd.Symbols = append(pd.Symbols, &SymbolDoc{
					Kind:      "extern",
					Name:      x.Name,
					Package:   pd.Name,
					Signature: fmt.Sprintf("extern %q func %s(%s)%s%s", x.ABI, x.Name, formatParams(x.Params), ret, usesStr),
					Attrs:     formatAttrs(x.Attrs),
					Uses:      uses,
					File:      fname,
					Line:      x.Pos.Line,
					Summary:   firstSummaryLine(doc),
					Doc:       doc,
				})

			case *frontend.FnDecl:
				if x.BenchName != "" {
					continue
				}
				md := fnSymbolDoc(pd.Name, fname, src, x, "")
				if x.Receiver != nil {
					pending = append(pending, pendingMethod{target: baseTypeName(x.Receiver.TypeRef), doc: md})
					continue
				}
				pd.Symbols = append(pd.Symbols, md)
			}
		}
	}

	// Attach impl & receiver methods across files to their owning struct/enum/trait.
	for _, pm := range pending {
		if owner, ok := typeByName[pm.target]; ok {
			owner.Methods = append(owner.Methods, pm.doc)
		} else {
			pd.Symbols = append(pd.Symbols, pm.doc)
		}
	}
	sort.Strings(pd.Imports)
	return pd, nil
}

// LoadPath loads a .kd file or directory (including immediate sibling sub-packages
// for cross-package [pkg.Symbol] reference resolution) into a Workspace.
func LoadPath(target string) (*Workspace, *PackageDoc, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, nil, err
	}
	ws := NewWorkspace()
	if !info.IsDir() {
		raw, err := os.ReadFile(target)
		if err != nil {
			return nil, nil, err
		}
		pd, err := ExtractFile(target, raw)
		if err != nil {
			return nil, nil, err
		}
		pd.Dir = filepath.Dir(target)
		ws.Packages[pd.Name] = pd
		ResolveRefs(ws, DefaultCatalog())
		return ws, pd, nil
	}

	primaryFiles, err := readKDDir(target)
	if err != nil {
		return nil, nil, err
	}
	if len(primaryFiles) == 0 {
		return nil, nil, fmt.Errorf("no .kd files found in %s", target)
	}
	primary, err := ExtractPackage("", primaryFiles)
	if err != nil {
		return nil, nil, err
	}
	primary.Dir = target
	ws.Packages[primary.Name] = primary

	// Also load immediate subdirectories containing .kd files so imported local
	// packages resolve [pkg.Symbol] cross-references.
	entries, err := os.ReadDir(target)
	if err == nil {
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			sub := filepath.Join(target, ent.Name())
			subFiles, serr := readKDDir(sub)
			if serr != nil || len(subFiles) == 0 {
				continue
			}
			spd, perr := ExtractPackage("", subFiles)
			if perr != nil || spd.Name == "" {
				continue
			}
			spd.Dir = sub
			ws.Packages[spd.Name] = spd
		}
	}

	ResolveRefs(ws, DefaultCatalog())
	return ws, primary, nil
}

func readKDDir(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte)
	for _, ent := range entries {
		if ent.IsDir() || filepath.Ext(ent.Name()) != ".kd" {
			continue
		}
		p := filepath.Join(dir, ent.Name())
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil, rerr
		}
		out[p] = raw
	}
	return out, nil
}

// ResolveRefs resolves [Symbol], [Type.Member], [pkg.Symbol], [std.mod.Sym],
// and [x.mod.Sym] links in all symbol doc comments inside ws.
func ResolveRefs(ws *Workspace, cat *Catalog) {
	if ws == nil {
		return
	}
	for _, pd := range ws.Packages {
		for _, sym := range pd.Symbols {
			sym.References = resolveSymbolDocRefs(sym.Doc, pd, ws, cat)
			for _, m := range sym.Methods {
				m.References = resolveSymbolDocRefs(m.Doc, pd, ws, cat)
			}
		}
	}
}

func resolveSymbolDocRefs(doc string, cur *PackageDoc, ws *Workspace, cat *Catalog) []DocRef {
	links := ExtractDocLinks(doc)
	if len(links) == 0 {
		return nil
	}
	var out []DocRef
	for _, raw := range links {
		if ref, ok := ResolveLink(raw, cur, ws, cat); ok {
			out = append(out, ref)
		}
	}
	return out
}

// ResolveLink resolves one [raw] doc reference across cur, ws, and cat.
func ResolveLink(raw string, cur *PackageDoc, ws *Workspace, cat *Catalog) (DocRef, bool) {
	// 1. Same package: Symbol or Type.Member.
	if cur != nil {
		if sym, mem, ok := lookupInPackage(cur, raw); ok {
			if mem != nil {
				return DocRef{Raw: raw, Package: cur.Name, Symbol: sym.Name + "." + mem.Name, File: sym.File, Line: mem.Line, Signature: mem.Signature, Summary: mem.Summary}, true
			}
			return DocRef{Raw: raw, Package: cur.Name, Symbol: sym.Name, File: sym.File, Line: sym.Line, Signature: sym.Signature, Summary: sym.Summary}, true
		}
	}
	// 2. Other loaded workspace packages: pkg.Symbol or pkg.Type.Member.
	if ws != nil {
		if pkgName, rest, hasDot := strings.Cut(raw, "."); hasDot {
			if other := ws.Packages[pkgName]; other != nil {
				if sym, mem, ok := lookupInPackage(other, rest); ok {
					if mem != nil {
						return DocRef{Raw: raw, Package: other.Name, Symbol: sym.Name + "." + mem.Name, File: sym.File, Line: mem.Line, Signature: mem.Signature, Summary: mem.Summary}, true
					}
					return DocRef{Raw: raw, Package: other.Name, Symbol: sym.Name, File: sym.File, Line: sym.Line, Signature: sym.Signature, Summary: sym.Summary}, true
				}
			}
			// Fallback: scan any package whose last dot segment matches pkgName.
			for name, other := range ws.Packages {
				if name == pkgName || strings.HasSuffix(name, "."+pkgName) {
					if sym, mem, ok := lookupInPackage(other, rest); ok {
						if mem != nil {
							return DocRef{Raw: raw, Package: other.Name, Symbol: sym.Name + "." + mem.Name, File: sym.File, Line: mem.Line, Signature: mem.Signature, Summary: mem.Summary}, true
						}
						return DocRef{Raw: raw, Package: other.Name, Symbol: sym.Name, File: sym.File, Line: sym.Line, Signature: sym.Signature, Summary: sym.Summary}, true
					}
				}
			}
		}
		// Direct symbol name in sibling packages.
		for _, other := range ws.Packages {
			if other == cur {
				continue
			}
			if sym, mem, ok := lookupInPackage(other, raw); ok {
				if mem != nil {
					return DocRef{Raw: raw, Package: other.Name, Symbol: sym.Name + "." + mem.Name, File: sym.File, Line: mem.Line, Signature: mem.Signature, Summary: mem.Summary}, true
				}
				return DocRef{Raw: raw, Package: other.Name, Symbol: sym.Name, File: sym.File, Line: sym.Line, Signature: sym.Signature, Summary: sym.Summary}, true
			}
		}
	}
	// 3. Embedded std.* and x.* catalog.
	if cat != nil {
		if sym, mem, pd, ok := cat.lookupEmbedded(raw); ok && pd != nil {
			if mem != nil {
				return DocRef{Raw: raw, Package: pd.Name, Symbol: sym.Name + "." + mem.Name, File: sym.File, Line: mem.Line, Signature: mem.Signature, Summary: mem.Summary}, true
			}
			if sym != nil {
				return DocRef{Raw: raw, Package: pd.Name, Symbol: sym.Name, File: sym.File, Line: sym.Line, Signature: sym.Signature, Summary: sym.Summary}, true
			}
			return DocRef{Raw: raw, Package: pd.Name, Symbol: pd.Name, Summary: pd.Summary}, true
		}
	}
	return DocRef{}, false
}

func lookupInPackage(pd *PackageDoc, path string) (*SymbolDoc, *MemberDoc, bool) {
	if pd == nil || path == "" {
		return nil, nil, false
	}
	head, tail, hasDot := strings.Cut(path, ".")
	for _, sym := range pd.Symbols {
		if sym.Name != head {
			continue
		}
		if !hasDot {
			return sym, nil, true
		}
		for i := range sym.Fields {
			if sym.Fields[i].Name == tail {
				return sym, &sym.Fields[i], true
			}
		}
		for i := range sym.Variants {
			if sym.Variants[i].Name == tail {
				return sym, &sym.Variants[i], true
			}
		}
		for _, m := range sym.Methods {
			if m.Name == tail {
				return m, nil, true
			}
		}
		return nil, nil, false
	}
	return nil, nil, false
}

// Lookup resolves query inside pd (supporting Symbol, Type.Field, Type.Method,
// pkg.Symbol, pkg.Type.Member).
func (pd *PackageDoc) Lookup(query string) (*SymbolDoc, *MemberDoc, bool) {
	q := strings.TrimSpace(query)
	if pd == nil || q == "" {
		return nil, nil, false
	}
	if pd.Name != "" && strings.HasPrefix(q, pd.Name+".") {
		q = strings.TrimPrefix(q, pd.Name+".")
	}
	return lookupInPackage(pd, q)
}

// RenderText renders a PackageDoc as truth-first plain text. When compact is
// true, prose doc comments are omitted (signatures/attrs/capabilities only).
func (pd *PackageDoc) RenderText(compact bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "pkg %s", pd.Name)
	if len(pd.Files) > 0 {
		fmt.Fprintf(&b, " (%d file(s))", len(pd.Files))
	}
	b.WriteByte('\n')
	if !compact && pd.Summary != "" {
		fmt.Fprintf(&b, "%s\n", pd.Doc)
	}
	for _, sym := range pd.Symbols {
		b.WriteByte('\n')
		b.WriteString(sym.RenderText(compact))
	}
	return b.String()
}

// RenderText renders a SymbolDoc truth-first. When compact is true, prose doc
// comments and cross-reference prose are omitted.
func (s *SymbolDoc) RenderText(compact bool) string {
	var b strings.Builder
	for _, a := range s.Attrs {
		fmt.Fprintf(&b, "%s\n", a)
	}
	fmt.Fprintf(&b, "%s", s.Signature)
	if s.File != "" && s.Line > 0 {
		fmt.Fprintf(&b, "  // %s:%d", s.File, s.Line)
	}
	b.WriteByte('\n')
	for _, f := range s.Fields {
		fmt.Fprintf(&b, "  %s", f.Signature)
		if !compact && f.Summary != "" {
			fmt.Fprintf(&b, "  // %s", f.Summary)
		}
		b.WriteByte('\n')
	}
	for _, v := range s.Variants {
		fmt.Fprintf(&b, "  %s", v.Signature)
		if !compact && v.Summary != "" {
			fmt.Fprintf(&b, "  // %s", v.Summary)
		}
		b.WriteByte('\n')
	}
	for _, m := range s.Methods {
		fmt.Fprintf(&b, "  %s", m.Signature)
		if !compact && m.Summary != "" {
			fmt.Fprintf(&b, "  // %s", m.Summary)
		}
		b.WriteByte('\n')
	}
	if !compact && s.Doc != "" {
		b.WriteString(s.Doc)
		b.WriteByte('\n')
	}
	if !compact && len(s.References) > 0 {
		b.WriteString("See also:\n")
		for _, ref := range s.References {
			fmt.Fprintf(&b, "  [%s] -> %s (%s:%d)\n", ref.Raw, ref.Signature, ref.File, ref.Line)
		}
	}
	return b.String()
}

// RenderMarkdown renders a PackageDoc as plain Markdown (used by `kuda doc --format=md`).
func (pd *PackageDoc) RenderMarkdown(short bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Package `%s`\n\n", pd.Name)
	if !short && pd.Doc != "" {
		fmt.Fprintf(&b, "%s\n\n", pd.Doc)
	}
	for _, s := range pd.Symbols {
		b.WriteString(s.RenderMarkdown(short))
	}
	return b.String()
}

// RenderMarkdown renders a SymbolDoc as Markdown (compiler facts first).
func (s *SymbolDoc) RenderMarkdown(short bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## `%s` (%s:%d)\n", s.Signature, s.File, s.Line)
	if len(s.Attrs) > 0 {
		fmt.Fprintf(&b, "- Attributes: `%s`\n", strings.Join(s.Attrs, "`, `"))
	}
	if len(s.Uses) > 0 {
		fmt.Fprintf(&b, "- Capabilities (`uses`): `%s`\n", strings.Join(s.Uses, "`, `"))
	}
	if len(s.Fields) > 0 {
		b.WriteString("- Fields:\n")
		for _, f := range s.Fields {
			if !short && f.Summary != "" {
				fmt.Fprintf(&b, "  - `%s` - %s\n", f.Signature, f.Summary)
			} else {
				fmt.Fprintf(&b, "  - `%s`\n", f.Signature)
			}
		}
	}
	if len(s.Variants) > 0 {
		b.WriteString("- Variants:\n")
		for _, v := range s.Variants {
			if !short && v.Summary != "" {
				fmt.Fprintf(&b, "  - `%s` - %s\n", v.Signature, v.Summary)
			} else {
				fmt.Fprintf(&b, "  - `%s`\n", v.Signature)
			}
		}
	}
	if len(s.Methods) > 0 {
		b.WriteString("- Methods:\n")
		for _, m := range s.Methods {
			if !short && m.Summary != "" {
				fmt.Fprintf(&b, "  - `%s` - %s\n", m.Signature, m.Summary)
			} else {
				fmt.Fprintf(&b, "  - `%s`\n", m.Signature)
			}
		}
	}
	if !short && s.Doc != "" {
		fmt.Fprintf(&b, "\n%s\n", s.Doc)
	}
	if !short && len(s.References) > 0 {
		b.WriteString("\nSee also:\n")
		for _, ref := range s.References {
			fmt.Fprintf(&b, "- `[%s]`: `%s` (%s:%d)\n", ref.Raw, ref.Signature, ref.File, ref.Line)
		}
	}
	b.WriteByte('\n')
	return b.String()
}

// RenderMDPP renders a PackageDoc as Markdown++ with fenced `kuda` blocks for
// syntax highlighting in `kuda doc --format=mdpp|html`.
func (pd *PackageDoc) RenderMDPP(short bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Package `%s`\n\n", pd.Name)
	if !short && pd.Doc != "" {
		fmt.Fprintf(&b, "%s\n\n", pd.Doc)
	}
	for _, s := range pd.Symbols {
		fmt.Fprintf(&b, "## `%s` (%s:%d)\n\n", s.Name, s.File, s.Line)
		b.WriteString("```kuda\n")
		for _, a := range s.Attrs {
			fmt.Fprintf(&b, "%s\n", a)
		}
		fmt.Fprintf(&b, "%s\n```\n\n", s.Signature)
		if len(s.Uses) > 0 {
			fmt.Fprintf(&b, "- Capabilities (`uses`): `%s`\n", strings.Join(s.Uses, "`, `"))
		}
		if len(s.Fields) > 0 {
			b.WriteString("- Fields:\n")
			for _, f := range s.Fields {
				if !short && f.Summary != "" {
					fmt.Fprintf(&b, "  - `%s` - %s\n", f.Signature, f.Summary)
				} else {
					fmt.Fprintf(&b, "  - `%s`\n", f.Signature)
				}
			}
		}
		if len(s.Variants) > 0 {
			b.WriteString("- Variants:\n")
			for _, v := range s.Variants {
				if !short && v.Summary != "" {
					fmt.Fprintf(&b, "  - `%s` - %s\n", v.Signature, v.Summary)
				} else {
					fmt.Fprintf(&b, "  - `%s`\n", v.Signature)
				}
			}
		}
		if len(s.Methods) > 0 {
			b.WriteString("- Methods:\n")
			for _, m := range s.Methods {
				if !short && m.Summary != "" {
					fmt.Fprintf(&b, "  - `%s` - %s\n", m.Signature, m.Summary)
				} else {
					fmt.Fprintf(&b, "  - `%s`\n", m.Signature)
				}
			}
		}
		if !short && s.Doc != "" {
			fmt.Fprintf(&b, "\n%s\n", s.Doc)
		}
		if !short && len(s.References) > 0 {
			b.WriteString("\nSee also:\n")
			for _, ref := range s.References {
				fmt.Fprintf(&b, "- `[%s]`: `%s` (%s:%d)\n", ref.Raw, ref.Signature, ref.File, ref.Line)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
