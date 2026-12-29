# Language tour

[[toc]]

This page shows most of the language in short programs. Each one runs as it is: save it as `tour.kd` and start it with `kuda run tour.kd`, or paste it into the [playground](/playground).

## Values and functions

```kuda
pkg main

func clamp(x: i64, lo: i64, hi: i64) -> i64 {
    if x < lo {
        return lo
    }
    if x > hi {
        return hi
    }
    return x
}

func main() uses /io/stdout:wo {
    let limit = 10
    var total = 0
    for i in 0..limit {
        if i % 2 == 0 {
            total += i
        }
    }
    println("total={total}")
    println("clamped={}", clamp(42, 0, 10))
}
```

```text
total=20
clamped=10
```

`let` names a value that does not change. `var` names one that does, and it starts at zero if you give no value. The compiler works out the type, or you write it: `let limit: i64 = 10`.

In a print, `{total}` shows a variable and `{}` takes the next argument. In any other text, `{` is an ordinary character.

A line end closes a statement, so you need no semicolons.

## Loops and choices

`for` walks over a range or a slice. `0..n` stops before `n`, and `0..=n` includes it. `while` repeats as long as a condition holds, and `break` and `continue` work as usual.

`if` can choose a value:

```kuda
pkg main

func main() uses /io/stdout:wo {
    var n = 27
    var steps = 0
    while n != 1 {
        n = if n % 2 == 0 { n / 2 } else { 3 * n + 1 }
        steps += 1
    }
    println("27 reaches 1 in {steps} steps")

    let words: [3]str = ["one", "two", "three"]
    for i, word in words {
        println("{i}: {word}")
    }
}
```

```text
27 reaches 1 in 111 steps
0: one
1: two
2: three
```

## Structs and methods

A struct groups fields. A method has a receiver before its name: `&T` to read the value, `&mut T` to change it.

```kuda
pkg main

struct Counter {
    value: i64,
    limit: i64 = 5,
}

func (c: &mut Counter) add(delta: i64) -> bool {
    if c.value + delta > c.limit {
        return false
    }
    c.value += delta
    return true
}

func main() uses /io/stdout:wo {
    var c = Counter.{ value: 3 }
    println("add 2: {}", c.add(2))
    println("add 2: {}", c.add(2))
    println("value: {}", c.value)
}
```

```text
add 2: true
add 2: false
value: 5
```

Write a struct value as `Counter.{ value: 3 }`. You can leave out a field that has a default.

## Enums and match

```kuda
pkg main

enum Level : u8 {
    Low,
    Middle,
    High,
}

func name(level: Level) -> str {
    return match level {
        .Low => "low",
        .Middle | .High => "at least middle",
    }
}

func main() uses /io/stdout:wo {
    println("{}", name(.High))
}
```

```text
at least middle
```

A `match` must cover every case. Leave out `.Low` and the build fails with `KD2301`. Where the type is known, `.High` is short for `Level.High`.

An enum can also carry data, as in `enum Shape { Dot, Circle(i64) }`. A `match` takes the data out: `.Circle(r) => 3 * r * r`. The next section uses such an enum as an error.

## Errors

A function that can fail says so in its result. `T ! E` is a `T` or an error of the type `E`:

```kuda
pkg main

enum ParseError {
    Empty,
    NotADigit(u8),
}

func digit(text: str) -> i64 ! ParseError {
    guard text.len > 0 else {
        fail ParseError.Empty
    }
    let c = text[0]
    if c < 48 || c > 57 {
        fail ParseError.NotADigit(c)
    }
    return (c - 48) as i64
}

func sum(a: str, b: str) -> i64 ! ParseError {
    return digit(a)? + digit(b)?
}

func show(a: str, b: str) uses /io/stdout:wo {
    match sum(a, b) {
        Result.Ok(n) => println("sum {}", n),
        ParseError.Empty => println("nothing to read"),
        ParseError.NotADigit(c) => println("byte {} is not a digit", c),
    }
}

func main() uses /io/stdout:wo {
    show("4", "5")
    show("4", "x")
    show("", "5")
}
```

```text
sum 9
byte 120 is not a digit
nothing to read
```

`?` passes an error on to the caller. `guard` keeps the normal path at the left margin. A `match` on a result must cover all errors (`KD3201`), and a call that can fail cannot be ignored (`KD3203`).

The short form `!T` carries a plain number as its error, such as an error number of the system.

## Values that may be missing

`?T` is a `T` or nothing. Return `some(x)` or `none`, and use `??` to give a value for the missing case:

```kuda
pkg main

func find(xs: []i64, wanted: i64) -> ?usize {
    for i, x in xs {
        if x == wanted {
            return some(i)
        }
    }
    return none
}

func main() uses /io/stdout:wo {
    let xs: [3]i64 = [10, 20, 30]
    println("20 is at {}", find(xs[..], 20) ?? 99)
    println("7 is at {}", find(xs[..], 7) ?? 99)
}
```

```text
20 is at 1
7 is at 99
```

## Arrays and slices

`[3]i64` is an array of three numbers. It is a value: a copy is a new array. `[]i64` is a slice, a view of numbers that live somewhere else. `xs[..]` is a slice of the whole array, and `xs[1..3]` of a part.

```kuda
pkg main

func double(xs: []mut i64) {
    for i in 0..xs.len {
        xs[i] *= 2
    }
}

func main() uses /io/stdout:wo {
    var xs: [4]i64 = [1, 2, 3, 4]
    double(xs[1..3])
    for x in xs {
        println("{x}")
    }
}
```

```text
1
4
6
4
```

`[]mut i64` lets a function change the numbers of its caller. An index out of range stops the program with status 70 and names the file and the line.

## Traits and generics

A trait says what a type can do. A generic function works for every type that does it:

```kuda
pkg main

trait Score {
    func score(self: &Self) -> i64
}

struct Task {
    weight: i64,
    urgent: bool,
}

impl Score for Task {
    func score(self: &Task) -> i64 {
        return if self.urgent { self.weight * 2 } else { self.weight }
    }
}

func total<T: Score>(items: []T) -> i64 {
    var sum: i64 = 0
    for item in items {
        sum += item.score()
    }
    return sum
}

func main() uses /io/stdout:wo {
    let tasks: [2]Task = [Task.{ weight: 3, urgent: true }, Task.{ weight: 4, urgent: false }]
    println("total {}", total(tasks[..]))
}
```

```text
total 10
```

A type can also take a number, such as the size of an array. [Generics and traits](/docs/generics-and-traits) builds a fixed-size stack that way.

## Text

A `str` is a slice of bytes in UTF-8. Its length counts bytes, not letters. Text between `"""` can have several lines, and the common indentation goes away:

```kuda
pkg main

func main() uses /io/stdout:wo {
    let poem = """
        Two lines,
          the second one indented.
        """
    println("{poem}")
    println("{} bytes in é", "é".len)
}
```

```text
Two lines,
  the second one indented.
2 bytes in é
```

`text.bytes()` gives the bytes of a `str`, and `bytes.as_str()` reads bytes as text.

## Clean up

`defer` runs a statement at the end of the function, whatever the way out. `errdefer` runs it only after an error.

```kuda
pkg main

func work(ok: bool) -> !i64 uses /io/stdout:wo {
    defer println("closed")
    errdefer println("undone")
    if !ok {
        fail 5
    }
    return 1
}

func main() uses /io/stdout:wo {
    let first = work(true) ?? 0
    println("result {first}")
    let second = work(false) ?? 0
    println("result {second}")
}
```

```text
closed
result 1
undone
closed
result 0
```

## Permissions

A function can compute and nothing else, unless its signature says more. The words after `uses` name what it may touch and how:

```kuda
pkg main

func area(w: f64, h: f64) -> f64 {
    return w * h
}

func waited(ms: u32) -> bool uses /clock:ro {
    let start = clock.mono_ns()
    clock.sleep_ms(ms)
    return clock.mono_ns() - start >= (ms as u64) * 1_000_000
}

func main() uses /io/stdout:wo, /clock:ro {
    println("area {}", area(3.0, 4.5))
    println("waited {}", waited(5))
}
```

```text
area 13.500000
waited true
```

Put a `println` into `area`, and the build fails with `KD4201`. So the signature of `main` lists what the whole program may do. [Capabilities](/docs/capabilities) has the full list.

## Packages and constants

A file names its package in the first line and then its imports. A `const` block holds values that are known when you build.

```kuda
pkg main

import std.math

const (
    MaxSamples: usize = 64
    Scale: f64 = 1.5
)

func Scaled(x: f64) -> f64 {
    return math.ClampF64(x * Scale, 0.0, MaxSamples as f64)
}

func main() uses /io/stdout:wo {
    println("{}", Scaled(3.0))
}
```

```text
4.500000
```

Names that start with a capital letter can be used from other packages. The [standard library](/docs/stdlib) chapter lists the packages that come with Kuda.

## Tests

A test is a block next to your code. `kuda test` runs it, and `kuda build` leaves it out.

```kuda
pkg main

func clamp(x: i64, lo: i64, hi: i64) -> i64 {
    return if x < lo { lo } else { if x > hi { hi } else { x } }
}

test "clamp keeps the bounds" {
    assert(clamp(-5, 0, 10) == 0)
    assert(clamp(5, 0, 10) == 5)
    assert(clamp(42, 0, 10) == 10)
}
```

## The syntax on one page

| You want | You write |
| --- | --- |
| A function | `func name(x: i64) -> i64 { return x }` |
| A function that can fail | `func open(path: str) -> !i32 uses /fs:ro` |
| A fixed value, a variable | `let x: i64 = 1`, `var y: i64 = 0` |
| A struct value | `Point.{ x: 1, y: 2 }` |
| A value for a missing one | `maybe ?? 0` |
| An early exit | `guard ready else { return }` |
| To pass an error on | `let v = load()?` |
| To clean up | `defer close(f)`, `errdefer undo()` |
| A cast | `n as u64` |
| Hex, binary, readable numbers | `0xff`, `0b1010`, `1_000_000` |
| A time, a size | `250ms`, `64KiB` |
| A slice | `xs[2..5]`, `xs[..]` |
| Permissions | `uses /fs:ro, /proc:exec` |
| Text with several lines | `""" ... """` |

If you come from an older version of Kuda: `fn`, `let mut`, `pub` and `::` are not part of the language. Write `func`, `var`, a capital letter and `.`.
