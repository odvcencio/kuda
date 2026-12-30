# Find out what a program costs

Kuda has three tools for this. Each answers another question:

| Question | Tool | Runs the program |
| --- | --- | --- |
| Where does the time go? | `kuda build --pprof` | yes |
| How often does each part run? | `kuda build --instrument=counts` | yes |
| What do the functions need: code, stack, checks, system calls? | `kuda facts` | no |

The examples on this page use this program, saved as `work.kd`:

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

## See where the time goes

1. Build with `--pprof`, then run with `--cpuprofile`:

   ```sh
   kuda build --pprof -o work work.kd
   ./work --cpuprofile=cpu.pb.gz
   ```

2. Open the profile. It is in the pprof format, which `go tool pprof` and other viewers read. The viewer is not a part of Kuda.

   ```sh
   go tool pprof -top cpu.pb.gz
   go tool pprof -list Mix cpu.pb.gz
   ```

   ```text
         flat  flat%   sum%        cum   cum%
        700ms   100%   100%      700ms   100%  main.Mix
            0     0%   100%      700ms   100%  main.main
   ```

`flat` is time in the function itself, `cum` is time in the function and everything it calls. `-list` shows the time for each source line, so start it in the folder of the source. `go tool pprof -http=localhost:8080 cpu.pb.gz` shows the profile in a browser; its graphs can need Graphviz. `go tool pprof -top -diff_base before.pb.gz after.pb.gz` compares two profiles.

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
