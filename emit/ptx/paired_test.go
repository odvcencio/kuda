package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const pairedRow = `pkg projections

@fastmath
@export("mix")
func mix(a: []f32, b: []f32, x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var left: f32 = 0.0f32
        var right: f32 = 0.0f32
        for j in 0..x.len {
            let i = row * x.len + j
            let v = x[j]
            left = left + a[i] * v
            right = right + b[i] * v
        }
        y[row] = left * right
    }
}
`

func TestPairedRowSum(t *testing.T) {
	for _, expr := range []string{
		"left * right",
		"right * (left / (1.0f32 + math.f32_exp2_approx(-left)))",
		"left",
		"right",
	} {
		mod := compile(t, strings.Replace(pairedRow, "left * right", expr, 1))
		for _, optimize := range []bool{false, true} {
			if optimize {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{
				Groups: 2, BlockRows: true, IndexedRows: true, BatchRows: 4, SplitRows: true,
			})
			if err != nil {
				t.Fatalf("optimized=%t: %v", optimize, err)
			}
			if strings.Count(code, ".visible .entry ") != 3 {
				t.Fatalf("unexpected paired layouts:\n%s", code)
			}
			for _, name := range []string{"mix", "mix_grouped", "mix_indexed"} {
				_, tail, ok := strings.Cut(code, ".visible .entry "+name+"(")
				if !ok {
					t.Fatalf("missing %s", name)
				}
				part, _, _ := strings.Cut(tail, "\n}")
				if strings.Count(part, "kd_col:") != 1 || strings.Count(part, "shfl.sync.down.b32 %other, %sum,") != 5 ||
					strings.Count(part, "shfl.sync.down.b32 %other, %sum2,") != 5 ||
					strings.Count(part, "st.global.f32") != 1 || !strings.Contains(part, ".reqntid 128") ||
					!strings.Contains(part, "mov.f32 %sum2, 0f00000000;") ||
					strings.LastIndex(part, "shfl.sync.down.b32") > strings.Index(part, "setp.ne.u32 %p, %lane, 0;") {
					t.Fatalf("bad pair in %s:\n%s", name, part)
				}
				if strings.Contains(expr, "exp2") && strings.Index(part, "ex2.approx.f32") < strings.LastIndex(part, "shfl.sync.down.b32") {
					t.Fatal("activation must follow both reductions")
				}
			}
		}
	}
}

func TestPairedRowDependencies(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"@fastmath", ""},
		{"left: f32 = 0.0f32", "left: f32 = 1.0f32"},
		{"right: f32 = 0.0f32", "right: f32 = -0.0f32"},
		{"let v = x[j]", "let v = x[j] * right"},
		{"let v = x[j]", "let v = x[j] * left"},
		{"left + a[i]", "right + a[i]"},
		{"a[i] * v", "a[i] * right"},
		{"b[i] * v", "b[i] * left"},
		{"b[i] * v", "b[i] * right"},
		{"left = left +", "left = left + v\n            left = left +"},
		{"right = right +", "right = right + v\n            right = right +"},
		{"left = left + a[i] * v\n            right = right + b[i] * v", "right = right + b[i] * v\n            left = left + a[i] * v"},
	} {
		src := strings.Replace(pairedRow, tc.from, tc.to, 1)
		mod := compile(t, src)
		for _, optimize := range []bool{false, true} {
			if optimize {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
				t.Errorf("optimized=%t: accepted %q -> %q", optimize, tc.from, tc.to)
			}
		}
	}
}

func TestPairedRowMalformed(t *testing.T) {
	for _, mutate := range []func(*ir.ForRange, *ir.LocalSet, *ir.ForRange, *ir.LocalSet){
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) { b.LocalID = 0 },
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) { b.LocalID = o.ItemID },
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) { b.LocalID = c.ItemID },
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) {
			b.LocalID = o.Body[0].(*ir.LocalSet).LocalID
		},
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) {
			b.Val = &ir.ConstInt{Ty: ir.TyU32}
		},
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) { c.Body = c.Body[len(c.Body)-1:] },
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) { s.Val.(*ir.Binary).Ty = ir.TyU32 },
		func(o *ir.ForRange, b *ir.LocalSet, c *ir.ForRange, s *ir.LocalSet) {
			s.Val.(*ir.Binary).Left.(*ir.LocalGet).Ty = ir.TyU32
		},
	} {
		mod := compile(t, pairedRow)
		o := mod.FuncByName("mix").Body[0].(*ir.ForRange)
		c := o.Body[2].(*ir.ForRange)
		mutate(o, o.Body[1].(*ir.LocalSet), c, c.Body[len(c.Body)-1].(*ir.LocalSet))
		if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
			t.Fatal("accepted malformed pair")
		}
	}
}
