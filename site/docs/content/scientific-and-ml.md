# Scientific computing, autodiff, and ML kernels

[[toc]]

[`std.sci`](/api/std.sci) provides zero-allocation, deterministic numerical building blocks that compile cleanly to native CPUs and freestanding `wasm32`: outward-rounded IEEE-754 interval arithmetic (`Interval64` / `Interval32`) with certified transcendentals (`IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, `IvPow`, `#713`), strided multidimensional views (`View2DF64` / `View2DF32` / `View3DF64`), fixed-capacity reverse-mode automatic differentiation (`GradTape64`), FFT/resampling/statistics, and TurboQuant vector quantization primitives. For compile-time MIR autodiff (`@grad`/`@grad_of`/`@value_and_grad`) and portable cross-GPU `@kernel` lowering (`--target=ptx|wgsl|metal|spirv`), see [Portable GPU & autodiff](/docs/portable-gpu-and-autodiff).

For a step-by-step walkthrough with tests and proofs, see the [Scientific & SIMD cookbook](/docs/cookbook-sci-simd) and [SIMD and math](/docs/simd-and-math).

## Outward-rounded intervals (`Interval64` and `Interval32`)

Interval arithmetic tracks guaranteed lower and upper bounds across floating-point operations using directed rounding (`NextDownF64`/`NextUpF64`, error-free transforms `TwoSum64`/`TwoProd64`, and rounded elementary helpers `AddDownF64`, `AddUpF64`, `MulDownF64`, `MulUpF64`, `DivDownF64`, `DivUpF64`, `SqrtDownF64`, `SqrtUpF64`):

- **Constructors & predicates:** `IvEmpty`, `IvEntire`, `IvPoint`, `IvRange`, `IvIsEmpty`, `IvContains`, `IvOverlaps`, `IvIsFinite`, `IvWidth`, `IvMid`, `IvRad`
- **Arithmetic & lattice ops:** `IvAdd`, `IvSub`, `IvNeg`, `IvAbs`, `IvMul`, `IvSqr`, `IvDiv`, `IvSqrt`, `IvHull`, `IvIntersect`
- **Certified transcendentals (`#713`):** `IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, `IvPow` (verified in `scripts/test_sci_intervals.kd` against 120-digit reference tables, including extrema crossings and `linux/arm64` cross-build checks)
- **Single-precision mirrors:** `Iv32Empty`, `Iv32Entire`, `Iv32Point`, `Iv32Range`, `Iv32IsEmpty`, `Iv32Add`, `Iv32Sub`, `Iv32Mul`, `Iv32Div`, `Iv32Sqrt`

Try the certified transcendentals interactively in [Playground preset `interval-transcendentals`](/playground?preset=interval-transcendentals) once presets ship.

Because outward rounding is computed purely in IEEE-754 arithmetic without touching global MXCSR/FPCR rounding-mode registers, bounds are identical across `amd64`, `arm64`, and `wasm32`.

## Strided views (`View2D` and `View3D`)

Views decouple shape, offset, and strides from flat caller-owned slices, so transpose and sub-matrix slicing copy zero bytes and check integer overflow on every index calculation (`SciErrBounds`, `SciErrOverflow`, `SciErrShape`):

- **`View2DF64` / `View2DF32`:** `View2DMake`, `View2DMakeContig`, `View2DIndex`, `View2DGet`, `View2DSet`, `View2DTranspose`, `View2DSlice`, `View2DMatMul` (and `View2DF32*` equivalents)
- **`View3DF64`:** `View3DF64Make`, `View3DF64MakeContig`, `View3DF64Index`, `View3DF64Get`, `View3DF64Set`, `View3DF64Slice`

## Reverse-mode autodiff (`GradTape64`)

`GradTape64` records scalar computation graphs inside a fixed-capacity buffer (`TapeCap`) with zero heap allocation. If a graph overflows capacity, `t.full` latches `true` and `TapeBackward` fails closed (zeroing gradients):

- **Lifecycle:** `TapeInit`, `TapeConst`, `TapeVar`, `TapeBackward`
- **Operators:** `TapeAdd`, `TapeSub`, `TapeMul`, `TapeDiv`, `TapeNeg`, `TapeSqrt`, `TapeSqr`, `TapeRelu`, `TapeDot`

Here is a combined example using intervals, a transposed 2×3 view, and reverse-mode autodiff:

```kuda
pkg main

import std.sci

func main() -> i32 uses /io/stdout:wo {
    let x = sci.IvRange(1.9, 2.1)
    let y = sci.IvAdd(sci.IvSqr(x), sci.IvPoint(1.0))

    let data: [6]f64 = [1.0, 2.0, 3.0, 4.0, 5.0, 6.0]
    let m = sci.View2DMakeContig(2, 3)
    let mt = sci.View2DTranspose(m)
    let entry = sci.View2DGet(data[..], mt, 2, 1) ?? 0.0

    var tape: sci.GradTape64
    sci.TapeInit(&mut tape)
    let vx = sci.TapeVar(&mut tape, 2.0)
    let vy = sci.TapeVar(&mut tape, 3.0)
    let prod = sci.TapeMul(&mut tape, vx, vy)
    let loss = sci.TapeAdd(&mut tape, prod, sci.TapeSqr(&mut tape, vx))
    sci.TapeBackward(&mut tape, loss)

    println("range=[{}, {}] contains(5.0)={}", y.lo, y.hi, sci.IvContains(y, 5.0))
    println("mt[2,1]={} loss={} dL/dx={} dL/dy={}", entry, tape.val[loss], tape.grad[vx], tape.grad[vy])
    return 0
}
```

Try it live in the [Playground (`/playground?preset=sci-intervals-ad`)](/playground?preset=sci-intervals-ad).

## FFT, signal processing, and compensated statistics

[`stdlib/sci.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/sci.kd) complements `sci_interval.kd` with classic numeric routines:

| Group | Functions |
| --- | --- |
| Linear & dual numbers | `TensorNumel2d`, `TensorOffset2d`, `DotF32Slice`, `AxpyF32Slice`, `DualAdd`, `DualMul`, `DotF64`, `SumF64`, `MeanF64`, `L2SqF64` |
| Geometry & numerically safe ops | `HypotF64`, `HypotF32`, `ModF64`, `RemainderF64`, `Normalize3`, `Cross3`, `Distance3`, `SmoothstepF64` |
| FFT & convolution | `FFT`, `IFFT`, `Convolve1D` |
| Resampling | `CatmullRomF64`, `ResampleLinear`, `ResampleCubic`, `ResampleSinc` |
| Compensated stats & order | `KahanSumF64`, `NeumaierSumF64`, `WelfordUpdate`, `VarianceF64`, `StdDevF64`, `QuantileF64`, `MedianF64` |

## TurboQuant vector quantization

[`stdlib/sci_turboquant.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/sci_turboquant.kd) provides zero-allocation primitives for [TurboQuant](https://arxiv.org/abs/2504.19874) low-bit KV-cache compression and scoring:

```kuda
pkg main

import std.sci

func main() uses /io/stdout:wo {
    let codes: [8]u8 = [3, 9, 15, 0, 7, 12, 1, 4]
    var packed: [4]u8
    let used = sci.Pack4bit(codes[..], packed[..])

    var back: [8]u8
    sci.Unpack4bit(packed[..], back[..], 8)

    println("{} codes in {} bytes, third code {}", codes.len, used, back[2])
}
```

```text
8 codes in 4 bytes, third code 15
```

| Function | Purpose |
| --- | --- |
| `Pack2bit`, `Pack3bit`, `Pack4bit` | Packs low-bit quantization codes into a caller buffer; returns bytes written or `0` if buffer is too small |
| `Unpack2bit`, `Unpack3bit`, `Unpack4bit` | Unpacks `dim` codes back into bytes |
| `FwhtInplaceF32` | In-place unnormalized Fast Walsh-Hadamard Transform for power-of-two slice lengths |
| `QjlSignDotU64` | Bipolar (`+1`/`-1`) dot product across 1-bit sign vectors packed into `u64` words |
| `AdcScoreLut4bit` | Prepared-query 4-bit Asymmetric Distance Computation lookup-table scorer |
| `L2NormSqF32` | Sum of squares for `[]f32` |

## NVIDIA PTX and Metal GPU kernels

Kuda supports two paths to NVIDIA PTX:

1. **Compile Kuda kernels directly:** `kuda build --target=ptx maps.kd maps.ptx` lowers numeric functions containing `par for` over slices into PTX assembly.
2. **Generate tuned LLM inference kernels:** Pure-Kuda scripts under [`scripts/`](https://github.com/odvcencio/kuda/tree/main/scripts) emit PTX for decode/prefill attention, quantized projections, TurboQuant caches, and expert paging:

```sh
kuda run scripts/ptx_turboquant.kd > turboquant.ptx
kuda run scripts/ptx_decode.kd -- both > decode.ptx
```

| Script | Kernels emitted |
| --- | --- |
| `ptx_decode.kd` | Single-token attention (`64`, `128`, or `both`) |
| `ptx_prefill.kd` | Prompt prefill attention |
| `ptx_projection.kd` | 32-bit, 8-bit, and 4-bit weight projections |
| `ptx_q8.kd` | 8-bit weight projections (or 4-bit with `-- q4`) |
| `ptx_rows.kd` | Short-prompt/decode row projections; pass `metal`, `metal-decoder`, or `metal-glimmer` for Apple Metal Shading Language |
| `ptx_tq3.kd` | 3-bit TurboQuant projections |
| `ptx_turboquant.kd` | TurboQuant KV cache kernels |
| `ptx_readout.kd` | MoE routing, experts, and final readout layer |
| `ptx_paging.kd` | Rotating expert paging kernels |

Inspect `.mll` model archives with `kuda mll-dir < model.mll`. Note that the repository does not compile or execute the emitted Metal shaders, and PTX verification requires NVIDIA's `ptxas`. The legacy `kuda eos` CLI subcommand was retired in an earlier release; `std.sci` holds the reusable primitives.

## Zero-import `wasm32` scientific builds

Pure `std.sci` kernels and fixed-size elementwise `[M]f32` loops compile directly to freestanding WebAssembly with zero host imports:

```sh
kuda build --target=wasm32 examples/sci_interval_ad/kernel.kd /tmp/sci_kernel.wasm
kuda build --target=wasm32 examples/verified_simd/main.kd /tmp/verified_simd.wasm
```

:::note
As of `#631`, explicit `Vec<f32, 4>`, `Vec<f64, 2>`, `Vec<i32, 4>`, and `Vec<u32, 4>` types lower directly to `wasm32` `simd128` (`0xfd`) instructions alongside plain fixed-size elementwise `[M]f32` loops (as in [verified_simd](/docs/cookbook-sci-simd) and [Playground preset `wasm-simd-kernel`](/playground?preset=wasm-simd-kernel)). Other vector shapes (`KD2410`), masks, integer vector division, and shuffle are rejected.
:::

See [docs/EOS_AND_TURBOQUANT.md](https://github.com/odvcencio/kuda/blob/main/docs/EOS_AND_TURBOQUANT.md) and [docs/NATIVE.md](https://github.com/odvcencio/kuda/blob/main/docs/NATIVE.md) for PTX entry-point conventions.
