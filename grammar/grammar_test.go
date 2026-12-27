package grammar

import (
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

pub const MAGIC: u32 = 0x4d585347;
var active_count: u32 = 0;
var auto_inferred = 1;
var zero_buf: [64]u8;

/* Multi-line block comment */
pub cap ClockTree at "/clock" {
    file "mono": ro Duration,
    file "wall": ro u64,
    dir "buf": rw []u8,
}

@wire(size = 24, align = 4)
@derive(Eq, Debug, Wire)
pub struct GsxmHeader {
    pub magic: u32le = 0x4d585347,
    pub version: u16le = 1,
    pub opcode: u16le,
    pub request_id: u32le,
    pub payload_size: u32le,
    pub status: i32le,
    pub flags: u32le,
}

@repr(c)
pub struct VecBlock {
    pos: vec4f,
    xf: mat4f,
    buf: [4]u32,
}

@repr(u8)
@derive(Eq, Debug)
pub enum PatchKind : u8 {
    SetText(0),
    SetAttr(1),
    Remove = 2,
    Custom(u32, str),
    Node { id: u32, flags: u8 },
}

extern "c" func puts(s: str) -> i32 uses /fs/stdout:wo;

@target(c23, gopkg, wasm32, js)
@assert_fact(allocates == none)
pub func process(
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

pub trait Eq {
    func eq(self: &Self, other: &Self) -> bool;
}

pub trait Display: Eq {
    func show(self: &Self) -> str {
        return "item";
    }
}

pub linear struct Conn {
    fd: Fid,
}

pub linear enum Handle {
    Open(Fid),
    Closed,
}

@wire(size = 2, align = 1)
@bitorder(lsb)
pub struct Flags {
    @bits(4)
    pub version: u8,
    @bits(4)
    pub kind: u8,
    @bits(8)
    pub tag: u8,
}

pub struct Mat<T, const R: usize, const C: usize> {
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
pub struct Packet {
    seq: u64,
}

@unit(m/s)
pub const MAX_SPEED: f64 = 30.0;

@unit("kg*m/s^2")
pub const MAX_FORCE: f64 = 100.0;

@no_panic
@prove_elided
@atomic_step
@budget(steps = 1000, stack = 4KiB, alloc = 0B)
pub func sort<T: Ord + Eq>(xs: []mut T) -> i64 ! (IoErr | ParseErr) {
    return 0;
}

pub func validate_view(f: &Flags, buf: []u8) -> &Flags ! WireErr uses /unsafe/raw:ro {
    return f;
}

pub func dot<const N: usize>(m: Mat<f32, 2, 3>) -> Mat<f32, 2, 3> {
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
pub struct Particle {
    pub x: f32,
    pub y: f32,
}

pub enum Tag : u32 {
    Fn = 1,
    Ok,
    Pending,
}

func accept(t: Tag) -> Tag {
    return t;
}

pub func run(items: []u8, opt: ?u32, cond: bool, other: bool) -> u32 {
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

pub struct Task {
    status: Status
    cost: u32
    label: str = "init"
    retries: u32
}

pub enum Status {
    Pending
    Running(u32)
    Failed = 9
    Done { code: u32 }
}

pub trait Runner {
    func step(self: &mut Self) !;
}

pub func main() ! uses /fs:ro {
    return;
}

pub func run_all() ! {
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
			src:  "pkg app.demo\npub fn main() { return; }\n",
		},
		{
			name: "extern_fn_keyword_rejected",
			src:  "pkg app.demo\nextern \"c\" fn puts(s: str) -> i32;\n",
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
			src:  "pkg bad.demo\npub func main() -> i32 ! { return 0; }\n",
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

pub enum Shape {
    Circle { radius: f32 }
    Rect(f32, f32)
    Point
}

pub enum Option<T> {
    Some(T)
    None
}

pub func area(s: Shape, opt: Option<i32>) -> f32 {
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
pub struct Body {
    pub x: f32
    pub y: f32
}

var bodies: [1024]Body;
var seed = 42;

pub func init(fallback: ?f32) -> Body {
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
