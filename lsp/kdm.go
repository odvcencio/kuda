package lsp

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
)

func isKDMURI(uri string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(uri)), ".kdm")
}

func hasKDMSpecsOrDerived(file *kdm.File) bool {
	if file == nil {
		return false
	}
	for _, comp := range file.Components {
		if !comp.Island {
			continue
		}
		for _, d := range comp.Decls {
			switch x := d.(type) {
			case *kdm.InvariantDecl, *kdm.EventuallyDecl, *kdm.FairDecl, *kdm.DerivedDecl:
				return true
			case *kdm.FnDecl:
				if len(x.Specs) > 0 {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) refreshKDMDocLocked(doc *openDoc) {
	file, diags := kdm.Parse(doc.path, doc.src)
	if file != nil {
		diags = append(diags, kdm.Check(file)...)
	}
	doc.kdmFile = file
	doc.kdmProofs = nil
	if file != nil && !kdm.HasErrors(diags) && hasKDMSpecsOrDerived(file) {
		vrep := kdm.VerifyFile(file, doc.src, kdm.VerifyOptions{MaxStates: 10000})
		if vrep != nil {
			if len(vrep.Components) > 0 {
				doc.kdmProofs = make(map[string]*kdm.ComponentProof, len(vrep.Components))
				for _, cp := range vrep.Components {
					doc.kdmProofs[cp.Component] = cp
				}
			}
			seen := make(map[string]bool, len(diags))
			for _, d := range diags {
				seen[d.Code+"\x00"+d.Message] = true
			}
			for _, d := range vrep.Diagnostics {
				key := d.Code + "\x00" + d.Message
				if !seen[key] {
					seen[key] = true
					diags = append(diags, d)
				}
			}
		}
	}
	doc.kdmDiags = diags

	lspDiags := make([]Diagnostic, 0, len(diags))
	for _, d := range diags {
		sev := 1 // Error
		if d.Severity == "warning" {
			sev = 2 // Warning
		}
		p := lineCol1ToUTF16Pos(doc.src, nil, d.Pos.Line, d.Pos.Col)
		var desc *CodeDescription
		if d.Code != "" {
			desc = &CodeDescription{Href: diagDocsBaseURL + d.Code}
		}
		lspDiags = append(lspDiags, Diagnostic{
			Range:           Range{Start: p, End: Position{Line: p.Line, Character: p.Character + 1}},
			Severity:        sev,
			Code:            d.Code,
			CodeDescription: desc,
			Source:          "kdm-check",
			Message:         d.Message,
			Hint:            d.Hint,
			Rendered:        d.Error(),
		})
	}
	if s.notify != nil {
		s.notify("textDocument/publishDiagnostics", map[string]any{
			"uri":         doc.uri,
			"version":     doc.version,
			"diagnostics": lspDiags,
		})
	}
}

func kdmPosRange(src []byte, pos ir.Pos, name string) Range {
	p := lineCol1ToUTF16Pos(src, nil, pos.Line, pos.Col)
	endChar := p.Character + max(1, utf16Len(name))
	return Range{Start: p, End: Position{Line: p.Line, Character: endChar}}
}

func kdmDocumentSymbols(doc *openDoc) []DocumentSymbol {
	if doc.kdmFile == nil {
		return []DocumentSymbol{}
	}
	out := make([]DocumentSymbol, 0, len(doc.kdmFile.Components))
	for _, comp := range doc.kdmFile.Components {
		compRange := kdmPosRange(doc.src, comp.Span, comp.Name)
		children := make([]DocumentSymbol, 0, len(comp.Decls))
		for _, decl := range comp.Decls {
			switch x := decl.(type) {
			case *kdm.SignalDecl:
				r := kdmPosRange(doc.src, x.Span, x.Name)
				children = append(children, DocumentSymbol{
					Name:           x.Name,
					Kind:           13, // Variable
					Range:          r,
					SelectionRange: r,
				})
			case *kdm.DerivedDecl:
				r := kdmPosRange(doc.src, x.Span, x.Name)
				children = append(children, DocumentSymbol{
					Name:           x.Name,
					Kind:           14, // Constant
					Range:          r,
					SelectionRange: r,
				})
			case *kdm.FnDecl:
				r := kdmPosRange(doc.src, x.Span, x.Name)
				children = append(children, DocumentSymbol{
					Name:           x.Name,
					Kind:           12, // Function
					Range:          r,
					SelectionRange: r,
				})
			}
		}
		out = append(out, DocumentSymbol{
			Name:           comp.Name,
			Kind:           5, // Class
			Range:          compRange,
			SelectionRange: compRange,
			Children:       children,
		})
	}
	return out
}

func kdmFormat(doc *openDoc) ([]TextEdit, error) {
	formatted, err := kdm.FormatKDM(doc.src)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(doc.src, formatted) {
		return []TextEdit{}, nil
	}
	return []TextEdit{{
		Range:   Range{Start: Position{Line: 0, Character: 0}, End: doc.endPositionUTF16()},
		NewText: string(formatted),
	}}, nil
}

func kdmCodeAction(doc *openDoc) []CodeAction {
	actions := make([]CodeAction, 0, 1)
	if formatted, err := kdm.FormatKDM(doc.src); err == nil && !bytes.Equal(doc.src, formatted) {
		actions = append(actions, CodeAction{
			Title: "Format document with kdm fmt",
			Kind:  "source.formatDocument",
			Edit: &WorkspaceEdit{
				Changes: map[string][]TextEdit{
					doc.uri: {{
						Range:   Range{Start: Position{Line: 0, Character: 0}, End: doc.endPositionUTF16()},
						NewText: string(formatted),
					}},
				},
			},
		})
	}
	return actions
}

var kdmDirectiveDocs = map[string]string{
	"if":         "`@if (cond) { ... }` — Zero-VDOM conditional markup branch (supports `@else if` and `@else`).",
	"else":       "`@else { ... }` — Fallback branch for `@if`.",
	"for":        "`@for (item in items) key={item.id} { ... }` — Keyed loop (key required in `@island` per `KD6004`).",
	"match":      "`@match (expr) { Variant(x) => { ... }, _ => { ... } }` — Exhaustive markup pattern match.",
	"click":      "`@click={handler}` — Typed click event binding lowered to Plan 9 `/dom` dispatch (replaces forbidden raw `onclick`).",
	"input":      "`@input={handler}` — Typed input event binding lowered to Plan 9 `/dom` dispatch.",
	"submit":     "`@submit={handler}` — Typed form submit event binding (supports `.prevent`).",
	"island":     "`@island component Name(...) uses /dom/...:rw { ... }` — Compiles to a sub-2 KiB freestanding WASM32 + binary GSXM patch bundle.",
	"invariant":  "`@invariant(expr)` — Formal safety property proven across every reachable `@island` state (`KD6008` on counterexample).",
	"eventually": "`@eventually(expr)` — Formal temporal liveness property (`<> P`) checked via Tarjan SCC with `FairnessWeak`.",
	"fair":       "`@fair(handler)` — Assumes weak fairness (`WF_vars`) on handler progress for `@eventually` liveness proofs.",
	"requires":   "`@requires(expr)` — Handler precondition contract verified before transitions execute.",
	"ensures":    "`@ensures(expr)` — Handler postcondition contract supporting `old(signal)` pre-state references.",
	"old":        "`old(signal)` — Pre-transition value of a reactive signal inside `@ensures(...)`.",
	"signal":     "`signal name: Type = init` — Reactive state inside an `@island` component.",
	"derived":    "`derived name: Type = expr` — Reactive derived binding inside an `@island` component.",
}

var kdmTagDocs = map[string]string{
	"Slot":        "`<Slot />` / `<Slot name=\"...\" />` — Composable layout slot outlet.",
	"Link":        "`<Link href=\"...\" prefetch=\"hover|viewport|none\" transition>` — Progressive SPA navigation link with SafeURL validation.",
	"CanvasBoard": "`<CanvasBoard scene />` — Embedded native/WebGPU `scene3d` surface container.",
}

func wordAtUTF16(doc *openDoc, pos Position) (string, Range, bool) {
	if pos.Line < 0 || pos.Line >= len(doc.lineStarts) {
		return "", Range{}, false
	}
	lineStart := int(doc.lineStarts[pos.Line])
	lineEnd := len(doc.units)
	if pos.Line+1 < len(doc.lineStarts) {
		lineEnd = int(doc.lineStarts[pos.Line+1]) - 1
	}
	lineUnits := doc.units[lineStart:lineEnd]
	col := min(max(0, pos.Character), len(lineUnits))
	isWord := func(u uint16) bool {
		return (u >= 'a' && u <= 'z') || (u >= 'A' && u <= 'Z') || (u >= '0' && u <= '9') || u == '_'
	}
	if len(lineUnits) == 0 {
		return "", Range{}, false
	}
	idx := col
	if idx == len(lineUnits) || !isWord(lineUnits[idx]) {
		if idx > 0 && isWord(lineUnits[idx-1]) {
			idx--
		} else {
			return "", Range{}, false
		}
	}
	start := idx
	for start > 0 && isWord(lineUnits[start-1]) {
		start--
	}
	end := idx + 1
	for end < len(lineUnits) && isWord(lineUnits[end]) {
		end++
	}
	word := string(utf16.Decode(lineUnits[start:end]))
	return word, Range{
		Start: Position{Line: pos.Line, Character: start},
		End:   Position{Line: pos.Line, Character: end},
	}, true
}

func formatKDMComponentSig(comp *kdm.ComponentDecl) string {
	var b strings.Builder
	if comp.Island {
		b.WriteString("@island ")
	}
	if comp.Pub {
		b.WriteString("pub ")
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
	}
	b.WriteByte(')')
	if len(comp.Uses) > 0 {
		us := make([]string, len(comp.Uses))
		for i, u := range comp.Uses {
			us[i] = u.String()
		}
		b.WriteString(" uses ")
		b.WriteString(strings.Join(us, ", "))
	}
	return b.String()
}

func formatKDMComponentHover(doc *openDoc, comp *kdm.ComponentDecl) string {
	var b strings.Builder
	b.WriteString("```kdm\n")
	b.WriteString(formatKDMComponentSig(comp))
	b.WriteString("\n```")
	if docComment := docCommentAbove(doc.src, comp.Span.Line); docComment != "" {
		b.WriteString("\n\n")
		b.WriteString(docComment)
	}
	if len(comp.Uses) > 0 {
		us := make([]string, len(comp.Uses))
		for i, u := range comp.Uses {
			us[i] = "`" + u.String() + "`"
		}
		fmt.Fprintf(&b, "\n\n**Plan 9 capabilities**: %s", strings.Join(us, ", "))
	}
	if comp.ScopeHash != "" {
		fmt.Fprintf(&b, "\n\n**CSS scope**: `[data-kd-s=\"%s\"]`", comp.ScopeHash)
	}
	if comp.Island {
		nSig, nDer, nFn := 0, 0, 0
		for _, d := range comp.Decls {
			switch d.(type) {
			case *kdm.SignalDecl:
				nSig++
			case *kdm.DerivedDecl:
				nDer++
			case *kdm.FnDecl:
				nFn++
			}
		}
		fmt.Fprintf(&b, "\n\n**@island**: `%d` signal(s), `%d` derived, `%d` func handler(s)", nSig, nDer, nFn)
		if cp := doc.kdmProofs[comp.Name]; cp != nil {
			if cp.Verified {
				exhaustLabel := "bounded"
				if cp.Exhausted {
					exhaustLabel = "exhausted"
				}
				fmt.Fprintf(&b, "\n\n**Formal Proof**: Verified (`true`)\n- `states=%d, edges=%d` (%s)\n- `%d` invariants proven · `%d` ensures proven · `%d` liveness proven\n- `DAG depth=%d` · `%d dead handlers`",
					cp.StatesExplored, cp.TransitionsExplored, exhaustLabel,
					len(cp.InvariantsProven), len(cp.EnsuresProven), len(cp.LivenessProven),
					cp.DAG.MaxDepth, len(cp.DeadHandlers))
			} else {
				fmt.Fprintf(&b, "\n\n**Formal Proof**: Failed (`false`) — `%d` counterexample(s), `states=%d, edges=%d`",
					len(cp.Counterexamples), cp.StatesExplored, cp.TransitionsExplored)
			}
		}
	} else {
		b.WriteString("\n\n*Static component (`0 B` client JS/WASM)*")
	}
	fmt.Fprintf(&b, "\n\n*Defined in `%s:%d`*", doc.path, comp.Span.Line)
	return b.String()
}

func kdmHover(doc *openDoc, pos Position) *Hover {
	word, rng, ok := wordAtUTF16(doc, pos)
	if !ok {
		return nil
	}
	makeH := func(md string) *Hover {
		r := rng
		return &Hover{Contents: MarkupContent{Kind: "markdown", Value: md}, Range: &r}
	}
	if doc.kdmFile != nil {
		for _, comp := range doc.kdmFile.Components {
			if comp.Name == word {
				return makeH(formatKDMComponentHover(doc, comp))
			}
			for _, d := range comp.Decls {
				switch x := d.(type) {
				case *kdm.SignalDecl:
					if x.Name == word {
						return makeH(fmt.Sprintf("```kdm\nsignal %s: %s = %s\n```\n\nReactive signal in `@island %s` (`%s:%d`).", x.Name, x.TypeName, kdm.FormatExpr(x.Init), comp.Name, doc.path, x.Span.Line))
					}
				case *kdm.DerivedDecl:
					if x.Name == word {
						return makeH(fmt.Sprintf("```kdm\nderived %s: %s = %s\n```\n\nDerived reactive binding in `@island %s` (`%s:%d`).", x.Name, x.TypeName, kdm.FormatExpr(x.Expr), comp.Name, doc.path, x.Span.Line))
					}
				case *kdm.FnDecl:
					if x.Name == word {
						ps := make([]string, len(x.Params))
						for i, p := range x.Params {
							ps[i] = p.Name + ": " + p.TypeName
						}
						ret := x.RetType
						if ret == "" {
							ret = "void"
						}
						usesStr := ""
						if len(x.Uses) > 0 {
							us := make([]string, len(x.Uses))
							for i, u := range x.Uses {
								us[i] = u.String()
							}
							usesStr = " uses " + strings.Join(us, ", ")
						}
						return makeH(fmt.Sprintf("```kdm\nfunc %s(%s) -> %s%s\n```\n\nHandler inside `%s` (`%s:%d`).", x.Name, strings.Join(ps, ", "), ret, usesStr, comp.Name, doc.path, x.Span.Line))
					}
				}
			}
		}
	}
	if desc, ok := kdmDirectiveDocs[word]; ok {
		return makeH(desc)
	}
	if desc, ok := kdmTagDocs[word]; ok {
		return makeH(desc)
	}
	return nil
}

func kdmDefinition(doc *openDoc, pos Position) *Location {
	if doc.kdmFile == nil {
		return nil
	}
	word, _, ok := wordAtUTF16(doc, pos)
	if !ok {
		return nil
	}
	for _, comp := range doc.kdmFile.Components {
		if comp.Name == word {
			return &Location{URI: doc.uri, Range: kdmPosRange(doc.src, comp.Span, comp.Name)}
		}
		for _, d := range comp.Decls {
			switch x := d.(type) {
			case *kdm.SignalDecl:
				if x.Name == word {
					return &Location{URI: doc.uri, Range: kdmPosRange(doc.src, x.Span, x.Name)}
				}
			case *kdm.DerivedDecl:
				if x.Name == word {
					return &Location{URI: doc.uri, Range: kdmPosRange(doc.src, x.Span, x.Name)}
				}
			case *kdm.FnDecl:
				if x.Name == word {
					return &Location{URI: doc.uri, Range: kdmPosRange(doc.src, x.Span, x.Name)}
				}
			}
		}
	}
	return nil
}

func kdmCompletion(doc *openDoc, pos Position) CompletionList {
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

	// 1. `@` directives, event handlers, and formal spec annotations.
	if atIdx := strings.LastIndexByte(prefix, '@'); atIdx >= 0 && !strings.ContainsAny(prefix[atIdx+1:], " \t(),;\"'{}<>") {
		directives := []struct{ label, insert, doc string }{
			{"if", "if (cond) {\n  \n}", kdmDirectiveDocs["if"]},
			{"else", "else {\n  \n}", kdmDirectiveDocs["else"]},
			{"for", "for (item in items) key={item.id} {\n  \n}", kdmDirectiveDocs["for"]},
			{"match", "match (expr) {\n  _ => {}\n}", kdmDirectiveDocs["match"]},
			{"click", "click={handler}", kdmDirectiveDocs["click"]},
			{"input", "input={handler}", kdmDirectiveDocs["input"]},
			{"submit", "submit={handler}", kdmDirectiveDocs["submit"]},
			{"island", "island component Name() uses /dom/name:rw {\n  \n}", kdmDirectiveDocs["island"]},
			{"invariant", "invariant(cond)", kdmDirectiveDocs["invariant"]},
			{"eventually", "eventually(cond)", kdmDirectiveDocs["eventually"]},
			{"fair", "fair(handler)", kdmDirectiveDocs["fair"]},
			{"requires", "requires(cond)", kdmDirectiveDocs["requires"]},
			{"ensures", "ensures(cond == old(cond) + 1)", kdmDirectiveDocs["ensures"]},
		}
		for _, d := range directives {
			add(CompletionItem{Label: "@" + d.label, Kind: 14, Detail: ".kdm directive", Documentation: d.doc, InsertText: d.insert})
		}
		return CompletionList{Items: items}
	}

	// 2. Plan 9 capability paths after `/` inside `uses`.
	if strings.Contains(trimmed, "uses ") && (strings.HasSuffix(prefix, "/") || isCapPathPrefix(prefix)) {
		for _, cp := range kudaCapPaths {
			add(CompletionItem{Label: cp.path, Kind: 17, Detail: "Plan 9 capability mount", Documentation: cp.doc})
		}
		return CompletionList{Items: items}
	}

	// 3. Tag completions after `<`.
	if ltIdx := strings.LastIndexByte(prefix, '<'); ltIdx >= 0 && !strings.ContainsAny(prefix[ltIdx+1:], " \t>") {
		add(CompletionItem{Label: "Slot", Kind: 7, Detail: "Layout slot outlet", Documentation: kdmTagDocs["Slot"], InsertText: "Slot />"})
		add(CompletionItem{Label: "Link", Kind: 7, Detail: "SPA navigation link", Documentation: kdmTagDocs["Link"], InsertText: `Link href="/" prefetch="hover" transition>`})
		add(CompletionItem{Label: "CanvasBoard", Kind: 7, Detail: "Native/WebGPU 3D canvas", Documentation: kdmTagDocs["CanvasBoard"], InsertText: "CanvasBoard scene />"})
		add(CompletionItem{Label: "style", Kind: 14, Detail: "Scoped CSS block", InsertText: "style>\n  \n</style>"})
		if doc.kdmFile != nil {
			for _, comp := range doc.kdmFile.Components {
				add(CompletionItem{Label: comp.Name, Kind: 7, Detail: formatKDMComponentSig(comp)})
			}
		}
		return CompletionList{Items: items}
	}

	// 4. General .kdm completions.
	for _, d := range []string{"@if", "@for", "@match", "@click", "@input", "@submit", "@island", "@invariant", "@eventually", "@fair", "@requires", "@ensures"} {
		add(CompletionItem{Label: d, Kind: 14, Detail: ".kdm directive", Documentation: kdmDirectiveDocs[strings.TrimPrefix(d, "@")]})
	}
	add(CompletionItem{Label: "old(", Kind: 3, Detail: "pre-transition signal value", Documentation: kdmDirectiveDocs["old"], InsertText: "old(signal)"})
	for _, tag := range []struct{ label, insert string }{
		{"<Slot />", "<Slot />"},
		{"<Link", `<Link href="/" prefetch="hover" transition>`},
		{"<CanvasBoard", "<CanvasBoard scene />"},
	} {
		add(CompletionItem{Label: tag.label, Kind: 7, Detail: "built-in .kdm tag", InsertText: tag.insert})
	}
	for _, kw := range []string{"package", "import", "uses", "pub", "component", "signal", "derived", "func", "let", "var", "mut", "if", "else", "guard", "return"} {
		add(CompletionItem{Label: kw, Kind: 14, Detail: "keyword"})
	}
	if doc.kdmFile != nil {
		for _, comp := range doc.kdmFile.Components {
			add(CompletionItem{Label: comp.Name, Kind: 7, Detail: formatKDMComponentSig(comp)})
			for _, d := range comp.Decls {
				switch x := d.(type) {
				case *kdm.SignalDecl:
					add(CompletionItem{Label: x.Name, Kind: 6, Detail: "signal: " + x.TypeName})
				case *kdm.DerivedDecl:
					add(CompletionItem{Label: x.Name, Kind: 21, Detail: "derived: " + x.TypeName})
				case *kdm.FnDecl:
					add(CompletionItem{Label: x.Name, Kind: 3, Detail: "func " + x.Name})
				}
			}
		}
	}
	return CompletionList{Items: items}
}
