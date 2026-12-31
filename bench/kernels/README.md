# Compare CPU kernels

Build two executables with the same compiler and run them on the same machine.

```sh
dist/kuda build -O2 --cpu=native --facts -o dist/kernels bench/kernels
dist/kuda build -O2 --cpu=native --simd=scalar -o dist/kernels-scalar bench/kernels
dist/kernels
dist/kernels-scalar
```

Each row prints the workload name, median elapsed nanoseconds for one batch and a checksum. Each batch runs 64 passes over 4,096 elements. The program warms up once, measures 21 batches with the monotonic clock and checks each result against a fixed reference. Initialization, sorting and printing happen outside the timed intervals.

| Workload | Operation |
| --- | --- |
| transform | Apply one row of an affine transform to eight points at a time |
| spring | Advance damped springs from the same starting state |
| mix | Blend two audio buffers |
| rle | Encode byte runs as count and value pairs |
| decimal | Parse eight-digit fields from validated ASCII input |
| histogram | Count byte values in 256 bins |
| pack4 | Pack the low four bits of each code with `std.sci` |
| adc4 | Score four-bit codes using per-dimension lookup tables, alternating even and odd lengths |
| attributes | Gather indexed floats with two disabled lanes per group and sum them in order |

Alternate the run order when comparing builds. `--simd=scalar` isolates vector code generation. To measure library changes, build this same source with both compiler versions and their bundled libraries. The [scene benchmark](../scene3d/RESULTS.md) measures the full CPU frame and checks complete output buffers.
