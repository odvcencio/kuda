# Verification

[[toc]]

`kuda verify` looks for input that breaks your program, before you run it. Pass `--strict` (`#712`) to fail closed with exit status `1` on **any** `UNPROVEN` obligation (including under locked `kuda.toml`), emitting seal-compatible `"status":"FAIL"`/`"PROVED"` JSON. This program builds and prints the right answer, but two of its functions fail for other arguments:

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

A division of floats by zero gives an infinity or a NaN and does not stop the program, so `kuda verify` reports it when the divisor is known to be zero at that point, including `x / 0.0` and `x / d` inside `if d == 0.0`.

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

The verifier can also show that two formulas are the same for every input, without trying them one by one:

```kuda
pkg main

verify "the parts add up"(a: u32, b: u16, c: u16) {
    let x = a as u64
    let y = b as u64
    let z = c as u64
    verify.invariant(x * (y + z) == x * y + x * z, "one total")
}

func main() {}
```

```text
main.kd:3:1: verify block 1 PROVED (1 invariants)
verify passed
```

A block can use unsigned numbers and `bool`, comparisons, additions and products that cannot overflow, a simple `if`, and small functions that return a condition. It can also model a file, a power cut and a clock.

[The example with a log file](https://github.com/odvcencio/kuda/blob/main/examples/verify_wal.kd) checks that a log survives a crash. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#check-a-verification-block) lists all limits.

## Functions that must not wait

Audio code and control loops must be done in time. `@realtime` refuses anything that can block, also in the functions that yours calls:

```kuda no_check
pkg main

@realtime(max_stack = 1KiB, alloc = 0)
func mix(gain: f32, out: []mut f32) uses /io/stdout:wo {
    for i in 0..out.len {
        out[i] *= gain
    }
    println("mixed") // This line can wait, so the build stops.
}

func main() uses /io/stdout:wo {
    var out: [4]f32 = [1.0, 2.0, 3.0, 4.0]
    mix(0.5, out)
}
```

```text
main.kd:4:6: KD3405 at byte 54: mix is @realtime but can block in the system call write: mix -> system.printText
```

It refuses memory from an arena, channels, `par`, `alt`, the network and nearly every system call. A function may read the clock and the process number. `max_stack` limits the stack of the function together with its callees (`KD8003`).

The check needs a program with `main`, or the folder of a package: `kuda check .`. For one file without `main`, `kuda check` prints a note that it did not verify `@realtime`.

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

Without the test for zero, the build stops with `KD3204`. In an `impl` block, `@no_panic` stops the build with `KD2415`. Declare the method outside the block, as in `func (r: &Rect) Area() -> i64`.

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

You can use `code_bytes`, `frame_bytes`, `stack_bytes_max`, `calls`, `checks`, `loops`, `allocates`, `uses_arena`, `constant_time`, `system_calls` and `failure_calls`. `kuda facts` prints these numbers for every function, and `kuda facts --json` prints all of the facts.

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

`@unit` gives a constant a unit. The compiler keeps meters and seconds apart, and knows that a length divided by a time is a speed:

```kuda
pkg main

@unit("m")
const Track: f64 = 400.0

@unit("s")
const Best: f64 = 43.03

@unit("m/s")
const Limit: f64 = 9.0

func main() uses /io/stdout:wo {
    println("{:.2} meters per second", Track / Best)
    println("above the limit: {}", Track / Best > Limit)
}
```

```text
9.30 meters per second
above the limit: true
```

Write `Track + Best`, and the build stops:

```text
main.kd:13:40: KD2903 at byte 192: unit dimensions do not match
```

:::note
Only a constant can have a unit today. `@unit("m")` before a type, such as `type Meters = f64`, stops the build with `KD2415`.
:::

## Secrets

`@constant_time` marks a function that handles a secret, such as a key. The compiler refuses branches, indexing, mutable-memory alias patterns that depend on secret arguments, indirect calls through function values, and variable-latency hardware division (`KD4401`):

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

`kuda check` and `kuda build` check each function that your program uses. In the folder of a library, `kuda check .` checks every function. For one file of a library, run `kuda verify`. No command measures wall-clock timing itself.

## Contracts

`@requires` and `@ensures` before a function say what it expects and what it promises:

```kuda
@requires(amount <= balance)
@ensures(result <= balance)
func withdraw(balance: u64, amount: u64) -> u64 {
    return balance - amount
}
```

`kuda verify` statically checks `@ensures` postconditions across reachable return paths and call-site `@requires` preconditions on top-level non-generic functions over integer types (`u8`–`u64`, `usize`, `i8`–`i64`, `isize`) and `bool`. It reports `PROVED`, `COUNTEREXAMPLE` (exit status `1`), or `UNPROVEN` (exit status `0` by default, or exit status **`1`** under `kuda verify --strict`, `#712`) when a contract or path leaves the decidable fragment (division, remainder, loops, `match`, references, generics, `impl` methods, or arbitrary calls). Unlike default contracts, an `UNPROVEN` `verify` block always exits `1`.

:::warning
`kuda check` and `kuda build` check contract names and types (`KD2601`), but do not enforce `@requires` or `@ensures` at compile time or run time. Only `kuda verify` checks them statically within the decidable fragment above — pass `--strict` in CI so `UNPROVEN` never slips past. Use `guard` or `assert` for a rule that must hold at run time.
:::

Try the interactive contract example in [Playground preset `strict-contracts`](/playground?preset=strict-contracts) once presets ship. On a generic type, `@requires(N >= 1)` is checked at each use (`KD2906`).

## Check the order of steps in a handler

A server must save before it answers. Here, `publish` may change `shown` only after `persist` succeeded:

```kuda
pkg main

var shown: usize

func persist(n: usize) -> !void {
    if n == 0 {
        fail 1
    }
}

func publish(n: usize) -> !void {
    persist(n)?
    shown = n
}

func main() -> !void {
    publish(1)?
}
```

Write the order in a small file, `order.txt`. Each line has a state, an event and the next state:

```text
check main.publish
args main.persist n
0 ok.main.persist 1
1 set.shown=n 2
2 return 2
```

```sh
kuda verify --protocol order.txt main.kd
```

```text
verified 1 protocols, 3 transitions, 6 reachable states
verify passed
```

The compiler follows every branch of the function. Swap the two lines of `publish`, and it reports the path that breaks the order:

```text
main.publish line 12, state 0, event set.shown=n: forbidden transition
  line 12 state 0 held 0 before set.shown=n
```

A protocol can also describe tasks that share a lock, and require that each task gets back to its start. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#check-handler-protocols) explains the format.

## Signed build receipts, facts, proofs, and LRAT

Generate a passing `kuda verify --json` report (or an LRAT verdict JSON with `"verdict": "VERIFIED"` / `"VERIFIED UNSAT"`), then build with `--seal=strict --facts --proof=<verdict.json> --sign-key=<key>` to bind both the facts report and the proof verdict digest into the ML-DSA-65 signed `.kuda.seal` receipt:

```sh
kuda verify --json ./app.kd > app.verify.json
kuda build --seal=strict --facts --proof=app.verify.json --sign-key="$SIGNING_KEY" -o app .
kuda verify-receipt --require-signed --pubkey "$TRUSTED_PUBLIC_KEY" --require-facts --require-proof ./app
```

- `--require-facts` opens `<binary>.facts.json`, refuses symbolic links or races (checking `/proc/self/fd/<fd>` `(dev, ino)` identity), enforces the 16 MiB size cap, and verifies every byte against `facts_sha256`.
- `--require-proof` (or `--proof <path>` for a detached file) validates the proof verdict file against `proof_sha256` embedded in `.kuda.seal`, using the same `/proc/self/fd/<fd>` anti-swap check (4 MiB cap) and strict RFC 8259 JSON parsing. Builds use binary-last 4-file staging (`.proof.json` → `.facts.json` → `.seal.json` → binary) with rollback on detected errors; an abrupt interruption mid-rename can still leave mismatched sidecars. This establishes that the supplied verdict matches the receipt digest and reports a passing verdict; it does not independently prove that the verdict was generated from the executable's source.
- For any function where `mir` is `false`, `--facts` emits `mir_fallback` naming the reason (`direct_flag`, `direct_vector`, `"a stack limit or an assertion of the program"`, or the MIR refusal reason).

For independent unsatisfiability checking, [`examples/lrat`](https://github.com/odvcencio/kuda/tree/main/examples/lrat) is a sealed, pure-Kuda LRAT proof checker (`17,104 B` ELF, `218.65 MB/s` streaming throughput, `4,728 KiB` peak RSS, `65,540 / 262,144` live clauses with `--stats` in `bench/flagship`) that accepts a DIMACS CNF formula and a solver certificate on standard input, deriving the empty clause before accepting.

## Use it in a script

`kuda verify .` reports on every file of the package in this folder (and skips `*_test.kd` — keep `verify` blocks beside production code or in `*_verify.kd`, enforced by `KD7021` under `kuda lint --strict`). `kuda verify cart.kd` reports on that file only, and reads the other files of the package if it uses their names.

`kuda verify` ends with status 0 when it found nothing and 1 on any counterexample (or any `UNPROVEN` obligation with `--strict`). `--json` prints seal-compatible `"status":"PROVED"` / `"status":"FAIL"` data, and MCP `kuda_verify` includes `contracts` (`div_non_zero`, `slice_bounds`):

```sh
kuda verify --strict --json main.kd
```
