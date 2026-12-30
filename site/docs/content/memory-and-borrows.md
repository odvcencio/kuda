# Memory and borrows

[[toc]]

Kuda has no garbage collector and no general heap. You decide where data lives: on the stack, in an arena, or in memory that the caller owns. This chapter shows each of them, and what the compiler checks for you.

```kuda
pkg main

func main() uses /io/stdout:wo {
    arena scratch(4KiB) {
        let names = scratch.alloc_zeroed(100)
        let codes = scratch.alloc_zeroed(28)
        names[0] = 75
        println("{} + {} bytes, first {}", names.len, codes.len, names[0])
    }
}
```

```text
100 + 28 bytes, first 75
```

## Where data lives

| Place | How you write it | When it goes away |
| --- | --- | --- |
| The stack | `var buf: [256]u8`, `let p = Point.{ x: 1, y: 2 }` | At the end of the block |
| An arena | `arena scratch(4KiB) { ... }` | All together, at the end of the block |
| The caller | A parameter `out: []mut u8` | The caller decides |
| The program | `var table: [1024]u32` outside all functions | Never |

Numbers, structs and arrays are values. An assignment makes a copy, and so does a call: a function that changes its array parameter changes its own copy.

## Arenas

Use an arena when the size of the data is only known when the program runs. You choose the capacity, and `alloc_zeroed` hands out parts of it, filled with zeros.

- To free the arena costs the same for one part or for thousands.
- An arena in a loop starts empty in each round.
- More than the capacity stops the program with status 70. It does not grow.

This function counts the bytes on standard input:

```kuda
func count_input() -> usize uses /io/stdin:ro {
    var n: usize
    arena scratch(64KiB) {
        n = io.read_stdin(scratch).len
    }
    return n
}
```

## Return data that has no fixed size

You cannot return a slice of your own array, because the array is gone by then:

```kuda no_check
func dangling() -> []u8 {
    var local: [16]u8
    return local[0..16] // KD3002: escaping or overlapping borrow
}
```

The array itself can be returned, because it is a value: with `-> [16]u8` and `return local` the function gives a copy. For data of an unknown length, let the caller bring the buffer, and return the part that you filled:

```kuda
pkg main

func greet(name: str, out: []mut u8) -> str {
    let hello = "hello, "
    var n: usize = 0
    for b in hello.bytes() {
        out[n] = b
        n += 1
    }
    for b in name.bytes() {
        out[n] = b
        n += 1
    }
    return out[..n].as_str()
}

func main() uses /io/stdout:wo {
    var buf: [64]u8
    println("{}", greet("Ada", buf))
}
```

```text
hello, Ada
```

## Borrow without a copy

`&T` and `[]T` let a function read data that it does not own. `&mut T` and `[]mut T` let it write. A struct can hold slices as well, for example the two parts of a message:

```kuda
pkg main

struct Frame {
    header: []u8,
    payload: []u8,
}

func split(raw: []u8) -> Frame {
    return Frame.{ header: raw[0..4], payload: raw[4..] }
}

func main() uses /io/stdout:wo {
    let frame = split(b"KUDAhello")
    println("{} and {}", frame.header.as_str(), frame.payload.as_str())
}
```

```text
KUDA and hello
```

Nothing is copied here: both slices point into `raw`.

### Two parts of one buffer

To change two parts at once, cut the buffer at one position. The parts cannot overlap then:

```kuda
pkg main

func swap_first(a: []mut u8, b: []mut u8) {
    let first = a[0]
    a[0] = b[0]
    b[0] = first
}

func main() uses /io/stdout:wo {
    var buf: [8]u8 = [1, 2, 3, 4, 5, 6, 7, 8]
    let mid = 4
    swap_first(buf[0..mid], buf[mid..])
    println("{} {}", buf[0], buf[4])
}
```

```text
5 1
```

A call with `buf[0..5]` and `buf[3..8]` is the error `KD3002`. Two different fields of one struct do not overlap either, so `load(s.words[..], s.block[..])` may change one and read the other.

## What the compiler checks, and what it does not

A slice, a `str` or a reference must not live longer than the memory that it points into. The compiler follows it through variables, structs and calls. In this program, `room` ends with the function `lost`, but the result still points into it:

```kuda no_check
pkg main

struct Held {
    view: []u8,
}

func wrap(p: []u8) -> Held {
    return Held.{ view: p }
}

func lost() -> Held {
    var room: [8]u8
    let v = room[..]
    let h = wrap(v)
    return h // KD3002: h holds a view of room
}

func main() uses /io/stdout:wo {
    println("{} bytes", lost().view.len)
}
```

`kuda check lost.kd` refuses it and names the `return`:

```text
kuda: sema failed (1 errors)
lost.kd:15:12: KD3002 at byte 197: escaping or overlapping borrow
```

When the caller owns the array, the same steps are correct:

```kuda
pkg main

struct Held {
    view: []u8,
}

func wrap(p: []u8) -> Held {
    return Held.{ view: p }
}

func fill(room: []mut u8) -> Held {
    room[0] = 75
    let v = room[..1]
    let h = wrap(v)
    return h
}

func main() uses /io/stdout:wo {
    var room: [8]u8
    let h = fill(room[..])
    println("{} byte, {}", h.view.len, h.view.as_str())
}
```

```text
1 byte, K
```

The compiler refuses these mistakes with `KD3002`:

- To return a view of a local array or of an arena, alone or inside a struct, a tuple, an optional or an error
- To store such a view in a variable outside all functions, or in memory of the caller
- To pass two parts of one buffer that overlap, when one of them can be written

:::warning
The check does not find every mistake. These two compile today, so look for them yourself:

- A function that keeps its parameter in a variable outside all functions. The variable still points to the memory of the caller after that memory is gone.
- Two overlapping `[]mut` slices that you hold in variables and then pass to one call

The manual lists [more mistakes that the check misses](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#still-accepted-although-wrong).
:::

The check also refuses some correct programs, for example one that returns `xs[1]` after `xs[0] = room[..]`, because an array counts as a whole. The manual shows [such programs](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#still-refused-although-right). Often a second variable is enough.

An index is always checked when the program runs, whatever slice you use.

## Handles that must be closed

A `linear struct` stands for something that you must give back, such as a lock:

```kuda
pkg main

linear struct Lock {
    id: i32,
}

func open(id: i32) -> Lock uses /io/stdout:wo {
    println("open {id}")
    return Lock.{ id: id }
}

func close(lock: Lock) uses /io/stdout:wo {
    println("close {}", lock.id)
}

func main() uses /io/stdout:wo {
    let lock = open(3)
    println("work")
    close(lock)
}
```

```text
open 3
work
close 3
```

Passing the value to a function hands it over. Two mistakes no longer build:

- Leave out `close(lock)`, and you get `KD3101`, because the lock is never given back.
- Call `close(lock)` twice, and you get `KD3102`, because the lock is no longer yours.

`defer close(lock)` also hands the lock over at once, so you cannot use the lock after that line.

## Limit the stack

Each function has a stack size that the compiler knows. `@budget` sets a limit for a function together with everything it calls:

```kuda
pkg main

@budget(stack = 32KiB)
func checksum(data: []u8) -> u64 {
    var sum: u64 = 0
    for b in data {
        sum += b as u64
    }
    return sum
}

func main() uses /io/stdout:wo {
    println("{}", checksum(b"kuda"))
}
```

```text
421
```

A function that can need more, or that calls itself without a known end, is refused with `KD8003`. `kuda facts` prints the numbers for each function:

```sh
kuda facts sum.kd
```

`@budget` can also limit arenas, tasks and disk writes: `@budget(arena = 64KiB, threads = 4, disk_write = 1MiB)`. The first two are checked when you build (`KD3006`). A write past the disk limit fails when the program runs, with the error number 28, "no space left on device".

:::note
The compiler accepts `alloc = 0` in `@budget`, but does not check it. Use `@realtime(alloc = 0)` to refuse allocation. [Verification](/docs/verification) explains it.
:::

## Link items by number

A tree or a graph does not need pointers. Keep the items in one array, and let each item name its neighbors by index:

```kuda
pkg main

const Nobody: u32 = 0xffff_ffff

struct Node {
    value: i64,
    next: u32,
}

func main() uses /io/stdout:wo {
    let nodes: [3]Node = [Node.{ value: 10, next: 2 }, Node.{ value: 30, next: Nobody }, Node.{ value: 20, next: 1 }]
    var at: u32 = 0
    while at != Nobody {
        println("{}", nodes[at].value)
        at = nodes[at].next
    }
}
```

```text
10
20
30
```

Such a structure is easy to copy, to save and to check, and it cannot point to freed memory.
