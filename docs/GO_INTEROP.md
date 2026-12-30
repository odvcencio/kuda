# Use Kuda from Go

`kuda build --target=gopkg` translates a Kuda file with numeric functions into one Go source file. The result is plain Go. It needs no cgo and no C compiler, so your Go program still builds with `CGO_ENABLED=0`, for each system that Go supports.

## Call a Kuda function

1. In a Go module, save this as `vec.kd`:

   ```kuda
   pkg vec

   func Dot(a: []f32, b: []f32) -> f32 {
       guard a.len == b.len else {
           return 0.0
       }
       var sum: f32 = 0.0
       for i in 0..a.len {
           sum += a[i] * b[i]
       }
       return sum
   }

   func Scale(xs: []mut f32, by: f32) {
       for i in 0..xs.len {
           xs[i] *= by
       }
   }
   ```

2. Translate it. First comes the target, then the Kuda file, then the Go file. This form takes no `-o`.

   ```sh
   mkdir -p vec
   kuda build --target=gopkg vec.kd vec/vec.go
   ```

3. Call it from Go. The module in this example is `example.com/app`:

   ```go
   package main

   import (
   	"fmt"

   	"example.com/app/vec"
   )

   //go:generate kuda build --target=gopkg vec.kd vec/vec.go

   func main() {
   	a := []float32{1, 2, 3}
   	b := []float32{4, 5, 6}
   	fmt.Println(vec.Dot(a, b))
   	vec.Scale(a, 10)
   	fmt.Println(a)
   }
   ```

   ```text
   $ go run .
   32
   [10 20 30]
   ```

The `go:generate` line lets `go generate` write the file again after you change `vec.kd`. Commit `vec/vec.go`, and people who only build the Go module need no `kuda`.

## What you get

| Kuda | Go |
| --- | --- |
| `pkg vec` | `package vec` |
| `func Dot`, `func helper` | The same name, so a capital letter exports it in Go too |
| `f32`, `f64`, `i32`, `u8`, `bool` | `float32`, `float64`, `int32`, `uint8`, `bool` |
| `usize` | `uint64` |
| `[]f32`, `[]mut f32` | `[]float32`. The Go slice is used directly, without a copy. |
| `[4]f32` | `[4]float32` |
| `struct Box` with number fields | `type Box struct` with the same field names. Go hides a field with a small first letter from other packages. |
| `enum Kind` | `type Kind int32` and constants such as `Kind_Small`. In a `match`, write `Kind.Small`; the short form `.Small` does not build for this target. |

Values that `const` declares go into the code as numbers. Go cannot see their names. A constant array becomes an unexported array variable such as `g0`. The file imports at most Go's `math` package.

An index outside a slice panics in Go, as in any Go code. **A package with [assembly](#dual-mode-go--plan-9-nosplit-assembly--o-dir) does not panic on amd64**: read that section before you use it.

## What it accepts

A function for this target computes with numbers and touches nothing else. These work: `if`, `for`, `guard`, `match`, fixed arrays, calls between functions of the file, and `math.sqrt`, `math.abs`, `math.min`, `math.max`, `math.floor`, `math.ceil`, `math.round`, `math.trunc` and `math.copysign` on floats. A function that stores into a slice takes a `[]mut f32`; a `[]f32` is read-only.

These do not:

- `str`, `!T`, `?T` and typed errors
- functions from the library, printing, files and anything else that needs a capability
- `math.sin`, `cos`, `tan`, `exp`, `log`, `pow`, `hypot` and `fma`
- references and pointers to single values, such as `&mut f64`. Use a slice, or return a struct.
- `u32le` and the other types with a fixed byte order, tuples, enums with data, generic functions, methods and `par`

The compiler stops at the first of them. In most cases it prints the place and the function, as in `vec.kd:5:12: lowering failed in Dot (1 errors)`, and seldom the reason. For a text it prints only `gopkg requires a numeric kernel without host operations`. Run `kuda check vec.kd` first to find ordinary mistakes.

## Other ways to combine them

- **You need files, the network or tasks in Kuda.** Build a normal program and start it from Go with `os/exec`.
- **You want the same functions in a web page.** `--target=wasm32` accepts the same kind of code, and also methods and optional results inside the module. See [Web pages and 3D graphics](WEB_AND_GFX3D.md).
- **You want Go's race detector to see the code.** It does: the file is ordinary Go.

## Dual-mode Go + Plan 9 `NOSPLIT` assembly (`-o <dir>`)

With `-pkg <name>` and `-o <dir>`, the compiler writes a Go package that holds each function twice: in Go, and in the assembly language of the Go toolchain ("Plan 9" assembly). `NOSPLIT` marks assembly that never grows its stack. The package needs no cgo and no C compiler.

```sh
kuda build --target=gopkg -pkg fastscan -o internal/fastscan fastscan.kd
```

**On amd64, the assembly has no panics.** An index outside a slice ends the function, and it returns 0. An integer division by zero ends the whole program with `SIGILL`, and `recover` does not catch it. The Go version of the same function panics in both cases. So check indexes and divisors in the Kuda source, and run your tests with `-tags purego` too.

This writes:

- `<pkg>_types.go` — enums, structs and constant tables
- `<pkg>_mir_purego.go` — the functions in Go, exported with the prefix `PureGo`
- `<pkg>_generic.go` — calls the `PureGo*` functions, for other processors and with the build tag `purego`
- `<pkg>_amd64.go` / `<pkg>_amd64.s` — assembly for amd64. At its start the program asks the processor for `AVX2` and `POPCNT`, and uses `SSE2` or plain registers without them.
- `<pkg>_arm64.go` / `<pkg>_arm64.s` — assembly for arm64 with `NEON`, for five of the functions below. The others call `PureGo*`.

Put `@export("snake_name")` before each function that Go shall call. In Go its name is `SnakeName`, and `PureGoSnakeName` is always the version in Go.

### Specialized SIMD kernels and general MIR `amd64` backend

For six exported names, which scan bytes or drive a parser, the compiler has vector code of its own: `scan_newlines`, `scan_until_any4`, `scan_spaces_ascii`, `scan_ident_ascii`, `scan_ascii_line` and `lr_burst`. On arm64, `lr_burst` calls `PureGoLrBurst`.

Any other `@export` function becomes amd64 assembly if it calls no other function and uses only integers, `bool`, slices of them, `if`, `while`, `for i in 0..n`, `break`, `continue`, `return` and the integer operators:

- It uses the registers `AX`, `BX`, `CX`, `DX`, `SI`, `DI`, `R8`–`R13` and `R15`, and never `R14`, `BP` or `SP`.
- Its stack frame has at most 256 bytes. A function that needs more, or that uses floats, structs, calls, package variables or a loop such as `for x in xs`, calls its `PureGo*` version instead.
- Shifts, comparisons and divisions of signed and unsigned numbers give the same results as in Go.

Build with `-tags purego` to leave out all assembly and use the Go version of every function.
