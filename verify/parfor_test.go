package verify_test

import (
	"math"
	"testing"

	"github.com/odvcencio/kuda/verify"
)

func TestMIRIParFor(t *testing.T) {
	mod := compileBridgeFixture(t, `pkg loops
func First(lo: i64, hi: i64) -> i64 {
    par for i in lo..=hi {
        if i == 0 { continue; }
        if i == 2 { break; }
        return i;
    }
    return 99;
}
func Empty(lo: i64, hi: i64) -> i64 {
    par for i in lo..hi { return i; }
    return 99;
}
func High(lo: u64, hi: u64) -> u64 {
    par for i in lo..=hi {
        if i != hi { continue; }
        return i;
    }
    return lo;
}
`, 8)
	for _, tc := range []struct {
		name         string
		lo, hi, want int64
	}{
		{"First", 0, 1, 1}, {"First", -3, 0, -3}, {"First", 2, 5, 99}, {"First", 4, 3, 99}, {"Empty", 1, 1, 99},
	} {
		args := []verify.MiriValue{{Kind: verify.MiriInt, Int: tc.lo}, {Kind: verify.MiriInt, Int: tc.hi}}
		r, err := verify.EvalMIRI(mod, tc.name, args, verify.MiriConfig{MaxSteps: 50})
		if err != nil || !r.OK || r.Value.Int != tc.want {
			t.Fatalf("%+v: %+v %v", tc, r, err)
		}
	}
	args := []verify.MiriValue{{Kind: verify.MiriUint, Uint: math.MaxInt64}, {Kind: verify.MiriUint, Uint: math.MaxInt64 + 1}}
	r, err := verify.EvalMIRI(mod, "High", args, verify.MiriConfig{MaxSteps: 50})
	if err != nil || !r.OK || r.Value.Uint != math.MaxInt64+1 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestMIRIParForIndexedWrites(t *testing.T) {
	m := compileBridgeFixture(t, `pkg loops
func Fill() -> i64 {
    arena a(16KiB) {
        let buf: []mut u8 = arena.alloc_bytes(a, 10000);
        par for i in 0..10000 {
            buf[i] = (i % 251) as u8;
        }
        for i in 0..10000 {
            if buf[i] != (i % 251) as u8 { return 1; }
        }
    }
    return 0;
}
`, 8)
	steps := 0
	for range 2 {
		r, err := verify.EvalMIRI(m, "Fill", nil, verify.MiriConfig{})
		if err != nil || !r.OK || r.Value.Int != 0 || (steps != 0 && steps != r.Steps) {
			t.Fatalf("%+v %v", r, err)
		}
		steps = r.Steps
	}
	t.Logf("10000 element writes and reads, %d steps per run", steps)
}
