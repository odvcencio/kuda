# Language tour

[[toc]]

This page shows most of the language in short programs. Each one runs as it is: save it as `tour.kd` and start it with `kuda run tour.kd`, or paste it into the [playground](/playground). Only the last one holds a test, and `kuda test tour.kd` runs it.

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

In a print, `{total}` shows a variable, `{total * 2}` an expression, and `{}` takes the next argument. The same holds for `format`, `panic` and `assert`. In any other text, `{` is an ordinary character. The section "Text" shows how to choose the width and the digits.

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

An enum can also carry data, and each case has data of its own. A `match` takes it out and gives it a name. A condition after `if` narrows an arm:

```kuda
pkg main

enum Shape {
    Dot,
    Circle(i64),
    Rect {
        w: i64,
        h: i64,
    },
}

func describe(shape: Shape) uses /io/stdout:wo {
    match shape {
        .Dot => println("a dot"),
        .Circle(r) => println("a circle of radius {r}"),
        .Rect { w, h } if w == h => println("a square of side {w}"),
        .Rect { w, h } => println("{w} by {h}"),
    }
}

func main() uses /io/stdout:wo {
    let shapes: [4]Shape = [.Dot, .Circle(2), .Rect.{ w: 3, h: 3 }, .Rect.{ w: 2, h: 5 }]
    for shape in shapes {
        describe(shape)
    }
}
```

```text
a dot
a circle of radius 2
a square of side 3
2 by 5
```

An arm with a condition does not count as cover, so the last arm is needed. The manual lists [all forms of an arm](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#enums-with-data-and-match). The next section uses such an enum as an error.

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

## Tuples

A tuple returns several values without a struct for them. `let (a, b) = ...` takes it apart, and `_` skips a part:

```kuda
pkg main

func divide(a: i64, b: i64) -> (i64, i64) {
    return (a / b, a % b)
}

func main() uses /io/stdout:wo {
    let (quotient, rest) = divide(17, 5)
    println("{quotient} rest {rest}")
    let (_, only) = divide(9, 4)
    println("rest {only}")
}
```

```text
3 rest 2
rest 1
```

## Functions as values

`|x: i64| x > limit` is a closure: a small function that can use the names around it. A zero-argument closure uses `|| expr`, such as `|| 42`. A parameter of the type `&func(i64) -> bool` takes a closure or the name of a function:

```kuda
pkg main

func count(xs: []i64, keep: &func(i64) -> bool) -> i64 {
    var n = 0
    for x in xs {
        if keep(x) {
            n += 1
        }
    }
    return n
}

func even(x: i64) -> bool {
    return x % 2 == 0
}

func main() uses /io/stdout:wo {
    let xs: [4]i64 = [3, 12, 40, 7]
    let limit = 5
    println("{} are even", count(xs[..], even))
    println("{} are above {limit}", count(xs[..], |x: i64| x > limit))
}
```

```text
2 are even
3 are above 5
```

[Closures and iterators](/docs/closures-and-iterators) shows how to keep functions in a struct.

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

After a colon, a field takes a format: the width, the digits after the point, or `x` for hexadecimal. `format` writes a text into your buffer in place of the screen, and gives `none` if it does not fit:

```kuda
pkg main

func main() uses /io/stdout:wo {
    let id = 255
    let load = 2.0 / 3.0
    println("[{id:6}] [{id:<6}] [{id:06}] {id:#x}")
    println("{load} {load:.2}")

    var line: [32]u8
    println("{}", format(line[..], "worker-{id:04}") ?? "too long")
    println("{}", format(line[..5], "worker-{id:04}") ?? "too long")
}
```

```text
[   255] [255   ] [000255] 0xff
0.666667 0.67
worker-0255
too long
```

`+` does not join two texts: use `format`. The manual has [every format](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#formats).

## Clean up

`defer` runs a statement at the end of its block, whatever the way out. `errdefer` runs it only after an error.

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

The words after `uses` name what a function may touch, and how. The row of `main` must name everything that the program reaches, also through other functions and libraries:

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

Take `/clock:ro` out of the row of `main`, and the build fails with `KD4201`. So the first line of `main` lists what the whole program may do.

A private function may leave out its row, and its needs then pass on to its callers. So `area` could also print here, because `main` allows it. [Capabilities](/docs/capabilities) has all resources, and says how far you can trust the row of another function.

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
| A value of an enum with data | `Shape.Circle(2)`, or `.Circle(2)` where the type is known |
| Two results | `return (a, b)`, `let (x, y) = pair()` |
| A closure | `\|x: i64\| x > limit`, zero-arg `\|\| 42` |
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
| A number with a format | `println("{n:06} {x:.2}")` |

If you come from an older version of Kuda: `fn`, `let mut`, `pub` and `::` are not part of the language. Write `func`, `var`, a capital letter and `.`. See [Idiomatic Kuda](/docs/idioms) (`kuda idioms`) and the [Style guide](/docs/style) (`kuda style`).
