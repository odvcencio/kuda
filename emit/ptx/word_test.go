package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const wordMaps = `pkg bits

@export("eos_copy_words")
func copy_words(x: []u32, out: []mut u32) {
    par for i in 0..out.len {
        out[i] = x[i]
    }
}

@export("eos_fill_words")
func fill_words(dst: []mut u32, bits: u32) {
    par for i in 0..dst.len {
        dst[i] = bits
    }
}

@export("replace_bits")
func replace_bits(src: []u32, mask: u32, dst: []mut u32, bits: u32) {
    par for i in 0..dst.len {
        let kept = src[i] & mask
        dst[i] = kept | bits
    }
}

@export("tag")
func tag(x: []f32, values: []mut u32, mask: u32) {
    par for i in 0..values.len {
        var v: u32 = 0u32
        if x[i] > 0.0f32 {
            v = values[i] ^ mask
        } else {
            v = 0xffffffffu32
        }
        values[i] = v
    }
}
`

func TestWordMaps(t *testing.T) {
	mod := compile(t, wordMaps)
	for _, opt := range []bool{false, true} {
		if opt {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		for _, target := range []string{"sm_75", "sm_80", "sm_120"} {
			text, err := ptx.EmitWithGroups(mod, target, 32)
			if err != nil {
				t.Fatal(err)
			}
			entries := strings.Split(text, ".visible .entry ")[1:]
			if len(entries) != 8 {
				t.Fatalf("got %d entries", len(entries))
			}
			for _, entry := range entries {
				guard := strings.Index(entry, "setp.ge.u64 %p, %index, %limit;")
				store := strings.Index(entry, "st.global.u32 ")
				if guard < 0 || store <= guard || strings.Contains(entry, "cvt.rn.f32.u32") || strings.Contains(entry, "st.global.f32") {
					t.Fatalf("expected guarded bitwise store in %s", entry)
				}
			}
			for _, tc := range []struct {
				i    int
				want []string
			}{
				{1, []string{"eos_copy_words_grouped(", "kd_jobs[768]", "ld.global.u32"}},
				{2, []string{".param .u32 kd_arg1,", "ld.param.u32 %word0, [kd_arg1]", "st.global.u32 [%base0], %word0"}},
				{3, []string{"kd_jobs[512]", "ld.param.u32 %word0, [%task+8]", "ld.param.u32 %n, [%task+12]"}},
				{5, []string{"kd_jobs[1024]", "ld.param.u32 %word1, [%task+24]", "and.b32", "or.b32"}},
				{7, []string{"ld.global.f32", "setp.gt.f32", "xor.b32", "4294967295"}},
			} {
				for _, w := range tc.want {
					if !strings.Contains(entries[tc.i], w) {
						t.Errorf("entry %d missing %q", tc.i, w)
					}
				}
			}
			assemble(t, target, text)
		}
	}
}

func TestWrappingWordMaps(t *testing.T) {
	mod := compile(t, `pkg counters

@export("eos_advance")
func advance(counter: []mut u32) {
    par for i in 0..counter.len {
        counter[i] = counter[i] + 1u32
    }
}

@export("roll")
func roll(input: []u32, stride: u32, pad: u32, output: []mut u32) {
    par for i in 0..output.len {
        let next = (input[i] + pad) * stride
        output[i] = (next - 1u32) ^ pad
    }
}`)
	for _, optimized := range []bool{false, true} {
		if optimized {
			ir.OptimizeModule(mod, ir.OptOptions{})
		}
		text, err := ptx.EmitWithGroups(mod, "sm_75", 5)
		if err != nil {
			t.Fatal(err)
		}
		entries := strings.Split(text, ".visible .entry ")[1:]
		if len(entries) != 4 {
			t.Fatalf("got %d entries", len(entries))
		}
		for i, entry := range entries {
			want := []string{"setp.ge.u64 %p, %index, %limit;", "ld.global.u32 %word", "add.u32 %word"}
			if i >= 2 {
				want = append(want, "mul.lo.u32 %word", "sub.u32 %word", "xor.b32 %word")
			}
			want = append(want, "st.global.u32 ")
			tail := entry
			for _, op := range want {
				var found bool
				_, tail, found = strings.Cut(tail, op)
				if !found {
					t.Fatalf("missing or misplaced %q in %s", op, entry)
				}
			}
		}
	}
}

func TestWordMultiplyByPowerOfTwo(t *testing.T) {
	const src = `pkg multiply
@export("scale")
func scale(x: []u32, out: []mut u32) {
    par for i in 0..out.len {
        out[i] = PRODUCT
    }
}`
	for _, tc := range []struct{ multiplier, shift string }{{"2u32", "1"}, {"0x80000000u32", "31"}} {
		for _, product := range []string{"x[i] * " + tc.multiplier, tc.multiplier + " * x[i]"} {
			mod := compile(t, strings.Replace(src, "PRODUCT", product, 1))
			for _, optimized := range []bool{false, true} {
				if optimized {
					ir.OptimizeModule(mod, ir.OptOptions{})
				}
				code, err := ptx.EmitWithGroups(mod, "sm_75", 5)
				if err != nil {
					t.Fatalf("%s optimized=%t: %v", product, optimized, err)
				}
				for _, entry := range strings.Split(code, ".visible .entry ")[1:] {
					if optimized {
						_, tail, ok := strings.Cut(entry, "shl.b32 %word")
						if !ok || !strings.HasSuffix(strings.SplitN(tail, "\n", 2)[0], ", "+tc.shift+";") {
							t.Fatalf("expected shift %s for %s in %s", tc.shift, product, entry)
						}
					} else if !strings.Contains(entry, "mul.lo.u32 %word") {
						t.Fatalf("expected multiply for %s in %s", product, entry)
					}
				}
			}
		}
	}
}

func TestRejectUnsupportedWordMaps(t *testing.T) {
	for _, c := range []struct{ from, to, want string }{
		{"out[i] = x[i]", "out[i] = x[0]", "loop index"},
		{"src[i] & mask", "src[i] % mask", "unsupported u32 operator"},
		{"src[i] & mask", "src[i] / mask", "unsupported u32 operator"},
		{"src[i] & mask", "src[i] >> mask", "unsupported u32 operator"},
		{"src[i] & mask", "src[i] << mask", "constant u32 left shift"},
		{"src[i] & mask", "src[i] << 32u32", "constant u32 left shift"},
	} {
		mod := compile(t, strings.Replace(wordMaps, c.from, c.to, 1))
		if text, err := ptx.EmitWithGroups(mod, "sm_80", 4); err == nil || !strings.Contains(err.Error(), c.want) || text != "" {
			t.Errorf("%s: %v", c.to, err)
		}
	}
}

func TestRejectMismatchedScalarRegisters(t *testing.T) {
	// Emission is also callable directly on MIR. Mismatched scalar
	// declarations must not change a bitwise store into a conversion.
	const src = `pkg words
@export("fill_values")
func fill(dst: []mut u32, value: u32) {
    par for i in 0..dst.len { dst[i] = value }
}
`
	for _, tc := range []struct {
		use  string
		decl ir.Type
	}{{"u32", ir.TyF32}, {"f32", ir.TyU32}} {
		mod := compile(t, strings.ReplaceAll(src, "u32", tc.use))
		mod.Funcs[0].Params[1].Type = tc.decl
		if text, err := ptx.EmitWithGroups(mod, "sm_75", 5); err == nil || !strings.Contains(err.Error(), "declared as") || text != "" {
			t.Fatalf("declared %s, used %s: %v", tc.decl, tc.use, err)
		}
	}
}
