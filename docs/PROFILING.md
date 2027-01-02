# Find out what a program costs

Choose the measurement that answers your question.

| Question | Tool | Runs the program |
| --- | --- | --- |
| Where does the CPU spend time? | `kuda build --pprof` | yes |
| Which WebGPU passes take the most time? | `std.gpu.pprof` | yes |
| How often does each part run? | `kuda build --instrument=counts` | yes |
| What do the functions need: code, stack, checks, system calls? | `kuda facts` | no |

The CPU examples on this page use this program, saved as `work.kd`:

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
    var total: u64 = 0
    for i in 0..200000 {
        total ^= Mix(i as u64)
    }
    println("{total}")
}
```

## Profile the CPU

1. Build with `--pprof`, then run with `--cpuprofile`:

   ```sh
   kuda build --pprof -o work work.kd
   ./work --cpuprofile=cpu.pb.gz
   ```

2. Read the profile with Kuda’s built-in viewer.

   ```sh
   kuda pprof top cpu.pb.gz
   kuda pprof top --cum cpu.pb.gz
   ```

   ```text
         flat  flat%   sum%        cum   cum%
        700ms   100%   100%      700ms   100%  main.Mix
            0     0%   100%      700ms   100%  main.main
   ```

`flat` gives the time in the function itself. `cum` includes its callees. Use `kuda pprof top --json cpu.pb.gz` for exact counts and durations.

For a short look, one command builds and runs: `kuda run --cpuprofile=cpu.pb.gz work.kd`.

Good to know:

- This works on `linux/amd64` only.
- The program takes 100 samples in a second of processor time. If it ends sooner than that, run it with more work.
- It keeps the newest 4,096 samples, about 41 seconds of processor time, with up to 64 callers for each.
- It writes the file when `main` returns. A program that ends with `os.exit` writes none.
- Only you can read the file (mode 600).
- `os.argv` still contains the `--cpuprofile` argument.
- Without the argument, a program built with `--pprof` writes to the path in the variable `KUDA_CPUPROFILE`: `KUDA_CPUPROFILE=cpu.pb.gz ./work`. This is for a program that another one starts. The programs that it starts get the variable too, so two of them can write the same file. A program built without `--pprof` does not read it.
- `--pprof` does not go together with `--tape` (`KD3402`) or `--instrument=counts`. If `--instrument=counts` comes second, the build does not say so: you get a program that counts and writes no profile.

## Profile WebGPU render and compute passes

All five live 1440p WebGPU benchmarks (`Dock 07`, `High Pass`, `Whitecaps`, `Cut Glass`, and `Tidal Lock`, `#730`, `#734`) support downloading GPU pass profiles (`pprof` `.pb.gz`). Try the [Dock 07 GPU profile](https://kuda.m31labs.dev/bench/?dock&story&pprof&varied&seed=413&caustics&gpuBudgetMs=6.5). Select **Save pprof** after 54 seconds, then run `kuda pprof top --focus "Oil grade" dock-07.pb.gz` to rank the passes for one shot. To check frame pacing, repeat the benchmark without profiling.

If you run Dock 07 locally with a [GPU solver](../bench/scene3d/live/README.md), add `&pprof&profilePhysics` to the solver URL. Use `kuda pprof top --focus compute.contacts --cum dock-07.pb.gz` to compare the contact solve across shots. Leave out `profilePhysics` to time the solver as one pass. The extra pass boundaries can change GPU scheduling.

For a pause in a live run, use `measure&timings` and **Save JSON**. With GPU timestamps, [`slowFrames`](../bench/scene3d/live/README.md#find-a-pause-in-a-live-run) pairs the eight longest intervals with their frame and camera shot. Compare the time between draws with the gap before GPU work and the time spent drawing. If GPU work dominates, repeat with `pprof` and focus on that shot. These timings cannot establish when a physical display showed the frame.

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

## Count calls and loops

Counts do not depend on the machine or its load, so two runs with the same input give the same numbers.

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

`call` counts how often a function starts, `loop_entry` how often a loop starts, and `source_elem` how many times its body runs. The report goes to standard error when `main` returns. This works on `linux/amd64` and `linux/arm64`, and not for a program with `@realtime`.

The compiler can use the report to choose which functions to expand and which variables to keep in registers:

```sh
kuda build --pgo=counts.txt -o tuned work.kd
```

Measure before you keep it. A loop that calls a small function gains the most, and many programs gain nothing. After you edit the source, make a new report.

## See the cost without a run

```sh
kuda facts --fn Mix work.kd
```

```text
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
     34       0          8      0       0      1     no  main.Mix  []
```

`code`, `frame` and `stack` are in bytes, and `stack` includes the functions it calls. `checks` counts the tests that stay in the program, for example for an index. `arena` says whether the function uses an arena. `unknown` means that the cost depends on a function that is called through a variable. Without `--fn` you get every function and the size of the file.

`--json` prints the same as JSON, and `kuda build --facts` writes it beside the program. `--platform` gives the numbers for `linux/arm64` or `darwin/arm64`.

To keep a cost from growing, state it in the source. The build stops when it is no longer true:

```kuda
@assert_fact(frame_bytes <= 64, system_calls == none)
func Mix(seed: u64) -> u64 {
    return seed ^ (seed >> 7)
}
```

[What Kuda checks, proves and tests](VERIFICATION.md) has this and the other promises, such as `@realtime` and `@budget(stack)`.

## Measure time yourself

`kuda test` has no benchmarks, no coverage and no race detector. To time a part of a program, read the clock before and after it:

```kuda
pkg main

func main() uses /clock:ro, /io/stdout:wo {
    let start = clock.mono_ns()
    var total: u64 = 0
    for i in 0..1000000 {
        total += i as u64
    }
    let took = clock.mono_ns() - start
    println("{total} in {took} ns")
}
```

[Benchmarks](../BENCHMARKS.md) shows how to compare the sizes of programs.
