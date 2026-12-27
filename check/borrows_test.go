package check_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

const viewDecls = `pkg views
struct View { data: []mut u8 }
struct Refs { a: &u32, b: &mut u32 }
func process(a: []mut u8, b: []mut u8) {}
func pair(a: View, b: View) {}
func refs(r: Refs) {}
`

func TestBorrowParity(t *testing.T) {
	for _, tc := range []struct{ name, src, code string }{
		{"drums", `struct DrumTables { exp: [][2]f64, steps: []f64 }
struct DrumState { counters: []mut u32, phase: []mut f64 }
func DrumHit(s: DrumState, t: DrumTables) { s.phase[0] = t.steps[0] * t.exp[0][1]; }
func f(t: DrumTables) {
    var counters: [1]u32
    var phase: [1]f64
    let state = DrumState.{counters:counters[0..1], phase:phase[0..1]}
    DrumHit(state,t)
}`, ""},
		{"constants", "func f(buf: []mut u8) { process(buf[0..512], buf[512..1024]); }", ""},
		{"symbolic", "func f(buf: []mut u8, mid: usize) { process(buf[0..mid],buf[mid..buf.len]); }", ""},
		{"helpers", "func f(buf: []mut u8, mid: usize) { let l = buf.split_at_mut_left(mid); let r = buf.split_at_mut_right(mid); pair(View.{data:l}, View.{data:r}); }", ""},
		{"refs", "func f() { let a: u32 = 1; var b: u32; refs(Refs.{a:&a,b:&mut b}); }", ""},
		{"downward", "func f() { var a: [8]u8; let x = View.{data:a[0..4]}; let y = View.{data:a[4..8]}; pair(x,y); }", ""},
		{"arena", "func f() { arena a(4KiB) { let x = View.{data:a.alloc(8)}; let y = View.{data:a.alloc(8)}; pair(x,y); } }", ""},
		{"whole", "func f(buf: []mut u8) { process(buf,buf); }", "KD3002"},
		{"overlap", "func f(buf: []mut u8) { process(buf[0..513],buf[512..1024]); }", "KD3002"},
		{"dynamic", "func f(buf: []mut u8,a: usize,b: usize,c: usize,d: usize) { process(buf[a..b],buf[c..d]); }", "KD3002"},
		{"views", "func f(buf: []mut u8) { let x = View.{data:buf}; pair(x,View.{data:buf}); }", "KD3002"},
		{"inner_tail", "func f(flag: bool, buf: []mut u8) { let x = if flag { var a: [8]u8; View.{data:a[0..8]} } else { View.{data:buf} }; }", "KD3002"},
		{"outer_tail", "func f(flag: bool, buf: []mut u8) { var a: [8]u8; let x = if flag { View.{data:a[0..8]} } else { View.{data:buf} }; }", ""},
		{"return", "func f() -> View { var buf: [8]u8; let v = View.{data:buf[0..8]}; return v; }", "KD3002"},
		{"method_store", "func (v: &mut View) Init(mut src: []mut u8) { v.data = src } func f() -> View { var buf: [8]u8; var x: View; x.Init(buf[..]); return x; }", "KD3002"},
		{"method_generic", "struct V<T> { data: []mut T } func (v: &mut V<T>) Init(mut src: []mut T) { v.data = src } func f() -> V<i32> { var buf: [8]i32; var x: V<i32>; x.Init(buf[..]); return x; }", "KD3002"},
		{"method_caller_storage", "func (v: &mut View) Init(mut src: []mut u8) { v.data = src } func f(mut buf: []mut u8) -> View { var x: View; x.Init(buf); return x; }", ""},
		{"method_ref", "func (v: &mut View) Init(mut src: []mut u8) { v.data = src } func f() { var x: View; let p = &mut x; arena a(4KiB) { p.Init(a.alloc(8)); } }", "KD3002"},
		{"method_temporary", "struct A { a: [8]u8 } func (x: &A) Buf() -> []u8 { return x.a[..] } func f() -> []u8 { var x: A; return x.Buf(); }", "KD3002"},
		{"method_alias", "func (x: &mut View) Read(y: &View) {} func f() { var x: View; x.Read(&x); }", "KD3005"},
		{"global", "var g: View; func f(x: View) { g = x; }", "KD3002"},
		{"retry_output", "func put(v: &mut View, src: []mut u8) { v.data = src; } func f(buf: []mut u8) { var x: View; put(&mut x,buf); put(&mut x,buf); }", ""},
		{"separate_arguments", "struct Counter { n: u32 } func step(c: &mut Counter,v: &mut View) { c.n = 1; v.data[0] = 1; } func f(buf: []mut u8) { var x = View.{data:buf}; var c: Counter; step(&mut c,&mut x); step(&mut c,&mut x); }", ""},
		{"reads_before_store", "func put(v: &mut View, src: []mut u8) { v.data[0] = 1; v.data = src; } func f(buf: []mut u8) { var x = View.{data:buf}; put(&mut x,buf); }", "KD3002"},
		{"saved_ref", "func f(buf: []mut u8) { var x: View; let r = &mut x; r.data = buf; process(r.data,buf); }", "KD3002"},
		{"copied_deref", "func f(x: &mut View) { let copy = *x; pair(copy,copy); }", "KD3002"},
		{"call_store", "func put(v: &mut View, src: []mut u8) { v.data = src; } func f() { var x: View; arena a(4KiB) { put(&mut x,a.alloc(8)); } }", "KD3002"},
		{"call_store_alias", "func put(v: &mut View, src: []mut u8) { v.data = src; } func f(buf: []mut u8) { var x: View; put(&mut x,buf); pair(x,View.{data:buf}); }", "KD3002"},
		{"arena_field", "func f() { var x: View; arena a(4KiB) { x.data = a.alloc(8); } }", "KD3002"},
		{"local_refs", "func f() -> Refs { var a: u32; var b: u32; return Refs.{a:&a,b:&mut b}; }", "KD3002"},
		{"split_arity", "func f(buf: []mut u8) { let v = buf.split_at_mut_right(); }", "KD2040"},
		{"split_readonly", "func f(buf: []u8) { let v = buf.split_at_mut_left(1); }", "KD3005"},
		{"bytes_alias", "type Packet = [2048]u8; func f() { var a: Packet; let v: []u8 = a.as_bytes(); }", ""},
		{"bytes_alias_escape", "type Byte = u8; type Buf = [10]Byte; func f() -> []u8 { var a: Buf; return a.as_bytes(); }", "KD3002"},
		{"bytes_param_escape", "func f(a: [4]u8) -> []u8 { return a.as_bytes(); }", "KD3002"},
		{"bytes_slice", "func f(a: []mut u8) -> []u8 { a[0] = 3; return a.as_bytes(); }", ""},
		{"bytes_method", "struct H { i: u8 } func (self: H) as_bytes() -> u8 { return self.i; } func f(x: H) -> u8 { return x.as_bytes(); }", ""},
		{"bytes_arity", "func f() { var a: [160]u8; let v = a.as_bytes(1); }", "KD2040"},
		{"bytes_escape", "func f() -> []u8 { var a: [160]u8; return a.as_bytes(); }", "KD3002"},
		{"string_escape", "func f() -> str { var a: [16]u8; return a[..].as_str(); }", "KD3002"},
		{"string_copy", "func f() -> str { var a: [16]u8; let s = a[..].as_str(); let u = s; return u.trim(); }", "KD3002"},
		{"string_literal", "func f() -> str { let s = \"hello\"; return s.trim(); }", ""},
		{"string_zero", "func f() -> str { var s: str; return s; }", ""},
		{"string_static", "func f() -> str { let s = \"hello\"; let a = s.bytes(); return a.as_str(); }", ""},
		{"string_coalesce", "func f() -> str { var a: [16]u8; let s: ?str = some(a[..].as_str()); return s ?? \"default\"; }", "KD3002"},
		{"string_fallback", "func f(s: ?str) -> str { var a: [16]u8; return s ?? a[..].as_str(); }", "KD3002"},
		{"string_global", "var g: str; func f(s: str) { g = s; }", "KD3002"},
		{"string_global_array", "var g: [4]str; func f(s: str) { g[0] = s; }", "KD3002"},
		{"string_static_global", "var g: str; func f() { g = \"fixed\"; }", ""},
		{"string_static_slice", "func f() -> str { let s = \"hello\"; return s[..3]; }", ""},
		{"string_out", "func set(v: &mut str, s: str) { *v = s; } func f() -> str { var v: str; var a:[4]u8; set(&mut v,a[..].as_str()); return v; }", "KD3002"},
		{"string_out_global", "var g: str; func set(v: &mut str, s: str) { *v = s; } func f(s: str) { set(&mut g,s); }", "KD3002"},
		{"string_out_caller", "func set(v: &mut str, s: str) { *v = s; } func f(s: str) -> str { var v: str; set(&mut v,s); return v; }", ""},
		{"string_array_set", "func set(mut dst: []mut str, s: str) { dst[0] = s; } func f() -> str { var dst:[2]str; var a:[4]u8; set(dst[..],a[..].as_str()); return dst[0]; }", "KD3002"},
		{"string_static_buffer", "struct S { text: str } var g: S; var buf: [4]u8; func f() { g = S.{text:buf[..].as_str()}; }", ""},
		{"string_record_global", "struct S { text: str } var g: S; func f(s: str) { g = S.{text:s}; }", "KD3002"},
		{"string_record_global_field", "struct S { text: str } var g: S; func f(s: str) { g.text = s; }", "KD3002"},
		{"string_array_global_local", "var a: [2]str; func f() { var buf: [4]u8; a[1] = buf[..].as_str(); }", "KD3002"},
		{"string_param", "func f(s: str) -> str { let x = s.bytes()[1..]; return x.as_str(); }", ""},
		{"string_record", "struct Name { s: str } func f() -> Name { var a: [16]u8; return Name.{s:a[..].as_str()}; }", "KD3002"},
		{"string_alias", "func read(s: str, mut a: []mut u8) {} func f() { var a: [16]u8; read(a[..].as_str(),a[..]); }", "KD3002"},
		{"view_receiver", "func (v: &View) Text() -> str { return v.data[..].as_str() } func f(mut buf: []mut u8) -> str { let v = View.{data:buf}; return v.Text(); }", ""},
		{"view_generic", "struct S<T> { data: []mut T } func (v: &S<T>) Items() -> []T { return v.data[..] } func f(mut buf: []mut u8) -> []u8 { let v = S.{data:buf}; return v.Items(); }", ""},
		{"view_local", "func (v: &View) Text() -> str { return v.data[..].as_str() } func f() -> str { var a: [16]u8; let v = View.{data:a[..]}; return v.Text(); }", "KD3002"},
		{"string_write", "func f() -> str { var s = \"hello\"; var a: [16]u8; s = a[..].as_str(); return s; }", "KD3002"},
		{"bytes_conflict", "func both(a: []u8, b: []mut u8) {} func f() { var a: [8]u8; both(a.as_bytes(), a[0..4]); }", "KD3002"},
		{"bytes_write", "func f() { var a: [4]u8; let v = a.as_bytes(); v[0] = 1; }", "KD3005"},
		{"bytes_mut_ref", "func f() { var a: [4]u8; let v = a.as_bytes(); let p = &mut v[0]; }", "KD3005"},
		{"bytes_mut_cast", "func f() { var a: [4]u8; let v = a.as_bytes() as []mut u8; }", "KD3005"},
		{"bytes_temporary", "func f() { let v = [7u8, 9u8].as_bytes(); }", "KD3002"},
		{"bytes_field_escape", "struct H { data: [8]u8 } func f() -> []u8 { var a: H; return a.data.as_bytes(); }", "KD3002"},
		{"bytes_read", "func both(a: []u8, b: []u8) {} func f() { var a: [8]u8; both(a.as_bytes(), a.as_bytes()); }", ""},
		{"bytes_reborrow", "func f() { var a: [8]u8; let v = a.as_bytes(); let w = v.split_at_mut_left(2); }", "KD3005"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := viewDecls + tc.src + "\n"
			ds := runCheckOnSingleFile(t, "views.kd", src)
			ok := len(ds) == 0 && tc.code == ""
			for _, d := range ds {
				if d.Diag.Code == tc.code {
					ok = true
				}
			}
			if !ok {
				t.Fatalf("check: want %q, got %+v", tc.code, ds)
			}
			_, bd, err := frontend.Compile("views.kd", []byte(src))
			ok = err == nil && tc.code == ""
			for _, d := range bd {
				if d.Code == tc.code {
					ok = true
				}
			}
			if !ok {
				t.Fatalf("compile: want %q, got %v, %+v", tc.code, err, bd)
			}
		})
	}
}

func TestBorrowBoundaryEdit(t *testing.T) {
	checkBorrowEdit(t, "func f(buf: []mut u8) { process(buf[0..4],buf[4..8]); }", "0..4", "0..5", 1)
}

func TestBorrowInitializerEdit(t *testing.T) {
	checkBorrowEdit(t, "func put(v: &mut View, src: []mut u8) { v.data = src; } func f(buf: []mut u8) { var x = View.{data:buf}; put(&mut x,buf); }", "v.data = src", "v.data[0] = 1; v.data = src", 2)
}

func TestBorrowAccessorEdit(t *testing.T) {
	checkBorrowEdit(t, "struct Text { data: []u8, inline: [2]u8 } func (v: &Text) TextValue() -> str { return v.data[..].as_str() } func f(buf: []u8) -> str { let v = Text.{data:buf}; return v.TextValue(); }", "v.data[..]", "v.inline[..]", 2)
}

func checkBorrowEdit(t *testing.T, body, before, after string, rechecked int) {
	t.Helper()
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	src := viewDecls + body + "\n"
	root := overlay.New()
	defer root.Close()
	put := func(layer *overlay.Layer, src string) {
		t.Helper()
		if err := layer.Put("views.kd", overlay.Document{Language: lang, Source: frontend.InsertSemicolons([]byte(src))}); err != nil {
			t.Fatal(err)
		}
	}
	put(root, src)
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil || len(res.Diagnostics) != 0 {
		t.Fatalf("initial: %v %+v", err, res)
	}
	fork, err := root.Fork()
	if err != nil {
		t.Fatal(err)
	}
	defer fork.Close()
	put(fork, strings.Replace(src, before, after, 1))
	res, err = idx.CheckFork(fork)
	if err != nil || len(res.Diagnostics) != 1 || res.Diagnostics[0].Diag.Code != "KD3002" || res.Stats.DeclsRechecked != rechecked {
		t.Fatalf("edit: %v %+v", err, res)
	}
}
