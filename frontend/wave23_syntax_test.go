package frontend_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestWave23PubKeywordRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"pub_func", "pkg p\npub func Foo() -> i32 { return 1 }\n"},
		{"pub_struct", "pkg p\npub struct S { x: i32 }\n"},
		{"pub_field", "pkg p\nstruct S { pub x: i32 }\n"},
		{"pub_const", "pkg p\npub const K: i32 = 1\n"},
		{"pub_var", "pkg p\npub var g: i32\n"},
		{"pub_impl_method", "pkg p\nstruct S { x: i32 }\nimpl S {\n    pub func Get(self: &S) -> i32 { return self.x }\n}\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, diags, err := frontend.Parse(tc.name+".kd", []byte(tc.src))
			if err == nil || len(diags) == 0 {
				t.Fatalf("expected parse error rejecting `pub` in %s, got err=%v diags=%+v", tc.name, err, diags)
			}
		})
	}
}

func TestWave23GoCapitalizationVisibilityAndCapBoundaries(t *testing.T) {
	if !frontend.IsExportedName("Open") || !frontend.IsExportedName("A") {
		t.Fatal("expected uppercase names to be exported")
	}
	if frontend.IsExportedName("open") || frontend.IsExportedName("_hidden") || frontend.IsExportedName("") || frontend.IsExportedName("main") {
		t.Fatal("expected lowercase/underscore/empty names to be unexported")
	}

	const declSrc = `pkg vis
const (
    ExportedConst = 10
    privConst = 20
)
var (
    ExportedGlobal: i64
    privGlobal: i64
)
type ExportedAlias = i64
type privAlias = i32
cap ExportedCap at "/cfg" {
    file "mode": ro u32,
}
struct ExportedStruct {
    ExportedField: i64,
    privField: i64,
}
enum ExportedEnum { One }
trait ExportedTrait {
    func Show(self: &Self) -> i64
}
impl ExportedStruct {
    func ExportedMethod(self: &ExportedStruct) -> i64 { return self.ExportedField }
    func privMethod(self: &ExportedStruct) -> i64 { return self.privField }
}
extern "c" func ExternalFn(x: i32) -> i32
func ExportedFn() -> i64 { return ExportedConst + privConst }
func helperFn() -> i64 { return privGlobal + ExportedGlobal }
verify "check_vis" {
    let _v = helperFn()
}
`
	f, diags, err := frontend.Parse("vis.kd", []byte(declSrc))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}
	if !f.Consts[0].Pub || f.Consts[1].Pub {
		t.Fatalf("const Pub mismatch: %v, %v", f.Consts[0].Pub, f.Consts[1].Pub)
	}
	if !f.Globals[0].Pub || f.Globals[1].Pub {
		t.Fatalf("global Pub mismatch: %v, %v", f.Globals[0].Pub, f.Globals[1].Pub)
	}
	if !f.Aliases[0].Pub || f.Aliases[1].Pub {
		t.Fatalf("alias Pub mismatch: %v, %v", f.Aliases[0].Pub, f.Aliases[1].Pub)
	}
	if !f.Caps[0].Pub {
		t.Fatal("expected ExportedCap.Pub == true")
	}
	if !f.Structs[0].Pub || !f.Structs[0].Fields[0].Pub || f.Structs[0].Fields[1].Pub {
		t.Fatalf("struct/field Pub mismatch: %+v", f.Structs[0])
	}
	if !f.Enums[0].Pub || !f.Traits[0].Pub || !f.Externs[0].Pub {
		t.Fatal("expected enum/trait/extern Pub == true")
	}
	if !f.Impls[0].Methods[0].Pub || f.Impls[0].Methods[1].Pub {
		t.Fatalf("impl method Pub mismatch: %v, %v", f.Impls[0].Methods[0].Pub, f.Impls[0].Methods[1].Pub)
	}
	if !f.Funcs[0].Pub || f.Funcs[1].Pub {
		t.Fatalf("func Pub mismatch: %v, %v", f.Funcs[0].Pub, f.Funcs[1].Pub)
	}
	if f.Verifies[0].Pub {
		t.Fatal("expected VerifyDecl.Pub == false")
	}

	// Lowercase helper infers Plan 9 uses; exported func and lowercase main enforce KD4201.
	helperOK := `pkg cap_vis
func helper() -> !void {
    let fd = plan9.open("/fs/data", OpenMode.Read)?
    plan9.clunk(fd)
}
func Runner() -> !void uses /fs:ro {
    helper()?
}
`
	mod, cdiags, cerr := frontend.Compile("helper_ok.kd", []byte(helperOK))
	if cerr != nil || len(cdiags) > 0 {
		t.Fatalf("expected helper inference to pass, got err=%v diags=%+v", cerr, cdiags)
	}
	if h := mod.FuncByName("helper"); h == nil || len(h.Uses) == 0 {
		t.Fatalf("expected inferred uses on lowercase helper, got %+v", h)
	}

	exportedBad := `pkg cap_vis
func Endpoint() -> !void {
    let fd = plan9.open("/fs/data", OpenMode.Read)?
    plan9.clunk(fd)
}
`
	if _, d, e := frontend.Compile("exported_bad.kd", []byte(exportedBad)); e == nil || !hasDiagCode(d, "KD4201") {
		t.Fatalf("expected KD4201 on exported func without uses, got err=%v diags=%+v", e, d)
	}

	mainBad := `pkg cap_vis
func main() ! {
    let fd = plan9.open("/fs/data", OpenMode.Read)?
    plan9.clunk(fd)
}
`
	if _, d, e := frontend.Compile("main_bad.kd", []byte(mainBad)); e == nil || !hasDiagCode(d, "KD4201") {
		t.Fatalf("expected KD4201 on lowercase main without uses, got err=%v diags=%+v", e, d)
	}

	// Formatter must never emit `pub `.
	out, ferr := frontend.Format([]byte(declSrc))
	if ferr != nil {
		t.Fatalf("Format failed: %v", ferr)
	}
	if strings.Contains(string(out), "pub ") {
		t.Fatalf("formatted output still contains `pub `:\n%s", out)
	}
	out2, ferr := frontend.Format(out)
	if ferr != nil || string(out) != string(out2) {
		t.Fatalf("Format not idempotent: err=%v\n---1---\n%s\n---2---\n%s", ferr, out, out2)
	}
}

func TestWave23SwiftMultilineStrings(t *testing.T) {
	src := "pkg ml\n" +
		"func Greet(name: str) -> str {\n" +
		"    let s: str = \"\"\"\n" +
		"        hello \"world\"\n" +
		"            indented\n" +
		"        \n" +
		"        two \"\" quotes\\nend\n" +
		"        \"\"\"\n" +
		"    let empty1: str = \"\"\"\n" +
		"\"\"\"\n" +
		"    let empty2: str = \"\"\"\n" +
		"        \"\"\"\n" +
		"    println(\"\"\"\n" +
		"        hi {name}\n" +
		"        \"\"\")\n" +
		"    if empty1.len == 0 && empty2.len == 0 {\n" +
		"        return s\n" +
		"    }\n" +
		"    return \"\"\n" +
		"}\n"

	mod, diags, err := frontend.Compile("ml.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}
	want := "hello \"world\"\n    indented\n\ntwo \"\" quotes\nend"
	f, _, _ := frontend.Parse("ml.kd", []byte(src))
	ls := f.Funcs[0].Body.Stmts[0].(*frontend.LetStmt)
	sl := ls.Value.(*frontend.StringLitExpr)
	if sl.Val != want {
		t.Fatalf("dedent mismatch:\ngot:  %q\nwant: %q", sl.Val, want)
	}
	ls1 := f.Funcs[0].Body.Stmts[1].(*frontend.LetStmt).Value.(*frontend.StringLitExpr)
	ls2 := f.Funcs[0].Body.Stmts[2].(*frontend.LetStmt).Value.(*frontend.StringLitExpr)
	if ls1.Val != "" || ls2.Val != "" {
		t.Fatalf("expected empty multiline strings, got %q and %q", ls1.Val, ls2.Val)
	}
	if mod.FuncByName("Greet") == nil {
		t.Fatal("expected lowered Greet func")
	}

	// Verify Format preserves multiline string idempotently.
	fmt1, ferr := frontend.Format([]byte(src))
	if ferr != nil {
		t.Fatalf("Format pass 1: %v", ferr)
	}
	fmt2, ferr := frontend.Format(fmt1)
	if ferr != nil || string(fmt1) != string(fmt2) {
		t.Fatalf("Format not idempotent on multiline string: err=%v\n%s\n---\n%s", ferr, fmt1, fmt2)
	}

	// Insufficient indentation must fail with KD1001.
	badIndent := "pkg ml\nfunc Bad() -> str {\n    return \"\"\"\n  too shallow\n        \"\"\"\n}\n"
	if _, d, e := frontend.Parse("bad_indent.kd", []byte(badIndent)); e == nil || !hasDiagCode(d, "KD1001") {
		t.Fatalf("expected KD1001 on insufficient multiline indentation, got err=%v diags=%+v", e, d)
	}

	// Text before closing """ on same line must fail with KD1001.
	badClose := "pkg ml\nfunc Bad() -> str {\n    return \"\"\"\n    oops\"\"\"\n}\n"
	if _, d, e := frontend.Parse("bad_close.kd", []byte(badClose)); e == nil || !hasDiagCode(d, "KD1001") {
		t.Fatalf("expected KD1001 when closing \"\"\" shares a line with text, got err=%v diags=%+v", e, d)
	}

	// Single-line triple quote must fail to parse.
	badSingle := "pkg ml\nfunc Bad() -> str {\n    return \"\"\"hello\"\"\"\n}\n"
	if _, d, e := frontend.Parse("bad_single.kd", []byte(badSingle)); e == nil || len(d) == 0 {
		t.Fatalf("expected parse error on single-line triple quote, got err=%v diags=%+v", e, d)
	}
}

func TestWave23GroupedImportsConstsGlobalsLetsAndVars(t *testing.T) {
	const src = `pkg grp

import (
    std.core
    std.math as m
    std.crypto.{Sha256}
)

const (
    Base = 40
    Bonus: i64 = 2
    Total = Base + Bonus
)

var (
    Counter: i64
    Flag: bool = true
)

struct Pair {
    a: i64,
    b: i64,
}

func add(x: i64, y: i64) -> i64 {
    return x + y
}

func Run() -> i64 {
    let _ = core.ClampI64(Total, 0, 100)
    let _ = m.AbsI64(-1)
    let _ = Sha256
    let (
        first = add(
            1,
            2
        ) // trailing comment
        p: Pair = Pair.{ a: first, b: Total }
        pick = if Flag {
            p.a + p.b
        } else {
            0
        }
    )
    var (
        acc: i64
        buf: [4]u8
    )
    var ( single: i64 = 7 )
    acc = pick + Counter + single + (buf.len as i64)
    return acc
}
`
	f, diags, err := frontend.Parse("grp.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}
	if len(f.Imports) != 3 || f.Imports[1].Alias != "m" || len(f.Imports[2].Items) != 1 || f.Imports[2].Items[0] != "Sha256" {
		t.Fatalf("unexpected grouped imports: %+v", f.Imports)
	}
	if len(f.Consts) != 3 || f.Consts[0].TypeRef != nil || f.Consts[1].TypeRef == nil || f.Consts[2].TypeRef != nil {
		t.Fatalf("unexpected grouped consts: %+v", f.Consts)
	}
	if len(f.Globals) != 2 || f.Globals[0].Value != nil || f.Globals[1].Value == nil {
		t.Fatalf("unexpected grouped globals: %+v", f.Globals)
	}

	// Verify sema infers Base and Total as i64 and zeroes Counter & acc/buf.
	cf, sdiags := frontend.Check(f)
	// Strip only unresolved external stdlib package calls if any — check const/global/let directly.
	_ = sdiags
	if cBase := cf.Consts["Base"]; cBase == nil || cBase.ValI64 != 40 || !cBase.Type.Equal(ir.TyI64) {
		t.Fatalf("expected inferred const Base: i64 = 40, got %+v", cBase)
	}
	if cTot := cf.Consts["Total"]; cTot == nil || cTot.ValI64 != 42 || !cTot.Type.Equal(ir.TyI64) {
		t.Fatalf("expected inferred const Total: i64 = 42, got %+v", cTot)
	}
	if gCnt := cf.Globals["Counter"]; gCnt == nil || !gCnt.InitNull {
		t.Fatalf("expected zero-init global Counter, got %+v", gCnt)
	}

	// Self-contained compile without external imports verifies full lowering + immutable `let ( ... )`.
	const pureSrc = `pkg grp_pure
const (
    Base = 40
    Bonus: i64 = 2
    Total = Base + Bonus
)
var (
    Counter: i64
    Flag: bool = true
)
struct Pair {
    a: i64,
    b: i64,
}
func add(x: i64, y: i64) -> i64 { return x + y }
func Run() -> i64 {
    let (
        first = add(
            1,
            2
        )
        p: Pair = Pair.{ a: first, b: Total }
        pick = if Flag {
            p.a + p.b
        } else {
            0
        }
    )
    var (
        acc: i64
        buf: [4]u8
    )
    var ( single: i64 = 7 )
    acc = pick + Counter + single + (buf.len as i64)
    return acc
}
`
	if _, cd, ce := frontend.Compile("grp_pure.kd", []byte(pureSrc)); ce != nil || len(cd) > 0 {
		t.Fatalf("Compile(grp_pure) failed: err=%v diags=%+v", ce, cd)
	}

	badMut := strings.Replace(pureSrc, "acc = pick", "first = pick", 1)
	if _, cd, ce := frontend.Compile("grp_mut_bad.kd", []byte(badMut)); ce == nil || !hasDiagCode(cd, "KD3005") {
		t.Fatalf("expected KD3005 assigning to grouped `let` binding, got err=%v diags=%+v", ce, cd)
	}

	// Verify check/ indexes all grouped imports/consts/globals/lets/vars with zero diagnostics.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "grp_pure.kd"), []byte(pureSrc), 0o600); err != nil {
		t.Fatalf("write tmp: %v", err)
	}
	idx, res, err := check.CheckPath(dir)
	if err != nil {
		t.Fatalf("check.CheckPath: %v", err)
	}
	defer idx.Layer.Close()
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 check diagnostics, got %+v", res.Diagnostics)
	}
	for _, sym := range []string{"grp_pure.Base", "grp_pure.Bonus", "grp_pure.Total", "grp_pure.Counter", "grp_pure.Flag", "grp_pure.Run"} {
		if idx.Symbols[sym] == nil {
			t.Fatalf("missing indexed grouped symbol %s", sym)
		}
	}
}
