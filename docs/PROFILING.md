# Testing and profiling a Kuda program

Save this file as `audio_test.kd`. The benchmark builds its input once per batch. Only the loop contributes to the time and allocation counts.

```kuda
pkg audio

func fold(seed: usize) -> usize {
    var value = seed
    for i in 0..4096 {
        value = (value ^ (value >> 7)) + (i as usize)
    }
    return value
}

test "nonzero" { assert(fold(128) != 0) }

@performance(p99 = 2ms, allocs = 0)
bench "render block" (b: &mut Bench) {
    arena scratch(4KiB) {
        let frame = arena.alloc_bytes(scratch, 128)
        b.ResetTimer()
        for i in 0..b.N {
            b.Consume(fold(frame.len + i))
        }
        b.StopTimer()
    }
}

bench "single call" { assert(fold(128) != 0) }
```

```sh
kuda test audio_test.kd
kuda test --cover audio_test.kd
kuda test --bench render --cpuprofile cpu.pprof audio_test.kd
kuda pprof --top cpu.pprof
kuda pprof --list fold cpu.pprof
kuda pprof --web cpu.pprof
```

## Choose what runs

- `kuda test` keeps the existing test, property and verification runner. Use `--sim --runs 1024 --seed 1` to run each selected `verify` block, `test` block and `@sim` function on the interpreter. A directory, manifest or `*_test.kd` input includes the package’s test files. An ordinary source file loads the package’s ordinary files. The summary shows the number of blocks, trials per block, total accepted and rejected trials, and explicit virtual filesystem power cuts. A filter that matches no blocks fails. Module tests exercise faults specified in the blocks. Automatic network fault injection requires a Go `verify.SimConfig.Scenario` harness.
- `--bench REGEX` selects named benchmarks, `@bench` functions and functions beginning with `bench_`. Use `--list` to check selection. A file selects a single source. A directory includes its ordinary files and `*_test.kd`. Use `./...` to descend into packages.
- An automatic benchmark performs one operation each time the harness calls it. The runner chooses the loop count. With an explicit `&mut Bench` handle the body runs once per batch. Run one serial `0..b.N` loop to completion. The runner rejects skipped, interrupted or repeated loops. Keep timer calls outside that loop. `ResetTimer` discards setup time and allocation counts, `Consume` keeps a computed value observable, and `StopTimer` excludes cleanup.
- `--cover` and `--coverprofile coverage.json` run compiled `test` blocks with `assert(...)` and report hits per emitted function entry and statement. The denominator is the reachable code emitted for each selected test. Suites, tables, properties, `expect`, `reject`, `@skip` and `@slow` need the default runner. Use `--filter REGEX` to select tests. A filter that also selects a suite, table or property fails before execution.
- `--race` runs compiled tests with the host C compiler's ThreadSanitizer. Linux prefers Clang when installed. This requires a working sanitizer runtime. Run race, coverage and timing passes separately.
- `--target bin` uses the host's POSIX `cc` at `-O3`. If the workload uses `@assert_fact`, FTLC checks the uninstrumented functions first. `--target gopkg` runs the generated pure Go package. `--target wasm32` uses Node and includes the JS-to-Wasm call. Use automatic benchmarks for cross-target runs. Native instrumentation and explicit timers require C23. Wasm omits unsupported memory measurements.

The compiled modes execute application code with the current user's permissions. Use trusted sources. The native worker uses a private directory and an inherited file descriptor for measurements. A timeout or failed assertion stops the run. Regular release builds include no observation hooks.

## Compare repeatable runs

```sh
kuda test --bench render --count 7 --bench-time 250ms --json audio_test.kd > before.json
kuda test --bench render --count 7 --bench-time 250ms --compare before.json --max-regression 5 audio_test.kd
kuda test --bench render --bench-time 20000x --deadline 2666666ns audio_test.kd
```

Each benchmark has a fresh worker process. After warmup, the runner calibrates a batch, then measures five serial rounds by default. `--bench-time` accepts a target duration per round or an exact iteration count up to one million. The report includes the median, raw times in nanoseconds per operation, and the peak resident set size of the native worker. Native allocation counters include successful arena reservations and, on Linux, direct calls linked through the malloc family wrappers. Private allocations inside external libraries can escape those wrappers. Go memory counters cover the worker process.

Use the same workload, hardware and timing settings for both runs. The comparison checks the schema, host, target, compiler and case ID. It requires at least three rounds on each side. A regression fails when the median slowdown exceeds the threshold and every current round is slower than every baseline round. The rule is conservative. Inspect raw samples when the ranges overlap.

## Check callbacks

`@realtime` activates static call-chain checks during verification, compilation and benchmarking. `@performance(p99 = 2ms, allocs = 0)` declares a measured budget. Put it on a benchmark or a function called by a benchmark. Callbacks receive inputs from their caller. A budget alone never registers a function as a benchmark. A separate native pass records callback latency and maximum allocation count per call. Unexercised callback budgets and incomplete traces fail.

For a benchmark with a deadline or p99 budget, the harness measures individual operations after the throughput rounds. The default latency sample count is between 100 and 4,096. An exact iteration count also sets the latency sample count. The report gives the median, p95, p99, p99.9, maximum and number of misses. A single deadline miss fails the command. A percentile budget uses the nearest rank. The allocation budget on the benchmark itself uses allocations per operation across timed rounds.

A 128-frame buffer at 48 kHz has about 2.667 ms until the next buffer. Reserve time for the rest of the audio path. Test under realistic device load. Sampled percentiles cannot certify a deadline.

## Inspect a regression

Use a single profile per invocation. Profiling a benchmark reruns it in a fresh process. Profiling `kuda run` runs the program once and preserves its arguments and standard streams.

```sh
kuda run --cpuprofile app.pprof main.kd
kuda run --profile realtime=callbacks.pprof main.kd
kuda test --bench render --memprofile memory.pprof audio_test.kd
kuda test --bench render --profile realtime=latency.pprof audio_test.kd
kuda pprof --top --diff before.pprof after.pprof
```

| `--profile KIND=FILE` | What the native worker records |
| --- | --- |
| `cpu` | CPU timer samples of Kuda call stacks. Very short workloads can yield no samples. |
| `allocs` | Allocation count and cumulative bytes. `--memprofile` selects this mode. |
| `arena` | Arena allocation count, cumulative bytes and peak offset within an arena. |
| `heap` | Direct heap allocations still live at exit on Linux. |
| `stack` | Instrumented stack depth at Kuda call sites. Treat it as a diagnostic estimate. |
| `fiber`, `steal`, `block` | Fiber dispatches, successful work steals and elapsed park times including rescheduling. |
| `cap`, `gpu` | Bytes and elapsed nanoseconds in successful Plan 9 reads and writes, with `gpu` restricted to `/gpu`. GPU device execution time is outside this measurement. |
| `realtime` | Individual operation durations or annotated callback samples. |

The observer captures up to 32,768 events with up to 32 frames each. Check the dropped count. The standard compressed pprof file includes Kuda source locations. Run `kuda pprof` from the source directory for annotated listings. It uses `go tool pprof` for interactive reports, comparison and the loopback web viewer. Graph views may require Graphviz.

## Editor and MCP

In VS Code, enable workspace trust and `kuda.workspace.trusted` for a project you control. The **Bench** and **Profile CPU** code lenses measure the current single-file source snapshot. CPU hints show each sampled line's share of samples and expire when the source changes.

Start `kuda mcp --workspace . --allow-benchmarks` only for a workspace you trust to execute native code. The optional `kuda_benchmark` tool accepts a workspace-relative `.kd` path, an exact benchmark name and an optional profile kind. It returns JSON timings and source hotspots. It accepts no shell command, inline source or output path.
