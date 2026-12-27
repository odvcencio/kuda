package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const helperSource = `pkg helpers
func adjust(x: f32, bias: f32) -> f32 {
    var a: f32 = x
    if x < 0.0f32 {
        a = bias - x
    } else {
        a = bias + x
    }
    return a
}

@export("apply_bias")
func apply_bias(x: []f32, y: []mut f32, bias: f32) {
    par for i in 0..y.len {
        let a = adjust(x[i], bias)
        y[i] = a + adjust(a, x[i])
    }
}

@fastmath
@export("reduce_bias")
func reduce_bias(x: []f32, y: []mut f32, bias: f32) {
    var sum: f32 = 0.0f32
    for j in 0..x.len {
        let v = adjust(x[j], bias)
        sum = sum + v * v
    }
    let factor = adjust(sum, bias)
    par for i in 0..y.len {
        y[i] = adjust(x[i], bias) * factor
    }
}
`

func TestScalarHelpers(t *testing.T) {
	for _, optimized := range []bool{false, true} {
		mod := compile(t, helperSource)
		if optimized {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		opts := ptx.Options{Groups: 3, Rows: true}
		code, err := ptx.EmitWithOptions(mod, "sm_75", opts)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := ptx.EmitWithOptions(mod, "sm_75", opts); err != nil || again != code {
			t.Fatal("unstable output")
		}
		entries := strings.Split(code, ".visible .entry ")[1:]
		if len(entries) != 6 || strings.Contains(code, "call.") || strings.Contains(code, "adjust(") {
			t.Fatal("unexpected device call or helper entry")
		}
		for _, entry := range entries {
			for _, label := range []string{"kd_else0:", "kd_else1:", "kd_join0:", "kd_join1:"} {
				if strings.Count(entry, label) != 1 {
					t.Fatalf("missing or duplicate %s in %.32s", label, entry)
				}
			}
			if strings.HasPrefix(entry, "reduce_bias") && (strings.Count(entry, "kd_join2:") != 1 || strings.Count(entry, "bar.sync 0;") != 2) {
				t.Fatal("missing helper in a reduction pass")
			}
		}
		assemble(t, "sm_75", code)
	}
}

func TestScalarHelperRejectsUnsupportedCalls(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ir.Func, *ir.Call)
	}{
		{"undefined", func(_ *ir.Func, c *ir.Call) { c.FuncName = "missing" }},
		{"extern", func(_ *ir.Func, c *ir.Call) { c.IsExtern = true }},
		{"numeric", func(_ *ir.Func, c *ir.Call) { c.NumericOp = "foreign" }},
		{"arity", func(_ *ir.Func, c *ir.Call) { c.Args = c.Args[:1] }},
		{"type", func(_ *ir.Func, c *ir.Call) { c.Args[1] = &ir.ConstInt{Ty: ir.TyU32} }},
		{"formal", func(f *ir.Func, _ *ir.Call) { f.Params[0].Type = ir.TyU32 }},
		{"return_type", func(f *ir.Func, _ *ir.Call) { f.Ret = ir.TyU32 }},
		{"contract", func(f *ir.Func, _ *ir.Call) { f.AssertFacts = []ir.AssertFact{{}} }},
		{"effect", func(f *ir.Func, _ *ir.Call) { f.Uses = []ir.UsesRow{{}} }},
		{"task", func(f *ir.Func, _ *ir.Call) { f.Task = &ir.TaskSpec{} }},
		{"target", func(f *ir.Func, _ *ir.Call) { f.Targets = ir.TargetJS }},
		{"attr", func(f *ir.Func, _ *ir.Call) { f.Attrs = []string{"fastmath"} }},
		{"no_return", func(f *ir.Func, _ *ir.Call) { f.Body = f.Body[:len(f.Body)-1] }},
		{"early_return", func(f *ir.Func, _ *ir.Call) { f.Body = append([]ir.Stmt{f.Body[len(f.Body)-1]}, f.Body...) }},
		{"recursion", func(f *ir.Func, c *ir.Call) { f.Body = []ir.Stmt{&ir.Return{Val: c}} }},
		{"read", func(f *ir.Func, c *ir.Call) { f.Body = []ir.Stmt{&ir.Return{Val: c.Args[0]}} }},
		{"param_write", func(f *ir.Func, _ *ir.Call) { f.Body[0].(*ir.LocalSet).LocalID = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := compile(t, helperSource)
			loop := mod.FuncByName("apply_bias").Body[0].(*ir.ForRange)
			call := loop.Body[0].(*ir.LocalSet).Val.(*ir.Call)
			tc.change(mod.FuncByName("adjust"), call)
			if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{Rows: true, Groups: 2}); err == nil || code != "" {
				t.Fatal("unsupported helper accepted")
			}
		})
	}
}

func TestScalarHelpersKeepCallSiteBounds(t *testing.T) {
	for _, source := range []string{
		strings.Replace(helperSource, "let a = adjust(x[i]", "let a = adjust(x[0]", 1),
		strings.Replace(helperSource, "adjust(sum, bias)", "adjust(x[0], bias)", 1),
		strings.Replace(helperSource, "adjust(x[j]", "adjust(x[j+1]", 1),
		strings.Replace(helperSource, "return a", "return other(a)", 1) + "\nfunc other(x:f32) -> f32 { return x }\n",
	} {
		if code, err := ptx.EmitWithOptions(compile(t, source), "sm_75", ptx.Options{Rows: true}); err == nil || code != "" {
			t.Fatal("invalid call accepted")
		}
	}
}

// The CLI verifier rejects duplicate callees. Users of the emitter
// can also pass a module directly from CompileForTarget.
func TestScalarHelperRejectsAmbiguousBodies(t *testing.T) {
	mod := compile(t, `pkg duplicate

@target(js)
func scale(x: f32) -> f32 {
    return x + 1.0f32
}
@target(ptx)
func scale(x: f32) -> f32 {
    return x + 2.0f32
}
@export("apply_scale")
func apply_scale(x: []f32, y: []mut f32) {
    par for i in 0..y.len {
        y[i] = scale(x[i])
    }
}`)
	code, err := ptx.Emit(mod, "sm_75")
	if err == nil || !strings.Contains(err.Error(), "ambiguous PTX helper") || code != "" {
		t.Fatalf("duplicate scale: emitted %d bytes, err=%v", len(code), err)
	}
}
