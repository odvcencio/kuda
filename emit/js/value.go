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
