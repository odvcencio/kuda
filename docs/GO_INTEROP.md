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
| `struct Box` with number fields | `type Box struct` with the same field names |
| `enum Kind` | `type Kind int32` and constants such as `Kind_Small` |

Values that `const` declares go into the code as numbers. Go cannot see their names. A constant array becomes an unexported array variable such as `g0`. The file imports at most Go's `math` package.

An index outside a slice panics in Go, as in any Go code.

## What it accepts

A function for this target computes with numbers and touches nothing else. These work: `if`, `for`, `guard`, `match`, fixed arrays, calls between functions of the file, and `math.sqrt`, `abs`, `min`, `max`, `floor`, `ceil` and `copysign`.

These do not:

- `str`, `!T`, `?T` and typed errors
- functions from the library, printing, files and anything else that needs a capability
- `math.sin`, `cos`, `tan`, `exp`, `log`, `pow`, `hypot` and `fma`
- references and pointers to single values, such as `&mut f64`. Use a slice, or return a struct.
- `u32le` and the other types with a fixed byte order, generic functions, methods and `par`

The compiler stops at the first of them. In most cases it prints the place and the function, as in `vec.kd:5:12: lowering failed in Dot (1 errors)`, but not the reason. For a text it prints only `gopkg requires a numeric kernel without host operations`. Run `kuda check vec.kd` first to find ordinary mistakes.

## Other ways to combine them

- **You need files, the network or tasks in Kuda.** Build a normal program and start it from Go with `os/exec`.
- **You want the same functions in a web page.** `--target=wasm32` accepts the same kind of code. See [Web pages and 3D graphics](WEB_AND_GFX3D.md).
- **You want Go's race detector to see the code.** It does: the file is ordinary Go.

## Dual-mode Go + Plan 9 `NOSPLIT` assembly (`-o <dir>`)

Pass `-pkg <name>` and `-o <dir>` to emit a dual-mode Go package with pure-Go twins (`PureGo*`) and native Plan 9 `amd64`/`arm64` `NOSPLIT` assembly (no cgo, no C compiler):

```sh
kuda build --target=gopkg -pkg fastscan -o internal/fastscan fastscan.kd
```

This writes:

- `<pkg>_types.go` — shared enums, structs, and constant tables
- `<pkg>_mir_purego.go` — clean pure-Go MIR implementations and exported `PureGo*` twins
- `<pkg>_generic.go` — `//go:build purego || (!amd64 && !arm64)` wrappers forwarding to `PureGo*`
- `<pkg>_amd64.go` / `<pkg>_amd64.s` — `//go:build amd64 && !purego` Plan 9 `NOSPLIT` kernels (runtime `CPUID`+`XGETBV` probe for `AVX2`/`POPCNT`, safe `SSE2`/SWAR baseline)
- `<pkg>_arm64.go` / `<pkg>_arm64.s` — `//go:build arm64 && !purego` Plan 9 `NOSPLIT` baseline `NEON` kernels

Mark exported kernels with `@export("snake_name")`; Kuda emits PascalCase wrappers (`SnakeName`) alongside `PureGoSnakeName`.

### Specialized SIMD kernels and general MIR `amd64` backend

Six byte-scanning and lexer signatures emit dedicated `AVX2`/`SSE2` (`amd64`) and `NEON` (`arm64`) kernels: `scan_newlines`, `scan_until_any4`, `scan_spaces_ascii`, `scan_ident_ascii`, `scan_ascii_line`, and `lr_burst` (`amd64` `.s`; `arm64` forwards `lr_burst` to `PureGoLrBurst`).

Any other `@export` leaf function using integer scalars (`u8`..`i64`, `usize`, `isize`, `bool`), flat slices (`[]T` / `[]mut T` passed as `(unsafe.SliceData, uintptr(len))`), control flow (`if`, `while`, `break`, `continue`, `return`), and integer arithmetic/bitwise/shift/short-circuit ops compiles directly from `kudac/ir.kd` into `NOSPLIT` Plan 9 `amd64` `.s`:

- Uses caller-saved GPRs (`BX`, `R8`–`R13`, `R15`, `SI`, `DI`) with `AX`/`CX`/`DX` scratch; never touches `R14`, `BP`, or `SP`.
- Static stack frame strictly `<= 256` bytes; functions exceeding `256` bytes or using unsupported IR (floats, structs, calls, globals) fail closed cleanly to `PureGo*`.
- Preserves exact signed/unsigned shift (`SARQ`/`SHRQ`), comparison, and `IDIV`/`DIV` semantics, with outlined cold OOB stubs that write zero to `ret+off(FP)` before `RET`.

Build with `-tags purego` to disable all assembly and execute the `PureGo*` implementations everywhere.
