package kdm

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ValueKind discriminates runtime prop values passed to streaming SSR.
type ValueKind uint8

const (
	ValNull ValueKind = iota
	ValBool
	ValInt
	ValFloat
	ValStr
	ValList
	ValVariant
	ValFields
)

// Value is a compact tagged union for zero-VDOM streaming SSR props.
type Value struct {
	Kind    ValueKind
	Bool    bool
	Int     int64
	Float   float64
	Str     string
	List    []Value
	Variant string
	Payload []Value
	Fields  map[string]Value
}

func NullVal() Value                     { return Value{Kind: ValNull} }
func BoolVal(v bool) Value               { return Value{Kind: ValBool, Bool: v} }
func IntVal(v int64) Value               { return Value{Kind: ValInt, Int: v} }
func FloatVal(v float64) Value           { return Value{Kind: ValFloat, Float: v} }
func StrVal(v string) Value              { return Value{Kind: ValStr, Str: v} }
func ListVal(vs ...Value) Value          { return Value{Kind: ValList, List: vs} }
func StructVal(m map[string]Value) Value { return Value{Kind: ValFields, Fields: m} }
func VariantVal(name string, args ...Value) Value {
	return Value{Kind: ValVariant, Variant: name, Payload: args}
}

// Props is the typed prop bag passed to RenderSSR / RenderPage.
type Props map[string]Value

// SSROptions configures component fragment rendering.
type SSROptions struct {
	DefaultSlot *ComponentPlan
	NamedSlots  map[string]*ComponentPlan
	CSRFToken   string // injected as hidden `_kd_csrf` input inside `<Form>` tags
}

// PageOptions configures full HTML5 document streaming SSR.
type PageOptions struct {
	Title           string
	Lang            string // defaults to "en"
	Description     string
	StyleNonce      string // optional; CSPRNG 128-bit hex nonce generated when empty
	ScriptNonce     string // optional; generated only when emitting scripts
	WasmURL         string // optional URL emitted ONLY when page has @island components
	WasmSRI         string // optional sha384-... SRI integrity digest
	ClientJSURL     string // optional client bridge JS URL emitted ONLY when page has @island components
	ClientJSSRI     string // optional sha384-... SRI integrity digest
	ClientJSBytes   int    // byte size reported in PageResult when ClientJSURL is attached
	ClientWasmBytes int    // byte size reported in PageResult when WasmURL is attached
	NavLoaderURL    string // explicit opt-in nav loader (strictly ignored when empty)
	ExtraCSS        string // optional pre-sanitized token CSS
	CSRFToken       string // injected as hidden `_kd_csrf` input inside `<Form>` tags
	DefaultSlot     *ComponentPlan
	HasIslands      bool // overrides prog.Stats.Islands when wrapping island route inside static layout
}

// PageResult reports security headers and exact wire-byte accounting for RenderPage.
type PageResult struct {
	CSPHeader       string
	StyleNonce      string
	ScriptNonce     string
	ClientJSBytes   int
	ClientWasmBytes int
	StaticBytes     int
	HTMLBytes       int
	HasIslands      bool
}

// RenderSSR streams a compiled .kdm component directly to w with zero VDOM
// allocations and context-aware HTML/attribute/URL escaping.
func RenderSSR(w io.Writer, prog *Program, componentName string, props Props, opts *SSROptions) error {
	if prog == nil {
		return fmt.Errorf("kdm: nil program")
	}
	cp, ok := prog.Components[componentName]
	if !ok {
		return fmt.Errorf("kdm: unknown component %q", componentName)
	}
	if len(cp.Slots) == 0 {
		if len(cp.Chunks) == 0 || len(cp.Chunks[0]) == 0 {
			return nil
		}
		_, err := w.Write(cp.Chunks[0])
		return err
	}
	scope := makeScope(cp, props, prog.KDModules)
	ctx := ssrCtx{
		prog: prog,
	}
	if opts != nil {
		ctx.defaultSlot = opts.DefaultSlot
		ctx.namedSlots = opts.NamedSlots
		ctx.csrfToken = opts.CSRFToken
	}
	_, err := ctx.renderPlan(w, cp, scope)
	return err
}

// RenderPage streams a full HTML5 document with auto-inlined hash-scoped
// <style nonce="...">, strict Nonce CSP Level 3 header, SRI sha384 tags for
// interactive @island bundles, and strictly 0 client JS/WASM bytes on pure
// static pages.
func RenderPage(w io.Writer, prog *Program, componentName string, props Props, opts PageOptions) (*PageResult, error) {
	if prog == nil {
		return nil, fmt.Errorf("kdm: nil program")
	}
	cp, ok := prog.Components[componentName]
	if !ok {
		return nil, fmt.Errorf("kdm: unknown component %q", componentName)
	}

	cw := &countingWriter{w: w}
	res := &PageResult{
		HasIslands: prog.Stats.Islands > 0 || opts.HasIslands,
	}

	lang := opts.Lang
	if lang == "" {
		lang = "en"
	}

	styleNonce := opts.StyleNonce
	if styleNonce == "" && (prog.AllCSS != "" || opts.ExtraCSS != "") {
		n, err := genNonce()
		if err != nil {
			return nil, err
		}
		styleNonce = n
	}
	res.StyleNonce = styleNonce

	emitScript := res.HasIslands && (opts.ClientJSURL != "" || opts.WasmURL != "")
	if opts.NavLoaderURL != "" {
		emitScript = true
	}
	scriptNonce := opts.ScriptNonce
	if emitScript && scriptNonce == "" {
		n, err := genNonce()
		if err != nil {
			return nil, err
		}
		scriptNonce = n
	}
	res.ScriptNonce = scriptNonce

	// Build strict Nonce CSP Level 3 header.
	var csp strings.Builder
	csp.WriteString("default-src 'none'; ")
	if emitScript {
		csp.WriteString("script-src 'nonce-")
		csp.WriteString(scriptNonce)
		csp.WriteString("' 'wasm-unsafe-eval'; ")
	} else {
		csp.WriteString("script-src 'none'; ")
	}
	if styleNonce != "" {
		csp.WriteString("style-src 'nonce-")
		csp.WriteString(styleNonce)
		csp.WriteString("'; ")
	} else {
		csp.WriteString("style-src 'self'; ")
	}
	csp.WriteString("img-src 'self' data:; connect-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'")
	res.CSPHeader = csp.String()

	// Stream HTML5 head.
	if _, err := cw.writeStr(`<!doctype html><html lang="`); err != nil {
		return nil, err
	}
	writeEscapedAttr(cw, lang)
	if _, err := cw.writeStr(`"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">`); err != nil {
		return nil, err
	}
	if opts.Title != "" {
		if _, err := cw.writeStr("<title>"); err != nil {
			return nil, err
		}
		writeEscapedHTML(cw, opts.Title)
		if _, err := cw.writeStr("</title>"); err != nil {
			return nil, err
		}
	}
	if opts.Description != "" {
		if _, err := cw.writeStr(`<meta name="description" content="`); err != nil {
			return nil, err
		}
		writeEscapedAttr(cw, opts.Description)
		if _, err := cw.writeStr(`">`); err != nil {
			return nil, err
		}
	}
	if prog.AllCSS != "" || opts.ExtraCSS != "" {
		if _, err := cw.writeStr(`<style nonce="`); err != nil {
			return nil, err
		}
		writeEscapedAttr(cw, styleNonce)
		if _, err := cw.writeStr(`">`); err != nil {
			return nil, err
		}
		if opts.ExtraCSS != "" {
			if _, err := cw.writeStr(opts.ExtraCSS); err != nil {
				return nil, err
			}
		}
		if prog.AllCSS != "" {
			if _, err := cw.writeStr(prog.AllCSS); err != nil {
				return nil, err
			}
		}
		if _, err := cw.writeStr("</style>"); err != nil {
			return nil, err
		}
	}
	if _, err := cw.writeStr("</head><body>"); err != nil {
		return nil, err
	}

	// Stream component body directly via zero-VDOM static-chunk fusion.
	scope := makeScope(cp, props, prog.KDModules)
	ctx := &ssrCtx{
		prog:        prog,
		defaultSlot: opts.DefaultSlot,
		csrfToken:   opts.CSRFToken,
	}
	staticN, err := ctx.renderPlan(cw, cp, scope)
	if err != nil {
		return nil, err
	}
	res.StaticBytes = staticN

	// Strictly emit ZERO <script> tags when page has zero @island components
	// (unless caller explicitly supplied NavLoaderURL).
	if emitScript {
		if opts.NavLoaderURL != "" {
			if safe, ok := SafeURL(opts.NavLoaderURL); ok {
				if _, err := cw.writeStr(`<script nonce="`); err != nil {
					return nil, err
				}
				writeEscapedAttr(cw, scriptNonce)
				if _, err := cw.writeStr(`" defer src="`); err != nil {
					return nil, err
				}
				writeEscapedAttr(cw, safe)
				if _, err := cw.writeStr(`"></script>`); err != nil {
					return nil, err
				}
			}
		}
		if res.HasIslands && opts.ClientJSURL != "" {
			if safe, ok := SafeURL(opts.ClientJSURL); ok {
				if _, err := cw.writeStr(`<script type="module" nonce="`); err != nil {
					return nil, err
				}
				writeEscapedAttr(cw, scriptNonce)
				if _, err := cw.writeStr(`" src="`); err != nil {
					return nil, err
				}
				writeEscapedAttr(cw, safe)
				if _, err := cw.writeStr(`"`); err != nil {
					return nil, err
				}
				if opts.ClientJSSRI != "" {
					if _, err := cw.writeStr(` integrity="`); err != nil {
						return nil, err
					}
					writeEscapedAttr(cw, opts.ClientJSSRI)
					if _, err := cw.writeStr(`" crossorigin="anonymous"`); err != nil {
						return nil, err
					}
				}
				if opts.WasmURL != "" {
					if sw, ok2 := SafeURL(opts.WasmURL); ok2 {
						if _, err := cw.writeStr(` data-kd-wasm="`); err != nil {
							return nil, err
						}
						writeEscapedAttr(cw, sw)
						if _, err := cw.writeStr(`"`); err != nil {
							return nil, err
						}
					}
				}
				if opts.WasmSRI != "" {
					if _, err := cw.writeStr(` data-kd-wasm-sri="`); err != nil {
						return nil, err
					}
					writeEscapedAttr(cw, opts.WasmSRI)
					if _, err := cw.writeStr(`"`); err != nil {
						return nil, err
					}
				}
				if _, err := cw.writeStr("></script>"); err != nil {
					return nil, err
				}
				res.ClientJSBytes = opts.ClientJSBytes
				res.ClientWasmBytes = opts.ClientWasmBytes
			}
		} else if res.HasIslands && opts.WasmURL != "" {
			res.ClientWasmBytes = opts.ClientWasmBytes
		}
	}

	if _, err := cw.writeStr("</body></html>"); err != nil {
		return nil, err
	}
	res.HTMLBytes = cw.n
	return res, cw.err
}

type ssrCtx struct {
	prog        *Program
	defaultSlot *ComponentPlan
	namedSlots  map[string]*ComponentPlan
	csrfToken   string
}

type envFrame struct {
	parent    *envFrame
	vars      Props
	kdModules map[string]*KDModule
	err       error
}

func (e *envFrame) lookupKDModules() map[string]*KDModule {
	for cur := e; cur != nil; cur = cur.parent {
		if len(cur.kdModules) > 0 {
			return cur.kdModules
		}
	}
	return nil
}

func (e *envFrame) get(name string) (Value, bool) {
	for cur := e; cur != nil; cur = cur.parent {
		if cur.vars != nil {
			if v, ok := cur.vars[name]; ok {
				return v, true
			}
		}
	}
	return Value{}, false
}

func makeScope(cp *ComponentPlan, props Props, kdModules ...map[string]*KDModule) *envFrame {
	var km map[string]*KDModule
	if len(kdModules) > 0 {
		km = kdModules[0]
	}
	// Zero-allocation fast path when a static component takes no props, decls, or .kd modules.
	if len(cp.Params) == 0 && len(cp.Decls) == 0 && len(props) == 0 && len(km) == 0 {
		return nil
	}
	vars := make(Props, len(props)+len(cp.Params)+len(cp.Signals)+len(cp.Derived))
	for k, v := range props {
		vars[k] = v
	}
	scope := &envFrame{vars: vars, kdModules: km}
	for _, p := range cp.Params {
		if _, ok := vars[p.Name]; !ok && p.Default != nil {
			vars[p.Name] = evalExpr(p.Default, scope)
		}
	}
	for _, s := range cp.Signals {
		vars[s.Name] = evalExpr(s.Init, scope)
	}
	for _, d := range cp.Derived {
		vars[d.Name] = evalExpr(d.Expr, scope)
	}
	return scope
}

func (c *ssrCtx) renderPlan(w io.Writer, cp *ComponentPlan, scope *envFrame) (int, error) {
	if scope != nil && scope.err != nil {
		return 0, scope.err
	}
	staticBytes := 0
	for i, chunk := range cp.Chunks {
		if len(chunk) > 0 {
			n, err := w.Write(chunk)
			staticBytes += n
			if err != nil {
				return staticBytes, err
			}
		}
		if i >= len(cp.Slots) {
			continue
		}
		sn, err := c.renderSlot(w, cp.Slots[i], scope)
		staticBytes += sn
		if err != nil {
			return staticBytes, err
		}
		if scope != nil && scope.err != nil {
			return staticBytes, scope.err
		}
	}
	return staticBytes, nil
}

// renderPlanWithKey stamps data-kd-key="..." onto the opening HTML tag of the
// first chunk inside a keyed @for loop.
func (c *ssrCtx) renderPlanWithKey(w io.Writer, cp *ComponentPlan, scope *envFrame, key string) (int, error) {
	if scope.err != nil {
		return 0, scope.err
	}
	stamped := false
	staticBytes := 0
	for i, chunk := range cp.Chunks {
		if len(chunk) > 0 {
			if !stamped && key != "" && chunk[0] == '<' && len(chunk) > 1 && chunk[1] != '/' {
				stamped = true
				// Find end of tag name (first space, '>', or '/').
				cut := 1
				for cut < len(chunk) && chunk[cut] != ' ' && chunk[cut] != '>' && chunk[cut] != '/' {
					cut++
				}
				n1, err := w.Write(chunk[:cut])
				staticBytes += n1
				if err != nil {
					return staticBytes, err
				}
				if _, err := io.WriteString(w, ` data-kd-key="`); err != nil {
					return staticBytes, err
				}
				writeEscapedAttr(w, key)
				if _, err := io.WriteString(w, `"`); err != nil {
					return staticBytes, err
				}
				n2, err := w.Write(chunk[cut:])
				staticBytes += n2
				if err != nil {
					return staticBytes, err
				}
			} else {
				n, err := w.Write(chunk)
				staticBytes += n
				if err != nil {
					return staticBytes, err
				}
			}
		}
		if i >= len(cp.Slots) {
			continue
		}
		sn, err := c.renderSlot(w, cp.Slots[i], scope)
		staticBytes += sn
		if err != nil {
			return staticBytes, err
		}
		if scope.err != nil {
			return staticBytes, scope.err
		}
	}
	return staticBytes, nil
}

func (c *ssrCtx) renderSlot(w io.Writer, s Slot, scope *envFrame) (int, error) {
	switch s.Kind {
	case SlotIslandInit:
		return 0, writeIslandInit(w, c.prog.Components[s.Tag], scope)

	case SlotText:
		v := evalExpr(s.Expr, scope)
		return 0, writeValueHTML(w, v)

	case SlotAttr:
		v := evalExpr(s.Expr, scope)
		if v.Kind == ValNull {
			return 0, nil
		}
		if v.Kind == ValBool {
			if !v.Bool {
				return 0, nil
			}
			_, err := io.WriteString(w, " "+s.AttrName)
			return 0, err
		}
		str := valueToString(v)
		if s.IsURL {
			safe, ok := SafeURL(str)
			if !ok {
				// Fail closed on unsafe dynamic URLs at SSR time.
				return 0, nil
			}
			str = safe
		}
		if _, err := io.WriteString(w, " "+s.AttrName+`="`); err != nil {
			return 0, err
		}
		writeEscapedAttr(w, str)
		_, err := io.WriteString(w, `"`)
		return 0, err

	case SlotBranch:
		ip := s.IfPlan
		for _, br := range ip.Branches {
			if valueTruthy(evalExpr(br.Cond, scope)) {
				return c.renderPlan(w, br.Body, scope)
			}
		}
		if ip.Else != nil {
			return c.renderPlan(w, ip.Else, scope)
		}
		return 0, nil

	case SlotLoop:
		fp := s.ForPlan
		iter := evalExpr(fp.Iter, scope)
		if iter.Kind != ValList || len(iter.List) == 0 {
			return 0, nil
		}
		totalStatic := 0
		for idx, item := range iter.List {
			childVars := make(Props, 2)
			childVars[fp.ItemVar] = item
			if fp.IndexVar != "" {
				childVars[fp.IndexVar] = IntVal(int64(idx))
			}
			childScope := &envFrame{parent: scope, vars: childVars}
			if fp.Key != nil {
				keyStr := valueToString(evalExpr(fp.Key, childScope))
				n, err := c.renderPlanWithKey(w, fp.Body, childScope, keyStr)
				totalStatic += n
				if err != nil {
					return totalStatic, err
				}
				continue
			}
			n, err := c.renderPlan(w, fp.Body, childScope)
			totalStatic += n
			if err != nil {
				return totalStatic, err
			}
		}
		return totalStatic, nil

	case SlotMatch:
		mp := s.MatchPlan
		subj := evalExpr(mp.Expr, scope)
		for _, arm := range mp.Arms {
			if arm.Wildcard {
				return c.renderPlan(w, arm.Body, scope)
			}
			if arm.Literal != nil {
				lit := evalExpr(arm.Literal, scope)
				if valuesEqual(subj, lit) {
					return c.renderPlan(w, arm.Body, scope)
				}
				continue
			}
			if subj.Kind == ValVariant && subj.Variant == arm.Variant {
				armScope := scope
				if len(arm.BindVars) > 0 {
					av := make(Props, len(arm.BindVars))
					for i, bv := range arm.BindVars {
						if i < len(subj.Payload) {
							av[bv] = subj.Payload[i]
						}
					}
					armScope = &envFrame{parent: scope, vars: av}
				}
				return c.renderPlan(w, arm.Body, armScope)
			}
		}
		return 0, nil

	case SlotSlot:
		if s.SlotName == "" {
			if c.defaultSlot != nil {
				return c.renderPlan(w, c.defaultSlot, scope)
			}
		} else if c.namedSlots != nil {
			if ns, ok := c.namedSlots[s.SlotName]; ok {
				return c.renderPlan(w, ns, scope)
			}
		}
		if len(s.Children) > 0 {
			return c.renderPlan(w, s.Children[0], scope)
		}
		return 0, nil

	case SlotCSRF:
		if c.csrfToken == "" {
			return 0, nil
		}
		if _, err := io.WriteString(w, `<input type="hidden" name="_kd_csrf" value="`); err != nil {
			return 0, err
		}
		writeEscapedAttr(w, c.csrfToken)
		_, err := io.WriteString(w, `">`)
		return 0, err

	case SlotComponent, SlotIsland:
		target, ok := c.prog.Components[s.Tag]
		if !ok {
			return 0, fmt.Errorf("kdm: unknown component %q", s.Tag)
		}
		childProps := make(Props, len(s.AttrPlans))
		for _, ap := range s.AttrPlans {
			if ap.IsBool {
				childProps[ap.Name] = BoolVal(true)
			} else if ap.IsExpr {
				childProps[ap.Name] = evalExpr(ap.Expr, scope)
			} else {
				childProps[ap.Name] = StrVal(ap.StrVal)
			}
		}
		var childDefault *ComponentPlan
		if len(s.Children) > 0 {
			childDefault = s.Children[0]
		}
		return c.renderComponentCall(w, target, childProps, scope, childDefault, s.NamedSlots)
	}
	return 0, nil
}

func (c *ssrCtx) renderComponentCall(w io.Writer, target *ComponentPlan, childProps Props, callerScope *envFrame, defSlot *ComponentPlan, named map[string]*ComponentPlan) (int, error) {
	// Capture caller-scoped slot plans safely by pre-rendering only if nested slots reference caller scope.
	// Using a lightweight wrapper plan lets callerScope stay intact even for nested layouts!
	savedDef, savedNamed := c.defaultSlot, c.namedSlots
	c.defaultSlot = wrapScopedPlan(defSlot, callerScope, c.prog, savedDef, savedNamed)
	if len(named) > 0 {
		wrapped := make(map[string]*ComponentPlan, len(named))
		for k, p := range named {
			wrapped[k] = wrapScopedPlan(p, callerScope, c.prog, savedDef, savedNamed)
		}
		c.namedSlots = wrapped
	} else {
		c.namedSlots = nil
	}
	defer func() {
		c.defaultSlot = savedDef
		c.namedSlots = savedNamed
	}()
	return c.renderPlan(w, target, makeScope(target, childProps, c.prog.KDModules))
}

func wrapScopedPlan(p *ComponentPlan, scope *envFrame, prog *Program, def *ComponentPlan, named map[string]*ComponentPlan) *ComponentPlan {
	if p == nil || len(p.Slots) == 0 {
		return p
	}
	// Pre-render slot subtree once in caller scope into a single pre-escaped static chunk.
	var buf strings.Builder
	sub := &ssrCtx{prog: prog, defaultSlot: def, namedSlots: named}
	if _, err := sub.renderPlan(&buf, p, scope); err != nil {
		return p
	}
	return &ComponentPlan{Chunks: [][]byte{[]byte(buf.String())}}
}

// ── Expression evaluator for SSR ──────────────────────────────────────────────

func evalExpr(e Expr, scope *envFrame) Value {
	if e == nil {
		return NullVal()
	}
	switch x := e.(type) {
	case *IdentExpr:
		if v, ok := scope.get(x.Name); ok {
			return v
		}
		return NullVal()
	case *IntLitExpr:
		return IntVal(x.Val)
	case *FloatLitExpr:
		return FloatVal(x.Val)
	case *StrLitExpr:
		return StrVal(x.Val)
	case *BoolLitExpr:
		return BoolVal(x.Val)
	case *ParenExpr:
		return evalExpr(x.Inner, scope)
	case *UnaryExpr:
		v := evalExpr(x.Operand, scope)
		switch x.Op {
		case "!":
			return BoolVal(!valueTruthy(v))
		case "-":
			if v.Kind == ValFloat {
				return FloatVal(-v.Float)
			}
			return IntVal(-v.Int)
		}
	case *BinaryExpr:
		if x.Op == "&&" {
			l := evalExpr(x.Left, scope)
			if !valueTruthy(l) {
				return BoolVal(false)
			}
			return BoolVal(valueTruthy(evalExpr(x.Right, scope)))
		}
		if x.Op == "||" {
			l := evalExpr(x.Left, scope)
			if valueTruthy(l) {
				return BoolVal(true)
			}
			return BoolVal(valueTruthy(evalExpr(x.Right, scope)))
		}
		l := evalExpr(x.Left, scope)
		r := evalExpr(x.Right, scope)
		switch x.Op {
		case "+":
			if l.Kind == ValStr || r.Kind == ValStr {
				return StrVal(valueToString(l) + valueToString(r))
			}
			if l.Kind == ValFloat || r.Kind == ValFloat {
				return FloatVal(toFloat(l) + toFloat(r))
			}
			return IntVal(l.Int + r.Int)
		case "-":
			if l.Kind == ValFloat || r.Kind == ValFloat {
				return FloatVal(toFloat(l) - toFloat(r))
			}
			return IntVal(l.Int - r.Int)
		case "*":
			if l.Kind == ValFloat || r.Kind == ValFloat {
				return FloatVal(toFloat(l) * toFloat(r))
			}
			return IntVal(l.Int * r.Int)
		case "/":
			if l.Kind == ValFloat || r.Kind == ValFloat {
				d := toFloat(r)
				if d == 0 {
					return FloatVal(0)
				}
				return FloatVal(toFloat(l) / d)
			}
			if r.Int == 0 {
				return IntVal(0)
			}
			return IntVal(l.Int / r.Int)
		case "%":
			if r.Int == 0 {
				return IntVal(0)
			}
			return IntVal(l.Int % r.Int)
		case "==":
			return BoolVal(valuesEqual(l, r))
		case "!=":
			return BoolVal(!valuesEqual(l, r))
		case "<":
			return BoolVal(toFloat(l) < toFloat(r))
		case "<=":
			return BoolVal(toFloat(l) <= toFloat(r))
		case ">":
			return BoolVal(toFloat(l) > toFloat(r))
		case ">=":
			return BoolVal(toFloat(l) >= toFloat(r))
		}
	case *MemberExpr:
		base := evalExpr(x.Base, scope)
		if base.Kind == ValFields && base.Fields != nil {
			if v, ok := base.Fields[x.Field]; ok {
				return v
			}
		}
		if x.Field == "len" && base.Kind == ValList {
			return IntVal(int64(len(base.List)))
		}
		if x.Field == "len" && base.Kind == ValStr {
			return IntVal(int64(len(base.Str)))
		}
	case *IndexExpr:
		base := evalExpr(x.Base, scope)
		idx := evalExpr(x.Index, scope)
		if base.Kind == ValList {
			i := int(idx.Int)
			if i >= 0 && i < len(base.List) {
				return base.List[i]
			}
		}
	case *CallExpr:
		km := scope.lookupKDModules()
		if _, fn, found := lookupKDCall(km, x.Callee); found {
			args := make([]Value, len(x.Args))
			for i, a := range x.Args {
				args[i] = evalExpr(a, scope)
				if scope.err != nil {
					return NullVal()
				}
			}
			if val, ok := evalKDCall(km, x.Callee, args); ok {
				return val
			}
			scope.err = fmt.Errorf("kdm: cannot evaluate Kuda call %s at %s:%d", fn.Name, x.Span.File, x.Span.Line)
			return NullVal()
		}
		if id, ok := x.Callee.(*IdentExpr); ok {
			switch id.Name {
			case "len":
				if len(x.Args) == 1 {
					a := evalExpr(x.Args[0], scope)
					if a.Kind == ValList {
						return IntVal(int64(len(a.List)))
					}
					if a.Kind == ValStr {
						return IntVal(int64(len(a.Str)))
					}
				}
			}
		}
	}
	return NullVal()
}

func toFloat(v Value) float64 {
	if v.Kind == ValFloat {
		return v.Float
	}
	if v.Kind == ValInt {
		return float64(v.Int)
	}
	if v.Kind == ValBool && v.Bool {
		return 1
	}
	return 0
}

func valueTruthy(v Value) bool {
	switch v.Kind {
	case ValNull:
		return false
	case ValBool:
		return v.Bool
	case ValInt:
		return v.Int != 0
	case ValFloat:
		return v.Float != 0
	case ValStr:
		return v.Str != ""
	case ValList:
		return len(v.List) > 0
	default:
		return true
	}
}

func valuesEqual(a, b Value) bool {
	if a.Kind != b.Kind {
		if (a.Kind == ValInt || a.Kind == ValFloat) && (b.Kind == ValInt || b.Kind == ValFloat) {
			return toFloat(a) == toFloat(b)
		}
		return false
	}
	switch a.Kind {
	case ValNull:
		return true
	case ValBool:
		return a.Bool == b.Bool
	case ValInt:
		return a.Int == b.Int
	case ValFloat:
		return a.Float == b.Float
	case ValStr:
		return a.Str == b.Str
	case ValVariant:
		return a.Variant == b.Variant
	default:
		return false
	}
}

func valueToString(v Value) string {
	switch v.Kind {
	case ValNull:
		return ""
	case ValBool:
		if v.Bool {
			return "true"
		}
		return "false"
	case ValInt:
		return strconv.FormatInt(v.Int, 10)
	case ValFloat:
		return strconv.FormatFloat(v.Float, 'g', -1, 64)
	case ValStr:
		return v.Str
	case ValVariant:
		return v.Variant
	default:
		return ""
	}
}

func writeValueHTML(w io.Writer, v Value) error {
	switch v.Kind {
	case ValNull:
		return nil
	case ValBool:
		if v.Bool {
			_, err := w.Write([]byte("true"))
			return err
		}
		_, err := w.Write([]byte("false"))
		return err
	case ValInt:
		var buf [24]byte
		_, err := w.Write(strconv.AppendInt(buf[:0], v.Int, 10))
		return err
	case ValFloat:
		var buf [32]byte
		_, err := w.Write(strconv.AppendFloat(buf[:0], v.Float, 'g', -1, 64))
		return err
	case ValStr:
		writeEscapedHTML(w, v.Str)
		return nil
	case ValVariant:
		writeEscapedHTML(w, v.Variant)
		return nil
	default:
		return nil
	}
}

// writeEscapedHTML streams HTML-escaped text without allocating when clean.
func writeEscapedHTML(w io.Writer, s string) {
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '"':
			esc = "&quot;"
		case '\'':
			esc = "&#39;"
		default:
			continue
		}
		if i > last {
			_, _ = io.WriteString(w, s[last:i])
		}
		_, _ = io.WriteString(w, esc)
		last = i + 1
	}
	if last < len(s) {
		_, _ = io.WriteString(w, s[last:])
	}
}

func writeEscapedAttr(w io.Writer, s string) {
	writeEscapedHTML(w, s)
}

type countingWriter struct {
	w   io.Writer
	n   int
	err error
}

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.w.Write(p)
	c.n += n
	c.err = err
	return n, err
}

func (c *countingWriter) writeStr(s string) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := io.WriteString(c.w, s)
	c.n += n
	c.err = err
	return n, err
}

func genNonce() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var dst [32]byte
	hex.Encode(dst[:], raw[:])
	return string(dst[:]), nil
}
