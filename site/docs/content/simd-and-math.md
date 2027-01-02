# SIMD and math

[[toc]]

A vector holds several numbers, and one operator works on all of them. The compiler uses the vector instructions of the processor where it can.

```kuda
pkg main

func saxpy(a: f32, x: []f32, y: []mut f32) {
    let factor: Vec<f32, 4> = simd.splat(a)
    var i: usize = 0
    while i + 4 <= x.len && i + 4 <= y.len {
        let vx: Vec<f32, 4> = simd.load(x, i)
        let vy: Vec<f32, 4> = simd.load(y, i)
        simd.store(y, i, factor * vx + vy)
        i += 4
    }
    // The rest, one number at a time.
    while i < x.len && i < y.len {
        y[i] += a * x[i]
        i += 1
    }
}

func main() uses /io/stdout:wo {
    let x: [6]f32 = [1.0, 2.0, 3.0, 4.0, 5.0, 6.0]
    var y: [6]f32 = [10.0, 10.0, 10.0, 10.0, 10.0, 10.0]
    saxpy(2.0, x[..], y[..])
    println("first {}, last {}", y[0], y[5])
}
```

```text
first 12.000000, last 22.000000
```

`y = a * x + y` runs four numbers at a time here. The second loop takes the numbers that are left when the length is not a multiple of four.

## Vector types

`Vec<T, N>` has `N` numbers of the type `T`. `N` is a power of two from 2 to 64, and the whole vector has at most 64 bytes. So `Vec<f32, 4>`, `Vec<f64, 8>` and `Vec<u8, 64>` work.

Four types have a short name, for graphics and for bytes:

| Type | Holds | Size |
| --- | --- | --- |
| `vec4f` | 4 `f32` | 16 bytes |
| `vec4i` | 4 `i32` | 16 bytes |
| `vec16u8` | 16 `u8` | 16 bytes |
| `mat4f` | 4 columns of `vec4f` | 64 bytes |

A comparison of two vectors gives a `Mask<N>`: one `bool` for each number.

## What you can do with a vector

| Call | Result |
| --- | --- |
| `simd.splat(x)` | A vector with `x` in every place |
| `simd.make(1.0, 2.0, 3.0, 4.0)` | A vector with these numbers |
| `simd.load(xs, i)` | `N` numbers of a slice, from index `i` |
| `simd.store(xs, i, v)` | Writes the vector to a slice, from index `i` |
| `a + b`, `a - b`, `a * b`, `a / b`, `a > b` | Works on each place |
| `v[2]` | The number in place 2 |
| `simd.select(mask, a, b)` | From `a` where the mask is true, else from `b` |
| `simd.any(mask)`, `simd.all(mask)` | One `bool` |
| `simd.shuffle(a, b, [3u8, 2u8, 1u8, 0u8])` | A new order. The indexes are constants and count through `a` and then `b` |
| `simd.sat_add(a, b)`, `simd.sat_sub(a, b)` | Integers that stop at the limit of the type |
| `simd.reduce_add(v)`, `simd.reduce_min(v)`, `simd.reduce_max(v)` | One number |

```kuda
pkg main

func main() uses /io/stdout:wo {
    let a: Vec<u8, 16> = simd.splat(250)
    let b: Vec<u8, 16> = simd.splat(10)
    println("wraps to {}", simd.reduce_max(a + b))
    println("stops at {}", simd.reduce_max(simd.sat_add(a, b)))

    let v: vec4f = simd.make(1.0, 5.0, 3.0, 9.0)
    let limit: vec4f = simd.splat(4.0)
    let clipped = simd.select(v > limit, limit, v)
    println("sum {}", simd.reduce_add(clipped))
}
```

```text
wraps to 4
stops at 255
sum 12.000000
```

`simd.reduce_add` adds from the first place to the last, so it gives the same result as a loop.

A load or a store outside the slice stops the program, as an index does. `kuda verify` looks for such calls. The manual has [more calls](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#use-vector-values), for example to load only the places where a mask is true.

### When the build stops

| Code | Meaning |
| --- | --- |
| `KD2410` | The vector is too large, or its size is not a power of two |
| `KD2411` | The two vectors have different types or sizes |
| `KD2412` | An index of `shuffle` is not a constant or is too large |
| `KD2413` | `sat_add` or `sat_sub` on floating-point numbers |
| `KD2414` | `--simd` names something that this build does not have |

## 3-way SIMD and loop vectorization

Kuda emits native vector instructions across all three primary compute backends:

| Target | Vector instructions | What vectorizes |
| --- | --- | --- |
| `linux/amd64`, `windows/amd64` | SSE2 / AVX2 (`vzeroupper` after wide loops) | Explicit `Vec<T, N>`, fixed-trip and dynamic strip-mined `for i in 0..n` loops over `f32`, `f64`, `i32`, and `u32` |
| `linux/arm64`, `darwin/arm64` | NEON | Explicit `Vec<T, N>`, fixed-trip (`0..4`, `0..8`) and dynamic strip-mined `for i in 0..n` loops over `f32`, `f64`, `i32`, and `u32` |
| `wasm32` | `simd128` (`0xfd`) | `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` lowered to `v128`/`simd128`, plus elementwise `[M]f32` loops (`+`, `-`, `*`, `/`, scalar broadcasts, `math.sqrt`, in-place, scalar tail) |

On `amd64` and `arm64`, `-O2` (the default optimizing MIR compiler) automatically hoists loop-invariant address calculations and strip-mines dynamic `for i in 0..n` loops when accesses are non-aliasing (exact same-offset in-place reads/writes are allowed) and no bounds check remains inside the loop. Check what vectorized with `--proof-opt=count` or inspect `vectors` and `mir_fallback` per function in `kuda build --facts`:

```sh
kuda build --facts -o kernel kernel.kd
kuda build --proof-opt=count -o kernel kernel.kd
kuda build --simd=scalar -o kernel-scalar kernel.kd
```

Flags such as `--instrument`, `--tape`, `--pprof`, and `--fast` bypass MIR optimization; `mir_fallback` names the exact reason (`direct_flag`, `direct_vector`, or the MIR refusal reason). During MIR emission, the compiler automatically runs `mirAuditEmit` (`kudac/standalone/mir_verify.kd`) to verify the emitted representation.

On `wasm32`, `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` operations (`v128`) as well as plain elementwise `[M]f32` loops lower to `simd128` (`0xfd`) instructions with scalar tails where lengths are not multiples of the lane width. Other vector shapes, masks, integer division, and shuffle are rejected (`KD2410` for unsupported vector shapes).

## The same result every time

Two attributes say how exact floating-point code must be:

- `@deterministic` keeps every operation as you wrote it.
- `@fastmath` lets the compiler change the order of operations.

A function cannot have both (`KD2041`).

```kuda
pkg main

@deterministic
func energy(x: f64, y: f64) -> f64 {
    return x * x + y * y
}

func main() uses /io/stdout:wo {
    println("{}", energy(3.0, 4.0))
}
```

```text
25.000000
```

## Math functions

These are part of the language and need no import: `math.abs`, `math.min`, `math.max`, `math.sqrt`, `math.floor`, `math.ceil`, `math.round`, `math.round_even`, `math.trunc`, `math.copysign`, `math.hypot`, `math.exp`, `math.sin`, `math.cos`, `math.tan`, `math.asin`, `math.acos` and `math.atan2`.

`std.math` has the rest. Its functions are written in Kuda and need no C library. Each has a name for the type it works on, such as `ExpF64` and `ExpF32`:

```kuda
pkg main

import std.math

func main() uses /io/stdout:wo {
    println("exp   {}", math.ExpF64(2.0))
    println("log   {}", math.LogF64(10.0))
    println("atan2 {}", math.Atan2F64(1.0, 1.0))
    println("clamp {}", math.ClampF64(7.5, 0.0, 5.0))
}
```

```text
exp   7.389056
log   2.302585
atan2 0.785398
clamp 5.000000
```

| Group | Functions, each with `F32` and `F64` |
| --- | --- |
| Exponential | `Exp`, `Exp2`, `Expm1`, `Log`, `Log2`, `Log10`, `Log1p` |
| Angles | `Sin`, `Cos`, `Tan`, `SinCos`, `Atan2`, and `AtanF64` |
| Hyperbolic | `Sinh`, `Cosh`, `Tanh` |
| Rounding | `Floor`, `Ceil`, `Round`, `RoundEven`, `Trunc`, `Fract` |
| Range | `Clamp`, `Saturate`, `Lerp`, `Remap`, `Sign`, `CopySign` |
| Inside a number | `Ldexp`, `Frexp`, `NextAfter`, `Ulp`, `IsNaN`, `IsFinite`, `IsSubnormal`, `FlushSubnormal` |

The module has no arcsine and no arccosine: use the built-in ones. There is no power and no gamma function. For a positive `x`, `math.ExpF64(y * math.LogF64(x))` is `x` to the power `y`.

:::note
`FmaF64`, `SinPiF64`, `CosPiF64`, `SinTurnsF64` and their `F32` forms are in the source of `std.math`, but do not build yet (`KD2415`).
:::

## Statistics, signals, intervals and autodiff

`std.sci` works on slices that you own, so it allocates nothing and compiles for both native targets and zero-import `wasm32`:

```kuda
pkg main

import std.sci

func main() uses /io/stdout:wo {
    let xs: [5]f64 = [2.0, 4.0, 4.0, 5.0, 10.0]
    println("mean {}", sci.MeanF64(xs[..]))
    println("deviation {}", sci.StdDevF64(xs[..]))

    var re: [4]f64 = [1.0, 0.0, 0.0, 0.0]
    var im: [4]f64
    if sci.FFT(re[..], im[..]) {
        println("spectrum {} {}", re[0], re[3])
    }

    let iv = sci.IvRange(1.0, 2.0)
    let sq = sci.IvSqrt(iv)
    println("interval sqrt [1,2] -> [{:.6}, {:.6}]", sq.lo, sq.hi)
}
```

```text
mean 5.000000
deviation 2.683282
spectrum 1.000000 1.000000
interval sqrt [1,2] -> [1.000000, 1.414214]
```

Beyond Kahan/Neumaier sums, Welford variance, quantiles, dot products, FFT/IFFT, convolution, and resampling, `std.sci` includes:

- **Certified outward-rounded intervals (`Interval64`, `Interval32`)**: IEEE-style directed rounding helpers (`AddDownF64`/`AddUpF64`, `MulDownF64`/`MulUpF64`, `DivDownF64`/`DivUpF64`, `SqrtDownF64`/`SqrtUpF64`), error-free transforms (`TwoSum64`, `TwoProd64`), `Iv*`/`Iv32*` arithmetic, and `v0.26.0` certified transcendentals (`IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, `IvPow`, tested against 120-digit reference tables in `scripts/test_sci_intervals.kd`, `#713`).
- **Strided views (`View2DF64`, `View2DF32`, `View3DF64`)**: Bounds-checked indexing, transpose, slicing, and `View2DMatMul` without copying backing buffers.
- **Reverse-mode AD (`GradTape64` and `@grad`)**: Caller-owned runtime tape (`TapeInit`, `TapeVar`, `TapeConst`, `TapeAdd`, `TapeSub`, `TapeMul`, `TapeDiv`, `TapeSqrt`, `TapeSqr`, `TapeRelu`, `TapeDot`, `TapeBackward`) plus compile-time MIR `@grad` / `@grad_of` / `@value_and_grad` (`#670`) — see [Portable GPU & autodiff](/docs/portable-gpu-and-autodiff).
- **TurboQuant primitives** (formerly `x.turboquant`): `FwhtInplaceF32`, `Pack2bit`/`Pack3bit`/`Pack4bit`, `Unpack*`, `QjlSignDotU64`, and `AdcScoreLut4bit` for compact vector search.

The [standard library](/docs/stdlib#stdsci) chapter and [`/api/std.sci`](/api/std.sci) list every function.
