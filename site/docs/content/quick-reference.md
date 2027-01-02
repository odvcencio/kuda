# Kuda quick reference

[[toc]]

Look up a form here, check the [grammar](/docs/grammar) for its alternatives, read the [language specification](/docs/spec) for the full rule, or browse the [style guide](/docs/style) (`kuda style`) and [idiomatic Kuda](/docs/idioms) (`kuda idioms`). The [language tour](/docs/tour) introduces the pieces one at a time.

This small program combines a constant, an enum, a struct and a method.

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

- A source file ends in `.kd`. Start a package file with `pkg` and the package name. A standalone Kuda script can omit the package declaration.
- A line end finishes a statement, unless a bracket is open, the line ends with an operator, or the next line begins with `.` or an operator. Use `;` to put two statements on one line.
- `//` begins a comment that ends with the line. `/*` begins one that ends at the next `*/`.
- A name has ASCII letters, digits and `_`, and does not begin with a digit.
- A capital first letter makes a name visible in other packages. There is no word such as `public`.
- Every import must be used (`KD2050`).

[Getting started](/docs/getting-started) shows a project with several packages.

## Words

Avoid these names. Some words are reserved everywhere, and others have a special meaning only in certain positions.

| Group | Words |
| --- | --- |
| Declarations | `pkg`, `module`, `import`, `as`, `const`, `type`, `func`, `extern`, `struct`, `enum`, `trait`, `impl`, `cap`, `test`, `verify`, `return` |
| Variables | `let`, `var`, `mut`, `linear` |
| Choices and loops | `if`, `else`, `guard`, `match`, `while`, `for`, `in`, `break`, `continue` |
| Errors and cleaning up | `fail`, `defer`, `errdefer` |
| Memory, tasks and rights | `arena`, `par`, `alt`, `chan`, `rfork`, `uses` |
| Values | `true`, `false`, `none` |

Words such as `capability`, `bind`, `timeout` and the capability modes also carry specific meanings in context. See [lexical elements](/docs/spec#21-lexical-elements).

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

The surrounding code gives an untyped number or constant its type. For example, `const Limit = 300` fits an `i64` and a `u16`, and gives `KD2004` where a `u8` is needed. A constant below zero needs a type, as in `const Low: i64 = -3`. [Types and wire layout](/docs/types-and-wire) explains how to choose a type and what happens when a result does not fit.

## Operators

The first row binds the tightest. Binary operators of equal precedence group from left to right, except `??`, which groups from right to left.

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

An assignment statement uses `=`, `+=`, `-=`, `*=`, `/=`, `%=`, `&=`, `|=`, `^=`, `<<=` or `>>=`. Use `i += 1` to increment a counter.

## Types

| Type | What it is |
| --- | --- |
| `bool`, `i64`, `u8`, `f64`, ... | [Types and wire layout](/docs/types-and-wire) lists the built-in types and their sizes |
| `[4]T` | An array. A copy is a copy of every element |
| `[]T`, `[]mut T` | A slice, which borrows memory. With `mut` you can write to it |
| `str` | Bytes in UTF-8, borrowed and fixed |
| `&T`, `&mut T` | A reference to one value |
| `?T` | A value or `none` |
| `(A, B)` | Use `let (a, b) = pair` to unpack a tuple |
| `func(T) -> R` | A [function](/docs/closures-and-iterators) or closure (`\|x: T\| expr`, zero-arg `\|\| expr`) as a value |
| `T ! E` | A result or an error of the enum `E` |
| `!T` | A result or an error number of the system |
| `Vec<T, N>`, `Mask<N>` | [Vectors](/docs/simd-and-math) |
| `chan<T>` | A [channel](/docs/concurrency) between tasks |
| `Box<T>` | A type of your own [with a parameter](/docs/generics-and-traits) |
| `*T` | A raw pointer, only with `uses /unsafe/raw` |

`type Id = u64` gives a type a second name. In `enum Shape { Dot, Circle(i64) }`, the `Circle` variant carries an integer. The [language tour](/docs/tour) shows how to read it with `match`.

## Statements

| You write | What it does |
| --- | --- |
| `let x = 1` | Names a value that stays the same |
| `var x: i64` | Makes a variable. Without a value it begins as zero, if its type has a zero |
| `if c { } else if d { } else { }` | Chooses a branch. The expression `let y = if c { 1 } else { 2 }` binds the chosen value to `y` |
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

An attribute stands before a declaration. The [attribute table](/docs/spec#53-attributes-contracts-and-units) lists the checks for each one.

| Attribute | What it is for |
| --- | --- |
| `@wire(size = N, align = A)`, `@repr(c)` | Control the [layout of a struct](/docs/types-and-wire) |
| `@derive(Json)` | Ask the compiler to [generate JSON functions](/docs/generics-and-traits) for a struct |
| `@json("name")` | The name of a field in JSON, before the field |
| `@specialize` | Marks an `impl` for one type. `kuda check` allows one for each type (`KD2804`), and a build stops at it with `KD2415` for now |
| `@unit("m")`, `@fsm`, `@transition`, `@typestate` | Declare [units and state machines](/docs/verification) |
| `@requires`, `@ensures` | Preconditions and postconditions checked statically in the scalar fragment by `kuda verify --strict` (`#712`) |
| `@assert_fact(frame_bytes <= 256)` | Facts about the machine code |
| `@realtime`, `@budget`, `@loop_bound(N)` | Limits on calls, stack and steps. The compiler relies on the loop bound you supply. |
| `@no_panic`, `@prove_elided`, `@prove_fused` | No stop, no range check, one loop |
| `@constant_time` | Checks branches, indexing and hardware division that depend on arguments |
| `@deterministic`, `@fastmath` | How to compute with [floating-point numbers](/docs/simd-and-math) |
| `@grad`, `@kernel` | Compile-time MIR reverse-mode AD (`@grad_of`, `@value_and_grad`, `#670`) and cross-GPU kernels (`ptx\|wgsl\|metal\|spirv`, `#668`) |
| `@audited_unsafe` | Marks a small boundary encapsulating `/unsafe/*` capabilities |
| `@deprecated("use fresh")` | A warning for everybody who calls the function |
| `@export("name")` | The name of a function in a [WebAssembly or JavaScript module](/docs/targets) |
| `@banked` | [Two copies](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#keep-two-copies-of-a-package-variable) of a package variable, one of them in use |

:::warning
The compiler ignores an attribute that it does not know. A spelling mistake in `@no_panic` gives no message, and nothing is checked.
:::

## Limits

The [checker manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#limits-of-the-checker) lists limits for individual declarations. A program with many packages can also reach [whole-program limits](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#limits-of-a-whole-program).

| What | At most |
| --- | --- |
| Parameters of a function | 32 |
| Fields of a struct | 256 |
| Variants of an enum | 1,024 |
| Local names in a function | 2,048 |
| Nested `if` blocks around a `return` | 62 |
