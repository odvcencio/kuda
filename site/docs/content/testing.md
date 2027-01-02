# Testing and profiling

[[toc]]

A test is a block in your source. `kuda test` runs all of them, and `kuda build` leaves them out.

```kuda
pkg main

func fold(seed: usize) -> usize {
    var value = seed
    for i in 0..4096 {
        value = (value ^ (value >> 7)) + i
    }
    return value
}

test "fold is never zero" {
    assert(fold(128) != 0)
}

test "fold of zero" {
    assert(fold(0) == 1)
}
```

```sh
kuda test fold.kd
```

```text
PASS fold is never zero
fold.kd:16: assertion failed: fold(0) == 1
FAIL fold of zero
tests=2 passed=1 failed=1
```

The second test is wrong on purpose. The message names the line and repeats the condition. Each test runs in a process of its own, so a failure does not stop the others.

## Where tests live

- In the same file as the code, as above.
- In a file that ends in `_test.kd`, in the same folder. It starts with the same `pkg` line and can use the private names of the package.

`kuda test .` runs the tests of the package in the current folder. `kuda test cart.kd` runs only the tests in that file. The file can use names from the other files of its package, because the command reads those too.

## Write a good test

A test has one tool: `assert`. A text after the condition replaces the condition in the message, as in `assert(n == 4, "n must be 4")`. Put a small function around a check that you repeat:

```kuda
pkg main

func clamp(x: i64, lo: i64, hi: i64) -> i64 {
    if x < lo {
        return lo
    }
    return if x > hi { hi } else { x }
}

struct Case {
    x: i64,
    want: i64,
}

test "clamp" {
    let cases: [3]Case = [Case.{ x: -5, want: 0 }, Case.{ x: 5, want: 5 }, Case.{ x: 42, want: 10 }]
    for c in cases {
        assert(clamp(c.x, 0, 10) == c.want)
    }
}
```

For a rule that must hold for all inputs, use a `verify` block instead: [Verification](/docs/verification) shows how.

:::note
Kuda has words for test suites, tables, properties and benchmarks: `unit`, `table`, `property`, `bench` and `expect`. This compiler does not run them and stops with `KD2415`. Write `test` blocks with `assert`.
:::

## Run some of the tests

| Command | What it runs |
| --- | --- |
| `kuda test fold.kd` | All tests of this file, also when it is one file of a larger package |
| `kuda test .` | All tests of the package in this folder |
| `kuda test ./...` | Run tests recursively across packages (respecting nested `kuda.toml` boundaries) |
| `kuda test --cell .` | Run each test inside an isolated Linux cell with private filesystem and no network |
| `kuda test --embed name=path .` | Supply repeatable `@embed_bytes`/`@embed_str` assets directly during test runs |
| `kuda test --fn fold .` | The tests that reach the function `fold`, also through other functions |
| `kuda test --changed .` | The tests whose code changed since they last passed |
| `kuda test --list fold.kd` | None: it prints their names |

`--changed` keeps its notes in `.kuda/test-digests`. Leave that file out of version control.

| Status | Meaning |
| --- | --- |
| 0 | All tests passed |
| 1 | A test failed |
| 2 | The command line is wrong, or the tests do not compile |

## See what a function costs

`kuda facts` needs no run. It reads the finished machine code:

```sh
kuda facts hello.kd
```

```text
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
    208     112        152      2       0      1     no  system.printText  [write]
     82      48        208      1       0      0     no  main.main  [write]
     58      16         32      0       0      0     no  system.sys  [write]
     31      16         32      0       0      0     no  system.readWord  []
functions=4 code=379 file=730 data=578936 stack=208
```

`code` and `frame` are bytes. `stack` is the most that the function and everything below it can need. `checks` counts the tests for indexes, divisions and `assert`.

`--json` prints this as data, and `kuda build --facts` writes it next to the program. To keep a number from growing, use [`@assert_fact`](/docs/verification).

## Count loops and calls

A count is the same on every machine, so it is good for comparing two versions. The commands from here on need a program with `main`. Save the one under [Measure a time](#measure-a-time) as `time.kd`:

```sh
kuda build --instrument=counts -o counted time.kd
./counted
```

At its end the program prints one line for each call and loop, with the number of times it ran:

```text
kuda-count main.fold:call#0 line=3 count=20000
kuda-count main.fold:source_elem#0 line=5 count=81920000
```

These are two of its six lines. The first counts the calls of `fold`, and the second the rounds of its loop. [Closures and iterators](/docs/closures-and-iterators) has another example.

## Find the slow part

`--cpuprofile` stops the program 100 times a second and notes where it is. It works on Linux for amd64:

```sh
kuda run --cpuprofile=cpu.pprof time.kd
```

The file has the format of `pprof`. Open it with `go tool pprof -top cpu.pprof` or another program that reads that format. To build a program that can do this later, add `--pprof`:

```sh
kuda build --pprof -o timed time.kd
./timed --cpuprofile=cpu.pprof
```

## Measure a time

Read the clock before and after. Use the results, so that the compiler cannot leave the work out:

```kuda
pkg main

func fold(seed: usize) -> usize {
    var value = seed
    for i in 0..4096 {
        value = (value ^ (value >> 7)) + i
    }
    return value
}

func main() uses /io/stdout:wo, /clock:ro {
    let rounds = 20000
    let start = clock.mono_ns()
    var total: usize = 0
    for i in 0..rounds {
        total ^= fold(i)
    }
    let spent = clock.mono_ns() - start
    println("{} ns for each call", spent / rounds)
    println("checksum {}", total % 1000)
}
```

Run it several times and compare the middle value. Other programs on the machine change the numbers.

## Record a run and play it again

A program built with `--tape` can write down everything that it reads from the system. A second run takes it all from the file, so it repeats a bug exactly, even on another day:

```sh
kuda build --tape -o hello hello.kd
KUDA_RECORD=run.tape ./hello
KUDA_REPLAY=run.tape ./hello
kuda tape list run.tape
```

```text
hello, kuda
hello, kuda
0 start result=1 bytes=8 args=1 vars=0
1 write result=11 bytes=0
2 write result=1 bytes=0
3 exit_group result=0 bytes=0
calls=3 bytes=8 tape=192 platform=linux/amd64 exit=0
```

The `start` line has the number of arguments and of environment variables, and the bytes that they take. A tape keeps only the variables that your program names, as in `os.env("HOME")`. If the program computes a name, the build stops and asks you to list the variables: `--tape-env=HOME,LANG`. `kuda tape diff a.tape b.tape` finds the first difference between two runs.

A replay can also stop at a line and show the values there. `KUDA_REPLAY_BREAK=hello.kd:4` stops before line 4 of `hello.kd`. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#look-inside-a-replay) has an example.

:::warning
A tape holds every byte that the program read, and the values of the variables that it names. Treat it like the data in it, and do not share one that may hold a password.
:::
