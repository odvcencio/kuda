package ptx_test

import (
	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
	"strings"
	"testing"
)

const blendRows = `pkg blend
@repr(c)
struct Pair { first: f32, second: f32, }

@export("blend")
func blend(m: []f32, x: []f32, state: []mut Pair, bias: []f32, out: []mut f32, scale: f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = j * out.len + row
            sum = math.fma(m[i], x[j], sum)
        }
        let prev = state[row].second
        let v = sum + prev
        out[row] = bias[row] + scale * v
        state[row].first = prev
        state[row].second = sum
    }
}
`

func TestColumnMajorRowMap(t *testing.T) {
	for _, fast := range []bool{false, true} {
		src := blendRows
		want := 2
		if fast {
			src = strings.Replace(src, "@export", "@fastmath\n@export", 1)
			src = strings.Replace(src, "math.fma(m[i], x[j], sum)", "sum + m[i] * x[j]", 1)
			want = 4
		}
		mod := compile(t, src)
		for _, opt := range []bool{false, true} {
			if opt {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{BlockRows: true, Groups: 3})
			if err != nil {
				t.Fatal(err)
			}
			entries := strings.Split(code, ".visible .entry ")[1:]
			if len(entries) != want {
				t.Fatalf("expected %d entries, got %d", want, len(entries))
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry, "blend_grouped(") && !strings.Contains(entry, "kd_jobs[168]") {
					t.Fatal("expected 3 descriptors of 56 bytes")
				}
				loop, finish, ok := strings.Cut(entry, "kd_reduce:\n")
				if !ok || !strings.Contains(loop, "@%p bra kd_reduce;") || !strings.Contains(loop, "mul.wide.u32 %offset, %j, %rows;\n    add.u64 %offset, %offset, %row64;") || strings.Contains(loop, "st.global") {
					t.Fatalf("bad column bounds or stride (fast=%t)", fast)
				}
				if fast {
					if strings.Contains(loop, "fma.") || !strings.Contains(loop, "mul.rn.f32") || !strings.Contains(loop, "add.rn.f32 %sum, %sum,") {
						t.Fatal("changed separate rounding")
					}
					guard := strings.LastIndex(finish, "@%p bra kd_end;")
					if guard < 0 || guard >= strings.Index(finish, "ld.global.f32") {
						t.Fatal("only the leader can access the per-row state")
					}
				} else if strings.Count(loop, "fma.rn.f32 %sum,") != 1 || strings.Contains(loop, "add.rn.f32") {
					t.Fatal("expected one fused update per column")
				}
				for _, part := range []string{"mad.wide.u32 %base2, %row, 8, %base2;", "mad.wide.u32 %base3, %row, 4, %base3;", "st.global.f32 [%base4]", "st.global.f32 [%base2+0]", "st.global.f32 [%base2+4], %sum;"} {
					if !strings.Contains(finish, part) {
						t.Fatalf("row map missing %s", part)
					}
				}
			}
			assemble(t, "sm_75", code)
		}
	}
}

func TestRejectRowMapDependencies(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"wrong_stride", "j * out.len", "j * x.len"},
		{"other_row", "out.len + row", "out.len + j"},
		{"mixed_layout", "bias[row]", "bias[row] + x[row]"},
		{"matrix_in_map", "bias[row]", "bias[row] + m[row]"},
		{"column_state", "m[i]", "m[i] + state[j].first"},
		{"across_rows", "bias[row]", "bias[row+1]"},
		{"read_accumulator", "m[i]", "sum * m[i]"},
		{"wrong_addend", "x[j], sum", "x[j], 0.0f32"},
		{"no_output", "out[row] =", "state[row].first ="},
		{"reassociated_fma", "@export", "@fastmath\n@export"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := compile(t, strings.Replace(blendRows, tc.from, tc.to, 1))
			if p, err := ptx.EmitWithGroups(m, "sm_75", 5); err == nil || p != "" {
				t.Fatalf("accepted %s", tc.name)
			}
		})
	}
}

func TestRowFMARequiresNumericCall(t *testing.T) {
	for _, tc := range []string{"user", "extern", "name", "arity", "type", "missing_operand"} {
		t.Run(tc, func(t *testing.T) {
			mod := compile(t, blendRows)
			outer := mod.FuncByName("blend").Body[0].(*ir.ForRange)
			inner := outer.Body[1].(*ir.ForRange)
			call := inner.Body[1].(*ir.LocalSet).Val.(*ir.Call)
			switch tc {
			case "user":
				call.NumericOp = ""
			case "extern":
				call.IsExtern = true
			case "name":
				call.FuncName = "other"
			case "arity":
				call.Args = call.Args[:2]
			case "type":
				call.Args[2].(*ir.LocalGet).Ty = ir.TyU32
			case "missing_operand":
				call.Args[0] = nil
			}
			if p, err := ptx.Emit(mod, "sm_75"); err == nil || p != "" {
				t.Fatalf("accepted %s", tc)
			}
		})
	}
}
