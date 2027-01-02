# Portable GPU kernels and MIR autodiff

[[toc]]

Kuda `v0.26.0` brings two compile-time numeric pipelines directly into the core compiler with zero external dependencies:

1. **Portable cross-GPU `@kernel` lowering** (`--target=ptx|wgsl|metal|spirv`) from one pure pointwise Kuda function, with native CPU scalar reference execution from the exact same `.kd` file.
2. **Compile-time MIR reverse-mode automatic differentiation** via `@grad`, `@grad_of(f, ...)`, and `@value_and_grad(f, ...)`, compatible with `@realtime(alloc = 0)` and zero heap allocation.

## Part 1: portable cross-GPU `@kernel`

Annotate a pure pointwise function containing a single `par for` loop with `@kernel`, then compile the same source file to NVIDIA PTX, WebGPU WGSL, Apple Metal Shading Language, or Vulkan 1.3 binary SPIR-V:

```kuda no_check
// Compile with --target=ptx, --target=wgsl, --target=metal, or --target=spirv.
pkg abik

@kernel
func saxpy_u(a: []f32, x: []f32, scale: f32, bias: u32, out: []mut f32) {
    par for i in 0..out.len {
        out[i] = a[i] * scale + x[i] + (if bias != 0u32 { 1.0f32 } else { 0.0f32 })
    }
}
```

```sh
kuda build --target=ptx   saxpy.kd saxpy.ptx
kuda build --target=wgsl  saxpy.kd saxpy.wgsl
kuda build --target=metal saxpy.kd saxpy.metal
kuda build --target=spirv saxpy.kd saxpy.spv
```

### Target comparison and runtime ABI parity

All four backends are tested together in `scripts/test_kudac_kernel.kd`, including deterministic binary SPIR-V validation (magic `0x07230203`, version `1.3`, generator `0x4b554441`, `OpEntryPoint`, `LocalSize` 64, ordered logical layout) and NaN-preserving `min`/`max`/`!=` semantics:

| Target | Output format | Runtime ABI layout (`#714`) | BF16 (`u16` slices) |
| --- | --- | --- | --- |
| `ptx` | PTX 6.5 (`sm_75`+) | Buffer pointers and scalar params in declaration order, followed by one `u32 elements` parameter | Supported |
| `wgsl` | WebGPU compute shader | Storage bindings + uniform struct | Fails closed |
| `metal` | Metal Shading Language | Buffers at `buffer(0..S-1)`, `uint` lengths at `buffer(S..2S-1)`, packed `_Params` struct at `buffer(2S)` (`runtime/darwin_metal.kd`) | Supported (`uint16_t` stride-2 slices) |
| `spirv` | Vulkan 1.3 binary SPIR-V | Storage buffers at `set=0, binding=0..S-1`, optional `Uniform` params at `set=0, binding=S` (`runtime/linux_vulkan.kd`) | Fails closed |

For example, for `saxpy_u` above (`S = 3` slice parameters: `a`, `x`, `out`):

- **SPIR-V** places the three storage buffers at bindings `0`, `1`, `2` and the `Uniform` parameter block at `set = 0, binding = 3`.
- **Metal** emits `b0`, `b1`, `b2` at `buffer(0..2)`, `n0`, `n1`, `n2` at `buffer(3..5)`, and `constant kuda_k0_Params& params [[buffer(6)]]`.

### Constraints and fail-closed validation

The `@kernel` lowerer (`kudac/emit_kernel.kd`) rejects invalid kernels cleanly with exit code `1` and an explicit diagnostic:

- **Buffer cap:** On `wgsl`, `metal`, and `spirv`, at most 8 slice parameters per kernel (9-buffer kernels fail closed on those three targets; `ptx` returns before that check).
- **Reserved names:** Kernel names colliding with backend keywords (`filter`, `arrayLength`, `target`, `macro`, `resource`, `bitcast`) are rejected across `ptx`, `wgsl`, `metal`, and `spirv`.
- **BF16 portability:** `math.bf16_bits` / `math.bf16_from_bits` on `[]u16` slices build on `ptx` and `metal` and fail closed on `wgsl` and `spirv`.
- **CPU scalar reference parity:** The exact same `.kd` file executes on the native CPU (when called from `main`) as a scalar reference for checking outputs before GPU deployment.

### Honest verification status

Automated tests (`scripts/test_kudac_kernel.kd`) verify code generation, SPIR-V binary structure (`spirv-val`/`naga`-compatible layout), Metal/Vulkan ABI binding slots (`#714`), CPU scalar parity, and fail-closed rejection. **Physical GPU silicon dispatch parity** across live NVIDIA CUDA, AMD/Intel/Apple Vulkan, WebGPU, and Metal hardware has **not** yet been run in CI for `@kernel` outputs.

## Part 2: compile-time MIR reverse-mode autodiff (`@grad`)

Unlike `std.sci.GradTape64` (which records operations onto a fixed-capacity runtime tape), `@grad` synthesizes exact reverse-mode derivatives **at compile time directly on MIR SSA**. There is no tape buffer, no dynamic allocation, and no runtime graph traversal.

### Basic usage: `@grad_of` and `@value_and_grad`

Mark a pure floating-point function with `@grad`, then evaluate its gradient with `@grad_of(fn, args...)` or both primal value and gradient in one shared forward pass with `@value_and_grad(fn, args...)`:

```kuda
pkg main

@grad
func loss(x: f64, y: f64) -> f64 {
    return (x * x + y) / (x + y * y + 1.0)
}

@grad
func huber(x: f64, d: f64) -> f64 {
    let ax = math.abs(x)
    if ax <= d {
        return 0.5 * x * x
    } else {
        return d * (ax - 0.5 * d)
    }
}

@realtime(max_stack = 4KiB, alloc = 0)
func step_grad(x: f64, y: f64) -> (f64, f64) {
    return @grad_of(loss, x, y)
}

func main() uses /io/stdout:wo {
    let (v, g) = @value_and_grad(loss, 1.7, 0.8)
    let (gx, gy) = g
    println("loss={:.6} dL/dx={:.6} dL/dy={:.6}", v, gx, gy)

    let (hx, hd) = @grad_of(huber, -2.5, 1.0)
    println("huber d/dx={:.3} d/dd={:.3}", hx, hd)

    let (rx, ry) = step_grad(1.7, 0.8)
    println("realtime ok: {} {}", rx, ry)
}
```

For a 1-argument `@grad` function, `@grad_of(f, x)` returns a single `f32` or `f64`, and `@value_and_grad(f, x)` returns `(f64, f64)` (or `(f32, f32)`). For arity `2..8`, the gradient is a tuple matching the parameter count.

### Supported fragment

Exercised by `scripts/test_kudac_grad.kd` against central finite differences (`< 1e-8` for `f64`, `< 1e-3` for `f32`), `std.sci.GradTape64`, outward-rounded `std.sci.Interval64` enclosures, and `--mir=verify`:

| Feature | Support |
| --- | --- |
| Scalar types | `f32` and `f64` (including `f32` ↔ `f64` casts) |
| Arity | `1` through `8` floating-point parameters |
| Elementary ops | `+`, `-`, `*`, `/`, negation, `math.sqrt`, `math.abs`, `math.hypot`, `math.sin`, `math.cos`, `math.exp`, `math.tan` |
| Control flow | DAG multi-block `if` / `else`, short-circuit `&&`, materialized `bool` conditions (no NaN leak on untaken branches like guarded `sqrt`) |
| Composition | Nested `@grad` calls (1-arg and multi-arg) reusing synthesized VJPs, with cycle detection |
| Zero-alloc / realtime | Compatible with `@realtime(max_stack = 4KiB, alloc = 0)` — `kuda facts` reports zero allocation |
| Shared forward pass | `@value_and_grad` computes the primal output and gradient together |
| Validation | Invalid signatures, `uses` clauses, non-float parameters/returns, recursion cycles, and unsupported bodies fail closed with **`KD2602`** |

### Choosing between `@grad`, `GradTape64`, and `Dual64`

| Tool | Runs | Best for |
| --- | --- | --- |
| `@grad` / `@grad_of` / `@value_and_grad` | Compile-time MIR SSA | Low-arity (`1..8`) pure `f32`/`f64` functions, `@realtime(alloc = 0)` control loops, nested pure loss terms |
| `std.sci.GradTape64` | Runtime fixed-capacity tape | Dynamic loops, larger graphs, or freestanding `wasm32` where you control tape capacity (`TapeCap`) |
| `std.sci.Dual64` | Forward-mode struct | Directional derivatives and verifying reverse-mode gradients against exact forward-mode tangents |

Try the interactive `@grad` walkthrough in the [Playground (`/playground?preset=grad-autodiff`)](/playground?preset=grad-autodiff) once presets ship, and see [Scientific & ML kernels](/docs/scientific-and-ml) and [SIMD and math](/docs/simd-and-math) for `std.sci` and `Vec<T, N>`.
