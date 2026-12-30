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

## Turn vector instructions off

The compiler uses SSE2 on amd64 and NEON on arm64. To compare with plain instructions, build with `--simd=scalar`. The results are the same.

```sh
kuda build --simd=scalar -o kernel kernel.kd
```

Vectors build for native programs. The target `wasm32` does not take them, so write a plain loop there.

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

## Statistics, signals and matrices

`std.sci` works on slices that you own, so it allocates nothing:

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
}
```

```text
mean 5.000000
deviation 2.683282
spectrum 1.000000 1.000000
```

It has sums that lose little precision, mean, variance, median and quantiles, dot products, FFT and its inverse, convolution, resampling, and small vectors. The [standard library](/docs/stdlib) chapter lists every function.
