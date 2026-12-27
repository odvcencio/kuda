package frontend

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
)

func TestGenericsMonomorphizationAndC23Execution(t *testing.T) {
	const src = `
pkg gen_demo

@derive(Eq, Debug)
pub struct Box<T> {
    pub value: T,
}

@derive(Eq)
pub struct Pair<A, B> {
    pub first: A,
    pub second: B,
}

pub enum Either<L, R> {
    Left(L),
    Right(R),
}

type I64Box = Box<i64>;

pub func pick_max<T>(a: T, b: T) -> T {
    if a > b {
        return a;
    }
    return b;
}

pub func pick_max_plus<T>(a: T, b: T) -> T {
    return pick_max(a, b);
}

pub func unbox<T>(b: Box<T>) -> T {
    return b.value;
}

pub func wrap_pair<A, B>(a: A, b: B) -> Pair<B, A> {
    return Pair.{ first: b, second: a };
}

pub func main() -> i32 {
    let m_i: i64 = pick_max(12i64, 42i64);
    let m_i2: i64 = pick_max_plus(7i64, 19i64);
    let m_f: f64 = pick_max(1.5f64, 3.25f64);

    let b1: Box<i64> = Box.{ value: 100i64 };
    let b2: I64Box = Box.{ value: 100i64 };
    let uv: i64 = unbox(b1);

    let p: Pair<bool, i64> = wrap_pair(55i64, true);
    let eq_ok: bool = Box__i64_eq(b1, b2);

    let e: Either<i64, bool> = Either.Left(11i64);
    var ev: i64 = 0i64;
    match e {
        Either.Left(x) => {
            ev = 11i64;
        },
        Either.Right(flag) => {
            ev = 0i64;
        },
    }

    if m_i == 42 && m_i2 == 19 && m_f > 3.0f64 && uv == 100 && p.first && p.second == 55 && eq_ok && ev == 11 {
        println("GENERICS_C23_OK");
        return 0;
    }
    return 1;
}
`
	mod, diags, err := Compile("gen_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed:\n%s\nerr=%v", RenderDiagnostics([]byte(src), diags), err)
	}

	// Verify concrete mangled types and functions exist in ir.Module.
	for _, wantStruct := range []string{"Box__i64", "Pair__bool__i64"} {
		if mod.StructByName(wantStruct) == nil {
			t.Fatalf("missing monomorphized struct %s (have: %v)", wantStruct, structNames(mod))
		}
	}
	if mod.EnumByName("Either__i64__bool") == nil {
		t.Fatalf("missing monomorphized enum Either__i64__bool")
	}
	for _, wantFn := range []string{"pick_max__i64", "pick_max__f64", "pick_max_plus__i64", "unbox__i64", "wrap_pair__i64__bool", "Box__i64_eq"} {
		if mod.FuncByName(wantFn) == nil {
			t.Fatalf("missing monomorphized/derived fn %s (have: %v)", wantFn, funcNames(mod))
		}
	}

	// Execute end-to-end through emit/c23 + ftlc -O3 if available.
	ftlcPath, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, err := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "gen_demo"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if runRes.ExitCode != 0 || !strings.Contains(runRes.Stdout, "GENERICS_C23_OK") {
		t.Fatalf("unexpected run result: exit=%d stdout=%q stderr=%q", runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
	t.Logf("generics C23 ELF: %dB compile=%v run=%v stdout=%q",
		runRes.Build.BinarySize, runRes.Build.CompileTime, runRes.Duration, strings.TrimSpace(runRes.Stdout))
}

func TestGenericsErrorDiagnostics(t *testing.T) {
	// 1. Conflicting inferred types for T (KD2502).
	conflict := `
pkg gen_err
pub func same<T>(a: T, b: T) -> T { return a; }
pub func f(x: i64, y: bool) -> i64 { return same(x, y); }
`
	_, diags, err := Compile("conflict.kd", []byte(conflict))
	if err == nil || !hasDiagCode(diags, "KD2502") {
		t.Fatalf("expected KD2502 conflict diagnostic, got err=%v diags=%+v", err, diags)
	}

	// 2. Arity mismatch (KD2501).
	arity := `
pkg gen_arity
pub struct Box<T> { pub val: T, }
pub func f(b: Box<i64, bool>) -> i64 { return 0; }
`
	_, diags, err = Compile("arity.kd", []byte(arity))
	if err == nil || !hasDiagCode(diags, "KD2501") {
		t.Fatalf("expected KD2501 arity mismatch, got err=%v diags=%+v", err, diags)
	}

	// 3. Rule 2 still rejects second-class borrowed ref inside instantiated Box<&u32> (KD3001).
	borrowInBox := `
pkg gen_borrow
pub struct Box<T> { pub val: T, }
pub func f(b: Box<&u32>) -> u32 { return 0; }
`
	_, diags, err = Compile("borrow.kd", []byte(borrowInBox))
	if err == nil || !hasDiagCode(diags, "KD3001") {
		t.Fatalf("expected KD3001 for Box<&u32>, got err=%v diags=%+v", err, diags)
	}

	// 4. Exhaustive match check works on instantiated generic enum (KD2301).
	nonExh := `
pkg gen_match
pub enum Either<L, R> { Left(L), Right(R), }
pub func f(e: Either<i64, bool>) -> i64 {
    return match e {
        Either.Left(x) => 1,
    };
}
`
	_, diags, err = Compile("nonexh.kd", []byte(nonExh))
	if err == nil || !hasDiagCode(diags, "KD2301") {
		t.Fatalf("expected KD2301 non-exhaustive match on Either<i64, bool>, got err=%v diags=%+v", err, diags)
	}
}

func TestDeriveEqWireDebugJsonRealCodegenAndC23Run(t *testing.T) {
	const src = `
pkg derive_demo

@wire(size = 16, align = 4)
@derive(Eq, Wire, Debug, Json)
pub struct Packet {
    pub id: u32le,
    pub temp: i32le,
    pub ok: bool,
    pub pad: [7]u8,
}

@repr(u8)
@derive(Eq, Debug, Json)
pub enum Status : u8 {
    Idle(0),
    Active(1),
    Failed(2),
}

pub func main() -> i32 {
    let p1: Packet = Packet.{ id: 42, temp: -7, ok: true, pad: [0, 0, 0, 0, 0, 0, 0] };
    let p2: Packet = Packet.{ id: 42, temp: -7, ok: true, pad: [0, 0, 0, 0, 0, 0, 0] };
    let p3: Packet = Packet.{ id: 99, temp: 12, ok: false, pad: [0, 0, 0, 0, 0, 0, 0] };

    if !Packet_eq(p1, p2) || Packet_eq(p1, p3) {
        return 1;
    }
    if Packet_wire_size() != 16 || Packet_wire_align() != 4 {
        return 2;
    }
    if Packet_debug_fields() != 4 {
        return 3;
    }
    if !Status_eq(Status.Active, Status.Active) || Status_eq(Status.Idle, Status.Failed) {
        return 4;
    }
    if Status_debug_fields() != 3 {
        return 5;
    }

    println(Packet_debug());
    println(Status_debug(Status.Active));
    println(Packet_json_schema());

    arena out_arena(256B) {
        let jbuf: []mut u8 = out_arena.alloc_zeroed(128);
        let n: usize = Packet_to_json(p1, jbuf);
        let s: []u8 = jbuf[0..n];
        println(s);

        let ebuf: []mut u8 = out_arena.alloc_zeroed(32);
        let en: usize = Status_to_json(Status.Active, ebuf);
        let es: []u8 = ebuf[0..en];
        println(es);
    }
    return 0;
}
`
	mod, diags, err := Compile("derive_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed:\n%s\nerr=%v", RenderDiagnostics([]byte(src), diags), err)
	}

	// Verify Explain matches synthesized @derive API.
	exp, err := Explain("derive_demo.kd", []byte(src), 0)
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	for _, want := range []string{"Packet_eq", "Packet_wire_size", "Packet_debug", "Packet_to_json", "Status_eq", "Status_debug", "Status_to_json"} {
		if !strings.Contains(exp, want) {
			t.Fatalf("Explain missing %q:\n%s", want, exp)
		}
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
		OutputPath:  filepath.Join(t.TempDir(), "gen_demo"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if runRes.ExitCode != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
	for _, want := range []string{
		"Packet { id: u32le, temp: i32le, ok: bool, pad: [7]u8 }",
		"Status::Active",
		`"id":42,"temp":-7,"ok":true`,
		`"Active"`,
	} {
		if !strings.Contains(runRes.Stdout, want) {
			t.Fatalf("stdout missing %q:\n%s", want, runRes.Stdout)
		}
	}
	// Verify zero heap allocations across all synthesized @derive functions in ftlc --facts!
	if runRes.Build.Receipt != nil {
		for _, fnRec := range runRes.Build.Receipt.Functions {
			if fnRec.Effects.Allocates != nil {
				t.Fatalf("function %s unexpectedly allocates: %+v", fnRec.Name, fnRec.Effects.Allocates)
			}
		}
	}
	t.Logf("derive C23 ELF: %dB compile=%v stdout:\n%s",
		runRes.Build.BinarySize, runRes.Build.CompileTime, strings.TrimSpace(runRes.Stdout))
}

func structNames(mod *ir.Module) []string {
	out := make([]string, len(mod.Structs))
	for i, s := range mod.Structs {
		out[i] = s.Name
	}
	return out
}

func funcNames(mod *ir.Module) []string {
	out := make([]string, len(mod.Funcs))
	for i, f := range mod.Funcs {
		out[i] = f.Name
	}
	return out
}
