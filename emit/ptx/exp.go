package ptx

import (
	"fmt"
	"strings"
)

// writeExp emits e^x = 2^n * 2^(x*log2(e)-n). Clamp the integral
// exponent to [-126,126] so its bit-constructed scale is always normal.
// Compute n+126 as floor(252 * clamp(x*c+0.5, 0, 1)), with c equal
// to log2(e)/252 rounded down to f32 (0x3bbb989d).
// The high and low parts of log2(e) keep the fractional bits for large x.
// Only the final multiply can produce a nonzero subnormal result.
func writeExp(out *strings.Builder, dst, src string) {
	fmt.Fprintf(out, `    {
        .reg .f32 %%expZ, %%expR, %%expPow;
        .reg .b32 %%expU, %%expN;
        fma.rn.sat.f32 %%expZ, %[1]s, 0f3BBB989D, 0f3F000000;
        mul.rm.f32 %%expZ, %%expZ, 0f437C0000;
        cvt.rmi.s32.f32 %%expU, %%expZ;
        add.s32 %%expN, %%expU, -126;
        cvt.rn.f32.s32 %%expZ, %%expN;
        neg.f32 %%expZ, %%expZ;
        fma.rn.f32 %%expR, %[1]s, 0f3FB8AA3B, %%expZ;
        fma.rn.f32 %%expR, %[1]s, 0f32A57060, %%expR;
        ex2.approx.ftz.f32 %%expR, %%expR;
        add.u32 %%expU, %%expU, 1;
        shl.b32 %%expU, %%expU, 23;
        mov.b32 %%expPow, %%expU;
        mul.rn.f32 %[2]s, %%expPow, %%expR;
    }
`, src, dst)
}
