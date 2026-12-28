package entity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type MergeOptions struct {
	AllowCapWidening bool
}

type ConflictKind string

const (
	ConflictBody               ConflictKind = "body"
	ConflictSignature          ConflictKind = "signature"
	ConflictDeleteModify       ConflictKind = "delete_modify"
	ConflictWireLayout         ConflictKind = "wire_layout"
	ConflictCapabilityWidening ConflictKind = "capability_widening"
	ConflictMove               ConflictKind = "move"
	ConflictDoc                ConflictKind = "doc"
)

type EntityConflict struct {
	ID     string       `json:"id"`
	Kind   ConflictKind `json:"kind"`
	Detail string       `json:"detail,omitempty"`
}

type MergeResult struct {
	Clean     bool             `json:"clean"`
	Merged    []byte           `json:"-"`
	Conflicts []EntityConflict `json:"conflicts"`
}

// MarshalJSON keeps Kuda source readable in both CLI and MCP responses.
func (r MergeResult) MarshalJSON() ([]byte, error) {
	type result MergeResult
	return json.Marshal(struct {
		result
		Merged string `json:"merged"`
	}{result(r), string(r.Merged)})
}

type PackageResult struct {
	Files     map[string][]byte
	Clean     bool
	Conflicts []EntityConflict
}

// Merge3 uses base as the set of observed declarations and members. Absence
// from a descendant only removes identities present in that ancestor.
func Merge3(base, ours, theirs []byte, opts MergeOptions) (*MergeResult, error) {
	return mergeFile(base, ours, theirs, opts, true)
}

func mergeFile(base, a, b []byte, opts MergeOptions, three bool) (*MergeResult, error) {
	const name = "input.kd"
	var orig map[string][]byte
	if three {
		orig = map[string][]byte{name: base}
	}
	r, err := mergePackage(orig, map[string][]byte{name: a}, map[string][]byte{name: b}, opts, three)
	if err != nil {
		return nil, err
	}
	out := r.Files[name]
	if !three && bytes.Equal(a, b) && r.Clean {
		out = bytes.Clone(a)
	}
	return &MergeResult{r.Clean, out, r.Conflicts}, nil
}

// MergePackage resolves the owning file independently from entity content.
// This allows a change to follow a move without duplicating the declaration.
func MergePackage(baseFiles, oursFiles, theirsFiles map[string][]byte, opts MergeOptions) (*PackageResult, error) {
	return mergePackage(baseFiles, oursFiles, theirsFiles, opts, true)
}

type snapshot struct {
	files map[string]*FileModel
	decls map[string]*DeclEntity
	pkg   string
}

func load(files map[string][]byte) (*snapshot, error) {
	s := &snapshot{files: map[string]*FileModel{}, decls: map[string]*DeclEntity{}}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		m, err := Extract(name, files[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if !m.implicit || len(m.Decls) > 0 || len(m.Imports) > 0 {
			if s.pkg != "" && s.pkg != m.Package {
				return nil, fmt.Errorf("mixed packages %s and %s", s.pkg, m.Package)
			}
			s.pkg = m.Package
		}
		s.files[name] = m
		for i := range m.Decls {
			d := &m.Decls[i]
			if prev := s.decls[d.ID]; prev != nil {
				return nil, fmt.Errorf("duplicate %s in %s and %s", d.ID, prev.File, name)
			}
			s.decls[d.ID] = d
		}
	}
	return s, nil
}

type merger struct {
	opts      MergeOptions
	three     bool
	conflicts []EntityConflict
}

func (m *merger) conflict(id string, kind ConflictKind, detail string) {
	m.conflicts = append(m.conflicts, EntityConflict{id, kind, detail})
}

// Scalars have no safe join for divergent edits. With no ancestor, missing
// metadata (such as a doc comment) is the bottom element.
func (m *merger) scalar(id string, kind ConflictKind, base, a, b string) string {
	switch {
	case a == b || b == base:
		return a
	case a == base:
		return b
	}
	m.conflict(id, kind, "")
	return a
}

func (m *merger) permissions(id string, base, a, b DeclEntity) {
	if m.opts.AllowCapWidening {
		return
	}
	var paths []string
	if m.three {
		paths = union(Widenings(base, a), Widenings(base, b))
	} else {
		paths = union(Widenings(a, b), Widenings(b, a))
	}
	if len(paths) > 0 {
		m.conflict(id, ConflictCapabilityWidening, strings.Join(paths, ", "))
	}
}

func (m *merger) node(base, a, b *DeclEntity) *DeclEntity {
	var old DeclEntity
	if base != nil {
		old = *base
	}
	if a == nil || b == nil {
		remaining := a
		if remaining == nil {
			remaining = b
		}
		if remaining == nil {
			return nil
		}
		if base != nil {
			if remaining.source(false, "") == old.source(false, "") && remaining.File == old.File {
				return nil
			}
			m.conflict(old.ID, ConflictDeleteModify, "")
		}
		return remaining
	}
	if a.source(false, "") == b.source(false, "") {
		return a
	}
	d := *a
	d.Doc = m.scalar(d.ID, ConflictDoc, old.Doc, a.Doc, b.Doc)
	d.trailer = m.scalar(d.ID, ConflictDoc, old.trailer, a.trailer, b.trailer)
	d.Header = m.scalar(d.ID, ConflictSignature, old.Header, a.Header, b.Header)
	attrs := m.scalar(d.ID, ConflictSignature, otherAttrs(old.Attrs), otherAttrs(a.Attrs), otherAttrs(b.Attrs))
	d.Attrs = nil
	if attrs != "" {
		d.Attrs = strings.Split(attrs, "\n")
	}
	d.Derives = union(a.Derives, b.Derives)
	if len(d.Derives) > 0 {
		d.Attrs = append(d.Attrs, "@derive("+strings.Join(d.Derives, ", ")+")")
	}
	d.Uses = mergeUses(old.Uses, a.Uses, b.Uses, m.three)
	if a.Members == nil {
		// A forward declaration and a definition differ in body presence.
		if base == nil && (a.Body == "") != (b.Body == "") {
			m.conflict(d.ID, ConflictBody, "")
		} else {
			d.Body = m.scalar(d.ID, ConflictBody, old.Body, a.Body, b.Body)
		}
		return &d
	}
	order, ok := memberOrder(old, *a, *b)
	if !ok {
		m.conflict(d.ID, ConflictWireLayout, "")
		return a
	}
	orig, left, right := byName(old.Members), byName(a.Members), byName(b.Members)
	d.Members = []DeclEntity{}
	for _, name := range order {
		if member := m.node(orig[name], left[name], right[name]); member != nil {
			d.Members = append(d.Members, *member)
		}
	}
	return &d
}

func markers(a, b string) string {
	part := func(s string) string {
		if s == "" {
			return ""
		}
		return strings.TrimRight(s, "\n") + "\n"
	}
	return "<<<<<<< ours\n" + part(a) + "=======\n" + part(b) + ">>>>>>> theirs"
}

func source(d *DeclEntity) string {
	if d == nil {
		return ""
	}
	return d.source(false, "")
}

func value(d *DeclEntity) DeclEntity {
	if d == nil {
		return DeclEntity{}
	}
	return *d
}

func keys[T any](sets ...map[string]T) []string {
	all := map[string]bool{}
	for _, s := range sets {
		for k := range s {
			all[k] = true
		}
	}
	return slices.Sorted(maps.Keys(all))
}

func mergePackage(baseFiles, aFiles, bFiles map[string][]byte, opts MergeOptions, three bool) (*PackageResult, error) {
	base, err := load(baseFiles)
	if err != nil {
		return nil, fmt.Errorf("base: %w", err)
	}
	a, err := load(aFiles)
	if err != nil {
		return nil, fmt.Errorf("ours: %w", err)
	}
	b, err := load(bFiles)
	if err != nil {
		return nil, fmt.Errorf("theirs: %w", err)
	}
	pkg := ""
	for _, s := range []*snapshot{base, a, b} {
		if s.pkg == "" {
			continue
		}
		if pkg != "" && pkg != s.pkg {
			return nil, fmt.Errorf("cannot merge packages %s and %s", pkg, s.pkg)
		}
		pkg = s.pkg
	}
	m := merger{opts: opts, three: three, conflicts: []EntityConflict{}}
	files := map[string]*FileModel{}
	conflicted := map[string]bool{}
	for _, file := range keys(a.files, b.files) {
		old, x, y := base.files[file], a.files[file], b.files[file]
		if old == nil {
			old = &FileModel{}
		}
		if x == nil {
			x = y
		}
		if y == nil {
			y = x
		}
		start := len(m.conflicts)
		meta := func(o, l, r string) string {
			before := len(m.conflicts)
			v := m.scalar(file, ConflictDoc, o, l, r)
			if len(m.conflicts) > before {
				return markers(l, r)
			}
			return v
		}
		files[file] = &FileModel{
			Package: pkg, implicit: x.implicit && y.implicit,
			PkgDoc:  meta(old.PkgDoc, x.PkgDoc, y.PkgDoc),
			Shebang: meta(old.Shebang, x.Shebang, y.Shebang),
			Trailer: meta(old.Trailer, x.Trailer, y.Trailer),
			Imports: unionImports(old.Imports, x.Imports, y.Imports, meta),
		}
		conflicted[file] = len(m.conflicts) > start
	}
	for _, id := range keys(base.decls, a.decls, b.decls) {
		old, x, y := base.decls[id], a.decls[id], b.decls[id]
		start := len(m.conflicts)
		d := m.node(old, x, y)
		if d == nil {
			continue
		}
		// Check permissions even when the sides agree or one side is absent.
		m.permissions(id, value(old), value(x), value(y))
		file := d.File
		if x != nil && y != nil {
			file = m.scalar(id, ConflictMove, value(old).File, x.File, y.File)
		}
		if len(m.conflicts) > start {
			conflicted[file] = true
			d = &DeclEntity{ID: id, Header: markers(source(x), source(y))}
		}
		files[file].Decls = append(files[file].Decls, *d)
	}
	result := &PackageResult{Files: map[string][]byte{}, Conflicts: m.conflicts, Clean: len(m.conflicts) == 0}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f := files[name]
		if base.files[name] != nil && (a.files[name] == nil || b.files[name] == nil) && len(f.Decls) == 0 && !conflicted[name] {
			continue
		}
		if conflicted[name] {
			result.Files[name] = f.render()
		} else {
			out, err := Render(f)
			if err != nil {
				return nil, fmt.Errorf("render %s: %w", name, err)
			}
			result.Files[name] = out
		}
	}
	return result, nil
}
