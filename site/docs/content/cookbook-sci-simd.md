# Cookbook: zero-alloc scientific, AD & 3-way SIMD kernels

[[toc]]

This cookbook builds two complementary numeric packages with zero third-party dependencies:

1. **Interval enclosure, strided views & reverse-mode AD** ([`examples/sci_interval_ad/`](https://github.com/odvcencio/kuda/tree/main/examples/sci_interval_ad)) — compiles cleanly to native CPUs and freestanding zero-import `wasm32`.
2. **Portable 3-way SIMD kernel** ([`examples/verified_simd/`](https://github.com/odvcencio/kuda/tree/main/examples/verified_simd)) — compiles to native AVX2/NEON and freestanding `wasm32` `simd128` (`0xFD` ops) with bit-exact scalar parity and a proved `verify` invariant.

For the full `std.sci` API catalog and PTX GPU scripts, see [Scientific computing, autodiff, and ML kernels](/docs/scientific-and-ml).

## Part 1: intervals, views, and `GradTape64`

Separate the pure numeric kernel (`kernel.kd`, zero capabilities) from the CLI driver (`main.kd`, `/io/stdout:wo`). That way `kernel.kd` compiles directly to zero-import `wasm32` without any host stubs.

### Step 1: write the pure kernel (`kernel.kd`)

Mark every function `@deterministic` (disallowing `@fastmath` reorderings) and `@assert_fact(allocates == none)` (failing the build if any heap/arena allocation slips in):

```kuda no_check
// examples/sci_interval_ad/kernel.kd
pkg sci_interval_ad

import std.sci

@deterministic
@assert_fact(allocates == none)
func EncloseQuadratic(lo: f64, hi: f64, shift: f64) -> sci.Interval64 {
    let x = sci.IvRange(lo, hi)
    return sci.IvAdd(sci.IvSqr(x), sci.IvPoint(shift))
}

@deterministic
@assert_fact(allocates == none)
func TransposedEntry2x3(data: []f64, r: usize, c: usize) -> f64 {
    let m = sci.View2DMakeContig(2, 3)
    let mt = sci.View2DTranspose(m)
    return match sci.View2DGet(data, mt, r, c) {
        Result.Ok(v) => v,
        _ => 0.0,
    }
}

@deterministic
@assert_fact(allocates == none)
func QuadLossAndGrad(x: f64, y: f64) -> [3]f64 {
    // f(x, y) = x * y + x^2  =>  df/dx = y + 2*x,  df/dy = x
    var tape: sci.GradTape64
    sci.TapeInit(&mut tape)
    let vx = sci.TapeVar(&mut tape, x)
    let vy = sci.TapeVar(&mut tape, y)
    let prod = sci.TapeMul(&mut tape, vx, vy)
    let loss = sci.TapeAdd(&mut tape, prod, sci.TapeSqr(&mut tape, vx))
    sci.TapeBackward(&mut tape, loss)
    return [tape.val[loss], tape.grad[vx], tape.grad[vy]]
}
```

`View2DTranspose` swaps shape and strides without copying a single element. `GradTape64` records operations in a fixed-capacity buffer on the caller's stack and fails closed (`t.full = true`) if capacity is exceeded.

### Step 2: attach a `verify` proof beside production code

Place `verify` blocks in `main.kd` or a `*_verify.kd` file — never in `*_test.kd`, because directory `kuda verify` skips `*_test.kd` (flagged by lint rule `KD7021`):

```kuda no_check
// examples/sci_interval_ad/main.kd
func transpose_in_bounds(r: u64, c: u64) -> bool {
    return r >= 3 || c >= 2 || (c * 3 + r) < 6
}

verify "view2d_transpose_index_in_bounds"(r: u64, c: u64) {
    verify.invariant(transpose_in_bounds(r, c), "transposed 2x3 view offset must stay within 6 elements")
}
```

### Step 3: test, verify, run, and build `wasm32`

```sh
kuda test examples/sci_interval_ad
kuda verify examples/sci_interval_ad
kuda run examples/sci_interval_ad
kuda build --target=wasm32 examples/sci_interval_ad/kernel.kd /tmp/sci_kernel.wasm
```

Open the interactive version in the [Playground (`/playground?preset=sci-intervals-ad`)](/playground?preset=sci-intervals-ad).

## Part 2: portable 3-way SIMD (`native` + `wasm32` `simd128`)

:::note
As of `#631`, explicit `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` lower to freestanding `wasm32` `simd128` (`0xfd`) instructions alongside plain fixed-size elementwise `[M]f32` loops. Other vector shapes (`KD2410`), vector masks, integer vector division, and shuffle are rejected on `wasm32`. For compile-time MIR `@grad` autodiff, see [Portable GPU & autodiff](/docs/portable-gpu-and-autodiff).
:::

### Step 1: write the elementwise kernel and scalar reference

In `examples/verified_simd/main.kd`, both `MulAdd8` (fixed `[8]f32` globals exported for `wasm32`) and `MulAddScalar` (reference implementation) carry `@deterministic` and `@realtime(max_stack = 4KiB, alloc = 0)`:

```kuda
pkg main

const Width: usize = 8

var simd_a: [8]f32

var simd_b: [8]f32

var simd_out: [8]f32

@deterministic
@realtime(max_stack = 4KiB, alloc = 0)
func MulAddScalar(a: [8]f32, b: [8]f32, bias: f32) -> [8]f32 {
    var out: [8]f32
    for i in 0..Width {
        out[i] = a[i] * b[i] + bias
    }
    return out
}

@deterministic
@realtime(max_stack = 4KiB, alloc = 0)
@export("mul_add8")
func MulAdd8(bias: f32) {
    for i in 0..8 {
        simd_out[i] = simd_a[i] * simd_b[i] + bias
    }
}

func main() -> i32 {
    let a: [8]f32 = [1.0f32, 2.0f32, 3.0f32, 4.0f32, 5.0f32, 6.0f32, 7.0f32, 8.0f32]
    let b: [8]f32 = [0.5f32, 1.5f32, 2.5f32, 3.5f32, 0.5f32, 1.5f32, 2.5f32, 3.5f32]
    for i in 0..8 {
        simd_a[i] = a[i]
        simd_b[i] = b[i]
    }
    MulAdd8(2.0f32)
    let scalar = MulAddScalar(a, b, 2.0f32)
    for i in 0..8 {
        if math.f32_bits(simd_out[i]) != math.f32_bits(scalar[i]) {
            return 1
        }
    }
    return 0
}
```

Checking `math.f32_bits(...)` guarantees **bit-exact** equality (catching `-0.0` vs `+0.0` and FMA rounding drift).

### Step 2: prove batch window bounds with `verify`

```kuda no_check
// examples/verified_simd/main.kd
verify "simd_batch_window_stays_in_bounds"(start: u64, limit: u64, budget: u64) {
    var offset = start
    if offset > limit {
        offset = limit
    }
    var count = limit - offset
    if count > budget {
        count = budget
    }
    verify.invariant(offset + count <= limit, "SIMD batch window must never read past buffer end")
    verify.invariant(count <= budget, "SIMD batch must fit within register budget")
}
```

### Step 3: verify across native SIMD, scalar, and `wasm32`

```sh
kuda test examples/verified_simd
kuda verify examples/verified_simd
kuda build --simd=auto -o /tmp/vsimd_auto examples/verified_simd
kuda build --simd=scalar -o /tmp/vsimd_scalar examples/verified_simd
/tmp/vsimd_auto && /tmp/vsimd_scalar
kuda build --target=wasm32 examples/verified_simd/main.kd /tmp/verified_simd.wasm
```

Also inspect retained bounds checks and stack budget with `kuda facts examples/verified_simd`, and try the browser copy in [Playground preset `wasm-simd-kernel`](/playground?preset=wasm-simd-kernel).

## Troubleshooting checklist

| Symptom | Cause & fix |
| --- | --- |
| `kuda verify` misses your `verify` block | It sits inside `*_test.kd` (`KD7021`). Move it beside production code or into `*_verify.kd`. |
| `wasm32` build fails on `Vec<T, N>` | Only `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` lower to `simd128` (`#631`). Use one of those shapes or a fixed-size `[M]f32` loop. |
| `wasm32` build fails with host-import error | Separate pure math (`kernel.kd`, zero `uses`) from CLI `println` / `fs.*` code (`main.kd`). |
| `GradTape64` returns all zeros | Tape capacity (`TapeCap`) overflowed and `tape.full` latched `true`. Split the graph or check `!tape.full`. |
| `KD7015` / `KD7019` under `kuda lint --strict` | Replace `x = x + y` with `x += y`, and `var total: f32 = 0.0` with `var total: f32`. |

See [Verification](/docs/verification), [Profiling, cost facts, and replay](/docs/profiling-and-replay), and [Architectural invariants](/docs/architecture-invariants) for deeper coverage.
