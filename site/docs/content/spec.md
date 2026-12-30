# Specification

[[toc]]

This page collects the rules of the language: words, operators, types, statements and attributes. To learn Kuda, begin with the [language tour](/docs/tour). The [reference in the repository](https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md) has more detail.

One program with most kinds of declarations:

```kuda
pkg main

const Limit: usize = 3

enum Side {
    Left,
    Right,
}

struct Point {
    x: i64,
    y: i64,
}

func (p: &Point) Side() -> Side {
    return if p.x < 0 { Side.Left } else { Side.Right }
}

func main() uses /io/stdout:wo {
    let points: [Limit]Point = [
        Point.{ x: 4, y: 1 },
        Point.{ x: -2, y: 7 },
        Point.{ x: 0, y: 0 },
    ]
    for i, p in points {
        match p.Side() {
            Side.Left => println("{} is left", i),
            Side.Right => println("{} is right", i),
        }
    }
}
```

```text
0 is right
1 is left
2 is right
```

## Files and names

- A file ends in `.kd` and begins with `pkg` and the name of its package. All files in one folder form one package.
- A line end finishes a statement, unless a bracket is open, the line ends with an operator, or the next line begins with `.` or an operator. Use `;` to put two statements on one line.
- `//` begins a comment that ends with the line. `/*` begins one that ends at the next `*/`.
- A name has ASCII letters, digits and `_`, and does not begin with a digit.
- A capital first letter makes a name visible in other packages. There is no word such as `public`.
- Every import must be used (`KD2050`).

[Getting started](/docs/getting-started) shows a project with several packages.

## Words

You cannot use these words as names:

| Group | Words |
| --- | --- |
| Declarations | `pkg`, `module`, `import`, `as`, `const`, `type`, `func`, `extern`, `struct`, `enum`, `trait`, `impl`, `cap`, `test`, `verify` |
| Variables | `let`, `var`, `mut`, `linear` |
| Choices and loops | `if`, `else`, `guard`, `match`, `while`, `for`, `in` |
| Errors and cleaning up | `fail`, `defer`, `errdefer` |
| Memory, tasks and rights | `arena`, `par`, `alt`, `chan`, `rfork`, `uses` |
| Values | `true`, `false`, `none` |

Other words have a meaning in their place only: `return`, `break`, `continue`, `capability`, `at`, `file`, `dir`, `mount`, `bind`, `timeout`, and the modes `ro`, `wo`, `rw`, `stat`, `ctl` and `exec`. The compiler accepts them as names, but they make a program hard to read.

## Numbers and text

| You write | You get |
| --- | --- |
| `1_000`, `0xff`, `0b1010`, `0o17` | Integers |
| `2.5`, `1.0e3` | Floating-point numbers |
| `5u8`, `1.0f32` | A number with its type |
| `250ms`, `5m`, `64KiB`, `1MB`, `$2.50` | A `Duration`, a `Bytes`, a `Money` |
| `"text"` | A `str`, with `\n`, `\t`, `\"`, `\\` and `\x41` inside |
| `b"text"` | The same as bytes, `[]u8` |
| `""" ... """` | A text with several lines. The spaces before the closing quotes are removed from each line |
| `"{name} {1 + 2} {n:04}"` | In `print`, `println`, `eprint`, `eprintln` and `format`, the values in the braces. A format such as `:04` can follow a value |

A number without a type takes the type that its place needs. The same holds for a constant: `const Limit = 300` fits an `i64` and a `u16`, and gives `KD2004` where a `u8` is needed. A constant below zero needs a type, as in `const Low: i64 = -3`. [Types and wire layout](/docs/types-and-wire) says how to choose one, and what happens when a result does not fit.

## Operators

The first row binds the tightest. Operators in one row group from left to right.

| Operators | What they are |
| --- | --- |
| `f(x)`, `a[i]`, `a[i..j]`, `s.field`, `x?` | Calls, indexes, fields, passing an error on |
| `-x`, `!x`, `~x`, `*p`, `&x`, `&mut x`, `<-c` | Operators with one operand |
| `x as T` | A cast |
| `*`, `/`, `%` | |
| `+`, `-` | |
| `<<`, `>>` | Shifts |
| `<`, `<=`, `>`, `>=` | |
| `==`, `!=` | |
| `&` | Bits |
| `^` | Bits |
| `\|` | Bits |
| `&&` | Logic |
| `\|\|` | Logic |
| `x ?? y` | A value for a missing one |

`a & 3 == 2` therefore means `a & (3 == 2)`. The compiler refuses it and proposes `(a & 3) == 2`. And `find() ?? 1 + 2` means `find() ?? (1 + 2)`.

Assignments are statements: `=`, `+=`, `-=`, `*=`, `/=`, `%=`, `&=`, `|=`, `^=`, `<<=` and `>>=`. There is no `++`.

## Types

| Type | What it is |
| --- | --- |
| `bool`, `i64`, `u8`, `f64`, ... | The built-in types: [Types and wire layout](/docs/types-and-wire) lists them with their sizes |
| `[4]T` | An array. A copy is a copy of every element |
| `[]T`, `[]mut T` | A slice, which borrows memory. With `mut` you can write to it |
| `str` | Bytes in UTF-8, borrowed and fixed |
| `&T`, `&mut T` | A reference to one value |
| `?T` | A value or `none` |
| `(A, B)` | A tuple: `let (a, b) = pair` takes it apart |
| `func(T) -> R` | A [function](/docs/closures-and-iterators) as a value |
| `T ! E` | A result or an error of the enum `E` |
| `!T` | A result or an error number of the system |
| `Vec<T, N>`, `Mask<N>` | [Vectors](/docs/simd-and-math) |
| `chan<T>` | A [channel](/docs/concurrency) between tasks |
| `Box<T>` | A type of your own [with a parameter](/docs/generics-and-traits) |
| `*T` | A raw pointer, only with `uses /unsafe/raw` |

`type Id = u64` gives a type a second name. A variant of an enum can hold values, as in `enum Shape { Dot, Circle(i64) }`: [the language tour](/docs/tour) shows how to read them with `match`.

## Statements

| You write | What it does |
| --- | --- |
| `let x = 1` | Names a value that stays the same |
| `var x: i64` | Makes a variable. Without a value it begins as zero, if its type has a zero |
| `if c { } else if d { } else { }` | Chooses. It can also give a value: `let y = if c { 1 } else { 2 }` |
| `guard c else { return }` | Leaves when `c` is false |
| `match v { A => ..., n if n > 9 => ..., _ => ... }` | Chooses by value or variant, also with a condition, and must cover every case |
| `while c { }` | Repeats while `c` is true |
| `for i in 0..n { }`, `0..=n` | Counts, without or with the last number |
| `for x in xs { }`, `for i, x in xs { }` | Goes through a slice or an array, also with the index |
| `break`, `continue` | Ends the loop, or begins its next round |
| `return x`, `fail E.Reason` | Ends the function with a result or an error |
| `defer close()`, `errdefer undo()` | Runs at the end of the block, `errdefer` only after an error |
| `arena space(64KiB) { }` | Memory that is free again at the end of the block |
| `par { { } { } }` | Runs its blocks at the same time |

A function with a result must end with `return` or `fail` on every path. The value of the last line alone is not enough.

## Attributes

An attribute stands before a declaration. The compiler checks these:

| Attribute | What it is for |
| --- | --- |
| `@wire(size = N, align = A)`, `@repr(c)` | The layout of a struct: [Types and wire layout](/docs/types-and-wire) |
| `@derive(Json)` | Functions that the compiler writes for a struct: [Generics and traits](/docs/generics-and-traits) |
| `@json("name")` | The name of a field in JSON, before the field |
| `@specialize` | Marks an `impl` for one type. `kuda check` allows one for each type (`KD2804`), and a build stops at it with `KD2415` for now |
| `@unit("m")`, `@fsm`, `@transition`, `@typestate` | Units of constants, and state machines: [Verification](/docs/verification) |
| `@requires`, `@ensures` | Conditions for the parameters and the result |
| `@assert_fact(frame_bytes <= 256)` | Facts about the machine code |
| `@realtime`, `@budget`, `@loop_bound(N)` | Limits for memory, stack and steps |
| `@no_panic`, `@prove_elided`, `@prove_fused` | No stop, no range check, one loop |
| `@constant_time` | The time does not depend on a secret |
| `@deterministic`, `@fastmath` | How to compute with [floating-point numbers](/docs/simd-and-math) |
| `@grad` | The function must be a plain computation with a floating-point result |
| `@deprecated("use fresh")` | A warning for everybody who calls the function |
| `@export("name")` | The name of a function in a [WebAssembly or JavaScript module](/docs/targets) |
| `@banked` | [Two copies](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#keep-two-copies-of-a-package-variable) of a package variable, one of them in use |

:::warning
The compiler ignores an attribute that it does not know. A spelling mistake in `@no_panic` gives no message, and nothing is checked.
:::

## Limits

A program that goes past one of these gets a message, not a wrong result:

| What | At most |
| --- | --- |
| Parameters of a function | 32 |
| Fields of a struct | 256 |
| Variants of an enum | 1,024 |
| Local names in a function | 2,048 |
| `if` blocks inside each other | 32 |
