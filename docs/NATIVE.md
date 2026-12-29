# Build native programs with the Kuda distribution

From an unpacked Linux distribution, run the compiler directly.

```sh
sha256sum -c SHA256SUMS
./bin/kuda version
./bin/kuda run --target=native examples/hello_cell.kd
./bin/kuda run --target=native --no-cache examples/workspace_demo
./bin/kuda run --target=native examples/wc_script.kd -- README.md
./bin/kuda run --target=native --no-cache examples/kdgrep -- revision BUILD
```

The first program prints `HELLO_KUDA_TIER1_CELL` and `15069632`. The second
uses sibling files, generics, derived JSON serialization and an embedded
standard library import. The last two programs count lines and bytes and
find the exact compiler revision in the distribution. Arguments after
`--` go to the program. Add the absolute path of `bin` to your `PATH` to run
`kuda` from another directory. You can also copy the single compiler executable.

The standalone compiler accepts up to 32 parameters per function. A method
receiver counts as one parameter. A longer signature produces `KD2415`.

To choose a value, write `let n = if ready { 1 } else { 0 }`. The condition
must be a boolean. Each arm supplies one expression, and only the selected arm
runs. Arms must match types without silent narrowing (`KD2402`), and a
read-only arm keeps the result read-only (`KD3005`).

## Cross-compile from one compiler

```sh
./bin/kuda build --target=native --platform=all --attest -o apps/ examples/hello_cell.kd
(cd apps && sha256sum -c SHA256SUMS)
app=apps/hello_cell-linux-amd64
./bin/kuda verify-receipt "$app" "$app.slsa.json" --sbom "$app.cdx.json"
```

Omit `--platform` to select the host. Use a comma-separated list such as
`--platform=linux/arm64,darwin/arm64,windows/amd64` to select a subset.
`--cc=native` also selects the direct backend for `kuda build`.

| System | CPUs | Format | System services |
| --- | --- | --- | --- |
| Linux | amd64, arm64 | ELF64 | Linux system calls |
| FreeBSD | amd64, arm64 | ELF64 | FreeBSD system calls |
| macOS | amd64, arm64 | Mach-O 64 | dyld, libSystem and Darwin system calls |
| Windows | amd64, arm64 | PE32+ console | Kernel32 |

The compiler lowers typed MIR to machine code and writes the executable
in memory. It runs the binary audit before saving or launching the result.
It needs no Go, C, JavaScript, assembler, linker or SDK installation for this
path. The macOS signature is ad hoc. Distribution through an app store
can require additional signing.

Each image has a `.kdreceipt.json` file with the target platform, SHA-256
digest, wire layouts and per-function code and stack measurements. A
cross-build writes `SHA256SUMS` alongside the executables. Use
`--proof-opt` to record proven check eliminations. The usual manifest
capability checks and `build --locked` checks apply to projects.

## Convert BF16 storage

`math.bf16_from_bits(word)` expands a `u16` to `f32` exactly.
`math.bf16_bits(value)` packs `f32` as `u16` with round-to-nearest-even
and quiets NaNs while retaining their sign and upper payload. See the
[PTX map example](../kudac/standalone/README.md#use-bf16-storage-with-fp32-arithmetic)
for the same operations on GPU buffers.

## Use a pen or tablet with the standalone package compiler

On Windows amd64, pass at least 271 integers to `window.poll` for Windows
Ink. During pen contact, element 270 is 2 and element 269 is the pressure
from 0 to 1024. A device without a pressure reading reports full pressure.
Element 260 uses bit 0 for contact, bit 1 for the barrel switch and bit 5
for the eraser. Existing 269-element callers still receive mouse events.

`os.local_ipv4` takes a mutable byte slice and returns the number of
complete eight-byte entries written. Each entry contains four address
bytes and four mask bytes in network order. This requires UDP bind
permission. `os.random` fills a byte slice from the system's random
source on every platform. It requires `/rand:ro` in the `uses` row of
`main`. Handle its error before you use the bytes.

On Windows call `window.paste_text` with a mutable byte slice only when
the user chooses Paste. This requires `/window:rw` and a focused window.
The result is the number of UTF-8 bytes copied, excluding the terminator.
It returns zero for empty or unavailable text, invalid UTF-16, an inactive
window or a buffer too small for the entire text. Other targets return zero.

Use `--platform=ios-simulator/arm64` or `--platform=ios/arm64` for a
UIKit executable. Include it in an app bundle with the matching
Info.plist and sign the bundle for the chosen destination. See
`scripts/testdata/ios_tablet.kd` for a minimal program.

Call `window.launch(width,height)` from main. UIKit calls the package's
zero-argument `frame()` on the display link. Declare `/window:rw` in main.
`window.touches` fills 24 integers, six per contact. These hold logical
x and y, the initial press, continued contact, pressure on a 1024-point
scale and device kind (1 for touch, 2 for Pencil). The result is false
while inactive. `window.tile` places or updates a native label by index
(0 through 95). `window.picture` shows a single encoded image beneath
the labels. An empty byte slice hides it.

With `/net:rw`, the iOS runtime supports one numeric IPv4 UDP socket.
Use `net.udp_bind`, `net.udp_send_to`, `net.udp_recv_from` with timeout
zero and `net.close`. Include the local network usage description in
your app bundle when connecting to another device.

## Read arguments and files

Use `os.argc()` and `os.argv(i)` for command-line arguments. The first
argument is the program name. Windows converts its wide command line to
UTF-8. An out-of-range index returns an empty string. A successful
`main() -> !i32` supplies the process exit code. A failure returns its
error code.

`fs.read_file` reads a file into a caller-owned arena. A regular file
larger than the available aligned space returns error 12. Both sample
tools reserve 64 KiB. Use `str.split_line` for a borrowed line without
the CR or LF terminator. `fs.exists`, `fs.open_ro`, `fs.read_file` and `fs.write_file`
accept paths of 1 to 4,095 bytes without embedded NULs. The host may
impose a shorter limit. Windows expects UTF-8 paths.

Use `fs.open_ro` and `fs.pread` to read part of a file into existing
storage. `fs.fsize(fd)?` returns the file length in bytes. A read may
return fewer bytes than requested. With a nonempty destination, zero
bytes means end of file.

```kuda
pkg header
func main() ! uses /fs:ro, /io/stdout:wo {
    let fd = fs.open_ro(os.argv(1))?
    defer fs.close(fd)
    var header: [16]u8
    let n = fs.pread(fd, 0, header[..])?
    print(header[0..n])
}
```

Offsets run from zero through `0x7fffffffffffffff`. Each call performs
one read at that offset. A Windows executable supports 1,024 simultaneous
file descriptors and reads up to 1 GiB per call. Unix uses the process
descriptor limit. Close each descriptor once and discard its number.

In an infallible function, a failed `?` runs pending cleanup and traps
with exit code 70. Use a fallible entry point to return the error code.

Use `@budget(disk_write = 4KiB)` to cap writes during a call, including
nested calls and deferred cleanup. The strictest active ceiling applies.
`@budget(disk_write = 0B)` denies every nonempty write.

`disk.set_write_budget` sets a separate process-wide limit. Passing
`0B` clears that limit and leaves function ceilings in effect.
`disk.bytes_written()` counts actual bytes written across calls, including
partial writes. Entering a function or changing a limit keeps the count.
A write that exceeds the remaining budget returns error 28 before opening
the file, preserving its contents.

## Index typed storage

The direct backend accepts a pointer derived from the address of a
typed object, including an immutable copy of that pointer. For example,
`let p = (&value) as *u8` gives access to the object's bytes. Use
`(&mut value) as *mut u8` to write them. The compiler computes the
number of complete elements that fit in the original object. An
out-of-range index traps with exit code 70.

For buffers passed into a function, use a slice. A raw pointer parameter
carries no byte length, so the direct backend rejects indexing it.

## Choose a backend

The direct backend is experimental. It supports single-threaded programs
with integer and floating-point arithmetic, function calls, branches,
loops, arrays, slices, records, enum matches, borrowing, bounded arenas,
error propagation, cleanup and standard stream I/O. A checked `par for`
runs as one contiguous chunk on one worker. The receipt records this
schedule. The compiler reports unsupported operations. For example,
programs using channels, durable tasks, arbitrary external calls or the full Plan 9 service
runtime currently need a different target. Direct builds never retry with
a different compiler. Test executables on the target operating system before
deploying them.

`--target=bin` remains the default (renamed from `--target=c23` in `v0.12.0`).
`--cc=portable` uses the Go toolchain. The `gopkg`, `wasm32`, `js` and
`ptx` emitters remain individually selectable. Their execution environments
and dependency requirements differ.

### Generate CUDA decode kernels

Generate PTX for a single query token with a dense float32 KV cache.
This standalone KudaScript program specializes register use and unrolls
the head dimensions. It accepts `64`, `128` or `both`.

```sh
kuda run scripts/ptx_decode.kd -- both > decode.ptx
kuda build --target=native -o ./emit-decode scripts/ptx_decode.kd
kuda run scripts/test_ptx_decode.kd -- ./emit-decode "$(command -v ptxas)"
```

For Q8 projection after width-128 attention, use `kd_attention_q8_128`
in place of `kd_attention_128`. Prepend two device pointers to the same
argument list. `QX` receives `128 × nq` signed bytes in head order and
`XS` receives `2 × nq` float32 scales. Each group of 64 values shares its
maximum absolute value divided by 127. Zero groups have zero scale and
codes. The entry also writes the ordinary float output. Consume the packed
values on the same stream without a separate quantization launch.

Omit the final argument to test the generator without the CUDA toolkit.
The PTX targets SM 7.5 and later. Launch the following two entries in
order on the same stream. Use one-dimensional grids and blocks, with
`grid.y = grid.z = block.y = block.z = 1` for both launches. Substitute
the head width for `D`. Pointers
are 64-bit device addresses. All arrays use contiguous row-major storage.
Pass counts as unsigned 32-bit values. Use the same device pointer to a
zero-based 32-bit position for both launches, including during graph replay.

1. Launch `kd_rope_cache_D` with 128 threads and `ceil((nq + nk) / 4)`
   blocks. Pass Q, K, V, key cache, value cache, Q weights, K weights,
   cosine table, sine table, position, `nq`, `nk`, cache capacity and
   a positive float32 RMS epsilon in that order. Q has `nq` heads and
   K and V have `nk` heads. Each head spans D floats. A null weight
   pointer skips that normalization. Otherwise provide D weights shared
   across heads. Both rotary tables have D/2 floats per position and
   use split-half rotation. The kernel rotates Q in place and stores
   rotated K and original V at the current position.
2. Launch `kd_attention_D` with 256 threads and exactly `nq` blocks.
   Pass Q, key cache, value cache, output, position, `nq / nk`, `nk`,
   cache capacity, float32 attention scale and window length. Output
   has Q's shape. Zero window means full history. A positive window
   counts the current token. Eight warps accumulate partial softmax
   results and combine them without allocating a score buffer. Each warp
   loads eight visible key and value rows together, then consumes them
   in order. The warp reads any remaining rows one at a time. This uses
   the same cache layout and needs no extra device allocation.

Use disjoint buffers. Each cache holds `capacity × nk × D` floats, with
all earlier visible positions initialized. Require positive `nq` and
`nk`, `nq` divisible by `nk`, `nq + nk` and capacity at most 2³¹−1,
and `nk × D × 4` bytes fitting in 32 bits. Both entries skip positions
outside the capacity. The caller advances the position. Follow the same
stream ordering when updating it.

Keep inputs, dot products, scaled scores, RMS sums of squares and
unnormalized weighted value sums within the finite float32 range.
Check intermediate magnitudes as well as the final result. For example,
two values of `2e38` with equal scores overflow their sum before division.
The parallel reductions, approximate reciprocal square root and
exponential can produce small differences from a serial reference.

For chunked prefill the same module provides `kd_append_D`. Use the
arguments for `kd_rope_cache_D`, replacing the position pointer with
two unsigned 32-bit values, the starting position and token count `T`.
Use `T × ceil((nq + nk) / 4)` blocks of 128 threads. Q, K and V have
a leading token dimension. Q is updated in place. The kernel fuses
optional per-head RMS normalization, rotary embedding and dense cache
writes. It rejects chunks beyond capacity. Both head strides in bytes
must fit in 32 bits. Launch it before prefill attention on the same stream.

### Generate CUDA prefill attention

For a prompt or a chunk of an existing sequence, generate both head
widths in one module. On Linux AMD64, use the Kuda-written compiler to
build the generator. The test compares its output with `kuda run`.
Omit the last argument to skip the assembler check.

```sh
./bin/kudac build --target=native --platform=linux/amd64 scripts/ptx_prefill.kd ./emit-prefill
./emit-prefill > prefill.ptx
kuda run scripts/test_ptx_prefill.kd -- "$(command -v kuda)" ./emit-prefill "$(command -v ptxas)"
```

Launch `kd_prefill_64` or `kd_prefill_128` on SM 7.5 or later with
128 threads and `ceil(T / 4) × nq` blocks. Use one-dimensional grids
and blocks. Each block shares key and value loads across four adjacent
queries of one head, applying the causal mask and window for each query.

1. Prepare rotated queries in `[T, nq, D]` order. Append the rotated keys
   and the values to the dense caches before launching attention on the
   same stream. Both caches use `[capacity, nk, D]` order.
2. Pass the four 64-bit device addresses for queries, key cache, value
   cache and output, then `start`, `T`, `nq`, `nk`, `capacity`, the float32
   scale and the window length. All counts and positions are unsigned
   32-bit integers. The output is a separate buffer with the query shape.
3. Set `start` to the number of cached tokens before this chunk. A zero
   window includes all visible history. A positive window includes the
   current token. If the chunk exceeds capacity, no output is written.

Use the same contiguous, disjoint float32 buffers, head grouping and
finite arithmetic limits as for decode. Both `nq × D × 4` and `nk × D × 4`
must fit in 32 bits. Keep the block count and cache capacity at or below
2³¹−1. Initialize every visible cache row.

### Generate Tensor Core and Q8 projections

Build these two standalone generators with the Kuda-written compiler on
Linux AMD64. Run the test from the repository root. You can omit the
last argument if the CUDA assembler is unavailable.

```sh
./bin/kudac build --target=native --platform=linux/amd64 scripts/ptx_projection.kd ./emit-projection
./bin/kudac build --target=native --platform=linux/amd64 scripts/ptx_q8.kd ./emit-q8
./emit-projection > projection.ptx
./emit-q8 > q8.ptx
kuda run scripts/test_ptx_projection.kd -- "$(command -v kuda)" ./emit-projection ./emit-q8 "$(command -v ptxas)"
```

Use one-dimensional launches, disjoint contiguous row-major buffers
and 64-bit device pointers. Counts are positive 32-bit integers at most
2³¹−1. Keep the grid and total output row count within that limit too.
Use 16-byte aligned buffers and an input width `K` divisible by 64.
Keep inputs and FP32 intermediates finite, including the RMS sum of
squares and dot products. Weights have one row per output. Each Q4 byte holds the low code
first, with zero at code 8. Q8 uses signed bytes. Both have one float32
scale per group of 64 consecutive weights in each row.

**Tensor Core prefill** requires SM 8.0 or later. Pick `kd_tc_FORMAT_TILE`
where `FORMAT` is `q4`, `q8` or `f32` and `TILE` is 32 or 64. Pass the input,
weights, scales (null for F32), optional bias, output, token count `T`,
output width `N` and `K`. Require `N` divisible by 16. The kernel computes
`X[T,K] × W[N,K]ᵀ + bias[N]`. Inputs, bias and outputs are float32.
Dequantization multiplies in float32 before conversion to float16 for
matrix multiplication with float32 accumulation. Keep the converted
operands in float16 range. Launch `4 × TILE` threads per block and
`ceil(T / TILE) × ceil(N / TILE)` blocks. The last tile only writes
valid rows and columns.

**Q8 decode** requires SM 7.5 or later. Launch 128 threads and one
warp per output row unless specified below. Use float32 for activations
and results except where indicated. Bias pointers may be null.

- `kd_q8_quant` takes input, signed byte output, scale output and `K`.
  Launch one warp per group of 64 values. The scale is max absolute
  value divided by 127. Groups whose scale rounds to zero produce zeros.
  For a positive scale whose reciprocal overflows, the kernel divides
  directly by the scale.
- `kd_q8_add_norm` takes residual, delta, RMS weights, normalized output,
  signed byte output, scale output, `K` and positive float32 epsilon.
  Launch one block of 256 threads. It updates the residual in place.
- `kd_q8_mv` and `kd_q8_mv4` take weights, scales, input, bias, output,
  output rows, `K` and group size 64. The second variant sums four
  groups of four products per lane for compatibility with large GEMVs.
- `kd_q8_qkv` takes three (weight, scale, bias) triples in Q, K, V order,
  input, three output pointers in the same order, Q rows, KV rows, `K`
  and group size 64. Launch for Q rows plus twice KV rows.
- `kd_q8_gate` takes gate weights, gate scales, up weights, up scales,
  input, output, output rows, `K` and group size 64. It computes SwiGLU.
- For quantized activations use `kd_q8_dp4a`, `kd_q8_qkv_dp4a` or
  `kd_q8_gate_dp4a`. Replace the input argument with the signed byte
  input and its scales, then omit the trailing group size.

### Expert sums, speech, embeddings and Selena textures

Use `kuda run scripts/ptx_readout.kd` for expert caching, routing,
projection and readout on SM 7.5 or later. The module exports 19
kernels. Keep element counts within signed 32-bit range. Pass device
pointers before the 32-bit dimensions except for the final control
pointer in `kd_q4_decode_plan`.

- `kd_expert_sum4` takes expert rows, coefficients, output, optional
  shared-expert bias, width and row count. Use 32 threads per block
  and one thread per four columns. The width must be divisible by four.
  Align the rows, output and optional bias to 16 bytes. Experts contribute
  in input order. A count of zero returns the bias or zeros.
- `kd_q4_page_plan` uses one 256-thread block to choose slots across
  layers in least-recently-used order. Pass four device buffers (state,
  route IDs, output slots, fill requests) followed by capacity, layer,
  expert count, route count, top-k and reset. Use 32-bit words throughout.
  State needs `2 * capacity + 1` words. Set reset to one for a new cache
  and after any error. Otherwise reuse the same state and resident banks
  in stream order. Capacity is 1 to 8192, layer is 0 to 65534 and each
  layer has up to 256 experts. Route count must be a positive multiple
  of top-k, at most 512 and no larger than capacity. Supply token-major
  IDs and reserve one output slot per route. The first fill word is the
  number of missing pages, or `0xffffffff` on invalid input. Reserve
  one extra word per route. Each request uses the high 16 bits for the
  slot and the low 16 bits for the expert ID. Finish all fills before
  consuming slots. Reset if a fill fails.
- `kuda run scripts/ptx_readout.kd -- segmented` emits the optional
  `kd_q4_segmented_page_plan` and `kd_q4_segmented_decode_plan` kernels.
  They use the corresponding planner arguments and need
  `2 * capacity + 2` state words. Reset on first use and after any error.
  Use the same policy for both kernels sharing a directory. New pages
  enter a probationary list. Reuse promotes a page to the protected
  list, which demotes its oldest page when full. At least 512 slots or
  one eighth of capacity, whichever is larger, stay available for
  probationary pages. At 512 slots or fewer the whole cache is
  probationary. This policy favors reuse across scans of other experts.
- `kd_q4_decode_plan` takes the page planner arguments followed by
  a pointer to a mapped, pinned host control area. Set both count and
  top-k to eight. Use a single 256-thread block and issue layers in
  strictly increasing order within one token. Clear all 128 control
  bytes before the token, after the previous stream and worker finish.
  A hit-only layer leaves the host control area untouched.
  On a miss, acquire-load word 0. Its high 16 bits give the number of
  pages and its low 16 bits give the layer plus one. Words 2 through 9
  hold the same packed requests as `kd_q4_page_plan`. Fill the mapped
  staging area in request order, with gate/up then down for each page.
  Release-store the same request word to word 16 when ready or store
  `0xffffffff` to reject. Handle each publication once. After completion
  check word 1 for invalid input (1), a 500 ms timeout (2) or rejection
  (3). Discard the token and reset the directory after any failure.
- `kd_q4_group_request` splits a `kd_q4_page_plan` result into windows
  of up to eight misses for grouped prefill and batch decode. Pass the
  original fill list, a separate nine-word device buffer, the mapped
  control pointer, the layer, the route count (8 to 512 in steps of
  eight), and a zero-based window index. Launch one thread in one block
  for each window from zero through `count / 8 - 1`, in order. Follow
  each launch with `kd_q4_page_copy` on the nine-word buffer. Empty
  windows need no host reply. Use the decode protocol with word 0 bits
  16–19 for page count and bits 20–31 for the window index. Clear control
  before each group and issue each layer once in increasing order.
  A failed exchange invalidates the entire group and directory.
- `kuda run scripts/ptx_paging.kd` emits `kd_q4_pipeline` for grouped
  top-eight plans. Launch one thread with the unmodified device fill
  list, a separate nine-word device result, the decode control pointer,
  layer, route count (8 to 512 in multiples of eight) and step. Issue
  steps zero through route count / 8 inclusive in one stream. Step zero
  posts the first read. Each later step waits for the preceding read,
  returns its count and packed requests in the result and posts the
  next read if any. An empty result has count zero.
  Use the decode handshake and error rules. Control word 0 packs the
  zero-based window into bits 20 to 31, the page count into bits 16
  to 19 and layer plus one into the low half. Word 10 gives the number
  of remaining misses including this window. Use two eight-page staging
  banks. The host fills bank `window % 2` and acknowledges the entire
  word. After each nonzero step enqueue `kd_q4_page_copy` on the result
  and bank `(step - 1) % 2` before the next step. Because step `s`
  (for `s >= 2`) runs after the `kd_q4_page_copy` on bank `(s - 2) % 2`
  completes before publishing window `s`, the host may safely refill bank
  `window % 2` once control word 0 publishes `window`. Keep the plan
  and slots live, and do not reuse either bank in a later layer or
  clear control, until the final copy completes.
- `kd_q4_stage_routes` in the paging module splits a valid plan into
  two slot arrays without changing route order. Launch one 256-thread
  block between the page planner and step zero. Pass disjoint working
  buffers for slot IDs (`SLOTS`), the planner fill list (`PLAN`),
  contiguous output masks (`MASKS`) spanning `2 * COUNT` 32-bit words
  (early array followed by late array), and a mapped preview (`PREVIEW`),
  plus route count (`COUNT`), capacity and the number of fills available
  at the split (`CUTOFF`). Allocate one 32-bit word per route for
  `PREVIEW` and `2 * COUNT` for `MASKS`. The planner limits apply. The
  first array selects resident slots and the first fills through the
  split; with `CUTOFF == 0`, it selects resident hits only (hit-only
  reuse before any copy completes). The second selects everything else.
  Inactive lanes contain `0xffffffff`. Use the normal unsigned ID mode
  of `kd_expert_q4_batch` with each array and sum once after both
  projections finish. Wait for the split copies before starting the
  first array (no wait for `CUTOFF == 0`) and all copies before
  starting the second. The preview contains the packed fills without
  the count. The host may read it after acquiring the first pipeline
  publication and only until acknowledging the last window. Give each
  queued layer its own preview. A timeout lets even the same stream
  advance before the host worker has stopped. Reuse a preview only
  after the final acknowledgement or, on failure, after both the
  stream and the worker have finished.
- `kd_q4_page_copy` follows each plan, window or pipeline step on the same stream, before
  the expert projections. Pass the device fill list, mapped stage, gate/up
  and down banks, capacity, gate/up byte count and down byte count.
  Use 256 threads, a grid of `(32, 8)`, 16-byte-aligned buffers and
  positive 16-byte-multiple matrix sizes. Reserve eight complete pages
  in the stage. Keep each page below 2 GiB. The stage can be overwritten
  only after the next request or stream completion.
- `kd_expert_q4_batch` uses the `kd_expert_q4` arguments and grid. In
  fused gate mode the input stride argument gives the positive number
  of routes per token. Each token shares one input vector. Down uses
  the usual positive stride in floats. `kd_expert_sum4_batch` adds a
  token grid in Y to `kd_expert_sum4`. Rows, coefficients, outputs and
  optional bias are contiguous in token order.
- `kd_route_top8` takes FP32 scores, FP32 weights, 32-bit IDs, a
  signed 32-bit status word and a 32-bit layer number (0 to 65534).
  Use one 256-thread block per token along X. Supply 256 scores per
  token and space for eight weights and IDs per token. Initialize
  status to the maximum signed integer. Nonfinite scores atomically
  lower it to the first invalid flattened layer/expert index.
  Ties favor lower IDs. Kuda normalizes the eight winners in rank
  order with FP64 arithmetic and writes the pairs in ascending ID order.
- Run `kuda run scripts/ptx_readout.kd -- router` for a separate SM 8.0
  module with `kd_router_bf16_2048_tensor`. Pass BF16 expert rows, FP32
  token rows, FP32 output, expert count and token count. Both inputs
  have 2,048 columns. Align them to 16 bytes. Launch 32 threads with
  a grid of `(ceil(experts / 16), ceil(tokens / 8))`. The output is
  token-major. Each warp accumulates three BF16 terms per tile, matching
  the CUDA router reduction used for 32 or more tokens.
- `kd_router_bf16_2048` takes 16-byte-aligned BF16 rows, aligned FP32
  token vectors, FP32 scores, expert count and token count. Use 128
  threads per block with one block per expert in X and token in Y.
  Both inputs have 2048 columns. Store scores in token-major order.
  Use this four-warp reduction for Eos blocks of up to 16 tokens.
  Switching reduction order can change scores near a routing tie.
- `kd_router_bf16_2048_warp` takes the same arguments in the same order
  and produces the same score layout as `kd_router_bf16_2048`. Align
  both inputs to 16 bytes. Use 128 threads per block with a grid of
  `(experts, ceil(tokens / 4))`. One warp computes each score to match
  the reduction order of the Eos CUDA router for 17 to 31 tokens.
- `kd_expert_q4` computes two rows per warp. Pass the packed bank, FP32
  input, FP32 output, 32-bit route IDs, row count, column count, expert
  pitch in bytes, input stride in floats, bank capacity and mode.
  Use positive even rows and a positive multiple of 64 columns. Each
  expert stores all low-nibble-first codes followed by one FP32 scale per
  64 columns of each row. Subtract eight from each code. Align the bank
  and pitch to four bytes and the input to 16. The pitch must cover at
  least `9 * rows * cols / 16` bytes. Broadcast with stride zero or use
  a stride of `cols` floats. Use `(ceil(rows/8), routes)` blocks
  of 128 threads. IDs outside the capacity leave that output untouched.
  - Set mode bit 0 for signed cache routes. Pass the cache capacity and
    wait for the bank's fill event first. Otherwise use plain expert IDs.
  - Set bit 1 when the first half of the rows holds gates and the second
    holds up projections. The kernel writes half as many floats per route
    after SwiGLU. Clear bit 1 to keep both halves for training or softcaps.
- For host-mapped banks, `kd_expert_q4_mapped` uses the same arguments
  and launch dimensions as `kd_expert_q4`. Use a multiple of 2,048
  columns and align the bank and pitch to 16 bytes. Each warp reads a
  pair of 2,048-column tiles in vectors, then uses shared memory to
  preserve the original order of additions. Each block uses 8 KiB.
  Use `kd_expert_q4` for narrower rows and device-resident banks.
- `kd_expert_tq3` computes paired rows from routed three-bit expert banks.
  Supply the bank, rotated input, output, route IDs, centroid table, norm
  format, rows, columns, expert pitch in bytes, input stride in floats and
  expert count. Use zero input stride to broadcast, or one row of input per
  route. Each matrix has 48 code bytes per 128 columns followed by the
  matrix's row-major norms. Format 1 stores FP32 norms. Format 2 uses byte
  indices into 256 floats after the eight centroids. Use 256–2048 columns
  in steps of 256, rows divisible by eight, and a grid of `(rows/8, routes)`
  blocks of 128 threads. Align the bank to four bytes, input to 16 and
  output to eight. Use valid route IDs and keep element offsets within
  32 bits. The warp uses the same FMA and XOR reduction order as Eos decode.
- For mapped host banks, use `kd_expert_tq3_staged` with the same arguments
  and launch dimensions. It stages four complete groups per row in shared
  memory. Columns must be divisible by 512. Align the bank and expert
  pitch to 16 bytes. For both kernels, the pitch must cover a complete
  matrix and preserve the bank alignment for each expert. A nonzero input
  stride must be divisible by four floats.
- `kd_hot_plan` uses one 32-thread block per call to update one layer's
  least-recently-used cache. Pass pointers to valid expert IDs, slot tags,
  ages, output routes (all 32-bit), and four 64-bit counters aligned to
  16 bytes. Then pass route count, slot count and total bytes per cached
  expert. Require `1 <= routes <= slots <= 32`. Start with tags set to
  `-1`, ages and counters at zero. Serialize calls that share state.
  The counters accumulate hits, misses, evictions and copied bytes.
  Existing hits have nonnegative slot IDs. New pages use the bitwise
  complement of their slot, including duplicate requests for the page.
- `kd_hot_fill` copies the first occurrence of each missing page. Pass
  source bank, cache, expert IDs, routes and pitch in bytes. Use 16-byte
  aligned buffers and a positive pitch divisible by 16 that fits in a
  signed 32-bit integer. Launch `(ceil(pitch/4096), routes)` blocks of
  256 threads once per cached bank. Order fills after the planner.
- `kd_expert_tq3_cached` takes the same arguments and grid as
  `kd_expert_tq3`, with the cache as the bank, signed routes as IDs and
  slot count as the expert count. Wait for the corresponding fill to
  finish before launching. It projects hits and misses together. Keep
  routes and cache pages valid until all consumers finish.
- `kd_neucodec_fsq` takes unsigned 16-bit speech codes, 16-byte aligned
  row-major weights with eight columns, optional bias, output and output
  width. Launch 128 threads per block across the width, with one frame
  per block in Y. Each thread unpacks all eight levels for one dot product.
- `kd_masked_mean_l2` takes hidden states, a 32-bit token mask, output,
  batch size, tokens and hidden width. Use one 128-thread block per sequence.
  Every nonzero mask entry selects a token. Empty selections and zero-length
  vectors yield zeros.

Run `kuda run scripts/ptx_selena.kd` for the Microcosm texture export.
Use one block of 256 threads for `kd_depth_bounds` with FP64 depth,
a 16-byte aligned pair of FP64 bounds and a 32-bit pixel count.
Only finite positive depths contribute. On the same stream launch
`kd_selena_rgba` with interleaved FP64 RGB, depth, bounds, two separate
4-byte aligned RGBA8 outputs and pixel count. Use one thread per pixel
and 128 threads per block. Keep counts below 2³¹. Nearer values are
brighter. Invalid and constant depths map to opaque black.

### Grouped TQ3 experts

Run `kuda run scripts/ptx_tq3.kd` for SM 7.5 or add `-- tensor` for
SM 8.0 and newer. Use separate modules. All kernels take 32-bit dimensions
and 64-bit device pointers. Keep element offsets below 2³¹.

- `kd_tq3_rotate` and `kd_tq3_swiglu_rotate` use 128 threads per 128
  columns, one grid row per vector. Pass input, output, a permutation,
  two sign tables, width and a positive round count. Width must be a
  positive multiple of 128. Each round uses 128 unsigned 32-bit indices
  permuting 0–127 and 128 FP32 signs per table. The fused input has a gate row
  followed by its up row. The output has one FP32 row per vector.
- `kd_tq3_pack` and `kd_tq3_swiglu_pack` have the same arguments. They
  require a 16-byte aligned output and split each element into a nearest
  FP16 value and its FP16 residual.
  For each 16 columns, four lanes emit a 16-byte vector each. Lane
  `i` stores the two high pairs at `2*i` and `2*i+8` followed by both
  low pairs in that order. Only use these rows with the tensor kernels.
- Pass `kd_tq3_grouped` the bank, rotated inputs, output, group triples,
  optional input indices, centroid table, rows, columns, expert pitch
  in bytes, compact norm flag and optional device active-group count.
  Group triples hold the expert ID, first output row index and positive
  route count. Each group writes disjoint route slots. Input indices
  select one vector per slot and default to the slot itself. Use the
  readout bank layout with compact flag 0 for FP32 or 1 for byte norms.
  Align banks, pitches and inputs to 16 bytes and outputs to eight.
  Use complete eight-row tiles and 128 threads
  and a grid of `(rows/8, groups)` with 128–2048 columns in steps of 128.
- `kd_tq3_tensor` uses those arguments with packed inputs and 64 rows
  per block. Both tensor kernels require complete 64-row tiles.
  `kd_tq3_tensor_staged` requires 512 columns and compact
  norms. It stages the entire 64-row tile once for all of its routes.
- `kd_tq3_batch_reduce` and `kd_tq3_prefill_reduce` take FP32 partials,
  the original-to-sorted slot map, FP32 weights in original order, output,
  optional shared-expert output, width and positive route count per token.
  The shared expert supplies a full `[tokens][width]` FP32 array. Use
  one grid row per token and 32 threads per 128 columns. Align the vectors
  to 16 bytes and use a multiple of four columns. Batch reduction uses
  FMA. Prefill rounds each product before adding it.

### Packed projections, TurboQuant and NeDO

Build the standalone emitters with the Kuda compiler. The test compares
their bytes to `kuda run` and checks every entry name. Pass `ptxas` as the
assembler argument to check the SM 7.5 and SM 8.0 modules.

```sh
for name in q8 rows turboquant nedo readout selena tq3 paging; do
  ./bin/kudac build --target=native --platform=linux/amd64 "scripts/ptx_$name.kd" "./emit-$name"
done
./emit-q8 q4 > q4.ptx
./emit-rows > rows.ptx
./emit-turboquant > turboquant.ptx
./emit-nedo > nedo.ptx
kuda run scripts/test_ptx_packed.kd -- "$(command -v kuda)" ./emit-q8 ./emit-rows ./emit-turboquant ./emit-nedo ./emit-readout ./emit-selena "$(command -v ptxas)" ./emit-tq3 ./emit-paging
```

**Q4 DP4A** uses the Q8 launch rules above. Pass `q4` to the Q8 emitter.
Replace each quantized activation and scale pair with four buffers in
order. The even and odd signed bytes each take `K/2` bytes. The scales
take `K/64` floats. Corrections take `K/32` floats, each eight times the
sum of the original 32 activations. Use `kd_q4_quant` or `kd_q4_add_norm`
to populate them before the Q4 projection, QKV or SwiGLU call.

**Q4 with FP32 activations** uses `kd_q4_mv32` from the same Q4 module.
Pass packed weights, FP32 scales, FP32 input, optional FP32 bias, FP32
output, row count `N` and column count `K`. Use positive 32-bit counts
and a multiple of 64 columns. Align weights and input to 16 bytes and
use one scale per 64 columns per row. Launch 128 threads and `ceil(N/4)`
blocks. A lane adds four eight-column dot products before applying the
scale. This matches the wide CUDA reduction order during decode.

Use `kd_q4_mv8` for narrow projections with fewer than 1,024 rows.
It has the same arguments and grid size as `kd_q4_mv32`. Each lane
processes eight columns at a time. This follows the CUDA reduction order
for narrow outputs such as grouped-query keys and values.

Use `kd_q4_multi32` for two or three projections of the same input.
After the seven arguments above, pass two sets of weights, scales, bias,
output and row count, in that order. Set the last five arguments to zero
for two projections. Use disjoint outputs and launch `ceil(total_rows/4)`
blocks. Keep the sum of row counts at or below 2³¹−1.

**Short prompts and batches** use `kd_rows_FORMAT_BATCH` with the same
parameters as Tensor Core prefill plus a trailing positive group size.
Use a null scale pointer and group size one for FP32. Launch 128 threads
and `ceil(N × ceil(T / BATCH) / 4)` blocks. Limit `N × ceil(T / BATCH)`
to 2³¹−1 warps. Batch one supports any positive
width and group size, including a partial final group. Each Q4 row starts
on a new byte. Batches two and four reuse weights across tokens. They
require `K` and the quantized group size divisible by eight for Q4 or
four for Q8. FP32 only requires `K` divisible by four. Align all vector
buffers to 16 bytes. The last batch can have fewer tokens.

**TurboQuant** implements the power-of-two Walsh-Hadamard transform and
low-bit packing from `x.turboquant` on the GPU. Use 64 or 128 channels per
head, three signed permutation rounds, and 4 or 8 bits. Limit `POS + T`
to 2³¹−1 tokens. Each token has
one slot per KV head. Keep element and slot indices within 32 bits.
By default key codes take one fewer bit per channel, followed in a separate buffer
by one sign bit per channel. Codes and signs start with the low bits.
Round the key code stride up to four bytes after adding one padding byte.
Use the exact packed lengths for sign and value strides.

1. Launch `kd_tq_kv_append` per token and KV head with one thread per
   channel. Supply sorted key and value centroids and a float32 QJL
   matrix in `[KV head, input channel, output channel]` order.
2. Launch `kd_tq_prepare_q` per token and query head with the same thread
   count and matrix. Query heads must divide evenly into KV groups.
3. Launch `kd_tq_attention` per token and query head. Use 128 threads for
   prefill and 256 for decode. Pass the first zero-based position and token
   count for either launch. Window zero includes the entire causal prefix.

For mean squared error (MSE) quantization of keys, run
`kuda run scripts/ptx_turboquant.kd -- mse`. Launch
`kd_tq_mse_kv_append`, `kd_tq_mse_prepare_q` and `kd_tq_mse_attention`
with the same argument order and grid sizes. Both keys and values use
all 4 or 8 bits for centroid indices. Pass a sorted table of `2^BITS`
centroids for each, with `KSTR = VSTR = D × BITS / 8` bytes per slot.
No key padding is required. Set `SIGNS`, `RN`, `MATRIX`, `QJL` and
`SSTR` to zero. This mode skips residual projection and does not provide
the unbiased inner-product estimate. Keep the same mode for the entire
cache because the two packed formats differ.

To reduce the effect of large key channels, optionally pass a device
pointer to `D` positive finite FP32 gains in the MSE `MATRIX` slot.
Append multiplies keys by the gains before computing the norm. Query
preparation applies their reciprocals before rotation. This preserves
the unquantized dot product in exact arithmetic. Use the same gains
for all appends, prefix imports and queries in that layer. Zero keeps
the original transform. The sign-corrected kernels still require their
full projection matrix.

Run `kuda run scripts/ptx_turboquant.kd -- mixed4` to retain four prefix
positions and the current single-token query's key and value at higher
precision. Use the MSE launch sequence. For 4 bits, supply separate FP16
buffers in `SIGNS` and `RN` for normalized, rotated keys and values.
Each buffer holds `5 × NK × D` elements per layer. Pass the same buffers
for append, import and attention, including the combined prepare kernel.
The first four slots survive for the life of the prefix. Slot five is
scratch. Only a one-token append and its matching one-token attention
use it for positions at or beyond four. Keep those launches ordered.
Multi-token chunks read packed codes outside the prefix. The original
packed records and norms stay intact. Eight-bit launches ignore the
extra buffers and can pass zero.

Use `kuda run scripts/ptx_turboquant.kd -- recent4` for a four-token
prefix plus a rolling window of 32 FP16 entries. Each of the two buffers
needs `min(capacity, 36) × NK × D` half values per layer. Use the same
layout for all launches on that cache. Append at the current length and
run attention on the same chunk after the write completes. Imports start
at position zero. Only the last 32 positions of a long chunk write the
ring, so writers never collide. Each query uses the prefix and the tail
retained at the end of the chunk within its causal attention window.
Older positions still use their packed codes. The eight-bit path ignores
the two buffers. Keep `POS + T` within signed 32-bit range.

For long contexts, the mixed4 attention kernel can use 512 or 1024
threads per decode block. This spreads the history over 16 or 32 warps.
The kernel reserves 128 floats per warp for the partial value vectors.
Changing the number of warps also changes the floating-point reduction
order. Keep 128 threads for prefill and 256 for short decodes.

To combine the first two launches, call `kd_tq_mse_prepare` with the
append arguments followed by `Q`, `ROT`, `NQ` and `SCALE`. Launch
`T × (NK + NQ)` blocks of `D` threads. The first `T × NK` blocks
pack the new KV entries. Each remaining block rotates one query head.
Use disjoint input and output buffers and keep the block count below
2³¹. Launch attention on the same stream after preparation completes.

For NeDO v4, launch `nedo_v4_pack_precond` with 128 threads per block
and one thread per vertex. Pass the input, optional diagonal, current
direction, log diagonal, three statistics, output, vertex count, history
length, feature width and RMS epsilon. Use at least `7 + 6 × K` features.
Allocate `N × F + 2` input floats for `N` vertices and feature width `F`.
Store the previous scale at `X[N × F + 1]` even for zero history slots.
The packed history follows the same slot order as `nedo_history`.

**NeDO** uses `nedo_pack` and `nedo_history` with 128 threads per block,
one thread per feature or vertex respectively. For `N` vertices and `K`
history slots, use `F = 3 × (1 + 2K)` and `N × F + 2` floats. Store the
current gradient, K gradient frames and K displacement frames in xyz order.
Append the RMS and scale divisors. Packing writes `N × F` features.
History takes a 16-float control header followed by `3N` anchor and `3N`
actual displacement floats. The position array starts six floats into
the data buffer. Allocate at least `16 + 6N` floats for control,
`6 + 3N` for data and `3N × (1 + 2K)` for the history input.
Keep all flattened counts, including `N × F + 2`, `N × H` and `N × K`,
within 2³¹−1 elements. Launch `nedo_global_mean_infer`
with one block of 256 threads per channel. For unactivated linear heads,
`kd_nedo_linear` takes input, transposed weights, bias, output, optional
residual, vertex count, positive inner width and output width. Launch
`ceil(vertices / 128)` by output width blocks of 128 threads. The dot
product rounds each multiplication and addition separately.

## Compile GPU kernels directly

Use `kuda build --target=ptx maps.kd maps.ptx` for pointwise arithmetic
on equal-length float slices. See [the launch arguments and a residual add](../kudac/standalone/README.md#compile-arithmetic-for-nvidia-gpus).

## Rebuild the standalone Linux compiler

The [Linux amd64 and arm64 preview](../kudac/standalone/README.md) includes a
Kuda-written compiler that rebuilds itself and compiles DeltaDB. It uses
the Kuda scheduler in `emit/native/linux.kd`. Use this standalone compiler
for the native Linux server. The release CLI has different target support.

Use `kuda verify --json storage/raft_safety.kd` from the DeltaDB source
tree to check the voting and recovery rules. The verifier can follow
calls between single-return predicates on Boolean and unsigned inputs.
See [Prove a rule used by the program](../kudac/standalone/README.md#prove-a-rule-used-by-the-program)
for an example and the limits on proof search and counterexample replay.

To check request handling alongside those predicates, run
`kuda verify --protocol tests/server.protocol cmd/deltadbd` from DeltaDB.
The [handler protocol guide](../kudac/standalone/README.md#check-handler-protocols)
explains how to constrain successful writes, guard outcomes and permit
ownership. With `liveness strong`, each active task must return to idle
on every strongly fair run of the modeled transitions. Internal work and
I/O must eventually finish. Run `kuda verify storage/values.kd` for SQL
selection and frame bounds. Use `kuda verify tests/deltadb_verify.kd`
to check exact bytes, including both possible survivors of a rename
before directory sync.

It also builds programs, and itself, for macOS on Apple Silicon with
`--platform=darwin/arm64`. Programs with `par`, channels or network calls stop
at build time there. See
[Build for macOS on Apple Silicon](../kudac/standalone/README.md#build-for-macos-on-apple-silicon).

This compiler can also seal a Linux/amd64 program. `build --seal` limits the
program to the system calls that the compiler put into it, and writes the list
to `<output>.seal.json`. See
[Seal a program](../kudac/standalone/README.md#seal-a-program).

`kuda facts` prints what each function of a program costs: bytes of code, frame
and deepest stack, calls, checks, loops and the system calls that it can reach.
`build --facts` writes the same numbers to `<output>.facts.json`,
`@assert_fact` states them in the source, and `kuda lsp` shows them above each
function. See
[See what each function costs](../kudac/standalone/README.md#see-what-each-function-costs).

Run `kuda facts --schema .` in an application directory to inspect the
sources, records and functions the compiler sees. It prints JSON and writes
no files. Use `--all` to include otherwise unused root functions. The
`--fn` and `--lens` options are incompatible with `--schema`.

The `kuda-schema-1` report identifies the target platform and contains
three arrays. `sources` lists loaded application and dependency files by
package, basename and, when available, manifest module. It excludes
compiler-bundled sources. `records` lists resolved record layouts including
instantiated generic records. Each field has a type, an optional flag, and
a flag for an explicit default. A type with no display name is null.
`functions` lists compiled functions and their declared `uses` rows. Use
these rows for documentation and code generation. The compiler still
checks capabilities separately. Names use the native compiler's type
spelling, so aliases such as `usize` appear as their underlying types.

Declaration lines start at one and byte offsets start at zero. Use the
package together with the file name to distinguish modules. The source
list reflects the package loader. A loaded file can contain functions
that the executable never calls. `kuda pkg` checks the broader manifest
graph, including dependencies the program does not import.

It can also make a Linux program that records a run and repeats it.
With `build --tape`, the program writes the result of each system call to the
file in `KUDA_RECORD`, and later runs from the file in `KUDA_REPLAY` with the
same output and exit status. A server replays a session without its clients and
without a network. Of the environment, a tape keeps only the variables that the
program names. The replay can run on Linux/amd64, on Linux/arm64 or on a
Mac, whichever of the two Linux platforms made the tape. Branches of `par` take
turns on one thread in such a build.
`kuda tape list` prints the system calls on a tape, and `kuda tape diff` prints
the first one in which two tapes differ. See
[Record and replay a program](../kudac/standalone/README.md#record-and-replay-a-program).

A replay can stop before a chosen system call (`KUDA_REPLAY_UNTIL`) or at a
source line (`KUDA_REPLAY_BREAK`). It then prints the file, the line, the
callers and the simple locals, and exits with status 73. A replay that differs
from its tape prints the same, and so does a failed check. A line without a
call cannot be a stop. See
[Look inside a replay](../kudac/standalone/README.md#look-inside-a-replay).

This compiler passes scalar arguments in registers, expands very
small functions at their calls, and leaves out an index or division check when
it can prove that the check cannot fail. A loop that fills, copies or compares
bytes or integers handles 16 bytes per step, or 32 for fill and copy on arm64
(short comparisons below 64 bytes stay scalar). This holds for Linux/amd64,
Linux/arm64 and macOS on Apple Silicon. The proofs and the vector code are on
by default. `--simd=scalar` leaves out the vector code, and `--proof-opt=off`
keeps every check and every loop as written. In the full `kuda` CLI
`--proof-opt` takes no value and is off by default. See
[Speed of Linux/amd64 programs](../kudac/standalone/README.md#speed-of-linuxamd64-programs)
and [Speed of macOS programs](../kudac/standalone/README.md#speed-of-macos-programs).

## Use the Kuda-written compiler

The legacy Stage-0 distribution includes two static Linux executables. Use `bin/kuda`
for full builds. It contains the Go implementation, including the direct
machine code backend. The smaller `bin/kudac` is written in Kuda and
compiled by that backend. It contains its grammar and can run by itself.

The following example builds a program that sums four samples through a
slice. It exits with status zero if the result is correct. Use
`--platform=linux/arm64` to run the example on an ARM64 Linux machine.

```sh
./bin/kudac build --target=native --platform=linux/amd64 examples/native_kernel/main.kd ./sum
./sum
```

Always choose a platform for a native build with `kudac`. It supports
the same eight OS and CPU pairs listed above. It creates the output
exclusively. Choose a fresh path for each build. The compiler emits
instructions, links calls and writes ELF, Mach-O or PE directly. The
macOS output includes an ad-hoc signature.

All eight platforms support single-file numeric programs with a parameterless
`func main()` or `func main() -> i32`. They can use calls, recursion,
loops, arrays, slices and records. Use the full `kuda` CLI for projects
and attestations.

On Linux AMD64 and ARM64, the generated ELF executable can also read
arguments with `os.argc()` and `os.argv(i)`, print to standard output or
standard error, and read and write files. It calls the kernel directly
and needs no C library. Try the line counter on Linux AMD64.

```sh
./bin/kudac build --target=native --platform=linux/amd64 examples/wc_script.kd ./wc
./wc examples/wc_script.kd
```

`print`, `println` and `eprintln` accept `{}` placeholders for strings,
booleans and integers. String lengths and indices count bytes. An argument
past the end of the argument list yields an empty string. An invalid
index or slice exits with status 70. The self-hosted compiler first writes
the cause to standard error, for example `wc.kd:9: index out of range`.
See "Messages from a failed check at runtime" in
[`kudac/standalone/README.md`](../kudac/standalone/README.md).

Triple-quoted strings take their indentation from the closing line.
Each nonblank line must begin with the same spaces and tabs. The compiler
removes that prefix, preserves extra indentation and converts CRLF to LF.
The Kuda-written compiler has room for 65,536 bytes of decoded string
and byte literals per build. This includes format strings and the
newlines between lines of a multiline string.

The decode generator uses multiline strings for PTX blocks.
Build it with the Kuda-written compiler on Linux AMD64.

```sh
./bin/kudac build --target=native --platform=linux/amd64 scripts/ptx_decode.kd ./emit-decode
./emit-decode both > decode.ptx
```

Use `fs.exists(path)` to check a path. `fs.read_file(arena, path)` consumes
space in a stack arena until the scope ends. `fs.write_file(path, data)`
truncates the destination. `fs.create_executable(path, data)` requests mode
`0700` and fails if the path exists. Paths must contain fewer than 1024
bytes and no embedded NUL. Inspect `.val` and `.err` or propagate errors
with `?` from a fallible function. An error that reaches `main` becomes
the exit status. The other native platforms, WebAssembly and Go package
targets reject programs that require these host operations.

Use `math.round(x)` for ties away from zero and `math.round_even(x)` for
ties to an even integer. For example, `math.round(-2.5)` returns `-3.0`
and `math.round_even(-2.5)` returns `-2.0`. The Kuda-written compiler
also emits `ceil`, `floor`, `trunc`, `min`, `max` and `copysign` directly
for both `f32` and `f64`. The output needs no math library.

Both native and WebAssembly programs can keep numeric state in global
variables. For example, `var history: [4096]f32` starts with zeroes and
keeps writes between calls. Global arrays and records own their data.
Assigning one record to another copies its fields, including fixed arrays.
They cannot contain a slice into a function's storage. The Kuda-written
compiler reserves up to 1 MiB for globals in these targets, rounding each
variable's size up to a multiple of eight bytes.

### Use wide integers, tuples and iterators on Linux

With `kudac build --target=native` on `linux/amd64` or `linux/arm64`, you
can combine two arrays in a single loop. This program prints `43`. The
shorter array ends the zip, and the filter keeps only `2 * 20 + 3`.

```kuda
pkg pairs
func main() {
    let xs: [3]i32 = [1,2,3]
    let ys: [2]i32 = [10,20]
    let k: i32 = 3
    let n = xs.iter().zip(ys).map(|pair| {
        let (x,y) = pair;
        x * y + k
    }).filter(|x| x > 20).sum()
    println(n)
}
```

The compiler inlines local closures and keeps captured variables on the
stack. Closures cannot escape their scope. This single-file driver has no
function types: `kuda build` without `--target=native` has them, see "Function
values and closures" in `kudac/standalone/README.md`. The iterator chain uses no heap
storage. Use `enumerate()` after a filter to number only the items that
pass. Functions can return tuples of up to 16 fields. Destructure a tuple
with `let (x,y) = pair` or read individual fields with `pair.f0` and `pair.f1`.
A build with `kuda build -o` reads the elements only with `let (x,y) = pair`. See
"Tuples" in `kudac/standalone/README.md`.

For typed failures, declare a return type such as `u8 ! Bad`. Use `fail`
with a unit, tuple or record variant. The `?` operator preserves the
payload when propagating into a wider error set such as `i64 ! (Bad | Other)`.
Use `match` to handle `Result.Ok(v)` and individual error variants.
The parsers and decoders of the standard library return such errors, for
example `text.ParseInt(s) -> i64 ! NumberErr`. `stdlib/README.md` has the rule.

`i128` and `u128` use two 64-bit words, including in arguments and return
values. Use the `i128` or `u128` suffix on large literals. Ordinary addition,
subtraction and multiplication wrap. The `saturating_*` methods clamp the
result. Overflow in `checked_*`, division by zero and out-of-range
floating-point conversions to wide integers exit with status 70.

Portable vectors such as `Vec<f32,4>` and `Vec<i32,4>` use scalar operations.
Choose a power of two from 2 to 64 lanes, with at most 64 bytes per vector.
Reductions such as `simd.reduce_add(v)` visit lanes in increasing index
order, preserving the rounding order for floating-point sums. Stores
require writable storage. Use constant lane indices for `simd.shuffle`.
An active lane outside a slice exits with status 70.

### Use typed stream grants on Linux

Bind a capability interface to a schema entry with `@entry`. The opener
checks the caller's `uses` permissions during lowering. For example,
`Streams_open_stdout_as_Writer()?` requires write access to `/io/stdout`.
Use `let child: Grant<Streams, Writer> = delegate(&parent)?` to delegate
access. The child cannot expand the path, mode or set of verbs.

A grant for `/io/stdin` can read into a mutable byte slice. Grants for
`/io/stdout` and `/io/stderr` can write byte slices. Each call returns the
number of bytes transferred. Invoking an authorized operation without a
stream adapter returns error 13. Delegation beyond eight levels also
returns 13.

Revoking or closing a parent invalidates descendants, even if another
grant reuses its slot. Using a stale handle returns error 9. Call `clunk`
on each handle, including revoked handles, to release its slot. Lowering
rejects named handles that are neither moved nor closed. The table holds
256 handles. Opening or delegating when full returns error 28.

The Linux native build supplies the built-in types for these features.
The standalone checker does not supply them. From the unpacked Linux/amd64
preview, run the suites against the compiler you want to test.

~~~sh
./bin/kuda build -o ./features scripts/test_kudac_native_v011.kd
./features ./bin/kuda
./bin/kuda build -o ./native-io scripts/test_kudac_native_io.kd
./native-io ./bin/kuda
./bin/kuda build -o ./seal scripts/test_kudac_seal.kd
./seal ./bin/kuda
./bin/kuda build -o ./space scripts/test_kudac_space.kd
./space ./bin/kuda
./bin/kuda build -o ./tape scripts/test_kudac_tape.kd
./tape ./bin/kuda
./bin/kuda build -o ./where scripts/test_kudac_where.kd
./where ./bin/kuda
./bin/kuda build -o ./tape-cross scripts/test_kudac_tape_cross.kd
./tape-cross ./bin/kuda
./bin/kuda build -o ./capacity scripts/test_kudac_capacity.kd
./capacity ./bin/kuda
./bin/kuda build -o ./errors scripts/test_kudac_errors.kd
./errors ./bin/kuda
./bin/kuda build -o ./enum scripts/test_kudac_enum.kd
./enum ./bin/kuda
./bin/kuda build -o ./facts scripts/test_kudac_facts.kd
./facts ./bin/kuda
./bin/kuda build -o ./realtime scripts/test_kudac_realtime.kd
./realtime ./bin/kuda
./bin/kuda build -o ./darwin scripts/test_kudac_darwin.kd
./darwin ./bin/kuda
./bin/kuda build -o ./verdict scripts/test_kudac_verdict.kd
./verdict ./bin/kuda
./bin/kuda build -o ./stdlib-errors scripts/test_kudac_stdlib.kd
./stdlib-errors ./bin/kuda
./bin/kuda build -o ./codegen scripts/test_kudac_codegen.kd
./codegen ./bin/kuda
./bin/kuda build -o ./vector scripts/test_kudac_vector.kd
./vector ./bin/kuda
./bin/kuda build -o ./arm64 scripts/test_kudac_arm64.kd
./arm64 ./bin/kuda
~~~

The capacity suite generates packages of up to 1.1 MB in a temporary
folder. It takes about 15 seconds on an x86-64 desktop.
The darwin suite builds programs for macOS and checks the files, but runs
none of them on Linux. The vector suite runs its programs on Linux/amd64 and
counts the loops with vector code in the Linux/arm64 and the macOS build of each. "Check a build
on a Mac" in `kudac/standalone/README.md` runs the programs of both suites on
a Mac.
The verdict suite runs `check` and `build` on about 250 small packages and programs
and compares the code, the position and the reason. It takes about 5 seconds.
The seal, tape, where, error, facts, realtime, codegen, vector and standard library suites need a Linux/amd64
host; the tape and standard library suites also need a loopback network. The arm64 suite compares
programs for Linux/arm64 with those for Linux/amd64, and runs them if `KUDA_ARM64_RUNNER` holds the
path of an emulator. See [Test these programs without an Arm machine](../kudac/standalone/README.md#test-these-programs-without-an-arm-machine). The seal suite skips
the Landlock checks on a kernel older than 6.2. The first two suites passed on
Linux AMD64 with an empty `PATH` for the native compiler and its programs. The
feature suite also verified ARM64 ELF64 output. ARM64 execution was skipped
because QEMU was unavailable.

### Inspect a model directory

Use the native compiler to list sections before loading a model.

```sh
./bin/kudac mll-dir < model.mll
kuda mll-dir --digests < model.mll
```

The JSON lists the profile, declared file size and each section's tag,
byte offset, size, flags and schema version. For example, an Eos language
model can store its decoder in `XPLM`. A BERT package can have `XPBT`
and `XPBW` sections. Use the Eos loader to validate and run the model.

Use `--digests` when comparing Eos benchmark runs. The extra
`declared_digest` field gives each section's 32-byte BLAKE3 digest from
the directory in lowercase hex. It can identify a change to the declared
weights or kernels even when section sizes stay the same. A matching
declaration does not verify the payload.

The native command reads up to 65,560 bytes from standard input, enough
for a 24-byte header and 1,024 entries. It accepts a directory prefix
without the model body. `payload_verified` is always false. The command
checks directory bounds against the declared size, so it cannot detect
missing model bytes, bad digests or invalid tensor data.

The reader accepts MLL v1 files compatible with reader 1.0 and profiles
1 through 3. It checks for 1 to 1,024 unique tags, non-overlapping ranges
and inline, uncompressed sections. Tags must contain printable ASCII
without double quotes or backslashes. An invalid directory produces an
error on standard error and exits with status 1.

### Rebuild the Kuda-written compiler

The legacy distribution can write the source of `bin/kudac` and build it again.
Its `bin/kuda` is v0.15.1 or older: no later release has `kuda bootstrap`. To
rebuild the current compiler, see
[Rebuild Kuda with the standalone Linux compiler](../kudac/standalone/README.md).

```sh
./bin/kudac check --json examples/hello_cell.kd
./bin/kudac fmt examples/hello_cell.kd
./bin/kuda verify-receipt bin/kudac bin/kudac.slsa.json --sbom bin/kudac.cdx.json
./bin/kuda bootstrap --emit-kudac --source share/kuda/kudac |
    ./bin/kuda build --target=native -o ./rebuilt-kudac -
cmp bin/kudac ./rebuilt-kudac
```

Omit `--source` to use the identical sources embedded in `bin/kuda`.
The command sends one Kuda source file, including the grammar tables, to
standard output. Use `--platform` on the build command to cross-compile it.
The normal `kuda bootstrap --json` fixed-point test remains separate.

### Select an output from the Kuda-written compiler

```sh
printf 'pkg example\nfunc Twice(n: i64) -> i64 { return 2 * n }\n' > twice.kd
./bin/kudac targets
./bin/kudac build --target=wasm32 twice.kd twice.wasm
./bin/kudac build --target=gopkg twice.kd twice.go
./bin/kudac build twice.kd twice.c
```

The WebAssembly module exports `Twice` under its source name. It has no
host imports. The other two commands emit Go and C23 source respectively.
C23 is the default. None of these steps invokes an external toolchain.

To build a directory of numeric kernels, run the following command.

```sh
kuda build --target=wasm32 ./geometry geometry.wasm
```

The compiler starts from the package directory and links manifest-resolved numeric
imports in dependency-first order. Each source file keeps its own aliases.
The module exports only functions from the root package, plus linear memory
when needed. It includes no bundled library imports or host calls, and
`_test.kd` files are excluded. The build does not invoke an external
toolchain.

For a library without `main`, the linker uses the functions reached from
all root exports. An imported package can contain unused functions that
return slices and unused records with slice fields. Calling those functions
or using those records still fails the WebAssembly build.

A byte literal can supply a read-only `[]u8` parameter. For example, a
package with a dependency named `shimu` can export this function.

```kuda
pkg labels

import shimu.web.kdb

func Label() -> u32 {
    return kdb.HashID(b"label")
}
```

The module initializes the decoded bytes in linear memory after the
shadow stack and globals. Host code should allocate its own buffer by
growing memory so it cannot overwrite the literals. Ordinary `str` values
and host operations remain unsupported.

WebAssembly kernels accept record parameters of type `&T` and `&mut T`.
Each takes one `i32` byte offset into linear memory. Only `&mut T` permits
writes. The caller owns the storage, so even a record larger than the stack
can be passed without copying it into the callee's frame. Hosts must
reserve the full shadow stack, avoid module globals and grow memory
as needed. A record outside the current memory traps on entry.
Scalar references and reference returns remain unsupported.

`kudac` has its own version and supports `check`, `lint`, `verify`, `fmt`
and `pkg`. Its backends accept a subset of the package files that pass
`kudac check`. Use WebAssembly and Go output for numeric kernels, including
loops, local arrays and records. The WebAssembly backend exports linear
memory as `memory` when needed. A slice parameter takes two i32 values
for the byte offset and element count. This backend rejects slice returns.

Numeric array and slice views such as `xs[lo..hi]` use the original linear
memory. The low bound is inclusive and the high bound is exclusive. Both bounds
clip to `len`, and a reversed range (`lo > hi`) yields an empty view. Either
bound may be omitted, defaulting to the start or end of the array. Incoming
slice spans are validated in 64 bits so `ptr + len * stride` cannot wrap `i32`.

The wasm32 runtime provides sine and cosine for both `f32` and `f64`, using
Kuda range reduction. These routines link on demand as private symbols without
host imports.
Ordinary calls on the WebAssembly target can pass up to 32 Kuda source arguments, distinct from their binary encoding.

## Reproduce a Linux release

Start from a clean Linux/amd64 checkout. Set `KUDA_BIN` to the absolute
path of a trusted standalone Kuda compiler with the `run` command. Install
Git, Bubblewrap, GNU coreutils, GNU tar, gzip, readelf, which, and
`qemu-aarch64`. The release uses these tools to isolate, audit, test and
package the compiler. All compilation runs through Kuda.

```sh
"$KUDA_BIN" run build.kd -- release
cd dist/standalone
sha256sum -c kuda-selfhost-linux-amd64.tar.gz.sha256
sha256sum -c kuda-selfhost-linux-arm64.tar.gz.sha256
```

For a different, new destination, run
`"$KUDA_BIN" run scripts/release_native.kd -- ./output`. The release
checks the AMD64 bootstrap in an isolated filesystem, executes the
ARM64 compiler under QEMU, and compares the rebuilt compilers and runtime
probes across both targets. It fails if QEMU is missing or any comparison
differs. Use a fresh output directory on each run.

Both archives include the standalone `bin/kuda`, sources, examples,
license, `REVISION` and `SHA256SUMS`. Verify the archive digest against
a trusted release source before extraction. Run `sha256sum -c SHA256SUMS`
inside the extracted directory. Checksums alone cannot authenticate a
publisher. The separate `scripts/release_stage0.kd` script packages the
legacy Go CLI and its `kudac` companion.

## Incremental TCP and HTTP responses

Use `net.try_read(fd, buffer)` to consume the available prefix of a TCP stream on Linux, macOS on Apple Silicon, or Windows without waiting. With a nonempty buffer, a successful zero means end of stream. Error 11 means no bytes are available yet. `net.try_peek` leaves the prefix queued. Both need read access and are excluded from `@realtime` functions.

Use `net.try_write(fd, bytes)` to send one chunk. If it accepts only part of the slice, keep the remaining bytes for the next writable event. On error 11, keep the entire slice.

For a seekable recording, open the file and call `http.BeginFile(&mut transfer, &request, length, mime, headers)` with a fresh `http.FileTransfer`. On success, call `http.PumpFile(&mut transfer, socket, file, scratch)` when the socket is writable. Give it nonempty scratch space. It sends one part of the headers or up to 64 KiB of file data per call. A negative result ends the transfer. On zero, check `http.FileDone(&transfer)` before waiting for the next writable event. The caller closes both descriptors.

Single byte ranges return 206 or 416. HEAD, malformed ranges, multiple ranges and unverified If-Range validators use the full representation headers. The ordinary HTTP response denies framing. Use `Response.EmbeddedHTML` only for pages intended to appear inside a same-origin parent.
