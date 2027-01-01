# Profiling, cost facts, and deterministic replay

[[toc]]

Kuda ships built-in measurement and determinism tools with zero external runtime dependencies: CPU sampling profiles (`--pprof`), exact call/loop execution counts (`--instrument=counts` and `--pgo`), static cost reports (`kuda facts` / `--facts` / `@assert_fact`), and byte-exact OS record/replay (`--tape`).

| Question | Tool | Needs execution? | Platforms |
| --- | --- | --- | --- |
| Where does CPU time go? | `kuda build --pprof` / `--cpuprofile` / `KUDA_CPUPROFILE` | Yes | `linux/amd64` |
| How often does each call and loop run? | `kuda build --instrument=counts` (+ `--pgo`) | Yes | `linux/amd64`, `linux/arm64` |
| What code size, stack, checks, and syscalls does each function have? | `kuda facts` / `kuda build --facts` | No | `linux/amd64`, `linux/arm64`, `darwin/arm64` |
| Why did a run fail or behave differently? | `kuda build --tape` | Yes | Records on Linux; replays on Linux and macOS (no Windows) |

All examples below use this workload (`work.kd`):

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

The output uses the standard pprof protobuf-gzip format (mode `0600`), readable by any pprof viewer such as `go tool pprof`:

```sh
go tool pprof -top cpu.pb.gz
go tool pprof -list Mix cpu.pb.gz
go tool pprof -top -diff_base before.pb.gz after.pb.gz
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
