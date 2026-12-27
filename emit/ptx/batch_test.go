package ptx_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

func TestBatchedRowABI(t *testing.T) {
	mod := compile(t, product)
	opt := ptx.Options{Groups: 3, BlockRows: true, SplitRows: true}
	base, err := ptx.EmitWithOptions(mod, "sm_75", opt)
	if err != nil || strings.Contains(base, "_batch(") {
		t.Fatalf("ordinary entries: %v", err)
	}
	for width := 2; width <= 8; width++ {
		opt.BatchRows = width
		code, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil {
			t.Fatal(err)
		}
		_, body, ok := strings.Cut(code, ".visible .entry dot_batch(")
		body, _, _ = strings.Cut(body, ".visible .entry")
		if !ok || strings.Count(code, ".visible .entry ") != 5 || strings.Contains(code, "_batch_grouped(") {
			t.Fatalf("missing or unexpected entries with width %d", width)
		}
		for _, want := range []string{".param .u32 kd_cols,\n    .param .u32 kd_batch\n)", ".reqntid 128, 1, 1",
			"mov.u32 %thread, %ctaid.z;", fmt.Sprintf("mul.wide.u32 %%wide, %%plane, %d;", width),
			"setp.ge.u64 %p, %wide, %offset;", "setp.ge.u64 %p, %row64, %wide;",
			"mul.wide.u32 %wide, %batch, %cols;", "mul.wide.u32 %wide, %batch, %rows;",
			"setp.ge.u32 %p, %j, %cols;", "setp.le.u32 %p, %left, 32;",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q", want)
			}
		}
		for needle, want := range map[string]int{
			"setp.gt.u64 %p, %wide,": 3, "ld.global.f32": 1 + width,
			"@%p bra kd_next;": width - 1, "setp.le.u32 %p, %active,": 2 * (width - 1),
			"shfl.sync.down.b32": 5 * width, "@%first st.global.f32": width, "fma.": 0,
		} {
			if got := strings.Count(body, needle); got != want {
				t.Errorf("width %d emitted %d %q, want %d", width, got, needle, want)
			}
		}
		// Optional generation must leave the existing entries byte-identical.
		before, after, _ := strings.Cut(code, "\n.visible .entry dot_batch(")
		_, after, _ = strings.Cut(after, "\n}\n")
		if before+after != base {
			t.Fatal("changed original entry points")
		}
	}
}

func TestBatchedRowInputReuse(t *testing.T) {
	const src = `pkg shared
@fastmath
@export("dot")
func dot(scale: f32, q: []u32, factors: []f32, x: []f32, codes: []u32, dst: []mut f32) {
    par for row in 0..dst.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = row * x.len + j
            let w = q[i]
            let lo = ((w & 15u32) as f32) - 8.0f32
            let hi = (((w >> 16u32) & 15u32) as f32) - 8.0f32
            let v = ((codes[j] & 15u32) as f32) - 8.0f32
            sum = sum + (lo * x[j] + hi * v) * factors[i/8] * scale
        }
        dst[row] = sum
    }
}
`
	mod := compile(t, src+packed)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		opt := ptx.Options{BatchRows: 4}
		code, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil || again != code {
			t.Fatal("unstable output")
		}
		_, body, ok := strings.Cut(code, ".visible .entry dot_batch(")
		body, _, _ = strings.Cut(body, ".visible .entry")
		if !ok {
			t.Fatal("missing dot_batch")
		}
		// One packed word and group scale, four vector pairs. Only the
		// matrix fields repeat. The word indexed by j changes per vector.
		for needle, want := range map[string]int{"ld.global.u32": 5, "ld.global.f32": 5, "sub.rn.f32": 6, "ld.param.f32 %f0, [kd_arg0];": 1} {
			if got := strings.Count(body, needle); got != want {
				t.Errorf("got %d %q, want %d", got, needle, want)
			}
		}
		_, record, ok := strings.Cut(code, ".visible .entry packed_batch(")
		if !ok || strings.Count(record, "ld.global.v4.f32") != 4 || !strings.Contains(record, "mul.wide.u32 %offset, %cols, 16;") {
			t.Fatal("expected a separate record per vector")
		}
	}
}

func TestBatchedRowEligibility(t *testing.T) {
	for _, src := range []string{
		strings.Replace(product, "@fastmath", "", 1),
		strings.Replace(product, "y[row] = sum", "y[row] = sum * 2.0f32", 1),
		strings.Replace(strings.Replace(product, "m: []f32, ", "", 1), "m[i] * x[j]", "x[j] * x[j]", 1),
		transposeQ4,
	} {
		code, err := ptx.EmitWithOptions(compile(t, src), "sm_75", ptx.Options{BatchRows: 4, SplitRows: true})
		if err != nil || strings.Contains(code, "_batch(") {
			t.Fatalf("unexpected batched entry: %v", err)
		}
	}
	mod := compile(t, product)
	for _, width := range []int{-1, 1, 9} {
		if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{BatchRows: width}); err == nil || code != "" {
			t.Fatalf("accepted width %d", width)
		}
	}
	mixed := product + strings.Replace(packed, `@export("packed")`, `@export("dot_batch")`, 1)
	if code, err := ptx.EmitWithOptions(compile(t, mixed), "sm_75", ptx.Options{BatchRows: 4}); err == nil || code != "" {
		t.Fatal("accepted duplicate batch name")
	}
}
