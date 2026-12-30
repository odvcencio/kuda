# Types and wire layout

[[toc]]

This chapter covers the built-in types, the rules for numbers, and structs that match a file format or a network header byte for byte.

```kuda
pkg main

@wire(size = 16, align = 4)
struct Packet {
    magic: u32be,
    version: u16be,
    flags: u16be,
    length: u32le,
    check: u32le,
}

func main() uses /io/stdout:wo {
    println("Packet is {} bytes", @sizeof(Packet))
    println("length is at byte {}", @offsetof(Packet, length))
}
```

```text
Packet is 16 bytes
length is at byte 8
```

## The built-in types

Sizes are for 64-bit programs. In `wasm32` a pointer and a `usize` have 4 bytes.

| Type | Size | Notes |
| --- | --- | --- |
| `bool` | 1 | `true` or `false` |
| `u8`, `u16`, `u32`, `u64` | 1, 2, 4, 8 | Integers from zero up |
| `i8`, `i16`, `i32`, `i64` | 1, 2, 4, 8 | Integers with a sign |
| `usize`, `isize` | 8 | For lengths and indexes |
| `f32`, `f64` | 4, 8 | Floating point, IEEE 754 |
| `u16le`, `u32be`, `i64le`, ... | 2, 4, 8 | Integers with a fixed byte order, for `@wire` structs |
| `Duration`, `Bytes`, `Money` | 8 | A time in nanoseconds, a size in bytes, an amount in millionths of a dollar |
| `[N]T` | N times `T` | An array. It is a value |
| `[]T`, `[]mut T` | 16 | A slice: an address and a length |
| `str` | 16 | A slice of bytes in UTF-8 |
| `?T` | `T` and a flag | A value that may be missing |
| `vec4f`, `vec4i`, `vec16u8` | 16 | Vectors for [SIMD](/docs/simd-and-math) |
| `mat4f` | 64 | Four `vec4f` |

:::note
`u128` and `i128` work only in the single-file form of the compiler, `kuda build --target=native --platform=linux/amd64 file.kd out`. Every other build stops with `KD2415`.
:::

## Numbers

Write a number in decimal, `0xff`, `0b1010` or `0o17`, with `_` between digits where it helps. A suffix fixes the type: `10u8`, `2.5f32`.

```kuda
pkg main

func main() uses /io/stdout:wo {
    let level: u8 = 200
    println("{}", level + 100)
    println("{} {}", 7 / 2, -7 / 2)
    println("{}", 300 as u8)
    println("{} {}", 3.99 as i32, 300.0 as u8)
}
```

```text
44
3 -3
44
3 255
```

- Integers wrap around when a result does not fit.
- Integer division rounds toward zero. The remainder has the sign of the left number: `-7 % 3` is `-1`.
- Division by zero stops the program with status 70. The message names the file and the line.
- The smallest number divided by `-1` is itself, because the result wraps.
- A cast between integers keeps the low bits. A cast from floating point drops the fraction and stops at the limits of the type.
- A conversion that could lose something needs a cast. Without `as`, a `u64` in a `u16` is the error `KD2402`.
- `%` also works on floating point, with the sign of the left number: `7.5 % 2.0` is `1.5`.

The [Specification](/docs/spec) says which operator comes first.

### Fractions

The type that a constant expression goes into decides how it is computed:

```kuda
pkg main

func main() uses /io/stdout:wo {
    let half: f64 = 1 / 2
    let zero = (1 / 2) as f64
    let near: f32 = 16777217.0
    println("{} {} {}", half, zero, near)
}
```

```text
0.500000 0.000000 16777216.000000
```

In the first line the division happens in `f64`. In the second it happens in integers, and the cast comes too late. The third number has no exact `f32`, so it becomes the nearest one.

A result that is not a number (NaN) can have either sign: amd64 and arm64 differ. Do not compare the bits of a NaN between machines.

### Constants

The compiler computes a constant exactly, and the result must fit its type. A constant can also hold a table:

```kuda
pkg main

const Base = 3

const Half: i64 = -Base / 2

const Weights: [4]u32 = [1, 2, 1 << 4, 99]

func main() uses /io/stdout:wo {
    println("{Half} {} {Weights[2]}", -Base < 0)
}
```

```text
-1 true 16
```

A constant that is too large for its type, such as `const X: u64 = 1 << 64`, is the error `KD2004`. A constant below zero needs a type. The manual has [all rules for constants](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#constants-and-float-output).

## Times and sizes

```kuda
pkg main

func main() uses /io/stdout:wo {
    let wait: Duration = 250ms + 1s
    let buffer: Bytes = 64KiB
    println("{} ns", wait.as_u64())
    println("{} bytes", buffer.as_u64())
}
```

```text
1250000000 ns
65536 bytes
```

The units are `ns`, `us`, `ms`, `s`, `m` and `h` for a time. For a size they are `B`, `KiB`, `MiB` and `GiB` in steps of 1024, and `KB`, `MB` and `GB` in steps of 1000. An amount such as `$2.50` is a `Money`. Two different units do not mix: to add a `Duration` to a `Bytes`, or to pass one for the other, is the error `KD2101`. A bare number is still accepted as an argument, so write the unit. A variable of such a type cannot be multiplied: take its number first, as in `wait.as_u64() * 2`.

## Arrays and slices

An array has its length in its type and is a value. A slice is a view of numbers that live elsewhere.

```kuda
pkg main

func rows() -> [2][3]i32 {
    return [[1, 2, 3], [4, 5, 6]]
}

func main() uses /io/stdout:wo {
    let table = rows()
    println("{} rows of {}", table.len, table[0].len)
    println("last {}", table[1][2])

    let xs: [5]i64 = [10, 20, 30, 40, 50]
    let middle = xs[1..4]
    println("{} items from {}", middle.len, middle[0])
}
```

```text
2 rows of 3
last 6
3 items from 20
```

- `xs[1..4]` starts at index 1 and stops before 4. `xs[2..]` goes to the end, and `xs[..]` takes everything.
- An index or a range outside the array stops the program with status 70.
- `[]mut T` is a slice that you can write to.

## Text

A `str` is a slice of bytes. Its length and all positions count bytes:

```kuda
pkg main

func main() uses /io/stdout:wo {
    let s = "Aλ🎹"
    println("{} bytes", s.len)
    println("the piano is at {}", str.index_of(s, "🎹"))
    println("{} {}", str.index_of(s, "z"), str.contains(s, "λ"))
}
```

```text
7 bytes
the piano is at 3
-1 true
```

`s.bytes()` gives the bytes, and `data.as_str()` reads bytes as text. Neither makes a copy. `b"KUDA"` is a slice of bytes from the start.

`==` and `<` compare two texts byte by byte. To put a text together, write it into a buffer with `format`, as the [Language tour](/docs/tour) shows.

## Structs with a fixed layout

The compiler places the fields of an ordinary struct. Choose the layout yourself with an attribute:

| Attribute | Use it for | What the compiler does |
| --- | --- | --- |
| `@wire(size = N, align = A)` | Files and network messages | Allows no gaps, and refuses a struct that is not exactly N bytes (`KD2201`) |
| `@repr(c)` | Data that you share with C code | Aligns each field as C does |

A field with an order in its type, such as `u32be`, reads and writes like any other number. The compiler swaps the bytes where it must.

`kuda explain` prints the capabilities, the structs and the cost of the functions of a file, or of a package if you name its folder. For the struct above it says:

```sh
kuda explain packet.kd
```

```text
layouts:
  struct Packet: size=16 B, align=4 B
    +0 magic: u32 (4 B)
    +4 version: u16 (2 B)
    +6 flags: u16 (2 B)
    +8 length: u32 (4 B)
    +12 check: u32 (4 B)
```

:::warning
The compiler accepts `@repr(packed)` and `@soa`, but they do not change the layout. Use `@wire` when there must be no gaps.
:::

## Enums

```kuda
pkg main

enum Op : u8 {
    Nop,
    Read = 4,
    Write,
}

func main() uses /io/stdout:wo {
    println("Write is {} in {} byte", Op.Write as u8, @sizeof(Op))
}
```

```text
Write is 5 in 1 byte
```

The type after the name sets the size. Without it an enum has 4 bytes. The [Language tour](/docs/tour) shows an enum that carries data, and [Errors and recovery](/docs/errors-and-recovery) uses such enums as errors. An enum with data needs a tag and room for its largest case, so `enum Shape { Dot, Circle(i64) }` has 16 bytes.

## Facts that you can ask for

| You write | You get |
| --- | --- |
| `@sizeof(T)` | The size of a type in bytes |
| `@offsetof(S, field)` | Where a field starts in a struct |
| `@embed_bytes("logo")` | The bytes of a file, put into the program by `kuda build --embed logo=logo.svg` |

