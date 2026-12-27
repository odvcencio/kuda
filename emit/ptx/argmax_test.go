package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const argmaxRows = `pkg selectrows

@export("argmax")
func argmax_rows(logits: []f32, ids: []mut u32) {
    par for row in 0..ids.len {
        let width = logits.len / ids.len
        let start = row * width
        var best: usize = 0
        for j in 1..width {
            if logits[start + j] > logits[start + best] {
                best = j
            }
        }
        ids[row] = best as u32
    }
}
`

func TestArgmaxEntries(t *testing.T) {
	mod := compile(t, argmaxRows)
	plain, err := ptx.Emit(mod, "sm_75")
	if err != nil || strings.Count(plain, ".visible .entry ") != 1 {
		t.Fatalf("ordinary argmax: %v", err)
	}
	for _, opt := range []bool{false, true} {
		if opt {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true, Rows: true, BlockRows: true, Groups: 5})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(code, plain) {
			t.Fatal("ordinary entry changed with emission options or optimization")
		}
		entries := strings.Split(code, ".visible .entry ")[1:]
		if len(entries) != 4 {
			t.Fatalf("expected 4 entries, got %d", len(entries))
		}
		for _, entry := range entries {
			name, _, _ := strings.Cut(entry, "(")
			sig, body, ok := strings.Cut(entry, "\n)\n.reqntid 256, 1, 1\n")
			if !ok || strings.Count(body, "bar.sync 0;") != 1 || strings.Count(body, "shfl.sync.down.b32") != 20 {
				t.Fatalf("%s: expected one block and a two-level reduction", name)
			}
			want := []string{"setp.ge.u32 %p, %row, %rows;", "mov.u32 %winner, 0xffffffff;", "mov.f32 %best, 0fFF800000;", "setp.lt.u32 %before, %idx, %winner;"}
			if name != "argmax_finish" {
				want = append(want, "setp.nan.f32", "selp.f32 %value, 0f7F800000", "mul.wide.u32 %base, %row, %cols;", "setp.gt.u64 %p, %base, 4611686018427387903;", "sub.u32 %left, %cols, %idx;", "setp.le.u32 %p, %left, %step;")
			}
			if name != "argmax_parts" {
				want = append(want, "selp.u32 %winner, 0, %winner, %p;", "st.global.u32 [%addr], %winner;")
			}
			var args string
			switch name {
			case "argmax":
				args = ".u64 kd_arg0,.u64 kd_arg1,.u32 kd_rows,.u32 kd_cols"
			case "argmax_grouped":
				args = ".align 8 .b8 kd_jobs[120]"
				want = append(want, "mad.wide.u32 %task, %job, 24, %jobs;", "ld.param.u32 %cols, [%task+20];")
			case "argmax_parts":
				args = ".u64 kd_arg0,.u64 kd_arg1,.u64 kd_arg2,.u32 kd_rows,.u32 kd_cols,.u32 kd_arg5"
				want = append(want, "setp.ge.u32 %p, %left, 256;", "setp.ne.u32 %p, %part, %parts;", "mul.wide.u32 %base, %row, %parts;", "st.global.f32 [%addr], %best;")
			case "argmax_finish":
				args = ".u64 kd_arg0,.u64 kd_arg1,.u64 kd_arg2,.u32 kd_rows,.u32 kd_arg4"
				want = append(want, "setp.ge.u32 %p, %left, 256;", "setp.ge.u32 %p, %thread, %parts;", "ld.global.u32 %winner, [%addr];")
			default:
				t.Fatalf("unexpected kernel %q", name)
			}
			if sig != name+"(\n    .param "+strings.ReplaceAll(args, ",", ",\n    .param ") {
				t.Fatalf("unexpected ABI: %s", sig)
			}
			for _, fragment := range want {
				if !strings.Contains(body, fragment) {
					t.Fatalf("%s missing %q", name, fragment)
				}
			}
		}
		assemble(t, "sm_75", code)
	}
}

func TestRejectDifferentArgmax(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"last_on_tie", " > ", " >= "},
		{"minimum", " > ", " < "},
		{"wrong_width", "logits.len / ids.len", "ids.len / logits.len"},
		{"wrong_stride", "row * width", "row * ids.len"},
		{"first_candidate", "usize = 0", "usize = 1"},
		{"missing_index", "1..width", "2..width"},
		{"wrong_row", "start + j", "j"},
		{"wrong_update", "best = j", "best = row"},
		{"side_effect", "best = j", "best = j\n                ids[row] = 12u32"},
		{"else", "best = j\n            }", "best = j\n            } else { best = 0 }"},
		{"wrong_result", "best as u32", "row as u32"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(argmaxRows, tc.from, tc.to, 1)
			if src == argmaxRows {
				t.Fatal("no substitution")
			}
			mod := compile(t, src)
			if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true}); err == nil || code != "" {
				t.Fatal("accepted a different operation")
			}
		})
	}
}

func TestRejectBadArgmaxMIR(t *testing.T) {
	for name, change := range map[string]func(*ir.Func, *ir.ForRange){
		"alias":            func(_ *ir.Func, loop *ir.ForRange) { loop.Body[3].(*ir.ForRange).ItemID = loop.ItemID },
		"inclusive":        func(_ *ir.Func, loop *ir.ForRange) { loop.Body[3].(*ir.ForRange).Inclusive = true },
		"unknown_slot":     func(_ *ir.Func, loop *ir.ForRange) { loop.Body[2].(*ir.LocalSet).LocalID = 500 },
		"wrong_input_type": func(fn *ir.Func, _ *ir.ForRange) { fn.Params[0].Type = ir.SliceOf(ir.TyU32, false) },
		"wrong_bound_ref": func(_ *ir.Func, loop *ir.ForRange) {
			loop.End.(*ir.SliceLen).Slice.(*ir.LocalGet).Ty = ir.SliceOf(ir.TyU32, false)
		},
		"wrong_width_ref": func(_ *ir.Func, loop *ir.ForRange) {
			div := loop.Body[0].(*ir.LocalSet).Val.(*ir.Binary)
			div.Left.(*ir.SliceLen).Slice.(*ir.LocalGet).Ty = ir.SliceOf(ir.TyF32, true)
		},
		"wrong_read_ref": func(_ *ir.Func, loop *ir.ForRange) {
			cond := loop.Body[3].(*ir.ForRange).Body[0].(*ir.If).Cond.(*ir.Binary)
			cond.Right.(*ir.IndexGet).Base.(*ir.LocalGet).Ty = ir.SliceOf(ir.TyU32, false)
		},
		"wrong_store_ref": func(_ *ir.Func, loop *ir.ForRange) {
			loop.Body[4].(*ir.IndexSet).Base.(*ir.LocalGet).Ty = ir.TyU32
		},
		"wrong_index_type": func(fn *ir.Func, loop *ir.ForRange) {
			fn.Locals[loop.Body[1].(*ir.LocalSet).LocalID-len(fn.Params)].Type = ir.TyF32
		},
	} {
		t.Run(name, func(t *testing.T) {
			mod := compile(t, argmaxRows)
			fn := mod.Funcs[0]
			change(fn, fn.Body[0].(*ir.ForRange))
			if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
				t.Fatal("accepted malformed MIR")
			}
		})
	}
}

func TestArgmaxEntryCollision(t *testing.T) {
	for _, suffix := range []string{"_parts", "_finish"} {
		mod := compile(t, argmaxRows+`
@export("argmax`+suffix+`")
func other(x: []mut u32) {
    par for i in 0..x.len { x[i] = 0u32 }
}
`)
		if _, err := ptx.Emit(mod, "sm_75"); err != nil {
			t.Fatal(err)
		}
		code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true})
		if code != "" || err == nil || !strings.Contains(err.Error(), "duplicate entry name") {
			t.Fatalf("collision %s: %v", suffix, err)
		}
	}
}
