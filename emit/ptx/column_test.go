package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const transposeQ4 = `pkg transpose

@fastmath
@export("eos_q4_transpose")
func q4_transpose(packed: []u32, scales: []f32, x: []f32, out: []mut f32) {
    par for row in 0..out.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let i = j * out.len + row
            let q = packed[i / 8]
            let shift = ((i % 8) as u32) * 4u32
            let v = (((q >> shift) & 15u32) as f32) - 8.0f32
            let xs = x[j] * scales[i / 64]
            sum = sum + v * xs
        }
        out[row] = sum
    }
}
`

func columnEntry(t *testing.T, code, name string) string {
	t.Helper()
	_, suffix, ok := strings.Cut(code, ".visible .entry eos_q4_transpose"+name+"(")
	if !ok {
		t.Fatalf("missing entry %q", name)
	}
	entry, _, _ := strings.Cut(suffix, ".visible .entry ")
	return entry
}

func TestSplitPackedColumns(t *testing.T) {
	mod := compile(t, transposeQ4)
	for _, opt := range []bool{false, true} {
		if opt {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		ordinary, err := ptx.Emit(mod, "sm_75")
		if err != nil || strings.Count(ordinary, ".visible .entry ") != 1 {
			t.Fatalf("ordinary: %v", err)
		}
		options := ptx.Options{SplitRows: true, BlockRows: true, Groups: 2}
		code, err := ptx.EmitWithOptions(mod, "sm_75", options)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(code, ordinary) || strings.Count(code, ".visible .entry ") != 8 {
			t.Fatal("expected direct, grouped and block entries plus four column entries")
		}
		again, err := ptx.EmitWithOptions(mod, "sm_75", options)
		if err != nil || code != again {
			t.Fatal("split emission changed the input module or emitted unstable PTX")
		}
		for _, suffix := range []string{"", "_grouped", "_block", "_block_grouped", "_parts", "_tile4"} {
			entry := columnEntry(t, code, suffix)
			for _, need := range []string{
				"mul.wide.u32 %offset, %j, %rows;\n    add.u64 %offset, %offset, %row64;\n    shr.u64 %offset, %offset, 3;",
				"shr.u64 %offset, %offset, 6;", "and.b32 %u1, %u1, 7;", "shr.u32 %u3, %u0, %u2;",
			} {
				if !strings.Contains(entry, need) {
					t.Fatalf("%s: missing %q", suffix, need)
				}
			}
		}
		for _, suffix := range []string{"_parts", "_parts8"} {
			entry := columnEntry(t, code, suffix)
			for _, need := range []string{".reqntid 256, 1, 1", "mov.u32 %job, %ctaid.z;", "setp.gt.u32 %p, %parts, 256;",
				"setp.gt.u64 %p, %wide, 4611686018427387903;", "@%skip bra kd_reduce;", "setp.le.u32 %p, %left, %step;",
				"mad.wide.u32 %wide, %part, %rows, %row64;"} {
				if !strings.Contains(entry, need) {
					t.Fatalf("%s: missing %q", suffix, need)
				}
			}
			if strings.Count(entry, "bar.sync 0;") != 1 || strings.Index(entry, "bar.sync 0;") > strings.Index(entry, "@%skip bra kd_end;") {
				t.Fatalf("%s: masked lanes must reach the barrier", suffix)
			}
		}
		short := columnEntry(t, code, "_tile4")
		for _, need := range []string{".reqntid 128, 1, 1", "kd_sums[512]", "setp.gt.u32 %p, %parts, 1;", "mov.u32 %j, %warp;", "mov.u32 %step, 4;", "mad.wide.u32 %row64, %block, 32, %wide;"} {
			if !strings.Contains(short, need) {
				t.Fatalf("short tile: missing %q", need)
			}
		}
		if strings.Count(short, "ld.shared.f32") != 3 || strings.Count(short, "bar.sync 0;") != 1 || strings.Count(short, "st.global.f32") != 1 {
			t.Fatal("short tile must combine four warp sums into one output")
		}
		packed := columnEntry(t, code, "_parts8")
		if strings.Count(packed, "ld.global.u32") != 1 || strings.Count(packed, "ld.global.f32") != 2 ||
			strings.Count(packed, "sub.rn.f32") != 8 || strings.Contains(packed, "cvt.rn.f32.u32") {
			t.Fatal("each lane must unpack eight centered values from one shared word, scale and vector load")
		}
		if !strings.Contains(packed, "and.b32 %left, %rows, 7;") || !strings.Contains(packed, "mad.wide.u32 %row64, %block, 256, %wide;") ||
			!strings.Contains(packed, "and.b64 %wide, %dst, 15;") || strings.Count(packed, "st.global.v4.f32") != 2 || strings.Count(packed, "st.global.f32") != 8 {
			t.Fatal("packed launch must check row width and support both aligned and unaligned f32 views")
		}
		finish := columnEntry(t, code, "_finish")
		for _, need := range []string{".reqntid 128, 1, 1", "setp.eq.u32 %p, %parts, 0;", "setp.gt.u32 %p, %parts, 256;", "shl.b64 %stride, %wide, 2;", "add.u64 %in, %in, %stride;"} {
			if !strings.Contains(finish, need) {
				t.Fatalf("finish: missing %q", need)
			}
		}
	}
}

func TestSplitColumnEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, old, replacement string
		split, pack            bool
	}{
		{"ordered", "@fastmath", "", false, false},
		{"post_map", "= sum\n", "= sum * 2.0f32\n", false, false},
		{"row_major", "j * out.len + row", "row * x.len + j", false, false},
		{"row_offsets", "i % 8", "(row * x.len + j) % 8", true, false},
		{"smaller_group", "i / 64", "i / 2", true, false},
		{"mixed_layout", "scales[i / 64]", "scales[(row * x.len + j) / 64]", true, false},
		{"masked_shift", "((i % 8) as u32) * 4u32", "q & 31u32", true, true},
		{"scalar", "scales: []f32", "factor: f32, scales: []f32", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(transposeQ4, tc.old, tc.replacement, 1)
			if tc.name == "scalar" {
				src = strings.Replace(src, "v * xs", "v * xs * factor", 1)
			}
			if src == transposeQ4 {
				t.Fatal("fixture did not change")
			}
			code, err := ptx.EmitWithOptions(compile(t, src), "sm_75", ptx.Options{SplitRows: true})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(code, "transpose_tile4(") != tc.split || strings.Contains(code, "transpose_parts(") != tc.split || strings.Contains(code, "transpose_finish(") != tc.split ||
				strings.Contains(code, "transpose_parts8(") != tc.pack {
				t.Fatal("unexpected split entries")
			}
		})
	}
}

func TestRejectUnprovenColumnShifts(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"variable", "q >> shift", "q >> q"},
		{"past_end", "* 4u32", "* 5u32"},
		{"wrapped_product", "* 4u32", "* 2147483648u32"},
		{"bad_mask", "((i % 8) as u32) * 4u32", "q & 32u32"},
		{"non_power", "i % 8", "i % 7"},
		{"too_wide", "i % 8", "i % 64"},
		{"group_offset", "i % 8", "(i / 8) % 8"},
		{"vector_offset", "i % 8", "j % 8"},
		{"divisor", "i / 8", "i / 3"},
		{"nested", "i / 8", "(i / 2) / 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(transposeQ4, tc.old, tc.replacement, 1)
			mod := compile(t, src)
			for _, opt := range []bool{false, true} {
				if opt {
					ir.OptimizeModule(mod, ir.OptOptions{})
				}
				if code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true}); err == nil || code != "" {
					t.Fatalf("expected rejection (optimized=%v), got %v", opt, err)
				}
			}
		})
	}
}

func TestPackedColumnMIRTypes(t *testing.T) {
	for name, change := range map[string]func(*ir.Binary, *ir.Binary, *ir.Binary){
		"group divisor": func(group, mod, mul *ir.Binary) { group.Right.(*ir.ConstInt).Ty = ir.TyF32 },
		"narrow divisor": func(group, mod, mul *ir.Binary) {
			group.Right = &ir.ConstInt{Ty: ir.TyU8, Val: 256}
		},
		"group base":  func(group, mod, mul *ir.Binary) { group.Left.(*ir.LocalGet).Ty = ir.TyU32 },
		"modulus":     func(group, mod, mul *ir.Binary) { mod.Right.(*ir.ConstInt).Ty = ir.TyF32 },
		"field index": func(group, mod, mul *ir.Binary) { mod.Left.(*ir.LocalGet).Ty = ir.TyU32 },
		"multiplier":  func(group, mod, mul *ir.Binary) { mul.Right.(*ir.ConstInt).Ty = ir.TyF32 },
	} {
		t.Run(name, func(t *testing.T) {
			module := compile(t, transposeQ4)
			inner := module.Funcs[0].Body[0].(*ir.ForRange).Body[1].(*ir.ForRange)
			group := inner.Body[1].(*ir.LocalSet).Val.(*ir.IndexGet).Index.(*ir.Binary)
			mul := inner.Body[2].(*ir.LocalSet).Val.(*ir.Binary)
			mod := mul.Left.(*ir.Cast).Src.(*ir.Binary)
			change(group, mod, mul)
			if code, err := ptx.EmitWithOptions(module, "sm_75", ptx.Options{SplitRows: true}); err == nil || code != "" {
				t.Fatal("accepted malformed MIR")
			}
		})
	}
}

func TestColumnEntryCollision(t *testing.T) {
	for _, suffix := range []string{"_tile4", "_parts", "_parts8", "_finish"} {
		mod := compile(t, transposeQ4+`
@export("eos_q4_transpose`+suffix+`")
func other(x: []mut u32) {
    par for i in 0..x.len { x[i] = 0u32 }
}
`)
		if _, err := ptx.Emit(mod, "sm_75"); err != nil {
			t.Fatal(err)
		}
		code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true})
		if err == nil || code != "" || !strings.Contains(err.Error(), "duplicate entry name") {
			t.Fatalf("unexpected collision result for %q: %v", suffix, err)
		}
	}
}

func TestColumnLiterals(t *testing.T) {
	check := func(t *testing.T, src string) {
		t.Helper()
		mod := compile(t, src)
		for _, opt := range []bool{false, true} {
			if opt {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			if _, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{SplitRows: true}); err != nil {
				t.Fatalf("optimized=%v: %v", opt, err)
			}
		}
	}
	for _, suffix := range []string{"", "u8", "u16", "u32", "u64", "usize", "i32"} {
		t.Run("index_"+suffix, func(t *testing.T) {
			// A suffixed literal retains its own integer type. The matrix
			// index and the result of the division are still usize.
			check(t, product+strings.Replace(packed, "i / 8", "i / 8"+suffix, 1))
			col := strings.Replace(transposeQ4, "i / 8", "i / 8"+suffix, 1)
			check(t, strings.Replace(col, "i % 8", "i % 8"+suffix, 1))
		})
	}
	for name, replacement := range map[string]string{
		"masked_zero":  "q & 0u32",
		"folded_zero":  "0u32",
		"left_factor":  "4u32 * ((i % 8) as u32)",
		"typed_factor": "((i % 8) as u32) * 4usize",
		"left_mask":    "31u32 & q",
	} {
		t.Run(name, func(t *testing.T) {
			check(t, strings.Replace(transposeQ4, "((i % 8) as u32) * 4u32", replacement, 1))
		})
	}
}

// Pin the summation order for clients matching an existing four-warp
// reduction. Each warp walks every fourth column in increasing order.
func TestShortColumnOrder(t *testing.T) {
	src := strings.Replace(product, "row * x.len + j", "j * y.len + row", 1)
	code, err := ptx.EmitWithOptions(compile(t, src), "sm_75", ptx.Options{SplitRows: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(code, "dot_parts8(") {
		t.Fatal("unpacked matrix must use scalar loads")
	}
	_, entry, ok := strings.Cut(code, ".visible .entry dot_tile4(")
	if !ok {
		t.Fatal("missing four-warp column entry")
	}
	entry, _, _ = strings.Cut(entry, ".visible .entry ")
	for _, op := range []string{
		"setp.gt.u32 %p, %parts, 1;", "setp.ge.u32 %p, %job, 1;",
		"@%skip bra kd_reduce;", "mov.u32 %j, %warp;", "mov.u32 %step, 4;",
		"@%p bra kd_reduce;", "kd_col:", "mul.rn.f32", "add.rn.f32 %sum, %sum,",
		"setp.le.u32 %p, %left, %step;", "add.u32 %j, %j, %step;", "kd_reduce:",
		"bar.sync 0;", "@%skip bra kd_end;",
		"[%sharedAddr+128]", "add.rn.f32 %acc0, %acc0, %other;",
		"[%sharedAddr+256]", "add.rn.f32 %acc0, %acc0, %other;",
		"[%sharedAddr+384]", "add.rn.f32 %acc0, %acc0, %other;", "st.global.f32",
	} {
		_, entry, ok = strings.Cut(entry, op)
		if !ok {
			t.Fatalf("missing or out of order: %q", op)
		}
	}
}
