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

func TestPhase14AConstArrayReceiverMethodsAndAltTimeout(t *testing.T) {
	src := `
pkg maturity_demo

const N: usize = 4;

pub struct Point {
    x: i64,
    y: i64,
}

pub struct Counter {
    val: i64,
}

pub struct Buf {
    items: [N]i64,
}

pub func (self: Point) manhattan() -> i64 {
    return self.x + self.y;
}

pub func (self: &Point) sum_with(bonus: i64) -> i64 {
    return self.x + self.y + bonus;
}

pub func (self: &mut Counter) inc(delta: i64) -> void {
    self.val = self.val + delta;
}

pub func (self: &Counter) get() -> i64 {
    return self.val;
}

pub func (self: &Buf) sum_items() -> i64 {
    var s: i64 = 0;
    for i in 0..N {
        s = s + self.items[i];
    }
    return s;
}

pub func test_timeout() -> i64 {
    let ch: chan<i64> = chan<i64>(2);
    var out: i64 = 0;
    alt {
        v := <-ch => {
            out = v;
        }
        timeout(15ms) => {
            out = 77;
        }
    }
    return out;
}

pub func main() -> i32 {
    let b: Buf = Buf.{ items: [1, 2, 3, 4] };
    let arr_sum: i64 = b.sum_items();
    let xs: [N]i64 = [1, 2, 3, 4];
    let x0: i64 = xs[0];

    let p: Point = Point.{ x: 3, y: 7 };
    let d1: i64 = p.manhattan();
    let d2: i64 = p.sum_with(5);

    var c: Counter = Counter.{ val: 10 };
    c.inc(5);
    c.inc(7);
    let cv: i64 = c.get();

    let tv: i64 = test_timeout();
    if arr_sum == 10 && x0 == 1 && d1 == 10 && d2 == 15 && cv == 22 && tv == 77 {
        println("MATURITY_OK");
        return 0;
    }
    return 1;
}
`
	mod, diags, err := Compile("maturity_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed:\n%s\nerr=%v", RenderDiagnostics([]byte(src), diags), err)
	}

	// Verify [N]i64 resolved to ArrayLen=4.
	bufDef := mod.StructByName("Buf")
	if bufDef == nil || bufDef.ByName["items"].Type.Kind != ir.TypeArray || bufDef.ByName["items"].Type.ArrayLen != 4 {
		t.Fatalf("expected Buf.items: [4]i64, got %+v", bufDef)
	}

	// Verify mangled receiver methods exist.
	for _, m := range []string{"Point__manhattan", "Point__sum_with", "Counter__inc", "Counter__get"} {
		if mod.FuncByName(m) == nil {
			t.Fatalf("expected synthesized receiver method %s in module", m)
		}
	}

	// Verify native alt timeout lowers to ir.AltArm{Channel: Call("timeout", [15ms])}.
	ttFn := mod.FuncByName("test_timeout")
	foundTimeout := false
	for _, st := range ttFn.Body {
		if ab, ok := st.(*ir.AltBlock); ok {
			for _, arm := range ab.Arms {
				if call, ok := arm.Channel.(*ir.Call); ok && call.FuncName == "timeout" && call.Ty.Kind == ir.TypeDuration {
					foundTimeout = true
				}
			}
		}
	}
	if !foundTimeout {
		t.Fatalf("expected AltArm with Channel=Call(\"timeout\", ...), got %+v", ttFn.Body)
	}

	// Verify canonical formatting is idempotent for all 3 new constructs.
	fmt1, err := Format([]byte(src))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	fmt2, err := Format(fmt1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if string(fmt1) != string(fmt2) {
		t.Fatalf("Format not idempotent:\n--- pass1 ---\n%s\n--- pass2 ---\n%s", fmt1, fmt2)
	}
	for _, want := range []string{"[N]i64", "func (self: &mut Counter) inc(delta: i64)", "timeout(15ms) =>"} {
		if !strings.Contains(string(fmt1), want) {
			t.Fatalf("formatted source missing %q:\n%s", want, fmt1)
		}
	}

	// Execute live via emit/c23 -> ftlc -O3 --facts.
	ftlcPath, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, err := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "maturity_demo"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if runRes.ExitCode != 0 || strings.TrimSpace(runRes.Stdout) != "MATURITY_OK" {
		t.Fatalf("unexpected run result: exit=%d stdout=%q stderr=%q", runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
	if runRes.Build.Receipt != nil {
		for _, f := range runRes.Build.Receipt.Functions {
			if f.Effects.Allocates != nil {
				t.Fatalf("expected zero-alloc function %s, got allocates=%+v", f.Name, f.Effects.Allocates)
			}
		}
	}
	t.Logf("maturity C23 ELF: %dB compile=%v run=%v zero_alloc=true stdout=%q",
		runRes.Build.BinarySize, runRes.Build.CompileTime, runRes.Duration, strings.TrimSpace(runRes.Stdout))
}

func TestPhase14ANegativeConstArrayAndMutReceiver(t *testing.T) {
	badArr := `
pkg bad_arr
pub func f(x: [MISSING]u8) -> u8 { return x[0]; }
`
	_, diags, err := Compile("bad_arr.kd", []byte(badArr))
	if err == nil || !hasDiagCode(diags, "KD2015") {
		t.Fatalf("expected KD2015 on unknown [CONST]T length, got err=%v diags=%+v", err, diags)
	}

	badZeroArr := `
pkg bad_zero
const Z: usize = 0;
pub func f(x: [Z]u8) -> u8 { return x[0]; }
`
	_, diags, err = Compile("bad_zero.kd", []byte(badZeroArr))
	if err == nil || !hasDiagCode(diags, "KD2015") {
		t.Fatalf("expected KD2015 on zero [CONST]T length, got err=%v diags=%+v", err, diags)
	}

	badMut := `
pkg bad_mut
pub struct Counter { val: i64 }
pub func (self: &mut Counter) inc() -> void { self.val = self.val + 1; }
pub func f() -> void {
    let c: Counter = Counter.{ val: 0 };
    c.inc();
}
`
	_, diags, err = Compile("bad_mut.kd", []byte(badMut))
	if err == nil || !hasDiagCode(diags, "KD2015") {
		t.Fatalf("expected KD2015 calling &mut method on immutable binding, got err=%v diags=%+v", err, diags)
	}
}
