package frontend

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestAudit18FrontendFixes(t *testing.T) {
	// 1. Non-pointer *x dereference (read and write) rejected with KD2004; raw pointer named ref_* still triggers KD4301.
	t.Run("non_pointer_deref_KD2004", func(t *testing.T) {
		const readSrc = `pkg bad_deref_r
pub func f(x: i64) -> i64 { return *x; }
`
		_, diags, err := Compile("bad_deref_r.kd", []byte(readSrc))
		if err == nil || !hasDiagCode(diags, "KD2004") {
			t.Fatalf("expected KD2004 on *i64 read, got err=%v diags=%+v", err, diags)
		}
		const writeSrc = `pkg bad_deref_w
pub func f(x: i64) { *x = 1i64; }
`
		_, diags, err = Compile("bad_deref_w.kd", []byte(writeSrc))
		if err == nil || !hasDiagCode(diags, "KD2004") {
			t.Fatalf("expected KD2004 on *i64 write, got err=%v diags=%+v", err, diags)
		}
	})

	t.Run("raw_ptr_ref_prefix_still_KD4301", func(t *testing.T) {
		const src = `pkg evil_ref_prefix
pub func f(ref_evil: *mut i64) {
    *ref_evil = 42i64;
}
`
		_, diags, err := Compile("evil_ref.kd", []byte(src))
		if err == nil || !hasDiagCode(diags, "KD4301") {
			t.Fatalf("expected KD4301 on *ref_evil raw pointer deref, got err=%v diags=%+v", err, diags)
		}
	})

	// 2. Returning &local / &mut local / local ref alias rejected with KD3002.
	t.Run("return_local_ref_KD3002", func(t *testing.T) {
		cases := []struct {
			name string
			src  string
		}{
			{"direct_ref", "pkg esc1\npub func f() -> &i64 { let x: i64 = 1i64; return &x; }\n"},
			{"direct_mut_ref", "pkg esc2\npub func f() -> &mut i64 { var x: i64 = 1i64; return &mut x; }\n"},
			{"aliased_ref", "pkg esc3\npub func f() -> &i64 { let x: i64 = 1i64; let r = &x; return r; }\n"},
			{"param_slot_ref", "pkg esc4\npub func f(x: i64) -> &i64 { return &x; }\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, diags, err := Compile(tc.name+".kd", []byte(tc.src))
				if err == nil || !hasDiagCode(diags, "KD3002") {
					t.Fatalf("expected KD3002 for %s, got err=%v diags=%+v", tc.name, err, diags)
				}
			})
		}
	})

	// 3. Partial move across branches and move inside loop rejected (never silently resurrected).
	t.Run("partial_move_and_loop_move", func(t *testing.T) {
		const ifSrc = `pkg lin_branch
linear struct Tok { id: i64 }
func consume(t: Tok) -> i64 { return t.id; }
pub func f(flag: bool) -> i64 {
    let t = Tok.{ id: 1i64 };
    if flag {
        let _x = consume(t);
    }
    return t.id;
}
`
		_, diags, err := Compile("lin_branch.kd", []byte(ifSrc))
		if err == nil || !hasDiagCode(diags, "KD3101") {
			t.Fatalf("expected KD3101 partial move across if branches, got err=%v diags=%+v", err, diags)
		}

		const loopSrc = `pkg lin_loop
linear struct Tok { id: i64 }
func consume(t: Tok) -> i64 { return t.id; }
pub func f(n: i64) -> i64 {
    let t = Tok.{ id: 1i64 };
    var i: i64 = 0i64;
    while i < n {
        let _x = consume(t);
        i = i + 1i64;
    }
    return 0i64;
}
`
		_, diags, err = Compile("lin_loop.kd", []byte(loopSrc))
		if err == nil || !hasDiagCode(diags, "KD3102") {
			t.Fatalf("expected KD3102 move inside loop, got err=%v diags=%+v", err, diags)
		}
	})

	// 4. @budget accepts stack, alloc, steps while still rejecting unknown keys and steps=0 with KD3006.
	t.Run("budget_stack_alloc_steps", func(t *testing.T) {
		const okSrc = `pkg b_ok
@budget(arena = 64KiB, threads = 2, disk_write = 1MiB, stack = 4KiB, alloc = 0B, steps = 500)
pub func f(x: i64) -> i64 { return x + 1i64; }
`
		cf, diags := Check(parseMustSucceed(t, "b_ok.kd", okSrc))
		if len(diags) > 0 {
			t.Fatalf("expected valid @budget with stack/alloc/steps, got %+v", diags)
		}
		fb := cf.Budgets["f"]
		if fb == nil || !fb.HasStack || fb.StackBytes != 4096 || !fb.HasAlloc || fb.AllocBytes != 0 || !fb.HasSteps || fb.MaxSteps != 500 {
			t.Fatalf("unexpected FnBudget: %+v", fb)
		}
		sig := cf.FnSigs["f"]
		joined := strings.Join(sig.Attrs, ",")
		for _, want := range []string{"stack=4096", "alloc=0", "steps=500"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("expected %s in sig.Attrs %v", want, sig.Attrs)
			}
		}

		const badKey = `pkg b_bad
@budget(bogus = 12)
pub func f() {}
`
		_, bdiags, berr := Compile("b_bad.kd", []byte(badKey))
		if berr == nil || !hasDiagCode(bdiags, "KD3006") {
			t.Fatalf("expected KD3006 on unknown budget key, got err=%v diags=%+v", berr, bdiags)
		}

		const zeroSteps = `pkg b_zero
@budget(steps = 0)
pub func f() {}
`
		_, zdiags, zerr := Compile("b_zero.kd", []byte(zeroSteps))
		if zerr == nil || !hasDiagCode(zdiags, "KD3006") {
			t.Fatalf("expected KD3006 on steps=0, got err=%v diags=%+v", zerr, zdiags)
		}
	})

	// 5. Inline if/else, inline match, and guarded statement match execute properly in live C23 (ftlc -O3, zero-alloc).
	t.Run("inline_if_match_and_guards_live_c23", func(t *testing.T) {
		const src = `pkg guard_demo

pub enum Kind : u8 {
    Num(i64),
    Zero,
}

pub func pick_if(cond: bool, a: i64, b: i64) -> i64 {
    return 10i64 + (if cond { a } else { b });
}

pub func classify_guarded(k: Kind) -> i64 {
    var out: i64 = 0i64;
    match k {
        Kind.Num(v) if v > 10i64 => { out = 100i64; },
        Kind.Num(v) if v > 0i64 => { out = 50i64; },
        Kind.Num(v) => { out = -1i64; },
        Kind.Zero => { out = 0i64; },
    }
    return out;
}

pub func inline_match_val(k: Kind) -> i64 {
    return 1i64 + (match k {
        Kind.Num(v) => v,
        Kind.Zero => 9i64,
    });
}

pub func main() -> i32 {
    let r1 = pick_if(true, 2i64, 5i64);
    let r2 = pick_if(false, 2i64, 5i64);
    let g1 = classify_guarded(Kind.Num(20i64));
    let g2 = classify_guarded(Kind.Num(5i64));
    let g3 = classify_guarded(Kind.Num(-3i64));
    let g4 = classify_guarded(Kind.Zero);
    let m1 = inline_match_val(Kind.Num(6i64));
    let m2 = inline_match_val(Kind.Zero);
    if r1 == 12 && r2 == 15 && g1 == 100 && g2 == 50 && g3 == -1 && g4 == 0 && m1 == 7 && m2 == 10 {
        println("AUDIT18_OK");
        return 0;
    }
    eprintln("AUDIT18_BAD r1={} r2={} g={},{},{},{} m={},{}", r1, r2, g1, g2, g3, g4, m1, m2);
    return 1;
}
`
		mod, diags, err := Compile("guard_demo.kd", []byte(src))
		if err != nil || len(diags) > 0 {
			t.Fatalf("Compile failed: err=%v\n%s", err, RenderDiagnostics([]byte(src), diags))
		}
		ftlcPath, ferr := c23.FindFTLC()
		if ferr != nil {
			t.Skipf("ftlc not found: %v", ferr)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		emitOpts := c23.DefaultOptions()
		rr, rerr := c23.Run(ctx, mod, c23.BuildOptions{
			FTLCPath:    ftlcPath,
			OutputPath:  filepath.Join(t.TempDir(), "guard_demo"),
			EmitOptions: &emitOpts,
		})
		if rerr != nil {
			t.Fatalf("c23.Run failed: %v", rerr)
		}
		if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "AUDIT18_OK" {
			t.Fatalf("unexpected run: exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if rr.Build.Receipt != nil {
			for _, f := range rr.Build.Receipt.Functions {
				if f.Effects.Allocates != nil {
					t.Fatalf("expected zero-alloc fn %s, got allocates=%+v", f.Name, f.Effects.Allocates)
				}
			}
		}
		t.Logf("audit18 C23 ELF: %dB zero_alloc=true stdout=%q", rr.Build.BinarySize, strings.TrimSpace(rr.Stdout))
	})
}
