package entity

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func kd(s string) []byte { return []byte("pkg p\n" + s + "\n") }

func assertContains(t *testing.T, src []byte, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !bytes.Contains(src, []byte(part)) {
			t.Errorf("missing %q in\n%s", part, src)
		}
	}
}

func formatted(t *testing.T, src []byte) {
	t.Helper()
	got, err := frontend.Format(src)
	if err != nil || !bytes.Equal(src, got) {
		t.Fatalf("unstable format (%v):\n%s\nsecond pass:\n%s", err, src, got)
	}
}

func TestExtractRoundTrip(t *testing.T) {
	src := []byte(`// Package p.
pkg p
import foo.{b, a}
// Pair holds two numbers.
@derive(Eq)
struct Pair {
    // First.
    x: u32, // Horizontal.
    y: u32, // Vertical.
}
enum Choice {
    A, // Letter A.
    // Letter B.
    B(u32),
}
trait Read {
    func get() -> u32;
}
impl Read for Pair {
    func get() -> u32 {return 1}
}
impl Pair {
    func add() {}
}
func (self: &Pair) Len() -> u32 {return 2}
func f() uses /clock:ro {
    // Important.
    return
}
cap Files at "/fs" {file "foo": ro u32,}
capability Reader {read(x: u32) -> u32}
type Count = u32
const Limit = 2
var total: u32 = 1
extern "C" func cfunc() -> u32;
test "example" { expect true; }
verify "law" { reject false; }
unit "suite" {
    before each { expect true; }
    given "a" { then "b" { expect true; } }
}
table "numbers" [{x: 1}] |row| { expect row.x == 1; }
property "identity"(x: u32) { expect x == x; }
`)
	m, err := Extract("a.kd", src)
	if err != nil {
		t.Fatal(err)
	}
	if m.PkgDoc != "// Package p." || m.Decls[0].Doc != "// Pair holds two numbers." || m.Decls[0].Line != 5 {
		t.Fatalf("bad docs or location: %+v", m)
	}
	ids := []string{"struct::Pair", "enum::Choice", "trait::Read", "impl::Read::Pair", "impl::_::Pair", "fn::Pair.Len", "fn::f", "cap::Files", "capability::Reader", "type::Count", "const::Limit", "var::total", "extern::cfunc", "test::example", "verify::law", "suite::suite", "table::numbers", "property::identity"}
	if len(m.Decls) != len(ids) {
		t.Fatalf("%d declarations", len(m.Decls))
	}
	for i, d := range m.Decls {
		if d.ID != "p::"+ids[i] || len(d.SigDigest) != 64 || len(d.BodyDigest) != 64 {
			t.Errorf("bad declaration %+v", d)
		}
	}
	out, err := Render(m)
	if err != nil {
		t.Fatalf("%v\n%s", err, m.render())
	}
	assertContains(t, out, "// Horizontal.\n    x:", "// Vertical.\n    y:", "// Letter A.\n    A,", "// Letter B.\n    B(u32)", "// Important.", "expect row.x == 1", "then \"b\"", "reject false", "expect x == x")
	formatted(t, out)
	again, err := Extract("b.kd", out)
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range again.Decls {
		if d.BodyDigest != m.Decls[i].BodyDigest || d.SigDigest != m.Decls[i].SigDigest {
			t.Fatalf("unstable digest for %s", d.ID)
		}
	}
}

func TestDigestTiers(t *testing.T) {
	decl := func(s string) DeclEntity {
		m, err := Extract("test.kd", kd(s))
		if err != nil {
			t.Fatal(err)
		}
		return m.Decls[0]
	}
	a := decl("func f() -> u32 {return 1}")
	b := decl("func f() -> u32 { return 2; }")
	c := decl("func f() -> u32 uses /fs:ro { return 2; }")
	if a.SigDigest != b.SigDigest || a.BodyDigest == b.BodyDigest || b.SigDigest == c.SigDigest {
		t.Fatal("signature and body digest mismatch")
	}
	if decl("func f()->u32{return 1;}").BodyDigest != a.BodyDigest {
		t.Error("whitespace changed digest")
	}
	if decl("impl A {func f() -> u32 {return 1}}").SigDigest != decl("impl A {func f() -> u32 {return 2}}").SigDigest {
		t.Error("method body changed impl signature")
	}
}

func TestJoinLaws(t *testing.T) {
	for _, tt := range []struct {
		name, a, b, c string
		allow         bool
	}{
		{"declarations", "func z() {}", "func a() {}", "func m() {}", false},
		{"imports", "import foo.{z, x}", "import foo.{x, b}", "import bar\nimport foo.{a}", false},
		{"fields", "struct S {z:u32}", "struct S {c:i32}", "struct S {b:u32}", false},
		{"derived", "@derive(Json)\nstruct S {}", "@derive(Eq)\nstruct S {}", "@derive(Debug)\nstruct S {}", false},
		{"variants", "enum V { C }", "enum V { B }", "enum V { A }", false},
		{"methods", "impl A {func z(){}}", "impl A {func c(){}}", "impl A {func a(){}}", false},
		{"uses", "func f() uses /fs:wo {}", "func f() uses /fs:ro {}", "func f() uses /clock:stat {}", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			join := func(a, b []byte) []byte {
				t.Helper()
				r, err := Join(a, b, MergeOptions{AllowCapWidening: tt.allow})
				if err != nil || !r.Clean {
					t.Fatalf("%v %+v\n%s\n%s", err, r, a, b)
				}
				return r.Merged
			}
			a, b, c := kd(tt.a), kd(tt.b), kd(tt.c)
			if !bytes.Equal(join(a, a), a) {
				t.Fatal("not idempotent")
			}
			ab := join(a, b)
			if !bytes.Equal(ab, join(b, a)) {
				t.Fatal("not commutative")
			}
			abc := join(ab, c)
			if !bytes.Equal(abc, join(a, join(b, c))) {
				t.Fatal("not associative")
			}
			if !bytes.Equal(abc, join(abc, a)) {
				t.Fatal("replay changed state")
			}
			formatted(t, abc)
		})
	}
}

func merge(t *testing.T, base, a, b string, allow bool) *MergeResult {
	t.Helper()
	r, err := Merge3(kd(base), kd(a), kd(b), MergeOptions{AllowCapWidening: allow})
	if err != nil {
		t.Fatal(err)
	}
	if r.Clean {
		formatted(t, r.Merged)
	}
	return r
}

func TestMerge3(t *testing.T) {
	for _, tt := range []struct {
		name, base, a, b string
		want             []string
	}{
		{"concurrent additions", "", "func z() {}", "func a() {}", []string{"func a() {}\n\nfunc z() {}"}},
		{"same edit", "func f() {}", "func f() {return}", "func f() {return}", []string{"return"}},
		{"one edit", "func f() {}", "func f() {}", "func f() {return}", []string{"return"}},
		{"doc and edit", "// F.\nfunc F() {}", "// New F.\nfunc F() {}", "// F.\nfunc F() {return}", []string{"// New F.\nfunc F()", "return"}},
		{"fields", "struct S {x:u32}", "struct S {x:u32,z:u8}", "struct S {x:u32,a:u8}", []string{"x: u32,\n    a: u8,\n    z: u8,"}},
		{"methods", "impl A {}", "impl A {func z(){}}", "impl A {func a(){}}", []string{"func a()", "func z()"}},
		{"trait", "trait A {}", "trait A {func a();}", "trait A {func b();}", []string{"func a()", "func b()"}},
		{"cap", "cap A {}", "cap A {file \"one\": ro u32}", "cap A {file \"two\": wo u32}", []string{"\"one\": ro", "\"two\": wo"}},
		{"capability", "capability A {}", "capability A {one() -> u8}", "capability A {two() -> u8}", []string{"one() -> u8;", "two() -> u8"}},
		{"derive", "struct S {}", "@derive(Json)\nstruct S {}", "@derive(Eq)\nstruct S {}", []string{"@derive(Eq, Json)"}},
		{"imports", "import foo.{x}", "import foo.{y,x}", "import bar\nimport foo.{z,x}", []string{"import bar\nimport foo.{x, y, z}"}},
		{"wire single", "@wire\nstruct S {z:u32}", "@wire\nstruct S {z:u32,a:u32}", "@wire\nstruct S {z:u32}", []string{"z: u32,\n    a: u32,"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := merge(t, tt.base, tt.a, tt.b, false)
			if !r.Clean {
				t.Fatal(r.Conflicts)
			}
			assertContains(t, r.Merged, tt.want...)
			if !bytes.Equal(r.Merged, merge(t, tt.base, tt.b, tt.a, false).Merged) {
				t.Fatal("order dependent")
			}
		})
	}
	r := merge(t, "func gone() {}", "", "func gone() {}", false)
	if !r.Clean || bytes.Contains(r.Merged, []byte("gone")) {
		t.Fatal("resurrected deleted function")
	}
	r = merge(t, "struct A {x:u8}", "struct A {}", "struct A {x:u8,y:u8}", false)
	if !r.Clean || bytes.Contains(r.Merged, []byte("x:")) {
		t.Fatal("resurrected deleted field")
	}
}

func TestConflicts(t *testing.T) {
	for _, tt := range []struct {
		base, a, b string
		kind       ConflictKind
	}{
		{"func f() {}", "", "func f(){return}", ConflictDeleteModify},
		{"func f()->u32{return 1}", "func f()->u32{return 2}", "func f()->u32{return 3}", ConflictBody},
		{"struct S {}", "struct S {x:u8}", "struct S {x:u16}", ConflictSignature},
		{"struct S {x:u8}", "struct S {}", "struct S {x:u16}", ConflictDeleteModify},
		{"@wire\nstruct S {}", "@wire\nstruct S {x:u8}", "@wire\nstruct S {y:u8}", ConflictWireLayout},
		{"@wire\nstruct S {x:u8,y:u8}", "@wire\nstruct S {x:u16,y:u8}", "@wire\nstruct S {x:u8,y:u16}", ConflictWireLayout},
		{"func f() {}", "func f() uses /fs:ro {}", "func f() {}", ConflictCapabilityWidening},
		{"func f() uses /fs:ro {}", "func f() uses /fs:rw {}", "func f() uses /fs:rw {}", ConflictCapabilityWidening},
		{"impl S {}", "impl S {func f() uses /clock:ro {}}", "impl S {}", ConflictCapabilityWidening},
		{"", "func f() uses /fs:ro {}", "", ConflictCapabilityWidening},
	} {
		r := merge(t, tt.base, tt.a, tt.b, false)
		if r.Clean || !slices.ContainsFunc(r.Conflicts, func(c EntityConflict) bool { return c.Kind == tt.kind }) {
			t.Errorf("expected %s for %q, got %+v", tt.kind, tt.a, r.Conflicts)
		}
		assertContains(t, r.Merged, "<<<<<<< ours\n", "=======\n", ">>>>>>> theirs\n")
	}
}

func TestCapabilityJoin(t *testing.T) {
	a, b := "func f() uses /fs:ro {}", "func f() uses /fs:wo, /clock:ro {}"
	r, err := Join(kd(a), kd(b), MergeOptions{})
	if err != nil || r.Clean || r.Conflicts[0].Kind != ConflictCapabilityWidening {
		t.Fatalf("%v %+v", err, r)
	}
	r = merge(t, "func f() uses /fs:stat {}", a, b, true)
	if !r.Clean {
		t.Fatal(r.Conflicts)
	}
	assertContains(t, r.Merged, "uses /clock:ro, /fs:rw")
	r = merge(t, a, a, "func f() {}", false)
	if !r.Clean || strings.Contains(string(r.Merged), "uses") {
		t.Fatal("restriction lost")
	}
}

func TestMoveAndEdit(t *testing.T) {
	base := map[string][]byte{"a.kd": kd("// F.\nfunc F() -> u32 {return 1}")}
	moved := map[string][]byte{"b.kd": base["a.kd"]}
	edit := map[string][]byte{"a.kd": kd("// F.\nfunc F() -> u32 {return 2}")}
	r, err := MergePackage(base, moved, edit, MergeOptions{})
	if err != nil || !r.Clean || len(r.Files) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	assertContains(t, r.Files["b.kd"], "// F.\nfunc F()", "return 2")
}

func TestMemberDocOwnership(t *testing.T) {
	r := merge(t, "struct S {}", "struct S {\n z: u8, // Last.\n}", "struct S {\n // First.\n a: u8,\n}", false)
	if !r.Clean {
		t.Fatal(r.Conflicts)
	}
	assertContains(t, r.Merged, "// First.\n    a: u8,\n    // Last.\n    z: u8,")
	r = merge(t, "enum E { X }", "enum E { X, Z, // Last.\n}", "enum E { X,\n// First.\n A }", false)
	if !r.Clean {
		t.Fatal(r.Conflicts)
	}
	assertContains(t, r.Merged, "// First.\n    A,\n    // Last.\n    Z,")
}

func TestWireProtection(t *testing.T) {
	a := "@wire\nstruct S {x:u8,y:u8}"
	b := "@wire\nstruct S {y:u8,x:u8}"
	r, err := Join(kd(a), kd(b), MergeOptions{AllowCapWidening: true})
	if err != nil || r.Clean || r.Conflicts[0].Kind != ConflictWireLayout {
		t.Fatalf("reordered wire: %v %+v", err, r)
	}
	r = merge(t, a, "@wire\nstruct S {x:u8}", "@wire\nstruct S {x:u8,\n// Keep y.\ny:u8}", false)
	if r.Clean || r.Conflicts[0].Kind != ConflictDeleteModify {
		t.Fatalf("lost concurrent doc edit: %+v", r)
	}
}

func TestUseModes(t *testing.T) {
	for _, tt := range []struct{ a, b, want string }{
		{"none", "stat", "stat"}, {"stat", "ro", "ro"}, {"wo", "stat", "wo"},
		{"ro", "wo", "rw"}, {"rw", "ctl", "ctl"}, {"exec", "ro", "ctl"},
	} {
		a, b := "func f() uses /fs:"+tt.a+" {}", "func f() uses /fs:"+tt.b+" {}"
		r, err := Join(kd(a), kd(b), MergeOptions{AllowCapWidening: true})
		if err != nil || !r.Clean {
			t.Fatalf("%v %+v", err, r)
		}
		assertContains(t, r.Merged, "/fs:"+tt.want)
	}
	r := merge(t, "func f() uses /fs:ro {}", "func f() uses /fs:ro {}", "func f() uses /fs:wo {}", true)
	assertContains(t, r.Merged, "/fs:rw")
	r = merge(t, "func f() uses /fs:rw {}", "func f() uses /fs:ro {}", "func f() uses /fs:rw {return}", false)
	if !r.Clean {
		t.Fatal(r.Conflicts)
	}
	assertContains(t, r.Merged, "/fs:ro", "return")
}

func TestPackageMoveWithMethodRemoval(t *testing.T) {
	base := map[string][]byte{"a.kd": kd("impl S {func f(){} func g(){}}")}
	moved := map[string][]byte{"b.kd": base["a.kd"]}
	edited := map[string][]byte{"a.kd": kd("impl S {func f(){return}}")}
	r, err := MergePackage(base, moved, edited, MergeOptions{})
	if err != nil || !r.Clean || len(r.Files) != 1 || strings.Contains(string(r.Files["b.kd"]), "func g") {
		t.Fatalf("%v %+v", err, r)
	}
	assertContains(t, r.Files["b.kd"], "func f()", "return")
}

func TestEmptyAncestorAndDeletion(t *testing.T) {
	r, err := Merge3(nil, kd("func F() {}"), kd("func G() {}"), MergeOptions{})
	if err != nil || !r.Clean {
		t.Fatalf("%v %+v", err, r)
	}
	assertContains(t, r.Merged, "func F()", "func G()")
	r, err = Merge3(kd("func F() {}"), nil, kd("func F() {}"), MergeOptions{})
	if err != nil || !r.Clean || bytes.Contains(r.Merged, []byte("func F")) {
		t.Fatalf("%v %+v", err, r)
	}
}
