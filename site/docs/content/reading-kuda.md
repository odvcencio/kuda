# Read a Kuda program

[[toc]]

A drawing tool stores its palette as a row of bytes. Each swatch takes three bytes, one each for red, green and blue. You want to brighten the second swatch. Which lines change the original palette? Which lines can fail? Which line needs a capability?

Save this as `palette.kd` and run `kuda run palette.kd`.

```kuda
pkg main

const Channels: usize = 3

enum PaletteError {
    PartialPixel,
    MissingSwatch,
}

func brighten(mut palette: []mut u8, index: usize, gain: u8) -> usize ! PaletteError {
    guard palette.len % Channels == 0 else {
        fail PaletteError.PartialPixel
    }
    guard index < palette.len / Channels else {
        fail PaletteError.MissingSwatch
    }
    let start = index * Channels
    var clipped: usize = 0
    for channel in 0..Channels {
        let at = start + channel
        let level = (palette[at] as u16) + (gain as u16)
        if level > 255 {
            palette[at] = 255
            clipped += 1
        } else {
            palette[at] = level as u8
        }
    }
    return clipped
}

func main() uses /io/stdout:wo {
    var colors: [6]u8 = [7, 12, 24, 239, 88, 32]
    match brighten(colors[..], 1, 24) {
        Result.Ok(n) => println("{} {} {} ({} clipped)", colors[3], colors[4], colors[5], n),
        PaletteError.PartialPixel => println("Incomplete RGB triple"),
        PaletteError.MissingSwatch => println("No such swatch"),
    }
}
```

You should see this line.

```text
255 112 56 (1 clipped)
```

## Read the signature first

| Part | What you can infer |
| --- | --- |
| `mut palette: []mut u8` | The caller supplies a writable view. Assigning to an element changes the caller's bytes. |
| `index: usize` | The caller selects a swatch by its zero-based position. |
| `gain: u8` | Each channel gains the same amount, between 0 and 255. |
| `usize ! PaletteError` | Success carries a count. Failure names one of two problems. |

The call passes `colors[..]`, a slice over the full array. The array lives in `main`. A second variable initialized with `var copy = colors` would hold its own six bytes. Mutating that copy would leave the original palette alone.

## Follow the two guards

The first guard checks the shape of the data. Five bytes cannot hold two complete swatches. The second checks the requested index. An empty palette passes the first check and fails the second.

Checking `index < palette.len / Channels` **before** multiplying keeps a very large index from wrapping around to an earlier swatch. For a valid index the product plus two is still below the length. Both guards run before the first write. The caller can retry after either error with the original colors intact.

## Trace the loop by hand

The first swatch occupies bytes 0 through 2. Index 1 puts `start` at 3. The upper end of `0..Channels` is exclusive, so the loop visits three bytes.

| Byte | Input | Add 24 as `u16` | Stored `u8` | Clipped so far |
| --- | ---: | ---: | ---: | ---: |
| Red · 3 | 239 | 263 | 255 | 1 |
| Green · 4 | 88 | 112 | 112 | 1 |
| Blue · 5 | 32 | 56 | 56 | 1 |

The largest possible sum is 510. An eight-bit addition would wrap 263 to 7 before the comparison could detect it. Widening both operands leaves room to decide what to store.

This example illustrates integer behavior. For lighting calculations, first choose a color space and work with linear light. Adding a fixed amount to encoded RGB bytes is a different operation.

## Separate the computation from output

`brighten` changes its caller's memory. It never opens a file or prints. Only `main` asks for `/io/stdout:wo`. The `match` handles success and both named errors at one point, where the program can choose a message for the user.

## Try the boundary cases

Change one argument at a time and run the program again.

| Replace the call with | Expected result | Why |
| --- | --- | --- |
| `brighten(colors[..], 1, 16)` | `255 104 48 (0 clipped)` | Exactly 255 still fits |
| `brighten(colors[..], 2, 24)` | `No such swatch` | The only indices are 0 and 1 |
| `brighten(colors[..5], 1, 24)` | `Incomplete RGB triple` | A partial swatch fails before any write |

Append this test to `palette.kd` and run `kuda test palette.kd`. It checks the property the output alone cannot show.

```kuda no_check
// Append to palette.kd above and run: kuda test palette.kd
test "a bad swatch leaves the buffer alone" {
    var rgb: [3]u8 = [7, 12, 24]
    match brighten(rgb[..], 1, 24) {
        PaletteError.MissingSwatch => assert(rgb[0] == 7 && rgb[1] == 12 && rgb[2] == 24),
        _ => assert(false),
    }
}
```

Continue with [value and control semantics](/docs/semantics), [borrowing rules](/docs/memory-and-borrows) or the [idiomatic Kuda guide](/docs/idioms).
