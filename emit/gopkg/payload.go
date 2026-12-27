package gopkg

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// A Go enum stores the union in a byte array. Generate one pair of codecs per
// reachable member type. Copy fields explicitly so padding is always zero and
// the compiler never hides a live Go pointer in a byte array.
func payloadCodec(sc *goFuncScope, t ir.Type, size uint32) string {
	ctx := sc.ctx
	if ctx.payloadNames == nil {
		ctx.payloadNames = make(map[string]string)
	}
	key := t.String()
	if n, ok := ctx.payloadNames[key]; ok {
		return n
	}
	n := fmt.Sprintf("_kdPayload%d", len(ctx.payloadNames))
	ctx.payloadNames[key] = n
	goT := goTypeString(t, ctx)
	var put, get string
	switch t.Kind {
	case ir.TypeEnum:
		ed := ctx.enums[t.Name]
		if ed != nil && ed.HasPayload {
			put = renderGoMemStoreSlice(ed.Repr, "p", "v.Tag")
			get = "v.Tag=" + renderGoMemLoad(ed.Repr, ir.Type{Kind: ed.Repr}, "p", sc)
			if off := ed.PayloadOffset(); ed.Size > off {
				put += fmt.Sprintf(";copy(p[%d:],v.Payload[:])", off)
				get += fmt.Sprintf(";copy(v.Payload[:],p[%d:])", off)
			}
		} else {
			k := t.EffectiveKind()
			put = renderGoMemStoreSlice(k, "p", "v")
			get = fmt.Sprintf("v=%s(%s)", goT, renderGoMemLoad(k, ir.Type{Kind: k}, "p", sc))
		}
	case ir.TypeArray:
		if t.Elem == nil || t.ArrayLen == 0 || size%t.ArrayLen != 0 {
			ctx.renderErr = fmt.Errorf("gopkg: invalid enum payload array layout for %s", t)
			return n
		}
		stride := size / t.ArrayLen
		elem := payloadCodec(sc, *t.Elem, stride)
		put = fmt.Sprintf("for i,x:=range v{%sPut(p[i*%d:],x)}", elem, stride)
		get = fmt.Sprintf("for i:=range v{v[i]=%sGet(p[i*%d:])}", elem, stride)
	case ir.TypeStruct:
		sp := ctx.structMap[t.Name]
		if sp == nil {
			ctx.renderErr = fmt.Errorf("gopkg: missing layout for enum member %s", t)
			return n
		}
		for _, f := range sp.def.Fields {
			name := ExportGoName(f.Name)
			c := payloadCodec(sc, f.Type, f.Size)
			put += fmt.Sprintf("%sPut(p[%d:],v.%s)\n", c, f.Offset, name)
			get += fmt.Sprintf("v.%s=%sGet(p[%d:])\n", name, c, f.Offset)
		}
	default:
		if !t.IsNumeric() && t.Kind != ir.TypeBool {
			ctx.renderErr = fmt.Errorf("gopkg: enum payload type %s cannot be represented as inline bytes", t)
			return n
		}
		put = renderGoMemStoreSlice(t.Kind, "p", "v")
		get = "v=" + renderGoMemLoad(t.Kind, t, "p", sc)
	}
	fmt.Fprintf(&ctx.payloadCode, "func %sPut(p []byte,v %s){%s}\n", n, goT, put)
	fmt.Fprintf(&ctx.payloadCode, "func %sGet(p []byte)(v %s){%s\nreturn}\n", n, goT, get)
	return n
}
