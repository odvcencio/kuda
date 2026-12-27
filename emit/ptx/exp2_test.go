package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const pow2Row = `pkg power
@fastmath
@export("power")
func power(x: []f32, out: []mut f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            sum = sum + x[j]
        }
        out[row] = math.f32_exp2_approx(sum)
    }
}
`

func TestFastExp2(t *testing.T) {
	for _, src := range []string{pow2Row, strings.NewReplacer("x[j]", "math.f32_exp2_approx(x[j])", "math.f32_exp2_approx(sum)", "sum").Replace(pow2Row)} {
		mod := compile(t, src)
		for _, optimize := range []bool{false, true} {
			if optimize {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{BlockRows: true, Groups: 3})
			if err != nil || strings.Count(code, "ex2.approx.f32") != 4 {
				t.Fatalf("optimize=%t, code=%s err=%v", optimize, code, err)
			}
		}
	}
	for _, attr := range []string{"", "@deterministic"} {
		mod := compile(t, strings.Replace(pow2Row, "@fastmath", attr, 1))
		if code, err := ptx.Emit(mod, "sm_80"); err == nil || code != "" {
			t.Fatalf("accepted PTX without @fastmath: %s", attr)
		}
	}
}

func TestFastExp(t *testing.T) {
	// Emit the operation both before and after a reduction. Each
	// expansion must have its own temporaries, also in grouped entries.
	src := strings.NewReplacer("x[j]", "math.f32_exp_approx(x[j])", "math.f32_exp2_approx(sum)", "math.f32_exp_approx(-sum)").Replace(pow2Row)
	mod := compile(t, src)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{BlockRows: true, Groups: 3})
		if err != nil {
			t.Fatal(err)
		}
		for _, op := range []string{"fma.rn.sat.f32", "ex2.approx.ftz.f32", "0f3FB8AA3B", "0f32A57060", "shl.b32 %expU", ", %expPow, %expR;"} {
			if n := strings.Count(code, op); n != 8 {
				t.Errorf("optimize=%t got %d %q operations, want 8", optimize, n, op)
			}
		}
	}
	for _, attr := range []string{"", "@deterministic"} {
		mod := compile(t, strings.Replace(src, "@fastmath", attr, 1))
		if code, err := ptx.Emit(mod, "sm_80"); err == nil || code != "" {
			t.Fatalf("accepted PTX without @fastmath: %s", attr)
		}
	}
}

func TestRejectForgedExp(t *testing.T) {
	for _, src := range []string{pow2Row, strings.Replace(pow2Row, "exp2_approx", "exp_approx", 1)} {
		for _, mutate := range []func(*ir.Call){
			func(c *ir.Call) { c.IsExtern = true },
			func(c *ir.Call) { c.FuncName = "other" },
			func(c *ir.Call) { c.Args = nil },
			func(c *ir.Call) { c.Args[0] = &ir.ConstInt{Val: 3, Ty: ir.TyU32} },
			func(c *ir.Call) { c.NumericOp = "" },
			func(c *ir.Call) {
				if c.NumericOp == "f32_exp_approx" {
					c.NumericOp = "f32_exp2_approx"
				} else {
					c.NumericOp = "f32_exp_approx"
				}
			},
		} {
			mod := compile(t, src)
			loop := mod.FuncByName("power").Body[0].(*ir.ForRange)
			call := loop.Body[2].(*ir.IndexSet).Val.(*ir.Call)
			mutate(call)
			if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
				t.Fatal("accepted malformed power operation")
			}
		}
	}
}
