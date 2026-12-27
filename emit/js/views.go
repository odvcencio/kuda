package js

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/odvcencio/kuda/ir"
)

// A slice keeps the storage it borrows. Typed arrays have subarray. For
// ordinary arrays (including arrays of records) keep a flat base and offset.
// Range endpoints use ir.SliceBounds. A single index always needs i < length.
const sliceRuntime = `function $view(a,b,e=a.length) {
    b=Number(b); e=Number(e);
    if (b<0 || b>a.length) b=a.length;
    if (e<0 || e>a.length) e=a.length;
    if (e<b) e=b;
    if (b===0 && e===a.length) return a;
    if (a.subarray) return a.subarray(b,e);
    return { $data:a.$data??a, $start:(a.$start??0)+b, length:e-b };
}
function $read(a,i) {
    i=Number(i);
    if (!(i>=0 && i<a.length)) throw new RangeError("index out of bounds");
    return a.$data?a.$data[a.$start+i]:a[i];
}
function $write(a,i,x) {
    i=Number(i);
    if (!(i>=0 && i<a.length)) throw new RangeError("index out of bounds");
    if (a.$data) a.$data[a.$start+i]=x;
    else a[i]=x;
}
`

// Keep borrowed bytes as views inside the module. Decode at JS boundaries
// only. A partial UTF-8 sequence must round-trip without replacement bytes.
const bytesRuntime = `const $encoder = new TextEncoder();
function $bytes(s) {
    return typeof s==="string"?$encoder.encode(s):s;
}
`

const textRuntime = `const $decoder = new TextDecoder("utf-8",{ignoreBOM:true,fatal:true});
function $text(b) {
    if (typeof b==="string") return b;
    if (b.$data) b=b.$data.slice(b.$start,b.$start+b.length);
    if (!(b instanceof Uint8Array)) b=Uint8Array.from(b);
    try { return $decoder.decode(b); } catch { return b; }
}
`

// Indexing a string in a loop must not re-encode it for every iteration.
// Retain at most two immutable text operands for the lifetime of this call.
// No module-level cache holds user strings or a mutable encoding.
const localBytesRuntime = `function $reader() {
    let a,b,x,y;
    return s=>{
        if (typeof s!=="string") return s;
        if (s===a) return x;
        if (s===b) return y;
        b=a; y=x; a=s; x=$bytes(s); return x;
    };
}
`

const searchRuntime = `function $find(h,n,mode) {
    h=$bytes(h); n=$bytes(n);
    const last=h.length-n.length;
    if (mode===2 && last!==0) return -1;
    for (let i=0;i<=(mode?Math.min(last,0):last);i++) {
        let j=0;
        while(j<n.length && $read(h,i+j)===$read(n,j)) j++;
        if(j===n.length) return i;
    }
    return -1;
}
`

const parseRuntime = `function $parseInt64(s) {
    const b=$bytes(s);
    if (!b.length) return null;
    const first=$read(b,0), neg=first===45;
    let i=(neg||first===43)?1:0, n=0n;
    if (i===b.length) return null;
    for(;i<b.length;i++) {
        const c=$read(b,i);
        if(c<48||c>57) return null;
        n=n*10n+BigInt(c-48);
        if(n>(neg?9223372036854775808n:9223372036854775807n)) return null;
    }
    return {val:neg?-n:n};
}
`

const lineRuntime = `function $line(s,start) {
    const b=$bytes(s);
    start=Number(start);
    if(start<0||start>=b.length) return "";
    let end=start;
    while(end<b.length&&$read(b,end)!==10) end++;
    if(end>start && $read(b,end-1)===13) end--;
    return $view(b,start,end);
}
`

type viewSupport struct {
	slices, bytes, text, reader, search, parse, line bool
	local                                            *bool
}

func (f *viewSupport) byteExpr(src string) string {
	f.bytes = true
	if f.local != nil {
		f.reader, *f.local = true, true
		return "$chars(" + src + ")"
	}
	return "$bytes(" + src + ")"
}

func (f viewSupport) runtime() string {
	var b strings.Builder
	if f.slices || f.search || f.parse || f.line {
		b.WriteString(sliceRuntime)
	}
	if f.bytes {
		b.WriteString(bytesRuntime)
	}
	if f.text {
		b.WriteString(textRuntime)
	}
	if f.reader {
		b.WriteString(localBytesRuntime)
	}
	if f.search {
		b.WriteString(searchRuntime)
	}
	if f.parse {
		b.WriteString(parseRuntime)
	}
	if f.line {
		b.WriteString(lineRuntime)
	}
	return b.String()
}

func jsString(s string) string {
	if !utf8.ValidString(s) {
		return "new Uint8Array(" + strings.ReplaceAll(fmt.Sprint([]byte(s)), " ", ",") + ")"
	}
	q, _ := json.Marshal(s)
	return string(q)
}

func (c *emitCtx) stringCall(v *ir.Call, args []string) string {
	c.views.bytes = true
	switch v.FuncName {
	case "str::as_bytes":
		return c.views.byteExpr(args[0])
	case "str::from_bytes":
		return args[0]
	case "str::eq", "str::starts_with", "str::contains", "str::index_of":
		c.views.search = true
		mode := 0
		if v.FuncName == "str::starts_with" {
			mode = 1
		}
		if v.FuncName == "str::eq" {
			mode = 2
		}
		s := fmt.Sprintf("$find(%s,%s,%d)", args[0], args[1], mode)
		if v.FuncName != "str::index_of" {
			return "(" + s + ">=0)"
		}
		if v.Ty.Is64Bit() {
			return "BigInt(" + s + ")"
		}
		return s
	case "str::len":
		return c.views.byteExpr(args[0]) + ".length"
	case "str::slice":
		c.views.slices = true
		return fmt.Sprintf("$view(%s,%s,%s)", c.views.byteExpr(args[0]), args[1], args[2])
	case "str::parse_i64":
		c.views.parse = true
		return "$parseInt64(" + args[0] + ")"
	case "str::split_line":
		c.views.line = true
		return "$line(" + args[0] + "," + args[1] + ")"
	}
	return ""
}
