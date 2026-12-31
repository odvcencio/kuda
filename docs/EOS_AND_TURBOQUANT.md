# Model inference: TurboQuant and GPU kernels

Kuda can serve Glimmer on Apple Silicon, pack vectors with `std.sci` and
generate kernels for NVIDIA and Apple GPUs. The old [`kuda eos` command](#what-was-here-before)
was removed in v0.12.0.

## Serve Glimmer on Apple Silicon

Build the [Glimmer server](../examples/glimmer) with the standalone compiler
from this checkout. On Linux, cross-compile the executable and copy it to
the Mac.

```sh
dist/kuda build --platform=darwin/arm64 -o kuda-glimmer examples/glimmer
```

On the Mac, start the executable from the model directory. The server
expects the Muse Glimmer 1.5 30B NVFP4 tokenizer and five original
safetensors shards, named `model-00001-of-00005.safetensors` through
`model-00005-of-00005.safetensors`. The weights stay in Metal buffers.
No separate inference daemon is needed.

```sh
cd "$MODEL_DIR"
"$BIN_DIR/kuda-glimmer" 127.0.0.1:8421
```

Test it from a second terminal.

```sh
curl http://127.0.0.1:8421/health
curl http://127.0.0.1:8421/v1/models
curl http://127.0.0.1:8421/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"muse-glimmer-1.5-30b-nvfp4","messages":[{"role":"user","content":"What is 31 plus 11?"}],"stream":false}'
```

The default address is loopback. The server has no authentication. Bind a
private address only on a trusted network with access controls. Inu can
use the same server via `inu run --local muse-glimmer-1.5-30b-nvfp4 --peer IP:8421`
on a tailnet, or set `INU_PORT=8421` and omit `--peer` for loopback.

The server runs up to four non-streaming text requests together with
greedy decoding. Each request has an independent 8,192-token context
shared by its prompt, reasoning and answer. Additional requests wait
for a slot. A slow upload has a 15-second idle timeout. The server
checks for disconnects between batches and frees the affected slot.
The optional `max_tokens` limits generated reasoning and answer tokens
together. A length stop produces `finish_reason` equal to `length`. Discard
incomplete calls. The byte-level tokenizer uses the model vocabulary and
approximates Unicode word boundaries.

Ask “Write a function to count words” or “Write a script to find errors
in a log” to use Kuda by default. Glimmer adds a short Kuda syntax and
file I/O reference to the system prompt for coding tasks. It looks for
language names and source extensions in user requests. Explicit language
requests take precedence. Inu assignments use the prompt field so the
contents of a tool result cannot select the language.

Set `"kuda_code": true` to force the reference or `"kuda_code": false`
to disable it. Automatic selection skips the reference if it would leave
less room than the requested token limit or 512 tokens when no limit
is set. Check `usage.prompt_tokens_details.kuda_guide_tokens` for the
number added. The field is absent when the reference is off. The server
generates code. Clients such as Inu handle execution.

Direct answers are the default. For a harder task, add
`"reasoning_effort":"medium"` to the request. The other supported levels
are `none`, `low`, `high` and `xhigh`. Glimmer signals when it has finished
reasoning. Only the answer goes into the returned message. The usage
field `completion_tokens_details.reasoning_tokens` counts reasoning tokens.

To reuse prompts across alternating requests, send a stable
`prompt_cache_key` string per session, up to 128 encoded bytes. Omitting it
selects a shared anonymous slot. The server retains four slots and evicts
the least recently used one. Each slot stores validated prompt chunks and
its own attention buffers. Reuse stops at the first token mismatch. The
last prompt token is evaluated again to predict the first answer token.
The server reports reuse in `usage.prompt_tokens_details.cached_tokens`
and elapsed milliseconds in `timings.prefill_ms` and `timings.decode_ms`.

To reuse fixed system instructions across different cache keys, add
`"share_system_prompt": true`. Use this only for public instructions.
Glimmer compares token IDs and copies matching blocks of 64 system tokens
into each worker’s own attention buffers. Concurrent workers can wait
for a matching block to finish. The copy stops before tool definitions,
user messages and tool output. The cached token count includes these
blocks.

By default, only the built-in Kuda reference can be reused across keys,
and only when the caller supplies no system or developer message. Use
`"share_system_prompt": false` to disable all cross-key reuse. This setting
leaves ordinary reuse under the same cache key enabled. Give each private
session its own key.

For a timeline, set `"glimmer_trace":true` in the chat request. The reply
includes a `glimmer_trace` array. Each entry gives a `phase`, the number
of `tokens` processed in that phase, and cumulative `elapsed_ms` since
prompt evaluation began. The prefill count excludes cached tokens. The
server samples reasoning and answer generation every 32 tokens and at
phase boundaries. If a length limit stops reasoning, there is no answer
phase. These measurements contain no token IDs or reasoning text.

The `timings` object also splits `decode_ms` into `reasoning_ms` and
`answer_ms`, rounded down independently. Reasoning includes switching to
the answer. Times exclude network delays and waiting for other requests.

The scheduler alternates one prompt tile with a decode step shared by
all ready workers. Each worker pins its own attention cache until it
finishes, even if another request uses the same key. The server reports
the largest worker batch in `timings.peak_batch` and the number of steps shared with another
request in `timings.batched_steps`. Phase times include other work
scheduled during that phase.

For each worker decoding an answer, Glimmer looks for
a repeated sequence of at least four tokens in the prompt or the answer
so far. It can check up to seven proposed tokens in one pass with wide
drafting enabled, or three otherwise. It keeps
only the prefix that matches its own greedy predictions and emits the
model's prediction at the first mismatch. This can speed up copying and
repetitive code. Prompt lookup skips reasoning.
Set `"prompt_lookup": false` to disable it. Compare `timings.draft_tokens`
and `timings.accepted_tokens` to check whether lookup helps your workload.
Drafts do not count as extra workers or increase the completion limit.

### Predict several tokens with the Glimmer assistant

For novel text, put the matching Muse Glimmer 1.5 30B NVFP4 DFlash2
assistant next to the target shards. From the model directory, link the
assistant's single weight file and restart the server.

```sh
ln -s /path/to/assistant/model.safetensors assistant.safetensors
```

Check for `"assistant":"dflash2"` in `GET /health`. The target runs on
its own when the file is absent. The assistant adds about 1.7 GiB of
weights and 640 MiB of key and value buffers, plus scratch space.
A mapped checkpoint with missing or incompatible tensors stops startup.

The assistant reads the residuals after layers 1, 13, 25, 37 and 49.
It sees the last emitted token and predicts the masked positions together.
The selector keeps the best candidate in each of 4,096 vocabulary stripes
and rescores the best 16 of those with its learned transition scores.
This shortlist can miss a candidate. Glimmer verifies every proposed
token using causal attention and emits its own prediction at a mismatch.
Only verified positions advance the cache.

Each stream tries a prompt match first when lookup is enabled.
If it finds none, the assistant proposes up to seven tokens. The server
checks acceptance every eight assistant passes. If fewer than twelve
guesses match, it reduces the next proposal to two tokens. If fewer
than six guesses match in a subsequent eight-pass window, it stops
drafting for that request.

Set `"draft_depth"` to an integer from 1 to 7 to fix the assistant
proposal count and disable automatic backoff. Use 2 for a narrow
comparison or 7 to measure the widest batch. The remaining context
and output limits always apply.

Up to four workers can draft together. Each gets a separate window of
one anchor and up to seven guesses. The assistant keeps its attention,
convolution and token selection within each worker's window and history.
Glimmer combines these windows, prompt matches and individual greedy
tokens into one causal verification pass. A mismatch discards the
remaining guesses for that worker alone.

For a greedy control set `"prompt_lookup": false` and `"draft_depth": 0`.
This skips both proposal sources. An installed assistant still prepares
prompt keys and values so later requests can reuse that prompt.
Compare `timings.decode_ms` on identical outputs at `peak_batch` one.
`draft_ms` measures the proposal part of `decode_ms` and `draft_passes`
counts assistant calls for that request. A shared call contributes its
full duration to each participant. To measure total throughput, divide
the sum of completion tokens by the elapsed time for the whole group.
Use different prompts and check that `peak_batch` reaches the group size.
Both proposal sources count toward the draft and accepted token totals.
Disable prompt lookup to isolate the assistant.

### Metal projection sizes

For 5 to 8 verification positions, a Metal threadgroup computes 32
output channels and reads 64 input columns at a time. On devices that
pass the startup check, Glimmer packs each input once into 8×8 tiles
and pads unused positions with zeros. Adjacent projections share the
packed input. The gate writes its result directly into this layout.
The draft and target models reuse one scratch buffer of about 1 MiB.
The checkpoint format stays the same.

At startup Glimmer checks all 16 FP4 codes against all 256 block scale
encodings on the GPU. The log entry `verification kernel 32` means the
device passed. That kernel places the FP4 bits directly into scaled
half-precision values and restores the remaining factor of 512 after
accumulation. If the device loses small values or the check fails,
Glimmer uses the lookup table instead (`verification kernel 20`).
Both kernels keep activations and accumulators in FP32.

For 9 to 32 positions, four SIMD groups
share a tile of 64 output channels and 32 input columns.
This path also uses FP32 activations and accumulators. Matrix multiplication sums terms
in a different order from the one-token kernel, so close logits can
produce a different greedy choice.

Each prompt projection handles up to 64 tokens. The server rounds the
tile width up to the next multiple of eight and fills unused rows with
zeros. Prompt tiles use half-precision activations and FP32 accumulators.
Single-token projections share
activation loads across two weight rows. Run `dist/kuda test examples/glimmer`
to check batch dimensions, cache eviction and model input validation
without loading weights.

A client may offer
one function in `tools`. Use `tool_choice` set to `required` to request
a call. Only a complete JSON object can become function arguments. The
client must validate those arguments and authorize any execution. Images,
multi-function conversations, sampling and speculative decoding are
outside this example.

Keep the connection open until the reply arrives. Between batches the
server checks for a closed client socket so that abandoned requests
release the GPU. Closing only the request side of the socket also cancels
a request. The service logs counts for prompt, cached and generated
tokens without logging the prompt or reply.

### Reuse buffers across dispatches

[The counter example](../examples/selena/batch/main.kd) exercises the
resident compute API. Build it for the same target as the server. On
Apple Silicon it checks that the counter survives successive submissions
and a rejected batch leaves it unchanged.

1. Call `selena.OpenComputeBatch` with trusted Metal source and up to 64
   kernel names. One session can be open per process.
2. Call `selena.ResidentBuffers` with the first slot, byte sizes and input
   slices. Each input is empty for zeroed storage or exactly the slot size.
   All slots in a range are replaced together. Slot numbers run from 0 to 4095.
3. Record a `selena.ComputeBatch` with `Dispatch`. Supply the kernel index,
   X and Y workgroup counts, threads per group, slot numbers in binding
   order and optional inline words at the next binding. The caller must
   match the kernel signature and keep device accesses within each buffer.
4. Call `selena.SubmitComputeBatch` to run in order and copy the requested
   prefix of one slot back. An invalid dispatch or missing slot rejects
   the entire batch before commit. Call `Reset` to record a new batch.
5. Call `selena.CloseComputeBatch` to release all buffers and pipelines.
   Other platforms return `selena.ComputeUnsupported` on open.

## Pack vectors with std.sci

[TurboQuant](https://arxiv.org/abs/2504.19874) is a method that stores vectors, for example the key and value cache of a model, in a few bits for each number. `std.sci` has the basic steps of it. You supply the choice of codes and the rotation signs.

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

`kuda eos`, which compiled `.eos` pipeline files, was removed in v0.12.0. So was the TurboQuant library in Go, with its quantizers and cache pages. `std.sci` has the basic TurboQuant steps only. `examples/score.eos` is a pipeline from that time, and nothing in this repository reads it. The old measurements are in [Benchmarks](../BENCHMARKS.md).
