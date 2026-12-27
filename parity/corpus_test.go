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
	core, ok := stdlib.Source("core")
	if !ok {
		t.Fatal("missing std.core")
	}
	return []program{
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
