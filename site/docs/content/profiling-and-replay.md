# Profiling, cost facts, and deterministic replay

[[toc]]

Kuda ships built-in measurement and determinism tools with zero external runtime dependencies: CPU sampling profiles (`--pprof`), GPU pass profiles (`std.gpu.pprof`), exact call/loop execution counts (`--instrument=counts` and `--pgo`), static cost reports (`kuda facts` / `--facts` / `@assert_fact`), and byte-exact OS record/replay (`--tape`).

| Question | Tool | Needs execution? | Platforms |
| --- | --- | --- | --- |
| Where does CPU time go? | `kuda build --pprof` / `--cpuprofile` / `KUDA_CPUPROFILE` | Yes | `linux/amd64` |
| Which GPU passes take the most time? | `std.gpu.pprof` | Yes | WebGPU with `timestamp-query` |
| How often does each call and loop run? | `kuda build --instrument=counts` (+ `--pgo`) | Yes | `linux/amd64`, `linux/arm64` |
| What code size, stack, checks, and syscalls does each function have? | `kuda facts` / `kuda build --facts` | No | `linux/amd64`, `linux/arm64`, `darwin/arm64` |
| Why did a run fail or behave differently? | `kuda build --tape` | Yes | Records on Linux; replays on Linux and macOS (no Windows) |

The CPU examples use this workload (`work.kd`).

```kuda
pkg main

func Mix(seed: u64) -> u64 {
    var value = seed
    for i in 0..4096 {
        value = (value ^ (value >> 7)) + (i as u64)
    }
    return value
}

func main() uses /io/stdout:wo {
    var total: u64
    for i in 0..200000 {
        total ^= Mix(i as u64)
    }
    println("{total}")
}
```

## CPU profiling (`--pprof` and `KUDA_CPUPROFILE`)

Build with `--pprof` and run with `--cpuprofile=<path>`:

```sh
kuda build --pprof -o work work.kd
./work --cpuprofile=cpu.pb.gz
```

Or combine build and run in one command:

```sh
kuda run --cpuprofile=cpu.pb.gz work.kd
```

Kuda writes a gzip-compressed pprof file with mode `0600`. Inspect the profile with the built-in viewer.

```sh
kuda pprof top cpu.pb.gz
kuda pprof top --cum cpu.pb.gz
kuda pprof top --json cpu.pb.gz
```

```text
      flat  flat%   sum%        cum   cum%
     700ms   100%   100%      700ms   100%  main.Mix
         0     0%   100%      700ms   100%  main.main
```

Key behavior to remember:

- **Sampling rate & buffer:** Samples at 100 Hz of CPU time and retains the newest `4,096` samples (~41 seconds of CPU time) with up to `64` stack frames each. Very short programs may produce zero samples.
- **When it writes:** Flushes when `main` returns. Calling `os.exit` skips writing the profile.
- **Environment variable:** Without `--cpuprofile`, a `--pprof` binary checks `KUDA_CPUPROFILE=<path>`. Child processes inherit the variable, so watch out for two processes overwriting the same file. Binaries built without `--pprof` ignore `KUDA_CPUPROFILE`.
- **`os.argv`:** The `--cpuprofile` flag remains visible in `os.argv`.
- **Mutual exclusion:** `--pprof` cannot be combined with `--tape` (`KD3402`) or `--instrument=counts`. (If `--instrument=counts` follows `--pprof`, the build emits counts and writes no profile.)

## Profile WebGPU render and compute passes

Try the [Dock 07 GPU profile](https://kuda.m31labs.dev/bench/?dock&story&pprof&varied&seed=413&caustics&gpuBudgetMs=6.5) — all five 1440p WebGPU browser benchmarks (`Dock 07`, `High Pass`, `Whitecaps`, `Cut Glass`, and `Tidal Lock`) expose opt-in WebGPU pass `pprof` downloads (`#733`, `#734`). Select **Save pprof** after 54 seconds (or click **Profile GPU** on a timed live result), then run `kuda pprof top --focus "Oil grade" dock-07.pb.gz` to rank the passes for one shot. To check frame pacing, repeat the benchmark without profiling.

If you run Dock 07 locally with a [GPU solver](https://github.com/odvcencio/kuda/blob/main/bench/scene3d/live/README.md), add `&pprof&profilePhysics` to the solver URL. Use `kuda pprof top --focus compute.contacts --cum dock-07.pb.gz` to compare the contact solve across shots. Leave out `profilePhysics` to time the solver as one pass. The extra pass boundaries can change GPU scheduling.

For a pause in a live run, use `measure&timings` and **Save JSON**. With GPU timestamps, [`slowFrames`](https://github.com/odvcencio/kuda/blob/main/bench/scene3d/live/README.md#find-a-pause-in-a-live-run) pairs the eight longest intervals with their frame and camera shot. Compare the time between draws with the gap before GPU work and the time spent drawing. If GPU work dominates, repeat with `pprof` and focus on that shot. These timings cannot establish when a physical display showed the frame.

Request `timestamp-query` when you create the WebGPU device. Check `adapter.features.has("timestamp-query")` first. If it returns false, keep drawing without profiling. The browser also needs `CompressionStream` for gzip.

Pass your drawing function to `capture`. It records commands on the supplied encoder and leaves submission to the caller. Give each pass a stable `label`, such as `"opaque"` or `"lighting"`.

```kuda
pkg sample

import x.browser
import std.gpu.pprof as gpu

@export("capture")
func capture(device: browser.Value, draw: browser.Value) -> browser.Value {
    let p = gpu.create(device, "Harbor")
    let enc = device.createCommandEncoder()
    gpu.observe(p, enc, "Arrival")
    draw(enc)
    device.queue.submit([enc.finish()])
    return browser.Await(gpu.finish(p))
}
```

Save `result.blob` as `harbor.pb.gz`. For example, set a download link’s `href` to `browser.Global().URL.createObjectURL(result.blob)` and its `download` to the filename. Revoke the URL when you remove the link.

```sh
kuda pprof top harbor.pb.gz
kuda pprof top --cum harbor.pb.gz
kuda pprof top --focus Arrival harbor.pb.gz
kuda pprof top --json harbor.pb.gz
```

The first command ranks passes by the sum of their GPU durations. A render pass labeled `opaque` appears as `render.opaque`. The `passes` column counts executions, including any too short for the timer to distinguish from zero. The cumulative view also shows the group `Arrival` and the whole capture `Harbor`. Use `--focus` with an exact frame name to include only stacks containing it. Percentages then refer to that selection. JSON reports nanoseconds and execution counts.

The profile excludes CPU work, copies outside passes, waits before submission and display time. GPU work can overlap. The sum of the pass durations can differ from elapsed time.

For a longer capture, call `gpu.observe` once per fresh encoder and reuse the profile. Use a shot or phase name as the group, or `""` to omit it. Submit all observed encoders before calling `gpu.finish` once. It reads the queries together and releases them. Call `gpu.destroy(p)` if you abandon the capture.

Existing `timestampWrites` stay with their owner. The result reports those passes in `skipped` and the recorded ones in `passes`, with their total in `gpuNs`. Capture up to 524,288 passes, 4,096 distinct names and 4,096 distinct stacks. A missing or reversed timestamp fails the capture. Use a separate run for frame pacing because extra timestamps can affect performance.

### Focus on a single frame

Open a [short Dock 07 profile](https://kuda.m31labs.dev/bench/?dock&story&sample&pprof&profileFrames&varied&seed=413&caustics&gpuBudgetMs=6.5). Select **Save JSON** and **Save pprof** from the same run. Read `profileLabel` in a `slowFrames` row. For example, if the label is `Frame 256`, run `kuda pprof top --focus "Frame 256" dock-07.pb.gz`. The frame number depends on the run.

In your own renderer, record the pass count before and after drawing. You can decide which frames to label after submitting the work and before calling `gpu.finish`.

```kuda
let first = gpu.passCount(p)
draw(enc)
let limit = gpu.passCount(p)
if first < limit {
    gpu.labelRange(p, first, limit, "Frame 256")
}
```

`gpu.labelRange` adds a name beneath the existing group for measured passes from `first` up to, but excluding, `limit`. Passes skipped because they own their timestamps do not advance the count. Use nonempty ranges that do not overlap. Reuse a name to combine separate ranges. Each pass still contributes once to its original group and to the whole capture.

## Deterministic counts and PGO (`--instrument=counts`)

Wall-clock sampling varies with machine load. Exact instrumentation counts produce identical numbers for identical inputs:

```sh
kuda build --instrument=counts -o counted work.kd
./counted 2> counts.txt
```

```text
kuda-count main.main:call#0 line=11 count=1
kuda-count main.main:loop_entry#0 line=13 count=1
kuda-count main.main:source_elem#0 line=13 count=200000
kuda-count main.Mix:call#0 line=3 count=200000
kuda-count main.Mix:loop_entry#0 line=5 count=200000
kuda-count main.Mix:source_elem#0 line=5 count=819200000
```

- `call` counts function entries.
- `loop_entry` counts how many times a loop started.
- `source_elem` counts loop body iterations.

Feed the report back into a release build for profile-guided inlining and register allocation:

```sh
kuda build --pgo=counts.txt -o tuned work.kd
```

Always benchmark before keeping `--pgo`: hot loops calling tiny helpers gain the most, while others see no change. Regenerate `counts.txt` after editing source files. Note that `--instrument=counts` is unavailable on programs with `@realtime`.

## Static cost inspection (`kuda facts`)

`kuda facts` inspects machine code size, stack usage, retained bounds checks, loops, arena usage, and reachable syscalls **without executing the binary**:

```sh
kuda facts --fn Mix work.kd
```

```text
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
     34       0          8      0       0      1     no  main.Mix  []
```

- `code`, `frame`, and `stack` are in bytes (`stack` includes callees; indirect calls show `unknown`).
- `checks` counts runtime checks (such as bounds checks) that remain after compiler elision.
- Pass `--json` for structured output, `--platform=linux/arm64` or `--platform=darwin/arm64` for cross-target estimates, or `kuda build --facts` to write `<bin>.facts.json` beside the executable (compatible with [`verify-receipt --require-facts`](/docs/cells-and-sealing)).
- `--facts` cannot be combined with `--instrument=counts` or `--tape` because instrumentation alters codegen.

Pin cost budgets directly in source with `@assert_fact` so regressions fail the build:

```kuda
pkg main

@assert_fact(frame_bytes <= 64, system_calls == none)
func Mix(seed: u64) -> u64 {
    return seed ^ (seed >> 7)
}

func main() uses /io/stdout:wo {
    println("{}", Mix(42))
}
```

```text
42
```

Notice that `kuda build` skips `@assert_fact` checks when `--instrument=counts` or `--tape` is enabled and prints a note.

## Deterministic record and replay (`--tape`)

`kuda build --tape` compiles a program that records every OS boundary interaction — clock reads, CLI arguments, file I/O, stdin, network traffic, child-process outcomes, and declared environment variables — into a **tape** file. Replaying from that tape reproduces the exact stdout and exit status without touching the clock, filesystem, or network.

```sh
kuda build --tape -o ./report report.kd
```

### Environment variables on tape

When `os.env` reads a variable whose name isn't a compile-time constant, `--tape` requires you to state which variables to capture:

| Flag | What gets recorded on the tape |
| --- | --- |
| (default) | Environment variables named by literal `os.env("NAME")` calls |
| `--tape-env=NAME,...` | Additional named variables (any other `os.env` lookup returns `none` during both recording and replay) |
| `--tape-env=all` | Entire environment (avoid if it holds secrets!) |

### Cross-platform replay

| Build target | Can record? | Can replay? |
| --- | --- | --- |
| `linux/amd64`, `linux/arm64` | Yes | Yes |
| `darwin/arm64` | No | Yes (replays tapes recorded on Linux via `KUDA_REPLAY=<file>`) |
| `windows/amd64` | No (`--tape` unsupported) | No |

`kuda sim` builds a program once with `--tape` and runs multiple seeds twice each (default: 10 seeds starting at `1`, 30s timeout, 256 KiB stdout cap) to verify determinism. Pass `--no-determinism` to skip the second execution per seed.

## Manual timing in Kuda

For quick micro-benchmarks, measure monotonic nanoseconds with `clock.mono_ns()`:

```kuda
pkg main

func main() uses /clock:ro, /io/stdout:wo {
    let start = clock.mono_ns()
    var total: u64
    for i in 0..1000000 {
        total += i as u64
    }
    let took = clock.mono_ns() - start
    println("{total} in {took} ns")
}
```

See [Testing](/docs/testing), [Verification](/docs/verification), and [docs/PROFILING.md](https://github.com/odvcencio/kuda/blob/main/docs/PROFILING.md) for more details.
