package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

func TestIndexedRows(t *testing.T) {
	mod := compile(t, product+packed)
	for _, optimize := range []bool{false, true} {
		if optimize {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		ordinary, err := ptx.Emit(mod, "sm_75")
		if err != nil || strings.Contains(ordinary, "_indexed(") {
			t.Fatalf("ordinary entry: %v", err)
		}
		opt := ptx.Options{IndexedRows: true, BatchRows: 3, Groups: 2, BlockRows: true}
		code, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil || again != code {
			t.Fatal("unstable emission")
		}
		if strings.Count(code, ".visible .entry ") != 12 || strings.Count(code, "_indexed(") != 2 || strings.Contains(code, "_indexed_grouped(") {
			t.Fatal("unexpected entry combination")
		}
		for _, entry := range strings.Split(ordinary, ".visible .entry ")[1:] {
			if !strings.Contains(code, entry) {
				t.Fatal("changed ordinary kernel")
			}
		}
		_, body, ok := strings.Cut(code, ".visible .entry packed_indexed(")
		body, _, _ = strings.Cut(body, ".visible .entry")
		if !ok {
			t.Fatal("missing indexed packed kernel")
		}
		for _, want := range []string{`    .param .u32 kd_cols,
    .param .u64 kd_matrix_ids,
    .param .u32 kd_slots,
    .param .u32 kd_banks,
    .param .u32 kd_pitch0,
    .param .u32 kd_pitch1,
    .param .u32 kd_pitch2
)
.reqntid 128, 1, 1`,
			"mad.wide.u32 %base0, %selected, %pitch, %base0;", "mad.wide.u32 %base1, %selected, %pitch, %base1;",
			"mad.wide.u32 %base2, %extra, %pitch, %base2;", "mul.wide.u32 %offset, %extra, %rows;",
			"add.u64 %need, %wide, 7;", "shr.u64 %need, %need, 3;", "and.b32 %bits, %pitch, 15;",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q", want)
			}
		}
		if strings.Count(body, "setp.ne.and.u32 %p, %pitch, 0, %p;") != 3 {
			t.Fatal("missing size checks")
		}
		for _, part := range []string{
			"setp.ge.u32 %p, %extra, %slots;", "setp.ge.u64 %p, %row64, %wide;",
			"mul.wide.u32 %offset, %slots, %rows;", "ld.global.u32 %selected, [%matrix_ids];",
			"setp.ge.u32 %p, %selected, %banks;", "ld.param.u32 %pitch, [kd_pitch2];", "ld.global.u32 %u0,",
		} {
			var found bool
			_, body, found = strings.Cut(body, part)
			if !found {
				t.Fatalf("missing or misplaced guard %q", part)
			}
		}
	}
}

func TestIndexedRowEligibility(t *testing.T) {
	withScalar := strings.Replace(product, "x: []f32", "gain: f32, x: []f32", 1)
	withScalar = strings.Replace(withScalar, "y[row] = sum", "y[row] = sum * gain", 1)
	opt := ptx.Options{IndexedRows: true}
	code, err := ptx.EmitWithOptions(compile(t, withScalar), "sm_75", opt)
	if err != nil || !strings.Contains(code, ".entry dot_indexed(") || !strings.Contains(code, "kd_pitch2") || strings.Contains(code, "kd_pitch1") || strings.Contains(code, "kd_pitch3") {
		t.Fatalf("scalar or output got a stride: %v", err)
	}
	bias := strings.Replace(product, "x: []f32", "x: []f32, bias: []f32", 1)
	bias = strings.Replace(bias, "y[row] = sum", "y[row] = sum + bias[row]", 1)
	for _, src := range []string{
		strings.Replace(product, "@fastmath", "", 1),
		strings.Replace(strings.Replace(product, "m: []f32, ", "", 1), "m[i] * x[j]", "x[j] * x[j]", 1),
		transposeQ4, bias,
	} {
		mod := compile(t, src)
		base, err := ptx.Emit(mod, "sm_75")
		if err != nil {
			t.Fatal(err)
		}
		code, err := ptx.EmitWithOptions(mod, "sm_75", opt)
		if err != nil || base != code {
			t.Fatalf("unexpected indexed kernel: %v", err)
		}
	}
	collision := product + strings.Replace(packed, `@export("packed")`, `@export("dot_indexed")`, 1)
	if code, err := ptx.EmitWithOptions(compile(t, collision), "sm_75", opt); err == nil || code != "" {
		t.Fatal("accepted duplicate indexed entry")
	}
}
