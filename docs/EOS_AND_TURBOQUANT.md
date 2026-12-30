# Model inference: TurboQuant and GPU kernels

This page is for people who run machine learning models. Kuda has two things for them: `x.turboquant`, a small library that packs vectors into few bits, and scripts that write kernels for NVIDIA and Apple GPUs. The command `kuda eos` is gone: v0.11.0 is the last release that has it, and [the end of this page](#what-was-here-before) says what went with it.

## Pack vectors with x.turboquant

[TurboQuant](https://arxiv.org/abs/2504.19874) is a method that stores vectors, for example the key and value cache of a model, in a few bits for each number. The module has the basic steps of it. You supply the choice of codes and the rotation signs.

```kuda
pkg main

import x.turboquant

func main() uses /io/stdout:wo {
    let codes: [8]u8 = [3, 9, 15, 0, 7, 12, 1, 4]
    var packed: [4]u8
    let used = turboquant.Pack4bit(codes[..], packed[..])

    var back: [8]u8
    turboquant.Unpack4bit(packed[..], back[..], 8)

    println("{} codes in {} bytes, third code {}", codes.len, used, back[2])
}
```

This prints `8 codes in 4 bytes, third code 15`.

| Function | What it does |
| --- | --- |
| `Pack2bit`, `Pack3bit`, `Pack4bit` | Packs one code from each byte. Returns the bytes used, or 0 if the output is too small. |
| `Unpack2bit`, `Unpack3bit`, `Unpack4bit` | The reverse, for the number of codes that you give |
| `FwhtInplaceF32` | The fast Walsh-Hadamard transform, in place. The length must be a power of two; otherwise it does nothing. The result is not scaled. |
| `QjlSignDotU64` | The dot product of two vectors of signs, 64 signs in each number |
| `AdcScoreLut4bit` | The score of packed 4-bit codes against a table with 16 values for each position |
| `L2NormSqF32` | The sum of the squares |

All of them work on slices that you own, and none allocates.

## Write kernels for a GPU

There are two ways to PTX, the assembly language that NVIDIA drivers load:

- **Your own numeric function.** `kuda build --target=ptx maps.kd maps.ptx` compiles functions with `par for` over slices.
- **Ready kernels.** Programs in [`scripts/`](../scripts/) print PTX for the parts of a language model. They were written for Eos, a separate inference project.

```sh
kuda run scripts/ptx_turboquant.kd > turboquant.ptx
```

| Script | Kernels |
| --- | --- |
| `ptx_decode.kd` | Attention for one new token. Takes `64`, `128` or `both` for the head width: `kuda run scripts/ptx_decode.kd -- both`. |
| `ptx_prefill.kd` | Attention over the prompt |
| `ptx_projection.kd` | Projections with 32-bit, 8-bit and 4-bit weights |
| `ptx_q8.kd` | Projections with 8-bit weights, or 4-bit with `-- q4` |
| `ptx_rows.kd` | Projections for short prompts and separate decode slots |
| `ptx_tq3.kd` | Projections with 3-bit TurboQuant weights |
| `ptx_turboquant.kd` | A key and value cache in TurboQuant format |
| `ptx_readout.kd` | Experts, routing and the last layer |
| `ptx_paging.kd` | Loading of experts in turns |

For Apple GPUs, `ptx_rows.kd` prints Metal Shading Language when you give it `metal`, `metal-decoder` or `metal-glimmer`:

```sh
kuda run scripts/ptx_rows.kd -- metal-decoder > decoder.metal
```

[Shaders for Apple GPUs](NATIVE.md#shaders-for-apple-gpus) lists what each one prints. This repository does not compile or run these shaders.

[Native code](NATIVE.md) describes the entry points, their arguments and the tests, which need `ptxas` from NVIDIA.

`kuda mll-dir < model.mll` lists the sections of a model file in the MLL format.

## What was here before

`kuda eos`, which compiled `.eos` pipeline files, was removed in v0.12.0. So was the TurboQuant library in Go, with its quantizers and cache pages. `x.turboquant` has the basic steps only. `examples/score.eos` is a pipeline from that time, and nothing in this repository reads it. The old measurements are in [Benchmarks](../BENCHMARKS.md).
