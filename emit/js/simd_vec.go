package js

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func jsTypedArrayCtor(elem ir.Type) string {
	switch elem.Kind {
	case ir.TypeI8:
		return "Int8Array"
	case ir.TypeU8:
		return "Uint8Array"
	case ir.TypeI16:
		return "Int16Array"
	case ir.TypeU16:
		return "Uint16Array"
	case ir.TypeI32:
		return "Int32Array"
	case ir.TypeU32:
		return "Uint32Array"
	case ir.TypeI64:
		return "BigInt64Array"
	case ir.TypeU64:
		return "BigUint64Array"
	case ir.TypeF32:
		return "Float32Array"
	case ir.TypeF64:
		return "Float64Array"
	default:
		return "Float32Array"
	}
}

func jsVecIsBigInt(elem ir.Type) bool {
	return elem.Kind == ir.TypeI64 || elem.Kind == ir.TypeU64
}

func jsVecSatBounds(elem ir.Type) (minS, maxS string) {
	switch elem.Kind {
	case ir.TypeI8:
		return "-128", "127"
	case ir.TypeU8:
		return "0", "255"
	case ir.TypeI16:
		return "-32768", "32767"
	case ir.TypeU16:
		return "0", "65535"
	case ir.TypeI32:
		return "-2147483648", "2147483647"
	case ir.TypeU32:
		return "0", "4294967295"
	case ir.TypeI64:
		return "-9223372036854775808n", "9223372036854775807n"
	case ir.TypeU64:
		return "0n", "18446744073709551615n"
	default:
		return "0", "0"
	}
}

func isPortableJSSimdOp(v *ir.SimdOp) bool {
	if v.Ty.IsVector() || v.Ty.IsMask() {
		return true
	}
	for _, a := range v.Args {
		if a.Type().IsVector() || a.Type().IsMask() {
			return true
		}
	}
	switch v.Op {
	case "eq", "ne", "lt", "le", "gt", "ge", "select", "any", "all", "count",
		"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
		"gather", "scatter", "shuffle", "sat_add", "sat_sub", "sat_mul",
		"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
		return true
	}
	return false
}

func (c *emitCtx) emitPortableSimdOp(fn *ir.Func, locals map[int]string, v *ir.SimdOp) string {
	args := make([]string, len(v.Args))
	for i, a := range v.Args {
		args[i] = c.emitExpr(fn, locals, a)
	}
	switch v.Op {
	case "splat":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := v.Ty.ArrayLen
		val := args[0]
		if jsVecIsBigInt(*v.Ty.Elem) {
			val = fmt.Sprintf("BigInt(%s)", val)
		}
		return fmt.Sprintf("(new %s(%d)).fill(%s)", ctor, n, val)
	case "make":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		if jsVecIsBigInt(*v.Ty.Elem) {
			for i := range args {
				args[i] = fmt.Sprintf("BigInt(%s)", args[i])
			}
		}
		return fmt.Sprintf("new %s([%s])", ctor, strings.Join(args, ","))
	case "load":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := v.Ty.ArrayLen
		return fmt.Sprintf("((xs,o)=>{const oo=Number(o);if(oo<0||oo+%d>xs.length)throw new RangeError('KD8001');const r=new %s(%d);for(let i=0;i<%d;i++)r[i]=xs[oo+i];return r;})(%s,%s)",
			n, ctor, n, n, args[0], args[1])
	case "store":
		vecTy := v.Args[2].Type()
		n := vecTy.ArrayLen
		return fmt.Sprintf("((d,o,val)=>{const oo=Number(o);if(oo<0||oo+%d>d.length)throw new RangeError('KD8001');for(let i=0;i<%d;i++)d[oo+i]=val[i];})(%s,%s,%s)",
			n, n, args[0], args[1], args[2])
	case "add", "sub", "mul", "div":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := v.Ty.ArrayLen
		op := map[string]string{"add": "+", "sub": "-", "mul": "*", "div": "/"}[v.Op]
		if v.Op == "div" && v.Ty.Elem.IsInteger() {
			zero := "0"
			if jsVecIsBigInt(*v.Ty.Elem) {
				zero = "0n"
			}
			return fmt.Sprintf("((a,b)=>{const r=new %s(%d);for(let i=0;i<%d;i++){if(b[i]===%s)throw new RangeError('div0');r[i]=%s;}return r;})(%s,%s)",
				ctor, n, n, zero, func() string {
					if jsVecIsBigInt(*v.Ty.Elem) {
						return "a[i]/b[i]"
					}
					return "Math.trunc(a[i]/b[i])"
				}(), args[0], args[1])
		}
		return fmt.Sprintf("((a,b)=>{const r=new %s(%d);for(let i=0;i<%d;i++)r[i]=a[i]%sb[i];return r;})(%s,%s)",
			ctor, n, n, op, args[0], args[1])
	case "sat_add", "sat_sub", "sat_mul":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := v.Ty.ArrayLen
		op := map[string]string{"sat_add": "+", "sat_sub": "-", "sat_mul": "*"}[v.Op]
		lo, hi := jsVecSatBounds(*v.Ty.Elem)
		if jsVecIsBigInt(*v.Ty.Elem) {
			return fmt.Sprintf("((a,b)=>{const r=new %s(%d);for(let i=0;i<%d;i++){const x=BigInt(a[i])%sBigInt(b[i]);r[i]=x<%s?%s:(x>%s?%s:x);}return r;})(%s,%s)",
				ctor, n, n, op, lo, lo, hi, hi, args[0], args[1])
		}
		return fmt.Sprintf("((a,b)=>{const r=new %s(%d);for(let i=0;i<%d;i++){const x=a[i]%sb[i];r[i]=x<%s?%s:(x>%s?%s:x);}return r;})(%s,%s)",
			ctor, n, n, op, lo, lo, hi, hi, args[0], args[1])
	case "eq", "ne", "lt", "le", "gt", "ge":
		n := v.Args[0].Type().ArrayLen
		op := map[string]string{"eq": "===", "ne": "!==", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[v.Op]
		return fmt.Sprintf("((a,b)=>{const r=new Uint8Array(%d);for(let i=0;i<%d;i++)r[i]=(a[i]%sb[i])?255:0;return r;})(%s,%s)",
			n, n, op, args[0], args[1])
	case "select":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := v.Ty.ArrayLen
		return fmt.Sprintf("((m,a,b)=>{const r=new %s(%d);for(let i=0;i<%d;i++)r[i]=m[i]?a[i]:b[i];return r;})(%s,%s,%s)",
			ctor, n, n, args[0], args[1], args[2])
	case "any":
		return fmt.Sprintf("((m)=>{for(let i=0;i<m.length;i++)if(m[i])return true;return false;})(%s)", args[0])
	case "all":
		return fmt.Sprintf("((m)=>{for(let i=0;i<m.length;i++)if(!m[i])return false;return true;})(%s)", args[0])
	case "count":
		return fmt.Sprintf("((m)=>{let c=0;for(let i=0;i<m.length;i++)if(m[i])c++;return c;})(%s)", args[0])
	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		elem := *v.Args[0].Type().Elem
		n := v.Args[0].Type().ArrayLen
		switch v.Op {
		case "reduce_add":
			if elem.Kind == ir.TypeF32 {
				return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++)a=Math.fround(a+v[i]);return a;})(%s)", n, args[0])
			}
			if elem.Kind == ir.TypeF64 {
				return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++)a=a+v[i];return a;})(%s)", n, args[0])
			}
			ctor := jsTypedArrayCtor(elem)
			return fmt.Sprintf("((v)=>{const r=new %s(1);r[0]=v[0];for(let i=1;i<%d;i++)r[0]+=v[i];return r[0];})(%s)", ctor, n, args[0])
		case "reduce_mul":
			if elem.Kind == ir.TypeF32 {
				return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++)a=Math.fround(a*v[i]);return a;})(%s)", n, args[0])
			}
			if elem.Kind == ir.TypeF64 {
				return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++)a=a*v[i];return a;})(%s)", n, args[0])
			}
			ctor := jsTypedArrayCtor(elem)
			return fmt.Sprintf("((v)=>{const r=new %s(1);r[0]=v[0];for(let i=1;i<%d;i++)r[0]*=v[i];return r[0];})(%s)", ctor, n, args[0])
		case "reduce_min":
			if elem.IsFloat() {
				return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++){const b=v[i];if(Number.isNaN(a)||Number.isNaN(b))return NaN;if(a===0&&b===0)a=(Object.is(a,-0)||Object.is(b,-0))?-0:0;else if(b<a)a=b;}return a;})(%s)", n, args[0])
			}
			return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++)if(v[i]<a)a=v[i];return a;})(%s)", n, args[0])
		case "reduce_max":
			if elem.IsFloat() {
				return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++){const b=v[i];if(Number.isNaN(a)||Number.isNaN(b))return NaN;if(a===0&&b===0)a=(Object.is(a,-0)&&Object.is(b,-0))?-0:0;else if(b>a)a=b;}return a;})(%s)", n, args[0])
			}
			return fmt.Sprintf("((v)=>{let a=v[0];for(let i=1;i<%d;i++)if(v[i]>a)a=v[i];return a;})(%s)", n, args[0])
		}
	case "gather":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := v.Ty.ArrayLen
		return fmt.Sprintf("((xs,ix,m,f)=>{const r=new %s(%d);for(let i=0;i<%d;i++){if(m[i]){const j=Number(ix[i]);if(j<0||j>=xs.length)throw new RangeError('KD8001');r[i]=xs[j];}else{r[i]=f[i];}}return r;})(%s,%s,%s,%s)",
			ctor, n, n, args[0], args[1], args[2], args[3])
	case "shuffle":
		ctor := jsTypedArrayCtor(*v.Ty.Elem)
		n := int(v.Ty.ArrayLen)
		var parts []string
		for i := 0; i < n; i++ {
			lane := 0
			if i < len(v.Indices) {
				lane = int(v.Indices[i])
			}
			if lane < n {
				parts = append(parts, fmt.Sprintf("a[%d]", lane))
			} else {
				parts = append(parts, fmt.Sprintf("b[%d]", lane-n))
			}
		}
		return fmt.Sprintf("((a,b)=>new %s([%s]))(%s,%s)", ctor, strings.Join(parts, ","), args[0], args[1])
	case "from_vec4f":
		return fmt.Sprintf("new Float32Array(%s)", args[0])
	case "to_vec4f":
		return fmt.Sprintf("new Float32Array(%s)", args[0])
	case "from_vec4i":
		return fmt.Sprintf("new Int32Array(%s)", args[0])
	case "to_vec4i":
		return fmt.Sprintf("new Int32Array(%s)", args[0])
	case "from_vec16u8":
		return fmt.Sprintf("new Uint8Array(%s)", args[0])
	case "to_vec16u8":
		return fmt.Sprintf("new Uint8Array(%s)", args[0])
	}
	return fmt.Sprintf("(() => { throw new Error(%q); })()", "emit/js: unsupported portable SimdOp "+v.Op)
}

func (c *emitCtx) emitSimdStoreStmt(fn *ir.Func, locals map[int]string, s *ir.SimdStore) string {
	base := c.emitExpr(fn, locals, s.Base)
	idx := c.emitExpr(fn, locals, s.Index)
	val := c.emitExpr(fn, locals, s.Value)
	mask := c.emitExpr(fn, locals, s.Mask)
	n := s.Value.Type().ArrayLen
	if s.Index.Type().Kind == ir.TypeArray {
		return fmt.Sprintf("((d,ix,v,m)=>{for(let i=0;i<%d;i++)if(m[i]){const j=Number(ix[i]);if(j<0||j>=d.length)throw new RangeError('KD8001');}for(let i=0;i<%d;i++)if(m[i])d[Number(ix[i])]=v[i];})(%s,%s,%s,%s);",
			n, n, base, idx, val, mask)
	}
	return fmt.Sprintf("((d,o,v,m)=>{const oo=Number(o);for(let i=0;i<%d;i++)if(m[i]&&(oo+i<0||oo+i>=d.length))throw new RangeError('KD8001');for(let i=0;i<%d;i++)if(m[i])d[oo+i]=v[i];})(%s,%s,%s,%s);",
		n, n, base, idx, val, mask)
}
