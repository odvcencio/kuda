# What Kuda checks, proves and tests

This page is for people who want to know how far they can trust a Kuda program that builds. It shows how to have a rule proved, which promises the compiler enforces, and which it does not.

| Command | What a success means |
| --- | --- |
| `kuda check .` | The program compiles. Types, error cases, the `uses` row of `main` and the promises in the table below hold. |
| `kuda verify .` | The same, and every `verify` block is proved for all inputs. |
| `kuda test .` | The `test` blocks passed for the values that they use. |

The dot is the package in this folder. `kuda verify cart.kd` and `kuda test cart.kd` report on one file of it.

A program that passes all three can still fail for a reason that you did not state. Indexes, divisions and `assert` are therefore also checked while the program runs. A failed check prints the file and line and ends the program with status 70.

## Prove a rule

Put a small decision into a function and write down what must always be true. A `verify` block takes parameters and stands for every value that they can have. Save this as `vote.kd`:

```kuda
pkg main

// A voter gives one vote per term. 0 means "no vote yet".
func Accepts(term: u64, vote: u64, newTerm: u64, candidate: u64) -> bool {
    return newTerm > term || (newTerm == term && (vote == 0 || vote == candidate))
}

verify "one vote per term"(term: u64, vote: u64, newTerm: u64, candidate: u64) {
    verify.invariant(!Accepts(term, vote, newTerm, candidate) || newTerm != term || vote == 0 || vote == candidate, "a second candidate gets no vote")
}
```

```text
$ kuda verify vote.kd
vote.kd:8:1: verify block 1 PROVED (1 invariants)
verify passed
```

A block can also follow values through assignments and `if`:

```kuda
pkg main

verify "a batch stops at the end of the log"(start: u64, end: u64, budget: u64) {
    var from = start
    if from > end {
        from = end
    }
    var work = end - from
    if work > budget {
        work = budget
    }
    verify.invariant(from + work <= end, "never past the end")
}
```

Each block has one of three results. The last two end the command with status 1.

| Result | Meaning |
| --- | --- |
| `PROVED` | The invariants hold for all inputs. |
| `COUNTEREXAMPLE` | One is false. The message shows inputs that break it, in the order of the parameters. |
| `UNPROVEN` | The verifier could not decide. This is not a statement about your program. |

What it can decide:

- Comparisons of unsigned numbers and Boolean values, joined with `!`, `&&` and `||`.
- Sums, differences and products that cannot overflow.
- Whether two such sums of products are equal, as in `r * (a + b) == r * a + r * b`.
- Other arithmetic on inputs with at most 65,536 combinations, such as two bytes. It tries all of them.
- Calls of functions in the same file with one `return` of a Boolean value and up to eight parameters.
- State machines declared with `@fsm`, and a model of file writes that can be cut off by a crash. It can compare the bytes that survive. `examples/verify_wal.kd` shows both a log and a lease.

Loops, general function calls and tasks are outside this. If a rule comes back `UNPROVEN`, move the decision into a function with a single `return`. The compiler manual has [the full model and its limits](../kudac/standalone/README.md#check-a-verification-block).

A proof covers the block, not the code around it. The function `Accepts` is proved, and whether your program calls it at the right time is not.

## Find a missing check

`kuda verify` also tries each function alone, with zero for each number and an empty slice for each slice. This one passes `kuda check`:

```kuda
pkg main

func Average(total: u64, count: u64) -> u64 {
    return total / count
}
```

```text
$ kuda verify average.kd
average.kd:4:18: div_non_zero COUNTEREXAMPLE at byte 73
```

Handle the case first, and it passes:

```kuda
pkg main

func Average(total: u64, count: u64) -> u64 {
    guard count != 0 else {
        return 0
    }
    return total / count
}
```

`xs[0]` on a slice that may be empty is reported in the same way, as `slice_bounds`.

This holds for whole numbers, with `/` and with `%`. A division of floats by zero gives an infinity or a NaN and does not stop the program, so a float divisor that can be zero is not reported. This function passes:

```kuda
pkg main

func Ratio(part: f64, whole: f64) -> f64 {
    return part / whole
}
```

The verifier reports a float divisor that it knows is zero where the division runs.

```kuda
pkg main

const Rate: f64 = 0.0

func Hours(work: f64) -> f64 {
    return work / Rate
}
```

```text
$ kuda verify hours.kd
hours.kd:6:17: div_non_zero COUNTEREXAMPLE at byte 80
```

The verifier knows that these are zero: a literal such as `0.0`, `0.0f64` or `-0.0`, a constant of the same package that is zero, and a `let` or `var` that has no other value at that place. A `var` that an `if`, a loop or a `&mut` can change counts as a divisor that can be zero.

A comparison can establish that a divisor is zero in one branch. For example, `if d == 0.0 { return 1.0 / d }` reports `div_non_zero COUNTEREXAMPLE`. The same applies in the failure block of `guard d != 0.0`. Assigning a new value to `d` or leaving the block ends that inference.

Sometimes the verifier does not know the type of the numbers. It then says `UNPROVEN`, and the command still ends with status 1. This happens in a function with a type parameter, because a call can choose `i64` or `f64`:

```kuda
pkg main

func Share<T>(part: T, whole: T) -> T {
    return part / whole
}
```

```text
$ kuda verify share.kd
share.kd:4:17: div_non_zero UNPROVEN at byte 66: the divisor can be zero, and the type of the division is unknown
```

It does not look at `x /= y`, and it does not follow a divisor through a cast or a reference, such as `n / (xs.len as u64)`. Such a division by zero is not reported.

**This search finds mistakes with zero and with empty slices, and no others.** `total / (count - 5)` passes, and so does `xs[2]` after a check that `xs` is not empty. Both can stop the program. Only a `verify` block is proved for all inputs.

## Promises that the compiler enforces

Write one of these before a function or a type. If it is false, the command stops.

| Promise | What it says | Code | Found by |
| --- | --- | --- | --- |
| `@no_panic` | No division or index in it can stop the program | `KD3204` | `check` |
| `@realtime(max_stack = 1KiB, alloc = 0)` | It never waits, never allocates and stays within the stack | `KD3405` and others | `check` |
| `@budget(steps = 100)` | It takes at most so many steps | `KD8005` | `check` |
| `@budget(stack = 4KiB)` | It needs at most so much stack | `KD8003` | `check` |
| `@budget(threads = 4)` | No `par` in it has more branches | `KD3006` | `check` |
| `@prove_elided` | No index check is left in it at run time | `KD2505` | `check` |
| `@assert_fact(frame_bytes <= 64)` | Its measured cost, see `kuda facts` | `KD3403` | `check` and `build` |
| `@constant_time` | No branch, no index and no hardware division depends on a parameter | `KD4401` | `check`, `build` and `verify` |
| `@wire(size = 8)` | The fields of the struct add up to this size | `KD2201` | `check` |
| `@fsm` and `@transition` | Every state can be reached, and none is a dead end by mistake | `KD2702`, `KD2703` | `check` |
| `@requires(N > 0)` on a struct | The `const` parameter `N` fits, for each use of the struct | `KD2906` | `check` |

`@no_panic` accepts a division after a `guard` that excludes zero. It refuses every `xs[i]`, also after a check of the length. Use `for x in xs` in such a function.

`check` and `build` look for `@constant_time` at the functions that the program uses, also in their machine code, and track secret writes through local mutable aliases (`&mut v`, `&mut buf[0]`, `&mut s.x`, slice aliases, and parenthesized deref writes `(*q).x`). `verify` reads the source of every function in the package. For each function where `constant_time` is `true` (outside `--instrument` and `--tape` builds), `--facts` records `ct_scope` as `arch=<arch>,checks=no_var_div+no_secret_branch+no_secret_index+no_indirect_call`. Transitive `KD4202` capability allowlist checks also apply across all imported packages (including `/window:rw` and `/window:ctl` in `kudac/pkg.kd`). **No command measures that the code takes the same time for each secret.**

`@budget(steps)` counts statements. A loop with bounds that the compiler cannot see needs `@loop_bound(n)`, which it takes on trust.

On a method in an `impl` block or a trait, the build refuses `@no_panic`, `@budget(steps)` and `@deterministic` (`KD2415`), because it cannot check them there yet.

## Function contracts (`@requires` and `@ensures`)

`kuda verify` statically checks `@requires(...)` and `@ensures(...)` on top-level non-generic functions over integer types (`u8`..`u64`, `usize`, `i8`..`i64`, `isize`) and `bool`, reusing the same immutable order, overflow-checked arithmetic, and finite-domain solver as `verify` blocks:

- **`@ensures` postconditions:** assuming the function's `@requires(...)` clauses, checks that every reachable return path satisfies every `@ensures(...)` clause with `result` bound to the returned expression and parameter names referring to the immutable entry parameter values (not shadowing locals).
- **Call-site `@requires` preconditions:** at each call to a unique top-level function `g` declaring `@requires(...)`, checks that the caller's `@requires(...)` plus dominating `if` / `else` / `guard` / short-circuit `&&`/`||` path conditions imply `g`'s preconditions with formals substituted by actual arguments in an isolated callee frame (no variable capture). Verification is modular (assume-guarantee), so mutual recursion terminates without inlining.

Contract results are emitted alongside `verify` blocks (in stdout and under `"verify_blocks"` in `--json`, using `ensures_proved`/`ensures_violated`/`ensures_unproven` and `requires_proved`/`requires_violated`/`requires_unproven`):

| Result | Exit status | Meaning |
| --- | --- | --- |
| `PROVED` | `0` | Every return path (for `@ensures`) or every precondition clause (for a call site) is proved in the decidable fragment. |
| `COUNTEREXAMPLE` | `1` | Concrete replay confirmed an input tuple that satisfies the enclosing `@requires`, reaches the return or call site without overflow, and evaluates the target contract to `false`. |
| `UNPROVEN` | `0` | At least one path or expression exceeded the decidable fragment (for example `/`, `%`, loops, `match`, non-scalar/reference/field/index expressions, arbitrary calls in values, generics, potential overflow, or exhausted solver tables). This is never reported as `PROVED`. |

Unlike contract `UNPROVEN`, an `UNPROVEN` `verify` block still ends `kuda verify` with status `1`.

Pass **`--strict`** (`kuda verify --strict`, `#712`) to fail closed (exit `1`) on **any** `UNPROVEN` obligation—including locked `kuda.toml` projects—and add `--json` (`kuda verify --strict --json`) for seal-compatible `"status":"FAIL"` / `"PROVED"` JSON. Pass **`--receipt`** (`kuda verify --receipt [--strict] <file|dir>`) to emit a canonical `kuda-receipt-1` JSON document; with `--strict`, `kuda verify --receipt --strict` exits `1` on any `UNPROVEN` or `REFUTED` obligation and `0` only when `status == "PROVED"`. Separately, `kuda mcp` (`kuda_verify`) returns structured `contracts` entries (`div_non_zero`, `slice_bounds`) with `ok: true` / `isError: false` even when findings are `UNPROVEN` and omits a top-level `"status"` field.

```kuda
pkg main

@requires(balance >= amount)
@ensures(result <= balance)
func Settle(balance: u64, amount: u64) -> u64 {
    return balance - amount
}

func BadCaller(balance: u64, amount: u64) -> u64 {
    return Settle(balance, amount) // COUNTEREXAMPLE: requires_violated inputs [0,1]
}
```

## Promises that nothing enforces

**`kuda check` and `kuda build` do not check `@requires` or `@ensures` on functions at compile time or run time** — only `kuda verify` checks them statically, and only within the decidable fragment above. Outside that fragment (and for `@invariant`, `@decreases`, and `@equiv_to` on a function, as well as `impl` methods and generic functions), nothing enforces the contract automatically. Use a `guard`, an `assert` or a `verify` block where you need the rule to hold unconditionally or at run time.

## Check the order of events

For a handler that must do things in a certain order, such as "write to disk, then answer", `kuda verify --protocol` follows every path through its code. Take this program:

```kuda
pkg main

var shown: usize

func persist(n: usize) ! {
    if n == 0 {
        fail 1
    }
}

func publish(n: usize) ! {
    persist(n)?
    shown = n
}

func main() ! {
    publish(1)?
}
```

The file `handler.protocol` says that `shown` may change only after `persist` succeeded:

```text
check main.publish
args main.persist n
0 ok.main.persist 1
1 set.shown=n 2
2 return 2
```

```text
$ kuda verify --protocol handler.protocol main.kd
verified 1 protocols, 3 transitions, 6 reachable states
verify passed
```

Swap the two lines in `publish`, and it answers `forbidden transition` with the line. A protocol can also tell two calls of one function apart by their arguments, follow the two sides of a condition, and check [several tasks that share a lock](../kudac/standalone/README.md#check-tasks-that-share-permits). With `liveness strong` it shows that each of these tasks gets back to its start, if every task that can go on again and again also gets its turns. The compiler manual describes [the format](../kudac/standalone/README.md#check-handler-protocols).

## Test with values

A `test` block runs code and fails at the first `assert` that is false.

```kuda
pkg calc

func Add(a: i64, b: i64) -> i64 {
    return a + b
}

test "adds" {
    assert(Add(2, 2) == 4)
}
```

```text
$ kuda test calc.kd
PASS adds
tests=1 passed=1 failed=0
```

When a test fails, you see the line and the condition, and the command ends with status 1. To repeat a failure that depends on input or time, record the program with `--tape`; [Tools around the compiler](TOOLING_AND_ENTERPRISE.md) shows how.

## Check a proof from another program

The [LRAT example](../examples/lrat/README.md) checks a certificate from a SAT solver (text LRAT or CaDiCaL binary LRAT, strict subset). The caller supplies the formula and streams the proof through standard input. Pass `--stats` to print `peak_rss_kib`, `peak_live_clauses`, `max_clauses`, and consumed `proof_bytes` (`#713`). In `bench/flagship` Workload 3 (`v0.26.0`, `linux/amd64`), the sealed `examples/lrat` ELF is `17,104 B`, streams a 4.57 MB binary proof at `218.65 MB/s` (`4,728 KiB` peak RSS, `65,540 / 262,144` live clauses), and verifies its receipt cleanly. A successful run means the checker derived a contradiction for that formula. A rejected proof leaves the question open.

In `examples/lrat`, failed steps roll back partial state before returning: `insert` (`examples/lrat/check.kd`) decrements `occurrences` and returns already-attached literal blocks and the clause slot when the block pool runs out, and `readClause` (`examples/lrat/main.kd`) restores `cursor` and `depth` when it rejects a duplicate or tautological literal.

For cryptographic primitive verification (RFC/NIST/FIPS vectors, the vendored `C2SP/wycheproof` corpus `1,977 / 1,977` PASS, and the OpenSSL 3.0.13 differential oracle `168 / 168` PASS — skipping cleanly with exit `0` when `/usr/bin/openssl` is absent), see [`CRYPTO_VERIFICATION.md`](CRYPTO_VERIFICATION.md). Both `scripts/test_kudac_wycheproof.kd` and `scripts/test_kudac_crypto_diff.kd` are registered in the `110/110` release suite gate (`scripts/run_suites.kd`). Independent third-party human crypto review and `std.ec` ECDH `Shared` remain outside current coverage.

## Signed builds, facts, proofs, and receipts

Generate a proof verdict JSON with `kuda verify --receipt` (canonical `kuda-receipt-1`), `kuda verify --json`, or an LRAT verdict JSON with top-level `"verdict": "VERIFIED"` / `"VERIFIED UNSAT"`, then bind it together with the facts report into an ML-DSA-65 signed `.kuda.seal` receipt:

```sh
kuda verify --receipt --strict ./app.kd > app.receipt.json
kuda build --seal=strict --facts --proof=app.receipt.json --sign-key=release.key -o ./app ./app.kd
kuda verify-receipt --require-signed --pubkey "$TRUSTED_PUBLIC_KEY" --require-facts --require-proof ./app
kuda receipt inspect --require-signed --pubkey "$TRUSTED_PUBLIC_KEY" --require-facts --require-proof ./app
```

Pass `--proof <path>` to `kuda verify-receipt` or `kuda receipt inspect` to check an artifact stored outside `<binary>.proof.json`, and `--json` for machine-readable output (`proof_sha256`, `proof_verified`).

- **Canonical `kuda-receipt-1` format.** Additive to `kuda-seal-1` and `kuda verify-receipt`:
  ```json
  {
    "format": "kuda-receipt-1",
    "status": "PROVED",
    "summary": { "proved": 1, "unproven": 0, "refuted": 0 },
    "obligations": [
      { "kind": "contract", "subject": "verify_block", "status": "PROVED", "file": "app.kd", "line": 4, "detail": "verify block" }
    ]
  }
  ```
  `status` is `"PROVED"`, `"UNPROVEN"`, or `"REFUTED"`. `kind` is one of `bounds`, `div`, `contract`, `no_panic`, `realtime`, `constant_time`, `capability`, `lrat`, or `interval`. `summary` counts must match the `obligations` array exactly.
- **`kuda receipt inspect [flags] <binary>`.** Supports `[--json] [--pubkey <hex>] [--require-signed] [--require-facts] [--require-proof] [--proof <path>] [--require-ct] [--require-rt]`. Reuses `verify-receipt` checks (embedded `.kuda.seal`, anti-symlink regular-file checks for `<bin>.facts.json` and `<bin>.proof.json`, optional ML-DSA-65 signature verification) and prints one unified report (or `kuda-receipt-1` JSON augmented with `binary_sha256`, `capabilities`, `verification`, and parsed proof `obligations`).
- **Proof binding and strict verdict validation.** `--proof=<path>` reads the regular non-symlink proof file on Linux (4 MiB limit, `/proc/self/fd` `(dev, ino)` anti-swap check across open — same host procfs requirement as `--require-facts`), parses it with a strict RFC 8259 JSON parser (rejecting duplicate keys including escape-decoded duplicates, trailing bytes, invalid UTF-8/escapes, and excessive nesting), and requires a passing verdict: a canonical `kuda-receipt-1` object (`"format": "kuda-receipt-1"`, `"status": "PROVED"`, matching `"summary"` counts, and every obligation valid and `"PROVED"` — rejecting `"REFUTED"`, `"UNPROVEN"`, missing fields, unknown obligation/summary keys, or mismatched counts fail-closed), a complete `kuda verify --json` object (`"ok": true`, `"count": 0`, `"overflow": false`, `"c4401": 0`, `"c8003": 0`, `"c4301": 0`, `"codes": []`, `"contracts": []` or objects strictly `"PROVED"`, optional empty `"locations"`, and optional `"verify_blocks"` entries strictly `"PROVED"` — so `kuda lint --json` reports are rejected), or an explicit LRAT verdict object (`"verdict": "VERIFIED"` or `"VERIFIED UNSAT"`, with `"ok": true` if present). It embeds `"proof_sha256":"<64-hex>"` in `.kuda.seal` before ML-DSA-65 signing and stages `<output>.proof.json` alongside `<output>`, `<output>.seal.json`, and `<output>.facts.json` in `publish()` (renaming sidecars before the executable). Reusing `<output>.proof.json` as `--proof` input is refused before staging, as is colliding with `<output>`, `<output>.seal.json`, or `<output>.facts.json`. Both package builds (`kuda build -o <output> ...`) and kernel/`--target=wasm32` builds remove stale `<output>.proof.json` files when rebuilt without `--proof` and use no-follow `fs.lkind` checks to refuse non-regular stale sidecars (symlinks or directories); active `--proof` outputs likewise use a no-follow `fs.lkind` check (`proofOutputReady`), while active `.seal.json` and `.facts.json` outputs use `outputReady` (which follows symlinks). Note: `proof_verified` establishes that the supplied verdict artifact matches the receipt digest and passes the verdict checks; it does not independently prove that the verdict was generated from the executable's source.
- **Facts binding and anti-swap check.** `--require-facts` opens `<binary>.facts.json` beside the executable, confirms that `/proc/self/fd/<fd>` matches the re-checked path's `(dev, ino)` identity (refusing symlinks and race swaps), checks every byte against the embedded digest, and prints an explicit stderr diagnostic when the file exceeds the 16 MiB (`16777216`-byte) limit.
- **MIR fallback provenance.** For any function where `mir` is `false`, `--facts` emits `mir_fallback` naming the reason (`direct_flag`, `direct_vector`, `"a stack limit or an assertion of the program"`, or the MIR refusal/halt reason with ASCII control bytes replaced by spaces).
- **Post-emit MIR audit.** After emitting each MIR function, the internal `mirAuditEmit` pass (`kudac/standalone/mir_verify.kd`) runs automatically to verify function-index validity and reachable block PC bounds inside `[startPC, endPC]`. (This check is always on; there is no separate CLI flag.)
- **Scope honesty.** The receipt, the facts report, and an LRAT proof answer different questions:

| Question | Status |
| --- | --- |
| Does an invariant inside a `verify` block hold for all inputs in the supported fragment? | **Proved** (`PROVED` / `COUNTEREXAMPLE` / `UNPROVEN`; `UNPROVEN` exits `1`) |
| Do `@requires`/`@ensures` on top-level non-generic integer/`bool` functions hold within the decidable fragment? | **Statically verified by `kuda verify`** (`PROVED` / `COUNTEREXAMPLE` / `UNPROVEN`; `COUNTEREXAMPLE` exits `1`, `UNPROVEN` exits `0`) |
| Do types, error handling, transitive `KD4202` capabilities, `@constant_time` static/machine-code rules, `mirAuditEmit` bounds, and seal/facts/proof digests match? | **Checked** |
| Do `@requires`/`@ensures` outside the decidable fragment (division, loops, `match`, refs, generics, `impl` methods, runtime calls), `@constant_time` wall-clock timing, or arbitrary code outside `verify` blocks hold? | **Unchecked** |

For numerical proofs in Kuda itself, [`stdlib/sci_interval.kd`](../stdlib/sci_interval.kd) provides outward-rounded IEEE-754 interval enclosures (`Interval64` and `Interval32`, including certified transcendentals `IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, and `IvPow` tested against 120-digit reference tables in `#713`) built from bit-exact `NextUpF64`/`NextDownF64`/`NextUpF32`/`NextDownF32` steps and error-free transformations (`TwoSum64`, `TwoProd64`). Directed rounding runs purely on IEEE-754 bit patterns without mutating CPU rounding-mode state, so enclosures are identical across `amd64`, `arm64`, and `wasm32`. For compile-time reverse-mode SSA automatic differentiation, `@grad` functions can be differentiated directly on MIR via `@grad_of(f, ...)` and `@value_and_grad(f, ...)` (strict IEEE-754 without fast-math reassociation, a defined subgradient convention at the `abs` kink at `0`, `KD2602` fail-closed outside the differentiable fragment, zero heap allocation, and `@realtime(alloc = 0)` compatible).

## What is gone

The Go-based compiler could also export proofs to TLA+ and Lean 4, simulate faults with `kuda test --sim`, interpret a program step by step, and write proof receipts. Today's compiler does none of this. The source of the old one is at the Git tag `bootstrap-go-archive`.
