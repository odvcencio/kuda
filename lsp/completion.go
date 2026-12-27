package lsp

import (
	"sort"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/check"
)

type CompletionItem struct {
	Label         string `json:"label"`
	Kind          int    `json:"kind"`
	Detail        string `json:"detail,omitempty"`
	Documentation string `json:"documentation,omitempty"`
	InsertText    string `json:"insertText,omitempty"`
}

type CompletionList struct {
	IsIncomplete bool             `json:"isIncomplete"`
	Items        []CompletionItem `json:"items"`
}

var kudaKeywords = []string{
	"pkg", "module", "import", "as", "func", "extern", "struct", "enum",
	"trait", "impl", "for", "linear",
	"cap", "at", "file", "dir", "const", "var", "type", "let", "mut",
	"if", "else", "guard", "match", "while", "in", "return", "fail",
	"break", "continue", "defer", "arena", "rfork", "mount", "bind",
	"par", "alt", "chan", "uses", "verify", "test", "true", "false", "null", "none",
}

var kudaPrimitives = []string{
	"void", "bool", "u8", "u16", "u32", "u64", "usize",
	"i8", "i16", "i32", "i64", "isize", "f32", "f64",
	"u16le", "u32le", "u64le", "i16le", "i32le", "i64le",
	"u16be", "u32be", "u64be", "i16be", "i32be", "i64be",
	"str", "Duration", "Bytes", "Money", "vec4f", "vec4i", "vec16u8", "mat4f",
	"Fid", "Arena",
}

var kudaCapPaths = []struct{ path, doc string }{
	{"/fs", "Plan 9 filesystem namespace capability"},
	{"/net", "Plan 9 network socket/gateway capability"},
	{"/gpu", "Plan 9 GPU buffers and render/compute submission capability"},
	{"/dom", "Plan 9 browser DOM patch stream capability"},
	{"/nav", "Plan 9 browser navigation history capability"},
	{"/clock", "Plan 9 monotonic and wall clock capability"},
	{"/rand", "Plan 9 cryptographic randomness capability"},
	{"/env", "Plan 9 scoped environment variable capability"},
}

var kudaCapModes = []string{"ro", "wo", "rw", "ctl", "stat", "none"}

var kudaAttrs = []struct{ label, insert, doc string }{
	{"wire", "wire(size = 16, align = 4)", attrDocs["wire"]},
	{"derive", "derive(Eq, Debug)", attrDocs["derive"]},
	{"repr", "repr(c)", attrDocs["repr"]},
	{"target", "target(c23)", attrDocs["target"]},
	{"grad", "grad", attrDocs["grad"]},
	{"assert_fact", "assert_fact(allocates == none)", attrDocs["assert_fact"]},
	{"island", "island", attrDocs["island"]},
	{"unit", `unit("m/s")`, attrDocs["unit"]},
	{"bits", "bits(4)", attrDocs["bits"]},
	{"bitorder", "bitorder(lsb)", attrDocs["bitorder"]},
	{"no_panic", "no_panic", attrDocs["no_panic"]},
	{"shareable", "shareable", attrDocs["shareable"]},
	{"prove_elided", "prove_elided", attrDocs["prove_elided"]},
	{"atomic_step", "atomic_step", attrDocs["atomic_step"]},
	{"step", "step(hz = 60)", attrDocs["step"]},
	{"specialize", "specialize", attrDocs["specialize"]},
	{"sizeof", "sizeof(T)", "Compile-time byte size of type T."},
	{"offsetof", "offsetof(T, field)", "Compile-time byte offset of struct field."},
	{"at", "at(T, addr)", "Typed pointer view at a byte buffer/address."},
	{"bytes", `bytes("")`, "Static byte slice literal."},
}

var builtinScopeEntries = map[string][]CompletionItem{
	"simd": {
		{Label: "fma", Kind: 3, Detail: "(vec4f, vec4f, vec4f) -> vec4f"},
		{Label: "dot_f32", Kind: 3, Detail: "(vec4f, vec4f) -> f32"},
		{Label: "splat", Kind: 3, Detail: "(f32) -> vec4f"},
	},
	"plan9": {
		{Label: "open", Kind: 3, Detail: "(str, u32) -> !Fid"},
		{Label: "read", Kind: 3, Detail: "(&mut Fid, []mut u8, u64) -> !usize"},
		{Label: "read_file", Kind: 3, Detail: "(str, []mut u8) -> ![]u8"},
		{Label: "write", Kind: 3, Detail: "(&mut Fid, []u8, u64) -> !usize"},
		{Label: "write_all", Kind: 3, Detail: "(str, []u8) -> !usize"},
		{Label: "ctl", Kind: 3, Detail: "(str, str) -> void"},
		{Label: "clunk", Kind: 3, Detail: "(Fid) -> void"},
	},
	"clock": {
		{Label: "mono", Kind: 3, Detail: "() -> !Duration"},
		{Label: "mono_ns", Kind: 3, Detail: "() -> !Duration"},
	},
	"memfs":    {{Label: "faulty", Kind: 3, Detail: "(seed: u64) -> MemFS"}},
	"simclock": {{Label: "virtual", Kind: 3, Detail: "(step: Duration) -> SimClock"}},
}

func declCompletionKind(k check.DeclKind) int {
	switch k {
	case check.KindFn, check.KindExtern:
		return 3 // Function
	case check.KindStruct:
		return 22 // Struct
	case check.KindEnum:
		return 13 // Enum
	case check.KindCap:
		return 8 // Interface
	case check.KindConst:
		return 21 // Constant
	case check.KindGlobal:
		return 6 // Variable
	case check.KindAlias:
		return 7 // Class/Type
	default:
		return 1
	}
}

func (s *Server) completion(uri string, pos Position) (CompletionList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.openDocs[uri]
	if !ok {
		return CompletionList{}, nil
	}
	if doc.isKDM {
		return kdmCompletion(doc, pos), nil
	}
	prefix := doc.linePrefixAtUTF16(pos)
	trimmed := strings.TrimSpace(prefix)

	seen := make(map[string]bool)
	var items []CompletionItem
	add := func(it CompletionItem) {
		if it.Label == "" || seen[it.Label] {
			return
		}
		seen[it.Label] = true
		items = append(items, it)
	}

	// 1. `@` attribute / intrinsic completions.
	if atIdx := strings.LastIndexByte(prefix, '@'); atIdx >= 0 && !strings.ContainsAny(prefix[atIdx+1:], " \t(),;\"'") {
		for _, a := range kudaAttrs {
			add(CompletionItem{Label: a.label, Kind: 14, Detail: "@" + a.label, Documentation: a.doc, InsertText: a.insert})
		}
		return CompletionList{Items: items}, nil
	}

	// 2. Plan 9 capability mode after `/path:` inside `uses`.
	if strings.Contains(trimmed, "uses ") {
		if colonIdx := strings.LastIndexByte(prefix, ':'); colonIdx > 0 && !strings.ContainsAny(prefix[colonIdx+1:], " \t,") {
			before := prefix[:colonIdx]
			if slash := strings.LastIndexByte(before, '/'); slash >= 0 && !strings.ContainsAny(before[slash+1:], " \t,") {
				for _, m := range kudaCapModes {
					add(CompletionItem{Label: m, Kind: 14, Detail: "Plan 9 capability mode"})
				}
				return CompletionList{Items: items}, nil
			}
		}
	}

	// 3. Plan 9 capability paths after `/` (in `uses`, `mount(`, `bind(`, `open("`, or `cap ... at "`).
	if strings.HasSuffix(prefix, "/") || isCapPathPrefix(prefix) {
		if strings.Contains(trimmed, "uses ") || strings.Contains(trimmed, "mount(") ||
			strings.Contains(trimmed, "bind(") || strings.Contains(trimmed, "open(") ||
			strings.Contains(trimmed, "at \"") {
			for _, cp := range kudaCapPaths {
				add(CompletionItem{Label: cp.path, Kind: 17, Detail: "Plan 9 capability mount", Documentation: cp.doc})
			}
			return CompletionList{Items: items}, nil
		}
	}

	// 4. Unified dot completions after `.` (`std.`, `core.`, `Enum.`, `pkg.`, `simd.`, struct fields, methods).
	if dotIdx := strings.LastIndexByte(prefix, '.'); dotIdx > 0 && !strings.ContainsAny(prefix[dotIdx+1:], " \t(),;:") && prefix[dotIdx-1] != '.' {
		scope := extractTrailingPath(prefix[:dotIdx])
		cat := s.getStdlibLocked()
		if entries, ok := builtinScopeEntries[scope]; ok {
			for _, e := range entries {
				add(e)
			}
		}
		// Accept both qualified module names and short aliases.
		for _, pkg := range []string{scope, "std." + scope, "x." + scope} {
			if fi := cat.files[pkg]; fi != nil {
				for _, d := range fi.Decls {
					if d.Kind != check.KindTest && d.Kind != check.KindVerify {
						add(CompletionItem{Label: d.Name, Kind: declCompletionKind(d.Kind), Detail: d.FormatSignature()})
					}
				}
			}
		}
		// Check workspace enum variants.
		if ed := s.resolveFileTypeLocked(doc.path, scope); ed != nil && ed.Kind == check.KindEnum {
			for _, v := range ed.Variants {
				det := ed.Name + "." + v.Name
				if v.Type != "" {
					det += "(" + v.Type + ")"
				}
				add(CompletionItem{Label: v.Name, Kind: 20, Detail: det})
			}
		}
		// Check workspace package exports.
		if s.baseIdx != nil && scope != "" {
			pkgName := scope
			if fi := s.fileIndexLocked(doc.path); fi != nil {
				for _, im := range fi.Imports {
					if im.Alias == scope {
						pkgName = im.Pkg
						break
					}
				}
			}
			if full, ok := s.baseIdx.ShortPkg[pkgName]; ok {
				pkgName = full
			}
			if m, ok := s.baseIdx.PkgExports[pkgName]; ok {
				for name, id := range m {
					d := s.baseIdx.Symbols[id]
					if s.liveRes != nil {
						if ov, ok2 := s.liveRes.OverlaySyms[id]; ok2 {
							d = ov
						}
					}
					if d != nil {
						add(CompletionItem{Label: name, Kind: declCompletionKind(d.Kind), Detail: d.FormatSignature()})
					}
				}
			}
		}
		// Also check member completions (struct fields, methods, Arena, str/[]u8 dot methods, .len, vector swizzles).
		recvExpr := extractTrailingIdent(prefix[:dotIdx])
		cu := doc.treeOffsetUTF16(pos)
		byteOff := doc.treeByteForUTF16(cu)
		w := walk.NewWalker(s.lang, doc.tree.Source())
		curNode := doc.tree.NamedDescendantForUTF16Range(cu, cu)
		if curNode == nil && cu > 0 {
			curNode = doc.tree.NamedDescendantForUTF16Range(cu-1, cu-1)
		}
		fnNode := curEnclosingDecl(curNode, w)
		recvTy := ""
		if recvExpr != "" && fnNode != nil {
			if nm, initNode, declTyp := findLocalBindingNode(fnNode, recvExpr, byteOff, w); nm != nil {
				recvTy = declTyp
				if recvTy == "" && initNode != nil {
					recvTy = s.inferExprTypeLocked(doc.path, fnNode, initNode, w)
				}
			}
		}
		// Avoid suggesting application modules for a local variable named x.
		if scope == "std" || (scope == "x" && recvTy == "") {
			for _, pkg := range cat.order {
				if name, ok := strings.CutPrefix(pkg, scope+"."); ok {
					add(CompletionItem{Label: name, Kind: 9, Detail: pkg + " (embedded module)"})
				}
			}
			return CompletionList{Items: items}, nil
		}
		recvClean := stripTypeModifiers(recvTy)
		if sd := s.resolveFileTypeLocked(doc.path, recvClean); sd != nil && sd.Kind == check.KindStruct {
			for _, f := range sd.Fields {
				add(CompletionItem{Label: f.Name, Kind: 5, Detail: f.Type})
			}
		}
		if recvClean != "" {
			for _, d := range s.allDeclsLocked(false) {
				if d.Receiver != nil && d.ReceiverBaseType() == recvClean {
					add(CompletionItem{Label: d.Name, Kind: 2, Detail: d.FormatSignature()})
				}
			}
		}
		if recvClean == "Arena" {
			add(CompletionItem{Label: "alloc", Kind: 2, Detail: "(n: usize) -> []mut u8"})
			add(CompletionItem{Label: "alloc_zeroed", Kind: 2, Detail: "(n: usize) -> []mut u8"})
			add(CompletionItem{Label: "buf", Kind: 2, Detail: "(n: usize) -> []mut u8"})
		}
		if recvClean == "str" {
			add(CompletionItem{Label: "bytes", Kind: 2, Detail: "() -> []u8"})
			add(CompletionItem{Label: "trim", Kind: 2, Detail: "() -> str"})
			add(CompletionItem{Label: "contains", Kind: 2, Detail: "(sub: str) -> bool"})
			add(CompletionItem{Label: "starts_with", Kind: 2, Detail: "(pre: str) -> bool"})
			add(CompletionItem{Label: "ends_with", Kind: 2, Detail: "(suf: str) -> bool"})
		}
		if recvTy == "[]u8" || recvTy == "[]mut u8" {
			add(CompletionItem{Label: "as_str", Kind: 2, Detail: "() -> str"})
		}
		if strings.HasPrefix(recvTy, "[]") || strings.HasPrefix(recvTy, "[") || recvClean == "str" {
			add(CompletionItem{Label: "len", Kind: 5, Detail: "usize"})
		}
		if recvClean == "vec4f" || recvClean == "vec4i" {
			for _, c := range []string{"x", "y", "z", "w"} {
				add(CompletionItem{Label: c, Kind: 5, Detail: "vector lane"})
			}
		}
		add(CompletionItem{Label: "as_u64", Kind: 2, Detail: "() -> u64"})
		add(CompletionItem{Label: "as_usize", Kind: 2, Detail: "() -> usize"})
		sort.Slice(items, func(i, j int) bool { return items[i].Label < items[j].Label })
		return CompletionList{Items: items}, nil
	}

	// 5. General scope completions: locals, same-file/workspace decls, embedded modules, builtins, keywords.
	cu := doc.treeOffsetUTF16(pos)
	byteOff := doc.treeByteForUTF16(cu)
	w := walk.NewWalker(s.lang, doc.tree.Source())
	curNode := doc.tree.NamedDescendantForUTF16Range(cu, cu)
	if fnNode := curEnclosingDecl(curNode, w); fnNode != nil {
		gts.Walk(fnNode, func(n *gts.Node, _ int) gts.WalkAction {
			if n.StartByte() < byteOff {
				switch w.Type(n) {
				case "param", "var_spec", "arena_stmt":
					if nm := w.Field(n, "name"); nm != nil {
						det := ""
						if tp := w.Field(n, "type"); tp != nil {
							det = cleanTypeText(w.Text(tp))
						}
						add(CompletionItem{Label: w.Text(nm), Kind: 6, Detail: det})
					}
				case "for_stmt":
					if it := w.Field(n, "item"); it != nil {
						add(CompletionItem{Label: w.Text(it), Kind: 6, Detail: "loop var"})
					}
				}
			}
			return gts.WalkContinue
		})
	}
	if fi := s.fileIndexLocked(doc.path); fi != nil {
		for _, d := range fi.Decls {
			if d.Kind != check.KindTest && d.Kind != check.KindVerify {
				add(CompletionItem{Label: d.Name, Kind: declCompletionKind(d.Kind), Detail: d.FormatSignature()})
				for _, h := range derivedHelpersForDecl(d) {
					add(CompletionItem{Label: h.name, Kind: 3, Detail: h.sig})
				}
			}
		}
		for _, im := range fi.Imports {
			add(CompletionItem{Label: im.Alias, Kind: 9, Detail: "import " + im.Pkg})
		}
	}
	cat := s.getStdlibLocked()
	add(CompletionItem{Label: "std", Kind: 9, Detail: "Kuda embedded standard library"})
	add(CompletionItem{Label: "x", Kind: 9, Detail: "Kuda embedded application modules"})
	for _, m := range cat.order {
		add(CompletionItem{Label: m, Kind: 9, Detail: "embedded Kuda module"})
	}
	for _, bs := range builtinFuncSigs {
		add(CompletionItem{Label: bs.name, Kind: 3, Detail: bs.doc})
	}
	for _, kw := range kudaKeywords {
		add(CompletionItem{Label: kw, Kind: 14, Detail: "keyword"})
	}
	for _, prim := range kudaPrimitives {
		add(CompletionItem{Label: prim, Kind: 25, Detail: "primitive type"})
	}
	return CompletionList{Items: items}, nil
}

func isCapPathPrefix(prefix string) bool {
	i := len(prefix) - 1
	for i >= 0 && (isIdentChar(prefix[i]) || prefix[i] == '/' || prefix[i] == '-' || prefix[i] == '.') {
		if prefix[i] == '/' {
			return true
		}
		i--
	}
	return false
}

func extractTrailingPath(s string) string {
	end := len(s)
	start := end
	for start > 0 && (isIdentChar(s[start-1]) || s[start-1] == '.') {
		start--
	}
	return strings.Trim(s[start:end], ".")
}

func extractTrailingIdent(s string) string {
	end := len(s)
	start := end
	for start > 0 && isIdentChar(s[start-1]) {
		start--
	}
	return s[start:end]
}
