package frontend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

func TestPhase15EndToEndHookupZeroAllocC23(t *testing.T) {
	const src = `
pkg phase15_hookup

pub trait Scorable {
    func score(self: &Self) -> i64;
}

pub trait Tag {
    func tag_id(self: &Self) -> i64;
}

impl<T> Tag for T {
    func tag_id(self: &T) -> i64 {
        return 1;
    }
}

pub struct Metric {
    pub v: i64,
}

impl Scorable for Metric {
    func score(self: &Metric) -> i64 {
        return self.v + 2;
    }
}

@specialize
impl Tag for Metric {
    func tag_id(self: &Metric) -> i64 {
        return 77;
    }
}

pub linear struct Guard {
    pub id: i64,
}

func (self: &mut Guard) drop() {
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

func leaf_err() -> i64 ! ErrA {
    return 5;
}

func widened_err() -> i64 ! (ErrA | ErrB) {
    let x = leaf_err()?;
    return x;
}

pub func eval_score<T: Scorable>(x: &T) -> i64 {
    return x.score();
}

pub func eval_tag<T: Tag>(x: &T) -> i64 {
    return x.tag_id();
}

pub func mat_elems<const R: usize, const C: usize>() -> usize {
    return R * C;
}

@step(hz = 60, rollback = 8)
pub func tick(state: i64) -> i64 {
    return state + 1;
}

pub func main() -> i32 {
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

func TestScalarDerefStoreMutAndImmutableReject(t *testing.T) {
	const src = `
pkg deref_store_demo

pub func bump_i64(p: &mut i64) {
    *p = *p + 10i64;
}

pub func add_u32(p: &mut u32, delta: u32) {
    *p += delta;
}

pub func set_usize(p: &mut usize, v: usize) {
    *p = v;
}

pub func run_all() -> i64 {
    var a: i64 = 5i64;
    var b: u32 = 7u32;
    var c: usize = 0usize;
    bump_i64(&mut a);
    add_u32(&mut b, 3u32);
    set_usize(&mut c, 17usize);
    return a + (b as i64) + (c as i64);
}

pub func main() -> i32 {
    let total: i64 = run_all();
    if total == 42 {
        println("DEREF_STORE_OK total={}", total);
        return 0;
    }
    return 1;
}
`
	// 1. Check + Lower produces ir.MemStore for *p = v and *p += delta.
	mod, diags, err := Compile("deref_store.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Compile failed: err=%v\n%s", err, RenderDiagnostics([]byte(src), diags))
	}
	for _, fnName := range []string{"bump_i64", "add_u32", "set_usize"} {
		fn := mod.FuncByName(fnName)
		if fn == nil || len(fn.Body) == 0 {
			t.Fatalf("missing lowered body for %s", fnName)
		}
		if _, isStore := fn.Body[0].(*ir.MemStore); !isStore {
			t.Fatalf("expected %s body[0] to be *ir.MemStore, got %T", fnName, fn.Body[0])
		}
	}

	// 2. Live C23 execution (ftlc -O3 --facts, zero_alloc=true).
	if ftlcPath, ferr := c23.FindFTLC(); ferr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		emitOpts := c23.DefaultOptions()
		rr, rerr := c23.Run(ctx, mod, c23.BuildOptions{
			FTLCPath:    ftlcPath,
			OutputPath:  filepath.Join(t.TempDir(), "deref_store"),
			EmitOptions: &emitOpts,
		})
		if rerr != nil {
			t.Fatalf("c23.Run failed: %v", rerr)
		}
		if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "DEREF_STORE_OK total=42" {
			t.Fatalf("unexpected C23 output: exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if rr.Build.Receipt != nil {
			for _, f := range rr.Build.Receipt.Functions {
				if f.Effects.Allocates != nil {
					t.Fatalf("expected zero-alloc fn %s, got allocates=%+v", f.Name, f.Effects.Allocates)
				}
			}
		}
		t.Logf("deref store C23 ELF: %dB zero_alloc=true stdout=%q", rr.Build.BinarySize, strings.TrimSpace(rr.Stdout))
	}

	// 3. Live WASM32 execution via Node (0 imports) proving lowered *ir.MemStore works on
	// linear-memory &mut T parameters (note: taking &mut of a scalar local in wasm32 requires
	// stack-slot spilling in emit/wasm32/codegen.go:1355, outside frontend/).
	wmod, wdiags, werr := CompileForTarget("deref_store.kd", []byte(src), ir.TargetWasm32, "bump_i64", "add_u32", "set_usize")
	if werr != nil || len(wdiags) > 0 {
		t.Fatalf("CompileForTarget(wasm32) failed: err=%v\n%s", werr, RenderDiagnostics([]byte(src), wdiags))
	}
	wres, werr := wasm32.Emit(wmod)
	if werr != nil {
		t.Fatalf("wasm32.Emit failed: %v", werr)
	}
	if nodeBin, nerr := exec.LookPath("node"); nerr == nil {
		tmp := t.TempDir()
		pw := filepath.Join(tmp, "deref.wasm")
		pj := filepath.Join(tmp, "run.js")
		if err := os.WriteFile(pw, wres, 0o644); err != nil {
			t.Fatalf("write wasm: %v", err)
		}
		js := `const fs = require("fs");
const exp = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
const dv = new DataView(exp.memory.buffer);
dv.setBigInt64(1024, 5n, true);
dv.setUint32(1032, 7, true);
dv.setUint32(1036, 0, true);
exp.bump_i64(1024);
exp.add_u32(1032, 3);
exp.set_usize(1036, 17);
const a = Number(dv.getBigInt64(1024, true));
const b = dv.getUint32(1032, true);
const c = dv.getUint32(1036, true);
if (a !== 15 || b !== 10 || c !== 17 || a + b + c !== 42) {
  throw new Error("unexpected values: " + a + "," + b + "," + c);
}
console.log("DEREF_WASM_OK=" + (a + b + c));`
		if err := os.WriteFile(pj, []byte(js), 0o644); err != nil {
			t.Fatalf("write js: %v", err)
		}
		out, oerr := exec.Command(nodeBin, pj, pw).CombinedOutput()
		if oerr != nil || !strings.Contains(string(out), "DEREF_WASM_OK=42") {
			t.Fatalf("Node wasm32 failed: %v\n%s", oerr, string(out))
		}
		t.Logf("deref store WASM32 OK (%d B, stdout=%q)", len(wres), strings.TrimSpace(string(out)))
	}

	// 4. Negative check: immutable &i64 and *i64 reject dereference assignment with KD3005.
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"imm_ref", "pkg bad_ref\npub func f(ro_ptr: &i64) { *ro_ptr = 1i64; }\n"},
		{"imm_ptr", "pkg bad_ptr\npub func f(ro_ptr: *i64) { *ro_ptr = 1i64; }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, bdiags, berr := Compile(tc.name+".kd", []byte(tc.src))
			if berr == nil || !hasDiagCode(bdiags, "KD3005") {
				t.Fatalf("expected KD3005 for %s, got err=%v diags=%+v", tc.name, berr, bdiags)
			}
		})
	}
}
