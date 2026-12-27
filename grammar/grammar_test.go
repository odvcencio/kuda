package grammar

import (
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	gg "github.com/odvcencio/gotreesitter/grammargen"
	"github.com/odvcencio/gotreesitter/taproot/walk"
)

func TestGrammarIsGLRZeroAndBlobValid(t *testing.T) {
	g := Grammar()
	if warnings := gg.Validate(g); len(warnings) > 0 {
		t.Fatalf("grammar validation warnings: %v", warnings)
	}

	lang, err := Language()
	if err != nil {
		t.Fatalf("Language() failed: %v", err)
	}
	if len(Blob()) == 0 {
		t.Fatalf("Blob() is empty")
	}
	if lang.ExternalTokenCount != 0 {
		t.Fatalf("expected 0 external tokens, got %d", lang.ExternalTokenCount)
	}

	glrConflicts := 0
	for _, entry := range lang.ParseActions {
		if len(entry.Actions) > 1 {
			glrConflicts++
		}
	}
	if glrConflicts != 0 {
		t.Fatalf("grammar is not GLR=0: found %d multi-action entries", glrConflicts)
	}

	// Verify queries compile against the embedded Language.
	if _, err := gts.NewQuery(HighlightQuery(), lang); err != nil {
		t.Fatalf("HighlightQuery compile error: %v", err)
	}
	if _, err := gts.NewQuery(TagsQuery(), lang); err != nil {
		t.Fatalf("TagsQuery compile error: %v", err)
	}
}

func TestGrammarParsesFullKudaShowcase(t *testing.T) {
	const src = `
// Kuda end-to-end syntax coverage
pkg cells.zygote

import std.wire
import sys.plan9.{self, Fid, OpenMode}
import "native/net" as net

const MAGIC: u32 = 0x4d585347;
var active_count: u32 = 0;
var auto_inferred = 1;
var zero_buf: [64]u8;

/* Multi-line block comment */
cap ClockTree at "/clock" {
    file "mono": ro Duration,
    file "wall": ro u64,
    dir "buf": rw []u8,
}

@wire(size = 24, align = 4)
@derive(Eq, Debug, Wire)
struct GsxmHeader {
    magic: u32le = 0x4d585347,
    version: u16le = 1,
    opcode: u16le,
    request_id: u32le,
    payload_size: u32le,
    status: i32le,
    flags: u32le,
}

@repr(c)
struct VecBlock {
    pos: vec4f,
    xf: mat4f,
    buf: [4]u32,
}

@repr(u8)
@derive(Eq, Debug)
enum PatchKind : u8 {
    SetText(0),
    SetAttr(1),
    Remove = 2,
    Custom(u32, str),
    Node { id: u32, flags: u8 },
}

extern "c" func puts(s: str) -> i32 uses /fs/stdout:wo;

@target(c23, gopkg, wasm32, js)
@assert_fact(allocates == none)
func process(
    data: []u8,
    mut out: []mut f32,
    budget: Duration,
    limit: Bytes,
) -> !usize
    uses /fs/journal:rw, /clock:ro
{
    let timeout: Duration = 10ms;
    let scratch_sz: Bytes = 64KiB;
    let cost: Money = $2.50;
    let zero_hdr: GsxmHeader;
    var sum: f32 = 0.0f32;
    let tag_bytes = b"CELLBIN\x01";

    arena frame(64KiB) {
        let hdr = cells.GsxmHeader.{
            magic: 0x4d585347,
            version: 1,
            opcode: 3,
            request_id: 1,
            payload_size: 0,
            status: 0,
            flags: 1,
        };
        let sz = @sizeof(GsxmHeader);
        let off = @offsetof(GsxmHeader, opcode);
        let sub = data[0..8];
        let val = (hdr.magic as u64) + (sz as u64) + (off as u64) + (zero_hdr.version as u64);

        for i in 0..8 {
            out[i] = sum + 1.0f32;
        }

        var k: u32 = 0;
        while k < 4 {
            k += 1;
        }

        let ch = chan<u32>(4);
        ch <- 42;
        let got = <-ch;

        par {
            {
                let a = got + 1;
            }
            {
                let b = got + 2;
            }
        }

        alt {
            v := <-ch => {
                let x = v;
            }
            ch <- 7 => {
                let y = 7;
            }
            _ => {
                let z = 0;
            }
        }

        rfork(1) {
            bind("/cell/base", "/", 1);
            mount(ch, "/cap/net", 2);
            defer plan9.clunk(got);
        }

        let res = match PatchKind.SetText {
            PatchKind.SetText | PatchKind.SetAttr => 1,
            .Custom(id, _) => id,
            .Node { id, flags } => id + (flags as u32),
            .Remove => {
                2
            },
            _ => 0,
        };

        if res == 1 {
            return val as usize;
        } else {
            fail 1;
        }
    }
}

verify "merkle_invariants"(seed: u64) {
    let x = seed + 1;
}

test "unit_arithmetic" {
    let d = 10ms + 50us;
    let b = 64KiB + 4KiB;
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatalf("expected non-nil root and walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		lang, _ := Language()
		t.Fatalf("CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}
}

func TestGrammarParsesSystemsSyntax(t *testing.T) {
	const src = `
pkg systems.demo

trait Eq {
    func eq(self: &Self, other: &Self) -> bool;
}

trait Display: Eq {
    func show(self: &Self) -> str {
        return "item";
    }
}

linear struct Conn {
    fd: Fid,
}

linear enum Handle {
    Open(Fid),
    Closed,
}

@wire(size = 2, align = 1)
@bitorder(lsb)
struct Flags {
    @bits(4)
    version: u8,
    @bits(4)
    kind: u8,
    @bits(8)
    tag: u8,
}

struct Mat<T, const R: usize, const C: usize> {
    data: [R]T,
}

@specialize
impl Eq for Conn {
    func eq(self: &Conn, other: &Conn) -> bool {
        return true;
    }
}

impl Conn {
    @no_drop_alloc
    func drop(self: &mut Conn) {
        return;
    }
}

@shareable
struct Packet {
    seq: u64,
}

@unit(m/s)
const MAX_SPEED: f64 = 30.0;

@unit("kg*m/s^2")
const MAX_FORCE: f64 = 100.0;

@no_panic
@prove_elided
@atomic_step
@budget(steps = 1000, stack = 4KiB, alloc = 0B)
func sort<T: Ord + Eq>(xs: []mut T) -> i64 ! (IoErr | ParseErr) {
    return 0;
}

func validate_view(f: &Flags, buf: []u8) -> &Flags ! WireErr uses /unsafe/raw:ro {
    return f;
}

func dot<const N: usize>(m: Mat<f32, 2, 3>) -> Mat<f32, 2, 3> {
    return m;
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatalf("expected non-nil root and walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		lang, _ := Language()
		t.Fatalf("Systems CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}
}

func TestGrammarParsesWave20Ergonomics(t *testing.T) {
	const src = `
pkg ergonomics.demo

var nodes: [4096]u32;
var active: u32 = 0;

@soa
struct Particle {
    x: f32,
    y: f32,
}

enum Tag : u32 {
    Fn = 1,
    Ok,
    Pending,
}

func accept(t: Tag) -> Tag {
    return t;
}

func run(items: []u8, opt: ?u32, cond: bool, other: bool) -> u32 {
    let local_zero: [64]u8;
    var local_buf: [64]u8;
    var count = 0;
    let b: u32 = 7;
    let raw: []u8 = b"hello\x00world";
    let t: Tag = .Pending;
    let u: Tag = accept(.Ok);
    let f: f32 = 1.25f32;
    let v: u32 = opt ?? b ?? 0;
    let ok: bool = cond || other;
    let _x: u32 = local_buf[0] as u32;
    let _w: u32 = local_zero[0] as u32;
    let _y: u32 = raw[0] as u32;
    let _z: bool = (t == .Fn) && (u == .Ok) && ok && (f > 0.0f32);

    guard v > 0 else {
        return 0;
    }

    for i, item in items {
        count += (i as u32) + (item as u32);
    }
    for j in 0..4 {
        count += j as u32;
    }
    par for j in 0..4 {
        let _p: u32 = j as u32;
    }
    par for item in items {
        let _q: u32 = item as u32;
    }
    par for i, item in items {
        let _r: u32 = (i as u32) + (item as u32);
    }
    nodes[0] = count;
    return nodes[0] + active + v;
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatalf("expected non-nil root and walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		lang, _ := Language()
		t.Fatalf("Wave 20 CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}
}

func TestGrammarParsesWave20CSurfacePolish(t *testing.T) {
	const src = `
pkg app.cli.demo
import std.crypto
import std.crypto.sha256
import std.crypto.{crc32, fnv64a}
import std.io as io
import std.wire
import sys.plan9.{self, Fid}

struct Task {
    status: Status
    cost: u32
    label: str = "init"
    retries: u32
}

enum Status {
    Pending
    Running(u32)
    Failed = 9
    Done { code: u32 }
}

trait Runner {
    func step(self: &mut Self) !;
}

func main() ! uses /fs:ro {
    return;
}

func run_all() ! {
    return;
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatalf("expected non-nil root and walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		lang, _ := Language()
		t.Fatalf("Wave 20C CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}
}

func TestGrammarRejectsLegacySyntax(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "fn_keyword_rejected",
			src:  "pkg app.demo\nfn main() { return; }\n",
		},
		{
			name: "extern_fn_keyword_rejected",
			src:  "pkg app.demo\nextern \"c\" fn puts(s: str) -> i32;\n",
		},
		{
			name: "pub_func_rejected",
			src:  "pkg app.demo\npub func main() { return; }\n",
		},
		{
			name: "pub_struct_rejected",
			src:  "pkg app.demo\npub struct S { x: i32 }\n",
		},
		{
			name: "pub_field_rejected",
			src:  "pkg app.demo\nstruct S { pub x: i32 }\n",
		},
		{
			name: "pub_impl_method_rejected",
			src:  "pkg app.demo\nstruct S { x: i32 }\nimpl S { pub func f(self: &S) -> i32 { return self.x; } }\n",
		},
		{
			name: "double_colon_pkg_rejected",
			src:  "pkg foo::bar\n",
		},
		{
			name: "double_colon_import_rejected",
			src:  "pkg app.demo\nimport std::wire\n",
		},
		{
			name: "double_colon_expr_rejected",
			src:  "pkg app.demo\nfunc main() { let x = Status::Ready; }\n",
		},
		{
			name: "double_colon_pattern_rejected",
			src:  "pkg app.demo\nfunc main(s: Status) -> i32 { return match s { Status::Ready => 1, _ => 0, }; }\n",
		},
		{
			name: "let_mut_rejected",
			src:  "pkg app.demo\nfunc main() { let mut x: i32 = 0; }\n",
		},
		{
			name: "ret_type_and_fallible_bang_rejected",
			src:  "pkg bad.demo\nfunc main() -> i32 ! { return 0; }\n",
		},
		{
			name: "single_line_triple_quote_rejected",
			src:  "pkg bad.demo\nfunc main() { let s = \"\"\"hello\"\"\"; }\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(tc.src))
			if err == nil && root != nil && !root.HasError() && !root.HasErrorOrMissing() {
				lang, _ := Language()
				t.Fatalf("expected parse failure for %s, got clean CST:\n%s", tc.name, root.SExpr(lang))
			}
		})
	}
}

func TestGrammarParsesSwiftGoCorpus(t *testing.T) {
	corpus := []struct {
		name string
		src  string
	}{
		{
			name: "cli_script",
			src: `
pkg tools.hash
import std.crypto
import std.crypto.sha256
import std.crypto.{crc32, fnv64a}
import std.os as os
import std.fs

func main() ! uses /fs:ro, /io/stdout:wo {
    let path = os.argv(1);
    let data = fs.read_file(path)?;
    let sum = sha256.digest(data);
    let empty: [32]u8;
    var count = 0;
    guard data.len > 0 else {
        return;
    }
    for i, b in data {
        count += (b as i64) + (i as i64);
    }
    let _ = sum;
    let _ = empty;
    let _ = count;
    return;
}
`,
		},
		{
			name: "match_qualified_and_contextual",
			src: `
pkg app.shape

enum Shape {
    Circle { radius: f32 }
    Rect(f32, f32)
    Point
}

enum Option<T> {
    Some(T)
    None
}

func area(s: Shape, opt: Option<i32>) -> f32 {
    let bonus = match opt {
        Option.Some(v) => v,
        .None => 0,
    };
    return match s {
        Shape.Circle { radius } => radius * radius,
        .Rect(w, h) => w * h,
        Shape.Point | .Point => 0.0f32 + (bonus as f32),
    };
}
`,
		},
		{
			name: "soa_and_nested_struct_literal",
			src: `
pkg sim.world

@soa
struct Body {
    x: f32
    y: f32
}

var bodies: [1024]Body;
var seed = 42;

func init(fallback: ?f32) -> Body {
    let zero_body: Body;
    var local_bodies: [8]Body;
    let v = fallback ?? 1.0f32;
    let b = sim.Body.{
        x: v,
        y: zero_body.y,
    };
    local_bodies[0] = b;
    bodies[0] = local_bodies[0];
    return bodies[0];
}
`,
		},
	}

	for _, tc := range corpus {
		t.Run(tc.name, func(t *testing.T) {
			root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(tc.src))
			if err != nil {
				t.Fatalf("ParseFromBlob failed: %v", err)
			}
			if root == nil || w == nil {
				t.Fatalf("expected non-nil root and walker")
			}
			if root.HasError() || root.HasErrorOrMissing() {
				lang, _ := Language()
				t.Fatalf("%s CST contains error/missing nodes:\n%s", tc.name, root.SExpr(lang))
			}
		})
	}
}

func TestGrammarParsesWave23GroupedDeclsAndMultilineStrings(t *testing.T) {
	lang, err := Language()
	if err != nil {
		t.Fatalf("Language() failed: %v", err)
	}
	const src = `
pkg wave23.demo

import (
    std.crypto
    std.json as j
    std.text.{trim, split}
    "local/helper" as h
)

const (
    MAX_ITEMS: usize = 64;
    DEFAULT_PORT = 8080;
)

var (
    global_buf: [64]u8;
    global_count: i64 = 0;
    global_name = "kuda";
)

func Demo() -> str {
    let empty: str = "";
    let (
        a: i64 = 1;
        b = 2;
        zero_let: [8]u8;
    )
    var (
        c: i64;
        d: i64 = 4;
        e = "ok";
    )
    let doc = """
line with "hi" inside
and two quotes "" still open
and escaped \"\"\" quotes
""";
    let empty_ml = """
""";
    let _ = a + b + c + d;
    let _ = zero_let[0];
    let _ = empty;
    let _ = e;
    let _ = empty_ml;
    return doc;
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatalf("expected non-nil root and walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		t.Fatalf("Wave 23 CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}

	// Verify empty "" still lexes as string_literal and """\n...\n""" as multiline_string_literal.
	sexpr := root.SExpr(lang)
	hasStringLit := false
	hasMultilineLit := false
	var walkNodes func(n *gts.Node)
	walkNodes = func(n *gts.Node) {
		if n == nil {
			return
		}
		switch w.Type(n) {
		case "string_literal":
			if w.Text(n) == `""` {
				hasStringLit = true
			}
		case "multiline_string_literal":
			hasMultilineLit = true
		}
		for i := 0; i < n.ChildCount(); i++ {
			walkNodes(n.Child(i))
		}
	}
	walkNodes(root)
	if !hasStringLit {
		t.Fatalf("expected empty \"\" to lex as string_literal:\n%s", sexpr)
	}
	if !hasMultilineLit {
		t.Fatalf("expected triple-quoted string to lex as multiline_string_literal:\n%s", sexpr)
	}

	// Verify empty grouped declarations also parse cleanly.
	const emptyGroups = `
pkg wave23.empty
import ()
const ()
var ()
func F() {
    let ()
    var ()
}
`
	eroot, _, eerr := walk.ParseFromBlob(LanguageName, Blob(), []byte(emptyGroups))
	if eerr != nil || eroot == nil || eroot.HasError() || eroot.HasErrorOrMissing() {
		t.Fatalf("empty grouped decls failed: err=%v sexpr=%s", eerr, eroot.SExpr(lang))
	}
}

func TestTestingDeclarations(t *testing.T) {
	for _, src := range []string{
		`@fast unit "u" { before all {} after each {} @tag given "x" { when "y" { then "z" { expect x matches {ok: true,}; reject x matches Bad(); } } } }`,
		`integration "i" uses /fs { let x = 1; expect x == 1; } e2e "e" {}`,
		`table "t" [{x: 1,}, {x: 2},] |row| { expect row.x > 0; } table "empty" [] |r| {}`,
		`property "p" (x: i64) uses /fs { reject x != x; }`,
		`test "t" { expect true; } verify V { verify.invariant(true, "ok"); reject false; }`,
		`test T { let expect = 1; let reject = 2; expect = reject; reject = expect; }`,
		`unit "words" { let given = 1; given = when; after(); then(); }`,
		`func expect(reject: i64) { let unit = 1; let table = 2; let expect = 3; expect(reject); reject = expect; }`,
		`func f() { let given = when + then; let before = after + each + all; let matches = property + integration + e2e; }`,
	} {
		root, _, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
		if err != nil || root == nil || root.HasErrorOrMissing() {
			t.Errorf("rejected %s: %v", src, err)
		}
	}
	for _, src := range []string{
		`unit U {}`, `unit "u" { before {} }`, `unit "u" { given {} }`,
		`table "t" [{x:}] |r| {}`, `table "t" [] {}`, `property "p" {}`,
		`test T { expect x matches Bad; }`, `func f() { let x = {a: 1}; }`,
	} {
		root, _, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
		if err == nil && root != nil && !root.HasErrorOrMissing() {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestErrDefer(t *testing.T) {
	const src = "pkg app\nfunc main() ! { errdefer cleanup(); errdefer { cleanup(); } fail 1; }"
	root, _, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil || root == nil || root.HasErrorOrMissing() {
		t.Fatalf("errdefer parse failed: %v", err)
	}
	lang, _ := Language()
	if tree := root.SExpr(lang); strings.Count(tree, "(errdefer_stmt") != 2 {
		t.Fatal(tree)
	}
}

func TestGrammarParsesWave4AClosuresAndTuples(t *testing.T) {
	const src = `
pkg wave4a.demo

func next_pair() -> (i32, i32) {
    return (1, 2);
}

func check_err_union(p: (i32, bool)) -> (i32, f32) ! (IoErr | ParseErr) {
    let (n, flag) = p;
    let (_, b) = next_pair();
    let triple = (n, b, flag);
    let nested = (n, (b, 3.0f32));
    let bits = n | b;
    let logic = flag || (bits == 0);
    let (
        g1: i32 = 1;
        g2 = 2;
    )
    let f = |x| x + 1;
    let g = |x: i32, y: i32| {
        let z = x + y;
        z * 2
    };
    let _ = f(g1) + g(g1, g2);
    let _ = triple;
    let _ = nested;
    let _ = logic;
    return (n, 1.0f32);
}

func Total(xs: []i32, bias: i32) -> i32 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3).sum();
}

func scan_map(items: [](i32, i64)) -> i64 {
    var acc: i64 = 0;
    for (k, v) in items {
        acc += (k as i64) + v;
    }
    for i, item in items {
        let (_, v) = item;
        acc += (i as i64) + v;
    }
    return acc;
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil {
		t.Fatalf("expected non-nil root and walker")
	}
	if root.HasError() || root.HasErrorOrMissing() {
		lang, _ := Language()
		t.Fatalf("Wave 4A CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}

	for _, bad := range []string{
		"pkg bad\nfunc f() { let (a) = (1, 2); }\n",
		"pkg bad\nfunc f() { let g = || 1; }\n",
		"pkg bad\nfunc f(x: (i32)) {}\n",
	} {
		r, _, e := walk.ParseFromBlob(LanguageName, Blob(), []byte(bad))
		if e == nil && r != nil && !r.HasError() && !r.HasErrorOrMissing() {
			lang, _ := Language()
			t.Errorf("expected parse failure for %q, got:\n%s", bad, r.SExpr(lang))
		}
	}
}

func TestGrammarParsesWave4CCapabilityInterfaces(t *testing.T) {
	const src = `
pkg wave4c.demo

capability ReadSamples {
    read(dst: []mut u8) -> !usize;
    stat(dst: []mut u8) -> !usize
}

cap Samples at "/samples" {
    file "pcm": rw u8,
}

@entry("pcm")
impl ReadSamples for Samples {}

func read_from<C: ReadSamples>(src: &C, dst: []mut u8) -> !usize {
    return src.read(dst);
}
`
	root, w, err := walk.ParseFromBlob(LanguageName, Blob(), []byte(src))
	if err != nil {
		t.Fatalf("ParseFromBlob failed: %v", err)
	}
	if root == nil || w == nil || root.HasError() || root.HasErrorOrMissing() {
		lang, _ := Language()
		t.Fatalf("Wave 4C CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}
}
