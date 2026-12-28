package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const paddedRows = `pkg padded
@fastmath
@export("dot")
func dot(q: []u32, s: []f32, x: []f32, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let bits = q[row * ((x.len + 7) / 8) + j / 8]
            let shift = ((j % 8) as u32) * 4u32
            let v = (((bits >> shift) & 15u32) as f32) - 8.0f32
            let weight = v * s[row * ((x.len + 63) / 64) + j / 64]
            sum = sum + weight * x[j]
        }
        y[row] = sum
    }
}
`

func TestPaddedRowGroups(t *testing.T) {
	for _, src := range []string{paddedRows, strings.Replace(paddedRows, "@fastmath", "", 1)} {
		mod := compile(t, src)
		for _, opt := range []bool{false, true} {
			if opt {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			opts := ptx.Options{Groups: 5, BlockRows: true, IndexedRows: true, BatchRows: 4}
			code, err := ptx.EmitWithOptions(mod, "sm_75", opts)
			if err != nil {
				t.Fatal(err)
			}
			entries := strings.Split(code, ".visible .entry ")[1:]
			want := 2
			if strings.Contains(src, "@fastmath") {
				want = 6
			}
			if len(entries) != want {
				t.Fatalf("got %d entries, want %d", len(entries), want)
			}
			for _, body := range entries {
				name, _, _ := strings.Cut(body, "(")
				for _, part := range []string{"add.u64 %offset, %offset, 7;", "add.u64 %offset, %offset, 63;", "mul.lo.u64 %offset, %row64, %offset;", "shr.u32 %left, %j, 3;", "shr.u32 %left, %j, 6;", ", %j, 7;"} {
					if !strings.Contains(body, part) {
						t.Errorf("%s missing %q", name, part)
					}
				}
				if strings.Contains(name, "_indexed") && strings.Count(body, "mul.lo.u64 %need, %need, %offset;") != 2 {
					t.Error("indexed pitch must cover every padded row")
				}
			}
		}
	}
}

// The column number varies across the split reduction. It must not
// be specialized to a constant field in each lane of an eight-row tile.
func TestColumnOffsetDisablesLaneSpecialization(t *testing.T) {
	mod := compile(t, strings.Replace(transposeQ4, "i % 8", "j % 8", 1))
	code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(code, ", %j, 7;") < 2 || strings.Contains(code, "_packed(") {
		t.Error("split entry lost dynamic column offset")
	}
}

func TestRejectBadPaddedGroups(t *testing.T) {
	for _, bad := range []string{"row * ((x.len + 6) / 8) + j / 8", "row * ((x.len + 7) / 8) + j / 4", "row * ((y.len + 7) / 8) + j / 8", "row * ((x.len + 4) / 5) + j / 5", "j * ((x.len + 7) / 8) + row / 8"} {
		mod := compile(t, strings.Replace(paddedRows, "row * ((x.len + 7) / 8) + j / 8", bad, 1))
		for _, opt := range []bool{false, true} {
			if opt {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			if code, err := ptx.Emit(mod, "sm_75"); err == nil || code != "" {
				t.Fatalf("accepted %s (optimized=%v)", bad, opt)
			}
		}
	}
}
