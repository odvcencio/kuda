package frontend

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestPhase15EndToEndHookupZeroAllocC23(t *testing.T) {
	const src = `
pkg phase15_hookup

pub trait Scorable {
    fn score(self: &Self) -> i64;
}

pub trait Tag {
    fn tag_id(self: &Self) -> i64;
}

impl<T> Tag for T {
    fn tag_id(self: &T) -> i64 {
        return 1;
    }
}

pub struct Metric {
    pub v: i64,
}

impl Scorable for Metric {
    fn score(self: &Metric) -> i64 {
        return self.v + 2;
    }
}

@specialize
impl Tag for Metric {
    fn tag_id(self: &Metric) -> i64 {
        return 77;
    }
}

pub linear struct Guard {
    pub id: i64,
}

fn (self: &mut Guard) drop() {
    println("DROP {}", self.id);
    self.id = 0;
}

@wire(size = 4, align = 1)
@bitorder(lsb)
pub struct PktHdr {
    @bits(4)
    pub ver: u8,
    @bits(4)
    pub kind: u8,
    @bits(8)
    pub flags: u8,
    @bits(16)
    pub payload_len: u16,
}

@unit(m)
pub const DIST: f64 = 100.0;

@unit(s)
pub const TIME: f64 = 10.0;

@unit(m/s)
pub const VEL: f64 = DIST / TIME;

pub enum ErrA { Fail }
pub enum ErrB { Bad }

fn leaf_err() -> i64 ! ErrA {
    return 5;
}

fn widened_err() -> i64 ! (ErrA | ErrB) {
    let x = leaf_err()?;
    return x;
}

pub fn eval_score<T: Scorable>(x: &T) -> i64 {
    return x.score();
}

pub fn eval_tag<T: Tag>(x: &T) -> i64 {
    return x.tag_id();
}

pub fn mat_elems<const R: usize, const C: usize>() -> usize {
    return R * C;
}

@step(hz = 60, rollback = 8)
pub fn tick(state: i64) -> i64 {
    return state + 1;
}

pub fn main() -> i32 {
    let m = Metric.{ v: 40i64 };
    let s = eval_score(&m);
    let tg = eval_tag(&m);
    let g1 = Guard.{ id: 1i64 };
    let g2 = Guard.{ id: 2i64 };
    let gsum = g1.id + g2.id;
    let buf: [4]u8 = [0x21, 0x05, 0x10, 0x00];
    let v_ok = PktHdr__validate_view(buf[0..4]);
    let t_next = tick(41i64);
    if s == 42 && tg == 77 && gsum == 3 && v_ok == 0 && t_next == 42 {
        println("PHASE15_HOOKUP_OK");
        return 0;
    }
    return 1;
}
`
	file, pdiags, err := Parse("phase15_hookup.kd", []byte(src))
	if err != nil || len(pdiags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, pdiags)
	}
	cf, cdiags := Check(file)
	if len(cdiags) > 0 {
		t.Fatalf("Check failed:\n%s", RenderDiagnostics([]byte(src), cdiags))
	}
	mod, err := Lower(cf)
	if err != nil {
		t.Fatalf("Lower failed: %v", err)
	}

	// Verify @step attr preserved on lowered IR function.
	tickFn := mod.FuncByName("tick")
	if tickFn == nil {
		t.Fatalf("missing tick function in lowered IR")
	}
	hasStep := false
	for _, a := range tickFn.Attrs {
		if strings.HasPrefix(a, "step(") {
			hasStep = true
		}
	}
	if !hasStep {
		t.Fatalf("expected @step(...) attr preserved on tick, got %v", tickFn.Attrs)
	}

	// Verify synthesized validate_view validator exists and wire bit offsets were applied.
	if mod.FuncByName("PktHdr__validate_view") == nil {
		t.Fatalf("missing PktHdr__validate_view in lowered IR (funcs=%v)", funcNames(mod))
	}
	if hdr := mod.StructByName("PktHdr"); hdr == nil || hdr.Fields[1].BitOffset != 4 || hdr.Fields[1].BitWidth != 4 {
		t.Fatalf("expected wire bitfield metadata applied on PktHdr, got %+v", hdr)
	}

	ftlcPath, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, err := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "phase15_hookup"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	want := "PHASE15_HOOKUP_OK\nDROP 2\nDROP 1\n"
	if runRes.ExitCode != 0 || runRes.Stdout != want {
		t.Fatalf("unexpected run: exit=%d stdout=%q stderr=%q (want %q)", runRes.ExitCode, runRes.Stdout, runRes.Stderr, want)
	}
	zeroAlloc := true
	if runRes.Build.Receipt != nil && runRes.Build.Receipt.Functions != nil {
		for _, f := range runRes.Build.Receipt.Functions {
			if f.Effects.Allocates != nil {
				zeroAlloc = false
				t.Fatalf("expected zero-alloc fn %s, got allocates=%+v", f.Name, f.Effects.Allocates)
			}
		}
	}
	t.Logf("phase15 hookup C23 ELF: %dB compile=%v run=%v zero_alloc=%v stdout=%q",
		runRes.Build.BinarySize, runRes.Build.CompileTime, runRes.Duration, zeroAlloc, strings.TrimSpace(runRes.Stdout))
}

func TestSuggestFixAgentCodes(t *testing.T) {
	codes := []string{
		"KD2801", "KD2802",
		"KD3101", "KD3102", "KD3103", "KD3104", "KD3105", "KD3106",
		"KD3201", "KD3202", "KD3203", "KD3204",
		"KD4201",
		"KD4301", "KD4302", "KD4303", "KD4304", "KD4305", "KD4306",
		"KD7001", "KD7002", "KD7003", "KD7004",
		"KD8001", "KD8002", "KD8003", "KD8004", "KD8005", "KD8006",
	}
	for _, code := range codes {
		fix := SuggestFix(strings.ToLower(code), "let x = foo();")
		if fix == nil || fix.Code != code || fix.Title == "" || fix.Hint == "" || fix.PatchPreview == "" {
			t.Fatalf("SuggestFix(%s) returned invalid fix: %+v", code, fix)
		}
	}
	if fix := SuggestFix("KD9999", ""); fix != nil {
		t.Fatalf("expected nil AutoFix for unknown code, got %+v", fix)
	}
}
