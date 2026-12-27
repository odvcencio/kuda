package ptx_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const rankedScores = `pkg ranking
@fastmath
@export("route")
func route(x: []f32, bias: []f32, ids: []mut u32, weights: []mut f32, scale: f32) {
    if x.len > 129 || ids.len > 32 || ids.len > x.len { return }
    var mx: f32 = math.f32_from_bits(4286578688u32)
    for i in 0..x.len {
        if x[i] > mx { mx = x[i] }
    }
    var total: f32 = 0.0f32
    for t in 0..ids.len {
        var best: usize = x.len
        var bestKey: f32 = 0.0f32
        var bestScore: f32 = 0.0f32
        for j in 0..x.len {
            var available = true
            for u in 0..t {
                if ids[u] == (j as u32) { available = false }
            }
            if available {
                let score = math.f32_exp_approx(x[j] - mx)
                let key = score + bias[j]
                if best == x.len || key > bestKey {
                    best = j
                    bestKey = key
                    bestScore = score
                }
            }
        }
        ids[t] = best as u32
        weights[t] = bestScore
        total = total + bestScore
    }
    for i in 0..ids.len {
        weights[i] = weights[i] / (total + 1.0e-20f32) * scale
    }
}
`

func TestTopK(t *testing.T) {
	for _, tc := range []struct {
		name, src     string
		multiple, max bool
	}{
		{"shifted", rankedScores, true, true},
		{"sigmoid", strings.NewReplacer(maxScan, "", "math.f32_exp_approx(x[j] - mx)", "1.0f32 / (1.0f32 + math.f32_exp_approx(-x[j]))").Replace(rankedScores), true, false},
		{"raw", strings.NewReplacer(maxScan, "", "x.len > 129", "x.len > 13", "math.f32_exp_approx(x[j] - mx)", "x[j]", "weights[i] / (total + 1.0e-20f32) * scale", "weights[i] * scale").Replace(rankedScores), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := compile(t, tc.src)
			var first string
			for _, opt := range []bool{false, true} {
				if opt {
					ir.OptimizeModule(mod, ir.OptOptions{})
				}
				code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Groups: 3, BlockRows: true, Rows: true, IndexedRows: true, SplitRows: true, BatchRows: 4})
				if err != nil {
					t.Fatal(err)
				}
				if opt && first != code {
					t.Fatal("MIR optimization changed top-k")
				}
				first = code
				if strings.Count(code, ".visible .entry ") != 2 || !strings.Contains(code, ".param .align 8 .b8 kd_jobs[144]") {
					t.Fatal("bad top-k layouts")
				}
				slots, bound := 1, 13
				if tc.multiple {
					slots, bound = 5, 129
				}
				for _, part := range strings.Split(code, ".visible .entry ")[1:] {
					for _, want := range []string{".reqntid 32, 1, 1", "%ctaid.x", "%ctaid.z", fmt.Sprintf("setp.gt.u32 %%p, %%n, %d;", bound), "setp.gt.or.u32 %p, %k, 32,", "setp.gt.or.u32 %p, %k, %n,", "setp.eq.or.u32 %p, %k, 0,", "vote.sync.ballot.b32 %nans", "selp.b32 %order0", "clz.b32 %first", "st.global.u32 [%ids], %chosen;", "st.global.f32 [%weights], %result;"} {
						if !strings.Contains(part, want) {
							t.Errorf("missing %q", want)
						}
					}
					if strings.Count(part, "ld.global.f32") != slots*2 || strings.Contains(part, "kd_max_done:") != tc.max || strings.Contains(part, ".shared") {
						t.Fatal("incorrect candidate loads or max reduction")
					}
					if strings.Contains(part, "_grouped(") {
						for i, offset := range []int{0, 8, 16, 24, 32, 36, 40} {
							if !strings.Contains(part, fmt.Sprintf("[%%task+%d]", offset)) {
								t.Errorf("missing descriptor field %d", i)
							}
						}
					} else if !strings.Contains(part, ".param .f32 kd_arg4,\n    .param .u32 kd_n,\n    .param .u32 kd_k\n") {
						t.Fatal("bad scalar layout")
					}
					if tc.name != "raw" && strings.Count(part, "ex2.approx.ftz.f32") != slots {
						t.Fatal("each candidate must be scored once")
					}
				}
			}
		})
	}
}

const maxScan = `    var mx: f32 = math.f32_from_bits(4286578688u32)
    for i in 0..x.len {
        if x[i] > mx { mx = x[i] }
    }
`

func TestTopKRejectsOtherScans(t *testing.T) {
	for _, change := range [][2]string{
		{"@fastmath", "@deterministic"},
		{"x.len > 129", "x.len > 257"},
		{"ids.len > 32", "ids.len > 33"},
		{"ids.len > x.len", "ids.len >= x.len"},
		{"x[i] > mx", "x[i] >= mx"},
		{"4286578688u32", "0u32"},
		{"mx = x[i]", "mx = bias[i]"},
		{"var total: f32 = 0.0f32", "var total: f32 = 1.0f32"},
		{"var best: usize = x.len", "var best: usize = 0"},
		{"for j in 0..x.len", "for j in 1..x.len"},
		{"var available = true", "var available = false"},
		{"for u in 0..t", "for u in 0..ids.len"},
		{"ids[u] ==", "ids[u] !="},
		{"available = false", "available = true"},
		{"if available {", "if !available {"},
		{"x[j] - mx", "x[t] - mx"},
		{"x[j] - mx", "x[j] - total"},
		{"score + bias[j]", "score + bestScore"},
		{"score + bias[j]", "weights[t] + bias[j]"},
		{"best == x.len", "best != x.len"},
		{"key > bestKey", "key >= bestKey"},
		{"best = j", "best = t"},
		{"bestKey = key", "bestKey = score"},
		{"bestScore = score", "bestScore = key"},
		{"ids[t] = best", "ids[t] = t"},
		{"weights[t] = bestScore", "weights[t] = bestKey"},
		{"total = total + bestScore", "total = total + bestKey"},
		{"weights[i] /", "weights[0] /"},
		{"weights[i] =", "weights[0] ="},
		{"(total + 1.0e-20f32) * scale", "(total + 1.0e-20f32) * bias[i]"},
	} {
		src := strings.Replace(rankedScores, change[0], change[1], 1)
		if src == rankedScores {
			t.Fatalf("invalid mutation %v", change)
		}
		mod := compile(t, src)
		if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
			t.Errorf("accepted %v", change)
		}
	}
}

func TestTopKPropagatedScalars(t *testing.T) {
	for _, tc := range []struct{ score, key string }{
		{"x[j]", "score"},
		{"mx", "score"},
		{"scale", "score"},
		{"x[j]", "mx"},
		{"1.0f32", "2.0f32"},
		{"1.0f32", "score + bias[j]"},
		{"math.f32_exp_approx(x[j] - mx)", "score"},
	} {
		src := strings.NewReplacer("math.f32_exp_approx(x[j] - mx)", tc.score, "score + bias[j]", tc.key).Replace(rankedScores)
		mod := compile(t, src)
		for _, opt := range []bool{false, true} {
			if opt {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			if _, err := ptx.Emit(mod, "sm_75"); err != nil {
				t.Errorf("%+v optimized=%t: %v", tc, opt, err)
			}
		}
	}
}

func TestTopKRejectsDifferentCopies(t *testing.T) {
	src := strings.NewReplacer("math.f32_exp_approx(x[j] - mx)", "1.0f32", "score + bias[j]", "scale").Replace(rankedScores)
	for _, bad := range []string{"bestKey = mx", "bestScore = 2.0f32", "bestKey = score"} {
		old := "bestKey = key"
		if strings.HasPrefix(bad, "bestScore") {
			old = "bestScore = score"
		}
		mod := compile(t, strings.Replace(src, old, bad, 1))
		ir.OptimizeModule(mod, ir.OptOptions{})
		if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestTopKRejectsMalformedMIR(t *testing.T) {
	for i, change := range []func(*ir.Func, *ir.ForRange, *ir.ForRange, *ir.If){
		func(f *ir.Func, _ *ir.ForRange, _ *ir.ForRange, _ *ir.If) {
			f.Params[1].Type = ir.SliceOf(ir.TyF32, true)
		},
		func(f *ir.Func, _ *ir.ForRange, _ *ir.ForRange, _ *ir.If) { f.Params[4].Type = ir.TyU32 },
		func(_ *ir.Func, t, j *ir.ForRange, _ *ir.If) { j.ItemID = t.ItemID },
		func(_ *ir.Func, _, j *ir.ForRange, _ *ir.If) { j.Parallel = true },
		func(_ *ir.Func, _, j *ir.ForRange, _ *ir.If) { j.Inclusive = true },
		func(_ *ir.Func, t, _ *ir.ForRange, _ *ir.If) {
			t.Body[5].(*ir.IndexSet).Base.(*ir.LocalGet).Ty = ir.SliceOf(ir.TyF32, false)
		},
		func(f *ir.Func, _, j *ir.ForRange, _ *ir.If) { f.Locals[j.ItemID-len(f.Params)].Type = ir.TyU32 },
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) {
			c.Then[1].(*ir.LocalSet).LocalID = c.Then[0].(*ir.LocalSet).LocalID
		},
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) { c.Then[0].(*ir.LocalSet).Val.(*ir.Call).IsExtern = true },
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) {
			c.Then[1].(*ir.LocalSet).Val.(*ir.Binary).Right.(*ir.IndexGet).Index.(*ir.LocalGet).Ty = ir.TyU32
		},
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) { c.Then[0].(*ir.LocalSet).Val = nil },
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) {
			key := c.Then[1].(*ir.LocalSet).Val.(*ir.Binary)
			key.Right = &ir.FieldGet{Base: key.Right, Field: "", Offset: 4, Ty: ir.TyF32}
		},
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) { c.Then[0].(*ir.LocalSet).Val = (*ir.Call)(nil) },
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) {
			c.Then[1].(*ir.LocalSet).Val.(*ir.Binary).Left = (*ir.ConstFloat)(nil)
		},
		func(_ *ir.Func, _, _ *ir.ForRange, c *ir.If) {
			c.Then[0].(*ir.LocalSet).Val = &ir.MathUnary{Op: "f32_from_bits", Arg: (*ir.ConstInt)(nil), Ty: ir.TyF32}
		},
	} {
		mod := compile(t, rankedScores)
		fn := mod.FuncByName("route")
		outer := fn.Body[4].(*ir.ForRange)
		scan := outer.Body[3].(*ir.ForRange)
		change(fn, outer, scan, scan.Body[2].(*ir.If))
		if code, err := ptx.EmitWithGroups(mod, "sm_80", 2); err == nil || code != "" {
			t.Errorf("accepted malformed scan %d", i)
		}
	}
}
