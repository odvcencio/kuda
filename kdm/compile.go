package kdm

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// SlotKind identifies a dynamic slot between pre-escaped static byte chunks.
type SlotKind uint8

const (
	SlotText       SlotKind = iota // Dynamic escaped text interpolation `{expr}`
	SlotAttr                       // Dynamic attribute value `attr={expr}` (with URL/bool handling)
	SlotBranch                     // `@if` / `@else if` / `@else`
	SlotLoop                       // `@for (item in items) key={...}`
	SlotMatch                      // `@match (expr) { ... }`
	SlotComponent                  // Nested component invocation `<Card ...>...</Card>`
	SlotSlot                       // `<Slot />` or `<Slot name="..." />`
	SlotIsland                     // Embedded `@island` mount point
	SlotCSRF                       // Hidden `_kd_csrf` input injected inside `<Form>` when CSRFToken is set
	SlotIslandInit                 // Positional arguments for the island's Wasm init export
)

// Slot describes one dynamic emission point separating fused static byte chunks.
type Slot struct {
	Kind       SlotKind
	Expr       Expr
	AttrName   string
	IsURL      bool
	IsBoolAttr bool
	Tag        string // for SlotComponent / SlotIsland
	SlotName   string // for SlotSlot (empty for default slot)
	AttrPlans  []AttrPlan
	Children   []*ComponentPlan // compiled anonymous sub-plans (children / slot fills / branches)
	NamedSlots map[string]*ComponentPlan
	IfPlan     *IfPlan
	ForPlan    *ForPlan
	MatchPlan  *MatchPlan
	IslandID   string
}

// AttrPlan stores a pre-parsed attribute for component invocations.
type AttrPlan struct {
	Name   string
	IsBool bool
	IsExpr bool
	StrVal string
	Expr   Expr
}

// IfBranchPlan holds a compiled condition and sub-plan.
type IfBranchPlan struct {
	Cond Expr
	Body *ComponentPlan
}

// IfPlan holds a compiled `@if` / `@else if` / `@else` block.
type IfPlan struct {
	Branches []IfBranchPlan
	Else     *ComponentPlan
}

// ForPlan holds a compiled `@for` loop.
type ForPlan struct {
	ItemVar  string
	IndexVar string
	Iter     Expr
	Key      Expr
	Body     *ComponentPlan
}

// MatchArmPlan holds a compiled `@match` arm.
type MatchArmPlan struct {
	Wildcard bool
	Variant  string
	BindVars []string
	Literal  Expr
	Body     *ComponentPlan
}

// MatchPlan holds a compiled `@match` expression.
type MatchPlan struct {
	Expr Expr
	Arms []MatchArmPlan
}

// IslandBinding maps one reactive signal/derived expression inside an @island
// to its exact DOM patch path relative to the island's root element.
type IslandBinding struct {
	match *MatchNode
	Index int
	Expr  Expr
	Path  string // slash-separated child index path ("" = island root element)
}

// ComponentPlan is the zero-VDOM compiled representation of a component or
// sub-block: len(Chunks) == len(Slots) + 1 alternating pre-escaped static byte
// slices and dynamic slots.
type ComponentPlan struct {
	Name           string
	Pub            bool
	Island         bool
	Params         []Param
	Uses           []ir.UsesRow
	ScopeHash      string
	ScopedCSS      string
	Chunks         [][]byte
	Slots          []Slot
	Decls          []IslandDecl
	Signals        []*SignalDecl
	Derived        []*DerivedDecl
	Fns            []*FnDecl
	IslandBindings []IslandBinding
	EventBindings  []EventBinding
	kdModules      map[string]*KDModule
}

// EventBinding maps a DOM event inside an @island to its Kuda handler func.
type EventBinding struct {
	Event     string
	Modifiers []string
	Handler   string
	Path      string
	call      *CallExpr
}

// ProgramStats summarizes static-chunk fusion and zero-JS properties.
type ProgramStats struct {
	Components        int  `json:"components"`
	Islands           int  `json:"islands"`
	StaticChunks      int  `json:"static_chunks"`
	StaticBytes       int  `json:"static_bytes"`
	DynamicSlots      int  `json:"dynamic_slots"`
	ScopedStyleBytes  int  `json:"scoped_style_bytes"`
	HasManagedNav     bool `json:"has_managed_nav"`
	HasCanvas         bool `json:"has_canvas"`
	ZeroClientJSByDef bool `json:"zero_client_js"`
}

// Program is a checked, static-chunk-fused .kdm compilation unit.
type Program struct {
	Filename   string
	Package    string
	File       *File
	Uses       []ir.UsesRow
	GlobalCSS  string
	AllCSS     string
	Components map[string]*ComponentPlan
	Order      []string
	Islands    []*ComponentPlan
	KDModules  map[string]*KDModule
	Stats      ProgramStats
}

// Compile parses, checks, scopes CSS, and fuses a .kdm file into a zero-VDOM *Program.
// If any error-severity diagnostics occur, Compile returns nil *Program along with
// all diagnostics and a summary error.
func Compile(filename string, src []byte) (*Program, []Diagnostic, error) {
	file, parseDiags := Parse(filename, src)
	checkDiags := Check(file)
	allDiags := append(parseDiags, checkDiags...)
	if HasErrors(allDiags) {
		return nil, allDiags, fmt.Errorf("kdm: %s failed with %d diagnostic(s):\n%s",
			filename, len(allDiags), RenderDiagnostics(allDiags))
	}
	prog := compileFile(file)
	return prog, allDiags, nil
}

func compileFile(file *File) *Program {
	prog := &Program{
		Filename:   file.Filename,
		Package:    file.Package,
		File:       file,
		Uses:       append([]ir.UsesRow(nil), file.Uses...),
		Components: make(map[string]*ComponentPlan, len(file.Components)),
		KDModules:  file.KDModules,
	}

	var globalCSS bytes.Buffer
	for _, sb := range file.Styles {
		globalCSS.WriteString(sb.ScopedCSS)
	}
	prog.GlobalCSS = globalCSS.String()

	var allCSS bytes.Buffer
	allCSS.WriteString(prog.GlobalCSS)

	compLookup := make(map[string]*ComponentDecl, len(file.Components))
	for _, c := range file.Components {
		compLookup[c.Name] = c
	}

	for _, c := range file.Components {
		cp := &ComponentPlan{
			Name:      c.Name,
			Pub:       c.Pub,
			Island:    c.Island,
			Params:    c.Params,
			Uses:      mergeUses(file.Uses, c.Uses),
			ScopeHash: c.ScopeHash,
			Decls:     c.Decls,
			kdModules: file.KDModules,
		}
		var cssBuf bytes.Buffer
		for _, sb := range c.Styles {
			cssBuf.WriteString(sb.ScopedCSS)
		}
		cp.ScopedCSS = cssBuf.String()
		allCSS.WriteString(cp.ScopedCSS)

		reactiveNames := make(map[string]bool)
		for _, d := range c.Decls {
			switch x := d.(type) {
			case *SignalDecl:
				cp.Signals = append(cp.Signals, x)
				reactiveNames[x.Name] = true
			case *DerivedDecl:
				cp.Derived = append(cp.Derived, x)
				reactiveNames[x.Name] = true
			case *FnDecl:
				cp.Fns = append(cp.Fns, x)
			}
		}

		// Record island metadata and compile fused chunks.
		fb := newFuseBuilder(compLookup, c.ScopeHash, c.Island, reactiveNames, &prog.Stats)
		if c.Island {
			islandDOMID := strings.ToLower(c.Name)
			fb.static.WriteString(`<div id="`)
			writeEscapedAttr(&fb.static, islandDOMID)
			fb.static.WriteString(`" data-kd-island="`)
			writeEscapedAttr(&fb.static, c.Name)
			fb.static.WriteString(`" data-kd-wasm="/assets/`)
			writeEscapedAttr(&fb.static, c.Name)
			fb.static.WriteString(`.wasm"`)
			if len(cp.Params) > 0 && len(cp.Signals) > 0 {
				fb.emitSlot(Slot{Kind: SlotIslandInit, Tag: c.Name})
			}
			if c.ScopeHash != "" && cp.ScopedCSS != "" {
				fb.static.WriteString(` data-kd-s="`)
				fb.static.WriteString(c.ScopeHash)
				fb.static.WriteString(`"`)
			}
			fb.static.WriteByte('>')
			fb.inIslandRoot = true
			fb.domRootPending = true
			fb.fuseNodes(c.Body)
			fb.static.WriteString(`</div>`)
			cp.IslandBindings = fb.islandBindings
			cp.EventBindings = fb.eventBindings
		} else {
			fb.fuseNodes(c.Body)
		}
		cp.Chunks, cp.Slots = fb.finish()

		prog.Components[c.Name] = cp
		prog.Order = append(prog.Order, c.Name)
		prog.Stats.Components++
		prog.Stats.StaticChunks += len(cp.Chunks)
		for _, ch := range cp.Chunks {
			prog.Stats.StaticBytes += len(ch)
		}
		prog.Stats.DynamicSlots += len(cp.Slots)
		if c.Island {
			prog.Islands = append(prog.Islands, cp)
			prog.Stats.Islands++
		}
	}

	prog.AllCSS = allCSS.String()
	prog.Stats.ScopedStyleBytes = len(prog.AllCSS)
	prog.Stats.ZeroClientJSByDef = prog.Stats.Islands == 0
	return prog
}

type fuseBuilder struct {
	compLookup     map[string]*ComponentDecl
	scopeHash      string
	isIsland       bool
	hasScopedCSS   bool
	reactiveNames  map[string]bool
	stats          *ProgramStats
	static         bytes.Buffer
	chunks         [][]byte
	slots          []Slot
	inIslandRoot   bool
	domRootPending bool
	domPath        []int
	islandBindings []IslandBinding
	eventBindings  []EventBinding
	nextBindID     int
}

func newFuseBuilder(compLookup map[string]*ComponentDecl, scopeHash string, isIsland bool, reactive map[string]bool, stats *ProgramStats) *fuseBuilder {
	hasCSS := false
	for _, c := range compLookup {
		if c.ScopeHash == scopeHash && len(c.Styles) > 0 {
			hasCSS = true
			break
		}
	}
	return &fuseBuilder{
		compLookup:    compLookup,
		scopeHash:     scopeHash,
		isIsland:      isIsland,
		hasScopedCSS:  hasCSS,
		reactiveNames: reactive,
		stats:         stats,
	}
}

func (fb *fuseBuilder) emitSlot(s Slot) {
	chunk := make([]byte, fb.static.Len())
	copy(chunk, fb.static.Bytes())
	fb.static.Reset()
	fb.chunks = append(fb.chunks, chunk)
	fb.slots = append(fb.slots, s)
}

func (fb *fuseBuilder) finish() ([][]byte, []Slot) {
	tail := make([]byte, fb.static.Len())
	copy(tail, fb.static.Bytes())
	fb.static.Reset()
	fb.chunks = append(fb.chunks, tail)
	return fb.chunks, fb.slots
}

func (fb *fuseBuilder) currentPath() string {
	if len(fb.domPath) == 0 {
		return ""
	}
	var b strings.Builder
	for i, idx := range fb.domPath {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(strconv.Itoa(idx))
	}
	return b.String()
}

func (fb *fuseBuilder) fuseSub(nodes []Node) *ComponentPlan {
	sub := &fuseBuilder{
		compLookup:    fb.compLookup,
		scopeHash:     fb.scopeHash,
		isIsland:      fb.isIsland,
		hasScopedCSS:  fb.hasScopedCSS,
		reactiveNames: fb.reactiveNames,
		stats:         fb.stats,
	}
	sub.fuseNodes(nodes)
	chunks, slots := sub.finish()
	return &ComponentPlan{
		Chunks: chunks,
		Slots:  slots,
	}
}

func (fb *fuseBuilder) fuseNodes(nodes []Node) {
	childIdx := 0
	for i, n := range nodes {
		switch x := n.(type) {
		case *TextNode:
			writeEscapedHTML(&fb.static, x.Text)
			// In DOM effKids, adjacent text counts as one node unless separated by element.
			if i == 0 {
				childIdx++
			} else if _, prevText := nodes[i-1].(*TextNode); !prevText {
				childIdx++
			}
		case *ExprNode:
			isReactive := fb.isIsland && exprUsesAny(x.Expr, fb.reactiveNames)
			soleChild := len(nodes) == 1
			if isReactive && soleChild && len(fb.domPath) > 0 {
				// Bind directly to the enclosing element's textContent (zero extra DOM nodes!).
				fb.islandBindings = append(fb.islandBindings, IslandBinding{
					Index: fb.nextBindID,
					Expr:  x.Expr,
					Path:  fb.currentPath(),
				})
				fb.nextBindID++
				fb.emitSlot(Slot{Kind: SlotText, Expr: x.Expr})
			} else if isReactive {
				// Wrap mixed-sibling reactive expression in a lightweight marker span
				// so sibling static text is preserved untouched during binary GSXM patching.
				fb.domPath = append(fb.domPath, childIdx)
				bindID := fb.nextBindID
				fb.nextBindID++
				fb.islandBindings = append(fb.islandBindings, IslandBinding{
					Index: bindID,
					Expr:  x.Expr,
					Path:  fb.currentPath(),
				})
				fb.domPath = fb.domPath[:len(fb.domPath)-1]
				fb.static.WriteString(`<span data-kd-b="`)
				fb.static.WriteString(strconv.Itoa(bindID))
				fb.static.WriteString(`">`)
				fb.emitSlot(Slot{Kind: SlotText, Expr: x.Expr})
				fb.static.WriteString(`</span>`)
				childIdx++
			} else {
				fb.emitSlot(Slot{Kind: SlotText, Expr: x.Expr})
				childIdx++
			}
		case *ElemNode:
			fb.fuseElem(x, &childIdx)
		case *IfNode:
			ip := &IfPlan{
				Branches: make([]IfBranchPlan, len(x.Branches)),
			}
			for bi, br := range x.Branches {
				ip.Branches[bi] = IfBranchPlan{
					Cond: br.Cond,
					Body: fb.fuseSub(br.Body),
				}
			}
			if len(x.Else) > 0 {
				ip.Else = fb.fuseSub(x.Else)
			}
			fb.emitSlot(Slot{Kind: SlotBranch, IfPlan: ip})
			childIdx++
		case *ForNode:
			fp := &ForPlan{
				ItemVar:  x.ItemVar,
				IndexVar: x.IndexVar,
				Iter:     x.Iter,
				Key:      x.Key,
				Body:     fb.fuseSub(x.Body),
			}
			fb.emitSlot(Slot{Kind: SlotLoop, ForPlan: fp})
			childIdx++
		case *MatchNode:
			mp := &MatchPlan{
				Expr: x.Expr,
				Arms: make([]MatchArmPlan, len(x.Arms)),
			}
			for ai, arm := range x.Arms {
				mp.Arms[ai] = MatchArmPlan{
					Wildcard: arm.Wildcard,
					Variant:  arm.Variant,
					BindVars: arm.BindVars,
					Literal:  arm.Literal,
					Body:     fb.fuseSub(arm.Body),
				}
			}
			if fb.isIsland && x.enum != nil && exprUsesAny(x.Expr, fb.reactiveNames) {
				wrap := len(nodes) != 1 || len(fb.domPath) == 0
				if wrap {
					fb.domPath = append(fb.domPath, childIdx)
					fmt.Fprintf(&fb.static, "<span data-kd-b=\"%d\">", fb.nextBindID)
				}
				fb.islandBindings = append(fb.islandBindings, IslandBinding{Index: fb.nextBindID, Expr: x.Expr, Path: fb.currentPath(), match: x})
				fb.nextBindID++
				fb.emitSlot(Slot{Kind: SlotMatch, MatchPlan: mp})
				if wrap {
					fb.static.WriteString("</span>")
					fb.domPath = fb.domPath[:len(fb.domPath)-1]
				}
			} else {
				fb.emitSlot(Slot{Kind: SlotMatch, MatchPlan: mp})
			}
			childIdx++
		}
	}
}

func (fb *fuseBuilder) fuseElem(el *ElemNode, childIdx *int) {
	// Built-in <Slot /> / <Slot name="..." /> composition primitive.
	if el.Tag == "Slot" {
		slotName := ""
		for _, a := range el.Attrs {
			if a.Name == "name" {
				slotName = a.StrVal
			}
		}
		var fallback *ComponentPlan
		if len(el.Children) > 0 {
			fallback = fb.fuseSub(el.Children)
		}
		s := Slot{Kind: SlotSlot, SlotName: slotName}
		if fallback != nil {
			s.Children = []*ComponentPlan{fallback}
		}
		fb.emitSlot(s)
		return
	}

	// Built-in <Link href="..." prefetch="hover|viewport|none" transition> primitive.
	if el.Tag == "Link" {
		fb.stats.HasManagedNav = true
		fb.static.WriteString("<a")
		fb.writeScopeAttr()
		for _, a := range el.Attrs {
			switch a.Name {
			case "prefetch":
				fb.writeStaticOrDynamicAttr("data-kd-prefetch", a)
			case "transition":
				fb.static.WriteString(" data-kd-view-transition")
			default:
				fb.writeAttr(a)
			}
		}
		fb.static.WriteByte('>')
		fb.fuseNodes(el.Children)
		fb.static.WriteString("</a>")
		*childIdx++
		return
	}

	// Built-in progressive <Form action={fn_name} method="post"> primitive.
	if el.Tag == "Form" {
		method := "post"
		actionName := ""
		actionURL := ""
		for _, a := range el.Attrs {
			switch strings.ToLower(a.Name) {
			case "method":
				if !a.IsExpr && !a.IsBool && strings.TrimSpace(a.StrVal) != "" {
					method = strings.ToLower(strings.TrimSpace(a.StrVal))
				}
			case "action":
				if a.IsExpr {
					if id, ok := a.ExprVal.(*IdentExpr); ok {
						actionName = id.Name
						actionURL = "/_kuda/action/" + id.Name
					} else if sl, ok2 := a.ExprVal.(*StrLitExpr); ok2 {
						actionURL = sl.Val
					}
				} else if !a.IsBool {
					actionURL = a.StrVal
				}
			}
		}
		fb.static.WriteString(`<form`)
		fb.writeScopeAttr()
		fb.static.WriteString(` method="`)
		writeEscapedAttr(&fb.static, method)
		fb.static.WriteByte('"')
		if actionURL != "" {
			if safe, ok := SafeURL(actionURL); ok {
				fb.static.WriteString(` action="`)
				writeEscapedAttr(&fb.static, safe)
				fb.static.WriteByte('"')
			}
		}
		if actionName != "" {
			fb.static.WriteString(` data-kd-action="`)
			writeEscapedAttr(&fb.static, actionName)
			fb.static.WriteByte('"')
		}
		for _, a := range el.Attrs {
			al := strings.ToLower(a.Name)
			if al == "method" || al == "action" {
				continue
			}
			fb.writeAttr(a)
		}
		fb.static.WriteByte('>')
		if method != "get" {
			fb.emitSlot(Slot{Kind: SlotCSRF})
		}
		fb.fuseNodes(el.Children)
		fb.static.WriteString("</form>")
		*childIdx++
		return
	}

	// Built-in <CanvasBoard scene="..." /> slot for scene3d / Selena shaders.
	if el.Tag == "CanvasBoard" {
		fb.stats.HasCanvas = true
		fb.static.WriteString(`<canvas data-kd-canvas="1"`)
		fb.writeScopeAttr()
		for _, a := range el.Attrs {
			if a.Name == "scene" {
				fb.writeStaticOrDynamicAttr("data-kd-scene", a)
			} else {
				fb.writeAttr(a)
			}
		}
		fb.static.WriteString("></canvas>")
		*childIdx++
		return
	}

	// Nested component or @island invocation.
	if IsComponentTag(el.Tag) {
		isIsl := false
		if target, ok := fb.compLookup[el.Tag]; ok && target.Island {
			isIsl = true
		}
		attrPlans := make([]AttrPlan, 0, len(el.Attrs))
		for _, a := range el.Attrs {
			attrPlans = append(attrPlans, AttrPlan{
				Name:   a.Name,
				IsBool: a.IsBool,
				IsExpr: a.IsExpr,
				StrVal: a.StrVal,
				Expr:   a.ExprVal,
			})
		}
		var defaultNodes []Node
		named := make(map[string][]Node)
		for _, ch := range el.Children {
			if ce, ok := ch.(*ElemNode); ok {
				if slotName := extractSlotAttr(ce); slotName != "" {
					cpElem := *ce
					cpElem.Attrs = stripAttr(ce.Attrs, "slot")
					named[slotName] = append(named[slotName], &cpElem)
					continue
				}
			}
			defaultNodes = append(defaultNodes, ch)
		}
		s := Slot{
			Kind:      SlotComponent,
			Tag:       el.Tag,
			AttrPlans: attrPlans,
		}
		if isIsl {
			s.Kind = SlotIsland
			s.IslandID = strings.ToLower(el.Tag)
		}
		if len(defaultNodes) > 0 {
			s.Children = []*ComponentPlan{fb.fuseSub(defaultNodes)}
		}
		if len(named) > 0 {
			s.NamedSlots = make(map[string]*ComponentPlan, len(named))
			for k, ns := range named {
				s.NamedSlots[k] = fb.fuseSub(ns)
			}
		}
		fb.emitSlot(s)
		*childIdx++
		return
	}

	// Standard HTML element fused straight into static byte buffer.
	pushed := false
	if fb.inIslandRoot {
		if fb.domRootPending {
			// The first element inside the island wrapper is `root` in cap_bridge.go.
			fb.domRootPending = false
		} else {
			fb.domPath = append(fb.domPath, *childIdx)
			pushed = true
		}
	}

	tagLow := strings.ToLower(el.Tag)
	fb.static.WriteByte('<')
	fb.static.WriteString(tagLow)
	fb.writeScopeAttr()
	for _, a := range el.Attrs {
		if a.IsEvent {
			// Record event binding metadata as safe data attribute (zero inline JS!).
			handler := FormatExpr(a.ExprVal)
			call, _ := a.ExprVal.(*CallExpr)
			if call != nil {
				handler = fmt.Sprintf("__kd_event_%d", len(fb.eventBindings))
			}
			fb.static.WriteString(` data-kd-on-`)
			fb.static.WriteString(strings.ToLower(a.Name))
			fb.static.WriteString(`="`)
			writeEscapedAttr(&fb.static, handler)
			fb.static.WriteByte('"')
			if len(a.Modifiers) > 0 {
				fb.static.WriteString(` data-kd-mod-`)
				fb.static.WriteString(strings.ToLower(a.Name))
				fb.static.WriteString(`="`)
				writeEscapedAttr(&fb.static, strings.Join(a.Modifiers, ","))
				fb.static.WriteByte('"')
			}
			fb.eventBindings = append(fb.eventBindings, EventBinding{
				Event:     strings.ToLower(a.Name),
				Modifiers: a.Modifiers,
				Handler:   handler,
				call:      call,
				Path:      fb.currentPath(),
			})
			continue
		}
		fb.writeAttr(a)
	}
	fb.static.WriteByte('>')
	if IsComponentTag(el.Tag) || !isHTMLVoidTag(tagLow) {
		fb.fuseNodes(el.Children)
		fb.static.WriteString("</")
		fb.static.WriteString(tagLow)
		fb.static.WriteByte('>')
	}
	if pushed {
		fb.domPath = fb.domPath[:len(fb.domPath)-1]
	} else if fb.inIslandRoot && !fb.domRootPending && len(fb.domPath) == 0 {
		// Finished root element inside island wrapper.
		fb.inIslandRoot = false
	}
	*childIdx++
}

func (fb *fuseBuilder) writeScopeAttr() {
	if fb.hasScopedCSS && fb.scopeHash != "" {
		fb.static.WriteString(` data-kd-s="`)
		fb.static.WriteString(fb.scopeHash)
		fb.static.WriteByte('"')
	}
}

func (fb *fuseBuilder) writeStaticOrDynamicAttr(htmlName string, a Attr) {
	if a.IsBool {
		fb.static.WriteByte(' ')
		fb.static.WriteString(htmlName)
		return
	}
	if a.IsExpr {
		fb.emitSlot(Slot{
			Kind:     SlotAttr,
			AttrName: htmlName,
			IsURL:    urlAttrs[strings.ToLower(htmlName)],
			Expr:     a.ExprVal,
		})
		return
	}
	if urlAttrs[strings.ToLower(htmlName)] {
		safe, ok := SafeURL(a.StrVal)
		if !ok {
			return
		}
		fb.static.WriteByte(' ')
		fb.static.WriteString(htmlName)
		fb.static.WriteString(`="`)
		writeEscapedAttr(&fb.static, safe)
		fb.static.WriteByte('"')
		return
	}
	fb.static.WriteByte(' ')
	fb.static.WriteString(htmlName)
	fb.static.WriteString(`="`)
	writeEscapedAttr(&fb.static, a.StrVal)
	fb.static.WriteByte('"')
}

func (fb *fuseBuilder) writeAttr(a Attr) {
	fb.writeStaticOrDynamicAttr(a.Name, a)
}

func extractSlotAttr(el *ElemNode) string {
	for _, a := range el.Attrs {
		if a.Name == "slot" && !a.IsExpr && !a.IsBool {
			return a.StrVal
		}
	}
	return ""
}

func stripAttr(attrs []Attr, name string) []Attr {
	out := make([]Attr, 0, len(attrs))
	for _, a := range attrs {
		if a.Name == name {
			continue
		}
		out = append(out, a)
	}
	return out
}

func exprUsesAny(e Expr, names map[string]bool) bool {
	if e == nil || len(names) == 0 {
		return false
	}
	switch x := e.(type) {
	case *IdentExpr:
		return names[x.Name]
	case *UnaryExpr:
		return exprUsesAny(x.Operand, names)
	case *BinaryExpr:
		return exprUsesAny(x.Left, names) || exprUsesAny(x.Right, names)
	case *MemberExpr:
		return exprUsesAny(x.Base, names)
	case *IndexExpr:
		return exprUsesAny(x.Base, names) || exprUsesAny(x.Index, names)
	case *CallExpr:
		if exprUsesAny(x.Callee, names) {
			return true
		}
		for _, a := range x.Args {
			if exprUsesAny(a, names) {
				return true
			}
		}
	case *ParenExpr:
		return exprUsesAny(x.Inner, names)
	}
	return false
}
