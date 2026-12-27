package kdm

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Diagnostic represents a structured compile-time Kuda Markup diagnostic (KD6xxx).
type Diagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // "error" | "warning"
	Message  string `json:"message"`
	Hint     string `json:"hint,omitempty"`
	Pos      ir.Pos `json:"pos,omitempty"`
}

func (d Diagnostic) Error() string {
	loc := d.Pos.String()
	if loc == "0:0" || loc == "" {
		loc = "<kdm>"
	}
	if d.Hint != "" {
		return fmt.Sprintf("%s: %s[%s]: %s (hint: %s)", loc, d.Severity, d.Code, d.Message, d.Hint)
	}
	return fmt.Sprintf("%s: %s[%s]: %s", loc, d.Severity, d.Code, d.Message)
}

// HasErrors reports whether diags contains at least one error-severity diagnostic.
func HasErrors(diags []Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == "error" {
			return true
		}
	}
	return false
}

// RenderDiagnostics formats diagnostics as human-readable lines.
func RenderDiagnostics(diags []Diagnostic) string {
	var b strings.Builder
	for i, d := range diags {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(d.Error())
	}
	return b.String()
}

var dangerousRawTags = map[string]bool{
	"script": true,
	"object": true,
	"embed":  true,
	"applet": true,
	"base":   true,
}

var urlAttrs = map[string]bool{
	"href":             true,
	"src":              true,
	"action":           true,
	"formaction":       true,
	"poster":           true,
	"cite":             true,
	"background":       true,
	"data":             true,
	"xlink:href":       true,
	"data-kd-wasm":     true,
	"data-gosx-action": true,
}

// SafeURL enforces a strict URL scheme allowlist for static and dynamic URLs.
// It decodes HTML entities and strips ASCII control/whitespace obfuscation
// (e.g. "java\tscript:", "&#x6a;avascript:", "data:text/html") before checking.
func SafeURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	decoded := html.UnescapeString(trimmed)
	probe := stripControlsAndSpaces(decoded)
	if probe == "" {
		return "", true
	}
	if strings.HasPrefix(probe, "//") || strings.HasPrefix(probe, `\\`) {
		return "", false
	}
	if strings.HasPrefix(probe, "/") || strings.HasPrefix(probe, "./") ||
		strings.HasPrefix(probe, "../") || strings.HasPrefix(probe, "#") ||
		strings.HasPrefix(probe, "?") {
		return trimmed, true
	}
	colon := strings.IndexByte(probe, ':')
	if colon < 0 {
		return trimmed, true
	}
	// A colon after '/', '?', or '#' belongs to path/query/fragment, not a scheme.
	if idx := strings.IndexAny(probe, "/?#"); idx >= 0 && idx < colon {
		return trimmed, true
	}
	scheme := strings.ToLower(probe[:colon])
	switch scheme {
	case "http", "https", "mailto", "tel":
		u, err := url.Parse(decoded)
		if err != nil {
			return "", false
		}
		if strings.ToLower(u.Scheme) != scheme {
			return "", false
		}
		return trimmed, true
	default:
		return "", false
	}
}

// Check runs all compile-time safety, zero-XSS, A11y, CSS sanitization, and
// Plan 9 capability checks on a parsed .kdm File. It also populates ScopeHash
// and ScopedCSS on components and style blocks.
func Check(file *File) []Diagnostic {
	if file == nil {
		return nil
	}
	var diags []Diagnostic
	add := func(code, sev string, pos ir.Pos, msg, hint string) {
		diags = append(diags, Diagnostic{
			Code:     code,
			Severity: sev,
			Message:  msg,
			Hint:     hint,
			Pos:      pos,
		})
	}

	// Sanitize & scope top-level <style> blocks.
	for _, sb := range file.Styles {
		hash := computeScopeHash(file.Package, "__global__", sb.RawCSS)
		scoped, err := SanitizeAndScopeCSS(sb.RawCSS, hash)
		if err != nil {
			add("KD6005", "error", sb.Span, err.Error(), "Remove unsafe CSS directives, schemes, or fix unbalanced braces in <style>.")
		} else {
			sb.ScopedCSS = scoped
		}
	}

	// Validate top-level @action server action capability rows (KD6006).
	seenAction := make(map[string]bool, len(file.Actions))
	for _, act := range file.Actions {
		if seenAction[act.Name] {
			add("KD6000", "error", act.Span, fmt.Sprintf("duplicate @action %q", act.Name), "Rename one of the duplicate @action declarations.")
		}
		seenAction[act.Name] = true
		actUses := mergeUses(file.Uses, act.Uses)
		checkFnCaps(&FnDecl{Name: act.Name, Params: act.Params, RetType: act.RetType, Uses: act.Uses, Body: act.Body, Span: act.Span}, actUses, file.KDModules, add)
	}

	seenComp := make(map[string]bool, len(file.Components))
	compDecls := make(map[string]*ComponentDecl, len(file.Components))
	for _, comp := range file.Components {
		if seenComp[comp.Name] {
			if !comp.imported {
				add("KD6000", "error", comp.Span, fmt.Sprintf("duplicate component %q", comp.Name), "Rename one of the duplicate component declarations.")
			}
			continue
		}
		seenComp[comp.Name] = true
		compDecls[comp.Name] = comp
	}

	seenCheck := make(map[string]bool, len(file.Components))
	for _, comp := range file.Components {
		if seenCheck[comp.Name] {
			continue
		}
		seenCheck[comp.Name] = true

		// Compute deterministic scope hash from originating package, component name, and raw CSS.
		scopePkg := file.Package
		if comp.sourcePkg != "" {
			scopePkg = comp.sourcePkg
		}
		var rawCSSJoined strings.Builder
		for _, sb := range comp.Styles {
			rawCSSJoined.WriteString(sb.RawCSS)
			rawCSSJoined.WriteByte('\n')
		}
		comp.ScopeHash = computeScopeHash(scopePkg, comp.Name, rawCSSJoined.String())

		// Sanitize & scope component <style> blocks (KD6005).
		for _, sb := range comp.Styles {
			scoped, err := SanitizeAndScopeCSS(sb.RawCSS, comp.ScopeHash)
			if err != nil {
				add("KD6005", "error", sb.Span, fmt.Sprintf("component %s: %s", comp.Name, err.Error()), "Remove unsafe CSS directives, schemes, or fix unbalanced braces in <style>.")
			} else {
				sb.ScopedCSS = scoped
			}
		}

		// Collect component signals, derived bindings, and inline func handlers.
		signals := make(map[string]bool)
		derived := make(map[string]bool)
		derivedDecls := make(map[string]*DerivedDecl)
		fns := make(map[string]*FnDecl)
		hasSignal := false
		for _, d := range comp.Decls {
			switch x := d.(type) {
			case *SignalDecl:
				hasSignal = true
				signals[x.Name] = true
				if !comp.Island {
					add("KD6006", "error", x.Span,
						fmt.Sprintf("signal %q declared inside static component %s", x.Name, comp.Name),
						fmt.Sprintf("Mark component as `@island component %s(...) uses /dom/%s:rw { ... }`.", comp.Name, strings.ToLower(comp.Name)))
				}
			case *DerivedDecl:
				derived[x.Name] = true
				derivedDecls[x.Name] = x
				if !comp.Island {
					add("KD6006", "error", x.Span,
						fmt.Sprintf("derived %q declared inside static component %s", x.Name, comp.Name),
						fmt.Sprintf("Mark component as `@island component %s(...) uses /dom/%s:rw { ... }`.", comp.Name, strings.ToLower(comp.Name)))
				}
			case *FnDecl:
				fns[x.Name] = x
			}
		}

		// KD6007: Reject cyclic reactive signal/derived dependency graphs.
		if dag := AnalyzeReactiveDAG(comp); !dag.Valid {
			pos := comp.Span
			if len(dag.Cycle) > 0 {
				if dd, ok := derivedDecls[dag.Cycle[0]]; ok {
					pos = dd.Span
				}
			}
			add("KD6007", "error", pos,
				fmt.Sprintf("cyclic reactive dependency detected in %s: %s", comp.Name, strings.Join(dag.Cycle, " -> ")),
				"Break the cycle so every derived binding depends only on signals and earlier derived values.")
		}

		// Validate @fair handler references and old(...) placement.
		for _, d := range comp.Decls {
			if fd, ok := d.(*FairDecl); ok {
				if _, exists := fns[fd.Handler]; !exists {
					add("KD6008", "error", fd.Span,
						fmt.Sprintf("@fair(%s) references unknown handler in component %s", fd.Handler, comp.Name),
						fmt.Sprintf("Define `func %s() { ... }` inside %s.", fd.Handler, comp.Name))
				}
			}
		}
		for _, fn := range fns {
			for _, sp := range fn.Specs {
				if sp.Kind == "requires" && exprHasCall(sp.Expr, "old") {
					add("KD6008", "error", sp.Span,
						fmt.Sprintf("old(...) is only allowed in @ensures postconditions, not @requires on func %s", fn.Name),
						"Reference the current signal name directly inside @requires(...).")
				}
			}
		}

		// Effective capability rows: file.Uses + comp.Uses.
		compUses := mergeUses(file.Uses, comp.Uses)

		// Verify @island with signals declares /dom capability with write access (KD6006).
		if comp.Island && hasSignal {
			if !hasCapPrefixAndMode(compUses, "/dom", ir.CapWO) {
				add("KD6006", "error", comp.Span,
					fmt.Sprintf("@island component %s mutates reactive signals without a writable /dom capability in uses", comp.Name),
					fmt.Sprintf("Add `uses /dom/%s:rw` (or `:wo`) to component %s.", strings.ToLower(comp.Name), comp.Name))
			}
		}

		varTypes := make(map[string]string, len(comp.Params)+len(signals)+len(derived))
		for _, p := range comp.Params {
			varTypes[p.Name] = p.TypeName
		}
		for _, d := range comp.Decls {
			switch x := d.(type) {
			case *SignalDecl:
				varTypes[x.Name] = x.TypeName
			case *DerivedDecl:
				varTypes[x.Name] = x.TypeName
			}
		}

		// Bind generics in source order before markup and capability checks.
		for _, d := range comp.Decls {
			switch x := d.(type) {
			case *FnDecl:
				checkFnCaps(x, mergeUses(compUses, x.Uses), file.KDModules, add, varTypes)
			case *DerivedDecl:
				checkExprKDCaps(x.Name, x.Expr, compUses, file.KDModules, add, varTypes)
			case *SignalDecl:
				checkExprKDCaps(x.Name, x.Init, compUses, file.KDModules, add, varTypes)
			}
		}
		// Walk markup tree for KD6001..KD6010.
		cctx := &checkCtx{
			file:      file,
			comp:      comp,
			compDecls: compDecls,
			compUses:  compUses,
			signals:   signals,
			derived:   derived,
			fns:       fns,
			varTypes:  varTypes,
			add:       add,
		}
		for _, n := range comp.Body {
			cctx.checkNode(n)
		}
	}

	return diags
}

type checkCtx struct {
	file      *File
	comp      *ComponentDecl
	compDecls map[string]*ComponentDecl
	compUses  []ir.UsesRow
	signals   map[string]bool
	derived   map[string]bool
	fns       map[string]*FnDecl
	varTypes  map[string]string
	add       func(code, sev string, pos ir.Pos, msg, hint string)
}

func (c *checkCtx) checkNode(n Node) {
	switch x := n.(type) {
	case *ExprNode:
		checkExprKDCaps(c.comp.Name, x.Expr, c.compUses, c.file.KDModules, c.add, c.varTypes)
	case *ElemNode:
		c.checkElem(x)
	case *IfNode:
		for _, br := range x.Branches {
			checkExprKDCaps(c.comp.Name, br.Cond, c.compUses, c.file.KDModules, c.add, c.varTypes)
			for _, child := range br.Body {
				c.checkNode(child)
			}
		}
		for _, child := range x.Else {
			c.checkNode(child)
		}
	case *ForNode:
		checkExprKDCaps(c.comp.Name, x.Iter, c.compUses, c.file.KDModules, c.add, c.varTypes)
		if x.Key == nil {
			sev := "warning"
			if c.comp.Island {
				sev = "error"
			}
			c.add("KD6004", sev, x.Span,
				fmt.Sprintf("@for loop over %q is missing key={...}", FormatExpr(x.Iter)),
				"Add a stable unique key, e.g. `@for (item in items) key={item.id} { ... }`.")
		} else {
			checkExprKDCaps(c.comp.Name, x.Key, c.compUses, c.file.KDModules, c.add, c.varTypes)
		}
		for _, child := range x.Body {
			c.checkNode(child)
		}
	case *MatchNode:
		checkExprKDCaps(c.comp.Name, x.Expr, c.compUses, c.file.KDModules, c.add, c.varTypes)
		c.checkEnumMatch(x)
		for _, arm := range x.Arms {
			for _, child := range arm.Body {
				c.checkNode(child)
			}
		}
	case *StyleBlock:
		scoped, err := SanitizeAndScopeCSS(x.RawCSS, c.comp.ScopeHash)
		if err != nil {
			c.add("KD6005", "error", x.Span, err.Error(), "Remove unsafe CSS directives, schemes, or fix unbalanced braces in <style>.")
		} else {
			x.ScopedCSS = scoped
		}
	}
}

func (c *checkCtx) checkElem(el *ElemNode) {
	if el == nil {
		return
	}
	tagLow := strings.ToLower(el.Tag)

	// KD6002: Reject dangerous raw tags.
	if dangerousRawTags[tagLow] {
		c.add("KD6002", "error", el.Span,
			fmt.Sprintf("dangerous raw HTML tag <%s> is forbidden in .kdm markup", tagLow),
			"Remove raw executable/embedded tags; compile logic inside @island Kuda handlers.")
	}
	if tagLow == "iframe" {
		for _, a := range el.Attrs {
			if strings.EqualFold(a.Name, "srcdoc") {
				c.add("KD6002", "error", a.Span,
					"<iframe srcdoc=...> is forbidden in .kdm markup",
					"Use a sandboxed external HTTPS URL without srcdoc.")
			}
		}
	}
	if tagLow == "meta" {
		hasRefresh := false
		for _, a := range el.Attrs {
			if strings.EqualFold(a.Name, "http-equiv") && strings.EqualFold(strings.TrimSpace(a.StrVal), "refresh") {
				hasRefresh = true
			}
		}
		if hasRefresh {
			c.add("KD6002", "error", el.Span,
				`<meta http-equiv="refresh"> is forbidden in .kdm markup`,
				"Use declarative <Link> navigation or HTTP redirects.")
		}
	}

	hasAlt := false
	hasAriaLabel := false
	hasAriaLabelledBy := false

	for _, a := range el.Attrs {
		nameLow := strings.ToLower(a.Name)

		// KD6001: Reject raw HTML on* event attributes.
		if a.IsRawEvent {
			suggested := strings.TrimPrefix(nameLow, "on")
			if suggested == "" {
				suggested = "click"
			}
			c.add("KD6001", "error", a.Span,
				fmt.Sprintf("raw HTML event attribute %q is forbidden in .kdm markup", a.Name),
				fmt.Sprintf("Use typed event binding `@%s={handler}` instead of %s=\"...\".", suggested, a.Name))
			continue
		}

		// KD6006: Typed @event={handler} bindings require @island + /dom capability.
		if a.IsEvent {
			if !c.comp.Island {
				c.add("KD6006", "error", a.Span,
					fmt.Sprintf("event binding @%s requires an @island component", a.Name),
					fmt.Sprintf("Declare `@island component %s(...) uses /dom/%s:rw { ... }`.", c.comp.Name, strings.ToLower(c.comp.Name)))
			} else if !hasCapPrefixAndMode(c.compUses, "/dom", ir.CapWO) {
				c.add("KD6006", "error", a.Span,
					fmt.Sprintf("event binding @%s in @island %s lacks writable /dom capability in uses", a.Name, c.comp.Name),
					fmt.Sprintf("Add `uses /dom/%s:rw` to component %s.", strings.ToLower(c.comp.Name), c.comp.Name))
			}
			if c.comp.Island {
				c.checkEvent(a)
			}
			// Check handler references known func in island when simple identifier.
			if c.comp.Island && a.ExprVal != nil {
				if id, ok := a.ExprVal.(*IdentExpr); ok {
					if _, exists := c.fns[id.Name]; !exists {
						c.add("KD6006", "error", a.Span,
							fmt.Sprintf("event binding @%s references unknown handler %q in @island %s", a.Name, id.Name, c.comp.Name),
							fmt.Sprintf("Define `func %s() { ... }` inside @island %s.", id.Name, c.comp.Name))
					}
				} else if call, ok := a.ExprVal.(*CallExpr); ok {
					if id, ok2 := call.Callee.(*IdentExpr); ok2 {
						if _, exists := c.fns[id.Name]; !exists {
							c.add("KD6006", "error", a.Span,
								fmt.Sprintf("event binding @%s references unknown handler %q in @island %s", a.Name, id.Name, c.comp.Name),
								fmt.Sprintf("Define `func %s(...) { ... }` inside @island %s.", id.Name, c.comp.Name))
						}
					}
				}
			}
		}

		// Validate inline expression props for .kd calls / capabilities (KD6006/KD6009).
		if a.IsExpr && !a.IsEvent {
			checkExprKDCaps(c.comp.Name, a.ExprVal, c.compUses, c.file.KDModules, c.add, c.varTypes)
		}

		// KD6003: Reject static dangerous URL schemes.
		if urlAttrs[nameLow] && !a.IsExpr && !a.IsBool {
			if _, ok := SafeURL(a.StrVal); !ok {
				c.add("KD6003", "error", a.Span,
					fmt.Sprintf("unsafe URL scheme in attribute %s=%q", a.Name, a.StrVal),
					"Only relative paths, fragments, http:, https:, mailto:, and tel: URLs are allowed.")
			}
		}
		if urlAttrs[nameLow] && a.IsExpr {
			if sl, ok := a.ExprVal.(*StrLitExpr); ok {
				if _, ok2 := SafeURL(sl.Val); !ok2 {
					c.add("KD6003", "error", a.Span,
						fmt.Sprintf("unsafe URL scheme in attribute %s={%q}", a.Name, sl.Val),
						"Only relative paths, fragments, http:, https:, mailto:, and tel: URLs are allowed.")
				}
			}
		}

		// Track CSS inline style attribute safety (KD6005).
		if nameLow == "style" && !a.IsExpr && !a.IsBool {
			probe := stripControlsAndSpaces(strings.ToLower(decodeCSSEscapes(html.UnescapeString(a.StrVal))))
			if strings.Contains(probe, "javascript:") || strings.Contains(probe, "vbscript:") ||
				strings.Contains(probe, "expression(") || strings.Contains(probe, "behavior:") ||
				strings.Contains(probe, "@import") || strings.Contains(probe, "data:text/html") {
				c.add("KD6005", "error", a.Span,
					fmt.Sprintf("unsafe inline CSS in style=%q", a.StrVal),
					"Use scoped <style> blocks with safe declarations.")
			}
		}

		// A11y attribute flags.
		if nameLow == "alt" {
			hasAlt = true
		}
		if nameLow == "aria-label" && (a.IsExpr || strings.TrimSpace(a.StrVal) != "") {
			hasAriaLabel = true
		}
		if nameLow == "aria-labelledby" && (a.IsExpr || strings.TrimSpace(a.StrVal) != "") {
			hasAriaLabelledBy = true
		}
	}

	// KD6004: Compile-time A11y checks.
	if IsComponentTag(el.Tag) {
		c.checkComponentProps(el)
	} else {
		if tagLow == "img" && !hasAlt {
			c.add("KD6004", "error", el.Span,
				"<img> element is missing required alt attribute",
				`Provide descriptive text (alt="...") or alt="" for purely decorative images.`)
		}
		if tagLow == "button" && !hasAriaLabel && !hasAriaLabelledBy && !hasAccessibleContent(el.Children) {
			c.add("KD6004", "error", el.Span,
				"<button> element has no accessible text or aria-label",
				`Add visible label text or aria-label="..." to the button.`)
		}
	}

	for _, child := range el.Children {
		c.checkNode(child)
	}
}

func hasAccessibleContent(nodes []Node) bool {
	for _, n := range nodes {
		switch x := n.(type) {
		case *TextNode:
			if strings.TrimSpace(x.Text) != "" {
				return true
			}
		case *ExprNode:
			return true
		case *IfNode, *ForNode, *MatchNode:
			return true
		case *ElemNode:
			for _, a := range x.Attrs {
				al := strings.ToLower(a.Name)
				if (al == "aria-label" || al == "alt" || al == "title") && (a.IsExpr || strings.TrimSpace(a.StrVal) != "") {
					return true
				}
			}
			if hasAccessibleContent(x.Children) {
				return true
			}
		}
	}
	return false
}

func exprCalleeName(e Expr) string {
	switch x := e.(type) {
	case *IdentExpr:
		return x.Name
	case *MemberExpr:
		base := exprCalleeName(x.Base)
		if base == "" {
			return ""
		}
		return base + "." + x.Field
	default:
		return ""
	}
}

func checkExprKDCaps(owner string, expr Expr, effective []ir.UsesRow, kdModules map[string]*KDModule, add func(code, sev string, pos ir.Pos, msg, hint string), scope ...map[string]string) {
	if len(kdModules) == 0 || expr == nil {
		return
	}
	checkFnCaps(&FnDecl{Name: owner, Body: []Stmt{&ExprStmt{Expr: expr}}}, effective, kdModules, add, scope...)
}

func checkFnCaps(fn *FnDecl, effective []ir.UsesRow, kdModules map[string]*KDModule, add func(code, sev string, pos ir.Pos, msg, hint string), scope ...map[string]string) {
	types := map[string]string{}
	for _, vars := range scope {
		for n, ty := range vars {
			types[n] = ty
		}
	}
	for _, p := range fn.Params {
		types[p.Name] = p.TypeName
	}
	ctx := checkCtx{file: &File{KDModules: kdModules}, varTypes: types}
	var walkStmt func(s Stmt)
	var walkExpr func(e Expr)

	walkExpr = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *CallExpr:
			for _, arg := range x.Args {
				walkExpr(arg)
			}
			if km, kfn, matched := lookupKDModuleAlias(kdModules, x.Callee); matched {
				calleeName := exprCalleeName(x.Callee)
				name := strings.TrimPrefix(calleeName, km.Alias+".")
				if kfn == nil && km.generics[name] {
					var err error
					kfn, err = ctx.specialize(km, x, name)
					if err != nil {
						add("KD6009", "error", x.Span, err.Error(), "Supply values matching the generic parameter types.")
						return
					}
				}
				if kfn == nil {
					add("KD6009", "error", x.Span,
						fmt.Sprintf("module %q does not define function %q", km.Alias, calleeName),
						fmt.Sprintf("Export a matching capitalized `func` from %s.", km.Path))
				} else if !visibleKD(km, kfn, x.Callee) {
					add("KD6009", "error", x.Span,
						fmt.Sprintf("function %s is private in %q", calleeName, km.Alias),
						fmt.Sprintf("Capitalize %s in %s to export it.", kfn.Name, km.Path))
				} else {
					if len(x.Args) != len(kfn.Params) {
						add("KD6009", "error", x.Span,
							fmt.Sprintf("%s expects %d argument(s), got %d", calleeName, len(kfn.Params), len(x.Args)),
							"Match the imported .kd function signature.")
					}
					for _, req := range kfn.Uses {
						if !ir.UsesSubsumes(effective, req) {
							add("KD6006", "error", x.Span,
								fmt.Sprintf("%s calls %s which requires capability %s without matching uses declaration", fn.Name, calleeName, req),
								fmt.Sprintf("Add `uses %s` to %s or its enclosing declaration.", req, fn.Name))
						}
					}
				}
			} else if calleeName := exprCalleeName(x.Callee); calleeName != "" {
				switch {
				case calleeName == "plan9.open" || calleeName == "sys.plan9.open":
					if len(x.Args) > 0 {
						if sl, ok2 := x.Args[0].(*StrLitExpr); ok2 {
							needMode := ir.CapRO
							if len(x.Args) > 1 {
								if mi, ok3 := x.Args[1].(*IntLitExpr); ok3 {
									switch mi.Val {
									case 1:
										needMode = ir.CapWO
									case 2:
										needMode = ir.CapRW
									case 3:
										needMode = ir.CapCtl
									}
								}
							}
							need := ir.UsesRow{Path: sl.Val, Mode: needMode}
							if !ir.UsesSubsumes(effective, need) {
								add("KD6006", "error", x.Span,
									fmt.Sprintf("handler %s opens capability %s without matching uses declaration", fn.Name, need),
									fmt.Sprintf("Add `uses %s` to func %s or its enclosing @island component.", need, fn.Name))
							}
						}
					}
				case strings.HasPrefix(calleeName, "dom."):
					if !hasCapPrefixAndMode(effective, "/dom", ir.CapWO) {
						add("KD6006", "error", x.Span,
							fmt.Sprintf("handler %s calls %s without declaring /dom write capability", fn.Name, calleeName),
							fmt.Sprintf("Add `uses /dom:rw` (or `/dom/<name>:rw`) to func %s or its @island.", fn.Name))
					}
				case strings.HasPrefix(calleeName, "fs."):
					needMode := ir.CapRO
					if calleeName == "fs.write_file" || calleeName == "fs.create_executable" || calleeName == "fs.remove" || calleeName == "fs.mkdir" {
						needMode = ir.CapWO
					}
					if !hasCapPrefixAndMode(effective, "/fs", needMode) {
						add("KD6006", "error", x.Span,
							fmt.Sprintf("handler %s calls %s without declaring /fs:%s capability", fn.Name, calleeName, needMode),
							fmt.Sprintf("Add `uses /fs:%s` (or `/fs/<scope>:%s`) to func %s or its enclosing declaration.", needMode, needMode, fn.Name))
					}
				case strings.HasPrefix(calleeName, "nav."):
					needMode := ir.CapCtl
					if calleeName == "nav.prefetch" {
						needMode = ir.CapRO
					}
					if !hasCapPrefixAndMode(effective, "/nav", needMode) {
						add("KD6006", "error", x.Span,
							fmt.Sprintf("handler %s calls %s without declaring /nav:%s capability", fn.Name, calleeName, needMode),
							fmt.Sprintf("Add `uses /nav:%s` to func %s or its @island.", needMode, fn.Name))
					}
				}
			}
			walkExpr(x.Callee)

		case *UnaryExpr:
			walkExpr(x.Operand)
			if x.Op == "?" {
				ty := ctx.inferExprType(x.Operand)
				if !fn.Fallible && !strings.HasPrefix(fn.RetType, "!") {
					add("KD6009", "error", x.Span, "? requires a fallible function", "Declare the enclosing function with ! or -> !T.")
				} else if !strings.HasPrefix(ty, "!") {
					add("KD6009", "error", x.Span, "? requires a fallible value", "Apply ? to a function returning !T.")
				}
			}
		case *BinaryExpr:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *MemberExpr:
			walkExpr(x.Base)
		case *IndexExpr:
			walkExpr(x.Base)
			walkExpr(x.Index)
		case *ParenExpr:
			walkExpr(x.Inner)
		}
	}

	walkStmt = func(s Stmt) {
		switch x := s.(type) {
		case *LetStmt:
			walkExpr(x.Init)
			types[x.Name] = x.TypeName
			if x.TypeName == "" {
				types[x.Name] = ctx.inferExprType(x.Init)
			}
		case *GuardStmt:
			walkExpr(x.Cond)
			for _, el := range x.Else {
				walkStmt(el)
			}
		case *AssignStmt:
			walkExpr(x.Val)
		case *IfStmt:
			walkExpr(x.Cond)
			for _, t := range x.Then {
				walkStmt(t)
			}
			for _, el := range x.Else {
				walkStmt(el)
			}
		case *ReturnStmt:
			walkExpr(x.Val)
		case *ExprStmt:
			walkExpr(x.Expr)
		}
	}

	for _, st := range fn.Body {
		walkStmt(st)
	}
}

func mergeUses(a, b []ir.UsesRow) []ir.UsesRow {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]ir.UsesRow, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}

func hasCapPrefixAndMode(have []ir.UsesRow, prefix string, needMode ir.CapMode) bool {
	for _, h := range have {
		if (ir.CapPrefixSubsumes(h.Path, prefix) || ir.CapPrefixSubsumes(prefix, h.Path)) && h.Mode.Subsumes(needMode) {
			return true
		}
	}
	return false
}
