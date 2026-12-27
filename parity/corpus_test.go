package parity

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/stdlib"
)

type program struct {
	name, kind, defs, body string
	bits                   uint64
}

func (p program) source() string {
	prefix := p.defs
	if !strings.Contains(prefix, "pkg ") {
		prefix = "pkg sample\n" + prefix
	}
	return fmt.Sprintf("%s\n@export(\"Probe\")\nfunc Probe(x: i64) -> %s {\n%s\n}\n", prefix, p.kind, p.body)
}

func corpus(t *testing.T) []program {
	return append(kernelCorpus(), fullCompilerCorpus(t)...)
}

func fullCompilerCorpus(t *testing.T) []program {
	core, ok := stdlib.Source("core")
	if !ok {
		t.Fatal("missing std.core")
	}
	collections, ok := stdlib.Source("collections")
	if !ok {
		t.Fatal("missing std.collections")
	}
	text, ok := stdlib.Source("text")
	if !ok {
		t.Fatal("missing std.text")
	}
	return []program{
		{"owned_field", "i64", `struct Clip {samples:[2]i64}
func render(x:i64)->Clip {return Clip.{samples:[x,x+1]}}`, `
    let first=render(x).samples[..]
    let second=render(x+1).samples[1..]
    return first[0]*10+first[1]+second[0]+x
`, 42},
		{"owned_labels", "i64", `struct Strip {level:i64, label:str}
func strips(x:i64)->[2]Strip {
    let rows:[2]Strip=[Strip.{level:x,label:"lead"},Strip.{level:x+1,label:"pad"}]
    return rows
}`, `
    let rows=strips(x)
    if rows[0].label!="lead" || rows[1].label!="pad" {return 1}
    return rows[0].level*10+rows[1].level+(rows[0].label.len as i64)+(rows[1].label.len as i64)
`, 41},
		{"owned_return", "i64", `var seq:i64
func pair(x:i64)->[2]i64 {
    seq=seq+1
    var out:[2]i64=[x,x+1]
    defer {out[0]=91}
    return out
}
func forward(x:i64)->[2]i64 {
    return pair(x)
}
func change(mut rows:[2]i64)->i64 {rows[0]=9; return rows[0]}`, `
    var rows=forward(x)
    let old=change(rows)
    if rows[0]!=x || old!=9 {return 1}
    let view=forward(x+1)[1..]
    let other=forward(20)
    if seq!=3 || view[0]!=5 || other[1]!=21 {return 2}
    return rows[0]*10+rows[1]+view[0]+seq
`, 42},
		{"owned_literal", "i64", `func literal(x:i64)->[2]i64 {return [x, x+1]}`, `
    let a=literal(x)
    let b=literal(x+1)
    return a[0]*10 + b[0]+a[1]+literal(x)[1]
`, 42},
		{"owned_loop", "i64", `func block(x:i64)->[32]i64 {
    var samples:[32]i64
    samples[31]=x
    return samples
}`, `
    var total:i64
    for i in 0..1024 {
        let samples=block(x)
        total=total+samples[31]
    }
    return total
`, 3072},

		{"typed_constants", "f64", `const Rate: f64 = 44100
const Half: f64 = 1 / 2
const Gain: f32 = 16777217.0`, `return Rate * Half + ((Gain - 16777216.0f32) as f64) + (x as f64)`, 0x40d5894000000000},
		{"ratio", "i64", "", `let elapsed: Duration = 8ms * x
    let budget: Bytes = 3KiB * 2
    return 100 * (elapsed / 2ms) + (budget / 1KiB) as i64`, 1206},
		{"refs_scalar", "i64", `func add(p:&mut i64,y:i64){*p=*p+y}
func read(p:&i64)->i64{return *p}`, `
    var n:i64=x
    add(&mut n,3)
    let m=read(&n)
    n=n+2
    add(&mut n,5)
    return m*10+n`, 73},
		{"refs_field", "i64", `struct Voice { f:i64, a:[2]i64 }
func add(p:&mut i64,y:i64){*p=*p+y}`, `
    var v:Voice
    v.f=x
    v.a[1]=5
    add(&mut v.f,7)
    add(&mut v.a[1],2)
    return v.f*10+v.a[1]`, 107},
		{"refs_global", "i64", `var volume:i64=5
func add(p:&mut i64,y:i64){*p=*p+y}
func read(p:&i64)->i64{return *p}`, `
    add(&mut volume,x)
    let n=read(&volume)
    volume=volume+1
    return n*10+volume`, 89},
		{"refs_slice", "i64", `func inc(p:&mut i64){*p=*p+1}
func mul(view:[]mut i64,x:usize) {inc(&mut view[x])}`, `
    var output:[5]i64
    output[2]=x
    mul(output[1..],1)
    return output[2]`, 4},
		{"refs_index_once", "i64", `var calls:i64
func add(p:&mut i64,y:i64) {*p=*p+y}
func where()->usize {calls=calls+1;return 1}`, `
    var data:[2]i64
    add(&mut data[where()],x)
    return data[1]*10+calls`, 31},
		{"refs_rebind", "i64", `struct Voice { gain:i64, vals:[2]i64 }
func read(p:&i64)->i64{return *p}`, `
    var a:Voice
    a.gain=1
    a.vals[0]=2
    let b=a.vals[..]
    var other:Voice
    other.vals[0]=7
    a=other
    return read(&a.vals[0])*10+b[0]`, 77},
		{"refs_initial", "i64", `var gain:f32 = -0.0f32
var step:f64 = -1.25
var id:i16 = -7
var bits:u64 = 0x123456789abcdef0u64
func before()->i64 {
    if math.f32_bits(gain)!=0x80000000u32 {return 1}
    if step != -1.25 || id != -7 || bits != 0x123456789abcdef0u64 {return 2}
    return 0
}
func edit(p:&mut f32,q:&mut f64,i:&mut i16,b:&mut u64){
    *p=1.0f32
    *q=*q+1.75
    *i=*i+9i16
    *b=*b+2u64
}`, `
    if before()!=0 {return 1}
    edit(&mut gain,&mut step,&mut id,&mut bits)
    if gain!=1.0f32 || step!=0.5 || id!=2 || bits!=0x123456789abcdef2u64 {return 2}
    return x+39`, 42},
		{"refs_forward", "i64", `func add(p:&mut i64,y:i64){*p=*p+y}
func twice(p:&mut i64){add(p,2);add(p,5)}`, `
    var n:i64=x
    twice(&mut n)
    return n`, 10},
		{"refs_replace_field", "i64", `struct Voice {gain:i64,vals:[2]i64}
struct Track {v:Voice,list:[2]Voice}`, `
    var t:Track
    t.v.vals[0]=1
    t.list[1].vals[1]=2
    let left=t.v.vals[..]
    let right=t.list[1].vals[..]
    var n:Voice
    n.vals[0]=4
    n.vals[1]=2
    t.v=n
    t.list[1]=n
    n.vals[0]=7
    n.vals[1]=8
    return left[0]*10+right[1]`, 42},
		{"refs_asi", "i64", `func mix(p:&mut i64,k:i64){
    *p=7
    *p /* increment */ += 2
    let product=*p
        * k
    let ok=k
        *k == 9
    *p=product
    if ok { *p += 15 }
}`, `
    var n=x
    mix(&mut n,x)
    return n`, 42},
		{"items_generic", "i64", `struct Shelf<T> { data:[]T, count:usize }
func (s:&Shelf<T>) Items()->[]T {return s.data[0..s.count]}
func sum(s:&Shelf<i64>)->i64{
    var total:i64
    for i,n in s { total=total+n*((i as i64)+1) }
    return total
}`, `
    let values:[4]i64=[x,5,7,90]
    let s=Shelf.{data:values[..], count:3}
    var total:i64
    for n in s { total=total+n }
    return total+sum(&s)`, 49},
		{"items_once", "i64", `var calls:i64
struct Shelf { values:[]i64 }
func (s:&Shelf) Items()->[]i64 {calls=calls+1;return s.values}
func get(s:Shelf)->Shelf {calls=calls+10;return s}`, `
    let values:[3]i64=[x,2,5]
    let s=Shelf.{values:values[..]}
    var answer:i64
    for n in get(s) { answer=answer+n }
    return calls*10+answer`, 120},
		{"items_nested", "i64", `struct Voice { gain:i64 }
struct Bank { voices:[]Voice }
func (b:&Bank) Items()->[]Voice {return b.voices}
struct Synth { bank:Bank }
`, `
    var voices:[3]Voice
    voices[1].gain=x
    voices[2].gain=14
    let s=Synth.{bank:Bank.{voices:voices[..]}}
    var n:i64
    for v in s.bank { n=n+v.gain }
    return n`, 17},
		{"ordered_borrow", "i64", `var calls:i64
func mark(n:i64)->i64 {calls=calls+1;return n}
func put(buf:[]mut i64,n:i64) {buf[0]=n}
`, `
    var a:[3]i64
    put(a,mark(x))
    if a[0]!=3 || calls!=1 {return 1}
    put(a[1..],mark(7))
    if a[1]!=7 || calls!=2 {return 2}
    return a[0]*10+a[1]
`, 37},
		{"ordered_view_base", "i64", `var trace:i64
func mark(n:i64)->usize {trace=trace*10+n;return 1}
func last(a:usize,b:usize)->usize {return a+b}
func change(buf:[]mut i64) {buf[0]=9}
`, `
    var a:[2][3]i64
    a[1][1]=x
    let v=a[mark(1)][mark(2)..last(mark(3),mark(4))]
    if trace!=1234 || v.len!=1 || v[0]!=x {return 1}
    trace=0
    change(a[mark(1)][mark(2)..last(mark(3),mark(4))])
    if trace!=1234 || a[1][1]!=9 {return 2}
    trace=0
    let element=a[mark(1)][last(mark(2),mark(3))]
    if trace!=123 || element!=0 {return 3}
    trace=0
    var total:usize
    for i in mark(1)..last(mark(2),mark(3)) {total=total+i}
    if trace!=123 || total!=1 {return 4}
    var end:usize=3
    for i in 0..end {end=1;total=total+i}
    if total!=4 {return 5}
    return trace
`, 123},

		{"ordered_shadow", "i64", `var level:f64=9.0
func sin(x:f64)->f64 {level=0.5;return x}
func pair(a:f64,b:f64)->f64 { return a*10.0+b }
`, `
    let v=pair(level,sin(x as f64))
    if level!=0.5 || v!=93.0 {return 1}
    return v as i64
`, 93},

		{"ordered_lazy_default", "i64", `var hits:i64
func step(n:i64)->i64 {hits=hits*10+n; return n}
func pair(a:i64,b:i64)->i64 {return a*10+b}
func maybe(n:i64)->?i64 {
    if n>0 {return some(n)}
    return none
}
`, `
    let a=maybe(x).unwrap_or(pair(step(1),step(2)))
    if hits!=0 || a!=3 {return 1}
    let b=maybe(-x).unwrap_or(pair(step(3),step(4)))
    if hits!=34 || b!=34 {return 2}
    return a*100+b
`, 334},
		{"ordered_receiver", "i64", `struct Box {n:i64}
var cell:i64
func (self:&mut Box) Put(v:i64){self.n=v}
func next(n:i64)->i64 {cell=cell+1;return n}
`, `
    var boxes:[2]Box
    boxes[cell].Put(next(x))
    if cell!=1 || boxes[0].n!=3 || boxes[1].n!=0 {return 1}
    return boxes[0].n
`, 3},
		{"ordered_views", "i64", `var cell:usize=1
func move()->usize {cell=3;return 3}
`, `
    let data:[4]i64=[1,x,7,9]
    let parts=data[cell..move()]
    if parts.len!=2 {return 1}
    return parts[0]*10+parts[1]
`, 37},

		{"scope_for", "i64", `var trace:i64
func visit(n:i64)->i64 {
    defer { trace = trace * 10 + 8 }
    for i in 0..n {
        defer { trace = trace * 10 + (i as i64) + 1 }
        if i == 0 {
            defer { trace = trace * 10 + 4 }
            continue
        }
        if i == 1 {
            defer { trace = trace * 10 + 5 }
            break
        }
        trace = 9
    }
    return trace
}`, `    let snapshot = visit(x)
    return trace * 10000 + snapshot`, 415284152},
		{"scope_while", "i64", `var history:i64`, `    var i:i64 = 0
    while i < x {
        i = i + 1
        defer { history = history * 10 + 7 }
        for j in 0..3 {
            defer { history = history * 10 + (j as i64) + 1 }
            if j == 0 { continue }
            break
        }
        if i == 1 { continue }
        break
    }
    return history`, 127127},
		{"scope_error", "i64", `var history:i64
func visit(n:i64) -> !i64 {
    defer { history = history * 10 + 1 }
    errdefer { history = history * 10 + 2 }
    if n > 0 {
        defer { history = history * 10 + 3 }
        errdefer { history = history * 10 + 4 }
        return history + n
    }
    errdefer { history = history * 10 + 5 }
    fail 9
}`, `    let good = visit(x)
    let bad = visit(-x)
    return history * 100 + (good ?? -1) * 10 + (bad.err as i64)`, 3152139},
		{"lazy_default", "i64", `var hits:i64
func lookup(n:i64) -> ?i64 {
    hits = hits * 10 + 1
    if n > 0 { return some(n) }
    return none
}
func other() -> i64 {
    hits = hits * 10 + 2
    return 6
}`, `    let a = lookup(x).unwrap_or(other())
    let b = lookup(-x).unwrap_or(other())
    return hits * 100 + a * 10 + b`, 11236},
		{"scope_exit", "i64", `var visits:i64
func last(n:i64) -> i64 {
    for i in 0..n {
        defer { visits = visits * 10 + (i as i64) + 1 }
        if i == 0 { continue }
        return visits
    }
    return -1
}`, `    let at = last(x)
    return visits * 10 + at`, 121},
		{"scope_nested", "i64", `var log:i64`, `    if true {
        defer { log = log * 10 + 1 }
        log = x
    }
    log = log * 10 + 5
    return log`, 315},
		{"scope_match", "i64", `var history:i64`, `    for i in 0..x {
        defer { history = history * 10 + 8 }
        match i {
            0 => { defer { history = history * 10 + 3 }
                   continue },
            1 => { defer { history = history * 10 + 5 }
                   break },
            _ => { history = 4 },
        }
        history = 6
    }
    return history`, 3858},
		{"scope_parallel", "i64", "", `    var data:[4]i64
    par for i in 0..4 {
        defer { data[i] = (i as i64) + x - 2 }
        if i == 1 { continue }
        data[i] = 0
    }
    return data[0]*1000 + data[1]*100 + data[2]*10 + data[3]`, 1234},
		{"scope_guard", "i64", `var history:i64
var reads:i64
func pick(i:i64)->i64 { reads=reads+1
    return i }`, `    for i in 0..x {
        defer { history = history * 10 + 7 }
        match pick(i) {
            0 if x == 2 => { history = 9 },
            0 => { defer { history = history * 10 + 1 }
                   continue },
            1 if x > 2 => { defer { history = history * 10 + 2 }
                   break },
            _ => { history = 4 },
        }
    }
    return history*10 + reads`, 17272},
		{"scope_read", "i64", `var reads:i64
enum Item { Some(i64), None }
func fetch(i:i64) -> Item { reads=reads+1
    return Item.Some(i+reads) }`, `    let got = match fetch(x) { .Some(n) => n, .None => 0, }
    return got*10+reads`, 41},
		{"scope_worker", "i64", "", `    var data:[40]i64
    par for i in 0..40 {
        if i%2 == 0 {
            defer { data[i] = (i as i64) + x }
            continue
        }
        defer { data[i] = (i as i64) - 1 }
    }
    var total:i64
    for n in data { total = total + n }
    return total`, 820},

		{"methods_table", "i64", string(collections), `    var slots: [3]MapSlot<str, i64>
    var order: [3]usize
    var m: OrderedMap<str, i64>
    if !m.Init(slots[..], order[..]) { return 1 }
    if !m.Put("costarring", x) || !m.Put("liquid", 0) || !m.Put("", 11) || m.Put("four", 4) { return 2 }
    if !m.Delete("costarring") || m.Has("costarring") || !m.Has("liquid") { return 3 }
    if (m.Get("liquid") ?? -1) != 0 || (m.Get("missing") ?? 7) != 7 { return 4 }
    if !m.Put("liquid", x * 2) || m.Len() != 2 || !m.Put("costarring", 22) { return 5 }
    if m.At(0).key != "liquid" || m.At(1).key != "" || m.At(2).key != "costarring" { return 6 }
    if m.At(3).state != 0 || m.Len() != 3 { return 7 }
    var keys: Set<str>
    var keySlots: [2]MapSlot<str, u8>
    keys.Init(keySlots[..])
    if !keys.Insert("λ") || !keys.Insert("a\x00b") || keys.Insert("a") { return 8 }
    if keys.Len() != 2 || keys.Has("a") || !keys.Has("a\x00b") || !keys.Delete("λ") { return 9 }
    return m.At(0).value + m.At(1).value + m.At(2).value + (keys.Len() as i64)`, 40},
		{"methods_list", "i64", string(collections), `    var data: [4]i64
    var input: [3]i64 = [8, 11, 4]
    var list = NewList(data[..])
    if !list.Push(x) || !list.Extend(input[..]) || list.Push(5) || list.Extend(input[..]) { return 1 }
    if (list.Remove(1) ?? 0) != 8 || (list.Remove(3) ?? 10) != 10 { return 2 }
    if (list.SwapRemove(0) ?? 0) != x || list.Len() != 2 || list.Cap() != 4 { return 3 }
    var sum: i64 = 0
    for i, value in list { sum = sum + value * (i as i64 + 1) }
    let writable = list.MutItems()
    writable[0] = 20
    if (list.Pop() ?? 0) != 11 || (list.Pop() ?? 0) != 20 || (list.Pop() ?? -1) != -1 { return 4 }
    list.Push(4)
    list.Clear()
    if list.Len() != 0 || list.Items().len != 0 { return 5 }
    return sum + data[0]`, 30},
		{"methods_builder", "i64", string(text), `    var data: [32]u8
    var b = NewStringBuilder(data[..])
    if !b.Append("ab") || !b.AppendCodepoint(0x1f3b9) || !b.AppendByte(32) { return 1 }
    if b.Len() != 7 || b.Remaining() != 25 || b.Cap() != 32 || b.String() != "ab🎹 " { return 2 }
    if !b.AppendI64(-x) || !b.AppendByte(47) || !b.AppendU64(521) || !b.AppendHex(0xaf) { return 3 }
    if b.String() != "ab🎹 -3/521af" || b.Bytes()[b.Len() - 1] != 102 { return 4 }
    if b.AppendCodepoint(0xd800) || b.AppendCodepoint(0x110000) || b.Len() != 15 { return 5 }
    b.Reset()
    if !b.AppendI64(-9223372036854775808i64) || b.String() != "-9223372036854775808" { return 9 }
    b.Reset()
    if !b.AppendU64(0xffffffffffffffffu64) || b.String() != "18446744073709551615" { return 6 }
    var tiny: [3]u8 = [88, 88, 88]
    var s = NewStringBuilder(tiny[..])
    if s.AppendI64(-123) || s.AppendCodepoint(0x1f3b9) || s.Len() != 0 || tiny[0] != 88 { return 7 }
    if !s.Append("abc") || s.AppendByte(0) || s.Remaining() != 0 { return 8 }
    return (b.Len() + s.Len()) as i64`, 23},
		{"methods_price", "i64", string(text), `    var data: [16]u8
    var b = NewStringBuilder(data[..])
    if !b.AppendF64(0.125, 2) || !b.Append("/") || !b.AppendF64(-1.375, 2) { return 1 }
    if b.String() != "0.12/-1.38" || b.AppendF64(9.125, 9) || b.AppendF64(math.f64_from_bits(0x7ff0000000000000u64), 1) { return 2 }
    return x + (b.Len() as i64)`, 13},
		{"array_len", "i64", `var a: [8]i64
var calls: i64
func row() -> usize {
    calls = calls + 1
    return 1
}`, `    var m: [2][9]i32
    var b: [3]u32
    let n = m[row()].len
    return (a.len as i64)*1000 + (b.len as i64)*100 + (n as i64)*10 + calls + x`, 8394},
		{"clipped_views", "i64", "", `    var data: [6]i64
    data[4] = 8
    let a = data[1..5]
    let b = a[1..x+99]
    let c = a[x..1]
    let d = a[(4294967296+x)..]
    return (b.len as i64) * 10 + b[2] + (c.len as i64) * 99 + (d.len as i64)`, 38},
		{"implicit_view", "i64", `func add(mut data: []mut i64) {
    data[1] = data[1]+12
}`, `    var data: [2]i64
    data[1] = x
    add(data)
    return data[1]`, 15},
		{"view_evaluation", "i64", `var calls: i64
func pick(data: []i64) -> []i64 {
    calls = calls + 1
    return data
}`, `    var data: [4]i64
    data[1] = x
    let a = pick(data[..])[1..]
    let b = pick(data[..])[1..pick(data[..]).len]
    return calls*10 + a[0] + b[0]`, 36},
		{"invalid_utf8", "i64", "", `    let s = "λ\x00🎹"
    let u = s.bytes()[1..4].as_str()
    let first = s.bytes()[1..2].as_str()
    if u.len != 3 || !u.starts_with(first) { return 1 }
    if str.index_of(u,first) != 0 || u.bytes()[1]!=0u8 {return 2}
    return (u.bytes()[0] as i64) + x`, 190},
		{"utf8_bytes", "i64", `func byte_sum(s: str) -> i64 {
    var n:i64
    for b in s { n = n + (b as i64) }
    return n
}`, `    let s = "Aλ🎹"
    if s.len != 7 || s.bytes()[1] != 206u8 || s.bytes()[2] != 187u8 {return 1}
    if !s.starts_with("Aλ") || !s.ends_with("🎹") || !s.contains("λ🎹") { return 2 }
    if str.index_of(s,"🎹") != 3 || str.index_of(s,"B") != -1 {return 4}
    if s.bytes()[1..3].as_str() != "λ" {return 5}
    return byte_sum(s) + x`, 65 + 206 + 187 + 240 + 159 + 142 + 185 + 3},
		{"borrowed_views", "i64", `func change(mut a: []mut i64) {
    var b = a[1..4]
    var c = b[1..]
    c[0] = c[0] + 39
    b[2] = 7
}`, `    var data: [6]i64
    data[3] = x
    change(data[1..5])
    return data[2] + data[3] * 10 + data[4]`, 427},
		{"byte_keys", "i64", "", `    var data:[6]u8
    data[1] = 65u8
    data[3] = 66u8
    let u = data[1..4].as_str()
    if !u.starts_with("A") || !u.ends_with("B") || str.index_of(u, "B") != 2 { return 1 }
    if u.len != 3 || u.bytes()[1] != 0u8 || u == "AB" { return 2 }
    return (u.bytes()[2] as i64) + x`, 69},
		{"parse_bytes", "i64", "", `    let min = str.parse_i64("-9223372036854775808") ?? 0
    let max = str.parse_i64("+9223372036854775807") ?? 0
    let a = str.parse_i64("9223372036854775808") ?? 22
    let b = str.parse_i64("-9223372036854775809") ?? 18
    return min + max + a + b + x`, 42},

		{"receiver_methods", "i64", `struct Box<T> { item: T, }
func (self: &Box<T>) value() -> T { return self.item }
func (self: &mut Box<T>) set(x: T) { self.item = x }
func (self: &mut Box<T>) replace(x: T) -> T {
    let before = self.value()
    self.set(x)
    return before
}
struct Pair<A, B> { left: A, right: B, }
func (self: Pair<A,B>) value() -> B { return self.right }
enum Slot<T> { Absent, Present(T) }
func (self: Slot<T>) fallback(x: T) -> T {
    return match self { .Present(item) => item, .Absent => x, }
}
func value<T>(x:T) -> T { return x }`, `    var a: Box<i64>
    var b: Box<u8>
    a.set(x)
    b.set(7u8)
    let old = a.replace(x * 10)
    var p: Pair<bool,u8>
    p.right = b.value()
    let s: Slot<i64> = .Present(a.value())
    return old + value(p.value()) as i64 + s.fallback(-1)`, 40},
		{"receiver_storage", "i64", `struct Box<T> { item:T, }
func (self: &mut Box<T>) set(x:T) { self.item = x }
func (self: &Box<T>) value() -> T { return self.item }
struct Shelf { pad:u32, boxes:[2]Box<i64>, }`, `    var s: Shelf
    s.boxes[1].set(x)
    let old = s.boxes[1]
    s.boxes[1].set(7)
    var cp = s.boxes[1]
    cp.set(2)
    return s.boxes[0].value() + old.value()*100 + s.boxes[1].value()*10 + cp.value()`, 372},
		{"receiver_address", "i64", `struct Shelf {pad: u32, item:i64, more:[2]i64, }
func read(p: &i64) -> i64 {return *p}`, `    var s: Shelf
    s.item = x
    s.more[1] = x + 8
    return read(&s.item) + read(&s.more[1])`, 14},
		{"receiver_nested", "i64", `struct Row {items:[2]i64, }
struct Table {row:Row, }
func (self: &mut Table) set(x:i64) {self.row.items[1] = x}
func local(t:Table) -> i64 { var c = t; c.set(71); return c.row.items[1] }`, `    var a:Table
    a.set(x)
    var b = a
    b.set(7)
    return local(b) + b.row.items[1]*10 + a.row.items[1]*100`, 441},
		{"trait_specialization", "i64", `trait Weight { func weight(self: &Self) -> i64; }
impl<T> Weight for T { func weight(self: &T) -> i64 { return 2 } }
@specialize
impl Weight for u32 { func weight(self: &u32) -> i64 { return 39 } }
struct Item<T> { data:T, }
func (self: &Item<T>) measure() -> i64 {return self.data.weight()}
func measure<T>(value: T) -> i64 { return value.weight() }`, `    var a: Item<i64>
    var b: Item<u32>
    return a.measure() + b.measure() + measure(x) + measure(x as u32)`, 82},
		{"record_payload", "i64", `enum Message { Move { id: u32, count: i64 }, Done }
func read(v: Message) -> i64 {
    return match v { .Move{count,id} => count + (id as i64), .Done => 0, };
}`, `let a: Message = .Move(7, x)
 return read(a)`, 10},
		{"nested_payload", "i64", `enum Leaf { Empty, Tiny(u8), Wide(i64) }
enum Tree { None, One(Leaf), Pair(i64,Leaf) }
func count(v: Leaf) -> i64 {
    return match v { .Empty => 0, .Tiny(n) => n as i64, .Wide(n) => n, };
}
func sum(v: Tree) -> i64 {
    return match v { .None => 0, .One(l) => count(l), .Pair(n,l) => n + count(l), };
}`, `let v: Tree = .Pair(x, .Tiny(9))
 return sum(v) + sum(.One(.Wide(92)))`, 104},
		{"generic_payload", "i64", `enum Either<L,R> { Left(L), Right(R) }
func read(v: Either<u8,i64>) -> i64 {
    return match v { .Left(n)=> n as i64, .Right(n)=>n, };
}`, `let left: Either<u8,i64> = .Left(7)
 return read(left) + read(.Right(x))`, 10},
		{"mixed_payload", "i64", `enum Mixed { Empty, Tiny(u8), Wide(i64), Pair(u8,u32) }
func sample(v: Mixed) -> i64 {
    return match v { .Empty => 0, .Tiny(n) => n as i64, .Wide(n) => n, .Pair(a,b) => (a as i64)+(b as i64), };
}`, `let v: Mixed = .Pair(7, 12345)
 return sample(.Tiny(35)) + sample(v) + sample(.Wide(x))`, 12390},
		{"signed", "i64", "", `let n = -x - 14
 return (n / 5) * 100 + (n % 5) * 10 + (n >> 2)`, ^uint64(324)},
		{"negative_literal", "i64", "", `return -17`, ^uint64(16)},
		{"minimum", "i64", "", `return (-1 - 9223372036854775807)`, 1 << 63},
		{"unsigned", "i64", "", `let n = (1u64 << 63u64) + (x as u64)
 return ((n >> 60u64) + n / 10u64 + n % 10u64) as i64`, 922337203685477590},
		{"narrow", "i64", "", `let n = (x + 508) as u8
 return (n as i8) as i64`, ^uint64(0)},
		{"negative_zero", "f64", "", `return -((x - 3) as f64)`, 1 << 63},
		{"positive_inf", "f64", "", `return 1.0 / ((x - 3) as f64)`, 0x7ff0000000000000},
		{"negative_inf", "f64", "", `return -1.0 / ((x - 3) as f64)`, 0xfff0000000000000},
		{"nan", "f64", "", `let zero = (x - 3) as f64
 return zero / zero`, 0xfff8000000000000},
		{"subnormal", "f64", "", `var v = (x - 2) as f64
 for i in 0..1074 { v = v * 0.5 }
 return v`, 1},
		{"round_f32", "f32", "", `return (16777216 + x) as f32`, 0x4b800002},
		{"truncate", "i64", "", `return (-(x as f64) - 0.75) as i64`, ^uint64(2)},
		{"sqrt", "f64", "", `return sqrt((x + 1) as f64)`, 0x4000000000000000},
		{"abs", "f64", "", `return abs(-(x as f64))`, 0x4008000000000000},
		{"slice", "i64", "", `let a: [4]i64 = [1, x, 5, 9]
 let s: []i64 = a[1..3]
 return s[0] * 10 + s[1]`, 35},
		{"struct", "i64", `struct Point { a: i64, b: i64 }`, `let p = Point.{ a: x, b: 7 }
 return p.a + p.b`, 10},
		{"columns", "i64", `@soa struct Row { a: i64, b: i64 }`, `var rows: [2]Row
 rows[1].a = x
 rows[0].b = 7
 return rows[1].a + rows[0].b`, 10},
		{"payload", "i64", `enum Shape { Rect(i64, i64), Empty }`, `let s = Shape.Rect(x, 5)
 return match s { .Rect(w,h) => w*h, .Empty => 0, }`, 15},
		{"optional", "i64", "", `let a: ?i64 = some(x)
 let b: ?i64 = none
 return (a ?? 1) + (b ?? 7)`, 10},
		{"unwrap", "i64", "", `let a: ?i64 = some(x)
 let b: ?i64 = none
 return a.unwrap_or(1) + b.unwrap_or(7)`, 10},
		{"result", "i64", `var trace: i64 = 0
func leaf(n: i64) -> !i64 {
 if n < 0 { fail 7 }
 return n
}
func attempt(n: i64) -> !i64 {
 errdefer { trace = trace + 1 }
 let v = leaf(n)?
 return v * 2
}`, `let a = attempt(x)
 let b = attempt(-x)
 return (a ?? 0) + (b.err as i64) * 10 + trace * 100`, 176},
		{"generic", "i64", `func twice<T>(v: T) -> T { return v + v }`, `return twice(x) + (twice(4u32) as i64)`, 14},
		{"parallel", "i64", "", `var a: [4]i64
 par for i in 0..4 { a[i] = i + x }
 return a[0] + a[1] + a[2] + a[3]`, 18},
		{"parallel_initialized", "i64", "", `var a: [4]i64 = [0, 0, 0, 0]
 par for i in 0..4u32 { a[i] = (i as i64) + x }
 return a[0] + a[1] + a[2] + a[3]`, 18},
		{"enum", "i64", `enum Mode: u32 { Idle = 4, Active }`, `let mode: Mode = .Active
 return (mode as u32) as i64`, 5},
		{"subnormal_f32", "f32", "", `var v = (x - 2) as f32
 for i in 0..149 { v = v * 0.5f32 }
 return v`, 1},
		{"wrap", "i64", "", `let n = (x as u64) + 0xffffffffffffffffu64
 return (n >> 1u64) as i64`, 1},
		{"bytes", "i64", "", `let a: [4]u8 = [0u8, 255u8, 128u8, 10u8]
 var v: i64 = 0
 for i in 0..4 { v = (v << 8) + (a[i] as i64) }
 return v`, 0xff800a},
		{"core", "i64", string(core), `return ClampI64(x, 5, 10) + AbsI64(-x)`, 8},
	}
}

func (p program) width() int {
	if p.kind == "f32" {
		return 4
	}
	return 8
}
