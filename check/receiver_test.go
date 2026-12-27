package check_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

func TestReceiverSpecializationParity(t *testing.T) {
	const defs = `pkg methods
struct Box<T> { item: T, }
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
func value<T>(x:T) -> T { return x }
`
	for _, tc := range []struct{ name, src, code string }{
		{"inferred", "func run() -> i64 { var box: Box<i64>; box.set(42); return box.value() }", ""},
		{"different owners", "func run(pair: Pair<bool,u8>) -> u8 { var box: Box<u8>; box.set(value(pair.value())); return box.value() }", ""},
		{"nested", "func run(outer: Box<Box<i64>>) -> i64 { return outer.value().value() }", ""},
		{"alias", "type Count = Box<u32>\nfunc run() -> u32 { var c: Count; c.set(8); return c.value() }", ""},
		{"enum", "func run(s: Slot<i64>) -> i64 { return s.fallback(7) }", ""},
		{"explicit", "func (s: &Box<U>) read<U>() -> U {return s.item}\nfunc run(b: Box<u64>) -> u64 { return b.read() }", ""},
		{"concrete", "func (s: &Box<i64>) read() -> i64 {return s.item}\nfunc run(b: Box<i64>) -> i64 { return b.read() }", ""},
		{"other specialization", "func (s: &Box<i64>) read() -> i64 {return s.item}\nfunc run(b: Box<u64>) -> i64 { return b.read() }", "KD2030"},
		{"mut ref", "func run(b: &mut Box<u32>) -> u32 { return b.replace(6) }", ""},
		{"immutable", "func run() { let b: Box<i32>; b.set(42) }", "KD2015"},
		{"immutable param", "func run(b: Box<i32>) { b.set(42) }", "KD2015"},
		{"immutable array", "func run() { let b: [2]Box<i32>; b[1].set(42) }", "KD2015"},
		{"immutable field", "struct Shelf { b: Box<i32> } func run() { let s: Shelf; s.b.set(42) }", "KD2015"},
		{"shared ref", "func run(b: &Box<u32>) { b.set(1) }", "KD2015"},
		{"wrong element", "func run() { var b: Box<bool>; b.set(1) }", "KD2015"},
		{"wrong units", "func run() { var b: Box<Duration>; b.set(1KiB) }", "KD2101"},
		{"wrong arity", "func run() { var b: Box<i64>; b.set() }", "KD2040"},
		{"unbound", "func (s: &Box<T>) invalid<U>() -> U { var x: U; return x }", "KD2501"},
		{"capability", "func (s: &Box<T>) show() uses /io/stdout:wo { println(1) }\nfunc main() { var b: Box<i64>; b.show() }", "KD4201"},
		{"transitive capability", "func (s: &Box<T>) show() uses /io/stdout:wo { println(1) }\nfunc relay(b: Box<i64>) { b.show() }\nfunc main() { var b: Box<i64>; relay(b) }", "KD4201"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := defs + tc.src + "\n"
			failed, why := runBuildOnSingleFile("methods.kd", src)
			if failed != (tc.code != "") || !strings.Contains(why, tc.code) {
				t.Errorf("want %q from build, got %s", tc.code, why)
			}
			ds := runCheckOnSingleFile(t, "methods.kd", src)
			if len(ds) == 0 && tc.code != "" || len(ds) != 0 && ds[0].Diag.Code != tc.code {
				t.Errorf("want %q from editor, got %+v", tc.code, ds)
			}
		})
	}
}

func TestReceiverSignatureEdit(t *testing.T) {
	const library = `pkg stock
struct Box<T> { item: T }
struct View<T> { elem: T }
func (b: &Box<T>) ViewOf() -> View<T> { return View.{elem:b.item}; }
func (v: &View<T>) Read() -> T { return v.elem }
func New<T>(x: T) -> Box<T> { return Box.{item:x}; }
`
	const caller = `pkg caller
import stock
struct Entry { count:i64 }
func run(e: Entry) -> i64 {
	let box = stock.New(e)
	return box.ViewOf().Read().count
}
func unrelated() -> i64 {return 1}
`
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	root := overlay.New()
	defer root.Close()
	put := func(layer *overlay.Layer, file, src string) {
		t.Helper()
		if err := layer.Put(file, overlay.Document{Language: lang, Source: frontend.InsertSemicolons([]byte(src))}); err != nil {
			t.Fatal(err)
		}
	}
	put(root, "stock/lib.kd", library)
	put(root, "caller/main.kd", caller)
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil || len(res.Diagnostics) != 0 {
		t.Fatalf("initial %v %+v", err, res)
	}
	for _, tc := range []struct{ from, to string }{
		{"Read()", "Read(n: i64)"},
		{"ViewOf()", "ViewOf(n: i64)"},
	} {
		fork, err := root.Fork()
		if err != nil {
			t.Fatal(err)
		}
		defer fork.Close()
		put(fork, "stock/lib.kd", strings.Replace(library, tc.from, tc.to, 1))
		res, err := idx.CheckFork(fork)
		if err != nil || len(res.Diagnostics) != 1 || res.Diagnostics[0].Diag.Code != "KD2040" || res.Stats.DeclsRechecked != 2 {
			t.Errorf("edit %s, expected the method and its caller to be rechecked, got %v %+v", tc.from, err, res)
		}
	}
}

func TestIterationReceiver(t *testing.T) {
	const defs = `pkg example
struct Voices<T> { data:[]T }
`
	for _, tc := range []struct{ name, src, code string }{
		{"alias", `type Notes=Voices<i64>
func (v:&Voices<T>) Items()->[]T {return v.data}
func sum(notes:Notes)->i64 {var out:i64;for note in notes {out=out+note} return out}`, ""},
		{"argument", `func (v:&Voices<T>) Items(n:i64)->[]T {return v.data}
func sum(v:Voices<i64>){for n in v {}}`, "KD2004"},
		{"exclusive", `func (v:&mut Voices<T>) Items()->[]T {return v.data}
func sum(){var v:Voices<i64>;for n in v {}}`, "KD2004"},
		{"scalar", `func (v:&Voices<T>) Items()->i64 {return 1}
func sum(v:Voices<i64>){for n in v {}}`, "KD2004"},
		{"capability", `func (v:&Voices<T>) Items()->[]T uses /io/stdout:wo {println(1); return v.data}
func main() {var v:Voices<i64>;for n in v {}}`, "KD4201"},
		{"transitive", `func (v:&Voices<T>) Items()->[]T uses /io/stdout:wo {println(1);return v.data}
func relay(v:Voices<i64>) {for n in v {}}
func main() {var v:Voices<i64>;relay(v)}`, "KD4201"},
		{"deterministic", `@fastmath
func (v:&Voices<T>) Items()->[]T {return v.data}
@deterministic
func sum(v:Voices<i64>){for n in v {}}`, "KD2041"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := defs + tc.src + "\n"
			failed, why := runBuildOnSingleFile("items.kd", src)
			if failed != (tc.code != "") || !strings.Contains(why, tc.code) {
				t.Errorf("want %q from build, got %s", tc.code, why)
			}
			ds := runCheckOnSingleFile(t, "items.kd", src)
			if len(ds) == 0 && tc.code != "" || len(ds) != 0 && ds[0].Diag.Code != tc.code {
				t.Errorf("want %q from editor, got %+v", tc.code, ds)
			}
		})
	}
}

func TestIterationSignatureEdit(t *testing.T) {
	const library = `pkg stock
struct Rows<T> { data:[]T }
func (r:&Rows<T>) Items()->[]T {return r.data}
`
	const caller = `pkg caller
import stock
func sum(rows:stock.Rows<i64>)->i64{
    var n:i64
    for e in rows{n=n+e}
    return n
}
func unrelated()->i64 {return 1}
`
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	root := overlay.New()
	defer root.Close()
	put := func(layer *overlay.Layer, file, src string) {
		t.Helper()
		if err := layer.Put(file, overlay.Document{Language: lang, Source: frontend.InsertSemicolons([]byte(src))}); err != nil {
			t.Fatal(err)
		}
	}
	put(root, "stock/lib.kd", library)
	put(root, "caller/main.kd", caller)
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil || len(res.Diagnostics) != 0 {
		t.Fatalf("initial %v %+v", err, res)
	}

	fork, err := root.Fork()
	if err != nil {
		t.Fatal(err)
	}
	defer fork.Close()
	put(fork, "stock/lib.kd", strings.Replace(library, "Items()", "Items(n:i64)", 1))
	result, err := idx.CheckFork(fork)
	if err != nil || len(result.Diagnostics) != 1 || result.Diagnostics[0].Diag.Code != "KD2004" || result.Stats.DeclsRechecked != 2 {
		t.Errorf("changing Items must recheck its caller, got %v %+v", err, result)
	}
}
