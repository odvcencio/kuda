# Trace a studio scene with Kuda and Selena

This example is a path tracer: it follows light through a scene, on the CPU in
Kuda or on a GPU in Selena.
From the Kuda repository root, render a small reference image to a new directory.

```text
kuda run examples/selena/transport -- render dist/studio --draft --size 160 200 --samples 8
```

Open `dist/studio/image.png` for the display version. Use
`dist/studio/linear.exr` for compositing. The EXR retains the scene-linear
radiance, including values above 1. The PNG uses a filmic display curve.
Pass `--16` for 16 bits per channel or `--exposure 1` for one extra stop
in the PNG. Low sample counts give a noisy preview.

## Run directly on an Apple Silicon GPU

```text
kuda run examples/selena/dispatch
kuda run examples/selena/transport -- gpu dist/native --size 480 600 --samples 256 --bounces 6 --aperture 2.2 --16
```

The first command computes 67 running sums to check the device and the
partial last workgroup. The second builds geometry, compiles the Selena
shader, dispatches it through Metal and writes the EXR and PNG. Both use
Kuda's native Darwin arm64 runtime. Other platforms report
`selena.ComputeUnsupported`. You can still use `render` there.

For a small numerical check, retain the raw film with `--save-film`.

```text
kuda run examples/selena/transport -- gpu dist/test --draft --size 37 45 --samples 4 --save-film
kuda run examples/selena/transport -- compare dist/test/film.bin --draft --size 37 45 --samples 4
```

### Dispatch a kernel from your own program

Declare `uses /gpu:rw` on the entry point and compile a standalone compute
shader with `selena.CompileShader`. See the [running sums example](../examples/selena/dispatch/main.kd).

```kuda
let inputs: [1][]u8 = [input[..]]
let result = selena.DispatchCompute(&shader, inputs[..], output[..], 67, 3)
if result.err != 0 {
    eprintln("{}", selena.ComputeMessage(result.err))
    return result.err
}
```

Use one kernel, zero to seven read-only storage arrays, then one read-write
storage array. Bindings start at zero and every array is runtime-sized.
Supply complete elements in native Metal layout. The compiled
`shader.dispatch` records the entry name, workgroup width, number of bindings
and byte strides. A `vec3` occupies 16 bytes and a `mat3` occupies 48.
Zero bindings means the shader requires another host.

The final arguments specify the number of items and repeats. Always guard
the final partial workgroup in the kernel. The runtime copies the initial
output, keeps the buffers resident across repeats, and copies the result
back once after successful completion. On error, caller bytes stay unchanged.
For long integrations, keep each dispatch small. The studio automatically
splits the total sample count into equal batches.

## Change the geometry, light and material

The [studio](../examples/selena/transport/studio.kd) builds a fluted vessel
from a [subdivision cage](../examples/selena/limits/porcelain/porcelain.kd),
adds a stone plinth, brass trim, a circular opening and two emitting rectangles,
then builds a [triangle hierarchy](SELENA_BVH.md). Dimensions are millimetres.
The reported mesh error samples the displacement between the triangle vertices.
It is an estimate at the sampled points.

The [shader](../examples/selena/transport/path.sel) traces shadow rays and
reflected paths. Each hit samples a light and a mixture of diffuse and
[glossy reflection](SELENA_GGX.md). Both directions use the full mixture
density for [multiple importance sampling](SELENA_SAMPLING.md). Negative
slopes in `pigment` select anisotropic conductors. Positive slopes select
a dielectric over a tinted diffuse base. The speckles, veining and glaze
come from [procedural fields](SELENA_FRACTALS.md). The fog uses
[equiangular sampling](SELENA_VOLUME.md) along each ray segment. It spends
more samples near the selected point on the light and accounts for that
choice in the estimated radiance.

The [CPU integrator](../examples/selena/transport/reference.kd) uses
double precision and the same sample dimensions. Keep the [CPU materials](../examples/selena/transport/surfaces.kd)
in sync with the shader when comparing them. Moving a panel also changes
the area and coordinates used by `lampSample` and `lampPDF`.

| Option | Default | Effect |
| --- | --- | --- |
| `--size W H` | 256 × 320 | At most 4,096 per side and 1,800,000 pixels |
| `--samples N` | 4 | 1 to 4,096 per pixel in total for `render` or `gpu`, per dispatch for `pack` |
| `--bounces N` | 5 | 1 to 12 surface hits. Use 1 for direct lighting |
| `--fog RATE` | 0.00036 | Homogeneous extinction per mm with single scattering. Use 0 for clear air |
| `--aperture MM` | 1.4 | Lens radius. Use 0 for a pinhole |
| `--draft` | off | Coarser subdivision and displacement |

## Dispatch the shader from a GPU host

```text
kuda check examples/selena/transport/path.sel
kuda run examples/selena/transport -- pack dist/stage --size 320 400 --samples 2
```

The output directory contains `compute.wgsl`, `compute.metal`, `plan.json`
and four binary inputs. Use the `trace` kernel with 64 threads per group and
one thread per pixel, rounding the number of groups up. Every storage element
is a four-component 32-bit float vector. Preserve the packed bit patterns
of the hierarchy. Metal takes five additional 32-bit element counts at
slots 5 through 9. WebGPU uses the bound lengths in group 0.

| Binding | File or allocation | Layout |
| --- | --- | --- |
| 0 | `nodes.bin` | Two vectors per BVH node |
| 1 | `triangles.bin` | Three vectors per triangle, in leaf order |
| 2 | `corners.bin` | Three normals and their material identifiers per triangle, in the same order |
| 3 | `frame.bin` | Dimensions and counts, eye and angle, focus and lens radius, extinction |
| 4 | Writable film | One initially zero vector per pixel |

Repeat dispatches on the same film to accumulate samples. Synchronize before
the next read. Restart from zero after a change to the camera, scene or
integrator. The fourth component is an exact integer count up to 16,777,216.
Read the buffer as little-endian RGB sums and count, with the top row first.

After four dispatches of two samples, save the bytes to `dist/film.bin`.
Resolve them or replay the eight samples per pixel on the CPU.

```text
kuda run examples/selena/transport -- resolve dist/film.bin dist/print --size 320 400 --16
kuda run examples/selena/transport -- compare dist/film.bin --size 320 400 --samples 8
```

Use the same geometry and camera options for `compare`. The relative L1
error divides the sum of absolute channel errors by total CPU radiance.
The RMS and maximum are absolute linear channel errors. Paths can diverge
at silhouettes because the GPU uses single precision. The comparison
reports the measurements so you can choose a tolerance for your scene.
