# Arbiter rules

Kuda once had a command, `kuda arb`, that compiled rule files (`.arb`) of the Arbiter project. It was removed in v0.12.0, together with its package and its tools for editors, so v0.11.0 is the last release that has it. This compiler reads no `.arb` files.

## Write the rules in Kuda

A set of rules is an ordinary function. The first rule that matches decides, and tests hold the cases that must not change:

```kuda
pkg main

enum Decision : i32 {
    Allow,
    Review,
    Deny,
}

struct Payment {
    cents: i64,
    accountDays: i32,
    blockedCountry: bool,
}

func Decide(p: Payment) -> Decision {
    if p.blockedCountry {
        return Decision.Deny
    }
    if p.cents > 10_000_00 {
        return Decision.Review
    }
    if p.accountDays < 7 && p.cents > 500_00 {
        return Decision.Review
    }
    return Decision.Allow
}

test "a blocked country wins over every other rule" {
    assert(Decide(Payment.{ cents: 1_00, accountDays: 900, blockedCountry: true }) == Decision.Deny)
}

test "a new account may pay 500 dollars" {
    assert(Decide(Payment.{ cents: 500_00, accountDays: 1, blockedCountry: false }) == Decision.Allow)
    assert(Decide(Payment.{ cents: 500_01, accountDays: 1, blockedCountry: false }) == Decision.Review)
}

func main() uses /io/stdout:wo {
    let p = Payment.{ cents: 750_00, accountDays: 2, blockedCountry: false }
    println("review: {}", Decide(p) == Decision.Review)
}
```

```text
$ kuda test payments.kd
PASS a blocked country wins over every other rule
PASS a new account may pay 500 dollars
tests=2 passed=2 failed=0
```

- Keep money in whole cents. `std.decimal` has fees, discounts and shares that report an overflow.
- The row of `main` names only `/io/stdout:wo`, so no part of this program can read a file, the clock or the network, and `Decide` is a part of it. The compiler checks this for the whole program. It does not find every such call when it looks at `Decide` alone: see [paths and modes](SPEC.md#41-paths-and-modes).
- Nothing proves that two rules do not contradict each other. Write a test for each pair that matters.

[What Kuda checks, proves and tests](VERIFICATION.md) has more on tests and on state machines. The measurements of the old rule compiler are in [Benchmarks](../BENCHMARKS.md).
