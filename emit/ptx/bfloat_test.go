package ptx_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/ptx"
	"github.com/odvcencio/kuda/ir"
)

const bfloatRow = `pkg rows
@fastmath
@export("product")
func product(m: []u16, x: []u16, y: []mut f32) {
    par for row in 0..y.len {
        var sum: f32 = 0.0f32
        for j in 0..x.len {
            let bits = m[row * x.len + j]
            let expanded = (bits as u32) << 16u32
            let a = math.f32_from_bits(expanded)
            let b = math.f32_from_bits((x[j] as u32) << 16u32)
            sum = sum + a * b
        }
        y[row] = sum
    }
}
`

func TestBFloatRowLoads(t *testing.T) {
	for _, fast := range []bool{false, true} {
		src, want := bfloatRow, 4
		if !fast {
			src = strings.Replace(src, "@fastmath", "", 1)
			want = 2
		}
		mod := compile(t, src)
		for _, optimize := range []bool{false, true} {
			if optimize {
				ir.OptimizeModule(mod, ir.OptOptions{})
			}
			code, err := ptx.EmitWithOptions(mod, "sm_75", ptx.Options{BlockRows: true, Groups: 5})
			if err != nil {
				t.Fatal(err)
			}
			entries := strings.Split(code, ".visible .entry ")[1:]
			if len(entries) != want {
				t.Fatalf("got %d entries, want %d", len(entries), want)
			}
			for _, entry := range entries {
				for _, part := range []string{"mul.lo.u64 %offset, %flat, 2;", "mad.wide.u32 %addr1, %j, 2, %base1;"} {
					if !strings.Contains(entry, part) {
						t.Errorf("missing %s", part)
					}
				}
				for _, op := range []string{"ld.global.u16 %u", "shl.b32 %u", "mov.b32 %f"} {
					if strings.Count(entry, op) != 2 {
						t.Errorf("want two %s instructions", op)
					}
				}
				if strings.Contains(entry, "ld.global.u32") || strings.Contains(entry, "cvt.rn.f32.u32") {
					t.Fatal("expected exact 16-bit loads and a bit cast")
				}
			}
			assemble(t, "sm_75", code)
		}
	}
}

func TestRowShiftCountTypes(t *testing.T) {
	// A shift count may use a different integer type from its operand.
	for _, suffix := range []string{"", "u8", "u16", "u32", "u64", "usize"} {
		src := strings.ReplaceAll(bfloatRow, "16u32", "16"+suffix)
		src += strings.ReplaceAll(packed, ">> 4u32", ">> 4"+suffix)
		code, err := ptx.Emit(compile(t, src), "sm_75")
		if err != nil {
			t.Fatalf("count suffix %q: %v", suffix, err)
		}
		// A warp-index shift is independent of the packed payload.
		_, payload, ok := strings.Cut(code, "shr.u32 %u")
		if !strings.Contains(code, "shl.b32 %u") || !ok || !strings.HasSuffix(strings.SplitN(payload, "\n", 2)[0], ", 4;") {
			t.Fatalf("missing shift for count suffix %q", suffix)
		}
	}
}

func TestRowBitsAndNumericConversion(t *testing.T) {
	src := strings.Replace(product, "m: []f32", "m: []u32", 1)
	src = strings.Replace(src, "m[i] * x[j]", "(math.f32_from_bits(m[i]) + (m[i] as f32)) * x[j]", 1)
	code, err := ptx.Emit(compile(t, src), "sm_75")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"ld.global.u32", "mov.b32 %f", "cvt.rn.f32.u32"} {
		if strings.Count(code, op) != 1 {
			t.Fatalf("expected one %s", op)
		}
	}
	assemble(t, "sm_75", code)
}

func TestRejectInvalidBFloatLoads(t *testing.T) {
	for _, tc := range []string{"wide_load", "wrong_local", "wrong_cast", "missing_cast_input", "missing_bits", "big_shift", "variable_shift"} {
		t.Run(tc, func(t *testing.T) {
			mod := compile(t, bfloatRow)
			body := mod.Funcs[0].Body[0].(*ir.ForRange).Body[1].(*ir.ForRange).Body
			get := body[0].(*ir.LocalSet).Val.(*ir.IndexGet)
			shift := body[1].(*ir.LocalSet).Val.(*ir.Binary)
			cast := shift.Left.(*ir.Cast)
			bits := body[2].(*ir.LocalSet).Val.(*ir.MathUnary)
			switch tc {
			case "wide_load":
				mod.Funcs[0].Params[0].Type.Elem = &ir.TyU32
			case "wrong_local":
				cast.Src.(*ir.LocalGet).Ty = ir.TyU32
			case "wrong_cast":
				cast.Src = get.Index
			case "missing_cast_input":
				cast.Src = nil
			case "missing_bits":
				bits.Arg = nil
			case "big_shift":
				shift.Right.(*ir.ConstInt).Val = 32
			case "variable_shift":
				shift.Right = shift.Left
			}
			if code, err := ptx.EmitWithGroups(mod, "sm_75", 5); err == nil || code != "" {
				t.Fatalf("accepted %s", tc)
			}
		})
	}
}
