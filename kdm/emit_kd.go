package kdm

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// EmitKD lowers checked, fused SSR plans to ordinary caller-buffer Kuda.
// RenderName takes output, CSRF bytes, trusted default slot markup and the
// declared props, in order. It returns the byte count or text.Bad().
// Nested slots are inlined in the lexical scope of their caller.
func EmitKD(filename string, source []byte) ([]byte, error) {
	p, _, err := Compile(filename, source)
	if err != nil {
		return nil, err
	}
	if proof := VerifyProgram(p, source); !proof.Verified {
		return nil, fmt.Errorf("kdm: verification failed: %s", RenderDiagnostics(proof.Diagnostics))
	}
	e := kdWriter{p: p}
	e.line("pkg %s\nimport std.text\nimport x.web\n", p.Package)
	var local *ir.Module
	if module := p.KDModules[localModuleName(filename)]; module != nil {
		local = module.Module
		for _, decl := range p.File.KudaDecls {
			e.line("%s", decl)
		}
	}
	// Include styles for nested components and slots. Store the stylesheet
	// once, and keep helpers from separate files in one package distinct.
	for i, name := range p.Order {
		if i == 0 {
			e.line("func StylesFor%s() -> []u8 { return b%s }\n", name, strconv.Quote(p.AllCSS))
		} else {
			e.line("func StylesFor%s() -> []u8 { return StylesFor%s() }\n", name, p.Order[0])
		}
		c := p.Components[name]
		scope := kdScope{local: local, vars: map[string]kdValue{}}
		args := "mut kdOut: []mut u8, kdCSRF: []u8, kdSlot: []u8"
		for _, a := range c.Params {
			if a.TypeName == "any" {
				return nil, fmt.Errorf("kdm: %s.%s needs a concrete Kuda type", name, a.Name)
			}
			arg := "prop_" + a.Name
			args += ", " + arg + ": " + a.TypeName
			scope.vars[a.Name] = kdValue{arg, a.TypeName}
		}
		e.line("func Render%s(%s) -> usize {", name, args)
		e.line("var kdPos: usize = 0")
		e.component(c, scope)
		e.line("return kdPos")
		e.line("}\n")
		if e.err != nil {
			return nil, e.err
		}
		if c.Stream {
			if e.streamSfx == "" {
				e.streamSfx = "_" + p.Order[0]
				e.emitStreamHelpers()
			}
			e.stream = true
			e.line("func Stream%s(fd: i32, kdCSRF: []u8, kdSlot: []u8%s) -> bool uses /net:rw {", name, streamPropArgs(c.Params))
			e.line("var kdW: kdSW%s", e.streamSfx)
			e.line("kdW.fd = fd")
			e.component(c, scope)
			e.line("return kdSFinish%s(&mut kdW)", e.streamSfx)
			e.line("}\n")
			e.stream = false
			if e.err != nil {
				return nil, e.err
			}
		}
	}
	return []byte(e.b.String()), nil
}

func streamPropArgs(params []Param) string {
	var b strings.Builder
	for _, a := range params {
		b.WriteString(", prop_")
		b.WriteString(a.Name)
		b.WriteString(": ")
		b.WriteString(a.TypeName)
	}
	return b.String()
}

func (e *kdWriter) emitStreamHelpers() {
	s := e.streamSfx
	e.line("struct kdSW%s {", s)
	e.line("fd: i32,")
	e.line("buf: [2048]u8,")
	e.line("len: usize,")
	e.line("failed: bool,")
	e.line("}\n")
	e.line("func kdSAll%s(fd: i32, data: []u8) -> bool uses /net:rw {", s)
	e.line("var off: usize = 0")
	e.line("while off < data.len {")
	e.line("let sent = net.write_timeout(fd, data[off..data.len], 5000u32)")
	e.line("if sent.err != 0 || sent.val == 0 { return false }")
	e.line("off = off + sent.val")
	e.line("}")
	e.line("return true")
	e.line("}\n")
	e.line("func kdSHex%s(mut out: []mut u8, n: usize) -> usize {", s)
	e.line("let hex = b\"0123456789abcdef\"")
	e.line("if n == 0 { return text.Put(out, 0, b\"0\\r\\n\") }")
	e.line("var tmp: [16]u8")
	e.line("var v = n")
	e.line("var count: usize = 0")
	e.line("while v > 0 && count < 16 {")
	e.line("tmp[count] = hex[v & 15]")
	e.line("v = v >> 4")
	e.line("count = count + 1")
	e.line("}")
	e.line("var pos: usize = 0")
	e.line("var i = count")
	e.line("while i > 0 {")
	e.line("i = i - 1")
	e.line("pos = text.Byte(out, pos, tmp[i])")
	e.line("}")
	e.line("return text.Put(out, pos, b\"\\r\\n\")")
	e.line("}\n")
	e.line("func kdSChunk%s(fd: i32, data: []u8) -> bool uses /net:rw {", s)
	e.line("if data.len == 0 { return true }")
	e.line("var prefix: [24]u8")
	e.line("let p = kdSHex%s(prefix[..], data.len)", s)
	e.line("if p > 24 || !kdSAll%s(fd, prefix[0..p]) { return false }", s)
	e.line("if !kdSAll%s(fd, data) { return false }", s)
	e.line("return kdSAll%s(fd, b\"\\r\\n\")", s)
	e.line("}\n")
	e.line("func kdSFlush%s(w: &mut kdSW%s) -> bool uses /net:rw {", s, s)
	e.line("if w.failed { return false }")
	e.line("if w.len == 0 { return true }")
	e.line("if !kdSChunk%s(w.fd, w.buf[0..w.len]) {", s)
	e.line("w.failed = true")
	e.line("return false")
	e.line("}")
	e.line("w.len = 0")
	e.line("return true")
	e.line("}\n")
	e.line("func kdSPut%s(w: &mut kdSW%s, data: []u8) uses /net:rw {", s, s)
	e.line("if w.failed || data.len == 0 { return }")
	e.line("var off: usize = 0")
	e.line("while off < data.len {")
	e.line("if w.len == 2048 {")
	e.line("if !kdSFlush%s(w) { return }", s)
	e.line("}")
	e.line("let rem = data.len - off")
	e.line("if w.len == 0 && rem >= 2048 {")
	e.line("if !kdSChunk%s(w.fd, data[off..data.len]) {", s)
	e.line("w.failed = true")
	e.line("}")
	e.line("return")
	e.line("}")
	e.line("var take = 2048 - w.len")
	e.line("if take > rem { take = rem }")
	e.line("for i in 0..take {")
	e.line("w.buf[w.len + i] = data[off + i]")
	e.line("}")
	e.line("w.len = w.len + take")
	e.line("off = off + take")
	e.line("}")
	e.line("}\n")
	e.line("func kdSEsc%s(w: &mut kdSW%s, data: []u8) uses /net:rw {", s, s)
	e.line("if w.failed || data.len == 0 { return }")
	e.line("var tmp: [256]u8")
	e.line("var off: usize = 0")
	e.line("while off < data.len && !w.failed {")
	e.line("var take = data.len - off")
	e.line("if take > 40 { take = 40 }")
	e.line("let n = web.Escaped(tmp[..], 0, data[off..off + take])")
	e.line("if n > 256 {")
	e.line("w.failed = true")
	e.line("return")
	e.line("}")
	e.line("kdSPut%s(w, tmp[0..n])", s)
	e.line("off = off + take")
	e.line("}")
	e.line("}\n")
	e.line("func kdSFinish%s(w: &mut kdSW%s) -> bool uses /net:rw {", s, s)
	e.line("if !kdSFlush%s(w) { return false }", s)
	e.line("if !kdSAll%s(w.fd, b\"0\\r\\n\\r\\n\") {", s)
	e.line("w.failed = true")
	e.line("return false")
	e.line("}")
	e.line("return !w.failed")
	e.line("}\n")
}

type kdWriter struct {
	p                  *Program
	b                  strings.Builder
	seq, depth, indent int
	stream             bool
	streamSfx          string
	err                error
}
type kdValue struct{ code, typ string }
type kdScope struct {
	local  *ir.Module
	vars   map[string]kdValue
	caller *kdScope
	fills  map[string]*ComponentPlan
}

func (e *kdWriter) line(format string, a ...any) {
	if strings.HasPrefix(format, "}") {
		e.indent--
	}
	e.b.WriteString(strings.Repeat("    ", e.indent))
	fmt.Fprintf(&e.b, format, a...)
	e.b.WriteByte('\n')
	if strings.HasSuffix(format, "{") {
		e.indent++
	}
}
func (e *kdWriter) id() string { e.seq++; return fmt.Sprintf("kdV%d", e.seq) }
func (e *kdWriter) literal(s string) {
	if s != "" {
		if e.stream {
			e.line("kdSPut%s(&mut kdW,b%s)", e.streamSfx, strconv.Quote(s))
			return
		}
		e.line("kdPos = text.Put(kdOut,kdPos,b%s)", strconv.Quote(s))
	}
}
func (e *kdWriter) fail(msg string, args ...any) {
	if e.err == nil {
		e.err = fmt.Errorf("kdm: "+msg, args...)
	}
}
func (s kdScope) value(expr Expr) kdValue {
	switch v := expr.(type) {
	case *IdentExpr:
		if a, ok := s.vars[v.Name]; ok {
			return a
		}
	case *StrLitExpr:
		return kdValue{strconv.Quote(v.Val), "str"}
	case *BoolLitExpr:
		return kdValue{FormatExpr(v), "bool"}
	case *FloatLitExpr:
		return kdValue{FormatExpr(v), "f64"}
	case *ParenExpr:
		return s.value(v.Inner)
	case *UnaryExpr:
		a := s.value(v.Operand)
		return kdValue{v.Op + "(" + a.code + ")", a.typ}
	case *BinaryExpr:
		a, b := s.value(v.Left), s.value(v.Right)
		t := a.typ
		switch v.Op {
		case "==", "!=", "<", ">", "<=", ">=", "&&", "||":
			t = "bool"
		}
		return kdValue{"(" + a.code + " " + v.Op + " " + b.code + ")", t}
	case *MemberExpr:
		base := s.value(v.Base)
		typ := ""
		if s.local != nil {
			if field, _, ok := fieldType(s.local, ir.Type{Kind: ir.TypeStruct, Name: base.typ}, v.Field); ok {
				typ = field.String()
			}
		}
		if v.Field == "len" && (base.typ == "str" || strings.HasPrefix(base.typ, "[]")) {
			typ = "usize"
		}
		return kdValue{base.code + "." + v.Field, typ}
	case *IndexExpr:
		a := s.value(v.Base)
		return kdValue{a.code + "[" + s.value(v.Index).code + "]", strings.TrimPrefix(a.typ, "[]")}
	case *CallExpr:
		var args []string
		for _, a := range v.Args {
			args = append(args, s.value(a).code)
		}
		name := s.value(v.Callee).code
		typ := ""
		if s.local != nil {
			for _, fn := range s.local.Funcs {
				if fn.Name == name {
					typ = fn.Ret.String()
					break
				}
			}
		}
		return kdValue{name + "(" + strings.Join(args, ",") + ")", typ}
	}
	return kdValue{FormatExpr(expr), "i64"}
}
func (e *kdWriter) component(c *ComponentPlan, s kdScope) {
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > 64 {
		e.fail("recursive component %s", c.Name)
		return
	}
	for _, d := range c.Decls {
		switch a := d.(type) {
		case *SignalDecl:
			s.vars[a.Name] = s.value(a.Init)
		case *DerivedDecl:
			s.vars[a.Name] = s.value(a.Expr)
		}
	}
	e.plan(c, s)
}
func (e *kdWriter) render(v kdValue) {
	switch v.typ {
	case "str":
		if e.stream {
			e.line("kdSEsc%s(&mut kdW,str.as_bytes(%s))", e.streamSfx, v.code)
			return
		}
		e.line("kdPos = web.Escaped(kdOut,kdPos,str.as_bytes(%s))", v.code)
	case "[]u8":
		if e.stream {
			e.line("kdSEsc%s(&mut kdW,%s)", e.streamSfx, v.code)
			return
		}
		e.line("kdPos = web.Escaped(kdOut,kdPos,%s)", v.code)
	case "bool":
		e.line("if %s {", v.code)
		e.literal("true")
		e.line("} else {")
		e.literal("false")
		e.line("}")
	default:
		if v.typ == "" {
			e.fail("missing scalar type for %s", v.code)
			return
		}
		buf, n := e.id(), e.id()
		e.line("var %s: [64]u8", buf)
		switch v.typ[0] {
		case 'i':
			e.line("let %s = text.FmtI64(%s as i64,%s[..])", n, v.code, buf)
		case 'u':
			e.line("let %s = text.FmtU64(%s as u64,%s[..])", n, v.code, buf)
		case 'f':
			e.line("let %s = text.FmtF64(%s as f64,6,false,0,32,%s[..])", n, v.code, buf)
		default:
			e.fail("unsupported interpolation type %s", v.typ)
			return
		}
		if e.stream {
			e.line("if %s > 64 { return false }", n)
			e.line("kdSPut%s(&mut kdW,%s[0..%s])", e.streamSfx, buf, n)
			return
		}
		e.line("if %s > 64 { return text.Bad() }", n)
		e.line("kdPos = text.Put(kdOut,kdPos,%s[0..%s])", buf, n)
	}
}
func (e *kdWriter) plan(c *ComponentPlan, s kdScope) {
	if c == nil || e.err != nil {
		return
	}
	for i, chunk := range c.Chunks {
		e.literal(string(chunk))
		if i == len(c.Slots) {
			break
		}
		a := c.Slots[i]
		switch a.Kind {
		case SlotText:
			e.render(s.value(a.Expr))
		case SlotAttr:
			v := s.value(a.Expr)
			if v.typ == "bool" {
				e.line("if %s {", v.code)
				e.literal(" " + a.AttrName)
				e.line("}")
				continue
			}
			if a.IsURL {
				if v.typ == "str" {
					v = kdValue{"str.as_bytes(" + v.code + ")", "[]u8"}
				}
				e.line("if web.SafeHref(%s) {", v.code)
			}
			e.literal(" " + a.AttrName + "=\"")
			e.render(v)
			e.literal("\"")
			if a.IsURL {
				e.line("}")
			}
		case SlotCSRF:
			e.line("if kdCSRF.len > 0 {")
			e.literal("<input type=\"hidden\" name=\"_kd_csrf\" value=\"")
			e.render(kdValue{"kdCSRF", "[]u8"})
			e.literal("\">")
			e.line("}")
		case SlotIslandInit:
			target := e.p.Components[a.Tag]
			e.literal(" data-kd-init='[")
			for j, p := range target.Params {
				if j > 0 {
					e.literal(",")
				}
				e.literal("\"")
				v := kdValue{"0", "i64"}
				for _, sig := range target.Signals {
					if id, ok := sig.Init.(*IdentExpr); ok && id.Name == p.Name {
						v = s.vars[p.Name]
					}
				}
				if v.typ == "bool" {
					e.line("if %s {", v.code)
					e.literal("1")
					e.line("} else {")
					e.literal("0")
					e.line("}")
				} else if strings.HasPrefix(v.typ, "str") || strings.HasPrefix(v.typ, "[]") {
					e.fail("non-scalar initializer %s", p.Name)
				} else {
					e.render(v)
				}
				e.literal("\"")
			}
			e.literal("]'")
		case SlotSlot:
			if fill := s.fills[a.SlotName]; fill != nil {
				e.plan(fill, *s.caller)
			} else if s.caller == nil && a.SlotName == "" {
				e.line("if kdSlot.len != 0 {")
				if e.stream {
					e.line("kdSPut%s(&mut kdW,kdSlot)", e.streamSfx)
				} else {
					e.line("kdPos = text.Put(kdOut,kdPos,kdSlot)")
				}
				e.line("} else {")
				if len(a.Children) > 0 {
					e.plan(a.Children[0], s)
				}
				e.line("}")
			} else if len(a.Children) > 0 {
				e.plan(a.Children[0], s)
			}
		case SlotComponent, SlotIsland:
			target := e.p.Components[a.Tag]
			if target == nil {
				e.fail("unknown component %s", a.Tag)
				return
			}
			sub := kdScope{local: s.local, vars: map[string]kdValue{}, caller: &s, fills: map[string]*ComponentPlan{}}
			maps.Copy(sub.fills, a.NamedSlots)
			if len(a.Children) > 0 {
				sub.fills[""] = a.Children[0]
			}
			for _, p := range target.Params {
				v := s.value(p.Default)
				for _, attr := range a.AttrPlans {
					if attr.Name != p.Name {
						continue
					}
					switch {
					case attr.IsExpr:
						v = s.value(attr.Expr)
					case attr.IsBool:
						v = kdValue{"true", "bool"}
					default:
						v = kdValue{strconv.Quote(attr.StrVal), "str"}
					}
				}
				if v.code == "" {
					e.fail("missing prop %s.%s", a.Tag, p.Name)
					return
				}
				local := e.id()
				e.line("let %s: %s = %s", local, p.TypeName, v.code)
				sub.vars[p.Name] = kdValue{local, p.TypeName}
			}
			e.component(target, sub)
		case SlotBranch:
			for j, b := range a.IfPlan.Branches {
				prefix := ""
				if j > 0 {
					prefix = "} else "
				}
				e.line(prefix+"if %s {", s.value(b.Cond).code)
				e.plan(b.Body, s)
			}
			if a.IfPlan.Else != nil {
				e.line("} else {")
				e.plan(a.IfPlan.Else, s)
			}
			e.line("}")
		case SlotLoop:
			l := a.ForPlan
			v := s.value(l.Iter)
			idx := e.id()
			sub := s
			sub.vars = maps.Clone(s.vars)
			sub.vars[l.ItemVar] = kdValue{v.code + "[" + idx + "]", strings.TrimPrefix(v.typ, "[]")}
			if l.IndexVar != "" {
				sub.vars[l.IndexVar] = kdValue{idx, "usize"}
			}
			e.line("for %s in 0..%s.len {", idx, v.code)
			e.plan(l.Body, sub)
			e.line("}")
		case SlotMatch:
			val := s.value(a.MatchPlan.Expr)
			if s.local != nil {
				if enum := findEnum(s.local, val.typ); enum != nil {
					e.matchEnum(val, enum, a.MatchPlan.Arms, s)
					continue
				}
			}
			for j, arm := range a.MatchPlan.Arms {
				prefix := ""
				if j > 0 {
					prefix = "} else "
				}
				cond := "true"
				if arm.Literal != nil {
					cond = val.code + " == " + s.value(arm.Literal).code
				} else if !arm.Wildcard {
					if len(arm.BindVars) > 0 {
						e.fail("cannot resolve enum %s", val.typ)
						return
					}
					cond = val.code + " == " + val.typ + "." + arm.Variant
				}
				e.line(prefix+"if %s {", cond)
				e.plan(arm.Body, s)
			}
			if len(a.MatchPlan.Arms) > 0 {
				e.line("}")
			}
		default:
			e.fail("unsupported SSR slot %d", a.Kind)
		}
	}
}

// Preserve native exhaustiveness checking and lexical payload bindings.
func (e *kdWriter) matchEnum(subject kdValue, enum *ir.EnumDef, arms []MatchArmPlan, s kdScope) {
	e.line("match %s {", subject.code)
	for _, arm := range arms {
		sub := s
		sub.vars = maps.Clone(s.vars)
		pattern := "_"
		if !arm.Wildcard {
			variant, ok := enum.ByName[arm.Variant]
			if !ok || len(variant.PayloadTypes) != len(arm.BindVars) {
				e.fail("invalid pattern %s.%s", enum.Name, arm.Variant)
				return
			}
			pattern = enum.Name + "." + arm.Variant
			var vars []string
			for i, name := range arm.BindVars {
				id := e.id()
				sub.vars[name] = kdValue{id, variant.PayloadTypes[i].String()}
				vars = append(vars, id)
			}
			if len(vars) > 0 {
				pattern += "(" + strings.Join(vars, ",") + ")"
			}
		}
		e.line("%s => {", pattern)
		e.plan(arm.Body, sub)
		e.line("},")
	}
	e.line("}")
}
