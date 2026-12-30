# Verification

[[toc]]

`kuda verify` looks for input that breaks your program, before you run it. This program builds and prints the right answer, but two of its functions fail for other arguments:

```kuda
pkg main

func at(xs: []i64, i: usize) -> i64 {
    return xs[i]
}

func ratio(a: i64, b: i64) -> i64 {
    return a / b
}

func main() uses /io/stdout:wo {
    let xs: [3]i64 = [1, 2, 3]
    println("{} {}", at(xs[..], 2), ratio(6, 2))
}
```

```sh
kuda verify main.kd
```

```text
main.kd:4:12: slice_bounds COUNTEREXAMPLE at byte 59
main.kd:8:14: div_non_zero COUNTEREXAMPLE at byte 117
```

Handle the bad case first, and `kuda verify` prints `verify passed`. The program itself still prints `3 3`:

```kuda
pkg main

func at(xs: []i64, i: usize) -> i64 {
    guard i < xs.len else {
        return 0
    }
    return xs[i]
}

func ratio(a: i64, b: i64) -> i64 {
    guard b != 0 else {
        return 0
    }
    return a / b
}

func main() uses /io/stdout:wo {
    let xs: [3]i64 = [1, 2, 3]
    println("{} {}", at(xs[..], 2), ratio(6, 2))
}
```

```text
3 3
```

:::warning
A counterexample is a real problem. The opposite is weaker: `verify passed` means that the search found nothing, not that nothing is there. The checks at run time stay in the program in both cases.
:::

## Prove a rule

A `verify` block states something that must hold for all inputs. Here, two groups that each have a majority always share a voter:

```kuda
pkg main

func majority(yes: usize, others: usize) -> bool {
    return yes > others
}

verify "two majorities share a voter"(a: usize, not_a: usize, b: usize, not_b: usize) {
    verify.invariant(!majority(a, not_a) || !majority(b, not_b) || a > not_b || b > not_a, "majorities overlap")
}

func main() {}
```

```text
main.kd:7:1: verify block 1 PROVED (1 invariants)
verify passed
```

There are three answers:

| Answer | Meaning |
| --- | --- |
| `PROVED` | The rule holds for every value of the parameters |
| `COUNTEREXAMPLE` | The rule is false. The message lists values that break it |
| `UNPROVEN` | The verifier cannot tell. The command fails, so that you notice |

Claim that two bytes never add up to more than 300, and you get the values that do:

```kuda
pkg main

verify "the sum fits"(a: u8, b: u8) {
    let sum: u64 = (a as u64) + (b as u64)
    verify.invariant(sum <= 300, "sum <= 300")
}

func main() {}
```

```text
main.kd:5:22: verify block 1 COUNTEREXAMPLE (0 invariants) false_invariant inputs [255,255]
```

A block can use unsigned numbers and `bool`, comparisons, additions and products that cannot overflow, a simple `if`, and small functions that return a condition. It can also model a file, a power cut and a clock.

[The example with a log file](https://github.com/odvcencio/kuda/blob/main/examples/verify_wal.kd) checks that a log survives a crash. [The compiler's reference](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md) lists all limits.

## Functions that must not wait

Audio code and control loops must be done in time. `@realtime` refuses anything that can block, also in the functions that yours calls:

```kuda no_check
@realtime(max_stack = 1KiB, alloc = 0)
func mix(gain: f32, out: []mut f32) uses /io/stdout:wo {
    for i in 0..out.len {
        out[i] *= gain
    }
    println("mixed") // KD3405: can block in the system call write
}
```

It refuses memory from an arena, channels, `par`, `alt`, the network and nearly every system call. Only to read the clock and the process number is allowed. `max_stack` limits the stack of the function together with its callees (`KD8003`).

`@realtime` does not measure time. A loop without an end passes, and so does an index that can be out of range.

## Functions that must not stop

`@no_panic` refuses a function that can end the program, for example with an index or a division:

```kuda
pkg main

@no_panic
func ratio(a: i64, b: i64) -> i64 {
    if b == 0 {
        return 0
    }
    return a / b
}

func main() uses /io/stdout:wo {
    println("{} {}", ratio(6, 2), ratio(6, 0))
}
```

```text
3 0
```

Without the test for zero, the build stops with `KD3204`.

## Facts about the cost

`@assert_fact` states what a function may cost, and the build measures it:

```kuda
pkg main

@assert_fact(allocates == none, system_calls == none)
@assert_fact(frame_bytes <= 256)
func twice(x: i64) -> i64 {
    return x * 2
}

func main() uses /io/stdout:wo {
    println("{}", twice(21))
}
```

```text
42
```

Add a `println` to `twice`, and the build says what it found:

```text
main.kd:3:1: KD3403 @assert_fact(system_calls == none) is false for main.twice: system_calls is write
```

You can use `code_bytes`, `frame_bytes`, `stack_bytes_max`, `calls`, `checks`, `loops`, `allocates`, `uses_arena`, `system_calls` and `failure_calls`. `kuda facts` prints the same numbers for every function.

## State machines

`@fsm` and `@transition` describe which states follow each other. The compiler checks that every state can be reached and that only the final ones have no way out:

```kuda
pkg main

@fsm(initial = Closed, terminal = Failed)
@transition("Closed -> Opening", "Opening -> Open | Failed", "Open -> Closed")
enum Link : u8 {
    Closed,
    Opening,
    Open,
    Failed,
}

func main() -> !i32 uses /io/stdout:wo {
    let first = Link_initial()
    let next = Link_transition(first, .Opening)?
    println("can open: {}", Link_can_transition(next, .Open))
    println("finished: {}", Link_is_terminal(next))
    println("states: {}", Link_state_count())
    return 0
}
```

```text
can open: true
finished: false
states: 4
```

The compiler writes the five functions `Link_initial`, `Link_transition`, `Link_can_transition`, `Link_is_terminal` and `Link_state_count`. A step that is not in the list, such as from `Closed` to `Open`, fails when the program runs. Several final states go into one string: `terminal = "Done | Failed"`.

| Code | Meaning |
| --- | --- |
| `KD2701` | The attributes are not valid, for example because a state does not exist |
| `KD2702` | A state cannot be reached |
| `KD2703` | A state that is not final has no way out |

## Units

`@unit` keeps meters and seconds apart, and knows that a length divided by a time is something else again:

```kuda no_check
@unit("m")
type Meters = f64

@unit("s")
type Seconds = f64

func speed(d: Meters, t: Seconds) -> f64 {
    return d / t
}

func wrong(d: Meters, t: Seconds) -> f64 {
    return d + t // KD2903: unit dimensions do not match
}
```

## Secrets

`@constant_time` marks a function that handles a secret, such as a key. The compiler refuses a branch or an index that depends on its arguments, and a division that the processor does in one instruction (`KD4401`). The time of these could tell an attacker something:

```kuda
pkg main

@constant_time
func same(a: []u8, b: []u8) -> bool {
    var diff: u8 = 0
    for i in 0..a.len {
        diff |= a[i] ^ b[i]
    }
    return diff == 0
}

func main() uses /io/stdout:wo {
    println("{}", same(b"key1", b"key1"))
}
```

```text
true
```

`kuda check` and `kuda build` check each function that your program uses. For a library, run `kuda verify`. No command measures the time itself.

## Contracts

`@requires` and `@ensures` before a function say what it expects and what it promises:

```kuda
@requires(amount <= balance)
@ensures(result <= balance)
func withdraw(balance: u64, amount: u64) -> u64 {
    return balance - amount
}
```

:::warning
The compiler checks that a contract makes sense, for example that it names real parameters (`KD2601`). It does not check that callers respect `@requires` or that the function keeps `@ensures`, neither when you build nor when the program runs. Use `guard` or `assert` for a rule that must hold, and a `verify` block for one that you want to prove.
:::

On a generic type, `@requires(N >= 1)` is checked at each use (`KD2906`).

## Check the order of steps in a handler

A server must save before it answers. You can write such an order in a small file and check your code against it with `kuda verify --protocol order.txt main.kd`. The compiler follows every branch of the handler and reports a path that breaks the order. [The compiler's reference](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md) explains the format.

## Use it in a script

`kuda verify .` reports on every file of the package in this folder. `kuda verify cart.kd` reports on that file only, and reads the other files of the package if it uses their names.

`kuda verify` ends with status 0 when it found nothing and 1 when it found something. `--json` prints the same as data:

```sh
kuda verify --json main.kd
```
