# What a Kuda expression does

[[toc]]

A syntax rule tells you that `rows[i]` is an expression. Its semantics tell you which storage it reads, when the index is computed and what happens if it is too large. Use this page to predict a result before you run the program.

## See the difference between a copy and a view

Save this file as `values.kd` and run `kuda run values.kd`.

```kuda
pkg main

func setCopy(mut data: [3]u8) -> u8 {
    data[0] = 90
    return data[0]
}

func setView(mut data: []mut u8) {
    guard data.len > 0 else {
        return
    }
    data[0] = 90
}

func main() uses /io/stdout:wo {
    var levels: [3]u8 = [10, 20, 30]
    let changed = setCopy(levels)
    println("copy {} original {}", changed, levels[0])
    setView(levels[1..])
    println("after the view {} {} {}", levels[0], levels[1], levels[2])
}
```

```text
copy 90 original 10
after the view 10 90 30
```

The first call copies a three-byte array. The second borrows the last two bytes. Index 0 inside `setView` addresses index 1 in `levels`. The two functions share the word `mut`, so look at the type as well as the binding.

| Operation | Storage and lifetime |
| --- | --- |
| Assign an ordinary struct or array | Copy the value. A slice field still points at its original backing storage. |
| Pass a `linear struct` by value | Move it. Each path must consume it exactly once. |
| Read through `&T` or `[]T` | Borrow storage from its owner. A returned view must still have live storage. |
| Pass two slices to one call, with one writable | The checker needs evidence the ranges do not overlap. Adjacent ranges split at one boundary are a useful pattern. |
| Return a view into a local array | The array dies at return. The compiler rejects the escaping borrow with `KD3002`. |

See [memory and borrows](/docs/memory-and-borrows) for examples and [the memory rules](/docs/spec#5-memory) for the details.

## Work out evaluation order

- A method evaluates its receiver first. Arguments, array elements and literal fields follow source order.
- In `start..end`, the loop computes both bounds once. It excludes the upper bound.
- In `a && b`, a false `a` skips `b`. In `a || b`, a true `a` skips `b`. This is why `data.len > 0 && data[0] == 0` can read the first byte safely.
- In `value ?? fallback()`, the call runs only if the left side needs a fallback. An ordinary function argument is evaluated before the call.

**Grouping and order answer different questions.** Multiplication binds more tightly than addition, so `a() + b() * c()` groups the product first. The [precedence table](/docs/spec#23-operator-precedence) also explains why a flag check needs parentheses around `(mask & bit) != 0`.

## Choose an absence or failure path

| Form | Meaning | What the caller can do |
| --- | --- | --- |
| `?T` | A value or `none` | Test `is_some()` before reading `.val`, or choose a default with `??` |
| `T ! E` | Success or an error from a named enum | Match `Result.Ok(v)` and error variants, or pass the error on with `?` |
| `!T` | A value or a system error number | Handle the number or use `?` in a compatible function |
| `fail E.Invalid` | Leave the function with an error | The declared result must allow the variant |
| `guard ready else { return }` | Continue only on success | The failure block must leave the current path |

A default discards the reason for failure. Use [typed errors](/docs/errors-and-recovery) when a caller can retry one case and report another. The compiler rejects `?` when the surrounding function cannot return that error (`KD3202`).

## Trace cleanup

Return computes its result before cleanup. Within a scope, deferred operations run in reverse registration order. An `errdefer` handles the error path. Register cleanup just after acquiring the resource so that a later failure can leave through `?` without repeating it.

| Exit | `defer` | `errdefer` |
| --- | --- | --- |
| Successful return | Runs | Skipped |
| Named failure with `fail` | Runs | Runs |
| Propagated failure with `?` | Runs | Runs |

A panic stops the program. Use an error return for recoverable input problems. [Section 2.2](/docs/spec#22-grammar) covers statements and cleanup.

## Predict numeric results

| Expression or case | Result |
| --- | --- |
| `-7 / 2` with signed integers | `-3`, because division drops the fraction |
| `300 as u8` | `44`, the low eight bits |
| A runtime `u8` addition of 255 and 1 | `0`, after wrapping |
| `const N: u8 = 300` | Rejected. A declared integer constant must fit. |
| An integer division by zero at runtime | The program stops with status 70 |

Widen before computing if you want to detect overflow. [Read a Kuda program](/docs/reading-kuda) follows this decision through one pixel. For binary formats, distinguish the machine layout from [wire layout](/docs/types-and-wire).

## Know which check answers the question

| Question | Start with |
| --- | --- |
| Which tokens and alternatives exist? | [Grammar and EBNF](/docs/grammar) |
| Will the program pass name, type and borrow checks? | `kuda check .` |
| Does this target implement each form? | [Targets](/docs/targets) and a build for that target |
| What external operations can this program reach? | The `uses` row on `main` and [capabilities](/docs/capabilities) |
| Does a property hold in the cases I supplied? | [Tests](/docs/testing) |
| Can the verifier prove the stated property under my assumptions? | [Verification](/docs/verification) |

A declared capability describes an allowed operation. For example, the compiler can check that a program declares read access for a file operation. It does not compare each runtime path with a folder in that declaration. See [paths and modes](/docs/spec#41-paths-and-modes) before relying on filesystem isolation.
