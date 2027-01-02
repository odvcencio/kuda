# Kuda language specification

This is the reference for the Kuda language: its syntax, types, capabilities and memory rules. It describes what the `kuda` compiler in this repository accepts and refuses today. Read it to look up a rule. To learn the language, start with [`README.md`](../README.md).

Every rule that the compiler enforces has a code such as `KD3002`. `kuda explain-error KD3002` prints its meaning and the usual fix.

Most samples leave out the first line. To run a sample that has a `func main`, put `pkg main` at the top of the file.

A form marked **not built yet** is part of the language, but the compiler refuses it with `KD2415`. That code means that the compiler lacks the form, not that the program is wrong. A second command for single files builds a few of these forms, such as `u128` and `iter()`; see [`NATIVE.md`](NATIVE.md).

Related documents:

| Topic | Document |
|---|---|
| Every command and its options | [`kudac/standalone/README.md`](../kudac/standalone/README.md) |
| Packages, manifests and library modules | [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md) |
| Platforms, releases and GPU kernels | [`NATIVE.md`](NATIVE.md) |
| Style | [`IDIOMATIC_KUDA.md`](IDIOMATIC_KUDA.md) |

---

## 1. Six core rules

1. **Capabilities are declared.** The row after `uses` names the paths that a function may touch. The row of `main` covers everything that the program reaches, or the build stops (`KD4201`). [Section 4.1](#41-paths-and-modes) says what the compiler checks in the other rows.
2. **Memory has an owner, and there is no garbage collector.** A value lives in its function, in an `arena` block or in a package variable. A reference cannot outlive what it points to (`KD3002`). You write no lifetime names in types.
3. **Layout is visible.** `@sizeof` and `@offsetof` give the layout in memory. `@derive(Wire)` writes a struct byte by byte in a stated byte order.
4. **The grammar has no conflicts.** `kuda grammar grammar/kuda.rules out.raw` prints `conflicts=0`. Parsing, checking and formatting never run code from your program.
5. **Costs can be checked.** `kuda facts` prints the size, stack and system calls of each function. `@assert_fact` stops the build when a stated cost is wrong (`KD3403`).
6. **One source, several targets.** The same function can build as a native program, a WebAssembly module, a Go file, a GPU kernel or a browser module. `kuda targets` lists the targets and the platforms.

---

## 2. Lexical elements and grammar

### 2.1 Lexical elements

**Names.** A name is an ASCII letter or `_`, then letters, digits and `_`. A declaration whose name starts with a capital letter is exported from its package. Do not use these words as names:

```text
alt arena as break cap chan const continue defer else enum errdefer extern fail
false for func guard if impl import in let linear match module mut none par pkg
return rfork struct test trait true type uses var verify while
```

The compiler refuses some of them as the name of any variable or function, such as `if` and `match`, others only at the start of a statement, and a few nowhere. `kuda lsp` never renames a declaration to one of them.

**Comments.** `//` runs to the end of the line. `/* ... */` can span lines and does not nest.

**End of a statement.** A line break ends a statement, so you write no semicolons. A statement continues on the next line in three cases:

- The line break is inside `( )` or `[ ]`.
- The line ends with an operator that still needs its right side.
- The next line starts with `.`, `{`, `,`, `=`, `else`, a closing bracket or an operator that takes two operands.

A line that starts with `*name =` is a new statement, because it stores through a reference. So is a line that starts with `(`. Use `;` to put two statements on one line. A bare block after a call needs a `;` in front of it, because `{` would continue the call.

**Integer literals.** Decimal `4096`, hexadecimal `0x4d58_5347`, binary `0b1010_0101` and octal `0o17`. `_` can stand between digits. A suffix gives the type: `u8` `u16` `u32` `u64` `usize` `i8` `i16` `i32` `i64` `isize`. A literal that does not fit its type is refused (`KD2004`, `KD2401`).

**Float literals.** `1.5` or `1.0e-6`, with an optional `f32` or `f64` suffix. A float literal needs a decimal point.

**Type of a plain literal.** The context decides. Without one, an integer literal is `i64` and a float literal is `f64`.

**Unit literals.** A number with a unit is a `Duration`, `Bytes` or `Money` value.

| Type | Stored as | Units |
|---|---|---|
| `Duration` | nanoseconds | `ns` `us` `ms` `s` `m` `h` |
| `Bytes` | bytes | `B`, then `KiB` `MiB` `GiB` (steps of 1024) and `KB` `MB` `GB` (steps of 1000) |
| `Money` | micro-dollars | `$2.00`, with up to six digits after the point |

**Text.** `"..."` is a `str` in UTF-8. An escape like `\u{41}` writes a Unicode scalar, including in a format string. `"""` starts a text over several lines. Its indentation is that of the closing quotes, and the compiler removes it. The line break before the closing quotes is not part of the text:

```kuda
func banner() -> str {
    return """
        kuda
          status="ready"
        """
}
```

The result is `kuda\n  status="ready"`. Leave an empty line before the closing quotes to end the text with a line break.

**Bytes.** `b"KUDA\x01"` and `@bytes("ab")` produce a `[]u8`. Use a number or a named constant for a single byte.

**Values in text.** `print`, `println`, `eprint` and `eprintln` take a text with fields. The compiler reads the text during the build. `{expr}` prints a value, and `{}` takes the next argument. `{{` and `}}` print braces.

```kuda
func main() uses /io/stdout:wo {
    let name = "log"
    let lines = 3
    println("{name}: {lines + 1} lines, {} bytes", 512)
}
```

`{expr:format}` sets the form of a value. A format is `[[fill]align][#][0][width][.precision][type]`: `{n:#06x}` prints 255 as `0x00ff`, `{name:<10}` fills a text up to 10 bytes, and `{load:.2}` prints two digits after the point. The [compiler manual](../kudac/standalone/README.md#formats) explains each part.

**Struct and enum literals.** `Point.{ x: 1, y: 2 }` builds a struct, also as `pkg.Point.{ ... }`. An enum value is `Status.Ready`, or `.Ready` where the type is known.

**Compile-time functions.**

| Form | Result |
|---|---|
| `@sizeof(T)` | the size of a type in bytes |
| `@offsetof(T, field)` | the offset of a field, as a `u64` |
| `@at(T, a)` | the byte array `a` read as the struct type `T` |
| `@embed_bytes("name")`, `@embed_str("name")` | a file that the build names with `--embed name=path` |
| `@mdpp("...")`, `@mdpp_file("path")` | the HTML of a Markdown text or file, as `[]u8`; see [Markdown pages](../kudac/standalone/README.md#markdown-pages) |

**Files and scripts.** A file starts with its `pkg` line. A script starts with `#!/usr/bin/env -S kuda run` and can leave out the `pkg` line; it then belongs to `pkg main`.

**Unused imports.** An import that the file does not use is refused (`KD2050`). `import path as _` keeps it.

### 2.2 Grammar

This is a summary. `grammar/kuda.rules` is the complete grammar. `[ ]` marks an optional part and `{ }` a repeated one.

```ebnf
file         = { pkg | import | { attribute } item } ;
pkg          = "pkg" path ;
import       = "import" ( spec | "(" { spec } ")" ) ;
spec         = ( path | string ) [ "as" name | "." "{" imported { "," imported } [ "," ] "}" ] ;
imported     = name [ "as" name ] ;
attribute    = "@" name [ "(" argument { "," argument } ")" ] ;

item         = function | struct | enum | trait | impl | const | global | alias
             | extern | cap | capability | test | unit | verify | bench ;

function     = "func" [ "(" parameter ")" ] name [ type_params ]
               "(" [ parameter { "," parameter } ] ")"
               [ "->" type | "!" ] [ "uses" use { "," use } ] block ;
parameter    = [ "mut" ] name ":" type ;
type_params  = "<" type_param { "," type_param } ">" ;
type_param   = name [ ":" bounds ] | "const" name ":" type ;
bounds       = bound { "+" bound } ;
bound        = path [ "<" type { "," type } ">" ] ;
use          = capability_path [ ":" mode ] ;
mode         = "ro" | "wo" | "rw" | "ctl" | "stat" | "exec" | "none" ;

struct       = [ "linear" ] "struct" name [ type_params ] "{" { field } "}" ;
field        = name ":" type [ "=" expr ] ;
enum         = [ "linear" ] "enum" name [ type_params ] [ ":" type ] "{" { variant } "}" ;
variant      = name [ "=" expr | "(" int ")" | "(" type { "," type } ")" | "{" { field } "}" ] ;
trait        = "trait" name [ type_params ] [ ":" bounds ] "{" { function } "}" ;
impl         = "impl" [ type_params ] type [ "for" type ] "{" { function } "}" ;
const        = "const" ( const_spec | "(" { const_spec } ")" ) ;
const_spec   = name [ ":" type ] "=" expr ;
global       = "var" ( var_spec | "(" { var_spec } ")" ) ;
var_spec     = name ( ":" type [ "=" expr ] | "=" expr ) ;
alias        = "type" name [ type_params ] "=" type ;
test         = "test" ( string | name ) [ "uses" use { "," use } ] block ;
verify       = "verify" ( string | name ) [ "(" { parameter } ")" ] block ;

block        = "{" { statement } "}" ;
statement    = "let" ( var_spec | "(" name "," name { "," name } ")" "=" expr )
             | "var" var_spec | "return" [ expr ] | "fail" expr
             | "guard" expr "else" block | "defer" ( block | expr ) | "errdefer" ( block | expr )
             | "while" expr block | "for" [ name "," ] name "in" expr block
             | "break" | "continue" | "arena" name "(" expr ")" block
             | "rfork" "(" expr ")" block | "bind" "(" expr "," expr [ "," expr ] ")"
             | "alt" "{" { alt_arm } "}" | expr "<-" expr
             | expr assign_op expr | expr | block ;
expr         = "if" expr block "else" ( block | expr ) | "match" expr "{" { arm } "}"
             | "par" block | operator_expression ;
arm          = pattern { "|" pattern } [ "if" expr ] "=>" ( operator_expression "," | block [ "," ] ) ;
pattern      = "_" | name | literal | "-" ( int | float )
             | variant_name [ "(" pattern { "," pattern } ")" | "{" [ pat_field { "," pat_field } ] "}" ] ;
variant_name = "." name | path "." name ;
pat_field    = name [ ":" pattern ] ;
closure      = "|" name ":" type { "," name ":" type } "|" ( expr | block ) ;

func_type    = "func" "(" [ func_param { "," func_param } [ "," ] ] ")" [ "->" type ] ;
func_param   = [ name ":" ] [ "mut" ] type ;
tuple_type   = "(" type "," type { "," type } ")" ;
```

`import std.text.{ParseU64 as Parse, SplitNext}` brings `Parse` and `SplitNext` into this file. A quoted path also accepts a selection, as in `import "demo/lib".{Add, Sub as Minus}`. Rename individual names inside the braces. Each local name must be unique. Package visibility, deprecation warnings and capability checks still apply.

A native package can declare `extern "c"` functions. Calling one requires `/unsafe/ffi:ctl`. The static native linker cannot resolve dynamic C symbols. Both `check` and `build` report `KD2415` for such calls, while `explain --caps` can inspect their requirements.

The compiler still rejects `module` in place of `pkg` and `for (a, b) in ...`. Other unsupported forms include `mount`, `integration`, `e2e`, `table` and `property`. `rfork(1)` and `bind` need Linux. See [section 4.2](#42-namespaces).

**Functions.** Parameters cannot be assigned to, except when they are marked `mut` (`KD3005`). A function has at most 32 parameters. The program starts in `func main()`. Its result is the exit status:

| Declaration | Exit status |
|---|---|
| `func main()` | 0 |
| `func main() -> i32` | the returned number |
| `func main() !` | 0, or the error number after `fail` or `?` |
| `func main() -> i32 ! E` | the returned number, or 1 after an error |
| `func main() -> i32 ! (A \| B)` | the returned number, or the position of the type of the error: 1 for the first name in alphabetical order |

`!` without a type is short for `-> !void`. A value as the last expression of a function, without `return`, is not built yet.

**Variables.** `let` declares a value that never changes, and `var` one that can change. Assigning to a `let` is refused (`KD3005`). Without an initializer, both start at zero: numbers at 0, `bool` at false, text and slices empty, optionals at `none`. Rule 3 of [section 3.5](#35-no-silent-zero) lists the types that have no zero value. A second `let` with the same name hides the first one.

**Package variables and constants.** `const` and `var` at the top of a file belong to the package. A constant can be computed from literals and other constants: `const Room = 4 * 2 + 1`, `const Half: f64 = Room * 0.5`. Whole numbers take each operator, floats take `+`, `-`, `*`, `/` and comparisons, and a cast with `as` and `@sizeof(T)` work too. A whole-number constant is computed exactly and has to be a value of its type: with `const B = 3`, `const Half: i64 = -B / 2` is -1, and `const X: u32 = 1 << 32` is refused with `KD2004`. A float constant outside the range of its type is refused with `KD2401`. A constant below zero needs a type: `const Low = -3` is refused with `KD2004`, so write `const Low: i64 = -3`. A whole-number constant without a type stands for its number: where a function names it, it has the whole-number type that is wanted there, as a literal has, or `i64`, so `let y: i64 = -B / 2` is -1 too, and with `const C = 300`, `let w: u8 = C` is refused with `KD2004`.

A package constant or variable with a fixed array type can start with an array literal:

```kuda
const Weights: [4]u32 = [1, 2, 1 << 4, 99]
var counts: [3]i64 = [7, 8, 9]
const Grid: [2][3]i16 = [[1, 2, 3], [-4, 5, 6]]
const Words: [3]str = ["a", "bb", "ccc"]
const Order: [2]Color = [.Blue, .Red]
```

Write the type with the number of elements, and give that many elements (`KD2015`). Each element is a constant expression of the element type: a number, a `bool`, a text, or a value of an enum without data. A `const` array is read-only (`KD3005`). A `var` array has these values at each start of the program.

A package can also initialize individual records and payload enums, for example `const Origin: Point = Point.{ x: 0, y: 0 }` and `var gain: Level = .Gain(7)`. Each field must fit its declared type. A `const` value cannot be assigned, borrowed mutably or passed to a mutable method. Package arrays of records remain unsupported (`KD2415`). A tuple or the result of a call cannot initialize a package variable. Constant expressions also exclude `%` on floats and `@offsetof`.

**Control flow.**

```kuda
func Classify(n: i32) -> str {
    guard n >= 0 else {
        return "negative"
    }
    let size = if n < 10 {
        "small"
    } else if n < 100 {
        "medium"
    } else {
        "large"
    }
    return size
}

func main() uses /io/stdout:wo {
    let numbers = [-1, 7, 42, 512]
    for i, n in numbers {
        println("{i}: {Classify(n)}")
    }
}
```

- A condition must be a `bool` (`KD2020`).
- `if` is also a value. Each branch then holds one expression.
- `guard cond else { ... }` runs the block when the condition is false. End the block with `return`, `fail`, `continue` or `break`. The compiler does not check that you do.
- `for x in xs` runs over an array, a slice or the bytes of a text. `for i, x in xs` also gives the index. `for i in a..b` stops before `b`, and `a..=b` includes it. A reversed range runs zero times.
- A loop over a collection cannot change that collection (`KD3306`).
- `while cond { ... }` checks its condition before each round, also after `continue`.
- A `for` loop over a type with a method `Items() -> []T` is not built yet. Write `for x in xs.Items()`.

**Match.** `match` compares one value with patterns, from top to bottom. It computes the value once.

```kuda
enum Color {
    Red,
    Green,
    Blue,
}

func Warm(c: Color) -> bool {
    return match c {
        .Red => true,
        .Green | .Blue => false,
    }
}

func Port(name: str) -> u16 {
    return match name {
        "http" => 80,
        "https" => 443,
        _ => 0,
    }
}
```

- Patterns are enum cases, numbers, `true` and `false`, text, bytes, names of constants and `_`. `|` joins alternatives. Alternatives that bind a name must bind the same names with matching types. In a result match, a bare error enum covers all its variants without covering the other error types.
- A numeric pattern can have a leading minus sign. In `-128 | 127 => 1,` both alternatives fit an `i8`. A literal outside the range of the subject gives `KD2004`. A float pattern on an integer gives `KD2015`. Float equality treats both signs of zero alike. NaN never matches a numeric literal.
- In `.Rect { w: 4, h: height }`, the arm tests `w` and binds `h` to `height`. A field can contain a nested variant, as in `.Wrap { item: .Point { x: -1, y } }`. Use `.Empty {}` for a variant with no fields. A literal test leaves other values of the variant uncovered.
- A new name as a pattern takes every value that is left, and holds a copy of it. The name of a local or a parameter is refused (`KD2302`). Write `x if x == limit => ...`.
- `pattern if condition` takes a value only when the condition is true. If not, the next arm is tried.
- A `match` covers every case (`KD2301`). For an enum and a `bool` that means an arm for each case, a `_` arm or an arm that is a name. For numbers and text it means one of the last two. An arm with a condition does not count.
- An arm that can never be taken is refused (`KD2302`).
- A pattern of another type than the value is refused (`KD2015`). For a value behind a reference `p`, write `match *p`.
- An arm is an expression or a block. An `if` or a `match` as an arm needs a block around it. In a `match` that gives a value, the last expression of the block is the value.
- [Section 3.4](#34-enums-with-data) has the patterns for enums with data. A `match` on a struct, a tuple, an array or an optional is not built yet.

**Errors.** A function that can fail says so in its result type.

| Type | Meaning |
|---|---|
| `!T` | a `T`, or an error number from the operating system |
| `T ! E` | a `T`, or a case of the enum `E` |
| `T ! (A \| B \| Errno)` | a `T`, or an error of one of several kinds |

`return v` gives the value and `fail e` the error. `?` after a call passes its error on, so the error set of the calling function must contain it (`KD3202`). `a ?? b` and `a.unwrap_or(b)` take `b` instead of an error. A `!T` also has the fields `.val` and `.err`; `.err` is 0 on success.

A `match` on a result names `Result.Ok(value)`, the error cases, and `_` or a name for the rest. It must cover every error (`KD3201`).

```kuda
enum PortErr {
    Empty,
    NotDigit,
}

func ParsePort(text: str) -> u16 ! PortErr {
    guard text.len > 0 else {
        fail PortErr.Empty
    }
    var port: u16 = 0
    for b in text {
        guard b >= 48 && b <= 57 else {
            fail PortErr.NotDigit
        }
        port = port * 10 + (b - 48) as u16
    }
    return port
}

func main() uses /io/stdout:wo {
    match ParsePort("80a") {
        Result.Ok(port) => println("port {port}"),
        PortErr.Empty => println("no port"),
        PortErr.NotDigit => {
            println("not a number")
        },
    }
}
```

A case of an error enum can carry data. Declare `BadDigit(usize)`, fail with `PortErr.BadDigit(i)`, and match with `PortErr.BadDigit(at) => ...`.

`Errno` in a set of errors stands for the numbers of the operating system, and `.Errno(n)` is their pattern:

```kuda
enum ReadErr {
    Empty,
}

func size(path: str) -> u64 ! (ReadErr | Errno) uses /fs:ro {
    let file = fs.open_ro(path)?
    defer fs.close(file)
    let bytes = fs.fsize(file)?
    guard bytes > 0 else {
        fail ReadErr.Empty
    }
    return bytes
}

func main() uses /fs:ro, /io/stdout:wo {
    match size("no-such-file") {
        Result.Ok(n) => println("{n} bytes"),
        ReadErr.Empty => println("empty"),
        .Errno(n) => println("error {n}"),
    }
}
```

It prints `error 2`. An error that the set does not name is refused after `fail` (`KD3210`), an arm that is never taken is refused (`KD3206`), and so is a comparison of the `.err` of such a result with a number other than 0 (`KD3211`). [Typed errors](../kudac/standalone/README.md#typed-errors) in the compiler manual has the full rules. [`stdlib/README.md`](../stdlib/README.md) has the rules for errors in library functions.

**Clean-up.** `defer` runs a call or a block at the end of the enclosing block, for every way out of it. `errdefer` runs only when the function fails, and needs a function that can fail (`KD3205`). Several of them run in reverse order. Each round of a loop has its own list, which also runs before `continue` and `break`. A return value is computed before the clean-up runs.

**Order of evaluation.** The receiver comes first, then the arguments from left to right. Fields of a literal, elements of an array and slice bounds follow the order of the source. The right side of `&&`, `||`, `??` and the argument of `unwrap_or` run only when they are needed. The bounds of a range loop are computed once.

**Arrays are values.** Passing or returning an array copies it. A function that changes its own `mut` array parameter does not change the array of the caller. You can index a call directly: `Rows(m)[1][2]`.

**Stop on a wrong state.** `assert(cond)` ends the program with status 70 when the condition is false. It writes the file, the line and the condition to the standard error output. `assert(cond, "{n} of 4 rows")` writes your text in place of the condition, and `panic("no route to {name}")` always ends the program. [Section 5.4](#54-runtime-calls-and-their-capabilities) has the exact form.

**Tests.** `kuda test` and `kuda test --list` recognize `test`, `unit` and `bench` blocks. A `bench` block runs once like a test and reports no timings. `verify` blocks belong to `kuda verify`.

### 2.3 Operator precedence

From weakest to strongest binding:

| Level | Operators | Grouping |
|---:|---|---|
| 1 | `??` | right |
| 2 | `\|\|` | left |
| 3 | `&&` | left |
| 4 | `\|` | left |
| 5 | `^` | left |
| 6 | `&` | left |
| 7 | `==` `!=` | left |
| 8 | `<` `<=` `>` `>=` | left |
| 9 | `<<` `>>` | left |
| 10 | `+` `-` | left |
| 11 | `*` `/` `%` | left |
| 12 | `as` | left |
| 13 | prefix `-` `!` `~` `*` `&` `&mut` `<-` | |
| 14 | `f(x)` `a[i]` `a[lo..hi]` `x.field` `T.{ ... }` `x?` | left |

`==` and `<` bind tighter than `&`, `^` and `|`, as in C. So `a & b == 0` means `a & (b == 0)`. The compiler refuses that for a number `a` and tells you to write `(a & b) == 0` (rule 9 of [section 3.5](#35-no-silent-zero)).

`+= -= *= /= %= |= &= ^= <<= >>=` assign and compute in one statement. They have no value.

Arithmetic, ordering, bitwise, and logical operators (unary and binary) reject `&T`, `&mut T`, and `chan<T>` (`KD2015`; dereference references explicitly with `*p`). Only `==` and `!=` between matching reference or channel types, and `??`, are accepted.

`<`, `<=`, `>` and `>=` on two texts compare byte by byte, as unsigned numbers. A text that is the start of the other one is the smaller one. A `str` and a `[]u8` can stand on either side.

`%` on two floats is the exact remainder with the sign of the left side, as the C function `fmod` gives it. `x % 0.0` is a NaN.

---

## 3. Types and layout

### 3.1 Built-in types and sizes

Sizes on the 64-bit platforms:

| Type | Bytes | Notes |
|---|---:|---|
| `void`, `bool` | 0, 1 | |
| `u8` `u16` `u32` `u64`, `i8` `i16` `i32` `i64` | 1, 2, 4, 8 | |
| `usize` `isize` | 8 | 4 for `wasm32` |
| `u16le` `u32le` `u64le`, `u16be` `u32be` `u64be`, `i16le` to `i64be` | 2, 4, 8 | the byte order of `@derive(Wire)` |
| `f32` `f64` | 4, 8 | |
| `Duration` `Bytes` `Money` | 8 | |
| `vec4f` `vec4i` `vec16u8` | 16 | the same types as `Vec<f32, 4>`, `Vec<i32, 4>`, `Vec<u8, 16>` |
| `mat4f` | 64 | four columns of `vec4f` |
| `str`, `[]T`, `[]mut T` | 16 | an address and a length |
| `[N]T` | N times `T` | |
| `&T` `&mut T` `*T` | 8 | |
| `chan<T>` | 8 | |
| `?T` | depends on `T` | `?i32` is 16, `?str` is 24, a `?&T` is 16 |
| `(A, B)` | as a struct with these fields | see [Tuples](#tuples) |
| `func(T) -> R`, `&func(T) -> R` | 8 | see [Function types and closures](#function-types-and-closures); not for `wasm32` |
| `enum` without data | 4, or its stated type | `enum E : u8` is 1 |

Not built yet: `i128`, `u128`, `Fid`, `Idx<T>` and `Arena` as the type of a parameter.

**Conversions.** An integer widens on its own when every value fits. An `f32` becomes an `f64`, and an integer becomes a float, on its own too; a large integer is then rounded. Every other conversion needs `as` (`KD2402`). A cast to a smaller integer keeps the low bits. A cast from a float drops the fraction and stops at the limits of the target type, and a NaN becomes 0.

**Arithmetic.** Integers wrap around on overflow. A division of integers by zero stops the program with status 70, also with `%`. A division of floats by zero gives an infinity or a NaN, and the program goes on. Integer division drops the fraction, so `-7 / 2` is `-3`. A shift uses its count modulo the width of the type. `==` compares text and bytes by content.

#### Typed numeric expressions

A stated float type gives plain literals their precision. `let half: f64 = 1 / 2` divides floats, so the result is `0.5`. In `(1 / 2) as f64` the division happens first, in integers, so the result is `0.0`. `let g: f32 = 16777217.0` rounds to the nearest `f32`, which is `16777216.0`.

### 3.2 Layout

A struct keeps the order of its fields. Each field stands at a multiple of its own alignment, and the size is a multiple of the largest one. That is the layout of C, and `@repr(c)` states that you depend on it. An enum has the size of its stated type, or 4 bytes.

**`@derive(Wire)`** gives a struct a method that writes its fields one after another, without padding, each in its stated byte order:

```kuda
@derive(Wire)
struct Header {
    kind: u8,
    length: u32be,
    id: u16le,
}

func main() uses /io/stdout:wo {
    let h = Header.{ kind: 1, length: 258, id: 7 }
    var buf: [16]u8
    match h.ToWire(buf[..]) {
        Result.Ok(bytes) => {
            for b in bytes {
                print("{b} ")
            }
        },
        _ => println("the buffer is too short"),
    }
}
```

It prints `1 0 0 1 2 7 0`.

**`@wire(size = N, align = A)`** states the size of a struct without padding. The compiler refuses a struct whose field sizes do not add up to `N` (`KD2201`).

Two parts of the layout rules are not applied in memory yet. The compiler accepts these programs without a message, so do not depend on either:

- A `@wire` or `@repr(packed)` struct should have no padding. In memory it has the padding of a plain struct: `@sizeof` of a 13-byte `@wire` struct can be 16.
- A `u32be` value should be stored with its high byte first. In memory every integer has the byte order of the processor. Only `ToWire` writes the stated order.

To read or write bytes in a fixed order, use `ToWire` or the readers and writers of `std.wire`.

**`@soa`** in front of a struct is accepted. An array of such structs still has the layout of an array of plain structs.

### 3.3 Scalar math

These calls need no import and take `f32` or `f64`. A call with two different types gives `f64`.

| Calls | Result |
|---|---|
| `math.abs` `math.sqrt` `math.exp` `math.hypot(x, y)` | |
| `math.sin` `math.cos` `math.tan` `math.asin` `math.acos` `math.atan2(y, x)` | angles are in radians |
| `math.min` `math.max` | NaN if one argument is NaN; `-0.0` is smaller than `0.0` |
| `math.floor` `math.ceil` `math.trunc` | the whole number below, above, towards zero |
| `math.round` `math.round_even` | halves go away from zero, or to the even neighbor |
| `math.copysign(x, sign)` | |
| `math.f32_bits` `math.f64_bits`, `math.f32_from_bits` `math.f64_from_bits` | the bits of a float |
| `math.bf16_bits` `math.bf16_from_bits` | conversion between `f32` and BF16 bits in a `u16`; rounds to the nearest, and a tie to the even one |

`abs`, `sqrt`, `min` and `max` also work without `math.`, unless your package has a function of that name. `min` and `max` take integers too. [`std.math`](PACKAGES_AND_STDLIB.md) has `ExpF64`, `LogF64`, `TanF64` and more, with stated error bounds. `math.f32_exp_approx` and `math.f32_exp2_approx` are not built yet.

**NaN.** When `+`, `-`, `*`, `/` or `sqrt` makes a NaN out of numbers or infinities, its bits depend on the processor:

| Processor | `f32` | `f64` |
|---|---|---|
| amd64 | `0xffc00000` | `0xfff8000000000000` |
| arm64 | `0x7fc00000` | `0x7ff8000000000000` |

An operation on an existing NaN can keep its bits.

### 3.4 Enums with data

A case of an enum can hold data. A leading dot is enough when the type is known, also inside another case:

```kuda
enum Level { Silent, Gain(u8), Wide(i64) }
enum Event { Stop, Set(Level) }

func initial() -> Event {
    let quiet: Level = .Gain(7)
    return .Set(quiet)
}
```

A case that has data must be written with it. A wrong number of values is refused with `KD2040`, or with `KD3210` after `fail`, and a value of another type with `KD2015`. A case with named fields takes them by name: `Shape.Rect.{ w: 2, h: 5 }`.

Only a `match` reads the data. `==` on such an enum is refused (`KD2015`). `Level.Gain(n)` names the parts by position, `Shape.Rect { w, h }` names fields, and `_` skips a part. Each name is a read-only copy. The rules for the arms are under "Match" in [section 2.2](#22-grammar), and the [compiler manual](../kudac/standalone/README.md#enums-with-data-and-match) has a program for each form.

An enum that contains itself has no finite size (`KD2504`). Store a slice of it or an index, because the data cannot hold a reference (`KD3001`).

#### Tuples

`(A, B)` is the type of a tuple, and `(a, b)` is its value. A tuple has two or more elements. Its elements have the offsets, and the tuple has the size and the alignment, of a struct with fields of the same types in the same order. Two tuple types with the same element types in the same order are one type. The elements of a tuple expression are computed from left to right.

```kuda
func split(xs: []u8, at: usize) -> ([]u8, []u8) {
    return (xs[..at], xs[at..])
}

func rest(xs: []u8) -> []u8 {
    let (_, after) = split(xs, 1)
    return after
}
```

`let (a, b) = value` gives a read-only name to each element, and `_` skips one. A wrong count or a name that occurs twice is refused (`KD3304`). The rules for borrowed values, linear values and zero values see through a tuple to its elements. The [compiler manual](../kudac/standalone/README.md#tuples) lists the uses that stop the build.

#### Function types and closures

`func(T, U) -> R` is the type of a function. Its value is the address of a function: the name of a function, or a closure that names no local variable. The type can stand wherever a type can, also in a tuple and in the data of an enum. `&func(T, U) -> R` is a borrowed function. It also holds a closure with the values that it captured, and can stand only in a parameter, a `let` and a capture (`KD3302`).

A `uses` row belongs to a function type only in a parameter, in a field, in a variable with a type, and in a `type` alias. In a parameter and in a field the row has one entry. For a tuple and for the parentheses of an enum case, name the type with an alias. In `func F() -> func(i64) uses /io/stdout:wo` the row belongs to `F`. `func(T) -> R ! E` is a function that can fail with `E`.

A function converts to a function type when the parameters, their `mut` and the result are the same (`KD2015`), and when the rights of the function are in the row of the type (`KD4201`). A call through a value needs the row of the type. A variable with a function type starts unset, and a call of an unset value stops the program with status 70.

A closure `|x: T| expression` or `|x: T| { ... }` copies the variables that it names, at the place where it is written. It cannot change a copy (`KD3005`), return a reference to one (`KD3002`), or capture a linear value (`KD3303`). A closure with captures cannot be returned (`KD3302`) or stored (`KD2015`). Each parameter needs a type (`KD3301`), and in a closure with braces only `return` gives a result.

```kuda
func count(items: []i64, keep: &func(i64) -> bool) -> usize {
    var n: usize = 0
    for x in items {
        if keep(x) {
            n += 1
        }
    }
    return n
}

func main() uses /io/stdout:wo {
    let limit = 10
    let items: [3]i64 = [3, 12, 40]
    println("{}", count(items[..], |x: i64| x > limit))
}
```

It prints 2.

A linear or an optional result of a call through a value has the rules of a call by name (`KD3101`, `KD2017`). A `@constant_time` function cannot make or reach such a call (`KD4401`). [Function values and closures](../kudac/standalone/README.md#function-values-and-closures) in the compiler manual lists what is not built yet.

### 3.5 No silent zero

A program must not get a zero where it did not write one, and must not lose a failure. `check`, `verify` and `build` enforce these rules.

1. **A fallible result is used.** A call that can fail cannot stand alone as a statement (`KD3203`). Pass the error on with `?`, handle it, or write `let _ = call()`. The compiler checks this only for a direct call of a function in the same package. It does not report a dropped result of a method that you wrote, of a function in another package or of a runtime call such as `fs.write_file`.
2. **A function that declares a value returns one.** Each path ends with `return`, `fail` or `panic`, or in a `while true` loop without `break` (`KD2016`).
3. **A declaration without an initializer needs a zero value.** A reference has none. Neither has a struct that holds a reference without a default, nor a tuple with such an element, nor an enum whose stated numbers all differ from zero or whose first case holds data without a zero value (`KD2018`).
4. **A `match` takes every value** (`KD2301`). On literals it has a last arm that is `_` or a name. On an enum or a `bool` it can have an arm for each case instead. An arm with a condition does not count.
5. **A conversion on its own keeps each value.** An integer widens within its signedness, and an unsigned integer widens to a larger signed type. Every other integer conversion, `f64` to `f32`, and a float to an integer need `as` (`KD2402`).
6. **An optional is tested before it is read.** `x.val` needs a test of `x.has_val`, `x.is_some()` or `x.is_none()` that still holds (`KD2017`). `x ?? other` and `x.unwrap_or(other)` need no test. In a function with an optional return type, `x?` returns `none` early when `x` is absent.
7. **A name in a text exists.** `println("{name}")` is an error when nothing in scope has that name (`KD2002`).
8. **Two `par` branches do not share a package variable.** If one branch stores it and another reads or stores it, the program is refused, also when a called function does the access (`KD3007`). Atomic operations are exempt. `@guarded` on the variable says that the program orders the accesses itself.
9. **A truth value and a number do not meet in one operator** (`KD2015`). `&`, `|`, `^`, `==` and `!=` take a `bool` on both sides; no other arithmetic, shift or comparison operator takes one. Mix them with a cast, as in `(f as u8) ^ 0x5a`.

The [compiler manual](../kudac/standalone/README.md#rules-that-reject-a-silent-zero) gives the exact conditions and the limits of each rule.

### 3.6 Deprecated functions

`@deprecated("message")` marks a function that has a replacement. The message names the replacement:

```kuda
struct Tally {
    n: u64,
}

@deprecated("use Tally.Total")
func Sum(t: &Tally) -> u64 {
    return t.Total()
}

func (t: &Tally) Total() -> u64 {
    return t.n
}
```

A call still compiles and runs. The tools report it with the place, the name and the message, for example `app.kd:18:13: KD7018 at byte 229: Sum is deprecated: use Tally.Total`. The attribute also works on a method.

- `kuda lint file.kd` reports calls of functions in the same file. With `--strict` a finding gives status 1.
- `kuda check <dir>` also reports calls of functions in other files and in imported packages. `kuda check` of a file with `func main` reports those in the file and in imported packages. These lines are warnings and do not change the exit status.

A deprecated function can call another one of its own package without a report.

---

## 4. Capabilities

### 4.1 Paths and modes

A capability is a path and a mode after `uses`:

```kuda
func countBytes(path: str) -> !u64 uses /fs:ro {
    let file = fs.open_ro(path)?
    defer fs.close(file)
    return fs.fsize(file)?
}
```

**Modes.** Each mode contains the modes before it:

```text
none < stat < ro, wo < rw < ctl
```

`ro` and `wo` do not contain each other. `exec` allows starting programs; only `ctl` contains it, and it contains none of the others. Write the mode: a path without one, such as `uses /fs`, does not cover a call that needs `ro` (`KD4201`). Another word as a mode is refused (`KD4200`).

**Paths.** A path covers the paths below it. `/fs` covers `/fs/journal`, but not `/fs2` or `/net`.

**`main`.** The row of `main` must cover every capability that the program reaches, in your code and in the libraries (`KD4201`). Read that row to know what a program can touch. A runtime call needs the path of its table row in [section 5.4](#54-runtime-calls-and-their-capabilities). For a file call, a row for a folder also counts: `/fs/data:ro` on `main` covers `fs.open_ro`. The compiler does not compare that folder with the paths that the program opens, so the program can open any file. Only a program built with `--seal` is kept to the folders of its row; see [Keep a program to some folders](../kudac/standalone/README.md#keep-a-program-to-some-folders). v0.20.0 refuses a folder row for a file call.

**Other functions.** Capability rows are explicitly required at boundaries: `main`, exported functions (uppercase initial letter), `extern` declarations, any function with an explicit `uses` clause (once declared, strictly enforced), `@pure` functions, and function values/callbacks (converting a private helper to `func(...)` checks its full inferred+declared row against the target function type). Private (unexported) intra-package helpers without an explicit `uses` row and without `@pure` infer their capabilities transitively over the intra-package call graph (including mutual recursion) and pass them up to every enclosing boundary (`KD4201`). Marking a function `@pure` asserts zero capabilities: declaring `uses` or calling any capability-bearing operation directly or transitively fails with `KD4201`. Internal runtime hooks (`system` / `net`) and test blocks are excluded. Inspect the derived capability graph and each function's role (`boundary` | `inferred` | `pure` | `extern`) with `kuda explain --caps [--json]`.

Each function's `uses` row must cover its own runtime calls and callee rows. A function that calls `clock.wall_ns` needs `/clock:ro` even when `main` already lists it. A row for `/env/name` does not grant `/env:ro`. An operation that needs `/fs:rw` requires one entry with `rw` or `ctl` mode. Separate `ro` and `wo` entries do not cover it. Functions marked `@audited_unsafe` encapsulate `/unsafe/*` rights so pure callers do not inherit them.

**Manifest.** `[capabilities] allow` in `kuda.toml` limits the packages of the project and every package that the program imports (`KD4202`). An entry names a top path and a mode, such as `/fs:ro`. The list does not know folders: a row of `main` for a folder, such as `/fs/workspace:ro`, stops with `KD4202` in a project that has a list, also when the list names that folder.

**Unsafe code.** A read through a raw pointer needs `/unsafe/raw:ro` (`KD4301`). `(&x) as *u8` views the bytes of a value; the [compiler manual](../kudac/standalone/README.md) has the rules.

#### Capability scopes

```kuda
pkg main

func answer() -> i32 { return 42 }

func main() uses /proc/fork:ctl, /io/stdout:wo {
    let n = os.isolate(CAP_NONE, answer)
    rfork(CAP_IO_STDOUT) { println("{}", n) }
}
```

`rfork(mask) { ... }` limits a block to a subset of the surrounding rights. Use a constant expression such as `CAP_CLOCK_RO | CAP_IO_STDOUT` or a `let` bound to one. The compiler checks calls through helpers and function values too. This form runs in the current process. Write `CAP_NONE` for an empty mask. A numeric flag such as `1` or `plan9.RFNAMEG` selects the [namespace form](#42-namespaces).

On Linux, add `CAP_ISOLATE` to run the block in a child. The parent waits for it to finish and exits with status 71 on failure. An isolated block must finish normally. The compiler rejects `return`, `break`, `continue`, `fail` and `?` anywhere inside it. To return a value, use `os.isolate(mask, f)` with a function of type `func() -> i32`. It returns the function's result, a negative error or signal number, or `-(128 + status)` for a nonzero child exit. Reserve negative values for failures when you need to distinguish them.

Both child forms require `/proc/fork:ctl`. With the scheduler, use `@budget(threads = 1)`. Tape recording and constant-time functions cannot create an isolated child. The child starts with a copy of the parent's memory. It closes inherited descriptors except the result pipe and permitted standard streams, then installs a Linux system call filter. Use `CAP_NONE`, `CAP_FS_RO`, `CAP_FS_RW`, `CAP_NET_RW`, or individual console, clock, random and environment rights. Read-only file access requires Landlock ABI 3. If setup fails, the child exits with status 71 before it runs user code.

A `cap` schema describes entries and a `capability` declares verbs. The native compiler checks the path, mode, verbs and depth when delegating a local `Grant`. Revoking a local handle marks its local delegates inactive. Clunking closes one handle. These checks track local metadata only. Copies outside the local delegation tree have no shared revocation state. Runtime operations still require their normal `uses` rights, and native verb dispatch is unavailable (`KD4210`).

### 4.2 Namespaces

`rfork(1) { ... }` gives the programs that a block starts a view of the files of their own. In the block, `bind(from, to)` puts the folder or file `from` at the path `to`:

```kuda
pkg main

import std.plan9

func main() -> !i32 uses /fs:rw, /proc:exec, /proc/ns:ctl {
    fs.mkdir_all("work/tmp")?
    let args: [2]str = ["-c", "echo one > /tmp/note"]
    rfork(plan9.RFNAMEG) {
        bind("work/tmp", "/tmp")
        return proc.spawn("/bin/sh", args[..])?
    }
}
```

The shell writes the file `work/tmp/note`. The real `/tmp` does not change, and no other program sees the binding.

- **Which programs.** A binding counts from its statement to the end of the block, for each program that `proc.run`, `proc.spawn`, `proc.start` or `proc.start_pipes` starts, also in a function that the block calls. Everything that such a program starts sees the same files. The binding does not change the view of the program with the block.
- **The end.** Every way out of a block removes its bindings: its end, `return`, `break`, `continue`, `?` and `fail`. A block in a block adds to the bindings of the outer one.
- **Flags.** `rfork` takes 1, which `std.plan9` calls `RFNAMEG`. `bind` takes 0 for read and write, which is the default, or 8 for read only, which is `plan9.MOUNT_READONLY`.
- **Errors.** The kernel makes the bindings when a program starts. If it refuses, the call fails with the error of the kernel, and the program does not start.
- **Capability.** `rfork` needs `/proc/ns:ctl`, and a call that starts a program needs `/proc:exec`.
- **Refused.** The compiler refuses an `fs` call with a path in the block, because that call does not see the bindings. It refuses `rfork` in a program with `par`, `chan` or `alt`, in `@realtime` code, with `--tape`, and for every platform but Linux. The [compiler manual](../kudac/standalone/README.md#start-a-program-in-a-private-namespace) lists the limits.

`mount(server, "/path", flags)` puts a server at a path. `cap Name at "/path" { file "data": rw u64, }` describes the files of a server, and `capability Name { ... }` its methods.

Native programs support `cap` and `capability` as described under [capability scopes](#capability-scopes). `mount` remains available in the simulation model. `kuda verify` runs a `verify` block with `rfork`, `mount` and simulated files and clocks; the [compiler manual](../kudac/standalone/README.md) describes that model.

To limit a finished program, build it with `--seal` and start it with `kuda cell-run`. `--seal` writes the list of allowed system calls into the program, and the Linux kernel stops any other call. The manual describes both, with their limits.

---

## 5. Memory

Kuda checks memory at compile time with three rules. There is no garbage collector, and types carry no lifetime names.

1. **Values and linear values.** Numbers, structs and arrays are copied when you assign or pass them. A `linear struct` is moved instead: it must be used exactly once on every path (`KD3101`), and not after it was moved (`KD3102`).
2. **Views do not outlive their storage.** `&T`, `&mut T`, `[]T`, `[]mut T` and `str` point to memory that something else owns. A function can return a view of its parameters, but not of its own variables or arenas (`KD3002`).
3. **A writer is alone.** When one call takes two views of the same storage and one of them can write, the two must not overlap (`KD3002` for slices, `KD3005` for references). References to two fields of one struct do not overlap.

```kuda
linear struct Handle {
    fd: i32,
}

func Open() -> Handle {
    return Handle.{ fd: 3 }
}

func Close(h: Handle) -> i32 {
    return h.fd
}

func main() -> i32 {
    let h = Open()
    return Close(h)
}
```

Without the call of `Close`, the build stops with `KD3101`. A linear value inside an ordinary struct is not followed.

**Arenas.** An `arena` block takes a fixed amount of memory at its start and gives it back at its end, for every way out of the block:

```kuda
func main() uses /io/stdout:wo {
    arena scratch(4KiB) {
        let line = scratch.alloc_zeroed(80)
        line[0] = 65
        println("{line.len} bytes, first {line[0]}")
    }
}
```

- `alloc_zeroed(n)` returns `n` zero bytes as a `[]mut u8`. The program stops with status 70 when the arena is full.
- Memory of an arena cannot leave its block (`KD3002`).
- `fs.read_file` and `io.read_stdin` put their data into an arena that you pass.
- A literal size can request up to 6 MiB. For a computed size such as `arena scratch(n)`, the runtime checks a 1 MiB limit before reserving stack space. A larger request ends the program with status 70. Each active computed arena adds 1 MiB to `@budget(stack)` checks. Keep the combined stack use of callers and callees within the platform limit.

**Slices.** `a[lo..hi]` is a view from `lo` up to, but not including, `hi`. `a[lo..]`, `a[..hi]` and `a[..]` leave out an end. An index or a range outside the array stops the program with status 70 and the message `index out of range` or `slice bounds out of range`. The compiler leaves the check out where it can prove it is not needed; `kuda build --proof-opt=count` prints how often.

A `[]mut T` needs a `var` array or another `[]mut T`. Writing through a `[]T` is refused (`KD3005`).

**Text.** Positions in a `str` are byte positions in UTF-8. `"Aλ🎹".len` is 7. `str.index_of("Aλ🎹", "🎹")` is 3, and `-1` when there is no match. A slice can cut a character in two. `s.bytes()` views a text as `[]u8`, and `b.as_str()` views bytes as text, without a copy.

**Not checked yet.** The compiler accepts this program although rule 2 forbids it. `kept` shows memory of `f` after `f` has ended:

```kuda
var kept: str

func keep(s: str) {
    kept = s
}

func f() {
    var room: [8]u8
    keep(room[..].as_str())
}
```

[Views that outlive their storage](../kudac/standalone/README.md#views-that-outlive-their-storage) in the compiler manual lists the other mistakes that the check does not find.

#### Splitting a mutable slice

Two ranges that share one index, or whose literal bounds do not meet, are disjoint. So one call can write to both halves of a buffer:

```kuda
func process(left: []mut u8, right: []mut u8) {}

func render(buf: []mut u8, mid: usize) {
    process(buf[0..mid], buf[mid..buf.len])
}
```

`[0..513]` with `[512..1024]`, the same buffer twice, and ranges with unrelated bounds are refused (`KD3002`). Two views that only read can overlap. The methods `split_at_mut_left` and `split_at_mut_right` are not built yet.

#### Fields and elements

Two different fields of one struct are disjoint, at any depth. A call can change one and read the other:

```kuda
pkg hash
struct State { block: [64]u8, words: [16]u32, count: usize }
func load(words: &mut [16]u32, block: []u8) {}
func (s: &mut State) Mix() {
    load(&mut s.words, s.block[..])
}
```

The same holds for two elements with different constant indexes, such as `xs[0]` and `xs[1]`, for ranges of one array that are disjoint by the rules above, and for two different fields of elements, such as `xs[i].a` and `xs[j].b`. A struct and one of its fields overlap. So do `xs[i].a` and `xs[j].a`, because `i` and `j` can be equal. A name such as `let w = &mut s.words` stands for the place that it was made from. If the program changes the index or the bound between two borrows, as in `let w = &mut rows[i]`, `i += 1` and `rows[..i]`, the two values are not known to be equal, and the borrows overlap.

#### Grouping borrowed views

A struct can hold views. Copying the struct copies the views, and the elements stay where they are:

```kuda
struct Tables {
    curve: []f64,
    steps: []f64,
}

struct State {
    hits: []mut u32,
    phase: []mut f64,
}

func Hit(state: State, tables: Tables) {
    state.hits[0] += 1
    state.phase[0] += tables.steps[0] * tables.curve[1]
}
```

Such a struct lives only as long as the shortest view in it. Returning a struct with a view of a local array, or putting it into a package variable, is refused (`KD3002`).

#### Results that hold a view

The result of a call can hold a view that came in as an argument: as the view itself, or in a struct, tuple, enum, optional, result, array or generic type, at any depth. Such a result lives only as long as the storage of that argument. It makes no difference how many names or branches are between the view and the place where it leaves:

```kuda
pkg frame
struct Frame { data: []u8, size: usize }
func Make(data: []u8) -> Frame { return Frame.{ data: data, size: data.len } }

// The caller owns the bytes.
func first(p: []u8) -> Frame { return Make(p[..4]) }

// The bytes end with the function. `return f` would be KD3002.
func size() -> usize {
    var room: [16]u8
    let v = room[..]
    let f = Make(v)
    return f.size
}
```

Which arguments count:

- If the compiler can read the body of the called function, also in another package, the result borrows from the arguments that the body can lead to the result. An error that the function gives with `fail` borrows on its own account, and `?` passes this on.
- If it cannot, as for a function value, a method of a trait bound or an `extern` function, the result borrows from each argument that is or holds a view, unless the types show that the result cannot hold a view of that storage.
- A result whose type can hold no view borrows nothing.
- The fields of a struct variable count apart. If one field is a view of a local, another field can still leave the function. An argument, the result of a call, an array and a struct in a field count as a whole.
- The storage that a value points to counts apart from what that storage points to in turn. With `var parts: [2][]u8 = [p, p]` and `let list = parts[..]` you can return `list[1]`, a view of `p`, but not `list`.

The same holds for what a function stores through a `&mut` or a `[]mut` parameter, and for a value that it sends over a channel. What a function value stores counts too, if the compiler can see which function it is: a closure or a named function that is an argument or in a local variable, also in an array, a tuple or a field of it, and also if the variable has a written function type or gets another function later:

```kuda
struct Held { view: []u8 }
func put(h: &mut Held, v: []u8) { h.view = v }
func f(h: &mut Held) {
    var room: [16]u8
    let g: func(&mut Held, []u8) = put
    // `g(h, room[..])` would be KD3002.
    println("{}", room.len)
}
```

A reference can get a new target, as in `r = &other`. After an assignment in a branch or in a loop it can have the old target or the new one, and the check counts both. A closure that captured a reference sees what the reference leads to when the closure runs, not when it was made.

[Views that outlive their storage](../kudac/standalone/README.md#views-that-outlive-their-storage) in the compiler manual lists the mistakes that the check does not find and the correct programs that it refuses, each with an example.

### 5.1 Generics, traits and `@derive`

A type parameter stands in `<...>` after the name. The compiler builds one copy of the function or struct for each set of type arguments.

```kuda
struct Pair<A, B> {
    first: A,
    second: B,
}

func Larger<T>(a: T, b: T) -> T {
    return if a > b {
        a
    } else {
        b
    }
}

func main() uses /io/stdout:wo {
    let p: Pair<i32, str> = Pair.{ first: Larger(4, 9), second: "nine" }
    println("{p.first} {p.second}")
}
```

**Type arguments are inferred.** You write them in types, not in calls. The compiler compares each parameter type with its argument, from left to right, and then uses the type that the call must produce.

| Problem | Code |
|---|---|
| Two arguments give different types for one parameter | `KD2502` |
| Nothing settles a parameter; add a type annotation | `KD2503` |
| The wrong number of type arguments in a type | `KD2501` |
| An unknown type name | `KD2005` |

**Const parameters.** `struct Grid<T, const N: usize> { cells: [N * 2]T }` takes a number as an argument: `Grid<u8, 3>`.

**Trait arguments.** In `func read<T, U: Named<T>>(x: U) -> T`, the bound requires an implementation of `Named<T>` for `U`. A supertrait can use the same type parameter, as in `trait Sub<T>: Tag<T>`. Join multiple bounds with `+`.

**Traits.** A trait lists methods. A bound asks for them (`KD2802` when they are missing):

```kuda
trait Area {
    func Area(self: &Self) -> i64
}

struct Rect {
    w: i64,
    h: i64,
}

impl Area for Rect {
    func Area(self: &Rect) -> i64 {
        return self.w * self.h
    }
}

func Total<T: Area>(items: []T) -> i64 {
    var sum: i64 = 0
    for i in 0..items.len {
        sum += items[i].Area()
    }
    return sum
}
```

**`@derive`** adds methods to a struct. `@derive(Json)` adds `ToJson(buf)`, which writes the struct as JSON into a buffer. `@derive(Xml)` adds `ToXml(tag, buf)`; see [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md#turn-a-struct-into-json-xml-or-bytes). `@derive(Wire)` adds `ToWire(buf)`, described in [section 3.2](#32-layout). Another word in the list is refused (`KD2603`). `Eq`, `Debug`, `Hash` and `Clone` are accepted, but the functions that they should add are not built yet.

**Other generic declarations.** An enum and a `type` alias take type parameters too: `enum Found<T> { Nothing, Value(T) }` and `type Pair<T> = (T, T)`. A declaration has at most 16 type parameters.

#### Generic specialization limits

Calls with the same type arguments share one copy, also in a recursion. An alias that names itself is refused (`KD2504`). A generic function whose type grows with each call has no end; the build then stops with `compiler capacity: more than 16383 types`. Move the part that grows into a value, such as a slice.

#### Methods on generic structs

A method can use the type parameters of its receiver:

```kuda
struct Box<T> {
    item: T,
}

func (b: &Box<T>) Read() -> T {
    return b.item
}

func (b: &mut Box<T>) Replace(x: T) -> T {
    let old = b.Read()
    b.item = x
    return old
}

func Example() -> i64 {
    var box: Box<i64>
    let first = box.Replace(9)
    var copy = box
    copy.Replace(12)
    return first + box.Read() + copy.Read()
}
```

`Example()` returns 21, because `copy` is a copy. Use the parameter names of the struct, in its order. To rename them, write them after the name of the method: `func (b: &Box<U>) Read<U>() -> U`. A method on `Box<i64>` applies only to that type. Two generic methods with the same name on one struct are refused (`KD2001`).

A method with a body in a trait is the default for each `impl` that does not give the method. A trait function without `self` is called on a type, as in `T.Unit()`. The bounds `T: Eq` and `T: Ord` need no `impl`: a type satisfies `Eq` if `==` accepts it, and `Ord` if `<` accepts it.

**`impl` without a trait.** Such a block declares methods of a struct or an enum too. `impl<T> Box<T> { ... }` gives them to every instance, and `impl Box<i64> { ... }` to that one. A function with a first parameter `self` is a method. A function without it belongs to the type, as in `Box.New(9)`. A name that a block declares and the type has already is refused (`KD2803`). The [compiler manual](../kudac/standalone/README.md#methods-in-an-impl-block) has a program for each form.

#### Phantom type parameters

A type parameter does not have to appear in a field. It then makes two types out of one layout, so the compiler can keep values apart.

```kuda
struct World {
}

struct View {
}

struct Pos<S> {
    x: i64,
    y: i64,
}

struct Shift<From, To> {
    x: i64,
    y: i64,
}

func Move<From, To>(t: Shift<From, To>, p: Pos<From>) -> Pos<To> {
    return Pos.{ x: p.x + t.x, y: p.y + t.y }
}

func Example() -> i64 {
    let w: Pos<World> = Pos.{ x: 1, y: 2 }
    let toView: Shift<World, View> = Shift.{ x: 10, y: 0 }
    let v = Move(toView, w)
    return v.x
}
```

`Move(toView, v)` stops the build:

```text
KD2015 type mismatch: expected Pos<World>, found Pos<View>
```

The parameter uses no memory and no instruction. Two instances never convert to each other. To move a value to another space, write a function that returns the other type. `std.space` defines positions, directions, transforms and colors in this way.

Phantom parameters are not units. `@unit("m/s")` on a constant gives it a dimension that the compiler follows through arithmetic (`KD2903`).

### 5.2 Package and folder layout

1. **One folder is one package.** Every `.kd` file in a folder has the same `pkg` line (`KD5005`). Files named `*_test.kd` belong to `kuda test` only. `kuda test`, `kuda verify` and `kuda explain` also take one file of a package: they read the package and report on that file.
2. **`kuda.toml` marks the root of a project.** A command that gets a path inside a project looks for the nearest `kuda.toml` above it. A single file without a project builds on its own.
3. **Imports are names, not file paths.**

   | Import | Finds |
   |---|---|
   | `import std.text`, `import std.web` | a module inside the compiler (`KD5002` if unknown) |
   | `import app.store.codec` | the folder `store/codec` of the project `app` |
   | `import shimu` | a dependency from `kuda.toml` |
   | `import "std/text"`, `import "example.com/you/app/store"` | the same, as a path |

   A path such as `"./lib"` is refused (`KD5003`). `import a.b as c` gives the package another name in this file. Two packages cannot import each other (`KD5001`).
4. **`internal` is private.** Only packages below the parent of a folder named `internal` can import from it (`KD5004`).
5. **A capital letter exports a name.** Other packages can use `store.Open`. A name that starts with a lowercase letter is meant for its own package; the compiler does not refuse a call of it from outside yet.

[`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md) has the manifest, dependencies and the library modules.

### 5.2 Structured concurrency

**`par`** runs its statements at the same time and goes on when all of them have finished. Each statement is one branch:

```kuda
func work(c: chan<u64>, n: u64) {
    c <- n * n
}

func main() uses /io/stdout:wo {
    let results = chan<u64>(2)
    par {
        work(results, 3)
        work(results, 4)
    }
    let a = <-results
    let b = <-results
    println("{a + b}")
}
```

It prints 25. A branch cannot write a variable that another branch reads or writes (`KD3007`). Two fields of one struct and two parts of one array count as the same variable.

To give each branch its own part of an array, take the parts before the `par` (`let left = buf[0..mid]`). Share other values through a channel or with `atomic.add_i64(&mut n, 1)` and the other `atomic` calls. The check does not see that two names point to the same memory.

**Parallel loops.** In `par for i in lo..hi { dst[i] = src[i] }` each iteration owns its index. A signed range can cross zero. The inclusive form `lo..=hi` includes the last index. The checker rejects overlapping writes, reads of a different element of the same output and writes through a shared mutable argument (`KD3007`). Use the loop index directly. `a[i % 4]` cannot prove disjoint storage. `break` cannot leave a parallel loop. `continue` skips one iteration.

**Channels.** `chan<T>(n)` holds 1 to 256 items. A computed capacity outside that range ends the program with status 70. `c <- v` waits for room and `<-c` waits for a value. A channel accepts a copyable value of at most eight bytes, including a small struct. Channels, `copy` and `fill` reject linear element types (`KD3101`).

**Channel selection.** `alt` can choose among up to 16 channel arms. `x := <-c` receives a value and `c <- value` sends one. An optional `_` arm runs immediately if none is ready. Without a default, the task waits for a channel operation or a `timeout`. The scheduler rotates the first channel it checks after a successful selection.

```kuda
func next(c: chan<i32>) -> i32 {
    alt {
        x := <-c => { return x }
        timeout(10ms) => { return -1 }
    }
    return -1
}
```

**Cancellation.** `cancel.token()` makes a token, `cancel.trigger(t)` sets it, and `cancel.is_cancelled(t)` reads it.

**Limits.** `par`, channels and `alt` work in native programs for Linux, macOS and Windows. [Tasks on Windows](../kudac/standalone/README.md#tasks-on-windows) lists the differences. A program has 128 task slots, or 4,096 with `--io=uring`. `@budget(threads = 2)` limits the branches of a `par` group and the workers of a `par for` loop (`KD3006`). Nested groups can run a branch inline when all task slots are busy. Keep blocking groups within the task limit because such a branch can wait for a sibling that has yet to start. With no possible progress the runtime exits with status 35.

**Native code generation.** The compiler uses the direct backend for functions with `par`, `alt`, channels or computed arenas when the intermediate representation cannot encode them. `kuda build --mir=count` reports these fallbacks. `kuda verify` rejects computed sizes in `@no_panic` functions. Inside `@constant_time` functions, avoid iterator pipelines, optional propagation and `fmt.append` (`KD4401`).

#### CUDA kernels from `par for`

`kuda build --target=ptx maps.kd maps.ptx` builds each function of a file as a GPU kernel. The function holds one `par for` over the elements of its output slice:

```text
pkg maps

func residual(dst: []mut f32, delta: []f32) {
    par for i in 0..dst.len {
        dst[i] += delta[i]
    }
}
```

The [compiler manual](../kudac/standalone/README.md) lists what such a loop can contain and how a host program starts it. [`NATIVE.md`](NATIVE.md) has the generators for larger kernels.

### 5.3 Attributes, contracts and units

An attribute stands before a declaration. The compiler ignores a name that it does not know, so check the spelling.

| Attribute | Meaning | Checked by |
|---|---|---|
| `@requires(d != 0)` | what a caller must ensure | `kuda verify` (top-level non-generic integer/`bool` fragment; `COUNTEREXAMPLE` exits 1, `UNPROVEN` exits 0); wrong name or type gives `KD2601` |
| `@ensures(result >= 0)` | what the function promises | `kuda verify` (same decidable fragment; `COUNTEREXAMPLE` exits 1, `UNPROVEN` exits 0); wrong name or type gives `KD2601` |
| `@assert_fact(code_bytes <= 64)` | a cost of the finished function | build (`KD3403`) |
| `@realtime(max_stack = 4KiB, alloc = 0)` | no blocking call, arena, print or recursion | build (`KD3405`, `KD8003`) |
| `@no_panic` | no operation that can stop the program | check (`KD3204`) |
| `@budget(stack = 4KiB)` | a limit on stack use | check (`KD8003`) |
| `@budget(steps = 100)` | a limit on statements and rounds | check (`KD8005`) |
| `@budget(threads = 2)` | at most 2 branches in each `par` of the function, without the functions that it calls | check (`KD3006`) |
| `@loop_bound(10)`, `@stack_bound(128B)` | your promise about the rounds of a loop, or about the stack of a recursive function, that `@budget` relies on | nothing |
| `@constant_time` | no branch, index or hardware division on the arguments | build, check, `kuda verify` (`KD4401`) |
| `@deprecated("...")` | see [section 3.6](#36-deprecated-functions) | `kuda lint`, `kuda check` |
| `@derive(...)`, `@repr(c)`, `@wire(...)`, `@soa` | see sections [3.2](#32-layout) and [5.1](#51-generics-traits-and-derive) | check |
| `@fsm(...)`, `@transition(...)` | see [section 5.5](#55-state-machines) | check |
| `@guarded` | the program orders the access to this variable itself | nothing |
| `@unit("m/s")` | the dimension of a constant, see [phantom type parameters](#phantom-type-parameters) | check (`KD2903`) |
| `@banked` | two copies of a package variable, see [the manual](../kudac/standalone/README.md#keep-two-copies-of-a-package-variable) | nothing |
| `@export("name")` | the name of a function in a WebAssembly or browser module; in a Go file, `double_it` names the wrapper `DoubleIt` | nothing |

**Contracts.** A condition can be quoted, which allows `&&` and `||`: `@requires("lo <= hi && x >= 0")`. `kuda verify` statically checks `@requires` preconditions at call sites and `@ensures` postconditions across reachable return paths on top-level non-generic functions over integer types (`u8`–`u64`, `usize`, `i8`–`i64`, `isize`) and `bool`, returning `PROVED`, `COUNTEREXAMPLE` (exit status 1), or `UNPROVEN` (exit status 0) outside the decidable fragment (division, loops, `match`, references, generics, `impl` methods, arbitrary calls). `kuda verify` also reports a division of integers whose divisor can be zero with `COUNTEREXAMPLE`; `@requires(d != 0)` settles it. It reports a division of floats when the divisor is known to be zero at that point, including `x / 0.0` and `x / d` inside `if d == 0.0`. If it does not know the type, as for a type parameter `T`, it reports `UNPROVEN`. `kuda check`, `kuda build`, and the running program do not enforce contracts. Use `guard` or `assert` where a wrong value must stop the work.

**Automatic derivatives.** `@grad` marks pure scalar functions (`f32` or `f64`, arity `1..8`, no `uses` rows; `KD2602` otherwise). `@grad_of(f, x0, ...)` and `@value_and_grad(f, x0, ...)` lower reverse-mode SSA automatic differentiation on MIR (strict IEEE-754 without fast-math reassociation, zero heap allocation, and `@realtime(alloc = 0)` compatible; constructs outside the differentiable fragment fail closed with `KD2602`).

**Units.** A value with the stated type `Duration`, `Bytes` or `Money` works in `+`, `-` and comparisons with a value of the same type. Any other operator on it is refused (`KD2101`), also a multiplication by a number. Take the number out first: `(d as i64 * 2) as Duration`. Literals and constants can be multiplied and divided: `64KiB * 4` is a size, and `64KiB / 1KiB` is 64.

Two different units do not mix, also without a stated type: `let a: Duration = 1KiB` and `5ms + 5KiB` are refused. The compiler does not find every wrong unit yet. It accepts a plain number as an argument and in a sum such as `5ms + 5`. After `let d = 5ms`, without a stated type, it also accepts `d * 2`.

**Optionals.** `some(x)` and `none` build a `?T`. `is_some()`, `is_none()`, `unwrap_or(y)` and `??` read it. After a test, `x.val` is the value.

**Vectors.** `Vec<T, N>` holds `N` numbers, with `N` a power of two from 2 to 64 and at most 64 bytes (`KD2410`). `+ - * /` and comparisons work on each lane. `a[i]` reads one lane, and `.x .y .z .w` the first four.

The `simd` calls load, store, choose, shuffle and add up lanes; `kuda api simd` lists them. `simd.shuffle(a, b, [0, 4, 1, 5])` takes constant lane numbers: the lanes of `b` follow those of `a`, and a number outside both is refused (`KD2412`).

**Methods of text and bytes.** `s.len`, `s.bytes()`, `s.trim()`, `s.contains(t)`, `s.starts_with(t)`, `s.ends_with(t)` and `b.as_str()`. `str.index_of(s, t)`, `str.slice(s, lo, hi)` and `str.split_line(s, at)` are functions.

### 5.4 Runtime calls and their capabilities

These calls need no import. The table names the weakest row of `main` that allows each call; a weaker one stops the build with `KD4201`. A mode that contains the named one also works, and so does a shorter path, such as `/net:rw` for `/net/tcp:rw`.

| Calls | Row of `main` |
|---|---|
| `print` `println` | `/io/stdout:wo` |
| `eprint` `eprintln` | `/io/stderr:wo` |
| `format([]mut u8, "{name}-{id:04}", ...) -> ?str`, `panic("no route to {name}", ...)`, `assert(cond)`, `assert(cond, "{n} of 4 rows", ...)` | none |
| `io.read_stdin(arena) -> []u8`, `io.read_stdin_some([]mut u8) -> !usize` | `/io/stdin:ro` |
| `os.argc() -> usize`, `os.argv(usize) -> str`, `os.exit(i32)`, `os.pid() -> usize`, `os.self_exe([]mut u8) -> str`, `os.windows() -> bool` | none |
| `os.random([]mut u8) -> !void` | `/rand:ro` |
| `os.env(str) -> ?str` | `/env:ro` |
| `clock.mono_ns() -> u64`, `clock.wall_ns() -> u64`, `clock.unix_sec() -> i64`, `clock.sleep_ms(u32)` | `/clock:ro` |
| `fs.exists(str) -> bool`, `fs.mode(str) -> !usize`, `fs.open_ro(str) -> !i32`, `fs.fsize(i32) -> !u64`, `fs.close(i32)` | `/fs:ro` |
| `fs.read_file(arena, str) -> ![]u8`, `fs.pread(i32, u64, []mut u8) -> !usize`, `fs.read_fd(i32, []mut u8) -> !usize` | `/fs:ro` |
| `fs.list(str, []mut u8) -> !usize`, `fs.readlink(str, []mut u8) -> !usize`, `fs.mmap_ro(str) -> ![]u8`, `fs.munmap([]u8)` | `/fs:ro` |
| `fs.write_file(str, []u8) -> !usize`, `fs.create_executable(str, []u8) -> !usize` | `/fs:rw` |
| `fs.open_rw(str) -> !i32`, `fs.open_new(str) -> !i32`, `fs.open_append(str) -> !i32` | `/fs:rw` |
| `fs.pwrite(i32, u64, []u8) -> !usize`, `fs.append(i32, []u8) -> !usize`, `fs.write_fd(i32, []u8) -> !usize` | `/fs:rw` |
| `fs.fsync(i32) -> !void`, `fs.sync_dir(str) -> !void`, `fs.truncate(i32, u64) -> !void` | `/fs:rw` |
| `fs.rename(str, str) -> !void`, `fs.symlink(str, str) -> !void`, `fs.mkdir_all(str) -> !void`, `fs.chmod(str, usize) -> !void` | `/fs:rw` |
| `fs.unlink(str)`, `fs.unlink_checked(str) -> !void`, `fs.rmdir(str) -> !void` | `/fs:rw` |
| `net.listen(str) -> !i32`, `net.accept(i32) -> !i32`, `net.dial(str) -> !i32`, `net.shutdown(i32, i32) -> !i32` | `/net/tcp:rw` |
| `net.accept_timeout(i32, ms) -> !i32`, `net.dial_timeout(str, ms) -> !i32` | `/net/tcp:rw` |
| `net.read(i32, []mut u8) -> !usize`, `net.try_read`, `net.try_peek`, `net.read_timeout(i32, []mut u8, ms) -> !usize` | `/net/tcp:ro` |
| `net.write(i32, []u8) -> !usize`, `net.try_write`, `net.write_timeout(i32, []u8, ms) -> !usize` | `/net/tcp:wo` |
| `net.peer_addr(i32, []mut u8) -> !usize`, `net.local_port(i32) -> !u16`, `net.close(i32)` | `/net/tcp:stat` |
| `net.udp_bind(str) -> !i32` | `/net/udp:rw` |
| `net.udp_send_to(i32, str, []u8) -> !usize` | `/net/udp:wo` |
| `net.udp_recv_from(i32, []mut u8, []mut u8, ms) -> !usize` | `/net/udp:ro` |
| `net.poll([]i32, []u16, []mut u16, ms) -> !usize` | `/net:stat` |
| `net.wss_dial(str, u16, str, str) -> !i32` | `/net:rw` |
| `net.wss_send(i32, []u8) -> !usize` | `/net/tcp:wo` |
| `net.wss_close(i32)` | `/net/tcp:stat` |
| `factotum.dial_unix(str, ms) -> !i32`, `factotum.read(i32, []mut u8, ms) -> !usize`, `factotum.write(i32, []u8, ms) -> !usize`, `factotum.close(i32)` | `/factotum:rw` |
| `proc.run(str, []str, []u8, []mut u8, &mut usize, ms) -> !i32` | `/proc:exec` |
| `proc.exec(str, []str) -> !void`, `proc.spawn(str, []str) -> !i32`, `proc.kill(pid, signal) -> !void` | `/proc:exec` |
| `proc.start(str, []str, []str, str, str, str, str) -> !i32`, `proc.wait_nb(i32, &mut i32) -> !bool` | `/proc:exec` |
| `proc.start_pipes(str, []str, []str, str, &mut i32, &mut i32) -> !i32` | `/proc:exec` |
| `proc.fork() -> !i32`, `proc.try_wait(i32) -> !i32` | `/proc/fork:ctl` |
| the statement `rfork(1) { ... }` with its `bind(str, str, flags)` | `/proc/ns:ctl` |
| `disk.set_write_budget(u64)`, `disk.bytes_written() -> u64` | none |
| `storage.copy([]mut T, []T) -> usize`, `storage.select_bank(bool)` | none |

Notes:

- `format` writes the text into the buffer, with the fields and formats of `println`. The result is the written part, or `none` when the text does not fit. It takes no heap memory. When your package declares a function `format`, a call takes that one.
- `panic` writes `file:line: panic: text` to the standard error output and ends the program with status 70. The code after the call never runs.
- `assert` writes `file:line: assertion failed: text` in the same way when the condition is false. Without a text it writes the condition. The fields of the text are computed only when the condition is false.
- `os.argv(i)` is empty when there is no argument `i`.
- `fs.write_file` replaces a file. An error can leave a part of it. `fs.create_executable` refuses an existing name.
- A path has 1 to 4,095 bytes and no zero byte. Another path fails with error 22.
- `fs.pread` and `fs.read_fd` can return fewer bytes than you asked for. 0 means the end of the file.
- `fs.read_file` fails with error 28 when the file does not fit in the arena.
- `disk.set_write_budget(n)` limits all bytes that the program writes to files, counted from its start. A write above the limit fails with error 28 and writes nothing. 0 removes the limit.
- `proc.start` returns at once with the process number. Its arguments are the program, its arguments, the environment, the folder, and files for input, output and errors. An empty list or text means the same as in your program. `proc.wait_nb` returns false while the process runs.
- Socket addresses are numeric: `127.0.0.1:80`, `[::1]:80` or `unix:/path`. Port 0 asks for a free port; `net.local_port` tells which one.
- `net.read` returns 0 when the other side has closed. The calls with a timeout take milliseconds and fail with error 110.
- `net.try_read`, `net.try_peek` and `net.try_write` do not wait, on Linux, macOS and Windows. Error 11 means that nothing has arrived, or that there is no room to send. `net.try_peek` leaves the bytes in the connection.
- `net.try_read` into a buffer that is not empty returns 0 at the end of the stream. `net.try_write` can send a part. Keep the rest, or everything after error 11, until the socket is writable.
- `@realtime` refuses all three (`KD3405`).
- `proc.fork` returns 0 in the child and the process number of the child in the parent. `/proc:exec` does not allow it. The compiler manual has [its rules](../kudac/standalone/README.md#fork-a-child-process).
- `storage.copy` copies the shorter of the two lengths and returns it. The slices can overlap. `storage.select_bank` chooses the copy of the [`@banked` variables](../kudac/standalone/README.md#keep-two-copies-of-a-package-variable).
- `net.poll` takes up to 256 descriptors with one event mask for each: 1 for readable, 4 for writable.
- `net.wss_dial`, `net.wss_send` and `net.wss_close` send binary messages over a secure WebSocket. They build only for `windows/amd64`, and not in a program with `par`, `chan` or `alt` (`KD2415`). `net.wss_dial` looks up a host name, so `/net/tcp:rw` does not allow it. The compiler manual has [their errors and limits](../kudac/standalone/README.md#send-binary-messages-from-a-windows-window).

`log.debug` to `log.error`, `rand.fill`, `os.cpu_count` and `mem.rss_bytes` are not part of the native build. Use `eprintln` and `os.random`. [`NATIVE.md`](NATIVE.md) has the `window` calls and `os.local_ipv4`.

### 5.5 State machines

`@fsm` and `@transition` turn an enum into a state machine:

```kuda
@fsm(initial = Idle, terminal = "Committed | Aborted")
@transition("Idle -> Preparing", "Preparing -> Committed | Aborted", "Aborted -> Idle")
enum TxState : u8 {
    Idle,
    Preparing,
    Committed,
    Aborted,
}

func main() uses /io/stdout:wo {
    let start = TxState_initial()
    println("{TxState_can_transition(start, TxState.Preparing)}")
    let bad = TxState_transition(start, TxState.Committed)
    println("{bad.err}")
}
```

It prints `true` and `1`. The compiler adds these functions, here with the enum name `E`:

| Function | Result |
|---|---|
| `E_initial() -> E` | the initial state |
| `E_state_count() -> u32` | the number of states |
| `E_is_terminal(s) -> bool` | whether `s` is an end state |
| `E_can_transition(from, to) -> bool` | whether the edge is declared |
| `E_transition(from, to) -> !E` | `to`, or error 1 for an edge that is not declared |

The compiler checks the graph:

| Problem | Code |
|---|---|
| An unknown state, a malformed edge, or no initial state | `KD2701` |
| A state that no path reaches | `KD2702` |
| A state without an outgoing edge that is not terminal | `KD2703` |

`"A | B -> C | D"` declares four edges. `allow_self = true` in `@fsm` allows a state to follow itself.

---

## 6. Libraries and self-hosting

The compiler contains the library modules, so an import needs no download. `std.*` modules are in `stdlib/`, and `x.*` modules in `x/`. [`PACKAGES_AND_STDLIB.md`](PACKAGES_AND_STDLIB.md) has one entry for each module.

The compiler is written in Kuda and builds itself. [`SELF_HOSTING.md`](SELF_HOSTING.md) describes the steps that show it.

---

## 7. Targets and commands

| Target | Command | Input |
|---|---|---|
| Native program | `kuda build -o app main.kd` | a file or a folder with `func main` (`--jobs=<N>`/`KUDA_JOBS=<N>` parallel MIR + 4-target `.kfc` cache; `--direct-display` or `--wayland-display` on Linux/amd64) |
| Warm fork server | `kuda daemon start\|stop\|status` | Linux-only `AF_UNIX` `KDD1` server; pass `--daemon` or `KUDA_DAEMON=1` to `kuda check`/`build` (`#720`, `#725`) |
| WebAssembly module | `kuda build --target=wasm32 twice.kd twice.wasm` | a file or a folder with functions that only compute (supports explicit `Vec<f32, 4>`/`Vec<f64, 2>`/`Vec<i32, 4>`/`Vec<u32, 4>` on `simd128`, `#631`) |
| Go file | `kuda build --target=gopkg twice.kd twice.go` | functions that only compute |
| Portable GPU kernels | `kuda build --target=ptx\|wgsl\|metal\|spirv maps.kd out` | `@kernel` pointwise functions (`#668`, `#714`) or `par for` CUDA kernels (`--target=ptx`) |
| Browser module | `kuda build --target=browser -o app.js app.kd` | functions that use `x.browser` |
| WebGPU page | `kuda build --target=webgpu -o scene.html scene.sel` | a Selena graph, see [`SELENA_GRAPHS.md`](SELENA_GRAPHS.md) |

Key developer commands added or hardened through `v0.26.0`:

- `kuda verify --strict` exits `1` on any `UNPROVEN` obligation (including locked `kuda.toml` projects); add `--json` (`kuda verify --strict --json`) for seal-compatible `"status":"FAIL"`/`"PROVED"` JSON (`#712`).
- `kuda test --cell` runs each test inside a fresh Linux cell, `--embed name=path` passes embedded assets, and `--changed` skips unchanged tests.
- `kuda fix` proposes missing `uses` entries for `main` and conservative `KD7015`/`KD7019` rewrites (`#638`).
- `kuda style` prints the embedded project-level style guide ([`KUDA_STYLE_GUIDE.md`](KUDA_STYLE_GUIDE.md)), alongside `kuda idioms` and `kuda api`.
- Automatic differentiation (`@grad`, `@grad_of`, `@value_and_grad`) lowers reverse-mode SSA AD on MIR (`f32`/`f64`, arity `1..8`, `@realtime(alloc = 0)`, `KD2602`, `#670`).

`kuda targets` prints the targets and the platforms of a native build. `kuda help` lists the commands, and `kuda help build` the options of one. The [compiler manual](../kudac/standalone/README.md) explains them.

The [tooling guide](TOOLING_AND_ENTERPRISE.md#inspect-a-program) explains how to inspect a program with `kuda acid`, interpret it with `kuda miri`, simulate it with `kuda sim` and inspect a profile with `kuda pprof top`. The retired commands are `bootstrap`, `emit-c23-parser`, `eval`, `k8s`, `resume` and `task`.

---

## 8. A short tour

This program uses most of the forms above. Save it as `tour.kd` and start it with `kuda run tour.kd`.

```kuda
pkg main

import std.text

const (
    Limit = 3
    Banner = """
        kuda tour
        """
)

enum Level : u8 {
    Low,
    High,
}

enum ReadErr {
    Empty,
    BadNumber,
}

struct Reading {
    name: str,
    value: i64,
}

func (r: &Reading) Level() -> Level {
    return if r.value > 10 {
        Level.High
    } else {
        Level.Low
    }
}

// "door=7" gives a Reading with the name "door" and the value 7.
func Parse(line: []u8) -> Reading ! ReadErr {
    guard line.len > 0 else {
        fail ReadErr.Empty
    }
    let at = text.FindByte(line, 61)
    guard at.is_some() else {
        fail ReadErr.BadNumber
    }
    let value = match text.ParseInt(line[at.val + 1..]) {
        Result.Ok(number) => number,
        _ => {
            fail ReadErr.BadNumber
        },
    }
    return Reading.{ name: line[..at.val].as_str(), value: value }
}

func Report(line: str) uses /io/stdout:wo {
    match Parse(line.bytes()) {
        Result.Ok(r) => {
            let level = match r.Level() {
                .Low => "low",
                .High => "high",
            }
            println("{r.name}: {r.value} ({level})")
        },
        ReadErr.Empty => println("an empty line"),
        ReadErr.BadNumber => println("not a reading: {line}"),
    }
}

func main() uses /io/stdout:wo {
    println(Banner)
    let lines = ["door=7", "window=12", "roof"]
    for i, line in lines {
        if i < Limit {
            Report(line)
        }
    }
    var left: i64 = 0
    var right: i64 = 0
    par {
        left = 20
        right = 22
    }
    println("{left + right}")
}

test "a line has a name and a number" {
    match Parse(b"door=7") {
        Result.Ok(r) => assert(r.value == 7),
        _ => assert(false),
    }
}
```

---

## 9. Release-candidate contract baseline (targeting `v0.30.0`)

This section defines the stabilized contract baseline established in `v0.25.0` and extended in `v0.26.0` ahead of the planned `v0.30.0` release-candidate freeze.

### Stabilized baseline (frozen at `v0.30.0` RC)

Changes to these surfaces after the `v0.30.0` freeze will require explicit compatibility notes or a major contract bump:

- **Core syntax and `GLR=0` grammar:** the language constructs in Sections 2–5 and the canonical parser productions in `grammar/kuda.rules` (`conflicts=0`).
- **Project manifest and lockfile schemas:** `kuda.toml` and `kuda.lock`, including `[capabilities] allow` ceilings and `[package.tests]` SHA-256 digests.
- **Diagnostic code assignments:** `KDxxxx` identifiers documented by `kuda explain-error <KDxxxx>`.
- **Capability grammar and enforcement:** `uses /path:mode` syntax, mode ordering (`none < stat < ro, wo < rw < ctl`, plus `exec`), boundary capability enforcement (`main`, exported functions, `extern`, explicit `uses` rows, function-value conversions, and opt-in `@pure` zero-capability assertions) with transitive inference for private intra-package helpers (`KD4201`, `#715`; `@audited_unsafe` encapsulates `/unsafe/*` rights; `kuda explain --caps [--json]` reports derived roles and edges).
- **Static verification and MCP contract schema:** `kuda verify --strict` fail-closed contract mode (exits nonzero on `UNPROVEN` findings) and MCP `contracts` JSON entries (`kind`: `slice_bounds` | `div_non_zero`, `status`, `count`, optional `reason`, `offsets`, `lines`; `#712`).
- **Receipt wire schema:** `.seal.json` (`"format": "kuda-seal-1"`, including `platform`, `main_uses`, `operations`, `file_writes`, optional `landlock_paths`, `system_calls`, and `seal_deny`), `--facts` reports (`<binary>.facts.json` bound by `facts_sha256`), raw supplied verdict files (`<binary>.proof.json` bound by `proof_sha256`), and the embedded `.kuda.seal` receipt (optionally ML-DSA-65 signed with `signer_pubkey` and `seal_signature`; when `--sign-key` is supplied, the signed receipt is also written to `.seal.json`). `kuda verify-receipt` reads the embedded `.kuda.seal` receipt plus the optional facts and proof files (it does not read the external `.seal.json`).
- **Compiler daemon protocol and security boundary (`kuda daemon`):** Linux `AF_UNIX` `KDD1` framed protocol (`0700` parent directory, `0600` socket, symlink refusal across directory and socket components, `SO_PEERCRED` peer-UID check, inode-tuple fast check with SHA-256 binary digest fallback, bounded frame/payload limits, client environment/umask/cache-key isolation, and CoW fork workers with clean reaping; `#720`).
- **Multi-OS incremental cache and parallel MIR codegen:** `KDFC1` `.kfc` container / `KDFN1` relocatable function-blob cache format across Linux/arm64/macOS and deterministic `--jobs=<N>` parallel MIR codegen (`#718`).
- **Runtime portability and GPU kernel dispatch parity:** Windows `readlink` (`sys_89` via Win32 reparse-point inspection) and Vulkan/Metal `@kernel` descriptor-validated dispatch parity (`#714`).
- **Certified interval arithmetic:** outward-rounded `Interval64` transcendentals in `std.sci` (`IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, `IvPow`; `#713`).
- **Differential cryptographic verification:** Wycheproof test-vector coverage and OpenSSL differential verification for `std.crypto` / `std.aead` / `std.x25519` / `std.ec` (`PR 4B`).
- **Tier-1 `std.*` core modules (26):** `std.core`, `std.text`, `std.json`, `std.path`, `std.collections`, `std.crypto`, `std.aead`, `std.x25519`, `std.ec`, `std.pqc`, `std.mldsa`, `std.tls`, `std.http`, `std.sci`, `std.cell`, `std.window`, `std.fs`, `std.env`, `std.time`, `std.sort`, `std.hex`, `std.base64`, `std.uuid`, `std.url`, `std.wire`, and `std.math` (authoritative list in `internal/apidoc/modules.json`, generated by `scripts/gen_apidoc.kd`).

### Evolving (outside the `v1.0.0` stability guarantee)

These areas continue to change in `v0.x` releases and are held outside the frozen contract:

- **Tier-2 `std.*` frontier modules (38):** all other bundled `std.*` modules (`std.audio`, `std.bigmod`, `std.camera`, `std.cbor`, `std.color`, `std.csv`, `std.decimal`, `std.evdev`, `std.factotum`, `std.flate`, `std.gpu`, `std.https`, `std.image`, `std.imageqa`, `std.keyframes`, `std.math3d`, `std.mdpp`, `std.media`, `std.mesh`, `std.mtlx`, `std.plan9`, `std.render`, `std.rsa`, `std.scene`, `std.scene3d`, `std.selena`, `std.sha512`, `std.space`, `std.stage`, `std.studio`, `std.tar`, `std.task`, `std.textlayout`, `std.toml`, `std.usda`, `std.web`, `std.x509`, and `std.xml`), plus `stdlib/browser/*`. See `kuda api tiers`.
- **Differentiable and cross-GPU lowering:** MIR-lowered `@grad` (`@grad_of`/`@value_and_grad`, shipped for pure scalar `f32`/`f64` functions on `linux/amd64` with `arm64`/Windows/macOS runtime verification pending) and cross-vendor hardware validation of portable `@kernel` backends (`--target=ptx|wgsl|metal|spirv`; Vulkan/Metal dispatch parity landed in `#714`).
- **`v1.0.0` hold criteria:** Kuda remains `v0.x.y` until it has sustained external users, production reliability across its target platforms, and explicit maintainer sign-off. The formal RC contract freeze target remains `v0.30.0`.
