package verify_test

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/verify"
)

func compileCTFixture(t *testing.T, src string) *frontend.File {
	t.Helper()
	f, diags, err := frontend.Parse("ct_test.kd", []byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	return f
}

func TestConstantTimePositiveBitwiseAndAfterOpt(t *testing.T) {
	const src = `
pkg ct_good

@constant_time
pub func ct_select_u32(mask: u32, a: u32, b: u32) -> u32 {
    let m: u32 = 0u32 - (mask & 1u32);
    return b ^ ((a ^ b) & m);
}

@constant_time
pub func ct_eq_bytes(a: []u8, b: []u8) -> bool {
    if a.len != b.len {
        return false;
    }
    var diff: u8 = 0u8;
    for i in 0..a.len {
        diff = diff | (a[i] ^ b[i]);
    }
    return diff == 0u8;
}

pub func non_secret_helper(x: i64, y: i64) -> i64 {
    if x > y {
        return x / y;
    }
    return y;
}
`
	_ = compileCTFixture(t, src)
	mod, diags, err := frontend.Compile("ct_good.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	rep, err := verify.VerifyConstantTimeAfterOpt(mod)
	if err != nil {
		t.Fatalf("VerifyConstantTimeAfterOpt error: %v", err)
	}
	if !rep.Passed || rep.CheckedFuncs != 2 || len(rep.Violations) != 0 {
		t.Fatalf("expected 2 clean constant-time functions, got %+v", rep)
	}
}

func TestConstantTimeDetectsAllSideChannelsKD4401(t *testing.T) {
	const src = `
pkg ct_bad

@constant_time
pub func leak_branch(secret_key: u32, a: u32, b: u32) -> u32 {
    let derived: u32 = secret_key ^ 0x55u32;
    if derived != 0u32 {
        return a;
    }
    return b;
}

pub func leak_sbox_index(sbox: []u8, secret_byte: u8) -> u8 {
    let idx: usize = (secret_byte ^ 0x0fu8) as usize;
    return sbox[idx];
}

pub func leak_div_mod(secret_val: i64, pub_div: i64) -> i64 {
    let scaled: i64 = secret_val + 1;
    return scaled % pub_div;
}

pub func leak_loop_cond(secret_rounds: i64) -> i64 {
    var acc: i64 = 0;
    var i: i64 = 0;
    while i < secret_rounds {
        acc = acc + i;
        i = i + 1;
    }
    return acc;
}

@constant_time
pub func leak_for_bound(n: usize) -> usize {
    var acc: usize = 0;
    for i in 0..n {
        acc = acc + i;
    }
    return acc;
}
`
	mod, diags, err := frontend.Compile("ct_bad.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	rep, err := verify.VerifyConstantTime(mod)
	if err != nil {
		t.Fatalf("VerifyConstantTime error: %v", err)
	}
	if rep.Passed {
		t.Fatal("expected KD4401 violations, got Passed=true")
	}
	if rep.CheckedFuncs != 5 {
		t.Fatalf("expected 5 checked functions, got %d", rep.CheckedFuncs)
	}

	seen := make(map[string]bool)
	for _, v := range rep.Violations {
		if v.Code != verify.DiagConstantTimeViolation {
			t.Fatalf("expected diagnostic code %s, got %+v", verify.DiagConstantTimeViolation, v)
		}
		seen[v.Kind] = true
	}
	for _, want := range []string{"secret_branch", "secret_index", "secret_div_mod", "secret_loop_cond"} {
		if !seen[want] {
			t.Fatalf("missing expected KD4401 kind %q in violations: %+v", want, rep.Violations)
		}
	}
	t.Logf("Caught %d KD4401 violations across %d functions: %+v", len(rep.Violations), rep.CheckedFuncs, rep.Violations)
}
