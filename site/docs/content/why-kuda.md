# Why Kuda

[[toc]]

Kuda is for programs that should be small, predictable and easy to check: command-line tools, servers, numeric code and graphics. This chapter shows what you get, what you give up, and when another language is the better choice.

## You can see what a function may do

This program reads the first four bytes of its own file:

```kuda
pkg main

func read_header(path: str, buf: []mut u8) -> !usize uses /fs:ro {
    let fd = fs.open_ro(path)?
    defer fs.close(fd)
    return fs.pread(fd, 0, buf)
}

func main() -> !i32 uses /fs:ro, /io/stdout:wo {
    var buf: [4]u8
    let n = read_header("/proc/self/exe", buf)?
    println("{} bytes, second byte is {}", n, buf[1])
    return 0
}
```

```text
4 bytes, second byte is 69
```

`uses /fs:ro` says that `read_header` may read files. Its caller must say so too, up to `main`. A function without `uses` cannot open a file, use the network, read the clock or start a program: the build fails with `KD4201`.

The idea comes from Plan 9, where a program sees only the resources in its own namespace. In a project, the list `allow` in `kuda.toml` sets a limit for the whole program. [Capabilities](/docs/capabilities) explains the rules and their limits.

## There is no garbage collector, and you write no lifetimes

Data lives in one of these places:

- **Values.** Numbers, structs and fixed arrays live on the stack, and a copy is a new value.
- **Arenas.** `arena scratch(64KiB) { ... }` gives you a block of memory. Kuda frees all of it at the end of the block.
- **Linear structs.** A value of a `linear struct` must be used up exactly once. Put a connection or a key in one, and the build fails with `KD3101` when you forget it.

A slice borrows memory from one of them. The compiler refuses to return a slice of an array that is about to go away (`KD3002`). It does not find every such mistake, so [Memory and borrows](/docs/memory-and-borrows) lists the cases to check yourself.

## Errors are part of the signature

`-> u8 ! ParseError` returns a byte or a `ParseError`. You pass an error on with `?` or handle it with `match`. A `match` that misses an error does not build. There are no exceptions.

## The result is small, and you can look inside

`kuda build` writes the executable itself. It needs no C compiler, assembler or linker. A program that prints one line is under 1 KB on Linux, because a feature that you do not use adds nothing.

`kuda facts` shows the cost of each function: its code size, its stack use and the system calls it can reach.

```sh
kuda facts hello.kd
```

## Checks that go further than types

| You write | You get |
| --- | --- |
| `@realtime(alloc = 0)` | The build refuses allocation, locks and system calls in that function |
| `@budget(stack = 4KiB)` | The build refuses a function that can use more stack |
| `@wire(size = 24)` | The build refuses a struct that does not have exactly that size |
| `@deterministic` | Floating-point code that may not use the shortcuts of `@fastmath` |
| `kuda verify` | A search for indexes out of range, zero divisors and broken invariants |

[Verification](/docs/verification) shows each of them in a program.

## One language, several places to run

The same compiler builds programs for Linux, Windows and macOS, WebAssembly modules, Go source, GPU code for NVIDIA cards and JavaScript for a page. Native programs can use the most of the language, and the others take smaller pieces of it. [Compilation targets](/docs/targets) says what fits where.

## What you give up

- **Kuda is young.** Iterator chains, 128-bit integers, function values and enums with data do not work in every kind of build. The compiler says so with `KD2415` and does not guess.
- **The library is small.** It covers HTTP, JSON, cryptography, math and more, but you will write things that other languages have ready.
- **Some code has had no outside review.** Nobody outside the project has reviewed the TLS client.
- **You decide about memory.** There is no general heap. You choose a size for an array or an arena before you fill it.

## When Kuda fits

Choose Kuda for a small tool or server that you want to copy as one file, for code whose permissions somebody will audit, or for math that must run without pauses.

Choose something else when you need a large ecosystem of libraries, a mature debugger, or an interface that will not change.
