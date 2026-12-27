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
pkg cells::zygote

import std::wire
import sys::plan9::{self, Fid, OpenMode}
import "native/net" as net

pub const MAGIC: u32 = 0x4d585347;
var active_count: u32 = 0;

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

extern "c" fn puts(s: str) -> i32 uses /fs/stdout:wo;

@target(c23, gopkg, wasm32, js)
@assert_fact(allocates == none)
pub fn process(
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
    let mut sum: f32 = 0.0f32;
    let tag_bytes = b"CELLBIN\x01";

    arena frame(64KiB) {
        let hdr = GsxmHeader.{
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
        let val = (hdr.magic as u64) + (sz as u64) + (off as u64);

        for i in 0..8 {
            out[i] = sum + 1.0f32;
        }

        let mut k: u32 = 0;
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
            defer plan9::clunk(got);
        }

        let res = match PatchKind::SetText {
            PatchKind::SetText | PatchKind::SetAttr => 1,
            PatchKind::Remove => {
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

func TestGrammarParsesPhase15LeapfrogSyntax(t *testing.T) {
	const src = `
pkg leapfrog::demo

pub trait Eq {
    fn eq(self: &Self, other: &Self) -> bool;
}

pub trait Display: Eq {
    fn show(self: &Self) -> str {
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
    fn eq(self: &Conn, other: &Conn) -> bool {
        return true;
    }
}

impl Conn {
    @no_drop_alloc
    fn drop(self: &mut Conn) {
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
pub fn sort<T: Ord + Eq>(xs: []mut T) -> i64 ! (IoErr | ParseErr) {
    return 0;
}

pub fn validate_view(f: &Flags, buf: []u8) -> &Flags ! WireErr uses /unsafe/raw:ro {
    return f;
}

pub fn dot<const N: usize>(m: Mat<f32, 2, 3>) -> Mat<f32, 2, 3> {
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
		t.Fatalf("Phase 15 CST contains error/missing nodes:\n%s", root.SExpr(lang))
	}
}
