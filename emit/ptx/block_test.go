package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const normalize = `pkg blocks
@fastmath
@export("normalize")
func normalize(x: []f32, width: f32, y: []mut f32, eps: f32) {
    var sum: f32 = 0.0f32
    for j in 0..x.len {
        let square = x[j] * x[j]
        sum = sum + square
    }
    let mean = sum / width + eps
    var scale: f32 = 0.0f32
    if mean > 0.0f32 {
        scale = 1.0f32 / math.sqrt(mean)
    }
    par for i in 0..y.len {
        y[i] = x[i] * scale
    }
}
`

func TestBlockReduction(t *testing.T) {
	mod := compile(t, normalize)
	for _, opt := range []bool{false, true} {
		if opt {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		code, err := ptx.Emit(mod, "sm_75")
		if err != nil || strings.Contains(code, "normalize_grouped") || !strings.Contains(code, ".param .u32 kd_n") {
			t.Fatalf("ordinary entry: %v", err)
		}
		for _, target := range []string{"sm_75", "sm_80", "sm_120"} {
			code, err = ptx.EmitWithGroups(mod, target, 3)
			if err != nil {
				t.Fatal(err)
			}
			again, err := ptx.EmitWithGroups(mod, target, 3)
			if err != nil || again != code {
				t.Fatal("unstable output")
			}
			entries := strings.Split(code, ".visible .entry ")[1:]
			if len(entries) != 2 {
				t.Fatal("missing grouped entry")
			}
			// Offsets 0, 8, 16, 24 and 28 include padding before the second
			// pointer. A group descriptor occupies 32 bytes.
			for _, s := range []string{"kd_jobs[96]", "%task+0]", "%task+8]", "%task+16]", "%task+24]", "%task+28]"} {
				if !strings.Contains(entries[1], s) {
					t.Fatalf("bad descriptor, missing %q", s)
				}
			}
			for _, entry := range entries {
				tail := entry
				for _, part := range []string{".reqntid 256, 1, 1", "%ctaid.z", "%ctaid.x", "%ctaid.y", "@%p bra kd_end;", "ld.param.", "setp.eq.u32 %p, %n, 0;", "@%p bra kd_end;", "@%p bra kd_reduce;", "kd_fold:", "ld.global.f32", "add.rn.f32 %sum", "setp.le.u32 %p, %left, 256;", "add.u32 %i, %i, 256;", "kd_reduce:", "shfl.sync.down", "st.shared.f32", "bar.sync 0;", "@%p bra kd_broadcast;", "setp.lt.u32 %p, %lane, 8;", "@%p ld.shared.f32", "shfl.sync.down", "st.shared.f32", "kd_broadcast:", "bar.sync 0;", "ld.shared.f32", "sqrt.rn.f32", "@%p bra kd_end;", "kd_apply:", "st.global.f32", "setp.le.u32 %p, %left, 256;", "add.u32 %i, %i, 256;", "kd_end:"} {
					_, rest, ok := strings.Cut(tail, part)
					if !ok {
						t.Fatalf("missing or misplaced %q", part)
					}
					tail = rest
				}
				if strings.Count(entry, "shfl.sync.down") != 10 || strings.Count(entry, "bar.sync") != 2 || strings.Count(entry, "st.global") != 1 {
					t.Fatal("invalid reduction tree")
				}
			}
			assemble(t, target, code)
		}
	}
}

func TestBlockRejectsDependencies(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"strict", "@fastmath", ""},
		{"nonzero", "sum: f32 = 0.0f32", "sum: f32 = 1.0f32"},
		{"negative_zero", "sum: f32 = 0.0f32", "sum: f32 = -0.0f32"},
		{"start", "0..x.len", "1..x.len"},
		{"cross_element", "x[j] * x[j]", "x[j+1] * x[j]"},
		{"recurrence", "x[j] * x[j]", "x[j] * sum"},
		{"recurrence_in_term", "sum + square", "sum + square * sum"},
		{"store_before_sum", "let square", "y[j] = x[j]\n        let square"},
		{"wrong_update", "sum + square", "sum * square"},
		{"wrong_bound", "0..y.len", "0..y.len-1"},
		{"read_between_passes", "sum / width", "x[0] / width"},
		{"write_between_passes", "let mean", "y[0] = sum\n    let mean"},
		{"shifted_map_read", "x[i] * scale", "x[i+1] * scale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(normalize, tc.from, tc.to, 1)
			if code, err := ptx.EmitWithGroups(compile(t, src), "sm_75", 3); err == nil || code != "" {
				t.Fatalf("accepted %s: %v", tc.name, err)
			}
		})
	}
}
