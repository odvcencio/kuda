# Errors and recovery

[[toc]]

A function that can fail says so in its signature. There are no exceptions, and the compiler tells you when you forget an error.

```kuda
pkg main

enum PortError {
    Empty,
    NotADigit(u8),
    TooLarge(u32),
}

func parse_port(text: str) -> u16 ! PortError {
    guard text.len > 0 else {
        fail PortError.Empty
    }
    var n: u32 = 0
    for b in text.bytes() {
        guard b >= 48 && b <= 57 else {
            fail PortError.NotADigit(b)
        }
        n = n * 10 + (b - 48) as u32
        guard n <= 65535 else {
            fail PortError.TooLarge(n)
        }
    }
    return n as u16
}

func show(text: str) uses /io/stdout:wo {
    match parse_port(text) {
        Result.Ok(port) => println("port {}", port),
        PortError.Empty => println("no port given"),
        PortError.NotADigit(b) => println("byte {} is not a digit", b),
        PortError.TooLarge(n) => println("{} is too large", n),
    }
}

func main() uses /io/stdout:wo {
    show("8080")
    show("80a")
    show("70000")
    show("")
}
```

```text
port 8080
byte 97 is not a digit
70000 is too large
no port given
```

`u16 ! PortError` is a `u16` or a `PortError`. `fail` returns the error. A `match` must have an arm for `Result.Ok` and for each error (`KD3201`).

## Guard

`guard condition else { ... }` handles the bad case first and keeps the rest of the function at the left margin. End the block with `return`, `fail`, `break` or `continue`.

:::warning
The compiler does not check that the block leaves. If it does not, the function goes on after it.
:::

## Pass an error on

`?` after a call returns the value, or leaves the function with the error. A function can join the errors of all functions it calls:

```kuda
pkg main

enum ReadError {
    Closed,
}

enum ParseError {
    BadByte(u8),
}

func read(n: i64) -> i64 ! ReadError {
    guard n >= 0 else {
        fail ReadError.Closed
    }
    return n
}

func parse(n: i64) -> i64 ! ParseError {
    guard n < 100 else {
        fail ParseError.BadByte(n as u8)
    }
    return n * 2
}

func load(n: i64) -> i64 ! (ReadError | ParseError) {
    return parse(read(n)?)?
}

func show(n: i64) uses /io/stdout:wo {
    match load(n) {
        Result.Ok(v) => println("ok {}", v),
        ReadError.Closed => println("closed"),
        ParseError.BadByte(b) => println("bad byte {}", b),
    }
}

func main() uses /io/stdout:wo {
    show(21)
    show(-1)
    show(120)
}
```

```text
ok 42
closed
bad byte 120
```

The order in `(ReadError | ParseError)` does not matter. An error that is not in the list is refused: with `KD3202` when `?` passes it on, and with `KD3210` when `fail` names it.

## Error numbers

The functions for files, the network and other programs fail with a number of the system. Their result is `!T`: a `T` or an error number.

```kuda
pkg main

func size(path: str) -> !usize uses /fs:ro {
    let fd = fs.open_ro(path)?
    defer fs.close(fd)
    var buf: [64]u8
    return fs.pread(fd, 0, buf)
}

func main() uses /fs:ro, /io/stdout:wo {
    let found = size("/proc/self/exe")
    println("error {}, read {} bytes", found.err, found.val)

    match size("/no/such/file") {
        Result.Ok(n) => println("{} bytes", n),
        .Errno(code) => println("error number {}", code),
    }
}
```

```text
error 0, read 64 bytes
error number 2
```

You can look at `.err` and `.val` yourself. `.err` is 0 when the call worked, and 2 means that there is no such file. In a union the name for these numbers is `Errno`: `T ! (ParseError | Errno)`.

Your own functions can use the short form too, with `fail 22`.

## You cannot forget an error

A call that can fail must be used. This does not build:

```kuda no_check
func save() -> !i32 {
    return 0
}

func finish() {
    save() // KD3203: fallible result discarded
}
```

Handle the error, pass it on with `?`, or say that you do not care: `let _ = save()`.

## Values that may be missing

Use `?T` when nothing went wrong but there may be no answer:

```kuda
pkg main

func first_positive(xs: []i64) -> ?i64 {
    for x in xs {
        if x > 0 {
            return some(x)
        }
    }
    return none
}

func main() uses /io/stdout:wo {
    let xs: [3]i64 = [-4, 6, 8]
    println("{}", first_positive(xs[..]) ?? 0)

    let found = first_positive(xs[0..1])
    if found.has_val {
        println("found {}", found.val)
    } else {
        println("nothing positive")
    }
}
```

```text
6
nothing positive
```

- `??` gives the value for the missing case. The right side runs only when it is needed, and it also works on a result that failed.
- `??` binds less than any other operator, so write `(maybe ?? 1) + 2` with parentheses.
- `maybe.unwrap_or(0)` means the same as `maybe ?? 0`.
- To read `.val` without a test of `.has_val` is refused with `KD2017`.

## Clean up

`defer` runs a statement when the block ends, in the reverse order. In a loop it runs at the end of each round:

```kuda
pkg main

func main() uses /io/stdout:wo {
    defer println("last")
    defer println("second to last")
    for i in 0..2 {
        defer println("end of round {i}")
        println("round {i}")
    }
    println("body done")
}
```

```text
round 0
end of round 0
round 1
end of round 1
body done
second to last
last
```

`errdefer` runs only when the function leaves with an error. Use it to undo work that is half done:

```kuda
pkg main

func build(steps: &mut i64, ok: bool) -> !i64 {
    *steps += 1
    errdefer {
        *steps -= 1
    }
    guard ok else {
        fail 5
    }
    return *steps
}

func main() uses /io/stdout:wo {
    var steps: i64 = 0
    let _ = build(&mut steps, true)
    println("after success {steps}")
    let _ = build(&mut steps, false)
    println("after failure {steps}")
}
```

```text
after success 1
after failure 1
```

A function that cannot fail cannot have an `errdefer` (`KD3205`).

## An error that leaves main

`main` can return an error too. The program then ends with a status that is not 0:

- With `-> !i32`, the status is the error number: `fail 7` gives 7.
- With named errors, the status is the place of the error type in the alphabet: for `-> i32 ! (ReadError | ParseError)`, a `ParseError` gives 1 and a `ReadError` gives 2.

## When the program stops by itself

Some mistakes have no error value. The program prints the file and the line, and ends with status 70:

- An index or a slice out of range
- A division by zero
- An `assert` that is false, and every `panic("text")`. Both can print values: `assert(n > 0, "n is {n}")` and `panic("{n} is odd")`.
- An arena that is full. Here the message names a line of the runtime, not one of yours.

[Verification](/docs/verification) shows how to find these before you run the program.

## When the build stops

| Code | Meaning |
| --- | --- |
| `KD3201` | A `match` misses `Result.Ok` or an error |
| `KD3202` | An error is not in the signature |
| `KD3203` | A result that can fail is ignored |
| `KD3205` | `errdefer` in a function that cannot fail |
| `KD3206` | A `match` has the same error twice |
| `KD3207` | `.context()` without a buffer for the trace |
| `KD3210` | `fail` with an error that is not in the signature, or with the wrong data |
| `KD3211` | A comparison of the `.err` of a named error with a number other than 0 |

:::note
`.context()`, which adds a note to an error on its way up, does not build in a program made with `kuda build -o` or `kuda run`. Put the information into a variant of your error instead, as `NotADigit(u8)` does.
:::

The manual has [the full rules for named errors](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#typed-errors).
