package js

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Kuda assigns aggregates by value. A new object literal already owns its
// storage. Variables, projections, and dereferences may alias another owner.
// Copy by type so slices, handles and borrowed fields still refer to their
// original storage. Evaluate computed sources exactly once.
func (c *emitCtx) emitValue(fn *ir.Func, locals map[int]string, e ir.Expr) string {
	src := c.emitExpr(fn, locals, e)
	switch e.(type) {
	case *ir.ConstNull, *ir.StructLit, *ir.ArrayLit, *ir.MakeEnum:
		return src
	}
	return c.copyValue(e.Type(), src)
}

func (c *emitCtx) copyValue(t ir.Type, src string) string {
	switch t.Kind {
	case ir.TypeTuple:
		allScalar := true
		for _, f := range t.Fields {
			if c.copyValue(f, "v") != "v" {
				allScalar = false
				break
			}
		}
		if allScalar {
			return "({..." + src + "})"
		}
		parts := make([]string, len(t.Fields))
		for i, f := range t.Fields {
			access := fmt.Sprintf("(%s).f%d", src, i)
			parts[i] = fmt.Sprintf("f%d: %s", i, c.copyValue(f, access))
		}
		return "({ " + strings.Join(parts, ", ") + " })"
	case ir.TypeU128, ir.TypeI128:
		return fmt.Sprintf("__kd_w_copy(new Uint32Array(4),%s)", src)
	case ir.TypeStruct:
		var nested []string
		if def := c.mod.StructByName(t.Name); def != nil {
			for _, f := range def.Fields {
				access := "v." + f.Name
				if val := c.copyValue(f.Type, access); val != access {
					nested = append(nested, jsFieldKey(f.Name)+": "+val)
				}
			}
		}
		if len(nested) == 0 {
			return "({..." + src + "})"
		}
		return "((v)=>({...v, " + strings.Join(nested, ", ") + "}))(" + src + ")"
	case ir.TypeArray:
		if t.Elem != nil {
			if val := c.copyValue(*t.Elem, "e"); val != "e" {
				return "(" + src + ").map(e=>" + val + ")"
			}
		}
		return "(" + src + ").slice()"
	case ir.TypeEnum:
		if def := c.mod.EnumByName(t.Name); def != nil && def.HasPayload {
			var cases strings.Builder
			for _, variant := range def.Variants {
				fields := variant.Members()
				if len(fields) == 0 {
					continue
				}
				payload := make([]string, len(fields))
				for i, f := range fields {
					payload[i] = c.copyValue(f.Type, fmt.Sprintf("v.$p[%d]", i))
				}
				fmt.Fprintf(&cases, "case %d:return {$tag:v.$tag,$p:[%s]};", variant.Discriminant, strings.Join(payload, ","))
			}
			return "((v)=>{switch(v.$tag){" + cases.String() + "}return v})(" + src + ")"
		}
	case ir.TypeOptional, ir.TypeResult:
		if t.Elem != nil {
			if val := c.copyValue(*t.Elem, "v.val"); val != "v.val" {
				return "((v)=>v==null||v.ok===false?v:({...v,val:" + val + "}))(" + src + ")"
			}
		}
	}
	return src
}

func (c *emitCtx) structLiteral(fn *ir.Func, locals map[int]string, lit *ir.StructLit) string {
	keys := make(map[string]bool, len(lit.Fields))
	fields := make([]string, 0, len(lit.Fields))
	for _, f := range lit.Fields {
		fields = append(fields, jsFieldKey(f.Name)+": "+c.emitValue(fn, locals, f.Val))
		keys[f.Name] = true
	}
	if sd := c.mod.StructByName(lit.Type().Name); sd != nil {
		for _, f := range sd.Fields {
			if !keys[f.Name] {
				fields = append(fields, jsFieldKey(f.Name)+": "+c.zeroValueJS(f.Type))
			}
		}
	}
	return "({ " + strings.Join(fields, ", ") + " })"
}

// A scalar borrow names a storage location. Capture a computed base and
// index once, including the bounds check at borrow time. Aggregate borrows
// already have a stable object. Raw memory continues to use DataView.
func scalarRef(t ir.Type) bool {
	return t.Kind == ir.TypeRef && t.Elem != nil && (t.Elem.IsNumeric() || t.Elem.Kind == ir.TypeBool)
}

func (c *emitCtx) borrowScalar(fn *ir.Func, locals map[int]string, e ir.Expr, mutable bool) string {
	ref := func(dst string) string {
		if !mutable {
			return "({get v(){return " + dst + "}})"
		}
		return "({get v(){return " + dst + "},set v($x){" + dst + "=$x}})"
	}
	switch x := e.(type) {
	case *ir.LocalGet, *ir.GlobalGet:
		return ref(c.emitExpr(fn, locals, e))
	case *ir.FieldGet:
		return "(($a)=>" + ref("$a."+x.Field) + ")(" + c.emitExpr(fn, locals, x.Base) + ")"
	case *ir.IndexGet:
		c.views.slices = true
		return "(($a,$i)=>{$i=Number($i);$read($a,$i);if($a.$data){$i+=$a.$start;$a=$a.$data}return " + ref("$a[$i]") + "})(" + c.emitExpr(fn, locals, x.Base) + "," + c.emitExpr(fn, locals, x.Index) + ")"
	case *ir.Unary:
		if x.Op == "*" {
			return c.emitExpr(fn, locals, x.Operand)
		}
	}
	return "({v:" + c.emitExpr(fn, locals, e) + "})"
}

// An array view or field borrow outlives an assignment to its owner.
// Move a detached source into the existing storage. Recurse only through
// owned records and arrays, leaving slice and reference descriptors intact.
func (c *emitCtx) assignValue(t ir.Type, dst, src string) string {
	var body strings.Builder
	switch t.Kind {
	case ir.TypeTuple:
		for i, f := range t.Fields {
			d := fmt.Sprintf("$d.f%d", i)
			s := fmt.Sprintf("$s.f%d", i)
			fmt.Fprintf(&body, "%s=%s;", d, c.assignValue(f, d, s))
		}
	case ir.TypeU128, ir.TypeI128:
		return fmt.Sprintf("(%s?__kd_w_copy(%s,%s):__kd_w_copy(new Uint32Array(4),%s))", dst, dst, src, src)
	case ir.TypeStruct:
		def := c.mod.StructByName(t.Name)
		if def == nil {
			return src
		}
		for _, f := range def.Fields {
			d, s := "$d."+f.Name, "$s."+f.Name
			fmt.Fprintf(&body, "%s=%s;", d, c.assignValue(f.Type, d, s))
		}
	case ir.TypeArray:
		if t.Elem == nil {
			return src
		}
		body.WriteString("for(let $i=0;$i<$s.length;$i++)$d[$i]=")
		body.WriteString(c.assignValue(*t.Elem, "$d[$i]", "$s[$i]"))
		body.WriteByte(';')
	default:
		return src
	}
	return "(function($d,$s){if(!$d)return $s;" + body.String() + "return $d})(" + dst + "," + src + ")"
}
