package lsp

import (
	"fmt"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/internal/apidoc"
	"github.com/odvcencio/kuda/ir"
)

type Hover struct {
	Contents MarkupContent `json:"contents"`
	Range    *Range        `json:"range,omitempty"`
}

type ParameterInformation struct {
	Label string `json:"label"`
}

type SignatureInformation struct {
	Label         string                 `json:"label"`
	Documentation *MarkupContent         `json:"documentation,omitempty"`
	Parameters    []ParameterInformation `json:"parameters,omitempty"`
}

type SignatureHelp struct {
	Signatures      []SignatureInformation `json:"signatures"`
	ActiveSignature int                    `json:"activeSignature"`
	ActiveParameter int                    `json:"activeParameter"`
}

type derivedHelperInfo struct {
	name string
	sig  string
}

type builtinSig struct {
	name   string
	params []string
	ret    string
	doc    string
}

var builtinFuncSigs = []builtinSig{
	{name: "println", params: []string{"value: any"}, ret: "void", doc: "Prints value followed by a newline."},
	{name: "print", params: []string{"value: any"}, ret: "void", doc: "Prints value without a trailing newline."},
	{name: "eprintln", params: []string{"value: any"}, ret: "void", doc: "Prints value to stderr followed by a newline."},
	{name: "assert", params: []string{"cond: bool"}, ret: "void", doc: "Fails verification or aborts if condition is false."},
	{name: "assert_eq", params: []string{"got: T", "want: T"}, ret: "void", doc: "Asserts two values are equal."},
	{name: "clunk", params: []string{"fid: Fid"}, ret: "void", doc: "Consumes and closes a linear Plan 9 Fid handle."},
	{name: "some", params: []string{"value: T"}, ret: "?T", doc: "Wraps a value into an optional ?T."},
	{name: "len", params: []string{"slice: []T"}, ret: "usize", doc: "Returns the element length of a slice, array, or string."},
	{name: "min", params: []string{"a: T", "b: T"}, ret: "T", doc: "Returns the smaller of two numeric values."},
	{name: "max", params: []string{"a: T", "b: T"}, ret: "T", doc: "Returns the larger of two numeric values."},
}

var builtinScopedSigs = map[string]builtinSig{
	"simd.fma":         {name: "simd.fma", params: []string{"a: vec4f", "b: vec4f", "c: vec4f"}, ret: "vec4f", doc: "Fused multiply-add (a * b + c) on 4-lane float32 SIMD vectors."},
	"simd.dot_f32":     {name: "simd.dot_f32", params: []string{"a: vec4f", "b: vec4f"}, ret: "f32", doc: "4-lane float32 SIMD dot product."},
	"simd.splat":       {name: "simd.splat", params: []string{"v: f32"}, ret: "vec4f", doc: "Broadcasts scalar f32 across all 4 SIMD lanes."},
	"plan9.open":       {name: "plan9.open", params: []string{"path: str", "mode: u32"}, ret: "!Fid", doc: "Opens a Plan 9 capability path, returning a linear Fid handle."},
	"plan9.read":       {name: "plan9.read", params: []string{"fid: &mut Fid", "buf: []mut u8", "offset: u64"}, ret: "!usize", doc: "Reads bytes from an open Plan 9 Fid."},
	"plan9.read_file":  {name: "plan9.read_file", params: []string{"path: str", "out: []mut u8"}, ret: "![]u8", doc: "Reads an entire capability file into a caller-supplied buffer."},
	"plan9.write":      {name: "plan9.write", params: []string{"fid: &mut Fid", "data: []u8", "offset: u64"}, ret: "!usize", doc: "Writes bytes to an open Plan 9 Fid."},
	"plan9.write_all":  {name: "plan9.write_all", params: []string{"path: str", "data: []u8"}, ret: "!usize", doc: "Writes all bytes to a capability path."},
	"plan9.ctl":        {name: "plan9.ctl", params: []string{"path: str", "cmd: str"}, ret: "void", doc: "Sends a Plan 9 control message."},
	"plan9.clunk":      {name: "plan9.clunk", params: []string{"fid: Fid"}, ret: "void", doc: "Consumes and closes an open Plan 9 Fid."},
	"clock.mono":       {name: "clock.mono", params: nil, ret: "!Duration", doc: "Reads the monotonic clock via /clock capability."},
	"clock.mono_ns":    {name: "clock.mono_ns", params: nil, ret: "!Duration", doc: "Reads monotonic nanoseconds via /clock capability."},
	"memfs.faulty":     {name: "memfs.faulty", params: []string{"seed: u64"}, ret: "MemFS", doc: "Constructs a deterministic fault-injecting in-memory 9P server."},
	"simclock.virtual": {name: "simclock.virtual", params: []string{"step: Duration"}, ret: "SimClock", doc: "Constructs a deterministic virtual clock capability server."},
}

var attrDocs = map[string]string{
	"wire":         "`@wire(size = N, align = A)` — Exact wire-format struct layout with zero implicit padding and compile-time size verification.",
	"derive":       "`@derive(Eq, Debug, Wire, Json)` — Synthesizes zero-alloc pure-MIR helper functions for structs and enums.",
	"repr":         "`@repr(c | packed | u8..u64)` — Controls C ABI alignment, packed layout, or explicit enum discriminant width.",
	"target":       "`@target(bin | gopkg | wasm32 | js)` — Restricts declaration emission to the listed target backends.",
	"grad":         "`@grad` — Compile-time MIR reverse-mode automatic differentiation generating a zero-alloc `<func>_grad` companion.",
	"assert_fact":  "`@assert_fact(allocates == none)` — Enforces static `ftlc --facts` machine-code guarantees at build time.",
	"island":       "`@island` — Marks a GoSX/WebGPU island component emitted for browser `wasm32` + micro-ES2022.",
	"unit":         "`@unit(\"m/s\")` — Dimensional unit annotation checked statically across arithmetic and assignments.",
	"bits":         "`@bits(N)` — Exact bitfield width inside a `@wire` packed struct.",
	"bitorder":     "`@bitorder(lsb | msb)` — Bit ordering for `@wire` bitfields.",
	"no_panic":     "`@no_panic` — Rejects panic, assert, unwrap, or trap paths inside the function.",
	"shareable":    "`@shareable` — Seals a type's thread-safety contract in `kuda.lock` (checked by `pkg.AuditCapabilities`).",
	"prove_elided": "`@prove_elided` — Requires static bounds/div-zero/overflow proofs for every check in the function (`KD2505`).",
	"atomic_step":  "`@atomic_step` — Marks a non-yielding cancellation-safe `alt` arm step (`KD3105`).",
	"step":         "`@step(hz = N, rollback = func)` — Fixed-rate step handler with deterministic rollback metadata.",
	"specialize":   "`@specialize` — Marks a concrete `impl` specialization overriding a generic trait impl.",
}

func derivedHelpersForDecl(d *check.DeclHIR) []derivedHelperInfo {
	if d == nil || len(d.Derives) == 0 {
		return nil
	}
	var out []derivedHelperInfo
	stName := d.Name
	if len(d.TypeParams) > 0 {
		stName += "<" + strings.Join(d.TypeParams, ", ") + ">"
	}
	for _, drv := range d.Derives {
		switch drv {
		case "Eq":
			out = append(out, derivedHelperInfo{name: d.Name + "_eq", sig: fmt.Sprintf("func %s_eq(a: %s, b: %s) -> bool", d.Name, stName, stName)})
		case "Wire":
			if d.Kind == check.KindStruct {
				out = append(out,
					derivedHelperInfo{name: d.Name + "_wire_size", sig: fmt.Sprintf("func %s_wire_size() -> u32", d.Name)},
					derivedHelperInfo{name: d.Name + "_wire_align", sig: fmt.Sprintf("func %s_wire_align() -> u32", d.Name)},
					derivedHelperInfo{name: strings.ToUpper(d.Name) + "_WIRE_SIZE", sig: fmt.Sprintf("const %s_WIRE_SIZE: usize", strings.ToUpper(d.Name))},
				)
			}
		case "Debug":
			if d.Kind == check.KindEnum {
				out = append(out, derivedHelperInfo{name: d.Name + "_debug", sig: fmt.Sprintf("func %s_debug(v: %s) -> str", d.Name, stName)})
			} else {
				out = append(out, derivedHelperInfo{name: d.Name + "_debug", sig: fmt.Sprintf("func %s_debug() -> str", d.Name)})
			}
			out = append(out, derivedHelperInfo{name: d.Name + "_debug_fields", sig: fmt.Sprintf("func %s_debug_fields() -> usize", d.Name)})
		case "Json":
			out = append(out, derivedHelperInfo{name: d.Name + "_to_json", sig: fmt.Sprintf("func %s_to_json(v: %s, out: []mut u8) -> usize", d.Name, stName)})
			if d.Kind == check.KindStruct {
				out = append(out, derivedHelperInfo{name: d.Name + "_json_schema", sig: fmt.Sprintf("func %s_json_schema() -> str", d.Name)})
			}
		}
	}
	return out
}

func (s *Server) formatDeclHoverLocked(d *check.DeclHIR) string {
	var b strings.Builder
	b.WriteString("```kuda\n")
	b.WriteString(d.FormatSignature())
	b.WriteString("\n```")

	var docText string
	if src, ok := s.fileSourceLocked(d.File); ok {
		if doc := apidoc.LeadingDocComment(src, d.StartLine); doc != "" {
			docText = doc
			b.WriteString("\n\n")
			b.WriteString(doc)
		}
	}

	if d.HasWireSize {
		align := ""
		for _, a := range d.Attrs {
			if strings.HasPrefix(a, "@wire") {
				align = a
				break
			}
		}
		if align != "" {
			fmt.Fprintf(&b, "\n\n**Wire layout**: `%s` (`%d` bytes)", align, d.WireSize)
		} else {
			fmt.Fprintf(&b, "\n\n**Wire layout**: `%d` bytes", d.WireSize)
		}
	}
	if d.Kind == check.KindStruct && len(d.Fields) > 0 {
		var off uint32
		var rows []string
		allFixed := true
		for _, f := range d.Fields {
			if sz, ok := fixedWireSize(f.Type); ok {
				rows = append(rows, fmt.Sprintf("`+%d` `%s: %s` (%d B)", off, f.Name, f.Type, sz))
				off += sz
			} else {
				allFixed = false
				break
			}
		}
		if allFixed && len(rows) > 0 {
			if !d.HasWireSize {
				fmt.Fprintf(&b, "\n\n**Size**: `%d` bytes", off)
			}
			b.WriteString("\n\n" + strings.Join(rows, " · "))
		}
	}
	if len(d.EffUses) > 0 || len(d.DeclaredUses) > 0 {
		active := d.UsesStrings()
		fmt.Fprintf(&b, "\n\n**Plan 9 capabilities**: `%s`", strings.Join(active, "`, `"))
	}
	if helpers := derivedHelpersForDecl(d); len(helpers) > 0 {
		fmt.Fprintf(&b, "\n\n**@derive(%s)** helpers:", strings.Join(d.Derives, ", "))
		for _, h := range helpers {
			fmt.Fprintf(&b, "\n- `%s`", h.sig)
		}
	}
	if len(d.Methods) > 0 {
		fmt.Fprintf(&b, "\n\n**Methods**:")
		for _, m := range d.Methods {
			fmt.Fprintf(&b, "\n- `%s`", m.FormatSignature())
		}
	}
	if docText != "" {
		if seeAlso := s.resolveDocLinksHoverLocked(d.File, docText); len(seeAlso) > 0 {
			b.WriteString("\n\n**See also**:")
			for _, ref := range seeAlso {
				fmt.Fprintf(&b, "\n- `[%s]`: `%s` (`%s:%d`)", ref.Raw, ref.Signature, ref.File, ref.Line)
			}
		}
	}
	fmt.Fprintf(&b, "\n\n*Defined in `%s:%d`*", d.File, d.StartLine)
	return b.String()
}

func (s *Server) resolveDocLinksHoverLocked(docPath, docText string) []apidoc.DocRef {
	links := apidoc.ExtractDocLinks(docText)
	if len(links) == 0 {
		return nil
	}
	cat := apidoc.DefaultCatalog()
	var refs []apidoc.DocRef
	for _, raw := range links {
		scope, name := "", raw
		if idx := strings.LastIndexByte(raw, '.'); idx >= 0 {
			scope, name = raw[:idx], raw[idx+1:]
		}
		if target := s.resolveScopeExportLocked(docPath, scope, name); target != nil {
			refs = append(refs, apidoc.DocRef{
				Raw:       raw,
				Package:   target.Package,
				Symbol:    target.Name,
				File:      target.File,
				Line:      target.StartLine,
				Signature: target.FormatSignature(),
			})
			continue
		}
		if ref, ok := apidoc.ResolveLink(raw, nil, nil, cat); ok {
			refs = append(refs, ref)
		}
	}
	return refs
}

func fixedWireSize(t string) (uint32, bool) {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "[") && !strings.HasPrefix(t, "[]") {
		if idx := strings.IndexByte(t, ']'); idx > 1 {
			var n uint64
			for _, ch := range t[1:idx] {
				if ch == '_' {
					continue
				}
				if ch < '0' || ch > '9' {
					return 0, false
				}
				n = n*10 + uint64(ch-'0')
			}
			es, ok := fixedWireSize(t[idx+1:])
			if !ok {
				return 0, false
			}
			return uint32(n) * es, true
		}
	}
	if ty, ok := ir.LookupPrimitive(t); ok {
		sz, _, ok2 := ir.TypeSizeAlign(ty, 8, nil, nil)
		return sz, ok2
	}
	return 0, false
}

func (s *Server) hover(uri string, pos Position) (*Hover, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return kdmHover(doc, pos), nil
	}
	w := walk.NewWalker(s.lang, doc.tree.Source())
	node := identNodeAtUTF16(doc, pos, w)
	if node == nil {
		return nil, nil
	}
	ident := w.Text(node)
	var span *Range
	if ur, ok := doc.tree.UTF16RangeForNode(node); ok {
		r := ptRange(ur.StartPoint, ur.EndPoint)
		span = &r
	}
	makeHover := func(md string) *Hover {
		return &Hover{Contents: MarkupContent{Kind: "markdown", Value: md}, Range: span}
	}

	// Attribute hover (`@wire`, `@derive`, ...).
	if parent := node.Parent(); parent != nil && w.Type(parent) == "attribute" && w.Field(parent, "name") == node {
		if desc, ok := attrDocs[ident]; ok {
			return makeHover(desc), nil
		}
	}

	// Scoped or qualified identifier (`core.ClampI64`, `Enum.Variant`, `std.core`, `pkg_00.fn0`)
	// and struct field or inherent method hover (`hdr.magic`, `b.sum_items()`).
	if parent := node.Parent(); parent != nil {
		pt := w.Type(parent)
		if pt == "scoped_identifier" || pt == "field_expr" {
			var sc, nm *gts.Node
			if pt == "scoped_identifier" {
				sc, nm = w.Field(parent, "scope"), w.Field(parent, "name")
			} else {
				sc, nm = w.Field(parent, "target"), w.Field(parent, "field")
			}
			if nm == node && sc != nil {
				scopeStr := strings.TrimSpace(w.Text(sc))
				if pt == "field_expr" {
					recvTy := s.inferExprTypeLocked(doc.path, curEnclosingDecl(node, w), sc, w)
					if md := s.resolveFileMethodLocked(doc.path, recvTy, ident); md != nil {
						return makeHover(s.formatDeclHoverLocked(md)), nil
					}
					if sd := s.resolveFileTypeLocked(doc.path, recvTy); sd != nil && sd.Kind == check.KindStruct {
						for _, f := range sd.Fields {
							if f.Name == ident {
								fdoc := ""
								if src, ok := s.fileSourceLocked(sd.File); ok {
									if c := apidoc.FieldOrVariantDocComment(src, f.Line); c != "" {
										fdoc = "\n\n" + c
									}
								}
								return makeHover(fmt.Sprintf("```kuda\n%s.%s: %s\n```%s\n\nField of struct `%s` (`%s:%d`).", sd.Name, f.Name, f.Type, fdoc, sd.Name, sd.File, f.Line)), nil
							}
						}
					}
					if recvTy == "str" || recvTy == "[]u8" || recvTy == "[]mut u8" {
						if bs, ok := builtinDotMethodSig(recvTy, ident); ok {
							return makeHover(formatBuiltinHover(bs)), nil
						}
					}
				}
				if scopeStr == "std" || scopeStr == "x" {
					cat := s.getStdlibLocked()
					if fi, ok := cat.files[scopeStr+"."+ident]; ok {
						pdoc := ""
						if acat := apidoc.DefaultCatalog(); acat != nil {
							if pd, ok := acat.LookupModule(scopeStr + "." + ident); ok && pd.Doc != "" {
								pdoc = "\n\n" + pd.Doc
							}
						}
						return makeHover(fmt.Sprintf("```kuda\nmodule %s\n```%s\n\nEmbedded Kuda module (`%d` declarations).", fi.Package, pdoc, len(fi.Decls))), nil
					}
				}
				if bs, ok := builtinScopedSigs[scopeStr+"."+ident]; ok {
					return makeHover(formatBuiltinHover(bs)), nil
				}
				if ed := s.resolveFileTypeLocked(doc.path, scopeStr); ed != nil && ed.Kind == check.KindEnum {
					for _, v := range ed.Variants {
						if v.Name == ident {
							payload := ""
							if v.Type != "" {
								payload = "(" + v.Type + ")"
							}
							return makeHover(fmt.Sprintf("```kuda\n%s.%s%s\n```\n\nVariant of enum `%s` (`%s:%d`).", ed.Name, v.Name, payload, ed.Name, ed.File, v.Line)), nil
						}
					}
				}
				if target := s.resolveScopeExportLocked(doc.path, scopeStr, ident); target != nil {
					return makeHover(s.formatDeclHoverLocked(target)), nil
				}
			}
		}
	}

	// Check if hovering directly on a top-level declaration name.
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		for _, d := range fi.Decls {
			if d.Name == ident && node.StartByte() >= d.NameByte && node.EndByte() <= d.NameEndB {
				return makeHover(s.formatDeclHoverLocked(d)), nil
			}
		}
	}

	// Local variable / parameter / arena / for binding.
	if fnNode := curEnclosingDecl(node, w); fnNode != nil {
		if nmNode, initNode, declTyp := findLocalBindingNode(fnNode, ident, node.StartByte(), w); nmNode != nil {
			ty := declTyp
			if ty == "" && initNode != nil {
				ty = s.inferExprTypeLocked(doc.path, fnNode, initNode, w)
			}
			if ty == "" {
				ty = "any"
			}
			return makeHover(fmt.Sprintf("```kuda\nlet %s: %s\n```\n\nLocal binding in `%s`.", ident, ty, w.Text(w.Field(fnNode, "name")))), nil
		}
	}

	// Derived helper call hover (e.g. `Reading_wire_size`, `Holder__i64_eq`).
	if h := s.findDerivedHoverLocked(doc.path, ident); h != "" {
		return makeHover(h), nil
	}

	// Same-package / imported / stdlib export.
	if target := s.resolveScopeExportLocked(doc.path, "", ident); target != nil {
		return makeHover(s.formatDeclHoverLocked(target)), nil
	}
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		for _, im := range fi.Imports {
			if im.Alias == ident {
				return makeHover(fmt.Sprintf("```kuda\nimport %s\n```\n\nImported package alias for `%s`.", im.Pkg, im.Pkg)), nil
			}
			if target := s.resolveScopeExportLocked(doc.path, im.Alias, ident); target != nil {
				return makeHover(s.formatDeclHoverLocked(target)), nil
			}
		}
	}
	for _, bs := range builtinFuncSigs {
		if bs.name == ident {
			return makeHover(formatBuiltinHover(bs)), nil
		}
	}
	return nil, nil
}

func (s *Server) findDerivedHoverLocked(docPath, name string) string {
	checkDecls := func(decls []*check.DeclHIR) string {
		for _, d := range decls {
			for _, h := range derivedHelpersForDecl(d) {
				if h.name == name {
					return fmt.Sprintf("```kuda\n%s\n```\n\nSynthesized by `@derive(%s)` on `%s` (`%s:%d`).", h.sig, strings.Join(d.Derives, ", "), d.Name, d.File, d.StartLine)
				}
			}
			if len(d.TypeParams) > 0 && strings.HasPrefix(name, d.Name+"__") {
				for _, suf := range []string{"_eq", "_to_json", "_debug", "_debug_fields", "_wire_size", "_wire_align", "_json_schema"} {
					if strings.HasSuffix(name, suf) {
						return fmt.Sprintf("```kuda\nfunc %s(...)\n```\n\nMonomorphized helper synthesized by `@derive(%s)` on generic `%s` (`%s:%d`).", name, strings.Join(d.Derives, ", "), d.Name, d.File, d.StartLine)
					}
				}
			}
		}
		return ""
	}
	if fi := s.fileIndexLocked(docPath); fi != nil {
		if md := checkDecls(fi.Decls); md != "" {
			return md
		}
	}
	return checkDecls(s.allDeclsLocked(false))
}

func formatBuiltinHover(bs builtinSig) string {
	ret := bs.ret
	if ret == "" {
		ret = "void"
	}
	return fmt.Sprintf("```kuda\nfunc %s(%s) -> %s\n```\n\n%s", bs.name, strings.Join(bs.params, ", "), ret, bs.doc)
}

func builtinDotMethodSig(recvTy, name string) (builtinSig, bool) {
	if recvTy == "str" {
		switch name {
		case "bytes":
			return builtinSig{name: "bytes", ret: "[]u8", doc: "Returns the UTF-8 byte slice view of a string (zero-alloc)."}, true
		case "trim":
			return builtinSig{name: "trim", ret: "str", doc: "Returns a slice with leading and trailing ASCII whitespace removed (zero-alloc)."}, true
		case "contains":
			return builtinSig{name: "contains", params: []string{"sub: str"}, ret: "bool", doc: "Reports whether sub occurs within the string."}, true
		case "starts_with":
			return builtinSig{name: "starts_with", params: []string{"pre: str"}, ret: "bool", doc: "Reports whether the string begins with pre."}, true
		case "ends_with":
			return builtinSig{name: "ends_with", params: []string{"suf: str"}, ret: "bool", doc: "Reports whether the string ends with suf."}, true
		}
	}
	if (recvTy == "[]u8" || recvTy == "[]mut u8") && name == "as_str" {
		return builtinSig{name: "as_str", ret: "str", doc: "Views a byte slice as a string (zero-alloc)."}, true
	}
	return builtinSig{}, false
}

func (s *Server) signatureHelp(uri string, pos Position) (*SignatureHelp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return nil, fmt.Errorf("document not open: %s", uri)
	}
	if doc.isKDM {
		return nil, nil
	}
	src := doc.tree.Source()
	cu := doc.treeOffsetUTF16(pos)
	byteOff := doc.treeByteForUTF16(cu)
	// Walk enclosing call_expr from the smallest node containing cursor.
	node := doc.tree.NamedDescendantForUTF16Range(cu, cu)
	if node == nil && cu > 0 {
		node = doc.tree.NamedDescendantForUTF16Range(cu-1, cu-1)
	}
	w := walk.NewWalker(s.lang, src)
	var callNode *gts.Node
	for cur := node; cur != nil; cur = cur.Parent() {
		if w.Type(cur) == "call_expr" && byteOff > cur.StartByte() && byteOff <= cur.EndByte() {
			callNode = cur
			break
		}
	}
	if callNode == nil {
		return nil, nil
	}
	calleeNode := w.Field(callNode, "callee")
	if calleeNode == nil {
		return nil, nil
	}
	// Count top-level commas between '(' and cursor to derive activeParameter.
	openParen := int(calleeNode.EndByte())
	for openParen < len(src) && src[openParen] != '(' && openParen < int(byteOff) {
		openParen++
	}
	if openParen >= len(src) || src[openParen] != '(' || int(byteOff) <= openParen {
		return nil, nil
	}
	activeParam := 0
	depth := 0
	inStr := false
	for i := openParen + 1; i < int(byteOff) && i < len(src); i++ {
		c := src[i]
		if inStr {
			if c == '\\' {
				i++
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				goto doneCount
			}
			depth--
		case ',':
			if depth == 0 {
				activeParam++
			}
		}
	}
doneCount:
	scope, name := "", ""
	switch w.Type(calleeNode) {
	case "identifier":
		name = w.Text(calleeNode)
	case "scoped_identifier":
		scope = strings.TrimSpace(w.Text(w.Field(calleeNode, "scope")))
		name = w.Text(w.Field(calleeNode, "name"))
	case "field_expr":
		scope = strings.TrimSpace(w.Text(w.Field(calleeNode, "target")))
		name = w.Text(w.Field(calleeNode, "field"))
	default:
		return nil, nil
	}

	var sigLabel string
	var params []ParameterInformation
	var docStr string
	if scope != "" {
		if bs, ok := builtinScopedSigs[scope+"."+name]; ok {
			sigLabel = fmt.Sprintf("%s(%s) -> %s", bs.name, strings.Join(bs.params, ", "), bs.ret)
			docStr = bs.doc
			for _, p := range bs.params {
				params = append(params, ParameterInformation{Label: p})
			}
		}
	} else {
		for _, bs := range builtinFuncSigs {
			if bs.name == name {
				sigLabel = fmt.Sprintf("%s(%s) -> %s", bs.name, strings.Join(bs.params, ", "), bs.ret)
				docStr = bs.doc
				for _, p := range bs.params {
					params = append(params, ParameterInformation{Label: p})
				}
				break
			}
		}
	}
	if sigLabel == "" {
		if target := s.resolveScopeExportLocked(doc.path, scope, name); target != nil && (target.Kind == check.KindFn || target.Kind == check.KindExtern) {
			sigLabel = target.FormatSignature()
			if targetSrc, ok := s.fileSourceLocked(target.File); ok {
				docStr = docCommentAbove(targetSrc, target.StartLine)
			}
			for _, p := range target.Params {
				params = append(params, ParameterInformation{Label: p.Name + ": " + p.Type})
			}
		}
	}
	if sigLabel == "" {
		return nil, nil
	}
	if len(params) > 0 && activeParam >= len(params) {
		activeParam = len(params) - 1
	}
	si := SignatureInformation{Label: sigLabel, Parameters: params}
	if docStr != "" {
		si.Documentation = &MarkupContent{Kind: "markdown", Value: docStr}
	}
	return &SignatureHelp{
		Signatures:      []SignatureInformation{si},
		ActiveSignature: 0,
		ActiveParameter: activeParam,
	}, nil
}

func (s *Server) inferExprTypeLocked(docPath string, fnNode *gts.Node, e *gts.Node, w *walk.Walker) string {
	if e == nil {
		return ""
	}
	switch w.Type(e) {
	case "int_literal":
		txt := w.Text(e)
		for _, suf := range []string{"usize", "isize", "u64", "u32", "u16", "u8", "i64", "i32", "i16", "i8"} {
			if strings.HasSuffix(txt, suf) {
				return suf
			}
		}
		return "i32"
	case "float_literal":
		if strings.HasSuffix(w.Text(e), "f32") {
			return "f32"
		}
		return "f64"
	case "unit_literal":
		txt := w.Text(e)
		if strings.HasPrefix(txt, "$") {
			return "Money"
		}
		for _, suf := range []string{"ns", "us", "ms", "s", "m", "h"} {
			if strings.HasSuffix(txt, suf) && !strings.HasSuffix(txt, "Bs") {
				return "Duration"
			}
		}
		return "Bytes"
	case "bool_literal":
		return "bool"
	case "string_literal", "embed_str_expr":
		return "str"
	case "byte_string_literal", "bytes_expr", "mdpp_expr", "mdpp_file_expr", "embed_bytes_expr":
		return "[]u8"
	case "paren_expr":
		return s.inferExprTypeLocked(docPath, fnNode, w.Field(e, "inner"), w)
	case "struct_literal":
		return cleanTypeText(w.Text(w.Field(e, "type")))
	case "cast_expr":
		return cleanTypeText(w.Text(w.Field(e, "type")))
	case "sizeof_expr", "offsetof_expr":
		return "usize"
	case "at_expr":
		if tp := w.Field(e, "type"); tp != nil {
			return "*" + cleanTypeText(w.Text(tp))
		}
	case "try_expr":
		t := s.inferExprTypeLocked(docPath, fnNode, w.Field(e, "operand"), w)
		return strings.TrimPrefix(strings.TrimPrefix(t, "!"), "?")
	case "unary_expr":
		op := strings.TrimSpace(w.Text(w.Field(e, "operator")))
		if op == "!" {
			return "bool"
		}
		return s.inferExprTypeLocked(docPath, fnNode, w.Field(e, "operand"), w)
	case "binary_expr":
		op := w.Text(w.Field(e, "operator"))
		switch op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return "bool"
		}
		return s.inferExprTypeLocked(docPath, fnNode, w.Field(e, "left"), w)
	case "identifier":
		name := w.Text(e)
		if fnNode != nil {
			if nm, initNode, declTyp := findLocalBindingNode(fnNode, name, e.StartByte(), w); nm != nil {
				if declTyp != "" {
					return declTyp
				}
				if initNode != nil && initNode.StartByte() != e.StartByte() {
					return s.inferExprTypeLocked(docPath, fnNode, initNode, w)
				}
			}
		}
		if d := s.resolveScopeExportLocked(docPath, "", name); d != nil && (d.Kind == check.KindConst || d.Kind == check.KindGlobal) {
			return d.ExplicitRet
		}
	case "scoped_identifier":
		sc := strings.TrimSpace(w.Text(w.Field(e, "scope")))
		nm := w.Text(w.Field(e, "name"))
		if ed := s.resolveFileTypeLocked(docPath, sc); ed != nil && ed.Kind == check.KindEnum {
			return ed.Name
		}
		if d := s.resolveScopeExportLocked(docPath, sc, nm); d != nil {
			return d.ExplicitRet
		}
	case "field_expr":
		tg := w.Field(e, "target")
		fld := w.Text(w.Field(e, "field"))
		ot := s.inferExprTypeLocked(docPath, fnNode, tg, w)
		otClean := stripTypeModifiers(ot)
		if (strings.HasPrefix(ot, "[]") || strings.HasPrefix(ot, "[") || otClean == "str") && fld == "len" {
			return "usize"
		}
		if sd := s.resolveFileTypeLocked(docPath, otClean); sd != nil && sd.Kind == check.KindStruct {
			for _, f := range sd.Fields {
				if f.Name == fld {
					return f.Type
				}
			}
		}
		if tg != nil {
			sc := strings.TrimSpace(w.Text(tg))
			if ed := s.resolveFileTypeLocked(docPath, sc); ed != nil && ed.Kind == check.KindEnum {
				return ed.Name
			}
			if d := s.resolveScopeExportLocked(docPath, sc, fld); d != nil {
				return d.ExplicitRet
			}
		}
	case "slice_expr":
		return s.inferExprTypeLocked(docPath, fnNode, w.Field(e, "target"), w)
	case "index_expr":
		ot := s.inferExprTypeLocked(docPath, fnNode, w.Field(e, "target"), w)
		for _, pfx := range []string{"[]mut ", "[]"} {
			if strings.HasPrefix(ot, pfx) {
				return strings.TrimPrefix(ot, pfx)
			}
		}
		if strings.HasPrefix(ot, "[") {
			if idx := strings.IndexByte(ot, ']'); idx >= 0 {
				return ot[idx+1:]
			}
		}
	case "call_expr":
		callee := w.Field(e, "callee")
		if callee == nil {
			return ""
		}
		switch w.Type(callee) {
		case "identifier":
			cn := w.Text(callee)
			for _, bs := range builtinFuncSigs {
				if bs.name == cn {
					return bs.ret
				}
			}
			if d := s.resolveScopeExportLocked(docPath, "", cn); d != nil && (d.Kind == check.KindFn || d.Kind == check.KindExtern) {
				if d.ExplicitRet != "" {
					return d.ExplicitRet
				}
				return d.InferredRet
			}
			if strings.HasSuffix(cn, "_eq") {
				return "bool"
			}
			if strings.HasSuffix(cn, "_wire_size") || strings.HasSuffix(cn, "_wire_align") {
				return "u32"
			}
			if strings.HasSuffix(cn, "_to_json") || strings.HasSuffix(cn, "_debug_fields") {
				return "usize"
			}
		case "scoped_identifier":
			sc := strings.TrimSpace(w.Text(w.Field(callee, "scope")))
			nm := w.Text(w.Field(callee, "name"))
			if bs, ok := builtinScopedSigs[sc+"."+nm]; ok {
				return bs.ret
			}
			if ed := s.resolveFileTypeLocked(docPath, sc); ed != nil && ed.Kind == check.KindEnum {
				return ed.Name
			}
			if d := s.resolveScopeExportLocked(docPath, sc, nm); d != nil {
				if d.ExplicitRet != "" {
					return d.ExplicitRet
				}
				return d.InferredRet
			}
		case "field_expr":
			tg := w.Field(callee, "target")
			mn := w.Text(w.Field(callee, "field"))
			recvTy := stripTypeModifiers(s.inferExprTypeLocked(docPath, fnNode, tg, w))
			if md := s.resolveFileMethodLocked(docPath, recvTy, mn); md != nil {
				if md.ExplicitRet != "" {
					return md.ExplicitRet
				}
				return md.InferredRet
			}
			if recvTy == "Arena" && (mn == "alloc" || mn == "alloc_zeroed" || mn == "buf") {
				return "[]mut u8"
			}
			if bs, ok := builtinDotMethodSig(recvTy, mn); ok {
				return bs.ret
			}
			switch mn {
			case "as_u64":
				return "u64"
			case "as_i64":
				return "i64"
			case "as_u32":
				return "u32"
			case "as_i32":
				return "i32"
			case "as_usize":
				return "usize"
			case "as_f32":
				return "f32"
			case "as_f64":
				return "f64"
			}
			if tg != nil {
				sc := strings.TrimSpace(w.Text(tg))
				if bs, ok := builtinScopedSigs[sc+"."+mn]; ok {
					return bs.ret
				}
				if ed := s.resolveFileTypeLocked(docPath, sc); ed != nil && ed.Kind == check.KindEnum {
					return ed.Name
				}
				if d := s.resolveScopeExportLocked(docPath, sc, mn); d != nil {
					if d.ExplicitRet != "" {
						return d.ExplicitRet
					}
					return d.InferredRet
				}
			}
		}
	}
	return ""
}
